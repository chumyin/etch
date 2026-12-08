package control_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)


func TestDisclosureKeepMountedPreservesState(t *testing.T) {
	t.Parallel()
	open := ui.NewState(true)
	var innerState *ui.State[int]

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(200), ui.Hug).Body(func() {
			control.Disclosure(c, open,
				func(c *ui.Ctx, h ui.Handle, isOpen bool) {
					h.Size(ui.Fill, ui.Px(28))
				},
					innerState = ui.Use(c, func() *ui.State[int] { return ui.NewState(0) })
					ui.Box(c).Size(ui.Fill, ui.Px(30))
				},
				control.DisclosureOpts{
					Label:       "Advanced",
					KeepMounted: true,
				},
			)
		})
	}, uitest.TestViewOptions{Width: 240, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	innerState.Set(77)
	firstPtr := innerState

	// Close -> collapses panel without unmounting inner state
	open.Set(false)
	tv.StepFrame(16 * time.Millisecond)

	// Re-open -> innerState pointer and value are preserved!
	open.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if innerState != firstPtr || innerState.Peek() != 77 {
		t.Fatalf("KeepMounted failed to preserve state: ptrSame=%v val=%d", innerState == firstPtr, innerState.Peek())
	}
}

func TestAccordionSingleCollapsibleMultipleAndRovingHeaders(t *testing.T) {
	t.Parallel()
	sections := []string{"General", "Security", "Billing", "Danger"}
	openSingle := ui.NewState([]string{"General"})
	var headerRefs [4]*ui.Ref
	var changes [][]string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Accordion(c, openSingle, sections, func(c *ui.Ctx, sec string, parts control.AccordionItemParts) {
			ref := ui.UseRef(c)
			headerRefs[parts.Index] = ref
			parts.Header.Ref(ref).Size(ui.Px(200), ui.Px(30))
				ui.Box(c).Size(ui.Px(200), ui.Px(40))
			})
		}, control.AccordionOpts[string]{
			Label:        "Settings",
			Collapsible:  false,
			ItemLabel:    func(s string) string { return s },
			ItemDisabled: func(s string) bool { return s == "Billing" },
			OnOpenChange: func(cur []string) { changes = append(changes, cur) },
		})
	}, uitest.TestViewOptions{Width: 240, Height: 260, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Non-collapsible single mode: pressing Space on open "General" keeps it open
	headerRefs[0].Focus()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if !slices.Equal(openSingle.Peek(), []string{"General"}) {
		t.Fatalf("non-collapsible openSingle = %v, want [General]", openSingle.Peek())
	}

	// ArrowDown -> Security(1), Space opens Security and closes General
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	if !headerRefs[1].IsFocused() {
		t.Fatal("ArrowDown did not focus Security header")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if !slices.Equal(openSingle.Peek(), []string{"Security"}) {
		t.Fatalf("openSingle = %v, want [Security]", openSingle.Peek())
	}

	// ArrowDown skips disabled Billing(2) -> Danger(3)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	if !headerRefs[3].IsFocused() {
		t.Fatal("ArrowDown did not skip disabled Billing header to Danger")
	}

	// Home -> General(0)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	tv.StepFrame(16 * time.Millisecond)
	if !headerRefs[0].IsFocused() {
		t.Fatal("Home did not focus first header")
	}

	// Verify ARIA RoleDisclosure + Controls on Security
	tree, _ := tv.Harness.AccessTree()
	secNode, ok := findAccessByLabel(tree, "Security")
	if !ok || secNode.Role != input.RoleDisclosure || secNode.States&input.AccessExpanded == 0 || len(secNode.Controls) != 1 {
		t.Fatalf("unexpected open Accordion header AccessNode: ok=%v %+v", ok, secNode)
	}
	if len(changes) != 1 || !slices.Equal(changes[0], []string{"Security"}) {
		t.Fatalf("Accordion OnOpenChange = %v", changes)
	}
}

func TestAccordionMultipleOpenAndClose(t *testing.T) {
	t.Parallel()
	sections := []string{"One", "Two", "Three"}
	openMulti := ui.NewState([]string{"One"})
	var headerRefs [3]*ui.Ref

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.Accordion(c, openMulti, sections, func(c *ui.Ctx, sec string, parts control.AccordionItemParts) {
			ref := ui.UseRef(c)
			headerRefs[parts.Index] = ref
			parts.Header.Ref(ref).Size(ui.Px(200), ui.Px(28))
				ui.Box(c).Size(ui.Px(200), ui.Px(30))
			})
		}, control.AccordionOpts[string]{
			Multiple: true,
		})
	}, uitest.TestViewOptions{Width: 240, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Open Two while One stays open
	headerRefs[1].Focus()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if !slices.Equal(openMulti.Peek(), []string{"One", "Two"}) {
		t.Fatalf("Multiple Accordion open = %v, want [One Two]", openMulti.Peek())
	}

	// Close One
	headerRefs[0].Focus()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if !slices.Equal(openMulti.Peek(), []string{"Two"}) {
		t.Fatalf("Multiple Accordion after close = %v, want [Two]", openMulti.Peek())
	}
}
