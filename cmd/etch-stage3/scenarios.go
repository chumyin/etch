package main

import (
	"fmt"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	rtcanvas "github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"math"
	"strings"
	"time"
	"unicode/utf16"
)

type headlessRunner struct {
	name         string
	chunks       int
	hits         int
	rebuilds     *int
	strictSteady bool
	step         func(i int)
	close        func()
	rec          *probe.Recorder
}

var noopClick = func(*ui.InputEvent) {}

func balancedGridDims(count int, w int) (cols, rows int, cardW float32) {
	if count <= 1 {
		return 1, 1, float32(min(w-48, 220))
	}
	cols = max(1, int(math.Ceil(math.Sqrt(float64(count)*1.4))))
	cols = min(cols, 12)
	rows = (count + cols - 1) / cols
	cardW = max(68, float32(w-48-(cols-1)*10)/float32(cols))
	return cols, rows, cardW
}

func buildHeadlessScenario(name, backend string, cfg stage3Config, pool *labelPool) (*headlessRunner, error) {
	rec := probe.NewRecorder(true)
	rec.SetOverlay(cfg.Overlay)
	w, h, scale := cfg.Width, cfg.Height, cfg.Scale

	switch name {
	case "hover":
		cols, rows, cardW := balancedGridDims(cfg.Cards, w)
		const toolbarH, pad, gap = 52, 20, 10
		cardH := max(36, float32(h-toolbarH-2*pad-(rows-1)*gap)/float32(rows))
		baseCol, hoverCol := ui.Hex(0x162033), ui.Hex(0x2563EB)
		borderCol, textCol := ui.Hex(0x243249), ui.Hex(0xE2E8F0)
		states := make([]*ui.State[ui.Color], cfg.Cards)
		for i := range states {
			states[i] = ui.NewState(baseCol)
		}
		rebuilds := 0
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				ui.Row(c.KeyStr("toolbar")).Size(ui.Fill, ui.Px(toolbarH)).
					Bg(ui.Hex(0x0F172A)).Pad(ui.Edge{Left: 20, Right: 20, Top: 12}).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Etch Stage 3 — Hover (%d cards)", cfg.Cards), text.Style{Size: 15}).Fg(ui.Hex(0xF8FAFC))
					})
				ui.Col(c.KeyStr("grid")).Size(ui.Fill, ui.Fill).
					Pad(ui.Edge{Left: pad, Top: pad, Right: pad, Bottom: pad}).Gap(gap).
					Body(func() {
						for r := range rows {
							ui.Row(c.KeyInt(2000+r)).Size(ui.Fill, ui.Px(cardH)).Gap(gap).Body(func() {
								for col := range cols {
									idx := r*cols + col
									if idx >= cfg.Cards {
										break
									}
									st := states[idx]
									ui.Box(c.KeyInt(idx)).Size(ui.Px(cardW), ui.Px(cardH)).
										Bg(ui.StateColor(c, st)).Radius(8).
										Border(ui.Border{Width: 1, Color: borderCol}).
										Pad(ui.Edge{Left: 10, Top: 8}).Cursor(input.CursorPointer).
										OnHover(func(entered bool) {
											if entered {
												st.Set(hoverCol)
											} else {
												st.Set(baseCol)
											}
										}).
										OnClick(noopClick).
										Body(func() { ui.Text(c, pool.cards[idx], text.Style{Size: 12}).Fg(textCol) })
								}
							})
						}
					})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				cell := i % cfg.Cards
				r, col := cell/cols, cell%cols
				px := float64(pad) + float64(col)*(float64(cardW)+gap) + float64(cardW)/2
				py := float64(toolbarH+pad) + float64(r)*(float64(cardH)+gap) + float64(cardH)/2
				tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: px, Y: py, Timestamp: time.Duration(i+1) * 8 * time.Millisecond})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "field":
		count := cfg.Cards
		cols, rows, _ := balancedGridDims(count, w)
		cellW := max(10, float32(w-32)/float32(cols))
		cellH := max(10, float32(h-32)/float32(rows))
		loopSpec := motion.TweenSpec{Duration: 600 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseStandard}
		rebuilds := 0
		textCol := ui.Hex(0xF1F5F9)
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Box(c.KeyStr("field")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				for i := range count {
					tw := ui.Tween(c, i, 0, 28, loopSpec)
					x := float32(i%cols)*cellW + 16
					y := float32(i/cols)*cellH + 14
					ui.Box(c.KeyInt(i)).Size(ui.Px(min(cellW-12, 110)), ui.Px(min(cellH-12, 72))).
						Pos(x, y).Translate(tw, ui.Const(0)).
						Bg(ui.Hex(0x162033)).Radius(10).Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).
						Pad(ui.Edge{Left: 8, Top: 8}).Cursor(input.CursorPointer).OnClick(noopClick).
						Body(func() { ui.Text(c, pool.cards[i], text.Style{Size: 12}).Fg(textCol) })
				}
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step:  func(int) { tv.StepFrame(8 * time.Millisecond) },
			close: tv.Close,
		}, nil

	case "typing":
		initial := "Etch Document Editor — Line 1"
		docText := ui.NewState(initial)
		ime := newStage3IMEClient(initial)
		var editorKey ui.NodeKey
		rebuilds := 0
		fg := ui.Hex(0xF8FAFC)
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Row(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				ui.Col(c.KeyStr("sidebar")).Size(ui.Px(240), ui.Fill).Bg(ui.Hex(0x0F172A)).
					Pad(ui.Edge{Left: 12, Top: 16, Right: 12, Bottom: 16}).Gap(6).
					Body(func() {
						for i := range 20 {
							ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Px(28)).Bg(ui.Hex(0x162033)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(input.CursorPointer).OnClick(noopClick).
								Body(func() { ui.Text(c, fmt.Sprintf("chapter_%02d.md", i+1), text.Style{Size: 12}).Fg(ui.Hex(0xCBD5E1)) })
						}
					})
				ui.Col(c.KeyStr("main")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 32, Top: 28, Right: 32, Bottom: 28}).
					Body(func() {
						editorKey = c.KeyStrID("editorInput")
						ui.Box(c.KeyStr("editorInput")).Size(ui.Fill, ui.Px(260)).RelayoutBoundary().
							Bg(ui.Hex(0x162033)).Radius(8).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
							Pad(ui.Edge{Left: 16, Top: 16, Right: 16, Bottom: 16}).
							Focusable().TextInput(ime, input.TextPurposeNormal).
							Body(func() { ui.TextState(c, docText, text.Style{Size: 16}).Fg(fg) })
					})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		tv.View.Focus(editorKey)
		tv.StepFrame(4 * time.Millisecond)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				switch i % 4 {
				case 0:
					ime.SetMarkedText(nil, "ni", input.TextRange{Start: 2, End: 2})
				case 1:
					ime.ReplaceText(nil, "日本語 ")
				case 2:
					ime.SetMarkedText(nil, "zh", input.TextRange{Start: 2, End: 2})
				default:
					ime.ReplaceText(nil, "abc ")
				}
				if len(ime.units) > 220 {
					ime.reset("Etch Document Editor — ")
				}
				docText.Set(ime.String())
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "list-edit", "list3000-edit", "list-scroll", "list3000-scroll":
		rowCount := cfg.Rows
		if strings.HasPrefix(name, "list3000") && cfg.Rows == 2000 {
			rowCount = 3000
		}
		row0Text := ui.NewState("Live Row 0000 — tick 0")
		scrollSt := ui.NewScrollState()
		rebuilds := 0
		evenBg, oddBg, fg := ui.Hex(0x162033), ui.Hex(0x1B263B), ui.Hex(0xE2E8F0)
		hoverFn := func(bool) {}
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				ui.Col(c.KeyStr("list")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
					Pad(ui.Edge{Left: 24, Right: 24, Top: 12, Bottom: 12}).Gap(4).
					Body(func() {
						ui.Row(c.KeyInt(0)).Size(ui.Px(960), ui.Px(28)).RelayoutBoundary().
							Bg(evenBg).Radius(4).Pad(ui.Edge{Left: 12, Top: 6}).
							Cursor(input.CursorPointer).OnHover(hoverFn).OnClick(noopClick).
							Body(func() { ui.TextState(c, row0Text, text.Style{Size: 12}).Fg(ui.Hex(0x38BDF8)) })
						for i := 1; i < rowCount; i++ {
							bg := evenBg
							if i&1 == 1 {
								bg = oddBg
							}
							ui.Row(c.KeyInt(i)).Size(ui.Px(960), ui.Px(28)).
								Bg(bg).Radius(4).Pad(ui.Edge{Left: 12, Top: 6}).
								Cursor(input.CursorPointer).OnHover(hoverFn).OnClick(noopClick).
								Body(func() { ui.Text(c, pool.list[i], text.Style{Size: 12}).Fg(fg) })
						}
					})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		labels := [2]string{"Live Row 0000 — tick A", "Live Row 0000 — tick B"}
		isEdit := strings.HasSuffix(name, "-edit")
		return &headlessRunner{
			name: fmt.Sprintf("%s(%d)", name, rowCount), chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				if isEdit {
					row0Text.Set(labels[i&1])
					tv.StepFrame(8 * time.Millisecond)
					return
				}
				ts := time.Duration(i+1) * 8 * time.Millisecond
				dy := 24.0
				if i&64 != 0 {
					dy = -24.0
				}
				tv.SendEvent(input.SurfaceEvent{
					Kind: input.PointerScroll, X: 480, Y: 360, DY: dy,
					Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
				})
				tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 480, Y: float64(100 + (i%16)*28), Timestamp: ts})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "glass":
		rebuilds := 0
		loopSpec := motion.TweenSpec{Duration: 900 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseInOut}
		palette := [4]ui.Color{ui.Hex(0xEC4899), ui.Hex(0x3B82F6), ui.Hex(0x10B981), ui.Hex(0xF59E0B)}
		fg := ui.Hex(0xF8FAFC)
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				ui.Box(c.KeyStr("backdrop")).Size(ui.Fill, ui.Fill).Body(func() {
					for i := range 24 {
						x := float32((i%6)*200 + 30)
						y := float32((i/6)*180 + 40)
						ui.Box(c.KeyInt(i)).Size(ui.Px(160), ui.Px(140)).Pos(x, y).Bg(palette[i%4]).Radius(18).
							Pad(ui.Edge{Left: 14, Top: 14}).
							Body(func() { ui.Text(c, pool.cards[i], text.Style{Size: 13}).Fg(fg) })
					}
				})
				ui.Col(c.KeyStr("sidebar")).Size(ui.Px(280), ui.Fill).
					Bg(ui.RGBA(0.08, 0.12, 0.2, 0.55)).Blur(ui.Blur{Radius: 18, Backdrop: true}).
					Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.16)}).
					Pad(ui.Edge{Left: 20, Top: 28}).
					Body(func() { ui.Text(c, "Frosted Glass Sidebar", text.Style{Size: 16}).Fg(fg) })

				popMove := ui.Tween(c, "glassPopover", 0, 220, loopSpec)
				ui.Portal(c, ui.PortalOpts{ZOrder: 50}).Size(ui.Px(360), ui.Px(220)).Pos(360, 220).
					Translate(popMove, ui.Const(0)).Bg(ui.RGBA(0.1, 0.14, 0.24, 0.52)).
					Radius(16).Blur(ui.Blur{Radius: 16, Backdrop: true}).
					Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.4), Blur: 24, OffsetY: 10}).
					Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.24)}).
					Pad(ui.Edge{Left: 20, Top: 20}).
					Body(func() { ui.Text(c, "Glass Popover Surface", text.Style{Size: 15}).Fg(fg) })
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step:  func(int) { tv.StepFrame(8 * time.Millisecond) },
			close: tv.Close,
		}, nil

	case "page":
		numUnits := cfg.Blocks
		rebuilds := 0
		var anchorLayer scene.LayerID
		var canvas *rtcanvas.Canvas
		themeParams := make([]scene.ParamID, numUnits)
		fg := ui.Hex(0xF8FAFC)
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				ui.Row(c.KeyStr("tb")).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x0F172A)).
					Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Stage 3 Retained Canvas (%d blocks)", numUnits), text.Style{Size: 15}).Fg(fg)
						ui.Spacer(c)
						for b := range 8 {
							ui.Box(c.KeyInt(b)).Size(ui.Px(68), ui.Px(30)).Bg(ui.Hex(0x162033)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(input.CursorPointer).OnClick(noopClick).
								Body(func() { ui.Text(c, fmt.Sprintf("Tool %d", b+1), text.Style{Size: 12}).Fg(fg) })
						}
					})
				ui.Row(c.KeyStr("ws")).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Col(c.KeyStr("outline")).Size(ui.Px(220), ui.Fill).Bg(ui.Hex(0x111827)).
						Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(6).
						Body(func() {
							for i := range 16 {
								ui.Box(c.KeyInt(100+i)).Size(ui.Fill, ui.Px(26)).Bg(ui.Hex(0x162033)).Radius(5).
									Pad(ui.Edge{Left: 8, Top: 5}).Cursor(input.CursorPointer).OnClick(noopClick).
									Body(func() { ui.Text(c, pool.outline[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
							}
						})
					ui.Box(c.KeyStr("docViewport")).Size(ui.Fill, ui.Fill).
						Anchor(func(a *ui.NodeAnchor) {
							anchorLayer = a.Layer
							if canvas == nil && a.Visible {
								canvas = rtcanvas.NewCanvas(a.Surface, a.Layer, 0)
								sc := a.Surface.Scene()
								for u := range numUnits {
									pID, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
									themeParams[u] = pID
									y := float32(u * 76)
									canvas.AllocSubChunk(int32(u), []scene.Primitive{
										scene.RectPrimitive(a.Layer, 24, y+8, 960, 64, [4]float32{8, 8, 8, 8}, 0, pID, 0),
										scene.InlineRectPrimitive(a.Layer, 48, y+22, 420, 12, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(56, 189, 248, 220)),
									})
									canvas.AddPersistentHitRegion(hit.Region{
										NodeID: uint64(50000 + u),
										Bounds: geom.RectF{X: 24, Y: float64(y + 8), W: 960, H: 64},
										Flags:  hit.FlagHoverable | hit.FlagFocusable,
									})
								}
								a.OnUnmount = func() {
									sc := a.Surface.Scene()
									for u := range numUnits {
										if themeParams[u] != 0 {
											sc.Params().Free(themeParams[u])
											themeParams[u] = 0
										}
									}
									if canvas != nil {
										canvas.Free()
										canvas = nil
									}
								}
							} else if canvas != nil {
								canvas.SetLayer(a.Layer, 0, 1)
							}
						}).
						DrawOver(func(p *paint.Painter, _ geom.RectF) {
							p.RoundedRect(geom.RectF{X: 48, Y: 48, W: 320, H: 22}, [4]float32{3, 3, 3, 3}, paint.RGBA(0.22, 0.56, 0.96, 0.25))
							p.FillRect(geom.RectF{X: 48, Y: 48, W: 2, H: 22}, paint.Hex(0x38BDF8))
						})
				})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				sc := tv.Harness.Surface.Scene()
				t := float32(i&63) / 63.0
				sc.Layers().SetTransform(anchorLayer, scene.TranslateTransform(0, -float32(i%480)*1.5))
				col := [4]float32{0.92 - 0.80*t, 0.94 - 0.78*t, 0.98 - 0.74*t, 1}
				params := sc.Params()
				for u := range numUnits {
					params.Set(themeParams[u], scene.ParamEntry{Color: col})
				}
				tv.Harness.Surface.MarkDirty(input.DirtyParam)
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "studio-workspace":
		initial := "package main\n// Stage 3 Studio Workspace"
		docText := ui.NewState(initial)
		ime := newStage3IMEClient(initial)
		sidebarSc := ui.NewScrollState()
		badges := make([]*ui.State[ui.Color], cfg.Badges)
		idleBadge, hotBadge := ui.Hex(0x162033), ui.Hex(0x2563EB)
		for i := range badges {
			badges[i] = ui.NewState(idleBadge)
		}
		pulseSpec := motion.TweenSpec{Duration: 800 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseInOut}
		bgRoot, bgPanel, bgRowEven, bgRowOdd := ui.Hex(0x0A0F1C), ui.Hex(0x0F172A), ui.Hex(0x162033), ui.Hex(0x1B263B)
		fg, muted := ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)
		rebuilds := 0
		var editorKey ui.NodeKey
		hoverFn := func(bool) {}

		const sectionSize = 100
		sections := (cfg.Rows + sectionSize - 1) / sectionSize

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
				ui.Row(c.KeyStr("toolbar")).Size(ui.Fill, ui.Px(48)).Bg(bgPanel).
					Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
					Body(func() {
						pulse := ui.Tween(c, "syncDot", 0.35, 1.0, pulseSpec)
						ui.Box(c.KeyStr("dot")).Size(ui.Px(10), ui.Px(10)).Radius(5).Opacity(pulse).Bg(ui.Hex(0x10B981))
						ui.Text(c, fmt.Sprintf("Etch Studio (%d rows, %d badges)", cfg.Rows, cfg.Badges), text.Style{Size: 15}).Fg(fg)
						ui.Spacer(c)
						for b := range 6 {
							ui.Box(c.KeyInt(9000+b)).Size(ui.Px(74), ui.Px(28)).Bg(bgRowEven).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 5}).Cursor(input.CursorPointer).OnClick(noopClick).
								Body(func() { ui.Text(c, fmt.Sprintf("Action %d", b+1), text.Style{Size: 12}).Fg(fg) })
						}
					})
				ui.Row(c.KeyStr("panes")).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Col(c.KeyStr("sidebar")).Size(ui.Px(260), ui.Fill).Bg(bgPanel).Clip(ui.ClipRect).
						ScrollState(sidebarSc, ui.ScrollOpts{Axes: ui.ScrollVertical}).
						Pad(ui.Edge{Left: 8, Right: 8, Top: 8, Bottom: 8}).Gap(2).
						Body(func() {
							for sec := range sections {
								ui.Col(c.KeyInt(5000+sec)).Size(ui.Fill, ui.Hug).Gap(2).Body(func() {
									ui.Box(c.KeyInt(6000+sec)).Size(ui.Fill, ui.Px(24)).Bg(ui.Hex(0x0B1222)).Radius(4).
										Sticky(ui.StickyTop(0)).Pad(ui.Edge{Left: 8, Top: 4}).
										Body(func() { ui.Text(c, fmt.Sprintf("PACKAGE %02d", sec), text.Style{Size: 11}).Fg(ui.Hex(0x38BDF8)) })
									end := min(cfg.Rows, (sec+1)*sectionSize)
									for idx := sec * sectionSize; idx < end; idx++ {
										bg := bgRowEven
										if idx&1 == 1 {
											bg = bgRowOdd
										}
										ui.Box(c.KeyInt(idx)).Size(ui.Fill, ui.Px(24)).Bg(bg).Radius(4).
											Pad(ui.Edge{Left: 10, Top: 4}).Cursor(input.CursorPointer).
											OnHover(hoverFn).OnClick(noopClick).
											Body(func() { ui.Text(c, pool.sidebar[idx], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
									}
								})
							}
						})
					ui.Col(c.KeyStr("editorPane")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 20, Top: 16, Right: 20, Bottom: 16}).Gap(12).
						Body(func() {
							ui.Text(c, "main.go — Document Editor (RelayoutBoundary)", text.Style{Size: 14}).Fg(muted)
							ui.Row(c.KeyStr("editorRow")).Size(ui.Fill, ui.Fill).Gap(8).Body(func() {
								ui.Box(c.KeyStr("gutter")).Size(ui.Px(36), ui.Fill).Bg(bgPanel).Radius(6).
									Draw(func(p *paint.Painter, b geom.RectF) {
										for ln := range 14 {
											p.FillRect(geom.RectF{X: 10, Y: float64(16 + ln*26), W: 14, H: 4}, paint.Hex(0x475569))
										}
									})
								editorKey = c.KeyStrID("editorInput")
								ui.Box(c.KeyStr("editorInput")).Size(ui.Fill, ui.Fill).RelayoutBoundary().
									Bg(ui.Hex(0x131C2E)).Radius(8).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
									Pad(ui.Edge{Left: 16, Top: 14, Right: 16, Bottom: 14}).
									Focusable().TextInput(ime, input.TextPurposeNormal).
									Body(func() { ui.TextState(c, docText, text.Style{Size: 15}).Fg(fg) })
							})
						})
					ui.Col(c.KeyStr("inspector")).Size(ui.Px(240), ui.Fill).Bg(bgPanel).
						Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(8).
						Body(func() {
							ui.Text(c, "Inspector Diagnostics", text.Style{Size: 13}).Fg(fg)
							for i := range badges {
								st := badges[i]
								ui.Box(c.KeyInt(7000+i)).Size(ui.Fill, ui.Px(46)).Bg(ui.StateColor(c, st)).
									Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
									Pad(ui.Edge{Left: 10, Top: 8}).Cursor(input.CursorPointer).
									OnHover(func(entered bool) {
										if entered {
											st.Set(hotBadge)
										} else {
											st.Set(idleBadge)
										}
									}).
									OnClick(noopClick).
									Body(func() { ui.Text(c, fmt.Sprintf("Metric Probe #%02d", i+1), text.Style{Size: 12}).Fg(fg) })
							}
						})
				})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		tv.View.Focus(editorKey)
		tv.StepFrame(4 * time.Millisecond)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				ts := time.Duration(i+2) * 8 * time.Millisecond
				switch i % 4 {
				case 0:
					ime.SetMarkedText(nil, "ni", input.TextRange{Start: 2, End: 2})
				case 1:
					ime.ReplaceText(nil, "日本語 ")
				case 2:
					ime.SetMarkedText(nil, "zh", input.TextRange{Start: 2, End: 2})
				default:
					ime.ReplaceText(nil, "func ")
				}
				if len(ime.units) > 200 {
					ime.reset("package main\n// ")
				}
				docText.Set(ime.String())
				if i&1 == 0 {
					tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: float64(w - 120), Y: float64(100 + (i%min(cfg.Badges, 12))*54), Timestamp: ts})
				} else {
					tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 120, Y: float64(90 + (i%16)*26), Timestamp: ts})
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "morph-gallery":
		cols, rows, cardW := balancedGridDims(cfg.Cards, w)
		cardH := max(60, float32(h-96-(rows-1)*10)/float32(rows))
		selected := ui.NewState(-1)
		rebuilds := 0
		heroSpec := motion.TransitionSpec{Duration: 260 * time.Millisecond, Bezier: motion.EaseInOut}
		presSpec := motion.TransitionSpec{Duration: 240 * time.Millisecond, Bezier: motion.EaseOutCubic}
		cardBg, borderCol, fg := ui.Hex(0x162033), ui.Hex(0x243249), ui.Hex(0xF8FAFC)

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			sel := selected.Get(c)
			heroT := float32(0)
			if sel >= 0 {
				heroT = 1
			}
			master := ui.Transition(c, "heroMaster", heroT, heroSpec)
			ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				ui.Col(c.KeyStr("gallery")).Size(ui.Fill, ui.Fill).
					Scale(ui.Lerp(c, 1.0, 0.94, master)).Opacity(ui.Lerp(c, 1.0, 0.55, master)).
					Pad(ui.Edge{Left: 24, Top: 24, Right: 24, Bottom: 24}).Gap(10).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Stage 3 — Hero Morph Gallery (%d Cards + BackdropBlur)", cfg.Cards), text.Style{Size: 16}).Fg(fg)
						for r := range rows {
							ui.Row(c.KeyInt(100+r)).Size(ui.Fill, ui.Px(cardH)).Gap(10).Body(func() {
								for col := range cols {
									idx := r*cols + col
									if idx >= cfg.Cards {
										break
									}
									ui.Box(c.KeyInt(idx)).Size(ui.Px(cardW), ui.Px(cardH)).
										Bg(cardBg).Radius(12).Border(ui.Border{Width: 1, Color: borderCol}).
										Pad(ui.Edge{Left: 12, Top: 12}).Cursor(input.CursorPointer).OnClick(noopClick).
										Body(func() { ui.Text(c, pool.morph[idx], text.Style{Size: 13}).Fg(fg) })
								}
							})
						}
					})
				ui.Presence(c, "heroPortal", sel >= 0, presSpec, func(c *ui.Ctx, st ui.PresenceState) {
					idx := max(sel, 0) % cfg.Cards
					srcX := float32(idx%cols)*(cardW+10) + 24
					srcY := float32(idx/cols)*(cardH+10) + 60
					ui.Portal(c, ui.PortalOpts{ZOrder: 120, Modal: true}).Size(ui.Fill, ui.Fill).Body(func() {
						ui.Box(c.KeyStr("scrim")).Size(ui.Fill, ui.Fill).
							Opacity(st.Progress).Bg(ui.RGBA(0.03, 0.05, 0.1, 0.55)).
							Blur(ui.Blur{Radius: 14, Backdrop: true})
						ui.Col(c.KeyStr("detailSheet")).Size(ui.Px(640), ui.Px(500)).Pos(float32(w/2-320), float32(h/2-250)).
							Translate(ui.Lerp(c, srcX-float32(w/2-320), 0, st.Progress), ui.Lerp(c, srcY-float32(h/2-250), 0, st.Progress)).
							Scale(ui.Lerp(c, 0.32, 1.0, st.Progress)).Opacity(st.Progress).
							Bg(ui.Hex(0x162033)).Radius(18).
							Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 28, OffsetY: 14}).
							Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).
							Pad(ui.Edge{Left: 28, Top: 28, Right: 28, Bottom: 28}).Gap(14).
							Cursor(input.CursorPointer).OnClick(noopClick).
							Body(func() {
								ui.Text(c, pool.morph[idx], text.Style{Size: 22}).Fg(fg)
								ui.Text(c, "Portal + BackdropBlur + Shadow + Master Transition", text.Style{Size: 13}).Fg(ui.Hex(0x94A3B8))
							})
					})
				})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				if i%24 == 0 {
					selected.Set((i / 24) % cfg.Cards)
				} else if i%24 == 12 {
					selected.Set(-1)
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "animated-list":
		total := cfg.ListItems
		orderGen := ui.NewState(0)
		filterCut := ui.NewState(false)
		scrollSt := ui.NewScrollState()
		rebuilds := 0
		cardA, cardB, fg := ui.Hex(0x162033), ui.Hex(0x1B263B), ui.Hex(0xE2E8F0)

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			gen := orderGen.Get(c)
			cut := filterCut.Get(c)
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				ui.Row(c.KeyStr("head")).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x0F172A)).
					Pad(ui.Edge{Left: 20, Top: 12}).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Stage 3 — Animated Task List (%d Spring Rows)", total), text.Style{Size: 15}).Fg(fg)
					})
				ui.Box(c.KeyStr("listBox")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
					Pad(ui.Edge{Left: 24, Right: 24, Top: 12, Bottom: 12}).
					Body(func() {
						slot := 0
						for idx := range total {
							id := idx
							if gen&1 == 1 {
								id = (idx*7 + gen*13) % total
							}
							if cut && id%3 != 0 {
								continue
							}
							targetY := float32(slot * 36)
							slot++
							ySpring := ui.Spring(c, id, targetY, ui.SpringSnappy)
							bg := cardA
							if id&1 == 1 {
								bg = cardB
							}
							ui.Row(c.KeyInt(id)).Size(ui.Px(float32(w-80)), ui.Px(30)).
								Pos(0, 0).TranslateY(ySpring).Bg(bg).Radius(6).
								Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
								Pad(ui.Edge{Left: 12, Top: 6}).Cursor(input.CursorPointer).OnClick(noopClick).
								Body(func() { ui.Text(c, pool.tasks[id], text.Style{Size: 12}).Fg(fg) })
						}
					})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				if i%32 == 0 {
					orderGen.Set(orderGen.Peek() + 1)
				} else if i%32 == 16 {
					filterCut.Set(!filterCut.Peek())
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "live-data-grid":
		scrollSt := ui.NewScrollState()
		var liveMetric [8]*ui.State[string]
		var liveColor [8]*ui.State[ui.Color]
		for i := range liveMetric {
			liveMetric[i] = ui.NewState("0.42 ms")
			liveColor[i] = ui.NewState(ui.Hex(0x162033))
		}
		bgRoot, bgHead, evenBg, oddBg := ui.Hex(0x0A0F1C), ui.Hex(0x0F172A), ui.Hex(0x162033), ui.Hex(0x1B263B)
		fg, accent := ui.Hex(0xE2E8F0), ui.Hex(0x38BDF8)
		rebuilds := 0
		hoverFn := func(bool) {}

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).
				ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 12, Bottom: 12}).Gap(4).
				Body(func() {
					ui.Row(c.KeyStr("stickyHeader")).Size(ui.Fill, ui.Px(34)).Bg(bgHead).
						Sticky(ui.StickyTop(0)).Radius(6).
						Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
						Pad(ui.Edge{Left: 12, Right: 12, Top: 8}).Gap(16).
						Body(func() {
							titles := []string{"SERVICE", "LATENCY", "STATUS", "SHARD"}
							for col := range cfg.GridCols {
								label := titles[col%len(titles)]
								if col >= len(titles) {
									label = fmt.Sprintf("COL %d", col+1)
								}
								ui.Box(c.KeyInt(900+col)).Size(ui.Px(190), ui.Px(18)).
									Body(func() { ui.Text(c, label, text.Style{Size: 12}).Fg(accent) })
							}
						})

					for r := range cfg.GridRows {
						bg := evenBg
						if r&1 == 1 {
							bg = oddBg
						}
						row := ui.Row(c.KeyInt(r)).Size(ui.Fill, ui.Px(28)).Radius(4).
							Pad(ui.Edge{Left: 12, Right: 12, Top: 5}).Gap(16).
							Cursor(input.CursorPointer).OnHover(hoverFn).OnClick(noopClick)
						if r < len(liveColor) {
							row.RelayoutBoundary().Bg(ui.StateColor(c, liveColor[r]))
						} else {
							row.Bg(bg)
						}
						row.Body(func() {
							ui.Box(c.KeyInt(10000+r)).Size(ui.Px(190), ui.Px(18)).
								Body(func() { ui.Text(c, pool.grid[r][0], text.Style{Size: 12}).Fg(fg) })
							ui.Box(c.KeyInt(20000+r)).Size(ui.Px(190), ui.Px(18)).
								Body(func() {
									if r < len(liveMetric) {
										ui.TextState(c, liveMetric[r], text.Style{Size: 12}).Fg(accent)
									} else {
										ui.Text(c, pool.grid[r][1], text.Style{Size: 12}).Fg(ui.Hex(0x94A3B8))
									}
								})
							ui.Box(c.KeyInt(30000+r)).Size(ui.Px(190), ui.Px(18)).
								Body(func() { ui.Text(c, pool.grid[r][2], text.Style{Size: 12}).Fg(ui.Hex(0x4ADE80)) })
							for col := 3; col < cfg.GridCols; col++ {
								cIdx := (col)*100000 + r
								ui.Box(c.KeyInt(cIdx)).Size(ui.Px(190), ui.Px(18)).
									Body(func() { ui.Text(c, pool.grid[r][3], text.Style{Size: 12}).Fg(accent) })
							}
						})
					}
				})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				ts := time.Duration(i+2) * 8 * time.Millisecond
				liveMetric[i%8].Set(fmt.Sprintf("%.2f ms", 0.30+float64(i%50)*0.02))
				if i&1 == 0 {
					liveColor[i%8].Set(ui.Hex(0x1E3A5F))
				} else {
					liveColor[i%8].Set(ui.Hex(0x162033))
				}
				dy := 18.0
				if i&64 != 0 {
					dy = -18.0
				}
				tv.SendEvent(input.SurfaceEvent{
					Kind: input.PointerScroll, X: 480, Y: 360, DY: dy,
					Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
				})
				tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 480, Y: float64(80 + (i%16)*28), Timestamp: ts})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "incipit-canvas":
		units := cfg.Blocks
		themeParams := make([]scene.ParamID, units)
		paletteOpen := ui.NewState(false)
		paletteQuery := ui.NewState("jump to section")
		palSpec := motion.TransitionSpec{Duration: 180 * time.Millisecond, Bezier: motion.EaseStandard}
		var canvas *rtcanvas.Canvas
		var anchorLayer scene.LayerID
		fg := ui.Hex(0xF8FAFC)
		rebuilds := 0

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			open := paletteOpen.Get(c)
			ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
				ui.Col(c.KeyStr("chrome")).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Row(c.KeyStr("tb")).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x0F172A)).
						Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
						Body(func() {
							ui.Text(c, fmt.Sprintf("Stage 3 — %d-Block Anchor Canvas + Frosted Palette", units), text.Style{Size: 15}).Fg(fg)
							ui.Spacer(c)
							for b := range 8 {
								ui.Box(c.KeyInt(b)).Size(ui.Px(68), ui.Px(28)).Bg(ui.Hex(0x162033)).Radius(6).
									Pad(ui.Edge{Left: 10, Top: 6}).Cursor(input.CursorPointer).OnClick(noopClick).
									Body(func() { ui.Text(c, fmt.Sprintf("Tool %d", b+1), text.Style{Size: 12}).Fg(fg) })
							}
						})
					ui.Row(c.KeyStr("ws")).Size(ui.Fill, ui.Fill).Body(func() {
						ui.Col(c.KeyStr("outline")).Size(ui.Px(220), ui.Fill).Bg(ui.Hex(0x0F172A)).
							Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(6).
							Body(func() {
								for i := range 16 {
									ui.Box(c.KeyInt(100+i)).Size(ui.Fill, ui.Px(26)).Bg(ui.Hex(0x162033)).Radius(5).
										Pad(ui.Edge{Left: 8, Top: 5}).Cursor(input.CursorPointer).OnClick(noopClick).
										Body(func() { ui.Text(c, pool.outline[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
								}
							})
						ui.Box(c.KeyStr("docViewport")).Size(ui.Fill, ui.Fill).
							Anchor(func(a *ui.NodeAnchor) {
								anchorLayer = a.Layer
								if canvas == nil && a.Visible {
									canvas = rtcanvas.NewCanvas(a.Surface, a.Layer, 0)
									sc := a.Surface.Scene()
									for u := range units {
										pID, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
										themeParams[u] = pID
										y := float32(u * 72)
										canvas.AllocSubChunk(int32(u), []scene.Primitive{
											scene.RectPrimitive(a.Layer, 24, y+8, 960, 60, [4]float32{8, 8, 8, 8}, 0, pID, 0),
											scene.InlineRectPrimitive(a.Layer, 48, y+20, 460, 12, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(56, 189, 248, 220)),
										})
										canvas.AddPersistentHitRegion(hit.Region{
											NodeID: uint64(60000 + u),
											Bounds: geom.RectF{X: 24, Y: float64(y + 8), W: 960, H: 60},
											Flags:  hit.FlagHoverable | hit.FlagFocusable,
										})
									}
									a.OnUnmount = func() {
										sc := a.Surface.Scene()
										for u := range units {
											if themeParams[u] != 0 {
												sc.Params().Free(themeParams[u])
												themeParams[u] = 0
											}
										}
										if canvas != nil {
											canvas.Free()
											canvas = nil
										}
									}
								} else if canvas != nil {
									canvas.SetLayer(a.Layer, 0, 1)
								}
							}).
							DrawOver(func(p *paint.Painter, _ geom.RectF) {
								p.RoundedRect(geom.RectF{X: 48, Y: 48, W: 360, H: 22}, [4]float32{3, 3, 3, 3}, paint.RGBA(0.22, 0.56, 0.96, 0.25))
								p.FillRect(geom.RectF{X: 48, Y: 48, W: 2, H: 22}, paint.Hex(0x38BDF8))
							})
					})
				})

				ui.Presence(c, "cmdPalette", open, palSpec, func(c *ui.Ctx, st ui.PresenceState) {
					ui.Portal(c, ui.PortalOpts{ZOrder: 100}).Size(ui.Px(520), ui.Px(260)).
						Pos(float32(w/2-260), 110).TranslateY(ui.Lerp(c, -16, 0, st.Progress)).Opacity(st.Progress).
						Bg(ui.RGBA(0.1, 0.14, 0.24, 0.65)).Radius(14).
						Blur(ui.Blur{Radius: 16, Backdrop: true}).
						Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 24, OffsetY: 10}).
						Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.22)}).
						Pad(ui.Edge{Left: 18, Top: 16, Right: 18, Bottom: 16}).Gap(10).
						Body(func() {
							ui.TextState(c, paletteQuery, text.Style{Size: 15}).Fg(fg)
							for r := range 4 {
								ui.Row(c.KeyInt(900+r)).Size(ui.Fill, ui.Px(34)).Bg(ui.RGBA(1, 1, 1, 0.08)).Radius(6).
									Pad(ui.Edge{Left: 10, Top: 8}).
									Body(func() { ui.Text(c, fmt.Sprintf("Command Result %d", r+1), text.Style{Size: 12}).Fg(fg) })
							}
						})
				})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				sc := tv.Harness.Surface.Scene()
				t := float32(i&63) / 63.0
				sc.Layers().SetTransform(anchorLayer, scene.TranslateTransform(0, -float32(i%480)*1.5))
				col := [4]float32{0.92 - 0.80*t, 0.94 - 0.78*t, 0.98 - 0.74*t, 1}
				params := sc.Params()
				for u := range units {
					params.Set(themeParams[u], scene.ParamEntry{Color: col})
				}
				tv.Harness.Surface.MarkDirty(input.DirtyParam)
				if i%30 == 0 {
					paletteOpen.Set(!paletteOpen.Peek())
				} else if paletteOpen.Peek() && i%3 == 0 {
					paletteQuery.Set(fmt.Sprintf("search frame %d", i))
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	default:
		return nil, fmt.Errorf("unknown headless scenario %q", name)
	}
}

type stage3IMEClient struct {
	units    []uint16
	selStart int
	selEnd   int
	marked   input.TextRange
	hasMark  bool
}

func newStage3IMEClient(initial string) *stage3IMEClient {
	c := &stage3IMEClient{}
	c.reset(initial)
	return c
}

func (c *stage3IMEClient) reset(s string) {
	c.units = append([]uint16(nil), utf16.Encode([]rune(s))...)
	c.selStart = len(c.units)
	c.selEnd = len(c.units)
	c.hasMark = false
	c.marked = input.TextRange{}
}

func (c *stage3IMEClient) String() string  { return string(utf16.Decode(c.units)) }
func (c *stage3IMEClient) clamp(i int) int { return max(0, min(i, len(c.units))) }
func (c *stage3IMEClient) UnmarkText()     { c.hasMark = false; c.marked = input.TextRange{} }
func (c *stage3IMEClient) Selection() input.TextSelection {
	return input.TextSelection{Range: input.TextRange{Start: c.selStart, End: c.selEnd}}
}
func (c *stage3IMEClient) MarkedRange() (input.TextRange, bool) { return c.marked, c.hasMark }
func (c *stage3IMEClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	r.Start, r.End = c.clamp(min(r.Start, r.End)), c.clamp(max(r.Start, r.End))
	return string(utf16.Decode(c.units[r.Start:r.End])), r
}
func (c *stage3IMEClient) ReplaceText(r *input.TextRange, s string) {
	rep := input.TextRange{Start: c.selStart, End: c.selEnd}
	if r != nil {
		rep = *r
	} else if c.hasMark {
		rep = c.marked
	}
	rep.Start, rep.End = c.clamp(min(rep.Start, rep.End)), c.clamp(max(rep.Start, rep.End))
	ins := utf16.Encode([]rune(s))
	next := make([]uint16, 0, len(c.units)-(rep.End-rep.Start)+len(ins))
	next = append(next, c.units[:rep.Start]...)
	next = append(next, ins...)
	next = append(next, c.units[rep.End:]...)
	c.units = next
	caret := rep.Start + len(ins)
	c.selStart, c.selEnd = caret, caret
	c.hasMark = false
	c.marked = input.TextRange{}
}
func (c *stage3IMEClient) SetMarkedText(r *input.TextRange, s string, sel input.TextRange) {
	rep := input.TextRange{Start: c.selStart, End: c.selEnd}
	if r != nil {
		rep = *r
	} else if c.hasMark {
		rep = c.marked
	}
	rep.Start, rep.End = c.clamp(min(rep.Start, rep.End)), c.clamp(max(rep.Start, rep.End))
	ins := utf16.Encode([]rune(s))
	next := make([]uint16, 0, len(c.units)-(rep.End-rep.Start)+len(ins))
	next = append(next, c.units[:rep.Start]...)
	next = append(next, ins...)
	next = append(next, c.units[rep.End:]...)
	c.units = next
	if len(ins) > 0 {
		c.hasMark = true
		c.marked = input.TextRange{Start: rep.Start, End: rep.Start + len(ins)}
	} else {
		c.hasMark = false
		c.marked = input.TextRange{}
	}
	c.selStart = c.clamp(rep.Start + sel.Start)
	c.selEnd = c.clamp(rep.Start + sel.End)
}
func (c *stage3IMEClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	idx := c.clamp(r.Start)
	return geom.RectF{X: float64(idx%80) * 8, Y: 12, W: 2, H: 18}, input.TextRange{Start: idx, End: idx}, true
}
func (c *stage3IMEClient) IndexForPoint(x, _ float64) (int, bool) { return c.clamp(int(x / 8)), true }
