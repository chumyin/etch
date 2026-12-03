//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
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
	texelY    float32
	radiusPx  float32
	opacity   float32
	hasTint   uint32
	layerID   uint32
	scale     float32
	clipCount uint32
	aux0      float32
	aux1      float32
	aux2      float32
	flags     uint32
}

const blurPyramidLevels = 3

// Renderer executes scene.FramePlan command streams on Vulkan 1.2/1.3 using
// VK_KHR_dynamic_rendering, supporting both live Wayland/Metal WSI presentation
// and headless offscreen RGBA8 rendering with deterministic Readback.
type Renderer struct {
	dev *Device
	cs  callScratch

	isOffscreen bool
	host        platform.RenderHost
	wsi         vkSwapchainState
	colorFmt    uint32
	wideGamut   bool

	width  int
	height int
	scale  float32

	slabs     vkSlabRing
	store     *vkUploadStore
	atlasSync gpu.AtlasSync

	// Persistent offscreen color target & host-visible readback buffer.
	offscreenTex vkTex
	readbackBuf  vkBufferMem

	// Transient stencil attachment for ClipStencil layers (prefers LAZILY_ALLOCATED).
	stencilTex vkTex

	// Transient B5 Dual-Kawase backdrop blur mip pyramid textures.
	blurMips [blurPyramidLevels]vkTex

	// Pooled transient render targets & scratch for PassGraph execution.
	passRTs        []vkPassRT
	progTmpRTs     []vkPassRT
	passRTIdx      []int
	passDirtyBuf   [1]image.Rectangle
	imgCopyScratch vkImageCopy

	// Triple-buffered command pools, buffers, fences & WSI semaphores.
	cmdPools       [maxInFlight]vkCommandPool
	cmds           [maxInFlight]vkCommandBuffer
	inFlightFences [maxInFlight]vkFence
	imgAvailSems   [maxInFlight]vkSemaphore
	slotPending    [maxInFlight]bool

	frameIdx  uint64
	frameSeq  atomic.Uint64
	residency platform.ResidencyTier

	// Per-frame transient encoding state (heap-owned inside Renderer -> 0 allocs).
	dirtyScratch [32]image.Rectangle
	dirtyRects   []image.Rectangle
	fu           frameUniforms
	bu           blurUniforms
	psoLocalFmt  uint32
	psoLocal     [3][psoKindCount]vkPipeline
	waitIdleFn   func()

	// Pre-allocated C-ABI call structs so purego //go:uintptrescapes keeps
	// steady-state Render + Present at 0.0 allocs/run.
	cbBeginScratch        vkCommandBufferBeginInfo
	colorAttScratch       vkRenderingAttachmentInfo
	stencilAttScratch     vkRenderingAttachmentInfo
	riScratch             vkRenderingInfo
	vpScratch             vkViewport
	scRectScratch         vkRect2D
	clearAttScratch       vkClearAttachment
	clearRectsScratch     [32]vkClearRect
	siScratch             vkSubmitInfo
	piScratch             vkPresentInfoKHR
	presentRectsScratch   [32]vkRectLayerKHR
	presentRegionScratch  vkPresentRegionKHR
	presentRegionsScratch vkPresentRegionsKHR
	waitStageScratch      uint32
	barScratch            vkImageMemoryBarrier
	blurBars              [1 + blurPyramidLevels]vkImageMemoryBarrier
	regScratch            vkBufferImageCopy
	curTexDS              vkDescriptorSet
	backdropDSScratch     [3]vkDescriptorSet
	curRenderArea         image.Rectangle

	curSlot            int
	transientSnapIdx   int
	curCmd             vkCommandBuffer
	curImgIdx          uint32
	curTargetImg       vkImage
	curTargetVW        vkImageView
	curTargetDS        vkDescriptorSet
	curFullDamage      bool
	hasAcquired        bool
	suboptimal         bool
	composed           bool
	firstSent          bool
	purgedBytes        uint64
	offscreenLastFrame uint64
	uploadSlot         int
	uploadErr          error
	destroyed          atomic.Bool
}

// NewRenderer creates a Vulkan Renderer bound to host's Wayland or Metal surface.
func NewRenderer(dev *Device, host platform.RenderHost) (*Renderer, error) {
	if dev == nil {
		var err error
		dev, err = SharedDevice()
		if err != nil {
			return nil, err
		}
	}
	if host == nil {
		return nil, fmt.Errorf("vulkan: RenderHost is nil")
	}

	native := host.Native()
	surf, err := createPlatformSurface(dev, native)
	if err != nil {
		return nil, err
	}

	w, h, scale := host.Size()
	if scale <= 0 {
		scale = 1
	}
	physW := max(int(math.Round(w*scale)), 1)
	physH := max(int(math.Round(h*scale)), 1)

	r, err := initBaseRenderer(dev, false, vkFormatB8G8R8A8Unorm, physW, physH, float32(scale))
	if err != nil {
		var cs callScratch
		cs.call3(dev.ip.destroySurfaceKHR, dev.inst, uintptr(surf), 0)
		return nil, err
	}
	r.host = host
	r.composed = native.Composed
	r.wsi.surface = surf
	if err := r.rebuildSwapchain(uint32(physW), uint32(physH)); err != nil {
		r.Destroy()
		return nil, err
	}
	return r, nil
}

// NewOffscreenRenderer creates a headless Vulkan Renderer backed by a persistent
// RGBA8_UNORM color attachment with deterministic Readback parity support.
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
	r, err := initBaseRenderer(dev, true, vkFormatR8G8B8A8Unorm, width, height, scale)
	if err != nil {
		return nil, err
	}
	r.Resize(width, height, scale)
	return r, nil
}

func initBaseRenderer(dev *Device, offscreen bool, colorFmt uint32, w, h int, scale float32) (*Renderer, error) {
	slabs, err := newVKSlabRing(dev)
	if err != nil {
		return nil, err
	}
	store, err := newVKUploadStore(dev)
	if err != nil {
		slabs.destroy()
		return nil, err
	}

	r := &Renderer{
		dev:              dev,
		isOffscreen:      offscreen,
		colorFmt:         colorFmt,
		width:            w,
		height:           h,
		scale:            scale,
		slabs:            slabs,
		store:            store,
		transientSnapIdx: -1,
	}
	r.dirtyRects = r.dirtyScratch[:0]
	r.waitIdleFn = r.waitAllInFlightFences
	r.store.ensureCmdFn = r.ensureUploadCmd

	cpCI := vkCommandPoolCreateInfo{
		SType:            vkStructureTypeCommandPoolCreateInfo,
		Flags:            vkCommandPoolCreateTransientBit,
		QueueFamilyIndex: dev.qFamily,
	}
	fCI := vkFenceCreateInfo{
		SType: vkStructureTypeFenceCreateInfo,
		Flags: vkFenceCreateSignaledBit,
	}
	sCI := vkSemaphoreCreateInfo{
		SType: vkStructureTypeSemaphoreCreateInfo,
	}
	for i := range maxInFlight {
		if res := r.cs.call4(dev.dp.createCommandPool, dev.dev, uintptr(unsafe.Pointer(&cpCI)), 0, uintptr(unsafe.Pointer(&r.cmdPools[i]))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkCreateCommandPool", res)
		}
		cbAI := vkCommandBufferAllocateInfo{
			SType:              vkStructureTypeCommandBufferAllocateInfo,
			CommandPool:        r.cmdPools[i],
			Level:              vkCommandBufferLevelPrimary,
			CommandBufferCount: 1,
		}
		if res := r.cs.call3(dev.dp.allocateCommandBuffers, dev.dev, uintptr(unsafe.Pointer(&cbAI)), uintptr(unsafe.Pointer(&r.cmds[i]))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkAllocateCommandBuffers", res)
		}
		if res := r.cs.call4(dev.dp.createFence, dev.dev, uintptr(unsafe.Pointer(&fCI)), 0, uintptr(unsafe.Pointer(&r.inFlightFences[i]))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkCreateFence", res)
		}
		if res := r.cs.call4(dev.dp.createSemaphore, dev.dev, uintptr(unsafe.Pointer(&sCI)), 0, uintptr(unsafe.Pointer(&r.imgAvailSems[i]))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkCreateSemaphore(avail)", res)
		}
	}
	return r, nil
}

// Caps reports capabilities of the Vulkan backend.
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:           gpu.BackendVulkan,
		UnifiedMemory:     r.dev.unifiedMemory,
		PartialDamage:     true,
		SubpixelText:      r.dev.hasDualSrcBlend,
		MemorylessStencil: r.dev.memorylessStencil,
		BackdropBlur:      true,
		NativeCompositor:  !r.isOffscreen,
		WideGamut:         r.wideGamut,
		MaxTextureSize:    max(int(r.dev.pdProps.Limits.MaxImageDimension2D), 8192),
		MaxInFlight:       maxInFlight,
		HardwareMSAA:      1,
	}
}

func (r *Renderer) rebuildSwapchain(w, h uint32) error {
	if r.wsi.surface == 0 {
		return nil
	}
	r.waitAllInFlightFences()
	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.dev.destroyTexture(&r.cs, &r.stencilTex)
	opaque := (r.host == nil || !r.host.ShowsMaterial()) && !r.composed
	if err := r.wsi.initOrRebuild(r.dev, r.store, w, h, opaque); err != nil {
		return err
	}
	r.colorFmt = r.wsi.format
	r.width = int(r.wsi.width)
	r.height = int(r.wsi.height)
	r.suboptimal = false
	return nil
}

// BufferAge reports the age of the next swapchain or offscreen target image.
func (r *Renderer) BufferAge() int {
	if r == nil || r.destroyed.Load() {
		return 0
	}
	if r.isOffscreen {
		if r.offscreenTex.img == 0 || r.offscreenLastFrame == 0 {
			return 0
		}
		return 1
	}
	if r.wsi.swapchain == 0 || len(r.wsi.lastFrames) == 0 {
		return 0
	}
	minLast := r.wsi.lastFrames[0]
	for _, f := range r.wsi.lastFrames {
		if f < minLast {
			minLast = f
		}
	}
	if minLast == 0 {
		return 0
	}
	cur := r.frameSeq.Load()
	if cur < minLast {
		return 0
	}
	return int(cur - minLast + 1)
}

// Resize recreates size-dependent offscreen attachments or WSI swapchain.
func (r *Renderer) Resize(width, height int, scale float32) error {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return gpu.ErrDeviceLost
	}
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	scaleChanged := scale > 0 && r.scale > 0 && scale != r.scale
	if scale > 0 {
		r.scale = scale
	}
	if width == r.width && height == r.height && (!r.isOffscreen || r.offscreenTex.img != 0) && (r.isOffscreen || r.wsi.swapchain != 0) {
		if scaleChanged {
			r.offscreenLastFrame = 0
			clear(r.wsi.lastFrames)
		}
		return nil
	}

	if r.isOffscreen {
		r.waitAllInFlightFences()
		r.width = width
		r.height = height
		r.offscreenLastFrame = 0
		r.releaseBlurPyramid()
		r.releaseAllPassRTs()
		r.dev.destroyTexture(&r.cs, &r.stencilTex)
		oldDS := r.offscreenTex.descSet
		r.dev.destroyTexture(&r.cs, &r.offscreenTex)
		r.offscreenTex = vkTex{}
		nt, ok := r.dev.createTexture2D(
			&r.cs, uint32(width), uint32(height), r.colorFmt,
			vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit,
		)
		if ok {
			nt.descSet = r.store.reuseTexDescriptor(oldDS, nt.view)
			r.offscreenTex = nt
		} else {
			r.store.freeTexDescriptor(oldDS)
		}
	} else if r.wsi.surface != 0 {
		return r.rebuildSwapchain(uint32(width), uint32(height))
	}
	return nil
}

// SetResidency manages explicit 3-tier Vulkan memory allocation & deallocation.
func (r *Renderer) SetResidency(tier platform.ResidencyTier) {
	r.residency = tier
	waited := false
	var extraReleased uint64
	if tier == platform.ResidencyTier1A || tier == platform.ResidencyTier1B ||
		tier == platform.ResidencyHidden || tier == platform.ResidencyLowMemory {
		if r.hasBlurMips() || len(r.passRTs) > 0 {
			r.waitAllInFlightFences()
			waited = true
			extraReleased += r.releaseBlurPyramid() + r.releaseAllPassRTs()
		}
	}
	if tier == platform.ResidencyTier1B || tier == platform.ResidencyHidden || tier == platform.ResidencyLowMemory {
		if r.readbackBuf.capBytes > 0 {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			extraReleased += r.readbackBuf.capBytes
			r.readbackBuf.destroy(&r.cs, r.dev)
		}
		if r.slabs.hasOversized(maxIdleStagingBytes) {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			extraReleased += r.slabs.trim(maxIdleStagingBytes)
		}
	}
	if tier == platform.ResidencyLowMemory {
		if r.stencilTex.img != 0 || r.stencilTex.view != 0 || r.stencilTex.mem != 0 {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			extraReleased += r.stencilTex.byteSize
			r.dev.destroyTexture(&r.cs, &r.stencilTex)
		}
	}
	waitFn := r.waitIdleFn
	if waited {
		waitFn = nil
	}
	r.purgedBytes = extraReleased + applyResidency(r.dev, tier, r.frameSeq.Load(), r.store, &r.atlasSync, waitFn)
}

// Destroy waits for all in-flight fences on this renderer and frees its Vulkan objects.
func (r *Renderer) Destroy() {
	if r == nil || !r.destroyed.CompareAndSwap(false, true) {
		return
	}
	r.curCmd = 0
	r.hasAcquired = false
	r.offscreenLastFrame = 0
	if r.dev == nil || r.dev.closed.Load() {
		return
	}
	r.waitAllInFlightFences()
	r.wsi.destroyAll(r.dev, r.store)
	if r.store != nil && r.offscreenTex.descSet != 0 {
		r.store.freeTexDescriptor(r.offscreenTex.descSet)
		r.offscreenTex.descSet = 0
	}
	r.dev.destroyTexture(&r.cs, &r.offscreenTex)
	r.dev.destroyTexture(&r.cs, &r.stencilTex)
	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.readbackBuf.destroy(&r.cs, r.dev)
	r.slabs.destroy()
	if r.store != nil {
		r.store.destroy()
		r.store = nil
	}
	for i := range maxInFlight {
		if r.inFlightFences[i] != 0 {
			r.cs.call3NoPtr(r.dev.dp.destroyFence, r.dev.dev, uintptr(r.inFlightFences[i]), 0)
			r.inFlightFences[i] = 0
		}
		if r.imgAvailSems[i] != 0 {
			r.cs.call3NoPtr(r.dev.dp.destroySemaphore, r.dev.dev, uintptr(r.imgAvailSems[i]), 0)
			r.imgAvailSems[i] = 0
		}
		if r.cmdPools[i] != 0 {
			r.cs.call3NoPtr(r.dev.dp.destroyCommandPool, r.dev.dev, uintptr(r.cmdPools[i]), 0)
			r.cmdPools[i] = 0
		}
	}
}

func (r *Renderer) anySlotPending() bool {
	for i := range maxInFlight {
		if r.slotPending[i] {
			return true
		}
	}
	return false
}

func (r *Renderer) waitAllInFlightFences() {
	if r.dev == nil || r.dev.dev == 0 {
		return
	}
	var fences [maxInFlight]vkFence
	var slots [maxInFlight]int
	n := 0
	for i := range maxInFlight {
		if r.slotPending[i] && r.inFlightFences[i] != 0 {
			fences[n] = r.inFlightFences[i]
			slots[n] = i
			n++
		}
	}
	if n > 0 {
		if res := r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, uintptr(n), uintptr(unsafe.Pointer(&fences[0])), uintptr(vkTrue), ^uintptr(0)); res == vkErrorDeviceLost {
			r.dev.invalidateOnDeviceLost()
		}
		for j := 0; j < n; j++ {
			r.slotPending[slots[j]] = false
		}
	}
	if r.store != nil && !r.anySlotPending() {
		for i := range maxInFlight {
			r.store.gcSlot(i)
		}
	}
}

func (r *Renderer) pipeline(kind psoKind, stencilMode uint8) (vkPipeline, error) {
	if r.psoLocalFmt != r.colorFmt {
		r.psoLocal = [3][psoKindCount]vkPipeline{}
		r.psoLocalFmt = r.colorFmt
	}
	if int(stencilMode) < 3 && int(kind) < psoKindCount {
		if p := r.psoLocal[stencilMode][kind]; p != 0 {
			return p, nil
		}
	}
	p, err := r.dev.pipeline(kind, r.colorFmt, stencilMode)
	if err == nil && int(stencilMode) < 3 && int(kind) < psoKindCount {
		r.psoLocal[stencilMode][kind] = p
	}
	return p, err
}

func (r *Renderer) bindSlabs(cmd vkCommandBuffer, slotIdx int, layout vkPipelineLayout) {
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(layout), 0, 1, uintptr(unsafe.Pointer(&r.slabs.descSets[slotIdx])), 0, 0)
	r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(layout),
		vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.fu), uintptr(unsafe.Pointer(&r.fu)))
}

func (r *Renderer) ensureUploadCmd() vkCommandBuffer {
	if r.curCmd != 0 {
		return r.curCmd
	}
	slotIdx := r.uploadSlot
	cmd := r.cmds[slotIdx]
	if res := r.cs.call3NoPtr(r.dev.dp.resetCommandPool, r.dev.dev, uintptr(r.cmdPools[slotIdx]), 0); res != vkSuccess {
		r.uploadErr = r.dev.vkErr("vkResetCommandPool", res)
		return 0
	}
	r.cbBeginScratch = vkCommandBufferBeginInfo{
		SType: vkStructureTypeCommandBufferBeginInfo,
		Flags: vkCommandBufferUsageOneTimeSubmitBit,
	}
	if res := r.cs.call2(r.dev.dp.beginCommandBuffer, cmd, uintptr(unsafe.Pointer(&r.cbBeginScratch))); res != vkSuccess {
		r.uploadErr = r.dev.vkErr("vkBeginCommandBuffer", res)
		return 0
	}
	r.curCmd = cmd
	return cmd
}

func (r *Renderer) syncPlanImages(plan *scene.FramePlan, res gpu.Resources, frame uint64) {
	if res.Images == nil {
		return
	}
	r.store.sweepEvictedImages(res.Images)
	if plan.Flags&scene.PlanHasImages != 0 {
		var prevImgID uint16
		for i := range plan.Batches {
			if plan.Batches[i].Shader == scene.ShaderImage {
				imgID := uint16(plan.Batches[i].AtlasPage)
				if imgID != prevImgID {
					r.store.prepareImage(imgID, res.Images, frame)
					prevImgID = imgID
				}
			}
		}
	}
}

func (r *Renderer) submitUploadOnly(slotIdx int) error {
	cmd := r.curCmd
	r.curCmd = 0
	if cmd == 0 {
		return nil
	}
	if res := r.cs.call1NoPtr(r.dev.dp.endCommandBuffer, cmd); res != vkSuccess {
		return r.dev.vkErr("vkEndCommandBuffer(upload)", res)
	}
	fence := r.inFlightFences[slotIdx]
	if res := r.cs.call3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx]))); res != vkSuccess {
		return r.dev.vkErr("vkResetFences(upload)", res)
	}
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slotIdx],
	}
	r.dev.queueMu.Lock()
	subRes := r.cs.call4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	if subRes == vkSuccess {
		r.slotPending[slotIdx] = true
	}
	r.dev.queueMu.Unlock()
	if subRes != vkSuccess {
		return r.dev.vkErr("vkQueueSubmit(upload)", subRes)
	}
	r.frameIdx++
	if r.isOffscreen {
		if res := r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx])), uintptr(vkTrue), ^uintptr(0)); res != vkSuccess {
			return r.dev.vkErr("vkWaitForFences(upload)", res)
		}
		r.slotPending[slotIdx] = false
		r.store.gcSlot(slotIdx)
	}
	return nil
}

func stencilAspectMask(fmt uint32) vkFlags {
	if fmt == vkFormatD24UnormS8Uint || fmt == vkFormatD32SfloatS8Uint {
		return vkImageAspectDepthBit | vkImageAspectStencilBit
	}
	return vkImageAspectStencilBit
}

// Render records atlas uploads (B1), UMA slab sync, B5 blur passes, B3 partial
// damage, and instanced draw calls onto the triple-buffered command buffer.
func (r *Renderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return stats, gpu.ErrDeviceLost
	}
	if plan == nil {
		return stats, nil
	}

	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		if err := r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale); err != nil {
			return stats, err
		}
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	if r.residency != platform.ResidencyActive {
		r.purgedBytes = applyResidency(r.dev, platform.ResidencyActive, r.frameSeq.Load(), r.store, &r.atlasSync, nil)
		r.residency = platform.ResidencyActive
	}

	needStencil := plan.Flags&scene.PlanHasStencil != 0
	if needStencil {
		r.ensureStencilAttachment()
	}

	slotIdx := int(r.frameIdx % maxInFlight)
	if r.slotPending[slotIdx] {
		if waitRes := r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx])), uintptr(vkTrue), ^uintptr(0)); waitRes != vkSuccess {
			return stats, r.dev.vkErr("vkWaitForFences", waitRes)
		}
		r.slotPending[slotIdx] = false
		r.store.gcSlot(slotIdx)
	} else if !r.anySlotPending() {
		r.store.gcSlot(slotIdx)
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	r.dirtyRects = r.dirtyScratch[:0]
	fullDamage := plan.FullDamage || plan.BufferAge == 0
	if !fullDamage {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if !clamped.Empty() {
				r.dirtyRects = append(r.dirtyRects, clamped)
			}
		}
	}

	// Always sync dirty slabs/layers/clips/params/brushes and flush pending atlas/image uploads,
	// even when len(DamageRects) == 0 && !FullDamage, so incremental updates are never dropped.
	r.slabs.syncSlot(slotIdx, plan)

	canSkipRender := !fullDamage && len(r.dirtyRects) == 0 &&
		((r.isOffscreen && r.offscreenTex.layout != vkImageLayoutUndefined && r.offscreenLastFrame != 0) ||
			(!r.isOffscreen && r.wsi.swapchain != 0 && !r.wsi.hasUndefinedLayout() && !r.wsi.hasUnrenderedImage()))
	if canSkipRender {
		r.uploadSlot = slotIdx
		r.uploadErr = nil
		r.curCmd = 0
		r.hasAcquired = false
		r.store.beginUploads(0, slotIdx)
		r.atlasSync.Sync(res, r.store)
		r.syncPlanImages(plan, res, r.frameSeq.Load())
		r.store.endUploads()
		if r.uploadErr != nil {
			r.curCmd = 0
			return stats, r.uploadErr
		}
		if r.curCmd != 0 {
			if err := r.submitUploadOnly(slotIdx); err != nil {
				return stats, err
			}
		}
		stats.UploadedBytes = r.store.uploadedBytes
		stats.StagedCopies = r.store.stagedCopies
		stats.PurgeableBytes = r.purgedBytes
		stats.EncodeNS = time.Since(start).Nanoseconds()
		return stats, nil
	}

	r.hasAcquired = false
	r.suboptimal = false
	var targetImg vkImage
	var targetVW vkImageView
	var targetDS vkDescriptorSet
	var oldTargetLayout uint32
	if r.isOffscreen {
		targetImg = r.offscreenTex.img
		targetVW = r.offscreenTex.view
		targetDS = r.offscreenTex.descSet
		oldTargetLayout = r.offscreenTex.layout
		if r.offscreenLastFrame == 0 {
			fullDamage = true
		}
	} else {
		if r.wsi.swapchain == 0 {
			if err := r.rebuildSwapchain(uint32(r.width), uint32(r.height)); err != nil {
				return stats, err
			}
		}
		acqRes := r.cs.call6(r.dev.dp.acquireNextImageKHR, r.dev.dev, uintptr(r.wsi.swapchain),
			^uintptr(0), uintptr(r.imgAvailSems[slotIdx]), 0, uintptr(unsafe.Pointer(&r.curImgIdx)))
		if acqRes == vkErrorOutOfDateKHR {
			if err := r.rebuildSwapchain(uint32(r.width), uint32(r.height)); err != nil {
				return stats, err
			}
			return stats, gpu.ErrFrameSkipped
		}
		if acqRes != vkSuccess && acqRes != vkSuboptimalKHR {
			return stats, r.dev.vkErr("vkAcquireNextImageKHR", acqRes)
		}
		r.suboptimal = acqRes == vkSuboptimalKHR
		r.hasAcquired = true
		imgIdx := r.curImgIdx
		targetImg = r.wsi.images[imgIdx]
		targetVW = r.wsi.views[imgIdx]
		targetDS = r.wsi.descSets[imgIdx]
		oldTargetLayout = r.wsi.layouts[imgIdx]
		if r.wsi.lastFrames[imgIdx] == 0 {
			fullDamage = true
		}
	}

	// Never LOAD an UNDEFINED target image: force fullDamage on first touch.
	if oldTargetLayout == vkImageLayoutUndefined {
		fullDamage = true
	}
	if fullDamage {
		r.dirtyRects = append(r.dirtyScratch[:0], fullRect)
		stats.FullDamage = true
	}
	r.curFullDamage = fullDamage
	stats.DamageRects = uint32(len(r.dirtyRects))

	var damageUnion image.Rectangle
	if fullDamage {
		damageUnion = fullRect
	} else if !plan.DamageUnion.Empty() {
		damageUnion = plan.DamageUnion.Intersect(fullRect)
	} else {
		for _, dr := range r.dirtyRects {
			damageUnion = damageUnion.Union(dr)
		}
	}

	r.uploadSlot = slotIdx
	r.uploadErr = nil
	r.curCmd = 0
	cmd := r.ensureUploadCmd()
	if cmd == 0 {
		r.hasAcquired = false
		return stats, r.uploadErr
	}

	r.frameIdx++
	frame := r.frameSeq.Add(1)
	r.curSlot = slotIdx
	r.curCmd = cmd
	r.curTargetImg = targetImg
	r.curTargetVW = targetVW
	r.curTargetDS = targetDS

	// Run B1 staged atlas/image uploads.
	r.store.beginUploads(cmd, slotIdx)
	r.store.ensureWhiteTex()
	r.atlasSync.Sync(res, r.store)
	r.syncPlanImages(plan, res, frame)
	r.store.endUploads()

	// Transition render target -> COLOR_ATTACHMENT_OPTIMAL.
	srcStage := uint32(vkPipelineStageTopOfPipeBit)
	srcAcc := uint32(0)
	if oldTargetLayout == vkImageLayoutTransferSrcOptimal {
		srcStage = vkPipelineStageTransferBit
		srcAcc = vkAccessTransferReadBit
	} else if oldTargetLayout == vkImageLayoutColorAttachmentOptimal {
		srcStage = vkPipelineStageColorAttachmentOutputBit
		srcAcc = vkAccessColorAttachmentWriteBit
	} else if oldTargetLayout == vkImageLayoutPresentSrcKHR {
		srcStage = vkPipelineStageBottomOfPipeBit
		srcAcc = 0
	} else if oldTargetLayout == vkImageLayoutShaderReadOnlyOptimal {
		srcStage = vkPipelineStageFragmentShaderBit
		srcAcc = vkAccessShaderReadBit
	}
	if oldTargetLayout != vkImageLayoutColorAttachmentOptimal {
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, targetImg, vkImageAspectColorBit,
			oldTargetLayout, vkImageLayoutColorAttachmentOptimal,
			srcAcc, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
			srcStage, vkPipelineStageColorAttachmentOutputBit)
	}
	if needStencil && r.stencilTex.img != 0 && r.stencilTex.layout != vkImageLayoutDepthStencilAttachmentOptimal {
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, r.stencilTex.img, stencilAspectMask(r.dev.stencilFmt),
			r.stencilTex.layout, vkImageLayoutDepthStencilAttachmentOptimal,
			0, vkAccessDepthStencilReadBit|vkAccessDepthStencilWriteBit,
			vkPipelineStageTopOfPipeBit, vkPipelineStageEarlyFragmentTestsBit)
		r.stencilTex.layout = vkImageLayoutDepthStencilAttachmentOptimal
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

	var stencilVW vkImageView
	if needStencil && r.stencilTex.view != 0 {
		stencilVW = r.stencilTex.view
	}

	if len(r.dirtyRects) > 0 {
		clearFull := fullDamage || (len(r.dirtyRects) == 1 && r.dirtyRects[0] == fullRect)
		renderArea := fullRect
		colorLoad := uint32(vkAttachmentLoadOpLoad)
		if clearFull {
			colorLoad = vkAttachmentLoadOpClear
		} else if len(r.dirtyRects) == 1 {
			renderArea = r.dirtyRects[0]
			colorLoad = vkAttachmentLoadOpClear
		} else if !damageUnion.Empty() {
			renderArea = damageUnion
		}
		abortRender := func(err error) (gpu.FrameStats, error) {
			_ = r.cs.call1NoPtr(r.dev.dp.endCommandBuffer, cmd)
			r.curCmd = 0
			r.hasAcquired = false
			return stats, err
		}

		rootT := vkTargetInfo{
			img:            targetImg,
			vw:             targetVW,
			ds:             targetDS,
			stencilVW:      stencilVW,
			stencilImg:     r.stencilTex.img,
			w:              r.width,
			h:              r.height,
			canSample:      targetDS != 0,
			canTransferSrc: r.isOffscreen || r.wsi.canTransferSrc,
			needStencil:    stencilVW != 0,
		}

		defer func() {
			if len(r.passRTs) > 0 {
				r.releaseFramePassRTs(frame)
			}
		}()
		if plan.Flags&scene.PlanHasPasses != 0 && len(plan.Passes) > 0 {
			if err := r.renderPassGraph(cmd, rootT, renderArea, colorLoad, plan, res, scale, frame, damageUnion, &stats); err != nil {
				return abortRender(err)
			}
		} else {
			r.beginDynamicRenderingRect(cmd, targetVW, stencilVW, r.width, r.height, renderArea, colorLoad, vkAttachmentLoadOpClear)
			if colorLoad == vkAttachmentLoadOpLoad {
				r.clearDirtyColorRects(cmd)
			}
			st := vkBatchState{}
			if stencilVW != 0 {
				st.stBase = stencilModeDisabled
			}
			if err := r.encodeBatches(cmd, rootT, &st, plan.Batches, plan, res, scale, frame, damageUnion, &stats); err != nil {
				r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)
				return abortRender(err)
			}
			r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)
		}
	}
	if r.isOffscreen {
		r.offscreenTex.layout = vkImageLayoutColorAttachmentOptimal
		if len(r.dirtyRects) > 0 {
			r.offscreenLastFrame = frame
		}
	} else {
		r.wsi.layouts[r.curImgIdx] = vkImageLayoutColorAttachmentOptimal
		if len(r.dirtyRects) > 0 {
			r.wsi.lastFrames[r.curImgIdx] = frame
		}
	}

	stats.UploadedBytes = r.store.uploadedBytes
	stats.StagedCopies = r.store.stagedCopies
	stats.PurgeableBytes = r.purgedBytes
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

// Present finishes recording, submits the Vulkan command buffer onto the shared
// graphics queue, and presents the swapchain image (when WSI-backed) or waits
// cleanly on the offscreen fence when headless.
func (r *Renderer) Present() error {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return gpu.ErrDeviceLost
	}
	if r.curCmd == 0 {
		return nil
	}
	cmd := r.curCmd
	r.curCmd = 0
	slot := r.curSlot

	if !r.isOffscreen && r.hasAcquired {
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, r.curTargetImg, vkImageAspectColorBit,
			vkImageLayoutColorAttachmentOptimal, vkImageLayoutPresentSrcKHR,
			vkAccessColorAttachmentWriteBit, 0,
			vkPipelineStageColorAttachmentOutputBit, vkPipelineStageBottomOfPipeBit)
		r.wsi.layouts[r.curImgIdx] = vkImageLayoutPresentSrcKHR
	}

	if res := r.cs.call1NoPtr(r.dev.dp.endCommandBuffer, cmd); res != vkSuccess {
		return r.dev.vkErr("vkEndCommandBuffer", res)
	}

	r.waitStageScratch = vkPipelineStageColorAttachmentOutputBit
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slot],
	}
	if r.hasAcquired {
		r.siScratch.WaitSemaphoreCount = 1
		r.siScratch.PWaitSemaphores = &r.imgAvailSems[slot]
		r.siScratch.PWaitDstStageMask = &r.waitStageScratch
		r.siScratch.SignalSemaphoreCount = 1
		r.siScratch.PSignalSemaphores = &r.wsi.renderDoneSems[r.curImgIdx]
	}

	fence := r.inFlightFences[slot]
	if res := r.cs.call3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot]))); res != vkSuccess {
		return r.dev.vkErr("vkResetFences", res)
	}
	r.dev.queueMu.Lock()
	subRes := r.cs.call4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	if subRes == vkSuccess {
		r.slotPending[slot] = true
	}
	var presRes vkResult
	if subRes == vkSuccess && !r.isOffscreen && r.hasAcquired {
		r.piScratch = vkPresentInfoKHR{
			SType:              vkStructureTypePresentInfoKHR,
			WaitSemaphoreCount: 1,
			PWaitSemaphores:    &r.wsi.renderDoneSems[r.curImgIdx],
			SwapchainCount:     1,
			PSwapchains:        &r.wsi.swapchain,
			PImageIndices:      &r.curImgIdx,
		}
		if r.dev.hasIncrementalPresent && !r.curFullDamage && len(r.dirtyRects) > 0 && len(r.dirtyRects) <= len(r.presentRectsScratch) {
			n := len(r.dirtyRects)
			for i := 0; i < n; i++ {
				dr := r.dirtyRects[i]
				r.presentRectsScratch[i] = vkRectLayerKHR{
					Offset: vkOffset2D{X: int32(dr.Min.X), Y: int32(dr.Min.Y)},
					Extent: vkExtent2D{Width: uint32(dr.Dx()), Height: uint32(dr.Dy())},
					Layer:  0,
				}
			}
			r.presentRegionScratch = vkPresentRegionKHR{
				RectangleCount: uint32(n),
				PRectangles:    &r.presentRectsScratch[0],
			}
			r.presentRegionsScratch = vkPresentRegionsKHR{
				SType:          vkStructureTypePresentRegionsKHR,
				SwapchainCount: 1,
				PRegions:       &r.presentRegionScratch,
			}
			r.piScratch.PNext = uintptr(unsafe.Pointer(&r.presentRegionsScratch))
		}
		presRes = r.cs.call2(r.dev.dp.queuePresentKHR, r.dev.queue, uintptr(unsafe.Pointer(&r.piScratch)))
		runtime.KeepAlive(r)
	}
	r.dev.queueMu.Unlock()
	if subRes != vkSuccess {
		return r.dev.vkErr("vkQueueSubmit", subRes)
	}
	if presRes == vkErrorOutOfDateKHR || presRes == vkSuboptimalKHR || r.suboptimal {
		if err := r.rebuildSwapchain(uint32(r.width), uint32(r.height)); err != nil {
			return err
		}
		if presRes == vkErrorOutOfDateKHR {
			return gpu.ErrFrameSkipped
		}
	} else if presRes < 0 {
		return r.dev.vkErr("vkQueuePresentKHR", presRes)
	}

	if r.isOffscreen {
		if res := r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)); res != vkSuccess {
			return r.dev.vkErr("vkWaitForFences(offscreen)", res)
		}
		r.slotPending[slot] = false
		r.store.gcSlot(slot)
	}
	if r.host != nil && !r.firstSent {
		r.firstSent = true
		r.host.FirstFrame()
	}
	return nil
}

// Readback copies the offscreen RGBA8_UNORM color attachment into dst.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return 0, 0, 0, false
	}
	if !r.isOffscreen || r.offscreenTex.img == 0 || r.width <= 0 || r.height <= 0 {
		return 0, 0, 0, false
	}
	stride = r.width * 4
	need := stride * r.height
	if len(dst) < need {
		return stride, r.width, r.height, false
	}

	if r.curCmd != 0 {
		if err := r.Present(); err != nil {
			return 0, 0, 0, false
		}
	}

	r.readbackBuf.ensure(&r.cs, r.dev, uint64(need), vkBufferUsageTransferDstBit, vkMemoryPropertyHostCachedBit)
	if r.readbackBuf.buf == 0 || r.readbackBuf.ptr == nil {
		return 0, 0, 0, false
	}

	slot := r.curSlot
	fence := r.inFlightFences[slot]
	if r.slotPending[slot] {
		if r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)) != vkSuccess {
			return 0, 0, 0, false
		}
		r.slotPending[slot] = false
		r.store.gcSlot(slot)
	}

	cmd := r.cmds[slot]
	_ = r.cs.call3NoPtr(r.dev.dp.resetCommandPool, r.dev.dev, uintptr(r.cmdPools[slot]), 0)
	r.cbBeginScratch = vkCommandBufferBeginInfo{
		SType: vkStructureTypeCommandBufferBeginInfo,
		Flags: vkCommandBufferUsageOneTimeSubmitBit,
	}
	r.cs.call2(r.dev.dp.beginCommandBuffer, cmd, uintptr(unsafe.Pointer(&r.cbBeginScratch)))

	oldLayout := r.offscreenTex.layout
	if oldLayout != vkImageLayoutTransferSrcOptimal {
		srcStage := uint32(vkPipelineStageAllCommandsBit)
		srcAcc := uint32(vkAccessColorAttachmentWriteBit)
		if oldLayout == vkImageLayoutColorAttachmentOptimal {
			srcStage = vkPipelineStageColorAttachmentOutputBit
		}
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, r.offscreenTex.img, vkImageAspectColorBit,
			oldLayout, vkImageLayoutTransferSrcOptimal,
			srcAcc, vkAccessTransferReadBit,
			srcStage, vkPipelineStageTransferBit)
		r.offscreenTex.layout = vkImageLayoutTransferSrcOptimal
	}

	r.regScratch = vkBufferImageCopy{
		BufferRowLength:   uint32(r.width),
		BufferImageHeight: uint32(r.height),
		ImageSubresource: vkImageSubresourceLayers{
			AspectMask: vkImageAspectColorBit,
			LayerCount: 1,
		},
		ImageExtent: vkExtent3D{Width: uint32(r.width), Height: uint32(r.height), Depth: 1},
	}
	r.cs.call6(r.dev.dp.cmdCopyImageToBuffer, cmd,
		uintptr(r.offscreenTex.img), uintptr(vkImageLayoutTransferSrcOptimal),
		uintptr(r.readbackBuf.buf), 1, uintptr(unsafe.Pointer(&r.regScratch)))

	r.cs.call1NoPtr(r.dev.dp.endCommandBuffer, cmd)

	if r.cs.call3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot]))) != vkSuccess {
		return 0, 0, 0, false
	}
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slot],
	}
	r.dev.queueMu.Lock()
	subRes := r.cs.call4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	if subRes == vkSuccess {
		r.slotPending[slot] = true
	}
	r.dev.queueMu.Unlock()
	if subRes != vkSuccess {
		_ = r.dev.vkErr("vkQueueSubmit(readback)", subRes)
		return 0, 0, 0, false
	}
	if waitRes := r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)); waitRes != vkSuccess {
		_ = r.dev.vkErr("vkWaitForFences(readback)", waitRes)
		return 0, 0, 0, false
	}
	r.slotPending[slot] = false
	r.store.gcSlot(slot)

	src := unsafe.Slice((*byte)(r.readbackBuf.ptr), need)
	copy(dst[:need], src)
	return stride, r.width, r.height, true
}

func (r *Renderer) clearDirtyColorRects(cmd vkCommandBuffer) {
	r.clearAttScratch = vkClearAttachment{
		AspectMask:      vkImageAspectColorBit,
		ColorAttachment: 0,
	}
	for off := 0; off < len(r.dirtyRects); off += len(r.clearRectsScratch) {
		n := min(len(r.dirtyRects)-off, len(r.clearRectsScratch))
		for i := 0; i < n; i++ {
			dr := r.dirtyRects[off+i]
			r.clearRectsScratch[i] = vkClearRect{
				Rect: vkRect2D{
					Offset: vkOffset2D{X: int32(dr.Min.X), Y: int32(dr.Min.Y)},
					Extent: vkExtent2D{Width: uint32(dr.Dx()), Height: uint32(dr.Dy())},
				},
				LayerCount: 1,
			}
		}
		r.cs.call5(r.dev.dp.cmdClearAttachments, cmd,
			1, uintptr(unsafe.Pointer(&r.clearAttScratch)),
			uintptr(n), uintptr(unsafe.Pointer(&r.clearRectsScratch[0])))
	}
}

func (r *Renderer) clearStencilAttachment(cmd vkCommandBuffer, area image.Rectangle) {
	if area.Empty() {
		return
	}
	r.clearAttScratch = vkClearAttachment{
		AspectMask: vkImageAspectStencilBit,
	}
	r.clearRectsScratch[0] = vkClearRect{
		Rect: vkRect2D{
			Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
			Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
		},
		LayerCount: 1,
	}
	r.cs.call5(r.dev.dp.cmdClearAttachments, cmd,
		1, uintptr(unsafe.Pointer(&r.clearAttScratch)),
		1, uintptr(unsafe.Pointer(&r.clearRectsScratch[0])))
}

func (r *Renderer) beginDynamicRenderingArea(cmd vkCommandBuffer, colorVW, stencilVW vkImageView, w, h int, colorLoad, stencilLoad uint32) {
	r.beginDynamicRenderingRect(cmd, colorVW, stencilVW, w, h, image.Rect(0, 0, w, h), colorLoad, stencilLoad)
}

func (r *Renderer) beginDynamicRenderingRect(cmd vkCommandBuffer, colorVW, stencilVW vkImageView, w, h int, renderArea image.Rectangle, colorLoad, stencilLoad uint32) {
	r.curRenderArea = renderArea
	r.colorAttScratch = vkRenderingAttachmentInfo{
		SType:       vkStructureTypeRenderingAttachmentInfo,
		ImageView:   colorVW,
		ImageLayout: vkImageLayoutColorAttachmentOptimal,
		LoadOp:      colorLoad,
		StoreOp:     vkAttachmentStoreOpStore,
	}
	var pStencil *vkRenderingAttachmentInfo
	if stencilVW != 0 {
		r.stencilAttScratch = vkRenderingAttachmentInfo{
			SType:       vkStructureTypeRenderingAttachmentInfo,
			ImageView:   stencilVW,
			ImageLayout: vkImageLayoutDepthStencilAttachmentOptimal,
			LoadOp:      stencilLoad,
			StoreOp:     vkAttachmentStoreOpDontCare,
		}
		pStencil = &r.stencilAttScratch
	}
	r.riScratch = vkRenderingInfo{
		SType: vkStructureTypeRenderingInfo,
		RenderArea: vkRect2D{
			Offset: vkOffset2D{X: int32(renderArea.Min.X), Y: int32(renderArea.Min.Y)},
			Extent: vkExtent2D{Width: uint32(renderArea.Dx()), Height: uint32(renderArea.Dy())},
		},
		LayerCount:           1,
		ColorAttachmentCount: 1,
		PColorAttachments:    &r.colorAttScratch,
		PStencilAttachment:   pStencil,
	}
	r.cs.call2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.riScratch)))
	r.vpScratch = vkViewport{
		X:        0,
		Y:        0,
		Width:    float32(w),
		Height:   float32(h),
		MinDepth: 0,
		MaxDepth: 1,
	}
	r.cs.call4(r.dev.dp.cmdSetViewport, cmd, 0, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
}

func blurMipROI(bx0, by0, bx1, by1 float32, fullW, fullH, dstW, dstH, padMip int) vkRect2D {
	if fullW <= 0 || fullH <= 0 || dstW <= 0 || dstH <= 0 {
		return vkRect2D{}
	}
	sx := float64(dstW) / float64(fullW)
	sy := float64(dstH) / float64(fullH)
	x0 := max(int(math.Floor(float64(bx0)*sx))-padMip, 0)
	y0 := max(int(math.Floor(float64(by0)*sy))-padMip, 0)
	x1 := min(int(math.Ceil(float64(bx1)*sx))+padMip, dstW)
	y1 := min(int(math.Ceil(float64(by1)*sy))+padMip, dstH)
	if x1 <= x0 || y1 <= y0 {
		return vkRect2D{}
	}
	return vkRect2D{
		Offset: vkOffset2D{X: int32(x0), Y: int32(y0)},
		Extent: vkExtent2D{Width: uint32(x1 - x0), Height: uint32(y1 - y0)},
	}
}

func (r *Renderer) resolveClipMaskDS(hasShapeAtlas bool, layer *scene.LayerGPU, clips []scene.ClipNodeGPU) (vkDescriptorSet, uint32) {
	if hasShapeAtlas {
		if page, ok := gpu.ResolveClipMaskPage(*layer, clips); ok {
			if ds := r.store.atlasDescriptor(scene.AtlasShape, atlas.PageID(page)); ds != 0 {
				return ds, 1
			}
		}
	}
	return r.store.whiteTex.descSet, 0
}

func (r *Renderer) encodeBackdropBlur(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	p *scene.Primitive,
	layer *scene.LayerGPU,
	params []scene.ParamEntry,
	xforms3D []scene.Transform3DGPU,
	scale float32,
	clipCount uint32,
	batchClip image.Rectangle,
	damageUnion image.Rectangle,
	clipDS vkDescriptorSet,
	hasClipMask uint32,
	frame uint64,
) (reopened bool, err error) {
	rScale := float32(1)
	if !layer.IsTransform3D() {
		_, _, rScale = gpu.TransformScale(layer.Transform)
	}
	radiusPx := p.Extra[0] * rScale * scale
	if radiusPx < 0 {
		radiusPx = 0
	}
	var bx0, by0, bx1, by1 float32
	if layer.IsTransform3D() {
		idx := int(layer.Transform[0])
		if idx < 0 || idx >= len(xforms3D) {
			return false, nil
		}
		wb, ok := scene.ProjectRect(xforms3D[idx].M, platform.RectF{
			X: float64(p.Bounds[0]),
			Y: float64(p.Bounds[1]),
			W: float64(p.Bounds[2]),
			H: float64(p.Bounds[3]),
		})
		if !ok {
			return false, nil
		}
		bx0 = float32(wb.X) * scale
		by0 = float32(wb.Y) * scale
		bx1 = float32(wb.X+wb.W) * scale
		by1 = float32(wb.Y+wb.H) * scale
	} else {
		x0, y0 := p.Bounds[0], p.Bounds[1]
		x1, y1 := x0+p.Bounds[2], y0+p.Bounds[3]
		tx0 := layer.Transform[0]*x0 + layer.Transform[2]*y0 + layer.Transform[4]
		ty0 := layer.Transform[1]*x0 + layer.Transform[3]*y0 + layer.Transform[5]
		tx1 := layer.Transform[0]*x1 + layer.Transform[2]*y0 + layer.Transform[4]
		ty1 := layer.Transform[1]*x1 + layer.Transform[3]*y0 + layer.Transform[5]
		tx2 := layer.Transform[0]*x0 + layer.Transform[2]*y1 + layer.Transform[4]
		ty2 := layer.Transform[1]*x0 + layer.Transform[3]*y1 + layer.Transform[5]
		tx3 := layer.Transform[0]*x1 + layer.Transform[2]*y1 + layer.Transform[4]
		ty3 := layer.Transform[1]*x1 + layer.Transform[3]*y1 + layer.Transform[5]
		bx0 = min(tx0, min(tx1, min(tx2, tx3))) * scale
		by0 = min(ty0, min(ty1, min(ty2, ty3))) * scale
		bx1 = max(tx0, max(tx1, max(tx2, tx3))) * scale
		by1 = max(ty0, max(ty1, max(ty2, ty3))) * scale
	}

	padPx := max(int(math.Ceil(float64(radiusPx*2))), 8)
	damagedROI := damageUnion.Inset(-padPx).Intersect(batchClip)
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	blurRect := image.Rect(
		int(math.Floor(float64(bx0))),
		int(math.Floor(float64(by0))),
		int(math.Ceil(float64(bx1))),
		int(math.Ceil(float64(by1))),
	).Intersect(damagedROI).Intersect(targetRect)
	if blurRect.Empty() {
		return false, nil
	}

	downPSO, err := r.pipeline(psoBlurDown, stencilModeNone)
	if err != nil {
		return false, err
	}
	stComp := uint8(stencilModeNone)
	if t.stencilVW != 0 {
		stComp = stencilModeDisabled
	}
	compPSO, err := r.pipeline(psoBackdropComposite, stComp)
	if err != nil {
		return false, err
	}

	r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)
	if r.transientSnapIdx >= 0 && r.transientSnapIdx < len(r.passRTs) {
		r.passRTs[r.transientSnapIdx].inUse = false
	}
	r.transientSnapIdx = -1

	localBlur := blurRect.Sub(image.Pt(t.origX, t.origY))
	rx0 := float32(localBlur.Min.X)
	ry0 := float32(localBlur.Min.Y)
	rx1 := float32(localBlur.Max.X)
	ry1 := float32(localBlur.Max.Y)

	isProgressive := p.Flags&scene.PrimFlagProgressiveBlur != 0
	var compositeDS vkDescriptorSet
	var sharpXform [4]float32
	var maxProgLevel uint32

	if isProgressive {
		localROI := localBlur.Inset(-padPx).Intersect(image.Rect(0, 0, t.w, t.h))
		if localROI.Empty() {
			localROI = image.Rect(0, 0, t.w, t.h)
		}
		roiW := max(localROI.Dx(), 1)
		roiH := max(localROI.Dy(), 1)
		levels := gpu.ProgressiveLevels(radiusPx, roiW, roiH)
		pyrIdx, ok := r.acquireMipPassRT(roiW, roiH, levels+1, frame)
		if !ok {
			return false, nil
		}
		tmpIdx := -1
		var upPSO vkPipeline
		if levels > 0 {
			upPSO, err = r.pipeline(psoBlurUp, stencilModeNone)
			if err != nil {
				return false, err
			}
			tmpIdx, ok = r.acquirePoolPassRTWithMips(&r.progTmpRTs, max(roiW>>1, 1), max(roiH>>1, 1), levels, frame)
			if !ok {
				return false, nil
			}
		}
		pyr := &r.passRTs[pyrIdx]
		r.transientSnapIdx = pyrIdx
		compositeDS = pyr.tex.descSet
		maxProgLevel = uint32(levels)
		invW := 1.0 / float32(roiW)
		invH := 1.0 / float32(roiH)
		sharpXform = [4]float32{
			-float32(localROI.Min.X) * invW,
			-float32(localROI.Min.Y) * invH,
			invW,
			invH,
		}

		prevLayout := pyr.tex.layout
		if t.canTransferSrc {
			r.cmdCopyImageRegion(cmd,
				t.img, vkImageLayoutColorAttachmentOptimal,
				pyr.tex.img, prevLayout, vkImageLayoutShaderReadOnlyOptimal,
				vkOffset3D{X: int32(localROI.Min.X), Y: int32(localROI.Min.Y)},
				vkOffset3D{},
				uint32(roiW), uint32(roiH),
			)
		} else {
			copyPSO, err := r.pipeline(psoPassComposite, stencilModeNone)
			if err != nil {
				return false, err
			}
			cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
				vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
				vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
			mip0VW := pyr.mipViews[0]
			if mip0VW == 0 {
				mip0VW = pyr.tex.view
			}
			r.bu = blurUniforms{
				boundsPx: [4]float32{-float32(localROI.Min.X), -float32(localROI.Min.Y), float32(t.w), float32(t.h)},
				opacity:  1,
			}
			r.runFullscreenFilterView(cmd, pyr.tex.img, mip0VW, 0, roiW, roiH,
				vkRect2D{Extent: vkExtent2D{Width: uint32(roiW), Height: uint32(roiH)}},
				copyPSO, r.dev.plPassComposite, t.ds, r.store.whiteTex.descSet, prevLayout, true)
			cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutShaderReadOnlyOptimal, vkImageLayoutColorAttachmentOptimal,
				vkAccessShaderReadBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
				vkPipelineStageFragmentShaderBit, vkPipelineStageColorAttachmentOutputBit)
		}
		pyr.tex.layout = vkImageLayoutShaderReadOnlyOptimal

		if levels > 0 {
			tmp := &r.progTmpRTs[tmpIdx]
			tmpPrevLayout := tmp.tex.layout
			srcDS := pyr.mipDS[0]
			if srcDS == 0 {
				srcDS = pyr.tex.descSet
			}
			srcW, srcH := roiW, roiH
			for lvl := 1; lvl <= levels; lvl++ {
				dstW := max(roiW>>uint(lvl), 1)
				dstH := max(roiH>>uint(lvl), 1)
				tmpVW := tmp.mipViews[lvl-1]
				tmpDS := tmp.mipDS[lvl-1]
				if tmpVW == 0 {
					tmpVW = tmp.tex.view
					tmpDS = tmp.tex.descSet
				}
				roi := vkRect2D{Extent: vkExtent2D{Width: uint32(dstW), Height: uint32(dstH)}}
				r.bu = blurUniforms{
					texelX: 0.5 / float32(srcW),
					texelY: 0.5 / float32(srcH),
				}
				r.runFullscreenFilterView(cmd, tmp.tex.img, tmpVW, uint32(lvl-1), dstW, dstH,
					roi, downPSO, r.dev.plBlur, srcDS, 0, tmpPrevLayout, true)
				r.bu = blurUniforms{
					texelX: 0.9 / float32(dstW),
					texelY: 0.9 / float32(dstH),
				}
				r.runFullscreenFilterView(cmd, pyr.tex.img, pyr.mipViews[lvl], uint32(lvl), dstW, dstH,
					roi, upPSO, r.dev.plBlur, tmpDS, 0, prevLayout, true)
				srcDS = pyr.mipDS[lvl]
				srcW, srcH = dstW, dstH
			}
			tmp.tex.layout = vkImageLayoutShaderReadOnlyOptimal
			tmp.inUse = false
		}
	} else {
		levels := kawaseLevels(radiusPx)
		if levels == 0 {
			levels = 1
		}
		useRootMips := t.w == r.width && t.h == r.height
		var mips [blurPyramidLevels]*vkTex
		if useRootMips {
			levels = r.ensureBlurPyramid(levels)
			if levels <= 0 {
				return false, nil
			}
			for lvl := 0; lvl < levels; lvl++ {
				mips[lvl] = &r.blurMips[lvl]
			}
		} else {
			for lvl := 0; lvl < levels; lvl++ {
				mw := max(t.w>>uint(lvl+1), 1)
				mh := max(t.h>>uint(lvl+1), 1)
				mIdx, ok := r.acquirePassRT(mw, mh, frame)
				if !ok {
					return false, nil
				}
				mips[lvl] = &r.passRTs[mIdx].tex
			}
		}
		upPSO, err := r.pipeline(psoBlurUp, stencilModeNone)
		if err != nil {
			return false, err
		}

		var snapDS vkDescriptorSet
		if !t.canSample {
			snapIdx, ok := r.acquirePassRT(t.w, t.h, frame)
			if ok {
				copyROI := localBlur.Inset(-padPx).Intersect(image.Rect(0, 0, t.w, t.h))
				if !copyROI.Empty() {
					r.cmdCopyImageRegion(cmd,
						t.img, vkImageLayoutColorAttachmentOptimal,
						r.passRTs[snapIdx].tex.img, r.passRTs[snapIdx].tex.layout, vkImageLayoutShaderReadOnlyOptimal,
						vkOffset3D{X: int32(copyROI.Min.X), Y: int32(copyROI.Min.Y)},
						vkOffset3D{X: int32(copyROI.Min.X), Y: int32(copyROI.Min.Y)},
						uint32(copyROI.Dx()), uint32(copyROI.Dy()),
					)
					r.passRTs[snapIdx].tex.layout = vkImageLayoutShaderReadOnlyOptimal
					r.transientSnapIdx = snapIdx
					snapDS = r.passRTs[snapIdx].tex.descSet
				}
			}
		}

		srcDS := t.ds
		if !t.canSample && snapDS != 0 {
			srcDS = snapDS
		} else {
			r.blurBars[0] = vkImageMemoryBarrier{
				SType:               vkStructureTypeImageMemoryBarrier,
				SrcAccessMask:       vkAccessColorAttachmentWriteBit,
				DstAccessMask:       vkAccessShaderReadBit,
				OldLayout:           vkImageLayoutColorAttachmentOptimal,
				NewLayout:           vkImageLayoutShaderReadOnlyOptimal,
				SrcQueueFamilyIndex: vkQueueFamilyIgnored,
				DstQueueFamilyIndex: vkQueueFamilyIgnored,
				Image:               t.img,
				SubresourceRange: vkImageSubresourceRange{
					AspectMask: vkImageAspectColorBit,
					LevelCount: 1,
					LayerCount: 1,
				},
			}
			srcStage := vkFlags(vkPipelineStageColorAttachmentOutputBit)
			barCount := 1
			for lvl := 0; lvl < levels; lvl++ {
				m := mips[lvl]
				if m.img == 0 {
					continue
				}
				if m.layout == vkImageLayoutShaderReadOnlyOptimal {
					srcStage |= vkPipelineStageFragmentShaderBit
				}
				r.blurBars[barCount] = vkImageMemoryBarrier{
					SType:               vkStructureTypeImageMemoryBarrier,
					SrcAccessMask:       0,
					DstAccessMask:       vkAccessColorAttachmentWriteBit,
					OldLayout:           vkImageLayoutUndefined,
					NewLayout:           vkImageLayoutColorAttachmentOptimal,
					SrcQueueFamilyIndex: vkQueueFamilyIgnored,
					DstQueueFamilyIndex: vkQueueFamilyIgnored,
					Image:               m.img,
					SubresourceRange: vkImageSubresourceRange{
						AspectMask: vkImageAspectColorBit,
						LevelCount: 1,
						LayerCount: 1,
					},
				}
				m.layout = vkImageLayoutColorAttachmentOptimal
				barCount++
			}
			r.cs.call10(r.dev.dp.cmdPipelineBarrier, cmd,
				uintptr(srcStage),
				uintptr(vkPipelineStageFragmentShaderBit|vkPipelineStageColorAttachmentOutputBit),
				0, 0, 0, 0, 0,
				uintptr(barCount), uintptr(unsafe.Pointer(&r.blurBars[0])))
		}

		srcW, srcH := t.w, t.h
		for lvl := 0; lvl < levels; lvl++ {
			dstW := max(t.w>>uint(lvl+1), 1)
			dstH := max(t.h>>uint(lvl+1), 1)
			dstTex := mips[lvl]
			roi := blurMipROI(rx0, ry0, rx1, ry1, t.w, t.h, dstW, dstH, 4*(levels-lvl)+4)
			r.bu = blurUniforms{
				texelX: 0.5 / float32(srcW),
				texelY: 0.5 / float32(srcH),
			}
			r.runFullscreenFilter(cmd, dstTex, dstW, dstH, roi, downPSO, srcDS, !t.canSample)
			srcDS = dstTex.descSet
			srcW, srcH = dstW, dstH
		}

		for lvl := levels - 1; lvl > 0; lvl-- {
			srcDS = mips[lvl].descSet
			srcW = max(t.w>>(lvl+1), 1)
			srcH = max(t.h>>(lvl+1), 1)
			dstTex := mips[lvl-1]
			dstW := max(t.w>>lvl, 1)
			dstH := max(t.h>>lvl, 1)
			roi := blurMipROI(rx0, ry0, rx1, ry1, t.w, t.h, dstW, dstH, 4*(levels-(lvl-1))+4)
			r.bu = blurUniforms{
				texelX: 0.5 / float32(srcW),
				texelY: 0.5 / float32(srcH),
			}
			r.runFullscreenFilter(cmd, dstTex, dstW, dstH, roi, upPSO, srcDS, true)
		}

		if t.canSample {
			cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutShaderReadOnlyOptimal, vkImageLayoutColorAttachmentOptimal,
				vkAccessShaderReadBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
				vkPipelineStageFragmentShaderBit, vkPipelineStageColorAttachmentOutputBit)
		}
		compositeDS = mips[0].descSet
	}

	tint := gpu.ResolvePrimitiveColor(*p, params)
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
		layerID:      uint32(p.LayerID),
		scale:        scale,
		clipCount:    clipCount,
		aux0:         p.Extra[1],
		aux1:         p.Extra[2],
		aux2:         p.Extra[3],
		flags:        blurFlags,
	}

	reopenArea := image.Rect(0, 0, t.w, t.h)
	if !damageUnion.Empty() {
		if clamped := damageUnion.Sub(image.Pt(t.origX, t.origY)).Intersect(reopenArea); !clamped.Empty() {
			reopenArea = clamped
		}
	}
	r.beginDynamicRenderingRect(cmd, t.vw, t.stencilVW, t.w, t.h, reopenArea, vkAttachmentLoadOpLoad, vkAttachmentLoadOpClear)
	r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(compPSO))
	effClipDS := clipDS
	if effClipDS == 0 {
		effClipDS = r.store.whiteTex.descSet
	}
	r.backdropDSScratch = [3]vkDescriptorSet{
		r.slabs.descSets[r.curSlot],
		compositeDS,
		effClipDS,
	}
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(r.dev.plBackdrop), 0, 3, uintptr(unsafe.Pointer(&r.backdropDSScratch[0])), 0, 0)
	r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(r.dev.plBackdrop),
		vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.bu), uintptr(unsafe.Pointer(&r.bu)))

	blurScissor := image.Rect(
		int(math.Floor(float64(bx0)))-2,
		int(math.Floor(float64(by0)))-2,
		int(math.Ceil(float64(bx1)))+2,
		int(math.Ceil(float64(by1)))+2,
	).Intersect(batchClip).Intersect(targetRect)

	for _, dr := range r.dirtyRects {
		area := blurScissor.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		r.scRectScratch = vkRect2D{
			Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
			Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
		}
		r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
		r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
	}
	return true, nil
}

func (r *Renderer) runFullscreenFilter(cmd vkCommandBuffer, dstTex *vkTex, dstW, dstH int, roi vkRect2D, pso vkPipeline, srcDS vkDescriptorSet, needsPreBarrier bool) {
	r.runFullscreenFilterView(cmd, dstTex.img, dstTex.view, 0, dstW, dstH, roi, pso, r.dev.plBlur, srcDS, 0, dstTex.layout, needsPreBarrier)
	dstTex.layout = vkImageLayoutShaderReadOnlyOptimal
}

func (r *Renderer) runFullscreenFilterView(
	cmd vkCommandBuffer,
	img vkImage,
	view vkImageView,
	baseLevel uint32,
	dstW, dstH int,
	roi vkRect2D,
	pso vkPipeline,
	layout vkPipelineLayout,
	srcDS, auxDS vkDescriptorSet,
	preLayout uint32,
	needsPreBarrier bool,
) {
	if needsPreBarrier {
		srcStage := uint32(vkPipelineStageTopOfPipeBit)
		if preLayout == vkImageLayoutShaderReadOnlyOptimal {
			srcStage = vkPipelineStageFragmentShaderBit
		}
		cmdTransitionImageLevels(&r.cs, r.dev, cmd, &r.barScratch, img, vkImageAspectColorBit, baseLevel, 1,
			vkImageLayoutUndefined, vkImageLayoutColorAttachmentOptimal,
			0, vkAccessColorAttachmentWriteBit,
			srcStage, vkPipelineStageColorAttachmentOutputBit)
	}

	r.colorAttScratch = vkRenderingAttachmentInfo{
		SType:       vkStructureTypeRenderingAttachmentInfo,
		ImageView:   view,
		ImageLayout: vkImageLayoutColorAttachmentOptimal,
		LoadOp:      vkAttachmentLoadOpDontCare,
		StoreOp:     vkAttachmentStoreOpStore,
	}
	r.riScratch = vkRenderingInfo{
		SType:                vkStructureTypeRenderingInfo,
		RenderArea:           roi,
		LayerCount:           1,
		ColorAttachmentCount: 1,
		PColorAttachments:    &r.colorAttScratch,
	}
	r.cs.call2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.riScratch)))
	if roi.Extent.Width > 0 && roi.Extent.Height > 0 {
		r.vpScratch = vkViewport{Width: float32(dstW), Height: float32(dstH), MinDepth: 0, MaxDepth: 1}
		r.scRectScratch = roi
		r.cs.call4(r.dev.dp.cmdSetViewport, cmd, 0, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
		r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
		r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(pso))
		r.curTexDS = srcDS
		r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
			uintptr(layout), 0, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
		if auxDS != 0 {
			r.curTexDS = auxDS
			r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(layout), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
		}
		r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(layout),
			vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.bu), uintptr(unsafe.Pointer(&r.bu)))
		r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
	}
	r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)

	cmdTransitionImageLevels(&r.cs, r.dev, cmd, &r.barScratch, img, vkImageAspectColorBit, baseLevel, 1,
		vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
		vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
		vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
}

func (r *Renderer) ensureStencilAttachment() {
	if r.stencilTex.img == 0 && r.width > 0 && r.height > 0 {
		if st, ok := r.dev.createTexture2D(
			&r.cs, uint32(r.width), uint32(r.height), r.dev.stencilFmt,
			vkImageUsageDepthStencilAttachmentBit|vkImageUsageTransientAttachmentBit,
		); ok {
			r.stencilTex = st
		}
	}
}

func (r *Renderer) ensureBlurPyramid(levels int) int {
	if levels > blurPyramidLevels {
		levels = blurPyramidLevels
	}
	ready := 0
	for i := range levels {
		if r.blurMips[i].img != 0 && r.blurMips[i].view != 0 && r.blurMips[i].descSet != 0 {
			ready++
			continue
		}
		oldDS := r.blurMips[i].descSet
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		if t, ok := r.dev.createTexture2D(
			&r.cs, uint32(mw), uint32(mh), r.colorFmt,
			vkImageUsageColorAttachmentBit|vkImageUsageSampledBit,
		); ok {
			t.descSet = r.store.reuseTexDescriptor(oldDS, t.view)
			if t.descSet == 0 {
				r.dev.destroyTexture(&r.cs, &t)
				return ready
			}
			r.blurMips[i] = t
			ready++
		} else {
			r.store.freeTexDescriptor(oldDS)
			r.blurMips[i].descSet = 0
			return ready
		}
	}
	return ready
}

func (r *Renderer) hasBlurMips() bool {
	for i := range blurPyramidLevels {
		if r.blurMips[i].img != 0 || r.blurMips[i].view != 0 || r.blurMips[i].mem != 0 {
			return true
		}
	}
	return false
}

func (r *Renderer) releaseBlurPyramid() uint64 {
	var freed uint64
	for i := range blurPyramidLevels {
		ds := r.blurMips[i].descSet
		freed += r.blurMips[i].byteSize
		r.dev.destroyTexture(&r.cs, &r.blurMips[i])
		r.blurMips[i] = vkTex{descSet: ds}
	}
	return freed
}
