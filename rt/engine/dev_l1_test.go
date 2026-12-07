package engine

import (
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

func TestDevL1StateAndCtlCommand(t *testing.T) {
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	rec := probe.NewRecorderMask(probe.MaskAll)
	srv, err := ctl.StartEnv(rec)
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	now := 100 * time.Millisecond
	rt := NewRuntime(RuntimeOptions{Probe: rec})
	defer rt.Close()

	s := NewSurface(SurfaceOptions{
		Runtime:          rt,
		Now:              func() time.Duration { return now },
		NoResidencyTimer: true,
	})
	defer s.Detach()
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  400,
		InitialHeight: 300,
		InitialScale:  2,
		InitialEnv: input.Env{
			Scale:         2,
			Focused:       true,
			RefreshPeriod: time.Second / 120,
		},
	})

	// Populate L0 scene, L1 bindings, motion, hit regions, external textures, materials, PassExport, and scope attributions.
	extTex, _ := rt.Textures.Register(gpu.ExternalTextureDesc{
		Kind:   gpu.ExternalHandleSoftwareBuffer,
		Width:  16,
		Height: 16,
		Format: gpu.TexFormatRGBA8Premul,
	})
	mat, _ := rt.Materials.Register(gpu.MaterialDesc{
		Name:            "dev-l1-shader",
		ExpectsTextures: 1,
		ReadsBackdrop:   true,
		BlendMode:       gpu.MaterialBlendPremul,
		SoftwareFrag:    func(in gpu.CustomFragInput) [4]float32 { return in.Color },
	})

	expLayer, _ := s.Scene().Layers().Alloc(scene.LayerDesc{
		Parent:         0,
		Flags:          scene.LayerVisible | scene.LayerExportTexture,
		Opacity:        1,
		ExportID:       91,
		ClipBounds:     geom.RectF{X: 0, Y: 0, W: 80, H: 40},
		EffectMaterial: mat.ID,
	})
	s.Scene().Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	s.Scene().AllocChunk(expLayer, 1, []scene.Primitive{
		scene.CustomPrimitive(expLayer, mat.ID, 10, 10, 80, 40, [4]float32{}, [4]float32{}, 0, extTex.ID, scene.PackRGBA8(10, 20, 30, 255), 0),
	})

	tok := s.Bindings().AddColorToken([4]float32{0.5, 0.5, 0.5, 1})
	s.Bindings().AddColorBinding(binding.ColorBindingSpec{Target: 1, Base: tok})
	s.Bindings().Scopes.Mark(42)

	spr := s.Motion().AddSpring(motion.SpringSnappy, 0, 100, nil)
	s.Hit().Add(hit.Region{
		NodeID: 77,
		Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40},
		Cursor: input.CursorPointer,
		Flags:  hit.FlagHoverable | hit.FlagFocusable | hit.FlagPressable,
	})

	s.MarkDirty(input.DirtyLayout)
	s.StepFrame(input.SurfaceEvent{Timestamp: now, RefreshPeriod: time.Second / 120})
	s.NoteScopeRebuilt(42, probe.ReasonDirtyScope)

	now = 110 * time.Millisecond
	s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 25, Y: 25, Button: 0, Timestamp: now})

	// Verify DevL1State() directly and via ctl l1 command.
	st := s.DevL1State()
	if st.Surface.Viewport != [2]int{800, 600} || st.Surface.Scale != 2 {
		t.Fatalf("unexpected surface viewport/scale: %+v", st.Surface)
	}
	if st.Surface.ResidencyTier != "active" || st.Surface.LastWakeReason != "motion" {
		t.Fatalf("unexpected residency/wake: %+v", st.Surface)
	}
	if !slices.Equal(st.Surface.PendingScopeIDs, []uint32{42}) || st.Bindings.Tokens != 1 || st.Bindings.Colors != 1 {
		t.Fatalf("unexpected bindings snapshot: %+v", st.Bindings)
	}
	if st.Motion.Springs != 1 || st.Motion.ActiveCount < 1 || len(st.Motion.Tracks) == 0 || st.Motion.Tracks[0].Slot != spr.Slot {
		t.Fatalf("unexpected motion snapshot: %+v", st.Motion)
	}
	if st.Hit.RegionCount != 1 || st.Hit.Focused != 77 || st.Hit.Hovered != 77 || st.Hit.Cursor != "pointer" || !st.Hit.HasPointerPos {
		t.Fatalf("unexpected hit info: %+v", st.Hit)
	}
	if len(st.Hit.RecentInput) == 0 {
		t.Fatalf("expected RecentInput populated, got empty")
	}
	if !st.Probe.Enabled || st.Probe.TotalFrames < 1 || len(st.Probe.Attributions) == 0 || st.Probe.Attributions[0].ScopeID != 42 {
		t.Fatalf("unexpected probe info: %+v", st.Probe)
	}
	if st.Scene.Primitives != 1 || st.Scene.Layers < 1 || st.Scene.Batches < 1 {
		t.Fatalf("unexpected scene info: %+v", st.Scene)
	}
	if !st.GPUIO.Caps.ExternalTexture || !st.GPUIO.Caps.SubtreeExport || !st.GPUIO.Caps.CustomShaders {
		t.Fatalf("unexpected GPUIO caps: %+v", st.GPUIO.Caps)
	}
	if len(st.GPUIO.ExternalTextures) != 1 || st.GPUIO.ExternalTextures[0].ID != extTex.ID ||
		len(st.GPUIO.Materials) != 1 || st.GPUIO.Materials[0].Name != "dev-l1-shader" || !st.GPUIO.Materials[0].ReadsBackdrop ||
		len(st.GPUIO.ExportPasses) != 1 || st.GPUIO.ExportPasses[0].ExportID != 91 ||
		st.GPUIO.CustomPrimCount != 1 || st.GPUIO.LayerEffectPasses != 1 || st.Scene.CustomDraws != 2 {
		t.Fatalf("unexpected GPUIO state: %+v scene=%+v", st.GPUIO, st.Scene)
	}

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cl.Close()

	var viaCtl ctl.L1StateResult
	if err := cl.DoJSON(ctl.CmdL1, &viaCtl); err != nil {
		t.Fatalf("l1 command failed: %v", err)
	}
	if viaCtl.Hit.Focused != 77 || viaCtl.Bindings.Colors != 1 || viaCtl.Scene.Primitives != 1 ||
		len(viaCtl.GPUIO.Materials) != 1 || !viaCtl.GPUIO.Materials[0].ReadsBackdrop ||
		len(viaCtl.GPUIO.ExternalTextures) != 1 || len(viaCtl.GPUIO.ExportPasses) != 1 ||
		viaCtl.GPUIO.LayerEffectPasses != 1 {
		t.Fatalf("unexpected l1 ctl response: %+v", viaCtl)
	}
}

func TestDevL1AXSyncAndTimerWakeAttribution(t *testing.T) {
	rec := probe.NewRecorderMask(probe.MaskAll)
	now := 10 * time.Millisecond
	rt := NewRuntime(RuntimeOptions{Probe: rec})
	defer rt.Close()

	s := NewSurface(SurfaceOptions{
		Runtime:          rt,
		Now:              func() time.Duration { return now },
		NoResidencyTimer: true,
	})
	defer s.Detach()
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  320,
		InitialHeight: 200,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, RefreshPeriod: time.Second / 60},
	})

	// Named timer should show up cleanly in SnapshotTimers and DevL1State.
	fired := 0
	s.AddNamedTimer("heartbeat", 20*time.Millisecond, 20*time.Millisecond, func() {
		fired++
		s.MarkDirty(input.DirtyPaint)
	})
	st := s.DevL1State()
	if len(st.Surface.ActiveTimers) != 1 || st.Surface.ActiveTimers[0].Name != "heartbeat" || st.Surface.ActiveTimers[0].RepeatMS != 20 {
		t.Fatalf("expected active heartbeat timer in L1, got %+v", st.Surface.ActiveTimers)
	}

	// Enable accessibility and flush an AccessSync node set -> AX counters update in L1.
	axSync := NewAccessSync()
	s.SetAccessibility(true)
	axSync.Upsert(input.AccessNode{ID: 1, Role: input.RoleButton, Label: "Play"})
	axSync.SetChildOrder(0, []uint64{1})
	if !axSync.Flush(s) {
		t.Fatal("expected AccessSync.Flush to emit initial reset")
	}
	st = s.DevL1State()
	if !st.Surface.AccessOn || st.Surface.AXNodeCount != 1 || st.Surface.AXLastSyncReason != "reset" || st.Surface.AXLastSyncNS <= 0 {
		t.Fatalf("unexpected AX sync info in L1: %+v", st.Surface)
	}

	// Advance clock past timer deadline, fire EvalTimers, step frame -> FrameRecord.WakeSource == "timer:heartbeat".
	now = 35 * time.Millisecond
	if !s.EvalTimers() || fired != 1 {
		t.Fatalf("expected timer to fire once at 35ms, fired=%d", fired)
	}
	s.StepFrame(input.SurfaceEvent{Timestamp: now, RefreshPeriod: time.Second / 60})
	frames := rec.Recent(nil)
	if len(frames) == 0 || frames[len(frames)-1].WakeSource != "timer:heartbeat" {
		t.Fatalf("expected WakeSource='timer:heartbeat', got %+v", frames)
	}
}
