package enginetest_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestNoopBackendLayoutAndLazyReadback(t *testing.T) {
	t.Parallel()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().Bg(ui.Hex(0x112233)).Body(func() {
			ui.Box(c).TestID("card").Pos(12, 16).Size(ui.Px(40), ui.Px(24)).Bg(ui.FromPaint(paint.RGBA8(200, 40, 20, 255)))
		})
	}, uitest.TestViewOptions{Width: 100, Height: 80, Scale: 1, Backend: "noop"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	card := tv.MustFindByTestID(t, "card")
	if card.Bounds.X != 12 || card.Bounds.Y != 16 || card.Bounds.W != 40 || card.Bounds.H != 24 {
		t.Fatalf("unexpected card bounds: %+v", card.Bounds)
	}

	w, h, rgba := tv.Readback()
	if w != 100 || h != 80 || len(rgba) != 100*80*4 {
		t.Fatalf("unexpected readback dimensions w=%d h=%d len=%d", w, h, len(rgba))
	}
	off := (20*100 + 20) * 4
	if rgba[off] != 200 || rgba[off+1] != 40 || rgba[off+2] != 20 || rgba[off+3] != 255 {
		t.Fatalf("card pixel at (20,20) = %v, want [200 40 20 255]", rgba[off:off+4])
	}
	_ = enginetest.AvailableBackends
}
