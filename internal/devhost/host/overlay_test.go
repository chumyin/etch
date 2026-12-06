package host

import (
	"image"
	"math"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	kitoverlay "github.com/ekesti/etch/kit/overlay"
)

func TestOverlayErrorCardButtonsCopyAndDismiss(t *testing.T) {
	t.Parallel()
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
		for _, n := range ov.view.Dev().TreeSnapshot() {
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
	t.Parallel()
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

func TestOverlayPersistentPillExpandShrinkAndVerticalMorph(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	ov.SetAlwaysShowPill(true)
	defer ov.Close()

	var plan scene.FramePlan
	vp := image.Rect(0, 0, 800, 600)

	pillBounds := func() geom.RectF {
		if ov.view == nil {
			t.Fatal("overlay view not initialized")
		}
		for _, n := range ov.view.Dev().TreeSnapshot() {
			if n.TestID == "dev-reload-pill" {
				return n.Bounds
			}
		}
		t.Fatal("dev-reload-pill node not found")
		return geom.RectF{}
	}

	stepFrames := func(n int) (active, animateMore bool) {
		for range n {
			now = now.Add(16 * time.Millisecond)
			_, _, active, animateMore = ov.BuildPlan(&plan, vp, 1, now)
		}
		return active, animateMore
	}

	settleOverlay := func() {
		for range 180 {
			now = now.Add(16 * time.Millisecond)
			_, _, _, more := ov.BuildPlan(&plan, vp, 1, now)
			if !more {
				return
			}
		}
	}

	// 1. Idle frame settles immediately as a compact bottom-center horizontal capsule with 36px rail height.
	_, _, active, animateMore := ov.BuildPlan(&plan, vp, 1, now)
	if !active || animateMore {
		t.Fatalf("expected active settled idle pill on frame 1, active=%v animateMore=%v", active, animateMore)
	}
	initialNodeCount := len(ov.view.Dev().TreeSnapshot())
	idleB := pillBounds()
	if !(idleB.W > idleB.H && idleB.H == 36 && idleB.Y > 540) {
		t.Fatalf("unexpected initial idle pill bounds: %+v", idleB)
	}

	// 2. Enter Building -> pill smoothly expands horizontally while keeping constant 36px rail height.
	ov.SetBuilding("Rebuilding dashboard.go")
	stepFrames(3)
	midExpand := pillBounds()
	if !(midExpand.W > idleB.W) || midExpand.H != 36 {
		t.Fatalf("expected expanding width with constant 36px height during Building: %+v (idle %+v)", midExpand, idleB)
	}
	now = now.Add(600 * time.Millisecond)
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	settleOverlay()
	buildB := pillBounds()
	if buildB.H != 36 || !(buildB.W > idleB.W+20) {
		t.Fatalf("unexpected settled Building pill bounds: %+v (idle %+v)", buildB, idleB)
	}

	// 3. Complete Synced -> after syncedDisplayTTL, pill smoothly shrinks back to exact idle bounds & node count.
	ov.SetSynced(42 * time.Millisecond)
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	now = now.Add(syncedDisplayTTL + 20*time.Millisecond)
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	settleOverlay()
	shrunkB := pillBounds()
	if shrunkB != idleB {
		t.Fatalf("expected shrunk idle pill bounds %+v to match initial idle %+v", shrunkB, idleB)
	}
	if gotNodes := len(ov.view.Dev().TreeSnapshot()); gotNodes != initialNodeCount {
		t.Fatalf("expected zero stale child nodes after refresh cycle: got %d nodes, want %d", gotNodes, initialNodeCount)
	}
	_, _, _, idleMore := ov.BuildPlan(&plan, vp, 1, now.Add(50*time.Millisecond))
	if idleMore {
		t.Fatal("expected animateMore=false once persistent idle pill has settled")
	}

	// 4. Drag pill near left boundary -> morphs live to Vertical with constant 36px rail width.
	startCX := float64(shrunkB.X + shrunkB.W*0.5)
	startCY := float64(shrunkB.Y + shrunkB.H*0.5)
	ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: startCX, Y: startCY, Button: 0, Clicks: 1, Timestamp: ov.nowDur()})
	now = now.Add(200 * time.Millisecond)
	ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 24, Y: 300, Timestamp: ov.nowDur()})
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	now = now.Add(50 * time.Millisecond)
	ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: 24, Y: 300, Button: 0, Timestamp: ov.nowDur()})
	settleOverlay()
	if got := ov.DockState(); got.Edge != kitoverlay.DockLeft {
		t.Fatalf("expected DockLeft after left-edge drag, got %+v", got)
	}
	leftB := pillBounds()
	if !(leftB.X == 18 && leftB.W == 36 && leftB.H == idleB.W) {
		t.Fatalf("expected rotated vertical left-docked pill to swap dimensions (W=36, H=%v): got %+v", idleB.W, leftB)
	}
	hasRotatedLayer := false
	for _, l := range plan.Layers {
		if l.Visible() &&
			math.Abs(float64(l.Transform[0])) < 1e-3 &&
			math.Abs(float64(l.Transform[1]-1)) < 1e-3 &&
			math.Abs(float64(l.Transform[2]+1)) < 1e-3 &&
			math.Abs(float64(l.Transform[3])) < 1e-3 {
			hasRotatedLayer = true
			break
		}
	}
	if !hasRotatedLayer {
		t.Fatal("expected visible 90-degree rotated layer for vertically docked pill")
	}

	// Entering Building while docked Left extends vertical length with constant 36px rail width.
	ov.SetBuilding("Rebuilding dashboard.go")
	now = now.Add(600 * time.Millisecond)
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	settleOverlay()
	buildLeftB := pillBounds()
	if buildLeftB.W != 36 || !(buildLeftB.H > leftB.H) {
		t.Fatalf("expected vertical Building pill to extend height with constant 36px width: %+v (idle %+v)", buildLeftB, leftB)
	}
	ov.SetSynced(25 * time.Millisecond)
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	now = now.Add(syncedDisplayTTL + 20*time.Millisecond)
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	settleOverlay()
	leftB = pillBounds()

	// 5. Drag pill near top boundary -> morphs back to Horizontal (H=36) on DockTop.
	ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: float64(leftB.X + leftB.W*0.5), Y: float64(leftB.Y + leftB.H*0.5), Button: 0, Clicks: 1, Timestamp: ov.nowDur()})
	now = now.Add(200 * time.Millisecond)
	ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 400, Y: 24, Timestamp: ov.nowDur()})
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	now = now.Add(50 * time.Millisecond)
	ov.HandleEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: 400, Y: 24, Button: 0, Timestamp: ov.nowDur()})
	settleOverlay()
	if got := ov.DockState(); got.Edge != kitoverlay.DockTop {
		t.Fatalf("expected DockTop after top-edge drag, got %+v", got)
	}
	topB := pillBounds()
	if !(topB.Y == 18 && topB.H == 36 && topB.W == idleB.W) {
		t.Fatalf("expected horizontal top-docked 36px pill bounds (W=%v, H=36), got %+v", idleB.W, topB)
	}
}

func TestLiveHostPersistentPillDragInterceptAndClientPassThrough(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	var clockMu sync.Mutex
	now := time.Unix(1700000000, 0)
	advanceClock := func(d time.Duration) time.Time {
		clockMu.Lock()
		now = now.Add(d)
		t := now
		clockMu.Unlock()
		return t
	}
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "PersistentPillTest",
		AlwaysShowPill: true,
		NowFn:          nowFn,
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

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	if !h.ready.Load() {
		t.Fatal("host failed to become ready")
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{
			Title:  "PersistentPillTest",
			Width:  800,
			Height: 600,
		}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
	})
	if len(mockB.Windows()) != 1 {
		t.Fatalf("expected 1 window, got %d", len(mockB.Windows()))
	}
	mw := mockB.Windows()[0]

	// Attach a mock client session over net.Pipe to observe forwarded SurfaceEvents.
	cConn, sConn := net.Pipe()
	t.Cleanup(func() { _ = cConn.Close() })
	sess := &clientSession{
		h:        h,
		conn:     sConn,
		writer:   proto.NewFrameWriter(sConn),
		syncWait: make(map[uint64]chan proto.SyncReply),
	}
	h.sessMu.Lock()
	h.nextSessID++
	sess.id = h.nextSessID
	h.activeSess = sess
	h.sessMu.Unlock()
	t.Cleanup(sess.close)

	var recvMu sync.Mutex
	var clientEvents []proto.SurfaceEventMsg
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgSurfaceEvent {
				if msg, err := proto.DecodeSurfaceEvent(raw); err == nil {
					recvMu.Lock()
					clientEvents = append(clientEvents, msg)
					recvMu.Unlock()
				}
			}
		}
	}()

	// Render initial composite frame so overlay hit index has persistent pill bounds.
	var pillCenterX, pillCenterY float64
	h.onMainSync(func() {
		h.renderCompositeOnMain()
		for _, n := range h.overlay.view.Dev().TreeSnapshot() {
			if n.TestID == "dev-reload-pill" {
				pillCenterX = float64(n.Bounds.X + n.Bounds.W*0.5)
				pillCenterY = float64(n.Bounds.Y + n.Bounds.H*0.5)
				break
			}
		}
	})
	if pillCenterX == 0 || pillCenterY == 0 {
		t.Fatal("failed to locate initial dev-reload-pill bounds")
	}

	// 1. Click outside the pill -> passes straight through to client session.
	h.onMainSync(func() {
		if h.overlay.ContainsPoint(80, 80) {
			t.Fatal("expected (80, 80) to be outside persistent pill")
		}
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: 80, Y: 80, Button: 0, Clicks: 1})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: 80, Y: 80, Button: 0, Clicks: 1})
	})

	passDeadline := time.Now().Add(time.Second)
	for time.Now().Before(passDeadline) {
		recvMu.Lock()
		n := len(clientEvents)
		recvMu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	recvMu.Lock()
	outsideCount := len(clientEvents)
	clientEvents = clientEvents[:0]
	recvMu.Unlock()
	if outsideCount != 2 {
		t.Fatalf("expected 2 client pointer events outside pill, got %d", outsideCount)
	}

	// 2. Drag starting inside the pill to left edge -> host intercepts all drag events and docks DockLeft.
	h.onMainSync(func() {
		ts := h.overlay.nowDur()
		outDown := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: pillCenterX, Y: pillCenterY, Button: 0, Clicks: 1, Timestamp: ts})
		if outDown != driver.OutcomeHandled {
			t.Fatalf("PointerDown inside pill = %v, want OutcomeHandled", outDown)
		}
		advanceClock(200 * time.Millisecond)
		outMove := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 24, Y: 300, Timestamp: h.overlay.nowDur()})
		if outMove != driver.OutcomeHandled {
			t.Fatalf("PointerMove during pill drag = %v, want OutcomeHandled", outMove)
		}
		advanceClock(50 * time.Millisecond)
		outUp := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: 24, Y: 300, Button: 0, Timestamp: h.overlay.nowDur()})
		if outUp != driver.OutcomeHandled {
			t.Fatalf("PointerUp during pill drag = %v, want OutcomeHandled", outUp)
		}
		for range 120 {
			advanceClock(16 * time.Millisecond)
			h.renderCompositeOnMain()
		}
	})

	// Give client pipe reader a brief beat to ensure zero intercepted events leaked to client.
	time.Sleep(25 * time.Millisecond)
	recvMu.Lock()
	leakedCount := len(clientEvents)
	recvMu.Unlock()
	if leakedCount != 0 {
		t.Fatalf("expected 0 leaked pointer events to client while dragging pill, got %d", leakedCount)
	}
	if got := h.overlay.DockState(); got.Edge != kitoverlay.DockLeft {
		t.Fatalf("expected live host persistent pill docked on DockLeft, got %+v", got)
	}
}
