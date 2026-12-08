package ui

import (
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

func (v *View) pushEventPath(target NodeID) (base int, path []NodeID) {
	base = len(v.eventPathBuf)
	for cur := target; cur != 0 && int(cur) < v.nodes.len() && v.nodes.at(int(cur)).isAlive(); cur = v.nodes.at(int(cur)).parent {
		v.eventPathBuf = append(v.eventPathBuf, cur)
	}
	path = v.eventPathBuf[base:]
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return base, path
}

func (v *View) borrowInputEvent() (*InputEvent, int) {
	d := v.eventDepth
	v.eventDepth = d + 1
	if d >= len(v.eventScratch) {
		v.eventScratch = append(v.eventScratch, InputEvent{})
	}
	return &v.eventScratch[d], d
}

func (v *View) releaseInputEvent(d int) {
	v.eventScratch[d] = InputEvent{}
	v.eventDepth = d
}

func (v *View) fillInputEventBase(ie *InputEvent, ev input.SurfaceEvent, target NodeID) {
	*ie = InputEvent{
		Target:      nodeKeySafe(v, target),
		Kind:        ev.Kind,
		WindowX:     float32(ev.X),
		WindowY:     float32(ev.Y),
		DX:          float32(ev.DX),
		DY:          float32(ev.DY),
		Button:      ev.Button,
		Buttons:     ev.Buttons,
		Clicks:      ev.Clicks,
		Pointer:     ev.Pointer,
		Key:         ev.Key,
		PhysicalKey: ev.PhysicalKey,
		Code:        ev.Code,
		Mods:        ev.Mods,
		Repeat:      ev.Repeat,
		Text:        ev.Text,
		ScrollPhase: ev.ScrollPhase,
		Precise:     ev.Precise,
		Momentum:    ev.Momentum,
		Timestamp:   ev.Timestamp,
		HoverSource: HoverPointer,
		v:           v,
		targetID:    target,
	}
}

func (in *nodeInteract) hasBubbleHandlerFor(kind input.SurfaceEventKind) bool {
	switch kind {
	case input.PointerMove:
		return in.input.OnPointerMove != nil
	case input.PointerDown:
		return in.input.OnPointerDown != nil || in.onPointerDown != nil
	case input.PointerUp, input.AccessAction:
		return in.input.OnPointerUp != nil || in.onClick != nil || in.hasSpanClick || in.input.OnClick != nil
	case input.PointerCancel:
		return in.input.OnPointerCancel != nil
	case input.PointerScroll:
		return in.input.OnScroll != nil
	case input.PointerLookUp:
		return in.input.OnPointerLookUp != nil
	case input.KeyPressed:
		return in.onKeyDown != nil || in.input.OnKeyDown != nil
	case input.KeyReleased:
		return in.input.OnKeyUp != nil
	case input.TextInput:
		return in.input.OnTextInput != nil
	case input.SurfaceCommand:
		return in.input.OnCommand != nil
	case input.SurfaceCommandEnabled:
		return in.input.OnCommandEnabled != nil
	default:
		return true
	}
}

func (v *View) dispatchInputPath(target NodeID, ev input.SurfaceEvent, invoke func(*nodeInteract, *InputEvent)) (handled, prevented bool) {
	base, path := v.pushEventPath(target)
	if len(path) == 0 {
		v.eventPathBuf = v.eventPathBuf[:base]
		return false, false
	}
	pathLen := len(path)
	ie, slot := v.borrowInputEvent()
	v.fillInputEventBase(ie, ev, target)
	needLocal := ev.Kind == input.PointerMove || ev.Kind == input.PointerDown ||
		ev.Kind == input.PointerUp || ev.Kind == input.PointerScroll || ev.Kind == input.PointerLookUp || ev.Kind == input.PointerCancel

	// Capture phase: root -> target.
	ie.Phase = PhaseCapture
	for i := 0; i < pathLen; i++ {
		nid := v.eventPathBuf[base+i]
		if in := v.nodeInteractIf(nid); in != nil && in.input.OnCapture != nil {
			ie.currentID = nid
			ie.Current = v.nodes.at(int(nid)).key
			if needLocal {
				ie.LocalX, ie.LocalY = v.nodeLocalCoords(nid, ie.WindowX, ie.WindowY)
			}
			in.input.OnCapture(ie)
			if ie.stopProp {
				h, p := ie.handled, ie.prevent
				v.releaseInputEvent(slot)
				v.eventPathBuf = v.eventPathBuf[:base]
				return h, p
			}
		}
	}

	// Target -> Bubble phase: target -> root.
	for i := pathLen - 1; i >= 0; i-- {
		nid := v.eventPathBuf[base+i]
		ie.Phase = PhaseBubble
		if i == pathLen-1 {
			ie.Phase = PhaseTarget
		}
		if in := v.nodeInteractIf(nid); in != nil && in.hasBubbleHandlerFor(ev.Kind) {
			ie.currentID = nid
			ie.Current = v.nodes.at(int(nid)).key
			if needLocal {
				ie.LocalX, ie.LocalY = v.nodeLocalCoords(nid, ie.WindowX, ie.WindowY)
			}
			invoke(in, ie)
			if ie.stopProp {
				h, p := ie.handled, ie.prevent
				v.releaseInputEvent(slot)
				v.eventPathBuf = v.eventPathBuf[:base]
				return h, p
			}
		}
	}
	h, p := ie.handled, ie.prevent
	v.releaseInputEvent(slot)
	v.eventPathBuf = v.eventPathBuf[:base]
	return h, p
}

func (v *View) tryWindowDragOnPointerDown(target NodeID, clicks int) bool {
	if v == nil || v.surf == nil || target == 0 {
		return false
	}
	for cur := target; cur != 0 && int(cur) < v.nodes.len(); cur = v.nodes.at(int(cur)).parent {
		if !v.nodes.at(int(cur)).isAlive() {
			break
		}
		if in := v.nodeInteractIf(cur); in != nil {
			if in.dragWindow {
				if clicks >= 2 {
					v.surf.TitleBarDoubleClicked()
				} else {
					v.surf.StartDrag()
				}
				return true
			}
			if in.onClick != nil || in.hasSpanClick || in.input.OnClick != nil ||
				in.input.OnPointerDown != nil || in.onPointerDown != nil || in.input.OnPointerUp != nil ||
				in.hasDragSource || (in.focusable && !in.focus.Disabled) {
				return false
			}
		}
	}
	return false
}

func (v *View) isNodeVisibleInTree(id NodeID) bool {
	for cur := id; cur != 0 && int(cur) < v.nodes.len(); cur = v.nodes.at(int(cur)).parent {
		n := v.nodes.at(int(cur))
		if !n.isAlive() || !n.isVisible() {
			return false
		}
	}
	return true
}

func nodeKeySafe(v *View, id NodeID) NodeKey {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return 0
	}
	return v.nodes.at(int(id)).key
}

func containsNodeID(list []NodeID, id NodeID) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

func (v *View) hitTargetNode(reg hit.Region) NodeID {
	if v == nil || reg.Owner != v.hitOwner || reg.NodeID == 0 || int(reg.NodeID) >= v.nodes.len() {
		return 0
	}
	id := NodeID(reg.NodeID)
	if !v.nodes.at(int(id)).isAlive() {
		return 0
	}
	return id
}

func (v *View) clickedTargetNode(s *engine.Surface, lh hit.RouterResult) NodeID {
	if v == nil || lh.ClickedNode == 0 || int(lh.ClickedNode) >= v.nodes.len() {
		return 0
	}
	id := NodeID(lh.ClickedNode)
	if !v.nodes.at(int(id)).isAlive() {
		return 0
	}
	if lh.HasHit && lh.Hit.NodeID == lh.ClickedNode {
		if lh.Hit.Owner == v.hitOwner {
			return id
		}
		return 0
	}
	if s != nil {
		if idx := s.Hit(); idx != nil {
			if reg, ok := idx.Find(lh.ClickedNode); ok && reg.Owner == v.hitOwner {
				return id
			}
		}
	}
	return 0
}

func (v *View) isModalPortalNode(id NodeID) bool {
	if !v.isPortalNode(id) {
		return false
	}
	if in := v.nodeInteractIf(id); in != nil {
		if po := in.portalAt(v); po != nil {
			return po.Modal
		}
	}
	return false
}

func (v *View) resolveClickAncestor(downTarget, upHit NodeID, ev input.SurfaceEvent, lh hit.RouterResult) NodeID {
	if v == nil || downTarget == 0 || upHit == 0 ||
		int(downTarget) >= v.nodes.len() || int(upHit) >= v.nodes.len() ||
		!v.nodes.at(int(downTarget)).isAlive() || !v.nodes.at(int(upHit)).isAlive() {
		return 0
	}
	if ev.Pointer == input.PointerTouch && lh.DragExceeded {
		return 0
	}
	var lca NodeID
	for a := downTarget; a != 0 && int(a) < v.nodes.len() && v.nodes.at(int(a)).isAlive(); {
		for b := upHit; b != 0 && int(b) < v.nodes.len() && v.nodes.at(int(b)).isAlive(); {
			if b == a {
				lca = a
				break
			}
			if v.isModalPortalNode(b) {
				break
			}
			b = v.nodes.at(int(b)).parent
		}
		if lca != 0 || v.isModalPortalNode(a) {
			break
		}
		a = v.nodes.at(int(a)).parent
	}
	if lca == 0 {
		return 0
	}
	for cur := downTarget; cur != 0 && cur != lca; cur = v.nodes.at(int(cur)).parent {
		if in := v.nodeInteractIf(cur); in != nil {
			if in.onClick != nil || in.hasSpanClick || in.input.OnClick != nil ||
				in.input.OnPointerDown != nil || in.onPointerDown != nil || in.input.OnPointerUp != nil ||
				in.input.OnPointerMove != nil || in.hasDragSource {
				return 0
			}
		}
	}
	if in := v.nodeInteractIf(lca); in != nil && in.hasDragSource && lh.DragExceeded {
		return 0
	}
	return lca
}

func (v *View) onEvent(s *engine.Surface, ev input.SurfaceEvent) input.EventOutcome {
	if v == nil || v.detached.Load() || s == nil {
		return input.OutcomeIgnored
	}
	lh := s.LastHit()

	switch ev.Kind {
	case input.PointerMove:
		v.lastPointerX = float32(ev.X)
		v.lastPointerY = float32(ev.Y)
		v.hasPointerPos = true
		if v.maybeStartDragOnMove(ev) {
			return input.OutcomeHandled
		}
		if v.activeDrag.state.Active {
			v.updateInternalDragOver(ev)
			return input.OutcomeHandled
		}
		var hoverHandled bool
		isCaptured := v.capturedNode != 0 || (s.Router() != nil && s.Router().Captured() != 0)
		if !isCaptured {
			var hitID NodeID
			if lh.HasHit {
				hitID = v.hitTargetNode(lh.Hit)
			}
			hoverHandled = v.updatePointerHover(hitID, ev)
		}
		var target NodeID
		if v.capturedNode != 0 {
			target = v.capturedNode
		} else if s.Router() != nil && s.Router().Captured() != 0 {
			capID := s.Router().Captured()
			if capID < uint64(v.nodes.len()) && v.nodes.at(int(capID)).isAlive() && (!lh.HasHit || lh.Hit.Owner == v.hitOwner) {
				target = NodeID(capID)
			}
		} else if lh.HasHit {
			target = v.hitTargetNode(lh.Hit)
		}
		if target != 0 {
			handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnPointerMove != nil {
					in.input.OnPointerMove(ie)
				}
			})
			if handled || hoverHandled {
				return input.OutcomeHandled
			}
		} else if hoverHandled {
			return input.OutcomeHandled
		}

	case input.PointerLeave:
		v.hasPointerPos = false
		if v.updatePointerHover(0, ev) {
			return input.OutcomeHandled
		}

	case input.PointerDown:
		v.lastPointerX = float32(ev.X)
		v.lastPointerY = float32(ev.Y)
		v.hasPointerPos = true
		v.suppressNextTextInput = false
		var target NodeID
		if lh.HasHit && lh.Hit.NodeID != 0 {
			target = v.hitTargetNode(lh.Hit)
		}
		if ev.Button == 0 && v.maybeDismissTopPortalOutside(ev, lh, target) {
			return input.OutcomeHandled
		}
		var handled, prevented bool
		if target != 0 {
			if ev.Button == 0 {
				v.beginPointerPress(target)
			}
			handled, prevented = v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.focus.Disabled {
					return
				}
				if in.input.OnPointerDown != nil {
					in.input.OnPointerDown(ie)
				}
				if !ie.stopProp && in.onPointerDown != nil {
					in.onPointerDown(ie)
				}
			})
		}
		focusChanged := false
		if ev.Button == 0 && !prevented {
			focusChanged = v.handlePointerDownFocus(target)
			if !handled && v.tryWindowDragOnPointerDown(target, ev.Clicks) {
				return input.OutcomeHandled
			}
			v.armPendingDrag(target, ev)
		}
		if handled || focusChanged {
			return input.OutcomeHandled
		}

	case input.PointerUp:
		var downTarget NodeID
		if ev.Button == 0 {
			if len(v.pressedChain) > 0 {
				downTarget = v.pressedChain[0]
			}
			v.clearPointerPress()
		}
		if ev.Button == 0 && v.activeDrag.state.Active {
			v.dropInternalDrag(ev)
			return input.OutcomeHandled
		}
		var upHandled, upPrevented bool
		var target NodeID
		if v.capturedNode != 0 {
			target = v.capturedNode
		} else if lh.HasHit && lh.Hit.NodeID != 0 {
			target = v.hitTargetNode(lh.Hit)
		}
		if ev.Button == 0 {
			v.capturedNode = 0
			v.clearPendingDrag()
		}
		if target != 0 {
			upHandled, upPrevented = v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnPointerUp != nil {
					in.input.OnPointerUp(ie)
				}
			})
		}
		var clickTarget NodeID
		if !upPrevented && ev.Button == 0 && !ev.Canceled {
			if lh.ClickedNode != 0 {
				clickTarget = v.clickedTargetNode(s, lh)
			} else if downTarget != 0 && lh.HasHit {
				if upHit := v.hitTargetNode(lh.Hit); upHit != 0 && upHit != downTarget {
					clickTarget = v.resolveClickAncestor(downTarget, upHit, ev, lh)
				}
			}
		}
		var clickHandled bool
		if clickTarget != 0 {
			clickHandled, _ = v.dispatchInputPath(clickTarget, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.focus.Disabled {
					return
				}
				if in.hasSpanClick {
					v.dispatchRichTextSpanClick(in.node, ie)
				}
				if !ie.stopProp && in.onClick != nil {
					in.onClick(ie)
				}
				if !ie.stopProp && in.input.OnClick != nil {
					in.input.OnClick(ie)
				}
			})
		}
		if ev.Button == 0 {
			var hoverHit NodeID
			if lh.HasHit {
				hoverHit = v.hitTargetNode(lh.Hit)
			}
			v.updatePointerHover(hoverHit, ev)
		}
		if upHandled || clickHandled {
			return input.OutcomeHandled
		}

	case input.PointerCancel, input.SurfaceBlur:
		v.clearPointerPress()
		capTarget := v.capturedNode
		v.capturedNode = 0
		v.suppressNextTextInput = false
		if ev.Kind == input.PointerCancel {
			v.cancelActiveDrag(false)
			target := capTarget
			if target == 0 && lh.HasHit && lh.Hit.NodeID != 0 {
				target = v.hitTargetNode(lh.Hit)
			}
			if target != 0 {
				handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
					if in.input.OnPointerCancel != nil {
						in.input.OnPointerCancel(ie)
					}
				})
				if handled {
					return input.OutcomeHandled
				}
			}
		}
		if ev.Kind == input.SurfaceBlur {
			v.hasPointerPos = false
			v.clearPendingDrag()
			if v.activeDrag.state.Active && !v.activeDrag.state.Payload.Native {
				v.cancelActiveDrag(false)
			}
			v.updatePointerHover(0, input.SurfaceEvent{Kind: input.PointerLeave, Timestamp: ev.Timestamp})
		}

	case input.SurfaceFocus:
		if v.surf != nil && v.surf.Router() != nil && v.focusedNode != 0 && v.isNodeFocusable(v.focusedNode) {
			v.surf.Router().SetFocus(uint64(v.focusedNode), 0, v.surf.Bindings(), v.surf.Motion())
			v.syncTextInput()
		}

	case input.AccessibilityOff:
		if v.accessSync != nil {
			v.accessSync.Flush(s)
		}

	case input.PointerScroll:
		if lh.ScrollHandled {
			return input.OutcomeHandled
		}
		target := v.hitTargetNode(lh.Hit)
		if !lh.HasHit || target == 0 {
			return input.OutcomeIgnored
		}
		handled, prevented := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
			if in.input.OnScroll != nil {
				in.input.OnScroll(ie)
			}
		})
		if !prevented {
			fallbackStart := target
			if lh.ScrollTarget != 0 && int(lh.ScrollTarget) < v.nodes.len() && v.nodes.at(int(lh.ScrollTarget)).isAlive() {
				fallbackStart = NodeID(lh.ScrollTarget)
			}
			if v.applyScrollFallback(fallbackStart, ev) {
				return input.OutcomeHandled
			}
		}
		if handled {
			return input.OutcomeHandled
		}

	case input.PointerLookUp:
		if !lh.HasHit {
			return input.OutcomeIgnored
		}
		target := v.hitTargetNode(lh.Hit)
		if target == 0 {
			return input.OutcomeIgnored
		}
		handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
			if in.input.OnPointerLookUp != nil {
				in.input.OnPointerLookUp(ie)
			}
		})
		if handled {
			return input.OutcomeHandled
		}

	case input.KeyPressed:
		v.suppressNextTextInput = false
		target := v.defaultKeyTarget(s)
		if ev.Key == input.KeyEscape {
			if v.activeDrag.state.Active {
				v.cancelActiveDrag(true)
				return input.OutcomeHandled
			}
			if v.dismissTopPortalAboveTargetOnEscape(target) {
				return input.OutcomeHandled
			}
		}
		if target != 0 {
			handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.onKeyDown != nil {
					in.onKeyDown(ie)
				}
				if !ie.stopProp && in.input.OnKeyDown != nil {
					in.input.OnKeyDown(ie)
				}
			})
			if handled {
				if keyMayProduceTextInput(ev) {
					v.suppressNextTextInput = true
				}
				return input.OutcomeHandled
			}
		}
		if ev.Key == input.KeyTab {
			if v.handleTabNavigation(ev.Mods&input.ModShift != 0) {
				return input.OutcomeHandled
			}
		}
		if ev.Key == input.KeyEscape {
			if v.activeDrag.state.Active {
				v.cancelActiveDrag(true)
				return input.OutcomeHandled
			}
			if v.dismissTopPortalOnEscape() {
				return input.OutcomeHandled
			}
		}

	case input.KeyReleased:
		v.suppressNextTextInput = false
		target := v.defaultKeyTarget(s)
		if target != 0 {
			handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnKeyUp != nil {
					in.input.OnKeyUp(ie)
				}
			})
			if handled {
				return input.OutcomeHandled
			}
		}

	case input.TextInput:
		if v.suppressNextTextInput && !ev.Replace {
			v.suppressNextTextInput = false
			return input.OutcomeHandled
		}
		v.suppressNextTextInput = false
		target := v.defaultKeyTarget(s)
		if target != 0 {
			handled, prevented := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnTextInput != nil {
					in.input.OnTextInput(ie)
				}
			})
			if prevented {
				return input.OutcomeHandled
			}
			if v.handleTextInputIME(ev) || handled {
				return input.OutcomeTextInput
			}
		} else if v.handleTextInputIME(ev) {
			return input.OutcomeTextInput
		}

	case input.TextComposition:
		v.suppressNextTextInput = false
		if v.handleTextCompositionIME(ev) {
			return input.OutcomeTextInput
		}

	case input.SurfaceCommand:
		target := v.defaultKeyTarget(s)
		if target != 0 {
			handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnCommand != nil {
					in.input.OnCommand(ie)
				}
			})
			if handled {
				return input.OutcomeHandled
			}
		}

	case input.SurfaceCommandEnabled:
		target := v.defaultKeyTarget(s)
		if target != 0 {
			handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnCommandEnabled != nil {
					in.input.OnCommandEnabled(ie)
				}
			})
			if handled {
				return input.OutcomeHandled
			}
		}

	case input.AccessAction:
		if v.handleAccessAction(ev) {
			return input.OutcomeHandled
		}

	case input.DataDragOver, input.DataDragLeave, input.DataDrop,
		input.FileDragOver, input.FileDragLeave, input.FileDrop:
		return v.handleExternalDragEvent(ev)
	}

	return input.OutcomeIgnored
}

func (v *View) defaultKeyTarget(s *engine.Surface) NodeID {
	topModal := v.topModalPortal()
	if v.focusedNode != 0 && int(v.focusedNode) < v.nodes.len() && v.nodes.at(int(v.focusedNode)).isAlive() && v.isNodeVisibleInTree(v.focusedNode) {
		if topModal == nil || v.isDescendantOrEqual(v.focusedNode, topModal.id) || v.isInModalExemptPortal(v.focusedNode) {
			return v.focusedNode
		}
	}
	if s != nil && s.Router() != nil && s.Router().Focused() != 0 {
		fid := NodeID(s.Router().Focused())
		if int(fid) < v.nodes.len() && v.nodes.at(int(fid)).isAlive() && v.isNodeVisibleInTree(fid) {
			if topModal == nil || v.isDescendantOrEqual(fid, topModal.id) || v.isInModalExemptPortal(fid) {
				return fid
			}
		}
	}
	if topModal != nil {
		return topModal.id
	}
	if v.rootNode != 0 && int(v.rootNode) < v.nodes.len() {
		fc := v.nodes.at(int(v.rootNode)).firstChild
		if fc != 0 && v.nodes.at(int(fc)).nextSibling == 0 {
			return fc
		}
	}
	return v.rootNode
}

func (v *View) applyScrollFallback(start NodeID, ev input.SurfaceEvent) bool {
	mot := v.surf.Motion()
	if mot == nil {
		return false
	}
	for cur := start; cur != 0 && int(cur) < v.nodes.len() && v.nodes.at(int(cur)).isAlive(); cur = v.nodes.at(int(cur)).parent {
		n := v.nodes.at(int(cur))
		if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 {
			if scIdx := v.coldLayouts.at(int(n.coldLayout)).scrollIdx; scIdx != 0 {
				cs := &v.coldScrolls[scIdx]
				applied := false
				if cs.trackX.IsValid() && (ev.DX != 0 || ev.ScrollPhase != input.ScrollPhaseNone) {
					if mot.ApplyScrollMomentum(cs.trackX, float32(ev.DX), ev.ScrollPhase, ev.Precise, ev.Momentum, 0, nil) {
						applied = true
					}
				}
				if cs.trackY.IsValid() && (ev.DY != 0 || ev.ScrollPhase != input.ScrollPhaseNone) {
					if mot.ApplyScrollMomentum(cs.trackY, float32(ev.DY), ev.ScrollPhase, ev.Precise, ev.Momentum, 0, nil) {
						applied = true
					}
				}
				if applied {
					v.surf.MarkDirty(input.DirtyMotion)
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

// keyMayProduceTextInput reports whether a KeyPressed event might be followed by
// a companion TextInput event for the same keystroke. Non-printable keys
// (Backspace, Delete, arrows, Enter, Escape, shortcuts) never emit TextInput,
// so marking them as suppressing would swallow a subsequent unrelated TextInput.
func keyMayProduceTextInput(ev input.SurfaceEvent) bool {
	if ev.Text != "" {
		return true
	}
	if ev.Mods&(input.ModCtrl|input.ModSuper) != 0 {
		return false
	}
	switch ev.Key {
	case input.KeyUnknown,
		input.KeySpace,
		input.KeyMinus, input.KeyEqual,
		input.KeyComma, input.KeyPeriod, input.KeySlash,
		input.KeySemicolon, input.KeyQuote,
		input.KeyBracketLeft, input.KeyBracketRight,
		input.KeyBackslash, input.KeyBackquote:
		return true
	}
	return (ev.Key >= input.Key0 && ev.Key <= input.Key9) ||
		(ev.Key >= input.KeyA && ev.Key <= input.KeyZ)
}
