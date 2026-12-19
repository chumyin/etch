package main

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// Filter selects which todo items are visible.
type Filter string

const (
	FilterAll    Filter = "All"
	FilterActive Filter = "Active"
	FilterDone   Filter = "Done"
)

// TodoItem represents a single reactive todo entry.
// Done is its own *ui.State[bool] so toggling an item inside a keyed ui.For
// updates only that row's scope (plus derived summaries via Model.Items.Touch).
type TodoItem struct {
	ID    int
	Title string
	Done  *ui.State[bool]
}

// Model holds application state and mutations for the Todo example.
type Model struct {
	Items  *ui.State[[]*TodoItem]
	Draft  *ui.State[string]
	Filter *ui.State[Filter]
	Scroll *ui.ScrollState
	nextID int
}

// NewModel creates a Model seeded with a few sample tasks.
func NewModel() *Model {
	return &Model{
		Items: ui.NewState([]*TodoItem{
			{ID: 1, Title: "Inspect Etch public APIs", Done: ui.NewState(true)},
			{ID: 2, Title: "Build reactive Todo list", Done: ui.NewState(false)},
			{ID: 3, Title: "Write headless uitest suite", Done: ui.NewState(false)},
		}),
		Draft:  ui.NewState(""),
		Filter: ui.NewState(FilterAll),
		Scroll: ui.NewScrollState(),
		nextID: 4,
	}
}

// NewEmptyModel creates a Model with no initial tasks.
func NewEmptyModel() *Model {
	return &Model{
		Items:  ui.NewState([]*TodoItem(nil)),
		Draft:  ui.NewState(""),
		Filter: ui.NewState(FilterAll),
		Scroll: ui.NewScrollState(),
		nextID: 1,
	}
}

// Add trims text and appends a new active todo item if non-empty.
func (m *Model) Add(raw string) bool {
	title := strings.TrimSpace(raw)
	if title == "" {
		return false
	}
	id := m.nextID
	m.nextID++
	item := &TodoItem{ID: id, Title: title, Done: ui.NewState(false)}
	m.Items.Update(func(list *[]*TodoItem) {
		*list = append(*list, item)
	})
	m.Draft.Set("")
	return true
}

// Toggle flips the completion state of the item with the given ID.
func (m *Model) Toggle(id int) {
	for _, it := range m.Items.Peek() {
		if it.ID == id {
			it.Done.Set(!it.Done.Peek())
			m.Items.Touch()
			return
		}
	}
}

// Delete removes the item with the given ID.
func (m *Model) Delete(id int) {
	m.Items.Update(func(list *[]*TodoItem) {
		out := make([]*TodoItem, 0, len(*list))
		for _, it := range *list {
			if it.ID != id {
				out = append(out, it)
			}
		}
		*list = out
	})
}

// ClearCompleted removes all completed items.
func (m *Model) ClearCompleted() {
	m.Items.Update(func(list *[]*TodoItem) {
		out := make([]*TodoItem, 0, len(*list))
		for _, it := range *list {
			if !it.Done.Peek() {
				out = append(out, it)
			}
		}
		*list = out
	})
}

// Visible returns the derived filtered slice and active/done counts.
func (m *Model) derived(c *ui.Ctx) (visible []*TodoItem, active, done int) {
	items := m.Items.Get(c)
	filter := m.Filter.Get(c)
	visible = make([]*TodoItem, 0, len(items))
	for _, it := range items {
		isDone := it.Done.Peek()
		if isDone {
			done++
		} else {
			active++
		}
		switch filter {
		case FilterActive:
			if !isDone {
				visible = append(visible, it)
			}
		case FilterDone:
			if isDone {
				visible = append(visible, it)
			}
		default:
			visible = append(visible, it)
		}
	}
	return visible, active, done
}

type todoPalette struct {
	bg, card, itemBg, fg, muted, border, accent, danger, doneFg, white ui.Color
}

func paletteFor(dark bool) todoPalette {
	if dark {
		return todoPalette{
			bg:     ui.Hex(0x0F172A),
			card:   ui.Hex(0x1E293B),
			itemBg: ui.Hex(0x0F172A),
			fg:     ui.Hex(0xF8FAFC),
			muted:  ui.Hex(0x94A3B8),
			border: ui.Hex(0x334155),
			accent: ui.Hex(0x6366F1),
			danger: ui.Hex(0xEF4444),
			doneFg: ui.Hex(0x64748B),
			white:  ui.Hex(0xFFFFFF),
		}
	}
	return todoPalette{
		bg:     ui.Hex(0xF1F5F9),
		card:   ui.Hex(0xFFFFFF),
		itemBg: ui.Hex(0xF8FAFC),
		fg:     ui.Hex(0x0F172A),
		muted:  ui.Hex(0x64748B),
		border: ui.Hex(0xCBD5E1),
		accent: ui.Hex(0x4F46E5),
		danger: ui.Hex(0xDC2626),
		doneFg: ui.Hex(0x94A3B8),
		white:  ui.Hex(0xFFFFFF),
	}
}

// Root builds the reactive Todo UI.
func Root(c *ui.Ctx, m *Model) {
	if m == nil {
		m = NewModel()
	}
	pal := paletteFor(c.Env().Dark)

	ui.Col(c).Fill().Bg(pal.bg).PadAll(20).Cross(ui.AlignCenter).Body(func() {
		ui.Col(c).
			W(ui.Fill).
			MaxW(ui.Px(520)).
			H(ui.Fill).
			MinH(ui.Px(0)).
			Shrink(1).
			Bg(pal.card).
			Radius(14).
			Border(ui.Stroke(1, pal.border)).
			PadAll(20).
			Gap(14).
			Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.12), Blur: 20, OffsetY: 6}).
			Body(func() {
				// Header
				ui.Row(c).W(ui.Fill).Cross(ui.AlignCenter).Gap(8).Body(func() {
					ui.Text(c, "Tasks").FontSize(24).Weight(700).Fg(pal.fg).TestID("todo-heading")
					ui.Spacer(c)
					ui.Scope(c, func(c *ui.Ctx) {
						_, active, done := m.derived(c)
						ui.Text(c, fmt.Sprintf("%d active · %d done", active, done)).
							FontSize(12).
							Weight(600).
							Fg(pal.muted).
							TestID("todo-summary")
					})
				})

				// Inline add row (Enter key submit or Add button)
				ui.Row(c).W(ui.Fill).Gap(8).Cross(ui.AlignCenter).Body(func() {
					edit.TextInput(c, m.Draft, edit.TextInputOpts{
						Placeholder:      "Add a task and press Enter...",
						Label:            "New task",
						TestID:           "todo-input",
						TextColor:        pal.fg,
						PlaceholderColor: pal.muted,
						CaretColor:       pal.accent,
						SelectionColor:   pal.accent.WithAlpha(0.28),
						OnSubmit: func(val string) {
							m.Add(val)
						},
					}).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).H(ui.Px(38)).
						Bg(pal.itemBg).Border(ui.Stroke(1, pal.border)).Radius(8).PadXY(12, 0)

					control.Button(c, func() {
						m.Add(m.Draft.Peek())
					}, control.ButtonOpts{Label: "Add task", TestID: "add-btn"}).
						H(ui.Px(38)).PadXY(16, 0).Bg(pal.accent).Radius(8).Center().Body(func() {
						ui.Text(c, "Add").FontSize(13).Weight(600).Fg(pal.white)
					})
				})

				// Filter pills + Clear completed
				ui.Scope(c, func(c *ui.Ctx) {
					activeFilter := m.Filter.Get(c)
					_, _, doneCount := m.derived(c)
					ui.Row(c).W(ui.Fill).Gap(6).Cross(ui.AlignCenter).Body(func() {
						for _, f := range []Filter{FilterAll, FilterActive, FilterDone} {
							selected := activeFilter == f
							bg := pal.itemBg
							fg := pal.muted
							states := input.AccessStates(0)
							if selected {
								bg = pal.accent
								fg = pal.white
								states = input.AccessSelected
							}
							control.Button(c, func() {
								m.Filter.Set(f)
							}, control.ButtonOpts{
								Label:  string(f),
								States: states,
								TestID: "filter-" + strings.ToLower(string(f)),
							}).H(ui.Px(28)).PadXY(12, 0).Bg(bg).Radius(14).Center().Body(func() {
								ui.Text(c, string(f)).FontSize(12).Weight(600).Fg(fg)
							})
						}
						ui.Spacer(c)
						control.Button(c, func() {
							m.ClearCompleted()
						}, control.ButtonOpts{
							Label:    "Clear completed",
							Disabled: doneCount == 0,
							TestID:   "clear-completed-btn",
						}).H(ui.Px(28)).PadXY(10, 0).Radius(6).Center().
							Opacity(func() float32 {
								if doneCount == 0 {
									return 0.45
								}
								return 1
							}()).Body(func() {
							ui.Text(c, fmt.Sprintf("Clear completed (%d)", doneCount)).FontSize(12).Fg(pal.danger)
						})
					})
				})

				// Scrollable keyed list or empty state
				ui.Col(c).
					W(ui.Fill).
					H(ui.Flex(1)).
					MinH(ui.Px(0)).
					Shrink(1).
					Clip(ui.ClipRect).
					Scroll(ui.ScrollOpts{State: m.Scroll, Axes: ui.ScrollVertical}).
					Gap(8).
					Body(func() {
						ui.Scope(c, func(c *ui.Ctx) {
							visible, _, _ := m.derived(c)
							if len(visible) == 0 {
								msg := "No tasks yet — add one above."
								if m.Filter.Peek() == FilterActive {
									msg = "All caught up! No active tasks."
								} else if m.Filter.Peek() == FilterDone {
									msg = "No completed tasks yet."
								}
								ui.Col(c).W(ui.Fill).PadXY(16, 40).Center().Bg(pal.itemBg).Radius(10).
									Border(ui.Border{Width: 1, Color: pal.border, Style: ui.BorderDashed}).
									TestID("empty-state").
									Body(func() {
										ui.Text(c, msg).FontSize(13).Fg(pal.muted)
									})
								return
							}
							ui.Col(c).W(ui.Fill).Gap(8).Body(func() {
								ui.For(c, visible, func(it *TodoItem) int { return it.ID }, func(c *ui.Ctx, it *TodoItem) {
									todoRow(c, m, it, pal)
								})
							})
						})
					})

				// Footer readout
				ui.Scope(c, func(c *ui.Ctx) {
					_, active, _ := m.derived(c)
					unit := "items"
					if active == 1 {
						unit = "item"
					}
					ui.Text(c, fmt.Sprintf("%d %s left", active, unit)).
						FontSize(12).Fg(pal.muted).TestID("items-left")
				})
			})
	})
}

func todoRow(c *ui.Ctx, m *Model, it *TodoItem, pal todoPalette) {
	done := it.Done.Get(c)
	checkBg := ui.Transparent()
	checkBorder := ui.Stroke(1.5, pal.border)
	checkStates := input.AccessStates(0)
	if done {
		checkBg = pal.accent
		checkBorder = ui.Stroke(1.5, pal.accent)
		checkStates = input.AccessChecked
	}

	ui.Row(c).
		W(ui.Fill).
		PadXY(12, 10).
		Gap(10).
		Bg(pal.itemBg).
		Radius(10).
		Border(ui.Stroke(1, pal.border)).
		Cross(ui.AlignCenter).
		TestID(fmt.Sprintf("todo-row-%d", it.ID)).
		Body(func() {
			control.Button(c, func() {
				m.Toggle(it.ID)
			}, control.ButtonOpts{
				Label:  "Toggle " + it.Title,
				Role:   input.RoleToggleButton,
				States: checkStates,
				TestID: fmt.Sprintf("toggle-%d", it.ID),
			}).Size(ui.Px(22), ui.Px(22)).Bg(checkBg).Border(checkBorder).Radius(6).Center().Body(func() {
				if done {
					ui.Text(c, "✓").FontSize(13).Weight(700).Fg(pal.white)
				}
			})

			labelColor := pal.fg
			if done {
				labelColor = pal.doneFg
			}
			ui.RichText(c, ui.TextSpan{
				Text:          it.Title,
				Color:         labelColor,
				FontSize:      14,
				Strikethrough: done,
			}).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).TestID(fmt.Sprintf("todo-title-%d", it.ID))

			control.Button(c, func() {
				m.Delete(it.ID)
			}, control.ButtonOpts{
				Label:  "Delete " + it.Title,
				TestID: fmt.Sprintf("delete-%d", it.ID),
			}).Size(ui.Px(26), ui.Px(26)).Radius(6).Center().Body(func() {
				ui.Text(c, "×").FontSize(16).Weight(600).Fg(pal.muted)
			})
		})
}
