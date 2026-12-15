//go:build windows

package main

import (
	"unsafe"
)

// Capsule bar (redesign concept A): one icon-led pill with a CPU sparkline,
// iGPU / dGPU chips (moon = dGPU asleep), a RAM mini bar and a battery glyph.

var (
	gpDrawLine          = modGdiplus.NewProc("GdipDrawLine")
	gpDrawLines         = modGdiplus.NewProc("GdipDrawLines")
	gpDrawPath          = modGdiplus.NewProc("GdipDrawPath")
	gpAddPathEllipse    = modGdiplus.NewProc("GdipAddPathEllipse")
	gpAddPathPolygon    = modGdiplus.NewProc("GdipAddPathPolygon")
	gpCreateRegionPath  = modGdiplus.NewProc("GdipCreateRegionPath")
	gpCombineRegionPath = modGdiplus.NewProc("GdipCombineRegionPath")
	gpFillRegion        = modGdiplus.NewProc("GdipFillRegion")
	gpDeleteRegion      = modGdiplus.NewProc("GdipDeleteRegion")
	gpSetPenLineJoin    = modGdiplus.NewProc("GdipSetPenLineJoin")
)

type pointF struct{ X, Y float32 }

func roundRectPath(x, y, w, h, r float32) uintptr {
	r = min(r, h/2, w/2)
	var path uintptr
	call(gpCreatePath, 0, uintptr(unsafe.Pointer(&path)))
	d := r * 2
	call(gpAddPathArc, path, f32(x), f32(y), f32(d), f32(d), f32(180), f32(90))
	call(gpAddPathArc, path, f32(x+w-d), f32(y), f32(d), f32(d), f32(270), f32(90))
	call(gpAddPathArc, path, f32(x+w-d), f32(y+h-d), f32(d), f32(d), f32(0), f32(90))
	call(gpAddPathArc, path, f32(x), f32(y+h-d), f32(d), f32(d), f32(90), f32(90))
	call(gpClosePathFigure, path)
	return path
}

func strokeRoundRect(gr uintptr, x, y, w, h, r, width float32, color uint32) {
	path := roundRectPath(x, y, w, h, r)
	pen := newPen(color, width)
	call(gpDrawPath, gr, pen, path)
	call(gpDeletePen, pen)
	call(gpDeletePath, path)
}

func line(gr uintptr, x1, y1, x2, y2, width float32, color uint32) {
	pen := newPen(color, width)
	call(gpDrawLine, gr, pen, f32(x1), f32(y1), f32(x2), f32(y2))
	call(gpDeletePen, pen)
}

// iconCPU: a chip with pins, s = box size.
func iconCPU(gr uintptr, x, y, s float32, color uint32) {
	u := s / 24
	strokeRoundRect(gr, x+6*u, y+6*u, 12*u, 12*u, 2*u, 2*u, color)
	for _, p := range []float32{9, 15} {
		line(gr, x+p*u, y+2*u, x+p*u, y+4.5*u, 2*u, color)
		line(gr, x+p*u, y+19.5*u, x+p*u, y+22*u, 2*u, color)
		line(gr, x+2*u, y+p*u, x+4.5*u, y+p*u, 2*u, color)
		line(gr, x+19.5*u, y+p*u, x+22*u, y+p*u, 2*u, color)
	}
}

// iconRAM: a memory stick.
func iconRAM(gr uintptr, x, y, s float32, color uint32) {
	u := s / 24
	strokeRoundRect(gr, x+3*u, y+7*u, 18*u, 10*u, 2*u, 2*u, color)
	for _, p := range []float32{7, 11, 15} {
		line(gr, x+p*u, y+11*u, x+p*u, y+13*u, 2*u, color)
	}
	line(gr, x+7*u, y+17*u, x+7*u, y+20*u, 2*u, color)
	line(gr, x+17*u, y+17*u, x+17*u, y+20*u, 2*u, color)
}

// iconMoon: a crescent (circle minus an offset circle).
func iconMoon(gr uintptr, x, y, s float32, color uint32) {
	var p1, p2, region, b uintptr
	call(gpCreatePath, 0, uintptr(unsafe.Pointer(&p1)))
	call(gpAddPathEllipse, p1, f32(x+s*0.12), f32(y+s*0.12), f32(s*0.76), f32(s*0.76))
	call(gpCreatePath, 0, uintptr(unsafe.Pointer(&p2)))
	call(gpAddPathEllipse, p2, f32(x+s*0.38), f32(y-s*0.02), f32(s*0.62), f32(s*0.62))
	call(gpCreateRegionPath, p1, uintptr(unsafe.Pointer(&region)))
	call(gpCombineRegionPath, region, p2, 4) // CombineModeExclude
	call(gpCreateSolidFill, uintptr(argb(255, color)), uintptr(unsafe.Pointer(&b)))
	call(gpFillRegion, gr, b, region)
	call(gpDeleteBrush, b)
	call(gpDeleteRegion, region)
	call(gpDeletePath, p1)
	call(gpDeletePath, p2)
}

// iconBolt: a filled lightning bolt in an s x s box.
func iconBolt(gr uintptr, x, y, s float32, color uint32) {
	u := s / 24
	src := []pointF{{13, 2}, {4, 14}, {11, 14}, {10, 22}, {19, 10}, {12, 10}}
	pts := make([]pointF, len(src))
	for i, p := range src {
		pts[i] = pointF{x + p.X*u, y + p.Y*u}
	}
	var path, b uintptr
	call(gpCreatePath, 0, uintptr(unsafe.Pointer(&path)))
	call(gpAddPathPolygon, path, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	call(gpCreateSolidFill, uintptr(argb(255, color)), uintptr(unsafe.Pointer(&b)))
	call(gpFillPath, gr, b, path)
	call(gpDeleteBrush, b)
	call(gpDeletePath, path)
}

func sparkline(gr uintptr, x, y, w, h float32, vals []float64, color uint32) {
	if len(vals) < 2 {
		line(gr, x, y+h, x+w, y+h, 1.6, argb(90, color))
		return
	}
	top := 25.0 // auto-scale, but keep small wiggles from looking huge
	for _, v := range vals {
		top = max(top, v)
	}
	pts := make([]pointF, len(vals))
	for i, v := range vals {
		pts[i] = pointF{x + w*float32(i)/float32(histLen-1) + w*float32(histLen-len(vals))/float32(histLen-1),
			y + h - float32(v/top)*h}
	}
	pen := newPen(argb(220, color), 1.6)
	call(gpSetPenLineJoin, pen, 2) // round
	call(gpDrawLines, gr, pen, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	call(gpDeletePen, pen)
}

// tagChip draws a small rounded letter tag ("i" / "d"); outline-only when asleep.
func (a *App) tagChip(gr uintptr, x, y, s float32, letter string, color uint32, filled bool) {
	g, k := &a.gfx, a.k()
	if filled {
		fillRoundRect(gr, x, y, s, s, s/3, argb(255, color))
	} else {
		strokeRoundRect(gr, x+0.5*k, y+0.5*k, s-k, s-k, s/3, 1*k, argb(255, colLabel))
	}
	tc := rgb(14, 17, 22)
	if !filled {
		tc = colLabel
	}
	tw, _ := g.measure(letter, g.fTag)
	drawText(gr, g, letter, g.fTag, x+(s-tw)/2, g.fTag.midY(y+s/2), tc, false)
}

func (a *App) paintCapsule(gr uintptr) (float32, float32) {
	g, k := &a.gfx, a.k()
	s := a.snap
	draw := gr != 0
	shadow := !a.background()

	// Proportions follow mockup A 1:1 at Medium (36 px tall, 13 px text).
	f := g.fCap
	h := 36 * k
	padX := 16 * k
	gap := 14 * k
	icon := 15 * k
	cy := h / 2
	textY := f.midY(cy)
	valSlot := max(32*k, func() float32 { w, _ := g.measure("100%", f); return w }())

	x := padX
	sep := func() {
		x += gap
		if draw {
			line(gr, x, cy-8*k, x, cy+8*k, 1*k, argb(26, rgb(255, 255, 255)))
		}
		x += 1*k + gap
	}
	value := func(txt string, col uint32, rightAlign bool) {
		tw, _ := g.measure(txt, f)
		slot := tw
		if rightAlign {
			slot = max(tw, valSlot)
		}
		if draw {
			drawText(gr, g, txt, f, x+slot-tw, textY, col, shadow)
		}
		x += slot
	}

	if draw { // width is known from the measure pass (gr == 0) that ran first
		a.panelBg(gr, 0, 0, a.capW, h, h/2)
	}

	// CPU: icon, value, sparkline
	if draw {
		iconCPU(gr, x, cy-icon/2, icon, argb(255, colLabel))
	}
	x += icon + 7*k
	value(pct(s.CPU), loadColor(s.CPU), true)
	if !a.cfg.NoHistory {
		x += 7 * k
		if draw {
			sparkline(gr, x+1*k, cy-6*k, 32*k, 12*k, last(a.hist.cpu, histLen), loadColor(s.CPU))
		}
		x += 34 * k
	}

	// GPU chips: padding 3/8/3/4, 15 px tag, 5 px gap, radius 10.
	sep()
	tag := 15 * k
	chip := func(letter string, tagCol uint32, val string, valCol uint32, asleep bool) {
		vw := 13 * k
		if !asleep {
			vw, _ = g.measure(val, f)
		}
		cw := 4*k + tag + 5*k + vw + 8*k
		if draw {
			bg := argb(31, tagCol)
			if asleep {
				bg = argb(13, rgb(255, 255, 255))
			}
			fillRoundRect(gr, x, cy-10.5*k, cw, 21*k, 10*k, bg)
			a.tagChip(gr, x+4*k, cy-tag/2, tag, letter, tagCol, !asleep)
			vx := x + 4*k + tag + 5*k
			if asleep {
				iconMoon(gr, vx, cy-6.5*k, 13*k, colLabel)
			} else {
				drawText(gr, g, val, f, vx, textY, valCol, shadow)
			}
		}
		x += cw
	}
	for i, gi := range a.gpuView() {
		if i > 0 {
			x += 6 * k
		}
		letter, col := gpuTag(gi)
		chip(letter, col, pct(gi.Util), loadColor(gi.Util), !gi.Active)
	}

	// RAM: icon, value, 30x4 mini bar
	sep()
	if draw {
		iconRAM(gr, x, cy-icon/2, icon, argb(255, colLabel))
	}
	x += icon + 7*k
	value(pct(s.RAM), loadColor(s.RAM), true)
	x += 7 * k
	if draw {
		bw, bh := 30*k, 4*k
		fillRoundRect(gr, x, cy-bh/2, bw, bh, bh/2, argb(26, rgb(255, 255, 255)))
		if s.RAM > 0 {
			fillRoundRect(gr, x, cy-bh/2, max(bh, bw*float32(s.RAM/100)), bh, bh/2, argb(255, loadColor(s.RAM)))
		}
	}
	x += 30 * k

	// Battery: 24x13 glyph, %, bolt, rate, time (7 px gaps)
	if b := s.Bat; b.Present {
		sep()
		bw, bh := 24*k, 13*k
		if draw {
			by := cy - bh/2
			strokeRoundRect(gr, x+0.8*k, by+0.8*k, bw-1.6*k, bh-1.6*k, 3*k, 1.6*k, argb(255, colLabel))
			fillRoundRect(gr, x+bw+1*k, cy-2*k, 2*k, 4*k, 1*k, argb(255, colLabel))
			inner := (bw - 6.2*k) * float32(min(b.Percent, 100)/100)
			if inner > 0.5 {
				fillRoundRect(gr, x+3.1*k, by+3.1*k, inner, bh-6.2*k, 1*k, argb(255, batColor(b)))
			}
		}
		x += bw + 3*k + 7*k
		value(pct(b.Percent), colText, false)
		if b.Charging {
			x += 7 * k
			if draw {
				iconBolt(gr, x-1*k, cy-7*k, 14*k, colGood)
			}
			x += 11 * k
		}
		switch {
		case b.RateKnown && b.RateW != 0:
			x += 7 * k
			col := colText
			if b.RateW > 0 {
				col = colGood
			}
			value(rateStr(b.RateW), col, false)
		case b.OnAC:
			x += 7 * k
			value("AC", colLabel, false)
		}
		if b.Minutes >= 0 {
			x += 7 * k
			t := durStr(b.Minutes) + " left"
			if b.RateW > 0 {
				t = "full in " + durStr(b.Minutes)
			}
			tw, _ := g.measure(t, g.fSmallR13)
			if draw {
				drawText(gr, g, t, g.fSmallR13, x, g.fSmallR13.midY(cy), colLabel, shadow)
			}
			x += tw
		}
	}

	w := x + padX
	if !draw {
		a.capW = w
	}
	return w, h
}
