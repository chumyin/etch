package ui

import (
	"math"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt"
)

func almostEqF32(a, b, eps float32) bool {
	return float32(math.Abs(float64(a-b))) <= eps
}

func TestBorderMixL1ZeroRebuildsAndOklabVsSRGB(t *testing.T) {
	active := NewState(false)
	builds := 0

	fromCol := RGBA(1, 0, 0, 1)
	toCol := RGBA(0, 0, 1, 1)
	surf := rt.NewSurface(nil, 400, 200, 1)
	v := newView(surf, func(c *Ctx) {
		builds++
		target := float32(0)
		if active.Get(c) {
			target = 1
		}
		ch := Transition(c, target, TransitionSpec{Duration: 200 * time.Millisecond})

		// 1. Uniform fused inside border with default Oklab Mix.
		Box(c).Pos(10, 10).Size(Px(80), Px(40)).
			Bg(RGBA(0.1, 0.1, 0.1, 1)).
			Border(Stroke(2, Mix(c, fromCol, toCol, ch)))

		// 2. BorderOverlay on container with child, explicit MixSRGB.
		Box(c).Pos(100, 10).Size(Px(80), Px(40)).
			Border(Border{Width: 2, Position: BorderOverlay, Color: Mix(c, fromCol, toCol, ch, MixSRGB)}).
			Body(func() {
				Box(c).Size(Px(20), Px(20)).Bg(RGBA(0.2, 0.2, 0.2, 1))
			})

		// 3. Per-side StrokeSides strip fast path (radius 0).
		Box(c).Pos(200, 10).Size(Px(80), Px(40)).
			Border(StrokeSides(0, 0, 2, 0, Mix(c, fromCol, toCol, ch, MixSRGB)))
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	v.stepFrame(0, 0)
	if builds != 1 {
		t.Fatalf("initial builds = %d, want 1", builds)
	}
	meta := surf.ActiveMeta()
	borderMixBinds, stripMixBinds := 0, 0
	for _, cb := range meta.ChannelBinds {
		if cb.TargetKind == rt.TargetBorderColor && cb.FromColor == fromCol.Premul() && cb.ToColor == toCol.Premul() {
			borderMixBinds++
		}
		if cb.TargetKind == rt.TargetParamColor && cb.FromColor == fromCol.Premul() && cb.ToColor == toCol.Premul() {
			stripMixBinds++
		}
	}
	if borderMixBinds != 2 || stripMixBinds != 1 {
		t.Fatalf("expected 2 TargetBorderColor + 1 strip TargetParamColor Mix binds, got border=%d strip=%d", borderMixBinds, stripMixBinds)
	}

	// Trigger transition to 1.0: 1 rebuild to retarget, then ZERO rebuilds across mid-transition frames.
	active.Set(true)
	v.stepFrame(0, 0)
	buildsAfterRetarget := builds

	// Step halfway (100ms of 200ms).
	v.stepFrame(100*time.Millisecond, 100*time.Millisecond)
	if builds != buildsAfterRetarget {
		t.Fatalf("expected ZERO L2 rebuilds during L1 Border Mix animation, got %d -> %d", buildsAfterRetarget, builds)
	}

	// Verify Oklab border and sRGB border both moved off start color and Oklab != sRGB at midpoint.
	var oklabItem, srgbItem *scene.Item
	work := surf.WorkScene()
	for i := range work.Items {
		it := &work.Items[i]
		if it.Geom[0] == 10 && it.Geom[1] == 10 && it.Param[0] == 2 {
			oklabItem = it
		}
		if it.Geom[0] == 100 && it.Geom[1] == 10 && it.Param[0] == 2 {
			srgbItem = it
		}
	}
	if oklabItem == nil || srgbItem == nil {
		t.Fatalf("missing border items: oklab=%v srgb=%v", oklabItem, srgbItem)
	}
	fromP, toP := fromCol.Premul(), toCol.Premul()
	if (oklabItem.Param[1] == fromP[0] && oklabItem.Param[2] == fromP[1] && oklabItem.Param[3] == fromP[2]) ||
		(oklabItem.Param[1] == toP[0] && oklabItem.Param[2] == toP[1] && oklabItem.Param[3] == toP[2]) {
		t.Fatalf("expected midpoint Oklab border color, got %v", oklabItem.Param[1:4])
	}
	if almostEqF32(oklabItem.Param[1], srgbItem.Param[1], 1e-2) && almostEqF32(oklabItem.Param[2], srgbItem.Param[2], 1e-2) {
		t.Fatalf("expected Oklab midpoint %v to differ from sRGB midpoint %v", oklabItem.Param[1:4], srgbItem.Param[1:4])
	}

	// Settle at 1.0 -> both borders reach toCol with zero extra rebuilds.
	v.stepFrame(150*time.Millisecond, 150*time.Millisecond)
	if builds != buildsAfterRetarget {
		t.Fatalf("expected ZERO L2 rebuilds through settle, got %d -> %d", buildsAfterRetarget, builds)
	}
	if !almostEqF32(oklabItem.Param[3], 1, 1e-4) || !almostEqF32(srgbItem.Param[3], 1, 1e-4) {
		t.Fatalf("settled border colors wrong: oklab=%v srgb=%v", oklabItem.Param[1:4], srgbItem.Param[1:4])
	}
}

func TestBorderMixComposesWithBindOpacityAndInteractive(t *testing.T) {
	surf := rt.NewSurface(nil, 300, 120, 1)
	v := newView(surf, func(c *Ctx) {
		op := Spring(c, 0.5, SpringSpec{Instant: true})
		colCh := Spring(c, 1, SpringSpec{Instant: true})
		Box(c).Pos(10, 10).Size(Px(80), Px(40)).
			Bg(RGBA(0.2, 0.2, 0.2, 1)).
			Border(Stroke(2, Mix(c, RGBA(1, 0, 0, 1), RGBA(0, 0, 1, 1), colCh))).
			Interactive(Interactive{
				Hover:  Visual{}.Border(Stroke(2, RGBA(0, 1, 0, 1))),
				Spring: SpringSpec{Instant: true},
			}).
			Bind().Opacity(op)
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	v.stepFrame(0, 0)
	meta := surf.ActiveMeta()
	hasLayerOp, hasDirectBorder, hasHoverBorder := false, false, false
	for _, cb := range meta.ChannelBinds {
		if cb.TargetKind == rt.TargetLayerOpacity {
			hasLayerOp = true
		}
		if cb.TargetKind == rt.TargetBorderColor && cb.EventMask == rt.EventDirect && cb.FromColor == [4]float32{1, 0, 0, 1} {
			hasDirectBorder = true
		}
		if cb.TargetKind == rt.TargetBorderColor && cb.EventMask == rt.EventHover {
			hasHoverBorder = true
		}
	}
	if !hasLayerOp || !hasDirectBorder || !hasHoverBorder {
		t.Fatalf("expected LayerOpacity + direct Mix BorderColor + Hover BorderColor, got layer=%v direct=%v hover=%v",
			hasLayerOp, hasDirectBorder, hasHoverBorder)
	}

	// Hover turns border green, unhover restores live Mix blue.
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 25})
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	var brdSlot int = -1
	for i, it := range surf.WorkScene().Items {
		if it.Param[0] == 2 {
			brdSlot = i
			break
		}
	}
	if brdSlot < 0 {
		t.Fatalf("border item not found")
	}
	if p := surf.WorkScene().Items[brdSlot].Param; !almostEqF32(p[2], 1, 1e-4) {
		t.Fatalf("expected hovered border green, got %v", p)
	}
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 250, Y: 100})
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if p := surf.WorkScene().Items[brdSlot].Param; !almostEqF32(p[3], 1, 1e-4) || !almostEqF32(p[1], 0, 1e-4) {
		t.Fatalf("expected unhover to restore live Mix blue, got %v", p)
	}
}

func TestAnimSelectivePropsDoesNotHijackTranslateY(t *testing.T) {
	selected := NewState(false)
	scrollY := NewState(float32(0))

	surf := rt.NewSurface(nil, 300, 200, 1)
	v := newView(surf, func(c *Ctx) {
		bg := RGBA(0.1, 0.1, 0.1, 1)
		brd := RGBA(0.2, 0.2, 0.2, 1)
		if selected.Get(c) {
			bg = RGBA(0.8, 0.2, 0.2, 1)
			brd = RGBA(0.2, 0.8, 0.2, 1)
		}
		Box(c).Pos(10, 10).Size(Px(100), Px(40)).
			Bg(bg).
			Border(Stroke(2, brd)).
			TranslateY(scrollY.Get(c)).
			Animate(Anim{
				Props:  AnimBg | AnimBorder,
				Spring: SpringSpec{Stiffness: 200, Damping: 20, Mass: 1},
			})

		// Second box with zero Props defaults to AnimVisual (all visual + transform).
		Box(c).Pos(10, 70).Size(Px(100), Px(40)).
			Bg(bg).
			TranslateY(scrollY.Get(c)).
			Animate(Anim{
				Spring: SpringSpec{Stiffness: 200, Damping: 20, Mass: 1},
			})

		// Third box with Props: AnimColors and NO Translate -> must not allocate a TransformSlot.
		Box(c).Pos(10, 130).Size(Px(100), Px(40)).
			Bg(bg).
			Animate(Anim{
				Props:  AnimColors,
				Spring: SpringSpec{Stiffness: 200, Damping: 20, Mass: 1},
			})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	v.stepFrame(0, 0)
	meta := surf.ActiveMeta()
	if len(meta.AnimNodes) != 3 {
		t.Fatalf("expected 3 AnimNodes, got %d", len(meta.AnimNodes))
	}
	if meta.AnimNodes[0].Flags != (rt.AnimFlagBg | rt.AnimFlagBorder) {
		t.Fatalf("box0 Flags = %v, want AnimFlagBg|AnimFlagBorder", meta.AnimNodes[0].Flags)
	}
	if meta.AnimNodes[1].Flags != rt.AnimFlagsVisual {
		t.Fatalf("box1 default Flags = %v, want AnimFlagsVisual", meta.AnimNodes[1].Flags)
	}
	if meta.AnimNodes[2].Flags != (rt.AnimFlagBg|rt.AnimFlagFg|rt.AnimFlagBorder) || meta.AnimNodes[2].TransformSlot != 0 {
		t.Fatalf("box2 Flags=%v TransformSlot=%d, want AnimColors and TransformSlot=0", meta.AnimNodes[2].Flags, meta.AnimNodes[2].TransformSlot)
	}

	// Change both selected (colors) and scrollY (TranslateY) simultaneously.
	selected.Set(true)
	scrollY.Set(42)
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)

	work := surf.WorkScene()
	an0 := surf.ActiveMeta().AnimNodes[0]
	an1 := surf.ActiveMeta().AnimNodes[1]

	// Box 0 (Props: AnimBg|AnimBorder): TranslateY must snap immediately to 42 (not hijacked by spring!),
	// while Bg is mid-animation (< 0.8).
	gotTY0 := work.Transforms[an0.TransformSlot].H[1][3]
	if !almostEqF32(gotTY0, 42, 0.01) {
		t.Fatalf("selective Anim hijacked TranslateY: got %v, want exact 42", gotTY0)
	}
	gotBgR0 := work.Items[an0.BgItemSlot].Color0[0]
	if gotBgR0 <= 0.1 || gotBgR0 >= 0.79 {
		t.Fatalf("selective Anim did not animate Bg: got R=%v, want midpoint between 0.1 and 0.8", gotBgR0)
	}

	// Box 1 (default AnimVisual): TranslateY IS animated (midpoint < 42).
	gotTY1 := work.Transforms[an1.TransformSlot].H[1][3]
	if gotTY1 >= 40 {
		t.Fatalf("default AnimVisual expected animated TranslateY midpoint < 40, got %v", gotTY1)
	}
}

func TestShaderUniformChannelsL1ZeroRebuilds(t *testing.T) {
	pinned := NewState(false)
	unrelated := NewState(0)
	builds := 0
	var mat gpu.MaterialHandle

	surf := rt.NewSurface(nil, 300, 120, 1)
	v := newView(surf, func(c *Ctx) {
		builds++
		if !mat.Valid() {
			var err error
			mat, err = c.Resources().RegisterMaterial(gpu.MaterialDesc{Name: "paper-glow-test"})
			if err != nil {
				t.Fatalf("RegisterMaterial: %v", err)
			}
		}
		target := float32(0)
		if pinned.Get(c) {
			target = 1
		}
		phase := Transition(c, target, TransitionSpec{Duration: 200 * time.Millisecond})
		u0 := Lerp(c, 0.2, 0.9, phase)
		u2 := Lerp(c, 1.0, 5.0, phase)

		// Emulate Tutorial Step 8 PaperGlow:
		// Uniforms[0][3] = u0, Uniforms[1][1] = phase, Uniforms[2][0] = u2, plus ConstChannel at [2][3].
		Shader(c, mat, ShaderOpts{
			Width:  200,
			Height: 56,
			Uniforms: [3][4]float32{
				{0.5, 0.25, 0.125, 0},
				{0.35, 0, 0, 0},
				{0, 2, 3, 0},
			},
			UniformChannels: [3][4]Channel{
				0: {3: u0},
				1: {1: phase},
				2: {0: u2, 3: ConstChannel(7.5)},
			},
		})

		// Separate scope that can rebuild independently (bumping scratchGen) to test DrawShader re-emit safety.
		Scope(c, func(c *Ctx) {
			if unrelated.Get(c) > 0 {
				Box(c).Size(Px(10), Px(10)).Bg(RGBA(1, 1, 1, 1))
			}
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	v.stepFrame(0, 0)
	if builds != 1 {
		t.Fatalf("initial builds = %d, want 1", builds)
	}

	findCustom := func() (*scene.Item, *scene.ParamEntry) {
		work := surf.WorkScene()
		for i := range work.Items {
			if k, pid, _ := scene.UnpackItemKind(work.Items[i].Kind); k == scene.KindCustom && pid > 0 {
				return &work.Items[i], &work.Params[pid]
			}
		}
		return nil, nil
	}

	it, pe := findCustom()
	if it == nil || pe == nil {
		t.Fatalf("KindCustom item not emitted")
	}
	if !almostEqF32(it.Param[3], 0.2, 1e-4) || !almostEqF32(pe.Color[0], 0.35, 1e-4) ||
		!almostEqF32(pe.Color[1], 0, 1e-4) || !almostEqF32(pe.Scalars[0], 1.0, 1e-4) ||
		!almostEqF32(pe.Scalars[3], 7.5, 1e-4) {
		t.Fatalf("initial uniforms mismatch: U0=%v U1=%v U2=%v", it.Param, pe.Color, pe.Scalars)
	}

	// Retarget transition to 1.0: 1 rebuild, then ZERO L2 rebuilds during animation.
	pinned.Set(true)
	v.stepFrame(0, 0)
	buildsAfterRetarget := builds

	// Mid-transition (100ms of 200ms).
	v.stepFrame(100*time.Millisecond, 100*time.Millisecond)
	if builds != buildsAfterRetarget {
		t.Fatalf("expected ZERO L2 rebuilds while shader uniform channels animate, got %d -> %d", buildsAfterRetarget, builds)
	}
	it, pe = findCustom()
	if it.Param[3] <= 0.25 || it.Param[3] >= 0.85 || pe.Color[1] <= 0.1 || pe.Color[1] >= 0.9 || pe.Scalars[0] <= 1.2 || pe.Scalars[0] >= 4.8 {
		t.Fatalf("expected mid-transition shader uniforms, got U0[3]=%v U1[1]=%v U2[0]=%v", it.Param[3], pe.Color[1], pe.Scalars[0])
	}

	// Trigger unrelated child scope rebuild (bumps scratchGen) while animation continues -> shader bindings must stay live!
	unrelated.Set(1)
	v.stepFrame(150*time.Millisecond, 150*time.Millisecond)
	if builds != buildsAfterRetarget {
		t.Fatalf("expected root scope not to rebuild on unrelated child scope update: %d -> %d", buildsAfterRetarget, builds)
	}
	it, pe = findCustom()
	if !almostEqF32(it.Param[3], 0.9, 1e-4) || !almostEqF32(pe.Color[1], 1.0, 1e-4) || !almostEqF32(pe.Scalars[0], 5.0, 1e-4) {
		t.Fatalf("expected settled shader uniforms (0.9, 1.0, 5.0), got U0[3]=%v U1[1]=%v U2[0]=%v", it.Param[3], pe.Color[1], pe.Scalars[0])
	}
}

func TestCanvasDrawShaderUniformChannels(t *testing.T) {
	surf := rt.NewSurface(nil, 200, 100, 1)
	var mat gpu.MaterialHandle
	v := newView(surf, func(c *Ctx) {
		if !mat.Valid() {
			var err error
			mat, err = c.Resources().RegisterMaterial(gpu.MaterialDesc{Name: "canvas-shader-test"})
			if err != nil {
				t.Fatalf("RegisterMaterial: %v", err)
			}
		}
		ch := Transition(c, 1, TransitionSpec{Duration: 100 * time.Millisecond}, 0)
		Box(c).Size(Px(100), Px(40)).Draw(func(cv *Canvas, r geom.RectF) {
			cv.DrawShader(r, mat, ShaderOpts{
				UniformChannels: [3][4]Channel{1: {2: ch}},
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	v.stepFrame(0, 0)
	v.stepFrame(50*time.Millisecond, 50*time.Millisecond)
	var pe *scene.ParamEntry
	for _, it := range surf.WorkScene().Items {
		if k, pid, _ := scene.UnpackItemKind(it.Kind); k == scene.KindCustom && pid > 0 {
			pe = &surf.WorkScene().Params[pid]
			break
		}
	}
	if pe == nil || pe.Color[2] <= 0.1 || pe.Color[2] >= 0.95 {
		t.Fatalf("expected Canvas.DrawShader UniformChannels[1][2] mid-transition, got %v", pe)
	}
}

func TestDerivedExprChannelActivePropagation(t *testing.T) {
	target := NewState(float32(0))
	var derivedActive []bool

	surf := rt.NewSurface(nil, 200, 100, 1)
	v := newView(surf, func(c *Ctx) {
		sp := Spring(c, target.Get(c), SpringSnappy())
		derived := sp.Remap(c, 0, 1, 10, 50).Clamp(c, 10, 50)
		derivedActive = append(derivedActive, derived.Active(c))
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	v.stepFrame(0, 0)
	if len(derivedActive) != 1 || derivedActive[0] {
		t.Fatalf("expected derived expr inactive initially, got %v", derivedActive)
	}

	target.Set(1)
	v.stepFrame(0, 0)
	if len(derivedActive) != 2 || !derivedActive[1] {
		t.Fatalf("expected derived expr immediately active after upstream spring retarget, got %v", derivedActive)
	}
}
