package engine

import (
	"fmt"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

const (
	l1MaxTracks       = 24
	l1MaxDirtyScopes  = 32
	l1MaxRecentInput  = 12
	l1MaxAttributions = 24
)

// DevL1State captures a non-destructive snapshot of the Surface's L1 runtime state
// (residency, pacer, motion, bindings, hit router, probe summary, and latest scene plan).
func (s *Surface) DevL1State() ctl.L1StateResult {
	if s == nil || s.detached.Load() {
		return ctl.L1StateResult{}
	}

	var now time.Duration
	if s.nowFn != nil {
		now = s.nowFn()
	}
	resStats := s.residency.Stats(now)
	pacerStats := s.pacer.Stats()
	motClock := s.MotionClockState()
	dipVP := s.DIPViewport()

	dirtyMask := content.DirtyScope(s.dirtyBits.Load())
	if c := s.conn.Load(); c != nil {
		dirtyMask |= c.Dirty()
	}

	wake := probe.WakeReason(s.wakeReason.Load())
	if wake == probe.WakeNone {
		wake = probe.WakeReason(s.lastWake.Load())
	}

	var (
		motStats  motion.ManagerStats
		bindStats binding.TableStats
		hitInfo   ctl.L1HitInfo
		sceneInfo ctl.L1SceneInfo
		gpuIOInfo ctl.L1GPUIOInfo
	)

	l1Locked := s.LockL1()
	if s.motion != nil {
		motStats = s.motion.Snapshot(l1MaxTracks)
	}
	if s.bindings != nil {
		bindStats = s.bindings.Snapshot(l1MaxDirtyScopes)
	}
	if s.hitIndex != nil {
		hitInfo.RegionCount = s.hitIndex.Len()
	}
	if s.router != nil {
		hitInfo.Hovered = s.router.Hovered()
		if chain := s.router.HoveredChain(nil); len(chain) > 0 {
			hitInfo.HoveredChain = chain
		}
		hitInfo.Pressed = s.router.Pressed()
		hitInfo.Captured = s.router.Captured()
		hitInfo.Focused = s.router.Focused()
		hitInfo.ModalDepth = s.router.ModalDepth()
		if m, ok := s.router.ActiveModal(); ok {
			hitInfo.ActiveModalID = m.ID
		}
		hitInfo.Cursor = cursorName(s.router.Cursor())
	}
	hitInfo.HasPointerPos = s.hasPointerPos
	if s.hasPointerPos {
		hitInfo.PointerX = s.lastPointerX
		hitInfo.PointerY = s.lastPointerY
	}
	if s.sc != nil {
		lastPlan := s.sc.LastPlan()
		sceneInfo = sceneInfoFromPlan(lastPlan)
		gpuIOInfo = gpuIOFromPlan(lastPlan)
	}
	if s.driver != nil && s.driver.Renderer() != nil {
		caps := s.driver.Renderer().Caps()
		gpuIOInfo.Caps = ctl.L1GPUCapsInfo{
			Backend:         caps.Backend.String(),
			UnifiedMemory:   caps.UnifiedMemory,
			ExternalTexture: caps.ExternalTexture,
			ExternalYCbCr:   caps.ExternalYCbCr,
			SubtreeExport:   caps.SubtreeExport,
			CustomShaders:   caps.CustomShaders,
			MaxTextureSize:  caps.MaxTextureSize,
		}
	}
	frameSeq := s.frameSeq.Load()
	s.UnlockL1(l1Locked)

	axCnt, axWhy, axNS := s.AccessSyncInfo()
	activeTimers := s.SnapshotTimers()

	if s.rt != nil {
		if s.rt.Textures != nil {
			snap := s.rt.Textures.Snapshot()
			gpuIOInfo.RetiredTextures = snap.RetiredPending
			gpuIOInfo.TotalTextureWatchers = snap.TotalWatchers
			if len(snap.Entries) > 0 {
				gpuIOInfo.ExternalTextures = make([]ctl.L1ExternalTextureInfo, 0, len(snap.Entries))
				for _, e := range snap.Entries {
					gpuIOInfo.ExternalTextures = append(gpuIOInfo.ExternalTextures, ctl.L1ExternalTextureInfo{
						ID:           e.ID,
						Gen:          e.Gen,
						HasCur:       e.HasCur,
						Kind:         e.Kind,
						Width:        e.Width,
						Height:       e.Height,
						Format:       e.Format,
						ColorSpace:   e.ColorSpace,
						Range:        e.Range,
						BackendHint:  e.BackendHint,
						WatcherCount: e.WatcherCount,
						HasSyncFence: e.HasSyncFence,
						KeyedMutex:   e.KeyedMutex,
					})
				}
			}
		}
		if s.rt.Materials != nil {
			msnap := s.rt.Materials.Snapshot()
			gpuIOInfo.RetiredMaterials = msnap.RetiredPending
			if len(msnap.Entries) > 0 {
				gpuIOInfo.Materials = make([]ctl.L1MaterialInfo, 0, len(msnap.Entries))
				for _, m := range msnap.Entries {
					gpuIOInfo.Materials = append(gpuIOInfo.Materials, ctl.L1MaterialInfo{
						ID:              m.ID,
						Gen:             m.Gen,
						Name:            m.Name,
						EntryPoint:      m.EntryPoint,
						BlendMode:       m.BlendMode,
						ExpectsTextures: m.ExpectsTextures,
						ReadsBackdrop:   m.ReadsBackdrop,
						Backends:        m.Backends,
					})
				}
			}
		}
	}

	if evs := s.DevExplainInput(l1MaxRecentInput).Events; len(evs) > 0 {
		hitInfo.RecentInput = evs
	}

	s.scopeMu.Lock()
	surfPendingCount := int(s.pendingScopes.Count())
	s.scopeMu.Unlock()

	motTracks := make([]ctl.L1MotionTrack, 0, len(motStats.Tracks))
	for _, tr := range motStats.Tracks {
		motTracks = append(motTracks, ctl.L1MotionTrack{
			Kind:     tr.Kind,
			Slot:     tr.ID.Slot,
			Gen:      tr.ID.Gen,
			Active:   tr.Active,
			Value:    tr.Value,
			Target:   tr.Target,
			Velocity: tr.Velocity,
			Dragging: tr.Dragging,
			Bouncing: tr.Bouncing,
		})
	}

	var probeInfo ctl.L1ProbeInfo
	if s.rt != nil && s.rt.Probe != nil {
		p := s.rt.Probe
		m := p.Mask()
		sum := p.Summary()
		probeInfo = ctl.L1ProbeInfo{
			Enabled:      m != probe.MaskOff,
			Mask:         uint32(m),
			TotalFrames:  sum.TotalFrames,
			Wakeups:      sum.Wakeups,
			RootRebuilds: sum.RootRebuilds,
			JankCount:    sum.JankCount,
			TotalP50NS:   sum.TotalP50.Nanoseconds(),
			TotalP95NS:   sum.TotalP95.Nanoseconds(),
			TotalMaxNS:   sum.TotalMax.Nanoseconds(),
			WakeInput:    sum.WakeHist[probe.WakeInput],
			WakeMotion:   sum.WakeHist[probe.WakeMotion],
			WakeDirty:    sum.WakeHist[probe.WakeDirty],
			WakeEnv:      sum.WakeHist[probe.WakeEnv],
			WakeResize:   sum.WakeHist[probe.WakeResize],
			WakeExplicit: sum.WakeHist[probe.WakeExplicit],
		}
		attrs := p.RecentAttributions(nil)
		if len(attrs) > l1MaxAttributions {
			attrs = attrs[len(attrs)-l1MaxAttributions:]
		}
		if len(attrs) > 0 {
			probeInfo.Attributions = make([]ctl.L1ScopeAttribution, 0, len(attrs))
			for _, a := range attrs {
				probeInfo.Attributions = append(probeInfo.Attributions, ctl.L1ScopeAttribution{
					Seq:     a.Seq,
					Frame:   a.Frame,
					ScopeID: a.ScopeID,
					Reason:  attributionReasonName(a.Reason),
				})
			}
		}
	}

	return ctl.L1StateResult{
		TimestampNS: now.Nanoseconds(),
		Surface: ctl.L1SurfaceInfo{
			Viewport: [2]int{s.viewport.Dx(), s.viewport.Dy()},
			DIPViewport: ctl.Rect{
				X: float32(dipVP.X),
				Y: float32(dipVP.Y),
				W: float32(dipVP.W),
				H: float32(dipVP.H),
			},
			Scale:           s.scale,
			Visible:          s.visible,
			Focused:          s.focused,
			AccessOn:         s.accessOn,
			AXNodeCount:      axCnt,
			AXLastSyncReason: axWhy,
			AXLastSyncNS:     axNS,
			ResidencyTier:    residencyTierName(resStats.Tier),
			ResidencyIdleNS:  resStats.IdleDuration.Nanoseconds(),
			ResidencyNextNS:  resStats.NextCheck.Nanoseconds(),
			DirtyBits:        formatDirtyBits(dirtyMask),
			LastWakeReason:   wake.String(),
			PendingScopes:    bindStats.PendingScopeCount + surfPendingCount,
			PendingScopeIDs:  bindStats.PendingScopeIDs,
			ActiveTimers:     activeTimers,
			FrameSeq:         frameSeq,
			AsyncPipeline:    s.asyncPipeline.Load(),
		},
		Pacer: ctl.L1PacerInfo{
			RefreshNS:      pacerStats.RefreshNS,
			TargetHz:       pacerStats.TargetHz,
			P95NS:          pacerStats.P95NS,
			SafetyMarginNS: pacerStats.SafetyMarginNS,
			MotionActive:   pacerStats.MotionActive,
			Uncapped:       pacerStats.Uncapped,
			Frames:         pacerStats.Frames,
			ColdWakes:      pacerStats.ColdWakes,
		},
		Motion: ctl.L1MotionInfo{
			ActiveCount:    motStats.ActiveCount,
			Springs:        motStats.Springs,
			Tweens:         motStats.Tweens,
			Scrolls:        motStats.Scrolls,
			Transitions:    motStats.Transitions,
			Steppers:       motStats.Steppers,
			PendingSettles: motStats.PendingSettles,
			ReducedMotion:  motStats.ReducedMotion,
			Paused:         motClock.Paused,
			TimeScale:      motClock.TimeScale,
			Tracks:         motTracks,
		},
		Bindings: ctl.L1BindingsInfo{
			Epoch:             bindStats.Epoch,
			Tokens:            bindStats.Tokens,
			Looks:             bindStats.Looks,
			ActiveLooks:       bindStats.ActiveLooks,
			Scalars:           bindStats.Scalars,
			ActiveScalars:     bindStats.ActiveScalars,
			Exprs:             bindStats.Exprs,
			ActiveExprs:       bindStats.ActiveExprs,
			Colors:            bindStats.Colors,
			Brushes:           bindStats.Brushes,
			Layers:            bindStats.Layers,
			Links:             bindStats.Links,
			ActiveLinks:       bindStats.ActiveLinks,
			PendingScopeCount: bindStats.PendingScopeCount,
			PendingScopeIDs:   bindStats.PendingScopeIDs,
		},
		Hit:   hitInfo,
		Probe: probeInfo,
		Scene: sceneInfo,
		GPUIO: gpuIOInfo,
	}
}

func gpuIOFromPlan(p *scene.FramePlan) ctl.L1GPUIOInfo {
	var out ctl.L1GPUIOInfo
	if p == nil {
		return out
	}
	for _, b := range p.Batches {
		if b.Shader == scene.ShaderImage && b.AtlasKind == scene.ImageSourceExternal {
			out.ExternalTexBatches++
		} else if b.Shader == scene.ShaderCustom {
			out.CustomBatchCount++
			out.CustomPrimCount += int(b.Range.Count)
		}
	}
	for _, pn := range p.Passes {
		if pn.Kind == scene.PassExport {
			out.ExportPasses = append(out.ExportPasses, ctl.L1ExportPassInfo{
				ExportID:   pn.ExportID,
				LayerID:    uint16(pn.LayerID),
				Width:      pn.BoundsPx.Dx(),
				Height:     pn.BoundsPx.Dy(),
				ExportOnly: pn.ExportOnly,
			})
		}
		if pn.EffectMaterial != 0 {
			out.LayerEffectPasses++
		}
	}
	return out
}

func sceneInfoFromPlan(p *scene.FramePlan) ctl.L1SceneInfo {
	if p == nil {
		return ctl.L1SceneInfo{}
	}
	prims := p.Stats.LivePrimitives
	if prims <= 0 {
		if len(p.Batches) > 0 {
			for _, b := range p.Batches {
				prims += int(b.Range.Count)
			}
		} else {
			prims = len(p.Primitives)
		}
	}
	earlyZ := int(p.EarlyZTotalPrims)
	if earlyZ == 0 && len(p.EarlyZBatches) > 0 {
		for _, eb := range p.EarlyZBatches {
			earlyZ += int(eb.Range.Count)
		}
	}
	var exportPasses, customDraws int
	for _, b := range p.Batches {
		if b.Shader == scene.ShaderCustom {
			customDraws += int(b.Range.Count)
		}
	}
	for _, pn := range p.Passes {
		if pn.Kind == scene.PassExport {
			exportPasses++
		}
		if pn.EffectMaterial != 0 {
			customDraws++
		}
	}
	return ctl.L1SceneInfo{
		Layers:           len(p.Layers),
		Primitives:       prims,
		Batches:          len(p.Batches),
		EarlyZPrims:      earlyZ,
		EarlyZSkipReason: p.Stats.EarlyZSkipReason,
		TileCacheHits:    p.Stats.TileCacheHits,
		TileCacheMisses:  p.Stats.TileCacheMisses,
		DamageRects:      len(p.DamageRects),
		FullDamage:       p.FullDamage,
		ExportPasses:     exportPasses,
		CustomDraws:      customDraws,
	}
}

func formatDirtyBits(mask content.DirtyScope) []string {
	if mask == 0 {
		return nil
	}
	var out []string
	if mask&content.DirtyParam != 0 {
		out = append(out, "param")
	}
	if mask&content.DirtyLayout != 0 {
		out = append(out, "layout")
	}
	if mask&content.DirtyTree != 0 {
		out = append(out, "tree")
	}
	if mask&content.DirtyAccess != 0 {
		out = append(out, "access")
	}
	if mask&content.DirtyPaint != 0 {
		out = append(out, "paint")
	}
	if mask&content.DirtyMotion != 0 {
		out = append(out, "motion")
	}
	return out
}

func residencyTierName(t gpu.ResidencyTier) string {
	switch t {
	case gpu.ResidencyActive:
		return "active"
	case gpu.ResidencyTier1A:
		return "tier1a"
	case gpu.ResidencyTier1B:
		return "tier1b"
	case gpu.ResidencyHidden:
		return "hidden"
	case gpu.ResidencyLowMemory:
		return "low_memory"
	default:
		return fmt.Sprintf("tier(%d)", t)
	}
}

func attributionReasonName(r probe.AttributionReason) string {
	switch r {
	case probe.ReasonDirtyScope:
		return "dirty_scope"
	case probe.ReasonEnvChange:
		return "env_change"
	case probe.ReasonStateMutation:
		return "state_mutation"
	case probe.ReasonStructuralWatch:
		return "structural_watch"
	case probe.ReasonRootFallback:
		return "root_fallback"
	default:
		return fmt.Sprintf("reason(%d)", r)
	}
}

func cursorName(c input.Cursor) string {
	switch c {
	case input.CursorDefault:
		return "default"
	case input.CursorPointer:
		return "pointer"
	case input.CursorText:
		return "text"
	case input.CursorMove:
		return "move"
	case input.CursorResizeEW:
		return "ew-resize"
	case input.CursorResizeNS:
		return "ns-resize"
	case input.CursorResizeNWSE:
		return "nwse-resize"
	case input.CursorResizeNESW:
		return "nesw-resize"
	case input.CursorNotAllowed:
		return "not-allowed"
	case input.CursorCrosshair:
		return "crosshair"
	case input.CursorGrab:
		return "grab"
	case input.CursorGrabbing:
		return "grabbing"
	case input.CursorResizeN:
		return "n-resize"
	case input.CursorResizeE:
		return "e-resize"
	case input.CursorResizeS:
		return "s-resize"
	case input.CursorResizeW:
		return "w-resize"
	case input.CursorResizeColumn:
		return "col-resize"
	case input.CursorResizeRow:
		return "row-resize"
	case input.CursorVerticalText:
		return "vertical-text"
	case input.CursorCopy:
		return "copy"
	case input.CursorAlias:
		return "alias"
	case input.CursorContextMenu:
		return "context-menu"
	case input.CursorNone:
		return "none"
	case input.CursorProgress:
		return "progress"
	case input.CursorWait:
		return "wait"
	case input.CursorHelp:
		return "help"
	case input.CursorCell:
		return "cell"
	case input.CursorZoomIn:
		return "zoom-in"
	case input.CursorZoomOut:
		return "zoom-out"
	case input.CursorAllScroll:
		return "all-scroll"
	case input.CursorNoDrop:
		return "no-drop"
	default:
		return fmt.Sprintf("cursor(%d)", c)
	}
}
