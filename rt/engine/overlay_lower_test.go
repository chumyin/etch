package engine_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/motion"
)

func TestAmbientPacingFrameRateAndMixedFullRate(t *testing.T) {
	t.Parallel()
	var trk motion.TrackID
	var sp motion.TrackID
	addSpring := false
	built := false

	var h *enginetest.Harness
	var err error
	h, err = enginetest.NewHarness(enginetest.HarnessOptions{
		Width:     160,
		Height:    120,
		RefreshHz: 120,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				if built {
					return
				}
				built = true
				sc := s.Scene()
				lid, _ := sc.Layers().Alloc(scene.LayerDesc{
					Parent:    0,
					Flags:     scene.LayerVisible,
					Opacity:   1,
					Transform: scene.IdentityTransform(),
				})
				sc.AllocChunk(lid, 0, []scene.Primitive{
					scene.InlineRectPrimitive(lid, 20, 20, 4, 20, [4]float32{1, 1, 1, 1}, 0, scene.PackRGBA8(255, 255, 255, 255)),
				})
				trk = s.Motion().AddTween(motion.TweenSpec{
					Duration:  1200 * time.Millisecond,
					Repeat:    -1,
					Cadence:   motion.CadenceAmbient,
					CurveKind: motion.CurveCosine,
				}, 1, 0, nil)
				s.Bindings().AddLayerBinding(binding.LayerBindingSpec{
					Target:      lid,
					BaseScaleX:  1,
					BaseScaleY:  1,
					BaseOpacity: 1,
					Opacity:     trk,
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	if got := h.FakeSurface().FrameRate(); got != 30 {
		t.Fatalf("ambient FrameRate = %v, want 30", got)
	}
	if h.FramePending() {
		t.Fatal("expected FramePending() == false while sleeping between 30 Hz ambient ticks")
	}

	framesBefore := h.FakeSurface().Frames()
	// Advance 100ms in 1/120s steps (~3 timer wakes at 30 Hz, far fewer than 12 at 120 Hz).
	for range 12 {
		h.StepFrame(time.Second / 120)
	}
	delta := h.FakeSurface().Frames() - framesBefore
	if delta < 2 || delta > 4 {
		t.Fatalf("30 Hz ambient frames over 100ms = %d, want 2..4", delta)
	}

	// Mixing a full-rate spring restores SetFrameRate(0) and immediate pacing.
	if !addSpring {
		addSpring = true
		sp = h.Surface.Motion().AddSpring(motion.SpringSnappy, 0, 100, nil)
	}
	h.StepFrame(time.Second / 30)
	if got := h.FakeSurface().FrameRate(); got != 0 {
		t.Fatalf("mixed spring FrameRate = %v, want 0 (native max)", got)
	}
	if !h.FramePending() {
		t.Fatal("expected FramePending() == true while full-rate spring is active")
	}
	h.Surface.Motion().ReleaseSpring(sp)
}

func TestOverlayLoweringPromoteCaptureOccludeDemote(t *testing.T) {
	t.Parallel()
	occlude := false
	var occlLayer scene.LayerID
	var caretLayer scene.LayerID

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:     160,
		Height:    120,
		RefreshHz: 120,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				sc := s.Scene()
				bg, _ := sc.Layers().Alloc(scene.LayerDesc{
					Parent:    0,
					Flags:     scene.LayerVisible,
					Opacity:   1,
					Transform: scene.IdentityTransform(),
				})
				sc.AllocChunk(bg, 0, []scene.Primitive{
					scene.InlineRectPrimitive(bg, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
				})

				caretLayer, _ = sc.Layers().Alloc(scene.LayerDesc{
					Parent:     0,
					Flags:      scene.LayerVisible | scene.LayerClipRect,
					ZOrder:     1,
					Opacity:    1,
					Transform:  scene.IdentityTransform(),
					ClipBounds: geom.RectF{X: 0, Y: 0, W: 160, H: 120},
				})
				sc.AllocChunk(caretLayer, 1, []scene.Primitive{
					scene.InlineRectPrimitive(caretLayer, 40, 40, 4, 24, [4]float32{1, 1, 1, 1}, 0, scene.PackRGBA8(255, 255, 255, 255)),
				})
				trk := s.Motion().AddTween(motion.TweenSpec{
					Duration:  1200 * time.Millisecond,
					Repeat:    -1,
					Cadence:   motion.CadenceAmbient,
					CurveKind: motion.CurveCosine,
				}, 1, 0, nil)
				s.Bindings().AddLayerBinding(binding.LayerBindingSpec{
					Target:      caretLayer,
					BaseScaleX:  1,
					BaseScaleY:  1,
					BaseOpacity: 1,
					Opacity:     trk,
				})

				occlLayer, _ = sc.Layers().Alloc(scene.LayerDesc{
					Parent:    0,
					Flags:     scene.LayerVisible,
					ZOrder:    2,
					Opacity:   1,
					Transform: scene.IdentityTransform(),
				})
				sc.AllocChunk(occlLayer, 2, []scene.Primitive{
					scene.InlineRectPrimitive(occlLayer, 35, 35, 20, 40, [4]float32{}, 0, scene.PackRGBA8(200, 0, 0, 128)),
				})
				if !occlude {
					if desc, ok := sc.Layers().Get(occlLayer); ok {
						desc.Flags &^= scene.LayerVisible
						sc.Layers().Set(occlLayer, desc)
					}
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	fs := h.FakeSurface()
	fs.SetOverlayAccept(true)
	h.SetSyncOverlays(fs.SyncOverlays)

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	overlays := fs.OverlayLayers()
	if len(overlays) != 1 || overlays[0].ID != uint64(caretLayer) {
		t.Fatalf("OverlayLayers = %+v, want 1 layer (%d)", overlays, caretLayer)
	}
	if len(overlays[0].Anims) != 1 {
		t.Fatalf("OverlayLayers[0].Anims = %+v, want 1 anim", overlays[0].Anims)
	}
	if h.FramePending() {
		t.Fatal("expected FramePending() == false once lowered to OS compositor overlay")
	}

	// Advancing time with zero user input must execute zero GPU frames.
	framesBefore := fs.Frames()
	h.Advance(600 * time.Millisecond)
	if got := fs.Frames(); got != framesBefore {
		t.Fatalf("expected 0 GPU frames while OS compositor overlay active, got %d", got-framesBefore)
	}

	// Capture() demotes overlays, advances/renders the GPU frame at the current trough (600ms -> alpha=0),
	// and preserves accurate readback pixels matching background!
	w, _, rgba := h.Surface.Capture()
	if len(rgba) == 0 || w <= 0 {
		t.Fatal("Capture returned empty pixels")
	}
	if len(fs.OverlayLayers()) != 0 {
		t.Fatal("expected Capture() to demote OS compositor overlays cleanly")
	}
	off := (50*w + 41) * 4
	if rgba[off] > 20 || rgba[off+1] > 30 || rgba[off+2] > 40 {
		t.Fatalf("Capture pixel at lowered trough (41,50) = %v, want dark bg (10,20,30)", rgba[off:off+4])
	}

	// Next frame re-promotes automatically.
	h.StepFrame(16 * time.Millisecond)
	if len(fs.OverlayLayers()) != 1 {
		t.Fatalf("expected automatic re-promotion after Capture wakeup, got %d overlays", len(fs.OverlayLayers()))
	}

	// Making an overlapping layer visible above caretLayer must prevent overlay promotion and restore L1 pacing.
	occlude = true
	if desc, ok := h.Surface.Scene().Layers().Get(occlLayer); ok {
		desc.Flags |= scene.LayerVisible
		h.Surface.Scene().Layers().Set(occlLayer, desc)
	}
	h.Surface.MarkDirty(content.DirtyLayout)
	h.StepFrame(16 * time.Millisecond)
	if len(fs.OverlayLayers()) != 0 {
		t.Fatalf("expected occluded layer NOT to promote, got %+v", fs.OverlayLayers())
	}
	if got := fs.FrameRate(); got != 30 {
		t.Fatalf("expected Layer 1 fallback FrameRate=30 when occluded, got %v", got)
	}
}
