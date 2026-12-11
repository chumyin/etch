package ui

import (
	"slices"

	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

func (v *View) ensureInteract(id NodeID) *interactNodeState {
	return allocPooled(&v.interactPool, &v.interactFree, &v.hdr(id).InteractIdx)
}

func addSparseNodeID(list *[]NodeID, id NodeID) {
	if id != 0 && !slices.Contains(*list, id) {
		*list = append(*list, id)
	}
}

func (v *View) markSemanticEmitDirty(id NodeID) {
	v.markNodeDirty(id, nodeDirtySubtreeEmit)
	if !v.inScopeBuild {
		v.markEmitDirty()
	}
}

func (h Handle) Input(inp Input) Handle {
	if !h.ok() {
		return h
	}
	v := h.c.v
	in := v.ensureInteract(h.id)
	hadLH := in.hasInput && in.input.OnLayoutHover != nil
	hasLH := inp.OnLayoutHover != nil
	if hadLH != hasLH {
		if hasLH {
			v.layoutHoverCount++
			addSparseNodeID(&v.layoutHoverNodes, h.id)
		} else {
			v.layoutHoverCount = max(v.layoutHoverCount-1, 0)
		}
	}
	in.input, in.hasInput = inp, true
	hf := uint16(hit.FlagHoverable | hit.FlagPressable)
	if inp.PassThrough {
		hf |= uint16(hit.FlagPassThrough)
	}
	if inp.Opaque {
		hf |= uint16(hit.FlagOpaque)
	}
	if inp.PreserveFocus {
		hf |= uint16(hit.FlagPreserveFocus)
	}
	v.hdr(h.id).HitFlags |= hf
	if inp.HitSlop != (Edge{}) {
		h.HitSlop(inp.HitSlop)
	}
	v.markSemanticEmitDirty(h.id)
	return h
}

func (h Handle) Cursor(cur input.Cursor) Handle {
	if h.ok() {
		h.c.v.hdr(h.id).Cursor = cur
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}

func (h Handle) OnClick(fn func(*InputEvent)) Handle {
	if h.ok() {
		h.c.v.ensureInteract(h.id).onClick = fn
		h.c.v.hdr(h.id).HitFlags |= uint16(hit.FlagPressable)
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}

func (h Handle) setHitFlag(f hit.NodeFlags) Handle {
	if h.ok() {
		h.c.v.hdr(h.id).HitFlags |= uint16(f)
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}
func (h Handle) setInteract(f hit.NodeFlags, fn func(*interactNodeState)) Handle {
	if h.ok() {
		fn(h.c.v.ensureInteract(h.id))
		h.c.v.hdr(h.id).HitFlags |= uint16(f)
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}
func (v *View) syncShortcutDelta(id NodeID, in *interactNodeState, wasCap bool) {
	nowCap := in.captureShortcuts || (in.hasFocusNode && in.focusNode.CaptureShortcuts)
	if wasCap != nowCap {
		if nowCap {
			v.shortcutCapCount++
			addSparseNodeID(&v.shortcutCaptureNodes, id)
		} else {
			v.shortcutCapCount = max(v.shortcutCapCount-1, 0)
		}
	}
}
func (h Handle) OnPointerDown(fn func(*InputEvent)) Handle {
	return h.setInteract(hit.FlagPressable, func(in *interactNodeState) { in.onPointerDown = fn })
}
func (h Handle) OnHover(fn func(entered bool)) Handle {
	return h.setInteract(hit.FlagHoverable, func(in *interactNodeState) { in.onHover = fn })
}
func (h Handle) OnKeyDown(fn func(*InputEvent)) Handle {
	return h.setInteract(0, func(in *interactNodeState) { in.onKeyDown = fn })
}
func (h Handle) HitSlop(e Edge) Handle {
	if h.ok() {
		h.c.v.box(h.id).HitSlop = [4]float32{e.Top, e.Right, e.Bottom, e.Left}
		h.c.v.box(h.id).HasHitSlop = true
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}
func (h Handle) Opaque() Handle        { return h.setHitFlag(hit.FlagOpaque) }
func (h Handle) PassThrough() Handle   { return h.setHitFlag(hit.FlagPassThrough) }
func (h Handle) PreserveFocus() Handle { return h.setHitFlag(hit.FlagPreserveFocus) }
func (h Handle) Focusable() Handle {
	if h.ok() {
		h.c.v.focusOrderDirty = true
	}
	return h.setHitFlag(hit.FlagFocusable)
}
func (h Handle) DragWindow() Handle { return h.setHitFlag(hit.FlagDragWindow) }
func (h Handle) TabIndex(idx int) Handle {
	if h.ok() {
		h.c.v.focusOrderDirty = true
	}
	return h.setInteract(0, func(in *interactNodeState) { in.tabIndex, in.hasTabIndex = idx, true })
}
func (h Handle) OnFocus(fn func(visible bool)) Handle {
	if h.ok() {
		h.c.v.focusOrderDirty = true
	}
	return h.setInteract(0, func(in *interactNodeState) { in.onFocus = fn })
}
func (h Handle) OnBlur(fn func()) Handle {
	if h.ok() {
		h.c.v.focusOrderDirty = true
	}
	return h.setInteract(0, func(in *interactNodeState) { in.onBlur = fn })
}
func (h Handle) FocusNode(fn FocusNode) Handle {
	if h.ok() {
		v := h.c.v
		in := v.ensureInteract(h.id)
		wasCap := in.captureShortcuts || (in.hasFocusNode && in.focusNode.CaptureShortcuts)
		in.focusNode, in.hasFocusNode = fn, true
		v.syncShortcutDelta(h.id, in, wasCap)
		if fn.Trap {
			v.hasFocusTraps = true
			addSparseNodeID(&v.focusTrapNodes, h.id)
		}
		v.hdr(h.id).HitFlags |= uint16(hit.FlagFocusable)
		v.focusOrderDirty = true
		if v.surf != nil && v.surf.AccessibilityOn() {
			v.markSemanticEmitDirty(h.id)
		}
	}
	return h
}
func (h Handle) Key() NodeKey {
	if h.ok() {
		return h.c.v.hdr(h.id).Key
	}
	return 0
}
func (h Handle) Disabled(disabled bool) Handle {
	if h.ok() {
		if disabled {
			h.c.v.hdr(h.id).Flags |= nodeFlagDisabled
		} else {
			h.c.v.hdr(h.id).Flags &^= nodeFlagDisabled
		}
		h.c.v.focusOrderDirty = true
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}
func (h Handle) FocusTrap() Handle {
	if h.ok() {
		h.c.v.hdr(h.id).Flags |= nodeFlagFocusTrap
		h.c.v.hasFocusTraps = true
		addSparseNodeID(&h.c.v.focusTrapNodes, h.id)
		h.c.v.focusOrderDirty = true
	}
	return h
}
func (h Handle) CaptureShortcuts(on bool) Handle {
	if h.ok() {
		v := h.c.v
		in := v.ensureInteract(h.id)
		wasCap := in.captureShortcuts || (in.hasFocusNode && in.focusNode.CaptureShortcuts)
		in.captureShortcuts = on
		v.syncShortcutDelta(h.id, in, wasCap)
	}
	return h
}

func (h Handle) DragSource(ds DragSource) Handle {
	if h.ok() {
		setNodeSparse(h.c.v, h.id, sparseDragSource, &h.c.v.dragSources, ds)
		h.c.v.hdr(h.id).HitFlags |= uint16(hit.FlagDraggable)
	}
	return h
}

func (h Handle) DropTarget(dt DropTarget) Handle {
	if h.ok() {
		setNodeSparse(h.c.v, h.id, sparseDropTarget, &h.c.v.dropTargets, dt)
		h.c.v.hdr(h.id).HitFlags |= uint16(hit.FlagDropTarget)
	}
	return h
}

func (h Handle) TextInput(opts TextInputOpts) Handle {
	if h.ok() {
		setNodeSparse(h.c.v, h.id, sparseTextInput, &h.c.v.textInputs, opts)
		h.c.v.hdr(h.id).Flags |= nodeFlagTextInput
		h.c.v.focusOrderDirty = true
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}

func (h Handle) Access(a Access) Handle {
	if h.ok() {
		v := h.c.v
		setNodeSparse(v, h.id, sparseAccess, &v.accesses, a)
		v.hdr(h.id).Flags |= nodeFlagAccess
		if a.TestID != "" {
			setNodeSparse(v, h.id, sparseTestID, &v.testIDs, a.TestID)
		}
		if v.surf != nil && v.surf.AccessibilityOn() {
			v.markSemanticEmitDirty(h.id)
		}
	}
	return h
}

func (h Handle) AccessVirtual(p AccessProvider) Handle {
	if h.ok() && p != nil {
		setNodeSparse(h.c.v, h.id, sparseAccessProvider, &h.c.v.accessProviders, p)
		h.c.v.hdr(h.id).Flags |= nodeFlagAccess
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}

func (h Handle) AddControls(refs ...*Ref) Handle     { return h.addAccessRel(0, refs) }
func (h Handle) AddDescribedBy(refs ...*Ref) Handle  { return h.addAccessRel(1, refs) }
func (h Handle) AddErrorMessage(refs ...*Ref) Handle { return h.addAccessRel(2, refs) }
func (h Handle) SetInvalid(inv bool) Handle {
	if h.ok() {
		r := h.c.v.accessRels[h.id]
		r.invalid = inv
		setNodeSparse(h.c.v, h.id, sparseAccessRel, &h.c.v.accessRels, r)
		h.c.v.hdr(h.id).Flags |= nodeFlagAccess
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}
func (h Handle) addAccessRel(kind int, refs []*Ref) Handle {
	if h.ok() {
		r := h.c.v.accessRels[h.id]
		switch kind {
		case 0:
			r.controls = append(r.controls, refs...)
		case 1:
			r.describedBy = append(r.describedBy, refs...)
		case 2:
			r.errorMessage = append(r.errorMessage, refs...)
		}
		setNodeSparse(h.c.v, h.id, sparseAccessRel, &h.c.v.accessRels, r)
		h.c.v.hdr(h.id).Flags |= nodeFlagAccess
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}

func (h Handle) TestID(id string) Handle {
	if h.ok() {
		setNodeSparse(h.c.v, h.id, sparseTestID, &h.c.v.testIDs, id)
	}
	return h
}
