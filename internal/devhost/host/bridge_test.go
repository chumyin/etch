package host

import (
	"math"
	"path/filepath"
	"testing"

	"ekesti.dev/etch/internal/devhost/proto"
	"ekesti.dev/etch/internal/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/rt/probe"
	"ekesti.dev/etch/internal/rt/probe/ctl"
)

func newTestLiveHost(t *testing.T, upstream string) (*Host, *ctl.Client) {
	t.Helper()
	h, err := New(Config{
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upstream,
		GPUPref:         "software",
		ShowDiff:        true,
	})
	if err != nil {
		t.Fatalf("New host: %v", err)
	}
	t.Cleanup(func() { h.Quit() })

	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	return h, cli
}

func sampleScenePacket(seq uint64) proto.FramePacket {
	var pkt proto.FramePacket
	pkt.Header.FrameSeq = seq
	pkt.Header.LayoutWidth = 200
	pkt.Header.LayoutHeight = 120
	pkt.Header.Scale = 1
	pkt.Scene.LayoutWidth = 200
	pkt.Scene.LayoutHeight = 120
	pkt.Scene.Scale = 1
	pkt.Scene.ClearColor = [4]float32{0.1, 0.1, 0.12, 1}
	pkt.Scene.Transforms = []scene.TransformGPU{
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, 1, false),
	}
	pkt.Scene.Items = []scene.Item{
		{
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			Geom:    [4]float32{10, 10, 80, 40},
			Color0:  [4]float32{0.8, 0.2, 0.3, 1},
			ClipIdx: scene.ClipNone,
		},
		{
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			Geom:    [4]float32{30, 20, 40, 20},
			Color0:  [4]float32{0.2, 0.7, 0.4, 1},
			ClipIdx: scene.ClipNone,
		},
	}
	pkt.Scene.Bounds = []scene.CullBounds{
		{LX0: 10, LY0: 10, LX1: 90, LY1: 50},
		{LX0: 30, LY0: 20, LX1: 70, LY1: 40},
	}
	pkt.Scene.Spans = []scene.SpanDesc{
		{FirstItem: 0, ItemCount: 2, LayerOpIdx: -1, DepthBiasPassA: true},
	}
	pkt.DevItemToNode = []uint64{101, 202}
	return pkt
}

func TestCtlBridgeCapabilitiesVaultMountAndCapture(t *testing.T) {
	recUp := probe.NewRecorderMask(probe.MaskAll)
	upSrv, err := ctl.ListenWithOptions("127.0.0.1:0", recUp, ctl.ServerOptions{
		Commands: map[string]ctl.RawCommandHandler{
			"pick": func(_ []string, _ string) (any, error) {
				return map[string]any{
					"hit":     true,
					"node_id": 202,
					"node": map[string]any{
						"id":      202,
						"test_id": "hero-btn",
						"label":   "Launch",
					},
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("upstream Listen: %v", err)
	}
	t.Cleanup(func() { _ = upSrv.Close() })

	h, cli := newTestLiveHost(t, upSrv.Addr())

	caps, err := cli.Capabilities()
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.LiveHost || !caps.FrameCapture || !caps.ExplainPixel || !caps.StateVault || !caps.Screenshot || !caps.Chain || !caps.Rules {
		t.Fatalf("unexpected caps: %+v", caps)
	}

	// StateVault list & clear.
	_ = h.vault.Put("counter", []byte("42"))
	var vs vaultStatusResult
	if err := cli.DoJSON("vault list", &vs); err != nil {
		t.Fatalf("vault list: %v", err)
	}
	if vs.KeyCount != 1 || len(vs.Keys) != 1 || vs.Keys[0] != "counter" {
		t.Fatalf("unexpected vault list: %+v", vs)
	}
	if err := cli.DoJSON("vault clear", &vs); err != nil {
		t.Fatalf("vault clear: %v", err)
	}
	if vs.KeyCount != 0 || !vs.Cleared {
		t.Fatalf("expected cleared vault: %+v", vs)
	}

	// Mount validation.
	if resp, err := cli.Command(`mount set {"mode":"attached_panel"}`); err != nil || resp.OK {
		t.Fatalf("expected attached_panel rejection when unsupported, resp=%+v err=%v", resp, err)
	}
	var mc ctl.MountConfig
	if err := cli.DoJSON(`mount set {"mode":"detached_window","open":true,"width":480,"height":700}`, &mc); err != nil {
		t.Fatalf("mount set detached: %v", err)
	}
	if mc.Mode != ctl.MountDetachedWindow || !mc.Open || mc.Width != 480 {
		t.Fatalf("unexpected mount config: %+v", mc)
	}

	// Feed a rendered frame through Host.
	pkt := sampleScenePacket(7)
	raw := proto.EncodeETCHFRM2(&pkt)
	ack, ok := h.handleFrame(proto.FrameReady{WinID: 1, Slot: -1, ByteLen: uint32(len(raw)), FrameSeq: 7}, raw)
	if !ok || ack.FrameSeq != 7 {
		t.Fatalf("handleFrame failed: ok=%v ack=%+v", ok, ack)
	}

	// Xray & Capture.
	var sum ctl.FrameCaptureSummary
	if err := cli.DoJSON("xray now", &sum); err != nil {
		t.Fatalf("xray now: %v", err)
	}
	if sum.CaptureID == 0 || sum.ItemCount != 2 || sum.SpanCount != 1 {
		t.Fatalf("unexpected capture summary: %+v", sum)
	}
	var dump ctl.FrameCaptureDump
	if err := cli.DoJSON("xray dump", &dump); err != nil {
		t.Fatalf("xray dump: %v", err)
	}
	if len(dump.Items) != 2 || dump.Items[1].NodeID != 202 {
		t.Fatalf("unexpected xray dump items: %+v", dump.Items)
	}

	// Scrub & Exit.
	var scrubResp map[string]any
	if err := cli.DoJSON("capture scrub 1 1 1", &scrubResp); err != nil {
		t.Fatalf("capture scrub: %v", err)
	}
	if scrubResp["scrubbing"] != true {
		t.Fatalf("expected scrubbing=true: %+v", scrubResp)
	}
	slicedItems, _ := runOnMainResult(h, func() int {
		return len(h.scrubScene.Items)
	})
	if slicedItems != 1 {
		t.Fatalf("scrubbed items = %d, want 1", slicedItems)
	}
	if err := cli.DoJSON("capture exit", &scrubResp); err != nil {
		t.Fatalf("capture exit: %v", err)
	}

	// Export .etch-snap.
	snapPath := filepath.Join(t.TempDir(), "trace.etch-snap")
	if _, err := cli.Command("capture export " + snapPath); err != nil {
		t.Fatalf("capture export: %v", err)
	}

	// ExplainPixel + upstream L2 attribution.
	var px ctl.ExplainPixelResult
	if err := cli.DoJSON("pixel 40 30", &px); err != nil {
		t.Fatalf("pixel: %v", err)
	}
	if px.RGBA[3] == 0 || len(px.Primitives) == 0 || px.L2TopTestID != "hero-btn" {
		t.Fatalf("unexpected pixel result: %+v", px)
	}

	// Screenshot --inline.
	var shot ctl.ScreenshotResult
	if err := cli.DoJSON("screenshot --inline", &shot); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	if shot.Bytes == 0 || shot.PNGBase64 == "" || shot.FullWidth != 200 || shot.FullHeight != 120 {
		t.Fatalf("unexpected screenshot result: %+v", shot)
	}

	// Audit parity.
	var parity ctl.AuditParityResult
	if err := cli.DoJSON("audit parity", &parity); err != nil {
		t.Fatalf("audit parity: %v", err)
	}
	if !parity.OK || len(parity.IntegrityIssues) != 0 {
		t.Fatalf("unexpected parity result: %+v", parity)
	}

	// Upstream jank bundle enriched with HostFrameTiming.
	recUp.Record(probe.FrameRecord{Seq: 7, Frame: 7, Total: 20_000_000, FrameBudget: 16_000_000, ItemCount: 2})
	var jb ctl.JankBundleResult
	if err := cli.DoJSON("jank bundle --limit 4", &jb); err != nil {
		t.Fatalf("jank bundle: %v", err)
	}
	if len(jb.Frames) != 1 || jb.Frames[0].Host == nil || jb.Frames[0].Host.FrameSeq != 7 {
		t.Fatalf("expected HostFrameTiming attached to jank entry: %+v", jb.Frames)
	}

	// Host CmdInput click/key/type dispatch and transient curPkt.Resources cleanup.
	var clickRes, keyRes, typeRes ctl.InputActionResult
	if err := cli.DoJSON("input click 40 30", &clickRes); err != nil {
		t.Fatalf("input click: %v", err)
	}
	if clickRes.Action != "click" || clickRes.Events != 3 {
		t.Fatalf("unexpected click result: %+v", clickRes)
	}
	if err := cli.DoJSON("input key cmd+f", &keyRes); err != nil {
		t.Fatalf("input key: %v", err)
	}
	if keyRes.Action != "key" || keyRes.Events != 2 {
		t.Fatalf("unexpected key result: %+v", keyRes)
	}
	if err := cli.DoJSON(`input type "hello"`, &typeRes); err != nil {
		t.Fatalf("input type: %v", err)
	}
	if typeRes.Action != "type" || typeRes.Text != "hello" || typeRes.Events != 15 {
		t.Fatalf("unexpected type result: %+v", typeRes)
	}
	resEmpty := false
	_ = h.runOnMainSafe(func() {
		resEmpty = len(h.curPkt.Resources.Images) == 0 && len(h.curPkt.Resources.Pages) == 0 && len(h.curPkt.Resources.Textures) == 0
	})
	if !resEmpty {
		t.Fatal("expected curPkt.Resources to be cleared after ApplyResourcesWithOffset")
	}
}

func TestCheckSceneIntegrityKindGlyphRunFloat32Count(t *testing.T) {
	sc := &scene.GPUScene{
		Glyphs: make([]scene.GlyphInst, 2),
		Items: []scene.Item{
			{
				Kind:    scene.PackItemKind(scene.KindGlyphRun, 0, 0),
				Param:   [4]float32{math.Float32frombits(0), float32(2), 1, 0},
				ClipIdx: scene.ClipNone,
			},
		},
		Spans: []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1}},
	}
	if issues := CheckSceneIntegrity(sc, nil); len(issues) != 0 {
		t.Fatalf("expected valid KindGlyphRun float32(2) count to produce 0 issues, got %v", issues)
	}
	sc.Items[0].Param[1] = float32(5)
	if issues := CheckSceneIntegrity(sc, nil); len(issues) == 0 {
		t.Fatal("expected out-of-bounds KindGlyphRun count float32(5) to report an integrity issue")
	}

	// Composited scene + plan with overlay span appended validates with 0 issues.
	comp := &scene.GPUScene{
		Items:  []scene.Item{{ClipIdx: scene.ClipNone}, {ClipIdx: scene.ClipNone}},
		Spans:  []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1}, {FirstItem: 1, ItemCount: 1, LayerOpIdx: -1}},
		Bounds: make([]scene.CullBounds, 2),
	}
	compPlan := &gpu.RDGPlan{
		Passes: []gpu.RDGPass{{Kind: gpu.RDGPassMainRender, SpanStart: 0, SpanCount: 2, TargetIdx: -1}},
	}
	if issues := CheckSceneIntegrity(comp, compPlan); len(issues) != 0 {
		t.Fatalf("expected composited plan with overlay span to pass CheckSceneIntegrity, got %v", issues)
	}
}

func TestBridgeHighlightCommand(t *testing.T) {
	b, err := newCtlBridge(nil, shortSocketAddr(t), "", nil)
	if err != nil {
		t.Fatalf("newCtlBridge: %v", err)
	}
	defer b.Close()

	resp := b.srv.ExecCommand("highlight 42")
	if !resp.OK {
		t.Fatalf("highlight 42 failed: %+v", resp)
	}
	resp = b.srv.ExecCommand("highlight clear")
	if !resp.OK {
		t.Fatalf("highlight clear failed: %+v", resp)
	}
	resp = b.srv.ExecCommand("highlight bogus")
	if resp.OK {
		t.Fatalf("expected invalid highlight id to fail, got %+v", resp)
	}
}
