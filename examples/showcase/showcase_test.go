package showcase

import (
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestShowcaseEndToEndAllPagesAndControls(t *testing.T) {
	m := NewModel()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   640,
		Height:  480,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Step through initial frame build & transition settle.
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}
	w, h, pix := tv.Readback()
	if w != 640 || h != 480 || len(pix) != 640*480*4 {
		t.Fatalf("unexpected showcase Readback %dx%d len=%d", w, h, len(pix))
	}
	nonZero := false
	for i := 0; i < len(pix); i += 4 {
		if pix[i] != 0 || pix[i+1] != 0 || pix[i+2] != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("showcase rendered blank black framebuffer")
	}

	// Switch through Tabs + open Popover + scroll Virtual Viewport.
	m.ActiveTab.Set(TabList)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 200, Y: 200, DY: -240, Precise: true, ScrollPhase: input.ScrollPhaseChanged})
	tv.StepFrame(16 * time.Millisecond)

	m.ActiveTab.Set(TabVector)
	tv.StepFrame(16 * time.Millisecond)
	m.PopOpen.Set(true)
	tv.StepFrame(16 * time.Millisecond)

	arena := tv.View.Dev().ArenaStats()
	if arena.LiveNodes == 0 {
		t.Fatal("expected non-zero live nodes in showcase Dev ArenaStats")
	}
	if devSnap := tv.View.Dev().TreeSnapshot(); len(devSnap) == 0 {
		t.Fatal("expected populated DevView.TreeSnapshot for showcase")
	}
}
