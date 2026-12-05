package host

import (
	"math"
	"time"

	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

func (h *Host) queryClientSync(sess *clientSession, ev driver.SurfaceEvent) (proto.SyncReply, bool) {
	if sess == nil || sess.closed.Load() {
		return proto.SyncReply{}, false
	}
	sess.syncMu.Lock()
	sess.nextReq++
	reqID := sess.nextReq
	ch := make(chan proto.SyncReply, 1)
	sess.syncWait[reqID] = ch
	sess.syncMu.Unlock()

	msg := proto.SurfaceEventMsg{
		WinID: 1,
		ReqID: reqID,
		Event: ev,
	}
	if ev.Drag != nil && len(ev.Drag.Data.Items()) > 0 {
		for _, it := range ev.Drag.Data.Items() {
			fmap := make(map[transfer.Format][]byte)
			for _, f := range it.Formats() {
				if b, err := it.Read(f); err == nil {
					fmap[f] = b
				}
			}
			msg.DragItems = append(msg.DragItems, proto.DragItemWire{Formats: fmap})
		}
	}
	if err := sess.writeSurfaceEvent(msg); err != nil {
		sess.syncMu.Lock()
		delete(sess.syncWait, reqID)
		sess.syncMu.Unlock()
		return proto.SyncReply{}, false
	}
	t := time.NewTimer(syncQueryTimeout)
	defer t.Stop()
	select {
	case rep, ok := <-ch:
		return rep, ok
	case <-t.C:
		sess.syncMu.Lock()
		delete(sess.syncWait, reqID)
		sess.syncMu.Unlock()
		return proto.SyncReply{}, false
	}
}

func (w hostWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if !w.active() {
		return driver.OutcomeIgnored
	}
	h := w.h
	sess := h.getActiveSession()

	switch ev.Kind {
	case driver.SurfaceFrame:
		needClient := h.clientRequestedFrame.Swap(false)
		if needClient && sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
			return driver.OutcomeHandled
		}
		now := h.nowFn()
		if (h.needPresentOnShow && h.hasAppFrame.Load() && !h.surf.Occluded()) || h.overlay.NeedsRender(now) || (h.overlay.hasPrevRect() && !h.overlay.IsActive(now)) || !h.hasAppFrame.Load() {
			h.renderCompositeOnMain()
		}
		return driver.OutcomeHandled

	case driver.SurfaceShown:
		if h.needPresentOnShow && h.hasAppFrame.Load() {
			h.appPlan.FullDamage = true
			h.appPlan.SlabReallocated = true
			h.appPlan.LayersDirty = true
			h.renderCompositeOnMain()
		}
		if !h.hasAppFrame.Load() && sess != nil {
			h.clientRequestedFrame.Store(false)
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true},
			})
		}
		if sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
		}
		h.wakePendingOnMain()
		return driver.OutcomeHandled

	case driver.SurfaceResize:
		if h.renderer != nil {
			dw, dh, ds := h.currentSurfaceSize()
			_ = h.renderer.Resize(max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1), float32(ds))
		}
		if sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
		}
		if h.mount != nil && h.mount.isOpen() {
			h.mount.scheduleRefresh(devtools.RefreshMaskTree)
		}
		if h.overlay.IsActive(h.nowFn()) || h.overlay.hasPrevRect() {
			h.renderCompositeOnMain()
		}
		return driver.OutcomeHandled

	case driver.KeyPressed:
		if h.overlay.Mode() == OverlayError {
			if ev.Key == driver.KeyEscape {
				h.ClearOverlay()
				h.renderCompositeOnMain()
				return driver.OutcomeHandled
			}
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			return out
		}
		if h.isPickerActive() && ev.Key == driver.KeyEscape {
			return h.handlePickerEvent(ev)
		}
		if h.isScrubActive() && ev.Key == driver.KeyEscape {
			h.exitScrubOnMain()
			return driver.OutcomeHandled
		}
		if h.overlay.HasFocus() && h.overlay.IsActive(h.nowFn()) {
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			if out == driver.OutcomeHandled {
				return out
			}
		}
		if sess == nil {
			return driver.OutcomeIgnored
		}
		rep, ok := h.queryClientSync(sess, ev)
		if !ok {
			return driver.OutcomeIgnored
		}
		return rep.Outcome

	case driver.KeyReleased, driver.TextInput:
		if h.overlay.Mode() == OverlayError {
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			return out
		}
		if h.overlay.HasFocus() && h.overlay.IsActive(h.nowFn()) {
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			if out == driver.OutcomeHandled {
				return out
			}
		}
		if sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
		}
		return driver.OutcomeIgnored

	case driver.DragRegionAt, driver.DataDragOver, driver.DataDrop, driver.FileDragOver, driver.FileDrop, driver.SurfaceCommandEnabled:
		if sess == nil || h.overlay.Mode() == OverlayError {
			return driver.OutcomeIgnored
		}
		rep, ok := h.queryClientSync(sess, ev)
		if !ok {
			return driver.OutcomeIgnored
		}
		if ev.Drag != nil {
			ev.Drag.Operation = rep.DragOp
		}
		return rep.Outcome

	default:
		if h.overlay.Mode() == OverlayError {
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			return out
		}
		if ev.Kind == driver.PointerDown || ev.Kind == driver.SurfaceBlur {
			h.pickerConsumedDown = false
		} else if (ev.Kind == driver.PointerUp || ev.Kind == driver.PointerCancel) &&
			!h.overlay.IsCapturingPointer() && h.pickerConsumedDown {
			h.pickerConsumedDown = false
			return driver.OutcomeHandled
		}
		if h.overlay.IsActive(h.nowFn()) {
			switch ev.Kind {
			case driver.PointerDown:
				if h.overlay.ContainsChromePoint(ev.X, ev.Y) {
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
				h.overlay.ClearFocus()
				if h.isPickerActive() {
					return h.handlePickerEvent(ev)
				}
			case driver.PointerMove:
				if h.overlay.IsCapturingPointer() {
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
				if h.overlay.ContainsChromePoint(ev.X, ev.Y) {
					h.overlayHovering = true
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
				if h.overlayHovering {
					h.overlayHovering = false
					_, repaint := h.overlay.HandleEvent(driver.SurfaceEvent{
						Kind:      driver.PointerLeave,
						Timestamp: ev.Timestamp,
					})
					if repaint {
						h.renderCompositeOnMain()
					}
				}
				if h.isPickerActive() {
					return h.handlePickerEvent(ev)
				}
			case driver.PointerUp, driver.PointerCancel:
				if h.overlay.IsCapturingPointer() {
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
				if h.isPickerActive() {
					return h.handlePickerEvent(ev)
				}
			case driver.PointerScroll:
				if h.overlay.ContainsChromePoint(ev.X, ev.Y) {
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
			case driver.PointerLeave:
				if h.overlayHovering || h.overlay.IsCapturingPointer() {
					h.overlayHovering = false
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
				}
			}
		}
		if h.isScrubActive() {
			if ev.Kind == driver.PointerScroll {
				return driver.OutcomeHandled
			}
			if h.scrubCaptureID.Load() != 0 {
				switch ev.Kind {
				case driver.PointerDown, driver.PointerUp, driver.PointerMove:
					return driver.OutcomeHandled
				}
			}
		}
		if ev.Kind == driver.PointerScroll && h.mount != nil {
			if h.isPickerActive() {
				h.pickerLastX = ev.X
				h.pickerLastY = ev.Y
				h.pickerRepickPending = true
			} else if st := h.mount.getStore(); st != nil && st.HoveredNodeID.Peek() != 0 {
				st.HoverNode(0)
			}
		}
		if sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
			// Pre-arm next VSync immediately on scroll events to avoid losing a 120Hz frame to IPC round-trip latency.
			if ev.Kind == driver.PointerScroll && (ev.DX != 0 || ev.DY != 0 || ev.ScrollPhase == driver.ScrollPhaseEnded || ev.ScrollPhase == driver.ScrollPhaseCancelled) {
				h.clientRequestedFrame.Store(true)
				if h.surf != nil {
					h.surf.RequestFrame(driver.FramePaced)
				}
			}
		}
		return driver.OutcomeIgnored
	}
}
