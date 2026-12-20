package overlay_test

import (
	"testing"
	"time"

	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/kit/focus"
	"ekesti.dev/etch/kit/overlay"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
	"ekesti.dev/etch/ui/uitest"
)

func newOverlayTV(t *testing.T, w, h int, build func(c *ui.Ctx)) *uitest.TestView {
	t.Helper()
	tv, err := uitest.NewTestView(build, uitest.TestViewOptions{Width: w, Height: h, Scale: 1, Backend: "noop"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	t.Cleanup(tv.Close)
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)
	return tv
}

func isFocused(tv *uitest.TestView, key ui.NodeKey) bool {
	k, ok := tv.View().FocusedKey()
	return ok && k == key
}

func step(tv *uitest.TestView, d time.Duration) {
	for el := time.Duration(0); el < d; el += 16 * time.Millisecond {
		tv.StepFrame(16 * time.Millisecond)
	}
}

// Regression: an instant (untransitioned) Dialog/AlertDialog/Sheet freed its
// subtree in the same frame it closed, so the focus trap dropped its restore
// target and focus was lost (focused node 0) instead of returning to the
// element focused before the dialog opened.
func TestDialogInstantCloseRestoresPriorFocus(t *testing.T) {
	t.Parallel()
	kinds := []string{"dialog", "alert", "sheet"}
	for _, kind := range kinds {
		for _, viaEscape := range []bool{false, true} {
			name := kind + "/close"
			if viaEscape {
				name = kind + "/escape"
			}
			kind, viaEscape := kind, viaEscape
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				open := ui.NewState(false)
				var trigKey ui.NodeKey
				var closeFn func()
				var reasons []ui.DismissReason
				tv := newOverlayTV(t, 320, 240, func(c *ui.Ctx) {
					ui.Box(c).Fill().Body(func() {
						trigKey = ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).Focusable().Key()
						render := func(c *ui.Ctx, d overlay.DialogParts) {
							closeFn = d.Close
							d.Panel.Size(ui.Px(160), ui.Px(90)).Body(func() {
								ui.Box(c).Size(ui.Px(60), ui.Px(24)).Focusable()
							})
						}
						o := overlay.DialogOpts{Label: kind, OnDismiss: func(r ui.DismissReason) { reasons = append(reasons, r) }}
						switch kind {
						case "alert":
							overlay.AlertDialog(c, open, render, o)
						case "sheet":
							overlay.Sheet(c, open, overlay.SheetRight, render, o)
						default:
							overlay.Dialog(c, open, render, o)
						}
					})
				})
				tv.Focus(trigKey)
				tv.StepFrame(16 * time.Millisecond)
				open.Set(true)
				tv.Settle(30)
				if isFocused(tv, trigKey) {
					t.Fatal("dialog did not take focus on open")
				}
				if viaEscape {
					tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
				} else {
					closeFn()
				}
				tv.Settle(30)
				if open.Peek() {
					t.Fatal("dialog still open")
				}
				if !isFocused(tv, trigKey) {
					k, ok := tv.View().FocusedKey()
					t.Fatalf("focus not restored to trigger after close: focused=%v ok=%v", k, ok)
				}
				want := ui.DismissProgrammatic
				if viaEscape {
					want = ui.DismissEscape
				}
				if len(reasons) != 1 || reasons[0] != want {
					t.Fatalf("reasons=%v, want [%v]", reasons, want)
				}
				if _, ok := tv.FindByRole(input.RoleDialog, kind); ok {
					t.Fatal("dialog panel still in access tree after settle")
				}
			})
		}
	}
}

// ReturnFocus overrides the restore target and also works without a focus
// trap; focus is not stolen back when it already left the dialog.
func TestDialogReturnFocusRef(t *testing.T) {
	t.Parallel()
	open := ui.NewState(false)
	var otherKey, inputKey ui.NodeKey
	var closeFn func()
	tv := newOverlayTV(t, 320, 240, func(c *ui.Ctx) {
		ret := ui.Use[ui.Ref](c)
		ui.Box(c).Fill().Body(func() {
			ui.Col(c).Body(func() {
				otherKey = ui.Box(c).Size(ui.Px(80), ui.Px(28)).Focusable().Key()
				inputKey = ui.Box(c).Ref(ret).Size(ui.Px(80), ui.Px(28)).Focusable().Key()
			})
			overlay.Dialog(c, open, func(c *ui.Ctx, d overlay.DialogParts) {
				closeFn = d.Close
				d.Panel.Size(ui.Px(120), ui.Px(60))
			}, overlay.DialogOpts{Label: "rf", NonModal: true, NoFocusTrap: true, ReturnFocus: ret})
		})
	})
	tv.Focus(otherKey)
	tv.StepFrame(16 * time.Millisecond)
	open.Set(true)
	tv.Settle(30)
	closeFn()
	tv.Settle(30)
	if !isFocused(tv, inputKey) {
		t.Fatal("expected ReturnFocus ref to receive focus on close")
	}

	// Focus moved outside the (non-modal) dialog before closing: no steal.
	open.Set(true)
	tv.Settle(30)
	tv.Focus(otherKey)
	tv.StepFrame(16 * time.Millisecond)
	open.Set(false)
	tv.Settle(30)
	if !isFocused(tv, otherKey) {
		t.Fatal("dialog close stole focus that had already left the dialog")
	}
}

// OnBeforeDismiss vetoes dismissals; reasons are the exact ui.DismissReason
// (Escape is never misreported as Outside).
func TestDialogOnBeforeDismissVeto(t *testing.T) {
	t.Parallel()
	open := ui.NewState(true)
	allow := false
	var asked, got []ui.DismissReason
	tv := newOverlayTV(t, 320, 240, func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			overlay.Dialog(c, open, func(c *ui.Ctx, d overlay.DialogParts) {
				d.Panel.Size(ui.Px(160), ui.Px(80))
			}, overlay.DialogOpts{
				Label:           "veto",
				OnBeforeDismiss: func(r ui.DismissReason) bool { asked = append(asked, r); return allow },
				OnDismiss:       func(r ui.DismissReason) { got = append(got, r) },
			})
		})
	})
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)
	tv.ClickAt(5, 5) // backdrop
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() || len(got) != 0 {
		t.Fatalf("vetoed dismissals closed dialog: open=%v got=%v", open.Peek(), got)
	}
	if len(asked) != 2 || asked[0] != ui.DismissEscape || asked[1] != ui.DismissOutside {
		t.Fatalf("asked=%v, want [Escape Outside]", asked)
	}
	allow = true
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() || len(got) != 1 || got[0] != ui.DismissEscape {
		t.Fatalf("allowed Escape: open=%v got=%v, want closed [Escape]", open.Peek(), got)
	}
}

// AttachPopover toggles exactly once per click across scope-only rebuilds,
// honors Disabled, OnBeforeDismiss, and reports ui.DismissReason.
func TestAttachPopoverToggleDisabledAndVeto(t *testing.T) {
	t.Parallel()
	open := ui.NewState(false)
	disabled := ui.NewState(false)
	allowClose := true
	var got []ui.DismissReason
	var ret ui.Handle
	tv := newOverlayTV(t, 320, 240, func(c *ui.Ctx) {
		dis := disabled.Get(c)
		ui.Box(c).Fill().Body(func() {
			el := ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).TestID("btn")
			ret = overlay.AttachPopover(c, el, open, func(c *ui.Ctx, p overlay.PopoverContent) {
				p.Handle.Size(ui.Px(100), ui.Px(50)).TestID("pop")
			}, overlay.PopoverOpts{
				Label:           "More",
				Disabled:        dis,
				OnBeforeDismiss: func(ui.DismissReason) bool { return allowClose },
				OnDismiss:       func(r ui.DismissReason) { got = append(got, r) },
			})
		})
	})
	if ret.Key() == 0 {
		t.Fatal("AttachPopover returned zero handle")
	}
	btn := tv.MustFindByTestID(t, "btn")
	if btn.Role != input.RoleButton || btn.Label != "More" {
		t.Fatalf("attached trigger semantics = role %v label %q", btn.Role, btn.Label)
	}
	for i := range 3 {
		tv.Click(btn)
		tv.StepFrame(16 * time.Millisecond)
		if open.Peek() {
			if _, ok := tv.FindByTestID("pop"); !ok {
				t.Fatalf("click %d: open but no content", i)
			}
		}
		tv.Click(btn)
		tv.StepFrame(16 * time.Millisecond)
		if open.Peek() {
			t.Fatalf("cycle %d: second click did not close (double-toggle?)", i)
		}
	}
	// Re-clicking the trigger closes via the portal's outside-press dismissal
	// (the following click is suppressed), exactly once per cycle.
	if len(got) != 3 || got[0] != ui.DismissOutside || got[2] != ui.DismissOutside {
		t.Fatalf("dismiss reasons = %v, want 3x Outside", got)
	}

	allowClose = false
	tv.Click(btn)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("vetoed Escape closed popover")
	}

	disabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("Disabled did not close the open popover")
	}
	tv.Click(btn)
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("Disabled popover opened on click")
	}
}

func menuItemRender(c *ui.Ctx, h ui.Handle, item overlay.MenuItem, _ overlay.MenuRenderItemState) {
	h.Size(ui.Px(100), ui.Px(26)).Body(func() {
		ui.Text(c, item.Label, text.Style{Size: 13})
	})
}

// MenuItem.OnSelectEvent receives the activating event alongside OnSelect;
// OnBeforeDismiss can veto selection/Escape closes; Disabled blocks opening.
func TestMenuOnSelectEventVetoAndDisabled(t *testing.T) {
	t.Parallel()
	open := ui.NewState(false)
	disabled := ui.NewState(false)
	allow := false
	var selected int
	var evs []*ui.InputEvent
	var asked []focus.DismissReason
	var ret ui.Handle
	tv := newOverlayTV(t, 420, 320, func(c *ui.Ctx) {
		dis := disabled.Get(c)
		items := []overlay.MenuItem{
			{ID: "copy", Label: "Copy", OnSelect: func() { selected++ }, OnSelectEvent: func(ev *ui.InputEvent) { evs = append(evs, ev) }},
			{ID: "paste", Label: "Paste"},
		}
		ui.Box(c).Fill().Body(func() {
			ret = overlay.Menu(c, open, items, func(c *ui.Ctx, h ui.Handle, _ bool) {
				h.Pos(20, 10).Size(ui.Px(90), ui.Px(28)).TestID("menu-trig")
			}, menuItemRender, overlay.MenuOpts{
				Label:           "Edit",
				Disabled:        dis,
				OnBeforeDismiss: func(r focus.DismissReason) bool { asked = append(asked, r); return allow },
			})
		})
	})
	if ret.Key() == 0 {
		t.Fatal("Menu returned zero trigger handle")
	}
	trig := tv.MustFindByTestID(t, "menu-trig")
	tv.Click(trig)
	tv.StepFrame(16 * time.Millisecond)
	cp, ok := tv.FindByRole(input.RoleMenuItem, "Copy")
	if !ok {
		t.Fatal("menu did not open")
	}
	tv.Click(cp)
	tv.StepFrame(16 * time.Millisecond)
	if selected != 1 || len(evs) != 1 || evs[0] == nil {
		t.Fatalf("selected=%d evs=%v, want OnSelect and non-nil OnSelectEvent", selected, evs)
	}
	if !open.Peek() {
		t.Fatal("vetoed selection closed the menu")
	}
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("vetoed Escape closed the menu")
	}
	if len(asked) < 2 || asked[0] != focus.DismissSelection || asked[1] != focus.DismissEscape {
		t.Fatalf("asked=%v, want [Selection Escape ...]", asked)
	}

	// Keyboard activation passes the key event.
	allow = true
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyHome})
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() || len(evs) != 2 || evs[1] == nil {
		t.Fatalf("keyboard select: open=%v evs=%d", open.Peek(), len(evs))
	}

	disabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.Click(trig)
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("Disabled menu opened on click")
	}
}

// AttachContextMenu opens on secondary click of an existing handle without
// overriding its semantics; Disabled suppresses it.
func TestAttachContextMenu(t *testing.T) {
	t.Parallel()
	open := ui.NewState(false)
	disabled := ui.NewState(false)
	tv := newOverlayTV(t, 420, 320, func(c *ui.Ctx) {
		dis := disabled.Get(c)
		ui.Box(c).Fill().Body(func() {
			el := ui.Box(c).Pos(20, 20).Size(ui.Px(120), ui.Px(60)).TestID("row").
				Access(ui.Access{Role: input.RoleListItem, Label: "Row 1"})
			overlay.AttachContextMenu(c, el, []overlay.MenuItem{{ID: "del", Label: "Delete"}}, menuItemRender,
				overlay.ContextMenuOpts{Open: open, Disabled: dis})
		})
	})
	row := tv.MustFindByTestID(t, "row")
	if row.Role != input.RoleListItem || row.Label != "Row 1" {
		t.Fatalf("AttachContextMenu overrode semantics: role=%v label=%q", row.Role, row.Label)
	}
	for i := range 3 {
		tv.RightClick(row)
		tv.StepFrame(16 * time.Millisecond)
		if !open.Peek() {
			t.Fatalf("cycle %d: secondary click did not open attached context menu", i)
		}
		if _, ok := tv.FindByRole(input.RoleMenuItem, "Delete"); !ok {
			t.Fatalf("cycle %d: context menu item missing", i)
		}
		tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
		tv.StepFrame(16 * time.Millisecond)
		if open.Peek() {
			t.Fatalf("cycle %d: Escape did not close attached context menu", i)
		}
	}
	disabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.RightClick(row)
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("Disabled context menu opened")
	}
}

// Regression: Menu computed pointInSafeTriangle and discarded the result, so a
// pointer travelling diagonally from a submenu trigger toward its submenu
// across a sibling item closed the submenu after the normal 220ms. Heading
// toward the submenu must extend the grace; heading away must not.
func TestMenuSafeTriangleHonored(t *testing.T) {
	t.Parallel()
	for _, toward := range []bool{true, false} {
		toward := toward
		name := "away"
		if toward {
			name = "toward"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			open := ui.NewState(true)
			items := []overlay.MenuItem{
				{ID: "export", Kind: overlay.MenuSubmenu, Label: "Export", Children: []overlay.MenuItem{
					{ID: "csv", Label: "CSV"}, {ID: "pdf", Label: "PDF"}, {ID: "png", Label: "PNG"},
				}},
				{ID: "quit", Label: "Quit"},
			}
			tv := newOverlayTV(t, 480, 360, func(c *ui.Ctx) {
				ui.Box(c).Fill().Body(func() {
					overlay.Menu(c, open, items, func(c *ui.Ctx, h ui.Handle, _ bool) {
						h.Pos(20, 10).Size(ui.Px(90), ui.Px(28))
					}, menuItemRender)
				})
			})
			exp, ok := tv.FindByRole(input.RoleMenuItem, "Export")
			if !ok {
				t.Fatal("no Export item")
			}
			tv.Hover(exp)
			tv.StepFrame(16 * time.Millisecond)
			if _, ok := tv.FindByRole(input.RoleMenuItem, "CSV"); !ok {
				t.Fatal("hover did not open submenu")
			}
			quit, _ := tv.FindByRole(input.RoleMenuItem, "Quit")
			ex, ey := exp.Bounds.X, exp.Bounds.Y
			ax, ay := ex+50, ey+exp.Bounds.H-4
			tv.MoveTo(ax, ay)
			px := ax + 30 // toward the submenu on the right
			if !toward {
				px = ax - 30
			}
			tv.MoveTo(px, quit.Bounds.Y+4)
			step(tv, 320*time.Millisecond)
			_, stillOpen := tv.FindByRole(input.RoleMenuItem, "CSV")
			if toward && !stillOpen {
				t.Fatal("submenu closed while pointer was heading into it (safe triangle ignored)")
			}
			if !toward && stillOpen {
				t.Fatal("submenu stayed open although pointer moved away from it")
			}
			if toward {
				step(tv, 500*time.Millisecond)
				if _, ok := tv.FindByRole(input.RoleMenuItem, "CSV"); ok {
					t.Fatal("submenu never closed after the safe-triangle grace expired")
				}
			}
		})
	}
}

func TestToastStoreUpdateAndToasterTestID(t *testing.T) {
	t.Parallel()
	store := overlay.NewToastStore()
	id := store.Push(overlay.ToastSpec{Title: "Saving…", Duration: time.Second})
	store.Step(600 * time.Millisecond)
	if !store.Update(id, overlay.ToastSpec{Title: "Saved", Duration: time.Second}) {
		t.Fatal("Update of active toast returned false")
	}
	if store.Update(id+99, overlay.ToastSpec{Title: "x"}) {
		t.Fatal("Update of unknown toast returned true")
	}
	items := store.Items(nil)
	if len(items) != 1 || items[0].Spec.Title != "Saved" || items[0].Elapsed != 0 {
		t.Fatalf("after Update items=%+v, want Saved with Elapsed reset", items)
	}
	store.Step(600 * time.Millisecond)
	if store.Len() != 1 {
		t.Fatal("Update did not restart the countdown")
	}

	var titles []string
	tv := newOverlayTV(t, 320, 240, func(c *ui.Ctx) {
		overlay.Toaster(c, store, func(c *ui.Ctx, p overlay.ToastParts) {
			titles = append(titles, p.Item.Spec.Title)
			p.Handle.Size(ui.Px(120), ui.Px(30))
		}, overlay.ToasterOpts{TestID: "toasts"})
	})
	tv.MustFindByTestID(t, "toasts")
	if len(titles) == 0 || titles[len(titles)-1] != "Saved" {
		t.Fatalf("renderToast titles=%v", titles)
	}
}

// Regression: closing an instant modal Dialog via Escape enters a 1-frame hold
// so FocusTrap can restore focus. Neither the invisible panel nor its children
// may swallow clicks aimed at underlying controls immediately after Escape.
func TestDialogCloseDoesNotSwallowUnderlyingClick(t *testing.T) {
	t.Parallel()
	open := ui.NewState(true)
	bgClicks := 0
	dlgClicks := 0
	var triggerRef *ui.Ref
	tv := newOverlayTV(t, 320, 240, func(c *ui.Ctx) {
		triggerRef = ui.Use[ui.Ref](c)
		ui.Box(c).Fill().Center().Body(func() {
			ui.Box(c).Ref(triggerRef).Size(ui.Px(140), ui.Px(40)).Focusable().
				Access(ui.Access{Role: input.RoleButton, Label: "Underneath", TestID: "underneath"}).
				OnClick(func(*ui.InputEvent) { bgClicks++ })
			overlay.Dialog(c, open, func(c *ui.Ctx, d overlay.DialogParts) {
				d.Panel.Size(ui.Px(200), ui.Px(120)).Center().Body(func() {
					ui.Box(c).Size(ui.Px(140), ui.Px(40)).Focusable().
						Access(ui.Access{Role: input.RoleButton, Label: "Inner", TestID: "inner"}).
						OnClick(func(*ui.InputEvent) { dlgClicks++ })
				})
			}, overlay.DialogOpts{Label: "Instant Modal"})
		})
	})

	// Escape closes the instant modal dialog (entering the 1-frame focus-restore hold).
	tv.PressKey(input.KeyEscape)
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected Escape to close instant modal Dialog")
	}

	// Immediately click the underlying button at the center of the viewport (where
	// the dialog panel and inner button sat) without waiting extra frames.
	under := tv.MustFindByTestID(t, "underneath")
	tv.Click(under)
	tv.StepFrame(16 * time.Millisecond)
	if bgClicks != 1 || dlgClicks != 0 {
		t.Fatalf("underlying click after Escape: bgClicks=%d dlgClicks=%d, want 1, 0", bgClicks, dlgClicks)
	}
}
