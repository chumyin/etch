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
		h.c.v.styles[h.id].W = Fill
		h.c.v.styles[h.id].H = Fill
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
	if h.id != 0 && state != nil {
		state.attachLeaf(h.c.v, uint64(h.id), notifyTextLeaf)
	}
	return h
}

func TextSource(c *Ctx, src *text.Source, styles ...TextStyle) Handle {
	var st TextStyle
	for _, x := range styles {
		st = mergeTextStyleOver(st, x)
	}
	var s string
	if src != nil {
		s = src.String()
	}
	return buildTextNode(c, s, nil, src, st)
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
	if v.texts == nil {
		v.texts = make(map[NodeID]*textNodeState, 32)
	}
	tx := v.texts[h.id]
	if tx == nil {
		tx = &textNodeState{}
		v.texts[h.id] = tx
	}
	if !reused || tx.str != s || tx.style != style || tx.st != st || tx.src != src {
		tx.str, tx.st, tx.src, tx.style, tx.dirty = s, st, src, style, true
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
	st := &h.c.v.styles[h.id]
	if st.W != w || st.H != hSize {
		st.W, st.H = w, hSize
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Fill() Handle     { return h.Size(Fill, Fill) }
func (h Handle) W(w Size) Handle  { return h.Size(w, h.curH()) }
func (h Handle) H(sz Size) Handle { return h.Size(h.curW(), sz) }
func (h Handle) curW() Size {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.c.v.styles[h.id].W
	}
	return Size{}
}
func (h Handle) curH() Size {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.c.v.styles[h.id].H
	}
	return Size{}
}

func (h Handle) Pad(e Edge) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	st := &h.c.v.styles[h.id]
	if st.Pad != e {
		st.Pad = e
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) PadAll(dp float32) Handle          { return h.Pad(PadAll(dp)) }
func (h Handle) PadXY(x, y float32) Handle         { return h.Pad(PadXY(x, y)) }
func (h Handle) PadTRBL(t, r, b, l float32) Handle { return h.Pad(PadTRBL(t, r, b, l)) }
func (h Handle) PadLogical(e Edge) Handle          { return h.Pad(e) }
func (h Handle) PadStart(dp float32) Handle        { e := h.curPad(); e.Left = dp; return h.Pad(e) }
func (h Handle) PadEnd(dp float32) Handle          { e := h.curPad(); e.Right = dp; return h.Pad(e) }
func (h Handle) curPad() Edge {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.c.v.styles[h.id].Pad
	}
	return Edge{}
}

func (h Handle) Gap(dp float32) Handle { return h.RowColGap(dp, dp) }
func (h Handle) RowColGap(row, col float32) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	st := &h.c.v.styles[h.id]
	if st.GapRow != row || st.GapCol != col {
		st.GapRow, st.GapCol = row, col
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}

func (h Handle) Align(main, cross Align) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	st := &h.c.v.styles[h.id]
	if st.MainAlign != main || st.CrossAlign != cross {
		st.MainAlign, st.CrossAlign = main, cross
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Center() Handle { return h.Align(AlignCenter, AlignCenter) }
func (h Handle) Cross(cross Align) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.Align(h.c.v.styles[h.id].MainAlign, cross)
	}
	return h
}
func (h Handle) Justify(main Align) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.Align(main, h.c.v.styles[h.id].CrossAlign)
	}
	return h
}
func (h Handle) AlignSelf(a Align) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.styles[h.id].AlignSelf, h.c.v.styles[h.id].HasAlignSelf = a, true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) AlignContent(a Align) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.styles[h.id].AlignContent = a
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}

func (h Handle) MinSize(w, hSz Size) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := &h.c.v.styles[h.id]
		st.MinW, st.MinH = w, hSz
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) MinW(w Size) Handle  { return h.MinSize(w, h.curMinH()) }
func (h Handle) MinH(hs Size) Handle { return h.MinSize(h.curMinW(), hs) }
func (h Handle) curMinW() Size {
	if h.id != 0 {
		return h.c.v.styles[h.id].MinW
	}
	return Size{}
}
func (h Handle) curMinH() Size {
	if h.id != 0 {
		return h.c.v.styles[h.id].MinH
	}
	return Size{}
}

func (h Handle) MaxSize(w, hSz Size) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := &h.c.v.styles[h.id]
		st.MaxW, st.MaxH = w, hSz
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) MaxW(w Size) Handle  { return h.MaxSize(w, h.curMaxH()) }
func (h Handle) MaxH(hs Size) Handle { return h.MaxSize(h.curMaxW(), hs) }
func (h Handle) curMaxW() Size {
	if h.id != 0 {
		return h.c.v.styles[h.id].MaxW
	}
	return Size{}
}
func (h Handle) curMaxH() Size {
	if h.id != 0 {
		return h.c.v.styles[h.id].MaxH
	}
	return Size{}
}

func (h Handle) Aspect(ratio float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.styles[h.id].Aspect = max(ratio, 0)
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Shrink(weight float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.styles[h.id].Shrink, h.c.v.styles[h.id].HasShrink = max(weight, 0), true
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}

func (h Handle) GridCols(tracks ...Track) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		g := h.c.v.ensureGridTracks(h.id)
		g.cols = append(g.cols[:0], tracks...)
		h.c.v.grids[h.id] = g
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridRows(tracks ...Track) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		g := h.c.v.ensureGridTracks(h.id)
		g.rows = append(g.rows[:0], tracks...)
		h.c.v.grids[h.id] = g
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridAutoRows(t Track) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		g := h.c.v.ensureGridTracks(h.id)
		g.autoRow = t
		h.c.v.grids[h.id] = g
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridAutoCols(t Track) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		g := h.c.v.ensureGridTracks(h.id)
		g.autoCol = t
		h.c.v.grids[h.id] = g
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridAutoFlow(f GridAutoFlow) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.styles[h.id].GridFlow = f
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) GridPlacement(colStart, rowStart, colSpan, rowSpan int) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := &h.c.v.styles[h.id]
		st.GridColStart, st.GridRowStart = int16(max(colStart, 0)), int16(max(rowStart, 0))
		st.GridColSpan, st.GridRowSpan = uint16(max(colSpan, 1)), uint16(max(rowSpan, 1))
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Span(cols, rows int) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := &h.c.v.styles[h.id]
		return h.GridPlacement(int(st.GridColStart), int(st.GridRowStart), cols, rows)
	}
	return h
}

func (h Handle) Collapsed() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].Flags |= nodeFlagCollapsed
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Dir(d Dir) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].Dir = d
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) RelayoutBoundary() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].Flags |= nodeFlagRelayoutBound
	}
	return h
}

func (h Handle) TextOpts(o TextOpts) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		if tx := h.c.v.texts[h.id]; tx != nil && tx.opts != o {
			tx.opts, tx.dirty = o, true
			h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
		}
	}
	return h
}
func (h Handle) MaxLines(n int) Handle {
	if tx := h.curText(); tx != nil {
		o := tx.opts
		o.MaxLines = n
		return h.TextOpts(o)
	}
	return h
}
func (h Handle) Truncate(m TruncateMode) Handle {
	if tx := h.curText(); tx != nil {
		o := tx.opts
		o.Truncate = m
		return h.TextOpts(o)
	}
	return h
}
func (h Handle) NoWrap() Handle {
	if tx := h.curText(); tx != nil {
		o := tx.opts
		o.NoWrap = true
		return h.TextOpts(o)
	}
	return h
}
func (h Handle) Ellipsis() Handle {
	if tx := h.curText(); tx != nil {
		o := tx.opts
		if o.MaxLines == 0 {
			o.MaxLines = 1
		}
		return h.TextOpts(o)
	}
	return h
}
func (h Handle) TextAlign(a TextAlign) Handle {
	if tx := h.curText(); tx != nil {
		o := tx.opts
		o.Align = a
		return h.TextOpts(o)
	}
	return h
}
func (h Handle) curText() *textNodeState {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		return h.c.v.texts[h.id]
	}
	return nil
}

func (h Handle) Pos(x, y float32) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.styles[h.id].PosX, h.c.v.styles[h.id].PosY = x, y
		h.c.v.headers[h.id].Flags |= nodeFlagExplicitPos | nodeFlagFloat
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Float() Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		h.c.v.headers[h.id].Flags |= nodeFlagFloat
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	}
	return h
}
func (h Handle) Inset(e Edge) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil {
		st := &h.c.v.styles[h.id]
		st.Inset, st.InsetMask = e, 0xF
		h.c.v.headers[h.id].Flags |= nodeFlagFloat
		h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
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
	st := &h.c.v.styles[h.id]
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
	h.c.v.headers[h.id].Flags |= nodeFlagFloat
	h.c.v.markNodeDirty(h.id, nodeDirtyLayout)
	return h
}

func (h Handle) AnchorTo(target *Ref, opts ...AnchorOpts) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || target == nil {
		return h
	}
	var o AnchorOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	v := h.c.v
	if v.anchors == nil {
		v.anchors = make(map[NodeID]anchorNodeState, 8)
	}
	v.anchors[h.id] = anchorNodeState{target: target, opts: o}
	v.headers[h.id].Flags |= nodeFlagAnchor | nodeFlagFloat
	v.markNodeDirty(h.id, nodeDirtyLayout)
	return h
}

func (h Handle) customLayout(l CustomLayout) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || l == nil {
		return h
	}
	v := h.c.v
	if v.customs == nil {
		v.customs = make(map[NodeID]CustomLayout, 8)
	}
	v.customs[h.id] = l
	v.styles[h.id].HasCustom = true
	v.markNodeDirty(h.id, nodeDirtyLayout)
	return h
}

func (h Handle) OnLayout(fn func(bounds, visible geom.RectF)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || fn == nil {
		return h
	}
	v := h.c.v
	if v.onLayouts == nil {
		v.onLayouts = make(map[NodeID]func(geom.RectF, geom.RectF), 8)
	}
	v.onLayouts[h.id] = fn
	v.styles[h.id].HasOnLayout = true
	return h
}

func (h Handle) Scroll(opts ...ScrollOpts) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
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
	if v.scrolls == nil {
		v.scrolls = make(map[NodeID]*scrollNodeState, 8)
	}
	sn := v.scrolls[h.id]
	if sn == nil {
		sn = &scrollNodeState{}
		v.scrolls[h.id] = sn
	}
	sn.opts, sn.state = o, o.State
	v.styles[h.id].HasScroll = true
	v.headers[h.id].HitFlags |= 256 // hit.FlagScrollable
	v.markNodeDirty(h.id, nodeDirtyLayout)
	return h
}

func (h Handle) Sticky(opts StickyOpts) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	if v.scrolls == nil {
		v.scrolls = make(map[NodeID]*scrollNodeState, 8)
	}
	sn := v.scrolls[h.id]
	if sn == nil {
		sn = &scrollNodeState{}
		v.scrolls[h.id] = sn
	}
	cp := opts
	sn.sticky = &cp
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

func (h Handle) Body(fn func()) Handle {
	if h.id == 0 || fn == nil || h.c == nil || h.c.v == nil {
		return h
	}
	h.c.v.pushParent(h.c, h.id)
	fn()
	h.c.v.popParent(h.c)
	return h
}

func (v *View) ensureGridTracks(id NodeID) gridTracksState {
	if v.grids == nil {
		v.grids = make(map[NodeID]gridTracksState, 4)
	}
	return v.grids[id]
}
