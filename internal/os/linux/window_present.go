//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"errors"
	"image"
	"time"

	"github.com/ekesti/wlx"
	"github.com/ekesti/wlx/proto/core"
	wlxdg "github.com/ekesti/wlx/proto/xdg"
	wlshm "github.com/ekesti/wlx/shm"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

const (
	shmRingSlots        = 4
	immediateFrameDelay = time.Microsecond
)

// --- driver.RenderHost & driver.DamageHost ---

func (w *window) Caps() driver.HostCaps {
	return driver.CapDisplayLink | driver.CapNativeDamage | driver.CapImmediateFrames
}

func (w *window) Native() driver.SurfaceNative {
	if w.closed || w.surface.IsZero() {
		return driver.SurfaceNative{}
	}
	var rawDisp, rawSurf uintptr
	if nh, ok := w.b.conn.(wlx.NativeHandles); ok {
		rawDisp = nh.RawDisplay()
		rawSurf = nh.RawSurface(w.surface.Object)
	}
	return driver.SurfaceNative{
		Composed:       w.opts != nil && (w.opts.Transparent || w.opts.Flyout != nil),
		WaylandDisplay: rawDisp,
		WaylandSurface: rawSurf,
	}
}

func (w *window) Size() (width, height, scale float64) {
	return float64(w.width), float64(w.height), w.scale
}

func (w *window) RefreshRate() float64 {
	if w.b.outputs != nil {
		return w.b.outputs.MaxRefreshHz(w.outputs)
	}
	return 0
}

func (w *window) Occluded() bool                  { return !w.visible || w.minimized || w.suspended }
func (*window) WideGamut() bool                   { return false }
func (*window) ShowsMaterial() bool               { return false }
func (*window) SetFrameRate(float64)              {}
func (*window) SetResidency(driver.ResidencyTier) {}
func (*window) SetBackground(driver.Color)        {}
func (w *window) FirstFrame()                     { w.firstFrameDone = true }

// --- Frame pacing ---

// canDeliverFrame reports whether it is legal under xdg-shell/layer-shell to
// drive a frame for w. Already-mapped windows unmap on Hide(); attaching or
// presenting while hidden/unconfigured triggers fatal xdg_surface error 3.
func (w *window) canDeliverFrame() bool {
	return !w.closed && w.configured && (w.visible || !w.firstFrameDone)
}

func (w *window) scheduleImmediateFrame() {
	w.frameImmediate = true
	if w.b.frameTimer != nil {
		w.b.frameTimer.ArmOnce(immediateFrameDelay)
	}
}

func (w *window) RequestFrame(urgency driver.FrameUrgency) {
	if w.closed {
		return
	}
	w.frameRequested = true
	if !w.canDeliverFrame() {
		// Hold the request until Show() -> ack_configure completes.
		return
	}
	if urgency == driver.FrameImmediate {
		w.scheduleImmediateFrame()
		return
	}
	w.armFrameCallback()
}

func (w *window) FrameNow() {
	if w.closed || !w.frameDeferred {
		return
	}
	w.frameDeferred = false
	w.frameRequested = true
	w.deliverFrame(false)
}

func (w *window) armFrameCallback() {
	if w.surface.IsZero() || !w.canDeliverFrame() {
		return
	}
	// On Wayland, wl_surface.frame never fires for an unmapped/bufferless surface
	// (initial map before FirstFrame, or remap after Hide()). Drive those frames
	// with the loop timer so the surface attaches a buffer and maps immediately.
	if driver.PacingUncapped || !w.firstFrameDone || w.unmapped {
		w.scheduleImmediateFrame()
		return
	}
	if !w.frameCallback.IsZero() {
		return
	}
	cb, err := w.surface.Frame()
	if err != nil {
		return
	}
	w.frameCallback = cb
	cb.SetListener(core.CallbackListener{
		Done: func(uint32) {
			if w.frameCallback.ID() == cb.ID() {
				w.frameCallback = core.Callback{}
			}
			cb.DestroyProxy()
			w.deliverFrame(true)
		},
	})
	_ = w.surface.Commit()
	w.b.flush()
}

func (w *window) deliverFrame(paced bool) {
	if !w.frameRequested || w.h == nil || !w.canDeliverFrame() {
		return
	}
	w.frameRequested = false
	w.frameImmediate = false
	if w.visible {
		w.unmapped = false
	}
	ts := driver.MonotonicNow()
	var period, targetPresent time.Duration
	if rr := w.RefreshRate(); rr > 0 {
		period = time.Duration(float64(time.Second) / rr)
		targetPresent = ts + period
	}
	out := w.h.SurfaceEvent(driver.SurfaceEvent{
		Kind:          driver.SurfaceFrame,
		Paced:         paced,
		Timestamp:     ts,
		TargetPresent: targetPresent,
		RefreshPeriod: period,
	})
	w.frameDeferred = out == driver.OutcomeDeferred
}

// --- Software wl_shm presentation ---

func (w *window) PresentPixels(pix []byte, stride, width, height int) {
	w.PresentDamage(pix, stride, width, height, nil)
}

func (w *window) PresentDamage(pix []byte, stride, width, height int, damage []image.Rectangle) {
	if w.closed || !w.configured || w.surface.IsZero() || w.b.wl.Shm.IsZero() || width <= 0 || height <= 0 {
		return
	}
	if w.shm == nil {
		w.shm = wlshm.NewRing(w.b.wl.Shm, shmRingSlots)
		w.shm.SetOnRelease(w.flushPendingShm)
	}
	effDamage := w.mergePendingDamage(width, height, damage)
	w.applyViewport()
	err := w.shm.Present(w.surface, pix, stride, width, height, w.opaque, effDamage)
	if errors.Is(err, wlshm.ErrBusy) {
		w.pendingShm = w.pendingShm.store(pix, stride, width, height, w.opaque, effDamage, int32(w.width), int32(w.height), w.scale)
		return
	}
	w.pendingShm = nil
	w.b.flush()
}

func (w *window) mergePendingDamage(width, height int, damage []image.Rectangle) []image.Rectangle {
	if w.pendingShm == nil {
		return damage
	}
	if w.pendingShm.fullDirty || len(damage) == 0 || w.pendingShm.width != width || w.pendingShm.height != height {
		return nil
	}
	out := make([]image.Rectangle, 0, len(w.pendingShm.damage)+len(damage))
	out = append(out, w.pendingShm.damage...)
	return append(out, damage...)
}

func (w *window) flushPendingShm() {
	if w.pendingShm == nil || w.closed || !w.configured || w.surface.IsZero() || w.shm == nil {
		return
	}
	p := w.pendingShm
	// Discard stale frames queued before a window resize or scale change so we
	// never attach an old buffer size under a new viewport/buffer_scale.
	if p.logW != int32(w.width) || p.logH != int32(w.height) || p.scale != w.scale {
		w.pendingShm = nil
		return
	}
	var dmg []image.Rectangle
	if !p.fullDirty {
		dmg = p.damage
	}
	w.applyViewport()
	if err := w.shm.Present(w.surface, p.pix, p.width*4, p.width, p.height, p.opaque, dmg); err == nil {
		w.pendingShm = nil
		w.b.flush()
	}
}

// --- driver.SurfaceInput, accessibility & DnD ---

func (w *window) SetCursor(c driver.Cursor) {
	w.cursor = c
	if w.b.pointerFocus == w && w.resizeEdge == wlxdg.ToplevelResizeEdgeNone {
		w.b.applyCursor(c)
	}
}

func (w *window) SetTextInput(t driver.TextInputState) {
	prev := w.textInputState
	switched := prev.Active && (!t.Active || prev.Client != t.Client || prev.Purpose != t.Purpose || t.NoInputMethod)
	if switched {
		w.clientComposition.Reset()
		w.hasLastIMESurr = false
	}
	w.textInputState = t
	if w.b.textInputFocus == w {
		w.b.syncTextInput(w, switched && t.Active && !t.NoInputMethod)
	}
}

func (w *window) UpdateAccessibility(tree *driver.AccessTree) {
	if w.b.atspi != nil && !w.closed {
		w.b.atspi.UpdateTree(w.id, w.title, tree)
	}
}

func (w *window) ApplyAccessibilityDelta(delta *driver.AccessDelta) {
	if w.b.atspi != nil && !w.closed {
		w.b.atspi.ApplyDelta(w.id, w.title, delta)
	}
}

func (w *window) StartDataDrag(req driver.DragRequest) { w.b.clip.startDrag(w, req) }
func (w *window) CancelDataDrag()                      { w.b.clip.cancelDrag(w) }
func (*window) SetDropFormats([]transfer.Format)       {}
