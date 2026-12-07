package focus_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestRovingControllerArrowsLoopSkipDisabledAndTabIndex(t *testing.T) {
	t.Parallel()
	items := []string{"Alpha", "Beta", "Gamma", "Delta"}
	disabled := []bool{false, true, false, false}
	var keys [4]ui.NodeKey
	var roving *focus.RovingController

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Px(300), ui.Px(40)).Body(func() {
			roving = ui.Use(c, func() *focus.RovingController {
				return focus.NewRovingController(focus.RovingOpts{
					Orientation: focus.Horizontal,
					Loop:        true,
				}, 0)
			})
			roving.Begin(len(items))
			for i := range items {
				idx := i
				ui.Key(c, idx, func() {
					h := ui.Box(c).Size(ui.Px(60), ui.Px(36)).
						Focusable().
						Disabled(disabled[i]).
						TabIndex(roving.TabIndex(c, idx)).
						OnKeyDown(func(ev *ui.InputEvent) {
							roving.HandleKey(c, idx, ev)
						})
					keys[i] = h.Key()
					roving.Register(i, keys[i], disabled[i])
				})
			}
		})
	}, uitest.TestViewOptions{Width: 320, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(keys[0])
	if !tv.View.IsFocused(keys[0]) {
		t.Fatal("item 0 did not receive initial focus")
	}

	// ArrowRight from 0 skips disabled index 1 -> focuses index 2.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !tv.View.IsFocused(keys[2]) || roving.ActiveIndex() != 2 {
		t.Fatalf("expected focus on index 2 after skipping disabled, active=%d focused=%v",
			roving.ActiveIndex(), tv.View.IsFocused(keys[2]))
	}

	// End -> index 3; ArrowRight wraps -> index 0.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	tv.StepFrame(16 * time.Millisecond)
	if !tv.View.IsFocused(keys[3]) {
		t.Fatal("End did not focus index 3")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !tv.View.IsFocused(keys[0]) {
		t.Fatal("Loop ArrowRight from last did not wrap to index 0")
	}

	// ArrowLeft from 0 wraps backwards -> index 3.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.StepFrame(16 * time.Millisecond)
	if !tv.View.IsFocused(keys[3]) {
		t.Fatal("Loop ArrowLeft from 0 did not wrap to index 3")
	}
}

func TestTypeaheadPrefixAndRepeatedCharCycle(t *testing.T) {
	t.Parallel()
	items := []string{"Apple", "Apricot", "Banana", "Blueberry", "Cherry"}
	disabled := []bool{false, false, true, false, false}
	var ta focus.Typeahead
	got := -1

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(200), ui.Px(40)).Focusable().
			OnKeyDown(func(ev *ui.InputEvent) {
				if idx, ok := ta.MatchKey(ev, len(items), got,
					func(i int) string { return items[i] },
					func(i int) bool { return disabled[i] },
				); ok {
					got = idx
					ev.StopPropagation()
				}
			})
	}, uitest.TestViewOptions{Width: 220, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	keyRoot, _ := tv.View.FocusedKey()
	_ = keyRoot
	// Click to focus root box.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20})
	tv.StepFrame(16 * time.Millisecond)

	// "ap" -> Apple (0), wait, type 'a' then 'p'+'r' -> Apricot (1).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Timestamp: 100 * time.Millisecond})
	if got != 0 {
		t.Fatalf("after 'a' got=%d, want 0 (Apple)", got)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyP, Timestamp: 150 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyR, Timestamp: 200 * time.Millisecond})
	if got != 1 {
		t.Fatalf("after 'apr' got=%d, want 1 (Apricot)", got)
	}

	// After ResetDelay (>500ms), typing 'b' skips disabled Banana (2) -> Blueberry (3).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyB, Timestamp: 900 * time.Millisecond})
	if got != 3 {
		t.Fatalf("after reset+'b' got=%d, want 3 (Blueberry)", got)
	}

	// Repeated 'a' cycles Apple (0) -> Apricot (1).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Timestamp: 1600 * time.Millisecond})
	if got != 0 {
		t.Fatalf("first 'a' got=%d, want 0", got)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Timestamp: 1700 * time.Millisecond})
	if got != 1 {
		t.Fatalf("second 'a' got=%d, want 1", got)
	}
}

func TestSelectionModelSingleMultipleRangeAndReactivity(t *testing.T) {
	t.Parallel()
	items := []string{"one", "two", "three", "four"}
	sel := focus.NewSelectionModel(focus.SelectionMultiple, "two")
	var changes [][]string
	sel.SetOnChange(func(cur []string) { changes = append(changes, cur) })

	// Reactive rebuild count check inside Scope.
	scopeBuilds := 0
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Scope(c, func(c *ui.Ctx) {
			scopeBuilds++
			_ = sel.Version(c)
		})
	}, uitest.TestViewOptions{Width: 100, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if !sel.IsSelected("two") || sel.Count() != 1 {
		t.Fatalf("initial selection = %v", sel.Items())
	}

	// Shift+Click "four" -> selects range [two, three, four]
	sel.HandleClick(items, "four", input.ModShift, nil)
	if !slices.Equal(sel.Items(), []string{"two", "three", "four"}) {
		t.Fatalf("Shift+Click range = %v", sel.Items())
	}

	// Ctrl+Click "three" -> removes "three"
	sel.HandleClick(items, "three", input.ModCtrl, nil)
	if !slices.Equal(sel.Items(), []string{"two", "four"}) {
		t.Fatalf("Ctrl+Click toggle = %v", sel.Items())
	}

	tv.StepFrame(16 * time.Millisecond)
	if scopeBuilds < 2 {
		t.Fatalf("expected reactive Version subscription rebuild, builds=%d", scopeBuilds)
	}

	sel.SelectAll(items, func(s string) bool { return s == "two" })
	if !slices.Equal(sel.Items(), []string{"one", "three", "four"}) {
		t.Fatalf("SelectAll with disabled = %v", sel.Items())
	}

	sel.SetMode(focus.SelectionSingle)
	if !slices.Equal(sel.Items(), []string{"one"}) {
		t.Fatalf("SetMode(Single) = %v, want [one]", sel.Items())
	}
	if len(changes) == 0 {
		t.Fatal("expected OnChange callbacks")
	}
}

func TestHoverDelayGroupWarmupAndCooldown(t *testing.T) {
	t.Parallel()
	grp := focus.NewHoverDelayGroup(focus.HoverDelayOpts{
		OpenDelay:  400 * time.Millisecond,
		CloseDelay: 50 * time.Millisecond,
		SkipDelay:  300 * time.Millisecond,
	})
	id1 := grp.AllocID()
	id2 := grp.AllocID()
	if grp.EffectiveOpenDelay(100*time.Millisecond) != 400*time.Millisecond {
		t.Fatal("cold group must wait OpenDelay")
	}
	grp.Activate(id1)
	if !grp.IsWarm(200*time.Millisecond) || grp.EffectiveOpenDelay(200*time.Millisecond) != 0 {
		t.Fatal("open group must be warm with 0 EffectiveOpenDelay")
	}
	grp.Deactivate(id1, 500*time.Millisecond)
	if grp.EffectiveOpenDelay(650*time.Millisecond) != 0 {
		t.Fatal("within SkipDelay cooldown must have 0 EffectiveOpenDelay")
	}
	grp.Activate(id2)
	if grp.ActiveID(nil) != id2 {
		t.Fatalf("ActiveID = %d, want %d", grp.ActiveID(nil), id2)
	}
	grp.Deactivate(id2, 700*time.Millisecond)
	if grp.EffectiveOpenDelay(1100*time.Millisecond) != 400*time.Millisecond {
		t.Fatal("after SkipDelay expires must reset to full OpenDelay")
	}
}
