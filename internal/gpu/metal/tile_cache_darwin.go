//go:build darwin

package metal

import (
	"math"
	"runtime"
	"sort"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

const (
	tileSizePx     = 512
	maxCachedTiles = 24
)

type tileKey struct {
	layerID scene.LayerID
	tx, ty  int32
}

type cachedTile struct {
	key       tileKey
	tex       id
	lastFrame uint64
	volatile  bool
}

type layerTrack struct {
	lastScrollX  float32
	lastScrollY  float32
	scrollFrames uint32
}

type activeTileLayer struct {
	desc        *scene.CachedLayerDesc
	tx0, tx1    int32
	ty0, ty1    int32
	vpAlignedX  float32
	vpAlignedY  float32
	curDX       float32
	curDY       float32
	tileDIP     float32
}

type tileRenderJob struct {
	tile      *cachedTile
	layer     activeTileLayer
	originX   float32
	originY   float32
	drawStart uint32
	drawCount uint32
}

type tileCache struct {
	entries      map[tileKey]*cachedTile
	layers       map[scene.LayerID]*layerTrack
	rpd          id
	colorAtt     id
	curTex       id
	scale        float32
	lastStoreVer uint64
	hits         uint64
	misses       uint64
	frame        uint64
	active       []activeTileLayer
	jobs         []tileRenderJob
	drawIdsHost  []uint32
	clipsHost    []scene.ClipNode
}

func (tc *tileCache) ensureInit() {
	if tc.entries == nil {
		tc.entries = make(map[tileKey]*cachedTile, maxCachedTiles)
		tc.layers = make(map[scene.LayerID]*layerTrack, 8)
	}
}

func (tc *tileCache) stats() (hits, misses uint64, activeTiles int) {
	return tc.hits, tc.misses, len(tc.entries)
}

func (tc *tileCache) invalidateLayer(rs *residencySet, layerID scene.LayerID) {
	for k, ent := range tc.entries {
		if k.layerID == layerID {
			rs.releaseTex(ent.tex)
			delete(tc.entries, k)
		}
	}
}

func (tc *tileCache) invalidateAll(rs *residencySet) {
	for k, ent := range tc.entries {
		rs.releaseTex(ent.tex)
		delete(tc.entries, k)
	}
}

func (tc *tileCache) evictLRU(rs *residencySet) {
	var oldestKey tileKey
	var oldest *cachedTile
	for k, ent := range tc.entries {
		if oldest == nil || ent.lastFrame < oldest.lastFrame {
			oldestKey = k
			oldest = ent
		}
	}
	if oldest != nil {
		rs.releaseTex(oldest.tex)
		delete(tc.entries, oldestKey)
	}
}

func (tc *tileCache) applyResidency(tier driver.ResidencyTier, rs *residencySet) {
	if len(tc.entries) == 0 {
		return
	}
	if tier >= driver.ResidencyTier1B {
		tc.invalidateAll(rs)
		return
	}
	wantVol := tier == driver.ResidencyTier1A
	for k, ent := range tc.entries {
		if ent.tex == 0 {
			continue
		}
		if purged := setVolatile(ent.tex, &ent.volatile, wantVol); !wantVol && purged {
			rs.releaseTex(ent.tex)
			delete(tc.entries, k)
		}
	}
}

func (tc *tileCache) destroy(rs *residencySet) {
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	tc.invalidateAll(rs)
	if tc.colorAtt != 0 {
		msg1(tc.colorAtt, selSetTexture, 0)
		tc.curTex = 0
	}
	releaseObj(tc.rpd)
	tc.rpd, tc.colorAtt = 0, 0
	clear(tc.layers)
}

func (tc *tileCache) beginTilePass(cmd, tex id) id {
	if tc.rpd == 0 {
		tc.rpd = msg0(msg0(id(clsMTLRenderPassDescriptor), selAlloc), selInit)
		tc.colorAtt = allocPassAtt(tc.rpd, 0, mtlStoreActionStore)
		msg1(tc.colorAtt, selSetLoadAction, uintptr(mtlLoadActionClear))
		setClearColor(tc.colorAtt, 0, 0, 0, 0)
	}
	if tc.curTex != tex {
		msg1(tc.colorAtt, selSetTexture, uintptr(tex))
		tc.curTex = tex
	}
	re := msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(tc.rpd))
	setViewport(re, mtlViewport{Width: tileSizePx, Height: tileSizePx, ZFar: 1.0})
	return re
}

func layerScrollOffset(sc *scene.GPUScene, L *scene.CachedLayerDesc) (dx, dy float32, pureTrans bool) {
	dx, dy = -L.ScrollX, -L.ScrollY
	if L.XFIdx == 0 || int(L.XFIdx) >= len(sc.Transforms) {
		return dx, dy, true
	}
	xf := sc.Transforms[L.XFIdx]
	if xf.IsPersp != 0 || xf.IsAxisAligned == 0 || math.Abs(float64(xf.H[0][0]-1)) > 1e-4 || math.Abs(float64(xf.H[1][1]-1)) > 1e-4 {
		return 0, 0, false
	}
	return xf.H[0][3], xf.H[1][3], true
}

func (tc *tileCache) prepareAndRender(r *Renderer, cmd id, sc *scene.GPUScene, slot *frameSlot, psos *corePSOs, vpW, vpH, scale float32, nItems, nSpans uint32, stats *gpu.FrameStats) {
	tc.active = tc.active[:0]
	tc.jobs = tc.jobs[:0]
	if len(sc.CachedLayers) == 0 || len(sc.LayerOps) > 0 || r.hasCustomItems || scale <= 0 {
		return
	}
	tc.ensureInit()
	tc.frame++
	if tc.scale != scale {
		tc.invalidateAll(r.resSet)
		tc.scale = scale
	}

	tileDIP := float32(tileSizePx) / scale
	storeChanged := sc.StoreVersion == 0 || sc.StoreVersion != tc.lastStoreVer
	tc.lastStoreVer = sc.StoreVersion

	for i := range sc.CachedLayers {
		L := &sc.CachedLayers[i]
		curDX, curDY, pureTrans := layerScrollOffset(sc, L)
		if !pureTrans {
			continue
		}
		lt := tc.layers[L.LayerID]
		if lt == nil {
			lt = &layerTrack{lastScrollX: curDX, lastScrollY: curDY}
			tc.layers[L.LayerID] = lt
		} else if lt.lastScrollX != curDX || lt.lastScrollY != curDY {
			lt.lastScrollX, lt.lastScrollY = curDX, curDY
			lt.scrollFrames++
		}

		if storeChanged && L.TileDirty {
			if len(L.DirtyRects) == 0 {
				tc.invalidateLayer(r.resSet, L.LayerID)
				lt.scrollFrames = 0
			} else {
				vpAlignedX := float32(math.Round(float64(L.ViewportRect.X)*float64(scale))) / scale
				vpAlignedY := float32(math.Round(float64(L.ViewportRect.Y)*float64(scale))) / scale
				sx, sy := -curDX, -curDY
				for k, ent := range tc.entries {
					if k.layerID != L.LayerID {
						continue
					}
					screenRect := geom.RectF{
						X: float64(vpAlignedX + float32(k.tx)*tileDIP - sx),
						Y: float64(vpAlignedY + float32(k.ty)*tileDIP - sy),
						W: float64(tileDIP),
						H: float64(tileDIP),
					}
					for _, dr := range L.DirtyRects {
						if rectsOverlap(screenRect, dr) {
							r.resSet.releaseTex(ent.tex)
							delete(tc.entries, k)
							break
						}
					}
				}
			}
		}

		if L.HasBackdrop || L.ItemCount < 64 || lt.scrollFrames < 2 || L.ViewportRect.W <= 0 || L.ViewportRect.H <= 0 {
			continue
		}
		if L.ContentH <= float32(L.ViewportRect.H)*1.25 && L.ContentW <= float32(L.ViewportRect.W)*1.25 {
			continue
		}
		if L.ClipIdx >= 0 {
			if int(L.ClipIdx) >= len(sc.Clips) {
				continue
			}
			cn := sc.Clips[L.ClipIdx]
			if cn.ParentIdx != scene.ClipNone || cn.Flags&uint32(scene.ClipFlagAxisRect) == 0 {
				continue
			}
		}

		vpAlignedX := float32(math.Round(float64(L.ViewportRect.X)*float64(scale))) / scale
		vpAlignedY := float32(math.Round(float64(L.ViewportRect.Y)*float64(scale))) / scale
		sx, sy := -curDX, -curDY
		tx0 := int32(math.Floor(float64(sx / tileDIP)))
		ty0 := int32(math.Floor(float64(sy / tileDIP)))
		tx1 := int32(math.Ceil(float64((sx + float32(L.ViewportRect.W)) / tileDIP)))
		ty1 := int32(math.Ceil(float64((sy + float32(L.ViewportRect.H)) / tileDIP)))
		if tx1 <= tx0 || ty1 <= ty0 || (tx1-tx0)*(ty1-ty0) > maxCachedTiles {
			continue
		}
		tc.active = append(tc.active, activeTileLayer{
			desc:       L,
			tx0:        tx0,
			tx1:        tx1,
			ty0:        ty0,
			ty1:        ty1,
			vpAlignedX: vpAlignedX,
			vpAlignedY: vpAlignedY,
			curDX:      curDX,
			curDY:      curDY,
			tileDIP:    tileDIP,
		})
	}
	if len(tc.active) == 0 {
		return
	}

	tc.drawIdsHost = tc.drawIdsHost[:0]
	maxItem := uint32(min(len(sc.Items), len(sc.Bounds)))
	for _, al := range tc.active {
		iStart := min(al.desc.ItemStart, maxItem)
		iEnd := min(al.desc.ItemStart+al.desc.ItemCount, maxItem)
		for ty := al.ty0; ty < al.ty1; ty++ {
			for tx := al.tx0; tx < al.tx1; tx++ {
				k := tileKey{layerID: al.desc.LayerID, tx: tx, ty: ty}
				ent := tc.entries[k]
				if ent != nil && ent.tex != 0 {
					if ent.volatile && setVolatile(ent.tex, &ent.volatile, false) {
						r.resSet.releaseTex(ent.tex)
						delete(tc.entries, k)
						ent = nil
					} else {
						ent.lastFrame = tc.frame
						tc.hits++
						continue
					}
				}
				tc.misses++
				if len(tc.entries) >= maxCachedTiles {
					tc.evictLRU(r.resSet)
				}
				tex := createTexture2DWithSwizzle(r.dev.mtlDev, r.pixelFmt, tileSizePx, tileSizePx, mtlStorageModePrivate, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead, 0)
				if tex == 0 {
					continue
				}
				r.resSet.add(tex)
				ent = &cachedTile{key: k, tex: tex, lastFrame: tc.frame}
				tc.entries[k] = ent

				cX0 := al.vpAlignedX + float32(tx)*al.tileDIP
				cY0 := al.vpAlignedY + float32(ty)*al.tileDIP
				cX1, cY1 := cX0+al.tileDIP, cY0+al.tileDIP
				tileScreenX, tileScreenY := cX0+al.curDX, cY0+al.curDY
				tileScreen := geom.RectF{X: float64(tileScreenX), Y: float64(tileScreenY), W: float64(al.tileDIP), H: float64(al.tileDIP)}

				// 16-byte align each job's slice inside drawIdsHost for Metal buffer offset binding.
				for len(tc.drawIdsHost)&3 != 0 {
					tc.drawIdsHost = append(tc.drawIdsHost, 0)
				}
				drawStart := uint32(len(tc.drawIdsHost))
				for idx := iStart; idx < iEnd; idx++ {
					cb := sc.Bounds[idx]
					if cb.LX1 <= cb.LX0 || cb.LY1 <= cb.LY0 {
						continue
					}
					xfIdx, _ := scene.UnpackXFFlags(cb.XFFlags)
					if xfIdx == al.desc.XFIdx {
						if cb.LX1 <= cX0-2 || cb.LX0 >= cX1+2 || cb.LY1 <= cY0-2 || cb.LY0 >= cY1+2 {
							continue
						}
					} else if int(xfIdx) < len(sc.Transforms) {
						if sr, ok := scene.ProjectRectH(sc.Transforms[xfIdx], geom.RectF{X: float64(cb.LX0), Y: float64(cb.LY0), W: float64(cb.LX1 - cb.LX0), H: float64(cb.LY1 - cb.LY0)}); !ok || !rectsOverlap(sr, tileScreen) {
							continue
						}
					}
					instCnt := max(cb.GlyphCount, 1)
					for g := uint32(0); g < instCnt; g++ {
						tc.drawIdsHost = append(tc.drawIdsHost, idx|(g<<20))
					}
				}
				drawCount := uint32(len(tc.drawIdsHost)) - drawStart
				tc.jobs = append(tc.jobs, tileRenderJob{
					tile:      ent,
					layer:     al,
					originX:   tileScreenX,
					originY:   tileScreenY,
					drawStart: drawStart,
					drawCount: drawCount,
				})
			}
		}
	}
	if len(tc.jobs) == 0 {
		return
	}

	tc.clipsHost = append(tc.clipsHost[:0], sc.Clips...)
	for _, al := range tc.active {
		if al.desc.ClipIdx >= 0 && int(al.desc.ClipIdx) < len(tc.clipsHost) {
			tc.clipsHost[al.desc.ClipIdx].Rect = [4]float32{-1e6, -1e6, 2e6, 2e6}
		}
	}
	uploadSlice(r.dev.mtlDev, r.resSet, &slot.tileClips, tc.clipsHost)
	uploadSlice(r.dev.mtlDev, r.resSet, &slot.tileDrawIds, tc.drawIdsHost)
	r.resSet.commit()

	for i := range tc.jobs {
		jb := &tc.jobs[i]
		re := tc.beginTilePass(cmd, jb.tile.tex)
		if r.waitCompute {
			msg2(re, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
		}
		if jb.drawCount > 0 {
			r.bindAllMainResources(re, slot)
			msg3(re, selSetVertexBufferOffsetAtIndex, uintptr(slot.tileClips.buf), 0, 8)
			msg3(re, selSetFragmentBufferOffsetAtIndex, uintptr(slot.tileClips.buf), 0, 2)
			msg3(re, selSetVertexBufferOffsetAtIndex, uintptr(slot.tileDrawIds.buf), uintptr(jb.drawStart)*4, 5)
			uni := frameUniformsGPU{
				ItemCount:     nItems,
				SpanCount:     nSpans,
				VPW:           vpW,
				VPH:           vpH,
				Scale:         scale,
				OriginX:       jb.originX,
				OriginY:       jb.originY,
				TargetW:       jb.layer.tileDIP,
				TargetH:       jb.layer.tileDIP,
				BackdropCount: r.backdropCount,
			}
			msg3(re, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&uni)), unsafe.Sizeof(uni), 6)
			msg3(re, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&uni)), unsafe.Sizeof(uni), 14)
			msg1(re, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
			msg1(re, selSetRenderPipelineState, uintptr(psos.unifiedNoDepth))
			msg5(re, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, uintptr(jb.drawCount), 0)
			stats.Draws++
		}
		msg0(re, selEndEncoding)
	}
}

func (tc *tileCache) compositeLayer(r *Renderer, re id, blitPSO id, al *activeTileLayer, clipScissor [4]int, stats *gpu.FrameStats) {
	if blitPSO == 0 || clipScissor[2] <= clipScissor[0] || clipScissor[3] <= clipScissor[1] {
		return
	}
	setScissorBounds(re, clipScissor[0], clipScissor[1], clipScissor[2], clipScissor[3])
	msg1(re, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
	msg1(re, selSetRenderPipelineState, uintptr(blitPSO))
	for ty := al.ty0; ty < al.ty1; ty++ {
		for tx := al.tx0; tx < al.tx1; tx++ {
			ent := tc.entries[tileKey{layerID: al.desc.LayerID, tx: tx, ty: ty}]
			if ent == nil || ent.tex == 0 {
				continue
			}
			if !r.dev.hasResidencySet {
				r.resSet.useRenderResource(re, ent.tex, mtlResourceUsageRead)
			}
			msg2(re, selSetFragmentTextureAtIndex, uintptr(ent.tex), 0)
			pxX := (al.vpAlignedX + float32(tx)*al.tileDIP + al.curDX) * r.scale
			pxY := (al.vpAlignedY + float32(ty)*al.tileDIP + al.curDY) * r.scale
			r.binds.gop = groupOpUniformsGPU{
				Rect:      [4]float32{pxX, pxY, tileSizePx, tileSizePx},
				AtlasRect: [4]float32{0, 0, tileSizePx, tileSizePx},
				VPW:       float32(r.width),
				VPH:       float32(r.height),
				Alpha:     1,
			}
			msg3(re, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.gop)), unsafe.Sizeof(r.binds.gop), 15)
			msg3(re, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.gop)), unsafe.Sizeof(r.binds.gop), 15)
			msg5(re, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, 1, 0)
			stats.Draws++
		}
	}
}

func (tc *tileCache) itemCovered(itemIdx uint32) bool {
	for i := range tc.active {
		L := tc.active[i].desc
		if itemIdx >= L.ItemStart && itemIdx < L.ItemStart+L.ItemCount {
			return true
		}
	}
	return false
}

func (tc *tileCache) filterDrawList(dl *scene.CPUDrawList) {
	if len(tc.active) == 0 || dl == nil {
		return
	}
	if len(dl.Spans) > 0 {
		out := 0
		for s := range dl.Spans {
			sp := &dl.Spans[s]
			start := int(sp.OpaqueStart)
			end := min(start+int(sp.OpaqueCount), len(dl.OpaqueIndices))
			newStart := out
			for i := start; i < end; i++ {
				idx := dl.OpaqueIndices[i]
				if !tc.itemCovered(idx & 0xFFFFF) {
					dl.OpaqueIndices[out] = idx
					out++
				}
			}
			sp.OpaqueStart = uint32(newStart)
			sp.OpaqueCount = uint32(out - newStart)
		}
		dl.OpaqueIndices = dl.OpaqueIndices[:out]
	} else {
		opq := dl.OpaqueIndices[:0]
		for _, idx := range dl.OpaqueIndices {
			if !tc.itemCovered(idx & 0xFFFFF) {
				opq = append(opq, idx)
			}
		}
		dl.OpaqueIndices = opq
	}
	// Sort active layers by ItemStart ascending once for clean split drawing.
	sort.Slice(tc.active, func(i, j int) bool {
		return tc.active[i].desc.ItemStart < tc.active[j].desc.ItemStart
	})
}

func rectsOverlap(a, b geom.RectF) bool {
	return a.W > 0 && a.H > 0 && b.W > 0 && b.H > 0 &&
		a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}
