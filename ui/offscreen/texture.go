package offscreen

import (
	"sync/atomic"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

var textureRegistryCtx = ui.NewContext[*gpu.TextureRegistry](nil)

// ProvideTextureRegistry binds reg to descendant offscreen.Texture nodes inside body.
func ProvideTextureRegistry(c *ui.Ctx, reg *gpu.TextureRegistry, body func()) {
	ui.Provide(c, textureRegistryCtx, reg, body)
}

// TextureOpts configures a live external GPU or offscreen Texture node.
type TextureOpts struct {
	Fit           ui.ImageFit
	Tint          ui.Color
	Radius        float32
	FilterNearest bool
	Alt           string
	Width         float32
	Height        float32
	Registry      *gpu.TextureRegistry
}

type textureWatchSlot struct {
	reg       *gpu.TextureRegistry
	id        uint16
	unwatch   func()
	unmounted atomic.Bool
}

func newTextureWatchSlot() *textureWatchSlot {
	return &textureWatchSlot{}
}

func (s *textureWatchSlot) Dispose() {
	s.unmounted.Store(true)
	if s.unwatch != nil {
		s.unwatch()
		s.unwatch = nil
	}
	s.reg = nil
	s.id = 0
}

func (s *textureWatchSlot) sync(reg *gpu.TextureRegistry, id uint16, ver *ui.State[uint64]) {
	if s.reg == reg && s.id == id {
		return
	}
	if s.unwatch != nil {
		s.unwatch()
		s.unwatch = nil
	}
	s.unmounted.Store(false)
	s.reg = reg
	s.id = id
	if reg == nil || id == 0 {
		return
	}
	s.unwatch = reg.Watch(id, func() {
		if s.unmounted.Load() {
			return
		}
		if ver != nil {
			ver.Set(ver.Peek() + 1)
		}
	})
}

// Texture renders a registered gpu.TextureHandle (zero-copy video/3D/IOSurface/DMA-BUF/DXGI
// or offscreen exported UI surface) inside a declarative UI node, automatically invalidating
// its enclosing scope when the producer calls TextureRegistry.Update.
func Texture(c *ui.Ctx, tex gpu.TextureHandle, opts ...TextureOpts) ui.Handle {
	var o TextureOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	reg := o.Registry
	if reg == nil {
		reg = ui.Read(c, textureRegistryCtx)
	}
	var srcW, srcH float64
	if reg != nil && tex.Valid() {
		if ent, ok := reg.Get(tex.ID); ok && ent.HasCur {
			srcW = float64(ent.Desc.Width)
			srcH = float64(ent.Desc.Height)
		}
	}
	ver := ui.UseState(c, uint64(0))
	_ = ver.Get(c)
	slot := ui.Use(c, newTextureWatchSlot)
	slot.sync(reg, tex.ID, ver)

	h := ui.Box(c)
	if o.Width > 0 {
		h = h.W(ui.Px(o.Width))
	} else if srcW > 0 {
		h = h.W(ui.Px(float32(srcW)))
	}
	if o.Height > 0 {
		h = h.H(ui.Px(o.Height))
	} else if srcH > 0 {
		h = h.H(ui.Px(float32(srcH)))
	}
	if o.Radius > 0 {
		h = h.Radius(o.Radius)
	}
	if o.Alt != "" {
		h = h.Access(ui.Access{
			Role:  input.RoleImage,
			Label: o.Alt,
		})
	}
	tint := [4]float32{1, 1, 1, 1}
	if o.Tint != (ui.Color{}) {
		tint = o.Tint.Premul()
	}
	h = h.Draw(func(enc *rt.Encoder, bounds geom.RectF) {
		if !tex.Valid() || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		dst, uv := computeImageFitRects(bounds, srcW, srcH, o.Fit)
		flags := scene.FlagExternalTex
		if o.FilterNearest {
			flags |= scene.FlagFilterNearest
		}
		enc.EmitItem(
			scene.KindImage,
			scene.ParamID(tex.ID),
			0,
			scene.PackXFFlags(enc.CurrentTransform(), flags),
			[4]float32{float32(dst.X), float32(dst.Y), float32(dst.W), float32(dst.H)},
			tint,
			[4]float32{float32(uv.X), float32(uv.Y), float32(uv.W), float32(uv.H)},
			0,
			[4]float32{float32(dst.X), float32(dst.Y), float32(dst.X + dst.W), float32(dst.Y + dst.H)},
			scene.BucketUnified,
		)
	})
	return h
}

func computeImageFitRects(bounds geom.RectF, srcW, srcH float64, fit ui.ImageFit) (dst geom.RectF, uv geom.RectF) {
	uv = geom.RectF{X: 0, Y: 0, W: 1, H: 1}
	if bounds.W <= 0 || bounds.H <= 0 || srcW <= 0 || srcH <= 0 || fit == ui.ImageFitFill {
		return bounds, uv
	}
	effFit := fit
	if effFit == ui.ImageFitScaleDown {
		if srcW <= bounds.W && srcH <= bounds.H {
			effFit = ui.ImageFitNone
		} else {
			effFit = ui.ImageFitContain
		}
	}
	switch effFit {
	case ui.ImageFitContain:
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
	case ui.ImageFitCover:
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
	case ui.ImageFitNone:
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
