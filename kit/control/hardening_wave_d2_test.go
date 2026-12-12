package control_test

import (
	"testing"

	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestWaveD2_ColorPickerUsesGPUGradientsLowItemCount(t *testing.T) {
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
		t.Fatalf("expected low active primitive count <= 12 (vs old 650+ rects), got %d", activeCount)
	}
}
