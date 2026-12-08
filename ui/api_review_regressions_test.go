package ui

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

func TestDisabledFalseReuseTextInputAndCaptureShortcuts(t *testing.T) {
	t.Parallel()
	tick := NewState(0)
	envDis := NewState(false)
	rBefore := NewRef()
	rAfter := NewRef()
	rCap := NewRef()
	rEnv := NewRef()
	cl := &testUTF16TextClient{}

	tv, err := NewTestView(func(c *Ctx) {
		_ = tick.Get(c)
		Col(c).Fill().Body(func() {
			Box(c).Ref(rBefore).Size(Px(100), Px(24)).Disabled(false).TextInput(TextInputOpts{Client: cl})
			Box(c).Ref(rAfter).Size(Px(100), Px(24)).TextInput(TextInputOpts{Client: cl}).Disabled(false)
			Box(c).Ref(rCap).Size(Px(100), Px(24)).Disabled(false).CaptureShortcuts(true)
			Provide(c, EnvDisabled, envDis.Get(c), func() {
				Box(c).Ref(rEnv).Size(Px(100), Px(24)).TextInput(TextInputOpts{Client: cl})
			})
		})
	}, TestViewOptions{Width: 200, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	check := func(pass string) {
		t.Helper()
		if !tv.View.isNodeFocusable(rBefore.nodeID()) {
			t.Fatalf("%s: Disabled(false).TextInput lost focusability", pass)
		}
		if !tv.View.isNodeFocusable(rAfter.nodeID()) {
			t.Fatalf("%s: TextInput.Disabled(false) lost focusability", pass)
		}
		if in := tv.View.nodeInteractIf(rCap.nodeID()); in == nil || !in.captureShortcuts || in.hasFocus {
			t.Fatalf("%s: Disabled(false).CaptureShortcuts lost non-focus shortcut capture (in=%+v)", pass, in)
		}
		if !tv.View.isNodeFocusable(rEnv.nodeID()) {
			t.Fatalf("%s: EnvDisabled=false TextInput should be focusable", pass)
		}
	}

	tv.StepFrame(0)
	check("build-1")

	// Rebuild with node reuse: behavior must match Build 1 identically.
	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	check("build-2")

	// EnvDisabled=true must disable TextInput focusability.
	envDis.Set(true)
	tv.StepFrame(32 * time.Millisecond)
	if tv.View.isNodeFocusable(rEnv.nodeID()) {
		t.Fatal("EnvDisabled=true must disable TextInput focusability")
	}
}

func TestFocusablePreservesDisabledAndPointerDownEnvDisabled(t *testing.T) {
	t.Parallel()
	rBtn := NewRef()
	rPan := NewRef()
	downCount := 0
	panCount := 0

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Fill().Body(func() {
			Box(c).Ref(rBtn).Pos(10, 10).Size(Px(80), Px(30)).
				DisabledStyle(Style{}.Opacity(0.4)).
				Disabled(true).
				Focusable().
				OnPointerDown(func(*InputEvent) { downCount++ })

			Provide(c, EnvDisabled, true, func() {
				Box(c).Ref(rPan).Pos(10, 50).Size(Px(80), Px(30)).
					OnPan(PanOpts{
						OnPan: func(*PanEvent) { panCount++ },
					})
			})
		})
	}, TestViewOptions{Width: 160, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.dev = &viewDevState{}
	tv.StepFrame(0)

	if tv.View.isNodeFocusable(rBtn.nodeID()) {
		t.Fatal("Disabled(true).Focusable() must remain non-focusable")
	}
	in := tv.View.nodeInteractIf(rBtn.nodeID())
	if in == nil || !in.focus.Disabled {
		t.Fatal("Disabled(true).Focusable() must keep in.focus.Disabled=true")
	}

	// PointerDown on disabled node must not fire OnPointerDown.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 30, Y: 20, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 30, Y: 20, Button: 0, Clicks: 1})
	if downCount != 0 {
		t.Fatalf("PointerDown fired %d times on disabled node, want 0", downCount)
	}

	// OnPan under EnvDisabled=true must not fire pan callbacks.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 30, Y: 60, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 70, Y: 60})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 70, Y: 60, Button: 0, Clicks: 1})
	if panCount != 0 {
		t.Fatalf("OnPan fired %d times under EnvDisabled=true, want 0", panCount)
	}
}

func TestSelectableOnKeyDownFiresOnceAndChainedStopProp(t *testing.T) {
	t.Parallel()
	rSel := NewRef()
	rChain := NewRef()
	keyHits := 0
	clickSecondHits := 0
	keySecondHits := 0

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Fill().Body(func() {
			Text(c, "Copy me", TextStyle{Size: 14}).
				Ref(rSel).
				OnKeyDown(func(*InputEvent) { keyHits++ }).
				Selectable(SelectableOpts{
					SelectionColor: Hex(0x3B82F6).WithAlpha(0.35),
					WriteClipboard: func(string) {},
				})
			Box(c).Ref(rChain).Pos(10, 40).Size(Px(80), Px(30)).
				Focusable().
				OnClick(func(ev *InputEvent) { ev.StopPropagation() }).
				OnClick(func(*InputEvent) { clickSecondHits++ }).
				OnKeyDown(func(ev *InputEvent) { ev.StopPropagation() }).
				OnKeyDown(func(*InputEvent) { keySecondHits++ })
		})
	}, TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.dev = &viewDevState{}
	tv.StepFrame(0)

	rSel.Focus()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Mods: input.ModSuper})
	if keyHits != 1 {
		t.Fatalf("Selectable OnKeyDown fired %d times, want 1", keyHits)
	}

	rChain.Focus()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	if keySecondHits != 0 {
		t.Fatalf("chained OnKeyDown ran after StopPropagation (%d)", keySecondHits)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 55})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 30, Y: 55, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 30, Y: 55, Button: 0, Clicks: 1})
	if clickSecondHits != 0 {
		t.Fatalf("chained OnClick ran after StopPropagation (%d)", clickSecondHits)
	}
}

func TestEllipsisMaxLinesAndAutoRowShrink(t *testing.T) {
	t.Parallel()
	rMulti := NewRef()
	rRowEllipsis := NewRef()
	rRowNoShrink := NewRef()
	rWrapTrunc := NewRef()

	long := "This is a very long single line label that must shrink inside a narrow row"
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(160), Px(200)).Body(func() {
			// MaxLines(3).Ellipsis() must clamp to 1 line even with embedded newlines.
			Text(c, "Line 1\nLine 2\nLine 3", TextStyle{Size: 14}).Ref(rMulti).MaxLines(3).Ellipsis()
			// Row with fixed badge + .Ellipsis() without explicit .Shrink(1) must shrink to fit.
			Row(c).Size(Px(120), Px(24)).Body(func() {
				Box(c).Size(Px(40), Px(20))
				Text(c, long, TextStyle{Size: 14}).Ref(rRowEllipsis).Ellipsis()
			})
			// Explicit .Shrink(0) overrides auto-shrink.
			Row(c).Size(Px(120), Px(24)).Body(func() {
				Box(c).Size(Px(40), Px(20))
				Text(c, long, TextStyle{Size: 14}).Ref(rRowNoShrink).Ellipsis().Shrink(0)
			})
			// Wrapping Truncate without MaxLines/NoWrap must keep wrapping (not force 1 line).
			Text(c, "Word1 Word2 Word3 Word4 Word5 Word6 Word7 Word8", TextStyle{Size: 14}).
				Ref(rWrapTrunc).W(Px(80)).Truncate(TruncateEnd)
		})
	}, TestViewOptions{Width: 200, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.dev = &viewDevState{}
	tv.StepFrame(0)

	bMulti, _ := rMulti.Bounds()
	if bMulti.H > 26 {
		t.Fatalf("MaxLines(3).Ellipsis() rendered multiple lines: H=%.1f", bMulti.H)
	}
	bEll, _ := rRowEllipsis.Bounds()
	if bEll.W > 81 {
		t.Fatalf("Row .Ellipsis() did not auto-shrink: W=%.1f (avail 80)", bEll.W)
	}
	bNoShrink, _ := rRowNoShrink.Bounds()
	if bNoShrink.W <= 85 {
		t.Fatalf("Row .Ellipsis().Shrink(0) should keep intrinsic width > 85, got %.1f", bNoShrink.W)
	}
	bWrap, _ := rWrapTrunc.Bounds()
	if bWrap.H < 30 {
		t.Fatalf("wrapping .Truncate without MaxLines should wrap > 1 line, got H=%.1f", bWrap.H)
	}
}

func TestPresenceOnSettleDoesNotClobberUnmountAndDerivedFloatWorks(t *testing.T) {
	t.Parallel()
	shown := NewState(true)
	var userSettled atomic.Int32
	unmounted := false
	spec := TransitionSpec{Duration: 48 * time.Millisecond}

	tv, err := NewTestView(func(c *Ctx) {
		Presence(c, shown.Get(c), spec, func(c *Ctx, st PresenceState) {
			// Attach user OnSettle on a derived Float expression of st.Progress!
			OnSettle(c, st.Progress.Mul(c, 2), func() {
				userSettled.Add(1)
			})
			Box(c).Size(Px(40), Px(40)).BindOpacity(st.Progress).Anchor(func(a *NodeAnchor) {
				if a.Visible && a.OnUnmount == nil {
					a.OnUnmount = func() { unmounted = true }
				}
			})
		})
	}, TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	tv.Settle(30)
	if userSettled.Load() == 0 {
		t.Fatal("expected user OnSettle on derived Presence Progress to fire on enter")
	}

	userSettled.Store(0)
	shown.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(40)
	if !unmounted {
		t.Fatal("OnSettle(st.Progress) clobbered Presence exit unmount!")
	}
	if userSettled.Load() == 0 {
		t.Fatal("expected user OnSettle on derived Presence Progress to fire on exit")
	}
	if got := tv.Harness.Surface.Motion().ActiveCount(); got != 0 {
		t.Fatalf("expected 0 leaked motion tracks after Presence exit, got %d", got)
	}
}

func TestRichTextStyleResetEnvMergeTabSizeAndUpdateTextStyle(t *testing.T) {
	t.Parallel()
	custom := NewState(true)
	rRich := NewRef()
	rMerged := NewRef()
	rUpdated := NewRef()

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Fill().Body(func() {
			h := RichText(c, TextSpan{Text: "Hello"}).Ref(rRich)
			if custom.Get(c) {
				h.FontSize(22).Weight(700)
			}
			WithTextStyle(c, TextStyle{Family: "Mono", Size: 15, Italic: true, LetterSpacing: 1.5, TabSize: 4}, func() {
				RichText(c, TextSpan{Text: "Merged"}).Ref(rMerged).TextStyle(TextStyle{Weight: 600})
				Text(c, "Cleared").Ref(rUpdated).UpdateTextStyle(func(s *TextStyle) {
					s.Italic = false
					s.LetterSpacing = 0
				})
			})
		})
	}, TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.dev = &viewDevState{}
	tv.StepFrame(0)

	styleOf := func(r *Ref) TextStyle {
		n := tv.View.nodes.at(int(r.nodeID()))
		return tv.View.textStyleEntry(tv.View.coldTexts.at(int(n.coldText))).style
	}

	if st := styleOf(rMerged); st.Family != "Mono" || st.Size != 15 || st.Weight != 600 || st.TabSize != 4 {
		t.Fatalf("Handle.TextStyle must merge over EnvTextStyle & preserve TabSize, got %+v", st)
	}
	if st := styleOf(rUpdated); st.Family != "Mono" || st.Size != 15 || st.TabSize != 4 || st.Italic || st.LetterSpacing != 0 {
		t.Fatalf("UpdateTextStyle failed to preserve/clear fields: %+v", st)
	}

	// Removing conditional FontSize/Weight on RichText must not leak stale style on reuse.
	custom.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if st := styleOf(rRich); st.Size != 0 || st.Weight != 0 {
		t.Fatalf("RichText leaked stale TextStyle on reuse: %+v", st)
	}
}

func TestContextAnyNonComparableDoesNotPanic(t *testing.T) {
	t.Parallel()
	ctxAny := NewContext[any](nil)
	ver := NewState(0)
	seenLen := 0

	tv, err := NewTestView(func(c *Ctx) {
		v := ver.Get(c)
		payload := []int{v, v + 1}
		Provide(c, ctxAny, any(payload), func() {
			Scope(c, func(c *Ctx) {
				if s, ok := Read(c, ctxAny).([]int); ok {
					seenLen = len(s)
				}
				Box(c).Size(Px(10), Px(10))
			})
		})
	}, TestViewOptions{Width: 60, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.dev = &viewDevState{}
	tv.StepFrame(0)
	ver.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if seenLen != 2 {
		t.Fatalf("expected seenLen=2, got %d", seenLen)
	}
}

func TestRefRequestDrawGoroutineSafeAndFocusedKeyLazyResolve(t *testing.T) {
	t.Parallel()
	rDraw := NewRef()
	rFocus := NewRef()
	var draws atomic.Int32
	tick := NewState(0)

	tv, err := NewTestView(func(c *Ctx) {
		_ = tick.Get(c)
		Col(c).Fill().Body(func() {
			Box(c).Ref(rDraw).Size(Px(40), Px(40)).Draw(func(p *paint.Painter, b geom.RectF) {
				draws.Add(1)
			})
			Box(c).Ref(rFocus).Size(Px(40), Px(20)).Focusable()
		})
	}, TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.dev = &viewDevState{}
	tv.StepFrame(0)

	// Focus via Ref without ever calling h.Key(); FocusedKey() must still work with View.IsFocused.
	rFocus.Focus()
	fk, ok := tv.View.FocusedKey()
	if !ok || fk == 0 || !tv.View.IsFocused(fk) {
		t.Fatalf("FocusedKey()=%v ok=%v failed View.IsFocused", fk, ok)
	}

	// Background goroutine calling Ref.RequestDraw concurrently with rebuilds must be race-free.
	before := draws.Load()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 8 {
			rDraw.RequestDraw()
		}
	}()
	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	wg.Wait()
	tv.StepFrame(32 * time.Millisecond)
	if draws.Load() <= before {
		t.Fatalf("expected Ref.RequestDraw to schedule redraw, draws=%d before=%d", draws.Load(), before)
	}
}

func TestInstantSnapSameTargetAndLookTransitionPartialSpec(t *testing.T) {
	t.Parallel()
	target := NewState[float32](0)
	snap := NewState(false)
	var spVal, trVal float32
	rLook := NewRef()

	tv, err := NewTestView(func(c *Ctx) {
		sp := SpringGentle
		tr := TransitionSpec{Duration: 200 * time.Millisecond}
		if snap.Get(c) {
			sp.Instant = true
			tr.Instant = true
		}
		spVal = Spring(c, target.Get(c), sp).Value()
		trVal = Transition(c, target.Get(c), tr).Value()
		Box(c).Ref(rLook).Size(Px(40), Px(20)).
			HoverBg(Hex(0x222222)).
			LookTransition(LookSpec{PressIn: SpringSpec{Stiffness: 999, Damping: 50, Mass: 1}})
	}, TestViewOptions{Width: 80, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.dev = &viewDevState{}
	tv.StepFrame(0)

	// Start animating 0 -> 100.
	target.Set(100)
	tv.StepFrame(16 * time.Millisecond)
	// Mid-flight snap with Instant=true at SAME target=100 must immediately reach 100.
	snap.Set(true)
	tv.StepFrame(32 * time.Millisecond)
	if spVal != 100 || trVal != 100 {
		t.Fatalf("mid-flight Instant=true snap at same target failed: sp=%.2f tr=%.2f", spVal, trVal)
	}

	// LookTransition with zero HoverIn must preserve custom PressIn and fill default HoverIn.
	n := tv.View.nodes.at(int(rLook.nodeID()))
	cp := tv.View.coldPaints.at(int(n.coldPaint))
	csp := tv.View.coldStatePaints.at(int(cp.stateIdx))
	cse := &tv.View.coldStateExtras[csp.extraIdx]
	if cse.spec.PressIn.Stiffness != 999 {
		t.Fatalf("LookTransition discarded custom PressIn when HoverIn was zero: %+v", cse.spec.PressIn)
	}
	if cse.spec.HoverIn != binding.DefaultLookSpec.HoverIn {
		t.Fatalf("LookTransition did not fill default HoverIn: %+v", cse.spec.HoverIn)
	}
}

func TestHandleValidDuplicateBodyWarningAndP2Ergonomics(t *testing.T) {
	t.Parallel()
	if (Handle{}).Valid() {
		t.Fatal("zero Handle must not be Valid()")
	}
	var validBox bool
	tv, err := NewTestView(func(c *Ctx) {
		sc := UseScrollState(c)
		Boundary(c, func(c *Ctx) {
			b := Box(c).Size(Px(80), Px(40)).
				Border(StrokeSides(1, 0, 1, 0, Hex(0x334455))).
				HoverBorder(Stroke(1, Hex(0x667788))).
				BindScaleX(ConstFloat(1)).
				BindScaleY(ConstFloat(1)).
				Scroll(ScrollOpts{State: sc})
			validBox = b.Valid()
			// Intentional duplicate Body to verify dev warning fires.
			b.Body(func() { Box(c).Size(Px(10), Px(10)) })
			b.Body(func() { Box(c).Size(Px(20), Px(20)) })
		})
	}, TestViewOptions{Width: 120, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.dev = &viewDevState{}
	tv.StepFrame(0)
	if !validBox {
		t.Fatal("mounted Handle must be Valid()")
	}
	found := false
	for _, d := range tv.View.Dev().Diagnostics().Warnings {
		if d.Code == "duplicate_body" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected duplicate_body dev warning, got %+v", tv.View.Dev().Diagnostics().Warnings)
	}
}

func TestImageChainedCornersOverrideRadiusAndOnSettleTween(t *testing.T) {
	t.Parallel()

	var imgHandle gpu.ImageHandle
	pix := make([]byte, 40*40*4)
	for i := range pix {
		pix[i] = 255
	}

	settled := 0
	activeTween := NewState(true)

	var tv *TestView
	var err error
	tv, err = NewTestView(func(c *Ctx) {
		if imgHandle.ID == 0 && c.v.surf != nil && c.v.surf.Runtime() != nil && c.v.surf.Runtime().Images != nil {
			h, ok := c.v.surf.Runtime().Images.AllocPinned(40, 40, 40*4, gpu.FormatRGBA8Premul, pix)
			if ok {
				imgHandle = h
			}
		}
		tw := Tween(c, activeTween.Get(c), 0, 1, motion.TweenSpec{
			Duration: 64 * time.Millisecond,
		}, 0)
		OnSettle(c, tw, func() {
			settled++
		})
		ZStack(c).Fill().Bg(Hex(0x000000)).Body(func() {
			Image(c, imgHandle, ImageOpts{
				Width:  40,
				Height: 40,
				Radius: 12,
				Fit:    ImageFitFill,
			}).Corners(0, 12, 12, 12)
		})
	}, TestViewOptions{Width: 60, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	// Top-left corner had ImageOpts{Radius: 12} overridden to 0 via .Corners(0, 12, 12, 12),
	// so pixel (1, 1) must be painted white from the solid image rather than clipped out.
	w, _, px := tv.Readback()
	offTL := (1*w + 1) * 4
	if px[offTL] < 200 || px[offTL+1] < 200 || px[offTL+2] < 200 {
		t.Fatalf("chained .Corners(0, ...) did not override ImageOpts.Radius=12 at (1,1): rgba=%v", px[offTL:offTL+4])
	}
	// Top-right corner keeps radius 12, so corner pixel (38, 1) remains clipped to black bg.
	offTR := (1*w + 38) * 4
	if px[offTR] > 20 || px[offTR+1] > 20 || px[offTR+2] > 20 {
		t.Fatalf("expected top-right corner radius 12 at (38,1) to remain bg black, got rgba=%v", px[offTR:offTR+4])
	}

	// ui.OnSettle must fire once the ui.Tween settles.
	tv.Settle(30)
	if settled != 1 {
		t.Fatalf("OnSettle(c, Tween(...)) settled count = %d, want 1", settled)
	}
}
