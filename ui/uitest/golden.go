package uitest

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GoldenOptions configures pixel comparison tolerances for CompareGolden and AssertGoldenWithOpts.
type GoldenOptions struct {
	// MaxDiff is the maximum tolerated fraction of differing pixels in [0, 1].
	MaxDiff float64
	// ChannelTolerance ignores per-channel deltas <= ChannelTolerance.
	ChannelTolerance uint8
}

// Snapshot reads back the current rendered framebuffer into an unpremultiplied *image.NRGBA.
func (tv *TestView) Snapshot() *image.NRGBA {
	if tv == nil || tv.Harness == nil {
		return nil
	}
	w, h, rgba := tv.Readback()
	if w <= 0 || h <= 0 || len(rgba) < w*h*4 {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	n := w * h * 4
	src := rgba[:n]
	dst := img.Pix
	for i := 0; i < n; i += 4 {
		r, g, b, a := src[i+0], src[i+1], src[i+2], src[i+3]
		switch a {
		case 0:
			dst[i+0], dst[i+1], dst[i+2], dst[i+3] = 0, 0, 0, 0
		case 255:
			dst[i+0], dst[i+1], dst[i+2], dst[i+3] = r, g, b, 255
		default:
			aa := uint32(a)
			half := aa / 2
			ur := (uint32(r)*255 + half) / aa
			ug := (uint32(g)*255 + half) / aa
			ub := (uint32(b)*255 + half) / aa
			if ur > 255 {
				ur = 255
			}
			if ug > 255 {
				ug = 255
			}
			if ub > 255 {
				ub = 255
			}
			dst[i+0] = uint8(ur)
			dst[i+1] = uint8(ug)
			dst[i+2] = uint8(ub)
			dst[i+3] = a
		}
	}
	return img
}

// Screenshot is an alias for Snapshot.
func (tv *TestView) Screenshot() *image.NRGBA { return tv.Snapshot() }

// CompareGolden compares got and want images under opts, returning differing pixel
// count, maximum per-channel delta observed, and first mismatch coordinates (-1, -1 if none).
func CompareGolden(got, want *image.NRGBA, opts GoldenOptions) (diffCount int, maxDelta uint8, firstX, firstY int) {
	firstX, firstY = -1, -1
	if got == nil || want == nil {
		return 0, 0, -1, -1
	}
	gb, wb := got.Bounds(), want.Bounds()
	w := min(gb.Dx(), wb.Dx())
	h := min(gb.Dy(), wb.Dy())
	for y := 0; y < h; y++ {
		gOff := y * got.Stride
		wOff := y * want.Stride
		for x := 0; x < w; x++ {
			gi := gOff + x*4
			wi := wOff + x*4
			dr := absDiffU8(got.Pix[gi+0], want.Pix[wi+0])
			dg := absDiffU8(got.Pix[gi+1], want.Pix[wi+1])
			db := absDiffU8(got.Pix[gi+2], want.Pix[wi+2])
			da := absDiffU8(got.Pix[gi+3], want.Pix[wi+3])
			d := max(max(dr, dg), max(db, da))
			if d > opts.ChannelTolerance {
				diffCount++
				if firstX < 0 {
					firstX, firstY = x, y
				}
				if d > maxDelta {
					maxDelta = d
				}
			}
		}
	}
	return diffCount, maxDelta, firstX, firstY
}

// AssertGolden compares tv.Snapshot() against the PNG file at path, failing t if the
// fraction of differing pixels exceeds optional maxDiff (default 0) or on dimension mismatch.
// Set ETCH_UPDATE_GOLDENS=1 to write/update the golden PNG, and ETCH_GOLDEN_DIFF_DIR to save
// actual/expected/diff PNGs on mismatch.
func (tv *TestView) AssertGolden(t testing.TB, path string, maxDiff ...float64) {
	t.Helper()
	var opts GoldenOptions
	if len(maxDiff) > 0 && maxDiff[0] > 0 {
		opts.MaxDiff = maxDiff[0]
	}
	tv.AssertGoldenWithOpts(t, path, opts)
}

// AssertGoldenWithOpts compares tv.Snapshot() against path using GoldenOptions.
func (tv *TestView) AssertGoldenWithOpts(t testing.TB, path string, opts GoldenOptions) {
	t.Helper()
	snap := tv.Snapshot()
	if snap == nil {
		t.Fatalf("uitest.AssertGolden(%s): empty framebuffer readback", path)
	}
	if os.Getenv("ETCH_UPDATE_GOLDENS") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("uitest.AssertGolden: mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := writeNRGBAPNG(path, snap); err != nil {
			t.Fatalf("uitest.AssertGolden: %v", err)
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

	total := sb.Dx() * sb.Dy()
	diffPixels, maxCh, firstX, firstY := CompareGolden(snap, wantNRGBA, opts)
	ratio := float64(diffPixels) / float64(total)
	if ratio > opts.MaxDiff {
		diffInfo := fmt.Sprintf("got=%dx%d first=(%d,%d)", sb.Dx(), sb.Dy(), firstX, firstY)
		if dir := os.Getenv("ETCH_GOLDEN_DIFF_DIR"); dir != "" {
			if saved, derr := writeGoldenDiffArtifacts(dir, path, snap, wantNRGBA, opts.ChannelTolerance); derr == nil {
				diffInfo += " " + saved
			}
		}
		t.Fatalf("uitest.AssertGolden(%s): %d/%d pixels differ (%.4f > %.4f, maxChannelDelta=%d, %s)",
			path, diffPixels, total, ratio, opts.MaxDiff, maxCh, diffInfo)
	}
}

func writeGoldenDiffArtifacts(dir, path string, got, want *image.NRGBA, chTol uint8) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if stem == "" {
		stem = "golden"
	}
	actualPath := filepath.Join(dir, stem+".actual.png")
	wantPath := filepath.Join(dir, stem+".expected.png")
	diffPath := filepath.Join(dir, stem+".diff.png")
	if err := writeNRGBAPNG(actualPath, got); err != nil {
		return "", err
	}
	if err := writeNRGBAPNG(wantPath, want); err != nil {
		return "", err
	}
	b := got.Bounds()
	diffImg := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			gi := y*got.Stride + x*4
			wi := y*want.Stride + x*4
			d := max(
				max(absDiffU8(got.Pix[gi+0], want.Pix[wi+0]), absDiffU8(got.Pix[gi+1], want.Pix[wi+1])),
				max(absDiffU8(got.Pix[gi+2], want.Pix[wi+2]), absDiffU8(got.Pix[gi+3], want.Pix[wi+3])),
			)
			if d > chTol {
				diffImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 32, B: 64, A: 255})
			} else {
				diffImg.SetNRGBA(x, y, color.NRGBA{R: got.Pix[gi+0] / 3, G: got.Pix[gi+1] / 3, B: got.Pix[gi+2] / 3, A: 255})
			}
		}
	}
	if err := writeNRGBAPNG(diffPath, diffImg); err != nil {
		return "", err
	}
	return fmt.Sprintf("diff=%s", diffPath), nil
}

func writeNRGBAPNG(path string, img *image.NRGBA) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	encErr := png.Encode(f, img)
	closeErr := f.Close()
	if encErr != nil {
		return encErr
	}
	return closeErr
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
