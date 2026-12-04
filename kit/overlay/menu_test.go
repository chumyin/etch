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

func TestMenuHeterogeneousItemsNavigationTypeaheadAndSubmenu(t *testing.T) {
	open := ui.NewState(false)
	gridChecked := ui.NewState(false)
	zoomMode := ui.NewState("100%")
	var picked []string
	var trigKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		chk := gridChecked.Get(c)
		zm := zoomMode.Get(c)
		items := []overlay.MenuItem{
			{ID: "hdr", Kind: overlay.MenuGroup, GroupLabel: "View"},
			{ID: "grid", Kind: overlay.MenuCheckbox, Label: "Show Grid", Checked: chk, Shortcut: "⌘G", OnSelect: func() { gridChecked.Set(!chk) }},
			{ID: "sep1", Kind: overlay.MenuSeparator},
			{ID: "dis", Kind: overlay.MenuAction, Label: "Disabled Action", Disabled: true},
			{ID: "z100", Kind: overlay.MenuRadio, Label: "Zoom 100%", Checked: zm == "100%", OnSelect: func() { zoomMode.Set("100%") }},
			{ID: "z200", Kind: overlay.MenuRadio, Label: "Zoom 200%", Checked: zm == "200%", OnSelect: func() { zoomMode.Set("200%") }},
			{
				ID:    "export",
				Kind:  overlay.MenuSubmenu,
				Label: "Export",
				Children: []overlay.MenuItem{
					{ID: "csv", Kind: overlay.MenuAction, Label: "CSV"},
					{ID: "pdf", Kind: overlay.MenuAction, Label: "PDF"},
				},
			},
			{ID: "quit", Kind: overlay.MenuAction, Label: "Quit"},
		}

		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.Menu(c.KeyStr("viewMenu"), open, items,
				func(c *ui.Ctx, h ui.Handle, _ bool) {
					trigKey = h.Key()
					h.Pos(20, 10).Size(ui.Px(90), ui.Px(28)).Body(func() {
						ui.Text(c, "View", text.Style{Size: 13})
					})
				},
				func(c *ui.Ctx, h ui.Handle, item overlay.MenuItem, st overlay.MenuRenderItemState) {
					switch item.Kind {
					case overlay.MenuSeparator:
						h.Size(ui.Fill, ui.Px(4))
					case overlay.MenuGroup:
						h.Size(ui.Fill, ui.Px(20)).Body(func() {
							ui.Text(c, item.GroupLabel, text.Style{Size: 11})
						})
					default:
						h.Size(ui.Fill, ui.Px(26)).Body(func() {
							ui.Text(c, item.Label, text.Style{Size: 13})
						})
					}
					_ = st
				},
				overlay.MenuOpts{
					Label: "View Menu",
					RenderContainer: func(c *ui.Ctx, h ui.Handle, st ui.PresenceState) {
						h.Size(ui.Px(160), ui.Hug).Opacity(st.Progress)
					},
					OnSelect: func(it overlay.MenuItem) {
						picked = append(picked, it.ID)
					},
				},
			)
		})
	}, uitest.TestViewOptions{Width: 420, Height: 320, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Open via keyboard ArrowDown on trigger -> focuses first enabled item ("Show Grid", skipping Group header).
	tv.View.Focus(trigKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("expected ArrowDown on trigger to open Menu")
	}

	// Verify Accessibility roles: RoleMenu, RoleHeading, RoleSeparator, RoleMenuItemCheckBox, RoleMenuItemRadio, RoleMenuItem.
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		var hasMenu, hasCheckbox, hasRadio, hasSep, hasSubTrigger bool
		for i := range tree.Nodes {
			n := tree.Nodes[i]
			switch n.Role {
			case input.RoleMenu:
				hasMenu = true
			case input.RoleMenuItemCheckBox:
				hasCheckbox = true
			case input.RoleMenuItemRadio:
				hasRadio = true
			case input.RoleSeparator:
				hasSep = true
			case input.RoleMenuItem:
				if n.HasPopup == input.PopupMenu && n.Label == "Export" {
					hasSubTrigger = true
				}
			}
		}
		if !hasMenu || !hasCheckbox || !hasRadio || !hasSep || !hasSubTrigger {
			t.Fatalf("missing expected access roles: menu=%v chk=%v rad=%v sep=%v sub=%v",
				hasMenu, hasCheckbox, hasRadio, hasSep, hasSubTrigger)
		}
	}

	// Space toggles checkbox ("Show Grid") and keeps menu open (CloseOnSelect defaults false for checkbox).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if !gridChecked.Peek() || !open.Peek() {
		t.Fatalf("checkbox toggle: checked=%v open=%v, want true, true", gridChecked.Peek(), open.Peek())
	}

	// ArrowDown from "Show Grid" skips Separator AND Disabled Action -> lands on "Zoom 100%"!
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	// ArrowDown once more -> "Zoom 200%". Enter selects it and stays open.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if zoomMode.Peek() != "200%" || !open.Peek() {
		t.Fatalf("radio select: zoom=%q open=%v, want 200%%, true", zoomMode.Peek(), open.Peek())
	}

	// Typeahead "ex" jumps to "Export" submenu; ArrowRight opens submenu and focuses "CSV".
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyE, Timestamp: 100 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyX, Timestamp: 150 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)

	// Verify 2 RoleMenu nodes exist (parent + submenu).
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		menus := 0
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleMenu {
				menus++
			}
		}
		if menus != 2 {
			t.Fatalf("expected 2 open RoleMenu nodes (parent + submenu), got %d", menus)
		}
	}

	// ArrowLeft closes ONLY submenu, returning focus to "Export" in parent menu.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		menus := 0
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleMenu {
				menus++
			}
		}
		if menus != 1 {
			t.Fatalf("expected ArrowLeft to close submenu leaving 1 RoleMenu, got %d", menus)
		}
	}

	// Re-open submenu via Enter, ArrowDown to "PDF", Enter selects "pdf" and closes entire menu tree!
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected selecting action in submenu to close entire menu")
	}
	if len(picked) == 0 || picked[len(picked)-1] != "pdf" {
		t.Fatalf("picked=%v, want last 'pdf'", picked)
	}
	if !tv.View.IsFocused(trigKey) {
		t.Fatal("expected focus restored to Menu trigger on selection close")
	}
}

func TestContextMenuSecondaryClickAndKeyboard(t *testing.T) {
	var picked string
	var targetKey ui.NodeKey
	spec := motion.TransitionSpec{Duration: 60 * time.Millisecond}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		items := []overlay.MenuItem{
			{ID: "copy", Kind: overlay.MenuAction, Label: "Copy"},
			{ID: "paste", Kind: overlay.MenuAction, Label: "Paste"},
		}
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.ContextMenu(c.KeyStr("ctx"), items,
				func(c *ui.Ctx, h ui.Handle) {
					targetKey = h.Key()
					h.Pos(30, 30).Size(ui.Px(200), ui.Px(140))
				},
				func(c *ui.Ctx, h ui.Handle, item overlay.MenuItem, _ overlay.MenuRenderItemState) {
					h.Size(ui.Fill, ui.Px(28)).Body(func() {
						ui.Text(c, item.Label, text.Style{Size: 13})
					})
				},
				overlay.ContextMenuOpts{
					Label:      "Canvas context",
					Transition: spec,
					RenderContainer: func(c *ui.Ctx, h ui.Handle, st ui.PresenceState) {
						h.Size(ui.Px(110), ui.Hug).Opacity(st.Progress)
					},
					OnSelect: func(it overlay.MenuItem) { picked = it.ID },
				},
			)
		})
	}, uitest.TestViewOptions{Width: 360, Height: 260, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Right-click (Button=2) at (120, 90) opens context menu at (120, 90).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 120, Y: 90})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 120, Y: 90, Button: 2, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 120, Y: 90, Button: 2})
	tv.Settle(30)

	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		var menuNode *input.AccessNode
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleMenu {
				menuNode = &tree.Nodes[i]
				break
			}
		}
		if menuNode == nil {
			t.Fatal("expected ContextMenu RoleMenu on secondary click")
		}
		if menuNode.Bounds.X < 119 || menuNode.Bounds.X > 121 || menuNode.Bounds.Y < 89 || menuNode.Bounds.Y > 91 {
			t.Fatalf("expected ContextMenu at (120, 90), got bounds=%+v", menuNode.Bounds)
		}
	}

	// Click "Paste" (second item at y=90+28..146).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 150, Y: 130})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 150, Y: 130, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 150, Y: 130, Button: 0})
	tv.Settle(30)
	if picked != "paste" {
		t.Fatalf("picked=%q, want paste", picked)
	}
	if tv.Harness.Surface.Scene().Layers().LiveCount() != 1 {
		t.Fatalf("expected ContextMenu closed back to 1 layer, got %d", tv.Harness.Surface.Scene().Layers().LiveCount())
	}

	// Shift+F10 on focused target opens ContextMenu via keyboard.
	tv.View.Focus(targetKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyF10, Mods: input.ModShift})
	tv.Settle(30)
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		found := false
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleMenu {
				found = true
			}
		}
		if !found {
			t.Fatal("expected Shift+F10 to open ContextMenu")
		}
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	tv.Settle(30)
	if !tv.View.IsFocused(targetKey) {
		t.Fatal("expected Escape on ContextMenu to restore focus to target")
	}
}

func TestMenuBarRovingAndHoverSwitch(t *testing.T) {
	var openSec int = -1
	var selected string
	var secKeys [3]ui.NodeKey

	sections := []overlay.MenuBarSection{
		{ID: "file", Label: "File", Items: []overlay.MenuItem{
			{ID: "new", Kind: overlay.MenuAction, Label: "New"},
		}},
		{ID: "edit", Label: "Edit", Items: []overlay.MenuItem{
			{ID: "undo", Kind: overlay.MenuAction, Label: "Undo"},
		}},
		{ID: "help", Label: "Help", Disabled: true},
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.MenuBar(c.KeyStr("bar"), sections,
				func(c *ui.Ctx, h ui.Handle, sec overlay.MenuBarSection, _ bool, idx int) {
					secKeys[idx] = h.Key()
					h.Size(ui.Px(70), ui.Px(28)).Body(func() {
						ui.Text(c, sec.Label, text.Style{Size: 13})
					})
				},
				func(c *ui.Ctx, h ui.Handle, item overlay.MenuItem, _ overlay.MenuRenderItemState) {
					h.Size(ui.Fill, ui.Px(26)).Body(func() {
						ui.Text(c, item.Label, text.Style{Size: 13})
					})
				},
				overlay.MenuBarOpts{
					Label: "App menu",
					RenderContainer: func(c *ui.Ctx, h ui.Handle, _ ui.PresenceState) {
						h.Size(ui.Px(120), ui.Hug)
					},
					OnOpenChange: func(idx int) { openSec = idx },
					OnSelect:     func(sec overlay.MenuBarSection, it overlay.MenuItem) { selected = sec.ID + ":" + it.ID },
				},
			).Size(ui.Hug, ui.Px(28))
		})
	}, uitest.TestViewOptions{Width: 360, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Verify RoleMenuBar exists.
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		foundBar := false
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RoleMenuBar {
				foundBar = true
			}
		}
		if !foundBar {
			t.Fatal("expected RoleMenuBar node")
		}
	}

	// Click File (x=35, y=14) -> opens section 0.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 35, Y: 14})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 35, Y: 14, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 35, Y: 14})
	tv.StepFrame(16 * time.Millisecond)
	if openSec != 0 {
		t.Fatalf("openSec=%d, want 0", openSec)
	}

	// Hover Edit (x=105, y=14) while File is open -> immediately switches to section 1!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 105, Y: 14})
	tv.StepFrame(16 * time.Millisecond)
	if openSec != 1 {
		t.Fatalf("hover-switch openSec=%d, want 1", openSec)
	}

	// ArrowLeft inside Edit's menu switches back to File (section 0), ArrowRight skips disabled Help? No, Loops back or goes to File!
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.StepFrame(16 * time.Millisecond)
	if openSec != 0 {
		t.Fatalf("ArrowLeft in open menuBar menu: openSec=%d, want 0", openSec)
	}

	// Enter activates "New" -> selected="file:new", openSec=-1.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if selected != "file:new" || openSec != -1 {
		t.Fatalf("selected=%q openSec=%d, want file:new, -1", selected, openSec)
	}

	// Roving ArrowRight on closed bar from File skips disabled Help? From File -> Edit; from Edit -> loops to File (skipping disabled Help).
	tv.View.Focus(secKeys[0])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !tv.View.IsFocused(secKeys[1]) {
		t.Fatal("expected ArrowRight to focus Edit")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !tv.View.IsFocused(secKeys[0]) {
		t.Fatal("expected ArrowRight from Edit to skip disabled Help and loop to File")
	}
}
