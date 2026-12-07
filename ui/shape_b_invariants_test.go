package ui_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestInvariantConditionalKeyPreservesFollowingSiblings(t *testing.T) {
	t.Parallel()
	showExtra := ui.NewState(false)
	var siblingRef *ui.Ref
	var siblingCounter *ui.State[int]

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(200), ui.Px(120)).Body(func() {
			if showExtra.Get(c) {
				ui.Key(c, "extra", func() {
					_ = ui.UseState(c, "extra")
					ui.Box(c).Size(ui.Px(40), ui.Px(20))
				})
			}
			siblingRef = ui.UseRef(c)
			siblingCounter = ui.UseState(c, 100)
			ui.Box(c).Ref(siblingRef).Size(ui.Px(60), ui.Px(24)).Focusable()
		})
	}, uitest.TestViewOptions{Width: 220, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	initialKey := siblingRef.Key()
	if initialKey == 0 {
		t.Fatal("expected non-zero sibling key")
	}
	siblingCounter.Set(250)
	tv.StepFrame(16 * time.Millisecond)

	// Toggle false -> true: unkeyed following sibling keeps exact identity and state.
	showExtra.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if got := siblingRef.Key(); got != initialKey {
		t.Fatalf("false -> true shifted sibling key: got %d, want %d", got, initialKey)
	}
	if got := siblingCounter.Peek(); got != 250 {
		t.Fatalf("false -> true reset sibling UseState: got %d, want 250", got)
	}

	// Toggle true -> false: unkeyed following sibling stays intact in place.
	showExtra.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if got := siblingRef.Key(); got != initialKey {
		t.Fatalf("true -> false shifted sibling key: got %d, want %d", got, initialKey)
	}
	if got := siblingCounter.Peek(); got != 250 {
		t.Fatalf("true -> false reset sibling UseState: got %d, want 250", got)
	}
	tv.AssertNoDevWarnings(t)
}

func TestInvariantSteadyRebuildZeroAllocs(t *testing.T) {
	tick := ui.NewState(0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(200), ui.Px(120)).Body(func() {
			ui.Scope(c, func(c *ui.Ctx) {
				v := tick.Get(c)
				_ = v
				ui.Key(c, "str-k", func() {
					st := ui.UseState(c, 1)
					_ = st.Peek()
					r := ui.UseRef(c)
					ui.Box(c).Ref(r).Size(ui.Px(20), ui.Px(20))
				})
				ui.Key(c, 42, func() {
					st := ui.UseState(c, 2)
					_ = st.Peek()
					r := ui.UseRef(c)
					ui.Box(c).Ref(r).Size(ui.Px(20), ui.Px(20))
				})
				ui.Key(c, uint64(0xdeadbeef), func() {
					st := ui.UseState(c, 3)
					_ = st.Peek()
					r := ui.UseRef(c)
					ui.Box(c).Ref(r).Size(ui.Px(20), ui.Px(20))
				})
			})
		})
	}, uitest.TestViewOptions{Width: 220, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Warm up both paths.
	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	tick.Set(2)
	tv.StepFrame(16 * time.Millisecond)

	i := 2
	allocs := testing.AllocsPerRun(50, func() {
		i++
		tick.Set(i)
		tv.StepFrame(16 * time.Millisecond)
	})
	if allocs != 0 {
		t.Fatalf("steady Key(str/int/u64)+UseState+UseRef+Handle.Ref rebuild allocs = %v, want 0", allocs)
	}
	tv.AssertNoDevWarnings(t)
}

func TestInvariantAccessRelationsUseRefsAndClearOnUnmount(t *testing.T) {
	t.Parallel()
	showTargets := ui.NewState(true)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(240), ui.Px(160)).Body(func() {
			ctrlRef := ui.UseRef(c)
			descRef := ui.UseRef(c)
			errRef := ui.UseRef(c)

			ui.Box(c).Size(ui.Px(120), ui.Px(32)).Focusable().
				Access(ui.Access{
					Role:        input.RoleButton,
					Label:       "TargetButton",
					Controls:    []*ui.Ref{ctrlRef},
					DescribedBy: []*ui.Ref{descRef},
				}).
				AddErrorMessage(errRef)

			if showTargets.Get(c) {
				ui.Key(c, "targets", func() {
					ui.Box(c).Ref(ctrlRef).Size(ui.Px(40), ui.Px(20)).
						Access(ui.Access{Role: input.RoleRegion, Label: "ControlledRegion"})
					ui.Text(c, "Help text", ui.TextStyle{}).Ref(descRef)
					ui.Text(c, "Error text", ui.TextStyle{}).Ref(errRef)
				})
			}
		})
	}, uitest.TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	findAX := func(id uint64) input.AccessNode {
		tree := tv.AccessTree()
		for i := range tree.Nodes {
			if tree.Nodes[i].ID == id {
				return tree.Nodes[i]
			}
		}
		t.Fatalf("missing access node %d", id)
		return input.AccessNode{}
	}

	btn := tv.MustFindByRole(t, input.RoleButton, "TargetButton")
	an := findAX(btn.ID)
	if len(an.Controls) != 1 || len(an.DescribedBy) != 1 || len(an.ErrorMessage) != 1 {
		t.Fatalf("expected 1 target in Controls/DescribedBy/ErrorMessage, got ctrl=%v desc=%v err=%v",
			an.Controls, an.DescribedBy, an.ErrorMessage)
	}

	// Unmounting the Ref targets clears resolved accessibility relations on the next sync.
	showTargets.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	an = findAX(btn.ID)
	if len(an.Controls) != 0 || len(an.DescribedBy) != 0 || len(an.ErrorMessage) != 0 {
		t.Fatalf("expected cleared relations after target unmount, got ctrl=%v desc=%v err=%v",
			an.Controls, an.DescribedBy, an.ErrorMessage)
	}
	tv.AssertNoDevWarnings(t)
}

func TestInvariantUITestDiagnosticsDefaultOnAndOptOut(t *testing.T) {
	t.Parallel()
	dupBuilder := func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(120), ui.Px(80)).Body(func() {
			r := ui.UseRef(c)
			ui.Box(c).Ref(r).Size(ui.Px(20), ui.Px(20))
			ui.Box(c).Ref(r).Size(ui.Px(20), ui.Px(20))
		})
	}

	// Default uitest captures warnings automatically.
	tvOn, err := uitest.NewTestView(dupBuilder, uitest.TestViewOptions{
		Width: 120, Height: 80, Scale: 1, Backend: "software",
	})
	if err != nil {
		t.Fatalf("NewTestView default: %v", err)
	}
	tvOn.StepFrame(0)
	warns := tvOn.DevWarnings()
	tvOn.Close()
	if len(warns) == 0 {
		t.Fatal("expected default NewTestView to capture duplicate_ref warning")
	}

	// Explicit opt-out disables diagnostics capture.
	tvOff, err := uitest.NewTestView(dupBuilder, uitest.TestViewOptions{
		Width: 120, Height: 80, Scale: 1, Backend: "software", DisableDiagnostics: true,
	})
	if err != nil {
		t.Fatalf("NewTestView opt-out: %v", err)
	}
	tvOff.StepFrame(0)
	offWarns := tvOff.DevWarnings()
	tvOff.Close()
	if len(offWarns) != 0 {
		t.Fatalf("expected DisableDiagnostics: true to suppress warnings, got %+v", offWarns)
	}
}
