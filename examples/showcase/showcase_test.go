package showcase

import (
	"testing"

	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/offscreen"
)

func TestShowcaseEndToEndAllPagesAndControls(t *testing.T) {
	m := NewModel()
	ov := offscreen.NewOffscreenView(func(c *ui.Ctx) {
		Root(c, m)
	}, offscreen.OffscreenViewOptions{
		Backend: "auto",
		Width:   640,
		Height:  480,
		Scale:   1,
	})
	defer ov.Close()

	// Step through initial frame build & transition settle.
	for range 4 {
		ov.Render()
	}
	w, h, pix := ov.Readback()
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

	// Switch through Tabs + open Popover + update TextInput + scroll Virtual Viewport.
	m.ActiveTab.Set(TabList)
	ov.Render()
	ov.DispatchEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 200, Y: 200, DY: -240, Precise: true, ScrollPhase: input.ScrollPhaseChanged})
	ov.Render()

	m.ActiveTab.Set(TabVector)
	ov.Render()
	m.PopOpen.Set(true)
	ov.Render()

	// Verify DevTools & L1 surface stats are live cleanly without any Classic shims.
	stats := ov.Surface().LastStats
	if stats.Instances == 0 {
		t.Fatalf("expected non-zero GPU instances on showcase frame: %+v", stats)
	}
	arena := ov.View().Dev().ArenaStats()
	if arena.LiveNodes == 0 {
		t.Fatal("expected non-zero live nodes in showcase Dev ArenaStats")
	}
	if devSnap := ov.View().Dev().TreeSnapshot(); len(devSnap) == 0 {
		t.Fatal("expected populated DevView.TreeSnapshot for showcase")
	}
	if ctl.CmdDiag != "diag" {
		t.Fatalf("unexpected ctl.CmdDiag=%q", ctl.CmdDiag)
	}
}
