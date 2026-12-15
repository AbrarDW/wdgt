//go:build windows

package main

import (
	"fmt"
	"math"
	"unsafe"
)

// Tray hover card (redesign concept E): a rich popup that replaces the plain
// tooltip. The shell sends NIN_POPUPOPEN / NIN_POPUPCLOSE for icons that use
// NOTIFYICON_VERSION_4 without NIF_SHOWTIP.

const (
	ninPopupOpen  = 0x0406
	ninPopupClose = 0x0407
)

type Card struct {
	hwnd    uintptr
	surf    surface
	which   int
	visible bool
	ax, ay  int32 // anchor (icon position, screen px)
}

var popupClass = u16("wdgtPopup")

func (a *App) createPopup(ex uintptr, title string) uintptr {
	return call(pCreateWindowExW, ex, uintptr(unsafe.Pointer(popupClass)), uintptr(unsafe.Pointer(u16(title))),
		wsPopup, 0, 0, 1, 1, 0, 0, call(pGetModuleHandleW, 0), 0)
}

func (a *App) showCard(which int, ax, ay int32) {
	c := &a.card
	if c.hwnd == 0 {
		c.hwnd = a.createPopup(wsExLayered|wsExTopmost|wsExToolWindow|wsExNoActivate|wsExTransparent, "")
		if c.hwnd == 0 {
			return
		}
	}
	c.which, c.ax, c.ay, c.visible = which, ax, ay, true
	a.renderCard()
	call(pShowWindow, c.hwnd, swShowNoActivate)
	call(pSetWindowPos, c.hwnd, ^uintptr(0), 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

func (a *App) hideCard() {
	if a.card.visible {
		a.card.visible = false
		call(pShowWindow, a.card.hwnd, swHide)
	}
}

func (a *App) cardK() float32 { return float32(call(pGetDpiForSystem)) / 96 }

func (a *App) renderCard() {
	c := &a.card
	if !c.visible || !a.gfx.init() {
		return
	}
	k := a.cardK()
	a.gfx.fonts(k)
	if !c.surf.draw(func(gr uintptr) (float32, float32) { return a.paintCard(gr, k) }) {
		return
	}
	a.gfx.fonts(a.k()) // restore the widget's fonts

	// Above the icon, kept inside the work area of the icon's monitor.
	w, h := c.surf.w, c.surf.h
	pt := uintptr(uint32(c.ax)) | uintptr(uint32(c.ay))<<32
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	call(pGetMonitorInfoW, call(pMonitorFromPoint, pt, 2), uintptr(unsafe.Pointer(&mi)))
	wk := mi.RcWork
	gap := int32(14 * k)
	x := c.ax - w/2
	y := c.ay - h - gap
	if y < wk.Top {
		y = c.ay + gap
	}
	x = max(wk.Left+4, min(x, wk.Right-w-4))
	y = max(wk.Top+4, min(y, wk.Bottom-h-4))
	c.surf.present(c.hwnd, 255, &point{x, y})
}

func (a *App) paintCard(gr uintptr, k float32) (float32, float32) {
	g := &a.gfx
	s := a.snap
	W := 250 * k
	pad := 14 * k
	inner := W - 2*pad
	y := 12 * k
	draw := gr != 0
	text := func(t string, f gfont, x float32, col uint32) {
		if draw {
			drawText(gr, g, t, f, x, y, col, false)
		}
	}
	right := func(t string, f gfont, col uint32) {
		tw, _ := g.measure(t, f)
		text(t, f, W-pad-tw, col)
	}
	if draw {
		H := a.cardHeight(k)
		fillRoundRect(gr, 0, 0, W, H, 12*k, argb(250, rgb(27, 30, 36)))
		strokeRoundRect(gr, 0.5, 0.5, W-1, H-1, 12*k, 1, argb(26, rgb(255, 255, 255)))
	}
	n := a.chartSamples()

	switch a.card.which {
	case trayCPU, trayRAM:
		title, v, col, hist := "Processor", s.CPU, loadColor(s.CPU), a.hist.cpu
		sub := "Usage over the last minute"
		if a.card.which == trayRAM {
			title, v, col, hist = "Memory", s.RAM, loadColor(s.RAM), a.hist.ram
			sub = fmt.Sprintf("%.1f of %.1f GB in use", s.RAMUsed, s.RAMTotal)
		}
		text(title, g.fMain, pad, colText)
		right(pct(v), g.fVal, col)
		y += g.fVal.line + 2*k
		text(sub, g.fSmall, pad, colLabel)
		y += g.fSmall.line + 6*k
		if draw {
			areaChart(gr, pad, y, inner, 30*k, last(hist, n), n, col)
		}
		y += 30 * k

	case trayGPU, trayDGPU:
		text("Graphics", g.fMain, pad, colText)
		y += g.fMain.line + 8*k
		tag := 14 * k
		asleep := false
		gpus := s.GPUs
		if len(gpus) == 0 {
			gpus = []GPUInfo{{Name: "GPU", Util: s.GPU, Active: true, Merged: true}}
		}
		for _, gi := range gpus {
			letter, tc := gpuTag(gi)
			if draw {
				a.tagChip(gr, pad, y+(g.fMain.line-tag)/2, tag, letter, tc, gi.Active)
			}
			text(gi.Name, g.fMain, pad+tag+8*k, rgb(196, 202, 212))
			if gi.Active {
				right(pct(gi.Util), g.fMain, loadColor(gi.Util))
			} else {
				asleep = true
				right("asleep", g.fMain, colLabel)
			}
			y += g.fMain.line + 6*k
		}
		if asleep {
			y += 2 * k
			text("Asleep GPUs wake up for games and GPU apps.", g.fSmall, pad, colLabel)
			y += g.fSmall.line
		}

	case trayBAT:
		b := s.Bat
		text("Battery", g.fMain, pad, colText)
		right(pct(b.Percent), g.fVal, batColor(b))
		y += g.fVal.line + 2*k
		state, scol := "On battery", colText
		switch {
		case b.Charging:
			state, scol = "Charging", colGood
		case b.OnAC:
			state, scol = "Plugged in", colLabel
		}
		if b.RateKnown && b.RateW != 0 {
			state += " " + rateStr(b.RateW)
		}
		if b.Charging && draw {
			iconBolt(gr, pad, y+(g.fMain.line-12*k)/2, 12*k, colGood)
		}
		sx := pad
		if b.Charging {
			sx += 14 * k
		}
		text(state, g.fMain, sx, scol)
		if b.Minutes >= 0 {
			t := durStr(b.Minutes) + " left"
			if b.RateW > 0 {
				t = "full in " + durStr(b.Minutes)
			}
			right(t, g.fSmallR, colLabel)
		}
		y += g.fMain.line + 8*k
		barH := 6 * k
		if draw {
			fillRoundRect(gr, pad, y, inner, barH, barH/2, argb(23, rgb(255, 255, 255)))
			fillRoundRect(gr, pad, y, max(barH, inner*float32(math.Min(b.Percent, 100)/100)), barH, barH/2, argb(255, batColor(b)))
		}
		y += barH + 6*k
		if b.FullWh > 0 {
			text(fmt.Sprintf("%.1f / %.1f Wh", b.CapWh, b.FullWh), g.fSmall, pad, colLabel)
		}
		if b.Voltage > 0 {
			right(fmt.Sprintf("%.2f V", b.Voltage), g.fSmall, colLabel)
		}
		y += g.fSmall.line
	}
	return W, y + 12*k
}

// cardHeight runs the measure pass so the background can be drawn first.
func (a *App) cardHeight(k float32) float32 {
	_, h := a.paintCard(0, k)
	return h
}
