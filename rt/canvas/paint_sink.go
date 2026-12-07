package canvas

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
)

// CanvasSink adapts Tier-0 gfx/paint.Sink calls directly onto a retained
// rt/canvas.Canvas with zero steady-frame heap allocations.
type CanvasSink struct {
	canvas         *Canvas
	pathBuilder    paint.PathBuilder
	pathScratch    []paint.PathCmd
	stopScratch    []scene.GradientStopGPU
	spanScratch    []text.ColorSpan
	baseLayer      scene.LayerID
	clipCacheLayer scene.LayerID
	clipCacheRect  geom.RectF
	clipCacheRadii [4]float32
	hasClipCache   bool
	overlay        bool
}

var (
	_ paint.Sink                = (*CanvasSink)(nil)
	_ paint.ExternalTextureSink = (*CanvasSink)(nil)
	_ paint.CustomMaterialSink  = (*CanvasSink)(nil)
)

// NewCanvasSink constructs a reusable CanvasSink targeting c.
func NewCanvasSink(c *Canvas) *CanvasSink {
	var baseLayer scene.LayerID
	if c != nil {
		baseLayer = c.layer
	}
	return &CanvasSink{canvas: c, baseLayer: baseLayer}
}

// Reset binds s to c and resets staging primitives cleanly without shrinking scratch buffers.
func (s *CanvasSink) Reset(c *Canvas, overlay bool) {
	if s == nil {
		return
	}
	s.canvas = c
	s.overlay = overlay
	s.hasClipCache = false
	s.clipCacheLayer = 0
	s.pathBuilder.Reset()
	s.pathScratch = s.pathScratch[:0]
	if c != nil {
		if overlay {
			s.baseLayer = c.effectiveOverLayer()
		} else {
			s.baseLayer = c.layer
		}
		c.BeginBrushPass(overlay)
		c.ResetPrimitives()
	} else {
		s.baseLayer = 0
	}
}

// Commit commits the staged primitives to either base (overlay == false) or over (overlay == true).
func (s *CanvasSink) Commit() {
	if s == nil || s.canvas == nil {
		return
	}
	if s.overlay {
		s.canvas.CommitOver()
	} else {
		s.canvas.CommitBase()
	}
}

func (s *CanvasSink) ready() bool {
	return s != nil && s.canvas != nil && s.canvas.Scene() != nil
}

// layerForClip returns the scene.LayerID to emit a primitive with worldBounds onto,
// culling primitives completely outside st.Clip and lazily acquiring/reusing a child
// GPU clip layer only when the primitive straddles st.Clip.Rect or intersects rounded
// clip corners.
func (s *CanvasSink) layerForClip(st *paint.DrawState, worldBounds geom.RectF) (scene.LayerID, bool) {
	if !st.Clip.HasClip {
		return s.baseLayer, false
	}
	cr := st.Clip.Rect
	if cr.W <= 0 || cr.H <= 0 || rectsDisjoint(worldBounds, cr) {
		return 0, true
	}
	radii := st.Clip.Radii
	if radii == ([4]float32{}) {
		if rectContains(cr, worldBounds) {
			return s.baseLayer, false
		}
	} else if rectInsideRoundedClip(cr, radii, worldBounds) {
		return s.baseLayer, false
	}
	if s.hasClipCache && s.clipCacheRect == cr && s.clipCacheRadii == radii {
		return s.clipCacheLayer, false
	}
	id, ok := s.canvas.AllocOrReuseClipLayer(s.baseLayer, cr, radii)
	if !ok {
		return s.baseLayer, false
	}
	s.hasClipCache = true
	s.clipCacheRect = cr
	s.clipCacheRadii = radii
	s.clipCacheLayer = id
	return id, false
}

func (s *CanvasSink) FillRect(st *paint.DrawState, r geom.RectF, radii [4]float32, color paint.Color) {
	if !s.ready() {
		return
	}
	eff := color.MulAlpha(st.Opacity)
	if eff.A <= 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	rgba := eff.PremulRGBA8()
	if paint.IsAxisAlignedMat2D(st.Transform) {
		tr := paint.TransformRectF(st.Transform, r)
		rad := scaleRadii(radii, st.Transform)
		layer := s.baseLayer
		if st.Clip.HasClip {
			if st.Clip.Radii == ([4]float32{}) && rad == ([4]float32{}) {
				tr = intersectRectF(tr, st.Clip.Rect)
				if tr.W <= 0 || tr.H <= 0 {
					return
				}
			} else {
				var culled bool
				layer, culled = s.layerForClip(st, tr)
				if culled {
					return
				}
			}
		}
		s.canvas.AddPrimitive(scene.InlineRectPrimitive(
			layer,
			float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H),
			rad, 0, rgba,
		))
		return
	}

	s.pathBuilder.Reset()
	s.pathBuilder.RoundedRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), radii)
	s.emitPath(st, s.pathBuilder.Commands(), 0, false, paint.FillNonZero, 0, rgba, 0)
}

func (s *CanvasSink) Border(st *paint.DrawState, r geom.RectF, style paint.BorderStyle) {
	if !s.ready() {
		return
	}
	eff := style.Color.MulAlpha(st.Opacity)
	if eff.A <= 0 || style.Width <= 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	rgba := eff.PremulRGBA8()

	if paint.IsAxisAlignedMat2D(st.Transform) && style.SubStyle == scene.BorderSolid &&
		style.Radii == ([4]float32{}) {
		tr := paint.TransformRectF(st.Transform, r)
		scaleW := min(st.Transform[0], st.Transform[3])
		if scaleW <= 0 {
			scaleW = 1
		}
		bw := min(style.Width*scaleW, float32(min(tr.W, tr.H))*0.5)
		if bw <= 0 {
			return
		}
		x0, y0 := float32(tr.X), float32(tr.Y)
		w, h := float32(tr.W), float32(tr.H)
		s.emitClippedRect(st, x0, y0, w, bw, rgba)
		if h > bw {
			s.emitClippedRect(st, x0, y0+h-bw, w, bw, rgba)
		}
		midH := h - 2*bw
		if midH > 0 {
			s.emitClippedRect(st, x0, y0+bw, bw, midH, rgba)
			if w > bw {
				s.emitClippedRect(st, x0+w-bw, y0+bw, bw, midH, rgba)
			}
		}
		return
	}

	// If stroke fills or exceeds the entire box width/height, fill the rounded box solidly.
	if style.Width >= float32(min(r.W, r.H)) {
		s.FillRect(st, r, style.Radii, style.Color)
		return
	}

	half := style.Width * 0.5
	iw := float32(r.W) - style.Width
	ih := float32(r.H) - style.Width
	var ir [4]float32
	for i := range 4 {
		ir[i] = max(style.Radii[i]-half, 0)
	}
	s.pathBuilder.Reset()
	s.pathBuilder.RoundedRect(float32(r.X)+half, float32(r.Y)+half, iw, ih, ir)
	s.emitPath(st, s.pathBuilder.Commands(), 0, true, paint.FillEvenOdd, style.Width, rgba, 0)
}

func (s *CanvasSink) emitClippedRect(st *paint.DrawState, x, y, w, h float32, rgba uint32) {
	r := geom.RectF{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}
	layer := s.baseLayer
	if st.Clip.HasClip {
		if st.Clip.Radii == ([4]float32{}) {
			r = intersectRectF(r, st.Clip.Rect)
			if r.W <= 0 || r.H <= 0 {
				return
			}
		} else {
			var culled bool
			layer, culled = s.layerForClip(st, r)
			if culled {
				return
			}
		}
	}
	s.canvas.AddPrimitive(scene.InlineRectPrimitive(
		layer,
		float32(r.X), float32(r.Y), float32(r.W), float32(r.H),
		[4]float32{}, 0, rgba,
	))
}

func (s *CanvasSink) Shadow(st *paint.DrawState, r geom.RectF, style paint.ShadowStyle) {
	if !s.ready() {
		return
	}
	eff := style.Color.MulAlpha(st.Opacity)
	if eff.A <= 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	if !paint.IsAxisAlignedMat2D(st.Transform) {
		s.pathBuilder.Reset()
		s.pathBuilder.RoundedRect(float32(r.X)+style.OffsetX, float32(r.Y)+style.OffsetY, float32(r.W), float32(r.H), style.Radii)
		s.emitPath(st, s.pathBuilder.Commands(), 0, false, paint.FillNonZero, 0, eff.PremulRGBA8(), 0)
		return
	}
	sx, sy := st.Transform[0], st.Transform[3]
	ms := min(sx, sy)
	tr := paint.TransformRectF(st.Transform, r)
	var shadowBounds geom.RectF
	if style.Inset {
		shadowBounds = tr
	} else {
		pad := float64(3*style.Blur*ms + max(style.Spread*ms, 0))
		shadowBounds = expandRect(geom.RectF{
			X: tr.X + float64(style.OffsetX*sx),
			Y: tr.Y + float64(style.OffsetY*sy),
			W: tr.W,
			H: tr.H,
		}, pad)
	}
	layer, culled := s.layerForClip(st, shadowBounds)
	if culled {
		return
	}
	rad := scaleRadii(style.Radii, st.Transform)
	rgba := eff.PremulRGBA8()
	var pr scene.Primitive
	if style.Inset {
		pr = scene.InsetShadowPrimitive(
			layer,
			float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H),
			rad, style.Blur*ms, style.Spread*ms, style.OffsetX*sx, style.OffsetY*sy,
			0, 0,
		).WithInlineColor(rgba)
	} else {
		pr = scene.ShadowPrimitive(
			layer,
			float32(tr.X)+style.OffsetX*sx, float32(tr.Y)+style.OffsetY*sy, float32(tr.W), float32(tr.H),
			rad, style.Blur*ms, style.Spread*ms, 0,
		).WithInlineColor(rgba)
	}
	s.canvas.AddPrimitive(pr)
}

func (s *CanvasSink) FillPath(st *paint.DrawState, cmds []paint.PathCmd, rule paint.FillRule, color paint.Color) {
	if !s.ready() || len(cmds) == 0 {
		return
	}
	eff := color.MulAlpha(st.Opacity)
	if eff.A <= 0 {
		return
	}
	s.emitPath(st, cmds, 0, false, rule, 0, eff.PremulRGBA8(), 0)
}

func (s *CanvasSink) StrokePath(st *paint.DrawState, cmds []paint.PathCmd, width float32, color paint.Color) {
	if !s.ready() || len(cmds) == 0 || width <= 0 {
		return
	}
	eff := color.MulAlpha(st.Opacity)
	if eff.A <= 0 {
		return
	}
	s.emitPath(st, cmds, 0, true, paint.FillEvenOdd, width, eff.PremulRGBA8(), 0)
}

func (s *CanvasSink) FillPathBrush(st *paint.DrawState, cmds []paint.PathCmd, hash uint64, rule paint.FillRule, brush paint.Brush) {
	if !s.ready() || len(cmds) == 0 {
		return
	}
	if brush.Kind == paint.BrushSolid {
		eff := brush.Color.MulAlpha(st.Opacity)
		if eff.A <= 0 {
			return
		}
		s.emitPath(st, cmds, hash, false, rule, 0, eff.PremulRGBA8(), 0)
		return
	}
	brushID, fallbackRGBA, ok := s.resolveBrush(st, brush)
	if !ok {
		return
	}
	s.emitPath(st, cmds, hash, false, rule, 0, fallbackRGBA, brushID)
}

func (s *CanvasSink) StrokePathBrush(st *paint.DrawState, cmds []paint.PathCmd, hash uint64, width float32, brush paint.Brush) {
	if !s.ready() || len(cmds) == 0 || width <= 0 {
		return
	}
	if brush.Kind == paint.BrushSolid {
		eff := brush.Color.MulAlpha(st.Opacity)
		if eff.A <= 0 {
			return
		}
		s.emitPath(st, cmds, hash, true, paint.FillEvenOdd, width, eff.PremulRGBA8(), 0)
		return
	}
	brushID, fallbackRGBA, ok := s.resolveBrush(st, brush)
	if !ok {
		return
	}
	s.emitPath(st, cmds, hash, true, paint.FillEvenOdd, width, fallbackRGBA, brushID)
}

func (s *CanvasSink) resolveBrush(st *paint.DrawState, brush paint.Brush) (scene.BrushID, uint32, bool) {
	if len(brush.Stops) == 0 {
		return 0, 0, false
	}
	if len(brush.Stops) == 1 {
		eff := brush.Stops[0].Color.MulAlpha(st.Opacity)
		if eff.A <= 0 {
			return 0, 0, false
		}
		return 0, eff.PremulRGBA8(), true
	}

	var flags uint32
	switch brush.Spread {
	case paint.SpreadRepeat:
		flags |= scene.BrushSpreadRepeat
	case paint.SpreadReflect:
		flags |= scene.BrushSpreadReflect
	default:
		flags |= scene.BrushSpreadClamp
	}
	switch brush.Interp {
	case paint.InterpLinearRGB:
		flags |= scene.BrushFlagInterpLinear
	case paint.InterpOKLab:
		flags |= scene.BrushFlagInterpOKLab
	}

	totalMat := st.Transform
	if brush.Transform != (paint.Mat2D{}) {
		totalMat = paint.MulMat2D(st.Transform, brush.Transform)
	}

	var bgpu scene.BrushGPU
	bgpu.Flags = flags
	switch brush.Kind {
	case paint.BrushLinear:
		bgpu.Kind = scene.BrushLinearGradient
		dx := brush.P1.X - brush.P0.X
		dy := brush.P1.Y - brush.P0.Y
		d2 := dx*dx + dy*dy
		q0x, q0y := paint.ApplyMat2D(totalMat, brush.P0.X, brush.P0.Y)
		q1x, q1y := q0x+dx, q0y+dy
		if d2 > 1e-10 {
			lin := scene.Transform2D{totalMat[0], totalMat[1], totalMat[2], totalMat[3], 0, 0}
			if inv, ok := scene.InvertTransform(lin); ok {
				nx := (inv[0]*dx + inv[1]*dy) / d2
				ny := (inv[2]*dx + inv[3]*dy) / d2
				n2 := nx*nx + ny*ny
				if n2 > 1e-12 {
					q1x = q0x + nx/n2
					q1y = q0y + ny/n2
				}
			} else {
				q1x, q1y = paint.ApplyMat2D(totalMat, brush.P1.X, brush.P1.Y)
			}
		}
		bgpu.P0 = [2]float32{q0x, q0y}
		bgpu.P1 = [2]float32{q1x, q1y}
	case paint.BrushRadial:
		bgpu.Kind = scene.BrushRadialGradient
		cx, cy := paint.ApplyMat2D(totalMat, brush.Center.X, brush.Center.Y)
		sx, sy, avgScale := gpu.TransformScale(scene.Transform2D(totalMat))
		if avgScale <= 0 {
			avgScale = max(sx, sy)
		}
		if avgScale <= 0 {
			avgScale = 1
		}
		bgpu.P0 = [2]float32{cx, cy}
		bgpu.P1 = [2]float32{brush.InnerRadius * avgScale, brush.Radius * avgScale}
	default:
		eff := brush.Color.MulAlpha(st.Opacity)
		if eff.A <= 0 {
			return 0, 0, false
		}
		return 0, eff.PremulRGBA8(), true
	}

	var stackStops [16]scene.GradientStopGPU
	var stops []scene.GradientStopGPU
	if len(brush.Stops) <= len(stackStops) {
		stops = stackStops[:len(brush.Stops)]
	} else {
		if cap(s.stopScratch) < len(brush.Stops) {
			s.stopScratch = make([]scene.GradientStopGPU, len(brush.Stops))
		}
		stops = s.stopScratch[:len(brush.Stops)]
	}
	anyAlpha := false
	for i, gs := range brush.Stops {
		eff := gs.Color.MulAlpha(st.Opacity)
		if eff.A > 0 {
			anyAlpha = true
		}
		stops[i] = scene.GradientStopGPU{
			Color:  eff.PremulArray(),
			Offset: gs.Offset,
		}
	}
	if !anyAlpha {
		return 0, 0, false
	}

	useMulti := len(stops) > 2 ||
		stops[0].Offset >= stops[1].Offset ||
		(brush.Spread != paint.SpreadPad && (stops[0].Offset > 0 || stops[1].Offset < 1))

	bgpu.Color0 = stops[0].Color
	bgpu.Color1 = stops[len(stops)-1].Color
	bgpu.Stops = [2]float32{stops[0].Offset, stops[len(stops)-1].Offset}
	if useMulti {
		bgpu.Stops = [2]float32{0, 1}
	}

	var passStops []scene.GradientStopGPU
	if useMulti {
		passStops = stops
	}
	id, ok := s.canvas.AllocOrReuseBrush(bgpu, passStops)
	fallback := brush.Stops[0].Color.MulAlpha(st.Opacity).PremulRGBA8()
	if !ok {
		return 0, fallback, true
	}
	return id, fallback, true
}

func (s *CanvasSink) emitAtlasPath(layer scene.LayerID, cmds []paint.PathCmd, isStroke bool, rule paint.FillRule, width, ox, oy float32, rgba uint32) {
	if s.canvas.paths == nil {
		return
	}
	scale := float32(1)
	if s.canvas.surf != nil && s.canvas.surf.Scale() > 0 {
		scale = s.canvas.surf.Scale()
	}
	if isStroke {
		s.canvas.prims = s.canvas.paths.EmitStroke(s.canvas.prims, layer, cmds, width, scale, ox, oy, 0, rgba)
	} else {
		s.canvas.prims = s.canvas.paths.EmitFill(s.canvas.prims, layer, cmds, rule, scale, ox, oy, 0, rgba)
	}
}

func (s *CanvasSink) emitPath(st *paint.DrawState, cmds []paint.PathCmd, hash uint64, isStroke bool, rule paint.FillRule, width float32, rgba uint32, brushID scene.BrushID) {
	if s.emitCurvePath(st, cmds, hash, isStroke, rule, width, rgba, brushID) {
		return
	}
	if paint.IsTranslationMat2D(st.Transform) {
		ox, oy := st.Transform[4], st.Transform[5]
		layer := s.baseLayer
		if st.Clip.HasClip {
			bb, ok := pathBounds(cmds, ox, oy, width*0.5+1)
			if !ok {
				return
			}
			var culled bool
			layer, culled = s.layerForClip(st, bb)
			if culled {
				return
			}
		}
		s.emitAtlasPath(layer, cmds, isStroke, rule, width, ox, oy, rgba)
		return
	}
	linear := st.Transform
	ox, oy := linear[4], linear[5]
	linear[4], linear[5] = 0, 0
	tCmds := s.transformPath(cmds, linear)
	strokeScale := float32(1)
	if isStroke {
		_, _, strokeScale = gpu.TransformScale(scene.Transform2D(st.Transform))
		if strokeScale <= 0 {
			strokeScale = 1
		}
	}
	layer := s.baseLayer
	if st.Clip.HasClip {
		bb, ok := pathBounds(tCmds, ox, oy, width*strokeScale*0.5+1)
		if !ok {
			return
		}
		var culled bool
		layer, culled = s.layerForClip(st, bb)
		if culled {
			return
		}
	}
	s.emitAtlasPath(layer, tCmds, isStroke, rule, width*strokeScale, ox, oy, rgba)
}

func (s *CanvasSink) emitCurvePath(st *paint.DrawState, cmds []paint.PathCmd, ck uint64, isStroke bool, rule paint.FillRule, width float32, rgba uint32, brushID scene.BrushID) bool {
	curves := s.canvas.Scene().Curves()
	if curves == nil {
		return false
	}
	t := scene.Transform2D(st.Transform)
	lin := scene.Transform2D{t[0], t[1], t[2], t[3], 0, 0}
	linInv, okInv := scene.InvertTransform(lin)
	if !okInv {
		return false
	}
	autoClose := !isStroke
	if ck == 0 {
		ck = paint.HashPathCmds(cmds)
	}
	shapeID, bbox, ok := curves.Lookup(ck, autoClose)
	if !ok {
		shapeID, bbox, ok = curves.Intern(ck, autoClose, func(b *scene.CurveBuilder) {
			buildCurveFromPathCmds(b, cmds)
		})
		if !ok {
			return false
		}
	}
	var halfStroke float32
	if isStroke {
		halfStroke = width * 0.5
	}
	if !isStroke && (bbox[2] <= bbox[0] || bbox[3] <= bbox[1]) {
		return true
	}
	shapeRect := geom.RectF{
		X: float64(bbox[0] - halfStroke),
		Y: float64(bbox[1] - halfStroke),
		W: float64(bbox[2] - bbox[0] + 2*halfStroke),
		H: float64(bbox[3] - bbox[1] + 2*halfStroke),
	}
	layerRect := scene.TransformRect(t, shapeRect)
	if layerRect.W <= 0 || layerRect.H <= 0 {
		return true
	}
	layer, culled := s.layerForClip(st, expandRect(layerRect, 2))
	if culled {
		return true
	}
	sx, sy, avgScale := gpu.TransformScale(t)
	if avgScale <= 0 {
		avgScale = max(sx, sy)
	}
	if avgScale <= 0 {
		avgScale = 1
	}
	mode := scene.CurveFillNonZero
	if isStroke {
		mode = scene.CurveStroke
	} else if rule == paint.FillEvenOdd {
		mode = scene.CurveFillEvenOdd
	}
	var flags scene.PrimitiveFlags
	if brushID != 0 {
		flags |= scene.PrimFlagGradient
	}
	pr := scene.CurvePrimitive(
		layer,
		shapeID,
		mode,
		[4]float32{float32(layerRect.X), float32(layerRect.Y), float32(layerRect.W), float32(layerRect.H)},
		[4]float32{linInv[0], linInv[1], linInv[2], linInv[3]},
		t[4], t[5], halfStroke, avgScale,
		flags, 0, rgba,
	)
	if brushID != 0 {
		pr.ExtraParamID = scene.ParamID(brushID)
	}
	s.canvas.AddPrimitive(pr)
	return true
}

func buildCurveFromPathCmds(b *scene.CurveBuilder, cmds []paint.PathCmd) {
	for i := range cmds {
		c := cmds[i]
		switch c.Op {
		case paint.PathMove:
			b.MoveTo(c.X0, c.Y0)
		case paint.PathLine:
			b.LineTo(c.X0, c.Y0)
		case paint.PathQuad:
			b.QuadTo(c.X0, c.Y0, c.X1, c.Y1)
		case paint.PathCubic:
			b.CubicTo(c.X0, c.Y0, c.X1, c.Y1, c.X2, c.Y2)
		case paint.PathClose:
			b.Close()
		}
	}
}

func pathBounds(cmds []paint.PathCmd, ox, oy, pad float32) (geom.RectF, bool) {
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for i := range cmds {
		c := cmds[i]
		switch c.Op {
		case paint.PathMove, paint.PathLine:
			minX, maxX = min(minX, c.X0), max(maxX, c.X0)
			minY, maxY = min(minY, c.Y0), max(maxY, c.Y0)
		case paint.PathQuad:
			minX, maxX = min(minX, min(c.X0, c.X1)), max(maxX, max(c.X0, c.X1))
			minY, maxY = min(minY, min(c.Y0, c.Y1)), max(maxY, max(c.Y0, c.Y1))
		case paint.PathCubic:
			minX, maxX = min(minX, min(c.X0, min(c.X1, c.X2))), max(maxX, max(c.X0, max(c.X1, c.X2)))
			minY, maxY = min(minY, min(c.Y0, min(c.Y1, c.Y2))), max(maxY, max(c.Y0, max(c.Y1, c.Y2)))
		}
	}
	if minX > maxX || minY > maxY {
		return geom.RectF{}, false
	}
	return geom.RectF{
		X: float64(minX + ox - pad),
		Y: float64(minY + oy - pad),
		W: float64(maxX - minX + 2*pad),
		H: float64(maxY - minY + 2*pad),
	}, true
}

func (s *CanvasSink) transformPath(cmds []paint.PathCmd, m paint.Mat2D) []paint.PathCmd {
	s.pathScratch = s.pathScratch[:0]
	for i := range cmds {
		c := cmds[i]
		switch c.Op {
		case paint.PathMove, paint.PathLine:
			c.X0, c.Y0 = paint.ApplyMat2D(m, c.X0, c.Y0)
		case paint.PathQuad:
			c.X0, c.Y0 = paint.ApplyMat2D(m, c.X0, c.Y0)
			c.X1, c.Y1 = paint.ApplyMat2D(m, c.X1, c.Y1)
		case paint.PathCubic:
			c.X0, c.Y0 = paint.ApplyMat2D(m, c.X0, c.Y0)
			c.X1, c.Y1 = paint.ApplyMat2D(m, c.X1, c.Y1)
			c.X2, c.Y2 = paint.ApplyMat2D(m, c.X2, c.Y2)
		}
		s.pathScratch = append(s.pathScratch, c)
	}
	return s.pathScratch
}

func (s *CanvasSink) Image(st *paint.DrawState, r geom.RectF, radii [4]float32, img gpu.ImageHandle, uv geom.RectF, tint paint.Color) {
	s.emitImage(st, r, radii, img.ID, scene.ImageSourceCache, uv, tint, false)
}

func (s *CanvasSink) ExternalTexture(st *paint.DrawState, r geom.RectF, radii [4]float32, tex gpu.TextureHandle, uv geom.RectF, tint paint.Color, filterNearest bool) {
	if !tex.Valid() {
		return
	}
	s.emitImage(st, r, radii, tex.ID, scene.ImageSourceExternal, uv, tint, filterNearest)
}

func (s *CanvasSink) CustomMaterial(st *paint.DrawState, r geom.RectF, params paint.CustomMaterialParams) {
	if !s.ready() || !params.Material.Valid() || r.W <= 0 || r.H <= 0 {
		return
	}
	tint := params.Tint
	if tint == (paint.Color{}) {
		tint = paint.White
	}
	eff := tint.MulAlpha(st.Opacity)
	if eff.A <= 0 {
		return
	}
	tr := paint.TransformRectF(st.Transform, r)
	layer, culled := s.layerForClip(st, tr)
	if culled {
		return
	}
	rad := scaleRadii(params.Radii, st.Transform)
	var flags scene.PrimitiveFlags
	if params.FilterNearest {
		flags |= scene.PrimFlagFilterNearest
	}
	var pid scene.ParamID
	if params.U1 != ([4]float32{}) || params.U2 != ([4]float32{}) {
		if id, ok := s.canvas.AllocOrReuseParam(scene.ParamEntry{
			Color:   params.U1,
			Scalars: params.U2,
		}); ok {
			pid = id
		}
	}
	var pr scene.Primitive
	needMulti := params.Tex1.Valid() || params.Tex2.Valid() || params.Tex3.Valid() || params.BackdropBlur > 0
	if needMulti {
		bind := scene.CustomTexBinding{
			Tex:          [4]uint16{params.Tex0.ID, params.Tex1.ID, params.Tex2.ID, params.Tex3.ID},
			BackdropBlur: max(params.BackdropBlur, 0),
		}
		if params.BackdropBlur > 0 {
			bind.Flags |= scene.CustomBindBackdrop
		}
		if bid, ok := s.canvas.AllocOrReuseCustomBinding(bind); ok {
			pr = scene.CustomPrimitiveMultiTex(
				layer, params.Material.ID,
				float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H),
				rad, params.U0, pid, bid, eff.PremulRGBA8(), flags,
			)
		} else {
			pr = scene.CustomPrimitive(
				layer, params.Material.ID,
				float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H),
				rad, params.U0, pid, params.Tex0.ID, eff.PremulRGBA8(), flags,
			)
		}
	} else {
		pr = scene.CustomPrimitive(
			layer, params.Material.ID,
			float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H),
			rad, params.U0, pid, params.Tex0.ID, eff.PremulRGBA8(), flags,
		)
	}
	s.canvas.AddPrimitive(pr)
}

func (s *CanvasSink) emitImage(st *paint.DrawState, r geom.RectF, radii [4]float32, texID uint16, srcKind scene.AtlasKind, uv geom.RectF, tint paint.Color, filterNearest bool) {
	if !s.ready() || texID == 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	eff := tint.MulAlpha(st.Opacity)
	if eff.A <= 0 {
		return
	}
	tr := paint.TransformRectF(st.Transform, r)
	layer, culled := s.layerForClip(st, tr)
	if culled {
		return
	}
	rad := scaleRadii(radii, st.Transform)
	flags := scene.PrimFlagInlineColor
	if uv.W > 0 && uv.H > 0 && uv.X >= 0 && uv.Y >= 0 && uv.X+uv.W <= 1.0001 && uv.Y+uv.H <= 1.0001 {
		flags |= scene.PrimFlagNormalizedUV
	}
	if filterNearest {
		flags |= scene.PrimFlagFilterNearest
	}
	var pr scene.Primitive
	if srcKind == scene.ImageSourceExternal {
		pr = scene.ExternalImagePrimitiveRounded(
			layer, texID,
			float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H),
			float32(uv.X), float32(uv.Y), float32(uv.W), float32(uv.H),
			rad, 0, flags,
		).WithInlineColor(eff.PremulRGBA8())
	} else {
		pr = scene.ImagePrimitiveRounded(
			layer, texID,
			float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H),
			float32(uv.X), float32(uv.Y), float32(uv.W), float32(uv.H),
			rad, 0, flags,
		).WithInlineColor(eff.PremulRGBA8())
	}
	s.canvas.AddPrimitive(pr)
}

func (s *CanvasSink) Text(st *paint.DrawState, pos paint.PtF, layout *text.Layout, color paint.Color) {
	s.emitText(st, pos, layout, color, nil)
}

func (s *CanvasSink) TextColored(st *paint.DrawState, pos paint.PtF, layout *text.Layout, color paint.Color, spans []paint.TextColorSpan) {
	s.emitText(st, pos, layout, color, spans)
}

func (s *CanvasSink) emitText(st *paint.DrawState, pos paint.PtF, layout *text.Layout, color paint.Color, spans []paint.TextColorSpan) {
	if !s.ready() || layout == nil || len(layout.Lines) == 0 {
		return
	}
	rt := s.canvas.surf.Runtime()
	if rt == nil || rt.Text == nil {
		return
	}
	eff := color.MulAlpha(st.Opacity)
	if eff.A <= 0 && len(spans) == 0 {
		return
	}
	ox, oy := paint.ApplyMat2D(st.Transform, pos.X, pos.Y)
	if st.Clip.HasClip && (st.Clip.Rect.W <= 0 || st.Clip.Rect.H <= 0) {
		return
	}
	scale := s.canvas.surf.Scale()
	if scale <= 0 {
		scale = 1
	}
	rgba := eff.PremulRGBA8()
	sys := rt.Text
	opaque := eff.A >= 1
	var resolved []text.ColorSpan
	if len(spans) > 0 {
		s.spanScratch = s.spanScratch[:0]
		for _, sp := range spans {
			sc := sp.Color.MulAlpha(st.Opacity)
			if sc.A < 1 {
				opaque = false
			}
			s.spanScratch = append(s.spanScratch, text.ColorSpan{
				Start:      sp.Start,
				End:        sp.End,
				InlineRGBA: sc.PremulRGBA8(),
			})
		}
		resolved = s.spanScratch
	}
	start := len(s.canvas.prims)
	for li := range layout.Lines {
		line := &layout.Lines[li]
		if st.Clip.HasClip {
			pad := float64(max(line.Height*0.5, 8))
			ly0 := float64(oy+line.Y) - pad
			ly1 := float64(oy+line.Y+line.Height) + pad
			lx0 := float64(ox+line.X) - pad
			lx1 := float64(ox+line.X+line.Width) + pad
			if ly1 <= st.Clip.Rect.Y || ly0 >= st.Clip.Rect.Y+st.Clip.Rect.H ||
				lx1 <= st.Clip.Rect.X || lx0 >= st.Clip.Rect.X+st.Clip.Rect.W {
				continue
			}
		}
		s.canvas.prims = sys.AppendLinePrimitivesSpanned(
			s.canvas.prims, layout, li, s.baseLayer, 0, rgba, resolved, scale, text.Shade(0), opaque,
		)
	}
	if len(s.canvas.prims) == start {
		return
	}
	if ox != 0 || oy != 0 {
		for i := start; i < len(s.canvas.prims); i++ {
			s.canvas.prims[i].Bounds[0] += ox
			s.canvas.prims[i].Bounds[1] += oy
		}
	}
	if st.SubpixelText {
		for i := start; i < len(s.canvas.prims); i++ {
			s.canvas.prims[i].Flags &^= scene.PrimFlagSnapText
		}
	}
	if st.Clip.HasClip {
		cr := st.Clip.Rect
		out := start
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		for i := start; i < len(s.canvas.prims); i++ {
			b := s.canvas.prims[i].Bounds
			x0, y0 := float64(b[0]), float64(b[1])
			x1, y1 := x0+float64(b[2]), y0+float64(b[3])
			if x1 <= cr.X-1 || x0 >= cr.X+cr.W+1 || y1 <= cr.Y-1 || y0 >= cr.Y+cr.H+1 {
				continue
			}
			if out != i {
				s.canvas.prims[out] = s.canvas.prims[i]
			}
			out++
			minX = min(minX, x0)
			minY = min(minY, y0)
			maxX = max(maxX, x1)
			maxY = max(maxY, y1)
		}
		s.canvas.prims = s.canvas.prims[:out]
		if out == start {
			return
		}
		glyphBounds := geom.RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
		layer, culled := s.layerForClip(st, expandRect(glyphBounds, 1))
		if culled {
			s.canvas.prims = s.canvas.prims[:start]
			return
		}
		if layer != s.baseLayer {
			for i := start; i < out; i++ {
				s.canvas.prims[i].LayerID = layer
			}
		}
	}
}

func (s *CanvasSink) OverlayFill(st *paint.DrawState, r geom.RectF, radii [4]float32, color paint.Color) {
	s.FillRect(st, r, radii, color)
}

func scaleRadii(radii [4]float32, m paint.Mat2D) [4]float32 {
	if radii == ([4]float32{}) || paint.IsTranslationMat2D(m) {
		return radii
	}
	s := min(m[0], m[3])
	if s <= 0 || s == 1 {
		return radii
	}
	return [4]float32{radii[0] * s, radii[1] * s, radii[2] * s, radii[3] * s}
}

func intersectRectF(a, b geom.RectF) geom.RectF {
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func rectsDisjoint(a, b geom.RectF) bool {
	return a.W <= 0 || a.H <= 0 || b.W <= 0 || b.H <= 0 ||
		a.X+a.W <= b.X || b.X+b.W <= a.X || a.Y+a.H <= b.Y || b.Y+b.H <= a.Y
}

func rectContains(outer, inner geom.RectF) bool {
	return inner.X >= outer.X &&
		inner.Y >= outer.Y &&
		inner.X+inner.W <= outer.X+outer.W &&
		inner.Y+inner.H <= outer.Y+outer.H
}

func rectInsideRoundedClip(clip geom.RectF, radii [4]float32, b geom.RectF) bool {
	if !rectContains(clip, b) {
		return false
	}
	if r := float64(radii[0]); r > 0 && b.X < clip.X+r && b.Y < clip.Y+r {
		return false
	}
	if r := float64(radii[1]); r > 0 && b.X+b.W > clip.X+clip.W-r && b.Y < clip.Y+r {
		return false
	}
	if r := float64(radii[2]); r > 0 && b.X+b.W > clip.X+clip.W-r && b.Y+b.H > clip.Y+clip.H-r {
		return false
	}
	if r := float64(radii[3]); r > 0 && b.X < clip.X+r && b.Y+b.H > clip.Y+clip.H-r {
		return false
	}
	return true
}

func expandRect(r geom.RectF, pad float64) geom.RectF {
	if pad <= 0 {
		return r
	}
	return geom.RectF{X: r.X - pad, Y: r.Y - pad, W: r.W + 2*pad, H: r.H + 2*pad}
}
