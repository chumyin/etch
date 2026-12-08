package nav_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTabsHorizontalAutomaticSkipDisabledARIAAndZeroParentRebuild(t *testing.T) {
	t.Parallel()
	items := []string{"Overview", "Billing", "Security", "Audit"}
	active := ui.NewState("Overview")
	rootBuilds := 0
	var tabRefs [4]*ui.Ref
	var changes []string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		ui.Col(c).Size(ui.Px(400), ui.Px(200)).Body(func() {
			nav.Tabs(c, active, items, func(c *ui.Ctx, api nav.TabsAPI[string]) {
				api.TabList(c, func(renderTabs func(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState))) {
					renderTabs(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
						tabRefs[st.Index] = ui.UseRef(c)
						h.Ref(tabRefs[st.Index]).Size(ui.Px(90), ui.Px(32)).Body(func() {
							ui.Text(c, item, text.Style{Size: 13})
							if st.Selected {
								ui.Box(c).FLIP(1).Size(ui.Px(20), ui.Px(2))
							}
						})
					})
				}).Gap(4)

				for _, item := range items {
					api.Panel(c, item, func(c *ui.Ctx, h ui.Handle, _ nav.TabPanelState) {
						ui.Box(c).Size(ui.Px(360), ui.Px(80)).Body(func() {
							ui.Text(c, "Panel:"+item, text.Style{Size: 14})
						})
					})
				}
			}, nav.TabsOpts[string]{
				Label:        "Settings",
				ItemDisabled: func(s string) bool { return s == "Billing" },
				ItemLabel:    func(s string) string { return s + " Label" },
				OnChange:     func(s string) { changes = append(changes, s) },
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Verify ARIA RoleTabList, RoleTab (Selected/Checked/PosInSet/SetSize/Controls), RoleTabPanel.
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree")
	}
	var tabListFound bool
	var activeTabNode, disabledTabNode, activePanelNode input.AccessNode
	var panelCount int
	for _, n := range tree.Nodes {
		switch n.Role {
		case input.RoleTabList:
			tabListFound = true
			if n.Label != "Settings" || n.States&input.AccessHorizontal == 0 {
				t.Fatalf("unexpected RoleTabList node: %+v", n)
			}
		case input.RoleTab:
			if n.Label == "Overview Label" {
				activeTabNode = n
			} else if n.Label == "Billing Label" {
				disabledTabNode = n
			}
		case input.RoleTabPanel:
			panelCount++
			activePanelNode = n
		}
	}
	if !tabListFound {
		t.Fatal("missing RoleTabList in AccessTree")
	}
	if panelCount != 1 || activePanelNode.Label != "Overview Label" {
		t.Fatalf("expected 1 active RoleTabPanel 'Overview Label', got count=%d node=%+v", panelCount, activePanelNode)
	}
	if activeTabNode.States&(input.AccessSelected|input.AccessChecked) != (input.AccessSelected | input.AccessChecked) {
		t.Fatalf("active tab missing AccessSelected|AccessChecked: %+v", activeTabNode)
	}
	if activeTabNode.PosInSet != 1 || activeTabNode.SetSize != 4 {
		t.Fatalf("active tab PosInSet/SetSize = %d/%d, want 1/4", activeTabNode.PosInSet, activeTabNode.SetSize)
	}
	if !slices.Equal(activeTabNode.Controls, []uint64{activePanelNode.ID}) {
		t.Fatalf("active tab Controls = %v, want [%d]", activeTabNode.Controls, activePanelNode.ID)
	}
	if disabledTabNode.States&input.AccessDisabled == 0 {
		t.Fatalf("expected disabled tab to have AccessDisabled: %+v", disabledTabNode)
	}

	// ArrowRight from Overview (0) skips disabled Billing (1) -> selects Security (2).
	tabRefs[0].Focus()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.Settle(60)
	if active.Peek() != "Security" {
		t.Fatalf("ArrowRight active = %q, want Security", active.Peek())
	}
	if !tabRefs[2].IsFocused() {
		t.Fatal("expected focus to move to Security tab (index 2)")
	}

	// ArrowRight -> Audit (3), then Loop ArrowRight -> Overview (0).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.Settle(60)
	if active.Peek() != "Audit" {
		t.Fatalf("ArrowRight active = %q, want Audit", active.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.Settle(60)
	if active.Peek() != "Overview" {
		t.Fatalf("loop ArrowRight active = %q, want Overview", active.Peek())
	}

	// End -> Audit (3), Home -> Overview (0).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	tv.Settle(60)
	if active.Peek() != "Audit" {
		t.Fatalf("End active = %q, want Audit", active.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	tv.Settle(60)
	if active.Peek() != "Overview" {
		t.Fatalf("Home active = %q, want Overview", active.Peek())
	}

	// Typeahead "sec" -> Security.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyS, Timestamp: 100 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyE, Timestamp: 150 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyC, Timestamp: 200 * time.Millisecond})
	tv.Settle(60)
	if active.Peek() != "Security" {
		t.Fatalf("Typeahead 'sec' active = %q, want Security", active.Peek())
	}

	// Switching tabs must NOT rebuild parent scope.
	if rootBuilds != 1 {
		t.Fatalf("tab switches rebuilt parent scope: rootBuilds=%d, want 1", rootBuilds)
	}
	if len(changes) == 0 {
		t.Fatal("expected OnChange callbacks on tab switches")
	}
}

func TestTabsVerticalManualActivationAndClick(t *testing.T) {
	t.Parallel()
	items := []string{"First", "Second", "Third"}
	active := ui.NewState("First")
	var tabRefs [3]*ui.Ref
	var focusedStates [3]bool

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		nav.Tabs(c, active, items, func(c *ui.Ctx, api nav.TabsAPI[string]) {
			api.TabList(c, func(renderTabs func(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState))) {
				renderTabs(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
					tabRefs[st.Index] = ui.UseRef(c)
					focusedStates[st.Index] = st.Focused
					h.Ref(tabRefs[st.Index]).Size(ui.Px(100), ui.Px(30))
				})
			})
			for _, item := range items {
				api.Panel(c, item, func(c *ui.Ctx, h ui.Handle, _ nav.TabPanelState) {
					ui.Box(c).Size(ui.Px(100), ui.Px(40))
				})
			}
		}, nav.TabsOpts[string]{
			Orientation: focus.Vertical,
			Activation:  nav.TabManual,
		})
	}, uitest.TestViewOptions{Width: 240, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Verify RoleTabList has AccessVertical.
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		found := false
		for _, n := range tree.Nodes {
			if n.Role == input.RoleTabList && n.States&input.AccessVertical != 0 {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("expected RoleTabList with AccessVertical")
		}
	}

	// Focus First, press ArrowDown -> moves focus to Second without changing active.
	tabRefs[0].Focus()
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	if !tabRefs[1].IsFocused() {
		t.Fatal("ArrowDown in vertical Tabs did not move focus to Second")
	}
	if active.Peek() != "First" {
		t.Fatalf("TabManual ArrowDown changed active to %q, want First", active.Peek())
	}
	if !focusedStates[1] {
		t.Fatal("expected TabState.Focused == true for focused tab index 1")
	}

	// ArrowRight in vertical mode is ignored.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !tabRefs[1].IsFocused() {
		t.Fatal("ArrowRight should not move focus in vertical Tabs")
	}

	// KeySpace activates Second in manual mode.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if active.Peek() != "Second" {
		t.Fatalf("Space in TabManual active = %q, want Second", active.Peek())
	}

	// Clicking Third (y = 60..90) activates Third.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 75})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 75, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 75})
	tv.StepFrame(16 * time.Millisecond)
	if active.Peek() != "Third" {
		t.Fatalf("click in TabManual active = %q, want Third", active.Peek())
	}
}

func TestTabsKeepMountedAndPresenceTransition(t *testing.T) {
	t.Parallel()
	// Part 1: KeepMounted preserves inner panel state across tab switches.
	items := []string{"A", "B"}
	activeKM := ui.NewState("A")
	var panelCounters [2]*ui.State[int]

	tvKM, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(200), ui.Px(140)).Body(func() {
			nav.Tabs(c, activeKM, items, func(c *ui.Ctx, api nav.TabsAPI[string]) {
				api.TabList(c, func(renderTabs func(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState))) {
					renderTabs(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
						h.Size(ui.Px(80), ui.Px(30))
					})
				})
				for i, item := range items {
					idx := i
					api.Panel(c, item, func(c *ui.Ctx, h ui.Handle, _ nav.TabPanelState) {
						cnt := ui.Use(c, func() *ui.State[int] { return ui.NewState(0) })
						panelCounters[idx] = cnt
						ui.Box(c).Size(ui.Px(160), ui.Px(60)).OnClick(func(*ui.InputEvent) {
							cnt.Set(cnt.Peek() + 1)
						})
					})
				}
			}, nav.TabsOpts[string]{KeepMounted: true})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView KeepMounted: %v", err)
	}
	defer tvKM.Close()
	tvKM.Harness.SetAccessibility(true)
	tvKM.StepFrame(0)

	// Click inside Panel A (y=50) to increment Panel A's local state.
	tvKM.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 50})
	tvKM.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 50, Clicks: 1})
	tvKM.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 50})
	tvKM.StepFrame(16 * time.Millisecond)
	if panelCounters[0].Peek() != 1 {
		t.Fatalf("Panel A counter = %d, want 1", panelCounters[0].Peek())
	}

	// Switch to B, verify only Panel B is in AccessTree, click Panel B at y=50, switch back to A.
	activeKM.Set("B")
	tvKM.StepFrame(16 * time.Millisecond)
	if tree, _ := tvKM.Harness.AccessTree(); tree != nil {
		var panels []string
		for _, n := range tree.Nodes {
			if n.Role == input.RoleTabPanel {
				panels = append(panels, n.Label)
			}
		}
		if !slices.Equal(panels, []string{"B"}) {
			t.Fatalf("KeepMounted active B RoleTabPanels = %v, want [B]", panels)
		}
	}
	tvKM.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 50})
	tvKM.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 50, Clicks: 1})
	tvKM.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 50})
	tvKM.StepFrame(16 * time.Millisecond)
	if panelCounters[1].Peek() != 1 {
		t.Fatalf("Panel B counter = %d, want 1", panelCounters[1].Peek())
	}

	activeKM.Set("A")
	tvKM.StepFrame(16 * time.Millisecond)
	if panelCounters[0].Peek() != 1 || panelCounters[1].Peek() != 1 {
		t.Fatalf("KeepMounted lost state: A=%d B=%d", panelCounters[0].Peek(), panelCounters[1].Peek())
	}

	// Part 2: Non-KeepMounted with Transition animates exit via ChannelBank and unmounts on settle.
	activeTr := ui.NewState("One")
	var lastExiting bool
	var lastProg ui.Float
	tvTr, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(200), ui.Px(140)).Body(func() {
			nav.Tabs(c, activeTr, []string{"One", "Two"}, func(c *ui.Ctx, api nav.TabsAPI[string]) {
				api.TabList(c, func(renderTabs func(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState))) {
					renderTabs(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
						h.Size(ui.Px(80), ui.Px(30))
					})
				})
				for _, item := range []string{"One", "Two"} {
					api.Panel(c, item, func(c *ui.Ctx, h ui.Handle, st nav.TabPanelState) {
						h.BindOpacity(st.Progress)
						if item == "One" {
							lastExiting = st.Exiting
							lastProg = st.Progress
						}
						ui.Box(c).Size(ui.Px(160), ui.Px(60))
					})
				}
			}, nav.TabsOpts[string]{
				Transition: ui.TransitionSpec{Duration: 150 * time.Millisecond},
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView Transition: %v", err)
	}
	defer tvTr.Close()
	tvTr.StepFrame(0)
	if n := tvTr.View.Surface().ChannelBank().ActiveChannelCount; n != 0 {
		t.Fatalf("initial Tabs transition ActiveChannelCount = %d, want 0", n)
	}
	activeTr.Set("Two")
	tvTr.StepFrame(16 * time.Millisecond)
	if !lastExiting {
		t.Fatalf("expected One Exiting=true during switch to Two, prog=%v", lastProg.Value())
	}
	if n := tvTr.View.Surface().ChannelBank().ActiveChannelCount; n == 0 {
		t.Fatal("expected active ChannelBank channels during Tabs panel switch")
	}
	tvTr.Settle(60)
	if n := tvTr.View.Surface().ChannelBank().ActiveChannelCount; n != 0 {
		t.Fatalf("after settle Tabs ActiveChannelCount = %d, want 0", n)
	}
}

func TestToolbarHeterogeneousRovingAndSeparatorARIA(t *testing.T) {
	t.Parallel()
	boldClicks := 0
	customClicks := 0
	var rBold, rItalic, rCustom *ui.Ref
	var kRoot, kSibling ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(360), ui.Px(120)).Body(func() {
			tb := nav.Toolbar(c, nav.ToolbarOpts{
				Label: "Formatting",
			}, func(tb *nav.ToolbarScope) {
				rBold = ui.UseRef(c)
				tb.Item(c, control.Button(c, func() { boldClicks++ })).Ref(rBold).Size(ui.Px(60), ui.Px(30))

				// Disabled button must be skipped by roving navigation.
				tb.Item(c, control.Button(c, nil, control.ButtonOpts{Disabled: true}), true).Size(ui.Px(60), ui.Px(30))

				rItalic = ui.UseRef(c)
				tb.Item(c, control.Button(c, func() {})).Ref(rItalic).Size(ui.Px(60), ui.Px(30))

				tb.Separator(c).Size(ui.Px(1), ui.Px(20))

				rCustom = ui.UseRef(c)
				tb.Item(c, ui.Box(c).OnClick(func(*ui.InputEvent) { customClicks++ })).Ref(rCustom).Size(ui.Px(60), ui.Px(30))
			}).Gap(4).PadAll(4)
			kRoot = tb.Key()

			// Sibling after Toolbar must not inherit Toolbar's key.
			sib := ui.Box(c).Size(ui.Px(40), ui.Px(20))
			kSibling = sib.Key()
		})
	}, uitest.TestViewOptions{Width: 360, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if kRoot == 0 || kRoot == kSibling {
		t.Fatalf("expected non-zero distinct toolbar root key, got root=%d sibling=%d", kRoot, kSibling)
	}

	// Verify RoleToolbar (AccessHorizontal) + RoleSeparator (AccessVertical).
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var toolbarFound, sepFound bool
	for _, n := range tree.Nodes {
		if n.Role == input.RoleToolbar && n.Label == "Formatting" && n.States&input.AccessHorizontal != 0 {
			toolbarFound = true
		}
		if n.Role == input.RoleSeparator && n.States&input.AccessVertical != 0 {
			sepFound = true
		}
	}
	if !toolbarFound || !sepFound {
		t.Fatalf("expected RoleToolbar(Horizontal) & RoleSeparator(Vertical): toolbar=%v sep=%v", toolbarFound, sepFound)
	}

	// Focus bold, verify kit.Button Enter works.
	rBold.Focus()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	if boldClicks != 1 {
		t.Fatalf("boldClicks = %d, want 1", boldClicks)
	}

	// ArrowRight skips disabledBtn -> italic; ArrowRight skips separator -> custom; ArrowRight loops -> bold.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !rItalic.IsFocused() {
		t.Fatal("ArrowRight from bold did not focus italic (skipping disabled)")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !rCustom.IsFocused() {
		t.Fatal("ArrowRight from italic did not focus custom (skipping separator)")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !rBold.IsFocused() {
		t.Fatal("Loop ArrowRight from custom did not wrap to bold")
	}

	// End -> custom; Home -> bold; ArrowLeft wraps -> custom.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	tv.StepFrame(16 * time.Millisecond)
	if !rCustom.IsFocused() {
		t.Fatal("End did not focus custom")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	tv.StepFrame(16 * time.Millisecond)
	if !rBold.IsFocused() {
		t.Fatal("Home did not focus bold")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.StepFrame(16 * time.Millisecond)
	if !rCustom.IsFocused() {
		t.Fatal("Loop ArrowLeft from bold did not wrap to custom")
	}

	// Clicking custom box fires its OnClick handler.
	// Layout x: padLeft(4) + bold(60) + gap(4) + disabled(60) + gap(4) + italic(60) + gap(4) + sep(1) + gap(4) = 201..261, y=4..34.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 220, Y: 18})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 220, Y: 18, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 220, Y: 18})
	tv.StepFrame(16 * time.Millisecond)
	if customClicks != 1 {
		t.Fatalf("customClicks = %d, want 1", customClicks)
	}

	// Vertical toolbar + horizontal separator ARIA check.
	tvV, err := uitest.NewTestView(func(c *ui.Ctx) {
		nav.Toolbar(c, nav.ToolbarOpts{Orientation: focus.Vertical, Label: "Tools"}, func(tb *nav.ToolbarScope) {
			tb.Item(c, ui.Box(c)).Size(ui.Px(30), ui.Px(30))
			tb.Separator(c).Size(ui.Px(20), ui.Px(1))
			tb.Item(c, ui.Box(c)).Size(ui.Px(30), ui.Px(30))
		})
	}, uitest.TestViewOptions{Width: 100, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView vertical toolbar: %v", err)
	}
	defer tvV.Close()
	tvV.Harness.SetAccessibility(true)
	tvV.StepFrame(0)

	if treeV, _ := tvV.Harness.AccessTree(); treeV != nil {
		var tbV, sepH bool
		for _, n := range treeV.Nodes {
			if n.Role == input.RoleToolbar && n.States&input.AccessVertical != 0 {
				tbV = true
			}
			if n.Role == input.RoleSeparator && n.States&input.AccessHorizontal != 0 {
				sepH = true
			}
		}
		if !tbV || !sepH {
			t.Fatalf("expected RoleToolbar(Vertical) & RoleSeparator(Horizontal): tb=%v sep=%v", tbV, sepH)
		}
	}
}

func TestBreadcrumbCurrentPageSeparatorsNavigationAndZeroRootLeak(t *testing.T) {
	t.Parallel()
	crumbs := []string{"Home", "Projects", "Etch"}
	sepCalls := 0
	var navCalls []string
	var itemRefs [3]*ui.Ref
	var bcKey, nextSibKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		sepCalls = 0
		ui.Col(c).Size(ui.Px(320), ui.Px(100)).Body(func() {
			bc := nav.Breadcrumb(c, crumbs, func(c *ui.Ctx, h ui.Handle, item string, st nav.BreadcrumbItemState) {
				itemRefs[st.Index] = ui.UseRef(c)
				h.Ref(itemRefs[st.Index]).Size(ui.Px(70), ui.Px(24)).Body(func() {
					ui.Text(c, item, text.Style{Size: 12})
				})
			}, nav.BreadcrumbOpts[string]{
				OnNavigate: func(item string, idx int) {
					navCalls = append(navCalls, item)
				},
				RenderSeparator: func(c *ui.Ctx, idx int) {
					sepCalls++
					ui.Text(c, "/", text.Style{Size: 12})
				},
			})
			bcKey = bc.Key()

			// Sibling after Breadcrumb must not leak Breadcrumb's key.
			sib := ui.Box(c).Size(ui.Px(20), ui.Px(20))
			nextSibKey = sib.Key()
		})
	}, uitest.TestViewOptions{Width: 320, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if sepCalls != len(crumbs)-1 {
		t.Fatalf("separator render count = %d, want %d", sepCalls, len(crumbs)-1)
	}
	if bcKey == 0 || bcKey == nextSibKey {
		t.Fatalf("unexpected bcKey=%d nextSibKey=%d", bcKey, nextSibKey)
	}

	// Verify ARIA: RoleNavigation("Breadcrumb"), RoleLink on items, CurrentPage on last item only.
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var navFound bool
	var links []input.AccessNode
	for _, n := range tree.Nodes {
		if n.Role == input.RoleNavigation && n.Label == "Breadcrumb" {
			navFound = true
		}
		if n.Role == input.RoleLink {
			links = append(links, n)
		}
	}
	if !navFound {
		t.Fatal("expected RoleNavigation with default Label 'Breadcrumb'")
	}
	if len(links) != 3 {
		t.Fatalf("expected 3 RoleLink nodes, got %d", len(links))
	}
	if links[0].Current != input.CurrentNone || links[1].Current != input.CurrentNone || links[2].Current != input.CurrentPage {
		t.Fatalf("unexpected Current values: %v, %v, %v", links[0].Current, links[1].Current, links[2].Current)
	}

	// Click "Home" (x=20, y=12) -> navigates to "Home".
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 12})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 12, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 12})
	tv.StepFrame(16 * time.Millisecond)

	// Focus "Projects" and press Enter -> navigates to "Projects".
	itemRefs[1].Focus()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)

	// Clicking last item "Etch" (CurrentPage) must NOT trigger OnNavigate.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 12})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 180, Y: 12, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 180, Y: 12})
	tv.StepFrame(16 * time.Millisecond)

	if !slices.Equal(navCalls, []string{"Home", "Projects"}) {
		t.Fatalf("navCalls = %v, want [Home Projects]", navCalls)
	}

	// Disabled non-last item must not navigate, and single-item trail emits 0 separators.
	disSepCalls := 0
	disNavCalls := 0
	tvDis, err := uitest.NewTestView(func(c *ui.Ctx) {
		disSepCalls = 0
		ui.Col(c).Size(ui.Px(200), ui.Px(80)).Body(func() {
			nav.Breadcrumb(c, []string{"Locked", "Current"}, func(c *ui.Ctx, h ui.Handle, item string, st nav.BreadcrumbItemState) {
				h.Size(ui.Px(80), ui.Px(24))
			}, nav.BreadcrumbOpts[string]{
				Label:        "Path",
				ItemDisabled: func(s string) bool { return s == "Locked" },
				OnNavigate:   func(string, int) { disNavCalls++ },
			})
			nav.Breadcrumb(c, []string{"Only"}, func(c *ui.Ctx, h ui.Handle, item string, st nav.BreadcrumbItemState) {
				h.Size(ui.Px(80), ui.Px(24))
			}, nav.BreadcrumbOpts[string]{
				RenderSeparator: func(*ui.Ctx, int) { disSepCalls++ },
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView disabled breadcrumb: %v", err)
	}
	defer tvDis.Close()
	tvDis.StepFrame(0)
	tvDis.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 12})
	tvDis.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 12, Clicks: 1})
	tvDis.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 12})
	tvDis.StepFrame(16 * time.Millisecond)
	if disNavCalls != 0 || disSepCalls != 0 {
		t.Fatalf("expected 0 disabled nav calls and 0 single-item separators, got nav=%d sep=%d", disNavCalls, disSepCalls)
	}
}

func TestTabsDevStateKeyHandoverAndDeletedItemFallback(t *testing.T) {
	etch.ClearReloadState()
	t.Cleanup(etch.ClearReloadState)

	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "nav_dev_state.json")
	payload, err := json.Marshal(map[string]any{
		"state": map[string]any{
			"kit.tabs.settings":  "Security",
			"kit.tabs.settings2": "RemovedTab",
		},
	})
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	if err := os.WriteFile(stateFile, payload, 0o600); err != nil {
		t.Fatalf("write state file: %v", err)
	}

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", stateFile)

	items := []string{"Overview", "Security", "Audit"}

	// Case 1: valid saved tab renders on frame 1 immediately and cleans up on unmount.
	active1 := ui.NewState("Overview")
	showTabs := ui.NewState(true)
	var rendered1 string
	tv1, err := uitest.NewTestView(func(c *ui.Ctx) {
		if showTabs.Get(c) {
			nav.Tabs(c, active1, items, func(c *ui.Ctx, api nav.TabsAPI[string]) {
				rendered1 = api.Active()
				api.TabList(c, func(renderTabs func(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState))) {
					renderTabs(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
						h.Size(ui.Px(80), ui.Px(28))
					})
				})
			}, nav.TabsOpts[string]{DevStateKey: "settings"})
		}
	}, uitest.TestViewOptions{Width: 300, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #1: %v", err)
	}
	tv1.StepFrame(0)
	if rendered1 != "Security" || active1.Peek() != "Security" {
		t.Fatalf("expected frame 1 restored tab Security, rendered=%q active=%q", rendered1, active1.Peek())
	}
	// Unmount -> Dispose() unregisters hook; remount with fresh state keeps initial value.
	showTabs.Set(false)
	tv1.StepFrame(16 * time.Millisecond)
	active1.Set("Overview")
	showTabs.Set(true)
	tv1.StepFrame(32 * time.Millisecond)
	if rendered1 != "Overview" {
		t.Fatalf("expected unmounted/remounted Tabs to use initial Overview, got %q", rendered1)
	}
	tv1.Close()

	// Case 2: deleted tab name safely falls back to initial tab ("Overview").
	var rendered2 string
	tv2, err := uitest.NewTestView(func(c *ui.Ctx) {
		nav.Tabs(c, nil, items, func(c *ui.Ctx, api nav.TabsAPI[string]) {
			rendered2 = api.Active()
			api.TabList(c, func(renderTabs func(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState))) {
				renderTabs(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
					h.Size(ui.Px(80), ui.Px(28))
				})
			})
		}, nav.TabsOpts[string]{DevStateKey: "settings2"})
	}, uitest.TestViewOptions{Width: 300, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #2: %v", err)
	}
	tv2.StepFrame(0)
	tv2.Close()
	if rendered2 != "Overview" {
		t.Fatalf("expected deleted tab fallback to Overview, got %q", rendered2)
	}

	// Case 3: inactive dev mode ignores ETCH_DEV_STATE completely.
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_STATE", "")
	active3 := ui.NewState("Overview")
	tv3, err := uitest.NewTestView(func(c *ui.Ctx) {
		nav.Tabs(c, active3, items, func(c *ui.Ctx, api nav.TabsAPI[string]) {
			api.TabList(c, func(renderTabs func(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState))) {
				renderTabs(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
					h.Size(ui.Px(80), ui.Px(28))
				})
			})
		}, nav.TabsOpts[string]{DevStateKey: "settings"})
	}, uitest.TestViewOptions{Width: 300, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #3: %v", err)
	}
	tv3.StepFrame(0)
	tv3.Close()
	if active3.Peek() != "Overview" {
		t.Fatalf("expected inactive dev mode to preserve Overview, got %q", active3.Peek())
	}
}
