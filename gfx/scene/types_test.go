package scene

import (
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
)

func TestGPUStructSizes(t *testing.T) {
	t.Parallel()
	if got := unsafe.Sizeof(Primitive{}); got != 64 {
		t.Fatalf("sizeof(Primitive) = %d, want exact 64", got)
	}
	if got := unsafe.Sizeof(LayerGPU{}); got != 64 {
		t.Fatalf("sizeof(LayerGPU) = %d, want exact 64", got)
	}
	if got := unsafe.Sizeof(ClipNodeGPU{}); got != 64 {
		t.Fatalf("sizeof(ClipNodeGPU) = %d, want exact 64", got)
	}
	if got := unsafe.Sizeof(BrushGPU{}); got != 64 {
		t.Fatalf("sizeof(BrushGPU) = %d, want exact 64", got)
	}
	if got := unsafe.Sizeof(GradientStopGPU{}); got != 32 {
		t.Fatalf("sizeof(GradientStopGPU) = %d, want exact 32", got)
	}
	if got := unsafe.Sizeof(ParamEntry{}); got != 32 {
		t.Fatalf("sizeof(ParamEntry) = %d, want exact 32", got)
	}
	if got := unsafe.Sizeof(DrawBatch{}); got != 16 {
		t.Fatalf("sizeof(DrawBatch) = %d, want exact 16", got)
	}
	if got := unsafe.Sizeof(Transform3DGPU{}); got != 128 {
		t.Fatalf("sizeof(Transform3DGPU) = %d, want exact 128", got)
	}
}

func TestTransformAndBounds(t *testing.T) {
	t.Parallel()
	p := MulTransform(TranslateTransform(10, 20), Transform2D{2, 0, 0, 3, 4, 5})
	if !IsAxisAligned(p) {
		t.Fatal("scaled translation should stay axis aligned")
	}
	r := TransformRect(p, geom.RectF{X: 1, Y: 2, W: 10, H: 5})
	// child maps (1,2) -> (6,11), then parent translates (+10,+20) -> (16,31)
	want := geom.RectF{X: 16, Y: 31, W: 20, H: 15}
	if r != want {
		t.Fatalf("TransformRect = %+v, want %+v", r, want)
	}

	rot := Transform2D{0, 1, -1, 0, 100, 10}
	if IsAxisAligned(rot) {
		t.Fatal("90deg rotation must not report IsAxisAligned")
	}
	rr := TransformRect(rot, geom.RectF{X: 0, Y: 0, W: 20, H: 10})
	if rr.X != 90 || rr.Y != 10 || rr.W != 10 || rr.H != 20 {
		t.Fatalf("rotated TransformRect = %+v, want {90 10 10 20}", rr)
	}

	sh := ShadowPrimitive(0, 10, 20, 40, 30, [4]float32{4, 4, 4, 4}, 2, 1, 1)
	if sh.ShaderClass() != ShaderSDF {
		t.Fatalf("ShaderClass = %v, want ShaderSDF", sh.ShaderClass())
	}
	if b := sh.LocalBounds(); b != (geom.RectF{X: 3, Y: 13, W: 54, H: 44}) {
		t.Fatalf("Shadow LocalBounds = %+v, want {3 13 54 44}", b)
	}
	negBlurShadow := ShadowPrimitive(0, 10, 20, 40, 30, [4]float32{}, -5, 2, 1)
	if b := negBlurShadow.LocalBounds(); b != (geom.RectF{X: 8, Y: 18, W: 44, H: 34}) {
		t.Fatalf("Negative-blur Shadow LocalBounds = %+v, want {8 18 44 34}", b)
	}
	insetSh := InsetShadowPrimitive(0, 10, 20, 40, 30, [4]float32{6, 6, 6, 6}, 8, 2, 3, 4, 1, PrimFlagSquircle)
	if b := insetSh.LocalBounds(); b != (geom.RectF{X: 10, Y: 20, W: 40, H: 30}) {
		t.Fatalf("InsetShadow LocalBounds = %+v, want unpadded {10 20 40 30}", b)
	}
}

func TestLayerAndParamTablesZeroAlloc(t *testing.T) {
	lt := NewLayerTable()
	if lt.Free(0) {
		t.Fatal("Free(0) on root layer must fail")
	}
	id, ok := lt.Alloc(LayerDesc{
		Flags:     LayerVisible | LayerSnapOnSettle,
		Opacity:   1,
		Transform: TranslateTransform(5, 6),
	})
	if !ok || id == 0 {
		t.Fatalf("LayerTable.Alloc = (%d, %v)", id, ok)
	}
	lt.ClearDirty()
	allocs := testing.AllocsPerRun(100, func() {
		lt.SetTransform(id, TranslateTransform(12, 18))
		lt.SetOpacity(id, 0.75)
		lt.SetVisible(id, true)
		lt.ClearDirty()
	})
	if allocs != 0 {
		t.Fatalf("LayerTable steady update allocs = %.1f, want 0", allocs)
	}

	pt := NewParamTable()
	p0 := ParamEntry{Color: [4]float32{1, 0, 0, 1}}
	pid1, ok := pt.Alloc(p0)
	pid2, ok2 := pt.Alloc(ParamEntry{Color: [4]float32{0, 1, 0, 1}})
	pid3, ok3 := pt.Alloc(ParamEntry{Color: [4]float32{0, 0, 1, 1}})
	if !ok || !ok2 || !ok3 || pid1 != 1 || pid2 != 2 || pid3 != 3 {
		t.Fatalf("unexpected ParamIDs: %d %d %d", pid1, pid2, pid3)
	}
	if pt.Set(0, p0) || pt.Free(0) {
		t.Fatal("sentinel ParamID 0 accepted mutation")
	}
	_ = pt.DrainDirtyRanges()

	pt.SetColor(pid1, [4]float32{0.5, 0.5, 0.5, 1})
	pt.SetColor(pid2, [4]float32{0.2, 0.2, 0.2, 1})
	mask := pt.DirtyMask()
	w1, b1 := paramBloomBit(pid1)
	if mask[w1]&b1 == 0 {
		t.Fatalf("DirtyMask missing bit for pid1")
	}
	ranges := pt.DrainDirtyRanges()
	if len(ranges) != 1 || ranges[0] != (ParamRange{Start: 1, Count: 2}) {
		t.Fatalf("DrainDirtyRanges = %+v, want [{1 2}]", ranges)
	}

	allocs = testing.AllocsPerRun(100, func() {
		pt.SetColor(pid1, [4]float32{0.3, 0.4, 0.5, 1})
		pt.SetScalars(pid3, [4]float32{0.9})
		_ = pt.DrainDirtyRanges()
	})
	if allocs != 0 {
		t.Fatalf("ParamTable steady update allocs = %.1f, want 0", allocs)
	}

	// Free marks slot dirty so zeroed entry syncs to GPU and invalidates chunks.
	if !pt.Free(pid2) {
		t.Fatal("ParamTable.Free(pid2) failed")
	}
	freeMask := pt.DirtyMask()
	w2, b2 := paramBloomBit(pid2)
	if freeMask[w2]&b2 == 0 {
		t.Fatal("ParamTable.Free did not set DirtyMask bit")
	}
	freeRanges := pt.DrainDirtyRanges()
	if len(freeRanges) != 1 || freeRanges[0] != (ParamRange{Start: uint32(pid2), Count: 1}) {
		t.Fatalf("Free DrainDirtyRanges = %+v, want [{%d 1}]", freeRanges, pid2)
	}
}

func TestLayerFIFOAndBrushAndInvertTransform(t *testing.T) {
	t.Parallel()
	lt := NewLayerTable()
	a, _ := lt.Alloc(LayerDesc{Flags: LayerVisible, Opacity: 1})
	b, _ := lt.Alloc(LayerDesc{Flags: LayerVisible, Opacity: 1})
	c, _ := lt.Alloc(LayerDesc{Flags: LayerVisible, Opacity: 1})
	lt.Free(a)
	lt.Free(b)
	_ = c
	next, ok := lt.Alloc(LayerDesc{Flags: LayerVisible, Opacity: 1})
	if !ok || next != a {
		t.Fatalf("LayerTable FIFO alloc = %d, want %d (first freed)", next, a)
	}
	next2, ok2 := lt.Alloc(LayerDesc{Flags: LayerVisible, Opacity: 1})
	if !ok2 || next2 != b {
		t.Fatalf("LayerTable second FIFO alloc = %d, want %d", next2, b)
	}

	bt := NewBrushTable()
	bid, ok := bt.Alloc(BrushGPU{
		Kind:   BrushLinearGradient,
		P0:     [2]float32{0, 0},
		P1:     [2]float32{100, 0},
		Color0: [4]float32{1, 0, 0, 1},
		Color1: [4]float32{0, 0, 1, 1},
		Stops:  [2]float32{0, 1},
	})
	if !ok || !bt.IsDirty(bid) {
		t.Fatalf("BrushTable.Alloc = (%d, %v), dirty=%v", bid, ok, bt.IsDirty(bid))
	}
	if br := bt.DrainDirtyRanges(); len(br) != 1 || br[0] != (ParamRange{Start: uint32(bid), Count: 1}) {
		t.Fatalf("Brush DrainDirtyRanges = %+v", br)
	}
	if bt.IsDirty(bid) {
		t.Fatal("Brush still dirty after DrainDirtyRanges")
	}

	tr := MulTransform(TranslateTransform(12, 34), Transform2D{0, 2, -2, 0, 5, -3})
	inv, ok := InvertTransform(tr)
	if !ok {
		t.Fatal("InvertTransform failed")
	}
	id := MulTransform(tr, inv)
	if id[0] < 0.999 || id[3] < 0.999 || id[1] > 0.001 || id[1] < -0.001 || id[4] > 0.001 || id[4] < -0.001 {
		t.Fatalf("tr * inv = %+v, want identity", id)
	}
	if _, ok := InvertTransform(Transform2D{0, 0, 0, 0, 1, 1}); ok {
		t.Fatal("singular matrix inverted unexpectedly")
	}
}

func TestBrushTableMultiStopConicStripesAndCompaction(t *testing.T) {
	t.Parallel()
	bt := NewBrushTable()
	stops3 := []GradientStopGPU{
		{Color: [4]float32{0, 0, 1, 1}, Offset: 1.0},
		{Color: [4]float32{1, 0, 0, 1}, Offset: 0.0},
		{Color: [4]float32{0, 1, 0, 1}, Offset: 0.5},
	}
	bLin, ok := bt.AllocMultiStopLinear(0, 0, 100, 0, BrushSpreadRepeat|BrushFlagInterpOKLab, stops3)
	if !ok {
		t.Fatal("AllocMultiStopLinear failed")
	}
	if !bt.DrainStopsDirty() || len(bt.Stops()) != 3 {
		t.Fatalf("unexpected Stops len=%d", len(bt.Stops()))
	}
	// Out-of-order input stops must be sorted by Offset.
	if bt.Stops()[0].Offset != 0.0 || bt.Stops()[1].Offset != 0.5 || bt.Stops()[2].Offset != 1.0 {
		t.Fatalf("stops not sorted: %+v", bt.Stops())
	}
	// In-place SetMultiStop with <= cap reuses existing slot (no growth).
	br, _ := bt.Get(bLin)
	if !bt.SetMultiStop(bLin, br, []GradientStopGPU{
		{Color: [4]float32{1, 1, 0, 1}, Offset: 0},
		{Color: [4]float32{0, 1, 1, 1}, Offset: 1},
	}) {
		t.Fatal("SetMultiStop shrink failed")
	}
	if len(bt.Stops()) != 3 {
		t.Fatalf("expected stop slab reuse without growth, got len=%d", len(bt.Stops()))
	}
	bConic, ok := bt.AllocConicGradient(50, 50, 0, 0, BrushFlagInterpLinear, stops3)
	if !ok || bConic == 0 {
		t.Fatal("AllocConicGradient failed")
	}
	bStripe, ok := bt.AllocStripes(0, 0, 10, 0, 0.4, 0, [4]float32{1, 1, 1, 1}, [4]float32{0, 0, 0, 1})
	if !ok || bStripe == 0 {
		t.Fatal("AllocStripes failed")
	}
	bt.Free(bLin)
	gConic, _ := bt.Get(bConic)
	if gConic.Kind != BrushConicGradient || gConic.Flags&BrushFlagMultiStop == 0 {
		t.Fatalf("unexpected conic brush: %+v", gConic)
	}
}

func TestWithInlineColorInternColorAndExplicitZeroTransform(t *testing.T) {
	t.Parallel()
	rgba := PackRGBA8(10, 20, 30, 255)
	sh := ShadowPrimitive(0, 1, 2, 3, 4, [4]float32{2, 2, 2, 2}, 4, 0, 9).WithInlineColor(rgba)
	if sh.Flags&PrimFlagInlineColor == 0 || sh.ParamID != 0 || sh.InlineColor != rgba {
		t.Fatalf("WithInlineColor mismatch: %+v", sh)
	}

	pt := NewParamTable()
	c1 := [4]float32{0.2, 0.4, 0.6, 1}
	c2 := [4]float32{0.8, 0.1, 0.1, 1}
	p1, ok := pt.InternColor(c1)
	p1b, okb := pt.InternColor(c1)
	p2, ok2 := pt.InternColor(c2)
	if !ok || !okb || !ok2 || p1 != p1b || p1 == p2 || pt.LiveCount() != 2 {
		t.Fatalf("InternColor unexpected: p1=%d p1b=%d p2=%d live=%d", p1, p1b, p2, pt.LiveCount())
	}
	if !pt.ReleaseColor(p1) || pt.LiveCount() != 2 {
		t.Fatalf("first ReleaseColor should keep slot live, live=%d", pt.LiveCount())
	}
	if !pt.ReleaseColor(p1b) || pt.LiveCount() != 1 {
		t.Fatalf("second ReleaseColor should free slot, live=%d", pt.LiveCount())
	}
	p1c, _ := pt.InternColor(c1)
	if pt.LiveCount() != 2 || p1c == 0 {
		t.Fatalf("re-intern failed: p1c=%d live=%d", p1c, pt.LiveCount())
	}

	lt := NewLayerTable()
	lidDefault, _ := lt.Alloc(LayerDesc{Flags: LayerVisible})
	if desc, _ := lt.Get(lidDefault); desc.Transform != IdentityTransform() {
		t.Fatalf("default zero transform should coerce to identity, got %+v", desc.Transform)
	}
	lidZero, _ := lt.Alloc(LayerDesc{Flags: LayerVisible | LayerExplicitTransform, Transform: Transform2D{}})
	if desc, _ := lt.Get(lidZero); desc.Transform != (Transform2D{}) {
		t.Fatalf("LayerExplicitTransform should preserve zero transform, got %+v", desc.Transform)
	}
}
