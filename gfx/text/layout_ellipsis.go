package text

import (
	"slices"
	"unicode"
)

// ellipsis ends text cut short, unless Params.Ellipsis gives another.
var ellipsis = []rune{'…'}

// ellipsize lays out the paragraph text from rune start on one line ending
// with an ellipsis: as many of its graphemes as fit width with it (all of
// them for 0), or nothing where width leaves no room for the ellipsis
// itself. With Params.TruncateMiddle or TruncateStart the ellipsis stands
// in the middle or at the start of the line instead, where ellipsizeInside
// finds room for it.
func (s *System) ellipsize(text []rune, spans []Span, start int, p Params, width float32, rtl bool) shapedLine {
	mark := markOf(p)
	var ellipsis float32
	if width > 0 {
		ellipsis = s.markWidth(p, mark, rtl)
		if ellipsis > width {
			return shapedLine{start: start, end: start, mark: start}
		}
	}
	if (p.TruncateMiddle || p.TruncateStart) && width > 0 {
		if l, ok := s.ellipsizeInside(text, spans, start, p, width, rtl); ok {
			return l
		}
	}
	e := s.engine()
	if e == nil {
		return shapedLine{start: start, end: start, mark: start}
	}
	rest := text[start:]
	restSpans := spansIn(spans, start, len(text))
	cut := len(rest)
	var cuts []int
	if width > 0 {
		advances := s.clusterAdvances(rest, restSpans, p, rtl)
		var b Boundaries
		b.Reset(rest)
		w := float32(0)
		cut = 0
		// The padding of the spans' pieces before the cut, and the span of
		// the last, which the ellipsis ends.
		pads, k := padded(restSpans), -1
		for cut < len(rest) {
			next := b.NextGrapheme(cut)
			gw := float32(0)
			for _, a := range advances[cut:next] {
				gw += a
			}
			j := k
			if pads {
				if j = spanIndex(restSpans, cut); j != k {
					gw += padEnd(restSpans, k) + padBegin(restSpans, j)
				}
			}
			if w+gw+padEnd(restSpans, j)+ellipsis > width {
				break
			}
			cuts = append(cuts, cut)
			w += gw
			k = j
			cut = next
		}
	}
	for cut > 0 && unicode.IsSpace(rest[cut-1]) {
		cut--
	}
	shapeCut := func(cut int) shapedLine {
		t := append(append(s.ellipsized[:0], rest[:cut]...), mark...)
		s.ellipsized = t
		out := shapedLine{start: start, end: start + cut, mark: start + cut}
		// The ellipsis takes the style of the text it ends.
		tSpans := spansIn(restSpans, 0, cut)
		if n := len(tSpans); n > 0 && tSpans[n-1].End == cut {
			tSpans[n-1].End += len(mark)
		}
		for _, l := range e.shape(t, p.Style, tSpans, 0, rtl, false) {
			for _, run := range l.runs {
				run.start, run.end = start+min(run.start, cut), start+min(run.end, cut)
				for i := range run.glyphs {
					if g := &run.glyphs[i]; g.Cluster >= cut {
						g.Cluster = -1
					} else {
						g.Cluster += start
					}
				}
				out.runs = append(out.runs, run)
			}
		}
		return out
	}
	out := shapeCut(cut)
	if width > 0 {
		for {
			w, pad := linePaddedWidth(out, text, spans, p.KeepSpaces)
			if w+pad <= width+1e-3 {
				break
			}
			if cut == 0 {
				return shapedLine{start: start, end: start, mark: start}
			}
			for len(cuts) > 0 && cuts[len(cuts)-1] >= cut {
				cuts = cuts[:len(cuts)-1]
			}
			if len(cuts) > 0 {
				cut = cuts[len(cuts)-1]
				cuts = cuts[:len(cuts)-1]
			} else {
				cut = 0
			}
			for cut > 0 && unicode.IsSpace(rest[cut-1]) {
				cut--
			}
			out = shapeCut(cut)
		}
	}
	return out
}

// ellipsizeInside lays out the paragraph text from rune start on one line
// with an ellipsis in its middle (Params.TruncateMiddle): as many of the
// graphemes starting it and ending it as fit width with the ellipsis
// between them, each going to the side that is the narrower so far, as
// long as it fits. With Params.TruncateStart the line keeps none of
// those starting it, which puts the ellipsis at its start. The line
// holds the runes the ellipsis hides. It reports false where all of them
// fit, which leaves the ellipsis to end the line.
func (s *System) ellipsizeInside(text []rune, spans []Span, start int, p Params, width float32, rtl bool) (shapedLine, bool) {
	rest := text[start:]
	restSpans := spansIn(spans, start, len(text))
	mark := markOf(p)
	room := width - s.markWidth(p, mark, rtl)
	advances := s.clusterAdvances(rest, restSpans, p, rtl)
	var b Boundaries
	b.Reset(rest)
	g := b.graphemes // the start of each grapheme, then len(rest)
	pads := padded(restSpans)
	// The span of grapheme i, where spans pad their pieces.
	span := func(i int) int {
		if !pads {
			return -1
		}
		return spanIndex(restSpans, g[i])
	}
	// The padding between graphemes of spans j and k: the end of j's piece
	// and the start of k's, or none within a span.
	between := func(j, k int) float32 {
		if j == k {
			return 0
		}
		return padEnd(restSpans, j) + padBegin(restSpans, k)
	}
	advance := func(i int) float32 {
		w := float32(0)
		for _, a := range advances[g[i]:g[i+1]] {
			w += a
		}
		return w
	}
	// The line keeps graphemes [0, head) and [tail, n), as wide as headW
	// and tailW with the padding within them, and those of the spans of
	// head's last and tail's first, hk and tk, around the ellipsis.
	n := len(g) - 1
	head, tail := 0, n
	headW, tailW := float32(0), float32(0)
	hk, tk := -1, -1
	for head < tail {
		hj, tj := span(head), span(tail-1)
		hw := headW + advance(head) + between(hk, hj)
		tw := tailW + advance(tail-1) + between(tj, tk)
		headFits := !p.TruncateStart && hw+tailW+between(hj, tk) <= room
		tailFits := headW+tw+between(hk, tj) <= room
		if headFits && (headW <= tailW || !tailFits) {
			headW, hk, head = hw, hj, head+1
		} else if tailFits {
			tailW, tk, tail = tw, tj, tail-1
		} else {
			break
		}
	}
	shapeInside := func(head, tail int) (shapedLine, bool) {
		// The ellipsis takes the place of the spaces beside it.
		cut, resume := g[head], g[tail]
		for cut > 0 && unicode.IsSpace(rest[cut-1]) {
			cut--
		}
		for resume < len(rest) && unicode.IsSpace(rest[resume]) {
			resume++
		}
		if head == tail || resume == len(rest) {
			return shapedLine{}, false
		}
		t := append(append(append(s.ellipsized[:0], rest[:cut]...), mark...), rest[resume:]...)
		s.ellipsized = t
		// The ellipsis takes the style of the text before it, or of the text
		// after it where it starts the line, as it takes that of the text it
		// ends at the end of one; the text after it keeps its own.
		shift := cut + len(mark)
		tSpans := spansIn(restSpans, 0, cut)
		after := spansIn(restSpans, resume, len(rest))
		if k := len(tSpans); k > 0 && tSpans[k-1].End == cut {
			tSpans[k-1].End = shift
		} else if len(after) > 0 && cut > 0 {
			tSpans = append(tSpans, Span{End: shift})
		}
		for _, sp := range after {
			sp.End += shift
			tSpans = append(tSpans, sp)
		}
		out := shapedLine{start: start, end: len(text), mark: start + cut}
		// A rune of t, as one of the paragraph: those of the ellipsis are at
		// the runes it hides.
		at := func(i int) int {
			if i <= cut {
				return start + i
			}
			return start + resume + max(i-shift, 0)
		}
		if eng := s.engine(); eng != nil {
			for _, l := range eng.shape(t, p.Style, tSpans, 0, rtl, false) {
				for _, run := range l.runs {
					run.start, run.end = at(run.start), at(run.end)
					for i := range run.glyphs {
						if g := &run.glyphs[i]; g.Cluster >= cut && g.Cluster < shift {
							g.Cluster = -1
						} else {
							g.Cluster = at(g.Cluster)
						}
					}
					out.runs = append(out.runs, run)
				}
			}
		}
		return out, true
	}
	for {
		out, ok := shapeInside(head, tail)
		if !ok {
			return shapedLine{}, false
		}
		w, pad := linePaddedWidth(out, text, spans, p.KeepSpaces)
		if w+pad <= width+1e-3 {
			return out, true
		}
		switch {
		case head > 0 && (tail == n || headW >= tailW):
			head--
			headW -= advance(head)
		case tail < n:
			tailW -= advance(tail)
			tail++
		default:
			return shapedLine{}, false
		}
	}
}

// markOf returns the ellipsis of a text, "…" unless Params.Ellipsis gives
// another.
func markOf(p Params) []rune {
	if p.Ellipsis != "" {
		return []rune(p.Ellipsis)
	}
	return ellipsis
}

// markWidth returns the advance of mark, the ellipsis of p, kept for its
// style and direction.
func (s *System) markWidth(p Params, mark []rune, rtl bool) float32 {
	key := markKey{style: p.Style, mark: p.Ellipsis, rtl: rtl}
	w, ok := s.marks[key]
	if !ok {
		if eng := s.engine(); eng != nil {
			for _, l := range eng.shape(mark, p.Style, nil, 0, rtl, false) {
				w = max(w, advance(l))
			}
		}
		if len(s.marks) >= 256 {
			clear(s.marks)
		}
		s.marks[key] = w
	}
	return w
}

// clusterAdvances returns the advance of each cluster of text, shaped on
// one line, at its first rune, in a buffer of the system.
func (s *System) clusterAdvances(text []rune, spans []Span, p Params, rtl bool) []float32 {
	s.advances = slices.Grow(s.advances[:0], len(text))[:len(text)]
	advances := s.advances
	clear(advances)
	eng := s.engine()
	if eng == nil {
		return advances
	}
	for _, l := range eng.shape(text, p.Style, spans, 0, rtl, false) {
		for _, run := range l.runs {
			for _, g := range run.glyphs {
				if g.Cluster >= 0 && g.Cluster < len(text) {
					advances[g.Cluster] += g.Advance
				}
			}
		}
	}
	return advances
}

// advance returns the width a shaped line's glyphs take.
func advance(l shapedLine) float32 {
	var width float32
	for _, run := range l.runs {
		for _, g := range run.glyphs {
			width += g.Advance
		}
	}
	return max(width, 0)
}
