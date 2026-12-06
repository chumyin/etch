package ui

import (
	"unicode"

	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/sys/clipboard"
	"github.com/ekesti/etch/sys/input"
)

// SelectableOpts configures read-only text selection on a Text Handle.
type SelectableOpts struct {
	SelectionColor paint.Color
	OnCopy         func(selected string)
	WriteClipboard func(string) // Optional override; defaults to sys/clipboard.WriteText.
}

var defaultSelectionColor = paint.RGBA(0.23, 0.51, 0.96, 0.35)

// Selectable enables drag-to-select, double-click word selection, triple-click
// line/all selection, Cmd/Ctrl+A select-all, and Cmd/Ctrl+C copy on a Text node.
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
	selColor := o.SelectionColor
	if selColor == (paint.Color{}) {
		selColor = defaultSelectionColor
	}

	n := &v.nodes[textID]
	ct := &v.coldTexts[n.coldText]
	ex := v.allocColdTextExtra(ct)
	ensureSelectionParam(v, ex, selColor)

	h = h.Cursor(input.CursorText).Focusable()
	in := v.allocNodeInteract(h.id)
	prevDown := in.input.OnPointerDown
	prevMove := in.input.OnPointerMove
	prevUp := in.input.OnPointerUp
	prevCancel := in.input.OnPointerCancel
	prevKeyDown := in.input.OnKeyDown
	prevKeyField := in.onKeyDown

	var anchor int
	var dragging bool

	in.input.Opaque = true
	in.opaque = true
	in.hasInput = true

	in.input.OnPointerDown = func(ev *InputEvent) {
		if prevDown != nil {
			prevDown(ev)
		}
		if ev.Button != 0 {
			return
		}
		pos, ok := textRuneAtLocalPoint(v, textID, h.id, ev.LocalX, ev.LocalY)
		if !ok {
			return
		}
		v.setFocusedNode(h.id, FocusOpts{}, false)
		runes := []rune(textStringOf(v, textID))
		switch {
		case ev.Clicks >= 3:
			setNodeSelectionRange(v, textID, 0, len(runes), selColor)
			dragging = false
		case ev.Clicks == 2:
			s, e := wordRangeAt(runes, pos)
			setNodeSelectionRange(v, textID, s, e, selColor)
			dragging = false
		default:
			anchor = pos
			dragging = true
			setNodeSelectionRange(v, textID, pos, pos, selColor)
			ev.SetCapture()
		}
		ev.PreventDefault()
	}
	in.input.OnPointerMove = func(ev *InputEvent) {
		if prevMove != nil {
			prevMove(ev)
		}
		if !dragging {
			return
		}
		pos, ok := textRuneAtLocalPoint(v, textID, h.id, ev.LocalX, ev.LocalY)
		if !ok {
			return
		}
		s, e := anchor, pos
		if s > e {
			s, e = e, s
		}
		setNodeSelectionRange(v, textID, s, e, selColor)
	}
	endDrag := func(ev *InputEvent) {
		if dragging {
			dragging = false
			if ev != nil {
				ev.ReleaseCapture()
			}
		}
	}
	in.input.OnPointerUp = func(ev *InputEvent) {
		if prevUp != nil {
			prevUp(ev)
		}
		endDrag(ev)
	}
	in.input.OnPointerCancel = func(ev *InputEvent) {
		if prevCancel != nil {
			prevCancel(ev)
		}
		endDrag(ev)
	}
	keyHandler := func(ev *InputEvent) {
		if prevKeyField != nil {
			prevKeyField(ev)
		} else if prevKeyDown != nil {
			prevKeyDown(ev)
		}
		if ev == nil || ev.Handled() {
			return
		}
		cmdMod := ev.Mods&(input.ModCtrl|input.ModSuper) != 0
		if !cmdMod {
			return
		}
		switch ev.Key {
		case input.KeyA:
			runes := []rune(textStringOf(v, textID))
			setNodeSelectionRange(v, textID, 0, len(runes), selColor)
			ev.PreventDefault()
		case input.KeyC:
			sel := selectedTextString(v, textID)
			if sel != "" {
				if o.WriteClipboard != nil {
					o.WriteClipboard(sel)
				} else {
					safeWriteClipboardText(sel)
				}
				if o.OnCopy != nil {
					o.OnCopy(sel)
				}
				ev.PreventDefault()
			}
		}
	}
	in.input.OnKeyDown = keyHandler
	in.onKeyDown = keyHandler
	in.syncDerivedFlags(v)
	return h
}

func (h Handle) findSelectableTextNode(root NodeID) NodeID {
	v := h.c.v
	if root == 0 || int(root) >= len(v.nodes) {
		return 0
	}
	if v.nodes[root].coldText != 0 {
		return root
	}
	for c := v.nodes[root].firstChild; c != 0; c = v.nodes[c].nextSibling {
		if found := h.findSelectableTextNode(c); found != 0 {
			return found
		}
	}
	return 0
}

func ensureSelectionParam(v *View, ex *coldTextExtra, col paint.Color) {
	if v == nil || ex == nil || v.surf == nil || v.surf.Scene() == nil {
		return
	}
	packed := col.PremulRGBA8()
	if ex.selParam != 0 && ex.selColorRGBA == packed {
		return
	}
	params := v.surf.Scene().Params()
	if ex.selParam != 0 {
		params.ReleaseColor(ex.selParam)
		ex.selParam = 0
	}
	p, ok := params.InternColor(col.PremulArray())
	if ok {
		ex.selParam = p
		ex.selColorRGBA = packed
	}
}

func setNodeSelectionRange(v *View, textID NodeID, start, end int, col paint.Color) {
	if v == nil || textID == 0 || int(textID) >= len(v.nodes) {
		return
	}
	n := &v.nodes[textID]
	if n.coldText == 0 {
		return
	}
	ct := &v.coldTexts[n.coldText]
	ex := v.allocColdTextExtra(ct)
	ensureSelectionParam(v, ex, col)
	if start > end {
		start, end = end, start
	}
	hasSel := end > start
	if int(ex.selStart) == start && int(ex.selEnd) == end && ex.hasSel == hasSel {
		return
	}
	ex.selStart = int32(start)
	ex.selEnd = int32(end)
	ex.hasSel = hasSel
	if ct.block != nil {
		if hasSel {
			ct.block.SetSelParam(ex.selParam)
			ct.block.SetSelection(start, end, end, false)
			ex.selApplied = true
		} else {
			ct.block.SetSelection(0, 0, 0, false)
			ex.selApplied = false
		}
		v.markNodeDirty(textID, nodeDirtyCommit)
	}
}

func textStringOf(v *View, textID NodeID) string {
	n := &v.nodes[textID]
	if n.coldText == 0 {
		return ""
	}
	ct := &v.coldTexts[n.coldText]
	if ex := v.coldTextExtraOf(ct); ex != nil && ex.src != nil && ex.src.Source != nil {
		return ex.src.String()
	}
	if ex := v.coldTextExtraOf(ct); ex != nil && ex.st != nil {
		return ex.st.Peek()
	}
	return ct.str
}

func selectedTextString(v *View, textID NodeID) string {
	n := &v.nodes[textID]
	if n.coldText == 0 {
		return ""
	}
	ct := &v.coldTexts[n.coldText]
	ex := v.coldTextExtraOf(ct)
	if ex == nil || !ex.hasSel || ex.selEnd <= ex.selStart {
		return ""
	}
	runes := []rune(textStringOf(v, textID))
	s := max(0, int(ex.selStart))
	e := min(len(runes), int(ex.selEnd))
	if e <= s {
		return ""
	}
	return string(runes[s:e])
}

func textRuneAtLocalPoint(v *View, textID, eventNodeID NodeID, localX, localY float32) (int, bool) {
	if v == nil || textID == 0 || int(textID) >= len(v.nodes) {
		return 0, false
	}
	n := &v.nodes[textID]
	if n.coldText == 0 {
		return 0, false
	}
	ct := &v.coldTexts[n.coldText]
	if ct.block == nil {
		return 0, false
	}
	lx, ly := localX, localY
	if eventNodeID != textID {
		// Map from ancestor event node into child text coordinates using retained rects.
		var offX, offY float32
		cur := textID
		for cur != 0 && cur != eventNodeID {
			offX += v.nodes[cur].rect[0]
			offY += v.nodes[cur].rect[1]
			cur = v.nodes[cur].parent
		}
		lx -= offX
		ly -= offY
	}
	insets := v.nodeContentInsets(textID, v.effectiveDir(textID) == DirRTL)
	lx -= insets.Left
	ly -= insets.Top
	layout := ct.block.Layout()
	if layout == nil {
		return 0, false
	}
	return layout.PositionAt(lx, ly).Index, true
}

func safeWriteClipboardText(txt string) {
	defer func() { _ = recover() }()
	clipboard.WriteText(txt)
}

func wordRangeAt(runes []rune, idx int) (int, int) {
	if len(runes) == 0 {
		return 0, 0
	}
	if idx >= len(runes) {
		idx = len(runes) - 1
	}
	if idx < 0 {
		idx = 0
	}
	isWord := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
	}
	if !isWord(runes[idx]) {
		if idx > 0 && isWord(runes[idx-1]) {
			idx--
		} else {
			if unicode.IsSpace(runes[idx]) {
				s, e := idx, idx+1
				for s > 0 && unicode.IsSpace(runes[s-1]) {
					s--
				}
				for e < len(runes) && unicode.IsSpace(runes[e]) {
					e++
				}
				return s, e
			}
			return idx, idx + 1
		}
	}
	s, e := idx, idx+1
	for s > 0 && isWord(runes[s-1]) {
		s--
	}
	for e < len(runes) && isWord(runes[e]) {
		e++
	}
	return s, e
}
