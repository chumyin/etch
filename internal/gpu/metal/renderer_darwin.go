//go:build darwin

package metal

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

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

// Renderer executes scene.FramePlan command streams on Apple Silicon GPUs via
// Metal, supporting both live CAMetalLayer presentation and headless offscreen
// RGBA8 rendering with deterministic Readback.
type Renderer struct {
	dev *Device
	cs  callScratch

	isOffscreen bool
	metalLayer  id // CAMetalLayer when presenting to a host view
	pixelFmt    uint64
	wideGamut   bool
	fbOnly      bool
	fbOnlyInit  bool

	width  int
	height int
	scale  float32

	slabs     umaSlabRing
	store     *stagedUploadStore
	atlasSync gpu.AtlasSync

	// Persistent offscreen color target & readback buffer.
	offscreenTex id
	readbackBuf  umaBuffer

	// On-chip Memoryless stencil attachment for ClipStencil layers.
	stencilTex id

	// Transient B5 Dual-Kawase backdrop blur mip pyramid textures (released on Tier1A+).
	blurMips [blurPyramidLevels]id

	// Triple-buffered in-flight synchronization.
	inflightCmds [maxInFlight]id
	frameIdx     uint64
	frameSeq     atomic.Uint64
	residency    platform.ResidencyTier

	// Per-frame transient encoding state (heap-owned inside Renderer -> 0 allocs).
	dirtyScratch [32]image.Rectangle
	dirtyRects   []image.Rectangle
	fu           frameUniforms
	bu           blurUniforms
	curCmd       id
	curTarget    id
	curDrawable  id
	curSlot      int
	curNeedBlur  bool
	firstSent    bool
	purgeableAmt uint64
}

// NewRenderer creates a Metal Renderer bound to host's CAMetalLayer.
func NewRenderer(dev *Device, host platform.RenderHost) (*Renderer, error) {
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
		if mlHost, ok := host.(interface{ EnsureMetalLayer() uintptr }); ok {
			layerPtr = mlHost.EnsureMetalLayer()
		}
	}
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
	wide := host.WideGamut()
	if wide {
		pixelFmt = mtlPixelFormatRGBA16Float
	}

	layer := id(layerPtr)
	msg1(layer, selSetDevice, uintptr(dev.mtlDev))
	msg1(layer, selSetPixelFormat, uintptr(pixelFmt))
	msg1(layer, selSetMaximumDrawableCount, maxInFlight)
	msg1(layer, selSetDisplaySyncEnabled, 1)
	msg1(layer, selSetFramebufferOnly, 1)
	setLayerDrawableSize(layer, float64(physW), float64(physH))

	r := &Renderer{
		dev:         dev,
		isOffscreen: false,
		metalLayer:  layer,
		pixelFmt:    pixelFmt,
		wideGamut:   wide,
		fbOnly:      true,
		fbOnlyInit:  true,
		width:       physW,
		height:      physH,
		scale:       float32(scale),
		slabs:       newUMASlabRing(dev.mtlDev),
		store:       newStagedUploadStore(dev.mtlDev),
	}
	r.dirtyRects = r.dirtyScratch[:0]
	r.ensureStencilAttachment()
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
		dev:         dev,
		isOffscreen: true,
		pixelFmt:    mtlPixelFormatRGBA8Unorm,
		width:       width,
		height:      height,
		scale:       scale,
		slabs:       newUMASlabRing(dev.mtlDev),
		store:       newStagedUploadStore(dev.mtlDev),
	}
	r.dirtyRects = r.dirtyScratch[:0]
	r.Resize(width, height, scale)
	return r, nil
}

// Caps reports capabilities of the Metal backend.
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:           gpu.BackendMetal,
		UnifiedMemory:     true,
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

// Resize updates render target dimensions and recreates size-dependent attachments.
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
	if width == r.width && height == r.height && (!r.isOffscreen || r.offscreenTex != 0) {
		if r.metalLayer != 0 {
			setLayerDrawableSize(r.metalLayer, float64(width), float64(height))
		}
		return
	}
	r.waitAllInFlight()
	r.width = width
	r.height = height

	r.releaseBlurPyramid()
	releaseObj(r.stencilTex)
	r.stencilTex = 0
	r.ensureStencilAttachment()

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
}

// SetResidency applies tiered MTLPurgeableState transitions across Metal buffers and textures.
func (r *Renderer) SetResidency(tier platform.ResidencyTier) {
	r.residency = tier
	if tier == platform.ResidencyTier1A || tier == platform.ResidencyTier1B ||
		tier == platform.ResidencyHidden || tier == platform.ResidencyLowMemory {
		r.releaseBlurPyramid()
	}
	if tier == platform.ResidencyLowMemory {
		r.waitAllInFlight()
		releaseObj(r.stencilTex)
		r.stencilTex = 0
		r.readbackBuf.destroy()
	}
	pBytes, _ := applyResidency(&r.cs, tier, r.frameSeq.Load(), r.curSlot, &r.slabs, r.store, &r.atlasSync)
	r.purgeableAmt = pBytes
}

// Destroy waits for idle GPU execution and releases all Renderer-owned Metal resources.
func (r *Renderer) Destroy() {
	r.waitAllInFlight()
	releaseObj(r.curDrawable)
	r.curDrawable = 0
	releaseObj(r.curCmd)
	r.curCmd = 0
	releaseObj(r.offscreenTex)
	r.offscreenTex = 0
	releaseObj(r.stencilTex)
	r.stencilTex = 0
	r.readbackBuf.destroy()
	r.releaseBlurPyramid()
	r.slabs.destroy()
	if r.store != nil {
		r.store.destroy()
	}
}

// BeginFrame ensures dimensions match plan.Viewport before Render.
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

func (r *Renderer) endPool(pool uintptr) {
	r.cs.poolPop(pool)
	runtime.UnlockOSThread()
}

func (r *Renderer) abortFrame() {
	r.cs.releaseObj(r.curDrawable)
	r.curDrawable = 0
	r.cs.releaseObj(r.curCmd)
	r.curCmd = 0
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
		applyResidency(&r.cs, platform.ResidencyActive, r.frameSeq.Load(), r.curSlot, &r.slabs, r.store, &r.atlasSync)
		r.residency = platform.ResidencyActive
		r.purgeableAmt = 0
	}
	r.ensureStencilAttachment()

	slotIdx := int(r.frameIdx % maxInFlight)
	r.frameIdx++
	frame := r.frameSeq.Add(1)
	r.curSlot = slotIdx

	// Wait on the 3-frames-old command buffer before reusing this ring slot's UMA memory.
	if prevCmd := r.inflightCmds[slotIdx]; prevCmd != 0 {
		r.cs.msg0(prevCmd, selWaitUntilCompleted)
		r.cs.releaseObj(prevCmd)
		r.inflightCmds[slotIdx] = 0
	}

	// Scan once for backdrop blur (B2) and clamp damage rects (B3).
	needBlur := false
	for i := range plan.Batches {
		if plan.Batches[i].Shader == scene.ShaderBackdropBlur {
			needBlur = true
			break
		}
	}
	r.curNeedBlur = needBlur

	fullRect := image.Rect(0, 0, r.width, r.height)
	r.dirtyRects = r.dirtyScratch[:0]
	fullDamage := plan.FullDamage || plan.BufferAge == 0 || (!r.isOffscreen && plan.BufferAge == 0)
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

	// B2: toggle CAMetalLayer framebufferOnly before nextDrawable acquisition.
	if !r.isOffscreen && r.metalLayer != 0 {
		wantFBOnly := !needBlur
		if !r.fbOnlyInit || r.fbOnly != wantFBOnly {
			var v uintptr
			if wantFBOnly {
				v = 1
			}
			r.cs.msg1(r.metalLayer, selSetFramebufferOnly, v)
			r.fbOnly = wantFBOnly
			r.fbOnlyInit = true
		}
	}

	// Acquire unretained command buffer and retain it directly across Render -> Present.
	cmd := r.cs.msg0(r.dev.queue, selCommandBufferWithUnretainedRefs)
	if cmd == 0 {
		return stats, fmt.Errorf("metal: failed to allocate command buffer")
	}
	r.cs.msg0(cmd, selRetain)
	r.curCmd = cmd

	// Sync UMA triple-buffered slabs and B1 staged private atlas + image textures.
	r.slabs.syncSlot(slotIdx, plan)
	r.store.beginFrame(cmd, slotIdx)
	r.atlasSync.Sync(res, r.store)
	if r.store.needResync {
		r.atlasSync.Reset()
		r.atlasSync.Sync(res, r.store)
	}
	for i := range plan.Batches {
		if plan.Batches[i].Shader == scene.ShaderImage {
			r.store.ensureImage(res.Images, uint16(plan.Batches[i].AtlasPage), frame)
		}
	}
	r.store.endBlitIfOpen()

	// Resolve frame color attachment texture.
	var targetTex id
	r.curDrawable = 0
	if r.isOffscreen {
		targetTex = r.offscreenTex
	} else {
		drawable := r.cs.msg0(r.metalLayer, selNextDrawable)
		if drawable == 0 {
			r.cs.releaseObj(cmd)
			r.curCmd = 0
			return stats, fmt.Errorf("metal: CAMetalLayer nextDrawable returned nil")
		}
		// Retain autoreleased CAMetalDrawable across Render -> Present.
		r.cs.msg0(drawable, selRetain)
		r.curDrawable = drawable
		targetTex = r.cs.msg0(drawable, selTexture)
	}
	r.curTarget = targetTex

	loadAction := mtlLoadActionClear
	if !fullDamage {
		loadAction = mtlLoadActionLoad
	}
	enc := r.beginRenderPass(cmd, targetTex, loadAction, mtlLoadActionClear)
	if enc == 0 {
		r.abortFrame()
		return stats, fmt.Errorf("metal: failed to begin render encoder")
	}

	r.fu = frameUniforms{
		viewportW:  float32(r.width),
		viewportH:  float32(r.height),
		scale:      scale,
		paramCount: uint32(len(plan.Params)),
	}

	var boundPSO id
	var boundTex id
	var boundDSS id
	var hasScissor bool
	var lastScissor mtlScissorRect

	// B3 partial damage clear pass when using MTLLoadActionLoad.
	if loadAction == mtlLoadActionLoad {
		clearPSO, err := r.dev.pipeline(psoClear, r.pixelFmt, mtlPixelFormatStencil8)
		if err != nil {
			r.cs.msg0(enc, selEndEncoding)
			r.abortFrame()
			return stats, err
		}
		r.cs.msg1(enc, selSetRenderPipelineState, uintptr(clearPSO))
		r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
		boundPSO = clearPSO
		boundDSS = r.dev.dssDisabled
		for _, dr := range r.dirtyRects {
			scRect := mtlScissorRect{
				X:      uint64(dr.Min.X),
				Y:      uint64(dr.Min.Y),
				Width:  uint64(dr.Dx()),
				Height: uint64(dr.Dy()),
			}
			if !hasScissor || scRect != lastScissor {
				r.cs.setScissor(enc, scRect)
				lastScissor = scRect
				hasScissor = true
			}
			r.cs.msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
		}
	}

	r.bindFrameBuffers(enc, slotIdx)
	for i := range plan.Batches {
		batch := plan.Batches[i]
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}

		// Intersect batch clip rect with damage rects.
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
				r.cs.msg0(enc, selEndEncoding)
				if err := r.encodeBackdropBlur(cmd, targetTex, p, layer, plan.Params, scale, batchClip); err != nil {
					r.abortFrame()
					return stats, err
				}
				stats.BlurPasses++
				stats.Draws++
				stats.Instances++
				enc = r.beginRenderPass(cmd, targetTex, mtlLoadActionLoad, mtlLoadActionLoad)
				r.bindFrameBuffers(enc, slotIdx)
				boundPSO = 0
				boundTex = 0
				boundDSS = 0
				hasScissor = false
			}
			continue
		}

		pso, err := r.dev.pipelineForClass(batch.Shader, r.pixelFmt, mtlPixelFormatStencil8)
		if err != nil {
			r.cs.msg0(enc, selEndEncoding)
			r.abortFrame()
			return stats, err
		}

		var tex id
		switch batch.Shader {
		case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
			tex = r.store.atlasTexture(batch.AtlasKind, uint16(batch.AtlasPage))
		case scene.ShaderClipMask:
			tex = r.store.atlasTexture(scene.AtlasShape, uint16(batch.AtlasPage))
		case scene.ShaderImage:
			tex = r.store.ensureImage(res.Images, uint16(batch.AtlasPage), frame)
		}
		if (batch.Shader == scene.ShaderGlyphMask || batch.Shader == scene.ShaderGlyphColor ||
			batch.Shader == scene.ShaderGlyphSubpixel || batch.Shader == scene.ShaderImage ||
			batch.Shader == scene.ShaderClipMask) && tex == 0 {
			continue
		}

		// Handle Memoryless stencil pass when layer uses ClipStencil.
		if batch.Clip == scene.ClipStencil {
			stWritePSO, err := r.dev.pipeline(psoStencilWrite, r.pixelFmt, mtlPixelFormatStencil8)
			if err == nil {
				r.cs.msg1(enc, selSetRenderPipelineState, uintptr(stWritePSO))
				if boundDSS != r.dev.dssStencilWrite {
					r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssStencilWrite))
					boundDSS = r.dev.dssStencilWrite
				}
				r.cs.msg1(enc, selSetStencilReferenceValue, 1)
				for _, dr := range r.dirtyRects {
					area := batchClip.Intersect(dr)
					if area.Empty() {
						continue
					}
					scRect := mtlScissorRect{
						X:      uint64(area.Min.X),
						Y:      uint64(area.Min.Y),
						Width:  uint64(area.Dx()),
						Height: uint64(area.Dy()),
					}
					if !hasScissor || scRect != lastScissor {
						r.cs.setScissor(enc, scRect)
						lastScissor = scRect
						hasScissor = true
					}
					r.cs.msg5(enc, selDrawPrimitivesInstanced,
						uintptr(mtlPrimitiveTypeTriangle),
						0, 6,
						uintptr(batch.Range.Count),
						uintptr(batch.Range.Start),
					)
				}
				boundPSO = stWritePSO
				r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssStencilTest))
				boundDSS = r.dev.dssStencilTest
				r.cs.msg1(enc, selSetStencilReferenceValue, 1)
			}
		} else if boundDSS != r.dev.dssDisabled {
			r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
			boundDSS = r.dev.dssDisabled
		}

		if pso != boundPSO {
			r.cs.msg1(enc, selSetRenderPipelineState, uintptr(pso))
			boundPSO = pso
		}
		if tex != 0 && tex != boundTex {
			r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), 0)
			boundTex = tex
		}

		for _, dr := range r.dirtyRects {
			area := batchClip.Intersect(dr)
			if area.Empty() {
				continue
			}
			scRect := mtlScissorRect{
				X:      uint64(area.Min.X),
				Y:      uint64(area.Min.Y),
				Width:  uint64(area.Dx()),
				Height: uint64(area.Dy()),
			}
			if !hasScissor || scRect != lastScissor {
				r.cs.setScissor(enc, scRect)
				lastScissor = scRect
				hasScissor = true
			}
			r.cs.msg5(enc, selDrawPrimitivesInstanced,
				uintptr(mtlPrimitiveTypeTriangle),
				0, 6,
				uintptr(batch.Range.Count),
				uintptr(batch.Range.Start),
			)
			stats.Draws++
			stats.Instances += batch.Range.Count
		}
	}

	r.cs.msg0(enc, selEndEncoding)

	stats.UploadedBytes = r.store.frameUploaded
	stats.StagedCopies = r.store.frameCopies
	stats.PurgeableBytes = r.purgeableAmt
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

// Present commits the encoded frame (presenting CAMetalLayer drawable on live
// hosts or executing the offscreen command buffer cleanly).
func (r *Renderer) Present(host platform.RenderHost) error {
	if r.curCmd == 0 {
		return nil
	}
	runtime.LockOSThread()
	pool := r.cs.poolPush()
	defer r.endPool(pool)

	cmd := r.curCmd
	r.curCmd = 0
	if !r.isOffscreen && r.curDrawable != 0 {
		r.cs.msg1(cmd, selPresentDrawable, uintptr(r.curDrawable))
		r.cs.releaseObj(r.curDrawable)
		r.curDrawable = 0
	}
	r.cs.msg0(cmd, selCommit)
	if r.isOffscreen {
		r.cs.msg0(cmd, selWaitUntilCompleted)
		r.cs.releaseObj(cmd)
	} else {
		r.inflightCmds[r.curSlot] = cmd
	}
	if host != nil && !r.firstSent {
		r.firstSent = true
		host.FirstFrame()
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
		_ = r.Present(nil)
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

func (r *Renderer) beginRenderPass(cmd, colorTex id, colorLoad, stencilLoad uint64) id {
	rpd := r.cs.msg0(id(clsMTLRenderPassDescriptor), selRenderPassDescriptor)
	ca := r.cs.msg1(r.cs.msg0(rpd, selColorAttachments), selObjectAtIndexedSubscript, 0)
	r.cs.msg1(ca, selSetTexture, uintptr(colorTex))
	r.cs.msg1(ca, selSetLoadAction, uintptr(colorLoad))
	r.cs.msg1(ca, selSetStoreAction, uintptr(mtlStoreActionStore))
	if colorLoad == mtlLoadActionClear {
		r.cs.clearZero(ca)
	}
	if r.stencilTex != 0 {
		sa := r.cs.msg0(rpd, selStencilAttachment)
		r.cs.msg1(sa, selSetTexture, uintptr(r.stencilTex))
		r.cs.msg1(sa, selSetLoadAction, uintptr(stencilLoad))
		r.cs.msg1(sa, selSetStoreAction, uintptr(mtlStoreActionDontCare))
		if stencilLoad == mtlLoadActionClear {
			r.cs.msg1(sa, selSetClearStencil, 0)
		}
	}
	enc := r.cs.msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(rpd))
	if enc != 0 {
		r.cs.setViewport(enc, mtlViewport{
			OriginX: 0, OriginY: 0,
			Width: float64(r.width), Height: float64(r.height),
			ZNear: 0, ZFar: 1,
		})
		r.cs.msg1(enc, selSetCullMode, uintptr(mtlCullModeNone))
	}
	return enc
}

func (r *Renderer) bindFrameBuffers(enc id, slotIdx int) {
	pBuf := r.slabs.prims[slotIdx].buf
	lBuf := r.slabs.layers[slotIdx].buf
	uBuf := r.slabs.params[slotIdx].buf

	r.cs.msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(pBuf), 0, 0)
	r.cs.msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(lBuf), 0, 1)
	r.cs.msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 2)

	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(pBuf), 0, 0)
	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(lBuf), 0, 1)
	r.cs.msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(uBuf), 0, 2)
	r.cs.msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 3)
	r.cs.msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
}

func (r *Renderer) encodeBackdropBlur(
	cmd, targetTex id,
	p scene.Primitive,
	layer scene.LayerGPU,
	params []scene.ParamEntry,
	scale float32,
	batchClip image.Rectangle,
) error {
	r.ensureBlurPyramid()
	radiusPx := p.Extra[0] * scale
	if radiusPx < 0 {
		radiusPx = 0
	}

	downPSO, err := r.dev.pipeline(psoBlurDown, r.pixelFmt, 0)
	if err != nil {
		return err
	}
	upPSO, err := r.dev.pipeline(psoBlurUp, r.pixelFmt, 0)
	if err != nil {
		return err
	}
	compPSO, err := r.dev.pipeline(psoBackdropComposite, r.pixelFmt, mtlPixelFormatStencil8)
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

	// Downsample pyramid: targetTex -> mip[0] -> mip[1] -> ...
	srcTex := targetTex
	srcW, srcH := r.width, r.height
	for lvl := 0; lvl < levels; lvl++ {
		dstW := max(r.width>>(lvl+1), 1)
		dstH := max(r.height>>(lvl+1), 1)
		dstTex := r.blurMips[lvl]
		r.bu = blurUniforms{
			texelX: 0.5 / float32(srcW),
			texelY: 0.5 / float32(srcH),
		}
		r.runFullscreenFilter(cmd, dstTex, dstW, dstH, downPSO, srcTex)
		srcTex = dstTex
		srcW, srcH = dstW, dstH
	}

	// Upsample tent filters back to blurMips[0].
	for lvl := levels - 1; lvl > 0; lvl-- {
		srcTex = r.blurMips[lvl]
		srcW = max(r.width>>(lvl+1), 1)
		srcH = max(r.height>>(lvl+1), 1)
		dstTex := r.blurMips[lvl-1]
		dstW := max(r.width>>lvl, 1)
		dstH := max(r.height>>lvl, 1)
		r.bu = blurUniforms{
			texelX: 0.5 / float32(srcW),
			texelY: 0.5 / float32(srcH),
		}
		r.runFullscreenFilter(cmd, dstTex, dstW, dstH, upPSO, srcTex)
	}

	// Composite blurred frosted rounded rect into targetTex across active damage.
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

	enc := r.beginRenderPass(cmd, targetTex, mtlLoadActionLoad, mtlLoadActionLoad)
	r.cs.msg1(enc, selSetRenderPipelineState, uintptr(compPSO))
	r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
	r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(r.blurMips[0]), 0)
	r.cs.msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	r.cs.msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.bu)), unsafe.Sizeof(r.bu), 0)
	for _, dr := range r.dirtyRects {
		area := batchClip.Intersect(dr)
		if area.Empty() {
			continue
		}
		r.cs.setScissor(enc, mtlScissorRect{
			X:      uint64(area.Min.X),
			Y:      uint64(area.Min.Y),
			Width:  uint64(area.Dx()),
			Height: uint64(area.Dy()),
		})
		r.cs.msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
	}
	r.cs.msg0(enc, selEndEncoding)
	return nil
}

func (r *Renderer) runFullscreenFilter(cmd, dstTex id, dstW, dstH int, pso, srcTex id) {
	rpd := r.cs.msg0(id(clsMTLRenderPassDescriptor), selRenderPassDescriptor)
	ca := r.cs.msg1(r.cs.msg0(rpd, selColorAttachments), selObjectAtIndexedSubscript, 0)
	r.cs.msg1(ca, selSetTexture, uintptr(dstTex))
	r.cs.msg1(ca, selSetLoadAction, uintptr(mtlLoadActionDontCare))
	r.cs.msg1(ca, selSetStoreAction, uintptr(mtlStoreActionStore))

	enc := r.cs.msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(rpd))
	r.cs.setViewport(enc, mtlViewport{Width: float64(dstW), Height: float64(dstH), ZFar: 1})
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

func (r *Renderer) ensureBlurPyramid() {
	for i := range blurPyramidLevels {
		if r.blurMips[i] != 0 {
			continue
		}
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		r.blurMips[i] = createPrivateTexture2D(
			r.dev.mtlDev,
			r.pixelFmt,
			mw, mh,
			mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
		)
	}
}

func (r *Renderer) releaseBlurPyramid() {
	for i := range blurPyramidLevels {
		releaseObj(r.blurMips[i])
		r.blurMips[i] = 0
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
