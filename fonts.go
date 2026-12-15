//go:build windows

package main

import (
	_ "embed"
	"unsafe"
)

// The mockup typefaces, embedded so the exe stays a single file and nothing
// is installed system-wide. Both are SIL Open Font License (see fonts/).
//
//   - Inter (Regular / SemiBold / Bold): all widget text, drawn with GDI+.
//   - Barlow Semi Condensed Bold: tray icon digits, drawn with GDI.

var (
	//go:embed fonts/Inter-Regular.ttf
	interRegular []byte
	//go:embed fonts/Inter-SemiBold.ttf
	interSemiBold []byte
	//go:embed fonts/Inter-Bold.ttf
	interBold []byte
	//go:embed fonts/BarlowSemiCondensed-Bold.ttf
	barlowBold []byte

	gpNewPrivateFontCollection = modGdiplus.NewProc("GdipNewPrivateFontCollection")
	gpPrivateAddMemoryFont     = modGdiplus.NewProc("GdipPrivateAddMemoryFont")
	gpGetCellAscent            = modGdiplus.NewProc("GdipGetCellAscent")
	gpGetEmHeight              = modGdiplus.NewProc("GdipGetEmHeight")
	pAddFontMemResourceEx      = modGdi32.NewProc("AddFontMemResourceEx")
)

const trayFontFace = "Barlow Semi Condensed"

// loadFonts registers the embedded fonts: a GDI+ private collection for the
// widget and process-private GDI fonts for the tray icons.
func (g *Gfx) loadFonts() {
	call(gpNewPrivateFontCollection, uintptr(unsafe.Pointer(&g.coll)))
	for _, f := range [][]byte{interRegular, interSemiBold, interBold} {
		call(gpPrivateAddMemoryFont, g.coll, uintptr(unsafe.Pointer(&f[0])), uintptr(len(f)))
	}
	loadTrayFont()
}

var trayFontLoaded bool

func loadTrayFont() {
	if trayFontLoaded {
		return
	}
	var n uint32
	call(pAddFontMemResourceEx, uintptr(unsafe.Pointer(&barlowBold[0])), uintptr(len(barlowBold)), 0, uintptr(unsafe.Pointer(&n)))
	trayFontLoaded = true
}

// family finds an embedded family by name, falling back to Segoe UI.
func (g *Gfx) family(names ...string) uintptr {
	for _, n := range names {
		var fam uintptr
		if g.coll != 0 && call(gpCreateFontFamily, uintptr(unsafe.Pointer(u16(n))), g.coll, uintptr(unsafe.Pointer(&fam))) == 0 {
			return fam
		}
	}
	var fam uintptr
	call(gpCreateFontFamily, uintptr(unsafe.Pointer(u16("Segoe UI"))), 0, uintptr(unsafe.Pointer(&fam)))
	return fam
}
