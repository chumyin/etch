package ui

import (
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

func (v *View) ensureInteract(id NodeID) *interactNodeState {
	if v.interacts == nil {
		v.interacts = make(map[NodeID]*interactNodeState, 16)
	}
	in := v.interacts[id]
	if in == nil {
		in = &interactNodeState{}
		v.interacts[id] = in
	}
	return in
}

func (v *View) ensureTransform(id NodeID) *transformNodeState {
	if v.transforms == nil {
		v.transforms = make(map[NodeID]*transformNodeState, 8)
	}
	tr := v.transforms[id]
	if tr == nil {
		tr = &transformNodeState{sx: 1, sy: 1}
		v.transforms[id] = tr
	}
	v.visuals[id].HasTransform = true
	return tr
}

func (h Handle) Input(inp Input) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	in := h.c.v.ensureInteract(h.id)
	in.input, in.hasInput = inp, true
	h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagHoverable | hit.FlagPressable)
	return h
}

func (h Handle) Cursor(cur input.Cursor) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].Cursor = cur
	}
	return h
}

func (h Handle) OnClick(fn func(*InputEvent)) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureInteract(h.id).onClick = fn
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagPressable)
	}
	return h
}

func (h Handle) OnPointerDown(fn func(*InputEvent)) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureInteract(h.id).onPointerDown = fn
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagPressable)
	}
	return h
}

func (h Handle) OnHover(fn func(entered bool)) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureInteract(h.id).onHover = fn
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagHoverable)
	}
	return h
}

func (h Handle) OnKeyDown(fn func(*InputEvent)) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureInteract(h.id).onKeyDown = fn
	}
	return h
}

func (h Handle) HitSlop(e Edge) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.boxes[h.id].HitSlop = [4]float32{e.Top, e.Right, e.Bottom, e.Left}
		h.c.v.boxes[h.id].HasHitSlop = true
	}
	return h
}

func (h Handle) Opaque() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagOpaque)
	}
	return h
}

func (h Handle) PassThrough() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagPassThrough)
	}
	return h
}

func (h Handle) PreserveFocus() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagPreserveFocus)
	}
	return h
}

func (h Handle) FocusNode(fn FocusNode) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		in := h.c.v.ensureInteract(h.id)
		in.focusNode, in.hasFocusNode, in.focusable = fn, true, true
		if fn.Trap {
			h.c.v.hasFocusTraps = true
		}
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagFocusable)
	}
	return h
}

func (h Handle) Focusable() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureInteract(h.id).focusable = true
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagFocusable)
	}
	return h
}

func (h Handle) Key() NodeKey {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.c.v.headers[h.id].Key
	}
	return 0
}

func (h Handle) DragWindow() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].HitFlags |= uint16(hit.FlagDragWindow)
	}
	return h
}

func (h Handle) TabIndex(idx int) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		in := h.c.v.ensureInteract(h.id)
		in.tabIndex, in.hasTabIndex = idx, true
	}
	return h
}

func (h Handle) Disabled(disabled bool) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		if disabled {
			h.c.v.headers[h.id].Flags |= nodeFlagDisabled
		} else {
			h.c.v.headers[h.id].Flags &^= nodeFlagDisabled
		}
	}
	return h
}

func (h Handle) OnFocus(fn func(visible bool)) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureInteract(h.id).onFocus = fn
	}
	return h
}

func (h Handle) OnBlur(fn func()) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureInteract(h.id).onBlur = fn
	}
	return h
}

func (h Handle) FocusTrap() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].Flags |= nodeFlagFocusTrap
		h.c.v.hasFocusTraps = true
	}
	return h
}

func (h Handle) CaptureShortcuts(on bool) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureInteract(h.id).captureShortcuts = on
	}
	return h
}

func (h Handle) DragSource(ds DragSource) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.dragSources == nil {
			v.dragSources = make(map[NodeID]DragSource, 4)
		}
		v.dragSources[h.id] = ds
		v.headers[h.id].HitFlags |= uint16(hit.FlagDraggable)
	}
	return h
}

func (h Handle) DropTarget(dt DropTarget) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.dropTargets == nil {
			v.dropTargets = make(map[NodeID]DropTarget, 4)
		}
		v.dropTargets[h.id] = dt
		v.headers[h.id].HitFlags |= uint16(hit.FlagDropTarget)
	}
	return h
}

func (h Handle) Portal(opts PortalOpts) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.portals == nil {
			v.portals = make(map[NodeID]PortalOpts, 4)
		}
		v.portals[h.id] = opts
		v.headers[h.id].Flags |= nodeFlagPortal | nodeFlagFloat
		v.markNodeDirty(h.id, nodeDirtyLayout)
		if opts.FocusTrap {
			h = h.FocusTrap()
		}
		if opts.AnchorRef != nil {
			h = h.AnchorTo(opts.AnchorRef, opts.Anchor)
		}
	}
	return h
}

func (h Handle) BgBrush(b Brush) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.brushes == nil {
			v.brushes = make(map[NodeID]Brush, 8)
		}
		v.brushes[h.id] = b.detached()
		v.visuals[h.id].HasBrush = b.Active()
		v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Bg(col Color) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	v.visuals[h.id].BgRGBA, v.visuals[h.id].HasBg = col.Premul(), true
	if col.handle != 0 {
		if v.colorBinds == nil {
			v.colorBinds = make(map[NodeID]colorBindNode, 8)
		}
		cb := v.colorBinds[h.id]
		cb.bg = col
		v.colorBinds[h.id] = cb
	}
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

func (h Handle) Fg(col Color) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	v.visuals[h.id].FgRGBA, v.visuals[h.id].HasFg = col.Premul(), true
	if col.handle != 0 {
		if v.colorBinds == nil {
			v.colorBinds = make(map[NodeID]colorBindNode, 8)
		}
		cb := v.colorBinds[h.id]
		cb.fg = col
		v.colorBinds[h.id] = cb
	}
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

func (h Handle) Opacity(alpha float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.visuals[h.id].Opacity = clamp01(alpha)
		h.c.v.visuals[h.id].HasOpacity = true
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) BindOpacity(alpha Float) Handle {
	h = h.Opacity(alpha.val)
	if h.id != 0 && h.c != nil && h.c.v != nil && alpha.handle != 0 {
		h.c.v.ensureTransform(h.id).chOpacity = alpha
	}
	return h
}

func (h Handle) Radius(r float32) Handle { return h.Corners(r, r, r, r) }

func (h Handle) Corners(tl, tr, br, bl float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.visuals[h.id].Radii = [4]float32{max(tl, 0), max(tr, 0), max(br, 0), max(bl, 0)}
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) CornerStyle(cs CornerStyle) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].CornerStyle = cs
	}
	return h
}

func (h Handle) Border(b Border) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.borders == nil {
			v.borders = make(map[NodeID]Border, 8)
		}
		v.borders[h.id] = b
		v.visuals[h.id].HasBorder = b.active()
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}

func (h Handle) Shadow(shadows ...Shadow) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.shadows == nil {
			v.shadows = make(map[NodeID][]Shadow, 8)
		}
		v.shadows[h.id] = append(v.shadows[h.id][:0], shadows...)
		v.visuals[h.id].HasShadow = len(shadows) > 0
		v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Blur(b Blur) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		if b.Backdrop {
			h.c.v.visuals[h.id].BackdropBlur = max(b.Radius, 0)
		} else {
			h.c.v.visuals[h.id].BlurRadius = max(b.Radius, 0)
			h.c.v.visuals[h.id].Isolate = true
		}
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Filters(filters ...Filter) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.filters == nil {
			v.filters = make(map[NodeID]filterNodeState, 4)
		}
		f := v.filters[h.id]
		f.filters = append(f.filters[:0], filters...)
		v.filters[h.id] = f
		v.visuals[h.id].Isolate = true
		v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) BackdropFilters(filters ...Filter) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.filters == nil {
			v.filters = make(map[NodeID]filterNodeState, 4)
		}
		f := v.filters[h.id]
		f.backdrop = append(f.backdrop[:0], filters...)
		v.filters[h.id] = f
		v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Clip(mode ClipMode) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].ClipMode = mode
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Isolate(blend BlendMode) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.visuals[h.id].Blend, h.c.v.visuals[h.id].Isolate = blend, true
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Translate(x, y float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		tr := h.c.v.ensureTransform(h.id)
		tr.tx, tr.ty = x, y
	}
	return h
}
func (h Handle) BindTranslate(x, y Float) Handle {
	h = h.Translate(x.val, y.val)
	if h.id != 0 && h.c != nil && h.c.v != nil {
		tr := h.c.v.ensureTransform(h.id)
		tr.chX, tr.chY = x, y
	}
	return h
}
func (h Handle) TranslateX(x float32) Handle   { return h.Translate(x, 0) }
func (h Handle) TranslateY(y float32) Handle   { return h.Translate(0, y) }
func (h Handle) BindTranslateX(x Float) Handle { return h.BindTranslate(x, Float{}) }
func (h Handle) BindTranslateY(y Float) Handle { return h.BindTranslate(Float{}, y) }
func (h Handle) Scale(s float32) Handle        { return h.ScaleXY(s, s) }
func (h Handle) BindScale(s Float) Handle      { return h.BindScaleXY(s, s) }
func (h Handle) ScaleXY(sx, sy float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		tr := h.c.v.ensureTransform(h.id)
		tr.sx, tr.sy, tr.hasScale = sx, sy, true
	}
	return h
}
func (h Handle) BindScaleXY(sx, sy Float) Handle {
	h = h.ScaleXY(sx.val, sy.val)
	if h.id != 0 && h.c != nil && h.c.v != nil {
		tr := h.c.v.ensureTransform(h.id)
		tr.chSX, tr.chSY = sx, sy
	}
	return h
}
func (h Handle) BindScaleX(sx Float) Handle { return h.BindScaleXY(sx, ConstFloat(1)) }
func (h Handle) BindScaleY(sy Float) Handle { return h.BindScaleXY(ConstFloat(1), sy) }
func (h Handle) Rotate(rad float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		tr := h.c.v.ensureTransform(h.id)
		tr.rot, tr.hasRot = rad, true
	}
	return h
}
func (h Handle) BindRotate(rad Float) Handle {
	h = h.Rotate(rad.val)
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.ensureTransform(h.id).chRot = rad
	}
	return h
}
func (h Handle) TransformOrigin(ox, oy float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		tr := h.c.v.ensureTransform(h.id)
		tr.ox, tr.oy, tr.hasOrigin = ox, oy, true
	}
	return h
}
func (h Handle) Transform3D(m [16]float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		tr := h.c.v.ensureTransform(h.id)
		tr.mat4, tr.hasMat4 = m, true
	}
	return h
}

func (h Handle) ZOrder(z int32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		old := h.c.v.headers[h.id].ZOrder
		h.c.v.headers[h.id].ZOrder = z
		if (old < 0) != (z < 0) && h.c.v.headers[h.id].Parent != 0 {
			h.c.v.adjustNegZParent(h.c.v.headers[h.id].Parent, z < 0)
		}
		h.c.v.hitOrderDirty = true
	}
	return h
}

func (h Handle) TextInput(opts TextInputOpts) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.textInputs == nil {
			v.textInputs = make(map[NodeID]TextInputOpts, 4)
		}
		v.textInputs[h.id] = opts
		v.headers[h.id].Flags |= nodeFlagTextInput
	}
	return h
}

func (h Handle) Access(a Access) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.accesses == nil {
			v.accesses = make(map[NodeID]Access, 8)
		}
		v.accesses[h.id] = a
		v.headers[h.id].Flags |= nodeFlagAccess
		if a.TestID != "" {
			if v.testIDs == nil {
				v.testIDs = make(map[NodeID]string, 8)
			}
			v.testIDs[h.id] = a.TestID
		}
	}
	return h
}

func (h Handle) AccessVirtual(p AccessProvider) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil && p != nil {
		v := h.c.v
		if v.accessProviders == nil {
			v.accessProviders = make(map[NodeID]AccessProvider, 4)
		}
		v.accessProviders[h.id] = p
		v.headers[h.id].Flags |= nodeFlagAccess
	}
	return h
}

func (h Handle) AddControls(refs ...*Ref) Handle     { return h.addAccessRel(0, refs) }
func (h Handle) AddDescribedBy(refs ...*Ref) Handle  { return h.addAccessRel(1, refs) }
func (h Handle) AddErrorMessage(refs ...*Ref) Handle { return h.addAccessRel(2, refs) }
func (h Handle) SetInvalid(inv bool) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.accessRels == nil {
			v.accessRels = make(map[NodeID]accessRelNode, 4)
		}
		r := v.accessRels[h.id]
		r.invalid = inv
		v.accessRels[h.id] = r
		v.headers[h.id].Flags |= nodeFlagAccess
	}
	return h
}
func (h Handle) addAccessRel(kind int, refs []*Ref) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.accessRels == nil {
			v.accessRels = make(map[NodeID]accessRelNode, 4)
		}
		r := v.accessRels[h.id]
		switch kind {
		case 0:
			r.controls = append(r.controls, refs...)
		case 1:
			r.describedBy = append(r.describedBy, refs...)
		case 2:
			r.errorMessage = append(r.errorMessage, refs...)
		}
		v.accessRels[h.id] = r
		v.headers[h.id].Flags |= nodeFlagAccess
	}
	return h
}

func (h Handle) TestID(id string) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		v := h.c.v
		if v.testIDs == nil {
			v.testIDs = make(map[NodeID]string, 8)
		}
		v.testIDs[h.id] = id
	}
	return h
}
