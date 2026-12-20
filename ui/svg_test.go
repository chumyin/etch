package ui

import (
	"math"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/svg"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/gpu/software"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt"
)

func mustParseTestSVG(t *testing.T, src string) *svg.Doc {
	t.Helper()
	doc, err := svg.Parse([]byte(src))
	if err != nil {
		t.Fatalf("svg.Parse failed: %v", err)
	}
	return doc
}

func samplePixelRGBA(sr *software.Renderer, w, x, y int) (r, g, b, a uint8) {
	pix := sr.Pixels()
	off := (y*w + x) * 4
	return pix[off], pix[off+1], pix[off+2], pix[off+3]
}

func TestSVGSteadyRebuildZeroAllocs(t *testing.T) {
	docA := mustParseTestSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M4 12H20" fill="none" stroke="currentColor" stroke-width="2"/></svg>`)
	docB := mustParseTestSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M12 4V20" fill="none" stroke="currentColor" stroke-width="2"/></svg>`)

	tick := NewState(0)
	swap := NewState(false)
	surf := rt.NewSurface(nil, 240, 120, 1)
	var firstSVG NodeID

	v := newView(surf, func(c *Ctx) {
		Provide(c, EnvFg(), Hex(0x38BDF8), func() {
			Scope(c, func(sc *Ctx) {
				_ = tick.Get(sc)
				doc := docA
				sw := float32(1.5)
				if swap.Get(sc) {
					doc = docB
					sw = 2.0
				}
				Row(sc).Body(func() {
					for i := range 8 {
						n := SVG(sc, doc, SVGOpts{Width: 24, Height: 24, StrokeWidth: sw})
						if i == 0 {
							firstSVG = n.id
						}
					}
				})
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.stepFrame(0, now)
	if v.svgEmitCount == 0 || firstSVG == 0 {
		t.Fatalf("expected initial frame to emit SVG curves (emitCount=%d id=%d)", v.svgEmitCount, firstSVG)
	}
	// Warm one steady-state frame so CurveTable / encoder scratch buffers are sized.
	tick.Set(1)
	now += 16 * time.Millisecond
	_, _ = v.stepFrame(16*time.Millisecond, now)

	// Verify steady-state rebuild does NOT mark the SVG node dirty for emit.
	tick.Set(2)
	v.buildDirty()
	if dirty := v.hdr(firstSVG).Dirty; dirty&nodeDirtySubtreeEmit != 0 {
		t.Fatalf("steady-state ui.SVG rebuild marked nodeDirtySubtreeEmit (dirty=%#x)", dirty)
	}
	now += 16 * time.Millisecond
	_, _ = v.stepFrame(16*time.Millisecond, now)

	step := 2
	allocsSteady := testing.AllocsPerRun(50, func() {
		step++
		tick.Set(step)
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	})
	if allocsSteady != 0 {
		t.Fatalf("steady-state ui.SVG rebuild + stepFrame allocs = %v, want 0", allocsSteady)
	}

	// Mutating doc/opts in place must mark nodeDirtySubtreeEmit and allocate 0 bytes on rebuild.
	swap.Set(true)
	v.buildDirty()
	if dirty := v.hdr(firstSVG).Dirty; dirty&nodeDirtySubtreeEmit == 0 {
		t.Fatalf("changed ui.SVG did not mark nodeDirtySubtreeEmit (dirty=%#x)", dirty)
	}
	now += 16 * time.Millisecond
	_, _ = v.stepFrame(16*time.Millisecond, now)

	allocsUpdate := testing.AllocsPerRun(50, func() {
		step++
		swap.Set(step%2 == 1)
		v.rebuildFrame()
	})
	if allocsUpdate != 0 {
		t.Fatalf("in-place ui.SVG update allocs = %v, want 0", allocsUpdate)
	}

	// Verify doc -> nil -> doc clears sparse SVG state cleanly and re-mounts.
	showDoc := NewState(true)
	surf2 := rt.NewSurface(nil, 64, 64, 1)
	var svgID2 NodeID
	v2 := newView(surf2, func(c *Ctx) {
		var d *svg.Doc
		if showDoc.Get(c) {
			d = docA
		}
		svgID2 = SVG(c, d, SVGOpts{Width: 24, Height: 24, Alt: "icon", TestID: "ic"}).id
	}, RootOpts{DisableTasks: true})
	defer v2.Detach()
	_, _ = v2.stepFrame(0, 0)
	if v2.svgs[svgID2] == nil {
		t.Fatal("expected svgs entry when doc != nil")
	}
	showDoc.Set(false)
	_, _ = v2.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if v2.svgs[svgID2] != nil {
		t.Fatal("expected svgs entry to be cleared when doc becomes nil")
	}
	showDoc.Set(true)
	_, _ = v2.stepFrame(16*time.Millisecond, 32*time.Millisecond)
	if v2.svgs[svgID2] == nil || v2.svgs[svgID2].doc != docA {
		t.Fatal("expected svgs entry to re-mount when doc becomes non-nil again")
	}
}

func TestSVGEnvFgAndFgCascade(t *testing.T) {
	monoDoc := mustParseTestSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><rect x="0" y="0" width="20" height="20" fill="currentColor"/></svg>`)
	multiDoc := mustParseTestSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><rect x="0" y="0" width="10" height="20" fill="currentColor"/><rect x="10" y="0" width="10" height="20" fill="#00FF00"/></svg>`)

	envRed := Hex(0xFF0000)
	envCyan := Hex(0x00FFFF)
	overrideBlue := Hex(0x0000FF)
	explicitMagenta := Hex(0xFF00FF)
	tintYellow := Hex(0xFFFF00)

	envCol := NewState(envRed)

	sr := software.NewRenderer(120, 20, 1)
	surf := rt.NewSurface(sr, 120, 20, 1)
	v := newView(surf, func(c *Ctx) {
		Row(c).Body(func() {
			// Slot 0 [0..20): no EnvFg, no Fg, no opts -> backward-compatible black.
			SVG(c, monoDoc, SVGOpts{Width: 20, Height: 20})

			Provide(c, EnvFg(), envCol.Get(c), func() {
				// Slot 1 [20..40): inherits EnvFg inside a Memo (auto-subscribed to EnvFg).
				Memo(c, struct{}{}, func(mc *Ctx, _ struct{}) {
					SVG(mc, monoDoc, SVGOpts{Width: 20, Height: 20})
				})
				// Slot 2 [40..60): .Fg() overrides EnvFg.
				SVG(c, monoDoc, SVGOpts{Width: 20, Height: 20}).Fg(overrideBlue)
				// Slot 3 [60..80): explicit opts.CurrentColor overrides EnvFg and .Fg().
				SVG(c, monoDoc, SVGOpts{Width: 20, Height: 20, CurrentColor: explicitMagenta}).Fg(overrideBlue)
				// Slot 4 [80..100): multi-color SVG uses EnvFg for currentColor half, preserves #00FF00 half.
				SVG(c, multiDoc, SVGOpts{Width: 20, Height: 20})
				// Slot 5 [100..120): explicit opts.Tint overrides all paints (both halves).
				SVG(c, multiDoc, SVGOpts{Width: 20, Height: 20, Tint: tintYellow})
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	_, _ = v.stepFrame(0, 0)

	// Slot 0: default black (opaque).
	r, g, b, a := samplePixelRGBA(sr, 120, 10, 10)
	if r > 5 || g > 5 || b > 5 || a < 250 {
		t.Fatalf("slot 0 (default black) = (%d,%d,%d,%d), want ~(0,0,0,255)", r, g, b, a)
	}
	// Slot 1: inherited EnvFg red.
	r, g, b, a = samplePixelRGBA(sr, 120, 30, 10)
	if r < 240 || g > 10 || b > 10 || a < 250 {
		t.Fatalf("slot 1 (EnvFg red) = (%d,%d,%d,%d), want ~(255,0,0,255)", r, g, b, a)
	}
	// Slot 2: .Fg(overrideBlue).
	r, g, b, a = samplePixelRGBA(sr, 120, 50, 10)
	if r > 10 || g > 10 || b < 240 || a < 250 {
		t.Fatalf("slot 2 (.Fg blue) = (%d,%d,%d,%d), want ~(0,0,255,255)", r, g, b, a)
	}
	// Slot 3: explicit opts.CurrentColor magenta.
	r, g, b, a = samplePixelRGBA(sr, 120, 70, 10)
	if r < 240 || g > 10 || b < 240 || a < 250 {
		t.Fatalf("slot 3 (opts.CurrentColor magenta) = (%d,%d,%d,%d), want ~(255,0,255,255)", r, g, b, a)
	}
	// Slot 4 left: multi-color currentColor half = EnvFg red; right: explicit #00FF00 preserved.
	r, g, b, a = samplePixelRGBA(sr, 120, 85, 10)
	if r < 240 || g > 10 || b > 10 || a < 250 {
		t.Fatalf("slot 4 left (multi currentColor) = (%d,%d,%d,%d), want ~(255,0,0,255)", r, g, b, a)
	}
	r, g, b, a = samplePixelRGBA(sr, 120, 95, 10)
	if r > 10 || g < 240 || b > 10 || a < 250 {
		t.Fatalf("slot 4 right (multi explicit green) = (%d,%d,%d,%d), want ~(0,255,0,255)", r, g, b, a)
	}
	// Slot 5: opts.Tint yellow overrides both halves.
	r, g, b, a = samplePixelRGBA(sr, 120, 105, 10)
	if r < 240 || g < 240 || b > 10 || a < 250 {
		t.Fatalf("slot 5 left (opts.Tint yellow) = (%d,%d,%d,%d), want ~(255,255,0,255)", r, g, b, a)
	}
	r, g, b, a = samplePixelRGBA(sr, 120, 115, 10)
	if r < 240 || g < 240 || b > 10 || a < 250 {
		t.Fatalf("slot 5 right (opts.Tint yellow) = (%d,%d,%d,%d), want ~(255,255,0,255)", r, g, b, a)
	}

	// Reactive EnvFg change updates Slot 1 (inside Memo!) and Slot 4 left, without disturbing overrides.
	envCol.Set(envCyan)
	_, _ = v.stepFrame(16*time.Millisecond, 16*time.Millisecond)

	r, g, b, a = samplePixelRGBA(sr, 120, 30, 10)
	if r > 10 || g < 240 || b < 240 || a < 250 {
		t.Fatalf("slot 1 after EnvFg->cyan = (%d,%d,%d,%d), want ~(0,255,255,255)", r, g, b, a)
	}
	r, g, b, a = samplePixelRGBA(sr, 120, 85, 10)
	if r > 10 || g < 240 || b < 240 || a < 250 {
		t.Fatalf("slot 4 left after EnvFg->cyan = (%d,%d,%d,%d), want ~(0,255,255,255)", r, g, b, a)
	}
	r, g, b, a = samplePixelRGBA(sr, 120, 95, 10)
	if r > 10 || g < 240 || b > 10 || a < 250 {
		t.Fatalf("slot 4 right after EnvFg->cyan = (%d,%d,%d,%d), want ~(0,255,0,255)", r, g, b, a)
	}
	r, g, b, a = samplePixelRGBA(sr, 120, 70, 10)
	if r < 240 || g > 10 || b < 240 || a < 250 {
		t.Fatalf("slot 3 after EnvFg->cyan = (%d,%d,%d,%d), want ~(255,0,255,255)", r, g, b, a)
	}
}

func TestSVGInteractiveFgAndAnimate(t *testing.T) {
	monoDoc := mustParseTestSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect x="0" y="0" width="24" height="24" fill="currentColor"/></svg>`)

	t.Run("InteractiveHoverAndPressZeroRebuild", func(t *testing.T) {
		sr := software.NewRenderer(64, 64, 1)
		surf := rt.NewSurface(sr, 64, 64, 1)
		builds := 0
		baseBlue := Hex(0x0000FF)
		hoverGreen := Hex(0x00FF00)
		pressRed := Hex(0xFF0000)

		v := newView(surf, func(c *Ctx) {
			builds++
			Provide(c, EnvFg(), baseBlue, func() {
				SVG(c, monoDoc, SVGOpts{Width: 32, Height: 32}).
					OnClick(func(*InputEvent) {}).
					Interactive(Interactive{
						Hover:  Visual{}.Fg(hoverGreen),
						Press:  Visual{}.Fg(pressRed),
						Spring: SpringSpec{Stiffness: 900, Damping: 60, Mass: 1},
					})
			})
		}, RootOpts{DisableTasks: true})
		defer v.Detach()

		now := time.Duration(0)
		_, _ = v.stepFrame(0, now)
		initialBuilds := builds

		r, g, b, a := samplePixelRGBA(sr, 64, 16, 16)
		if r > 10 || g > 10 || b < 240 || a < 250 {
			t.Fatalf("base pixel = (%d,%d,%d,%d), want blue", r, g, b, a)
		}

		// Verify L1 TargetParamColor binds exist on the SVG item slot.
		meta := surf.ActiveMeta()
		paramBinds := 0
		for _, cb := range meta.ChannelBinds {
			if cb.TargetKind == rt.TargetParamColor {
				paramBinds++
			}
		}
		if paramBinds < 2 {
			t.Fatalf("expected >= 2 TargetParamColor binds (Hover+Press) on SVG, got %d", paramBinds)
		}

		stepMany := func(n int) {
			for range n {
				now += 8 * time.Millisecond
				_, _ = v.stepFrame(8*time.Millisecond, now)
			}
		}

		// Hover -> green with 0 L2 rebuilds!
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 16, Y: 16}, now+8*time.Millisecond)
		stepMany(35)
		r, g, b, a = samplePixelRGBA(sr, 64, 16, 16)
		if g < 220 || b > 40 || r > 40 || a < 250 {
			t.Fatalf("hovered pixel = (%d,%d,%d,%d), want green", r, g, b, a)
		}
		if builds != initialBuilds {
			t.Fatalf("expected 0 L2 rebuilds on SVG hover, got %d -> %d", initialBuilds, builds)
		}

		// Press -> red with 0 L2 rebuilds!
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 16, Y: 16, Button: 0, Buttons: 1}, now+8*time.Millisecond)
		stepMany(35)
		r, g, b, a = samplePixelRGBA(sr, 64, 16, 16)
		if r < 220 || g > 40 || b > 40 || a < 250 {
			t.Fatalf("pressed pixel = (%d,%d,%d,%d), want red", r, g, b, a)
		}
		if builds != initialBuilds {
			t.Fatalf("expected 0 L2 rebuilds on SVG press, got %d -> %d", initialBuilds, builds)
		}

		// Release + Leave -> back to baseBlue with 0 idle leases and 0 rebuilds!
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 16, Y: 16, Button: 0, Buttons: 0}, now+8*time.Millisecond)
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 56, Y: 56}, now+16*time.Millisecond)
		stepMany(50)
		r, g, b, a = samplePixelRGBA(sr, 64, 16, 16)
		if b < 220 || r > 40 || g > 40 || a < 250 {
			t.Fatalf("unhovered pixel = (%d,%d,%d,%d), want blue", r, g, b, a)
		}
		if got := surf.ChannelBank().ActiveInteractiveLeaseCount(); got != 0 {
			t.Fatalf("expected 0 active interactive leases after leave settle, got %d", got)
		}
		if builds != initialBuilds {
			t.Fatalf("expected 0 L2 rebuilds across hover/press/leave, got %d -> %d", initialBuilds, builds)
		}
	})

	t.Run("ParentHoverChannelViaEnvFgMixZeroRebuild", func(t *testing.T) {
		sr := software.NewRenderer(64, 64, 1)
		surf := rt.NewSurface(sr, 64, 64, 1)
		builds := 0
		baseBlue := Hex(0x0000FF)
		hoverGreen := Hex(0x00FF00)

		v := newView(surf, func(c *Ctx) {
			builds++
			btn := Box(c).Size(Px(40), Px(40))
			hv := btn.HoverChannel(SpringSpec{Instant: true})
			btn.Body(func() {
				Provide(c, EnvFg(), Mix(c, baseBlue, hoverGreen, hv), func() {
					SVG(c, monoDoc, SVGOpts{Width: 32, Height: 32})
				})
			})
		}, RootOpts{DisableTasks: true})
		defer v.Detach()

		now := time.Duration(0)
		_, _ = v.stepFrame(0, now)
		initialBuilds := builds

		r, g, b, _ := samplePixelRGBA(sr, 64, 16, 16)
		if b < 240 || g > 10 || r > 10 {
			t.Fatalf("initial button SVG pixel = (%d,%d,%d), want blue", r, g, b)
		}

		// Hover the parent button outside the 32x32 icon (at 36, 36) -> icon turns green with 0 L2 rebuilds!
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 36, Y: 36}, now+8*time.Millisecond)
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
		r, g, b, _ = samplePixelRGBA(sr, 64, 16, 16)
		if g < 220 || b > 40 || r > 40 {
			t.Fatalf("parent-hovered SVG pixel = (%d,%d,%d), want green", r, g, b)
		}
		if builds != initialBuilds {
			t.Fatalf("expected 0 L2 rebuilds on parent HoverChannel->EnvFg(Mix), got %d -> %d", initialBuilds, builds)
		}
	})

	t.Run("AnimateFgTransitionZeroRebuildInFlight", func(t *testing.T) {
		active := NewState(false)
		builds := 0
		surf := rt.NewSurface(nil, 100, 100, 1)
		tr := TransitionSpec{Duration: 120 * time.Millisecond}

		v := newView(surf, func(c *Ctx) {
			builds++
			fg := RGBA(0.1, 0.1, 0.9, 1)
			if active.Get(c) {
				fg = RGBA(0.9, 0.1, 0.1, 1)
			}
			Key(c, "icon", func() {
				SVG(c, monoDoc, SVGOpts{Width: 24, Height: 24}).Fg(fg).Animate(Anim{Transition: &tr})
			})
		}, RootOpts{DisableTasks: true})
		defer v.Detach()

		now := time.Duration(0)
		_, _ = v.stepFrame(0, now)
		active.Set(true)
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
		buildsAfterCommit := builds

		now += 40 * time.Millisecond
		_, _ = v.stepFrame(40*time.Millisecond, now)
		ws := surf.WorkScene()
		foundCurve := false
		for _, it := range ws.Items {
			k, _, _ := scene.UnpackItemKind(it.Kind)
			if k == scene.KindCurve {
				foundCurve = true
				if it.Color0[0] <= 0.15 || it.Color0[0] >= 0.85 {
					t.Fatalf("expected mid-transition SVG Fg.R in (0.15, 0.85), got %v", it.Color0[0])
				}
				break
			}
		}
		if !foundCurve {
			t.Fatal("expected KindCurve item for animated SVG")
		}
		for range 20 {
			now += 16 * time.Millisecond
			_, _ = v.stepFrame(16*time.Millisecond, now)
		}
		if builds != buildsAfterCommit {
			t.Fatalf("expected 0 L2 rebuilds during SVG Fg transition, got %d -> %d", buildsAfterCommit, builds)
		}
		if got := surf.ChannelBank().ActiveAnimLeaseCount(); got != 0 {
			t.Fatalf("expected 0 idle anim leases after SVG Fg transition settle, got %d", got)
		}
		ws = surf.WorkScene()
		for _, it := range ws.Items {
			k, _, _ := scene.UnpackItemKind(it.Kind)
			if k == scene.KindCurve {
				if math.Abs(float64(it.Color0[0]-0.9)) > 0.02 {
					t.Fatalf("settled SVG Fg.R = %v, want ~0.9", it.Color0[0])
				}
				break
			}
		}
	})

	t.Run("TintExprPrecedenceOverFg", func(t *testing.T) {
		sr := software.NewRenderer(64, 64, 1)
		surf := rt.NewSurface(sr, 64, 64, 1)
		v := newView(surf, func(c *Ctx) {
			btn := Box(c).Size(Px(40), Px(40))
			hv := btn.HoverChannel(SpringSpec{Instant: true})
			btn.Body(func() {
				// Dynamic opts.Tint takes precedence over .Fg() and EnvFg().
				SVG(c, monoDoc, SVGOpts{
					Width:  32,
					Height: 32,
					Tint:   Mix(c, Hex(0xFF0000), Hex(0xFFFF00), hv),
				}).Fg(Hex(0x0000FF))
			})
		}, RootOpts{DisableTasks: true})
		defer v.Detach()

		now := time.Duration(0)
		_, _ = v.stepFrame(0, now)
		r, g, b, _ := samplePixelRGBA(sr, 64, 16, 16)
		if r < 240 || g > 10 || b > 10 {
			t.Fatalf("initial dynamic Tint pixel = (%d,%d,%d), want red", r, g, b)
		}
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 16, Y: 16}, now+8*time.Millisecond)
		_, _ = v.stepFrame(16*time.Millisecond, now+16*time.Millisecond)
		r, g, b, _ = samplePixelRGBA(sr, 64, 16, 16)
		if r < 220 || g < 220 || b > 40 {
			t.Fatalf("hovered dynamic Tint pixel = (%d,%d,%d), want yellow", r, g, b)
		}
	})

	t.Run("DefaultBlackBaseRestoresOnHoverLeave", func(t *testing.T) {
		sr := software.NewRenderer(64, 64, 1)
		surf := rt.NewSurface(sr, 64, 64, 1)
		v := newView(surf, func(c *Ctx) {
			// No EnvFg, no .Fg, no CurrentColor/Tint -> base color is opaque black.
			SVG(c, monoDoc, SVGOpts{Width: 32, Height: 32}).Interactive(Interactive{
				Hover:  Visual{}.Fg(Hex(0x00FF00)),
				Spring: SpringSpec{Instant: true},
			})
		}, RootOpts{DisableTasks: true})
		defer v.Detach()

		now := time.Duration(0)
		_, _ = v.stepFrame(0, now)
		r, g, b, a := samplePixelRGBA(sr, 64, 16, 16)
		if r > 5 || g > 5 || b > 5 || a < 250 {
			t.Fatalf("default base pixel = (%d,%d,%d,%d), want black", r, g, b, a)
		}
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 16, Y: 16}, now+8*time.Millisecond)
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
		r, g, b, _ = samplePixelRGBA(sr, 64, 16, 16)
		if g < 220 || r > 20 || b > 20 {
			t.Fatalf("hovered default pixel = (%d,%d,%d), want green", r, g, b)
		}
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 56, Y: 56}, now+8*time.Millisecond)
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
		r, g, b, a = samplePixelRGBA(sr, 64, 16, 16)
		if r > 5 || g > 5 || b > 5 || a < 250 {
			t.Fatalf("unhovered default pixel = (%d,%d,%d,%d), want black", r, g, b, a)
		}
	})
}

func TestSVGStrokeWidthForwarding(t *testing.T) {
	progDoc := svg.NewDoc(24, 24,
		svg.StrokeOp(
			svg.WrapPath(svg.LinePath(4, 12, 20, 12)),
			svg.StrokeStyle{Width: 2, Cap: svg.CapRound, Join: svg.JoinRound},
			svg.CurrentColorPaint(),
		),
	)
	xmlDoc := mustParseTestSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M4 12H20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>`)

	countLitPixels := func(doc *svg.Doc, sw float32) int {
		sr := software.NewRenderer(48, 48, 1)
		surf := rt.NewSurface(sr, 48, 48, 1)
		v := newView(surf, func(c *Ctx) {
			Provide(c, EnvFg(), Hex(0xFFFFFF), func() {
				SVG(c, doc, SVGOpts{Width: 48, Height: 48, StrokeWidth: sw})
			})
		}, RootOpts{DisableTasks: true})
		defer v.Detach()
		_, _ = v.stepFrame(0, 0)
		pix := sr.Pixels()
		lit := 0
		for i := 3; i < len(pix); i += 4 {
			if pix[i] > 16 {
				lit++
			}
		}
		return lit
	}

	for name, doc := range map[string]*svg.Doc{"programmatic": progDoc, "xml": xmlDoc} {
		thin := countLitPixels(doc, 1.0)
		base := countLitPixels(doc, 0) // keeps compiled stroke-width=2
		thick := countLitPixels(doc, 4.0)
		baseAfter := countLitPixels(doc, 0) // shared *svg.Doc must not be mutated
		if thin <= 0 || base <= thin || thick <= base {
			t.Fatalf("%s StrokeWidth coverage not strictly increasing: thin(1.0)=%d base(2.0)=%d thick(4.0)=%d", name, thin, base, thick)
		}
		if baseAfter != base {
			t.Fatalf("%s shared *svg.Doc mutated by StrokeWidth override: base before=%d after=%d", name, base, baseAfter)
		}
	}
}
