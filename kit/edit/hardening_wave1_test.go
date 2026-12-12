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

// U5 & 10b: NumberInput Up/Down/Enter must not leak into TextInput,
// and non-zero Min/Max work without needing HasMin/HasMax.
func TestWave1NumberInputStopPropAndOptionNormalization(t *testing.T) {
	t.Parallel()
	val := ui.NewState(15.0)
	var inpKey ui.NodeKey
	var textState *ui.State[string]

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		edit.NumberInput(c, val, func(c *ui.Ctx, p edit.NumberInputParts) {
			p.Root.Size(ui.Px(200), ui.Px(36))
			inp := p.Input().Size(ui.Px(120), ui.Px(32))
			inpKey = inp.Key()
			textState = p.Text
		}, edit.NumberInputOpts{
			// Non-zero Min and Max without HasMin/HasMax must still clamp!
			Min:   10,
			Max:   20,
			Step:  1,
			Style: text.Style{Size: 13},
		})
	}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View().Focus(inpKey)
	tv.StepFrame(16 * time.Millisecond)

	// Step up past Max (20) -> clamps at 20 even though HasMax was false.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyPageUp})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 20 {
		t.Fatalf("expected non-zero Max=20 to clamp without HasMax, got %v", val.Peek())
	}

	// Step down past Min (10) -> clamps at 10 even though HasMin was false.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyPageDown})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 10 {
		t.Fatalf("expected non-zero Min=10 to clamp without HasMin, got %v", val.Peek())
	}

	// Pressing Up at Max=20 clamps to 20 (text unchanged) and stops propagation:
	// TextInput's KeyUp (MoveHome) must NOT run and move the caret from index 1 to 0!
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyPageUp})
	tv.StepFrame(16 * time.Millisecond)
	// Caret is at end (2) of "20"; press Left -> caret at 1; press Up -> must stay at 1 (not Home=0).
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyLeft})
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyUp})
	tv.SendEvent(uitest.Event{Kind: uitest.TextInput, Text: "5"})
	tv.StepFrame(16 * time.Millisecond)
	// Typing "5" at caret index 1 of "20" produces "250"; if KeyUp leaked MoveHome, it would produce "520".
	if got := textState.Peek(); got != "250" {
		t.Fatalf("KeyUp leaked into TextInput (caret moved): text=%q, want \"250\"", got)
	}
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 20 || textState.Peek() != "20" {
		t.Fatalf("Enter did not clamp and commit: val=%v text=%q", val.Peek(), textState.Peek())
	}
}
