package overlay_test

import (
	"testing"
	"time"

	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/kit/overlay"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
	"ekesti.dev/etch/ui/uitest"
)

func TestDialogModalFocusTrapRestoreAndDismissReasons(t *testing.T) {
	t.Parallel()
	open := ui.NewState(false)
	bgClicks := 0
	var reasons []ui.DismissReason
	var trigKey, btn1Key, btn2Key ui.NodeKey

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			trigKey = ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).Focusable().OnClick(func(*ui.InputEvent) {
				bgClicks++
				open.Set(true)
			}).Key()
			overlay.Dialog(c, open, func(c *ui.Ctx, d overlay.DialogParts) {
				d.Panel.Size(ui.Px(180), ui.Px(100)).Body(func() {
					btn1Key = ui.Box(c).Size(ui.Px(60), ui.Px(24)).Focusable().Key()
					btn2Key = ui.Box(c).Size(ui.Px(60), ui.Px(24)).Focusable().OnClick(func(*ui.InputEvent) {
						d.Close()
					}).Key()
				})
			}, overlay.DialogOpts{
				Label:       "Confirm",
				Description: "Proceed with action?",
				OnDismiss: func(r ui.DismissReason) {
					reasons = append(reasons, r)
				},
			})
		})
	}, uitest.TestRootOpts{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	// Focus trigger and open dialog.
	tv.Focus(trigKey)
	open.Set(true)
	tv.Settle(30)

	// Tab inside dialog wraps btn1 -> btn2 -> btn1 (skipping panel TabIndex=-1).
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyTab})
	if !isFocused(tv, btn1Key) {
		t.Fatal("expected first Tab inside Dialog to focus ok button")
	}
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyTab})
	if !isFocused(tv, btn2Key) {
		t.Fatal("expected second Tab to focus cancel button")
	}
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyTab})
	if !isFocused(tv, btn1Key) {
		t.Fatal("expected Tab to wrap back to ok button inside FocusTrap")
	}

	// Verify centered RoleDialog bounds and Label/Description.
	if tree, _ := tv.Harness().AccessTree(); tree != nil {
		var dlgNode *uitest.AccessNode
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleDialog {
				dlgNode = &tree.Nodes[i]
				break
			}
		}
		if dlgNode == nil {
			t.Fatal("expected RoleDialog node")
		}
		// Centered in 320x240: panel 180x100 -> (70, 70)
		if dlgNode.Bounds.X < 69 || dlgNode.Bounds.X > 71 || dlgNode.Bounds.Y < 69 || dlgNode.Bounds.Y > 71 {
			t.Fatalf("expected centered Dialog at (70, 70), got %+v", dlgNode.Bounds)
		}
		if dlgNode.Label != "Confirm" || dlgNode.Description != "Proceed with action?" {
			t.Fatalf("unexpected Label/Desc: %q / %q", dlgNode.Label, dlgNode.Description)
		}
	}

	// Click backdrop outside panel (15, 15) -> dismisses Dialog without clicking openBtn underneath!
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 15, Y: 15})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 15, Y: 15, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 15, Y: 15})
	tv.Settle(30)
	if open.Peek() || bgClicks != 0 {
		t.Fatalf("open=%v bgClicks=%d, want false, 0", open.Peek(), bgClicks)
	}
	if len(reasons) == 0 || reasons[len(reasons)-1] != ui.DismissOutside {
		t.Fatalf("reasons=%v, want DismissOutside", reasons)
	}
	// Focus restored to trigKey and Presence settled to 1 layer / 0 tracks.
	if !isFocused(tv, trigKey) {
		t.Fatal("expected FocusTrap to restore focus to trigger on Dialog close")
	}

	// Re-open and dismiss with Escape.
	open.Set(true)
	tv.Settle(30)
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.Settle(30)
	if open.Peek() || reasons[len(reasons)-1] != ui.DismissEscape {
		t.Fatalf("expected Escape dismissal, open=%v reasons=%v", open.Peek(), reasons)
	}
}

func TestAlertDialogIgnoresOutsideClick(t *testing.T) {
	t.Parallel()
	open := ui.NewState(true)
	var closedByProgram bool

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.AlertDialog(c, open, func(c *ui.Ctx, d overlay.DialogParts) {
				d.Panel.Size(ui.Px(160), ui.Px(80)).Body(func() {
					ui.Text(c, "Delete?", text.Style{Size: 14})
					ui.Box(c).Pos(20, 40).Size(ui.Px(60), ui.Px(24)).Focusable().OnClick(func(*ui.InputEvent) {
						closedByProgram = true
						d.Close()
					})
				})
			}, overlay.DialogOpts{Label: "Delete confirmation"})
		})
	}, uitest.TestRootOpts{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	if tree, _ := tv.Harness().AccessTree(); tree != nil {
		foundAlert := false
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleAlertDialog {
				foundAlert = true
			}
		}
		if !foundAlert {
			t.Fatal("expected RoleAlertDialog node")
		}
	}

	// Clicking outside backdrop must NOT dismiss AlertDialog.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 10, Y: 10})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 10, Y: 10, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 10, Y: 10})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("AlertDialog must not dismiss on outside click by default")
	}

	// Escape still dismisses AlertDialog.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected Escape to dismiss AlertDialog")
	}

	// Re-open and click explicit confirm button calling d.Close().
	open.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	// Centered 160x80 in 300x200 -> (70, 60); confirm button is at (70+20, 60+40) = (90, 100), size 60x24.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 110, Y: 110})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 110, Y: 110, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 110, Y: 110})
	tv.StepFrame(16 * time.Millisecond)
	if !closedByProgram || open.Peek() {
		t.Fatalf("closedByProgram=%v open=%v, want true, false", closedByProgram, open.Peek())
	}
}

func TestSheetDockingEdges(t *testing.T) {
	t.Parallel()
	sides := []struct {
		name string
		side overlay.SheetSide
		w, h float32
		want [4]float64 // x, y, w, h
	}{
		{"Right", overlay.SheetRight, 100, 0, [4]float64{220, 0, 100, 240}},
		{"Left", overlay.SheetLeft, 90, 0, [4]float64{0, 0, 90, 240}},
		{"Top", overlay.SheetTop, 0, 70, [4]float64{0, 0, 320, 70}},
		{"Bottom", overlay.SheetBottom, 0, 80, [4]float64{0, 160, 320, 80}},
	}

	for _, tc := range sides {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			open := ui.NewState(true)
			tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
				ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
					overlay.Sheet(c, open, tc.side, func(c *ui.Ctx, d overlay.DialogParts) {
						if tc.w > 0 {
							d.Panel.W(ui.Px(tc.w))
						}
						if tc.h > 0 {
							d.Panel.H(ui.Px(tc.h))
						}
					}, overlay.DialogOpts{Label: tc.name})
				})
			}, uitest.TestRootOpts{Width: 320, Height: 240, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView: %v", err)
			}
			defer tv.Close()
			tv.Harness().SetAccessibility(true)
			tv.StepFrame(0)

			tree, _ := tv.Harness().AccessTree()
			if tree == nil {
				t.Fatal("nil AccessTree")
			}
			var panel *uitest.AccessNode
			for i := range tree.Nodes {
				if tree.Nodes[i].Role == input.RoleDialog {
					panel = &tree.Nodes[i]
					break
				}
			}
			if panel == nil {
				t.Fatal("expected Sheet RoleDialog node")
			}
			b := panel.Bounds
			if b.X != tc.want[0] || b.Y != tc.want[1] || b.W != tc.want[2] || b.H != tc.want[3] {
				t.Fatalf("%s Sheet bounds = %+v, want %v", tc.name, b, tc.want)
			}
		})
	}
}

func TestModalDialogStopsEscapeBubbleToRoot(t *testing.T) {
	t.Parallel()
	open := ui.NewState(true)
	rootEscape := 0
	dismissed := 0

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().OnKeyDown(func(ev *ui.InputEvent) {
			if ev.Key == input.KeyEscape {
				rootEscape++
				ev.StopPropagation()
			}
		}).Body(func() {
			overlay.Dialog(c, open, func(c *ui.Ctx, d overlay.DialogParts) {
				d.Panel.Size(ui.Px(160), ui.Px(80)).Body(func() {
					ui.Text(c, "Dialog", text.Style{Size: 13})
				})
			}, overlay.DialogOpts{
				Label: "Modal",
				OnDismiss: func(ui.DismissReason) {
					dismissed++
				},
			})
		})
	}, uitest.TestRootOpts{Width: 320, Height: 240, Scale: 1, Backend: "noop"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)

	if rootEscape != 0 {
		t.Fatalf("modal dialog leaked KeyEscape to root OnKeyDown (%d times)", rootEscape)
	}
	if open.Peek() || dismissed != 1 {
		t.Fatalf("dialog open=%v dismissed=%d, want open=false dismissed=1", open.Peek(), dismissed)
	}
}

func TestModalDialogStaysCenteredWhileExiting(t *testing.T) {
	t.Parallel()
	open := ui.NewState(true)
	var panelRef ui.Ref

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			overlay.Dialog(c, open, func(c *ui.Ctx, d overlay.DialogParts) {
				p := d.Panel.Ref(&panelRef).Size(ui.Px(160), ui.Px(80))
				p.Bind().Opacity(d.State.Progress)
				p.Body(func() {
					ui.Text(c, "Dialog", text.Style{Size: 13})
				})
			}, overlay.DialogOpts{
				Label:      "Modal",
				Transition: ui.TransitionSpec{Duration: 200 * time.Millisecond},
			})
		})
	}, uitest.TestRootOpts{Width: 400, Height: 300, Scale: 1, Backend: "noop"})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	openBounds, ok := panelRef.Bounds()
	if !ok {
		t.Fatal("expected mounted modal dialog panel while open")
	}
	// Centered in 400x300: X=(400-160)/2=120, Y=(300-80)/2=110.
	if openBounds.X != 120 || openBounds.Y != 110 {
		t.Fatalf("open dialog bounds = %+v, want X=120 Y=110", openBounds)
	}

	// Begin closing: dialog must remain centered during the exit transition (not jump to 0,0).
	open.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	exitBounds, ok := panelRef.Bounds()
	if !ok {
		t.Fatal("expected modal dialog panel to remain mounted during exit transition")
	}
	if exitBounds.X != 120 || exitBounds.Y != 110 {
		t.Fatalf("exiting dialog jumped to %+v, want centered X=120 Y=110", exitBounds)
	}
}
