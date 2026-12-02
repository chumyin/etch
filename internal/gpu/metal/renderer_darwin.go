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
	"github.com/ekesti/etch/internal/platform"
)

type frameUniforms struct {
	viewportW    float32
	viewportH    float32
	scale        float32
	paramCount   uint32
	clipCount    uint32
	brushCount   uint32
	imageIsA8    uint32
	flags        uint32
	passOriginX  float32
	passOriginY  float32
	stopCount    uint32
	xform3DCount uint32
}

type blurUniforms struct {
	boundsPx     [4]float32
	radiiPx      [4]float32
	tint         [4]float32
	sharpUVXform [4]float32
	texelX       float32
	texelY       float32
	radiusPx     float32
	opacity      float32
	hasTint      uint32
	layerID      uint32
	scale        float32
	clipCount    uint32
	aux0         float32
	aux1         float32
	aux2         float32
	flags        uint32
}

const blurPyramidLevels = 3

// Renderer executes scene.FramePlan command streams on Apple Silicon GPUs via
// Metal, supporting both live CAMetalLayer presentation and headless offscreen
// RGBA8 rendering with deterministic Readback.
type Renderer struct {
	dev *Device
	cs  callScratch

	isOffscreen       bool
	host              platform.RenderHost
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
	store     *stagedUploadStore
	atlasSync gpu.AtlasSync

	// Non-atomic per-Renderer PSO cache for r.pixelFmt indexed by [hasStencil][psoKind].
	localPSOs [2][psoKindCount]id

	// Retained render pass descriptors to avoid per-pass ObjC allocations.
	mainRPD        id
	mainColorAtt   id
	mainStencilAtt id
	mainColorTex   id
	mainColorLoad  uint64
	mainStencilTex id

	blurRPD      id
	blurColorAtt id
	blurColorTex id

	// Persistent offscreen color target & readback buffer.
	offscreenTex id
	readbackBuf  umaBuffer

	// Lazy on-chip Memoryless stencil attachment for ClipStencil layers.
	stencilTex id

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
	frameSeq          atomic.Uint64
	residency         platform.ResidencyTier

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
}

// NewRenderer creates a Metal Renderer bound to host's CAMetalLayer.
func NewRenderer(dev *Device, host platform.RenderHost) (*Renderer, error) {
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
	pool := r.cs.poolPush()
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
	releaseObj(r.stencilTex)
	r.stencilTex = 0
	if r.mainStencilAtt != 0 && r.mainStencilTex != 0 {
		msg1(r.mainStencilAtt, selSetTexture, 0)
	}
	r.mainStencilTex = 0

	if r.isOffscreen {
		releaseObj(r.offscreenTex)
		r.offscreenTex = createPrivateTexture2D(
			r.dev.mtlDev,
			r.pixelFmt,
			width,
			height,
			mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
		)
		r.mainColorTex = 0
	} else if r.metalLayer != 0 {
		setLayerDrawableSize(r.metalLayer, float64(width), float64(height))
	}
	return nil
}

// SetResidency applies tiered MTLPurgeableState transitions across Metal buffers and textures.
func (r *Renderer) SetResidency(tier platform.ResidencyTier) {
	runtime.LockOSThread()
	pool := r.cs.poolPush()
	defer r.endPool(pool)

	r.residency = tier
	if tier != platform.ResidencyActive {
		if !r.isOffscreen {
			r.fetcher.drain()
		}
		r.waitAllInFlight()
	}
	var blurPurgeBytes uint64
	switch tier {
	case platform.ResidencyTier1A, platform.ResidencyTier1B:
		blurPurgeBytes = r.markBlurMipsVolatile() + r.markPassRTsVolatile()
	case platform.ResidencyHidden, platform.ResidencyLowMemory:
		r.releaseBlurPyramid()
		r.releaseAllPassRTs()
		if !r.isOffscreen {
			r.seenDrawables = [maxInFlight]id{}
			r.seenDrawableSeq = [maxInFlight]uint64{}
			r.seenNext = 0
			r.needFullFrame = true
		}
	}
	if tier == platform.ResidencyLowMemory {
		releaseObj(r.stencilTex)
		r.stencilTex = 0
		if r.mainStencilAtt != 0 && r.mainStencilTex != 0 {
			r.cs.msg1(r.mainStencilAtt, selSetTexture, 0)
		}
		r.mainStencilTex = 0
		r.readbackBuf.destroy()
		if r.store != nil {
			r.store.drainAllRetired()
		}
	}
	pBytes, _ := applyResidency(&r.cs, tier, r.frameSeq.Load(), r.curSlot, &r.slabs, r.store, &r.atlasSync)
	r.purgeableAmt = pBytes + blurPurgeBytes
}

// Destroy waits for idle GPU execution and releases all Renderer-owned Metal resources.
func (r *Renderer) Destroy() {
	runtime.LockOSThread()
	pool := r.cs.poolPush()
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
	releaseObj(r.mainRPD)
	r.mainRPD = 0
	r.mainColorAtt = 0
	r.mainStencilAtt = 0
	r.mainColorTex = 0
	r.mainStencilTex = 0
	releaseObj(r.blurRPD)
	r.blurRPD = 0
	r.blurColorAtt = 0
	r.blurColorTex = 0
	r.readbackBuf.destroy()
	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.slabs.destroy()
	if r.store != nil {
		r.store.destroy()
	}
}

func (r *Renderer) endPool(pool uintptr) {
	r.cs.poolPop(pool)
	runtime.UnlockOSThread()
}

func (r *Renderer) abortFrame() {
	if r.curEnc != 0 {
		r.cs.msg0(r.curEnc, selEndEncoding)
		r.curEnc = 0
	}
	if r.store != nil {
		r.store.endBlitIfOpen()
		r.store.activeCmd = 0
	}
	r.cs.releaseObj(r.curDrawable)
	r.curDrawable = 0
	r.curTarget = 0
	r.cs.releaseObj(r.curCmd)
	r.curCmd = 0
}

func (r *Renderer) pipeline(kind psoKind, hasStencil bool) (id, error) {
	stIdx := 0
	stencilFmt := uint64(0)
	if hasStencil {
		stIdx = 1
		stencilFmt = mtlPixelFormatStencil8
	}
	if int(kind) < psoKindCount {
		if pso := r.localPSOs[stIdx][kind]; pso != 0 {
			return pso, nil
		}
	}
	pso, err := r.dev.pipeline(kind, r.pixelFmt, stencilFmt)
	if err == nil && int(kind) < psoKindCount {
		r.localPSOs[stIdx][kind] = pso
	}
	return pso, err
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
	pool := r.cs.poolPush()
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

	if r.residency != platform.ResidencyActive {
		applyResidency(&r.cs, platform.ResidencyActive, r.frameSeq.Load(), r.curSlot, &r.slabs, r.store, &r.atlasSync)
		r.residency = platform.ResidencyActive
		r.purgeableAmt = 0
	}

	slotIdx := int(r.frameIdx % maxInFlight)
	r.frameIdx++
	frame := r.frameSeq.Add(1)
	r.curSlot = slotIdx

	// Wait on the 3-frames-old command buffer before reusing UMA memory.
	if prevCmd := r.inflightCmds[slotIdx]; prevCmd != 0 {
		t0 := time.Now()
		r.cs.msg0(prevCmd, selWaitUntilCompleted)
		stallNS += time.Since(t0).Nanoseconds()
		r.cs.releaseObj(prevCmd)
		r.inflightCmds[slotIdx] = 0
	}

	needBlur := plan.Flags&scene.PlanHasBlur != 0
	needStencil := plan.Flags&scene.PlanHasStencil != 0
	needRWTarget := needBlur || planNeedsPassDstCopy(plan)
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
		r.dirtyRects = r.dirtyScratch[:0]
		r.dirtyRects = append(r.dirtyRects, fullRect)
		stats.FullDamage = true
	}
	stats.DamageRects = uint32(len(r.dirtyRects))

	// Always flush pending UMA slabs (Primitives/Layers/Clips/Params/Brushes) and
	// staged atlas/image texture updates even when DamageRects is empty so zero mutations are lost.
	r.slabs.syncSlot(slotIdx, plan)

	if !fullDamage && len(r.dirtyRects) == 0 {
		r.syncTextures(0, plan, res, frame)
		r.store.endBlitIfOpen()
		if blitCmd := r.store.activeCmd; blitCmd != 0 {
			r.store.activeCmd = 0
			r.cs.msg0(blitCmd, selCommit)
			if r.isOffscreen {
				r.cs.msg0(blitCmd, selWaitUntilCompleted)
				r.cs.releaseObj(blitCmd)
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

	if needStencil {
		r.ensureStencilAttachment()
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
			r.cs.msg1(r.metalLayer, selSetFramebufferOnly, v)
			r.fbOnly = wantFBOnly
			r.fbOnlyInit = true
			r.seenDrawables = [maxInFlight]id{}
			r.seenDrawableSeq = [maxInFlight]uint64{}
			r.seenNext = 0
			if !fullDamage {
				fullDamage = true
				r.dirtyRects = r.dirtyScratch[:0]
				r.dirtyRects = append(r.dirtyRects, fullRect)
				stats.FullDamage = true
				stats.DamageRects = 1
			}
		}
	}

	// Acquire unretained command buffer and retain it directly across Render -> Present.
	cmd := r.cs.msg0(r.dev.queue, selCommandBufferWithUnretainedRefs)
	if cmd == 0 {
		return stats, fmt.Errorf("metal: failed to allocate command buffer")
	}
	r.cs.msg0(cmd, selRetain)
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
		drawable := r.fetcher.take(&r.cs, r.metalLayer)
		stallNS += time.Since(t0).Nanoseconds()
		if drawable == 0 {
			r.abortFrame()
			return stats, gpu.ErrFrameSkipped
		}
		// fetcher.take returns an already-retained CAMetalDrawable; Present releases it after commit.
		r.curDrawable = drawable
		targetTex = r.cs.msg0(drawable, selTexture)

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
				r.dirtyRects = r.dirtyScratch[:0]
				r.dirtyRects = append(r.dirtyRects, fullRect)
				stats.FullDamage = true
				stats.DamageRects = 1
			}
		} else {
			prevSeq := r.seenDrawableSeq[seenIdx]
			r.seenDrawableSeq[seenIdx] = frame
			if prevSeq == 0 || plan.BufferAge <= 0 || frame-prevSeq > uint64(plan.BufferAge) {
				if !fullDamage {
					fullDamage = true
					r.dirtyRects = r.dirtyScratch[:0]
					r.dirtyRects = append(r.dirtyRects, fullRect)
					stats.FullDamage = true
					stats.DamageRects = 1
				}
			}
		}
	}
	r.curTarget = targetTex

	loadAction := mtlLoadActionClear
	if !fullDamage {
		loadAction = mtlLoadActionLoad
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
		if err := r.encodePassGraph(cmd, targetTex, loadAction, needStencil, plan, res, scale, frame, &stats); err != nil {
			r.abortFrame()
			return stats, err
		}
	} else {
		var stencilTex id
		if needStencil {
			stencilTex = r.stencilTex
		}
		enc := r.beginRenderPass(cmd, targetTex, r.width, r.height, loadAction, stencilTex)
		if enc == 0 {
			r.abortFrame()
			return stats, fmt.Errorf("metal: failed to begin render encoder")
		}
		r.curEnc = enc
		st := metalBatchState{encHasStencil: needStencil, boundDSS: r.dev.dssDisabled}
		if loadAction == mtlLoadActionLoad {
			if err := r.clearDirtyRects(enc, r.width, r.height, &st); err != nil {
				r.abortFrame()
				return stats, err
			}
		}
		t := mtlTargetInfo{
			tex:         targetTex,
			stencilTex:  stencilTex,
			w:           r.width,
			h:           r.height,
			needStencil: needStencil,
		}
		var err error
		enc, err = r.encodeBatches(cmd, enc, t, &st, plan.Batches, plan, res, scale, frame, &stats)
		if err != nil {
			r.abortFrame()
			return stats, err
		}
		if enc != 0 {
			r.cs.msg0(enc, selEndEncoding)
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

func (r *Renderer) clearDirtyRects(enc id, targetW, targetH int, st *metalBatchState) error {
	clearPSO, err := r.pipeline(psoClear, st.encHasStencil)
	if err != nil {
		return err
	}
	r.cs.msg1(enc, selSetRenderPipelineState, uintptr(clearPSO))
	st.boundPSO = clearPSO
	fullScissor := mtlScissorRect{X: 0, Y: 0, Width: uint64(targetW), Height: uint64(targetH)}
	if !st.hasScissor {
		st.lastScissor = fullScissor
		st.hasScissor = true
	}
	for _, dr := range r.dirtyRects {
		scRect := mtlScissorRect{
			X:      uint64(dr.Min.X),
			Y:      uint64(dr.Min.Y),
			Width:  uint64(dr.Dx()),
			Height: uint64(dr.Dy()),
		}
		if scRect != st.lastScissor {
			r.cs.setScissor(enc, scRect)
			st.lastScissor = scRect
		}
		r.cs.msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
	}
	return nil
}

func (r *Renderer) encodeBatches(
	cmd, enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	batches []scene.DrawBatch,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	stats *gpu.FrameStats,
) (id, error) {
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	fullScissor := mtlScissorRect{X: 0, Y: 0, Width: uint64(t.w), Height: uint64(t.h)}
	if !st.hasScissor {
		st.lastScissor = fullScissor
		st.hasScissor = true
	}

	var lastClipLayerID scene.LayerID
	var lastBatchClip image.Rectangle
	hasClipCache := false
	hasA8Clips := res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0

	for i := 0; i < len(batches); i++ {
		batch := batches[i]
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}

		clipTex, hasClipMask := r.store.whiteTex, uint32(0)
		if hasA8Clips {
			clipTex, hasClipMask = r.resolveClipMaskTex(true, layer, plan.Clips)
		}

		// Intersect batch clip rect with target bounds.
		batchClip := targetRect
		if batch.Clip != scene.ClipNone {
			if hasClipCache && batch.LayerID == lastClipLayerID {
				batchClip = lastBatchClip
			} else {
				cb := layer.ClipBounds
				if cb[2] <= 0 || cb[3] <= 0 {
					if !layer.HasClipChain() && layer.ClipTier() == scene.ClipA8Mask && hasClipMask == 0 {
						batchClip = targetRect
					} else {
						continue
					}
				} else {
					batchClip = image.Rect(
						int(math.Floor(float64(cb[0]*scale))),
						int(math.Floor(float64(cb[1]*scale))),
						int(math.Ceil(float64((cb[0]+cb[2])*scale))),
						int(math.Ceil(float64((cb[1]+cb[3])*scale))),
					).Intersect(targetRect)
				}
				lastClipLayerID = batch.LayerID
				lastBatchClip = batchClip
				hasClipCache = true
			}
			if batchClip.Empty() {
				continue
			}
		}

		if batch.Shader == scene.ShaderBackdropBlur {
			startIdx := int(batch.Range.Start)
			endIdx := startIdx + int(batch.Range.Count)
			for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
				p := plan.Primitives[pIdx]
				blurClip, compositeROI := r.blurDamageBounds(p, layer, plan.Transforms3D, scale, batchClip)
				if compositeROI.Empty() {
					continue
				}
				if enc != 0 {
					r.cs.msg0(enc, selEndEncoding)
					r.curEnc = 0
				}
				var err error
				enc, err = r.encodeBackdropBlur(cmd, t, p, batch.LayerID, layer, plan.Params, uint32(len(plan.Clips)), scale, blurClip, compositeROI, clipTex, hasClipMask, frame)
				if err != nil {
					return 0, err
				}
				r.curEnc = enc
				st.encHasStencil = t.needStencil
				st.buffersBound = false
				st.boundPSO = 0
				st.boundTex = 0
				st.boundClipTex = 0
				st.boundHasClipMask = 0
				st.boundDSS = r.dev.dssDisabled
				st.stencilRef = 0
				st.hasStencilLayer = false
				st.hasScissor = false
				stats.BlurPasses++
				stats.Draws++
				stats.Instances++
			}
			continue
		}

		kind := psoKindForClass(batch.Shader)
		var tex id
		switch batch.Shader {
		case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
			tex = r.store.atlasTexture(batch.AtlasKind, uint16(batch.AtlasPage))
		case scene.ShaderClipMask:
			tex = r.store.atlasTexture(scene.AtlasShape, uint16(batch.AtlasPage))
		case scene.ShaderImage:
			tex = r.store.imageTexture(uint16(batch.AtlasPage))
		}
		if (batch.Shader == scene.ShaderGlyphMask || batch.Shader == scene.ShaderGlyphColor ||
			batch.Shader == scene.ShaderGlyphSubpixel || batch.Shader == scene.ShaderImage ||
			batch.Shader == scene.ShaderClipMask) && tex == 0 {
			continue
		}

		runStart := batch.Range.Start
		runCount := batch.Range.Count

		if batch.Clip == scene.ClipStencil {
			if !st.encHasStencil || ((!st.hasStencilLayer || batch.LayerID != st.lastStencilLayer) && st.stencilRef == 255) {
				r.cs.msg0(enc, selEndEncoding)
				r.curEnc = 0
				enc = r.beginRenderPass(cmd, t.tex, t.w, t.h, mtlLoadActionLoad, t.stencilTex)
				if enc == 0 {
					return 0, fmt.Errorf("metal: failed to reopen stencil render encoder")
				}
				r.curEnc = enc
				st.encHasStencil = true
				st.buffersBound = false
				st.boundPSO = 0
				st.boundTex = 0
				st.boundClipTex = 0
				st.boundHasClipMask = 0
				st.boundDSS = r.dev.dssDisabled
				st.stencilRef = 0
				st.hasStencilLayer = false
				st.lastScissor = fullScissor
				st.hasScissor = true
			}
		}

		if !st.buffersBound {
			r.fu.viewportW = float32(t.w)
			r.fu.viewportH = float32(t.h)
			r.fu.passOriginX = float32(t.origX)
			r.fu.passOriginY = float32(t.origY)
			r.fu.flags = hasClipMask
			r.bindFrameBuffers(enc, r.curSlot)
			st.buffersBound = true
			st.boundClipTex = r.store.whiteTex
			st.boundHasClipMask = hasClipMask
		}
		if clipTex != 0 && clipTex != st.boundClipTex {
			r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(clipTex), 1)
			st.boundClipTex = clipTex
		}
		if hasClipMask != st.boundHasClipMask {
			r.fu.flags = hasClipMask
			r.cs.msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 3)
			st.boundHasClipMask = hasClipMask
		}

		pso, err := r.pipeline(kind, st.encHasStencil)
		if err != nil {
			return 0, err
		}

		// Handle Memoryless stencil pass when layer uses ClipStencil.
		if batch.Clip == scene.ClipStencil {
			stWritePSO, err := r.pipeline(psoStencilWrite, true)
			if err != nil {
				return 0, err
			}
			if st.boundPSO != stWritePSO {
				r.cs.msg1(enc, selSetRenderPipelineState, uintptr(stWritePSO))
				st.boundPSO = stWritePSO
			}
			if st.boundDSS != r.dev.dssStencilWrite {
				r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssStencilWrite))
				st.boundDSS = r.dev.dssStencilWrite
			}
			if !st.hasStencilLayer || batch.LayerID != st.lastStencilLayer {
				st.stencilRef++
				st.lastStencilLayer = batch.LayerID
				st.hasStencilLayer = true
				r.cs.msg1(enc, selSetStencilReferenceValue, uintptr(st.stencilRef))
			}
			for _, dr := range r.dirtyRects {
				area := batchClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
				if area.Empty() {
					continue
				}
				scRect := mtlScissorRect{
					X:      uint64(area.Min.X),
					Y:      uint64(area.Min.Y),
					Width:  uint64(area.Dx()),
					Height: uint64(area.Dy()),
				}
				if !st.hasScissor || scRect != st.lastScissor {
					r.cs.setScissor(enc, scRect)
					st.lastScissor = scRect
					st.hasScissor = true
				}
				r.cs.msg5(enc, selDrawPrimitivesInstanced,
					uintptr(mtlPrimitiveTypeTriangleStrip),
					0, 4,
					uintptr(runCount),
					uintptr(runStart),
				)
			}
			r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssStencilTest))
			st.boundDSS = r.dev.dssStencilTest
		} else if st.boundDSS != r.dev.dssDisabled {
			r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
			st.boundDSS = r.dev.dssDisabled
		}

		if pso != st.boundPSO {
			r.cs.msg1(enc, selSetRenderPipelineState, uintptr(pso))
			st.boundPSO = pso
		}
		if tex != 0 && tex != st.boundTex {
			r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), 0)
			st.boundTex = tex
		}

		for _, dr := range r.dirtyRects {
			area := batchClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
			if area.Empty() {
				continue
			}
			scRect := mtlScissorRect{
				X:      uint64(area.Min.X),
				Y:      uint64(area.Min.Y),
				Width:  uint64(area.Dx()),
				Height: uint64(area.Dy()),
			}
			if !st.hasScissor || scRect != st.lastScissor {
				r.cs.setScissor(enc, scRect)
				st.lastScissor = scRect
				st.hasScissor = true
			}
			r.cs.msg5(enc, selDrawPrimitivesInstanced,
				uintptr(mtlPrimitiveTypeTriangleStrip),
				0, 4,
				uintptr(runCount),
				uintptr(runStart),
			)
			stats.Draws++
			stats.Instances += runCount
		}
	}
	return enc, nil
}

// Ready implements gpu.FrameWaiter so paced Engine frames defer without
// stalling the main thread when WindowServer has not released a drawable yet.
func (r *Renderer) Ready(wake func()) bool {
	if r == nil || r.isOffscreen || r.metalLayer == 0 || r.residency != platform.ResidencyActive {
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
	pool := r.cs.poolPush()
	defer r.endPool(pool)

	cmd := r.curCmd
	r.curCmd = 0
	drawable := r.curDrawable
	r.curDrawable = 0

	if !r.isOffscreen && drawable != 0 {
		r.cs.msg1(cmd, selPresentDrawable, uintptr(drawable))
	}
	r.cs.msg0(cmd, selCommit)
	if r.isOffscreen {
		r.cs.msg0(cmd, selWaitUntilCompleted)
		r.cs.releaseObj(cmd)
		if drawable != 0 {
			r.cs.releaseObj(drawable)
		}
	} else {
		if drawable != 0 {
			r.cs.releaseObj(drawable)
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
	pool := r.cs.poolPush()
	defer r.endPool(pool)

	r.readbackBuf.ensure(r.dev.mtlDev, uint64(need))
	cmd := r.cs.msg0(r.dev.queue, selCommandBuffer)
	blit := r.cs.msg0(cmd, selBlitCommandEncoder)
	r.cs.blitCopyTextureToBuffer(
		blit,
		r.offscreenTex, 0, 0,
		mtlOrigin{0, 0, 0},
		mtlSize{uint64(r.width), uint64(r.height), 1},
		r.readbackBuf.buf, 0, uint64(stride), uint64(need),
	)
	r.cs.msg0(blit, selEndEncoding)
	r.cs.msg0(cmd, selCommit)
	r.cs.msg0(cmd, selWaitUntilCompleted)

	src := unsafe.Slice((*byte)(r.readbackBuf.ptr), need)
	copy(dst[:need], src)
	return stride, r.width, r.height, true
}

func (r *Renderer) ensureMainRPD() {
	if r.mainRPD != 0 {
		return
	}
	rpd := r.cs.msg0(r.cs.msg0(id(clsMTLRenderPassDescriptor), selAlloc), selInit)
	ca := r.cs.msg1(r.cs.msg0(rpd, selColorAttachments), selObjectAtIndexedSubscript, 0)
	r.cs.msg1(ca, selSetStoreAction, uintptr(mtlStoreActionStore))
	r.cs.setClearColor(ca, 0, 0, 0, 0)

	sa := r.cs.msg0(rpd, selStencilAttachment)
	r.cs.msg1(sa, selSetLoadAction, uintptr(mtlLoadActionClear))
	r.cs.msg1(sa, selSetStoreAction, uintptr(mtlStoreActionDontCare))
	r.cs.msg1(sa, selSetClearStencil, 0)

	r.mainRPD = rpd
	r.mainColorAtt = ca
	r.mainStencilAtt = sa
	r.mainColorLoad = ^uint64(0)
}

func (r *Renderer) ensureBlurRPD() {
	if r.blurRPD != 0 {
		return
	}
	rpd := r.cs.msg0(r.cs.msg0(id(clsMTLRenderPassDescriptor), selAlloc), selInit)
	ca := r.cs.msg1(r.cs.msg0(rpd, selColorAttachments), selObjectAtIndexedSubscript, 0)
	r.cs.msg1(ca, selSetLoadAction, uintptr(mtlLoadActionDontCare))
	r.cs.msg1(ca, selSetStoreAction, uintptr(mtlStoreActionStore))

	r.blurRPD = rpd
	r.blurColorAtt = ca
}

func (r *Renderer) beginRenderPass(cmd, colorTex id, w, h int, colorLoad uint64, stencilTex id) id {
	r.ensureMainRPD()
	if colorTex != r.mainColorTex {
		r.cs.msg1(r.mainColorAtt, selSetTexture, uintptr(colorTex))
		r.mainColorTex = colorTex
	}
	if colorLoad != r.mainColorLoad {
		r.cs.msg1(r.mainColorAtt, selSetLoadAction, uintptr(colorLoad))
		r.mainColorLoad = colorLoad
	}
	if stencilTex != r.mainStencilTex {
		r.cs.msg1(r.mainStencilAtt, selSetTexture, uintptr(stencilTex))
		r.mainStencilTex = stencilTex
	}

	enc := r.cs.msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(r.mainRPD))
	if enc != 0 {
		r.cs.setViewport(enc, mtlViewport{
			OriginX: 0, OriginY: 0,
			Width: float64(w), Height: float64(h),
			ZNear: 0, ZFar: 1,
		})
	}
	return enc
}

func (r *Renderer) syncTextures(cmd id, plan *scene.FramePlan, res gpu.Resources, frame uint64) {
	r.store.beginFrame(cmd, r.curSlot)
	r.store.ensureWhiteTex()
	r.store.checkPurgedAtlases(&r.atlasSync)
	r.atlasSync.Sync(res, r.store)
	if r.store.needResync {
		r.atlasSync.Reset()
		r.atlasSync.Sync(res, r.store)
	}
	r.store.sweepEvictedImages(res.Images)
	if res.Images != nil && plan.Flags&scene.PlanHasImages != 0 {
		var prevImgID uint16
		for i := range plan.Batches {
			if plan.Batches[i].Shader == scene.ShaderImage {
				imgID := uint16(plan.Batches[i].AtlasPage)
				if imgID != prevImgID {
					r.store.ensureImage(res.Images, imgID, frame)
					prevImgID = imgID
				}
			}
		}
	}
}

func (r *Renderer) bindFrameBuffers(enc id, slotIdx int) {
	pBuf := r.slabs.prims[slotIdx].buf
	lBuf := r.slabs.layers[slotIdx].buf
	cBuf := r.slabs.clips[slotIdx].buf
	uBuf := r.slabs.params[slotIdx].buf
	bBuf := r.slabs.brushes[slotIdx].buf
	sBuf := r.slabs.gradStops[slotIdx].buf
	xBuf := r.slabs.xforms3D[slotIdx].buf

	r.cs.msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(pBuf), 0, 0)
	r.cs.msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(lBuf), 0, 1)
	r.cs.msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 2)
	if xBuf != 0 {
		r.cs.msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(xBuf), 0, 3)
	}

	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(pBuf), 0, 0)
	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(lBuf), 0, 1)
	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(uBuf), 0, 2)
	r.cs.msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 3)
	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(cBuf), 0, 4)
	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(bBuf), 0, 5)
	if sBuf != 0 {
		r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(sBuf), 0, 6)
	}
	if r.store.whiteTex != 0 {
		r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(r.store.whiteTex), 1)
	}
	r.cs.msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	r.cs.msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerNearest), 1)
}

func (r *Renderer) resolveClipMaskTex(hasShapeAtlas bool, layer scene.LayerGPU, clips []scene.ClipNodeGPU) (tex id, hasMask uint32) {
	if hasShapeAtlas {
		if page, ok := gpu.ResolveClipMaskPage(layer, clips); ok {
			if t := r.store.atlasTexture(scene.AtlasShape, page); t != 0 {
				return t, 1
			}
		}
	}
	return r.store.whiteTex, 0
}

func (r *Renderer) blurDamageBounds(p scene.Primitive, layer scene.LayerGPU, xforms3D []scene.Transform3DGPU, scale float32, batchClip image.Rectangle) (blurClip, compositeROI image.Rectangle) {
	var blurBoundsPx image.Rectangle
	if layer.IsTransform3D() {
		idx := int(layer.Transform[0])
		if idx < 0 || idx >= len(xforms3D) {
			return image.Rectangle{}, image.Rectangle{}
		}
		wb, ok := scene.ProjectRect(xforms3D[idx].M, platform.RectF{
			X: float64(p.Bounds[0]),
			Y: float64(p.Bounds[1]),
			W: float64(p.Bounds[2]),
			H: float64(p.Bounds[3]),
		})
		if !ok {
			return image.Rectangle{}, image.Rectangle{}
		}
		blurBoundsPx = image.Rect(
			int(math.Floor(wb.X*float64(scale))),
			int(math.Floor(wb.Y*float64(scale))),
			int(math.Ceil((wb.X+wb.W)*float64(scale))),
			int(math.Ceil((wb.Y+wb.H)*float64(scale))),
		)
	} else {
		t := layer.Transform
		if scene.IsAxisAligned(t) {
			wx := t[0]*p.Bounds[0] + t[4]
			wy := t[3]*p.Bounds[1] + t[5]
			ww := p.Bounds[2] * t[0]
			wh := p.Bounds[3] * t[3]
			blurBoundsPx = image.Rect(
				int(math.Floor(float64(wx*scale))),
				int(math.Floor(float64(wy*scale))),
				int(math.Ceil(float64((wx+ww)*scale))),
				int(math.Ceil(float64((wy+wh)*scale))),
			)
		} else {
			lx0, ly0 := p.Bounds[0], p.Bounds[1]
			lx1, ly1 := p.Bounds[0]+p.Bounds[2], p.Bounds[1]+p.Bounds[3]
			x0 := t[0]*lx0 + t[2]*ly0 + t[4]
			y0 := t[1]*lx0 + t[3]*ly0 + t[5]
			x1 := t[0]*lx1 + t[2]*ly0 + t[4]
			y1 := t[1]*lx1 + t[3]*ly0 + t[5]
			x2 := t[0]*lx1 + t[2]*ly1 + t[4]
			y2 := t[1]*lx1 + t[3]*ly1 + t[5]
			x3 := t[0]*lx0 + t[2]*ly1 + t[4]
			y3 := t[1]*lx0 + t[3]*ly1 + t[5]
			minX := min(min(x0, x1), min(x2, x3)) * scale
			minY := min(min(y0, y1), min(y2, y3)) * scale
			maxX := max(max(x0, x1), max(x2, x3)) * scale
			maxY := max(max(y0, y1), max(y2, y3)) * scale
			blurBoundsPx = image.Rect(
				int(math.Floor(float64(minX))),
				int(math.Floor(float64(minY))),
				int(math.Ceil(float64(maxX))),
				int(math.Ceil(float64(maxY))),
			)
		}
	}
	blurClip = blurBoundsPx.Intersect(batchClip)
	if blurClip.Empty() {
		return blurClip, image.Rectangle{}
	}
	for _, dr := range r.dirtyRects {
		area := blurClip.Intersect(dr)
		if !area.Empty() {
			compositeROI = compositeROI.Union(area)
		}
	}
	return blurClip, compositeROI
}

func mipScissorRect(fullROI image.Rectangle, shift uint, dstW, dstH int) image.Rectangle {
	mipRect := image.Rect(0, 0, dstW, dstH)
	sc := image.Rect(
		(fullROI.Min.X>>shift)-4,
		(fullROI.Min.Y>>shift)-4,
		((fullROI.Max.X+(1<<shift)-1)>>shift)+4,
		((fullROI.Max.Y+(1<<shift)-1)>>shift)+4,
	).Intersect(mipRect)
	if sc.Empty() {
		return mipRect
	}
	return sc
}

func (r *Renderer) encodeBackdropBlur(
	cmd id,
	t mtlTargetInfo,
	p scene.Primitive,
	layerID scene.LayerID,
	layer scene.LayerGPU,
	params []scene.ParamEntry,
	clipCount uint32,
	scale float32,
	blurClip, compositeROI image.Rectangle,
	clipTex id,
	hasClipMask uint32,
	frame uint64,
) (id, error) {
	rScale := float32(1)
	if !layer.IsTransform3D() {
		_, _, rScale = gpu.TransformScale(layer.Transform)
	}
	radiusPx := p.Extra[0] * rScale * scale
	if radiusPx < 0 {
		radiusPx = 0
	}

	downPSO, err := r.pipeline(psoBlurDown, false)
	if err != nil {
		return 0, err
	}
	compPSO, err := r.pipeline(psoBackdropComposite, t.needStencil)
	if err != nil {
		return 0, err
	}

	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	pad := int(math.Ceil(float64(radiusPx*2))) + 8
	fullROI := image.Rect(
		compositeROI.Min.X-pad,
		compositeROI.Min.Y-pad,
		compositeROI.Max.X+pad,
		compositeROI.Max.Y+pad,
	).Intersect(targetRect)
	localROI := fullROI.Sub(image.Pt(t.origX, t.origY))
	if localROI.Empty() {
		localROI = image.Rect(0, 0, t.w, t.h)
	}

	if r.transientSharpIdx >= 0 && r.transientSharpIdx < len(r.passRTs) {
		r.passRTs[r.transientSharpIdx].inUse = false
	}
	r.transientSharpIdx = -1

	isProgressive := p.Flags&scene.PrimFlagProgressiveBlur != 0
	var compositeTex id
	var compositeSampler = r.dev.samplerLinear
	var sharpXform [4]float32
	var maxProgLevel uint32

	if isProgressive {
		copyPSO, err := r.pipeline(psoCopyROI, false)
		if err != nil {
			return 0, err
		}
		roiW := max(localROI.Dx(), 1)
		roiH := max(localROI.Dy(), 1)
		levels := gpu.ProgressiveLevels(radiusPx, roiW, roiH)
		mipCount := levels + 1
		pyrIdx := r.acquireMipPassRT(roiW, roiH, mipCount, frame)
		tmpIdx := -1
		var upPSO id
		if levels > 0 {
			upPSO, err = r.pipeline(psoBlurUp, false)
			if err != nil {
				return 0, err
			}
			tmpIdx = r.acquirePoolPassRTWithMips(&r.progTmpRTs, max(roiW>>1, 1), max(roiH>>1, 1), levels, frame)
		}
		pyrRT := &r.passRTs[pyrIdx]
		r.transientSharpIdx = pyrIdx
		compositeTex = pyrRT.tex
		compositeSampler = r.dev.samplerTrilinear
		maxProgLevel = uint32(levels)

		invW := 1.0 / float32(roiW)
		invH := 1.0 / float32(roiH)
		sharpXform = [4]float32{
			-float32(localROI.Min.X) * invW,
			-float32(localROI.Min.Y) * invH,
			invW,
			invH,
		}

		mip0Tex := pyrRT.mipViews[0]
		if mip0Tex == 0 {
			mip0Tex = pyrRT.tex
		}
		r.bu = blurUniforms{
			texelX: float32(localROI.Min.X),
			texelY: float32(localROI.Min.Y),
		}
		r.runFullscreenFilter(cmd, mip0Tex, roiW, roiH, image.Rect(0, 0, roiW, roiH), copyPSO, t.tex)

		if levels > 0 {
			tmpRT := &r.progTmpRTs[tmpIdx]
			srcTex := mip0Tex
			srcW, srcH := roiW, roiH
			for lvl := 1; lvl <= levels; lvl++ {
				dstW := max(roiW>>uint(lvl), 1)
				dstH := max(roiH>>uint(lvl), 1)
				tmpTex := tmpRT.mipViews[lvl-1]
				if tmpTex == 0 {
					tmpTex = tmpRT.tex
				}
				dstTex := pyrRT.mipViews[lvl]
				sc := image.Rect(0, 0, dstW, dstH)
				r.bu = blurUniforms{
					texelX: 0.5 / float32(srcW),
					texelY: 0.5 / float32(srcH),
				}
				r.runFullscreenFilter(cmd, tmpTex, dstW, dstH, sc, downPSO, srcTex)
				r.bu = blurUniforms{
					texelX: 0.9 / float32(dstW),
					texelY: 0.9 / float32(dstH),
				}
				r.runFullscreenFilter(cmd, dstTex, dstW, dstH, sc, upPSO, tmpTex)
				srcTex = dstTex
				srcW, srcH = dstW, dstH
			}
			tmpRT.inUse = false
		}
	} else {
		levels := kawaseLevels(radiusPx)
		if levels == 0 {
			levels = 1
		}
		upPSO, err := r.pipeline(psoBlurUp, false)
		if err != nil {
			return 0, err
		}

		useRootMips := t.w == r.width && t.h == r.height
		var mips [blurPyramidLevels]id
		if useRootMips {
			r.ensureBlurPyramid(levels)
			mips = r.blurMips
		} else {
			for lvl := 0; lvl < levels; lvl++ {
				mw := max(t.w>>uint(lvl+1), 1)
				mh := max(t.h>>uint(lvl+1), 1)
				mips[lvl] = r.passRTs[r.acquirePassRT(mw, mh, frame)].tex
			}
		}

		// Downsample pyramid: targetTex -> mips[0] -> ...
		srcTex := t.tex
		srcW, srcH := t.w, t.h
		for lvl := 0; lvl < levels; lvl++ {
			shift := uint(lvl + 1)
			dstW := max(t.w>>shift, 1)
			dstH := max(t.h>>shift, 1)
			dstTex := mips[lvl]
			scRect := mipScissorRect(localROI, shift, dstW, dstH)
			r.bu = blurUniforms{
				texelX: 0.5 / float32(srcW),
				texelY: 0.5 / float32(srcH),
			}
			r.runFullscreenFilter(cmd, dstTex, dstW, dstH, scRect, downPSO, srcTex)
			srcTex = dstTex
			srcW, srcH = dstW, dstH
		}

		// Upsample tent filters back to mips[0].
		for lvl := levels - 1; lvl > 0; lvl-- {
			srcTex = mips[lvl]
			srcW = max(t.w>>(lvl+1), 1)
			srcH = max(t.h>>(lvl+1), 1)
			shift := uint(lvl)
			dstTex := mips[lvl-1]
			dstW := max(t.w>>shift, 1)
			dstH := max(t.h>>shift, 1)
			scRect := mipScissorRect(localROI, shift, dstW, dstH)
			r.bu = blurUniforms{
				texelX: 0.5 / float32(srcW),
				texelY: 0.5 / float32(srcH),
			}
			r.runFullscreenFilter(cmd, dstTex, dstW, dstH, scRect, upPSO, srcTex)
		}
		compositeTex = mips[0]
	}

	tint := gpu.ResolvePrimitiveColor(p, params)
	hasTint := uint32(0)
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		hasTint = 1
	}
	blurFlags := uint32(0)
	if p.Flags&scene.PrimFlagSquircle != 0 {
		blurFlags |= 1
	}
	if isProgressive {
		blurFlags |= 2 | (maxProgLevel << 8)
	}
	if hasClipMask != 0 {
		blurFlags |= 4
	}
	r.bu = blurUniforms{
		boundsPx:     [4]float32{p.Bounds[0] * scale, p.Bounds[1] * scale, p.Bounds[2] * scale, p.Bounds[3] * scale},
		radiiPx:      [4]float32{p.UVOrRadii[0] * scale, p.UVOrRadii[1] * scale, p.UVOrRadii[2] * scale, p.UVOrRadii[3] * scale},
		tint:         tint,
		sharpUVXform: sharpXform,
		texelX:       float32(t.origX),
		texelY:       float32(t.origY),
		radiusPx:     radiusPx,
		opacity:      layer.Opacity,
		hasTint:      hasTint,
		layerID:      uint32(layerID),
		scale:        scale,
		clipCount:    clipCount,
		aux0:         p.Extra[1],
		aux1:         p.Extra[2],
		aux2:         p.Extra[3],
		flags:        blurFlags,
	}

	enc := r.beginRenderPass(cmd, t.tex, t.w, t.h, mtlLoadActionLoad, t.stencilTex)
	if enc == 0 {
		return 0, fmt.Errorf("metal: failed to begin backdrop composite encoder")
	}
	r.cs.msg1(enc, selSetRenderPipelineState, uintptr(compPSO))
	if t.needStencil {
		r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
	}
	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(r.slabs.layers[r.curSlot].buf), 0, 1)
	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(r.slabs.clips[r.curSlot].buf), 0, 2)
	if xBuf := r.slabs.xforms3D[r.curSlot].buf; xBuf != 0 {
		r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(xBuf), 0, 3)
	}
	r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(compositeTex), 0)
	if clipTex != 0 {
		r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(clipTex), 1)
	}
	r.cs.msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(compositeSampler), 0)
	r.cs.msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.bu)), unsafe.Sizeof(r.bu), 0)

	lastScissor := mtlScissorRect{X: 0, Y: 0, Width: uint64(t.w), Height: uint64(t.h)}
	for _, dr := range r.dirtyRects {
		area := blurClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		scRect := mtlScissorRect{
			X:      uint64(area.Min.X),
			Y:      uint64(area.Min.Y),
			Width:  uint64(area.Dx()),
			Height: uint64(area.Dy()),
		}
		if scRect != lastScissor {
			r.cs.setScissor(enc, scRect)
			lastScissor = scRect
		}
		r.cs.msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
	}
	return enc, nil
}

func (r *Renderer) runFullscreenFilter(cmd, dstTex id, dstW, dstH int, scRect image.Rectangle, pso, srcTex id) {
	r.ensureBlurRPD()
	if dstTex != r.blurColorTex {
		r.cs.msg1(r.blurColorAtt, selSetTexture, uintptr(dstTex))
		r.blurColorTex = dstTex
	}

	enc := r.cs.msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(r.blurRPD))
	if scRect.Min.X != 0 || scRect.Min.Y != 0 || scRect.Dx() != dstW || scRect.Dy() != dstH {
		r.cs.setScissor(enc, mtlScissorRect{
			X:      uint64(scRect.Min.X),
			Y:      uint64(scRect.Min.Y),
			Width:  uint64(scRect.Dx()),
			Height: uint64(scRect.Dy()),
		})
	}
	r.cs.msg1(enc, selSetRenderPipelineState, uintptr(pso))
	r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(srcTex), 0)
	r.cs.msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	r.cs.msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.bu)), unsafe.Sizeof(r.bu), 0)
	r.cs.msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
	r.cs.msg0(enc, selEndEncoding)
}

func (r *Renderer) ensureStencilAttachment() {
	if r.stencilTex == 0 && r.width > 0 && r.height > 0 {
		r.stencilTex = createMemorylessTexture2D(r.dev.mtlDev, mtlPixelFormatStencil8, r.width, r.height)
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

func (r *Renderer) markBlurMipsVolatile() uint64 {
	var total uint64
	bpp := r.pixelFormatBPP()
	for i := range blurPyramidLevels {
		if r.blurMips[i] == 0 {
			continue
		}
		if !r.blurMipsVolatile[i] {
			r.cs.msg1(r.blurMips[i], selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
			r.blurMipsVolatile[i] = true
		}
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		total += uint64(mw*mh) * bpp
	}
	return total
}

func (r *Renderer) ensureBlurPyramid(levels int) {
	if levels > blurPyramidLevels {
		levels = blurPyramidLevels
	}
	for i := 0; i < levels; i++ {
		if r.blurMips[i] != 0 {
			if r.blurMipsVolatile[i] {
				r.blurMipsVolatile[i] = false
				prev := r.cs.msg1(r.blurMips[i], selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
				if uint64(prev) == mtlPurgeableStateEmpty {
					if r.blurColorTex == r.blurMips[i] {
						if r.blurColorAtt != 0 {
							r.cs.msg1(r.blurColorAtt, selSetTexture, 0)
						}
						r.blurColorTex = 0
					}
					releaseObj(r.blurMips[i])
					r.blurMips[i] = 0
				}
			}
			if r.blurMips[i] != 0 {
				continue
			}
		}
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		r.blurMips[i] = createPrivateTexture2D(
			r.dev.mtlDev,
			r.pixelFmt,
			mw, mh,
			mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
		)
		r.blurMipsVolatile[i] = false
	}
}

func (r *Renderer) releaseBlurPyramid() {
	for i := range blurPyramidLevels {
		r.blurMipsVolatile[i] = false
		if r.blurMips[i] != 0 {
			if r.blurColorTex == r.blurMips[i] {
				if r.blurColorAtt != 0 {
					r.cs.msg1(r.blurColorAtt, selSetTexture, 0)
				}
				r.blurColorTex = 0
			}
			releaseObj(r.blurMips[i])
			r.blurMips[i] = 0
		}
	}
}

func (r *Renderer) waitAllInFlight() {
	for i := range maxInFlight {
		if r.inflightCmds[i] != 0 {
			r.cs.msg0(r.inflightCmds[i], selWaitUntilCompleted)
			r.cs.releaseObj(r.inflightCmds[i])
			r.inflightCmds[i] = 0
		}
	}
}
