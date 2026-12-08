package ui

import (
	"context"
	"image"
	"image/draw"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/sys/input"
)

type ImageFit uint8

const (
	ImageFitContain ImageFit = iota
	ImageFitCover
	ImageFitFill
	ImageFitNone
	ImageFitScaleDown
)

type ImageOpts struct {
	Fit                   ImageFit
	Tint                  Color
	Radius, Width, Height float32
	Alt                   string
}

type TextureOpts struct {
	Fit                   ImageFit
	Tint                  Color
	Radius, Width, Height float32
	FilterNearest         bool
	Alt                   string
}

type AsyncImageOpts struct {
	Fit                   ImageFit
	Tint                  Color
	Radius, Width, Height float32
	Alt                   string
	Placeholder           func(*Ctx) Handle
	Error                 func(*Ctx, error) Handle
}

type imageNodeState struct {
	img                  gpu.ImageHandle
	tex                  gpu.TextureHandle
	fit                  ImageFit
	tint                 Color
	srcW, srcH           float64
	filterNearest, isTex bool
}

func sizeBox(c *Ctx, w, h float32) Handle {
	b := Box(c)
	if w > 0 {
		b = b.W(Px(w))
	}
	if h > 0 {
		b = b.H(Px(h))
	}
	return b
}

func buildMediaNode(c *Ctx, w, hSize, radius float32, alt string, st imageNodeState) Handle {
	h := sizeBox(c, w, hSize)
	if radius > 0 {
		h = h.Radius(radius)
	}
	if alt != "" {
		h = h.Access(Access{Role: input.RoleImage, Label: alt})
	}
	if h.id != 0 && c != nil && c.v != nil {
		if c.v.images == nil {
			c.v.images = make(map[NodeID]*imageNodeState, 8)
		}
		cp := st
		c.v.images[h.id] = &cp
		c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func Image(c *Ctx, img gpu.ImageHandle, opts ...ImageOpts) Handle {
	var o ImageOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	return buildMediaNode(c, o.Width, o.Height, o.Radius, o.Alt, imageNodeState{img: img, fit: o.Fit, tint: o.Tint, srcW: float64(o.Width), srcH: float64(o.Height)})
}

func Texture(c *Ctx, tex gpu.TextureHandle, opts ...TextureOpts) Handle {
	var o TextureOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	return buildMediaNode(c, o.Width, o.Height, o.Radius, o.Alt, imageNodeState{tex: tex, fit: o.Fit, tint: o.Tint, srcW: float64(o.Width), srcH: float64(o.Height), filterNearest: o.FilterNearest, isTex: true})
}

func (v *View) emitImageNode(_ NodeID, rect geom.RectF, im *imageNodeState) {
	if im == nil || rect.W <= 0 || rect.H <= 0 || (im.isTex && !im.tex.Valid()) || (!im.isTex && im.img.ID == 0) {
		return
	}
	itemID, flags, tint := im.img.ID, scene.ItemFlags(0), [4]float32{1, 1, 1, 1}
	if im.isTex {
		itemID, flags = im.tex.ID, scene.FlagExternalTex
	}
	if im.filterNearest {
		flags |= scene.FlagFilterNearest
	}
	if im.tint != (Color{}) {
		tint = im.tint.Premul()
	}
	dst, uv := computeImageFitRects(rect, im.srcW, im.srcH, im.fit)
	v.enc.EmitItem(scene.KindImage, scene.ParamID(itemID), 0, scene.PackXFFlags(v.enc.CurrentTransform(), flags),
		[4]float32{float32(dst.X), float32(dst.Y), float32(dst.W), float32(dst.H)}, tint,
		[4]float32{float32(uv.X), float32(uv.Y), float32(uv.W), float32(uv.H)}, 0,
		[4]float32{float32(dst.X), float32(dst.Y), float32(dst.X + dst.W), float32(dst.Y + dst.H)}, scene.BucketUnified)
}

func computeImageFitRects(b geom.RectF, srcW, srcH float64, fit ImageFit) (dst, uv geom.RectF) {
	uv = geom.RectF{W: 1, H: 1}
	if b.W <= 0 || b.H <= 0 || srcW <= 0 || srcH <= 0 || fit == ImageFitFill {
		return b, uv
	}
	if fit == ImageFitScaleDown {
		fit = ImageFitContain
		if srcW <= b.W && srcH <= b.H {
			fit = ImageFitNone
		}
	}
	switch fit {
	case ImageFitContain:
		sc := min(b.W/srcW, b.H/srcH)
		w, h := srcW*sc, srcH*sc
		return geom.RectF{X: b.X + (b.W-w)*0.5, Y: b.Y + (b.H-h)*0.5, W: w, H: h}, uv
	case ImageFitCover:
		sc := max(b.W/srcW, b.H/srcH)
		vw, vh := b.W/(srcW*sc), b.H/(srcH*sc)
		return b, geom.RectF{X: (1 - vw) * 0.5, Y: (1 - vh) * 0.5, W: vw, H: vh}
	case ImageFitNone:
		w, h := min(srcW, b.W), min(srcH, b.H)
		if srcW > b.W {
			uv.X, uv.W = (1-b.W/srcW)*0.5, b.W/srcW
		}
		if srcH > b.H {
			uv.Y, uv.H = (1-b.H/srcH)*0.5, b.H/srcH
		}
		return geom.RectF{X: b.X + (b.W-w)*0.5, Y: b.Y + (b.H-h)*0.5, W: w, H: h}, uv
	}
	return b, uv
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

func (s *asyncImageSlot) Dispose() {
	s.mu.Lock()
	c, i := s.cache, s.img
	s.img = gpu.ImageHandle{}
	s.mu.Unlock()
	if c != nil && i.ID != 0 {
		c.UnpinAndRemove(i)
	}
}

func AsyncImage(c *Ctx, key string, load func(context.Context) (image.Image, error), opts ...AsyncImageOpts) Handle {
	var o AsyncImageOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	resSt := Use(c, func() *State[asyncImageResult] { return NewState(asyncImageResult{}) })
	slot := Use(c, func() *asyncImageSlot { return &asyncImageSlot{} })
	slot.mu.Lock()
	if c != nil && c.v != nil && c.v.surf != nil && slot.cache == nil {
		if ic, ok := any(c.v.surf).(interface{ ImageCache() *gpu.ImageCache }); ok {
			slot.cache = ic.ImageCache()
		}
	}
	changed := slot.key != key
	slot.key = key
	slot.mu.Unlock()
	if changed {
		slot.Dispose()
		resSt.Set(asyncImageResult{key: key})
	}
	Task(c, key, func(ctx context.Context) {
		res := asyncImageResult{key: key, loaded: true}
		if load != nil && slot.cache != nil {
			dec, err := load(ctx)
			if ctx.Err() != nil {
				return
			}
			if res.err = err; err == nil && dec != nil && !dec.Bounds().Empty() {
				b := dec.Bounds()
				dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
				draw.Draw(dst, dst.Bounds(), dec, b.Min, draw.Src)
				if imgH, ok := slot.cache.AllocPinned(b.Dx(), b.Dy(), b.Dx()*4, gpu.FormatRGBA8Premul, dst.Pix); ok && ctx.Err() == nil {
					slot.mu.Lock()
					old := slot.img
					slot.img = imgH
					slot.mu.Unlock()
					if old.ID != 0 && old != imgH {
						slot.cache.UnpinAndRemove(old)
					}
					res.img = imgH
				} else if ok {
					slot.cache.UnpinAndRemove(imgH)
					return
				}
			}
		}
		resSt.Set(res)
	})
	cur := resSt.Get(c)
	if (cur.key != key || !cur.loaded) && o.Placeholder != nil {
		return o.Placeholder(c)
	}
	if cur.err != nil && o.Error != nil {
		return o.Error(c, cur.err)
	}
	if cur.key != key || !cur.loaded || cur.err != nil {
		return sizeBox(c, o.Width, o.Height)
	}
	return Image(c, cur.img, ImageOpts{o.Fit, o.Tint, o.Radius, o.Width, o.Height, o.Alt})
}
