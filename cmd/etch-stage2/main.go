package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/gpu/backend"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func init() { runtime.LockOSThread() }

func main() {
	windowMode := flag.Bool("window", false, "open a live OS window using engine.Surface")
	bkPref := flag.String("backend", "", "backend preference (software, metal, vulkan, d3d11)")
	overlayStr := flag.String("overlay", "off", "probe overlay (off, damage, clips, rebuilds, all)")
	probeAddr := flag.String("probe-addr", os.Getenv("ETCH_PROBE_ADDR"), "optional local probe control endpoint (unix:///..., /path.sock, 127.0.0.1:PORT)")
	frames := flag.Int("frames", 120, "frames per scenario in headless smoke mode")
	flag.Parse()

	if *windowMode {
		runLiveWindow(*bkPref, probe.ParseOverlayMode(*overlayStr), *probeAddr)
		return
	}
	if err := runHeadlessSmoke(*bkPref, *frames, probe.ParseOverlayMode(*overlayStr)); err != nil {
		fmt.Fprintf(os.Stderr, "etch-stage2: %v\n", err)
		os.Exit(1)
	}
}

func runHeadlessSmoke(pref string, frames int, ov probe.OverlayMode) error {
	if frames <= 0 {
		frames = 60
	}
	backends := []string{"software"}
	if pref != "" {
		backends = []string{pref}
	} else {
		for _, cand := range []string{"metal", "vulkan", "d3d11"} {
			if r, err := backend.OpenOffscreen(cand, 64, 64, 1); err == nil {
				r.Destroy()
				backends = append(backends, cand)
			}
		}
	}

	fmt.Printf("%-10s %-18s %10s %10s %8s %10s\n", "BACKEND", "SCENARIO", "P50", "P95", "REBUILDS", "UPLOAD_B")
	for _, bk := range backends {
		rec := probe.NewRecorder(true)
		rec.SetOverlay(ov)
		var tracks [100]motion.TrackID
		var tb *engine.TextBlock

		h, err := enginetest.NewHarness(enginetest.HarnessOptions{
			Width:   800,
			Height:  600,
			Backend: bk,
			Probe:   rec,
			Callbacks: engine.Callbacks{
				OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
					if dirty&content.DirtyTree == 0 {
						return
					}
					sc := s.Scene()
					tbl := s.Bindings()
					mot := s.Motion()
					tIdle := tbl.AddColorToken(binding.PremulRGBA(0.18, 0.2, 0.25, 1))
					tHover := tbl.AddColorToken(binding.PremulRGBA(0.28, 0.65, 0.95, 1))
					fg, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.96, 0.99, 1)})
					sc.AllocChunk(0, 0, []scene.Primitive{
						scene.InlineRectPrimitive(0, 0, 0, 800, 600, [4]float32{}, 0, scene.PackRGBA8(14, 17, 22, 255)),
					})
					s.Hit().Reset()
					for i := range 100 {
						lk := tbl.AddLook(binding.DefaultLookSpec)
						pid, _ := sc.Params().Alloc(scene.ParamEntry{})
						tbl.AddColorBinding(binding.ColorBindingSpec{Target: pid, Base: tIdle, Hover: tHover, Look: lk, Mix: binding.MixOklab})
						lid, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
						tracks[i] = mot.AddSpring(motion.SpringSnappy, 0, 32, nil)
						tbl.AddLayerBinding(binding.LayerBindingSpec{
							Target:      lid,
							BaseX:       float32((i%10)*72 + 16),
							BaseY:       float32((i/10)*48 + 48),
							BaseOpacity: 1,
							TranslateX:  tracks[i],
							Look:        lk,
						})
						sc.AllocChunk(lid, 0, []scene.Primitive{
							scene.RectPrimitive(lid, 0, 0, 56, 34, [4]float32{6, 6, 6, 6}, 0, pid, 0),
						})
						s.Hit().Add(hit.Region{
							NodeID: uint64(i + 1),
							Layer:  lid,
							Look:   lk,
							Bounds: platform.RectF{X: 0, Y: 0, W: 56, H: 34},
							Flags:  hit.FlagHoverable | hit.FlagPressable,
						})
					}
					tb = engine.NewTextBlock(s, engine.TextBlockSpec{
						Layer:   0,
						ZOrder:  200,
						FgParam: fg,
						Params:  text.Params{Text: "Etch L1 Stage-2 Smoke", Style: text.Style{Size: 16}, Width: 400},
					})
					tb.Sync()
				},
				OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
					if dirty&content.DirtyPaint != 0 && tb != nil {
						tb.Sync()
					}
				},
			},
		})
		if err != nil {
			return fmt.Errorf("%s harness: %w", bk, err)
		}

		h.Surface.MarkDirty(content.DirtyTree)
		h.StepFrame(0)
		rec.Reset()

		for i := range frames {
			cell := i % 100
			px := float64((cell%10)*72 + 32)
			py := float64((cell/10)*48 + 60)
			h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: px, Y: py})
			if i%30 == 0 {
				for k := range 100 {
					h.Surface.Motion().SetSpringTarget(tracks[k], float32((i+k)%40), nil, nil)
				}
				tb.SetText(fmt.Sprintf("Etch L1 Stage-2 Frame %d", i))
			}
			h.StepFrame(8 * time.Millisecond)
		}

		sum := rec.Summary()
		fmt.Printf("%-10s %-18s %10v %10v %8d %10d\n", bk, "field+hover+type", sum.TotalP50, sum.TotalP95, sum.RootRebuilds, sum.AvgUploadBytes)
		h.Close()
	}
	return nil
}

type liveWindowHandler struct {
	b    platform.Backend
	conn *content.Conn
	surf *engine.Surface
	win  platform.Window
}

func (h *liveWindowHandler) SurfaceEvent(ev platform.SurfaceEvent) platform.EventOutcome {
	if h.conn != nil && h.conn.Event != nil {
		return h.conn.Event(ev)
	}
	return platform.OutcomeIgnored
}

func (h *liveWindowHandler) ShouldClose() bool { return true }
func (h *liveWindowHandler) Closed() {
	if h.surf != nil {
		h.surf.Detach()
	}
	h.b.Quit()
}
func (h *liveWindowHandler) Focused()            {}
func (h *liveWindowHandler) Blurred()            {}
func (h *liveWindowHandler) MenuItemClicked(int) {}
func (h *liveWindowHandler) Moved()              {}
func (h *liveWindowHandler) Resized()            {}
func (h *liveWindowHandler) Minimized()          {}
func (h *liveWindowHandler) Restored()           {}
func (h *liveWindowHandler) Maximized()          {}
func (h *liveWindowHandler) Unmaximized()        {}
func (h *liveWindowHandler) EnteredFullScreen()  {}
func (h *liveWindowHandler) LeftFullScreen()     {}
func (h *liveWindowHandler) TitleBarChanged()    {}

type liveAppHandler struct {
	b         platform.Backend
	bkPref    string
	overlay   probe.OverlayMode
	probeAddr string

	ctlSrv *ctl.Server
	rt     *engine.Runtime
	surf   *engine.Surface
	win    platform.Window

	mu   sync.Mutex
	q    []func()
	quit bool
}

func (a *liveAppHandler) cleanup() {
	if a.ctlSrv != nil {
		_ = a.ctlSrv.Close()
		a.ctlSrv = nil
	}
	if a.surf != nil {
		a.surf.Detach()
		a.surf = nil
	}
	if a.win != nil {
		a.win.Close()
		a.win = nil
	}
	if a.rt != nil {
		a.rt.Close()
		a.rt = nil
	}
}

func (a *liveAppHandler) Post(fn func()) bool {
	a.mu.Lock()
	if a.quit {
		a.mu.Unlock()
		return false
	}
	a.q = append(a.q, fn)
	a.mu.Unlock()
	a.b.Signal()
	return true
}

func (a *liveAppHandler) Dispatch() {
	for {
		a.mu.Lock()
		if len(a.q) == 0 {
			a.mu.Unlock()
			return
		}
		batch := a.q
		a.q = nil
		a.mu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
}

func (a *liveAppHandler) Ready() {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: a.bkPref})
	rt.Probe.SetOverlay(a.overlay)
	a.rt = rt
	if a.probeAddr != "" {
		srv, err := ctl.Listen(a.probeAddr, rt.Probe, ctl.Hooks{
			Info: func() ctl.RuntimeInfo {
				return ctl.RuntimeInfo{Backend: rt.Backend, Surfaces: rt.Surfaces()}
			},
			SnapshotMemory: func(includeGC bool) probe.MemSample {
				return rt.SnapshotMemory(includeGC)
			},
		})
		if err != nil {
			log.Printf("probe ctl listen %q: %v", a.probeAddr, err)
		} else {
			a.ctlSrv = srv
		}
	}
	var tb *engine.TextBlock
	var bgChunk scene.ChunkID
	var cardTrack motion.TrackID

	surf := engine.NewSurface(engine.SurfaceOptions{
		Runtime: rt,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				sc := s.Scene()
				vp := s.DIPViewport()
				w := max(float32(vp.W), 1)
				h := max(float32(vp.H), 1)
				bgPrims := [1]scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(16, 19, 25, 255)),
				}
				if bgChunk == 0 {
					bgChunk = sc.AllocChunk(0, 0, bgPrims[:])
				} else {
					sc.UpdateChunk(bgChunk, bgPrims[:])
				}
				if dirty&content.DirtyTree == 0 {
					return
				}
				tbl := s.Bindings()
				mot := s.Motion()
				tIdle := tbl.AddColorToken(binding.PremulRGBA(0.22, 0.28, 0.38, 1))
				tHover := tbl.AddColorToken(binding.PremulRGBA(0.25, 0.65, 0.98, 1))
				lk := tbl.AddLook(binding.DefaultLookSpec)
				pid, _ := sc.Params().Alloc(scene.ParamEntry{})
				tbl.AddColorBinding(binding.ColorBindingSpec{Target: pid, Base: tIdle, Hover: tHover, Look: lk, Mix: binding.MixOklab})
				fg, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.96, 0.99, 1)})
				lid, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
				cardTrack = mot.AddSpring(motion.SpringBouncy, 0, 24, nil)
				tbl.AddLayerBinding(binding.LayerBindingSpec{
					Target:      lid,
					BaseX:       40,
					BaseY:       80,
					BaseOpacity: 1,
					TranslateX:  cardTrack,
					Look:        lk,
					HoverLiftY:  -4,
					PressScale:  0.96,
				})
				sc.AllocChunk(lid, 1, []scene.Primitive{
					scene.RectPrimitive(lid, 0, 0, 220, 64, [4]float32{10, 10, 10, 10}, 0, pid, 0),
				})
				s.Hit().Reset()
				s.Hit().Add(hit.Region{
					NodeID:     1,
					Layer:      lid,
					Look:       lk,
					Bounds:     platform.RectF{X: 0, Y: 0, W: 220, H: 64},
					Cursor:     platform.CursorPointer,
					Flags:      hit.FlagHoverable | hit.FlagPressable | hit.FlagFocusable,
					HasHandler: true,
				})
				tb = engine.NewTextBlock(s, engine.TextBlockSpec{
					Layer:   0,
					ZOrder:  2,
					FgParam: fg,
					Params:  text.Params{Text: "Etch L1 Live Window — Hover / Click Card", Style: text.Style{Size: 18}},
				})
				tb.Sync()
			},
			OnEnvChanged: func(s *engine.Surface, _ content.Env, mask content.EnvMask) {
				if mask&content.EnvScale != 0 && tb != nil {
					tb.SetText("Etch L1 Live Window — Hover / Click Card")
				}
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&(content.DirtyLayout|content.DirtyPaint) != 0 && tb != nil {
					tb.Sync()
				}
			},
			OnEvent: func(s *engine.Surface, ev platform.SurfaceEvent) platform.EventOutcome {
				if ev.Kind == platform.PointerUp && s.LastHit().ClickedNode == 1 {
					next := float32(24)
					if v, ok := s.Motion().Value(cardTrack); ok && v > 120 {
						next = 24
					} else {
						next = 240
					}
					s.Motion().SetSpringTarget(cardTrack, next, nil, nil)
					s.MarkDirty(content.DirtyMotion)
					return platform.OutcomeHandled
				}
				return platform.OutcomeIgnored
			},
		},
	})

	wh := &liveWindowHandler{b: a.b, surf: surf}
	win, err := a.b.NewWindow(&platform.WindowOptions{
		Title:   "Etch L1 Stage-2",
		Width:   640,
		Height:  400,
		Surface: true,
	}, wh)
	if err != nil {
		log.Fatalf("NewWindow: %v", err)
	}
	sHost := win.Surface()
	conn := &content.Conn{
		Surface:    sHost,
		Host:       sHost,
		Post:       func(fn func()) { a.Post(fn) },
		Invalidate: func() { surf.MarkDirty(content.DirtyTree) },
	}
	wh.conn = conn
	wh.win = win
	a.surf = surf
	a.win = win
	surf.AttachContent(conn)
	surf.MarkDirty(content.DirtyTree)
	win.Show()
}

func (a *liveAppHandler) QuitRequested() bool {
	a.mu.Lock()
	a.quit = true
	a.mu.Unlock()
	a.cleanup()
	return true
}
func (a *liveAppHandler) Terminating() {
	a.mu.Lock()
	a.quit = true
	a.mu.Unlock()
	a.cleanup()
}
func (a *liveAppHandler) Activated(bool)                        {}
func (a *liveAppHandler) DidBecomeActive()                      {}
func (a *liveAppHandler) DidResignActive()                      {}
func (a *liveAppHandler) OpenURLs([]string)                     {}
func (a *liveAppHandler) OpenFiles([]string)                    {}
func (a *liveAppHandler) MenuItemClicked(int)                   {}
func (a *liveAppHandler) ThemeChanged()                         {}
func (a *liveAppHandler) DisplaysChanged()                      {}
func (a *liveAppHandler) LocaleChanged()                        {}
func (a *liveAppHandler) PowerEvent(string)                     {}
func (a *liveAppHandler) NetworkChanged(platform.NetworkStatus) {}
func (a *liveAppHandler) HotkeyPressed(int)                     {}
func (a *liveAppHandler) HotkeyBound(int, string)               {}
func (a *liveAppHandler) NotificationClicked(string)            {}
func (a *liveAppHandler) MemoryWarning()                        {}

func runLiveWindow(bkPref string, ov probe.OverlayMode, probeAddr string) {
	b := newNativeBackend()
	app := &liveAppHandler{b: b, bkPref: bkPref, overlay: ov, probeAddr: probeAddr}
	if err := b.Init(app, platform.AppOptions{Name: "EtchStage2"}); err != nil {
		log.Fatalf("backend init: %v", err)
	}
	_ = b.Run()
	app.cleanup()
}
