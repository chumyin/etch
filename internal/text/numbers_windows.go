//go:build windows && (amd64 || arm64)

package text

// DirectWrite's numbers, put together from their characters (numbers.go).

// shapeNumber puts text together if it is a number, or returns nil for
// DirectWrite to shape it.
func (e *dwrite) shapeNumber(text []rune, style Style, spans []Span, width float32, rtl bool) []shapedLine {
	if !mayBeNumber(text, style, spans, rtl) {
		return nil
	}
	// The text format's key is what DirectWrite shapes with: the family
	// list, whose others its fallback tries, the family, weight, style,
	// size and language.
	family, custom := e.family(style.Family)
	key := formatKey{style.Family, family, custom, style.weight(), style.Italic, style.FontSize(), style.Lang}
	f := e.numbers[key]
	if f == nil {
		f = &numberFont{}
		e.numbers[key] = f
	}
	return f.shape(&e.shapeScratch, text, style, width, e.shapePlain)
}

// shapePlain has DirectWrite shape text with no spans onto one width limit.
func (e *dwrite) shapePlain(text []rune, style Style, width float32) []shapedLine {
	return e.shapeText(text, style, nil, width, false, false)
}
