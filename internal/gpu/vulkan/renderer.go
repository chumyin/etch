//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"image"
	"math"
	"sync/atomic"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/os/driver"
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
	depthOrder   float32
	depthStep    float32
	baseInstance uint32
	revEnd       uint32
}

// Renderer executes scene.FramePlan command streams on Vulkan 1.2/1.3 using
// VK_KHR_dynamic_rendering, supporting both live Wayland/Metal WSI presentation
// and headless offscreen RGBA8 rendering with deterministic Readback.
type Renderer struct {
	dev *Device

	isOffscreen bool
	host        driver.RenderHost
	wsi         vkSwapchainState
	colorFmt    uint32
	wideGamut   bool

	width  int
	height int
	scale  float32

	slabs     vkSlabRing
	store     *vkUploadStore
	atlasSync gpu.AtlasSync
	indirect  vkIndirectState
	tileCache vkTileCache

	// Persistent offscreen color target & host-visible readback buffer.
	offscreenTex vkTex
	readbackBuf  vkBufferMem

	// Transient stencil and depth+stencil attachments (prefer LAZILY_ALLOCATED).
	stencilTex      vkTex
	depthStencilTex vkTex

	// Transient B5 Dual-Kawase backdrop blur mip pyramid textures.
	blurMips [blurPyramidLevels]vkTex

	// Pooled transient render targets & scratch for PassGraph execution.
	passRTs        []vkPassRT
	progTmpRTs     []vkPassRT
	exportRTs      map[uint16]*vkPassRT
	passRTIdx      []int
	passDirtyBuf   [1]image.Rectangle
	imgCopyScratch vkImageCopy

	// Triple-buffered command pools, buffers, fences & WSI semaphores.
	cmdPools       [maxInFlight]vkCommandPool
	cmds           [maxInFlight]vkCommandBuffer
	inFlightFences [maxInFlight]vkFence
	imgAvailSems   [maxInFlight]vkSemaphore
	acquireSem     vkSemaphore
	acquirer       swapchainAcquirer
	slotPending    [maxInFlight]bool

	frameIdx  uint64
	frameSeq  atomic.Uint64
	residency driver.ResidencyTier

	// Per-frame transient encoding state (heap-owned inside Renderer -> 0 allocs).
	dirtyScratch [32]image.Rectangle
	dirtyRects   []image.Rectangle
	fu           frameUniforms
	bu           blurUniforms
	psoLocalFmt  uint32
	psoLocal     [2][3][4][psoKindCount]vkPipeline
	waitIdleFn   func()

	// Pre-allocated C-ABI call structs so purego //go:uintptrescapes keeps
	// steady-state Render + Present at 0.0 allocs/run.
	cbBeginScratch        vkCommandBufferBeginInfo
	colorAttScratch       vkRenderingAttachmentInfo
	depthAttScratch       vkRenderingAttachmentInfo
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
	wsiDirty           bool
	composed           bool
	firstSent          bool
	purgedBytes        uint64
	offscreenLastFrame uint64
	uploadSlot         int
	uploadErr          error
	destroyed          atomic.Bool
	overlay            *vkOverlayState
}

// NewRenderer creates a Vulkan Renderer bound to host's Wayland or Metal surface.
func NewRenderer(dev *Device, host driver.RenderHost) (*Renderer, error) {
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
		vkCall3(dev.ip.destroySurfaceKHR, dev.inst, uintptr(surf), 0)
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
	r.acquirer.dev = dev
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
		if res := vkCall4(dev.dp.createCommandPool, dev.dev, uintptr(unsafe.Pointer(&cpCI)), 0, uintptr(unsafe.Pointer(&r.cmdPools[i]))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkCreateCommandPool", res)
		}
		cbAI := vkCommandBufferAllocateInfo{
			SType:              vkStructureTypeCommandBufferAllocateInfo,
			CommandPool:        r.cmdPools[i],
			Level:              vkCommandBufferLevelPrimary,
			CommandBufferCount: 1,
		}
		if res := vkCall3(dev.dp.allocateCommandBuffers, dev.dev, uintptr(unsafe.Pointer(&cbAI)), uintptr(unsafe.Pointer(&r.cmds[i]))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkAllocateCommandBuffers", res)
		}
		if res := vkCall4(dev.dp.createFence, dev.dev, uintptr(unsafe.Pointer(&fCI)), 0, uintptr(unsafe.Pointer(&r.inFlightFences[i]))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkCreateFence", res)
		}
		if res := vkCall4(dev.dp.createSemaphore, dev.dev, uintptr(unsafe.Pointer(&sCI)), 0, uintptr(unsafe.Pointer(&r.imgAvailSems[i]))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkCreateSemaphore(avail)", res)
		}
	}
	if !offscreen {
		if res := vkCall4(dev.dp.createSemaphore, dev.dev, uintptr(unsafe.Pointer(&sCI)), 0, uintptr(unsafe.Pointer(&r.acquireSem))); res != vkSuccess {
			r.Destroy()
			return nil, dev.vkErr("vkCreateSemaphore(acquire)", res)
		}
	}
	return r, nil
}

var _ gpu.FrameWaiter = (*Renderer)(nil)

// Ready implements gpu.FrameWaiter so hosts can defer compositing without
// blocking when a background swapchain image acquire is still waiting on the
// Wayland compositor (e.g. occluded/unmapped surface).
func (r *Renderer) Ready(wake func()) bool {
	if r == nil || r.destroyed.Load() || r.isOffscreen || r.wsi.swapchain == 0 || r.wsiDirty {
		return true
	}
	return r.acquirer.ready(r.wsi.swapchain, wake)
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
		ExternalTexture:   true,
		ExternalYCbCr:     true,
		SubtreeExport:     true,
		CustomShaders:     true,
		MaxTextureSize:    max(int(r.dev.pdProps.Limits.MaxImageDimension2D), 8192),
		MaxInFlight:       maxInFlight,
		HardwareMSAA:      1,
	}
}

func (r *Renderer) rebuildSwapchain(w, h uint32) error {
	if r.wsi.surface == 0 {
		return nil
	}
	if r.acquirer.invalidate() && r.acquireSem != 0 {
		r.waitAllInFlightFences()
		vkCall3NoPtr(r.dev.dp.destroySemaphore, r.dev.dev, uintptr(r.acquireSem), 0)
		r.acquireSem = 0
		sCI := vkSemaphoreCreateInfo{SType: vkStructureTypeSemaphoreCreateInfo}
		if res := vkCall4(r.dev.dp.createSemaphore, r.dev.dev, uintptr(unsafe.Pointer(&sCI)), 0, uintptr(unsafe.Pointer(&r.acquireSem))); res != vkSuccess {
			return r.dev.vkErr("vkCreateSemaphore(acquire)", res)
		}
	}
	r.waitAllInFlightFences()
	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.releaseExportPassRTs()
	r.tileCache.purge(r.dev, r.store)
	r.dev.destroyTexture(&r.stencilTex)
	r.dev.destroyTexture(&r.depthStencilTex)
	opaque := (r.host == nil || !r.host.ShowsMaterial()) && !r.composed
	displayLinkPaced := r.host != nil && r.host.Caps()&driver.CapDisplayLink != 0
	if err := r.wsi.initOrRebuild(r.dev, r.store, w, h, opaque, displayLinkPaced); err != nil {
		return err
	}
	r.colorFmt = r.wsi.format
	r.width = int(r.wsi.width)
	r.height = int(r.wsi.height)
	r.suboptimal = false
	r.wsiDirty = false
	return nil
}

const maxTrackedBufferAge = 4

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
	if r.wsiDirty || r.wsi.swapchain == 0 || len(r.wsi.lastFrames) == 0 {
		return 0
	}
	cur := r.frameSeq.Load()
	if imgIdx, ok := r.acquirer.peek(r.wsi.swapchain); ok && int(imgIdx) < len(r.wsi.lastFrames) {
		last := r.wsi.lastFrames[imgIdx]
		if last == 0 || cur < last || cur-last+1 > maxTrackedBufferAge {
			return 0
		}
		return int(cur - last + 1)
	}
	var minLast uint64
	hasActive := false
	for _, f := range r.wsi.lastFrames {
		if f == 0 {
			return 0
		}
		if f > cur || cur-f+1 > maxTrackedBufferAge {
			continue
		}
		if !hasActive || f < minLast {
			minLast = f
			hasActive = true
		}
	}
	if !hasActive {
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
	if width == r.width && height == r.height && (!r.isOffscreen || r.offscreenTex.img != 0) && (r.isOffscreen || (r.wsi.swapchain != 0 && !r.wsiDirty)) {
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
		r.dev.destroyTexture(&r.stencilTex)
		r.dev.destroyTexture(&r.depthStencilTex)
		oldDS := r.offscreenTex.descSet
		r.dev.destroyTexture(&r.offscreenTex)
		r.offscreenTex = vkTex{}
		nt, ok := r.dev.createTexture2D(
			uint32(width), uint32(height), r.colorFmt,
			vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit,
		)
		if ok {
			nt.descSet = r.store.reuseTexDescriptor(oldDS, nt.view)
			r.offscreenTex = nt
		} else {
			r.store.freeTexDescriptor(oldDS)
		}
	} else if r.wsi.surface != 0 {
		// Defer swapchain rebuild to the start of the next Render so rapid
		// resize events coalesce into a single fence wait and swapchain creation.
		r.width = width
		r.height = height
		r.wsiDirty = true
		clear(r.wsi.lastFrames)
	}
	return nil
}

// SetResidency manages explicit 3-tier Vulkan memory allocation & deallocation.
func (r *Renderer) SetResidency(tier driver.ResidencyTier) {
	r.residency = tier
	waited := false
	var extraReleased uint64
	if tier == driver.ResidencyTier1A || tier == driver.ResidencyTier1B ||
		tier == driver.ResidencyHidden || tier == driver.ResidencyLowMemory {
		if r.hasBlurMips() || len(r.passRTs) > 0 {
			r.waitAllInFlightFences()
			waited = true
			extraReleased += r.releaseBlurPyramid() + r.releaseAllPassRTs()
		}
	}
	if tier == driver.ResidencyTier1B || tier == driver.ResidencyHidden || tier == driver.ResidencyLowMemory {
		if r.readbackBuf.capBytes > 0 {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			extraReleased += r.readbackBuf.capBytes
			r.readbackBuf.destroy(r.dev)
		}
		if r.slabs.hasOversized(maxIdleStagingBytes) {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			extraReleased += r.slabs.trim(maxIdleStagingBytes)
		}
	}
	if tier == driver.ResidencyLowMemory {
		if r.stencilTex.img != 0 || r.stencilTex.view != 0 || r.stencilTex.mem != 0 {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			extraReleased += r.stencilTex.byteSize
			r.dev.destroyTexture(&r.stencilTex)
		}
		if r.depthStencilTex.img != 0 || r.depthStencilTex.view != 0 || r.depthStencilTex.mem != 0 {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			extraReleased += r.depthStencilTex.byteSize
			r.dev.destroyTexture(&r.depthStencilTex)
		}
	}
	if tier == driver.ResidencyHidden || tier == driver.ResidencyLowMemory {
		if r.indirect.descPool != 0 {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			r.indirect.destroy(r.dev)
		}
		if len(r.tileCache.entries) > 0 {
			if !waited {
				r.waitAllInFlightFences()
				waited = true
			}
			extraReleased += r.tileCache.purge(r.dev, r.store)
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
	r.acquirer.stop()
	if r.dev == nil || r.dev.closed.Load() {
		return
	}
	r.waitAllInFlightFences()
	if r.acquireSem != 0 {
		vkCall3NoPtr(r.dev.dp.destroySemaphore, r.dev.dev, uintptr(r.acquireSem), 0)
		r.acquireSem = 0
	}
	r.wsi.destroyAll(r.dev, r.store)
	if r.store != nil && r.offscreenTex.descSet != 0 {
		r.store.freeTexDescriptor(r.offscreenTex.descSet)
		r.offscreenTex.descSet = 0
	}
	r.dev.destroyTexture(&r.offscreenTex)
	r.dev.destroyTexture(&r.stencilTex)
	r.dev.destroyTexture(&r.depthStencilTex)
	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.releaseExportPassRTs()
	r.readbackBuf.destroy(r.dev)
	r.tileCache.purge(r.dev, r.store)
	r.indirect.destroy(r.dev)
	r.slabs.destroy()
	if r.store != nil {
		r.store.destroy()
		r.store = nil
	}
	if r.overlay != nil {
		r.overlay.destroy()
		r.overlay = nil
	}
	for i := range maxInFlight {
		if r.inFlightFences[i] != 0 {
			vkCall3NoPtr(r.dev.dp.destroyFence, r.dev.dev, uintptr(r.inFlightFences[i]), 0)
			r.inFlightFences[i] = 0
		}
		if r.imgAvailSems[i] != 0 {
			vkCall3NoPtr(r.dev.dp.destroySemaphore, r.dev.dev, uintptr(r.imgAvailSems[i]), 0)
			r.imgAvailSems[i] = 0
		}
		if r.cmdPools[i] != 0 {
			vkCall3NoPtr(r.dev.dp.destroyCommandPool, r.dev.dev, uintptr(r.cmdPools[i]), 0)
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
		if res := vkCall5(r.dev.dp.waitForFences, r.dev.dev, uintptr(n), uintptr(unsafe.Pointer(&fences[0])), uintptr(vkTrue), ^uintptr(0)); res == vkErrorDeviceLost {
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

func (r *Renderer) ensureStencilAttachment() {
	if r.stencilTex.img == 0 && r.width > 0 && r.height > 0 {
		if st, ok := r.dev.createTexture2D(
			uint32(r.width), uint32(r.height), r.dev.stencilFmt,
			vkImageUsageDepthStencilAttachmentBit|vkImageUsageTransientAttachmentBit,
		); ok {
			r.stencilTex = st
		}
	}
}

func (r *Renderer) ensureDepthStencilAttachment() {
	if r.depthStencilTex.img == 0 && r.width > 0 && r.height > 0 && r.dev.depthStencilFmt != 0 {
		if ds, ok := r.dev.createTexture2D(
			uint32(r.width), uint32(r.height), r.dev.depthStencilFmt,
			vkImageUsageDepthStencilAttachmentBit|vkImageUsageTransientAttachmentBit,
		); ok {
			r.depthStencilTex = ds
		}
	}
}
