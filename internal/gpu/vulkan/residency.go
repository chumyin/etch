//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import "github.com/ekesti/etch/gfx/gpu"

func applyResidency(d *Device, tier gpu.ResidencyTier, curFrame uint64, store *vkUploadStore, atlasSync *gpu.AtlasSync, waitIdle func()) uint64 {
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
	if tier >= gpu.ResidencyHidden {
		for slot := range maxInFlight {
			if len(store.retiredTexs[slot]) > 0 || len(store.retiredBufs[slot]) > 0 {
				ensureWait()
				store.drainSlot(slot)
			}
		}
	}
	ageLimit := [2]uint64{60, 15}[bool2Int(tier == gpu.ResidencyHidden)]
	for idKey, img := range store.images {
		if img.img != 0 && (tier == gpu.ResidencyLowMemory || (curFrame >= img.lastUsed && curFrame-img.lastUsed >= ageLimit)) {
			ensureWait()
			released += img.byteSize
			d.destroyTexture(&img)
			delete(store.images, idKey)
		}
	}
	if tier == gpu.ResidencyLowMemory {
		for k := range store.atlasPages {
			for p := range store.atlasPages[k] {
				if ap := &store.atlasPages[k][p]; ap.img != 0 {
					ensureWait()
					released += ap.byteSize
					d.destroyTexture(ap)
				}
			}
		}
		if atlasSync != nil {
			atlasSync.Reset()
		}
	}
	return released
}
