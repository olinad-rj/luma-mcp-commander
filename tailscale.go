package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tailscale.com/tsnet"
)

type TunnelStatus struct {
	State     string // stopped | starting | auth_needed | online | error
	AuthURL   string
	PublicURL string
	MCPURL    string
	TokenURL  string
	Error     string
}

type TailscaleFunnel struct {
	cfg      *Config
	handler  http.Handler
	onChange func(TunnelStatus)
	onLog    func(string)

	mu     sync.Mutex
	srv    *tsnet.Server
	ln     net.Listener
	httpS  *http.Server
	cancel context.CancelFunc
	status TunnelStatus
}

func NewTailscaleFunnel(cfg *Config, handler http.Handler, onChange func(TunnelStatus), onLog func(string)) *TailscaleFunnel {
	return &TailscaleFunnel{
		cfg:      cfg,
		handler:  handler,
		onChange: onChange,
		onLog:    onLog,
		status:   TunnelStatus{State: "stopped"},
	}
}

func (t *TailscaleFunnel) Status() TunnelStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

func (t *TailscaleFunnel) UpdateTokenURL() {
	t.mu.Lock()
	st := t.status
	if st.State == "online" && st.PublicURL != "" {
		st.TokenURL = fmt.Sprintf("%s/mcp/%s", st.PublicURL, t.cfg.Token)
		t.status = st
	}
	t.mu.Unlock()
	if t.onChange != nil {
		t.onChange(st)
	}
}

func (t *TailscaleFunnel) log(msg string) {
	if t.onLog != nil {
		t.onLog(msg)
	}
}

func (t *TailscaleFunnel) emit(st TunnelStatus) {
	t.mu.Lock()
	t.status = st
	t.mu.Unlock()
	if t.onChange != nil {
		t.onChange(st)
	}
}

func (t *TailscaleFunnel) Start() {
	t.Stop()
	ctx, cancel := context.WithCancel(context.Background())

	stateDir := filepath.Join(exeDir(), "tsnet-state")
	_ = os.MkdirAll(stateDir, 0700)

	srv := &tsnet.Server{
		Hostname: t.cfg.Hostname,
		Dir:      stateDir,
		Logf:     func(string, ...any) {},
	}

	t.mu.Lock()
	t.srv = srv
	t.cancel = cancel
	t.mu.Unlock()

	t.emit(TunnelStatus{State: "starting"})
	t.log("Iniciando nó Tailscale (" + t.cfg.Hostname + ")...")

	go func() {
		if err := srv.Start(); err != nil {
			if ctx.Err() == nil {
				t.emit(TunnelStatus{State: "error", Error: err.Error()})
				t.log("Erro ao iniciar Tailscale: " + err.Error())
			}
			return
		}

		lc, err := srv.LocalClient()
		if err != nil {
			if ctx.Err() == nil {
				t.emit(TunnelStatus{State: "error", Error: err.Error()})
				t.log("Erro LocalClient: " + err.Error())
			}
			return
		}

		openedAuth := ""
		for {
			if ctx.Err() != nil {
				return
			}
			st, err := lc.Status(ctx)
			if err == nil {
				if st.AuthURL != "" {
					if openedAuth != st.AuthURL {
						openedAuth = st.AuthURL
						t.emit(TunnelStatus{State: "auth_needed", AuthURL: st.AuthURL})
						t.log("Login necessário: clique em 'Login Tailscale'")
					}
				} else if st.BackendState == "Running" {
					break
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(700 * time.Millisecond):
			}
		}

		t.log("Tailscale conectado! Ativando Funnel HTTPS (:443)...")
		ln, err := srv.ListenFunnel("tcp", ":443")
		if err != nil {
			if ctx.Err() == nil {
				t.emit(TunnelStatus{State: "error", Error: err.Error()})
				t.log("Erro no Funnel: " + err.Error())
			}
			return
		}

		fqdn := ""
		if st, err := lc.Status(ctx); err == nil && st.Self != nil {
			fqdn = strings.TrimSuffix(st.Self.DNSName, ".")
		}
		if fqdn == "" {
			fqdn = t.cfg.Hostname + ".ts.net"
		}
		pub := "https://" + fqdn

		hs := &http.Server{Handler: t.handler}
		t.mu.Lock()
		t.ln = ln
		t.httpS = hs
		t.mu.Unlock()

		t.emit(TunnelStatus{
			State:     "online",
			PublicURL: pub,
			MCPURL:    pub + "/mcp",
			TokenURL:  fmt.Sprintf("%s/mcp/%s", pub, t.cfg.Token),
		})
		t.log("Online! MCP pronto em " + pub + "/mcp")

		if err := hs.Serve(ln); err != nil && ctx.Err() == nil && err != http.ErrServerClosed {
			t.emit(TunnelStatus{State: "error", Error: err.Error()})
			t.log("Erro HTTP Funnel: " + err.Error())
		}
	}()
}

func (t *TailscaleFunnel) Stop() {
	t.mu.Lock()
	cancel := t.cancel
	hs := t.httpS
	ln := t.ln
	srv := t.srv
	t.cancel = nil
	t.httpS = nil
	t.ln = nil
	t.srv = nil
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if hs != nil {
		_ = hs.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
	if srv != nil {
		_ = srv.Close()
	}
	t.emit(TunnelStatus{State: "stopped"})
}
