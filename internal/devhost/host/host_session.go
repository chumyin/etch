package host

import (
	"net"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/transfer"
)

// ToggleDevTools opens or closes the DevTools workbench via the MountManager.
func (h *Host) ToggleDevTools() {
	if h == nil {
		return
	}
	if h.mount == nil {
		h.mount = newMountManager(h)
	}
	h.mount.Toggle()
}

// OpenDevTools opens the DevTools workbench on the currently configured mount target.
func (h *Host) OpenDevTools() error {
	if h == nil {
		return nil
	}
	if h.mount == nil {
		h.mount = newMountManager(h)
	}
	return h.mount.Open()
}

// CloseDevTools closes the DevTools workbench across all mount targets.
func (h *Host) CloseDevTools() {
	if h == nil || h.mount == nil {
		return
	}
	h.mount.CloseDevTools()
}

// Store returns the lazily initialized DevTools Store for host integration and testing.
func (h *Host) Store() *devtools.Store {
	if h == nil {
		return nil
	}
	if h.mount == nil {
		h.mount = newMountManager(h)
	}
	return h.mount.ensureStore()
}

// ApplyMount updates and hot-switches the active DevTools mount placement.
func (h *Host) ApplyMount(cfg ctl.MountConfig) (ctl.MountConfig, error) {
	if h == nil {
		return cfg, nil
	}
	if h.mount == nil {
		h.mount = newMountManager(h)
	}
	return h.mount.ApplyConfig(cfg)
}

func (h *Host) isScrubActive() bool {
	return h != nil && (h.scrubMaxPrim.Load() >= 0 || h.scrubMaxBatch.Load() >= 0)
}

func (h *Host) exitScrubOnMain() {
	if h == nil || !h.isScrubActive() {
		return
	}
	if h.mount != nil {
		if st := h.mount.getStore(); st != nil {
			st.SetScrubLimit(-1, -1)
			h.syncOverlayFromMount()
			h.renderCompositeOnMain()
			return
		}
	}
	h.setScrubLimits(0, -1, -1)
	h.syncOverlayFromMount()
	h.renderCompositeOnMain()
}

func (h *Host) setScrubLimits(capID uint64, maxPrim, maxBatch int) {
	if h == nil {
		return
	}
	wasScrub := h.isScrubActive()
	nowScrub := maxPrim >= 0 || maxBatch >= 0
	h.scrubMaxPrim.Store(int64(maxPrim))
	h.scrubMaxBatch.Store(int64(maxBatch))
	if !nowScrub {
		h.scrubCaptureID.Store(0)
		if wasScrub && h.ready.Load() {
			h.runOnMainSafe(func() {
				h.scrubFrozenID = 0
				if h.hasAppFrame.Load() {
					h.appPlan.FullDamage = true
				}
			})
		}
		return
	}
	h.scrubCaptureID.Store(capID)
}

// BeginHotPatch arms the unified reload pill and changed-region diff window
// for an in-process Tier 0 literal or token patch (without showing a build spinner).
func (h *Host) BeginHotPatch() {
	h.pendingSyncDur.Store(0)
	h.hasPendingReload.Store(true)
	if h.overlay.DiffEnabled() {
		h.pendingDiffUntilNS.Store(h.nowFn().Add(hotPatchDiffWindow).UnixNano())
	}
}

// CancelHotPatch clears pending hot-patch reload/diff flags if a patch fails or
// promotes to a full Tier 1 rebuild.
func (h *Host) CancelHotPatch() {
	h.pendingDiffUntilNS.Store(0)
	h.hasPendingReload.Store(false)
}

func (h *Host) isHotPatchDiffPending(nowNS int64) bool {
	until := h.pendingDiffUntilNS.Load()
	if until == 0 {
		return false
	}
	if nowNS > until {
		h.pendingDiffUntilNS.CompareAndSwap(until, 0)
		return false
	}
	return true
}

// SetBuilding switches the Etch overlay into the animated building tooltip state.
func (h *Host) SetBuilding(reason string) {
	h.pendingDiffUntilNS.Store(0)
	h.pendingSyncDur.Store(0)
	h.hasPendingReload.Store(true)
	h.overlay.SetBuilding(reason)
	h.requestOverlayFrame(driver.FrameImmediate)
}

// SetSynced displays the brief reload confirmation pill and clears pending state.
// If a live reload is waiting for the restarted client's first frame, keeps the Building
// pill active until MsgFrameReady arrives so total duration covers first paint.
func (h *Host) SetSynced(dur time.Duration) {
	h.pendingSyncDur.Store(int64(dur))
	if h.hasPendingReload.Load() && h.hasAppFrame.Load() {
		h.requestOverlayFrame(driver.FrameImmediate)
		return
	}
	h.overlay.SetSynced(dur)
	h.requestOverlayFrame(driver.FrameImmediate)
	if h.mount != nil && h.mount.isOpen() {
		h.mount.scheduleRefresh(devtools.RefreshMaskTab | devtools.RefreshMaskTree)
	}
}

// SetError displays a Vite-like compile/crash error card over the live window.
// If no window exists yet (initial build failed), opens a standby Etch window.
func (h *Host) SetError(title, details string) {
	h.pendingDiffUntilNS.Store(0)
	h.hasPendingReload.Store(false)
	h.overlay.SetError(title, details)
	h.postMain(func() {
		if h.win == nil {
			_ = h.createWindowOnMain(proto.CreateWindow{
				Title:       h.appTitleFallback(),
				Width:       defaultWidth,
				Height:      defaultHeight,
				Center:      true,
				Resizable:   true,
				Movable:     true,
				Closable:    true,
				Focusable:   true,
				Maximizable: true,
				Minimizable: true,
				HasShadow:   true,
				Opacity:     1,
				Surface:     true,
			}, true)
			if h.win != nil {
				h.win.Show()
			}
		}
		h.renderCompositeOnMain()
	})
}

// ClearOverlay hides any active overlay and repaints the underlying app frame.
func (h *Host) ClearOverlay() {
	h.pendingDiffUntilNS.Store(0)
	h.hasPendingReload.Store(false)
	h.overlay.SetHidden()
	h.requestOverlayFrame(driver.FrameImmediate)
}

// SetDiffEnabled toggles cross-reload changed-area highlighting on live reloads.
func (h *Host) SetDiffEnabled(enabled bool) {
	if !enabled {
		h.pendingDiffUntilNS.Store(0)
	}
	h.overlay.SetDiffEnabled(enabled)
	h.requestOverlayFrame(driver.FrameImmediate)
}

// DiffEnabled reports whether cross-reload changed-area highlighting is active.
func (h *Host) DiffEnabled() bool {
	return h.overlay.DiffEnabled()
}

func (h *Host) serveClient(conn net.Conn) {
	fr := proto.NewFrameReader(conn)
	kind, raw, err := fr.ReadFrame()
	if err != nil || kind != proto.MsgHello {
		_ = conn.Close()
		return
	}
	hello, err := proto.DecodeJSON[proto.Hello](raw)
	if err != nil || hello.Version != proto.ProtocolVersion {
		_ = conn.Close()
		return
	}

	h.cacheMu.RLock()
	ack := h.helloMeta
	h.cacheMu.RUnlock()
	ack.Version = proto.ProtocolVersion
	ack.SHMPath = h.shmPath
	ack.SHMSlotSize = h.shmSlotSize
	ack.HostMonoNS = driver.MonotonicNow().Nanoseconds()

	sess := &clientSession{
		h:        h,
		conn:     conn,
		writer:   proto.NewFrameWriter(conn),
		syncWait: make(map[uint64]chan proto.SyncReply),
	}

	h.sessMu.Lock()
	h.nextSessID++
	sess.id = h.nextSessID
	prev := h.activeSess
	h.activeSess = sess
	h.sessMu.Unlock()

	if prev != nil {
		prev.close()
	}

	if err := sess.writeJSON(proto.MsgHelloAck, ack); err != nil {
		sess.close()
		return
	}

	defer func() {
		sess.close()
		h.sessMu.Lock()
		if h.activeSess == sess {
			h.activeSess = nil
		}
		h.sessMu.Unlock()
	}()

	for {
		kind, payload, err := fr.ReadFrame()
		if err != nil {
			return
		}
		switch kind {
		case proto.MsgCreateWindow:
			req, decErr := proto.DecodeJSON[proto.CreateWindow](payload)
			if decErr != nil {
				_ = sess.writeJSON(proto.MsgWindowCreated, proto.WindowCreated{Error: decErr.Error()})
				continue
			}
			var reply proto.WindowCreated
			h.onMainSync(func() {
				reused := h.win != nil
				switch {
				case !reused:
					if cerr := h.createWindowOnMain(req, false); cerr != nil {
						reply = proto.WindowCreated{Error: cerr.Error()}
						return
					}
				case h.isStandby || h.winStyle != makeWindowStyleKey(req):
					reused = false
					if cerr := h.recreateWindowOnMain(sess, req); cerr != nil {
						reply = proto.WindowCreated{Error: cerr.Error()}
						return
					}
				default:
					h.needReset.Store(true)
					sess.reusedStartup = true
					h.applyReusedWindowOptions(req)
				}
				reply = proto.WindowCreated{
					WinID:   1,
					Reused:  reused,
					Metrics: h.captureMetricsOnMain(),
				}
			})
			_ = sess.writeJSON(proto.MsgWindowCreated, reply)

		case proto.MsgWindowOp:
			op, decErr := proto.DecodeJSON[proto.WindowOp](payload)
			if decErr == nil {
				h.postMain(func() {
					if h.getActiveSession() != sess {
						return
					}
					h.applyWindowOpOnMain(sess, op)
				})
			}

		case proto.MsgSurfaceOp:
			op, decErr := proto.DecodeJSON[proto.SurfaceOp](payload)
			if decErr == nil {
				h.postMain(func() {
					if h.getActiveSession() != sess {
						return
					}
					h.applySurfaceOpOnMain(sess, op)
				})
			}

		case proto.MsgPopupMenu:
			req, decErr := proto.DecodeJSON[proto.PopupMenuReq](payload)
			if decErr == nil {
				h.postMain(func() {
					h.applyPopupMenuOnMain(sess, req)
				})
			}

		case proto.MsgSetAppMenu:
			req, decErr := proto.DecodeJSON[proto.SetAppMenuReq](payload)
			if decErr == nil {
				h.postMain(func() {
					h.applySetAppMenuOnMain(sess, req)
				})
			}

		case proto.MsgSetWindowMenu:
			req, decErr := proto.DecodeJSON[proto.SetWindowMenuReq](payload)
			if decErr == nil {
				h.postMain(func() {
					h.applySetWindowMenuOnMain(sess, req)
				})
			}

		case proto.MsgUpdateMenuItem:
			req, decErr := proto.DecodeJSON[proto.UpdateMenuItemReq](payload)
			if decErr == nil {
				h.postMain(func() {
					h.applyUpdateMenuItemOnMain(sess, req)
				})
			}

		case proto.MsgFrameReady:
			h.handleFrameReady(sess, payload)

		case proto.MsgSyncReply:
			if rep, err := proto.DecodeSyncReply(payload); err == nil {
				sess.syncMu.Lock()
				ch := sess.syncWait[rep.ReqID]
				delete(sess.syncWait, rep.ReqID)
				sess.syncMu.Unlock()
				if ch != nil {
					ch <- rep
				}
			}

		case proto.MsgStatePut:
			if sp, err := proto.DecodeStatePut(payload); err == nil && h.vault != nil {
				if sp.Delete {
					h.vault.Delete(sp.Key)
				} else {
					_ = h.vault.Put(sp.Key, sp.Value)
				}
			}

		case proto.MsgStateGet:
			if sg, err := proto.DecodeStateGet(payload); err == nil {
				rep := proto.StateReply{ReqID: sg.ReqID}
				if h.vault != nil {
					if sg.All {
						entries := h.vault.GetAll()
						rep.Found = len(entries) > 0
						rep.Entries = entries
					} else if val, ok := h.vault.Get(sg.Key); ok {
						rep.Found = true
						rep.Entries = []proto.StateEntry{{Key: sg.Key, Value: val}}
					}
				}
				_ = sess.writeStateReply(rep)
			}

		case proto.MsgStateClear:
			if h.vault != nil {
				h.vault.Clear()
			}

		case proto.MsgQuit:
			return
		}
	}
}

func (h *Host) resetAppStateForNewClient() {
	if sr, ok := h.renderer.(gpu.SessionResetter); ok {
		sr.ResetSession()
	}
	// Offset Process A's decoded atlas generations across restarts so stale
	// StreamWriter generation numbers never collide on reload.
	h.reader.GenOffset += 1 << 32
	if h.appRes.MaskAtlas != nil {
		for id := atlas.PageID(0); id < atlas.MaxPages; id++ {
			h.appRes.MaskAtlas.ReleasePageSnapshot(id)
		}
	}
	if h.appRes.ShapeAtlas != nil {
		for id := atlas.PageID(0); id < atlas.MaxPages; id++ {
			h.appRes.ShapeAtlas.ReleasePageSnapshot(id)
		}
	}
	if h.appRes.ColorAtlas != nil {
		for id := atlas.PageID(0); id < atlas.MaxPages; id++ {
			h.appRes.ColorAtlas.ReleasePageSnapshot(id)
		}
	}
	if h.appRes.Images != nil {
		_, _ = h.appRes.Images.TrimTo(0)
	}
	h.appPlanFresh = false
	h.clientRequestedFrame.Store(false)

	h.unrenderedOverwrites.Store(0)
	h.drawableDeferrals.Store(0)
	h.renderErrors.Store(0)
	h.slabSyncRecoveries.Store(0)
	h.lastSeenJankTotal.Store(0)
	h.lastSeenJankSeq.Store(0)
	h.lastPerfStreamNS.Store(0)

	h.hostTimingMu.Lock()
	h.hostTimingHead = 0
	h.hostTimingCount = 0
	h.hostTimingRing = [256]ctl.HostFrameTiming{}
	h.hostTimingMu.Unlock()

	if h.xray != nil {
		h.xray.resetForReload()
	}
	h.scrubFrozenID = 0
	h.scrubCaptureID.Store(0)
	h.scrubMaxPrim.Store(-1)
	h.scrubMaxBatch.Store(-1)

	if h.mount != nil {
		if st := h.mount.getStore(); st != nil {
			st.ResetForReload()
		}
		h.syncOverlayFromMount()
	}
}

func (h *Host) applyWindowOpOnMain(sess *clientSession, op proto.WindowOp) {
	if h.win == nil {
		return
	}
	switch op.Kind {
	case proto.WinOpShow:
		wasVisible := h.win.IsVisible()
		if !wasVisible {
			if sess.reusedStartup {
				h.win.ShowInactive()
			} else {
				h.win.Show()
			}
		}
		h.kickInitialFrameIfAlreadyVisible(sess, wasVisible)
	case proto.WinOpShowInactive:
		wasVisible := h.win.IsVisible()
		if !wasVisible {
			h.win.ShowInactive()
		}
		h.kickInitialFrameIfAlreadyVisible(sess, wasVisible)
	case proto.WinOpHide:
		h.win.Hide()
	case proto.WinOpFocus:
		if !sess.reusedStartup {
			h.win.Focus()
		}
	case proto.WinOpBlur:
		h.win.Blur()
	case proto.WinOpCenter:
		h.win.Center()
	case proto.WinOpMinimize:
		h.win.Minimize()
	case proto.WinOpMaximize:
		h.win.Maximize()
	case proto.WinOpUnmaximize:
		h.win.Unmaximize()
	case proto.WinOpRestore:
		h.win.Restore()
	case proto.WinOpSetFullScreen:
		h.win.SetFullScreen(op.Bool)
	case proto.WinOpSetTitle:
		h.win.SetTitle(op.Text)
	case proto.WinOpSetBounds:
		h.win.SetBounds(op.Rect)
	case proto.WinOpSetContentBound:
		h.win.SetContentBounds(op.Rect)
	case proto.WinOpSetMinSize:
		h.win.SetMinimumSize(op.Size)
	case proto.WinOpSetMaxSize:
		h.win.SetMaximumSize(op.Size)
	case proto.WinOpSetResizable:
		h.win.SetResizable(op.Bool)
	case proto.WinOpSetMovable:
		h.win.SetMovable(op.Bool)
	case proto.WinOpSetAlwaysOnTop:
		h.win.SetAlwaysOnTop(op.Bool)
	case proto.WinOpSetOpacity:
		h.win.SetOpacity(op.Float)
	case proto.WinOpSetHasShadow:
		h.win.SetHasShadow(op.Bool)
	case proto.WinOpSetIgnoreMouse:
		h.win.SetIgnoreMouseEvents(op.Bool)
	case proto.WinOpSetBG:
		if op.Color != nil {
			h.win.SetBackgroundColor(*op.Color)
		}
	case proto.WinOpSetVibrancy:
		h.lastVib = op.Text
		h.win.SetVibrancy(op.Text)
	case proto.WinOpSetVibrancyTint:
		h.win.SetVibrancyTint(op.Color)
	case proto.WinOpStartDrag:
		h.win.StartDrag()
	case proto.WinOpTitleDouble:
		h.win.TitleBarDoubleClicked()
	case proto.WinOpClose:
		// In live mode Process B closing its logical window during reload MUST NOT destroy Process A's window.
	}
}

func (h *Host) kickInitialFrameIfAlreadyVisible(sess *clientSession, wasVisible bool) {
	if h.surf == nil {
		return
	}
	if !wasVisible {
		h.clientRequestedFrame.Store(true)
		h.surf.RequestFrame(driver.FrameImmediate)
		return
	}
	// Already visible on reload: synthesize SurfaceFrame directly to Process B #2 so Frame #1 starts immediately.
	h.clientRequestedFrame.Store(false)
	_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
		WinID: 1,
		Event: driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true},
	})
}

func (h *Host) applySurfaceOpOnMain(sess *clientSession, op proto.SurfaceOp) {
	if h.surf == nil {
		return
	}
	switch op.Kind {
	case proto.SurfOpRequestFrame:
		h.clientRequestedFrame.Store(true)
		h.surf.RequestFrame(op.Urgency)
	case proto.SurfOpFrameNow:
		h.clientRequestedFrame.Store(true)
		h.surf.FrameNow()
	case proto.SurfOpSetFrameRate:
		h.surf.SetFrameRate(op.FPS)
	case proto.SurfOpSetResidency:
		tier := op.Residency
		// Do not allow Process B to pause the host display link while the surface
		// is visible on screen or has an in-flight/requested frame.
		if h.surf != nil && !h.surf.Occluded() {
			if tier == driver.ResidencyHidden {
				tier = driver.ResidencyTier1A
			} else if tier == driver.ResidencyTier1B && h.clientRequestedFrame.Load() {
				tier = driver.ResidencyActive
			}
		}
		h.surf.SetResidency(tier)
		if h.renderer != nil {
			h.renderer.SetResidency(tier)
		}
	case proto.SurfOpSetBackground:
		h.surf.SetBackground(op.Color)
	case proto.SurfOpSetOpaque:
		h.surf.SetOpaque(op.Bool)
	case proto.SurfOpFirstFrame:
		if !h.firstSent {
			h.firstSent = true
			h.surf.FirstFrame()
		}
	case proto.SurfOpSetCursor:
		h.surf.SetCursor(op.Cursor)
	case proto.SurfOpSetTextInput:
		if op.TextInput != nil {
			h.surf.SetTextInput(driver.TextInputState{
				Active:        op.TextInput.Active,
				Purpose:       op.TextInput.Purpose,
				Caret:         op.TextInput.Caret,
				Text:          op.TextInput.Text,
				Start:         op.TextInput.Start,
				End:           op.TextInput.End,
				NoInputMethod: op.TextInput.NoInputMethod,
			})
		}
	case proto.SurfOpSetDropFormats:
		h.dropFmts = append(h.dropFmts[:0], op.DropFormats...)
		h.surf.SetDropFormats(h.dropFmts)
	case proto.SurfOpStartDataDrag:
		if op.Drag != nil {
			items := make([]transfer.Item, 0, len(op.Drag.Items))
			for _, wi := range op.Drag.Items {
				reps := make([]transfer.Representation, 0, len(wi.Formats))
				for f, b := range wi.Formats {
					reps = append(reps, transfer.Bytes(f, b))
				}
				if len(reps) > 0 {
					items = append(items, transfer.NewItem(reps...))
				}
			}
			h.surf.StartDataDrag(driver.DragRequest{
				Data:       transfer.New(items...),
				Operations: op.Drag.Operations,
				Session:    op.Drag.Session,
				X:          op.Drag.X,
				Y:          op.Drag.Y,
				Preview:    op.Drag.Preview,
				Width:      op.Drag.Width,
				Height:     op.Drag.Height,
				HotX:       op.Drag.HotX,
				HotY:       op.Drag.HotY,
				Done: func(res transfer.Result) {
					errStr := ""
					if res.Err != nil {
						errStr = res.Err.Error()
					}
					_ = sess.writeJSON(proto.MsgDragDone, proto.DragDone{
						WinID:     1,
						Operation: res.Operation,
						Canceled:  res.Canceled,
						Escaped:   res.Escaped,
						PointX:    res.Point.X,
						PointY:    res.Point.Y,
						Err:       errStr,
					})
				},
			})
		}
	case proto.SurfOpCancelDataDrag:
		h.surf.CancelDataDrag()
	}
}

func (h *Host) sendWindowEvent(kind proto.WindowEventKind) {
	sess := h.getActiveSession()
	if sess == nil {
		return
	}
	_ = sess.writeJSON(proto.MsgWindowEvent, proto.WindowEvent{
		WinID:   1,
		Kind:    kind,
		Metrics: h.captureMetricsOnMain(),
	})
}

type hostWinHandler struct {
	h   *Host
	gen uint64
}

func (w hostWinHandler) active() bool      { return w.gen == w.h.winGen.Load() }
func (w hostWinHandler) ShouldClose() bool { return true }
func (w hostWinHandler) Closed() {
	if !w.active() {
		return
	}
	// Destroy the GPU renderer before the platform window tears down its
	// native surface (Wayland wl_surface must outlive VkSwapchainKHR/VkSurfaceKHR).
	if w.h.renderer != nil {
		w.h.renderer.Destroy()
		w.h.renderer = nil
	}
	w.h.windowLost.Store(true)
	w.h.Quit()
}

func (w hostWinHandler) Focused() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvFocused)
		w.h.wakePendingOnMain()
	}
}
func (w hostWinHandler) Blurred() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvBlurred)
	}
}
func (w hostWinHandler) MenuItemClicked(id int) {
	if w.active() {
		w.h.sendMenuClick(1, id)
	}
}
func (w hostWinHandler) Moved() {
	if w.active() {
		if w.h.mount != nil {
			w.h.mount.OnParentMovedOrResized()
		}
		w.h.sendWindowEvent(proto.WinEvMoved)
	}
}
func (w hostWinHandler) Minimized() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvMinimized)
	}
}
func (w hostWinHandler) Restored() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvRestored)
	}
}
func (w hostWinHandler) Maximized() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvMaximized)
	}
}
func (w hostWinHandler) Unmaximized() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvUnmaximized)
	}
}
func (w hostWinHandler) EnteredFullScreen() {
	if w.active() {
		if w.h.mount != nil {
			w.h.mount.OnParentFullScreen(true)
		}
		w.h.sendWindowEvent(proto.WinEvEnteredFS)
	}
}
func (w hostWinHandler) LeftFullScreen() {
	if w.active() {
		if w.h.mount != nil {
			w.h.mount.OnParentFullScreen(false)
		}
		w.h.sendWindowEvent(proto.WinEvLeftFS)
	}
}
func (w hostWinHandler) TitleBarChanged() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvTitleBar)
	}
}
