package text

import (
	"math"
	"strings"
	"unicode/utf8"
)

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
	maxSimpleWrapRun   = 4096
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
	return mayBeSimpleCandidate(text, style, spans, 0, rtl, false)
}

func mayBeSimpleCandidate(text []rune, style Style, spans []Span, width float32, rtl, wholeWords bool) bool {
	n := len(text)
	if n == 0 || rtl || len(spans) > 0 ||
		style.LetterSpacing != 0 || style.Features != "" || style.tabStop > 0 {
		return false
	}
	allowCJK := true
	if width <= 0 {
		if n > maxSimpleRun {
			return false
		}
	} else {
		if wholeWords || n > maxSimpleWrapRun {
			return false
		}
		if n > maxSimpleRun {
			allowCJK = false
		}
	}
	for i, r := range text {
		if isSimpleASCIIRune(r) {
			// Guard common Latin ligature pairs ("ff", "fi", "fl") that collapse 2 runes -> 1 glyph.
			if r == 'f' && i+1 < n && (text[i+1] == 'f' || text[i+1] == 'i' || text[i+1] == 'l') {
				return false
			}
			continue
		}
		if allowCJK && isSimpleCJKRune(r) {
			continue
		}
		return false
	}
	return !languageShapes(text, style.Lang)
}

func (f *simpleRunFont) shape(s *shapeScratch, text []rune, style Style, width float32, shape shapePlain) []shapedLine {
	if f.disagreed {
		return nil
	}
	n := len(text)
	if n <= maxSimpleRun && f.measure(text, style, width, shape) {
		glyphs := s.glyphRoom(n)
		runs := f.put(s, text, glyphs)
		line := shapedLine{end: n, runs: runs}
		lines := s.addLine(len(s.lines), line)
		if shaped := f.check(lines, text, style, width, shape); shaped != nil {
			return shaped
		}
		return lines
	}
	if width > 0 {
		return f.shapeWrapped(s, text, style, width, shape)
	}
	return nil
}

func (f *simpleRunFont) shapeWrapped(s *shapeScratch, text []rune, style Style, width float32, shape shapePlain) []shapedLine {
	n := len(text)
	spG, spOk := f.lookupGlyph(' ', style, shape)
	if !spOk || spG.font == nil {
		return nil
	}
	lineFont := spG.font
	var warmPrevR rune
	var warmPrevG simpleGlyph
	for i, r := range text {
		if !isSimpleASCIIRune(r) {
			return nil
		}
		curG, ok := f.lookupGlyph(r, style, shape)
		if !ok || curG.font != lineFont {
			return nil
		}
		if i > 0 {
			if _, pOk := f.asciiPairAdvance(warmPrevR, r, warmPrevG, curG, style, shape); !pOk {
				return nil
			}
		}
		if r != ' ' {
			if _, pOk := f.asciiPairAdvance(r, ' ', curG, spG, style, shape); !pOk {
				return nil
			}
		}
		warmPrevR = r
		warmPrevG = curG
	}

	gMark, rMark, lMark := len(s.glyphs), len(s.runs), len(s.lines)
	abort := func() []shapedLine {
		s.glyphs = s.glyphs[:gMark]
		s.runs = s.runs[:rMark]
		s.lines = s.lines[:lMark]
		return nil
	}
	allGlyphs := s.glyphRoom(n)
	limit := float64(width) + 1.0/1024

	for start := 0; start < n; {
		end := start
		hasWord := false
		curPen := 0.0
		var prevR rune
		var prevG simpleGlyph

		i := start
		for i < n {
			word := i
			for i < n && text[i] != ' ' {
				i++
			}
			wEnd := i

			// Tentatively place [end, wEnd) to measure exact pen against limit.
			candPen := curPen
			candPrevR := prevR
			candPrevG := prevG
			for k := end; k < wEnd; k++ {
				r := text[k]
				curG := f.ascii[r-simpleASCIIStart]
				if k > start {
					adv := f.pairs[candPrevR-simpleASCIIStart][r-simpleASCIIStart].advance
					candPen += float64(adv)
					allGlyphs[k-1].Advance = adv
				}
				allGlyphs[k] = Glyph{Font: lineFont, ID: curG.id, X: float32(candPen), Cluster: k}
				candPrevR = r
				candPrevG = curG
			}

			var wordEndPen float64
			if wEnd == word {
				wordEndPen = candPen
			} else if wEnd < n {
				lastAdv := f.pairs[candPrevR-simpleASCIIStart][' '-simpleASCIIStart].advance
				wordEndPen = candPen + float64(lastAdv)
			} else {
				wordEndPen = candPen + float64(candPrevG.advance)
			}

			fits := wordEndPen <= limit
			if !fits {
				if !hasWord || !plainWord(text[word:wEnd]) {
					return abort()
				}
				break
			}

			// Word fits on this line: consume trailing spaces after [word, wEnd).
			curPen = candPen
			prevR = candPrevR
			prevG = candPrevG
			if wEnd > word {
				hasWord = true
			}
			for i < n && text[i] == ' ' {
				k := i
				if k > start {
					adv := f.pairs[prevR-simpleASCIIStart][' '-simpleASCIIStart].advance
					curPen += float64(adv)
					allGlyphs[k-1].Advance = adv
				}
				allGlyphs[k] = Glyph{Font: lineFont, ID: spG.id, X: float32(curPen), Cluster: k}
				prevR = ' '
				prevG = spG
				i++
			}
			end = i
		}

		if end == start {
			return abort()
		}
		if end < n {
			allGlyphs[end-1].Advance = spG.advance
		} else {
			allGlyphs[end-1].Advance = prevG.advance
		}
		runs := s.addRun(len(s.runs), shapedRun{
			font:   lineFont,
			start:  start,
			end:    end,
			glyphs: allGlyphs[start:end],
		})
		s.addLine(lMark, shapedLine{start: start, end: end, runs: runs})
		start = end
	}

	lines := s.lines[lMark:len(s.lines):len(s.lines)]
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
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for li := range a {
		la, lb := &a[li], &b[li]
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
	}
	return true
}

func languageShapesUTF8(s, lang string) bool {
	if lang == "" {
		return false
	}
	base, _, _ := strings.Cut(strings.ToLower(lang), "-")
	base, _, _ = strings.Cut(base, "_")
	switch base {
	case "tr", "az", "crh", "tt", "kk", "ba", "nl", "pl", "ca":
		return true
	}
	limit := rune(0xFF)
	if writesHan(lang) {
		limit = 0x7F
	}
	for i := 0; i < len(s); {
		b := s[i]
		if b < 0x80 {
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && sz == 1 {
			return true
		}
		if r > limit {
			return true
		}
		i += sz
	}
	return false
}

func isASCIIWordBoundChar(b byte) bool {
	return b == '(' || b == '[' || b == '{' || b == '"' || b == '\''
}

func isASCIIWordCloseChar(b byte) bool {
	return b == '.' || b == ',' || b == ';' || b == ':' || b == '!' || b == '?' ||
		b == ')' || b == ']' || b == '}' || b == '"' || b == '\''
}

func isPlainASCIIWord(word string) bool {
	i, n := 0, len(word)
	for i < n && isASCIIWordBoundChar(word[i]) {
		i++
	}
	for n > i && isASCIIWordCloseChar(word[n-1]) {
		n--
	}
	if i == n {
		return false
	}
	for k := i; k < n; k++ {
		c := word[k]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '\'') {
			return false
		}
	}
	return true
}

func canFastMeasureParams(p Params, style Style) bool {
	if p.Spans != "" || p.RTL || style.LetterSpacing != 0 || style.Features != "" ||
		p.KeepSpaces || p.Balance || p.Pretty || p.Indent > 0 || p.TruncateStart || p.TruncateMiddle {
		return false
	}
	if style.TabSize > 0 && strings.IndexByte(p.Text, '\t') >= 0 {
		return false
	}
	if p.Text != "" && (strings.ContainsRune(p.Text, '\u2028') || languageShapesUTF8(p.Text, style.Lang)) {
		return false
	}
	return true
}

// measureText measures p without building a full Layout or allocating rune/glyph
// slices once f is warmed up.
func (f *simpleRunFont) measureText(p Params, style Style, m lineMetrics, shape shapePlain) (width, height, baseline float32, singleLine, ok bool) {
	if f.disagreed {
		return 0, 0, 0, false, false
	}
	if p.Text == "" {
		lineH := max(m.lineHeight, m.ascent+m.descent)
		base := (lineH-m.ascent-m.descent)/2 + m.ascent
		return 0, lineH, base, true, true
	}

	wrap := !p.NoWrap && p.Width > 0
	limit := float64(p.Width) + 1.0/1024
	var maxW float64
	var totalH float32
	var firstBase float32
	lineCount := 0

	emitLine := func(lineW float64, lineAsc, lineDesc float32) bool {
		if p.MaxLines > 0 && lineCount >= p.MaxLines {
			return false
		}
		if p.MaxLines > 0 && lineCount+1 == p.MaxLines && p.Width > 0 && float32(lineW) > p.Width+1e-3 {
			return false
		}
		lh := max(m.lineHeight, lineAsc+lineDesc)
		if lineCount == 0 {
			firstBase = totalH + (lh-lineAsc-lineDesc)/2 + lineAsc
		}
		totalH += lh
		if lineW > maxW {
			maxW = lineW
		}
		lineCount++
		return true
	}

	s := p.Text
	for start := 0; start <= len(s); {
		relEnd := strings.IndexByte(s[start:], '\n')
		var end int
		if relEnd < 0 {
			end = len(s)
		} else {
			end = start + relEnd
		}
		para := s[start:end]
		if len(para) > 0 && para[len(para)-1] == '\r' {
			para = para[:len(para)-1]
		}
		if para == "" {
			if !emitLine(0, m.ascent, m.descent) {
				return 0, 0, 0, false, false
			}
			start = end + 1
			continue
		}

		// Single-line / unwrapped paragraph walk.
		if !wrap {
			pen := 0.0
			trimmedW := 0.0
			lineAsc := m.ascent
			lineDesc := m.descent
			prevR := rune(-1)
			var prevG simpleGlyph
			var prevNonSpaceR rune = -1
			var prevNonSpacePenBefore float64
			for i := 0; i < len(para); {
				r, sz, rOk := nextSimpleRune(para[i:])
				if !rOk {
					return 0, 0, 0, false, false
				}
				if r == 'f' && i+1 < len(para) && (para[i+1] == 'f' || para[i+1] == 'i' || para[i+1] == 'l') {
					return 0, 0, 0, false, false
				}
				curG, gOk := f.lookupGlyph(r, style, shape)
				if !gOk || curG.font == nil {
					return 0, 0, 0, false, false
				}
				if curG.font.Ascent > lineAsc {
					lineAsc = curG.font.Ascent
				}
				if curG.font.Descent > lineDesc {
					lineDesc = curG.font.Descent
				}
				if prevR >= 0 {
					adv := prevG.advance
					if isSimpleASCIIRune(prevR) && isSimpleASCIIRune(r) && prevG.font == curG.font {
						var pOk bool
						adv, pOk = f.asciiPairAdvance(prevR, r, prevG, curG, style, shape)
						if !pOk {
							return 0, 0, 0, false, false
						}
					}
					pen += float64(adv)
				}
				if r != ' ' {
					prevNonSpaceR = r
					prevNonSpacePenBefore = pen
					trimmedW = pen + float64(curG.advance)
				} else if prevNonSpaceR >= 0 && prevR == prevNonSpaceR {
					// Keep trailing-glyph pair advance toward the hanging space, matching line()/put().
					trimmedW = prevNonSpacePenBefore + float64(curG.advance)
					if isSimpleASCIIRune(prevNonSpaceR) && prevG.font == curG.font {
						if pairAdv, pOk := f.asciiPairAdvance(prevNonSpaceR, ' ', prevG, curG, style, shape); pOk {
							trimmedW = prevNonSpacePenBefore + float64(pairAdv)
						}
					}
				}
				prevR = r
				prevG = curG
				i += sz
			}
			if !emitLine(trimmedW, lineAsc, lineDesc) {
				return 0, 0, 0, false, false
			}
			start = end + 1
			continue
		}

		// Wrapped paragraph walk: break at ' ' boundaries for plain words matching CoreText.
		spG, spOk := f.lookupGlyph(' ', style, shape)
		if !spOk || spG.font == nil {
			return 0, 0, 0, false, false
		}

		hasWord := false
		pen := 0.0
		trimmedW := 0.0
		lineAsc := m.ascent
		lineDesc := m.descent
		prevR := rune(-1)
		var prevG simpleGlyph
		pendingSpaces := 0

		resetLine := func() {
			hasWord = false
			pen = 0
			trimmedW = 0
			lineAsc = m.ascent
			lineDesc = m.descent
			prevR = -1
			prevG = simpleGlyph{}
			pendingSpaces = 0
		}

		for i := 0; i < len(para); {
			if para[i] == ' ' {
				pendingSpaces++
				i++
				continue
			}
			wStart := i
			for i < len(para) && para[i] != ' ' {
				i++
			}
			word := para[wStart:i]

			// Measure word both appended after pendingSpaces (on current line) and fresh at line start.
			var joinPen float64
			joinPrevR, joinPrevG := prevR, prevG
			if hasWord {
				joinPen = pen
				for sIdx := 0; sIdx < pendingSpaces; sIdx++ {
					adv := joinPrevG.advance
					if isSimpleASCIIRune(joinPrevR) && joinPrevG.font == spG.font {
						var pOk bool
						adv, pOk = f.asciiPairAdvance(joinPrevR, ' ', joinPrevG, spG, style, shape)
						if !pOk {
							return 0, 0, 0, false, false
						}
					}
					joinPen += float64(adv)
					joinPrevR = ' '
					joinPrevG = spG
				}
			} else if pendingSpaces > 0 {
				// Leading spaces on a line contribute to pen if line starts with space.
				for sIdx := 0; sIdx < pendingSpaces; sIdx++ {
					if joinPrevR >= 0 {
						adv := joinPrevG.advance
						if isSimpleASCIIRune(joinPrevR) && joinPrevG.font == spG.font {
							var pOk bool
							adv, pOk = f.asciiPairAdvance(joinPrevR, ' ', joinPrevG, spG, style, shape)
							if !pOk {
								return 0, 0, 0, false, false
							}
						}
						joinPen += float64(adv)
					}
					joinPrevR = ' '
					joinPrevG = spG
				}
			}

			wAsc := lineAsc
			wDesc := lineDesc
			wordAlonePen := 0.0
			wordAloneTrimW := 0.0
			var waPrevR rune = -1
			var waPrevG simpleGlyph
			waAsc := m.ascent
			waDesc := m.descent

			for wi := 0; wi < len(word); {
				r, sz, rOk := nextSimpleRune(word[wi:])
				if !rOk {
					return 0, 0, 0, false, false
				}
				if r == 'f' && wi+1 < len(word) && (word[wi+1] == 'f' || word[wi+1] == 'i' || word[wi+1] == 'l') {
					return 0, 0, 0, false, false
				}
				curG, gOk := f.lookupGlyph(r, style, shape)
				if !gOk || curG.font == nil {
					return 0, 0, 0, false, false
				}
				if curG.font.Ascent > wAsc {
					wAsc = curG.font.Ascent
				}
				if curG.font.Descent > wDesc {
					wDesc = curG.font.Descent
				}
				if curG.font.Ascent > waAsc {
					waAsc = curG.font.Ascent
				}
				if curG.font.Descent > waDesc {
					waDesc = curG.font.Descent
				}
				if joinPrevR >= 0 {
					adv := joinPrevG.advance
					if isSimpleASCIIRune(joinPrevR) && isSimpleASCIIRune(r) && joinPrevG.font == curG.font {
						var pOk bool
						adv, pOk = f.asciiPairAdvance(joinPrevR, r, joinPrevG, curG, style, shape)
						if !pOk {
							return 0, 0, 0, false, false
						}
					}
					joinPen += float64(adv)
				}
				joinPrevR = r
				joinPrevG = curG

				if waPrevR >= 0 {
					adv := waPrevG.advance
					if isSimpleASCIIRune(waPrevR) && isSimpleASCIIRune(r) && waPrevG.font == curG.font {
						var pOk bool
						adv, pOk = f.asciiPairAdvance(waPrevR, r, waPrevG, curG, style, shape)
						if !pOk {
							return 0, 0, 0, false, false
						}
					}
					wordAlonePen += float64(adv)
				}
				waPrevR = r
				waPrevG = curG
				wordAloneTrimW = wordAlonePen + float64(curG.advance)
				wi += sz
			}
			joinTrimW := joinPen + float64(joinPrevG.advance)

			if joinTrimW <= limit {
				pen = joinPen
				trimmedW = joinTrimW
				lineAsc = wAsc
				lineDesc = wDesc
				prevR = joinPrevR
				prevG = joinPrevG
				pendingSpaces = 0
				hasWord = true
				continue
			}

			// Word overflows current line. If not a plain ASCII word or nothing placed yet, fall back.
			if !hasWord || pendingSpaces == 0 || !isPlainASCIIWord(word) || wordAloneTrimW > limit {
				return 0, 0, 0, false, false
			}
			// Finalize previous line. Pairwise trailing-char -> space advance matches CoreText trim.
			endW := trimmedW
			if prevR >= 0 && isSimpleASCIIRune(prevR) && prevG.font == spG.font {
				if pairAdv, pOk := f.asciiPairAdvance(prevR, ' ', prevG, spG, style, shape); pOk {
					endW = pen + float64(pairAdv)
				}
			}
			if !emitLine(endW, lineAsc, lineDesc) {
				return 0, 0, 0, false, false
			}
			resetLine()
			pen = wordAlonePen
			trimmedW = wordAloneTrimW
			lineAsc = waAsc
			lineDesc = waDesc
			prevR = waPrevR
			prevG = waPrevG
			hasWord = true
		}

		// Trailing spaces at end of paragraph hang cleanly.
		if !hasWord && pendingSpaces > 0 {
			// Paragraph of only spaces: line is trimmed to 0 width, keeps font metrics.
			trimmedW = 0
		}
		if !emitLine(trimmedW, lineAsc, lineDesc) {
			return 0, 0, 0, false, false
		}
		start = end + 1
	}

	return float32(maxW), totalH, firstBase, lineCount <= 1, true
}

func nextSimpleRune(s string) (r rune, sz int, ok bool) {
	b := s[0]
	if b < 0x80 {
		if !isSimpleASCIIRune(rune(b)) {
			return 0, 0, false
		}
		return rune(b), 1, true
	}
	r, sz = utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && sz == 1 {
		return 0, 0, false
	}
	if !isSimpleCJKRune(r) {
		return 0, 0, false
	}
	return r, sz, true
}
