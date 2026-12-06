package main

import (
	"fmt"
	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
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

type stage35Meta struct {
	id, label, desc string
}

var stage35Scenarios = []stage35Meta{
	{"long-doc-edit", "Long Doc Edit", "Wrapped 64+ KiB CJK/English paragraph with mid-doc IME typing"},
	{"long-doc-1m", "Long Doc 1 MiB", "Wrapped 1 MiB CJK/English document cold open + mid-doc IME edit"},
	{"theme-morph", "Theme Morph", "360ms live Light/Dark/Sepia color transition across rich spans"},
	{"desk-page-zoom", "Desk <-> Page Zoom", "Continuous scaled ClipSquircle document morph over Desk grid"},
	{"progressive-glass-scroll", "Progressive Glass", "Scrollable rich prose beneath progressive DirY backdrop pills"},
	{"math-formula-canvas", "Math Formulas", "Cubic/Quadratic Bezier integrals & summations via Fill/StrokePath"},
	{"cjk-atlas-scroll", "CJK Atlas Scroll", "High-diversity U+4E00..U+9FFF multi-weight/size glyph scrolling"},
	{"canvas-glass-pan", "Canvas Glass Pan", "2,400 interactive cards panning beneath floating BackdropBlur HUD"},
	{"scroll-choreography", "Scroll Choreography", "200 cards driving scroll-linked collapsing glass header & progress"},
	{"idle", "Idle Wakeup Guard", "Settled passive window verifying 0.00 wakeups/s"},
}

func lookupMeta(id string) stage35Meta {
	for _, m := range stage35Scenarios {
		if m.id == id {
			return m
		}
	}
	return stage35Scenarios[0]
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

func runLiveWindow(cfg stage35Config) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Scenario))
	if mode == "" || mode == "all" {
		mode = "long-doc-edit"
	}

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

	seed := longDocSeed(cfg.DocKB * 1024)
	longDocState := ui.NewState(seed)
	longDocIME := newStage35IMEClient(seed)
	longBaseUnits := len(longDocIME.units)
	longScroll := ui.NewScrollState()

	themeTarget := ui.NewState(float32(0))
	zoomTarget := ui.NewState(true)
	progScroll := ui.NewScrollState()
	formulaScroll := ui.NewScrollState()
	cjkScroll := ui.NewScrollState()
	panX := ui.NewState(float32(-120))
	panY := ui.NewState(float32(-90))
	choreoScroll := ui.NewScrollState()
	choreoFrac := ui.NewState(float32(0))
	oneMSeed := longDocSeed(1024 * 1024)
	oneMDocState := ui.NewState(oneMSeed)
	oneMDocIME := newStage35IMEClient(oneMSeed)
	oneMBaseUnits := len(oneMDocIME.units)
	oneMScroll := ui.NewScrollState()

	paras := make([]string, cfg.Paragraphs)
	spans := make([]string, cfg.Paragraphs)
	for i := range paras {
		paras[i], spans[i] = richParagraphAndSpans(i)
	}
	cjkParas := make([]string, cfg.Paragraphs)
	for i := range cjkParas {
		cjkParas[i] = cjkParagraph(i)
	}
	var pb paint.PathBuilder
	type formulaGeom struct {
		fills   []paint.PathCmd
		strokes []paint.PathCmd
	}
	variants := make([]formulaGeom, 5)
	for v := range variants {
		variants[v].fills, variants[v].strokes = buildFormulaPaths(&pb, v)
	}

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
		go func() {
			tk := time.NewTicker(cfg.Tick)
			defer tk.Stop()
			step := 0
			for {
				select {
				case <-ch:
					return
				case <-tk.C:
					step++
					switch activeTab.Peek() {
					case "long-doc-edit":
						if step%2 == 0 {
							longDocIME.ReplaceText(nil, "汉字")
						} else {
							longDocIME.ReplaceText(nil, "ok ")
						}
						if len(longDocIME.units) > longBaseUnits+300 {
							longDocIME.resetMid(seed)
						}
						longDocState.Set(longDocIME.String())
					case "long-doc-1m":
						if step%2 == 0 {
							oneMDocIME.ReplaceText(nil, "汉字")
						} else {
							oneMDocIME.ReplaceText(nil, "ok ")
						}
						if len(oneMDocIME.units) > oneMBaseUnits+300 {
							oneMDocIME.resetMid(oneMSeed)
						}
						oneMDocState.Set(oneMDocIME.String())
					case "canvas-glass-pan":
						phase := float32(step % 120)
						if phase >= 60 {
							phase = 120 - phase
						}
						panX.Set(-60 - phase*6)
						panY.Set(-40 - phase*4)
					case "theme-morph":
						if step%45 == 0 {
							if themeTarget.Peek() == 0 {
								themeTarget.Set(1)
							} else {
								themeTarget.Set(0)
							}
						}
					case "desk-page-zoom":
						if step%28 == 0 {
							zoomTarget.Set(!zoomTarget.Peek())
						}
					}
				}
			}
		}()
	}

	var view *ui.View
	etch.App.SetName("Etch Stage 3.5 — Incipit Workbench")
	etch.App.OnReady(func() {
		bgApp := ui.Hex(0x0A0F1C)
		bgRail := ui.Hex(0x0F172A)
		bgCard := ui.Hex(0x162033)
		bgElevated := ui.Hex(0x1B263B)
		bdHairline := ui.Hex(0x243249)
		accentBlue := ui.Hex(0x38BDF8)
		accentIndigo := ui.Hex(0x2563EB)
		fg := ui.Hex(0xF8FAFC)
		muted := ui.Hex(0x94A3B8)

		view = ui.NewView(rt, func(c *ui.Ctx) {
			cur := activeTab.Get(c)
			driving := autoDrive.Get(c)
			ovMode := overlayState.Get(c)
			meta := lookupMeta(cur)

			ui.Row(c).Size(ui.Fill, ui.Fill).Bg(bgApp).Body(func() {
				// Left Navigation Rail
				ui.Col(c.KeyStr("navRail")).Size(ui.Px(228), ui.Fill).Bg(bgRail).
					Border(ui.Border{Sides: [4]float32{0, 1, 0, 0}, Color: bdHairline}).
					Pad(ui.Edge{Left: 14, Right: 14, Top: 16, Bottom: 14}).Gap(12).
					Body(func() {
						ui.Col(c.KeyStr("brand")).Size(ui.Fill, ui.Hug).Gap(6).Body(func() {
							ui.Row(c.KeyStr("brandTitle")).Size(ui.Fill, ui.Hug).Gap(8).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
								ui.Box(c.KeyStr("brandDot")).Size(ui.Px(10), ui.Px(10)).Radius(5).Bg(ui.Hex(0xA855F7))
								ui.Text(c, "Incipit Stage 3.5", text.Style{Size: 16}).Fg(fg)
							})
							ui.Box(c.KeyStr("cfgPill")).Size(ui.Fill, ui.Hug).Bg(bgCard).Radius(8).
								Border(ui.Border{Width: 1, Color: bdHairline}).
								Pad(ui.Edge{Left: 9, Right: 9, Top: 6, Bottom: 6}).
								Body(func() {
									ui.Text(c, fmt.Sprintf("doc=%dK paras=%d eq=%d", cfg.DocKB, cfg.Paragraphs, cfg.Formulas), text.Style{Size: 10}).Fg(muted)
								})
						})

						ui.Col(c.KeyStr("navList")).Size(ui.Fill, ui.Hug).Gap(4).Body(func() {
							ui.Text(c, "INCIPIT STRESSORS", text.Style{Size: 10}).Fg(muted)
							for _, item := range stage35Scenarios {
								it := item
								active := cur == it.id
								rowBg := ui.RGBA(0, 0, 0, 0)
								rowBd := ui.Border{}
								txtFg := ui.Hex(0xCBD5E1)
								if active {
									rowBg = accentIndigo
									rowBd = ui.Border{Width: 1, Color: ui.Hex(0x60A5FA)}
									txtFg = fg
								}
								ui.Row(c.KeyStr("nav_"+it.id)).Size(ui.Fill, ui.Px(29)).Bg(rowBg).Radius(7).
									Border(rowBd).Pad(ui.Edge{Left: 10, Right: 8, Top: 6}).Gap(8).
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

						ui.Spacer(c)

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

				// Main Content Column
				ui.Col(c.KeyStr("mainCol")).Size(ui.Fill, ui.Fill).Body(func() {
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
							if cur == "theme-morph" {
								ui.Box(c.KeyStr("btnToggleTheme")).Size(ui.Hug, ui.Px(30)).Bg(accentIndigo).Radius(7).
									Pad(ui.Edge{Left: 12, Right: 12, Top: 7}).Cursor(input.CursorPointer).
									OnClick(func(*ui.InputEvent) {
										if themeTarget.Peek() == 0 {
											themeTarget.Set(1)
										} else {
											themeTarget.Set(0)
										}
									}).
									Body(func() { ui.Text(c, "Morph Theme", text.Style{Size: 12}).Fg(fg) })
							} else if cur == "desk-page-zoom" {
								ui.Box(c.KeyStr("btnToggleZoom")).Size(ui.Hug, ui.Px(30)).Bg(accentIndigo).Radius(7).
									Pad(ui.Edge{Left: 12, Right: 12, Top: 7}).Cursor(input.CursorPointer).
									OnClick(func(*ui.InputEvent) { zoomTarget.Set(!zoomTarget.Peek()) }).
									Body(func() { ui.Text(c, "Toggle Desk / Page", text.Style{Size: 12}).Fg(fg) })
							}
						})

					ui.Box(c.KeyStr("stage")).Size(ui.Fill, ui.Fill).Body(func() {
						switch cur {
						case "long-doc-edit":
							ui.Col(c.KeyStr("longScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
								ScrollState(longScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
								Pad(ui.Edge{Left: 32, Right: 32, Top: 22, Bottom: 22}).
								Body(func() {
									ui.Box(c.KeyStr("longEditor")).Size(ui.Px(780), ui.Hug).RelayoutBoundary().
										Bg(bgCard).Radius(12).Border(ui.Border{Width: 1, Color: bdHairline}).
										Pad(ui.Edge{Left: 28, Right: 28, Top: 24, Bottom: 24}).
										Focusable().TextInput(longDocIME, input.TextPurposeNormal).
										Body(func() { ui.TextState(c, longDocState, text.Style{Size: 15, LineHeight: 1.46}).Fg(fg) })
								})

						case "theme-morph":
							t := ui.Transition(c, themeTarget.Get(c), motion.TransitionSpec{Duration: 360 * time.Millisecond, Bezier: motion.EaseInOut})
							mBg := ui.Mix(c, ui.Hex(0xF8FAFC), ui.Hex(0x0B1120), t)
							mPaper := ui.Mix(c, ui.Hex(0xFFFFFF), bgCard, t)
							mBd := ui.Mix(c, ui.Hex(0xE2E8F0), bdHairline, t)
							mInk := ui.Mix(c, ui.Hex(0x0F172A), fg, t)
							mAcc := ui.Mix(c, ui.Hex(0x2563EB), accentBlue, t)
							ui.Col(c.KeyStr("tmWrap")).Size(ui.Fill, ui.Fill).Bg(mBg).
								Pad(ui.Edge{Left: 28, Right: 28, Top: 20, Bottom: 20}).Gap(12).
								Body(func() {
									ui.Col(c.KeyStr("tmPaper")).Size(ui.Fill, ui.Fill).Bg(mPaper).Radius(14).
										Border(ui.Border{Width: 1, Color: mBd}).
										Pad(ui.Edge{Left: 28, Right: 28, Top: 22, Bottom: 22}).Gap(10).
										Body(func() {
											ui.Text(c, "Click 'Morph Theme' to animate 24 rich spans over 360ms", text.Style{Size: 14, Weight: 700}).Fg(mAcc)
											for i := range min(20, len(paras)) {
												ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
													TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(mInk)
											}
										})
								})

						case "desk-page-zoom":
							in := zoomTarget.Get(c)
							target := float32(0)
							if in {
								target = 1
							}
							t := ui.Transition(c, target, motion.TransitionSpec{Duration: 320 * time.Millisecond, Bezier: motion.EaseInOut})
							sc := ui.Lerp(c, 0.38, 1.0, t)
							dx := ui.Lerp(c, -220, 0, t)
							dy := ui.Lerp(c, -100, 0, t)
							deskOp := ui.Lerp(c, 1.0, 0.35, t)
							ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
								ui.Wrap(c.KeyStr("desk")).Size(ui.Fill, ui.Fill).Opacity(deskOp).Isolate(ui.BlendNormal).
									Pad(ui.Edge{Left: 24, Right: 24, Top: 24, Bottom: 24}).Gap(14).
									Body(func() {
										for i := range cfg.Pages {
											ui.Col(c.KeyInt(i)).Size(ui.Px(220), ui.Px(160)).Bg(bgCard).Radius(12).CornerStyle(ui.CornerContinuous).Clip(ui.ClipRounded).
												Border(ui.Border{Width: 1, Color: bdHairline}).Pad(ui.Edge{Left: 14, Right: 14, Top: 12, Bottom: 12}).Gap(6).
												Body(func() {
													ui.Text(c, fmt.Sprintf("Notebook %02d", i+1), text.Style{Size: 13, Weight: 600}).Fg(fg)
													ui.Text(c, paras[i%len(paras)], text.Style{Size: 11, LineHeight: 1.40}).Fg(muted).
														TextOpts(ui.TextOpts{MaxLines: 4, Truncate: ui.TruncateEnd})
												})
										}
									})
								ui.Col(c.KeyStr("activePage")).Size(ui.Px(760), ui.Px(620)).Pos(130, 50).
									TransformOrigin(0.5, 0.5).Translate(dx, dy).Scale(sc).
									Bg(bgElevated).Radius(18).CornerStyle(ui.CornerContinuous).Clip(ui.ClipRounded).
									Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 28, OffsetY: 14}).
									Border(ui.Border{Width: 1, Color: accentBlue}).
									Pad(ui.Edge{Left: 32, Right: 32, Top: 26}).Gap(12).
									Body(func() {
										ui.Text(c, "Desk <-> Page Morphing Zoom", text.Style{Size: 19, Weight: 700}).Fg(fg)
										for i := range min(10, len(paras)) {
											ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
												TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
										}
									})
							})

						case "progressive-glass-scroll":
							ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
								ui.Col(c.KeyStr("progScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
									ScrollState(progScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
									Pad(ui.Edge{Left: 120, Right: 120, Top: 84, Bottom: 90}).Gap(12).
									Body(func() {
										for i := range paras {
											ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Hug).Bg(bgCard).Radius(10).
												Border(ui.Border{Width: 1, Color: bdHairline}).Pad(ui.Edge{Left: 16, Right: 16, Top: 12, Bottom: 12}).
												Body(func() {
													ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
														TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
												})
										}
									})
								ui.Row(c.KeyStr("topPill")).Size(ui.Px(620), ui.Px(52)).Pos(200, 14).
									Bg(ui.RGBA(0.06, 0.09, 0.16, 0.62)).Radius(24).CornerStyle(ui.CornerContinuous).
									Blur(ui.Blur{Radius: 14, Backdrop: true, Progressive: true, DirY: 1, StartFrac: 0.1}).
									Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
									Pad(ui.Edge{Left: 20, Right: 20, Top: 15}).
									Body(func() {
										ui.Text(c, "Scroll below to stress progressive BackdropBlur pill + bottom dock", text.Style{Size: 13}).Fg(fg)
									})
								ui.Row(c.KeyStr("botDock")).Size(ui.Px(420), ui.Px(48)).Pos(300, 670).
									Bg(ui.RGBA(0.07, 0.11, 0.2, 0.65)).Radius(22).CornerStyle(ui.CornerContinuous).
									Blur(ui.Blur{Radius: 12, Backdrop: true, Progressive: true, DirY: -1, StartFrac: 0.15}).
									Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
									Pad(ui.Edge{Left: 20, Right: 20, Top: 14}).
									Body(func() { ui.Text(c, "Floating Dock · Highlight · Format · Share", text.Style{Size: 12}).Fg(fg) })
							})

						case "math-formula-canvas":
							pathCol, strokeCol := paint.Hex(0x38BDF8), paint.Hex(0xE2E8F0)
							ui.Col(c.KeyStr("formulaScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
								ScrollState(formulaScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
								Pad(ui.Edge{Left: 90, Right: 90, Top: 16, Bottom: 16}).Gap(12).
								Body(func() {
									for i := range cfg.Formulas {
										g := variants[i%len(variants)]
										ui.Row(c.KeyInt(i)).Size(ui.Fill, ui.Px(88)).Bg(bgCard).Radius(12).
											Border(ui.Border{Width: 1, Color: bdHairline}).
											Pad(ui.Edge{Left: 18, Right: 18, Top: 12}).
											Draw(func(p *paint.Painter, _ geom.RectF) {
												p.PushTranslate(400, 8)
												p.FillPath(g.fills, paint.FillNonZero, pathCol)
												p.StrokePath(g.strokes, 2.0, strokeCol)
												p.PopTransform()
											}).
											Body(func() {
												ui.Col(c.KeyInt(1000+i)).Size(ui.Px(360), ui.Fill).Gap(4).Body(func() {
													ui.Text(c, fmt.Sprintf("Equation (%d): Variational Energy Integral", i+1), text.Style{Size: 13, Weight: 600}).Fg(fg)
													ui.Text(c, "Cubic + quadratic Bezier glyph paths", text.Style{Size: 11}).Fg(muted)
												})
											})
									}
								})

						case "cjk-atlas-scroll":
							sizes := [4]float32{13, 15, 18, 21}
							weights := [4]int{400, 500, 600, 700}
							ui.Col(c.KeyStr("cjkScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
								ScrollState(cjkScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
								Pad(ui.Edge{Left: 60, Right: 60, Top: 16, Bottom: 16}).Gap(10).
								Body(func() {
									for i := range cjkParas {
										st := text.Style{Size: sizes[i%4], Weight: weights[(i/2)%4], Italic: i%5 == 0, LineHeight: 1.45}
										ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Hug).Bg(bgCard).Radius(8).
											Border(ui.Border{Width: 1, Color: bdHairline}).Pad(ui.Edge{Left: 16, Right: 16, Top: 12, Bottom: 12}).
											Body(func() { ui.Text(c, cjkParas[i], st).Fg(fg) })
									}
								})

						case "long-doc-1m":
							ui.Col(c.KeyStr("longScroll1M")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
								ScrollState(oneMScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
								Pad(ui.Edge{Left: 32, Right: 32, Top: 22, Bottom: 22}).
								Body(func() {
									ui.Box(c.KeyStr("longEditor1M")).Size(ui.Px(780), ui.Hug).RelayoutBoundary().
										Bg(bgCard).Radius(12).Border(ui.Border{Width: 1, Color: bdHairline}).
										Pad(ui.Edge{Left: 28, Right: 28, Top: 24, Bottom: 24}).
										Focusable().TextInput(oneMDocIME, input.TextPurposeNormal).
										Body(func() { ui.TextState(c, oneMDocState, text.Style{Size: 15, LineHeight: 1.46}).Fg(fg) })
								})

						case "canvas-glass-pan":
							px := ui.StateFloat(c, panX)
							py := ui.StateFloat(c, panY)
							noop := func(*ui.InputEvent) {}
							ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgApp).Clip(ui.ClipRect).Body(func() {
								ui.Col(c.KeyStr("panCanvas")).Size(ui.Px(60*194), ui.Px(40*110)).
									Translate(px, py).Gap(14).
									Body(func() {
										for r := range 40 {
											ui.Row(c.KeyInt(10000+r)).Size(ui.Fill, ui.Px(96)).Gap(14).Body(func() {
												for col := range 60 {
													idx := r*60 + col
													ui.Col(c.KeyInt(idx)).Size(ui.Px(180), ui.Px(96)).
														Bg(bgCard).Radius(10).Border(ui.Border{Width: 1, Color: bdHairline}).
														Pad(ui.Edge{Left: 12, Right: 12, Top: 10, Bottom: 10}).Gap(4).
														Cursor(input.CursorPointer).OnClick(noop).
														Body(func() {
															ui.Text(c, fmt.Sprintf("Node #%04d", idx+1), text.Style{Size: 12, Weight: 600}).Fg(fg)
															ui.Text(c, "Spatial grid + GPU pan node", text.Style{Size: 10}).Fg(muted)
														})
												}
											})
										}
									})
								ui.Row(c.KeyStr("canvasHud")).Size(ui.Px(540), ui.Px(48)).Pos(220, 14).
									Bg(ui.RGBA(0.06, 0.09, 0.16, 0.62)).Radius(22).CornerStyle(ui.CornerContinuous).
									Blur(ui.Blur{Radius: 14, Backdrop: true, Progressive: true, DirY: 1, StartFrac: 0.1}).
									Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
									Pad(ui.Edge{Left: 18, Right: 18, Top: 14}).
									Body(func() {
										ui.Text(c, "Stage 3.5 — 2,400 Card Infinite Canvas + Glass HUD", text.Style{Size: 13}).Fg(fg)
									})
							})

						case "scroll-choreography":
							ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
								ui.Col(c.KeyStr("choreoScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
									ScrollState(choreoScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
									Pad(ui.Edge{Left: 120, Right: 120, Top: 92, Bottom: 80}).Gap(12).
									Body(func() {
										for i := range paras {
											ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Hug).
												Bg(ui.Mix(c, bgCard, bgElevated, ui.F(float32(i%5)*0.2))).
												Radius(10).Border(ui.Border{Width: 1, Color: bdHairline}).
												Pad(ui.Edge{Left: 16, Right: 16, Top: 12, Bottom: 12}).
												Body(func() {
													ui.Text(c, paras[i], text.Style{Size: 13, LineHeight: 1.42}).
														TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
												})
										}
									})
								frac := choreoFrac.Get(c)
								badgeCol := ui.Mix(c, accentBlue, ui.Hex(0xA855F7), ui.F(frac))
								ui.Col(c.KeyStr("choreoHeader")).Size(ui.Px(740), ui.Px(70-22*frac)).Pos(140, 14).
									Opacity(ui.F(1 - 0.18*frac)).
									Bg(ui.RGBA(0.06, 0.09, 0.16, 0.65)).Radius(18).CornerStyle(ui.CornerContinuous).
									Blur(ui.Blur{Radius: 14, Backdrop: true}).
									Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
									Pad(ui.Edge{Left: 18, Right: 18, Top: 10, Bottom: 8}).Gap(6).
									Body(func() {
										ui.Text(c, "Scroll Choreography Header", text.Style{Size: 13, Weight: 600}).Fg(fg)
										ui.Box(c.KeyStr("progressTrack")).Size(ui.Px(700), ui.Px(4)).Bg(ui.RGBA(1, 1, 1, 0.12)).Radius(2).Body(func() {
											ui.Box(c.KeyStr("progressFill")).Size(ui.Px(100+600*frac), ui.Px(4)).Bg(badgeCol).Radius(2)
										})
									})
							})

						default: // idle
							ui.Col(c).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 28, Top: 28}).Gap(8).Body(func() {
								ui.Text(c, "Stage 3.5 Idle Mode — Settled (0 idle wakeups/s)", text.Style{Size: 16}).Fg(fg)
								ui.Text(c, "Zero timers, zero motion tracks, waiting passively for OS events.", text.Style{Size: 13}).Fg(muted)
							})
						}
					})
				})
			})
		}, ui.ViewOptions{})

		_ = etch.NewWindow(etch.WindowOptions{
			Title:   "Etch Stage 3.5 — Incipit Workbench",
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
