package overlay_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestSubmenuHoverIntentAndContextMenuFlipControlled(t *testing.T) {
	t.Parallel()
	menuOpen := ui.NewState(true)
	ctxOpen := ui.NewState(false)
	var picked string
	spec := motion.TransitionSpec{Duration: 40 * time.Millisecond}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		menuItems := []overlay.MenuItem{
			{
				ID:    "share",
				Kind:  overlay.MenuSubmenu,
				Label: "Share",
				Children: []overlay.MenuItem{
					{ID: "email", Kind: overlay.MenuAction, Label: "Email"},
					{ID: "copy", Kind: overlay.MenuAction, Label: "Copy Link"},
				},
			},
			{ID: "delete", Kind: overlay.MenuAction, Label: "Delete"},
		}
		ctxItems := []overlay.MenuItem{
			{ID: "inspect", Kind: overlay.MenuAction, Label: "Inspect"},
			{ID: "reload", Kind: overlay.MenuAction, Label: "Reload"},
		}

		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.Menu(c.KeyStr("m"), menuOpen, menuItems,
				func(c *ui.Ctx, h ui.Handle, _ bool) {
					h.Pos(20, 20).Size(ui.Px(80), ui.Px(26))
				},
				func(c *ui.Ctx, h ui.Handle, item overlay.MenuItem, st overlay.MenuRenderItemState) {
					h.TestID("item-" + item.ID).Size(ui.Px(100), ui.Px(26)).Body(func() {
						ui.Text(c, item.Label, text.Style{Size: 12})
					})
				},
				overlay.MenuOpts{
					Transition: spec,
					RenderContainer: func(c *ui.Ctx, h ui.Handle, _ ui.PresenceState) {
						h.Size(ui.Px(110), ui.Hug)
					},
				},
			)

			overlay.ContextMenu(c.KeyStr("ctx"), ctxItems,
				func(c *ui.Ctx, h ui.Handle) {
					h.TestID("ctx-target").Pos(20, 120).Size(ui.Px(300), ui.Px(120))
				},
				func(c *ui.Ctx, h ui.Handle, item overlay.MenuItem, _ overlay.MenuRenderItemState) {
					h.TestID("ctx-" + item.ID).Size(ui.Px(100), ui.Px(28)).Body(func() {
						ui.Text(c, item.Label, text.Style{Size: 12})
					})
				},
				overlay.ContextMenuOpts{
					Open:       ctxOpen,
					Label:      "Ctx",
					Transition: spec,
					RenderContainer: func(c *ui.Ctx, h ui.Handle, _ ui.PresenceState) {
						h.Size(ui.Px(110), ui.Hug)
					},
					OnSelect: func(it overlay.MenuItem) { picked = it.ID },
				},
			)
		})
	}, uitest.TestViewOptions{Width: 340, Height: 260, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Hover Share submenu -> submenu opens.
	shareItem := tv.MustFindByTestID(t, "item-share")
	tv.Hover(shareItem)
	tv.Settle(20)
	emailItem := tv.MustFindByTestID(t, "item-email")

	// Move diagonally/briefly across Delete sibling (<220ms) then into submenu item -> submenu MUST stay open!
	delItem := tv.MustFindByTestID(t, "item-delete")
	tv.Hover(delItem)
	tv.StepFrame(50 * time.Millisecond)
	tv.MustFindByTestID(t, "item-email")
	tv.Hover(emailItem)
	tv.StepFrame(300 * time.Millisecond)
	tv.MustFindByTestID(t, "item-email") // still open because hovering submenu cancelled close!

	// Move back onto sibling Delete and rest >220ms -> submenu closes after grace period!
	tv.Hover(delItem)
	for range 8 {
		tv.StepFrame(40 * time.Millisecond)
	}
	tv.Settle(20)
	if _, ok := tv.FindByTestID("item-email"); ok {
		t.Fatal("expected submenu closed after resting on sibling past grace delay")
	}

	// Dismiss top menu, then right-click near bottom-right corner of ContextMenu -> NoFlip=false keeps menu inside viewport!
	menuOpen.Set(false)
	tv.Settle(20)
	tv.RightClickAt(310, 235)
	tv.Settle(20)
	if !ctxOpen.Peek() {
		t.Fatal("expected controlled ContextMenu Open state true after right click")
	}
	insp := tv.MustFindByTestID(t, "ctx-inspect")
	if insp.Bounds.X+insp.Bounds.W > 340 || insp.Bounds.Y+insp.Bounds.H > 260 {
		t.Fatalf("ContextMenu overflowed viewport despite NoFlip=false: bounds=%+v", insp.Bounds)
	}
	tv.Click(insp)
	if picked != "inspect" {
		t.Fatalf("picked = %q, want inspect", picked)
	}
}

func TestDialogInitialFocusAndModalExemptToaster(t *testing.T) {
	t.Parallel()
	dlgOpen := ui.NewState(false)
	store := overlay.NewToastStore()
	dismissClicks := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.Dialog(c.KeyStr("dlg"), dlgOpen,
				func(c *ui.Ctx, d overlay.DialogParts) {
					d.Panel.Size(ui.Px(220), ui.Px(120)).Body(func() {
						fh := ui.Box(c.KeyStr("dlg-field")).TestID("dlg-field").Focusable().Size(ui.Px(120), ui.Px(28))
						d.SetInitialFocus(fh.Key())
					})
				},
				overlay.DialogOpts{
					Label: "Rename",
				},
			)

			overlay.Toaster(c.KeyStr("toaster"), store,
				func(c *ui.Ctx, h ui.Handle, item overlay.ToastItem, _ ui.PresenceState, dismiss func()) {
					h.TestID("toast-card").Size(ui.Px(180), ui.Px(40)).Body(func() {
						ui.Row(c.KeyStr("dismiss")).TestID("toast-dismiss").Focusable().Size(ui.Px(60), ui.Px(24)).OnClick(func(*ui.InputEvent) {
							dismissClicks++
							dismiss()
						})
					})
				},
			)
		})
	}, uitest.TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Open modal Dialog with InitialFocus -> focuses dlg-field rather than panel.
	dlgOpen.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	field := tv.MustFindByTestID(t, "dlg-field")
	if fk, _ := tv.View.FocusedKey(); fk != field.Key {
		t.Fatalf("InitialFocus failed: focused=%v, want %v", fk, field.Key)
	}

	// Push toast while modal Dialog is open -> toast stays AT-visible AND dismiss button stays clickable!
	store.Push(overlay.ToastSpec{Title: "Saved!", Severity: overlay.ToastInfo})
	tv.StepFrame(16 * time.Millisecond)

	tree := tv.AccessTree()
	hasToastAX := false
	for _, n := range tree.Nodes {
		if n.Role == input.RoleStatus && n.Label == "Saved!" {
			hasToastAX = true
			break
		}
	}
	if !hasToastAX {
		t.Fatal("expected Toaster Status node exposed in AccessTree even while modal Dialog is open")
	}

	tv.ClickTestID(t, "toast-dismiss")
	tv.StepFrame(16 * time.Millisecond)
	if dismissClicks != 1 || !dlgOpen.Peek() {
		t.Fatalf("expected toast dismiss click without closing modal dialog: dismissClicks=%d dlgOpen=%v", dismissClicks, dlgOpen.Peek())
	}
}
