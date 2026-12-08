package software

import (
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

// Renderer is the deterministic CPU golden reference backend implementing
// gpu.Renderer and gpu.ReadbackRenderer. Its framebuffer is canonical
// premultiplied RGBA8, converted to BGRA8 only inside damaged regions for
// platform.RenderHost / platform.DamageHost presentation.
type renderTarget struct {
	buf     []byte
	width   int
	height  int
	stride  int
	originX int
	originY int
}

func (t *renderTarget) rect() image.Rectangle {
	return image.Rect(t.originX, t.originY, t.originX+t.width, t.originY+t.height)
}

func (t *renderTarget) rowAt(py int) []byte {
	off := (py - t.originY) * t.stride
	return t.buf[off : off+t.stride]
}

type transientRT struct {
	target  renderTarget
	backing []byte
	inUse   bool
}

type Renderer struct {
	width  int
	height int
	scale  float32

	buf              []byte // premultiplied RGBA8 (width * height * 4)
	target            renderTarget
	blurSrc           []byte                           // packed RGBA8 snapshot for backdrop blur
	customBackdropBuf []byte                           // packed RGBA8 snapshot for ReadsBackdrop custom shaders
	blurMips          [gpu.MaxProgressiveLevels][]byte // pooled Dual-Kawase blur pyramid buffers
	blurProgTmp      []byte                           // pooled scratch for progressive mip tent filter
	blurFullTmp      []byte                           // pooled scratch for full-res element blur upsample
	rtPool           []transientRT
	exportRTs        map[uint16]*transientRT
	passRTIdx        []int
	passExportIDs    []uint16
	passDirtyScratch [1]image.Rectangle
	shadowCovScratch []float32 // reusable 1D coverage cache for axis-aligned shadow bands

	damageScratch [32]image.Rectangle
	dirtyRects    []image.Rectangle
	damageUnion   image.Rectangle

}

// NewRenderer creates an offscreen CPU software Renderer sized to width x height physical pixels.
func NewRenderer(width, height int, scale float32) *Renderer {
	r := &Renderer{}
	r.Resize(width, height, scale)
	return r
}


// Resize resizes the internal RGBA8 framebuffer when dimensions change.
func (r *Renderer) Resize(width, height int, scale float32) error {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	if scale <= 0 {
		scale = 1
	}
	scaleChanged := scale != r.scale
	r.scale = scale
	if width == r.width && height == r.height && !scaleChanged {
		return nil
	}
	r.width = width
	r.height = height
	r.hasRendered = false
	r.dirtyRects = r.dirtyRects[:0]
	r.damageUnion = image.Rectangle{}
	size := width * height * 4
	if size == 0 {
		r.buf = nil
		return nil
	}
	if cap(r.buf) >= size && cap(r.buf) <= size*2 {
		r.buf = r.buf[:size]
		clear(r.buf)
	} else {
		r.buf = make([]byte, size)
	}
	return nil
}

func (r *Renderer) releaseBlurAndPassScratch() {
	r.blurSrc = nil
	r.blurMips = [gpu.MaxProgressiveLevels][]byte{}
	r.blurProgTmp = nil
	r.blurFullTmp = nil
	r.shadowCovScratch = nil
	r.rtPool = nil
	r.passRTIdx = nil
	r.passExportIDs = nil
	clear(r.exportRTs)
}


// Destroy releases internal framebuffers.
func (r *Renderer) Destroy() {
	r.buf = nil
	r.target = renderTarget{}
	r.releaseBlurAndPassScratch()
	r.dirtyRects = nil
	r.width = 0
	r.height = 0
}



func rectSliceUnion(rects []image.Rectangle) image.Rectangle {
	var u image.Rectangle
	for _, r := range rects {
		if u.Empty() {
			u = r
		} else {
			u = u.Union(r)
		}
	}
	return u
}

