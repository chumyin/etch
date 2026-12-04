package kit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func BenchmarkKitTextInputTyping(b *testing.B) {
	val := ui.NewState("")
	var fieldKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			h := kit.TextInput(c.KeyStr("input"), val, kit.TextInputOpts{
				Placeholder: "Search...",
				Style:       text.Style{Size: 14},
				TextColor:   ui.Hex(0x111827),
			}).Size(ui.Px(240), ui.Px(34))
			fieldKey = h.Key()
		})
	}, uitest.TestViewOptions{Width: 280, Height: 60, Scale: 1, Backend: "software"})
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

func BenchmarkKitButtonHoverZeroAlloc(b *testing.B) {
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Fill, ui.Fill).Body(func() {
			for i := range 200 {
				kit.Button(c.KeyInt(i), nil, kit.ButtonOpts{Label: "Btn"}).
					Size(ui.Px(60), ui.Px(30)).
					Bg(ui.Hex(0xE5E7EB)).
					HoverBg(ui.Hex(0xC7D2FE))
			}
		})
	}, uitest.TestViewOptions{Width: 1200, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	ev := input.SurfaceEvent{Kind: input.PointerMove, Y: 15}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev.X = float64((i%10)*60 + 20)
		tv.SendEvent(ev)
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkKitToggleClick(b *testing.B) {
	on := ui.NewState(false)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			kit.Toggle(c.KeyStr("sw"), on, func(c *ui.Ctx, h ui.Handle, state bool) {
				bg := ui.Hex(0xD1D5DB)
				if state {
					bg = ui.Hex(0x4F46E5)
				}
				h.Size(ui.Px(40), ui.Px(22)).Radius(11).Bg(bg)
			}, kit.ToggleOpts{Role: input.RoleSwitch})
		})
	}, uitest.TestViewOptions{Width: 80, Height: 40, Scale: 1, Backend: "software"})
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

func BenchmarkKitSelectGroupSwitch(b *testing.B) {
	sel := ui.NewState(0)
	items := []int{0, 1, 2, 3}
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Scope(c, func(c *ui.Ctx) {
			kit.SelectGroup(c.KeyStr("seg"), sel, items, func(c *ui.Ctx, item ui.Handle, idx int, active bool) {
				bg := ui.Hex(0xF3F4F6)
				if active {
					bg = ui.Hex(0xFFFFFF)
				}
				item.Size(ui.Px(60), ui.Px(28)).Bg(bg)
			})
		})
	}, uitest.TestViewOptions{Width: 260, Height: 40, Scale: 1, Backend: "software"})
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

func BenchmarkKitMenuToggle(b *testing.B) {
	open := ui.NewState(false)
	items := []string{"CSV", "JSON", "PDF"}
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			kit.Button(c.KeyStr("trigger"), func() { open.Set(!open.Peek()) }).
				Size(ui.Px(80), ui.Px(30)).Bg(ui.Hex(0x4F46E5))
			kit.Menu(c, open, items, func(c *ui.Ctx, item ui.Handle, lbl string, _ bool) {
				item.Size(ui.Fill, ui.Px(28)).Bg(ui.Hex(0xFFFFFF)).HoverBg(ui.Hex(0xF3F4F6)).Body(func() {
					ui.Text(c, lbl, text.Style{Size: 13})
				})
			}, kit.MenuOpts{
				Surface: func(p ui.Handle) {
					p.InsetTop(34).InsetLeft(0).Size(ui.Px(140), ui.Hug).Bg(ui.Hex(0xFFFFFF))
				},
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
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
