//go:build windows

package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"
	"unsafe"
)

// TestSample prints one real sample of every metric.
func TestSample(t *testing.T) {
	for _, a := range enumAdapters() {
		t.Logf("adapter luid=%#x name=%q integrated=%v", a.luid, a.name, a.integrated)
	}
	p := newPerf()
	time.Sleep(time.Second)
	cpu, cok, gpus, gok := p.collect()
	t.Logf("cpu=%.1f ok=%v gpuOK=%v gpus=%+v", cpu, cok, gok, gpus)
	if !cok {
		t.Error("CPU counter not readable")
	}
	r, u, tot := readRAM()
	t.Logf("ram=%.1f%% %.1f/%.1f GB", r, u, tot)
	var b Battery
	t.Logf("battery=%+v", b.read())
}

type frame struct {
	px   []uint32 // premultiplied BGRA
	w, h int
}

func grab(s *surface) frame {
	return frame{append([]uint32(nil), unsafe.Slice((*uint32)(s.bits), int(s.w*s.h))...), int(s.w), int(s.h)}
}

// sheet composites frames (each over a light and a dark backdrop) into a PNG.
func sheet(t *testing.T, path string, frames []frame) {
	W, H := 0, 0
	for _, f := range frames {
		W = max(W, f.w+20)
		H += f.h + 14
	}
	img := image.NewRGBA(image.Rect(0, 0, W*2, H))
	y := 0
	for _, f := range frames {
		for half, bg := range []uint8{0xF0, 0x26} {
			ox := half*W + 10
			for yy := y; yy < y+f.h+14; yy++ {
				for xx := half * W; xx < (half+1)*W; xx++ {
					img.Set(xx, yy, color.RGBA{bg, bg, bg, 0xFF})
				}
			}
			for py := 0; py < f.h; py++ {
				for px := 0; px < f.w; px++ {
					p := f.px[py*f.w+px]
					a := float64(p>>24) / 255
					c := func(v uint32) uint8 { return uint8(float64(v) + float64(bg)*(1-a)) }
					img.Set(ox+px, y+7+py, color.RGBA{c((p >> 16) & 0xFF), c((p >> 8) & 0xFF), c(p & 0xFF), 0xFF})
				}
			}
		}
		y += f.h + 14
	}
	fh, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	png.Encode(fh, img)
}

func demoApp() *App {
	a := &App{cfg: defaultConfig(), dpi: 96}
	a.cfg.SizePct = 125
	a.snap = Snapshot{CPU: 52, GPU: 10, RAM: 53, RAMUsed: 16.8, RAMTotal: 31.6,
		GPUs: []GPUInfo{{Name: "UHD", Util: 10, Integrated: true, Active: true}, {Name: "RTX 4070 Laptop", Active: false}},
		Bat: BatteryInfo{Present: true, Percent: 79, OnAC: true, Charging: true, RateKnown: true, RateW: 5.9, Minutes: 165,
			CapWh: 61.4, FullWh: 77.8, Voltage: 16.27}}
	for i := 0; i < 120; i++ {
		f := float64(i)
		a.hist.cpu = push(a.hist.cpu, 15+10*float64((i*7)%5)+30*float64(boolInt(i%37 > 30)))
		a.hist.ram = push(a.hist.ram, 52+f/120)
		a.hist.gpuMax = push(a.hist.gpuMax, 8+float64((i*3)%7))
	}
	a.hist.gpu = [][]float64{a.hist.gpuMax, nil}
	return a
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestStyles renders every widget style, the hover states, the tray hover
// cards and the Look window into PNG sheets for a visual check.
func TestStyles(t *testing.T) {
	dir := os.Getenv("WDGT_STYLE_OUT")
	if dir == "" {
		t.Skip("set WDGT_STYLE_OUT to a folder to write the sheets")
	}
	a := demoApp()
	draw := func() frame {
		if _, _, ok := a.drawFrame(); !ok {
			t.Fatalf("drawFrame failed for %s", a.cfg.Style)
		}
		return grab(&a.surf)
	}

	var widgets []frame
	for _, st := range styleNames {
		a.cfg.Style = st.id
		for _, hover := range []bool{false, true} {
			if hover && !a.docked() {
				continue
			}
			a.hover, a.anim = hover, 0
			if hover {
				a.anim = 0.5 // mid-animation, then fully open
				widgets = append(widgets, draw())
				a.anim = 1
			}
			widgets = append(widgets, draw())
		}
		a.hover, a.anim = false, 0
	}
	a.cfg.Style, a.cfg.SideLeft, a.anim = styleSideTab, true, 1
	widgets = append(widgets, draw())
	a.cfg.SideLeft, a.anim = false, 0
	a.cfg.Style, a.cfg.PanelClosed = stylePanel, true
	widgets = append(widgets, draw())
	a.cfg.PanelClosed = false
	a.cfg.Style, a.cfg.NoBackground = styleRings, true
	widgets = append(widgets, draw())
	a.cfg.Style, a.cfg.NoBackground, a.cfg.MergeGPU = styleCapsule, false, true
	widgets = append(widgets, draw())
	a.cfg.MergeGPU = false
	sheet(t, dir+`\widgets.png`, widgets)

	var popups []frame
	a.gfx.fonts(1)
	for _, which := range []int{trayCPU, trayGPU, trayRAM, trayBAT} {
		a.card.which = which
		a.card.surf.draw(func(gr uintptr) (float32, float32) { return a.paintCard(gr, 1) })
		popups = append(popups, grab(&a.card.surf))
	}
	a.cfg.Style = styleRings
	a.look.surf.draw(func(gr uintptr) (float32, float32) { return a.paintLook(gr, 1) })
	popups = append(popups, grab(&a.look.surf))
	sheet(t, dir+`\popups.png`, popups)
}

// TestIcons renders the tray icons (8x zoom) for a visual check.
func TestIcons(t *testing.T) {
	dir := os.Getenv("WDGT_STYLE_OUT")
	if dir == "" {
		t.Skip("set WDGT_STYLE_OUT to a folder to write icons.png")
	}
	var tr Tray
	s := iconSize()
	samples := []struct {
		text string
		col  uint32
		fill float64
		tag  uint32
	}{{"12", colOK, .12, 0}, {"10", colOK, .10, colOK}, {"–", colLabel, 0, colDGPU}, {"91", colBad, .91, colDGPU},
		{"63", colWarn, .63, 0}, {"79", colGood, .79, 0}, {"100", colBad, 1, 0}}
	const zoom = 8
	img := image.NewRGBA(image.Rect(0, 0, int(s)*zoom*len(samples)+len(samples)*8, int(s)*zoom))
	for i := range img.Pix {
		img.Pix[i] = 0x1C
		if i%4 == 3 {
			img.Pix[i] = 0xFF
		}
	}
	for n, smp := range samples {
		px := tr.renderIcon(s, smp.text, smp.col, smp.fill, smp.tag)
		for y := int32(0); y < s; y++ {
			for x := int32(0); x < s; x++ {
				p := px[y*s+x]
				a := float64(p>>24) / 255
				r, g, b := float64((p>>16)&0xFF), float64((p>>8)&0xFF), float64(p&0xFF)
				c := color.RGBA{uint8(0x1C*(1-a) + r*a), uint8(0x1C*(1-a) + g*a), uint8(0x1C*(1-a) + b*a), 0xFF}
				for zy := 0; zy < zoom; zy++ {
					for zx := 0; zx < zoom; zx++ {
						img.Set(n*(int(s)*zoom+8)+int(x)*zoom+zx, int(y)*zoom+zy, c)
					}
				}
			}
		}
	}
	f, err := os.Create(dir + `\icons.png`)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, img)
}

// savePNG writes frames side by side on a transparent background.
func savePNG(t *testing.T, path string, gap int, frames ...frame) {
	W, H := -gap, 0
	for _, f := range frames {
		W += f.w + gap
		H = max(H, f.h)
	}
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	ox := 0
	for _, f := range frames {
		for i, p := range f.px {
			img.SetRGBA(ox+i%f.w, i/f.w, color.RGBA{uint8(p >> 16), uint8(p >> 8), uint8(p), uint8(p >> 24)})
		}
		ox += f.w + gap
	}
	fh, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	if err := png.Encode(fh, img); err != nil {
		t.Fatal(err)
	}
}

// TestScreenshots renders the README images at 2x with demo data.
func TestScreenshots(t *testing.T) {
	dir := os.Getenv("WDGT_SHOTS_OUT")
	if dir == "" {
		t.Skip("set WDGT_SHOTS_OUT to a folder to write the README images")
	}
	a := demoApp()
	a.dpi, a.cfg.SizePct = 192, 100
	a.snap.GPUs[1].Util, a.snap.GPUs[1].Active = 64, true
	a.snap.GPU = 64
	var dgpu []float64
	for i := 0; i < 120; i++ {
		dgpu = push(dgpu, 50+float64((i*5)%9)+float64(i%40)/4)
	}
	a.hist.gpu[1], a.hist.gpuMax = dgpu, dgpu

	for _, st := range styleNames {
		a.cfg.Style = st.id
		a.hover, a.anim = a.docked(), 0
		if a.docked() {
			a.anim = 1
		}
		if _, _, ok := a.drawFrame(); !ok {
			t.Fatalf("drawFrame failed for %s", st.id)
		}
		savePNG(t, dir+`\style-`+st.id+`.png`, 0, grab(&a.surf))
	}

	a.cfg = defaultConfig()
	a.gfx.fonts(2)
	a.look.surf.draw(func(gr uintptr) (float32, float32) { return a.paintLook(gr, 2) })
	savePNG(t, dir+`\settings.png`, 0, grab(&a.look.surf))

	var cards []frame
	for _, which := range []int{trayCPU, trayGPU, trayRAM, trayBAT} {
		a.card.which = which
		a.card.surf.draw(func(gr uintptr) (float32, float32) { return a.paintCard(gr, 2) })
		cards = append(cards, grab(&a.card.surf))
	}
	savePNG(t, dir+`\tray-cards.png`, 24, cards...)
}
