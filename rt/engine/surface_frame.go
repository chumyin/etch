package engine

import (
	"errors"
	"image"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/rt/probe"
)

// StepFrame executes one frame render directly against the Surface's driver.
func (s *Surface) StepFrame(ev geom.SurfaceEvent) {
	if s == nil {
		return
	}
	ev.Kind = geom.SurfaceFrame
	s.renderFrame(ev)
}

func (s *Surface) renderFrame(ev platform.SurfaceEvent) platform.EventOutcome {
	if s.detached.Load() || s.driver == nil {
		return platform.OutcomeHandled
	}
	s.inRenderFrame.Store(true)
	s.drawableWaitPosted.Store(false)
	s.frameRequested.Store(false)
	if ev.Paced && s.visible && (s.hasDirty() || (s.motion != nil && s.motion.ActiveCount() > 0) || s.cb.OnAnimate != nil) {
		if !s.driver.Ready(s.wakeDrawableFn) {
			s.inRenderFrame.Store(false)
			return platform.OutcomeDeferred
		}
	}
	wallNow := s.nowFn()
	animNow := s.pacer.FrameSampleTime(ev, wallNow)
	s.pacer.BeginFrame(wallNow, ev.RefreshPeriod)

	wake := probe.WakeReason(s.wakeReason.Swap(uint32(probe.WakeNone)))
	pm := s.probeMask()
	const frameMask = probe.MaskFrame | probe.MaskPhases | probe.MaskJank | probe.MaskAttribution | probe.MaskGPU | probe.MaskMemory
	wantFrame := pm&frameMask != 0
	wantPhases := pm&probe.MaskPhases != 0
	wantGPU := pm&probe.MaskGPU != 0
	wantMem := pm&probe.MaskMemory != 0

	var t0 time.Duration
	var rec probe.FrameRecord
	if wantFrame {
		s.frameSeq++
		t0 = platform.MonotonicNow()
		rec.Frame = s.frameSeq
		rec.Timestamp = animNow
		rec.Wake = wake
		if ev.RefreshPeriod > 0 {
			rec.FrameBudget = ev.RefreshPeriod
		} else {
			rec.FrameBudget = s.env.RefreshPeriod
		}
		if wantPhases {
			rec.Phases[probe.PhaseInput] = s.pendingInputNS
		}
		s.pendingInputNS = 0
		s.frameRebuiltScopes = 0
	} else if s.pendingInputNS != 0 {
		s.pendingInputNS = 0
	}

	dirty := s.drainDirty()
	motActiveCnt, motChanged, cbMotionActive, detached := s.runAnimatePhase(animNow, &dirty, wantPhases, &rec)
	if detached {
		s.inRenderFrame.Store(false)
		return platform.OutcomeHandled
	}

	dirty |= s.drainDirty()
	if s.rt != nil && s.rt.AtlasPool != nil {
		if epoch := s.rt.AtlasPool.RepackEpoch(); epoch != s.lastRepackEpoch {
			s.lastRepackEpoch = epoch
			dirty |= content.DirtyPaint
		}
	}

	beganPool := false
	if (dirty != 0 || cbMotionActive || motChanged) && s.rt != nil && s.rt.AtlasPool != nil {
		s.rt.AtlasPool.BeginFrame()
		beganPool = true
	}
	if s.rt != nil && s.rt.Images != nil {
		s.rt.Images.AdvanceFrame()
	}

	var dirtyScopesBefore uint32
	if wantFrame && s.bindings != nil {
		dirtyScopesBefore = s.bindings.Scopes.Count()
	}

	if s.runBuildLayoutPhase(&dirty, wantPhases, &rec) {
		s.finishAtlasPoolOnDetach(beganPool)
		s.inRenderFrame.Store(false)
		return platform.OutcomeHandled
	}

	if wantFrame {
		rec.RebuiltScopes = s.frameRebuiltScopes
		if rec.RebuiltScopes == 0 && s.bindings != nil {
			dirtyScopesAfter := s.bindings.Scopes.Count()
			if dirtyScopesBefore > dirtyScopesAfter {
				rec.RebuiltScopes = dirtyScopesBefore - dirtyScopesAfter
			}
		}
	}

	if s.runCommitAndFlush(&dirty, cbMotionActive, motChanged, animNow, wantPhases, &rec) {
		s.finishAtlasPoolOnDetach(beganPool)
		s.inRenderFrame.Store(false)
		return platform.OutcomeHandled
	}

	motionActive := cbMotionActive || (s.motion != nil && (motActiveCnt > 0 || s.motion.ActiveCount() > 0 || s.motion.PendingSettleCount() > 0))
	s.pacer.SetMotionActive(motionActive)

	s.overlay.syncBeforeFrame(s, dirty, motionActive)

	if s.visible {
		clearedLow := false
		if s.residency.Tier() == platform.ResidencyLowMemory {
			_, _, clearedLow = s.residency.SetLowMemory(false, wallNow)
		}
		if tier, _, changed := s.residency.MarkActive(wallNow); changed || clearedLow {
			s.applyResidency(tier, true)
		}
	}

	isColdResume := s.coldResumeNext
	stats, err := s.driver.FrameWithTiming(s.viewport, s.scale, wantPhases)
	if err == nil {
		s.coldResumeNext = false
		s.overlay.recordDamage(s, dirty, motionActive)
	}
	s.finishAtlasPoolFrame(beganPool)

	if wantPhases {
		rec.Phases[probe.PhaseCompile] = time.Duration(max(stats.CompileNS, 0))
		rec.Phases[probe.PhaseGPUEncode] = time.Duration(max(stats.EncodeNS, 0))
		rec.Phases[probe.PhaseGPUPresent] = time.Duration(max(stats.PresentNS, 0))
	}

	if err == nil && s.syncCompositorLayers() {
		s.inRenderFrame.Store(false)
		return platform.OutcomeHandled
	}

	if err != nil {
		s.restoreDirty(dirty)
		if errors.Is(err, gpu.ErrFrameSkipped) {
			rec.Skipped = true
		}
	} else if s.notifyReadyIfFirst() {
		s.inRenderFrame.Store(false)
		return platform.OutcomeHandled
	}

	if s.AccessibilityOn() && s.cb.OnAccess != nil &&
		dirty&(content.DirtyTree|content.DirtyLayout|content.DirtyAccess) != 0 {
		var tAccess time.Duration
		if wantPhases {
			tAccess = platform.MonotonicNow()
		}
		s.cb.OnAccess(s)
		if s.detached.Load() {
			s.inRenderFrame.Store(false)
			return platform.OutcomeHandled
		}
		if wantPhases {
			rec.Phases[probe.PhaseAccess] = max(platform.MonotonicNow()-tAccess, 0)
		}
	}

	s.pacer.EndFrame(s.nowFn())
	if s.visible && !s.detached.Load() {
		_, nextCheck, _ := s.residency.Eval(wallNow)
		s.scheduleResidencyTimer(nextCheck)
	}

	s.inRenderFrame.Store(false)
	if motionActive {
		s.requestFrameOnMain(probe.WakeMotion)
	} else if s.hasDirty() {
		s.requestFrameOnMain(probe.WakeDirty)
	}

	if wantFrame {
		s.recordFrameTelemetry(&rec, dirty, stats, isColdResume, wantGPU, wantMem, wallNow, t0)
	}
	return platform.OutcomeHandled
}

func (s *Surface) runAnimatePhase(animNow time.Duration, dirty *content.DirtyScope, wantPhases bool, rec *probe.FrameRecord) (motActiveCnt int, motChanged, cbMotionActive, detached bool) {
	var tAnimate time.Duration
	if wantPhases && (s.motion != nil || s.cb.OnAnimate != nil) {
		tAnimate = platform.MonotonicNow()
	}
	if s.motion != nil {
		motActiveCnt, motChanged = s.motion.Step(animNow, s.env.Preferences.ReduceMotion)
		if motChanged {
			*dirty |= content.DirtyMotion
		}
		if s.detached.Load() {
			return motActiveCnt, motChanged, false, true
		}
	}
	if s.cb.OnAnimate != nil {
		cbMotionActive = s.cb.OnAnimate(s, animNow)
		if s.detached.Load() {
			return motActiveCnt, motChanged, cbMotionActive, true
		}
	}
	if wantPhases && (s.motion != nil || s.cb.OnAnimate != nil) {
		rec.Phases[probe.PhaseAnimate] = max(platform.MonotonicNow()-tAnimate, 0)
	}
	return motActiveCnt, motChanged, cbMotionActive, false
}

func (s *Surface) runBuildLayoutPhase(dirty *content.DirtyScope, wantPhases bool, rec *probe.FrameRecord) (detached bool) {
	if s.cb.OnLayout != nil {
		if *dirty&content.DirtyTree != 0 && s.cb.OnBuild != nil {
			var tPhase time.Duration
			if wantPhases {
				tPhase = platform.MonotonicNow()
			}
			s.cb.OnBuild(s, *dirty)
			if s.detached.Load() {
				return true
			}
			if wantPhases {
				rec.Phases[probe.PhaseBuild] = max(platform.MonotonicNow()-tPhase, 0)
			}
			*dirty |= s.drainDirtyMask(content.DirtyLayout | content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
		}
		if *dirty&(content.DirtyTree|content.DirtyLayout) != 0 {
			var tPhase time.Duration
			if wantPhases {
				tPhase = platform.MonotonicNow()
			}
			s.cb.OnLayout(s, *dirty)
			s.builtOnce = true
			if s.detached.Load() {
				return true
			}
			if wantPhases {
				rec.Phases[probe.PhaseLayout] = max(platform.MonotonicNow()-tPhase, 0)
			}
			*dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
		}
	} else if *dirty&(content.DirtyTree|content.DirtyLayout) != 0 && s.cb.OnBuild != nil {
		var tPhase time.Duration
		if wantPhases {
			tPhase = platform.MonotonicNow()
		}
		s.cb.OnBuild(s, *dirty)
		s.builtOnce = true
		if s.detached.Load() {
			return true
		}
		if wantPhases {
			dur := max(platform.MonotonicNow()-tPhase, 0)
			if *dirty&content.DirtyTree != 0 {
				rec.Phases[probe.PhaseBuild] = dur
			} else {
				rec.Phases[probe.PhaseLayout] = dur
			}
		}
		*dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
	} else if s.cb.OnBuild == nil {
		s.builtOnce = true
	}
	return false
}

func (s *Surface) runCommitAndFlush(dirty *content.DirtyScope, cbMotionActive, motChanged bool, animNow time.Duration, wantPhases bool, rec *probe.FrameRecord) (detached bool) {
	if (*dirty != 0 || cbMotionActive || motChanged) && s.cb.OnCommit != nil {
		var tPhase time.Duration
		if wantPhases {
			tPhase = platform.MonotonicNow()
		}
		s.cb.OnCommit(s, *dirty)
		if s.detached.Load() {
			return true
		}
		if wantPhases {
			rec.Phases[probe.PhaseCommit] = max(platform.MonotonicNow()-tPhase, 0)
		}
		*dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess)
	}
	if s.bindings != nil {
		var tFlush time.Duration
		if wantPhases {
			tFlush = platform.MonotonicNow()
		}
		pChg, bChg, lChg := s.bindings.Flush(s.sc, s.motion, animNow)
		if pChg || bChg {
			*dirty |= content.DirtyParam
		}
		if lChg {
			*dirty |= content.DirtyMotion
		}
		if wantPhases {
			rec.Phases[probe.PhaseAnimate] += max(platform.MonotonicNow()-tFlush, 0)
		}
	}
	return false
}

func (s *Surface) finishAtlasPoolOnDetach(beganPool bool) {
	if beganPool && s.rt != nil && s.rt.AtlasPool != nil {
		s.rt.AtlasPool.EndFrame()
	}
}

func (s *Surface) finishAtlasPoolFrame(beganPool bool) {
	if s.rt == nil || s.rt.AtlasPool == nil {
		return
	}
	if beganPool {
		s.rt.AtlasPool.EndFrame()
		if s.rt.Text != nil {
			s.rt.Text.EndFrame()
		}
		if s.rt.AtlasPool.Full() {
			s.rt.AtlasPool.MakeRoom()
			s.restoreDirty(content.DirtyPaint)
		}
	}
	if epoch := s.rt.AtlasPool.RepackEpoch(); epoch != s.lastRepackEpoch {
		s.lastRepackEpoch = epoch
		s.restoreDirty(content.DirtyPaint)
	}
}

func (s *Surface) syncCompositorLayers() (detached bool) {
	syncComp := s.syncCompositorFn()
	if syncComp == nil {
		return false
	}
	if plan := s.sc.LastPlan(); plan != nil {
		layers := plan.CompositorLayers
		if len(layers) > 0 || s.hadCompLayers {
			syncComp(layers)
			if s.detached.Load() {
				return true
			}
			s.hadCompLayers = len(layers) > 0
		}
	}
	return false
}

func (s *Surface) notifyReadyIfFirst() (detached bool) {
	if s.presentedFirst || !s.builtOnce {
		return false
	}
	s.presentedFirst = true
	if onReady := s.onReadyFn(); onReady != nil {
		onReady()
		return s.detached.Load()
	}
	return false
}

func (s *Surface) recordFrameTelemetry(rec *probe.FrameRecord, dirty content.DirtyScope, stats gpu.FrameStats, isColdResume, wantGPU, wantMem bool, wallNow, t0 time.Duration) {
	rec.DirtyMask = uint8(dirty)
	rec.RootRebuild = dirty&content.DirtyTree != 0
	rec.Draws = stats.Draws
	inst := stats.Instances
	if s.overlay.active() {
		rec.Flags |= probe.FrameFlagOverlayActive
		ovPrims := s.overlay.primCount()
		if ovPrims > 0 && rec.Draws > 0 {
			rec.Draws--
		}
		if inst >= ovPrims {
			inst -= ovPrims
		} else {
			inst = 0
		}
	}
	if isColdResume {
		rec.Flags |= probe.FrameFlagColdResume
	}
	rec.Instances = inst
	rec.UploadedBytes = stats.UploadedBytes
	rec.DamageRects = stats.DamageRects
	rec.BlurPasses = stats.BlurPasses
	rec.FullDamage = stats.FullDamage
	rec.ResidencyTier = uint8(s.resTier.Load())
	if wantGPU {
		rec.PurgeableBytes = stats.PurgeableBytes
		if plan := s.sc.LastPlan(); plan != nil {
			rec.ClipTiers = plan.Stats.ClipTiers
		}
	}
	if s.rt != nil {
		if s.rt.AtlasPool != nil {
			rec.AtlasMaskBytes = s.rt.AtlasPool.Mask.BackingBytes()
			rec.AtlasShapeBytes = s.rt.AtlasPool.Shape.BackingBytes()
			rec.AtlasColorBytes = s.rt.AtlasPool.Color.BackingBytes()
		}
		if s.rt.Images != nil {
			rec.ImageCacheBytes = s.rt.Images.UsedBytes()
		}
	}
	rec.Total = max(platform.MonotonicNow()-t0, 0)
	s.rt.Probe.Record(*rec)

	// Post-stopwatch memory snapshot so optional strided ReadMemStats never pollutes frame timing.
	// Record into memRing only when metrics change, Go ReadMemStats fires, or >= 1s elapsed.
	if wantMem {
		ms := s.buildMemSample(wallNow, rec.Frame, stats.PurgeableBytes)
		stride := s.rt.Probe.MemSampleStride()
		readGo := stride > 0 && rec.Frame%stride == 0
		if !s.hasLastMemSample || readGo || memSampleMetricsChanged(s.lastMemSample, ms) || wallNow-s.lastMemSample.Timestamp >= time.Second {
			s.rt.Probe.RecordMemory(ms, readGo)
			s.lastMemSample = ms
			s.hasLastMemSample = true
		}
	}
}

func memSampleMetricsChanged(a, b probe.MemSample) bool {
	return a.AtlasMaskBytes != b.AtlasMaskBytes ||
		a.AtlasShapeBytes != b.AtlasShapeBytes ||
		a.AtlasColorBytes != b.AtlasColorBytes ||
		a.ImageCacheBytes != b.ImageCacheBytes ||
		a.PurgeableBytes != b.PurgeableBytes ||
		a.ResidencyTier != b.ResidencyTier ||
		a.LiveChunks != b.LiveChunks ||
		a.LivePrims != b.LivePrims ||
		a.LiveLayers != b.LiveLayers ||
		a.LiveParams != b.LiveParams ||
		a.LiveBindings != b.LiveBindings ||
		a.ActiveMotions != b.ActiveMotions ||
		a.HitRegions != b.HitRegions
}

// SnapshotMemory captures an immediate point-in-time residency, cardinality, and
// optional Go runtime heap/GC snapshot without perturbing frame latency timing.
func (s *Surface) SnapshotMemory(includeGoMemStats bool) probe.MemSample {
	var now time.Duration
	if s != nil && s.nowFn != nil {
		now = s.nowFn()
	}
	var seq uint64
	if s != nil {
		seq = s.frameSeq
	}
	sample := s.buildMemSample(now, seq, 0)
	if includeGoMemStats {
		probe.FillGoMemStats(&sample)
	}
	return sample
}

func (s *Surface) buildMemSample(sampleNow time.Duration, frame, purgeableBytes uint64) probe.MemSample {
	if s == nil {
		return probe.MemSample{Timestamp: sampleNow, Frame: frame, PurgeableBytes: purgeableBytes}
	}
	m := probe.MemSample{
		Frame:          frame,
		Timestamp:      sampleNow,
		PurgeableBytes: purgeableBytes,
		ResidencyTier:  uint8(s.resTier.Load()),
	}
	if s.rt != nil {
		if s.rt.AtlasPool != nil {
			m.AtlasMaskBytes = s.rt.AtlasPool.Mask.BackingBytes()
			m.AtlasShapeBytes = s.rt.AtlasPool.Shape.BackingBytes()
			m.AtlasColorBytes = s.rt.AtlasPool.Color.BackingBytes()
		}
		if s.rt.Images != nil {
			m.ImageCacheBytes = s.rt.Images.UsedBytes()
		}
	}
	if s.sc != nil {
		if sl := s.sc.Slab(); sl != nil {
			m.LiveChunks = uint32(sl.LiveChunks())
			m.LivePrims = uint32(sl.LivePrims())
		}
		if lt := s.sc.Layers(); lt != nil {
			m.LiveLayers = uint32(lt.LiveCount())
		}
		if pt := s.sc.Params(); pt != nil {
			m.LiveParams = uint32(pt.LiveCount())
		}
		if s.overlay.active() {
			if m.LiveChunks > 0 {
				m.LiveChunks--
			}
			ovPrims := s.overlay.primCount()
			if m.LivePrims >= ovPrims {
				m.LivePrims -= ovPrims
			} else {
				m.LivePrims = 0
			}
		}
		if s.overlay.layer != 0 && m.LiveLayers > 0 {
			m.LiveLayers--
		}
	}
	if s.bindings != nil {
		m.LiveBindings = uint32(s.bindings.LiveBindings())
	}
	if s.motion != nil {
		m.ActiveMotions = uint32(s.motion.ActiveCount())
	}
	if s.hitIndex != nil {
		m.HitRegions = uint32(s.hitIndex.Len())
	}
	return m
}

// Capture returns the latest rendered surface pixels in premultiplied RGBA8
// without mutating the live Scene's incremental dirty tracking or DamageTracker.
func (s *Surface) Capture() (width, height int, rgba []byte) {
	if s == nil || s.detached.Load() || s.driver == nil {
		return 0, 0, nil
	}
	w, h := max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1)
	r := s.driver.Renderer()
	if rr, ok := r.(gpu.ReadbackRenderer); ok {
		if rw, rh, out, readOK := captureReadbackTight(rr, w, h, &s.captureBuf); readOK {
			return rw, rh, out
		}
	}
	// Fallback for live swapchain renderers without CPU readback: use a read-only
	// SnapshotPlan of the live Scene so incremental DamageTracker state stays intact.
	scale := maxFloat32(s.scale, 1)
	snap, ok := s.sc.SnapshotPlan(image.Rect(0, 0, w, h), scale)
	if !ok {
		return 0, 0, nil
	}
	sw := software.NewRenderer(w, h, scale)
	defer sw.Destroy()
	if _, err := sw.Render(&snap, s.rt.Resources()); err != nil {
		return 0, 0, nil
	}
	if rw, rh, out, readOK := captureReadbackTight(sw, w, h, &s.captureBuf); readOK {
		return rw, rh, out
	}
	return 0, 0, nil
}

func captureReadbackTight(rr gpu.ReadbackRenderer, w, h int, scratch *[]byte) (rw, rh int, out []byte, ok bool) {
	out = make([]byte, w*h*4)
	stride, rw, rh, readOK := rr.Readback(out)
	if readOK && rw == w && rh == h && stride == rw*4 && rw > 0 && rh > 0 {
		return rw, rh, out, true
	}
	var buf []byte
	if readOK && rw > 0 && rh > 0 && stride >= rw*4 && len(out) >= (rh-1)*stride+rw*4 {
		buf = out
	} else if !readOK && stride > 0 && rw > 0 && rh > 0 && stride >= rw*4 {
		need := stride * rh
		if cap(*scratch) < need {
			*scratch = make([]byte, need)
		}
		buf = (*scratch)[:need]
		stride, rw, rh, readOK = rr.Readback(buf)
		if !readOK || rw <= 0 || rh <= 0 || stride < rw*4 || len(buf) < (rh-1)*stride+rw*4 {
			return 0, 0, nil, false
		}
	} else {
		return 0, 0, nil, false
	}
	tight := make([]byte, rw*rh*4)
	if stride == rw*4 {
		copy(tight, buf[:rw*rh*4])
	} else {
		for y := range rh {
			copy(tight[y*rw*4:(y+1)*rw*4], buf[y*stride:y*stride+rw*4])
		}
	}
	return rw, rh, tight, true
}
