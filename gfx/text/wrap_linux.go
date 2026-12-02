//go:build linux && !android && (amd64 || arm64)

package text

import (
	"math"
	"slices"
)

// Pango's wrapping from one line (wrap.go). Pango lays a text out again at each
// width, itemizing and shaping it anew. A plain Latin text wrapped across
// widths is shaped once into one line instead, kept while frames wrap it, and
// its lines take their glyphs from it. A line Pango could break otherwise has
// the whole text laid out by Pango.

// pangoWholeKey is a text of a style (pangoStyleKey), which its hash stands for.
type pangoWholeKey struct {
	style pangoStyleKey
	text  uint64
}

// keptWhole is a text shaped into one line, nil when it does not come out
// as one run with a glyph for each rune, kept across frames.
type keptWhole struct {
	text  []rune
	whole *shapedWhole
	used  uint64
}

// keptWholeFrames is how many frames a text stays kept unused.
const keptWholeFrames = 8

// wrapsFromWhole reports whether text of a style and spans, wrapped to width
// in a direction, may be wrapped from its one line.
func wrapsFromWhole(text []rune, style Style, spans []Span, width float32, rtl, wholeWords bool) bool {
	return width > 0 && len(text) < longParagraphThreshold && len(spans) == 0 && !rtl && !wholeWords && style.tabStop <= 0 && style.LetterSpacing == 0 && style.Features == "" &&
		!keepsAnyWords(style.Lang, nil) && plainLatin(text) && !languageShapes(text, style.Lang)
}

// wrapWhole wraps text from its one line, or returns nil for Pango to wrap it.
func (e *pangoEngine) wrapWhole(text []rune, style Style, width float32) []shapedLine {
	sk := makePangoStyleKey(style)
	f := e.wrapFonts[sk]
	if f == nil {
		f = &wrapFont{}
		e.wrapFonts[sk] = f
	}
	if f.disagreed {
		return nil
	}
	key := pangoWholeKey{sk, textHash(e.textSeed, text)}
	kept := e.wholes[key]
	if kept == nil || !slices.Equal(kept.text, text) {
		kept = &keptWhole{text: slices.Clone(text), whole: e.shapeWhole(text, style)}
		e.wholes[key] = kept
	}
	kept.used = e.frame
	w := kept.whole
	if w == nil {
		return nil
	}
	if !f.spaceKnown {
		f.spaceKnown = true
		f.space = -1
		if id, sw := e.space(w.font.native, ' '); id != pangoGlyphEmpty {
			f.space = float32(sw) / pangoScale
		}
	}
	if f.space < 0 {
		return nil
	}
	n := len(text)
	// Pango wraps to ceil(width * pangoScale) in Pango units.
	limit := math.Ceil(float64(width)*pangoScale) / pangoScale
	var lines []shapedLine
	mark := len(e.lines)
	for start := 0; start < n; {
		end, pen, plain := start, w.pens[start], true
		last := rune(0)
		for i := start; i < n; {
			word := i
			for i < n && text[i] != ' ' {
				i++
			}
			j := i
			for j < n && text[j] == ' ' {
				j++
			}
			// Pango only strips the single trailing break space before a wrap;
			// extra spaces before a break and trailing spaces at end-of-text count.
			measureEnd := i
			if j == n {
				measureEnd = j
			} else if j > i+1 {
				measureEnd = j - 1
			}
			fits := w.pens[measureEnd]-pen <= limit
			plain = plainWord(text[word:i])
			if !fits {
				break
			}
			if i > word {
				last = text[i-1]
			}
			end = j
			i = j
		}
		if end == start || end < n && (!plain || !breaksAcross(last, text[end])) {
			return nil
		}
		glyphs := e.glyphRoom(end - start)
		for i := start; i < end; i++ {
			glyphs[i-start] = Glyph{Font: w.font, ID: w.ids[i], X: float32(w.pens[i] - pen), Advance: w.advances[i], Cluster: i}
		}
		// Pango empties the single trailing space ending a wrapped line and
		// layoutLines restores it with the unrounded HarfBuzz space advance.
		if end < n && text[end-1] == ' ' {
			glyphs[end-1-start].Advance = f.space
		}
		runs := e.addRun(len(e.shapeScratch.runs), shapedRun{font: w.font, start: start, end: end, glyphs: glyphs})
		lines = e.addLine(mark, shapedLine{start: start, end: end, runs: runs})
		start = end
	}
	f.lines++
	if f.checked < wrapCheckedFirst || f.lines%wrapCheckedEvery == 0 {
		shaped := e.layoutLines(text, style, nil, width, false, false, nil)
		if !sameLines(lines, shaped) {
			f.disagreed = true
			return shaped
		}
		f.checked++
	}
	return lines
}

// breaksAcross reports whether a line surely breaks at the spaces between a
// word ending with last and one starting with next, both plain, following
// UAX #14 (LB14 and LB15).
func breaksAcross(last, next rune) bool {
	switch last {
	case '(', '[', '{':
		return false
	case '"', '\'':
		return next != '(' && next != '[' && next != '{'
	}
	return true
}

// shapeWhole shapes text into one line, or returns nil if it does not come out
// in one run with one glyph per rune from left to right.
func (e *pangoEngine) shapeWhole(text []rune, style Style) *shapedWhole {
	lines := e.layoutLines(text, style, nil, 0, false, false, nil)
	n := len(text)
	if len(lines) != 1 || len(lines[0].runs) != 1 || lines[0].runs[0].font == nil {
		return nil
	}
	run := lines[0].runs[0]
	if run.start != 0 || run.end != n || len(run.glyphs) != n {
		return nil
	}
	font := run.font
	w := &shapedWhole{font: font, ids: make([]uint32, n), advances: make([]float32, n), pens: make([]float64, n+1)}
	for i, g := range run.glyphs {
		if g.Cluster != i || g.Y != 0 || g.RTL || g.Font != font {
			return nil
		}
		w.ids[i], w.advances[i], w.pens[i] = g.ID, g.Advance, float64(g.X)
	}
	w.pens[n] = w.pens[n-1] + float64(w.advances[n-1])
	return w
}
