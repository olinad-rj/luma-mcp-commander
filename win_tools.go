//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modPsapi    = syscall.NewLazyDLL("psapi.dll")

	procSetProcessDPIAware   = modUser32.NewProc("SetProcessDPIAware")
	procGetSystemMetrics     = modUser32.NewProc("GetSystemMetrics")
	procGetDC                = modUser32.NewProc("GetDC")
	procReleaseDC            = modUser32.NewProc("ReleaseDC")
	procOpenClipboard        = modUser32.NewProc("OpenClipboard")
	procCloseClipboard       = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard       = modUser32.NewProc("EmptyClipboard")
	procGetClipboardData     = modUser32.NewProc("GetClipboardData")
	procSetClipboardData     = modUser32.NewProc("SetClipboardData")
	procEnumWindows          = modUser32.NewProc("EnumWindows")
	procIsWindowVisible      = modUser32.NewProc("IsWindowVisible")
	procGetWindowTextW       = modUser32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW = modUser32.NewProc("GetWindowTextLengthW")
	procGetWindowThreadPID   = modUser32.NewProc("GetWindowThreadProcessId")
	procGetWindowRect        = modUser32.NewProc("GetWindowRect")
	procIsIconic             = modUser32.NewProc("IsIconic")
	procIsZoomed             = modUser32.NewProc("IsZoomed")
	procGetForegroundWindow  = modUser32.NewProc("GetForegroundWindow")
	procSetForegroundWindow  = modUser32.NewProc("SetForegroundWindow")
	procShowWindow           = modUser32.NewProc("ShowWindow")
	procPostMessageW         = modUser32.NewProc("PostMessageW")
	procSetCursorPos         = modUser32.NewProc("SetCursorPos")
	procSendInput            = modUser32.NewProc("SendInput")
	procPrintWindow          = modUser32.NewProc("PrintWindow")
	procEnumDisplayDevicesW  = modUser32.NewProc("EnumDisplayDevicesW")

	procCreateCompatibleDC     = modGdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = modGdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = modGdi32.NewProc("SelectObject")
	procBitBlt                 = modGdi32.NewProc("BitBlt")
	procGetDIBits              = modGdi32.NewProc("GetDIBits")
	procDeleteObject           = modGdi32.NewProc("DeleteObject")
	procDeleteDC               = modGdi32.NewProc("DeleteDC")

	procGlobalAlloc         = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock          = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock        = modKernel32.NewProc("GlobalUnlock")
	procGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetLogicalDrives     = modKernel32.NewProc("GetLogicalDrives")
	procGetDriveTypeW        = modKernel32.NewProc("GetDriveTypeW")
	procGetTickCount64       = modKernel32.NewProc("GetTickCount64")
	procGetSystemTimes       = modKernel32.NewProc("GetSystemTimes")

	procSHFileOperationW = modShell32.NewProc("SHFileOperationW")
	procShellExecuteW    = modShell32.NewProc("ShellExecuteW")

	procGetProcessMemoryInfo = modPsapi.NewProc("GetProcessMemoryInfo")
)

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

func captureRectPNG(x, y, w, h int, targetHWND uintptr) ([]byte, int, int, error) {
	_, _, _ = procSetProcessDPIAware.Call()
	if w <= 0 || h <= 0 {
		return nil, 0, 0, errors.New("resolução de captura inválida")
	}

	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, 0, 0, errors.New("falha ao obter DC da tela")
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, 0, 0, errors.New("falha ao criar DC compatível")
	}
	defer procDeleteDC.Call(hdcMem)

	hBmp, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(w), uintptr(h))
	if hBmp == 0 {
		return nil, 0, 0, errors.New("falha ao criar bitmap")
	}
	defer procDeleteObject.Call(hBmp)

	old, _, _ := procSelectObject.Call(hdcMem, hBmp)
	defer procSelectObject.Call(hdcMem, old)

	captured := false
	if targetHWND != 0 {
		// PW_RENDERFULLCONTENT (0x2) captura janelas aceleradas por hardware quando possível
		ok, _, _ := procPrintWindow.Call(targetHWND, hdcMem, 2)
		if ok != 0 {
			captured = true
		}
	}
	if !captured {
		const srccopy = 0x00CC0020
		ok, _, _ := procBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcScreen, uintptr(x), uintptr(y), srccopy)
		if ok == 0 {
			return nil, 0, 0, errors.New("falha no BitBlt (sessão sem desktop interativo)")
		}
	}

	var bi bitmapInfoHeader
	bi.BiSize = uint32(unsafe.Sizeof(bi))
	bi.BiWidth = int32(w)
	bi.BiHeight = -int32(h)
	bi.BiPlanes = 1
	bi.BiBitCount = 32
	bi.BiCompression = 0

	pix := make([]byte, w*h*4)
	lines, _, _ := procGetDIBits.Call(
		hdcMem, hBmp, 0, uintptr(h),
		uintptr(unsafe.Pointer(&pix[0])),
		uintptr(unsafe.Pointer(&bi)),
		0,
	)
	if lines == 0 {
		return nil, 0, 0, errors.New("falha ao ler pixels (GetDIBits)")
	}

	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+2] = pix[i+2], pix[i]
		pix[i+3] = 255
	}

	img := &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), w, h, nil
}

func captureScreenPNG() ([]byte, int, int, error) {
	_, _, _ = procSetProcessDPIAware.Call()
	wRet, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	hRet, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	return captureRectPNG(0, 0, int(wRet), int(hRet), 0)
}

func captureAllMonitorsPNG() ([]byte, int, int, error) {
	_, _, _ = procSetProcessDPIAware.Call()
	xRet, _, _ := procGetSystemMetrics.Call(76) // SM_XVIRTUALSCREEN
	yRet, _, _ := procGetSystemMetrics.Call(77) // SM_YVIRTUALSCREEN
	wRet, _, _ := procGetSystemMetrics.Call(78) // SM_CXVIRTUALSCREEN
	hRet, _, _ := procGetSystemMetrics.Call(79) // SM_CYVIRTUALSCREEN
	return captureRectPNG(int(int32(xRet)), int(int32(yRet)), int(wRet), int(hRet), 0)
}

func captureWindowPNG(hwnd uintptr) ([]byte, int, int, error) {
	var r winRect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if ok == 0 {
		return nil, 0, 0, errors.New("falha ao obter dimensões da janela")
	}
	return captureRectPNG(int(r.Left), int(r.Top), int(r.Right-r.Left), int(r.Bottom-r.Top), hwnd)
}

func openClipboardWithRetry() bool {
	for i := 0; i < 10; i++ {
		ok, _, _ := procOpenClipboard.Call(0)
		if ok != 0 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func getClipboardText() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const cfUnicodeText = 13
	if !openClipboardWithRetry() {
		return "", errors.New("falha ao abrir área de transferência")
	}
	defer procCloseClipboard.Call()

	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", nil
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return "", errors.New("falha ao ler área de transferência")
	}
	defer procGlobalUnlock.Call(h)

	return syscall.UTF16ToString((*[1 << 20]uint16)(unsafe.Pointer(ptr))[:]), nil
}

func setClipboardText(s string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const cfUnicodeText = 13
	const gmemMoveable = 0x0002

	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		return err
	}
	size := uintptr(len(u16) * 2)

	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, size)
	if hMem == 0 {
		return errors.New("falha ao alocar memória para clipboard")
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return errors.New("falha ao travar memória para clipboard")
	}
	dst := (*[1 << 20]uint16)(unsafe.Pointer(ptr))[:len(u16)]
	copy(dst, u16)
	procGlobalUnlock.Call(hMem)

	if !openClipboardWithRetry() {
		return errors.New("falha ao abrir área de transferência")
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()
	res, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem)
	if res == 0 {
		return errors.New("falha ao gravar na área de transferência")
	}
	return nil
}

type shFileOpStructW struct {
	Hwnd                  uintptr
	WFunc                 uint32
	PFrom                 *uint16
	PTo                   *uint16
	FFlags                uint16
	FAnyOperationsAborted int32
	HNameMappings         uintptr
	LpszProgressTitle     *uint16
}

func deleteToRecycleBin(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	u16, err := syscall.UTF16FromString(abs)
	if err != nil {
		return err
	}
	// SHFileOperation exige dupla terminação nula
	u16 = append(u16, 0)
	op := shFileOpStructW{
		WFunc:  3, // FO_DELETE
		PFrom:  &u16[0],
		FFlags: 0x0040 | 0x0010 | 0x0004 | 0x0400, // FOF_ALLOWUNDO | FOF_NOCONFIRMATION | FOF_SILENT | FOF_NOERRORUI
	}
	ret, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if ret != 0 {
		return fmt.Errorf("SHFileOperationW falhou (código %d)", ret)
	}
	if op.FAnyOperationsAborted != 0 {
		return errors.New("operação abortada")
	}
	return nil
}

type WindowInfo struct {
	HWND       uintptr `json:"hwnd"`
	PID        uint32  `json:"pid"`
	Title      string  `json:"title"`
	State      string  `json:"state"`
	Foreground bool    `json:"foreground"`
	X          int32   `json:"x"`
	Y          int32   `json:"y"`
	Width      int32   `json:"width"`
	Height     int32   `json:"height"`
}

func listWindows() ([]WindowInfo, error) {
	fg, _, _ := procGetForegroundWindow.Call()
	var out []WindowInfo
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		tLen, _, _ := procGetWindowTextLengthW.Call(hwnd)
		if tLen == 0 {
			return 1
		}
		buf := make([]uint16, tLen+1)
		_, _, _ = procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		title := syscall.UTF16ToString(buf)
		if strings.TrimSpace(title) == "" {
			return 1
		}
		var pid uint32
		_, _, _ = procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		var r winRect
		_, _, _ = procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		state := "normal"
		if ic, _, _ := procIsIconic.Call(hwnd); ic != 0 {
			state = "minimized"
		} else if zm, _, _ := procIsZoomed.Call(hwnd); zm != 0 {
			state = "maximized"
		}
		out = append(out, WindowInfo{
			HWND:       hwnd,
			PID:        pid,
			Title:      title,
			State:      state,
			Foreground: hwnd == fg,
			X:          r.Left,
			Y:          r.Top,
			Width:      r.Right - r.Left,
			Height:     r.Bottom - r.Top,
		})
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return out, nil
}

func findWindow(hwndVal int, titleQuery string) (WindowInfo, error) {
	wins, err := listWindows()
	if err != nil {
		return WindowInfo{}, err
	}
	if hwndVal > 0 {
		for _, w := range wins {
			if w.HWND == uintptr(hwndVal) {
				return w, nil
			}
		}
		return WindowInfo{}, fmt.Errorf("janela hwnd=%d não encontrada", hwndVal)
	}
	q := strings.ToLower(strings.TrimSpace(titleQuery))
	if q == "" {
		return WindowInfo{}, errors.New("informe hwnd ou title")
	}
	for _, w := range wins {
		if strings.Contains(strings.ToLower(w.Title), q) {
			return w, nil
		}
	}
	return WindowInfo{}, fmt.Errorf("nenhuma janela contendo %q encontrada", titleQuery)
}

func controlWindow(hwnd uintptr, action string) error {
	switch action {
	case "focus":
		if ic, _, _ := procIsIconic.Call(hwnd); ic != 0 {
			_, _, _ = procShowWindow.Call(hwnd, 9) // SW_RESTORE
		}
		_, _, _ = procSetForegroundWindow.Call(hwnd)
	case "minimize":
		_, _, _ = procShowWindow.Call(hwnd, 6) // SW_MINIMIZE
	case "maximize":
		_, _, _ = procShowWindow.Call(hwnd, 3) // SW_MAXIMIZE
	case "restore":
		_, _, _ = procShowWindow.Call(hwnd, 9) // SW_RESTORE
	case "close":
		_, _, _ = procPostMessageW.Call(hwnd, 0x0010, 0, 0) // WM_CLOSE
	default:
		return errors.New("ação de janela inválida")
	}
	return nil
}

func launchTarget(target, args string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	var params *uint16
	if args != "" {
		params, err = syscall.UTF16PtrFromString(args)
		if err != nil {
			return err
		}
	}
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		0,
		1, // SW_SHOWNORMAL
	)
	if ret <= 32 {
		return fmt.Errorf("ShellExecuteW falhou (código %d)", ret)
	}
	return nil
}

// Estruturas INPUT x64 (40 bytes cada) para SendInput.
type winMouseInput struct {
	Type      uint32
	_         uint32
	Dx        int32
	Dy        int32
	MouseData uint32
	DwFlags   uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
}

type winKeybdInput struct {
	Type      uint32
	_         uint32
	Vk        uint16
	Scan      uint16
	DwFlags   uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
	_         [8]byte
}

func sendMouseInputs(inputs ...winMouseInput) error {
	if len(inputs) == 0 {
		return nil
	}
	n, _, err := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(winMouseInput{}),
	)
	if n == 0 {
		return fmt.Errorf("SendInput mouse falhou: %v", err)
	}
	return nil
}

func sendKeyInputs(inputs ...winKeybdInput) error {
	if len(inputs) == 0 {
		return nil
	}
	n, _, err := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(winKeybdInput{}),
	)
	if n == 0 {
		return fmt.Errorf("SendInput teclado falhou: %v", err)
	}
	return nil
}

func sendMouseClick(x, y int, button string, double bool) error {
	_, _, _ = procSetProcessDPIAware.Call()
	ok, _, err := procSetCursorPos.Call(uintptr(x), uintptr(y))
	if ok == 0 {
		return fmt.Errorf("SetCursorPos falhou: %v", err)
	}
	const (
		leftDown  = 0x0002
		leftUp    = 0x0004
		rightDown = 0x0008
		rightUp   = 0x0010
	)
	down, up := uint32(leftDown), uint32(leftUp)
	if button == "right" {
		down, up = rightDown, rightUp
	}
	seq := []winMouseInput{
		{Type: 0, DwFlags: down},
		{Type: 0, DwFlags: up},
	}
	if double {
		seq = append(seq, winMouseInput{Type: 0, DwFlags: down}, winMouseInput{Type: 0, DwFlags: up})
	}
	return sendMouseInputs(seq...)
}

func sendMouseMove(x, y int) error {
	_, _, _ = procSetProcessDPIAware.Call()
	ok, _, err := procSetCursorPos.Call(uintptr(x), uintptr(y))
	if ok == 0 {
		return fmt.Errorf("SetCursorPos falhou: %v", err)
	}
	return nil
}

func sendMouseScroll(x, y, delta int, hasXY bool) error {
	if hasXY {
		if err := sendMouseMove(x, y); err != nil {
			return err
		}
	}
	const mouseEventWheel = 0x0800
	return sendMouseInputs(winMouseInput{
		Type:      0,
		MouseData: uint32(int32(delta)),
		DwFlags:   mouseEventWheel,
	})
}

func sendUnicodeText(text string) error {
	const (
		inputKeyboard = 1
		keyEventKeyUp = 0x0002
		keyEventUni   = 0x0004
	)
	var inputs []winKeybdInput
	for _, r := range text {
		if r == '\n' {
			inputs = append(inputs,
				winKeybdInput{Type: inputKeyboard, Vk: 0x0D},
				winKeybdInput{Type: inputKeyboard, Vk: 0x0D, DwFlags: keyEventKeyUp},
			)
			continue
		}
		if r == '\r' {
			continue
		}
		u := uint16(r)
		inputs = append(inputs,
			winKeybdInput{Type: inputKeyboard, Scan: u, DwFlags: keyEventUni},
			winKeybdInput{Type: inputKeyboard, Scan: u, DwFlags: keyEventUni | keyEventKeyUp},
		)
	}
	return sendKeyInputs(inputs...)
}

var virtualKeyMap = map[string]uint16{
	"backspace": 0x08, "tab": 0x09, "enter": 0x0D, "return": 0x0D,
	"shift": 0x10, "ctrl": 0x11, "control": 0x11, "alt": 0x12,
	"pause": 0x13, "capslock": 0x14, "esc": 0x1B, "escape": 0x1B,
	"space": 0x20, "pageup": 0x21, "pagedown": 0x22, "end": 0x23, "home": 0x24,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"printscreen": 0x2C, "insert": 0x2D, "del": 0x2E, "delete": 0x2E,
	"win": 0x5B, "lwin": 0x5B, "rwin": 0x5C,
	"f1": 0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73, "f5": 0x74, "f6": 0x75,
	"f7": 0x76, "f8": 0x77, "f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B,
}

func parseVK(name string) (uint16, error) {
	k := strings.ToLower(strings.TrimSpace(name))
	if vk, ok := virtualKeyMap[k]; ok {
		return vk, nil
	}
	if len(k) == 1 {
		ch := k[0]
		if ch >= 'a' && ch <= 'z' {
			return uint16(ch - 'a' + 'A'), nil
		}
		if ch >= '0' && ch <= '9' {
			return uint16(ch), nil
		}
	}
	return 0, fmt.Errorf("tecla desconhecida: %q", name)
}

func sendHotkey(keys []string) error {
	if len(keys) == 0 {
		return errors.New("keys vazio")
	}
	const (
		inputKeyboard = 1
		keyEventKeyUp = 0x0002
	)
	vks := make([]uint16, 0, len(keys))
	for _, k := range keys {
		vk, err := parseVK(k)
		if err != nil {
			return err
		}
		vks = append(vks, vk)
	}
	inputs := make([]winKeybdInput, 0, len(vks)*2)
	for _, vk := range vks {
		inputs = append(inputs, winKeybdInput{Type: inputKeyboard, Vk: vk})
	}
	for i := len(vks) - 1; i >= 0; i-- {
		inputs = append(inputs, winKeybdInput{Type: inputKeyboard, Vk: vks[i], DwFlags: keyEventKeyUp})
	}
	return sendKeyInputs(inputs...)
}

func inspectWindowUI(hwnd uintptr, maxNodes int) (string, error) {
	if maxNodes <= 0 || maxNodes > 300 {
		maxNodes = 80
	}
	if hwnd == 0 {
		hwnd, _, _ = procGetForegroundWindow.Call()
	}
	if hwnd == 0 {
		return "", errors.New("nenhuma janela em foco")
	}
	ps := fmt.Sprintf(`
Add-Type -AssemblyName UIAutomationClient
$root = [System.Windows.Automation.AutomationElement]::FromHandle([IntPtr]::new(%d))
$walker = [System.Windows.Automation.TreeWalker]::ControlViewWalker
$q = New-Object System.Collections.Queue
$q.Enqueue(@{el=$root; d=0})
$n = 0
$out = @()
while ($q.Count -gt 0 -and $n -lt %d) {
  $item = $q.Dequeue()
  $el = $item.el; $d = $item.d
  $c = $el.Current
  $r = $c.BoundingRectangle
  $rect = if ([double]::IsInfinity($r.Width)) { "" } else { "$(([int]$r.X)),$(([int]$r.Y)),$(([int]$r.Width))x$(([int]$r.Height))" }
  $out += [PSCustomObject]@{
    depth = $d
    type  = $c.ControlType.ProgrammaticName -replace '^ControlType\.',''
    name  = $c.Name
    id    = $c.AutomationId
    rect  = $rect
    enabled = $c.IsEnabled
  }
  $n++
  if ($d -lt 5) {
    $ch = $walker.GetFirstChild($el)
    while ($null -ne $ch -and $n -lt %d) {
      $q.Enqueue(@{el=$ch; d=($d+1)})
      $ch = $walker.GetNextSibling($ch)
    }
  }
}
$out | ConvertTo-Json -Compress -Depth 3
`, hwnd, maxNodes, maxNodes)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_, out, err := runCommandSync(ctx, ps, "", "powershell")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

type memoryStatusEx struct {
	DwLength                uint32
	DwMemoryLoad            uint32
	UllTotalPhys            uint64
	UllAvailPhys            uint64
	UllTotalPageFile        uint64
	UllAvailPageFile        uint64
	UllTotalVirtual         uint64
	UllAvailVirtual         uint64
	UllAvailExtendedVirtual uint64
}

type displayDeviceW struct {
	Cb           uint32
	DeviceName   [32]uint16
	DeviceString [128]uint16
	StateFlags   uint32
	DeviceID     [128]uint16
	DeviceKey    [128]uint16
}

func fileTimeToUint64(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func sampleCPUPercent() float64 {
	var idle1, kern1, user1, idle2, kern2, user2 windows.Filetime
	ok1, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle1)),
		uintptr(unsafe.Pointer(&kern1)),
		uintptr(unsafe.Pointer(&user1)),
	)
	if ok1 == 0 {
		return -1
	}
	time.Sleep(120 * time.Millisecond)
	ok2, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle2)),
		uintptr(unsafe.Pointer(&kern2)),
		uintptr(unsafe.Pointer(&user2)),
	)
	if ok2 == 0 {
		return -1
	}
	idle := fileTimeToUint64(idle2) - fileTimeToUint64(idle1)
	total := (fileTimeToUint64(kern2) - fileTimeToUint64(kern1)) + (fileTimeToUint64(user2) - fileTimeToUint64(user1))
	if total == 0 {
		return 0
	}
	pct := float64(total-idle) / float64(total) * 100.0
	if pct < 0 {
		return 0
	}
	return float64(int(pct*10)) / 10
}

func queryGPUs() []map[string]interface{} {
	var gpus []map[string]interface{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,memory.total,memory.used,utilization.gpu,temperature.gpu", "--format=csv,noheader,nounits")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.Output(); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			parts := strings.Split(line, ",")
			if len(parts) >= 5 {
				gpus = append(gpus, map[string]interface{}{
					"name":         strings.TrimSpace(parts[0]),
					"vram_total_mb": strings.TrimSpace(parts[1]),
					"vram_used_mb":  strings.TrimSpace(parts[2]),
					"util_percent":  strings.TrimSpace(parts[3]),
					"temp_c":        strings.TrimSpace(parts[4]),
				})
			}
		}
		if len(gpus) > 0 {
			return gpus
		}
	}
	seen := map[string]bool{}
	for i := uint32(0); i < 8; i++ {
		var dd displayDeviceW
		dd.Cb = uint32(unsafe.Sizeof(dd))
		ok, _, _ := procEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0)
		if ok == 0 {
			break
		}
		name := syscall.UTF16ToString(dd.DeviceString[:])
		if name != "" && !seen[name] {
			seen[name] = true
			gpus = append(gpus, map[string]interface{}{"name": name})
		}
	}
	return gpus
}

func nativeSystemStats() map[string]interface{} {
	var mem memoryStatusEx
	mem.DwLength = uint32(unsafe.Sizeof(mem))
	_, _, _ = procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem)))

	tickRet, _, _ := procGetTickCount64.Call()

	var disks []map[string]interface{}
	drivesMask, _, _ := procGetLogicalDrives.Call()
	for i := 0; i < 26; i++ {
		if drivesMask&(1<<uint(i)) == 0 {
			continue
		}
		root := fmt.Sprintf("%c:\\", 'A'+i)
		rootPtr, _ := syscall.UTF16PtrFromString(root)
		dt, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rootPtr)))
		if dt != 3 && dt != 2 { // DRIVE_FIXED, DRIVE_REMOVABLE
			continue
		}
		var freeBytesAvail, totalBytes, totalFree uint64
		if err := windows.GetDiskFreeSpaceEx(rootPtr, &freeBytesAvail, &totalBytes, &totalFree); err == nil && totalBytes > 0 {
			disks = append(disks, map[string]interface{}{
				"drive":   root,
				"total_gb": float64(totalBytes/(1<<20)) / 1024,
				"free_gb":  float64(freeBytesAvail/(1<<20)) / 1024,
			})
		}
	}

	return map[string]interface{}{
		"cpu_usage_percent": sampleCPUPercent(),
		"uptime_sec":        uint64(tickRet) / 1000,
		"memory": map[string]interface{}{
			"total_mb":     mem.UllTotalPhys / (1 << 20),
			"available_mb": mem.UllAvailPhys / (1 << 20),
			"used_percent": mem.DwMemoryLoad,
		},
		"disks": disks,
		"gpus":  queryGPUs(),
	}
}

type processMemoryCounters struct {
	Cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

type procSummary struct {
	PID     uint32
	PPID    uint32
	Name    string
	RAMMB   float64
	CPUSec  float64
	Threads uint32
}

func nativeListProcesses(filter string, limit int) ([]procSummary, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil, err
	}

	f := strings.ToLower(strings.TrimSpace(filter))
	var list []procSummary
	for {
		name := syscall.UTF16ToString(pe.ExeFile[:])
		if f == "" || strings.Contains(strings.ToLower(name), f) || strings.Contains(strconv.Itoa(int(pe.ProcessID)), f) {
			ps := procSummary{
				PID:     pe.ProcessID,
				PPID:    pe.ParentProcessID,
				Name:    name,
				Threads: pe.Threads,
			}
			if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pe.ProcessID); err == nil {
				var pmc processMemoryCounters
				pmc.Cb = uint32(unsafe.Sizeof(pmc))
				ok, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.Cb))
				if ok != 0 {
					ps.RAMMB = float64(pmc.WorkingSetSize/(1024*102)) / 10
				}
				var ct, et, kt, ut windows.Filetime
				if err := windows.GetProcessTimes(h, &ct, &et, &kt, &ut); err == nil {
					cpu100ns := fileTimeToUint64(kt) + fileTimeToUint64(ut)
					ps.CPUSec = float64(cpu100ns/100000) / 100
				}
				_ = windows.CloseHandle(h)
			}
			list = append(list, ps)
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].RAMMB > list[j].RAMMB
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}
