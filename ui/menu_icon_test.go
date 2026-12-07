package ui_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"

	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/ui"
)

func decodeMenuIconPNG(t *testing.T, ic *menu.MenuIcon) (*image.NRGBA, bool) {
	t.Helper()
	if ic == nil {
		t.Fatal("MenuIcon is nil")
	}
	snap := host.MenuSnapshot(menu.NewMenu([]*menu.MenuItem{{Label: "X", Icon: ic}}))
	if snap == nil || len(snap.Items) != 1 || snap.Items[0].Icon == nil {
		t.Fatalf("MenuSnapshot missing icon: %+v", snap)
	}
	drvIcon := snap.Items[0].Icon
	decoded, err := png.Decode(bytes.NewReader(drvIcon.PNG))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	nrgba, ok := decoded.(*image.NRGBA)
	if !ok {
		b := decoded.Bounds()
		nrgba = image.NewNRGBA(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				nrgba.Set(x, y, color.NRGBAModel.Convert(decoded.At(x, y)))
			}
		}
	}
	return nrgba, drvIcon.Template
}

func TestNewMenuIconSVG(t *testing.T) {
	t.Parallel()
	nilIc, err := ui.NewMenuIconSVG(nil, paint.Color{}, true)
	if err != nil || nilIc != nil {
		t.Fatalf("NewMenuIconSVG(nil) = (%v, %v), want (nil, nil)", nilIc, err)
	}

	leftBox := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="1" y="1" width="5" height="5" fill="currentColor"/></svg>`))
	rightBox := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="10" y="10" width="5" height="5" fill="currentColor"/></svg>`))

	ic1, err := ui.NewMenuIconSVG(leftBox, paint.Color{}, true)
	if err != nil {
		t.Fatalf("NewMenuIconSVG(leftBox): %v", err)
	}
	img1, tmpl1 := decodeMenuIconPNG(t, ic1)
	if !tmpl1 || img1.Bounds().Dx() != 32 || img1.Bounds().Dy() != 32 {
		t.Fatalf("img1 bounds=%v template=%v, want 32x32 template=true", img1.Bounds(), tmpl1)
	}
	if px := img1.NRGBAAt(7, 7); px.A < 240 || px.R != 0 || px.G != 0 || px.B != 0 {
		t.Fatalf("template icon pixel (7,7) = %+v, want opaque black", px)
	}
	if px := img1.NRGBAAt(25, 25); px.A != 0 {
		t.Fatalf("template icon corner pixel (25,25) = %+v, want transparent", px)
	}

	// Render a second distinct tinted icon back-to-back on the shared rasterizer and verify zero bleed.
	tint := paint.RGBA8(220, 60, 80, 255)
	ic2, err := ui.NewMenuIconSVG(rightBox, tint, false)
	if err != nil {
		t.Fatalf("NewMenuIconSVG(rightBox): %v", err)
	}
	img2, tmpl2 := decodeMenuIconPNG(t, ic2)
	if tmpl2 {
		t.Fatal("tinted icon should have Template=false")
	}
	if px := img2.NRGBAAt(25, 25); px.A < 240 || px.R < 200 || px.G > 80 || px.B > 100 {
		t.Fatalf("tinted icon pixel (25,25) = %+v, want red tint", px)
	}
	if px := img2.NRGBAAt(7, 7); px.A != 0 {
		t.Fatalf("previous icon bled into (7,7): %+v", px)
	}

	// Concurrent calls must be race-free.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			doc := leftBox
			if i%2 == 1 {
				doc = rightBox
			}
			if _, gerr := ui.NewMenuIconSVG(doc, tint, i%2 == 0); gerr != nil {
				t.Errorf("concurrent NewMenuIconSVG(%d): %v", i, gerr)
			}
		}(i)
	}
	wg.Wait()
}
