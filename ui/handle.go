package ui

import (
	"unsafe"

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
	id := c.v.reconcileChild(c.curParent, 0, kind)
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

// Spacer creates an expanding flexible spacer inside Row/Col containers.
func Spacer(c *Ctx) Handle {
	h := newHandle(c, nodeSpacer)
	if h.id != 0 {
		h.c.v.nodes[h.id].size = [2]Size{Fill(1), Fill(1)}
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
	if ct.unsub != nil {
		ct.unsub()
		ct.unsub = nil
	}
	if ct.st != nil || ct.str != s || ct.style != style {
		ct.st = nil
		ct.str = s
		ct.style = style
		ct.dirty = true
		n.dirty |= nodeDirtyLayout | nodeDirtyCommit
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
	txt := st.Peek()
	if ct.st != st {
		if ct.unsub != nil {
			ct.unsub()
			ct.unsub = nil
		}
		ct.st = st
		if st != nil {
			ct.unsub = st.attachLeaf(v, uint32(h.id), notifyTextLeaf)
		}
		ct.str = txt
		ct.dirty = true
		n.dirty |= nodeDirtyLayout | nodeDirtyCommit
	} else if ct.str != txt {
		ct.str = txt
		ct.dirty = true
		n.dirty |= nodeDirtyLayout | nodeDirtyCommit
	}
	if ct.style != style {
		ct.style = style
		ct.dirty = true
		n.dirty |= nodeDirtyLayout | nodeDirtyCommit
	}
	return h
}

// Key assigns an explicit reconciliation key k within the current parent scope.
func (h Handle) Key(k any) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	nk := h.c.Key(k)
	newID := h.c.v.rekeyCurrentChild(h.id, nk)
	return Handle{c: h.c, id: newID}
}

// Apply applies all explicitly set properties in s onto the node.
func (h Handle) Apply(s Style) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	if s.HasW {
		h = h.W(s.W)
	}
	if s.HasH {
		h = h.H(s.H)
	}
	if s.HasPad {
		h = h.Pad(s.Pad)
	}
	if s.HasGap {
		h = h.RowColGap(s.GapY, s.GapX)
	}
	if s.HasAlign {
		h = h.Align(s.MainAlign, s.CrossAlign)
	}
	if s.HasBg {
		h = h.Bg(s.Bg)
	}
	if s.HasOpacity {
		h = h.OpacityFloat(s.Opacity)
	}
	if s.HasRadii {
		h = h.Corners(s.Radii[0], s.Radii[1], s.Radii[2], s.Radii[3])
	}
	if s.Squircle {
		h = h.Squircle(true)
	}
	if s.HasBorder {
		h = h.Border(s.Border)
	}
	if s.HasShadow {
		h = h.Shadow(s.Shadow)
	}
	if s.HasBlur {
		h = h.Blur(s.Blur)
	}
	if s.HasClip {
		h = h.Clip(s.Clip)
	}
	if s.HasIsolate {
		h = h.Isolate(s.Blend)
	}
	return h
}

func (h Handle) Size(w, hSize Size) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].size = [2]Size{w, hSize}
	}
	return h
}

func (h Handle) W(w Size) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].size[0] = w
	}
	return h
}

func (h Handle) H(hSize Size) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].size[1] = hSize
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

func (h Handle) Gap(dp float32) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].gap = [2]float32{dp, dp}
	}
	return h
}

func (h Handle) RowColGap(rowGap, colGap float32) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].gap = [2]float32{colGap, rowGap}
	}
	return h
}

func (h Handle) Align(main, cross Align) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].align = [2]Align{main, cross}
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

func (h Handle) Bg(col Color) Handle {
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	n.flags |= nodeFlagHasBg
	if col.handle == 0 {
		n.bgRGBA = col.PackRGBA8()
		if n.coldPaint != 0 {
			v.coldPaints[n.coldPaint].bg = col
		}
		return h
	}
	n.bgRGBA = col.PackRGBA8()
	v.allocColdPaint(n).bg = col
	return h
}

// Color sets foreground text color on a Text/TextState node (or background if called on non-text).
func (h Handle) Color(col Color) Handle {
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	if n.kind == nodeText {
		ct := v.allocColdText(n)
		if ct.color != col {
			ct.color = col
			ct.dirty = true
			n.dirty |= nodeDirtyCommit
		}
		return h
	}
	return h.Bg(col)
}

func (h Handle) Opacity(alpha float32) Handle {
	if h.id != 0 {
		a := clamp01(alpha)
		n := &h.c.v.nodes[h.id]
		n.opacity = a
		if n.coldLayer != 0 {
			h.c.v.coldLayers[n.coldLayer].op = Const(a)
		}
	}
	return h
}

func (h Handle) OpacityFloat(alpha Float) Handle {
	if h.id == 0 {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	n.opacity = clamp01(alpha.val)
	if alpha.handle == 0 {
		if n.coldLayer != 0 {
			v.coldLayers[n.coldLayer].op = alpha
		}
		return h
	}
	v.allocColdLayer(n).op = alpha
	return h
}

func (h Handle) Radius(r float32) Handle { return h.Corners(r, r, r, r) }

func (h Handle) Corners(tl, tr, br, bl float32) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdPaint(&v.nodes[h.id]).radii = [4]float32{tl, tr, br, bl}
	}
	return h
}

func (h Handle) Squircle(on bool) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdPaint(&v.nodes[h.id]).squircle = on
	}
	return h
}

func (h Handle) Border(b Border) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdPaint(&v.nodes[h.id]).border = b
	}
	return h
}

func (h Handle) Shadow(s Shadow) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdPaint(&v.nodes[h.id]).shadow = s
	}
	return h
}

func (h Handle) Blur(b Blur) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdPaint(&v.nodes[h.id]).blur = b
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

func (h Handle) Translate(x, y float32) Handle {
	return h.TranslateFloat(Const(x), Const(y))
}

func (h Handle) TranslateFloat(x, y Float) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.tx, cl.ty = x, y
	}
	return h
}

func (h Handle) Scale(sx, sy float32) Handle {
	return h.ScaleFloat(Const(sx), Const(sy))
}

func (h Handle) ScaleFloat(sx, sy Float) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.sx, cl.sy = sx, sy
	}
	return h
}

func (h Handle) Rotate(rad float32) Handle {
	return h.RotateFloat(Const(rad))
}

func (h Handle) RotateFloat(rad Float) Handle {
	if h.id != 0 {
		v := h.c.v
		v.allocColdLayer(&v.nodes[h.id]).rot = rad
	}
	return h
}

func (h Handle) Transform3D(m [16]float32) Handle {
	if h.id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.has3D = true
		cl.m3d = m
	}
	return h
}

func (h Handle) ZOrder(z int32) Handle {
	if h.id != 0 {
		h.c.v.nodes[h.id].zOrder = z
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
