// Package showcase builds a multi-page interactive Etch kitchen-sink UI
// consuming only public packages and examples/designsystem.
package showcase

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"
	"time"

	ds "github.com/ekesti/etch/examples/designsystem"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// ShowcaseState owns reactive state for the interactive showcase app and tests.
type ShowcaseState struct {
	Page         *ui.State[string]
	DarkMode     *ui.State[bool]
	Tokens       *ui.State[ds.Tokens]
	Segment      *ui.State[string]
	ShowHero     *ui.State[bool]
	Email        *ui.State[string]
	EmailError   *ui.State[string]
	SliderVal    *ui.State[float64]
	TableState   *collection.TableState
	TableScroll  *ui.ScrollState
	ListItems    *ui.State[[]string]
	ListScroll   *ui.ScrollState
	ListSel      *focus.SelectionModel[int]
	DialogOpen   *ui.State[bool]
	PopoverOpen  *ui.State[bool]
	MenuOpen     *ui.State[bool]
	PaletteVal   *ui.State[string]
	PaletteQuery *ui.State[string]
	LastCommand  *ui.State[string]
	CopiedText   *ui.State[string]
	WriteClip    func(string)
	Toasts       *overlay.ToastStore
	PanBuilds    int
}

// NewShowcaseState creates default initialized showcase state.
func NewShowcaseState() *ShowcaseState {
	cols := []collection.TableColumn[string]{
		{ID: "name", Label: "Service", Width: 140, MinWidth: 80, MaxWidth: 260, Resizable: true, Sortable: true},
		{ID: "status", Label: "Status", Width: 110, MinWidth: 60, MaxWidth: 200},
	}
	return &ShowcaseState{
		Page:         ui.NewState("Overview"),
		DarkMode:     ui.NewState(false),
		Tokens:       ui.NewState(ds.LightTokens()),
		Segment:      ui.NewState("Daily"),
		ShowHero:     ui.NewState(true),
		Email:        ui.NewState(""),
		EmailError:   ui.NewState(""),
		SliderVal:    ui.NewState(42.0),
		TableState:   collection.NewTableState(cols, focus.SelectionSingle),
		TableScroll:  ui.NewScrollState(),
		ListItems:    ui.NewState([]string{"Task A", "Task B", "Task C", "Task D"}),
		ListScroll:   ui.NewScrollState(),
		ListSel:      focus.NewSelectionModel[int](focus.SelectionSingle),
		DialogOpen:   ui.NewState(false),
		PopoverOpen:  ui.NewState(false),
		MenuOpen:     ui.NewState(false),
		PaletteVal:   ui.NewState(""),
		PaletteQuery: ui.NewState(""),
		LastCommand:  ui.NewState(""),
		CopiedText:   ui.NewState(""),
		Toasts:       overlay.NewToastStore(),
	}
}

// BuildShowcase renders the multi-page interactive Etch showcase root.
func BuildShowcase(c *ui.Ctx, st *ShowcaseState) {
	ds.ProvideTheme(c, st.Tokens, func() {
		tok := ds.TokensOf(c)
		pages := []string{"Overview", "Forms", "Data", "Overlays"}

		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(tok.Surface).PadAll(12).Gap(10).Body(func() {
			// Header: Theme switch + Segmented control + Page tabs
			ui.Row(c.KeyStr("header")).Size(ui.Fill, ui.Hug).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
				ui.Row(c.KeyStr("brand")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					icon.Icon(c.KeyStr("logo"), icon.Layers, icon.IconOpts{Size: 16})
					ui.Text(c, "Etch Showcase", text.Style{Size: 15, Weight: 700}).Fg(tok.Text).NoWrap(true)
				})
				ds.SegmentedBar(c.KeyStr("cadence"), st.Segment, []string{"Daily", "Weekly", "Monthly"}, func(s string) string { return s }, "seg")
				ds.Switch(c.KeyStr("theme-sw"), "Dark Mode", st.DarkMode, "theme-switch", func(on bool) {
					if on {
						st.Tokens.Set(ds.DarkTokens())
					} else {
						st.Tokens.Set(ds.LightTokens())
					}
				})
			})

			nav.Tabs(c.KeyStr("nav-tabs"), st.Page, pages, func(c *ui.Ctx, api nav.TabsAPI[string]) {
				ui.Col(c.KeyStr("tabs-col")).Size(ui.Fill, ui.Fill).Gap(10).Body(func() {
					api.TabList(c, func(renderTabs func(func(*ui.Ctx, ui.Handle, string, nav.TabState))) {
						renderTabs(func(c *ui.Ctx, h ui.Handle, p string, ts nav.TabState) {
							bg := tok.Elevated
							fg := tok.Muted
							if ts.Selected {
								bg = tok.Accent
								fg = ui.Hex(0xFFFFFF)
							}
							h.Pad(ui.PadXY(12, 6)).Radius(6).Bg(bg).Body(func() {
								ui.Text(c, p, text.Style{Size: 12, Weight: 600}).Fg(fg).NoWrap(true)
							})
						})
					}).Gap(6)

					api.Panel(c, "Overview", func(c *ui.Ctx, ph ui.Handle, _ ui.PresenceState) {
						renderOverviewPage(c, ph, st, tok)
					})
					api.Panel(c, "Forms", func(c *ui.Ctx, ph ui.Handle, _ ui.PresenceState) {
						renderFormsPage(c, ph, st, tok)
					})
					api.Panel(c, "Data", func(c *ui.Ctx, ph ui.Handle, _ ui.PresenceState) {
						renderDataPage(c, ph, st, tok)
					})
					api.Panel(c, "Overlays", func(c *ui.Ctx, ph ui.Handle, _ ui.PresenceState) {
						renderOverlaysPage(c, ph, st, tok)
					})
				})
			}, nav.TabsOpts[string]{
				Label:      "Showcase Pages",
				ItemTestID: func(p string) string { return "tab-" + p },
			})

			ds.ToastHost(c, st.Toasts)
		})
	})
}

func renderOverviewPage(c *ui.Ctx, ph ui.Handle, st *ShowcaseState, tok ds.Tokens) {
	ns := ui.UseNamespace(c)
	dragX := ui.UseSpringState(c, 0, motion.SpringSnappy)
	ph.Size(ui.Fill, ui.Fill).Gap(10)
	ui.Scope(c, func(c *ui.Ctx) {
		st.PanBuilds++
		ui.Box(c.KeyStr("pan-card")).
			TestID("pan-card").
			Size(ui.Px(180), ui.Px(44)).
			Bg(tok.Card).
			Border(ui.Border{Width: 1, Color: tok.Border}).
			Radius(tok.Radius).
			TranslateX(dragX.Float(c)).
			OnPan(ui.PanOpts{
				Slop: 4,
				OnPan: func(ev *ui.PanEvent) {
					switch ev.Phase {
					case ui.PanStart, ui.PanMove:
						dragX.Set(ev.DX)
					case ui.PanEnd, ui.PanCancel:
						dragX.AnimateTo(0, motion.SpringBouncy)
					}
				},
			}).
			Align(ui.AlignCenter, ui.AlignCenter).
			Body(func() {
				ui.Text(c, "Drag me (0-rebuild spring)", text.Style{Size: 12}).Fg(tok.Text)
			})
	})

	ui.Row(c.KeyStr("media-row")).Gap(12).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
		ui.AsyncImage(c, "badge", func(context.Context) (image.Image, error) {
			img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
			for y := range 16 {
				for x := range 16 {
					img.SetNRGBA(x, y, color.NRGBA{R: 0x3B, G: 0x82, B: 0xF6, A: 0xFF})
				}
			}
			return img, nil
		}, ui.AsyncImageOpts{
			Width:  40,
			Height: 40,
			Radius: 6,
			Alt:    "Showcase badge",
		})

		ui.Text(c, "Copyable build hash 9f8a2b", text.Style{Size: 13}).
			Fg(tok.Text).
			TestID("sel-copy").
			Selectable(ui.SelectableOpts{
				WriteClipboard: st.WriteClip,
				OnCopy: func(s string) {
					st.CopiedText.Set(s)
				},
			})
	})

	ui.PresenceWith(c, st.ShowHero.Get(c), ui.PresenceOpts{
		Enter:  ui.TransitionSpec{Duration: 80 * time.Millisecond},
		Spring: &motion.SpringGentle,
	}, func(c *ui.Ctx, pst ui.PresenceState) {
		ui.Box(c.KeyStr("hero")).
			Size(ui.Px(180), ui.Px(40)).
			Radius(tok.Radius).
			Bg(tok.AccentDim).
			PresenceEffect(pst, ui.PresenceScaleFade(0.9)).
			SharedIn(ns, "hero").
			Align(ui.AlignCenter, ui.AlignCenter).
			Body(func() {
				ui.Text(c, "Shared Namespace Hero", text.Style{Size: 12}).Fg(tok.Text)
			})
	})
}

func renderFormsPage(c *ui.Ctx, ph ui.Handle, st *ShowcaseState, tok ds.Tokens) {
	ph.Size(ui.Fill, ui.Fill).Gap(10)
	errTxt := st.EmailError.Get(c)
	ds.TextField(c.KeyStr("email-ff"), "Contact Email", "Used for alerts", errTxt, st.Email, "email")
	ds.Button(c.KeyStr("validate-btn"), "Validate Email", true, func() {
		if !strings.Contains(st.Email.Peek(), "@") {
			st.EmailError.Set("Must contain @")
		} else {
			st.EmailError.Set("")
		}
	}, control.ButtonOpts{TestID: "validate-btn"})
	control.Slider(c.KeyStr("vol"), st.SliderVal, func(c *ui.Ctx, p control.SliderParts) {
		p.Root.Size(ui.Px(220), ui.Px(24)).Body(func() {
			p.Track.Size(ui.Fill, ui.Px(6)).Radius(3).Bg(tok.Border)
			p.Thumb.Size(ui.Px(16), ui.Px(16)).Radius(8).Bg(tok.Accent)
		})
	}, control.SliderOpts{Min: 0, Max: 100, Step: 5, Label: "Volume", TestID: "vol-slider"})
}

func renderDataPage(c *ui.Ctx, ph ui.Handle, st *ShowcaseState, tok ds.Tokens) {
	cols := []collection.TableColumn[string]{
		{ID: "name", Label: "Service", Width: 140, MinWidth: 80, MaxWidth: 260, Resizable: true, Sortable: true},
		{ID: "status", Label: "Status", Width: 110, MinWidth: 60, MaxWidth: 200},
	}
	rows := []string{"API Gateway", "Auth Worker", "Billing Sync"}
	listItems := st.ListItems.Get(c)

	ph.Size(ui.Fill, ui.Fill).Gap(10)
	collection.Table(c.KeyStr("svc-table"), rows, cols, st.TableState,
		func(c *ui.Ctx, p collection.TableHeaderCellParts[string]) {
			p.Handle.Size(ui.Px(p.Width-6), ui.Px(26)).Bg(tok.Elevated).Pad(ui.PadXY(6, 4)).Body(func() {
				ui.Text(c, p.Column.Label, text.Style{Size: 12, Weight: 600}).Fg(tok.Text)
			})
			p.ResizeHandle.TestID("tbl-resize-" + p.Column.ID).Bg(tok.Border)
		},
		func(c *ui.Ctx, h ui.Handle, row string, rIdx int, _ collection.TableColumn[string], cIdx int) {
			txt := row
			if cIdx == 1 {
				txt = "Healthy"
			}
			h.TestID(fmt.Sprintf("tbl-cell-%d-%d", rIdx, cIdx)).Pad(ui.PadXY(6, 4)).Body(func() {
				ui.Text(c, txt, text.Style{Size: 12}).Fg(tok.Text)
			})
		},
		collection.TableOpts[string]{
			Scroll:         st.TableScroll,
			RowHeight:      26,
			ViewportHeight: 90,
			GridMode:       true,
			Label:          "Services",
		},
	).Size(ui.Px(280), ui.Px(120))

	collection.VirtualList(c.KeyStr("tasks"), collection.VirtualListOpts{
		Scroll:         st.ListScroll,
		ItemCount:      len(listItems),
		RowHeight:      28,
		ViewportHeight: 112,
		Selection:      st.ListSel,
		TestID:         "task-vlist",
		RowLabel:       func(i int) string { return listItems[i] },
		OnReorder: func(from, to int) {
			cur := slices.Clone(st.ListItems.Peek())
			item := cur[from]
			cur = append(cur[:from], cur[from+1:]...)
			cur = append(cur[:to], append([]string{item}, cur[to:]...)...)
			st.ListItems.Set(cur)
		},
		RenderRow: func(c *ui.Ctx, h ui.Handle, idx int) {
			h.TestID("task-row-"+listItems[idx]).Bg(tok.Card).Pad(ui.PadXY(8, 4)).Body(func() {
				ui.Text(c, listItems[idx], text.Style{Size: 12}).Fg(tok.Text)
			})
		},
	}).Size(ui.Px(220), ui.Px(112))
}

func renderOverlaysPage(c *ui.Ctx, ph ui.Handle, st *ShowcaseState, tok ds.Tokens) {
	ph.Size(ui.Fill, ui.Fill).Gap(10)
	ui.Row(c.KeyStr("actions")).Gap(8).Body(func() {
		ds.Button(c.KeyStr("open-dlg"), "Open Dialog", true, func() {
			st.DialogOpen.Set(true)
		}, control.ButtonOpts{TestID: "open-dlg-btn"})
		ds.Button(c.KeyStr("push-toast"), "Notify", false, func() {
			st.Toasts.Push(overlay.ToastSpec{Title: "Saved changes", Severity: overlay.ToastInfo})
		}, control.ButtonOpts{TestID: "push-toast-btn"})

		overlay.Popover(c.KeyStr("pop"), st.PopoverOpen,
			func(c *ui.Ctx, h ui.Handle, _ bool) {
				h.Size(ui.Px(84), ui.Px(32)).Bg(tok.Elevated).Radius(6).Align(ui.AlignCenter, ui.AlignCenter).Body(func() {
					ui.Text(c, "Info", text.Style{Size: 12}).Fg(tok.Text)
				})
			},
			func(c *ui.Ctx, p overlay.PopoverContent) {
				p.Handle.Size(ui.Px(140), ui.Px(48)).Bg(tok.Card).Border(ui.Border{Width: 1, Color: tok.Border}).PadAll(8).Body(func() {
					ui.Text(c, "Popover detail", text.Style{Size: 12}).Fg(tok.Text)
				})
			},
			overlay.PopoverOpts{Label: "Info Popover", TestID: "pop-trig"},
		)
	})

	ds.CommandPalette(c.KeyStr("cmd"), []string{"Toggle Theme", "New File", "Open Settings"}, st.PaletteVal, st.PaletteQuery, func(cmd string) {
		st.LastCommand.Set(cmd)
	}, "palette")

	overlay.Dialog(c.KeyStr("dlg"), st.DialogOpen, func(c *ui.Ctx, d overlay.DialogParts) {
		d.Panel.Size(ui.Px(260), ui.Px(120)).Bg(tok.Card).Border(ui.Border{Width: 1, Color: tok.Border}).Radius(tok.Radius).PadAll(12).Gap(8).Body(func() {
			ui.Text(c, "Modal Confirm", text.Style{Size: 14, Weight: 700}).Fg(tok.Text)
			confirmBtn := control.Button(c.KeyStr("dlg-confirm"), func() { d.Close() }, control.ButtonOpts{
				Label:  "Confirm",
				TestID: "dlg-confirm",
			}).Size(ui.Px(90), ui.Px(28)).Bg(tok.Accent).Radius(6).Body(func() {
				ui.Text(c, "Confirm", text.Style{Size: 12}).Fg(ui.Hex(0xFFFFFF))
			})
			d.SetInitialFocus(confirmBtn.Key())
		})
	}, overlay.DialogOpts{Label: "Confirm Dialog", TestID: "modal-dlg"})
}

var _ = input.KeyA
