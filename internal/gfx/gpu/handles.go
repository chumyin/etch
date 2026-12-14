package gpu

import (
	pubgpu "github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/gpubridge"
)

func MakeImageHandle(id uint16, gen uint64) pubgpu.ImageHandle {
	return gpubridge.MakeImageHandle(id, gen).(pubgpu.ImageHandle)
}
func ImageHandleParts(h pubgpu.ImageHandle) (uint16, uint64) {
	return gpubridge.ImageHandleParts(h)
}
func ImageID(h pubgpu.ImageHandle) uint16 {
	id, _ := gpubridge.ImageHandleParts(h)
	return id
}
func ImageGen(h pubgpu.ImageHandle) uint64 {
	_, gen := gpubridge.ImageHandleParts(h)
	return gen
}

func MakeTextureHandle(id uint16, gen uint32) pubgpu.TextureHandle {
	return gpubridge.MakeTextureHandle(id, gen).(pubgpu.TextureHandle)
}
func TextureHandleParts(h pubgpu.TextureHandle) (uint16, uint32) {
	return gpubridge.TextureHandleParts(h)
}
func TextureID(h pubgpu.TextureHandle) uint16 {
	id, _ := gpubridge.TextureHandleParts(h)
	return id
}
func TextureGen(h pubgpu.TextureHandle) uint32 {
	_, gen := gpubridge.TextureHandleParts(h)
	return gen
}

func MakeMaterialHandle(id uint16, gen uint32) pubgpu.MaterialHandle {
	return gpubridge.MakeMaterialHandle(id, gen).(pubgpu.MaterialHandle)
}
func MaterialHandleParts(h pubgpu.MaterialHandle) (uint16, uint32) {
	return gpubridge.MaterialHandleParts(h)
}
func MaterialID(h pubgpu.MaterialHandle) uint16 {
	id, _ := gpubridge.MaterialHandleParts(h)
	return id
}
func MaterialGen(h pubgpu.MaterialHandle) uint32 {
	_, gen := gpubridge.MaterialHandleParts(h)
	return gen
}

// ShaderAssetMaterialDesc unpacks an opaque pubgpu.ShaderAsset into a low-level
// MaterialDesc and software-fallback identity without exposing backend payload
// fields on gfx/gpu's public ShaderAsset type.
func ShaderAssetMaterialDesc(asset pubgpu.ShaderAsset) (pubgpu.MaterialDesc, uintptr, bool) {
	if !asset.Valid() || gpubridge.ShaderAssetMaterial == nil {
		return pubgpu.MaterialDesc{}, 0, false
	}
	raw, swID, ok := gpubridge.ShaderAssetMaterial(asset)
	if !ok {
		return pubgpu.MaterialDesc{}, 0, false
	}
	desc, _ := raw.(pubgpu.MaterialDesc)
	return desc, swID, true
}
