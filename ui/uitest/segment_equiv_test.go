//go:build darwin

package uitest_test

import (
	"fmt"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestSegmentMetalPixelEquivalence(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping Metal offscreen pixel equivalence test under -short")
	}
	selected := ui.NewState(0)
	showMenu := ui.NewState(false)
	tab := ui.NewState(0)

	app := func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(640), ui.Px(480)).Bg(ui.Hex(0x0F172A)).PadAll(12).Gap(8).Body(func() {
			ui.Scope(c, func(c *ui.Ctx) {
				tCur := tab.Get(c)
				ui.Row(c).Size(ui.Fill, ui.Px(32)).Gap(8).Body(func() {
					for i := range 3 {
						idx := i
						bg := ui.Hex(0x1E293B)
						if idx == tCur {
							bg = ui.Hex(0x2563EB)
						}
						ui.Box(c).Size(ui.Px(88), ui.Px(28)).Radius(6).Bg(bg).Align(ui.AlignCenter, ui.AlignCenter).Body(func() {
							ui.Text(c, fmt.Sprintf("Tab %d", idx), text.Style{Size: 12}).Fg(ui.Hex(0xFFFFFF))
						})
					}
				})
			})
			ui.Col(c).Size(ui.Fill, ui.Px(200)).Clip(ui.ClipRect).Gap(4).Body(func() {
				for i := range 5 {
					idx := i
					ui.Scope(c, func(c *ui.Ctx) {
						bg := ui.Hex(0x1E293B)
						if selected.Get(c) == idx {
							bg = ui.Hex(0x334155)
						}
						ui.Row(c).Size(ui.Fill, ui.Px(26)).Radius(4).Bg(bg).PadXY(8, 0).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
							ui.Text(c, fmt.Sprintf("Item %d", idx), text.Style{Size: 12}).Fg(ui.Hex(0xE2E8F0))
						})
					})
				}
			})
			ui.Scope(c, func(c *ui.Ctx) {
				if showMenu.Get(c) {
					ui.Portal(c, ui.PortalOpts{ZOrder: 50}).Pos(420, 44).Size(ui.Px(160), ui.Px(84)).Radius(8).Bg(ui.Hex(0x1E293B)).Shadow(ui.Shadow{Blur: 12, Color: ui.RGBA(0, 0, 0, 0.4)}).Clip(ui.ClipRect).Body(func() {
						ui.Col(c).Size(ui.Fill, ui.Fill).PadAll(8).Gap(6).Body(func() {
							ui.Text(c, "Export CSV", text.Style{Size: 12}).Fg(ui.Hex(0xF8FAFC))
							ui.Text(c, "Export PDF", text.Style{Size: 12}).Fg(ui.Hex(0xF8FAFC))
						})
					})
				}
			})
		})
	}

	tvInc, err := uitest.NewTestView(app, uitest.TestViewOptions{Width: 640, Height: 480, Scale: 1, Backend: "metal", DisableTasks: true})
	if err != nil {
		t.Fatalf("NewTestView inc: %v", err)
	}
	defer tvInc.Close()
	tvInc.Settle()

	checkEquiv := func(name string, maxFrac float64) {
		t.Helper()
		drs := uibridge.Surface(tvInc.View()).WorkScene().DirtyRects
		if len(drs) == 0 {
			t.Fatalf("%s: expected partial DirtyRects, got 0 (full redraw)", name)
		}
		var u geom.RectF
		for _, r := range drs {
			if u.W == 0 {
				u = r
			} else {
				u = geom.RectF{
					X: min(u.X, r.X), Y: min(u.Y, r.Y),
					W: max(u.X+u.W, r.X+r.W) - min(u.X, r.X),
					H: max(u.Y+u.H, r.Y+r.H) - min(u.Y, r.Y),
				}
			}
		}
		if frac := (u.W * u.H) / (640.0 * 480.0); frac > maxFrac {
			t.Fatalf("%s: partial dirty area frac=%.3f > %.3f (%+v)", name, frac, maxFrac, u)
		}
		got := tvInc.Screenshot()
		tvRef, err := uitest.NewTestView(app, uitest.TestViewOptions{Width: 640, Height: 480, Scale: 1, Backend: "metal", DisableTasks: true})
		if err != nil {
			t.Fatalf("NewTestView ref: %v", err)
		}
		defer tvRef.Close()
		tvRef.Settle()
		want := tvRef.Screenshot()
		diffs, maxDelta, fx, fy := uitest.CompareGolden(got, want, uitest.GoldenOptions{})
		if diffs > 0 {
			t.Fatalf("%s: incremental Segment pixels differ from fresh rebuild: diffs=%d maxDelta=%d at (%d,%d)", name, diffs, maxDelta, fx, fy)
		}
	}

	selected.Set(2)
	tvInc.Settle()
	checkEquiv("select_row_2", 0.25)

	showMenu.Set(true)
	tvInc.Settle()
	checkEquiv("menu_open", 0.25)

	tab.Set(2)
	tvInc.Settle()
	checkEquiv("tab_2", 0.25)

	showMenu.Set(false)
	tvInc.Settle()
	checkEquiv("menu_close", 0.25)
}
