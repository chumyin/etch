package text

import "math"

// simpleRunFont caches single-rune shaping and ASCII pairwise kerning on top of
// the system's text engine so ordinary UI labels (printable ASCII and CJK
// Unified Ideographs) avoid repeated CoreText/CFF/layout FFI calls after warmup.
// Like numberFont, it verifies the first simpleCheckedFirst runs and one in
// every simpleCheckedEvery runs thereafter against the system shaper and falls
// back permanently for a font if any discrepancy appears.

const (
	simpleASCIIStart   = 0x20
	simpleASCIIEnd     = 0x7E
	simpleASCIICount   = simpleASCIIEnd - simpleASCIIStart + 1 // 95
	maxSimpleRun       = 96
	simpleCheckedFirst = 32
	simpleCheckedEvery = 256
	simpleTolerance    = 1e-3
)

type simpleGlyph struct {
	font    *Font
	id      uint32
	advance float32
	known   bool
	usable  bool
}

type simplePair struct {
	advance float32
	known   bool
	usable  bool
}

type simpleRunFont struct {
	ascii     [simpleASCIICount]simpleGlyph
	pairs     [simpleASCIICount][simpleASCIICount]simplePair
	cjk       map[rune]simpleGlyph
	lines     uint64
	checked   uint64
	disagreed bool
}

func isSimpleASCIIRune(r rune) bool {
	return r >= simpleASCIIStart && r <= simpleASCIIEnd
}

func isSimpleCJKRune(r rune) bool {
	return r >= 0x4E00 && r <= 0x9FFF
}

func mayBeSimpleRun(text []rune, style Style, spans []Span, rtl bool) bool {
	n := len(text)
	if n == 0 || n > maxSimpleRun || rtl || len(spans) > 0 ||
		style.LetterSpacing != 0 || style.Features != "" || style.tabStop > 0 {
		return false
	}
	for i, r := range text {
		if isSimpleASCIIRune(r) {
			// Guard common Latin ligature pairs ("ff", "fi", "fl") that collapse 2 runes -> 1 glyph.
			if r == 'f' && i+1 < n && (text[i+1] == 'f' || text[i+1] == 'i' || text[i+1] == 'l') {
				return false
			}
			continue
		}
		if isSimpleCJKRune(r) {
			continue
		}
		return false
	}
	return !languageShapes(text, style.Lang)
}

func (f *simpleRunFont) shape(s *shapeScratch, text []rune, style Style, width float32, shape shapePlain) []shapedLine {
	if !f.measure(text, style, width, shape) {
		return nil
	}
	n := len(text)
	glyphs := s.glyphRoom(n)
	runs := f.put(s, text, glyphs)
	line := shapedLine{end: n, runs: runs}
	lines := s.addLine(len(s.lines), line)
	if shaped := f.check(lines, text, style, width, shape); shaped != nil {
		return shaped
	}
	return lines
}

func (f *simpleRunFont) lookupGlyph(r rune, style Style, shape shapePlain) (simpleGlyph, bool) {
	if isSimpleASCIIRune(r) {
		idx := r - simpleASCIIStart
		g := &f.ascii[idx]
		if !g.known {
			*g = probeSingleGlyph(r, style, shape)
		}
		return *g, g.usable
	}
	if f.cjk == nil {
		f.cjk = make(map[rune]simpleGlyph, 64)
	}
	if g, ok := f.cjk[r]; ok {
		return g, g.usable
	}
	g := probeSingleGlyph(r, style, shape)
	f.cjk[r] = g
	return g, g.usable
}

func probeSingleGlyph(r rune, style Style, shape shapePlain) simpleGlyph {
	shaped := shape([]rune{r}, style, 0)
	if run := oneRun(shaped); run != nil && len(run.glyphs) == 1 {
		if g := run.glyphs[0]; g.X == 0 && g.Y == 0 && g.Cluster == 0 && g.Font != nil {
			return simpleGlyph{
				font:    g.Font,
				id:      g.ID,
				advance: g.Advance,
				known:   true,
				usable:  true,
			}
		}
	}
	return simpleGlyph{known: true, usable: false}
}

func (f *simpleRunFont) asciiPairAdvance(a, b rune, first, second simpleGlyph, style Style, shape shapePlain) (float32, bool) {
	ia := a - simpleASCIIStart
	ib := b - simpleASCIIStart
	p := &f.pairs[ia][ib]
	if p.known {
		return p.advance, p.usable
	}
	p.known = true
	run := oneRun(shape([]rune{a, b}, style, 0))
	if run == nil || len(run.glyphs) != 2 {
		return 0, false
	}
	x, y := run.glyphs[0], run.glyphs[1]
	if x.ID == first.id && y.ID == second.id && x.Font == first.font && y.Font == second.font &&
		x.X == 0 && x.Y == 0 && y.Y == 0 && x.Cluster == 0 && y.Cluster == 1 &&
		math.Abs(float64(y.X-x.Advance)) <= simpleTolerance {
		*p = simplePair{advance: x.Advance, known: true, usable: true}
		return p.advance, true
	}
	return 0, false
}

func (f *simpleRunFont) measure(text []rune, style Style, width float32, shape shapePlain) bool {
	if f.disagreed {
		return false
	}
	n := len(text)
	first, ok := f.lookupGlyph(text[0], style, shape)
	if !ok {
		return false
	}
	pen := 0.0
	prevR := text[0]
	prevG := first
	for i := 1; i < n; i++ {
		curR := text[i]
		curG, ok := f.lookupGlyph(curR, style, shape)
		if !ok {
			return false
		}
		advance := prevG.advance
		if isSimpleASCIIRune(prevR) && isSimpleASCIIRune(curR) {
			if prevG.font == curG.font {
				var pok bool
				advance, pok = f.asciiPairAdvance(prevR, curR, prevG, curG, style, shape)
				if !pok {
					return false
				}
			}
		}
		pen += float64(advance)
		prevR = curR
		prevG = curG
	}
	pen += float64(prevG.advance)
	if width > 0 && pen > float64(width)+1.0/1024 {
		return false
	}
	return true
}

func (f *simpleRunFont) put(s *shapeScratch, text []rune, glyphs []Glyph) []shapedRun {
	n := len(text)
	x := 0.0
	var prevR rune
	var prevG simpleGlyph
	for i, r := range text {
		var curG simpleGlyph
		if isSimpleASCIIRune(r) {
			curG = f.ascii[r-simpleASCIIStart]
		} else {
			curG = f.cjk[r]
		}
		if i > 0 {
			advance := prevG.advance
			if isSimpleASCIIRune(prevR) && isSimpleASCIIRune(r) && prevG.font == curG.font {
				advance = f.pairs[prevR-simpleASCIIStart][r-simpleASCIIStart].advance
			}
			x += float64(advance)
		}
		glyphs[i] = Glyph{Font: curG.font, ID: curG.id, X: float32(x), Cluster: i}
		prevR = r
		prevG = curG
	}
	// Back-fill exact Advance on each glyph.
	for i := 0; i < n-1; i++ {
		glyphs[i].Advance = glyphs[i+1].X - glyphs[i].X
	}
	if n > 0 {
		glyphs[n-1].Advance = prevG.advance
	}

	runMark := len(s.runs)
	runStart := 0
	curFont := glyphs[0].Font
	for i := 1; i < n; i++ {
		if glyphs[i].Font != curFont {
			s.addRun(runMark, shapedRun{font: curFont, start: runStart, end: i, glyphs: glyphs[runStart:i]})
			runStart = i
			curFont = glyphs[i].Font
		}
	}
	return s.addRun(runMark, shapedRun{font: curFont, start: runStart, end: n, glyphs: glyphs[runStart:n]})
}

func (f *simpleRunFont) check(lines []shapedLine, text []rune, style Style, width float32, shape shapePlain) []shapedLine {
	f.lines++
	if f.checked >= simpleCheckedFirst && f.lines%simpleCheckedEvery != 0 {
		return nil
	}
	shaped := shape(text, style, width)
	if !sameSimpleLines(lines, shaped) {
		f.disagreed = true
		return shaped
	}
	f.checked++
	return nil
}

func sameSimpleLines(a, b []shapedLine) bool {
	if len(a) != 1 || len(b) != 1 {
		return false
	}
	la, lb := &a[0], &b[0]
	if la.start != lb.start || la.end != lb.end || len(la.runs) != len(lb.runs) {
		return false
	}
	for ri := range la.runs {
		ra, rb := &la.runs[ri], &lb.runs[ri]
		if ra.font != rb.font || ra.start != rb.start || ra.end != rb.end || len(ra.glyphs) != len(rb.glyphs) {
			return false
		}
		for i := range ra.glyphs {
			g, h := &ra.glyphs[i], &rb.glyphs[i]
			if g.ID != h.ID || g.Font != h.Font || g.Cluster != h.Cluster || g.RTL != h.RTL || g.Y != h.Y ||
				math.Abs(float64(g.X-h.X)) > simpleTolerance || math.Abs(float64(g.Advance-h.Advance)) > simpleTolerance {
				return false
			}
		}
	}
	return true
}
