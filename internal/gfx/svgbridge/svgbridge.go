// Package svgbridge adapts public gfx/svg paths and paints to internal/gfx/scene
// curve and brush GPU representations without leaking internal/gfx/scene types on
// gfx/svg's public API.
package svgbridge

import (
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/internal/gfx/scene"
)

// PaintToBrushGPU converts a gradient svg.Paint into a scene.BrushGPU and ItemFlags,
// emitting opacity-scaled stops via emitStop.
func PaintToBrushGPU(p svg.Paint, stopStart uint16, opacity float32, emitStop func(scene.GradientStopGPU)) (scene.BrushGPU, scene.ItemFlags, bool) {
	n := p.StopCount()
	if n == 0 || (p.Kind != svg.PaintLinearGradient && p.Kind != svg.PaintRadialGradient) {
		return scene.BrushGPU{}, 0, false
	}
	scaleCol := func(c [4]float32) [4]float32 {
		return [4]float32{c[0] * opacity, c[1] * opacity, c[2] * opacity, c[3] * opacity}
	}
	for i := range n {
		st := p.StopAt(i)
		emitStop(scene.GradientStopGPU{Color: scaleCol(st.Color), Offset: st.Offset})
	}
	c0, c1 := scaleCol(p.StopAt(0).Color), scaleCol(p.StopAt(n-1).Color)
	flags := uint32(p.Spread)
	if p.Interp == svg.InterpLinearRGB {
		flags |= scene.BrushFlagInterpLinear
	}
	bKind, gFl := scene.BrushLinearGradient, scene.FlagGradMultiStop
	p0, p1 := p.LinearEndpoints()
	if p.Kind == svg.PaintRadialGradient {
		bKind, gFl = scene.BrushRadialGradient, gFl|scene.FlagGradRadial
		var r0, r1 float32
		p0, r0, r1 = p.RadialCircle()
		p1 = [2]float32{r0, r1}
	}
	return scene.BrushGPU{
		Kind: bKind, Flags: scene.PackMultiStopBrushFlags(flags, stopStart, uint8(n)),
		P0: p0, P1: p1, Color0: c0, Color1: c1, Stops: [2]float32{p.StopAt(0).Offset, p.StopAt(n - 1).Offset},
	}, gFl, true
}

// PathBuildCurve feeds p's commands into b (without resetting b).
func PathBuildCurve(p svg.Path, b *scene.CurveBuilder) {
	if b == nil {
		return
	}
	for i := range p.Len() {
		feedCmd(p.At(i), b)
	}
}

// FeedCurveBuilder emits cmds into a scene.CurveBuilder.
func FeedCurveBuilder(cmds []svg.PathCmd, b *scene.CurveBuilder) {
	if b == nil {
		return
	}
	for _, c := range cmds {
		feedCmd(c, b)
	}
}

func feedCmd(c svg.PathCmd, b *scene.CurveBuilder) {
	switch c.Op {
	case svg.PathMove:
		b.MoveTo(c.X0, c.Y0)
	case svg.PathLine:
		b.LineTo(c.X0, c.Y0)
	case svg.PathQuad:
		b.QuadTo(c.X0, c.Y0, c.X1, c.Y1)
	case svg.PathCubic:
		b.CubicTo(c.X0, c.Y0, c.X1, c.Y1, c.X2, c.Y2)
	case svg.PathClose:
		b.Close()
	}
}
