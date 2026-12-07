package host

import (
	"image"
	"math"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

// LastPixels reads back the current composited RGBA8 framebuffer when supported by the renderer.
func (h *Host) LastPixels() (pix []byte, stride, width, height int, ok bool) {
	done := make(chan struct{})
	h.postMain(func() {
		defer close(done)
		pix, stride, width, height, ok = h.readPixelsOnMain()
	})
	<-done
	return pix, stride, width, height, ok
}

func (h *Host) readPixelsOnMain() (pix []byte, stride, width, height int, ok bool) {
	if rr, isRR := h.renderer.(gpu.ReadbackRenderer); isRR {
		dw, dh, ds := h.currentSurfaceSize()
		w := max(int(math.Round(dw*ds)), 1)
		hdrStride := w * 4
		hh := max(int(math.Round(dh*ds)), 1)
		buf := make([]byte, hdrStride*hh)
		stride, width, height, ok = rr.Readback(buf)
		if !ok && stride > 0 && height > 0 && stride*height > len(buf) {
			buf = make([]byte, stride*height)
			stride, width, height, ok = rr.Readback(buf)
		}
		if ok {
			pix = buf
		}
	}
	return pix, stride, width, height, ok
}

const maxPooledStageBytes = 2 * 1024 * 1024

func (h *Host) acquireStageBuf(n int) *[]byte {
	if bp, ok := h.stagePool.Get().(*[]byte); ok && bp != nil {
		b := *bp
		if cap(b) >= n {
			*bp = b[:n]
			return bp
		}
	}
	b := make([]byte, n)
	return &b
}

func (h *Host) releaseStageBuf(bp *[]byte) {
	if bp == nil || cap(*bp) > maxPooledStageBytes {
		return
	}
	*bp = (*bp)[:0]
	h.stagePool.Put(bp)
}

func (h *Host) handleFrameReady(sess *clientSession, payload []byte) {
	ready, decErr := proto.DecodeFrameReady(payload)
	if decErr != nil {
		return
	}
	var stagedBuf *[]byte
	var badSHM bool
	if ready.Slot < 0 {
		if len(ready.Payload) == 0 {
			return
		}
		stagedBuf = h.acquireStageBuf(len(ready.Payload))
		copy(*stagedBuf, ready.Payload)
	} else {
		h.shmMu.RLock()
		shm := h.shm
		if shm != nil && ready.Slot < 2 && int(ready.ByteLen) <= shm.SlotSize() {
			stagedBuf = h.acquireStageBuf(int(ready.ByteLen))
			copy(*stagedBuf, shm.SlotBytes(int(ready.Slot))[:ready.ByteLen])
		} else {
			badSHM = true
		}
		h.shmMu.RUnlock()
	}

	inFlight := h.pendingFrames.Add(1)
	earlyAck := !badSHM && !ready.Full && !h.needReset.Load() && h.hasAppFrame.Load() && inFlight == 1
	if earlyAck {
		_ = sess.writeFrameAck(proto.FrameAck{
			WinID:     ready.WinID,
			FrameSeq:  ready.FrameSeq,
			BufferAge: h.lastBufferAge.Load(),
			PresentNS: h.lastPresentNS.Load(),
		})
	}

	enqT := driver.MonotonicNow()
	h.postMain(func() {
		defer h.pendingFrames.Add(-1)
		defer h.releaseStageBuf(stagedBuf)
		if h.getActiveSession() != sess || h.win == nil || h.renderer == nil {
			return
		}
		queueWaitNS := max((driver.MonotonicNow() - enqT).Nanoseconds(), 0)
		wasReset := h.needReset.Load() || ready.Full
		hotDiff := false
		if !wasReset && h.pendingDiffUntilNS.Load() != 0 {
			hotDiff = h.isHotPatchDiffPending(h.nowFn().UnixNano())
		}
		wantDiff := (wasReset || hotDiff) && h.overlay.DiffEnabled() && h.hasAppFrame.Load()
		var prevSnap []primSig
		if wantDiff {
			prevSnap = snapshotFramePrimitives(&h.appPlan, h.appRes)
		}
		if wasReset {
			h.needReset.Store(false)
			h.pendingDiffUntilNS.Store(0)
			h.lastBufferAge.Store(0)
			h.resetAppStateForNewClient()
		}

		unrenderedPrev := h.appPlanFresh
		var err error
		decT := driver.MonotonicNow()
		if badSHM || stagedBuf == nil {
			err = proto.ErrBadPayload
		} else {
			_, err = h.reader.DecodeFrame(*stagedBuf, &h.appPlan, h.appRes)
		}
		decodeNS := max((driver.MonotonicNow() - decT).Nanoseconds(), 0)
		if err != nil {
			if !earlyAck {
				_ = sess.writeFrameAck(proto.FrameAck{
					WinID:     ready.WinID,
					FrameSeq:  ready.FrameSeq,
					PresentNS: h.lastPresentNS.Load(),
				})
			}
			return
		}

		if wantDiff && len(prevSnap) > 0 {
			curSnap := snapshotFramePrimitives(&h.appPlan, h.appRes)
			rects := diffFrameSnapshots(prevSnap, curSnap, planDIPViewport(&h.appPlan))
			if wasReset || len(rects) > 0 {
				h.pendingDiffUntilNS.Store(0)
				h.overlay.SetDiffRects(rects)
			}
		}
		if wasReset || unrenderedPrev {
			// Newly restarted app frames or overwritten unrendered delta frames require
			// full GPU sync so previously deferred SlabDirty/ParamDirty/IndirectDirty spans are never lost.
			markFullSyncPlan(&h.appPlan)
			if unrenderedPrev && !wasReset {
				h.unrenderedOverwrites.Add(1)
				h.slabSyncRecoveries.Add(1)
			}
		}
		h.appPlanFresh = true
		h.hasAppFrame.Store(true)
		seq := h.hostFrameSeq.Add(1)
		if h.bridge != nil && h.bridge.srv != nil {
			h.bridge.srv.NotifyHostFrame()
			if h.bridge.srv.HasActiveRules() && !h.bridge.hasUpstream() {
				h.bridge.srv.NotifyFrame(probe.FrameRecord{
					Seq:         seq,
					Frame:       seq,
					Draws:       uint32(len(h.appPlan.Batches)),
					Instances:   uint32(len(h.appPlan.Primitives)),
					DamageRects: uint32(len(h.appPlan.DamageRects)),
					FullDamage:  h.appPlan.FullDamage,
				})
			}
		}
		reloadSynced := h.hasPendingReload.Swap(false)
		if reloadSynced || h.overlay.Mode() == OverlayError {
			h.overlay.SetSynced(time.Duration(h.pendingSyncDur.Swap(0)))
		}
		if wasReset && h.bridge != nil {
			h.bridge.resetUpstreamConn()
		}
		if wasReset && h.mount != nil && h.mount.isOpen() {
			h.mount.scheduleRefresh(devtools.RefreshMaskAll)
		} else if reloadSynced && h.mount != nil && h.mount.isOpen() {
			h.mount.scheduleRefresh(devtools.RefreshMaskTab | devtools.RefreshMaskTree)
		}
		if h.xray != nil && h.xray.armed.Load() {
			h.xray.maybeCaptureOnMain(&h.appPlan, h.nowFn().UnixNano())
		}
		age := int32(h.renderer.BufferAge())
		h.lastBufferAge.Store(age)
		if !earlyAck {
			_ = sess.writeFrameAck(proto.FrameAck{
				WinID:     ready.WinID,
				FrameSeq:  ready.FrameSeq,
				BufferAge: age,
				PresentNS: h.lastPresentNS.Load(),
			})
		}
		frameID := ready.FrameSeq
		if frameID == 0 {
			frameID = seq
		}
		ht := h.renderCompositeOnMainWithTiming(ctl.HostFrameTiming{
			FrameSeq:        frameID,
			HostQueueWaitNS: queueWaitNS,
			HostDecodeNS:    decodeNS,
		})
		dtT := driver.MonotonicNow()
		dtTriggered := h.maybeStreamPerfOnMain(h.nowFn().UnixNano())
		if dtTriggered {
			ht.HostDevToolsNS = max((driver.MonotonicNow() - dtT).Nanoseconds(), 0)
			ht.DevToolsContended = true
		}
		h.recordHostTiming(ht)
	})
}

func (h *Host) requestOverlayFrame(urgency driver.FrameUrgency) {
	h.postMain(func() {
		if h.surf != nil {
			h.surf.RequestFrame(urgency)
		}
	})
}

func (h *Host) liveAppLayers() []scene.LayerGPU {
	if h == nil || !h.hasAppFrame.Load() {
		return nil
	}
	return h.appPlan.Layers
}

func (h *Host) renderCompositeOnMain() {
	_ = h.renderCompositeOnMainWithTiming(ctl.HostFrameTiming{})
}

func (h *Host) renderCompositeOnMainWithTiming(ht ctl.HostFrameTiming) ctl.HostFrameTiming {
	if h.renderer == nil || h.surf == nil {
		return ht
	}
	if h.surf.Occluded() && h.firstSent {
		h.needPresentOnShow = true
		return ht
	}
	if fw, ok := h.renderer.(gpu.FrameWaiter); ok && h.firstSent {
		if !fw.Ready(h.wakeDrawableOnMain) {
			h.drawableDeferrals.Add(1)
			h.needPresentOnShow = true
			return ht
		}
	}
	p0 := driver.MonotonicNow()
	dw, dh, ds := h.currentSurfaceSize()
	vp := image.Rect(0, 0, max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1))
	scale := float32(ds)

	layers := h.liveAppLayers()
	if h.pickerRepickPending && h.isPickerActive() && h.mount != nil {
		h.pickerRepickPending = false
		if st := h.mount.getStore(); st != nil {
			id, _ := localPickNodeAt(st, layers, float32(dw), float32(dh), h.pickerLastX, h.pickerLastY)
			if st.HoveredNodeID.Peek() != id {
				st.HoverNode(id)
			}
		}
	}
	h.overlay.SetAppLayers(layers)

	ovRes, prevRectPx, active, animateMore := h.overlay.BuildPlan(&h.overlayPlan, vp, scale, h.nowFn())

	var basePlan *scene.FramePlan
	if h.hasAppFrame.Load() {
		basePlan = &h.appPlan
	} else {
		buildStandbyBackdropPlan(&h.backdropPlan, vp, scale)
		basePlan = &h.backdropPlan
	}

	if !basePlan.Viewport.Empty() && (basePlan.Viewport.Dx() != vp.Dx() || basePlan.Viewport.Dy() != vp.Dy()) {
		_ = h.renderer.Resize(basePlan.Viewport.Dx(), basePlan.Viewport.Dy(), scale)
	}

	var err error
	var appStats gpu.FrameStats
	if basePlan == &h.appPlan {
		if h.xray != nil && h.xray.armed.Load() {
			h.xray.maybeCaptureOnMain(&h.appPlan, h.nowFn().UnixNano())
		}
		savedFull := h.appPlan.FullDamage
		savedRects := h.appPlan.DamageRects
		savedUnion := h.appPlan.DamageUnion

		repair := prevRectPx.Intersect(vp)
		for _, prev := range h.prevOverlayRects {
			repair = unionNonEmpty(repair, prev.Intersect(vp))
		}
		var curOverlayPx image.Rectangle
		if active {
			curOverlayPx = h.overlayPlan.DamageUnion.Intersect(vp)
		}
		h.prevOverlayRects[h.prevOverlayIdx] = curOverlayPx
		h.prevOverlayIdx = (h.prevOverlayIdx + 1) % len(h.prevOverlayRects)
		if repair.Empty() && !h.appPlanFresh && active {
			repair = curOverlayPx
		}
		if !repair.Empty() && !h.appPlan.FullDamage {
			patched := h.damageScratch[:0]
			if h.appPlanFresh {
				for _, r := range h.appPlan.DamageRects {
					if c := r.Intersect(vp); !c.Empty() {
						patched = append(patched, c)
						if len(patched) >= len(h.damageScratch)-1 {
							break
						}
					}
				}
			}
			patched = append(patched, repair)
			h.appPlan.DamageRects = patched
			h.appPlan.DamageUnion = unionNonEmpty(h.appPlan.DamageUnion, repair)
		}

		maxPrim := int(h.scrubMaxPrim.Load())
		maxBatch := int(h.scrubMaxBatch.Load())
		appT := driver.MonotonicNow()
		if maxPrim < 0 && maxBatch < 0 {
			h.scrubFrozenID = 0
			appStats, err = h.renderer.Render(&h.appPlan, h.appRes)
		} else {
			srcPlan := &h.appPlan
			if capID := h.scrubCaptureID.Load(); capID != 0 && h.xray != nil {
				if h.scrubFrozenID != capID {
					if h.xray.snapshotPlanByID(capID, &h.scrubFrozenPlan) {
						h.scrubFrozenID = capID
					} else {
						h.scrubFrozenID = 0
					}
				}
				if h.scrubFrozenID == capID {
					srcPlan = &h.scrubFrozenPlan
				}
			} else {
				h.scrubFrozenID = 0
			}
			scrubbed := clampDrawOrderPlan(&h.scrubPlan, srcPlan, &h.scrubBatchScratch, &h.scrubBoundScratch, &h.scrubOpScratch, maxPrim, maxBatch)
			if !vp.Empty() {
				scrubbed.FullDamage = true
				scrubbed.DamageRects = append(h.damageScratch[:0], vp)
				scrubbed.DamageUnion = vp
			}
			appStats, err = h.renderer.Render(scrubbed, h.appRes)
		}
		ht.HostRenderAppNS = max((driver.MonotonicNow() - appT).Nanoseconds(), 0)
		ht.HostDraws = appStats.Draws
		ht.HostInstances = appStats.Instances

		h.appPlan.FullDamage = savedFull
		h.appPlan.DamageRects = savedRects
		h.appPlan.DamageUnion = savedUnion
		if err != nil {
			h.renderErrors.Add(1)
			h.needPresentOnShow = true
		} else if h.appPlanFresh {
			clearAppPlanDirtyFlags(&h.appPlan)
			h.appPlanFresh = false
		}
	} else {
		appT := driver.MonotonicNow()
		appStats, err = h.renderer.Render(basePlan, gpu.Resources{})
		ht.HostRenderAppNS = max((driver.MonotonicNow() - appT).Nanoseconds(), 0)
		ht.HostDraws = appStats.Draws
		ht.HostInstances = appStats.Instances
	}

	if err == nil && active {
		if ovR, ok := h.renderer.(gpu.OverlayRenderer); ok {
			ovT := driver.MonotonicNow()
			_, _ = ovR.RenderOverlay(&h.overlayPlan, ovRes)
			ht.HostRenderOverlayNS = max((driver.MonotonicNow() - ovT).Nanoseconds(), 0)
		}
	}
	if err == nil {
		presT := driver.MonotonicNow()
		_ = h.renderer.Present()
		ht.HostPresentNS = max((driver.MonotonicNow() - presT).Nanoseconds(), 0)
		h.needPresentOnShow = false
		if !h.firstSent {
			h.firstSent = true
			h.surf.FirstFrame()
		}
	}
	h.lastPresentNS.Store((driver.MonotonicNow() - p0).Nanoseconds())
	if animateMore {
		h.surf.RequestFrame(driver.FramePaced)
	}
	return ht
}

func (h *Host) recordHostTiming(t ctl.HostFrameTiming) {
	if h == nil || t.FrameSeq == 0 {
		return
	}
	h.hostTimingMu.Lock()
	h.hostTimingRing[h.hostTimingHead] = t
	h.hostTimingHead = (h.hostTimingHead + 1) & (len(h.hostTimingRing) - 1)
	if h.hostTimingCount < len(h.hostTimingRing) {
		h.hostTimingCount++
	}
	h.hostTimingMu.Unlock()
}

func (h *Host) lookupHostTiming(frameSeq uint64) (ctl.HostFrameTiming, bool) {
	if h == nil || frameSeq == 0 {
		return ctl.HostFrameTiming{}, false
	}
	h.hostTimingMu.RLock()
	defer h.hostTimingMu.RUnlock()
	start := (h.hostTimingHead - h.hostTimingCount) & (len(h.hostTimingRing) - 1)
	for i := h.hostTimingCount - 1; i >= 0; i-- {
		t := h.hostTimingRing[(start+i)&(len(h.hostTimingRing)-1)]
		if t.FrameSeq == frameSeq {
			return t, true
		}
	}
	return ctl.HostFrameTiming{}, false
}

func (h *Host) recentHostTimings(limit int) []ctl.HostFrameTiming {
	if h == nil {
		return nil
	}
	h.hostTimingMu.RLock()
	defer h.hostTimingMu.RUnlock()
	if h.hostTimingCount == 0 {
		return nil
	}
	n := h.hostTimingCount
	if limit > 0 && n > limit {
		n = limit
	}
	out := make([]ctl.HostFrameTiming, 0, n)
	start := (h.hostTimingHead - n) & (len(h.hostTimingRing) - 1)
	for i := range n {
		out = append(out, h.hostTimingRing[(start+i)&(len(h.hostTimingRing)-1)])
	}
	return out
}

func markFullSyncPlan(p *scene.FramePlan) {
	if p == nil {
		return
	}
	p.FullDamage = true
	p.BufferAge = 0
	p.SlabReallocated = true
	p.LayersDirty = true
	p.LayerDirty = nil
	p.ClipsDirty = true
	p.StopsDirty = true
	p.CurvesDirty = true
	p.Transforms3DDirty = true
	p.IndirectDirty = true
	if len(p.Params) > 0 {
		p.ParamDirty = append(p.ParamDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(p.Params))})
	}
	if len(p.Brushes) > 0 {
		p.BrushDirty = append(p.BrushDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(p.Brushes))})
	}
	if !p.Viewport.Empty() {
		p.DamageRects = append(p.DamageRects[:0], p.Viewport)
		p.DamageUnion = p.Viewport
	}
}

func clearAppPlanDirtyFlags(p *scene.FramePlan) {
	p.FullDamage = false
	p.BufferAge = 1
	p.LayersDirty = false
	p.LayerDirty = nil
	p.SlabReallocated = false
	p.SlabDirty = nil
	p.ParamDirty = nil
	p.BrushDirty = nil
	p.ClipsDirty = false
	p.StopsDirty = false
	p.CurvesDirty = false
	p.Transforms3DDirty = false
	p.IndirectDirty = false
}

func (h *Host) currentSurfaceSize() (w, ht, s float64) {
	if h.surf != nil {
		w, ht, s = h.surf.Size()
	}
	if w <= 0 {
		w = defaultWidth
	}
	if ht <= 0 {
		ht = defaultHeight
	}
	if s <= 0 {
		s = 1
	}
	return w, ht, s
}

func (h *Host) detectRefreshRate() float64 {
	if h != nil && h.surf != nil {
		if hz := h.surf.RefreshRate(); hz > 0 {
			return hz
		}
	}
	return 60
}

func (h *Host) captureMetricsOnMain() proto.WindowMetrics {
	if h.win == nil || h.surf == nil {
		return proto.WindowMetrics{Scale: 1, SurfWidth: defaultWidth, SurfHeight: defaultHeight, RefreshRate: 60}
	}
	sw, sh, sc := h.surf.Size()
	hz := h.detectRefreshRate()
	h.cacheMu.Lock()
	h.helloMeta.RefreshRate = hz
	h.cacheMu.Unlock()
	return proto.WindowMetrics{
		Bounds:        h.win.Bounds(),
		ContentBounds: h.win.ContentBounds(),
		TitleBar:      h.win.TitleBar(),
		CornerRadius:  h.win.CornerRadius(),
		SurfWidth:     sw,
		SurfHeight:    sh,
		Scale:         sc,
		RefreshRate:   hz,
		Caps:          h.surf.Caps(),
		Visible:       h.win.IsVisible(),
		Focused:       h.win.IsFocused(),
		Minimized:     h.win.IsMinimized(),
		Maximized:     h.win.IsMaximized(),
		FullScreen:    h.win.IsFullScreen(),
		Occluded:      h.surf.Occluded(),
		WideGamut:     h.surf.WideGamut(),
		ShowsMaterial: h.surf.ShowsMaterial(),
	}
}

func (h *Host) maybeStreamPerfOnMain(nowNS int64) bool {
	if h == nil || h.mount == nil || !h.mount.isOpen() {
		return false
	}
	st := h.mount.getStore()
	if st == nil || st.ActiveTab.Peek() != devtools.TabPerf {
		return false
	}
	if st.PerfLive != nil && !st.PerfLive.Peek() {
		return false
	}
	if st.PerfRecording != nil && !st.PerfRecording.Peek() {
		return false
	}
	const minPerfStreamIntervalNS = int64(100 * time.Millisecond)
	prev := h.lastPerfStreamNS.Load()
	if prev != 0 && nowNS-prev < minPerfStreamIntervalNS {
		return false
	}
	h.lastPerfStreamNS.Store(nowNS)
	h.mount.scheduleRefresh(devtools.RefreshMaskPerf)
	return true
}

func (h *Host) wakePendingOnMain() {
	if h == nil || h.windowLost.Load() {
		return
	}
	if h.surf != nil && !h.surf.Occluded() {
		if sess := h.getActiveSession(); sess != nil && h.clientRequestedFrame.Swap(false) {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true},
			})
		}
		h.surf.RequestFrame(driver.FrameImmediate)
	}
	if h.mount != nil {
		h.mount.wakeDevSurfaceOnMain()
	}
}

func (w hostWinHandler) Resized() {
	if !w.active() {
		return
	}
	if w.h.renderer != nil {
		dw, dh, ds := w.h.currentSurfaceSize()
		_ = w.h.renderer.Resize(max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1), float32(ds))
	}
	if w.h.mount != nil {
		w.h.mount.OnParentMovedOrResized()
	}
	w.h.sendWindowEvent(proto.WinEvResized)
	if w.h.overlay.IsActive(w.h.nowFn()) || w.h.overlay.hasPrevRect() {
		w.h.renderCompositeOnMain()
	}
}
