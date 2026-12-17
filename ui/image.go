package ui

import (
	"context"
	"image"
	"image/draw"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	igpu "github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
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
		cp := st
		setNodeSparse(c.v, h.id, sparseImage, &c.v.images, &cp)
		c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	}
	return h
}

func mediaIntrinsicSize(v *View, isTex bool, imgID, texID uint16, fbW, fbH float32) (float64, float64) {
	w, h := float64(fbW), float64(fbH)
	if v != nil && v.surf != nil {
		res := v.surf.ResolvedResources()
		if isTex && texID != 0 && res.Textures != nil {
			if ent, ok := res.Textures.Get(texID); ok {
				return float64(ent.Desc.Width), float64(ent.Desc.Height)
			}
		} else if !isTex && imgID != 0 && res.Images != nil {
			if ent, ok := res.Images.Get(imgID, res.Images.Frame()); ok {
				return float64(ent.Width), float64(ent.Height)
			}
		}
	}
	return w, h
}

func Image(c *Ctx, img gpu.ImageHandle, opts ...ImageOpts) Handle {
	var o ImageOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	var v *View
	if c != nil {
		v = c.v
	}
	srcW, srcH := mediaIntrinsicSize(v, false, igpu.ImageID(img), 0, o.Width, o.Height)
	return buildMediaNode(c, o.Width, o.Height, o.Radius, o.Alt, imageNodeState{img: img, fit: o.Fit, tint: o.Tint, srcW: srcW, srcH: srcH})
}

func Texture(c *Ctx, tex gpu.TextureHandle, opts ...TextureOpts) Handle {
	var o TextureOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	var v *View
	if c != nil {
		v = c.v
	}
	srcW, srcH := mediaIntrinsicSize(v, true, 0, igpu.TextureID(tex), o.Width, o.Height)
	return buildMediaNode(c, o.Width, o.Height, o.Radius, o.Alt, imageNodeState{tex: tex, fit: o.Fit, tint: o.Tint, srcW: srcW, srcH: srcH, filterNearest: o.FilterNearest, isTex: true})
}

func (v *View) emitImageNode(_ NodeID, rect geom.RectF, im *imageNodeState) {
	if im == nil || rect.W <= 0 || rect.H <= 0 || (im.isTex && !im.tex.Valid()) || (!im.isTex && !im.img.Valid()) {
		return
	}
	imgID, texID := igpu.ImageID(im.img), igpu.TextureID(im.tex)
	itemID, flags, tint := imgID, scene.ItemFlags(0), [4]float32{1, 1, 1, 1}
	if im.isTex {
		itemID, flags = texID, scene.FlagExternalTex
	}
	if im.filterNearest {
		flags |= scene.FlagFilterNearest
	}
	if im.tint != (Color{}) {
		tint = im.tint.Premul()
	}
	srcW, srcH := im.srcW, im.srcH
	if srcW <= 0 || srcH <= 0 {
		srcW, srcH = mediaIntrinsicSize(v, im.isTex, imgID, texID, float32(srcW), float32(srcH))
	}
	dst, uv := computeImageFitRects(rect, srcW, srcH, im.fit)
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
	cache *igpu.ImageCache
	key   string
	img   gpu.ImageHandle
}

func (s *asyncImageSlot) Dispose() {
	s.mu.Lock()
	c, i := s.cache, s.img
	s.img = gpu.ImageHandle{}
	s.mu.Unlock()
	if c != nil && i.Valid() {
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
		slot.cache = c.v.surf.Resources().Images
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
				if imgH, ok := slot.cache.AllocPinned(b.Dx(), b.Dy(), b.Dx()*4, igpu.FormatRGBA8Premul, dst.Pix); ok && ctx.Err() == nil {
					slot.mu.Lock()
					old := slot.img
					slot.img = imgH
					slot.mu.Unlock()
					if old.Valid() && old != imgH {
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
