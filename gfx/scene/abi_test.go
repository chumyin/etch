package scene

import (
	"reflect"
	"testing"
	"unsafe"
)

func assertPointerFree(t *testing.T, typ reflect.Type) {
	t.Helper()
	switch typ.Kind() {
	case reflect.Ptr, reflect.UnsafePointer, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func, reflect.Interface, reflect.String:
		t.Fatalf("GPU POD type %s contains Go pointer kind %s", typ.Name(), typ.Kind())
	case reflect.Struct:
		for i := range typ.NumField() {
			f := typ.Field(i)
			if f.Name == "_" {
				continue
			}
			assertPointerFree(t, f.Type)
		}
	case reflect.Array:
		assertPointerFree(t, typ.Elem())
	}
}

func TestGPUPODSizesAndPointerFree(t *testing.T) {
	t.Parallel()
	sizes := []struct {
		name string
		got  uintptr
		want uintptr
		typ  any
	}{
		{"Item", unsafe.Sizeof(Item{}), 64, Item{}},
		{"ParamEntry", unsafe.Sizeof(ParamEntry{}), 32, ParamEntry{}},
		{"CullBounds", unsafe.Sizeof(CullBounds{}), 32, CullBounds{}},
		{"TransformGPU", unsafe.Sizeof(TransformGPU{}), 112, TransformGPU{}},
		{"ClipNode", unsafe.Sizeof(ClipNode{}), 48, ClipNode{}},
		{"GlyphInst", unsafe.Sizeof(GlyphInst{}), 8, GlyphInst{}},
		{"GlyphMetric", unsafe.Sizeof(GlyphMetric{}), 32, GlyphMetric{}},
		{"PatchRec", unsafe.Sizeof(PatchRec{}), 96, PatchRec{}},
		{"GradientStopGPU", unsafe.Sizeof(GradientStopGPU{}), 32, GradientStopGPU{}},
		{"BrushGPU", unsafe.Sizeof(BrushGPU{}), 64, BrushGPU{}},
		{"CurveSegGPU", unsafe.Sizeof(CurveSegGPU{}), 32, CurveSegGPU{}},
		{"CurveBandGPU", unsafe.Sizeof(CurveBandGPU{}), 8, CurveBandGPU{}},
		{"CurveShapeGPU", unsafe.Sizeof(CurveShapeGPU{}), 32, CurveShapeGPU{}},
		{"Handle", unsafe.Sizeof(Handle{}), 8, Handle{}},
		{"DrawBucket", unsafe.Sizeof(DrawBucket{}), 12, DrawBucket{}},
	}
	for _, tc := range sizes {
		if tc.got != tc.want {
			t.Fatalf("sizeof(%s) = %d, want exact %d", tc.name, tc.got, tc.want)
		}
		assertPointerFree(t, reflect.TypeOf(tc.typ))
	}
	for _, extra := range []any{LayerOp{}, SpanDesc{}, OverlayLayer{}, AnchorDesc{}} {
		assertPointerFree(t, reflect.TypeOf(extra))
	}
}

func TestPassADepthBiasMonotonicity(t *testing.T) {
	t.Parallel()
	const total uint32 = 100000
	for _, seq := range []uint32{0, 1, 2, 1000, 50000, 99998, 99999} {
		zA := PassADepth(seq, total)
		zB := PassBDepth(seq, total)
		if !(zA < zB) {
			t.Fatalf("seq=%d: PassADepth(%v) must be strictly < PassBDepth(%v)", seq, zA, zB)
		}
		if zA <= 0 {
			t.Fatalf("seq=%d: PassADepth(%v) must remain > 0", seq, zA)
		}
		if seq+1 < total {
			nextB := PassBDepth(seq+1, total)
			if !(nextB < zA) {
				t.Fatalf("seq=%d: next PassBDepth(%v) must be strictly < PassADepth(%v)", seq, nextB, zA)
			}
		}
	}
}

func TestGPUSceneResetZeroAllocs(t *testing.T) {
	var sc GPUScene
	sc.Items = append(sc.Items, Item{})
	sc.Bounds = append(sc.Bounds, CullBounds{})
	sc.Spans = append(sc.Spans, SpanDesc{})
	sc.LayerOps = append(sc.LayerOps, LayerOp{})
	allocs := testing.AllocsPerRun(50, func() {
		sc.Reset()
		sc.Items = append(sc.Items, Item{Kind: uint32(KindRect)})
		sc.Bounds = append(sc.Bounds, CullBounds{})
		sc.Spans = append(sc.Spans, SpanDesc{ItemCount: 1})
		sc.LayerOps = append(sc.LayerOps, LayerOp{Kind: LayerOpPush})
	})
	if allocs != 0 {
		t.Fatalf("GPUScene Reset+reuse allocs = %v, want 0", allocs)
	}
}
