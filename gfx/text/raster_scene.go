package text

import (
	"sync/atomic"

	"github.com/ekesti/etch/gfx/scene"
)

// ColorSpan overrides glyph color inside rune range [Start, End) with Param (or InlineRGBA when Param == 0).
type ColorSpan struct {
	Start      int
	End        int
	Param      scene.ParamID
	InlineRGBA uint32
}

// ResolveColorAt returns the (param, inlineRGBA) applying to cluster across sorted spans,
// advancing cursorPtr monotonically when glyphs progress forward in cluster order.
func ResolveColorAt(spans []ColorSpan, cluster int, defaultParam scene.ParamID, defaultRGBA uint32, cursorPtr *int) (scene.ParamID, uint32) {
	if len(spans) == 0 {
		return defaultParam, defaultRGBA
	}
	si := 0
	if cursorPtr != nil {
		si = *cursorPtr
	}
	if si < 0 {
		si = 0
	} else if si >= len(spans) {
		si = len(spans) - 1
	}
	if spans[si].Start > cluster {
		// Fallback to binary search on RTL / out-of-order clusters.
		lo, hi := 0, si
		for lo < hi {
			mid := lo + (hi-lo)/2
			if spans[mid].End <= cluster {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		si = lo
	} else {
		for si < len(spans) && spans[si].End <= cluster {
			si++
		}
	}
	if cursorPtr != nil {
		*cursorPtr = si
	}
	if si < len(spans) && cluster >= spans[si].Start && cluster < spans[si].End {
		return spans[si].Param, spans[si].InlineRGBA
	}
	return defaultParam, defaultRGBA
}

// AppendLinePrimitives appends retained scene.Primitive glyph quads for line li
// of l in layout-local DIPs at scale pixels per DIP. When colorParam is 0,
// inlineRGBA sets PrimFlagInlineColor.
func (s *System) AppendLinePrimitives(dst []scene.Primitive, l *Layout, li int, layerID scene.LayerID, colorParam scene.ParamID, inlineRGBA uint32, scale float32, shade Shade, opaque bool) []scene.Primitive {
	return s.AppendLinePrimitivesSpanned(dst, l, li, layerID, colorParam, inlineRGBA, nil, scale, shade, opaque)
}

// AppendLinePrimitivesSpanned appends retained glyph quads for line li, resolving
// per-cluster colors from sorted spans in one RLock pass per line.
func (s *System) AppendLinePrimitivesSpanned(dst []scene.Primitive, l *Layout, li int, layerID scene.LayerID, defaultParam scene.ParamID, defaultRGBA uint32, spans []ColorSpan, scale float32, shade Shade, opaque bool) []scene.Primitive {
	if l == nil || li < 0 || li >= len(l.Lines) || scale <= 0 || s.closed.Load() {
		return dst
	}
	return s.appendLinePrimitivesSpanned(dst, &l.Lines[li], 0, 0, 0, layerID, defaultParam, defaultRGBA, spans, scale, shade, opaque)
}

// AppendSimpleLinePrimitives shapes a single simple line directly from warmed
// font caches and appends retained glyph scene.Primitives to dst without
// allocating a Layout or touching the layout LRU cache.
func (s *System) AppendSimpleLinePrimitives(dst []scene.Primitive, p Params, layerID scene.LayerID, colorParam scene.ParamID, inlineRGBA uint32, scale float32, shade Shade, opaque bool) (out []scene.Primitive, width, height, baseline float32, ok bool) {
	if s == nil || scale <= 0 || s.closed.Load() {
		return dst, 0, 0, 0, false
	}
	s.mu.Lock()
	s.takeAppFonts()
	fs, hasFast := s.engine().(fastSimpleShaper)
	if !hasFast {
		s.mu.Unlock()
		return dst, 0, 0, 0, false
	}
	style := p.Style
	if style.Lang == "" {
		style.Lang = s.lang
	}
	if !canFastSimpleLineParams(p, style) {
		s.mu.Unlock()
		return dst, 0, 0, 0, false
	}
	m := metricsOf(s.font(p.Style), p.Style)
	if p.Text == "" {
		s.mu.Unlock()
		lineH := max(m.lineHeight, m.ascent+m.descent)
		base := (lineH-m.ascent-m.descent)/2 + m.ascent
		return dst, 0, lineH, base, true
	}
	f, okFont := fs.simpleRunCache(style)
	if !okFont || f == nil {
		s.mu.Unlock()
		return dst, 0, 0, 0, false
	}
	var glyphBuf [maxSimpleRun]Glyph
	glyphs, w, h, base, fastOK := f.shapeSimpleLine(p, m, glyphBuf[:])
	s.mu.Unlock()
	if !fastOK {
		return dst, 0, 0, 0, false
	}
	if len(glyphs) == 0 {
		return dst, w, h, base, true
	}
	dst = s.appendGlyphSlicePrimitives(dst, glyphs, nil, 0, 0, base, layerID, colorParam, inlineRGBA, nil, scale, shade, opaque)
	return dst, w, h, base, true
}

func (s *System) appendLinePrimitivesSpanned(dst []scene.Primitive, line *Line, runeOffset int, xOffset, yOffset float32, layerID scene.LayerID, defaultParam scene.ParamID, defaultRGBA uint32, spans []ColorSpan, scale float32, shade Shade, opaque bool) []scene.Primitive {
	if line == nil || len(line.Glyphs) == 0 || scale <= 0 || s.closed.Load() {
		return dst
	}
	// Pre-narrow sorted spans to [lineStart, lineEnd).
	lineStart := line.Start + runeOffset
	lineEnd := line.End + runeOffset
	if len(spans) > 0 {
		lo, hi := 0, len(spans)
		for lo < hi {
			mid := lo + (hi-lo)/2
			if spans[mid].End <= lineStart {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		spans = spans[lo:]
		lo, hi = 0, len(spans)
		for lo < hi {
			mid := lo + (hi-lo)/2
			if spans[mid].Start < lineEnd {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		spans = spans[:lo]
	}
	return s.appendGlyphSlicePrimitives(dst, line.Glyphs, line, runeOffset, xOffset, yOffset, layerID, defaultParam, defaultRGBA, spans, scale, shade, opaque)
}

func (s *System) appendGlyphSlicePrimitives(dst []scene.Primitive, glyphs []Glyph, line *Line, runeOffset int, xOffset, yOffset float32, layerID scene.LayerID, defaultParam scene.ParamID, defaultRGBA uint32, spans []ColorSpan, scale float32, shade Shade, opaque bool) []scene.Primitive {
	invScale := 1 / scale
	scaledQ := uint32(scale*256 + 0.5)
	p := s.pool
	subpixelAllowed := opaque && p.subpixel.Load()
	spanCursor := 0

	var (
		lastFont     *Font
		faceID       uint32
		faceFlags    uint8
		fallbackFont *Font
		sh           Shade
		subpixel     bool
	)

	p.mu.RLock()
	rlocked := true
	frame := p.frame.Load()
	for i := range glyphs {
		gl := &glyphs[i]
		f := gl.Font
		if f == nil || gl.Object {
			continue
		}
		if f != lastFont {
			lastFont = f
			atomic.StoreUint64(&f.lastUsed, s.fontUseSeq.Add(1))
			sh = f.shadeFor(shade)
			subpixel = subpixelAllowed
			faceID, faceFlags, fallbackFont = p.faceKey(f)
		}
		key := glyphKey{faceID: faceID, id: gl.ID, scale: scaledQ, shade: sh, subpixel: subpixel, faceFlags: faceFlags, font: fallbackFont}
		var img GlyphImage
		if entry, ok := p.glyphs[key]; ok {
			touchEntry(p, entry, frame)
			img = entry.GlyphImage
		} else if _, out := p.outGlyphs[key]; !out {
			p.mu.RUnlock()
			rlocked = false
			img = s.GlyphRetained(f, gl.ID, scale, shade, opaque)
			p.mu.RLock()
			rlocked = true
			frame = p.frame.Load()
		}
		if !img.OK {
			continue
		}
		cParam, cRGBA := defaultParam, defaultRGBA
		if len(spans) > 0 && line != nil {
			cParam, cRGBA = ResolveColorAt(spans, line.GlyphCluster(*gl)+runeOffset, defaultParam, defaultRGBA, &spanCursor)
		}
		gy := yOffset
		if line != nil {
			gy += line.GlyphY(*gl)
		} else {
			gy += gl.Y
		}
		dst = appendRetainedGlyphPrimitive(dst, img, gl.X+xOffset, gy, invScale, layerID, cParam, cRGBA)
	}
	if rlocked {
		p.mu.RUnlock()
	}
	return dst
}

func appendRetainedGlyphPrimitive(dst []scene.Primitive, img GlyphImage, x, y, invScale float32, layerID scene.LayerID, colorParam scene.ParamID, inlineRGBA uint32) []scene.Primitive {
	flags := img.PrimitiveFlags() | scene.PrimFlagSnapText
	if colorParam == 0 {
		flags |= scene.PrimFlagInlineColor
	}
	pr := scene.GlyphPrimitive(
		layerID,
		img.AtlasKind(),
		img.Page,
		x+img.Left*invScale, y+img.Top*invScale,
		float32(img.W)*invScale, float32(img.H)*invScale,
		float32(img.X), float32(img.Y), float32(img.W), float32(img.H),
		flags,
		colorParam,
	)
	pr.InlineColor = inlineRGBA
	return append(dst, pr)
}
