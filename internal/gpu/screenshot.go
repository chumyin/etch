package gpu

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxInlinePNGBytes caps inline base64 PNG payloads to stay comfortably within
// ctl's 8 MiB line-scanner budget after JSON and base64 framing overhead.
const MaxInlinePNGBytes = 5 * 1024 * 1024


// CropRect is a DIP-space rectangle for screenshot cropping.
type CropRect struct {
	X, Y, W, H float32
}

// CropRequest specifies how a captured framebuffer should be cropped.
type CropRequest struct {
	NodeID uint64
	Pad    float32
	Crop   *[4]float32
	CropPx *[4]int
}

// ResolveCropRect converts req's pixel crop, DIP crop, or node bounds into a clamped
// physical pixel rectangle within [0, 0, fullW, fullH].
func ResolveCropRect(req CropRequest, fullW, fullH int, scale float32, nodeBounds *CropRect) (cropPx image.Rectangle, cropDIP *CropRect, err error) {
	full := image.Rect(0, 0, fullW, fullH)
	if full.Empty() {
		return image.Rectangle{}, nil, errors.New("screenshot: empty viewport")
	}
	if scale <= 0 {
		scale = 1
	}

	if req.CropPx != nil {
		r := image.Rect(req.CropPx[0], req.CropPx[1], req.CropPx[0]+req.CropPx[2], req.CropPx[1]+req.CropPx[3]).Intersect(full)
		if r.Empty() {
			return image.Rectangle{}, nil, fmt.Errorf("screenshot: crop_px %v is outside viewport %dx%d", *req.CropPx, fullW, fullH)
		}
		dip := CropRect{
			X: float32(r.Min.X) / scale,
			Y: float32(r.Min.Y) / scale,
			W: float32(r.Dx()) / scale,
			H: float32(r.Dy()) / scale,
		}
		return r, &dip, nil
	}

	var src *CropRect
	if req.Crop != nil {
		c := CropRect{X: req.Crop[0], Y: req.Crop[1], W: req.Crop[2], H: req.Crop[3]}
		src = &c
	} else if nodeBounds != nil {
		c := *nodeBounds
		if req.Pad > 0 {
			c.X -= req.Pad
			c.Y -= req.Pad
			c.W += 2 * req.Pad
			c.H += 2 * req.Pad
		}
		src = &c
	}
	if src == nil {
		return full, nil, nil
	}

	sc := float64(scale)
	x0 := int(math.Floor(float64(src.X) * sc))
	y0 := int(math.Floor(float64(src.Y) * sc))
	x1 := int(math.Ceil(float64(src.X+src.W) * sc))
	y1 := int(math.Ceil(float64(src.Y+src.H) * sc))
	r := image.Rect(x0, y0, x1, y1).Intersect(full)
	if r.Empty() {
		return image.Rectangle{}, nil, fmt.Errorf("screenshot: crop %+v is outside viewport %.1fx%.1f", *src, float64(fullW)/sc, float64(fullH)/sc)
	}
	clamped := CropRect{
		X: float32(r.Min.X) / scale,
		Y: float32(r.Min.Y) / scale,
		W: float32(r.Dx()) / scale,
		H: float32(r.Dy()) / scale,
	}
	return r, &clamped, nil
}

// EncodeScreenshotPNG crops and un-premultiplies tightly packed or strided RGBA8
// pixels into a fast-compressed PNG buffer and computes its SHA-256 hex digest.
func EncodeScreenshotPNG(rgba []byte, stride, fullW, fullH int, cropPx image.Rectangle) (pngBytes []byte, shaHex string, encodeDur time.Duration, err error) {
	if cropPx.Empty() {
		return nil, "", 0, errors.New("screenshot: empty crop rectangle")
	}
	full := image.Rect(0, 0, fullW, fullH)
	crop := cropPx.Intersect(full)
	if crop.Empty() {
		return nil, "", 0, errors.New("screenshot: crop out of bounds")
	}
	if stride < fullW*4 {
		stride = fullW * 4
	}
	if len(rgba) < (fullH-1)*stride+fullW*4 {
		return nil, "", 0, fmt.Errorf("screenshot: short pixel buffer len=%d need=%d", len(rgba), (fullH-1)*stride+fullW*4)
	}

	t0 := time.Now()
	cw, ch := crop.Dx(), crop.Dy()
	img := image.NewNRGBA(image.Rect(0, 0, cw, ch))
	dstPix := img.Pix
	dstStride := img.Stride

	for y := range ch {
		srcRow := rgba[(crop.Min.Y+y)*stride+crop.Min.X*4:]
		dstRow := dstPix[y*dstStride:]
		for x := range cw {
			si := x * 4
			r := srcRow[si]
			g := srcRow[si+1]
			b := srcRow[si+2]
			a := srcRow[si+3]
			switch a {
			case 255:
				dstRow[si] = r
				dstRow[si+1] = g
				dstRow[si+2] = b
				dstRow[si+3] = 255
			case 0:
				dstRow[si] = 0
				dstRow[si+1] = 0
				dstRow[si+2] = 0
				dstRow[si+3] = 0
			default:
				av := uint32(a)
				half := av >> 1
				ur := min((uint32(r)*255+half)/av, 255)
				ug := min((uint32(g)*255+half)/av, 255)
				ub := min((uint32(b)*255+half)/av, 255)
				dstRow[si] = uint8(ur)
				dstRow[si+1] = uint8(ug)
				dstRow[si+2] = uint8(ub)
				dstRow[si+3] = a
			}
		}
	}

	var buf bytes.Buffer
	buf.Grow(max(cw*ch/4, 4096))
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, "", 0, fmt.Errorf("screenshot: encode png: %w", err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), time.Since(t0), nil
}

// WriteScreenshotFile atomically creates parent directories and writes pngBytes to path.
func WriteScreenshotFile(path string, pngBytes []byte) error {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." {
		return errors.New("screenshot: empty output path")
	}
	dir := filepath.Dir(clean)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("screenshot: mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".etch-shot-*.tmp")
	if err != nil {
		return fmt.Errorf("screenshot: create temp in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(pngBytes); err != nil {
		return fmt.Errorf("screenshot: write %s: %w", clean, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		return fmt.Errorf("screenshot: chmod %s: %w", clean, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("screenshot: close %s: %w", clean, err)
	}
	if err := os.Rename(tmpName, clean); err != nil {
		return fmt.Errorf("screenshot: rename %s: %w", clean, err)
	}
	cleanup = false
	return nil
}
