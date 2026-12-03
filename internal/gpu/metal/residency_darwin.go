//go:build darwin

package metal

import (
	"runtime"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/platform"
)

// applyResidencyTransitions manages 3-tier MTLPurgeableState transitions across
// shared slabs, staging buffers, private atlas pages, and cached image textures.
// Returns the total byte footprint currently marked volatile/reclaimable and
// whether any backed resource returned MTLPurgeableStateEmpty requiring resync.
func applyResidency(
	cs *callScratch,
	tier platform.ResidencyTier,
	curFrame uint64,
	activeSlot int,
	slabs *umaSlabRing,
	store *stagedUploadStore,
	atlasSync *gpu.AtlasSync,
) (purgeableBytes uint64, needResync bool) {
	runtime.LockOSThread()
	pool := cs.poolPush()
	defer runtime.UnlockOSThread()
	defer cs.poolPop(pool)

	switch tier {
	case platform.ResidencyActive:
		// Restore NonVolatile on all active resources and check for Empty eviction.
		for i := range maxInFlight {
			restoreSlabBuf(cs, &slabs.prims[i], slabs, i)
			restoreSlabBuf(cs, &slabs.layers[i], slabs, i)
			restoreSlabBuf(cs, &slabs.clips[i], slabs, i)
			restoreSlabBuf(cs, &slabs.params[i], slabs, i)
			restoreSlabBuf(cs, &slabs.brushes[i], slabs, i)
			restoreSlabBuf(cs, &slabs.gradStops[i], slabs, i)
			restoreSlabBuf(cs, &slabs.xforms3D[i], slabs, i)
			restoreSlabBuf(cs, &slabs.curveShapes[i], slabs, i)
			restoreSlabBuf(cs, &slabs.curveSegs[i], slabs, i)
			restoreSlabBuf(cs, &slabs.curveBands[i], slabs, i)
			restoreSlabBuf(cs, &slabs.curveIndices[i], slabs, i)
			if store != nil {
				sb := &store.stageBuf[i]
				if sb.buf != 0 && sb.volatile {
					sb.volatile = false
					prev := cs.msg1(sb.buf, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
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
					prev := cs.msg1(ap.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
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
				prev := cs.msg1(img.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
				if uint64(prev) == mtlPurgeableStateEmpty {
					store.retireObj(img.tex)
					delete(store.images, idKey)
					continue
				}
				store.images[idKey] = img
			}
		}
		return 0, needResync

	case platform.ResidencyTier1A:
		// Trim oversized staging ring buffers above 4 MiB back to 0 so next frame allocates baseline 1 MiB.
		if store != nil {
			for i := range store.stageBuf {
				if store.stageBuf[i].capBytes > maxIdleStagingBytes {
					store.stageBuf[i].destroy()
				}
			}
		}
		return 0, false

	case platform.ResidencyTier1B:
		// Mark spare ring slots and cold (> 60 frames) image textures volatile.
		for i := range maxInFlight {
			if i == activeSlot {
				continue
			}
			purgeableBytes += markBufVolatile(cs, &slabs.prims[i])
			purgeableBytes += markBufVolatile(cs, &slabs.layers[i])
			purgeableBytes += markBufVolatile(cs, &slabs.clips[i])
			purgeableBytes += markBufVolatile(cs, &slabs.params[i])
			purgeableBytes += markBufVolatile(cs, &slabs.brushes[i])
			purgeableBytes += markBufVolatile(cs, &slabs.gradStops[i])
			purgeableBytes += markBufVolatile(cs, &slabs.xforms3D[i])
			purgeableBytes += markBufVolatile(cs, &slabs.curveShapes[i])
			purgeableBytes += markBufVolatile(cs, &slabs.curveSegs[i])
			purgeableBytes += markBufVolatile(cs, &slabs.curveBands[i])
			purgeableBytes += markBufVolatile(cs, &slabs.curveIndices[i])
		}
		if store != nil {
			for idKey, img := range store.images {
				if img.tex != 0 && curFrame >= img.lastUsed && curFrame-img.lastUsed >= 60 {
					if !img.volatile {
						cs.msg1(img.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
						img.volatile = true
						store.images[idKey] = img
					}
					purgeableBytes += img.byteSize
				}
			}
		}
		return purgeableBytes, false

	case platform.ResidencyHidden:
		// Surface occluded/hidden: destroy staging buffers (after GPU idle) and mark atlases, images, and slabs volatile.
		for i := range maxInFlight {
			if store != nil {
				store.stageBuf[i].destroy()
			}
			purgeableBytes += markBufVolatile(cs, &slabs.prims[i])
			purgeableBytes += markBufVolatile(cs, &slabs.layers[i])
			purgeableBytes += markBufVolatile(cs, &slabs.clips[i])
			purgeableBytes += markBufVolatile(cs, &slabs.params[i])
			purgeableBytes += markBufVolatile(cs, &slabs.brushes[i])
			purgeableBytes += markBufVolatile(cs, &slabs.gradStops[i])
			purgeableBytes += markBufVolatile(cs, &slabs.xforms3D[i])
			purgeableBytes += markBufVolatile(cs, &slabs.curveShapes[i])
			purgeableBytes += markBufVolatile(cs, &slabs.curveSegs[i])
			purgeableBytes += markBufVolatile(cs, &slabs.curveBands[i])
			purgeableBytes += markBufVolatile(cs, &slabs.curveIndices[i])
		}
		if store != nil {
			for k := range store.atlasPages {
				for p := range store.atlasPages[k] {
					ap := &store.atlasPages[k][p]
					if ap.tex == 0 {
						continue
					}
					if !ap.volatile {
						cs.msg1(ap.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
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
					cs.msg1(img.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
					img.volatile = true
					store.images[idKey] = img
				}
				purgeableBytes += img.byteSize
			}
		}
		return purgeableBytes, false

	case platform.ResidencyLowMemory:
		// Aggressive trim: release staging buffers and oversized slabs (>256 KiB), mark smaller slabs/atlases volatile, drop images.
		for i := range maxInFlight {
			if store != nil {
				store.stageBuf[i].destroy()
			}
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.prims[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.layers[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.clips[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.params[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.brushes[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.gradStops[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.xforms3D[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.curveShapes[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.curveSegs[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.curveBands[i], slabs, i)
			purgeableBytes += trimOrMarkVolatile(cs, &slabs.curveIndices[i], slabs, i)
		}
		if store != nil {
			for k := range store.atlasPages {
				for p := range store.atlasPages[k] {
					ap := &store.atlasPages[k][p]
					if ap.tex == 0 {
						continue
					}
					if !ap.volatile {
						cs.msg1(ap.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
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
				cs.msg1(img.tex, selSetPurgeableState, uintptr(mtlPurgeableStateEmpty))
				cs.releaseObj(img.tex)
				delete(store.images, idKey)
				purgeableBytes += img.byteSize
			}
		}
		return purgeableBytes, false
	}
	return 0, false
}

func trimOrMarkVolatile(cs *callScratch, b *umaBuffer, slabs *umaSlabRing, slot int) uint64 {
	if b.buf == 0 {
		return 0
	}
	if b.capBytes > maxIdleStagingBytes {
		b.destroy()
		slabs.invalidateSlot(slot)
		return 0
	}
	return markBufVolatile(cs, b)
}

func markBufVolatile(cs *callScratch, b *umaBuffer) uint64 {
	if b.buf == 0 {
		return 0
	}
	if !b.volatile {
		cs.msg1(b.buf, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
		b.volatile = true
	}
	return b.capBytes
}

func restoreSlabBuf(cs *callScratch, b *umaBuffer, slabs *umaSlabRing, slot int) {
	if b.buf == 0 || !b.volatile {
		return
	}
	b.volatile = false
	prev := cs.msg1(b.buf, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
	if uint64(prev) == mtlPurgeableStateEmpty {
		b.destroy()
		slabs.invalidateSlot(slot)
	}
}
