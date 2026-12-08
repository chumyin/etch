package ui

import (
	"unicode"

	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/clipboard"
	"github.com/ekesti/etch/sys/input"
)

var defaultSelectionColor = RGBA(0.24, 0.52, 0.96, 0.35)

type SelectableOpts struct {
	SelectionColor Color
	OnCopy         func(selected string)
	WriteClipboard func(string)
}

func chainInputCB(slot *func(*InputEvent), fn func(*InputEvent)) {
	prev := *slot
	*slot = func(ev *InputEvent) {
		if prev != nil {
			prev(ev)
		}
		fn(ev)
	}
}

func (h Handle) Selectable(opts ...SelectableOpts) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	textID := h.findSelectableTextNode(h.id)
	if textID == 0 {
		return h
	}
	var o SelectableOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if tx := v.texts[textID]; tx != nil {
		tx.selectable = true
	}
	h = h.Cursor(input.CursorText).Focusable()
	in := v.ensureInteract(h.id)
	var anchor int
	var dragging bool
	in.input.Opaque, in.opaque, in.hasInput = true, true, true
	v.headers[h.id].HitFlags |= uint16(hit.FlagOpaque)
	v.headers[h.id].Flags |= nodeFlagInteractive

	endDrag := func(ev *InputEvent) {
		if dragging {
			dragging = false
			ev.ReleaseCapture()
		}
	}
	chainInputCB(&in.input.OnPointerDown, func(ev *InputEvent) {
		pos, ok := textRuneAtLocalPoint(v, textID, h.id, ev.LocalX, ev.LocalY)
		if ev.Button != 0 || !ok {
			return
		}
		v.setFocusedNode(h.id, FocusOpts{}, false)
		runes := []rune(textStringOf(v, textID))
		if dragging = ev.Clicks < 2; ev.Clicks >= 3 {
			setNodeSelectionRange(v, textID, 0, len(runes))
		} else if ev.Clicks == 2 {
			s, e := wordRangeAt(runes, pos)
			setNodeSelectionRange(v, textID, s, e)
		} else {
			anchor = pos
			setNodeSelectionRange(v, textID, pos, pos)
			ev.SetCapture()
		}
		ev.PreventDefault()
	})
	chainInputCB(&in.input.OnPointerMove, func(ev *InputEvent) {
		if pos, ok := textRuneAtLocalPoint(v, textID, h.id, ev.LocalX, ev.LocalY); dragging && ok {
			setNodeSelectionRange(v, textID, anchor, pos)
		}
	})
	chainInputCB(&in.input.OnPointerUp, endDrag)
	chainInputCB(&in.input.OnPointerCancel, endDrag)
	chainInputCB(&in.input.OnKeyDown, func(ev *InputEvent) {
		if ev == nil || ev.Handled() || ev.Mods&(input.ModCtrl|input.ModSuper) == 0 {
			return
		}
		if ev.Key == input.KeyA {
			setNodeSelectionRange(v, textID, 0, len([]rune(textStringOf(v, textID))))
			ev.PreventDefault()
		} else if ev.Key == input.KeyC {
			if sel := selectedTextString(v, textID); sel != "" {
				if o.WriteClipboard != nil {
					o.WriteClipboard(sel)
				} else {
					func() { defer func() { _ = recover() }(); clipboard.WriteText(sel) }()
				}
				if o.OnCopy != nil {
					o.OnCopy(sel)
				}
				ev.PreventDefault()
			}
		}
	})
	return h
}

func (h Handle) findSelectableTextNode(root NodeID) NodeID {
	v := h.c.v
	if !v.nodeAlive(root) || v.headers[root].Kind == nodeText {
		if v.nodeAlive(root) {
			return root
		}
		return 0
	}
	for c := v.headers[root].FirstChild; c != 0; c = v.headers[c].NextSibling {
		if found := h.findSelectableTextNode(c); found != 0 {
			return found
		}
	}
	return 0
}

func setNodeSelectionRange(v *View, textID NodeID, start, end int) {
	tx := v.texts[textID]
	if tx == nil {
		return
	}
	if start > end {
		start, end = end, start
	}
	if hasSel := end > start; tx.selStart != start || tx.selEnd != end || tx.hasSel != hasSel {
		tx.selStart, tx.selEnd, tx.hasSel = start, end, hasSel
		v.markNodeDirty(textID, nodeDirtySubtreeEmit)
	}
}

func textStringOf(v *View, textID NodeID) string {
	tx := v.texts[textID]
	if tx == nil {
		return ""
	}
	if tx.st != nil {
		return tx.st.Peek()
	}
	if tx.src != nil {
		return tx.src.String()
	}
	return tx.str
}

func selectedTextString(v *View, textID NodeID) string {
	tx := v.texts[textID]
	if tx == nil || !tx.hasSel || tx.selEnd <= tx.selStart {
		return ""
	}
	runes := []rune(textStringOf(v, textID))
	if s, e := max(0, tx.selStart), min(len(runes), tx.selEnd); e > s {
		return string(runes[s:e])
	}
	return ""
}

func textRuneAtLocalPoint(v *View, textID, eventNodeID NodeID, localX, localY float32) (int, bool) {
	if !v.nodeAlive(textID) || v.texts[textID] == nil || v.texts[textID].layout == nil {
		return 0, false
	}
	lx, ly := localX, localY
	for cur := textID; eventNodeID != textID && cur != 0 && cur != eventNodeID; cur = v.headers[cur].Parent {
		lx, ly = lx-v.boxes[cur].Rect[0], ly-v.boxes[cur].Rect[1]
	}
	insets := v.nodeContentInsets(textID, v.effectiveDir(textID) == DirRTL)
	return v.texts[textID].layout.PositionAt(lx-insets.Left, ly-insets.Top).Index, true
}

func wordRangeAt(runes []rune, idx int) (int, int) {
	if len(runes) == 0 {
		return 0, 0
	}
	idx = max(0, min(len(runes)-1, idx))
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	pred := isWord
	if !isWord(runes[idx]) {
		if idx > 0 && isWord(runes[idx-1]) {
			idx--
		} else if unicode.IsSpace(runes[idx]) {
			pred = unicode.IsSpace
		} else {
			return idx, idx + 1
		}
	}
	s, e := idx, idx+1
	for s > 0 && pred(runes[s-1]) {
		s--
	}
	for e < len(runes) && pred(runes[e]) {
		e++
	}
	return s, e
}
