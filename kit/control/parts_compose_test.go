package control_test

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

// These regression tests pin the Parts composition contract: a caller may call
// parts.Root.Body(...) from inside the render callback (to style internal parts
// in place and/or append its own children) without the control's internal
// parts (Track, Thumb, SVPlane, Canvas, ...) being detached, freed, or unwired.

func click(tv *uitest.TestView, x, y float64) {
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: y})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
}

func TestSliderRootBodyPreservesTrackThumbAndAppendsCaller(t *testing.T) {
	t.Parallel()
	val := ui.NewState(25.0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Slider(c, val, func(c *ui.Ctx, parts control.SliderParts) {
			parts.Root.Size(ui.Px(200), ui.Px(24)).Pos(20, 20).Body(func() {
				parts.Track.Size(ui.Px(200), ui.Px(6)).Pos(0, 9).Body(func() {
					ui.Box(c).TestID("slider-fill").W(ui.Pct(parts.Fraction)).H(ui.Fill)
				})
				parts.Thumb.Size(ui.Px(16), ui.Px(16)).Pos(parts.Fraction*184, 4)
				ui.Box(c).TestID("slider-extra").Size(ui.Px(8), ui.Px(8)).Pos(0, 0)
			})
		}, control.SliderOpts{Min: 0, Max: 100, Step: 5, Label: "Volume", TestID: "slider-thumb"})
	}, uitest.TestViewOptions{Width: 260, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	check := func(stage string) {
		t.Helper()
		for _, id := range []string{"slider-thumb", "slider-extra", "slider-fill"} {
			if _, ok := tv.FindByTestID(id); !ok {
				t.Fatalf("%s: %q missing from tree (internal part or caller child wiped)", stage, id)
			}
		}
		if n, ok := tv.FindByRole(input.RoleSlider, "Volume"); !ok || n.TestID != "slider-thumb" {
			t.Fatalf("%s: thumb RoleSlider access node missing: %+v ok=%v", stage, n, ok)
		}
	}
	check("initial")

	// Track is still wired for pointer interaction: X=120 is 50% of the 200px track at X=20.
	click(tv, 120, 32)
	if val.Peek() != 50 {
		t.Fatalf("track click after Root.Body: val=%.1f, want 50", val.Peek())
	}
	check("after click")

	// External state change rebuilds; parts survive the second build too.
	val.Set(10)
	tv.StepFrame(16 * time.Millisecond)
	check("after external rebuild")
	click(tv, 160, 32)
	if val.Peek() != 70 {
		t.Fatalf("track click after rebuild: val=%.1f, want 70", val.Peek())
	}
}

func TestRangeSliderRootBodyPreservesTrackAndBothThumbs(t *testing.T) {
	t.Parallel()
	low := ui.NewState(20.0)
	high := ui.NewState(80.0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.RangeSlider(c, low, high, func(c *ui.Ctx, parts control.RangeSliderParts) {
			parts.Root.Size(ui.Px(200), ui.Px(24)).Pos(20, 20).Body(func() {
				parts.Track.Size(ui.Px(200), ui.Px(6)).Pos(0, 9)
				parts.LowThumb.Size(ui.Px(16), ui.Px(16)).Pos(parts.LowFraction*184, 4)
				parts.HighThumb.Size(ui.Px(16), ui.Px(16)).Pos(parts.HighFraction*184, 4)
				ui.Box(c).TestID("range-extra").Size(ui.Px(8), ui.Px(8)).Pos(0, 0)
			})
		}, control.RangeSliderOpts{Min: 0, Max: 100, Step: 5, Label: "Range"})
	}, uitest.TestViewOptions{Width: 260, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	if _, ok := tv.FindByTestID("range-extra"); !ok {
		t.Fatal("caller-appended child missing")
	}
	for _, lbl := range []string{"Range minimum", "Range maximum"} {
		if _, ok := tv.FindByRole(input.RoleSlider, lbl); !ok {
			t.Fatalf("thumb %q missing after Root.Body", lbl)
		}
	}
	// Click near the low end of the track (X=40 -> 10%): nearest thumb is the low one.
	click(tv, 40, 32)
	if low.Peek() != 10 || high.Peek() != 80 {
		t.Fatalf("track click after Root.Body: low=%.1f high=%.1f, want 10/80", low.Peek(), high.Peek())
	}
}

func TestColorPickerRootBodyPreservesInternalPartsAndAppendsCaller(t *testing.T) {
	t.Parallel()
	col := ui.NewState(ui.Hex(0xFF0000))
	var last control.ColorPickerParts

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.ColorPicker(c, col, func(c *ui.Ctx, parts control.ColorPickerParts) {
			last = parts
			parts.Root.Gap(8).Pos(10, 10).Body(func() {
				parts.SVPlane.Size(ui.Px(200), ui.Px(100))
				parts.HueBar.Size(ui.Px(200), ui.Px(20))
				parts.AlphaBar.Size(ui.Px(200), ui.Px(20))
				ui.Box(c).TestID("picker-extra").Size(ui.Px(200), ui.Px(10))
			})
		}, control.ColorPickerOpts{ShowAlpha: true, Label: "Accent", TestID: "picker"})
	}, uitest.TestViewOptions{Width: 240, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	if _, ok := tv.FindByTestID("picker-extra"); !ok {
		t.Fatal("caller-appended child missing")
	}
	for _, lbl := range []string{"Accent saturation and brightness", "Accent hue", "Accent alpha"} {
		found := false
		for _, n := range tv.AccessTree().Nodes {
			if n.Label == lbl {
				found = true
			}
		}
		if !found {
			t.Fatalf("internal part %q missing after Root.Body", lbl)
		}
	}
	// SVPlane at (10..210, 10..110): center click -> Sat=0.5 Val=0.5.
	click(tv, 110, 60)
	if math.Abs(float64(last.Sat-0.5)) > 1e-3 || math.Abs(float64(last.Val-0.5)) > 1e-3 {
		t.Fatalf("SVPlane click after Root.Body: Sat=%.3f Val=%.3f, want 0.5/0.5", last.Sat, last.Val)
	}
}

func TestTimelineChartRootBodyPreservesCanvasAndAppendsCaller(t *testing.T) {
	t.Parallel()
	samples := make([]control.BarSample, 40)
	for i := range samples {
		samples[i] = control.BarSample{Segments: []control.BarSegment{{Value: float32(i%7 + 1), Color: ui.Hex(0x38BDF8)}}}
	}
	selected := -1

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.TimelineChart(c, samples, nil, func(c *ui.Ctx, parts control.TimelineChartParts) {
			parts.Root.Size(ui.Px(400), ui.Px(120)).Pos(0, 0).Body(func() {
				parts.Canvas.Fill()
				ui.Box(c).TestID("timeline-extra").Size(ui.Px(4), ui.Px(4)).Pos(0, 0)
			})
		}, control.TimelineChartOpts{
			Label:    "Frames",
			TestID:   "timeline-canvas",
			OnSelect: func(idx int) { selected = idx },
		})
	}, uitest.TestViewOptions{Width: 420, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	if _, ok := tv.FindByTestID("timeline-extra"); !ok {
		t.Fatal("caller-appended child missing")
	}
	if _, ok := tv.FindByTestID("timeline-canvas"); !ok {
		t.Fatal("internal canvas missing after Root.Body")
	}
	click(tv, 200, 60)
	if selected < 0 {
		t.Fatalf("canvas click after Root.Body did not select a sample (selected=%d)", selected)
	}
}

// TestTimelineChartRulerLabelsRasterizeThroughCanvasText verifies ruler tick labels are
// drawn through ui.Canvas.DrawText (real atlas UVs from the shared text system) rather
// than hand-built zero-UV glyph metrics, which rendered as blank/garbled quads.
func TestTimelineChartRulerLabelsRasterizeThroughCanvasText(t *testing.T) {
	t.Parallel()
	samples := make([]control.BarSample, 40)
	for i := range samples {
		samples[i] = control.BarSample{Segments: []control.BarSegment{{Value: 1, Color: ui.Hex(0x000000)}}}
	}
	black := ui.RGBA(0, 0, 0, 1)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.TimelineChart(c, samples, nil, func(c *ui.Ctx, parts control.TimelineChartParts) {
			parts.Root.Size(ui.Px(400), ui.Px(120)).Pos(0, 0)
		}, control.TimelineChartOpts{
			ShowRuler: true,
			RulerBg:   black,
			TextColor: ui.RGBA(1, 1, 1, 1),
			Label:     "Frames",
		})
	}, uitest.TestViewOptions{Width: 400, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	w, _, pix := tv.Readback()
	bright := 0
	// Ruler occupies the top band; sample generously but above the chart area.
	for y := 0; y < 14; y++ {
		for x := 0; x < 400; x++ {
			off := (y*w + x) * 4
			if pix[off] > 160 && pix[off+1] > 160 && pix[off+2] > 160 {
				bright++
			}
		}
	}
	if bright < 12 {
		t.Fatalf("ruler labels painted only %d bright pixels; glyphs were not rasterized", bright)
	}
}
