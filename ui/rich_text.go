package ui

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/canvas"
)

// TextSpan describes one styled text segment inside RichText.
// Zero fields inherit the text node's base style and Fg color.
type TextSpan struct {
	Text          string
	Color         Color
	Bg            Color
	Font          string
	FontSize      float32
	Weight        int
	Italic        bool
	LetterSpacing float32
	Underline     bool
	Strikethrough bool
	OnClick       func(*InputEvent)
}

// RichText creates a retained nodeText leaf concatenating spans and attaching
// per-rune styles, background highlights, decorations, and inline click handlers
// while supporting all standard text modifiers.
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

	plain, colorSpans, bgSpans, decs, encodedSpans, hitSpans := buildRichTextSpans(spans)

	var dirtyFlags uint8
	if ct.str != plain {
		ct.str = plain
		ct.invalidate()
		dirtyFlags |= nodeDirtyLayout | nodeDirtyCommit
	}
	ex := v.coldTextExtraOf(ct)
	var curSpans []canvas.TextColorSpan
	var curBgSpans []canvas.TextBgSpan
	var curDecs []canvas.TextDecorationSpan
	var curEncoded string
	if ex != nil {
		curSpans = ex.spans
		curBgSpans = ex.bgSpans
		curDecs = ex.decs
		curEncoded = ex.encodedSpans
	}
	if curEncoded != encodedSpans {
		if encodedSpans == "" {
			if ex != nil {
				ex.encodedSpans = ""
			}
		} else {
			ex = v.allocColdTextExtra(ct)
			ex.encodedSpans = encodedSpans
		}
		ct.invalidate()
		dirtyFlags |= nodeDirtyLayout | nodeDirtyCommit
	}
	if !slices.Equal(curSpans, colorSpans) {
		if len(colorSpans) == 0 {
			if ex != nil {
				ex.spans = ex.spans[:0]
			}
		} else {
			ex = v.allocColdTextExtra(ct)
			ex.spans = append(ex.spans[:0], colorSpans...)
		}
		ct.dirty = true
		dirtyFlags |= nodeDirtyCommit
	}
	if !slices.Equal(curBgSpans, bgSpans) {
		if len(bgSpans) == 0 {
			if ex != nil {
				ex.bgSpans = ex.bgSpans[:0]
			}
		} else {
			ex = v.allocColdTextExtra(ct)
			ex.bgSpans = append(ex.bgSpans[:0], bgSpans...)
		}
		ct.dirty = true
		dirtyFlags |= nodeDirtyCommit
	}
	if !slices.Equal(curDecs, decs) {
		if len(decs) == 0 {
			if ex != nil {
				ex.decs = ex.decs[:0]
			}
		} else {
			ex = v.allocColdTextExtra(ct)
			ex.decs = append(ex.decs[:0], decs...)
		}
		ct.dirty = true
		dirtyFlags |= nodeDirtyCommit
	}
	if len(hitSpans) == 0 {
		if ex != nil && len(ex.hitSpans) > 0 {
			ex.hitSpans = ex.hitSpans[:0]
		}
	} else {
		ex = v.allocColdTextExtra(ct)
		ex.hitSpans = append(ex.hitSpans[:0], hitSpans...)
		v.setNodeSpanClick(h.id, true)
	}
	if ct.dirty && dirtyFlags == 0 {
		dirtyFlags = nodeDirtyLayout | nodeDirtyCommit
	}
	if dirtyFlags != 0 {
		v.markNodeDirty(h.id, dirtyFlags)
	}
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		if v.setColdTextStyle(ct, c.effectiveEnvTextStyle(true)) {
			ct.invalidate()
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
	}
	if c != nil && (c.hasEnvFg || c.envFgState != nil) {
		if fg, ok := c.effectiveEnvFg(true); ok {
			h = h.Fg(fg)
		}
	}
	return h
}

func buildRichTextSpans(spans []TextSpan) (
	plain string,
	colorSpans []canvas.TextColorSpan,
	bgSpans []canvas.TextBgSpan,
	decs []canvas.TextDecorationSpan,
	encodedSpans string,
	hitSpans []textHitSpan,
) {
	if len(spans) == 0 {
		return "", nil, nil, nil, "", nil
	}

	totalBytes := 0
	nonEmptyCount := 0
	lastIdx := 0
	hasStyle := false
	for i := range spans {
		s := &spans[i]
		if s.Text == "" {
			continue
		}
		totalBytes += len(s.Text)
		nonEmptyCount++
		lastIdx = i
		if s.Font != "" || s.FontSize > 0 || s.Weight > 0 || s.Italic || s.LetterSpacing != 0 {
			hasStyle = true
		}
	}
	if totalBytes == 0 {
		return "", nil, nil, nil, "", nil
	}

	if nonEmptyCount == 1 {
		plain = spans[lastIdx].Text
	} else {
		var b strings.Builder
		b.Grow(totalBytes)
		for i := range spans {
			if spans[i].Text != "" {
				b.WriteString(spans[i].Text)
			}
		}
		plain = b.String()
	}

	var styleSpans []text.Span
	if hasStyle {
		styleSpans = make([]text.Span, 0, nonEmptyCount)
	}

	runePos := 0
	for i := range spans {
		s := &spans[i]
		if s.Text == "" {
			continue
		}
		nRunes := utf8.RuneCountInString(s.Text)
		endRune := runePos + nRunes
		if endRune > runePos {
			var fgRGBA uint32
			if s.Color != (Color{}) {
				fgRGBA = s.Color.PackRGBA8()
				colorSpans = append(colorSpans, canvas.TextColorSpan{
					Start:      runePos,
					End:        endRune,
					InlineRGBA: fgRGBA,
				})
			}
			if s.Bg != (Color{}) {
				bgSpans = append(bgSpans, canvas.TextBgSpan{
					Start:      runePos,
					End:        endRune,
					InlineRGBA: s.Bg.PackRGBA8(),
				})
			}
			if s.Underline {
				decs = append(decs, canvas.TextDecorationSpan{
					Start:      runePos,
					End:        endRune,
					Kind:       text.Underline,
					InlineRGBA: fgRGBA,
				})
			}
			if s.Strikethrough {
				decs = append(decs, canvas.TextDecorationSpan{
					Start:      runePos,
					End:        endRune,
					Kind:       text.Strikethrough,
					InlineRGBA: fgRGBA,
				})
			}
			if s.OnClick != nil {
				hitSpans = append(hitSpans, textHitSpan{
					start:   runePos,
					end:     endRune,
					onClick: s.OnClick,
				})
			}
			if hasStyle {
				styleSpans = append(styleSpans, text.Span{
					End:           endRune,
					Family:        s.Font,
					Size:          s.FontSize,
					Weight:        s.Weight,
					Italic:        s.Italic,
					LetterSpacing: s.LetterSpacing,
				})
			}
		}
		runePos = endRune
	}
	if len(styleSpans) > 0 {
		encodedSpans = text.EncodeSpans(styleSpans)
	}
	return plain, colorSpans, bgSpans, decs, encodedSpans, hitSpans
}

func (v *View) dispatchRichTextSpanClick(id NodeID, ie *InputEvent) {
	if id == 0 || int(id) >= len(v.nodes) {
		return
	}
	n := &v.nodes[id]
	if n.coldText == 0 {
		return
	}
	ct := &v.coldTexts[n.coldText]
	if ct.block == nil {
		return
	}
	ex := v.coldTextExtraOf(ct)
	if ex == nil || len(ex.hitSpans) == 0 {
		return
	}
	lay := ct.block.Layout()
	if lay == nil {
		return
	}
	insets := v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL)
	lx := ie.LocalX - insets.Left
	ly := ie.LocalY - insets.Top
	var buf [16]text.Rect
	for i := range ex.hitSpans {
		hs := &ex.hitSpans[i]
		if hs.onClick == nil {
			continue
		}
		rects := lay.AppendSelection(buf[:0], hs.start, hs.end, false)
		for j := range rects {
			r := rects[j]
			if lx >= r.X && lx <= r.X+r.W && ly >= r.Y && ly <= r.Y+r.H {
				hs.onClick(ie)
				return
			}
		}
	}
}

// TextStyle sets the full TextStyle on a Text/RichText node.
func (h Handle) TextStyle(s TextStyle) Handle {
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
