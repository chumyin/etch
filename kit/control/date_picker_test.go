package control_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestDatePickerSingleOpenSelectAutoCloseAndFocusRestore(t *testing.T) {
	t.Parallel()

	selected := ui.NewState(time.Time{})
	open := ui.NewState(false)
	trigRef := ui.NewRef()
	var dismissReasons []focus.DismissReason
	var gotSelected []time.Time

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			control.DatePicker(c, control.DatePickerOpts{
				Selected:     selected,
				Open:         open,
				DefaultMonth: utcDate(2026, time.April, 1),
				Today:        utcDate(2026, time.April, 10),
				Label:        "Start date",
				Placeholder:  "Pick a date",
				OnSelect:     func(d time.Time) { gotSelected = append(gotSelected, d) },
				OnDismiss:    func(r focus.DismissReason) { dismissReasons = append(dismissReasons, r) },
				RenderTrigger: func(c *ui.Ctx, h ui.Handle, st control.DatePickerTriggerState) {
					h.Ref(trigRef).Size(ui.Px(160), ui.Px(32)).Body(func() {
						ui.Text(c, st.Text, ui.TextStyle{})
					})
				},
			}).Pos(20, 20)
		})
	}, uitest.TestViewOptions{Width: 400, Height: 360, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	// Verify initial AX state.
	tree, _ := tv.Harness().AccessTree()
	var trigNode *uitest.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RoleButton && tree.Nodes[i].Label == "Start date" {
			trigNode = &tree.Nodes[i]
			break
		}
	}
	if trigNode == nil || trigNode.HasPopup != input.PopupGrid || trigNode.States&input.AccessExpanded != 0 {
		t.Fatalf("unexpected initial trigger AX node: %+v", trigNode)
	}

	// Click trigger to open.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 60, Y: 36, Button: 0, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 60, Y: 36, Button: 0})
	tv.StepFrame(16 * time.Millisecond)

	if !open.Peek() {
		t.Fatal("expected DatePicker open after click")
	}

	// Popup dialog and grid should be mounted and linked via Controls.
	tree, _ = tv.Harness().AccessTree()
	trigNode = nil
	var dialogNode, gridNode *uitest.AccessNode
	for i := range tree.Nodes {
		switch tree.Nodes[i].Role {
		case input.RoleButton:
			if tree.Nodes[i].Label == "Start date" {
				trigNode = &tree.Nodes[i]
			}
		case input.RoleDialog:
			dialogNode = &tree.Nodes[i]
		case input.RoleGrid:
			gridNode = &tree.Nodes[i]
		}
	}
	if trigNode == nil || dialogNode == nil || gridNode == nil || trigNode.States&input.AccessExpanded == 0 {
		t.Fatalf("expected expanded trigger + RoleDialog + RoleGrid: trig=%+v dlg=%+v grid=%+v", trigNode, dialogNode, gridNode)
	}
	if len(trigNode.Controls) != 1 || trigNode.Controls[0] != dialogNode.ID {
		t.Fatalf("trigger Controls = %v, want [%d]", trigNode.Controls, dialogNode.ID)
	}

	// Calendar auto-focused Today (Apr 10). ArrowRight moves to Apr 11, Enter selects and auto-closes.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)

	if open.Peek() {
		t.Fatal("expected DatePicker closed after single-date selection")
	}
	if len(gotSelected) != 1 || gotSelected[0].Format("2006-01-02") != "2026-04-11" {
		t.Fatalf("gotSelected = %v, want [2026-04-11]", gotSelected)
	}
	if selected.Peek().Format("2006-01-02") != "2026-04-11" {
		t.Fatalf("selected = %v, want 2026-04-11", selected.Peek())
	}
	if len(dismissReasons) != 1 || dismissReasons[0] != focus.DismissSelection {
		t.Fatalf("dismissReasons = %v, want [DismissSelection]", dismissReasons)
	}
	if !trigRef.IsFocused() {
		t.Fatal("expected focus restored to trigger after selection close")
	}

	tv.AssertNoDevWarnings(t)
}

func TestDatePickerRangeStaysOpenUntilComplete(t *testing.T) {
	t.Parallel()

	rng := ui.NewState(control.DateRange{})
	open := ui.NewState(false)
	trigRef := ui.NewRef()
	cellRefs := map[string]*ui.Ref{}
	var trigText string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			control.DatePicker(c, control.DatePickerOpts{
				Mode:         control.CalendarRange,
				Range:        rng,
				Open:         open,
				DefaultMonth: utcDate(2026, time.April, 1),
				Today:        utcDate(2026, time.April, 10),
				RenderTrigger: func(c *ui.Ctx, h ui.Handle, st control.DatePickerTriggerState) {
					trigText = st.Text
					h.Ref(trigRef).Size(ui.Px(200), ui.Px(32)).Body(func() {
						ui.Text(c, st.Text, ui.TextStyle{})
					})
				},
				RenderCell: func(c *ui.Ctx, h ui.Handle, st control.CalendarCellState) {
					key := st.Date.Format("2006-01-02")
					r, ok := cellRefs[key]
					if !ok {
						r = ui.NewRef()
						cellRefs[key] = r
					}
					h.Ref(r).Size(ui.Px(24), ui.Px(22)).Body(func() {
						ui.Text(c, strconv.Itoa(st.Date.Day()), ui.TextStyle{})
					})
				},
			}).Pos(20, 20)
		})
	}, uitest.TestViewOptions{Width: 400, Height: 360, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Open via keyboard Enter on trigger.
	trigRef.Focus()
	tv.StepFrame(0)
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("expected range DatePicker open")
	}

	// First date (Apr 18) keeps popup open.
	cellRefs["2026-04-18"].Focus()
	tv.StepFrame(0)
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("expected range DatePicker to stay open after picking start date only")
	}

	// Second date earlier than start (Apr 12) normalizes and auto-closes.
	cellRefs["2026-04-12"].Focus()
	tv.StepFrame(0)
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected range DatePicker closed after completing range")
	}
	got := rng.Peek()
	if got.Start.Format("2006-01-02") != "2026-04-12" || got.End.Format("2006-01-02") != "2026-04-18" {
		t.Fatalf("range = %+v, want [2026-04-12, 2026-04-18]", got)
	}
	if trigText != "2026-04-12 – 2026-04-18" {
		t.Fatalf("trigText = %q, want 2026-04-12 – 2026-04-18", trigText)
	}
	if !trigRef.IsFocused() {
		t.Fatal("expected focus restored to trigger after range completion")
	}

	tv.AssertNoDevWarnings(t)
}

func TestDatePickerDismissEscapeOutsideAndTriggerToggle(t *testing.T) {
	t.Parallel()

	open := ui.NewState(false)
	trigRef := ui.NewRef()
	var reasons []focus.DismissReason

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			control.DatePicker(c, control.DatePickerOpts{
				Open:         open,
				DefaultMonth: utcDate(2026, time.April, 1),
				Today:        utcDate(2026, time.April, 10),
				OnDismiss:    func(r focus.DismissReason) { reasons = append(reasons, r) },
				RenderTrigger: func(c *ui.Ctx, h ui.Handle, st control.DatePickerTriggerState) {
					h.Ref(trigRef).Size(ui.Px(160), ui.Px(32)).Body(func() {
						ui.Text(c, st.Text, ui.TextStyle{})
					})
				},
			}).Pos(20, 20)
		})
	}, uitest.TestViewOptions{Width: 400, Height: 360, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Open -> Escape dismisses and restores focus.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 60, Y: 36, Button: 0, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 60, Y: 36, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("expected open after click")
	}
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected closed after Escape")
	}
	if !trigRef.IsFocused() {
		t.Fatal("expected trigger focused after Escape")
	}

	// Open -> click outside dismisses with DismissOutside.
	if b, ok := trigRef.Bounds(); !ok || b.X != 20 || b.Y != 20 {
		t.Fatalf("trigger bounds drifted after Escape rebuild: %+v (ok=%v), want X=20 Y=20", b, ok)
	}
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 60, Y: 36, Button: 0, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 60, Y: 36, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("expected reopened")
	}
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 380, Y: 340, Button: 0, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 380, Y: 340, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected closed after outside click")
	}

	// Open -> click trigger closes cleanly without immediately reopening.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 60, Y: 36, Button: 0, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 60, Y: 36, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if !open.Peek() {
		t.Fatal("expected open before trigger re-click")
	}
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 60, Y: 36, Button: 0, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 60, Y: 36, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if open.Peek() {
		t.Fatal("expected closed after clicking open trigger")
	}

	if len(reasons) != 3 ||
		reasons[0] != focus.DismissEscape ||
		reasons[1] != focus.DismissOutside ||
		reasons[2] != focus.DismissOutside {
		t.Fatalf("unexpected dismiss reasons: %v", reasons)
	}

	tv.AssertNoDevWarnings(t)
}

func TestDatePickerTriggerIgnoresModifiedActivateKeys(t *testing.T) {
	t.Parallel()
	for _, mod := range []input.Modifiers{input.ModPrimary, input.ModCtrl, input.ModSuper, input.ModAlt} {
		for _, key := range []input.Key{input.KeyEnter, input.KeySpace} {
			open := ui.NewState(false)
			trigRef := ui.NewRef()
			shortcutHits := 0
			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				ui.OnWindowShortcut(c, key, mod, func() { shortcutHits++ })
				control.DatePicker(c, control.DatePickerOpts{
					Open: open,
					RenderTrigger: func(c *ui.Ctx, h ui.Handle, st control.DatePickerTriggerState) {
						h.Ref(trigRef).Size(ui.Px(140), ui.Px(30))
					},
				})
			}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView: %v", err)
			}
			tv.StepFrame(0)
			trigRef.Focus()
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: key, Mods: mod})
			tv.StepFrame(0)
			tv.Close()

			if open.Peek() {
				t.Fatalf("mod=%v key=%v opened DatePicker", mod, key)
			}
			if shortcutHits != 1 {
				t.Fatalf("mod=%v key=%v shortcutHits=%d, want 1", mod, key, shortcutHits)
			}
		}
	}
}
