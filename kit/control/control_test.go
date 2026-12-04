package control_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func findAccessByLabel(tree *input.AccessTree, label string) (input.AccessNode, bool) {
	if tree == nil {
		return input.AccessNode{}, false
	}
	for _, n := range tree.Nodes {
		if n.Label == label {
			return n, true
		}
	}
	return input.AccessNode{}, false
}

func TestButtonKeyBindingKeyboardDisabledBusyAndPreserveFocus(t *testing.T) {
	clicks := 0
	var customActions []input.AccessActionKind
	disabled := ui.NewState(false)
	busy := ui.NewState(true)
	var btnKey, expectedBtnKey, fieldKey, toolbarKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			expectedBtnKey = c.KeyStrID("saveBtn")
			btn := control.Button(c.KeyStr("saveBtn"), func() { clicks++ }, control.ButtonOpts{
				Label:        "Save",
				Description:  "Persist changes",
				TestID:       "save-btn",
				KeyShortcuts: "Ctrl+S",
				Disabled:     disabled.Get(c),
				Busy:         busy.Get(c),
				OnAction: func(kind input.AccessActionKind) {
					customActions = append(customActions, kind)
				},
			}).Size(ui.Px(100), ui.Px(32)).Pos(0, 0)
			btnKey = btn.Key()

			field := ui.Box(c.KeyStr("editor")).Size(ui.Px(100), ui.Px(32)).Pos(0, 40).Focusable()
			fieldKey = field.Key()

			tb := control.Button(c.KeyStr("bold"), func() { clicks++ }, control.ButtonOpts{
				Label:         "Bold",
				PreserveFocus: true,
			}).Size(ui.Px(80), ui.Px(32)).Pos(0, 80)
			toolbarKey = tb.Key()
		})
	}, uitest.TestViewOptions{Width: 200, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if btnKey == 0 || btnKey != expectedBtnKey {
		t.Fatalf("c.KeyStr did not bind to returned Button handle: got %v, want %v", btnKey, expectedBtnKey)
	}

	tree, _ := tv.Harness.AccessTree()
	an, ok := findAccessByLabel(tree, "Save")
	if !ok {
		t.Fatal("expected Save button in AccessTree")
	}
	if an.Role != input.RoleButton || an.TestID != "save-btn" || an.KeyShortcuts != "Ctrl+S" ||
		an.States&input.AccessBusy == 0 || an.States&input.AccessFocusable == 0 || an.Actions&input.ActionPress == 0 {
		t.Fatalf("unexpected Button AccessNode: %+v", an)
	}

	// Click + Enter + Space
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 16})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 16, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 16})
	tv.View.Focus(btnKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	if clicks != 3 {
		t.Fatalf("clicks = %d, want 3", clicks)
	}

	// AccessPress triggers both onClick and OnAction
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: an.ID, Action: input.AccessPress})
	if clicks != 4 || len(customActions) != 1 || customActions[0] != input.AccessPress {
		t.Fatalf("AccessPress failed: clicks=%d customActions=%v", clicks, customActions)
	}

	// PreserveFocus toolbar button keeps focus on editor
	tv.View.Focus(fieldKey)
	if !tv.View.IsFocused(fieldKey) {
		t.Fatal("editor did not receive focus")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 96})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 96, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 96})
	if !tv.View.IsFocused(fieldKey) || tv.View.IsFocused(toolbarKey) {
		t.Fatal("PreserveFocus button should not steal focus from editor")
	}
	if clicks != 5 {
		t.Fatalf("PreserveFocus button click not invoked, clicks=%d", clicks)
	}

	// Disabled ignores click, keyboard, and AccessPress
	disabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 16})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 16, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 16})
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: an.ID, Action: input.AccessPress})
	if clicks != 5 {
		t.Fatalf("disabled button still activated, clicks=%d", clicks)
	}
	tree, _ = tv.Harness.AccessTree()
	an, _ = findAccessByLabel(tree, "Save")
	if an.States&input.AccessDisabled == 0 {
		t.Fatalf("expected AccessDisabled on disabled button, got %v", an.States)
	}
}

func TestToggleButtonZeroParentRebuildAndARIA(t *testing.T) {
	pressed := ui.NewState(false)
	rootBuilds := 0
	var changes []bool
	var tbKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		control.ToggleButton(c.KeyStr("mute"), pressed, func(c *ui.Ctx, h ui.Handle, on bool) {
			tbKey = h.Key()
			h.Size(ui.Px(80), ui.Px(30))
		}, control.ToggleButtonOpts{
			Label:    "Mute",
			OnChange: func(b bool) { changes = append(changes, b) },
		})
	}, uitest.TestViewOptions{Width: 120, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 15})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 15, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 15})
	tv.StepFrame(16 * time.Millisecond)

	if !pressed.Peek() || rootBuilds != 1 {
		t.Fatalf("pressed=%v rootBuilds=%d, want true and 1", pressed.Peek(), rootBuilds)
	}

	tree, _ := tv.Harness.AccessTree()
	an, ok := findAccessByLabel(tree, "Mute")
	if !ok || an.Role != input.RoleToggleButton || an.States&input.AccessChecked == 0 {
		t.Fatalf("unexpected ToggleButton AccessNode: ok=%v %+v", ok, an)
	}

	tv.View.Focus(tbKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if pressed.Peek() || !slices.Equal(changes, []bool{true, false}) {
		t.Fatalf("pressed=%v changes=%v", pressed.Peek(), changes)
	}
}

func TestLinkEnterOnlyAndCurrent(t *testing.T) {
	navs := 0
	var linkKey, wantKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		wantKey = c.KeyStrID("docs")
		h := control.Link(c.KeyStr("docs"), func() { navs++ }, control.LinkOpts{
			Label:   "Docs",
			Current: input.CurrentPage,
		}).Size(ui.Px(100), ui.Px(28))
		linkKey = h.Key()
	}, uitest.TestViewOptions{Width: 140, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if linkKey != wantKey {
		t.Fatalf("c.KeyStr did not bind to Link Handle: %v vs %v", linkKey, wantKey)
	}

	tree, _ := tv.Harness.AccessTree()
	an, ok := findAccessByLabel(tree, "Docs")
	if !ok || an.Role != input.RoleLink || an.Current != input.CurrentPage {
		t.Fatalf("unexpected Link AccessNode: ok=%v %+v", ok, an)
	}

	tv.View.Focus(linkKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	if navs != 0 {
		t.Fatalf("WAI-ARIA Link must NOT activate on KeySpace, navs=%d", navs)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	if navs != 1 {
		t.Fatalf("Link must activate on KeyEnter, navs=%d", navs)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 14})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 14, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 14})
	if navs != 2 {
		t.Fatalf("Link click navs=%d, want 2", navs)
	}
}

func TestCheckboxTriStateReadOnlyInvalidAndSwitch(t *testing.T) {
	cbState := ui.NewState(control.CheckUnchecked)
	readOnly := ui.NewState(false)
	invalid := ui.NewState(true)
	swState := ui.NewState(false)
	var cbKey, swKey ui.NodeKey
	rootBuilds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			errKey := c.KeyStrID("errMsg")
			ui.Text(c.KeyStr("errMsg"), "Required", ui.TextStyle{}).Pos(0, 80)

			control.Checkbox(c.KeyStr("agree"), cbState, func(c *ui.Ctx, h ui.Handle, st control.CheckState) {
				cbKey = h.Key()
				h.Size(ui.Px(24), ui.Px(24)).Pos(0, 0)
			}, control.CheckboxOpts{
				Label:           "Agree",
				ReadOnly:        readOnly.Get(c),
				Invalid:         invalid.Get(c),
				ErrorMessage:    []ui.NodeKey{errKey},
				AllowMixedCycle: true,
			})

			control.Switch(c.KeyStr("notif"), swState, func(c *ui.Ctx, h ui.Handle, on bool) {
				swKey = h.Key()
				h.Size(ui.Px(40), ui.Px(22)).Pos(0, 40)
			}, control.SwitchOpts{
				Label: "Notifications",
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Tri-state cycle: Unchecked -> Checked -> Mixed -> Unchecked
	tv.View.Focus(cbKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if cbState.Peek() != control.CheckChecked {
		t.Fatalf("after 1st Space = %v, want CheckChecked", cbState.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if cbState.Peek() != control.CheckMixed {
		t.Fatalf("after 2nd Space = %v, want CheckMixed", cbState.Peek())
	}
	tree, _ := tv.Harness.AccessTree()
	an, ok := findAccessByLabel(tree, "Agree")
	if !ok || an.Role != input.RoleCheckBox || an.States&input.AccessMixed == 0 ||
		an.States&input.AccessInvalid == 0 || len(an.ErrorMessage) != 1 {
		t.Fatalf("unexpected mixed/invalid Checkbox AccessNode: ok=%v %+v", ok, an)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if cbState.Peek() != control.CheckUnchecked {
		t.Fatalf("after 3rd Space = %v, want CheckUnchecked", cbState.Peek())
	}

	// ReadOnly blocks toggle
	readOnly.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	if cbState.Peek() != control.CheckUnchecked {
		t.Fatalf("ReadOnly checkbox must not change on Space")
	}

	// Switch toggles on Enter and Space without rebuilding root
	buildsBefore := rootBuilds
	tv.View.Focus(swKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if !swState.Peek() {
		t.Fatal("Switch did not toggle on Enter")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if swState.Peek() {
		t.Fatal("Switch did not toggle off on Space")
	}
	if rootBuilds != buildsBefore {
		t.Fatalf("Switch rebuilt parent scope: before=%d after=%d", buildsBefore, rootBuilds)
	}
	tree, _ = tv.Harness.AccessTree()
	swNode, ok := findAccessByLabel(tree, "Notifications")
	if !ok || swNode.Role != input.RoleSwitch {
		t.Fatalf("expected RoleSwitch, got ok=%v %+v", ok, swNode)
	}
}

func TestCheckboxGroupAndGroupCheckState(t *testing.T) {
	items := []string{"Read", "Write", "Exec"}
	isDis := func(s string) bool { return s == "Exec" }
	sel := focus.NewSelectionModel(focus.SelectionMultiple, "Read")

	if got := control.GroupCheckState(sel, items, isDis); got != control.CheckMixed {
		t.Fatalf("GroupCheckState(Read) = %v, want CheckMixed", got)
	}
	sel.SelectAll(items, isDis)
	if got := control.GroupCheckState(sel, items, isDis); got != control.CheckChecked {
		t.Fatalf("GroupCheckState(all enabled) = %v, want CheckChecked", got)
	}
	sel.Clear()
	if got := control.GroupCheckState(sel, items, isDis); got != control.CheckUnchecked {
		t.Fatalf("GroupCheckState(none) = %v, want CheckUnchecked", got)
	}

	rootBuilds := 0
	var wantGrpKey, grpKey ui.NodeKey
	var itemKeys [3]ui.NodeKey
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		wantGrpKey = c.KeyStrID("perms")
		h := control.CheckboxGroup(c.KeyStr("perms"), sel, items, func(c *ui.Ctx, ih ui.Handle, item string, checked bool) {
			for i, s := range items {
				if s == item {
					itemKeys[i] = ih.Key()
				}
			}
			ih.Size(ui.Px(100), ui.Px(24))
		}, control.CheckboxGroupOpts[string]{
			Label:        "Permissions",
			ItemLabel:    func(s string) string { return s },
			ItemDisabled: isDis,
		})
		grpKey = h.Key()
	}, uitest.TestViewOptions{Width: 160, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if grpKey != wantGrpKey {
		t.Fatalf("CheckboxGroup key mismatch: %v vs %v", grpKey, wantGrpKey)
	}
	tv.View.Focus(itemKeys[0])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if !sel.IsSelected("Read") || rootBuilds != 1 {
		t.Fatalf("selected=%v rootBuilds=%d", sel.Items(), rootBuilds)
	}
	// Disabled item Exec ignores click
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 60})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 60, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 60})
	tv.StepFrame(16 * time.Millisecond)
	if sel.IsSelected("Exec") {
		t.Fatal("disabled CheckboxGroup item should not toggle")
	}
}

func TestRadioGroupRovingSkipDisabledReadOnlyAndSegmented(t *testing.T) {
	items := []string{"Day", "Week", "Month", "Year"}
	active := ui.NewState("Day")
	rootBuilds := 0
	var itemKeys [4]ui.NodeKey
	var changes []string
	var states [4]control.RadioItemState
	var wantSegKey, segKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		wantSegKey = c.KeyStrID("rangeSeg")
		h := control.Segmented(c.KeyStr("rangeSeg"), active, items, func(c *ui.Ctx, ih ui.Handle, item string, st control.RadioItemState) {
			itemKeys[st.Index] = ih.Key()
			states[st.Index] = st
			ih.Size(ui.Px(60), ui.Px(28))
		}, control.RadioGroupOpts[string]{
			Label:        "Range",
			ItemLabel:    func(s string) string { return s },
			ItemDisabled: func(s string) bool { return s == "Week" },
			OnChange:     func(s string) { changes = append(changes, s) },
		})
		segKey = h.Key()
	}, uitest.TestViewOptions{Width: 280, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if segKey != wantSegKey {
		t.Fatalf("Segmented key mismatch: %v vs %v", segKey, wantSegKey)
	}

	tree, _ := tv.Harness.AccessTree()
	rgNode, ok := findAccessByLabel(tree, "Range")
	if !ok || rgNode.Role != input.RoleRadioGroup {
		t.Fatalf("expected RoleRadioGroup, got ok=%v %+v", ok, rgNode)
	}
	dayNode, ok := findAccessByLabel(tree, "Day")
	if !ok || dayNode.Role != input.RoleRadio || dayNode.States&input.AccessChecked == 0 ||
		dayNode.States&input.AccessSegment == 0 || dayNode.PosInSet != 1 || dayNode.SetSize != 4 {
		t.Fatalf("unexpected Segmented Radio AccessNode: ok=%v %+v", ok, dayNode)
	}

	// ArrowRight from Day(0) skips disabled Week(1) -> Month(2)
	tv.View.Focus(itemKeys[0])
	tv.StepFrame(16 * time.Millisecond)
	if !states[0].Focused {
		t.Fatal("expected Day state Focused=true")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if active.Peek() != "Month" || !tv.View.IsFocused(itemKeys[2]) {
		t.Fatalf("ArrowRight active=%q focused2=%v", active.Peek(), tv.View.IsFocused(itemKeys[2]))
	}

	// End -> Year(3), ArrowRight wraps -> Day(0)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	tv.StepFrame(16 * time.Millisecond)
	if active.Peek() != "Year" {
		t.Fatalf("End active=%q, want Year", active.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if active.Peek() != "Day" {
		t.Fatalf("wrap ArrowRight active=%q, want Day", active.Peek())
	}
	if rootBuilds != 1 {
		t.Fatalf("Segmented/RadioGroup rebuilt parent scope: rootBuilds=%d", rootBuilds)
	}
	if !slices.Equal(changes, []string{"Month", "Year", "Day"}) {
		t.Fatalf("OnChange sequence = %v", changes)
	}
}

func TestRadioGroupReadOnlyMovesFocusWithoutMutating(t *testing.T) {
	items := []string{"A", "B", "C"}
	active := ui.NewState("A")
	var keys [3]ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.RadioGroup(c, active, items, func(c *ui.Ctx, ih ui.Handle, item string, st control.RadioItemState) {
			keys[st.Index] = ih.Key()
			ih.Size(ui.Px(50), ui.Px(28))
		}, control.RadioGroupOpts[string]{
			ReadOnly: true,
		})
	}, uitest.TestViewOptions{Width: 200, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(keys[0])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !tv.View.IsFocused(keys[1]) {
		t.Fatal("ReadOnly RadioGroup should still rove focus")
	}
	if active.Peek() != "A" {
		t.Fatalf("ReadOnly RadioGroup must not change selection, got %q", active.Peek())
	}
}

func TestProgressAndMeterAndClassifyMeter(t *testing.T) {
	// ClassifyMeter unit checks covering all HTML <meter> regions
	// 1. Optimum in low region (< Low)
	lowOpt := control.MeterOpts{Min: 0, Max: 100, Low: 30, High: 70, Optimum: 15, HasLow: true, HasHigh: true, HasOptimum: true}
	if control.ClassifyMeter(10, lowOpt) != control.MeterOptimum {
		t.Fatal("expected MeterOptimum when val < low and optimum < low")
	}
	if control.ClassifyMeter(50, lowOpt) != control.MeterSuboptimum {
		t.Fatal("expected MeterSuboptimum when low <= val <= high and optimum < low")
	}
	if control.ClassifyMeter(85, lowOpt) != control.MeterCritical {
		t.Fatal("expected MeterCritical when val > high and optimum < low")
	}

	// 2. Optimum in high region (> High)
	highOpt := control.MeterOpts{Min: 0, Max: 100, Low: 30, High: 70, Optimum: 90, HasLow: true, HasHigh: true, HasOptimum: true}
	if control.ClassifyMeter(85, highOpt) != control.MeterOptimum {
		t.Fatal("expected MeterOptimum when val > high and optimum > high")
	}
	if control.ClassifyMeter(50, highOpt) != control.MeterSuboptimum {
		t.Fatal("expected MeterSuboptimum when low <= val <= high and optimum > high")
	}
	if control.ClassifyMeter(10, highOpt) != control.MeterCritical {
		t.Fatal("expected MeterCritical when val < low and optimum > high")
	}

	// 3. Optimum in middle region ([Low, High])
	midOpt := control.MeterOpts{Min: 0, Max: 100, Low: 30, High: 70, Optimum: 50, HasLow: true, HasHigh: true, HasOptimum: true}
	if control.ClassifyMeter(50, midOpt) != control.MeterOptimum {
		t.Fatal("expected MeterOptimum inside [low, high]")
	}
	if control.ClassifyMeter(10, midOpt) != control.MeterSuboptimum || control.ClassifyMeter(90, midOpt) != control.MeterSuboptimum {
		t.Fatal("expected MeterSuboptimum outside [low, high] when optimum in mid")
	}

	var pKey, wantPKey, mKey, wantMKey ui.NodeKey
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			wantPKey = c.KeyStrID("prog")
			pKey = control.Progress(c.KeyStr("prog"), 42, control.ProgressOpts{
				Min:       10,
				Max:       90,
				Label:     "Upload",
				ValueText: "42 of 90",
				TestID:    "upload-prog",
			}).Size(ui.Px(120), ui.Px(8)).Key()

			control.Progress(c.KeyStr("indet"), 0, control.ProgressOpts{
				Min:           5,
				Max:           50,
				Indeterminate: true,
				Label:         "Syncing",
			}).Size(ui.Px(120), ui.Px(8))

			wantMKey = c.KeyStrID("disk")
			mKey = control.Meter(c.KeyStr("disk"), 150, control.MeterOpts{
				Min:       0,
				Max:       100,
				Label:     "Disk",
				ValueText: "100%",
			}).Size(ui.Px(120), ui.Px(8)).Key()
		})
	}, uitest.TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if pKey != wantPKey || mKey != wantMKey {
		t.Fatalf("Progress/Meter KeyStr mismatch")
	}

	tree, _ := tv.Harness.AccessTree()
	pNode, ok := findAccessByLabel(tree, "Upload")
	if !ok || pNode.Role != input.RoleProgress || pNode.Min != 10 || pNode.Max != 90 || pNode.Now != 42 || pNode.Value != "42 of 90" || pNode.TestID != "upload-prog" {
		t.Fatalf("unexpected Progress AccessNode: ok=%v %+v", ok, pNode)
	}
	indetNode, ok := findAccessByLabel(tree, "Syncing")
	if !ok || indetNode.Role != input.RoleProgress || indetNode.Now != 4 { // Min(5) - 1 = 4
		t.Fatalf("expected Indeterminate Now = Min - 1 (4), got ok=%v %+v", ok, indetNode)
	}
	mNode, ok := findAccessByLabel(tree, "Disk")
	if !ok || mNode.Role != input.RoleMeter || mNode.Now != 100 {
		t.Fatalf("expected clamped RoleMeter Now=100, got ok=%v %+v", ok, mNode)
	}
}
