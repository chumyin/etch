package edit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestNumberInputScrubUpDownShiftAltClampAndLiveSync(t *testing.T) {
	t.Parallel()
	val := ui.NewState(50.0)
	var partsSnap edit.NumberInputParts
	var changes []float64
	builds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		edit.NumberInput(c.KeyStr("scrubNum"), val, func(c *ui.Ctx, parts edit.NumberInputParts) {
			partsSnap = parts
			parts.Root.Size(ui.Px(260), ui.Px(36)).Gap(4)
			parts.DecrementBtn.Size(ui.Px(28), ui.Px(32)).Body(func() {
				ui.Text(c, "-", text.Style{Size: 14})
			})
			parts.Input.Size(ui.Px(100), ui.Px(32))
			parts.IncrementBtn.Size(ui.Px(28), ui.Px(32)).Body(func() {
				ui.Text(c, "+", text.Style{Size: 14})
			})
			parts.ScrubHandle.Size(ui.Px(60), ui.Px(32)).Body(func() {
				ui.Text(c, "W", text.Style{Size: 14})
			})
		}, edit.NumberInputOpts{
			Min:              0,
			Max:              100,
			HasMin:           true,
			HasMax:           true,
			Step:             1,
			LargeStep:        10,
			AllowScrub:       true,
			ScrubSensitivity: 4,
			Label:            "Width",
			OnChange:         func(v float64) { changes = append(changes, v) },
		})
	}, uitest.TestViewOptions{Width: 320, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// ScrubHandle is positioned after incBtn: [0..28] +4 + [32..132] +4 + [136..164] +4 + [168..228].
	const scrubX = 190.0
	const scrubY = 16.0

	// 1. Hover sets CursorResizeEW; sub-slop click does NOT start scrubbing or alter value.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX, Y: scrubY, Timestamp: 10 * time.Millisecond})
	if got := tv.Harness.Cursor(); got != input.CursorResizeEW {
		t.Fatalf("ScrubHandle hover cursor = %v, want CursorResizeEW", got)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: scrubX, Y: scrubY, Button: 0, Timestamp: 20 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX + 2, Y: scrubY, Timestamp: 30 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: scrubX + 2, Y: scrubY, Button: 0, Timestamp: 40 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 50 || partsSnap.Scrubbing || len(changes) != 0 {
		t.Fatalf("sub-slop click mutated state: val=%v scrubbing=%v changes=%v", val.Peek(), partsSnap.Scrubbing, changes)
	}

	// 2. Scrub right +20 DIPs (5 steps @ 4 DIPs/step -> 55), then left -12 DIPs (-3 steps -> 52).
	buildsBefore := builds
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: scrubX, Y: scrubY, Button: 0, Timestamp: 100 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX + 20, Y: scrubY, Timestamp: 116 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if !partsSnap.Scrubbing {
		t.Fatal("expected parts.Scrubbing=true during drag")
	}
	if val.Peek() != 55 || partsSnap.Value != 55 || partsSnap.Text.Peek() != "55" {
		t.Fatalf("after +20px scrub: val=%v partsVal=%v text=%q, want 55", val.Peek(), partsSnap.Value, partsSnap.Text.Peek())
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX + 8, Y: scrubY, Timestamp: 132 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 52 || partsSnap.Text.Peek() != "52" {
		t.Fatalf("after -12px scrub: val=%v text=%q, want 52", val.Peek(), partsSnap.Text.Peek())
	}

	// 3. Shift coarse scrub (+8 DIPs = 2 steps * LargeStep(10) = +20 -> 72).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX + 16, Y: scrubY, Mods: input.ModShift, Timestamp: 148 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 72 || partsSnap.Text.Peek() != "72" {
		t.Fatalf("after Shift +8px scrub: val=%v text=%q, want 72", val.Peek(), partsSnap.Text.Peek())
	}

	// 4. Alt fine scrub (+12 DIPs = 3 steps * 0.1*Step(1) = +0.3 -> 72.3).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX + 28, Y: scrubY, Mods: input.ModAlt, Timestamp: 164 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 72.3 || partsSnap.Text.Peek() != "72.3" {
		t.Fatalf("after Alt +12px scrub: val=%v text=%q, want 72.3", val.Peek(), partsSnap.Text.Peek())
	}

	// 5. Verify Accessibility tree Value reflects live scrubbed value ("72.3").
	tree, _ := tv.Harness.AccessTree()
	var stepper input.AccessNode
	for _, n := range tree.Nodes {
		if n.Role == input.RoleStepper && n.Label == "Width" {
			stepper = n
		}
	}
	if stepper.Now != 72.3 || stepper.Value != "72.3" {
		t.Fatalf("stepper ARIA after scrub = Now:%v Value:%q, want 72.3", stepper.Now, stepper.Value)
	}

	// 6. Clamp to Max (100) with Shift coarse scrub, then immediately step down -10 on -4px drag.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX + 88, Y: scrubY, Mods: input.ModShift, Timestamp: 180 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 100 || partsSnap.Text.Peek() != "100" || partsSnap.CanIncrement {
		t.Fatalf("after Max clamp scrub: val=%v text=%q canInc=%v", val.Peek(), partsSnap.Text.Peek(), partsSnap.CanIncrement)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX + 84, Y: scrubY, Mods: input.ModShift, Timestamp: 196 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 90 || partsSnap.Text.Peek() != "90" {
		t.Fatalf("after immediate scrub back from Max: val=%v text=%q, want 90", val.Peek(), partsSnap.Text.Peek())
	}

	// 7. Clamp to Min (0) on large negative Shift scrub, then release.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: scrubX - 40, Y: scrubY, Mods: input.ModShift, Timestamp: 212 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: scrubX - 40, Y: scrubY, Button: 0, Timestamp: 228 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 0 || partsSnap.Text.Peek() != "0" || partsSnap.CanDecrement {
		t.Fatalf("after Min clamp scrub: val=%v text=%q canDec=%v", val.Peek(), partsSnap.Text.Peek(), partsSnap.CanDecrement)
	}
	if partsSnap.Scrubbing {
		t.Fatal("expected parts.Scrubbing=false after PointerUp")
	}

	if builds != buildsBefore {
		t.Fatalf("scrubbing rebuilt parent scope (%d -> %d)", buildsBefore, builds)
	}
	if len(changes) < 6 {
		t.Fatalf("expected live OnChange callbacks during scrub, got %v", changes)
	}
}

func TestNumberInputScrubDisabledReadOnlyAndAllowScrubFalse(t *testing.T) {
	t.Parallel()
	val := ui.NewState(10.0)
	readOnly := ui.NewState(true)
	var partsSnap edit.NumberInputParts

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		edit.NumberInput(c.KeyStr("roNum"), val, func(c *ui.Ctx, parts edit.NumberInputParts) {
			partsSnap = parts
			parts.Root.Size(ui.Px(220), ui.Px(36)).Gap(4)
			parts.DecrementBtn.Size(ui.Px(28), ui.Px(32))
			parts.Input.Size(ui.Px(80), ui.Px(32))
			parts.IncrementBtn.Size(ui.Px(28), ui.Px(32))
			parts.ScrubHandle.Size(ui.Px(50), ui.Px(32))
		}, edit.NumberInputOpts{
			ReadOnly:   readOnly.Get(c),
			AllowScrub: true,
		})
	}, uitest.TestViewOptions{Width: 260, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// ReadOnly blocks scrub.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 170, Y: 16, Timestamp: 10 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 170, Y: 16, Button: 0, Timestamp: 20 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 210, Y: 16, Timestamp: 40 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 210, Y: 16, Button: 0, Timestamp: 60 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 10 || partsSnap.Scrubbing {
		t.Fatalf("ReadOnly scrub mutated state: val=%v scrubbing=%v", val.Peek(), partsSnap.Scrubbing)
	}

	// Default sensitivity (4 DIPs/step) works once ReadOnly=false, and PointerCancel clears Scrubbing.
	readOnly.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 170, Y: 16, Button: 0, Timestamp: 100 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 186, Y: 16, Timestamp: 116 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 14 || !partsSnap.Scrubbing {
		t.Fatalf("default sensitivity scrub: val=%v scrubbing=%v, want 14 / true", val.Peek(), partsSnap.Scrubbing)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerCancel, X: 186, Y: 16, Timestamp: 132 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if partsSnap.Scrubbing {
		t.Fatal("expected Scrubbing=false after PointerCancel")
	}

	// AllowScrub=false leaves ScrubHandle collapsed/inert and preserves normal stepper clicks.
	val2 := ui.NewState(5.0)
	var parts2 edit.NumberInputParts
	tv2, err := uitest.NewTestView(func(c *ui.Ctx) {
		edit.NumberInput(c.KeyStr("noScrub"), val2, func(c *ui.Ctx, parts edit.NumberInputParts) {
			parts2 = parts
			parts.Root.Size(ui.Px(220), ui.Px(36)).Gap(4)
			parts.DecrementBtn.Size(ui.Px(28), ui.Px(32))
			parts.Input.Size(ui.Px(100), ui.Px(32))
			parts.IncrementBtn.Size(ui.Px(28), ui.Px(32))
		}, edit.NumberInputOpts{AllowScrub: false})
	}, uitest.TestViewOptions{Width: 260, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #2: %v", err)
	}
	defer tv2.Close()
	tv2.StepFrame(0)
	tv2.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 146, Y: 16})
	tv2.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 146, Y: 16, Button: 0, Clicks: 1})
	tv2.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 146, Y: 16, Button: 0})
	tv2.StepFrame(16 * time.Millisecond)
	if val2.Peek() != 6 || parts2.Scrubbing {
		t.Fatalf("AllowScrub=false increment click failed: val=%v scrubbing=%v", val2.Peek(), parts2.Scrubbing)
	}
}
