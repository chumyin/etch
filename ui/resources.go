package ui

import (
	"github.com/ekesti/etch/gfx/gpu"
	igpu "github.com/ekesti/etch/internal/gfx/gpu"
)

// RegisterMaterial registers a custom shader material on v's rendering surface.
func (v *View) RegisterMaterial(desc gpu.MaterialDesc) (gpu.MaterialHandle, bool) {
	if v == nil || v.surf == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.MaterialHandle{}, false
	}
	return v.surf.Resources().Materials.Register(desc)
}

// UpdateMaterial atomically updates a registered custom shader material on v.
func (v *View) UpdateMaterial(h gpu.MaterialHandle, desc gpu.MaterialDesc) (gpu.MaterialHandle, bool) {
	if v == nil || v.surf == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.MaterialHandle{}, false
	}
	return v.surf.Resources().Materials.Update(h, desc)
}

// DeleteMaterial removes a registered custom shader material from v.
func (v *View) DeleteMaterial(h gpu.MaterialHandle) bool {
	if v == nil || v.surf == nil {
		return false
	}
	return v.surf.Resources().Materials.DeleteHandle(h)
}

// RegisterTexture registers an external GPU or CPU-backed texture on v's rendering surface.
func (v *View) RegisterTexture(desc gpu.ExternalTextureDesc) (gpu.TextureHandle, bool) {
	if v == nil || v.surf == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.TextureHandle{}, false
	}
	return v.surf.Resources().Textures.Register(desc)
}

// UpdateTexture atomically swaps the backing descriptor for a registered texture on v.
func (v *View) UpdateTexture(h gpu.TextureHandle, desc gpu.ExternalTextureDesc) (gpu.TextureHandle, bool) {
	if v == nil || v.surf == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.TextureHandle{}, false
	}
	return v.surf.Resources().Textures.Update(h, desc)
}

// DeleteTexture removes a registered external texture from v.
func (v *View) DeleteTexture(h gpu.TextureHandle) bool {
	if v == nil || v.surf == nil {
		return false
	}
	return v.surf.Resources().Textures.DeleteHandle(h)
}

// UploadImage uploads premultiplied RGBA8 pixels (stride 4*w) into v's image cache.
func (v *View) UploadImage(w, h int, rgba []byte) (gpu.ImageHandle, bool) {
	if v == nil || v.surf == nil || w <= 0 || h <= 0 {
		return gpu.ImageHandle{}, false
	}
	return v.surf.Resources().Images.AllocHandle(w, h, w*4, igpu.FormatRGBA8Premul, rgba)
}

// DeleteImage removes an uploaded image from v's image cache.
func (v *View) DeleteImage(h gpu.ImageHandle) bool {
	if v == nil || v.surf == nil {
		return false
	}
	return v.surf.Resources().Images.RemoveHandle(h)
}

// RegisterMaterial registers a custom shader material on c's View.
func (c *Ctx) RegisterMaterial(desc gpu.MaterialDesc) (gpu.MaterialHandle, bool) {
	if c == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.MaterialHandle{}, false
	}
	return c.v.RegisterMaterial(desc)
}

// UpdateMaterial atomically updates a registered custom shader material on c's View.
func (c *Ctx) UpdateMaterial(h gpu.MaterialHandle, desc gpu.MaterialDesc) (gpu.MaterialHandle, bool) {
	if c == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.MaterialHandle{}, false
	}
	return c.v.UpdateMaterial(h, desc)
}

// DeleteMaterial removes a registered custom shader material from c's View.
func (c *Ctx) DeleteMaterial(h gpu.MaterialHandle) bool {
	if c == nil {
		return false
	}
	return c.v.DeleteMaterial(h)
}

// RegisterTexture registers an external GPU or CPU-backed texture on c's View.
func (c *Ctx) RegisterTexture(desc gpu.ExternalTextureDesc) (gpu.TextureHandle, bool) {
	if c == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.TextureHandle{}, false
	}
	return c.v.RegisterTexture(desc)
}

// UpdateTexture atomically swaps the backing descriptor for a registered texture on c's View.
func (c *Ctx) UpdateTexture(h gpu.TextureHandle, desc gpu.ExternalTextureDesc) (gpu.TextureHandle, bool) {
	if c == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.TextureHandle{}, false
	}
	return c.v.UpdateTexture(h, desc)
}

// DeleteTexture removes a registered external texture from c's View.
func (c *Ctx) DeleteTexture(h gpu.TextureHandle) bool {
	if c == nil {
		return false
	}
	return c.v.DeleteTexture(h)
}

// UploadImage uploads premultiplied RGBA8 pixels (stride 4*w) into c's View image cache.
func (c *Ctx) UploadImage(w, h int, rgba []byte) (gpu.ImageHandle, bool) {
	if c == nil {
		return gpu.ImageHandle{}, false
	}
	return c.v.UploadImage(w, h, rgba)
}

// DeleteImage removes an uploaded image from c's View image cache.
func (c *Ctx) DeleteImage(h gpu.ImageHandle) bool {
	if c == nil {
		return false
	}
	return c.v.DeleteImage(h)
}
