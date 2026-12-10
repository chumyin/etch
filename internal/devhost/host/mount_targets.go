package host

import (
	"math"
	"strings"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func parseCompanionEdge(edge string) driver.CompanionEdge {
	switch strings.ToLower(strings.TrimSpace(edge)) {
	case "left":
		return driver.CompanionLeft
	case "top":
		return driver.CompanionTop
	case "bottom":
		return driver.CompanionBottom
	default:
		return driver.CompanionRight
	}
}

func companionSizeForConfig(cfg ctl.MountConfig) driver.Size {
	w := cfg.Width
	if w <= 0 {
		w = 360
	}
	h := cfg.Height
	if h <= 0 {
		h = 640
	}
	return driver.Size{Width: w, Height: h}
}

func (m *mountManager) applyEffectiveOnMain(eff ctl.MountConfig) {
	if m == nil || m.h == nil {
		return
	}
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()

	if closed || m.closedAtomic.Load() || !eff.Open || eff.Mode == ctl.MountInWindow {
		m.closeExternalWindowOnMain()
		return
	}

	b := m.h.cfg.Backend
	m.h.mu.Lock()
	parentWin := m.h.win
	m.h.mu.Unlock()

	m.mainMu.Lock()
	win := m.devWin
	tr := m.tracker
	m.mainMu.Unlock()

	if eff.Mode == ctl.MountAttachedPanel {
		if parentWin == nil || !driver.SupportsAttachedPanel(b) {
			m.closeExternalWindowOnMain()
			m.fallbackInWindow(eff)
			return
		}
		if win != nil && tr != nil {
			tr.SetEdge(parseCompanionEdge(eff.Edge))
			tr.SetSize(companionSizeForConfig(eff))
			tr.Sync()
			win.ShowInactive()
			return
		}
		m.closeExternalWindowOnMain()
		if err := m.openExternalWindowOnMain(eff, true); err != nil {
			m.fallbackInWindow(eff)
		}
		return
	}

	// ctl.MountDetachedWindow
	if win != nil && tr == nil {
		bnds := win.Bounds()
		if eff.Width > 0 && eff.Height > 0 && (bnds.Width != eff.Width || bnds.Height != eff.Height) {
			bnds.Width = eff.Width
			bnds.Height = eff.Height
			win.SetBounds(bnds)
		}
		win.Show()
		return
	}
	m.closeExternalWindowOnMain()
	if err := m.openExternalWindowOnMain(eff, false); err != nil {
		m.fallbackInWindow(eff)
	}
}

func (m *mountManager) fallbackInWindow(eff ctl.MountConfig) {
	eff.Mode = ctl.MountInWindow
	m.mu.Lock()
	m.cfg = eff
	m.active = eff
	m.mu.Unlock()
	if m.st != nil {
		m.st.Mount.Set(eff)
	}
	if m.h != nil && m.h.overlay != nil {
		m.h.overlay.SetDevToolsOpen(eff.Open)
		m.h.overlay.SetInWindowDrawer(eff.Open, eff)
	}
}

func (m *mountManager) openExternalWindowOnMain(eff ctl.MountConfig, attached bool) error {
	h := m.h
	if h == nil || h.cfg.Backend == nil || m.closedAtomic.Load() {
		return nil
	}
	b := h.cfg.Backend
	h.mu.Lock()
	parentWin := h.win
	h.mu.Unlock()

	w := eff.Width
	if w <= 0 {
		w = 420
	}
	ht := eff.Height
	if ht <= 0 {
		ht = 640
	}
	opts := driver.WindowOptions{
		Title:         "Etch DevTools",
		Width:         w,
		Height:        ht,
		Resizable:     true,
		Movable:       true,
		Closable:      true,
		Focusable:     true,
		Surface:       true,
		Panel:         attached,
		AttachedPanel: attached,
		Parent:        parentWin,
		Minimizable:   !attached,
		Maximizable:   !attached,
		SkipTaskbar:   attached,
		AlwaysOnTop:   attached,
	}
	if !attached {
		opts.Center = true
	}

	gen := m.winGen.Add(1)
	wh := &devToolsWinHandler{m: m, gen: gen}
	win, err := b.NewWindow(&opts, wh)
	if err != nil {
		return err
	}

	surf := win.Surface()
	var scale float32 = 1
	if surf != nil {
		dw, dh, ds := surf.Size()
		if dw > 0 && dh > 0 {
			w = max(int(math.Round(dw)), 1)
			ht = max(int(math.Round(dh)), 1)
		}
		if ds > 0 {
			scale = float32(ds)
		}
	}

	pxW := max(int(math.Round(float64(w)*float64(scale))), 1)
	pxH := max(int(math.Round(float64(ht)*float64(scale))), 1)

	var swR gpu.Renderer
	if surf != nil && surf.Native().MetalLayer == 0 {
		swR = software.NewRenderer(pxW, pxH, scale)
	}

	rtSurf := rt.NewSurface(swR, float32(w), float32(ht), scale)
	devView := ui.NewView(rtSurf, func(c *ui.Ctx) {
		devtools.RenderView(c, m.st)
	}, ui.ViewOptions{SyncL2: true, DisableDevControl: true})

	conn := &content.Conn{
		Surface: surf,
		Host:    surf,
		Post:    h.postMain,
		Ready: func() {
			if m.winGen.Load() != gen {
				return
			}
			if attached {
				win.ShowInactive()
			} else {
				win.Show()
			}
		},
	}

	// Publish pointers BEFORE AttachContent/Show/Tracker so synchronous main-thread
	// AppKit callbacks (e.g. SurfaceEvent inside NewCompanionTracker/ShowInactive)
	// see live devConn/devSW/devWin without ever holding mainMu across OS calls.
	m.mainMu.Lock()
	if m.winGen.Load() != gen || m.closedAtomic.Load() {
		m.mainMu.Unlock()
		if conn.Detach != nil {
			conn.Detach()
		}
		devView.Detach()
		if swR != nil {
			swR.Destroy()
		}
		win.Close()
		return nil
	}
	m.devWin = win
	m.devView = devView
	m.devSW = swR
	m.devConn = conn
	m.tracker = nil
	m.mainMu.Unlock()

	devView.Content().AttachContent(conn)
	devView.RebuildFrame()

	if attached && parentWin != nil {
		tr := driver.NewCompanionTracker(b, parentWin, win, parseCompanionEdge(eff.Edge), companionSizeForConfig(eff), 4)
		m.mainMu.Lock()
		if m.winGen.Load() == gen && m.devWin == win && !m.closedAtomic.Load() {
			m.tracker = tr
		}
		m.mainMu.Unlock()
		if m.winGen.Load() == gen && !m.closedAtomic.Load() {
			win.ShowInactive()
		}
	} else if m.winGen.Load() == gen && !m.closedAtomic.Load() {
		win.Show()
	}
	return nil
}

func (m *mountManager) closeExternalWindowOnMain() {
	if m == nil {
		return
	}
	m.mainMu.Lock()
	m.winGen.Add(1)
	m.tracker = nil
	conn := m.devConn
	m.devConn = nil
	view := m.devView
	m.devView = nil
	sw := m.devSW
	m.devSW = nil
	win := m.devWin
	m.devWin = nil
	m.mainMu.Unlock()

	if conn != nil && conn.Detach != nil {
		conn.Detach()
	}
	if view != nil {
		view.Detach()
	}
	if sw != nil {
		sw.Destroy()
	}
	if win != nil {
		win.Close()
	}
}

func (m *mountManager) OnParentMoved() {
	if m == nil {
		return
	}
	m.mainMu.Lock()
	tr := m.tracker
	m.mainMu.Unlock()
	if tr != nil {
		tr.Sync()
	}
}

func (m *mountManager) OnParentResized() {
	if m == nil {
		return
	}
	m.mainMu.Lock()
	tr := m.tracker
	m.mainMu.Unlock()
	if tr != nil {
		tr.Sync()
	}
}

func (m *mountManager) OnParentClosed() {
	if m == nil {
		return
	}
	m.closeExternalWindowOnMain()
}

type devToolsWinHandler struct {
	m   *mountManager
	gen uint64
}

func (w *devToolsWinHandler) active() bool {
	return w != nil && w.m != nil && w.m.winGen.Load() == w.gen
}

func (w *devToolsWinHandler) ShouldClose() bool { return true }
func (w *devToolsWinHandler) Closed() {
	if !w.active() {
		return
	}
	w.m.mu.Lock()
	cfg := w.m.cfg
	cfg.Open = false
	w.m.cfg = cfg
	w.m.active = cfg
	w.m.mu.Unlock()
	w.m.closeExternalWindowOnMain()
	if w.m.st != nil {
		w.m.st.Mount.Set(cfg)
	}
	if w.m.h != nil && w.m.h.overlay != nil {
		w.m.h.overlay.SetDevToolsOpen(false)
		w.m.h.overlay.SetInWindowDrawer(false, cfg)
	}
}
func (w *devToolsWinHandler) Focused()            {}
func (w *devToolsWinHandler) Blurred()            {}
func (w *devToolsWinHandler) MenuItemClicked(int) {}
func (w *devToolsWinHandler) Resized()            {}
func (w *devToolsWinHandler) Moved()             {}
func (w *devToolsWinHandler) Minimized()         {}
func (w *devToolsWinHandler) Restored()          {}
func (w *devToolsWinHandler) Maximized()         {}
func (w *devToolsWinHandler) Unmaximized()       {}
func (w *devToolsWinHandler) EnteredFullScreen() {}
func (w *devToolsWinHandler) LeftFullScreen()    {}
func (w *devToolsWinHandler) TitleBarChanged()   {}

func (w *devToolsWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if !w.active() {
		return driver.OutcomeIgnored
	}
	w.m.mainMu.Lock()
	if !w.active() || w.m.devConn == nil || w.m.devConn.Event == nil {
		w.m.mainMu.Unlock()
		return driver.OutcomeIgnored
	}
	conn := w.m.devConn
	sw := w.m.devSW
	win := w.m.devWin
	w.m.mainMu.Unlock()

	if ev.Kind == driver.SurfaceResize && sw != nil && ev.Width > 0 && ev.Height > 0 && win != nil {
		scale := float32(1)
		if surf := win.Surface(); surf != nil {
			_, _, ds := surf.Size()
			if ds > 0 {
				scale = float32(ds)
			}
		}
		_ = sw.Resize(max(int(math.Round(ev.Width*float64(scale))), 1), max(int(math.Round(ev.Height*float64(scale))), 1), scale)
	}
	out := conn.Event(ev)
	if ev.Kind == driver.SurfaceFrame && sw != nil && win != nil {
		if surf := win.Surface(); surf != nil {
			if rr, ok := sw.(gpu.ReadbackRenderer); ok {
				if dw, dh, ds := surf.Size(); dw > 0 && dh > 0 {
					pxW := max(int(math.Round(dw*ds)), 1)
					pxH := max(int(math.Round(dh*ds)), 1)
					need := pxW * pxH * 4
					w.m.mainMu.Lock()
					if w.active() && w.m.devSW == sw {
						if cap(w.m.devPix) < need {
							w.m.devPix = make([]byte, need)
						}
						w.m.devPix = w.m.devPix[:need]
						if st, rw, rh, ok := rr.Readback(w.m.devPix); ok {
							surf.PresentPixels(w.m.devPix, st, rw, rh)
						}
					}
					w.m.mainMu.Unlock()
				}
			}
		}
	}
	return out
}
