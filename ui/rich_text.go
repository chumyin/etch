package ui

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/text"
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
	n := v.nodes.at(int(h.id))
	ct.node = h.id

			ex.st = nil
			ct.invalidate()
		}
	}

	plain, colorSpans, bgSpans, decs, encodedSpans, hitSpans := buildRichTextSpans(spans)

	var dirtyFlags uint8
	if ct.str != plain {
		ct.str = plain
		ct.invalidate()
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
	}
	if !slices.Equal(curSpans, colorSpans) {
		if len(colorSpans) == 0 {
			if ex != nil {
				ex.spans = ex.spans[:0]
			}
		} else {
	}
	if !slices.Equal(curBgSpans, bgSpans) {
		if len(bgSpans) == 0 {
			if ex != nil {
				ex.bgSpans = ex.bgSpans[:0]
			}
		} else {
	}
	if !slices.Equal(curDecs, decs) {
		if len(decs) == 0 {
			if ex != nil {
				ex.decs = ex.decs[:0]
			}
		} else {
	}
	if len(hitSpans) == 0 {
		if ex != nil && len(ex.hitSpans) > 0 {
			ex.hitSpans = ex.hitSpans[:0]
		}
	} else {
	}
	if dirtyFlags != 0 {
		v.markNodeDirty(h.id, dirtyFlags)
	}
	var baseStyle TextStyle
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		baseStyle = c.effectiveEnvTextStyle(true)
	}
	if v.setColdTextStyle(ct, baseStyle) {
		ct.invalidate()
	}
	if c != nil && (c.hasEnvFg || c.envFgState != nil) {
		if fg, ok := c.effectiveEnvFg(true); ok {
			h = h.Fg(fg)
		}
	}
	return h
}

func (v *View) dispatchRichTextSpanClick(id NodeID, ie *InputEvent) {
	if id == 0 || int(id) >= v.nodes.len() {
		return
	}
	n := v.nodes.at(int(id))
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

// TextStyle sets the TextStyle on a Text, TextState, or RichText node.
// When an enclosing EnvTextStyle is active, non-zero fields of s merge over it
// (matching ui.Text and ui.TextState constructors). Use UpdateTextStyle when you
// need to clear inherited fields explicitly (e.g. Italic = false, LetterSpacing = 0).
func (h Handle) TextStyle(s TextStyle) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			if h.c != nil && (h.c.hasEnvTextStyle || h.c.envTextStyleState != nil) {
				s = mergeTextStyleOver(h.c.effectiveEnvTextStyle(true), s)
			}
			}
		}
	}
	return h
}

// UpdateTextStyle edits the current resolved TextStyle of a Text, TextState, or
// RichText node in place on a stack copy and interns the result once. Preserves
// inherited and previously set fields while allowing explicit zero assignments
// (such as s.Italic = false or s.LetterSpacing = 0).
func (h Handle) UpdateTextStyle(fn func(*TextStyle)) Handle {
	if h.id != 0 && fn != nil {
		v := h.c.v
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			}
		}
	}
	return h
}

// FontSize sets the font size in DIPs on a Text, TextState, or RichText node.
func (h Handle) FontSize(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			}
		}
	}
	return h
}

// Weight sets the font weight (100..900) on a Text, TextState, or RichText node.
func (h Handle) Weight(weight int) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			}
		}
	}
	return h
}
