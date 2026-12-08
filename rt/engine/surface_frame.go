package engine

import (
	"errors"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"image"
	"strconv"
	"time"
)

var scopeWakeLabels [65]string

func init() {
	for i := 1; i < len(scopeWakeLabels); i++ {
		scopeWakeLabels[i] = "scope:" + strconv.Itoa(i)
	}
}

func scopeWakeLabel(scopeID uint32) string {
	if int(scopeID) < len(scopeWakeLabels) {
		return scopeWakeLabels[scopeID]
	}
	return "scope:" + strconv.FormatUint(uint64(scopeID), 10)
}

// StepFrame executes one frame render directly against the Surface's driver.
func (s *Surface) StepFrame(ev input.SurfaceEvent) {
	if s == nil {
		return
	}
	ev.Kind = input.SurfaceFrame
	s.renderFrame(ev)
}

func (s *Surface) renderFrame(ev driver.SurfaceEvent) driver.EventOutcome {
	if s.detached.Load() || s.driver == nil {
		return driver.OutcomeHandled
	}
	s.inRenderFrame.Store(true)
	s.cancelAmbientTimer()
	s.demoteOverlays(false)
	s.drawableWaitPosted.Store(false)
	s.frameRequested.Store(false)
	if ev.Paced && s.visible && (s.hasDirty() || s.activeMotionCountL1() > 0 || s.cb.OnAnimate != nil) {
		if !s.driver.Ready(s.wakeDrawableFn) {
			s.inRenderFrame.Store(false)
			return driver.OutcomeDeferred
		}
	}
	wallNow := s.nowFn()
	animNow := s.pacer.FrameSampleTime(ev, wallNow)
	if s.dev != nil {
		animNow = s.dev.mapAnimTime(animNow)
	}
	s.pacer.BeginFrame(wallNow, ev.RefreshPeriod)

	wake := probe.WakeReason(s.wakeReason.Swap(uint32(probe.WakeNone)))
	if wake != probe.WakeNone {
		s.lastWake.Store(uint32(wake))
	}
	wakeSrc := s.consumeWakeSource()
	wakeScope := s.pendingWakeScope.Swap(0)
	pm := s.probeMask()
	const frameMask = probe.MaskFrame | probe.MaskPhases | probe.MaskJank | probe.MaskAttribution | probe.MaskGPU | probe.MaskMemory
	wantFrame := pm&frameMask != 0
	wantPhases := pm&probe.MaskPhases != 0
	wantGPU := pm&probe.MaskGPU != 0
	wantMem := pm&probe.MaskMemory != 0

	var t0 time.Duration
	var rec probe.FrameRecord
	var startGlyphs, startAtlasBytes uint64
	if wantFrame {
		t0 = driver.MonotonicNow()
		rec.Frame = s.frameSeq.Add(1)
		rec.Timestamp = animNow
		rec.Wake = wake
		if wakeSrc == "" && wakeScope != 0 {
			wakeSrc = scopeWakeLabel(wakeScope)
		}
		rec.WakeSource = wakeSrc
		if ev.RefreshPeriod > 0 {
			rec.FrameBudget = ev.RefreshPeriod
		} else {
			rec.FrameBudget = s.env.RefreshPeriod
		}
		if wantPhases {
			rec.Phases[probe.PhaseInput] = s.pendingInputNS
		}
		s.pendingInputNS = 0
		s.frameRebuiltScopes.Store(0)
		s.frameLayoutNodes.Store(0)
		s.frameCommitNodes.Store(0)
		s.frameTextShapesCold.Store(0)
		s.frameTextShapeNS.Store(0)
		if s.rt != nil && s.rt.AtlasPool != nil {
			startGlyphs = s.rt.AtlasPool.GlyphsRasterized()
			startAtlasBytes = s.rt.AtlasPool.AtlasUploadBytes()
		}
	} else if s.pendingInputNS != 0 {
		s.pendingInputNS = 0
	}

	async := s.asyncPipeline.Load()
	uiLocked := false
	deferredAsyncBuild := false
	if async {
		if s.builtOnce.Load() {
			uiLocked = s.uiMu.TryLock()
		} else {
			s.uiMu.Lock()
			uiLocked = true
		}
	}

	var dirty content.DirtyScope
	if !async || uiLocked {
		dirty = s.drainDirty()
		if async && s.builtOnce.Load() {
			if treeDirty := dirty & (content.DirtyTree | content.DirtyLayout); treeDirty != 0 {
				s.enqueueAsyncBuild(treeDirty)
				dirty &^= content.DirtyTree | content.DirtyLayout
				deferredAsyncBuild = true
			}
		}
	} else {
		dirty = s.drainDirtyMask(content.DirtyMotion)
	}

	l1Locked := false
	if async {
		s.l1Mu.Lock()
		l1Locked = true
	}
	motActiveCnt, motChanged, detached := s.stepMotionL1(animNow, &dirty, wantPhases, &rec)
	if l1Locked {
		s.l1Mu.Unlock()
		l1Locked = false
	}
	if detached {
		if uiLocked {
			s.uiMu.Unlock()
		}
		s.inRenderFrame.Store(false)
		return driver.OutcomeHandled
	}
	var cbMotionActive bool
	if !async || uiLocked {
		cbMotionActive, detached = s.runAnimateCallback(animNow, wantPhases, &rec)
		if detached {
			if uiLocked {
				s.uiMu.Unlock()
			}
			s.inRenderFrame.Store(false)
			return driver.OutcomeHandled
		}
	}

	if !async || uiLocked {
		if deferredAsyncBuild {
			dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
		} else {
			dirty |= s.drainDirty()
		}
	} else {
		dirty |= s.drainDirtyMask(content.DirtyMotion)
	}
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
	if wantFrame && s.bindings != nil && (!async || uiLocked) {
		dirtyScopesBefore = s.bindings.Scopes.Count()
	}

	if (!async || (uiLocked && !s.builtOnce.Load())) && s.runBuildLayoutPhase(&dirty, wantPhases, &rec) {
		if uiLocked {
			s.uiMu.Unlock()
		}
		s.finishAtlasPoolOnDetach(beganPool)
		s.inRenderFrame.Store(false)
		return driver.OutcomeHandled
	}

	if wantFrame {
		rec.RebuiltScopes = s.frameRebuiltScopes.Load()
		if rec.RebuiltScopes == 0 && s.bindings != nil && (!async || uiLocked) {
			dirtyScopesAfter := s.bindings.Scopes.Count()
			if dirtyScopesBefore > dirtyScopesAfter {
				rec.RebuiltScopes = dirtyScopesBefore - dirtyScopesAfter
			}
		}
	}

	hadUIWork := !async || uiLocked
	if hadUIWork {
		if s.runCommitCallback(&dirty, cbMotionActive, motChanged, wantPhases, &rec) {
			if uiLocked {
				s.uiMu.Unlock()
			}
			s.finishAtlasPoolOnDetach(beganPool)
			s.inRenderFrame.Store(false)
			return driver.OutcomeHandled
		}
		s.flushPendingResidencyTrimLocked()
		if uiLocked {
			s.uiMu.Unlock()
			uiLocked = false
		}
	}

	if async {
		s.l1Mu.Lock()
		l1Locked = true
	}
	s.flushBindingsL1(&dirty, animNow, wantPhases, &rec)

	motionActive := cbMotionActive || (s.motion != nil && (motActiveCnt > 0 || s.motion.ActiveCount() > 0 || s.motion.PendingSettleCount() > 0))
	if s.dev != nil && s.dev.isMotionPaused() {
		motionActive = false
	}
	scrollGestureActive := s.motion != nil && s.motion.HasActiveScrollGesture()
	overlayNow := wallNow
	if ev.Timestamp > overlayNow {
		overlayNow = ev.Timestamp
	}
	_, overlayFading := s.overlay.syncBeforeFrame(s, dirty, motionActive, overlayNow)
	activeMotion := motionActive || overlayFading || scrollGestureActive
	s.pacer.SetMotionActive(activeMotion)
	s.driver.SetMotionActive(activeMotion)

	if s.visible {
		clearedLow := false
		if s.residency.Tier() == driver.ResidencyLowMemory {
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
		s.overlay.recordDamage(s, dirty, motionActive, overlayNow)
		if s.overlay.flashCount > 0 {
			overlayFading = true
		}
	}
	s.finishAtlasPoolFrame(beganPool)
	if err == nil && s.rt != nil {
		if s.rt.Textures != nil {
			s.rt.Textures.AdvanceFrame()
		}
		if s.rt.Materials != nil {
			s.rt.Materials.AdvanceFrame()
		}
	}

	if wantPhases {
		rec.Phases[probe.PhaseCompile] = time.Duration(max(stats.CompileNS, 0))
		rec.Phases[probe.PhaseGPUEncode] = time.Duration(max(stats.EncodeNS, 0))
		rec.Phases[probe.PhaseGPUPresent] = time.Duration(max(stats.PresentNS, 0))
	}
	rec.HostWait = time.Duration(max(stats.HostWaitNS, 0))

	compDetached := err == nil && s.syncCompositorLayers()
	promotedOverlays := false
	if err == nil && !compDetached {
		promotedOverlays = s.tryPromoteOverlaysLocked(animNow, cbMotionActive, overlayFading, scrollGestureActive)
	}
	if l1Locked {
		s.l1Mu.Unlock()
		l1Locked = false
	}
	if compDetached {
		s.inRenderFrame.Store(false)
		return driver.OutcomeHandled
	}

	if err != nil {
		s.restoreDirty(dirty)
		if errors.Is(err, gpu.ErrFrameSkipped) {
			rec.Skipped = true
		}
	} else if s.notifyReadyIfFirst() {
		s.inRenderFrame.Store(false)
		return driver.OutcomeHandled
	}

	if hadUIWork && s.AccessibilityOn() && s.cb.OnAccess != nil {
		runAccess := dirty&(content.DirtyTree|content.DirtyLayout|content.DirtyAccess) != 0
		motionActiveNow := motionActive || scrollGestureActive
		if !runAccess && (dirty&content.DirtyMotion != 0 || s.pendingMotionAccess) {
			const motionAccessInterval = 100 * time.Millisecond
			if !motionActiveNow || s.lastMotionAccessNS == 0 || wallNow-s.lastMotionAccessNS >= motionAccessInterval {
				runAccess = true
			} else {
				s.pendingMotionAccess = true
			}
		}
		if runAccess {
			var tAccess time.Duration
			if wantPhases {
				tAccess = driver.MonotonicNow()
			}
			why := "motion-interval"
			switch {
			case dirty&content.DirtyAccess != 0:
				why = "access"
			case dirty&content.DirtyTree != 0:
				why = "tree"
			case dirty&content.DirtyLayout != 0:
				why = "layout"
			}
			s.setPendingAccessReason(why)
			accLocked := s.lockUI()
			s.cb.OnAccess(s)
			s.unlockUI(accLocked)
			if s.detached.Load() {
				s.inRenderFrame.Store(false)
				return driver.OutcomeHandled
			}
			if wantPhases {
				rec.Phases[probe.PhaseAccess] = max(driver.MonotonicNow()-tAccess, 0)
			}
			s.lastMotionAccessNS = wallNow
			s.pendingMotionAccess = false
		}
	}

	s.pacer.EndFrame(s.nowFn())
	if s.visible && !s.detached.Load() {
		_, nextCheck, _ := s.residency.Eval(wallNow)
		s.scheduleResidencyTimer(nextCheck)
	}

	if next := s.nextFrameDirty.Swap(0); next != 0 {
		s.restoreDirty(content.DirtyScope(next))
	}
	s.inRenderFrame.Store(false)
	if promotedOverlays {
		s.syncHostFrameRate(0)
		s.cancelAmbientTimer()
	} else if s.hasDirty() {
		s.syncHostFrameRate(0)
		s.requestFrameOnMain(probe.WakeDirty)
	} else if cbMotionActive || overlayFading || scrollGestureActive {
		s.syncHostFrameRate(0)
		s.requestFrameOnMain(probe.WakeMotion)
	} else if motionActive {
		var hint motion.PacingHint
		remainingL1 := false
		if s.motion != nil {
			locked := s.LockL1()
			remainingL1 = s.motion.ActiveCount() > 0 || s.motion.PendingSettleCount() > 0
			hint = s.motion.PacingHint()
			s.UnlockL1(locked)
		}
		if !remainingL1 {
			s.syncHostFrameRate(0)
		} else {
			switch {
			case !hint.FullRate && hint.TargetFPS > 0:
				s.syncHostFrameRate(hint.TargetFPS)
				interval := time.Duration(float64(time.Second) / hint.TargetFPS)
				s.armAmbientTimer("motion.ambient", interval, animNow)
			case !hint.FullRate && hint.WaitDelay > 0:
				s.syncHostFrameRate(0)
				s.armAmbientTimer("motion.delay", hint.WaitDelay, animNow)
			default:
				s.syncHostFrameRate(0)
				s.requestFrameOnMain(probe.WakeMotion)
			}
		}
	} else {
		s.syncHostFrameRate(0)
	}

	if wantFrame {
		rec.LayoutNodesVisited = s.frameLayoutNodes.Load()
		rec.CommitNodesVisited = s.frameCommitNodes.Load()
		rec.TextShapesCold = s.frameTextShapesCold.Load()
		rec.TextShapeNS = s.frameTextShapeNS.Load()
		if s.rt != nil && s.rt.AtlasPool != nil {
			if g := s.rt.AtlasPool.GlyphsRasterized(); g >= startGlyphs {
				rec.GlyphsRasterized = uint32(g - startGlyphs)
			}
			if ab := s.rt.AtlasPool.AtlasUploadBytes(); ab >= startAtlasBytes {
				rec.UploadBytesAtlas = ab - startAtlasBytes
			}
		}
		if stats.UploadedBytes > rec.UploadBytesAtlas {
			rec.UploadBytesSlab = stats.UploadedBytes - rec.UploadBytesAtlas
		}
		s.recordFrameTelemetry(&rec, dirty, stats, isColdResume, wantGPU, wantMem, wallNow, t0)
	}
	return driver.OutcomeHandled
}

func (s *Surface) activeMotionCountL1() int {
	if s.motion == nil {
		return 0
	}
	locked := s.LockL1()
	cnt := s.motion.ActiveCount()
	s.UnlockL1(locked)
	return cnt
}

func (s *Surface) stepMotionL1(animNow time.Duration, dirty *content.DirtyScope, wantPhases bool, rec *probe.FrameRecord) (motActiveCnt int, motChanged, detached bool) {
	var tAnimate time.Duration
	if wantPhases && s.motion != nil {
		tAnimate = driver.MonotonicNow()
	}
	if s.motion != nil {
		motActiveCnt, motChanged = s.motion.Step(animNow, s.env.Preferences.ReduceMotion)
		if motChanged {
			*dirty |= content.DirtyMotion
		}
		if s.detached.Load() {
			return motActiveCnt, motChanged, true
		}
	}
	if wantPhases && s.motion != nil {
		rec.Phases[probe.PhaseAnimate] += max(driver.MonotonicNow()-tAnimate, 0)
	}
	return motActiveCnt, motChanged, false
}

func (s *Surface) runAnimateCallback(animNow time.Duration, wantPhases bool, rec *probe.FrameRecord) (cbMotionActive, detached bool) {
	if s.cb.OnAnimate == nil {
		return false, false
	}
	var tAnimate time.Duration
	if wantPhases {
		tAnimate = driver.MonotonicNow()
	}
	cbMotionActive = s.cb.OnAnimate(s, animNow)
	if s.detached.Load() {
		return cbMotionActive, true
	}
	if wantPhases {
		rec.Phases[probe.PhaseAnimate] += max(driver.MonotonicNow()-tAnimate, 0)
	}
	return cbMotionActive, false
}

func (s *Surface) runBuildLayoutPhase(dirty *content.DirtyScope, wantPhases bool, rec *probe.FrameRecord) (detached bool) {
	if s.cb.OnLayout != nil {
		if *dirty&content.DirtyTree != 0 && s.cb.OnBuild != nil {
			var tPhase time.Duration
			if wantPhases {
				tPhase = driver.MonotonicNow()
			}
			s.cb.OnBuild(s, *dirty)
			if s.detached.Load() {
				return true
			}
			if wantPhases {
				rec.Phases[probe.PhaseBuild] = max(driver.MonotonicNow()-tPhase, 0)
			}
			*dirty |= s.drainDirtyMask(content.DirtyLayout | content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
		}
		if *dirty&(content.DirtyTree|content.DirtyLayout) != 0 {
			var tPhase time.Duration
			if wantPhases {
				tPhase = driver.MonotonicNow()
			}
			s.cb.OnLayout(s, *dirty)
			s.builtOnce.Store(true)
			if s.detached.Load() {
				return true
			}
			if wantPhases {
				rec.Phases[probe.PhaseLayout] = max(driver.MonotonicNow()-tPhase, 0)
			}
			*dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
		}
	} else if *dirty&(content.DirtyTree|content.DirtyLayout) != 0 && s.cb.OnBuild != nil {
		var tPhase time.Duration
		if wantPhases {
			tPhase = driver.MonotonicNow()
		}
		s.cb.OnBuild(s, *dirty)
		s.builtOnce.Store(true)
		if s.detached.Load() {
			return true
		}
		if wantPhases {
			dur := max(driver.MonotonicNow()-tPhase, 0)
			if *dirty&content.DirtyTree != 0 {
				rec.Phases[probe.PhaseBuild] = dur
			} else {
				rec.Phases[probe.PhaseLayout] = dur
			}
		}
		*dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
	} else if s.cb.OnBuild == nil {
		s.builtOnce.Store(true)
	}
	return false
}

func (s *Surface) runCommitCallback(dirty *content.DirtyScope, cbMotionActive, motChanged, wantPhases bool, rec *probe.FrameRecord) (detached bool) {
	if (*dirty != 0 || cbMotionActive || motChanged) && s.cb.OnCommit != nil {
		var tPhase time.Duration
		if wantPhases {
			tPhase = driver.MonotonicNow()
		}
		s.cb.OnCommit(s, *dirty)
		if s.detached.Load() {
			return true
		}
		if wantPhases {
			rec.Phases[probe.PhaseCommit] = max(driver.MonotonicNow()-tPhase, 0)
		}
		*dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess)
	}
	return false
}

func (s *Surface) flushBindingsL1(dirty *content.DirtyScope, animNow time.Duration, wantPhases bool, rec *probe.FrameRecord) {
	if s.bindings != nil {
		var tFlush time.Duration
		if wantPhases {
			tFlush = driver.MonotonicNow()
		}
		pChg, bChg, lChg := s.bindings.Flush(s.sc, s.motion, animNow)
		if pChg || bChg {
			*dirty |= content.DirtyParam
		}
		if lChg {
			*dirty |= content.DirtyMotion
		}
		if wantPhases {
			rec.Phases[probe.PhaseAnimate] += max(driver.MonotonicNow()-tFlush, 0)
		}
	}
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
	if s.presentedFirst || !s.builtOnce.Load() {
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
	rawTotal := max(driver.MonotonicNow()-t0, 0)
	if rec.HostWait > 0 {
		rec.Total = max(rawTotal-rec.HostWait, 0)
	} else {
		rec.Total = rawTotal
	}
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
		seq = s.frameSeq.Load()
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
	l1Locked := s.LockL1()
	wasLowered := s.overlaysActive.Load()
	if wasLowered {
		s.demoteOverlaysLocked(true)
	}
	defer func() {
		s.UnlockL1(l1Locked)
		if wasLowered && !s.detached.Load() {
			s.requestFrameOnMain(probe.WakeMotion)
		}
	}()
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
