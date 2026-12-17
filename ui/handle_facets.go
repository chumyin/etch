package ui

import (
	"github.com/ekesti/etch/internal/rt/hit"
)

func (h Handle) ok() bool {
	return h.id != 0 && h.c != nil && h.c.v != nil && h.c.v.nodeAlive(h.id) && h.c.v.hdr(h.id).Gen == h.gen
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

func (h Handle) Portal(opts PortalOpts) Handle {
	if h.ok() {
		v := h.c.v
		setNodeSparse(v, h.id, sparsePortal, &v.portals, opts)
		hdr := v.hdr(h.id)
		hdr.Flags |= nodeFlagPortal | nodeFlagFloat
		hdr.HitFlags |= uint16(hit.FlagOpaque)
		v.markLayoutFacetDirty(h.id)
		if opts.FocusTrap {
			h = h.FocusTrap()
		}
		if opts.AnchorRef != nil {
			h = h.AnchorTo(opts.AnchorRef, opts.Anchor)
		}
		v.upsertPortalStack(h.id, opts)
		v.syncPortalStack()
	}
	return h
}

func (h Handle) BgBrush(b Brush) Handle {
	if h.ok() {
		v := h.c.v
		setNodeSparse(v, h.id, sparseBrush, &v.brushes, b.detached())
		v.vis(h.id).HasBrush = b.Active()
		v.markVisualFacetDirty(h.id)
	}
	return h
}

func (v *View) markFacetDirty(id NodeID, bits uint8) {
	if !v.inScopeBuild || v.hdr(id).Flags&nodeFlagReusedBuild == 0 {
		v.markNodeDirty(id, bits)
	}
}

func (v *View) markVisualFacetDirty(id NodeID) {
	v.markFacetDirty(id, nodeDirtySubtreeEmit)
}

func (v *View) markLayoutFacetDirty(id NodeID) {
	v.markFacetDirty(id, nodeDirtyLayout)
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
	if col.exprHandle() != 0 {
		if expr, ok := h.c.colorExprAt(col.exprHandle()); ok && expr.kind == colorExprState && expr.baseState != nil {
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
	if h.ok() {
		h.c.v.vis(h.id).Opacity = clamp01(alpha)
		h.c.v.vis(h.id).HasOpacity = true
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) BindOpacity(alpha Float) Handle {
	h = h.Opacity(alpha.val)
	if h.ok() && alpha.handle != 0 {
		h.c.v.ensureTransform(h.id).chOpacity = alpha
	}
	return h
}

func (h Handle) Radius(r float32) Handle { return h.Corners(r, r, r, r) }

func (h Handle) BindRadius(r Float) Handle {
	h = h.Radius(r.val)
	if h.ok() && r.handle != 0 {
		h.c.v.ensureTransform(h.id).chRadius = r
	}
	return h
}

func (h Handle) Corners(tl, tr, br, bl float32) Handle {
	if h.ok() {
		h.c.v.vis(h.id).Radii = [4]float32{max(tl, 0), max(tr, 0), max(br, 0), max(bl, 0)}
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) CornerStyle(cs CornerStyle) Handle {
	if h.ok() {
		h.c.v.hdr(h.id).CornerStyle = cs
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}

func borderAffectsLayout(b Border) bool {
	return b.active() && borderInwardFactor(b.Position) > 0
}

func applyBoundBorderWidth(b *Border, tr *transformNodeState) {
	if tr != nil && tr.hasBorderW {
		bw := max(tr.chBorderW.val, 0)
		if tr.chBorderW.handle != 0 && bw <= 0 {
			bw = 1e-4
		}
		b.Width = bw
	}
}

func (h Handle) Border(b Border) Handle {
	if h.ok() {
		v := h.c.v
		prev := v.borders[h.id]
		if v.hdr(h.id).SparseMask&sparseTransform != 0 {
			applyBoundBorderWidth(&b, v.transforms[h.id])
		}
		setNodeSparse(v, h.id, sparseBorder, &v.borders, b)
		v.vis(h.id).HasBorder = b.active()
		dirty := nodeDirtySubtreeEmit
		if borderAffectsLayout(prev) || borderAffectsLayout(b) {
			dirty |= nodeDirtyLayout
		}
		v.markFacetDirty(h.id, dirty)
	}
	return h
}

func (h Handle) BindBorderWidth(w Float) Handle {
	if h.ok() {
		v := h.c.v
		tr := v.ensureTransform(h.id)
		tr.chBorderW, tr.hasBorderW = w, true
		dirty := nodeDirtySubtreeEmit
		if v.hdr(h.id).SparseMask&sparseBorder != 0 {
			b := v.borders[h.id]
			prevLayout := borderAffectsLayout(b)
			applyBoundBorderWidth(&b, tr)
			v.borders[h.id] = b
			v.vis(h.id).HasBorder = b.active()
			if prevLayout || borderAffectsLayout(b) {
				dirty |= nodeDirtyLayout
			}
		}
		v.markFacetDirty(h.id, dirty)
	}
	return h
}

func (h Handle) BindBorderOpacity(alpha Float) Handle {
	if h.ok() {
		v := h.c.v
		tr := v.ensureTransform(h.id)
		tr.chBorderOp, tr.hasBorderOp = alpha, true
		v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) Shadow(shadows ...Shadow) Handle {
	if h.ok() {
		v := h.c.v
		if len(shadows) == 0 {
			delSparse(v.shadows, h.id)
			v.hdr(h.id).SparseMask &^= sparseShadow
			v.vis(h.id).HasShadow = false
		} else {
			setNodeSparse(v, h.id, sparseShadow, &v.shadows, append(v.shadows[h.id][:0], shadows...))
			v.vis(h.id).HasShadow = true
		}
		v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) Filters(filters ...Filter) Handle {
	if h.ok() {
		f := h.c.v.filters[h.id]
		f.filters = append(f.filters[:0], filters...)
		setNodeSparse(h.c.v, h.id, sparseFilter, &h.c.v.filters, f)
		h.c.v.vis(h.id).Isolate = true
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}

func (h Handle) BackdropFilters(filters ...Filter) Handle {
	if h.ok() {
		f := h.c.v.filters[h.id]
		f.backdrop = append(f.backdrop[:0], filters...)
		setNodeSparse(h.c.v, h.id, sparseFilter, &h.c.v.filters, f)
		h.c.v.markVisualFacetDirty(h.id)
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
		h.c.v.markVisualFacetDirty(h.id)
	}
	return h
}
func (h Handle) Translate(x, y float32) Handle {
	return h.setXF(func(t *transformNodeState) { t.tx, t.ty = x, y })
}
func (h Handle) BindTranslate(x, y Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.tx, t.ty, t.chX, t.chY = x.val, y.val, x, y })
}
func (h Handle) TranslateX(x float32) Handle {
	return h.setXF(func(t *transformNodeState) { t.tx = x })
}
func (h Handle) TranslateY(y float32) Handle {
	return h.setXF(func(t *transformNodeState) { t.ty = y })
}
func (h Handle) BindTranslateX(x Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.tx, t.chX = x.val, x })
}
func (h Handle) BindTranslateY(y Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.ty, t.chY = y.val, y })
}
func (h Handle) Scale(s float32) Handle   { return h.ScaleXY(s, s) }
func (h Handle) BindScale(s Float) Handle { return h.BindScaleXY(s, s) }
func (h Handle) ScaleXY(sx, sy float32) Handle {
	return h.setXF(func(t *transformNodeState) { t.sx, t.sy, t.hasScale = sx, sy, true })
}
func (h Handle) BindScaleXY(sx, sy Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.sx, t.sy, t.hasScale, t.chSX, t.chSY = sx.val, sy.val, true, sx, sy })
}
func (h Handle) BindScaleX(sx Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.sx, t.hasScale, t.chSX = sx.val, true, sx })
}
func (h Handle) BindScaleY(sy Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.sy, t.hasScale, t.chSY = sy.val, true, sy })
}
func (h Handle) Rotate(rad float32) Handle {
	return h.setXF(func(t *transformNodeState) { t.rot, t.hasRot = rad, true })
}
func (h Handle) BindRotate(rad Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.rot, t.hasRot, t.chRot = rad.val, true, rad })
}
func (h Handle) BindSize(w, hF Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.chW, t.chH = w, hF })
}
func (h Handle) BindWidth(w Float) Handle { return h.setXF(func(t *transformNodeState) { t.chW = w }) }
func (h Handle) BindHeight(hF Float) Handle {
	return h.setXF(func(t *transformNodeState) { t.chH = hF })
}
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
