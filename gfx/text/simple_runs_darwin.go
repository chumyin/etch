package text

func (e *coreText) shapeSimpleRun(text []rune, style Style, spans []Span, width float32, rtl bool) []shapedLine {
	if !mayBeSimpleRun(text, style, spans, rtl) {
		return nil
	}
	font := e.ctFont(style)
	if font == 0 {
		return nil
	}
	key := numberKey{font, style.Italic}
	f := e.simpleRuns[key]
	if f == nil {
		f = &simpleRunFont{}
		e.simpleRuns[key] = f
	}
	return f.shape(&e.shapeScratch, text, style, width, e.shapePlain)
}
