//go:build darwin

package etch_test

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/hit"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

func TestEkestiChaosTailLatencySuite(t *testing.T) {
	const W, H = 1280, 800
	r, err := rt.NewOffscreenRenderer("metal", W, H, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer(metal): %v", err)
	}
	defer r.Destroy()

	// 1. 50,000 virtual hoverable items + stale-generation ABA check + ExportLayer + LowMemory residency.
	surf := rt.NewSurface(r, W, H, 1)
	enc := rt.NewEncoder()
	txn := surf.BeginScene()
	txn.Gen, txn.LayoutWidth, txn.LayoutHeight, txn.Scale, txn.ClearColor, txn.Opaque, txn.FullReplace = 1, W, H, 1, [4]float32{0.05, 0.06, 0.09, 1}, true, true
	enc.BeginScene(txn, true)
	baseCol := [4]float32{0.1, 0.2, 0.35, 1}
	hovCol := [4]float32{0.9, 0.4, 0.2, 1}
	for i := range 50000 {
		rowY := float64((i % 25) * 28)
		colX := float64((i / 25) % 8 * 150)
		rc := geom.RectF{X: colX + 10, Y: rowY + 40, W: 140, H: 24}
		item := enc.FillRect(rc, [4]float32{4, 4, 4, 4}, baseCol, 0, scene.KindRect, 0)
		enc.ItemAt(item.Slot).XFFlags = scene.PackXFFlags(0, scene.FlagOpaqueRect)
		nid := uint64(i + 1)
		enc.AddHit(hit.Region{NodeID: nid, Gen: 2, Bounds: rc, Flags: hit.FlagHoverable | hit.FlagPressable, ZOrder: int32(i), Cursor: input.CursorPointer})
		enc.BindTransientHover(item, nid, 2, 0, baseCol, hovCol, rc, 420, 36)
	}
	// Bidirectional ExportLayer subtree (ExportOnly=true, ExportID=99).
	enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpExport, ExportOnly: true, ExportID: 99, Bounds: geom.RectF{X: 16, Y: 16, W: 64, H: 32}})
	enc.FillRect(geom.RectF{X: 16, Y: 16, W: 64, H: 32}, [4]float32{}, [4]float32{0.2, 0.9, 0.3, 1}, 0, scene.KindRect, 0)
	enc.PopLayer()
	enc.CommitSegment(1, 0, 0, false, false, nil)
	enc.EndScene()

	surf.CommitScene(txn)
	dt := 8333 * time.Microsecond
	now := 16 * time.Millisecond
	if rendered, err := surf.StepFrame(dt, now); err != nil || !rendered {
		t.Fatalf("initial 50k StepFrame: rendered=%v err=%v", rendered, err)
	}
	// Verify stale-generation lookup rejects generation=1 when live node has generation=2 (0 ABA hits).
	if _, ok := surf.HitIndex().Lookup(1, 1); ok {
		t.Fatal("stale generation ABA hit succeeded on node=1 gen=1")
	}
	if _, ok := surf.HitIndex().Lookup(1, 2); !ok {
		t.Fatal("live generation lookup failed on node=1 gen=2")
	}

	// Verify ExportLayer readback produces green pixels.
	expPix := make([]byte, 64*32*4)
	if _, ew, eh, ok := r.(gpu.ExportPassReader).ReadbackExportPass(99, expPix); !ok || ew != 64 || eh != 32 {
		t.Fatalf("ReadbackExportPass(99) failed: ok=%v %dx%d", ok, ew, eh)
	}
	off := (16*64 + 32) * 4
	if expPix[off+1] < 220 {
		t.Fatalf("exported green pixel wrong: %v", expPix[off:off+4])
	}

	// Simulate LowMemory residency churn + rapid hover churn + live resize.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceLowMemory}, now)
	for i := range 24 {
		now += dt
		surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: float64(20 + (i%8)*150), Y: float64(48 + (i%5)*28)}, now)
		if i == 10 {
			surf.Resize(1600, 900, 1)
		} else if i == 18 {
			surf.Resize(W, H, 1)
		}
		if _, err := surf.StepFrame(dt, now); err != nil {
			t.Fatalf("chaos hover/resize[%d]: %v", i, err)
		}
	}
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerLeave}, now)
	for range 120 {
		now += dt
		rendered, err := surf.StepFrame(dt, now)
		if err != nil {
			t.Fatalf("settle StepFrame: %v", err)
		}
		if !rendered && surf.ChannelBank().ActiveChannelCount == 0 && surf.ChannelBank().ActiveHoverLeases == 0 {
			break
		}
	}
	if surf.ChannelBank().ActiveChannelCount != 0 || surf.ChannelBank().ActiveHoverLeases != 0 {
		t.Fatalf("expected 0 active idle channels/leases, got ch=%d leases=%d",
			surf.ChannelBank().ActiveChannelCount, surf.ChannelBank().ActiveHoverLeases)
	}

	// 2. Live 120Hz SyncL2 ui.View with concurrent background State.Set + live resize + L1 hover/spring ticks.
	tick := ui.NewState(0)
	v := uibridge.NewHeadlessView(r, W, H, 1, func(c *ui.Ctx) {
		n := tick.Get(c)
		tx := ui.Spring(c, float32((n%4)*40), ui.SpringSnappy())
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0F172A)).Body(func() {
			ui.Box(c).Size(ui.Px(180), ui.Px(48)).Bg(ui.Hex(0x38BDF8)).BindTranslateX(tx)
			for row := range 24 {
				ui.Row(c).Size(ui.Px(300), ui.Px(22)).Bg(ui.Hex(0x1E293B)).Interactive(ui.Style{}.Bg(ui.Hex(0x334155))).Body(func() {
					ui.Text(c, "Row")
				})
				_ = row
			}
		})
	}, ui.ViewOptions{DisableTasks: true}).(*ui.View)
	uibridge.RebuildFrame(v)
	if _, err := uibridge.StepFrame(v, dt, now); err != nil {
		t.Fatalf("initial view StepFrame: %v", err)
	}
	tick.Set(1)
	uibridge.RebuildFrame(v)

	var bgActive atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		bgActive.Store(true)
		time.Sleep(30 * time.Millisecond)
		bgActive.Store(false)
		tick.Set(2)
	}()
	bgRenders := 0
	for i := range 8 {
		now += dt
		uibridge.Surface(v).HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: float64(40 + i*10), Y: 60}, now)
		if i == 3 {
			uibridge.Surface(v).Resize(1440, 900, 1)
		}
		rendered, err := uibridge.StepFrame(v, dt, now)
		if err != nil {
			t.Fatalf("bg-work StepFrame[%d]: %v", i, err)
		}
		if rendered && bgActive.Load() {
			bgRenders++
		}
		time.Sleep(6 * time.Millisecond)
	}
	<-done
	if _, err := uibridge.StepFrame(v, dt, now+dt); err != nil {
		t.Fatalf("post-bg SyncL2 StepFrame: %v", err)
	}
	if bgRenders < 3 {
		t.Fatalf("120Hz L1 dropped ticks during background work: renders=%d < 3", bgRenders)
	}
	t.Logf("EKESTI_CHAOS_TAIL_LATENCY PASS: 50k_hover_ABA=0_leaks export_99=OK bg_work_l1_renders=%d", bgRenders)
}

func TestEkestiColdStartSuite(t *testing.T) {
	const W, H = 1280, 800
	t0 := time.Now()
	r, err := rt.NewOffscreenRenderer("metal", W, H, 1)
	if err != nil {
		t.Fatalf("cold NewOffscreenRenderer(metal): %v", err)
	}
	defer r.Destroy()
	rendererDur := time.Since(t0)

	// Verify 1:1 LayoutSize cold frame matches window size and renders non-blank.
	t1 := time.Now()
	v := uibridge.NewHeadlessView(r, W, H, 1, func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x1E293B)).PadAll(24).Body(func() {
			ui.Box(c).Size(ui.Px(240), ui.Px(80)).Bg(ui.Hex(0x6366F1)).Radius(12)
			ui.Text(c, "Etch 1.0 Cold Start").Fg(ui.Hex(0xF8FAFC)).FontSize(20)
		})
	}, ui.ViewOptions{DisableTasks: true}).(*ui.View)
	uibridge.RebuildFrame(v)
	rendered, err := uibridge.StepFrame(v, 8*time.Millisecond, 16*time.Millisecond)
	if err != nil || !rendered {
		t.Fatalf("cold first StepFrame: rendered=%v err=%v", rendered, err)
	}
	firstFrameDur := time.Since(t1)
	ws := uibridge.Surface(v).WorkScene()
	if math.Abs(float64(ws.LayoutWidth-W)) > 0.5 || math.Abs(float64(ws.LayoutHeight-H)) > 0.5 {
		t.Fatalf("cold LayoutSize = %.1fx%.1f, want %dx%d", ws.LayoutWidth, ws.LayoutHeight, W, H)
	}
	pix := make([]byte, W*H*4)
	if _, rw, rh, ok := r.(gpu.ReadbackRenderer).Readback(pix); !ok || rw != W || rh != H {
		t.Fatalf("cold Readback failed: ok=%v %dx%d", ok, rw, rh)
	}
	mid := (60*W + 60) * 4
	if pix[mid+2] < 150 {
		t.Fatalf("cold center card pixel blank/unexpected: %v", pix[mid:mid+4])
	}
	t.Logf("EKESTI_COLD_START: metal_dev=%.2fms first_frame=%.2fms total=%.2fms",
		float64(rendererDur.Microseconds())/1000.0,
		float64(firstFrameDur.Microseconds())/1000.0,
		float64(time.Since(t0).Microseconds())/1000.0)
}

func TestEkestiLOCCeilingAndAntiPoisoningAudit(t *testing.T) {
	// 1. Verify all 18 global_forbidden_patterns from DELETION_AUDIT_2026-12-08.json (if present).
	auditPath := filepath.Join("references", "lavender", "DELETION_AUDIT_2026-12-08.json")
	if raw, err := os.ReadFile(auditPath); err == nil {
		var parsed struct {
			PostRefactorChecks struct {
				GlobalForbiddenPatterns []struct {
					ID        string `json:"id"`
					AntiShape string `json:"anti_shape"`
					Pattern   string `json:"pattern"`
				} `json:"global_forbidden_patterns"`
			} `json:"post_refactor_checks"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("parse %s: %v", auditPath, err)
		}
		compiled := make([]*regexp.Regexp, len(parsed.PostRefactorChecks.GlobalForbiddenPatterns))
		for i, g := range parsed.PostRefactorChecks.GlobalForbiddenPatterns {
			compiled[i] = regexp.MustCompile(g.Pattern)
		}
		_ = filepath.WalkDir(".", func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if d.IsDir() {
				switch d.Name() {
				case ".git", "references", ".direnv", ".etch-cache", "dist":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, ".metal") && !strings.HasSuffix(p, ".glsl") && !strings.HasSuffix(p, ".hlsl") {
				return nil
			}
			txt, rerr := os.ReadFile(p)
			if rerr != nil {
				return nil
			}
			for i, re := range compiled {
				if re.Match(txt) {
					g := parsed.PostRefactorChecks.GlobalForbiddenPatterns[i]
					t.Errorf("anti-poisoning %s (%s) matched in %s", g.ID, g.AntiShape, p)
				}
			}
			return nil
		})
	}

	// 2. Verify Section 3.1 prod .go LOC ceilings across Core Engine Slice.
	countProdGo := func(dir string, recurse bool, skipPrefix ...string) int {
		if _, err := os.Stat(dir); err != nil {
			return 0
		}
		total := 0
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			sl := filepath.ToSlash(p)
			if d.IsDir() {
				for _, sp := range skipPrefix {
					if sl == sp || strings.HasPrefix(sl, sp+"/") {
						return filepath.SkipDir
					}
				}
				if !recurse && sl != dir {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
				b, _ := os.ReadFile(p)
				for _, ch := range b {
					if ch == '\n' {
						total++
					}
				}
			}
			return nil
		})
		return total
	}

	locScene := countProdGo("internal/gfx/scene", true)
	locGPU := countProdGo("gfx/gpu", true) + countProdGo("internal/gfx/gpu", true)
	locPaint := countProdGo("gfx/paint", true)
	locMetal := countProdGo("internal/gpu/metal", true)
	locVulkan := countProdGo("internal/gpu/vulkan", true)
	locD3D12 := countProdGo("internal/gpu/d3d12", true)
	locSW := countProdGo("internal/gpu/software", true)
	locInternalGPU := countProdGo("internal/gpu", true)
	locRT := countProdGo("internal/rt", true, "internal/rt/probe")
	locUIRoot := countProdGo("ui", false)
	locUIAll := countProdGo("ui", true)
	locDevHost := countProdGo("internal/devhost", true)
	locDevTools := locDevHost + countProdGo("internal/rt/probe", true) + countProdGo("cmd/etch/internal/ctlcmd", true)

	coreSlice := locScene + locGPU + locPaint + locInternalGPU + locRT + locUIRoot
	cutPct := (1.0 - float64(coreSlice)/110040.0) * 100.0
	t.Logf("EKESTI_LOC: scene=%d gpu=%d metal=%d vulkan=%d d3d12=%d sw=%d rt!probe=%d ui_root=%d ui_all=%d | CoreSlice=%d (cut=%.2f%% vs 110040) | DevHost=%d DevTools=%d",
		locScene, locGPU, locMetal, locVulkan, locD3D12, locSW, locRT, locUIRoot, locUIAll, coreSlice, cutPct, locDevHost, locDevTools)

	// Tight LOC guardrails (~5% headroom) reflecting post-ADR-022 unification plus
	// Wave 1A/1B Windows D3D12/Vulkan/DevHost/Linux Cairo parity and pre-1.0 API freeze work.
	checks := []struct {
		name string
		got  int
		max  int
	}{
		{"gfx/paint", locPaint, 0},
		{"internal/gfx/scene", locScene, 3000},
		{"gfx/gpu+internal/gfx/gpu", locGPU, 4450},
		{"internal/gpu/metal", locMetal, 4550},
		{"internal/gpu/vulkan", locVulkan, 6100},
		{"internal/gpu/d3d12", locD3D12, 6950},
		{"internal/gpu/software", locSW, 2550},
		{"rt(!probe)", locRT, 11250},
		{"ui(root)", locUIRoot, 25200},
		{"ui(all)", locUIAll, 27300},
		{"CoreEngineSlice", coreSlice, 64500},
		{"internal/devhost", locDevHost, 30900},
	}
	for _, c := range checks {
		if c.got > c.max {
			t.Errorf("LOC ceiling exceeded for %s: got %d > max %d", c.name, c.got, c.max)
		}
	}
}
