package control_test

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestSliderPointerDragCaptureKeyboardAndARIA(t *testing.T) {
	t.Parallel()
	val := ui.NewState(25.0)
	rootBuilds := 0
	var changed []float64
	var ended []float64
	var thumbKey ui.NodeKey
	var lastDragging bool

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		control.Slider(c.KeyStr("vol"), val, func(c *ui.Ctx, parts control.SliderParts) {
			thumbKey = parts.Thumb.Key()
			lastDragging = parts.Dragging
			parts.Root.Size(ui.Px(200), ui.Px(24)).Pos(20, 20)
			parts.Track.Size(ui.Px(200), ui.Px(6)).Pos(0, 9)
			parts.Thumb.Size(ui.Px(16), ui.Px(16)).Pos(parts.Fraction*184, 4)
		}, control.SliderOpts{
			Min:         0,
			Max:         100,
			Step:        5,
			LargeStep:   20,
			Label:       "Volume",
			ValueText:   func(v float64) string { return fmt.Sprintf("%.0f%%", v) },
			OnChange:    func(v float64) { changed = append(changed, v) },
			OnChangeEnd: func(v float64) { ended = append(ended, v) },
		})
	}, uitest.TestViewOptions{Width: 260, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Track starts at X=20, W=200 -> X=120 is 50%, X=160 is 70%, X=300 clamps to 100%.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 120, Y: 32})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 120, Y: 32, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 50 || !lastDragging {
		t.Fatalf("on PointerDown at midpoint: val=%.1f dragging=%v, want 50 / true", val.Peek(), lastDragging)
	}
	if !tv.View.IsFocused(thumbKey) {
		t.Fatal("Track PointerDown should focus Thumb")
	}

	// Drag outside track bounds while captured -> clamps to 100
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 300, Y: 5})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 100 {
		t.Fatalf("captured drag past right edge: val=%.1f, want 100", val.Peek())
	}

	// PointerUp at X=160 (70%) -> commits 70 and fires OnChangeEnd
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 160, Y: 32, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 70 || lastDragging {
		t.Fatalf("after PointerUp: val=%.1f dragging=%v, want 70 / false", val.Peek(), lastDragging)
	}
	if len(ended) != 1 || ended[0] != 70 {
		t.Fatalf("OnChangeEnd = %v, want [70]", ended)
	}

	// Keyboard stepping: ArrowRight (+5), PageDown (-20), Home (0), End (100)
	tv.View.Focus(thumbKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	if val.Peek() != 75 {
		t.Fatalf("ArrowRight val=%.1f, want 75", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyPageDown})
	if val.Peek() != 55 {
		t.Fatalf("PageDown val=%.1f, want 55", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	if val.Peek() != 0 {
		t.Fatalf("Home val=%.1f, want 0", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	if val.Peek() != 100 {
		t.Fatalf("End val=%.1f, want 100", val.Peek())
	}

	// Accessibility tree + AccessIncrement / AccessDecrement / AccessSetValue
	tv.StepFrame(16 * time.Millisecond)
	tree, _ := tv.Harness.AccessTree()
	an, ok := findAccessByLabel(tree, "Volume")
	if !ok || an.Role != input.RoleSlider || an.Min != 0 || an.Max != 100 || an.Now != 100 || an.Step != 5 ||
		an.Value != "100%" || an.States&input.AccessHorizontal == 0 ||
		an.Actions&(input.ActionIncrement|input.ActionDecrement|input.ActionSetValue) == 0 {
		t.Fatalf("unexpected Slider AccessNode: ok=%v %+v", ok, an)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: an.ID, Action: input.AccessDecrement})
	if val.Peek() != 95 {
		t.Fatalf("AccessDecrement val=%.1f, want 95", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: an.ID, Action: input.AccessSetValue, Text: "33"})
	if val.Peek() != 35 { // snapped to Step=5
		t.Fatalf("AccessSetValue(33) snapped val=%.1f, want 35", val.Peek())
	}
	if rootBuilds != 1 {
		t.Fatalf("Slider rebuilt parent scope: rootBuilds=%d", rootBuilds)
	}
	if len(changed) == 0 {
		t.Fatal("expected OnChange calls")
	}
}

func TestSliderInvertedAndVertical(t *testing.T) {
	t.Parallel()
	val := ui.NewState(20.0)
	var frac float32
	var thumbKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Slider(c, val, func(c *ui.Ctx, parts control.SliderParts) {
			frac = parts.Fraction
			thumbKey = parts.Thumb.Key()
			parts.Root.Size(ui.Px(24), ui.Px(100)).Pos(10, 10)
			parts.Track.Size(ui.Px(6), ui.Px(100)).Pos(9, 0)
			parts.Thumb.Size(ui.Px(16), ui.Px(16)).Pos(4, parts.Fraction*84)
		}, control.SliderOpts{
			Min:         0,
			Max:         100,
			Step:        10,
			Orientation: focus.Vertical,
			Inverted:    true,
			Label:       "Fader",
		})
	}, uitest.TestViewOptions{Width: 60, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if math.Abs(float64(frac-0.8)) > 1e-4 {
		t.Fatalf("inverted Fraction for 20/100 = %.4f, want 0.8", frac)
	}

	tree, _ := tv.Harness.AccessTree()
	an, ok := findAccessByLabel(tree, "Fader")
	if !ok || an.States&input.AccessVertical == 0 {
		t.Fatalf("expected AccessVertical on vertical slider, got ok=%v %+v", ok, an)
	}

	// Track is Y=10..110. Clicking Y=35 (u = 0.25 from top -> inverted 0.75 -> 75, snapped to 80).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 22, Y: 35})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 22, Y: 35, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 22, Y: 35, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 80 {
		t.Fatalf("inverted vertical click val=%.1f, want 80", val.Peek())
	}

	tv.View.Focus(thumbKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	if val.Peek() != 70 {
		t.Fatalf("inverted vertical ArrowUp val=%.1f, want 70", val.Peek())
	}
}

func TestRangeSliderNearestThumbMinGapClampAndDualARIA(t *testing.T) {
	t.Parallel()
	low := ui.NewState(20.0)
	high := ui.NewState(80.0)
	var lowKey, highKey ui.NodeKey
	var dragLow, dragHigh bool
	var endLow, endHigh float64

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.RangeSlider(c, low, high, func(c *ui.Ctx, parts control.RangeSliderParts) {
			lowKey = parts.LowThumb.Key()
			highKey = parts.HighThumb.Key()
			dragLow = parts.DraggingLow
			dragHigh = parts.DraggingHigh
			parts.Root.Size(ui.Px(200), ui.Px(24)).Pos(0, 0)
			parts.Track.Size(ui.Px(200), ui.Px(6)).Pos(0, 9)
			parts.LowThumb.Size(ui.Px(14), ui.Px(14)).Pos(parts.LowFraction*186, 5)
			parts.HighThumb.Size(ui.Px(14), ui.Px(14)).Pos(parts.HighFraction*186, 5)
		}, control.RangeSliderOpts{
			Min:         0,
			Max:         100,
			Step:        5,
			MinGap:      10,
			Label:       "Price",
			OnChangeEnd: func(l, h float64) { endLow, endHigh = l, h },
		})
	}, uitest.TestViewOptions{Width: 220, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Click at X=60 (30% -> 30): closer to Low(20) than High(80), so Low jumps to 30
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 60, Y: 12})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 60, Y: 12, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if low.Peek() != 30 || high.Peek() != 80 || !dragLow || dragHigh {
		t.Fatalf("track click near low: low=%.1f high=%.1f dragL=%v dragH=%v", low.Peek(), high.Peek(), dragLow, dragHigh)
	}
	// Drag Low all the way past High (X=190 -> 95) -> clamped to High - MinGap = 70
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 190, Y: 12})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 190, Y: 12, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if low.Peek() != 70 || dragLow || endLow != 70 || endHigh != 80 {
		t.Fatalf("clamped low=%.1f dragLow=%v end=(%.1f,%.1f)", low.Peek(), dragLow, endLow, endHigh)
	}

	// Click at X=180 (90% -> 90): closer to High(80) -> High moves to 90
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 12})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 180, Y: 12, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 180, Y: 12, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if high.Peek() != 90 {
		t.Fatalf("track click near high: high=%.1f, want 90", high.Peek())
	}

	// Keyboard on HighThumb clamped to >= Low + MinGap (80)
	tv.View.Focus(highKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	if high.Peek() != 80 {
		t.Fatalf("HighThumb Home clamped = %.1f, want 80", high.Peek())
	}

	// Keyboard on LowThumb
	tv.View.Focus(lowKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	if low.Peek() != 65 {
		t.Fatalf("LowThumb ArrowLeft = %.1f, want 65", low.Peek())
	}
	tv.StepFrame(16 * time.Millisecond)

	// Verify independent RoleSlider nodes in AccessTree
	tree, _ := tv.Harness.AccessTree()
	lowNode, okL := findAccessByLabel(tree, "Price minimum")
	highNode, okH := findAccessByLabel(tree, "Price maximum")
	if !okL || !okH || lowNode.Role != input.RoleSlider || highNode.Role != input.RoleSlider ||
		lowNode.Now != 65 || highNode.Now != 80 {
		t.Fatalf("unexpected RangeSlider AccessNodes: okL=%v %+v | okH=%v %+v", okL, lowNode, okH, highNode)
	}
}

func TestSliderRootEnlargedHitAreaOutsideThinTrack(t *testing.T) {
	t.Parallel()
	val := ui.NewState(20.0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Slider(c.KeyStr("thin"), val, func(c *ui.Ctx, parts control.SliderParts) {
			parts.Root.Size(ui.Px(200), ui.Px(28)).Pos(20, 20)
			parts.Track.Size(ui.Px(200), ui.Px(6)).Pos(0, 11)
			parts.Thumb.Size(ui.Px(14), ui.Px(14)).Pos(parts.Fraction*186, 7)
		}, control.SliderOpts{
			Min:   0,
			Max:   100,
			Step:  1,
			Label: "Scrub",
		})
	}, uitest.TestViewOptions{Width: 260, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Root spans Y=[20..48), while thin 6px Track only spans Y=[31..37).
	// Click and drag at Y=23 (above thin Track, inside Root hit target).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 120, Y: 23})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 120, Y: 23, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 50 {
		t.Fatalf("expected click in enlarged Root above thin track to set 50, got %.1f", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 23})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 180, Y: 23, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != 80 {
		t.Fatalf("expected drag in enlarged Root to set 80, got %.1f", val.Peek())
	}
}
