//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"image"
	"math"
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
}

type blurUniforms struct {
	boundsPx [4]float32
	radiiPx  [4]float32
	tint     [4]float32
	texelX   float32
	texelY   float32
	radiusPx float32
	opacity  float32
	hasTint  uint32
	pad0     uint32
	pad1     uint32
	pad2     uint32
}

const blurPyramidLevels = 3

// Renderer executes scene.FramePlan command streams on Vulkan 1.2/1.3 using
// VK_KHR_dynamic_rendering, supporting both live Wayland/Metal WSI presentation
// and headless offscreen RGBA8 rendering with deterministic Readback.
type Renderer struct {
	dev *Device
	cs  callScratch

	isOffscreen bool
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
	cmdPool        vkCommandPool
	cmds           [maxInFlight]vkCommandBuffer
	inFlightFences [maxInFlight]vkFence
	imgAvailSems   [maxInFlight]vkSemaphore
	renderDoneSems [maxInFlight]vkSemaphore

	frameIdx  uint64
	frameSeq  atomic.Uint64
	residency platform.ResidencyTier

	// Per-frame transient encoding state (heap-owned inside Renderer -> 0 allocs).
	dirtyScratch [32]image.Rectangle
	dirtyRects   []image.Rectangle
	fu           frameUniforms
	bu           blurUniforms

	// Pre-allocated C-ABI call structs so purego //go:uintptrescapes keeps
	// steady-state Render + Present at 0.0 allocs/run.
	cbBeginScratch    vkCommandBufferBeginInfo
	colorAttScratch   vkRenderingAttachmentInfo
	stencilAttScratch vkRenderingAttachmentInfo
	riScratch         vkRenderingInfo
	vpScratch         vkViewport
	scRectScratch     vkRect2D
	siScratch         vkSubmitInfo
	piScratch         vkPresentInfoKHR
	waitStageScratch  uint32
	barScratch        vkImageMemoryBarrier
	regScratch        vkBufferImageCopy
	curTexDS          vkDescriptorSet

	curSlot      int
	curCmd       vkCommandBuffer
	curImgIdx    uint32
	curTargetImg vkImage
	curTargetVW  vkImageView
	curTargetDS  vkDescriptorSet
	hasAcquired  bool
	firstSent    bool
	purgedBytes  uint64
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

	surf, err := createPlatformSurface(dev, host.Native())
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
	r.wsi.surface = surf
	if err := r.wsi.initOrRebuild(dev, r.store, uint32(physW), uint32(physH)); err != nil {
		r.Destroy()
		return nil, err
	}
	r.colorFmt = r.wsi.format
	r.width = int(r.wsi.width)
	r.height = int(r.wsi.height)
	r.ensureStencilAttachment()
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

	cpCI := vkCommandPoolCreateInfo{
		SType:            vkStructureTypeCommandPoolCreateInfo,
		Flags:            vkCommandPoolCreateResetCommandBufferBit,
		QueueFamilyIndex: dev.qFamily,
	}
	if res := r.cs.call4(dev.dp.createCommandPool, dev.dev, uintptr(unsafe.Pointer(&cpCI)), 0, uintptr(unsafe.Pointer(&r.cmdPool))); res != vkSuccess {
		r.Destroy()
		return nil, vkErr("vkCreateCommandPool", res)
	}

	cbAI := vkCommandBufferAllocateInfo{
		SType:              vkStructureTypeCommandBufferAllocateInfo,
		CommandPool:        r.cmdPool,
		Level:              vkCommandBufferLevelPrimary,
		CommandBufferCount: maxInFlight,
	}
	if res := r.cs.call3(dev.dp.allocateCommandBuffers, dev.dev, uintptr(unsafe.Pointer(&cbAI)), uintptr(unsafe.Pointer(&r.cmds[0]))); res != vkSuccess {
		r.Destroy()
		return nil, vkErr("vkAllocateCommandBuffers", res)
	}

	fCI := vkFenceCreateInfo{
		SType: vkStructureTypeFenceCreateInfo,
		Flags: vkFenceCreateSignaledBit,
	}
	sCI := vkSemaphoreCreateInfo{
		SType: vkStructureTypeSemaphoreCreateInfo,
	}
	for i := range maxInFlight {
		if res := r.cs.call4(dev.dp.createFence, dev.dev, uintptr(unsafe.Pointer(&fCI)), 0, uintptr(unsafe.Pointer(&r.inFlightFences[i]))); res != vkSuccess {
			r.Destroy()
			return nil, vkErr("vkCreateFence", res)
		}
		if res := r.cs.call4(dev.dp.createSemaphore, dev.dev, uintptr(unsafe.Pointer(&sCI)), 0, uintptr(unsafe.Pointer(&r.imgAvailSems[i]))); res != vkSuccess {
			r.Destroy()
			return nil, vkErr("vkCreateSemaphore(avail)", res)
		}
		if res := r.cs.call4(dev.dp.createSemaphore, dev.dev, uintptr(unsafe.Pointer(&sCI)), 0, uintptr(unsafe.Pointer(&r.renderDoneSems[i]))); res != vkSuccess {
			r.Destroy()
			return nil, vkErr("vkCreateSemaphore(done)", res)
		}
	}
	return r, nil
}

// Caps reports capabilities of the Vulkan backend.
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:           gpu.BackendVulkan,
		UnifiedMemory:     true,
		PartialDamage:     true,
		SubpixelText:      true,
		MemorylessStencil: true,
		BackdropBlur:      true,
		NativeCompositor:  !r.isOffscreen,
		WideGamut:         r.wideGamut,
		MaxTextureSize:    max(int(r.dev.pdProps.Limits.MaxImageDimension2D), 8192),
		MaxInFlight:       maxInFlight,
		HardwareMSAA:      1,
	}
}

// Resize recreates size-dependent offscreen attachments or WSI swapchain.
func (r *Renderer) Resize(width, height int, scale float32) {
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale > 0 {
		r.scale = scale
	}
	if width == r.width && height == r.height && (!r.isOffscreen || r.offscreenTex.img != 0) && (r.isOffscreen || r.wsi.swapchain != 0) {
		return
	}

	r.waitQueueIdle()
	r.width = width
	r.height = height

	r.releaseBlurPyramid()
	r.dev.destroyTexture(&r.stencilTex)
	r.ensureStencilAttachment()

	if r.isOffscreen {
		r.dev.destroyTexture(&r.offscreenTex)
		nt, ok := r.dev.createTexture2D(
			uint32(width), uint32(height), r.colorFmt,
			vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit,
		)
		if ok {
			nt.descSet = r.store.allocTexDescriptor(nt.view)
			r.offscreenTex = nt
		}
	} else if r.wsi.surface != 0 {
		if err := r.wsi.initOrRebuild(r.dev, r.store, uint32(width), uint32(height)); err == nil {
			r.colorFmt = r.wsi.format
			r.width = int(r.wsi.width)
			r.height = int(r.wsi.height)
		}
	}
}

// SetResidency manages explicit 3-tier Vulkan memory allocation & deallocation.
func (r *Renderer) SetResidency(tier platform.ResidencyTier) {
	r.residency = tier
	if tier == platform.ResidencyTier1A || tier == platform.ResidencyTier1B ||
		tier == platform.ResidencyHidden || tier == platform.ResidencyLowMemory {
		r.waitQueueIdle()
		r.releaseBlurPyramid()
	}
	if tier == platform.ResidencyLowMemory {
		r.dev.destroyTexture(&r.stencilTex)
		r.readbackBuf.destroy(r.dev)
	}
	r.purgedBytes = applyResidency(r.dev, tier, r.frameSeq.Load(), r.store, &r.atlasSync, r.waitQueueIdle)
}

// Destroy waits for all in-flight work on the device queue and frees all Vulkan objects.
func (r *Renderer) Destroy() {
	if r == nil || r.dev == nil {
		return
	}
	r.waitQueueIdle()
	r.wsi.destroyAll(r.dev, r.store)
	r.dev.destroyTexture(&r.offscreenTex)
	r.dev.destroyTexture(&r.stencilTex)
	r.releaseBlurPyramid()
	r.readbackBuf.destroy(r.dev)
	r.slabs.destroy()
	if r.store != nil {
		r.store.destroy()
		r.store = nil
	}
	for i := range maxInFlight {
		if r.inFlightFences[i] != 0 {
			r.cs.call3(r.dev.dp.destroyFence, r.dev.dev, uintptr(r.inFlightFences[i]), 0)
			r.inFlightFences[i] = 0
		}
		if r.imgAvailSems[i] != 0 {
			r.cs.call3(r.dev.dp.destroySemaphore, r.dev.dev, uintptr(r.imgAvailSems[i]), 0)
			r.imgAvailSems[i] = 0
		}
		if r.renderDoneSems[i] != 0 {
			r.cs.call3(r.dev.dp.destroySemaphore, r.dev.dev, uintptr(r.renderDoneSems[i]), 0)
			r.renderDoneSems[i] = 0
		}
	}
	if r.cmdPool != 0 {
		r.cs.call3(r.dev.dp.destroyCommandPool, r.dev.dev, uintptr(r.cmdPool), 0)
		r.cmdPool = 0
	}
}

func (r *Renderer) waitQueueIdle() {
	if r.dev == nil || r.dev.queue == 0 {
		return
	}
	r.dev.queueMu.Lock()
	r.cs.call1(r.dev.dp.queueWaitIdle, r.dev.queue)
	r.dev.queueMu.Unlock()
}

// BeginFrame ensures attachments match plan.Viewport before Render.
func (r *Renderer) BeginFrame(plan *scene.FramePlan, _ gpu.Resources) error {
	if plan == nil {
		return nil
	}
	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
	} else if plan.Scale > 0 {
		r.scale = plan.Scale
	}
	return nil
}

// Render records atlas uploads (B1), UMA slab sync, B5 blur passes, B3 partial
// damage, and instanced draw calls onto the triple-buffered command buffer.
func (r *Renderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if plan == nil {
		return stats, nil
	}

	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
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
	r.ensureStencilAttachment()

	slotIdx := int(r.frameIdx % maxInFlight)
	fence := r.inFlightFences[slotIdx]
	if res := r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx])), uintptr(vkTrue), ^uintptr(0)); res != vkSuccess {
		return stats, vkErr("vkWaitForFences", res)
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	r.dirtyRects = r.dirtyScratch[:0]
	fullDamage := plan.FullDamage || plan.BufferAge == 0
	if fullDamage {
		r.dirtyRects = append(r.dirtyRects, fullRect)
		stats.FullDamage = true
	} else {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if !clamped.Empty() {
				r.dirtyRects = append(r.dirtyRects, clamped)
			}
		}
		if len(r.dirtyRects) == 0 {
			stats.EncodeNS = time.Since(start).Nanoseconds()
			return stats, nil
		}
	}
	stats.DamageRects = uint32(len(r.dirtyRects))

	r.hasAcquired = false
	var targetImg vkImage
	var targetVW vkImageView
	var targetDS vkDescriptorSet
	var oldTargetLayout uint32
	if r.isOffscreen {
		targetImg = r.offscreenTex.img
		targetVW = r.offscreenTex.view
		targetDS = r.offscreenTex.descSet
		oldTargetLayout = r.offscreenTex.layout
	} else {
		acqRes := r.cs.call6(r.dev.dp.acquireNextImageKHR, r.dev.dev, uintptr(r.wsi.swapchain),
			^uintptr(0), uintptr(r.imgAvailSems[slotIdx]), 0, uintptr(unsafe.Pointer(&r.curImgIdx)))
		if acqRes == vkErrorOutOfDateKHR {
			_ = r.wsi.initOrRebuild(r.dev, r.store, uint32(r.width), uint32(r.height))
			return stats, nil
		}
		if acqRes != vkSuccess && acqRes != vkSuboptimalKHR {
			return stats, vkErr("vkAcquireNextImageKHR", acqRes)
		}
		r.hasAcquired = true
		imgIdx := r.curImgIdx
		targetImg = r.wsi.images[imgIdx]
		targetVW = r.wsi.views[imgIdx]
		targetDS = r.wsi.descSets[imgIdx]
		oldTargetLayout = r.wsi.layouts[imgIdx]
	}

	if res := r.cs.call3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx]))); res != vkSuccess {
		return stats, vkErr("vkResetFences", res)
	}

	cmd := r.cmds[slotIdx]
	_ = r.cs.call2(r.dev.dp.resetCommandBuffer, cmd, 0)
	r.cbBeginScratch = vkCommandBufferBeginInfo{
		SType: vkStructureTypeCommandBufferBeginInfo,
		Flags: vkCommandBufferUsageOneTimeSubmitBit,
	}
	if res := r.cs.call2(r.dev.dp.beginCommandBuffer, cmd, uintptr(unsafe.Pointer(&r.cbBeginScratch))); res != vkSuccess {
		return stats, vkErr("vkBeginCommandBuffer", res)
	}

	r.frameIdx++
	frame := r.frameSeq.Add(1)
	r.curSlot = slotIdx
	r.curCmd = cmd
	r.curTargetImg = targetImg
	r.curTargetVW = targetVW
	r.curTargetDS = targetDS

	// Sync slabs and B1 staged atlas/image uploads.
	r.slabs.syncSlot(slotIdx, plan)
	r.store.beginUploads(cmd, slotIdx)
	r.atlasSync.Sync(res, r.store)
	for i := range plan.Batches {
		if plan.Batches[i].Shader == scene.ShaderImage {
			r.store.imageDescriptor(uint16(plan.Batches[i].AtlasPage), res.Images, frame)
		}
	}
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
	if r.stencilTex.img != 0 && r.stencilTex.layout != vkImageLayoutDepthStencilAttachmentOptimal {
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, r.stencilTex.img, vkImageAspectStencilBit,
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
	}

	colorLoad := uint32(vkAttachmentLoadOpClear)
	if !fullDamage {
		colorLoad = vkAttachmentLoadOpLoad
	}
	r.beginDynamicRendering(cmd, targetVW, r.stencilTex.view, colorLoad, vkAttachmentLoadOpClear)

	stBase := uint8(stencilModeNone)
	if r.stencilTex.view != 0 {
		stBase = stencilModeDisabled
	}

	var boundPSO vkPipeline
	var boundTexDS vkDescriptorSet
	var boundSlabSet bool
	var hasScissor bool
	var lastScissor vkRect2D

	if colorLoad == vkAttachmentLoadOpLoad {
		clearPSO, err := r.dev.pipeline(psoClear, r.colorFmt, stBase)
		if err != nil {
			r.cs.call1(r.dev.dp.cmdEndRendering, cmd)
			return stats, err
		}
		r.cs.call3(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(clearPSO))
		boundPSO = clearPSO
		for _, dr := range r.dirtyRects {
			r.scRectScratch = vkRect2D{
				Offset: vkOffset2D{X: int32(dr.Min.X), Y: int32(dr.Min.Y)},
				Extent: vkExtent2D{Width: uint32(dr.Dx()), Height: uint32(dr.Dy())},
			}
			if !hasScissor || r.scRectScratch != lastScissor {
				r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
				lastScissor = r.scRectScratch
				hasScissor = true
			}
			r.cs.call5(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
		}
	}
	_ = fence

	bindSlabs := func(layout vkPipelineLayout) {
		r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
			uintptr(layout), 0, 1, uintptr(unsafe.Pointer(&r.slabs.descSets[slotIdx])), 0, 0)
		r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(layout),
			vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, 16, uintptr(unsafe.Pointer(&r.fu)))
		boundSlabSet = true
	}

	bindSlabs(r.dev.plQuad)

	for i := range plan.Batches {
		batch := plan.Batches[i]
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}

		batchClip := fullRect
		if batch.Clip != scene.ClipNone {
			cb := layer.ClipBounds
			if cb[2] <= 0 || cb[3] <= 0 {
				continue
			}
			batchClip = image.Rect(
				int(math.Floor(float64(cb[0]*scale))),
				int(math.Floor(float64(cb[1]*scale))),
				int(math.Ceil(float64((cb[0]+cb[2])*scale))),
				int(math.Ceil(float64((cb[1]+cb[3])*scale))),
			).Intersect(fullRect)
			if batchClip.Empty() {
				continue
			}
		}

		if batch.Shader == scene.ShaderBackdropBlur {
			startIdx := int(batch.Range.Start)
			endIdx := startIdx + int(batch.Range.Count)
			for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
				p := plan.Primitives[pIdx]
				r.cs.call1(r.dev.dp.cmdEndRendering, cmd)
				if err := r.encodeBackdropBlur(cmd, targetImg, targetVW, targetDS, p, layer, plan.Params, scale, batchClip); err != nil {
					return stats, err
				}
				stats.BlurPasses++
				stats.Draws++
				stats.Instances++
				r.beginDynamicRendering(cmd, targetVW, r.stencilTex.view, vkAttachmentLoadOpLoad, vkAttachmentLoadOpLoad)
				bindSlabs(r.dev.plQuad)
				boundPSO = 0
				boundTexDS = 0
				hasScissor = false
			}
			continue
		}

		var texDS vkDescriptorSet
		switch batch.Shader {
		case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
			texDS = r.store.atlasDescriptor(batch.AtlasKind, atlas.PageID(batch.AtlasPage))
		case scene.ShaderClipMask:
			texDS = r.store.atlasDescriptor(scene.AtlasShape, atlas.PageID(batch.AtlasPage))
		case scene.ShaderImage:
			texDS = r.store.imageDescriptor(uint16(batch.AtlasPage), res.Images, frame)
		}
		if (batch.Shader == scene.ShaderGlyphMask || batch.Shader == scene.ShaderGlyphColor ||
			batch.Shader == scene.ShaderGlyphSubpixel || batch.Shader == scene.ShaderImage ||
			batch.Shader == scene.ShaderClipMask) && texDS == 0 {
			continue
		}

		drawStMode := stBase
		if batch.Clip == scene.ClipStencil && r.stencilTex.view != 0 {
			if stPSO, err := r.dev.pipeline(psoStencilWrite, r.colorFmt, stencilModeDisabled); err == nil {
				r.cs.call3(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(stPSO))
				if !boundSlabSet {
					bindSlabs(r.dev.plQuad)
				}
				r.cs.call3(r.dev.dp.cmdSetStencilReference, cmd, 3, 1)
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
					r.cs.call5(r.dev.dp.cmdDraw, cmd, 6, uintptr(batch.Range.Count), 0, uintptr(batch.Range.Start))
				}
				boundPSO = stPSO
				drawStMode = stencilModeTestEqual
			}
		}

		kind := psoKindForClass(batch.Shader)
		pso, err := r.dev.pipeline(kind, r.colorFmt, drawStMode)
		if err != nil {
			r.cs.call1(r.dev.dp.cmdEndRendering, cmd)
			return stats, err
		}
		if pso != boundPSO {
			r.cs.call3(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(pso))
			boundPSO = pso
		}
		if drawStMode == stencilModeTestEqual {
			r.cs.call3(r.dev.dp.cmdSetStencilReference, cmd, 3, 1)
		}
		pl := r.dev.pipelineLayoutForKind(kind)
		if !boundSlabSet {
			bindSlabs(pl)
		}
		if texDS != 0 && texDS != boundTexDS {
			r.curTexDS = texDS
			r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			boundTexDS = texDS
		}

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
			r.cs.call5(r.dev.dp.cmdDraw, cmd, 6, uintptr(batch.Range.Count), 0, uintptr(batch.Range.Start))
			stats.Draws++
			stats.Instances += batch.Range.Count
		}
	}

	r.cs.call1(r.dev.dp.cmdEndRendering, cmd)
	if r.isOffscreen {
		r.offscreenTex.layout = vkImageLayoutColorAttachmentOptimal
	} else {
		r.wsi.layouts[r.curImgIdx] = vkImageLayoutColorAttachmentOptimal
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
func (r *Renderer) Present(host platform.RenderHost) error {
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

	if res := r.cs.call1(r.dev.dp.endCommandBuffer, cmd); res != vkSuccess {
		return vkErr("vkEndCommandBuffer", res)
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
		r.siScratch.PSignalSemaphores = &r.renderDoneSems[slot]
	}

	fence := r.inFlightFences[slot]
	r.dev.queueMu.Lock()
	subRes := r.cs.call4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	var presRes vkResult
	if subRes == vkSuccess && !r.isOffscreen && r.hasAcquired {
		r.piScratch = vkPresentInfoKHR{
			SType:              vkStructureTypePresentInfoKHR,
			WaitSemaphoreCount: 1,
			PWaitSemaphores:    &r.renderDoneSems[slot],
			SwapchainCount:     1,
			PSwapchains:        &r.wsi.swapchain,
			PImageIndices:      &r.curImgIdx,
		}
		presRes = r.cs.call2(r.dev.dp.queuePresentKHR, r.dev.queue, uintptr(unsafe.Pointer(&r.piScratch)))
	}
	r.dev.queueMu.Unlock()
	if subRes != vkSuccess {
		return vkErr("vkQueueSubmit", subRes)
	}
	if presRes == vkErrorOutOfDateKHR || presRes == vkSuboptimalKHR {
		_ = r.wsi.initOrRebuild(r.dev, r.store, uint32(r.width), uint32(r.height))
	} else if presRes < 0 {
		return vkErr("vkQueuePresentKHR", presRes)
	}

	if r.isOffscreen {
		if res := r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)); res != vkSuccess {
			return vkErr("vkWaitForFences(offscreen)", res)
		}
	}
	if host != nil && !r.firstSent {
		r.firstSent = true
		host.FirstFrame()
	}
	return nil
}

// Readback copies the offscreen RGBA8_UNORM color attachment into dst.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if !r.isOffscreen || r.offscreenTex.img == 0 || r.width <= 0 || r.height <= 0 {
		return 0, 0, 0, false
	}
	stride = r.width * 4
	need := stride * r.height
	if len(dst) < need {
		return stride, r.width, r.height, false
	}

	if r.curCmd != 0 {
		if err := r.Present(nil); err != nil {
			return 0, 0, 0, false
		}
	}

	r.readbackBuf.ensure(r.dev, uint64(need), vkBufferUsageTransferDstBit)
	if r.readbackBuf.buf == 0 || r.readbackBuf.ptr == nil {
		return 0, 0, 0, false
	}

	slot := r.curSlot
	fence := r.inFlightFences[slot]
	if r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)) != vkSuccess {
		return 0, 0, 0, false
	}
	r.cs.call3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])))

	cmd := r.cmds[slot]
	_ = r.cs.call2(r.dev.dp.resetCommandBuffer, cmd, 0)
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

	r.cs.call1(r.dev.dp.endCommandBuffer, cmd)

	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slot],
	}
	r.dev.queueMu.Lock()
	subRes := r.cs.call4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	r.dev.queueMu.Unlock()
	if subRes != vkSuccess {
		return 0, 0, 0, false
	}
	if r.cs.call5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)) != vkSuccess {
		return 0, 0, 0, false
	}

	src := unsafe.Slice((*byte)(r.readbackBuf.ptr), need)
	copy(dst[:need], src)
	return stride, r.width, r.height, true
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

func (r *Renderer) encodeBackdropBlur(
	cmd vkCommandBuffer,
	targetImg vkImage,
	targetVW vkImageView,
	targetDS vkDescriptorSet,
	p scene.Primitive,
	layer scene.LayerGPU,
	params []scene.ParamEntry,
	scale float32,
	batchClip image.Rectangle,
) error {
	if targetDS == 0 {
		return nil
	}
	r.ensureBlurPyramid()
	radiusPx := p.Extra[0] * scale
	if radiusPx < 0 {
		radiusPx = 0
	}

	downPSO, err := r.dev.pipeline(psoBlurDown, r.colorFmt, stencilModeNone)
	if err != nil {
		return err
	}
	upPSO, err := r.dev.pipeline(psoBlurUp, r.colorFmt, stencilModeNone)
	if err != nil {
		return err
	}
	stComp := uint8(stencilModeNone)
	if r.stencilTex.view != 0 {
		stComp = stencilModeDisabled
	}
	compPSO, err := r.dev.pipeline(psoBackdropComposite, r.colorFmt, stComp)
	if err != nil {
		return err
	}

	levels := 1
	if radiusPx > 3 {
		levels = 2
	}
	if radiusPx > 10 {
		levels = 3
	}

	// Transition targetImg -> SHADER_READ_ONLY_OPTIMAL for sampling mip[0].
	cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, targetImg, vkImageAspectColorBit,
		vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
		vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
		vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)

	srcDS := targetDS
	srcW, srcH := r.width, r.height
	for lvl := 0; lvl < levels; lvl++ {
		dstW := max(r.width>>(lvl+1), 1)
		dstH := max(r.height>>(lvl+1), 1)
		dstTex := &r.blurMips[lvl]
		r.bu = blurUniforms{
			texelX: 0.5 / float32(srcW),
			texelY: 0.5 / float32(srcH),
		}
		r.runFullscreenFilter(cmd, dstTex, dstW, dstH, downPSO, srcDS)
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
		r.bu = blurUniforms{
			texelX: 0.5 / float32(srcW),
			texelY: 0.5 / float32(srcH),
		}
		r.runFullscreenFilter(cmd, dstTex, dstW, dstH, upPSO, srcDS)
	}

	// Restore targetImg -> COLOR_ATTACHMENT_OPTIMAL before compositing blurred region back.
	cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, targetImg, vkImageAspectColorBit,
		vkImageLayoutShaderReadOnlyOptimal, vkImageLayoutColorAttachmentOptimal,
		vkAccessShaderReadBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
		vkPipelineStageFragmentShaderBit, vkPipelineStageColorAttachmentOutputBit)

	tint := gpu.ResolvePrimitiveColor(p, params)
	hasTint := uint32(0)
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		hasTint = 1
	}
	wx := layer.Transform[0]*p.Bounds[0] + layer.Transform[2]*p.Bounds[1] + layer.Transform[4]
	wy := layer.Transform[1]*p.Bounds[0] + layer.Transform[3]*p.Bounds[1] + layer.Transform[5]
	r.bu = blurUniforms{
		boundsPx: [4]float32{wx * scale, wy * scale, p.Bounds[2] * scale, p.Bounds[3] * scale},
		radiiPx:  [4]float32{p.UVOrRadii[0] * scale, p.UVOrRadii[1] * scale, p.UVOrRadii[2] * scale, p.UVOrRadii[3] * scale},
		tint:     tint,
		opacity:  layer.Opacity,
		hasTint:  hasTint,
	}

	r.beginDynamicRendering(cmd, targetVW, r.stencilTex.view, vkAttachmentLoadOpLoad, vkAttachmentLoadOpLoad)
	r.cs.call3(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(compPSO))
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(r.dev.plBlur), 0, 1, uintptr(unsafe.Pointer(&r.blurMips[0].descSet)), 0, 0)
	r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(r.dev.plBlur),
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
		r.cs.call5(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
	}
	r.cs.call1(r.dev.dp.cmdEndRendering, cmd)
	return nil
}

func (r *Renderer) runFullscreenFilter(cmd vkCommandBuffer, dstTex *vkTex, dstW, dstH int, pso vkPipeline, srcDS vkDescriptorSet) {
	srcStage := uint32(vkPipelineStageTopOfPipeBit)
	srcAcc := uint32(0)
	if dstTex.layout == vkImageLayoutShaderReadOnlyOptimal {
		srcStage = vkPipelineStageFragmentShaderBit
		srcAcc = vkAccessShaderReadBit
	} else if dstTex.layout == vkImageLayoutColorAttachmentOptimal {
		srcStage = vkPipelineStageColorAttachmentOutputBit
		srcAcc = vkAccessColorAttachmentWriteBit
	}
	if dstTex.layout != vkImageLayoutColorAttachmentOptimal {
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, dstTex.img, vkImageAspectColorBit,
			dstTex.layout, vkImageLayoutColorAttachmentOptimal,
			srcAcc, vkAccessColorAttachmentWriteBit,
			srcStage, vkPipelineStageColorAttachmentOutputBit)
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
		RenderArea:           vkRect2D{Extent: vkExtent2D{Width: uint32(dstW), Height: uint32(dstH)}},
		LayerCount:           1,
		ColorAttachmentCount: 1,
		PColorAttachments:    &r.colorAttScratch,
	}
	r.cs.call2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.riScratch)))
	r.vpScratch = vkViewport{Width: float32(dstW), Height: float32(dstH), MinDepth: 0, MaxDepth: 1}
	r.scRectScratch = vkRect2D{Extent: vkExtent2D{Width: uint32(dstW), Height: uint32(dstH)}}
	r.cs.call4(r.dev.dp.cmdSetViewport, cmd, 0, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
	r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
	r.cs.call3(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(pso))
	r.curTexDS = srcDS
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(r.dev.plBlur), 0, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(r.dev.plBlur),
		vkShaderStageFragmentBit, 0, 80, uintptr(unsafe.Pointer(&r.bu)))
	r.cs.call5(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
	r.cs.call1(r.dev.dp.cmdEndRendering, cmd)

	cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, dstTex.img, vkImageAspectColorBit,
		vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
		vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
		vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
	dstTex.layout = vkImageLayoutShaderReadOnlyOptimal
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

func (r *Renderer) ensureBlurPyramid() {
	for i := range blurPyramidLevels {
		if r.blurMips[i].img != 0 {
			continue
		}
		oldDS := r.blurMips[i].descSet
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		if t, ok := r.dev.createTexture2D(
			uint32(mw), uint32(mh), r.colorFmt,
			vkImageUsageColorAttachmentBit|vkImageUsageSampledBit,
		); ok {
			if oldDS != 0 {
				t.descSet = oldDS
				r.store.writeTexDescriptor(oldDS, t.view)
			} else {
				t.descSet = r.store.allocTexDescriptor(t.view)
			}
			r.blurMips[i] = t
		}
	}
}

func (r *Renderer) releaseBlurPyramid() {
	for i := range blurPyramidLevels {
		ds := r.blurMips[i].descSet
		r.dev.destroyTexture(&r.blurMips[i])
		r.blurMips[i] = vkTex{descSet: ds}
	}
}
