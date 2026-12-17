//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func svcStateName(st svc.State) string {
	switch st {
	case svc.Stopped:
		return "stopped"
	case svc.StartPending:
		return "start_pending"
	case svc.StopPending:
		return "stop_pending"
	case svc.Running:
		return "running"
	case svc.ContinuePending:
		return "continue_pending"
	case svc.PausePending:
		return "pause_pending"
	case svc.Paused:
		return "paused"
	default:
		return fmt.Sprintf("unknown(%d)", st)
	}
}

func stopServiceAndWait(s *mgr.Service) error {
	status, err := s.Control(svc.Stop)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	for status.State != svc.Stopped && time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		status, err = s.Query()
		if err != nil {
			return err
		}
	}
	if status.State != svc.Stopped {
		return errors.New("serviço não parou no tempo limite")
	}
	return nil
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func buildSystemAndNetTools(sessMgr *SessionManager) []ToolDef {
	return []ToolDef{
		{
			Name:        "system_info",
			Description: "Informações completas do sistema: OS, arquitetura, CPU%, RAM, discos, GPUs, uptime e host.",
			InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				host, _ := os.Hostname()
				home, _ := os.UserHomeDir()
				cwd, _ := os.Getwd()
				res := map[string]interface{}{
					"os":       runtime.GOOS,
					"arch":     runtime.GOARCH,
					"cpus":     runtime.NumCPU(),
					"hostname": host,
					"home":     home,
					"cwd":      cwd,
				}
				for k, v := range nativeSystemStats() {
					res[k] = v
				}
				b, _ := json.Marshal(res)
				return textResult(string(b)), nil
			},
		},
		{
			Name:        "list_processes",
			Description: "Lista processos em execução (nativo Win32) ordenados por RAM com PID, PPID, nome, CPU, RAM e threads.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"filter": map[string]interface{}{"type": "string"},
					"limit":  map[string]interface{}{"type": "number"},
				},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				limit := intArg(a, "limit", 100)
				if limit <= 0 || limit > 1000 {
					limit = 100
				}
				procs, err := nativeListProcesses(strArg(a, "filter"), limit)
				if err != nil {
					return ToolResult{}, err
				}
				lines := make([]string, 0, len(procs))
				for _, p := range procs {
					lines = append(lines, fmt.Sprintf("PID=%d | PPID=%d | Name=%s | CPU=%.2fs | RAM=%.1fMB | Threads=%d",
						p.PID, p.PPID, p.Name, p.CPUSec, p.RAMMB, p.Threads))
				}
				return textResult(strings.Join(lines, "\n")), nil
			},
		},
		{
			Name:        "windows_service",
			Description: "Consulta ou controla serviços do Windows: list, status, start, stop, restart.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{"type": "string", "enum": []string{"list", "status", "start", "stop", "restart"}},
					"name":   map[string]interface{}{"type": "string"},
					"filter": map[string]interface{}{"type": "string"},
					"limit":  map[string]interface{}{"type": "number"},
				},
				"required": []string{"action"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				act := strArg(a, "action")
				if act == "list" || act == "status" {
					m, err := mgr.Connect()
					if err != nil {
						// Fallback somente leitura se SCM recusar Connect padrão
						if act == "list" {
							ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
							defer cancel()
							_, out, perr := runCommandSync(ctx, "Get-Service | Select-Object -First 200 Name,Status,DisplayName | ConvertTo-Json -Compress", "", "powershell")
							if perr == nil {
								return textResult(out), nil
							}
						}
						return ToolResult{}, err
					}
					defer m.Disconnect()

					if act == "status" {
						name := strArg(a, "name")
						if name == "" {
							return ToolResult{}, errors.New("name obrigatório")
						}
						s, err := m.OpenService(name)
						if err != nil {
							return ToolResult{}, err
						}
						defer s.Close()
						st, err := s.Query()
						if err != nil {
							return ToolResult{}, err
						}
						cfg, _ := s.Config()
						b, _ := json.Marshal(map[string]interface{}{
							"name":         name,
							"state":        svcStateName(st.State),
							"pid":          st.ProcessId,
							"display_name": cfg.DisplayName,
							"binary_path":  cfg.BinaryPathName,
						})
						return textResult(string(b)), nil
					}

					names, err := m.ListServices()
					if err != nil {
						return ToolResult{}, err
					}
					filter := strings.ToLower(strings.TrimSpace(strArg(a, "filter")))
					limit := intArg(a, "limit", 100)
					if limit <= 0 || limit > 500 {
						limit = 100
					}
					var items []map[string]interface{}
					for _, n := range names {
						if filter != "" && !strings.Contains(strings.ToLower(n), filter) {
							continue
						}
						s, err := m.OpenService(n)
						if err != nil {
							continue
						}
						st, qerr := s.Query()
						cfg, _ := s.Config()
						s.Close()
						if qerr != nil {
							continue
						}
						items = append(items, map[string]interface{}{
							"name":         n,
							"state":        svcStateName(st.State),
							"pid":          st.ProcessId,
							"display_name": cfg.DisplayName,
						})
						if len(items) >= limit {
							break
						}
					}
					b, _ := json.Marshal(items)
					return textResult(string(b)), nil
				}

				name := strArg(a, "name")
				if name == "" {
					return ToolResult{}, errors.New("name obrigatório")
				}
				m, err := mgr.Connect()
				if err != nil {
					return ToolResult{}, err
				}
				defer m.Disconnect()
				s, err := m.OpenService(name)
				if err != nil {
					return ToolResult{}, err
				}
				defer s.Close()

				switch act {
				case "start":
					if err := s.Start(); err != nil {
						return ToolResult{}, err
					}
					return textResult("ok: serviço iniciado " + name), nil
				case "stop":
					if err := stopServiceAndWait(s); err != nil {
						return ToolResult{}, err
					}
					return textResult("ok: serviço parado " + name), nil
				case "restart":
					st, err := s.Query()
					if err == nil && st.State != svc.Stopped {
						if err := stopServiceAndWait(s); err != nil {
							return ToolResult{}, err
						}
					}
					if err := s.Start(); err != nil {
						return ToolResult{}, err
					}
					return textResult("ok: serviço reiniciado " + name), nil
				default:
					return ToolResult{}, errors.New("action inválida")
				}
			},
		},
		{
			Name:        "windows_tasks",
			Description: "Lista/controla Tarefas Agendadas e programas de inicialização (list, run, enable, disable, startup_list).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{"type": "string", "enum": []string{"list", "run", "enable", "disable", "startup_list"}},
					"name":   map[string]interface{}{"type": "string"},
					"filter": map[string]interface{}{"type": "string"},
					"limit":  map[string]interface{}{"type": "number"},
				},
				"required": []string{"action"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				act := strArg(a, "action")
				if act == "startup_list" {
					var entries []map[string]string
					paths := []struct {
						root registry.Key
						hive string
						sub  string
					}{
						{registry.CURRENT_USER, "HKCU", `Software\Microsoft\Windows\CurrentVersion\Run`},
						{registry.LOCAL_MACHINE, "HKLM", `Software\Microsoft\Windows\CurrentVersion\Run`},
						{registry.LOCAL_MACHINE, "HKLM", `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`},
					}
					for _, rp := range paths {
						k, err := registry.OpenKey(rp.root, rp.sub, registry.QUERY_VALUE)
						if err != nil {
							continue
						}
						names, _ := k.ReadValueNames(-1)
						for _, n := range names {
							val, _, err := k.GetStringValue(n)
							if err == nil {
								entries = append(entries, map[string]string{
									"hive":    rp.hive,
									"name":    n,
									"command": val,
								})
							}
						}
						k.Close()
					}
					b, _ := json.Marshal(entries)
					return textResult(string(b)), nil
				}

				limit := intArg(a, "limit", 60)
				if limit <= 0 || limit > 300 {
					limit = 60
				}
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()

				var ps string
				switch act {
				case "list":
					flt := strArg(a, "filter")
					where := ""
					if flt != "" {
						where = fmt.Sprintf(" | Where-Object { $_.TaskName -like %s -or $_.TaskPath -like %s }", psQuote("*"+flt+"*"), psQuote("*"+flt+"*"))
					}
					ps = fmt.Sprintf("Get-ScheduledTask%s | Select-Object -First %d TaskName,TaskPath,State | ConvertTo-Json -Compress", where, limit)
				case "run", "enable", "disable":
					name := strArg(a, "name")
					if name == "" {
						return ToolResult{}, errors.New("name obrigatório")
					}
					verb := map[string]string{"run": "Start-ScheduledTask", "enable": "Enable-ScheduledTask", "disable": "Disable-ScheduledTask"}[act]
					ps = fmt.Sprintf("%s -TaskName %s | Out-Null; 'ok'", verb, psQuote(name))
				default:
					return ToolResult{}, errors.New("action inválida")
				}
				code, out, err := runCommandSync(ctx, ps, "", "powershell")
				if err != nil {
					return ToolResult{}, err
				}
				if code != 0 {
					return ToolResult{}, errors.New(strings.TrimSpace(out))
				}
				return textResult(strings.TrimSpace(out)), nil
			},
		},
		{
			Name:        "event_logs",
			Description: "Consulta logs recentes do Event Viewer (System, Application, Security).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"log":   map[string]interface{}{"type": "string"},
					"level": map[string]interface{}{"type": "string", "enum": []string{"all", "critical", "error", "warning", "information"}},
					"hours": map[string]interface{}{"type": "number"},
					"limit": map[string]interface{}{"type": "number"},
				},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				logName := strArg(a, "log")
				if logName == "" {
					logName = "System"
				}
				hours := intArg(a, "hours", 24)
				if hours <= 0 || hours > 720 {
					hours = 24
				}
				limit := intArg(a, "limit", 50)
				if limit <= 0 || limit > 200 {
					limit = 50
				}
				lvlMap := map[string]int{"critical": 1, "error": 2, "warning": 3, "information": 4}
				lvlClause := ""
				if lvl, ok := lvlMap[strings.ToLower(strArg(a, "level"))]; ok {
					lvlClause = fmt.Sprintf("; Level=%d", lvl)
				}
				ps := fmt.Sprintf(`Get-WinEvent -FilterHashtable @{LogName=%s; StartTime=(Get-Date).AddHours(-%d)%s} -MaxEvents %d -ErrorAction SilentlyContinue | Select-Object TimeCreated,Id,LevelDisplayName,ProviderName,@{N='Message';E={($_.Message -replace '\s+',' ').Substring(0,[Math]::Min(240,$_.Message.Length))}} | ConvertTo-Json -Compress`,
					psQuote(logName), hours, lvlClause, limit)
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				code, out, err := runCommandSync(ctx, ps, "", "powershell")
				if err != nil {
					return ToolResult{}, err
				}
				if code != 0 && strings.TrimSpace(out) != "" {
					return ToolResult{}, errors.New(strings.TrimSpace(out))
				}
				if strings.TrimSpace(out) == "" {
					return textResult("[]"), nil
				}
				return textResult(strings.TrimSpace(out)), nil
			},
		},
		{
			Name:        "network_diag",
			Description: "Diagnóstico de rede: interfaces, ports (portas abertas), ping (TCP/ICMP), dns, proxy ou public_ip.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{"type": "string", "enum": []string{"interfaces", "ports", "ping", "dns", "proxy", "public_ip"}},
					"host":   map[string]interface{}{"type": "string"},
					"port":   map[string]interface{}{"type": "number"},
					"count":  map[string]interface{}{"type": "number"},
				},
				"required": []string{"action"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				switch strArg(a, "action") {
				case "interfaces":
					ifaces, err := net.Interfaces()
					if err != nil {
						return ToolResult{}, err
					}
					var out []map[string]interface{}
					for _, iface := range ifaces {
						addrs, _ := iface.Addrs()
						var ips []string
						for _, ad := range addrs {
							ips = append(ips, ad.String())
						}
						out = append(out, map[string]interface{}{
							"name":  iface.Name,
							"up":    iface.Flags&net.FlagUp != 0,
							"mac":   iface.HardwareAddr.String(),
							"addrs": ips,
						})
					}
					b, _ := json.Marshal(out)
					return textResult(string(b)), nil
				case "ports":
					ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
					defer cancel()
					ps := `Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue | Select-Object LocalAddress,LocalPort,OwningProcess,@{N='Process';E={(Get-Process -Id $_.OwningProcess -ErrorAction SilentlyContinue).ProcessName}} | Sort-Object LocalPort | ConvertTo-Json -Compress`
					_, out, err := runCommandSync(ctx, ps, "", "powershell")
					if err != nil {
						return ToolResult{}, err
					}
					return textResult(strings.TrimSpace(out)), nil
				case "ping":
					host := strArg(a, "host")
					if host == "" {
						return ToolResult{}, errors.New("host obrigatório")
					}
					port := intArg(a, "port", 0)
					if port > 0 {
						start := time.Now()
						conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), 4*time.Second)
						lat := time.Since(start)
						if err != nil {
							return ToolResult{}, err
						}
						conn.Close()
						b, _ := json.Marshal(map[string]interface{}{"host": host, "port": port, "ok": true, "latency_ms": lat.Milliseconds()})
						return textResult(string(b)), nil
					}
					cnt := intArg(a, "count", 4)
					if cnt <= 0 || cnt > 10 {
						cnt = 4
					}
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					cmd := exec.CommandContext(ctx, "ping", "-n", fmt.Sprintf("%d", cnt), host)
					cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
					out, err := cmd.CombinedOutput()
					if err != nil && len(out) == 0 {
						return ToolResult{}, err
					}
					return textResult(string(out)), nil
				case "dns":
					host := strArg(a, "host")
					if host == "" {
						return ToolResult{}, errors.New("host obrigatório")
					}
					ips, err := net.LookupHost(host)
					if err != nil {
						return ToolResult{}, err
					}
					cname, _ := net.LookupCNAME(host)
					b, _ := json.Marshal(map[string]interface{}{"host": host, "ips": ips, "cname": cname})
					return textResult(string(b)), nil
				case "proxy":
					k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
					if err != nil {
						return ToolResult{}, err
					}
					defer k.Close()
					en, _, _ := k.GetIntegerValue("ProxyEnable")
					srv, _, _ := k.GetStringValue("ProxyServer")
					ov, _, _ := k.GetStringValue("ProxyOverride")
					pac, _, _ := k.GetStringValue("AutoConfigURL")
					b, _ := json.Marshal(map[string]interface{}{
						"enabled":  en != 0,
						"server":   srv,
						"override": ov,
						"pac_url":  pac,
						"env_http": os.Getenv("HTTP_PROXY"),
						"env_https": os.Getenv("HTTPS_PROXY"),
					})
					return textResult(string(b)), nil
				case "public_ip":
					cli := &http.Client{Timeout: 5 * time.Second}
					resp, err := cli.Get("https://api.ipify.org")
					if err != nil {
						return ToolResult{}, err
					}
					defer resp.Body.Close()
					body, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
					return textResult(strings.TrimSpace(string(body))), nil
				default:
					return ToolResult{}, errors.New("action inválida")
				}
			},
		},
		{
			Name:        "dev_env",
			Description: "Detecta SDKs, linguagens e ferramentas de desenvolvimento instaladas no Windows e sessões ativas.",
			InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				probes := []struct {
					name string
					bin  string
					args []string
				}{
					{"git", "git", []string{"--version"}},
					{"go", "go", []string{"version"}},
					{"node", "node", []string{"-v"}},
					{"npm", "npm", []string{"-v"}},
					{"pnpm", "pnpm", []string{"-v"}},
					{"python", "python", []string{"--version"}},
					{"uv", "uv", []string{"--version"}},
					{"docker", "docker", []string{"--version"}},
					{"rustc", "rustc", []string{"--version"}},
					{"dotnet", "dotnet", []string{"--version"}},
					{"java", "java", []string{"-version"}},
					{"winget", "winget", []string{"--version"}},
					{"code", "code", []string{"--version"}},
				}
				results := make(map[string]string, len(probes))
				var mu sync.Mutex
				var wg sync.WaitGroup
				for _, p := range probes {
					wg.Add(1)
					go func(pr struct {
						name string
						bin  string
						args []string
					}) {
						defer wg.Done()
						path, err := exec.LookPath(pr.bin)
						if err != nil {
							return
						}
						ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
						defer cancel()
						cmd := exec.CommandContext(ctx, path, pr.args...)
						cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
						out, err := cmd.CombinedOutput()
						ver := strings.TrimSpace(strings.Split(string(out), "\n")[0])
						if err != nil && ver == "" {
							ver = path
						}
						mu.Lock()
						results[pr.name] = ver
						mu.Unlock()
					}(p)
				}
				wg.Wait()
				b, _ := json.Marshal(map[string]interface{}{
					"tools":           results,
					"active_sessions": len(sessMgr.List()),
				})
				return textResult(string(b)), nil
			},
		},
	}
}
