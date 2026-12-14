//go:build darwin

package ui

import (
	"fmt"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/os/input"
)

func medianF64(vals []float64) float64 {
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	if len(cp) == 0 {
		return 0
	}
	return cp[len(cp)/2]
}

func TestE2EMetal3Performance2560x1600(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 2560x1600 Metal 3 E2E benchmark suite under -short")
	}
	const W, H = 2560, 1600
	r, err := metal.NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	// 1. Concurrent L1 animation + HoverRow_3000 + SingleCellText_3000 (3,000 rows).
	cellText := NewState("Cell-000")
	themeDark := NewState(false)
	var springVal *State[float32]
	v := newHeadlessView(r, W, H, 1, func(c *Ctx) {
		dark := themeDark.Get(c)
		bg := Hex(0x111827)
		if !dark {
			bg = Hex(0x1E293B)
		}
		if springVal == nil {
			springVal = UseState(c, float32(0))
		}
		tx := Spring(c, springVal.Get(c), SpringSnappy())
		Col(c).Size(Px(W), Px(H)).Bg(bg).Body(func() {
			Box(c).Float().Pos(10, 10).Size(Px(120), Px(30)).Bg(Hex(0x3B82F6)).BindTranslateX(tx)
			Grid(c).W(Px(W)).GridCols(TrackFr(1), TrackFr(1), TrackFr(1), TrackFr(1), TrackFr(1)).Body(func() {
				for i := range 3000 {
					idx := i
					if idx == 0 {
						Row(c).H(Px(22)).Bg(Hex(0x0F172A)).Interactive(Style{}.Bg(Hex(0x334155)), SpringSnappy()).Body(func() {
							TextState(c, cellText)
						})
					} else {
						Row(c).H(Px(22)).Bg(Hex(0x0F172A)).Interactive(Style{}.Bg(Hex(0x334155)), SpringSnappy()).Body(func() {
							Text(c, fmt.Sprintf("Row %d", idx))
						})
					}
				}
			})
		})
	}, ViewOptions{DisableTasks: true})

	v.rebuildFrame()
	dt := 8 * time.Millisecond
	now := 16 * time.Millisecond
	for i := range 25 {
		if i%5 == 0 {
			x := 20.0 + float64(((i/5)%5)*500)
			v.surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: 48}, now)
		}
		_, err := v.stepFrame(dt, now)
		now += dt
		if err != nil {
			t.Fatalf("warmup StepFrame: %v", err)
		}
	}

	// HoverRow_3000 GPU + wall time (transient hover spring driven by L1, 0 L2 rebuilds).
	hoverGPUs := make([]float64, 0, 30)
	hoverWalls := make([]float64, 0, 30)
	rebuildsBefore := v.Dev().Diagnostics().ScopeRebuilds
	for i := range 30 {
		if i%6 == 0 {
			x := 20.0 + float64(((i/6)%5)*500)
			v.surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: 48}, now)
		}
		t0 := time.Now()
		rendered, err := v.stepFrame(dt, now)
		wallUS := float64(time.Since(t0).Nanoseconds()) / 1000.0
		now += dt
		if err != nil {
			t.Fatalf("hover StepFrame: %v", err)
		}
		if rendered {
			hoverGPUs = append(hoverGPUs, r.LastGPUDurationUS())
			hoverWalls = append(hoverWalls, wallUS)
		}
	}
	if len(hoverGPUs) == 0 {
		t.Fatalf("HoverRow_3000 rendered 0 frames")
	}
	hoverP50, hoverWallP50 := medianF64(hoverGPUs), medianF64(hoverWalls)
	if !benchRaceEnabled && hoverP50 > 165.0 {
		t.Fatalf("HoverRow_3000 GPU p50 = %.2fus > 165us gate", hoverP50)
	}
	if !benchRaceEnabled && hoverWallP50 > 500.0 {
		t.Fatalf("HoverRow_3000 wall p50 = %.2fus > 500us gate", hoverWallP50)
	}
	if v.Dev().Diagnostics().ScopeRebuilds != rebuildsBefore {
		t.Fatalf("HoverRow_3000 must not rebuild L2 scopes")
	}

	// SingleCellText_3000 real L2 text mutation + StepFrame partial redraw gate.
	scWalls, scGPUs := make([]float64, 0, 10), make([]float64, 0, 10)
	for i := range 10 {
		cellText.Set(fmt.Sprintf("Cell-%03d", i+1))
		t0 := time.Now()
		rendered, err := v.stepFrame(dt, now)
		wallUS := float64(time.Since(t0).Nanoseconds()) / 1000.0
		now += dt
		if err != nil {
			t.Fatalf("SingleCellText_3000 StepFrame: %v", err)
		}
		if rendered {
			scWalls = append(scWalls, wallUS)
			scGPUs = append(scGPUs, r.LastGPUDurationUS())
		}
	}
	scWallP50, scGPUP50 := medianF64(scWalls), medianF64(scGPUs)
	if !benchRaceEnabled && scGPUP50 > 165.0 {
		t.Fatalf("SingleCellText_3000 GPU p50 = %.2fus > 165us gate", scGPUP50)
	}

	// L1 smoothness: L2 sleeps 30ms while L1 continues 120Hz animation with 0 dropped frames.
	stallActive := atomic.Bool{}
	l2Done := make(chan struct{})
	go func() {
		defer close(l2Done)
		stallActive.Store(true)
		time.Sleep(30 * time.Millisecond)
		stallActive.Store(false)
		cellText.Set("Cell-Updated")
	}()
	stallRenders := 0
	for range 8 {
		v.surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 25, Y: 18}, now)
		rendered, err := v.stepFrame(dt, now)
		now += dt
		if err != nil {
			t.Fatalf("L1 stall StepFrame: %v", err)
		}
		if rendered && stallActive.Load() {
			stallRenders++
		}
		time.Sleep(8 * time.Millisecond)
	}
	<-l2Done
	if stallRenders < 2 {
		t.Fatalf("L1 stalled during 30ms L2 rebuild: renders=%d", stallRenders)
	}

	// Transform channel animation on 1500+ scene items <= 420us.
	themeDark.Set(true)
	v.rebuildFrame()
	springVal.Set(200)
	v.rebuildFrame()
	s3GPUs := make([]float64, 0, 20)
	for range 20 {
		rendered, err := v.stepFrame(dt, now)
		now += dt
		if err != nil {
			t.Fatalf("transform anim StepFrame: %v", err)
		}
		if rendered {
			s3GPUs = append(s3GPUs, r.LastGPUDurationUS())
		}
	}
	s3P50 := medianF64(s3GPUs)
	if !benchRaceEnabled && s3P50 > 420.0 {
		t.Fatalf("transform anim GPU p50 = %.2fus > 420us budget", s3P50)
	}

	// Settled idle -> 0 wakeups / renders.
	v.surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerLeave}, now)
	for range 120 {
		rendered, _ := v.stepFrame(dt, now)
		now += dt
		if !rendered && v.surf.ChannelBank().ActiveChannelCount == 0 && v.surf.ChannelBank().ActiveHoverLeases == 0 {
			break
		}
	}
	idleRenders := 0
	for range 60 {
		rendered, err := v.stepFrame(dt, now)
		now += dt
		if err != nil {
			t.Fatalf("idle StepFrame: %v", err)
		}
		if rendered {
			idleRenders++
		}
	}
	if idleRenders != 0 {
		t.Fatalf("idle renders = %d, want 0", idleRenders)
	}
	// Active-tick CPU encode budget on settled 3000-row tree (breathing caret / channel tick).
	activeTickEncs := make([]float64, 0, 15)
	for i := range 15 {
		springVal.Set(float32(201 + i))
		v.rebuildFrame()
		rendered, err := v.stepFrame(dt, now)
		now += dt
		if err != nil || !rendered {
			t.Fatalf("active tick %d failed: rendered=%v err=%v", i, rendered, err)
		}
		activeTickEncs = append(activeTickEncs, r.LastCPUEncodeUS())
	}
	activeTickEncP50 := medianF64(activeTickEncs)
	if !benchRaceEnabled && activeTickEncP50 > 40.0 {
		t.Fatalf("active encode p50 = %.2fus > 40us budget", activeTickEncP50)
	}
	t.Logf("METAL3_PERF HoverRow_3000=%.2fus(wall=%.2fus) SingleCellText_3000=%.2fus(wall=%.2fus) StallL1_renders=%d TransformAnim=%.2fus Idle=%d ActiveEnc=%.2fus",
		hoverP50, hoverWallP50, scGPUP50, scWallP50, stallRenders, s3P50, idleRenders, activeTickEncP50)
}

func TestSpatialPan2400Metal3Performance2560x1600(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 2560x1600 spatial pan Metal 3 benchmark under -short")
	}
	const W, H = 2560, 1600
	r, err := metal.NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	var panVal *State[float32]
	v := newHeadlessView(r, W, H, 1, func(c *Ctx) {
		if panVal == nil {
			panVal = UseState(c, float32(0))
		}
		px := Spring(c, panVal.Get(c), SpringSnappy())
		Col(c).Size(Px(W), Px(H)).Bg(Hex(0x0B1020)).Body(func() {
			// 2,400 spread spatial cards (60 cols x 40 rows, ~1k+ visible) panned via O(1) TransformBuf.
			Box(c).Float().Pos(0, 0).Size(Px(3840), Px(1600)).BindTranslateX(px).Body(func() {
				for i := range 2400 {
					col := float32((i % 60) * 62)
					row := float32((i / 60) * 38)
					cMix := uint32(0x1E293B + ((i * 7) & 0x1F) + (((i * 13) & 0x1F) << 8) + (((i * 23) & 0x3F) << 16))
					Box(c).Float().Pos(col, row).Size(Px(54), Px(30)).Bg(Hex(cMix)).Radius(6)
				}
			})
		})
	}, ViewOptions{DisableTasks: true})

	v.rebuildFrame()
	dt := 8 * time.Millisecond
	now := 16 * time.Millisecond
	// Warm Apple Silicon Metal GPU DVFS clocks with >=80ms of continuous back-to-back GPU frames (no RebuildFrame gaps).
	panVal.Set(1_000_000)
	v.rebuildFrame()
	warmStart := time.Now()
	const dtWarm = time.Millisecond
	for warm := 0; warm < 400 && (warm < 80 || time.Since(warmStart) < 80*time.Millisecond); warm++ {
		if _, err := v.stepFrame(dtWarm, now); err != nil {
			t.Fatalf("spatial pan warmup StepFrame: %v", err)
		}
		now += dtWarm
	}

	panVal.Set(4800)
	v.rebuildFrame()
	rebuildsBefore := v.Dev().Diagnostics().ScopeRebuilds
	s2GPUs := make([]float64, 0, 30)
	for range 30 {
		rendered, err := v.stepFrame(dt, now)
		now += dt
		if err != nil {
			t.Fatalf("spatial pan StepFrame: %v", err)
		}
		if rendered {
			s2GPUs = append(s2GPUs, r.LastGPUDurationUS())
		}
	}
	if len(s2GPUs) == 0 {
		t.Fatalf("spatial pan rendered 0 frames")
	}
	s2P50 := medianF64(s2GPUs)
	if v.Dev().Diagnostics().ScopeRebuilds != rebuildsBefore {
		t.Fatalf("spatial pan must not rebuild L2 scopes")
	}
	t.Logf("METAL3_SPATIAL_PAN SpatialPan2400_GPU=%.2fus (<=250us)", s2P50)
	if !benchRaceEnabled && s2P50 > 250.0 {
		t.Fatalf("spatial pan GPU p50 = %.2fus > 250us budget", s2P50)
	}
}
