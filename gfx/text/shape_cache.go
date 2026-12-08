package text

import (
	"hash/maphash"
	"slices"
	"unicode"
	"unsafe"
)

const (
	maxShapeCachePara    = 4096
	maxShapeCacheEntries = 4096
)

type shapeCacheFontKey struct {
	font          uintptr
	italic        bool
	letterSpacing float32
	features      string
	lang          string
}

type shapeSegKey struct {
	shapeCacheFontKey
	hash uint64
}

type shapeSegRun struct {
	font   *Font
	start  int
	end    int
	glyphs []Glyph
}

type shapeSegEntry struct {
	runes       []rune
	runs        []shapeSegRun
	fullWidth   float64
	trimWidth   float64
	hasNonSpace bool
	glyphCount  int
	used        uint64
}

type shapeCacheFont struct {
	lines, checked uint64
	disagreed      bool
}

type segSpan struct {
	start int
	end   int
}

type segLinePlan struct {
	startSeg   int
	endSeg     int
	glyphCount int
}

type segmentShapeCache struct {
	fonts   map[shapeCacheFontKey]*shapeCacheFont
	entries map[shapeSegKey][]*shapeSegEntry
	count   int
	frame   uint64

	spansScratch []*shapeSegEntry
	spansIdx     []segSpan
	linePlans    []segLinePlan
}

func hashRunes(seed maphash.Seed, rs []rune) uint64 {
	if len(rs) == 0 {
		return 0
	}
	return maphash.Bytes(seed, unsafe.Slice((*byte)(unsafe.Pointer(&rs[0])), len(rs)*4))
}

func isBreakableScriptRune(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || // CJK Unified Ideographs
		(r >= 0x3400 && r <= 0x4DBF) || // CJK Extension A
		(r >= 0x3040 && r <= 0x30FF) // Hiragana & Katakana
}

func isLineSpace(r rune) bool {
	return r == ' '
}

func appendBreakSegments(dst []segSpan, text []rune, it func(yield func(start, end int))) []segSpan {
	dst = dst[:0]
	it(func(start, end int) {
		if end <= start {
			return
		}
		if len(dst) > 0 {
			prev := &dst[len(dst)-1]
			prevLast := text[prev.end-1]
			curFirst := text[start]
			// Coalesce adjacent non-space, non-CJK sub-segments (e.g. hyphenated compounds)
			// so intra-word kerning matches full-line shaping cleanly.
			if prevLast != ' ' && (!isBreakableScriptRune(prevLast) || !isBreakableScriptRune(curFirst)) {
				prev.end = end
				return
			}
		}
		dst = append(dst, segSpan{start: start, end: end})
	})
	return dst
}

func isCJKPunct(r rune) bool {
	return (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF60) || (r >= 0xFE10 && r <= 0xFE6F)
}

func canSegmentShapeCache(text []rune, style Style, spans []Span, width float32, rtl, wholeWords bool) bool {
	if width <= 0 || len(text) == 0 || len(text) > maxShapeCachePara || len(spans) > 0 ||
		rtl || wholeWords || style.tabStop > 0 || keepsAnyWords(style.Lang, nil) {
		return false
	}
	for _, r := range text {
		// Delegate control chars, tabs, combining/Bidi formatting, and contextual CJK punctuation
		// squeezing (palt/chws) to the full system shaper.
		if r < 0x20 || r == '\t' || isCJKPunct(r) || unicode.In(r, unicode.Cf, unicode.Bidi_Control) {
			return false
		}
	}
	return true
}

func (c *segmentShapeCache) lookup(key shapeSegKey, runes []rune) *shapeSegEntry {
	for _, ent := range c.entries[key] {
		if slices.Equal(ent.runes, runes) {
			ent.used = c.frame
			return ent
		}
	}
	return nil
}

func (c *segmentShapeCache) insert(key shapeSegKey, ent *shapeSegEntry) {
	if c.entries == nil {
		c.entries = make(map[shapeSegKey][]*shapeSegEntry, 256)
	}
	if c.count >= maxShapeCacheEntries {
		clear(c.entries)
		c.count = 0
	}
	ent.used = c.frame
	c.entries[key] = append(c.entries[key], ent)
	c.count++
}

func (c *segmentShapeCache) release() {
	if c.entries != nil {
		clear(c.entries)
		c.count = 0
	}
}
