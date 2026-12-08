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
	seenDrawableIDs   [maxTrackedDrawables]uint32
	seenDrawableSeq   [maxTrackedDrawables]uint64
	seenNext          int
	texSurfIDFn       func(id) uint32
	needFullFrame     bool
	layerChanged      bool
	synced            bool
	curSync           bool
	offscreenRendered bool

	width  int
	height int
	scale  float32

	store     *stagedUploadStore
	atlasSync gpu.AtlasSync


	// Retained render pass descriptors to avoid per-pass ObjC allocations.
	mainRPD        id
	mainColorAtt   id
	mainDepthAtt   id
	mainStencilAtt id
	mainColorTex   id
	mainColorLoad  uint64
	mainDepthTex   id
	mainStencilTex id


	// Persistent offscreen color target, optional IOSurface, & readback buffer.
	offscreenTex    id
	offscreenIOSurf uintptr
	isIOSurface     bool
	readbackBuf     umaBuffer

	// Lazy on-chip Memoryless stencil and depth+stencil attachments.
	stencilTex      id
	depthStencilTex id


	// Triple-buffered in-flight synchronization + off-main-thread drawable prefetch.
	inflightCmds  [maxInFlight]id
	fetcher       drawableFetcher
	motionActive  bool
	lastPresentNS int64
	frameIdx      uint64
	frameSeq     atomic.Uint64
	residency    driver.ResidencyTier

	// Per-frame transient encoding state (heap-owned inside Renderer -> 0 allocs).
	dirtyScratch [32]image.Rectangle
	dirtyRects   []image.Rectangle
	curCmd       id
	curEnc       id
	curTarget    id
	curDrawable  id
	curSlot      int
	firstSent    bool
	purgeableAmt uint64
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
	msg1(layer, selSetPresentsWithTransaction, 1)
	setLayerDrawableSizeAtomic(layer, float64(physW), float64(physH))

	r := &Renderer{
		dev:               dev,
		isOffscreen:       false,
		host:              host,
		metalLayer:        layer,
		pixelFmt:          pixelFmt,
		wideGamut:         false,
		needFullFrame:     true,
		layerChanged:      true,
		synced:            true,
		width:             physW,
		height:            physH,
		scale:             float32(scale),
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
	}
	r.store.queue = dev.queue
	r.store.beforeSharedOverwrite = r.waitAllInFlight
	r.dirtyRects = r.dirtyScratch[:0]
	r.Resize(width, height, scale)
	return r, nil
}

// NewIOSurfaceOffscreenRenderer creates a headless Metal Renderer backed by a
// zero-copy IOSurface-shared RGBA8Unorm render target for cross-process or
// compositor interop.
func NewIOSurfaceOffscreenRenderer(dev *Device, width, height int, scale float32) (*Renderer, error) {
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
		isIOSurface:       true,
		pixelFmt:          mtlPixelFormatRGBA8Unorm,
		needFullFrame:     true,
		width:             width,
		height:            height,
		scale:             scale,
	}
	r.store.queue = dev.queue
	r.store.beforeSharedOverwrite = r.waitAllInFlight
	r.dirtyRects = r.dirtyScratch[:0]
	if err := r.Resize(width, height, scale); err != nil {
		r.Destroy()
		return nil, err
	}
	return r, nil
}

// OffscreenIOSurface returns the backing IOSurfaceRef when created via NewIOSurfaceOffscreenRenderer.
func (r *Renderer) OffscreenIOSurface() uintptr {
	if r == nil {
		return 0
	}
	return r.offscreenIOSurf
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
		MemorylessStencil: true,
		BackdropBlur:      true,
		NativeCompositor:  true,
		WideGamut:         r.wideGamut,
		ExternalTexture:   true,
		ExternalYCbCr:     true,
		SubtreeExport:     true,
		CustomShaders:     true,
		MaxTextureSize:    16384,
		MaxInFlight:       maxInFlight,
		HardwareMSAA:      1,
	}
}

const (
	maxTrackedBufferAge = 4
	maxTrackedDrawables = 4
)

func (r *Renderer) drawableSurfaceID(tex id) uint32 {
	if r.texSurfIDFn != nil {
		return r.texSurfIDFn(tex)
	}
	return textureIOSurfaceID(tex)
}

func (r *Renderer) clearSeenDrawables() {
	r.seenDrawableIDs = [maxTrackedDrawables]uint32{}
	r.seenDrawableSeq = [maxTrackedDrawables]uint64{}
	r.seenNext = 0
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
	if r.metalLayer != 0 {
		if tex := r.fetcher.peekTexture(r.metalLayer); tex != 0 {
			surfID := r.drawableSurfaceID(tex)
			if surfID == 0 {
				return 0
			}
			for i := range r.seenDrawableIDs {
				if r.seenDrawableIDs[i] == surfID {
					seq := r.seenDrawableSeq[i]
					if seq == 0 || seq > curSeq || curSeq-seq+1 > maxTrackedBufferAge {
						return 0
					}
					return int(curSeq-seq) + 1
				}
			}
			return 0
		}
	}
	var minSeq uint64
	for i := range r.seenDrawableIDs {
		if r.seenDrawableIDs[i] == 0 || r.seenDrawableSeq[i] == 0 {
			continue
		}
		seq := r.seenDrawableSeq[i]
		if seq > curSeq || curSeq-seq+1 > maxTrackedBufferAge {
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
	scaleChanged := scale > 0 && scale != r.scale
	if scale > 0 {
		r.scale = scale
	}
	if width == r.width && height == r.height && (!r.isOffscreen || r.offscreenTex != 0) {
		if !r.isOffscreen && r.metalLayer != 0 && scaleChanged {
			r.fetcher.drain()
			setLayerDrawableSizeAtomic(r.metalLayer, float64(width), float64(height))
			r.layerChanged = true
		}
		return nil
	}
	if !r.isOffscreen {
		r.fetcher.drain()
	}
	r.waitAllInFlight()
	r.width = width
	r.height = height
	r.clearSeenDrawables()
	r.needFullFrame = true
	r.offscreenRendered = false

	r.clearPassDescriptorTextures()
	releaseObj(r.stencilTex)
	r.stencilTex = 0
	releaseObj(r.depthStencilTex)
	r.depthStencilTex = 0

	if r.isOffscreen {
		releaseObj(r.offscreenTex)
		r.offscreenTex = 0
		if r.offscreenIOSurf != 0 {
			cfRelease(r.offscreenIOSurf)
			r.offscreenIOSurf = 0
		}
		if r.isIOSurface {
			surf := CreateRGBAIOSurface(width, height)
			if surf == 0 {
				return fmt.Errorf("metal: CreateRGBAIOSurface(%dx%d) failed", width, height)
			}
			tex := createIOSurfaceTexture2D(r.dev.mtlDev, r.pixelFmt, width, height, surf, 0)
			if tex == 0 {
				cfRelease(surf)
				return fmt.Errorf("metal: newTextureWithDescriptor:iosurface failed")
			}
			r.offscreenIOSurf = surf
			r.offscreenTex = tex
		} else {
			r.offscreenTex = createPrivateTexture2D(
				r.dev.mtlDev,
				r.pixelFmt,
				width,
				height,
				mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
			)
		}
	} else if r.metalLayer != 0 {
		setLayerDrawableSizeAtomic(r.metalLayer, float64(width), float64(height))
		r.layerChanged = true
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
	r.clearSeenDrawables()
	r.needFullFrame = true
	r.offscreenRendered = false
	releaseObj(r.offscreenTex)
	r.offscreenTex = 0
	if r.offscreenIOSurf != 0 {
		cfRelease(r.offscreenIOSurf)
		r.offscreenIOSurf = 0
	}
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
	r.curSync = false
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


// Ready implements gpu.FrameWaiter so paced Engine frames defer without
// stalling the main thread when WindowServer has not released a drawable yet.
func (r *Renderer) Ready(wake func()) bool {
	if r == nil || r.isOffscreen || r.metalLayer == 0 || r.residency != driver.ResidencyActive || r.layerChanged {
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
	sync := r.curSync
	r.curSync = false

	if r.isOffscreen {
		msg0(cmd, selCommit)
		msg0(cmd, selWaitUntilCompleted)
		releaseObj(cmd)
		if drawable != 0 {
			releaseObj(drawable)
		}
	} else {
		if drawable != 0 {
			r.layerChanged = false
			if sync {
				msg0(cmd, selCommit)
				msg0(cmd, selWaitUntilScheduled)
				msg0(drawable, selPresent)
			} else {
				msg1(cmd, selPresentDrawable, uintptr(drawable))
				msg0(cmd, selCommit)
			}
			releaseObj(drawable)
		} else {
			msg0(cmd, selCommit)
		}
		r.inflightCmds[r.curSlot] = cmd
		nowNS := time.Now().UnixNano()
		activeBurst := r.motionActive || (r.lastPresentNS != 0 && nowNS-r.lastPresentNS <= int64(250*time.Millisecond))
		r.lastPresentNS = nowNS
		if !sync && r.metalLayer != 0 && activeBurst {
			r.fetcher.start(r.metalLayer)
		}
	}
	r.clearPassDescriptorTextures()
	if r.host != nil && !r.firstSent {
		r.firstSent = true
		r.host.FirstFrame()
	}
	return nil
}

// SetMotionActive hints whether continuous animation or scrolling is active so
// idle single-frame updates avoid background drawable prefetching.
func (r *Renderer) SetMotionActive(active bool) {
	if r == nil {
		return
	}
	r.motionActive = active
}

// ExportOffscreenTexture exposes the rendered offscreen target (IOSurface when
// IOSurface-backed, or zero-copy id<MTLTexture> otherwise) without CPU readback.
func (r *Renderer) ExportOffscreenTexture() (gpu.ExternalTextureDesc, bool) {
	if r == nil || !r.isOffscreen || r.offscreenTex == 0 || r.width <= 0 || r.height <= 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	fmtOut := gpu.TexFormatRGBA8Premul
	if r.pixelFmt == mtlPixelFormatBGRA8Unorm {
		fmtOut = gpu.TexFormatBGRA8Premul
	}
	if r.offscreenIOSurf != 0 {
		return gpu.ExternalTextureDesc{
			Kind:          gpu.ExternalHandleIOSurface,
			Width:         r.width,
			Height:        r.height,
			Format:        fmtOut,
			Premultiplied: true,
			BackendHint:   gpu.BackendMetal,
			Handle:        r.offscreenIOSurf,
		}, true
	}
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleMTLTexture,
		Width:         r.width,
		Height:        r.height,
		Format:        fmtOut,
		Premultiplied: true,
		BackendHint:   gpu.BackendMetal,
		Handle:        uintptr(r.offscreenTex),
	}, true
}

// ExportPassTexture returns a zero-copy ExternalTextureDesc wrapping the
// persistent Metal texture of an exported PassExport target.
func (r *Renderer) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if r == nil || exportID == 0 || r.exportRTs == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	rt := r.exportRTs[exportID]
	if rt == nil || rt.tex == 0 || rt.w <= 0 || rt.h <= 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	fmtOut := gpu.TexFormatRGBA8Premul
	if r.pixelFmt == mtlPixelFormatBGRA8Unorm {
		fmtOut = gpu.TexFormatBGRA8Premul
	}
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleMTLTexture,
		Width:         rt.w,
		Height:        rt.h,
		Format:        fmtOut,
		Premultiplied: true,
		BackendHint:   gpu.BackendMetal,
		Handle:        uintptr(rt.tex),
	}, true
}

// ReadbackExportPass copies the exported PassExport framebuffer into dst as premultiplied RGBA8.
func (r *Renderer) ReadbackExportPass(exportID uint16, dst []byte) (stride, width, height int, ok bool) {
	if r == nil || exportID == 0 || r.exportRTs == nil {
		return 0, 0, 0, false
	}
	rt := r.exportRTs[exportID]
	if rt == nil || rt.tex == 0 || rt.w <= 0 || rt.h <= 0 {
		return 0, 0, 0, false
	}
	return r.readbackTexture(rt.tex, rt.w, rt.h, dst)
}

// Readback copies the offscreen RGBA8 framebuffer into dst, waiting for any
// pending offscreen command buffer first if Present was not called yet.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if !r.isOffscreen || r.offscreenTex == 0 || r.width <= 0 || r.height <= 0 {
		return 0, 0, 0, false
	}
	return r.readbackTexture(r.offscreenTex, r.width, r.height, dst)
}

func (r *Renderer) readbackTexture(tex id, w, h int, dst []byte) (stride, width, height int, ok bool) {
	stride = w * 4
	need := stride * h
	if len(dst) < need {
		return stride, w, h, false
	}

	if r.curCmd != 0 {
		_ = r.Present()
	} else {
		r.waitAllInFlight()
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	r.readbackBuf.ensure(r.dev.mtlDev, uint64(need))
	cmd := msg0(r.dev.queue, selCommandBuffer)
	blit := msg0(cmd, selBlitCommandEncoder)
	blitCopyTextureToBuffer(
		blit,
		tex, 0, 0,
		mtlOrigin{0, 0, 0},
		mtlSize{uint64(w), uint64(h), 1},
		r.readbackBuf.buf, 0, uint64(stride), uint64(need),
	)
	msg0(blit, selEndEncoding)
	msg0(cmd, selCommit)
	msg0(cmd, selWaitUntilCompleted)

	src := unsafe.Slice((*byte)(r.readbackBuf.ptr), need)
	copy(dst[:need], src)
	if r.pixelFmt == mtlPixelFormatBGRA8Unorm {
		for i := 0; i+3 < need; i += 4 {
			dst[i], dst[i+2] = dst[i+2], dst[i]
		}
	}
	return stride, w, h, true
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
