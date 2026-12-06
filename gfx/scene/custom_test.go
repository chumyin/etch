package scene

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
)

func TestCustomPrimitiveAndCompile(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	cb := sc.CustomBindings()
	b1 := CustomTexBinding{
		Tex:          [4]uint16{11, 22, 33, 44},
		BackdropBlur: 6,
		Flags:        CustomBindBackdrop,
	}
	bid, ok := cb.Alloc(b1)
	if !ok || bid == 0 {
		t.Fatalf("CustomBindings.Alloc = (%d, %v)", bid, ok)
	}

	p0 := CustomPrimitive(0, 7, 0, 0, 100, 100, [4]float32{4, 4, 4, 4}, [4]float32{1, 2, 3, 4}, 0, 5, PackRGBA8(255, 255, 255, 255), PrimFlagFilterNearest)
	p1 := CustomPrimitiveMultiTex(0, 7, 10, 10, 50, 50, [4]float32{}, [4]float32{5, 6, 7, 8}, 0, bid, PackRGBA8(255, 255, 255, 255), 0)
	if p0.ShaderClass() != ShaderCustom || p1.ShaderClass() != ShaderCustom {
		t.Fatalf("unexpected ShaderClass: p0=%v p1=%v", p0.ShaderClass(), p1.ShaderClass())
	}
	if p0.Flags&PrimFlagCustomBinding != 0 || p1.Flags&PrimFlagCustomBinding == 0 {
		t.Fatalf("unexpected PrimFlagCustomBinding bits: p0=%#x p1=%#x", p0.Flags, p1.Flags)
	}
	if b := p0.LocalBounds(); b != (geom.RectF{X: 0, Y: 0, W: 100, H: 100}) {
		t.Fatalf("LocalBounds = %+v", b)
	}

	// Mixing custom and rect primitives should split batches so each custom primitive stands alone.
	bg := InlineRectPrimitive(0, 0, 0, 200, 200, [4]float32{}, 0, PackRGBA8(10, 20, 30, 255))
	sc.AllocChunk(0, 0, []Primitive{bg, p0, p1})

	plan := sc.Compile(image.Rect(0, 0, 200, 200), 1, 0)
	if plan.Flags&PlanHasCustom == 0 {
		t.Fatalf("expected PlanHasCustom, got flags=%#x", plan.Flags)
	}
	if plan.Flags&PlanHasIndirect != 0 {
		t.Fatalf("expected PlanHasIndirect off with ShaderCustom")
	}
	if len(plan.Batches) != 3 {
		t.Fatalf("len(Batches) = %d, want 3 (rect + custom + custom)", len(plan.Batches))
	}
	if plan.Batches[1].Shader != ShaderCustom || plan.Batches[2].Shader != ShaderCustom {
		t.Fatalf("unexpected batch shaders: %+v", plan.Batches)
	}
	if len(plan.CustomBindings) <= int(bid) || plan.CustomBindings[bid] != b1 {
		t.Fatalf("plan.CustomBindings[%d] = %+v, want %+v", bid, plan.CustomBindings, b1)
	}

	// Second compile with mutated binding version triggers recompile cleanly.
	b2 := CustomTexBinding{
		Tex:          [4]uint16{55, 66, 77, 88},
		BackdropBlur: 10,
		Flags:        CustomBindBackdrop,
	}
	if !cb.Set(bid, b2) {
		t.Fatalf("CustomBindings.Set failed")
	}
	plan2 := sc.Compile(image.Rect(0, 0, 200, 200), 1, 1)
	if plan2.CustomBindings[bid] != b2 {
		t.Fatalf("updated CustomBindings[%d] = %+v, want %+v", bid, plan2.CustomBindings[bid], b2)
	}
}
