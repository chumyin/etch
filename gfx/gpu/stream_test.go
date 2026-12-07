package gpu

import (
	"bytes"
	"image"
	"reflect"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/scene"
)

type spyRenderer struct {
	caps         Caps
	bufferAge    int
	residency    ResidencyTier
	resized      bool
	presented    bool
	destroyed    bool
	sessionReset bool
	overlayCalls int
	calls        int
}

func (s *spyRenderer) Caps() Caps     { return s.caps }
func (s *spyRenderer) BufferAge() int { return s.bufferAge }
func (s *spyRenderer) Render(*scene.FramePlan, Resources) (FrameStats, error) {
	s.calls++
	return FrameStats{Instances: 3}, nil
}
func (s *spyRenderer) Present() error                  { s.presented = true; return nil }
func (s *spyRenderer) Resize(int, int, float32) error  { s.resized = true; return nil }
func (s *spyRenderer) SetResidency(tier ResidencyTier) { s.residency = tier }
func (s *spyRenderer) Destroy()                        { s.destroyed = true }
func (s *spyRenderer) Readback(dst []byte) (int, int, int, bool) {
	if len(dst) > 0 {
		dst[0] = 0x42
	}
	return 4, 1, 1, true
}
func (s *spyRenderer) Ready(func()) bool { return true }
func (s *spyRenderer) ResetSession()     { s.sessionReset = true }
func (s *spyRenderer) RenderOverlay(*scene.FramePlan, Resources) (FrameStats, error) {
	s.overlayCalls++
	return FrameStats{Instances: 2}, nil
}

func TestTapRenderer(t *testing.T) {
	t.Parallel()
	spy := &spyRenderer{caps: Caps{Backend: BackendSoftware}, bufferAge: 1}
	var tapped []FrameStats
	tap := NewTapRenderer(spy, func(plan *scene.FramePlan, res Resources, stats FrameStats) {
		tapped = append(tapped, stats)
	})
	if tap.Caps().Backend != BackendSoftware || tap.BufferAge() != 1 || !tap.Ready(nil) {
		t.Fatal("TapRenderer did not forward Caps/BufferAge/Ready")
	}
	st, err := tap.Render(&scene.FramePlan{}, Resources{})
	if err != nil || st.Instances != 3 || len(tapped) != 1 || tapped[0].Instances != 3 {
		t.Fatalf("TapRenderer Render mismatch: st=%+v tapped=%v err=%v", st, tapped, err)
	}
	pix := make([]byte, 4)
	if _, _, _, ok := tap.Readback(pix); !ok || pix[0] != 0x42 {
		t.Fatal("TapRenderer Readback delegation failed")
	}
	_ = tap.Resize(10, 10, 1)
	if ovSt, ovErr := tap.RenderOverlay(&scene.FramePlan{}, Resources{}); ovErr != nil || ovSt.Instances != 2 || spy.overlayCalls != 1 {
		t.Fatalf("TapRenderer RenderOverlay mismatch: st=%+v calls=%d err=%v", ovSt, spy.overlayCalls, ovErr)
	}
	tap.ResetSession()
	_ = tap.Present()
	tap.SetResidency(ResidencyHidden)
	tap.Destroy()
	if !spy.resized || !spy.presented || !spy.destroyed || !spy.sessionReset || spy.residency != ResidencyHidden {
		t.Fatal("TapRenderer lifecycle forwarding failed")
	}
}

func TestStreamWriterReaderIncrementalAndResources(t *testing.T) {
	t.Parallel()
	srcMask := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 4})
	slot, ok := srcMask.Alloc(8, 8, 1)
	if !ok {
		t.Fatal("srcMask.Alloc failed")
	}
	glyph := make([]byte, 8*8)
	for i := range glyph {
		glyph[i] = byte(100 + i)
	}
	srcMask.Put(slot, glyph, 8)

	srcImages := NewImageCache(64 * 1024)
	imgPix := make([]byte, 4*4*4)
	for i := range imgPix {
		imgPix[i] = byte(i + 1)
	}
	srcImages.Put(5, 4, 4, 16, FormatRGBA8Premul, imgPix)
	srcRes := Resources{MaskAtlas: srcMask, Images: srcImages}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	p1, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.3, 1}})
	chunk := sc.AllocChunk(0, 0, []scene.Primitive{
		{
			Kind:        scene.PrimRect,
			LayerID:     0,
			ParamID:     p1,
			InlineColor: scene.PackRGBA8(10, 20, 30, 255),
			Bounds:      [4]float32{10, 10, 40, 20},
		},
	})
	plan1 := sc.Compile(image.Rect(0, 0, 100, 100), 1, 0)

	var writer StreamWriter
	pkt1, err := writer.EncodeFrame(nil, plan1, srcRes, true)
	if err != nil {
		t.Fatalf("EncodeFrame 1: %v", err)
	}

	dstRes := Resources{
		MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		Images:     NewImageCache(64 * 1024),
	}
	var reader StreamReader
	var dstPlan scene.FramePlan

	full1, err := reader.DecodeFrame(pkt1, &dstPlan, dstRes)
	if err != nil || !full1 {
		t.Fatalf("DecodeFrame 1: full=%v err=%v", full1, err)
	}
	if len(dstPlan.Primitives) != len(plan1.Primitives) || dstPlan.Primitives[0].Bounds != plan1.Primitives[0].Bounds {
		t.Fatalf("decoded Primitives mismatch: got=%+v want=%+v", dstPlan.Primitives, plan1.Primitives)
	}
	if !bytes.Equal(dstRes.MaskAtlas.Page(slot.Page).Pixels(), srcMask.Page(slot.Page).Pixels()) {
		t.Fatal("mirrored MaskAtlas page differs from source")
	}
	gotImg, ok := dstRes.Images.Get(5, 0)
	if !ok || !bytes.Equal(gotImg.Pix, imgPix) {
		t.Fatal("mirrored ImageCache entry 5 mismatch")
	}

	// Incremental frame: update primitive + param + delete image 5.
	sc.Params().SetColor(p1, [4]float32{0.8, 0.1, 0.2, 1})
	sc.UpdateChunk(chunk, []scene.Primitive{
		{
			Kind:        scene.PrimRect,
			LayerID:     0,
			ParamID:     p1,
			InlineColor: scene.PackRGBA8(10, 20, 30, 255),
			Bounds:      [4]float32{24, 15, 50, 25},
		},
	})
	srcImages.Delete(5)
	plan2 := sc.Compile(image.Rect(0, 0, 100, 100), 1, 1)

	pkt2, err := writer.EncodeFrame(nil, plan2, srcRes, false)
	if err != nil {
		t.Fatalf("EncodeFrame 2: %v", err)
	}
	if len(pkt2) >= len(pkt1) {
		t.Fatalf("expected incremental packet (%d B) < initial full packet (%d B)", len(pkt2), len(pkt1))
	}

	full2, err := reader.DecodeFrame(pkt2, &dstPlan, dstRes)
	if err != nil || full2 {
		t.Fatalf("DecodeFrame 2: full=%v err=%v", full2, err)
	}
	if dstPlan.Primitives[0].Bounds != [4]float32{24, 15, 50, 25} {
		t.Fatalf("incremental Bounds not applied: %+v", dstPlan.Primitives[0].Bounds)
	}
	if dstPlan.Params[p1].Color[0] != 0.8 {
		t.Fatalf("incremental Param Color not applied: %+v", dstPlan.Params[p1].Color)
	}
	if dstRes.Images.Has(5, 0) {
		t.Fatal("deleted image 5 still present in dst ImageCache")
	}

	// MaxAllowedPage skips reserved host page slot while allowing normal pages.
	hiSlot := atlas.PageID(atlas.MaxPages - 1)
	resHi := Resources{
		MaskAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 8, MaxPageSize: 8, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
	}
	resHi.MaskAtlas.EnsurePageSnapshot(hiSlot, 8, 8, 1, 1)
	var hiWriter StreamWriter
	hiPkt, err := hiWriter.EncodeFrame(nil, plan2, resHi, true)
	if err != nil {
		t.Fatalf("EncodeFrame high page: %v", err)
	}
	restricted := StreamReader{MaxAllowedPage: atlas.MaxPages - 1}
	if _, err := restricted.DecodeFrame(hiPkt, &dstPlan, dstRes); err != nil {
		t.Fatalf("DecodeFrame restricted: %v", err)
	}
	if dstRes.MaskAtlas.Page(hiSlot) != nil {
		t.Fatal("restricted StreamReader allowed reserved host page slot")
	}
}

type recordingAtlasUploader struct {
	ensured  []uint64
	uploaded [][]byte
}

func (u *recordingAtlasUploader) EnsurePage(_ scene.AtlasKind, _ atlas.PageID, _, _, _ int, gen uint64) {
	u.ensured = append(u.ensured, gen)
}

func (u *recordingAtlasUploader) UploadRect(_ scene.AtlasKind, _ atlas.PageID, _ image.Rectangle, pix []byte, _ int) {
	cp := append([]byte(nil), pix...)
	u.uploaded = append(u.uploaded, cp)
}

func (u *recordingAtlasUploader) ReleasePage(_ scene.AtlasKind, _ atlas.PageID) {}

func TestStreamReaderGenOffsetForcesPersistentAtlasResync(t *testing.T) {
	t.Parallel()
	dstRes := Resources{
		MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		Images:     NewImageCache(64 * 1024),
	}

	var reader StreamReader
	var dstPlan scene.FramePlan
	var persistSync AtlasSync
	var up recordingAtlasUploader

	// Producer #1: page 0 with gen=1 and 3 incremental Puts (version == 3, pixel == 0x41).
	mask1 := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 4})
	for i := range 3 {
		slot, ok := mask1.Alloc(4, 4, 1)
		if !ok {
			t.Fatalf("mask1.Alloc %d failed", i)
		}
		pix := make([]byte, 4*4)
		for j := range pix {
			pix[j] = 0x41
		}
		mask1.Put(slot, pix, 4)
	}
	sc1 := scene.NewScene(nil)
	plan1 := sc1.Compile(image.Rect(0, 0, 32, 32), 1, 0)
	var w1 StreamWriter
	pkt1, err := w1.EncodeFrame(nil, plan1, Resources{MaskAtlas: mask1}, true)
	if err != nil {
		t.Fatalf("EncodeFrame 1: %v", err)
	}
	if _, err := reader.DecodeFrame(pkt1, &dstPlan, dstRes); err != nil {
		t.Fatalf("DecodeFrame 1: %v", err)
	}
	persistSync.Sync(dstRes, &up)
	if len(up.ensured) != 1 || len(up.uploaded) == 0 {
		t.Fatalf("producer 1 sync unexpected: ensured=%v uploads=%d", up.ensured, len(up.uploaded))
	}

	// Simulate Process B reload: release pages and bump GenOffset.
	dstRes.MaskAtlas.ReleasePageSnapshot(0)
	reader.GenOffset += 1 << 32
	up.ensured = nil
	up.uploaded = nil

	// Producer #2: fresh PagedAtlas also starting at gen=1 with 1 Put (version == 1 < 3, pixel == 0xEE).
	mask2 := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 4})
	slot2, ok := mask2.Alloc(4, 4, 1)
	if !ok {
		t.Fatal("mask2.Alloc failed")
	}
	pix2 := make([]byte, 4*4)
	for j := range pix2 {
		pix2[j] = 0xEE
	}
	mask2.Put(slot2, pix2, 4)
	sc2 := scene.NewScene(nil)
	plan2 := sc2.Compile(image.Rect(0, 0, 32, 32), 1, 0)
	var w2 StreamWriter
	pkt2, err := w2.EncodeFrame(nil, plan2, Resources{MaskAtlas: mask2}, true)
	if err != nil {
		t.Fatalf("EncodeFrame 2: %v", err)
	}
	if _, err := reader.DecodeFrame(pkt2, &dstPlan, dstRes); err != nil {
		t.Fatalf("DecodeFrame 2: %v", err)
	}
	persistSync.Sync(dstRes, &up)

	wantGen := uint64(1) + (uint64(1) << 32)
	if len(up.ensured) != 1 || up.ensured[0] != wantGen {
		t.Fatalf("producer 2 EnsurePage gens = %v, want [%d]", up.ensured, wantGen)
	}
	foundEE := false
	for _, buf := range up.uploaded {
		if bytes.Contains(buf, []byte{0xEE, 0xEE, 0xEE, 0xEE}) {
			foundEE = true
			break
		}
	}
	if !foundEE {
		t.Fatalf("persistent AtlasSync did not re-upload producer 2 pixel bytes after GenOffset reload (uploads=%d)", len(up.uploaded))
	}
}

func checkStructFieldCoverage(t *testing.T, structType reflect.Type, expected map[string]bool) {
	t.Helper()
	seen := make(map[string]bool, structType.NumField())
	for i := range structType.NumField() {
		f := structType.Field(i)
		if !f.IsExported() {
			continue
		}
		seen[f.Name] = true
		if _, ok := expected[f.Name]; !ok {
			t.Errorf("%s.%s is missing from stream codec coverage list; update gfx/gpu/stream.go and this test", structType.Name(), f.Name)
		}
	}
	for name := range expected {
		if !seen[name] {
			t.Errorf("expected field %s.%s no longer exists on struct; update coverage list", structType.Name(), name)
		}
	}
}

func TestStreamCoversAllFramePlanFields(t *testing.T) {
	t.Parallel()
	framePlanFields := map[string]bool{
		"Viewport":          true,
		"Scale":             true,
		"BufferAge":         true,
		"LayersVersion":     true,
		"LayersResolveSeq":  true,
		"LayerOrderSeq":     true,
		"Flags":             true,
		"Primitives":        true,
		"Layers":            true,
		"LayerPaintRank":    true,
		"Clips":             true,
		"Params":            true,
		"Brushes":           true,
		"GradientStops":     true,
		"CurveShapes":       true,
		"CurveSegs":         true,
		"CurveBands":        true,
		"CurveIndices":      true,
		"CurvesDirty":       true,
		"SlabDirty":         true,
		"ParamDirty":        true,
		"BrushDirty":        true,
		"LayerDirty":        true,
		"LayersDirty":       true,
		"ClipsDirty":        true,
		"StopsDirty":        true,
		"SlabReallocated":   true,
		"Batches":           true,
		"BatchBounds":       true,
		"EarlyZBatches":     true,
		"EarlyZBatchBounds": true,
		"EarlyZOrders":      true,
		"EarlyZTotalPrims":  true,
		"IndirectGroups":    true,
		"PrimIndices":       true,
		"PrimDepths":        true,
		"IndirectDirty":     true,
		"Transforms3D":      true,
		"Transforms3DDirty": true,
		"CustomBindings":    true,
		"Passes":            true,
		"PassOps":           true,
		"CachedLayers":      true,
		"CompositorLayers":  true,
		"DamageRects":       true,
		"DamageUnion":       true,
		"FullDamage":        true,
		"Stats":             true,
	}
	compileStatsFields := map[string]bool{
		"LiveChunks":       true,
		"LivePrimitives":   true,
		"VisibleChunks":    true,
		"BatchCount":       true,
		"PromotedLayers":   true,
		"DirtyPrimitives":  true,
		"DirtyParams":      true,
		"DamageRectCount":  true,
		"ClipTiers":        true,
		"EarlyZSkipReason": true,
		"TileCacheHits":    true,
		"TileCacheMisses":  true,
	}

	checkStructFieldCoverage(t, reflect.TypeOf(scene.FramePlan{}), framePlanFields)
	checkStructFieldCoverage(t, reflect.TypeOf(scene.CompileStats{}), compileStatsFields)

	var w StreamWriter
	var r StreamReader
	in := scene.FramePlan{
		Viewport: image.Rect(0, 0, 128, 64),
		Scale:    1,
		Stats: scene.CompileStats{
			LiveChunks:       3,
			EarlyZSkipReason: "below-coverage-threshold",
			TileCacheHits:    5,
			TileCacheMisses:  2,
		},
	}
	pkt, err := w.EncodeFrame(nil, &in, Resources{}, true)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	var out scene.FramePlan
	if _, err := r.DecodeFrame(pkt, &out, Resources{}); err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if out.Stats.EarlyZSkipReason != "below-coverage-threshold" || out.Stats.TileCacheHits != 5 || out.Stats.TileCacheMisses != 2 {
		t.Fatalf("round-trip CompileStats mismatch: %+v", out.Stats)
	}
}
