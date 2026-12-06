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

func (c *bgraCanvas) reset(w, h int, scale float64, clearBuf bool) {
	scale = max(scale, 1.0)
	pw := max(int(math.Round(float64(w)*scale)), 1)
	ph := max(int(math.Round(float64(h)*scale)), 1)
	need := pw * ph * 4
	c.w, c.h, c.pw, c.ph, c.scale = w, h, pw, ph, scale
	if cap(c.pix) < need {
		c.pix = make([]byte, need)
		return
	}
	c.pix = c.pix[:need]
	if clearBuf {
		clear(c.pix)
	}
}

func clamp01(v float64) float64 { return max(0.0, min(1.0, v)) }

func premulBGRA(col color.NRGBA) (sb, sg, sr, sa uint32) {
	sa = uint32(col.A)
	sr = (uint32(col.R) * sa) / 255
	sg = (uint32(col.G) * sa) / 255
	sb = (uint32(col.B) * sa) / 255
	return sb, sg, sr, sa
}

func (c *bgraCanvas) blendPixel(x, y int, col color.NRGBA) {
	if x < 0 || y < 0 || x >= c.pw || y >= c.ph || col.A == 0 {
		return
	}
	off := (y*c.pw + x) * 4
	sb, sg, sr, sa := premulBGRA(col)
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

// fillSpan blends col across horizontal pixels [x0, x1) on scanline y.
// Callers must guarantee 0 <= y < c.ph and 0 <= x0 <= x1 <= c.pw.
func (c *bgraCanvas) fillSpan(y, x0, x1 int, col color.NRGBA) {
	if x0 >= x1 || col.A == 0 {
		return
	}
	row := c.pix[(y*c.pw+x0)*4 : (y*c.pw+x1)*4]
	sb, sg, sr, sa := premulBGRA(col)
	if sa == 255 {
		row[0], row[1], row[2], row[3] = byte(sb), byte(sg), byte(sr), 255
		for filled := 4; filled < len(row); filled *= 2 {
			copy(row[filled:], row[:filled])
		}
		return
	}
	inv := 255 - sa
	for i := 0; i < len(row); i += 4 {
		row[i] = byte(sb + (uint32(row[i])*inv)/255)
		row[i+1] = byte(sg + (uint32(row[i+1])*inv)/255)
		row[i+2] = byte(sr + (uint32(row[i+2])*inv)/255)
		row[i+3] = byte(sa + (uint32(row[i+3])*inv)/255)
	}
}

func (c *bgraCanvas) fillSpanCoverage(y, x0, x1 int, col color.NRGBA, cov float64) {
	if x0 >= x1 || cov <= 0 {
		return
	}
	if cov < 1 {
		col.A = uint8(math.Round(float64(col.A) * cov))
	}
	c.fillSpan(y, x0, x1, col)
}

func (c *bgraCanvas) blitMask(gx, gy, w, h int, mask []byte, col color.NRGBA) {
	if col.A == 0 || w <= 0 || h <= 0 {
		return
	}
	sx0, sy0 := max(-gx, 0), max(-gy, 0)
	sx1, sy1 := min(w, c.pw-gx), min(h, c.ph-gy)
	if sx0 >= sx1 || sy0 >= sy1 {
		return
	}
	r, g, b, colA := uint32(col.R), uint32(col.G), uint32(col.B), uint32(col.A)
	for py := sy0; py < sy1; py++ {
		srcRow := mask[py*w+sx0 : py*w+sx1]
		dstRow := c.pix[((gy+py)*c.pw+(gx+sx0))*4 : ((gy+py)*c.pw+(gx+sx1))*4]
		for i, cov := range srcRow {
			if cov == 0 {
				continue
			}
			sa := uint32(cov)
			if colA != 255 {
				sa = (colA * sa) / 255
				if sa == 0 {
					continue
				}
			}
			off := i * 4
			if sa == 255 {
				dstRow[off], dstRow[off+1], dstRow[off+2], dstRow[off+3] = byte(b), byte(g), byte(r), 255
				continue
			}
			sr := (r * sa) / 255
			sg := (g * sa) / 255
			sb := (b * sa) / 255
			inv := 255 - sa
			dstRow[off] = byte(sb + (uint32(dstRow[off])*inv)/255)
			dstRow[off+1] = byte(sg + (uint32(dstRow[off+1])*inv)/255)
			dstRow[off+2] = byte(sr + (uint32(dstRow[off+2])*inv)/255)
			dstRow[off+3] = byte(sa + (uint32(dstRow[off+3])*inv)/255)
		}
	}
}

func (c *bgraCanvas) fillRect(x, y, w, h int, col color.NRGBA) {
	if col.A == 0 {
		return
	}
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
	if x0 >= x1 || y0 >= y1 {
		return
	}
	if col.A == 255 {
		c.fillSpan(y0, x0, x1, col)
		first := c.pix[(y0*c.pw+x0)*4 : (y0*c.pw+x1)*4]
		for py := y0 + 1; py < y1; py++ {
			copy(c.pix[(py*c.pw+x0)*4:(py*c.pw+x1)*4], first)
		}
		return
	}
	for py := y0; py < y1; py++ {
		c.fillSpan(py, x0, x1, col)
	}
}

func (c *bgraCanvas) fillHairlineH(x, y, w int, col color.NRGBA) {
	s := c.scale
	x0 := max(int(math.Round(float64(x)*s)), 0)
	x1 := min(int(math.Round(float64(x+w)*s)), c.pw)
	py := int(math.Round(float64(y) * s))
	if py < 0 || py >= c.ph || x0 >= x1 {
		return
	}
	c.fillSpan(py, x0, x1, col)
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
		return math.Sqrt(dx*dx+dy*dy) - r
	}
	return max(max(x-px, px-(x+w)), max(y-py, py-(y+h)))
}

func (c *bgraCanvas) fillRoundRect(x, y, w, h, r int, col color.NRGBA) {
	if col.A == 0 {
		return
	}
	if r <= 0 {
		c.fillRect(x, y, w, h, col)
		return
	}
	s := c.scale
	fx, fy, fw, fh := float64(x)*s, float64(y)*s, float64(w)*s, float64(h)*s
	fr := min(float64(r)*s, min(fw/2, fh/2))
	x0, y0 := max(int(math.Floor(fx)), 0), max(int(math.Floor(fy)), 0)
	x1, y1 := min(int(math.Ceil(fx+fw)), c.pw), min(int(math.Ceil(fy+fh)), c.ph)
	if x0 >= x1 || y0 >= y1 {
		return
	}

	lx, rx := fx+fr, fx+fw-fr
	ty, by := fy+fr, fy+fh-fr
	// Pixel column ranges where dx == 0 (between left/right corner arcs)
	// and where edgeX <= -0.5 (strictly inside the vertical edges).
	midX0 := min(x1, max(x0, int(math.Ceil(lx-0.5))))
	midX1 := max(midX0, min(x1, int(math.Floor(rx-0.5))+1))
	solidX0 := min(x1, max(x0, int(math.Ceil(fx))))
	solidX1 := max(solidX0, min(x1, int(math.Floor(fx+fw))))

	for py := y0; py < y1; py++ {
		cy := float64(py) + 0.5
		if cy >= ty && cy <= by {
			// Middle body band: dy == 0, so SDF depends only on vertical edges.
			edgeY := max(fy-cy, cy-(fy+fh))
			for px := x0; px < solidX0; px++ {
				cx := float64(px) + 0.5
				dist := max(max(fx-cx, cx-(fx+fw)), edgeY)
				if dist < 0.5 {
					c.blendCoverage(px, py, col, clamp01(0.5-dist))
				}
			}
			c.fillSpanCoverage(py, solidX0, solidX1, col, clamp01(0.5-edgeY))
			for px := solidX1; px < x1; px++ {
				cx := float64(px) + 0.5
				dist := max(max(fx-cx, cx-(fx+fw)), edgeY)
				if dist < 0.5 {
					c.blendCoverage(px, py, col, clamp01(0.5-dist))
				}
			}
			continue
		}

		// Top/bottom corner band: compute corner arcs on left/right and one flat span in between.
		var dy float64
		if cy < ty {
			dy = ty - cy
		} else {
			dy = cy - by
		}
		dy2 := dy * dy
		for px := x0; px < midX0; px++ {
			dx := lx - (float64(px) + 0.5)
			dist := math.Sqrt(dx*dx+dy2) - fr
			if dist < 0.5 {
				c.blendCoverage(px, py, col, clamp01(0.5-dist))
			}
		}
		// Between lx and rx, edgeX <= -fr < dy - fr == edgeY, so dist == edgeY across the span.
		c.fillSpanCoverage(py, midX0, midX1, col, clamp01(0.5-(dy-fr)))
		for px := midX1; px < x1; px++ {
			dx := (float64(px) + 0.5) - rx
			dist := math.Sqrt(dx*dx+dy2) - fr
			if dist < 0.5 {
				c.blendCoverage(px, py, col, clamp01(0.5-dist))
			}
		}
	}
}

func (c *bgraCanvas) strokeRoundRect(x, y, w, h, r int, col color.NRGBA) {
	if col.A == 0 {
		return
	}
	s := c.scale
	fx, fy, fw, fh := float64(x)*s, float64(y)*s, float64(w)*s, float64(h)*s
	fr := min(float64(r)*s, min(fw/2, fh/2))
	strokeW := 1.0
	if s >= chromeHiDPIStrokeThreshold {
		strokeW = math.Round(s)
	}
	x0, y0 := max(int(math.Floor(fx)), 0), max(int(math.Floor(fy)), 0)
	x1, y1 := min(int(math.Ceil(fx+fw)), c.pw), min(int(math.Ceil(fy+fh)), c.ph)
	if x0 >= x1 || y0 >= y1 {
		return
	}

	innerLimit := strokeW + 0.5
	lx, rx := fx+fr, fx+fw-fr
	ty, by := fy+fr, fy+fh-fr
	// Columns strictly inside the left/right vertical stroke bands (where edgeX <= -innerLimit).
	leftEnd := min(x1, max(x0, int(math.Ceil(fx+strokeW))))
	rightStart := max(leftEnd, min(x1, int(math.Floor(fx+fw-strokeW))))
	// Flat horizontal span bounds inside the top/bottom corner bands where dx == 0 and edgeX <= -innerLimit.
	flatX0 := max(leftEnd, min(x1, max(x0, int(math.Ceil(lx-0.5)))))
	flatX1 := max(flatX0, min(rightStart, min(x1, int(math.Floor(rx-0.5))+1)))

	blendStroke := func(px, py int, dist float64) {
		if dist >= 0.5 || dist <= -innerLimit {
			return
		}
		c.blendCoverage(px, py, col, min(clamp01(0.5-dist), clamp01(dist+innerLimit)))
	}

	bodyYMin := max(ty, fy+innerLimit)
	bodyYMax := min(by, fy+fh-innerLimit)
	for py := y0; py < y1; py++ {
		cy := float64(py) + 0.5
		if cy >= bodyYMin && cy <= bodyYMax {
			// Middle body band: skip interior completely, only stroke left/right vertical borders.
			for px := x0; px < leftEnd; px++ {
				cx := float64(px) + 0.5
				blendStroke(px, py, max(fx-cx, cx-(fx+fw)))
			}
			for px := rightStart; px < x1; px++ {
				cx := float64(px) + 0.5
				blendStroke(px, py, max(fx-cx, cx-(fx+fw)))
			}
			continue
		}

		// Top/bottom bands: SDF on left/right corner zones, constant-coverage span across flat center.
		for px := x0; px < flatX0; px++ {
			blendStroke(px, py, roundRectSDF(float64(px)+0.5, cy, fx, fy, fw, fh, fr))
		}
		if flatX0 < flatX1 {
			edgeY := max(fy-cy, cy-(fy+fh))
			if edgeY < 0.5 && edgeY > -innerLimit {
				c.fillSpanCoverage(py, flatX0, flatX1, col, min(clamp01(0.5-edgeY), clamp01(edgeY+innerLimit)))
			}
		}
		for px := flatX1; px < x1; px++ {
			blendStroke(px, py, roundRectSDF(float64(px)+0.5, cy, fx, fy, fw, fh, fr))
		}
	}
}

func (c *bgraCanvas) strokeFocusRing(x, y, w, h, r int, col color.NRGBA) {
	c.strokeRoundRect(x-2, y-2, w+4, h+4, r+1, col)
}

func (c *bgraCanvas) drawCircle(cx, cy, r float64, col color.NRGBA) {
	if col.A == 0 {
		return
	}
	s := c.scale
	fcx, fcy, fr := cx*s, cy*s, r*s
	outer := fr + 0.5
	outerSq := outer * outer
	inner := fr - 0.5
	innerSq := inner * inner
	x0, y0 := max(int(math.Floor(fcx-fr-1)), 0), max(int(math.Floor(fcy-fr-1)), 0)
	x1, y1 := min(int(math.Ceil(fcx+fr+1)), c.pw), min(int(math.Ceil(fcy+fr+1)), c.ph)
	for py := y0; py < y1; py++ {
		dy := float64(py) + 0.5 - fcy
		dy2 := dy * dy
		for px := x0; px < x1; px++ {
			dx := float64(px) + 0.5 - fcx
			d2 := dx*dx + dy2
			if d2 > outerSq {
				continue
			}
			if inner > 0 && d2 <= innerSq {
				c.blendPixel(px, py, col)
				continue
			}
			c.blendCoverage(px, py, col, clamp01(outer-math.Sqrt(d2)))
		}
	}
}

func (c *bgraCanvas) drawSegmentAA(x0, y0, x1, y1, thickness float64, col color.NRGBA) {
	if col.A == 0 {
		return
	}
	s := c.scale
	ax, ay, bx, by := x0*s, y0*s, x1*s, y1*s
	half := max(0.5, thickness*s/2.0)
	outer := half + 0.5
	outerSq := outer * outer
	minX, maxX := max(int(math.Floor(min(ax, bx)-half-1)), 0), min(int(math.Ceil(max(ax, bx)+half+1)), c.pw)
	minY, maxY := max(int(math.Floor(min(ay, by)-half-1)), 0), min(int(math.Ceil(max(ay, by)+half+1)), c.ph)
	dx, dy := bx-ax, by-ay
	lenSq := dx*dx + dy*dy
	for py := minY; py < maxY; py++ {
		fy := float64(py) + 0.5
		ry := fy - ay
		for px := minX; px < maxX; px++ {
			fx := float64(px) + 0.5
			rx := fx - ax
			t := 0.0
			if lenSq > 0 {
				t = clamp01((rx*dx + ry*dy) / lenSq)
			}
			ex, ey := rx-t*dx, ry-t*dy
			d2 := ex*ex + ey*ey
			if d2 <= outerSq {
				c.blendCoverage(px, py, col, clamp01(outer-math.Sqrt(d2)))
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
