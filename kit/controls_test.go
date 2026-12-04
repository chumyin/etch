package kit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/kit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestButtonClickKeyboardAndDisabled(t *testing.T) {
	clicks := 0
	disabled := ui.NewState(false)
	var btnKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		h := kit.Button(c.KeyStr("saveBtn"), func() { clicks++ }, kit.ButtonOpts{
			Disabled: disabled.Get(c),
			Label:    "Save",
		}).Size(ui.Px(100), ui.Px(36)).Bg(ui.Hex(0x2563EB))
		btnKey = h.Key()
	}, uitest.TestViewOptions{Width: 140, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 18})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 18, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 18})
	tv.StepFrame(16 * time.Millisecond)
	if clicks != 1 {
		t.Fatalf("pointer click count = %d, want 1", clicks)
	}

	tv.View.Focus(btnKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	if clicks != 3 {
		t.Fatalf("keyboard Enter/Space clicks = %d, want 3", clicks)
	}

	disabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 18, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 18})
	if clicks != 3 {
		t.Fatalf("disabled button still fired onClick: clicks=%d", clicks)
	}
}

func TestToggleClickSpaceAndARIAWithoutParentRebuild(t *testing.T) {
	on := ui.NewState(false)
	rootBuilds := 0
	var swKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		kit.Toggle(c.KeyStr("live"), on, func(c *ui.Ctx, h ui.Handle, state bool) {
			swKey = h.Key()
			h.Size(ui.Px(40), ui.Px(22)).Radius(11).Bg(ui.Hex(0x9CA3AF))
		}, kit.ToggleOpts{
			Role:  input.RoleSwitch,
			Label: "Live updates",
		})
	}, uitest.TestViewOptions{Width: 100, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 11})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 11, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 11})
	tv.StepFrame(16 * time.Millisecond)
	if !on.Peek() {
		t.Fatal("expected Toggle click to flip state to true")
	}
	if rootBuilds != 1 {
		t.Fatalf("Toggle flip rebuilt parent scope: rootBuilds=%d", rootBuilds)
	}

	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		found := false
		for _, n := range tree.Nodes {
			if n.Role == input.RoleSwitch && n.Label == "Live updates" && n.States&input.AccessChecked != 0 {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected RoleSwitch with AccessChecked in %+v", tree.Nodes)
		}
	}

	tv.View.Focus(swKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if on.Peek() {
		t.Fatal("expected KeySpace on focused Toggle to flip state back to false")
	}
}

func TestSelectGroupClickRovingKeysAndZeroParentRebuild(t *testing.T) {
	sel := ui.NewState("Day")
	items := []string{"Day", "Week", "Month"}
	rootBuilds := 0
	var itemKeys [3]ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		ui.Scope(c, func(c *ui.Ctx) {
			kit.SelectGroup(c.KeyStr("range"), sel, items, func(c *ui.Ctx, item ui.Handle, val string, active bool) {
				for idx, s := range items {
					if s == val {
						itemKeys[idx] = item.Key()
					}
				}
				bg := ui.Hex(0xE5E7EB)
				if active {
					bg = ui.Hex(0xFFFFFF)
				}
				item.Size(ui.Px(60), ui.Px(28)).Bg(bg)
			}, kit.SelectGroupOpts{
				Role: input.RoleTabList,
				Wrap: true,
			})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Click "Week" at x=90
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 90, Y: 14})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 90, Y: 14, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 90, Y: 14})
	tv.StepFrame(16 * time.Millisecond)
	if sel.Peek() != "Week" {
		t.Fatalf("selected = %q, want Week", sel.Peek())
	}

	// ArrowRight wraps Week -> Month -> Day, Home -> Day, End -> Month.
	tv.View.Focus(itemKeys[1])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if sel.Peek() != "Month" {
		t.Fatalf("ArrowRight selected = %q, want Month", sel.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if sel.Peek() != "Day" {
		t.Fatalf("wrap ArrowRight selected = %q, want Day", sel.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	tv.StepFrame(16 * time.Millisecond)
	if sel.Peek() != "Month" {
		t.Fatalf("End selected = %q, want Month", sel.Peek())
	}
	if rootBuilds != 1 {
		t.Fatalf("SelectGroup rebuilt parent scope: rootBuilds=%d", rootBuilds)
	}
}

func TestEveryIntervalTicksAndReleasesOnStop(t *testing.T) {
	active := ui.NewState(true)
	ticks := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		kit.Every(c, active.Get(c), 40*time.Millisecond, func() {
			ticks++
		})
	}, uitest.TestViewOptions{Width: 100, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	for range 10 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if ticks < 2 {
		t.Fatalf("expected >= 2 Every ticks over 160ms, got %d", ticks)
	}

	active.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if mot := tv.Harness.Surface.Motion().ActiveCount(); mot != 0 {
		t.Fatalf("expected 0 active motion tracks when Every inactive, got %d", mot)
	}
}
