package ui

import (
	"sync/atomic"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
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
	Tex2          gpu.TextureHandle
	Tex3          gpu.TextureHandle
	BackdropBlur  float32
	FilterNearest bool
	Alt           string
}

type shaderWatchSlot struct {
	reg     *gpu.TextureRegistry
	surf    *engine.Surface
	v       *View
	scopeID ScopeID
	nodeID  NodeID
	ids     [gpu.MaxCustomTextures]uint16
	unwatch [gpu.MaxCustomTextures]func()
}

func newShaderWatchSlot() *shaderWatchSlot {
	return &shaderWatchSlot{}
}

func (s *shaderWatchSlot) Dispose() {
	for i := range s.unwatch {
		if s.unwatch[i] != nil {
			s.unwatch[i]()
			s.unwatch[i] = nil
		}
		s.ids[i] = 0
	}
	s.reg = nil
	s.surf = nil
	s.v = nil
	s.scopeID = 0
	s.nodeID = 0
}

func (s *shaderWatchSlot) sync(c *Ctx, ids [gpu.MaxCustomTextures]uint16, nodeID NodeID) {
	if c == nil || c.v == nil || c.v.surf == nil {
		return
	}
	rt := c.v.surf.Runtime()
	var reg *gpu.TextureRegistry
	if rt != nil {
		reg = rt.Textures
	}
	if s.reg == reg && s.ids == ids &&
		s.surf == c.v.surf && s.scopeID == c.curScope && s.nodeID == nodeID {
		return
	}
	for i := range s.unwatch {
		if s.unwatch[i] != nil {
			s.unwatch[i]()
			s.unwatch[i] = nil
		}
	}
	s.reg = reg
	s.surf = c.v.surf
	s.v = c.v
	s.scopeID = c.curScope
	s.nodeID = nodeID
	s.ids = ids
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
	for i, tid := range ids {
		if tid == 0 {
			continue
		}
		dup := false
		for j := 0; j < i; j++ {
			if ids[j] == tid {
				dup = true
				break
			}
		}
		if !dup {
			s.unwatch[i] = reg.Watch(tid, onUpdate)
		}
	}
}

type effectTexWatch struct {
	reg        *gpu.TextureRegistry
	surf       *engine.Surface
	scopeID    ScopeID
	ids        [3]uint16
	unwatch    [3]func()
	texChanged atomic.Bool
}

func effectWatchKey(nodeID NodeID, isLayer bool) uint64 {
	k := uint64(nodeID) << 1
	if isLayer {
		k |= 1
	}
	return k
}

func (v *View) clearEffectWatch(nodeID NodeID, isLayer bool) {
	if v == nil || len(v.effectWatches) == 0 || nodeID == 0 {
		return
	}
	k := effectWatchKey(nodeID, isLayer)
	w := v.effectWatches[k]
	if w == nil {
		return
	}
	for i := range w.unwatch {
		if w.unwatch[i] != nil {
			w.unwatch[i]()
			w.unwatch[i] = nil
		}
	}
	delete(v.effectWatches, k)
}

func (v *View) syncEffectWatch(c *Ctx, nodeID NodeID, isLayer bool, ids [3]uint16) (changed bool) {
	if v == nil || v.surf == nil || nodeID == 0 {
		return false
	}
	if ids == ([3]uint16{}) {
		v.clearEffectWatch(nodeID, isLayer)
		return false
	}
	rt := v.surf.Runtime()
	var reg *gpu.TextureRegistry
	if rt != nil {
		reg = rt.Textures
	}
	if reg == nil {
		v.clearEffectWatch(nodeID, isLayer)
		return false
	}
	var scopeID ScopeID
	if c != nil {
		scopeID = c.curScope
	}
	k := effectWatchKey(nodeID, isLayer)
	if v.effectWatches == nil {
		v.effectWatches = make(map[uint64]*effectTexWatch, 4)
	}
	w := v.effectWatches[k]
	if w != nil && w.reg == reg && w.surf == v.surf && w.scopeID == scopeID && w.ids == ids {
		return w.texChanged.Swap(false)
	}
	if w != nil {
		for i := range w.unwatch {
			if w.unwatch[i] != nil {
				w.unwatch[i]()
				w.unwatch[i] = nil
			}
		}
	} else {
		w = &effectTexWatch{}
		v.effectWatches[k] = w
	}
	w.reg = reg
	w.surf = v.surf
	w.scopeID = scopeID
	w.ids = ids
	w.texChanged.Store(false)
	surf := v.surf
	onUpdate := func() {
		w.texChanged.Store(true)
		if scopeID != 0 {
			surf.MarkScopeDirty(uint32(scopeID))
		}
		if v.detached.Load() {
			return
		}
		surf.MarkDirty(input.DirtyPaint)
	}
	for i, tid := range ids {
		if tid == 0 {
			continue
		}
		dup := false
		for j := 0; j < i; j++ {
			if ids[j] == tid {
				dup = true
				break
			}
		}
		if !dup {
			w.unwatch[i] = reg.Watch(tid, onUpdate)
		}
	}
	return false
}

// Shader renders a registered portable gpu.MaterialHandle inside a declarative
// UI node, binding up to four external textures (Tex0..Tex3), optional
// backdrop blur, and 3 vec4 uniforms (U0/U1/U2), automatically repainting when
// bound ExternalTextures update.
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
		slot.sync(c, [gpu.MaxCustomTextures]uint16{o.Tex0.ID, o.Tex1.ID, o.Tex2.ID, o.Tex3.ID}, h.id)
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
			Tex2:          o.Tex2,
			Tex3:          o.Tex3,
			BackdropBlur:  o.BackdropBlur,
			FilterNearest: o.FilterNearest,
		})
	})
	return h
}

func packCustomEffectTint(c Color) uint32 {
	if c == (Color{}) {
		return scene.PackRGBA8(255, 255, 255, 255)
	}
	return c.PackRGBA8()
}

// LayerEffectOpts configures a declarative same-frame custom-material
// post-process pass (LayerEffect) over an isolated node subtree.
type LayerEffectOpts struct {
	Pad           float32
	Tint          Color // defaults to white when zero
	U0            [4]float32
	U1            [4]float32
	U2            [4]float32
	Tex1          gpu.TextureHandle
	Tex2          gpu.TextureHandle
	Tex3          gpu.TextureHandle
	FilterNearest bool
}

// LayerEffect promotes this node subtree to an offscreen render pass and
// composites it back in the same frame using custom Material mat (with the
// rendered subtree bound at tex0 and optional extra textures at tex1..tex3).
func (h Handle) LayerEffect(mat gpu.MaterialHandle, opts ...LayerEffectOpts) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	if !mat.Valid() {
		if n.coldLayer != 0 && v.coldLayers[n.coldLayer].effectIdx != 0 {
			ce := &v.coldCustomEffects[v.coldLayers[n.coldLayer].effectIdx]
			ce.matID = 0
			ce.matGen = 0
		}
		v.clearEffectWatch(h.id, true)
		return h
	}
	var o LayerEffectOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	cl := v.allocColdLayer(n)
	ce := v.allocColdCustomEffectForLayer(cl)
	ce.matID = mat.ID
	ce.matGen = mat.Gen
	ce.pad = max(o.Pad, 0)
	ce.backdropBlur = 0
	ce.tint = packCustomEffectTint(o.Tint)
	ce.u0 = o.U0
	ce.u1 = o.U1
	ce.u2 = o.U2
	ce.tex = [3]uint16{o.Tex1.ID, o.Tex2.ID, o.Tex3.ID}
	ce.filterNearest = o.FilterNearest
	if v.syncEffectWatch(h.c, h.id, true, ce.tex) {
		ce.dirty = true
	}
	return h
}

// BackdropEffectOpts configures a declarative same-frame custom-material
// backdrop effect (BackdropEffect) behind this node.
type BackdropEffectOpts struct {
	Blur          float32
	Tint          Color // defaults to white when zero
	U0            [4]float32
	U1            [4]float32
	U2            [4]float32
	Tex1          gpu.TextureHandle
	Tex2          gpu.TextureHandle
	Tex3          gpu.TextureHandle
	FilterNearest bool
}

// BackdropEffect renders custom Material mat behind the node's own background
// and children, capturing the rendered scene beneath it (optionally blurred by
// Blur DIPs via Dual-Kawase) into tex0 alongside optional Tex1..Tex3.
func (h Handle) BackdropEffect(mat gpu.MaterialHandle, opts ...BackdropEffectOpts) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	if !mat.Valid() {
		if n.coldPaint != 0 && v.coldPaints[n.coldPaint].backdropEffectIdx != 0 {
			ce := &v.coldCustomEffects[v.coldPaints[n.coldPaint].backdropEffectIdx]
			ce.matID = 0
			ce.matGen = 0
		}
		v.clearEffectWatch(h.id, false)
		return h
	}
	var o BackdropEffectOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	cp := v.allocColdPaint(n)
	ce := v.allocColdCustomEffectForPaint(cp)
	ce.matID = mat.ID
	ce.matGen = mat.Gen
	ce.pad = 0
	ce.backdropBlur = max(o.Blur, 0)
	ce.tint = packCustomEffectTint(o.Tint)
	ce.u0 = o.U0
	ce.u1 = o.U1
	ce.u2 = o.U2
	ce.tex = [3]uint16{o.Tex1.ID, o.Tex2.ID, o.Tex3.ID}
	ce.filterNearest = o.FilterNearest
	if v.syncEffectWatch(h.c, h.id, false, ce.tex) {
		ce.dirty = true
	}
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
