package ui_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestAuditLayoutDetectorsAndCtl(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	toggle := ui.NewState(false)
	oscCount := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(300), ui.Px(200)).Body(func() {
			// 1. zero_size visible non-collapsed non-spacer node.
			ui.Box(c).Size(ui.Px(0), ui.Px(24)).Access(ui.Access{TestID: "zero-box"})

			// Spacer and Collapsed should NOT trigger zero_size.
			ui.Spacer(c)
			ui.Box(c).Size(ui.Px(0), ui.Px(0)).Collapsed().Access(ui.Access{TestID: "collapsed-box"})

			// 2. clipped_overflow: child wider than clipped parent.
			ui.Box(c).Size(ui.Px(100), ui.Px(60)).Clip(ui.ClipRect).Body(func() {
				ui.Box(c).Size(ui.Px(140), ui.Px(30)).Access(ui.Access{TestID: "overflow-child"})
			})

			// 3. off_viewport: positioned completely outside 300x200 viewport.
			ui.Box(c).Pos(420, 40).Size(ui.Px(40), ui.Px(20)).Access(ui.Access{TestID: "offscreen-box"})

			// 4. layout_oscillation: OnLayout toggles width every frame.
			w := float32(50)
			if toggle.Get(c) {
				w = 64
			}
			ui.Box(c).Size(ui.Px(w), ui.Px(20)).
				Access(ui.Access{TestID: "osc-box"}).
				OnLayout(func(_, _ geom.RectF) {
					oscCount++
					if oscCount <= 8 {
						toggle.Set(!toggle.Peek())
					}
				})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Step 4 consecutive frames so osc-box fires OnLayout on each consecutive layout pass.
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var audit ctl.AuditLayoutResult
	if err := cl.DoJSON(ctl.CmdAudit+" layout", &audit); err != nil {
		t.Fatalf("audit layout: %v", err)
	}
	if audit.NodeCount < 6 {
		t.Fatalf("expected NodeCount >= 6, got %d", audit.NodeCount)
	}

	byKind := make(map[string]ctl.LayoutIssue)
	for _, iss := range audit.Issues {
		if iss.Kind == "zero_size" && (iss.TestID == "" || iss.TestID == "collapsed-box") {
			t.Fatalf("unexpected zero_size issue on spacer/collapsed/root: %+v", iss)
		}
		if _, ok := byKind[iss.Kind+":"+iss.TestID]; !ok {
			byKind[iss.Kind+":"+iss.TestID] = iss
		}
	}

	if iss, ok := byKind["zero_size:zero-box"]; !ok || iss.Bounds.W != 0 {
		t.Fatalf("missing zero_size issue for zero-box: %+v", audit.Issues)
	}
	if iss, ok := byKind["clipped_overflow:overflow-child"]; !ok || iss.ParentBounds.W != 100 || iss.Bounds.W != 140 {
		t.Fatalf("missing/invalid clipped_overflow issue for overflow-child: %+v", audit.Issues)
	}
	if iss, ok := byKind["off_viewport:offscreen-box"]; !ok || iss.Bounds.X != 420 {
		t.Fatalf("missing off_viewport issue for offscreen-box: %+v", audit.Issues)
	}
	if _, ok := byKind["layout_oscillation:osc-box"]; !ok {
		t.Fatalf("missing layout_oscillation issue for osc-box: %+v", audit.Issues)
	}
}

func TestAuditIdleDetectorsAndCtl(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(100), ui.Px(50))
	}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	// Settled initially -> Idle == true.
	var idleRes ctl.AuditIdleResult
	if err := cl.DoJSON(ctl.CmdAudit+" idle", &idleRes); err != nil {
		t.Fatalf("audit idle: %v", err)
	}
	if !idleRes.Idle || idleRes.ActiveMotions != 0 || idleRes.PendingScopes != 0 || len(idleRes.Blockers) != 0 {
		t.Fatalf("expected clean idle result, got %+v", idleRes)
	}

	// Add active motion tween + mark a pending scope on Bindings().Scopes.
	trk := tv.View.Surface().Motion().AddTween(motion.TweenSpec{Duration: 200 * time.Millisecond}, 0, 100, nil)
	defer tv.View.Surface().Motion().Release(trk)
	tv.View.Surface().Bindings().Scopes.Mark(1)
	tv.View.Surface().MarkDirty(input.DirtyMotion | input.DirtyTree)

	var busyRes ctl.AuditIdleResult
	if err := cl.DoJSON(ctl.CmdAudit+" idle", &busyRes); err != nil {
		t.Fatalf("audit idle busy: %v", err)
	}
	if busyRes.Idle || busyRes.ActiveMotions != 1 || busyRes.PendingScopes != 1 || len(busyRes.Blockers) < 2 {
		t.Fatalf("expected busy audit-idle result with motion+scope blockers, got %+v", busyRes)
	}

	// Settle everything and re-verify Idle == true.
	tv.Settle(30)
	var settledRes ctl.AuditIdleResult
	if err := cl.DoJSON(ctl.CmdAudit+" idle", &settledRes); err != nil {
		t.Fatalf("audit idle settled: %v", err)
	}
	if !settledRes.Idle || settledRes.ActiveMotions != 0 || settledRes.PendingScopes != 0 {
		t.Fatalf("expected settled idle=true, got %+v", settledRes)
	}
}

func TestNodeOverrideNonDestructiveAndCtl(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	count := ui.NewState(0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = count.Get(c)
		ui.Col(c).Size(ui.Px(300), ui.Px(200)).Bg(ui.Hex(0x000000)).Body(func() {
			ui.Box(c).
				Size(ui.Px(80), ui.Px(40)).
				Bg(ui.Hex(0x112233)).
				Radius(4).
				Access(ui.Access{TestID: "card"}).
				Body(func() {
					ui.Box(c).Size(ui.Px(20), ui.Px(10)).Bg(ui.Hex(0xEEEEEE)).Access(ui.Access{TestID: "inner"})
				})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Locate card NodeID via DevTreeSnapshot.
	var cardID uint64
	for _, nd := range tv.View.Dev().TreeSnapshot() {
		if nd.TestID == "card" {
			cardID = uint64(nd.ID)
			break
		}
	}
	if cardID == 0 {
		t.Fatal("failed to locate card NodeID")
	}

	pixelAt := func(x, y int) [4]uint8 {
		w, _, px := tv.Readback()
		off := (y*w + x) * 4
		return [4]uint8{px[off], px[off+1], px[off+2], px[off+3]}
	}
	origPx := pixelAt(20, 20)
	if origPx[0] == 0 && origPx[1] == 0 && origPx[2] == 0 {
		t.Fatalf("expected non-black original pixel at (20,20), got %v", origPx)
	}

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	// Set layout + visual overrides via ctl.
	pad := [4]float32{8, 8, 8, 8}
	gap := float32(12)
	wVal := float32(120)
	hVal := float32(60)
	rad := float32(10)
	op := float32(0.5)
	bg := "#FF0000"
	hidden := false
	patch := ctl.NodeOverridePatch{
		NodeID:  cardID,
		Pad:     &pad,
		Gap:     &gap,
		W:       &wVal,
		H:       &hVal,
		Radius:  &rad,
		Opacity: &op,
		Bg:      &bg,
		Hidden:  &hidden,
	}
	payload, _ := json.Marshal(patch)
	var setRes ctl.NodeOverrideResult
	if err := cl.DoJSON(fmt.Sprintf("%s override set %s", ctl.CmdNode, payload), &setRes); err != nil {
		t.Fatalf("node override set: %v", err)
	}
	if len(setRes.Active) != 1 || setRes.Active[0].TestID != "card" {
		t.Fatalf("unexpected node-override set active: %+v", setRes)
	}
	wantSnippet := `.Size(ui.Px(120), ui.Px(60)).PadAll(8).Gap(12).Radius(10).Bg(ui.Hex(0xFF0000)).Opacity(ui.F(0.5))`
	if setRes.GoSnippet != wantSnippet {
		t.Fatalf("GoSnippet = %q, want %q", setRes.GoSnippet, wantSnippet)
	}

	tv.StepFrame(16 * time.Millisecond)

	// Verify overridden bounds (120x60) and inner child offset by Pad(8,8).
	snap := tv.View.Dev().TreeSnapshot()
	for _, nd := range snap {
		if uint64(nd.ID) == cardID && (nd.Bounds.W != 120 || nd.Bounds.H != 60) {
			t.Fatalf("expected overridden card bounds 120x60, got %+v", nd.Bounds)
		}
		if nd.TestID == "inner" && (nd.Bounds.X != 8 || nd.Bounds.Y != 8) {
			t.Fatalf("expected inner child offset by pad(8,8), got %+v", nd.Bounds)
		}
	}
	// Pixel at (100, 50) was outside 80x40 originally, now inside 120x60 and red (50% opacity over black -> ~128,0,0).
	ovPx := pixelAt(100, 50)
	if ovPx[0] < 80 || ovPx[1] > 20 || ovPx[2] > 20 {
		t.Fatalf("expected reddish overridden pixel at (100,50), got %v", ovPx)
	}

	// Trigger a scope rebuild while override is active -> override must persist!
	count.Set(1)
	tv.StepFrame(32 * time.Millisecond)
	for _, nd := range tv.View.Dev().TreeSnapshot() {
		if uint64(nd.ID) == cardID && (nd.Bounds.W != 120 || nd.Bounds.H != 60) {
			t.Fatalf("override did not survive scope rebuild: %+v", nd.Bounds)
		}
	}

	// Test Hidden=true override.
	hideTrue := true
	hidePayload, _ := json.Marshal(ctl.NodeOverridePatch{NodeID: cardID, Hidden: &hideTrue})
	var hideRes ctl.NodeOverrideResult
	if err := cl.DoJSON(fmt.Sprintf("%s override set %s", ctl.CmdNode, hidePayload), &hideRes); err != nil {
		t.Fatalf("node override set hidden: %v", err)
	}
	tv.StepFrame(48 * time.Millisecond)
	hidPx := pixelAt(20, 20)
	if hidPx[0] != 0 || hidPx[1] != 0 || hidPx[2] != 0 {
		t.Fatalf("expected black background when Hidden=true override active, got %v", hidPx)
	}

	// Get overrides and single node info via ctl.
	var singleNode ui.DevNodeInfo
	if err := cl.DoJSON(fmt.Sprintf("%s get %d", ctl.CmdNode, cardID), &singleNode); err != nil {
		t.Fatalf("node get: %v", err)
	}
	if uint64(singleNode.ID) != cardID || singleNode.TestID != "card" {
		t.Fatalf("unexpected node get result: %+v", singleNode)
	}

	var getRes ctl.NodeOverrideResult
	if err := cl.DoJSON(ctl.CmdNode+" override get", &getRes); err != nil {
		t.Fatalf("node override get: %v", err)
	}
	if len(getRes.Active) != 1 || getRes.Active[0].Hidden == nil || !*getRes.Active[0].Hidden {
		t.Fatalf("unexpected node-override get result: %+v", getRes)
	}

	// Clear override -> restores original bounds and color!
	var clearRes ctl.NodeOverrideResult
	if err := cl.DoJSON(fmt.Sprintf("%s override clear %d", ctl.CmdNode, cardID), &clearRes); err != nil {
		t.Fatalf("node override clear: %v", err)
	}
	if len(clearRes.Active) != 0 || clearRes.GoSnippet != "" {
		t.Fatalf("expected empty active overrides after clear, got %+v", clearRes)
	}
	tv.StepFrame(64 * time.Millisecond)
	for _, nd := range tv.View.Dev().TreeSnapshot() {
		if uint64(nd.ID) == cardID && (nd.Bounds.W != 80 || nd.Bounds.H != 40) {
			t.Fatalf("expected restored card bounds 80x40 after clear, got %+v", nd.Bounds)
		}
	}
	restoredPx := pixelAt(20, 20)
	if restoredPx != origPx {
		t.Fatalf("expected restored pixel %v after clear, got %v", origPx, restoredPx)
	}
	outsidePx := pixelAt(100, 50)
	if outsidePx[0] != 0 || outsidePx[1] != 0 || outsidePx[2] != 0 {
		t.Fatalf("expected black pixel at (100,50) after clear, got %v", outsidePx)
	}
}

func TestAuditLayoutSkipsOffViewportInsideScrollContainer(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")

	scroll := ui.NewScrollState()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(300), ui.Px(200)).Body(func() {
			ui.Col(c).Size(ui.Px(260), ui.Px(160)).
				ScrollState(scroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Access(ui.Access{TestID: "scroller"}).
				Body(func() {
					for i := range 50 {
						ui.Box(c).Size(ui.Px(200), ui.Px(24)).
							Access(ui.Access{TestID: fmt.Sprintf("scroll-row-%d", i)})
					}
					// Horizontally outside viewport inside vertical-only scroll container: still off_viewport.
					ui.Box(c).Pos(350, 10).Size(ui.Px(40), ui.Px(20)).
						Access(ui.Access{TestID: "scroll-offscreen-x"})
				})

			// Unscrollable node outside viewport: still flagged off_viewport.
			ui.Box(c).Pos(420, 40).Size(ui.Px(40), ui.Px(20)).
				Access(ui.Access{TestID: "unscrollable-offscreen"})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	audit := tv.View.Dev().AuditLayout()
	offVP := make(map[string]ctl.LayoutIssue)
	offVPCount := 0
	for _, iss := range audit.Issues {
		if iss.Kind != "off_viewport" {
			continue
		}
		offVPCount++
		if strings.HasPrefix(iss.TestID, "scroll-row-") {
			t.Fatalf("unexpected off_viewport for vertical scroll child %q: %+v", iss.TestID, iss)
		}
		offVP[iss.TestID] = iss
	}
	if _, ok := offVP["scroll-offscreen-x"]; !ok {
		t.Fatalf("expected off_viewport for horizontal overflow inside ScrollVertical container, got %+v", audit.Issues)
	}
	if _, ok := offVP["unscrollable-offscreen"]; !ok {
		t.Fatalf("expected off_viewport for unscrollable offscreen node, got %+v", audit.Issues)
	}
	if offVPCount != 2 {
		t.Fatalf("expected exactly 2 off_viewport issues, got %d (%+v)", offVPCount, audit.Issues)
	}
}

func TestDevHighlightAndLayoutOverlayPremulColors(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")

	prevOverlay := probe.Default().Overlay()
	probe.Default().SetOverlay(probe.OverlayLayout)
	defer probe.Default().SetOverlay(prevOverlay)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(300), ui.Px(200)).Bg(ui.Hex(0x111827)).Body(func() {
			ui.Box(c).Size(ui.Px(100), ui.Px(50)).Bg(ui.Hex(0x1f2937)).Access(ui.Access{TestID: "target"})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	var targetID ui.NodeID
	for _, nd := range tv.View.Dev().TreeSnapshot() {
		if nd.TestID == "target" {
			targetID = nd.ID
			break
		}
	}
	if targetID == 0 {
		t.Fatal("failed to locate target NodeID")
	}

	tv.View.Dev().Highlight(targetID)
	tv.StepFrame(16 * time.Millisecond)

	sc := tv.View.Surface().Scene()
	plan := sc.LastPlan()
	if plan == nil {
		t.Fatal("expected non-nil FramePlan")
	}

	overlayPrims := 0
	for _, b := range plan.Batches {
		desc, ok := sc.Layers().Get(b.LayerID)
		if !ok || desc.ZOrder != 1<<20 {
			continue
		}
		for _, p := range plan.Primitives[b.Range.Start : b.Range.Start+b.Range.Count] {
			overlayPrims++
			if p.Flags&scene.PrimFlagInlineColor == 0 {
				t.Fatalf("expected PrimFlagInlineColor on debug overlay prim, got flags=%#x", p.Flags)
			}
			r := uint8(p.InlineColor)
			g := uint8(p.InlineColor >> 8)
			bCh := uint8(p.InlineColor >> 16)
			a := uint8(p.InlineColor >> 24)
			if r > a || g > a || bCh > a {
				t.Fatalf("non-premultiplied overlay InlineColor %#08x (R=%d G=%d B=%d A=%d)", p.InlineColor, r, g, bCh, a)
			}
		}
	}
	// Layout hairlines (at least 1 box * 4 edges) + highlight (1 fill + 4 edges).
	if overlayPrims < 9 {
		t.Fatalf("expected >= 9 debug overlay primitives (layout + highlight), got %d", overlayPrims)
	}

	tv.View.Dev().ClearHighlight()
	tv.StepFrame(32 * time.Millisecond)
}

func TestAuditLayoutSkipsDeferredOffscreenRelayoutBoundary(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")

	scroll := ui.NewScrollState()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).
			Size(ui.Fill, ui.Fill).
			Clip(ui.ClipRect).
			ScrollState(scroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
			Body(func() {
				ui.Col(c).Size(ui.Fill, ui.Hug).Gap(4).Body(func() {
					for i := range 240 {
						ui.Row(c).
							Size(ui.Fill, ui.Px(40)).
							RelayoutBoundary().
							Body(func() {
								ui.Box(c).Size(ui.Px(16), ui.Px(16))
								ui.Box(c).Size(ui.Px(80), ui.Px(20))
							})
						_ = i
					}
				})
			})
	}, uitest.TestViewOptions{Width: 420, Height: 320, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	audit := tv.View.Dev().AuditLayout()
	for _, iss := range audit.Issues {
		if iss.Kind == "zero_size" {
			t.Fatalf("unexpected zero_size warning inside deferred offscreen RelayoutBoundary subtree: %+v", iss)
		}
	}
	if len(audit.Issues) != 0 {
		t.Fatalf("expected 0 layout warnings for deferred offscreen rows, got %d (%+v)", len(audit.Issues), audit.Issues)
	}
}

func TestScreenBoundsHitPickFocusAndTransformAudit(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	// A container starts at X=320 (off-viewport in a 240x160 window) and is translated on-screen (-260 -> X=60).
	// A focusable Box sits at (20, 20) inside the same window.
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Box(c).
				Access(ui.Access{TestID: "focus-target"}).
				Focusable().
				Pos(20, 20).
				Size(ui.Px(60), ui.Px(30)).
				OnClick(func(e *ui.InputEvent) {})

			ui.Box(c).
				Access(ui.Access{TestID: "translated-card"}).
				Pos(320, 50).
				Size(ui.Px(80), ui.Px(40)).
				TranslateX(ui.F(-260)).
				Bg(ui.Hex(0x2563EB))
		})
	}, uitest.TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// 1. TreeSnapshot reports ScreenBounds shifted to X=60 while layout Bounds remains X=320.
	snap := tv.View.Dev().TreeSnapshot()
	var card ui.DevNodeInfo
	for _, nd := range snap {
		if nd.TestID == "translated-card" {
			card = nd
			break
		}
	}
	if card.ID == 0 {
		t.Fatal("translated-card not found")
	}
	if card.Bounds.X != 320 || card.ScreenBounds.X != 60 || card.ScreenBounds.Y != 50 {
		t.Fatalf("unexpected Bounds=%+v ScreenBounds=%+v", card.Bounds, card.ScreenBounds)
	}

	// 2. Pick at screen coordinate (80, 70) hits translated-card, while pre-transform (340, 70) does not.
	hitsScreen := tv.View.Dev().Pick(80, 70)
	if len(hitsScreen) == 0 || hitsScreen[0].TestID != "translated-card" {
		t.Fatalf("Pick(80, 70) = %+v, want translated-card", hitsScreen)
	}
	hitsPre := tv.View.Dev().Pick(340, 70)
	for _, h := range hitsPre {
		if h.TestID == "translated-card" {
			t.Fatalf("Pick(340, 70) unexpectedly matched translated-card at pre-transform coords: %+v", hitsPre)
		}
	}

	// 3. Transform-aware AuditLayout does NOT emit false off_viewport for translated-card.
	audit := tv.View.Dev().AuditLayout()
	for _, iss := range audit.Issues {
		if iss.Kind == "off_viewport" && iss.TestID == "translated-card" {
			t.Fatalf("unexpected off_viewport for on-screen translated node: %+v", iss)
		}
	}

	// 4. Click focus-target and verify ctl focus returns node details & ScreenBounds.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 35, Button: 0, Timestamp: 10 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 35, Button: 0, Timestamp: 20 * time.Millisecond})

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var focusRes ctl.FocusStateResult
	if err := cl.DoJSON(ctl.CmdFocus, &focusRes); err != nil {
		t.Fatalf("ctl focus: %v", err)
	}
	if focusRes.FocusedNodeID == 0 || focusRes.TestID != "focus-target" || focusRes.ScreenBounds == nil {
		t.Fatalf("unexpected FocusStateResult: %+v", focusRes)
	}
}

func TestInteractiveCtlInputWithUIView(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	clicks := 0
	var typed strings.Builder
	var lastKey input.Key
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Gap(8).Body(func() {
			ui.Box(c).
				Access(ui.Access{TestID: "action-btn", Label: "Submit"}).
				Size(ui.Px(120), ui.Px(36)).
				TranslateX(ui.F(20)).
				OnClick(func(_ *ui.InputEvent) {
					clicks++
				})

			ui.Box(c).
				Access(ui.Access{TestID: "input-box"}).
				Focusable().
				Size(ui.Px(180), ui.Px(32)).
				Input(ui.Input{
					OnTextInput: func(e *ui.InputEvent) {
						typed.WriteString(e.Text)
					},
					OnKeyDown: func(e *ui.InputEvent) {
						lastKey = e.Key
					},
				})
		})
	}, uitest.TestViewOptions{Width: 320, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	// Click translated button via --test-id!
	var res ctl.InputActionResult
	if err := cl.DoJSON(`input click --test-id action-btn`, &res); err != nil {
		t.Fatalf("input click --test-id: %v", err)
	}
	if clicks != 1 {
		t.Fatalf("expected clicks=1 after ctl click on translated button, got %d (res=%+v)", clicks, res)
	}

	// Click focusable input-box via --test-id, then type and press Enter.
	if err := cl.DoJSON(`input click --test-id input-box`, &res); err != nil {
		t.Fatalf("input click input-box: %v", err)
	}
	if err := cl.DoJSON(`input type "etch v2"`, &res); err != nil {
		t.Fatalf("input type: %v", err)
	}
	if err := cl.DoJSON(`input key Enter`, &res); err != nil {
		t.Fatalf("input key Enter: %v", err)
	}
	if typed.String() != "etch v2" || lastKey != input.KeyEnter {
		t.Fatalf("typed=%q lastKey=%v; want 'etch v2' & KeyEnter", typed.String(), lastKey)
	}
}

func TestAuditIdleTimerAndAXVisibility(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Every(c, true, 50*time.Millisecond, func() {})
		ui.Box(c).Access(ui.Access{Role: input.RoleButton, Label: "Ping"}).Size(ui.Px(80), ui.Px(30))
	}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	idle := tv.View.Dev().AuditIdle()
	if !idle.Idle || idle.ActiveTimers != 1 {
		t.Fatalf("expected Idle=true and ActiveTimers=1, got %+v", idle)
	}
	foundTimerBlocker := false
	for _, blk := range idle.Blockers {
		if blk.Kind == "timer" && strings.Contains(blk.Detail, "ui.Every") {
			foundTimerBlocker = true
		}
	}
	if !foundTimerBlocker {
		t.Fatalf("expected timer blocker referencing ui.Every, got %+v", idle.Blockers)
	}

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var l1 ctl.L1StateResult
	if err := cl.DoJSON(ctl.CmdL1, &l1); err != nil {
		t.Fatalf("ctl l1: %v", err)
	}
	if !l1.Surface.AccessOn || l1.Surface.AXNodeCount < 1 || len(l1.Surface.ActiveTimers) != 1 {
		t.Fatalf("expected AXNodeCount>=1 and 1 ActiveTimer in l1, got %+v", l1.Surface)
	}

	var memPayload struct {
		Snapshot probe.MemSample `json:"snapshot"`
	}
	if err := cl.DoJSON("memory", &memPayload); err != nil {
		t.Fatalf("ctl memory: %v", err)
	}
	if !memPayload.Snapshot.HasGoMemStats || memPayload.Snapshot.HeapAlloc == 0 || memPayload.Snapshot.HeapSys == 0 ||
		memPayload.Snapshot.ArenaNodeCap == 0 || memPayload.Snapshot.ArenaNodeLive == 0 || memPayload.Snapshot.ArenaBytes == 0 {
		t.Fatalf("expected populated Go MemStats and UI arena stats, got %+v", memPayload.Snapshot)
	}
}

func TestDevSubPhaseCountersAndScopeMetaAttribution(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	rec := probe.NewRecorderMask(probe.MaskAll)
	srv, err := ctl.StartEnv(rec)
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	cnt := ui.NewState(0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Scope(c, func(c *ui.Ctx) {
			ui.Text(c, fmt.Sprintf("count=%d", cnt.Get(c)), ui.TextStyle{}).Access(ui.Access{TestID: "counter-lbl"})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 160, Scale: 1, Backend: "software", Probe: rec})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.View.Dev().SetCallsites(true)
	tv.StepFrame(0)

	cnt.Set(42)
	tv.StepFrame(16 * time.Millisecond)

	frames := rec.Recent(nil)
	if len(frames) < 2 {
		t.Fatalf("expected >=2 frames, got %d", len(frames))
	}
	var sawLayout, sawCommit, sawText, sawGlyph bool
	for _, f := range frames {
		if f.LayoutNodesVisited > 0 {
			sawLayout = true
		}
		if f.CommitNodesVisited > 0 {
			sawCommit = true
		}
		if f.TextShapesCold > 0 {
			sawText = true
		}
		if f.GlyphsRasterized > 0 {
			sawGlyph = true
		}
	}
	if !sawLayout || !sawCommit || !sawText || !sawGlyph {
		t.Fatalf("expected sub-phase counters populated: lay=%v com=%v txt=%v gly=%v frames=%+v",
			sawLayout, sawCommit, sawText, sawGlyph, frames)
	}

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var scopes []ctl.ScopeAttributionOut
	if err := cl.DoJSON("scopes", &scopes); err != nil {
		t.Fatalf("ctl scopes: %v", err)
	}
	foundMeta := false
	for _, s := range scopes {
		if s.ScopeID >= 2 && s.Label == "counter-lbl" && s.Trigger == "State.Set" && strings.Contains(s.Callsite, "dev_diag_test.go:") {
			foundMeta = true
			break
		}
	}
	if !foundMeta {
		t.Fatalf("expected enriched ScopeAttributionOut with label='counter-lbl', trigger='State.Set', callsite; got %+v", scopes)
	}
}
