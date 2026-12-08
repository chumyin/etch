package icon

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type compiledCurve struct {
	shape   scene.CurveShapeGPU
	segs    []scene.CurveSegGPU
	bands   []scene.CurveBandGPU
	indices []uint32
}

func (c compiledCurve) valid() bool { return len(c.segs) > 0 }

func compileCurveCmds(cmds []svg.PathCmd) compiledCurve {
	if len(cmds) == 0 {
		return compiledCurve{}
	}
	ct := scene.NewCurveTable()
	id, _, ok := ct.Intern(0, true, func(b *scene.CurveBuilder) {
		svg.FeedCurveBuilder(cmds, b)
	})
	if !ok || id == 0 {
		return compiledCurve{}
	}
	shapes := ct.Shapes()
	if int(id) >= len(shapes) {
		return compiledCurve{}
	}
	return compiledCurve{
		shape:   shapes[id],
		segs:    append([]scene.CurveSegGPU(nil), ct.Segs()...),
		bands:   append([]scene.CurveBandGPU(nil), ct.Bands()...),
		indices: append([]uint32(nil), ct.Indices()...),
	}
}

func appendCurveToScene(sc *scene.GPUScene, cc compiledCurve) (uint32, bool) {
	if sc == nil || !cc.valid() {
		return 0, false
	}
	if len(sc.CurveShapes) == 0 {
		sc.CurveShapes = append(sc.CurveShapes, scene.CurveShapeGPU{})
	}
	if len(sc.CurveShapes) >= math.MaxUint16 {
		return 0, false
	}
	shapeID := uint32(len(sc.CurveShapes))
	baseSeg := uint32(len(sc.CurveSegs))
	baseBand := uint32(len(sc.CurveBands))
	baseIdx := uint32(len(sc.CurveIndices))

	sc.CurveSegs = append(sc.CurveSegs, cc.segs...)
	for _, idx := range cc.indices {
		sc.CurveIndices = append(sc.CurveIndices, baseSeg+idx)
	}
	for _, b := range cc.bands {
		sc.CurveBands = append(sc.CurveBands, scene.CurveBandGPU{
			Start: baseIdx + b.Start,
			Count: b.Count,
		})
	}
	sh := cc.shape
	sh.HBandStart += baseBand
	sh.VBandStart += baseBand
	sh.SegStart = baseSeg
	sc.CurveShapes = append(sc.CurveShapes, sh)
	return shapeID, true
}

func emitCompiledCurve(enc *rt.Encoder, cc compiledCurve, flags scene.ItemFlags, col [4]float32) {
	snap := enc.Snapshot()
	if snap == nil {
		return
	}
	shapeID, ok := appendCurveToScene(&snap.Scene, cc)
	if !ok {
		return
	}
	bb := cc.shape.BBox
	enc.EmitItem(
		scene.KindCurve,
		0,
		0,
		scene.PackXFFlags(enc.CurrentTransform(), flags),
		[4]float32{bb[0], bb[1], bb[2] - bb[0], bb[3] - bb[1]},
		col,
		[4]float32{math.Float32frombits(shapeID), 0, 0, 0},
		0,
		bb,
		scene.BucketUnified,
	)
}

func pushComposedTransform2D(enc *rt.Encoder, local scene.Transform2D) {
	snap := enc.Snapshot()
	curIdx := enc.CurrentTransform()
	if snap == nil || curIdx == 0 || int(curIdx) >= len(snap.Scene.Transforms) {
		enc.PushTransform2D(local, false)
		return
	}
	cur := snap.Scene.Transforms[curIdx]
	if cur.IsPersp == 0 && cur.H[2][0] == 0 && cur.H[2][1] == 0 && cur.H[2][3] == 1 {
		parent := scene.Transform2D{cur.H[0][0], cur.H[1][0], cur.H[0][1], cur.H[1][1], cur.H[0][3], cur.H[1][3]}
		enc.PushTransform2D(scene.MulTransform(parent, local), false)
		return
	}
	a, b, c, d, tx, ty := local[0], local[1], local[2], local[3], local[4], local[5]
	for row := range 3 {
		h0, h1, h3 := cur.H[row][0], cur.H[row][1], cur.H[row][3]
		cur.H[row][0] = h0*a + h1*b
		cur.H[row][1] = h0*c + h1*d
		cur.H[row][3] = h0*tx + h1*ty + h3
	}
	if invLocal, ok := scene.InvertTransform(local); ok {
		ia, ib, ic, id, itx, ity := invLocal[0], invLocal[1], invLocal[2], invLocal[3], invLocal[4], invLocal[5]
		var inv [3][4]float32
		for col := range 4 {
			x, y, z := cur.InvH[0][col], cur.InvH[1][col], cur.InvH[2][col]
			inv[0][col] = ia*x + ic*y + itx*z
			inv[1][col] = ib*x + id*y + ity*z
			inv[2][col] = z
		}
		cur.InvH = inv
	} else {
		cur.InvH = [3][4]float32{}
	}
	sx := float32(math.Hypot(float64(a), float64(b)))
	sy := float32(math.Hypot(float64(c), float64(d)))
	if ms := max(sx, sy); ms > 1e-6 {
		cur.InvScaleMax /= ms
	}
	cur.IsAxisAligned = 0
	enc.PushTransformGPU(cur)
}

// Path describes one vector subpath sequence and its fill/stroke styling.
type Path struct {
	Cmds        []svg.PathCmd
	Fill        bool
	Stroke      bool
	FillRule    svg.FillRule
	StrokeWidth float32

	compiledFill   compiledCurve
	compiledStroke compiledCurve
	compiledWidth  float32
}

// Def defines a reusable multi-path vector icon in viewBox coordinates.
type Def struct {
	Name          string
	ViewBoxW      float32
	ViewBoxH      float32
	DefaultStroke float32
	Paths         []Path
}

// StrokeDef constructs a stroked icon Def over a square viewBox from SVG path strings.
func StrokeDef(name string, viewBox, strokeW float32, d ...string) Def {
	paths := make([]Path, len(d))
	for i, s := range d {
		paths[i] = Path{
			Cmds:   MustParsePath(s),
			Stroke: true,
		}
	}
	return CompileDef(Def{
		Name:          name,
		ViewBoxW:      viewBox,
		ViewBoxH:      viewBox,
		DefaultStroke: strokeW,
		Paths:         paths,
	})
}

// FillDef constructs a non-zero filled icon Def over a square viewBox from SVG path strings.
func FillDef(name string, viewBox float32, d ...string) Def {
	paths := make([]Path, len(d))
	for i, s := range d {
		paths[i] = Path{
			Cmds:     MustParsePath(s),
			Fill:     true,
			FillRule: svg.FillNonZero,
		}
	}
	return CompileDef(Def{
		Name:     name,
		ViewBoxW: viewBox,
		ViewBoxH: viewBox,
		Paths:    paths,
	})
}

// CompileDef returns a copy of def with pre-compiled GPU curve shapes for O(1)
// emission on every frame.
func CompileDef(def Def) Def {
	if len(def.Paths) == 0 {
		return def
	}
	cp := make([]Path, len(def.Paths))
	copy(cp, def.Paths)
	defStroke := def.DefaultStroke
	if defStroke <= 0 {
		defStroke = 1.75
	}
	for i := range cp {
		pt := &cp[i]
		if len(pt.Cmds) == 0 {
			continue
		}
		if pt.Fill && !pt.compiledFill.valid() {
			pt.compiledFill = compileCurveCmds(pt.Cmds)
		}
		if pt.Stroke || !pt.Fill {
			sw := pt.StrokeWidth
			if sw <= 0 {
				sw = defStroke
			}
			if !pt.compiledStroke.valid() || pt.compiledWidth != sw {
				exp := svg.ExpandStroke(pt.Cmds, svg.StrokeStyle{
					Width:      sw,
					MiterLimit: 4,
					Cap:        svg.CapRound,
					Join:       svg.JoinRound,
				})
				pt.compiledStroke = compileCurveCmds(exp)
				pt.compiledWidth = sw
			}
		}
	}
	def.Paths = cp
	return def
}

// IconOpts configures rendering and accessibility metadata for Icon.
type IconOpts struct {
	Size        float32
	Color       ui.Color
	StrokeWidth float32
	Label       string
	TestID      string
}

// Icon renders a GPU-native vector icon scaled uniformly to fit its bounds.
// Size defaults to 16, Color defaults to opaque white when alpha <= 0, and
// StrokeWidth defaults to def.DefaultStroke (or 1.75).
func Icon(c *ui.Ctx, def Def, opts ...IconOpts) ui.Handle {
	var o IconOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	vbW := def.ViewBoxW
	if vbW <= 0 {
		vbW = 24
	}
	vbH := def.ViewBoxH
	if vbH <= 0 {
		vbH = 24
	}
	strokeW := o.StrokeWidth
	if strokeW <= 0 {
		strokeW = def.DefaultStroke
	}
	if strokeW <= 0 {
		strokeW = 1.75
	}
	color := o.Color
	if color.A <= 0 {
		color = ui.RGBA(1, 1, 1, 1)
	}
	col := color.Premul()

	h := ui.Box(c).Size(ui.Px(sz), ui.Px(sz))
	if o.Label != "" || o.TestID != "" {
		h = h.Access(ui.Access{
			Role:   input.RoleImage,
			Label:  o.Label,
			TestID: o.TestID,
		})
	}

	return h.Draw(func(enc *rt.Encoder, bounds geom.RectF) {
		bw := float32(bounds.W)
		bh := float32(bounds.H)
		if enc == nil || bw <= 0 || bh <= 0 || len(def.Paths) == 0 {
			return
		}
		s := min(bw/vbW, bh/vbH)
		if s <= 0 {
			return
		}
		ox := (bw - vbW*s) * 0.5
		oy := (bh - vbH*s) * 0.5
		local := scene.Transform2D{s, 0, 0, s, float32(bounds.X) + ox, float32(bounds.Y) + oy}
		pushComposedTransform2D(enc, local)
		defer enc.PopTransform()

		for i := range def.Paths {
			pt := &def.Paths[i]
			if len(pt.Cmds) == 0 {
				continue
			}
			if pt.Fill {
				cc := pt.compiledFill
				if !cc.valid() {
					cc = compileCurveCmds(pt.Cmds)
				}
				var flags scene.ItemFlags
				if pt.FillRule == svg.FillEvenOdd {
					flags |= scene.FlagCurveEvenOdd
				}
				emitCompiledCurve(enc, cc, flags, col)
			}
			if pt.Stroke || !pt.Fill {
				sw := pt.StrokeWidth
				if sw <= 0 {
					sw = strokeW
				}
				cc := pt.compiledStroke
				if !cc.valid() || pt.compiledWidth != sw {
					exp := svg.ExpandStroke(pt.Cmds, svg.StrokeStyle{
						Width:      sw,
						MiterLimit: 4,
						Cap:        svg.CapRound,
						Join:       svg.JoinRound,
					})
					cc = compileCurveCmds(exp)
				}
				emitCompiledCurve(enc, cc, 0, col)
			}
		}
	})
}

// ImageOpts configures sizing, rounded corners, UV crop, tint, and accessibility
// metadata for Image.
type ImageOpts struct {
	Size   float32
	W      float32
	H      float32
	Tint   ui.Color
	Radius float32
	UV     geom.RectF
	Label  string
	TestID string
}

// Image renders a retained GPU image into a box node using rt.Encoder.
func Image(c *ui.Ctx, img gpu.ImageHandle, opts ...ImageOpts) ui.Handle {
	var o ImageOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	w, h := o.W, o.H
	if w <= 0 {
		w = sz
	}
	if h <= 0 {
		h = sz
	}

	uv := o.UV
	if uv.W <= 0 || uv.H <= 0 {
		uv = geom.RectF{X: 0, Y: 0, W: 1, H: 1}
	}

	tintColor := o.Tint
	if tintColor.A <= 0 {
		tintColor = ui.RGBA(1, 1, 1, 1)
	}
	tint := tintColor.Premul()

	handle := ui.Box(c).Size(ui.Px(w), ui.Px(h))
	if o.Label != "" || o.TestID != "" {
		handle = handle.Access(ui.Access{
			Role:   input.RoleImage,
			Label:  o.Label,
			TestID: o.TestID,
		})
	}

	return handle.Draw(func(enc *rt.Encoder, bounds geom.RectF) {
		if enc == nil || img.ID == 0 || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		enc.EmitItem(
			scene.KindImage,
			scene.ParamID(img.ID),
			0,
			scene.PackXFFlags(enc.CurrentTransform(), 0),
			[4]float32{float32(bounds.X), float32(bounds.Y), float32(bounds.W), float32(bounds.H)},
			tint,
			[4]float32{float32(uv.X), float32(uv.Y), float32(uv.W), float32(uv.H)},
			o.Radius,
			[4]float32{float32(bounds.X), float32(bounds.Y), float32(bounds.X + bounds.W), float32(bounds.Y + bounds.H)},
			scene.BucketUnified,
		)
	})
}

// SVG renders a compiled *svg.Doc inside UI layout using native GPU curves.
func SVG(c *ui.Ctx, doc *svg.Doc, opts ...ui.SVGOpts) ui.Handle {
	return ui.SVG(c, doc, opts...)
}

// IconFromSVG renders a compiled *svg.Doc as a monochrome square icon tinted with Color.
func IconFromSVG(c *ui.Ctx, doc *svg.Doc, opts ...IconOpts) ui.Handle {
	var o IconOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	col := o.Color
	if col.A <= 0 {
		col = ui.RGBA(1, 1, 1, 1)
	}
	return ui.SVG(c, doc, ui.SVGOpts{
		Width:        sz,
		Height:       sz,
		CurrentColor: col,
		Tint:         col,
		Fit:          svg.FitContain,
		Alt:          o.Label,
		TestID:       o.TestID,
	})
}
