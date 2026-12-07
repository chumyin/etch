package kit_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func BenchmarkControlButtonHoverZeroAlloc(b *testing.B) {
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Fill, ui.Fill).Body(func() {
			for i := range 200 {
				ui.Key(c, i, func() {
					control.Button(c, nil, control.ButtonOpts{Label: "Btn"}).
						Size(ui.Px(60), ui.Px(30)).
						Bg(ui.Hex(0xE5E7EB)).
						HoverBg(ui.Hex(0xC7D2FE))
				})
			}
		})
	}, uitest.TestViewOptions{Width: 1200, Height: 40, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	ev := input.SurfaceEvent{Kind: input.PointerMove, Y: 15}
	// Warm up cursor/hover state before checking allocations.
	for i := range 4 {
		ev.X = float64((i%10)*60 + 20)
		tv.SendEvent(ev)
		tv.StepFrame(16 * time.Millisecond)
	}
	step := 0
	if allocs := testing.AllocsPerRun(10, func() {
		ev.X = float64((step%10)*60 + 20)
		step++
		tv.SendEvent(ev)
		tv.StepFrame(16 * time.Millisecond)
	}); allocs != 0 {
		b.Fatalf("hover move allocated %.1f times/op, want 0", allocs)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev.X = float64((i%10)*60 + 20)
		tv.SendEvent(ev)
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkControlToggleClick(b *testing.B) {
	on := ui.NewState(false)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			control.Toggle(c, on, func(c *ui.Ctx, h ui.Handle, state bool) {
				bg := ui.Hex(0xD1D5DB)
				if state {
					bg = ui.Hex(0x4F46E5)
				}
				h.Size(ui.Px(40), ui.Px(22)).Radius(11).Bg(bg)
			}, control.ToggleOpts{Role: input.RoleSwitch})
		})
	}, uitest.TestViewOptions{Width: 80, Height: 40, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 11})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 11, Clicks: 1})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 11})
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkControlSegmentedSwitch(b *testing.B) {
	sel := ui.NewState(0)
	items := []int{0, 1, 2, 3}
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Scope(c, func(c *ui.Ctx) {
			nav.Segmented(c, sel, items, func(c *ui.Ctx, parts nav.SegmentedParts[int]) {
				parts.RenderItems(func(c *ui.Ctx, item ui.Handle, _ int, st nav.SegmentedItemState) {
					bg := ui.Hex(0xF3F4F6)
					if st.Selected {
						bg = ui.Hex(0xFFFFFF)
					}
					item.Size(ui.Px(60), ui.Px(28)).Bg(bg)
				})
			})
		})
	}, uitest.TestViewOptions{Width: 260, Height: 40, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := float64((i%4)*60 + 30)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: 14})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: 14, Clicks: 1})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: 14})
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkNavTabsSwitch(b *testing.B) {
	active := ui.NewState("Overview")
	tabs := []string{"Overview", "Orders", "Customers", "Settings"}
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			nav.Tabs(c, active, tabs, func(c *ui.Ctx, api nav.TabsAPI[string]) {
				api.TabList(c, func(renderTabs func(func(*ui.Ctx, ui.Handle, string, nav.TabState))) {
					renderTabs(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
						bg := ui.Hex(0xF3F4F6)
						if st.Selected {
							bg = ui.Hex(0x4F46E5)
						}
						h.Size(ui.Px(80), ui.Px(32)).Bg(bg)
					})
				}).Size(ui.Fill, ui.Px(32))
				for _, tab := range tabs {
					api.Panel(c, tab, func(c *ui.Ctx, _ ui.Handle, _ ui.PresenceState) {
						ui.Text(c, tab, text.Style{Size: 13})
					})
				}
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 120, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := float64((i%len(tabs))*80 + 40)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: 16})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: 16, Clicks: 1})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: 16})
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkEditTextInputTyping(b *testing.B) {
	val := ui.NewState("")
	tc := ui.Hex(0x111827)
	var fieldKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			h := edit.TextInput(c, val, edit.TextInputOpts{
				Placeholder: "Search...",
				Style:       text.Style{Size: 14},
				TextColor:   &tc,
			}).Size(ui.Px(240), ui.Px(34))
			fieldKey = h.Key()
		})
	}, uitest.TestViewOptions{Width: 280, Height: 60, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	tv.View.Focus(fieldKey)
	cl := tv.Harness.TextInputState().Client

	chars := []string{"a", "b", "c", "d", "e"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&7 == 7 {
			val.Set("")
		} else {
			cl.ReplaceText(nil, chars[i%len(chars)])
		}
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkOverlayMenuToggle(b *testing.B) {
	open := ui.NewState(false)
	items := []overlay.MenuItem{
		{ID: "csv", Label: "CSV"},
		{ID: "json", Label: "JSON"},
		{ID: "pdf", Label: "PDF"},
	}
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.Menu(c, open, items,
				func(c *ui.Ctx, h ui.Handle, _ bool) {
					h.Size(ui.Px(80), ui.Px(30)).Bg(ui.Hex(0x4F46E5))
				},
				func(c *ui.Ctx, h ui.Handle, item overlay.MenuItem, _ overlay.MenuRenderItemState) {
					h.Size(ui.Fill, ui.Px(28)).Bg(ui.Hex(0xFFFFFF)).HoverBg(ui.Hex(0xF3F4F6)).Body(func() {
						ui.Text(c, item.Label, text.Style{Size: 13})
					})
				},
				overlay.MenuOpts{
					RenderContainer: func(_ *ui.Ctx, p ui.Handle, _ ui.PresenceState) {
						p.Size(ui.Px(140), ui.Hug).Bg(ui.Hex(0xFFFFFF))
					},
				},
			)
		})
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		open.Set(i&1 == 0)
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkCollectionVirtualListHover(b *testing.B) {
	const totalRows = 100_000
	scroll := ui.ScrollState{}
	labels := make([]string, 64)
	for i := range labels {
		labels[i] = fmt.Sprintf("Row %d", i)
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		collection.VirtualList(c, collection.VirtualListOpts{
			Scroll:         &scroll,
			ItemCount:      totalRows,
			RowHeight:      32,
			ViewportHeight: 320,
			Overscan:       2,
			RenderRow: func(c *ui.Ctx, h ui.Handle, rowIdx int) {
				h.Bg(ui.Hex(0xFFFFFF)).HoverBg(ui.Hex(0xF3F4F6)).Body(func() {
					ui.Text(c, labels[rowIdx%len(labels)], text.Style{Size: 13})
				})
			},
		}).Size(ui.Fill, ui.Fill)
	}, uitest.TestViewOptions{Width: 400, Height: 320, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	ev := input.SurfaceEvent{Kind: input.PointerMove, X: 120}
	for i := range 4 {
		ev.Y = float64((i%8)*32 + 16)
		tv.SendEvent(ev)
		tv.StepFrame(16 * time.Millisecond)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev.Y = float64((i%8)*32 + 16)
		tv.SendEvent(ev)
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkPaneSplitPaneDrag(b *testing.B) {
	ratio := ui.NewState(float32(0.5))
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.SplitPane(c, ratio,
			func(_ *ui.Ctx, h ui.Handle) {
				h.Bg(ui.Hex(0xF9FAFB))
			},
			func(_ *ui.Ctx, h ui.Handle) {
				h.Bg(ui.Hex(0xFFFFFF))
			},
			func(_ *ui.Ctx, h ui.Handle, _ pane.SashState) {
				h.Bg(ui.Hex(0xD1D5DB))
			},
			pane.SplitPaneOpts{SashSize: 6},
		).Size(ui.Fill, ui.Fill)
	}, uitest.TestViewOptions{Width: 800, Height: 400, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	startX := 400.0
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: startX, Y: 200})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: startX, Y: 200, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := 250.0 + float64((i%10)*30)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: 200})
		tv.StepFrame(16 * time.Millisecond)
	}
	b.StopTimer()
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 400, Y: 200, Button: 0})
}
