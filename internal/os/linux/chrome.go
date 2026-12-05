//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"math"
	"strings"

	"github.com/ekesti/etch/internal/os/driver"
)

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
	surface    uintptr
	viewport   uintptr
	subsurface uintptr
	shm        *shmSwapchain
}

func (l *chromeLayer) initSurface(b *Backend, cs chromeSurface) bool {
	wl := b.wl
	surf := wl.create(b.compositor, wlCompositorCreateSurface, wl.ifaceSurface)
	if surf == 0 {
		return false
	}
	var vp uintptr
	if b.viewporter != 0 {
		vp = wl.create(b.viewporter, wpViewporterGetViewport, wl.ifaceViewport, uint64(surf))
	}
	l.b = b
	l.surface = surf
	l.viewport = vp
	l.shm = newShmSwapchain()
	b.chromeSurfaces[surf] = cs
	return true
}

func (l *chromeLayer) initSubsurface(b *Backend, parentSurf uintptr, cs chromeSurface) bool {
	if b.subcompositor == 0 || b.shm == 0 || parentSurf == 0 {
		return false
	}
	wl := b.wl
	surf := wl.create(b.compositor, wlCompositorCreateSurface, wl.ifaceSurface)
	if surf == 0 {
		return false
	}
	sub := wl.create(b.subcompositor, wlSubcompositorGetSubsurface, wl.ifaceSubsurface, uint64(surf), uint64(parentSurf))
	if sub == 0 {
		wl.marshalDestroy(surf, wlOpDestroy)
		return false
	}
	wl.call(sub, wlSubsurfaceSetDesync)
	var vp uintptr
	if b.viewporter != 0 {
		vp = wl.create(b.viewporter, wpViewporterGetViewport, wl.ifaceViewport, uint64(surf))
	}
	l.b = b
	l.surface = surf
	l.viewport = vp
	l.subsurface = sub
	l.shm = newShmSwapchain()
	b.chromeSurfaces[surf] = cs
	return true
}

func (l *chromeLayer) setPosition(x, y int) {
	if l.subsurface == 0 || l.b == nil {
		return
	}
	l.b.wl.call(l.subsurface, wlSubsurfaceSetPosition, int32Arg(int32(x)), int32Arg(int32(y)))
}

func (l *chromeLayer) present(c *bgraCanvas, opaque bool) {
	if l.surface == 0 || l.b == nil || l.shm == nil {
		return
	}
	wl := l.b.wl
	if l.viewport != 0 {
		// Map exact fractional physical pixels (c.pw x c.ph) to logical DIP size
		// (c.w x c.h) so the compositor displays 1:1 pixels without resampling blur.
		wl.call(l.viewport, wpViewportSetDestination, int32Arg(int32(c.w)), int32Arg(int32(c.h)))
	} else if wl.proxyGetVersion(l.surface) >= 3 {
		sc := max(int32(math.Round(c.scale)), 1)
		wl.call(l.surface, wlSurfaceSetBufferScale, int32Arg(sc))
	}
	l.shm.present(wl, l.b.shm, l.surface, c.pix, c.pw*4, c.pw, c.ph, opaque, nil)
	wl.displayFlush(l.b.display)
}

func (l *chromeLayer) unmap() {
	if l.surface == 0 || l.b == nil {
		return
	}
	l.b.wl.unmap(l.b.display, l.surface)
}

func (l *chromeLayer) destroy(cs chromeSurface, extraProxies ...uintptr) {
	if l.b == nil {
		return
	}
	b := l.b
	delete(b.chromeSurfaces, l.surface)
	if b.chromePointer == cs {
		b.chromePointer = nil
	}
	if b.chromeKeyboard == cs {
		b.chromeKeyboard = nil
	}
	if l.shm != nil {
		l.shm.destroy(b.wl)
		l.shm = nil
	}
	for _, p := range extraProxies {
		if p != 0 {
			b.wl.marshalDestroy(p, wlOpDestroy)
		}
	}
	if l.subsurface != 0 {
		b.wl.marshalDestroy(l.subsurface, wlOpDestroy)
		l.subsurface = 0
	}
	if l.viewport != 0 {
		b.wl.marshalDestroy(l.viewport, wlOpDestroy)
		l.viewport = 0
	}
	if l.surface != 0 {
		b.wl.marshalDestroy(l.surface, wlOpDestroy)
		l.surface = 0
	}
	b.wl.displayFlush(b.display)
}

func chromeScaleFor(b *Backend, parent *window) float64 {
	s := 1.0
	if parent != nil && parent.scale > 0 {
		s = parent.scale
	} else {
		for _, out := range b.outputs {
			if float64(out.scale) > s {
				s = float64(out.scale)
			}
		}
	}
	if b.viewporter == 0 {
		s = math.Ceil(s)
	}
	return math.Max(1.0, math.Min(s, chromeMaxScale))
}

func (b *Backend) runChromeLoop(done *bool) {
	for !*done && !b.loop.quit.Load() && b.loopErr == nil {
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
