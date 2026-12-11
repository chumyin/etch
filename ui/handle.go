package ui

import (
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
)

// Handle is a 16 B pointer-free value identifying a reconciled node during build.
type Handle struct {
	c  *Ctx
	id NodeID
	_  uint32
}

var _ = [1]struct{}{}[unsafe.Sizeof(Handle{})-16]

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
	return Handle{c: c, id: id}, reused
}

func Box(c *Ctx) Handle                    { return newHandle(c, nodeBox) }
func Row(c *Ctx) Handle                    { return newHandle(c, nodeRow) }
func Col(c *Ctx) Handle                    { return newHandle(c, nodeCol) }
func Wrap(c *Ctx) Handle                   { return newHandle(c, nodeWrap) }
func Grid(c *Ctx) Handle                   { return newHandle(c, nodeGrid) }
func ZStack(c *Ctx) Handle                 { return newHandle(c, nodeZStack) }
func Custom(c *Ctx, l CustomLayout) Handle { return Box(c).customLayout(l) }

func Spacer(c *Ctx) Handle {
	h := newHandle(c, nodeSpacer)
	if h.id != 0 {
		h.c.v.sty(h.id).W = Fill
		h.c.v.sty(h.id).H = Fill
	}
	return h
}

func Text(c *Ctx, s string, styles ...TextStyle) Handle {
	var st TextStyle
	for _, x := range styles {
		st = mergeTextStyleOver(st, x)
	}
	return buildTextNode(c, s, nil, nil, st)
}

func TextState(c *Ctx, state *State[string], styles ...TextStyle) Handle {
	var st TextStyle
	for _, x := range styles {
		st = mergeTextStyleOver(st, x)
	}
	var s string
	if state != nil {
		s = state.Peek()
	}
	h := buildTextNode(c, s, state, nil, st)
	if h.id != 0 {
		if state != nil {
			target := packLeafTarget(h.id, h.c.v.hdr(h.id).Gen)
			h.c.v.setNodeLeafUnsub(h.id, 1, func(v *View) {
				state.detachLeaf(v, target)
			})
			state.attachLeaf(h.c.v, target, notifyTextLeaf)
		} else {
			h.c.v.setNodeLeafUnsub(h.id, 1, nil)
		}
	}
	return h
}

func TextSource(c *Ctx, src *text.Source, styles ...TextStyle) Handle {
	var st TextStyle
	for _, x := range styles {
		st = mergeTextStyleOver(st, x)
	}
	return buildTextNode(c, "", nil, src, st)
}

func buildTextNode(c *Ctx, s string, st *State[string], src *text.Source, style TextStyle) Handle {
	h, reused := newHandleFlag(c, nodeText)
	if h.id == 0 {
		return h
	}
	v := h.c.v
	if c != nil && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		style = mergeTextStyleOver(c.effectiveEnvTextStyle(true), style)
	}
	tx := v.ensureText(h.id)
	srcVer := tx.srcVer
	if src != nil {
		srcVer = src.Version()
	}
	if st == nil && tx.st != nil {
		v.setNodeLeafUnsub(h.id, 1, nil)
	}
	if !reused || tx.style != style || tx.st != st || tx.src != src || (src == nil && tx.str != s) || (src != nil && tx.srcVer != srcVer) {
		tx.st, tx.src, tx.style, tx.dirty = st, src, style, true
		if src == nil {
			tx.str, tx.doc, tx.srcVer = s, nil, 0
		} else {
			tx.str = ""
		}
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	if c != nil && (c.hasEnvFg || c.envFgState != nil) {
		if fg, ok := c.effectiveEnvFg(true); ok {
			h = h.Fg(fg)
		}
	}
	return h
}

func (h Handle) Size(w, hSize Size) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	st := h.c.v.sty(h.id)
	if st.W != w || st.H != hSize {
		st.W, st.H = w, hSize
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Fill() Handle    { return h.Size(Fill, Fill) }
func (h Handle) W(w Size) Handle { if h.ok() { return h.Size(w, h.c.v.sty(h.id).H) }; return h }
func (h Handle) H(s Size) Handle { if h.ok() { return h.Size(h.c.v.sty(h.id).W, s) }; return h }

func (h Handle) Pad(e Edge) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	st := h.c.v.sty(h.id)
	if st.Pad != e {
		st.Pad = e
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) PadAll(dp float32) Handle          { return h.Pad(PadAll(dp)) }
func (h Handle) PadXY(x, y float32) Handle         { return h.Pad(PadXY(x, y)) }
func (h Handle) PadTRBL(t, r, b, l float32) Handle { return h.Pad(PadTRBL(t, r, b, l)) }
func (h Handle) PadLogical(e Edge) Handle          { return h.Pad(e) }
func (h Handle) PadStart(dp float32) Handle        { if h.ok() { e := h.c.v.sty(h.id).Pad; e.Left = dp; return h.Pad(e) }; return h }
func (h Handle) PadEnd(dp float32) Handle          { if h.ok() { e := h.c.v.sty(h.id).Pad; e.Right = dp; return h.Pad(e) }; return h }

func (h Handle) Gap(dp float32) Handle { return h.RowColGap(dp, dp) }
func (h Handle) RowColGap(row, col float32) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	st := h.c.v.sty(h.id)
	if st.GapRow != row || st.GapCol != col {
		st.GapRow, st.GapCol = row, col
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}

func (h Handle) Align(main, cross Align) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	st := h.c.v.sty(h.id)
	if st.MainAlign != main || st.CrossAlign != cross {
		st.MainAlign, st.CrossAlign = main, cross
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Center() Handle { return h.Align(AlignCenter, AlignCenter) }
func (h Handle) Cross(cross Align) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.Align(h.c.v.sty(h.id).MainAlign, cross)
	}
	return h
}
func (h Handle) Justify(main Align) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.Align(main, h.c.v.sty(h.id).CrossAlign)
	}
	return h
}
func (h Handle) AlignSelf(a Align) Handle {
	if h.id != 0 && h.c != nil && h.c.v == nil {
		return h
	}
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.sty(h.id).AlignSelf, h.c.v.sty(h.id).HasAlignSelf = a, true
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) AlignContent(a Align) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.sty(h.id).AlignContent = a
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}

func (h Handle) MinSize(w, hSz Size) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := h.c.v.sty(h.id)
		st.MinW, st.MinH = w, hSz
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) MinW(w Size) Handle  { if h.ok() { return h.MinSize(w, h.c.v.sty(h.id).MinH) }; return h }
func (h Handle) MinH(s Size) Handle  { if h.ok() { return h.MinSize(h.c.v.sty(h.id).MinW, s) }; return h }

func (h Handle) MaxSize(w, hSz Size) Handle {
	if h.ok() {
		st := h.c.v.sty(h.id)
		st.MaxW, st.MaxH = w, hSz
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) MaxW(w Size) Handle { if h.ok() { return h.MaxSize(w, h.c.v.sty(h.id).MaxH) }; return h }
func (h Handle) MaxH(s Size) Handle { if h.ok() { return h.MaxSize(h.c.v.sty(h.id).MaxW, s) }; return h }

func (h Handle) Aspect(ratio float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.sty(h.id).Aspect = max(ratio, 0)
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Shrink(weight float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.sty(h.id).Shrink, h.c.v.sty(h.id).HasShrink = max(weight, 0), true
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}

func (h Handle) GridCols(tracks ...Track) Handle {
	if h.ok() {
		v := h.c.v
		g := v.grids[h.id]
		g.cols = append(g.cols[:0], tracks...)
		setNodeSparse(v, h.id, sparseGrid, &v.grids, g)
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridRows(tracks ...Track) Handle {
	if h.ok() {
		v := h.c.v
		g := v.grids[h.id]
		g.rows = append(g.rows[:0], tracks...)
		setNodeSparse(v, h.id, sparseGrid, &v.grids, g)
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridAutoRows(t Track) Handle {
	if h.ok() {
		v := h.c.v
		g := v.grids[h.id]
		g.autoRow = t
		setNodeSparse(v, h.id, sparseGrid, &v.grids, g)
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridAutoCols(t Track) Handle {
	if h.ok() {
		v := h.c.v
		g := v.grids[h.id]
		g.autoCol = t
		setNodeSparse(v, h.id, sparseGrid, &v.grids, g)
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridAutoFlow(f GridAutoFlow) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.sty(h.id).GridFlow = f
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) GridPlacement(colStart, rowStart, colSpan, rowSpan int) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := h.c.v.sty(h.id)
		st.GridColStart, st.GridRowStart = int16(max(colStart, 0)), int16(max(rowStart, 0))
		st.GridColSpan, st.GridRowSpan = uint16(max(colSpan, 1)), uint16(max(rowSpan, 1))
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Span(cols, rows int) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := h.c.v.sty(h.id)
		return h.GridPlacement(int(st.GridColStart), int(st.GridRowStart), cols, rows)
	}
	return h
}

func (h Handle) Collapsed() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.hdr(h.id).Flags |= nodeFlagCollapsed
		h.c.v.markFocusNode(h.id)
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Dir(d Dir) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.hdr(h.id).Dir = d
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) RelayoutBoundary() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.hdr(h.id).Flags |= nodeFlagRelayoutBound
	}
	return h
}

func (h Handle) TextOpts(o TextOpts) Handle {
	if h.ok() {
		if tx := h.c.v.nodeText(h.id); tx != nil && tx.opts != o {
			tx.opts, tx.dirty = o, true
			h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
		}
	}
	return h
}
func (h Handle) MaxLines(n int) Handle {
	if tx := h.curText(); tx != nil && tx.opts.MaxLines != n {
		tx.opts.MaxLines, tx.dirty = n, true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Truncate(m TruncateMode) Handle {
	if tx := h.curText(); tx != nil && tx.opts.Truncate != m {
		tx.opts.Truncate, tx.dirty = m, true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) NoWrap() Handle {
	if tx := h.curText(); tx != nil && !tx.opts.NoWrap {
		tx.opts.NoWrap, tx.dirty = true, true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) TextAlign(a TextAlign) Handle {
	if tx := h.curText(); tx != nil && tx.opts.Align != a {
		tx.opts.Align, tx.dirty = a, true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Ellipsis() Handle {
	if tx := h.curText(); tx != nil && tx.opts.MaxLines == 0 {
		tx.opts.MaxLines, tx.dirty = 1, true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) curText() *textNodeState {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.c.v.nodeText(h.id)
	}
	return nil
}

func (h Handle) Pos(x, y float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.sty(h.id).PosX, h.c.v.sty(h.id).PosY = x, y
		h.c.v.hdr(h.id).Flags |= nodeFlagExplicitPos | nodeFlagFloat
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Float() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.hdr(h.id).Flags |= nodeFlagFloat
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Inset(e Edge) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := h.c.v.sty(h.id)
		st.Inset, st.InsetMask = e, 0xF
		h.c.v.hdr(h.id).Flags |= nodeFlagFloat
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) InsetTop(dp float32) Handle    { return h.setInsetBit(0, dp) }
func (h Handle) InsetRight(dp float32) Handle  { return h.setInsetBit(1, dp) }
func (h Handle) InsetBottom(dp float32) Handle { return h.setInsetBit(2, dp) }
func (h Handle) InsetLeft(dp float32) Handle   { return h.setInsetBit(3, dp) }
func (h Handle) setInsetBit(axis uint8, dp float32) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	st := h.c.v.sty(h.id)
	switch axis {
	case 0:
		st.Inset.Top = dp
	case 1:
		st.Inset.Right = dp
	case 2:
		st.Inset.Bottom = dp
	case 3:
		st.Inset.Left = dp
	}
	st.InsetMask |= 1 << axis
	h.c.v.hdr(h.id).Flags |= nodeFlagFloat
	h.c.v.markLayoutFacetDirty(h.id)
	return h
}

func (h Handle) AnchorTo(target *Ref, opts ...AnchorOpts) Handle {
	if h.ok() && target != nil {
		var o AnchorOpts
		if len(opts) > 0 {
			o = opts[0]
		}
		v := h.c.v
		setNodeSparse(v, h.id, sparseAnchor, &v.anchors, anchorNodeState{target: target, opts: o})
		v.hdr(h.id).Flags |= nodeFlagAnchor | nodeFlagFloat
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}

func (h Handle) customLayout(l CustomLayout) Handle {
	if h.ok() && l != nil {
		v := h.c.v
		setNodeSparse(v, h.id, sparseCustom, &v.customs, l)
		v.sty(h.id).HasCustom = true
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}

func (h Handle) OnLayout(fn func(bounds, visible geom.RectF)) Handle {
	if h.ok() && fn != nil {
		setNodeSparse(h.c.v, h.id, sparseOnLayout, &h.c.v.onLayouts, fn)
		h.c.v.sty(h.id).HasOnLayout = true
	}
	return h
}

func (h Handle) Scroll(opts ...ScrollOpts) Handle {
	if !h.ok() {
		return h
	}
	var o ScrollOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Axes == 0 {
		o.Axes = ScrollVertical
	}
	v := h.c.v
	sn := ensureNodeSparsePtr(v, h.id, sparseScroll, &v.scrolls)
	sn.opts, sn.state = o, o.State
	v.sty(h.id).HasScroll = true
	v.hdr(h.id).HitFlags |= 256 // hit.FlagScrollable
	v.markLayoutFacetDirty(h.id)
	return h
}

func (h Handle) Sticky(opts StickyOpts) Handle {
	if !h.ok() {
		return h
	}
	v := h.c.v
	setNodeSparse(v, h.id, sparseSticky, &v.stickies, opts)
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

func (h Handle) Body(fn func()) Handle {
	if h.ok() && fn != nil {
		// Re-entrant: when already declaring this node's children (e.g. a kit
		// control declared internal parts and then invokes a caller render
		// callback that calls parts.Root.Body), append into the open frame
		// instead of re-opening it, which would detach the earlier children.
		if n := len(h.c.buildFrames); n > 0 && h.c.buildFrames[n-1].parent == h.id {
			fn()
			return h
		}
		h.c.v.pushParent(h.c, h.id)
		fn()
		h.c.v.popParent(h.c)
	}
	return h
}
