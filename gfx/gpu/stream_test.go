package gpu

import (
	"bytes"
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/scene"
)

type spyRenderer struct {
	caps      Caps
	bufferAge int
	residency ResidencyTier
	resized   bool
	presented bool
	destroyed bool
	calls     int
}

func (s *spyRenderer) Caps() Caps                                          { return s.caps }
func (s *spyRenderer) BufferAge() int                                      { return s.bufferAge }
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

func TestTapRenderer(t *testing.T) {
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
	_ = tap.Present()
	tap.SetResidency(ResidencyHidden)
	tap.Destroy()
	if !spy.resized || !spy.presented || !spy.destroyed || spy.residency != ResidencyHidden {
		t.Fatal("TapRenderer lifecycle forwarding failed")
	}
}

func TestStreamWriterReaderIncrementalAndResources(t *testing.T) {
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
