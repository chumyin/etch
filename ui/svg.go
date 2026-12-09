package ui

import (
	"math"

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
		if v.svgs == nil {
			v.svgs = make(map[NodeID]*svgNodeState, 8)
		}
		v.svgs[handle.id] = &svgNodeState{doc: doc, opts: o}
		v.markNodeDirty(handle.id, nodeDirtySubtreeEmit)
	}
	return handle
}

type svgEmitSink struct {
	v      *View
	enc    *rt.Encoder
	snap   *rt.FrameSnapshot
	xfStk  []svgXFFrame
	curMat scene.Transform2D
	opStk  []float32
	curOp  float32
}

type svgXFFrame struct {
	mat   scene.Transform2D
	xfIdx uint16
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

func (s *svgEmitSink) PushTransform(m scene.Transform2D) {
	s.xfStk = append(s.xfStk, svgXFFrame{mat: s.curMat, xfIdx: s.enc.CurrentTransform()})
	s.curMat = mulTransform2D(s.curMat, m)
	s.enc.PushTransform2D(s.curMat, false)
}

func (s *svgEmitSink) PopTransform() {
	if n := len(s.xfStk); n > 0 {
		s.curMat = s.xfStk[n-1].mat
		s.xfStk = s.xfStk[:n-1]
	}
	s.enc.PopTransform()
}

func (s *svgEmitSink) PushClipRect(r geom.RectF, radii [4]float32) {
	var fl uint32
	if radii != ([4]float32{}) && radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
		fl = uint32(scene.ClipFlagUniform)
	}
	s.enc.PushClipRect([4]float32{float32(r.X), float32(r.Y), float32(r.W), float32(r.H)}, radii, fl)
}

func (s *svgEmitSink) PopClip() { s.enc.PopClip() }

func (s *svgEmitSink) PushOpacity(opacity float32) {
	s.opStk = append(s.opStk, s.curOp)
	s.curOp *= opacity
}

func (s *svgEmitSink) PopOpacity() {
	if n := len(s.opStk); n > 0 {
		s.curOp = s.opStk[n-1]
		s.opStk = s.opStk[:n-1]
	}
}

func (s *svgEmitSink) emitCurve(p svg.Path, rule svg.FillRule, paint svg.Paint) {
	if p.Empty() {
		return
	}
	if s.v.svgCurveTbl == nil {
		s.v.svgCurveTbl = scene.NewCurveTable()
	}
	shapeID, bbox, ok := s.v.svgCurveTbl.Intern(p.Hash, true, p.BuildCurve)
	if !ok || shapeID == 0 {
		return
	}
	var fl scene.ItemFlags
	if rule == svg.FillEvenOdd {
		fl |= scene.FlagCurveEvenOdd
	}
	xfFl := scene.PackXFFlags(s.enc.CurrentTransform(), fl)
	g4 := [4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]}
	switch paint.Kind {
	case svg.PaintLinearGradient, svg.PaintRadialGradient:
		s.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 1, Bounds: geom.RectF{X: float64(g4[0]), Y: float64(g4[1]), W: float64(g4[2]), H: float64(g4[3])}})
		s.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpMaskBegin, Mask: scene.MaskAlpha, Opacity: 1, Bounds: geom.RectF{X: float64(g4[0]), Y: float64(g4[1]), W: float64(g4[2]), H: float64(g4[3])}})
		h := s.enc.EmitItem(scene.KindCurve, 0, 0, xfFl, g4, [4]float32{1, 1, 1, 1}, [4]float32{math.Float32frombits(uint32(shapeID))}, 0, bbox, scene.BucketUnified)
		s.v.svgItemSlots = append(s.v.svgItemSlots, h.Slot)
		s.enc.PopLayer()
		br := svgPaintToBrush(paint, g4, s.curOp)
		s.v.emitBrushRect(s.snap, geom.RectF{X: float64(g4[0]), Y: float64(g4[1]), W: float64(g4[2]), H: float64(g4[3])}, [4]float32{}, br)
		s.enc.PopLayer()
	default:
		col := paint.Color
		for i := range 4 {
			col[i] *= s.curOp
		}
		h := s.enc.EmitItem(scene.KindCurve, 0, 0, xfFl, g4, col, [4]float32{math.Float32frombits(uint32(shapeID))}, 0, bbox, scene.BucketUnified)
		s.v.svgItemSlots = append(s.v.svgItemSlots, h.Slot)
	}
}

func svgPaintToBrush(paint svg.Paint, g4 [4]float32, curOp float32) Brush {
	stops := make([]GradientStop, paint.StopCount())
	for i := range stops {
		st := paint.StopAt(i)
		stops[i] = ColorStop(st.Offset, PremulRGBA(st.Color[0]*curOp, st.Color[1]*curOp, st.Color[2]*curOp, st.Color[3]*curOp))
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

func (s *svgEmitSink) FillPath(path svg.Path, rule svg.FillRule, paint svg.Paint) {
	s.emitCurve(path, rule, paint)
}

func (s *svgEmitSink) StrokePath(path svg.Path, stroke svg.StrokeStyle, paint svg.Paint) {
	cmds := svg.ExpandStroke(path.Cmds, stroke)
	if len(cmds) > 0 {
		s.emitCurve(svg.Path{Cmds: cmds}, svg.FillNonZero, paint)
	}
}

func (s *svgEmitSink) DrawText(x, y float32, layout *text.Layout, paint svg.Paint) {
	if layout == nil {
		return
	}
	col := paint.Color
	for i := range 4 {
		col[i] *= s.curOp
	}
	s.v.emitShapedTextLayout(s.snap, nil, layout, x, y, col, false, geom.RectF{})
}

func (v *View) emitSVGNode(snap *rt.FrameSnapshot, rect geom.RectF, sv *svgNodeState) {
	if sv == nil || sv.doc == nil {
		return
	}
	var shaper svg.TextShaper
	if v.textSys != nil {
		shaper = svg.NewTextSystemShaper(v.textSys)
	}
	baseMat := scene.IdentityTransform()
	if curXF := v.enc.CurrentTransform(); curXF != 0 && int(curXF) < len(snap.Scene.Transforms) {
		h := snap.Scene.Transforms[curXF].H
		baseMat = scene.Transform2D{h[0][0], h[1][0], h[0][1], h[1][1], h[0][3], h[1][3]}
	}
	sink := svgEmitSink{
		v: v, enc: v.enc, snap: snap,
		curMat: baseMat, curOp: 1,
	}
	sv.doc.Emit(&sink, rect, svg.DrawOptions{
		CurrentColor:  sv.opts.CurrentColor.Premul(),
		OverrideColor: sv.opts.Tint.Premul(),
		HasOverride:   sv.opts.Tint.A > 0,
		Dark:          sv.opts.Dark,
		Fit:           sv.opts.Fit,
		TextShaper:    shaper,
	})
}
