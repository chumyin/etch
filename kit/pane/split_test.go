package pane_test

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func assertNear32(t *testing.T, name string, got, want, tol float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > float64(tol) {
		t.Fatalf("%s = %.4f, want %.4f (tol %.4f)", name, got, want, tol)
	}
}

func TestSplitPaneHorizontalDragClampAndDoubleClickReset(t *testing.T) {
	t.Parallel()
	ratio := ui.NewState[float32](0.5)
	var firstBounds, sashBounds, secondBounds geom.RectF
	var lastSash pane.SashState
	var changeCalls, dragEndCalls int
	var lastChange, lastDragEnd float32
	var rootKey ui.NodeKey
	rootBuilds := 0

	// Width = 406, SashSize = 6 -> avail = 400.
	// Initial ratio 0.5 -> first=200, sash=[200..206], second=200.
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		h := pane.SplitPane(c.KeyStr("hsplit"), ratio,
			func(c *ui.Ctx, h ui.Handle) {
				h.Bg(ui.Hex(0xEF4444)).OnLayout(func(b, _ geom.RectF) { firstBounds = b })
			},
			func(c *ui.Ctx, h ui.Handle) {
				h.Bg(ui.Hex(0x3B82F6)).OnLayout(func(b, _ geom.RectF) { secondBounds = b })
			},
			func(c *ui.Ctx, h ui.Handle, st pane.SashState) {
				lastSash = st
				h.Bg(ui.Hex(0x6B7280)).OnLayout(func(b, _ geom.RectF) { sashBounds = b })
			},
			pane.SplitPaneOpts{
				Orientation:  focus.Horizontal,
				MinFirst:     80,
				MinSecond:    100,
				SashSize:     6,
				DefaultRatio: 0.4,
				Label:        "Editor split",
				OnChange: func(r float32) {
					changeCalls++
					lastChange = r
				},
				OnDragEnd: func(r float32) {
					dragEndCalls++
					lastDragEnd = r
				},
			},
		).Size(ui.Px(406), ui.Px(200))
		rootKey = h.Key()
	}, uitest.TestViewOptions{Width: 406, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if rootKey == 0 {
		t.Fatal("expected non-zero NodeKey bound via c.KeyStr on SplitPane root")
	}
	if firstBounds.W != 200 || sashBounds.W != 6 || secondBounds.W != 200 {
		t.Fatalf("initial layout bounds first=%.1f sash=%.1f second=%.1f, want 200, 6, 200",
			firstBounds.W, sashBounds.W, secondBounds.W)
	}
	if sashBounds.X != 200 || secondBounds.X != 206 {
		t.Fatalf("initial x positions sash=%.1f second=%.1f, want 200, 206", sashBounds.X, secondBounds.X)
	}

	// Hover and drag sash left far past MinFirst (80/400 = 0.2).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 203, Y: 100})
	tv.StepFrame(16 * time.Millisecond)
	if !lastSash.Hovered {
		t.Fatal("expected SashState.Hovered to be true when pointer over sash")
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 203, Y: 100, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if !lastSash.Dragging {
		t.Fatal("expected SashState.Dragging to be true during drag")
	}

	// Drag -180 DIPs -> raw 0.5 - 0.45 = 0.05, clamped to MinFirst=80/400 = 0.2.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 23, Y: 100})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "clamped min ratio", ratio.Peek(), 0.2, 0.001)
	assertNear32(t, "first width at MinFirst", float32(firstBounds.W), 80, 0.5)
	assertNear32(t, "second width at MinFirst", float32(secondBounds.W), 320, 0.5)

	// Drag far right past MinSecond (1 - 100/400 = 0.75).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 390, Y: 100})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "clamped max ratio", ratio.Peek(), 0.75, 0.001)
	assertNear32(t, "first width at MinSecond", float32(firstBounds.W), 300, 0.5)
	assertNear32(t, "second width at MinSecond", float32(secondBounds.W), 100, 0.5)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 390, Y: 100})
	tv.StepFrame(16 * time.Millisecond)
	if lastSash.Dragging {
		t.Fatal("expected SashState.Dragging to clear after PointerUp")
	}
	if dragEndCalls != 1 {
		t.Fatalf("OnDragEnd calls = %d, want 1", dragEndCalls)
	}
	assertNear32(t, "OnDragEnd value", lastDragEnd, 0.75, 0.001)
	if changeCalls < 2 {
		t.Fatalf("expected OnChange calls >= 2, got %d", changeCalls)
	}
	assertNear32(t, "last OnChange", lastChange, 0.75, 0.001)
	if rootBuilds != 1 {
		t.Fatalf("dragging sash rebuilt parent scope: rootBuilds=%d", rootBuilds)
	}

	// Double-click on sash at new position (300..306) resets to DefaultRatio=0.4.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 303, Y: 100})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 303, Y: 100, Clicks: 2})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 303, Y: 100})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "double-click reset ratio", ratio.Peek(), 0.4, 0.001)
	assertNear32(t, "first width after reset", float32(firstBounds.W), 160, 0.5)
}

func TestSplitPaneVerticalDragAndRatioBounds(t *testing.T) {
	t.Parallel()
	ratio := ui.NewState[float32](0.5)
	var firstBounds, sashBounds, secondBounds geom.RectF

	// Height = 310, SashSize = 10 -> avail = 300.
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.SplitPane(c.KeyStr("vsplit"), ratio,
			func(c *ui.Ctx, h ui.Handle) {
				h.OnLayout(func(b, _ geom.RectF) { firstBounds = b })
			},
			func(c *ui.Ctx, h ui.Handle) {
				h.OnLayout(func(b, _ geom.RectF) { secondBounds = b })
			},
			func(c *ui.Ctx, h ui.Handle, _ pane.SashState) {
				h.OnLayout(func(b, _ geom.RectF) { sashBounds = b })
			},
			pane.SplitPaneOpts{
				Orientation: focus.Vertical,
				SashSize:    10,
				MinRatio:    0.25,
				MaxRatio:    0.80,
			},
		).Size(ui.Px(200), ui.Px(310))
	}, uitest.TestViewOptions{Width: 200, Height: 310, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	assertNear32(t, "initial vertical first H", float32(firstBounds.H), 150, 0.5)
	assertNear32(t, "initial vertical sash Y", float32(sashBounds.Y), 150, 0.5)
	assertNear32(t, "initial vertical second H", float32(secondBounds.H), 150, 0.5)

	// Drag vertical sash down by 60 DIPs -> +0.2 -> ratio = 0.7 -> first=210, second=90.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 155})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 100, Y: 155, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 215})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "vertical drag ratio", ratio.Peek(), 0.7, 0.001)
	assertNear32(t, "vertical first H", float32(firstBounds.H), 210, 0.5)
	assertNear32(t, "vertical second H", float32(secondBounds.H), 90, 0.5)

	// Drag past MaxRatio=0.80.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 290})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "vertical MaxRatio clamp", ratio.Peek(), 0.8, 0.001)

	// Cancel drag releases cleanly.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerCancel, X: 100, Y: 290})
	tv.StepFrame(16 * time.Millisecond)
}

func TestSplitPaneKeyboardCollapsibleAndARIA(t *testing.T) {
	t.Parallel()
	ratio := ui.NewState[float32](0.5)
	var sashKey ui.NodeKey
	var lastSash pane.SashState
	var firstBounds geom.RectF

	// Width = 206, SashSize = 6 -> avail = 200.
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.SplitPane(c.KeyStr("ksplit"), ratio,
			func(c *ui.Ctx, h ui.Handle) {
				h.OnLayout(func(b, _ geom.RectF) { firstBounds = b })
			},
			func(c *ui.Ctx, h ui.Handle) {},
			func(c *ui.Ctx, h ui.Handle, st pane.SashState) {
				sashKey = h.Key()
				lastSash = st
			},
			pane.SplitPaneOpts{
				Orientation: focus.Horizontal,
				MinFirst:    40, // 0.2
				MinSecond:   20, // max 0.9
				SashSize:    6,
				Step:        0.05,
				LargeStep:   0.20,
				Collapsible: true,
				Label:       "Sidebar divider",
				Description: "Resize sidebar",
				TestID:      "split-sash",
			},
		).Size(ui.Px(206), ui.Px(120))
	}, uitest.TestViewOptions{Width: 206, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tv.View.Focus(sashKey)
	tv.StepFrame(16 * time.Millisecond)
	if !lastSash.Focused {
		t.Fatal("expected SashState.Focused to be true when sash focused")
	}

	// ArrowRight (+0.05 -> 0.55)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "ArrowRight ratio", ratio.Peek(), 0.55, 0.001)

	// Shift+ArrowLeft (-0.20 -> 0.35)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft, Mods: input.ModShift})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "Shift+ArrowLeft ratio", ratio.Peek(), 0.35, 0.001)

	// Home -> lo (0.20), End -> hi (0.90)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "Home ratio", ratio.Peek(), 0.2, 0.001)

	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "End ratio", ratio.Peek(), 0.9, 0.001)

	// Enter toggles collapse -> 0, Enter again restores -> 0.9.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if !lastSash.Collapsed || ratio.Peek() != 0 {
		t.Fatalf("expected collapsed state with ratio=0, got collapsed=%v ratio=%.3f", lastSash.Collapsed, ratio.Peek())
	}
	assertNear32(t, "collapsed first width", float32(firstBounds.W), 0, 0.5)

	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if lastSash.Collapsed {
		t.Fatal("expected second Enter to restore from collapsed")
	}
	assertNear32(t, "restored ratio", ratio.Peek(), 0.9, 0.001)
	assertNear32(t, "restored first width", float32(firstBounds.W), 180, 0.5)

	// Verify RoleSplitter ARIA node and actions.
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree")
	}
	var splitter input.AccessNode
	found := false
	for _, n := range tree.Nodes {
		if n.Role == input.RoleSplitter {
			splitter = n
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected RoleSplitter node in %+v", tree.Nodes)
	}
	if splitter.Label != "Sidebar divider" || splitter.TestID != "split-sash" {
		t.Fatalf("unexpected splitter metadata: %+v", splitter)
	}
	if splitter.States&input.AccessHorizontal == 0 {
		t.Fatalf("expected AccessHorizontal state, got %v", splitter.States)
	}
	wantActions := input.ActionIncrement | input.ActionDecrement | input.ActionSetValue
	if splitter.Actions&wantActions != wantActions {
		t.Fatalf("splitter actions = %v, want %v", splitter.Actions, wantActions)
	}
	assertNear32(t, "ARIA Min", float32(splitter.Min), 20, 0.1)
	assertNear32(t, "ARIA Max", float32(splitter.Max), 90, 0.1)
	assertNear32(t, "ARIA Now", float32(splitter.Now), 90, 0.1)
	assertNear32(t, "ARIA Step", float32(splitter.Step), 5, 0.1)

	// ARIA AccessDecrement (-5% -> 0.85), AccessIncrement (+5% -> 0.90), AccessSetValue ("50" -> 0.50).
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: splitter.ID, Action: input.AccessDecrement})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "AccessDecrement ratio", ratio.Peek(), 0.85, 0.001)

	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: splitter.ID, Action: input.AccessIncrement})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "AccessIncrement ratio", ratio.Peek(), 0.90, 0.001)

	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: splitter.ID, Action: input.AccessSetValue, Text: "50"})
	tv.StepFrame(16 * time.Millisecond)
	assertNear32(t, "AccessSetValue ratio", ratio.Peek(), 0.50, 0.001)
}

func TestSplitPaneDisabledIgnoresInput(t *testing.T) {
	t.Parallel()
	ratio := ui.NewState[float32](0.5)
	var sashKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.SplitPane(c.KeyStr("dsplit"), ratio,
			func(c *ui.Ctx, h ui.Handle) {},
			func(c *ui.Ctx, h ui.Handle) {},
			func(c *ui.Ctx, h ui.Handle, _ pane.SashState) {
				sashKey = h.Key()
			},
			pane.SplitPaneOpts{
				Orientation: focus.Horizontal,
				SashSize:    6,
				Disabled:    true,
			},
		).Size(ui.Px(206), ui.Px(100))
	}, uitest.TestViewOptions{Width: 206, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 103, Y: 50})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 103, Y: 50, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 150, Y: 50})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 150, Y: 50})
	tv.View.Focus(sashKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)

	assertNear32(t, "disabled ratio unchanged", ratio.Peek(), 0.5, 0.001)
}

func TestSplitPaneDevStateKeyHandoverRatioAndCollapsed(t *testing.T) {
	etch.ClearReloadState()
	t.Cleanup(etch.ClearReloadState)

	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "split_dev_state.json")
	payload, err := json.Marshal(map[string]any{
		"state": map[string]any{
			"kit.split.editor":  map[string]any{"ratio": 0.3, "collapsed": false, "saved_ratio": 0},
			"kit.split.sidebar": map[string]any{"ratio": 0.0, "collapsed": true, "saved_ratio": 0.28},
		},
	})
	if err != nil {
		t.Fatalf("marshal split state: %v", err)
	}
	if err := os.WriteFile(stateFile, payload, 0o600); err != nil {
		t.Fatalf("write state file: %v", err)
	}

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", stateFile)

	// Case 1: active ratio restores to 0.3 on Frame 1.
	editorRatio := ui.NewState[float32](0.5)
	var firstBounds geom.RectF
	tv1, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.SplitPane(c.KeyStr("esplit"), editorRatio,
			func(c *ui.Ctx, h ui.Handle) { h.OnLayout(func(b, _ geom.RectF) { firstBounds = b }) },
			func(c *ui.Ctx, h ui.Handle) {},
			func(c *ui.Ctx, h ui.Handle, _ pane.SashState) {},
			pane.SplitPaneOpts{
				Orientation: focus.Horizontal,
				SashSize:    6,
				DevStateKey: "editor",
			},
		).Size(ui.Px(406), ui.Px(100))
	}, uitest.TestViewOptions{Width: 406, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #1: %v", err)
	}
	tv1.StepFrame(0)
	tv1.Close()
	assertNear32(t, "restored editorRatio", editorRatio.Peek(), 0.3, 0.001)
	assertNear32(t, "restored first pane width", float32(firstBounds.W), 120, 0.5)

	// Case 2: collapsed state stays collapsed on Frame 1, and Enter un-collapses back to saved_ratio 0.28.
	sidebarRatio := ui.NewState[float32](0.5)
	var sidebarSash pane.SashState
	var sidebarSashKey ui.NodeKey
	showSidebar := ui.NewState(true)
	tv2, err := uitest.NewTestView(func(c *ui.Ctx) {
		if showSidebar.Get(c) {
			pane.SplitPane(c.KeyStr("ssplit"), sidebarRatio,
				func(c *ui.Ctx, h ui.Handle) {},
				func(c *ui.Ctx, h ui.Handle) {},
				func(c *ui.Ctx, h ui.Handle, st pane.SashState) {
					sidebarSash = st
					sidebarSashKey = h.Key()
				},
				pane.SplitPaneOpts{
					Orientation: focus.Horizontal,
					SashSize:    6,
					Collapsible: true,
					DevStateKey: "sidebar",
				},
			).Size(ui.Px(406), ui.Px(100))
		}
	}, uitest.TestViewOptions{Width: 406, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #2: %v", err)
	}
	tv2.StepFrame(0)
	if !sidebarSash.Collapsed || sidebarSash.Ratio != 0 {
		t.Fatalf("expected frame 1 collapsed sidebar sash, got %+v", sidebarSash)
	}
	tv2.View.Focus(sidebarSashKey)
	tv2.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv2.StepFrame(16 * time.Millisecond)
	if sidebarSash.Collapsed {
		t.Fatal("expected Enter on collapsed sash to un-collapse")
	}
	assertNear32(t, "un-collapsed saved_ratio", sidebarRatio.Peek(), 0.28, 0.001)

	// Unmount cleans up dev hook; remount keeps ratio cleanly without stale overwrite.
	showSidebar.Set(false)
	tv2.StepFrame(32 * time.Millisecond)
	sidebarRatio.Set(0.45)
	showSidebar.Set(true)
	tv2.StepFrame(48 * time.Millisecond)
	assertNear32(t, "remounted sidebar ratio", sidebarRatio.Peek(), 0.45, 0.001)
	tv2.Close()

	// Case 3: inactive dev mode leaves initial ratio untouched.
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_STATE", "")
	inactiveRatio := ui.NewState[float32](0.5)
	tv3, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.SplitPane(c.KeyStr("isplit"), inactiveRatio,
			func(c *ui.Ctx, h ui.Handle) {},
			func(c *ui.Ctx, h ui.Handle) {},
			func(c *ui.Ctx, h ui.Handle, _ pane.SashState) {},
			pane.SplitPaneOpts{DevStateKey: "editor"},
		).Size(ui.Px(406), ui.Px(100))
	}, uitest.TestViewOptions{Width: 406, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #3: %v", err)
	}
	tv3.StepFrame(0)
	tv3.Close()
	assertNear32(t, "inactive dev ratio unchanged", inactiveRatio.Peek(), 0.5, 0.001)
}
