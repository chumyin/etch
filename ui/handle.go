package ui

import (
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
)

// Handle is a 16 B stack value identifying a reconciled node during synchronous
// main-thread build. Methods return Handle by value with zero heap allocations.
type Handle struct {
	c  *Ctx
	id NodeID
	_  uint32
}

var _ = [1]struct{}{}[unsafe.Sizeof(Handle{})-16]

func newHandle(c *Ctx, kind nodeKind) Handle {
	if c == nil || c.v == nil || c.curParent == 0 {
		return Handle{}
	}
	nk := c.consumeNextKey()
	id := c.v.reconcileChild(c.curParent, nk, kind)
	c.v.resetNodePaintOnReuse(id)
	return Handle{c: c, id: id}
}

// Box creates a generic container / rectangle node.
func Box(c *Ctx) Handle { return newHandle(c, nodeBox) }

// Row creates a horizontal linear layout container.
func Row(c *Ctx) Handle { return newHandle(c, nodeRow) }

// Col creates a vertical linear layout container.
func Col(c *Ctx) Handle { return newHandle(c, nodeCol) }

// Wrap creates a flow-wrapping layout container (full wrapping rules arrive in L2.2).
func Wrap(c *Ctx) Handle { return newHandle(c, nodeWrap) }

// Grid creates a grid layout container (full track sizing arrives in L2.2).
func Grid(c *Ctx) Handle { return newHandle(c, nodeGrid) }

// ZStack creates an overlapping stack container.
func ZStack(c *Ctx) Handle { return newHandle(c, nodeZStack) }

// AnchorBox creates an out-of-flow floating Box container for tooltips, popovers, and menus.
func AnchorBox(c *Ctx) Handle { return Box(c).Float() }

// Custom creates a container driven by a user-supplied CustomLayout.
func Custom(c *Ctx, l CustomLayout) Handle { return Box(c).CustomLayout(l) }

// Spacer creates an expanding flexible spacer inside Row/Col containers.
func Spacer(c *Ctx) Handle {
	h := newHandle(c, nodeSpacer)
	if h.id != 0 {
		n := &h.c.v.nodes[h.id]
		n.setSizeAt(0, Fill)
		n.setSizeAt(1, Fill)
	}
	return h
}

// Text creates a retained text leaf bound via engine.TextBlock.
func Text(c *Ctx, s string, style text.Style) Handle {
	h := newHandle(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	ct := v.allocColdText(n)
	ct.node = h.id
	if ct.st != nil {
		ct.st.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
		ct.st = nil
		ct.dirty = true
	}
	if ct.str != s || ct.style != style {
		ct.str = s
		ct.style = style
		ct.dirty = true
	}
	if ct.dirty {
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	return h
}

// TextState creates a retained text leaf directly bound to st so string updates
// re-shape only this node's TextBlock without rebuilding parent scopes.
func TextState(c *Ctx, st *State[string], style text.Style) Handle {
	h := newHandle(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	ct := v.allocColdText(n)
	ct.node = h.id
	txt := st.Peek()
	if ct.st != st {
		if ct.st != nil {
			ct.st.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
		}
		ct.st = st
		if st != nil {
			st.attachLeaf(v, packSlotGen(n.coldText, ct.gen), notifyTextLeaf)
		}
		ct.str = txt
		ct.dirty = true
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	} else if ct.str != txt {
		ct.str = txt
		ct.dirty = true
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	if ct.style != style {
		ct.style = style
		ct.dirty = true
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	return h
}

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
		h = h.Pad(s.pad)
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
	if m&styleFg != 0 {
		h = h.Fg(s.fg)
	}
	if m&styleOpacity != 0 {
		h = h.Opacity(s.opacity)
	}
	if m&styleRadii != 0 {
		h = h.Corners(s.radii[0], s.radii[1], s.radii[2], s.radii[3])
	}
	if m&styleSquircle != 0 {
		h = h.Squircle(s.squircle)
	}
	if m&styleBorder != 0 {
		h = h.Border(s.border)
	}
	if m&styleShadow != 0 {
		h = h.Shadow(s.shadow)
	}
	if m&styleBlur != 0 {
		h = h.Blur(s.blur)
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
	return h
}

func (h Handle) Size(w, hSize Size) Handle {
	if h.id != 0 {
		n := &h.c.v.nodes[h.id]
		n.setSizeAt(0, w)
		n.setSizeAt(1, hSize)
	}
	return h
}

// Fill expands both width and height to Fill.
func (h Handle) Fill() Handle {
	return h.Size(Fill, Fill)
}

func (h Handle) W(w Size) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].setSizeAt(0, w)
	}
	return h
}

func (h Handle) H(hSize Size) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].setSizeAt(1, hSize)
	}
	return h
}

func (h Handle) Pad(edge Edge) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayout(&v.nodes[h.id]).pad = edge
	}
	return h
}

func (h Handle) PadAll(dp float32) Handle { return h.Pad(PadAll(dp)) }

func (h Handle) PadXY(x, y float32) Handle { return h.Pad(PadXY(x, y)) }

func (h Handle) Gap(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayout(&v.nodes[h.id]).gap = [2]float32{dp, dp}
	}
	return h
}

func (h Handle) RowColGap(rowGap, colGap float32) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayout(&v.nodes[h.id]).gap = [2]float32{colGap, rowGap}
	}
	return h
}

func (h Handle) Align(main, cross Align) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		n.setAlign(main, cross)
		if n.kind == nodeGrid {
			g := v.allocColdGrid(v.allocColdLayout(n))
			g.flags |= gridFlagAlignMain | gridFlagAlignCross
		}
	}
	return h
}

func (h Handle) MinSize(w, hSize Size) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		ex.minW, ex.minH = w, hSize
	}
	return h
}

func (h Handle) MinW(w Size) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id])).minW = w
	}
	return h
}

func (h Handle) MinH(hSize Size) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id])).minH = hSize
	}
	return h
}

func (h Handle) MaxSize(w, hSize Size) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		ex.maxW, ex.maxH = w, hSize
	}
	return h
}

func (h Handle) MaxW(w Size) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id])).maxW = w
	}
	return h
}

func (h Handle) MaxH(hSize Size) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id])).maxH = hSize
	}
	return h
}

func (h Handle) Aspect(ratio float32) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id])).aspect = ratio
	}
	return h
}

func (h Handle) Shrink(weight float32) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		w := max(weight, 0)
		if w == 1 {
			n.sizeKinds = (n.sizeKinds | sizeFlagShrink1) &^ sizeFlagHasExtraShrink
			if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].extraIdx != 0 {
				ex := &v.coldLayoutExtras[v.coldLayouts[n.coldLayout].extraIdx]
				ex.flags &^= extraFlagShrink
				ex.shrink = 0
			}
			return h
		}
		if w == 0 {
			n.sizeKinds &^= sizeFlagShrink1 | sizeFlagHasExtraShrink
			if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].extraIdx != 0 {
				ex := &v.coldLayoutExtras[v.coldLayouts[n.coldLayout].extraIdx]
				ex.flags &^= extraFlagShrink
				ex.shrink = 0
			}
			return h
		}
		n.sizeKinds = (n.sizeKinds &^ sizeFlagShrink1) | sizeFlagHasExtraShrink
		ex := v.allocColdLayoutExtra(v.allocColdLayout(n))
		ex.shrink = w
		ex.flags |= extraFlagShrink
	}
	return h
}

func (h Handle) Justify(main Align) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		n.setAlign(main, n.crossAlign())
		if n.kind == nodeGrid {
			g := v.allocColdGrid(v.allocColdLayout(n))
			g.flags |= gridFlagAlignMain
		}
	}
	return h
}

func (h Handle) AlignSelf(a Align) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].setAlignSelf(a)
	}
	return h
}

func (h Handle) AlignContent(a Align) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id])).alignContent = a
	}
	return h
}

func (h Handle) GridCols(tracks ...Track) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		g := v.allocColdGrid(v.allocColdLayout(n))
		if v.setGridTracks(&g.colOff, &g.colLen, &g.colCap, tracks) {
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
	}
	return h
}

func (h Handle) GridRows(tracks ...Track) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		g := v.allocColdGrid(v.allocColdLayout(n))
		if v.setGridTracks(&g.rowOff, &g.rowLen, &g.rowCap, tracks) {
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
	}
	return h
}

func (h Handle) GridAutoRows(t Track) Handle {
	if h.id != 0 {
		v := h.c.v
		g := v.allocColdGrid(v.allocColdLayout(&v.nodes[h.id]))
		if g.autoRow != t {
			g.autoRow = t
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
	}
	return h
}

func (h Handle) GridAutoCols(t Track) Handle {
	if h.id != 0 {
		v := h.c.v
		g := v.allocColdGrid(v.allocColdLayout(&v.nodes[h.id]))
		if g.autoCol != t {
			g.autoCol = t
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
	}
	return h
}

func (h Handle) GridAutoFlow(f GridAutoFlow) Handle {
	if h.id != 0 {
		v := h.c.v
		g := v.allocColdGrid(v.allocColdLayout(&v.nodes[h.id]))
		if g.flow != f {
			g.flow = f
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
	}
	return h
}

// GridPlacement positions a Grid child using 1-based column/row indices (0 = auto)
// and cell spans (<= 0 defaults to 1).
func (h Handle) GridPlacement(colStart, rowStart, colSpan, rowSpan int) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		var cs, rs, cw, rh uint16
		if colStart > 0 {
			cs = uint16(min(colStart, math.MaxUint16))
		}
		if rowStart > 0 {
			rs = uint16(min(rowStart, math.MaxUint16))
		}
		cw = 1
		if colSpan > 0 {
			cw = uint16(min(colSpan, math.MaxUint16))
		}
		rh = 1
		if rowSpan > 0 {
			rh = uint16(min(rowSpan, math.MaxUint16))
		}
		if ex.gridColStart != cs || ex.gridRowStart != rs || ex.gridColSpan != cw || ex.gridRowSpan != rh {
			ex.gridColStart, ex.gridRowStart = cs, rs
			ex.gridColSpan, ex.gridRowSpan = cw, rh
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
	}
	return h
}

// Span sets the Grid child column and row spans while preserving explicit start indices.
func (h Handle) Span(cols, rows int) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		cw := uint16(1)
		if cols > 0 {
			cw = uint16(min(cols, math.MaxUint16))
		}
		rh := uint16(1)
		if rows > 0 {
			rh = uint16(min(rows, math.MaxUint16))
		}
		if ex.gridColSpan != cw || ex.gridRowSpan != rh {
			ex.gridColSpan, ex.gridRowSpan = cw, rh
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
	}
	return h
}

func (h Handle) Visibility(vis Visibility) Handle {
	if h.id != 0 {
		n := &h.c.v.nodes[h.id]
		n.flags &^= nodeFlagHidden | nodeFlagCollapsed
		switch vis {
		case VisibilityHidden:
			n.flags |= nodeFlagHidden
		case VisibilityCollapsed:
			n.flags |= nodeFlagCollapsed
		}
	}
	return h
}

func (h Handle) Hidden() Handle    { return h.Visibility(VisibilityHidden) }
func (h Handle) Collapsed() Handle { return h.Visibility(VisibilityCollapsed) }

func (h Handle) Dir(d Dir) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].setDir(d)
	}
	return h
}

func (h Handle) RelayoutBoundary() Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].flags |= nodeFlagRelayoutBound
	}
	return h
}

func (h Handle) TextOpts(o TextOpts) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		if n.kind == nodeText {
			ct := v.allocColdText(n)
			if ct.opts != o {
				ct.opts = o
				ct.dirty = true
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

func (h Handle) MaxLines(n int) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			if ct.opts.MaxLines != n {
				ct.opts.MaxLines = n
				ct.dirty = true
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

func (h Handle) Truncate(mode TruncateMode) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			if ct.opts.Truncate != mode {
				ct.opts.Truncate = mode
				ct.dirty = true
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

func (h Handle) NoWrap(on bool) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			if ct.opts.NoWrap != on {
				ct.opts.NoWrap = on
				ct.dirty = true
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

func (h Handle) TextAlign(a text.Align) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			if ct.opts.Align != a {
				ct.opts.Align = a
				ct.dirty = true
				v.markNodeDirty(h.id, nodeDirtyCommit)
			}
		}
	}
	return h
}

func (h Handle) Pos(x, y float32) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		n.flags |= nodeFlagExplicitPos
		cl := v.allocColdLayout(n)
		cl.posX, cl.posY = x, y
	}
	return h
}

// Float removes the node from its parent's normal flow and gap calculation.
func (h Handle) Float() Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].flags |= nodeFlagFloat
	}
	return h
}

// Inset pins all 4 edges relative to the parent box (combining opposite edges stretches that axis).
func (h Handle) Inset(e Edge) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		ex.inset = e
		ex.flags |= extraFlagInsetTop | extraFlagInsetRight | extraFlagInsetBottom | extraFlagInsetLeft
	}
	return h
}

func (h Handle) InsetAll(dp float32) Handle { return h.Inset(PadAll(dp)) }

func (h Handle) InsetXY(x, y float32) Handle { return h.Inset(PadXY(x, y)) }

func (h Handle) InsetTop(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		ex.inset.Top = dp
		ex.flags |= extraFlagInsetTop
	}
	return h
}

func (h Handle) InsetRight(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		ex.inset.Right = dp
		ex.flags |= extraFlagInsetRight
	}
	return h
}

func (h Handle) InsetBottom(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		ex.inset.Bottom = dp
		ex.flags |= extraFlagInsetBottom
	}
	return h
}

func (h Handle) InsetLeft(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(&v.nodes[h.id]))
		ex.inset.Left = dp
		ex.flags |= extraFlagInsetLeft
	}
	return h
}

// AnchorTo floats this node and positions it relative to the node with targetKey,
// flipping/clamping automatically within viewport bounds unless disabled in opts.
func (h Handle) AnchorTo(targetKey NodeKey, opts AnchorOpts) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		n.flags |= nodeFlagFloat
		anc := v.allocColdAnchor(v.allocColdLayout(n))
		anc.node = h.id
		anc.targetKey = targetKey
		anc.side = opts.Side
		anc.align = opts.Align
		anc.offset = opts.Offset
		anc.crossOffset = opts.CrossOffset
		anc.margin = opts.Margin
		anc.flags = 0
		if opts.NoFlip {
			anc.flags |= anchorFlagNoFlip
		}
		if opts.NoClamp {
			anc.flags |= anchorFlagNoClamp
		}
	}
	return h
}

// CustomLayout attaches a custom Measure/Arrange layout policy to this container.
func (h Handle) CustomLayout(l CustomLayout) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		if l == nil {
			n.layoutFlags &^= layoutFlagCustom
			if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].hookIdx != 0 {
				v.nodeHooks[v.coldLayouts[n.coldLayout].hookIdx].custom = nil
			}
			return h
		}
		hk := v.allocNodeHook(h.id, v.allocColdLayout(n))
		if hk.custom != l {
			hk.custom = l
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		}
		n.layoutFlags |= layoutFlagCustom
	}
	return h
}

// OnLayout registers a post-layout hook invoked with the node's world bounds and clipped
// local visible rectangle whenever either changes. If fn updates State during layout, View
// performs at most one follow-up rebuild+layout pass within the same frame (e.g. Fold).
func (h Handle) OnLayout(fn func(bounds, visible geom.RectF)) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		if fn == nil {
			n.layoutFlags &^= layoutFlagOnLayout
			if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].hookIdx != 0 {
				hk := &v.nodeHooks[v.coldLayouts[n.coldLayout].hookIdx]
				if hk.onLayout != nil {
					removeNodeIDFromSlice(&v.onLayoutNodes, h.id)
				}
				hk.onLayout = nil
			}
			return h
		}
		hk := v.allocNodeHook(h.id, v.allocColdLayout(n))
		if hk.onLayout == nil {
			v.onLayoutNodes = append(v.onLayoutNodes, h.id)
		}
		hk.onLayout = fn
		n.layoutFlags |= layoutFlagOnLayout
	}
	return h
}

// Scroll enables hardware-bound GPU scrolling along the requested axes (defaulting
// Zero Axes to ScrollVertical) backed by rt/motion tracks and rt/binding.
func (h Handle) Scroll(opts ScrollOpts) Handle {
	return h.ScrollState(nil, opts)
}

// ScrollState enables scrolling with an external *ScrollState controller for imperative
// ScrollTo/ScrollBy/ApplyScroll and live offset observation.
func (h Handle) ScrollState(st *ScrollState, opts ScrollOpts) Handle {
	if h.id != 0 {
		h.c.v.attachScrollFacet(h.id, st, opts)
	}
	return h
}

// Sticky pins this node cleanly within its enclosing Scroll container on the GPU
// via clamped LayerBinding links (zero Go rebuilds or relayouts while scrolling).
func (h Handle) Sticky(opts StickyOpts) Handle {
	if h.id != 0 {
		h.c.v.attachStickyFacet(h.id, opts)
	}
	return h
}

// Input configures pointer, wheel, hover, key, and hit-test handlers on the node.
func (h Handle) Input(inp Input) Handle {
	if h.id != 0 {
		h.c.v.setNodeInput(h.id, inp)
	}
	return h
}

// Cursor sets the pointer cursor shape shown while hovering over this node.
func (h Handle) Cursor(cur geom.Cursor) Handle {
	if h.id != 0 {
		h.c.v.setNodeCursor(h.id, cur)
	}
	return h
}

// OnClick registers a click handler (and marks the node opaque to pointer hits).
func (h Handle) OnClick(fn func(*InputEvent)) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnClick(h.id, fn)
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

// OnKeyDown registers a key-press handler on this node (fires before TextInput when focused).
func (h Handle) OnKeyDown(fn func(*InputEvent)) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnKeyDown(h.id, fn)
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
		h.c.v.setNodeFocusNode(h.id, fn)
	}
	return h
}

// Focusable marks this node focusable with default TabIndex 0.
func (h Handle) Focusable() Handle {
	if h.id != 0 {
		h.c.v.setNodeFocusable(h.id)
	}
	return h
}

// Key returns the deterministic NodeKey bound to this node (0 if invalid).
func (h Handle) Key() NodeKey {
	if h.id == 0 || h.c == nil || h.c.v == nil || int(h.id) >= len(h.c.v.nodes) {
		return 0
	}
	return h.c.v.nodes[h.id].key
}

// TabIndex sets the Tab traversal priority of this focusable node (< 0 skips Tab).
func (h Handle) TabIndex(idx int) Handle {
	if h.id != 0 {
		h.c.v.setNodeTabIndex(idx, h.id)
	}
	return h
}

// Disabled enables or disables focus/activation semantics on this node.
func (h Handle) Disabled(disabled bool) Handle {
	if h.id != 0 {
		h.c.v.setNodeDisabled(h.id, disabled)
	}
	return h
}

// OnFocus registers a focus callback and marks the node focusable unless Disabled.
func (h Handle) OnFocus(fn func(visible bool)) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnFocus(h.id, fn)
	}
	return h
}

// OnBlur registers a blur callback and marks the node focusable unless Disabled.
func (h Handle) OnBlur(fn func()) Handle {
	if h.id != 0 {
		h.c.v.setNodeOnBlur(h.id, fn)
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

func (h Handle) Squircle(on bool) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		if on {
			v.allocColdPaint(n).flags |= paintFlagSquircle
		} else if n.coldPaint != 0 {
			v.coldPaints[n.coldPaint].flags &^= paintFlagSquircle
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
			v.allocColdBorder(cp).border = b
		} else if n.coldPaint != 0 && v.coldPaints[n.coldPaint].borderIdx != 0 {
			v.coldBorders[v.coldPaints[n.coldPaint].borderIdx].border = Border{}
		}
	}
	return h
}

func (h Handle) Shadow(s Shadow) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		if s.Blur > 0 {
			cp := v.allocColdPaint(n)
			v.allocColdShadow(cp).shadow = s
		} else if n.coldPaint != 0 && v.coldPaints[n.coldPaint].shadowIdx != 0 {
			v.coldShadows[v.coldPaints[n.coldPaint].shadowIdx].shadow = Shadow{}
		}
	}
	return h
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

func (h Handle) Clip(mode ClipMode) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayer(&v.nodes[h.id]).clip = mode
	}
	return h
}

func (h Handle) Isolate(blend scene.BlendMode) Handle {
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
		h.c.v.nodes[h.id].zOrder = z
	}
	return h
}

// TextInput binds a native UTF-16 geom.TextInputClient (and optional purpose)
// to this node when focused.
func (h Handle) TextInput(client geom.TextInputClient, purpose ...geom.TextInputPurpose) Handle {
	if h.id != 0 {
		var p geom.TextInputPurpose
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
func (h Handle) AccessLabel(role geom.AccessRole, label string) Handle {
	if h.id != 0 {
		h.c.v.setNodeAccess(h.id, Access{Role: role, Label: label})
	}
	return h
}

// Body executes fn synchronously with this node as parent (zero heap AST),
// reconciling any removed trailing children when fn returns.
func (h Handle) Body(fn func()) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || fn == nil {
		return h
	}
	v := h.c.v
	v.pushParent(h.c, h.id)
	fn()
	v.popParent(h.c)
	return h
}
