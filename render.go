//go:build windows

package main

import (
	"math"
	"syscall"
	"unsafe"
)

// Every visible surface (the widget, the tray hover card, the Look window)
// is a per-pixel-alpha layered window drawn with GDI+ (antialiased shapes,
// true transparency). GDI+ ships with Windows: still no dependencies.

var (
	modGdiplus = syscall.NewLazyDLL("gdiplus.dll")

	gpStartup                 = modGdiplus.NewProc("GdiplusStartup")
	gpCreateBitmapFromScan0   = modGdiplus.NewProc("GdipCreateBitmapFromScan0")
	gpGetImageGraphicsContext = modGdiplus.NewProc("GdipGetImageGraphicsContext")
	gpDeleteGraphics          = modGdiplus.NewProc("GdipDeleteGraphics")
	gpDisposeImage            = modGdiplus.NewProc("GdipDisposeImage")
	gpSetSmoothingMode        = modGdiplus.NewProc("GdipSetSmoothingMode")
	gpSetTextRenderingHint    = modGdiplus.NewProc("GdipSetTextRenderingHint")
	gpGraphicsClear           = modGdiplus.NewProc("GdipGraphicsClear")
	gpCreateSolidFill         = modGdiplus.NewProc("GdipCreateSolidFill")
	gpDeleteBrush             = modGdiplus.NewProc("GdipDeleteBrush")
	gpCreatePen1              = modGdiplus.NewProc("GdipCreatePen1")
	gpDeletePen               = modGdiplus.NewProc("GdipDeletePen")
	gpSetPenStartCap          = modGdiplus.NewProc("GdipSetPenStartCap")
	gpSetPenEndCap            = modGdiplus.NewProc("GdipSetPenEndCap")
	gpDrawArc                 = modGdiplus.NewProc("GdipDrawArc")
	gpDrawEllipse             = modGdiplus.NewProc("GdipDrawEllipse")
	gpFillEllipse             = modGdiplus.NewProc("GdipFillEllipse")
	gpFillPolygon             = modGdiplus.NewProc("GdipFillPolygon")
	gpCreatePath              = modGdiplus.NewProc("GdipCreatePath")
	gpDeletePath              = modGdiplus.NewProc("GdipDeletePath")
	gpAddPathArc              = modGdiplus.NewProc("GdipAddPathArc")
	gpClosePathFigure         = modGdiplus.NewProc("GdipClosePathFigure")
	gpFillPath                = modGdiplus.NewProc("GdipFillPath")
	gpCreateFontFamily        = modGdiplus.NewProc("GdipCreateFontFamilyFromName")
	gpCreateFont              = modGdiplus.NewProc("GdipCreateFont")
	gpDrawString              = modGdiplus.NewProc("GdipDrawString")
	gpMeasureString           = modGdiplus.NewProc("GdipMeasureString")
	gpGenericTypographic      = modGdiplus.NewProc("GdipStringFormatGetGenericTypographic")
	gpCloneStringFormat       = modGdiplus.NewProc("GdipCloneStringFormat")
	gpSetStringFormatFlags    = modGdiplus.NewProc("GdipSetStringFormatFlags")

	pUpdateLayeredWindow = modUser32.NewProc("UpdateLayeredWindow")
	pMonitorFromWindow   = modUser32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW     = modUser32.NewProc("GetMonitorInfoW")
)

const (
	pixelFormat32bppPARGB = 0xE200B
	unitPixel             = 2
	smoothingAntiAlias    = 4
	textAntiAliasGridFit  = 3
	lineCapRound          = 2
	fontStyleRegular      = 0
	fontStyleBold         = 1
	ulwAlpha              = 2
	acSrcAlpha            = 1
)

// f32 passes a float32 to a Win32 call. Go's Windows trampoline mirrors the
// first four integer registers into XMM0-3, so float args work in any slot.
func f32(v float32) uintptr { return uintptr(math.Float32bits(v)) }

type rectF struct{ X, Y, W, H float32 }

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

// argb converts a COLORREF (0x00BBGGRR) plus alpha into GDI+ ARGB.
func argb(a byte, c uint32) uint32 {
	return uint32(a)<<24 | (c&0xFF)<<16 | ((c>>8)&0xFF)<<8 | (c>>16)&0xFF
}

type gfont struct {
	h    uintptr
	line float32 // line height in px
	px   float32 // em size in px
	asc  float32 // cell ascent as a fraction of the em
}

// midY returns the y to draw text at so its digits/capitals are visually
// centered on cy (line boxes include ascent/descent padding, ink does not).
func (f gfont) midY(cy float32) float32 { return cy - (f.asc-0.36)*f.px }

// fontSet is every font at one scale factor; sets are cached per scale.
// Sizes follow the mockups (Inter, px at 100%).
type fontSet struct {
	fMain, fMid, fSmall, fTag, fSmallR gfont
	fVal, fBig, fTitle, fRing, fCap    gfont
	fLabel, fSmallR13                  gfont
}

type Gfx struct {
	ok       bool
	format   uintptr
	measureG uintptr
	measureB uintptr
	sets     map[float32]*fontSet
	coll     uintptr // private collection holding the embedded Inter
	fontSet          // the current set (selected by fonts(k))
}

func (g *Gfx) init() bool {
	if g.ok {
		return true
	}
	input := struct {
		Version        uint32
		Callback       uintptr
		SuppressBg     int32
		SuppressCodecs int32
	}{Version: 1}
	var token uintptr
	if modGdiplus.Load() != nil || call(gpStartup, uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&input)), 0) != 0 {
		return false
	}
	var generic uintptr
	call(gpGenericTypographic, uintptr(unsafe.Pointer(&generic)))
	call(gpCloneStringFormat, generic, 0, uintptr(unsafe.Pointer(&g.format)))
	call(gpSetStringFormatFlags, g.format, 0x0800|0x1000) // MeasureTrailingSpaces | NoWrap

	// 1x1 surface used only for text measurement.
	call(gpCreateBitmapFromScan0, 1, 1, 0, pixelFormat32bppPARGB, 0, uintptr(unsafe.Pointer(&g.measureB)))
	call(gpGetImageGraphicsContext, g.measureB, uintptr(unsafe.Pointer(&g.measureG)))
	call(gpSetTextRenderingHint, g.measureG, textAntiAliasGridFit)
	g.sets = map[float32]*fontSet{}
	g.loadFonts()
	g.ok = true
	return true
}

const (
	wRegular = iota
	wSemiBold
	wBold
)

func (g *Gfx) tryFamily(name string) (uintptr, bool) {
	var fam uintptr
	if g.coll == 0 || call(gpCreateFontFamily, uintptr(unsafe.Pointer(u16(name))), g.coll, uintptr(unsafe.Pointer(&fam))) != 0 {
		return 0, false
	}
	return fam, true
}

func (g *Gfx) newFont(weight int, px float32) gfont {
	fam, style, ok := uintptr(0), fontStyleRegular, false
	switch weight {
	case wSemiBold:
		fam, ok = g.tryFamily("Inter SemiBold")
		if !ok {
			fam, ok = g.tryFamily("Inter")
			style = fontStyleBold
		}
	case wBold:
		fam, ok = g.tryFamily("Inter")
		style = fontStyleBold
	default:
		fam, ok = g.tryFamily("Inter")
	}
	if !ok {
		fam = g.family("Segoe UI")
		if weight != wRegular {
			style = fontStyleBold
		}
	}
	var f uintptr
	call(gpCreateFont, fam, f32(px), uintptr(style), unitPixel, uintptr(unsafe.Pointer(&f)))
	var ascent, em uint16
	call(gpGetCellAscent, fam, uintptr(style), uintptr(unsafe.Pointer(&ascent)))
	call(gpGetEmHeight, fam, uintptr(style), uintptr(unsafe.Pointer(&em)))
	gf := gfont{h: f, px: px, asc: 0.97}
	if em > 0 {
		gf.asc = float32(ascent) / float32(em)
	}
	_, gf.line = g.measure("Ag", gf)
	return gf
}

// fonts selects (creating once) the font set for scale factor k.
func (g *Gfx) fonts(k float32) {
	k = float32(math.Round(float64(k)*100) / 100)
	if s, ok := g.sets[k]; ok {
		g.fontSet = *s
		return
	}
	s := &fontSet{
		fMain:     g.newFont(wSemiBold, 12*k),
		fCap:      g.newFont(wSemiBold, 13*k),
		fMid:      g.newFont(wSemiBold, 11*k),
		fLabel:    g.newFont(wSemiBold, 11*k),
		fSmall:    g.newFont(wSemiBold, 10.5*k),
		fTag:      g.newFont(wBold, 10*k),
		fSmallR:   g.newFont(wRegular, 11*k),
		fSmallR13: g.newFont(wRegular, 13*k),
		fVal:      g.newFont(wBold, 15*k),
		fBig:      g.newFont(wBold, 26*k),
		fTitle:    g.newFont(wBold, 15*k),
		fRing:     g.newFont(wBold, 14*k),
	}
	g.sets[k] = s
	g.fontSet = *s
}

func (g *Gfx) measure(s string, f gfont) (w, h float32) {
	u := utf16NoNul(s)
	if len(u) == 0 {
		return 0, f.line
	}
	var box rectF
	layout := rectF{}
	call(gpMeasureString, g.measureG, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), f.h,
		uintptr(unsafe.Pointer(&layout)), g.format, uintptr(unsafe.Pointer(&box)), 0, 0)
	return box.W, box.H
}

func utf16NoNul(s string) []uint16 {
	u, _ := syscall.UTF16FromString(s)
	return u[:len(u)-1]
}

// ---------- surfaces ----------

// surface is one window's premultiplied-ARGB backbuffer.
type surface struct {
	memDC  uintptr
	oldBmp uintptr
	hbm    uintptr
	bits   unsafe.Pointer
	w, h   int32
}

func (s *surface) ensure(w, h int32) bool {
	if s.memDC == 0 {
		screen := call(pGetDC, 0)
		s.memDC = call(pCreateCompatibleDC, screen)
		call(pReleaseDC, 0, screen)
	}
	if w == s.w && h == s.h && s.hbm != 0 {
		return true
	}
	if s.hbm != 0 {
		call(pSelectObject, s.memDC, s.oldBmp)
		call(pDeleteObject, s.hbm)
		s.hbm = 0
	}
	bi := bitmapInfo{Size: 40, Width: w, Height: -h, Planes: 1, BitCount: 32}
	s.hbm = call(pCreateDIBSection, s.memDC, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&s.bits)), 0, 0)
	if s.hbm == 0 {
		return false
	}
	s.oldBmp = call(pSelectObject, s.memDC, s.hbm)
	s.w, s.h = w, h
	return true
}

// draw measures with fn(0) and paints with fn(graphics). fn returns the size.
func (s *surface) draw(fn func(gr uintptr) (float32, float32)) bool {
	fw, fh := fn(0)
	w, h := int32(math.Ceil(float64(fw))), int32(math.Ceil(float64(fh)))
	if w < 1 || h < 1 || !s.ensure(w, h) {
		return false
	}
	var bmp, gr uintptr
	call(gpCreateBitmapFromScan0, uintptr(w), uintptr(h), uintptr(w*4), pixelFormat32bppPARGB, uintptr(s.bits), uintptr(unsafe.Pointer(&bmp)))
	call(gpGetImageGraphicsContext, bmp, uintptr(unsafe.Pointer(&gr)))
	call(gpSetSmoothingMode, gr, smoothingAntiAlias)
	call(gpSetTextRenderingHint, gr, textAntiAliasGridFit)
	call(gpGraphicsClear, gr, 0)
	fn(gr)
	call(gpDeleteGraphics, gr)
	call(gpDisposeImage, bmp)
	call(pGdiFlush)
	return true
}

// present pushes the surface to a layered window; pos nil keeps its position.
func (s *surface) present(hwnd uintptr, alpha byte, pos *point) {
	screen := call(pGetDC, 0)
	sz := size{s.w, s.h}
	src := point{}
	blend := [4]byte{0, 0, alpha, acSrcAlpha}
	call(pUpdateLayeredWindow, hwnd, screen, uintptr(unsafe.Pointer(pos)), uintptr(unsafe.Pointer(&sz)), s.memDC,
		uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
	call(pReleaseDC, 0, screen)
}

// ---------- drawing helpers (gr = GDI+ Graphics) ----------

func drawText(gr uintptr, g *Gfx, s string, f gfont, x, y float32, color uint32, shadow bool) {
	u := utf16NoNul(s)
	if len(u) == 0 || gr == 0 {
		return
	}
	if shadow { // keeps text readable without a background panel
		var sb uintptr
		call(gpCreateSolidFill, uintptr(argb(170, 0)), uintptr(unsafe.Pointer(&sb)))
		r := rectF{X: x + 1, Y: y + 1}
		call(gpDrawString, gr, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), f.h, uintptr(unsafe.Pointer(&r)), g.format, sb)
		call(gpDeleteBrush, sb)
	}
	var b uintptr
	call(gpCreateSolidFill, uintptr(argb(255, color)), uintptr(unsafe.Pointer(&b)))
	r := rectF{X: x, Y: y}
	call(gpDrawString, gr, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), f.h, uintptr(unsafe.Pointer(&r)), g.format, b)
	call(gpDeleteBrush, b)
}

// fillRoundRect fills with an ARGB color.
func fillRoundRect(gr uintptr, x, y, w, h, r float32, color uint32) {
	if gr == 0 || w <= 0 || h <= 0 {
		return
	}
	path := roundRectPath(x, y, w, h, r)
	var b uintptr
	call(gpCreateSolidFill, uintptr(color), uintptr(unsafe.Pointer(&b)))
	call(gpFillPath, gr, b, path)
	call(gpDeleteBrush, b)
	call(gpDeletePath, path)
}

func fillEllipse(gr uintptr, x, y, w, h float32, color uint32) {
	var b uintptr
	call(gpCreateSolidFill, uintptr(color), uintptr(unsafe.Pointer(&b)))
	call(gpFillEllipse, gr, b, f32(x), f32(y), f32(w), f32(h))
	call(gpDeleteBrush, b)
}

func newPen(color uint32, width float32) uintptr {
	var p uintptr
	call(gpCreatePen1, uintptr(color), f32(width), unitPixel, uintptr(unsafe.Pointer(&p)))
	call(gpSetPenStartCap, p, lineCapRound)
	call(gpSetPenEndCap, p, lineCapRound)
	return p
}

// ---------- widget model ----------

// gpuView is the GPU list the widget shows: separate, or merged into one.
func (a *App) gpuView() []GPUInfo {
	s := a.snap
	if len(s.GPUs) == 0 {
		return []GPUInfo{{Name: "GPU", Util: s.GPU, Active: true, Merged: true}}
	}
	if !a.cfg.MergeGPU || len(s.GPUs) == 1 {
		return s.GPUs
	}
	return []GPUInfo{{Name: "GPU", Util: s.GPU, Active: true, Merged: true}}
}

// gpuHist returns the history matching gpuView()[i].
func (a *App) gpuHist(i int) []float64 {
	if v := a.gpuView(); i < len(v) && v[i].Merged {
		return a.hist.gpuMax
	}
	if i < len(a.hist.gpu) {
		return a.hist.gpu[i]
	}
	return nil
}

// gpuTag is the chip letter and color for a GPU.
func gpuTag(g GPUInfo) (string, uint32) {
	switch {
	case g.Merged:
		return "G", colOK
	case g.Integrated:
		return "i", colOK
	}
	return "d", colDGPU
}

type gauge struct {
	label    string
	value    string
	frac     float64
	color    uint32
	gpu      bool
	tag      string
	tagCol   uint32
	asleep   bool
	charging bool
	sub      string
	subCol   uint32
	ident    uint32 // fixed identity color (orbit / edge legend)
}

func (a *App) gauges() []gauge {
	s := a.snap
	gs := []gauge{{label: "CPU", value: pct(s.CPU), frac: s.CPU / 100, color: loadColor(s.CPU), ident: colOK}}
	for _, g := range a.gpuView() {
		tag, tc := gpuTag(g)
		it := gauge{label: "GPU", value: pct(g.Util), frac: g.Util / 100, color: loadColor(g.Util), gpu: true, tag: tag, tagCol: tc, ident: rgb(167, 139, 250)}
		if !g.Active {
			it.value, it.frac, it.color, it.asleep, it.sub, it.subCol = "off", 0, colLabel, true, "asleep", colLabel
		}
		gs = append(gs, it)
	}
	gs = append(gs, gauge{label: "RAM", value: pct(s.RAM), frac: s.RAM / 100, color: loadColor(s.RAM), ident: rgb(94, 234, 212)})
	if b := s.Bat; b.Present {
		ex, ec := a.batExtra()
		gs = append(gs, gauge{label: "BAT", value: pct(b.Percent), frac: b.Percent / 100, color: batColor(b), charging: b.Charging, sub: ex, subCol: ec, ident: colGood})
	}
	return gs
}

// batExtra is the charge/discharge line, e.g. "+5.9W · 2h45m".
func (a *App) batExtra() (string, uint32) {
	b := a.snap.Bat
	if !b.Present {
		return "", 0
	}
	var parts []string
	col := colText
	switch {
	case b.RateKnown && b.RateW != 0:
		parts = append(parts, rateStr(b.RateW))
		if b.RateW > 0 {
			col = colGood
		}
	case b.OnAC:
		parts, col = append(parts, "AC"), colLabel
	}
	if b.Minutes >= 0 {
		parts = append(parts, durStr(b.Minutes))
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " · "
		}
		out += p
	}
	return out, col
}

// ---------- styles ----------

const (
	styleCapsule = "capsule"
	styleBar     = "bar"
	styleRings   = "rings"
	styleOrbit   = "orbit"
	stylePanel   = "panel"
	styleEdge    = "edge"
	styleSideTab = "sidetab"
)

var (
	styleNames = []struct{ id, label string }{
		{styleCapsule, "Capsule"}, {styleBar, "Classic"}, {styleRings, "Rings"}, {styleOrbit, "Orbit"},
		{stylePanel, "Panel"}, {styleEdge, "Edge strip"}, {styleSideTab, "Side tab"},
	}
	sizeSteps = []struct {
		pct   int
		label string
	}{{85, "S"}, {100, "M"}, {125, "L"}, {150, "XL"}}
)

func validStyle(s string) bool {
	for _, st := range styleNames {
		if st.id == s {
			return true
		}
	}
	return false
}

// docked styles sit on a screen edge and expand on hover (Side tab can be dragged along/between edges).
func (a *App) docked() bool { return a.cfg.Style == styleEdge || a.cfg.Style == styleSideTab }

// k is the pixel scale: DPI x chosen size.
func (a *App) k() float32 {
	sz := a.cfg.SizePct
	if sz == 0 {
		sz = 100
	}
	return float32(a.dpi) / 96 * float32(sz) / 100
}

func (a *App) background() bool { return !a.cfg.NoBackground }

func (a *App) bgColor() uint32 { return argb(255, colBg) }

// panelBg fills the widget background (or an almost invisible one that
// keeps it draggable when the background panel is off).
func (a *App) panelBg(gr uintptr, x, y, w, h, r float32) {
	if a.background() {
		fillRoundRect(gr, x, y, w, h, r, argb(244, colBg))
		strokeRoundRect(gr, x+0.5, y+0.5, w-1, h-1, r, 1, argb(20, rgb(255, 255, 255)))
	} else {
		fillRoundRect(gr, x, y, w, h, r, argb(3, 0))
	}
}

func (a *App) paintStyle(gr uintptr) (w, h float32) {
	switch a.cfg.Style {
	case styleRings:
		return a.paintRings(gr)
	case styleOrbit:
		return a.paintOrbit(gr)
	case stylePanel:
		return a.paintPanel(gr)
	case styleEdge:
		return a.paintEdge(gr)
	case styleSideTab:
		return a.paintSideTab(gr)
	case styleBar:
		return a.paintBar(gr)
	}
	return a.paintCapsule(gr)
}

// paintBar is the classic one-line text bar.
func (a *App) paintBar(gr uintptr) (float32, float32) {
	g, k := &a.gfx, a.k()
	padX, padY := 10*k, 3*k
	x := float32(0)
	type placed struct {
		s seg
		x float32
	}
	var items []placed
	for _, s := range a.segments() {
		x += float32(s.gap) * k
		tw, _ := g.measure(s.text, g.fMain)
		slot := tw
		if s.minW != "" {
			if mw, _ := g.measure(s.minW, g.fMain); mw > slot {
				slot = mw
			}
		}
		items = append(items, placed{s, x + slot - tw})
		x += slot
	}
	w, h := x+2*padX, g.fMain.line+2*padY
	if gr == 0 {
		return w, h
	}
	a.panelBg(gr, 0, 0, w, h, h/2)
	for _, it := range items {
		drawText(gr, g, it.s.text, g.fMain, padX+it.x, padY, it.s.color, !a.background())
	}
	return w, h
}

// ---------- frame ----------

// render draws the current style and pushes it to the widget window.
func (a *App) render() {
	if a.hwnd == 0 {
		return
	}
	w, h, ok := a.drawFrame()
	if !ok {
		return
	}
	sizeChanged := w != a.w || h != a.h
	a.w, a.h = w, h
	var pos *point
	alpha := float32(a.cfg.Opacity) / 100
	if a.docked() {
		p := a.dockPos(w, h)
		pos = &p
		alpha += (1 - alpha) * a.ease() // hovered docked styles ignore opacity
	}
	a.surf.present(a.hwnd, byte(alpha*255+0.5), pos)
	if sizeChanged && !a.docked() {
		a.keepOnScreen()
	}
}

// drawFrame paints the current style into the widget surface.
func (a *App) drawFrame() (w, h int32, ok bool) {
	if !a.gfx.init() {
		return 0, 0, false
	}
	a.gfx.fonts(a.k())
	if !a.surf.draw(a.paintStyle) {
		return 0, 0, false
	}
	return a.surf.w, a.surf.h, true
}

func (a *App) monitor() monitorInfo {
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	mon := call(pMonitorFromWindow, a.hwnd, 2) // MONITOR_DEFAULTTONEAREST
	call(pGetMonitorInfoW, mon, uintptr(unsafe.Pointer(&mi)))
	return mi
}

// dockPos: Edge strip = top-center of the screen; Side tab = right edge.
func (a *App) dockPos(w, h int32) point {
	mi := a.monitor()
	m, wk := mi.RcMonitor, mi.RcWork
	if a.cfg.Style == styleEdge {
		return point{m.Left + (m.Right-m.Left-w)/2, m.Top}
	}
	if a.sideDrag {
		return a.dragPos
	}
	y := wk.Top + int32(float64(wk.Bottom-wk.Top-h)*a.cfg.SideY)
	if a.cfg.SideLeft {
		return point{wk.Left, y}
	}
	return point{wk.Right - w, y}
}

// keepOnScreen nudges the widget back inside its monitor's work area
// (e.g. after switching to a taller style near the taskbar).
func (a *App) keepOnScreen() {
	var r rect
	if call(pGetWindowRect, a.hwnd, uintptr(unsafe.Pointer(&r))) == 0 {
		return
	}
	wk := a.monitor().RcWork
	x, y := r.Left, r.Top
	x = min(x, wk.Right-(r.Right-r.Left))
	y = min(y, wk.Bottom-(r.Bottom-r.Top))
	x, y = max(x, wk.Left), max(y, wk.Top)
	if x != r.Left || y != r.Top {
		call(pSetWindowPos, a.hwnd, 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
		a.savePos()
	}
}
