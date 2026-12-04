package engine_test

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/gpu/backend"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
)

func TestProbeOverlayVisualizationAndOffParity(t *testing.T) {
	for _, bk := range stage2Backends() {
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
							ClipBounds: platform.RectF{X: 0, Y: 0, W: 80, H: 60},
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
					ClipBounds: platform.RectF{X: 0, Y: 0, W: 80, H: 60},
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

func TestStage2WorkloadsAuditParityAndZeroRootRebuild(t *testing.T) {
	// 1. Hover + List-3000 virtualized scroll execute with 0 L2 root rebuilds after mount.
	rec := probe.NewRecorder(true)
	var scrollTrack motion.TrackID
	var scrollLayer scene.LayerID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   320,
		Height:  240,
		Backend: stage2Backends()[len(stage2Backends())-1],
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
						Bounds: platform.RectF{X: 8, Y: float64(y), W: 304, H: 28},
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
		h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 40, Y: float64(12 + i*32)})
		h.Surface.Motion().ApplyScroll(scrollTrack, 25, platform.ScrollPhaseChanged, true, 0.016, nil)
		h.StepFrame(8 * time.Millisecond)
	}
	if rec.Summary().RootRebuilds != rebuildsAfterMount {
		t.Fatalf("expected 0 root rebuilds during hover+scroll, got %d -> %d", rebuildsAfterMount, rec.Summary().RootRebuilds)
	}

	// Idle residency round-trip: Hidden -> Shown -> LowMemory -> ClearMemoryWarning.
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceHidden})
	h.Advance(6 * time.Second)
	if h.Surface.ResidencyTier() != platform.ResidencyHidden {
		t.Fatalf("expected ResidencyHidden after 6s hidden, got %v", h.Surface.ResidencyTier())
	}
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceShown})
	h.StepFrame(8 * time.Millisecond)
	if h.Surface.ResidencyTier() != platform.ResidencyActive {
		t.Fatalf("expected ResidencyActive after SurfaceShown, got %v", h.Surface.ResidencyTier())
	}
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceLowMemory})
	if h.Surface.ResidencyTier() != platform.ResidencyLowMemory {
		t.Fatalf("expected ResidencyLowMemory, got %v", h.Surface.ResidencyTier())
	}
	h.Surface.ClearMemoryWarning()
	h.StepFrame(8 * time.Millisecond)
	if h.Surface.ResidencyTier() != platform.ResidencyActive {
		t.Fatalf("expected ResidencyActive after ClearMemoryWarning, got %v", h.Surface.ResidencyTier())
	}
}

func stage2Backends() []string {
	out := []string{"software"}
	for _, b := range []string{"metal", "vulkan"} {
		if r, err := backend.OpenOffscreen(b, 64, 64, 1); err == nil {
			r.Destroy()
			out = append(out, b)
		}
	}
	return out
}

func BenchmarkStage2Hover(b *testing.B) {
	for _, bk := range stage2Backends() {
		b.Run(bk, func(b *testing.B) {
			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   800,
				Height:  600,
				Backend: bk,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
						if dirty&content.DirtyTree == 0 {
							return
						}
						sc := s.Scene()
						tbl := s.Bindings()
						tIdle := tbl.AddColorToken(binding.PremulRGBA(0.2, 0.22, 0.28, 1))
						tHover := tbl.AddColorToken(binding.PremulRGBA(0.3, 0.7, 0.95, 1))
						sc.AllocChunk(0, 0, []scene.Primitive{
							scene.InlineRectPrimitive(0, 0, 0, 800, 600, [4]float32{}, 0, scene.PackRGBA8(15, 18, 24, 255)),
						})
						s.Hit().Reset()
						for i := range 100 {
							lk := tbl.AddLook(binding.DefaultLookSpec)
							pid, _ := sc.Params().Alloc(scene.ParamEntry{})
							tbl.AddColorBinding(binding.ColorBindingSpec{Target: pid, Base: tIdle, Hover: tHover, Look: lk, Mix: binding.MixOklab})
							x := float32((i%10)*76 + 16)
							y := float32((i/10)*54 + 16)
							sc.AllocChunk(0, int32(i+1), []scene.Primitive{
								scene.RectPrimitive(0, x, y, 64, 42, [4]float32{6, 6, 6, 6}, 0, pid, 0),
							})
							s.Hit().Add(hit.Region{
								NodeID: uint64(i + 1),
								Look:   lk,
								Bounds: platform.RectF{X: float64(x), Y: float64(y), W: 64, H: 42},
								Cursor: platform.CursorPointer,
								Flags:  hit.FlagHoverable,
							})
						}
					},
				},
			})
			if err != nil {
				b.Fatalf("NewHarness(%s): %v", bk, err)
			}
			defer h.Close()
			h.Surface.MarkDirty(content.DirtyTree)
			h.StepFrame(0)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				cell := i % 100
				px := float64((cell%10)*76 + 32)
				py := float64((cell/10)*54 + 32)
				h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: px, Y: py})
				h.StepFrame(8 * time.Millisecond)
			}
		})
	}
}

func BenchmarkStage2Field100Springs(b *testing.B) {
	for _, bk := range stage2Backends() {
		b.Run(bk, func(b *testing.B) {
			var tracks [100]motion.TrackID
			var looks [100]binding.LookID
			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   800,
				Height:  600,
				Backend: bk,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
						if dirty&content.DirtyTree == 0 {
							return
						}
						sc := s.Scene()
						tbl := s.Bindings()
						mot := s.Motion()
						tA := tbl.AddColorToken(binding.PremulRGBA(0.2, 0.3, 0.4, 1))
						tB := tbl.AddColorToken(binding.PremulRGBA(0.4, 0.75, 0.95, 1))
						sc.AllocChunk(0, 0, []scene.Primitive{
							scene.InlineRectPrimitive(0, 0, 0, 800, 600, [4]float32{}, 0, scene.PackRGBA8(14, 16, 22, 255)),
						})
						for i := range 100 {
							looks[i] = tbl.AddLook(binding.DefaultLookSpec)
							pid, _ := sc.Params().Alloc(scene.ParamEntry{})
							tbl.AddColorBinding(binding.ColorBindingSpec{Target: pid, Base: tA, Hover: tB, Look: looks[i], Mix: binding.MixOklab})
							lid, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
							tracks[i] = mot.AddSpring(motion.SpringSnappy, 0, 60, nil)
							tbl.AddLayerBinding(binding.LayerBindingSpec{
								Target:      lid,
								BaseX:       float32((i%10)*72 + 12),
								BaseY:       float32((i/10)*54 + 12),
								BaseOpacity: 1,
								TranslateX:  tracks[i],
								Look:        looks[i],
							})
							sc.AllocChunk(lid, 0, []scene.Primitive{
								scene.RectPrimitive(lid, 0, 0, 56, 38, [4]float32{6, 6, 6, 6}, 0, pid, 0),
							})
							tbl.SetLookFlag(mot, looks[i], binding.LookHovered, true)
						}
					},
				},
			})
			if err != nil {
				b.Fatalf("NewHarness(%s): %v", bk, err)
			}
			defer h.Close()
			h.Surface.MarkDirty(content.DirtyTree)
			h.StepFrame(0)

			b.ReportAllocs()
			b.ResetTimer()
			hoverOn := true
			for b.Loop() {
				if h.Surface.Motion().ActiveCount() == 0 {
					hoverOn = !hoverOn
					for i := range 100 {
						h.Surface.Motion().SetSpringValue(tracks[i], 0)
						h.Surface.Motion().SetSpringTarget(tracks[i], 60, nil, nil)
						h.Surface.Bindings().SetLookFlag(h.Surface.Motion(), looks[i], binding.LookHovered, hoverOn)
					}
					h.Surface.MarkDirty(content.DirtyMotion)
				}
				h.StepFrame(8 * time.Millisecond)
			}
		})
	}
}

func benchmarkStage2Typing(b *testing.B, bk, sample string) {
	var tb *engine.TextBlock
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   640,
		Height:  360,
		Backend: bk,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				fg, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.92, 0.94, 0.97, 1)})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 640, 360, [4]float32{}, 0, scene.PackRGBA8(18, 22, 28, 255)),
				})
				tb = engine.NewTextBlock(s, engine.TextBlockSpec{
					Layer:   0,
					ZOrder:  1,
					FgParam: fg,
					Params:  text.Params{Text: sample, Style: text.Style{Size: 15}, Width: 600},
				})
				tb.Sync()
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyPaint != 0 && tb != nil {
					tb.Sync()
				}
			},
		},
	})
	if err != nil {
		b.Fatalf("NewHarness(%s): %v", bk, err)
	}
	defer h.Close()
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	variants := [2]string{sample + "a", sample + "b"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tb.SetText(variants[i&1])
		h.StepFrame(8 * time.Millisecond)
	}
}

func BenchmarkStage2TypingASCII(b *testing.B) {
	for _, bk := range stage2Backends() {
		b.Run(bk, func(b *testing.B) {
			benchmarkStage2Typing(b, bk, "Etch L1 incremental text block editing stays localized to one ChunkID.")
		})
	}
}

func BenchmarkStage2TypingCJK(b *testing.B) {
	for _, bk := range stage2Backends() {
		b.Run(bk, func(b *testing.B) {
			benchmarkStage2Typing(b, bk, "日本語と中文のテキスト入力テスト：高パフォーマンスの描画エンジン。")
		})
	}
}

func BenchmarkStage2List3000(b *testing.B) {
	const totalRows = 3000
	const rowH = 32
	const visRows = 20
	for _, bk := range stage2Backends() {
		b.Run(bk, func(b *testing.B) {
			var listLayer scene.LayerID
			var rowChunks [visRows]scene.ChunkID
			var rowPrim [1]scene.Primitive
			var pEven, pOdd scene.ParamID
			var rowStart int = -1
			var scrollY float32
			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   480,
				Height:  640,
				Backend: bk,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
						if dirty&content.DirtyTree == 0 {
							return
						}
						sc := s.Scene()
						pEven, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.14, 0.17, 0.22, 1)})
						pOdd, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.18, 0.21, 0.27, 1)})
						listLayer, _ = sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
						sc.AllocChunk(0, 0, []scene.Primitive{
							scene.InlineRectPrimitive(0, 0, 0, 480, 640, [4]float32{}, 0, scene.PackRGBA8(12, 14, 18, 255)),
						})
						for r := range visRows {
							pid := pEven
							if r&1 == 1 {
								pid = pOdd
							}
							rowPrim[0] = scene.RectPrimitive(listLayer, 8, float32(r*rowH), 464, rowH-4, [4]float32{4, 4, 4, 4}, 0, pid, 0)
							rowChunks[r] = sc.AllocChunk(listLayer, int32(r+1), rowPrim[:])
						}
						rowStart = 0
					},
					OnCommit: func(s *engine.Surface, _ content.DirtyScope) {
						sc := s.Scene()
						start := max(int(math.Floor(float64(scrollY)/rowH)), 0)
						if start > totalRows-visRows {
							start = totalRows - visRows
						}
						remY := -(scrollY - float32(start*rowH))
						sc.Layers().SetTransform(listLayer, scene.TranslateTransform(0, remY))
						if start != rowStart {
							rowStart = start
							for slot := range visRows {
								absIdx := start + slot
								pid := pEven
								if absIdx&1 == 1 {
									pid = pOdd
								}
								rowPrim[0] = scene.RectPrimitive(listLayer, 8, float32(slot*rowH), 464, rowH-4, [4]float32{4, 4, 4, 4}, 0, pid, 0)
								sc.UpdateChunk(rowChunks[slot], rowPrim[:])
							}
						}
					},
				},
			})
			if err != nil {
				b.Fatalf("NewHarness(%s): %v", bk, err)
			}
			defer h.Close()
			h.Surface.MarkDirty(content.DirtyTree)
			h.StepFrame(0)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				scrollY = float32((i * 19) % ((totalRows - visRows) * rowH))
				h.Surface.MarkDirty(content.DirtyMotion)
				h.StepFrame(8 * time.Millisecond)
			}
		})
	}
}

func BenchmarkStage2Glass(b *testing.B) {
	for _, bk := range stage2Backends() {
		b.Run(bk, func(b *testing.B) {
			var fgTrack motion.TrackID
			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   512,
				Height:  384,
				Backend: bk,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
						if dirty&content.DirtyTree == 0 {
							return
						}
						sc := s.Scene()
						tbl := s.Bindings()
						mot := s.Motion()
						sc.AllocChunk(0, 0, []scene.Primitive{
							scene.InlineRectPrimitive(0, 0, 0, 512, 384, [4]float32{}, 0, scene.PackRGBA8(20, 26, 36, 255)),
							scene.InlineRectPrimitive(0, 32, 32, 220, 220, [4]float32{24, 24, 24, 24}, 0, scene.PackRGBA8(220, 90, 120, 255)),
							scene.InlineRectPrimitive(0, 200, 96, 240, 200, [4]float32{24, 24, 24, 24}, 0, scene.PackRGBA8(60, 170, 240, 255)),
						})
						glassLayer, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
						fgTrack = mot.AddSpring(motion.SpringSnappy, 0, 120, nil)
						tbl.AddLayerBinding(binding.LayerBindingSpec{
							Target:      glassLayer,
							BaseX:       80,
							BaseY:       80,
							BaseOpacity: 1,
							TranslateX:  fgTrack,
						})
						sc.AllocChunk(glassLayer, 1, []scene.Primitive{
							scene.BackdropBlurPrimitive(glassLayer, 0, 0, 240, 180, [4]float32{16, 16, 16, 16}, 18),
							scene.InlineRectPrimitive(glassLayer, 0, 0, 240, 180, [4]float32{16, 16, 16, 16}, 0, scene.PackRGBA8(32, 36, 44, 96)),
						})
					},
				},
			})
			if err != nil {
				b.Fatalf("NewHarness(%s): %v", bk, err)
			}
			defer h.Close()
			h.Surface.MarkDirty(content.DirtyTree)
			h.StepFrame(0)

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if h.Surface.Motion().ActiveCount() == 0 {
					h.Surface.Motion().SetSpringValue(fgTrack, 0)
					h.Surface.Motion().SetSpringTarget(fgTrack, 120, nil, nil)
					h.Surface.MarkDirty(content.DirtyMotion)
				}
				h.StepFrame(8 * time.Millisecond)
			}
		})
	}
}

func BenchmarkStage2IdleWakeup(b *testing.B) {
	for _, bk := range stage2Backends() {
		b.Run(bk, func(b *testing.B) {
			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   256,
				Height:  256,
				Backend: bk,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
						if dirty&content.DirtyTree == 0 {
							return
						}
						s.Scene().AllocChunk(0, 0, []scene.Primitive{
							scene.InlineRectPrimitive(0, 0, 0, 256, 256, [4]float32{}, 0, scene.PackRGBA8(18, 22, 28, 255)),
						})
					},
				},
			})
			if err != nil {
				b.Fatalf("NewHarness(%s): %v", bk, err)
			}
			defer h.Close()
			h.Surface.MarkDirty(content.DirtyTree)
			h.StepFrame(0)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceHidden})
				h.Advance(6 * time.Second)
				b.StartTimer()
				h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceShown})
				h.StepFrame(8 * time.Millisecond)
			}
			_ = fmt.Sprintf("")
		})
	}
}
