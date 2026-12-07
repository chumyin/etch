package ui

import (
	"github.com/ekesti/etch/sys/input"
)

// Apply applies all explicitly set properties in s onto the node.
func (h Handle) Apply(s Style) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	m := s.mask
	if m&styleW != 0 {
		h = h.W(s.w)
	}
	if m&styleH != 0 {
		h = h.H(s.h)
	}
	if m&stylePad != 0 {
		if m&stylePadLogical != 0 {
			h = h.PadLogical(s.pad)
		} else {
			h = h.Pad(s.pad)
		}
	}
	if m&stylePadStart != 0 {
		h = h.PadStart(s.pad.Left)
	}
	if m&stylePadEnd != 0 {
		h = h.PadEnd(s.pad.Right)
	}
	if m&styleGap != 0 {
		h = h.RowColGap(s.gapY, s.gapX)
	}
	if m&styleAlign != 0 {
		h = h.Align(s.mainAlign, s.crossAlign)
	}
	if m&styleMinW != 0 {
		h = h.MinW(s.minW)
	}
	if m&styleMinH != 0 {
		h = h.MinH(s.minH)
	}
	if m&styleMaxW != 0 {
		h = h.MaxW(s.maxW)
	}
	if m&styleMaxH != 0 {
		h = h.MaxH(s.maxH)
	}
	if m&styleAspect != 0 {
		h = h.Aspect(s.aspect)
	}
	if m&styleShrink != 0 {
		h = h.Shrink(s.shrink)
	}
	if m&styleJustify != 0 {
		h = h.Justify(s.justify)
	}
	if m&styleAlignSelf != 0 {
		h = h.AlignSelf(s.alignSelf)
	}
	if m&styleAlignContent != 0 {
		h = h.AlignContent(s.alignContent)
	}
	if m&styleVisibility != 0 {
		h = h.Visibility(s.vis)
	}
	if m&styleDir != 0 {
		h = h.Dir(s.dir)
	}
	if m&styleBg != 0 {
		h = h.Bg(s.bg)
	}
	if m&styleBgBrush != 0 {
		h = h.BgBrush(s.bgBrush)
	}
	if m&styleFg != 0 {
		h = h.Fg(s.fg)
	}
	if m&styleOpacity != 0 {
		h = h.Opacity(s.opacity)
	}
	if m&styleRadii != 0 {
		h = h.Corners(s.radii[0], s.radii[1], s.radii[2], s.radii[3])
	}
	if m&styleCornerStyle != 0 {
		h = h.CornerStyle(s.cornerStyle)
	}
	if m&styleBorder != 0 {
		h = h.Border(s.border)
	}
	if m&styleShadow != 0 {
		if len(s.extraShadows) > 0 {
			h.c.v.setNodeShadows(h.id, s.shadow, true, s.extraShadows)
		} else {
			h = h.Shadow(s.shadow)
		}
	}
	if m&styleBlur != 0 {
		h = h.Blur(s.blur)
	}
	if m&styleFilters != 0 {
		if len(s.extraFilters) > 0 {
			h.c.v.setNodeFilters(h.id, s.filter, true, s.extraFilters, false)
		} else {
			h.c.v.setNodeFilters(h.id, s.filter, s.filter.active(), nil, false)
		}
	}
	if m&styleBackdropFilters != 0 {
		if len(s.extraBackdropFilters) > 0 {
			h.c.v.setNodeFilters(h.id, s.backdropFilter, true, s.extraBackdropFilters, true)
		} else {
			h.c.v.setNodeFilters(h.id, s.backdropFilter, s.backdropFilter.active(), nil, true)
		}
	}
	if m&styleClip != 0 {
		h = h.Clip(s.clip)
	}
	if m&styleIsolate != 0 {
		h = h.Isolate(s.blend)
	}
	if m&styleOrigin != 0 {
		h = h.TransformOrigin(s.originX, s.originY)
	}
	if m&styleTranslateX != 0 && m&styleTranslateY != 0 {
		h = h.Translate(s.tx, s.ty)
	} else {
		if m&styleTranslateX != 0 {
			h = h.TranslateX(s.tx)
		}
		if m&styleTranslateY != 0 {
			h = h.TranslateY(s.ty)
		}
	}
	if m&styleScaleX != 0 && m&styleScaleY != 0 {
		h = h.ScaleXY(s.sx, s.sy)
	}
	if m&styleRotate != 0 {
		h = h.Rotate(s.rot)
	}
	if m&styleHitSlop != 0 {
		h = h.HitSlop(s.hitSlop)
	}
	if m&styleOpaque != 0 {
		h = h.Opaque()
	}
	if m&stylePassThrough != 0 {
		h = h.PassThrough()
	}
	if m&styleCursor != 0 {
		h = h.Cursor(s.cursor)
	}
	if m&styleZOrder != 0 {
		h = h.ZOrder(s.zOrder)
	}
	if m&styleGroup != 0 {
		h = h.Group()
	}
	if m&styleInteractive != 0 && s.inter != nil {
		if s.inter.hasHover {
			h = h.Hover(s.inter.hover)
		}
		if s.inter.hasPress {
			h = h.Press(s.inter.press)
		}
		if s.inter.hasFocus {
			h = h.Focus(s.inter.focus)
		}
		if s.inter.hasDisabled {
			h = h.DisabledStyle(s.inter.disabled)
		}
		if s.inter.hasTransition {
			h = h.LookTransition(s.inter.lookSpecs...)
		}
	}
	return h
}

// Input configures pointer, hover, wheel, keyboard, text, and hit-test handlers on the node.
func (h Handle) Input(inp Input) Handle {
	if h.id != 0 {
		h.c.v.setNodeInput(h.id, inp)
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			h.c.v.setNodeDisabled(h.id, true)
		}
	}
	return h
}

// Cursor sets the pointer cursor shape shown while hovering over this node.
func (h Handle) Cursor(cur input.Cursor) Handle {
	if h.id != 0 {
		h.c.v.setNodeCursor(h.id, cur)
	}
	return h
}

// OnClick registers a click handler (and marks the node opaque to pointer hits).
func (h Handle) OnClick(fn func(*InputEvent)) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnClick(h.id, fn)
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			h.c.v.setNodeDisabled(h.id, true)
		}
	}
	return h
}

// AddOnClick appends a click handler after any existing OnClick handler on this node
// without clobbering widget-level behavior.
func (h Handle) AddOnClick(fn func(*InputEvent)) Handle {
	if h.id != 0 && fn != nil {
		h.c.v.addNodeOnClick(h.id, fn)
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			h.c.v.setNodeDisabled(h.id, true)
		}
	}
	return h
}

// AddOnPointerDown appends a pointer-down handler after any existing Input.OnPointerDown
// or AddOnPointerDown handlers on this node without clobbering them.
func (h Handle) AddOnPointerDown(fn func(*InputEvent)) Handle {
	if h.id != 0 && fn != nil {
		h.c.v.addNodeOnPointerDown(h.id, fn)
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			h.c.v.setNodeDisabled(h.id, true)
		}
	}
	return h
}

// OnHover registers a pointer enter/leave callback (distinct from OnLayoutHover scroll shifts).
func (h Handle) OnHover(fn func(entered bool)) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnHover(h.id, fn)
	}
	return h
}

// AddOnHover appends a pointer enter/leave callback after any existing OnHover
// handler on this node without overwriting prior hover listeners.
func (h Handle) AddOnHover(fn func(entered bool)) Handle {
	if h.id != 0 && fn != nil {
		h.c.v.addNodeOnHover(h.id, fn)
	}
	return h
}

// OnKeyDown registers a key-press handler on this node (fires before TextInput when focused).
func (h Handle) OnKeyDown(fn func(*InputEvent)) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnKeyDown(h.id, fn)
	}
	return h
}

// AddOnKeyDown appends a key-press handler after any existing OnKeyDown handler on this node
// without clobbering widget-level keyboard navigation.
func (h Handle) AddOnKeyDown(fn func(*InputEvent)) Handle {
	if h.id != 0 && fn != nil {
		h.c.v.addNodeOnKeyDown(h.id, fn)
	}
	return h
}

// HitSlop expands the node's hit-testing rectangle outward by e in local DIPs.
func (h Handle) HitSlop(e Edge) Handle {
	if h.id != 0 {
		h.c.v.setNodeHitSlop(h.id, e)
	}
	return h
}

// Opaque stops pointer hit-testing from falling through this node to siblings underneath.
func (h Handle) Opaque() Handle {
	if h.id != 0 {
		h.c.v.setNodeOpaque(h.id, true)
	}
	return h
}

// PassThrough lets pointer hits pass through this node even if decorated.
func (h Handle) PassThrough() Handle {
	if h.id != 0 {
		h.c.v.setNodePassThrough(h.id, true)
	}
	return h
}

// PreserveFocus keeps the currently focused node intact when this node receives PointerDown.
func (h Handle) PreserveFocus() Handle {
	if h.id != 0 {
		h.c.v.setNodePreserveFocus(h.id, true)
	}
	return h
}

// FocusNode configures focusability, TabIndex ordering, FocusTrap, RestoreFocus,
// CaptureShortcuts, and focus/blur callbacks on this node.
func (h Handle) FocusNode(fn FocusNode) Handle {
	if h.id != 0 {
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			fn.Disabled = true
		}
		h.c.v.setNodeFocusNode(h.id, fn)
	}
	return h
}

// Focusable marks this node focusable with default TabIndex 0.
func (h Handle) Focusable() Handle {
	if h.id != 0 {
		h.c.v.setNodeFocusable(h.id)
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			h.c.v.setNodeDisabled(h.id, true)
		}
	}
	return h
}

// Key returns the deterministic NodeKey bound to this node (0 if invalid).
func (h Handle) Key() NodeKey {
	if h.id == 0 || h.c == nil || h.c.v == nil || int(h.id) >= len(h.c.v.nodes) || !h.c.v.nodes[h.id].isAlive() {
		return 0
	}
	h.c.v.ensureNodeKeyIndexed(h.id)
	return h.c.v.nodes[h.id].key
}

// DragWindow marks this node as a frameless window title-bar drag region.
// Unhandled primary pointer presses initiate Surface.StartDrag (or
// Surface.TitleBarDoubleClicked on double-click), while interactive child
// controls continue to handle clicks normally.
func (h Handle) DragWindow() Handle {
	if h.id != 0 {
		h.c.v.allocNodeInteract(h.id).dragWindow = true
	}
	return h
}

// TabIndex sets the Tab traversal priority of this focusable node (< 0 skips Tab).
func (h Handle) TabIndex(idx int) Handle {
	if h.id != 0 {
		h.c.v.setNodeTabIndex(idx, h.id)
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			h.c.v.setNodeDisabled(h.id, true)
		}
	}
	return h
}

// Disabled enables or disables focus/activation semantics on this node.
func (h Handle) Disabled(disabled bool) Handle {
	if h.id != 0 {
		if !disabled && h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			disabled = true
		}
		h.c.v.setNodeDisabled(h.id, disabled)
	}
	return h
}

// OnFocus registers a focus callback and marks the node focusable unless Disabled.
func (h Handle) OnFocus(fn func(visible bool)) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnFocus(h.id, fn)
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			h.c.v.setNodeDisabled(h.id, true)
		}
	}
	return h
}

// OnBlur registers a blur callback and marks the node focusable unless Disabled.
func (h Handle) OnBlur(fn func()) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnBlur(h.id, fn)
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			h.c.v.setNodeDisabled(h.id, true)
		}
	}
	return h
}

// FocusTrap constrains Tab/Shift-Tab traversal within this subtree and restores
// the prior focus when unmounted or hidden.
func (h Handle) FocusTrap() Handle {
	if h.id != 0 {
		h.c.v.setNodeFocusTrap(h.id)
	}
	return h
}

// CaptureShortcuts suspends conflicting OS menu bar accelerators cleanly while
// this node is active (when focused if focusable, or while visible otherwise).
func (h Handle) CaptureShortcuts(on bool) Handle {
	if h.id != 0 {
		h.c.v.setNodeCaptureShortcuts(h.id, on)
	}
	return h
}

// DragSource configures same-frame drag initiation and completion callbacks on this node.
func (h Handle) DragSource(ds DragSource) Handle {
	if h.id != 0 {
		h.c.v.setNodeDragSource(h.id, ds)
	}
	return h
}

// DropTarget accepts compatible in-app or OS drags with multi-type format negotiation.
func (h Handle) DropTarget(dt DropTarget) Handle {
	if h.id != 0 {
		h.c.v.setNodeDropTarget(h.id, dt)
	}
	return h
}

// Portal promotes this node onto an independent root-parented overlay layer
// escaping ancestor clip/scroll/opacity with optional Modal/FocusTrap/Anchor/Dismiss behavior.
func (h Handle) Portal(opts PortalOpts) Handle {
	if h.id != 0 {
		h.c.v.setNodePortal(h.id, opts)
	}
	return h
}

// BgBrush configures a gradient Brush background fill evaluated over the node's box.
func (h Handle) BgBrush(b Brush) Handle {
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	if !b.Active() {
		if n.coldPaint != 0 && v.coldPaints[n.coldPaint].brushIdx != 0 {
			v.brushSlots[v.coldPaints[n.coldPaint].brushIdx].active = false
		}
		return h
	}
	cp := v.allocColdPaint(n)
	bs := v.allocBrushSlot(&cp.brushIdx)
	if !bs.active || !brushEqual(bs.brush, b) {
		bs.brush = b.detached()
		bs.dirty = true
		bs.active = true
	}
	return h
}

// Bg sets a solid background Color on the node.
func (h Handle) Bg(col Color) Handle {
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	n.flags |= nodeFlagHasBg
	n.bgRGBA = col.PackRGBA8()
	if col.handle == 0 {
		if n.coldPaint != 0 {
			v.coldPaints[n.coldPaint].bgHandle = 0
		}
		return h
	}
	v.allocColdPaint(n).bgHandle = col.handle
	return h
}

// Fg sets foreground text color on a Text/TextState node.
func (h Handle) Fg(col Color) Handle {
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	if n.kind != nodeText {
		return h
	}
	ct := v.allocColdText(n)
	if ct.color != col {
		ct.color = col
		ct.dirty = true
		v.markNodeDirty(h.id, nodeDirtyCommit)
	}
	return h
}

// Opacity sets layer opacity from a constant or reactive Float (e.g. ui.F(0.5), Spring, StateFloat).
func (h Handle) Opacity(alpha Float) Handle {
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	a := clamp01(alpha.val)
	if alpha.handle == 0 && a >= 1 {
		if n.coldLayer != 0 {
			cl := &v.coldLayers[n.coldLayer]
			cl.opacity = 1
			cl.op = Const(1)
		}
		return h
	}
	cl := v.allocColdLayer(n)
	cl.opacity = a
	cl.op = alpha
	return h
}

func (h Handle) Radius(r float32) Handle {
	if h.id != 0 {
		n := &h.c.v.nodes[h.id]
		n.radius = r
		if n.coldPaint != 0 {
			h.c.v.coldPaints[n.coldPaint].flags &^= paintFlagCorners
		}
	}
	return h
}

func (h Handle) Corners(tl, tr, br, bl float32) Handle {
	if h.id != 0 {
		if tl == tr && tl == br && tl == bl {
			return h.Radius(tl)
		}
		v := h.c.v
		cp := v.allocColdPaint(&v.nodes[h.id])
		cp.radii = [4]float32{tl, tr, br, bl}
		cp.flags |= paintFlagCorners
	}
	return h
}

// CornerStyle selects how rounded corners are shaped (G1 circular, G2 continuous
// squircle, or G0 bevel) across fill, border, shadow, backdrop blur, and ClipRounded.
func (h Handle) CornerStyle(cs CornerStyle) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		if cs != CornerCircular {
			v.allocColdPaint(n).setCornerStyle(cs)
		} else if n.coldPaint != 0 {
			v.coldPaints[n.coldPaint].setCornerStyle(CornerCircular)
		}
	}
	return h
}

func (h Handle) Border(b Border) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		if b.active() {
			cp := v.allocColdPaint(n)
			cb := v.allocColdBorder(cp)
			cb.border = b.spec()
			if b.Brush.Active() {
				bs := v.allocBrushSlot(&cb.brushIdx)
				if !bs.active || !brushEqual(bs.brush, b.Brush) {
					bs.brush = b.Brush.detached()
					bs.dirty = true
					bs.active = true
				}
			} else if cb.brushIdx != 0 {
				v.brushSlots[cb.brushIdx].active = false
			}
		} else if n.coldPaint != 0 && v.coldPaints[n.coldPaint].borderIdx != 0 {
			cb := &v.coldBorders[v.coldPaints[n.coldPaint].borderIdx]
			cb.border = borderSpec{}
			if cb.brushIdx != 0 {
				v.brushSlots[cb.brushIdx].active = false
			}
		}
	}
	return h
}

// Shadow sets a single outer or inset box shadow on the node.
func (h Handle) Shadow(s Shadow) Handle {
	if h.id != 0 {
		h.c.v.setNodeShadows(h.id, s, true, nil)
	}
	return h
}

// Shadows sets one or more stacked outer and/or inset box shadows painted in order.
func (h Handle) Shadows(shadows ...Shadow) Handle {
	if h.id != 0 {
		h.c.v.setNodeShadows(h.id, Shadow{}, false, shadows)
	}
	return h
}

func (v *View) setNodeShadows(id NodeID, head Shadow, hasHead bool, tail []Shadow) {
	n := &v.nodes[id]
	var cp *coldPaint
	var curIdx, prevIdx uint32
	anyActive := false

	assign := func(sh Shadow) {
		if !sh.active() {
			return
		}
		if !anyActive {
			anyActive = true
			cp = v.allocColdPaint(n)
			if cp.shadowIdx == 0 {
				v.allocColdShadow(cp)
			}
			curIdx = cp.shadowIdx
		}
		if curIdx == 0 {
			curIdx = v.allocColdShadowSlot()
			v.coldShadows[prevIdx].next = curIdx
		}
		v.coldShadows[curIdx].shadow = sh
		prevIdx = curIdx
		curIdx = v.coldShadows[curIdx].next
	}

	if hasHead {
		assign(head)
	}
	for _, sh := range tail {
		assign(sh)
	}

	if !anyActive {
		if n.coldPaint != 0 && v.coldPaints[n.coldPaint].shadowIdx != 0 {
			hIdx := v.coldPaints[n.coldPaint].shadowIdx
			v.coldShadows[hIdx].shadow = Shadow{}
			v.freeColdShadowChain(v.coldShadows[hIdx].next)
			v.coldShadows[hIdx].next = 0
		}
		return
	}
	if curIdx != 0 {
		v.freeColdShadowChain(curIdx)
		v.coldShadows[prevIdx].next = 0
	}
}

func (h Handle) Blur(b Blur) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		if b.Radius > 0 {
			cp := v.allocColdPaint(n)
			v.allocColdBlur(cp).blur = b
		} else if n.coldPaint != 0 && v.coldPaints[n.coldPaint].blurIdx != 0 {
			v.freeColdBlur(&v.coldPaints[n.coldPaint])
		}
	}
	return h
}

// Filters configures stacked visual filters (e.g. FilterBlur, FilterSaturate) on the node.
func (h Handle) Filters(filters ...Filter) Handle {
	if h.id != 0 {
		h.c.v.setNodeFilters(h.id, Filter{}, false, filters, false)
	}
	return h
}

// BackdropFilters configures stacked backdrop filters behind the node (such as frosted glass blur + saturate).
func (h Handle) BackdropFilters(filters ...Filter) Handle {
	if h.id != 0 {
		h.c.v.setNodeFilters(h.id, Filter{}, false, filters, true)
	}
	return h
}

func (v *View) setNodeFilters(id NodeID, head Filter, hasHead bool, tail []Filter, backdrop bool) {
	n := &v.nodes[id]
	var cp *coldPaint
	var curIdx, prevIdx, tailIdx uint32
	if n.coldPaint != 0 {
		cp = &v.coldPaints[n.coldPaint]
		curIdx = cp.filterIdx
	}

	nextMatchingSlot := func() uint32 {
		for curIdx != 0 {
			cf := &v.coldFilters[curIdx]
			prevIdx = curIdx
			tailIdx = curIdx
			curIdx = cf.next
			if cf.backdrop == backdrop {
				return prevIdx
			}
		}
		return 0
	}

	anyActive := false
	assign := func(f Filter) {
		if !f.active() {
			return
		}
		anyActive = true
		if cp == nil {
			cp = v.allocColdPaint(n)
		}
		slot := nextMatchingSlot()
		if slot == 0 {
			slot = v.allocColdFilterSlot()
			if cp.filterIdx == 0 {
				cp.filterIdx = slot
			} else {
				v.coldFilters[tailIdx].next = slot
			}
			tailIdx = slot
			prevIdx = slot
			v.coldFilters[slot].backdrop = backdrop
		}
		v.coldFilters[slot].filter = f
	}

	if hasHead {
		assign(head)
	}
	for _, f := range tail {
		assign(f)
	}

	if cp == nil || cp.filterIdx == 0 {
		return
	}

	// Unlink and free any extra trailing slots matching backdrop.
	p := prevIdx
	c := curIdx
	if !anyActive {
		p = 0
		c = cp.filterIdx
	}
	for c != 0 {
		cf := &v.coldFilters[c]
		nxt := cf.next
		if cf.backdrop == backdrop {
			if p == 0 {
				cp.filterIdx = nxt
			} else {
				v.coldFilters[p].next = nxt
			}
			*cf = coldFilter{}
			v.freeFilters = append(v.freeFilters, c)
		} else {
			p = c
		}
		c = nxt
	}
}

func (h Handle) Clip(mode ClipMode) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayer(&v.nodes[h.id]).clip = mode
	}
	return h
}

func (h Handle) Isolate(blend BlendMode) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.isolate = true
		cl.blend = blend
	}
	return h
}

func (h Handle) Translate(x, y Float) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.tx, cl.ty = x, y
	}
	return h
}

func (h Handle) TranslateX(x Float) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayer(&v.nodes[h.id]).tx = x
	}
	return h
}

func (h Handle) TranslateY(y Float) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayer(&v.nodes[h.id]).ty = y
	}
	return h
}

func (h Handle) Scale(s Float) Handle {
	return h.ScaleXY(s, s)
}

func (h Handle) ScaleXY(sx, sy Float) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.sx, cl.sy = sx, sy
	}
	return h
}

func (h Handle) Rotate(rad Float) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayer(&v.nodes[h.id]).rot = rad
	}
	return h
}

// TransformOrigin sets the fractional pivot within the node's border box for
// Scale and Rotate transforms: (0, 0) is top-left, (0.5, 0.5) is center.
func (h Handle) TransformOrigin(ox, oy float32) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.originX, cl.originY = ox, oy
	}
	return h
}

func (h Handle) Transform3D(m [16]float32) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.has3D = true
		v.allocColdTransform3D(cl).m3d = m
	}
	return h
}

func (h Handle) ZOrder(z int32) Handle {
	if h.id != 0 {
		h.c.v.setNodeZOrder(h.id, z)
	}
	return h
}

// TextInput binds a native UTF-16 geom.TextInputClient (and optional purpose)
// to this node when focused.
func (h Handle) TextInput(client input.TextInputClient, purpose ...input.TextInputPurpose) Handle {
	if h.id != 0 {
		var p input.TextInputPurpose
		if len(purpose) > 0 {
			p = purpose[0]
		}
		h.c.v.setNodeTextInput(h.id, TextInputOpts{Client: client, Purpose: p})
	}
	return h
}

// TextInputOpts configures UTF-16 IME behavior (Purpose, NoInputMethod, CaretInWindow)
// for a focusable node.
func (h Handle) TextInputOpts(opts TextInputOpts) Handle {
	if h.id != 0 {
		h.c.v.setNodeTextInput(h.id, opts)
	}
	return h
}

// Access attaches accessibility metadata and action handlers to this node.
// Materialized lazily into rt/engine.AccessSync only when Surface.AccessibilityOn() is true.
func (h Handle) Access(a Access) Handle {
	if h.id != 0 {
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			a.States |= input.AccessDisabled
			h.c.v.setNodeDisabled(h.id, true)
		}
		h.c.v.setNodeAccess(h.id, a)
	}
	return h
}

// AccessVirtual attaches a lazy AccessProvider for virtualized containers
// (invoked only when assistive technology is active on the surface).
func (h Handle) AccessVirtual(p AccessProvider) Handle {
	if h.id != 0 {
		h.c.v.setNodeAccessProvider(h.id, p)
	}
	return h
}

// AccessLabel attaches an accessibility Role and Label without building an Access struct.
func (h Handle) AccessLabel(role input.AccessRole, label string) Handle {
	if h.id != 0 {
		a := Access{Role: role, Label: label}
		if h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
			a.States |= input.AccessDisabled
			h.c.v.setNodeDisabled(h.id, true)
		}
		h.c.v.setNodeAccess(h.id, a)
	}
	return h
}

// AddControls appends accessibility Controls targets onto this node without
// overwriting existing Access metadata or inferred widget roles.
func (h Handle) AddControls(keys ...NodeKey) Handle {
	if h.id != 0 && len(keys) > 0 {
		h.c.v.addNodeAccessControls(h.id, keys)
	}
	return h
}

// AddDescribedBy appends accessibility DescribedBy targets onto this node without
// overwriting existing Access metadata or inferred widget roles.
func (h Handle) AddDescribedBy(keys ...NodeKey) Handle {
	if h.id != 0 && len(keys) > 0 {
		h.c.v.addNodeAccessDescribedBy(h.id, keys)
	}
	return h
}

// AddErrorMessage appends accessibility ErrorMessage targets onto this node without
// overwriting existing Access metadata or inferred widget roles.
func (h Handle) AddErrorMessage(keys ...NodeKey) Handle {
	if h.id != 0 && len(keys) > 0 {
		h.c.v.addNodeAccessErrorMessage(h.id, keys)
	}
	return h
}

// SetInvalid toggles input.AccessInvalid on this node without overwriting existing
// Access role, label, or state flags.
func (h Handle) SetInvalid(invalid bool) Handle {
	if h.id != 0 {
		h.c.v.setNodeInvalid(h.id, invalid)
	}
	return h
}

// TestID sets the semantic TestID on this node without overwriting existing
// accessibility role, label, or action metadata.
func (h Handle) TestID(id string) Handle {
	if h.id != 0 {
		h.c.v.setNodeTestID(h.id, id)
	}
	return h
}
