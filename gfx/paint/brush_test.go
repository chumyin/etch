package paint_test

import (
	"testing"

	"github.com/ekesti/etch/gfx/paint"
)

func TestCompiledPathHashAndBounds(t *testing.T) {
	t.Parallel()
	var pb paint.PathBuilder
	pb.RoundedRect(10, 20, 40, 30, [4]float32{4, 4, 4, 4})
	p := paint.NewPath(pb.Commands())
	if p.Empty() {
		t.Fatal("expected non-empty compiled Path")
	}
	if p.Hash() == 0 || p.Hash() != paint.HashPathCmds(pb.Commands()) {
		t.Fatalf("unexpected Path.Hash()=%d vs %d", p.Hash(), paint.HashPathCmds(pb.Commands()))
	}
	b := p.Bounds()
	if b.X != 10 || b.Y != 20 || b.W != 40 || b.H != 30 {
		t.Fatalf("unexpected bounds: %+v", b)
	}
	// Mutating original slice must not affect NewPath copy.
	orig := pb.Commands()
	orig[0].X0 = 999
	if p.Cmds()[0].X0 == 999 {
		t.Fatal("NewPath did not copy backing slice")
	}
}

func TestPainterBrushRecorder(t *testing.T) {
	t.Parallel()
	rec := paint.NewRecorder(paint.RecorderOptions{})
	p := paint.NewPainter(rec)

	var pb paint.PathBuilder
	pb.Rect(0, 0, 20, 20)
	cp := paint.NewPath(pb.Commands())

	lin := paint.LinearGradientBrush(
		paint.PtF{X: 0, Y: 0},
		paint.PtF{X: 20, Y: 0},
		[]paint.GradientStop{
			{Offset: 0, Color: paint.Hex(0xFF0000)},
			{Offset: 0.5, Color: paint.Hex(0x00FF00)},
			{Offset: 1, Color: paint.Hex(0x0000FF)},
		},
	)
	lin.Spread = paint.SpreadReflect
	p.PushOpacity(0.5)
	p.FillCompiledPathBrush(cp, paint.FillEvenOdd, lin)
	p.StrokeCompiledPath(cp, 2.5, paint.Hex(0x112233))
	p.PopOpacity()

	ops := rec.Ops()
	if len(ops) != 2 {
		t.Fatalf("expected 2 ops, got %d", len(ops))
	}
	if ops[0].Kind != paint.OpFillPath || !ops[0].HasBrush || ops[0].FillRule != paint.FillEvenOdd {
		t.Fatalf("unexpected op[0]: %+v", ops[0])
	}
	if ops[0].Brush.Spread != paint.SpreadReflect || len(ops[0].Brush.Stops) != 3 {
		t.Fatalf("unexpected gradient brush: %+v", ops[0].Brush)
	}
	if ops[0].Brush.Stops[0].Color.A != 0.5 {
		t.Fatalf("expected opacity 0.5 scaled onto stop, got %v", ops[0].Brush.Stops[0].Color.A)
	}
	if ops[1].Kind != paint.OpStrokePath || !ops[1].HasBrush || ops[1].Brush.Kind != paint.BrushSolid || ops[1].StrokeWidth != 2.5 {
		t.Fatalf("unexpected op[1]: %+v", ops[1])
	}
}
