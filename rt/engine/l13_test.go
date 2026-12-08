package engine_test

import (
	"math"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
)

func TestSurfaceHitRouterZeroL2HoverAndCursor(t *testing.T) {
	t.Parallel()
	var onEventCalls int
	var btnLook binding.LookID
	var btnParam scene.ParamID
	var tbl *binding.Table

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  200,
		Height: 120,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				sc := s.Scene()
				tbl = s.Bindings()
				tIdle := tbl.AddColorToken(binding.PremulRGBA(0.2, 0.2, 0.25, 1))
				tHover := tbl.AddColorToken(binding.PremulRGBA(0.3, 0.7, 0.95, 1))
				btnLook = tbl.AddLook(binding.DefaultLookSpec)
				btnParam, _ = sc.Params().Alloc(scene.ParamEntry{})
				tbl.AddColorBinding(binding.ColorBindingSpec{
					Target: btnParam,
					Base:   tIdle,
					Hover:  tHover,
					Look:   btnLook,
					Mix:    binding.MixOklab,
				})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 20, 20, 100, 40, [4]float32{6, 6, 6, 6}, 0, btnParam, 0),
				})
				s.Hit().Reset()
				s.Hit().Add(hit.Region{
					NodeID: 1,
					Layer:  0,
					Look:   btnLook,
					Bounds: driver.RectF{X: 20, Y: 20, W: 100, H: 40},
					Cursor: driver.CursorPointer,
					Flags:  hit.FlagHoverable | hit.FlagPressable,
					// HasHandler == false: hover must settle without calling OnEvent.
				})
			},
			OnEvent: func(s *engine.Surface, ev driver.SurfaceEvent) driver.EventOutcome {
				onEventCalls++
				return driver.OutcomeHandled
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	// Sweep pointer over Look-backed button -> updates cursor + LookHovered with 0 OnEvent calls.
	h.SendEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 50, Y: 35})
	if onEventCalls != 0 {
		t.Fatalf("expected 0 L2 OnEvent callbacks on passive hover, got %d", onEventCalls)
	}
	if h.Cursor() != driver.CursorPointer {
		t.Fatalf("expected CursorPointer, got %v", h.Cursor())
	}
	if tbl.LookFlagsOf(btnLook)&binding.LookHovered == 0 {
		t.Fatal("expected LookHovered set by hit.Router")
	}

	// Animate hover spring to completion.
	for range 80 {
		if !h.StepFrame(8 * time.Millisecond) {
			break
		}
	}
	col := h.Surface.Scene().Params().Entries()[btnParam].Color
	if col[2] < 0.8 {
		t.Fatalf("expected settled hover tint in Scene ParamTable, got %v", col)
	}
}

func TestSurfaceZeroL2ScrollRouting(t *testing.T) {
	t.Parallel()
	var onEventCalls int
	var scrollTrack motion.TrackID
	var layer scene.LayerID

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  200,
		Height: 160,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				sc := s.Scene()
				scrollTrack = s.Motion().AddScroll(motion.ScrollSpec{
					MinOffset:    0,
					MaxOffset:    800,
					ViewportSize: 160,
				}, 0)
				layer, _ = sc.Layers().Alloc(scene.LayerDesc{
					Parent:    0,
					Flags:     scene.LayerVisible | scene.LayerInMotion | scene.LayerClipRect,
					Opacity:   1,
					Transform: scene.IdentityTransform(),
					ClipBounds: driver.RectF{
						W: 200, H: 160,
					},
				})
				sc.AllocChunk(layer, 0, []scene.Primitive{
					scene.InlineRectPrimitive(layer, 10, 10, 180, 300, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(60, 130, 220, 255)),
				})
				s.Hit().Reset()
				s.Hit().Add(hit.Region{
					NodeID:  1,
					Layer:   0,
					Bounds:  driver.RectF{W: 200, H: 160},
					Flags:   hit.FlagScrollable | hit.FlagOpaque,
					ScrollY: scrollTrack,
					// HasHandler == false: scroll must route completely inside L1!
				})
			},
			OnEvent: func(s *engine.Surface, ev driver.SurfaceEvent) driver.EventOutcome {
				onEventCalls++
				return driver.OutcomeHandled
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	// Send trackpad scroll gesture over Surface -> drives scrollTrack smoothly with 0 L2 OnEvent calls.
	h.SendEvent(driver.SurfaceEvent{
		Kind:        driver.PointerScroll,
		X:           80,
		Y:           80,
		DY:          40,
		Precise:     true,
		ScrollPhase: driver.ScrollPhaseBegan,
		Timestamp:   16 * time.Millisecond,
	})
	h.SendEvent(driver.SurfaceEvent{
		Kind:        driver.PointerScroll,
		X:           80,
		Y:           80,
		DY:          50,
		Precise:     true,
		ScrollPhase: driver.ScrollPhaseChanged,
		Timestamp:   32 * time.Millisecond,
	})
	h.SendEvent(driver.SurfaceEvent{
		Kind:        driver.PointerScroll,
		X:           80,
		Y:           80,
		DY:          0,
		Precise:     true,
		ScrollPhase: driver.ScrollPhaseEnded,
		Timestamp:   48 * time.Millisecond,
	})

	if onEventCalls != 0 {
		t.Fatalf("expected 0 L2 OnEvent callbacks on passive L1 PointerScroll, got %d", onEventCalls)
	}
	if got := h.Surface.LastHit(); !got.ScrollHandled || got.NeedsL2 || got.ScrollTarget != 1 {
		t.Fatalf("expected LastHit.ScrollHandled=true ScrollTarget=1 NeedsL2=false, got %+v", got)
	}
	offAfterDrag, ok := h.Surface.Motion().Value(scrollTrack)
	if !ok || offAfterDrag < 80 {
		t.Fatalf("expected scrollTrack offset >= 80 after drag, got %v ok=%v", offAfterDrag, ok)
	}

	// Stepping frames after a phased trackpad drag produces 0 phantom decay and 0 L2 wakeups.
	h.StepFrame(8 * time.Millisecond)
	h.StepFrame(8 * time.Millisecond)
	if onEventCalls != 0 {
		t.Fatalf("expected 0 L2 OnEvent callbacks after trackpad scroll end, got %d", onEventCalls)
	}
	offAfterStep, _ := h.Surface.Motion().Value(scrollTrack)
	if offAfterStep != offAfterDrag {
		t.Fatalf("expected zero phantom decay beyond %v after trackpad ScrollPhaseEnded, got %v", offAfterDrag, offAfterStep)
	}

	// Discrete wheel notch animates smoothly in L1 across frames with 0 L2 OnEvent calls.
	h.SendEvent(driver.SurfaceEvent{
		Kind:        driver.PointerScroll,
		X:           80,
		Y:           80,
		DY:          40,
		Precise:     false,
		ScrollPhase: driver.ScrollPhaseNone,
		Timestamp:   64 * time.Millisecond,
	})
	h.StepFrame(8 * time.Millisecond)
	h.StepFrame(8 * time.Millisecond)
	if onEventCalls != 0 {
		t.Fatalf("expected 0 L2 OnEvent callbacks during discrete wheel smoothing, got %d", onEventCalls)
	}
	offAfterWheel, _ := h.Surface.Motion().Value(scrollTrack)
	if offAfterWheel <= offAfterDrag {
		t.Fatalf("expected L1 wheel animation beyond %v, got %v", offAfterDrag, offAfterWheel)
	}
}

func TestSlabAutoPinProtectsTextBlockFromHiddenShrink(t *testing.T) {
	t.Parallel()
	var tb *canvas.TextBlock
	var fgParam scene.ParamID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   180,
		Height:  80,
		Backend: "software",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				fgParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
				tb = canvas.NewTextBlock(s, canvas.TextBlockSpec{
					Layer:   0,
					ZOrder:  1,
					FgParam: fgParam,
					Shade:   text.Flat,
					Params:  text.Params{Text: "Retained glyphs!", Style: text.Style{Size: 16}, Width: 160},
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
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	maskPage := h.Runtime.AtlasPool.Mask.Page(0)
	if maskPage == nil || maskPage.Pins() == 0 {
		t.Fatalf("expected auto-pin on active TextBlock Mask page 0, got page=%v", maskPage)
	}

	// Hidden residency shrink must NOT reclaim the pinned glyph page.
	genBefore := maskPage.Generation()
	h.SendEvent(driver.SurfaceEvent{Kind: driver.SurfaceHidden})
	h.Advance(6 * time.Second)
	if maskPage.Generation() != genBefore || maskPage.Pins() == 0 {
		t.Fatalf("expected pinned glyph page to survive ResidencyHidden shrink, gen=%d->%d pins=%d", genBefore, maskPage.Generation(), maskPage.Pins())
	}

	// Forced repack bumps RepackEpoch -> next frame auto-rebuilds TextBlock cleanly.
	h.Runtime.AtlasPool.Mask.ForceReset()
	h.SendEvent(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	h.StepFrame(8 * time.Millisecond)
	h.StepFrame(8 * time.Millisecond)

	h.AssertAuditParity(t, func(sc *scene.Scene) {
		pFg, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
		l := h.Runtime.Text.Layout(text.Params{Text: "Retained glyphs!", Style: text.Style{Size: 16}, Width: 160})
		var prims []scene.Primitive
		for li := range l.Lines {
			prims = h.Runtime.Text.AppendLinePrimitives(prims, l, li, 0, pFg, 0, 1, text.Flat, false)
		}
		sc.AllocChunk(0, 1, prims)
	}, 0)

	tb.Free()
	if maskPage.Pins() != 0 {
		t.Fatalf("expected Mask page pins to drop to 0 after TextBlock.Free(), got %d", maskPage.Pins())
	}
}

func BenchmarkTextBlockRecolor0Alloc(b *testing.B) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	r := software.NewRenderer(128, 64, 1)
	defer r.Destroy()
	s := engine.NewSurface(engine.SurfaceOptions{Runtime: rt, Renderer: r, NoResidencyTimer: true})
	fg, _ := s.Scene().Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
	tb := canvas.NewTextBlock(s, canvas.TextBlockSpec{
		FgParam: fg,
		Params:  text.Params{Text: "Bench recolor", Style: text.Style{Size: 15}},
	})
	tb.Sync()
	cA := binding.PremulRGBA(0.9, 0.2, 0.3, 1)
	cB := binding.PremulRGBA(0.2, 0.8, 0.9, 1)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			tb.SetForeground(cA)
		} else {
			tb.SetForeground(cB)
		}
	}
}

func BenchmarkPathCacheEmitCached(b *testing.B) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	pc := canvas.NewPathCache(rt)
	var pb canvas.PathBuilder
	pb.MoveTo(4, 4)
	pb.CubicTo(20, 0, 28, 24, 40, 12)
	pb.LineTo(40, 36)
	pb.Close()
	cmds := pb.Commands()
	rt.AtlasPool.BeginFrame()
	pc.BakeFill(cmds, canvas.FillNonZero, 2)
	rt.AtlasPool.EndFrame()

	buf := make([]scene.Primitive, 0, 8)
	b.ReportAllocs()
	for b.Loop() {
		buf = pc.EmitFill(buf[:0], 0, cmds, canvas.FillNonZero, 2, 10, 10, 0, 0xFFFFFFFF)
	}
}

func TestCurveGlyphOutlineZoomRotateParity(t *testing.T) {
	renderBackend := func(bk string, required bool) ([]byte, bool) {
		var tb *canvas.TextBlock
		var lRot scene.LayerID
		h, err := enginetest.NewHarness(enginetest.HarnessOptions{
			Width:   160,
			Height:  96,
			Scale:   2,
			Backend: bk,
			Callbacks: engine.Callbacks{
				OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
					sc := s.Scene()
					ang := float32(0.25)
					z := float32(2.4)
					cA, sA := float32(math.Cos(float64(ang))), float32(math.Sin(float64(ang)))
					lRot, _ = sc.Layers().Alloc(scene.LayerDesc{
						Transform: [6]float32{cA * z, sA * z, -sA * z, cA * z, 28, 12},
						Opacity:   1,
						Flags:     scene.LayerVisible,
					})
					sc.AllocChunk(0, 0, []scene.Primitive{
						scene.InlineRectPrimitive(0, 0, 0, 160, 96, [4]float32{}, 0, scene.PackRGBA8(16, 20, 30, 255)),
					})
					tb = canvas.NewTextBlock(s, canvas.TextBlockSpec{
						Layer:         lRot,
						ZOrder:        1,
						InlineRGBA:    scene.PackRGBA8(240, 246, 255, 255),
						OutlineCurves: true,
						Params: text.Params{
							Text: "OeA 123",
							Style: text.Style{
								Size: 16,
							},
						},
					})
					tb.Sync()
				},
			},
		})
		if err != nil {
			if !required {
				t.Logf("skipping %s backend: %v", bk, err)
				return nil, false
			}
			t.Fatalf("NewHarness(%s): %v", bk, err)
		}
		defer h.Close()
		h.Surface.MarkDirty(content.DirtyTree)
		h.StepFrame(0)
		_, _, pix := h.Surface.Capture()
		if len(pix) == 0 {
			t.Fatalf("empty Capture on %s", bk)
		}
		return append([]byte(nil), pix...), true
	}

	swPix, _ := renderBackend("software", true)

	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{"metal", "vulkan"}
	case "linux":
		candidates = []string{"vulkan"}
	case "windows":
		candidates = []string{"d3d11"}
	}

	checkDiff := func(aName, bName string, a, b []byte, maxTol int) {
		var maxDiff int
		var badCount int
		for i := 0; i < len(a); i += 4 {
			for c := range 3 {
				d := int(a[i+c]) - int(b[i+c])
				if d < 0 {
					d = -d
				}
				if d > maxDiff {
					maxDiff = d
				}
				if d > maxTol {
					badCount++
				}
			}
		}
		t.Logf("CurveGlyphOutline %s vs %s maxDelta=%d/255 badChannels=%d", aName, bName, maxDiff, badCount)
		if maxDiff > maxTol {
			t.Fatalf("%s vs %s maxDiff=%d > tol=%d (bad=%d)", aName, bName, maxDiff, maxTol, badCount)
		}
	}

	tested := make(map[string][]byte, len(candidates))
	for _, bk := range candidates {
		required := runtime.GOOS == "darwin" && bk == "metal"
		pix, ok := renderBackend(bk, required)
		if !ok {
			continue
		}
		var nonBg int
		for i := 0; i < len(pix); i += 4 {
			if pix[i] > 50 || pix[i+1] > 50 || pix[i+2] > 60 {
				nonBg++
			}
		}
		if nonBg < 100 {
			t.Fatalf("%s: expected non-blank glyph outline coverage, got nonBg=%d", bk, nonBg)
		}
		checkDiff(bk, "software", pix, swPix, 8)
		tested[bk] = pix
	}
	if len(tested) == 0 {
		t.Skip("no hardware GPU backend available")
	}
	if mtl, okM := tested["metal"]; okM {
		if vk, okV := tested["vulkan"]; okV {
			checkDiff("metal", "vulkan", mtl, vk, 4)
		}
	}
}

func TestP6AsyncPipelineStallIsolation(t *testing.T) {
	t.Parallel()
	var stallArmed atomic.Bool
	var builds atomic.Int32
	var commits atomic.Int32
	var scrollTrack motion.TrackID
	var rectChunk scene.ChunkID

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:         320,
		Height:        240,
		Scale:         1,
		RefreshHz:     120,
		Backend:       "software",
		AsyncPipeline: true,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if stallArmed.Load() {
					time.Sleep(15 * time.Millisecond)
				}
				builds.Add(1)
				if rectChunk == 0 {
					sc := s.Scene()
					tbl := s.Bindings()
					scrollTrack = s.Motion().AddScroll(motion.ScrollSpec{
						MinOffset:    0,
						MaxOffset:    1000,
						ViewportSize: 240,
					}, 0)
					layerID, _ := sc.Layers().Alloc(scene.LayerDesc{
						Parent:     0,
						Flags:      scene.LayerVisible | scene.LayerInMotion | scene.LayerClipRect,
						Opacity:    1,
						Transform:  scene.IdentityTransform(),
						ClipBounds: driver.RectF{W: 320, H: 240},
					})
					rectChunk = sc.AllocChunk(layerID, 0, []scene.Primitive{
						scene.InlineRectPrimitive(layerID, 10, 10, 180, 300, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(60, 130, 220, 255)),
					})
					s.Hit().Reset()
					s.Hit().Add(hit.Region{
						NodeID:  1,
						Layer:   0,
						Bounds:  driver.RectF{W: 320, H: 240},
						Flags:   hit.FlagScrollable | hit.FlagOpaque,
						ScrollY: scrollTrack,
					})
					tbl.AddLayerBinding(binding.LayerBindingSpec{
						Target:            layerID,
						BaseScaleX:        1,
						BaseScaleY:        1,
						ExplicitBaseScale: true,
						BaseOpacity:       1,
						ScrollY:           scrollTrack,
					})
				}
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				commits.Add(1)
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	// Frame 0 builds synchronously so initial scene and scroll region exist.
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)
	if builds.Load() != 1 || commits.Load() == 0 {
		t.Fatalf("expected initial synchronous build+commit, got builds=%d commits=%d", builds.Load(), commits.Load())
	}

	stallArmed.Store(true)
	// Trigger a stalling L2 rebuild while sending PointerScroll + StepFrame ticks.
	h.Surface.MarkDirty(content.DirtyTree)
	const frames = 8
	var maxFrame time.Duration
	for f := range frames {
		t0 := time.Now()
		phase := driver.ScrollPhaseChanged
		if f == 0 {
			phase = driver.ScrollPhaseBegan
		}
		h.SendEvent(driver.SurfaceEvent{
			Kind:        driver.PointerScroll,
			X:           160,
			Y:           120,
			DY:          15,
			Precise:     true,
			ScrollPhase: phase,
			Timestamp:   time.Duration(f+1) * 8 * time.Millisecond,
		})
		h.StepFrame(8 * time.Millisecond)
		if dt := time.Since(t0); dt > maxFrame {
			maxFrame = dt
		}
	}
	if maxFrame >= 6*time.Millisecond {
		t.Fatalf("async pipeline failed to isolate 15ms L2 build stall: maxFrame=%v", maxFrame)
	}

	h.Surface.FlushPipeline()
	h.StepFrame(8 * time.Millisecond)
	if builds.Load() < 2 {
		t.Fatalf("expected async build to complete after FlushPipeline, got builds=%d", builds.Load())
	}
	val, ok := h.Surface.Motion().Value(scrollTrack)
	if !ok || val == 0 {
		t.Fatalf("expected L1 scroll motion active and non-zero during L2 stall, got val=%v ok=%v", val, ok)
	}
}
