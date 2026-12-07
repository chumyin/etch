package ui

import (
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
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
	h, _ := newHandleFlag(c, kind)
	return h
}

func newHandleFlag(c *Ctx, kind nodeKind) (Handle, bool) {
	if c == nil || c.v == nil || c.curParent == 0 {
		return Handle{}, false
	}
	nk := c.consumeNextKey()
	id, reused := c.v.reconcileChild(c.curParent, nk, kind)
	if reused {
		c.v.resetNodePaintOnReuse(id)
	}
	return Handle{c: c, id: id}, reused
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
func Text(c *Ctx, s string, style TextStyle) Handle {
	h, reused := newHandleFlag(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		style = mergeTextStyleOver(c.effectiveEnvTextStyle(true), style)
	}
	n := &v.nodes[h.id]
	ct := v.allocColdText(n)
	ct.node = h.id
	if !reused {
		ct.str = s
		v.setColdTextStyle(ct, style)
		ct.dirty = true
		if c != nil && (c.hasEnvFg || c.envFgState != nil) {
			if fg, ok := c.effectiveEnvFg(true); ok {
				h = h.Fg(fg)
			}
		}
		return h
	}
	if ex := v.coldTextExtraOf(ct); ex != nil {
		if ex.st != nil {
			ex.st.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
			ex.st = nil
			ct.invalidate()
		}
		if ex.src != nil {
			ex.src.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
			ex.src = nil
			ex.lastSrcVer = 0
			ct.invalidate()
		}
		if len(ex.spans) > 0 || len(ex.bgSpans) > 0 || len(ex.decs) > 0 || ex.encodedSpans != "" || len(ex.hitSpans) > 0 {
			layoutChanged := ex.encodedSpans != ""
			ex.spans = ex.spans[:0]
			ex.bgSpans = ex.bgSpans[:0]
			ex.decs = ex.decs[:0]
			ex.encodedSpans = ""
			ex.hitSpans = ex.hitSpans[:0]
			ct.invalidate()
			if layoutChanged {
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			} else {
				v.markNodeDirty(h.id, nodeDirtyCommit)
			}
		}
	}
	if ct.str != s {
		ct.str = s
		ct.invalidate()
		if ex := v.coldTextExtraOf(ct); ex != nil && ex.hasSel {
			ex.hasSel = false
			ex.selStart = 0
			ex.selEnd = 0
		}
	}
	if v.setColdTextStyle(ct, style) {
		ct.invalidate()
	}
	if ct.dirty {
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	if c != nil && (c.hasEnvFg || c.envFgState != nil) {
		if fg, ok := c.effectiveEnvFg(true); ok {
			h = h.Fg(fg)
		}
	}
	return h
}

// TextState creates a retained text leaf directly bound to st so string updates
// re-shape only this node's TextBlock without rebuilding parent scopes.
func TextState(c *Ctx, st *State[string], style TextStyle) Handle {
	h := newHandle(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		style = mergeTextStyleOver(c.effectiveEnvTextStyle(true), style)
	}
	n := &v.nodes[h.id]
	ct := v.allocColdText(n)
	ct.node = h.id
	txt := st.Peek()
	var ex *coldTextExtra
	if st != nil {
		ex = v.allocColdTextExtra(ct)
	} else {
		ex = v.coldTextExtraOf(ct)
	}
	var curSt *State[string]
	if ex != nil {
		curSt = ex.st
	}
	if curSt != st {
		if curSt != nil {
			curSt.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
		}
		if ex != nil {
			ex.st = st
		}
		if st != nil {
			st.attachLeaf(v, packSlotGen(n.coldText, ct.gen), notifyTextLeaf)
		}
		ct.str = txt
		ct.invalidate()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	} else if ct.str != txt {
		ct.str = txt
		ct.invalidate()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	if ex != nil && ex.src != nil {
		ex.src.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
		ex.src = nil
		ex.lastSrcVer = 0
		ct.invalidate()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	if ex != nil && (len(ex.spans) > 0 || len(ex.bgSpans) > 0 || len(ex.decs) > 0 || ex.encodedSpans != "" || len(ex.hitSpans) > 0) {
		layoutChanged := ex.encodedSpans != ""
		ex.spans = ex.spans[:0]
		ex.bgSpans = ex.bgSpans[:0]
		ex.decs = ex.decs[:0]
		ex.encodedSpans = ""
		ex.hitSpans = ex.hitSpans[:0]
		ct.invalidate()
		if layoutChanged {
			v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
		} else {
			v.markNodeDirty(h.id, nodeDirtyCommit)
		}
	}
	if v.setColdTextStyle(ct, style) {
		ct.invalidate()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	if c != nil && (c.hasEnvFg || c.envFgState != nil) {
		if fg, ok := c.effectiveEnvFg(true); ok {
			h = h.Fg(fg)
		}
	}
	return h
}

// TextDocument creates a retained text leaf bound directly to a piecewise TextSource
// so large-document in-place edits re-shape only modified paragraphs with zero
// string copies and zero parent scope rebuilds.
func TextDocument(c *Ctx, src *TextSource, style TextStyle) Handle {
	h := newHandle(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		style = mergeTextStyleOver(c.effectiveEnvTextStyle(true), style)
	}
	n := &v.nodes[h.id]
	ct := v.allocColdText(n)
	ct.node = h.id
	var ex *coldTextExtra
	if src != nil {
		ex = v.allocColdTextExtra(ct)
	} else {
		ex = v.coldTextExtraOf(ct)
	}
	if ex != nil && ex.st != nil {
		ex.st.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
		ex.st = nil
		ct.str = ""
		ct.invalidate()
	}
	if ex != nil && (len(ex.spans) > 0 || len(ex.bgSpans) > 0 || len(ex.decs) > 0 || ex.encodedSpans != "" || len(ex.hitSpans) > 0) {
		ex.spans = ex.spans[:0]
		ex.bgSpans = ex.bgSpans[:0]
		ex.decs = ex.decs[:0]
		ex.encodedSpans = ""
		ex.hitSpans = ex.hitSpans[:0]
		ct.invalidate()
	}
	var curSrc *TextSource
	if ex != nil {
		curSrc = ex.src
	}
	if curSrc != src {
		if curSrc != nil {
			curSrc.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
		}
		if ex != nil {
			ex.src = src
			ex.lastSrcVer = 0
		}
		if src != nil {
			src.attachLeaf(v, packSlotGen(n.coldText, ct.gen))
		}
		ct.str = ""
		ct.invalidate()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	} else if src != nil && src.Source != nil && ex != nil && ex.lastSrcVer != src.Version() {
		ct.invalidate()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	if v.setColdTextStyle(ct, style) {
		ct.invalidate()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	}
	if c != nil && (c.hasEnvFg || c.envFgState != nil) {
		if fg, ok := c.effectiveEnvFg(true); ok {
			h = h.Fg(fg)
		}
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
		cl := v.allocColdLayout(&v.nodes[h.id])
		cl.pad = edge
		if cl.extraIdx != 0 {
			v.coldLayoutExtras[cl.extraIdx].flags &^= extraFlagLogicalPad
		}
	}
	return h
}

// PadLogical sets direction-relative padding where edge.Left is start and
// edge.Right is end, automatically mirroring in RTL layout direction.
func (h Handle) PadLogical(edge Edge) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayout(&v.nodes[h.id])
		cl.pad = edge
		v.allocColdLayoutExtra(cl).flags |= extraFlagLogicalPad
	}
	return h
}

// PadStart sets logical start padding (left in LTR, right in RTL).
func (h Handle) PadStart(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayout(&v.nodes[h.id])
		cl.pad.Left = dp
		v.allocColdLayoutExtra(cl).flags |= extraFlagLogicalPad
	}
	return h
}

// PadEnd sets logical end padding (right in LTR, left in RTL).
func (h Handle) PadEnd(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayout(&v.nodes[h.id])
		cl.pad.Right = dp
		v.allocColdLayoutExtra(cl).flags |= extraFlagLogicalPad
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
			if v.setColdTextOpts(ct, o) {
				ct.invalidate()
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
			opts := v.textStyleEntry(ct).opts
			if opts.MaxLines != n {
				opts.MaxLines = n
				v.setColdTextOpts(ct, opts)
				ct.invalidate()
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
			opts := v.textStyleEntry(ct).opts
			if opts.Truncate != mode {
				opts.Truncate = mode
				v.setColdTextOpts(ct, opts)
				ct.invalidate()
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
			opts := v.textStyleEntry(ct).opts
			if opts.NoWrap != on {
				opts.NoWrap = on
				v.setColdTextOpts(ct, opts)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

func (h Handle) TextAlign(a TextAlign) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			opts := v.textStyleEntry(ct).opts
			if opts.Align != a {
				opts.Align = a
				v.setColdTextOpts(ct, opts)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyCommit)
			}
		}
	}
	return h
}

// FontFeatures sets OpenType features (comma-separated, e.g. "tnum") on a text node.
func (h Handle) FontFeatures(features string) Handle {
	if h.id != 0 {
		v := h.c.v
		nd := &v.nodes[h.id]
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			style := v.textStyleEntry(ct).style
			if style.Features != features {
				style.Features = features
				v.setColdTextStyle(ct, style)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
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

// AnchorTo floats this node and positions it relative to targetKey,
// flipping/clamping automatically within viewport bounds unless disabled in opts.
func (h Handle) AnchorTo(targetKey NodeKey, opts AnchorOpts) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		n.flags |= nodeFlagFloat
		cl := v.allocColdLayout(n)
		anc := v.allocColdAnchor(cl)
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
		v.setColdAnchorRef(cl.anchorIdx, nil)
	}
	return h
}

// AnchorToRef floats this node and positions it relative to the node bound to target,
// flipping/clamping automatically within viewport bounds unless disabled in opts.
func (h Handle) AnchorToRef(target *Ref, opts AnchorOpts) Handle {
	if h.id != 0 {
		v := h.c.v
		n := &v.nodes[h.id]
		n.flags |= nodeFlagFloat
		cl := v.allocColdLayout(n)
		anc := v.allocColdAnchor(cl)
		anc.node = h.id
		anc.targetKey = 0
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
		v.setColdAnchorRef(cl.anchorIdx, target)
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
