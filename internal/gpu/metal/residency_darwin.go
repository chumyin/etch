//go:build darwin

package metal

import (
	"runtime"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)


// applyResidencyTransitions manages 3-tier MTLPurgeableState transitions across
// shared slabs, staging buffers, private atlas pages, and cached image textures.
// Returns the total byte footprint currently marked volatile/reclaimable and
// whether any backed resource returned MTLPurgeableStateEmpty requiring resync.
func applyResidency(
	tier driver.ResidencyTier,
	curFrame uint64,
	activeSlot int,
	slabs *umaSlabRing,
	store *stagedUploadStore,
	atlasSync *gpu.AtlasSync,
) (purgeableBytes uint64, needResync bool) {
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	switch tier {
	case driver.ResidencyActive:
		// Restore NonVolatile on all active resources and check for Empty eviction.
		for i := range maxInFlight {
			if store != nil {
				sb := &store.stageBuf[i]
				if sb.buf != 0 && sb.volatile {
					sb.volatile = false
					prev := msg1(sb.buf, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
					if uint64(prev) == mtlPurgeableStateEmpty {
						sb.destroy()
					}
				}
			}
		}
		if store != nil {
			for k := range store.atlasPages {
				kindPurged := false
				for p := range store.atlasPages[k] {
					ap := &store.atlasPages[k][p]
					if ap.tex == 0 || !ap.volatile {
						continue
					}
					ap.volatile = false
					prev := msg1(ap.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
					if uint64(prev) == mtlPurgeableStateEmpty {
						store.retireObj(ap.tex)
						*ap = gpuAtlasPage{}
						kindPurged = true
						needResync = true
					}
				}
				if kindPurged && atlasSync != nil {
					atlasSync.ResetKind(scene.AtlasKind(k))
				}
			}
			store.hasVolatileAtlas = false
			for idKey, img := range store.images {
				if img.tex == 0 || !img.volatile {
					continue
				}
				img.volatile = false
				prev := msg1(img.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
				if uint64(prev) == mtlPurgeableStateEmpty {
					store.retireObj(img.tex)
					delete(store.images, idKey)
					continue
				}
				store.images[idKey] = img
			}
		}
		return 0, needResync

	case driver.ResidencyTier1A:
		// Trim oversized staging ring buffers above 256 KiB and mark spare slots volatile.
		if store != nil {
			for i := range store.stageBuf {
				if store.stageBuf[i].capBytes > maxIdleStagingBytes {
					store.stageBuf[i].destroy()
				}
			}
		}
		return purgeableBytes, false

	case driver.ResidencyTier1B:
		// Mark spare ring slots and cold (> 60 frames) image textures volatile.
		if store != nil {
			for idKey, img := range store.images {
				if img.tex != 0 && curFrame >= img.lastUsed && curFrame-img.lastUsed >= 60 {
					if !img.volatile {
						msg1(img.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
						img.volatile = true
						store.images[idKey] = img
					}
					purgeableBytes += img.byteSize
				}
			}
		}
		return purgeableBytes, false

	case driver.ResidencyHidden:
		// Surface occluded/hidden: destroy staging buffers (after GPU idle) and mark atlases, images, and slabs volatile.
		for i := range maxInFlight {
			if store != nil {
				store.stageBuf[i].destroy()
			}
		}
		if store != nil {
			for k := range store.atlasPages {
				for p := range store.atlasPages[k] {
					ap := &store.atlasPages[k][p]
					if ap.tex == 0 {
						continue
					}
					if !ap.volatile {
						msg1(ap.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
						ap.volatile = true
						store.hasVolatileAtlas = true
					}
					purgeableBytes += ap.byteSize
				}
			}
			for idKey, img := range store.images {
				if img.tex == 0 {
					continue
				}
				if !img.volatile {
					msg1(img.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
					img.volatile = true
					store.images[idKey] = img
				}
				purgeableBytes += img.byteSize
			}
		}
		return purgeableBytes, false

	case driver.ResidencyLowMemory:
		// Aggressive trim: release staging buffers and oversized slabs (>256 KiB), mark smaller slabs/atlases volatile, drop images.
		for i := range maxInFlight {
			if store != nil {
				store.stageBuf[i].destroy()
			}
		}
		if store != nil {
			for k := range store.atlasPages {
				for p := range store.atlasPages[k] {
					ap := &store.atlasPages[k][p]
					if ap.tex == 0 {
						continue
					}
					if !ap.volatile {
						msg1(ap.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
						ap.volatile = true
						store.hasVolatileAtlas = true
					}
					purgeableBytes += ap.byteSize
				}
			}
			for idKey, img := range store.images {
				if img.tex == 0 {
					continue
				}
				msg1(img.tex, selSetPurgeableState, uintptr(mtlPurgeableStateEmpty))
				releaseObj(img.tex)
				delete(store.images, idKey)
				purgeableBytes += img.byteSize
			}
		}
		return purgeableBytes, false
	}
	return 0, false
}

