package uitest

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// Snapshot reads back the current rendered framebuffer into an *image.NRGBA.
func (tv *TestView) Snapshot() *image.NRGBA {
	if tv == nil || tv.Harness == nil {
		return nil
	}
	w, h, rgba := tv.Readback()
	if w <= 0 || h <= 0 || len(rgba) < w*h*4 {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	copy(img.Pix, rgba[:w*h*4])
	return img
}

// AssertGolden compares tv.Snapshot() against the PNG file at path, failing t if the
// fraction of differing pixels exceeds optional maxDiff (default 0) or on dimension mismatch.
// Set ETCH_UPDATE_GOLDENS=1 in the environment to write/update the golden PNG file.
func (tv *TestView) AssertGolden(t testing.TB, path string, maxDiff ...float64) {
	t.Helper()
	snap := tv.Snapshot()
	if snap == nil {
		t.Fatalf("uitest.AssertGolden(%s): empty framebuffer readback", path)
	}
	if os.Getenv("ETCH_UPDATE_GOLDENS") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("uitest.AssertGolden: mkdir %s: %v", filepath.Dir(path), err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatalf("uitest.AssertGolden: create %s: %v", path, err)
		}
		encErr := png.Encode(f, snap)
		closeErr := f.Close()
		if encErr != nil {
			t.Fatalf("uitest.AssertGolden: encode %s: %v", path, encErr)
		}
		if closeErr != nil {
			t.Fatalf("uitest.AssertGolden: close %s: %v", path, closeErr)
		}
		return
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("uitest.AssertGolden: open %s (set ETCH_UPDATE_GOLDENS=1 to generate): %v", path, err)
	}
	defer f.Close()
	wantRaw, err := png.Decode(f)
	if err != nil {
		t.Fatalf("uitest.AssertGolden: decode %s: %v", path, err)
	}
	wb := wantRaw.Bounds()
	sb := snap.Bounds()
	if wb.Dx() != sb.Dx() || wb.Dy() != sb.Dy() {
		t.Fatalf("uitest.AssertGolden(%s): size mismatch got %dx%d want %dx%d",
			path, sb.Dx(), sb.Dy(), wb.Dx(), wb.Dy())
	}

	wantNRGBA, ok := wantRaw.(*image.NRGBA)
	if !ok {
		wantNRGBA = image.NewNRGBA(image.Rect(0, 0, wb.Dx(), wb.Dy()))
		for y := 0; y < wb.Dy(); y++ {
			for x := 0; x < wb.Dx(); x++ {
				wantNRGBA.Set(x, y, wantRaw.At(wb.Min.X+x, wb.Min.Y+y))
			}
		}
	}

	tol := 0.0
	if len(maxDiff) > 0 && maxDiff[0] > 0 {
		tol = maxDiff[0]
	}

	total := sb.Dx() * sb.Dy()
	diffPixels := 0
	var maxCh uint8
	for y := 0; y < sb.Dy(); y++ {
		sOff := y * snap.Stride
		wOff := y * wantNRGBA.Stride
		for x := 0; x < sb.Dx(); x++ {
			si := sOff + x*4
			wi := wOff + x*4
			dr := absDiffU8(snap.Pix[si+0], wantNRGBA.Pix[wi+0])
			dg := absDiffU8(snap.Pix[si+1], wantNRGBA.Pix[wi+1])
			db := absDiffU8(snap.Pix[si+2], wantNRGBA.Pix[wi+2])
			da := absDiffU8(snap.Pix[si+3], wantNRGBA.Pix[wi+3])
			d := max(max(dr, dg), max(db, da))
			if d > 0 {
				diffPixels++
				if d > maxCh {
					maxCh = d
				}
			}
		}
	}
	ratio := float64(diffPixels) / float64(total)
	if ratio > tol {
		t.Fatalf("uitest.AssertGolden(%s): %d/%d pixels differ (%.4f > %.4f, maxChannelDelta=%d): %s",
			path, diffPixels, total, ratio, tol, maxCh, fmt.Sprintf("got %dx%d", sb.Dx(), sb.Dy()))
	}
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
