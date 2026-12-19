//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"math"

	"github.com/ekesti/wlx"
	"github.com/ekesti/wlx/proto/core"
	wlsurf "github.com/ekesti/wlx/surface"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	fractionalScaleDenom = 120.0
	scaleEpsilon         = 1e-4
)

// --- Scale & viewport ---

func (w *window) syncOutputScale() {
	if len(w.outputs) == 0 {
		w.updateScale(1)
		return
	}
	if w.b.outputs != nil {
		w.updateScale(float64(w.b.outputs.MaxScale(w.outputs)))
	}
}

func (w *window) updateScale(s float64) {
	if s <= 0 || math.Abs(s-w.scale) < scaleEpsilon {
		return
	}
	w.scale = s
	w.dropPendingShm()
	w.shmState.reset()
	w.applyViewport()
	w.renderChrome()
	if w.configured {
		w.emitResize()
	}
}

func (w *window) applyViewport() {
	if w.closed {
		return
	}
	lw, lh := int32(w.width), int32(w.height)
	if w.viewportApplied && w.appliedViewportW == lw && w.appliedViewportH == lh && w.appliedViewportScale == w.scale {
		return
	}
	wlsurf.ApplyViewport(w.surface, w.viewport, lw, lh, w.scale)
	w.viewportApplied = true
	w.appliedViewportW = lw
	w.appliedViewportH = lh
	w.appliedViewportScale = w.scale
}

func (w *window) recordNormalSize() {
	if !w.maximized && !w.fullscreen {
		w.normalW = w.width
		w.normalH = w.height
	}
}

func (w *window) emitResize() {
	w.send(driver.SurfaceEvent{
		Kind:   driver.SurfaceResize,
		Width:  float64(w.width),
		Height: float64(w.height),
		Scale:  w.scale,
	})
}

// --- Configure pipeline ---

func (w *window) handleToplevelConfigure(width, height int32, states []byte) {
	st := wlsurf.DecodeToplevelStates(states)
	w.pendingW = int(width)
	w.pendingH = int(height)
	w.pendingMax = st.Maximized
	w.pendingFS = st.Fullscreen
	w.pendingAct = st.Activated
	w.pendingTiled = st.Tiled
	w.pendingSusp = st.Suspended
	w.pendingConf = true
}

func (w *window) handleXdgSurfaceConfigure(serial uint32) {
	if w.closed {
		return
	}
	if !w.unmapSync.IsZero() {
		// Ignore stale configures sent by the compositor before it processed
		// our unmap commit (prevents Sway wrong_configure_serial disconnects).
		w.pendingConf = false
		w.hasPendingCSD = false
		return
	}
	_ = w.xdgSurface.AckConfigure(serial)

	firstConfigure := !w.configured
	w.configured = true

	prevCSDH := w.csdHeight()
	if w.hasPendingCSD {
		w.hasPendingCSD = false
		w.csdMode = w.pendingCSD
	}

	resized := false
	if w.pendingConf {
		resized = w.applyPendingConfigure()
	}
	if w.csdHeight() != prevCSDH {
		w.applySizeLimits(false)
	}
	w.finishConfigure(firstConfigure, resized)
}

func (w *window) applyPendingConfigure() bool {
	w.pendingConf = false
	wasMax, wasFS := w.maximized, w.fullscreen
	w.maximized = w.pendingMax
	w.fullscreen = w.pendingFS
	w.tiled = w.pendingTiled
	w.suspended = w.pendingSusp

	resized := w.applyPendingSize(wasMax, wasFS)
	w.notifyToplevelStateChanges(wasMax, wasFS)
	w.setFocused(w.pendingAct)
	return resized
}

func (w *window) applyPendingSize(wasMax, wasFS bool) bool {
	if w.pendingW > 0 && w.pendingH > 0 {
		contentW := w.pendingW
		contentH := max(w.pendingH-w.csdHeight(), 1)
		resized := contentW != w.width || contentH != w.height
		w.width, w.height = contentW, contentH
		w.recordNormalSize()
		return resized
	}
	if (wasMax || wasFS) && !w.maximized && !w.fullscreen && w.normalW > 0 && w.normalH > 0 {
		if w.normalW != w.width || w.normalH != w.height {
			w.width, w.height = w.normalW, w.normalH
			return true
		}
	}
	return false
}

func (w *window) notifyToplevelStateChanges(wasMax, wasFS bool) {
	if w.pendingAct && w.minimized {
		w.minimized = false
		if w.h != nil && !w.closed {
			w.h.Restored()
		}
	}
	if w.h == nil {
		return
	}
	if w.maximized != wasMax {
		if w.maximized {
			w.h.Maximized()
		} else {
			w.h.Unmaximized()
		}
	}
	if w.fullscreen != wasFS {
		if w.controls != nil {
			w.controls.setVisible(w.visible && !w.fullscreen)
		}
		if w.fullscreen {
			w.h.EnteredFullScreen()
		} else {
			w.h.LeftFullScreen()
		}
		if w.controls != nil && !w.closed && w.h != nil {
			w.h.TitleBarChanged()
		}
	}
}

func (w *window) handleLayerConfigure(serial, width, height uint32) {
	if w.closed || !w.unmapSync.IsZero() {
		return
	}
	_ = w.layerSurface.AckConfigure(serial)
	first := !w.configured
	w.configured = true
	resized := false
	cw, ch := int(width), int(height)
	if cw > 0 && ch > 0 && (cw != w.width || ch != w.height) {
		w.width, w.height = cw, ch
		resized = true
	}
	w.finishConfigure(first, resized)
}

func (w *window) finishConfigure(first, resized bool) {
	w.applyViewport()
	w.applyOpaqueRegion()
	w.controls.reposition()
	if w.visible && w.controls != nil {
		w.controls.setVisible(!w.fullscreen)
	}
	w.syncCSD()
	if first || resized {
		if resized && w.h != nil && !w.closed {
			w.h.Resized()
		}
		w.emitResize()
	}
	if first && w.visible {
		w.send(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	}
	if w.frameRequested {
		w.armFrameCallback()
	}
}

// --- Bounds & size limits ---

func (w *window) SetBounds(r driver.Rect) {
	if !w.layerSurface.IsZero() && !w.closed {
		_ = w.layerSurface.SetAnchor(layerAnchorTopLeft)
		_ = w.layerSurface.SetMargin(int32(r.Y), 0, 0, int32(r.X))
		w.layerX, w.layerY, w.hasLayerPos = r.X, r.Y, true
		if r.Width > 0 && r.Height > 0 {
			_ = w.layerSurface.SetSize(uint32(r.Width), uint32(r.Height))
		}
		_ = w.surface.Commit()
		w.b.flush()
	}
	w.SetContentBounds(r)
}

func (w *window) Bounds() driver.Rect {
	if w.hasLayerPos {
		return driver.Rect{X: w.layerX, Y: w.layerY, Width: w.width, Height: w.height}
	}
	return driver.Rect{Width: w.width, Height: w.height}
}

func (w *window) ContentBounds() driver.Rect { return w.Bounds() }

func (w *window) SetContentBounds(r driver.Rect) {
	if r.Width <= 0 || r.Height <= 0 {
		return
	}
	w.width = r.Width
	w.height = r.Height
	w.recordNormalSize()
	w.applyViewport()
	w.applyOpaqueRegion()
	if !w.resizable && !w.xdgToplevel.IsZero() {
		w.applySizeLimits(true)
	}
	w.controls.reposition()
	w.syncCSD()
	if w.configured && !w.closed {
		if w.h != nil {
			w.h.Resized()
		}
		w.emitResize()
	}
}

func (w *window) applySizeLimits(commit bool) {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	minS, maxS := w.minSize, w.maxSize
	if !w.resizable {
		minS = driver.Size{Width: w.width, Height: w.height}
		maxS = minS
	}
	csdH := w.csdHeight()
	if minS.Height > 0 {
		minS.Height += csdH
	}
	if maxS.Height > 0 {
		maxS.Height += csdH
	}
	minW, minH := max(minS.Width, 0), max(minS.Height, 0)
	maxW, maxH := max(maxS.Width, 0), max(maxS.Height, 0)
	if maxW > 0 && minW > maxW {
		maxW = minW
	}
	if maxH > 0 && minH > maxH {
		maxH = minH
	}
	_ = w.xdgToplevel.SetMinSize(int32(minW), int32(minH))
	_ = w.xdgToplevel.SetMaxSize(int32(maxW), int32(maxH))
	if commit && w.configured && !w.surface.IsZero() {
		_ = w.surface.Commit()
		w.b.flush()
	}
}

func (w *window) SetMinimumSize(s driver.Size) {
	w.minSize = s
	w.applySizeLimits(true)
}

func (w *window) SetMaximumSize(s driver.Size) {
	w.maxSize = s
	w.applySizeLimits(true)
}

// --- Opaque & input regions ---

func (w *window) SetOpaque(opaque bool) {
	if w.opaque == opaque {
		return
	}
	w.opaque = opaque
	w.applyOpaqueRegion()
}

func (w *window) applyOpaqueRegion() {
	if w.closed {
		return
	}
	if w.opaqueApplied && w.appliedOpaque == w.opaque && (!w.opaque || (w.appliedOpaqueW == w.width && w.appliedOpaqueH == w.height)) {
		return
	}
	if !w.opaque {
		wlsurf.ClearOpaqueRegion(w.surface)
	} else {
		setOpaqueRegion(w.b.wl.Compositor, w.surface, int32(w.width), int32(w.height))
	}
	w.opaqueApplied = true
	w.appliedOpaque = w.opaque
	w.appliedOpaqueW = w.width
	w.appliedOpaqueH = w.height
}

func (w *window) SetIgnoreMouseEvents(v bool) {
	w.ignoreMouse = v
	w.applyInputRegion()
}

// SetInputRegion implements driver.InputRegionWindow via wl_surface.set_input_region.
// SetIgnoreMouseEvents(true) takes precedence while enabled.
func (w *window) SetInputRegion(region []driver.Rect) {
	if region == nil {
		w.inputRegion = w.inputRegion[:0]
		w.hasInputRegion = false
	} else {
		w.inputRegion = append(w.inputRegion[:0], region...)
		w.hasInputRegion = true
	}
	w.applyInputRegion()
}

func (w *window) applyInputRegion() {
	if w.controls != nil {
		w.controls.setIgnoreMouse(w.ignoreMouse)
	}
	if w.closed || w.surface.IsZero() || w.b.wl.Compositor.IsZero() {
		return
	}
	if !w.ignoreMouse && !w.hasInputRegion {
		wlsurf.ClearInputRegion(w.surface)
	} else {
		var stackBuf [8]wlsurf.Rect
		var rects []wlsurf.Rect
		if !w.ignoreMouse {
			if len(w.inputRegion) <= len(stackBuf) {
				rects = stackBuf[:0]
			} else {
				rects = make([]wlsurf.Rect, 0, len(w.inputRegion))
			}
			for _, r := range w.inputRegion {
				rects = append(rects, wlsurf.Rect{X: int32(r.X), Y: int32(r.Y), W: int32(r.Width), H: int32(r.Height)})
			}
		}
		setInputRegion(w.b.wl.Compositor, w.surface, rects)
	}
	_ = w.surface.Commit()
	w.b.flush()
}

// createRegion creates a wl_region clamped to version 1.
// wlx's generated core.RegionInterface carries Wayland 1.25's version 7 while
// older libwayland-client builds (e.g. Ubuntu 24.04's 1.22) expose wl_region v1,
// causing wl_compositor.CreateRegion (which passes compositor.Version()) to fail
// wlx/sys's core version check even though wl_region only defines v1 requests.
func createRegion(comp core.Compositor) (core.Region, error) {
	if comp.IsZero() {
		return core.Region{}, wlx.ErrDestroyed
	}
	args := wlx.AcquireArgs()
	args[0] = wlx.NewIDArg()
	obj, err := comp.Marshal(1, &core.RegionInterface, 1, args[:1])
	wlx.ReleaseArgs(args, 1)
	if err != nil {
		return core.Region{}, err
	}
	return core.RegionFromObject(obj), nil
}

func setOpaqueRegion(comp core.Compositor, surf core.Surface, w, h int32) {
	if comp.IsZero() || surf.IsZero() {
		return
	}
	reg, err := createRegion(comp)
	if err != nil {
		return
	}
	_ = reg.Add(0, 0, w, h)
	_ = surf.SetOpaqueRegion(reg)
	_ = reg.Destroy()
}

func setInputRegion(comp core.Compositor, surf core.Surface, rects []wlsurf.Rect) {
	if comp.IsZero() || surf.IsZero() {
		return
	}
	reg, err := createRegion(comp)
	if err != nil {
		return
	}
	for _, r := range rects {
		if r.W > 0 && r.H > 0 {
			_ = reg.Add(r.X, r.Y, r.W, r.H)
		}
	}
	_ = surf.SetInputRegion(reg)
	_ = reg.Destroy()
}
