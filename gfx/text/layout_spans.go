package text

import (
	"encoding/binary"
	"math"
	"slices"
)

// Span styles the runes of a text before End, after those of the spans
// before it. What it sets replaces the Style of the layout; Italic only
// turns italics on.
type Span struct {
	End           int
	Family        string
	Size          float32
	Weight        int
	Italic        bool
	LetterSpacing float32
	// SpacingSet makes LetterSpacing the span's when zero too, rather
	// than the text's, as CSS's letter-spacing: 0 on an inline box.
	SpacingSet bool
	Features   string
	// Lang is the language of the runes, as Style.Lang; "" keeps the
	// text's.
	Lang string
	// ObjectWidth and ObjectHeight, when ObjectWidth is set, make each
	// rune of the span, an object replacement character (U+FFFC), an
	// inline object: a box that wide, standing that high on the baseline,
	// which lines break around and which draws no glyph, as an image in a
	// rich text's line (Glyph.Object). ObjectDescent extends the box that
	// far below the baseline, as math's subscripts and fractions go.
	ObjectWidth, ObjectHeight, ObjectDescent float32
	// BaselineShift raises the span's glyphs and objects that many DIPs
	// above the baseline, or lowers them when negative, as superscripts
	// and subscripts are; the line makes room for them.
	BaselineShift float32
	// PaddingX widens the span that many DIPs at both ends of each line's
	// piece of it, as the horizontal padding of CSS's inline boxes with
	// box-decoration-break: clone: the glyphs move in, and the line, which
	// breaks to fit it, is that much wider.
	PaddingX float32
	// PaddingStart widens the span that many DIPs more at the start of
	// each line's piece of it, past PaddingX, as CSS's
	// padding-inline-start: the left of a left-to-right piece, the right
	// of a right-to-left one. Room for an icon drawn before the span, a
	// link's site's.
	PaddingStart float32
}

// style returns the style of the span's runes in a text of style base.
func (sp Span) style(base Style) Style {
	s := base
	if sp.Family != "" {
		s.Family = sp.Family
	}
	if sp.Size > 0 {
		s.Size = sp.Size
	}
	if sp.Weight > 0 {
		s.Weight = sp.Weight
	}
	if sp.Italic {
		s.Italic = true
	}
	if sp.LetterSpacing != 0 || sp.SpacingSet {
		s.LetterSpacing = sp.LetterSpacing
	}
	if sp.Features != "" {
		s.Features = sp.Features
	}
	if sp.Lang != "" {
		s.Lang = sp.Lang
	}
	return s
}

// EncodeSpans writes spans for Params.Spans, which, as a string, keeps
// Params a value layouts are cached by.
func EncodeSpans(spans []Span) string {
	var b []byte
	str := func(s string) {
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	for _, sp := range spans {
		b = binary.AppendUvarint(b, uint64(max(sp.End, 0)))
		str(sp.Family)
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.Size))
		b = binary.AppendUvarint(b, uint64(max(sp.Weight, 0)))
		// Italics, a letter spacing set, and whether a baseline shift and
		// a padding follow: other spans' keys stay short.
		var flags byte
		if sp.Italic {
			flags |= 1
		}
		if sp.BaselineShift != 0 {
			flags |= 2
		}
		if sp.SpacingSet {
			flags |= 4
		}
		if sp.PaddingX != 0 {
			flags |= 8
		}
		if sp.PaddingStart != 0 {
			flags |= 16
		}
		b = append(b, flags)
		if sp.BaselineShift != 0 {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.BaselineShift))
		}
		if sp.PaddingX != 0 {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.PaddingX))
		}
		if sp.PaddingStart != 0 {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.PaddingStart))
		}
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.LetterSpacing))
		str(sp.Features)
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.ObjectWidth))
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.ObjectHeight))
		if sp.ObjectWidth != 0 {
			// Only objects have a descent: other spans' keys stay short.
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(sp.ObjectDescent))
		}
		str(sp.Lang)
	}
	return string(b)
}

// DecodeSpans reads what EncodeSpans wrote.
func DecodeSpans(s string) []Span {
	if s == "" {
		return nil
	}
	b := []byte(s)
	var out []Span
	uvarint := func() int {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			b = nil
			return 0
		}
		b = b[n:]
		return int(v)
	}
	str := func() string {
		n := uvarint()
		if n > len(b) {
			b = nil
			return ""
		}
		s := string(b[:n])
		b = b[n:]
		return s
	}
	f32 := func() float32 {
		if len(b) < 4 {
			b = nil
			return 0
		}
		v := math.Float32frombits(binary.LittleEndian.Uint32(b))
		b = b[4:]
		return v
	}
	for len(b) > 0 {
		var sp Span
		sp.End = uvarint()
		sp.Family = str()
		sp.Size = f32()
		sp.Weight = uvarint()
		var flags byte
		if len(b) > 0 {
			flags = b[0]
			b = b[1:]
		}
		sp.Italic = flags&1 != 0
		sp.SpacingSet = flags&4 != 0
		if flags&2 != 0 {
			sp.BaselineShift = f32()
		}
		if flags&8 != 0 {
			sp.PaddingX = f32()
		}
		if flags&16 != 0 {
			sp.PaddingStart = f32()
		}
		sp.LetterSpacing = f32()
		sp.Features = str()
		sp.ObjectWidth = f32()
		sp.ObjectHeight = f32()
		if sp.ObjectWidth != 0 {
			sp.ObjectDescent = f32()
		}
		sp.Lang = str()
		if b == nil {
			break
		}
		out = append(out, sp)
	}
	return out
}

// spansIn returns the spans of runes start to end of a text, with their
// ends relative to start.
func spansIn(spans []Span, start, end int) []Span {
	var out []Span
	from := 0
	for _, sp := range spans {
		s0 := from
		from = max(sp.End, from)
		if from <= start {
			continue
		}
		if s0 >= end {
			break
		}
		sp.End = min(from, end) - start
		out = append(out, sp)
	}
	return out
}

// spanAt returns the span of rune i if it makes it an inline object or
// shifts it off the baseline, else nil.
func spanAt(spans []Span, i int) *Span {
	if len(spans) == 0 {
		return nil
	}
	k := spanIndex(spans, i)
	if k < len(spans) && (spans[k].ObjectWidth > 0 || spans[k].BaselineShift != 0) {
		return &spans[k]
	}
	return nil
}

// spanIndex returns the index of the span holding rune i, or len(spans)
// past them.
func spanIndex(spans []Span, i int) int {
	k, _ := slices.BinarySearchFunc(spans, i, func(sp Span, i int) int {
		if sp.End <= i {
			return -1
		}
		return 1
	})
	return k
}
