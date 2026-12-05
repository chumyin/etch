//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"unicode"

	gtfont "github.com/go-text/typesetting/font"
	gtot "github.com/go-text/typesetting/font/opentype"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Pure-Go vector font stack (go-text/typesetting + x/image/vector).
// Zero C/GTK/GLib/GIO/Pango dependencies; natively supports TTF, OTF, TTC,
// and CFF2 variable fonts (e.g. NotoSansCJK-VF.otf.ttc) via Fontconfig fallback.
const (
	chromeFontSizeBody    = 13.0
	chromeFontSizeSmall   = 11.5
	chromeLineHeightBody  = 20
	chromeLineHeightSmall = 18

	// Baseline positioning ratios relative to font size (em).
	// Optical center of both CJK ideographs (~+0.38em) and Latin capitals
	// (~+0.36em) sits ~0.365em above the baseline.
	chromeBaselineTopRatio    = 0.86
	chromeBaselineCenterRatio = 0.365
	chromeSingleLineHeightEm  = 1.15

	// Stem-contrast gamma darkening applied to antialiased vector glyph masks.
	chromeGlyphGamma = 0.82

	chromeGlyphCacheInit    = 256
	chromeGlyphCacheLimit   = 4096
	chromeMaxGlyphDim       = 512
	chromeMaxFontCandidates = 24
	chromeDefaultUpem       = 1000.0
	chromeVarWeightRegular  = 400
	chromeQuarterPxScale    = 4.0
)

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
	sizeQPx int // rounded quarter-pixels (sizePx * 4)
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
			lut[i] = uint8(math.Round(math.Pow(float64(i)/255.0, chromeGlyphGamma) * 255.0))
		}
		return lut
	}()
)

func (s *chromeFontStack) ensureCandidatesLocked() {
	if s.listed {
		return
	}
	s.listed = true
	s.glyphCache = make(map[glyphCacheKey]*cachedGlyph, chromeGlyphCacheInit)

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
			if len(s.candidates) >= chromeMaxFontCandidates {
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
			loaders, err := gtot.NewLoaders(r)
			if err != nil || len(loaders) == 0 {
				continue
			}
			idx := spec.ttcIndex
			if idx < 0 || idx >= len(loaders) {
				idx = 0
			}
			fontObj, err := gtfont.NewFont(loaders[idx])
			if err != nil || fontObj == nil {
				continue
			}
			face = gtfont.NewFace(fontObj)
		} else {
			f, err := gtfont.ParseTTF(r)
			if err != nil || f == nil {
				continue
			}
			face = f
		}
		face.SetVariations([]gtfont.Variation{
			{Tag: gtot.NewTag('w', 'g', 'h', 't'), Value: chromeVarWeightRegular},
		})
		s.faces = append(s.faces, face)
		return true
	}
	return false
}

func hasVectorOutline(f *gtfont.Face, g gtfont.GID, r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	_, isOutline := f.GlyphData(g).(gtfont.GlyphOutline)
	return isOutline
}

func (s *chromeFontStack) lookupLocked(r rune) (faceIdx int, face *gtfont.Face, gid gtfont.GID, ok bool) {
	s.ensureCandidatesLocked()
	fallbackIdx := -1
	var fallbackFace *gtfont.Face
	var fallbackGID gtfont.GID

	check := func(i int, f *gtfont.Face) (gtfont.GID, bool) {
		g, found := f.NominalGlyph(r)
		if !found || g == 0 {
			return 0, false
		}
		if hasVectorOutline(f, g, r) {
			return g, true
		}
		if fallbackFace == nil {
			fallbackIdx, fallbackFace, fallbackGID = i, f, g
		}
		return 0, false
	}

	for i, f := range s.faces {
		if g, hit := check(i, f); hit {
			return i, f, g, true
		}
	}
	for s.loadNextFaceLocked() {
		i := len(s.faces) - 1
		f := s.faces[i]
		if g, hit := check(i, f); hit {
			return i, f, g, true
		}
	}
	if fallbackFace != nil {
		return fallbackIdx, fallbackFace, fallbackGID, true
	}
	if len(s.faces) > 0 {
		return 0, s.faces[0], 0, true
	}
	return -1, nil, 0, false
}

func faceUpem(face *gtfont.Face) float64 {
	if u := float64(face.Upem()); u > 0 {
		return u
	}
	return chromeDefaultUpem
}

func (s *chromeFontStack) rasterizeLocked(faceIdx int, face *gtfont.Face, gid gtfont.GID, sizePx float64) *cachedGlyph {
	key := glyphCacheKey{
		faceIdx: faceIdx,
		gid:     gid,
		sizeQPx: int(math.Round(sizePx * chromeQuarterPxScale)),
	}
	if cg, hit := s.glyphCache[key]; hit {
		return cg
	}
	scale := sizePx / faceUpem(face)
	cg := &cachedGlyph{adv: float64(face.HorizontalAdvance(gid)) * scale}

	outline, isOutline := face.GlyphData(gid).(gtfont.GlyphOutline)
	if !isOutline || len(outline.Segments) == 0 {
		cg.empty = true
		s.glyphCache[key] = cg
		return cg
	}

	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, seg := range outline.Segments {
		for _, pt := range seg.ArgsSlice() {
			x := float64(pt.X) * scale
			y := -float64(pt.Y) * scale
			minX, maxX = min(minX, x), max(maxX, x)
			minY, maxY = min(minY, y), max(maxY, y)
		}
	}
	if math.IsInf(minX, 1) || maxX <= minX || maxY <= minY {
		cg.empty = true
		s.glyphCache[key] = cg
		return cg
	}

	x0, y0 := int(math.Floor(minX))-1, int(math.Floor(minY))-1
	x1, y1 := int(math.Ceil(maxX))+1, int(math.Ceil(maxY))+1
	w, h := x1-x0, y1-y0
	if w <= 0 || h <= 0 || w > chromeMaxGlyphDim || h > chromeMaxGlyphDim {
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
	for i, v := range alphaImg.Pix {
		if v > 0 && v < 255 {
			alphaImg.Pix[i] = glyphGammaLUT[v]
		}
	}

	cg.mask = alphaImg.Pix
	cg.w, cg.h = w, h
	cg.ox, cg.oy = x0, y0
	if len(s.glyphCache) > chromeGlyphCacheLimit {
		clear(s.glyphCache)
	}
	s.glyphCache[key] = cg
	return cg
}

func chromeFontSizeDIP(small bool) float64 {
	if small {
		return chromeFontSizeSmall
	}
	return chromeFontSizeBody
}

func chromeLineHeightDIP(small bool) int {
	if small {
		return chromeLineHeightSmall
	}
	return chromeLineHeightBody
}

func (s *chromeFontStack) measureLine(text string, sizeDIP float64) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if text == "" {
		return 0, true
	}
	var width float64
	for _, r := range text {
		_, face, gid, ok := s.lookupLocked(r)
		if !ok || face == nil {
			return 0, false
		}
		width += float64(face.HorizontalAdvance(gid)) * (sizeDIP / faceUpem(face))
	}
	return int(math.Ceil(width)), true
}

func (s *chromeFontStack) drawLineAtBaseline(c *bgraCanvas, x, baseY int, text string, sizeDIP float64, col color.NRGBA) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if text == "" {
		return true
	}
	sizePx := sizeDIP * c.scale
	penX := float64(x) * c.scale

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
	baseY := int(math.Round((float64(y) + sizeDIP*chromeBaselineTopRatio) * c.scale))
	return s.drawLineAtBaseline(c, x, baseY, text, sizeDIP, col)
}

func (s *chromeFontStack) drawLineCentered(c *bgraCanvas, x int, centerY float64, text string, sizeDIP float64, col color.NRGBA) bool {
	baseY := int(math.Round((centerY + sizeDIP*chromeBaselineCenterRatio) * c.scale))
	return s.drawLineAtBaseline(c, x, baseY, text, sizeDIP, col)
}

// Adapter implementing draw.Image so golang.org/x/image/font.Drawer draws onto
// bgraCanvas when no system TrueType/OpenType font is available.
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

func chromeFace() font.Face { return basicfont.Face7x13 }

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

func measureChromeLine(s string, small bool) int {
	if w, ok := chromeFonts.measureLine(s, chromeFontSizeDIP(small)); ok {
		return w
	}
	return measureText(chromeFace(), s)
}

// wrapLines breaks text on newlines and wraps paragraphs greedily at word
// boundaries (falling back to rune boundaries for CJK/unbroken runs).
func wrapLines(text string, maxWidth int, measure func(string) int) []string {
	if text == "" {
		return nil
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if maxWidth <= 0 {
		return strings.Split(normalized, "\n")
	}
	var lines []string
	for _, para := range strings.Split(normalized, "\n") {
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

func wrapChromeLines(s string, maxWidth int, small bool) []string {
	return wrapLines(s, maxWidth, func(line string) int {
		return measureChromeLine(line, small)
	})
}

func measureChromeText(s string, maxWidth int, small bool) (w, h int) {
	if s == "" {
		return 0, 0
	}
	lines := wrapChromeLines(s, maxWidth, small)
	maxW := 0
	for _, l := range lines {
		maxW = max(maxW, measureChromeLine(l, small))
	}
	if len(lines) <= 1 {
		return maxW, int(math.Ceil(chromeFontSizeDIP(small) * chromeSingleLineHeightEm))
	}
	return maxW, len(lines) * chromeLineHeightDIP(small)
}

// truncateChromeText trims s with a trailing ellipsis so it fits within maxWidth DIP.
func truncateChromeText(s string, maxWidth int, small bool) string {
	if measureChromeLine(s, small) <= maxWidth {
		return s
	}
	runes := []rune(s)
	lo, hi := 1, len(runes)-1
	best := "…"
	for lo <= hi {
		mid := (lo + hi) / 2
		cand := string(runes[:mid]) + "…"
		if measureChromeLine(cand, small) <= maxWidth {
			best = cand
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}

func (c *bgraCanvas) drawChromeText(x, y, maxWidth int, s string, small bool, col color.NRGBA) {
	if s == "" {
		return
	}
	sizeDIP := chromeFontSizeDIP(small)
	lineH := chromeLineHeightDIP(small)
	cy := y
	for _, l := range wrapChromeLines(s, maxWidth, small) {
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
	if !chromeFonts.drawLineCentered(c, x, centerY, s, chromeFontSizeDIP(small), col) {
		c.drawText(chromeFace(), x, int(math.Round(centerY+4)), s, col)
	}
}
