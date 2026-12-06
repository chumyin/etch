//go:build darwin

package metal

import (
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

// Renderer executes scene.FramePlan command streams on Apple Silicon GPUs via
// Metal, supporting both live CAMetalLayer presentation and headless offscreen
// RGBA8 rendering with deterministic Readback.
type Renderer struct {
	dev   *Device
	binds bindScratch

	isOffscreen       bool
	host              driver.RenderHost
	metalLayer        id // CAMetalLayer when presenting to a host view
	pixelFmt          uint64
	wideGamut         bool
	fbOnly            bool
	fbOnlyInit        bool
	fbOnlyHold        int
	seenDrawables     [maxInFlight]id
	seenDrawableSeq   [maxInFlight]uint64
	seenNext          int
	needFullFrame     bool
	offscreenRendered bool

	width  int
	height int
	scale  float32

	slabs     umaSlabRing
	indirect  metalIndirectState
	tileCache metalTileCache
	store     *stagedUploadStore
	atlasSync gpu.AtlasSync

	// Non-atomic per-Renderer PSO cache for r.pixelFmt indexed by [dsIdx][hasClip][psoKind].
	localPSOs [4][2][psoKindCount]id

	// Retained render pass descriptors to avoid per-pass ObjC allocations.
	mainRPD        id
	mainColorAtt   id
	mainDepthAtt   id
	mainStencilAtt id
	mainColorTex   id
	mainColorLoad  uint64
	mainDepthTex   id
	mainStencilTex id

	blurRPD      id
	blurColorAtt id
	blurColorTex id

	// Persistent offscreen color target & readback buffer.
	offscreenTex id
	readbackBuf  umaBuffer

	// Lazy on-chip Memoryless stencil and depth+stencil attachments.
	stencilTex      id
	depthStencilTex id

	// Transient B5 Dual-Kawase backdrop blur mip pyramid textures (released on Hidden+).
	blurMips         [blurPyramidLevels]id
	blurMipsVolatile [blurPyramidLevels]bool

	// Pooled transient render targets & scratch for PassGraph execution.
	passRTs           []mtlPassRT
	progTmpRTs        []mtlPassRT
	passRTIdx         []int
	passDirtyBuf      [1]image.Rectangle
	transientSharpIdx int

	// Triple-buffered in-flight synchronization + off-main-thread drawable prefetch.
	inflightCmds [maxInFlight]id
	fetcher      drawableFetcher
	frameIdx     uint64
	frameSeq     atomic.Uint64
	residency    driver.ResidencyTier

	// Per-frame transient encoding state (heap-owned inside Renderer -> 0 allocs).
	dirtyScratch [32]image.Rectangle
	dirtyRects   []image.Rectangle
	fu           frameUniforms
	bu           blurUniforms
	curCmd       id
	curEnc       id
	curTarget    id
	curDrawable  id
	curSlot      int
	curNeedBlur  bool
	firstSent    bool
	purgeableAmt uint64
	overlay      *metalOverlayState
}

// NewRenderer creates a Metal Renderer bound to host's CAMetalLayer.
func NewRenderer(dev *Device, host driver.RenderHost) (*Renderer, error) {
	runtime.LockOSThread()
	pool := poolPush()
	defer func() {
		poolPop(pool)
		runtime.UnlockOSThread()
	}()

	if dev == nil {
		var err error
		dev, err = SharedDevice()
		if err != nil {
			return nil, err
		}
	}
	if host == nil {
		return nil, fmt.Errorf("metal: RenderHost is nil")
	}

	nat := host.Native()
	layerPtr := nat.MetalLayer
	if layerPtr == 0 {
		return nil, fmt.Errorf("metal: RenderHost does not expose a CAMetalLayer")
	}

	w, h, scale := host.Size()
	if scale <= 0 {
		scale = 1
	}
	physW := max(int(math.Round(w*scale)), 1)
	physH := max(int(math.Round(h*scale)), 1)

	pixelFmt := mtlPixelFormatBGRA8Unorm
	displaySync := uintptr(1)
	if os.Getenv("ETCH_UNCAPPED") == "1" {
		displaySync = 0
	}

	layer := id(layerPtr)
	msg1(layer, selSetDevice, uintptr(dev.mtlDev))
	msg1(layer, selSetPixelFormat, uintptr(pixelFmt))
	msg1(layer, selSetMaximumDrawableCount, 3)
	msg1(layer, selSetDisplaySyncEnabled, displaySync)
	msg1(layer, selSetAllowsNextDrawableTimeout, 1)
	msg1(layer, selSetFramebufferOnly, 1)
	setLayerDrawableSize(layer, float64(physW), float64(physH))

	r := &Renderer{
		dev:               dev,
		isOffscreen:       false,
		host:              host,
		metalLayer:        layer,
		pixelFmt:          pixelFmt,
		wideGamut:         false,
		fbOnly:            true,
		fbOnlyInit:        true,
		needFullFrame:     true,
		width:             physW,
		height:            physH,
		scale:             float32(scale),
		slabs:             newUMASlabRing(dev.mtlDev),
		store:             newRendererUploadStore(dev),
		mainColorLoad:     ^uint64(0),
		transientSharpIdx: -1,
	}
	r.store.queue = dev.queue
	r.store.beforeSharedOverwrite = r.waitAllInFlight
	r.dirtyRects = r.dirtyScratch[:0]
	return r, nil
}

// NewOffscreenRenderer creates a headless Metal Renderer backed by a persistent
// MTLStorageModePrivate RGBA8Unorm render target with Readback parity support.
func NewOffscreenRenderer(dev *Device, width, height int, scale float32) (*Renderer, error) {
	if dev == nil {
		var err error
		dev, err = SharedDevice()
		if err != nil {
			return nil, err
		}
	}
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale <= 0 {
		scale = 1
	}
	r := &Renderer{
		dev:               dev,
		isOffscreen:       true,
		pixelFmt:          mtlPixelFormatRGBA8Unorm,
		needFullFrame:     true,
		width:             width,
		height:            height,
		scale:             scale,
		slabs:             newUMASlabRing(dev.mtlDev),
		store:             newRendererUploadStore(dev),
		mainColorLoad:     ^uint64(0),
		transientSharpIdx: -1,
	}
	r.store.queue = dev.queue
	r.store.beforeSharedOverwrite = r.waitAllInFlight
	r.dirtyRects = r.dirtyScratch[:0]
	r.Resize(width, height, scale)
	return r, nil
}

func newRendererUploadStore(dev *Device) *stagedUploadStore {
	useShared := dev != nil && dev.hasUnifiedMemory && os.Getenv("ETCH_METAL_STAGED_BLIT") != "1"
	var mtlDev id
	if dev != nil {
		mtlDev = dev.mtlDev
	}
	return newStagedUploadStoreWithMode(mtlDev, useShared)
}

// Caps reports capabilities of the Metal backend.
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:           gpu.BackendMetal,
		UnifiedMemory:     r.dev != nil && r.dev.hasUnifiedMemory,
		PartialDamage:     true,
		SubpixelText:      true,
		MemorylessStencil: true,
		BackdropBlur:      true,
		NativeCompositor:  true,
		WideGamut:         r.wideGamut,
		MaxTextureSize:    16384,
		MaxInFlight:       maxInFlight,
		HardwareMSAA:      1,
	}
}

// BufferAge reports the age of the next swapchain drawable or offscreen target.
func (r *Renderer) BufferAge() int {
	if r.needFullFrame {
		return 0
	}
	if r.isOffscreen {
		if r.offscreenRendered && r.offscreenTex != 0 {
			return 1
		}
		return 0
	}
	curSeq := r.frameSeq.Load()
	var minSeq uint64
	for i := range r.seenDrawables {
		if r.seenDrawables[i] == 0 || r.seenDrawableSeq[i] == 0 {
			continue
		}
		seq := r.seenDrawableSeq[i]
		if seq > curSeq {
			continue
		}
		if minSeq == 0 || seq < minSeq {
			minSeq = seq
		}
	}
	if minSeq == 0 {
		return 0
	}
	return int(curSeq-minSeq) + 1
}

// Resize updates render target dimensions and recreates size-dependent attachments.
func (r *Renderer) Resize(width, height int, scale float32) error {
	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale > 0 {
		r.scale = scale
	}
	if width == r.width && height == r.height && (!r.isOffscreen || r.offscreenTex != 0) {
		if !r.isOffscreen && r.metalLayer != 0 {
			r.fetcher.drain()
			setLayerDrawableSize(r.metalLayer, float64(width), float64(height))
		}
		return nil
	}
	if !r.isOffscreen {
		r.fetcher.drain()
	}
	r.waitAllInFlight()
	r.width = width
	r.height = height
	r.seenDrawables = [maxInFlight]id{}
	r.seenDrawableSeq = [maxInFlight]uint64{}
	r.seenNext = 0
	r.needFullFrame = true
	r.offscreenRendered = false

	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.clearPassDescriptorTextures()
	releaseObj(r.stencilTex)
	r.stencilTex = 0
	releaseObj(r.depthStencilTex)
	r.depthStencilTex = 0

	if r.isOffscreen {
		releaseObj(r.offscreenTex)
		r.offscreenTex = createPrivateTexture2D(
			r.dev.mtlDev,
			r.pixelFmt,
			width,
			height,
			mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
		)
	} else if r.metalLayer != 0 {
		setLayerDrawableSize(r.metalLayer, float64(width), float64(height))
	}
	return nil
}

// SetResidency applies tiered MTLPurgeableState transitions across Metal buffers and textures.
func (r *Renderer) SetResidency(tier driver.ResidencyTier) {
	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	r.residency = tier
	if tier != driver.ResidencyActive {
		if !r.isOffscreen {
			r.fetcher.discardAsync()
		}
		r.waitAllInFlight()
	}
	var blurPurgeBytes uint64
	switch tier {
	case driver.ResidencyTier1A, driver.ResidencyTier1B:
		blurPurgeBytes = r.markBlurMipsVolatile() + r.markPassRTsVolatile()
	case driver.ResidencyHidden, driver.ResidencyLowMemory:
		r.releaseBlurPyramid()
		r.releaseAllPassRTs()
		blurPurgeBytes += r.tileCache.purge()
		r.clearPassDescriptorTextures()
		if !r.isOffscreen {
			r.seenDrawables = [maxInFlight]id{}
			r.seenDrawableSeq = [maxInFlight]uint64{}
			r.seenNext = 0
			r.needFullFrame = true
		}
	}
	if tier == driver.ResidencyLowMemory {
		releaseObj(r.stencilTex)
		r.stencilTex = 0
		releaseObj(r.depthStencilTex)
		r.depthStencilTex = 0
		r.indirect.destroy()
		r.readbackBuf.destroy()
		if r.store != nil {
			r.store.drainAllRetired()
		}
	}
	pBytes, needResync := applyResidency(tier, r.frameSeq.Load(), r.curSlot, &r.slabs, r.store, &r.atlasSync)
	if needResync {
		r.needFullFrame = true
	}
	r.purgeableAmt = pBytes + blurPurgeBytes
}

// Destroy waits for idle GPU execution and releases all Renderer-owned Metal resources.
func (r *Renderer) Destroy() {
	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	r.abortFrame()
	if !r.isOffscreen {
		r.fetcher.stop()
	}
	r.waitAllInFlight()
	r.seenDrawables = [maxInFlight]id{}
	r.seenDrawableSeq = [maxInFlight]uint64{}
	r.seenNext = 0
	r.needFullFrame = true
	r.offscreenRendered = false
	releaseObj(r.offscreenTex)
	r.offscreenTex = 0
	releaseObj(r.stencilTex)
	r.stencilTex = 0
	releaseObj(r.depthStencilTex)
	r.depthStencilTex = 0
	releaseObj(r.mainRPD)
	r.mainRPD = 0
	r.mainColorAtt = 0
	r.mainDepthAtt = 0
	r.mainStencilAtt = 0
	r.mainColorTex = 0
	r.mainDepthTex = 0
	r.mainStencilTex = 0
	releaseObj(r.blurRPD)
	r.blurRPD = 0
	r.blurColorAtt = 0
	r.blurColorTex = 0
	r.readbackBuf.destroy()
	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.tileCache.purge()
	r.indirect.destroy()
	r.slabs.destroy()
	if r.store != nil {
		r.store.destroy()
	}
	if r.overlay != nil {
		r.overlay.destroy()
		r.overlay = nil
	}
}

func (r *Renderer) endPool(pool uintptr) {
	poolPop(pool)
	runtime.UnlockOSThread()
}

func (r *Renderer) abortFrame() {
	if r.curEnc != 0 {
		msg0(r.curEnc, selEndEncoding)
		r.curEnc = 0
	}
	if r.store != nil {
		r.store.endBlitIfOpen()
		r.store.activeCmd = 0
	}
	releaseObj(r.curDrawable)
	r.curDrawable = 0
	r.curTarget = 0
	r.clearPassDescriptorTextures()
	releaseObj(r.curCmd)
	r.curCmd = 0
}

func (r *Renderer) promoteFullDamage(fullRect image.Rectangle, stats *gpu.FrameStats) {
	r.dirtyRects = r.dirtyScratch[:0]
	r.dirtyRects = append(r.dirtyRects, fullRect)
	stats.FullDamage = true
	stats.DamageRects = 1
}

// Render encodes atlas sync (B1), UMA buffer updates, backdrop blur (B5),
// partial damage (B3), and draw batches onto a Metal command buffer.
func (r *Renderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if plan == nil {
		return stats, nil
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	if r.curCmd != 0 {
		r.abortFrame()
	}

	var stallNS int64
	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		t0 := time.Now()
		r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
		stallNS += time.Since(t0).Nanoseconds()
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	if r.residency != driver.ResidencyActive {
		applyResidency(driver.ResidencyActive, r.frameSeq.Load(), r.curSlot, &r.slabs, r.store, &r.atlasSync)
		r.residency = driver.ResidencyActive
		r.purgeableAmt = 0
	}

	slotIdx := int(r.frameIdx % maxInFlight)
	r.frameIdx++
	frame := r.frameSeq.Add(1)
	r.curSlot = slotIdx

	// Wait on the 3-frames-old command buffer before reusing UMA memory.
	if prevCmd := r.inflightCmds[slotIdx]; prevCmd != 0 {
		t0 := time.Now()
		msg0(prevCmd, selWaitUntilCompleted)
		stallNS += time.Since(t0).Nanoseconds()
		releaseObj(prevCmd)
		r.inflightCmds[slotIdx] = 0
	}

	needBlur := plan.Flags&scene.PlanHasBlur != 0
	needStencil := plan.Flags&scene.PlanHasStencil != 0
	needDepth := plan.Flags&scene.PlanHasOpaqueEarlyZ != 0
	needRWTarget := needBlur || (!r.dev.supportsFramebufferFetch && planNeedsPassDstCopy(plan))
	r.curNeedBlur = needBlur

	// Clamp damage rects (B3) and promote full-viewport damage to MTLLoadActionClear.
	fullRect := image.Rect(0, 0, r.width, r.height)
	r.dirtyRects = r.dirtyScratch[:0]
	fullDamage := plan.FullDamage || plan.BufferAge == 0 || r.needFullFrame
	if !fullDamage {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if !clamped.Empty() {
				if clamped == fullRect {
					fullDamage = true
					break
				}
				r.dirtyRects = append(r.dirtyRects, clamped)
			}
		}
	}
	if fullDamage {
		r.promoteFullDamage(fullRect, &stats)
	}
	stats.DamageRects = uint32(len(r.dirtyRects))

	// Always flush pending UMA slabs (Primitives/Layers/Clips/Params/Brushes) and
	// staged atlas/image texture updates even when DamageRects is empty so zero mutations are lost.
	r.slabs.syncSlot(slotIdx, plan)
	if plan.IndirectDirty {
		// Advance active index-buffer epochs even on partial-damage frames that take encodeBatches,
		// so subsequent full-damage indirect/direct-indexed draws never read stale indices.
		if r.indirect.epoch > 0 {
			r.indirect.epoch++
		}
		if r.indirect.directEpoch > 0 {
			r.indirect.directEpoch++
		}
	}

	if !fullDamage && len(r.dirtyRects) == 0 {
		r.syncTextures(0, plan, res, frame)
		r.store.endBlitIfOpen()
		if blitCmd := r.store.activeCmd; blitCmd != 0 {
			r.store.activeCmd = 0
			msg0(blitCmd, selCommit)
			if r.isOffscreen {
				msg0(blitCmd, selWaitUntilCompleted)
				releaseObj(blitCmd)
			} else {
				r.inflightCmds[slotIdx] = blitCmd
			}
		}
		stats.UploadedBytes = r.store.frameUploaded
		stats.StagedCopies = r.store.frameCopies
		stats.PurgeableBytes = r.purgeableAmt
		encodeNS := time.Since(start).Nanoseconds() - stallNS
		if encodeNS < 0 {
			encodeNS = 0
		}
		stats.EncodeNS = encodeNS
		return stats, nil
	}

	// B2: toggle CAMetalLayer framebufferOnly with 60-frame blur hysteresis before nextDrawable.
	if !r.isOffscreen && r.metalLayer != 0 {
		var wantFBOnly bool
		if needRWTarget {
			r.fbOnlyHold = 60
			wantFBOnly = false
		} else if r.fbOnlyHold > 0 {
			r.fbOnlyHold--
			wantFBOnly = false
		} else {
			wantFBOnly = true
		}
		if !r.fbOnlyInit || r.fbOnly != wantFBOnly {
			r.fetcher.drain()
			var v uintptr
			if wantFBOnly {
				v = 1
			}
			msg1(r.metalLayer, selSetFramebufferOnly, v)
			r.fbOnly = wantFBOnly
			r.fbOnlyInit = true
			r.seenDrawables = [maxInFlight]id{}
			r.seenDrawableSeq = [maxInFlight]uint64{}
			r.seenNext = 0
			if !fullDamage {
				fullDamage = true
				r.promoteFullDamage(fullRect, &stats)
			}
		}
	}

	// Acquire unretained command buffer and retain it directly across Render -> Present.
	cmd := msg0(r.dev.queue, selCommandBufferWithUnretainedRefs)
	if cmd == 0 {
		return stats, fmt.Errorf("metal: failed to allocate command buffer")
	}
	msg0(cmd, selRetain)
	r.curCmd = cmd

	// Sync B1 staged private atlas + image textures onto cmd.
	r.syncTextures(cmd, plan, res, frame)
	r.store.endBlitIfOpen()

	// Resolve frame color attachment texture.
	var targetTex id
	r.curDrawable = 0
	if r.isOffscreen {
		targetTex = r.offscreenTex
	} else {
		t0 := time.Now()
		drawable := r.fetcher.take(r.metalLayer)
		stallNS += time.Since(t0).Nanoseconds()
		if drawable == 0 {
			r.abortFrame()
			return stats, gpu.ErrFrameSkipped
		}
		// fetcher.take returns an already-retained CAMetalDrawable; Present releases it after commit.
		r.curDrawable = drawable
		targetTex = msg0(drawable, selTexture)

		seenIdx := -1
		for i := range r.seenDrawables {
			if r.seenDrawables[i] == targetTex {
				seenIdx = i
				break
			}
		}
		if seenIdx < 0 {
			r.seenDrawables[r.seenNext] = targetTex
			r.seenDrawableSeq[r.seenNext] = frame
			r.seenNext = (r.seenNext + 1) % len(r.seenDrawables)
			if !fullDamage {
				fullDamage = true
				r.promoteFullDamage(fullRect, &stats)
			}
		} else {
			prevSeq := r.seenDrawableSeq[seenIdx]
			r.seenDrawableSeq[seenIdx] = frame
			if prevSeq == 0 || plan.BufferAge <= 0 || frame-prevSeq > uint64(plan.BufferAge) {
				if !fullDamage {
					fullDamage = true
					r.promoteFullDamage(fullRect, &stats)
				}
			}
		}
	}
	r.curTarget = targetTex

	loadAction := mtlLoadActionClear
	if !fullDamage {
		loadAction = mtlLoadActionLoad
	}
	fullArea := r.width * r.height
	dirtyArea := fullArea
	if !fullDamage {
		dirtyArea = 0
		for _, dr := range r.dirtyRects {
			dirtyArea += dr.Dx() * dr.Dy()
		}
	}
	if plan.Flags&scene.PlanHasPasses == 0 && !fullDamage && !needStencil && fullArea > 0 && dirtyArea*4 < fullArea {
		needDepth = false
	}
	if needDepth {
		r.ensureDepthStencilAttachment()
	} else if needStencil {
		r.ensureStencilAttachment()
	}
	r.needFullFrame = false
	if r.isOffscreen {
		r.offscreenRendered = true
	}

	r.fu = frameUniforms{
		viewportW:    float32(r.width),
		viewportH:    float32(r.height),
		scale:        scale,
		paramCount:   uint32(len(plan.Params)),
		clipCount:    uint32(len(plan.Clips)),
		brushCount:   uint32(len(plan.Brushes)),
		stopCount:    uint32(len(plan.GradientStops)),
		xform3DCount: uint32(len(plan.Transforms3D)),
	}

	defer func() {
		if len(r.passRTs) > 0 {
			r.releaseFramePassRTs(frame)
		}
	}()
	if plan.Flags&scene.PlanHasPasses != 0 && len(plan.Passes) > 0 {
		if err := r.encodePassGraph(cmd, targetTex, loadAction, needStencil, needDepth, plan, res, scale, frame, &stats); err != nil {
			r.abortFrame()
			return stats, err
		}
	} else {
		useTileCache := false
		if plan.Flags&scene.PlanHasTileCache != 0 && len(plan.CachedLayers) > 0 {
			var err error
			useTileCache, err = r.prepareTileCache(cmd, plan, res, scale, frame, &stats)
			if err != nil {
				r.abortFrame()
				return stats, err
			}
			if useTileCache {
				needDepth = false
			}
		}
		useIndirect := !useTileCache && plan.Flags&scene.PlanHasIndirect != 0 &&
			len(plan.IndirectGroups) > 0 && len(plan.PrimIndices) >= 2048 &&
			(fullDamage || fullArea == 0 || dirtyArea*3 >= fullArea)
		if useIndirect {
			if err := r.encodeComputeCull(cmd, slotIdx, plan, scale); err != nil {
				r.abortFrame()
				return stats, err
			}
		}
		var depthTex, stencilTex id
		if needDepth {
			depthTex = r.depthStencilTex
			if needStencil {
				stencilTex = r.depthStencilTex
			}
		} else if needStencil {
			stencilTex = r.stencilTex
		}
		enc := r.beginRenderPass(cmd, targetTex, r.width, r.height, loadAction, stencilTex, depthTex)
		if enc == 0 {
			r.abortFrame()
			return stats, fmt.Errorf("metal: failed to begin render encoder")
		}
		r.curEnc = enc
		st := metalBatchState{encHasStencil: needStencil, encHasDepth: needDepth, boundDSS: r.dev.dssDisabled}
		if loadAction == mtlLoadActionLoad {
			if err := r.clearDirtyRects(enc, r.width, r.height, &st); err != nil {
				r.abortFrame()
				return stats, err
			}
		}
		batches := plan.Batches
		batchBounds := plan.BatchBounds
		var orders []uint32
		var depthStep float32
		if needDepth && len(plan.EarlyZBatches) > 0 && plan.EarlyZTotalPrims > 0 {
			batches = plan.EarlyZBatches
			batchBounds = plan.EarlyZBatchBounds
			orders = plan.EarlyZOrders
			depthStep = 0.5 / float32(plan.EarlyZTotalPrims+2)
		}
		useDirectIndexed := !useTileCache && !useIndirect && plan.Flags&scene.PlanHasIndirect != 0 &&
			len(plan.IndirectGroups) > 0 && len(plan.PrimIndices) >= 64 &&
			len(plan.IndirectGroups) < len(batches) &&
			(fullDamage || fullArea == 0 || dirtyArea*3 >= fullArea) &&
			(plan.Flags&scene.PlanHasOpaqueEarlyZ == 0 || needDepth)
		if useDirectIndexed {
			r.uploadDirectIndexed(slotIdx, plan)
		}
		t := mtlTargetInfo{
			tex:         targetTex,
			stencilTex:  stencilTex,
			depthTex:    depthTex,
			w:           r.width,
			h:           r.height,
			needStencil: needStencil,
			needDepth:   needDepth,
			depthStep:   depthStep,
			orders:      orders,
			batchBounds: batchBounds,
		}
		var err error
		if useTileCache {
			enc, err = r.encodeMainWithTileCache(cmd, enc, t, &st, plan, res, scale, frame, &stats)
		} else if useIndirect || useDirectIndexed {
			err = r.encodeIndirectGroups(enc, t, &st, plan, res, scale, &stats, useDirectIndexed)
		} else {
			enc, err = r.encodeBatches(cmd, enc, t, &st, batches, plan, res, scale, frame, &stats)
		}
		if err != nil {
			r.abortFrame()
			return stats, err
		}
		if enc != 0 {
			msg0(enc, selEndEncoding)
			r.curEnc = 0
		}
	}

	stats.UploadedBytes = r.store.frameUploaded
	stats.StagedCopies = r.store.frameCopies
	stats.PurgeableBytes = r.purgeableAmt
	encodeNS := time.Since(start).Nanoseconds() - stallNS
	if encodeNS < 0 {
		encodeNS = 0
	}
	stats.EncodeNS = encodeNS
	return stats, nil
}

// Ready implements gpu.FrameWaiter so paced Engine frames defer without
// stalling the main thread when WindowServer has not released a drawable yet.
func (r *Renderer) Ready(wake func()) bool {
	if r == nil || r.isOffscreen || r.metalLayer == 0 || r.residency != driver.ResidencyActive {
		return true
	}
	return r.fetcher.ready(r.metalLayer, wake)
}

// Present commits the encoded frame (presenting CAMetalLayer drawable on live
// hosts or executing the offscreen command buffer cleanly).
func (r *Renderer) Present() error {
	if r.curCmd == 0 {
		return nil
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	cmd := r.curCmd
	r.curCmd = 0
	drawable := r.curDrawable
	r.curDrawable = 0

	if !r.isOffscreen && drawable != 0 {
		msg1(cmd, selPresentDrawable, uintptr(drawable))
	}
	msg0(cmd, selCommit)
	if r.isOffscreen {
		msg0(cmd, selWaitUntilCompleted)
		releaseObj(cmd)
		if drawable != 0 {
			releaseObj(drawable)
		}
	} else {
		if drawable != 0 {
			releaseObj(drawable)
		}
		r.inflightCmds[r.curSlot] = cmd
		if r.metalLayer != 0 {
			r.fetcher.start(r.metalLayer)
		}
	}
	if r.host != nil && !r.firstSent {
		r.firstSent = true
		r.host.FirstFrame()
	}
	return nil
}

// Readback copies the offscreen RGBA8 framebuffer into dst, waiting for any
// pending offscreen command buffer first if Present was not called yet.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if !r.isOffscreen || r.offscreenTex == 0 || r.width <= 0 || r.height <= 0 {
		return 0, 0, 0, false
	}
	stride = r.width * 4
	need := stride * r.height
	if len(dst) < need {
		return stride, r.width, r.height, false
	}

	if r.curCmd != 0 {
		_ = r.Present()
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	r.readbackBuf.ensure(r.dev.mtlDev, uint64(need))
	cmd := msg0(r.dev.queue, selCommandBuffer)
	blit := msg0(cmd, selBlitCommandEncoder)
	blitCopyTextureToBuffer(
		blit,
		r.offscreenTex, 0, 0,
		mtlOrigin{0, 0, 0},
		mtlSize{uint64(r.width), uint64(r.height), 1},
		r.readbackBuf.buf, 0, uint64(stride), uint64(need),
	)
	msg0(blit, selEndEncoding)
	msg0(cmd, selCommit)
	msg0(cmd, selWaitUntilCompleted)

	src := unsafe.Slice((*byte)(r.readbackBuf.ptr), need)
	copy(dst[:need], src)
	return stride, r.width, r.height, true
}

func (r *Renderer) syncTextures(cmd id, plan *scene.FramePlan, res gpu.Resources, frame uint64) {
	r.syncTexturesWith(cmd, plan, res, frame, r.store, &r.atlasSync)
}

func (r *Renderer) syncTexturesWith(cmd id, plan *scene.FramePlan, res gpu.Resources, frame uint64, store *stagedUploadStore, atlasSync *gpu.AtlasSync) {
	store.beginFrame(cmd, r.curSlot)
	store.ensureWhiteTex()
	store.checkPurgedAtlases(atlasSync, frame)
	atlasSync.Sync(res, store)
	if store.needResync {
		atlasSync.Reset()
		atlasSync.Sync(res, store)
	}
	store.sweepEvictedImages(res.Images)
	if res.Images != nil && plan.Flags&scene.PlanHasImages != 0 {
		var prevImgID uint16
		for i := range plan.Batches {
			if plan.Batches[i].Shader == scene.ShaderImage {
				imgID := uint16(plan.Batches[i].AtlasPage)
				if imgID != prevImgID {
					store.ensureImage(res.Images, imgID, frame)
					prevImgID = imgID
				}
			}
		}
	}
}

func (r *Renderer) pixelFormatBPP() uint64 {
	switch r.pixelFmt {
	case mtlPixelFormatR8Unorm:
		return 1
	case mtlPixelFormatRGBA16Float:
		return 8
	default:
		return 4
	}
}

func (r *Renderer) waitAllInFlight() {
	for i := range maxInFlight {
		if r.inflightCmds[i] != 0 {
			msg0(r.inflightCmds[i], selWaitUntilCompleted)
			releaseObj(r.inflightCmds[i])
			r.inflightCmds[i] = 0
		}
	}
}
