package text

// Core Text's numbers, put together from their characters (numbers.go).

// numberKey is a font of numbers: italic takes another Font of one CTFont.
type numberKey struct {
	font   uintptr
	italic bool
}

// shapeNumber puts text together if it is a number, or returns nil for Core
// Text to shape it.
func (e *coreText) shapeNumber(text []rune, style Style, spans []Span, width float32, rtl bool) []shapedLine {
	if !mayBeNumber(text, style, spans, rtl) {
		return nil
	}
	font := e.ctFont(style)
	if font == 0 {
		return nil
	}
	key := numberKey{font, style.Italic}
	f := e.numbers[key]
	if f == nil {
		f = &numberFont{}
		e.numbers[key] = f
	}
	return f.shape(&e.shapeScratch, text, style, width, e.shapePlain)
}

// shapePlain has Core Text shape text with no spans onto one width limit.
func (e *coreText) shapePlain(text []rune, style Style, width float32) []shapedLine {
	return e.shapeText(text, style, nil, width, false, false)
}
