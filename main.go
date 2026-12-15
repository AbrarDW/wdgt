//go:build windows

// wdgt: a tiny always-on-top CPU / GPU / RAM / battery monitor for Windows 11,
// shown as a floating bar and/or numeric tray icons.
package main

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"sort"
	"syscall"
	"time"
	"unsafe"
)

type Snapshot struct {
	CPU      float64
	GPU      float64 // busiest adapter
	GPUs     []GPUInfo
	RAM      float64
	RAMUsed  float64
	RAMTotal float64
	Bat      BatteryInfo
}

type App struct {
	hwnd           uintptr
	dpi            uint32
	gfx            Gfx
	w, h           int32
	cfg            Config
	perf           *Perf
	bat            Battery
	lastBat        time.Time
	snap           Snapshot
	tray           Tray
	taskbarCreated uint32
	inMenu         bool
	surf           surface // widget backbuffer
	hist           History
	capW           float32 // capsule width from the measure pass
	hover          bool    // mouse over a docked style (expands it)
	anim           float32 // docked expand animation: 0 closed .. 1 open
	animTarget     float32
	animOn         bool
	animLast       time.Time
	sideDrag       bool    // dragging the Side tab
	press          bool    // left button is down on the widget
	moved          bool    // ...and it has moved past the drag threshold
	pressPt        point   // cursor at press (screen)
	pressWin       point   // window top-left at press
	dragOff        point   // cursor offset inside the tab while dragging
	dragPos        point   // tab position while dragging
	panelHeaderH   float32 // clickable header height of the Panel style
	card           Card
	look           LookWindow
	winEventHook   uintptr
}

var app *App

const (
	timerID     = 1
	animTimerID = 2
	animMs      = 180 // expand / collapse duration
	histLen     = 30  // capsule sparkline samples (15 s at the default 500 ms)
	histMax     = 480 // kept samples: 2 min at 250 ms, enough for the Panel's 60 s
)

func main() {
	runtime.LockOSThread()
	debug.SetGCPercent(25) // keep the heap small; allocation rate is tiny

	// Single instance.
	h, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16(`Local\wdgt-monitor`))))
	if h == 0 || err == syscall.Errno(183) { // ERROR_ALREADY_EXISTS
		return
	}

	call(pSetProcessDpiAwarenessContext, ^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)

	app = &App{cfg: loadConfig()}
	app.run()
}

func (a *App) run() {
	hinst := call(pGetModuleHandleW, 0)
	className := u16("wdgtBar")
	wc := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   syscall.NewCallback(wndProc),
		HInstance:     hinst,
		HCursor:       call(pLoadCursorW, 0, idcArrow),
		LpszClassName: className,
	}
	call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
	pc := wc // hover card + Look window
	pc.LpfnWndProc = syscall.NewCallback(popupProc)
	pc.LpszClassName = popupClass
	call(pRegisterClassExW, uintptr(unsafe.Pointer(&pc)))

	a.taskbarCreated = uint32(call(pRegisterWindowMessageW, uintptr(unsafe.Pointer(u16("TaskbarCreated")))))
	a.perf = newPerf()
	a.snap.Bat = a.bat.read()
	a.lastBat = time.Now()
	a.sampleFast()

	x, y := int32(0), int32(0)
	if a.cfg.HasPos && onScreen(a.cfg.X, a.cfg.Y) {
		x, y = a.cfg.X, a.cfg.Y
	}
	ex := uintptr(wsExLayered | wsExTopmost | wsExToolWindow | wsExNoActivate)
	if a.cfg.ClickThrough {
		ex |= wsExTransparent
	}
	a.hwnd = call(pCreateWindowExW, ex, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(u16("wdgt"))),
		wsPopup, uintptr(x), uintptr(y), 1, 1, 0, 0, hinst, 0)
	if a.hwnd == 0 {
		return
	}
	a.tray.hwnd = a.hwnd
	a.dpi = uint32(call(pGetDpiForWindow, a.hwnd))
	a.render()

	if !a.cfg.HasPos || !onScreen(a.cfg.X, a.cfg.Y) {
		var wa rect
		call(pSystemParametersInfoW, spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
		x, y = wa.Right-a.w-a.px(16), wa.Bottom-a.h-a.px(10)
		call(pSetWindowPos, a.hwnd, 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
		a.savePos()
	}

	a.ensureReachable()
	if a.cfg.ShowBar {
		call(pShowWindow, a.hwnd, swShowNoActivate)
	}
	a.updateTray()
	call(pSetTimer, a.hwnd, timerID, uintptr(a.cfg.IntervalMs), 0)

	// Other topmost windows (and apps that grab focus) can push the bar down
	// the z-order. Re-raise it instantly whenever another app comes forward
	// or is restored, and on every tick as a backstop.
	a.winEventHook = call(pSetWinEventHook, eventSystemForeground, eventSystemMinimizeEnd, 0,
		syscall.NewCallback(winEventProc), 0, 0, winEventOutOfContext|winEventSkipOwnProcess)

	var m msg
	for {
		r := int32(call(pGetMessageW, uintptr(unsafe.Pointer(&m)), 0, 0, 0))
		if r <= 0 {
			break
		}
		call(pTranslateMessage, uintptr(unsafe.Pointer(&m)))
		call(pDispatchMessageW, uintptr(unsafe.Pointer(&m)))
	}
}

func popupProc(hwnd, m, wp, lp uintptr) uintptr {
	if a := app; a != nil && hwnd == a.look.hwnd && a.look.hwnd != 0 {
		if r, handled := a.lookProc(hwnd, m, wp, lp); handled {
			return r
		}
	}
	return call(pDefWindowProcW, hwnd, m, wp, lp)
}

func wndProc(hwnd, m, wp, lp uintptr) uintptr {
	a := app
	if a != nil && a.taskbarCreated != 0 && uint32(m) == a.taskbarCreated {
		a.tray.reset() // Explorer restarted: re-add icons
		a.updateTray()
		return 0
	}
	switch uint32(m) {
	case wmTimer:
		if wp == animTimerID {
			a.animStep()
		} else {
			a.tick()
		}
		return 0
	case wmEraseBkgnd:
		return 1
	case wmNcHitTest:
		// The whole widget is client area: a press that moves is a drag, a press
		// that doesn't is a click (opens Task Manager, or toggles the Panel header).
		return htClient
	case wmMouseMove:
		if a.press {
			a.pressMove()
			return 0
		}
		if a.docked() && !a.hover {
			a.hover = true // focus: full opacity, on top, animate open
			trackLeave(hwnd)
			a.raise()
			a.startAnim(1)
		}
		return 0
	case wmMouseLeave:
		if a.hover && !a.press {
			a.hover = false
			a.startAnim(0)
		}
		return 0
	case wmLButtonDown:
		var c point
		var r rect
		call(pGetCursorPos, uintptr(unsafe.Pointer(&c)))
		call(pGetWindowRect, hwnd, uintptr(unsafe.Pointer(&r)))
		a.press, a.moved, a.pressPt, a.pressWin = true, false, c, point{r.Left, r.Top}
		call(pSetCapture, hwnd)
		return 0
	case wmCaptureChanged:
		if a.press { // capture lost mid-press: finish a drag, never count it as a click
			a.finishPress(false, 0)
		}
		return 0
	case wmLButtonUp:
		if a.press {
			a.finishPress(true, lp)
		}
		return 0
	case wmNcRButtonUp, wmRButtonUp:
		a.showMenu()
		return 0
	case wmContextMenu:
		return 0
	case wmExitSizeMove:
		a.savePos()
		a.cfg.save()
		return 0
	case wmDpiChanged:
		a.dpi = loword(wp)
		a.render()
		return 0
	case wmTray: // NOTIFYICON_VERSION_4: LOWORD(lp) = event, HIWORD(lp) = icon id, wp = anchor x/y
		switch loword(lp) {
		case wmContextMenu:
			a.hideCard()
			a.showMenu()
		case wmLButtonDblClk:
			a.command(idShowBar)
		case ninPopupOpen:
			x, y := lparamXY(wp)
			a.showCard(int((lp>>16)&0xFFFF)-1, x, y)
		case ninPopupClose:
			a.hideCard()
		}
		return 0
	case wmCommand: // menu ids, also usable from scripts (e.g. 800 opens Look…)
		a.command(int(loword(wp)))
		return 0
	case wmEndSession:
		a.cfg.save()
		return 0
	case wmDestroy:
		call(pKillTimer, hwnd, timerID)
		if a.winEventHook != 0 {
			call(pUnhookWinEvent, a.winEventHook)
		}
		a.tray.removeAll()
		a.cfg.save()
		call(pPostQuitMessage, 0)
		return 0
	}
	return call(pDefWindowProcW, hwnd, m, wp, lp)
}

// ---------- sampling ----------

func (a *App) sampleFast() {
	if cpu, ok, gpus, gok := a.perf.collect(); ok || gok {
		if ok {
			a.snap.CPU = cpu
			a.hist.cpu = push(a.hist.cpu, cpu)
		}
		if gok {
			// Integrated first, dedicated second, so the bar order never flips.
			sort.SliceStable(gpus, func(i, j int) bool { return gpus[i].Integrated && !gpus[j].Integrated })
			a.snap.GPUs = gpus
			a.snap.GPU = 0
			for _, g := range gpus {
				if g.Util > a.snap.GPU {
					a.snap.GPU = g.Util
				}
			}
			for len(a.hist.gpu) < len(gpus) {
				a.hist.gpu = append(a.hist.gpu, nil)
			}
			for i, g := range gpus {
				a.hist.gpu[i] = push(a.hist.gpu[i], g.Util)
			}
			a.hist.gpuMax = push(a.hist.gpuMax, a.snap.GPU)
		}
	}
	a.snap.RAM, a.snap.RAMUsed, a.snap.RAMTotal = readRAM()
	a.hist.ram = push(a.hist.ram, a.snap.RAM)
}

// History keeps recent samples for sparklines and the Panel charts.
type History struct {
	cpu, ram, gpuMax []float64
	gpu              [][]float64 // per adapter, same order as Snapshot.GPUs
}

func push(h []float64, v float64) []float64 {
	h = append(h, v)
	if len(h) > histMax {
		h = append(h[:0], h[len(h)-histMax:]...)
	}
	return h
}

// last returns up to n most recent samples.
func last(h []float64, n int) []float64 {
	if len(h) > n {
		return h[len(h)-n:]
	}
	return h
}

func (a *App) tick() {
	a.sampleFast()
	if time.Since(a.lastBat) >= 2*time.Second {
		a.snap.Bat = a.bat.read()
		a.lastBat = time.Now()
	}
	if a.cfg.ShowBar {
		a.render()
		a.raise()
	}
	a.updateTray()
}

// ---------- docked-style animation and Side tab dragging ----------

// ease maps the animation progress to a smooth in-out curve.
func (a *App) ease() float32 {
	t := min(max(a.anim, 0), 1)
	return t * t * (3 - 2*t)
}

func (a *App) startAnim(target float32) {
	a.animTarget = target
	if !a.animOn {
		a.animOn, a.animLast = true, time.Now()
		call(pSetTimer, a.hwnd, animTimerID, 15, 0)
	}
}

func (a *App) animStep() {
	now := time.Now()
	step := float32(now.Sub(a.animLast).Seconds() * 1000 / animMs)
	a.animLast = now
	if a.anim < a.animTarget {
		a.anim = min(a.animTarget, a.anim+step)
	} else {
		a.anim = max(a.animTarget, a.anim-step)
	}
	a.render()
	if a.anim == a.animTarget {
		a.animOn = false
		call(pKillTimer, a.hwnd, animTimerID)
	}
}

// endSideDrag docks the tab to the nearer side of the monitor it was dropped on.
func (a *App) endSideDrag() {
	a.sideDrag = false
	var c point
	call(pGetCursorPos, uintptr(unsafe.Pointer(&c)))
	pt := uintptr(uint32(c.X)) | uintptr(uint32(c.Y))<<32
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	call(pGetMonitorInfoW, call(pMonitorFromPoint, pt, 2), uintptr(unsafe.Pointer(&mi)))
	wk := mi.RcWork
	a.cfg.SideLeft = c.X < (wk.Left+wk.Right)/2
	span := float64(wk.Bottom - wk.Top - a.h)
	if span > 0 {
		a.cfg.SideY = min(max(float64(a.dragPos.Y-wk.Top)/span, 0), 1)
	}
	a.render()
	a.cfg.save()
	var r rect
	call(pGetWindowRect, a.hwnd, uintptr(unsafe.Pointer(&r)))
	if !(c.X >= r.Left && c.X < r.Right && c.Y >= r.Top && c.Y < r.Bottom) {
		a.hover = false
		a.startAnim(0)
	}
}

// ---------- click vs drag ----------

const dragThreshold = 4 // px the cursor must move before a press becomes a drag

func (a *App) pressMove() {
	var c point
	call(pGetCursorPos, uintptr(unsafe.Pointer(&c)))
	dx, dy := c.X-a.pressPt.X, c.Y-a.pressPt.Y
	if !a.moved {
		if abs32(dx) <= dragThreshold && abs32(dy) <= dragThreshold {
			return
		}
		if a.cfg.Locked || a.cfg.Style == styleEdge {
			return // can't move: stays a (cancelled) press
		}
		a.moved = true
		if a.cfg.Style == styleSideTab {
			a.sideDrag = true
			a.dragOff = point{a.pressPt.X - a.pressWin.X, a.pressPt.Y - a.pressWin.Y}
		}
	}
	if a.sideDrag {
		a.dragPos = point{c.X - a.dragOff.X, c.Y - a.dragOff.Y}
		a.render()
		return
	}
	call(pSetWindowPos, a.hwnd, 0, uintptr(a.pressWin.X+dx), uintptr(a.pressWin.Y+dy), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
}

// finishPress ends a press: a drag is saved; a click (button released without
// moving) toggles the Panel header or opens Task Manager.
func (a *App) finishPress(released bool, lp uintptr) {
	moved := a.moved
	a.press, a.moved = false, false
	call(pReleaseCapture)
	if moved {
		if a.sideDrag {
			a.endSideDrag()
		} else {
			a.keepOnScreen()
			a.savePos()
			a.cfg.save()
		}
		return
	}
	if !released {
		return
	}
	var c point
	call(pGetCursorPos, uintptr(unsafe.Pointer(&c)))
	if abs32(c.X-a.pressPt.X) > dragThreshold || abs32(c.Y-a.pressPt.Y) > dragThreshold {
		return // moved but couldn't drag (locked / Edge strip): not a click either
	}
	if a.cfg.Style == stylePanel {
		if _, y := lparamXY(lp); float32(y) < a.panelHeaderH {
			a.cfg.PanelClosed = !a.cfg.PanelClosed
			a.render()
			a.cfg.save()
			return
		}
	}
	if !a.cfg.NoClickTaskMgr {
		openTaskManager(a.hwnd)
	}
}

// openTaskManager starts Task Manager, or brings the open one to the front.
// ShellExecute (not CreateProcess) handles its auto-elevation.
func openTaskManager(hwnd uintptr) {
	call(pShellExecuteW, hwnd, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16("taskmgr.exe"))), 0, 0, 1)
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func winEventProc(hook, event, hwnd, idObject, idChild, thread, time uintptr) uintptr {
	if app != nil && (event == eventSystemForeground || event == eventSystemMinimizeEnd) {
		app.raise()
	}
	return 0
}

// raise puts the bar back at the top of the topmost band without activating it.
func (a *App) raise() {
	if a.hwnd == 0 || !a.cfg.ShowBar || a.inMenu {
		return
	}
	call(pSetWindowPos, a.hwnd, ^uintptr(0) /* HWND_TOPMOST */, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoActivate|swpNoOwnerZ)
}

// ---------- floating bar ----------

// Shared palette: blue = normal load, amber = busy, red-orange = hot,
// green = charging / healthy battery.
var (
	colBg    = rgb(16, 18, 22)
	colLabel = rgb(155, 163, 175)
	colText  = rgb(236, 238, 242)
	colOK    = rgb(98, 184, 255)
	colGood  = rgb(74, 222, 128)
	colWarn  = rgb(255, 184, 77)
	colBad   = rgb(255, 107, 87)
	colDGPU  = rgb(255, 159, 67)
)

func loadColor(v float64) uint32 {
	switch {
	case v >= 85:
		return colBad
	case v >= 60:
		return colWarn
	}
	return colOK
}

func batColor(b BatteryInfo) uint32 {
	switch {
	case b.Charging || (b.OnAC && b.Percent >= 95):
		return colGood
	case b.Percent < 20:
		return colBad
	case b.Percent < 40:
		return colWarn
	}
	return colText
}

func pct(v float64) string { return fmt.Sprintf("%.0f%%", v) }

func rateStr(w float64) string {
	sign := "+"
	if w < 0 {
		sign, w = "−", -w
	}
	if w >= 100 {
		return fmt.Sprintf("%s%.0fW", sign, w)
	}
	return fmt.Sprintf("%s%.1fW", sign, w)
}

func durStr(min int) string {
	if min < 60 {
		return fmt.Sprintf("%dm", min)
	}
	return fmt.Sprintf("%dh%02dm", min/60, min%60)
}

type seg struct {
	text  string
	color uint32
	minW  string // reserve at least this width (right-aligned) to avoid jitter
	gap   int32  // logical px before this segment
}

func (a *App) segments() []seg {
	s := a.snap
	var out []seg
	metric := func(label, val string, col uint32) {
		gap := int32(10)
		if len(out) == 0 {
			gap = 0
		}
		out = append(out, seg{label, colLabel, "", gap}, seg{val, col, "100%", 4})
	}
	metric("CPU", pct(s.CPU), loadColor(s.CPU))
	for _, g := range a.gpuView() {
		if !g.Active {
			metric(gpuName(g), "off", colLabel) // dGPU asleep: nothing is using it
		} else {
			metric(gpuName(g), pct(g.Util), loadColor(g.Util))
		}
	}
	metric("RAM", pct(s.RAM), loadColor(s.RAM))
	if b := s.Bat; b.Present {
		metric("BAT", pct(b.Percent), batColor(b))
		switch {
		case b.RateKnown && b.RateW != 0:
			col := colText
			if b.RateW > 0 {
				col = colGood
			}
			out = append(out, seg{rateStr(b.RateW), col, "+88.8W", 6})
		case b.OnAC:
			out = append(out, seg{"AC", colLabel, "", 6})
		}
		if b.Minutes >= 0 {
			out = append(out, seg{durStr(b.Minutes), colLabel, "8h88m", 6})
		}
	}
	return out
}

func textSize(hdc uintptr, s string) size {
	var sz size
	u, _ := syscall.UTF16FromString(s)
	if len(u) > 1 {
		call(pGetTextExtentPoint32W, hdc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	}
	return sz
}

func (a *App) px(v int32) int32 { return int32(int64(v) * int64(a.dpi) / 96) }

func (a *App) applyClickThrough() {
	idx := int(gwlExStyle)
	ex := call(pGetWindowLongPtrW, a.hwnd, uintptr(idx))
	if a.cfg.ClickThrough {
		ex |= wsExTransparent
	} else {
		ex &^= wsExTransparent
	}
	call(pSetWindowLongPtrW, a.hwnd, uintptr(idx), ex)
	call(pSetWindowPos, a.hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChg)
}

func (a *App) savePos() {
	var r rect
	if call(pGetWindowRect, a.hwnd, uintptr(unsafe.Pointer(&r))) != 0 {
		a.cfg.X, a.cfg.Y, a.cfg.HasPos = r.Left, r.Top, true
	}
}

func onScreen(x, y int32) bool {
	pt := uintptr(uint32(x)) | uintptr(uint32(y+4))<<32
	return call(pMonitorFromPoint, pt, 0) != 0 // MONITOR_DEFAULTTONULL
}

// ensureReachable keeps at least one clickable surface for the menu.
func (a *App) ensureReachable() {
	for _, on := range a.cfg.Tray {
		if on {
			return
		}
	}
	if !a.cfg.ShowBar || a.cfg.ClickThrough {
		a.cfg.Tray[trayCPU] = true
	}
}
