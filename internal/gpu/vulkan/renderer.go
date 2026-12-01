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

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

type frameUniforms struct {
	viewportW  float32
	viewportH  float32
	scale      float32
	paramCount uint32
	clipCount  uint32
	brushCount uint32
	pad0       uint32
	pad1       uint32
}

type blurUniforms struct {
	boundsPx  [4]float32
	radiiPx   [4]float32
	tint      [4]float32
	texelX    float32
	texelY    float32
	radiusPx  float32
	opacity   float32
	hasTint   uint32
	layerID   uint32
	scale     float32
	clipCount uint32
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

	curSlot            int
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
		dev:         dev,
		isOffscreen: offscreen,
		colorFmt:    colorFmt,
		width:       w,
		height:      h,
		scale:       scale,
		slabs:       slabs,
		store:       store,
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
	if tier == platform.ResidencyTier1A || tier == platform.ResidencyTier1B ||
		tier == platform.ResidencyHidden || tier == platform.ResidencyLowMemory {
		if r.hasBlurMips() {
			r.waitAllInFlightFences()
			waited = true
			r.releaseBlurPyramid()
		}
	}
	var extraReleased uint64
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
		vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, 32, uintptr(unsafe.Pointer(&r.fu)))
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
		viewportW:  float32(r.width),
		viewportH:  float32(r.height),
		scale:      scale,
		paramCount: uint32(len(plan.Params)),
		clipCount:  uint32(len(plan.Clips)),
		brushCount: uint32(len(plan.Brushes)),
	}

	var stencilVW vkImageView
	stBase := uint8(stencilModeNone)
	if needStencil && r.stencilTex.view != 0 {
		stencilVW = r.stencilTex.view
		stBase = stencilModeDisabled
	}

	if len(r.dirtyRects) > 0 {
		clearFull := fullDamage || (len(r.dirtyRects) == 1 && r.dirtyRects[0] == fullRect)
		colorLoad := uint32(vkAttachmentLoadOpLoad)
		if clearFull {
			colorLoad = vkAttachmentLoadOpClear
		}
		r.beginDynamicRendering(cmd, targetVW, stencilVW, colorLoad, vkAttachmentLoadOpClear)
		inRenderPass := true
		abortRender := func(err error) (gpu.FrameStats, error) {
			if inRenderPass {
				r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)
			}
			_ = r.cs.call1NoPtr(r.dev.dp.endCommandBuffer, cmd)
			r.curCmd = 0
			r.hasAcquired = false
			return stats, err
		}

		if colorLoad == vkAttachmentLoadOpLoad {
			r.clearDirtyColorRects(cmd)
		}

		var boundPSO vkPipeline
		var boundTexDS vkDescriptorSet
		var boundClipDS vkDescriptorSet
		var boundHasClipMask uint32
		var hasScissor bool
		var lastScissor vkRect2D
		slabsBound := false
		curStencilRef := uint32(0)
		hasActiveStencil := false
		var activeStencilLayer scene.LayerID
		stencilRefSet := false
		hasA8Clips := res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0

		for i := 0; i < len(plan.Batches); i++ {
			batch := &plan.Batches[i]
			if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
				continue
			}
			layer := &plan.Layers[batch.LayerID]
			if !layer.Visible() || layer.Opacity <= 0 {
				continue
			}

			clipDS, hasClipMask := r.store.whiteTex.descSet, uint32(0)
			if hasA8Clips {
				clipDS, hasClipMask = r.resolveClipMaskDS(true, layer, plan.Clips)
			}

			batchClip := fullRect
			if batch.Clip != scene.ClipNone {
				cb := layer.ClipBounds
				if cb[2] <= 0 || cb[3] <= 0 {
					if !layer.HasClipChain() && layer.ClipTier() == scene.ClipA8Mask && hasClipMask == 0 {
						batchClip = fullRect
					} else {
						continue
					}
				} else {
					batchClip = image.Rect(
						int(math.Floor(float64(cb[0]*scale))),
						int(math.Floor(float64(cb[1]*scale))),
						int(math.Ceil(float64((cb[0]+cb[2])*scale))),
						int(math.Ceil(float64((cb[1]+cb[3])*scale))),
					).Intersect(fullRect)
				}
				if batchClip.Empty() {
					continue
				}
			}

			if batch.Shader == scene.ShaderBackdropBlur {
				if targetDS == 0 {
					continue
				}
				hasOverlap := false
				for _, dr := range r.dirtyRects {
					if !batchClip.Intersect(dr).Empty() {
						hasOverlap = true
						break
					}
				}
				if !hasOverlap {
					continue
				}
				startIdx := int(batch.Range.Start)
				endIdx := startIdx + int(batch.Range.Count)
				for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
					reopened, err := r.encodeBackdropBlur(cmd, targetImg, targetVW, stencilVW, targetDS, &plan.Primitives[pIdx], layer, plan.Params, scale, uint32(len(plan.Clips)), batchClip, damageUnion, clipDS, hasClipMask)
					if err != nil {
						return abortRender(err)
					}
					if !reopened {
						continue
					}
					stats.BlurPasses++
					stats.Draws++
					stats.Instances++
					slabsBound = false
					boundPSO = 0
					boundTexDS = 0
					boundClipDS = 0
					boundHasClipMask = 0
					hasScissor = false
					// Render pass reopened with LoadOpClear on stencil: reset stencil tracking.
					curStencilRef = 0
					hasActiveStencil = false
					stencilRefSet = false
				}
				continue
			}

			start := batch.Range.Start
			count := batch.Range.Count
			shader := batch.Shader

			var texDS vkDescriptorSet
			var texDSNearest vkDescriptorSet
			hasMixedImageSampler := false
			switch shader {
			case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
				texDS = r.store.atlasDescriptor(batch.AtlasKind, atlas.PageID(batch.AtlasPage))
			case scene.ShaderClipMask:
				texDS = r.store.atlasDescriptor(scene.AtlasShape, atlas.PageID(batch.AtlasPage))
			case scene.ShaderImage:
				imgID := uint16(batch.AtlasPage)
				baseDS := r.store.imageDescriptor(imgID)
				if baseDS != 0 {
					endPrim := min(int(start+count), len(plan.Primitives))
					firstNearest := false
					if int(start) < endPrim {
						firstNearest = plan.Primitives[start].Flags&scene.PrimFlagFilterNearest != 0
						for pIdx := int(start) + 1; pIdx < endPrim; pIdx++ {
							if (plan.Primitives[pIdx].Flags&scene.PrimFlagFilterNearest != 0) != firstNearest {
								hasMixedImageSampler = true
								break
							}
						}
					}
					if hasMixedImageSampler {
						texDS = baseDS
						texDSNearest = r.store.imageDescriptorNearest(imgID)
					} else if firstNearest {
						texDS = r.store.imageDescriptorNearest(imgID)
					} else {
						texDS = baseDS
					}
				}
			}
			if (shader == scene.ShaderGlyphMask || shader == scene.ShaderGlyphColor ||
				shader == scene.ShaderGlyphSubpixel || shader == scene.ShaderImage ||
				shader == scene.ShaderClipMask) && texDS == 0 {
				continue
			}

			hasBatchArea := false
			for _, dr := range r.dirtyRects {
				if !batchClip.Intersect(dr).Empty() {
					hasBatchArea = true
					break
				}
			}
			if !hasBatchArea {
				continue
			}

			kind := psoKindForClass(shader)
			if shader == scene.ShaderImage && r.store.imageIsA8(uint16(batch.AtlasPage)) {
				kind = psoImageA8
			}

			pl := r.dev.pipelineLayoutForKind(kind)
			if !slabsBound {
				r.fu.pad0 = hasClipMask
				r.bindSlabs(cmd, slotIdx, pl)
				slabsBound = true
				boundHasClipMask = hasClipMask
			} else if hasClipMask != boundHasClipMask {
				r.fu.pad0 = hasClipMask
				r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(pl),
					vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, 32, uintptr(unsafe.Pointer(&r.fu)))
				boundHasClipMask = hasClipMask
			}
			if clipDS != 0 && clipDS != boundClipDS {
				r.curTexDS = clipDS
				r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
					uintptr(pl), 2, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
				boundClipDS = clipDS
			}

			drawStMode := stBase
			if batch.Clip == scene.ClipStencil && stencilVW != 0 {
				if !hasActiveStencil || batch.LayerID != activeStencilLayer {
					curStencilRef++
					if curStencilRef > 255 {
						r.clearStencilAttachment(cmd, fullRect)
						curStencilRef = 1
					}
					activeStencilLayer = batch.LayerID
					hasActiveStencil = true
				}
				stKind := psoStencilWrite
				if kind == psoSDF {
					stKind = psoStencilWriteSDF
				}
				stPSO, err := r.pipeline(stKind, stencilModeDisabled)
				if err != nil {
					return abortRender(err)
				}
				if stPSO != boundPSO {
					r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(stPSO))
					boundPSO = stPSO
				}
				r.cs.call3NoPtr(r.dev.dp.cmdSetStencilReference, cmd, vkStencilFaceFrontAndBack, uintptr(curStencilRef))
				stencilRefSet = true
				for _, dr := range r.dirtyRects {
					area := batchClip.Intersect(dr)
					if area.Empty() {
						continue
					}
					r.scRectScratch = vkRect2D{
						Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
						Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
					}
					if !hasScissor || r.scRectScratch != lastScissor {
						r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
						lastScissor = r.scRectScratch
						hasScissor = true
					}
					r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 4, uintptr(count), 0, uintptr(start))
				}
				drawStMode = stencilModeTestEqual
			}

			pso, err := r.pipeline(kind, drawStMode)
			if err != nil {
				return abortRender(err)
			}
			if pso != boundPSO {
				r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(pso))
				boundPSO = pso
			}
			if drawStMode == stencilModeTestEqual && !stencilRefSet {
				r.cs.call3NoPtr(r.dev.dp.cmdSetStencilReference, cmd, vkStencilFaceFrontAndBack, uintptr(curStencilRef))
				stencilRefSet = true
			}
			if texDS != 0 && !hasMixedImageSampler && texDS != boundTexDS {
				r.curTexDS = texDS
				r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
					uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
				boundTexDS = texDS
			}

			if hasMixedImageSampler {
				endPrim := min(int(start+count), len(plan.Primitives))
				for subStart := int(start); subStart < endPrim; {
					wantNearest := plan.Primitives[subStart].Flags&scene.PrimFlagFilterNearest != 0
					subEnd := subStart + 1
					for subEnd < endPrim && (plan.Primitives[subEnd].Flags&scene.PrimFlagFilterNearest != 0) == wantNearest {
						subEnd++
					}
					subDS := texDS
					if wantNearest && texDSNearest != 0 {
						subDS = texDSNearest
					}
					if subDS != 0 && subDS != boundTexDS {
						r.curTexDS = subDS
						r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
							uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
						boundTexDS = subDS
					}
					subCount := uint32(subEnd - subStart)
					for _, dr := range r.dirtyRects {
						area := batchClip.Intersect(dr)
						if area.Empty() {
							continue
						}
						r.scRectScratch = vkRect2D{
							Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
							Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
						}
						if !hasScissor || r.scRectScratch != lastScissor {
							r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
							lastScissor = r.scRectScratch
							hasScissor = true
						}
						r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 4, uintptr(subCount), 0, uintptr(subStart))
						stats.Draws++
						stats.Instances += subCount
					}
					subStart = subEnd
				}
			} else {
				for _, dr := range r.dirtyRects {
					area := batchClip.Intersect(dr)
					if area.Empty() {
						continue
					}
					r.scRectScratch = vkRect2D{
						Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
						Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
					}
					if !hasScissor || r.scRectScratch != lastScissor {
						r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
						lastScissor = r.scRectScratch
						hasScissor = true
					}
					r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 4, uintptr(count), 0, uintptr(start))
					stats.Draws++
					stats.Instances += count
				}
			}
		}

		r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)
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

func (r *Renderer) beginDynamicRendering(cmd vkCommandBuffer, colorVW, stencilVW vkImageView, colorLoad, stencilLoad uint32) {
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
		SType:                vkStructureTypeRenderingInfo,
		RenderArea:           vkRect2D{Extent: vkExtent2D{Width: uint32(r.width), Height: uint32(r.height)}},
		LayerCount:           1,
		ColorAttachmentCount: 1,
		PColorAttachments:    &r.colorAttScratch,
		PStencilAttachment:   pStencil,
	}
	r.cs.call2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.riScratch)))
	r.vpScratch = vkViewport{
		X:        0,
		Y:        0,
		Width:    float32(r.width),
		Height:   float32(r.height),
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

func resolveClipMaskPage(layer scene.LayerGPU, clips []scene.ClipNodeGPU) (page uint16, hasMask bool) {
	if layer.HasClipChain() {
		idx := layer.ClipAux
		for step := 0; step < 8 && idx != scene.ClipNodeNone && int(idx) < len(clips); step++ {
			n := clips[idx]
			if scene.ClipTier(n.Tier) == scene.ClipA8Mask {
				return n.Aux, true
			}
			idx = n.ParentIndex
		}
		return 0, false
	}
	if layer.ClipTier() == scene.ClipA8Mask {
		return layer.ClipAux, true
	}
	return 0, false
}

func (r *Renderer) resolveClipMaskDS(hasShapeAtlas bool, layer *scene.LayerGPU, clips []scene.ClipNodeGPU) (vkDescriptorSet, uint32) {
	if hasShapeAtlas {
		if page, ok := resolveClipMaskPage(*layer, clips); ok {
			if ds := r.store.atlasDescriptor(scene.AtlasShape, atlas.PageID(page)); ds != 0 {
				return ds, 1
			}
		}
	}
	return r.store.whiteTex.descSet, 0
}

func transformScale(t scene.Transform2D) (sx, sy, rScale float32) {
	sx = float32(math.Hypot(float64(t[0]), float64(t[1])))
	sy = float32(math.Hypot(float64(t[2]), float64(t[3])))
	return sx, sy, min(sx, sy)
}

func (r *Renderer) encodeBackdropBlur(
	cmd vkCommandBuffer,
	targetImg vkImage,
	targetVW vkImageView,
	stencilVW vkImageView,
	targetDS vkDescriptorSet,
	p *scene.Primitive,
	layer *scene.LayerGPU,
	params []scene.ParamEntry,
	scale float32,
	clipCount uint32,
	batchClip image.Rectangle,
	damageUnion image.Rectangle,
	clipDS vkDescriptorSet,
	hasClipMask uint32,
) (reopened bool, err error) {
	_, _, rScale := transformScale(layer.Transform)
	radiusPx := p.Extra[0] * rScale * scale
	if radiusPx < 0 {
		radiusPx = 0
	}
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
	bx0 := min(tx0, min(tx1, min(tx2, tx3))) * scale
	by0 := min(ty0, min(ty1, min(ty2, ty3))) * scale
	bx1 := max(tx0, max(tx1, max(tx2, tx3))) * scale
	by1 := max(ty0, max(ty1, max(ty2, ty3))) * scale

	padPx := max(int(math.Ceil(float64(radiusPx))), 1)
	damagedROI := damageUnion.Inset(-padPx).Intersect(batchClip)
	blurRect := image.Rect(
		int(math.Floor(float64(bx0))),
		int(math.Floor(float64(by0))),
		int(math.Ceil(float64(bx1))),
		int(math.Ceil(float64(by1))),
	).Intersect(damagedROI)
	if blurRect.Empty() {
		return false, nil
	}

	levels := 1
	if radiusPx > 3 {
		levels = 2
	}
	if radiusPx > 10 {
		levels = 3
	}
	levels = r.ensureBlurPyramid(levels)
	if levels <= 0 {
		return false, nil
	}

	downPSO, err := r.pipeline(psoBlurDown, stencilModeNone)
	if err != nil {
		return false, err
	}
	upPSO, err := r.pipeline(psoBlurUp, stencilModeNone)
	if err != nil {
		return false, err
	}
	stComp := uint8(stencilModeNone)
	if stencilVW != 0 {
		stComp = stencilModeDisabled
	}
	compPSO, err := r.pipeline(psoBackdropComposite, stComp)
	if err != nil {
		return false, err
	}

	r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)

	rx0 := float32(blurRect.Min.X)
	ry0 := float32(blurRect.Min.Y)
	rx1 := float32(blurRect.Max.X)
	ry1 := float32(blurRect.Max.Y)

	// Batch targetImg (COLOR_ATTACHMENT -> SHADER_READ_ONLY) and blurMips[0:levels]
	// (UNDEFINED -> COLOR_ATTACHMENT, discarding prior contents with LoadOp=DONT_CARE)
	// into a single pipeline barrier.
	r.blurBars[0] = vkImageMemoryBarrier{
		SType:               vkStructureTypeImageMemoryBarrier,
		SrcAccessMask:       vkAccessColorAttachmentWriteBit,
		DstAccessMask:       vkAccessShaderReadBit,
		OldLayout:           vkImageLayoutColorAttachmentOptimal,
		NewLayout:           vkImageLayoutShaderReadOnlyOptimal,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Image:               targetImg,
		SubresourceRange: vkImageSubresourceRange{
			AspectMask: vkImageAspectColorBit,
			LevelCount: 1,
			LayerCount: 1,
		},
	}
	srcStage := vkFlags(vkPipelineStageColorAttachmentOutputBit)
	barCount := 1
	for lvl := 0; lvl < levels; lvl++ {
		m := &r.blurMips[lvl]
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

	srcDS := targetDS
	srcW, srcH := r.width, r.height
	for lvl := 0; lvl < levels; lvl++ {
		dstW := max(r.width>>(lvl+1), 1)
		dstH := max(r.height>>(lvl+1), 1)
		dstTex := &r.blurMips[lvl]
		roi := blurMipROI(rx0, ry0, rx1, ry1, r.width, r.height, dstW, dstH, 4*(levels-lvl)+4)
		r.bu = blurUniforms{
			texelX: 0.5 / float32(srcW),
			texelY: 0.5 / float32(srcH),
		}
		r.runFullscreenFilter(cmd, dstTex, dstW, dstH, roi, downPSO, srcDS, false)
		srcDS = dstTex.descSet
		srcW, srcH = dstW, dstH
	}

	for lvl := levels - 1; lvl > 0; lvl-- {
		srcDS = r.blurMips[lvl].descSet
		srcW = max(r.width>>(lvl+1), 1)
		srcH = max(r.height>>(lvl+1), 1)
		dstTex := &r.blurMips[lvl-1]
		dstW := max(r.width>>lvl, 1)
		dstH := max(r.height>>lvl, 1)
		roi := blurMipROI(rx0, ry0, rx1, ry1, r.width, r.height, dstW, dstH, 4*(levels-(lvl-1))+4)
		r.bu = blurUniforms{
			texelX: 0.5 / float32(srcW),
			texelY: 0.5 / float32(srcH),
		}
		r.runFullscreenFilter(cmd, dstTex, dstW, dstH, roi, upPSO, srcDS, true)
	}

	// Restore targetImg -> COLOR_ATTACHMENT_OPTIMAL before compositing blurred region back.
	cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, targetImg, vkImageAspectColorBit,
		vkImageLayoutShaderReadOnlyOptimal, vkImageLayoutColorAttachmentOptimal,
		vkAccessShaderReadBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
		vkPipelineStageFragmentShaderBit, vkPipelineStageColorAttachmentOutputBit)

	tint := gpu.ResolvePrimitiveColor(*p, params)
	hasTint := uint32(0)
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		hasTint = 1
	}
	r.bu = blurUniforms{
		boundsPx:  [4]float32{p.Bounds[0] * scale, p.Bounds[1] * scale, p.Bounds[2] * scale, p.Bounds[3] * scale},
		radiiPx:   [4]float32{p.UVOrRadii[0] * scale, p.UVOrRadii[1] * scale, p.UVOrRadii[2] * scale, p.UVOrRadii[3] * scale},
		tint:      tint,
		texelX:    float32(hasClipMask),
		opacity:   layer.Opacity,
		hasTint:   hasTint,
		layerID:   uint32(p.LayerID),
		scale:     scale,
		clipCount: clipCount,
	}

	// Open the composite render pass with CLEAR on the transient stencil attachment
	// (never LOAD a DONT_CARE/discarded stencil) and leave it open for subsequent batches.
	r.beginDynamicRendering(cmd, targetVW, stencilVW, vkAttachmentLoadOpLoad, vkAttachmentLoadOpClear)
	r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(compPSO))
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(r.dev.plBackdrop), 0, 1, uintptr(unsafe.Pointer(&r.slabs.descSets[r.curSlot])), 0, 0)
	r.curTexDS = r.blurMips[0].descSet
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(r.dev.plBackdrop), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	if clipDS != 0 {
		r.curTexDS = clipDS
		r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
			uintptr(r.dev.plBackdrop), 2, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	}
	r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(r.dev.plBackdrop),
		vkShaderStageFragmentBit, 0, 80, uintptr(unsafe.Pointer(&r.bu)))

	for _, dr := range r.dirtyRects {
		area := batchClip.Intersect(dr)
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
	if needsPreBarrier {
		srcStage := uint32(vkPipelineStageTopOfPipeBit)
		if dstTex.layout == vkImageLayoutShaderReadOnlyOptimal {
			srcStage = vkPipelineStageFragmentShaderBit
		}
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, dstTex.img, vkImageAspectColorBit,
			vkImageLayoutUndefined, vkImageLayoutColorAttachmentOptimal,
			0, vkAccessColorAttachmentWriteBit,
			srcStage, vkPipelineStageColorAttachmentOutputBit)
		dstTex.layout = vkImageLayoutColorAttachmentOptimal
	}

	r.colorAttScratch = vkRenderingAttachmentInfo{
		SType:       vkStructureTypeRenderingAttachmentInfo,
		ImageView:   dstTex.view,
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
			uintptr(r.dev.plBlur), 0, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
		r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(r.dev.plBlur),
			vkShaderStageFragmentBit, 0, 80, uintptr(unsafe.Pointer(&r.bu)))
		r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
	}
	r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)

	cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, dstTex.img, vkImageAspectColorBit,
		vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
		vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
		vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
	dstTex.layout = vkImageLayoutShaderReadOnlyOptimal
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

func (r *Renderer) releaseBlurPyramid() {
	for i := range blurPyramidLevels {
		ds := r.blurMips[i].descSet
		r.dev.destroyTexture(&r.cs, &r.blurMips[i])
		r.blurMips[i] = vkTex{descSet: ds}
	}
}
