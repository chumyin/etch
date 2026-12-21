//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"errors"
	"image"
	"math"

	"ekesti.dev/wlx/proto/core"
	"ekesti.dev/wlx/proto/wp"
	wlxdg "ekesti.dev/wlx/proto/xdg"
	wlshm "ekesti.dev/wlx/shm"
	wlsurf "ekesti.dev/wlx/surface"

	"ekesti.dev/etch/internal/os/driver"
)

const (
	chromeMaxScale     = 3.0
	chromeShmRingSlots = 4
)

// pendingShmFrame holds the latest software-rendered frame when every slot in
// a wlx/shm.Ring is awaiting wl_buffer.release so bursts never lose their final update.
type pendingShmFrame struct {
	pix       []byte
	width     int
	height    int
	opaque    bool
	fullDirty bool
	damage    []image.Rectangle
	logW      int32
	logH      int32
	scale     float64
}

func (p *pendingShmFrame) store(pix []byte, stride, width, height int, opaque bool, damage []image.Rectangle, logW, logH int32, scale float64) *pendingShmFrame {
	rowBytes := width * 4
	need := rowBytes * height
	if p == nil {
		p = &pendingShmFrame{}
	}
	if cap(p.pix) < need {
		p.pix = make([]byte, need)
	} else {
		p.pix = p.pix[:need]
	}
	if stride == rowBytes {
		copy(p.pix, pix[:need])
	} else {
		for y := range height {
			copy(p.pix[y*rowBytes:(y+1)*rowBytes], pix[y*stride:y*stride+rowBytes])
		}
	}
	p.fullDirty = len(damage) == 0
	if p.fullDirty {
		p.damage = nil
	} else {
		p.damage = append(p.damage[:0], damage...)
	}
	p.width = width
	p.height = height
	p.opaque = opaque
	p.logW = logW
	p.logH = logH
	p.scale = scale
	return p
}

// chromeSurface handles pointer/keyboard input on lightweight wl_shm surfaces
// used by popup menus, modal message boxes, hidden-titlebar controls, and fallback CSD.
type chromeSurface interface {
	onPointerMove(x, y float64)
	onPointerLeave()
	onPointerButton(btn int, pressed bool, x, y float64, serial uint32)
	onKey(key driver.Key, pressed bool)
}

// chromeLayer owns the Wayland surface, optional wp_viewport, optional wl_subsurface
// or xdg_surface, reusable software canvas, and wl_shm swapchain shared by every chrome surface.
type chromeLayer struct {
	b          *Backend
	surface    core.Surface
	viewport   wp.Viewport
	subsurface core.Subsurface
	xdgSurf    wlxdg.Surface
	configured bool
	shm        *wlshm.Ring
	pending    *pendingShmFrame
	canvas     *bgraCanvas
}

func (l *chromeLayer) initSurface(b *Backend, cs chromeSurface) bool {
	if b.wl.Compositor.IsZero() || b.wl.Shm.IsZero() {
		return false
	}
	surf, err := b.wl.Compositor.CreateSurface()
	if err != nil {
		return false
	}
	var vp wp.Viewport
	if !b.wl.Viewporter.IsZero() {
		vp, _ = b.wl.Viewporter.GetViewport(surf)
	}
	l.b = b
	l.surface = surf
	l.viewport = vp
	l.shm = wlshm.NewRing(b.wl.Shm, chromeShmRingSlots)
	l.shm.SetOnRelease(l.flushPending)
	b.chromeSurfaces[surf.ID()] = cs
	return true
}

func (l *chromeLayer) initSubsurface(b *Backend, parentSurf core.Surface, cs chromeSurface) bool {
	if b.wl.Subcompositor.IsZero() || parentSurf.IsZero() || !l.initSurface(b, cs) {
		return false
	}
	sub, err := b.wl.Subcompositor.GetSubsurface(l.surface, parentSurf)
	if err != nil {
		l.destroy(cs)
		return false
	}
	_ = sub.SetDesync()
	l.subsurface = sub
	return true
}

func (l *chromeLayer) initXdgSurface(b *Backend, cs chromeSurface, onConfigure func()) error {
	if b.wl.XdgWmBase.IsZero() || !l.initSurface(b, cs) {
		return errWayland("chrome surface failed")
	}
	xdgSurf, err := b.wl.XdgWmBase.GetXdgSurface(l.surface)
	if err != nil {
		l.destroy(cs)
		return err
	}
	l.xdgSurf = xdgSurf
	l.xdgSurf.SetListener(wlxdg.SurfaceListener{
		Configure: func(serial uint32) {
			_ = l.xdgSurf.AckConfigure(serial)
			l.configured = true
			onConfigure()
		},
	})
	return nil
}

func (l *chromeLayer) canRender() bool {
	return !l.surface.IsZero() && (l.xdgSurf.IsZero() || l.configured)
}

func (l *chromeLayer) effectiveScale(s float64) float64 {
	s = max(1.0, min(s, chromeMaxScale))
	if !l.viewport.IsZero() {
		return s
	}
	if l.surface.IsZero() || l.surface.Version() < 3 {
		return 1.0
	}
	return float64(max(int32(math.Round(s)), 1))
}

// acquireCanvas returns a reusable bgraCanvas sized for (w, h, scale).
// When clearBuf is true, existing pixels are zeroed for transparent-background surfaces.
func (l *chromeLayer) acquireCanvas(w, h int, scale float64, clearBuf bool) *bgraCanvas {
	scale = l.effectiveScale(scale)
	if l.canvas == nil {
		l.canvas = newBGRACanvasScaled(w, h, scale)
		return l.canvas
	}
	l.canvas.reset(w, h, scale, clearBuf)
	return l.canvas
}

func (l *chromeLayer) setPosition(x, y int) {
	if l.subsurface.IsZero() || l.b == nil {
		return
	}
	_ = l.subsurface.SetPosition(int32(x), int32(y))
}

func (l *chromeLayer) commit() {
	if l.surface.IsZero() || l.b == nil {
		return
	}
	_ = l.surface.Commit()
	l.b.flush()
}

func (l *chromeLayer) submit(pix []byte, width, height int, opaque bool, logW, logH int32, scale float64) error {
	// Map exact fractional physical pixels to logical DIP size so the compositor
	// displays 1:1 pixels without resampling blur.
	wlsurf.ApplyViewport(l.surface, l.viewport, logW, logH, scale)
	if err := l.shm.Present(l.surface, pix, width*4, width, height, opaque, nil); err != nil {
		return err
	}
	l.pending = nil
	l.b.flush()
	return nil
}

func (l *chromeLayer) present(c *bgraCanvas, opaque bool) {
	if l.surface.IsZero() || l.b == nil || l.shm == nil {
		return
	}
	err := l.submit(c.pix, c.pw, c.ph, opaque, int32(c.w), int32(c.h), c.scale)
	if errors.Is(err, wlshm.ErrBusy) {
		l.pending = l.pending.store(c.pix, c.pw*4, c.pw, c.ph, opaque, nil, int32(c.w), int32(c.h), c.scale)
	}
}

func (l *chromeLayer) flushPending() {
	if l.pending == nil || l.surface.IsZero() || l.b == nil || l.shm == nil {
		return
	}
	p := l.pending
	_ = l.submit(p.pix, p.width, p.height, p.opaque, p.logW, p.logH, p.scale)
}

func (l *chromeLayer) unmap() {
	l.pending = nil
	if l.surface.IsZero() || l.b == nil {
		return
	}
	l.b.unmapSurface(l.surface)
}

func (l *chromeLayer) destroy(cs chromeSurface) {
	l.pending = nil
	l.canvas = nil
	l.configured = false
	if l.b == nil {
		return
	}
	b := l.b
	l.b = nil
	if !l.surface.IsZero() {
		delete(b.chromeSurfaces, l.surface.ID())
	}
	if b.chromePointer == cs {
		b.chromePointer = nil
	}
	if b.chromeKeyboard == cs {
		b.chromeKeyboard = nil
	}
	if cs != nil && b.chromeTouchSurf == cs {
		b.hasChromeTouch = false
		b.chromeTouchSlot = 0
		b.chromeTouchSurf = nil
		b.chromeTouchX = 0
		b.chromeTouchY = 0
	}
	if l.shm != nil {
		l.shm.Close()
		l.shm = nil
	}
	if !l.xdgSurf.IsZero() {
		_ = l.xdgSurf.Destroy()
		l.xdgSurf = wlxdg.Surface{}
	}
	if !l.subsurface.IsZero() {
		_ = l.subsurface.Destroy()
		l.subsurface = core.Subsurface{}
	}
	if !l.viewport.IsZero() {
		_ = l.viewport.Destroy()
		l.viewport = wp.Viewport{}
	}
	if !l.surface.IsZero() {
		_ = l.surface.Destroy()
		l.surface = core.Surface{}
	}
	b.flush()
}

func chromeScaleFor(b *Backend, parent *window) float64 {
	s := 1.0
	if parent != nil && parent.scale > 0 {
		s = parent.scale
	} else if b.outputs != nil {
		s = float64(b.outputs.MaxScale(nil))
	}
	if b.wl.Viewporter.IsZero() {
		if b.wl.Compositor.IsZero() || b.wl.Compositor.Version() < 3 {
			return 1.0
		}
		s = math.Round(s)
	}
	return max(1.0, min(s, chromeMaxScale))
}

func (b *Backend) runChromeLoop(done *bool) {
	for !*done && !b.loop.Quitting() && b.loopErr == nil {
		if err := b.stepLoop(); err != nil {
			break
		}
	}
}

// wrapIndex steps cur by delta within [0, n), starting at 0 (delta > 0) or n-1
// (delta <= 0) when cur is out of range.
func wrapIndex(cur, n, delta int) int {
	if cur < 0 || cur >= n {
		if delta > 0 {
			return 0
		}
		return n - 1
	}
	return ((cur+delta)%n + n) % n
}
