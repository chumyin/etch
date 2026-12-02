package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func init() { runtime.LockOSThread() }

var (
	noopClick = func(*ui.InputEvent) {}

	listLabels = func() []string {
		out := make([]string, 3000)
		for i := range out {
			out[i] = fmt.Sprintf("Item %04d — Etch Stage 3 Reality Check", i)
		}
		return out
	}()

	cardLabels = func() []string {
		out := make([]string, 120)
		for i := range out {
			out[i] = fmt.Sprintf("Card %03d", i)
		}
		return out
	}()

	outlineLabels = func() []string {
		out := make([]string, 16)
		for i := range out {
			out[i] = fmt.Sprintf("§ %d. Section Heading", i+1)
		}
		return out
	}()
)

func main() {
	windowMode := flag.Bool("window", false, "open a live OS window running Stage 3 scenarios via etch + ui")
	scenario := flag.String("scenario", "all", "scenario: all|hover|field|typing|list3000-edit|list3000-scroll|glass|page|idle")
	backend := flag.String("backend", "", "backend preference (software, metal, vulkan, d3d11); default tests all available backends")
	frames := flag.Int("frames", 180, "measured frames per scenario in headless mode")
	warmup := flag.Int("warmup", 20, "warmup frames before resetting probe in headless mode")
	width := flag.Int("width", 1280, "viewport width in DIPs")
	height := flag.Int("height", 800, "viewport height in DIPs")
	scale := flag.Float64("scale", 2.0, "device scale factor in headless mode")
	overlayStr := flag.String("overlay", "off", "probe overlay mode (off, damage, clips, rebuilds, all)")
	probeAddr := flag.String("probe-addr", os.Getenv("ETCH_PROBE_ADDR"), "optional local probe control endpoint (unix:///..., /path.sock, 127.0.0.1:PORT)")
	idleCheck := flag.Duration("idle-check", 0, "in -window mode, settle then sample idle wakeups/s and memory over this duration")
	autoQuit := flag.Bool("auto-quit", false, "in -window mode with -idle-check, quit automatically after printing the report")
	flag.Parse()

	ov := probe.ParseOverlayMode(*overlayStr)
	if *windowMode {
		runLiveWindow(*scenario, *width, *height, ov, *probeAddr, *idleCheck, *autoQuit)
		return
	}

	if err := runHeadless(*scenario, *backend, *warmup, *frames, *width, *height, *scale, ov); err != nil {
		fmt.Fprintf(os.Stderr, "etch-stage3: %v\n", err)
		os.Exit(1)
	}
}

type headlessRunner struct {
	name     string
	chunks   int
	hits     int
	rebuilds *int
	step     func(i int)
	close    func()
	rec      *probe.Recorder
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
		scenarios = []string{"hover", "field", "typing", "list3000-edit", "list3000-scroll", "glass", "page"}
	default:
		scenarios = []string{strings.ToLower(strings.TrimSpace(scenarioArg))}
	}

	fmt.Printf("%-10s %-16s %7s %7s %10s %10s %10s %8s %10s %8s\n",
		"BACKEND", "SCENARIO", "CHUNKS", "HITS", "P50", "P95", "MAX", "REBUILDS", "UPLOAD_B", "PHYS_MB")

	for _, bk := range backends {
		for _, scName := range scenarios {
			runner, err := buildHeadlessScenario(scName, bk, w, h, scale, ov)
			if err != nil {
				return fmt.Errorf("%s/%s: %w", bk, scName, err)
			}

			for i := 0; i < warmup; i++ {
				runner.step(i)
			}
			beforeRebuilds := *runner.rebuilds
			runner.rec.Reset()
			runner.rec.SetOverlay(ov)

			for i := 0; i < frames; i++ {
				runner.step(warmup + i)
			}

			deltaRebuilds := *runner.rebuilds - beforeRebuilds
			sum := runner.rec.Summary()
			physMB := float64(processFootprintBytes()) / (1024 * 1024)
			fmt.Printf("%-10s %-16s %7d %7d %10v %10v %10v %8d %10d %8.1f\n",
				bk, runner.name, runner.chunks, runner.hits,
				sum.TotalP50, sum.TotalP95, sum.TotalMax,
				deltaRebuilds, sum.AvgUploadBytes, physMB)

			runner.close()
			if deltaRebuilds != 0 {
				return fmt.Errorf("%s/%s fairness failure: %d root rebuilds during steady loop", bk, scName, deltaRebuilds)
			}
		}
	}
	return nil
}

func buildHeadlessScenario(name, backend string, w, h int, scale float64, ov probe.OverlayMode) (*headlessRunner, error) {
	rec := probe.NewRecorder(true)
	rec.SetOverlay(ov)

	switch name {
	case "hover":
		const cols, rows = 12, 10
		const toolbarH, pad, gap = 56, 24, 12
		cardW := float32((w - 2*pad - (cols-1)*gap) / cols)
		cardH := float32((h - toolbarH - 2*pad - (rows-1)*gap) / rows)
		baseCol, hoverCol := ui.Hex(0x1E293B), ui.Hex(0x2563EB)
		borderCol, textCol := ui.Hex(0x334155), ui.Hex(0xE2E8F0)
		states := make([]*ui.State[ui.Color], cols*rows)
		for i := range states {
			states[i] = ui.NewState(baseCol)
		}
		rebuilds := 0
		hovers := 0
		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0F172A)).Body(func() {
				ui.Row(c.KeyStr("toolbar")).Size(ui.Fill, ui.Px(toolbarH)).
					Bg(ui.Hex(0x162032)).Pad(ui.Edge{Left: 24, Right: 24, Top: 12, Bottom: 12}).
					Body(func() {
						ui.Text(c, "Etch Stage 3 — Hover", text.Style{Size: 16}).Fg(ui.Hex(0xF8FAFC))
					})
				ui.Col(c.KeyStr("grid")).Size(ui.Fill, ui.Fill).
					Pad(ui.Edge{Left: pad, Top: pad, Right: pad, Bottom: pad}).Gap(gap).
					Body(func() {
						for r := range rows {
							ui.Row(c.KeyInt(2000+r)).Size(ui.Fill, ui.Px(cardH)).Gap(gap).Body(func() {
								for col := range cols {
									idx := r*cols + col
									st := states[idx]
									ui.Box(c.KeyInt(idx)).Size(ui.Px(cardW), ui.Px(cardH)).
										Bg(ui.StateColor(c, st)).Radius(8).
										Border(ui.Border{Width: 1, Color: borderCol}).
										Pad(ui.Edge{Left: 10, Top: 10}).Cursor(geom.CursorPointer).
										OnHover(func(entered bool) {
											hovers++
											if entered {
												st.Set(hoverCol)
											} else {
												st.Set(baseCol)
											}
										}).
										OnClick(noopClick).
										Body(func() {
											ui.Text(c, cardLabels[idx], text.Style{Size: 12}).Fg(textCol)
										})
								}
							})
						}
					})
			})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		chunks := tv.Harness.Surface.Scene().Slab().LiveChunks()
		hits := tv.Harness.Surface.Hit().Len()
		if chunks < 120 || hits < 120 {
			tv.Close()
			return nil, fmt.Errorf("hover fairness check failed: chunks=%d hits=%d", chunks, hits)
		}
		return &headlessRunner{
			name: name, chunks: chunks, hits: hits, rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				cell := i % (cols * rows)
				r, col := cell/cols, cell%cols
				px := float64(pad + col*(int(cardW)+gap) + int(cardW)/2)
				py := float64(toolbarH + pad + r*(int(cardH)+gap) + int(cardH)/2)
				ts := time.Duration(i+1) * 8 * time.Millisecond
				tv.SendEvent(geom.SurfaceEvent{Kind: geom.PointerMove, X: px, Y: py, Timestamp: ts})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: func() {
				_ = hovers
				tv.Close()
			},
		}, nil

	case "field":
		loopSpec := motion.TweenSpec{Duration: 600 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseStandard}
		rebuilds := 0
		textCol := ui.Hex(0xF1F5F9)
		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Box(c.KeyStr("field")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1220)).Body(func() {
				for i := range 80 {
					tw := ui.Tween(c, i, 0, 28, loopSpec)
					x := float32((i%10)*(w/10) + 16)
					y := float32((i/10)*(h/8) + 14)
					ui.Box(c.KeyInt(i)).Size(ui.Px(96), ui.Px(72)).Pos(x, y).Translate(tw, ui.Const(0)).
						Bg(ui.Hex(0x1E293B)).Radius(10).Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).
						Pad(ui.Edge{Left: 8, Top: 8}).Cursor(geom.CursorPointer).OnClick(noopClick).
						Body(func() {
							ui.Text(c, cardLabels[i], text.Style{Size: 12}).Fg(textCol)
						})
				}
			})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		chunks := tv.Harness.Surface.Scene().Slab().LiveChunks()
		hits := tv.Harness.Surface.Hit().Len()
		if chunks < 80 || tv.Harness.Surface.Motion().ActiveCount() < 80 {
			tv.Close()
			return nil, fmt.Errorf("field fairness check failed: chunks=%d active=%d", chunks, tv.Harness.Surface.Motion().ActiveCount())
		}
		return &headlessRunner{
			name: name, chunks: chunks, hits: hits, rebuilds: &rebuilds, rec: rec,
			step:  func(int) { tv.StepFrame(8 * time.Millisecond) },
			close: tv.Close,
		}, nil

	case "typing":
		initial := "Etch Document Editor — Line 1"
		docText := ui.NewState(initial)
		ime := newCLIIMEClient(initial)
		var editorKey ui.NodeKey
		rebuilds := 0
		fg := ui.Hex(0xF8FAFC)
		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Row(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0F172A)).Body(func() {
				ui.Col(c.KeyStr("sidebar")).Size(ui.Px(240), ui.Fill).Bg(ui.Hex(0x111827)).
					Pad(ui.Edge{Left: 12, Top: 16, Right: 12, Bottom: 16}).Gap(6).
					Body(func() {
						for i := range 20 {
							ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Px(28)).Bg(ui.Hex(0x1F2937)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(geom.CursorPointer).OnClick(noopClick).
								Body(func() {
									ui.Text(c, fmt.Sprintf("chapter_%02d.md", i+1), text.Style{Size: 12}).Fg(ui.Hex(0xCBD5E1))
								})
						}
					})
				ui.Col(c.KeyStr("main")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 32, Top: 28, Right: 32, Bottom: 28}).
					Body(func() {
						editorKey = c.KeyStrID("editorInput")
						ui.Box(c.KeyStr("editorInput")).Size(ui.Fill, ui.Px(240)).RelayoutBoundary().
							Bg(ui.Hex(0x1E293B)).Radius(8).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
							Pad(ui.Edge{Left: 16, Top: 16, Right: 16, Bottom: 16}).
							Focusable().TextInput(ime, geom.TextPurposeNormal).
							Body(func() {
								ui.TextState(c, docText, text.Style{Size: 16}).Fg(fg)
							})
					})
			})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		tv.View.Focus(editorKey)
		tv.StepFrame(4 * time.Millisecond)
		chunks := tv.Harness.Surface.Scene().Slab().LiveChunks()
		hits := tv.Harness.Surface.Hit().Len()
		return &headlessRunner{
			name: name, chunks: chunks, hits: hits, rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				switch i % 4 {
				case 0:
					ime.SetMarkedText(nil, "ni", geom.TextRange{Start: 2, End: 2})
				case 1:
					ime.ReplaceText(nil, "日本語 ")
				case 2:
					ime.SetMarkedText(nil, "zh", geom.TextRange{Start: 2, End: 2})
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

	case "list3000-edit", "list3000-scroll":
		row0Text := ui.NewState("Live Row 0000 — tick 0")
		scrollSt := ui.NewScrollState()
		rebuilds := 0
		evenBg, oddBg, fg := ui.Hex(0x162032), ui.Hex(0x1E293B), ui.Hex(0xE2E8F0)
		hoverFn := func(bool) {}
		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0F172A)).Body(func() {
				ui.Col(c.KeyStr("list")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
					Pad(ui.Edge{Left: 24, Right: 24, Top: 12, Bottom: 12}).Gap(4).
					Body(func() {
						ui.Row(c.KeyInt(0)).Size(ui.Px(960), ui.Px(28)).RelayoutBoundary().
							Bg(evenBg).Radius(4).Pad(ui.Edge{Left: 12, Top: 6}).
							Cursor(geom.CursorPointer).OnHover(hoverFn).OnClick(noopClick).
							Body(func() { ui.TextState(c, row0Text, text.Style{Size: 12}).Fg(ui.Hex(0x38BDF8)) })
						for i := 1; i < 3000; i++ {
							bg := evenBg
							if i&1 == 1 {
								bg = oddBg
							}
							ui.Row(c.KeyInt(i)).Size(ui.Px(960), ui.Px(28)).
								Bg(bg).Radius(4).Pad(ui.Edge{Left: 12, Top: 6}).
								Cursor(geom.CursorPointer).OnHover(hoverFn).OnClick(noopClick).
								Body(func() { ui.Text(c, listLabels[i], text.Style{Size: 12}).Fg(fg) })
						}
					})
			})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		chunks := tv.Harness.Surface.Scene().Slab().LiveChunks()
		hits := tv.Harness.Surface.Hit().Len()
		if chunks < 3000 || hits < 3000 {
			tv.Close()
			return nil, fmt.Errorf("list3000 fairness check failed: chunks=%d hits=%d", chunks, hits)
		}
		labels := [2]string{"Live Row 0000 — tick A", "Live Row 0000 — tick B"}
		return &headlessRunner{
			name: name, chunks: chunks, hits: hits, rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				if name == "list3000-edit" {
					row0Text.Set(labels[i&1])
					tv.StepFrame(8 * time.Millisecond)
					return
				}
				ts := time.Duration(i+1) * 8 * time.Millisecond
				dy := 24.0
				if i&64 != 0 {
					dy = -24.0
				}
				tv.SendEvent(geom.SurfaceEvent{
					Kind: geom.PointerScroll, X: 480, Y: 360, DY: dy,
					Precise: true, ScrollPhase: geom.ScrollPhaseChanged, Timestamp: ts,
				})
				tv.SendEvent(geom.SurfaceEvent{Kind: geom.PointerMove, X: 480, Y: float64(100 + (i%16)*28), Timestamp: ts})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "glass":
		rebuilds := 0
		loopSpec := motion.TweenSpec{Duration: 900 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseInOut}
		palette := [4]ui.Color{ui.Hex(0xEC4899), ui.Hex(0x3B82F6), ui.Hex(0x10B981), ui.Hex(0xF59E0B)}
		fg := ui.Hex(0xF8FAFC)
		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
				ui.Box(c.KeyStr("backdrop")).Size(ui.Fill, ui.Fill).Body(func() {
					for i := range 24 {
						x := float32((i%6)*200 + 30)
						y := float32((i/6)*180 + 40)
						ui.Box(c.KeyInt(i)).Size(ui.Px(160), ui.Px(140)).Pos(x, y).Bg(palette[i%4]).Radius(18).
							Pad(ui.Edge{Left: 14, Top: 14}).
							Body(func() { ui.Text(c, cardLabels[i], text.Style{Size: 13}).Fg(fg) })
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
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, rec: rec,
			step:  func(int) { tv.StepFrame(8 * time.Millisecond) },
			close: tv.Close,
		}, nil

	case "page":
		const numUnits = 32
		rebuilds := 0
		var anchorLayer scene.LayerID
		var canvas *engine.Canvas
		var themeParams [numUnits]scene.ParamID
		fg := ui.Hex(0xF8FAFC)
		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1220)).Body(func() {
				ui.Row(c.KeyStr("tb")).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x111827)).
					Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
					Body(func() {
						ui.Text(c, "Incipit Document", text.Style{Size: 15}).Fg(fg)
						ui.Spacer(c)
						for b := range 8 {
							ui.Box(c.KeyInt(b)).Size(ui.Px(68), ui.Px(30)).Bg(ui.Hex(0x1E293B)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(geom.CursorPointer).OnClick(noopClick).
								Body(func() { ui.Text(c, fmt.Sprintf("Tool %d", b+1), text.Style{Size: 12}).Fg(fg) })
						}
					})
				ui.Row(c.KeyStr("ws")).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Col(c.KeyStr("outline")).Size(ui.Px(220), ui.Fill).Bg(ui.Hex(0x162032)).
						Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(6).
						Body(func() {
							for i := range 16 {
								ui.Box(c.KeyInt(100+i)).Size(ui.Fill, ui.Px(26)).Bg(ui.Hex(0x1E293B)).Radius(5).
									Pad(ui.Edge{Left: 8, Top: 5}).Cursor(geom.CursorPointer).OnClick(noopClick).
									Body(func() { ui.Text(c, outlineLabels[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
							}
						})
					ui.Box(c.KeyStr("docViewport")).Size(ui.Fill, ui.Fill).
						Anchor(func(a *ui.NodeAnchor) {
							anchorLayer = a.Layer
							if canvas == nil && a.Visible {
								canvas = engine.NewCanvas(a.Surface, a.Layer, 0)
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
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		chunks := tv.Harness.Surface.Scene().Slab().LiveChunks()
		hits := tv.Harness.Surface.Hit().Len()
		return &headlessRunner{
			name: name, chunks: chunks, hits: hits, rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				sc := tv.Harness.Surface.Scene()
				t := float32(i&63) / 63.0
				sc.Layers().SetTransform(anchorLayer, scene.TranslateTransform(0, -float32(i%480)*1.5))
				col := [4]float32{0.92 - 0.80*t, 0.94 - 0.78*t, 0.98 - 0.74*t, 1}
				params := sc.Params()
				for u := range numUnits {
					params.Set(themeParams[u], scene.ParamEntry{Color: col})
				}
				tv.Harness.Surface.MarkDirty(geom.DirtyParam)
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	default:
		return nil, fmt.Errorf("unknown scenario %q (want all|hover|field|typing|list3000-edit|list3000-scroll|glass|page)", name)
	}
}

// ---------------------------------------------------------------------------
// Live OS Window Mode (uses 100% public etch + ui + rt/engine + rt/probe APIs)
// ---------------------------------------------------------------------------

func runLiveWindow(initialScenario string, w, h int, ov probe.OverlayMode, probeAddr string, idleCheck time.Duration, autoQuit bool) {
	mode := strings.ToLower(strings.TrimSpace(initialScenario))
	if mode == "" || mode == "all" {
		mode = "hover"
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
	hoverCards := make([]*ui.State[ui.Color], 60)
	baseCol, hoverCol := ui.Hex(0x1E293B), ui.Hex(0x2563EB)
	for i := range hoverCards {
		hoverCards[i] = ui.NewState(baseCol)
	}
	typingText := ui.NewState("Etch Stage 3 Live Window — Type or switch tabs")
	imeClient := newCLIIMEClient(typingText.Peek())
	listScroll := ui.NewScrollState()
	drawerOpen := ui.NewState(true)
	var pageCanvas *engine.Canvas
	var pageParams [12]scene.ParamID

	var view *ui.View
	tabs := []string{"hover", "field", "typing", "list3000", "glass", "page", "idle"}

	etch.App.SetName("Etch Stage 3")
	etch.App.OnReady(func() {
		view = ui.NewView(rt, func(c *ui.Ctx) {
			cur := activeTab.Get(c)
			fg := ui.Hex(0xF8FAFC)
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1220)).Body(func() {
				// Mode switcher bar
				ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(52)).Bg(ui.Hex(0x111827)).
					Pad(ui.Edge{Left: 16, Right: 16, Top: 10, Bottom: 10}).Gap(8).
					Body(func() {
						ui.Text(c, "Etch Stage 3:", text.Style{Size: 15}).Fg(fg)
						for _, tab := range tabs {
							tName := tab
							bg := ui.Hex(0x1E293B)
							if cur == tName {
								bg = ui.Hex(0x2563EB)
							}
							ui.Box(c.KeyStr("tab_"+tName)).Size(ui.Px(88), ui.Px(30)).Bg(bg).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(geom.CursorPointer).
								OnClick(func(*ui.InputEvent) { activeTab.Set(tName) }).
								Body(func() { ui.Text(c, tName, text.Style{Size: 12}).Fg(fg) })
						}
					})

				// Active scenario body
				ui.Box(c.KeyStr("stage")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 20, Top: 20, Right: 20, Bottom: 20}).Body(func() {
					switch cur {
					case "hover":
						ui.Wrap(c).Size(ui.Fill, ui.Fill).Gap(10).Body(func() {
							for i := range hoverCards {
								st := hoverCards[i]
								ui.Box(c.KeyInt(i)).Size(ui.Px(110), ui.Px(68)).
									Bg(ui.StateColor(c, st)).Radius(8).
									Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
									Pad(ui.Edge{Left: 10, Top: 10}).Cursor(geom.CursorPointer).
									OnHover(func(entered bool) {
										if entered {
											st.Set(hoverCol)
										} else {
											st.Set(baseCol)
										}
									}).
									OnClick(noopClick).
									Body(func() { ui.Text(c, cardLabels[i], text.Style{Size: 12}).Fg(fg) })
							}
						})

					case "field":
						spec := motion.TweenSpec{Duration: 600 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseStandard}
						ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
							for i := range 60 {
								tw := ui.Tween(c, i, 0, 28, spec)
								ui.Box(c.KeyInt(i)).Size(ui.Px(96), ui.Px(68)).
									Pos(float32((i%10)*116), float32((i/10)*92)).Translate(tw, ui.Const(0)).
									Bg(ui.Hex(0x1E293B)).Radius(10).Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).
									Pad(ui.Edge{Left: 8, Top: 8}).
									Body(func() { ui.Text(c, cardLabels[i], text.Style{Size: 12}).Fg(fg) })
							}
							ui.Presence(c, "drawer", drawerOpen.Get(c), motion.TransitionSpec{Duration: 200 * time.Millisecond}, func(c *ui.Ctx, st ui.PresenceState) {
								ui.Box(c).Size(ui.Px(280), ui.Fill).Pos(940, 0).Opacity(st.Progress).
									Bg(ui.Hex(0x162032)).Border(ui.Border{Width: 1, Color: ui.Hex(0x475569)}).
									Pad(ui.Edge{Left: 16, Top: 16}).
									Body(func() { ui.Text(c, "Presence Drawer", text.Style{Size: 14}).Fg(fg) })
							})
						})

					case "typing":
						ui.Box(c.KeyStr("imeEditor")).Size(ui.Fill, ui.Px(260)).RelayoutBoundary().
							Bg(ui.Hex(0x1E293B)).Radius(8).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
							Pad(ui.Edge{Left: 16, Top: 16}).Focusable().TextInput(imeClient, geom.TextPurposeNormal).
							Body(func() { ui.TextState(c, typingText, text.Style{Size: 16}).Fg(fg) })

					case "list3000":
						ui.Col(c.KeyStr("liveList")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
							ScrollState(listScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).Gap(4).
							Body(func() {
								for i := range 3000 {
									ui.Row(c.KeyInt(i)).Size(ui.Px(960), ui.Px(28)).Bg(ui.Hex(0x162032)).Radius(4).
										Pad(ui.Edge{Left: 12, Top: 6}).Cursor(geom.CursorPointer).OnClick(noopClick).
										Body(func() { ui.Text(c, listLabels[i], text.Style{Size: 12}).Fg(fg) })
								}
							})

					case "glass":
						ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
							for i := range 16 {
								ui.Box(c.KeyInt(i)).Size(ui.Px(180), ui.Px(130)).
									Pos(float32((i%4)*240+40), float32((i/4)*150+20)).
									Bg(ui.Hex(0x3B82F6)).Radius(16)
							}
							ui.Box(c.KeyStr("glassPane")).Size(ui.Px(460), ui.Px(280)).Pos(220, 120).
								Bg(ui.RGBA(0.08, 0.12, 0.2, 0.55)).Radius(16).
								Blur(ui.Blur{Radius: 18, Backdrop: true}).
								Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.4), Blur: 24, OffsetY: 10}).
								Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.25)}).
								Pad(ui.Edge{Left: 24, Top: 24}).
								Body(func() { ui.Text(c, "Frosted Glass Overlay", text.Style{Size: 16}).Fg(fg) })
						})

					case "page":
						ui.Box(c.KeyStr("pageCanvas")).Size(ui.Fill, ui.Fill).
							Anchor(func(a *ui.NodeAnchor) {
								if pageCanvas == nil && a.Visible && a.Layer != 0 {
									sc := a.Surface.Scene()
									cv := engine.NewCanvas(a.Surface, a.Layer, 0)
									for u := range pageParams {
										pID, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.94, 0.96, 0.99, 1}})
										pageParams[u] = pID
										y := float32(u * 68)
										cv.AllocSubChunk(int32(u), []scene.Primitive{
											scene.RectPrimitive(a.Layer, 20, y, 880, 56, [4]float32{8, 8, 8, 8}, 0, pID, 0),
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
								p.FillRect(geom.RectF{X: 40, Y: 24, W: 2, H: 22}, paint.Hex(0x38BDF8))
							})

					default: // "idle"
						ui.Col(c).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 24, Top: 24}).Gap(8).Body(func() {
							ui.Text(c, "Stage 3 Idle Mode — Settled (0 idle wakeups/s)", text.Style{Size: 16}).Fg(fg)
							ui.Text(c, "Zero timers, zero motion tracks, waiting passively for OS events.", text.Style{Size: 13}).Fg(ui.Hex(0x94A3B8))
						})
					}
				})
			})
		}, ui.ViewOptions{})

		win := etch.NewWindow(etch.WindowOptions{
			Title:   "Etch Stage 3 Reality Harness",
			Width:   w,
			Height:  h,
			Content: view.Content(),
		})
		_ = win

		if idleCheck > 0 {
			go func() {
				time.Sleep(500 * time.Millisecond)
				w0 := rec.Wakeups()
				f0 := rec.Frames()
				time.Sleep(idleCheck)
				w1 := rec.Wakeups()
				f1 := rec.Frames()
				sum := rec.Summary()
				mem := rt.SnapshotMemory(true)
				physMB := float64(processFootprintBytes()) / (1024 * 1024)
				heapMB := float64(mem.HeapAlloc) / (1024 * 1024)
				secs := idleCheck.Seconds()
				fmt.Printf("idle_check=%.2fs wake_delta=%d (%.2f/s) frames_delta=%d phys_mb=%.1f heap_mb=%.1f p50=%v p95=%v\n",
					secs, w1-w0, float64(w1-w0)/secs, f1-f0, physMB, heapMB, sum.TotalP50, sum.TotalP95)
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

type cliIMEClient struct {
	units    []uint16
	selStart int
	selEnd   int
	marked   geom.TextRange
	hasMark  bool
}

func newCLIIMEClient(initial string) *cliIMEClient {
	c := &cliIMEClient{}
	c.reset(initial)
	return c
}

func (c *cliIMEClient) reset(s string) {
	c.units = append([]uint16(nil), utf16.Encode([]rune(s))...)
	c.selStart = len(c.units)
	c.selEnd = len(c.units)
	c.hasMark = false
	c.marked = geom.TextRange{}
}

func (c *cliIMEClient) String() string   { return string(utf16.Decode(c.units)) }
func (c *cliIMEClient) clamp(i int) int  { return max(0, min(i, len(c.units))) }
func (c *cliIMEClient) UnmarkText()      { c.hasMark = false; c.marked = geom.TextRange{} }
func (c *cliIMEClient) Selection() geom.TextSelection {
	return geom.TextSelection{Range: geom.TextRange{Start: c.selStart, End: c.selEnd}}
}
func (c *cliIMEClient) MarkedRange() (geom.TextRange, bool) { return c.marked, c.hasMark }
func (c *cliIMEClient) TextForRange(r geom.TextRange) (string, geom.TextRange) {
	r.Start, r.End = c.clamp(min(r.Start, r.End)), c.clamp(max(r.Start, r.End))
	return string(utf16.Decode(c.units[r.Start:r.End])), r
}
func (c *cliIMEClient) ReplaceText(r *geom.TextRange, s string) {
	rep := geom.TextRange{Start: c.selStart, End: c.selEnd}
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
	c.marked = geom.TextRange{}
}
func (c *cliIMEClient) SetMarkedText(r *geom.TextRange, s string, sel geom.TextRange) {
	rep := geom.TextRange{Start: c.selStart, End: c.selEnd}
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
		c.marked = geom.TextRange{Start: rep.Start, End: rep.Start + len(ins)}
	} else {
		c.hasMark = false
		c.marked = geom.TextRange{}
	}
	c.selStart = c.clamp(rep.Start + sel.Start)
	c.selEnd = c.clamp(rep.Start + sel.End)
}
func (c *cliIMEClient) BoundsForRange(r geom.TextRange) (geom.RectF, geom.TextRange, bool) {
	idx := c.clamp(r.Start)
	return geom.RectF{X: float64(idx%80) * 8, Y: 12, W: 2, H: 18}, geom.TextRange{Start: idx, End: idx}, true
}
func (c *cliIMEClient) IndexForPoint(x, _ float64) (int, bool) { return c.clamp(int(x / 8)), true }
