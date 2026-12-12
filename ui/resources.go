package ui

import (
	"github.com/ekesti/etch/gfx/gpu"
	igpu "github.com/ekesti/etch/internal/gfx/gpu"
)

func (v *View) RegisterMaterial(desc gpu.MaterialDesc) (gpu.MaterialHandle, bool) {
	if v == nil || v.surf == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.MaterialHandle{}, false
	}
	return v.surf.Resources().Materials.Register(desc)
}
func (v *View) UpdateMaterial(h gpu.MaterialHandle, desc gpu.MaterialDesc) (gpu.MaterialHandle, bool) {
	if v == nil || v.surf == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.MaterialHandle{}, false
	}
	return v.surf.Resources().Materials.Update(h, desc)
}
func (v *View) DeleteMaterial(h gpu.MaterialHandle) bool {
	return v != nil && v.surf != nil && v.surf.Resources().Materials.DeleteHandle(h)
}
func (v *View) RegisterTexture(desc gpu.ExternalTextureDesc) (gpu.TextureHandle, bool) {
	if v == nil || v.surf == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.TextureHandle{}, false
	}
	return v.surf.Resources().Textures.Register(desc)
}
func (v *View) UpdateTexture(h gpu.TextureHandle, desc gpu.ExternalTextureDesc) (gpu.TextureHandle, bool) {
	if v == nil || v.surf == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return gpu.TextureHandle{}, false
	}
	return v.surf.Resources().Textures.Update(h, desc)
}
func (v *View) DeleteTexture(h gpu.TextureHandle) bool {
	return v != nil && v.surf != nil && v.surf.Resources().Textures.DeleteHandle(h)
}
func (v *View) UploadImage(w, h int, rgba []byte) (gpu.ImageHandle, bool) {
	if v == nil || v.surf == nil || w <= 0 || h <= 0 {
		return gpu.ImageHandle{}, false
	}
	return v.surf.Resources().Images.AllocHandle(w, h, w*4, igpu.FormatRGBA8Premul, rgba)
}
func (v *View) DeleteImage(h gpu.ImageHandle) bool {
	return v != nil && v.surf != nil && v.surf.Resources().Images.RemoveHandle(h)
}

func (c *Ctx) viewOrNil() *View {
	if c == nil {
		return nil
	}
	return c.v
}
func (c *Ctx) RegisterMaterial(desc gpu.MaterialDesc) (gpu.MaterialHandle, bool) {
	return c.viewOrNil().RegisterMaterial(desc)
}
func (c *Ctx) UpdateMaterial(h gpu.MaterialHandle, desc gpu.MaterialDesc) (gpu.MaterialHandle, bool) {
	return c.viewOrNil().UpdateMaterial(h, desc)
}
func (c *Ctx) DeleteMaterial(h gpu.MaterialHandle) bool { return c.viewOrNil().DeleteMaterial(h) }
func (c *Ctx) RegisterTexture(desc gpu.ExternalTextureDesc) (gpu.TextureHandle, bool) {
	return c.viewOrNil().RegisterTexture(desc)
}
func (c *Ctx) UpdateTexture(h gpu.TextureHandle, desc gpu.ExternalTextureDesc) (gpu.TextureHandle, bool) {
	return c.viewOrNil().UpdateTexture(h, desc)
}
func (c *Ctx) DeleteTexture(h gpu.TextureHandle) bool { return c.viewOrNil().DeleteTexture(h) }
func (c *Ctx) UploadImage(w, h int, rgba []byte) (gpu.ImageHandle, bool) {
	return c.viewOrNil().UploadImage(w, h, rgba)
}
func (c *Ctx) DeleteImage(h gpu.ImageHandle) bool { return c.viewOrNil().DeleteImage(h) }
