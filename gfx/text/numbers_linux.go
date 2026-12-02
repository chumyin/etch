//go:build linux && !android && (amd64 || arm64)

package text

// Pango's numbers, put together from their characters (numbers.go).

// pangoStyleKey is what Pango shapes plain text with: family, size, weight,
// slant, and language.
type pangoStyleKey struct {
	family string
	size   float32
	weight int
	italic bool
	lang   string
}

func makePangoStyleKey(style Style) pangoStyleKey {
	return pangoStyleKey{
		family: style.Family,
		size:   style.FontSize(),
		weight: style.weight(),
		italic: style.Italic,
		lang:   style.Lang,
	}
}

// shapeNumber puts text together if it is a number, or returns nil for Pango
// to shape it.
func (e *pangoEngine) shapeNumber(text []rune, style Style, spans []Span, width float32, rtl bool) []shapedLine {
	if !mayBeNumber(text, style, spans, rtl) {
		return nil
	}
	key := makePangoStyleKey(style)
	f := e.numbers[key]
	if f == nil {
		f = &numberFont{}
		e.numbers[key] = f
	}
	return f.shape(&e.shapeScratch, text, style, width, e.shapePlain)
}

// shapePlain has Pango shape text with no spans onto one width limit.
func (e *pangoEngine) shapePlain(text []rune, style Style, width float32) []shapedLine {
	return e.layoutLines(text, style, nil, width, false, false, nil)
}
