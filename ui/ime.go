package ui

import (
	"math"
	"sync"
	"unicode/utf16"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt"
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

// l1TextInputClient serves NSTextInputClient / OS IME queries directly on L1
// without blocking on L2, using L2-published snapshots plus optimistic edits and
// live L1 transform projection for candidate popup geometry.
type l1TextInputClient struct {
	mu     sync.RWMutex
	surf   *rt.Surface
	wakeL2 func()

	nodeID         uint64
	nodeGen        uint32
	translate      bool
	baseUTF16      int
	utf16Buf       []uint16
	sel            input.TextSelection
	marked         input.TextRange
	hasMarked      bool
	caretIdx       int
	caretLocalIdx  int
	caretLocal     geom.RectF
	fallbackOrigin geom.RectF
	markedLocal    geom.RectF
	hasMarkedLocal bool
	charStepX      float64
	charBoundsBase int
	charBounds     []geom.RectF
	boundsSeq      uint64
	seq            uint64
}

func (c *l1TextInputClient) updateFromL2(nodeID uint64, nodeGen uint32, translate bool, ackedSeq uint64, client input.TextInputClient, caretFallback geom.RectF, fallbackOrigin geom.RectF) {
	sel := client.Selection()
	mk, hasMk := client.MarkedRange()
	center := max(0, sel.Range.End)
	winStart := max(0, center-256)
	if hasMk && mk.Start >= 0 {
		winStart = min(winStart, max(0, mk.Start-64))
	}
	winEnd := max(center+256, max(sel.Range.End, mk.End)+64)
	txt, actual := client.TextForRange(input.TextRange{Start: winStart, End: winEnd})
	encoded := utf16.Encode([]rune(txt))

	caretIdx := max(0, sel.Range.End)
	caretLocal, _, okCaret := client.BoundsForRange(input.TextRange{Start: caretIdx, End: caretIdx})
	if !okCaret {
		caretLocal = caretFallback
	}
	stepX := 8.0
	if okCaret && actual.Start+len(encoded) > caretIdx {
		if nextRect, _, okNext := client.BoundsForRange(input.TextRange{Start: caretIdx + 1, End: caretIdx + 1}); okNext && nextRect.X > caretLocal.X {
			stepX = nextRect.X - caretLocal.X
		} else if chRect, _, okChar := client.BoundsForRange(input.TextRange{Start: caretIdx, End: caretIdx + 1}); okChar && chRect.W > 2 {
			stepX = chRect.W
		}
	} else if okCaret && caretIdx > actual.Start {
		if prevRect, _, okPrev := client.BoundsForRange(input.TextRange{Start: caretIdx - 1, End: caretIdx - 1}); okPrev && caretLocal.X > prevRect.X {
			stepX = caretLocal.X - prevRect.X
		}
	}
	var mkRect geom.RectF
	var okMkRect bool
	if hasMk {
		mkRect, _, okMkRect = client.BoundsForRange(mk)
	}

	bufStart := max(0, actual.Start)
	bufEnd := bufStart + len(encoded)
	bStart := max(bufStart, caretIdx-64)
	bEnd := min(bufEnd, caretIdx+64)
	if hasMk {
		bStart = min(bStart, max(bufStart, mk.Start))
		bEnd = max(bEnd, min(bufEnd, mk.End))
	}
	if bEnd-bStart > 160 {
		bStart = max(bufStart, caretIdx-80)
		bEnd = min(bufEnd, bStart+160)
	}
	var charBounds []geom.RectF
	if bEnd > bStart {
		charBounds = make([]geom.RectF, bEnd-bStart)
		for pos := bStart; pos < bEnd; pos++ {
			if cr, _, okCR := client.BoundsForRange(input.TextRange{Start: pos, End: pos + 1}); okCR && cr.H > 0 {
				charBounds[pos-bStart] = cr
			}
		}
	}

	c.mu.Lock()
	sameNode := c.nodeID == nodeID && c.nodeGen == nodeGen
	if ackedSeq > c.seq {
		c.seq = ackedSeq
	}
	c.nodeID = nodeID
	c.nodeGen = nodeGen
	c.translate = translate
	c.fallbackOrigin = fallbackOrigin
	if !sameNode || ackedSeq >= c.seq {
		c.baseUTF16 = bufStart
		c.utf16Buf = append(c.utf16Buf[:0], encoded...)
		c.sel = sel
		c.marked = mk
		c.hasMarked = hasMk
		c.caretIdx = caretIdx
		c.charBoundsBase = bStart
		c.charBounds = charBounds
		c.boundsSeq = c.seq
	}
	c.caretLocalIdx = caretIdx
	c.caretLocal = caretLocal
	c.markedLocal = mkRect
	c.hasMarkedLocal = okMkRect
	c.charStepX = stepX
	c.mu.Unlock()
}

func (c *l1TextInputClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	c.mu.RLock()
	bufStart := c.baseUTF16
	bufEnd := c.baseUTF16 + len(c.utf16Buf)
	s := min(max(r.Start, bufStart), bufEnd)
	e := min(max(r.End, s), bufEnd)
	var sub []uint16
	if e > s {
		sub = append([]uint16(nil), c.utf16Buf[s-bufStart:e-bufStart]...)
	}
	c.mu.RUnlock()
	if len(sub) == 0 {
		return "", input.TextRange{Start: s, End: e}
	}
	return string(utf16.Decode(sub)), input.TextRange{Start: s, End: e}
}

func (c *l1TextInputClient) Selection() input.TextSelection {
	c.mu.RLock()
	sel := c.sel
	c.mu.RUnlock()
	return sel
}

func (c *l1TextInputClient) MarkedRange() (input.TextRange, bool) {
	c.mu.RLock()
	mk, ok := c.marked, c.hasMarked
	c.mu.RUnlock()
	return mk, ok
}

func (c *l1TextInputClient) applyOptimisticEdit(op rt.IMEOp, r *input.TextRange, text string, relSel input.TextRange) {
	rep16 := utf16.Encode([]rune(text))
	c.mu.Lock()
	var tr input.TextRange
	if r != nil {
		tr = *r
	} else if c.hasMarked {
		tr = c.marked
	} else {
		tr = c.sel.Range
	}
	start := min(tr.Start, tr.End)
	end := max(tr.Start, tr.End)
	bufEnd := c.baseUTF16 + len(c.utf16Buf)
	if start >= c.baseUTF16 && end <= bufEnd {
		ls := start - c.baseUTF16
		le := end - c.baseUTF16
		newLen := ls + len(rep16) + (len(c.utf16Buf) - le)
		if cap(c.utf16Buf) >= newLen {
			oldTail := c.utf16Buf[le:]
			c.utf16Buf = c.utf16Buf[:newLen]
			copy(c.utf16Buf[ls+len(rep16):], oldTail)
		} else {
			grown := make([]uint16, newLen)
			copy(grown, c.utf16Buf[:ls])
			copy(grown[ls+len(rep16):], c.utf16Buf[le:])
			c.utf16Buf = grown
		}
		copy(c.utf16Buf[ls:ls+len(rep16)], rep16)
	} else if len(c.utf16Buf) == 0 && c.baseUTF16 == 0 {
		c.utf16Buf = append(c.utf16Buf[:0], rep16...)
		start = 0
	}
	if op == rt.IMEOpSetMarked {
		if len(rep16) == 0 {
			c.hasMarked = false
			c.marked = input.TextRange{}
			c.sel = input.TextSelection{Range: input.TextRange{Start: start, End: start}}
			c.caretIdx = start
		} else {
			c.hasMarked = true
			c.marked = input.TextRange{Start: start, End: start + len(rep16)}
			sOff := min(max(relSel.Start, 0), len(rep16))
			eOff := min(max(relSel.End, sOff), len(rep16))
			c.sel = input.TextSelection{Range: input.TextRange{Start: start + sOff, End: start + eOff}}
			c.caretIdx = start + eOff
		}
	} else {
		c.hasMarked = false
		c.marked = input.TextRange{}
		caret := start + len(rep16)
		c.sel = input.TextSelection{Range: input.TextRange{Start: caret, End: caret}}
		c.caretIdx = caret
	}
	if c.charStepX > 0 && start < c.caretLocalIdx {
		delta := len(rep16) - (end - start)
		c.caretLocal.X += float64(delta) * c.charStepX
		c.caretLocalIdx = max(0, c.caretLocalIdx+delta)
	}
	c.seq++
	seq := c.seq
	nid, ngen := c.nodeID, c.nodeGen
	surf, wake := c.surf, c.wakeL2
	c.mu.Unlock()

	if surf != nil && nid != 0 {
		ev := rt.IMEEvent{Op: op, HasRange: r != nil, Sel: relSel, Text: text, Seq: seq}
		if r != nil {
			ev.Range = *r
		}
		surf.PushIMEEvent(nid, ngen, ev)
		if wake != nil {
			wake()
		}
	}
}

func (c *l1TextInputClient) ReplaceText(r *input.TextRange, text string) {
	c.applyOptimisticEdit(rt.IMEOpReplace, r, text, input.TextRange{})
}

func (c *l1TextInputClient) SetMarkedText(r *input.TextRange, text string, sel input.TextRange) {
	c.applyOptimisticEdit(rt.IMEOpSetMarked, r, text, sel)
}

func (c *l1TextInputClient) UnmarkText() {
	c.mu.Lock()
	c.hasMarked = false
	c.marked = input.TextRange{}
	c.seq++
	seq := c.seq
	nid, ngen := c.nodeID, c.nodeGen
	surf, wake := c.surf, c.wakeL2
	c.mu.Unlock()

	if surf != nil && nid != 0 {
		surf.PushIMEEvent(nid, ngen, rt.IMEEvent{Op: rt.IMEOpUnmark, Seq: seq})
		if wake != nil {
			wake()
		}
	}
}

func (c *l1TextInputClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	c.mu.RLock()
	nid, ngen, translate := c.nodeID, c.nodeGen, c.translate
	local := c.caretLocal
	matchedBounds := false
	if len(c.charBounds) > 0 && c.seq == c.boundsSeq && r.Start >= c.charBoundsBase && r.End >= r.Start && r.End <= c.charBoundsBase+len(c.charBounds) {
		if r.Start == r.End {
			idx := r.Start - c.charBoundsBase
			if idx < len(c.charBounds) && c.charBounds[idx].H > 0 {
				b := c.charBounds[idx]
				local = geom.RectF{X: b.X, Y: b.Y, W: max(1, c.caretLocal.W), H: b.H}
				matchedBounds = true
			} else if idx > 0 && c.charBounds[idx-1].H > 0 {
				b := c.charBounds[idx-1]
				local = geom.RectF{X: b.X + b.W, Y: b.Y, W: max(1, c.caretLocal.W), H: b.H}
				matchedBounds = true
			}
		} else {
			var u geom.RectF
			haveU := false
			for pos := r.Start; pos < r.End; pos++ {
				b := c.charBounds[pos-c.charBoundsBase]
				if b.H <= 0 {
					continue
				}
				if !haveU {
					u, haveU = b, true
					continue
				}
				if math.Abs(b.Y-u.Y) > max(u.H, b.H)*0.5 {
					break
				}
				x0 := min(u.X, b.X)
				y0 := min(u.Y, b.Y)
				x1 := max(u.X+u.W, b.X+b.W)
				y1 := max(u.Y+u.H, b.Y+b.H)
				u = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
			}
			if haveU {
				local = u
				matchedBounds = true
			}
		}
	}
	if !matchedBounds {
		if c.hasMarked && c.hasMarkedLocal && r.Start >= c.marked.Start && r.End <= c.marked.End {
			local = c.markedLocal
			if r.Start > c.marked.Start {
				local.X += float64(r.Start-c.marked.Start) * c.charStepX
			}
			if r.End == r.Start {
				local.W = max(1, c.caretLocal.W)
			} else {
				local.W = max(local.W, float64(r.End-r.Start)*c.charStepX)
			}
		} else {
			local.X += float64(r.Start-c.caretLocalIdx) * c.charStepX
			if r.End > r.Start {
				local.W = max(local.W, float64(r.End-r.Start)*c.charStepX)
			}
		}
	}
	fbOrig := c.fallbackOrigin
	surf := c.surf
	c.mu.RUnlock()

	if translate {
		if surf != nil {
			if pr, ok := surf.ProjectNodeRect(nid, ngen, local); ok {
				return pr, r, true
			}
		}
		local.X += fbOrig.X
		local.Y += fbOrig.Y
	}
	return local, r, true
}

func (c *l1TextInputClient) IndexForPoint(x, y float64) (int, bool) {
	c.mu.RLock()
	nid, translate := c.nodeID, c.translate
	caretLocalIdx := c.caretLocalIdx
	caretX := c.caretLocal.X
	stepX := c.charStepX
	fbOrig := c.fallbackOrigin
	minIdx, maxIdx := c.baseUTF16, c.baseUTF16+len(c.utf16Buf)
	charBase := c.charBoundsBase
	useBounds := len(c.charBounds) > 0 && c.seq == c.boundsSeq
	var charBounds []geom.RectF
	if useBounds {
		charBounds = c.charBounds
	}
	surf := c.surf
	c.mu.RUnlock()

	lx, ly := x, y
	if translate {
		if surf != nil {
			if wx, wy, ok := surf.WorldToLocalNode(nid, x, y); ok {
				lx, ly = wx, wy
			} else {
				lx -= fbOrig.X
				ly -= fbOrig.Y
			}
		} else {
			lx -= fbOrig.X
			ly -= fbOrig.Y
		}
	}
	if len(charBounds) > 0 {
		minDY := math.MaxFloat64
		for _, b := range charBounds {
			if b.H <= 0 {
				continue
			}
			var dy float64
			if ly < b.Y {
				dy = b.Y - ly
			} else if ly > b.Y+b.H {
				dy = ly - (b.Y + b.H)
			}
			if dy < minDY {
				minDY = dy
			}
		}
		bestDX := math.MaxFloat64
		bestIdx := -1
		for i, b := range charBounds {
			if b.H <= 0 {
				continue
			}
			var dy float64
			if ly < b.Y {
				dy = b.Y - ly
			} else if ly > b.Y+b.H {
				dy = ly - (b.Y + b.H)
			}
			if dy > minDY+0.5 {
				continue
			}
			if dLeft := math.Abs(lx - b.X); dLeft < bestDX {
				bestDX, bestIdx = dLeft, charBase+i
			}
			if dRight := math.Abs(lx - (b.X + b.W)); dRight < bestDX {
				bestDX, bestIdx = dRight, charBase+i+1
			}
		}
		if bestIdx >= 0 {
			return min(max(bestIdx, minIdx), maxIdx), true
		}
	}
	if stepX <= 0 {
		stepX = 8
	}
	idx := caretLocalIdx + int((lx-caretX)/stepX)
	return min(max(idx, minIdx), maxIdx), true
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
	caretFallback := geom.RectF{W: 1, H: max(14, float64(v.box(id).Rect[3]))}
	caretRect, _, okBounds := client.BoundsForRange(input.TextRange{Start: caretIdx, End: caretIdx})
	if !okBounds {
		caretRect = caretFallback
	}
	var fbOrig geom.RectF
	if !opts.CaretInWindow {
		wx, wy := v.nodeWorldOrigin(id)
		fbOrig = geom.RectF{X: float64(wx), Y: float64(wy)}
		caretRect.X, caretRect.Y = caretRect.X+fbOrig.X, caretRect.Y+fbOrig.Y
	}
	v.imeActive, v.imeNode = true, id
	var clientState input.TextInputClient = &viewTextInputClient{TextInputClient: client, v: v, id: id, translate: !opts.CaretInWindow}
	if v.asyncL2.Load() {
		if v.l1IME == nil {
			v.l1IME = &l1TextInputClient{surf: v.surf, wakeL2: v.wakeL2}
		}
		v.l1IME.updateFromL2(uint64(id), v.hdr(id).Gen, !opts.CaretInWindow, v.imeAckedSeq, client, caretFallback, fbOrig)
		clientState = v.l1IME
	}
	v.pushSurfaceTextInput(input.TextInputState{Active: true, Purpose: opts.Purpose, Caret: caretRect, Text: tc.Text, Start: tc.Start, End: tc.End, Client: clientState, NoInputMethod: opts.NoInputMethod})
}

func (v *View) handleL1IMEEvent(e rt.Event) {
	if v == nil || v.detached.Load() {
		return
	}
	v.imeAckedSeq = max(v.imeAckedSeq, e.IME.Seq)
	id := v.resolveLiveNode(e.NodeID, e.NodeGen)
	if id == 0 || id != v.focusedNode || !v.isNodeFocusable(id) {
		v.syncTextInput()
		return
	}
	opts, ok := v.textInputs[id]
	if !ok || opts.Client == nil {
		v.syncTextInput()
		return
	}
	var rp *input.TextRange
	if e.IME.HasRange {
		r := e.IME.Range
		rp = &r
	}
	switch e.IME.Op {
	case rt.IMEOpReplace:
		opts.Client.ReplaceText(rp, e.IME.Text)
	case rt.IMEOpSetMarked:
		opts.Client.SetMarkedText(rp, e.IME.Text, e.IME.Sel)
	case rt.IMEOpUnmark:
		opts.Client.UnmarkText()
	}
	v.syncTextInput()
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
