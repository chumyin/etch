//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"errors"
	"image"
	"math"
	"strings"

	"github.com/ekesti/wlx/proto/core"
	"github.com/ekesti/wlx/proto/wp"
	wlshm "github.com/ekesti/wlx/shm"
	wlsurf "github.com/ekesti/wlx/surface"

	"github.com/ekesti/etch/internal/os/driver"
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
	sameSize := p.width == width && p.height == height && len(p.pix) == need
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
	if !sameSize || len(damage) == 0 || p.fullDirty {
		p.fullDirty = true
		p.damage = nil
	} else {
		p.damage = append(p.damage, damage...)
	}
	p.width = width
	p.height = height
	p.opaque = opaque
	p.logW = logW
	p.logH = logH
	p.scale = scale
	return p
}

const chromeMaxScale = 3.0

// chromeSurface handles pointer/keyboard input on lightweight wl_shm surfaces
// used by popup menus, modal message boxes, hidden-titlebar controls, and fallback CSD.
type chromeSurface interface {
	onPointerMove(x, y float64)
	onPointerLeave()
	onPointerButton(btn int, pressed bool, x, y float64)
	onKey(key driver.Key, pressed bool)
}

// chromeLayer owns the Wayland surface, optional wp_viewport, optional wl_subsurface,
// and wl_shm swapchain shared by every software-rendered chrome surface.
type chromeLayer struct {
	b          *Backend
	surface    core.Surface
	viewport   wp.Viewport
	subsurface core.Subsurface
	shm        *wlshm.Ring
	pending    *pendingShmFrame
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
	l.shm = wlshm.NewRing(b.wl.Shm, 4)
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

func (l *chromeLayer) setPosition(x, y int) {
	if l.subsurface.IsZero() || l.b == nil {
		return
	}
	_ = l.subsurface.SetPosition(int32(x), int32(y))
}

func (l *chromeLayer) present(c *bgraCanvas, opaque bool) {
	if l.surface.IsZero() || l.b == nil || l.shm == nil {
		return
	}
	// Map exact fractional physical pixels (c.pw x c.ph) to logical DIP size
	// (c.w x c.h) so the compositor displays 1:1 pixels without resampling blur.
	wlsurf.ApplyViewport(l.surface, l.viewport, int32(c.w), int32(c.h), c.scale)
	err := l.shm.Present(l.surface, c.pix, c.pw*4, c.pw, c.ph, opaque, nil)
	if errors.Is(err, wlshm.ErrBusy) {
		l.pending = l.pending.store(c.pix, c.pw*4, c.pw, c.ph, opaque, nil, int32(c.w), int32(c.h), c.scale)
		return
	}
	l.pending = nil
	l.b.flush()
}

func (l *chromeLayer) flushPending() {
	if l.pending == nil || l.surface.IsZero() || l.b == nil || l.shm == nil {
		return
	}
	p := l.pending
	wlsurf.ApplyViewport(l.surface, l.viewport, p.logW, p.logH, p.scale)
	if err := l.shm.Present(l.surface, p.pix, p.width*4, p.width, p.height, p.opaque, nil); err == nil {
		l.pending = nil
		l.b.flush()
	}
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
	if l.b == nil {
		return
	}
	b := l.b
	if !l.surface.IsZero() {
		delete(b.chromeSurfaces, l.surface.ID())
	}
	if b.chromePointer == cs {
		b.chromePointer = nil
	}
	if b.chromeKeyboard == cs {
		b.chromeKeyboard = nil
	}
	if l.shm != nil {
		l.shm.Close()
		l.shm = nil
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
		s = math.Ceil(s)
	}
	return math.Max(1.0, math.Min(s, chromeMaxScale))
}

func (b *Backend) runChromeLoop(done *bool) {
	for !*done && !b.loop.Quitting() && b.loopErr == nil {
		if err := b.stepLoop(); err != nil {
			break
		}
	}
}

// parseButtonTokens splits a comma-separated GNOME button-layout segment.
// When filterControls is true, only minimize/maximize/close tokens are kept.
func parseButtonTokens(spec string, filterControls bool) []string {
	if spec == "" {
		return nil
	}
	var out []string
	for _, raw := range strings.Split(spec, ",") {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			continue
		}
		if filterControls && tok != winBtnMinimize && tok != winBtnMaximize && tok != winBtnClose {
			continue
		}
		out = append(out, tok)
	}
	return out
}
