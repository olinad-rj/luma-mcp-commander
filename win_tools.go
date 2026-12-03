//go:build windows

package main

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"syscall"
	"unsafe"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procSetProcessDPIAware = modUser32.NewProc("SetProcessDPIAware")
	procGetSystemMetrics   = modUser32.NewProc("GetSystemMetrics")
	procGetDC              = modUser32.NewProc("GetDC")
	procReleaseDC          = modUser32.NewProc("ReleaseDC")
	procOpenClipboard      = modUser32.NewProc("OpenClipboard")
	procCloseClipboard     = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard     = modUser32.NewProc("EmptyClipboard")
	procGetClipboardData   = modUser32.NewProc("GetClipboardData")
	procSetClipboardData   = modUser32.NewProc("SetClipboardData")

	procCreateCompatibleDC     = modGdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = modGdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = modGdi32.NewProc("SelectObject")
	procBitBlt                 = modGdi32.NewProc("BitBlt")
	procGetDIBits              = modGdi32.NewProc("GetDIBits")
	procDeleteObject           = modGdi32.NewProc("DeleteObject")
	procDeleteDC               = modGdi32.NewProc("DeleteDC")

	procGlobalAlloc  = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock   = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock = modKernel32.NewProc("GlobalUnlock")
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

func captureScreenPNG() ([]byte, int, int, error) {
	_, _, _ = procSetProcessDPIAware.Call()
	wRet, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	hRet, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	w, h := int(wRet), int(hRet)
	if w <= 0 || h <= 0 {
		return nil, 0, 0, errors.New("resolução de tela inválida")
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

	const srccopy = 0x00CC0020
	ok, _, _ := procBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcScreen, 0, 0, srccopy)
	if ok == 0 {
		return nil, 0, 0, errors.New("falha no BitBlt (sessão sem desktop interativo)")
	}

	var bi bitmapInfoHeader
	bi.BiSize = uint32(unsafe.Sizeof(bi))
	bi.BiWidth = int32(w)
	bi.BiHeight = -int32(h) // top-down
	bi.BiPlanes = 1
	bi.BiBitCount = 32
	bi.BiCompression = 0 // BI_RGB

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

	// BGRA -> RGBA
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

func getClipboardText() (string, error) {
	const cfUnicodeText = 13
	ok, _, _ := procOpenClipboard.Call(0)
	if ok == 0 {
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

	ok, _, _ := procOpenClipboard.Call(0)
	if ok == 0 {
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
