package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
)

// TextureOpts configures a live external GPU or offscreen Texture node.
type TextureOpts struct {
	Fit           ImageFit
	Tint          paint.Color
	Radius        float32
	FilterNearest bool
	Alt           string
	Width         float32
	Height        float32
}

type textureWatchSlot struct {
	reg     *gpu.TextureRegistry
	surf    *engine.Surface
	v       *View
	scopeID ScopeID
	nodeID  NodeID
	id      uint16
	unwatch func()
}

func newTextureWatchSlot() *textureWatchSlot {
	return &textureWatchSlot{}
}

func (s *textureWatchSlot) Dispose() {
	if s.unwatch != nil {
		s.unwatch()
		s.unwatch = nil
	}
	s.reg = nil
	s.surf = nil
	s.v = nil
	s.scopeID = 0
	s.nodeID = 0
	s.id = 0
}

func (s *textureWatchSlot) sync(c *Ctx, id uint16, nodeID NodeID) {
	if c == nil || c.v == nil || c.v.surf == nil {
		return
	}
	rt := c.v.surf.Runtime()
	var reg *gpu.TextureRegistry
	if rt != nil {
		reg = rt.Textures
	}
	if s.reg == reg && s.id == id && s.surf == c.v.surf && s.scopeID == c.curScope && s.nodeID == nodeID {
		return
	}
	if s.unwatch != nil {
		s.unwatch()
		s.unwatch = nil
	}
	s.reg = reg
	s.surf = c.v.surf
	s.v = c.v
	s.scopeID = c.curScope
	s.nodeID = nodeID
	s.id = id
	if reg == nil || id == 0 {
		return
	}
	scopeID := c.curScope
	v := c.v
	surf := c.v.surf
	s.unwatch = reg.Watch(id, func() {
		if scopeID != 0 {
			surf.MarkScopeDirty(uint32(scopeID))
		}
		if v.detached.Load() {
			return
		}
		surf.MarkDirty(input.DirtyPaint)
	})
}

// Texture renders a registered gpu.TextureHandle (zero-copy video/3D/IOSurface/DMA-BUF/DXGI
// or offscreen exported UI surface) inside a declarative UI node, automatically invalidating
// only its own draw node when the producer calls TextureRegistry.Update.
func Texture(c *Ctx, tex gpu.TextureHandle, opts ...TextureOpts) Handle {
	var o TextureOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	tint := o.Tint
	if tint == (paint.Color{}) {
		tint = paint.White
	}
	var srcW, srcH float64
	if c != nil && c.v != nil && c.v.surf != nil && c.v.surf.Runtime() != nil && c.v.surf.Runtime().Textures != nil && tex.Valid() {
		if ent, ok := c.v.surf.Runtime().Textures.Get(tex.ID); ok && ent.HasCur {
			srcW = float64(ent.Desc.Width)
			srcH = float64(ent.Desc.Height)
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
	if c != nil && c.v != nil && c.curScope != 0 {
		slot := Use(c, newTextureWatchSlot)
		slot.sync(c, tex.ID, h.id)
	}
	h = h.Draw(func(p *paint.Painter, bounds geom.RectF) {
		if !tex.Valid() || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		dst, uv := computeImageFitRects(bounds, srcW, srcH, o.Fit)
		p.Texture(dst, radii, tex, uv, tint, o.FilterNearest)
	})
	return h
}
