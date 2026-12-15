//go:build windows

package main

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// ---------- tray icons ----------

type trayIcon struct {
	added bool
	key   string
	tip   string
	hicon uintptr
}

type Tray struct {
	hwnd  uintptr
	icons [trayCount]trayIcon
	fonts map[string]uintptr // "<size>/<chars>" -> fitted font
}

func (t *Tray) nid(i int) notifyIconData {
	return notifyIconData{
		CbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		Hwnd:   t.hwnd,
		UID:    uint32(i + 1),
	}
}

func (t *Tray) set(i int, show bool, text string, color uint32, fill float64, tag uint32, tip string) {
	ic := &t.icons[i]
	if !show {
		if ic.added {
			n := t.nid(i)
			call(pShellNotifyIconW, nimDelete, uintptr(unsafe.Pointer(&n)))
		}
		if ic.hicon != 0 {
			call(pDestroyIcon, ic.hicon)
		}
		*ic = trayIcon{}
		return
	}
	key := fmt.Sprintf("%s|%x|%d|%x", text, color, int(fill*32), tag)
	if ic.added && key == ic.key && tip == ic.tip {
		return
	}
	newIcon := ic.hicon
	if key != ic.key || newIcon == 0 {
		newIcon = t.makeIcon(text, color, fill, tag)
	}
	n := t.nid(i)
	n.UFlags = nifMessage | nifIcon | nifTip
	n.UCallbackMessage = wmTray
	n.HIcon = newIcon
	copyU16(n.SzTip[:], tip)

	ok := false
	if ic.added {
		ok = call(pShellNotifyIconW, nimModify, uintptr(unsafe.Pointer(&n))) != 0
	}
	if !ok {
		ok = call(pShellNotifyIconW, nimAdd, uintptr(unsafe.Pointer(&n))) != 0
		if ok { // version 4: rich hover cards (NIN_POPUPOPEN) instead of tooltips
			n.UVersion = 4
			call(pShellNotifyIconW, nimSetVersion, uintptr(unsafe.Pointer(&n)))
		}
	}
	if newIcon != ic.hicon && ic.hicon != 0 {
		call(pDestroyIcon, ic.hicon)
	}
	ic.hicon, ic.key, ic.tip, ic.added = newIcon, key, tip, ok
}

func (t *Tray) reset() {
	for i := range t.icons {
		t.icons[i].added = false
		t.icons[i].key = ""
	}
}

func (t *Tray) removeAll() {
	for i := range t.icons {
		t.set(i, false, "", 0, 0, 0, "")
	}
}

func iconSize() int32 {
	dpi := call(pGetDpiForSystem)
	s := int32(call(pGetSystemMetricsForDpi, smCxSmIcon, dpi))
	if s <= 0 {
		s = 16
	}
	return s
}

// fitFont returns the largest condensed font for which text fits the icon.
func (t *Tray) fitFont(hdc uintptr, s, maxW int32, text string) uintptr {
	if t.fonts == nil {
		t.fonts = map[string]uintptr{}
		loadTrayFont()
	}
	k := fmt.Sprintf("%d/%d/%d", s, maxW, len(text))
	if f, ok := t.fonts[k]; ok {
		return f
	}
	sample := strings.Repeat("8", len(text))
	avail := s - fillLineH(s) - 1
	var font uintptr
	for h := s * 5 / 4; h >= 6; h-- {
		if h*7/10 > avail { // digit height must fit above the fill line
			continue
		}
		f := call(pCreateFontW, uintptr(-h), 0, 0, 0, fwBold, 0, 0, 0, 1, 0, 0, antialiasedQual, 0,
			uintptr(unsafe.Pointer(u16(trayFontFace))))
		old := call(pSelectObject, hdc, f)
		w := textSize(hdc, sample).Cx
		call(pSelectObject, hdc, old)
		if w <= maxW || h == 6 {
			font = f
			break
		}
		call(pDeleteObject, f)
	}
	t.fonts[k] = font
	return font
}

// makeIcon renders text into a 32-bit alpha icon, centered on its ink box.
func (t *Tray) makeIcon(text string, color uint32, fill float64, tag uint32) uintptr {
	s := iconSize()
	px := t.renderIcon(s, text, color, fill, tag)
	if px == nil {
		return 0
	}
	screen := call(pGetDC, 0)
	defer call(pReleaseDC, 0, screen)
	hdc := call(pCreateCompatibleDC, screen)
	defer call(pDeleteDC, hdc)
	var bits unsafe.Pointer
	bi := bitmapInfo{Size: 40, Width: s, Height: -s, Planes: 1, BitCount: 32}
	cbmp := call(pCreateDIBSection, hdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if cbmp == 0 {
		return 0
	}
	defer call(pDeleteObject, cbmp)
	copy(unsafe.Slice((*uint32)(bits), s*s), px)

	mask := call(pCreateBitmap, uintptr(s), uintptr(s), 1, 1, 0)
	defer call(pDeleteObject, mask)
	ii := iconInfo{FIcon: 1, HbmMask: mask, HbmColor: cbmp}
	return call(pCreateIconIndirect, uintptr(unsafe.Pointer(&ii)))
}

func fillLineH(s int32) int32 { return max(2, s/8) }

// renderIcon returns s*s straight-alpha BGRA pixels: the number centered on
// its ink box above a load fill line, plus an optional corner tag (GPU i/d).
func (t *Tray) renderIcon(s int32, text string, color uint32, fill float64, tag uint32) []uint32 {
	screen := call(pGetDC, 0)
	defer call(pReleaseDC, 0, screen)
	hdc := call(pCreateCompatibleDC, screen)
	defer call(pDeleteDC, hdc)

	// Scratch canvas twice the icon size, white text on black.
	cw, ch := s*2, s*2
	var scratch unsafe.Pointer
	bi := bitmapInfo{Size: 40, Width: cw, Height: -ch, Planes: 1, BitCount: 32}
	sbmp := call(pCreateDIBSection, hdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&scratch)), 0, 0)
	if sbmp == 0 {
		return nil
	}
	defer call(pDeleteObject, sbmp)
	oldBmp := call(pSelectObject, hdc, sbmp)
	textW := s // with a corner tag, keep the digits clear of it
	if tag != 0 {
		textW = s - max(4, s*5/16) + 1
	}
	font := t.fitFont(hdc, s, textW, text)
	oldFont := call(pSelectObject, hdc, font)
	call(pSetBkMode, hdc, bkTransparent)
	call(pSetTextColor, hdc, uintptr(rgb(255, 255, 255)))
	u, _ := syscall.UTF16FromString(text)
	call(pTextOutW, hdc, uintptr(s/2), uintptr(s/4), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
	call(pGdiFlush)
	call(pSelectObject, hdc, oldFont)
	call(pSelectObject, hdc, oldBmp)

	src := unsafe.Slice((*uint32)(scratch), cw*ch)
	cov := func(p uint32) uint32 {
		r, g, b := (p>>16)&0xFF, (p>>8)&0xFF, p&0xFF
		return max(r, g, b)
	}
	minX, minY, maxX, maxY := cw, ch, int32(-1), int32(-1)
	for y := int32(0); y < ch; y++ {
		for x := int32(0); x < cw; x++ {
			if cov(src[y*cw+x]) > 8 {
				minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			}
		}
	}

	dst := make([]uint32, s*s)
	cr, cg, cb := color&0xFF, (color>>8)&0xFF, (color>>16)&0xFF
	lh := fillLineH(s)
	avail := s - lh - 1
	if maxX >= 0 {
		dx := (textW-(maxX-minX+1))/2 - minX
		dy := max(0, (avail-(maxY-minY+1))/2) - minY
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				tx, ty := x+dx, y+dy
				if tx < 0 || ty < 0 || tx >= s || ty >= s {
					continue
				}
				if c := cov(src[y*cw+x]); c > 0 && ty < avail+1 {
					dst[ty*s+tx] = c<<24 | cr<<16 | cg<<8 | cb // straight (non-premultiplied) BGRA
				}
			}
		}
	}
	// Fill line along the bottom: dim track + colored load.
	filled := int32(float64(s-2)*min(max(fill, 0), 1) + 0.5)
	for y := s - lh; y < s; y++ {
		for x := int32(1); x < s-1; x++ {
			if x-1 < filled {
				dst[y*s+x] = 0xFF<<24 | cr<<16 | cg<<8 | cb
			} else {
				dst[y*s+x] = 0x40FFFFFF
			}
		}
	}
	// Corner tag (top-right square) for GPU icons.
	if tag != 0 {
		ts := max(4, s*5/16)
		tr, tg, tb := tag&0xFF, (tag>>8)&0xFF, (tag>>16)&0xFF
		for y := int32(0); y < ts; y++ {
			for x := s - ts; x < s; x++ {
				if (y == 0 || y == ts-1) && (x == s-ts || x == s-1) {
					continue // rounded corners
				}
				dst[y*s+x] = 0xFF<<24 | tr<<16 | tg<<8 | tb
			}
		}
	}
	return dst
}

func trayNum(v float64) string { return strconv.Itoa(int(v + 0.5)) }

// updateTray: numbers in load colors (blue / amber / red-orange) with a fill
// line; GPU icons carry an i (blue) or d (orange) corner tag.
func (a *App) updateTray() {
	s := a.snap
	a.tray.set(trayCPU, a.cfg.Tray[trayCPU], trayNum(s.CPU), loadColor(s.CPU), s.CPU/100, 0, "CPU "+pct(s.CPU))

	gpuIcon := func(slot int, g GPUInfo) {
		letter, tc := gpuTag(g)
		tip := gpuName(g) + " · " + g.Name
		if letter == "G" {
			tc = 0
		}
		if !g.Active {
			a.tray.set(slot, a.cfg.Tray[slot], "–", colLabel, 0, tc, tip+": asleep")
			return
		}
		a.tray.set(slot, a.cfg.Tray[slot], trayNum(g.Util), loadColor(g.Util), g.Util/100, tc, tip+": "+pct(g.Util))
	}
	switch len(s.GPUs) {
	case 0:
		gpuIcon(trayGPU, GPUInfo{Name: "GPU", Util: s.GPU, Active: true, Merged: true})
		a.tray.set(trayDGPU, false, "", 0, 0, 0, "")
	case 1:
		gpuIcon(trayGPU, s.GPUs[0])
		a.tray.set(trayDGPU, false, "", 0, 0, 0, "")
	default:
		gpuIcon(trayGPU, s.GPUs[0])
		gpuIcon(trayDGPU, s.GPUs[1])
	}

	a.tray.set(trayRAM, a.cfg.Tray[trayRAM], trayNum(s.RAM), loadColor(s.RAM), s.RAM/100, 0,
		fmt.Sprintf("RAM %s · %.1f / %.1f GB", pct(s.RAM), s.RAMUsed, s.RAMTotal))

	b := s.Bat
	if !b.Present {
		a.tray.set(trayBAT, false, "", 0, 0, 0, "")
		return
	}
	a.tray.set(trayBAT, a.cfg.Tray[trayBAT], trayNum(b.Percent), batColor(b), b.Percent/100, 0, batteryTip(b))
	if a.card.visible {
		a.renderCard()
	}
}

func batteryTip(b BatteryInfo) string {
	state := "On battery"
	switch {
	case b.Charging:
		state = "Charging"
	case b.OnAC:
		state = "Plugged in"
	}
	tip := "Battery " + pct(b.Percent) + " · " + state
	if b.RateKnown && b.RateW != 0 {
		tip += " " + rateStr(b.RateW)
	}
	if b.Minutes >= 0 {
		if b.RateW > 0 {
			tip += "\nFull in " + durStr(b.Minutes)
		} else {
			tip += "\n" + durStr(b.Minutes) + " left"
		}
	}
	if b.FullWh > 0 {
		tip += fmt.Sprintf("\n%.1f / %.1f Wh", b.CapWh, b.FullWh)
		if b.Voltage > 0 {
			tip += fmt.Sprintf(" · %.2f V", b.Voltage)
		}
	}
	return tip
}

// ---------- context menu ----------

const (
	idShowBar = 100 + iota
	idLock
	idClick
	idAutostart
	idExit
)

const (
	idTrayBase     = 200
	idOpacityBase  = 300
	idIntervalBase = 400
	idStyleBase    = 500
	idSizeBase     = 600
	idBackground   = 700
	idLook         = 800
)

var (
	opacities = []int{100, 90, 80, 70, 60, 50}
	intervals = []int{250, 500, 1000, 2000}
	// Menu order (tray slot index, label).
	trayMenu = []struct {
		slot  int
		label string
	}{{trayCPU, "CPU"}, {trayGPU, "iGPU (integrated)"}, {trayDGPU, "dGPU (dedicated)"}, {trayRAM, "RAM"}, {trayBAT, "Battery"}}
)

func appendItem(m uintptr, flags uintptr, id uintptr, text string) {
	call(pAppendMenuW, m, flags, id, uintptr(unsafe.Pointer(u16(text))))
}

func checked(b bool) uintptr {
	if b {
		return mfChecked
	}
	return 0
}

// showMenu is the quick right-click menu; every option lives in Settings.
func (a *App) showMenu() {
	m := call(pCreatePopupMenu)
	appendItem(m, mfString, idLook, "Settings\u2026")
	label := "Hide widget"
	if !a.cfg.ShowBar {
		label = "Show widget"
	}
	appendItem(m, mfString, idShowBar, label)
	appendItem(m, mfSeparator, 0, "")
	appendItem(m, mfString, idExit, "Exit")

	var pt point
	call(pGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	a.inMenu = true // don't re-raise the bar over our own menu
	call(pSetForegroundWindow, a.hwnd)
	cmd := call(pTrackPopupMenu, m, tpmReturnCmd|tpmRightButton|tpmNoNotify, uintptr(pt.X), uintptr(pt.Y), 0, a.hwnd, 0)
	a.inMenu = false
	call(pPostMessageW, a.hwnd, wmNull, 0, 0)
	call(pDestroyMenu, m)
	if cmd != 0 {
		a.command(int(cmd))
	}
}

func (a *App) command(id int) {
	switch {
	case id == idShowBar:
		a.cfg.ShowBar = !a.cfg.ShowBar
		if a.cfg.ShowBar {
			a.render()
			call(pShowWindow, a.hwnd, swShowNoActivate)
			a.raise()
		} else {
			call(pShowWindow, a.hwnd, swHide)
		}
	case id == idLock:
		a.cfg.Locked = !a.cfg.Locked
	case id == idClick:
		a.cfg.ClickThrough = !a.cfg.ClickThrough
		a.applyClickThrough()
	case id == idAutostart:
		setAutostart(!autostartEnabled())
	case id == idExit:
		call(pDestroyWindow, a.hwnd)
		return
	case id >= idTrayBase && id < idTrayBase+trayCount:
		a.cfg.Tray[id-idTrayBase] = !a.cfg.Tray[id-idTrayBase]
	case id >= idOpacityBase && id < idOpacityBase+len(opacities):
		a.cfg.Opacity = opacities[id-idOpacityBase]
		a.render()
	case id >= idStyleBase && id < idStyleBase+len(styleNames):
		a.setStyle(styleNames[id-idStyleBase].id)
	case id >= idSizeBase && id < idSizeBase+len(sizeSteps):
		a.cfg.SizePct = sizeSteps[id-idSizeBase].pct
		a.render()
	case id == idLook:
		a.openLook()
		return
	case id == idBackground:
		a.cfg.NoBackground = !a.cfg.NoBackground
		a.render()
	case id >= idIntervalBase && id < idIntervalBase+len(intervals):
		a.cfg.IntervalMs = intervals[id-idIntervalBase]
		call(pSetTimer, a.hwnd, timerID, uintptr(a.cfg.IntervalMs), 0)
	}
	a.ensureReachable()
	a.cfg.save()
	a.updateTray()
}
