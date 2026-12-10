//go:build darwin

package rt

import (
	"fmt"
	"math"
	"sort"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

func medianUS(vals []float64) float64 {
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	if len(cp) == 0 {
		return 0
	}
	return cp[len(cp)/2]
}

func buildRowsSnapshot(snapGen uint64, w, h float32, rows int, hoverColor [4]float32) *FrameSnapshot {
	enc := NewEncoder()
	snap := &FrameSnapshot{}
	enc.Begin(snap, snapGen, w, h, 1, [4]float32{0.05, 0.06, 0.08, 1}, true)

	cols := 25
	cellW := (w - 40) / float32(cols)
	cellH := float32(22)
	for i := range rows {
		c := i % cols
		r := i / cols
		x := 20 + float32(c)*cellW
		y := 20 + float32(r%65)*24
		rect := geom.RectF{X: float64(x), Y: float64(y), W: float64(cellW - 4), H: float64(cellH)}
		base := [4]float32{
			float32(20+(i*13)%180) / 255.0,
			float32(30+(i*29)%180) / 255.0,
			float32(50+(i*47)%180) / 255.0,
			1,
		}
		item := enc.FillRect(rect, [4]float32{4, 4, 4, 4}, base, 0, scene.KindRect, 0)
		// Set crisp Item flags matching Exp G/H fast rect path.
		snap.Scene.Items[item.Slot].XFFlags = scene.PackXFFlags(0, scene.FlagOpaqueRect)
		nid := uint64(i + 1)
		enc.AddHit(hit.Region{NodeID: nid, Gen: 1, Bounds: rect, Flags: hit.FlagHoverable | hit.FlagPressable, ZOrder: int32(i), Cursor: input.CursorPointer})
		enc.BindTransientHover(item, nid, 1, 0, base, hoverColor, rect, 420, 36)
	}
	return snap
}

func BenchmarkChannelBank50kIdleHover(b *testing.B) {
	const rows = 50000
	bank := NewChannelBank()
	enc := NewEncoder()
	snap := &FrameSnapshot{}
	enc.Begin(snap, 1, 2560, 1600, 1, [4]float32{0, 0, 0, 1}, true)
	base := [4]float32{0.1, 0.1, 0.1, 1}
	hover := [4]float32{0.3, 0.6, 0.9, 1}
	for i := range rows {
		r := geom.RectF{X: 0, Y: float64((i % 60) * 24), W: 400, H: 22}
		item := enc.FillRect(r, [4]float32{}, base, 0, scene.KindRect, 0)
		enc.BindTransientHover(item, uint64(i+1), 1, 0, base, hover, r, 400, 35)
	}
	work := snap.Scene
	var grid DirtyGrid
	grid.Resize(2560, 1600)
	bank.InstallSnapshot(snap)
	bank.SetHoverTarget(snap, 100, 1)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%60 == 0 {
			bank.SetHoverTarget(snap, uint64(100+(i/60)%10), 1)
		}
		bank.StepAll(time.Millisecond*8, false)
		bank.ApplyToScene(snap, &work, &grid)
		bank.RetireFrame()
	}
}

func TestWave3Section32Metal3Gates2560x1600(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 2560x1600 Wave 3 Metal 3 gate suite under -short")
	}
	const W, H = 2560, 1600
	r, err := metal.NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	surf := NewSurface(r, W, H, 1)
	snap := buildRowsSnapshot(1, W, H, 3000, [4]float32{0.8, 0.4, 0.2, 1})
	b1 := surf.AcquireCommit()
	CommitFromSnapshot(b1, snap, 1)
	surf.PublishCommit(b1)

	now := time.Millisecond * 16
	dt := time.Millisecond * 8
	// Warmup metal PSOs + DVFS.
	for range 25 {
		surf.forceRender = true
		if _, err := surf.StepFrame(dt, now); err != nil {
			t.Fatalf("warmup StepFrame: %v", err)
		}
		now += dt
	}

	measureScenario := func(name string, iters int, stepFn func(i int)) (gpuP50, cpuP50, encP50 float64) {
		gpus := make([]float64, 0, iters)
		cpus := make([]float64, 0, iters)
		encs := make([]float64, 0, iters)
		for i := range iters {
			t0 := time.Now()
			if stepFn != nil {
				stepFn(i)
			}
			rendered, err := surf.StepFrame(dt, now)
			elapsed := float64(time.Since(t0).Nanoseconds()) / 1000.0
			now += dt
			if err != nil {
				t.Fatalf("%s[%d] StepFrame: %v", name, i, err)
			}
			if rendered {
				gpus = append(gpus, r.LastGPUDurationUS())
				cpus = append(cpus, elapsed)
				encs = append(encs, r.LastCPUEncodeUS())
			}
		}
		return medianUS(gpus), medianUS(cpus), medianUS(encs)
	}

	// 1. SingleCell_3000: mutate a single cell's color at 2560x1600 via L1 channel.
	ch := surf.CreateChannel(ChanSpring, 0)
	// Attach direct single-cell channel bind cleanly via new snapshot.
	snap2 := buildRowsSnapshot(2, W, H, 3000, [4]float32{0.8, 0.4, 0.2, 1})
	snap2.ChannelBinds = append(snap2.ChannelBinds, ChannelBind{
		TargetKind: TargetParamColor,
		Channel:    ch,
		ItemSlot:   5,
		FromColor:  [4]float32{0.1, 0.2, 0.3, 1},
		ToColor:    [4]float32{0.9, 0.8, 0.2, 1},
		Bounds:     geom.RectF{X: 520, Y: 20, W: 95, H: 22},
	})
	b2 := surf.AcquireCommit()
	CommitFromSnapshot(b2, snap2, 1)
	surf.PublishCommit(b2)
	_, _ = surf.StepFrame(dt, now)
	now += dt
	for range 10 {
		surf.SetChannel(ch, 0.5)
		_, _ = surf.StepFrame(dt, now)
		now += dt
	}
	scGPU, scCPU, scEnc := measureScenario("SingleCell_3000", 40, func(i int) {
		surf.SetChannel(ch, float32(i%2)*0.9+0.05)
	})

	// 2. HoverRow_3000: transient hover spring animating on 1 row out of 3000.
	surf.HandleEvent(input.SurfaceEvent{
		Kind: input.PointerMove,
		X:    25,
		Y:    25,
	}, now)
	hrGPU, hrCPU, hrEnc := measureScenario("HoverRow_3000", 30, func(i int) {
		// Alternate pointer slightly inside row 0 / row 1 to sustain active spring delta.
		targetRow := 1
		if i%2 == 1 {
			targetRow = 2
		}
		surf.HandleEvent(input.SurfaceEvent{
			Kind: input.PointerMove,
			X:    float64(25 + targetRow*102),
			Y:    30,
		}, now)
	})

	// 3. HoverNav_3000: pointer hover jump across grid.
	hnGPU, hnCPU, hnEnc := measureScenario("HoverNav_3000", 30, func(i int) {
		col := i % 25
		row := (i / 25) % 40
		surf.HandleEvent(input.SurfaceEvent{
			Kind: input.PointerMove,
			X:    float64(24 + col*100),
			Y:    float64(24 + row*24),
		}, now)
	})

	// 4. Studio3: 1500+ scene + active transform animation at 2560x1600.
	snap3 := buildRowsSnapshot(3, W, H, 1500, [4]float32{0.7, 0.5, 0.9, 1})
	animCh := surf.CreateChannel(ChanSpring, 0)
	xfIdx := uint32(1)
	snap3.Scene.Transforms = append(snap3.Scene.Transforms, scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, 1, false))
	snap3.ChannelBinds = append(snap3.ChannelBinds, ChannelBind{
		TargetKind:    TargetTransform2D,
		Channel:       animCh,
		TargetSlot:    xfIdx,
		BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0},
		AxisX:         40,
		Bounds:        geom.RectF{X: 0, Y: 0, W: 300, H: 100},
	})
	b3 := surf.AcquireCommit()
	CommitFromSnapshot(b3, snap3, 1)
	surf.PublishCommit(b3)
	_, _ = surf.StepFrame(dt, now)
	now += dt
	s3GPU, s3CPU, s3Enc := measureScenario("Studio3", 30, func(i int) {
		surf.SetChannel(animCh, float32(math.Sin(float64(i)*0.2))*0.5+0.5)
	})

	// 5. Studio4: Wait until settled, then verify 0 idle wakeups (StepFrame returns rendered=false).
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerLeave}, now)
	for range 150 {
		rendered, err := surf.StepFrame(dt, now)
		now += dt
		if err != nil {
			t.Fatalf("settle StepFrame: %v", err)
		}
		if !rendered {
			break
		}
	}
	idleRenders := 0
	for range 120 {
		rendered, err := surf.StepFrame(dt, now)
		now += dt
		if err != nil {
			t.Fatalf("idle StepFrame: %v", err)
		}
		if rendered {
			idleRenders++
		}
	}

	t.Logf("WAVE3_GATES SingleCell_3000=%.2fus(cpu=%.2fus,enc=%.2fus) HoverRow_3000=%.2fus(cpu=%.2fus,enc=%.2fus) HoverNav_3000=%.2fus(cpu=%.2fus,enc=%.2fus) Studio3=%.2fus(cpu=%.2fus,enc=%.2fus) Studio4_idleRenders=%d",
		scGPU, scCPU, scEnc, hrGPU, hrCPU, hrEnc, hnGPU, hnCPU, hnEnc, s3GPU, s3CPU, s3Enc, idleRenders)

	if !benchRaceEnabled {
		if hrGPU > 165.0 {
			t.Fatalf("HoverRow_3000 GPU p50 %.2fus exceeded 165us gate", hrGPU)
		}
		if hnGPU > 165.0 {
			t.Fatalf("HoverNav_3000 GPU p50 %.2fus exceeded 165us gate", hnGPU)
		}
		if s3GPU > 420.0 {
			t.Fatalf("Studio3 GPU p50 %.2fus exceeded 420us gate", s3GPU)
		}
	}
	if idleRenders != 0 {
		t.Fatalf("Studio4 idle renders = %d, want 0 (0 idle wakeups)", idleRenders)
	}
	_ = fmt.Sprint(scCPU)
}

func BenchmarkChannelBank10kHoverChannel(b *testing.B) {
	const count = 10000
	bank := NewChannelBank()
	enc := NewEncoder()
	snap := &FrameSnapshot{}
	enc.Begin(snap, 1, 1280, 800, 1, [4]float32{0, 0, 0, 1}, true)
	for i := range count {
		ch := bank.Create(ChanSpring, 0)
		enc.BindChannel(ChannelBind{
			TargetKind: TargetHoverChannel, NodeID: uint64(i + 1), NodeGen: 1, Channel: ch,
			SpringStiffness: 380, SpringDamping: 32, SpringMass: 1,
		})
	}
	work := snap.Scene
	var grid DirtyGrid
	grid.Resize(1280, 800)
	bank.InstallSnapshot(snap)
	chain := [3]uint64{100, 50, 1}
	bank.SetHoverChain(snap, chain[:])

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		chain[0] = uint64(100 + (i%50)*3)
		bank.SetHoverChain(snap, chain[:])
		bank.StepAll(8*time.Millisecond, false)
		bank.ApplyToScene(snap, &work, &grid)
	}
}

func BenchmarkSurfacePublishAnchorSnap(b *testing.B) {
	s := NewSurface(nil, 800, 600, 1)
	chAnchor := s.CreateChannel(ChanConst, 0)
	chOther := s.CreateChannel(ChanConst, 0)

	enc := NewEncoder()
	snap := &FrameSnapshot{}
	enc.Begin(snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	xfA := enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, false)
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, Channel: chAnchor, TargetSlot: uint32(xfA),
		BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0}, AxisX: 1,
		Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 24},
	})
	enc.AddAnchor(101, geom.RectF{X: 10, Y: 10, W: 80, H: 24}, 0, true)
	enc.PopTransform()
	xfO := enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, false)
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, Channel: chOther, TargetSlot: uint32(xfO),
		BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0}, AxisX: 1,
		Bounds: geom.RectF{X: 200, Y: 10, W: 80, H: 24},
	})
	enc.PopTransform()

	cb := s.AcquireCommit()
	CommitFromSnapshot(cb, snap, 1)
	s.PublishCommit(cb)
	s.StepFrame(16*time.Millisecond, 16*time.Millisecond)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			s.SetChannel(chAnchor, float32(i&255))
		} else {
			s.SetChannel(chOther, float32(i&255))
		}
		s.StepFrame(8*time.Millisecond, time.Duration(i+2)*8*time.Millisecond)
		if r, ok := s.ResolveAnchor(101); !ok || r.W != 80 {
			b.Fatalf("ResolveAnchor unexpected: %+v ok=%v", r, ok)
		}
	}
}
