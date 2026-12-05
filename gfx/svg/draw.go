package svg

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
)

// Draw emits the compiled SVG fitted inside bounds onto p with zero heap allocations
// on the hot path.
func (d *Doc) Draw(p *paint.Painter, bounds geom.RectF, opts ...DrawOptions) {
	if d == nil || p == nil || bounds.W <= 0 || bounds.H <= 0 {
		return
	}
	var o DrawOptions
	if len(opts) > 0 {
		o = opts[0]
	}

	vb := d.viewBox
	if vb.W <= 0 || vb.H <= 0 {
		vb = geom.RectF{W: float64(max(d.w, 1)), H: float64(max(d.h, 1))}
	}

	m := fitTransform(vb, float64(d.w), float64(d.h), d.align, d.meetOrSlice, bounds, o)
	clipToBounds := o.Fit == FitCover || o.Fit == FitNone
	if clipToBounds {
		p.PushClip(bounds)
	}
	d.DrawWith(p, m, o)
	if clipToBounds {
		p.PopClip()
	}
}

func fitTransform(vb geom.RectF, natW, natH float64, defAlign Align, defMOS MeetOrSlice, bounds geom.RectF, o DrawOptions) paint.Mat2D {
	align := defAlign
	mos := defMOS
	if o.HasAlign {
		ax := clampUnit(o.AlignX)
		ay := clampUnit(o.AlignY)
		align = AlignNone // use explicit ax, ay below
		sx := float32(bounds.W / vb.W)
		sy := float32(bounds.H / vb.H)
		if o.Fit == FitFill {
			tx := float32(bounds.X) - float32(vb.X)*sx
			ty := float32(bounds.Y) - float32(vb.Y)*sy
			return paint.Mat2D{sx, 0, 0, sy, tx, ty}
		}
		var scale float32
		switch o.Fit {
		case FitCover:
			scale = max(sx, sy)
		case FitNone:
			if natW > 0 {
				scale = float32(natW / vb.W)
			} else {
				scale = 1
			}
		case FitScaleDown:
			natScale := float32(1)
			if natW > 0 {
				natScale = float32(natW / vb.W)
			}
			scale = min(min(sx, sy), natScale)
		default:
			scale = min(sx, sy)
		}
		ox := float32(bounds.X) + (float32(bounds.W)-float32(vb.W)*scale)*ax - float32(vb.X)*scale
		oy := float32(bounds.Y) + (float32(bounds.H)-float32(vb.H)*scale)*ay - float32(vb.Y)*scale
		return paint.Mat2D{scale, 0, 0, scale, ox, oy}
	}

	switch o.Fit {
	case FitFill:
		return ViewBoxTransform(vb, bounds, AlignNone, AspectMeet)
	case FitCover:
		if align == AlignNone {
			align = AlignXMidYMid
		}
		return ViewBoxTransform(vb, bounds, align, AspectSlice)
	case FitNone:
		nw := natW
		nh := natH
		if nw <= 0 || nh <= 0 {
			nw, nh = vb.W, vb.H
		}
		sx := float32(nw / vb.W)
		sy := float32(nh / vb.H)
		scale := min(sx, sy)
		ax, ay := alignFactors(align)
		ox := float32(bounds.X) + (float32(bounds.W)-float32(vb.W)*scale)*ax - float32(vb.X)*scale
		oy := float32(bounds.Y) + (float32(bounds.H)-float32(vb.H)*scale)*ay - float32(vb.Y)*scale
		return paint.Mat2D{scale, 0, 0, scale, ox, oy}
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
		ox := float32(bounds.X) + (float32(bounds.W)-float32(vb.W)*scale)*ax - float32(vb.X)*scale
		oy := float32(bounds.Y) + (float32(bounds.H)-float32(vb.H)*scale)*ay - float32(vb.Y)*scale
		return paint.Mat2D{scale, 0, 0, scale, ox, oy}
	default:
		_ = mos
		return ViewBoxTransform(vb, bounds, align, mos)
	}
}

// DrawWith emits the compiled SVG using explicit transform m onto p with zero
// heap allocations on standard paths and gradients.
func (d *Doc) DrawWith(p *paint.Painter, m paint.Mat2D, opts ...DrawOptions) {
	if d == nil || p == nil {
		return
	}
	var o DrawOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	ops := d.ops
	if o.Dark && len(d.darkOps) > 0 {
		ops = d.darkOps
	}
	if len(ops) == 0 {
		return
	}

	curCol := o.CurrentColor
	if curCol == (paint.Color{}) {
		curCol = paint.Black
	}

	mark := p.Save()
	if m != (paint.Mat2D{}) && !paint.IsIdentityMat2D(m) {
		p.PushTransform(m)
	}

	var stackStops [32]paint.GradientStop

	for i := range ops {
		op := &ops[i]
		switch op.kind {
		case opPushTransform:
			p.PushTransform(op.mat)
		case opPopTransform:
			p.PopTransform()
		case opPushClipRect:
			p.PushClip(op.rect)
		case opPushClipRounded:
			p.PushRoundedClip(op.rect, op.radii)
		case opPopClip:
			p.PopClip()
		case opPushOpacity:
			p.PushOpacity(op.opacity)
		case opPopOpacity:
			p.PopOpacity()
		case opFillPath:
			d.emitFillOp(p, op, curCol, o, &stackStops)
		case opStrokePath:
			d.emitStrokeOp(p, op, curCol, o, &stackStops)
		case opText:
			if o.TextShaper != nil && op.textStr != "" {
				lay := o.TextShaper.Layout(op.textStr, op.textStyle)
				if lay != nil && len(lay.Lines) > 0 {
					x := op.textPos.X
					switch op.textAnchor {
					case anchorMiddle:
						x -= lay.Width * 0.5
					case anchorEnd:
						x -= lay.Width
					}
					y := op.textPos.Y - lay.Lines[0].Baseline
					col := resolveSolidPaint(op.paint, curCol, o)
					if col.A > 0 {
						p.Text(paint.PtF{X: x, Y: y}, lay, col)
					}
				}
			}
		}
	}

	p.Restore(mark)
}

func resolveSolidPaint(cp compiledPaint, curCol paint.Color, o DrawOptions) paint.Color {
	if o.HasOverride {
		a := float32(1)
		if cp.hasColor {
			a = cp.color.A
		} else if cp.hasGrad && len(cp.stops) > 0 {
			a = cp.stops[0].opacity
		}
		return o.OverrideColor.MulAlpha(a)
	}
	if cp.isCurrent {
		return curCol.MulAlpha(cp.color.A)
	}
	if cp.hasColor {
		return cp.color
	}
	if cp.hasGrad && len(cp.stops) > 0 {
		st := cp.stops[0]
		if st.isCurrent {
			return curCol.MulAlpha(st.opacity)
		}
		return st.color
	}
	return paint.Color{}
}

func (d *Doc) emitFillOp(p *paint.Painter, op *drawOp, curCol paint.Color, o DrawOptions, stackStops *[32]paint.GradientStop) {
	if o.HasOverride || !op.paint.hasGrad {
		col := resolveSolidPaint(op.paint, curCol, o)
		if col.A > 0 {
			p.FillCompiledPath(op.path, op.fillRule, col)
		}
		return
	}
	brush := buildRuntimeBrush(op.paint, curCol, stackStops)
	p.FillCompiledPathBrush(op.path, op.fillRule, brush)
}

func (d *Doc) emitStrokeOp(p *paint.Painter, op *drawOp, curCol paint.Color, o DrawOptions, stackStops *[32]paint.GradientStop) {
	sw := op.strokeW
	if op.nonScaling {
		xf := p.State().Transform
		sx := float32(math.Hypot(float64(xf[0]), float64(xf[1])))
		sy := float32(math.Hypot(float64(xf[2]), float64(xf[3])))
		avg := 0.5 * (sx + sy)
		if avg > 1e-4 {
			sw /= avg
		}
	}
	if sw <= 0 {
		return
	}
	if o.HasOverride || !op.paint.hasGrad {
		col := resolveSolidPaint(op.paint, curCol, o)
		if col.A > 0 {
			p.StrokeCompiledPath(op.path, sw, col)
		}
		return
	}
	brush := buildRuntimeBrush(op.paint, curCol, stackStops)
	p.StrokeCompiledPathBrush(op.path, sw, brush)
}

func buildRuntimeBrush(cp compiledPaint, curCol paint.Color, stackStops *[32]paint.GradientStop) paint.Brush {
	n := len(cp.stops)
	var stops []paint.GradientStop
	if n <= len(stackStops) {
		stops = stackStops[:n]
	} else {
		stops = make([]paint.GradientStop, n)
	}
	for i := range cp.stops {
		s := cp.stops[i]
		col := s.color
		if s.isCurrent {
			col = curCol.MulAlpha(s.opacity)
		}
		stops[i] = paint.GradientStop{
			Offset: s.offset,
			Color:  col,
		}
	}
	return paint.Brush{
		Kind:        cp.gradKind,
		Spread:      cp.spread,
		Interp:      cp.interp,
		P0:          cp.p0,
		P1:          cp.p1,
		Center:      cp.center,
		InnerRadius: cp.innerR,
		Radius:      cp.radius,
		Transform:   cp.gradMat,
		Stops:       stops,
	}
}
