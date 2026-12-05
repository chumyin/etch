package edit_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestNumberInputSteppingClampingWheelARIAAndZeroParentRebuild(t *testing.T) {
	t.Parallel()
	val := ui.NewState(5.0)
	var rootKey, inpKey, incKey, decKey ui.NodeKey
	var partsSnap edit.NumberInputParts
	var changes []float64
	builds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		h := edit.NumberInput(c.KeyStr("qty"), val, func(c *ui.Ctx, parts edit.NumberInputParts) {
			partsSnap = parts
			inpKey = parts.Input.Key()
			incKey = parts.IncrementBtn.Key()
			decKey = parts.DecrementBtn.Key()

			parts.Root.Size(ui.Px(200), ui.Px(36)).Gap(4)
			parts.DecrementBtn.Size(ui.Px(28), ui.Px(32)).Body(func() {
				ui.Text(c, "-", text.Style{Size: 14})
			})
			parts.Input.Size(ui.Px(120), ui.Px(32))
			parts.IncrementBtn.Size(ui.Px(28), ui.Px(32)).Body(func() {
				ui.Text(c, "+", text.Style{Size: 14})
			})
		}, edit.NumberInputOpts{
			Min:        0,
			Max:        10,
			HasMin:     true,
			HasMax:     true,
			Step:       1,
			LargeStep:  5,
			AllowWheel: true,
			Label:      "Quantity",
			TestID:     "qty-stepper",
			ValueText:  func(v float64) string { return fmt.Sprintf("%.0f items", v) },
			OnChange:   func(v float64) { changes = append(changes, v) },
		})
		rootKey = h.Key()
	}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if rootKey == 0 || rootKey != partsSnap.Root.Key() {
		t.Fatalf("returned Handle key = %d, want Root key = %d", rootKey, partsSnap.Root.Key())
	}

	// Verify RoleStepper ARIA metadata.
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var stepper input.AccessNode
	found := false
	for _, n := range tree.Nodes {
		if n.Role == input.RoleStepper && n.Label == "Quantity" {
			stepper = n
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected RoleStepper AccessNode, got %+v", tree.Nodes)
	}
	if stepper.Min != 0 || stepper.Max != 10 || stepper.Now != 5 || stepper.Step != 1 || stepper.Value != "5 items" {
		t.Fatalf("stepper ARIA mismatch: %+v", stepper)
	}

	// Keyboard stepping on Input: Up (+1), PageUp (+5 -> clamped at 10), Home (0), End (10).
	tv.View.Focus(inpKey)
	buildsBefore := builds
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 6 || partsSnap.Text.Peek() != "6" {
		t.Fatalf("after Up: val=%v text=%q", val.Peek(), partsSnap.Text.Peek())
	}
	if builds != buildsBefore {
		t.Fatalf("stepping rebuilt parent scope (%d -> %d)", buildsBefore, builds)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyPageUp})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 10 || partsSnap.CanIncrement {
		t.Fatalf("after PageUp clamp: val=%v CanIncrement=%v", val.Peek(), partsSnap.CanIncrement)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 0 || partsSnap.CanDecrement {
		t.Fatalf("after Home: val=%v CanDecrement=%v", val.Peek(), partsSnap.CanDecrement)
	}

	// Click Increment button (+1) and keyboard Space on IncrementBtn.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 170, Y: 16})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 170, Y: 16, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 170, Y: 16, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 1 {
		t.Fatalf("after IncrementBtn click: val=%v, want 1", val.Peek())
	}
	tv.View.Focus(incKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 2 {
		t.Fatalf("after IncrementBtn Space: val=%v, want 2", val.Peek())
	}

	// Wheel scroll while Input is focused.
	tv.View.Focus(inpKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 80, Y: 16})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 80, Y: 16, DY: -10})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 3 {
		t.Fatalf("after wheel up: val=%v, want 3", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 80, Y: 16, DY: 10})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 2 {
		t.Fatalf("after wheel down: val=%v, want 2", val.Peek())
	}

	// Typing out-of-range "99" then blurring commits and clamps to Max (10).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Mods: input.ModSuper})
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "99"})
	tv.View.Blur()
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 10 || partsSnap.Text.Peek() != "10" {
		t.Fatalf("after blur clamp: val=%v text=%q, want 10 / \"10\"", val.Peek(), partsSnap.Text.Peek())
	}

	// Typing invalid text "abc" then Enter reverts to current value ("10").
	tv.View.Focus(inpKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Mods: input.ModSuper})
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "abc"})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 10 || partsSnap.Text.Peek() != "10" {
		t.Fatalf("after invalid Enter revert: val=%v text=%q, want 10 / \"10\"", val.Peek(), partsSnap.Text.Peek())
	}

	// Accessibility actions on RoleStepper.
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: stepper.ID, Action: input.AccessDecrement})
	if val.Peek() != 9 {
		t.Fatalf("AccessDecrement -> %v, want 9", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: stepper.ID, Action: input.AccessSetValue, Text: "4"})
	if val.Peek() != 4 {
		t.Fatalf("AccessSetValue -> %v, want 4", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: stepper.ID, Action: input.AccessIncrement})
	if val.Peek() != 5 {
		t.Fatalf("AccessIncrement -> %v, want 5", val.Peek())
	}
	_ = decKey
	if len(changes) == 0 {
		t.Fatal("expected OnChange callbacks")
	}
}

func TestNumberInputPrecisionAndNoFloatNoise(t *testing.T) {
	t.Parallel()
	val := ui.NewState(0.2)
	var inpKey ui.NodeKey
	var textState *ui.State[string]

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		edit.NumberInput(c.KeyStr("price"), val, func(c *ui.Ctx, parts edit.NumberInputParts) {
			inpKey = parts.Input.Key()
			textState = parts.Text
			parts.Root.Size(ui.Px(160), ui.Px(32))
			parts.Input.Size(ui.Px(100), ui.Px(32))
		}, edit.NumberInputOpts{
			Step:      0.1,
			Precision: 2,
		})
	}, uitest.TestViewOptions{Width: 200, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if textState.Peek() != "0.20" {
		t.Fatalf("initial formatted text = %q, want 0.20", textState.Peek())
	}
	tv.View.Focus(inpKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 0.3 || textState.Peek() != "0.30" {
		t.Fatalf("after +0.1 step: val=%v text=%q, want 0.3 / 0.30", val.Peek(), textState.Peek())
	}

	// External val.Set syncs formatted text cleanly.
	val.Set(1.5)
	tv.StepFrame(16 * time.Millisecond)
	if textState.Peek() != "1.50" {
		t.Fatalf("after external val.Set(1.5): text=%q, want 1.50", textState.Peek())
	}
}
