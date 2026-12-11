package host

import (
	"encoding/json"
	"net"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

func (c *clientConn) sendMsg(kind proto.MsgKind, payload []byte) error {
	if c == nil || c.closed.Load() {
		return net.ErrClosed
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	return c.fw.WriteFrame(kind, payload)
}

func (c *clientConn) sendJSON(kind proto.MsgKind, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.sendMsg(kind, b)
}

func (c *clientConn) close() {
	if c == nil {
		return
	}
	if c.closed.CompareAndSwap(false, true) {
		_ = c.conn.Close()
	}
}

func (h *Host) acceptLoop() {
	defer h.wg.Done()
	for {
		conn, err := h.ln.Accept()
		if err != nil {
			return
		}
		cc := &clientConn{
			conn: conn,
			fw:   proto.NewFrameWriter(conn),
		}
		h.clientMu.Lock()
		prev := h.client
		h.client = cc
		h.clientMu.Unlock()
		if prev != nil {
			if prev.hadFrame.Load() {
				h.needReset.Store(true)
			}
			h.postMain(h.closeTransientWindowsOnMain)
			prev.close()
		} else if h.hasAppFrame.Load() {
			h.needReset.Store(true)
		}
		h.wg.Add(1)
		go h.serveClient(cc)
	}
}

func (h *Host) serveClient(cc *clientConn) {
	defer h.wg.Done()
	defer func() {
		if cc.hadFrame.Load() {
			h.needReset.Store(true)
		}
		cc.close()
		h.clientMu.Lock()
		wasActive := h.client == cc
		if wasActive {
			h.client = nil
		}
		h.clientMu.Unlock()
		if wasActive {
			h.postMain(h.closeTransientWindowsOnMain)
		}
	}()

	fr := proto.NewFrameReader(cc.conn)
	for {
		kind, payload, err := fr.ReadFrame()
		if err != nil {
			return
		}
		switch kind {
		case proto.MsgHello:
			if err := h.handleHello(cc); err != nil {
				return
			}
		case proto.MsgCreateWindow:
			cw, err := proto.DecodeJSON[proto.CreateWindow](payload)
			if err != nil {
				return
			}
			h.handleCreateWindow(cc, cw)
		case proto.MsgWindowOp:
			if op, err := proto.DecodeJSON[proto.WindowOp](payload); err == nil {
				h.handleWindowOp(cc, op)
			}
		case proto.MsgSurfaceOp:
			if op, err := proto.DecodeJSON[proto.SurfaceOp](payload); err == nil {
				h.handleSurfaceOp(op)
			}
		case proto.MsgPopupMenu:
			if req, err := proto.DecodeJSON[proto.PopupMenuReq](payload); err == nil {
				h.postMain(func() {
					if h.cfg.Backend == nil {
						return
					}
					var pw driver.Window
					if req.WinID != 0 {
						pw = h.wins[req.WinID]
					}
					if req.Menu != nil {
						h.cfg.Backend.PopupMenu(req.Menu, pw, req.Pos)
					}
				})
			}
		case proto.MsgSetAppMenu:
			if req, err := proto.DecodeJSON[proto.SetAppMenuReq](payload); err == nil {
				h.postMain(func() {
					if h.cfg.Backend != nil {
						h.cfg.Backend.SetApplicationMenu(req.Menu)
					}
				})
			}
		case proto.MsgSetWindowMenu:
			if req, err := proto.DecodeJSON[proto.SetWindowMenuReq](payload); err == nil {
				h.postMain(func() {
					if w := h.wins[req.WinID]; w != nil {
						w.SetMenu(req.Menu)
					}
				})
			}
		case proto.MsgUpdateMenuItem:
			if req, err := proto.DecodeJSON[proto.UpdateMenuItemReq](payload); err == nil {
				h.postMain(func() {
					if h.cfg.Backend != nil && req.Item != nil {
						h.cfg.Backend.UpdateMenuItem(req.Item)
					}
				})
			}
		case proto.MsgClipboardReq:
			if req, err := proto.DecodeJSON[proto.ClipboardReq](payload); err == nil {
				h.handleClipboardReq(cc, req)
			}
		case proto.MsgSyncReply:
			if sr, err := proto.DecodeSyncReply(payload); err == nil {
				h.resolveSyncWaiter(sr)
			}
		case proto.MsgStatePut:
			if sp, err := proto.DecodeStatePut(payload); err == nil {
				if sp.Delete {
					h.vault.Delete(sp.Key)
				} else {
					_ = h.vault.Put(sp.Key, sp.Value)
				}
			}
		case proto.MsgStateGet:
			if sg, err := proto.DecodeStateGet(payload); err == nil {
				rep := proto.StateReply{ReqID: sg.ReqID}
				if sg.All {
					rep.Entries = h.vault.GetAll()
					rep.Found = len(rep.Entries) > 0
				} else if v, ok := h.vault.Get(sg.Key); ok {
					rep.Found = true
					rep.Entries = []proto.StateEntry{{Key: sg.Key, Value: v}}
				}
				_ = cc.sendMsg(proto.MsgStateReply, proto.EncodeStateReply(rep))
			}
		case proto.MsgStateClear:
			h.vault.Clear()
		case proto.MsgFrame:
			ready, inline, err := proto.DecodeFrameReady(payload)
			if err != nil {
				continue
			}
			h.handleFrameAsync(cc, ready, inline)
		case proto.MsgQuit:
			return
		}
	}
}

func (h *Host) handleHello(cc *clientConn) error {
	ack, ok := runOnMainResult(h, func() proto.HelloAck {
		out := proto.HelloAck{
			Version:     proto.FrameVersion2,
			RefreshRate: 60,
			Scale:       1,
			GPUCaps:     h.probeHostCapsOnMain(),
			HostMonoNS:  int64(driver.MonotonicNow()),
		}
		if h.cfg.Backend != nil {
			out.Dark = h.cfg.Backend.Theme().IsDark()
			out.Prefs = h.cfg.Backend.Theme().Preferences()
			disps := h.cfg.Backend.Screen().Displays()
			out.Displays = disps
			if len(disps) > 0 && disps[0].ScaleFactor > 0 {
				out.Scale = disps[0].ScaleFactor
			}
		}
		return out
	})
	if !ok {
		ack = proto.HelloAck{
			Version:     proto.FrameVersion2,
			RefreshRate: 60,
			Scale:       1,
			HostMonoNS:  int64(driver.MonotonicNow()),
		}
	}
	h.shmMu.RLock()
	shm := h.shm
	if shm != nil {
		ack.SHMPath = shm.Path()
		ack.SHMSlotSize = shm.SlotSize()
	}
	h.shmMu.RUnlock()
	return cc.sendJSON(proto.MsgHelloAck, ack)
}

func (h *Host) handleCreateWindow(cc *clientConn, cw proto.CreateWindow) {
	select {
	case <-h.backendReady:
	case <-h.quitCh:
		return
	case <-time.After(3 * time.Second):
	}

	type winRes struct {
		winID   uint32
		reused  bool
		metrics proto.WindowMetrics
		err     error
	}
	ch := make(chan winRes, 1)
	h.postMain(func() {
		if h.closedOrQuitting() {
			return
		}
		if h.cfg.Backend == nil {
			winID := uint32(1)
			if (h.winCreated || cw.Panel || cw.Flyout != nil) && h.nextWinID > 1 {
				winID = h.nextWinID
				h.nextWinID++
			} else if !h.winCreated {
				h.nextWinID = 2
			}
			w := max(cw.Width, 1)
			ht := max(cw.Height, 1)
			m := proto.WindowMetrics{
				SurfWidth:  float64(w),
				SurfHeight: float64(ht),
				Scale:      1,
				Visible:    !cw.Hidden && cw.Flyout == nil,
			}
			reused := winID == 1 && h.winCreated && !cw.Panel && cw.Flyout == nil
			h.winCreated = true
			h.winMetrics[winID] = m
			ch <- winRes{winID: winID, reused: reused, metrics: m}
			return
		}

		// Reuse primary persistent host window for Process B #2's first window.
		if existing := h.wins[1]; existing != nil && !cw.Panel && cw.Flyout == nil {
			opts := cw.ToDriverOptions()
			reused := !h.standbyCreated
			h.standbyCreated = false
			if opts != nil && opts.Title != "" {
				existing.SetTitle(opts.Title)
			}
			m := snapshotMetrics(existing, opts)
			h.winMetrics[1] = m
			ch <- winRes{winID: 1, reused: reused, metrics: m}
			return
		}

		winID := uint32(1)
		if h.wins[1] != nil || cw.Panel || cw.Flyout != nil {
			if h.nextWinID < 2 {
				h.nextWinID = 2
			}
			winID = h.nextWinID
			h.nextWinID++
		} else if h.nextWinID < 2 {
			h.nextWinID = 2
		}

		opts := cw.ToDriverOptions()
		if cw.ParentWinID != 0 {
			opts.Parent = h.wins[cw.ParentWinID]
		}
		w, err := h.cfg.Backend.NewWindow(opts, &hostWindowHandler{h: h, winID: winID})
		if err != nil {
			ch <- winRes{err: err}
			return
		}
		if pref := strings.ToLower(strings.TrimSpace(h.cfg.GPUPref)); pref == "" || pref == "auto" || pref == "metal" {
			if surf := w.Surface(); surf != nil {
				_ = surf.Native()
			}
		}
		h.wins[winID] = w
		h.winCreated = true
		m := snapshotMetrics(w, opts)
		if cw.Hidden || cw.Flyout != nil {
			m.Visible = w.IsVisible()
		}
		h.winMetrics[winID] = m
		if winID == 1 && h.mount != nil && h.mount.IsOpen() {
			h.mount.applyEffectiveOnMain(h.mount.Config())
		}
		ch <- winRes{winID: winID, metrics: m}
	})

	var res winRes
	select {
	case res = <-ch:
	case <-h.quitCh:
		return
	}
	if res.err != nil {
		_ = cc.sendJSON(proto.MsgWindowCreated, proto.WindowCreated{Error: res.err.Error()})
		return
	}
	if cc != nil && res.winID == 1 {
		cc.reusedStartup.Store(res.reused)
	}
	_ = cc.sendJSON(proto.MsgWindowCreated, proto.WindowCreated{
		WinID:   res.winID,
		Reused:  res.reused,
		Metrics: res.metrics,
	})
	if res.reused && res.winID == 1 && res.metrics.Visible {
		// Kick an immediate SurfaceFrame so newly swapped Process B paints onto the reused window.
		h.forwardSurfaceEvent(1, driver.SurfaceEvent{
			Kind:      driver.SurfaceFrame,
			Paced:     true,
			Timestamp: driver.MonotonicNow(),
		})
	}
}

func snapshotMetrics(w driver.Window, opts *driver.WindowOptions) proto.WindowMetrics {
	m := proto.WindowMetrics{
		Bounds:        w.Bounds(),
		ContentBounds: w.ContentBounds(),
		TitleBar:      w.TitleBar(),
		CornerRadius:  w.CornerRadius(),
		Scale:         1,
		RefreshRate:   60,
		Visible:       w.IsVisible() || opts != nil,
		Focused:       w.IsFocused(),
		Minimized:     w.IsMinimized(),
		Maximized:     w.IsMaximized(),
		FullScreen:    w.IsFullScreen(),
	}
	if opts != nil {
		m.SurfWidth = float64(max(opts.Width, 1))
		m.SurfHeight = float64(max(opts.Height, 1))
	}
	if surf := w.Surface(); surf != nil {
		sw, sh, sc := surf.Size()
		if sw > 0 && sh > 0 {
			m.SurfWidth, m.SurfHeight = sw, sh
		}
		if sc > 0 {
			m.Scale = sc
		}
		if rr := surf.RefreshRate(); rr > 0 {
			m.RefreshRate = rr
		}
		m.Caps = surf.Caps()
		m.Occluded = surf.Occluded()
		m.WideGamut = surf.WideGamut()
		m.ShowsMaterial = surf.ShowsMaterial()
	}
	return m
}

func (h *Host) handleWindowOp(cc *clientConn, op proto.WindowOp) {
	h.postMain(func() {
		w := h.wins[op.WinID]
		if w == nil && op.WinID == 1 {
			w = h.primaryWindowOnMain()
		}
		if w == nil {
			return
		}
		reused := op.WinID <= 1 && cc != nil && cc.reusedStartup.Load()
		switch op.Kind {
		case proto.WinOpClose:
			// Ignore close on persistent WinID == 1 so hot reloads never destroy Process A's window.
			if op.WinID > 1 {
				h.destroyChildRendererOnMain(op.WinID)
				h.setWinTextInput(op.WinID, false)
				delete(h.wins, op.WinID)
				delete(h.winMetrics, op.WinID)
				w.Close()
			}
			return
		case proto.WinOpPlaceFlyout:
			if op.Flyout != nil {
				w.PlaceFlyout(*op.Flyout.ToDriver(), op.Size)
				h.winMetrics[op.WinID] = snapshotMetrics(w, nil)
			}
			return
		case proto.WinOpShow:
			wasVisible := w.IsVisible()
			if !wasVisible {
				if reused {
					w.ShowInactive()
				} else {
					w.Show()
				}
			}
			if op.WinID == 1 {
				h.kickInitialFrameOnMain(cc, wasVisible)
			}
			return
		case proto.WinOpShowInactive:
			wasVisible := w.IsVisible()
			if !wasVisible {
				w.ShowInactive()
			}
			if op.WinID == 1 {
				h.kickInitialFrameOnMain(cc, wasVisible)
			}
			return
		case proto.WinOpFocus:
			if !reused {
				w.Focus()
			}
			return
		case proto.WinOpSetVibrancy:
			w.SetVibrancy(op.Text)
			return
		case proto.WinOpSetVibrancyTint:
			w.SetVibrancyTint(op.Color)
			return
		case proto.WinOpSetTitle:
			w.SetTitle(op.Text)
			return
		case proto.WinOpSetBounds:
			w.SetBounds(op.Rect)
			return
		case proto.WinOpSetContentBound:
			w.SetContentBounds(op.Rect)
			return
		case proto.WinOpSetMinSize:
			w.SetMinimumSize(op.Size)
			return
		case proto.WinOpSetMaxSize:
			w.SetMaximumSize(op.Size)
			return
		case proto.WinOpSetOpacity:
			w.SetOpacity(op.Float)
			return
		case proto.WinOpSetBG:
			if op.Color != nil {
				w.SetBackgroundColor(*op.Color)
			}
			return
		}
		if fn, ok := winZeroOps[op.Kind]; ok {
			fn(w)
			return
		}
		if fn, ok := winBoolOps[op.Kind]; ok {
			fn(w, op.Bool)
		}
	})
}

func (h *Host) kickInitialFrameOnMain(cc *clientConn, wasVisible bool) {
	w := h.primaryWindowOnMain()
	if w == nil || w.Surface() == nil {
		return
	}
	if !wasVisible {
		h.clientReqFrame.Store(true)
		w.Surface().RequestFrame(driver.FrameImmediate)
		return
	}
	if cc != nil {
		_ = cc.sendMsg(proto.MsgSurfaceEvent, proto.AppendSurfaceEvent(nil, proto.SurfaceEventMsg{
			WinID: 1,
			Event: driver.SurfaceEvent{
				Kind:      driver.SurfaceFrame,
				Paced:     true,
				Timestamp: driver.MonotonicNow(),
			},
		}))
	}
}

var (
	winZeroOps = map[proto.WindowOpKind]func(driver.Window){
		proto.WinOpHide:        driver.Window.Hide,
		proto.WinOpBlur:        driver.Window.Blur,
		proto.WinOpCenter:      driver.Window.Center,
		proto.WinOpMinimize:    driver.Window.Minimize,
		proto.WinOpMaximize:    driver.Window.Maximize,
		proto.WinOpUnmaximize:  driver.Window.Unmaximize,
		proto.WinOpRestore:     driver.Window.Restore,
		proto.WinOpStartDrag:   driver.Window.StartDrag,
		proto.WinOpTitleDouble: driver.Window.TitleBarDoubleClicked,
	}
	winBoolOps = map[proto.WindowOpKind]func(driver.Window, bool){
		proto.WinOpSetFullScreen:  driver.Window.SetFullScreen,
		proto.WinOpSetResizable:   driver.Window.SetResizable,
		proto.WinOpSetMovable:     driver.Window.SetMovable,
		proto.WinOpSetAlwaysOnTop: driver.Window.SetAlwaysOnTop,
		proto.WinOpSetHasShadow:   driver.Window.SetHasShadow,
		proto.WinOpSetIgnoreMouse: driver.Window.SetIgnoreMouseEvents,
	}
)

func (h *Host) handleSurfaceOp(op proto.SurfaceOp) {
	h.postMain(func() {
		w := h.wins[op.WinID]
		if w == nil && op.WinID == 1 {
			w = h.primaryWindowOnMain()
		}
		if w == nil {
			return
		}
		surf := w.Surface()
		if surf == nil {
			return
		}
		switch op.Kind {
		case proto.SurfOpRequestFrame:
			if op.WinID <= 1 {
				h.clientReqFrame.Store(true)
			}
			surf.RequestFrame(op.Urgency)
		case proto.SurfOpFrameNow:
			if op.WinID <= 1 {
				h.clientReqFrame.Store(true)
			}
			surf.FrameNow()
		case proto.SurfOpSetFrameRate:
			surf.SetFrameRate(op.FPS)
		case proto.SurfOpSetResidency:
			tier := op.Residency
			if op.WinID <= 1 {
				// Guard visible host surface from being paused into Hidden residency during Process B idle/reload.
				if !surf.Occluded() {
					if tier == driver.ResidencyHidden {
						tier = driver.ResidencyTier1A
					} else if tier == driver.ResidencyTier1B && h.clientReqFrame.Load() {
						tier = driver.ResidencyActive
					}
				}
				surf.SetResidency(tier)
				if h.renderer != nil {
					h.renderer.SetResidency(tier)
				}
			} else {
				surf.SetResidency(tier)
				if cr := h.childRenderers[op.WinID]; cr != nil && cr.r != nil {
					cr.r.SetResidency(tier)
				}
			}
		case proto.SurfOpSetBackground:
			surf.SetBackground(op.Color)
		case proto.SurfOpSetOpaque:
			surf.SetOpaque(op.Bool)
		case proto.SurfOpFirstFrame:
			if op.WinID <= 1 {
				if !h.firstSent {
					h.firstSent = true
					surf.FirstFrame()
				}
			} else {
				surf.FirstFrame()
			}
		case proto.SurfOpSetCursor:
			surf.SetCursor(op.Cursor)
		case proto.SurfOpSetDropFormats:
			surf.SetDropFormats(op.DropFormats)
		case proto.SurfOpSetTextInput:
			if op.TextInput != nil {
				winID := op.WinID
				if winID == 0 {
					winID = 1
				}
				h.setWinTextInput(winID, op.TextInput.Active)
				surf.SetTextInput(driver.TextInputState{
					Active:        op.TextInput.Active,
					Purpose:       op.TextInput.Purpose,
					Caret:         op.TextInput.Caret,
					Text:          op.TextInput.Text,
					Start:         op.TextInput.Start,
					End:           op.TextInput.End,
					NoInputMethod: op.TextInput.NoInputMethod,
				})
			}
		case proto.SurfOpStartDataDrag:
			if op.Drag != nil {
				items := make([]transfer.Item, 0, len(op.Drag.Items))
				for _, wi := range op.Drag.Items {
					reps := make([]transfer.Representation, 0, len(wi.Formats))
					for fk, data := range wi.Formats {
						reps = append(reps, transfer.Bytes(fk, data))
					}
					items = append(items, transfer.NewItem(reps...))
				}
				winID := op.WinID
				if winID == 0 {
					winID = 1
				}
				surf.StartDataDrag(driver.DragRequest{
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
						errText := ""
						if res.Err != nil {
							errText = res.Err.Error()
						}
						if c := h.activeClient(); c != nil {
							_ = c.sendJSON(proto.MsgDragDone, proto.DragDone{
								WinID:     winID,
								Operation: res.Operation,
								Canceled:  res.Canceled,
								Escaped:   res.Escaped,
								PointX:    res.Point.X,
								PointY:    res.Point.Y,
								Err:       errText,
							})
						}
					},
				})
			}
		case proto.SurfOpCancelDataDrag:
			surf.CancelDataDrag()
		}
	})
}

func (h *Host) handleClipboardReq(cc *clientConn, req proto.ClipboardReq) {
	h.postMain(func() {
		rep := proto.ClipboardReply{ReqID: req.ReqID}
		if h.cfg.Backend == nil {
			rep.Err = "clipboard unavailable"
			_ = cc.sendJSON(proto.MsgClipboardReply, rep)
			return
		}
		cb := h.cfg.Backend.Clipboard()
		if cb == nil {
			rep.Err = "clipboard unavailable"
			_ = cc.sendJSON(proto.MsgClipboardReply, rep)
			return
		}
		switch req.Op {
		case "read_text":
			rep.Text = cb.ReadText()
		case "write_text":
			cb.WriteText(req.Text)
		case "read_html":
			rep.Text = cb.ReadHTML()
		case "write_html":
			cb.WriteHTML(req.Text)
		case "read_image":
			rep.Bytes = cb.ReadImage()
		case "write_image":
			if err := cb.WriteImage(req.Bytes); err != nil {
				rep.Err = err.Error()
			}
		case "clear":
			cb.Clear()
		case "available_formats":
			rep.Formats = cb.AvailableFormats()
		case "transfer_formats":
			rep.TransferFormats = cb.Formats()
		case "flush":
			if err := cb.Flush(); err != nil {
				rep.Err = err.Error()
			}
		case "close":
			cb.Close()
		case "read_data":
			data, err := cb.ReadData(req.Formats)
			if err != nil {
				rep.Err = err.Error()
				break
			}
			for _, it := range data.Items() {
				fmap := make(map[transfer.Format][]byte)
				for _, f := range it.Formats() {
					if b, rerr := it.Read(f); rerr == nil {
						fmap[f] = b
					}
				}
				rep.Items = append(rep.Items, proto.DragItemWire{Formats: fmap})
			}
		case "write_data":
			items := make([]transfer.Item, 0, len(req.Items))
			for _, wi := range req.Items {
				reps := make([]transfer.Representation, 0, len(wi.Formats))
				for fk, data := range wi.Formats {
					reps = append(reps, transfer.Bytes(fk, data))
				}
				items = append(items, transfer.NewItem(reps...))
			}
			if err := cb.WriteData(transfer.New(items...), req.Concealed, nil); err != nil {
				rep.Err = err.Error()
			}
		}
		_ = cc.sendJSON(proto.MsgClipboardReply, rep)
	})
}

func (h *Host) allocSyncWaiter() (uint64, chan proto.SyncReply) {
	ch := make(chan proto.SyncReply, 1)
	h.syncMu.Lock()
	h.nextSyncID++
	id := h.nextSyncID
	h.pendingSync[id] = ch
	h.syncMu.Unlock()
	return id, ch
}

func (h *Host) resolveSyncWaiter(sr proto.SyncReply) {
	h.syncMu.Lock()
	ch := h.pendingSync[sr.ReqID]
	delete(h.pendingSync, sr.ReqID)
	h.syncMu.Unlock()
	if ch != nil {
		ch <- sr
	}
}

func (h *Host) dropSyncWaiter(id uint64) {
	h.syncMu.Lock()
	delete(h.pendingSync, id)
	h.syncMu.Unlock()
}

func (h *Host) failAllSyncWaiters() {
	h.syncMu.Lock()
	for id, ch := range h.pendingSync {
		delete(h.pendingSync, id)
		close(ch)
	}
	h.syncMu.Unlock()
}

func (h *Host) forwardWindowEvent(winID uint32, kind proto.WindowEventKind) {
	c := h.activeClient()
	if c == nil {
		return
	}
	var m proto.WindowMetrics
	if w := h.wins[winID]; w != nil {
		m = snapshotMetrics(w, nil)
	}
	_ = c.sendJSON(proto.MsgWindowEvent, proto.WindowEvent{
		WinID:   winID,
		Kind:    kind,
		Metrics: m,
	})
}

func (h *Host) forwardSurfaceEvent(winID uint32, ev driver.SurfaceEvent) driver.EventOutcome {
	c := h.activeClient()
	if c == nil {
		return driver.OutcomeIgnored
	}
	if winID <= 1 && ev.Kind == driver.SurfaceFrame && h.pendingFrames.Load() >= 2 {
		return driver.OutcomeDeferred
	}
	if ev.Kind == driver.SurfaceResize && (ev.Width <= 0 || ev.Height <= 0) {
		if w := h.wins[winID]; w != nil {
			if surf := w.Surface(); surf != nil {
				sw, sh, ssc := surf.Size()
				if sw > 0 && sh > 0 {
					ev.Width, ev.Height = sw, sh
				}
				if ev.Scale <= 0 && ssc > 0 {
					ev.Scale = ssc
				}
			}
		}
	}

	needSync := ev.Kind == driver.DataDragOver || ev.Kind == driver.DataDrop || ev.Kind == driver.FileDragOver || ev.Kind == driver.FileDrop
	var reqID uint64
	var waitCh chan proto.SyncReply
	if needSync {
		reqID, waitCh = h.allocSyncWaiter()
	}

	msg := proto.SurfaceEventMsg{
		WinID: winID,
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
	raw := proto.AppendSurfaceEvent(nil, msg)
	if err := c.sendMsg(proto.MsgSurfaceEvent, raw); err != nil {
		if reqID != 0 {
			h.dropSyncWaiter(reqID)
		}
		return driver.OutcomeIgnored
	}
	if !needSync {
		if ev.Kind == driver.KeyPressed && h.isWinTextInputActive(winID) && hostKeyMayProduceTextInput(ev) {
			return driver.OutcomeTextInput
		}
		return driver.OutcomeHandled
	}

	t := time.NewTimer(250 * time.Millisecond)
	defer t.Stop()
	select {
	case rep, ok := <-waitCh:
		if !ok {
			return driver.OutcomeIgnored
		}
		if ev.Drag != nil && rep.DragOp != 0 {
			ev.Drag.Operation = rep.DragOp
		}
		return rep.Outcome
	case <-h.quitCh:
		h.dropSyncWaiter(reqID)
		return driver.OutcomeIgnored
	case <-t.C:
		h.dropSyncWaiter(reqID)
		return driver.OutcomeIgnored
	}
}

func (h *Host) setWinTextInput(winID uint32, active bool) {
	if h == nil || winID == 0 {
		return
	}
	h.textInputMu.Lock()
	if active {
		if h.winTextInput == nil {
			h.winTextInput = make(map[uint32]bool, 4)
		}
		h.winTextInput[winID] = true
	} else {
		delete(h.winTextInput, winID)
	}
	h.textInputMu.Unlock()
}

func (h *Host) isWinTextInputActive(winID uint32) bool {
	if h == nil || winID == 0 {
		return false
	}
	h.textInputMu.Lock()
	active := h.winTextInput[winID]
	h.textInputMu.Unlock()
	return active
}

func (h *Host) clearAllWinTextInput() {
	if h == nil {
		return
	}
	h.textInputMu.Lock()
	clear(h.winTextInput)
	h.textInputMu.Unlock()
}

func hostKeyMayProduceTextInput(ev driver.SurfaceEvent) bool {
	if ev.Text != "" {
		return true
	}
	if ev.Mods&(driver.ModCtrl|driver.ModSuper) != 0 {
		return false
	}
	switch ev.Key {
	case driver.KeyUnknown, driver.KeySpace, driver.KeyMinus, driver.KeyEqual, driver.KeyComma, driver.KeyPeriod,
		driver.KeySlash, driver.KeySemicolon, driver.KeyQuote, driver.KeyBracketLeft, driver.KeyBracketRight, driver.KeyBackslash, driver.KeyBackquote:
		return true
	}
	return (ev.Key >= driver.Key0 && ev.Key <= driver.Key9) || (ev.Key >= driver.KeyA && ev.Key <= driver.KeyZ)
}

// --- Per-Window Driver Handler ---

type hostWindowHandler struct {
	h     *Host
	winID uint32
}

func (wh *hostWindowHandler) ShouldClose() bool {
	wh.h.forwardWindowEvent(wh.winID, proto.WinEvShouldClose)
	return true
}
func (wh *hostWindowHandler) Closed() {
	if wh.winID == 1 {
		if wh.h.mount != nil {
			wh.h.mount.OnParentClosed()
		}
		// Tear down the primary window's GPU renderer before its native surface/CAMetalLayer
		// is gone so reopening a window (e.g. macOS Dock click) binds a fresh renderer instead
		// of rendering into a freed layer.
		if wh.h.renderer != nil {
			wh.h.renderer.Destroy()
			wh.h.renderer = nil
		}
		wh.h.lastW = 0
		wh.h.lastH = 0
		wh.h.lastScale = 0
		wh.h.firstSent = false
		wh.h.lastOverlayDesc = gpu.ExternalTextureDesc{}
		wh.h.lastCompAppItems = 0
		wh.h.lastCompOverlayID = 0
		wh.h.lastRenderedComposite = false
		if wh.h.hasAppFrame.Load() {
			wh.h.needReset.Store(true)
		}
	} else {
		wh.h.destroyChildRendererOnMain(wh.winID)
	}
	wh.h.setWinTextInput(wh.winID, false)
	_, had := wh.h.wins[wh.winID]
	delete(wh.h.wins, wh.winID)
	delete(wh.h.winMetrics, wh.winID)
	if wh.winID == 1 || had {
		wh.h.forwardWindowEvent(wh.winID, proto.WinEvClosed)
	}
}
func (wh *hostWindowHandler) Focused() { wh.h.forwardWindowEvent(wh.winID, proto.WinEvFocused) }
func (wh *hostWindowHandler) Blurred() { wh.h.forwardWindowEvent(wh.winID, proto.WinEvBlurred) }
func (wh *hostWindowHandler) MenuItemClicked(id int) {
	if c := wh.h.activeClient(); c != nil {
		_ = c.sendJSON(proto.MsgMenuClick, proto.MenuClickMsg{WinID: wh.winID, ItemID: id})
	}
}
func (wh *hostWindowHandler) Resized() {
	if wh.winID == 1 && wh.h.mount != nil {
		wh.h.runOnMainSafe(func() { wh.h.mount.OnParentResized() })
	}
	wh.h.forwardWindowEvent(wh.winID, proto.WinEvResized)
}
func (wh *hostWindowHandler) Moved() {
	if wh.winID == 1 && wh.h.mount != nil {
		wh.h.runOnMainSafe(func() { wh.h.mount.OnParentMoved() })
	}
	wh.h.forwardWindowEvent(wh.winID, proto.WinEvMoved)
}
func (wh *hostWindowHandler) Minimized()   { wh.h.forwardWindowEvent(wh.winID, proto.WinEvMinimized) }
func (wh *hostWindowHandler) Restored()    { wh.h.forwardWindowEvent(wh.winID, proto.WinEvRestored) }
func (wh *hostWindowHandler) Maximized()   { wh.h.forwardWindowEvent(wh.winID, proto.WinEvMaximized) }
func (wh *hostWindowHandler) Unmaximized() { wh.h.forwardWindowEvent(wh.winID, proto.WinEvUnmaximized) }
func (wh *hostWindowHandler) EnteredFullScreen() {
	if wh.winID == 1 && wh.h.mount != nil {
		wh.h.runOnMainSafe(func() { wh.h.mount.OnParentFullScreen(true) })
	}
	wh.h.forwardWindowEvent(wh.winID, proto.WinEvEnteredFS)
}
func (wh *hostWindowHandler) LeftFullScreen() {
	if wh.winID == 1 && wh.h.mount != nil {
		wh.h.runOnMainSafe(func() { wh.h.mount.OnParentFullScreen(false) })
	}
	wh.h.forwardWindowEvent(wh.winID, proto.WinEvLeftFS)
}
func (wh *hostWindowHandler) TitleBarChanged() {
	wh.h.forwardWindowEvent(wh.winID, proto.WinEvTitleBar)
}
func (wh *hostWindowHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if wh.winID == 1 {
		return wh.h.handleHostSurfaceEvent(ev)
	}
	return wh.h.forwardSurfaceEvent(wh.winID, ev)
}

// Keep direct Host implementations of WindowHandler for backwards compatibility with callers/tests.
func (h *Host) ShouldClose() bool  { return (&hostWindowHandler{h: h, winID: 1}).ShouldClose() }
func (h *Host) Closed()            { (&hostWindowHandler{h: h, winID: 1}).Closed() }
func (h *Host) Focused()           { (&hostWindowHandler{h: h, winID: 1}).Focused() }
func (h *Host) Blurred()           { (&hostWindowHandler{h: h, winID: 1}).Blurred() }
func (h *Host) Resized()           { (&hostWindowHandler{h: h, winID: 1}).Resized() }
func (h *Host) Moved()             { (&hostWindowHandler{h: h, winID: 1}).Moved() }
func (h *Host) Minimized()         { (&hostWindowHandler{h: h, winID: 1}).Minimized() }
func (h *Host) Restored()          { (&hostWindowHandler{h: h, winID: 1}).Restored() }
func (h *Host) Maximized()         { (&hostWindowHandler{h: h, winID: 1}).Maximized() }
func (h *Host) Unmaximized()       { (&hostWindowHandler{h: h, winID: 1}).Unmaximized() }
func (h *Host) EnteredFullScreen() { (&hostWindowHandler{h: h, winID: 1}).EnteredFullScreen() }
func (h *Host) LeftFullScreen()    { (&hostWindowHandler{h: h, winID: 1}).LeftFullScreen() }
func (h *Host) TitleBarChanged()   { (&hostWindowHandler{h: h, winID: 1}).TitleBarChanged() }
func (h *Host) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	return h.handleHostSurfaceEvent(ev)
}
