package ui

import (
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
)

// Handle is a 16 B pointer-free value identifying a reconciled node during build.
type Handle struct {
	c   *Ctx
	id  NodeID
	gen uint32
}

var _ = [1]struct{}{}[unsafe.Sizeof(Handle{})-16]

func (h Handle) Valid() bool { return h.ok() }

func newHandle(c *Ctx, kind nodeKind) Handle {
	h, _ := newHandleFlag(c, kind)
	return h
}

func newHandleFlag(c *Ctx, kind nodeKind) (Handle, bool) {
	if c == nil || c.v == nil || c.curParent == 0 {
		return Handle{}, false
	}
	id, reused := c.v.reconcileChild(c.curParent, 0, kind)
	return Handle{c: c, id: id, gen: c.v.hdr(id).Gen}, reused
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
		v := h.c.v
		st := v.sty(h.id)
		st.W = Fill
		st.H = Fill
		for p := v.hdr(h.id).Parent; p != 0 && v.nodeAlive(p); p = v.hdr(p).Parent {
			pk := v.hdr(p).Kind
			if pk == nodeScope {
				continue
			}
			if pk == nodeRow {
				st.H = Px(0)
			} else if pk == nodeCol {
				st.W = Px(0)
			}
			break
		}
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
	if h.ok() {
		st := h.c.v.sty(h.id)
		if st.W != w || st.H != hSize {
			st.W, st.H = w, hSize
			h.c.v.markLayoutFacetDirty(h.id)
		}
	}
	return h
}
func (h Handle) Fill() Handle { return h.Size(Fill, Fill) }
func (h Handle) W(w Size) Handle {
	if h.ok() {
		return h.Size(w, h.c.v.sty(h.id).H)
	}
	return h
}
func (h Handle) H(s Size) Handle {
	if h.ok() {
		return h.Size(h.c.v.sty(h.id).W, s)
	}
	return h
}
func (h Handle) setPad(e Edge, logical bool) Handle {
	if h.ok() {
		st := h.c.v.sty(h.id)
		hdr := h.c.v.hdr(h.id)
		wasLogical := hdr.Flags&nodeFlagPadLogical != 0
		if st.Pad != e || wasLogical != logical {
			st.Pad = e
			if logical {
				hdr.Flags |= nodeFlagPadLogical
			} else {
				hdr.Flags &^= nodeFlagPadLogical
			}
			h.c.v.markLayoutFacetDirty(h.id)
		}
	}
	return h
}
func (h Handle) Pad(e Edge) Handle                 { return h.setPad(e, false) }
func (h Handle) PadAll(dp float32) Handle          { return h.Pad(PadAll(dp)) }
func (h Handle) PadXY(x, y float32) Handle         { return h.Pad(PadXY(x, y)) }
func (h Handle) PadTRBL(t, r, b, l float32) Handle { return h.Pad(PadTRBL(t, r, b, l)) }
func (h Handle) PadLogical(e Edge) Handle          { return h.setPad(e, true) }
func (h Handle) PadStart(dp float32) Handle {
	if h.ok() {
		e := h.c.v.sty(h.id).Pad
		e.Left = dp
		return h.setPad(e, true)
	}
	return h
}
func (h Handle) PadEnd(dp float32) Handle {
	if h.ok() {
		e := h.c.v.sty(h.id).Pad
		e.Right = dp
		return h.setPad(e, true)
	}
	return h
}
func (v *View) setDirFlag(id NodeID, flag uint32) {
	hdr := v.hdr(id)
	next := (hdr.Flags &^ (nodeFlagDirRow | nodeFlagDirCol)) | flag
	if hdr.Flags != next {
		hdr.Flags = next
		if hdr.FirstChild != 0 {
			v.invalidateChildScopeCaches(id)
		}
		v.markLayoutFacetDirty(id)
	}
}
func (h Handle) setDirFlag(flag uint32) Handle {
	if h.ok() {
		h.c.v.setDirFlag(h.id, flag)
	}
	return h
}
func (h Handle) Row() Handle           { return h.setDirFlag(nodeFlagDirRow) }
func (h Handle) Col() Handle           { return h.setDirFlag(nodeFlagDirCol) }
func (h Handle) Gap(dp float32) Handle { return h.RowColGap(dp, dp) }
func (h Handle) RowColGap(row, col float32) Handle {
	if h.ok() {
		if st := h.c.v.sty(h.id); st.GapRow != row || st.GapCol != col {
			st.GapRow, st.GapCol = row, col
			if h.c.v.hdr(h.id).FirstChild != 0 {
				h.c.v.invalidateChildScopeCaches(h.id)
			}
			h.c.v.markLayoutFacetDirty(h.id)
		}
	}
	return h
}
func (h Handle) Align(main, cross Align) Handle {
	if h.ok() {
		if st := h.c.v.sty(h.id); st.MainAlign != main || st.CrossAlign != cross {
			crossChanged := st.CrossAlign != cross
			st.MainAlign, st.CrossAlign = main, cross
			if crossChanged && h.c.v.hdr(h.id).FirstChild != 0 {
				h.c.v.invalidateChildScopeCaches(h.id)
			}
			h.c.v.markLayoutFacetDirty(h.id)
		}
	}
	return h
}
func (h Handle) Center() Handle { return h.Align(AlignCenter, AlignCenter) }
func (h Handle) Cross(cross Align) Handle {
	if h.ok() {
		return h.Align(h.c.v.sty(h.id).MainAlign, cross)
	}
	return h
}
func (h Handle) Justify(main Align) Handle {
	if h.ok() {
		return h.Align(main, h.c.v.sty(h.id).CrossAlign)
	}
	return h
}
func (h Handle) AlignSelf(a Align) Handle {
	if h.ok() {
		h.c.v.sty(h.id).AlignSelf, h.c.v.sty(h.id).HasAlignSelf = a, true
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) AlignContent(a Align) Handle {
	if h.ok() {
		h.c.v.sty(h.id).AlignContent = a
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) MinSize(w, hSz Size) Handle {
	if h.ok() {
		st := h.c.v.sty(h.id)
		st.MinW, st.MinH = w, hSz
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) MinW(w Size) Handle {
	if h.ok() {
		return h.MinSize(w, h.c.v.sty(h.id).MinH)
	}
	return h
}
func (h Handle) MinH(s Size) Handle {
	if h.ok() {
		return h.MinSize(h.c.v.sty(h.id).MinW, s)
	}
	return h
}
func (h Handle) MaxW(w Size) Handle {
	if h.ok() {
		h.c.v.sty(h.id).MaxW = w
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) MaxH(s Size) Handle {
	if h.ok() {
		h.c.v.sty(h.id).MaxH = s
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Aspect(ratio float32) Handle {
	if h.ok() {
		h.c.v.sty(h.id).Aspect = max(ratio, 0)
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Shrink(weight float32) Handle {
	if h.ok() {
		h.c.v.sty(h.id).Shrink, h.c.v.sty(h.id).HasShrink = max(weight, 0), true
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) setGrid(fn func(*gridTracksState)) Handle {
	if h.ok() {
		v := h.c.v
		g := v.grids[h.id]
		fn(&g)
		setNodeSparse(v, h.id, sparseGrid, &v.grids, g)
		v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridCols(tracks ...Track) Handle {
	return h.setGrid(func(g *gridTracksState) { g.cols = append(g.cols[:0], tracks...) })
}
func (h Handle) GridRows(tracks ...Track) Handle {
	return h.setGrid(func(g *gridTracksState) { g.rows = append(g.rows[:0], tracks...) })
}
func (h Handle) GridAutoRows(t Track) Handle {
	return h.setGrid(func(g *gridTracksState) { g.autoRow = t })
}
func (h Handle) GridAutoCols(t Track) Handle {
	return h.setGrid(func(g *gridTracksState) { g.autoCol = t })
}
func (h Handle) GridAutoFlow(f GridAutoFlow) Handle {
	if h.ok() {
		h.c.v.sty(h.id).GridFlow = f
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) GridPlacement(colStart, rowStart, colSpan, rowSpan int) Handle {
	if h.ok() {
		st := h.c.v.sty(h.id)
		st.GridColStart, st.GridRowStart = int16(max(colStart, 0)), int16(max(rowStart, 0))
		st.GridColSpan, st.GridRowSpan = uint16(max(colSpan, 1)), uint16(max(rowSpan, 1))
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Span(cols, rows int) Handle {
	if h.ok() {
		st := h.c.v.sty(h.id)
		return h.GridPlacement(int(st.GridColStart), int(st.GridRowStart), cols, rows)
	}
	return h
}
func (h Handle) Collapsed() Handle {
	if h.ok() {
		h.c.v.hdr(h.id).Flags |= nodeFlagCollapsed
		h.c.v.markFocusNode(h.id)
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Dir(d Dir) Handle {
	if h.ok() {
		h.c.v.hdr(h.id).Dir = d
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) RelayoutBoundary() Handle {
	if h.ok() {
		h.c.v.hdr(h.id).Flags |= nodeFlagRelayoutBound
	}
	return h
}

func (h Handle) modText(fn func(*textNodeState) bool) Handle {
	if tx := h.curText(); tx != nil && fn(tx) {
		tx.dirty = true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) TextOpts(o TextOpts) Handle {
	return h.modText(func(tx *textNodeState) bool {
		if tx.opts.equal(o) {
			return false
		}
		tx.opts = o
		return true
	})
}
func (h Handle) MaxLines(n int) Handle {
	return h.modText(func(tx *textNodeState) bool {
		if tx.opts.MaxLines == n {
			return false
		}
		tx.opts.MaxLines = n
		return true
	})
}
func (h Handle) Truncate(m TruncateMode) Handle {
	return h.modText(func(tx *textNodeState) bool {
		if tx.opts.Truncate == m {
			return false
		}
		tx.opts.Truncate = m
		return true
	})
}
func (h Handle) NoWrap() Handle {
	return h.modText(func(tx *textNodeState) bool {
		if tx.opts.NoWrap {
			return false
		}
		tx.opts.NoWrap = true
		return true
	})
}
func (h Handle) TextAlign(a TextAlign) Handle {
	return h.modText(func(tx *textNodeState) bool {
		if tx.opts.Align == a {
			return false
		}
		tx.opts.Align = a
		return true
	})
}
func (h Handle) Ellipsis() Handle {
	return h.modText(func(tx *textNodeState) bool {
		changed := false
		if tx.opts.Truncate != TruncateEnd {
			tx.opts.Truncate = TruncateEnd
			changed = true
		}
		if tx.opts.MaxLines == 0 {
			tx.opts.MaxLines = 1
			changed = true
		}
		return changed
	})
}
func (h Handle) curText() *textNodeState {
	if h.ok() {
		return h.c.v.nodeText(h.id)
	}
	return nil
}
func (h Handle) Pos(x, y float32) Handle {
	if h.ok() {
		h.c.v.sty(h.id).PosX, h.c.v.sty(h.id).PosY = x, y
		h.c.v.hdr(h.id).Flags |= nodeFlagExplicitPos | nodeFlagFloat
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Float() Handle {
	if h.ok() {
		h.c.v.hdr(h.id).Flags |= nodeFlagFloat
		h.c.v.markLayoutFacetDirty(h.id)
	}
	return h
}
func (h Handle) Inset(e Edge) Handle {
	if h.ok() {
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
	if h.ok() {
		st := h.c.v.sty(h.id)
		ptrs := [4]*float32{&st.Inset.Top, &st.Inset.Right, &st.Inset.Bottom, &st.Inset.Left}
		*ptrs[axis] = dp
		st.InsetMask |= 1 << axis
		h.c.v.hdr(h.id).Flags |= nodeFlagFloat
		h.c.v.markLayoutFacetDirty(h.id)
	}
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
		setNodeSparse(h.c.v, h.id, sparseCustom, &h.c.v.customs, l)
		h.c.v.sty(h.id).HasCustom = true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) OnLayout(fn func(bounds, visible geom.RectF)) Handle {
	if h.ok() && fn != nil {
		v := h.c.v
		if v.sty(h.id).HasOnLayout {
			fn = chain2(v.onLayouts[h.id], fn)
		}
		setNodeSparse(v, h.id, sparseOnLayout, &v.onLayouts, fn)
		v.sty(h.id).HasOnLayout = true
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
	if h.ok() {
		setNodeSparse(h.c.v, h.id, sparseSticky, &h.c.v.stickies, opts)
		h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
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
