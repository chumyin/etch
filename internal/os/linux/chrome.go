//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"

	gtfont "github.com/go-text/typesetting/font"
	gtot "github.com/go-text/typesetting/font/opentype"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"

	"github.com/ekesti/etch/internal/os/driver"
)

// chromeSurface handles pointer/keyboard input on lightweight wl_shm surfaces
// used by PopupMenu, ShowMessageBox, and hidden-titlebar controls.
type chromeSurface interface {
	onPointerMove(x, y float64)
	onPointerLeave()
	onPointerButton(btn int, pressed bool, x, y float64)
	onKey(key driver.Key, pressed bool)
}

// --- Pure-Go software canvas (premultiplied BGRA for WL_SHM_FORMAT_ARGB8888) ---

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
				t = ((fx-ax)*dx + (fy-ay)*dy) / lenSq
				t = math.Max(0, math.Min(1, t))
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

// --- Pure-Go vector font stack (go-text/typesetting + x/image/vector) ---
// Zero C/GTK/GLib/GIO/Pango dependencies; natively supports TTF, OTF, TTC,
// and CFF2 variable fonts (e.g. NotoSansCJK-VF.otf.ttc) via Fontconfig fallback.

type chromeFontSpec struct {
	path     string
	ttcIndex int
}

type cachedGlyph struct {
	mask  []byte
	w, h  int
	ox    int // pixel offset from pen X
	oy    int // pixel offset from baseline Y
	adv   float64
	empty bool
}

type glyphCacheKey struct {
	faceIdx int
	gid     gtfont.GID
	sizePx  int // rounded quarter-pixels (sizePx * 4)
}

type chromeFontStack struct {
	mu         sync.Mutex
	listed     bool
	candidates []chromeFontSpec
	nextIdx    int
	faces      []*gtfont.Face
	glyphCache map[glyphCacheKey]*cachedGlyph
}

var (
	chromeFonts   chromeFontStack
	glyphGammaLUT = func() [256]byte {
		var lut [256]byte
		for i := range 256 {
			lut[i] = uint8(math.Round(math.Pow(float64(i)/255.0, 0.82) * 255.0))
		}
		return lut
	}()
)

func (s *chromeFontStack) ensureCandidatesLocked() {
	if s.listed {
		return
	}
	s.listed = true
	s.glyphCache = make(map[glyphCacheKey]*cachedGlyph, 256)

	seen := make(map[chromeFontSpec]struct{})
	add := func(path string, idx int) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		spec := chromeFontSpec{path: path, ttcIndex: idx & 0xFFFF}
		if _, dup := seen[spec]; dup {
			return
		}
		seen[spec] = struct{}{}
		s.candidates = append(s.candidates, spec)
	}

	// Ask Fontconfig for the desktop's ordered sans-serif fallback list
	// (Latin primary + CJK/symbol fallbacks).
	for _, pat := range []string{"sans-serif", "sans-serif:lang=zh"} {
		out, err := exec.Command("fc-match", "-s", "-f", "%{file}\t%{index}\n", pat).Output()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(out), "\n") {
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 2)
			idx := 0
			if len(parts) == 2 {
				idx, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
			}
			add(parts[0], idx)
			if len(s.candidates) >= 24 {
				break
			}
		}
	}

	for _, fallback := range []string{
		"/usr/share/fonts/TTF/DejaVuSans.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
		"/usr/share/fonts/noto/NotoSans-Regular.ttf",
		"/usr/share/fonts/gnu-free/FreeSans.ttf",
	} {
		add(fallback, 0)
	}
}

func (s *chromeFontStack) loadNextFaceLocked() bool {
	for s.nextIdx < len(s.candidates) {
		spec := s.candidates[s.nextIdx]
		s.nextIdx++

		raw, err := os.ReadFile(spec.path)
		if err != nil || len(raw) < 4 {
			continue
		}
		r := bytes.NewReader(raw)
		var face *gtfont.Face
		if string(raw[:4]) == "ttcf" {
			faces, err := gtfont.ParseTTC(r)
			if err != nil || len(faces) == 0 {
				continue
			}
			idx := spec.ttcIndex
			if idx < 0 || idx >= len(faces) {
				idx = 0
			}
			face = faces[idx]
		} else {
			f, err := gtfont.ParseTTF(r)
			if err != nil || f == nil {
				continue
			}
			face = f
		}
		// Select Regular weight (400) on variable fonts (e.g. NotoSansCJK-VF).
		face.SetVariations([]gtfont.Variation{
			{Tag: gtot.NewTag('w', 'g', 'h', 't'), Value: 400},
		})
		s.faces = append(s.faces, face)
		return true
	}
	return false
}

func (s *chromeFontStack) lookupLocked(r rune) (faceIdx int, face *gtfont.Face, gid gtfont.GID, ok bool) {
	s.ensureCandidatesLocked()
	for i, f := range s.faces {
		if g, found := f.NominalGlyph(r); found && g != 0 {
			return i, f, g, true
		}
	}
	for s.loadNextFaceLocked() {
		i := len(s.faces) - 1
		f := s.faces[i]
		if g, found := f.NominalGlyph(r); found && g != 0 {
			return i, f, g, true
		}
	}
	if len(s.faces) > 0 {
		return 0, s.faces[0], 0, true
	}
	return -1, nil, 0, false
}

func (s *chromeFontStack) rasterizeLocked(faceIdx int, face *gtfont.Face, gid gtfont.GID, sizePx float64) *cachedGlyph {
	key := glyphCacheKey{
		faceIdx: faceIdx,
		gid:     gid,
		sizePx:  int(math.Round(sizePx * 4)),
	}
	if cg, hit := s.glyphCache[key]; hit {
		return cg
	}
	upem := float64(face.Upem())
	if upem <= 0 {
		upem = 1000
	}
	scale := sizePx / upem
	adv := float64(face.HorizontalAdvance(gid)) * scale
	cg := &cachedGlyph{adv: adv}

	outline, isOutline := face.GlyphData(gid).(gtfont.GlyphOutline)
	if !isOutline || len(outline.Segments) == 0 {
		cg.empty = true
		s.glyphCache[key] = cg
		return cg
	}

	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	trackPt := func(pt gtot.SegmentPoint) {
		x := float64(pt.X) * scale
		y := -float64(pt.Y) * scale
		if x < minX {
			minX = x
		}
		if x > maxX {
			maxX = x
		}
		if y < minY {
			minY = y
		}
		if y > maxY {
			maxY = y
		}
	}
	for _, seg := range outline.Segments {
		for _, pt := range seg.ArgsSlice() {
			trackPt(pt)
		}
	}
	if math.IsInf(minX, 1) || maxX <= minX || maxY <= minY {
		cg.empty = true
		s.glyphCache[key] = cg
		return cg
	}

	x0 := int(math.Floor(minX)) - 1
	y0 := int(math.Floor(minY)) - 1
	x1 := int(math.Ceil(maxX)) + 1
	y1 := int(math.Ceil(maxY)) + 1
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 || w > 512 || h > 512 {
		cg.empty = true
		s.glyphCache[key] = cg
		return cg
	}

	ras := vector.NewRasterizer(w, h)
	tx := func(x float32) float32 { return float32(float64(x)*scale) - float32(x0) }
	ty := func(y float32) float32 { return float32(-float64(y)*scale) - float32(y0) }
	hasContour := false
	for _, seg := range outline.Segments {
		switch seg.Op {
		case gtot.SegmentOpMoveTo:
			if hasContour {
				ras.ClosePath()
			}
			ras.MoveTo(tx(seg.Args[0].X), ty(seg.Args[0].Y))
			hasContour = true
		case gtot.SegmentOpLineTo:
			ras.LineTo(tx(seg.Args[0].X), ty(seg.Args[0].Y))
		case gtot.SegmentOpQuadTo:
			ras.QuadTo(
				tx(seg.Args[0].X), ty(seg.Args[0].Y),
				tx(seg.Args[1].X), ty(seg.Args[1].Y),
			)
		case gtot.SegmentOpCubeTo:
			ras.CubeTo(
				tx(seg.Args[0].X), ty(seg.Args[0].Y),
				tx(seg.Args[1].X), ty(seg.Args[1].Y),
				tx(seg.Args[2].X), ty(seg.Args[2].Y),
			)
		}
	}
	if hasContour {
		ras.ClosePath()
	}

	alphaImg := image.NewAlpha(image.Rect(0, 0, w, h))
	ras.Draw(alphaImg, alphaImg.Bounds(), image.Opaque, image.Point{})

	// Apply subtle stem-contrast curve (gamma 0.85) so thin strokes stay crisp.
	for i, v := range alphaImg.Pix {
		if v > 0 && v < 255 {
			alphaImg.Pix[i] = glyphGammaLUT[v]
		}
	}

	cg.mask = alphaImg.Pix
	cg.w = w
	cg.h = h
	cg.ox = x0
	cg.oy = y0
	if len(s.glyphCache) > 4096 {
		clear(s.glyphCache)
	}
	s.glyphCache[key] = cg
	return cg
}

func chromeFontSizeDIP(small bool) float64 {
	if small {
		return 11.5
	}
	return 13.0
}

func chromeLineHeightDIP(small bool) int {
	if small {
		return 18
	}
	return 20
}

func (s *chromeFontStack) measureLine(text string, sizeDIP float64) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if text == "" {
		return 0, true
	}
	var width float64
	for _, r := range text {
		fi, face, gid, ok := s.lookupLocked(r)
		if !ok || face == nil {
			return 0, false
		}
		_ = fi
		upem := float64(face.Upem())
		if upem <= 0 {
			upem = 1000
		}
		width += float64(face.HorizontalAdvance(gid)) * (sizeDIP / upem)
	}
	return int(math.Ceil(width)), true
}

func (s *chromeFontStack) drawLineAtBaseline(c *bgraCanvas, x int, baseY int, text string, sizeDIP float64, col color.NRGBA) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if text == "" {
		return true
	}
	scaleF := c.scale
	sizePx := sizeDIP * scaleF
	penX := float64(x) * scaleF

	for _, r := range text {
		fi, face, gid, ok := s.lookupLocked(r)
		if !ok || face == nil {
			return false
		}
		cg := s.rasterizeLocked(fi, face, gid, sizePx)
		if !cg.empty && len(cg.mask) > 0 {
			gx := int(math.Round(penX)) + cg.ox
			gy := baseY + cg.oy
			for py := range cg.h {
				rowOff := py * cg.w
				for px := range cg.w {
					cov := cg.mask[rowOff+px]
					if cov == 0 {
						continue
					}
					aa := col
					aa.A = uint8((uint32(col.A) * uint32(cov)) / 255)
					c.blendPixel(gx+px, gy+py, aa)
				}
			}
		}
		penX += cg.adv
	}
	return true
}

func (s *chromeFontStack) drawLine(c *bgraCanvas, x, y int, text string, sizeDIP float64, col color.NRGBA) bool {
	baseY := int(math.Round((float64(y) + sizeDIP*0.86) * c.scale))
	return s.drawLineAtBaseline(c, x, baseY, text, sizeDIP, col)
}

func (s *chromeFontStack) drawLineCentered(c *bgraCanvas, x int, centerY float64, text string, sizeDIP float64, col color.NRGBA) bool {
	// Optical center of both CJK ideographs (~+0.38em) and Latin capitals
	// (~+0.36em) sits ~0.365em above the baseline.
	baseY := int(math.Round((centerY + sizeDIP*0.365) * c.scale))
	return s.drawLineAtBaseline(c, x, baseY, text, sizeDIP, col)
}

// Adapter implementing image.Image / draw.Image so golang.org/x/image/font.Drawer
// draws onto bgraCanvas when no system TrueType/OpenType font is available.
type bgraDrawTarget struct{ c *bgraCanvas }

func (t bgraDrawTarget) ColorModel() color.Model { return color.RGBAModel }
func (t bgraDrawTarget) Bounds() image.Rectangle { return image.Rect(0, 0, t.c.pw, t.c.ph) }
func (t bgraDrawTarget) At(x, y int) color.Color {
	if x < 0 || y < 0 || x >= t.c.pw || y >= t.c.ph {
		return color.RGBA{}
	}
	off := (y*t.c.pw + x) * 4
	return color.RGBA{R: t.c.pix[off+2], G: t.c.pix[off+1], B: t.c.pix[off], A: t.c.pix[off+3]}
}
func (t bgraDrawTarget) Set(x, y int, col color.Color) {
	if x < 0 || y < 0 || x >= t.c.pw || y >= t.c.ph {
		return
	}
	r, g, b, a := col.RGBA()
	off := (y*t.c.pw + x) * 4
	t.c.pix[off] = byte(b >> 8)
	t.c.pix[off+1] = byte(g >> 8)
	t.c.pix[off+2] = byte(r >> 8)
	t.c.pix[off+3] = byte(a >> 8)
}

func chromeFace() font.Face {
	return basicfont.Face7x13
}

func wrapChromeLines(s string, maxWidth int, small bool) []string {
	if s == "" {
		return nil
	}
	sizeDIP := chromeFontSizeDIP(small)
	measure := func(line string) int {
		if w, ok := chromeFonts.measureLine(line, sizeDIP); ok {
			return w
		}
		return measureText(chromeFace(), line)
	}
	if maxWidth <= 0 {
		return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	}
	var lines []string
	for _, para := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if para == "" {
			lines = append(lines, "")
			continue
		}
		var cur string
		for _, r := range para {
			cand := cur + string(r)
			if cur != "" && measure(cand) > maxWidth {
				if idx := strings.LastIndexByte(cur, ' '); idx > 0 {
					lines = append(lines, strings.TrimRight(cur[:idx], " "))
					cur = strings.TrimLeft(cur[idx+1:], " ") + string(r)
				} else {
					lines = append(lines, cur)
					cur = string(r)
				}
			} else {
				cur = cand
			}
		}
		if cur != "" {
			lines = append(lines, cur)
		}
	}
	return lines
}

func measureChromeText(s string, maxWidth int, small bool) (w, h int) {
	if s == "" {
		return 0, 0
	}
	sizeDIP := chromeFontSizeDIP(small)
	lineH := chromeLineHeightDIP(small)
	lines := wrapChromeLines(s, maxWidth, small)
	maxW := 0
	for _, l := range lines {
		lw, ok := chromeFonts.measureLine(l, sizeDIP)
		if !ok {
			lw = measureText(chromeFace(), l)
		}
		if lw > maxW {
			maxW = lw
		}
	}
	if len(lines) <= 1 {
		return maxW, int(math.Ceil(sizeDIP * 1.15))
	}
	return maxW, len(lines) * lineH
}

func (c *bgraCanvas) drawChromeText(x, y, maxWidth int, s string, small bool, col color.NRGBA) {
	if s == "" {
		return
	}
	sizeDIP := chromeFontSizeDIP(small)
	lineH := chromeLineHeightDIP(small)
	lines := wrapChromeLines(s, maxWidth, small)
	cy := y
	for _, l := range lines {
		if !chromeFonts.drawLine(c, x, cy, l, sizeDIP, col) {
			c.drawText(chromeFace(), x, cy+13, l, col)
		}
		cy += lineH
	}
}

func (c *bgraCanvas) drawChromeTextCentered(x int, centerY float64, s string, small bool, col color.NRGBA) {
	if s == "" {
		return
	}
	sizeDIP := chromeFontSizeDIP(small)
	if !chromeFonts.drawLineCentered(c, x, centerY, s, sizeDIP, col) {
		c.drawText(chromeFace(), x, int(math.Round(centerY+4)), s, col)
	}
}

func (b *Backend) presentChromeSurface(surface, viewport uintptr, shm *shmSwapchain, c *bgraCanvas, opaque bool) {
	if viewport != 0 {
		// Map exact fractional physical pixel buffer (c.pw x c.ph) to logical
		// DIP size (c.w x c.h) so the Wayland compositor displays 1:1 native
		// pixels without bilinear resampling blur on 1.25x/1.5x/1.75x displays.
		b.wl.call(viewport, 2 /* set_destination */, int32Arg(int32(c.w)), int32Arg(int32(c.h)))
	} else if b.wl.proxyGetVersion(surface) >= 3 {
		sc := max(int32(math.Round(c.scale)), 1)
		b.wl.call(surface, 8 /* WL_SURFACE_SET_BUFFER_SCALE */, int32Arg(sc))
	}
	shm.present(b.wl, b.shm, surface, c.pix, c.pw*4, c.pw, c.ph, opaque, nil)
	b.wl.displayFlush(b.display)
}

func chromeScaleFor(b *Backend, parent *window) float64 {
	s := 1.0
	if parent != nil && parent.scale > 0 {
		s = parent.scale
	} else {
		for _, out := range b.outputs {
			if float64(out.scale) > s {
				s = float64(out.scale)
			}
		}
	}
	if b.viewporter == 0 {
		s = math.Ceil(s)
	}
	return math.Max(1.0, math.Min(s, 3.0))
}

func (b *Backend) runChromeLoop(done *bool) {
	for !*done && !b.loop.quit.Load() {
		if err := b.loop.step(b.wl, b.display); err != nil {
			break
		}
	}
}

func (b *Backend) destroyChrome(surface uintptr, cs chromeSurface, shm *shmSwapchain, proxies ...uintptr) {
	delete(b.chromeSurfaces, surface)
	if b.chromePointer == cs {
		b.chromePointer = nil
	}
	if b.chromeKeyboard == cs {
		b.chromeKeyboard = nil
	}
	shm.destroy(b.wl)
	for _, p := range proxies {
		if p != 0 {
			b.wl.marshalDestroy(p, 0)
		}
	}
	if surface != 0 {
		b.wl.marshalDestroy(surface, 0)
	}
	b.wl.displayFlush(b.display)
}

func measureText(face font.Face, s string) int {
	return font.MeasureString(face, s).Ceil()
}

func (c *bgraCanvas) drawText(face font.Face, x, baselineY int, s string, col color.NRGBA) {
	d := font.Drawer{
		Dst:  bgraDrawTarget{c},
		Src:  image.NewUniform(col),
		Face: face,
		Dot:  fixed.P(int(math.Round(float64(x)*c.scale)), int(math.Round(float64(baselineY)*c.scale))),
	}
	d.DrawString(s)
}

func wrapTextLines(face font.Face, text string, maxWidth int) []string {
	if text == "" {
		return nil
	}
	var lines []string
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if para == "" {
			lines = append(lines, "")
			continue
		}
		var cur string
		for _, r := range para {
			cand := cur + string(r)
			if maxWidth > 0 && cur != "" && measureText(face, cand) > maxWidth {
				if idx := strings.LastIndexByte(cur, ' '); idx > 0 {
					lines = append(lines, strings.TrimRight(cur[:idx], " "))
					cur = strings.TrimLeft(cur[idx+1:], " ") + string(r)
				} else {
					lines = append(lines, cur)
					cur = string(r)
				}
			} else {
				cur = cand
			}
		}
		if cur != "" {
			lines = append(lines, cur)
		}
	}
	return lines
}

// formatAccelerator converts Etch cross-platform accelerator tokens to Linux display labels.
func formatAccelerator(acc string) string {
	if acc == "" {
		return ""
	}
	parts := strings.Split(acc, "+")
	for i, part := range parts {
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "cmdorctrl", "commandorcontrol", "control", "ctrl":
			parts[i] = "Ctrl"
		case "cmd", "command", "super", "meta":
			parts[i] = "Super"
		case "option", "alt":
			parts[i] = "Alt"
		case "shift":
			parts[i] = "Shift"
		}
	}
	return strings.Join(parts, "+")
}

// --- Context PopupMenu (xdg_popup + wl_shm) ---

type popupMenuRow struct {
	item   *driver.MenuItem
	label  string
	accel  string
	hasSub bool
	y, h   int
	sep    bool
}

type popupMenu struct {
	b          *Backend
	parent     *window
	parentSurf uintptr // parent xdg_surface (main window or parent popup)
	parentMenu *popupMenu
	child      *popupMenu
	surface    uintptr
	viewport   uintptr
	xdgSurf    uintptr
	xdgPop     uintptr
	shm        *shmSwapchain

	rows       []popupMenuRow
	width      int
	height     int
	scale      float64
	hasChecks  bool
	hoverIdx   int
	openSubIdx int
	done       bool
	chosenID   int
	configured bool
	dark       bool
	rtl        bool
}

func (pm *popupMenu) rootMenu() *popupMenu {
	cur := pm
	for cur.parentMenu != nil {
		cur = cur.parentMenu
	}
	return cur
}

func (pm *popupMenu) deepest() *popupMenu {
	cur := pm.rootMenu()
	for cur.child != nil {
		cur = cur.child
	}
	return cur
}

func (b *Backend) showPopupMenu(m *driver.Menu, pw driver.Window, pos *driver.Point) {
	if m == nil || len(m.Items) == 0 || b.compositor == 0 || b.xdgWmBase == 0 || b.shm == 0 {
		return
	}
	parent, _ := pw.(*window)
	if parent == nil {
		parent = b.pointerFocus
	}
	if parent == nil {
		for _, w := range b.windows {
			if w.visible && !w.closed && w.xdgSurface != 0 {
				parent = w
				break
			}
		}
	}
	if parent == nil || parent.xdgSurface == 0 {
		return
	}

	if b.activePopup != nil {
		b.activePopup.abort()
		b.activePopup = nil
	}

	ax, ay := int(b.pointerX), int(b.pointerY)
	if pos != nil {
		ax, ay = pos.X, pos.Y
	}
	// xdg_positioner anchors are relative to parent xdg_surface window geometry,
	// which starts at y = -parent.csdHeight() when the CSD titlebar is active.
	ay += parent.csdHeight()
	parent.held.LiftAll(b.mods, parent.send)

	root := b.createPopupMenu(m.Items, m.RightToLeft, parent, parent.xdgSurface, nil, driver.Rect{X: ax, Y: ay, Width: 1, Height: 1}, true)
	if root == nil {
		return
	}

	prevPopup := b.activePopup
	b.activePopup = root
	b.runChromeLoop(&root.done)
	if b.activePopup == root {
		b.activePopup = prevPopup
	}
	chosen := root.chosenID
	root.destroy()

	if chosen != 0 {
		if !parent.closed && parent.h != nil {
			parent.h.MenuItemClicked(chosen)
		} else if b.h != nil {
			b.h.MenuItemClicked(chosen)
		}
	}
}

func (b *Backend) createPopupMenu(items []*driver.MenuItem, rtl bool, parent *window, parentXdgSurf uintptr, parentMenu *popupMenu, anchor driver.Rect, grab bool) *popupMenu {
	pm := &popupMenu{
		b:          b,
		parent:     parent,
		parentSurf: parentXdgSurf,
		parentMenu: parentMenu,
		shm:        newShmSwapchain(),
		scale:      chromeScaleFor(b, parent),
		hoverIdx:   -1,
		openSubIdx: -1,
		dark:       theme{b}.IsDark(),
		rtl:        rtl,
	}
	for _, it := range items {
		if it != nil && it.Visible && (it.Checked || it.Type == driver.MenuItemCheckbox || it.Type == driver.MenuItemRadio) {
			pm.hasChecks = true
			break
		}
	}
	textX := 14
	if pm.hasChecks {
		textX = 28
	}

	y := 6
	maxW := 150
	for _, it := range items {
		if it == nil || !it.Visible {
			continue
		}
		if it.Type == driver.MenuItemSeparator {
			pm.rows = append(pm.rows, popupMenuRow{item: it, y: y, h: 9, sep: true})
			y += 9
			continue
		}
		label := it.LabelWithSubtitleAndBadge()
		accel := formatAccelerator(it.Accelerator)
		hasSub := (it.Submenu != nil && len(it.Submenu.Items) > 0) || it.Type == driver.MenuItemSubmenu
		lw, _ := measureChromeText(label, 0, false)
		rowW := textX + lw + 18
		if accel != "" {
			aw, _ := measureChromeText(accel, 0, true)
			rowW += aw + 22
		} else if hasSub {
			rowW += 22
		}
		if rowW > maxW {
			maxW = rowW
		}
		pm.rows = append(pm.rows, popupMenuRow{
			item:   it,
			label:  label,
			accel:  accel,
			hasSub: hasSub,
			y:      y,
			h:      30,
		})
		y += 30
	}
	if len(pm.rows) == 0 {
		return nil
	}
	pm.width = min(maxW, 460)
	pm.height = y + 6

	wl := b.wl
	pm.surface = wl.create(b.compositor, 0 /* create_surface */, wl.ifaceSurface)
	if pm.surface == 0 {
		return nil
	}
	if b.viewporter != 0 {
		pm.viewport = wl.create(b.viewporter, 1 /* get_viewport */, wl.ifaceViewport, uint64(pm.surface))
	}
	b.chromeSurfaces[pm.surface] = pm

	pm.xdgSurf = wl.create(b.xdgWmBase, 2 /* get_xdg_surface */, wl.ifaceXdgSurface, uint64(pm.surface))
	wl.listen(pm.xdgSurf, func(op uint32, a []uint64) {
		if op == 0 && len(a) > 0 {
			wl.call(pm.xdgSurf, 4 /* ack_configure */, a[0])
			pm.configured = true
			pm.render()
		}
	})

	align := driver.AlignStart
	if rtl {
		align = driver.AlignEnd
	}
	side := driver.SideBottom
	gap := 0
	if !grab {
		side = driver.SideRight
		align = driver.AlignStart
		gap = 2
	}
	posObj := b.buildPositioner(driver.Flyout{
		Anchor: anchor,
		Side:   side,
		Align:  align,
		Gap:    gap,
	}, pm.width, pm.height)
	if !grab {
		// Submenus must flip cleanly to the opposite side of the parent menu
		// (FLIP_X) rather than sliding horizontally on top of the parent items.
		wl.call(posObj, 5 /* set_constraint_adjustment */, 0x0e /* SLIDE_Y | FLIP_X | FLIP_Y */)
	}
	pm.xdgPop = wl.create(pm.xdgSurf, 2 /* get_popup */, wl.ifaceXdgPopup, uint64(parentXdgSurf), uint64(posObj))
	wl.marshalDestroy(posObj, 0)
	if grab && b.seat != 0 && b.lastInputSerial != 0 {
		wl.call(pm.xdgPop, 1 /* grab */, uint64(b.seat), uint64(b.lastInputSerial))
	}
	wl.listen(pm.xdgPop, func(op uint32, _ []uint64) {
		if op == 1 { // popup_done
			if pm.parentMenu != nil {
				pm.parentMenu.closeChild()
			} else {
				pm.done = true
			}
		}
	})

	wl.commit(pm.surface)
	wl.displayFlush(b.display)
	return pm
}

func (pm *popupMenu) closeChild() {
	if pm.child == nil {
		pm.openSubIdx = -1
		return
	}
	child := pm.child
	pm.child = nil
	pm.openSubIdx = -1
	child.destroy()
}

func (pm *popupMenu) openSubmenu(rowIdx int, selectFirst bool) {
	if rowIdx < 0 || rowIdx >= len(pm.rows) {
		return
	}
	row := pm.rows[rowIdx]
	if !row.hasSub || row.item.Submenu == nil || len(row.item.Submenu.Items) == 0 || pm.xdgSurf == 0 {
		return
	}
	if pm.openSubIdx == rowIdx && pm.child != nil {
		if selectFirst {
			pm.child.selectFirst()
		}
		return
	}
	pm.closeChild()
	// Anchor spans the full width of the parent popup so SideRight places the
	// submenu outside the right edge, and FLIP_X cleanly flips it outside the
	// left edge when near the right side of the display.
	anchor := driver.Rect{X: 0, Y: row.y - 6, Width: pm.width, Height: row.h}
	child := pm.b.createPopupMenu(row.item.Submenu.Items, pm.rtl, pm.parent, pm.xdgSurf, pm, anchor, false)
	if child == nil {
		return
	}
	pm.child = child
	pm.openSubIdx = rowIdx
	if selectFirst {
		child.selectFirst()
	}
}

func (pm *popupMenu) selectFirst() {
	for i, row := range pm.rows {
		if !row.sep && row.item != nil && row.item.Enabled {
			pm.hoverIdx = i
			pm.render()
			return
		}
	}
}

func (pm *popupMenu) destroy() {
	// Wayland xdg_popup requires destroying child popups before their parent.
	pm.closeChild()
	if pm.surface == 0 {
		return
	}
	pm.b.destroyChrome(pm.surface, pm, pm.shm, pm.xdgPop, pm.xdgSurf, pm.viewport)
	pm.viewport = 0
	pm.xdgPop = 0
	pm.xdgSurf = 0
	pm.surface = 0
}

func (pm *popupMenu) abort() {
	root := pm.rootMenu()
	root.done = true
	root.chosenID = 0
	root.destroy()
}

func (pm *popupMenu) render() {
	if !pm.configured || pm.surface == 0 {
		return
	}
	pal := paletteFor(pm.dark)
	c := newBGRACanvasScaled(pm.width, pm.height, pm.scale)
	c.fillRoundRect(0, 0, pm.width, pm.height, 8, pal.bg)
	c.strokeRoundRect(0, 0, pm.width, pm.height, 8, pal.border)

	textX := 14
	if pm.hasChecks {
		textX = 28
	}
	for i, row := range pm.rows {
		if row.sep {
			c.fillHairlineH(10, row.y+4, pm.width-20, pal.separator)
			continue
		}
		if i == pm.hoverIdx && row.item.Enabled {
			c.fillRoundRect(4, row.y+1, pm.width-8, row.h-2, 5, pal.hover)
		}
		tc := pal.text
		if !row.item.Enabled {
			tc = pal.muted
		}
		cy := float64(row.y) + float64(row.h)/2.0
		if row.item.Checked {
			if row.item.Type == driver.MenuItemRadio {
				c.drawCircle(15, cy, 3.2, pal.accent)
			} else {
				c.drawCheckmark(15, cy, pal.accent)
			}
		}

		label := row.label
		if label == "" {
			label = row.item.Label
		}
		c.drawChromeTextCentered(textX, cy, label, false, tc)

		if row.accel != "" {
			aw, _ := measureChromeText(row.accel, 0, true)
			c.drawChromeTextCentered(pm.width-14-aw, cy, row.accel, true, pal.muted)
		} else if row.hasSub {
			c.drawSubmenuChevron(float64(pm.width-14), cy, pal.muted)
		}
	}

	pm.b.presentChromeSurface(pm.surface, pm.viewport, pm.shm, c, false)
}

func (pm *popupMenu) onPointerMove(_, y float64) {
	idx := -1
	yi := int(y)
	for i, row := range pm.rows {
		if !row.sep && yi >= row.y && yi < row.y+row.h {
			idx = i
			break
		}
	}
	if idx != pm.hoverIdx {
		pm.hoverIdx = idx
		pm.render()
	}
	if idx >= 0 && idx < len(pm.rows) && pm.rows[idx].item != nil && pm.rows[idx].item.Enabled && pm.rows[idx].hasSub {
		pm.openSubmenu(idx, false)
	} else if pm.child != nil {
		pm.closeChild()
	}
}

func (pm *popupMenu) onPointerLeave() {
	if pm.child != nil && pm.openSubIdx >= 0 {
		// Keep the submenu's parent row highlighted while the pointer moves
		// from the parent menu into the open submenu.
		if pm.hoverIdx != pm.openSubIdx {
			pm.hoverIdx = pm.openSubIdx
			pm.render()
		}
		return
	}
	if pm.hoverIdx != -1 {
		pm.hoverIdx = -1
		pm.render()
	}
}

func (pm *popupMenu) onPointerButton(btn int, pressed bool, _, y float64) {
	if btn != 0 || pressed {
		return
	}
	pm.onPointerMove(0, y)
	if pm.hoverIdx >= 0 && pm.hoverIdx < len(pm.rows) {
		row := pm.rows[pm.hoverIdx]
		if row.item != nil && row.item.Enabled {
			if row.hasSub && row.item.Submenu != nil && len(row.item.Submenu.Items) > 0 {
				pm.openSubmenu(pm.hoverIdx, false)
				return
			}
			root := pm.rootMenu()
			root.chosenID = row.item.ID
			root.done = true
		}
	}
}

func (pm *popupMenu) onKey(key driver.Key, pressed bool) {
	if !pressed {
		return
	}
	target := pm.deepest()
	switch key {
	case driver.KeyEscape:
		if target.parentMenu != nil {
			target.parentMenu.closeChild()
		} else {
			target.done = true
		}
	case driver.KeyLeft:
		if target.parentMenu != nil {
			target.parentMenu.closeChild()
		} else {
			target.done = true
		}
	case driver.KeyDown:
		for step := 1; step <= len(target.rows); step++ {
			next := (target.hoverIdx + step) % len(target.rows)
			if !target.rows[next].sep && target.rows[next].item.Enabled {
				target.hoverIdx = next
				target.render()
				return
			}
		}
	case driver.KeyUp:
		for step := 1; step <= len(target.rows); step++ {
			next := (target.hoverIdx - step + len(target.rows)) % len(target.rows)
			if !target.rows[next].sep && target.rows[next].item.Enabled {
				target.hoverIdx = next
				target.render()
				return
			}
		}
	case driver.KeyRight:
		if target.hoverIdx >= 0 && target.hoverIdx < len(target.rows) && target.rows[target.hoverIdx].item.Enabled && target.rows[target.hoverIdx].hasSub {
			target.openSubmenu(target.hoverIdx, true)
		}
	case driver.KeyEnter, driver.KeySpace:
		if target.hoverIdx >= 0 && target.hoverIdx < len(target.rows) && target.rows[target.hoverIdx].item.Enabled {
			if target.rows[target.hoverIdx].hasSub && target.rows[target.hoverIdx].item.Submenu != nil && len(target.rows[target.hoverIdx].item.Submenu.Items) > 0 {
				target.openSubmenu(target.hoverIdx, true)
				return
			}
			root := target.rootMenu()
			root.chosenID = target.rows[target.hoverIdx].item.ID
			root.done = true
		}
	}
}

// --- Modal MessageBox (xdg_toplevel + wl_shm) ---

type msgBoxButton struct {
	idx         int
	label       string
	x, y, w, h  int
	isDefault   bool
	destructive bool
}

type messageBox struct {
	b          *Backend
	opts       *driver.MessageBoxOptions
	surface    uintptr
	viewport   uintptr
	xdgSurf    uintptr
	xdgTop     uintptr
	decoration uintptr
	shm        *shmSwapchain

	width      int
	height     int
	scale      float64
	msgText    string
	msgH       int
	detailText string
	detailH    int
	buttons    []msgBoxButton
	hoverBtn   int
	checkRect  image.Rectangle
	checked    bool
	configured bool
	done       bool
	response   int
	dark       bool
}

func (b *Backend) showMessageBox(parent driver.Window, opts *driver.MessageBoxOptions, cb func(driver.MessageBoxResult, error)) {
	if opts == nil {
		cb(driver.MessageBoxResult{}, nil)
		return
	}
	if b.compositor == 0 || b.xdgWmBase == 0 || b.shm == 0 {
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, driver.ErrUnsupported)
		return
	}

	buttons := opts.Buttons
	if len(buttons) == 0 {
		buttons = []string{"OK"}
	}
	pw, _ := parent.(*window)
	mb := &messageBox{
		b:        b,
		opts:     opts,
		shm:      newShmSwapchain(),
		width:    440,
		height:   180,
		scale:    chromeScaleFor(b, pw),
		hoverBtn: -1,
		checked:  opts.CheckboxChecked,
		response: opts.CancelID,
		dark:     theme{b}.IsDark(),
	}

	// Ensure dialog is wide enough to hold all buttons without overflowing left.
	btnWidths := make([]int, len(buttons))
	totalBtnW := 48
	for i, lbl := range buttons {
		tw, _ := measureChromeText(lbl, 0, false)
		btnWidths[i] = max(tw+30, 80)
		totalBtnW += btnWidths[i]
		if i > 0 {
			totalBtnW += 10
		}
	}
	mb.width = max(mb.width, totalBtnW)

	msg := opts.Message
	if msg == "" {
		msg = opts.Title
	}
	textMaxW := mb.width - 48
	mb.msgText = msg
	_, mb.msgH = measureChromeText(msg, textMaxW, false)
	mb.msgH = max(mb.msgH, 20)

	mb.detailText = opts.Detail
	if mb.detailText != "" {
		_, mb.detailH = measureChromeText(mb.detailText, textMaxW, true)
	}

	contentH := 24 + mb.msgH
	if mb.detailH > 0 {
		contentH += 10 + mb.detailH
	}
	if opts.CheckboxLabel != "" {
		contentH += 36
	}
	mb.height = max(148, contentH+70)

	// Layout buttons right-aligned along bottom bar.
	bx := mb.width - 20
	by := mb.height - 48
	for i := len(buttons) - 1; i >= 0; i-- {
		bw := btnWidths[i]
		bx -= bw
		mb.buttons = append(mb.buttons, msgBoxButton{
			idx:         i,
			label:       buttons[i],
			x:           bx,
			y:           by,
			w:           bw,
			h:           32,
			isDefault:   i == opts.DefaultID,
			destructive: slices.Contains(opts.DestructiveIDs, i),
		})
		bx -= 10
	}
	if opts.CheckboxLabel != "" {
		mb.checkRect = image.Rect(24, by-34, mb.width-24, by-10)
	}

	wl := b.wl
	mb.surface = wl.create(b.compositor, 0 /* create_surface */, wl.ifaceSurface)
	if mb.surface == 0 {
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, errWayland("message box surface failed"))
		return
	}
	if b.viewporter != 0 {
		mb.viewport = wl.create(b.viewporter, 1 /* get_viewport */, wl.ifaceViewport, uint64(mb.surface))
	}
	b.chromeSurfaces[mb.surface] = mb

	mb.xdgSurf = wl.create(b.xdgWmBase, 2 /* get_xdg_surface */, wl.ifaceXdgSurface, uint64(mb.surface))
	wl.listen(mb.xdgSurf, func(op uint32, a []uint64) {
		if op == 0 && len(a) > 0 {
			wl.call(mb.xdgSurf, 4 /* ack_configure */, a[0])
			mb.configured = true
			mb.render()
		}
	})

	mb.xdgTop = wl.create(mb.xdgSurf, 1 /* get_toplevel */, wl.ifaceXdgToplevel)
	title := opts.Title
	if title == "" {
		title = b.appName
	}
	wl.marshalStr(mb.xdgTop, 2 /* set_title */, title)
	wl.call(mb.xdgTop, 8 /* set_min_size */, int32Arg(int32(mb.width)), int32Arg(int32(mb.height)))
	wl.call(mb.xdgTop, 7 /* set_max_size */, int32Arg(int32(mb.width)), int32Arg(int32(mb.height)))
	if pw != nil && pw.xdgToplevel != 0 {
		wl.call(mb.xdgTop, 1 /* set_parent */, uint64(pw.xdgToplevel))
	}
	if b.decorationMgr != 0 {
		mb.decoration = wl.create(b.decorationMgr, 1 /* get_toplevel_decoration */, wl.ifaceXdgToplevelDecoration, uint64(mb.xdgTop))
		wl.call(mb.decoration, 1 /* set_mode */, xdgDecorationServerSide)
	}
	wl.listen(mb.xdgTop, func(op uint32, _ []uint64) {
		if op == 1 { // close
			mb.response = opts.CancelID
			mb.done = true
		}
	})

	wl.commit(mb.surface)
	wl.displayFlush(b.display)

	b.runChromeLoop(&mb.done)
	b.destroyChrome(mb.surface, mb, mb.shm, mb.decoration, mb.xdgTop, mb.xdgSurf, mb.viewport)

	cb(driver.MessageBoxResult{
		Response:        mb.response,
		CheckboxChecked: mb.checked,
	}, nil)
}

func (mb *messageBox) render() {
	if !mb.configured || mb.surface == 0 {
		return
	}
	pal := paletteFor(mb.dark)
	c := newBGRACanvasScaled(mb.width, mb.height, mb.scale)
	c.fillRect(0, 0, mb.width, mb.height, pal.bg)

	textMaxW := mb.width - 48
	y := 24
	if mb.msgText != "" {
		c.drawChromeText(24, y, textMaxW, mb.msgText, false, pal.text)
		y += mb.msgH
	}
	if mb.detailText != "" {
		y += 10
		c.drawChromeText(24, y, textMaxW, mb.detailText, true, pal.muted)
	}
	if mb.opts.CheckboxLabel != "" {
		bx, by := mb.checkRect.Min.X, mb.checkRect.Min.Y+4
		if mb.checked {
			c.fillRoundRect(bx, by, 16, 16, 4, pal.accent)
			c.drawCheckmark(float64(bx+8), float64(by+8), pal.accentText)
		} else {
			c.fillRoundRect(bx, by, 16, 16, 4, pal.surface)
			c.strokeRoundRect(bx, by, 16, 16, 4, pal.border)
		}
		c.drawChromeTextCentered(bx+24, float64(by)+8.0, mb.opts.CheckboxLabel, true, pal.text)
	}

	for i, btn := range mb.buttons {
		bg := pal.surface
		fg := pal.text
		switch {
		case btn.destructive:
			bg = pal.destructive
			fg = pal.accentText
		case btn.isDefault:
			bg = pal.accent
			fg = pal.accentText
		case i == mb.hoverBtn:
			bg = pal.hover
		}
		c.fillRoundRect(btn.x, btn.y, btn.w, btn.h, 6, bg)
		if !btn.isDefault && !btn.destructive {
			c.strokeRoundRect(btn.x, btn.y, btn.w, btn.h, 6, pal.border)
		}
		tw, _ := measureChromeText(btn.label, 0, false)
		c.drawChromeTextCentered(btn.x+(btn.w-tw)/2, float64(btn.y)+float64(btn.h)/2.0, btn.label, false, fg)
	}

	mb.b.presentChromeSurface(mb.surface, mb.viewport, mb.shm, c, true)
}

func (mb *messageBox) onPointerMove(x, y float64) {
	xi, yi := int(x), int(y)
	hover := -1
	for i, btn := range mb.buttons {
		if xi >= btn.x && xi < btn.x+btn.w && yi >= btn.y && yi < btn.y+btn.h {
			hover = i
			break
		}
	}
	if hover != mb.hoverBtn {
		mb.hoverBtn = hover
		mb.render()
	}
}

func (mb *messageBox) onPointerLeave() {
	if mb.hoverBtn != -1 {
		mb.hoverBtn = -1
		mb.render()
	}
}

func (mb *messageBox) onPointerButton(btn int, pressed bool, x, y float64) {
	if btn != 0 || pressed {
		return
	}
	xi, yi := int(x), int(y)
	if mb.opts.CheckboxLabel != "" && image.Pt(xi, yi).In(mb.checkRect) {
		mb.checked = !mb.checked
		mb.render()
		return
	}
	for _, b := range mb.buttons {
		if xi >= b.x && xi < b.x+b.w && yi >= b.y && yi < b.y+b.h {
			mb.response = b.idx
			mb.done = true
			return
		}
	}
}

func (mb *messageBox) onKey(key driver.Key, pressed bool) {
	if !pressed {
		return
	}
	switch key {
	case driver.KeyEscape:
		mb.response = mb.opts.CancelID
		mb.done = true
	case driver.KeyEnter:
		if mb.opts.DefaultID >= 0 && mb.opts.DefaultID < len(mb.buttons) {
			mb.response = mb.opts.DefaultID
		} else {
			mb.response = 0
		}
		mb.done = true
	case driver.KeySpace:
		if mb.opts.CheckboxLabel != "" {
			mb.checked = !mb.checked
			mb.render()
		}
	}
}

// --- Hidden TitleBar Window Controls Overlay (wl_subsurface) ---

func isTilingDesktop() bool {
	d := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP") + ":" + os.Getenv("XDG_SESSION_DESKTOP"))
	for _, wm := range []string{"niri", "hyprland", "sway", "river", "i3", "bspwm", "dwm", "awesome"} {
		if strings.Contains(d, wm) {
			return true
		}
	}
	return false
}

type windowButtonsOverlay struct {
	w           *window
	surface     uintptr
	viewport    uintptr
	subsurface  uintptr
	shm         *shmSwapchain
	buttons     []string
	leading     bool
	width       int
	height      int
	hoverIdx    int
	themeSource string
}

func resolveWindowButtons(b *Backend) (buttons []string, leading bool) {
	lead, trail := b.WindowButtons()
	switch {
	case len(trail) > 0:
		return trail, false
	case len(lead) > 0:
		return lead, true
	default:
		return nil, false
	}
}

func (w *window) initTitleBarControls() {
	if w.opts == nil || w.opts.HideWindowButtons || w.opts.Frameless || w.opts.Flyout != nil || w.opts.Panel {
		return
	}
	if w.opts.TitleBarStyle != "hidden" && w.opts.TitleBarStyle != "hiddenInset" {
		return
	}
	if isTilingDesktop() || w.b.subcompositor == 0 || w.b.shm == 0 {
		return
	}
	btns, isLeading := resolveWindowButtons(w.b)
	if len(btns) == 0 {
		return
	}

	h := w.opts.TitleBarHeight
	if h <= 0 {
		h = 34
	}
	const btnStep = 30
	bw := len(btns)*btnStep + 12

	wl := w.b.wl
	surf := wl.create(w.b.compositor, 0 /* create_surface */, wl.ifaceSurface)
	if surf == 0 {
		return
	}
	sub := wl.create(w.b.subcompositor, 1 /* get_subsurface */, wl.ifaceSubsurface, uint64(surf), uint64(w.surface))
	if sub == 0 {
		wl.marshalDestroy(surf, 0)
		return
	}
	wl.call(sub, 5 /* set_desync */)

	var vp uintptr
	if w.b.viewporter != 0 {
		vp = wl.create(w.b.viewporter, 1 /* get_viewport */, wl.ifaceViewport, uint64(surf))
	}
	ov := &windowButtonsOverlay{
		w:          w,
		surface:    surf,
		viewport:   vp,
		subsurface: sub,
		shm:        newShmSwapchain(),
		buttons:    btns,
		leading:    isLeading,
		width:      bw,
		height:     h,
		hoverIdx:   -1,
	}
	w.controls = ov
	w.b.chromeSurfaces[surf] = ov
	ov.reposition()
	ov.render()
}

func (ov *windowButtonsOverlay) reposition() {
	if ov == nil || ov.subsurface == 0 {
		return
	}
	x := 0
	if !ov.leading {
		x = max(ov.w.width-ov.width, 0)
	}
	ov.w.b.wl.call(ov.subsurface, 1 /* set_position */, int32Arg(int32(x)), 0)
}

func (ov *windowButtonsOverlay) setVisible(visible bool) {
	if ov == nil || ov.surface == 0 {
		return
	}
	if visible {
		ov.render()
		return
	}
	ov.w.b.wl.unmap(ov.w.b.display, ov.surface)
}

func (ov *windowButtonsOverlay) reloadLayout() {
	if ov == nil || ov.w == nil {
		return
	}
	ov.buttons, ov.leading = resolveWindowButtons(ov.w.b)
	if len(ov.buttons) == 0 {
		ov.width = 0
		ov.hoverIdx = -1
		ov.setVisible(false)
		return
	}
	ov.width = len(ov.buttons)*30 + 12
	ov.hoverIdx = -1
	ov.reposition()
	ov.render()
}

func (ov *windowButtonsOverlay) buttonEnabled(kind string) bool {
	if ov == nil || ov.w == nil {
		return false
	}
	switch kind {
	case "minimize":
		return ov.w.minimizable
	case "maximize":
		return ov.w.maximizable && ov.w.resizable
	case "close":
		return ov.w.closable
	default:
		return false
	}
}

func (ov *windowButtonsOverlay) render() {
	if ov == nil || ov.surface == 0 || ov.w.fullscreen || len(ov.buttons) == 0 {
		return
	}
	dark := theme{ov.w.b}.IsDark()
	switch ov.themeSource {
	case "light":
		dark = false
	case "dark":
		dark = true
	}
	pal := paletteFor(dark)
	c := newBGRACanvasScaled(ov.width, ov.height, chromeScaleFor(ov.w.b, ov.w))
	cy := float64(ov.height) / 2.0
	for i, kind := range ov.buttons {
		cx := float64(6 + i*30 + 15)
		enabled := ov.buttonEnabled(kind)
		if enabled && i == ov.hoverIdx {
			bg := pal.hover
			if kind == "close" {
				bg = pal.destructive
			}
			c.drawCircle(cx, cy, 11, bg)
		}
		ic := pal.text
		if !enabled {
			ic = pal.muted
		} else if i == ov.hoverIdx && kind == "close" {
			ic = pal.accentText
		}
		ix, iy := int(cx), int(cy)
		switch kind {
		case "minimize":
			c.fillRect(ix-4, iy+1, 9, 1, ic)
		case "maximize":
			c.strokeRoundRect(ix-4, iy-4, 9, 9, 1, ic)
		case "close":
			c.drawLine(ix-4, iy-4, ix+4, iy+4, ic)
			c.drawLine(ix+4, iy-4, ix-4, iy+4, ic)
		}
	}
	ov.w.b.presentChromeSurface(ov.surface, ov.viewport, ov.shm, c, false)
}

func (ov *windowButtonsOverlay) destroy() {
	if ov == nil {
		return
	}
	ov.w.b.destroyChrome(ov.surface, ov, ov.shm, ov.subsurface, ov.viewport)
	ov.viewport = 0
	ov.subsurface = 0
	ov.surface = 0
}

func (ov *windowButtonsOverlay) buttonAt(x float64) int {
	if x < 6 {
		return -1
	}
	idx := int(x-6) / 30
	if idx < 0 || idx >= len(ov.buttons) {
		return -1
	}
	return idx
}

func (ov *windowButtonsOverlay) onPointerMove(x, _ float64) {
	idx := ov.buttonAt(x)
	if idx >= 0 && !ov.buttonEnabled(ov.buttons[idx]) {
		idx = -1
	}
	if idx != ov.hoverIdx {
		ov.hoverIdx = idx
		ov.render()
	}
}

func (ov *windowButtonsOverlay) onPointerLeave() {
	if ov.hoverIdx != -1 {
		ov.hoverIdx = -1
		ov.render()
	}
}

func (ov *windowButtonsOverlay) onPointerButton(btn int, pressed bool, x, _ float64) {
	if btn != 0 || pressed {
		return
	}
	idx := ov.buttonAt(x)
	if idx < 0 || !ov.buttonEnabled(ov.buttons[idx]) {
		return
	}
	switch ov.buttons[idx] {
	case "minimize":
		ov.w.Minimize()
	case "maximize":
		if ov.w.maximized {
			ov.w.Unmaximize()
		} else {
			ov.w.Maximize()
		}
	case "close":
		if ov.w.h == nil || ov.w.h.ShouldClose() {
			ov.w.Close()
		}
	}
}

func (*windowButtonsOverlay) onKey(driver.Key, bool) {}

// --- Fallback Client-Side Decoration (CSD) TitleBar (wl_subsurface) ---
// Shown for TitleBarDefault windows when the compositor requests client-side
// decorations (zxdg_toplevel_decoration_v1.configure(client_side), e.g. Niri
// without prefer-no-csd) or does not advertise zxdg_decoration_manager_v1
// (e.g. GNOME/Mutter). Positioned directly above the main content surface at
// (0, -csdTitleBarHeight) with xdg_surface.set_window_geometry covering both.

const csdTitleBarHeight = 34

type csdTitleBar struct {
	w          *window
	surface    uintptr
	viewport   uintptr
	subsurface uintptr
	shm        *shmSwapchain

	leading     []string
	trailing    []string
	width       int
	height      int
	visible     bool
	hoverKind   string
	lastClickNS int64
	lastClickX  float64
	lastClickY  float64
}

func resolveCSDButtons(b *Backend) (leading, trailing []string) {
	start, end := b.portal.ButtonLayout()
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		var out []string
		for _, tok := range strings.Split(s, ",") {
			switch strings.TrimSpace(tok) {
			case "minimize", "maximize", "close":
				out = append(out, strings.TrimSpace(tok))
			}
		}
		return out
	}
	leading = split(start)
	trailing = split(end)
	if len(leading) == 0 && len(trailing) == 0 {
		trailing = []string{"minimize", "maximize", "close"}
	}
	return leading, trailing
}

func (w *window) syncCSD() {
	if w.closed || w.surface == 0 || w.xdgSurface == 0 || w.xdgToplevel == 0 {
		return
	}
	wl := w.b.wl
	if !w.wantsCSD() || !w.visible {
		if w.csdBar != nil {
			w.csdBar.setVisible(false)
		}
		wl.call(w.xdgSurface, 3, /* set_window_geometry */
			0, 0, int32Arg(int32(max(w.width, 1))), int32Arg(int32(max(w.height, 1))),
		)
		return
	}
	if w.b.subcompositor == 0 || w.b.shm == 0 {
		return
	}
	if w.csdBar == nil {
		surf := wl.create(w.b.compositor, 0 /* create_surface */, wl.ifaceSurface)
		if surf == 0 {
			return
		}
		sub := wl.create(w.b.subcompositor, 1 /* get_subsurface */, wl.ifaceSubsurface, uint64(surf), uint64(w.surface))
		if sub == 0 {
			wl.marshalDestroy(surf, 0)
			return
		}
		wl.call(sub, 5 /* set_desync */)
		var vp uintptr
		if w.b.viewporter != 0 {
			vp = wl.create(w.b.viewporter, 1 /* get_viewport */, wl.ifaceViewport, uint64(surf))
		}
		lead, trail := resolveCSDButtons(w.b)
		bar := &csdTitleBar{
			w:          w,
			surface:    surf,
			viewport:   vp,
			subsurface: sub,
			shm:        newShmSwapchain(),
			leading:    lead,
			trailing:   trail,
			height:     csdTitleBarHeight,
		}
		w.csdBar = bar
		w.b.chromeSurfaces[surf] = bar
	}
	bar := w.csdBar
	bar.width = max(w.width, 1)
	bar.visible = true
	wl.call(bar.subsurface, 1 /* set_position */, 0, int32Arg(-int32(bar.height)))
	wl.call(w.xdgSurface, 3, /* set_window_geometry */
		0,
		int32Arg(-int32(bar.height)),
		int32Arg(int32(bar.width)),
		int32Arg(int32(max(w.height, 1)+bar.height)),
	)
	bar.render()
}

func (bar *csdTitleBar) setVisible(visible bool) {
	if bar == nil || bar.surface == 0 {
		return
	}
	if visible == bar.visible {
		return
	}
	bar.visible = visible
	if visible {
		bar.render()
		return
	}
	bar.hoverKind = ""
	bar.w.b.wl.unmap(bar.w.b.display, bar.surface)
}

func (bar *csdTitleBar) reloadLayout() {
	if bar == nil || bar.w == nil {
		return
	}
	bar.leading, bar.trailing = resolveCSDButtons(bar.w.b)
	bar.hoverKind = ""
	bar.render()
}

func (bar *csdTitleBar) buttonEnabled(kind string) bool {
	if bar == nil || bar.w == nil {
		return false
	}
	switch kind {
	case "minimize":
		return bar.w.minimizable
	case "maximize":
		return bar.w.maximizable && bar.w.resizable
	case "close":
		return bar.w.closable
	default:
		return false
	}
}

type csdButtonRect struct {
	kind string
	cx   float64
	x0   float64
	x1   float64
}

func (bar *csdTitleBar) buttonRects() []csdButtonRect {
	const step = 30.0
	const pad = 8.0
	var out []csdButtonRect
	for i, kind := range bar.leading {
		x0 := pad + float64(i)*step
		out = append(out, csdButtonRect{kind: kind, cx: x0 + step/2, x0: x0, x1: x0 + step})
	}
	n := len(bar.trailing)
	startX := float64(bar.width) - pad - float64(n)*step
	for i, kind := range bar.trailing {
		x0 := startX + float64(i)*step
		out = append(out, csdButtonRect{kind: kind, cx: x0 + step/2, x0: x0, x1: x0 + step})
	}
	return out
}

func (bar *csdTitleBar) buttonAt(x, y float64) string {
	if y < 0 || y >= float64(bar.height) {
		return ""
	}
	for _, b := range bar.buttonRects() {
		if x >= b.x0 && x < b.x1 {
			return b.kind
		}
	}
	return ""
}

func (bar *csdTitleBar) render() {
	if bar == nil || !bar.visible || bar.surface == 0 || bar.width <= 0 || bar.height <= 0 {
		return
	}
	pal := paletteFor(theme{bar.w.b}.IsDark())
	c := newBGRACanvasScaled(bar.width, bar.height, chromeScaleFor(bar.w.b, bar.w))
	bg := pal.surface
	if !bar.w.focused {
		bg = pal.bg
	}
	bg.A = 255
	c.fillRect(0, 0, bar.width, bar.height, bg)
	c.fillHairlineH(0, bar.height-1, bar.width, pal.separator)

	cy := float64(bar.height) / 2.0
	for _, b := range bar.buttonRects() {
		enabled := bar.buttonEnabled(b.kind)
		hovered := enabled && b.kind == bar.hoverKind
		if hovered {
			hbg := pal.hover
			if b.kind == "close" {
				hbg = pal.destructive
			}
			c.drawCircle(b.cx, cy, 11, hbg)
		}
		ic := pal.text
		if !enabled || !bar.w.focused {
			ic = pal.muted
		}
		if hovered && b.kind == "close" {
			ic = pal.accentText
		}
		ix, iy := int(math.Round(b.cx)), int(math.Round(cy))
		switch b.kind {
		case "minimize":
			c.fillRect(ix-4, iy+1, 9, 1, ic)
		case "maximize":
			c.strokeRoundRect(ix-4, iy-4, 9, 9, 1, ic)
		case "close":
			c.drawLine(ix-4, iy-4, ix+4, iy+4, ic)
			c.drawLine(ix+4, iy-4, ix-4, iy+4, ic)
		}
	}

	title := bar.w.title
	if title == "" {
		title = bar.w.b.appName
	}
	if title != "" {
		leftMargin := 14 + len(bar.leading)*30
		rightMargin := 14 + len(bar.trailing)*30
		avail := bar.width - leftMargin - rightMargin
		if avail > 20 {
			tw, _ := measureChromeText(title, 0, false)
			tx := (bar.width - tw) / 2
			if tx < leftMargin {
				tx = leftMargin
			}
			if tx+tw > bar.width-rightMargin {
				// Truncate title cleanly with ellipsis so it never collides with buttons.
				runes := []rune(title)
				for len(runes) > 1 {
					runes = runes[:len(runes)-1]
					cand := string(runes) + "…"
					cw, _ := measureChromeText(cand, 0, false)
					if cw <= avail {
						title = cand
						tx = leftMargin
						break
					}
				}
			}
			tc := pal.text
			if !bar.w.focused {
				tc = pal.muted
			}
			c.drawChromeTextCentered(tx, cy, title, false, tc)
		}
	}

	bar.w.b.presentChromeSurface(bar.surface, bar.viewport, bar.shm, c, true)
}

func (bar *csdTitleBar) destroy() {
	if bar == nil {
		return
	}
	bar.visible = false
	bar.w.b.destroyChrome(bar.surface, bar, bar.shm, bar.subsurface, bar.viewport)
	bar.viewport = 0
	bar.subsurface = 0
	bar.surface = 0
}

func (bar *csdTitleBar) onPointerMove(x, y float64) {
	kind := bar.buttonAt(x, y)
	if kind != "" && !bar.buttonEnabled(kind) {
		kind = ""
	}
	if kind != bar.hoverKind {
		bar.hoverKind = kind
		bar.render()
	}
}

func (bar *csdTitleBar) onPointerLeave() {
	if bar.hoverKind != "" {
		bar.hoverKind = ""
		bar.render()
	}
}

func (bar *csdTitleBar) onPointerButton(btn int, pressed bool, x, y float64) {
	if bar.w == nil || bar.w.closed || bar.w.xdgToplevel == 0 {
		return
	}
	// Right-click (Etch button 1) opens native compositor window menu.
	if btn == 1 && pressed && bar.w.b.seat != 0 && bar.w.b.lastButtonSerial != 0 {
		bar.w.b.wl.call(bar.w.xdgToplevel, 4, /* show_window_menu */
			uint64(bar.w.b.seat),
			uint64(bar.w.b.lastButtonSerial),
			int32Arg(int32(x)),
			int32Arg(int32(y)-int32(bar.height)),
		)
		bar.w.b.wl.displayFlush(bar.w.b.display)
		return
	}
	if btn != 0 {
		return
	}
	kind := bar.buttonAt(x, y)
	if kind == "" {
		if pressed {
			now := int64(driver.MonotonicNow())
			if now-bar.lastClickNS < 400_000_000 && math.Abs(x-bar.lastClickX) < 6 && math.Abs(y-bar.lastClickY) < 6 {
				bar.lastClickNS = 0
				if bar.w.maximizable && bar.w.resizable {
					if bar.w.maximized {
						bar.w.Unmaximize()
					} else {
						bar.w.Maximize()
					}
				}
				return
			}
			bar.lastClickNS = now
			bar.lastClickX = x
			bar.lastClickY = y
			if bar.w.movable && bar.w.b.seat != 0 && bar.w.b.lastButtonSerial != 0 {
				bar.w.b.wl.call(bar.w.xdgToplevel, 5, /* move */
					uint64(bar.w.b.seat),
					uint64(bar.w.b.lastButtonSerial),
				)
				bar.w.b.wl.displayFlush(bar.w.b.display)
			}
		}
		return
	}
	if pressed || !bar.buttonEnabled(kind) {
		return
	}
	switch kind {
	case "minimize":
		bar.w.Minimize()
	case "maximize":
		if bar.w.maximized {
			bar.w.Unmaximize()
		} else {
			bar.w.Maximize()
		}
	case "close":
		if bar.w.h == nil || bar.w.h.ShouldClose() {
			bar.w.Close()
		}
	}
}

func (*csdTitleBar) onKey(driver.Key, bool) {}
