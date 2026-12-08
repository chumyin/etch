package svg

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

// FitTransform computes the 2D affine matrix that fits d's viewBox into bounds
// according to opts.Fit and opts.AlignX/AlignY.
func (d *Doc) FitTransform(bounds geom.RectF, opts DrawOptions) scene.Transform2D {
	if d == nil {
		return scene.IdentityTransform()
	}
	return fitTransform(d.viewBox, float64(d.w), float64(d.h), d.align, d.meetOrSlice, bounds, opts)
}

// Emit fits the compiled SVG into bounds using opts and emits all primitives to sink
// with zero heap allocations on standard paths and gradients.
func (d *Doc) Emit(sink EmitSink, bounds geom.RectF, opts DrawOptions) {
	if d == nil || sink == nil || bounds.W <= 0 || bounds.H <= 0 {
		return
	}
	m := d.FitTransform(bounds, opts)
	needsClip := opts.Fit == FitCover || d.meetOrSlice == AspectSlice
	if needsClip {
		sink.PushClipRect(bounds, [4]float32{})
	}
	d.EmitWith(sink, m, opts)
	if needsClip {
		sink.PopClip()
	}
}

func fitTransform(vb geom.RectF, natW, natH float64, align Align, mos MeetOrSlice, bounds geom.RectF, o DrawOptions) scene.Transform2D {
	if vb.W <= 0 || vb.H <= 0 || bounds.W <= 0 || bounds.H <= 0 {
		return scene.IdentityTransform()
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
		return scene.Transform2D{scale, 0, 0, scale, ox, oy}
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
		return scene.Transform2D{scale, 0, 0, scale, ox, oy}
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
		return scene.Transform2D{scale, 0, 0, scale, ox, oy}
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
			return scene.Transform2D{scale, 0, 0, scale, ox, oy}
		}
		return ViewBoxTransform(vb, bounds, align, mos)
	}
}

// EmitWith emits the compiled SVG using explicit root transform m onto sink
// with zero heap allocations on standard paths and gradients.
func (d *Doc) EmitWith(sink EmitSink, m scene.Transform2D, opts DrawOptions) {
	if d == nil || sink == nil {
		return
	}
	ops := d.ops
	if opts.Dark && len(d.darkOps) > 0 {
		ops = d.darkOps
	}
	if len(ops) == 0 {
		return
	}

	curCol := opts.CurrentColor
	if curCol == ([4]float32{}) {
		curCol = [4]float32{0, 0, 0, 1}
	}

	curMat := scene.IdentityTransform()
	pushedRoot := false
	if !isIdentityTransform(m) {
		sink.PushTransform(m)
		curMat = m
		pushedRoot = true
	}

	var xfStack [16]scene.Transform2D
	xfDepth := 0
	var xfOverflow []scene.Transform2D

	pushXF := func(mat scene.Transform2D) {
		if xfDepth < len(xfStack) {
			xfStack[xfDepth] = curMat
		} else {
			xfOverflow = append(xfOverflow, curMat)
		}
		xfDepth++
		curMat = scene.MulTransform(curMat, mat)
		sink.PushTransform(mat)
	}
	popXF := func() {
		if xfDepth > 0 {
			xfDepth--
			if xfDepth < len(xfStack) {
				curMat = xfStack[xfDepth]
			} else {
				curMat = xfOverflow[len(xfOverflow)-1]
				xfOverflow = xfOverflow[:len(xfOverflow)-1]
			}
		}
		sink.PopTransform()
	}

	for i := range ops {
		op := &ops[i]
		switch op.kind {
		case opPushTransform:
			pushXF(op.mat)
		case opPopTransform:
			popXF()
		case opPushClipRect:
			sink.PushClipRect(op.rect, [4]float32{})
		case opPushClipRounded:
			sink.PushClipRect(op.rect, op.radii)
		case opPopClip:
			sink.PopClip()
		case opPushOpacity:
			sink.PushOpacity(op.opacity)
		case opPopOpacity:
			sink.PopOpacity()
		case opFillPath:
			d.emitFillOp(sink, op, curCol, opts)
		case opStrokePath:
			d.emitStrokeOp(sink, op, curMat, curCol, opts)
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
					col := resolveSolidPaint(op.paint, curCol, opts)
					if col[3] > 0 || col[0] > 0 || col[1] > 0 || col[2] > 0 {
						sink.DrawText(x, y, lay, Paint{Kind: PaintSolid, Color: col})
					}
				}
			}
		}
	}

	if pushedRoot {
		sink.PopTransform()
	}
}

func resolveSolidPaint(cp compiledPaint, curCol [4]float32, o DrawOptions) [4]float32 {
	if o.HasOverride {
		a := float32(1)
		if cp.hasColor {
			a = cp.color[3]
		} else if cp.hasGrad && len(cp.stops) > 0 {
			a = cp.stops[0].opacity
		}
		return mulPremulAlpha(o.OverrideColor, a)
	}
	if cp.isCurrent {
		return mulPremulAlpha(curCol, cp.color[3])
	}
	if cp.hasColor {
		return cp.color
	}
	if cp.hasGrad && len(cp.stops) > 0 {
		st := cp.stops[0]
		if st.isCurrent {
			return mulPremulAlpha(curCol, st.opacity)
		}
		return st.color
	}
	return [4]float32{}
}

func resolvePaint(cp compiledPaint, curCol [4]float32, o DrawOptions) (Paint, bool) {
	if o.HasOverride || !cp.hasGrad {
		col := resolveSolidPaint(cp, curCol, o)
		if col[3] <= 0 && col[0] <= 0 && col[1] <= 0 && col[2] <= 0 {
			return Paint{}, false
		}
		return Paint{Kind: PaintSolid, Color: col}, true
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
		p.Stops = cp.staticStops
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
	p.Stops = stops
	return p, true
}

func (d *Doc) emitFillOp(sink EmitSink, op *drawOp, curCol [4]float32, o DrawOptions) {
	if p, ok := resolvePaint(op.paint, curCol, o); ok {
		sink.FillPath(op.path, op.fillRule, p)
	}
}

func (d *Doc) emitStrokeOp(sink EmitSink, op *drawOp, curMat scene.Transform2D, curCol [4]float32, o DrawOptions) {
	st := op.stroke
	if op.nonScaling {
		sc := transformScale(curMat)
		st.Width /= sc
	}
	if st.Width <= 0 {
		return
	}
	if p, ok := resolvePaint(op.paint, curCol, o); ok {
		sink.StrokePath(op.path, st, p)
	}
}
