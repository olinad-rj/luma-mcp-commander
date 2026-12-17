//go:build windows

package main

import (
	_ "embed"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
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
	procSetWindowRgnUI       = modUser32.NewProc("SetWindowRgn")
	procCreateRoundRectRgnU  = modGdi32.NewProc("CreateRoundRectRgn")
	procCreateSolidBrushUI   = modGdi32.NewProc("CreateSolidBrush")
	procSetClassLongPtrWUI   = modUser32.NewProc("SetClassLongPtrW")
	procSetWindowsHookExWUI  = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx  = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookExUI     = modUser32.NewProc("CallNextHookEx")
	procSetForegroundWinUI   = modUser32.NewProc("SetForegroundWindow")
	procGetCurrentThreadIDUI = modKernel32.NewProc("GetCurrentThreadId")
)

type cbtCreateWnd struct {
	Lpcs            *createStructW
	HwndInsertAfter uintptr
}

type createStructW struct {
	LpCreateParams uintptr
	HInstance      uintptr
	HMenu          uintptr
	HwndParent     uintptr
	Cy             int32
	Cx             int32
	Y              int32
	X              int32
	Style          int32
	LpszName       uintptr
	LpszClass      uintptr
	DwExStyle      uint32
}

type UIState struct {
	Running     bool   `json:"running"`
	TunnelState string `json:"tunnelState"`
	AuthURL     string `json:"authUrl"`
	PublicURL   string `json:"publicUrl"`
	MCPURL      string `json:"mcpUrl"`
	TokenURL    string `json:"tokenUrl"`
	Token       string `json:"token"`
	Error       string `json:"error"`
	Logs        string `json:"logs"`
	Expanded    bool   `json:"expanded"`
	ToolCount   int    `json:"toolCount"`
	CallCount   int64  `json:"callCount"`
	UptimeSec   int64  `json:"uptimeSec"`
}

type NativeUI struct {
	app      *AppController
	wv       webview2.WebView
	logMu    sync.Mutex
	logs     []string
	expanded bool
}

var activeUI *NativeUI

func openBrowser(url string) {
	if url != "" {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}
}

func (ui *NativeUI) setLog(line string) {
	stamped := "[" + time.Now().Format("15:04:05") + "] " + line
	ui.logMu.Lock()
	ui.logs = append(ui.logs, stamped)
	if len(ui.logs) > 300 {
		ui.logs = ui.logs[len(ui.logs)-300:]
	}
	ui.logMu.Unlock()
}

func (ui *NativeUI) clearLogs() {
	ui.logMu.Lock()
	ui.logs = nil
	ui.logMu.Unlock()
}

func (ui *NativeUI) getLogText() string {
	ui.logMu.Lock()
	defer ui.logMu.Unlock()
	if len(ui.logs) == 0 {
		return ""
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
	const gwlStyle = ^uintptr(15) // -16
	const wsStrip = uintptr(0x00C00000 | 0x00080000 | 0x00040000 | 0x00010000)
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlStyle)
	_, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlStyle, style&^wsStrip)
	_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(w), uintptr(h), 0x0002|0x0004|0x0020)

	dark := uint32(1)
	round := uint32(2) // DWMWCP_ROUND
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, 33, uintptr(unsafe.Pointer(&round)), 4)

	margins := [4]int32{-1, -1, -1, -1}
	_, _, _ = procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&margins[0])))

	rgn, _, _ := procCreateRoundRectRgnU.Call(0, 0, uintptr(w+1), uintptr(h+1), 32, 32)
	_, _, _ = procSetWindowRgnUI.Call(hwnd, rgn, 1)
}

func runNativeUI(app *AppController) {
	const (
		compactW, compactH   = 420, 600
		expandedW, expandedH = 620, 760
	)
	// Evita flash branco do WebView2 antes do primeiro paint do HTML
	_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "FF0E1116")
	darkBrush, _, _ := procCreateSolidBrushUI.Call(0x0016110E) // COLORREF BGR de #0E1116

	var hookHandle uintptr
	var mainHWND uintptr
	cbtProc := syscall.NewCallback(func(nCode int32, wParam, lParam uintptr) uintptr {
		if nCode == 3 && mainHWND == 0 && lParam != 0 { // HCBT_CREATEWND
			cbt := (*cbtCreateWnd)(unsafe.Pointer(lParam))
			if cbt.Lpcs != nil && cbt.Lpcs.HwndParent == 0 && (uint32(cbt.Lpcs.Style)&0x40000000) == 0 {
				mainHWND = wParam
				// Cria fora da tela até o WebView2 terminar de renderizar (zero flash)
				cbt.Lpcs.X = -32000
				cbt.Lpcs.Y = -32000
				if darkBrush != 0 {
					_, _, _ = procSetClassLongPtrWUI.Call(wParam, ^uintptr(9), darkBrush) // GCLP_HBRBACKGROUND
				}
			}
		}
		ret, _, _ := procCallNextHookExUI.Call(hookHandle, uintptr(nCode), wParam, lParam)
		return ret
	})
	tid, _, _ := procGetCurrentThreadIDUI.Call()
	hookHandle, _, _ = procSetWindowsHookExWUI.Call(5, cbtProc, 0, tid) // WH_CBT

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "Luma MCP Commander",
			Width:  compactW,
			Height: compactH,
			IconId: 1,
			Center: false,
		},
	})
	if hookHandle != 0 {
		_, _, _ = procUnhookWindowsHookEx.Call(hookHandle)
	}
	if w == nil {
		return
	}
	defer w.Destroy()

	ui := &NativeUI{app: app, wv: w}
	activeUI = ui

	hwnd := uintptr(w.Window())
	if darkBrush != 0 {
		_, _, _ = procSetClassLongPtrWUI.Call(hwnd, ^uintptr(9), darkBrush)
	}
	w.SetSize(compactW, compactH, webview2.HintFixed)
	applyLumaWindowChrome(hwnd, compactW, compactH)

	var revealOnce sync.Once
	revealWindow := func() {
		revealOnce.Do(func() {
			w.Dispatch(func() {
				sw, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
				sh, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
				cx := (int(sw) - compactW) / 2
				cy := (int(sh) - compactH) / 2
				if cx < 0 {
					cx = 0
				}
				if cy < 0 {
					cy = 0
				}
				_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(cx), uintptr(cy), compactW, compactH, 0x0004|0x0040) // SWP_NOZORDER|SWP_SHOWWINDOW
				_, _, _ = procSetForegroundWinUI.Call(hwnd)
			})
		})
	}
	time.AfterFunc(1500*time.Millisecond, revealWindow)

	_ = w.Bind("uiReady", func() {
		revealWindow()
	})

	_ = w.Bind("dragWindow", func() {
		w.Dispatch(func() {
			_, _, _ = procReleaseCaptureUI.Call()
			_, _, _ = procSendMessageUI.Call(hwnd, 0x00A1, 2, 0)
		})
	})
	_ = w.Bind("minimizeWindow", func() {
		w.Dispatch(func() {
			_, _, _ = procShowWindowUI.Call(hwnd, 6)
		})
	})
	_ = w.Bind("closeWindow", func() {
		w.Terminate()
	})
	_ = w.Bind("getState", func() UIState {
		st := app.funnel.Status()
		ui.logMu.Lock()
		exp := ui.expanded
		ui.logMu.Unlock()
		return UIState{
			Running:     app.IsRunning(),
			TunnelState: st.State,
			AuthURL:     st.AuthURL,
			PublicURL:   st.PublicURL,
			MCPURL:      st.MCPURL,
			TokenURL:    st.TokenURL,
			Token:       app.cfg.Token,
			Error:       st.Error,
			Logs:        ui.getLogText(),
			Expanded:    exp,
			ToolCount:   len(app.mcp.tools),
			CallCount:   app.mcp.CallCount(),
			UptimeSec:   app.UptimeSec(),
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
	_ = w.Bind("clearLogs", func() {
		ui.clearLogs()
		ui.notifyRefresh()
	})
	_ = w.Bind("toggleExpand", func() bool {
		ui.logMu.Lock()
		ui.expanded = !ui.expanded
		exp := ui.expanded
		ui.logMu.Unlock()

		nw, nh := compactW, compactH
		if exp {
			nw, nh = expandedW, expandedH
		}
		w.Dispatch(func() {
			w.SetSize(nw, nh, webview2.HintFixed)
			applyLumaWindowChrome(hwnd, nw, nh)
		})
		return exp
	})
	_ = w.Bind("rotateToken", func() error {
		return app.RotateToken()
	})

	w.SetHtml(uiHTML)
	w.Run()
	app.StopMCP()
}
