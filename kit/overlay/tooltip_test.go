package overlay_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/overlay"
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

func countTooltipNodes(tree *uitest.AccessTree) int {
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

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.Tooltip(c,
				func(c *ui.Ctx, h ui.Handle) {
					trigKey = h.Key()
					h.Pos(20, 20).Size(ui.Px(80), ui.Px(28)).Body(func() {
						ui.Text(c, "Save", text.Style{Size: 13})
					})
				},
				func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) {
					h.Size(ui.Px(100), ui.Px(28)).Body(func() {
						ui.Text(c, "Save changes", text.Style{Size: 12})
					})
				},
				overlay.TooltipOpts{
					OpenDelay:  openDelay,
					CloseDelay: closeDelay,
					Label:      "Save changes",
				},
			)
			// Sibling button directly beneath where tooltip appears (y=54..82) to verify PassThrough.
			ui.Box(c).Pos(20, 56).Size(ui.Px(80), ui.Px(24)).OnClick(func(*ui.InputEvent) {
				bgClicks++
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	// Hover trigger: must NOT open before OpenDelay elapses.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 30, Timestamp: 10 * time.Millisecond})
	stepDuration(tv, 64*time.Millisecond)
	tree, _ := tv.Harness().AccessTree()
	if countTooltipNodes(tree) != 0 {
		t.Fatal("tooltip opened before OpenDelay elapsed")
	}

	// Leave before OpenDelay completes -> timer cancels cleanly.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 250, Y: 180, Timestamp: 80 * time.Millisecond})
	stepDuration(tv, 120*time.Millisecond)
	tree, _ = tv.Harness().AccessTree()

	// Hover again and let OpenDelay complete -> tooltip opens with DescribedBy link.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 30, Timestamp: 200 * time.Millisecond})
	stepDuration(tv, 160*time.Millisecond)
	tv.Settle(30)
	tree, _ = tv.Harness().AccessTree()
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
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 50, Y: 65, Timestamp: 400 * time.Millisecond})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 50, Y: 65, Timestamp: 410 * time.Millisecond})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 50, Y: 65, Timestamp: 420 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if bgClicks != 1 {
		t.Fatalf("tooltip blocked PassThrough click underneath: bgClicks=%d", bgClicks)
	}

	// Let CloseDelay + exit Presence settle -> tooltip unmounts cleanly.
	stepDuration(tv, 200*time.Millisecond)
	tv.Settle(30)
	tree, _ = tv.Harness().AccessTree()
	if countTooltipNodes(tree) != 0 {
		t.Fatalf("expected tooltip closed after CloseDelay, got %d", countTooltipNodes(tree))
	}

	// Keyboard Focus opens immediately; Escape closes; Focus + PointerDown closes.
	tv.View().Focus(trigKey)
	tv.Settle(30)
	tree, _ = tv.Harness().AccessTree()
	if countTooltipNodes(tree) != 1 {
		t.Fatalf("expected Focus to open tooltip immediately, got %d", countTooltipNodes(tree))
	}
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape, Timestamp: 700 * time.Millisecond})
	tv.Settle(30)
	tree, _ = tv.Harness().AccessTree()
	if countTooltipNodes(tree) != 0 {
		t.Fatalf("expected Escape to close tooltip, got %d", countTooltipNodes(tree))
	}

	// Re-focus (blur first so Focus fires OnFocus again), then PointerDown on trigger closes it.
	tv.View().Blur()
	tv.StepFrame(16 * time.Millisecond)
	tv.View().Focus(trigKey)
	tv.Settle(30)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 30, Timestamp: 800 * time.Millisecond})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 40, Y: 30, Timestamp: 810 * time.Millisecond})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 40, Y: 30, Timestamp: 820 * time.Millisecond})
	tv.Settle(30)
	tree, _ = tv.Harness().AccessTree()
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
				overlay.Tooltip(c,
					func(c *ui.Ctx, h ui.Handle) { h.Pos(10, 10).Size(ui.Px(60), ui.Px(25)) },
					func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) { h.Size(ui.Px(60), ui.Px(20)) },
					overlay.TooltipOpts{Label: "First", Disabled: disabled.Get(c)},
				)
				overlay.Tooltip(c,
					func(c *ui.Ctx, h ui.Handle) { h.Pos(100, 10).Size(ui.Px(60), ui.Px(25)) },
					func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) { h.Size(ui.Px(60), ui.Px(20)) },
					overlay.TooltipOpts{Label: "Second"},
				)
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	// Hover t1 -> waits full 160ms OpenDelay.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 20, Y: 20, Timestamp: 50 * time.Millisecond})
	stepDuration(tv, 80*time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatal("t1 opened before OpenDelay")
	}
	stepDuration(tv, 120*time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 1 {
		t.Fatalf("expected t1 open after OpenDelay, got %d", countTooltipNodes(tree))
	}

	// Move directly to t2 while warm -> opens immediately with 0 delay and replaces t1!
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 120, Y: 20, Timestamp: 250 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 1 {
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
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 250, Y: 120, Timestamp: 300 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 20, Y: 20, Timestamp: 600 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatal("after SkipDelay expired, t1 should not open immediately")
	}

	// Let t1 open, then flip Disabled=true -> closes immediately.
	stepDuration(tv, 200*time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 1 {
		t.Fatalf("expected t1 open, got %d", countTooltipNodes(tree))
	}
	disabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatalf("expected Disabled=true to close t1 immediately, got %d", countTooltipNodes(tree))
	}
}

func TestTooltipEscapeWhileHoveredInteractiveBridgeAccessMergeAndUnmountCleanup(t *testing.T) {
	t.Parallel()
	grp := focus.NewHoverDelayGroup(focus.HoverDelayOpts{
		OpenDelay: 120 * time.Millisecond,
		SkipDelay: 150 * time.Millisecond,
	})
	// HoverDelayGroup.IsWarm(0) must NOT remain permanently warm after a non-zero close.
	gID := grp.AllocID()
	grp.Activate(gID)
	grp.Deactivate(gID, 500*time.Millisecond)
	if grp.IsWarm(0) {
		t.Fatal("HoverDelayGroup.IsWarm(0) returned true after non-zero close")
	}

	showTip := ui.NewState(true)
	openDelay := time.Duration(0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			hintRef := ui.UseRef(c)
			ui.Box(c).Ref(hintRef).Pos(200, 10).Size(ui.Px(80), ui.Px(20)).
				Access(ui.Access{Role: input.RoleText, Label: "Extra hint"})

			if showTip.Get(c) {
				ui.Key(c, "tip", func() {
					overlay.Tooltip(c,
						func(c *ui.Ctx, h ui.Handle) {
							h.Pos(20, 20).Size(ui.Px(80), ui.Px(24)).
								Access(ui.Access{
									Role:        input.RoleLink,
									Label:       "Docs",
									DescribedBy: []*ui.Ref{hintRef},
								})
						},
						func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) {
							h.Size(ui.Px(120), ui.Px(36)).Body(func() {
								ui.Text(c, "Interactive tip", text.Style{Size: 12})
							})
						},
						overlay.TooltipOpts{
							Group:       grp,
							OpenDelay:    openDelay,
							HasOpenDelay: true,
							Interactive: true,
							BridgeGrace: 100 * time.Millisecond,
							Anchor: ui.AnchorOpts{
								Side:   ui.AnchorBottom,
								Align:  ui.AnchorStart,
								Offset: 4,
							},
							Label: "Docs tooltip",
						},
					)
				})
			}
		})
	}, uitest.TestViewOptions{Width: 320, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	// Hover trigger (without focusing it) -> opens and merges DescribedBy without clobbering user RoleLink/hint.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 30, Timestamp: 10 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	tree, _ := tv.Harness().AccessTree()
	if countTooltipNodes(tree) != 1 {
		t.Fatalf("expected tooltip open on hover, got %d", countTooltipNodes(tree))
	}
	var linkNode uitest.AccessNode
	var tipNodeID uint64
	for _, n := range tree.Nodes {
		if n.Label == "Docs" {
			linkNode = n
		}
		if n.Role == input.RoleTooltip {
			tipNodeID = n.ID
		}
	}
	if linkNode.Role != input.RoleLink || len(linkNode.DescribedBy) != 2 {
		t.Fatalf("expected preserved RoleLink + 2 DescribedBy refs (hint+tooltip), got role=%v desc=%v (tip=%d)",
			linkNode.Role, linkNode.DescribedBy, tipNodeID)
	}

	// Cross from trigger into the interactive tooltip within BridgeGrace -> stays open!
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 46, Timestamp: 30 * time.Millisecond}) // gap between trigger (y=44) and tip (y=48)
	stepDuration(tv, 32*time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 60, Timestamp: 65 * time.Millisecond}) // inside tooltip
	stepDuration(tv, 140*time.Millisecond)                                                                    // beyond BridgeGrace (100ms)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 1 {
		t.Fatalf("interactive tooltip closed while pointer was hovering inside it, count=%d", countTooltipNodes(tree))
	}

	// WCAG 1.4.13: Escape dismisses hovered (unfocused) tooltip!
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape, Timestamp: 220 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatalf("expected Escape to dismiss hovered unfocused tooltip, got %d", countTooltipNodes(tree))
	}

	// Re-open via hover, then unmount Tooltip -> group active ID must clear via Dispose().
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 30, Timestamp: 400 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 1 {
		t.Fatalf("expected tooltip re-opened, got %d", countTooltipNodes(tree))
	}
	showTip.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	// Confirm group was deactivated so another member wouldn't see stale activeID.
	otherID := grp.AllocID()
	if grp.ActiveID(nil) != 0 {
		t.Fatalf("expected HoverDelayGroup ActiveID=0 after unmount Dispose(), got %d (other=%d)", grp.ActiveID(nil), otherID)
	}
	// Deactivate at ts=0 must also not keep IsWarm(0) stuck true.
	grp.Activate(otherID)
	grp.Deactivate(otherID, 0)
	if grp.IsWarm(0) {
		t.Fatal("HoverDelayGroup.IsWarm(0) returned true after Deactivate(id, 0)")
	}
}

func TestTooltipParentRebuildDescribedByAndDialogZOrderEscape(t *testing.T) {
	t.Parallel()
	dlgOpen := ui.NewState(true)
	rev := ui.NewState(0)
	openDelay := time.Duration(0)
	tipBuilt := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = rev.Get(c)
		overlay.Dialog(c, dlgOpen, func(c *ui.Ctx, d overlay.DialogParts) {
			d.Backdrop.Size(ui.Fill, ui.Fill)
			d.Panel.Pos(10, 10).Size(ui.Px(260), ui.Px(150)).Body(func() {
				overlay.Tooltip(c,
					func(c *ui.Ctx, h ui.Handle) {
						h.Pos(20, 20).Size(ui.Px(90), ui.Px(26)).
							Access(ui.Access{
								Role:  input.RoleButton,
								Label: "InfoBtn",
							})
					},
					func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) {
						tipBuilt++
						h.Size(ui.Px(110), ui.Px(28)).Body(func() {
							ui.Text(c, "Dialog hint", text.Style{Size: 12})
						})
					},
					overlay.TooltipOpts{
						OpenDelay:    openDelay,
						HasOpenDelay: true,
						Anchor: ui.AnchorOpts{
							Side:   ui.AnchorBottom,
							Align:  ui.AnchorStart,
							Offset: 4,
						},
						Label: "Dialog tooltip",
					},
				)
			})
		}, overlay.DialogOpts{
			Label:  "Settings",
			ZOrder: 100,
		})
	}, uitest.TestViewOptions{Width: 320, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	// Hover trigger inside Dialog -> Tooltip opens.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 35, Timestamp: 10 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)

	findBtnAndTip := func(tree *uitest.AccessTree) (*uitest.AccessNode, *uitest.AccessNode) {
		var btn, tip *uitest.AccessNode
		for i := range tree.Nodes {
			switch {
			case tree.Nodes[i].Label == "InfoBtn":
				btn = &tree.Nodes[i]
			case tree.Nodes[i].Role == input.RoleTooltip:
				tip = &tree.Nodes[i]
			}
		}
		return btn, tip
	}

	tree, _ := tv.Harness().AccessTree()
	btn, tip := findBtnAndTip(tree)
	if btn == nil || tip == nil || len(btn.DescribedBy) != 1 || btn.DescribedBy[0] != tip.ID {
		t.Fatalf("expected InfoBtn DescribedBy=[%v], got btn=%+v tip=%+v", tip, btn, tip)
	}
	if !dlgOpen.Peek() {
		t.Fatal("expected Dialog open")
	}

	// Trigger parent rebuild while Tooltip stays open -> DescribedBy must still point to tip.
	rev.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	tree, _ = tv.Harness().AccessTree()
	btn, tip = findBtnAndTip(tree)
	if btn == nil || tip == nil || len(btn.DescribedBy) != 1 || btn.DescribedBy[0] != tip.ID {
		t.Fatalf("DescribedBy dropped across parent rebuild: btn=%+v tip=%+v", btn, tip)
	}

	// Tooltip should stack above the Dialog ZOrder; Escape dismisses Tooltip without closing Dialog.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape, Timestamp: 50 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if !dlgOpen.Peek() {
		t.Fatal("expected Escape to dismiss tooltip before closing Dialog")
	}
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatalf("expected tooltip closed on Escape, got count=%d", countTooltipNodes(tree))
	}
	_ = tipBuilt
}

func TestAttachTooltipWarmHandoffFocusAndDismiss(t *testing.T) {
	t.Parallel()
	openDelay := 120 * time.Millisecond
	warmupWindow := 250 * time.Millisecond
	var keyA, keyB ui.NodeKey
	callerHovers := 0
	callerFocus := 0
	callerBlur := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		overlay.ProvideTooltipGroup(c, focus.HoverDelayOpts{
			OpenDelay: openDelay,
			SkipDelay: warmupWindow,
		}, func() {
			ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
				elA := ui.Box(c).Pos(10, 10).Size(ui.Px(60), ui.Px(28)).Focusable().
					Input(ui.Input{
						OnPointerHover: func(entered bool, _ *ui.InputEvent) {
							if entered {
								callerHovers++
							}
						},
					}).
					OnFocus(func(bool) { callerFocus++ }).
					OnBlur(func() { callerBlur++ }).
					Body(func() {
						ui.Text(c, "Copy", text.Style{Size: 13})
					})
				elA = overlay.AttachTooltip(c, elA, func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) {
					h.Size(ui.Px(90), ui.Px(24)).Body(func() { ui.Text(c, "Copy item", text.Style{Size: 12}) })
				}, overlay.TooltipOpts{Label: "Copy item"})
				keyA = elA.Key()

				elB := ui.Box(c).Pos(90, 10).Size(ui.Px(60), ui.Px(28)).Focusable().Body(func() {
					ui.Text(c, "Paste", text.Style{Size: 13})
				})
				elB = overlay.AttachTooltip(c, elB, func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) {
					h.Size(ui.Px(90), ui.Px(24)).Body(func() { ui.Text(c, "Paste item", text.Style{Size: 12}) })
				}, overlay.TooltipOpts{Label: "Paste item"})
				keyB = elB.Key()
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 180, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	// Hover elA -> opens after OpenDelay.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 30, Y: 20, Timestamp: 10 * time.Millisecond})
	stepDuration(tv, 150*time.Millisecond)
	tv.Settle(20)
	if _, ok := tv.FindByRole(input.RoleTooltip, "Copy item"); !ok {
		t.Fatal("expected AttachTooltip Copy item to open after OpenDelay")
	}

	// Move to sibling elB -> warm handoff opens immediately without waiting OpenDelay.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 110, Y: 20, Timestamp: 170 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByRole(input.RoleTooltip, "Paste item"); !ok {
		t.Fatal("expected AttachTooltip warm handoff to Paste item immediately")
	}

	// PointerDown dismisses immediately.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 110, Y: 20, Button: 0, Timestamp: 190 * time.Millisecond})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 110, Y: 20, Button: 0, Timestamp: 195 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatalf("expected AttachTooltip closed on PointerDown, got %d", countTooltipNodes(tree))
	}

	// Keyboard focus opens elA tooltip immediately; Blur closes it.
	tv.View().Focus(keyA)
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByRole(input.RoleTooltip, "Copy item"); !ok {
		t.Fatal("expected AttachTooltip Copy item to open on Focus")
	}
	tv.View().Focus(keyB)
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByRole(input.RoleTooltip, "Paste item"); !ok {
		t.Fatal("expected AttachTooltip Paste item to open on Focus")
	}
	tv.View().Blur()
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness().AccessTree(); countTooltipNodes(tree) != 0 {
		t.Fatalf("expected AttachTooltip closed on Blur, got %d", countTooltipNodes(tree))
	}
	if callerHovers != 1 || callerFocus != 1 || callerBlur != 1 {
		t.Fatalf("expected caller Input/OnFocus/OnBlur preserved: hovers=%d focus=%d blur=%d", callerHovers, callerFocus, callerBlur)
	}
}
