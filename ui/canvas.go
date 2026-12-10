package ui

import (
	"math"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
)

// TextColorSpan overrides the text foreground color for rune offsets [Start, End).
type TextColorSpan struct {
	Start int
	End   int
	Color Color
}

type canvasXFFrame struct {
	mat scene.Transform2D
}

// Canvas is the retained scene-graph drawing context passed to Handle.Draw and Handle.DrawOver callbacks.
type Canvas struct {
	v     *View
	enc   *rt.Encoder
	snap  *rt.FrameSnapshot
	now   time.Duration
	curXF scene.Transform2D
	curOp float32
	xfStk []canvasXFFrame
	opStk []float32
}

func (v *View) prepareCanvas(snap *rt.FrameSnapshot) *Canvas {
	if v.drawCanvas == nil {
		v.drawCanvas = &Canvas{v: v, curOp: 1}
	}
	c := v.drawCanvas
	c.v = v
	c.enc = v.enc
	c.snap = snap
	c.now = v.Now()
	c.curOp = 1
	c.xfStk = c.xfStk[:0]
	c.opStk = c.opStk[:0]
	c.curXF = scene.IdentityTransform()
	if curIdx := v.enc.CurrentTransform(); curIdx != 0 && snap != nil && int(curIdx) < len(snap.Scene.Transforms) {
		h := snap.Scene.Transforms[curIdx].H
		c.curXF = scene.Transform2D{h[0][0], h[1][0], h[0][1], h[1][1], h[0][3], h[1][3]}
	}
	return c
}

// Now returns the current view frame clock duration.
func (c *Canvas) Now() time.Duration {
	if c == nil {
		return 0
	}
	if c.now != 0 {
		return c.now
	}
	if c.v != nil {
		return c.v.Now()
	}
	return 0
}

// Encoder returns the underlying L1 encoder for low-level item or parameter emission.
func (c *Canvas) Encoder() *rt.Encoder {
	if c == nil {
		return nil
	}
	return c.enc
}

// Scale returns the active device pixel scale factor (>= 1).
func (c *Canvas) Scale() float32 {
	if c != nil && c.snap != nil && c.snap.Scene.Scale > 0 {
		return c.snap.Scene.Scale
	}
	if c != nil && c.v != nil && c.v.surf != nil && c.v.surf.Scale() > 0 {
		return c.v.surf.Scale()
	}
	return 1
}

// Resources returns the L0 GPU image, texture, and material registries bound to the active surface.
func (c *Canvas) Resources() gpu.Resources {
	if c != nil && c.v != nil && c.v.surf != nil {
		return c.v.surf.Resources()
	}
	return gpu.Resources{}
}

// CurveTable returns the shared GPU quadratic Bezier curve table for custom path interning.
func (c *Canvas) CurveTable() *scene.CurveTable {
	if c == nil || c.v == nil {
		return nil
	}
	if c.v.svgCurveTbl == nil {
		c.v.svgCurveTbl = scene.NewCurveTable()
	}
	return c.v.svgCurveTbl
}

// PushTranslate pushes a 2D translation transform onto the canvas stack.
func (c *Canvas) PushTranslate(dx, dy float32) {
	c.PushTransform(scene.Transform2D{1, 0, 0, 1, dx, dy})
}

// PushScale pushes a 2D scale transform onto the canvas stack.
func (c *Canvas) PushScale(sx, sy float32) {
	c.PushTransform(scene.Transform2D{sx, 0, 0, sy, 0, 0})
}

// PushTransform composes and pushes an affine 2D transform onto the canvas stack.
func (c *Canvas) PushTransform(m scene.Transform2D) {
	if c == nil || c.enc == nil {
		return
	}
	c.xfStk = append(c.xfStk, canvasXFFrame{mat: c.curXF})
	c.curXF = mulTransform2D(c.curXF, m)
	c.enc.PushTransform2D(c.curXF, false)
}

// PopTransform restores the previous transform pushed via PushTranslate/PushScale/PushTransform.
func (c *Canvas) PopTransform() {
	if c == nil || c.enc == nil {
		return
	}
	if n := len(c.xfStk); n > 0 {
		c.curXF = c.xfStk[n-1].mat
		c.xfStk = c.xfStk[:n-1]
	}
	c.enc.PopTransform()
}

// PushClip pushes an axis-aligned rectangular clip region.
func (c *Canvas) PushClip(r geom.RectF) {
	c.PushRoundedClip(r, [4]float32{})
}

// PushRoundedClip pushes a rectangular or rounded-corner clip region.
func (c *Canvas) PushRoundedClip(r geom.RectF, radii [4]float32) {
	if c == nil || c.enc == nil {
		return
	}
	var fl uint32
	if radii != ([4]float32{}) && radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
		fl = uint32(scene.ClipFlagUniform)
	}
	c.enc.PushClipRect([4]float32{float32(r.X), float32(r.Y), float32(r.W), float32(r.H)}, radii, fl)
}

// PopClip restores the previous clip region.
func (c *Canvas) PopClip() {
	if c == nil || c.enc == nil {
		return
	}
	c.enc.PopClip()
}

// PushOpacity multiplies subsequent Canvas draw operations by opacity [0, 1].
func (c *Canvas) PushOpacity(opacity float32) {
	if c == nil {
		return
	}
	c.opStk = append(c.opStk, c.curOp)
	c.curOp *= clamp01(opacity)
}

// PopOpacity restores the previous opacity multiplier.
func (c *Canvas) PopOpacity() {
	if c == nil {
		return
	}
	if n := len(c.opStk); n > 0 {
		c.curOp = c.opStk[n-1]
		c.opStk = c.opStk[:n-1]
	}
}

func (c *Canvas) premulColor(col Color) [4]float32 {
	p := col.Premul()
	if c.curOp < 1 {
		p[0] *= c.curOp
		p[1] *= c.curOp
		p[2] *= c.curOp
		p[3] *= c.curOp
	}
	return p
}

// FillRect fills an axis-aligned rectangle with a solid color.
func (c *Canvas) FillRect(r geom.RectF, col Color) {
	c.FillRoundedRect(r, [4]float32{}, col)
}

// FillRoundedRect fills a rectangle with per-corner radii [TL, TR, BR, BL].
func (c *Canvas) FillRoundedRect(r geom.RectF, radii [4]float32, col Color) {
	if c == nil || c.enc == nil || r.W <= 0 || r.H <= 0 || c.curOp <= 0 {
		return
	}
	p := c.premulColor(col)
	if p[3] <= 0 {
		return
	}
	c.enc.FillRect(r, radii, p, 0, scene.KindRect, scene.BucketUnified)
}

// FillBrush fills a rounded rectangle with a linear, radial, or conic Brush.
func (c *Canvas) FillBrush(r geom.RectF, radii [4]float32, br Brush) {
	if c == nil || c.v == nil || c.snap == nil || c.enc == nil || r.W <= 0 || r.H <= 0 || !br.Active() || c.curOp <= 0 {
		return
	}
	c.v.emitBrushRectOpacity(c.snap, r, radii, br, c.curOp)
}

// Border strokes the inner perimeter of a rectangle with per-corner radii and uniform width.
func (c *Canvas) Border(r geom.RectF, radii [4]float32, width float32, col Color) {
	if c == nil || c.enc == nil || r.W <= 0 || r.H <= 0 || width <= 0 || c.curOp <= 0 {
		return
	}
	p := c.premulColor(col)
	if p[3] <= 0 {
		return
	}
	c.enc.FillRectBorder(r, radii, [4]float32{}, width, p, 0, scene.KindRect, scene.BucketUnified)
}

// Shadow renders an analytic drop or inset shadow for r with radii.
func (c *Canvas) Shadow(r geom.RectF, radii [4]float32, sh Shadow) {
	if c == nil || c.enc == nil || r.W <= 0 || r.H <= 0 || !sh.active() || c.curOp <= 0 {
		return
	}
	col := c.premulColor(sh.Color)
	if col[3] <= 0 {
		return
	}
	maxRad := max(max(radii[0], radii[1]), max(radii[2], radii[3]))
	pad := float32(math.Ceil(float64(max(sh.Spread, 0) + max(sh.Blur, 0)*2.5)))
	sx, sy := float32(r.X)+sh.OffsetX, float32(r.Y)+sh.OffsetY
	var fl scene.ItemFlags
	if sh.Inset {
		fl = scene.FlagInsetShadow
	}
	c.enc.EmitItem(scene.KindShadow, 0, 0, scene.PackXFFlags(c.enc.CurrentTransform(), fl),
		[4]float32{sx, sy, float32(r.W), float32(r.H)},
		col, [4]float32{sh.Blur, sh.Spread, maxRad, 0}, 0,
		[4]float32{sx - pad, sy - pad, sx + float32(r.W) + pad, sy + float32(r.H) + pad},
		scene.BucketUnified)
}

// Line draws an antialiased line segment from p0 to p1 with the given stroke width and color.
func (c *Canvas) Line(p0, p1 [2]float32, width float32, col Color) {
	if c == nil || c.enc == nil || width <= 0 || c.curOp <= 0 {
		return
	}
	p := c.premulColor(col)
	if p[3] <= 0 {
		return
	}
	dx, dy := p1[0]-p0[0], p1[1]-p0[1]
	if dx == 0 && dy == 0 {
		return
	}
	halfW := float64(width) * 0.5
	if dy == 0 {
		x0, x1 := float64(p0[0]), float64(p1[0])
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		c.enc.FillRect(geom.RectF{X: x0, Y: float64(p0[1]) - halfW, W: x1 - x0, H: float64(width)}, [4]float32{}, p, 0, scene.KindRect, scene.BucketUnified)
		return
	}
	if dx == 0 {
		y0, y1 := float64(p0[1]), float64(p1[1])
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		c.enc.FillRect(geom.RectF{X: float64(p0[0]) - halfW, Y: y0, W: float64(width), H: y1 - y0}, [4]float32{}, p, 0, scene.KindRect, scene.BucketUnified)
		return
	}
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	if dist <= 1e-5 {
		return
	}
	ux, uy := dx/dist, dy/dist
	c.PushTransform(scene.Transform2D{ux, uy, -uy, ux, p0[0], p0[1]})
	c.enc.FillRect(geom.RectF{X: 0, Y: -halfW, W: float64(dist), H: float64(width)}, [4]float32{}, p, 0, scene.KindRect, scene.BucketUnified)
	c.PopTransform()
}

// FillPath fills a GPU quadratic Bezier path with a solid color.
func (c *Canvas) FillPath(p svg.Path, rule svg.FillRule, col Color) {
	if c == nil || c.curOp <= 0 {
		return
	}
	colPrem := c.premulColor(col)
	if colPrem[3] <= 0 {
		return
	}
	c.emitCurveSolid(p, rule, colPrem)
}

// FillPathBrush fills a GPU quadratic Bezier path using a gradient Brush mask.
func (c *Canvas) FillPathBrush(p svg.Path, rule svg.FillRule, br Brush) {
	if c == nil || !br.Active() || c.curOp <= 0 {
		return
	}
	c.emitCurveBrush(p, rule, br)
}

// StrokePath expands and fills a stroked path using the GPU curve pipeline.
func (c *Canvas) StrokePath(p svg.Path, st svg.StrokeStyle, col Color) {
	if c == nil || c.curOp <= 0 || len(p.Cmds) == 0 {
		return
	}
	colPrem := c.premulColor(col)
	if colPrem[3] <= 0 {
		return
	}
	cmds := svg.ExpandStroke(p.Cmds, st)
	if len(cmds) > 0 {
		c.emitCurveSolid(svg.Path{Cmds: cmds}, svg.FillNonZero, colPrem)
	}
}

func (c *Canvas) internCurve(p svg.Path, rule svg.FillRule) (uint16, [4]float32, scene.ItemFlags, bool) {
	if c == nil || c.v == nil || c.enc == nil || p.Empty() {
		return 0, [4]float32{}, 0, false
	}
	tbl := c.CurveTable()
	shapeID, bbox, ok := tbl.Intern(p.Hash, true, p.BuildCurve)
	if !ok || shapeID == 0 {
		return 0, [4]float32{}, 0, false
	}
	var fl scene.ItemFlags
	if rule == svg.FillEvenOdd {
		fl |= scene.FlagCurveEvenOdd
	}
	return shapeID, bbox, fl, true
}

func (c *Canvas) emitCurveSolid(p svg.Path, rule svg.FillRule, premulCol [4]float32) {
	shapeID, bbox, fl, ok := c.internCurve(p, rule)
	if !ok {
		return
	}
	xfFl := scene.PackXFFlags(c.enc.CurrentTransform(), fl)
	g4 := [4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]}
	h := c.enc.EmitItem(scene.KindCurve, 0, 1, xfFl, g4, premulCol, [4]float32{math.Float32frombits(uint32(shapeID))}, 0, bbox, scene.BucketUnified)
	c.v.svgItemSlots = append(c.v.svgItemSlots, h.Slot)
}

func (c *Canvas) emitCurveBrush(p svg.Path, rule svg.FillRule, br Brush) {
	if c.snap == nil {
		return
	}
	shapeID, bbox, fl, ok := c.internCurve(p, rule)
	if !ok {
		return
	}
	xfFl := scene.PackXFFlags(c.enc.CurrentTransform(), fl)
	g4 := [4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]}
	bounds := geom.RectF{X: float64(g4[0]), Y: float64(g4[1]), W: float64(g4[2]), H: float64(g4[3])}
	c.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 1, Bounds: bounds})
	c.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpMaskBegin, Mask: scene.MaskAlpha, Opacity: 1, Bounds: bounds})
	h := c.enc.EmitItem(scene.KindCurve, 0, 1, xfFl, g4, [4]float32{1, 1, 1, 1}, [4]float32{math.Float32frombits(uint32(shapeID))}, 0, bbox, scene.BucketUnified)
	c.v.svgItemSlots = append(c.v.svgItemSlots, h.Slot)
	c.enc.PopLayer()
	c.v.emitBrushRectOpacity(c.snap, bounds, [4]float32{}, br, c.curOp)
	c.enc.PopLayer()
}

// DrawSVG renders doc directly into dst using this Canvas's curve, transform, clip, and opacity state.
func (c *Canvas) DrawSVG(doc *svg.Doc, dst geom.RectF, opts ...svg.DrawOptions) {
	if c == nil || c.v == nil || doc == nil || dst.W <= 0 || dst.H <= 0 || c.curOp <= 0 {
		return
	}
	var o svg.DrawOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.TextShaper == nil && c.v.textSys != nil {
		o.TextShaper = svg.NewTextSystemShaper(c.v.textSys)
	}
	sink := svgCanvasAdapter{c: c}
	doc.Emit(&sink, dst, o)
}

// DrawText renders a shaped text.Layout at origin (x, y) with solid color col.
func (c *Canvas) DrawText(x, y float32, layout *text.Layout, col Color) {
	if c == nil || c.v == nil || c.snap == nil || layout == nil || c.curOp <= 0 {
		return
	}
	p := c.premulColor(col)
	if p[3] <= 0 {
		return
	}
	c.v.emitShapedTextLayout(c.snap, layout, x, y, p, false, geom.RectF{})
}

// DrawTextColored renders a shaped text.Layout with per-rune foreground color spans.
func (c *Canvas) DrawTextColored(x, y float32, layout *text.Layout, defaultCol Color, spans []TextColorSpan) {
	if len(spans) == 0 {
		c.DrawText(x, y, layout, defaultCol)
		return
	}
	if c == nil || c.v == nil || c.snap == nil || c.enc == nil || c.v.textSys == nil || layout == nil || len(layout.Lines) == 0 || c.curOp <= 0 {
		return
	}
	scale := c.Scale()
	buf := c.v.glyphInputScratch[:0]
	hasRun := false
	var runCol [4]float32
	var runShade text.Shade

	monotonic := true
	for i := 1; i < len(spans); i++ {
		if spans[i].Start < spans[i-1].End {
			monotonic = false
			break
		}
	}
	spanCursor := 0

	c.v.textSys.Lock()
	for li := range layout.Lines {
		line := &layout.Lines[li]
		for gi := range line.Glyphs {
			g := line.Glyphs[gi]
			if g.Object || g.Font == nil {
				continue
			}
			cl := line.GlyphCluster(g)
			var gc Color
			if monotonic {
				gc = colorForRuneClusterMonotonic(cl, defaultCol, spans, &spanCursor)
			} else {
				gc = colorForRuneCluster(cl, defaultCol, spans)
			}
			prem := c.premulColor(gc)
			if prem[3] <= 0 {
				continue
			}
			if !hasRun {
				runCol, runShade, hasRun = prem, textShadeForColor(prem), true
			} else if prem != runCol {
				if len(buf) > 0 {
					c.enc.EmitGlyphRun(buf, x, y, runCol, 0, scene.BucketUnified)
					buf = buf[:0]
				}
				runCol, runShade = prem, textShadeForColor(prem)
			}
			buf = c.v.appendGlyphLocked(buf, line, g, x, y, 0, scale, runShade, uint32(li))
		}
	}
	c.v.textSys.Unlock()
	c.v.glyphInputScratch = buf
	if len(buf) > 0 {
		c.enc.EmitGlyphRun(buf, x, y, runCol, 0, scene.BucketUnified)
	}
}

func colorForRuneClusterMonotonic(cluster int, defaultCol Color, spans []TextColorSpan, cursor *int) Color {
	i := *cursor
	for i < len(spans) && cluster >= spans[i].End {
		i++
	}
	*cursor = i
	if i < len(spans) && cluster >= spans[i].Start && cluster < spans[i].End {
		return spans[i].Color
	}
	return defaultCol
}

func colorForRuneCluster(cluster int, defaultCol Color, spans []TextColorSpan) Color {
	for i := len(spans) - 1; i >= 0; i-- {
		if cluster >= spans[i].Start && cluster < spans[i].End {
			return spans[i].Color
		}
	}
	return defaultCol
}

// DrawImage draws an immutable GPU ImageHandle into dst using optional UV crop, tint, and corner radius.
func (c *Canvas) DrawImage(dst geom.RectF, img gpu.ImageHandle, uv geom.RectF, tint Color, radius float32) {
	if c == nil || c.enc == nil || img.ID == 0 || dst.W <= 0 || dst.H <= 0 || c.curOp <= 0 {
		return
	}
	if uv.W <= 0 || uv.H <= 0 {
		uv = geom.RectF{X: 0, Y: 0, W: 1, H: 1}
	}
	if tint == (Color{}) {
		tint = RGBA(1, 1, 1, 1)
	}
	col := c.premulColor(tint)
	if col[3] <= 0 {
		return
	}
	c.enc.EmitItem(
		scene.KindImage,
		scene.ParamID(img.ID),
		0,
		scene.PackXFFlags(c.enc.CurrentTransform(), 0),
		[4]float32{float32(dst.X), float32(dst.Y), float32(dst.W), float32(dst.H)},
		col,
		[4]float32{float32(uv.X), float32(uv.Y), float32(uv.W), float32(uv.H)},
		radius,
		[4]float32{float32(dst.X), float32(dst.Y), float32(dst.X + dst.W), float32(dst.Y + dst.H)},
		scene.BucketUnified,
	)
}

// DrawTexture draws a dynamic GPU TextureHandle (offscreen RT or video frame) into dst.
func (c *Canvas) DrawTexture(dst geom.RectF, tex gpu.TextureHandle, uv geom.RectF, tint Color, radius float32, filterNearest bool) {
	if c == nil || c.enc == nil || !tex.Valid() || dst.W <= 0 || dst.H <= 0 || c.curOp <= 0 {
		return
	}
	if uv.W <= 0 || uv.H <= 0 {
		uv = geom.RectF{X: 0, Y: 0, W: 1, H: 1}
	}
	if tint == (Color{}) {
		tint = RGBA(1, 1, 1, 1)
	}
	col := c.premulColor(tint)
	if col[3] <= 0 {
		return
	}
	flags := scene.FlagExternalTex
	if filterNearest {
		flags |= scene.FlagFilterNearest
	}
	c.enc.EmitItem(
		scene.KindImage,
		scene.ParamID(tex.ID),
		0,
		scene.PackXFFlags(c.enc.CurrentTransform(), flags),
		[4]float32{float32(dst.X), float32(dst.Y), float32(dst.W), float32(dst.H)},
		col,
		[4]float32{float32(uv.X), float32(uv.Y), float32(uv.W), float32(uv.H)},
		radius,
		[4]float32{float32(dst.X), float32(dst.Y), float32(dst.X + dst.W), float32(dst.Y + dst.H)},
		scene.BucketUnified,
	)
}
