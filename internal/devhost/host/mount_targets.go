package host

import (
	"errors"
	"math"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func (m *mountManager) runtimeMatchesOnMain(eff ctl.MountConfig) bool {
	if !m.h.ready.Load() || !m.h.b.IsMainThread() {
		return false
	}
	if !eff.Open || eff.Mode == ctl.MountInWindow {
		return m.devWin == nil
	}
	if eff.Mode == ctl.MountAttachedPanel {
		return m.devWin != nil && m.tracker != nil
	}
	if eff.Mode == ctl.MountDetachedWindow {
		return m.devWin != nil && m.tracker == nil
	}
	return false
}

func (m *mountManager) applyEffectiveOnMain(eff ctl.MountConfig) {
	if !eff.Open || eff.Mode == ctl.MountInWindow {
		m.closeExternalWindowOnMain()
		return
	}

	if eff.Mode == ctl.MountAttachedPanel {
		if m.h.win == nil || !driver.SupportsAttachedPanel(m.h.b) {
			m.closeExternalWindowOnMain()
			m.mu.Lock()
			m.active.Mode = ctl.MountInWindow
			m.mu.Unlock()
			return
		}
		m.mu.Lock()
		customW, customH := m.userCustomWidth, m.userCustomHeight
		m.mu.Unlock()
		if m.devWin != nil && m.tracker != nil {
			m.tracker.SetEdge(parseCompanionEdge(eff.Edge))
			m.tracker.SetSize(companionSizeForConfig(eff, customW, customH))
			m.tracker.Sync()
			m.devWin.ShowInactive()
			return
		}
		m.closeExternalWindowOnMain()
		if err := m.openExternalWindowOnMain(eff, true); err != nil {
			m.mu.Lock()
			m.active.Mode = ctl.MountInWindow
			m.mu.Unlock()
		}
		return
	}

	// ctl.MountDetachedWindow
	if m.devWin != nil && m.tracker == nil {
		b := m.devWin.Bounds()
		if eff.Width > 0 && eff.Height > 0 && (b.Width != eff.Width || b.Height != eff.Height) {
			b.Width = eff.Width
			b.Height = eff.Height
			m.devWin.SetBounds(b)
		}
		m.devWin.Show()
		return
	}
	m.closeExternalWindowOnMain()
	if err := m.openExternalWindowOnMain(eff, false); err != nil {
		m.mu.Lock()
		m.active.Mode = ctl.MountInWindow
		m.mu.Unlock()
	}
}

func (m *mountManager) openExternalWindowOnMain(eff ctl.MountConfig, attached bool) error {
	h := m.h
	st := m.ensureStore()
	gen := m.winGen.Add(1)

	var winOpts *driver.WindowOptions
	if attached {
		winOpts = &driver.WindowOptions{
			Title:          "Etch DevTools",
			Width:          eff.Width,
			Height:         eff.Height,
			UseContentSize: true,
			MinSize:        driver.Size{Width: 300, Height: 360},
			Parent:         h.win,
			Panel:          true,
			AttachedPanel:  true,
			Frameless:      true,
			CornerRadius:   10,
			Resizable:      true,
			Movable:        false,
			Closable:       false,
			Minimizable:    false,
			Maximizable:    false,
			Focusable:      true,
			HasShadow:      true,
			Opacity:        1,
			Surface:        true,
		}
	} else {
		winOpts = &driver.WindowOptions{
			Title:       "Etch DevTools",
			Width:       eff.Width,
			Height:      eff.Height,
			Center:      true,
			Frameless:   false,
			Resizable:   true,
			Movable:     true,
			Closable:    true,
			Focusable:   true,
			Maximizable: true,
			Minimizable: true,
			HasShadow:   true,
			Opacity:     1,
			Surface:     true,
		}
	}

	wh := &devToolsWinHandler{m: m, gen: gen}
	win, err := h.b.NewWindow(winOpts, wh)
	if err != nil {
		return err
	}
	sHost := win.Surface()
	if sHost == nil {
		m.winGen.Add(1)
		win.Close()
		return errors.New("devhost/host: devtools window returned nil Surface")
	}

	rt := engine.NewRuntime(engine.RuntimeOptions{
		Backend: h.cfg.GPUPref,
		Probe:   probe.NewRecorder(false),
	})
	view, err := ui.BindSurface(func(c *ui.Ctx) {
		devtools.RenderView(c, st)
	}, ui.ViewOptions{}, func(cb engine.Callbacks) (*engine.Runtime, *engine.Surface, error) {
		return rt, engine.NewSurface(engine.SurfaceOptions{
			Runtime:          rt,
			Callbacks:        cb,
			NoResidencyTimer: true,
		}), nil
	})
	if err != nil {
		m.winGen.Add(1)
		rt.Close()
		win.Close()
		return err
	}

	_, _, scale := sHost.Size()
	if scale <= 0 {
		scale = 1
	}
	refreshPeriod := time.Second / 60
	if hz := h.detectRefreshRate(); hz > 0 {
		refreshPeriod = time.Duration(float64(time.Second) / hz)
	}
	conn := &content.Conn{
		Surface:   sHost,
		Host:      sHost,
		Clipboard: h.b.Clipboard(),
		Env: content.Env{
			Dark:          true,
			Scale:         scale,
			RefreshPeriod: refreshPeriod,
			Focused:       !attached,
		},
		Post: func(fn func()) {
			h.postMain(fn)
		},
		Invalidate: func() {
			if view != nil && view.Surface() != nil {
				view.Surface().MarkDirty(content.DirtyTree)
			}
		},
	}
	wh.conn = conn
	view.Content().AttachContent(conn)
	if view.Surface() != nil {
		view.Surface().MarkDirty(content.DirtyTree)
	}

	m.devWin = win
	m.devRT = rt
	m.devView = view
	m.devSurf = view.Surface()
	m.devConn = conn

	if attached {
		m.mu.Lock()
		customW, customH := m.userCustomWidth, m.userCustomHeight
		m.mu.Unlock()
		m.tracker = driver.NewCompanionTracker(h.b, h.win, win, parseCompanionEdge(eff.Edge), companionSizeForConfig(eff, customW, customH), 2)
		win.ShowInactive()
		m.tracker.Sync()
	} else {
		m.tracker = nil
		win.Show()
	}
	if view.Surface() != nil {
		view.Surface().MarkDirty(content.DirtyTree)
	}
	sHost.RequestFrame(driver.FrameImmediate)
	return nil
}

func (m *mountManager) closeExternalWindowOnMain() {
	m.winGen.Add(1)
	tr := m.tracker
	view := m.devView
	surf := m.devSurf
	rt := m.devRT
	win := m.devWin
	m.tracker = nil
	m.devView = nil
	m.devSurf = nil
	m.devRT = nil
	m.devWin = nil
	m.devConn = nil
	_ = tr

	if view != nil {
		view.Detach()
	}
	if surf != nil {
		surf.Detach()
	}
	if win != nil {
		win.Close()
	}
	if rt != nil {
		rt.Close()
	}
}

func (m *mountManager) OnParentMovedOrResized() {
	if m == nil || m.tracker == nil {
		return
	}
	m.tracker.Sync()
}

func (m *mountManager) OnParentFullScreen(inFS bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.inFullScreen = inFS
	cfg := m.cfg
	m.mu.Unlock()

	if m.tracker != nil {
		fallback := m.tracker.OnParentFullScreen(inFS)
		m.mu.Lock()
		if fallback && cfg.Open {
			m.active.Mode = ctl.MountInWindow
			m.active.Open = true
		} else {
			m.active = cfg
		}
		m.mu.Unlock()
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlayOnMain()
		return
	}

	if cfg.Open && cfg.Mode == ctl.MountAttachedPanel {
		m.mu.Lock()
		if inFS {
			m.active.Mode = ctl.MountInWindow
			m.active.Open = true
		} else {
			m.active = cfg
		}
		eff := m.active
		m.mu.Unlock()
		if !inFS {
			m.applyEffectiveOnMain(eff)
		}
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlayOnMain()
	}
}

func (m *mountManager) OnParentRecreated() {
	if m == nil {
		return
	}
	m.mu.Lock()
	eff := m.active
	m.mu.Unlock()
	if eff.Open && eff.Mode == ctl.MountAttachedPanel && m.devWin != nil {
		m.closeExternalWindowOnMain()
		m.applyEffectiveOnMain(eff)
	}
}

func (h *Host) collectAtlasSnapshotOnMain() devtools.AtlasSnapshot {
	var snap devtools.AtlasSnapshot
	addAtlas := func(kind string, pa *atlas.PagedAtlas) {
		if pa == nil {
			return
		}
		as := pa.Stats()
		snap.Kinds = append(snap.Kinds, devtools.AtlasKindStats{
			Kind:         kind,
			Pages:        as.Pages,
			ActivePages:  as.ActivePages,
			PinnedPages:  as.PinnedPages,
			UsedArea:     as.UsedArea,
			TotalArea:    as.TotalArea,
			BackingBytes: as.BackingBytes,
		})
		snap.TotalBytes += uint64(as.BackingBytes)
	}
	addAtlas("Mask", h.appRes.MaskAtlas)
	addAtlas("Shape", h.appRes.ShapeAtlas)
	addAtlas("Color", h.appRes.ColorAtlas)
	if h.appRes.Images != nil {
		snap.ImageCount = h.appRes.Images.Len()
		snap.ImageBytes = h.appRes.Images.UsedBytes()
		snap.TotalBytes += snap.ImageBytes
	}
	return snap
}

func (h *Host) syncOverlayFromMount() {
	if h == nil || h.overlay == nil || h.mount == nil {
		return
	}
	h.mount.mu.Lock()
	st := h.mount.st
	active := h.mount.active
	h.mount.mu.Unlock()

	inWinOpen := active.Open && active.Mode == ctl.MountInWindow
	ovr, scrub, warnCount, jankCount := isOverrideActive(st)
	h.overlay.SetDevToolsState(st, active.Open, inWinOpen, active, ovr, scrub, warnCount, jankCount)
}

func (h *Host) requestOrRenderOverlay() {
	if h == nil || h.surf == nil {
		return
	}
	if h.ready.Load() && h.b != nil && h.b.IsMainThread() {
		h.requestOrRenderOverlayOnMain()
		return
	}
	h.requestOverlayFrame(driver.FrameImmediate)
}

func (h *Host) requestOrRenderOverlayOnMain() {
	if h == nil || h.surf == nil {
		return
	}
	h.surf.RequestFrame(driver.FrameImmediate)
}

type devToolsWinHandler struct {
	m    *mountManager
	gen  uint64
	conn *content.Conn
}

func (w *devToolsWinHandler) active() bool      { return w.m != nil && w.gen == w.m.winGen.Load() }
func (w *devToolsWinHandler) ShouldClose() bool { return true }
func (w *devToolsWinHandler) Closed() {
	if !w.active() {
		return
	}
	m := w.m
	m.winGen.Add(1)
	view := m.devView
	surf := m.devSurf
	rt := m.devRT
	m.tracker = nil
	m.devView = nil
	m.devSurf = nil
	m.devRT = nil
	m.devWin = nil
	m.devConn = nil
	if view != nil {
		view.Detach()
	}
	if surf != nil {
		surf.Detach()
	}
	if rt != nil {
		rt.Close()
	}
	m.mu.Lock()
	m.cfg.Open = false
	m.active.Open = false
	cfg := m.cfg
	st := m.st
	m.mu.Unlock()
	if st != nil && (st.ScrubMaxPrim.Peek() >= 0 || st.ScrubMaxBatch.Peek() >= 0) {
		st.SetScrubLimit(-1, -1)
	}
	if st != nil && st.Mount.Peek() != cfg {
		st.Mount.Set(cfg)
	}
	if m.h.bridge != nil {
		m.h.bridge.mountMu.Lock()
		m.h.bridge.mount = cfg
		m.h.bridge.mountMu.Unlock()
	}
	m.h.syncOverlayFromMount()
	m.h.requestOrRenderOverlayOnMain()
}
func (w *devToolsWinHandler) Focused() {
	if w.active() && w.conn != nil {
		w.conn.Env.Focused = true
		if w.conn.EnvChanged != nil {
			w.conn.EnvChanged(w.conn.Env, content.EnvFocused)
		}
		w.m.wakeDevSurfaceOnMain()
	}
}
func (w *devToolsWinHandler) Blurred() {
	if w.active() && w.conn != nil {
		w.conn.Env.Focused = false
		if w.conn.EnvChanged != nil {
			w.conn.EnvChanged(w.conn.Env, content.EnvFocused)
		}
	}
}
func (w *devToolsWinHandler) MenuItemClicked(int) {}
func (w *devToolsWinHandler) Resized() {
	if w.active() {
		w.m.onDevWindowResizedOnMain()
	}
}
func (w *devToolsWinHandler) Moved()             {}
func (w *devToolsWinHandler) Minimized()         {}
func (w *devToolsWinHandler) Restored()          {}
func (w *devToolsWinHandler) Maximized()         {}
func (w *devToolsWinHandler) Unmaximized()       {}
func (w *devToolsWinHandler) EnteredFullScreen() {}
func (w *devToolsWinHandler) LeftFullScreen()    {}
func (w *devToolsWinHandler) TitleBarChanged()   {}
func (w *devToolsWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if !w.active() || w.conn == nil || w.conn.Event == nil {
		return driver.OutcomeIgnored
	}
	return w.conn.Event(ev)
}

func parseCompanionEdge(edge string) driver.CompanionEdge {
	switch strings.ToLower(strings.TrimSpace(edge)) {
	case "left":
		return driver.CompanionLeft
	case "bottom":
		return driver.CompanionBottom
	case "top":
		return driver.CompanionTop
	default:
		return driver.CompanionRight
	}
}

func companionSizeForConfig(cfg ctl.MountConfig, customW, customH bool) driver.Size {
	switch parseCompanionEdge(cfg.Edge) {
	case driver.CompanionBottom, driver.CompanionTop:
		w := 0
		if customW && cfg.Width > 0 {
			w = cfg.Width
		}
		return driver.Size{Width: w, Height: cfg.Height}
	default:
		h := 0
		if customH && cfg.Height > 0 {
			h = cfg.Height
		}
		return driver.Size{Width: cfg.Width, Height: h}
	}
}

func (m *mountManager) onDevWindowResizedOnMain() {
	if m == nil || m.devWin == nil {
		return
	}
	var newW, newH int
	var customW, customH bool
	var changed bool

	if m.tracker != nil {
		sz, ok := m.tracker.AdoptCurrentSize()
		if !ok {
			return
		}
		changed = true
		newW = sz.Width
		newH = sz.Height
		switch parseCompanionEdge(m.cfg.Edge) {
		case driver.CompanionBottom, driver.CompanionTop:
			if newW > 0 {
				customW = true
			}
		default:
			if newH > 0 {
				customH = true
			}
		}
	} else {
		b := m.devWin.Bounds()
		if b.Width <= 0 || b.Height <= 0 {
			return
		}
		newW = b.Width
		newH = b.Height
		changed = true
	}
	if !changed {
		return
	}

	m.mu.Lock()
	if newW > 0 {
		m.cfg.Width = newW
		m.active.Width = newW
	}
	if newH > 0 {
		m.cfg.Height = newH
		m.active.Height = newH
	}
	if customW {
		m.userCustomWidth = true
	}
	if customH {
		m.userCustomHeight = true
	}
	cfg := m.cfg
	st := m.st
	m.mu.Unlock()

	if st != nil && st.Mount.Peek() != cfg {
		st.Mount.Set(cfg)
	}
	if m.h != nil && m.h.bridge != nil {
		m.h.bridge.mountMu.Lock()
		m.h.bridge.mount = cfg
		m.h.bridge.mountMu.Unlock()
	}
}

// clampDrawOrderPlan copies src into dst without mutating src and clips Batches
// and PassOps to [0..maxBatch] / [0..maxPrim] for live X-Ray draw-order scrubbing.
func clampDrawOrderPlan(
	dst, src *scene.FramePlan,
	batchScratch *[]scene.DrawBatch,
	boundsScratch *[]geom.RectF,
	passOpScratch *[]scene.PassOp,
	maxPrim, maxBatch int,
) *scene.FramePlan {
	if maxPrim < 0 && maxBatch < 0 {
		return src
	}
	*dst = *src
	dst.FullDamage = true
	if !src.Viewport.Empty() {
		dst.DamageRects = src.DamageRects
		dst.DamageUnion = src.DamageUnion
	}

	limitBatches := len(src.Batches)
	if maxBatch >= 0 {
		limitBatches = min(maxBatch+1, limitBatches)
	}

	batches := (*batchScratch)[:0]
	var bounds []geom.RectF
	hasBounds := len(src.BatchBounds) == len(src.Batches)
	if hasBounds {
		bounds = (*boundsScratch)[:0]
	}

	remPrims := math.MaxInt
	if maxPrim >= 0 {
		remPrims = maxPrim
	}
	for i := 0; i < limitBatches && remPrims > 0; i++ {
		b := src.Batches[i]
		cnt := int(b.Range.Count)
		if cnt > remPrims {
			b.Range.Count = uint32(remPrims)
			cnt = remPrims
		}
		if b.Range.Count == 0 {
			break
		}
		batches = append(batches, b)
		if hasBounds {
			bounds = append(bounds, src.BatchBounds[i])
		}
		remPrims -= cnt
	}
	*batchScratch = batches
	dst.Batches = batches
	if hasBounds {
		*boundsScratch = bounds
		dst.BatchBounds = bounds
	}

	// Scrubbing bypasses EarlyZ so partial draw order reflects exact painter sequence.
	dst.Flags &^= scene.PlanHasOpaqueEarlyZ
	dst.EarlyZBatches = nil
	dst.EarlyZBatchBounds = nil
	dst.EarlyZOrders = nil
	dst.EarlyZTotalPrims = 0

	if src.Flags&scene.PlanHasPasses != 0 && len(src.Passes) > 0 && len(src.PassOps) > 0 {
		keptBatches := uint32(len(batches))
		ops := append((*passOpScratch)[:0], src.PassOps...)
		for i := range ops {
			if ops[i].Kind != scene.OpDrawBatches {
				continue
			}
			ops[i].EarlyZStart = 0
			ops[i].EarlyZCount = 0
			if ops[i].BatchStart >= keptBatches {
				ops[i].BatchCount = 0
			} else if ops[i].BatchStart+ops[i].BatchCount > keptBatches {
				ops[i].BatchCount = keptBatches - ops[i].BatchStart
			}
		}
		*passOpScratch = ops
		dst.PassOps = ops
	}
	return dst
}
