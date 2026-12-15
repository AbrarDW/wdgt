//go:build windows

package main

import (
	"fmt"
	"math"
	"unsafe"
)

// Look window (redesign concept F): one small settings window with style
// tiles, a size picker, an opacity slider and toggles. Every change previews
// live on the widget. Drawn with the same GDI+ code as the widget.

var (
	pSetCapture      = modUser32.NewProc("SetCapture")
	pReleaseCapture  = modUser32.NewProc("ReleaseCapture")
	pTrackMouseEvent = modUser32.NewProc("TrackMouseEvent")
)

const (
	wmActivate    = 0x0006
	wmKeyDown     = 0x0100
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmMouseLeave  = 0x02A3
	vkEscape      = 0x1B
	swShow        = 5
	tmeLeave      = 0x2
)

type trackMouseEvent struct {
	CbSize    uint32
	DwFlags   uint32
	HwndTrack uintptr
	HoverTime uint32
}

func trackLeave(hwnd uintptr) {
	t := trackMouseEvent{CbSize: uint32(unsafe.Sizeof(trackMouseEvent{})), DwFlags: tmeLeave, HwndTrack: hwnd}
	call(pTrackMouseEvent, uintptr(unsafe.Pointer(&t)))
}

type hit struct {
	x, y, w, h float32
	act        func(x float32)
}

type LookWindow struct {
	hwnd     uintptr
	surf     surface
	visible  bool
	hits     []hit
	closeBtn rectF
	headerH  float32
	slider   rectF // track rect, for dragging
	dragging bool
}

func (a *App) lookK() float32 {
	if a.look.hwnd != 0 {
		return float32(call(pGetDpiForWindow, a.look.hwnd)) / 96
	}
	return float32(call(pGetDpiForSystem)) / 96
}

func (a *App) openLook() {
	l := &a.look
	if l.hwnd == 0 {
		l.hwnd = a.createPopup(wsExLayered|wsExTopmost|wsExToolWindow, "wdgt Settings")
		if l.hwnd == 0 {
			return
		}
	}
	l.visible = true
	a.renderLook()
	// Center on the widget's monitor.
	wk := a.monitor().RcWork
	x := wk.Left + (wk.Right-wk.Left-l.surf.w)/2
	y := wk.Top + (wk.Bottom-wk.Top-l.surf.h)/2
	l.surf.present(l.hwnd, 255, &point{x, y})
	call(pShowWindow, l.hwnd, swShow)
	call(pSetForegroundWindow, l.hwnd)
}

func (a *App) closeLook() {
	l := &a.look
	if l.visible {
		l.visible, l.dragging = false, false
		call(pReleaseCapture)
		call(pShowWindow, l.hwnd, swHide)
		a.cfg.save()
	}
}

func (a *App) renderLook() {
	l := &a.look
	if !l.visible || !a.gfx.init() {
		return
	}
	k := a.lookK()
	a.gfx.fonts(k)
	if l.surf.draw(func(gr uintptr) (float32, float32) { return a.paintLook(gr, k) }) {
		l.surf.present(l.hwnd, 255, nil)
	}
	a.gfx.fonts(a.k())
}

// paintLook draws the Settings window: Appearance on the left; tray icons,
// behavior and refresh rate on the right.
func (a *App) paintLook(gr uintptr, k float32) (float32, float32) {
	g := &a.gfx
	l := &a.look
	pad := 20 * k
	colL, colR, colGap := 400*k, 264*k, 32*k
	W := pad + colL + colGap + colR + pad
	draw := gr != 0
	l.hits = l.hits[:0]
	addHit := func(x, y, w, h float32, f func(float32)) { l.hits = append(l.hits, hit{x, y, w, h, f}) }
	sub := rgb(184, 191, 202)
	soft := rgb(196, 202, 212)
	section := func(x, y float32, t string) float32 {
		if draw {
			drawText(gr, g, t, g.fTag, x, y, sub, false)
		}
		return y + g.fTag.line + 9*k
	}
	toggle := func(x, y, w, rowH float32, label string, on bool, flip func()) float32 {
		box := 18 * k
		if draw {
			drawText(gr, g, label, g.fSmallR13, x, g.fSmallR13.midY(y+rowH/2), colText, false)
			bx, by := x+w-box, y+(rowH-box)/2
			if on {
				fillRoundRect(gr, bx, by, box, box, 5*k, argb(255, colOK))
				pen := newPen(argb(255, rgb(14, 17, 22)), 2.2*k)
				pts := []pointF{{bx + 4.5*k, by + 9.5*k}, {bx + 7.5*k, by + 12.5*k}, {bx + 13.5*k, by + 5.5*k}}
				call(gpDrawLines, gr, pen, uintptr(unsafe.Pointer(&pts[0])), 3)
				call(gpDeletePen, pen)
			} else {
				strokeRoundRect(gr, bx+0.75*k, by+0.75*k, box-1.5*k, box-1.5*k, 5*k, 1.5*k, argb(255, rgb(110, 118, 130)))
			}
		}
		addHit(x, y, w, rowH, func(float32) { flip(); a.render(); a.cfg.save() })
		return y + rowH
	}
	segmented := func(x, y, w float32, labels []string, sel int, pick func(int)) float32 {
		segH := 36 * k
		if draw {
			fillRoundRect(gr, x, y, w, segH, 10*k, argb(255, rgb(20, 22, 27)))
		}
		n := float32(len(labels))
		sw := (w - 6*k - 4*k*(n-1)) / n
		for i, lb := range labels {
			bx := x + 3*k + float32(i)*(sw+4*k)
			if draw {
				if i == sel {
					fillRoundRect(gr, bx, y+3*k, sw, segH-6*k, 8*k, argb(255, rgb(43, 48, 58)))
				}
				lw, _ := g.measure(lb, g.fMain)
				lc := soft
				if i == sel {
					lc = colText
				}
				drawText(gr, g, lb, g.fMain, bx+(sw-lw)/2, g.fMain.midY(y+segH/2), lc, false)
			}
			i := i
			addHit(bx, y, sw, segH, func(float32) { pick(i); a.cfg.save() })
		}
		return y + segH
	}

	if draw {
		H := a.lookHeight(k)
		fillRoundRect(gr, 0, 0, W, H, 14*k, argb(255, rgb(27, 30, 36)))
		strokeRoundRect(gr, 0.5, 0.5, W-1, H-1, 14*k, 1, argb(26, rgb(255, 255, 255)))
	}

	// Header: title + close.
	y := pad
	if draw {
		drawText(gr, g, "Settings", g.fTitle, pad, y, colText, false)
	}
	cb := 28 * k
	l.closeBtn = rectF{W - pad - cb, y + (g.fTitle.line-cb)/2, cb, cb}
	if draw {
		c := l.closeBtn
		fillRoundRect(gr, c.X, c.Y, cb, cb, 8*k, argb(15, rgb(255, 255, 255)))
		m := 9.5 * k
		line(gr, c.X+m, c.Y+m, c.X+cb-m, c.Y+cb-m, 1.8*k, argb(255, soft))
		line(gr, c.X+cb-m, c.Y+m, c.X+m, c.Y+cb-m, 1.8*k, argb(255, soft))
	}
	addHit(l.closeBtn.X, l.closeBtn.Y, cb, cb, func(float32) { a.closeLook() })
	y += g.fTitle.line + 16*k
	l.headerH = y
	top := y

	// ----- left column: appearance -----
	x := pad
	y = section(x, y, "STYLE")
	cols, tgap, tileH := 4, 8*k, 76*k
	tileW := (colL - tgap*float32(cols-1)) / float32(cols)
	for i, st := range styleNames {
		tx := x + float32(i%cols)*(tileW+tgap)
		ty := y + float32(i/cols)*(tileH+tgap)
		sel := a.cfg.Style == st.id
		if draw {
			if sel {
				fillRoundRect(gr, tx, ty, tileW, tileH, 10*k, argb(26, colOK))
				strokeRoundRect(gr, tx+1*k, ty+1*k, tileW-2*k, tileH-2*k, 10*k, 2*k, argb(255, colOK))
			} else {
				fillRoundRect(gr, tx, ty, tileW, tileH, 10*k, argb(255, rgb(20, 22, 27)))
				strokeRoundRect(gr, tx+0.5, ty+0.5, tileW-1, tileH-1, 10*k, 1, argb(26, rgb(255, 255, 255)))
			}
			a.tileThumb(gr, st.id, tx+tileW/2, ty+tileH/2-8*k, k)
			lw, _ := g.measure(st.label, g.fSmall)
			lc := soft
			if sel {
				lc = colText
			}
			drawText(gr, g, st.label, g.fSmall, tx+(tileW-lw)/2, ty+tileH-g.fSmall.line-9*k, lc, false)
		}
		id := st.id
		addHit(tx, ty, tileW, tileH, func(float32) { a.setStyle(id) })
	}
	rows := (len(styleNames) + cols - 1) / cols
	y += float32(rows)*(tileH+tgap) - tgap + 18*k

	y = section(x, y, "SIZE")
	sizeSel, sizeLabels := 1, []string{}
	for i, sz := range sizeSteps {
		sizeLabels = append(sizeLabels, sz.label)
		if a.cfg.SizePct == sz.pct {
			sizeSel = i
		}
	}
	y = segmented(x, y, colL, sizeLabels, sizeSel, func(i int) { a.cfg.SizePct = sizeSteps[i].pct; a.render() })
	y += 18 * k

	if draw {
		drawText(gr, g, "OPACITY", g.fTag, x, y, sub, false)
		v := fmt.Sprintf("%d%%", a.cfg.Opacity)
		vw, _ := g.measure(v, g.fMain)
		drawText(gr, g, v, g.fMain, x+colL-vw, y+(g.fTag.line-g.fMain.line)/2, colText, false)
	}
	y += g.fTag.line + 12*k
	trackH, thumb := 4*k, 16*k
	l.slider = rectF{x + thumb/2, y + thumb/2 - trackH/2, colL - thumb, trackH}
	frac := float32(a.cfg.Opacity-40) / 60
	if draw {
		s := l.slider
		fillRoundRect(gr, s.X, s.Y, s.W, trackH, trackH/2, argb(30, rgb(255, 255, 255)))
		fillRoundRect(gr, s.X, s.Y, max(trackH, s.W*frac), trackH, trackH/2, argb(255, colOK))
		fillEllipse(gr, s.X+s.W*frac-thumb/2, y, thumb, thumb, argb(255, colText))
	}
	addHit(x, y-6*k, colL, thumb+12*k, func(px float32) { l.dragging = true; a.setOpacityFromX(px) })
	y += thumb + 14*k

	y = toggle(x, y, colL, 38*k, "Background panel", !a.cfg.NoBackground, func() { a.cfg.NoBackground = !a.cfg.NoBackground })
	y = toggle(x, y, colL, 38*k, "Show history lines", !a.cfg.NoHistory, func() { a.cfg.NoHistory = !a.cfg.NoHistory })
	y = toggle(x, y, colL, 38*k, "Separate iGPU / dGPU", !a.cfg.MergeGPU, func() { a.cfg.MergeGPU = !a.cfg.MergeGPU })
	leftBottom := y

	// ----- right column: tray icons, behavior, refresh rate -----
	x = pad + colL + colGap
	if draw {
		line(gr, x-colGap/2, top, x-colGap/2, leftBottom, 1, argb(18, rgb(255, 255, 255)))
	}
	y = section(x, top, "TRAY ICONS")
	for _, it := range trayMenu {
		slot := it.slot
		y = toggle(x, y, colR, 34*k, it.label, a.cfg.Tray[slot], func() {
			a.cfg.Tray[slot] = !a.cfg.Tray[slot]
			a.ensureReachable()
			a.updateTray()
		})
	}
	y += 16 * k
	y = section(x, y, "BEHAVIOR")
	y = toggle(x, y, colR, 34*k, "Show floating widget", a.cfg.ShowBar, func() { a.command(idShowBar) })
	y = toggle(x, y, colR, 34*k, "Lock position", a.cfg.Locked, func() { a.cfg.Locked = !a.cfg.Locked })
	y = toggle(x, y, colR, 34*k, "Click opens Task Manager", !a.cfg.NoClickTaskMgr, func() { a.cfg.NoClickTaskMgr = !a.cfg.NoClickTaskMgr })
	y = toggle(x, y, colR, 34*k, "Click-through widget", a.cfg.ClickThrough, func() {
		a.cfg.ClickThrough = !a.cfg.ClickThrough
		a.applyClickThrough()
		a.ensureReachable()
		a.updateTray()
	})
	y = toggle(x, y, colR, 34*k, "Start with Windows", autostartEnabled(), func() { setAutostart(!autostartEnabled()) })
	y += 16 * k
	y = section(x, y, "REFRESH RATE")
	rateSel, rateLabels := 1, []string{}
	for i, iv := range intervals {
		lb := fmt.Sprintf("%d ms", iv)
		if iv >= 1000 {
			lb = fmt.Sprintf("%d s", iv/1000)
		}
		rateLabels = append(rateLabels, lb)
		if a.cfg.IntervalMs == iv {
			rateSel = i
		}
	}
	y = segmented(x, y, colR, rateLabels, rateSel, func(i int) {
		a.cfg.IntervalMs = intervals[i]
		call(pSetTimer, a.hwnd, timerID, uintptr(a.cfg.IntervalMs), 0)
	})

	y = max(y, leftBottom) + 18*k
	if draw {
		drawText(gr, g, "Changes apply instantly \u00b7 Esc or click outside to close", g.fSmall, pad, y, colLabel, false)
	}
	y += g.fSmall.line + pad
	return W, y
}

func (a *App) lookHeight(k float32) float32 {
	hits := a.look.hits
	_, h := a.paintLook(0, k)
	a.look.hits = hits
	return h
}

// tileThumb draws a tiny picture of each style, centered at (cx, cy).
func (a *App) tileThumb(gr uintptr, id string, cx, cy, k float32) {
	dim := argb(46, rgb(255, 255, 255))
	switch id {
	case styleCapsule:
		fillRoundRect(gr, cx-28*k, cy-6*k, 56*k, 12*k, 6*k, dim)
		for i := 0; i < 3; i++ {
			fillEllipse(gr, cx-17*k+float32(i)*14*k, cy-2.5*k, 5*k, 5*k, argb(255, []uint32{colOK, colDGPU, colGood}[i]))
		}
	case styleBar:
		fillRoundRect(gr, cx-30*k, cy-4*k, 60*k, 8*k, 4*k, dim)
	case styleRings:
		for i, c := range []uint32{colOK, colWarn, colGood} {
			ringGauge(gr, cx-27*k+float32(i)*19*k, cy-8*k, 16*k, 2.4*k, []float64{0.3, 0.55, 0.8}[i], c)
		}
	case styleOrbit:
		ringGauge(gr, cx-13*k, cy-13*k, 26*k, 2.6*k, 0.35, colOK)
		ringGauge(gr, cx-9*k, cy-9*k, 18*k, 2.6*k, 0.6, rgb(167, 139, 250))
		ringGauge(gr, cx-5*k, cy-5*k, 10*k, 2.6*k, 0.8, rgb(94, 234, 212))
	case stylePanel:
		for i, w := range []float32{0.7, 0.9, 0.55} {
			fillRoundRect(gr, cx-22*k, cy-9*k+float32(i)*7*k, 44*k*w, 4*k, 2*k, dim)
		}
	case styleEdge:
		fillRoundRect(gr, cx-28*k, cy-14*k, 56*k, 3*k, 1.5*k, argb(255, colOK))
	case styleSideTab:
		fillRoundRect(gr, cx+14*k, cy-12*k, 14*k, 24*k, 3*k, dim)
		for i := 0; i < 3; i++ {
			fillRoundRect(gr, cx+17*k, cy-9*k+float32(i)*6*k, 8*k, 3*k, 1.5*k, argb(255, colOK))
		}
	}
}

func (a *App) setOpacityFromX(x float32) {
	s := a.look.slider
	f := math.Max(0, math.Min(1, float64((x-s.X)/s.W)))
	a.cfg.Opacity = 40 + int(math.Round(f*60))
	a.render()
}

// setStyle switches the widget style; leaving a docked style restores the
// last free position.
func (a *App) setStyle(id string) {
	wasDocked := a.docked()
	a.cfg.Style, a.hover, a.anim, a.animTarget = id, false, 0, 0
	if wasDocked && !a.docked() && a.cfg.HasPos && onScreen(a.cfg.X, a.cfg.Y) {
		call(pSetWindowPos, a.hwnd, 0, uintptr(a.cfg.X), uintptr(a.cfg.Y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
	}
	a.render()
	a.cfg.save()
}

func lparamXY(lp uintptr) (int32, int32) {
	return int32(int16(lp & 0xFFFF)), int32(int16((lp >> 16) & 0xFFFF))
}

// lookProc handles input for the Look window.
func (a *App) lookProc(hwnd, m, wp, lp uintptr) (uintptr, bool) {
	l := &a.look
	switch uint32(m) {
	case wmNcHitTest:
		sx, sy := lparamXY(lp)
		var r rect
		call(pGetWindowRect, hwnd, uintptr(unsafe.Pointer(&r)))
		x, y := float32(sx-r.Left), float32(sy-r.Top)
		c := l.closeBtn
		if y < l.headerH && !(x >= c.X && x <= c.X+c.W && y >= c.Y && y <= c.Y+c.H) {
			return htCaption, true // drag by the header
		}
		return htClient, true
	case wmLButtonDown:
		x, y := lparamXY(lp)
		fx, fy := float32(x), float32(y)
		for _, h := range l.hits {
			if fx >= h.x && fx <= h.x+h.w && fy >= h.y && fy <= h.y+h.h {
				h.act(fx)
				if l.dragging {
					call(pSetCapture, hwnd)
				}
				if l.visible {
					a.renderLook()
				}
				break
			}
		}
		return 0, true
	case wmMouseMove:
		if l.dragging {
			x, _ := lparamXY(lp)
			a.setOpacityFromX(float32(x))
			a.renderLook()
		}
		return 0, true
	case wmLButtonUp:
		if l.dragging {
			l.dragging = false
			call(pReleaseCapture)
			a.cfg.save()
		}
		return 0, true
	case wmKeyDown:
		if wp == vkEscape {
			a.closeLook()
		}
		return 0, true
	case wmActivate:
		if loword(wp) == 0 && !l.dragging { // deactivated: behave like a popover
			a.closeLook()
		}
		return 0, true
	}
	return 0, false
}
