package svg

import (
	"math"
	"sync"
	"sync/atomic"

	"ekesti.dev/etch/gfx/geom"
)

var emitOpFast atomic.Pointer[Op]

var emitOpPool = sync.Pool{
	New: func() any { return new(Op) },
}

func acquireEmitOp() *Op {
	if op := emitOpFast.Swap(nil); op != nil {
		return op
	}
	return emitOpPool.Get().(*Op)
}

func releaseEmitOp(op *Op) {
	*op = Op{}
	if !emitOpFast.CompareAndSwap(nil, op) {
		emitOpPool.Put(op)
	}
}

// FitTransform computes the 2D affine matrix that fits d's viewBox into bounds
// according to opts.Fit and opts.AlignX/AlignY.
func (d *Doc) FitTransform(bounds geom.RectF, opts DrawOptions) geom.Transform2D {
	if d == nil {
		return geom.Identity()
	}
	return fitTransform(d.viewBox, float64(d.w), float64(d.h), d.align, d.meetOrSlice, bounds, opts)
}

// Emit fits the compiled SVG into dst using opts and invokes fn for each operation
// with zero heap allocations on standard paths and gradients.
// The *Op passed to fn is reused across calls and must not be retained after fn returns.
func (d *Doc) Emit(dst geom.RectF, opts DrawOptions, fn func(op *Op)) {
	if d == nil || fn == nil || dst.W <= 0 || dst.H <= 0 {
		return
	}
	m := d.FitTransform(dst, opts)
	needsClip := opts.Fit == FitCover || d.meetOrSlice == AspectSlice
	out := acquireEmitOp()
	defer releaseEmitOp(out)
	if needsClip {
		*out = Op{Kind: OpPushClip, Rect: dst}
		fn(out)
	}
	d.emitWith(m, opts, out, fn)
	if needsClip {
		*out = Op{Kind: OpPopClip}
		fn(out)
	}
}

func fitTransform(vb geom.RectF, natW, natH float64, align Align, mos MeetOrSlice, bounds geom.RectF, o DrawOptions) geom.Transform2D {
	if vb.W <= 0 || vb.H <= 0 || bounds.W <= 0 || bounds.H <= 0 {
		return geom.Identity()
	}

	switch o.Fit {
	case FitFill:
		return ViewBoxTransform(vb, bounds, AlignNone, AspectMeet)
	case FitCover:
		if align == AlignNone {
			return ViewBoxTransform(vb, bounds, AlignNone, AspectSlice)
		}
		sx := float32(bounds.W / vb.W)
		sy := float32(bounds.H / vb.H)
		scale := max(sx, sy)
		ax, ay := alignFactors(align)
		if o.HasAlign {
			ax, ay = o.AlignX, o.AlignY
		}
		ox := float32(bounds.X) + (float32(bounds.W)-float32(vb.W)*scale)*ax - float32(vb.X)*scale
		oy := float32(bounds.Y) + (float32(bounds.H)-float32(vb.H)*scale)*ay - float32(vb.Y)*scale
		return geom.Transform2D{scale, 0, 0, scale, ox, oy}
	case FitNone:
		if natW <= 0 {
			natW = vb.W
		}
		if natH <= 0 {
			natH = vb.H
		}
		scale := float32(natW / vb.W)
		ax, ay := alignFactors(align)
		if o.HasAlign {
			ax, ay = o.AlignX, o.AlignY
		}
		ox := float32(bounds.X) + (float32(bounds.W)-float32(vb.W)*scale)*ax - float32(vb.X)*scale
		oy := float32(bounds.Y) + (float32(bounds.H)-float32(vb.H)*scale)*ay - float32(vb.Y)*scale
		return geom.Transform2D{scale, 0, 0, scale, ox, oy}
	case FitScaleDown:
		if align == AlignNone {
			return ViewBoxTransform(vb, bounds, AlignNone, AspectMeet)
		}
		sx := float32(bounds.W / vb.W)
		sy := float32(bounds.H / vb.H)
		natScale := float32(1)
		if natW > 0 {
			natScale = float32(natW / vb.W)
		}
		scale := min(min(sx, sy), natScale)
		ax, ay := alignFactors(align)
		if o.HasAlign {
			ax, ay = o.AlignX, o.AlignY
		}
		ox := float32(bounds.X) + (float32(bounds.W)-float32(vb.W)*scale)*ax - float32(vb.X)*scale
		oy := float32(bounds.Y) + (float32(bounds.H)-float32(vb.H)*scale)*ay - float32(vb.Y)*scale
		return geom.Transform2D{scale, 0, 0, scale, ox, oy}
	default:
		if o.HasAlign && align != AlignNone {
			sx := float32(bounds.W / vb.W)
			sy := float32(bounds.H / vb.H)
			scale := min(sx, sy)
			if mos == AspectSlice {
				scale = max(sx, sy)
			}
			ox := float32(bounds.X) + (float32(bounds.W)-float32(vb.W)*scale)*o.AlignX - float32(vb.X)*scale
			oy := float32(bounds.Y) + (float32(bounds.H)-float32(vb.H)*scale)*o.AlignY - float32(vb.Y)*scale
			return geom.Transform2D{scale, 0, 0, scale, ox, oy}
		}
		return ViewBoxTransform(vb, bounds, align, mos)
	}
}

// EmitWith emits the compiled SVG using explicit root transform m and invokes fn for each
// operation with zero heap allocations on standard paths and gradients.
// The *Op passed to fn is reused across calls and must not be retained after fn returns.
func (d *Doc) EmitWith(m geom.Transform2D, opts DrawOptions, fn func(op *Op)) {
	if d == nil || fn == nil {
		return
	}
	out := acquireEmitOp()
	defer releaseEmitOp(out)
	d.emitWith(m, opts, out, fn)
}

func (d *Doc) emitWith(m geom.Transform2D, opts DrawOptions, out *Op, fn func(op *Op)) {
	ops := d.ops
	opBase := 0
	if opts.Dark && len(d.darkOps) > 0 {
		ops = d.darkOps
		opBase = len(d.ops)
	}
	if len(ops) == 0 {
		return
	}

	curCol := opts.CurrentColor
	if !opts.HasCurrentColor && curCol == ([4]float32{}) {
		curCol = [4]float32{0, 0, 0, 1}
	}

	curMat := geom.Identity()
	pushedRoot := false
	if !isIdentityTransform(m) {
		*out = Op{Kind: OpPushTransform, Transform: m}
		fn(out)
		curMat = m
		pushedRoot = true
	}

	var xfStack [16]geom.Transform2D
	xfDepth := 0
	var xfOverflow []geom.Transform2D

	for i := range ops {
		op := &ops[i]
		switch op.kind {
		case opPushTransform:
			if xfDepth < len(xfStack) {
				xfStack[xfDepth] = curMat
			} else {
				xfOverflow = append(xfOverflow, curMat)
			}
			xfDepth++
			curMat = curMat.Mul(op.mat)
			*out = Op{Kind: OpPushTransform, Transform: op.mat}
			fn(out)
		case opPopTransform:
			if xfDepth > 0 {
				xfDepth--
				if xfDepth < len(xfStack) {
					curMat = xfStack[xfDepth]
				} else {
					curMat = xfOverflow[len(xfOverflow)-1]
					xfOverflow = xfOverflow[:len(xfOverflow)-1]
				}
			}
			*out = Op{Kind: OpPopTransform}
			fn(out)
		case opPushClipRect:
			*out = Op{Kind: OpPushClip, Rect: op.rect}
			fn(out)
		case opPushClipRounded:
			*out = Op{Kind: OpPushClip, Rect: op.rect, Radii: op.radii}
			fn(out)
		case opPopClip:
			*out = Op{Kind: OpPopClip}
			fn(out)
		case opPushOpacity:
			*out = Op{Kind: OpPushOpacity, Opacity: op.opacity}
			fn(out)
		case opPopOpacity:
			*out = Op{Kind: OpPopOpacity}
			fn(out)
		case opFillPath:
			d.emitFillOp(out, fn, op, opBase+i, curCol, opts)
		case opStrokePath:
			d.emitStrokeOp(out, fn, op, opBase+i, curMat, curCol, opts)
		case opText:
			if opts.TextShaper != nil && op.textStr != "" {
				lay := opts.TextShaper.Layout(op.textStr, op.textStyle)
				if lay != nil && len(lay.Lines) > 0 {
					x := op.textPos[0]
					switch op.textAnchor {
					case anchorMiddle:
						x -= lay.Width * 0.5
					case anchorEnd:
						x -= lay.Width
					}
					y := op.textPos[1] - lay.Lines[0].Baseline
					col, isCur, alphaScale := resolveSolidPaint(op.paint, curCol, opts)
					if keepSolidPaint(col, isCur, alphaScale, opts) {
						*out = Op{
							Kind:       OpDrawText,
							TextX:      x,
							TextY:      y,
							TextLayout: lay,
							Paint:      Paint{Kind: PaintSolid, Color: col, CurrentColor: isCur, AlphaScale: alphaScale},
						}
						fn(out)
					}
				}
			}
		}
	}

	if pushedRoot {
		*out = Op{Kind: OpPopTransform}
		fn(out)
	}
}

func resolveSolidPaint(cp compiledPaint, curCol [4]float32, o DrawOptions) (col [4]float32, isCurrent bool, alphaScale float32) {
	if o.HasOverride {
		a := float32(1)
		if cp.hasColor {
			a = cp.color[3]
		} else if cp.hasGrad && len(cp.stops) > 0 {
			a = cp.stops[0].opacity
		}
		return mulPremulAlpha(o.OverrideColor, a), false, a
	}
	if cp.isCurrent {
		return mulPremulAlpha(curCol, cp.color[3]), true, cp.color[3]
	}
	if cp.hasColor {
		return cp.color, false, cp.color[3]
	}
	if cp.hasGrad && len(cp.stops) > 0 {
		st := cp.stops[0]
		if st.isCurrent {
			return mulPremulAlpha(curCol, st.opacity), true, st.opacity
		}
		return st.color, false, st.opacity
	}
	return [4]float32{}, false, 0
}

func keepSolidPaint(col [4]float32, isCurrent bool, alphaScale float32, o DrawOptions) bool {
	if col[3] > 0 || col[0] > 0 || col[1] > 0 || col[2] > 0 {
		return true
	}
	return o.PreserveDynamicPaint && alphaScale > 0 && (o.HasOverride || isCurrent)
}

func resolvePaint(cp compiledPaint, curCol [4]float32, o DrawOptions) (Paint, bool) {
	if o.HasOverride || !cp.hasGrad {
		col, isCur, alphaScale := resolveSolidPaint(cp, curCol, o)
		if !keepSolidPaint(col, isCur, alphaScale, o) {
			return Paint{}, false
		}
		return Paint{Kind: PaintSolid, Color: col, CurrentColor: isCur, AlphaScale: alphaScale}, true
	}
	p := Paint{
		Kind:        cp.gradKind,
		Spread:      cp.spread,
		Interp:      cp.interp,
		P0:          cp.p0,
		P1:          cp.p1,
		InnerRadius: cp.innerR,
		Radius:      cp.radius,
		Transform:   cp.gradMat,
	}
	if !cp.hasCurrentStop {
		p.stops = cp.staticStops
		return p, true
	}
	n := len(cp.stops)
	if n <= maxInlinePaintStops {
		p.numStops = uint8(n)
		for i := range n {
			s := cp.stops[i]
			col := s.color
			if s.isCurrent {
				col = mulPremulAlpha(curCol, s.opacity)
			}
			p.inlineStops[i] = PaintStop{Offset: s.offset, Color: col}
		}
		return p, true
	}
	stops := make([]PaintStop, n)
	for i := range n {
		s := cp.stops[i]
		col := s.color
		if s.isCurrent {
			col = mulPremulAlpha(curCol, s.opacity)
		}
		stops[i] = PaintStop{Offset: s.offset, Color: col}
	}
	p.stops = stops
	return p, true
}

func (d *Doc) emitFillOp(out *Op, fn func(*Op), op *drawOp, opIdx int, curCol [4]float32, o DrawOptions) {
	p, ok := resolvePaint(op.paint, curCol, o)
	if !ok {
		return
	}
	path := op.path
	if !op.strokeSource.Empty() && o.StrokeWidth > 0 && !math.IsInf(float64(o.StrokeWidth), 0) && o.StrokeWidth != op.stroke.Width {
		st := op.stroke
		st.Width = o.StrokeWidth
		path = d.cachedExpandStroke(opIdx, op.strokeSource, st)
		if path.Empty() {
			return
		}
	}
	*out = Op{
		Kind:     OpFillPath,
		Path:     path,
		FillRule: op.fillRule,
		Paint:    p,
	}
	fn(out)
}

func (d *Doc) emitStrokeOp(out *Op, fn func(*Op), op *drawOp, opIdx int, curMat geom.Transform2D, curCol [4]float32, o DrawOptions) {
	st := op.stroke
	if o.StrokeWidth > 0 && !math.IsInf(float64(o.StrokeWidth), 0) {
		st.Width = o.StrokeWidth
	}
	if op.nonScaling {
		sc := transformScale(curMat)
		st.Width /= sc
	}
	if !(st.Width > 0) || math.IsInf(float64(st.Width), 0) {
		return
	}
	if p, ok := resolvePaint(op.paint, curCol, o); ok {
		*out = Op{
			Kind:   OpStrokePath,
			Path:   op.path,
			Stroke: st,
			Paint:  p,
			doc:    d,
			opIdx:  opIdx,
		}
		fn(out)
	}
}
