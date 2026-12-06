package ui

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/canvas"
)

// TextSpan describes one styled text segment inside RichText.
// A zero Color inherits the text node's base Fg color.
type TextSpan struct {
	Text  string
	Color Color
}

// RichText creates a retained nodeText leaf concatenating spans and attaching
// per-rune foreground color spans while supporting all standard text modifiers.
func RichText(c *Ctx, spans ...TextSpan) Handle {
	h := newHandle(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	ct := v.allocColdText(n)
	ct.node = h.id

	if ex := v.coldTextExtraOf(ct); ex != nil {
		if ex.st != nil {
			ex.st.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
			ex.st = nil
			ct.invalidate()
		}
		if ex.src != nil {
			ex.src.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
			ex.src = nil
			ex.lastSrcVer = 0
			ct.invalidate()
		}
	}

	plain, colorSpans := buildRichTextSpans(spans)

	var dirtyFlags uint8
	if ct.str != plain {
		ct.str = plain
		ct.invalidate()
		dirtyFlags |= nodeDirtyLayout | nodeDirtyCommit
	}
	var curSpans []canvas.TextColorSpan
	if ex := v.coldTextExtraOf(ct); ex != nil {
		curSpans = ex.spans
	}
	if !slices.Equal(curSpans, colorSpans) {
		if len(colorSpans) == 0 {
			if ex := v.coldTextExtraOf(ct); ex != nil {
				ex.spans = ex.spans[:0]
			}
		} else {
			ex := v.allocColdTextExtra(ct)
			ex.spans = append(ex.spans[:0], colorSpans...)
		}
		ct.dirty = true
		dirtyFlags |= nodeDirtyCommit
	}
	if ct.dirty && dirtyFlags == 0 {
		dirtyFlags = nodeDirtyLayout | nodeDirtyCommit
	}
	if dirtyFlags != 0 {
		v.markNodeDirty(h.id, dirtyFlags)
	}
	return h
}

func buildRichTextSpans(spans []TextSpan) (string, []canvas.TextColorSpan) {
	if len(spans) == 0 {
		return "", nil
	}
	if len(spans) == 1 {
		s := spans[0]
		if s.Text == "" {
			return "", nil
		}
		if s.Color == (Color{}) {
			return s.Text, nil
		}
		nRunes := utf8.RuneCountInString(s.Text)
		if nRunes == 0 {
			return s.Text, nil
		}
		return s.Text, []canvas.TextColorSpan{{
			Start:      0,
			End:        nRunes,
			InlineRGBA: s.Color.PackRGBA8(),
		}}
	}

	totalBytes := 0
	for i := range spans {
		totalBytes += len(spans[i].Text)
	}
	if totalBytes == 0 {
		return "", nil
	}

	var b strings.Builder
	b.Grow(totalBytes)
	var outSpans []canvas.TextColorSpan
	runePos := 0
	for i := range spans {
		s := spans[i]
		if s.Text == "" {
			continue
		}
		b.WriteString(s.Text)
		nRunes := utf8.RuneCountInString(s.Text)
		endRune := runePos + nRunes
		if s.Color != (Color{}) && endRune > runePos {
			outSpans = append(outSpans, canvas.TextColorSpan{
				Start:      runePos,
				End:        endRune,
				InlineRGBA: s.Color.PackRGBA8(),
			})
		}
		runePos = endRune
	}
	return b.String(), outSpans
}

// TextStyle sets the full text.Style on a Text/RichText node.
func (h Handle) TextStyle(s text.Style) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			if v.setColdTextStyle(ct, s) {
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

// Font sets the font family on a Text/RichText node.
func (h Handle) Font(family string) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			st := v.textStyleEntry(ct).style
			if st.Family != family {
				st.Family = family
				v.setColdTextStyle(ct, st)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

// FontSize sets the font size in DIPs on a Text/RichText node.
func (h Handle) FontSize(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			st := v.textStyleEntry(ct).style
			if st.Size != dp {
				st.Size = dp
				v.setColdTextStyle(ct, st)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

// Weight sets the font weight (100..900) on a Text/RichText node.
func (h Handle) Weight(weight int) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			st := v.textStyleEntry(ct).style
			if st.Weight != weight {
				st.Weight = weight
				v.setColdTextStyle(ct, st)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

// LineHeight sets the line-height multiplier on a Text/RichText node.
func (h Handle) LineHeight(lh float32) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			st := v.textStyleEntry(ct).style
			if st.LineHeight != lh {
				st.LineHeight = lh
				v.setColdTextStyle(ct, st)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

// LetterSpacing sets per-character spacing in DIPs on a Text/RichText node.
func (h Handle) LetterSpacing(ls float32) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			st := v.textStyleEntry(ct).style
			if st.LetterSpacing != ls {
				st.LetterSpacing = ls
				v.setColdTextStyle(ct, st)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

// Color sets the base foreground color on a Text/RichText node (alias for Fg).
func (h Handle) Color(col Color) Handle {
	return h.Fg(col)
}
