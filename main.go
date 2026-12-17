package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

type AppController struct {
	cfg     *Config
	cfgPath string
	mcp     *MCPServer
	funnel  *TailscaleFunnel
	mu        sync.Mutex
	running   bool
	startedAt time.Time
	localS    *http.Server
	localLn   net.Listener
}

func (a *AppController) UptimeSec() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.running || a.startedAt.IsZero() {
		return 0
	}
	return int64(time.Since(a.startedAt).Seconds())
}

func (a *AppController) IsRunning() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running
}

func (a *AppController) StartMCP() {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return
	}
	addr := fmt.Sprintf("%s:%d", a.cfg.Host, a.cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		a.mu.Unlock()
		pushUILog("Erro porta local " + addr + ": " + err.Error())
		return
	}
	hs := &http.Server{Handler: a.mcp.Handler()}
	a.localLn = ln
	a.localS = hs
	a.running = true
	a.startedAt = time.Now()
	a.mu.Unlock()

	go func() {
		_ = hs.Serve(ln)
	}()

	pushUILog(fmt.Sprintf("MCP local ativo em http://%s/mcp", addr))
	a.funnel.Start()
	if activeUI != nil {
		activeUI.notifyRefresh()
	}
}

func (a *AppController) StopMCP() {
	a.mu.Lock()
	hs := a.localS
	ln := a.localLn
	a.localS = nil
	a.localLn = nil
	a.running = false
	a.startedAt = time.Time{}
	a.mu.Unlock()

	if hs != nil {
		_ = hs.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
	a.funnel.Stop()
	if a.mcp != nil {
		a.mcp.Close()
	}
	pushUILog("MCP parado.")
	if activeUI != nil {
		activeUI.notifyRefresh()
	}
}

func pushUILog(msg string) {
	if activeUI != nil {
		activeUI.setLog(msg)
		activeUI.notifyRefresh()
	}
}

func (a *AppController) RotateToken() error {
	a.mu.Lock()
	newTok := randomHex(24)
	a.cfg.Token = newTok
	err := saveConfig(a.cfgPath, a.cfg)
	a.mu.Unlock()
	if err != nil {
		return err
	}
	a.funnel.UpdateTokenURL()
	pushUILog("Nova URL e token gerados (link antigo invalidado).")
	return nil
}

func main() {
	cfgPath := defaultConfigPath()
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		os.Exit(1)
	}

	app := &AppController{cfg: cfg, cfgPath: cfgPath}
	app.mcp = NewMCPServer(cfg, cfgPath, func(msg string) {
		pushUILog("Chamada " + msg)
	})
	app.funnel = NewTailscaleFunnel(
		cfg,
		app.mcp.Handler(),
		func(st TunnelStatus) {
			if activeUI != nil {
				activeUI.notifyRefresh()
			}
		},
		func(msg string) {
			pushUILog(msg)
		},
	)

	runNativeUI(app)
}
