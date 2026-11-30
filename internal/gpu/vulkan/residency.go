//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
)

// applyResidency performs explicit 3-tier Vulkan device-memory management across
// staging rings, cached decoded images, blur pyramids, and transient attachments.
// Callers must pass synced=true (or let applyResidency wait idle) before freeing
// memory that may still be referenced by submitted command buffers.
func applyResidency(
	d *Device,
	tier platform.ResidencyTier,
	curFrame uint64,
	store *vkUploadStore,
	atlasSync *gpu.AtlasSync,
	waitIdle func(),
) uint64 {
	var releasedBytes uint64
	switch tier {
	case platform.ResidencyActive:
		return 0

	case platform.ResidencyTier1A:
		// Trim oversized staging ring buffers above 256 KiB via explicit vkFreeMemory.
		waited := false
		for i := range store.stageBuf {
			if store.stageBuf[i].capBytes > maxIdleStagingBytes {
				if !waited && waitIdle != nil {
					waitIdle()
					waited = true
				}
				releasedBytes += store.stageBuf[i].capBytes
				store.stageBuf[i].destroy(d)
			}
		}
		return releasedBytes

	case platform.ResidencyTier1B:
		// Free cold (> 60 frames) cached image textures & oversized staging buffers.
		waited := false
		for i := range store.stageBuf {
			if store.stageBuf[i].capBytes > maxIdleStagingBytes {
				if !waited && waitIdle != nil {
					waitIdle()
					waited = true
				}
				releasedBytes += store.stageBuf[i].capBytes
				store.stageBuf[i].destroy(d)
			}
		}
		for idKey, img := range store.images {
			if img.img != 0 && curFrame >= img.lastUsed && curFrame-img.lastUsed >= 60 {
				if !waited && waitIdle != nil {
					waitIdle()
					waited = true
				}
				releasedBytes += img.byteSize
				d.destroyTexture(&img)
				delete(store.images, idKey)
			}
		}
		return releasedBytes

	case platform.ResidencyHidden, platform.ResidencyLowMemory:
		// Surface hidden or low memory: wait for GPU idle and free staging rings,
		// cold images, and on LowMemory all cached image textures & reset atlases.
		if waitIdle != nil {
			waitIdle()
		}
		for i := range store.stageBuf {
			if store.stageBuf[i].capBytes > 0 {
				releasedBytes += store.stageBuf[i].capBytes
				store.stageBuf[i].destroy(d)
			}
		}
		for slot := range maxInFlight {
			store.gcSlot(slot)
		}
		for idKey, img := range store.images {
			if img.img == 0 {
				continue
			}
			if tier == platform.ResidencyLowMemory || curFrame >= img.lastUsed && curFrame-img.lastUsed >= 15 {
				releasedBytes += img.byteSize
				d.destroyTexture(&img)
				delete(store.images, idKey)
			}
		}
		if tier == platform.ResidencyLowMemory {
			for k := range store.atlasPages {
				for p := range store.atlasPages[k] {
					ap := &store.atlasPages[k][p]
					if ap.img != 0 {
						releasedBytes += ap.byteSize
						ds := ap.descSet
						d.destroyTexture(ap)
						*ap = vkTex{descSet: ds}
					}
				}
			}
			if atlasSync != nil {
				atlasSync.Reset()
			}
		}
		return releasedBytes
	}
	return 0
}
