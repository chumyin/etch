package kit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestPopoverPresenceAndDismiss(t *testing.T) {
	open := ui.NewState(false)
	spec := motion.TransitionSpec{Duration: 100 * time.Millisecond}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			anc := ui.Box(c.KeyStr("anchor")).Pos(20, 20).Size(ui.Px(80), ui.Px(30))
			kit.Popover(c, open, func(c *ui.Ctx, portal ui.Handle, st ui.PresenceState) {
				portal.Size(ui.Px(120), ui.Px(60)).Opacity(st.Progress).Bg(ui.Hex(0xFFFFFF))
			}, kit.PopoverOpts{
				AnchorKey: anc.Key(),
				Anchor:    ui.AnchorOpts{Side: ui.AnchorBottom},
				Presence:  &spec,
				Label:     "Details",
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if layers := tv.Harness.Surface.Scene().Layers().LiveCount(); layers != 1 {
		t.Fatalf("initial layers = %d, want 1", layers)
	}

	open.Set(true)
	tv.Settle(120)
	if !open.Peek() {
		t.Fatal("expected Popover open")
	}

	// Escape dismisses Popover cleanly and settles exit Presence back to 1 root layer.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	tv.Settle(120)
	if open.Peek() {
		t.Fatal("expected Escape to dismiss Popover")
	}
	if layers := tv.Harness.Surface.Scene().Layers().LiveCount(); layers != 1 || tv.Harness.Surface.Motion().ActiveCount() != 0 {
		t.Fatalf("after Popover close expected 1 layer / 0 tracks, got layers=%d mot=%d",
			layers, tv.Harness.Surface.Motion().ActiveCount())
	}
}

func TestMenuKeyboardNavSelectAndClose(t *testing.T) {
	open := ui.NewState(false)
	items := []string{"CSV", "JSON", "PDF"}
	picked := -1
	var itemKeys [3]ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			kit.Menu(c, open, items, func(c *ui.Ctx, item ui.Handle, val string, hi bool) {
				for i, s := range items {
					if s == val {
						itemKeys[i] = item.Key()
					}
				}
				bg := ui.Hex(0xFFFFFF)
				if hi {
					bg = ui.Hex(0xE0E7FF)
				}
				item.Size(ui.Fill, ui.Px(30)).Bg(bg).Body(func() {
					ui.Text(c, val, text.Style{Size: 13})
				})
			}, kit.MenuOpts{
				Label:    "Export menu",
				OnSelect: func(i int) { picked = i },
				Surface: func(p ui.Handle) {
					p.InsetTop(40).InsetLeft(40).Size(ui.Px(140), ui.Hug).Bg(ui.Hex(0xFFFFFF))
				},
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	open.Set(true)
	tv.StepFrame(16 * time.Millisecond)

	// Verify RoleMenu + RoleMenuItem nodes exist.
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		menus, menuItems := 0, 0
		for _, n := range tree.Nodes {
			if n.Role == input.RoleMenu {
				menus++
			}
			if n.Role == input.RoleMenuItem {
				menuItems++
			}
		}
		if menus != 1 || menuItems != 3 {
			t.Fatalf("expected 1 RoleMenu + 3 RoleMenuItem, got menus=%d items=%d", menus, menuItems)
		}
	}

	// Focus item 0 ("CSV"), press ArrowDown once -> focus+highlight moves to 1 ("JSON"), Enter selects 1 and closes.
	tv.View.Focus(itemKeys[0])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if picked != 1 || open.Peek() {
		t.Fatalf("picked=%d open=%v, want picked=1 open=false", picked, open.Peek())
	}

	// Re-open and click index 2 ("PDF") at y=40+60..90.
	open.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 80, Y: 115})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 80, Y: 115, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 80, Y: 115})
	tv.StepFrame(16 * time.Millisecond)
	if picked != 2 || open.Peek() {
		t.Fatalf("after click picked=%d open=%v, want picked=2 open=false", picked, open.Peek())
	}
}

func TestDialogModalFocusTrapAndDismiss(t *testing.T) {
	open := ui.NewState(false)
	outsideClicks := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			kit.Button(c.KeyStr("outside"), func() { outsideClicks++ }).
				Size(ui.Px(80), ui.Px(30))
			kit.Dialog(c, open, func(c *ui.Ctx, portal ui.Handle, _ ui.PresenceState) {
				portal.InsetTop(50).InsetLeft(50).Size(ui.Px(180), ui.Px(100)).Bg(ui.Hex(0xFFFFFF)).Body(func() {
					ui.Text(c, "Confirm", text.Style{Size: 14})
				})
			}, kit.DialogOpts{Label: "Confirm dialog"})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	open.Set(true)
	tv.StepFrame(16 * time.Millisecond)

	// Clicking outside dialog dismisses dialog without activating underlying outside button.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 10, Y: 10})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 10, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 10, Y: 10})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected modal Dialog outside click to dismiss Dialog")
	}
	if outsideClicks != 0 {
		t.Fatalf("modal barrier leaked outside click: outsideClicks=%d", outsideClicks)
	}
	if layers := tv.Harness.Surface.Scene().Layers().LiveCount(); layers != 1 {
		t.Fatalf("after Dialog close expected 1 root layer, got %d", layers)
	}
}
