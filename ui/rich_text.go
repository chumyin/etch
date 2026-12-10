package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/hit"
)

type TextSpan struct {
	Text                             string
	Color, Bg                        Color
	Font                             string
	FontSize, LetterSpacing          float32
	Weight                           int
	Italic, Underline, Strikethrough bool
	OnClick                          func(*InputEvent)
}

func RichText(c *Ctx, spans ...TextSpan) Handle {
	var b strings.Builder
	for i := range spans {
		b.WriteString(spans[i].Text)
	}
	h := buildTextNode(c, b.String(), nil, nil, TextStyle{})
	if h.id != 0 {
		if tx := h.c.v.nodeText(h.id); tx != nil {
			if !textSpansVisualEqual(tx.spans, spans) {
				tx.spans, tx.layout, tx.dirty = append(tx.spans[:0], spans...), nil, true
				h.c.v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtySubtreeEmit)
			} else if len(spans) > 0 {
				tx.spans = append(tx.spans[:0], spans...)
			}
			for i := range spans {
				if spans[i].OnClick != nil {
					h.c.v.hdr(h.id).HitFlags |= uint16(hit.FlagPressable)
					h.c.v.hdr(h.id).Flags |= nodeFlagInteractive
					break
				}
			}
		}
	}
	return h
}

func textSpansVisualEqual(a, b []TextSpan) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Text != y.Text || x.Color != y.Color || x.Bg != y.Bg || x.Font != y.Font || x.FontSize != y.FontSize ||
			x.Weight != y.Weight || x.Italic != y.Italic || x.LetterSpacing != y.LetterSpacing || x.Underline != y.Underline || x.Strikethrough != y.Strikethrough {
			return false
		}
	}
	return true
}

func (v *View) dispatchRichTextSpanClick(id NodeID, ie *InputEvent) {
	if v == nil || ie == nil || !v.nodeAlive(id) || v.nodeText(id) == nil || v.nodeText(id).layout == nil {
		return
	}
	tx := v.nodeText(id)
	insets := v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL)
	lx, ly := ie.LocalX-insets.Left, ie.LocalY-insets.Top
	var buf [16]text.Rect
	off := 0
	for i := range tx.spans {
		sp := &tx.spans[i]
		nRunes := utf8.RuneCountInString(sp.Text)
		start, end := off, off+nRunes
		off = end
		if sp.OnClick == nil || nRunes == 0 {
			continue
		}
		for _, r := range tx.layout.AppendSelection(buf[:0], start, end, false) {
			if lx >= r.X && lx <= r.X+r.W && ly >= r.Y && ly <= r.Y+r.H {
				sp.OnClick(ie)
				return
			}
		}
	}
}

func (h Handle) TextStyle(s TextStyle) Handle {
	return h.UpdateTextStyle(func(dst *TextStyle) {
		if h.c.hasEnvTextStyle || h.c.envTextStyleState != nil {
			*dst = mergeTextStyleOver(h.c.effectiveEnvTextStyle(true), s)
		} else {
			*dst = s
		}
	})
}

func (h Handle) UpdateTextStyle(fn func(*TextStyle)) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil && fn != nil && h.c.v.hdr(h.id).Kind == nodeText {
		if tx := h.c.v.nodeText(h.id); tx != nil {
			s := tx.style
			fn(&s)
			if tx.style != s {
				tx.style, tx.layout, tx.dirty = s, nil, true
				h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
			}
		}
	}
	return h
}

func (h Handle) FontSize(dp float32) Handle {
	return h.UpdateTextStyle(func(s *TextStyle) { s.Size = dp })
}
func (h Handle) Weight(weight int) Handle {
	return h.UpdateTextStyle(func(s *TextStyle) { s.Weight = weight })
}
