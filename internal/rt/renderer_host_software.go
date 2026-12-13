package rt

import (
	"math"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
)

// softwareHostRenderer adapts the CPU Reference Oracle software.Renderer to a
// live driver.RenderHost by swizzling premultiplied RGBA8 into BGRA8 and
// presenting via host.PresentPixels. Used as a guaranteed fallback whenever no
// hardware GPU backend can initialize on the host machine.
type softwareHostRenderer struct {
	*software.Renderer
	host      driver.RenderHost
	bgra      []byte
	w, h      int
	firstSent bool
}

var (
	_ gpu.Renderer        = (*softwareHostRenderer)(nil)
	_ gpu.SessionResetter = (*softwareHostRenderer)(nil)
)

func newSoftwareHostRenderer(host driver.RenderHost) *softwareHostRenderer {
	w, h, scale := host.Size()
	if scale <= 0 {
		scale = 1
	}
	pw := max(int(math.Round(w*scale)), 1)
	ph := max(int(math.Round(h*scale)), 1)
	return &softwareHostRenderer{
		Renderer: software.NewRenderer(pw, ph, float32(scale)),
		host:     host,
		w:        pw,
		h:        ph,
	}
}

func (r *softwareHostRenderer) Resize(width, height int, scale float32) error {
	width, height = max(width, 0), max(height, 0)
	if err := r.Renderer.Resize(width, height, scale); err != nil {
		return err
	}
	r.w, r.h = width, height
	return nil
}

func (r *softwareHostRenderer) Present() error {
	if r == nil || r.host == nil || r.w <= 0 || r.h <= 0 {
		return nil
	}
	src := r.Renderer.Pixels()
	n := r.w * r.h * 4
	if len(src) < n {
		return nil
	}
	if cap(r.bgra) < n {
		r.bgra = make([]byte, n)
	} else {
		r.bgra = r.bgra[:n]
	}
	for i := 0; i < n; i += 4 {
		r.bgra[i+0] = src[i+2]
		r.bgra[i+1] = src[i+1]
		r.bgra[i+2] = src[i+0]
		r.bgra[i+3] = src[i+3]
	}
	r.host.PresentPixels(r.bgra, r.w*4, r.w, r.h)
	if !r.firstSent {
		r.firstSent = true
		r.host.FirstFrame()
	}
	return nil
}

func (r *softwareHostRenderer) ResetSession() {
	if r == nil {
		return
	}
	r.firstSent = false
	r.Renderer.ResetSession()
}

func (r *softwareHostRenderer) Destroy() {
	if r == nil {
		return
	}
	r.bgra = nil
	r.w, r.h = 0, 0
	r.Renderer.Destroy()
}
