//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image/color"
	"math"
)

const (
	chromeHiDPIStrokeThreshold = 1.9
	chromeLineWidth            = 1.2
)

// chromePalette holds semantic colors for software-rendered Wayland chrome.
type chromePalette struct {
	bg          color.NRGBA
	surface     color.NRGBA
	border      color.NRGBA
	hover       color.NRGBA
	text        color.NRGBA
	muted       color.NRGBA
	accent      color.NRGBA
	accentText  color.NRGBA
	destructive color.NRGBA
	separator   color.NRGBA
}

var (
	darkChromePalette = chromePalette{
		bg:          color.NRGBA{R: 32, G: 33, B: 36, A: 248},
		surface:     color.NRGBA{R: 45, G: 47, B: 52, A: 255},
		border:      color.NRGBA{R: 72, G: 75, B: 82, A: 255},
		hover:       color.NRGBA{R: 60, G: 64, B: 72, A: 255},
		text:        color.NRGBA{R: 238, G: 240, B: 244, A: 255},
		muted:       color.NRGBA{R: 158, G: 164, B: 174, A: 255},
		accent:      color.NRGBA{R: 53, G: 132, B: 228, A: 255},
		accentText:  color.NRGBA{R: 255, G: 255, B: 255, A: 255},
		destructive: color.NRGBA{R: 224, G: 68, B: 68, A: 255},
		separator:   color.NRGBA{R: 64, G: 67, B: 74, A: 255},
	}
	lightChromePalette = chromePalette{
		bg:          color.NRGBA{R: 250, G: 250, B: 252, A: 248},
		surface:     color.NRGBA{R: 238, G: 240, B: 244, A: 255},
		border:      color.NRGBA{R: 204, G: 208, B: 216, A: 255},
		hover:       color.NRGBA{R: 226, G: 230, B: 238, A: 255},
		text:        color.NRGBA{R: 28, G: 30, B: 34, A: 255},
		muted:       color.NRGBA{R: 108, G: 114, B: 124, A: 255},
		accent:      color.NRGBA{R: 42, G: 118, B: 218, A: 255},
		accentText:  color.NRGBA{R: 255, G: 255, B: 255, A: 255},
		destructive: color.NRGBA{R: 212, G: 52, B: 52, A: 255},
		separator:   color.NRGBA{R: 218, G: 222, B: 228, A: 255},
	}
)

func paletteFor(dark bool) chromePalette {
	if dark {
		return darkChromePalette
	}
	return lightChromePalette
}

// bgraCanvas is a premultiplied BGRA software buffer for WL_SHM_FORMAT_ARGB8888.
type bgraCanvas struct {
	w, h   int     // logical DIP dimensions
	pw, ph int     // physical pixel dimensions
	scale  float64 // exact buffer scale (>= 1.0)
	pix    []byte
}

func newBGRACanvas(w, h int) *bgraCanvas { return newBGRACanvasScaled(w, h, 1.0) }

func newBGRACanvasScaled(w, h int, scale float64) *bgraCanvas {
	scale = max(scale, 1.0)
	pw := max(int(math.Round(float64(w)*scale)), 1)
	ph := max(int(math.Round(float64(h)*scale)), 1)
	return &bgraCanvas{w: w, h: h, pw: pw, ph: ph, scale: scale, pix: make([]byte, pw*ph*4)}
}

func clamp01(v float64) float64 { return max(0.0, min(1.0, v)) }

func (c *bgraCanvas) blendPixel(x, y int, col color.NRGBA) {
	if x < 0 || y < 0 || x >= c.pw || y >= c.ph || col.A == 0 {
		return
	}
	off := (y*c.pw + x) * 4
	sa := uint32(col.A)
	sr := (uint32(col.R) * sa) / 255
	sg := (uint32(col.G) * sa) / 255
	sb := (uint32(col.B) * sa) / 255
	if sa == 255 {
		c.pix[off], c.pix[off+1], c.pix[off+2], c.pix[off+3] = byte(sb), byte(sg), byte(sr), 255
		return
	}
	inv := 255 - sa
	c.pix[off] = byte(sb + (uint32(c.pix[off])*inv)/255)
	c.pix[off+1] = byte(sg + (uint32(c.pix[off+1])*inv)/255)
	c.pix[off+2] = byte(sr + (uint32(c.pix[off+2])*inv)/255)
	c.pix[off+3] = byte(sa + (uint32(c.pix[off+3])*inv)/255)
}

func (c *bgraCanvas) blendCoverage(x, y int, col color.NRGBA, cov float64) {
	if cov <= 0 {
		return
	}
	if cov < 1 {
		col.A = uint8(math.Round(float64(col.A) * cov))
	}
	c.blendPixel(x, y, col)
}

func (c *bgraCanvas) blitMask(gx, gy, w, h int, mask []byte, col color.NRGBA) {
	for py := range h {
		rowOff := py * w
		for px := range w {
			cov := mask[rowOff+px]
			if cov == 0 {
				continue
			}
			aa := col
			aa.A = uint8((uint32(col.A) * uint32(cov)) / 255)
			c.blendPixel(gx+px, gy+py, aa)
		}
	}
}

func (c *bgraCanvas) fillRect(x, y, w, h int, col color.NRGBA) {
	s := c.scale
	x0 := max(int(math.Round(float64(x)*s)), 0)
	y0 := max(int(math.Round(float64(y)*s)), 0)
	x1 := min(int(math.Round(float64(x+w)*s)), c.pw)
	y1 := min(int(math.Round(float64(y+h)*s)), c.ph)
	if w > 0 && x1 == x0 && x0 < c.pw {
		x1 = x0 + 1
	}
	if h > 0 && y1 == y0 && y0 < c.ph {
		y1 = y0 + 1
	}
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			c.blendPixel(px, py, col)
		}
	}
}

func (c *bgraCanvas) fillHairlineH(x, y, w int, col color.NRGBA) {
	s := c.scale
	x0 := max(int(math.Round(float64(x)*s)), 0)
	x1 := min(int(math.Round(float64(x+w)*s)), c.pw)
	py := int(math.Round(float64(y) * s))
	if py < 0 || py >= c.ph {
		return
	}
	for px := x0; px < x1; px++ {
		c.blendPixel(px, py, col)
	}
}

func roundRectSDF(px, py, x, y, w, h, r float64) float64 {
	dx, dy := 0.0, 0.0
	if px < x+r {
		dx = (x + r) - px
	} else if px > x+w-r {
		dx = px - (x + w - r)
	}
	if py < y+r {
		dy = (y + r) - py
	} else if py > y+h-r {
		dy = py - (y + h - r)
	}
	if dx > 0 && dy > 0 {
		return math.Hypot(dx, dy) - r
	}
	return max(max(x-px, px-(x+w)), max(y-py, py-(y+h)))
}

func (c *bgraCanvas) drawRoundRect(x, y, w, h, r int, strokeW float64, col color.NRGBA) {
	s := c.scale
	fx, fy, fw, fh := float64(x)*s, float64(y)*s, float64(w)*s, float64(h)*s
	fr := min(float64(r)*s, min(fw/2, fh/2))
	x0, y0 := max(int(math.Floor(fx)), 0), max(int(math.Floor(fy)), 0)
	x1, y1 := min(int(math.Ceil(fx+fw)), c.pw), min(int(math.Ceil(fy+fh)), c.ph)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dist := roundRectSDF(float64(px)+0.5, float64(py)+0.5, fx, fy, fw, fh, fr)
			if dist >= 0.5 {
				continue
			}
			if strokeW > 0 {
				if dist <= -(strokeW + 0.5) {
					continue
				}
				c.blendCoverage(px, py, col, min(clamp01(0.5-dist), clamp01(dist+strokeW+0.5)))
				continue
			}
			c.blendCoverage(px, py, col, clamp01(0.5-dist))
		}
	}
}

func (c *bgraCanvas) fillRoundRect(x, y, w, h, r int, col color.NRGBA) {
	if r <= 0 {
		c.fillRect(x, y, w, h, col)
		return
	}
	c.drawRoundRect(x, y, w, h, r, 0, col)
}

func (c *bgraCanvas) strokeRoundRect(x, y, w, h, r int, col color.NRGBA) {
	strokeW := 1.0
	if c.scale >= chromeHiDPIStrokeThreshold {
		strokeW = math.Round(c.scale)
	}
	c.drawRoundRect(x, y, w, h, r, strokeW, col)
}

func (c *bgraCanvas) strokeFocusRing(x, y, w, h, r int, col color.NRGBA) {
	c.strokeRoundRect(x-2, y-2, w+4, h+4, r+1, col)
}

func (c *bgraCanvas) drawCircle(cx, cy, r float64, col color.NRGBA) {
	s := c.scale
	fcx, fcy, fr := cx*s, cy*s, r*s
	x0, y0 := max(int(math.Floor(fcx-fr-1)), 0), max(int(math.Floor(fcy-fr-1)), 0)
	x1, y1 := min(int(math.Ceil(fcx+fr+1)), c.pw), min(int(math.Ceil(fcy+fr+1)), c.ph)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			d := math.Hypot(float64(px)+0.5-fcx, float64(py)+0.5-fcy)
			if d <= fr+0.5 {
				c.blendCoverage(px, py, col, clamp01(fr+0.5-d))
			}
		}
	}
}

func (c *bgraCanvas) drawSegmentAA(x0, y0, x1, y1, thickness float64, col color.NRGBA) {
	s := c.scale
	ax, ay, bx, by := x0*s, y0*s, x1*s, y1*s
	half := max(0.5, thickness*s/2.0)
	minX, maxX := max(int(math.Floor(min(ax, bx)-half-1)), 0), min(int(math.Ceil(max(ax, bx)+half+1)), c.pw)
	minY, maxY := max(int(math.Floor(min(ay, by)-half-1)), 0), min(int(math.Ceil(max(ay, by)+half+1)), c.ph)
	dx, dy := bx-ax, by-ay
	lenSq := dx*dx + dy*dy
	for py := minY; py < maxY; py++ {
		for px := minX; px < maxX; px++ {
			fx, fy := float64(px)+0.5, float64(py)+0.5
			t := 0.0
			if lenSq > 0 {
				t = clamp01(((fx-ax)*dx + (fy-ay)*dy) / lenSq)
			}
			d := math.Hypot(fx-(ax+t*dx), fy-(ay+t*dy))
			if d <= half+0.5 {
				c.blendCoverage(px, py, col, clamp01(half+0.5-d))
			}
		}
	}
}

func (c *bgraCanvas) drawLine(x0, y0, x1, y1 int, col color.NRGBA) {
	c.drawSegmentAA(float64(x0)+0.5, float64(y0)+0.5, float64(x1)+0.5, float64(y1)+0.5, chromeLineWidth, col)
}

func (c *bgraCanvas) drawCheckmark(cx, cy float64, col color.NRGBA) {
	c.drawSegmentAA(cx-3.8, cy+0.2, cx-1.0, cy+3.2, 1.6, col)
	c.drawSegmentAA(cx-1.0, cy+3.2, cx+4.2, cy-3.0, 1.6, col)
}

func (c *bgraCanvas) drawSubmenuChevron(cx, cy float64, col color.NRGBA) {
	c.drawSegmentAA(cx-2.0, cy-3.5, cx+2.0, cy, 1.4, col)
	c.drawSegmentAA(cx+2.0, cy, cx-2.0, cy+3.5, 1.4, col)
}
