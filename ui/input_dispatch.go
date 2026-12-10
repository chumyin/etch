package ui

import (
	"cmp"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

func (v *View) dispatchInputPath(target NodeID, ev input.SurfaceEvent, isClick bool) (handled, prevented bool) {
	if target == 0 {
		return false, false
	}
	var pathBuf [32]NodeID
	path := pathBuf[:0]
	for cur := target; cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
		path = append(path, cur)
	}
	if len(path) == 0 {
		return false, false
	}
	ie, slot := v.borrowInputEvent()
	defer v.releaseInputEvent(slot)
	v.fillInputEventBase(ie, ev, target)
	needLocal := ev.Kind <= input.PointerLookUp || ev.Kind == input.PointerScroll
	setCur := func(nid NodeID) {
		ie.currentID, ie.Current = nid, nodeKeySafe(v, nid)
		if needLocal {
			ie.LocalX, ie.LocalY = v.nodeLocalCoords(nid, ie.WindowX, ie.WindowY)
		}
	}
	ie.Phase = PhaseCapture
	for i := len(path) - 1; i >= 0; i-- {
		if in := v.nodeInteractIf(path[i]); in != nil && in.hasInput && in.input.OnCapture != nil {
			setCur(path[i])
			in.input.OnCapture(ie)
			if ie.stopProp {
				return ie.handled, ie.prevent
			}
		}
	}
	for i := range path {
		ie.Phase = PhaseBubble
		if i == 0 {
			ie.Phase = PhaseTarget
		}
		setCur(path[i])
		if v.invokeBubbleHandler(path[i], ev.Kind, isClick, ie) && ie.stopProp {
			return ie.handled, ie.prevent
		}
		if v.isModalPortalNode(path[i]) {
			break
		}
	}
	return ie.handled, ie.prevent
}

func (v *View) invokeBubbleHandler(nid NodeID, kind input.SurfaceEventKind, isClick bool, ie *InputEvent) bool {
	in := v.nodeInteractIf(nid)
	var f1, f2 func(*InputEvent)
	switch {
	case isClick:
		hasSpan := v.hdr(nid).Kind == nodeText && v.nodeText(nid) != nil && len(v.nodeText(nid).spans) > 0
		if v.isNodeDisabled(nid) || (!hasSpan && (in == nil || (in.onClick == nil && (!in.hasInput || in.input.OnClick == nil)))) {
			return false
		}
		if hasSpan {
			v.dispatchRichTextSpanClick(nid, ie)
		}
		if in != nil {
			f1 = in.onClick
			if in.hasInput {
				f2 = in.input.OnClick
			}
		}
	case in == nil:
		return false
	case kind == input.PointerDown:
		if v.isNodeDisabled(nid) {
			return false
		}
		if in.hasInput {
			f1 = in.input.OnPointerDown
		}
		f2 = in.onPointerDown
	case kind == input.KeyPressed:
		f1 = in.onKeyDown
		if in.hasInput {
			f2 = in.input.OnKeyDown
		}
	case !in.hasInput:
		return false
	case kind == input.PointerMove:
		f1 = in.input.OnPointerMove
	case kind == input.PointerUp:
		f1 = in.input.OnPointerUp
	case kind == input.PointerCancel:
		f1 = in.input.OnPointerCancel
	case kind == input.PointerScroll:
		f1 = in.input.OnScroll
	case kind == input.PointerLookUp:
		f1 = in.input.OnPointerLookUp
	case kind == input.KeyReleased:
		f1 = in.input.OnKeyUp
	case kind == input.TextInput:
		f1 = in.input.OnTextInput
	case kind == input.SurfaceCommand:
		f1 = in.input.OnCommand
	case kind == input.SurfaceCommandEnabled:
		f1 = in.input.OnCommandEnabled
	}
	if f1 == nil && f2 == nil {
		return isClick
	}
	if f1 != nil && !ie.stopProp {
		f1(ie)
	}
	if f2 != nil && !ie.stopProp {
		f2(ie)
	}
	return true
}

func (v *View) fillInputEventBase(ie *InputEvent, ev input.SurfaceEvent, target NodeID) {
	*ie = InputEvent{
		Target: nodeKeySafe(v, target), Kind: ev.Kind, WindowX: float32(ev.X), WindowY: float32(ev.Y),
		DX: float32(ev.DX), DY: float32(ev.DY), Button: ev.Button, Buttons: ev.Buttons, Clicks: ev.Clicks,
		Pointer: ev.Pointer, Key: ev.Key, PhysicalKey: ev.PhysicalKey, Code: ev.Code, Mods: ev.Mods, Repeat: ev.Repeat,
		Text: ev.Text, ScrollPhase: ev.ScrollPhase, Precise: ev.Precise, Momentum: ev.Momentum,
		Timestamp: ev.Timestamp, HoverSource: HoverPointer, v: v, targetID: target,
	}
}

func (v *View) resolveEventTarget(raw uint64, gen uint32, lh hit.RouterResult) NodeID {
	if id := v.resolveLiveNode(raw, gen); id != 0 {
		return id
	}
	if lh.HasHit {
		return v.hitTargetNode(lh.Hit)
	}
	return 0
}

func (v *View) handleL1Event(e rt.Event) input.EventOutcome {
	if v == nil || v.detached.Load() {
		return input.OutcomeIgnored
	}
	v.syncPortalStack()
	ev, lh := e.Input, e.RouterRes
	switch e.Kind {
	case rt.EventKindModalDismiss:
		v.dismissModalByID(NodeID(e.NodeID))
		return input.OutcomeHandled
	case rt.EventKindClick:
		v.handlePointerUpEvent(ev, lh, v.resolveLiveNode(e.NodeID, e.NodeGen), e.DropHits[:e.DropHitCount])
		return input.OutcomeHandled
	case rt.EventKindScroll:
		if v.handleScrollEvent(ev, lh, v.resolveLiveNode(e.NodeID, e.NodeGen)) {
			return input.OutcomeHandled
		}
		return input.OutcomeIgnored
	case rt.EventKindHover:
		v.updatePointerHover(v.resolveEventTarget(e.NodeID, e.NodeGen, lh), ev)
		return input.OutcomeHandled
	case rt.EventKindFocus:
		if target := v.resolveLiveNode(e.NodeID, e.NodeGen); target != 0 {
			v.setFocusedNode(target, FocusOpts{Quiet: true, PreventScroll: true}, false)
		}
		return input.OutcomeHandled
	case rt.EventKindChannelSettled:
		v.onChannelSettled(e.Channel)
		return input.OutcomeHandled
	}
	suppress := v.suppressNextTextInput
	v.suppressNextTextInput = false
	switch ev.Kind {
	case input.PointerMove:
		v.lastPointerX, v.lastPointerY, v.hasPointerPos = float32(ev.X), float32(ev.Y), true
		if v.maybeStartDragOnMove(ev, e.DropHits[:e.DropHitCount]) {
			return input.OutcomeHandled
		}
		if v.activeDrag.state.Active {
			v.stepInternalDrag(ev, false, e.DropHits[:e.DropHitCount])
			return input.OutcomeHandled
		}
		var routerCap NodeID
		if v.surf != nil && v.surf.Router() != nil {
			routerCap = v.resolveLiveNode(v.surf.Router().Captured(), 0)
		}
		target := cmp.Or(v.capturedNodeID(), routerCap)
		if target == 0 {
			target = v.resolveEventTarget(e.NodeID, e.NodeGen, lh)
			v.updatePointerHover(target, ev)
		}
		if handled, prevented := v.dispatchInputPath(target, ev, false); handled || prevented {
			return input.OutcomeHandled
		}
	case input.PointerLeave:
		v.hasPointerPos = false
		v.updatePointerHover(0, ev)
	case input.PointerDown:
		v.lastPointerX, v.lastPointerY, v.hasPointerPos = float32(ev.X), float32(ev.Y), true
		target := v.resolveEventTarget(e.NodeID, e.NodeGen, lh)
		if ev.Button == 0 && v.maybeDismissTopPortalOutside(ev, lh, target) {
			return input.OutcomeHandled
		}
		v.pressedChain = v.pressedChain[:0]
		for cur := target; ev.Button == 0 && cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
			v.pressedChain = append(v.pressedChain, cur)
		}
		handled, prevented := v.dispatchInputPath(target, ev, false)
		if ev.Button == 0 && !prevented {
			v.handlePointerDownFocus(target)
			if !handled && v.tryWindowDragOnPointerDown(target, ev.Clicks) {
				return input.OutcomeHandled
			}
			v.armPendingDrag(target, ev)
		}
		if handled || prevented {
			return input.OutcomeHandled
		}
	case input.PointerUp:
		v.handlePointerUpEvent(ev, lh, 0, e.DropHits[:e.DropHitCount])
		return input.OutcomeHandled
	case input.PointerCancel, input.SurfaceBlur:
		v.pressedChain = v.pressedChain[:0]
		capTarget := v.capturedNodeID()
		v.setCapturedNode(0)
		if ev.Kind == input.PointerCancel || !v.activeDrag.state.Payload.Native {
			v.cancelActiveDrag(false)
		}
		if ev.Kind == input.PointerCancel {
			v.dispatchInputPath(cmp.Or(capTarget, v.resolveEventTarget(0, 0, lh)), ev, false)
			return input.OutcomeHandled
		}
		v.hasPointerPos = false
		v.clearPendingDrag()
		v.updatePointerHover(0, input.SurfaceEvent{Kind: input.PointerLeave, Timestamp: ev.Timestamp})
	case input.SurfaceFocus:
		if v.focusedNode != 0 && v.isNodeFocusable(v.focusedNode) {
			v.syncTextInput()
		}
	case input.PointerScroll:
		if v.handleScrollEvent(ev, lh, v.resolveLiveNode(e.NodeID, e.NodeGen)) {
			return input.OutcomeHandled
		}
	case input.PointerLookUp:
		if handled, prevented := v.dispatchInputPath(v.resolveEventTarget(e.NodeID, e.NodeGen, lh), ev, false); handled || prevented {
			return input.OutcomeHandled
		}
	case input.KeyPressed:
		target := v.defaultKeyTarget()
		if ev.Key == input.KeyEscape {
			if v.activeDrag.state.Active {
				v.cancelActiveDrag(true)
				return input.OutcomeHandled
			}
			if v.dismissTopPortalAboveTargetOnEscape(target) {
				return input.OutcomeHandled
			}
		}
		if handled, _ := v.dispatchInputPath(target, ev, false); handled {
			v.suppressNextTextInput = keyMayProduceTextInput(ev)
			return input.OutcomeHandled
		}
		if ev.Key == input.KeyTab && v.handleTabNavigation(ev.Mods&input.ModShift != 0) {
			return input.OutcomeHandled
		}
		if ev.Key == input.KeyEscape && v.dismissTopPortalOnEscape() {
			return input.OutcomeHandled
		}
		if v.imeActive && keyMayProduceTextInput(ev) {
			return input.OutcomeTextInput
		}
		return input.OutcomeIgnored
	case input.SurfaceCommand, input.SurfaceCommandEnabled:
		if handled, _ := v.dispatchInputPath(v.defaultKeyTarget(), ev, false); handled {
			return input.OutcomeHandled
		}
		return input.OutcomeIgnored
	case input.KeyReleased:
		if handled, _ := v.dispatchInputPath(v.defaultKeyTarget(), ev, false); handled {
			return input.OutcomeHandled
		}
	case input.TextInput:
		if !(suppress && !ev.Replace) {
			handled, prevented := v.dispatchInputPath(v.defaultKeyTarget(), ev, false)
			if !prevented && v.handleTextInputIME(ev) {
				return input.OutcomeHandled
			}
			if handled || prevented {
				return input.OutcomeHandled
			}
		}
	case input.TextComposition:
		if v.handleTextCompositionIME(ev) {
			return input.OutcomeHandled
		}
	case input.AccessAction:
		v.handleAccessAction(ev)
		return input.OutcomeHandled
	case input.DataDragOver, input.DataDragLeave, input.DataDrop, input.FileDragOver, input.FileDragLeave, input.FileDrop:
		return v.handleExternalDragEvent(ev, e.DropHits[:e.DropHitCount])
	}
	return input.OutcomeIgnored
}

func (v *View) tryWindowDragOnPointerDown(target NodeID, clicks int) bool {
	if v == nil || v.surf == nil || target == 0 {
		return false
	}
	for cur := target; cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
		in := v.nodeInteractIf(cur)
		if v.hdr(cur).HitFlags&uint16(hit.FlagDragWindow) != 0 || (in != nil && in.dragWindow) {
			if clicks >= 2 {
				v.surf.TitleBarDoubleClick()
			} else {
				v.surf.StartWindowDrag()
			}
			return true
		}
		if _, ok := v.dragSources[cur]; ok || v.isNodeFocusable(cur) || (in != nil && (in.onClick != nil || in.onPointerDown != nil ||
			(in.hasInput && (in.input.OnClick != nil || in.input.OnPointerDown != nil || in.input.OnPointerUp != nil)))) {
			return false
		}
	}
	return false
}

func (v *View) handlePointerUpEvent(ev input.SurfaceEvent, lh hit.RouterResult, explicitClick NodeID, dropHits []rt.DropHit) {
	var downTarget NodeID
	if ev.Button == 0 {
		if len(v.pressedChain) > 0 {
			downTarget = v.pressedChain[0]
		}
		v.pressedChain = v.pressedChain[:0]
		if v.activeDrag.state.Active {
			v.stepInternalDrag(ev, true, dropHits)
			return
		}
	}
	target := cmp.Or(v.capturedNodeID(), v.resolveEventTarget(0, 0, lh), explicitClick)
	if ev.Button == 0 {
		v.setCapturedNode(0)
		v.clearPendingDrag()
	}
	if _, upPrevented := v.dispatchInputPath(target, ev, false); !upPrevented && ev.Button == 0 && !ev.Canceled {
		clickTarget := cmp.Or(explicitClick, v.resolveLiveNode(lh.ClickedNode, lh.ClickedGen))
		if clickTarget == 0 && downTarget != 0 && lh.HasHit {
			if upHit := v.hitTargetNode(lh.Hit); upHit != 0 && upHit != downTarget {
				clickTarget = v.resolveClickAncestor(downTarget, upHit, ev, lh)
			}
		}
		v.dispatchInputPath(clickTarget, ev, true)
	}
	if ev.Button == 0 {
		v.updatePointerHover(v.resolveEventTarget(0, 0, lh), ev)
	}
}

func (v *View) handleScrollEvent(ev input.SurfaceEvent, lh hit.RouterResult, target NodeID) bool {
	if lh.ScrollHandled {
		return true
	}
	if target = cmp.Or(target, v.resolveEventTarget(0, 0, lh)); target != 0 {
		handled, prevented := v.dispatchInputPath(target, ev, false)
		if !prevented {
			if v.applyScrollFallback(cmp.Or(v.resolveLiveNode(lh.ScrollTarget, lh.ScrollGen), target), ev) {
				return true
			}
		}
		return handled || prevented
	}
	return false
}

func (v *View) resolveClickAncestor(down, up NodeID, ev input.SurfaceEvent, lh hit.RouterResult) NodeID {
	if !v.nodeAlive(down) || !v.nodeAlive(up) || (ev.Pointer == input.PointerTouch && lh.DragExceeded) {
		return 0
	}
	for a := down; a != 0 && v.nodeAlive(a); a = v.hdr(a).Parent {
		for b := up; b != 0 && v.nodeAlive(b); b = v.hdr(b).Parent {
			if b == a {
				if _, ok := v.dragSources[a]; ok && lh.DragExceeded {
					return 0
				}
				return a
			}
			if v.isModalPortalNode(b) {
				break
			}
		}
		if _, ok := v.dragSources[a]; ok || v.isModalPortalNode(a) {
			return 0
		}
		if in := v.nodeInteractIf(a); in != nil && (in.onClick != nil || in.onPointerDown != nil ||
			(in.hasInput && (in.input.OnClick != nil || in.input.OnPointerDown != nil || in.input.OnPointerUp != nil || in.input.OnPointerMove != nil))) {
			return 0
		}
	}
	return 0
}

func (v *View) defaultKeyTarget() NodeID {
	topModal := v.topModalPortal()
	allowed := func(id NodeID) bool {
		return v.nodeAlive(id) && v.isNodeVisibleInTree(id) && (topModal == nil || v.isDescendantOrEqual(id, topModal.node) || v.isInModalExemptPortal(id))
	}
	if allowed(v.focusedNode) {
		return v.focusedNode
	}
	if v.surf != nil && v.surf.Router() != nil {
		if fid := v.resolveLiveNode(v.surf.Router().Focused(), 0); allowed(fid) {
			return fid
		}
	}
	if topModal != nil {
		return topModal.node
	}
	if fc := v.hdr(v.rootNode).FirstChild; v.nodeAlive(v.rootNode) && fc != 0 && v.hdr(fc).NextSibling == 0 {
		return fc
	}
	return v.rootNode
}

func (v *View) applyScrollFallback(start NodeID, ev input.SurfaceEvent) bool {
	if v.surf == nil {
		return false
	}
	for cur := start; cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
		if sn := v.scrolls[cur]; sn != nil {
			chX, chY := ensureScrollChannels(v, cur, sn)
			deltas := [2]float32{float32(ev.DX), float32(ev.DY)}
			for a, ch := range [2]rt.ChannelID{chX, chY} {
				if ch.Valid() && (deltas[a] != 0 || ev.ScrollPhase != input.ScrollPhaseNone) && v.surf.ApplyWheel(ch, deltas[a], ev.Precise, ev.ScrollPhase) {
					v.surf.RequestWake()
					return true
				}
			}
		}
		if v.isPortalNode(cur) {
			break
		}
	}
	return false
}

func keyMayProduceTextInput(ev input.SurfaceEvent) bool {
	if ev.Text != "" {
		return true
	}
	if ev.Mods&(input.ModCtrl|input.ModSuper) != 0 {
		return false
	}
	switch ev.Key {
	case input.KeyUnknown, input.KeySpace, input.KeyMinus, input.KeyEqual, input.KeyComma, input.KeyPeriod,
		input.KeySlash, input.KeySemicolon, input.KeyQuote, input.KeyBracketLeft, input.KeyBracketRight, input.KeyBackslash, input.KeyBackquote:
		return true
	}
	return (ev.Key >= input.Key0 && ev.Key <= input.Key9) || (ev.Key >= input.KeyA && ev.Key <= input.KeyZ)
}
