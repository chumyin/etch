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
	if e.shapePlainFn == nil {
		e.shapePlainFn = e.shapePlain
	}
	return f.shape(&e.shapeScratch, text, style, width, e.shapePlainFn)
}

func (e *coreText) measureFast(p Params, style Style, m lineMetrics) (width, height, baseline float32, singleLine, ok bool) {
	if !canFastMeasureParams(p, style) {
		return 0, 0, 0, false, false
	}
	if p.Text == "" {
		lineH := max(m.lineHeight, m.ascent+m.descent)
		base := (lineH-m.ascent-m.descent)/2 + m.ascent
		return 0, lineH, base, true, true
	}
	font := e.ctFont(style)
	if font == 0 {
		return 0, 0, 0, false, false
	}
	key := numberKey{font, style.Italic}
	f := e.simpleRuns[key]
	if f == nil {
		f = &simpleRunFont{}
		e.simpleRuns[key] = f
	}
	if e.shapePlainFn == nil {
		e.shapePlainFn = e.shapePlain
	}
	return f.measureText(p, style, m, e.shapePlainFn)
}

func (e *coreText) simpleRunCache(style Style) (*simpleRunFont, bool) {
	font := e.ctFont(style)
	if font == 0 {
		return nil, false
	}
	f := e.simpleRuns[numberKey{font, style.Italic}]
	if f == nil {
		return nil, false
	}
	return f, true
}
