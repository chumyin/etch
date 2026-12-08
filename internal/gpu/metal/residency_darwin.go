//go:build darwin

package metal

import (
	"runtime"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

func markSpareSlotsVolatile(slabs *umaSlabRing, activeSlot int) uint64 {
	var purgeableBytes uint64
	for i := range maxInFlight {
		if i == activeSlot {
			continue
		}
		purgeableBytes += markBufVolatile(&slabs.prims[i])
		purgeableBytes += markBufVolatile(&slabs.layers[i])
		purgeableBytes += markBufVolatile(&slabs.clips[i])
		purgeableBytes += markBufVolatile(&slabs.params[i])
		purgeableBytes += markBufVolatile(&slabs.brushes[i])
		purgeableBytes += markBufVolatile(&slabs.gradStops[i])
		purgeableBytes += markBufVolatile(&slabs.xforms3D[i])
		purgeableBytes += markBufVolatile(&slabs.curveShapes[i])
		purgeableBytes += markBufVolatile(&slabs.curveSegs[i])
		purgeableBytes += markBufVolatile(&slabs.curveBands[i])
		purgeableBytes += markBufVolatile(&slabs.curveIndices[i])
	}
	return purgeableBytes
}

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
			restoreSlabBuf(&slabs.prims[i], slabs, i)
			restoreSlabBuf(&slabs.layers[i], slabs, i)
			restoreSlabBuf(&slabs.clips[i], slabs, i)
			restoreSlabBuf(&slabs.params[i], slabs, i)
			restoreSlabBuf(&slabs.brushes[i], slabs, i)
			restoreSlabBuf(&slabs.gradStops[i], slabs, i)
			restoreSlabBuf(&slabs.xforms3D[i], slabs, i)
			restoreSlabBuf(&slabs.curveShapes[i], slabs, i)
			restoreSlabBuf(&slabs.curveSegs[i], slabs, i)
			restoreSlabBuf(&slabs.curveBands[i], slabs, i)
			restoreSlabBuf(&slabs.curveIndices[i], slabs, i)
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
		purgeableBytes += markSpareSlotsVolatile(slabs, activeSlot)
		return purgeableBytes, false

	case driver.ResidencyTier1B:
		// Mark spare ring slots and cold (> 60 frames) image textures volatile.
		purgeableBytes += markSpareSlotsVolatile(slabs, activeSlot)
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
			purgeableBytes += markBufVolatile(&slabs.prims[i])
			purgeableBytes += markBufVolatile(&slabs.layers[i])
			purgeableBytes += markBufVolatile(&slabs.clips[i])
			purgeableBytes += markBufVolatile(&slabs.params[i])
			purgeableBytes += markBufVolatile(&slabs.brushes[i])
			purgeableBytes += markBufVolatile(&slabs.gradStops[i])
			purgeableBytes += markBufVolatile(&slabs.xforms3D[i])
			purgeableBytes += markBufVolatile(&slabs.curveShapes[i])
			purgeableBytes += markBufVolatile(&slabs.curveSegs[i])
			purgeableBytes += markBufVolatile(&slabs.curveBands[i])
			purgeableBytes += markBufVolatile(&slabs.curveIndices[i])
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
			purgeableBytes += trimOrMarkVolatile(&slabs.prims[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.layers[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.clips[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.params[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.brushes[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.gradStops[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.xforms3D[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.curveShapes[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.curveSegs[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.curveBands[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(&slabs.curveIndices[i], slabs, i)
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

func trimOrMarkVolatile(b *umaBuffer, slabs *umaSlabRing, slot int) uint64 {
	if b.buf == 0 {
		return 0
	}
	if b.capBytes > maxIdleStagingBytes {
		b.destroy()
		slabs.invalidateSlot(slot)
		return 0
	}
	return markBufVolatile(b)
}

func markBufVolatile(b *umaBuffer) uint64 {
	if b.buf == 0 {
		return 0
	}
	if !b.volatile {
		msg1(b.buf, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
		b.volatile = true
	}
	return b.capBytes
}

func restoreSlabBuf(b *umaBuffer, slabs *umaSlabRing, slot int) {
	if b.buf == 0 || !b.volatile {
		return
	}
	b.volatile = false
	prev := msg1(b.buf, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
	if uint64(prev) == mtlPurgeableStateEmpty {
		b.destroy()
		slabs.invalidateSlot(slot)
	}
}
