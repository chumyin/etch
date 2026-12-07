package ui

import (
	"github.com/ekesti/etch/sys/input"
	"testing"
	"time"
)

func TestFocusTabOrderQuietPreventScrollAndPreserve(t *testing.T) {
	t.Parallel()
	sc := NewScrollState()
	var focusLog []string
	var lastVis bool
	var rA, rB, rC, rOff, rToolbar, rToolbarFoc *Ref

	tv, err := NewTestView(func(c *Ctx) {
		rA = UseRef(c)
		rB = UseRef(c)
		rC = UseRef(c)
		rOff = UseRef(c)
		rToolbar = UseRef(c)
		rToolbarFoc = UseRef(c)

		Col(c).Size(Px(300), Px(300)).Body(func() {
			// Toolbar button with PreserveFocus must not blur focused field on click,
			// even when also keyboard-focusable (roving focus group / Tab-reachable).
			Box(c).Ref(rToolbar).Size(Px(80), Px(24)).PreserveFocus().OnClick(func(*InputEvent) {})
			Box(c).Ref(rToolbarFoc).Size(Px(80), Px(24)).Focusable().PreserveFocus().OnClick(func(*InputEvent) {})

			// Positive TabIndex(2) vs TabIndex(1) vs default 0 vs TabIndex(-1).
			Box(c).Ref(rB).Size(Px(80), Px(24)).FocusNode(FocusNode{
				TabIndex: 2,
				OnFocus:  func(vis bool) { focusLog = append(focusLog, "b"); lastVis = vis },
				OnBlur:   func() { focusLog = append(focusLog, "-b") },
			})
			Box(c).Size(Px(80), Px(24)).FocusNode(FocusNode{TabIndex: -1})
			Box(c).Size(Px(80), Px(24)).FocusNode(FocusNode{Disabled: true})
			Box(c).Ref(rA).Size(Px(80), Px(24)).FocusNode(FocusNode{
				TabIndex: 1,
				OnFocus:  func(vis bool) { focusLog = append(focusLog, "a"); lastVis = vis },
				OnBlur:   func() { focusLog = append(focusLog, "-a") },
			})
			Box(c).Ref(rC).Size(Px(80), Px(24)).FocusNode(FocusNode{
				TabIndex: 0,
				OnFocus:  func(vis bool) { focusLog = append(focusLog, "c"); lastVis = vis },
			})

			// Scroller with an offscreen focusable target.
			Col(c).Size(Px(200), Px(40)).Scroll(ScrollOpts{State: sc, Axes: ScrollVertical}).Body(func() {
				Box(c).Size(Px(100), Px(100))
				Box(c).Ref(rOff).Size(Px(100), Px(20)).Focusable()
			})
		})
	}, TestViewOptions{Width: 300, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View

	// Tab advances: a (TabIndex 1) -> b (TabIndex 2) -> toolbar-focusable (TabIndex 0) -> c (TabIndex 0) -> off (TabIndex 0) -> wraps to a.
	for _, want := range []*Ref{rA, rB, rToolbarFoc, rC, rOff, rA} {
		tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
		if !want.IsFocused() {
			got, ok := v.FocusedKey()
			t.Fatalf("Tab focus = (%v,%v), want %v", got, ok, want.Key())
		}
		if !want.IsFocusVisible() {
			t.Fatalf("expected FocusVisible=true after Tab on %v", want.Key())
		}
	}

	// Shift+Tab wraps backward: a -> off.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab, Mods: input.ModShift})
	if !rOff.IsFocused() {
		got, _ := v.FocusedKey()
		t.Fatalf("Shift+Tab wrap = %v, want rOff (%v)", got, rOff.Key())
	}

	// Reset scroll & test Quiet + PreventScroll vs normal Focus.
	sc.ScrollTo(0, 0)
	rA.Focus(FocusOpts{Quiet: true, PreventScroll: true})
	if rA.IsFocusVisible() || lastVis {
		t.Fatalf("expected Quiet FocusVisible=false")
	}

	// Clicking PreserveFocus toolbar keeps rA focused.
	tbID := rToolbar.nodeID()
	b := v.nodeWindowBounds(tbID)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: b.X + 5, Y: b.Y + 5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: b.X + 5, Y: b.Y + 5})
	if !rA.IsFocused() {
		t.Fatalf("PreserveFocus toolbar blurred rA")
	}
	tbFocID := rToolbarFoc.nodeID()
	bf := v.nodeWindowBounds(tbFocID)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: bf.X + 5, Y: bf.Y + 5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: bf.X + 5, Y: bf.Y + 5})
	if !rA.IsFocused() {
		t.Fatalf("Focusable+PreserveFocus toolbar stole focus from rA")
	}

	// rOff.Focus(PreventScroll: true) must NOT scroll sc.
	rOff.Focus(FocusOpts{PreventScroll: true})
	_, sy := sc.Offset()
	if sy != 0 {
		t.Fatalf("PreventScroll=true moved scroll to %.1f", sy)
	}
	// rOff.Focus() without PreventScroll must auto-scroll sc down to reveal offscreen item.
	rA.Focus()
	rOff.Focus()
	_, sy = sc.Offset()
	if sy <= 0 {
		t.Fatalf("expected Focus without PreventScroll to reveal rOff (sy > 0), got %.1f", sy)
	}
}

func TestFocusTrapContainmentRestoreAndCaptureShortcuts(t *testing.T) {
	t.Parallel()
	showTrap := NewState(false)
	recordKeys := NewState(false)
	autoFocusKey := NewState(false)

	var outerRef, t1Ref, t2Ref, recRef *Ref
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Body(func() {
			outerRef = UseRef(c)
			Box(c).Ref(outerRef).Size(Px(80), Px(20)).Focusable()

			recRef = UseRef(c)
			Box(c).Ref(recRef).Size(Px(80), Px(20)).Focusable().CaptureShortcuts(recordKeys.Get(c))

			if showTrap.Get(c) {
				Key(c, "trap", func() {
					Col(c).Size(Px(200), Px(100)).FocusTrap().Body(func() {
						t1Ref = UseRef(c)
						Box(c).Ref(t1Ref).Size(Px(80), Px(20)).Focusable()
						t2Ref = UseRef(c)
						Box(c).Ref(t2Ref).Size(Px(80), Px(20)).Focusable()
						if autoFocusKey.Get(c) {
							t2Ref.Focus()
						}
					})
				})
			}
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	outerRef.Focus()
	if !outerRef.IsFocused() {
		t.Fatal("expected outer focused")
	}

	// Open FocusTrap + queue t2Ref.Focus() during build -> resolved same frame with zero lag.
	autoFocusKey.Set(true)
	showTrap.Set(true)
	tv.StepFrame(16 * time.Millisecond)

	if !t2Ref.IsFocused() {
		got, ok := v.FocusedKey()
		t.Fatalf("expected immediate post-layout focus on t2 (%v), got (%v,%v)", t2Ref.Key(), got, ok)
	}

	// Tab stays contained inside trap: t2 -> t1 -> t2 (never leaves to outerRef/recRef).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if !t1Ref.IsFocused() {
		got, _ := v.FocusedKey()
		t.Fatalf("Tab inside trap = %v, want t1 (%v)", got, t1Ref.Key())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if !t2Ref.IsFocused() {
		got, _ := v.FocusedKey()
		t.Fatalf("Tab wrap inside trap = %v, want t2 (%v)", got, t2Ref.Key())
	}

	// Unmounting FocusTrap deterministically restores outerRef (with FocusVisible preserved).
	autoFocusKey.Set(false)
	showTrap.Set(false)
	tv.StepFrame(32 * time.Millisecond)
	if !outerRef.IsFocused() || !outerRef.IsFocusVisible() {
		got, _ := v.FocusedKey()
		t.Fatalf("expected trap unmount to restore outerRef (%v) visible, got %v visible=%v", outerRef.Key(), got, v.focusVisible)
	}

	// CaptureShortcuts toggles cleanly when focused and clears on blur.
	recordKeys.Set(true)
	tv.StepFrame(48 * time.Millisecond)
	if tv.Harness.Surface.ShortcutCapture() {
		t.Fatal("CaptureShortcuts should stay false while recRef is NOT focused")
	}
	recRef.Focus()
	if !tv.Harness.Surface.ShortcutCapture() {
		t.Fatal("expected ShortcutCapture=true when recRef focused with CaptureShortcuts(true)")
	}
	v.Blur()
	if tv.Harness.Surface.ShortcutCapture() {
		t.Fatal("expected ShortcutCapture=false after Blur")
	}
}

func TestFocusWithinAndFocusTakesText(t *testing.T) {
	t.Parallel()
	client := newTestUTF16TextClient("hi", 2)
	tick := NewState(0)
	var parentRef, btnRef, fieldRef, outsideRef *Ref
	var ctxWithinParent, ctxTakesText bool

	tv, err := NewTestView(func(c *Ctx) {
		_ = tick.Get(c)
		parentRef = UseRef(c)
		btnRef = UseRef(c)
		fieldRef = UseRef(c)
		outsideRef = UseRef(c)
		ctxWithinParent = parentRef.FocusWithin()
		ctxTakesText = c.FocusTakesText()

		Col(c).Size(Px(300), Px(200)).Body(func() {
			Col(c).Ref(parentRef).Size(Px(200), Px(100)).Body(func() {
				Box(c).Ref(btnRef).Size(Px(80), Px(24)).Focusable()
				Box(c).Ref(fieldRef).Size(Px(120), Px(24)).Focusable().TextInput(TextInputOpts{Client: client, Purpose: input.TextPurposeNormal})
			})
			Box(c).Ref(outsideRef).Size(Px(80), Px(24)).Focusable()
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	checkCtx := func(wantWithin, wantText bool, label string) {
		t.Helper()
		tick.Set(tick.Get(nil) + 1)
		tv.StepFrame(16 * time.Millisecond)
		if ctxWithinParent != wantWithin || ctxTakesText != wantText {
			t.Fatalf("%s: Ctx (within=%v, text=%v), want (%v, %v)", label, ctxWithinParent, ctxTakesText, wantWithin, wantText)
		}
	}

	if parentRef.FocusWithin() || v.FocusTakesText() {
		t.Fatal("expected FocusWithin and FocusTakesText false when unfocused")
	}
	checkCtx(false, false, "unfocused")

	btnRef.Focus()
	if !parentRef.FocusWithin() || !btnRef.FocusWithin() || outsideRef.FocusWithin() || v.FocusTakesText() {
		t.Fatalf("btn focus: withinParent=%v withinBtn=%v withinOutside=%v takesText=%v",
			parentRef.FocusWithin(), btnRef.FocusWithin(), outsideRef.FocusWithin(), v.FocusTakesText())
	}
	checkCtx(true, false, "btn")

	fieldRef.Focus()
	if !parentRef.FocusWithin() || !v.FocusTakesText() {
		t.Fatalf("field focus: withinParent=%v takesText=%v", parentRef.FocusWithin(), v.FocusTakesText())
	}
	checkCtx(true, true, "field")

	outsideRef.Focus()
	if parentRef.FocusWithin() || !outsideRef.FocusWithin() || v.FocusTakesText() {
		t.Fatalf("outside focus: withinParent=%v withinOutside=%v takesText=%v",
			parentRef.FocusWithin(), outsideRef.FocusWithin(), v.FocusTakesText())
	}
	checkCtx(false, false, "outside")

	v.Blur()
	if parentRef.FocusWithin() || outsideRef.FocusWithin() || v.FocusTakesText() {
		t.Fatal("expected FocusWithin and FocusTakesText false after Blur")
	}
	checkCtx(false, false, "blur")
}
