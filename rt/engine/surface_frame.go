package engine

import (
	"errors"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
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

	s.pacer.SetMotionActive(activeMotion)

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
