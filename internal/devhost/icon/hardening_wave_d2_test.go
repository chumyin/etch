package icon_test

import (
	"testing"

	"github.com/ekesti/etch/internal/devhost/icon"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestWaveD2_IconSharedCurveInterningAndStrokeCache(t *testing.T) {
	t.Parallel()
	def := icon.StrokeDef("star", 24, 2, "M12 2 L15 9 L22 9 L16 14 L18 21 L12 17 L6 21 L8 14 L2 9 L9 9 Z")
	rev := ui.NewState(0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = rev.Get(c)
		ui.Col(c).Size(ui.Px(400), ui.Px(400)).Body(func() {
			for i := range 50 {
				ui.Key(c, i, func() {
					icon.Icon(c, def, icon.IconOpts{Size: 16, StrokeWidth: 2.5})
				})
			}
		})
	}, uitest.TestViewOptions{Width: 400, Height: 400, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	ws := uibridge.Surface(tv.View()).WorkScene()
	if got := len(ws.CurveShapes); got != 2 {
		t.Fatalf("expected 50 identical icons to intern into 1 shared CurveShapeGPU (+ sentinel 0 = len 2), got %d", got)
	}
	// Trigger a second emit with same custom StrokeWidth and confirm shape count stays deduplicated.
	rev.Set(1)
	tv.StepFrame(0)
	if got := len(uibridge.Surface(tv.View()).WorkScene().CurveShapes); got != 2 {
		t.Fatalf("expected stable shared CurveShapes len 2 after re-emit, got %d", got)
	}
}
