package host

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

func TestBuildCtlActivityEventSpatialHints(t *testing.T) {
	t.Parallel()
	st := devtools.NewStore(&stubDevClient{})
	st.NodeByID[42] = ui.DevNodeInfo{
		ID:           42,
		Kind:         "Box",
		TestID:       "save-btn",
		ScreenBounds: geom.RectF{X: 120, Y: 80, W: 96, H: 32},
	}

	mustJSON := func(v any) jsontext.Value {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return jsontext.Value(b)
	}

	t.Run("full screenshot viewport capture", func(t *testing.T) {
		ev := buildCtlActivityEvent(ctl.CommandEvent{
			RawLine:  "screenshot --out /tmp/a.png",
			Command:  ctl.CmdScreenshot,
			Args:     []string{"--out", "/tmp/a.png"},
			RawArgs:  "--out /tmp/a.png",
			Response: ctl.Response{OK: true, Data: mustJSON(ctl.ScreenshotResult{Width: 1280, Height: 800, Backend: "metal"})},
			Started:  time.Now(),
			Duration: 4 * time.Millisecond,
		}, st)
		if ev.Category != devtools.CtlCatCapture || ev.HintKind != devtools.CtlHintViewport {
			t.Fatalf("unexpected screenshot activity: %+v", ev)
		}
	})

	t.Run("node crop screenshot rect", func(t *testing.T) {
		ev := buildCtlActivityEvent(ctl.CommandEvent{
			RawLine: "screenshot --node 42",
			Command: ctl.CmdScreenshot,
			Args:    []string{"--node", "42"},
			Response: ctl.Response{OK: true, Data: mustJSON(ctl.ScreenshotResult{
				Width:   192,
				Height:  64,
				Backend: "d3d12",
				NodeID:  42,
				Crop:    &ctl.Rect{X: 120, Y: 80, W: 96, H: 32},
			})},
		}, st)
		if ev.HintKind != devtools.CtlHintRect || !ev.HasRect || ev.NodeID != 42 || ev.Rect.W != 96 {
			t.Fatalf("expected rect hint for node screenshot, got %+v", ev)
		}
	})

	t.Run("input click resolves point and cached node rect", func(t *testing.T) {
		ev := buildCtlActivityEvent(ctl.CommandEvent{
			RawLine: "input click --test-id save-btn",
			Command: ctl.CmdInput,
			Args:    []string{"click", "--test-id", "save-btn"},
			Response: ctl.Response{OK: true, Data: mustJSON(ctl.InputActionResult{
				Action: "click",
				X:      168,
				Y:      96,
				NodeID: 42,
				TestID: "save-btn",
			})},
		}, st)
		if ev.Category != devtools.CtlCatInput || ev.HintKind != devtools.CtlHintPoint || !ev.HasPoint || !ev.HasRect {
			t.Fatalf("expected point+rect hint for input click, got %+v", ev)
		}
		if ev.X != 168 || ev.Y != 96 || ev.Rect.X != 120 {
			t.Fatalf("unexpected coords/rect: %+v", ev)
		}
	})

	t.Run("input drag resolves vector endpoints", func(t *testing.T) {
		ev := buildCtlActivityEvent(ctl.CommandEvent{
			RawLine:  "input drag 10 20 140 260",
			Command:  ctl.CmdInput,
			Args:     []string{"drag", "10", "20", "140", "260"},
			Response: ctl.Response{OK: true, Data: mustJSON(ctl.InputActionResult{Action: "drag", X: 10, Y: 20, DX: 130, DY: 240})},
		}, st)
		if ev.HintKind != devtools.CtlHintDrag || !ev.HasPoint || !ev.HasPoint2 || ev.X2 != 140 || ev.Y2 != 260 {
			t.Fatalf("expected drag hint, got %+v", ev)
		}
	})

	t.Run("pixel resolves point, hex, and top primitive rect", func(t *testing.T) {
		ev := buildCtlActivityEvent(ctl.CommandEvent{
			RawLine: "pixel 490 415",
			Command: ctl.CmdPixel,
			Args:    []string{"490", "415"},
			Response: ctl.Response{OK: true, Data: mustJSON(ctl.ExplainPixelResult{
				X:           490,
				Y:           415,
				Hex:         "#1b1b19ff",
				L2HitIDs:    []uint64{42},
				L2TopTestID: "save-btn",
				Primitives:  []ctl.PixelPrimHit{{Bounds: ctl.Rect{X: 460, Y: 400, W: 80, H: 30}}},
			})},
		}, st)
		if ev.Category != devtools.CtlCatInspect || ev.HintKind != devtools.CtlHintPoint || !ev.HasPoint || !ev.HasRect {
			t.Fatalf("expected pixel point+rect hint, got %+v", ev)
		}
		if ev.NodeLabel != "#1b1b19ff" {
			t.Fatalf("expected hex label, got %q", ev.NodeLabel)
		}
	})

	t.Run("highlight falls back to cached Store rect", func(t *testing.T) {
		ev := buildCtlActivityEvent(ctl.CommandEvent{
			RawLine:  "highlight 42",
			Command:  "highlight",
			Args:     []string{"42"},
			Response: ctl.Response{OK: true, Data: jsontext.Value(`{"highlighted":42}`)},
		}, st)
		if ev.HintKind != devtools.CtlHintRect || !ev.HasRect || ev.Rect.W != 96 {
			t.Fatalf("expected highlight rect hint from store cache, got %+v", ev)
		}
	})
}

func TestCtlBridgeRecordsExternalCommandsAndSkipsInternalExec(t *testing.T) {
	h, err := New(Config{
		Addr:    "127.0.0.1:0",
		CtlAddr: "127.0.0.1:0",
		AppName: "CtlObserveTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	defer h.Quit()

	// In-process DevTools ExecCommand must NEVER pollute CtlHistory or overlay hints.
	resp := h.ctlSrv.ExecCommand("vault list")
	if !resp.OK {
		t.Fatalf("in-process vault list failed: %+v", resp)
	}
	if got := h.mount.Store().CtlActivityCount(); got != 0 {
		t.Fatalf("expected 0 ctl history entries after in-process ExecCommand, got %d", got)
	}

	// External socket client commands ARE observed, except housekeeping (ping/capabilities).
	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cli.Close()

	if r, err := cli.Command("ping"); err != nil || !r.OK {
		t.Fatalf("ping failed: %v %+v", err, r)
	}
	if r, err := cli.Command("capabilities"); err != nil || !r.OK {
		t.Fatalf("capabilities failed: %v %+v", err, r)
	}
	if got := h.mount.Store().CtlActivityCount(); got != 0 {
		t.Fatalf("expected housekeeping ping/capabilities ignored, got %d", got)
	}

	if r, err := cli.Command("vault list"); err != nil || !r.OK {
		t.Fatalf("external vault list failed: %v %+v", err, r)
	}
	if r, err := cli.Command("pixel 120 80"); err != nil || !r.OK {
		t.Fatalf("external pixel failed: %v %+v", err, r)
	}

	// Chain steps issued externally should emit each real step in order.
	chainPayload := `chain {"steps":[{"cmd":"vault list"},{"cmd":"capture list"}]}`
	if r, err := cli.Command(chainPayload); err != nil || !r.OK {
		t.Fatalf("external chain failed: %v %+v", err, r)
	}

	hist, _ := h.mount.Store().CtlActivitySnapshot()
	if len(hist) != 4 {
		t.Fatalf("expected 4 recorded external commands (vault, pixel, chain vault, chain capture), got %d: %+v", len(hist), hist)
	}
	// Newest first: capture list, vault list, pixel, vault list.
	if hist[0].Command != ctl.CmdCapture || hist[1].Command != ctl.CmdVault || hist[2].Command != ctl.CmdPixel || hist[3].Command != ctl.CmdVault {
		t.Fatalf("unexpected history order: %+v", hist)
	}
	if !h.overlay.Active(h.nowFn()) || !h.overlay.NeedsAnimation(h.nowFn()) {
		t.Fatal("expected overlay active and animating while ctl hints are fresh")
	}
}

func TestOverlayCtlHintsLifecyclePassThroughAndLayoutAudit(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	// Hidden overlay becomes active purely from a ctl hint and returns to idle after TTL.
	if ov.Active(now) || ov.NeedsAnimation(now) {
		t.Fatal("expected fresh hidden overlay to be inactive")
	}

	ov.PushCtlHint(devtools.CtlActivityEvent{
		Seq:      1,
		Command:  ctl.CmdScreenshot,
		Summary:  "1280×800 (metal)",
		Category: devtools.CtlCatCapture,
		OK:       true,
		Duration: 3 * time.Millisecond,
		HintKind: devtools.CtlHintViewport,
	})
	ov.PushCtlHint(devtools.CtlActivityEvent{
		Seq:        2,
		Command:    ctl.CmdInput,
		Subcommand: "click",
		Summary:    "(200, 150) · save-btn",
		Category:   devtools.CtlCatInput,
		OK:         true,
		Duration:   800 * time.Microsecond,
		HintKind:   devtools.CtlHintPoint,
		HasPoint:   true,
		X:          200,
		Y:          150,
		HasRect:    true,
		Rect:       geom.RectF{X: 160, Y: 134, W: 80, H: 32},
		NodeID:     42,
		NodeLabel:  "save-btn",
	})
	ov.PushCtlHint(devtools.CtlActivityEvent{
		Seq:        3,
		Command:    ctl.CmdInput,
		Subcommand: "drag",
		Summary:    "(60,60) → (180,220)",
		Category:   devtools.CtlCatInput,
		OK:         true,
		HintKind:   devtools.CtlHintDrag,
		HasPoint:   true,
		X:          60,
		Y:          60,
		HasPoint2:  true,
		X2:         180,
		Y2:         220,
	})
	ov.PushCtlHint(devtools.CtlActivityEvent{
		Seq:      4,
		Command:  ctl.CmdNode,
		Summary:  "#77 · card",
		Category: devtools.CtlCatInspect,
		OK:       true,
		HintKind: devtools.CtlHintRect,
		HasRect:  true,
		Rect:     geom.RectF{X: 300, Y: 100, W: 180, H: 90},
		NodeID:   77,
	})

	if !ov.Active(now) || !ov.NeedsAnimation(now) {
		t.Fatal("expected overlay active & animating after PushCtlHint")
	}

	// Render at mid-enter, steady, and mid-fade timestamps.
	for _, dt := range []time.Duration{80 * time.Millisecond, 500 * time.Millisecond, 1650 * time.Millisecond} {
		tNow := now.Add(dt)
		if !ov.Render(720, 480, 1, false, tNow) {
			t.Fatalf("expected Overlay.Render active at +%v", dt)
		}
		if rep := uibridge.AuditLayout(ov.view); len(rep.Issues) > 0 {
			t.Fatalf("unexpected Overlay AuditLayout issues at +%v: %+v", dt, rep.Issues)
		}
	}

	// All ctl hints (reticle, rect, HUD toasts) must be strictly PassThrough.
	for _, pt := range [][2]float64{{200, 150}, {680, 22}, {350, 120}, {12, 12}} {
		if ov.RouteEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: pt[0], Y: pt[1], Button: 1}) {
			t.Fatalf("expected ctl hint at %v to be PassThrough", pt)
		}
	}

	// After TTL expires, overlay cleanly returns to inactive with zero animation work.
	expired := now.Add(ctlHintDefaultTTL + 100*time.Millisecond)
	if ov.Active(expired) {
		t.Fatal("expected overlay inactive after ctl hints expired")
	}
	if ov.NeedsAnimation(expired) {
		t.Fatal("expected NeedsAnimation=false once ctl hints expired")
	}
}
