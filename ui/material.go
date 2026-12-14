package ui

import (
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	igpu "github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
)

// MaterialKind selects the surface material backing a node.
type MaterialKind uint8

const (
	MaterialKindNone MaterialKind = iota
	MaterialKindNativeGlass
	MaterialKindFrosted
	MaterialKindShader
)

// Material is a pointer-free, interface-free surface material value (88 B aligned, 0 allocs).
type Material struct {
	Kind       MaterialKind
	_          byte
	assetSlot  uint16
	Tint       Color
	BlurRadius float32
	Saturation float32
	Shader     gpu.MaterialHandle
	Uniforms   [3][4]float32
}

var _ = [1]struct{}{}[unsafe.Sizeof(Material{})-88]

func MaterialNativeGlass(tint ...Color) Material {
	var t Color
	if len(tint) > 0 {
		t = tint[0]
	}
	return Material{Kind: MaterialKindNativeGlass, Tint: t, BlurRadius: 20, Saturation: 1.25}
}
func MaterialFrosted(blur float32, tint Color) Material {
	return Material{Kind: MaterialKindFrosted, Tint: tint, BlurRadius: max(blur, 0)}
}
func MaterialShader(shader gpu.ShaderSource, uniforms ...[3][4]float32) Material {
	var u [3][4]float32
	if len(uniforms) > 0 {
		u = uniforms[0]
	}
	m := Material{Kind: MaterialKindShader, Uniforms: u}
	if shader == nil || !shader.Valid() {
		return m
	}
	switch s := shader.(type) {
	case gpu.MaterialHandle:
		m.Shader = s
	case gpu.ShaderAsset:
		m.assetSlot = internShaderAssetSlot(s)
	}
	return m
}

func (h Handle) Material(m Material) Handle {
	if !h.ok() {
		return h
	}
	v := h.c.v
	if m.Kind == MaterialKindNone {
		if v.hdr(h.id).SparseMask&sparseMaterial != 0 {
			delSparse(v.materials, h.id)
			v.hdr(h.id).SparseMask &^= sparseMaterial
			v.markVisualFacetDirty(h.id)
		}
		return h
	}
	if m.Kind == MaterialKindShader && !m.Shader.Valid() && m.assetSlot != 0 {
		if asset, ok := lookupShaderAssetSlot(m.assetSlot); ok {
			m.Shader = v.UseShader(asset)
		}
	}
	setNodeSparse(v, h.id, sparseMaterial, &v.materials, m)
	v.markVisualFacetDirty(h.id)
	return h
}

func (v *View) resolveMaterialEffects(id NodeID, hdr *nodeHeader) (mat Material, hasMat bool, extraBlur float32, cf [4]float32, hasCF bool, tint [4]float32, hasTint bool) {
	if hdr.SparseMask&sparseMaterial == 0 {
		return
	}
	m, ok := v.materials[id]
	if !ok || m.Kind == MaterialKindNone {
		return
	}
	mat, hasMat = m, true
	switch m.Kind {
	case MaterialKindFrosted:
		extraBlur = max(m.BlurRadius, 0)
		if m.Saturation > 0 && m.Saturation != 1 {
			cf, hasCF = [4]float32{m.Saturation, 1 - m.Saturation, 0, 1}, true
		}
		if !m.Tint.IsZero() {
			tint, hasTint = m.Tint.Premul(), true
		}
	case MaterialKindNativeGlass:
		if v.surf != nil && v.surf.Env().ShowsMaterial {
			if !m.Tint.IsZero() {
				tint, hasTint = m.Tint.Premul(), true
			}
			return
		}
		if extraBlur = max(m.BlurRadius, 0); extraBlur <= 0 {
			extraBlur = 20
		}
		sat := m.Saturation
		if sat <= 0 {
			sat = 1.25
		}
		if sat != 1 {
			cf, hasCF = [4]float32{sat, 1 - sat, 0, 1}, true
		}
		if !m.Tint.IsZero() {
			tint, hasTint = m.Tint.Premul(), true
		} else if v.surf != nil && v.surf.Env().Dark {
			tint, hasTint = RGBA(0.12, 0.14, 0.18, 0.55).Premul(), true
		} else {
			tint, hasTint = RGBA(0.96, 0.97, 0.99, 0.65).Premul(), true
		}
	}
	return
}

func (v *View) emitMaterialShader(id NodeID, hdr *nodeHeader, vis *visualFacet, rect geom.RectF, m Material, devOn bool) {
	if m.Kind != MaterialKindShader || rect.W <= 0 || rect.H <= 0 {
		return
	}
	shader := m.Shader
	if !shader.Valid() && m.assetSlot != 0 {
		if asset, ok := lookupShaderAssetSlot(m.assetSlot); ok {
			shader = v.UseShader(asset)
		}
	}
	if !shader.Valid() {
		return
	}
	tint := [4]float32{1, 1, 1, 1}
	if !m.Tint.IsZero() {
		if tint = m.Tint.Premul(); tint[3] <= 0 {
			return
		}
	}
	matID := igpu.MaterialID(shader)
	pid := v.enc.AllocParam(scene.ParamEntry{Color: m.Uniforms[1], Scalars: m.Uniforms[2]})
	var bindID uint16
	if m.BlurRadius > 0 {
		bindID = v.enc.AllocCustomBinding(scene.CustomTexBinding{MatID: matID, BackdropBlur: m.BlurRadius, Flags: scene.CustomBindBackdrop})
	}
	extra0, flags := rt.PackRadii4(vis.Radii)
	it := v.enc.EmitItem(scene.KindCustom, pid, 0, scene.PackXFFlags(v.enc.CurrentTransform(), flags|cornerStyleFlags(hdr.CornerStyle)),
		[4]float32{float32(rect.X), float32(rect.Y), float32(rect.W), float32(rect.H)}, tint, m.Uniforms[0], extra0,
		[4]float32{float32(rect.X), float32(rect.Y), float32(rect.X + rect.W), float32(rect.Y + rect.H)}, scene.PackCustomRef(matID, bindID))
	if devOn && it.Gen != 0 {
		v.enc.TagDevItem(it.Slot, uint64(id))
	}
}
