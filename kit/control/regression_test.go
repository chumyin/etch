package control_test

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

// SliderOpts{Min: 0, Max: 1} with unset Step must step fractionally (not snap to 0 or 1),
// and SliderOpts{Min: 0, Max: 0, HasMax: true} must keep Max=0 instead of defaulting to 100.
func TestSliderUnitRangeDefaultStepAndExplicitZeroMax(t *testing.T) {
	t.Parallel()
	val := ui.NewState(0.0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Slider(c, val, func(c *ui.Ctx, parts control.SliderParts) {
			parts.Root.Size(ui.Px(200), ui.Px(24)).Pos(10, 10)
			parts.Track().Size(ui.Px(200), ui.Px(6)).Pos(0, 9)
			parts.Thumb().Size(ui.Px(16), ui.Px(16))
		}, control.SliderOpts{Min: 0, Max: 1, Label: "Opacity"})
	}, uitest.TestViewOptions{Width: 240, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Click at 35% of track (X = 10 + 70 = 80) -> must land near 0.35, NOT snapped to 0.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 80, Y: 22, Button: 0, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 80, Y: 22, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if math.Abs(val.Peek()-0.35) > 0.02 {
		t.Fatalf("0..1 slider without explicit Step snapped to %v, want ~0.35", val.Peek())
	}

	// Explicit [0, 0] range with HasMax: true must stay clamped to 0.
	zVal := ui.NewState(50.0)
	var gotVal float64
	tv2, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Slider(c, zVal, func(c *ui.Ctx, parts control.SliderParts) {
			gotVal = parts.Value
			parts.Root.Size(ui.Px(100), ui.Px(24))
		}, control.SliderOpts{Min: 0, Max: 0, HasMax: true})
	}, uitest.TestViewOptions{Width: 140, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv2.Close()
	tv2.StepFrame(0)
	if gotVal != 0 {
		t.Fatalf("explicit Max=0 with HasMax=true defaulted away from 0: got %v", gotVal)
	}
}

func TestColorPickerUsesGPUGradientsLowItemCount(t *testing.T) {
	t.Parallel()
	col := ui.NewState(ui.RGBA(0.9, 0.2, 0.1, 1))
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.ColorPicker(c, col, func(c *ui.Ctx, parts control.ColorPickerParts) {
			ui.Col(c).Size(ui.Px(220), ui.Px(220)).Gap(8).Body(func() {
				parts.SVPlane().Size(ui.Px(200), ui.Px(160))
				parts.HueBar().Size(ui.Px(200), ui.Px(18))
			})
		}, control.ColorPickerOpts{ShowAlpha: false})
	}, uitest.TestViewOptions{Width: 240, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	ws := uibridge.Surface(tv.View()).WorkScene()
	var gradCount, activeCount int
	for _, it := range ws.Items {
		if it.Geom[2] <= 0 || it.Geom[3] <= 0 {
			continue
		}
		activeCount++
		if k, _, _ := scene.UnpackItemKind(it.Kind); k == scene.KindGradient {
			gradCount++
		}
	}
	if gradCount != 3 {
		t.Fatalf("expected 3 KindGradient primitives (2 SV + 1 Hue), got %d", gradCount)
	}
	if activeCount > 12 {
		t.Fatalf("expected low active primitive count <= 12, got %d", activeCount)
	}
}
