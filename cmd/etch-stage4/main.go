package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func init() { runtime.LockOSThread() }

func main() {
	windowMode := flag.Bool("window", false, "open a live OS window running Stage 4 Studio via etch + ui")
	scenario := flag.String("scenario", "all", "scenario: all|studio-workspace|morph-gallery|animated-list|live-data-grid|incipit-canvas|idle")
	backend := flag.String("backend", "", "backend preference (software, metal, vulkan, d3d11); default tests all available backends")
	frames := flag.Int("frames", 180, "measured frames per scenario in headless mode")
	warmup := flag.Int("warmup", 20, "warmup frames before resetting probe telemetry")
	width := flag.Int("width", 1280, "viewport width in DIPs")
	height := flag.Int("height", 800, "viewport height in DIPs")
	scale := flag.Float64("scale", 2.0, "device scale factor in headless mode")
	overlayStr := flag.String("overlay", "off", "probe overlay mode (off, damage, clips, rebuilds, all)")
	probeAddr := flag.String("probe-addr", os.Getenv("ETCH_PROBE_ADDR"), "optional local probe control endpoint")
	idleCheck := flag.Duration("idle-check", 0, "in -window mode, sample wakeups/s, CPU%%, and phys_footprint over this duration")
	autoQuit := flag.Bool("auto-quit", false, "in -window mode with -idle-check, quit automatically after printing report")
	flag.Parse()

	ov := probe.ParseOverlayMode(*overlayStr)
	if *windowMode {
		runLiveWindow(*scenario, *width, *height, ov, *probeAddr, *idleCheck, *autoQuit)
		return
	}
	if err := runHeadless(*scenario, *backend, *warmup, *frames, *width, *height, *scale, ov); err != nil {
		fmt.Fprintf(os.Stderr, "etch-stage4: %v\n", err)
		os.Exit(1)
	}
}

func runHeadless(scenarioArg, backendPref string, warmup, frames, w, h int, scale float64, ov probe.OverlayMode) error {
	if frames <= 0 {
		frames = 60
	}
	if warmup < 0 {
		warmup = 0
	}
	backends := engine.AvailableBackends()
	if backendPref != "" {
		backends = []string{strings.ToLower(strings.TrimSpace(backendPref))}
	}

	var scenarios []string
	switch strings.ToLower(strings.TrimSpace(scenarioArg)) {
	case "", "all":
		scenarios = []string{"studio-workspace", "morph-gallery", "animated-list", "live-data-grid", "incipit-canvas"}
	default:
		scenarios = []string{strings.ToLower(strings.TrimSpace(scenarioArg))}
	}

	fmt.Printf("%-9s %-17s %6s %9s %9s %9s %9s %7s %6s %9s %4s %8s %7s\n",
		"BACKEND", "SCENARIO", "CHUNKS", "P50", "P95", "P99", "MAX", "<=120Hz", "CPU%", "ALLOC/F", "GC", "REBUILDS", "PHYS_MB")

	recBuf := make([]probe.FrameRecord, 0, 256)
	totals := make([]time.Duration, 0, 256)

	for _, bk := range backends {
		for _, scName := range scenarios {
			runner, err := buildHeadlessStage4(scName, bk, w, h, scale, ov)
			if err != nil {
				return fmt.Errorf("%s/%s: %w", bk, scName, err)
			}

			for i := 0; i < warmup; i++ {
				runner.step(i)
			}
			beforeRebuilds := *runner.rebuilds
			runner.rec.Reset()
			runner.rec.SetOverlay(ov)

			var ms0, ms1 runtime.MemStats
			runtime.ReadMemStats(&ms0)
			cpu0 := processCPUTime()
			wall0 := time.Now()

			for i := 0; i < frames; i++ {
				runner.step(warmup + i)
			}

			wall := time.Since(wall0)
			cpu1 := processCPUTime()
			runtime.ReadMemStats(&ms1)

			deltaRebuilds := *runner.rebuilds - beforeRebuilds
			recBuf = runner.rec.Recent(recBuf)
			totals = totals[:0]
			under120 := 0
			const budget120Hz = 8333333 * time.Nanosecond
			for i := range recBuf {
				totals = append(totals, recBuf[i].Total)
				if recBuf[i].Total <= budget120Hz {
					under120++
				}
			}
			var p50, p95, p99, maxT time.Duration
			var hit120Pct float64
			if n := len(totals); n > 0 {
				slices.Sort(totals)
				p50 = totals[(n-1)/2]
				p95 = totals[min(max(((n*95+99)/100)-1, 0), n-1)]
				p99 = totals[min(max(((n*99+99)/100)-1, 0), n-1)]
				maxT = totals[n-1]
				hit120Pct = float64(under120) * 100.0 / float64(n)
			} else {
				sum := runner.rec.Summary()
				p50, p95, p99, maxT = sum.TotalP50, sum.TotalP95, sum.TotalMax, sum.TotalMax
			}

			cpuPct := 0.0
			if wall > 0 && cpu1 >= cpu0 {
				cpuPct = float64(cpu1-cpu0) * 100.0 / float64(wall)
			}
			allocPerFrameKB := float64(ms1.TotalAlloc-ms0.TotalAlloc) / float64(frames) / 1024.0
			gcDelta := ms1.NumGC - ms0.NumGC
			physMB := float64(processFootprintBytes()) / (1024 * 1024)

			fmt.Printf("%-9s %-17s %6d %9v %9v %9v %9v %6.1f%% %5.1f%% %7.1fKB %4d %8d %7.1f\n",
				bk, runner.name, runner.chunks, p50, p95, p99, maxT,
				hit120Pct, cpuPct, allocPerFrameKB, gcDelta, deltaRebuilds, physMB)

			runner.close()
			if (scName == "studio-workspace" || scName == "live-data-grid") && deltaRebuilds != 0 {
				return fmt.Errorf("%s/%s fairness failure: %d root rebuilds during steady loop", bk, scName, deltaRebuilds)
			}
		}
	}
	return nil
}

func runLiveWindow(initialScenario string, w, h int, ov probe.OverlayMode, probeAddr string, idleCheck time.Duration, autoQuit bool) {
	mode := strings.ToLower(strings.TrimSpace(initialScenario))
	if mode == "" || mode == "all" {
		mode = "studio-workspace"
	}

	rec := probe.NewRecorder(true)
	rec.SetOverlay(ov)
	rt := engine.NewRuntime(engine.RuntimeOptions{Probe: rec})

	var probeSrv *ctl.Server
	if probeAddr != "" {
		var err error
		probeSrv, err = ctl.Listen(probeAddr, rec, ctl.Hooks{
			Info: func() ctl.RuntimeInfo {
				return ctl.RuntimeInfo{Backend: rt.Backend, Surfaces: rt.Surfaces()}
			},
			SnapshotMemory: func(includeGoMemStats bool) probe.MemSample {
				return rt.SnapshotMemory(includeGoMemStats)
			},
		})
		if err != nil {
			log.Fatalf("probe ctl listen %q: %v", probeAddr, err)
		}
	}

	activeTab := ui.NewState(mode)
	studioText := ui.NewState("package main\n// Live Stage 4 Studio")
	studioIME := newStage4IMEClient(studioText.Peek())
	sidebarScroll := ui.NewScrollState()
	morphSel := ui.NewState(-1)
	listOrderGen := ui.NewState(0)
	listFilter := ui.NewState(false)
	listScroll := ui.NewScrollState()
	gridScroll := ui.NewScrollState()
	paletteOpen := ui.NewState(false)
	var pageCanvas *engine.Canvas
	var pageParams [24]scene.ParamID

	tabs := []string{"studio-workspace", "morph-gallery", "animated-list", "live-data-grid", "incipit-canvas", "idle"}
	var view *ui.View

	etch.App.SetName("Etch Stage 4")
	etch.App.OnReady(func() {
		view = ui.NewView(rt, func(c *ui.Ctx) {
			cur := activeTab.Get(c)
			fg := ui.Hex(0xF8FAFC)
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
				ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(50)).Bg(ui.Hex(0x111827)).
					Pad(ui.Edge{Left: 14, Right: 14, Top: 10, Bottom: 10}).Gap(6).
					Body(func() {
						ui.Text(c, "Stage 4:", text.Style{Size: 14}).Fg(fg)
						for _, tab := range tabs {
							tName := tab
							bg := ui.Hex(0x1E293B)
							if cur == tName {
								bg = ui.Hex(0x2563EB)
							}
							ui.Box(c.KeyStr("tab_"+tName)).Size(ui.Px(126), ui.Px(30)).Bg(bg).Radius(6).
								Pad(ui.Edge{Left: 8, Top: 6}).Cursor(geom.CursorPointer).
								OnClick(func(*ui.InputEvent) { activeTab.Set(tName) }).
								Body(func() { ui.Text(c, tName, text.Style{Size: 11}).Fg(fg) })
						}
						ui.Spacer(c)
						if cur == "animated-list" {
							ui.Box(c.KeyStr("btnShuffle")).Size(ui.Px(88), ui.Px(30)).Bg(ui.Hex(0x0F766E)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(geom.CursorPointer).
								OnClick(func(*ui.InputEvent) { listOrderGen.Set(listOrderGen.Peek() + 1) }).
								Body(func() { ui.Text(c, "Shuffle", text.Style{Size: 12}).Fg(fg) })
							ui.Box(c.KeyStr("btnFilter")).Size(ui.Px(88), ui.Px(30)).Bg(ui.Hex(0x0369A1)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(geom.CursorPointer).
								OnClick(func(*ui.InputEvent) { listFilter.Set(!listFilter.Peek()) }).
								Body(func() { ui.Text(c, "Filter", text.Style{Size: 12}).Fg(fg) })
						} else if cur == "incipit-canvas" {
							ui.Box(c.KeyStr("btnPal")).Size(ui.Px(104), ui.Px(30)).Bg(ui.Hex(0x0369A1)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(geom.CursorPointer).
								OnClick(func(*ui.InputEvent) { paletteOpen.Set(!paletteOpen.Peek()) }).
								Body(func() { ui.Text(c, "Palette", text.Style{Size: 12}).Fg(fg) })
						}
					})

				ui.Box(c.KeyStr("stage")).Size(ui.Fill, ui.Fill).Body(func() {
					switch cur {
					case "studio-workspace":
						ui.Row(c.KeyStr("ws")).Size(ui.Fill, ui.Fill).Body(func() {
							ui.Col(c.KeyStr("sb")).Size(ui.Px(260), ui.Fill).Bg(ui.Hex(0x111827)).Clip(ui.ClipRect).
								ScrollState(sidebarScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).Pad(ui.Edge{Left: 8, Right: 8, Top: 8}).Gap(2).
								Body(func() {
									for i := range 2000 {
										ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Px(24)).Bg(ui.Hex(0x162032)).Radius(4).
											Pad(ui.Edge{Left: 8, Top: 4}).Cursor(geom.CursorPointer).OnClick(noopClick).
											Body(func() { ui.Text(c, sidebarLabels[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
									}
								})
							ui.Box(c.KeyStr("ed")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 20, Top: 20, Right: 20, Bottom: 20}).
								Body(func() {
									ui.Box(c.KeyStr("edBox")).Size(ui.Fill, ui.Fill).RelayoutBoundary().
										Bg(ui.Hex(0x131C2E)).Radius(8).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
										Pad(ui.Edge{Left: 16, Top: 16}).Focusable().TextInput(studioIME, geom.TextPurposeNormal).
										Body(func() { ui.TextState(c, studioText, text.Style{Size: 15}).Fg(fg) })
								})
						})

					case "morph-gallery":
						sel := morphSel.Get(c)
						ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
							ui.Col(c.KeyStr("mg")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 24, Top: 20}).Gap(10).Body(func() {
								for r := range 4 {
									ui.Row(c.KeyInt(100+r)).Size(ui.Fill, ui.Px(110)).Gap(12).Body(func() {
										for col := range 8 {
											idx := r*8 + col
											ui.Box(c.KeyInt(idx)).Size(ui.Px(136), ui.Px(104)).Bg(ui.Hex(0x1E293B)).Radius(10).
												Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).Pad(ui.Edge{Left: 10, Top: 10}).
												Cursor(geom.CursorPointer).
												OnClick(func(*ui.InputEvent) { morphSel.Set(idx) }).
												Body(func() { ui.Text(c, morphTitles[idx], text.Style{Size: 12}).Fg(fg) })
										}
									})
								}
							})
							ui.Presence(c, "mgPortal", sel >= 0, motion.TransitionSpec{Duration: 220 * time.Millisecond}, func(c *ui.Ctx, st ui.PresenceState) {
								ui.Portal(c, ui.PortalOpts{ZOrder: 120, Modal: true, DismissOnOutside: true, OnDismiss: func() { morphSel.Set(-1) }}).
									Size(ui.Px(560), ui.Px(420)).Pos(360, 150).Scale(ui.Lerp(c, 0.5, 1.0, st.Progress)).Opacity(st.Progress).
									Bg(ui.Hex(0x162032)).Radius(16).Blur(ui.Blur{Radius: 16, Backdrop: true}).
									Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).Pad(ui.Edge{Left: 24, Top: 24}).
									Body(func() { ui.Text(c, morphTitles[max(sel, 0)], text.Style{Size: 20}).Fg(fg) })
							})
						})

					case "animated-list":
						gen := listOrderGen.Get(c)
						cut := listFilter.Get(c)
						ui.Box(c.KeyStr("alBox")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
							ScrollState(listScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
							Pad(ui.Edge{Left: 24, Right: 24, Top: 12}).
							Body(func() {
								slot := 0
								for idx := range 200 {
									id := idx
									if gen&1 == 1 {
										id = (idx*7 + gen*13) % 200
									}
									if cut && id%3 != 0 {
										continue
									}
									targetY := float32(slot * 36)
									slot++
									ySpring := ui.Spring(c, id, targetY, ui.SpringSnappy)
									ui.Row(c.KeyInt(id)).Size(ui.Px(1100), ui.Px(30)).Pos(0, 0).TranslateY(ySpring).
										Bg(ui.Hex(0x162032)).Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
										Pad(ui.Edge{Left: 12, Top: 6}).
										Body(func() { ui.Text(c, taskLabels[id], text.Style{Size: 12}).Fg(fg) })
								}
							})

					case "live-data-grid":
						ui.Col(c.KeyStr("dg")).Size(ui.Fill, ui.Fill).
							ScrollState(gridScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
							Pad(ui.Edge{Left: 20, Right: 20, Top: 12}).Gap(4).
							Body(func() {
								for r := range 1500 {
									ui.Row(c.KeyInt(r)).Size(ui.Fill, ui.Px(26)).Bg(ui.Hex(0x162032)).Radius(4).
										Pad(ui.Edge{Left: 12, Top: 4}).Gap(16).
										Body(func() {
											ui.Text(c, gridCellLabels[r][0], text.Style{Size: 12}).Fg(fg)
											ui.Text(c, gridCellLabels[r][1], text.Style{Size: 12}).Fg(ui.Hex(0x38BDF8))
											ui.Text(c, gridCellLabels[r][2], text.Style{Size: 12}).Fg(ui.Hex(0x4ADE80))
										})
								}
							})

					case "incipit-canvas":
						open := paletteOpen.Get(c)
						ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
							ui.Box(c.KeyStr("incCanvas")).Size(ui.Fill, ui.Fill).
								Anchor(func(a *ui.NodeAnchor) {
									if pageCanvas == nil && a.Visible && a.Layer != 0 {
										sc := a.Surface.Scene()
										cv := engine.NewCanvas(a.Surface, a.Layer, 0)
										for u := range pageParams {
											pID, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
											pageParams[u] = pID
											y := float32(u * 70)
											cv.AllocSubChunk(int32(u), []scene.Primitive{
												scene.RectPrimitive(a.Layer, 24, y+8, 960, 58, [4]float32{8, 8, 8, 8}, 0, pID, 0),
											})
										}
										pageCanvas = cv
										a.OnUnmount = func() {
											sc := a.Surface.Scene()
											for u := range pageParams {
												if pageParams[u] != 0 {
													sc.Params().Free(pageParams[u])
													pageParams[u] = 0
												}
											}
											if pageCanvas != nil {
												pageCanvas.Free()
												pageCanvas = nil
											}
										}
									} else if pageCanvas != nil && a.Layer != 0 {
										pageCanvas.SetLayer(a.Layer, 0, 1)
									}
								}).
								DrawOver(func(p *paint.Painter, _ geom.RectF) {
									p.FillRect(geom.RectF{X: 48, Y: 36, W: 2, H: 22}, paint.Hex(0x38BDF8))
								})
							ui.Presence(c, "livePal", open, motion.TransitionSpec{Duration: 180 * time.Millisecond}, func(c *ui.Ctx, st ui.PresenceState) {
								ui.Portal(c, ui.PortalOpts{ZOrder: 100}).Size(ui.Px(480), ui.Px(220)).Pos(380, 90).
									Opacity(st.Progress).Bg(ui.RGBA(0.1, 0.14, 0.24, 0.65)).Radius(14).
									Blur(ui.Blur{Radius: 16, Backdrop: true}).Pad(ui.Edge{Left: 18, Top: 16}).
									Body(func() { ui.Text(c, "Command Palette", text.Style{Size: 15}).Fg(fg) })
							})
						})

					default: // "idle"
						ui.Col(c).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 24, Top: 24}).Gap(8).Body(func() {
							ui.Text(c, "Stage 4 Idle Mode — Settled (0 idle wakeups/s)", text.Style{Size: 16}).Fg(fg)
							ui.Text(c, "Zero timers, zero motion tracks, waiting passively for OS events.", text.Style{Size: 13}).Fg(ui.Hex(0x94A3B8))
						})
					}
				})
			})
		}, ui.ViewOptions{})

		_ = etch.NewWindow(etch.WindowOptions{
			Title:   "Etch Stage 4 Studio",
			Width:   w,
			Height:  h,
			Content: view.Content(),
		})

		if idleCheck > 0 {
			go func() {
				time.Sleep(500 * time.Millisecond)
				w0 := rec.Wakeups()
				f0 := rec.Frames()
				cpu0 := processCPUTime()
				wall0 := time.Now()
				time.Sleep(idleCheck)
				wall := time.Since(wall0)
				cpu1 := processCPUTime()
				w1 := rec.Wakeups()
				f1 := rec.Frames()
				sum := rec.Summary()
				mem := rt.SnapshotMemory(true)
				physMB := float64(processFootprintBytes()) / (1024 * 1024)
				heapMB := float64(mem.HeapAlloc) / (1024 * 1024)
				cpuPct := float64(cpu1-cpu0) * 100.0 / float64(wall)
				secs := idleCheck.Seconds()
				fmt.Printf("idle_check=%.2fs wake_delta=%d (%.2f/s) frames_delta=%d cpu=%.2f%% phys_mb=%.1f heap_mb=%.1f p50=%v p95=%v\n",
					secs, w1-w0, float64(w1-w0)/secs, f1-f0, cpuPct, physMB, heapMB, sum.TotalP50, sum.TotalP95)
				if autoQuit {
					etch.App.Quit()
				}
			}()
		}
	})

	etch.App.OnQuit(func() {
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
