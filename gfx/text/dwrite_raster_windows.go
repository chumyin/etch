//go:build windows && (amd64 || arm64)

package text

import (
	"math"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/text/width"
)

// settings reads the system's settings for text once: the rendering
// parameters DirectWrite makes of them (gamma, contrast, ClearType level,
// pixel geometry) and how the system smooths fonts.
func (e *dwrite) settings() {
	if e.settingsRead {
		return
	}
	e.settingsRead = true
	e.clearLevel = 1
	if failed(call(e.factory, factoryCreateRenderingParams, uintptr(unsafe.Pointer(&e.params)))) {
		e.params = 0
		return
	}
	gamma := dwParamsGetGamma(e.params)
	contrast := dwParamsGetEnhancedContrast(e.params)
	gray := contrast
	if p1 := queryInterface(e.params, &iidIDWriteRendParams1); p1 != 0 {
		gray = dwParams1GetGrayscaleEnhancedContrast(p1)
		release(p1)
	}
	e.clearLevel = dwParamsGetClearTypeLevel(e.params)
	geometry := call(e.params, paramsGetPixelGeometry)
	e.text = textParams{GammaRatios: gammaRatios(gamma), Contrast: gray, SubpixelContrast: contrast}
	e.bgr = geometry == pixelGeometryBGR
	var smooth int32
	var kind uint32
	procSystemParams.Call(spiGetFontSmoothing, 0, uintptr(unsafe.Pointer(&smooth)), 0)
	procSystemParams.Call(spiGetFontSmoothingType, 0, uintptr(unsafe.Pointer(&kind)), 0)
	e.aliased = smooth == 0 || call(e.params, paramsGetRenderingMode) == renderingModeAliased
	e.clearType = !e.aliased && kind == feFontSmoothingClearType && geometry != pixelGeometryFlat
}

func (e *dwrite) textParams() (textParams, bool) {
	e.settings()
	if e.aliased {
		return textParams{}, false
	}
	return e.text, e.clearType
}

// mode returns the rendering mode and grid fitting DirectWrite recommends
// for a font at scale pixels per DIP, as Direct2D draws it with: from
// Windows 10, with natural symmetric rendering downsampled at high
// resolutions (IDWriteFontFace3).
func (e *dwrite) mode(f *Font, scale float32) (mode, gridFit uintptr) {
	if e.aliased {
		return renderingModeAliased, gridFitModeDefault
	}
	mode, gridFit = renderingModeNaturalSymmetric, gridFitModeDefault
	face := uintptr(0)
	isFace3 := false
	if e.factory3 != 0 {
		face = queryInterface(f.native, &iidIDWriteFontFace3)
		isFace3 = face != 0
	}
	if face == 0 {
		face = queryInterface(f.native, &iidIDWriteFontFace2)
	}
	if face == 0 {
		return mode, gridFit
	}
	defer release(face)
	var m, g uint32
	var hr uintptr
	if isFace3 {
		hr = dwFace3GetRecMode(face, f.Size, 96*scale, 96*scale, 0, 0, outlineThresholdAntialiased, measuringModeNatural, e.params, &m, &g)
	} else {
		hr = dwFace2GetRecMode(face, f.Size, 96*scale, 96*scale, 0, 0, outlineThresholdAntialiased, measuringModeNatural, e.params, &m, &g)
	}
	if failed(hr) || m == 0 {
		return mode, gridFit
	}
	// Glyph run analyses draw no outlines, which large text recommends.
	if m == renderingModeOutline {
		m = renderingModeNaturalSymmetric
	}
	return uintptr(m), uintptr(g)
}

// positions are those DirectWrite rasterizes glyphs at in their rendering
// mode, the nearest to the pen: six a pixel for ClearType, eight in
// natural, four in natural symmetric and two in downsampled rendering, and
// whole pixels in aliased and GDI rendering.
func (e *dwrite) positions(f *Font, scale float32, subpixel bool) (int, bool) {
	e.settings()
	mode, _ := e.mode(f, scale)
	switch {
	case mode == renderingModeAliased || mode == renderingModeGDIClassic || mode == renderingModeGDINatural:
		return 1, true
	case subpixel && e.clearType:
		return 6, true
	case mode == renderingModeNatural:
		return 8, true
	case mode == renderingModeDownsampled:
		return 2, true
	}
	return 4, true
}

// decorate places underlines and strikethroughs as Direct2D draws a text
// layout's, run by run along their advances: an underline at its font's
// offset, rounded to whole pixels, from the baseline DirectWrite snaps, a
// strikethrough at its offset from the baseline as laid out, both as thick
// as the font says, with their edges where Direct2D's eight samples across
// and down a pixel put them.
func (e *dwrite) decorate(r decoRange) []Stroke {
	s := r.scale
	base := r.baseline() * s
	var out []Stroke
	r.runs(func(f *Font, i, j int) {
		x0, x1 := r.span(i, j)
		var top, thick float32
		if r.d == Underline {
			top = float32(math.Round(float64(base))) + float32(math.Round(float64(-f.underlineTop*s)))
			thick = f.underlineThick * s
		} else {
			top = base - f.strikeTop*s
			thick = f.strikeThick * s
		}
		out = append(out, Stroke{X0: eighths((r.x + x0) * s), X1: eighths((r.x + x1) * s), Top: eighths(top), Bottom: eighths(top + thick)})
	})
	return out
}

// eighths moves an edge to where Direct2D's coverage puts it: rasterizing
// with eight samples across and down each pixel, at (k+0.5)/8.
func eighths(v float32) float32 { return float32(math.Ceil(float64(v)*8-0.5)) / 8 }

// baseline is the nearest whole pixel, where DirectWrite snaps baselines.
func (e *dwrite) baseline(y float32) float32 { return float32(math.Round(float64(y))) }

func (e *dwrite) glyph(f *Font, id uint32, scale, dx float32, _ glyphShade, subpixel bool) bitmap {
	e.settings()
	index := uint16(id)
	var advance float32
	run := dwGlyphRun{fontFace: f.native, fontEmSize: f.Size * scale, glyphCount: 1, glyphIndices: &index, glyphAdvances: &advance}
	if shifts, ok := f.data.(*cellShifts); ok {
		shifts.mu.RLock()
		shift := shifts.m[id]
		shifts.mu.RUnlock()
		dx += shift * scale
	}
	if f.color {
		if b, ok := e.colorGlyph(&run, dx); ok {
			return b
		}
	}
	mode, gridFit := e.mode(f, scale)
	subpixel = subpixel && e.clearType
	a, r, ok := e.analyzeAs(&run, dx, 0, mode, gridFit, subpixel)
	if !ok {
		return bitmap{}
	}
	defer release(a)
	w, h := int(r.right-r.left), int(r.bottom-r.top)
	if subpixel {
		pix := e.subpixels(a, r)
		if pix == nil {
			return bitmap{}
		}
		return bitmap{left: int(r.left), top: int(r.top), w: w, h: h, pix: pix, subpixel: true}
	}
	alpha := e.alpha(a, r)
	if alpha == nil {
		return bitmap{}
	}
	return bitmap{left: int(r.left), top: int(r.top), w: w, h: h, pix: alpha}
}

func (e *dwrite) concurrentRaster() bool { return true }

// join: Direct2D draws the glyphs of a run from its glyph cache, each in
// turn.
func (e *dwrite) join() bool { return false }

// subpixels returns the ClearType coverage of an analyzed run's pixels in
// r, red, green, blue and their mean for each, at the system's ClearType
// level: none (0) is the mean of the three.
func (e *dwrite) subpixels(a uintptr, r dwRect) []byte {
	w, h := int(r.right-r.left), int(r.bottom-r.top)
	n := 3 * w * h
	if cap(e.scratch) < n {
		e.scratch = make([]byte, n)
	}
	buf := e.scratch[:n]
	if failed(call(a, glyphsCreateAlphaTexture, textureClearType3x1, uintptr(unsafe.Pointer(&r)), uintptr(unsafe.Pointer(&buf[0])), uintptr(n))) {
		return nil
	}
	out := make([]byte, 4*w*h)
	level := min(max(e.clearLevel, 0), 1)
	for i := range w * h {
		c0, c1, c2 := buf[3*i], buf[3*i+1], buf[3*i+2]
		if e.bgr {
			c0, c2 = c2, c0
		}
		mean := (float32(c0) + float32(c1) + float32(c2)) / 3
		out[4*i+0] = uint8(mean + (float32(c0)-mean)*level + 0.5)
		out[4*i+1] = uint8(mean + (float32(c1)-mean)*level + 0.5)
		out[4*i+2] = uint8(mean + (float32(c2)-mean)*level + 0.5)
		out[4*i+3] = uint8(mean + 0.5)
	}
	return out
}

// isThin reports whether a face is of a family whose strokes are too thin
// for antialiasing, which Direct2D gives more contrast: those Windows
// Terminal lists, digitized from typewriters' typeballs.
func (e *dwrite) isThin(face uintptr) bool {
	t, ok := e.thin[face]
	if ok {
		return t
	}
	var font, fam, strs uintptr
	if !failed(call(e.system, collectionGetFontFromFace, face, uintptr(unsafe.Pointer(&font)))) {
		if !failed(call(font, fontGetFontFamily, uintptr(unsafe.Pointer(&fam)))) {
			if !failed(call(fam, familyGetFamilyNames, uintptr(unsafe.Pointer(&strs)))) {
				switch englishName(strs) {
				case "Courier New", "Fixed Miriam Transparent", "Miriam Fixed", "Rod", "Rod Transparent", "Simplified Arabic Fixed":
					t = true
				}
				release(strs)
			}
			release(fam)
		}
		release(font)
	}
	if len(e.thin) >= 1024 {
		clear(e.thin)
	}
	e.thin[face] = t
	return t
}

// emojiCluster reports whether a cluster of code units drawn with a color
// font is an emoji, drawn in color, or text, drawn in the text's color, as
// UTS #51 presents it and Core Text and Ghostty draw it: a variation
// selector says which, else the default presentation of its first
// character. Characters with emoji presentation are the regional
// indicators, flags in pairs, and some East Asian Wide ones: UAX #11 gives
// them all W, and a symbol presented as text, such as ⏺, is narrow.
// DirectWrite's fallback picks Segoe UI Emoji for either.
func emojiCluster(u16 []uint16) bool {
	for _, c := range u16 {
		switch c {
		case 0xFE0E:
			return false
		case 0xFE0F:
			return true
		}
	}
	r := rune(u16[0])
	if utf16.IsSurrogate(r) && len(u16) > 1 {
		r = utf16.DecodeRune(r, rune(u16[1]))
	}
	return r >= 0x1F1E6 && r <= 0x1F1FF || width.LookupRune(r).Kind() == width.EastAsianWide
}

// wantsEmojiPresentation reports whether a cluster drawn by a monochrome
// fallback font (such as Segoe UI Symbol or a CJK font on zh-CN Windows)
// should be promoted to Segoe UI Emoji per UTS #51 Emoji_Presentation=Yes
// or an explicit U+FE0F variation selector, while never promoting CJK
// ideographs/kana/hangul or text-presentation symbols.
func wantsEmojiPresentation(u16 []uint16) bool {
	if len(u16) == 0 {
		return false
	}
	hasVS16 := false
	for _, c := range u16 {
		switch c {
		case 0xFE0E:
			return false
		case 0xFE0F:
			hasVS16 = true
		}
	}
	r := rune(u16[0])
	if utf16.IsSurrogate(r) && len(u16) > 1 {
		r = utf16.DecodeRune(r, rune(u16[1]))
	}
	if hasVS16 {
		return true
	}
	if r < 0x231A {
		return false
	}
	if r >= 0x1F000 && r <= 0x1FAFF {
		return r >= 0x1F1E6 && r <= 0x1F1FF || width.LookupRune(r).Kind() == width.EastAsianWide
	}
	// UTS #51 BMP Emoji_Presentation=Yes codepoints (never matches CJK U+3000..U+FFFF).
	switch {
	case r == 0x231A || r == 0x231B || (r >= 0x23E9 && r <= 0x23EC) || r == 0x23F0 || r == 0x23F3:
		return true
	case r == 0x25FD || r == 0x25FE:
		return true
	case r == 0x2614 || r == 0x2615 || (r >= 0x2648 && r <= 0x2653) || r == 0x267F || r == 0x2693 ||
		r == 0x26A1 || r == 0x26AA || r == 0x26AB || r == 0x26BD || r == 0x26BE || r == 0x26C4 || r == 0x26C5 ||
		r == 0x26CE || r == 0x26D4 || r == 0x26EA || r == 0x26F2 || r == 0x26F3 || r == 0x26F5 || r == 0x26FA || r == 0x26FD:
		return true
	case r == 0x2705 || r == 0x270A || r == 0x270B || r == 0x2728 || r == 0x274C || r == 0x274E ||
		(r >= 0x2753 && r <= 0x2755) || r == 0x2757 || (r >= 0x2795 && r <= 0x2797) || r == 0x27B0 || r == 0x27BF:
		return true
	case r == 0x2B1B || r == 0x2B1C || r == 0x2B50 || r == 0x2B55:
		return true
	}
	return false
}

// emojiGlyph promotes a monochrome fallback glyph of an Emoji_Presentation=Yes
// cluster (for example U+2B50 when DirectWrite falls back to Segoe UI Symbol
// or a CJK font) to Segoe UI Emoji's color glyph.
func (e *dwrite) emojiGlyph(r dwRun, c []uint16, fallbackFont *Font, id uint32, adv float32) (*Font, uint32, float32) {
	if !e.hasSystem("Segoe UI Emoji") {
		return fallbackFont, id, adv
	}
	ch := uint32(c[0])
	if utf16.IsSurrogate(rune(ch)) && len(c) > 1 {
		ch = uint32(utf16.DecodeRune(rune(ch), rune(c[1])))
	}
	ef := e.font(Style{Family: "Segoe UI Emoji", Size: r.size})
	if ef == nil || !ef.color {
		return fallbackFont, id, adv
	}
	var eid uint16
	call(ef.native, faceGetGlyphIndices, uintptr(unsafe.Pointer(&ch)), 1, uintptr(unsafe.Pointer(&eid)))
	if eid == 0 {
		return fallbackFont, id, adv
	}
	var gm dwGlyphMetrics
	var fm dwFontMetrics
	call(ef.native, faceGetMetrics, uintptr(unsafe.Pointer(&fm)))
	if !failed(call(ef.native, faceGetDesignGlyphMetrics, uintptr(unsafe.Pointer(&eid)), 1, uintptr(unsafe.Pointer(&gm)), 0)) {
		if w := float32(gm.advanceWidth) * r.size / float32(max(fm.designUnitsPerEm, 1)); w > adv {
			adv = w
		}
	}
	return ef, uint32(eid), adv
}

// textGlyph returns the font and glyph that draw glyph id of a run of a
// color font, of a cluster c presented as text (emojiCluster), alone when
// it is the cluster's only glyph: Segoe UI Symbol's glyph of the cluster's
// character, as Windows has that monochrome font for most symbols Segoe UI
// Emoji draws in color, else id's outline in monochrome. The glyph keeps
// the advance the run laid it out with, cell, and Segoe UI Symbol's,
// narrower, draws in the middle of it (cellShifts).
func (e *dwrite) textGlyph(r dwRun, c []uint16, id uint32, cell float32, alone bool) (*Font, uint32) {
	if alone && e.hasSystem("Segoe UI Symbol") {
		ch := uint32(c[0])
		if utf16.IsSurrogate(rune(ch)) && len(c) > 1 {
			ch = uint32(utf16.DecodeRune(rune(ch), rune(c[1])))
		}
		var sid uint16
		if sf := e.font(Style{Family: "Segoe UI Symbol", Size: r.size}); sf != nil {
			call(sf.native, faceGetGlyphIndices, uintptr(unsafe.Pointer(&ch)), 1, uintptr(unsafe.Pointer(&sid)))
			if sid != 0 {
				f := e.fontOf(sf.native, r.size, false, true)
				shifts := f.data.(*cellShifts)
				shifts.mu.RLock()
				_, ok := shifts.m[uint32(sid)]
				shifts.mu.RUnlock()
				if !ok {
					var gm dwGlyphMetrics
					var fm dwFontMetrics
					call(f.native, faceGetMetrics, uintptr(unsafe.Pointer(&fm)))
					shift := float32(0)
					if !failed(call(f.native, faceGetDesignGlyphMetrics, uintptr(unsafe.Pointer(&sid)), 1, uintptr(unsafe.Pointer(&gm)), 0)) {
						w := float32(gm.advanceWidth) * r.size / float32(max(fm.designUnitsPerEm, 1))
						shift = max(cell-w, 0) / 2
					}
					shifts.mu.Lock()
					if _, exists := shifts.m[uint32(sid)]; !exists {
						shifts.m[uint32(sid)] = shift
					}
					shifts.mu.Unlock()
				}
				return f, uint32(sid)
			}
		}
	}
	return e.fontOf(r.face, r.size, true, false), id
}

// isColor reports whether a font face has color glyphs.
func isColor(face uintptr) bool {
	f2 := queryInterface(face, &iidIDWriteFontFace2)
	if f2 == 0 {
		return false
	}
	defer release(f2)
	return call(f2, face2IsColorFont) != 0
}

// analyze returns the grayscale glyph run analysis of a run drawn at
// (x, y), in natural symmetric rendering, and the bounds of its pixels.
func (e *dwrite) analyze(run *dwGlyphRun, x, y float32) (uintptr, dwRect, bool) {
	mode := uintptr(renderingModeNaturalSymmetric)
	if e.aliased {
		mode = renderingModeAliased
	}
	return e.analyzeAs(run, x, y, mode, gridFitModeDefault, false)
}

// analyzeAs returns the glyph run analysis of a run drawn at (x, y) in a
// rendering mode and grid fitting, with ClearType if clearType, and the
// bounds of its pixels.
func (e *dwrite) analyzeAs(run *dwGlyphRun, x, y float32, mode, gridFit uintptr, clearType bool) (uintptr, dwRect, bool) {
	var a uintptr
	var hr uintptr
	if e.factory2 != 0 {
		antialias := uintptr(antialiasModeGrayscale)
		if clearType {
			antialias = antialiasModeClearType
		}
		// IDWriteFactory3 takes the rendering modes of Windows 10 too.
		if e.factory3 != 0 {
			hr = dwFactory3CreateGlyphRunAnalysis(e.factory3, run, 0, mode, measuringModeNatural, gridFit, antialias, x, y, &a)
		} else {
			hr = dwFactory2CreateGlyphRunAnalysis(e.factory2, run, 0, mode, measuringModeNatural, gridFit, antialias, x, y, &a)
		}
	} else {
		hr = dwCreateGlyphRunAnalysis(e.factory, run, 1, 0, mode, measuringModeNatural, x, y, &a)
	}
	if failed(hr) || a == 0 {
		return 0, dwRect{}, false
	}
	var r dwRect
	if failed(call(a, glyphsGetAlphaTextureBound, e.texture(mode, clearType), uintptr(unsafe.Pointer(&r)))) || r.right <= r.left || r.bottom <= r.top {
		release(a)
		return 0, dwRect{}, false
	}
	return a, r, true
}

// texture returns the kind of texture a glyph run analysis gives: aliased
// in aliased rendering, ClearType's three values a pixel for ClearType,
// and otherwise, with IDWriteFactory2, grayscale coverage. Without it
// analyses give ClearType only, which alpha averages.
func (e *dwrite) texture(mode uintptr, clearType bool) uintptr {
	if mode == renderingModeAliased || e.factory2 != 0 && !clearType {
		return textureAliased1x1
	}
	return textureClearType3x1
}

// alpha returns the coverage of an analyzed run's pixels in r.
func (e *dwrite) alpha(a uintptr, r dwRect) []byte {
	w, h := int(r.right-r.left), int(r.bottom-r.top)
	out := make([]byte, w*h)
	if e.factory2 != 0 || e.aliased {
		if failed(call(a, glyphsCreateAlphaTexture, textureAliased1x1, uintptr(unsafe.Pointer(&r)), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)))) {
			return nil
		}
		return out
	}
	n := 3 * w * h
	if cap(e.scratch) < n {
		e.scratch = make([]byte, n)
	}
	buf := e.scratch[:n]
	if failed(call(a, glyphsCreateAlphaTexture, textureClearType3x1, uintptr(unsafe.Pointer(&r)), uintptr(unsafe.Pointer(&buf[0])), uintptr(n))) {
		return nil
	}
	for i := range out {
		out[i] = uint8((uint16(buf[3*i]) + uint16(buf[3*i+1]) + uint16(buf[3*i+2]) + 1) / 3)
	}
	return out
}

// colorGlyph draws a glyph of a color font layer by layer, or reports
// that it has no color.
func (e *dwrite) colorGlyph(run *dwGlyphRun, dx float32) (bitmap, bool) {
	if e.factory2 == 0 {
		return bitmap{}, false
	}
	var layers uintptr
	hr := dwTranslateColorGlyphRun(e.factory2, dx, 0, run, 0, measuringModeNatural, 0, 0, &layers)
	if failed(hr) || layers == 0 {
		return bitmap{}, false
	}
	defer release(layers)
	type layer struct {
		r     dwRect
		alpha []byte
		color [4]float32
	}
	var ls []layer
	var box dwRect
	for {
		var more int32
		if failed(call(layers, colorRunsMoveNext, uintptr(unsafe.Pointer(&more)))) || more == 0 {
			break
		}
		var cr *dwColorGlyphRun
		if failed(call(layers, colorRunsGetCurrentRun, uintptr(unsafe.Pointer(&cr)))) || cr == nil {
			break
		}
		a, r, ok := e.analyze(&cr.glyphRun, cr.baselineOriginX, cr.baselineOriginY)
		if !ok {
			continue
		}
		alpha := e.alpha(a, r)
		release(a)
		if alpha == nil {
			continue
		}
		c := cr.runColor
		if cr.paletteIndex == paletteIndexForeground {
			c = [4]float32{0, 0, 0, 1}
		}
		if len(ls) == 0 {
			box = r
		} else {
			box = dwRect{min(box.left, r.left), min(box.top, r.top), max(box.right, r.right), max(box.bottom, r.bottom)}
		}
		ls = append(ls, layer{r, alpha, c})
	}
	if len(ls) == 0 {
		return bitmap{}, true
	}
	w, h := int(box.right-box.left), int(box.bottom-box.top)
	pix := make([]byte, 4*w*h)
	for _, l := range ls {
		lw := int(l.r.right - l.r.left)
		for y := range int(l.r.bottom - l.r.top) {
			row := (y+int(l.r.top-box.top))*w + int(l.r.left-box.left)
			for x := range lw {
				cov := float32(l.alpha[y*lw+x]) / 255 * l.color[3]
				if cov == 0 {
					continue
				}
				p := pix[4*(row+x):]
				for c := range 3 {
					p[c] = uint8(l.color[c]*cov*255 + float32(p[c])*(1-cov) + 0.5)
				}
				p[3] = uint8(cov*255 + float32(p[3])*(1-cov) + 0.5)
			}
		}
	}
	return bitmap{left: int(box.left), top: int(box.top), w: w, h: h, pix: pix, color: true}, true
}
