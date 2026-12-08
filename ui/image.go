package ui

import (
	"context"
	"image"
	"image/draw"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/sys/input"
)

// ImageFit controls how an image fits within its layout bounds.
type ImageFit uint8

const (
	// ImageFitContain scales uniformly to fit inside bounds while preserving aspect ratio.
	ImageFitContain ImageFit = iota
	// ImageFitCover scales uniformly to cover bounds completely, cropping overflow via UV.
	ImageFitCover
	// ImageFitFill stretches both axes to match bounds.
	ImageFitFill
	// ImageFitNone draws at intrinsic pixel dimensions centered inside bounds.
	ImageFitNone
	// ImageFitScaleDown behaves like ImageFitContain when larger than bounds and ImageFitNone otherwise.
	ImageFitScaleDown
)

// ImageOpts configures an Image node.
type ImageOpts struct {
	Fit    ImageFit
	Tint   Color
	Radius float32
	Alt    string
	Width  float32
	Height float32
}

// AsyncImageOpts configures an AsyncImage loader node.
type AsyncImageOpts struct {
	Fit         ImageFit
	Tint        Color
	Radius      float32
	Alt         string
	Width       float32
	Height      float32
	Placeholder func(*Ctx) Handle
	Error       func(*Ctx, error) Handle
}

// Image renders a retained gpu.ImageHandle inside a declarative UI node with
// aspect-ratio fitting, corner radius, tint, and optional accessibility label.
func Image(c *Ctx, img gpu.ImageHandle, opts ...ImageOpts) Handle {
	var o ImageOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	tint := paint.White
	if o.Tint != (Color{}) {
		tint = o.Tint.Paint()
	}
	var srcW, srcH float64
	if c != nil && c.v != nil && c.v.surf != nil && c.v.surf.Runtime() != nil && c.v.surf.Runtime().Images != nil && img.ID != 0 {
		if entry, ok := c.v.surf.Runtime().Images.Get(img.ID, 0); ok && entry.Generation == img.Generation {
			srcW = float64(entry.Width)
			srcH = float64(entry.Height)
		}
	}
	h := Box(c)
	if o.Width > 0 {
		h = h.W(Px(o.Width))
	} else if srcW > 0 {
		h = h.W(Px(float32(srcW)))
	}
	if o.Height > 0 {
		h = h.H(Px(o.Height))
	} else if srcH > 0 {
		h = h.H(Px(float32(srcH)))
	}
	radii := [4]float32{o.Radius, o.Radius, o.Radius, o.Radius}
	if o.Radius > 0 {
		h = h.Radius(o.Radius)
	}
	if o.Alt != "" {
		h = h.Access(Access{
			Role:  input.RoleImage,
			Label: o.Alt,
		})
	}
	v := (*View)(nil)
	if c != nil {
		v = c.v
	}
	nodeID := h.id
	h = h.Draw(func(p *paint.Painter, bounds geom.RectF) {
		if img.ID == 0 || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		r := radii
		if v != nil && nodeID != 0 && int(nodeID) < v.nodes.len() && v.nodes.at(int(nodeID)).isAlive() {
			r = v.nodeRadii(v.nodes.at(int(nodeID)))
		}
		dst, uv := computeImageFitRects(bounds, srcW, srcH, o.Fit)
		p.Image(dst, r, img, uv, tint)
	})
	return h
}

func computeImageFitRects(bounds geom.RectF, srcW, srcH float64, fit ImageFit) (dst geom.RectF, uv geom.RectF) {
	uv = geom.RectF{X: 0, Y: 0, W: 1, H: 1}
	if bounds.W <= 0 || bounds.H <= 0 || srcW <= 0 || srcH <= 0 || fit == ImageFitFill {
		return bounds, uv
	}
	effFit := fit
	if effFit == ImageFitScaleDown {
		if srcW <= bounds.W && srcH <= bounds.H {
			effFit = ImageFitNone
		} else {
			effFit = ImageFitContain
		}
	}
	switch effFit {
	case ImageFitContain:
		scale := bounds.W / srcW
		if sy := bounds.H / srcH; sy < scale {
			scale = sy
		}
		w := srcW * scale
		h := srcH * scale
		return geom.RectF{
			X: bounds.X + (bounds.W-w)*0.5,
			Y: bounds.Y + (bounds.H-h)*0.5,
			W: w,
			H: h,
		}, uv
	case ImageFitCover:
		scale := bounds.W / srcW
		if sy := bounds.H / srcH; sy > scale {
			scale = sy
		}
		visW := bounds.W / (srcW * scale)
		visH := bounds.H / (srcH * scale)
		return bounds, geom.RectF{
			X: (1 - visW) * 0.5,
			Y: (1 - visH) * 0.5,
			W: visW,
			H: visH,
		}
	case ImageFitNone:
		w := srcW
		h := srcH
		if w > bounds.W {
			visW := bounds.W / w
			uv.X = (1 - visW) * 0.5
			uv.W = visW
			w = bounds.W
		}
		if h > bounds.H {
			visH := bounds.H / h
			uv.Y = (1 - visH) * 0.5
			uv.H = visH
			h = bounds.H
		}
		return geom.RectF{
			X: bounds.X + (bounds.W-w)*0.5,
			Y: bounds.Y + (bounds.H-h)*0.5,
			W: w,
			H: h,
		}, uv
	default:
		return bounds, uv
	}
}

type asyncImageResult struct {
	key    string
	img    gpu.ImageHandle
	err    error
	loaded bool
}

type asyncImageSlot struct {
	mu    sync.Mutex
	cache *gpu.ImageCache
	key   string
	img   gpu.ImageHandle
}

func (s *asyncImageSlot) release() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cache := s.cache
	img := s.img
	s.img = gpu.ImageHandle{}
	s.mu.Unlock()
	if cache != nil && img.ID != 0 {
		cache.UnpinAndRemove(img)
	}
}

func (s *asyncImageSlot) setLoaded(cache *gpu.ImageCache, next gpu.ImageHandle) {
	if s == nil {
		return
	}
	s.mu.Lock()
	oldCache := s.cache
	oldImg := s.img
	s.cache = cache
	s.img = next
	s.mu.Unlock()
	if oldCache != nil && oldImg.ID != 0 && oldImg != next {
		oldCache.UnpinAndRemove(oldImg)
	}
}

func (s *asyncImageSlot) Dispose() {
	s.release()
}

// AsyncImage decodes an image asynchronously keyed by key, uploads premultiplied RGBA8
// pixels to the Runtime ImageCache (pinned while mounted), and deterministically
// unpins/removes old or unmounted handles on key change or scope unmount.
func AsyncImage(c *Ctx, key string, load func(context.Context) (image.Image, error), opts ...AsyncImageOpts) Handle {
	var o AsyncImageOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	resSt := Use(c, func() *State[asyncImageResult] { return NewState(asyncImageResult{}) })
	slot := Use(c, func() *asyncImageSlot { return &asyncImageSlot{} })
	var cache *gpu.ImageCache
	if c != nil && c.v != nil && c.v.surf != nil && c.v.surf.Runtime() != nil {
		cache = c.v.surf.Runtime().Images
	}
	slot.mu.Lock()
	slot.cache = cache
	changed := slot.key != key
	if changed {
		slot.key = key
	}
	slot.mu.Unlock()
	if changed {
		slot.release()
		resSt.Set(asyncImageResult{key: key})
	}
	Task(c, key, func(ctx context.Context) {
		if load == nil || cache == nil {
			return
		}
		decoded, err := load(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			resSt.Set(asyncImageResult{key: key, err: err, loaded: true})
			return
		}
		if decoded == nil {
			resSt.Set(asyncImageResult{key: key, loaded: true})
			return
		}
		w, h, pix := imageToPremulRGBA(decoded)
		if w <= 0 || h <= 0 || len(pix) == 0 || ctx.Err() != nil {
			resSt.Set(asyncImageResult{key: key, loaded: true})
			return
		}
		imgH, ok := cache.AllocPinned(w, h, w*4, gpu.FormatRGBA8Premul, pix)
		if !ok {
			resSt.Set(asyncImageResult{key: key, loaded: true})
			return
		}
		if ctx.Err() != nil {
			cache.UnpinAndRemove(imgH)
			return
		}
		slot.setLoaded(cache, imgH)
		resSt.Set(asyncImageResult{key: key, img: imgH, loaded: true})
	})

	cur := resSt.Get(c)
	if cur.key != key || !cur.loaded {
		if o.Placeholder != nil {
			return o.Placeholder(c)
		}
		ph := Box(c)
		if o.Width > 0 {
			ph = ph.W(Px(o.Width))
		}
		if o.Height > 0 {
			ph = ph.H(Px(o.Height))
		}
		return ph
	}
	if cur.err != nil {
		if o.Error != nil {
			return o.Error(c, cur.err)
		}
		eh := Box(c)
		if o.Width > 0 {
			eh = eh.W(Px(o.Width))
		}
		if o.Height > 0 {
			eh = eh.H(Px(o.Height))
		}
		return eh
	}
	return Image(c, cur.img, ImageOpts{
		Fit:    o.Fit,
		Tint:   o.Tint,
		Radius: o.Radius,
		Alt:    o.Alt,
		Width:  o.Width,
		Height: o.Height,
	})
}

func imageToPremulRGBA(src image.Image) (w, h int, pix []byte) {
	b := src.Bounds()
	w, h = b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 0, 0, nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	// draw.Draw converts any source image into premultiplied *image.RGBA pixels.
	return w, h, dst.Pix
}
