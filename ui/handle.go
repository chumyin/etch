package ui

import (
	"fmt"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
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

// Valid reports whether h refers to a mounted node handle without allocating
// or touching the View's lazy NodeKey index.
func (h Handle) Valid() bool { return h.id != 0 }

func newHandle(c *Ctx, kind nodeKind) Handle {
	h, _ := newHandleFlag(c, kind)
	return h
}

func newHandleFlag(c *Ctx, kind nodeKind) (Handle, bool) {
	if c == nil || c.v == nil || c.curParent == 0 {
		return Handle{}, false
	}
	id, reused := c.v.reconcileChild(c.curParent, 0, kind)
	if c.v.dev != nil && c.v.dev.bodyCalled != nil {
		delete(c.v.dev.bodyCalled, id)
	}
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

// Wrap creates a flow-wrapping layout container.
func Wrap(c *Ctx) Handle { return newHandle(c, nodeWrap) }

// Grid creates a 2D track-sizing grid layout container.
func Grid(c *Ctx) Handle { return newHandle(c, nodeGrid) }

// ZStack creates an overlapping stack container.
func ZStack(c *Ctx) Handle { return newHandle(c, nodeZStack) }

// Custom creates a container driven by a user-supplied CustomLayout.
func Custom(c *Ctx, l CustomLayout) Handle { return Box(c).customLayout(l) }

// Spacer creates an expanding flexible spacer inside Row/Col containers.
func Spacer(c *Ctx) Handle {
	h := newHandle(c, nodeSpacer)
	if h.id != 0 {
		n := h.c.v.nodes.at(int(h.id))
		n.setSizeAt(0, Fill)
		n.setSizeAt(1, Fill)
	}
	return h
}

// Text creates a retained text leaf bound via engine.TextBlock.
// When styles are omitted, Text inherits all fields from cascading EnvTextStyle and EnvFg.
// When multiple styles are passed, non-zero fields merge left-to-right.
func Text(c *Ctx, s string, styles ...TextStyle) Handle {
	var style TextStyle
	for _, st := range styles {
		style = mergeTextStyleOver(style, st)
	}
	h, reused := newHandleFlag(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		style = mergeTextStyleOver(c.effectiveEnvTextStyle(true), style)
	}
	n := v.nodes.at(int(h.id))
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
			ex.src = nil
			ex.srcVer = 0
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
// When styles are omitted, TextState inherits all fields from cascading EnvTextStyle and EnvFg.
// When multiple styles are passed, non-zero fields merge left-to-right.
func TextState(c *Ctx, st *State[string], styles ...TextStyle) Handle {
	var style TextStyle
	for _, ts := range styles {
		style = mergeTextStyleOver(style, ts)
	}
	h := newHandle(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		style = mergeTextStyleOver(c.effectiveEnvTextStyle(true), style)
	}
	n := v.nodes.at(int(h.id))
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
		ex.src = nil
		ex.srcVer = 0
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

// TextSource creates a retained text leaf directly backed by a mutable *text.Source
// without copying or allocating full document strings on edits.
// When styles are omitted, TextSource inherits all fields from cascading EnvTextStyle and EnvFg.
func TextSource(c *Ctx, src *text.Source, styles ...TextStyle) Handle {
	var style TextStyle
	for _, ts := range styles {
		style = mergeTextStyleOver(style, ts)
	}
	h := newHandle(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		style = mergeTextStyleOver(c.effectiveEnvTextStyle(true), style)
	}
	n := v.nodes.at(int(h.id))
	ct := v.allocColdText(n)
	ct.node = h.id
	var ver uint64
	if src != nil {
		ver = src.Version()
	}
	var ex *coldTextExtra
	if src != nil {
		ex = v.allocColdTextExtra(ct)
	} else {
		ex = v.coldTextExtraOf(ct)
	}
	var curSrc *text.Source
	var curVer uint64
	if ex != nil {
		curSrc = ex.src
		curVer = ex.srcVer
		if ex.st != nil {
			ex.st.detachLeaf(v, packSlotGen(n.coldText, ct.gen))
			ex.st = nil
		}
	}
	if curSrc != src {
		if ex != nil {
			ex.src = src
			ex.srcVer = ver
			if ex.hasSel {
				ex.hasSel = false
				ex.selStart = 0
				ex.selEnd = 0
			}
		}
		ct.str = ""
		ct.invalidate()
		v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
	} else if curVer != ver {
		if ex != nil {
			ex.srcVer = ver
		}
		ct.str = ""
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

func (h Handle) Size(w, hSize Size) Handle {
	if h.id != 0 {
		n := h.c.v.nodes.at(int(h.id))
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
		h.c.v.nodes.at(int(h.id)).setSizeAt(0, w)
	}
	return h
}

func (h Handle) H(hSize Size) Handle {
	if h.id != 0 {
		h.c.v.nodes.at(int(h.id)).setSizeAt(1, hSize)
	}
	return h
}

func (h Handle) Pad(edge Edge) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if edge == (Edge{}) && n.coldLayout == 0 {
			return h
		}
		cl := v.allocColdLayout(n)
		cl.pad = edge
		if cl.extraIdx != 0 {
			v.coldLayoutExtras.at(int(cl.extraIdx)).flags &^= extraFlagLogicalPad
		}
	}
	return h
}

// PadLogical sets direction-relative padding where edge.Left is start and
// edge.Right is end, automatically mirroring in RTL layout direction.
func (h Handle) PadLogical(edge Edge) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayout(v.nodes.at(int(h.id)))
		cl.pad = edge
		v.allocColdLayoutExtra(cl).flags |= extraFlagLogicalPad
	}
	return h
}

// PadStart sets logical start padding (left in LTR, right in RTL).
func (h Handle) PadStart(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayout(v.nodes.at(int(h.id)))
		cl.pad.Left = dp
		v.allocColdLayoutExtra(cl).flags |= extraFlagLogicalPad
	}
	return h
}

// PadEnd sets logical end padding (right in LTR, left in RTL).
func (h Handle) PadEnd(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayout(v.nodes.at(int(h.id)))
		cl.pad.Right = dp
		v.allocColdLayoutExtra(cl).flags |= extraFlagLogicalPad
	}
	return h
}

func (h Handle) PadAll(dp float32) Handle { return h.Pad(PadAll(dp)) }

func (h Handle) PadXY(x, y float32) Handle { return h.Pad(PadXY(x, y)) }

func (h Handle) PadTRBL(t, r, b, l float32) Handle { return h.Pad(PadTRBL(t, r, b, l)) }

func (h Handle) Gap(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if dp == 0 && n.coldLayout == 0 {
			return h
		}
		v.allocColdLayout(n).gap = [2]float32{dp, dp}
	}
	return h
}

func (h Handle) RowColGap(rowGap, colGap float32) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if rowGap == 0 && colGap == 0 && n.coldLayout == 0 {
			return h
		}
		v.allocColdLayout(n).gap = [2]float32{colGap, rowGap}
	}
	return h
}

func (h Handle) Align(main, cross Align) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		n.setAlign(main, cross)
		if n.kind == nodeGrid {
			g := v.allocColdGrid(v.allocColdLayout(n))
			g.flags |= gridFlagAlignMain | gridFlagAlignCross
		}
	}
	return h
}

// Center aligns children to the center along both main and cross axes.
func (h Handle) Center() Handle {
	return h.Align(AlignCenter, AlignCenter)
}

// Cross sets cross-axis alignment while preserving the node's main-axis alignment.
func (h Handle) Cross(cross Align) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		n.setAlign(n.mainAlign(), cross)
		if n.kind == nodeGrid {
			g := v.allocColdGrid(v.allocColdLayout(n))
			g.flags |= gridFlagAlignCross
		}
	}
	return h
}

func isZeroMinSize(s Size) bool {
	return s.Kind == SizeAuto || (s.Kind == SizeFixed && s.Val <= 0)
}

func (h Handle) MinSize(w, hSize Size) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if isZeroMinSize(w) && isZeroMinSize(hSize) && (n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).extraIdx == 0) {
			return h
		}
		ex := v.allocColdLayoutExtra(v.allocColdLayout(n))
		ex.minW, ex.minH = w, hSize
	}
	return h
}

func (h Handle) MinW(w Size) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if isZeroMinSize(w) && (n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).extraIdx == 0) {
			return h
		}
		v.allocColdLayoutExtra(v.allocColdLayout(n)).minW = w
	}
	return h
}

func (h Handle) MinH(hSize Size) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if isZeroMinSize(hSize) && (n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).extraIdx == 0) {
			return h
		}
		v.allocColdLayoutExtra(v.allocColdLayout(n)).minH = hSize
	}
	return h
}

func (h Handle) MaxSize(w, hSize Size) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if w.Kind == SizeAuto && hSize.Kind == SizeAuto && (n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).extraIdx == 0) {
			return h
		}
		ex := v.allocColdLayoutExtra(v.allocColdLayout(n))
		ex.maxW, ex.maxH = w, hSize
	}
	return h
}

func (h Handle) MaxW(w Size) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if w.Kind == SizeAuto && (n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).extraIdx == 0) {
			return h
		}
		v.allocColdLayoutExtra(v.allocColdLayout(n)).maxW = w
	}
	return h
}

func (h Handle) MaxH(hSize Size) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if hSize.Kind == SizeAuto && (n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).extraIdx == 0) {
			return h
		}
		v.allocColdLayoutExtra(v.allocColdLayout(n)).maxH = hSize
	}
	return h
}

func (h Handle) Aspect(ratio float32) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id)))).aspect = ratio
	}
	return h
}

func (h Handle) Shrink(weight float32) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		w := max(weight, 0)
		if w == 1 {
			n.sizeKinds = (n.sizeKinds | sizeFlagShrink1) &^ sizeFlagHasExtraShrink
			if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).extraIdx != 0 {
				ex := v.coldLayoutExtras.at(int(v.coldLayouts.at(int(n.coldLayout)).extraIdx))
				ex.flags &^= extraFlagShrink
				ex.shrink = 0
			}
			return h
		}
		if w == 0 {
			n.sizeKinds |= sizeFlagShrinkExplicit0
			if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).extraIdx != 0 {
				ex := v.coldLayoutExtras.at(int(v.coldLayouts.at(int(n.coldLayout)).extraIdx))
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
		n := v.nodes.at(int(h.id))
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
		h.c.v.nodes.at(int(h.id)).setAlignSelf(a)
	}
	return h
}

func (h Handle) AlignContent(a Align) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id)))).alignContent = a
	}
	return h
}

func (h Handle) GridCols(tracks ...Track) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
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
		n := v.nodes.at(int(h.id))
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
		g := v.allocColdGrid(v.allocColdLayout(v.nodes.at(int(h.id))))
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
		g := v.allocColdGrid(v.allocColdLayout(v.nodes.at(int(h.id))))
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
		g := v.allocColdGrid(v.allocColdLayout(v.nodes.at(int(h.id))))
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
		ex := v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id))))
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
		ex := v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id))))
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

func (h Handle) hidden() Handle {
	if h.id != 0 {
		h.c.v.nodes.at(int(h.id)).flags |= nodeFlagHidden
	}
	return h
}

// Collapsed collapses this node so it occupies no layout space and does not paint.
func (h Handle) Collapsed() Handle {
	if h.id != 0 {
		h.c.v.nodes.at(int(h.id)).flags |= nodeFlagCollapsed
	}
	return h
}

func (h Handle) Dir(d Dir) Handle {
	if h.id != 0 {
		h.c.v.nodes.at(int(h.id)).setDir(d)
	}
	return h
}

func (h Handle) RelayoutBoundary() Handle {
	if h.id != 0 {
		h.c.v.nodes.at(int(h.id)).flags |= nodeFlagRelayoutBound
	}
	return h
}

func (h Handle) TextOpts(o TextOpts) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if n.kind == nodeText {
			ct := v.allocColdText(n)
			if v.setColdTextOpts(n, ct, o) {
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
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			opts := v.textStyleEntry(ct).opts
			if opts.MaxLines != n {
				opts.MaxLines = n
				v.setColdTextOpts(nd, ct, opts)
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
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			opts := v.textStyleEntry(ct).opts
			if opts.Truncate != mode {
				opts.Truncate = mode
				v.setColdTextOpts(nd, ct, opts)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

// NoWrap disables line wrapping on a text node.
func (h Handle) NoWrap() Handle {
	if h.id != 0 {
		v := h.c.v
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			opts := v.textStyleEntry(ct).opts
			if !opts.NoWrap {
				opts.NoWrap = true
				v.setColdTextOpts(nd, ct, opts)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
	return h
}

// Ellipsis constrains a text node to a single non-wrapping line truncated with an end ellipsis.
// In horizontal Row layouts, truncating text automatically defaults to shrink weight 1 unless
// overridden by an explicit Shrink(...) call.
func (h Handle) Ellipsis() Handle {
	if h.id != 0 {
		v := h.c.v
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			opts := v.textStyleEntry(ct).opts
			if !opts.NoWrap || opts.Truncate != TruncateEnd || opts.MaxLines != 1 {
				opts.NoWrap = true
				opts.Truncate = TruncateEnd
				opts.MaxLines = 1
				v.setColdTextOpts(nd, ct, opts)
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
		nd := v.nodes.at(int(h.id))
		if nd.kind == nodeText {
			ct := v.allocColdText(nd)
			opts := v.textStyleEntry(ct).opts
			if opts.Align != a {
				opts.Align = a
				v.setColdTextOpts(nd, ct, opts)
				ct.invalidate()
				v.markNodeDirty(h.id, nodeDirtyCommit)
			}
		}
	}
	return h
}

func (h Handle) Pos(x, y float32) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		n.flags |= nodeFlagExplicitPos
		cl := v.allocColdLayout(n)
		cl.posX, cl.posY = x, y
	}
	return h
}

// Float removes the node from its parent's normal flow and gap calculation.
func (h Handle) Float() Handle {
	if h.id != 0 {
		h.c.v.nodes.at(int(h.id)).flags |= nodeFlagFloat
	}
	return h
}

// Inset pins all 4 edges relative to the parent box (combining opposite edges stretches that axis).
func (h Handle) Inset(e Edge) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id))))
		ex.inset = e
		ex.flags |= extraFlagInsetTop | extraFlagInsetRight | extraFlagInsetBottom | extraFlagInsetLeft
	}
	return h
}

func (h Handle) InsetTop(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id))))
		ex.inset.Top = dp
		ex.flags |= extraFlagInsetTop
	}
	return h
}

func (h Handle) InsetRight(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id))))
		ex.inset.Right = dp
		ex.flags |= extraFlagInsetRight
	}
	return h
}

func (h Handle) InsetBottom(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id))))
		ex.inset.Bottom = dp
		ex.flags |= extraFlagInsetBottom
	}
	return h
}

func (h Handle) InsetLeft(dp float32) Handle {
	if h.id != 0 {
		v := h.c.v
		ex := v.allocColdLayoutExtra(v.allocColdLayout(v.nodes.at(int(h.id))))
		ex.inset.Left = dp
		ex.flags |= extraFlagInsetLeft
	}
	return h
}

// AnchorTo floats this node and positions it relative to the node bound to target,
// flipping/clamping automatically within viewport bounds unless disabled in opts.
// When opts is omitted, defaults to AnchorOpts{}.
func (h Handle) AnchorTo(target *Ref, opts ...AnchorOpts) Handle {
	if h.id != 0 {
		var o AnchorOpts
		if len(opts) > 0 {
			o = opts[0]
		}
		v := h.c.v
		n := v.nodes.at(int(h.id))
		n.flags |= nodeFlagFloat
		cl := v.allocColdLayout(n)
		anc := v.allocColdAnchor(cl)
		anc.node = h.id
		anc.side = o.Side
		anc.align = o.Align
		anc.offset = o.Offset
		anc.crossOffset = o.CrossOffset
		anc.margin = o.Margin
		anc.flags = 0
		if o.NoFlip {
			anc.flags |= anchorFlagNoFlip
		}
		if o.NoClamp {
			anc.flags |= anchorFlagNoClamp
		}
		v.setColdAnchorRef(cl.anchorIdx, target)
		v.markDeferBlockerSubtree(h.id)
	}
	return h
}

func (h Handle) customLayout(l CustomLayout) Handle {
	if h.id != 0 {
		v := h.c.v
		n := v.nodes.at(int(h.id))
		if l == nil {
			n.layoutFlags &^= layoutFlagCustom
			if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).hookIdx != 0 {
				v.nodeHooks.at(int(v.coldLayouts.at(int(n.coldLayout)).hookIdx)).custom = nil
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
		n := v.nodes.at(int(h.id))
		if fn == nil {
			n.layoutFlags &^= layoutFlagOnLayout
			if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).hookIdx != 0 {
				hk := v.nodeHooks.at(int(v.coldLayouts.at(int(n.coldLayout)).hookIdx))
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
		v.markDeferBlockerSubtree(h.id)
	}
	return h
}

// Scroll enables hardware-bound GPU scrolling along the requested axes (defaulting
// zero Axes to ScrollVertical) backed by rt/motion tracks and rt/binding.
// Pass opts.State to attach an external *ScrollState controller.
func (h Handle) Scroll(opts ...ScrollOpts) Handle {
	if h.id != 0 {
		var o ScrollOpts
		if len(opts) > 0 {
			o = opts[0]
		}
		h.c.v.attachScrollFacet(h.id, o.State, o)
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
// reconciling any removed trailing children when fn returns. Invoking Body more
// than once on the same Handle in one build pass detaches earlier children and
// emits a duplicate_body warning in dev/uitest builds.
func (h Handle) Body(fn func()) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || fn == nil {
		return h
	}
	v := h.c.v
	if v.dev != nil {
		if v.dev.bodyCalled == nil {
			v.dev.bodyCalled = make(map[NodeID]uint64, 32)
		}
		if v.dev.bodyCalled[h.id] == v.frameSeq {
			v.emitDevWarning("duplicate_body", "warning",
				fmt.Sprintf("body:id=%d:seq=%d", h.id, v.frameSeq),
				fmt.Sprintf("Handle.Body called more than once on node #%d in the same build pass; earlier children were detached", h.id),
				"avoid calling Body again on a container whose children were already mounted (e.g. kit Parts like SliderParts.Root)",
				h.id, h.c.curScope, captureCallerLoc(2))
		}
		v.dev.bodyCalled[h.id] = v.frameSeq
	}
	v.pushParent(h.c, h.id)
	fn()
	v.popParent(h.c)
	return h
}
