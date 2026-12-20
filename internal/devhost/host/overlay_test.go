package host

import (
	"image"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/internal/uibridge"
	"ekesti.dev/etch/ui"
)

type stubDevClient struct {
	cmds []string
}

func (s *stubDevClient) Command(line string) (ctl.Response, error) {
	s.cmds = append(s.cmds, line)
	return ctl.Response{OK: true}, nil
}

func (s *stubDevClient) DoJSON(_ string, _ any) error     { return nil }
func (s *stubDevClient) Capabilities() (ctl.Capabilities, error) {
	return ctl.Capabilities{LiveHost: true}, nil
}
func (s *stubDevClient) Close() error                     { return nil }

func TestOverlayPillErrorDiffScrubInspectorAndPassThrough(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	st := devtools.NewStore(&stubDevClient{})
	st.Nodes = []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 20, Y: 20, W: 240, H: 140}, FlexDir: "col", Gap: 8},
		{ID: 2, Kind: "Box", Parent: 1, Bounds: geom.RectF{X: 28, Y: 28, W: 200, H: 40}, Pad: [4]float32{6, 6, 6, 6}, TestID: "card-1"},
		{ID: 3, Kind: "Box", Parent: 1, Bounds: geom.RectF{X: 28, Y: 76, W: 200, H: 40}, TestID: "card-2"},
	}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: st.Nodes[0], 2: st.Nodes[1], 3: st.Nodes[2]}
	st.NodeChildren = map[uint64][]uint64{1: {2, 3}}
	st.AuditLayout = ctl.AuditLayoutResult{
		Issues: []ctl.LayoutIssue{{Kind: "clip_overflow", Detail: "overflow", NodeID: 3}},
	}
	st.HoveredNodeID.Set(2)
	st.SelectedNodeID.Set(2)
	st.ShowAuditOverlay.Set(true)
	st.TogglePinFlex(1)

	ov.SetStore(st)
	ov.SetAlwaysShowPill(true)
	ov.SetDiffEnabled(true)
	ov.SetDevToolsOpen(true)
	ov.SetPickerActive(true)
	ov.SetDiffBoxes([]DiffBox{
		{Rect: image.Rect(30, 30, 120, 70), Kind: "added"},
		{Rect: image.Rect(40, 90, 160, 130), Kind: "modified"},
	})

	if !ov.Render(720, 480, 1, false, now) {
		t.Fatal("expected Overlay.Render to succeed")
	}
	if ov.view == nil {
		t.Fatal("expected Overlay headless view initialized")
	}
	if rep := uibridge.AuditLayout(ov.view); len(rep.Issues) > 0 {
		t.Fatalf("unexpected Overlay AuditLayout issues: %+v", rep.Issues)
	}

	// Pass-through test: clicking empty canvas top-left should NOT be consumed by Overlay.
	if _, ok := ov.RouteEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: 8, Y: 8, Button: 1}); ok {
		t.Fatal("expected top-left canvas click to pass through Overlay")
	}

	// Trigger Scrub banner and Esc dismiss.
	exited := false
	ov.SetCallbacks(OverlayCallbacks{OnExitScrub: func() { exited = true }})
	ov.SetScrubActive(true)
	ov.Render(720, 480, 1, false, now.Add(16*time.Millisecond))
	if _, ok := ov.RouteEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape}); !ok || !exited {
		t.Fatal("expected Esc to exit scrub mode via Overlay.RouteEvent")
	}

	// Error card modal should intercept canvas clicks and dismiss on Esc.
	dismissed := false
	ov.SetCallbacks(OverlayCallbacks{OnDismiss: func() { dismissed = true }})
	ov.SetError("Build Failed", "syntax error in ui/app.go:42")
	ov.Render(720, 480, 1, false, now.Add(32*time.Millisecond))
	if _, ok := ov.RouteEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 10, Button: 1}); !ok {
		t.Fatal("expected Error Card scrim to intercept pointer events")
	}
	if _, ok := ov.RouteEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape}); !ok || !dismissed {
		t.Fatal("expected Esc to dismiss Error Card")
	}

	// Check software premul alpha overlay compositing produces visible pixels.
	ov.SetBuilding("ui/app.go")
	ov.Render(360, 240, 1, false, now.Add(64*time.Millisecond))
	pix, _, w, ht, ok := ov.ReadbackPixels(nil)
	if !ok || w != 360 || ht != 240 {
		t.Fatalf("ReadbackPixels failed: ok=%v %dx%d", ok, w, ht)
	}
	dst := make([]byte, len(pix))
	blendPremulRGBAOver(dst, pix, len(dst))
	nonZero := 0
	for i := 3; i < len(dst); i += 4 {
		if dst[i] != 0 {
			nonZero++
		}
	}
	if nonZero == 0 {
		t.Fatal("expected non-zero composited alpha pixels from Pill 2.0")
	}
}

func TestOverlayGPUOffscreenExportAndHostComposite(t *testing.T) {
	caps := rt.ProbeHostCaps("auto")
	if caps.Backend == gpu.BackendSoftware || !caps.ExternalTexture {
		t.Skipf("no hardware GPU backend with ExternalTexture available (backend=%v)", caps.Backend)
	}
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()
	ov.SetAlwaysShowPill(true)
	if !ov.Render(400, 300, 2, true, now) {
		t.Fatal("expected GPU Overlay.Render to succeed")
	}
	desc, ok := ov.ExportTexture()
	if !ok || desc.Handle == 0 || desc.Width != 800 || desc.Height != 600 {
		t.Fatalf("expected valid %v ExportOffscreenTexture, got ok=%v desc=%+v", caps.Backend, ok, desc)
	}
	switch caps.Backend {
	case gpu.BackendMetal:
		if desc.Kind != gpu.ExternalHandleIOSurface && desc.Kind != gpu.ExternalHandleMTLTexture {
			t.Fatalf("unexpected Metal handle kind: %v", desc.Kind)
		}
	case gpu.BackendVulkan:
		if desc.Kind != gpu.ExternalHandleVkImage {
			t.Fatalf("unexpected Vulkan handle kind: %v", desc.Kind)
		}
	case gpu.BackendD3D12:
		if desc.Kind != gpu.ExternalHandleDXGIShared {
			t.Fatalf("unexpected D3D12 handle kind: %v", desc.Kind)
		}
	}

	// Verify Host.renderSceneOnMain zero-copy composites the GPU overlay onto an offscreen host GPU renderer.
	hostR, err := rt.NewOffscreenRenderer(backendKindName(caps.Backend), 800, 600, 2)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer(%v): %v", caps.Backend, err)
	}
	defer hostR.Destroy()

	h := &Host{
		renderer:      hostR,
		cachedCaps:    hostR.Caps(),
		hasCachedCaps: true,
		res:           newHostResources(),
		overlay:       ov,
		nowFn:         func() time.Time { return now.Add(16 * time.Millisecond) },
	}
	defer h.res.Textures.Close()

	appScene := &scene.GPUScene{
		LayoutWidth:   400,
		LayoutHeight:  300,
		Scale:         2,
		ClearColor:    [4]float32{0, 0, 1, 1},
		FullPoolDirty: true,
		Transforms:    []scene.TransformGPU{scene.TransformGPUFrom2D(scene.IdentityTransform(), 2, false)},
	}
	if _, _, _, _, _, err := h.renderSceneOnMain(appScene, uint8(scene.CullCPU)); err != nil {
		t.Fatalf("renderSceneOnMain(%v) failed: %v", caps.Backend, err)
	}
	if !h.lastRenderedComposite {
		t.Fatalf("expected Host to zero-copy composite GPU overlay on %v", caps.Backend)
	}
	var pixBuf []byte
	rw, rh, rgba := gpu.ReadbackPixels(hostR, 800, 600, &pixBuf)
	if rw != 800 || rh != 600 || len(rgba) < 800*600*4 {
		t.Fatalf("ReadbackPixels(%v) failed: %dx%d len=%d", caps.Backend, rw, rh, len(rgba))
	}
	nonBlue := 0
	for i := 0; i+3 < len(rgba); i += 4 {
		if rgba[i] > 10 || rgba[i+1] > 10 || rgba[i+2] < 245 {
			nonBlue++
		}
	}
	if nonBlue == 0 {
		t.Fatalf("expected visible GPU-composited Pill 2.0 pixels over blue background on %v", caps.Backend)
	}
}

func TestHostPickerHoverSelectAndEscCancel(t *testing.T) {
	t.Parallel()
	var hovered, selected []uint64
	activeStates := []bool{}
	picker := NewHostPicker(
		func(wx, wy float32) (uint64, string, bool) {
			if wx >= 50 && wy >= 50 {
				return 42, "Card#hero", true
			}
			return 0, "", false
		},
		func(id uint64) { hovered = append(hovered, id) },
		func(id uint64) { selected = append(selected, id) },
		func(active bool) { activeStates = append(activeStates, active) },
	)

	picker.SetActive(true)
	if _, ok := picker.HandleEvent(driver.SurfaceEvent{Kind: input.PointerMove, X: 80, Y: 90}); !ok {
		t.Fatal("expected PointerMove consumed by active HostPicker")
	}
	if len(hovered) == 0 || hovered[len(hovered)-1] != 42 {
		t.Fatalf("expected hover node 42, got %v", hovered)
	}
	if _, ok := picker.HandleEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: 80, Y: 90, Button: 1}); !ok {
		t.Fatal("expected PointerDown consumed by active HostPicker")
	}
	if len(selected) != 1 || selected[0] != 42 || picker.Active() {
		t.Fatalf("expected node 42 selected and picker deactivated; selected=%v active=%v", selected, picker.Active())
	}

	picker.SetActive(true)
	if _, ok := picker.HandleEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape}); !ok || picker.Active() {
		t.Fatal("expected Esc to deactivate HostPicker")
	}
}

func TestOverlayHoverOnlyInspectorSelectDoesNotStickOverlay(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	st := devtools.NewStore(&stubDevClient{})
	st.Nodes = []ui.DevNodeInfo{
		{ID: 1, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 20, W: 160, H: 60}, ScreenBounds: geom.RectF{X: 20, Y: 20, W: 160, H: 60}, Visible: true, TestID: "btn"},
	}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: st.Nodes[0]}
	ov.SetStore(st)
	ov.SetAlwaysShowPill(false)
	ov.SetDevToolsOpen(true)

	// 1. Selecting a node alone (without hover, picker, audit, or pinned flex) must NOT activate the canvas overlay.
	st.SelectNode(1)
	if ov.Active(now) {
		t.Fatal("selecting a node without hover must not activate sticky canvas inspector overlay")
	}

	// 2. Hovering shows inspector HUD; clearing hover turns it off immediately.
	st.HoverNode(1)
	if !ov.Active(now) || !ov.Render(400, 300, 1, false, now) {
		t.Fatal("expected Overlay active & rendered while HoverNode(1) is set")
	}
	hasHUD := false
	for _, n := range ov.view.Dev().TreeSnapshot() {
		if n.TestID == "dev-inspector-hud" {
			hasHUD = true
			break
		}
	}
	if !hasHUD {
		t.Fatal("expected dev-inspector-hud present while hovering node")
	}

	st.HoverNode(0)
	if ov.Active(now) {
		t.Fatal("expected Overlay inactive immediately after clearing HoverNode(0)")
	}
}

func TestOverlayAppendContentBoundsUsesWorkSceneBounds(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	ov.SetAlwaysShowPill(true)
	if !ov.Render(640, 480, 1, false, now) {
		t.Fatal("expected Overlay.Render to succeed")
	}
	rects := ov.AppendContentBounds(nil)
	if len(rects) == 0 {
		t.Fatal("expected non-empty AppendContentBounds for pill with shadow")
	}
	// WorkScene contains blurred drop shadow on the pill; ws.Bounds must be included cleanly.
	ws := uibridge.Surface(ov.view).WorkScene()
	var maxShadowW float64
	for i, it := range ws.Items {
		k, _, _ := scene.UnpackItemKind(it.Kind)
		if k == scene.KindShadow && i < len(ws.Bounds) {
			bw := float64(ws.Bounds[i].LX1 - ws.Bounds[i].LX0)
			if bw > maxShadowW {
				maxShadowW = bw
			}
		}
	}
	if maxShadowW > 0 {
		maxRectW := 0.0
		for _, r := range rects {
			if r.W > maxRectW {
				maxRectW = r.W
			}
		}
		if maxRectW < maxShadowW {
			t.Fatalf("AppendContentBounds max width %.1f < shadow WorkScene bounds width %.1f", maxRectW, maxShadowW)
		}
	}
}

func TestHostTripleBufferOverlayDamageRingRespectsBufferAge(t *testing.T) {
	t.Parallel()
	h := &Host{}
	sc := &scene.GPUScene{
		LayoutWidth:  400,
		LayoutHeight: 300,
		Scale:        1,
		DirtyRects:   []geom.RectF{{X: 1, Y: 1, W: 10, H: 10}},
	}
	r0 := geom.RectF{X: 10, Y: 20, W: 30, H: 12}
	r1 := geom.RectF{X: 80, Y: 20, W: 30, H: 12}
	r2 := geom.RectF{X: 160, Y: 20, W: 30, H: 12}
	h.ovBoundsRing[0] = []geom.RectF{r0}
	h.ovBoundsRing[1] = []geom.RectF{r1}
	h.ovBoundsRing[2] = []geom.RectF{r2}
	h.ovBoundsCursor = 0

	// BufferAge=3 when overlay disappears must union all 3 ring frames into DirtyRects.
	dst := h.appendOverlayHistoryDamage(nil, 3)
	if len(dst) != 3 {
		t.Fatalf("expected all 3 prior overlay damage rects for BufferAge=3, got %d (%+v)", len(dst), dst)
	}
	dst1 := h.appendOverlayHistoryDamage(nil, 1)
	if len(dst1) != 1 || dst1[0] != r2 {
		t.Fatalf("expected only most recent frame r2 for BufferAge=1, got %+v", dst1)
	}
	_ = sc
}

func countNonZeroAlphaInRect(pix []byte, stride, w, h int, rx0, ry0, rx1, ry1 int) int {
	if rx0 < 0 {
		rx0 = 0
	}
	if ry0 < 0 {
		ry0 = 0
	}
	if rx1 > w {
		rx1 = w
	}
	if ry1 > h {
		ry1 = h
	}
	n := 0
	for y := ry0; y < ry1; y++ {
		row := y * stride
		for x := rx0; x < rx1; x++ {
			if pix[row+x*4+3] != 0 {
				n++
			}
		}
	}
	return n
}

func TestOverlayInspectorHighlightVisibleAtOffsetWhereXGeWAndYGeH(t *testing.T) {
	t.Parallel()
	// Build a real ui.View with a target element at (400, 300, 80, 24) where X >= W && Y >= H.
	sr, err := rt.NewOffscreenRenderer("software", 640, 480, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	appView := uibridge.NewHeadlessView(sr, 640, 480, 1, func(c *ui.Ctx) {
		ui.Box(c).W(ui.Px(640)).H(ui.Px(480)).Body(func() {
			ui.Box(c).Absolute().Pos(400, 300).W(ui.Px(80)).H(ui.Px(24)).Bg(ui.Hex(0x336699)).TestID("far-target")
		})
	}, ui.RootOpts{}).(*ui.Root)
	defer appView.Detach()
	appView.Dev().SetDiagnostics(true)
	uibridge.RebuildFrame(appView)
	if _, err := uibridge.StepFrame(appView, 16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("app StepFrame: %v", err)
	}

	snap := appView.Dev().TreeSnapshot()
	var target ui.DevNodeInfo
	for _, n := range snap {
		if n.TestID == "far-target" {
			target = n
			break
		}
	}
	if target.ID == 0 {
		t.Fatal("far-target missing from TreeSnapshot")
	}
	if target.VisibleRect.X < 399 || target.VisibleRect.Y < 299 || target.VisibleRect.W < 79 || target.VisibleRect.H < 23 {
		t.Fatalf("expected surface-space VisibleRect at (400,300,80,24), got %+v", target.VisibleRect)
	}

	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	st := devtools.NewStore(&stubDevClient{})
	st.Nodes = snap
	st.NodeByID = make(map[uint64]ui.DevNodeInfo, len(snap))
	for _, n := range snap {
		st.NodeByID[uint64(n.ID)] = n
	}
	st.HoveredNodeID.Set(uint64(target.ID))

	ov.SetStore(st)
	ov.SetAlwaysShowPill(false)
	ov.SetDevToolsOpen(true)

	if !ov.Render(640, 480, 1, false, now) {
		t.Fatal("expected Overlay.Render to succeed")
	}

	// Verify tooltip HUD is present.
	hasHUD := false
	for _, n := range ov.view.Dev().TreeSnapshot() {
		if n.TestID == "dev-inspector-hud" {
			hasHUD = true
			break
		}
	}
	if !hasHUD {
		t.Fatal("expected dev-inspector-hud tooltip alongside highlight boundary")
	}

	// Verify actual rendered software pixels inside the highlight boundary at (400, 300, 80, 24)!
	pix, stride, w, h, ok := ov.ReadbackPixels(nil)
	if !ok || w != 640 || h != 480 {
		t.Fatalf("ReadbackPixels failed: ok=%v %dx%d", ok, w, h)
	}
	borderTopPx := countNonZeroAlphaInRect(pix, stride, w, h, 400, 300, 480, 302)
	interiorPx := countNonZeroAlphaInRect(pix, stride, w, h, 405, 305, 475, 319)
	if borderTopPx == 0 || interiorPx == 0 {
		t.Fatalf("expected non-zero highlight boundary & fill pixels at (400,300,80,24), got borderTop=%d interior=%d", borderTopPx, interiorPx)
	}

	// Verify legacy unset VisibleRect (empty while Bounds inside viewport) still draws highlight pixels.
	legacy := target
	legacy.VisibleRect = geom.RectF{}
	st.NodeByID[uint64(legacy.ID)] = legacy
	st.HoveredNodeID.Set(0)
	st.HoveredNodeID.Set(uint64(legacy.ID))
	if !ov.Render(640, 480, 1, false, now.Add(16*time.Millisecond)) {
		t.Fatal("expected Overlay.Render to succeed for legacy unset VisibleRect")
	}
	pix2, stride2, w2, h2, ok2 := ov.ReadbackPixels(nil)
	if !ok2 {
		t.Fatal("ReadbackPixels failed for legacy unset VisibleRect")
	}
	if got := countNonZeroAlphaInRect(pix2, stride2, w2, h2, 400, 300, 480, 324); got == 0 {
		t.Fatal("expected non-zero highlight pixels when legacy VisibleRect is empty")
	}

	// Verify In-Window DevTools drawer occlusion consistency:
	// Bottom drawer of height 240 on 640x480 covers y=[240..480], completely occluding target at y=[300..324].
	// Neither a stray tooltip nor a highlight should float on top of the drawer for an occluded node.
	st.NodeByID[uint64(target.ID)] = target
	ov.SetInWindowDrawer(true, ctl.MountConfig{Open: true, Mode: ctl.MountInWindow, Edge: "bottom", Height: 240})
	if !ov.Render(640, 480, 1, false, now.Add(32*time.Millisecond)) {
		t.Fatal("expected Overlay.Render with In-Window drawer to succeed")
	}
	for _, n := range ov.view.Dev().TreeSnapshot() {
		if n.TestID == "dev-inspector-hud" {
			t.Fatalf("expected dev-inspector-hud hidden when hovered node is completely behind In-Window drawer, got %+v", n.Bounds)
		}
	}
}
