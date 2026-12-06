package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
)

// ShaderOpts configures a declarative custom-material ui.Shader node.
type ShaderOpts struct {
	Width         float32
	Height        float32
	Radius        float32
	Radii         [4]float32
	Tint          paint.Color // defaults to paint.White when zero
	U0            [4]float32
	U1            [4]float32
	U2            [4]float32
	Tex0          gpu.TextureHandle
	Tex1          gpu.TextureHandle
	FilterNearest bool
	Alt           string
}

type shaderWatchSlot struct {
	reg      *gpu.TextureRegistry
	surf     *engine.Surface
	v        *View
	scopeID  ScopeID
	nodeID   NodeID
	id0, id1 uint16
	unwatch0 func()
	unwatch1 func()
}

func newShaderWatchSlot() *shaderWatchSlot {
	return &shaderWatchSlot{}
}

func (s *shaderWatchSlot) Dispose() {
	if s.unwatch0 != nil {
		s.unwatch0()
		s.unwatch0 = nil
	}
	if s.unwatch1 != nil {
		s.unwatch1()
		s.unwatch1 = nil
	}
	s.reg = nil
	s.surf = nil
	s.v = nil
	s.scopeID = 0
	s.nodeID = 0
	s.id0 = 0
	s.id1 = 0
}

func (s *shaderWatchSlot) sync(c *Ctx, id0, id1 uint16, nodeID NodeID) {
	if c == nil || c.v == nil || c.v.surf == nil {
		return
	}
	rt := c.v.surf.Runtime()
	var reg *gpu.TextureRegistry
	if rt != nil {
		reg = rt.Textures
	}
	if s.reg == reg && s.id0 == id0 && s.id1 == id1 &&
		s.surf == c.v.surf && s.scopeID == c.curScope && s.nodeID == nodeID {
		return
	}
	if s.unwatch0 != nil {
		s.unwatch0()
		s.unwatch0 = nil
	}
	if s.unwatch1 != nil {
		s.unwatch1()
		s.unwatch1 = nil
	}
	s.reg = reg
	s.surf = c.v.surf
	s.v = c.v
	s.scopeID = c.curScope
	s.nodeID = nodeID
	s.id0 = id0
	s.id1 = id1
	if reg == nil {
		return
	}
	scopeID := c.curScope
	v := c.v
	surf := c.v.surf
	onUpdate := func() {
		if scopeID != 0 {
			surf.MarkScopeDirty(uint32(scopeID))
		}
		if v.detached.Load() {
			return
		}
		surf.MarkDirty(input.DirtyPaint)
	}
	if id0 != 0 {
		s.unwatch0 = reg.Watch(id0, onUpdate)
	}
	if id1 != 0 && id1 != id0 {
		s.unwatch1 = reg.Watch(id1, onUpdate)
	}
}

// Shader renders a registered portable gpu.MaterialHandle inside a declarative
// UI node, binding up to two external textures (Tex0/Tex1) and 3 vec4 uniforms
// (U0/U1/U2), automatically repainting when bound ExternalTextures update.
func Shader(c *Ctx, mat gpu.MaterialHandle, opts ...ShaderOpts) Handle {
	var o ShaderOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	radii := o.Radii
	if radii == ([4]float32{}) && o.Radius > 0 {
		radii = [4]float32{o.Radius, o.Radius, o.Radius, o.Radius}
	}
	h := Box(c)
	if o.Width > 0 {
		h = h.W(Px(o.Width))
	}
	if o.Height > 0 {
		h = h.H(Px(o.Height))
	}
	if o.Radius > 0 {
		h = h.Radius(o.Radius)
	} else if maxR := max(radii[0], radii[1], radii[2], radii[3]); maxR > 0 {
		h = h.Radius(maxR)
	}
	if o.Alt != "" {
		h = h.Access(Access{
			Role:  input.RoleImage,
			Label: o.Alt,
		})
	}
	if c != nil && c.v != nil && c.curScope != 0 {
		slot := Use(c, newShaderWatchSlot)
		slot.sync(c, o.Tex0.ID, o.Tex1.ID, h.id)
	}
	h = h.Draw(func(p *paint.Painter, bounds geom.RectF) {
		if !mat.Valid() || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		p.CustomMaterial(bounds, paint.CustomMaterialParams{
			Material:      mat,
			Radii:         radii,
			Tint:          o.Tint,
			U0:            o.U0,
			U1:            o.U1,
			U2:            o.U2,
			Tex0:          o.Tex0,
			Tex1:          o.Tex1,
			FilterNearest: o.FilterNearest,
		})
	})
	return h
}

// DrawableOpts configures a declarative ui.Drawable node.
type DrawableOpts struct {
	Width  float32
	Height float32
	Alt    string
}

// Drawable renders any paint.Drawable implementation inside a declarative UI box.
func Drawable(c *Ctx, d paint.Drawable, opts ...DrawableOpts) Handle {
	var o DrawableOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	h := Box(c)
	if o.Width > 0 {
		h = h.W(Px(o.Width))
	}
	if o.Height > 0 {
		h = h.H(Px(o.Height))
	}
	if o.Alt != "" {
		h = h.Access(Access{
			Role:  input.RoleImage,
			Label: o.Alt,
		})
	}
	h = h.Draw(func(p *paint.Painter, bounds geom.RectF) {
		if d == nil || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		p.DrawDrawable(d, bounds)
	})
	return h
}
