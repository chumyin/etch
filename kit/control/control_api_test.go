package control_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func newControlTestView(t *testing.T, w, h int, build func(c *ui.Ctx)) *uitest.TestView {
	t.Helper()
	tv, err := uitest.NewTestView(build, uitest.TestViewOptions{Width: w, Height: h, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	t.Cleanup(tv.Close)
	tv.StepFrame(0)
	return tv
}

// Regression: RangeSlider(c, nil, nil, ...) used to drop every commit because
// it wrote only to the caller's (nil) states instead of the fallback states.
func TestRangeSliderNilStatesCommitToFallback(t *testing.T) {
	t.Parallel()
	var last control.RangeSliderParts
	var changes [][2]float64
	tv := newControlTestView(t, 240, 40, func(c *ui.Ctx) {
		control.RangeSlider(c, nil, nil, func(c *ui.Ctx, p control.RangeSliderParts) {
			last = p
			p.Root.Size(ui.Px(200), ui.Px(24))
			p.Track().Size(ui.Px(200), ui.Px(6)).Pos(0, 9).Body(func() {
				p.LowThumb().TestID("rs-low").Size(ui.Px(14), ui.Px(14)).Pos(p.LowFraction*186, -4)
				p.HighThumb().TestID("rs-high").Size(ui.Px(14), ui.Px(14)).Pos(p.HighFraction*186, -4)
			})
		}, control.RangeSliderOpts{
			Min: 0, Max: 100, Step: 1,
			OnChange: func(l, h float64) { changes = append(changes, [2]float64{l, h}) },
		})
	})
	if last.Low != 0 || last.High != 100 {
		t.Fatalf("initial fallback bounds = %v..%v, want 0..100", last.Low, last.High)
	}
	tv.Focus(tv.MustFindByTestID(t, "rs-low").Key)
	tv.PressKey(input.KeyRight)
	tv.StepFrame(16 * time.Millisecond)
	if last.Low != 1 {
		t.Fatalf("LowThumb ArrowRight with nil state: Low = %v, want 1", last.Low)
	}
	tv.Focus(tv.MustFindByTestID(t, "rs-high").Key)
	tv.PressKey(input.KeyLeft)
	tv.StepFrame(16 * time.Millisecond)
	if last.High != 99 {
		t.Fatalf("HighThumb ArrowLeft with nil state: High = %v, want 99", last.High)
	}
	// Pointer drag on the track moves the nearest thumb in the fallback state.
	tv.Drag(150, 12, 160, 12)
	tv.StepFrame(16 * time.Millisecond)
	if last.High < 75 || last.High > 85 {
		t.Fatalf("track drag with nil state: High = %v, want ~80", last.High)
	}
	if len(changes) < 3 {
		t.Fatalf("expected OnChange for each commit, got %v", changes)
	}
}

// Regression: Slider's OnChangeEnd on pointer cancel reported the stale
// build-time value instead of the fallback state's committed value.
func TestSliderNilStateCancelReportsFallbackValue(t *testing.T) {
	t.Parallel()
	var ends []float64
	tv := newControlTestView(t, 240, 40, func(c *ui.Ctx) {
		control.Slider(c, nil, func(c *ui.Ctx, p control.SliderParts) {
			p.Root.Size(ui.Px(200), ui.Px(20))
		}, control.SliderOpts{Min: 0, Max: 100, OnChangeEnd: func(v float64) { ends = append(ends, v) }})
	})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 150, Y: 10})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 150, Y: 10, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerCancel, X: 150, Y: 10})
	tv.StepFrame(16 * time.Millisecond)
	if len(ends) != 1 || ends[0] != 75 {
		t.Fatalf("OnChangeEnd after cancel = %v, want [75]", ends)
	}
}

// Lazy slots: the caller nests Thumb inside Track and adds sibling chrome; a
// Root-only slider maps pointer positions onto Root.
func TestSliderLazySlotsCallerOwnsHierarchy(t *testing.T) {
	t.Parallel()
	val := ui.NewState(50.0)
	rootOnly := ui.NewState(0.0)
	tv := newControlTestView(t, 300, 120, func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			control.Slider(c, val, func(c *ui.Ctx, p control.SliderParts) {
				ui.Col(c).Gap(6).Body(func() {
					ui.Text(c, "Volume", text.Style{Size: 12}).TestID("sl-label")
					p.Track().TestID("sl-track").Size(ui.Px(200), ui.Px(6)).Body(func() {
						p.Thumb().Size(ui.Px(10), ui.Px(10)).Float().Pos(p.Fraction*190, -2)
					})
				})
				// Idempotent: a second call returns the same node.
				if p.Thumb().Key() != p.Thumb().Key() {
					t.Error("Thumb() not idempotent")
				}
			}, control.SliderOpts{Min: 0, Max: 100, Label: "Volume", TestID: "volume"})
			control.Slider(c, rootOnly, func(c *ui.Ctx, p control.SliderParts) {
				p.Root.TestID("sl-root-only").Size(ui.Px(200), ui.Px(20))
			})
		})
	})
	label := tv.MustFindByTestID(t, "sl-label")
	track := tv.MustFindByTestID(t, "sl-track")
	thumb := tv.MustFindByTestID(t, "volume")
	if !(label.Bounds.Y < track.Bounds.Y) {
		t.Fatalf("expected caller chrome before track: label.Y=%v track.Y=%v", label.Bounds.Y, track.Bounds.Y)
	}
	if thumb.Bounds.X < track.Bounds.X || thumb.Bounds.X > track.Bounds.X+track.Bounds.W {
		t.Fatalf("thumb %+v not positioned inside track %+v", thumb.Bounds, track.Bounds)
	}
	tv.Focus(thumb.Key)
	tv.PressKey(input.KeyRight)
	if val.Peek() != 51 {
		t.Fatalf("thumb ArrowRight = %v, want 51", val.Peek())
	}
	ro := tv.MustFindByTestID(t, "sl-root-only")
	tv.ClickAt(ro.Bounds.X+ro.Bounds.W*0.25, ro.Bounds.Y+ro.Bounds.H/2)
	if v := rootOnly.Peek(); v < 24 || v > 26 {
		t.Fatalf("Root-only slider click at 25%% = %v, want ~25", v)
	}
}

func TestButtonAndLinkOnPressReceiveEvent(t *testing.T) {
	t.Parallel()
	var btnEvents []ui.InputEvent
	var clicks, navs int
	var linkEvents []ui.InputEvent
	tv := newControlTestView(t, 300, 60, func(c *ui.Ctx) {
		ui.Row(c).Gap(10).Body(func() {
			control.Button(c, func() { clicks++ }, control.ButtonOpts{
				Label:   "Save",
				TestID:  "btn",
				OnPress: func(ev *ui.InputEvent) { btnEvents = append(btnEvents, *ev) },
			}).Size(ui.Px(80), ui.Px(30))
			control.Link(c, func() { navs++ }, control.LinkOpts{
				Label:   "Docs",
				TestID:  "lnk",
				OnPress: func(ev *ui.InputEvent) { linkEvents = append(linkEvents, *ev) },
			}).Size(ui.Px(80), ui.Px(30))
			// OnPress alone (nil onClick) still activates.
			control.Button(c, nil, control.ButtonOpts{
				TestID:  "btn-press-only",
				OnPress: func(*ui.InputEvent) { clicks += 100 },
			}).Size(ui.Px(80), ui.Px(30))
		})
	})
	btn := tv.MustFindByTestID(t, "btn")
	bx, by := btn.Center()
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: bx, Y: by})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: bx, Y: by, Clicks: 1, Mods: input.ModShift})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: bx, Y: by, Mods: input.ModShift})
	tv.StepFrame(16 * time.Millisecond)
	if len(btnEvents) != 1 || btnEvents[0].Mods&input.ModShift == 0 || clicks != 1 {
		t.Fatalf("shift-click: events=%d mods=%v clicks=%d", len(btnEvents), btnEvents, clicks)
	}
	// Middle click reaches OnPress only.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: bx, Y: by, Button: input.ButtonMiddle, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: bx, Y: by, Button: input.ButtonMiddle})
	tv.StepFrame(16 * time.Millisecond)
	if len(btnEvents) != 2 || btnEvents[1].Button != input.ButtonMiddle || clicks != 1 {
		t.Fatalf("middle click: events=%d clicks=%d", len(btnEvents), clicks)
	}
	// Keyboard activation.
	tv.Focus(btn.Key)
	tv.PressKey(input.KeyEnter)
	if len(btnEvents) != 3 || btnEvents[2].Key != input.KeyEnter || clicks != 2 {
		t.Fatalf("Enter: events=%d clicks=%d", len(btnEvents), clicks)
	}
	tv.Click(tv.MustFindByTestID(t, "btn-press-only"))
	if clicks != 102 {
		t.Fatalf("OnPress-only button: clicks=%d, want 102", clicks)
	}

	lnk := tv.MustFindByTestID(t, "lnk")
	lx, ly := lnk.Center()
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: lx, Y: ly, Button: input.ButtonMiddle, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: lx, Y: ly, Button: input.ButtonMiddle})
	tv.StepFrame(16 * time.Millisecond)
	tv.Click(lnk)
	if len(linkEvents) != 2 || linkEvents[0].Button != input.ButtonMiddle || navs != 1 {
		t.Fatalf("link: events=%d navs=%d", len(linkEvents), navs)
	}
}

type issue struct {
	ID   string
	Tags []string // makes issue non-comparable
}

func TestRadioGroupAndAccordionNonComparableItemKey(t *testing.T) {
	t.Parallel()
	items := []issue{{ID: "a", Tags: []string{"x"}}, {ID: "b"}, {ID: "c"}}
	active := ui.NewState(issue{ID: "b"})
	open := ui.NewState([]issue{{ID: "c"}})
	var selected []string
	var openSeen []string
	key := func(it issue) string { return it.ID }
	tv := newControlTestView(t, 300, 300, func(c *ui.Ctx) {
		selected = selected[:0]
		openSeen = openSeen[:0]
		ui.Col(c).Body(func() {
			control.RadioGroup(c, active, items, func(c *ui.Ctx, h ui.Handle, it issue, st control.RadioItemState) {
				if st.Selected {
					selected = append(selected, it.ID)
				}
				h.TestID("radio-"+it.ID).Size(ui.Px(40), ui.Px(20))
			}, control.RadioGroupOpts[issue]{ItemKey: key})
			control.Accordion(c, open, items, func(c *ui.Ctx, it issue, p control.AccordionItemParts) {
				if p.Open {
					openSeen = append(openSeen, it.ID)
				}
				p.Header.TestID("acc-"+it.ID).Size(ui.Px(100), ui.Px(20))
			}, control.AccordionOpts[issue]{ItemKey: key, Multiple: true})
		})
	})
	if strings.Join(selected, ",") != "b" || strings.Join(openSeen, ",") != "c" {
		t.Fatalf("initial selected=%v open=%v, want b / c", selected, openSeen)
	}
	tv.Click(tv.MustFindByTestID(t, "radio-a"))
	tv.Click(tv.MustFindByTestID(t, "acc-a"))
	tv.StepFrame(16 * time.Millisecond)
	if active.Peek().ID != "a" || len(open.Peek()) != 2 {
		t.Fatalf("after clicks: active=%v open=%v", active.Peek(), open.Peek())
	}
	tv.Click(tv.MustFindByTestID(t, "acc-c"))
	if got := open.Peek(); len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("collapse c by key: open=%v, want [a]", got)
	}
}

func TestCheckboxGroupAndGroupCheckStateNonComparableItemKey(t *testing.T) {
	t.Parallel()
	items := []issue{
		{ID: "a", Tags: []string{"x"}},
		{ID: "b", Tags: []string{"y"}},
		{ID: "c", Tags: []string{"z"}},
	}
	key := func(it issue) string { return it.ID }
	// Start with an unkeyed SelectionModel; CheckboxGroup installs ItemKey on sel.
	sel := focus.NewSelectionModel[issue](focus.SelectionMultiple)
	checkedMap := map[string]bool{}
	var lastChanged []issue

	tv := newControlTestView(t, 300, 300, func(c *ui.Ctx) {
		control.CheckboxGroup(c, sel, items, func(c *ui.Ctx, h ui.Handle, it issue, checked bool) {
			checkedMap[it.ID] = checked
			h.TestID("cb-"+it.ID).Size(ui.Px(80), ui.Px(24))
		}, control.CheckboxGroupOpts[issue]{
			ItemKey: key,
			ItemDisabled: func(it issue) bool {
				return it.ID == "c"
			},
			OnChange: func(got []issue) {
				lastChanged = got
			},
		})
	})

	isDisabled := func(it issue) bool { return it.ID == "c" }
	if st := control.GroupCheckState(sel, items, isDisabled); st != control.CheckUnchecked {
		t.Fatalf("initial GroupCheckState = %v, want CheckUnchecked", st)
	}

	tv.Click(tv.MustFindByTestID(t, "cb-a"))
	tv.StepFrame(16 * time.Millisecond)
	if !sel.IsSelected(issue{ID: "a"}) {
		t.Fatal("expected item a selected by ItemKey")
	}
	if len(lastChanged) != 1 || lastChanged[0].ID != "a" {
		t.Fatalf("OnChange = %v, want [a]", lastChanged)
	}
	if st := control.GroupCheckState(sel, items, isDisabled); st != control.CheckMixed {
		t.Fatalf("after selecting a, GroupCheckState = %v, want CheckMixed", st)
	}

	tv.Click(tv.MustFindByTestID(t, "cb-b"))
	tv.StepFrame(16 * time.Millisecond)
	if st := control.GroupCheckState(sel, items, isDisabled); st != control.CheckChecked {
		t.Fatalf("after selecting all enabled items, GroupCheckState = %v, want CheckChecked", st)
	}
	if !checkedMap["a"] || !checkedMap["b"] || checkedMap["c"] {
		t.Fatalf("checkedMap = %v, want a=true b=true c=false", checkedMap)
	}
}

func TestRadioGroupNonComparableWithoutItemKeyPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(r.(string), "ItemKey") {
			t.Fatalf("expected ItemKey panic, got %v", r)
		}
	}()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		control.RadioGroup(c, nil, []issue{{ID: "a"}}, func(*ui.Ctx, ui.Handle, issue, control.RadioItemState) {})
	}, uitest.TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err == nil {
		defer tv.Close()
		tv.StepFrame(0)
	}
}

func TestFormFieldLabelLinks(t *testing.T) {
	t.Parallel()
	q := ui.NewState("")
	tv := newControlTestView(t, 320, 160, func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			// No Label string: the Label() slot is linked through DescribedBy.
			control.FormField(c, func(c *ui.Ctx, f control.FormFieldParts) {
				f.Label().TestID("ff1-label").Body(func() { ui.Text(c, "Search", text.Style{Size: 12}) })
				f.BindControl(edit.TextInput(c, q, edit.TextInputOpts{TestID: "ff1-input"})).Size(ui.Px(200), ui.Px(24))
			})
			// Label string: accessible name on the field group.
			control.FormField(c, func(c *ui.Ctx, f control.FormFieldParts) {
				f.Label().Body(func() { ui.Text(c, "Title", text.Style{Size: 12}) })
				f.BindControl(edit.TextInput(c, q, edit.TextInputOpts{TestID: "ff2-input"})).Size(ui.Px(200), ui.Px(24))
			}, control.FormFieldOpts{Label: "Title", TestID: "ff2"})
		})
	})
	tv.SetAccessibility(true)
	tv.StepFrame(16 * time.Millisecond)
	lbl := tv.MustFindByTestID(t, "ff1-label")
	inp := tv.MustFindByTestID(t, "ff1-input")
	tree := tv.AccessTree()
	var inpAX, groupAX *uitest.AccessNode
	ff2 := tv.MustFindByTestID(t, "ff2")
	for i := range tree.Nodes {
		switch tree.Nodes[i].ID {
		case inp.ID:
			inpAX = &tree.Nodes[i]
		case ff2.ID:
			groupAX = &tree.Nodes[i]
		}
	}
	if inpAX == nil || len(inpAX.DescribedBy) != 1 || inpAX.DescribedBy[0] != lbl.ID {
		t.Fatalf("expected ff1 input DescribedBy=[label %d], got %+v", lbl.ID, inpAX)
	}
	if groupAX == nil || groupAX.Role != input.RoleGroup || groupAX.Label != "Title" {
		t.Fatalf("expected ff2 root RoleGroup labelled Title, got %+v", groupAX)
	}
}
