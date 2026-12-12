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

// U6: AttachTooltip must not chain duplicate closures or duplicate DescribedBy refs across hover/open/close rebuilds.
func TestWave1AttachTooltipNoDuplicateClosuresOrDescribedBy(t *testing.T) {
	t.Parallel()
	callerHoverEnters := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			el := ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).Focusable().
				Access(ui.Access{Role: input.RoleButton, Label: "SaveBtn"}).
				Input(ui.Input{
					OnPointerHover: func(entered bool, _ *ui.InputEvent) {
						if entered {
							callerHoverEnters++
						}
					},
				})
			overlay.AttachTooltip(c, el, func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) {
				h.Size(ui.Px(90), ui.Px(24)).Body(func() {
					ui.Text(c, "Save tip", text.Style{Size: 12})
				})
			}, overlay.TooltipOpts{
				OpenDelay:    0,
				HasOpenDelay: true,
				Label:        "Save tip",
			})
		})
	}, uitest.TestViewOptions{Width: 260, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	ts := time.Duration(0)
	for range 12 {
		ts += 20 * time.Millisecond
		tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 30, Y: 20, Timestamp: ts})
		tv.StepFrame(16 * time.Millisecond)

		tree, _ := tv.Harness().AccessTree()
		var btn, tip *uitest.AccessNode
		for i := range tree.Nodes {
			if tree.Nodes[i].Label == "SaveBtn" {
				btn = &tree.Nodes[i]
			} else if tree.Nodes[i].Role == input.RoleTooltip {
				tip = &tree.Nodes[i]
			}
		}
		if btn == nil || tip == nil || len(btn.DescribedBy) != 1 || btn.DescribedBy[0] != tip.ID {
			t.Fatalf("expected exactly 1 DescribedBy pointing to tooltip, got btn=%+v tip=%+v", btn, tip)
		}

		ts += 20 * time.Millisecond
		tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 220, Y: 140, Timestamp: ts})
		tv.StepFrame(16 * time.Millisecond)
	}

	if callerHoverEnters != 12 {
		t.Fatalf("callerHoverEnters = %d, want 12 (duplicate closures chained)", callerHoverEnters)
	}
}

// 10b: TooltipOpts explicit 0ms CloseDelay override via HasCloseDelay.
func TestWave1TooltipExplicitZeroCloseDelayOverride(t *testing.T) {
	t.Parallel()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		overlay.ProvideTooltipGroup(c, focus.HoverDelayOpts{
			OpenDelay:  200 * time.Millisecond,
			CloseDelay: 300 * time.Millisecond,
		}, func() {
			overlay.Tooltip(c,
				func(c *ui.Ctx, h ui.Handle) {
					h.Pos(10, 10).Size(ui.Px(80), ui.Px(28))
				},
				func(c *ui.Ctx, h ui.Handle, _ overlay.OverlayState) {
					h.Size(ui.Px(90), ui.Px(24)).Body(func() { ui.Text(c, "Instant", text.Style{Size: 12}) })
				},
				overlay.TooltipOpts{
					OpenDelay:     0,
					HasOpenDelay:  true,
					CloseDelay:    0,
					HasCloseDelay: true,
					Label:         "Instant",
				},
			)
		})
	}, uitest.TestViewOptions{Width: 260, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 30, Y: 20, Timestamp: 10 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByRole(input.RoleTooltip, "Instant"); !ok {
		t.Fatal("expected instant open with HasOpenDelay=true, OpenDelay=0")
	}

	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 220, Y: 140, Timestamp: 30 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByRole(input.RoleTooltip, "Instant"); ok {
		t.Fatal("expected instant close with HasCloseDelay=true, CloseDelay=0 overriding group CloseDelay")
	}
}

// U7: Consecutive toasts with identical remaining delay must both expire,
// and hovering a surviving toast after an earlier toast is pruned must still pause it.
func TestWave1ToasterSameDelayRearmAndStableEntryPointer(t *testing.T) {
	t.Parallel()
	store := overlay.NewToastStore()
	id1 := store.Push(overlay.ToastSpec{Title: "First", Duration: 100 * time.Millisecond})
	id2 := store.Push(overlay.ToastSpec{Title: "Second", Duration: 200 * time.Millisecond})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill)
		overlay.Toaster(c, store, func(c *ui.Ctx, p overlay.ToastParts) {
			p.Handle.Size(ui.Px(180), ui.Px(32)).Body(func() {
				ui.Text(c, p.Item.Spec.Title, text.Style{Size: 13})
			})
		}, overlay.ToasterOpts{Position: overlay.ToastTopLeft, Margin: ui.PadAll(10), Gap: 6})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Advance 110ms -> First (100ms) expires; Second now has ~100ms remaining (identical to First's initial delay!).
	stepDuration(tv, 110*time.Millisecond)
	items := store.Items(nil)
	if len(items) != 1 || items[0].ID != id2 {
		t.Fatalf("after 110ms expected only Second (%d) remaining, got %+v (id1=%d)", id2, items, id1)
	}

	// Advance another 130ms -> Second must ALSO expire (re-armed via AfterKeyed)!
	stepDuration(tv, 130*time.Millisecond)
	if got := store.Items(nil); len(got) != 0 {
		t.Fatalf("Second toast with identical remaining delay never expired: %+v", got)
	}

	// Part B: Dismiss first toast so slot.entries compacts, then hover surviving second toast -> must pause cleanly.
	a := store.Push(overlay.ToastSpec{Title: "DropMe", Duration: 500 * time.Millisecond})
	b := store.Push(overlay.ToastSpec{Title: "KeepMe", Duration: 500 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)

	store.Dismiss(a)
	tv.StepFrame(16 * time.Millisecond)

	// KeepMe is now at top-left (10..190, 10..42). Hover it and verify store marks it Paused.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 22, Timestamp: 400 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	snap := store.Items(nil)
	if len(snap) != 1 || snap[0].ID != b || !snap[0].Paused {
		t.Fatalf("hover after compaction failed to pause surviving toast: %+v", snap)
	}
}
