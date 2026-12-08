package host

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestHostCtlDisabledZeroOverhead(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		GPUPref: "software",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	defer h.Close()

	if h.CtlAddr() != "" {
		t.Fatalf("expected empty CtlAddr when disabled, got %q", h.CtlAddr())
	}
	if h.bridge != nil || h.xray != nil {
		t.Fatalf("expected nil bridge and xray when CtlAddr is empty")
	}

	// Steady-state maybeCaptureOnMain when disarmed must perform 0 allocations.
	xs := newXrayStore()
	plan := &scene.FramePlan{Viewport: image.Rect(0, 0, 100, 100), Scale: 1}
	allocs := testing.AllocsPerRun(20, func() {
		if xs.maybeCaptureOnMain(plan, 12345) {
			t.Fatal("expected false when disarmed")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on steady-state disarmed xray check, got %v", allocs)
	}
}

func TestXrayStoreRingBufferAndDeepCopyIsolation(t *testing.T) {
	t.Parallel()
	xs := newXrayStore()

	src := scene.FramePlan{
		Viewport: image.Rect(0, 0, 320, 200),
		Scale:    2,
		Layers: []scene.LayerGPU{
			{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible},
		},
		Primitives: []scene.Primitive{
			scene.InlineRectPrimitive(0, 10, 20, 100, 50, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
		},
		Batches: []scene.DrawBatch{
			{Range: scene.SlabRange{Start: 0, Count: 1}, LayerID: 0, Shader: scene.ShaderSDF},
		},
	}

	// One-shot armCapture captures once then disarms.
	xs.armCapture()
	if !xs.maybeCaptureOnMain(&src, 1000) {
		t.Fatal("expected armed maybeCaptureOnMain to capture")
	}
	if xs.maybeCaptureOnMain(&src, 2000) {
		t.Fatal("expected maybeCaptureOnMain to disarm after one-shot capture")
	}

	// Mutate src after capture; captured snapshot must remain isolated.
	src.Primitives[0].Bounds[2] = 999
	src.Layers[0].Opacity = 0.25

	var snap scene.FramePlan
	if !xs.snapshotLatestPlan(&snap) {
		t.Fatal("expected snapshotLatestPlan to return true")
	}
	if snap.Primitives[0].Bounds[2] != 100 || snap.Layers[0].Opacity != 1 {
		t.Fatalf("captured plan aliased source mutations: w=%v opacity=%v", snap.Primitives[0].Bounds[2], snap.Layers[0].Opacity)
	}

	// Fill past capacity (8) to verify bounded ring eviction.
	for i := 2; i <= 12; i++ {
		src.Viewport = image.Rect(0, 0, i*10, 200)
		xs.capture(&src, int64(i)*1000)
	}

	list := xs.list()
	if len(list) != xrayRingCap {
		t.Fatalf("len(list) = %d, want %d", len(list), xrayRingCap)
	}
	if list[0].CaptureID != 5 || list[len(list)-1].CaptureID != 12 {
		t.Fatalf("unexpected ring IDs: first=%d last=%d", list[0].CaptureID, list[len(list)-1].CaptureID)
	}
	last, ok := xs.last()
	if !ok || last.CaptureID != 12 || last.Viewport != [2]int{120, 200} {
		t.Fatalf("unexpected last capture: ok=%v %+v", ok, last)
	}

	xs.clear()
	if len(xs.list()) != 0 {
		t.Fatalf("expected empty list after clear")
	}
	if _, ok := xs.last(); ok {
		t.Fatalf("expected last() == false after clear")
	}
}

func TestBuildFrameCaptureSummaryBreakReasonsAndLayers(t *testing.T) {
	t.Parallel()
	plan := &scene.FramePlan{
		Viewport:         image.Rect(0, 0, 800, 600),
		Scale:            2,
		EarlyZTotalPrims: 3,
		DamageRects:      []image.Rectangle{image.Rect(10, 20, 110, 120)},
		Layers: []scene.LayerGPU{
			{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible},
			{Transform: scene.IdentityTransform(), Opacity: 0.8, Flags: scene.LayerGPUFlagVisible | uint16(scene.ClipScissor), ClipBounds: [4]float32{0, 0, 400, 300}},
			{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible | uint16(scene.ClipScissor), ClipBounds: [4]float32{50, 50, 200, 200}},
			{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible | scene.LayerGPUFlagIsolate},
		},
		Primitives: []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 10, 10, [4]float32{}, 0, 0xFFFFFFFF),
			scene.InlineRectPrimitive(0, 20, 0, 10, 10, [4]float32{}, 0, 0xFFFFFFFF),
			scene.GlyphPrimitive(0, scene.AtlasMask, 0, 30, 0, 8, 12, 0, 0, 8, 12, 0, 0),
			scene.InlineRectPrimitive(1, 0, 0, 50, 50, [4]float32{}, 0, 0xFFFFFFFF),
			scene.InlineRectPrimitive(2, 60, 60, 40, 40, [4]float32{}, 0, 0xFFFFFFFF),
			scene.InlineRectPrimitive(3, 100, 100, 30, 30, [4]float32{}, 0, 0xFFFFFFFF),
		},
		Batches: []scene.DrawBatch{
			{Range: scene.SlabRange{Start: 0, Count: 2}, LayerID: 0, Shader: scene.ShaderSDF, Clip: scene.ClipNone},
			{Range: scene.SlabRange{Start: 2, Count: 1}, LayerID: 0, Shader: scene.ShaderGlyphMask, Clip: scene.ClipNone, AtlasKind: scene.AtlasMask, AtlasPage: 0},
			{Range: scene.SlabRange{Start: 3, Count: 1}, LayerID: 1, Shader: scene.ShaderGlyphMask, Clip: scene.ClipScissor, AtlasKind: scene.AtlasMask, AtlasPage: 0},
			{Range: scene.SlabRange{Start: 4, Count: 1}, LayerID: 2, Shader: scene.ShaderGlyphMask, Clip: scene.ClipScissor, AtlasKind: scene.AtlasMask, AtlasPage: 0},
			{Range: scene.SlabRange{Start: 5, Count: 1}, LayerID: 3, Shader: scene.ShaderGlyphMask, Clip: scene.ClipScissor, AtlasKind: scene.AtlasMask, AtlasPage: 0},
		},
		Passes: []scene.PassNode{
			{Kind: scene.PassIsolate, LayerID: 3, Blend: scene.BlendMultiply, OpStart: 0, OpCount: 1},
			{Kind: scene.PassRoot, LayerID: 0, Blend: scene.BlendNormal, OpStart: 1, OpCount: 1},
		},
		PassOps: []scene.PassOp{
			{Kind: scene.OpDrawBatches, BatchStart: 4, BatchCount: 1, Blend: scene.BlendMultiply},
			{Kind: scene.OpDrawBatches, BatchStart: 0, BatchCount: 4, Blend: scene.BlendNormal},
		},
	}

	sum := buildFrameCaptureSummary(7, 9999, plan)
	if sum.CaptureID != 7 || sum.TimestampNS != 9999 {
		t.Fatalf("unexpected ID/ts: %+v", sum)
	}
	if sum.Viewport != [2]int{800, 600} || sum.Scale != 2 || sum.PrimCount != 6 || sum.BatchCount != 5 || sum.LayerCount != 4 || sum.EarlyZPrims != 3 {
		t.Fatalf("unexpected summary counts: %+v", sum)
	}
	if len(sum.DamageRects) != 1 || sum.DamageRects[0] != (ctl.Rect{X: 10, Y: 20, W: 100, H: 100}) {
		t.Fatalf("unexpected damage rects: %+v", sum.DamageRects)
	}
	if sum.Layers[0].PrimCount != 3 || sum.Layers[1].Clip != "scissor" || !sum.Layers[0].Visible {
		t.Fatalf("unexpected layer summaries: %+v", sum.Layers)
	}
	if sum.IndirectSkipReason != "passes_active" {
		t.Fatalf("expected IndirectSkipReason=passes_active, got %q", sum.IndirectSkipReason)
	}

	wantReasons := []string{"initial", "kind_change", "clip_change", "layer_change", "blend_change"}
	for i, want := range wantReasons {
		if sum.Batches[i].BreakReason != want {
			t.Fatalf("batch[%d].BreakReason = %q, want %q", i, sum.Batches[i].BreakReason, want)
		}
	}

	// Verify finer-grained break reasons (atlas_page_change, flags_change, slab_non_contiguous) and IndirectActive summary.
	planDetailed := &scene.FramePlan{
		Flags: scene.PlanHasIndirect | scene.PlanHasOpaqueEarlyZ,
		IndirectGroups: []scene.IndirectGroup{
			{Shader: scene.ShaderGlyphMask, Count: 4},
		},
		Batches: []scene.DrawBatch{
			{Range: scene.SlabRange{Start: 0, Count: 2}, LayerID: 0, Shader: scene.ShaderGlyphMask, AtlasKind: scene.AtlasMask, AtlasPage: 0},
			{Range: scene.SlabRange{Start: 2, Count: 1}, LayerID: 0, Shader: scene.ShaderGlyphMask, AtlasKind: scene.AtlasMask, AtlasPage: 1},
			{Range: scene.SlabRange{Start: 3, Count: 1}, LayerID: 0, Shader: scene.ShaderGlyphMask, AtlasKind: scene.AtlasMask, AtlasPage: 1, Flags: scene.BatchFlagOpaque},
			{Range: scene.SlabRange{Start: 10, Count: 1}, LayerID: 0, Shader: scene.ShaderGlyphMask, AtlasKind: scene.AtlasMask, AtlasPage: 1, Flags: scene.BatchFlagOpaque},
		},
	}
	sumDet := buildFrameCaptureSummary(8, 10000, planDetailed)
	if !sumDet.EarlyZActive || !sumDet.IndirectActive || sumDet.IndirectGroups != 1 || sumDet.IndirectSkipReason != "" {
		t.Fatalf("unexpected EarlyZ/Indirect flags: %+v", sumDet)
	}
	wantDet := []string{"initial", "atlas_page_change", "flags_change", "slab_non_contiguous"}
	for i, want := range wantDet {
		if sumDet.Batches[i].BreakReason != want {
			t.Fatalf("detailed batch[%d].BreakReason = %q, want %q", i, sumDet.Batches[i].BreakReason, want)
		}
	}
}

func TestExplainPixelPaintOrderTransformClipAndEarlyZ(t *testing.T) {
	t.Parallel()
	plan := &scene.FramePlan{
		Viewport: image.Rect(0, 0, 200, 200),
		Scale:    2,
		Layers: []scene.LayerGPU{
			{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible},
			{Transform: scene.TranslateTransform(10, 10), Opacity: 0.5, Flags: scene.LayerGPUFlagVisible | uint16(scene.ClipScissor), ClipBounds: [4]float32{0, 0, 30, 30}},
			{Transform: scene.IdentityTransform(), Opacity: 1, Flags: 0}, // hidden layer
		},
		Params: []scene.ParamEntry{
			{},
			{Color: [4]float32{1, 0, 0, 1}},
		},
		Primitives: []scene.Primitive{
			// idx 0: background [0,0,100,100], inline blue, early-z
			scene.InlineRectPrimitive(0, 0, 0, 100, 100, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
			// idx 1: translated by (10,10) -> world [10,10,50,50], clipped to [0,0,30,30]
			scene.RectPrimitive(1, 0, 0, 50, 50, [4]float32{}, 0, 1, 0),
			// idx 2: hidden layer
			scene.InlineRectPrimitive(2, 0, 0, 100, 100, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
		},
		Batches: []scene.DrawBatch{
			{Range: scene.SlabRange{Start: 0, Count: 1}, LayerID: 0, Shader: scene.ShaderSDF},
			{Range: scene.SlabRange{Start: 1, Count: 1}, LayerID: 1, Shader: scene.ShaderSDF},
		},
		EarlyZBatches: []scene.DrawBatch{
			{Range: scene.SlabRange{Start: 0, Count: 1}, LayerID: 0, Shader: scene.ShaderSDF},
		},
	}

	const w, h = 200, 200
	stride := w * 4
	pix := make([]byte, stride*h)
	// Query DIP (40, 40) -> pixel (80, 80) at scale=2.
	off := 80*stride + 80*4
	pix[off+0] = 40
	pix[off+1] = 200
	pix[off+2] = 110
	pix[off+3] = 255

	res := explainPixel(40, 40, plan, pix, stride, w, h, 2)
	if res.RGBA != [4]uint8{40, 200, 110, 255} || res.Hex != "#28C86EFF" {
		t.Fatalf("unexpected pixel color: rgba=%v hex=%q", res.RGBA, res.Hex)
	}
	if len(res.Primitives) != 2 {
		t.Fatalf("expected 2 covering primitives (hidden layer excluded), got %d: %+v", len(res.Primitives), res.Primitives)
	}
	p0, p1 := res.Primitives[0], res.Primitives[1]
	if p0.Index != 0 || !p0.EarlyZ || p0.Clipped || p0.ColorHex != "#0A141EFF" {
		t.Fatalf("unexpected p0: %+v", p0)
	}
	if p1.Index != 1 || p1.EarlyZ || !p1.Clipped || p1.Bounds != (ctl.Rect{X: 10, Y: 10, W: 50, H: 50}) || p1.ColorHex != "#FF0000FF" {
		t.Fatalf("unexpected p1: %+v", p1)
	}
}

func startMockUpstreamServer(t *testing.T, rec *probe.Recorder, extra map[string]ctl.RawCommandHandler) *ctl.Server {
	t.Helper()
	srv, err := ctl.ListenWithOptions("127.0.0.1:0", rec, ctl.ServerOptions{
		DisableGlobals: true,
		Commands:       extra,
	})
	if err != nil {
		t.Fatalf("start upstream ctl server: %v", err)
	}
	return srv
}

func TestBridgeEndToEndCommandsProxyAndRestartResilience(t *testing.T) {
	// Ensure global commands do NOT leak into Process A when DisableGlobals is true.
	unregGlobal := ctl.RegisterCommand("leaked-global", func(_ []string) (any, error) {
		return map[string]bool{"leaked": true}, nil
	})
	defer unregGlobal()

	upRec := probe.NewRecorder(true)
	upRec.SetMask(probe.MaskAll)
	upRec.Record(probe.FrameRecord{
		Timestamp:   100 * time.Millisecond,
		FrameBudget: 16 * time.Millisecond,
		Total:       25 * time.Millisecond,
		Draws:       4,
		Instances:   12,
		Phases: [probe.PhaseCount]time.Duration{
			probe.PhaseBuild:      3 * time.Millisecond,
			probe.PhaseLayout:     5 * time.Millisecond,
			probe.PhaseCommit:     1 * time.Millisecond,
			probe.PhaseCompile:    2 * time.Millisecond,
			probe.PhaseGPUEncode:  4 * time.Millisecond,
			probe.PhaseGPUPresent: 2 * time.Millisecond,
		},
	})

	upSrv1 := startMockUpstreamServer(t, upRec, map[string]ctl.RawCommandHandler{
		"pick": func(args []string, _ string) (any, error) {
			return []map[string]any{
				{"id": 42, "test_id": "primary-btn", "label": "Save"},
				{"id": 1, "test_id": "root", "label": ""},
			}, nil
		},
		"tree": func(_ []string, _ string) (any, error) {
			return map[string]string{"gen": "B1"}, nil
		},
	})
	upAddr := upSrv1.Addr()

	tmpDir := t.TempDir()
	mockB := mock.New()
	mockB.AttachedPanelSupported = true

	h, err := New(Config{
		Backend:         mockB,
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upAddr,
		SHMDir:          tmpDir,
		GPUPref:         "software",
		AppName:         "BridgeTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErrCh := make(chan error, 1)
	go func() { hostErrCh <- h.Run() }()
	defer func() {
		h.Quit()
		<-hostErrCh
	}()

	// Attach Process B client and render a solid green frame.
	cb := client.NewBackend(h.Addr())
	ready := make(chan error, 1)
	cbDone := make(chan struct{})
	go func() {
		defer close(cbDone)
		ah := &clientAppHandler{readyCh: ready}
		if err := cb.Init(ah, driver.AppOptions{Name: "BridgeClient"}); err != nil {
			ready <- err
			return
		}
		_ = cb.Run()
	}()
	if err := <-ready; err != nil {
		t.Fatalf("client.Init: %v", err)
	}
	defer func() {
		cb.Quit()
		<-cbDone
	}()

	var rr gpu.Renderer
	winReady := make(chan error, 1)
	clientOnMain(cb, func() {
		w, err := cb.NewWindow(&driver.WindowOptions{
			Title:   "BridgeWin",
			Width:   200,
			Height:  160,
			Surface: true,
			Opacity: 1,
		}, &clientWinHandler{st: &testAppState{}, width: 200, height: 160})
		if err != nil {
			winReady <- err
			return
		}
		rr, err = w.Surface().(driver.RendererProvider).OpenRenderer("auto")
		if err != nil {
			winReady <- err
			return
		}
		w.Show()
		winReady <- nil
	})
	if err := <-winReady; err != nil {
		t.Fatalf("client window: %v", err)
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 10, 10, 120, 100, [4]float32{}, 0, scene.PackRGBA8(40, 200, 110, 255)),
	})
	plan := sc.Compile(image.Rect(0, 0, 200, 160), 1, 0)
	if _, err := rr.Render(plan, gpu.Resources{}); err != nil {
		t.Fatalf("client Render: %v", err)
	}
	if err := cb.StatePut("scroll.y", []byte(`{"y":42}`)); err != nil {
		t.Fatalf("StatePut: %v", err)
	}

	// Wait for Process A to receive the frame & state vault entry.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		keys, _ := h.StateVaultStats()
		if h.hasAppFrame.Load() && keys == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !h.hasAppFrame.Load() {
		t.Fatal("host did not receive initial app frame")
	}

	// Connect via ctl.Client to Process A's unified CtlAddr.
	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial(%s): %v", h.CtlAddr(), err)
	}
	defer cli.Close()

	// 1. Capabilities
	caps, err := cli.Capabilities()
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.LiveHost || !caps.AttachedPanel || !caps.FrameCapture || !caps.ExplainPixel || !caps.StateVault {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	for _, wantCmd := range []string{ctl.CmdPixel, ctl.CmdXray, ctl.CmdJank, ctl.CmdVault, ctl.CmdMount} {
		if !slices.Contains(caps.Commands, wantCmd) {
			t.Fatalf("capabilities missing command %q: %+v", wantCmd, caps.Commands)
		}
	}

	// 2. xray now / last / list / clear / arm
	var capSum ctl.FrameCaptureSummary
	if err := cli.DoJSON("xray now", &capSum); err != nil {
		t.Fatalf("xray now: %v", err)
	}
	if capSum.CaptureID != 1 || capSum.PrimCount != 1 || capSum.BatchCount != 1 {
		t.Fatalf("unexpected xray now summary: %+v", capSum)
	}
	var lastSum ctl.FrameCaptureSummary
	if err := cli.DoJSON("xray last", &lastSum); err != nil || lastSum.CaptureID != 1 {
		t.Fatalf("xray last: err=%v %+v", err, lastSum)
	}
	var capList []ctl.FrameCaptureSummary
	if err := cli.DoJSON("xray list", &capList); err != nil || len(capList) != 1 {
		t.Fatalf("xray list: err=%v len=%d", err, len(capList))
	}

	// Arm one-shot capture and render a second frame through Process B -> Process A.
	var armResp map[string]bool
	if err := cli.DoJSON("xray arm", &armResp); err != nil || !armResp["armed"] {
		t.Fatalf("xray arm: err=%v resp=%+v", err, armResp)
	}
	sc.AllocChunk(0, 2, []scene.Primitive{
		scene.InlineRectPrimitive(0, 20, 20, 40, 40, [4]float32{}, 0, scene.PackRGBA8(40, 200, 110, 255)),
	})
	plan2 := sc.Compile(image.Rect(0, 0, 200, 160), 1, 1)
	if _, err := rr.Render(plan2, gpu.Resources{}); err != nil {
		t.Fatalf("client Render 2: %v", err)
	}
	armDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(armDeadline) {
		if err := cli.DoJSON("xray last", &lastSum); err == nil && lastSum.CaptureID == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if lastSum.CaptureID != 2 || lastSum.PrimCount != 2 {
		t.Fatalf("expected armed one-shot capture #2 with PrimCount=2, got %+v", lastSum)
	}

	// 3. pixel (L0 pixel + primitive + L2 pick enrichment)
	var px ctl.ExplainPixelResult
	if err := cli.DoJSON("pixel 50 50", &px); err != nil {
		t.Fatalf("pixel: %v", err)
	}
	if px.RGBA != [4]uint8{40, 200, 110, 255} || px.Hex != "#28C86EFF" {
		t.Fatalf("pixel RGBA/Hex = %v %q, want [40 200 110 255] #28C86EFF", px.RGBA, px.Hex)
	}
	if len(px.Primitives) != 2 || px.Primitives[0].Kind != "rect" || px.Primitives[1].Kind != "rect" {
		t.Fatalf("pixel primitives = %+v, want 2 covering rects", px.Primitives)
	}
	if !slices.Equal(px.L2HitIDs, []uint64{42, 1}) || px.L2TopTestID != "primary-btn" || px.L2TopLabel != "Save" {
		t.Fatalf("pixel L2 enrichment = ids=%v testid=%q label=%q", px.L2HitIDs, px.L2TopTestID, px.L2TopLabel)
	}

	// 4. jank bundle
	var jb ctl.JankBundleResult
	if err := cli.DoJSON("jank bundle 5", &jb); err != nil {
		t.Fatalf("jank bundle: %v", err)
	}
	if jb.ThresholdMS != 16 || len(jb.Frames) != 1 || jb.Frames[0].BuildNS != int64(3*time.Millisecond) || jb.Frames[0].CaptureID != 2 {
		t.Fatalf("unexpected jank bundle: %+v", jb)
	}

	// 5. vault list / clear
	var vRes vaultStatusResult
	if err := cli.DoJSON("vault list", &vRes); err != nil {
		t.Fatalf("vault list: %v", err)
	}
	if vRes.KeyCount != 1 || !slices.Equal(vRes.Keys, []string{"scroll.y"}) {
		t.Fatalf("unexpected vault list: %+v", vRes)
	}
	if err := cli.DoJSON("vault clear", &vRes); err != nil || !vRes.Cleared || vRes.KeyCount != 0 {
		t.Fatalf("unexpected vault clear: err=%v %+v", err, vRes)
	}
	if keys, _ := h.StateVaultStats(); keys != 0 {
		t.Fatalf("expected 0 vault keys after clear, got %d", keys)
	}

	// 6. mount get / set
	var mc ctl.MountConfig
	if err := cli.DoJSON("mount get", &mc); err != nil {
		t.Fatalf("mount get: %v", err)
	}
	if mc.Mode != ctl.MountAttachedPanel {
		t.Fatalf("expected default attached_panel when supported, got %+v", mc)
	}
	if err := cli.DoJSON(`mount set {"mode":"detached_window","open":true,"width":480,"height":720}`, &mc); err != nil {
		t.Fatalf("mount set: %v", err)
	}
	if mc.Mode != ctl.MountDetachedWindow || !mc.Open || mc.Width != 480 {
		t.Fatalf("unexpected updated mount: %+v", mc)
	}
	if resp, err := cli.Command(`mount set {"mode":"invalid"}`); err != nil || resp.OK {
		t.Fatalf("expected invalid mount mode to fail, err=%v resp=%+v", err, resp)
	}

	// 7. Proxy to B1, B1->B2 restart on new socket (SetUpstreamCtlAddr) + same address redial!
	var treeResp map[string]string
	if err := cli.DoJSON("tree", &treeResp); err != nil || treeResp["gen"] != "B1" {
		t.Fatalf("proxied tree B1: err=%v resp=%+v", err, treeResp)
	}
	// Global command must NOT be handled on Process A even when upstream is running (since upstream has DisableGlobals: true).
	if resp, err := cli.Command("leaked-global"); err != nil || resp.OK {
		t.Fatalf("expected leaked-global to be rejected, err=%v resp=%+v", err, resp)
	}

	// Simulate B1 dying -> upstream offline returns clean error.
	_ = upSrv1.Close()
	if resp, err := cli.Command("tree"); err != nil || resp.OK {
		t.Fatalf("expected clean error response when upstream is offline, err=%v resp=%+v", err, resp)
	}

	// Simulate B2 starting on a new address and updating via SetUpstreamCtlAddr (plus redial on B2).
	upSrv2 := startMockUpstreamServer(t, upRec, map[string]ctl.RawCommandHandler{
		"tree": func(_ []string, _ string) (any, error) {
			return map[string]string{"gen": "B2"}, nil
		},
	})
	defer upSrv2.Close()
	h.SetUpstreamCtlAddr(upSrv2.Addr())

	if err := cli.DoJSON("tree", &treeResp); err != nil || treeResp["gen"] != "B2" {
		t.Fatalf("proxied tree B2 after SetUpstreamCtlAddr: err=%v resp=%+v", err, treeResp)
	}

	// Simulate B2 restart at the exact same address without calling SetUpstreamCtlAddr.
	sameAddr := "127.0.0.1:0"
	if runtime.GOOS != "windows" {
		sockDir, err := os.MkdirTemp("/tmp", "ebx-")
		if err != nil {
			t.Fatalf("MkdirTemp /tmp: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		sameAddr = filepath.Join(sockDir, "b.sock")
	}
	srvUnix1, err := ctl.ListenWithOptions(sameAddr, nil, ctl.ServerOptions{
		DisableGlobals: true,
		Commands: map[string]ctl.RawCommandHandler{
			"tree": func(_ []string, _ string) (any, error) { return map[string]string{"gen": "U1"}, nil },
		},
	})
	if err != nil {
		t.Fatalf("listen sameAddr U1: %v", err)
	}
	sameAddr = srvUnix1.Addr()
	h.SetUpstreamCtlAddr(sameAddr)
	if err := cli.DoJSON("tree", &treeResp); err != nil || treeResp["gen"] != "U1" {
		t.Fatalf("proxied tree U1: err=%v resp=%+v", err, treeResp)
	}
	_ = srvUnix1.Close()

	srvUnix2, err := ctl.ListenWithOptions(sameAddr, nil, ctl.ServerOptions{
		DisableGlobals: true,
		Commands: map[string]ctl.RawCommandHandler{
			"tree": func(_ []string, _ string) (any, error) { return map[string]string{"gen": "U2"}, nil },
		},
	})
	if err != nil {
		t.Fatalf("listen sameSock U2: %v", err)
	}
	defer srvUnix2.Close()

	// Cached upCli detects broken U1 conn and transparently redials U2!
	if err := cli.DoJSON("tree", &treeResp); err != nil || treeResp["gen"] != "U2" {
		t.Fatalf("proxied tree U2 after same-addr restart: err=%v resp=%+v", err, treeResp)
	}

	// Concurrent stress test under -race across multiple clients.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			c, err := ctl.Dial(h.CtlAddr())
			if err != nil {
				t.Errorf("worker %d dial: %v", id, err)
				return
			}
			defer c.Close()
			for i := range 5 {
				var tr map[string]string
				if err := c.DoJSON("tree", &tr); err != nil || tr["gen"] != "U2" {
					t.Errorf("worker %d iter %d tree: err=%v tr=%+v", id, i, err, tr)
				}
				var p ctl.ExplainPixelResult
				if err := c.DoJSON("pixel 50 50", &p); err != nil || p.Hex != "#28C86EFF" {
					t.Errorf("worker %d iter %d pixel: err=%v p=%+v", id, i, err, p)
				}
				var fc ctl.FrameCaptureSummary
				if err := c.DoJSON("xray now", &fc); err != nil || fc.PrimCount != 2 {
					t.Errorf("worker %d iter %d xray: err=%v fc=%+v", id, i, err, fc)
				}
			}
		}(g)
	}
	wg.Wait()

	// Verify xray clear + jank bundle when upstream is offline.
	if err := cli.DoJSON("xray clear", &map[string]any{}); err != nil {
		t.Fatalf("xray clear: %v", err)
	}
	h.SetUpstreamCtlAddr("")
	if err := cli.DoJSON("jank bundle", &jb); err != nil {
		t.Fatalf("jank bundle offline: %v", err)
	}
	if len(jb.Frames) != 0 {
		t.Fatalf("expected 0 jank bundle frames after clear & upstream offline, got %+v", jb.Frames)
	}
}

func TestBridgeDevMountRejectsAttachedPanelWhenUnsupported(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	mockB.AttachedPanelSupported = false

	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		CtlAddr: "127.0.0.1:0",
		GPUPref: "software",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	defer h.Close()

	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cli.Close()

	caps, err := cli.Capabilities()
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if caps.AttachedPanel {
		t.Fatalf("expected AttachedPanel=false when backend does not support it")
	}
	if resp, err := cli.Command(`mount set {"mode":"attached_panel","open":true}`); err != nil {
		t.Fatalf("mount set command err: %v", err)
	} else if resp.OK {
		t.Fatalf("expected attached_panel set to fail when unsupported, got OK")
	}

	var mc ctl.MountConfig
	if err := cli.DoJSON("mount get", &mc); err != nil {
		t.Fatalf("mount get: %v", err)
	}
	if mc.Mode != ctl.MountInWindow {
		t.Fatalf("expected default mode %q, got %q", ctl.MountInWindow, mc.Mode)
	}
	_ = fmt.Sprintf("%v", mc)
}

func TestXrayAutoCaptureCooldownUserClearedAndLazyList(t *testing.T) {
	t.Parallel()
	xs := newXrayStore()
	plan := &scene.FramePlan{
		Viewport: image.Rect(0, 0, 200, 120),
		Scale:    1,
		Layers:   []scene.LayerGPU{{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible}},
		Primitives: []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 50, 50, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
		},
	}

	// First autoCaptureJankOnMain succeeds; immediate second call within 250ms is skipped.
	base := int64(1_000_000_000)
	if !xs.autoCaptureJankOnMain(plan, base) {
		t.Fatal("expected first autoCaptureJankOnMain to capture")
	}
	if xs.autoCaptureJankOnMain(plan, base+int64(100*time.Millisecond)) {
		t.Fatal("expected cooldown (<250ms) to skip second autoCaptureJankOnMain")
	}
	if !xs.autoCaptureJankOnMain(plan, base+int64(250*time.Millisecond)) {
		t.Fatal("expected autoCaptureJankOnMain after 250ms cooldown to capture")
	}
	if got := len(xs.list()); got != 2 {
		t.Fatalf("expected 2 captures, got %d", got)
	}

	// clear() sets userCleared=true; armCapture/capture/autoCapture clear it.
	xs.clear()
	if !xs.userCleared.Load() {
		t.Fatal("expected userCleared=true after clear")
	}
	xs.armCapture()
	if xs.userCleared.Load() {
		t.Fatal("expected userCleared=false after armCapture")
	}
	xs.clear()
	if !xs.autoCaptureJankOnMain(plan, base+int64(600*time.Millisecond)) {
		t.Fatal("expected autoCaptureJankOnMain after cooldown to succeed")
	}
	if xs.userCleared.Load() {
		t.Fatal("expected userCleared=false after autoCaptureJankOnMain")
	}
}

func TestBridgeL1StateMergeLazyListAndEnrichedJankBundle(t *testing.T) {
	upRec := probe.NewRecorder(true)
	upRec.SetMask(probe.MaskAll)
	upRec.Record(probe.FrameRecord{
		Frame:         7,
		Timestamp:     100 * time.Millisecond,
		FrameBudget:   16 * time.Millisecond,
		Total:         22 * time.Millisecond,
		Wake:          probe.WakeInput,
		DirtyMask:     uint8(content.DirtyTree | content.DirtyLayout),
		RebuiltScopes: 4,
		RootRebuild:   true,
		ResidencyTier: uint8(gpu.ResidencyTier1A),
		Draws:         3,
		Instances:     19,
		ClipTiers:     [4]uint16{2, 1, 0, 0},
		UploadedBytes: 4096,
		DamageRects:   2,
		BlurPasses:    1,
		FullDamage:    true,
		Phases: [probe.PhaseCount]time.Duration{
			probe.PhaseInput:      1 * time.Millisecond,
			probe.PhaseAnimate:    2 * time.Millisecond,
			probe.PhaseBuild:      4 * time.Millisecond,
			probe.PhaseLayout:     9 * time.Millisecond,
			probe.PhaseCommit:     1 * time.Millisecond,
			probe.PhaseCompile:    2 * time.Millisecond,
			probe.PhaseGPUEncode:  2 * time.Millisecond,
			probe.PhaseGPUPresent: 1 * time.Millisecond,
			probe.PhaseAccess:     500 * time.Microsecond,
		},
	})
	upRec.RecordScope(7, 101, probe.ReasonDirtyScope)
	upRec.RecordScope(7, 202, probe.ReasonStateMutation)

	upSrv := startMockUpstreamServer(t, upRec, map[string]ctl.RawCommandHandler{
		ctl.CmdL1: func(_ []string, _ string) (any, error) {
			return ctl.L1StateResult{
				TimestampNS: 123456,
				Surface: ctl.L1SurfaceInfo{
					ResidencyTier:  "active",
					LastWakeReason: "input",
					FrameSeq:       7,
				},
				Pacer: ctl.L1PacerInfo{TargetHz: 120, Frames: 7},
				// Scene.Primitives == 0 so bridge merges live host appPlan Scene stats.
			}, nil
		},
	})
	defer upSrv.Close()

	mockB := mock.New()
	h, err := New(Config{
		Backend:         mockB,
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		SHMDir:          t.TempDir(),
		GPUPref:         "software",
		AppName:         "L1BridgeTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErr := make(chan error, 1)
	go func() { hostErr <- h.Run() }()
	defer func() {
		h.Quit()
		<-hostErr
	}()

	cb := client.NewBackend(h.Addr())
	ready := make(chan error, 1)
	cbDone := make(chan struct{})
	go func() {
		defer close(cbDone)
		if err := cb.Init(&clientAppHandler{readyCh: ready}, driver.AppOptions{Name: "L1BridgeClient"}); err != nil {
			ready <- err
			return
		}
		_ = cb.Run()
	}()
	if err := <-ready; err != nil {
		t.Fatalf("client.Init: %v", err)
	}
	defer func() {
		cb.Quit()
		<-cbDone
	}()

	var rr gpu.Renderer
	winReady := make(chan error, 1)
	clientOnMain(cb, func() {
		w, err := cb.NewWindow(&driver.WindowOptions{
			Title:   "L1Win",
			Width:   240,
			Height:  180,
			Surface: true,
			Opacity: 1,
		}, &clientWinHandler{st: &testAppState{}, width: 240, height: 180})
		if err != nil {
			winReady <- err
			return
		}
		rr, err = w.Surface().(driver.RendererProvider).OpenRenderer("auto")
		if err != nil {
			winReady <- err
			return
		}
		w.Show()
		winReady <- nil
	})
	if err := <-winReady; err != nil {
		t.Fatalf("client window: %v", err)
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 10, 10, 80, 60, [4]float32{}, 0, scene.PackRGBA8(40, 200, 110, 255)),
		scene.InlineRectPrimitive(0, 20, 20, 40, 40, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
	})
	plan := sc.Compile(image.Rect(0, 0, 240, 180), 1, 0)
	if _, err := rr.Render(plan, gpu.Resources{}); err != nil {
		t.Fatalf("client Render: %v", err)
	}

	dl := time.Now().Add(5 * time.Second)
	for time.Now().Before(dl) && !h.hasAppFrame.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if !h.hasAppFrame.Load() {
		t.Fatal("host did not receive app frame")
	}

	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cli.Close()

	// 1. Capabilities advertises L1.
	caps, err := cli.Capabilities()
	if err != nil || !caps.L1State || !slices.Contains(caps.Commands, ctl.CmdL1) {
		t.Fatalf("unexpected L1State capability: err=%v caps=%+v", err, caps)
	}

	// 2. l1 proxies upstream and merges live host Scene stats.
	var l1 ctl.L1StateResult
	if err := cli.DoJSON(ctl.CmdL1, &l1); err != nil {
		t.Fatalf("l1: %v", err)
	}
	if l1.Surface.FrameSeq != 7 || l1.Pacer.TargetHz != 120 {
		t.Fatalf("unexpected upstream l1 fields: %+v", l1)
	}
	if l1.Scene.Primitives != 2 || l1.Scene.Batches != 1 || l1.Scene.Layers < 1 {
		t.Fatalf("expected merged host appPlan Scene stats, got %+v", l1.Scene)
	}

	// 3. Lazy initial capture on xray list; clear keeps subsequent list empty.
	var capList []ctl.FrameCaptureSummary
	if err := cli.DoJSON("xray list", &capList); err != nil {
		t.Fatalf("xray list: %v", err)
	}
	if len(capList) != 1 || capList[0].PrimCount != 2 {
		t.Fatalf("expected lazy initial capture with PrimCount=2, got %+v", capList)
	}
	if err := cli.DoJSON("xray clear", &map[string]any{}); err != nil {
		t.Fatalf("xray clear: %v", err)
	}
	if err := cli.DoJSON("xray list", &capList); err != nil {
		t.Fatalf("xray list after clear: %v", err)
	}
	if len(capList) != 0 {
		t.Fatalf("expected empty xray list after clear, got %+v", capList)
	}

	// 4. Enriched jank bundle populates all fields, ScopeIDs, Cause, and auto-L0 capture.
	var jb ctl.JankBundleResult
	if err := cli.DoJSON("jank bundle 5", &jb); err != nil {
		t.Fatalf("jank bundle: %v", err)
	}
	if len(jb.Frames) != 1 {
		t.Fatalf("expected 1 jank frame, got %+v", jb)
	}
	jf := jb.Frames[0]
	if jf.Frame != 7 || jf.WakeReason != "input" || jf.ResidencyTier != "tier1a" || !jf.RootRebuild || !jf.FullDamage {
		t.Fatalf("unexpected enriched jank metadata: %+v", jf)
	}
	if !slices.Equal(jf.DirtyMask, []string{"layout", "tree"}) || jf.RebuiltScopes != 4 {
		t.Fatalf("unexpected jank dirty mask / scopes: %+v", jf)
	}
	if jf.InputNS == 0 || jf.AnimateNS == 0 || jf.AccessNS == 0 || jf.UploadedBytes != 4096 || jf.DamageRects != 2 || jf.BlurPasses != 1 || jf.ClipTiers != [4]uint16{2, 1, 0, 0} {
		t.Fatalf("unexpected jank phase/gpu fields: %+v", jf)
	}
	if !slices.Equal(jf.ScopeIDs, []uint32{101, 202}) {
		t.Fatalf("expected ScopeIDs=[101 202], got %v", jf.ScopeIDs)
	}
	if jf.Cause == "" || jf.CaptureID == 0 {
		t.Fatalf("expected non-empty Cause and auto CaptureID, got cause=%q capture_id=%d", jf.Cause, jf.CaptureID)
	}
}

func TestCheckFramePlanIntegrityAndAuditParity(t *testing.T) {
	t.Parallel()
	// 1. Integrity checker catches OOB batch ranges, OOB PrimIndices, missing atlas page, and NaN rect.
	badPrim := scene.InlineRectPrimitive(0, 0, 0, 10, 10, [4]float32{}, 0, 0xFFFFFFFF)
	badPrim.Bounds[0] = float32(math.NaN())
	badPlan := &scene.FramePlan{
		Layers: []scene.LayerGPU{
			{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible},
		},
		Primitives: []scene.Primitive{badPrim},
		Batches: []scene.DrawBatch{
			{Range: scene.SlabRange{Start: 0, Count: 5}, LayerID: 0, Shader: scene.ShaderGlyphMask, AtlasKind: scene.AtlasMask, AtlasPage: 0},
		},
		IndirectGroups: []scene.IndirectGroup{
			{Start: 0, Count: 3},
		},
		PrimIndices: []uint32{99},
	}
	issues := checkFramePlanIntegrity(badPlan, gpu.Resources{})
	joined := strings.Join(issues, "\n")
	for _, wantSub := range []string{"non-finite bounds", "exceeds prims", "missing MaskAtlas", "exceeds prim_indices", "prim_indices[0]=99"} {
		if !strings.Contains(joined, wantSub) {
			t.Fatalf("expected integrity issue %q, got:\n%s", wantSub, joined)
		}
	}

	// 2. Host audit parity RPC succeeds with OK=true on valid rendered plan.
	h, _, _ := newTestHostWithWindow(t, Config{
		AppName:        "AuditParity",
		GPUPref:        "software",
		CtlAddr:        "127.0.0.1:0",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Audit", Width: 160, Height: 120})
	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("Dial host ctl: %v", err)
	}
	defer func() { _ = cli.Close() }()

	h.onMainSync(func() {
		h.appPlan = scene.FramePlan{
			Viewport: image.Rect(0, 0, 160, 120),
			Scale:    1,
			Layers: []scene.LayerGPU{
				{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible},
			},
			Primitives: []scene.Primitive{
				scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(20, 40, 80, 255)),
			},
			Batches: []scene.DrawBatch{
				{Range: scene.SlabRange{Start: 0, Count: 1}, LayerID: 0, Shader: scene.ShaderSDF},
			},
		}
		h.hasAppFrame.Store(true)
	})

	var res ctl.AuditParityResult
	if err := cli.DoJSON(ctl.CmdAudit+" parity", &res); err != nil {
		t.Fatalf("audit parity RPC: %v", err)
	}
	if !res.OK || !res.PixelChecked || res.MaxDelta != 0 || res.TotalPixels != 160*120 {
		t.Fatalf("unexpected audit parity result: %+v", res)
	}

	// 3. Normal xray capture when upstream has 0 janks must NOT synthesize fake 0ms jank bundle entries,
	// and EarlyZ skip reason must be populated when EarlyZ is inactive.
	var capSum ctl.FrameCaptureSummary
	if err := cli.DoJSON("xray now", &capSum); err != nil {
		t.Fatalf("xray now: %v", err)
	}
	if capSum.EarlyZActive || capSum.EarlyZSkipReason == "" {
		t.Fatalf("expected inactive EarlyZ with populated skip reason, got %+v", capSum)
	}
	var jb ctl.JankBundleResult
	if err := cli.DoJSON("jank bundle", &jb); err != nil {
		t.Fatalf("jank bundle: %v", err)
	}
	if len(jb.Frames) != 0 {
		t.Fatalf("expected 0 jank-bundle frames when only normal captures exist, got %+v", jb.Frames)
	}

	// 4. Host timing split recorded in Process A is surfaced in `frames` and `jank bundle`.
	h.recordHostTiming(ctl.HostFrameTiming{
		FrameSeq:          99,
		HostDecodeNS:      120000,
		HostRenderAppNS:   850000,
		HostPresentNS:     340000,
		HostQueueWaitNS:   45000,
		HostDraws:         4,
		HostInstances:     18,
		DevToolsContended: true,
	})
	var hostFrames []struct {
		Frame uint64               `json:"Frame"`
		Host  *ctl.HostFrameTiming `json:"host"`
	}
	if err := cli.DoJSON("frames", &hostFrames); err != nil {
		t.Fatalf("frames: %v", err)
	}
	if len(hostFrames) != 1 || hostFrames[0].Frame != 99 || hostFrames[0].Host == nil || hostFrames[0].Host.HostRenderAppNS != 850000 || !hostFrames[0].Host.DevToolsContended {
		t.Fatalf("expected host timing split in frames output, got %+v", hostFrames)
	}
}
