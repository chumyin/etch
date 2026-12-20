package svg

import (
	"slices"

	"ekesti.dev/etch/gfx/geom"
)

// DocPaint configures fill or stroke paint when constructing a *Doc programmatically.
// All explicit colors are premultiplied RGBA.
type DocPaint struct {
	// Color is premultiplied RGBA when CurrentColor is false.
	Color [4]float32
	// CurrentColor resolves to DrawOptions.CurrentColor at emit time.
	CurrentColor bool
	// Opacity multiplies the paint alpha in [0, 1]. Zero defaults to 1 (fully opaque)
	// unless HasOpacity is true, so DocPaint{CurrentColor: true} works naturally.
	Opacity    float32
	HasOpacity bool
}

// CurrentColorPaint returns a DocPaint that resolves to DrawOptions.CurrentColor at full opacity.
func CurrentColorPaint() DocPaint {
	return DocPaint{CurrentColor: true, Opacity: 1, HasOpacity: true}
}

// CurrentColorPaintAlpha returns a currentColor DocPaint multiplied by alpha in [0, 1].
func CurrentColorPaintAlpha(alpha float32) DocPaint {
	return DocPaint{CurrentColor: true, Opacity: clampUnit(alpha), HasOpacity: true}
}

// SolidPaint returns a DocPaint with a premultiplied RGBA color at full opacity.
func SolidPaint(premulRGBA [4]float32) DocPaint {
	return DocPaint{Color: premulRGBA, Opacity: 1, HasOpacity: true}
}

// DocOp describes a single programmatic drawing operation for NewDoc / NewDocWith.
type DocOp struct {
	Kind       OpKind
	Path       Path
	FillRule   FillRule
	Stroke     StrokeStyle
	NonScaling bool
	Paint      DocPaint
	Transform  geom.Transform2D
	Rect       geom.RectF
	Radii      [4]float32
	Opacity    float32
}

// FillOp constructs a programmatic filled-path operation.
func FillOp(path Path, paint DocPaint, rule ...FillRule) DocOp {
	fr := FillNonZero
	if len(rule) > 0 {
		fr = rule[0]
	}
	return DocOp{
		Kind:     OpFillPath,
		Path:     path,
		FillRule: fr,
		Paint:    paint,
	}
}

// StrokeOp constructs a programmatic stroked-path operation.
func StrokeOp(path Path, style StrokeStyle, paint DocPaint) DocOp {
	return DocOp{
		Kind:   OpStrokePath,
		Path:   path,
		Stroke: style,
		Paint:  paint,
	}
}

// TransformOp constructs an OpPushTransform operation (pair with PopTransformOp).
func TransformOp(m geom.Transform2D) DocOp {
	return DocOp{Kind: OpPushTransform, Transform: m}
}

// PopTransformOp constructs an OpPopTransform operation.
func PopTransformOp() DocOp {
	return DocOp{Kind: OpPopTransform}
}

// OpacityOp constructs an OpPushOpacity operation (pair with PopOpacityOp).
func OpacityOp(opacity float32) DocOp {
	return DocOp{Kind: OpPushOpacity, Opacity: opacity}
}

// PopOpacityOp constructs an OpPopOpacity operation.
func PopOpacityOp() DocOp {
	return DocOp{Kind: OpPopOpacity}
}

// ClipRectOp constructs an OpPushClip operation (pair with PopClipOp).
func ClipRectOp(rect geom.RectF, radii ...[4]float32) DocOp {
	var r [4]float32
	if len(radii) > 0 {
		r = radii[0]
	}
	return DocOp{Kind: OpPushClip, Rect: rect, Radii: r}
}

// PopClipOp constructs an OpPopClip operation.
func PopClipOp() DocOp {
	return DocOp{Kind: OpPopClip}
}

// DocConfig configures explicit viewBox, dimensions, aspect ratio, and optional
// dark-mode operations for NewDocWith.
type DocConfig struct {
	// ViewBox specifies the SVG coordinate space; defaults to (0, 0, Width, Height) when W<=0 || H<=0.
	ViewBox geom.RectF
	// Width and Height specify the intrinsic document size; default to ViewBox.W/H when <= 0.
	Width  float32
	Height float32
	// Align controls aspect-preserving alignment (zero value is AlignXMidYMid).
	Align Align
	// MeetOrSlice controls contain vs cover fitting (zero value is AspectMeet).
	MeetOrSlice MeetOrSlice
	// DarkOps optionally specifies the @media (prefers-color-scheme: dark) operation list.
	DarkOps []DocOp
}

// NewDoc compiles a programmatic *Doc with viewBox (0, 0, w, h) and intrinsic size (w, h),
// zero XML parsing, and default AlignXMidYMid + AspectMeet aspect preservation.
func NewDoc(w, h float32, ops ...DocOp) *Doc {
	doc := &Doc{
		w:           w,
		h:           h,
		align:       AlignXMidYMid,
		meetOrSlice: AspectMeet,
	}
	if w > 0 && h > 0 {
		doc.viewBox = geom.RectF{W: float64(w), H: float64(h)}
		doc.hasViewBox = true
	}
	doc.ops, doc.pathCount, doc.usesCurrentColor = compileDocOps(ops)
	return doc
}

// NewDocWith compiles a programmatic *Doc with explicit viewBox, alignment, and optional dark ops.
func NewDocWith(cfg DocConfig, ops ...DocOp) *Doc {
	vb := cfg.ViewBox
	w, h := cfg.Width, cfg.Height
	if vb.W <= 0 || vb.H <= 0 {
		if w > 0 && h > 0 {
			vb = geom.RectF{W: float64(w), H: float64(h)}
		} else {
			vb = geom.RectF{}
		}
	}
	if w <= 0 && vb.W > 0 {
		w = float32(vb.W)
	}
	if h <= 0 && vb.H > 0 {
		h = float32(vb.H)
	}

	doc := &Doc{
		viewBox:     vb,
		w:           w,
		h:           h,
		align:       cfg.Align,
		meetOrSlice: cfg.MeetOrSlice,
		hasViewBox:  vb.W > 0 && vb.H > 0,
	}
	doc.ops, doc.pathCount, doc.usesCurrentColor = compileDocOps(ops)
	if len(cfg.DarkOps) > 0 {
		var darkCurrent bool
		doc.darkOps, _, darkCurrent = compileDocOps(cfg.DarkOps)
		doc.usesCurrentColor = doc.usesCurrentColor || darkCurrent
	}
	return doc
}

func compileDocOps(in []DocOp) (out []drawOp, pathCount int, usesCurrent bool) {
	if len(in) == 0 {
		return nil, 0, false
	}
	out = make([]drawOp, 0, len(in))
	for i := range in {
		op := &in[i]
		switch op.Kind {
		case OpFillPath:
			if op.Path.Empty() {
				continue
			}
			cp, cur := compileDocPaint(op.Paint)
			if !cp.hasColor {
				continue
			}
			usesCurrent = usesCurrent || cur
			out = append(out, drawOp{
				kind:     opFillPath,
				path:     op.Path,
				fillRule: op.FillRule,
				paint:    cp,
			})
			pathCount++

		case OpStrokePath:
			if op.Path.Empty() || op.Stroke.Width < 0 {
				continue
			}
			cp, cur := compileDocPaint(op.Paint)
			if !cp.hasColor {
				continue
			}
			usesCurrent = usesCurrent || cur
			st := op.Stroke
			if st.MiterLimit < 1 {
				st.MiterLimit = 4
			}
			if len(st.DashArray) > 0 {
				st.DashArray = slices.Clone(st.DashArray)
			}
			out = append(out, drawOp{
				kind:       opStrokePath,
				path:       op.Path,
				stroke:     st,
				nonScaling: op.NonScaling,
				paint:      cp,
			})
			pathCount++

		case OpPushTransform:
			out = append(out, drawOp{kind: opPushTransform, mat: op.Transform})
		case OpPopTransform:
			out = append(out, drawOp{kind: opPopTransform})
		case OpPushClip:
			if op.Radii != ([4]float32{}) {
				out = append(out, drawOp{kind: opPushClipRounded, rect: op.Rect, radii: op.Radii})
			} else {
				out = append(out, drawOp{kind: opPushClipRect, rect: op.Rect})
			}
		case OpPopClip:
			out = append(out, drawOp{kind: opPopClip})
		case OpPushOpacity:
			out = append(out, drawOp{kind: opPushOpacity, opacity: clampUnit(op.Opacity)})
		case OpPopOpacity:
			out = append(out, drawOp{kind: opPopOpacity})
		}
	}
	return out, pathCount, usesCurrent
}

func compileDocPaint(p DocPaint) (cp compiledPaint, usesCurrent bool) {
	op := float32(1)
	if p.HasOpacity {
		op = clampUnit(p.Opacity)
	} else if p.Opacity > 0 {
		op = clampUnit(p.Opacity)
	}
	if op <= 0 {
		return compiledPaint{}, false
	}
	if p.CurrentColor {
		return compiledPaint{
			hasColor:  true,
			isCurrent: true,
			color:     [4]float32{0, 0, 0, op},
		}, true
	}
	col := mulPremulAlpha(p.Color, op)
	if col == ([4]float32{}) {
		return compiledPaint{}, false
	}
	return compiledPaint{
		hasColor: true,
		color:    col,
	}, false
}
