package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/sys/input"
	"unicode/utf16"
)

// TextInputOpts configures native UTF-16 IME & text-editing integration for a focusable node.
type TextInputOpts struct {
	Client        input.TextInputClient
	Purpose       input.TextInputPurpose
	NoInputMethod bool
	CaretInWindow bool
}

type viewTextInputClient struct {
	v         *View
	id        NodeID
	inner     input.TextInputClient
	translate bool
}

func (c *viewTextInputClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	if c == nil || c.inner == nil {
		return "", input.TextRange{}
	}
	return c.inner.TextForRange(r)
}

func (c *viewTextInputClient) Selection() input.TextSelection {
	if c == nil || c.inner == nil {
		return input.TextSelection{}
	}
	return c.inner.Selection()
}

func (c *viewTextInputClient) MarkedRange() (input.TextRange, bool) {
	if c == nil || c.inner == nil {
		return input.TextRange{}, false
	}
	return c.inner.MarkedRange()
}

func (c *viewTextInputClient) ReplaceText(r *input.TextRange, text string) {
	if c == nil || c.inner == nil {
		return
	}
	c.inner.ReplaceText(r, text)
	if c.v != nil {
		c.v.syncTextInput()
	}
}

func (c *viewTextInputClient) SetMarkedText(r *input.TextRange, text string, sel input.TextRange) {
	if c == nil || c.inner == nil {
		return
	}
	c.inner.SetMarkedText(r, text, sel)
	if c.v != nil {
		c.v.syncTextInput()
	}
}

func (c *viewTextInputClient) UnmarkText() {
	if c == nil || c.inner == nil {
		return
	}
	c.inner.UnmarkText()
	if c.v != nil {
		c.v.syncTextInput()
	}
}

func (c *viewTextInputClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	if c == nil || c.inner == nil {
		return geom.RectF{}, input.TextRange{}, false
	}
	rect, actual, ok := c.inner.BoundsForRange(r)
	if ok && c.translate && c.v != nil && c.id != 0 {
		wx, wy := c.v.nodeWorldOrigin(c.id)
		rect.X += float64(wx)
		rect.Y += float64(wy)
	}
	return rect, actual, ok
}

func (c *viewTextInputClient) IndexForPoint(x, y float64) (int, bool) {
	if c == nil || c.inner == nil {
		return 0, false
	}
	if c.translate && c.v != nil && c.id != 0 {
		wx, wy := c.v.nodeWorldOrigin(c.id)
		x -= float64(wx)
		y -= float64(wy)
	}
	return c.inner.IndexForPoint(x, y)
}

func (v *View) setNodeTextInput(id NodeID, opts TextInputOpts) {
	v.imeClientGen++
	in := v.allocNodeInteract(id)
	v.allocTextInputSlot(in, opts)
	in.textInputGen = v.imeClientGen
	in.hasTextInput = opts.Client != nil
	if in.hasTextInput {
		in.wantFocusable = true
		if !in.focus.Disabled {
			in.focusable = true
		}
		v.markDeferBlockerSubtree(id)
	}
	if v.focusedNode == id && in.hasTextInput {
		v.setNodeInteractiveFlag(id, binding.LookFocused, true)
	}
}

// SyncTextInput pushes the focused text client's UTF-16 state and caret rectangle
// to Surface.SetTextInput immediately when its content or geometry changes.
func (c *Ctx) SyncTextInput() {
	if c != nil && c.v != nil {
		c.v.SyncTextInput()
	}
}

// SyncTextInput pushes the focused text client's UTF-16 state and caret rectangle
// to Surface.SetTextInput immediately when its content or geometry changes.
func (v *View) SyncTextInput() {
	if v == nil || v.detached.Load() {
		return
	}
	v.syncTextInput()
}

func (v *View) clearTextInputState() {
	if !v.imeActive {
		return
	}
	v.imeActive = false
	v.imeNode = 0
	v.imeLastPurpose = 0
	v.imeLastCaret = geom.RectF{}
	v.imeLastText = ""
	v.imeLastStart = 0
	v.imeLastEnd = 0
	v.imeLastNoIM = false
	v.imeLastClientGen = 0
	v.imeLastCaretInWin = false
	v.imeComp.Reset()
	v.imeAdapter = viewTextInputClient{}
	if v.surf != nil {
		v.surf.SetTextInput(input.TextInputState{Active: false})
	}
}

func (v *View) syncTextInput() {
	if v == nil || v.surf == nil || v.detached.Load() {
		return
	}
	id := v.focusedNode
	if id == 0 || !v.isNodeFocusable(id) {
		v.clearTextInputState()
		return
	}
	in := v.nodeInteractIf(id)
	if in == nil || !in.hasTextInput {
		v.clearTextInputState()
		return
	}
	ti := in.textInputAt(v)
	if ti == nil || ti.Client == nil {
		v.clearTextInputState()
		return
	}
	opts := *ti
	client := opts.Client
	if v.imeNode != id {
		v.imeComp.Reset()
	}
	tc := input.ClientTextContext(client)
	sel := client.Selection()
	caretIdx := max(0, sel.Caret())
	caretRect, _, ok := client.BoundsForRange(input.TextRange{Start: caretIdx, End: caretIdx})
	if !ok {
		caretRect = geom.RectF{
			X: 0,
			Y: 0,
			W: 1,
			H: max(14, float64(v.nodes.at(int(id)).rect[3])),
		}
	}
	if !opts.CaretInWindow {
		wx, wy := v.nodeWorldOrigin(id)
		caretRect.X += float64(wx)
		caretRect.Y += float64(wy)
	}
	v.imeAdapter = viewTextInputClient{
		v:         v,
		id:        id,
		inner:     client,
		translate: !opts.CaretInWindow,
	}

	if !v.imeActive ||
		v.imeNode != id ||
		v.imeLastPurpose != opts.Purpose ||
		v.imeLastCaret != caretRect ||
		v.imeLastText != tc.Text ||
		v.imeLastStart != tc.Start ||
		v.imeLastEnd != tc.End ||
		v.imeLastNoIM != opts.NoInputMethod ||
		v.imeLastClientGen != in.textInputGen ||
		v.imeLastCaretInWin != opts.CaretInWindow {
		v.imeActive = true
		v.imeNode = id
		v.imeLastPurpose = opts.Purpose
		v.imeLastCaret = caretRect
		v.imeLastText = tc.Text
		v.imeLastStart = tc.Start
		v.imeLastEnd = tc.End
		v.imeLastNoIM = opts.NoInputMethod
		v.imeLastClientGen = in.textInputGen
		v.imeLastCaretInWin = opts.CaretInWindow
		v.surf.SetTextInput(input.TextInputState{
			Active:        true,
			Purpose:       opts.Purpose,
			Caret:         caretRect,
			Text:          tc.Text,
			Start:         tc.Start,
			End:           tc.End,
			Client:        &v.imeAdapter,
			NoInputMethod: opts.NoInputMethod,
		})
	}
}

func (v *View) focusedTextClient() (NodeID, input.TextInputClient, bool) {
	id := v.focusedNode
	if id == 0 || !v.isNodeFocusable(id) {
		return 0, nil, false
	}
	in := v.nodeInteractIf(id)
	if in == nil || !in.hasTextInput {
		return 0, nil, false
	}
	ti := in.textInputAt(v)
	if ti == nil || ti.Client == nil {
		return 0, nil, false
	}
	return id, ti.Client, true
}

func (v *View) handleTextInputIME(ev input.SurfaceEvent) bool {
	_, client, ok := v.focusedTextClient()
	if !ok {
		return false
	}
	var rr *input.TextRange
	if ev.Replace {
		r := input.TextRange{Start: ev.From, End: ev.To}
		rr = &r
	}
	v.imeComp.Replace(client, rr, ev.Text)
	v.syncTextInput()
	return true
}

func runeOffsetToUTF16(s string, runeOff int) int {
	if runeOff <= 0 {
		return 0
	}
	u := 0
	i := 0
	for _, r := range s {
		if i >= runeOff {
			break
		}
		u += max(utf16.RuneLen(r), 1)
		i++
	}
	return u
}

func (v *View) handleTextCompositionIME(ev input.SurfaceEvent) bool {
	_, client, ok := v.focusedTextClient()
	if !ok {
		return false
	}
	if ev.Canceled {
		v.imeComp.Cancel(client)
		v.syncTextInput()
		return true
	}
	var rr *input.TextRange
	if ev.Replace {
		r := input.TextRange{Start: ev.From, End: ev.To}
		rr = &r
	}
	if ev.Text == "" {
		v.imeComp.End(client)
	} else {
		v.imeComp.Reset()
		s16 := runeOffsetToUTF16(ev.Text, ev.CompositionSelStart)
		e16 := runeOffsetToUTF16(ev.Text, ev.CompositionSelEnd)
		if s16 == 0 && e16 == 0 && ev.Caret > 0 {
			c16 := runeOffsetToUTF16(ev.Text, ev.Caret)
			s16, e16 = c16, c16
		}
		client.SetMarkedText(rr, ev.Text, input.TextRange{Start: s16, End: e16})
	}
	v.syncTextInput()
	return true
}
