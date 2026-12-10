package ui

import (
	"math"
	"slices"

	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

func (h Handle) ok() bool { return h.id != 0 && h.c != nil && h.c.v != nil }

func (v *View) ensureInteract(id NodeID) *interactNodeState {
	return allocPooled(&v.interactPool, &v.interactFree, &v.hdr(id).InteractIdx)
}

func (v *View) ensureTransform(id NodeID) *transformNodeState {
	if v.transforms == nil {
		v.transforms = make(map[NodeID]*transformNodeState, 8)
	}
	v.hdr(id).SparseMask |= sparseTransform
	tr := v.transforms[id]
	if tr == nil {
		tr = &transformNodeState{sx: 1, sy: 1}
		setNodeSparse(v, id, sparseTransform, &v.transforms, tr)
	}
	v.vis(id).HasTransform = true
	return tr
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
	if h.id == 0 || h.c == nil || h.c.v == nil {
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
	in.preserveFocus = inp.PreserveFocus
	in.opaque = inp.Opaque
	in.passThrough = inp.PassThrough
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
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.hdr(h.id).Cursor = cur
		h.c.v.markSemanticEmitDirty(h.id)
	}
	return h
}

func (h Handle) OnClick(fn func(*InputEvent)) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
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
	return h.setInteract(hit.FlagFocusable, func(in *interactNodeState) { in.focusable = true })
}
func (h Handle) DragWindow() Handle    { return h.setHitFlag(hit.FlagDragWindow) }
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
		in.focusNode, in.hasFocusNode, in.focusable = fn, true, true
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

func (h Handle) Portal(opts PortalOpts) Handle {
	if h.ok() {
		v := h.c.v
		setNodeSparse(v, h.id, sparsePortal, &v.portals, opts)
		v.hdr(h.id).Flags |= nodeFlagPortal | nodeFlagFloat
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
	if h.ok() {
		v := h.c.v
		setNodeSparse(v, h.id, sparseBrush, &v.brushes, b.detached())
		v.vis(h.id).HasBrush = b.Active()
		v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (v *View) markVisualFacetDirty(id NodeID) {
	if !v.inScopeBuild || v.hdr(id).Flags&nodeFlagReusedBuild == 0 {
		v.markNodeDirty(id, nodeDirtySubtreeEmit)
	}
}

func (v *View) markLayoutFacetDirty(id NodeID) {
	if !v.inScopeBuild || v.hdr(id).Flags&nodeFlagReusedBuild == 0 {
		v.markNodeDirty(id, nodeDirtyLayout)
	}
}

func (h Handle) setColorFacet(col Color, isBg bool) Handle {
	if !h.ok() {
		return h
	}
	v := h.c.v
	if isBg {
		v.vis(h.id).BgRGBA, v.vis(h.id).HasBg = col.Premul(), true
	} else {
		v.vis(h.id).FgRGBA, v.vis(h.id).HasFg = col.Premul(), true
	}
	leafKey := uint8(3)
	if isBg {
		leafKey = 2
	}
	attachedLeaf := false
	if col.handle != 0 {
		if expr, ok := h.c.colorExprAt(col.handle); ok && expr.kind == colorExprState && expr.baseState != nil {
			st := expr.baseState
			target := packLeafTarget(h.id, v.hdr(h.id).Gen)
			notifyFn := notifyColorFgLeaf
			if isBg {
				notifyFn = notifyColorBgLeaf
			}
			v.setNodeLeafUnsub(h.id, leafKey, func(view *View) {
				st.detachLeaf(view, target)
			})
			st.attachLeaf(v, target, notifyFn)
			attachedLeaf = true
		} else {
			cb := v.colorBinds[h.id]
			if isBg {
				cb.bg = col
			} else {
				cb.fg = col
			}
			setNodeSparse(v, h.id, sparseColorBind, &v.colorBinds, cb)
		}
	}
	if !attachedLeaf {
		v.setNodeLeafUnsub(h.id, leafKey, nil)
	}
	v.markVisualFacetDirty(h.id)
	return h
}
func (h Handle) Bg(col Color) Handle { return h.setColorFacet(col, true) }
func (h Handle) Fg(col Color) Handle { return h.setColorFacet(col, false) }

func (h Handle) Opacity(alpha float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.vis(h.id).Opacity = clamp01(alpha)
		h.c.v.vis(h.id).HasOpacity = true
		h.c.v.markVisualFacetDirty(h.id)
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
		h.c.v.vis(h.id).Radii = [4]float32{max(tl, 0), max(tr, 0), max(br, 0), max(bl, 0)}
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) CornerStyle(cs CornerStyle) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.hdr(h.id).CornerStyle = cs
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) Border(b Border) Handle {
	if h.ok() {
		v := h.c.v
		setNodeSparse(v, h.id, sparseBorder, &v.borders, b)
		v.vis(h.id).HasBorder = b.active()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Shadow(shadows ...Shadow) Handle {
	if h.ok() {
		v := h.c.v
		if len(shadows) == 0 {
			if s := v.shadows[h.id]; s != nil {
				if cap(s) <= 8 && len(v.freeShadowSlices) < 4096 {
					v.freeShadowSlices = append(v.freeShadowSlices, s[:0])
				}
				delete(v.shadows, h.id)
			}
			v.hdr(h.id).SparseMask &^= sparseShadow
			v.vis(h.id).HasShadow = false
		} else {
			dst := v.shadows[h.id][:0]
			if cap(dst) < len(shadows) {
				if n := len(v.freeShadowSlices); n > 0 && cap(v.freeShadowSlices[n-1]) >= len(shadows) {
					dst = v.freeShadowSlices[n-1][:0]
					v.freeShadowSlices[n-1] = nil
					v.freeShadowSlices = v.freeShadowSlices[:n-1]
				}
			}
			setNodeSparse(v, h.id, sparseShadow, &v.shadows, append(dst, shadows...))
			v.vis(h.id).HasShadow = true
		}
		v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Blur(b Blur) Handle {
	if h.ok() {
		vis := h.c.v.vis(h.id)
		if b.Backdrop {
			vis.BackdropBlur = max(b.Radius, 0)
			if b.Progressive {
				dx, dy := b.DirX, b.DirY
				if dx == 0 && dy == 0 {
					dy = -1
				} else {
					n := math.Hypot(float64(dx), float64(dy))
					if n > 0 && !math.IsInf(n, 0) && !math.IsNaN(n) {
						dx, dy = float32(float64(dx)/n), float32(float64(dy)/n)
					} else {
						dx, dy = 0, -1
					}
				}
				vis.BackdropProgDir = [2]float32{dx, dy}
				vis.BackdropProgStart = clamp01(b.StartFrac)
			} else {
				vis.BackdropProgDir = [2]float32{}
				vis.BackdropProgStart = 0
			}
		} else {
			vis.BlurRadius, vis.Isolate = max(b.Radius, 0), true
		}
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Filters(filters ...Filter) Handle {
	if h.ok() {
		f := h.c.v.filters[h.id]
		f.filters = append(f.filters[:0], filters...)
		setNodeSparse(h.c.v, h.id, sparseFilter, &h.c.v.filters, f)
		h.c.v.vis(h.id).Isolate = true
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) BackdropFilters(filters ...Filter) Handle {
	if h.ok() {
		f := h.c.v.filters[h.id]
		f.backdrop = append(f.backdrop[:0], filters...)
		setNodeSparse(h.c.v, h.id, sparseFilter, &h.c.v.filters, f)
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func (h Handle) Clip(mode ClipMode) Handle {
	if h.ok() {
		h.c.v.hdr(h.id).ClipMode = mode
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) Isolate(blend BlendMode) Handle {
	if h.ok() {
		h.c.v.vis(h.id).Blend, h.c.v.vis(h.id).Isolate = blend, true
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) setXF(fn func(*transformNodeState)) Handle {
	if h.ok() {
		fn(h.c.v.ensureTransform(h.id))
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}
func (h Handle) Translate(x, y float32) Handle   { return h.setXF(func(t *transformNodeState) { t.tx, t.ty = x, y }) }
func (h Handle) BindTranslate(x, y Float) Handle { return h.setXF(func(t *transformNodeState) { t.tx, t.ty, t.chX, t.chY = x.val, y.val, x, y }) }
func (h Handle) TranslateX(x float32) Handle     { return h.Translate(x, 0) }
func (h Handle) TranslateY(y float32) Handle     { return h.Translate(0, y) }
func (h Handle) BindTranslateX(x Float) Handle   { return h.BindTranslate(x, Float{}) }
func (h Handle) BindTranslateY(y Float) Handle   { return h.BindTranslate(Float{}, y) }
func (h Handle) Scale(s float32) Handle          { return h.ScaleXY(s, s) }
func (h Handle) BindScale(s Float) Handle        { return h.BindScaleXY(s, s) }
func (h Handle) ScaleXY(sx, sy float32) Handle   { return h.setXF(func(t *transformNodeState) { t.sx, t.sy, t.hasScale = sx, sy, true }) }
func (h Handle) BindScaleXY(sx, sy Float) Handle { return h.setXF(func(t *transformNodeState) { t.sx, t.sy, t.hasScale, t.chSX, t.chSY = sx.val, sy.val, true, sx, sy }) }
func (h Handle) BindScaleX(sx Float) Handle      { return h.BindScaleXY(sx, ConstFloat(1)) }
func (h Handle) BindScaleY(sy Float) Handle      { return h.BindScaleXY(ConstFloat(1), sy) }
func (h Handle) Rotate(rad float32) Handle       { return h.setXF(func(t *transformNodeState) { t.rot, t.hasRot = rad, true }) }
func (h Handle) BindRotate(rad Float) Handle     { return h.setXF(func(t *transformNodeState) { t.rot, t.hasRot, t.chRot = rad.val, true, rad }) }
func (h Handle) BindSize(w, hF Float) Handle     { return h.setXF(func(t *transformNodeState) { t.chW, t.chH = w, hF }) }
func (h Handle) BindWidth(w Float) Handle        { return h.BindSize(w, Float{}) }
func (h Handle) BindHeight(hF Float) Handle      { return h.BindSize(Float{}, hF) }
func (h Handle) TransformOrigin(ox, oy float32) Handle {
	return h.setXF(func(t *transformNodeState) { t.ox, t.oy, t.hasOrigin = ox, oy, true })
}
func (h Handle) Transform3D(m [16]float32) Handle {
	return h.setXF(func(t *transformNodeState) { t.mat4, t.hasMat4 = m, true })
}

func (h Handle) ZOrder(z int32) Handle {
	if h.ok() {
		old := h.c.v.hdr(h.id).ZOrder
		h.c.v.hdr(h.id).ZOrder = z
		if (old < 0) != (z < 0) && h.c.v.hdr(h.id).Parent != 0 {
			h.c.v.adjustNegZParent(h.c.v.hdr(h.id).Parent, z < 0)
		}
		h.c.v.hitOrderDirty = true
		h.c.v.markVisualFacetDirty(h.id)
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
