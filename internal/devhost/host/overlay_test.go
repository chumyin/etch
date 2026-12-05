package host

import (
	"image"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
)

func TestOverlayErrorCardButtonsCopyAndDismiss(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Close()

	var copiedText string
	var copyCount atomic.Int32
	var dismissCount atomic.Int32
	ov.SetCallbacks(
		func(text string) {
			copiedText = text
			copyCount.Add(1)
		},
		func() {
			dismissCount.Add(1)
			ov.SetHidden()
		},
	)

	ov.SetError("Compile Error", "main.go:42: undefined: bogusSymbol\n\tnote: check imports")
	var plan scene.FramePlan
	vp := image.Rect(0, 0, 800, 520)
	_, _, active, _ := ov.BuildPlan(&plan, vp, 1, now)
	if !active || ov.view == nil {
		t.Fatalf("expected active error overlay with L2/L3 ui.View, active=%v view=%v", active, ov.view)
	}

	findTestID := func(id string) (geom.RectF, string, bool) {
		for _, n := range ov.view.DevTreeSnapshot() {
			if n.TestID == id {
				return n.Bounds, n.Label, true
			}
		}
		return geom.RectF{}, "", false
	}

	copyBounds, copyLabel, ok := findTestID("dev-overlay-copy")
	if !ok || copyLabel != "Copy Error" || copyBounds.W <= 0 || copyBounds.H <= 0 {
		t.Fatalf("dev-overlay-copy node invalid: ok=%v label=%q bounds=%+v", ok, copyLabel, copyBounds)
	}
	dismissBounds, dismissLabel, ok := findTestID("dev-overlay-dismiss")
	if !ok || dismissLabel != "Dismiss" || dismissBounds.W <= 0 || dismissBounds.H <= 0 {
		t.Fatalf("dev-overlay-dismiss node invalid: ok=%v label=%q bounds=%+v", ok, dismissLabel, dismissBounds)
	}

	clickAt := func(x, y float64) {
		ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: x, Y: y})
		ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: x, Y: y, Button: 0, Clicks: 1})
		ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: x, Y: y, Button: 0, Clicks: 1})
	}

	// Click Copy Error -> callback fires with full error payload and button updates to "Copied".
	clickAt(copyBounds.X+copyBounds.W*0.5, copyBounds.Y+copyBounds.H*0.5)
	if copyCount.Load() != 1 {
		t.Fatalf("expected Copy Error click to invoke onCopy once, got %d", copyCount.Load())
	}
	if !strings.Contains(copiedText, "Compile Error") || !strings.Contains(copiedText, "main.go:42: undefined: bogusSymbol") {
		t.Fatalf("unexpected copied payload: %q", copiedText)
	}
	_, _, activeCopied, _ := ov.BuildPlan(&plan, vp, 1, now.Add(50*time.Millisecond))
	if !activeCopied {
		t.Fatal("expected error overlay to remain active after Copy")
	}
	if _, updatedLabel, ok := findTestID("dev-overlay-copy"); !ok || updatedLabel != "Copied" {
		t.Fatalf("expected Copy button label to become %q, got ok=%v label=%q", "Copied", ok, updatedLabel)
	}

	// Scroll error well with PointerScroll cleanly without panics or dismissing.
	out, repaint := ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerScroll, X: 400, Y: 280, DY: -40})
	if out != driver.OutcomeHandled || !repaint {
		t.Fatalf("expected scroll inside error overlay handled+repaint, got out=%v repaint=%v", out, repaint)
	}

	// Click Dismiss -> invokes onDismiss and hides overlay.
	clickAt(dismissBounds.X+dismissBounds.W*0.5, dismissBounds.Y+dismissBounds.H*0.5)
	if dismissCount.Load() != 1 {
		t.Fatalf("expected Dismiss click to invoke onDismiss once, got %d", dismissCount.Load())
	}
	if ov.Mode() != OverlayHidden {
		t.Fatalf("expected OverlayHidden after Dismiss, got %v", ov.Mode())
	}
}

func TestLiveHostErrorOverlayEscapeAndInputIsolation(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "ErrInteractTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	h.SetError("Runtime Panic", "panic: nil pointer dereference")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(mockB.Windows()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if len(mockB.Windows()) != 1 {
		t.Fatalf("expected 1 standby window, got %d", len(mockB.Windows()))
	}
	mw := mockB.Windows()[0]

	var outA, outEsc driver.EventOutcome
	h.onMainSync(func() {
		outA = mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.KeyPressed, Key: driver.KeyA})
		outEsc = mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.KeyPressed, Key: driver.KeyEscape})
	})
	if outA != driver.OutcomeIgnored {
		t.Fatalf("KeyPressed(KeyA) during error overlay = %v, want OutcomeIgnored", outA)
	}
	if outEsc != driver.OutcomeHandled {
		t.Fatalf("KeyPressed(KeyEscape) during error overlay = %v, want OutcomeHandled", outEsc)
	}
	if h.overlay.Mode() != OverlayHidden {
		t.Fatalf("expected OverlayHidden after Escape key, got %v", h.overlay.Mode())
	}
}
