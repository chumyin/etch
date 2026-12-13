//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import "github.com/ekesti/etch/internal/gfx/gpu"

func applyResidency(d *Device, tier gpu.ResidencyTier, curFrame uint64, store *vkUploadStore, atlasSync *gpu.AtlasSync, waitIdle func(), releaseTransients func() uint64) uint64 {
	if tier == gpu.ResidencyActive || store == nil {
		return 0
	}
	var released uint64
	waited := false
	ensureWait := func() {
		if !waited && waitIdle != nil {
			waitIdle()
			waited = true
		}
	}
	limit := uint64(bool2Int(tier < gpu.ResidencyHidden)) * maxIdleStagingBytes
	for i := range store.stageBuf {
		if store.stageBuf[i].capBytes > limit {
			ensureWait()
			released += store.stageBuf[i].capBytes
			store.stageBuf[i].destroy(d)
		}
	}
	if tier == gpu.ResidencyTier1A {
		return released
	}
	if tier >= gpu.ResidencyTier1B && releaseTransients != nil {
		ensureWait()
		released += releaseTransients()
	}
	if tier >= gpu.ResidencyHidden && (len(store.retiredTexs) > 0 || len(store.retiredBufs) > 0) {
		ensureWait()
		store.drainRetired(0, true)
	}
	ageLimit := [2]uint64{60, 15}[bool2Int(tier == gpu.ResidencyHidden)]
	for idKey, img := range store.images {
		if img.img != 0 && (tier == gpu.ResidencyLowMemory || (curFrame >= img.lastUsed && curFrame-img.lastUsed >= ageLimit)) {
			ensureWait()
			released += img.byteSize
			d.destroyTexture(&img)
			delete(store.images, idKey)
			store.viewGen++
		}
	}
	if tier == gpu.ResidencyLowMemory {
		for k := range store.atlasPages {
			for p := range store.atlasPages[k] {
				if ap := &store.atlasPages[k][p]; ap.img != 0 {
					ensureWait()
					released += ap.byteSize
					d.destroyTexture(ap)
					store.viewGen++
				}
			}
		}
		if atlasSync != nil {
			atlasSync.Reset()
		}
	}
	return released
}
