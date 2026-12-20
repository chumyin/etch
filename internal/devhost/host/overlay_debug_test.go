package host

import (
	"sync"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/rt/probe"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/internal/uibridge"
	"ekesti.dev/etch/ui"
)

func workSceneRectItems(ov *Overlay) []geom.RectF {
	if ov == nil || ov.view == nil || uibridge.Surface(ov.view) == nil {
		return nil
	}
	ws := uibridge.Surface(ov.view).WorkScene()
	out := make([]geom.RectF, 0, len(ws.Items))
	for _, sp := range ws.Spans {
		end := min(int(sp.FirstItem+sp.ItemCount), len(ws.Items))
		for i := int(sp.FirstItem); i < end; i++ {
			it := ws.Items[i]
			k, _, _ := scene.UnpackItemKind(it.Kind)
			if k != scene.KindRect || it.Geom[2] <= 0 || it.Geom[3] <= 0 {
				continue
			}
			out = append(out, geom.RectF{
				X: float64(it.Geom[0]),
				Y: float64(it.Geom[1]),
				W: float64(it.Geom[2]),
				H: float64(it.Geom[3]),
			})
		}
	}
	return out
}

func TestOverlayDebugActiveAndNeedsAnimationModes(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	st := devtools.NewStore(&stubDevClient{})
	st.Nodes = []ui.DevNodeInfo{
		{ID: 1, Kind: "Box", ScopeID: 7, Visible: true, HitTarget: true, Bounds: geom.RectF{X: 20, Y: 20, W: 140, H: 60}, ScreenBounds: geom.RectF{X: 20, Y: 20, W: 140, H: 60}},
		{ID: 2, Kind: "Box", ScopeID: 9, Visible: true, Bounds: geom.RectF{X: 200, Y: 40, W: 120, H: 50}, ScreenBounds: geom.RectF{X: 200, Y: 40, W: 120, H: 50}},
	}
	ov.SetStore(st)
	ov.SetAlwaysShowPill(false)

	// 1. off / none / "" -> inactive, 0 Hz.
	for _, offMode := range []string{"off", "none", ""} {
		_ = st.SetOverlayMask(offMode)
		if ov.Active(now) {
			t.Fatalf("mode %q: expected Active=false", offMode)
		}
		if ov.NeedsAnimation(now) {
			t.Fatalf("mode %q: expected NeedsAnimation=false", offMode)
		}
	}

	// 2. damage: active immediately, 0 Hz before any frame damage, animates while fading, sleeps after TTL.
	_ = st.SetOverlayMask("damage")
	if !ov.Active(now) {
		t.Fatal("damage: expected Active=true")
	}
	if ov.NeedsAnimation(now) {
		t.Fatal("damage: expected NeedsAnimation=false with no active flashes")
	}
	ov.RecordFrameDamage([]geom.RectF{{X: 10, Y: 10, W: 80, H: 40}}, 640, 480, now)
	if !ov.NeedsAnimation(now.Add(100 * time.Millisecond)) {
		t.Fatal("damage: expected NeedsAnimation=true while flash is fading")
	}
	if !ov.Render(640, 480, 1, false, now.Add(100*time.Millisecond)) {
		t.Fatal("damage: expected Render=true")
	}
	if !ov.NeedsAnimation(now.Add(damageFlashTTL - time.Millisecond)) {
		t.Fatal("damage: expected NeedsAnimation=true just before TTL")
	}
	if ov.NeedsAnimation(now.Add(damageFlashTTL + time.Millisecond)) {
		t.Fatal("damage: expected NeedsAnimation=false (0 Hz) after TTL expiry")
	}
	if !ov.Active(now.Add(damageFlashTTL + time.Millisecond)) {
		t.Fatal("damage: expected Active=true while mode remains enabled")
	}

	// 3. layout: active, static 0 Hz (NeedsAnimation=false even after Render).
	_ = st.SetOverlayMask("layout")
	if !ov.Active(now) {
		t.Fatal("layout: expected Active=true")
	}
	if !ov.Render(640, 480, 1, false, now) {
		t.Fatal("layout: expected Render=true")
	}
	if ov.NeedsAnimation(now) {
		t.Fatal("layout: expected NeedsAnimation=false (static 0 Hz)")
	}

	// 4. hits: active, static 0 Hz (NeedsAnimation=false even after Render).
	_ = st.SetOverlayMask("hits")
	if !ov.Active(now) {
		t.Fatal("hits: expected Active=true")
	}
	if !ov.Render(640, 480, 1, false, now) {
		t.Fatal("hits: expected Render=true")
	}
	if ov.NeedsAnimation(now) {
		t.Fatal("hits: expected NeedsAnimation=false (static 0 Hz)")
	}

	// 5. rebuilds: 0 Hz when no scopes, animates when new Seq arrives, sleeps at 0 Hz after TTL,
	//    re-triggers on newer Seq and on post-reload Seq reset.
	_ = st.SetOverlayMask("rebuilds")
	if !ov.Active(now) {
		t.Fatal("rebuilds: expected Active=true")
	}
	if ov.NeedsAnimation(now) {
		t.Fatal("rebuilds: expected NeedsAnimation=false with no recent scopes")
	}
	st.Xray.RecentScopes = []ctl.ScopeAttributionOut{
		{Seq: 10, ScopeID: 7, Reason: probe.ReasonStateMutation},
	}
	if !ov.NeedsAnimation(now.Add(50 * time.Millisecond)) {
		t.Fatal("rebuilds: expected NeedsAnimation=true after new scope rebuild")
	}
	if !ov.Render(640, 480, 1, false, now.Add(50*time.Millisecond)) {
		t.Fatal("rebuilds: expected Render=true")
	}
	afterRebTTL := now.Add(50*time.Millisecond + rebuildFlashTTL + time.Millisecond)
	if ov.NeedsAnimation(afterRebTTL) {
		t.Fatal("rebuilds: expected NeedsAnimation=false (0 Hz) after rebuild TTL")
	}
	// Newer Seq flashes again.
	st.Xray.RecentScopes = append(st.Xray.RecentScopes, ctl.ScopeAttributionOut{
		Seq: 11, ScopeID: 9, Reason: probe.ReasonDirtyScope,
	})
	if !ov.NeedsAnimation(afterRebTTL.Add(10 * time.Millisecond)) {
		t.Fatal("rebuilds: expected NeedsAnimation=true for newer Seq 11")
	}
	afterReb2 := afterRebTTL.Add(10*time.Millisecond + rebuildFlashTTL + time.Millisecond)
	if ov.NeedsAnimation(afterReb2) {
		t.Fatal("rebuilds: expected NeedsAnimation=false after Seq 11 TTL")
	}
	// Reload Seq reset (maxSeq < lastSeenScopeSeq) flashes cleanly again.
	st.Xray.RecentScopes = []ctl.ScopeAttributionOut{
		{Seq: 1, ScopeID: 7, Reason: probe.ReasonDirtyScope},
	}
	if !ov.NeedsAnimation(afterReb2.Add(10 * time.Millisecond)) {
		t.Fatal("rebuilds: expected NeedsAnimation=true after Seq counter reset")
	}

	// 6. all: active, animates while damage/rebuild flashes live, sleeps at 0 Hz once faded.
	_ = st.SetOverlayMask("all")
	tAll := afterReb2.Add(20 * time.Millisecond)
	ov.RecordFrameDamage(nil, 640, 480, tAll) // full-damage frame
	if !ov.Active(tAll) || !ov.NeedsAnimation(tAll) {
		t.Fatal("all: expected Active=true and NeedsAnimation=true with active flashes")
	}
	if !ov.Render(640, 480, 1, false, tAll) {
		t.Fatal("all: expected Render=true")
	}
	if ov.NeedsAnimation(tAll.Add(rebuildFlashTTL + time.Millisecond)) {
		t.Fatal("all: expected NeedsAnimation=false (0 Hz) once damage & rebuild flashes expire")
	}

	// 7. Switching back to off clears flashes and deactivates overlay immediately.
	_ = st.SetOverlayMask("off")
	if ov.Active(tAll) || ov.NeedsAnimation(tAll) {
		t.Fatal("off: expected Active=false and NeedsAnimation=false after disabling overlay")
	}
}

func TestOverlayRecordFrameDamageRingAndZeroOverheadOff(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	st := devtools.NewStore(&stubDevClient{})
	ov.SetStore(st)

	rects := []geom.RectF{{X: 12, Y: 24, W: 64, H: 32}}

	// When off (or non-damage modes), RecordFrameDamage must be a zero-alloc no-op.
	for _, mode := range []string{"off", "none", "", "layout", "hits", "rebuilds"} {
		_ = st.SetOverlayMask(mode)
		allocs := testing.AllocsPerRun(50, func() {
			ov.RecordFrameDamage(rects, 640, 480, now)
		})
		if allocs != 0 {
			t.Fatalf("mode %q: RecordFrameDamage allocated %.1f times, want 0", mode, allocs)
		}
		ov.mu.Lock()
		n := len(ov.damageFlashes)
		ov.mu.Unlock()
		if n != 0 {
			t.Fatalf("mode %q: expected 0 damage flashes recorded, got %d", mode, n)
		}
	}

	// When damage is active: captures partial rects (copied, not aliased), full-damage flag, and bounds ring cap.
	_ = st.SetOverlayMask("damage")
	src := []geom.RectF{{X: 10, Y: 20, W: 50, H: 30}}
	ov.RecordFrameDamage(src, 640, 480, now)
	src[0].X = 999 // mutate caller slice to verify copy isolation

	ov.RecordFrameDamage(nil, 640, 480, now.Add(10*time.Millisecond))

	ov.mu.Lock()
	if len(ov.damageFlashes) != 2 {
		ov.mu.Unlock()
		t.Fatalf("expected 2 damage flashes, got %d", len(ov.damageFlashes))
	}
	if ov.damageFlashes[0].fullDamage || len(ov.damageFlashes[0].rects) != 1 || ov.damageFlashes[0].rects[0].X != 10 {
		ov.mu.Unlock()
		t.Fatalf("unexpected first damage flash: %+v", ov.damageFlashes[0])
	}
	if !ov.damageFlashes[1].fullDamage || len(ov.damageFlashes[1].rects) != 0 {
		ov.mu.Unlock()
		t.Fatalf("expected fullDamage=true on empty DirtyRects, got %+v", ov.damageFlashes[1])
	}
	ov.mu.Unlock()

	// Exceed per-frame rect cap and ring cap.
	many := make([]geom.RectF, maxDamageRectsFrame+10)
	for i := range many {
		many[i] = geom.RectF{X: float64(i * 4), Y: 0, W: 3, H: 3}
	}
	for i := 0; i < maxDamageFlashCap+10; i++ {
		ov.RecordFrameDamage(many, 640, 480, now.Add(time.Duration(i)*time.Millisecond))
	}
	ov.mu.Lock()
	ringLen := len(ov.damageFlashes)
	lastRects := len(ov.damageFlashes[ringLen-1].rects)
	ov.mu.Unlock()
	if ringLen != maxDamageFlashCap {
		t.Fatalf("expected ring capped at %d, got %d", maxDamageFlashCap, ringLen)
	}
	if lastRects != maxDamageRectsFrame {
		t.Fatalf("expected per-frame rects capped at %d, got %d", maxDamageRectsFrame, lastRects)
	}
}

func TestOverlayDebugSingleCanvasRenderAndAppVPClip(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	const (
		vpW      = 640
		vpH      = 480
		drawerH  = 180
		appMaxY  = vpH - drawerH // 300 DIPs
	)

	// Build a tree with >512 nodes (including visible inside appVP, extending past appVP,
	// hit targets, pass-through targets, hidden nodes, and scoped nodes).
	nodes := make([]ui.DevNodeInfo, 0, 560)
	// Node 1: interactive hit target strictly inside appVP.
	nodes = append(nodes, ui.DevNodeInfo{
		ID: 1, Kind: "Box", ScopeID: 42, Visible: true, HitTarget: true,
		Bounds: geom.RectF{X: 24, Y: 24, W: 120, H: 48}, ScreenBounds: geom.RectF{X: 24, Y: 24, W: 120, H: 48},
	})
	// Node 2: pass-through box (must NOT render in hits mode).
	nodes = append(nodes, ui.DevNodeInfo{
		ID: 2, Kind: "Box", Visible: true, HitTarget: true, PassThrough: true,
		Bounds: geom.RectF{X: 180, Y: 24, W: 100, H: 48}, ScreenBounds: geom.RectF{X: 180, Y: 24, W: 100, H: 48},
	})
	// Node 3: visible node straddling the docked drawer boundary (Y=260..360 -> clipped to 260..300).
	nodes = append(nodes, ui.DevNodeInfo{
		ID: 3, Kind: "Col", FlexDir: "col", Visible: true, HitTarget: true,
		Bounds: geom.RectF{X: 40, Y: 260, W: 160, H: 100}, ScreenBounds: geom.RectF{X: 40, Y: 260, W: 160, H: 100},
	})
	// Node 4: completely below appVP (inside docked drawer zone Y=340..420 -> clipped out completely!).
	nodes = append(nodes, ui.DevNodeInfo{
		ID: 4, Kind: "Box", Visible: true, HitTarget: true,
		Bounds: geom.RectF{X: 40, Y: 340, W: 160, H: 80}, ScreenBounds: geom.RectF{X: 40, Y: 340, W: 160, H: 80},
	})
	// Node 5: hidden node (must never draw).
	nodes = append(nodes, ui.DevNodeInfo{
		ID: 5, Kind: "Box", Visible: false, HitTarget: true,
		Bounds: geom.RectF{X: 300, Y: 24, W: 80, H: 40}, ScreenBounds: geom.RectF{X: 300, Y: 24, W: 80, H: 40},
	})
	// Add 550 more visible non-hit nodes inside appVP to exercise the 512 layout cap + single-canvas rule.
	for i := 0; i < 550; i++ {
		id := ui.NodeID(100 + i)
		r := geom.RectF{X: float64(10 + (i%20)*28), Y: float64(90 + (i/20)*6), W: 20, H: 4}
		nodes = append(nodes, ui.DevNodeInfo{
			ID: id, Kind: "Box", Visible: true, Bounds: r, ScreenBounds: r,
		})
	}

	st := devtools.NewStore(&stubDevClient{})
	st.Nodes = nodes
	st.Xray.RecentScopes = []ctl.ScopeAttributionOut{
		{Seq: 5, ScopeID: 42, Reason: probe.ReasonStateMutation},
	}

	ov.SetStore(st)
	ov.SetAlwaysShowPill(false)

	// Helper to assert every debug rect stays strictly inside appVP (when drawer isn't mounted).
	assertAllRectsInside := func(t *testing.T, label string, rects []geom.RectF, clip geom.RectF) {
		t.Helper()
		if len(rects) == 0 {
			t.Fatalf("%s: expected non-empty WorkScene rects", label)
		}
		for i, r := range rects {
			if r.X < clip.X-1 || r.Y < clip.Y-1 || r.X+r.W > clip.X+clip.W+1 || r.Y+r.H > clip.Y+clip.H+1 {
				t.Fatalf("%s: rect[%d]=%+v exceeded appVP=%+v", label, i, r, clip)
			}
		}
	}

	// 1. Layout mode with 550+ nodes: single L2 debug canvas node, capped <= 512 layout rects, 0 Hz.
	_ = st.SetOverlayMask("layout")
	if !ov.Render(vpW, vpH, 1, false, now) {
		t.Fatal("layout: Render failed")
	}
	tree := ov.view.Dev().TreeSnapshot()
	if len(tree) > 3 {
		t.Fatalf("layout: expected single-canvas L2 tree (<=3 nodes), got %d nodes (L2 node explosion!)", len(tree))
	}
	foundDebugNode := false
	for _, n := range tree {
		if n.TestID == "dev-debug-overlay-canvas" {
			foundDebugNode = true
			break
		}
	}
	if !foundDebugNode {
		t.Fatal("layout: expected dev-debug-overlay-canvas node in Overlay tree")
	}
	// PassThrough: pointer click inside overlay node must NOT be intercepted.
	if _, consumed := ov.RouteEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 40, Button: 1}); consumed {
		t.Fatal("layout: expected PassThrough debug overlay to never intercept pointer events")
	}
	layoutRects := workSceneRectItems(ov)
	// 512 rects max (plus at most 1 container fill for FlexDir="col" -> <= 514 items).
	if len(layoutRects) == 0 || len(layoutRects) > maxLayoutWireRects+4 {
		t.Fatalf("layout: expected 1..%d WorkScene rect items (512 cap), got %d", maxLayoutWireRects+4, len(layoutRects))
	}
	if ov.NeedsAnimation(now) {
		t.Fatal("layout: expected 0 Hz idle (NeedsAnimation=false)")
	}

	// 2. Hits mode: only visible HitTarget && !PassThrough nodes inside full VP (Nodes 1, 3, 4 = 3 targets * 2 items fill+border = 6).
	_ = st.SetOverlayMask("hits")
	if !ov.Render(vpW, vpH, 1, false, now.Add(16*time.Millisecond)) {
		t.Fatal("hits: Render failed")
	}
	hitRects := workSceneRectItems(ov)
	if len(hitRects) != 6 {
		t.Fatalf("hits: expected 6 rect items (3 valid targets x fill+border), got %d (%+v)", len(hitRects), hitRects)
	}
	// Verify pixels painted at Node 1 (24..144, 24..72) and NOT at PassThrough Node 2 (180..280, 24..72).
	pix, stride, w, h, ok := ov.ReadbackPixels(nil)
	if !ok || w != vpW || h != vpH {
		t.Fatalf("hits: ReadbackPixels failed: ok=%v %dx%d", ok, w, h)
	}
	if n := countNonZeroAlphaInRect(pix, stride, w, h, 30, 30, 120, 60); n == 0 {
		t.Fatal("hits: expected non-zero rendered pixels on hit target Node 1")
	}
	if n := countNonZeroAlphaInRect(pix, stride, w, h, 185, 30, 275, 60); n != 0 {
		t.Fatalf("hits: expected 0 rendered pixels on PassThrough Node 2, got %d", n)
	}

	// 3. Rebuilds mode: ScopeID 42 -> Node 1 rect (24,24,120,48); expires cleanly after TTL.
	_ = st.SetOverlayMask("rebuilds")
	tReb := now.Add(32 * time.Millisecond)
	if !ov.Render(vpW, vpH, 1, false, tReb) {
		t.Fatal("rebuilds: Render failed")
	}
	rebRects := workSceneRectItems(ov)
	if len(rebRects) != 2 {
		t.Fatalf("rebuilds: expected 2 rect items (1 scope flash x fill+border), got %d (%+v)", len(rebRects), rebRects)
	}
	if rebRects[0].X != 24 || rebRects[0].Y != 24 || rebRects[0].W != 120 || rebRects[0].H != 48 {
		t.Fatalf("rebuilds: unexpected scope flash bounds %+v", rebRects[0])
	}
	// After TTL, rendering clears the flash completely.
	tRebDone := tReb.Add(rebuildFlashTTL + 10*time.Millisecond)
	if !ov.Render(vpW, vpH, 1, false, tRebDone) {
		t.Fatal("rebuilds post-TTL: Render failed")
	}
	if rem := workSceneRectItems(ov); len(rem) != 0 {
		t.Fatalf("rebuilds post-TTL: expected 0 rect items after fade expiry, got %d", len(rem))
	}

	// 4. Damage mode: partial dirty rect + strict clipping against appVP when docked drawer bounds are active.
	_ = st.SetOverlayMask("damage")
	tDmg := tRebDone.Add(16 * time.Millisecond)
	// Dirty rect straddling appVP bottom (Y=250..380) + dirty rect inside appVP (Y=10..50).
	ov.RecordFrameDamage([]geom.RectF{
		{X: 10, Y: 10, W: 80, H: 40},
		{X: 100, Y: 250, W: 120, H: 130},
	}, vpW, vpH, tDmg)
	if !ov.Render(vpW, vpH, 1, false, tDmg) {
		t.Fatal("damage: Render failed")
	}
	dmgRects := workSceneRectItems(ov)
	assertAllRectsInside(t, "damage-fullvp", dmgRects, geom.RectF{W: vpW, H: vpH})
	if len(dmgRects) != 4 {
		t.Fatalf("damage: expected 4 rect items (2 dirty rects x fill+border), got %d", len(dmgRects))
	}

	// Test full-damage frame flash (len(DirtyRects)==0) produces fill + inset border inside viewport.
	tFull := tDmg.Add(damageFlashTTL + 10*time.Millisecond)
	ov.RecordFrameDamage(nil, vpW, vpH, tFull)
	if !ov.Render(vpW, vpH, 1, false, tFull) {
		t.Fatal("damage full: Render failed")
	}
	fullDmgRects := workSceneRectItems(ov)
	if len(fullDmgRects) != 2 {
		t.Fatalf("damage full: expected 2 rect items (wash + inset border), got %d", len(fullDmgRects))
	}
	assertAllRectsInside(t, "damage-full", fullDmgRects, geom.RectF{W: vpW, H: vpH})

	// Test strict appVP clipping directly via headless view with docked bottom appVP (0, 0, 640, 300).
	sr, err := rt.NewOffscreenRenderer("software", vpW, vpH, 1)
	if err != nil {
		t.Fatalf("software offscreen: %v", err)
	}
	defer sr.Destroy()

	appVP := geom.RectF{X: 0, Y: 0, W: vpW, H: appMaxY}
	snapAll := overlayRenderSnap{
		debugMode: probe.OverlayAll,
		vpW:       vpW,
		vpH:       vpH,
		damageFlashes: []damageFlashSnap{{
			rects: []geom.RectF{{X: 100, Y: 250, W: 120, H: 130}},
			alpha: 1,
		}},
		rebuildFlashes: []rebuildFlashSnap{{
			scopeID: 42,
			rect:    geom.RectF{X: 24, Y: 280, W: 120, H: 80},
			alpha:   1,
		}},
	}
	clipView := uibridge.NewHeadlessView(sr, vpW, vpH, 1, func(c *ui.Ctx) {
		ui.Box(c).Fill().PassThrough().Body(func() {
			renderDebugOverlayCanvas(c, st, snapAll, appVP)
		})
	}, ui.RootOpts{DisableDevControl: true}).(*ui.Root)
	defer clipView.Detach()
	uibridge.RebuildFrame(clipView)
	if _, err := uibridge.StepFrame(clipView, 16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("clipView StepFrame: %v", err)
	}
	ws := uibridge.Surface(clipView).WorkScene()
	var clippedRects []geom.RectF
	for _, it := range ws.Items {
		k, _, _ := scene.UnpackItemKind(it.Kind)
		if k == scene.KindRect {
			clippedRects = append(clippedRects, geom.RectF{
				X: float64(it.Geom[0]),
				Y: float64(it.Geom[1]),
				W: float64(it.Geom[2]),
				H: float64(it.Geom[3]),
			})
		}
	}
	assertAllRectsInside(t, "all-docked-appVP", clippedRects, appVP)
	if len(clipView.Dev().TreeSnapshot()) > 3 {
		t.Fatalf("all-docked-appVP: expected single debug canvas node (<=3 total nodes), got %d", len(clipView.Dev().TreeSnapshot()))
	}
	// Verify zero pixels bled into the docked drawer region [appMaxY+1, vpH).
	pixBuf := make([]byte, vpW*vpH*4)
	if stB, rw, rh, rok := sr.(interface {
		Readback([]byte) (int, int, int, bool)
	}).Readback(pixBuf); rok {
		if bled := countNonZeroAlphaInRect(pixBuf, stB, rw, rh, 0, appMaxY+1, vpW, vpH); bled != 0 {
			t.Fatalf("all-docked-appVP: debug overlay bled %d pixels below appVP (Y>%d)", bled, appMaxY)
		}
		if inside := countNonZeroAlphaInRect(pixBuf, stB, rw, rh, 24, 24, 144, 72); inside == 0 {
			t.Fatal("all-docked-appVP: expected visible pixels inside appVP")
		}
	}
}

func TestOverlayDebugConcurrentRaceSafety(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	st := devtools.NewStore(&stubDevClient{})
	st.Nodes = []ui.DevNodeInfo{
		{ID: 1, Kind: "Box", ScopeID: 1, Visible: true, HitTarget: true, Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40}},
	}
	st.Xray.RecentScopes = []ctl.ScopeAttributionOut{{Seq: 1, ScopeID: 1}}
	ov.SetStore(st)

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		modes := []string{"damage", "layout", "hits", "rebuilds", "all", "off"}
		for i := 0; i < 60; i++ {
			_ = st.SetOverlayMask(modes[i%len(modes)])
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			ov.RecordFrameDamage([]geom.RectF{{X: float64(i), Y: 5, W: 20, H: 20}}, 400, 300, now.Add(time.Duration(i)*time.Millisecond))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			ts := now.Add(time.Duration(i) * time.Millisecond)
			_ = ov.Active(ts)
		}
	}()
	// Main-thread Render + NeedsAnimation calls concurrently with background store/damage/Active calls.
	for i := 0; i < 20; i++ {
		ts := now.Add(time.Duration(i*16) * time.Millisecond)
		ov.Render(400, 300, 1, false, ts)
		_ = ov.NeedsAnimation(ts)
	}
	wg.Wait()
}
