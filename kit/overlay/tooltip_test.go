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

func stepDuration(tv *uitest.TestView, d time.Duration) {
	rem := d
	for rem > 0 {
		dt := 16 * time.Millisecond
		if rem < dt {
			dt = rem
		}
		tv.StepFrame(dt)
		rem -= dt
	}
}

func countTooltipNodes(tree *input.AccessTree) int {
	if tree == nil {
		return 0
	}
	n := 0
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RoleTooltip {
			n++
		}
	}
	return n
}

func TestTooltipHoverDelayCancelCloseDelayAndKeyboard(t *testing.T) {
	t.Parallel()
	openDelay := 120 * time.Millisecond
	closeDelay := 80 * time.Millisecond
	bgClicks := 0
	var trigKey ui.NodeKey
	spec := motion.TransitionSpec{Duration: 60 * time.Millisecond}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.Tooltip(c.KeyStr("tip"),
				func(c *ui.Ctx, h ui.Handle) {
					trigKey = h.Key()
					h.Pos(20, 20).Size(ui.Px(80), ui.Px(28)).Body(func() {
						ui.Text(c, "Save", text.Style{Size: 13})
					})
				},
				func(c *ui.Ctx, st ui.PresenceState) {
					ui.Box(c).Size(ui.Px(100), ui.Px(28)).Opacity(st.Progress).Body(func() {
						ui.Text(c, "Save changes", text.Style{Size: 12})
					})
				},
				overlay.TooltipOpts{
					OpenDelay:  &openDelay,
					CloseDelay: closeDelay,
					Transition: spec,
					Label:      "Save changes",
				},
			)
			// Sibling button directly beneath where tooltip appears (y=54..82) to verify PassThrough.
			ui.Box(c.KeyStr("under")).Pos(20, 56).Size(ui.Px(80), ui.Px(24)).OnClick(func(*ui.InputEvent) {
				bgClicks++
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Hover trigger: must NOT open before OpenDelay elapses.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 30, Timestamp: 10 * time.Millisecond})
	stepDuration(tv, 64*time.Millisecond)
	tree, _ := tv.Harness.AccessTree()
	if countTooltipNodes(tree) != 0 {
		t.Fatal("tooltip opened before OpenDelay elapsed")
	}

	// Leave before OpenDelay completes -> timer cancels cleanly.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 250, Y: 180, Timestamp: 80 * time.Millisecond})
	stepDuration(tv, 120*time.Millisecond)
	tree, _ = tv.Harness.AccessTree()
	if countTooltipNodes(tree) != 0 || tv.Harness.Surface.Motion().ActiveCount() != 0 {
		t.Fatalf("cancelled tooltip opened or leaked tracks: count=%d mot=%d",
			countTooltipNodes(tree), tv.Harness.Surface.Motion().ActiveCount())
	}

	// Hover again and let OpenDelay complete -> tooltip opens with DescribedBy link.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 30, Timestamp: 200 * time.Millisecond})
	stepDuration(tv, 160*time.Millisecond)
	tv.Settle(30)
	tree, _ = tv.Harness.AccessTree()
	if countTooltipNodes(tree) != 1 {
		t.Fatalf("expected 1 RoleTooltip node after OpenDelay, got %d", countTooltipNodes(tree))
	}
	var tipID uint64
	var trigHasDesc bool
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RoleTooltip {
			tipID = tree.Nodes[i].ID
		}
	}
	for i := range tree.Nodes {
		if len(tree.Nodes[i].DescribedBy) == 1 && tree.Nodes[i].DescribedBy[0] == tipID {
			trigHasDesc = true
		}
	}
	if !trigHasDesc {
		t.Fatal("expected trigger DescribedBy to point to active RoleTooltip node")
	}

	// Tooltip portal is PassThrough: clicking directly over tooltip hits underlying sibling button.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 65, Timestamp: 400 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 65, Timestamp: 410 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 65, Timestamp: 420 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if bgClicks != 1 {
		t.Fatalf("tooltip blocked PassThrough click underneath: bgClicks=%d", bgClicks)
	}

	// Let CloseDelay + exit Presence settle -> tooltip unmounts cleanly.
	stepDuration(tv, 200*time.Millisecond)
	tv.Settle(30)
	tree, _ = tv.Harness.AccessTree()
	if countTooltipNodes(tree) != 0 {
		t.Fatalf("expected tooltip closed after CloseDelay, got %d", countTooltipNodes(tree))
	}

	// Keyboard Focus opens immediately; Escape closes; Focus + PointerDown closes.
	tv.View.Focus(trigKey)
	tv.Settle(30)
	tree, _ = tv.Harness.AccessTree()
	if countTooltipNodes(tree) != 1 {
		t.Fatalf("expected Focus to open tooltip immediately, got %d", countTooltipNodes(tree))
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape, Timestamp: 700 * time.Millisecond})
	tv.Settle(30)
	tree, _ = tv.Harness.AccessTree()
	if countTooltipNodes(tree) != 0 {
		t.Fatalf("expected Escape to close tooltip, got %d", countTooltipNodes(tree))
	}

	// Re-focus (blur first so Focus fires OnFocus again), then PointerDown on trigger closes it.
	tv.View.Blur()
	tv.StepFrame(16 * time.Millisecond)
	tv.View.Focus(trigKey)
	tv.Settle(30)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 30, Timestamp: 800 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 30, Timestamp: 810 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 30, Timestamp: 820 * time.Millisecond})
	tv.Settle(30)
	tree, _ = tv.Harness.AccessTree()
	if countTooltipNodes(tree) != 0 {
		t.Fatalf("expected PointerDown on trigger to close tooltip, got %d", countTooltipNodes(tree))
	}
}

func TestTooltipGroupWarmupCooldownAndDisabled(t *testing.T) {
	t.Parallel()
	disabled := ui.NewState(false)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.ProvideTooltipGroup(c, focus.HoverDelayOpts{
				OpenDelay: 160 * time.Millisecond,
				SkipDelay: 200 * time.Millisecond,
			}, func() {
				overlay.Tooltip(c.KeyStr("t1"),
					func(c *ui.Ctx, h ui.Handle) { h.Pos(10, 10).Size(ui.Px(60), ui.Px(25)) },
					func(c *ui.Ctx, _ ui.PresenceState) { ui.Box(c).Size(ui.Px(60), ui.Px(20)) },
					overlay.TooltipOpts{Label: "First", Disabled: disabled.Get(c)},
				)
				overlay.Tooltip(c.KeyStr("t2"),
					func(c *ui.Ctx, h ui.Handle) { h.Pos(100, 10).Size(ui.Px(60), ui.Px(25)) },
					func(c *ui.Ctx, _ ui.PresenceState) { ui.Box(c).Size(ui.Px(60), ui.Px(20)) },
					overlay.TooltipOpts{Label: "Second"},
				)
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Hover t1 -> waits full 160ms OpenDelay.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20, Timestamp: 50 * time.Millisecond})
	stepDuration(tv, 80*time.Millisecond)
	if tree, _ := tv.Harness.AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatal("t1 opened before OpenDelay")
	}
	stepDuration(tv, 120*time.Millisecond)
	if tree, _ := tv.Harness.AccessTree(); countTooltipNodes(tree) != 1 {
		t.Fatalf("expected t1 open after OpenDelay, got %d", countTooltipNodes(tree))
	}

	// Move directly to t2 while warm -> opens immediately with 0 delay and replaces t1!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 120, Y: 20, Timestamp: 250 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness.AccessTree(); countTooltipNodes(tree) != 1 {
		t.Fatalf("expected instant handoff to t2 (sole tooltip), got %d", countTooltipNodes(tree))
	} else {
		foundSecond := false
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleTooltip && tree.Nodes[i].Label == "Second" {
				foundSecond = true
			}
		}
		if !foundSecond {
			t.Fatal("expected Second tooltip to be active after handoff")
		}
	}

	// Leave t2, wait beyond SkipDelay (200ms) -> hovering t1 must wait full OpenDelay again!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 250, Y: 120, Timestamp: 300 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20, Timestamp: 600 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness.AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatal("after SkipDelay expired, t1 should not open immediately")
	}

	// Let t1 open, then flip Disabled=true -> closes immediately.
	stepDuration(tv, 200*time.Millisecond)
	if tree, _ := tv.Harness.AccessTree(); countTooltipNodes(tree) != 1 {
		t.Fatalf("expected t1 open, got %d", countTooltipNodes(tree))
	}
	disabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness.AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatalf("expected Disabled=true to close t1 immediately, got %d", countTooltipNodes(tree))
	}
}
