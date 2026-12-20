package showcase

import (
	"fmt"

	"ekesti.dev/etch/gfx/svg"
	"ekesti.dev/etch/kit/control"
	"ekesti.dev/etch/kit/edit"
	"ekesti.dev/etch/kit/nav"
	"ekesti.dev/etch/kit/overlay"
	"ekesti.dev/etch/ui"
)

// TabPage identifies a page in the native Etch 1.0 showcase app.
type TabPage string

const (
	TabControls TabPage = "Controls"
	TabList     TabPage = "VirtualList"
	TabVector   TabPage = "VectorSVG"
)

var badgeSVG = []byte(`<svg viewBox="0 0 32 32" width="32" height="32"><circle cx="16" cy="16" r="14" fill="#6366F1"/><path d="M9 16 L14 21 L23 11" stroke="#FFFFFF" stroke-width="3" fill="none" stroke-linecap="round"/></svg>`)

// Model holds external application state inspected by tests or apps.
type Model struct {
	ActiveTab *ui.State[TabPage]
	Clicks    *ui.State[int]
	DarkMode  *ui.State[bool]
	SliderVal *ui.State[float64]
	Query     *ui.State[string]
	PopOpen   *ui.State[bool]
	Scroll    *ui.ScrollState
	SVGDoc    *svg.Doc
}

// NewModel initializes deterministic Etch 1.0 showcase state.
func NewModel() *Model {
	doc, _ := svg.Parse(badgeSVG)
	return &Model{
		ActiveTab: ui.NewState(TabControls),
		Clicks:    ui.NewState(0),
		DarkMode:  ui.NewState(true),
		SliderVal: ui.NewState(42.0),
		Query:     ui.NewState("Etch 1.0"),
		PopOpen:   ui.NewState(false),
		Scroll:    &ui.ScrollState{},
		SVGDoc:    doc,
	}
}

// Root builds the declarative multi-page Showcase UI cleanly on Etch 1.0 Shape B+.
func Root(c *ui.Ctx, m *Model) {
	if m == nil {
		m = ui.Use[Model](c, func(dst *Model) { *dst = *NewModel() })
	}
	dark := m.DarkMode.Get(c)
	bg := ui.Hex(0xF8FAFC)
	panelBg := ui.Hex(0xFFFFFF)
	fg := ui.Hex(0x0F172A)
	accent := ui.Hex(0x4F46E5)
	if dark {
		bg = ui.Hex(0x0F172A)
		panelBg = ui.Hex(0x1E293B)
		fg = ui.Hex(0xF8FAFC)
		accent = ui.Hex(0x818CF8)
	}

	ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bg).PadAll(16).Gap(12).Body(func() {
		ui.Row(c).W(ui.Fill).H(ui.Px(40)).Bg(panelBg).Radius(8).PadXY(12, 0).Gap(12).Body(func() {
			if m.SVGDoc != nil {
				ui.SVG(c, m.SVGDoc).Size(ui.Px(28), ui.Px(28))
			}
			ui.Text(c, "Etch 1.0 Showcase").FontSize(18).Fg(fg)
			overlay.Popover(c, m.PopOpen, func(c *ui.Ctx, h ui.Handle, open bool) {
				h.Size(ui.Px(90), ui.Px(28)).Bg(accent).Radius(6).PadXY(8, 0).Body(func() {
					label := "Info"
					if open {
						label = "Close Info"
					}
					ui.Text(c, label).Fg(ui.Hex(0xFFFFFF)).FontSize(12)
				})
			}, func(c *ui.Ctx, p overlay.PopoverContent) {
				p.Handle.Size(ui.Px(200), ui.Px(72)).Bg(panelBg).Radius(8).PadAll(10).Border(ui.Border{Width: 1, Color: accent}).Body(func() {
					ui.Text(c, "Zero-Adapter L2 -> L1 -> L0").Fg(fg).FontSize(12)
				})
			}, overlay.PopoverOpts{Label: "Showcase Info"})
		})

		nav.Tabs(c, m.ActiveTab, []TabPage{TabControls, TabList, TabVector}, func(c *ui.Ctx, api nav.TabsAPI[TabPage]) {
			api.TabList(c, func(render func(func(*ui.Ctx, ui.Handle, TabPage, nav.TabState))) {
				render(func(c *ui.Ctx, h ui.Handle, item TabPage, st nav.TabState) {
					tabBg := panelBg
					if st.Selected {
						tabBg = accent
					}
					h.Size(ui.Px(110), ui.Px(32)).Bg(tabBg).Radius(6).PadXY(10, 0).Body(func() {
						ui.Text(c, string(item)).Fg(fg).FontSize(13)
					})
				})
			}).Gap(8)

			api.Panel(c, TabControls, func(c *ui.Ctx, h ui.Handle, st nav.TabPanelState) {
				h.Bind().Opacity(st.Progress)
				h.Size(ui.Fill, ui.Px(260)).Bg(panelBg).Radius(8).PadAll(16).Body(func() {
					ui.Col(c).Size(ui.Fill, ui.Fill).Gap(12).Body(func() {
						clicks := m.Clicks.Get(c)
						shift := ui.Spring(c, float32(clicks*8), ui.SpringSnappy())
						ui.Row(c).Gap(10).Body(func() {
							btn := control.Button(c, func() {
								m.Clicks.Set(m.Clicks.Peek() + 1)
							}, control.ButtonOpts{Label: "Increment"}).
								Size(ui.Px(120), ui.Px(34)).Bg(accent).Radius(6).Body(func() {
								ui.Text(c, fmt.Sprintf("Count: %d", clicks)).Fg(ui.Hex(0xFFFFFF)).FontSize(13)
							})
							btn.Bind().TranslateX(shift)
							control.Toggle(c, m.DarkMode, func(c *ui.Ctx, th ui.Handle, on bool) {
								tBg := ui.Hex(0x475569)
								if on {
									tBg = ui.Hex(0x22C55E)
								}
								th.Size(ui.Px(110), ui.Px(34)).Bg(tBg).Radius(6).Body(func() {
									ui.Text(c, fmt.Sprintf("Dark: %v", on)).Fg(ui.Hex(0xFFFFFF)).FontSize(13)
								})
							}, control.ToggleOpts{Label: "Dark Mode"})
						})
						control.Slider(c, m.SliderVal, func(c *ui.Ctx, sp control.SliderParts) {
							sp.Root.Size(ui.Px(260), ui.Px(28)).Body(func() {
								sp.Track().Size(ui.Px(260), ui.Px(8)).Bg(bg).Radius(4).Body(func() {
									sp.Thumb().Size(ui.Px(16), ui.Px(16)).Bg(accent).Radius(8)
								})
							})
						}, control.SliderOpts{Min: 0, Max: 100, Label: "Opacity"})
						edit.TextInput(c, m.Query, edit.TextInputOpts{Label: "Search"}).
							Size(ui.Px(260), ui.Px(34)).Bg(bg).Border(ui.Border{Width: 1, Color: accent}).Radius(6).PadXY(8, 0)
					})
				})
			})

			api.Panel(c, TabList, func(c *ui.Ctx, h ui.Handle, st nav.TabPanelState) {
				h.Size(ui.Fill, ui.Px(260)).Bg(panelBg).Radius(8).PadAll(8).Body(func() {
					ui.Col(c).Size(ui.Fill, ui.Px(244)).Scroll(ui.ScrollOpts{State: m.Scroll, Axes: ui.ScrollVertical}).Body(func() {
						ui.ForN(c, 10000, func(c *ui.Ctx, idx int) {
							ui.Row(c).Size(ui.Fill, ui.Px(28)).Bg(bg).PadXY(10, 0).Body(func() {
								ui.Text(c, fmt.Sprintf("Row #%d", idx)).Fg(fg).FontSize(12)
							})
						}, ui.ForOpts{UniformExtent: 28})
					})
				})
			})

			api.Panel(c, TabVector, func(c *ui.Ctx, h ui.Handle, st nav.TabPanelState) {
				h.Size(ui.Fill, ui.Px(260)).Bg(panelBg).Radius(8).PadAll(16).Body(func() {
					if m.SVGDoc != nil {
						ui.SVG(c, m.SVGDoc).Size(ui.Px(120), ui.Px(120))
					}
				})
			})
		}, nav.TabsOpts[TabPage]{Label: "Showcase Tabs"})
	})
}
