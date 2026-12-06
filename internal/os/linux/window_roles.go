//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"fmt"
	"strings"

	"github.com/ekesti/wlx/proto/core"
	"github.com/ekesti/wlx/proto/wlr"
	wlxdg "github.com/ekesti/wlx/proto/xdg"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	xdgConstraintAll = wlxdg.PositionerConstraintAdjustmentSlideX |
		wlxdg.PositionerConstraintAdjustmentSlideY |
		wlxdg.PositionerConstraintAdjustmentFlipX |
		wlxdg.PositionerConstraintAdjustmentFlipY |
		wlxdg.PositionerConstraintAdjustmentResizeX |
		wlxdg.PositionerConstraintAdjustmentResizeY
	xdgConstraintSubmenu = wlxdg.PositionerConstraintAdjustmentSlideY |
		wlxdg.PositionerConstraintAdjustmentFlipX |
		wlxdg.PositionerConstraintAdjustmentFlipY |
		wlxdg.PositionerConstraintAdjustmentResizeY
	layerAnchorTopLeft = wlr.LayerSurfaceV1AnchorTop | wlr.LayerSurfaceV1AnchorLeft

	layerShellOnDemandMinVersion = 4
	xdgPopupRepositionMinVersion = 3

	resizeBorderInset = 6.0
	resizeCornerInset = 14.0
)

// overlayWindow reports whether opts describes an OSD/overlay surface that
// should use zwlr_layer_shell_v1 (frameless, always-on-top, out of taskbar,
// with no parent or other dedicated role).
func overlayWindow(opts *driver.WindowOptions) bool {
	return opts != nil && opts.AlwaysOnTop && opts.SkipTaskbar && opts.Frameless &&
		!opts.Panel && opts.Flyout == nil && opts.Parent == nil
}

func (w *window) initRole() error {
	if (w.opts.Panel || overlayWindow(w.opts)) && !w.b.wl.LayerShell.IsZero() {
		w.createLayerSurface()
		return nil
	}
	xs, err := w.b.wl.XdgWmBase.GetXdgSurface(w.surface)
	if err != nil {
		return fmt.Errorf("wayland: xdg_wm_base.get_xdg_surface: %w", err)
	}
	w.xdgSurface = xs
	xs.SetListener(wlxdg.SurfaceListener{
		Configure: w.handleXdgSurfaceConfigure,
	})
	if w.opts.Flyout != nil {
		w.createPopup(*w.opts.Flyout)
	} else {
		w.createToplevel()
	}
	return nil
}

// --- xdg_toplevel ---

func (w *window) createToplevel() {
	top, err := w.xdgSurface.GetToplevel()
	if err != nil {
		return
	}
	w.xdgToplevel = top
	top.SetListener(wlxdg.ToplevelListener{
		Configure: w.handleToplevelConfigure,
		Close: func() {
			if w.closed {
				return
			}
			if w.h == nil || w.h.ShouldClose() {
				w.Close()
			}
		},
	})

	if !w.b.wl.DecorationMgr.IsZero() {
		if dec, err := w.b.wl.DecorationMgr.GetToplevelDecoration(w.xdgToplevel); err == nil {
			w.decoration = dec
			dec.SetListener(wlxdg.ToplevelDecorationV1Listener{
				Configure: func(mode uint32) {
					if !w.closed {
						w.pendingCSD = mode == wlxdg.ToplevelDecorationV1ModeClientSide
						w.hasPendingCSD = true
					}
				},
			})
		}
	} else if !w.undecorated() {
		// Compositor lacks zxdg_decoration_manager_v1 (e.g. GNOME/Mutter):
		// draw fallback client-side titlebar so windows have title & controls.
		w.csdMode = true
	}

	w.replayToplevelState(w.opts != nil && w.opts.Maximized, w.opts != nil && w.opts.FullScreen)
}

func (w *window) replayToplevelState(maximized, fullscreen bool) {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	if w.title != "" {
		_ = w.xdgToplevel.SetTitle(w.title)
	}
	if appID := strings.TrimSuffix(w.b.appID, ".desktop"); appID != "" {
		_ = w.xdgToplevel.SetAppId(appID)
	}
	if parent := w.parentWindow(); parent != nil && !parent.xdgToplevel.IsZero() {
		_ = w.xdgToplevel.SetParent(parent.xdgToplevel)
	}
	if !w.decoration.IsZero() {
		mode := uint32(wlxdg.ToplevelDecorationV1ModeServerSide)
		if w.undecorated() {
			mode = wlxdg.ToplevelDecorationV1ModeClientSide
		}
		_ = w.decoration.SetMode(mode)
	}
	w.applySizeLimits(false)
	if maximized {
		_ = w.xdgToplevel.SetMaximized()
	}
	if fullscreen {
		_ = w.xdgToplevel.SetFullscreen(core.Output{})
	}
}

// --- zwlr_layer_surface_v1 ---

func (w *window) createLayerSurface() {
	w.isOverlay = overlayWindow(w.opts)
	// Layer overlay: above fullscreen windows, out of taskbar.
	ls, err := w.b.wl.LayerShell.GetLayerSurface(w.surface, core.Output{}, wlr.LayerShellV1LayerOverlay, "etch-panel")
	if err != nil {
		return
	}
	w.layerSurface = ls
	if w.opts != nil && !w.opts.Center && (w.opts.X != 0 || w.opts.Y != 0) {
		w.layerX, w.layerY, w.hasLayerPos = w.opts.X, w.opts.Y, true
	}
	w.replayLayerState(w.wantsLayerKeyboard(true))

	ls.SetListener(wlr.LayerSurfaceV1Listener{
		Configure: w.handleLayerConfigure,
		Closed:    w.Close,
	})
}

func (w *window) wantsLayerKeyboard(activate bool) bool {
	return activate && !w.isOverlay && w.opts != nil && w.opts.Focusable
}

func (w *window) replayLayerState(takeKeyboard bool) {
	if w.layerSurface.IsZero() || w.closed {
		return
	}
	_ = w.layerSurface.SetSize(uint32(max(w.width, 1)), uint32(max(w.height, 1)))
	if w.isOverlay {
		// Overlays ignore panel exclusive zones so they can sit anywhere on the output.
		_ = w.layerSurface.SetExclusiveZone(-1)
	}
	if w.hasLayerPos {
		_ = w.layerSurface.SetAnchor(layerAnchorTopLeft)
		_ = w.layerSurface.SetMargin(int32(w.layerY), 0, 0, int32(w.layerX))
	}
	w.applyLayerKeyboard(takeKeyboard)
}

func (w *window) applyLayerKeyboard(take bool) {
	if w.layerSurface.IsZero() || w.closed {
		return
	}
	var kbd uint32
	switch {
	case take && !w.isOverlay:
		kbd = wlr.LayerSurfaceV1KeyboardInteractivityExclusive
	case w.layerSurface.Version() >= layerShellOnDemandMinVersion:
		kbd = wlr.LayerSurfaceV1KeyboardInteractivityOnDemand
	}
	_ = w.layerSurface.SetKeyboardInteractivity(kbd)
}

// --- xdg_popup & xdg_positioner ---

func (w *window) createPopup(f driver.Flyout) {
	parent := w.parentWindow()
	var parentXdg wlxdg.Surface
	var parentLayer wlr.LayerSurfaceV1
	if parent != nil {
		parentXdg = parent.xdgSurface
		parentLayer = parent.layerSurface
	}
	if parentXdg.IsZero() && parentLayer.IsZero() {
		// xdg_popup requires either an xdg_surface parent or a layer_surface
		// parent; fall back to a toplevel rather than triggering a protocol error.
		w.createToplevel()
		return
	}
	w.b.abortActivePopup()
	if f.Focusable {
		for _, other := range w.b.windows {
			if other != w && !other.closed && !other.xdgPopup.IsZero() &&
				other.opts != nil && other.opts.Flyout != nil && other.opts.Flyout.Focusable {
				other.Close()
			}
		}
	}
	if parent != nil {
		f.Anchor.Y += parent.csdHeight()
	}
	pos, err := w.b.buildPositioner(f, w.width, w.height)
	if err != nil {
		return
	}
	pop, err := w.xdgSurface.GetPopup(parentXdg, pos)
	_ = pos.Destroy()
	if err != nil {
		return
	}
	w.xdgPopup = pop
	if parentXdg.IsZero() && !parentLayer.IsZero() {
		_ = parentLayer.GetPopup(w.xdgPopup)
	}
	if serial, seat := w.b.grabSerial(), w.b.seat(); f.Focusable && !seat.IsZero() && serial != 0 {
		_ = w.xdgPopup.Grab(seat, serial)
	}
	pop.SetListener(wlxdg.PopupListener{
		Configure: func(_, _, width, height int32) {
			pw, ph := int(width), int(height)
			if pw > 0 && ph > 0 {
				w.pendingW, w.pendingH = pw, ph
				w.pendingConf = true
			}
		},
		PopupDone: func() {
			if w.closed {
				return
			}
			if w.h == nil || w.h.ShouldClose() {
				w.Close()
			} else {
				w.Hide()
			}
		},
	})
}

func xdgPositionerAnchor(g driver.Gravity) uint32 {
	switch {
	case g.X < 0 && g.Y < 0:
		return wlxdg.PositionerAnchorTopLeft
	case g.X == 0 && g.Y < 0:
		return wlxdg.PositionerAnchorTop
	case g.X > 0 && g.Y < 0:
		return wlxdg.PositionerAnchorTopRight
	case g.X < 0 && g.Y == 0:
		return wlxdg.PositionerAnchorLeft
	case g.X > 0 && g.Y == 0:
		return wlxdg.PositionerAnchorRight
	case g.X < 0 && g.Y > 0:
		return wlxdg.PositionerAnchorBottomLeft
	case g.X == 0 && g.Y > 0:
		return wlxdg.PositionerAnchorBottom
	case g.X > 0 && g.Y > 0:
		return wlxdg.PositionerAnchorBottomRight
	default:
		return wlxdg.PositionerAnchorNone
	}
}

func (b *Backend) buildPositioner(f driver.Flyout, width, height int) (wlxdg.Positioner, error) {
	pos, err := b.wl.XdgWmBase.CreatePositioner()
	if err != nil {
		return wlxdg.Positioner{}, err
	}
	_ = pos.SetSize(int32(max(width, 1)), int32(max(height, 1)))
	ax, ay := int32(f.Anchor.X), int32(f.Anchor.Y)
	aw, ah := int32(max(f.Anchor.Width, 1)), int32(max(f.Anchor.Height, 1))
	_ = pos.SetAnchorRect(ax, ay, aw, ah)
	ra, wa, dx, dy := f.Gravities()
	// xdg_positioner.gravity is the direction the popup extends toward, which is
	// opposite the popup corner (wa) pinned to the anchor point (ra).
	_ = pos.SetAnchor(xdgPositionerAnchor(ra))
	_ = pos.SetGravity(xdgPositionerAnchor(driver.Gravity{X: -wa.X, Y: -wa.Y}))
	_ = pos.SetConstraintAdjustment(xdgConstraintAll)
	if dx != 0 || dy != 0 {
		_ = pos.SetOffset(int32(dx), int32(dy))
	}
	return pos, nil
}

func (w *window) PlaceFlyout(f driver.Flyout, size driver.Size) {
	if w.closed || w.xdgPopup.IsZero() || w.xdgPopup.Version() < xdgPopupRepositionMinVersion {
		return
	}
	reqW, reqH := w.width, w.height
	if size.Width > 0 && size.Height > 0 {
		reqW, reqH = size.Width, size.Height
	}
	if parent := w.parentWindow(); parent != nil {
		f.Anchor.Y += parent.csdHeight()
	}
	pos, err := w.b.buildPositioner(f, reqW, reqH)
	if err != nil {
		return
	}
	w.b.popupRepositionToken++
	_ = w.xdgPopup.Reposition(pos, w.b.popupRepositionToken)
	_ = pos.Destroy()
	w.b.flush()
}

// closeChildPopups tears down any context popup menu or child xdg_popup windows
// parented to w in LIFO order so Wayland never sees a parent unmapped or
// destroyed while a child xdg_popup is still alive.
func (w *window) closeChildPopups() {
	if pm := w.b.activePopup; pm != nil && pm.parent == w {
		pm.abort()
	}
	for _, other := range w.b.windows {
		if other != w && !other.closed && !other.xdgPopup.IsZero() &&
			other.opts != nil && other.opts.Parent == driver.Window(w) {
			other.Close()
		}
	}
}

// --- Visibility & unmap/remap handshake ---

func (w *window) Show()         { w.show(true) }
func (w *window) ShowInactive() { w.show(false) }

func (w *window) show(activate bool) {
	if w.closed {
		return
	}
	wasVisible := w.visible
	w.visible = true
	w.appHid = false
	w.b.appHidden = false
	if !w.unmapSync.IsZero() {
		// Wait for the compositor to process the preceding unmap commit before
		// sending the remap commit, avoiding stale-configure protocol errors.
		w.pendingShow = true
		w.pendingShowAct = activate
		return
	}
	if !w.configured && !w.surface.IsZero() {
		w.completeRemap(activate, true)
		return
	}
	if !w.layerSurface.IsZero() {
		w.applyLayerKeyboard(w.wantsLayerKeyboard(activate))
		if !w.surface.IsZero() {
			_ = w.surface.Commit()
			w.b.flush()
		}
	}
	if w.configured && !wasVisible {
		if w.controls != nil {
			w.controls.setVisible(!w.fullscreen)
		}
		w.syncCSD()
		w.send(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	}
	if activate {
		w.b.activateWithPendingToken(w)
	}
	if w.frameRequested {
		w.armFrameCallback()
	}
}

func (w *window) completeRemap(activate, roundtrip bool) {
	if w.closed || w.surface.IsZero() {
		return
	}
	// Remapping an unmapped xdg_surface / layer_surface requires replaying
	// desired role state and issuing a fresh bufferless commit + configure +
	// ack_configure sequence before attaching a new buffer.
	if w.opts != nil && w.opts.Flyout != nil && w.xdgPopup.IsZero() && !w.xdgSurface.IsZero() {
		w.createPopup(*w.opts.Flyout)
	} else if !w.xdgToplevel.IsZero() {
		w.replayToplevelState(w.maximized, w.fullscreen)
	} else if !w.layerSurface.IsZero() {
		w.replayLayerState(w.wantsLayerKeyboard(activate))
	}
	w.viewportApplied = false
	w.opaqueApplied = false
	w.applyOpaqueRegion()
	_ = w.surface.Commit()
	if roundtrip && w.b.conn != nil {
		_ = w.b.conn.Roundtrip()
	} else {
		w.b.flush()
	}
	if activate {
		w.b.activateWithPendingToken(w)
	}
	if w.frameRequested {
		w.armFrameCallback()
	}
}

func (w *window) Hide() {
	if w.closed || !w.visible {
		return
	}
	w.closeChildPopups()

	w.visible = false
	w.pendingShow = false
	w.dropPendingShm()
	w.shmState.reset()
	w.viewportApplied = false
	w.opaqueApplied = false
	w.frameImmediate = false
	w.framePacedWake = false
	w.frameDeferred = false
	w.armedThisPresent = false
	cancelCallback(&w.frameCallback)

	w.controls.setVisible(false)
	w.csdBar.setVisible(false)
	if !w.xdgPopup.IsZero() {
		// Destroy the xdg_popup role on Hide so a reusable flyout creates a
		// fresh popup on Show() instead of remapping a defunct role.
		destroyProtocolObject(&w.xdgPopup)
		w.configured = false
		w.unmapped = true
	}
	// Detach buffer to unmap surface on Wayland; once a buffer has been mapped,
	// both xdg-shell and wlr-layer-shell reset configured state on unmap and
	// require a fresh commit + configure + ack_configure before remapping.
	needSync := (!w.xdgSurface.IsZero() || !w.layerSurface.IsZero()) && w.firstFrameDone
	if needSync {
		w.configured = false
		w.unmapped = true
	}
	w.b.unmapSurface(w.surface)
	if needSync {
		w.armUnmapSync()
	}
	w.send(driver.SurfaceEvent{Kind: driver.SurfaceHidden})
}

func (w *window) armUnmapSync() {
	if w.b.conn == nil {
		return
	}
	cancelCallback(&w.unmapSync)
	cb, err := core.DisplayFromObject(w.b.conn.Display()).Sync()
	if err != nil {
		return
	}
	w.unmapSync = cb
	cb.SetListener(core.CallbackListener{
		Done: func(uint32) {
			if w.unmapSync.ID() == cb.ID() {
				w.unmapSync = core.Callback{}
			}
			cb.DestroyProxy()
			if !w.closed && w.pendingShow {
				act := w.pendingShowAct
				w.pendingShow = false
				w.completeRemap(act, false)
			}
		},
	})
	w.b.flush()
}

// --- Window state commands & interactive move/resize ---

func (w *window) Focus() {
	if w.closed || w.surface.IsZero() {
		return
	}
	w.b.activateWithPendingToken(w)
}

func (w *window) Minimize() {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	wasMin := w.minimized
	w.minimized = true
	_ = w.xdgToplevel.SetMinimized()
	w.b.flush()
	if !wasMin && w.h != nil && !w.closed {
		w.h.Minimized()
	}
}

func (w *window) Maximize() {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	_ = w.xdgToplevel.SetMaximized()
	w.b.flush()
}

func (w *window) Unmaximize() {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	_ = w.xdgToplevel.UnsetMaximized()
	w.b.flush()
}

func (w *window) Restore() {
	if w.fullscreen {
		w.SetFullScreen(false)
	}
	if w.maximized {
		w.Unmaximize()
	}
	if w.minimized {
		w.minimized = false
		w.b.activateWithPendingToken(w)
		if w.h != nil && !w.closed {
			w.h.Restored()
		}
	}
}

func (w *window) SetFullScreen(v bool) {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	if v {
		_ = w.xdgToplevel.SetFullscreen(core.Output{})
	} else {
		_ = w.xdgToplevel.UnsetFullscreen()
	}
	w.b.flush()
}

func (w *window) Center() {
	if !w.layerSurface.IsZero() && !w.closed {
		_ = w.layerSurface.SetAnchor(0)
		w.hasLayerPos = false
		_ = w.surface.Commit()
		w.b.flush()
	}
}

func (w *window) resizeEdgeAt(x, y float64) uint32 {
	csd := w != nil && w.wantsCSD()
	if w == nil || w.closed || w.xdgToplevel.IsZero() || (!w.undecorated() && !csd) || !w.resizable || w.maximized || w.fullscreen || w.tiled {
		return wlxdg.ToplevelResizeEdgeNone
	}
	fw, fh := float64(w.width), float64(w.height)
	top, bottom := !csd && y < resizeBorderInset, y >= fh-resizeBorderInset
	left, right := x < resizeBorderInset, x >= fw-resizeBorderInset
	if !top && !bottom && !left && !right {
		return wlxdg.ToplevelResizeEdgeNone
	}
	top = !csd && (top || (left || right) && y < resizeCornerInset)
	bottom = bottom || (left || right) && y >= fh-resizeCornerInset
	left = left || (top || bottom) && x < resizeCornerInset
	right = right || (top || bottom) && x >= fw-resizeCornerInset
	var edge uint32
	if top {
		edge |= wlxdg.ToplevelResizeEdgeTop
	} else if bottom {
		edge |= wlxdg.ToplevelResizeEdgeBottom
	}
	if left {
		edge |= wlxdg.ToplevelResizeEdgeLeft
	} else if right {
		edge |= wlxdg.ToplevelResizeEdgeRight
	}
	return edge
}

func resizeEdgeCursor(edge uint32) driver.Cursor {
	switch edge {
	case wlxdg.ToplevelResizeEdgeTop:
		return driver.CursorResizeN
	case wlxdg.ToplevelResizeEdgeBottom:
		return driver.CursorResizeS
	case wlxdg.ToplevelResizeEdgeLeft:
		return driver.CursorResizeW
	case wlxdg.ToplevelResizeEdgeRight:
		return driver.CursorResizeE
	case wlxdg.ToplevelResizeEdgeTopLeft, wlxdg.ToplevelResizeEdgeBottomRight:
		return driver.CursorResizeNWSE
	case wlxdg.ToplevelResizeEdgeTopRight, wlxdg.ToplevelResizeEdgeBottomLeft:
		return driver.CursorResizeNESW
	default:
		return driver.CursorDefault
	}
}

func (w *window) startResize(edge uint32) {
	seat := w.b.seat()
	if w.closed || w.xdgToplevel.IsZero() || edge == wlxdg.ToplevelResizeEdgeNone || seat.IsZero() || w.b.lastButtonSerial == 0 {
		return
	}
	_ = w.xdgToplevel.Resize(seat, w.b.lastButtonSerial, edge)
	w.b.flush()
}

func (w *window) StartDrag() {
	seat := w.b.seat()
	if w.closed || !w.movable || w.xdgToplevel.IsZero() || seat.IsZero() || w.b.lastButtonSerial == 0 {
		return
	}
	_ = w.xdgToplevel.Move(seat, w.b.lastButtonSerial)
	w.b.flush()
}

func (w *window) TitleBarDoubleClicked() {
	if w.maximized {
		w.Unmaximize()
	} else if w.maximizable {
		w.Maximize()
	}
}
