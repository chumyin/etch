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
	var kA, kB, kC, kOff, kToolbar, kToolbarFoc NodeKey

	tv, err := NewTestView(func(c *Ctx) {
		kA = c.KeyStrID("a")
		kB = c.KeyStrID("b")
		kC = c.KeyStrID("c")
		kOff = c.KeyStrID("off")
		kToolbar = c.KeyStrID("toolbar")
		kToolbarFoc = c.KeyStrID("toolbar-focusable")

		Col(c).Size(Px(300), Px(300)).Body(func() {
			// Toolbar button with PreserveFocus must not blur focused field on click,
			// even when also keyboard-focusable (roving focus group / Tab-reachable).
			Box(c.KeyStr("toolbar")).Size(Px(80), Px(24)).PreserveFocus().OnClick(func(*InputEvent) {})
			Box(c.KeyStr("toolbar-focusable")).Size(Px(80), Px(24)).Focusable().PreserveFocus().OnClick(func(*InputEvent) {})

			// Positive TabIndex(2) vs TabIndex(1) vs default 0 vs TabIndex(-1).
			Box(c.KeyStr("b")).Size(Px(80), Px(24)).FocusNode(FocusNode{
				TabIndex: 2,
				OnFocus:  func(vis bool) { focusLog = append(focusLog, "b"); lastVis = vis },
				OnBlur:   func() { focusLog = append(focusLog, "-b") },
			})
			Box(c.KeyStr("skip")).Size(Px(80), Px(24)).FocusNode(FocusNode{TabIndex: -1})
			Box(c.KeyStr("disabled")).Size(Px(80), Px(24)).FocusNode(FocusNode{Disabled: true})
			Box(c.KeyStr("a")).Size(Px(80), Px(24)).FocusNode(FocusNode{
				TabIndex: 1,
				OnFocus:  func(vis bool) { focusLog = append(focusLog, "a"); lastVis = vis },
				OnBlur:   func() { focusLog = append(focusLog, "-a") },
			})
			Box(c.KeyStr("c")).Size(Px(80), Px(24)).FocusNode(FocusNode{
				TabIndex: 0,
				OnFocus:  func(vis bool) { focusLog = append(focusLog, "c"); lastVis = vis },
			})

			// Scroller with an offscreen focusable target.
			Col(c).Size(Px(200), Px(40)).ScrollState(sc, ScrollOpts{Axes: ScrollVertical}).Body(func() {
				Box(c).Size(Px(100), Px(100))
				Box(c.KeyStr("off")).Size(Px(100), Px(20)).Focusable()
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
	for _, want := range []NodeKey{kA, kB, kToolbarFoc, kC, kOff, kA} {
		tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
		got, ok := v.FocusedKey()
		if !ok || got != want {
			t.Fatalf("Tab focus = (%v,%v), want %v", got, ok, want)
		}
		if !v.IsFocusVisible(want) {
			t.Fatalf("expected FocusVisible=true after Tab on %v", want)
		}
	}

	// Shift+Tab wraps backward: a -> off.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab, Mods: input.ModShift})
	if got, _ := v.FocusedKey(); got != kOff {
		t.Fatalf("Shift+Tab wrap = %v, want kOff (%v)", got, kOff)
	}

	// Reset scroll & test Quiet + PreventScroll vs normal Focus.
	sc.ScrollTo(0, 0)
	v.Focus(kA, FocusOpts{Quiet: true, PreventScroll: true})
	if v.IsFocusVisible(kA) || lastVis {
		t.Fatalf("expected Quiet FocusVisible=false")
	}

	// Clicking PreserveFocus toolbar keeps kA focused.
	tbID := v.keyToNode[kToolbar]
	b := v.nodeWindowBounds(tbID)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: b.X + 5, Y: b.Y + 5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: b.X + 5, Y: b.Y + 5})
	if !v.IsFocused(kA) {
		t.Fatalf("PreserveFocus toolbar blurred kA")
	}
	tbFocID := v.keyToNode[kToolbarFoc]
	bf := v.nodeWindowBounds(tbFocID)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: bf.X + 5, Y: bf.Y + 5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: bf.X + 5, Y: bf.Y + 5})
	if !v.IsFocused(kA) {
		t.Fatalf("Focusable+PreserveFocus toolbar stole focus from kA")
	}

	// Focus(kOff, PreventScroll: true) must NOT scroll sc.
	v.Focus(kOff, FocusOpts{PreventScroll: true})
	_, sy := sc.Offset()
	if sy != 0 {
		t.Fatalf("PreventScroll=true moved scroll to %.1f", sy)
	}
	// Focus(kOff) without PreventScroll must auto-scroll sc down to reveal offscreen item.
	v.Focus(kA)
	v.Focus(kOff)
	_, sy = sc.Offset()
	if sy <= 0 {
		t.Fatalf("expected Focus without PreventScroll to reveal kOff (sy > 0), got %.1f", sy)
	}
}

func TestFocusTrapContainmentRestoreAndCaptureShortcuts(t *testing.T) {
	t.Parallel()
	showTrap := NewState(false)
	recordKeys := NewState(false)
	autoFocusKey := NewState(false)

	var outerKey, t1Key, t2Key, recKey NodeKey
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Body(func() {
			outerKey = c.KeyStrID("outer")
			Box(c.KeyStr("outer")).Size(Px(80), Px(20)).Focusable()

			recKey = c.KeyStrID("rec")
			Box(c.KeyStr("rec")).Size(Px(80), Px(20)).Focusable().CaptureShortcuts(recordKeys.Get(c))

			if showTrap.Get(c) {
				Col(c.KeyStr("trap")).Size(Px(200), Px(100)).FocusTrap().Body(func() {
					t1Key = c.KeyStrID("t1")
					Box(c.KeyStr("t1")).Size(Px(80), Px(20)).Focusable()
					t2Key = c.KeyStrID("t2")
					Box(c.KeyStr("t2")).Size(Px(80), Px(20)).Focusable()
					if autoFocusKey.Get(c) {
						c.Focus(t2Key)
					}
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
	v.Focus(outerKey)
	if !v.IsFocused(outerKey) {
		t.Fatal("expected outer focused")
	}

	// Open FocusTrap + queue c.Focus(t2Key) during build -> resolved same frame with zero lag.
	autoFocusKey.Set(true)
	showTrap.Set(true)
	tv.StepFrame(16 * time.Millisecond)

	if got, ok := v.FocusedKey(); !ok || got != t2Key {
		t.Fatalf("expected immediate post-layout focus on t2 (%v), got (%v,%v)", t2Key, got, ok)
	}

	// Tab stays contained inside trap: t2 -> t1 -> t2 (never leaves to outerKey/recKey).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if got, _ := v.FocusedKey(); got != t1Key {
		t.Fatalf("Tab inside trap = %v, want t1 (%v)", got, t1Key)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if got, _ := v.FocusedKey(); got != t2Key {
		t.Fatalf("Tab wrap inside trap = %v, want t2 (%v)", got, t2Key)
	}

	// Unmounting FocusTrap deterministically restores outerKey (with FocusVisible preserved).
	autoFocusKey.Set(false)
	showTrap.Set(false)
	tv.StepFrame(32 * time.Millisecond)
	if !v.IsFocused(outerKey) || !v.IsFocusVisible(outerKey) {
		got, _ := v.FocusedKey()
		t.Fatalf("expected trap unmount to restore outerKey (%v) visible, got %v visible=%v", outerKey, got, v.focusVisible)
	}

	// CaptureShortcuts toggles cleanly when focused and clears on blur.
	recordKeys.Set(true)
	tv.StepFrame(48 * time.Millisecond)
	if tv.Harness.Surface.ShortcutCapture() {
		t.Fatal("CaptureShortcuts should stay false while recKey is NOT focused")
	}
	v.Focus(recKey)
	if !tv.Harness.Surface.ShortcutCapture() {
		t.Fatal("expected ShortcutCapture=true when recKey focused with CaptureShortcuts(true)")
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
	var parentKey, btnKey, fieldKey, outsideKey NodeKey
	var ctxWithinParent, ctxTakesText bool

	tv, err := NewTestView(func(c *Ctx) {
		_ = tick.Get(c)
		parentKey = c.KeyStrID("parent")
		btnKey = c.KeyStrID("btn")
		fieldKey = c.KeyStrID("field")
		outsideKey = c.KeyStrID("outside")
		ctxWithinParent = c.FocusWithin(parentKey)
		ctxTakesText = c.FocusTakesText()

		Col(c).Size(Px(300), Px(200)).Body(func() {
			Col(c.KeyStr("parent")).Size(Px(200), Px(100)).Body(func() {
				Box(c.KeyStr("btn")).Size(Px(80), Px(24)).Focusable()
				Box(c.KeyStr("field")).Size(Px(120), Px(24)).Focusable().TextInput(client, input.TextPurposeNormal)
			})
			Box(c.KeyStr("outside")).Size(Px(80), Px(24)).Focusable()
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

	if v.FocusWithin(parentKey) || v.FocusTakesText() {
		t.Fatal("expected FocusWithin and FocusTakesText false when unfocused")
	}
	checkCtx(false, false, "unfocused")

	v.Focus(btnKey)
	if !v.FocusWithin(parentKey) || !v.FocusWithin(btnKey) || v.FocusWithin(outsideKey) || v.FocusTakesText() {
		t.Fatalf("btn focus: withinParent=%v withinBtn=%v withinOutside=%v takesText=%v",
			v.FocusWithin(parentKey), v.FocusWithin(btnKey), v.FocusWithin(outsideKey), v.FocusTakesText())
	}
	checkCtx(true, false, "btn")

	v.Focus(fieldKey)
	if !v.FocusWithin(parentKey) || !v.FocusTakesText() {
		t.Fatalf("field focus: withinParent=%v takesText=%v", v.FocusWithin(parentKey), v.FocusTakesText())
	}
	checkCtx(true, true, "field")

	v.Focus(outsideKey)
	if v.FocusWithin(parentKey) || !v.FocusWithin(outsideKey) || v.FocusTakesText() {
		t.Fatalf("outside focus: withinParent=%v withinOutside=%v takesText=%v",
			v.FocusWithin(parentKey), v.FocusWithin(outsideKey), v.FocusTakesText())
	}
	checkCtx(false, false, "outside")

	v.Blur()
	if v.FocusWithin(parentKey) || v.FocusWithin(outsideKey) || v.FocusTakesText() {
		t.Fatal("expected FocusWithin and FocusTakesText false after Blur")
	}
	checkCtx(false, false, "blur")
}
