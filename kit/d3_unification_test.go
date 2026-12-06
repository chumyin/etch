package kit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestWaveD3NilStateHandlesContainerAndRowHooks(t *testing.T) {
	t.Parallel()
	popOpen := ui.NewState(false)
	selectVal := ui.NewState("One")
	var popContainerSeen, selContainerSeen, rowHookSeen bool
	var popDismiss []focus.DismissReason

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Gap(6).Body(func() {
			// Single-root controls with nil states and returned ui.Handle chaining.
			control.ToggleButton(c.KeyStr("tb"), nil, func(c *ui.Ctx, h ui.Handle, on bool) {
				h.Size(ui.Px(80), ui.Px(24)).Body(func() { ui.Text(c, "TB", text.Style{Size: 12}) })
			}).TestID("nil-tb")
			control.Checkbox(c.KeyStr("cb"), nil, func(c *ui.Ctx, h ui.Handle, st control.CheckState) {
				h.Size(ui.Px(80), ui.Px(24)).Body(func() { ui.Text(c, "CB", text.Style{Size: 12}) })
			}).TestID("nil-cb")
			control.Switch(c.KeyStr("sw"), nil, func(c *ui.Ctx, h ui.Handle, on bool) {
				h.Size(ui.Px(80), ui.Px(24)).Body(func() { ui.Text(c, "SW", text.Style{Size: 12}) })
			}).TestID("nil-sw")
			control.Slider(c.KeyStr("sl"), nil, func(c *ui.Ctx, p control.SliderParts) {
				p.Root.Size(ui.Px(100), ui.Px(20))
			}).TestID("nil-sl")
			control.RangeSlider(c.KeyStr("rs"), nil, nil, func(c *ui.Ctx, p control.RangeSliderParts) {
				p.Root.Size(ui.Px(100), ui.Px(20))
			}).TestID("nil-rs")
			control.Disclosure(c.KeyStr("disc"), nil,
				func(c *ui.Ctx, h ui.Handle, open bool) {
					h.Size(ui.Px(100), ui.Px(24)).Body(func() { ui.Text(c, "Disc", text.Style{Size: 12}) })
				},
				func(c *ui.Ctx, h ui.Handle, st ui.PresenceState) {
					h.Bg(ui.Hex(0xEEEEEE)).Body(func() { ui.Text(c, "Body", text.Style{Size: 12}) })
				},
			).TestID("nil-disc")

			// Select with RenderContainer + ItemTestID
			collection.Select(c.KeyStr("sel"), selectVal, []string{"One", "Two"},
				func(c *ui.Ctx, h ui.Handle, cur string, _ bool, _ bool) {
					h.TestID("sel-trig").Size(ui.Px(100), ui.Px(24)).Body(func() {
						ui.Text(c, cur, text.Style{Size: 12})
					})
				},
				func(c *ui.Ctx, h ui.Handle, item string, _ collection.ListboxItemState[string]) {
					h.Size(ui.Px(100), ui.Px(22)).Body(func() {
						ui.Text(c, item, text.Style{Size: 12})
					})
				},
				collection.SelectOpts[string]{
					RenderContainer: func(_ *ui.Ctx, h ui.Handle, _ ui.PresenceState) {
						selContainerSeen = true
						h.TestID("sel-container")
					},
					ItemTestID: func(s string) string { return "opt-" + s },
				},
			)

			// Table with RenderRow using TableRowParts[T]
			type rowT struct{ Name string }
			collection.Table(c.KeyStr("tbl"), []rowT{{Name: "Alice"}}, []collection.TableColumn[rowT]{{ID: "n", Label: "Name", Width: 100}}, nil,
				func(c *ui.Ctx, p collection.TableHeaderCellParts[rowT]) {
					p.Handle.Size(ui.Px(p.Width), ui.Px(24))
				},
				func(c *ui.Ctx, h ui.Handle, row rowT, _ int, _ collection.TableColumn[rowT], _ int) {
					h.Size(ui.Px(100), ui.Px(24)).Body(func() {
						ui.Text(c, row.Name, text.Style{Size: 12})
					})
				},
				collection.TableOpts[rowT]{
					RenderRow: func(_ *ui.Ctx, p collection.TableRowParts[rowT], renderCells func()) {
						rowHookSeen = true
						p.Handle.TestID("custom-row").Body(renderCells)
					},
				},
			)

			// Popover Escape focus restore when child inside popover is focused
			overlay.Popover(c.KeyStr("pop"), popOpen,
				func(c *ui.Ctx, h ui.Handle, _ bool) {
					h.TestID("pop-trig").Size(ui.Px(80), ui.Px(24))
				},
				func(c *ui.Ctx, p overlay.PopoverContent) {
					popContainerSeen = true
					p.Handle.Size(ui.Px(120), ui.Px(60)).Body(func() {
						inBtn := c.KeyStrID("pop-inner")
						ui.Box(c.KeyStr("pop-inner")).TestID("pop-inner").Focusable().Size(ui.Px(60), ui.Px(24))
						c.Focus(inBtn)
					})
				},
				overlay.PopoverOpts{
					OnDismiss: func(r focus.DismissReason) { popDismiss = append(popDismiss, r) },
				},
			)
		})
	}, uitest.TestViewOptions{Width: 400, Height: 420, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Click ToggleButton with nil state -> toggles without panicking and TestID on returned Handle is resolvable.
	tb := tv.MustFindByTestID(t, "nil-tb")
	tv.Click(tb)
	tv.MustFindByTestID(t, "nil-disc")
	if !rowHookSeen {
		t.Fatal("expected TableOpts.RenderRow invoked")
	}
	tv.MustFindByTestID(t, "custom-row")

	// Open Select -> verifies RenderContainer + ItemTestID
	tv.ClickTestID(t, "sel-trig")
	tv.StepFrame(16 * time.Millisecond)
	if !selContainerSeen {
		t.Fatal("expected SelectOpts.RenderContainer invoked")
	}
	tv.MustFindByTestID(t, "opt-Two")
	tv.PressKey(input.KeyEscape)

	// Open Popover -> inner child focuses; Escape dismisses AND restores focus to pop-trig!
	tv.ClickTestID(t, "pop-trig")
	tv.StepFrame(16 * time.Millisecond)
	if !popContainerSeen || !popOpen.Peek() {
		t.Fatal("expected Popover open")
	}
	tv.MustFindByTestID(t, "pop-inner")
	tv.PressKey(input.KeyEscape)
	if popOpen.Peek() {
		t.Fatal("expected Popover closed after Escape")
	}
	if len(popDismiss) == 0 || popDismiss[len(popDismiss)-1] != focus.DismissEscape {
		t.Fatalf("expected DismissEscape, got %v", popDismiss)
	}
	trig := tv.MustFindByTestID(t, "pop-trig")
	if fk, _ := tv.View.FocusedKey(); fk != trig.Key {
		t.Fatalf("expected Popover Escape to restore focus to trigger %v, got %v", trig.Key, fk)
	}
}
