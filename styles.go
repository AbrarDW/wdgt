//go:build windows

package main

import (
	"fmt"
	"math"
	"unsafe"
)

// Redesign concepts B (Rings, Orbit), C (Panel) and D (Edge strip, Side tab).

// ---------- shared pieces ----------

func gpuName(g GPUInfo) string {
	switch {
	case g.Merged:
		return "GPU"
	case g.Integrated:
		return "iGPU"
	}
	return "dGPU"
}

// ringGauge draws a track + value arc inside the d x d box at (x, y).
func ringGauge(gr uintptr, x, y, d, stroke float32, frac float64, color uint32) {
	track := newPen(argb(26, rgb(255, 255, 255)), stroke)
	rx, ry, rd := x+stroke/2, y+stroke/2, d-stroke
	call(gpDrawEllipse, gr, track, f32(rx), f32(ry), f32(rd), f32(rd))
	call(gpDeletePen, track)
	if frac > 0.004 {
		p := newPen(argb(255, color), stroke)
		call(gpDrawArc, gr, p, f32(rx), f32(ry), f32(rd), f32(rd), f32(-90), f32(float32(math.Min(frac, 1)*360)))
		call(gpDeletePen, p)
	}
}

// areaChart: filled history chart, values 0..100, newest on the right.
func areaChart(gr uintptr, x, y, w, h float32, vals []float64, n int, color uint32) {
	line(gr, x, y+h-0.5, x+w, y+h-0.5, 1, argb(20, rgb(255, 255, 255)))
	if len(vals) < 2 {
		return
	}
	pts := make([]pointF, 0, len(vals)+2)
	step := w / float32(max(n-1, 1))
	x0 := x + w - step*float32(len(vals)-1)
	for i, v := range vals {
		pts = append(pts, pointF{x0 + step*float32(i), y + h - float32(math.Min(v, 100)/100)*(h-2)})
	}
	poly := append([]pointF{{x0, y + h}}, pts...)
	poly = append(poly, pointF{x + w, y + h})
	var b uintptr
	call(gpCreateSolidFill, uintptr(argb(41, color)), uintptr(unsafe.Pointer(&b)))
	call(gpFillPolygon, gr, b, uintptr(unsafe.Pointer(&poly[0])), uintptr(len(poly)), 0)
	call(gpDeleteBrush, b)
	pen := newPen(argb(255, color), 1.6)
	call(gpSetPenLineJoin, pen, 2)
	call(gpDrawLines, gr, pen, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	call(gpDeletePen, pen)
}

// chartSamples is how many samples make up 60 seconds at the current rate.
func (a *App) chartSamples() int {
	return min(histMax, max(2, 60000/max(a.cfg.IntervalMs, 1)))
}

// ---------- B: Rings ----------

func (a *App) paintRings(gr uintptr) (float32, float32) {
	g, k := &a.gfx, a.k()
	gs := a.gauges()
	// Mockup B: padding 14/18, 16 px gaps, 56 px rings (5 px stroke), 64 px cells.
	padX, padY, gap := 18*k, 14*k, 16*k
	d, stroke := 56*k, 5*k
	tag := 12 * k
	lf, sf := g.fLabel, g.fSmall

	anySub := false
	cells := make([]float32, len(gs))
	for i, it := range gs {
		lw, _ := g.measure(it.label, lf)
		if it.gpu {
			lw += tag + 4*k
		}
		sw, _ := g.measure(it.sub, sf)
		anySub = anySub || it.sub != ""
		cells[i] = max(64*k, lw, sw)
	}
	w := 2 * padX
	for i, c := range cells {
		w += c
		if i > 0 {
			w += gap
		}
	}
	h := padY + d + 6*k + lf.line + padY
	if anySub {
		h += 6*k + sf.line
	}
	if gr == 0 {
		return w, h
	}

	a.panelBg(gr, 0, 0, w, h, 18*k)
	shadow := !a.background()
	x := padX
	for i, it := range gs {
		cx := x + cells[i]/2
		rx, ry := cx-d/2, padY
		if !a.background() {
			fillEllipse(gr, rx, ry, d, d, argb(209, colBg))
		}
		ringGauge(gr, rx, ry, d, stroke, it.frac, it.color)
		cy := ry + d/2
		f := g.fRing
		switch {
		case it.asleep:
			iconMoon(gr, cx-9*k, cy-9*k, 18*k, colLabel)
		case it.charging:
			// Number + bolt stacked and centered as one group on the digits' ink.
			digitH, boltH, gapV := 0.72*f.px, 10*k, 2*k
			top := cy - (digitH+gapV+boltH)/2
			vw, _ := g.measure(it.value, f)
			drawText(gr, g, it.value, f, cx-vw/2, top-(f.asc-0.72)*f.px, colText, false)
			iconBolt(gr, cx-boltH/2, top+digitH+gapV, boltH, colGood)
		default:
			vw, _ := g.measure(it.value, f)
			drawText(gr, g, it.value, f, cx-vw/2, f.midY(cy), colText, false)
		}

		ly := ry + d + 6*k
		lw, _ := g.measure(it.label, lf)
		if it.gpu {
			total := tag + 4*k + lw
			lx := cx - total/2
			a.tagChip(gr, lx, ly+(lf.line-tag)/2, tag, it.tag, it.tagCol, !it.asleep)
			drawText(gr, g, it.label, lf, lx+tag+4*k, ly, colLabel, shadow)
		} else {
			drawText(gr, g, it.label, lf, cx-lw/2, ly, colLabel, shadow)
		}
		if it.sub != "" {
			sw, _ := g.measure(it.sub, sf)
			drawText(gr, g, it.sub, sf, cx-sw/2, ly+lf.line+6*k, it.subCol, shadow)
		}
		x += cells[i] + gap
	}
	return w, h
}

// ---------- B: Orbit (concentric CPU / GPU / RAM) ----------

func (a *App) paintOrbit(gr uintptr) (float32, float32) {
	g, k := &a.gfx, a.k()
	s := a.snap
	pad := 12 * k
	D, stroke := 72*k, 5*k
	purple, teal := rgb(167, 139, 250), rgb(94, 234, 212)

	type row struct {
		dot   uint32
		label string
		value string
		col   uint32
		bolt  bool
	}
	gpuVal, gpuCol := pct(s.GPU), colText
	if v := a.gpuView(); len(v) > 0 && !v[0].Merged {
		active := false
		for _, gi := range v {
			active = active || gi.Active
		}
		if !active {
			gpuVal, gpuCol = "asleep", colLabel
		}
	}
	rows := []row{
		{colOK, "CPU", pct(s.CPU), colText, false},
		{purple, "GPU", gpuVal, gpuCol, false},
		{teal, "RAM", pct(s.RAM), colText, false},
	}
	if b := s.Bat; b.Present {
		ex, ec := a.batExtra()
		rows = append(rows, row{0, pct(b.Percent), ex, ec, b.Charging})
	}
	labelW, _ := g.measure("RAM ", g.fMain)
	valW := float32(0)
	for _, r := range rows {
		vw, _ := g.measure(r.value, g.fMain)
		valW = max(valW, vw)
		if r.dot == 0 {
			lw, _ := g.measure(r.label+" ", g.fMain)
			labelW = max(labelW, lw)
		}
	}
	rowH := g.fMain.line + 3*k
	legendW := 14*k + labelW + valW
	w := pad + D + 14*k + legendW + pad
	h := pad + max(D, rowH*float32(len(rows))) + pad
	if gr == 0 {
		return w, h
	}

	a.panelBg(gr, 0, 0, w, h, 16*k)
	shadow := !a.background()
	ox, oy := pad, (h-D)/2
	if !a.background() {
		fillEllipse(gr, ox, oy, D, D, argb(209, colBg))
	}
	fr := []struct {
		inset float32
		frac  float64
		col   uint32
	}{{0, s.CPU / 100, colOK}, {8 * k, s.GPU / 100, purple}, {16 * k, s.RAM / 100, teal}}
	for _, f := range fr {
		ringGauge(gr, ox+f.inset, oy+f.inset, D-2*f.inset, stroke, f.frac, f.col)
	}

	lx := pad + D + 14*k
	ly := (h - rowH*float32(len(rows))) / 2
	for _, r := range rows {
		cy := ly + rowH/2
		if r.bolt {
			iconBolt(gr, lx-1*k, cy-5.5*k, 11*k, colGood)
		} else if r.dot != 0 {
			fillEllipse(gr, lx, cy-4*k, 8*k, 8*k, argb(255, r.dot))
		}
		lcol := colLabel
		if r.dot == 0 {
			lcol = colText
		}
		drawText(gr, g, r.label, g.fMain, lx+14*k, cy-g.fMain.line/2, lcol, shadow)
		drawText(gr, g, r.value, g.fMain, lx+14*k+labelW, cy-g.fMain.line/2, r.col, shadow)
		ly += rowH
	}
	return w, h
}

// ---------- C: Panel (mini dashboard with 60 s history) ----------

func (a *App) paintPanel(gr uintptr) (float32, float32) {
	g, k := &a.gfx, a.k()
	s := a.snap
	W := 300 * k
	padX, padY := 16*k, 14*k
	inner := W - 2*padX
	charts := !a.cfg.NoHistory && !a.cfg.PanelClosed
	chartH := 26 * k
	n := a.chartSamples()
	shadow := !a.background()

	type prow struct {
		label, detail, value string
		col                  uint32
		hist                 []float64
		tag                  string
		tagCol               uint32
		asleep               bool
	}
	rows := []prow{{label: "CPU", value: pct(s.CPU), col: loadColor(s.CPU), hist: a.hist.cpu}}
	for i, gi := range a.gpuView() {
		r := prow{label: "GPU", detail: gi.Name, value: pct(gi.Util), col: loadColor(gi.Util), hist: a.gpuHist(i)}
		r.tag, r.tagCol = gpuTag(gi)
		if gi.Merged {
			r.detail = ""
		}
		if !gi.Active {
			r.detail, r.value, r.col, r.asleep = gi.Name+" · asleep", "—", colLabel, true
		}
		rows = append(rows, r)
	}
	rows = append(rows, prow{label: "RAM", detail: fmt.Sprintf("%.1f / %.1f GB", s.RAMUsed, s.RAMTotal), value: pct(s.RAM), col: loadColor(s.RAM), hist: a.hist.ram})

	// --- measure ---
	headH := g.fTag.line
	rowHead := max(g.fVal.line, g.fMain.line)
	y := padY + headH + 10*k
	for range rows {
		y += rowHead
		if charts {
			y += 3*k + chartH
		}
		y += 10 * k
	}
	b := s.Bat
	if b.Present {
		y += 2 * k // divider
		y += 10*k + g.fBig.line
		if !a.cfg.PanelClosed {
			y += 8*k + 6*k + 5*k + g.fSmall.line
		}
		y += 2 * k
	}
	H := y + padY - 10*k
	a.panelHeaderH = padY + headH + 6*k
	if gr == 0 {
		return W, H
	}

	// --- draw ---
	a.panelBg(gr, 0, 0, W, H, 14*k)
	drawText(gr, g, "SYSTEM", g.fTag, padX, padY, colLabel, shadow)
	hint := fmt.Sprintf("last %d s", n*a.cfg.IntervalMs/1000)
	if a.cfg.PanelClosed {
		hint = "click to expand"
	} else if a.cfg.NoHistory {
		hint = "click to collapse"
	}
	hw, _ := g.measure(hint, g.fSmall)
	drawText(gr, g, hint, g.fSmall, W-padX-hw, padY+(headH-g.fSmall.line)/2, colLabel, shadow)

	y = padY + headH + 10*k
	tag := 14 * k
	for _, r := range rows {
		x := padX
		baseline := y + rowHead - g.fMain.line
		if r.tag != "" {
			a.tagChip(gr, x, baseline+(g.fMain.line-tag)/2, tag, r.tag, r.tagCol, !r.asleep)
			x += tag + 7*k
		}
		drawText(gr, g, r.label, g.fMain, x, baseline, colLabel, shadow)
		lw, _ := g.measure(r.label, g.fMain)
		if r.detail != "" {
			drawText(gr, g, r.detail, g.fSmall, x+lw+8*k, baseline+(g.fMain.line-g.fSmall.line)/2+1*k, colLabel, shadow)
		}
		vw, _ := g.measure(r.value, g.fVal)
		drawText(gr, g, r.value, g.fVal, W-padX-vw, y+rowHead-g.fVal.line, r.col, shadow)
		y += rowHead
		if charts {
			y += 3 * k
			h := r.hist
			if r.asleep {
				h = nil
			}
			areaChart(gr, padX, y, inner, chartH, last(h, n), n, r.col)
			y += chartH
		}
		y += 10 * k
	}

	if b.Present {
		line(gr, padX, y, W-padX, y, 1, argb(20, rgb(255, 255, 255)))
		y += 2*k + 10*k
		big := pct(b.Percent)
		bw, _ := g.measure(big, g.fBig)
		drawText(gr, g, big, g.fBig, padX, y, colText, shadow)
		tx := padX + bw + 12*k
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
		l1 := y + g.fBig.line/2 - g.fMain.line - 1*k
		if b.Charging {
			iconBolt(gr, tx, l1+(g.fMain.line-12*k)/2, 12*k, colGood)
			drawText(gr, g, state, g.fMain, tx+13*k, l1, scol, shadow)
		} else {
			drawText(gr, g, state, g.fMain, tx, l1, scol, shadow)
		}
		if b.Minutes >= 0 {
			t := durStr(b.Minutes) + " left"
			if b.RateW > 0 {
				t = "Full in " + durStr(b.Minutes)
			}
			drawText(gr, g, t, g.fSmallR, tx, l1+g.fMain.line+2*k, colLabel, shadow)
		}
		y += g.fBig.line
		if !a.cfg.PanelClosed {
			y += 8 * k
			barH := 6 * k
			fillRoundRect(gr, padX, y, inner, barH, barH/2, argb(23, rgb(255, 255, 255)))
			fillRoundRect(gr, padX, y, max(barH, inner*float32(math.Min(b.Percent, 100)/100)), barH, barH/2, argb(255, batColor(b)))
			y += barH + 5*k
			if b.FullWh > 0 {
				drawText(gr, g, fmt.Sprintf("%.1f / %.1f Wh", b.CapWh, b.FullWh), g.fSmall, padX, y, colLabel, shadow)
			}
			if b.Voltage > 0 {
				v := fmt.Sprintf("%.2f V", b.Voltage)
				vw, _ := g.measure(v, g.fSmall)
				drawText(gr, g, v, g.fSmall, W-padX-vw, y, colLabel, shadow)
			}
		}
	}
	return W, H
}

// ---------- D: Edge strip (4 px line at the top of the screen) ----------

// drawTextA draws text with an extra opacity (0..1), for fades.
func drawTextA(gr uintptr, g *Gfx, s string, f gfont, x, y float32, color uint32, alpha float32) {
	u := utf16NoNul(s)
	if len(u) == 0 || gr == 0 || alpha <= 0.01 {
		return
	}
	var b uintptr
	call(gpCreateSolidFill, uintptr(argb(byte(255*min(alpha, 1)), color)), uintptr(unsafe.Pointer(&b)))
	r := rectF{X: x, Y: y}
	call(gpDrawString, gr, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), f.h, uintptr(unsafe.Pointer(&r)), g.format, b)
	call(gpDeleteBrush, b)
}

func fillPath(gr, path uintptr, color uint32) {
	var b uintptr
	call(gpCreateSolidFill, uintptr(color), uintptr(unsafe.Pointer(&b)))
	call(gpFillPath, gr, b, path)
	call(gpDeleteBrush, b)
	call(gpDeletePath, path)
}

func (a *App) paintEdge(gr uintptr) (float32, float32) {
	g, k := &a.gfx, a.k()
	gs := a.gauges()
	e := a.ease() // 0 = collapsed line, 1 = fully open
	pad, colW, lineH := 10*k, 66*k, 4*k
	W := 2*pad + colW*float32(len(gs))
	contentH := 8*k + g.fSmall.line + 2*k + g.fMain.line + 9*k
	H0 := lineH + 3*k // a little invisible margin makes the line easier to hover
	H := H0 + (lineH+contentH-H0)*e
	if gr == 0 {
		return W, H
	}
	fillRoundRect(gr, 0, 0, W, H, 0, argb(3, 0))
	if e > 0.01 {
		r := 12 * k
		fillPath(gr, roundRectPath(0, -r, W, H+r, r), argb(246, colBg)) // only the bottom corners show
	}
	slide := -(1 - e) * contentH * 0.6 // content slides down as the sheet opens
	for i, it := range gs {
		x := pad + colW*float32(i) + 1.5*k
		sw := colW - 3*k
		fillRoundRect(gr, x, 0, sw, lineH, lineH/2, argb(40, rgb(255, 255, 255)))
		if it.frac > 0.004 {
			fillRoundRect(gr, x, 0, max(lineH, sw*float32(math.Min(it.frac, 1))), lineH, lineH/2, argb(255, it.color))
		}
		if e <= 0.01 {
			continue
		}
		cx := x + sw/2
		label := it.label
		if it.gpu {
			label = gpuName(a.gpuView()[i-1])
		}
		if it.label == "BAT" && it.sub != "" {
			label = "BAT " + firstPart(it.sub)
		}
		lw, _ := g.measure(label, g.fSmall)
		ly := lineH + 8*k + slide
		drawTextA(gr, g, label, g.fSmall, cx-lw/2, ly, colLabel, e)
		val := it.value
		if it.asleep {
			val = "asleep"
		}
		vw, _ := g.measure(val, g.fMain)
		drawTextA(gr, g, val, g.fMain, cx-vw/2, ly+g.fSmall.line+2*k, it.color, e)
	}
	return W, H
}

func firstPart(s string) string {
	for i, r := range s {
		if r == ' ' {
			return s[:i]
		}
	}
	return s
}

// ---------- D: Side tab (docked to the left or right screen edge, draggable) ----------

func (a *App) paintSideTab(gr uintptr) (float32, float32) {
	g, k := &a.gfx, a.k()
	gs := a.gauges()
	e := a.ease()
	left := a.cfg.SideLeft
	padY, rowH := 9*k, g.fMid.line+4*k
	labelW := float32(0)
	names := make([]string, len(gs))
	for i, it := range gs {
		names[i] = it.label
		if it.gpu {
			names[i] = gpuName(a.gpuView()[i-1])
		}
		lw, _ := g.measure(names[i], g.fSmall)
		labelW = max(labelW, lw)
	}
	labelW += 14 * k
	numW := 34*k + 10*k*e
	W := numW + labelW*e
	H := 2*padY + rowH*float32(len(gs))
	if gr == 0 {
		return W, H
	}
	r := 10 * k
	if left {
		fillPath(gr, roundRectPath(-r, 0, W+r, H, r), argb(244, colBg)) // left corners off-screen
	} else {
		fillPath(gr, roundRectPath(0, 0, W+r, H, r), argb(244, colBg)) // right corners off-screen
	}
	// Grip dots on the outer side hint that the tab can be dragged.
	gx := W - 4*k
	if !left {
		gx = 3 * k
	}
	for i := 0; i < 3; i++ {
		fillEllipse(gr, gx-1*k, H/2-5*k+float32(i)*4*k, 2*k, 2*k, argb(byte(70+110*e), colLabel))
	}

	// Right dock: labels left of the numbers, sliding in from the outer edge.
	numX, labX := W-numW, W-numW-labelW+10*k
	if left {
		numX, labX = 0, numW+2*k
	}
	y := padY
	for i, it := range gs {
		cy := y + rowH/2
		drawTextA(gr, g, names[i], g.fSmall, labX, g.fSmall.midY(cy), colLabel, e)
		cx := numX + numW/2
		if it.asleep {
			iconMoon(gr, cx-6*k, cy-6*k, 12*k, colLabel)
		} else {
			v := it.value
			if e < 0.5 {
				v = v[:len(v)-1] // numbers only while collapsed
			}
			vw, _ := g.measure(v, g.fMid)
			drawText(gr, g, v, g.fMid, cx-vw/2, g.fMid.midY(cy), it.color, false)
		}
		y += rowH
	}
	return W, H
}
