// Package gpubridge connects public gfx/gpu opaque resource handles with
// internal rendering packages without exposing internal slot/generation fields
// on gfx/gpu's public API surface.
package gpubridge

// Hooks registered by package gfx/gpu at init time.
var (
	MakeImageHandle     func(id uint16, gen uint64) any
	ImageHandleParts    func(h any) (id uint16, gen uint64)
	MakeTextureHandle   func(id uint16, gen uint32) any
	TextureHandleParts  func(h any) (id uint16, gen uint32)
	MakeMaterialHandle  func(id uint16, gen uint32) any
	MaterialHandleParts func(h any) (id uint16, gen uint32)
	ShaderAssetMaterial func(asset any) (desc any, swID uintptr, ok bool)
)
