//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image/color"
	"math"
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

func paletteFor(dark bool) chromePalette {
	if dark {
		return chromePalette{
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
	}
	return chromePalette{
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
}

// bgraCanvas is a premultiplied BGRA software buffer for WL_SHM_FORMAT_ARGB8888.
type bgraCanvas struct {
	w, h   int     // logical DIP dimensions
	pw, ph int     // physical pixel dimensions
	scale  float64 // exact buffer scale (>= 1.0)
	pix    []byte
}

func newBGRACanvas(w, h int) *bgraCanvas {
	return newBGRACanvasScaled(w, h, 1.0)
}

func newBGRACanvasScaled(w, h int, scale float64) *bgraCanvas {
	if scale < 1.0 {
		scale = 1.0
	}
	pw := max(int(math.Round(float64(w)*scale)), 1)
	ph := max(int(math.Round(float64(h)*scale)), 1)
	return &bgraCanvas{w: w, h: h, pw: pw, ph: ph, scale: scale, pix: make([]byte, pw*ph*4)}
}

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
		c.pix[off] = byte(sb)
		c.pix[off+1] = byte(sg)
		c.pix[off+2] = byte(sr)
		c.pix[off+3] = 255
		return
	}
	inv := 255 - sa
	c.pix[off] = byte(sb + (uint32(c.pix[off])*inv)/255)
	c.pix[off+1] = byte(sg + (uint32(c.pix[off+1])*inv)/255)
	c.pix[off+2] = byte(sr + (uint32(c.pix[off+2])*inv)/255)
	c.pix[off+3] = byte(sa + (uint32(c.pix[off+3])*inv)/255)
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
	edgeX := math.Max(x-px, px-(x+w))
	edgeY := math.Max(y-py, py-(y+h))
	return math.Max(edgeX, edgeY)
}

func (c *bgraCanvas) fillRoundRect(x, y, w, h, r int, col color.NRGBA) {
	if r <= 0 {
		c.fillRect(x, y, w, h, col)
		return
	}
	s := c.scale
	fx, fy, fw, fh := float64(x)*s, float64(y)*s, float64(w)*s, float64(h)*s
	fr := math.Min(float64(r)*s, math.Min(fw/2, fh/2))
	x0, y0 := max(int(math.Floor(fx)), 0), max(int(math.Floor(fy)), 0)
	x1, y1 := min(int(math.Ceil(fx+fw)), c.pw), min(int(math.Ceil(fy+fh)), c.ph)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dist := roundRectSDF(float64(px)+0.5, float64(py)+0.5, fx, fy, fw, fh, fr)
			if dist >= 0.5 {
				continue
			}
			if dist > -0.5 {
				aa := col
				aa.A = uint8(math.Round(float64(col.A) * (0.5 - dist)))
				c.blendPixel(px, py, aa)
				continue
			}
			c.blendPixel(px, py, col)
		}
	}
}

func (c *bgraCanvas) strokeRoundRect(x, y, w, h, r int, col color.NRGBA) {
	s := c.scale
	fx, fy, fw, fh := float64(x)*s, float64(y)*s, float64(w)*s, float64(h)*s
	fr := math.Min(float64(r)*s, math.Min(fw/2, fh/2))
	strokeW := 1.0
	if s >= 1.9 {
		strokeW = math.Round(s)
	}
	x0, y0 := max(int(math.Floor(fx)), 0), max(int(math.Floor(fy)), 0)
	x1, y1 := min(int(math.Ceil(fx+fw)), c.pw), min(int(math.Ceil(fy+fh)), c.ph)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dist := roundRectSDF(float64(px)+0.5, float64(py)+0.5, fx, fy, fw, fh, fr)
			if dist >= 0.5 || dist <= -(strokeW+0.5) {
				continue
			}
			covOuter := math.Min(1.0, math.Max(0.0, 0.5-dist))
			covInner := math.Min(1.0, math.Max(0.0, dist+strokeW+0.5))
			cov := math.Min(covOuter, covInner)
			if cov <= 0 {
				continue
			}
			aa := col
			aa.A = uint8(math.Round(float64(col.A) * cov))
			c.blendPixel(px, py, aa)
		}
	}
}

func (c *bgraCanvas) drawCircle(cx, cy, r float64, col color.NRGBA) {
	s := c.scale
	fcx, fcy, fr := cx*s, cy*s, r*s
	x0 := max(int(math.Floor(fcx-fr-1)), 0)
	y0 := max(int(math.Floor(fcy-fr-1)), 0)
	x1 := min(int(math.Ceil(fcx+fr+1)), c.pw)
	y1 := min(int(math.Ceil(fcy+fr+1)), c.ph)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			d := math.Hypot(float64(px)+0.5-fcx, float64(py)+0.5-fcy)
			if d > fr+0.5 {
				continue
			}
			aa := col
			if d > fr-0.5 {
				aa.A = uint8(math.Round(float64(col.A) * (fr + 0.5 - d)))
			}
			c.blendPixel(px, py, aa)
		}
	}
}

func (c *bgraCanvas) drawSegmentAA(x0, y0, x1, y1, thickness float64, col color.NRGBA) {
	s := c.scale
	ax, ay := x0*s, y0*s
	bx, by := x1*s, y1*s
	half := math.Max(0.5, thickness*s/2.0)
	minX := max(int(math.Floor(math.Min(ax, bx)-half-1)), 0)
	maxX := min(int(math.Ceil(math.Max(ax, bx)+half+1)), c.pw)
	minY := max(int(math.Floor(math.Min(ay, by)-half-1)), 0)
	maxY := min(int(math.Ceil(math.Max(ay, by)+half+1)), c.ph)
	dx, dy := bx-ax, by-ay
	lenSq := dx*dx + dy*dy
	for py := minY; py < maxY; py++ {
		for px := minX; px < maxX; px++ {
			fx, fy := float64(px)+0.5, float64(py)+0.5
			t := 0.0
			if lenSq > 0 {
				t = math.Max(0, math.Min(1, ((fx-ax)*dx+(fy-ay)*dy)/lenSq))
			}
			d := math.Hypot(fx-(ax+t*dx), fy-(ay+t*dy))
			if d > half+0.5 {
				continue
			}
			cov := math.Min(1.0, math.Max(0.0, half+0.5-d))
			aa := col
			aa.A = uint8(math.Round(float64(col.A) * cov))
			c.blendPixel(px, py, aa)
		}
	}
}

func (c *bgraCanvas) drawLine(x0, y0, x1, y1 int, col color.NRGBA) {
	c.drawSegmentAA(float64(x0)+0.5, float64(y0)+0.5, float64(x1)+0.5, float64(y1)+0.5, 1.2, col)
}

func (c *bgraCanvas) drawCheckmark(cx, cy float64, col color.NRGBA) {
	c.drawSegmentAA(cx-3.8, cy+0.2, cx-1.0, cy+3.2, 1.6, col)
	c.drawSegmentAA(cx-1.0, cy+3.2, cx+4.2, cy-3.0, 1.6, col)
}

func (c *bgraCanvas) drawSubmenuChevron(cx, cy float64, col color.NRGBA) {
	c.drawSegmentAA(cx-2.0, cy-3.5, cx+2.0, cy, 1.4, col)
	c.drawSegmentAA(cx+2.0, cy, cx-2.0, cy+3.5, 1.4, col)
}

func (c *bgraCanvas) drawWindowControlButton(cx, cy float64, kind string, enabled, hovered, dimmed bool, pal chromePalette) {
	if hovered {
		bg := pal.hover
		if kind == winBtnClose {
			bg = pal.destructive
		}
		c.drawCircle(cx, cy, winBtnHoverRadius, bg)
	}
	ic := pal.text
	if !enabled || dimmed {
		ic = pal.muted
	}
	if hovered && kind == winBtnClose {
		ic = pal.accentText
	}
	ix, iy := int(math.Round(cx)), int(math.Round(cy))
	const h = winBtnIconHalf
	switch kind {
	case winBtnMinimize:
		c.fillRect(ix-h, iy+1, 2*h+1, 1, ic)
	case winBtnMaximize:
		c.strokeRoundRect(ix-h, iy-h, 2*h+1, 2*h+1, 1, ic)
	case winBtnClose:
		c.drawLine(ix-h, iy-h, ix+h, iy+h, ic)
		c.drawLine(ix+h, iy-h, ix-h, iy+h, ic)
	}
}
