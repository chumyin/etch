package ui

import "github.com/ekesti/etch/gfx/geom"

// TextInputOpts configures native UTF-16 IME & text-editing integration for a focusable node.
type TextInputOpts struct {
	Client        geom.TextInputClient
	Purpose       geom.TextInputPurpose
	NoInputMethod bool
	CaretInWindow bool
}

type viewTextInputClient struct {
	v     *View
	id    NodeID
	inner geom.TextInputClient
}

func (c *viewTextInputClient) TextForRange(r geom.TextRange) (string, geom.TextRange) {
	if c == nil || c.inner == nil {
		return "", geom.TextRange{}
	}
	return c.inner.TextForRange(r)
}

func (c *viewTextInputClient) Selection() geom.TextSelection {
	if c == nil || c.inner == nil {
		return geom.TextSelection{}
	}
	return c.inner.Selection()
}

func (c *viewTextInputClient) MarkedRange() (geom.TextRange, bool) {
	if c == nil || c.inner == nil {
		return geom.TextRange{}, false
	}
	return c.inner.MarkedRange()
}

func (c *viewTextInputClient) ReplaceText(r *geom.TextRange, text string) {
	if c == nil || c.inner == nil {
		return
	}
	c.inner.ReplaceText(r, text)
	if c.v != nil {
		c.v.syncTextInput()
	}
}

func (c *viewTextInputClient) SetMarkedText(r *geom.TextRange, text string, sel geom.TextRange) {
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

func (c *viewTextInputClient) BoundsForRange(r geom.TextRange) (geom.RectF, geom.TextRange, bool) {
	if c == nil || c.inner == nil {
		return geom.RectF{}, geom.TextRange{}, false
	}
	rect, actual, ok := c.inner.BoundsForRange(r)
	if ok && c.v != nil && c.id != 0 {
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
	if c.v != nil && c.id != 0 {
		wx, wy := c.v.nodeWorldOrigin(c.id)
		x -= float64(wx)
		y -= float64(wy)
	}
	return c.inner.IndexForPoint(x, y)
}

func (v *View) setNodeTextInput(id NodeID, opts TextInputOpts) {
	in := v.allocNodeInteract(id)
	in.textInput = opts
	in.hasTextInput = opts.Client != nil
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
	v.imeComp.Reset()
	v.imeAdapter = viewTextInputClient{}
	if v.surf != nil {
		v.surf.SetTextInput(geom.TextInputState{Active: false})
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
	if in == nil || !in.hasTextInput || in.textInput.Client == nil {
		v.clearTextInputState()
		return
	}
	opts := in.textInput
	client := opts.Client
	if v.imeNode != id {
		v.imeComp.Reset()
	}
	tc := geom.ClientTextContext(client)
	sel := client.Selection()
	caretIdx := max(0, sel.Caret())
	caretRect, _, ok := client.BoundsForRange(geom.TextRange{Start: caretIdx, End: caretIdx})
	if !ok {
		caretRect = geom.RectF{
			X: 0,
			Y: 0,
			W: 1,
			H: max(14, float64(v.nodes[id].rect[3])),
		}
	}
	clientOut := client
	if !opts.CaretInWindow {
		wx, wy := v.nodeWorldOrigin(id)
		caretRect.X += float64(wx)
		caretRect.Y += float64(wy)
		v.imeAdapter = viewTextInputClient{v: v, id: id, inner: client}
		clientOut = &v.imeAdapter
	} else {
		v.imeAdapter = viewTextInputClient{}
	}

	if !v.imeActive ||
		v.imeNode != id ||
		v.imeLastPurpose != opts.Purpose ||
		v.imeLastCaret != caretRect ||
		v.imeLastText != tc.Text ||
		v.imeLastStart != tc.Start ||
		v.imeLastEnd != tc.End ||
		v.imeLastNoIM != opts.NoInputMethod {
		v.imeActive = true
		v.imeNode = id
		v.imeLastPurpose = opts.Purpose
		v.imeLastCaret = caretRect
		v.imeLastText = tc.Text
		v.imeLastStart = tc.Start
		v.imeLastEnd = tc.End
		v.imeLastNoIM = opts.NoInputMethod
		v.surf.SetTextInput(geom.TextInputState{
			Active:        true,
			Purpose:       opts.Purpose,
			Caret:         caretRect,
			Text:          tc.Text,
			Start:         tc.Start,
			End:           tc.End,
			Client:        clientOut,
			NoInputMethod: opts.NoInputMethod,
		})
	}
}

func (v *View) focusedTextClient() (NodeID, geom.TextInputClient, bool) {
	id := v.focusedNode
	if id == 0 || !v.isNodeFocusable(id) {
		return 0, nil, false
	}
	in := v.nodeInteractIf(id)
	if in == nil || !in.hasTextInput || in.textInput.Client == nil {
		return 0, nil, false
	}
	return id, in.textInput.Client, true
}

func (v *View) handleTextInputIME(ev geom.SurfaceEvent) bool {
	_, client, ok := v.focusedTextClient()
	if !ok {
		return false
	}
	var rr *geom.TextRange
	if ev.Replace {
		r := geom.TextRange{Start: ev.From, End: ev.To}
		rr = &r
	}
	v.imeComp.Replace(client, rr, ev.Text)
	v.syncTextInput()
	return true
}

func (v *View) handleTextCompositionIME(ev geom.SurfaceEvent) bool {
	_, client, ok := v.focusedTextClient()
	if !ok {
		return false
	}
	if ev.Text == "" {
		v.imeComp.End(client)
	} else {
		v.imeComp.Reset()
		selR := geom.TextRange{Start: ev.CompositionSelStart, End: ev.CompositionSelEnd}
		if selR.Start == 0 && selR.End == 0 && ev.Caret > 0 {
			selR = geom.TextRange{Start: ev.Caret, End: ev.Caret}
		}
		client.SetMarkedText(nil, ev.Text, selR)
	}
	v.syncTextInput()
	return true
}
