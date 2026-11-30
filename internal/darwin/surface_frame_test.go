//go:build darwin && !ios

package darwin

import (
	"testing"
	"time"

	"github.com/ekesti/etch/internal/platform"
)

// frameHandler is a window handler that leaves the paced frames it is
// sent to draw later while wait is true.
type frameHandler struct {
	platform.WindowHandler
	wait   bool
	paced  []bool
	events []platform.SurfaceEvent
}

func (h *frameHandler) SurfaceEvent(ev platform.SurfaceEvent) bool {
	if ev.Kind != platform.SurfaceFrame {
		return false
	}
	h.paced = append(h.paced, ev.Paced)
	h.events = append(h.events, ev)
	return ev.Paced && h.wait
}

// TestDeferredFrames checks that the display link keeps running while the
// content leaves a paced frame to draw later, and only then: once FrameNow
// draws it, and once the content draws any other frame instead (as a
// resize's, or a paced one it can draw), which draws what the one left
// would have, as the content then never calls FrameNow for it.
func TestDeferredFrames(t *testing.T) {
	h := &frameHandler{}
	s := &surface{w: &window{h: h}}
	h.wait = true
	s.frameNow(true)
	if !s.deferred {
		t.Fatal("a paced frame left to draw later: not deferred")
	}
	h.wait = false
	s.FrameNow()
	if s.deferred || h.paced[len(h.paced)-1] {
		t.Fatalf("drawn at once: deferred %v, sent paced %v", s.deferred, h.paced[len(h.paced)-1])
	}

	// A frame AppKit displays, not paced, draws the one left.
	h.wait = true
	s.frameNow(true)
	s.frameNow(false)
	if s.deferred {
		t.Fatal("a frame drawn meanwhile left the link running")
	}

	// A paced frame the content draws, as after its renderer was let go.
	s.frameNow(true)
	h.wait = false
	s.frameNow(true)
	if s.deferred {
		t.Fatal("a paced frame drawn left the link running")
	}

	// Refreshes passing while the content waits keep it deferred.
	h.wait = true
	s.frameNow(true)
	s.frameNow(true)
	if !s.deferred {
		t.Fatal("refreshes passing while the content waits: not deferred")
	}
}

// TestDrawSoon checks that a frame asked for after a pause draws from the
// backend's queue, outside AppKit's display of views (#883), once however
// often it is asked for meanwhile, and not at all when another drew
// first, as a resize's does when AppKit displays the view, unless it was
// asked for again after that one.
func TestDrawSoon(t *testing.T) {
	h := &frameHandler{}
	b := &Backend{bySurface: map[id]*surface{}}
	s := &surface{w: &window{b: b, h: h}, view: 1}
	b.bySurface[s.view] = s
	s.drawSoon()
	s.drawSoon()
	if len(h.paced) != 0 {
		t.Fatal("drew at once")
	}
	drainMainQueue()
	if len(h.paced) != 1 || h.paced[0] {
		t.Fatalf("frames drawn from the queue: %v, want one not paced", h.paced)
	}

	s.drawSoon()
	s.frameNow(false)
	drainMainQueue()
	if len(h.paced) != 2 {
		t.Fatalf("drew %d frames, want the one drawn meanwhile alone", len(h.paced)-1)
	}

	// One asked for after the frame drawn meanwhile, as once the window
	// whose first frame AppKit drew while the window was out of sight
	// shows (SurfaceShown), still draws: dropped with the first, what
	// moves would stop for good.
	s.drawSoon()
	s.frameNow(false)
	s.drawSoon()
	drainMainQueue()
	if len(h.paced) != 4 || s.soon {
		t.Fatalf("asked for after the frame drawn meanwhile: drew %d frames from the queue, want 1", len(h.paced)-3)
	}

	// A window closed meanwhile draws none.
	s.drawSoon()
	s.w.closed = true
	drainMainQueue()
	if len(h.paced) != 4 || s.soon {
		t.Fatalf("a closed window drew %d frames (soon %v)", len(h.paced)-4, s.soon)
	}
}

func TestRenderHostAndCompositorCaps(t *testing.T) {
	s := &surface{w: &window{}}
	var host platform.RenderHost = s
	var comp platform.CompositorHost = s
	if host == nil || comp == nil {
		t.Fatal("surface must satisfy RenderHost and CompositorHost")
	}

	caps := s.Caps()
	wantBase := platform.CapEmbeddedViews | platform.CapCompositorTree | platform.CapMetalLayer
	if !caps.Has(wantBase) {
		t.Fatalf("Caps() = %#x, missing base caps %#x", caps, wantBase)
	}
	if caps.Has(platform.CapDisplayLink) || caps.Has(platform.CapFrameRateControl) {
		t.Fatalf("Caps() without display link unexpectedly set link caps: %#x", caps)
	}
	if caps.Has(platform.CapVibrancy) {
		t.Fatalf("Caps() without material unexpectedly set CapVibrancy: %#x", caps)
	}

	s.link = 1
	s.w.effect = 1
	caps = s.Caps()
	wantFull := wantBase | platform.CapDisplayLink | platform.CapFrameRateControl | platform.CapVibrancy
	if !caps.Has(wantFull) {
		t.Fatalf("Caps() = %#x, missing expected caps %#x", caps, wantFull)
	}

	s.metal = 42
	native := s.Native()
	if native.View != 0 || native.Layer != 0 || native.MetalLayer != 42 {
		t.Fatalf("Native() = %+v, want MetalLayer=42 and zero View/Layer", native)
	}
}

func TestRequestFrameImmediateVsPaced(t *testing.T) {
	h := &frameHandler{}
	b := &Backend{bySurface: map[id]*surface{}}
	s := &surface{w: &window{b: b, h: h}}
	b.bySurface[0] = s

	// Recently drew: FramePaced schedules a paced timer without queuing drawSoon.
	s.lastFrame = time.Now()
	s.RequestFrame(platform.FramePaced)
	if !s.timing || s.soon {
		t.Fatalf("FramePaced with recent frame: timing=%v soon=%v, want timing=true soon=false", s.timing, s.soon)
	}
	drainMainQueue()
	if len(h.events) != 0 {
		t.Fatalf("FramePaced drained %d frames immediately, want 0", len(h.events))
	}

	// FrameImmediate bypasses a pending paced fallback timer and queues drawSoon.
	s.lastFrame = time.Now()
	s.RequestFrame(platform.FrameImmediate)
	if !s.soon {
		t.Fatalf("FrameImmediate while timing=true: soon=%v, want true", s.soon)
	}
	s.timing = false
	drainMainQueue()
	if len(h.events) != 1 {
		t.Fatalf("FrameImmediate drained %d frames, want 1", len(h.events))
	}
	ev := h.events[0]
	if ev.Paced {
		t.Fatal("FrameImmediate event unexpectedly marked Paced=true")
	}
	if ev.Timestamp <= 0 {
		t.Fatalf("FrameImmediate Timestamp = %v, want > 0", ev.Timestamp)
	}
	if ev.RefreshPeriod <= 0 {
		t.Fatalf("FrameImmediate RefreshPeriod = %v, want > 0", ev.RefreshPeriod)
	}

	// Closed window ignores RequestFrame completely.
	s.w.closed = true
	s.RequestFrame(platform.FrameImmediate)
	if s.soon || s.timing {
		t.Fatalf("closed window RequestFrame set soon=%v timing=%v", s.soon, s.timing)
	}
}

func TestDisplayLinkTiming(t *testing.T) {
	now := 10 * time.Second
	fallback := time.Second / 60

	target, refresh := displayLinkTiming(now, 100.0, 100.0+1.0/120.0, true, 1.0/120.0, fallback)
	if refresh < 8*time.Millisecond || refresh > 9*time.Millisecond {
		t.Fatalf("120Hz refresh = %v, want ~8.33ms", refresh)
	}
	if target <= now || target-now != refresh {
		t.Fatalf("target = %v (delta %v), want now+%v", target, target-now, refresh)
	}

	// Negative delta clamps TargetPresent to >= now.
	target, refresh = displayLinkTiming(now, 100.010, 100.005, true, 0, fallback)
	if target != now {
		t.Fatalf("clamped target = %v, want %v", target, now)
	}
	if refresh != fallback {
		t.Fatalf("fallback refresh = %v, want %v", refresh, fallback)
	}
}

func TestSetOpaqueCachingAndMaterialOverride(t *testing.T) {
	s := &surface{w: &window{}}

	// Initial opaque=true applies cleanly.
	s.SetOpaque(true)
	if !s.opaqueSet || !s.opaque {
		t.Fatalf("after SetOpaque(true): opaqueSet=%v opaque=%v, want true/true", s.opaqueSet, s.opaque)
	}

	// Redundant call with identical effective opacity is a no-op (even if a fake
	// metal id were present, it must not dereference ObjC).
	s.metal = 1
	s.SetOpaque(true)
	if !s.opaqueSet || !s.opaque {
		t.Fatalf("redundant SetOpaque(true): opaqueSet=%v opaque=%v", s.opaqueSet, s.opaque)
	}
	s.metal = 0

	// Enabling vibrancy (ShowsMaterial) forces effective opacity to false.
	s.w.effect = 1
	s.SetOpaque(true)
	if !s.opaqueSet || s.opaque {
		t.Fatalf("with vibrancy SetOpaque(true): opaqueSet=%v opaque=%v, want true/false", s.opaqueSet, s.opaque)
	}

	// Calling SetOpaque(false) while vibrancy already forced effective=false is redundant.
	s.metal = 1
	s.SetOpaque(false)
	s.metal = 0

	// Removing vibrancy restores wantOpaque automatically via syncOpacity().
	s.SetOpaque(true)
	s.w.effect = 0
	s.syncOpacity()
	if !s.opaque {
		t.Fatal("after clearing vibrancy, syncOpacity() should restore opaque=true")
	}
	// Enabling vibrancy forces opaque=false automatically via syncOpacity().
	s.w.effect = 1
	s.syncOpacity()
	if s.opaque {
		t.Fatal("after enabling vibrancy, syncOpacity() should force opaque=false")
	}
}

func TestSetResidencyTransitions(t *testing.T) {
	s := &surface{w: &window{}}

	// Active and Tier1A keep a running link active.
	s.linkRunning = true
	s.SetResidency(platform.ResidencyActive)
	if s.residency != platform.ResidencyActive || !s.linkRunning {
		t.Fatalf("ResidencyActive: residency=%v linkRunning=%v", s.residency, s.linkRunning)
	}
	s.SetResidency(platform.ResidencyTier1A)
	if s.residency != platform.ResidencyTier1A || !s.linkRunning {
		t.Fatalf("ResidencyTier1A: residency=%v linkRunning=%v", s.residency, s.linkRunning)
	}

	// Tier1B does not pause while a frame is due or deferred.
	s.due = true
	s.SetResidency(platform.ResidencyTier1B)
	if s.residency != platform.ResidencyTier1B || !s.linkRunning {
		t.Fatalf("ResidencyTier1B while due: residency=%v linkRunning=%v", s.residency, s.linkRunning)
	}
	s.due = false
	s.deferred = true
	s.SetResidency(platform.ResidencyTier1B)
	if !s.linkRunning {
		t.Fatal("ResidencyTier1B while deferred unexpectedly paused link")
	}

	// Tier1B pauses when neither due nor deferred.
	s.deferred = false
	s.SetResidency(platform.ResidencyTier1B)
	if s.linkRunning {
		t.Fatal("ResidencyTier1B while idle did not pause link")
	}

	// ResidencyHidden pauses link immediately.
	s.linkRunning = true
	s.due = true
	s.SetResidency(platform.ResidencyHidden)
	if s.residency != platform.ResidencyHidden || s.linkRunning {
		t.Fatalf("ResidencyHidden: residency=%v linkRunning=%v, want paused", s.residency, s.linkRunning)
	}

	// ResidencyLowMemory pauses link immediately.
	s.linkRunning = true
	s.deferred = true
	s.SetResidency(platform.ResidencyLowMemory)
	if s.residency != platform.ResidencyLowMemory || s.linkRunning {
		t.Fatalf("ResidencyLowMemory: residency=%v linkRunning=%v, want paused", s.residency, s.linkRunning)
	}
}

func TestSyncCompositorZeroAllocAndFallback(t *testing.T) {
	s := &surface{w: &window{}}

	supported := []platform.CompositorLayer{
		{
			ID:      1,
			Kind:    platform.CompositorVibrancy,
			Opacity: 1,
			Rect:    platform.RectF{X: 0, Y: 0, W: 240, H: 600},
		},
		{
			ID:      2,
			Kind:    platform.CompositorNativeView,
			ZOrder:  1,
			Opacity: 1,
			Handle:  0x1234,
			Rect:    platform.RectF{X: 240, Y: 0, W: 600, H: 600},
		},
	}

	if !s.SyncCompositor(supported) {
		t.Fatal("SyncCompositor rejected supported vibrancy + native view layers")
	}

	// Unchanged layer list must take the fast path with zero allocations.
	allocs := testing.AllocsPerRun(100, func() {
		if !s.SyncCompositor(supported) {
			t.Fatal("unchanged SyncCompositor returned false")
		}
	})
	if allocs != 0 {
		t.Fatalf("unchanged SyncCompositor allocs = %v, want 0", allocs)
	}

	// Unsupported video layer triggers GPU fallback (false).
	withVideo := []platform.CompositorLayer{
		supported[0],
		{ID: 3, Kind: platform.CompositorVideo, Opacity: 1},
	}
	if s.SyncCompositor(withVideo) {
		t.Fatal("SyncCompositor accepted unsupported CompositorVideo layer")
	}
	// Unchanged rejected state remains false with zero allocations.
	allocs = testing.AllocsPerRun(100, func() {
		if s.SyncCompositor(withVideo) {
			t.Fatal("unchanged rejected SyncCompositor returned true")
		}
	})
	if allocs != 0 {
		t.Fatalf("unchanged rejected SyncCompositor allocs = %v, want 0", allocs)
	}

	// Unsupported idle animation layer also triggers GPU fallback (false).
	withIdleAnim := []platform.CompositorLayer{
		{ID: 4, Kind: platform.CompositorIdleAnim, Opacity: 1},
	}
	if s.SyncCompositor(withIdleAnim) {
		t.Fatal("SyncCompositor accepted unsupported CompositorIdleAnim layer")
	}

	// Returning to empty or supported layers accepts promotion again.
	if !s.SyncCompositor(nil) {
		t.Fatal("SyncCompositor(nil) returned false, want true")
	}
	if !s.SyncCompositor(supported) {
		t.Fatal("SyncCompositor(supported) after fallback returned false, want true")
	}
}

func TestPlaceViewsDiffZeroAlloc(t *testing.T) {
	s := &surface{w: &window{}}

	// Initial empty placement initializes state without AppKit calls.
	s.PlaceViews(nil)
	if !s.placedInit || len(s.placed) != 0 {
		t.Fatalf("after PlaceViews(nil): placedInit=%v len=%d", s.placedInit, len(s.placed))
	}
	allocs := testing.AllocsPerRun(100, func() {
		s.PlaceViews(nil)
	})
	if allocs != 0 {
		t.Fatalf("unchanged empty PlaceViews allocs = %v, want 0", allocs)
	}

	// Unchanged non-empty placement short-circuits with zero AppKit calls and zero allocs.
	views := []platform.ViewPlacement{
		{
			Frame:   platform.RectF{X: 10, Y: 20, W: 300, H: 200},
			Clip:    platform.RectF{X: 10, Y: 20, W: 300, H: 200},
			Opacity: 1,
		},
	}
	s.placed = append(s.placed[:0], views...)
	s.placedHeight = 0
	s.placedInit = true
	allocs = testing.AllocsPerRun(100, func() {
		s.PlaceViews(views)
	})
	if allocs != 0 {
		t.Fatalf("unchanged PlaceViews allocs = %v, want 0", allocs)
	}
}
