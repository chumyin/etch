package main

import (
	"fmt"
	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"log"
	"strings"
	"sync"
	"time"
)

type scenarioMeta struct {
	id    string
	label string
	desc  string
}

var (
	coreWindowScenarios = []scenarioMeta{
		{"hover", "Hover Matrix", "Per-card StateColor leaf hover without root rebuilds"},
		{"field", "Motion Field", "Synchronized Tween field + Presence slide drawer"},
		{"typing", "IME & Caret", "RelayoutBoundary text editor with live ASCII + CJK IME"},
		{"list", "Sticky Row List", "Clamped scrollable row list with RelayoutBoundary tick"},
		{"glass", "Frosted Glass", "BackdropBlur panels with floating Portal overlay"},
		{"page", "Retained Canvas", "Anchor Canvas persistent chunks + DrawOver caret"},
	}
	complexWindowScenarios = []scenarioMeta{
		{"studio-workspace", "Studio Workspace", "Sticky 3-pane IDE shell with IME editor + inspector probes"},
		{"morph-gallery", "Morph Gallery", "Grid card-to-Portal hero transition + BackdropBlur scrim"},
		{"animated-list", "Animated List", "Keyed rows on SpringSnappy with live shuffle & filter"},
		{"live-data-grid", "Live Data Grid", "Sticky multi-column service telemetry grid + live cells"},
		{"incipit-canvas", "Incipit Canvas", "Anchor block canvas + outline rail + frosted palette"},
	}
)

func scenarioInfo(id string) scenarioMeta {
	for _, m := range coreWindowScenarios {
		if m.id == id {
			return m
		}
	}
	for _, m := range complexWindowScenarios {
		if m.id == id {
			return m
		}
	}
	if id == "idle" {
		return scenarioMeta{"idle", "Idle Wakeup Guard", "Passive window with zero timers, zero motion, 0.00 wakeups/s"}
	}
	return scenarioMeta{id, id, "Interactive Stage 3 workload"}
}

func normalizeWindowScenario(arg string) string {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "", "all", "complex":
		return "studio-workspace"
	case "core":
		return "hover"
	case "list3000", "list3000-edit", "list3000-scroll", "list-edit", "list-scroll":
		return "list"
	default:
		return strings.ToLower(strings.TrimSpace(arg))
	}
}

func overlayLabel(m probe.OverlayMode) string {
	switch m {
	case probe.OverlayDamage:
		return "damage"
	case probe.OverlayClipTiers:
		return "clips"
	case probe.OverlayRebuildHotspots:
		return "rebuilds"
	case probe.OverlayAll:
		return "all"
	default:
		return "off"
	}
}

func nextOverlay(m probe.OverlayMode) probe.OverlayMode {
	switch m {
	case probe.OverlayOff:
		return probe.OverlayDamage
	case probe.OverlayDamage:
		return probe.OverlayClipTiers
	case probe.OverlayClipTiers:
		return probe.OverlayRebuildHotspots
	case probe.OverlayRebuildHotspots:
		return probe.OverlayAll
	default:
		return probe.OverlayOff
	}
}

func runLiveWindow(cfg stage3Config) {
	mode := normalizeWindowScenario(cfg.Scenario)
	pool := makeLabelPool(cfg)

	rec := probe.NewRecorder(true)
	rec.SetOverlay(cfg.Overlay)
	rt := engine.NewRuntime(engine.RuntimeOptions{Probe: rec})

	var probeSrv *ctl.Server
	if cfg.ProbeAddr != "" {
		var err error
		probeSrv, err = ctl.Listen(cfg.ProbeAddr, rec, ctl.Hooks{
			Info: func() ctl.RuntimeInfo {
				return ctl.RuntimeInfo{Backend: rt.Backend, Surfaces: rt.Surfaces()}
			},
			SnapshotMemory: func(includeGoMemStats bool) probe.MemSample {
				return rt.SnapshotMemory(includeGoMemStats)
			},
		})
		if err != nil {
			log.Fatalf("probe ctl listen %q: %v", cfg.ProbeAddr, err)
		}
	}

	activeTab := ui.NewState(mode)
	autoDrive := ui.NewState(cfg.AutoDrive && mode != "idle")
	overlayState := ui.NewState(cfg.Overlay)

	hoverScroll := ui.NewScrollState()
	insScroll := ui.NewScrollState()
	morphScroll := ui.NewScrollState()
	hoverCards := make([]*ui.State[ui.Color], cfg.Cards)
	for i := range hoverCards {
		hoverCards[i] = ui.NewState(ui.Hex(0x162033))
	}
	typingText := ui.NewState("Etch Stage 3 Workbench — Type ASCII or CJK IME, or toggle Auto-Drive")
	imeClient := newStage3IMEClient(typingText.Peek())
	drawerOpen := ui.NewState(true)

	listScroll := ui.NewScrollState()
	listRow0Text := ui.NewState("Live Row 0000 — tick 0 (RelayoutBoundary)")

	studioText := ui.NewState("package main\n// Etch Studio Workspace — isolated typing & inspector diagnostics")
	studioIME := newStage3IMEClient(studioText.Peek())
	sidebarScroll := ui.NewScrollState()
	studioBadges := make([]*ui.State[ui.Color], cfg.Badges)
	for i := range studioBadges {
		studioBadges[i] = ui.NewState(ui.Hex(0x162033))
	}

	morphSel := ui.NewState(-1)
	listOrderGen := ui.NewState(0)
	listFilter := ui.NewState(false)
	animListScroll := ui.NewScrollState()

	gridScroll := ui.NewScrollState()
	var gridLiveMetric [8]*ui.State[string]
	var gridLiveColor [8]*ui.State[ui.Color]
	for i := range gridLiveMetric {
		gridLiveMetric[i] = ui.NewState("0.42 ms")
		gridLiveColor[i] = ui.NewState(ui.Hex(0x162033))
	}

	paletteOpen := ui.NewState(false)
	paletteQuery := ui.NewState("jump to symbol or section...")

	var coreCanvas *canvas.Canvas
	coreParams := make([]scene.ParamID, cfg.Blocks)
	var incipitCanvas *canvas.Canvas
	incipitParams := make([]scene.ParamID, cfg.Blocks)

	// Managed Auto-Drive ticker: zero goroutines/timers created when disabled.
	var (
		drvMu   sync.Mutex
		drvStop chan struct{}
	)
	stopDriver := func() {
		drvMu.Lock()
		if drvStop != nil {
			close(drvStop)
			drvStop = nil
		}
		drvMu.Unlock()
	}
	syncDriver := func(enable bool) {
		drvMu.Lock()
		defer drvMu.Unlock()
		if !enable {
			if drvStop != nil {
				close(drvStop)
				drvStop = nil
			}
			return
		}
		if drvStop != nil {
			return
		}
		ch := make(chan struct{})
		drvStop = ch
		interval := cfg.Tick
		go func() {
			tk := time.NewTicker(interval)
			defer tk.Stop()
			step := 0
			for {
				select {
				case <-ch:
					return
				case <-tk.C:
					step++
					switch activeTab.Peek() {
					case "hover":
						prev := (step - 1) % cfg.Cards
						curIdx := step % cfg.Cards
						hoverCards[prev].Set(ui.Hex(0x162033))
						hoverCards[curIdx].Set(ui.Hex(0x2563EB))
					case "typing":
						typingText.Set(fmt.Sprintf("Live typing frame %d — 中文 / 日本語 / ASCII", step))
					case "list":
						if step&1 == 0 {
							listRow0Text.Set(fmt.Sprintf("Live Row 0000 — tick %d (even)", step))
						} else {
							listRow0Text.Set(fmt.Sprintf("Live Row 0000 — tick %d (odd)", step))
						}
					case "studio-workspace":
						studioText.Set(fmt.Sprintf("package main // frame %d token=%s", step, []string{"func ", "日本語 ", "alpha ", "中文 "}[step%4]))
						bIdx := step % len(studioBadges)
						prevB := (step + len(studioBadges) - 1) % len(studioBadges)
						studioBadges[prevB].Set(ui.Hex(0x162033))
						studioBadges[bIdx].Set(ui.Hex(0x1E3A5F))
					case "morph-gallery":
						if step%36 == 0 {
							morphSel.Set((step / 36) % cfg.Cards)
						} else if step%36 == 18 {
							morphSel.Set(-1)
						}
					case "animated-list":
						if step%40 == 0 {
							listOrderGen.Set(listOrderGen.Peek() + 1)
						} else if step%40 == 20 {
							listFilter.Set(!listFilter.Peek())
						}
					case "live-data-grid":
						mIdx := step % len(gridLiveMetric)
						gridLiveMetric[mIdx].Set(fmt.Sprintf("%.2f ms", 0.30+float64(step%50)*0.02))
						if step&1 == 0 {
							gridLiveColor[mIdx].Set(ui.Hex(0x1E3A5F))
						} else {
							gridLiveColor[mIdx].Set(ui.Hex(0x162033))
						}
					case "incipit-canvas":
						if step%45 == 0 {
							paletteOpen.Set(!paletteOpen.Peek())
						} else if paletteOpen.Peek() && step%4 == 0 {
							paletteQuery.Set(fmt.Sprintf("search frame %d", step))
						}
					}
				}
			}
		}()
	}

	var view *ui.View
	etch.App.SetName("Etch Stage 3")
	etch.App.OnReady(func() {
		bgApp := ui.Hex(0x0A0F1C)
		bgRail := ui.Hex(0x0F172A)
		bgCard := ui.Hex(0x162033)
		bgElevated := ui.Hex(0x1B263B)
		bdHairline := ui.Hex(0x243249)
		accentBlue := ui.Hex(0x38BDF8)
		accentIndigo := ui.Hex(0x2563EB)
		accentGreen := ui.Hex(0x10B981)
		fg := ui.Hex(0xF8FAFC)
		muted := ui.Hex(0x94A3B8)

		view = ui.NewView(rt, func(c *ui.Ctx) {
			cur := activeTab.Get(c)
			driving := autoDrive.Get(c)
			ovMode := overlayState.Get(c)
			meta := scenarioInfo(cur)

			ui.Row(c).Size(ui.Fill, ui.Fill).Bg(bgApp).Body(func() {
				// ---------------------------------------------------------
				// Left Navigation Rail
				// ---------------------------------------------------------
				ui.Col(c.KeyStr("navRail")).Size(ui.Px(228), ui.Fill).Bg(bgRail).
					Border(ui.Border{Sides: [4]float32{0, 1, 0, 0}, Color: bdHairline}).
					Pad(ui.Edge{Left: 14, Right: 14, Top: 16, Bottom: 14}).Gap(12).
					Body(func() {
						// App Brand & Config Summary Pill
						ui.Col(c.KeyStr("brand")).Size(ui.Fill, ui.Hug).Gap(6).Body(func() {
							ui.Row(c.KeyStr("brandTitle")).Size(ui.Fill, ui.Hug).Gap(8).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
								ui.Box(c.KeyStr("brandDot")).Size(ui.Px(10), ui.Px(10)).Radius(5).Bg(accentBlue)
								ui.Text(c, "Etch Stage 3", text.Style{Size: 16}).Fg(fg)
							})
							ui.Box(c.KeyStr("cfgPill")).Size(ui.Fill, ui.Hug).Bg(bgCard).Radius(8).
								Border(ui.Border{Width: 1, Color: bdHairline}).
								Pad(ui.Edge{Left: 9, Right: 9, Top: 6, Bottom: 6}).
								Body(func() {
									ui.Text(c, fmt.Sprintf("r=%d c=%d g=%dx%d b=%d", cfg.Rows, cfg.Cards, cfg.GridRows, cfg.GridCols, cfg.Blocks), text.Style{Size: 10}).Fg(muted)
								})
						})

						// Scenario Sections
						navGroup := func(title string, items []scenarioMeta) {
							ui.Col(c.KeyStr("grp_"+title)).Size(ui.Fill, ui.Hug).Gap(3).Body(func() {
								ui.Text(c, title, text.Style{Size: 10}).Fg(muted)
								for _, item := range items {
									it := item
									active := cur == it.id
									rowBg := ui.RGBA(0, 0, 0, 0)
									rowBorder := ui.Border{}
									txtFg := ui.Hex(0xCBD5E1)
									if active {
										rowBg = accentIndigo
										rowBorder = ui.Border{Width: 1, Color: ui.Hex(0x60A5FA)}
										txtFg = fg
									}
									ui.Row(c.KeyStr("nav_"+it.id)).Size(ui.Fill, ui.Px(28)).Bg(rowBg).Radius(7).
										Border(rowBorder).Pad(ui.Edge{Left: 10, Right: 8, Top: 6}).Gap(8).
										Cursor(input.CursorPointer).
										OnClick(func(*ui.InputEvent) {
											activeTab.Set(it.id)
											if it.id == "idle" && autoDrive.Peek() {
												autoDrive.Set(false)
												syncDriver(false)
											}
										}).
										Body(func() {
											if active {
												ui.Box(c.KeyStr("ind_"+it.id)).Size(ui.Px(4), ui.Px(14)).Radius(2).Bg(accentBlue)
											}
											ui.Text(c, it.label, text.Style{Size: 12}).Fg(txtFg)
										})
								}
							})
						}

						navGroup("CORE SCENARIOS", coreWindowScenarios)
						navGroup("COMPLEX APP", complexWindowScenarios)
						navGroup("SYSTEM", []scenarioMeta{scenarioInfo("idle")})

						ui.Spacer(c)

						// Rail Footer Controls: Auto-Drive + Overlay Toggle
						ui.Col(c.KeyStr("railFooter")).Size(ui.Fill, ui.Hug).Gap(6).Body(func() {
							drvBg := bgCard
							drvTxt := "Auto-Drive: OFF"
							if driving {
								drvBg = ui.Hex(0x065F46)
								drvTxt = "Auto-Drive: ON"
							}
							ui.Box(c.KeyStr("btnAutoDrive")).Size(ui.Fill, ui.Px(30)).Bg(drvBg).Radius(7).
								Border(ui.Border{Width: 1, Color: bdHairline}).
								Pad(ui.Edge{Left: 10, Top: 7}).Cursor(input.CursorPointer).
								OnClick(func(*ui.InputEvent) {
									next := !autoDrive.Peek()
									if next && activeTab.Peek() == "idle" {
										next = false
									}
									autoDrive.Set(next)
									syncDriver(next)
								}).
								Body(func() { ui.Text(c, drvTxt, text.Style{Size: 11}).Fg(fg) })

							ui.Box(c.KeyStr("btnOverlay")).Size(ui.Fill, ui.Px(30)).Bg(bgCard).Radius(7).
								Border(ui.Border{Width: 1, Color: bdHairline}).
								Pad(ui.Edge{Left: 10, Top: 7}).Cursor(input.CursorPointer).
								OnClick(func(*ui.InputEvent) {
									next := nextOverlay(overlayState.Peek())
									overlayState.Set(next)
									rec.SetOverlay(next)
								}).
								Body(func() { ui.Text(c, "Overlay: "+overlayLabel(ovMode), text.Style{Size: 11}).Fg(muted) })
						})
					})

				// ---------------------------------------------------------
				// Main Content Column (Header Bar + Active Stage)
				// ---------------------------------------------------------
				ui.Col(c.KeyStr("mainCol")).Size(ui.Fill, ui.Fill).Body(func() {
					// Top Contextual Header Bar
					ui.Row(c.KeyStr("topBar")).Size(ui.Fill, ui.Px(54)).Bg(bgRail).
						Border(ui.Border{Sides: [4]float32{0, 0, 1, 0}, Color: bdHairline}).
						Pad(ui.Edge{Left: 20, Right: 20, Top: 9, Bottom: 9}).Gap(12).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							ui.Col(c.KeyStr("titleStack")).Size(ui.Hug, ui.Hug).Gap(2).Body(func() {
								ui.Text(c, meta.label, text.Style{Size: 15}).Fg(fg)
								ui.Text(c, meta.desc, text.Style{Size: 11}).Fg(muted)
							})
							ui.Spacer(c)

							actionBtn := func(key, label string, accent bool, onClick func(*ui.InputEvent)) {
								btnBg := bgElevated
								if accent {
									btnBg = accentIndigo
								}
								ui.Box(c.KeyStr(key)).Size(ui.Hug, ui.Px(30)).Bg(btnBg).Radius(7).
									Border(ui.Border{Width: 1, Color: bdHairline}).
									Pad(ui.Edge{Left: 12, Right: 12, Top: 7}).Cursor(input.CursorPointer).
									OnClick(onClick).
									Body(func() { ui.Text(c, label, text.Style{Size: 12}).Fg(fg) })
							}

							switch cur {
							case "field":
								actionBtn("btnDrawer", "Toggle Drawer", true, func(*ui.InputEvent) {
									drawerOpen.Set(!drawerOpen.Peek())
								})
							case "morph-gallery":
								actionBtn("btnMorph", "Morph Hero Card", true, func(*ui.InputEvent) {
									if morphSel.Peek() >= 0 {
										morphSel.Set(-1)
									} else {
										morphSel.Set(0)
									}
								})
							case "animated-list":
								actionBtn("btnShuffle", "Shuffle Order", true, func(*ui.InputEvent) {
									listOrderGen.Set(listOrderGen.Peek() + 1)
								})
								actionBtn("btnFilter", "Filter /3", false, func(*ui.InputEvent) {
									listFilter.Set(!listFilter.Peek())
								})
							case "incipit-canvas":
								actionBtn("btnPalette", "Command Palette", true, func(*ui.InputEvent) {
									paletteOpen.Set(!paletteOpen.Peek())
								})
							}
						})

					// Active Stage Area
					ui.Box(c.KeyStr("stage")).Size(ui.Fill, ui.Fill).Body(func() {
						switch cur {
						case "hover":
							ui.Col(c.KeyStr("hoverScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
								ScrollState(hoverScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
								Pad(ui.Edge{Left: 20, Right: 20, Top: 20, Bottom: 20}).
								Body(func() {
									ui.Wrap(c).Size(ui.Fill, ui.Hug).Gap(10).Body(func() {
										for i := range hoverCards {
											st := hoverCards[i]
											ui.Box(c.KeyInt(i)).Size(ui.Px(116), ui.Px(70)).
												Bg(ui.StateColor(c, st)).Radius(10).CornerStyle(ui.CornerContinuous).
												Border(ui.Border{Width: 1, Color: bdHairline}).
												Pad(ui.Edge{Left: 12, Top: 10}).Cursor(input.CursorPointer).
												OnHover(func(entered bool) {
													if entered {
														st.Set(accentIndigo)
													} else {
														st.Set(bgCard)
													}
												}).
												OnClick(noopClick).
												Body(func() { ui.Text(c, pool.cards[i], text.Style{Size: 12}).Fg(fg) })
										}
									})
								})

						case "field":
							spec := motion.TweenSpec{Duration: 700 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseInOut}
							showCards := min(cfg.Cards, 60)
							ui.ZStack(c).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 20, Top: 20, Right: 20, Bottom: 20}).Body(func() {
								for i := range showCards {
									tw := ui.Tween(c.KeyInt(i), 0, 26, spec)
									ui.Box(c.KeyInt(i)).Size(ui.Px(92), ui.Px(64)).
										Pos(float32((i%9)*106), float32((i/9)*86)).Translate(tw, ui.Const(0)).
										Bg(bgCard).Radius(10).Border(ui.Border{Width: 1, Color: accentBlue}).
										Pad(ui.Edge{Left: 10, Top: 10}).
										Body(func() { ui.Text(c, pool.cards[i], text.Style{Size: 12}).Fg(fg) })
								}
								ui.Presence(c, drawerOpen.Get(c), motion.TransitionSpec{Duration: 220 * time.Millisecond}, func(c *ui.Ctx, st ui.PresenceState) {
									ui.Col(c.KeyStr("drawerBody")).Size(ui.Px(260), ui.Fill).Pos(720, 0).Opacity(st.Progress).
										Bg(bgRail).Radius(12).Border(ui.Border{Width: 1, Color: bdHairline}).
										Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 20, OffsetY: 8}).
										Pad(ui.Edge{Left: 18, Top: 18}).Gap(8).
										Body(func() {
											ui.Text(c, "Presence Inspector", text.Style{Size: 14}).Fg(fg)
											ui.Text(c, fmt.Sprintf("Active synchronized tiles: %d", showCards), text.Style{Size: 12}).Fg(muted)
										})
								})
							})

						case "typing":
							ui.Col(c.KeyStr("typingWrap")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 28, Top: 24, Right: 28, Bottom: 24}).Gap(12).Body(func() {
								ui.Text(c, "Click editor below to type directly with OS IME composition:", text.Style{Size: 12}).Fg(muted)
								ui.Box(c.KeyStr("imeEditor")).Size(ui.Fill, ui.Px(300)).RelayoutBoundary().
									Bg(bgCard).Radius(10).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
									Pad(ui.Edge{Left: 18, Top: 18, Right: 18, Bottom: 18}).
									Focusable().TextInput(imeClient, input.TextPurposeNormal).
									Body(func() { ui.TextState(c, typingText, text.Style{Size: 16}).Fg(fg) })
							})

						case "list":
							ui.Col(c.KeyStr("liveList")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
								ScrollState(listScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
								Pad(ui.Edge{Left: 20, Right: 20, Top: 16, Bottom: 16}).Gap(4).
								Body(func() {
									ui.Row(c.KeyInt(0)).Size(ui.Fill, ui.Px(30)).RelayoutBoundary().Bg(bgElevated).Radius(6).
										Border(ui.Border{Width: 1, Color: accentBlue}).
										Pad(ui.Edge{Left: 12, Top: 7}).Cursor(input.CursorPointer).OnClick(noopClick).
										Body(func() { ui.TextState(c, listRow0Text, text.Style{Size: 12}).Fg(accentBlue) })
									for i := 1; i < cfg.Rows; i++ {
										bg := bgCard
										if i&1 == 1 {
											bg = bgElevated
										}
										ui.Row(c.KeyInt(i)).Size(ui.Fill, ui.Px(28)).Bg(bg).Radius(5).
											Pad(ui.Edge{Left: 12, Top: 6}).Cursor(input.CursorPointer).OnClick(noopClick).
											Body(func() { ui.Text(c, pool.list[i], text.Style{Size: 12}).Fg(fg) })
									}
								})

						case "glass":
							palette := [4]ui.Color{ui.Hex(0xEC4899), ui.Hex(0x3B82F6), ui.Hex(0x10B981), ui.Hex(0xF59E0B)}
							ui.ZStack(c).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 20, Top: 20, Right: 20, Bottom: 20}).Body(func() {
								for i := range 20 {
									ui.Box(c.KeyInt(i)).Size(ui.Px(170), ui.Px(124)).
										Pos(float32((i%5)*196+20), float32((i/5)*144+16)).
										Bg(palette[i%4]).Radius(16).CornerStyle(ui.CornerContinuous).
										Pad(ui.Edge{Left: 14, Top: 14}).
										Body(func() { ui.Text(c, pool.cards[i], text.Style{Size: 13}).Fg(fg) })
								}
								ui.Col(c.KeyStr("glassPane")).Size(ui.Px(460), ui.Px(260)).Pos(240, 180).
									Bg(ui.RGBA(0.08, 0.12, 0.22, 0.54)).Radius(18).CornerStyle(ui.CornerContinuous).
									Blur(ui.Blur{Radius: 18, Backdrop: true}).
									Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.42), Blur: 28, OffsetY: 12}).
									Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.24)}).
									Pad(ui.Edge{Left: 24, Top: 24}).Gap(8).
									Body(func() {
										ui.Text(c, "Frosted Glass Overlay", text.Style{Size: 18}).Fg(fg)
										ui.Text(c, "Real-time GPU BackdropBlur + squircle clip + soft shadow", text.Style{Size: 13}).Fg(ui.Hex(0xCBD5E1))
									})
							})

						case "page":
							ui.Box(c.KeyStr("pageCanvas")).Size(ui.Fill, ui.Fill).
								Anchor(func(a *ui.NodeAnchor) {
									if coreCanvas == nil && a.Visible && a.Layer != 0 {
										sc := a.Surface.Scene()
										cv := canvas.NewCanvas(a.Surface, a.Layer, 0)
										for u := range cfg.Blocks {
											pID, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.09, 0.13, 0.22, 1}})
											coreParams[u] = pID
											y := float32(u * 68)
											cv.AllocSubChunk(int32(u), []scene.Primitive{
												scene.RectPrimitive(a.Layer, 24, y+20, 880, 54, [4]float32{8, 8, 8, 8}, 0, pID, 0),
												scene.InlineRectPrimitive(a.Layer, 44, y+38, 360, 10, [4]float32{3, 3, 3, 3}, 0, scene.PackRGBA8(56, 189, 248, 220)),
											})
										}
										coreCanvas = cv
										a.OnUnmount = func() {
											sc := a.Surface.Scene()
											for u := range coreParams {
												if coreParams[u] != 0 {
													sc.Params().Free(coreParams[u])
													coreParams[u] = 0
												}
											}
											if coreCanvas != nil {
												coreCanvas.Free()
												coreCanvas = nil
											}
										}
									} else if coreCanvas != nil && a.Layer != 0 {
										coreCanvas.SetLayer(a.Layer, 0, 1)
									}
								}).
								DrawOver(func(p *paint.Painter, _ geom.RectF) {
									p.FillRect(geom.RectF{X: 44, Y: 28, W: 2, H: 24}, paint.Hex(0x38BDF8))
								})

						case "studio-workspace":
							pulseSpec := motion.TweenSpec{Duration: 900 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseInOut}
							sections := (cfg.Rows + 99) / 100
							ui.Row(c.KeyStr("ws")).Size(ui.Fill, ui.Fill).Body(func() {
								ui.Col(c.KeyStr("sb")).Size(ui.Px(252), ui.Fill).Bg(bgRail).Clip(ui.ClipRect).
									Border(ui.Border{Sides: [4]float32{0, 1, 0, 0}, Color: bdHairline}).
									ScrollState(sidebarScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
									Pad(ui.Edge{Left: 8, Right: 8, Top: 10, Bottom: 10}).Gap(2).
									Body(func() {
										for sec := range sections {
											ui.Col(c.KeyInt(5000+sec)).Size(ui.Fill, ui.Hug).Gap(2).Body(func() {
												ui.Box(c.KeyInt(6000+sec)).Size(ui.Fill, ui.Px(22)).Bg(bgApp).Radius(4).
													Sticky(ui.StickyTop(0)).Pad(ui.Edge{Left: 8, Top: 4}).
													Body(func() { ui.Text(c, fmt.Sprintf("PACKAGE %02d", sec), text.Style{Size: 10}).Fg(accentBlue) })
												end := min(cfg.Rows, (sec+1)*100)
												for i := sec * 100; i < end; i++ {
													rowBg := bgCard
													if i&1 == 1 {
														rowBg = bgElevated
													}
													ui.Row(c.KeyInt(i)).Size(ui.Fill, ui.Px(24)).Bg(rowBg).Radius(4).
														Pad(ui.Edge{Left: 8, Top: 5}).Gap(6).Cursor(input.CursorPointer).OnClick(noopClick).
														Body(func() {
															dotCol := accentGreen
															if i%3 == 0 {
																dotCol = accentBlue
															}
															ui.Box(c.KeyInt(20000+i)).Size(ui.Px(6), ui.Px(6)).Radius(3).Bg(dotCol)
															ui.Text(c, pool.sidebar[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1))
														})
												}
											})
										}
									})
								ui.Col(c.KeyStr("edWrap")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 18, Top: 16, Right: 18, Bottom: 16}).Gap(10).
									Body(func() {
										ui.Row(c.KeyStr("edHead")).Size(ui.Fill, ui.Hug).Gap(8).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
											pulse := ui.Tween(c, 0.35, 1.0, pulseSpec)
											ui.Box(c.KeyStr("dot")).Size(ui.Px(9), ui.Px(9)).Radius(5).Opacity(pulse).Bg(accentGreen)
											ui.Text(c, "main.go — RelayoutBoundary Live Editor", text.Style{Size: 13}).Fg(muted)
										})
										ui.Box(c.KeyStr("edBox")).Size(ui.Fill, ui.Fill).RelayoutBoundary().
											Bg(bgCard).Radius(10).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
											Pad(ui.Edge{Left: 18, Top: 16, Right: 18, Bottom: 16}).
											Focusable().TextInput(studioIME, input.TextPurposeNormal).
											Body(func() { ui.TextState(c, studioText, text.Style{Size: 15}).Fg(fg) })
									})
								ui.Col(c.KeyStr("ins")).Size(ui.Px(230), ui.Fill).Bg(bgRail).Clip(ui.ClipRect).
									Border(ui.Border{Sides: [4]float32{0, 0, 0, 1}, Color: bdHairline}).
									ScrollState(insScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
									Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(8).
									Body(func() {
										ui.Text(c, fmt.Sprintf("Inspector (%d)", len(studioBadges)), text.Style{Size: 12}).Fg(muted)
										for i := range studioBadges {
											st := studioBadges[i]
											ui.Box(c.KeyInt(7000+i)).Size(ui.Fill, ui.Px(44)).Bg(ui.StateColor(c, st)).Radius(7).
												Border(ui.Border{Width: 1, Color: bdHairline}).Pad(ui.Edge{Left: 10, Top: 8}).
												Cursor(input.CursorPointer).
												OnHover(func(entered bool) {
													if entered {
														st.Set(accentIndigo)
													} else {
														st.Set(bgCard)
													}
												}).
												Body(func() { ui.Text(c, fmt.Sprintf("Metric Probe #%02d", i+1), text.Style{Size: 12}).Fg(fg) })
										}
									})
							})

						case "morph-gallery":
							sel := morphSel.Get(c)
							heroT := float32(0)
							if sel >= 0 {
								heroT = 1
							}
							master := ui.Transition(c, heroT, motion.TransitionSpec{Duration: 260 * time.Millisecond, Bezier: motion.EaseInOut})
							cols, _, cardW := balancedGridDims(cfg.Cards, max(cfg.Width-260, 640))
							ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
								ui.Col(c.KeyStr("galScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
									ScrollState(morphScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
									Scale(ui.Lerp(c, 1.0, 0.94, master)).Opacity(ui.Lerp(c, 1.0, 0.55, master)).
									Pad(ui.Edge{Left: 20, Top: 20, Right: 20, Bottom: 20}).
									Body(func() {
										ui.Wrap(c).Size(ui.Fill, ui.Hug).Gap(12).Body(func() {
											for idx := range cfg.Cards {
												cIdx := idx
												ui.Box(c.KeyInt(idx)).Size(ui.Px(min(cardW, 152)), ui.Px(104)).
													Bg(bgCard).Radius(12).CornerStyle(ui.CornerContinuous).Border(ui.Border{Width: 1, Color: bdHairline}).
													Pad(ui.Edge{Left: 12, Top: 12}).Cursor(input.CursorPointer).
													OnClick(func(*ui.InputEvent) { morphSel.Set(cIdx) }).
													Body(func() { ui.Text(c, pool.morph[idx], text.Style{Size: 13}).Fg(fg) })
											}
										})
									})
								ui.Presence(c, sel >= 0, motion.TransitionSpec{Duration: 240 * time.Millisecond, Bezier: motion.EaseOutCubic}, func(c *ui.Ctx, st ui.PresenceState) {
									idx := max(sel, 0) % cfg.Cards
									srcX := float32(idx%cols)*156 + 260
									srcY := float32(idx/cols)*116 + 80
									ui.Portal(c, ui.PortalOpts{ZOrder: 120}).Size(ui.Fill, ui.Fill).Body(func() {
										ui.Box(c.KeyStr("scrim")).Size(ui.Fill, ui.Fill).Opacity(st.Progress).
											Bg(ui.RGBA(0.03, 0.05, 0.1, 0.55)).Blur(ui.Blur{Radius: 14, Backdrop: true}).
											OnClick(func(*ui.InputEvent) { morphSel.Set(-1) })
										ui.Col(c.KeyStr("sheet")).Size(ui.Px(580), ui.Px(440)).Pos(350, 160).
											Translate(ui.Lerp(c, srcX-350, 0, st.Progress), ui.Lerp(c, srcY-160, 0, st.Progress)).
											Scale(ui.Lerp(c, 0.35, 1.0, st.Progress)).Opacity(st.Progress).
											Bg(bgCard).Radius(18).CornerStyle(ui.CornerContinuous).
											Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 28, OffsetY: 14}).
											Border(ui.Border{Width: 1, Color: accentBlue}).
											Pad(ui.Edge{Left: 26, Top: 26}).Gap(10).
											OnClick(func(*ui.InputEvent) { morphSel.Set(-1) }).
											Body(func() {
												ui.Text(c, pool.morph[idx], text.Style{Size: 22}).Fg(fg)
												ui.Text(c, "Click anywhere to dismiss · BackdropBlur + Presence + Portal", text.Style{Size: 13}).Fg(muted)
											})
									})
								})
							})

						case "animated-list":
							gen := listOrderGen.Get(c)
							cut := listFilter.Get(c)
							ui.Box(c.KeyStr("animList")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
								ScrollState(animListScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
								Pad(ui.Edge{Left: 20, Right: 20, Top: 16}).
								Body(func() {
									slot := 0
									for idx := range cfg.ListItems {
										id := idx
										if gen&1 == 1 {
											id = (idx*7 + gen*13) % cfg.ListItems
										}
										if cut && id%3 != 0 {
											continue
										}
										ySpring := ui.Spring(c.KeyInt(id), float32(slot*38), ui.SpringSnappy)
										slot++
										bg := bgCard
										if id&1 == 1 {
											bg = bgElevated
										}
										ui.Row(c.KeyInt(id)).Size(ui.Px(float32(max(cfg.Width-290, 480))), ui.Px(32)).
											Pos(0, 0).TranslateY(ySpring).Bg(bg).Radius(7).
											Border(ui.Border{Width: 1, Color: bdHairline}).
											Pad(ui.Edge{Left: 14, Top: 7}).Gap(10).
											Body(func() {
												ui.Box(c.KeyInt(40000+id)).Size(ui.Px(8), ui.Px(8)).Radius(4).Bg(accentBlue)
												ui.Text(c, pool.tasks[id], text.Style{Size: 12}).Fg(fg)
											})
									}
								})

						case "live-data-grid":
							ui.Col(c.KeyStr("gridScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
								ScrollState(gridScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
								Pad(ui.Edge{Left: 20, Right: 20, Top: 14, Bottom: 14}).Gap(4).
								Body(func() {
									ui.Row(c.KeyStr("stickyHeader")).Size(ui.Fill, ui.Px(34)).Bg(bgRail).
										Sticky(ui.StickyTop(0)).Radius(7).Border(ui.Border{Width: 1, Color: bdHairline}).
										Pad(ui.Edge{Left: 14, Top: 8}).Gap(16).
										Body(func() {
											titles := []string{"SERVICE", "LATENCY", "STATUS", "SHARD"}
											for col := range cfg.GridCols {
												lbl := titles[col%len(titles)]
												if col >= len(titles) {
													lbl = fmt.Sprintf("COL %d", col+1)
												}
												ui.Box(c.KeyInt(800+col)).Size(ui.Px(165), ui.Px(18)).
													Body(func() { ui.Text(c, lbl, text.Style{Size: 11}).Fg(accentBlue) })
											}
										})
									for r := range cfg.GridRows {
										bg := bgCard
										if r&1 == 1 {
											bg = bgElevated
										}
										row := ui.Row(c.KeyInt(r)).Size(ui.Fill, ui.Px(28)).Radius(5).
											Pad(ui.Edge{Left: 14, Top: 6}).Gap(16).Cursor(input.CursorPointer).OnClick(noopClick)
										if r < len(gridLiveColor) {
											row.RelayoutBoundary().Bg(ui.StateColor(c, gridLiveColor[r]))
										} else {
											row.Bg(bg)
										}
										row.Body(func() {
											ui.Box(c.KeyInt(10000+r)).Size(ui.Px(165), ui.Px(18)).
												Body(func() { ui.Text(c, pool.grid[r][0], text.Style{Size: 12}).Fg(fg) })
											ui.Box(c.KeyInt(20000+r)).Size(ui.Px(165), ui.Px(18)).
												Body(func() {
													if r < len(gridLiveMetric) {
														ui.TextState(c, gridLiveMetric[r], text.Style{Size: 12}).Fg(accentBlue)
													} else {
														ui.Text(c, pool.grid[r][1], text.Style{Size: 12}).Fg(muted)
													}
												})
											ui.Box(c.KeyInt(30000+r)).Size(ui.Px(165), ui.Px(18)).
												Body(func() { ui.Text(c, pool.grid[r][2], text.Style{Size: 12}).Fg(accentGreen) })
											for col := 3; col < cfg.GridCols; col++ {
												ui.Box(c.KeyInt(col*100000+r)).Size(ui.Px(165), ui.Px(18)).
													Body(func() { ui.Text(c, pool.grid[r][3], text.Style{Size: 12}).Fg(muted) })
											}
										})
									}
								})

						case "incipit-canvas":
							open := paletteOpen.Get(c)
							ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
								ui.Box(c.KeyStr("docVp")).Size(ui.Fill, ui.Fill).
									Anchor(func(a *ui.NodeAnchor) {
										if incipitCanvas == nil && a.Visible && a.Layer != 0 {
											cv := canvas.NewCanvas(a.Surface, a.Layer, 0)
											sc := a.Surface.Scene()
											for u := range cfg.Blocks {
												pID, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.09, 0.13, 0.22, 1}})
												incipitParams[u] = pID
												y := float32(u * 70)
												cv.AllocSubChunk(int32(u), []scene.Primitive{
													scene.RectPrimitive(a.Layer, 24, y+18, 920, 56, [4]float32{8, 8, 8, 8}, 0, pID, 0),
													scene.InlineRectPrimitive(a.Layer, 48, y+34, 420, 10, [4]float32{3, 3, 3, 3}, 0, scene.PackRGBA8(56, 189, 248, 220)),
												})
												cv.AddPersistentHitRegion(hit.Region{
													NodeID: uint64(60000 + u),
													Bounds: geom.RectF{X: 24, Y: float64(y + 18), W: 920, H: 56},
													Flags:  hit.FlagHoverable | hit.FlagFocusable,
												})
											}
											incipitCanvas = cv
											a.OnUnmount = func() {
												sc := a.Surface.Scene()
												for u := range incipitParams {
													if incipitParams[u] != 0 {
														sc.Params().Free(incipitParams[u])
														incipitParams[u] = 0
													}
												}
												if incipitCanvas != nil {
													incipitCanvas.Free()
													incipitCanvas = nil
												}
											}
										} else if incipitCanvas != nil && a.Layer != 0 {
											incipitCanvas.SetLayer(a.Layer, 0, 1)
										}
									}).
									DrawOver(func(p *paint.Painter, _ geom.RectF) {
										p.RoundedRect(geom.RectF{X: 48, Y: 36, W: 360, H: 22}, [4]float32{3, 3, 3, 3}, paint.RGBA(0.22, 0.56, 0.96, 0.25))
										p.FillRect(geom.RectF{X: 48, Y: 36, W: 2, H: 22}, paint.Hex(0x38BDF8))
									})
								ui.Presence(c, open, motion.TransitionSpec{Duration: 180 * time.Millisecond}, func(c *ui.Ctx, st ui.PresenceState) {
									ui.Portal(c, ui.PortalOpts{ZOrder: 100}).Size(ui.Px(500), ui.Px(240)).
										Pos(360, 110).TranslateY(ui.Lerp(c, -16, 0, st.Progress)).Opacity(st.Progress).
										Bg(ui.RGBA(0.08, 0.12, 0.22, 0.68)).Radius(14).CornerStyle(ui.CornerContinuous).
										Blur(ui.Blur{Radius: 16, Backdrop: true}).
										Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 24, OffsetY: 10}).
										Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.22)}).
										Pad(ui.Edge{Left: 18, Top: 16, Right: 18}).Gap(8).
										Body(func() {
											ui.TextState(c, paletteQuery, text.Style{Size: 14}).Fg(fg)
											for r := range 4 {
												ui.Row(c.KeyInt(900+r)).Size(ui.Fill, ui.Px(34)).Bg(ui.RGBA(1, 1, 1, 0.08)).Radius(6).
													Pad(ui.Edge{Left: 10, Top: 8}).
													Body(func() { ui.Text(c, fmt.Sprintf("Command Result %d", r+1), text.Style{Size: 12}).Fg(fg) })
											}
										})
								})
							})

						default: // idle
							ui.Col(c).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 28, Top: 28}).Gap(8).Body(func() {
								ui.Text(c, "Stage 3 Idle Mode — Settled (0 idle wakeups/s)", text.Style{Size: 16}).Fg(fg)
								ui.Text(c, "Zero timers, zero motion tracks, waiting passively for OS events.", text.Style{Size: 13}).Fg(muted)
							})
						}
					})
				})
			})
		}, ui.ViewOptions{})

		_ = etch.NewWindow(etch.WindowOptions{
			Title:   "Etch Stage 3 Workbench",
			Width:   cfg.Width,
			Height:  cfg.Height,
			Content: view.Content(),
		})

		if cfg.AutoDrive && mode != "idle" {
			syncDriver(true)
		}

		if cfg.IdleCheck > 0 {
			go func() {
				time.Sleep(500 * time.Millisecond)
				w0 := rec.Wakeups()
				f0 := rec.Frames()
				c0 := processCPUTime()
				time.Sleep(cfg.IdleCheck)
				w1 := rec.Wakeups()
				f1 := rec.Frames()
				c1 := processCPUTime()
				sum := rec.Summary()
				mem := rt.SnapshotMemory(true)
				physMB := float64(processFootprintBytes()) / (1024 * 1024)
				heapMB := float64(mem.HeapAlloc) / (1024 * 1024)
				secs := cfg.IdleCheck.Seconds()
				cpuPct := 0.0
				if c1 >= c0 {
					cpuPct = float64(c1-c0) * 100.0 / float64(cfg.IdleCheck)
				}
				fmt.Printf("idle_check=%.2fs wake_delta=%d (%.2f/s) frames_delta=%d cpu=%.2f%% phys_mb=%.1f heap_mb=%.1f p50=%v p95=%v\n",
					secs, w1-w0, float64(w1-w0)/secs, f1-f0, cpuPct, physMB, heapMB, sum.TotalP50, sum.TotalP95)
				if cfg.AutoQuit {
					etch.App.Quit()
				}
			}()
		}
	})

	etch.App.OnQuit(func() {
		stopDriver()
		if view != nil {
			view.Detach()
		}
		rt.Close()
		if probeSrv != nil {
			_ = probeSrv.Close()
		}
	})

	if err := etch.App.Run(); err != nil {
		log.Fatalf("etch App.Run: %v", err)
	}
}
