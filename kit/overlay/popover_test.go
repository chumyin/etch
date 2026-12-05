package overlay_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestPopoverTriggerToggleScopeIsolationAndAccess(t *testing.T) {
	t.Parallel()
	open := ui.NewState(false)
	rootBuilds := 0
	var reasons []focus.DismissReason
	var trigKey ui.NodeKey
	spec := motion.TransitionSpec{Duration: 80 * time.Millisecond}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.Popover(c.KeyStr("pop"), open,
				func(c *ui.Ctx, h ui.Handle, isOpen bool) {
					trigKey = h.Key()
					h.Pos(20, 20).Size(ui.Px(100), ui.Px(30)).Body(func() {
						label := "Closed"
						if isOpen {
							label = "Open"
						}
						ui.Text(c, label, text.Style{Size: 13})
					})
				},
				func(c *ui.Ctx, p overlay.PopoverContent) {
					p.Handle.Size(ui.Px(140), ui.Px(60)).Opacity(p.Presence.Progress).Body(func() {
						ui.Box(c.KeyStr("closeBtn")).Size(ui.Px(60), ui.Px(24)).Focusable().OnClick(func(*ui.InputEvent) {
							p.Close()
						})
					})
				},
				overlay.PopoverOpts{
					Label:      "Options",
					Transition: spec,
					OnDismiss: func(r focus.DismissReason) {
						reasons = append(reasons, r)
					},
				},
			)
		})
	}, uitest.TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if rootBuilds != 1 {
		t.Fatalf("initial rootBuilds = %d, want 1", rootBuilds)
	}

	// Verify initial trigger accessibility: HasPopup=PopupDialog, not Expanded, no Controls.
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		var trigNode *input.AccessNode
		for i := range tree.Nodes {
			if tree.Nodes[i].HasPopup == input.PopupDialog {
				trigNode = &tree.Nodes[i]
				break
			}
		}
		if trigNode == nil {
			t.Fatal("expected trigger AccessNode with HasPopup=PopupDialog")
		}
		if trigNode.States&input.AccessExpanded != 0 {
			t.Fatal("expected trigger not expanded initially")
		}
		if len(trigNode.Controls) != 0 {
			t.Fatalf("expected empty Controls when closed, got %v", trigNode.Controls)
		}
	}

	// Click trigger to open.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 35})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 35, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 35})
	tv.Settle(60)
	if !open.Peek() {
		t.Fatal("expected trigger click to open Popover")
	}
	if rootBuilds != 1 {
		t.Fatalf("toggling Popover rebuilt root scope: rootBuilds=%d, want 1", rootBuilds)
	}

	// Verify AccessExpanded + Controls pointing to RoleDialog portal.
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		var trigNode, popNode *input.AccessNode
		for i := range tree.Nodes {
			if tree.Nodes[i].HasPopup == input.PopupDialog {
				trigNode = &tree.Nodes[i]
			}
			if tree.Nodes[i].Role == input.RoleDialog {
				popNode = &tree.Nodes[i]
			}
		}
		if trigNode == nil || popNode == nil {
			t.Fatalf("expected trigger and dialog access nodes, got trig=%v pop=%v", trigNode, popNode)
		}
		if trigNode.States&input.AccessExpanded == 0 {
			t.Fatal("expected trigger AccessExpanded when open")
		}
		if len(trigNode.Controls) != 1 || trigNode.Controls[0] != popNode.ID {
			t.Fatalf("Controls=%v, want [%d]", trigNode.Controls, popNode.ID)
		}
	}

	// Clicking trigger while non-modal Popover is open must toggle closed (not re-open!).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 35, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 35})
	tv.Settle(60)
	if open.Peek() {
		t.Fatal("clicking trigger while open should close Popover without immediately re-opening")
	}
	if tv.Harness.Surface.Scene().Layers().LiveCount() != 1 || tv.Harness.Surface.Motion().ActiveCount() != 0 {
		t.Fatalf("expected settled close with 1 layer & 0 tracks, got layers=%d mot=%d",
			tv.Harness.Surface.Scene().Layers().LiveCount(), tv.Harness.Surface.Motion().ActiveCount())
	}

	// Open via keyboard Enter on trigger, then close via Escape.
	tv.View.Focus(trigKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.Settle(60)
	if !open.Peek() {
		t.Fatal("expected Enter on trigger to open Popover")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	tv.Settle(60)
	if open.Peek() {
		t.Fatal("expected Escape to dismiss Popover")
	}
	if len(reasons) == 0 || reasons[len(reasons)-1] != focus.DismissEscape {
		t.Fatalf("reasons=%v, expected last DismissEscape", reasons)
	}

	// Open and dismiss via outside click.
	open.Set(true)
	tv.Settle(60)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 280, Y: 220})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 280, Y: 220, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 280, Y: 220})
	tv.Settle(60)
	if open.Peek() {
		t.Fatal("expected outside click to dismiss Popover")
	}
	if len(reasons) == 0 || reasons[len(reasons)-1] != focus.DismissOutside {
		t.Fatalf("reasons=%v, expected last DismissOutside", reasons)
	}
}

func TestPopoverAnchorFlipAndModalFocusTrap(t *testing.T) {
	t.Parallel()
	open := ui.NewState(true)
	bgClicks := 0
	var b1, b2 ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Box(c.KeyStr("bg")).Pos(10, 10).Size(ui.Px(60), ui.Px(25)).OnClick(func(*ui.InputEvent) {
				bgClicks++
			})
			overlay.Popover(c.KeyStr("flipPop"), open,
				func(c *ui.Ctx, h ui.Handle, _ bool) {
					// Place trigger near bottom edge so AnchorBottom flips to AnchorTop.
					h.Pos(100, 195).Size(ui.Px(80), ui.Px(25))
				},
				func(c *ui.Ctx, p overlay.PopoverContent) {
					p.Handle.Size(ui.Px(120), ui.Px(60)).Body(func() {
						b1 = c.KeyStrID("b1")
						b2 = c.KeyStrID("b2")
						ui.Box(c.KeyStr("b1")).Size(ui.Px(50), ui.Px(20)).Focusable()
						ui.Box(c.KeyStr("b2")).Size(ui.Px(50), ui.Px(20)).Focusable()
					})
				},
				overlay.PopoverOpts{
					Modal:     true,
					FocusTrap: true,
					Label:     "Flipped",
				},
			)
		})
	}, uitest.TestViewOptions{Width: 300, Height: 230, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Verify popover flipped above trigger (Y < 195).
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		var popBounds *input.AccessNode
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleDialog {
				popBounds = &tree.Nodes[i]
				break
			}
		}
		if popBounds == nil {
			t.Fatal("expected RoleDialog node")
		}
		if popBounds.Bounds.Y+popBounds.Bounds.H > 195 {
			t.Fatalf("expected popover to flip above trigger (y=195), got bounds=%+v", popBounds.Bounds)
		}
	}

	// FocusTrap keeps Tab cycling b1 <-> b2.
	tv.View.Focus(b1)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if !tv.View.IsFocused(b2) {
		t.Fatal("expected Tab to move to b2")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if !tv.View.IsFocused(b1) {
		t.Fatal("expected Tab to wrap back to b1 inside FocusTrap")
	}

	// Modal outside click dismisses without clicking bg button.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() || bgClicks != 0 {
		t.Fatalf("open=%v bgClicks=%d, want open=false bgClicks=0", open.Peek(), bgClicks)
	}
}

func TestPopoverStationaryRepeatedToggleWithFrameBetweenDownAndUp(t *testing.T) {
	t.Parallel()
	open := ui.NewState(false)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(300), ui.Px(200)).Body(func() {
			overlay.Popover(c.KeyStr("pop"), open,
				func(c *ui.Ctx, h ui.Handle, isOpen bool) {
					h.Pos(10, 10).Size(ui.Px(90), ui.Px(30)).Bg(ui.Hex(0x16a34a))
				},
				func(c *ui.Ctx, p overlay.PopoverContent) {
					p.Handle.Size(ui.Px(140), ui.Px(70)).Bg(ui.Hex(0xffffff))
				},
			)
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	clickHold := func(x, y float64, clicks int) {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: 0, Buttons: 1, Clicks: clicks})
		tv.StepFrame(16 * time.Millisecond)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: 0, Buttons: 0, Clicks: clicks})
		tv.StepFrame(16 * time.Millisecond)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 22})
	tv.StepFrame(16 * time.Millisecond)
	for i := range 6 {
		want := (i % 2) == 0
		clickHold(40, 22, (i%2)+1)
		if open.Peek() != want {
			t.Fatalf("Popover stationary click %d: open=%v, want %v", i+1, open.Peek(), want)
		}
	}

	// Press down on open trigger, drag off, release outside -> next click on trigger opens immediately.
	clickHold(40, 22, 1)
	if !open.Peek() {
		t.Fatal("expected Popover open before drag-off check")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 22, Button: 0, Buttons: 1, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 250, Y: 180, Button: 0, Buttons: 1})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 250, Y: 180, Button: 0, Buttons: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected Popover closed after drag-off")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 22})
	tv.StepFrame(16 * time.Millisecond)
	clickHold(40, 22, 1)
	if !open.Peek() {
		t.Fatal("expected Popover to open on next click after drag-off release")
	}
}
