//go:build windows

package main

import (
	_ "embed"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
)

//go:embed ui.html
var uiHTML string

var (
	modDwmapi               = syscall.NewLazyDLL("dwmapi.dll")
	procDwmSetWindowAttr    = modDwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrame      = modDwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procGetWindowLongPtrW   = modUser32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW   = modUser32.NewProc("SetWindowLongPtrW")
	procSetWindowPos        = modUser32.NewProc("SetWindowPos")
	procShowWindowUI        = modUser32.NewProc("ShowWindow")
	procReleaseCaptureUI    = modUser32.NewProc("ReleaseCapture")
	procSendMessageUI       = modUser32.NewProc("SendMessageW")
	procSetWindowRgnUI      = modUser32.NewProc("SetWindowRgn")
	procCreateRoundRectRgnU = modGdi32.NewProc("CreateRoundRectRgn")
)

type UIState struct {
	Running     bool   `json:"running"`
	TunnelState string `json:"tunnelState"`
	AuthURL     string `json:"authUrl"`
	MCPURL      string `json:"mcpUrl"`
	TokenURL    string `json:"tokenUrl"`
	Token       string `json:"token"`
	Error       string `json:"error"`
	Logs        string `json:"logs"`
}

type NativeUI struct {
	app   *AppController
	wv    webview2.WebView
	logMu sync.Mutex
	logs  []string
}

var activeUI *NativeUI

func openBrowser(url string) {
	if url != "" {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}
}

func (ui *NativeUI) setLog(line string) {
	ui.logMu.Lock()
	ui.logs = append(ui.logs, line)
	if len(ui.logs) > 20 {
		ui.logs = ui.logs[len(ui.logs)-20:]
	}
	ui.logMu.Unlock()
}

func (ui *NativeUI) getLogText() string {
	ui.logMu.Lock()
	defer ui.logMu.Unlock()
	if len(ui.logs) == 0 {
		return "Pronto. Clique em 'Iniciar MCP' para conectar."
	}
	return strings.Join(ui.logs, "\n")
}

func (ui *NativeUI) notifyRefresh() {
	if ui != nil && ui.wv != nil {
		ui.wv.Dispatch(func() {
			ui.wv.Eval("window.__refresh && window.__refresh()")
		})
	}
}

func applyLumaWindowChrome(hwnd uintptr, w, h int) {
	if hwnd == 0 {
		return
	}
	// Remove borda/barra nativa do Windows (igual DESIGN_SYSTEM.md 4.1)
	const gwlStyle = ^uintptr(15) // -16
	const wsStrip = uintptr(0x00C00000 | 0x00080000 | 0x00040000 | 0x00010000) // WS_CAPTION|WS_SYSMENU|WS_THICKFRAME|WS_MAXIMIZEBOX
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlStyle)
	_, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlStyle, style&^wsStrip)
	_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(w), uintptr(h), 0x0002|0x0004|0x0020) // SWP_NOMOVE|SWP_NOZORDER|SWP_FRAMECHANGED

	dark := uint32(1)
	round := uint32(2) // DWMWCP_ROUND
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, 33, uintptr(unsafe.Pointer(&round)), 4)

	margins := [4]int32{-1, -1, -1, -1}
	_, _, _ = procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&margins[0])))

	rgn, _, _ := procCreateRoundRectRgnU.Call(0, 0, uintptr(w+1), uintptr(h+1), 24, 24)
	_, _, _ = procSetWindowRgnUI.Call(hwnd, rgn, 1)
}

func runNativeUI(app *AppController) {
	const winW, winH = 400, 520
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "Luma MCP Commander",
			Width:  winW,
			Height: winH,
			IconId: 1,
			Center: true,
		},
	})
	if w == nil {
		return
	}
	defer w.Destroy()

	ui := &NativeUI{app: app, wv: w}
	activeUI = ui

	w.SetSize(winW, winH, webview2.HintFixed)
	hwnd := uintptr(w.Window())
	applyLumaWindowChrome(hwnd, winW, winH)

	_ = w.Bind("dragWindow", func() {
		w.Dispatch(func() {
			_, _, _ = procReleaseCaptureUI.Call()
			_, _, _ = procSendMessageUI.Call(hwnd, 0x00A1, 2, 0) // WM_NCLBUTTONDOWN, HTCAPTION
		})
	})
	_ = w.Bind("minimizeWindow", func() {
		w.Dispatch(func() {
			_, _, _ = procShowWindowUI.Call(hwnd, 6) // SW_MINIMIZE
		})
	})
	_ = w.Bind("closeWindow", func() {
		w.Terminate()
	})
	_ = w.Bind("getState", func() UIState {
		st := app.funnel.Status()
		return UIState{
			Running:     app.IsRunning(),
			TunnelState: st.State,
			AuthURL:     st.AuthURL,
			MCPURL:      st.MCPURL,
			TokenURL:    st.TokenURL,
			Token:       app.cfg.Token,
			Error:       st.Error,
			Logs:        ui.getLogText(),
		}
	})
	_ = w.Bind("startMCP", func() {
		app.StartMCP()
	})
	_ = w.Bind("stopMCP", func() {
		app.StopMCP()
	})
	_ = w.Bind("loginTailscale", func() {
		if st := app.funnel.Status(); st.AuthURL != "" {
			openBrowser(st.AuthURL)
		}
	})
	_ = w.Bind("copyText", func(text string) error {
		return setClipboardText(text)
	})
	_ = w.Bind("rotateToken", func() error {
		return app.RotateToken()
	})

	w.SetHtml(uiHTML)
	w.Run()
	app.StopMCP()
}
