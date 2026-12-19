package pane_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func assertSumNear(t *testing.T, sizes []float32, want, tol float32) {
	t.Helper()
	var sum float32
	for _, s := range sizes {
		sum += s
	}
	assertNear32(t, "panel share sum", sum, want, tol)
}

func TestSplitPaneIgnoresModifiedEnterAndAllowsWindowShortcut(t *testing.T) {
	t.Parallel()
	shortcutMods := []struct {
		name string
		mod  input.Modifiers
	}{
		{name: "ModPrimary", mod: input.ModPrimary},
		{name: "ModCtrl", mod: input.ModCtrl},
		{name: "ModSuper", mod: input.ModSuper},
		{name: "ModAlt", mod: input.ModAlt},
	}

	for _, sm := range shortcutMods {
		for _, key := range []input.Key{input.KeyEnter, input.KeySpace} {
			ratio := ui.NewState[float32](0.5)
			shortcutHits := 0
			var sashKey ui.NodeKey
			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				ui.OnWindowShortcut(c, key, sm.mod, func() { shortcutHits++ })
				pane.SplitPane(c, ratio,
					func(_ *ui.Ctx, _ ui.Handle) {},
					func(_ *ui.Ctx, _ ui.Handle) {},
					func(_ *ui.Ctx, h ui.Handle, _ pane.SashState) { sashKey = h.Key() },
					pane.SplitPaneOpts{
						Orientation: focus.Horizontal,
						Collapsible: true,
						SashSize:    6,
					},
				).Size(ui.Px(206), ui.Px(100))
			}, uitest.TestViewOptions{Width: 206, Height: 100, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView: %v", err)
			}
			tv.StepFrame(0)
			tv.View().Focus(sashKey)
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: key, Mods: sm.mod})
			tv.StepFrame(0)
			tv.AssertNoDevWarnings(t)
			tv.Close()

			assertNear32(t, sm.name+" ratio unchanged", ratio.Peek(), 0.5, 0.001)
			if shortcutHits != 1 {
				t.Fatalf("%s+%v shortcutHits = %d, want 1", sm.name, key, shortcutHits)
			}
		}
	}

	// Plain and Shift+Enter still toggle collapse.
	for _, mod := range []input.Modifiers{0, input.ModShift} {
		ratio := ui.NewState[float32](0.5)
		var sashKey ui.NodeKey
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			pane.SplitPane(c, ratio,
				func(_ *ui.Ctx, _ ui.Handle) {},
				func(_ *ui.Ctx, _ ui.Handle) {},
				func(_ *ui.Ctx, h ui.Handle, _ pane.SashState) { sashKey = h.Key() },
				pane.SplitPaneOpts{
					Orientation: focus.Horizontal,
					Collapsible: true,
					SashSize:    6,
				},
			).Size(ui.Px(206), ui.Px(100))
		}, uitest.TestViewOptions{Width: 206, Height: 100, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		tv.StepFrame(0)
		tv.View().Focus(sashKey)
		tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: mod})
		tv.StepFrame(0)
		tv.AssertNoDevWarnings(t)
		tv.Close()

		assertNear32(t, "collapsed ratio", ratio.Peek(), 0, 0.001)
	}
}

func TestSidebarCollapseExpandAndARIA(t *testing.T) {
	t.Parallel()
	var sideBounds, contentBounds geom.RectF
	var toggleRef *ui.Ref
	var collapseEvents []bool
	var st *pane.SidebarState

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		st = pane.UseSidebarState(c, 180, false)
		pane.Sidebar(c,
			func(c *ui.Ctx, h ui.Handle, api pane.SidebarAPI) {
				toggleRef = ui.UseRef(c)
				h.OnLayout(func(b, _ geom.RectF) { sideBounds = b }).Body(func() {
					api.ToggleButton(c).Ref(toggleRef).Size(ui.Px(32), ui.Px(28))
				})
			},
			func(_ *ui.Ctx, h ui.Handle) {
				h.OnLayout(func(b, _ geom.RectF) { contentBounds = b })
			},
			nil,
			pane.SidebarOpts{
				Side:           pane.SidebarLeading,
				Width:          st.Width,
				Collapsed:      st.Collapsed,
				DefaultWidth:   180,
				MinWidth:       120,
				MaxWidth:       300,
				CollapsedWidth: 48,
				Label:          "Project nav",
				ToggleLabel:    "Toggle project nav",
				TestID:         "sidebar-nav",
				OnCollapse:     func(v bool) { collapseEvents = append(collapseEvents, v) },
			},
		).Size(ui.Px(600), ui.Px(300))
	}, uitest.TestViewOptions{Width: 600, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	assertNear32(t, "initial sidebar W", float32(sideBounds.W), 180, 0.5)
	assertNear32(t, "initial content W", float32(contentBounds.W), 420, 0.5)

	tree, _ := tv.Harness().AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree")
	}
	var sideNode, btnNode uitest.AccessNode
	var foundSide, foundMain, foundBtn bool
	for _, n := range tree.Nodes {
		switch n.Role {
		case input.RoleComplementary:
			if n.Label == "Project nav" && n.TestID == "sidebar-nav" {
				sideNode, foundSide = n, true
			}
		case input.RoleMain:
			foundMain = true
		case input.RoleButton:
			if n.Label == "Toggle project nav" {
				btnNode, foundBtn = n, true
			}
		}
	}
	if !foundSide || !foundMain || !foundBtn {
		t.Fatalf("missing ARIA nodes: side=%v main=%v btn=%v nodes=%+v", foundSide, foundMain, foundBtn, tree.Nodes)
	}
	if sideNode.States&input.AccessExpanded == 0 || btnNode.States&input.AccessExpanded == 0 {
		t.Fatalf("expected AccessExpanded on sidebar and toggle button: side=%v btn=%v", sideNode.States, btnNode.States)
	}

	// Click toggle button -> collapses to CollapsedWidth (48).
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 16, Y: 14, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 16, Y: 14})
	tv.StepFrame(16 * time.Millisecond)
	if !st.Collapsed.Peek() {
		t.Fatal("expected sidebar collapsed after clicking toggle button")
	}
	assertNear32(t, "collapsed sidebar W", float32(sideBounds.W), 48, 0.5)
	assertNear32(t, "expanded content W", float32(contentBounds.W), 552, 0.5)

	// Plain Space toggles open again.
	toggleRef.Focus()
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if st.Collapsed.Peek() {
		t.Fatal("expected Space on toggle button to expand sidebar")
	}
	assertNear32(t, "re-expanded sidebar W", float32(sideBounds.W), 180, 0.5)

	// Modified Enter/Space on toggle button do NOT toggle.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: input.ModPrimary})
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeySpace, Mods: input.ModAlt})
	tv.StepFrame(16 * time.Millisecond)
	if st.Collapsed.Peek() {
		t.Fatal("modified Enter/Space must not toggle sidebar")
	}
	if len(collapseEvents) != 2 || !collapseEvents[0] || collapseEvents[1] {
		t.Fatalf("unexpected collapseEvents: %v", collapseEvents)
	}
	tv.AssertNoDevWarnings(t)
}

func TestSidebarDragResizeClampTrailingAndKeyboard(t *testing.T) {
	t.Parallel()
	width := ui.NewState[float32](200)
	collapsed := ui.NewState(false)
	var sideBounds, handleBounds geom.RectF
	var lastHandle pane.SidebarHandleState
	var handleKey ui.NodeKey
	var dragEnds []float32
	shortcutHits := 0

	// Width = 606, HandleSize = 6, trailing sidebar on the right:
	// initial content=[0..400], handle=[400..406], sidebar=[406..606].
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.OnWindowShortcut(c, input.KeyEnter, input.ModPrimary, func() { shortcutHits++ })
		pane.Sidebar(c,
			func(_ *ui.Ctx, h ui.Handle, _ pane.SidebarAPI) {
				h.OnLayout(func(b, _ geom.RectF) { sideBounds = b })
			},
			func(_ *ui.Ctx, _ ui.Handle) {},
			func(_ *ui.Ctx, h ui.Handle, st pane.SidebarHandleState) {
				lastHandle = st
				handleKey = h.Key()
				h.OnLayout(func(b, _ geom.RectF) { handleBounds = b })
			},
			pane.SidebarOpts{
				Side:         pane.SidebarTrailing,
				Width:        width,
				Collapsed:    collapsed,
				DefaultWidth: 200,
				MinWidth:     100,
				MaxWidth:     320,
				Resizable:    true,
				HandleSize:   6,
				Step:         10,
				LargeStep:    40,
				HandleLabel:  "Resize inspector",
				OnDragEnd:    func(w float32) { dragEnds = append(dragEnds, w) },
			},
		).Size(ui.Px(606), ui.Px(300))
	}, uitest.TestViewOptions{Width: 606, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	assertNear32(t, "initial trailing sidebar X", float32(sideBounds.X), 406, 0.5)
	assertNear32(t, "initial handle X", float32(handleBounds.X), 400, 0.5)

	// Drag left by 100px -> trailing sidebar grows 200 -> 300.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 403, Y: 150})
	tv.StepFrame(16 * time.Millisecond)
	if !lastHandle.Hovered {
		t.Fatal("expected handle Hovered=true")
	}
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 403, Y: 150, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 303, Y: 150})
	tv.StepFrame(16 * time.Millisecond)
	if !lastHandle.Dragging {
		t.Fatal("expected handle Dragging=true")
	}
	assertNear32(t, "dragged trailing width", width.Peek(), 300, 0.5)

	// Drag far left -> clamped to MaxWidth (320).
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 50, Y: 150})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "clamped max width", width.Peek(), 320, 0.5)

	// Drag far right -> clamped to MinWidth (100).
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 590, Y: 150})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 590, Y: 150})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "clamped min width", width.Peek(), 100, 0.5)
	if len(dragEnds) != 1 || dragEnds[0] != 100 {
		t.Fatalf("dragEnds = %v, want [100]", dragEnds)
	}

	// Double-click resets to DefaultWidth (200).
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 503, Y: 150, Clicks: 2})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 503, Y: 150})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "double-click reset width", width.Peek(), 200, 0.5)

	// Keyboard on trailing handle: ArrowLeft increases width (+10), Shift+ArrowRight decreases (-40).
	tv.View().Focus(handleKey)
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyLeft})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "ArrowLeft width", width.Peek(), 210, 0.5)

	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyRight, Mods: input.ModShift})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "Shift+ArrowRight width", width.Peek(), 170, 0.5)

	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyHome})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "Home min width", width.Peek(), 100, 0.5)

	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnd})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "End max width", width.Peek(), 320, 0.5)

	// Modified Enter does not collapse and fires window shortcut.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: input.ModPrimary})
	tv.StepFrame(16 * time.Millisecond)
	if collapsed.Peek() {
		t.Fatal("ModPrimary+Enter must not collapse sidebar")
	}
	if shortcutHits != 1 {
		t.Fatalf("shortcutHits = %d, want 1", shortcutHits)
	}

	// Plain Enter collapses.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if !collapsed.Peek() {
		t.Fatal("plain Enter on handle must collapse sidebar")
	}

	// Verify RoleSplitter ARIA actions.
	tree, _ := tv.Harness().AccessTree()
	var splitter uitest.AccessNode
	found := false
	for _, n := range tree.Nodes {
		if n.Role == input.RoleSplitter && n.Label == "Resize inspector" {
			splitter, found = n, true
			break
		}
	}
	if !found {
		t.Fatalf("missing RoleSplitter node in %+v", tree.Nodes)
	}
	tv.SendEvent(uitest.Event{Kind: uitest.AccessAction, ID: splitter.ID, Action: input.AccessExpand})
	tv.StepFrame(16 * time.Millisecond)
	if collapsed.Peek() {
		t.Fatal("AccessExpand should expand sidebar")
	}
	tv.SendEvent(uitest.Event{Kind: uitest.AccessAction, ID: splitter.ID, Action: input.AccessSetValue, Text: "250px"})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "AccessSetValue width", width.Peek(), 250, 0.5)
	tv.AssertNoDevWarnings(t)
}

func TestPanelGroupMultiPaneDragSpilloverAndReset(t *testing.T) {
	t.Parallel()
	specs := []pane.PanelSpec{
		{ID: "left", InitialSize: 25, MinSize: 15, MaxSize: 60, Label: "Left"},
		{ID: "center", InitialSize: 50, MinSize: 20, MaxSize: 80, Label: "Center"},
		{ID: "right", InitialSize: 25, MinSize: 15, MaxSize: 60, Label: "Right"},
	}
	var st *pane.PanelGroupState
	var paneBounds [3]geom.RectF
	var handleBounds [2]geom.RectF
	var dragEndCount int
	var lastDragEnd []float32

	// Total width = 412, two 6px handles -> avail = 400.
	// Initial sizes: 100, 200, 100. Handles at x=100..106 and x=306..312.
	for i := range specs {
		idx := i
		specs[i].Render = func(_ *ui.Ctx, h ui.Handle, _ pane.PanelState) {
			h.OnLayout(func(b, _ geom.RectF) { paneBounds[idx] = b })
		}
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		st = pane.UsePanelGroupState(c, specs)
		pane.PanelGroup(c, st, specs, pane.PanelGroupOpts{
			Orientation: focus.Horizontal,
			HandleSize:  6,
			Label:       "Workbench",
			RenderHandle: func(_ *ui.Ctx, h ui.Handle, s pane.PanelHandleState) {
				h.OnLayout(func(b, _ geom.RectF) { handleBounds[s.Index] = b })
			},
			OnDragEnd: func(sz []float32) {
				dragEndCount++
				lastDragEnd = sz
			},
		}).Size(ui.Px(412), ui.Px(200))
	}, uitest.TestViewOptions{Width: 412, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	assertNear32(t, "init left W", float32(paneBounds[0].W), 100, 0.5)
	assertNear32(t, "init center W", float32(paneBounds[1].W), 200, 0.5)
	assertNear32(t, "init right W", float32(paneBounds[2].W), 100, 0.5)
	assertNear32(t, "handle0 X", float32(handleBounds[0].X), 100, 0.5)
	assertNear32(t, "handle1 X", float32(handleBounds[1].X), 306, 0.5)

	// Drag handle 0 right by +140px (+0.35): center hits min 0.20 (giving 0.30),
	// remaining 0.05 spills into right (0.25 -> 0.20). Result: [0.60, 0.20, 0.20].
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 103, Y: 100, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 243, Y: 100})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 243, Y: 100})
	tv.StepFrame(16 * time.Millisecond)

	sizes := st.Sizes()
	assertSumNear(t, sizes, 1.0, 0.001)
	assertNear32(t, "spill left", sizes[0], 0.60, 0.002)
	assertNear32(t, "spill center", sizes[1], 0.20, 0.002)
	assertNear32(t, "spill right", sizes[2], 0.20, 0.002)
	assertNear32(t, "spill left W", float32(paneBounds[0].W), 240, 1.0)
	assertNear32(t, "spill center W", float32(paneBounds[1].W), 80, 1.0)
	assertNear32(t, "spill right W", float32(paneBounds[2].W), 80, 1.0)
	if dragEndCount != 1 || len(lastDragEnd) != 3 {
		t.Fatalf("unexpected dragEndCount=%d lastDragEnd=%v", dragEndCount, lastDragEnd)
	}

	// Double-click handle 0 resets to [0.25, 0.50, 0.25].
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 243, Y: 100, Clicks: 2})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 243, Y: 100})
	tv.StepFrame(16 * time.Millisecond)

	sizes = st.Sizes()
	assertSumNear(t, sizes, 1.0, 0.001)
	assertNear32(t, "reset left", sizes[0], 0.25, 0.001)
	assertNear32(t, "reset center", sizes[1], 0.50, 0.001)
	assertNear32(t, "reset right", sizes[2], 0.25, 0.001)
	tv.AssertNoDevWarnings(t)
}

func TestPanelGroupCollapseProportionalRedistribution(t *testing.T) {
	t.Parallel()
	specs := []pane.PanelSpec{
		{ID: "nav", InitialSize: 0.20, MinSize: 0.10, MaxSize: 0.40, Collapsible: true},
		{ID: "main", InitialSize: 0.60, MinSize: 0.20, MaxSize: 0.90},
		{ID: "insp", InitialSize: 0.20, MinSize: 0.10, MaxSize: 0.40, Collapsible: true},
	}
	st := pane.NewPanelGroupState(specs)

	// Collapse "nav" (0.20): remaining main=0.60 and insp=0.20 share 0.20 proportionally (3:1 -> +0.15, +0.05).
	if !st.ToggleCollapse(0) {
		t.Fatal("expected ToggleCollapse(0) to succeed")
	}
	sizes := st.Sizes()
	assertSumNear(t, sizes, 1.0, 0.001)
	assertNear32(t, "collapsed nav", sizes[0], 0, 0.001)
	assertNear32(t, "expanded main", sizes[1], 0.75, 0.002)
	assertNear32(t, "expanded insp", sizes[2], 0.25, 0.002)

	// Collapse "insp" (0.25): main absorbs all -> 1.0, clamped to MaxSize 0.90 (still total redistributed as much as max allows).
	// Use MaxSize=1.0 for main so total stays exact 1.0.
	specs2 := []pane.PanelSpec{
		{ID: "nav", InitialSize: 0.20, MinSize: 0.10, MaxSize: 0.40, Collapsible: true},
		{ID: "main", InitialSize: 0.60, MinSize: 0.20, MaxSize: 1.0, Collapsible: true},
		{ID: "insp", InitialSize: 0.20, MinSize: 0.10, MaxSize: 0.40, Collapsible: true},
	}
	st2 := pane.NewPanelGroupState(specs2)
	if !st2.ToggleCollapse(0) || !st2.ToggleCollapse(2) {
		t.Fatal("expected collapsing both side panels to succeed")
	}
	assertSumNear(t, st2.Sizes(), 1.0, 0.001)
	assertNear32(t, "only main left", st2.Sizes()[1], 1.0, 0.001)

	// Cannot collapse the last remaining expanded panel.
	if st2.ToggleCollapse(1) {
		t.Fatal("must not collapse the last remaining expanded panel")
	}

	// Re-expand "nav" -> restores 0.20, main shrinks to 0.80.
	if !st2.ToggleCollapse(0) {
		t.Fatal("expected expanding nav to succeed")
	}
	assertSumNear(t, st2.Sizes(), 1.0, 0.001)
	assertNear32(t, "restored nav", st2.Sizes()[0], 0.20, 0.002)
	assertNear32(t, "shrunk main", st2.Sizes()[1], 0.80, 0.002)
	assertNear32(t, "still collapsed insp", st2.Sizes()[2], 0, 0.001)
}

func TestPanelGroupVerticalKeyboardResizeAndModifiedKeyPassthrough(t *testing.T) {
	t.Parallel()
	specs := []pane.PanelSpec{
		{ID: "top", InitialSize: 0.4, MinSize: 0.15, MaxSize: 0.8, Collapsible: true, Label: "Editor"},
		{ID: "bot", InitialSize: 0.6, MinSize: 0.2, MaxSize: 0.85, Label: "Terminal"},
	}
	st := pane.NewPanelGroupState(specs)
	var handleKey ui.NodeKey
	shortcutHits := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.OnWindowShortcut(c, input.KeyEnter, input.ModPrimary, func() { shortcutHits++ })
		ui.OnWindowShortcut(c, input.KeyDown, input.ModAlt, func() { shortcutHits++ })
		pane.PanelGroup(c, st, specs, pane.PanelGroupOpts{
			Orientation: focus.Vertical,
			HandleSize:  6,
			Step:        0.05,
			LargeStep:   0.15,
			RenderHandle: func(_ *ui.Ctx, h ui.Handle, _ pane.PanelHandleState) {
				handleKey = h.Key()
			},
		}).Size(ui.Px(300), ui.Px(406))
	}, uitest.TestViewOptions{Width: 300, Height: 406, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	tv.View().Focus(handleKey)
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "ArrowDown top", st.Sizes()[0], 0.45, 0.001)
	assertSumNear(t, st.Sizes(), 1.0, 0.001)

	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyUp, Mods: input.ModShift})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "Shift+ArrowUp top", st.Sizes()[0], 0.30, 0.001)

	// Modified Enter & Alt+ArrowDown must NOT collapse/resize and MUST fire window shortcuts.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: input.ModPrimary})
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyDown, Mods: input.ModAlt})
	tv.StepFrame(16 * time.Millisecond)
	if st.Collapsed()[0] {
		t.Fatal("ModPrimary+Enter must not collapse panel")
	}
	assertNear32(t, "Alt+ArrowDown unchanged", st.Sizes()[0], 0.30, 0.001)
	if shortcutHits != 2 {
		t.Fatalf("shortcutHits = %d, want 2", shortcutHits)
	}

	// Plain Enter collapses top panel.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if !st.Collapsed()[0] {
		t.Fatal("plain Enter must collapse collapsible top panel")
	}
	assertSumNear(t, st.Sizes(), 1.0, 0.001)

	// Plain Enter again restores top panel.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if st.Collapsed()[0] {
		t.Fatal("second plain Enter must restore top panel")
	}
	assertNear32(t, "restored top", st.Sizes()[0], 0.30, 0.001)
	tv.AssertNoDevWarnings(t)
}
