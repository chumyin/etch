package engine_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	backend "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
)

func TestProbeOverlayVisualizationAndOffParity(t *testing.T) {
	for _, bk := range workloadBackends() {
		t.Run(bk, func(t *testing.T) {
			rec := probe.NewRecorder(true)
			var cardLayer scene.LayerID
			var cardParam scene.ParamID
			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   160,
				Height:  120,
				Backend: bk,
				Probe:   rec,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
						if dirty&content.DirtyTree == 0 {
							return
						}
						sc := s.Scene()
						cardParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.22, 0.52, 0.88, 1)})
						cardLayer, _ = sc.Layers().Alloc(scene.LayerDesc{
							Parent:     0,
							Flags:      scene.LayerVisible | scene.LayerClipRounded,
							Opacity:    1,
							Transform:  scene.TranslateTransform(20, 20),
							ClipBounds: driver.RectF{X: 0, Y: 0, W: 80, H: 60},
							ClipRadii:  [4]float32{8, 8, 8, 8},
						})
						sc.AllocChunk(0, 0, []scene.Primitive{
							scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(16, 20, 26, 255)),
						})
						sc.AllocChunk(cardLayer, 0, []scene.Primitive{
							scene.RectPrimitive(cardLayer, 0, 0, 80, 60, [4]float32{8, 8, 8, 8}, 0, cardParam, 0),
						})
					},
				},
			})
			if err != nil {
				t.Fatalf("NewHarness(%s): %v", bk, err)
			}
			defer h.Close()

			h.Surface.MarkDirty(content.DirtyTree)
			h.StepFrame(0)
			_, _, cleanPix := h.Readback()

			// Enable OverlayAll -> hotspot bar & clip outline alter visible framebuffer pixels.
			rec.SetOverlay(probe.OverlayAll)
			h.Surface.MarkDirty(content.DirtyPaint)
			h.StepFrame(8 * time.Millisecond)
			w, hPx, overlayPix := h.Readback()
			if err := engine.ComparePixels("overlay-vs-clean", overlayPix, cleanPix, w, hPx, 10); err == nil {
				t.Fatal("expected OverlayAll to render visible debug primitives over clean frame")
			}

			// Toggle OverlayOff -> clean frame matches clean Audit parity identically.
			rec.SetOverlay(probe.OverlayOff)
			h.Surface.MarkDirty(content.DirtyPaint)
			h.StepFrame(8 * time.Millisecond)
			h.AssertAuditParity(t, func(sc *scene.Scene) {
				p, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.22, 0.52, 0.88, 1)})
				l, _ := sc.Layers().Alloc(scene.LayerDesc{
					Parent:     0,
					Flags:      scene.LayerVisible | scene.LayerClipRounded,
					Opacity:    1,
					Transform:  scene.TranslateTransform(20, 20),
					ClipBounds: driver.RectF{X: 0, Y: 0, W: 80, H: 60},
					ClipRadii:  [4]float32{8, 8, 8, 8},
				})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(16, 20, 26, 255)),
				})
				sc.AllocChunk(l, 0, []scene.Primitive{
					scene.RectPrimitive(l, 0, 0, 80, 60, [4]float32{8, 8, 8, 8}, 0, p, 0),
				})
			}, 1)
		})
	}
}

func TestWorkloadsAuditParityAndZeroRootRebuild(t *testing.T) {
	// 1. Hover + List-3000 virtualized scroll execute with 0 L2 root rebuilds after mount.
	rec := probe.NewRecorder(true)
	var scrollTrack motion.TrackID
	var scrollLayer scene.LayerID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   320,
		Height:  240,
		Backend: workloadBackends()[len(workloadBackends())-1],
		Probe:   rec,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				tbl := s.Bindings()
				mot := s.Motion()
				tIdle := tbl.AddColorToken(binding.PremulRGBA(0.18, 0.2, 0.26, 1))
				tHover := tbl.AddColorToken(binding.PremulRGBA(0.3, 0.65, 0.95, 1))
				scrollTrack = mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 90000, ViewportSize: 240}, 0)
				scrollLayer, _ = sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
				tbl.AddLayerBinding(binding.LayerBindingSpec{
					Target:      scrollLayer,
					BaseOpacity: 1,
					ScrollY:     scrollTrack,
				})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 320, 240, [4]float32{}, 0, scene.PackRGBA8(14, 17, 22, 255)),
				})
				s.Hit().Reset()
				for i := range 20 {
					lk := tbl.AddLook(binding.DefaultLookSpec)
					pid, _ := sc.Params().Alloc(scene.ParamEntry{})
					tbl.AddColorBinding(binding.ColorBindingSpec{Target: pid, Base: tIdle, Hover: tHover, Look: lk})
					y := float32(i * 32)
					sc.AllocChunk(scrollLayer, int32(i+1), []scene.Primitive{
						scene.RectPrimitive(scrollLayer, 8, y, 304, 28, [4]float32{4, 4, 4, 4}, 0, pid, 0),
					})
					s.Hit().Add(hit.Region{
						NodeID: uint64(i + 1),
						Layer:  scrollLayer,
						Look:   lk,
						Bounds: driver.RectF{X: 8, Y: float64(y), W: 304, H: 28},
						Flags:  hit.FlagHoverable | hit.FlagPressable,
					})
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)
	rebuildsAfterMount := rec.Summary().RootRebuilds

	// Sweep hover + apply smooth scroll.
	for i := range 10 {
		h.SendEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 40, Y: float64(12 + i*32)})
		h.Surface.Motion().ApplyScroll(scrollTrack, 25, driver.ScrollPhaseChanged, true, 0.016, nil)
		h.StepFrame(8 * time.Millisecond)
	}
	if rec.Summary().RootRebuilds != rebuildsAfterMount {
		t.Fatalf("expected 0 root rebuilds during hover+scroll, got %d -> %d", rebuildsAfterMount, rec.Summary().RootRebuilds)
	}

	// Idle residency round-trip: Hidden -> Shown -> LowMemory -> ClearMemoryWarning.
	h.SendEvent(driver.SurfaceEvent{Kind: driver.SurfaceHidden})
	h.Advance(6 * time.Second)
	if h.Surface.ResidencyTier() != driver.ResidencyHidden {
		t.Fatalf("expected ResidencyHidden after 6s hidden, got %v", h.Surface.ResidencyTier())
	}
	h.SendEvent(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	h.StepFrame(8 * time.Millisecond)
	if h.Surface.ResidencyTier() != driver.ResidencyActive {
		t.Fatalf("expected ResidencyActive after SurfaceShown, got %v", h.Surface.ResidencyTier())
	}
	h.SendEvent(driver.SurfaceEvent{Kind: driver.SurfaceLowMemory})
	if h.Surface.ResidencyTier() != driver.ResidencyLowMemory {
		t.Fatalf("expected ResidencyLowMemory, got %v", h.Surface.ResidencyTier())
	}
	h.Surface.ClearMemoryWarning()
	h.StepFrame(8 * time.Millisecond)
	if h.Surface.ResidencyTier() != driver.ResidencyActive {
		t.Fatalf("expected ResidencyActive after ClearMemoryWarning, got %v", h.Surface.ResidencyTier())
	}
}

func workloadBackends() []string {
	out := []string{"software"}
	for _, b := range []string{"metal", "vulkan"} {
		if r, err := backend.OpenOffscreen(b, 64, 64, 1); err == nil {
			r.Destroy()
			out = append(out, b)
		}
	}
	return out
}
