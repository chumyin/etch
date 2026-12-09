package ui

import (
	"sync"
	"time"
	"unicode/utf16"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
)

type TextInputOpts struct {
	Client                       input.TextInputClient
	Purpose                      input.TextInputPurpose
	NoInputMethod, CaretInWindow bool
}

type viewTextInputClient struct {
	input.TextInputClient
	v         *View
	id        NodeID
	translate bool
}

func (c *viewTextInputClient) ReplaceText(r *input.TextRange, text string) {
	c.TextInputClient.ReplaceText(r, text)
	c.v.SyncTextInput()
}
func (c *viewTextInputClient) SetMarkedText(r *input.TextRange, text string, sel input.TextRange) {
	c.TextInputClient.SetMarkedText(r, text, sel)
	c.v.SyncTextInput()
}
func (c *viewTextInputClient) UnmarkText() {
	c.TextInputClient.UnmarkText()
	c.v.SyncTextInput()
}
func (c *viewTextInputClient) worldOff() (float64, float64) {
	if c.translate && c.v != nil && c.id != 0 {
		wx, wy := c.v.nodeWorldOrigin(c.id)
		return float64(wx), float64(wy)
	}
	return 0, 0
}
func (c *viewTextInputClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	rect, actual, ok := c.TextInputClient.BoundsForRange(r)
	if ok {
		ox, oy := c.worldOff()
		rect.X, rect.Y = rect.X+ox, rect.Y+oy
	}
	return rect, actual, ok
}
func (c *viewTextInputClient) IndexForPoint(x, y float64) (int, bool) {
	ox, oy := c.worldOff()
	return c.TextInputClient.IndexForPoint(x-ox, y-oy)
}

type asyncTextInputClient struct {
	inner       *viewTextInputClient
	mu          sync.RWMutex
	cachedSel   input.TextSelection
	cachedMark  input.TextRange
	hasCachedMk bool
	cachedCaret geom.RectF
}

func (c *asyncTextInputClient) activeOnL2() bool {
	return c != nil && c.inner != nil && c.inner.v != nil &&
		!c.inner.v.detached.Load() &&
		c.inner.v.focusedNode == c.inner.id &&
		c.inner.v.nodeAlive(c.inner.id)
}

func (c *asyncTextInputClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	var text string
	var actual input.TextRange
	c.inner.v.runOnL2Sync(50*time.Millisecond, func() {
		if c.activeOnL2() {
			text, actual = c.inner.TextForRange(r)
		}
	})
	return text, actual
}

func (c *asyncTextInputClient) Selection() input.TextSelection {
	var sel input.TextSelection
	var ok bool
	c.inner.v.runOnL2Sync(50*time.Millisecond, func() {
		if c.activeOnL2() {
			sel = c.inner.Selection()
			ok = true
		}
	})
	if ok {
		c.mu.Lock()
		c.cachedSel = sel
		c.mu.Unlock()
		return sel
	}
	c.mu.RLock()
	sel = c.cachedSel
	c.mu.RUnlock()
	return sel
}

func (c *asyncTextInputClient) MarkedRange() (input.TextRange, bool) {
	var mk input.TextRange
	var ok, synced bool
	c.inner.v.runOnL2Sync(50*time.Millisecond, func() {
		if c.activeOnL2() {
			mk, ok = c.inner.MarkedRange()
			synced = true
		}
	})
	if synced {
		c.mu.Lock()
		c.cachedMark, c.hasCachedMk = mk, ok
		c.mu.Unlock()
		return mk, ok
	}
	c.mu.RLock()
	mk, ok = c.cachedMark, c.hasCachedMk
	c.mu.RUnlock()
	return mk, ok
}

func (c *asyncTextInputClient) ReplaceText(r *input.TextRange, text string) {
	c.inner.v.runOnL2Sync(50*time.Millisecond, func() {
		if c.activeOnL2() {
			c.inner.ReplaceText(r, text)
		}
	})
}

func (c *asyncTextInputClient) SetMarkedText(r *input.TextRange, text string, sel input.TextRange) {
	c.inner.v.runOnL2Sync(50*time.Millisecond, func() {
		if c.activeOnL2() {
			c.inner.SetMarkedText(r, text, sel)
		}
	})
}

func (c *asyncTextInputClient) UnmarkText() {
	c.inner.v.runOnL2Sync(50*time.Millisecond, func() {
		if c.activeOnL2() {
			c.inner.UnmarkText()
		}
	})
}

func (c *asyncTextInputClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	var rect geom.RectF
	var actual input.TextRange
	var ok, synced bool
	c.inner.v.runOnL2Sync(50*time.Millisecond, func() {
		if c.activeOnL2() {
			rect, actual, ok = c.inner.BoundsForRange(r)
			synced = true
		}
	})
	if synced {
		if ok && r.Start == r.End {
			c.mu.Lock()
			c.cachedCaret = rect
			c.mu.Unlock()
		}
		return rect, actual, ok
	}
	if r.Start == r.End {
		c.mu.RLock()
		fb := c.cachedCaret
		c.mu.RUnlock()
		return fb, r, true
	}
	return geom.RectF{}, input.TextRange{}, false
}

func (c *asyncTextInputClient) IndexForPoint(x, y float64) (int, bool) {
	var idx int
	var ok bool
	c.inner.v.runOnL2Sync(50*time.Millisecond, func() {
		if c.activeOnL2() {
			idx, ok = c.inner.IndexForPoint(x, y)
		}
	})
	return idx, ok
}

func (c *Ctx) SyncTextInput() {
	if c != nil {
		c.v.SyncTextInput()
	}
}
func (v *View) SyncTextInput() {
	if v != nil && !v.detached.Load() {
		v.syncTextInput()
	}
}

func (v *View) pushSurfaceTextInput(st input.TextInputState) {
	surf := v.surf
	v.onMainSurface(func() {
		surf.SetTextInput(st)
	})
}

func (v *View) clearTextInputState() {
	if !v.imeActive {
		return
	}
	v.imeActive, v.imeNode = false, 0
	v.imeComp.Reset()
	v.pushSurfaceTextInput(input.TextInputState{Active: false})
}

func (v *View) syncTextInput() {
	if v == nil || v.surf == nil || v.detached.Load() {
		return
	}
	id := v.focusedNode
	opts, ok := v.textInputs[id]
	if id == 0 || !v.isNodeFocusable(id) || !ok || opts.Client == nil {
		v.clearTextInputState()
		return
	}
	if v.imeNode != id {
		v.imeComp.Reset()
	}
	client := opts.Client
	tc := input.ClientTextContext(client)
	caretIdx := max(0, client.Selection().Caret())
	caretRect, _, okBounds := client.BoundsForRange(input.TextRange{Start: caretIdx, End: caretIdx})
	if !okBounds {
		caretRect = geom.RectF{W: 1, H: max(14, float64(v.box(id).Rect[3]))}
	}
	if !opts.CaretInWindow {
		wx, wy := v.nodeWorldOrigin(id)
		caretRect.X, caretRect.Y = caretRect.X+float64(wx), caretRect.Y+float64(wy)
	}
	v.imeActive, v.imeNode = true, id
	innerClient := &viewTextInputClient{TextInputClient: client, v: v, id: id, translate: !opts.CaretInWindow}
	var clientState input.TextInputClient = innerClient
	if v.asyncL2.Load() {
		mk, hasMk := client.MarkedRange()
		clientState = &asyncTextInputClient{
			inner:       innerClient,
			cachedSel:   client.Selection(),
			cachedMark:  mk,
			hasCachedMk: hasMk,
			cachedCaret: caretRect,
		}
	}
	v.pushSurfaceTextInput(input.TextInputState{Active: true, Purpose: opts.Purpose, Caret: caretRect, Text: tc.Text, Start: tc.Start, End: tc.End, Client: clientState, NoInputMethod: opts.NoInputMethod})
}

func (v *View) focusedTextClient() (input.TextInputClient, bool) {
	if v.focusedNode == 0 || !v.isNodeFocusable(v.focusedNode) {
		return nil, false
	}
	opts, ok := v.textInputs[v.focusedNode]
	return opts.Client, ok && opts.Client != nil
}

func surfaceReplaceRange(ev input.SurfaceEvent) *input.TextRange {
	if !ev.Replace {
		return nil
	}
	r := input.TextRange{Start: ev.From, End: ev.To}
	return &r
}

func (v *View) handleTextInputIME(ev input.SurfaceEvent) bool {
	client, ok := v.focusedTextClient()
	if !ok {
		return false
	}
	v.imeComp.Replace(client, surfaceReplaceRange(ev), ev.Text)
	v.syncTextInput()
	return true
}

func runeOffsetToUTF16(s string, runeOff int) int {
	u, i := 0, 0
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
	client, ok := v.focusedTextClient()
	if !ok {
		return false
	}
	if ev.Canceled {
		v.imeComp.Cancel(client)
	} else if ev.Text == "" {
		v.imeComp.End(client)
	} else {
		v.imeComp.Reset()
		s16, e16 := runeOffsetToUTF16(ev.Text, ev.CompositionSelStart), runeOffsetToUTF16(ev.Text, ev.CompositionSelEnd)
		if s16 == 0 && e16 == 0 && ev.Caret > 0 {
			c16 := runeOffsetToUTF16(ev.Text, ev.Caret)
			s16, e16 = c16, c16
		}
		client.SetMarkedText(surfaceReplaceRange(ev), ev.Text, input.TextRange{Start: s16, End: e16})
	}
	v.syncTextInput()
	return true
}
