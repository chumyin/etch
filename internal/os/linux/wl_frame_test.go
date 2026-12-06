//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

type stubWindowHandler struct {
	driver.WindowHandler
	events []driver.SurfaceEvent
}

func (h *stubWindowHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	h.events = append(h.events, ev)
	return driver.OutcomeHandled
}

func setupTestWaylandSurface(t *testing.T) (*surface, *stubWindowHandler, *int, *int, *[]ptr, *[]ptr) {
	t.Helper()
	origIdle := gIdleAddFull
	origRemove := gSourceRemove
	origTick := gtkWidgetAddTickCallback
	origVis := gtkWidgetGetVisible
	origWin := gtkWidgetGetWindow
	origScale := gtkWidgetGetScaleFactor
	origHasWin := gtkWidgetGetHasWindow
	origAlloc := gtkWidgetGetAllocation
	origQueueDraw := gtkWidgetQueueDraw
	origAvail := wlFrameAvailHook
	origCreate := wlSurfaceFrameHook
	origDestroy := wlDestroyCBHook
	t.Cleanup(func() {
		gIdleAddFull = origIdle
		gSourceRemove = origRemove
		gtkWidgetAddTickCallback = origTick
		gtkWidgetGetVisible = origVis
		gtkWidgetGetWindow = origWin
		gtkWidgetGetScaleFactor = origScale
		gtkWidgetGetHasWindow = origHasWin
		gtkWidgetGetAllocation = origAlloc
		gtkWidgetQueueDraw = origQueueDraw
		wlFrameAvailHook = origAvail
		wlSurfaceFrameHook = origCreate
		wlDestroyCBHook = origDestroy
	})

	var idleAdds, tickAdds int
	var createdCBs, destroyedCBs []ptr
	nextIdleID := uint32(10)
	nextCB := ptr(0x1000)

	gIdleAddFull = func(priority int32, fn, data, notify ptr) uint32 {
		idleAdds++
		nextIdleID++
		return nextIdleID
	}
	gSourceRemove = func(uint32) bool { return true }
	gtkWidgetAddTickCallback = func(w, cb, data, notify ptr) uint32 {
		tickAdds++
		return uint32(tickAdds)
	}
	gtkWidgetGetVisible = func(ptr) bool { return true }
	gtkWidgetGetScaleFactor = func(ptr) int32 { return 1 }
	gtkWidgetGetHasWindow = func(ptr) bool { return true }
	gtkWidgetGetAllocation = func(ptr, *gdkRectangle) {}
	gtkWidgetQueueDraw = func(ptr) {}
	gtkWidgetGetWindow = func(w ptr) ptr {
		if w == 0 {
			return 0
		}
		return 0x200
	}
	wlFrameAvailHook = func() bool { return true }
	wlSurfaceFrameHook = func(wlSurf, data ptr) ptr {
		nextCB++
		createdCBs = append(createdCBs, nextCB)
		return nextCB
	}
	wlDestroyCBHook = func(cb ptr) {
		destroyedCBs = append(destroyedCBs, cb)
	}

	h := &stubWindowHandler{}
	b := &Backend{
		waylandDisplay: 0x100,
		waylandSurface: func(ptr) ptr { return 0x300 },
	}
	w := &window{id: 1, b: b, win: 0x400, h: h}
	s := &surface{w: w, drawn: true}
	return s, h, &idleAdds, &tickAdds, &createdCBs, &destroyedCBs
}

func TestWaylandFramePacingLifecycle(t *testing.T) {
	s, h, idleAdds, tickAdds, createdCBs, destroyedCBs := setupTestWaylandSurface(t)

	// Idle -> RequestFrame schedules redraw idle once (coalescing repeats).
	s.RequestFrame(driver.FramePaced)
	s.RequestFrame(driver.FrameImmediate)
	if *idleAdds != 1 || *tickAdds != 0 {
		t.Fatalf("after RequestFrame: idleAdds=%d tickAdds=%d, want 1, 0", *idleAdds, *tickAdds)
	}

	// Idle fires -> dispatches paced SurfaceFrame, then backend presents and arms wl_callback.
	s.onWLFrameIdle()
	if len(h.events) != 1 || h.events[0].Kind != driver.SurfaceFrame || !h.events[0].Paced {
		t.Fatalf("events after onWLFrameIdle = %+v, want 1 paced SurfaceFrame", h.events)
	}
	s.WillPresent()
	s.DidPresent(true)
	if len(*createdCBs) != 1 || s.wlFrameCB != (*createdCBs)[0] {
		t.Fatalf("createdCBs=%v wlFrameCB=%#x, want 1 armed callback", *createdCBs, s.wlFrameCB)
	}

	// RequestFrame while wlFrameCB is armed only marks wlFrameDirty without queuing idle.
	s.RequestFrame(driver.FramePaced)
	s.RequestFrame(driver.FramePaced)
	if *idleAdds != 1 || !s.wlFrameDirty {
		t.Fatalf("while armed: idleAdds=%d dirty=%v, want 1, true", *idleAdds, s.wlFrameDirty)
	}

	// Compositor wl_callback.done arrives -> destroys cb, clears wlFrameCB, schedules next idle.
	cb1 := (*createdCBs)[0]
	s.onWLFrameDone(cb1)
	if s.wlFrameCB != 0 || len(*destroyedCBs) != 1 || (*destroyedCBs)[0] != cb1 {
		t.Fatalf("after done: wlFrameCB=%#x destroyed=%v, want 0 and [%#x]", s.wlFrameCB, *destroyedCBs, cb1)
	}
	if *idleAdds != 2 {
		t.Fatalf("after done with dirty=true: idleAdds=%d, want 2", *idleAdds)
	}

	// Next frame finishes with no further RequestFrame: done clears wlFrameCB and stays idle.
	s.onWLFrameIdle()
	s.WillPresent()
	s.DidPresent(true)
	cb2 := (*createdCBs)[1]
	s.onWLFrameDone(cb2)
	if s.wlFrameCB != 0 || *idleAdds != 2 {
		t.Fatalf("after clean done: wlFrameCB=%#x idleAdds=%d, want 0 and 2", s.wlFrameCB, *idleAdds)
	}
}

func TestWaylandDidPresentFailureCancelsNewlyArmedCallback(t *testing.T) {
	s, _, _, _, createdCBs, destroyedCBs := setupTestWaylandSurface(t)

	s.WillPresent()
	if len(*createdCBs) != 1 || s.wlFrameCB == 0 {
		t.Fatalf("WillPresent did not arm callback: created=%v cb=%#x", *createdCBs, s.wlFrameCB)
	}
	s.DidPresent(false)
	if s.wlFrameCB != 0 || len(*destroyedCBs) != 1 || (*destroyedCBs)[0] != (*createdCBs)[0] {
		t.Fatalf("DidPresent(false) did not cancel armed cb: cb=%#x destroyed=%v", s.wlFrameCB, *destroyedCBs)
	}
}

func TestWaylandSoftwareFallbackUsesGTKTick(t *testing.T) {
	s, _, idleAdds, tickAdds, _, _ := setupTestWaylandSurface(t)

	s.PresentDamage(nil, 0, 0, 0, []image.Rectangle{})
	if !s.usedSoftware {
		t.Fatal("PresentDamage did not mark usedSoftware=true")
	}
	s.RequestFrame(driver.FramePaced)
	if *tickAdds != 1 || *idleAdds != 0 {
		t.Fatalf("software fallback: tickAdds=%d idleAdds=%d, want 1, 0", *tickAdds, *idleAdds)
	}

	s.usedSoftware = false
	s.PresentPixels(nil, 0, 0, 0)
	if !s.usedSoftware {
		t.Fatal("PresentPixels did not mark usedSoftware=true")
	}
}
