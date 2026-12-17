package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	maxSessionBufBytes = 512 * 1024
	maxSyncOutBytes    = 1000000
)

func createKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func assignPIDToJob(job windows.Handle, pid int) error {
	if job == 0 || pid <= 0 {
		return nil
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.AssignProcessToJobObject(job, h)
}

func terminateJob(job windows.Handle) {
	if job == 0 {
		return
	}
	_ = windows.TerminateJobObject(job, 1)
	_ = windows.CloseHandle(job)
}

// sessionBuffer armazena os últimos maxSessionBufBytes com offset monotônico.
type sessionBuffer struct {
	mu    sync.Mutex
	buf   []byte
	base  int64
	total int64
}

func (b *sessionBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	b.total += int64(len(p))
	if len(b.buf) > maxSessionBufBytes {
		drop := len(b.buf) - maxSessionBufBytes
		b.buf = append([]byte(nil), b.buf[drop:]...)
		b.base += int64(drop)
	}
	return len(p), nil
}

func (b *sessionBuffer) Read(offset int64, limit int) (text string, nextOffset int64, truncated bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if limit <= 0 || limit > 250000 {
		limit = 65536
	}
	if offset < 0 {
		offset = b.total + offset
	}
	if offset < b.base {
		truncated = offset > 0
		offset = b.base
	}
	if offset >= b.total {
		return "", b.total, truncated
	}
	start := int(offset - b.base)
	end := start + limit
	if end > len(b.buf) {
		end = len(b.buf)
	}
	return string(b.buf[start:end]), b.base + int64(end), truncated
}

type ProcessSession struct {
	ID        string
	Command   string
	Shell     string
	Cwd       string
	PID       int
	StartedAt time.Time

	cmd   *exec.Cmd
	stdin io.WriteCloser
	job   windows.Handle
	out   sessionBuffer
	done  chan struct{}

	mu       sync.Mutex
	running  bool
	exitCode int
	errMsg   string
}

type SessionManager struct {
	mu       sync.Mutex
	sessions map[string]*ProcessSession
	seq      int
}

func NewSessionManager() *SessionManager {
	return &SessionManager{sessions: make(map[string]*ProcessSession)}
}

func buildShellCmd(ctx context.Context, command, cwd, shell string) *exec.Cmd {
	sh := strings.ToLower(strings.TrimSpace(shell))
	var cmd *exec.Cmd
	if ctx != nil {
		if sh == "cmd" || sh == "cmd.exe" {
			cmd = exec.CommandContext(ctx, "cmd.exe", "/d", "/s", "/c", command)
		} else {
			psCmd := "[Console]::InputEncoding=[Console]::OutputEncoding=$OutputEncoding=[System.Text.UTF8Encoding]::new($false); " + command
			cmd = exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", psCmd)
		}
	} else {
		if sh == "cmd" || sh == "cmd.exe" {
			cmd = exec.Command("cmd.exe", "/d", "/s", "/c", command)
		} else {
			psCmd := "[Console]::InputEncoding=[Console]::OutputEncoding=$OutputEncoding=[System.Text.UTF8Encoding]::new($false); " + command
			cmd = exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", psCmd)
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if cwd != "" {
		cmd.Dir = cwd
	}
	return cmd
}

func (m *SessionManager) Start(id, command, cwd, shell string) (*ProcessSession, error) {
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("command vazio")
	}
	m.mu.Lock()
	if id == "" {
		m.seq++
		id = fmt.Sprintf("sess_%d_%s", m.seq, randomHex(3))
	} else if existing, ok := m.sessions[id]; ok {
		existing.mu.Lock()
		stillRunning := existing.running
		existing.mu.Unlock()
		if stillRunning {
			m.mu.Unlock()
			return nil, fmt.Errorf("session_id %q já está em execução", id)
		}
	}
	m.mu.Unlock()

	cmd := buildShellCmd(nil, command, cwd, shell)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout

	job, _ := createKillOnCloseJob()
	if err := cmd.Start(); err != nil {
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		return nil, err
	}
	if job != 0 {
		_ = assignPIDToJob(job, cmd.Process.Pid)
	}

	if shell == "" {
		shell = "powershell"
	}
	s := &ProcessSession{
		ID:        id,
		Command:   command,
		Shell:     shell,
		Cwd:       cwd,
		PID:       cmd.Process.Pid,
		StartedAt: time.Now(),
		cmd:       cmd,
		stdin:     stdin,
		job:       job,
		done:      make(chan struct{}),
		running:   true,
	}

	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()

	go func() {
		_, _ = io.Copy(&s.out, stdout)
		err := cmd.Wait()
		code := 0
		errStr := ""
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = -1
				errStr = err.Error()
			}
		}
		s.mu.Lock()
		s.running = false
		s.exitCode = code
		s.errMsg = errStr
		if s.job != 0 {
			_ = windows.CloseHandle(s.job)
			s.job = 0
		}
		s.mu.Unlock()
		close(s.done)
	}()

	return s, nil
}

func (m *SessionManager) Get(id string) (*ProcessSession, error) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("sessão %q não encontrada", id)
	}
	return s, nil
}

func (m *SessionManager) List() []map[string]interface{} {
	m.mu.Lock()
	list := make([]*ProcessSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()

	out := make([]map[string]interface{}, 0, len(list))
	for _, s := range list {
		s.mu.Lock()
		s.out.mu.Lock()
		totalBytes := s.out.total
		s.out.mu.Unlock()
		out = append(out, map[string]interface{}{
			"session_id":  s.ID,
			"pid":         s.PID,
			"running":     s.running,
			"exit_code":   s.exitCode,
			"shell":       s.Shell,
			"cwd":         s.Cwd,
			"command":     s.Command,
			"started_at":  s.StartedAt.Format(time.RFC3339),
			"output_bytes": totalBytes,
		})
		s.mu.Unlock()
	}
	return out
}

func (m *SessionManager) Stop(id string) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.job != 0 {
		terminateJob(s.job)
		s.job = 0
	} else if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	s.mu.Unlock()
	select {
	case <-s.done:
	case <-time.After(3 * time.Second):
	}
	return nil
}

func (m *SessionManager) StopAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Stop(id)
	}
}

func runCommandSync(ctx context.Context, command, cwd, shell string) (int, string, error) {
	cmd := buildShellCmd(ctx, command, cwd, shell)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	job, _ := createKillOnCloseJob()
	if err := cmd.Start(); err != nil {
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		return -1, "", err
	}
	if job != 0 {
		_ = assignPIDToJob(job, cmd.Process.Pid)
		defer terminateJob(job)
	}

	err := cmd.Wait()
	out := buf.String()
	if len(out) > maxSyncOutBytes {
		out = out[:maxSyncOutBytes] + fmt.Sprintf("\n...[cortado: %d bytes]", len(out)-maxSyncOutBytes)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return -1, out, fmt.Errorf("timeout atingido; saída parcial:\n%s", out)
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), out, nil
		}
		return -1, out, err
	}
	return 0, out, nil
}

func buildExecTools(cfg *Config, mgr *SessionManager) []ToolDef {
	return []ToolDef{
		{
			Name:        "run_command",
			Description: "Executa um comando no PowerShell ou cmd.exe (síncrono por padrão, ou background=true retornando session_id).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"command":    map[string]interface{}{"type": "string"},
					"cwd":        map[string]interface{}{"type": "string"},
					"shell":      map[string]interface{}{"type": "string"},
					"timeout_ms": map[string]interface{}{"type": "number"},
					"background": map[string]interface{}{"type": "boolean"},
					"session_id": map[string]interface{}{"type": "string"},
				},
				"required": []string{"command"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				cmdStr := strArg(a, "command")
				if err := assertCommandAllowed(cmdStr, cfg); err != nil {
					return ToolResult{}, err
				}
				cwd := ""
				if c := strArg(a, "cwd"); c != "" {
					var err error
					cwd, err = assertPathAllowed(c, cfg)
					if err != nil {
						return ToolResult{}, err
					}
				}
				sh := strArg(a, "shell")
				if boolArg(a, "background", false) {
					s, err := mgr.Start(strArg(a, "session_id"), cmdStr, cwd, sh)
					if err != nil {
						return ToolResult{}, err
					}
					b, _ := json.Marshal(map[string]interface{}{
						"session_id": s.ID,
						"pid":        s.PID,
						"running":    true,
						"cwd":        s.Cwd,
					})
					return textResult(string(b)), nil
				}
				timeout := time.Duration(intArg(a, "timeout_ms", 30000)) * time.Millisecond
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				defer cancel()
				code, out, err := runCommandSync(ctx, cmdStr, cwd, sh)
				if err != nil {
					return ToolResult{}, err
				}
				return textResult(fmt.Sprintf("[exit=%d]\n%s", code, out)), nil
			},
		},
		{
			Name:        "process_session",
			Description: "Gerencia sessões em segundo plano iniciadas por run_command(background=true): list, output, input ou stop.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action":         map[string]interface{}{"type": "string", "enum": []string{"list", "output", "input", "stop"}},
					"session_id":     map[string]interface{}{"type": "string"},
					"offset":         map[string]interface{}{"type": "number"},
					"limit":          map[string]interface{}{"type": "number"},
					"input":          map[string]interface{}{"type": "string"},
					"append_newline": map[string]interface{}{"type": "boolean"},
				},
				"required": []string{"action"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				switch strArg(a, "action") {
				case "list":
					b, _ := json.Marshal(mgr.List())
					return textResult(string(b)), nil
				case "output":
					s, err := mgr.Get(strArg(a, "session_id"))
					if err != nil {
						return ToolResult{}, err
					}
					off := int64(intArg(a, "offset", 0))
					lim := intArg(a, "limit", 65536)
					txt, next, trunc := s.out.Read(off, lim)
					s.mu.Lock()
					running := s.running
					exitCode := s.exitCode
					errMsg := s.errMsg
					s.mu.Unlock()
					b, _ := json.Marshal(map[string]interface{}{
						"session_id":  s.ID,
						"running":     running,
						"exit_code":   exitCode,
						"error":       errMsg,
						"next_offset": next,
						"truncated":   trunc,
						"output":      txt,
					})
					return textResult(string(b)), nil
				case "input":
					s, err := mgr.Get(strArg(a, "session_id"))
					if err != nil {
						return ToolResult{}, err
					}
					s.mu.Lock()
					running := s.running
					stdin := s.stdin
					s.mu.Unlock()
					if !running || stdin == nil {
						return ToolResult{}, errors.New("sessão não está em execução")
					}
					in := strArg(a, "input")
					if boolArg(a, "append_newline", true) && !strings.HasSuffix(in, "\n") {
						in += "\n"
					}
					n, err := io.WriteString(stdin, in)
					if err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: %d bytes enviados para %s", n, s.ID)), nil
				case "stop":
					id := strArg(a, "session_id")
					if err := mgr.Stop(id); err != nil {
						return ToolResult{}, err
					}
					return textResult("ok: sessão encerrada " + id), nil
				default:
					return ToolResult{}, errors.New(`action deve ser "list", "output", "input" ou "stop"`)
				}
			},
		},
		{
			Name:        "kill_process",
			Description: "Encerra um processo (e filhos) pelo PID.",
			InputSchema: map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{"pid": map[string]interface{}{"type": "number"}},
				"required":   []string{"pid"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				pid := intArg(a, "pid", 0)
				if pid <= 0 {
					return ToolResult{}, errors.New("PID inválido")
				}
				cmd := exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F")
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				if out, err := cmd.CombinedOutput(); err != nil {
					return ToolResult{}, fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
				}
				return textResult(fmt.Sprintf("ok: processo %d encerrado", pid)), nil
			},
		},
	}
}
