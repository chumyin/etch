package ui_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"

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
	nilIc, err := ui.NewMenuIconSVG(nil, ui.Color{}, true)
	if err != nil || nilIc != nil {
		t.Fatalf("NewMenuIconSVG(nil) = (%v, %v), want (nil, nil)", nilIc, err)
	}

	leftBox := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="1" y="1" width="5" height="5" fill="currentColor"/></svg>`))
	rightBox := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="10" y="10" width="5" height="5" fill="currentColor"/></svg>`))
	lucideStroke := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4h16v16H4z"/></svg>`))

	ic1, err := ui.NewMenuIconSVG(leftBox, ui.Color{}, true)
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
	tint := ui.RGBA(220.0/255.0, 60.0/255.0, 80.0/255.0, 1)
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

	// Stroke-only Lucide-style icon: verify opaque stroke pixels AND transparent interior & exterior!
	ic3, err := ui.NewMenuIconSVG(lucideStroke, ui.Color{}, true)
	if err != nil {
		t.Fatalf("NewMenuIconSVG(lucideStroke): %v", err)
	}
	img3, tmpl3 := decodeMenuIconPNG(t, ic3)
	if !tmpl3 {
		t.Fatal("lucideStroke template icon should have Template=true")
	}
	// Stroke lies at 4/24*32 ≈ 5.33 and 20/24*32 ≈ 26.67; center (16,16) and outer corner (1,1) must be transparent.
	if px := img3.NRGBAAt(16, 16); px.A != 0 {
		t.Fatalf("stroke-only icon interior (16,16) = %+v, want transparent (not solid square)", px)
	}
	if px := img3.NRGBAAt(1, 1); px.A != 0 {
		t.Fatalf("stroke-only icon exterior (1,1) = %+v, want transparent", px)
	}
	strokeOpaque := 0
	for x := 4; x <= 7; x++ {
		if px := img3.NRGBAAt(x, 16); px.A >= 200 && px.R == 0 && px.G == 0 && px.B == 0 {
			strokeOpaque++
		}
	}
	if strokeOpaque == 0 {
		t.Fatalf("expected opaque black stroke pixels along left edge of lucideStroke icon")
	}

	// Concurrent calls must be race-free.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			docs := []*svg.Doc{leftBox, rightBox, lucideStroke}
			if _, gerr := ui.NewMenuIconSVG(docs[i%len(docs)], tint, i%2 == 0); gerr != nil {
				t.Errorf("concurrent NewMenuIconSVG(%d): %v", i, gerr)
			}
		}(i)
	}
	wg.Wait()
}
