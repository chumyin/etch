package text

import (
	"cmp"
	"math"
	"slices"
	"unicode"

	"github.com/ekesti/etch/gfx/scene"
)

// Decoration is a line drawn along text.
type Decoration uint8

const (
	Underline Decoration = iota
	Strikethrough
	// SolidUnderline is an Underline drawn through descenders, as links
	// mark hover, instead of skipping the ink of glyphs as Core Text does.
	SolidUnderline
)

// LinePattern chooses how a decoration stroke is rendered.
type LinePattern uint8

const (
	PatternSolid LinePattern = iota
	PatternDotted
	PatternDashed
	PatternWavy
	PatternDouble
)

// LineStyle is how a decoration's line is drawn where the font leaves it
// otherwise.
type LineStyle struct {
	// Thick, if positive, is the line's thickness in DIPs, around its
	// middle, rounded to whole pixels (at least one) and on whole pixels,
	// so that it is as sharp as browsers draw text-decoration-thickness.
	Thick float32
	// Offset, if HasOffset, puts the top of an underline Offset DIPs below
	// the baseline, or above it if negative, rounded to whole pixels, as
	// CSS's text-underline-offset does: an underline skipping ink skips
	// the glyphs where it is then. Strikethroughs stay where they are.
	Offset    float32
	HasOffset bool
	// Pattern selects solid, dotted, dashed, wavy, or double rendering.
	Pattern LinePattern
	// Period optionally overrides the pattern repeat period in DIPs (<= 0 uses defaults).
	Period float32
	// Phase shifts repeating patterns along X in DIPs.
	Phase float32
}

// A Stroke is a stretch of a decoration's line, in device pixels: from X0
// to X1 and from Top to Bottom, which renderers antialias where they fall
// within pixels.
type Stroke struct{ X0, X1, Top, Bottom float32 }

// decoRange is what an engine decorates: glyphs [i, j) of a line of a
// layout whose origin is at (x, y) DIPs, runes of one style whose font is
// font, shift DIPs above the line's baseline (Span.BaselineShift), at
// scale pixels per DIP, with decoration d.
type decoRange struct {
	l     *Layout
	line  *Line
	i, j  int
	font  *Font
	x, y  float32
	shift float32
	scale float32
	d     Decoration
	// solid keeps an underline whole, through the ink of glyphs.
	solid bool
	// offset, if hasOffset, is how far below the baseline the top of an
	// underline is, in DIPs (LineStyle.Offset).
	offset    float32
	hasOffset bool
}

// Decorate returns the strokes the system's text stack draws for
// decoration d of glyphs [i, j) of line li of l, runes of one style, with
// the layout's origin at (x, y) DIPs, at scale pixels per DIP: placed as
// AppKit, Direct2D or GTK place underlines and strikethroughs, with their
// thickness, but for what ls sets.
func (s *System) Decorate(l *Layout, li, i, j int, x, y, scale float32, d Decoration, ls LineStyle) []Stroke {
	s.mu.Lock()
	defer s.mu.Unlock()
	solid := d == SolidUnderline
	if solid {
		d = Underline
	}
	if l == nil || li < 0 || li >= len(l.Lines) || !(scale > 0) || math.IsInf(float64(scale), 0) {
		return nil
	}
	line := &l.Lines[li]
	i, j = max(i, 0), min(j, len(line.Glyphs))
	if i >= j {
		return nil
	}
	style := l.Params.Style
	var shift float32
	if l.Params.Spans != "" {
		r := line.GlyphCluster(line.Glyphs[i])
		for _, sp := range DecodeSpans(l.Params.Spans) {
			if r < sp.End {
				style, shift = sp.style(style), sp.BaselineShift
				break
			}
		}
	}
	f := s.font(style)
	if f == nil {
		return nil
	}
	r := decoRange{l: l, line: line, i: i, j: j, font: f, x: x, y: y, shift: shift, scale: scale, d: d, solid: solid,
		offset: ls.Offset, hasOffset: ls.HasOffset && d == Underline}
	strokes := s.engine().decorate(r)
	if ls.Thick > 0 {
		h := max(float32(math.Round(float64(ls.Thick*scale))), 1)
		for k := range strokes {
			st := &strokes[k]
			st.Top = float32(math.Round(float64(st.Top+st.Bottom-h) / 2))
			st.Bottom = st.Top + h
		}
	}
	if r.hasOffset {
		// From the baseline the engine draws the glyphs on, a whole pixel.
		top := s.engine().baseline(r.baseline()*scale) + float32(math.Round(float64(ls.Offset*scale)))
		for k := range strokes {
			st := &strokes[k]
			st.Top, st.Bottom = top, top+st.Bottom-st.Top
		}
	}
	return strokes
}

// AppendDecorations appends retained scene.Primitive rect strokes for decoration
// d on glyphs [i, j) of line li in layout-local DIPs (dividing pixel strokes by
// scale). When colorParam is 0, inlineRGBA sets PrimFlagInlineColor.
// Computed layout-relative strokes are cached per Layout so repeated emits
// execute in zero allocations without hitting the native text stack.
func (s *System) AppendDecorations(dst []scene.Primitive, l *Layout, li, i, j int, layerID scene.LayerID, colorParam scene.ParamID, inlineRGBA uint32, scale float32, d Decoration, ls LineStyle) []scene.Primitive {
	if l == nil || !(scale > 0) || math.IsInf(float64(scale), 0) {
		return dst
	}
	strokes := s.decoratedLocal(l, li, i, j, scale, d, ls)
	if len(strokes) == 0 {
		return dst
	}
	invScale := 1 / scale
	for _, st := range strokes {
		w := (st.X1 - st.X0) * invScale
		h := (st.Bottom - st.Top) * invScale
		if w <= 0 || h <= 0 {
			continue
		}
		x := st.X0 * invScale
		y := st.Top * invScale
		if ls.Pattern == PatternSolid {
			if colorParam != 0 {
				dst = append(dst, scene.RectPrimitive(layerID, x, y, w, h, [4]float32{}, 0, colorParam, 0))
			} else {
				dst = append(dst, scene.InlineRectPrimitive(layerID, x, y, w, h, [4]float32{}, 0, inlineRGBA))
			}
			continue
		}
		thick := h
		midY := y + h*0.5
		period := ls.Period
		var ampOrDash float32
		decoH := thick + 2
		switch ls.Pattern {
		case PatternWavy:
			if period <= 0 {
				period = max(thick*4.0, 6.0)
			}
			ampOrDash = max(thick*0.9, 1.25)
			decoH = ampOrDash*2 + thick + 2
		case PatternDotted:
			if period <= 0 {
				period = max(thick*2.5, 3.5)
			}
		case PatternDashed:
			if period <= 0 {
				period = max(thick*5.0, 8.0)
			}
			ampOrDash = period * 0.55
		case PatternDouble:
			sep := max(thick, 1.0)
			ampOrDash = sep
			decoH = sep*2 + thick + 2
		}
		decoY := midY - decoH*0.5
		dst = append(dst, scene.DecorationPrimitive(
			layerID, x, decoY, w, decoH,
			scene.DecorationPattern(ls.Pattern), thick, period, ampOrDash, ls.Phase,
			colorParam, inlineRGBA,
		))
	}
	return dst
}

func (s *System) decoratedLocal(l *Layout, li, i, j int, scale float32, d Decoration, ls LineStyle) []Stroke {
	if l == nil || li < 0 || li >= len(l.Lines) || !(scale > 0) || math.IsInf(float64(scale), 0) {
		return nil
	}
	line := &l.Lines[li]
	i, j = max(i, 0), min(j, len(line.Glyphs))
	if i >= j {
		return nil
	}
	key := decoCacheKey{
		li:     li,
		i:      i,
		j:      j,
		scale:  math.Float32bits(scale),
		d:      d,
		thick:  math.Float32bits(ls.Thick),
		offset: math.Float32bits(ls.Offset),
		hasOff: ls.HasOffset && d != Strikethrough,
	}
	mu := l.lazyLocker()
	mu.Lock()
	if cached, ok := l.decoCache[key]; ok {
		mu.Unlock()
		return cached
	}
	mu.Unlock()

	computed := s.Decorate(l, li, i, j, 0, 0, scale, d, ls)
	stored := slices.Clone(computed)
	if stored == nil {
		stored = []Stroke{}
	}
	mu.Lock()
	if l.decoCache == nil {
		l.decoCache = make(map[decoCacheKey][]Stroke, 4)
	}
	if prev, ok := l.decoCache[key]; ok {
		mu.Unlock()
		return prev
	}
	l.decoCache[key] = stored
	mu.Unlock()
	return stored
}

// runs calls fn for each run of glyphs of one font among [i, j).
func (r *decoRange) runs(fn func(f *Font, i, j int)) {
	gs := r.line.Glyphs
	for i := r.i; i < r.j; {
		j := i + 1
		for j < r.j && gs[j].Font == gs[i].Font {
			j++
		}
		if gs[i].Font != nil {
			fn(gs[i].Font, i, j)
		}
		i = j
	}
}

// span returns the left and right of the advances of glyphs [i, j), in
// DIPs from the layout's origin.
func (r *decoRange) span(i, j int) (x0, x1 float32) {
	x0, x1 = float32(math.MaxFloat32), float32(-math.MaxFloat32)
	for _, g := range r.line.Glyphs[i:j] {
		x0, x1 = min(x0, g.X), max(x1, g.X+g.Advance)
	}
	return x0, x1
}

// rune returns the rune glyph k starts, or 0.
func (r *decoRange) rune(k int) rune {
	if c := r.line.GlyphCluster(r.line.Glyphs[k]); c >= 0 && c < len(r.l.Runes) {
		return r.l.Runes[c]
	}
	return 0
}

// baseline returns the baseline of the range's glyphs, in DIPs from the
// top, as laid out: the line's, unless their span shifts them.
func (r *decoRange) baseline() float32 { return r.y + r.line.Baseline - r.shift }

// cutInto appends [x0, x1] less the intervals of cuts to dst, leaving out
// pieces no longer than minLen.
func cutInto(dst [][2]float32, x0, x1 float32, cuts [][2]float32, minLen float32) [][2]float32 {
	slices.SortFunc(cuts, func(a, b [2]float32) int {
		return cmp.Compare(a[0], b[0])
	})
	out := dst
	at := x0
	for _, c := range cuts {
		if c[0] > at {
			if end := min(c[0], x1); end-at > minLen {
				out = append(out, [2]float32{at, end})
			}
		}
		at = max(at, c[1])
		if at >= x1 {
			break
		}
	}
	if x1-at > minLen {
		out = append(out, [2]float32{at, x1})
	}
	return out
}

// skipsInk reports whether a rune's glyph cuts the underlines skipping
// ink: Han, Kana and Hangul do not, as in AppKit.
func skipsInk(r rune) bool {
	if unicode.IsSpace(r) {
		return false
	}
	// Han, Hiragana, Katakana, and Hangul all start at or above U+1100.
	if r < 0x1100 {
		return true
	}
	return !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// bandX returns the left and right of the parts of segments (x0, y0, x1,
// y1 each) within lo ≤ y ≤ hi.
func bandX(segments [][4]float64, lo, hi float64) (a, b float64, ok bool) {
	a, b = math.Inf(1), math.Inf(-1)
	for _, s := range segments {
		px, py, qx, qy := s[0], s[1], s[2], s[3]
		t0, t1 := 0.0, 1.0
		if dy := qy - py; dy == 0 {
			if py < lo || py > hi {
				continue
			}
		} else {
			ta, tb := (lo-py)/dy, (hi-py)/dy
			if ta > tb {
				ta, tb = tb, ta
			}
			t0, t1 = max(t0, ta), min(t1, tb)
			if t0 > t1 {
				continue
			}
		}
		xa, xb := px+(qx-px)*t0, px+(qx-px)*t1
		a, b = min(a, xa, xb), max(b, xa, xb)
	}
	return a, b, a <= b
}
