//go:build darwin

package metal

import (
	"fmt"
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

const maxTrackedDrawables, maxTrackedBufferAge = 4, 4

// Renderer executes GPUScene + RDGPlan on Metal 3.0/3.2 using c0-only FFI.
type Renderer struct {
	dev                                                                                                                                                              *Device
	binds                                                                                                                                                            bindScratch
	isOffscreen, isIOSurface, wideGamut, needFullFrame, layerChanged, offscreenRendered, firstSent, hasCustomItems, motionActive, curSync                            bool
	mainOpened, waitCompute, waitRenderFence, scratchCleared                                                                                                         bool
	host                                                                                                                                                             driver.RenderHost
	metalLayer, fence, sharedEvent, mainRE, mainRPD, mainColorAtt, mainDepthAtt, mainColorTex, mainDepthTex, simpleRPD, simpleColorAtt, simpleColorTex, offscreenTex id
	depthTex, curCmd, curDrawable                                                                                                                                    id
	resSet                                                                                                                                                           *residencySet
	pixelFmt, mainColorLoad, mainDepthLoad, simpleLoad                                                                                                               uint64
	width, height, seenNext, curSlot, curLayerDepth, nextTexIdx, nextMetaIdx                                                                                         int
	backdropCount                                                                                                                                                    uint32
	scale                                                                                                                                                            float32
	lastCPUEncodeUS, lastGPUDurationUS                                                                                                                               float64
	seenDrawableIDs                                                                                                                                                  [maxTrackedDrawables]uint32
	seenDrawableSeq                                                                                                                                                  [maxTrackedDrawables]uint64
	texSurfIDFn                                                                                                                                                      func(id) uint32
	eventVal, frameSeq                                                                                                                                               atomic.Uint64
	store                                                                                                                                                            *stagedUploadStore
	atlasSync                                                                                                                                                        gpu.AtlasSync
	cpuCull                                                                                                                                                          scene.CPUDrawListBuilder
	drawList                                                                                                                                                         scene.CPUDrawList
	memColorTex, memColorAtt, boundMemTex                                                                                                                            [4]id
	offscreenIOSurf                                                                                                                                                  uintptr
	readbackBuf                                                                                                                                                      umaBuffer
	scratchTex                                                                                                                                                       transientTex
	blurTargets                                                                                                                                                      map[int32]*transientTex
	exportRTs                                                                                                                                                        map[uint16]*exportRT
	texSlotClear                                                                                                                                                     []uint16
	boundTexs                                                                                                                                                        [maxBoundTextures]id
	texMetasHost                                                                                                                                                     [64]texMetaGPU
	spansHost                                                                                                                                                        []spanDescGPU
	targetSlots                                                                                                                                                      [32]uint8
	slots                                                                                                                                                            [maxInFlight]frameSlot
	fetcher                                                                                                                                                          drawableFetcher
	lastPresentNS                                                                                                                                                    int64
	residency                                                                                                                                                        driver.ResidencyTier
}

func resolveDevice(dev *Device) (*Device, error) {
	if dev != nil {
		return dev, nil
	}
	return SharedDevice()
}
func NewHostRenderer(host driver.RenderHost) (*Renderer, error) { return NewRenderer(nil, host) }
func NewRenderer(dev *Device, host driver.RenderHost) (*Renderer, error) {
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	var err error
	if dev, err = resolveDevice(dev); err != nil {
		return nil, err
	}
	if host == nil || host.Native().MetalLayer == 0 {
		return nil, fmt.Errorf("metal: RenderHost or CAMetalLayer is nil")
	}
	w, h, scale := host.Size()
	scale = max(scale, 1)
	physW, physH, sync := max(int(math.Round(w*scale)), 1), max(int(math.Round(h*scale)), 1), uintptr(1)
	if os.Getenv("ETCH_UNCAPPED") == "1" {
		sync = 0
	}
	layer := id(host.Native().MetalLayer)
	for _, kv := range [7][2]uintptr{{uintptr(selSetDevice), uintptr(dev.mtlDev)}, {uintptr(selSetPixelFormat), uintptr(mtlPixelFormatBGRA8Unorm)}, {uintptr(selSetMaximumDrawableCount), 3}, {uintptr(selSetDisplaySyncEnabled), sync}, {uintptr(selSetFramebufferOnly), 0}, {uintptr(selSetAllowsNextDrawableTimeout), 1}, {uintptr(selSetPresentsWithTransaction), 1}} {
		msg1(layer, sel(kv[0]), kv[1])
	}
	setLayerDrawableSizeAtomic(layer, float64(physW), float64(physH))
	r := newRendererBase(dev, false, false, mtlPixelFormatBGRA8Unorm, physW, physH, float32(scale))
	r.host, r.metalLayer, r.layerChanged = host, layer, true
	return r, nil
}
func NewOffscreenRenderer(w, h int, scale float32) (*Renderer, error) {
	return newOffscreenMode(nil, w, h, scale, false)
}
func NewIOSurfaceOffscreenRenderer(dev *Device, w, h int, scale float32) (*Renderer, error) {
	return newOffscreenMode(dev, w, h, scale, true)
}
func newOffscreenMode(dev *Device, w, h int, scale float32, ioSurf bool) (*Renderer, error) {
	var err error
	if dev, err = resolveDevice(dev); err != nil {
		return nil, err
	}
	if scale <= 0 {
		scale = 1
	}
	r := newRendererBase(dev, true, ioSurf, mtlPixelFormatRGBA8Unorm, max(w, 1), max(h, 1), scale)
	if err = r.Resize(max(w, 1), max(h, 1), scale); err != nil {
		r.Destroy()
		return nil, err
	}
	return r, nil
}
func newRendererBase(dev *Device, offscreen, ioSurf bool, pf uint64, w, h int, scale float32) *Renderer {
	rs := newResidencySet(dev)
	store := newStagedUploadStoreWithMode(dev.mtlDev, useSharedMode(dev.mtlDev))
	store.resSet, store.queue = rs, dev.queue
	r := &Renderer{
		dev: dev, isOffscreen: offscreen, isIOSurface: ioSurf, pixelFmt: pf, width: w, height: h, scale: scale,
		needFullFrame: true, residency: driver.ResidencyActive, resSet: rs, fence: msg0(dev.mtlDev, selNewFence), sharedEvent: msg0(dev.mtlDev, selNewSharedEvent),
		store: store, blurTargets: make(map[int32]*transientTex, 4), exportRTs: make(map[uint16]*exportRT, 4),
	}
	store.beforeSharedOverwrite = r.waitAllInFlight
	for i := range r.slots {
		r.slots[i].initWriteCombined()
	}
	return r
}
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend: gpu.BackendMetal, UnifiedMemory: r.dev != nil && r.dev.hasUnifiedMemory, PartialDamage: true, MemorylessStencil: true,
		BackdropBlur: true, NativeCompositor: true, WideGamut: r.wideGamut, ExternalTexture: true, ExternalYCbCr: true, SubtreeExport: true,
		CustomShaders: true, HasResidencySet: r.dev != nil && r.dev.hasResidencySet, SupportsComputeROIBlur: true,
		MaxMemorylessDepth: gpu.DefaultMaxMemorylessDepth, IMRScratchBudgetBytes: gpu.DefaultIMRScratchBudgetBytes,
		MaxTextureSize: 16384, MaxInFlight: maxInFlight, HardwareMSAA: 1,
	}
}
func (r *Renderer) LastGPUDurationUS() float64 { return r.lastGPUDurationUS }
func (r *Renderer) LastCPUEncodeUS() float64   { return r.lastCPUEncodeUS }
func (r *Renderer) SetMotionActive(a bool) {
	if r != nil {
		r.motionActive = a
	}
}
func (r *Renderer) Ready(wake func()) bool {
	return r == nil || r.isOffscreen || r.metalLayer == 0 || r.residency != driver.ResidencyActive || r.layerChanged || r.fetcher.ready(r.metalLayer, wake)
}
func (r *Renderer) drawableSurfaceID(tex id) uint32 {
	if r.texSurfIDFn != nil {
		return r.texSurfIDFn(tex)
	}
	return textureIOSurfaceID(tex)
}
func (r *Renderer) recordDrawableSurface(surfID uint32, seq uint64) {
	if surfID == 0 {
		return
	}
	for i := range r.seenDrawableIDs {
		if r.seenDrawableIDs[i] == surfID {
			r.seenDrawableSeq[i] = seq
			return
		}
	}
	r.seenDrawableIDs[r.seenNext], r.seenDrawableSeq[r.seenNext], r.seenNext = surfID, seq, (r.seenNext+1)%maxTrackedDrawables
}
func (r *Renderer) BufferAge() uint32 {
	if r.needFullFrame {
		return 0
	}
	if r.isOffscreen {
		if r.offscreenRendered && r.offscreenTex != 0 {
			return 1
		}
		return 0
	}
	curSeq, tex := r.frameSeq.Load(), r.fetcher.peekTexture(r.metalLayer)
	if surfID := r.drawableSurfaceID(tex); tex != 0 && surfID != 0 {
		for i, id := range r.seenDrawableIDs {
			if id == surfID && r.seenDrawableSeq[i] != 0 && r.seenDrawableSeq[i] <= curSeq && curSeq-r.seenDrawableSeq[i]+1 <= maxTrackedBufferAge {
				return uint32(curSeq-r.seenDrawableSeq[i]) + 1
			}
		}
	}
	return 0
}
func (r *Renderer) Resize(width, height int, scale float32) error {
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	width, height = max(width, 1), max(height, 1)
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
	r.width, r.height, r.seenDrawableIDs, r.seenDrawableSeq, r.seenNext = width, height, [maxTrackedDrawables]uint32{}, [maxTrackedDrawables]uint64{}, 0
	r.needFullFrame, r.offscreenRendered = true, false
	r.clearPassDescriptorTextures(true)
	r.releaseSizeTargets()
	if !r.isOffscreen {
		if r.metalLayer != 0 {
			setLayerDrawableSizeAtomic(r.metalLayer, float64(width), float64(height))
			r.layerChanged = true
		}
		return nil
	}
	if r.isIOSurface {
		surf := CreateRGBAIOSurface(width, height)
		tex := createIOSurfaceTexture2D(r.dev.mtlDev, r.pixelFmt, width, height, surf, 0)
		if surf == 0 || tex == 0 {
			cfRelease(surf)
			return fmt.Errorf("metal: IOSurface offscreen %dx%d failed", width, height)
		}
		r.offscreenIOSurf, r.offscreenTex = surf, tex
	} else {
		r.offscreenTex = createPrivateTexture2D(r.dev.mtlDev, r.pixelFmt, width, height, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead)
	}
	r.resSet.add(r.offscreenTex)
	return nil
}
func (r *Renderer) releaseSizeTargets() {
	for _, p := range [6]*id{&r.depthTex, &r.offscreenTex, &r.memColorTex[0], &r.memColorTex[1], &r.memColorTex[2], &r.memColorTex[3]} {
		r.resSet.releaseTex(*p)
		*p = 0
	}
	cfRelease(r.offscreenIOSurf)
	r.offscreenIOSurf = 0
}
func (r *Renderer) SetResidency(tier gpu.ResidencyTier) {
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	r.residency = tier
	if tier != driver.ResidencyActive {
		if !r.isOffscreen {
			r.fetcher.discardAsync()
		}
		r.waitAllInFlight()
	}
	applyResidency(tier, r.frameSeq.Load(), r.store, &r.atlasSync)
}
func (r *Renderer) Destroy() {
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	if r.store != nil {
		r.store.endBlitIfOpen()
		r.store.activeCmd = 0
	}
	if !r.isOffscreen {
		r.fetcher.stop()
	}
	r.waitAllInFlight()
	r.clearPassDescriptorTextures(true)
	r.releaseSizeTargets()
	r.resSet.releaseTex(r.scratchTex.tex)
	r.scratchTex = transientTex{}
	for _, bt := range r.blurTargets {
		r.resSet.releaseTex(bt.tex)
	}
	for _, ert := range r.exportRTs {
		r.resSet.releaseTex(ert.tex)
		cfRelease(ert.iosurf)
	}
	clear(r.blurTargets)
	clear(r.exportRTs)
	for i := range r.slots {
		r.slots[i].destroy(r.resSet)
	}
	r.readbackBuf.destroy(r.resSet)
	r.store.destroy()
	r.resSet.destroy()
	for _, p := range [6]*id{&r.curDrawable, &r.curCmd, &r.fence, &r.sharedEvent, &r.mainRPD, &r.simpleRPD} {
		releaseObj(*p)
		*p = 0
	}
	r.curSync = false
}
func (r *Renderer) Present() error {
	if r.curCmd == 0 {
		return nil
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	cmd, drawable, sync := r.curCmd, r.curDrawable, r.curSync
	r.curCmd, r.curDrawable, r.curSync = 0, 0, false
	if r.isOffscreen {
		msg0(cmd, selCommit)
		msg0(cmd, selWaitUntilCompleted)
		r.recordGPUDuration(cmd)
		releaseObj(cmd)
		releaseObj(drawable)
	} else {
		if drawable != 0 && sync {
			r.layerChanged = false
			msg0(cmd, selCommit)
			msg0(cmd, selWaitUntilScheduled)
			msg0(drawable, selPresent)
		} else {
			if drawable != 0 {
				r.layerChanged = false
				msg1(cmd, selPresentDrawable, uintptr(drawable))
			}
			msg0(cmd, selCommit)
		}
		releaseObj(drawable)
		r.slots[r.curSlot].cmd, r.curSlot = cmd, (r.curSlot+1)%maxInFlight
		nowNS := time.Now().UnixNano()
		if !sync && r.metalLayer != 0 && (r.motionActive || (r.lastPresentNS != 0 && nowNS-r.lastPresentNS <= int64(250*time.Millisecond))) {
			r.fetcher.start(r.metalLayer)
		}
		r.lastPresentNS = nowNS
	}
	r.clearPassDescriptorTextures(false)
	if r.host != nil && !r.firstSent {
		r.firstSent = true
		r.host.FirstFrame()
	}
	return nil
}
func (r *Renderer) recordGPUDuration(cmd id) {
	if cmd != 0 {
		if t0, t1 := msgF64(cmd, selGPUStartTime), msgF64(cmd, selGPUEndTime); t1 > t0 {
			r.lastGPUDurationUS = (t1 - t0) * 1e6
		}
	}
}
func (r *Renderer) waitSlot(slotIdx int) {
	if c := r.slots[slotIdx].cmd; c != 0 {
		msg0(c, selWaitUntilCompleted)
		r.recordGPUDuration(c)
		releaseObj(c)
		r.slots[slotIdx].cmd = 0
	}
}
func (r *Renderer) waitAllInFlight() {
	for i := range maxInFlight {
		r.waitSlot(i)
	}
}
func makeExtDesc(tex id, iosurf uintptr, w, h int, f gpu.TextureFormat, evt id, syncVal uint64) (gpu.ExternalTextureDesc, bool) {
	if tex == 0 || w <= 0 || h <= 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	kind, handle := gpu.ExternalHandleMTLTexture, uintptr(tex)
	if iosurf != 0 {
		kind, handle = gpu.ExternalHandleIOSurface, iosurf
	}
	return gpu.ExternalTextureDesc{Kind: kind, Width: w, Height: h, Format: f, Premultiplied: true, BackendHint: gpu.BackendMetal, Handle: handle, SyncFence: uintptr(evt), SyncValue: syncVal}, true
}
func (r *Renderer) ExportOffscreenTexture() (gpu.ExternalTextureDesc, bool) {
	if r == nil || !r.isOffscreen {
		return gpu.ExternalTextureDesc{}, false
	}
	f := gpu.TexFormatRGBA8Premul
	if r.pixelFmt == mtlPixelFormatBGRA8Unorm {
		f = gpu.TexFormatBGRA8Premul
	}
	return makeExtDesc(r.offscreenTex, r.offscreenIOSurf, r.width, r.height, f, 0, 0)
}
func (r *Renderer) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if r == nil || exportID == 0 || r.exportRTs[exportID] == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	rt := r.exportRTs[exportID]
	return makeExtDesc(rt.tex, rt.iosurf, rt.w, rt.h, gpu.TexFormatBGRA8Premul, r.sharedEvent, rt.signalVal)
}
func (r *Renderer) ReadbackExportPass(exportID uint16, dst []byte) (int, int, int, bool) {
	if r == nil || exportID == 0 || r.exportRTs[exportID] == nil || r.exportRTs[exportID].tex == 0 {
		return 0, 0, 0, false
	}
	rt := r.exportRTs[exportID]
	return r.readbackTexture(rt.tex, rt.w, rt.h, true, dst)
}
func (r *Renderer) Readback(dst []byte) (int, int, int, bool) {
	if !r.isOffscreen || r.offscreenTex == 0 {
		return 0, 0, 0, false
	}
	return r.readbackTexture(r.offscreenTex, r.width, r.height, r.pixelFmt == mtlPixelFormatBGRA8Unorm, dst)
}
func (r *Renderer) readbackTexture(tex id, w, h int, swapRB bool, dst []byte) (int, int, int, bool) {
	stride, need := w*4, w*4*h
	if w <= 0 || h <= 0 || len(dst) < need {
		return stride, w, h, false
	}
	if r.curCmd != 0 {
		_ = r.Present()
	} else {
		r.waitAllInFlight()
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	r.readbackBuf.ensure(r.dev.mtlDev, r.resSet, uint64(need))
	cmd := msg0(r.dev.queue, selCommandBuffer)
	blit := msg0(cmd, selBlitCommandEncoder)
	blitCopyTextureToBuffer(blit, tex, 0, 0, mtlOrigin{}, mtlSize{uint64(w), uint64(h), 1}, r.readbackBuf.buf, 0, uint64(stride), uint64(need))
	msg0(blit, selEndEncoding)
	msg0(cmd, selCommit)
	msg0(cmd, selWaitUntilCompleted)
	copy(dst[:need], unsafe.Slice((*byte)(r.readbackBuf.ptr), need))
	if swapRB {
		for i := 0; i+3 < need; i += 4 {
			dst[i], dst[i+2] = dst[i+2], dst[i]
		}
	}
	return stride, w, h, true
}
func (r *Renderer) clearPassDescriptorTextures(all bool) {
	for i, a := range [7]id{r.mainColorAtt, r.simpleColorAtt, r.mainDepthAtt, r.memColorAtt[0], r.memColorAtt[1], r.memColorAtt[2], r.memColorAtt[3]} {
		if i >= 2 && !all {
			break
		}
		if a != 0 {
			msg1(a, selSetTexture, 0)
		}
	}
	r.mainColorTex, r.simpleColorTex, r.mainColorLoad, r.simpleLoad = 0, 0, 0, 0
	if all {
		r.boundMemTex, r.mainDepthTex, r.mainDepthLoad = [4]id{}, 0, 0
	}
}
func setPassAtt(att id, curTex *id, wantTex id, curLoad *uint64, wantLoad uint64) {
	if *curTex != wantTex {
		msg1(att, selSetTexture, uintptr(wantTex))
		*curTex = wantTex
	}
	if *curLoad != wantLoad {
		msg1(att, selSetLoadAction, uintptr(wantLoad))
		*curLoad = wantLoad
	}
}
func (r *Renderer) beginMainRenderPass(cmd, targetTex id, w, h int, cLoad uint64, cc [4]float32, dLoad uint64, tbdr bool) id {
	if r.mainRPD == 0 {
		r.mainRPD = msg0(msg0(id(clsMTLRenderPassDescriptor), selAlloc), selInit)
		ca := msg0(r.mainRPD, selColorAttachments)
		r.mainColorAtt, r.mainDepthAtt = msg1(ca, selObjectAtIndexedSubscript, 0), msg0(r.mainRPD, selDepthAttachment)
		msg1(r.mainColorAtt, selSetStoreAction, uintptr(mtlStoreActionStore))
		msg1(r.mainDepthAtt, selSetStoreAction, uintptr(mtlStoreActionDontCare))
		for i := range 4 {
			r.memColorAtt[i] = msg1(ca, selObjectAtIndexedSubscript, uintptr(i+1))
			msg1(r.memColorAtt[i], selSetLoadAction, uintptr(mtlLoadActionDontCare))
			msg1(r.memColorAtt[i], selSetStoreAction, uintptr(mtlStoreActionDontCare))
		}
	}
	if r.depthTex == 0 {
		r.depthTex = createMemorylessTexture2D(r.dev.mtlDev, mtlPixelFormatDepth32Float, w, h)
	}
	setPassAtt(r.mainColorAtt, &r.mainColorTex, targetTex, &r.mainColorLoad, cLoad)
	if cLoad == mtlLoadActionClear {
		setClearColor(r.mainColorAtt, float64(cc[0]), float64(cc[1]), float64(cc[2]), float64(cc[3]))
	}
	setPassAtt(r.mainDepthAtt, &r.mainDepthTex, r.depthTex, &r.mainDepthLoad, dLoad)
	if dLoad == mtlLoadActionClear {
		setClearDepth(r.mainDepthAtt, 1.0)
	}
	for i := range 4 {
		var want id
		if tbdr {
			if r.memColorTex[i] == 0 {
				r.memColorTex[i] = createMemorylessTexture2D(r.dev.mtlDev, r.pixelFmt, w, h)
			}
			want = r.memColorTex[i]
		}
		if r.boundMemTex[i] != want {
			msg1(r.memColorAtt[i], selSetTexture, uintptr(want))
			r.boundMemTex[i] = want
		}
	}
	re := msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(r.mainRPD))
	setViewport(re, mtlViewport{Width: float64(w), Height: float64(h), ZFar: 1.0})
	return re
}
func (r *Renderer) beginSimplePass(cmd, tex id, w, h int, loadAct uint64) id {
	if r.simpleRPD == 0 {
		r.simpleRPD = msg0(msg0(id(clsMTLRenderPassDescriptor), selAlloc), selInit)
		r.simpleColorAtt = msg1(msg0(r.simpleRPD, selColorAttachments), selObjectAtIndexedSubscript, 0)
		msg1(r.simpleColorAtt, selSetStoreAction, uintptr(mtlStoreActionStore))
		setClearColor(r.simpleColorAtt, 0, 0, 0, 0)
	}
	setPassAtt(r.simpleColorAtt, &r.simpleColorTex, tex, &r.simpleLoad, loadAct)
	re := msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(r.simpleRPD))
	setViewport(re, mtlViewport{Width: float64(w), Height: float64(h), ZFar: 1.0})
	return re
}
