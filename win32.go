//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// Lazy-loaded Win32 entry points. Everything goes through the standard
// library's syscall package: no CGO, no third-party modules.
var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modPdh      = syscall.NewLazyDLL("pdh.dll")
	modSetupapi = syscall.NewLazyDLL("setupapi.dll")
	modDxgi     = syscall.NewLazyDLL("dxgi.dll")

	pRegisterClassExW              = modUser32.NewProc("RegisterClassExW")
	pCreateWindowExW               = modUser32.NewProc("CreateWindowExW")
	pDefWindowProcW                = modUser32.NewProc("DefWindowProcW")
	pGetMessageW                   = modUser32.NewProc("GetMessageW")
	pTranslateMessage              = modUser32.NewProc("TranslateMessage")
	pDispatchMessageW              = modUser32.NewProc("DispatchMessageW")
	pPostQuitMessage               = modUser32.NewProc("PostQuitMessage")
	pPostMessageW                  = modUser32.NewProc("PostMessageW")
	pSetTimer                      = modUser32.NewProc("SetTimer")
	pKillTimer                     = modUser32.NewProc("KillTimer")
	pLoadCursorW                   = modUser32.NewProc("LoadCursorW")
	pShowWindow                    = modUser32.NewProc("ShowWindow")
	pSetWindowPos                  = modUser32.NewProc("SetWindowPos")
	pGetDC                         = modUser32.NewProc("GetDC")
	pReleaseDC                     = modUser32.NewProc("ReleaseDC")
	pBeginPaint                    = modUser32.NewProc("BeginPaint")
	pEndPaint                      = modUser32.NewProc("EndPaint")
	pInvalidateRect                = modUser32.NewProc("InvalidateRect")
	pFillRect                      = modUser32.NewProc("FillRect")
	pCreatePopupMenu               = modUser32.NewProc("CreatePopupMenu")
	pAppendMenuW                   = modUser32.NewProc("AppendMenuW")
	pTrackPopupMenu                = modUser32.NewProc("TrackPopupMenu")
	pDestroyMenu                   = modUser32.NewProc("DestroyMenu")
	pSetForegroundWindow           = modUser32.NewProc("SetForegroundWindow")
	pGetCursorPos                  = modUser32.NewProc("GetCursorPos")
	pRegisterWindowMessageW        = modUser32.NewProc("RegisterWindowMessageW")
	pCreateIconIndirect            = modUser32.NewProc("CreateIconIndirect")
	pDestroyIcon                   = modUser32.NewProc("DestroyIcon")
	pGetWindowRect                 = modUser32.NewProc("GetWindowRect")
	pSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	pGetDpiForWindow               = modUser32.NewProc("GetDpiForWindow")
	pGetDpiForSystem               = modUser32.NewProc("GetDpiForSystem")
	pGetSystemMetricsForDpi        = modUser32.NewProc("GetSystemMetricsForDpi")
	pGetWindowLongPtrW             = modUser32.NewProc("GetWindowLongPtrW")
	pSetWindowLongPtrW             = modUser32.NewProc("SetWindowLongPtrW")
	pDestroyWindow                 = modUser32.NewProc("DestroyWindow")
	pSetLayeredWindowAttributes    = modUser32.NewProc("SetLayeredWindowAttributes")
	pSystemParametersInfoW         = modUser32.NewProc("SystemParametersInfoW")
	pMonitorFromPoint              = modUser32.NewProc("MonitorFromPoint")
	pSetWindowRgn                  = modUser32.NewProc("SetWindowRgn")
	pSetWinEventHook               = modUser32.NewProc("SetWinEventHook")
	pUnhookWinEvent                = modUser32.NewProc("UnhookWinEvent")

	pCreateCompatibleDC     = modGdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap = modGdi32.NewProc("CreateCompatibleBitmap")
	pCreateDIBSection       = modGdi32.NewProc("CreateDIBSection")
	pCreateBitmap           = modGdi32.NewProc("CreateBitmap")
	pSelectObject           = modGdi32.NewProc("SelectObject")
	pDeleteObject           = modGdi32.NewProc("DeleteObject")
	pDeleteDC               = modGdi32.NewProc("DeleteDC")
	pBitBlt                 = modGdi32.NewProc("BitBlt")
	pCreateFontW            = modGdi32.NewProc("CreateFontW")
	pSetBkMode              = modGdi32.NewProc("SetBkMode")
	pSetTextColor           = modGdi32.NewProc("SetTextColor")
	pTextOutW               = modGdi32.NewProc("TextOutW")
	pGetTextExtentPoint32W  = modGdi32.NewProc("GetTextExtentPoint32W")
	pCreateSolidBrush       = modGdi32.NewProc("CreateSolidBrush")
	pGdiFlush               = modGdi32.NewProc("GdiFlush")
	pCreateRoundRectRgn     = modGdi32.NewProc("CreateRoundRectRgn")

	pShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
	pShellExecuteW    = modShell32.NewProc("ShellExecuteW")

	pGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	pGetSystemPowerStatus = modKernel32.NewProc("GetSystemPowerStatus")
	pCreateMutexW         = modKernel32.NewProc("CreateMutexW")
	pGetModuleHandleW     = modKernel32.NewProc("GetModuleHandleW")

	pRegSetValueExW  = modAdvapi32.NewProc("RegSetValueExW")
	pRegDeleteValueW = modAdvapi32.NewProc("RegDeleteValueW")

	pPdhOpenQueryW                = modPdh.NewProc("PdhOpenQueryW")
	pPdhAddEnglishCounterW        = modPdh.NewProc("PdhAddEnglishCounterW")
	pPdhCollectQueryData          = modPdh.NewProc("PdhCollectQueryData")
	pPdhGetFormattedCounterValue  = modPdh.NewProc("PdhGetFormattedCounterValue")
	pPdhGetFormattedCounterArrayW = modPdh.NewProc("PdhGetFormattedCounterArrayW")

	pSetupDiGetClassDevsW             = modSetupapi.NewProc("SetupDiGetClassDevsW")
	pSetupDiEnumDeviceInterfaces      = modSetupapi.NewProc("SetupDiEnumDeviceInterfaces")
	pSetupDiGetDeviceInterfaceDetailW = modSetupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	pSetupDiDestroyDeviceInfoList     = modSetupapi.NewProc("SetupDiDestroyDeviceInfoList")

	pCreateDXGIFactory1 = modDxgi.NewProc("CreateDXGIFactory1")
)

// call invokes a lazy proc and returns only the primary result.
// uintptrescapes keeps pointer arguments alive and pinned during the call,
// exactly like LazyProc.Call itself.
//
//go:uintptrescapes
func call(p *syscall.LazyProc, args ...uintptr) uintptr {
	r, _, _ := p.Call(args...)
	return r
}

// Window messages and styles.
const (
	wmDestroy        = 0x0002
	wmPaint          = 0x000F
	wmEraseBkgnd     = 0x0014
	wmContextMenu    = 0x007B
	wmNcHitTest      = 0x0084
	wmNcRButtonUp    = 0x00A5
	wmTimer          = 0x0113
	wmCommand        = 0x0111
	wmCaptureChanged = 0x0215
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmExitSizeMove   = 0x0232
	wmDpiChanged     = 0x02E0
	wmEndSession     = 0x0016
	wmNull           = 0x0000
	wmApp            = 0x8000
	wmTray           = wmApp + 1

	wsPopup          = 0x80000000
	wsExTopmost      = 0x00000008
	wsExTransparent  = 0x00000020
	wsExToolWindow   = 0x00000080
	wsExLayered      = 0x00080000
	wsExNoActivate   = 0x08000000
	gwlExStyle       = -20
	htClient         = 1
	htCaption        = 2
	swHide           = 0
	swShowNoActivate = 4
	lwaAlpha         = 2

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	swpFrameChg   = 0x0020
	swpNoOwnerZ   = 0x0200

	eventSystemForeground  = 0x0003
	eventSystemMinimizeEnd = 0x0017
	winEventOutOfContext   = 0x0000
	winEventSkipOwnProcess = 0x0002

	mfString    = 0x0000
	mfGrayed    = 0x0001
	mfChecked   = 0x0008
	mfPopup     = 0x0010
	mfSeparator = 0x0800

	tpmRightButton = 0x0002
	tpmNoNotify    = 0x0080
	tpmReturnCmd   = 0x0100

	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4
	nifMessage    = 0x01
	nifIcon       = 0x02
	nifTip        = 0x04

	idcArrow        = 32512
	spiGetWorkArea  = 0x0030
	smCxSmIcon      = 49
	srcCopy         = 0x00CC0020
	bkTransparent   = 1
	fwBold          = 700
	fwSemiBold      = 600
	cleartypeQual   = 5
	antialiasedQual = 4
)

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

type size struct{ Cx, Cy int32 }

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	Private uint32
}

type paintStruct struct {
	Hdc        uintptr
	FErase     int32
	RcPaint    rect
	FRestore   int32
	FIncUpdate int32
	Reserved   [32]byte
}

type bitmapInfo struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
	Colors        [1]uint32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type notifyIconData struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         guid
	HBalloonIcon     uintptr
}

// u16 converts a Go string to a NUL-terminated UTF-16 pointer.
func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// u16ptrToString reads a NUL-terminated UTF-16 string.
func u16ptrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; n++ {
		ptr = unsafe.Add(ptr, 2)
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

// copyU16 copies s into a fixed-size UTF-16 buffer, truncating if needed.
func copyU16(dst []uint16, s string) {
	src, _ := syscall.UTF16FromString(s)
	if len(src) > len(dst) {
		src = src[:len(dst)]
		src[len(src)-1] = 0
	}
	copy(dst, src)
}

func rgb(r, g, b byte) uint32 { return uint32(r) | uint32(g)<<8 | uint32(b)<<16 }

func loword(v uintptr) uint32 { return uint32(v & 0xFFFF) }
