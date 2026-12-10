package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
)

type SVGOpts struct {
	Width, Height      float32
	CurrentColor, Tint Color
	Dark               bool
	Fit                svg.FitMode
	Alt, TestID        string
}

type svgNodeState struct {
	doc  *svg.Doc
	opts SVGOpts
}

func SVG(c *Ctx, doc *svg.Doc, opts ...SVGOpts) Handle {
	var o SVGOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	var natW, natH float32
	if doc != nil {
		natW, natH = doc.Size()
	}
	w, h := o.Width, o.Height
	if w > 0 && h <= 0 {
		h = w
		if natW > 0 && natH > 0 {
			h = w * natH / natW
		}
	} else if h > 0 && w <= 0 {
		w = h
		if natW > 0 && natH > 0 {
			w = h * natW / natH
		}
	} else if w <= 0 && h <= 0 {
		w, h = natW, natH
	}
	handle := Box(c).Size(Px(max(w, 0)), Px(max(h, 0)))
	if o.Alt != "" || o.TestID != "" {
		handle = handle.Access(Access{Role: input.RoleImage, Label: o.Alt, TestID: o.TestID})
	}
	if handle.id != 0 && c != nil && c.v != nil && doc != nil {
		v := c.v
		setNodeSparse(v, handle.id, sparseSVG, &v.svgs, &svgNodeState{doc: doc, opts: o})
		v.markNodeDirty(handle.id, nodeDirtySubtreeEmit)
	}
	return handle
}

func mulTransform2D(a, b scene.Transform2D) scene.Transform2D {
	return scene.Transform2D{
		a[0]*b[0] + a[2]*b[1],
		a[1]*b[0] + a[3]*b[1],
		a[0]*b[2] + a[2]*b[3],
		a[1]*b[2] + a[3]*b[3],
		a[0]*b[4] + a[2]*b[5] + a[4],
		a[1]*b[4] + a[3]*b[5] + a[5],
	}
}

type svgCanvasAdapter struct {
	c *Canvas
}

func (s *svgCanvasAdapter) PushTransform(m scene.Transform2D)             { s.c.PushTransform(m) }
func (s *svgCanvasAdapter) PopTransform()                               { s.c.PopTransform() }
func (s *svgCanvasAdapter) PushClipRect(r geom.RectF, radii [4]float32) { s.c.PushRoundedClip(r, radii) }
func (s *svgCanvasAdapter) PopClip()                                    { s.c.PopClip() }
func (s *svgCanvasAdapter) PushOpacity(opacity float32)                 { s.c.PushOpacity(opacity) }
func (s *svgCanvasAdapter) PopOpacity()                                 { s.c.PopOpacity() }

func (s *svgCanvasAdapter) emitPaintPath(p svg.Path, rule svg.FillRule, paint svg.Paint) {
	if p.Empty() {
		return
	}
	if paint.Kind == svg.PaintLinearGradient || paint.Kind == svg.PaintRadialGradient {
		_, bbox, _, ok := s.c.internCurve(p, rule)
		if !ok {
			return
		}
		g4 := [4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]}
		s.c.emitCurveBrush(p, rule, svgPaintToBrush(paint, g4))
		return
	}
	col := paint.Color
	for i := range 4 {
		col[i] *= s.c.curOp
	}
	s.c.emitCurveSolid(p, rule, col)
}

func (s *svgCanvasAdapter) FillPath(path svg.Path, rule svg.FillRule, paint svg.Paint) {
	s.emitPaintPath(path, rule, paint)
}

func (s *svgCanvasAdapter) StrokePath(path svg.Path, stroke svg.StrokeStyle, paint svg.Paint) {
	cmds := svg.ExpandStroke(path.Cmds, stroke)
	if len(cmds) > 0 {
		s.emitPaintPath(svg.Path{Cmds: cmds}, svg.FillNonZero, paint)
	}
}

func (s *svgCanvasAdapter) DrawText(x, y float32, layout *text.Layout, paint svg.Paint) {
	if layout == nil {
		return
	}
	col := paint.Color
	for i := range 4 {
		col[i] *= s.c.curOp
	}
	s.c.v.emitShapedTextLayout(s.c.snap, layout, x, y, col, false, geom.RectF{}, false)
}

func svgPaintToBrush(paint svg.Paint, g4 [4]float32) Brush {
	stops := make([]GradientStop, paint.StopCount())
	for i := range stops {
		st := paint.StopAt(i)
		stops[i] = ColorStop(st.Offset, PremulRGBA(st.Color[0], st.Color[1], st.Color[2], st.Color[3]))
	}
	w, h := max(g4[2], 1e-6), max(g4[3], 1e-6)
	var br Brush
	if paint.Kind == svg.PaintRadialGradient {
		c, r0, r1 := paint.RadialCircle()
		d := max(w, h)
		br = RadialGradient((c[0]-g4[0])/w, (c[1]-g4[1])/h, r0/d, r1/d, stops...)
	} else {
		p0, p1 := paint.LinearEndpoints()
		br = LinearGradientPoints((p0[0]-g4[0])/w, (p0[1]-g4[1])/h, (p1[0]-g4[0])/w, (p1[1]-g4[1])/h, stops...)
	}
	if paint.Spread == svg.SpreadRepeat {
		br.Spread = SpreadRepeat
	} else if paint.Spread == svg.SpreadReflect {
		br.Spread = SpreadReflect
	}
	if paint.Interp == svg.InterpLinearRGB {
		br.Space = MixOklab
	}
	return br
}

func (v *View) emitSVGNode(snap *rt.FrameSnapshot, rect geom.RectF, sv *svgNodeState) {
	if sv == nil || sv.doc == nil {
		return
	}
	v.prepareCanvas(snap).DrawSVG(sv.doc, rect, svg.DrawOptions{
		CurrentColor:  sv.opts.CurrentColor.Premul(),
		OverrideColor: sv.opts.Tint.Premul(),
		HasOverride:   sv.opts.Tint.A > 0,
		Dark:          sv.opts.Dark,
		Fit:           sv.opts.Fit,
	})
}
