package rt

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

type surfaceDevState struct {
	mu           sync.Mutex
	ctlUnsubs    []func()
	lastAreaFrac float32
	lastWake     probe.WakeReason
	lastDirty    uint8
	snapshotNS   int64
}

// Renderer returns the L0 gpu.Renderer bound to this Surface (may be nil).
func (s *Surface) Renderer() gpu.Renderer {
	if s == nil {
		return nil
	}
	return s.renderer
}

func (s *Surface) ensureDev() *surfaceDevState {
	if s.dev == nil {
		s.dev = &surfaceDevState{}
	}
	return s.dev
}

// AttachDevControl registers Lavender L1 ctl commands (l1, xray, pixel, env, motion)
// on the active ctl.Server when present, and cleans up on DetachDev.
func (s *Surface) AttachDevControl() {
	if s == nil || ctl.Active() == nil {
		return
	}
	d := s.ensureDev()
	d.mu.Lock()
	if len(d.ctlUnsubs) > 0 {
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()

	var unsubs []func()
	unsubs = append(unsubs,
		ctl.RegisterHooks(ctl.Hooks{
			Info: func() ctl.RuntimeInfo {
				return ctl.RuntimeInfo{
					Backend:  s.backendName(),
					Surfaces: 1,
				}
			},
			SnapshotMemory: func(includeGoMemStats bool) probe.MemSample {
				out, err := s.runOnSurfaceCtl(func() (any, error) {
					var ms probe.MemSample
					if includeGoMemStats {
						probe.FillGoMemStats(&ms)
					}
					ms.ResidencyTier = uint8(s.residency.Tier())
					if s.hitIdx != nil {
						ms.HitRegions = uint32(s.hitIdx.Len())
					}
					return ms, nil
				})
				if err != nil {
					var ms probe.MemSample
					if includeGoMemStats {
						probe.FillGoMemStats(&ms)
					}
					return ms
				}
				return out.(probe.MemSample)
			},
			L1: func() ctl.L1Bundle {
				out, err := s.runOnSurfaceCtl(func() (any, error) {
					return s.DevL1Bundle(), nil
				})
				if err != nil {
					return ctl.L1Bundle{}
				}
				return out.(ctl.L1Bundle)
			},
			Xray: func() ctl.XrayBundle {
				out, err := s.runOnSurfaceCtl(func() (any, error) {
					return s.DevXrayBundle(), nil
				})
				if err != nil {
					return ctl.XrayBundle{}
				}
				return out.(ctl.XrayBundle)
			},
			Pixel: func(x, y float32) (ctl.ExplainPixelResult, error) {
				out, err := s.runOnSurfaceCtl(func() (any, error) {
					return s.DevExplainPixel(x, y), nil
				})
				if err != nil {
					return ctl.ExplainPixelResult{}, err
				}
				return out.(ctl.ExplainPixelResult), nil
			},
		}),
		ctl.RegisterCommand(ctl.CmdL1, func(_ []string) (any, error) {
			return s.runOnSurfaceCtl(func() (any, error) {
				return s.DevL1Bundle(), nil
			})
		}),
		ctl.RegisterCommand(ctl.CmdXray, func(_ []string) (any, error) {
			return s.runOnSurfaceCtl(func() (any, error) {
				return s.DevXrayBundle(), nil
			})
		}),
		ctl.RegisterCommand(ctl.CmdPixel, func(args []string) (any, error) {
			if len(args) < 2 {
				return nil, errors.New("usage: pixel <x> <y>")
			}
			x, err := strconv.ParseFloat(args[0], 32)
			if err != nil {
				return nil, fmt.Errorf("invalid x %q: %w", args[0], err)
			}
			y, err := strconv.ParseFloat(args[1], 32)
			if err != nil {
				return nil, fmt.Errorf("invalid y %q: %w", args[1], err)
			}
			return s.runOnSurfaceCtl(func() (any, error) {
				return s.DevExplainPixel(float32(x), float32(y)), nil
			})
		}),
		ctl.RegisterCommand("env", func(args []string) (any, error) {
			return s.handleCtlEnv(args)
		}),
		ctl.RegisterCommand("motion", func(args []string) (any, error) {
			return s.handleCtlMotion(args)
		}),
	)

	d.mu.Lock()
	d.ctlUnsubs = append(d.ctlUnsubs, unsubs...)
	d.mu.Unlock()
}

// DetachDev unregisters any ctl commands/hooks registered by this Surface.
func (s *Surface) DetachDev() {
	if s == nil || s.dev == nil {
		return
	}
	d := s.dev
	d.mu.Lock()
	unsubs := append([]func(){}, d.ctlUnsubs...)
	d.ctlUnsubs = nil
	d.mu.Unlock()
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
}

func (s *Surface) runOnSurfaceCtl(fn func() (any, error)) (any, error) {
	if s == nil {
		return nil, errors.New("rt: nil surface")
	}
	c := s.connPtr.Load()
	if c == nil || c.Post == nil {
		return fn()
	}
	type res struct {
		v   any
		err error
	}
	ch := make(chan res, 1)
	c.Post(func() {
		v, err := fn()
		ch <- res{v: v, err: err}
	})
	select {
	case out := <-ch:
		return out.v, out.err
	case <-time.After(1500 * time.Millisecond):
		return nil, errors.New("rt: surface control request timed out")
	}
}

func (s *Surface) backendName() string {
	if s.renderer == nil {
		return "none"
	}
	switch s.renderer.Caps().Backend {
	case gpu.BackendMetal:
		return "metal"
	case gpu.BackendVulkan:
		return "vulkan"
	case gpu.BackendD3D12:
		return "d3d12"
	case gpu.BackendSoftware:
		return "software"
	default:
		return "unknown"
	}
}

func (s *Surface) recordProbeStepFrame(
	now time.Duration,
	totalStart time.Time,
	animDur, compileDur, renderDur, presentDur, accessDur time.Duration,
	hadCommits, bankChanged bool,
	mutated int,
	damage geom.RectF,
) {
	rec := probe.Default()
	if rec == nil || !rec.Enabled() {
		return
	}
	d := s.ensureDev()
	var phases [probe.PhaseCount]time.Duration
	phases[probe.PhaseAnimate] = animDur
	phases[probe.PhaseCompile] = compileDur
	phases[probe.PhaseGPUEncode] = renderDur
	phases[probe.PhaseGPUPresent] = presentDur
	phases[probe.PhaseAccess] = accessDur

	activeCh, hoverLeases := s.bank.ActiveCounts()
	var wake probe.WakeReason
	var dirtyMask uint8
	if bankChanged || mutated > 0 || activeCh > 0 {
		wake = probe.WakeMotion
		dirtyMask |= 1 << 0
	}
	if hadCommits || damage.W > 0 {
		if wake == probe.WakeNone {
			wake = probe.WakeDirty
		}
		dirtyMask |= 1 << 1
	}
	if wake == probe.WakeNone {
		wake = probe.WakeExplicit
	}
	if s.LastStats.FullDamage {
		dirtyMask |= 1 << 2
	}

	d.mu.Lock()
	d.lastWake = wake
	d.lastDirty = dirtyMask
	d.mu.Unlock()

	var tier uint8
	if s.residency.Tier() > 0 {
		tier = uint8(s.residency.Tier())
	}

	rec.Record(probe.FrameRecord{
		Frame:             s.FramesRendered,
		Timestamp:         now,
		Total:             time.Since(totalStart),
		Phases:            phases,
		DirtyMask:         dirtyMask,
		Wake:              wake,
		ResidencyTier:     tier,
		Draws:             s.LastStats.Draws,
		Instances:         s.LastStats.Instances,
		UploadedBytes:     s.LastStats.UploadedBytes,
		DamageRects:       s.LastStats.DamageRects,
		BlurPasses:        s.LastStats.BlurPasses,
		FullDamage:        s.LastStats.FullDamage,
		ItemCount:         uint32(len(s.workScene.Items)),
		ParamCount:        uint32(len(s.workScene.Params)),
		TransformCount:    uint32(len(s.workScene.Transforms)),
		ClipCount:         uint32(len(s.workScene.Clips)),
		ActiveChannels:    uint32(activeCh),
		ActiveHoverLeases: uint32(hoverLeases),
		CullMode:          uint8(s.plan.CullMode),
		MemorylessDepth:   boolU8(s.plan.Mode == gpu.RDGLowerTBDRMemoryless),
		ScratchRTBytes:    uint64(s.plan.ScratchBytesUsed),
		SnapshotBuildNS:   d.snapshotNS,
	})
}

func (s *Surface) recordProbeInput(ev input.SurfaceEvent, started time.Time, outcome input.EventOutcome, hitNode uint64, hoverChg, pressChg, focusChg, needsL2 bool) {
	rec := probe.Default()
	if rec == nil || !rec.Has(probe.MaskInput) {
		return
	}
	var flags probe.InputFlags
	if hitNode != 0 {
		flags |= probe.InputFlagHasHit
	}
	if needsL2 {
		flags |= probe.InputFlagNeedsL2
	}
	if hoverChg {
		flags |= probe.InputFlagHoverChanged
	}
	if pressChg {
		flags |= probe.InputFlagPressChanged
	}
	if focusChg {
		flags |= probe.InputFlagFocusChanged
	}
	var capID, focID uint64
	if s.router != nil {
		capID = s.router.Captured()
		focID = s.router.Focused()
	}
	rec.RecordInput(probe.InputRecord{
		Timestamp: ev.Timestamp,
		Duration:  time.Since(started),
		Kind:      uint8(ev.Kind),
		Flags:     flags,
		Outcome:   uint8(outcome),
		X:         float32(ev.X),
		Y:         float32(ev.Y),
		HitNodeID: hitNode,
		Captured:  capID,
		Focused:   focID,
	})
}

func boolU8(v bool) uint8 {
	if v {
		return 1
	}
	return 0
}

func channelKindName(k ChannelKind) string {
	switch k {
	case ChanConst:
		return "const"
	case ChanThemeToken:
		return "theme"
	case ChanSpring:
		return "spring"
	case ChanTween:
		return "tween"
	case ChanTransition:
		return "transition"
	case ChanScroll:
		return "scroll"
	case ChanExpr:
		return "expr"
	default:
		return "unknown"
	}
}

func (b *ChannelBank) inspectTracks() []ctl.L1MotionTrack {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.slots) <= 1 {
		return nil
	}
	var out []ctl.L1MotionTrack
	for slot := 1; slot < len(b.slots); slot++ {
		sl := &b.slots[slot]
		if !sl.alive {
			continue
		}
		tr := ctl.L1MotionTrack{
			Kind:   channelKindName(sl.kind),
			Slot:   uint32(slot),
			Gen:    uint16(sl.gen),
			Active: sl.active,
			Value:  sl.value,
			Target: sl.value,
		}
		switch sl.kind {
		case ChanSpring:
			tr.Target = float32(sl.spring.Target)
			tr.Velocity = float32(sl.spring.Velocity)
		case ChanTween:
			tr.Target = sl.tween.To
		case ChanTransition:
			tr.Target = sl.trans.Target
		case ChanScroll:
			if int(sl.scrollIdx) > 0 && int(sl.scrollIdx) < len(b.scrolls) {
				sc := &b.scrolls[sl.scrollIdx]
				tr.Target = sc.Target
				tr.Velocity = sc.Velocity
				tr.Bouncing = sc.Bouncing
				tr.Dragging = sc.Flinging
			}
		}
		out = append(out, tr)
	}
	return out
}

func (s *Surface) collectTelemetry() ctl.LavenderTelemetry {
	var snapBuildNS int64
	if s.dev != nil {
		snapBuildNS = s.dev.snapshotNS
	}
	var glyphRuns uint32
	for i := range s.workScene.Items {
		k, _, _ := scene.UnpackItemKind(s.workScene.Items[i].Kind)
		if k == scene.KindGlyphRun {
			glyphRuns++
		}
	}
	ac, hl := s.bank.ActiveCounts()
	activeCh, leases := uint32(ac), uint32(hl)
	return ctl.LavenderTelemetry{
		ItemCount:         uint32(len(s.workScene.Items)),
		ParamCount:        uint32(len(s.workScene.Params)),
		TransformCount:    uint32(len(s.workScene.Transforms)),
		ClipCount:         uint32(len(s.workScene.Clips)),
		GlyphRunCount:     glyphRuns,
		ActiveChannels:    activeCh,
		ActiveHoverLeases: leases,
		CullMode:          uint8(s.plan.CullMode),
		MemorylessDepth:   boolU8(s.plan.Mode == gpu.RDGLowerTBDRMemoryless),
		ScratchRTBytes:    uint64(s.plan.ScratchBytesUsed),
		SnapshotBuildNS:   snapBuildNS,
	}
}

func (s *Surface) sceneStoreStats() *ctl.SceneStoreStats {
	return &ctl.SceneStoreStats{
		Segments:       len(s.store.byID),
		OrderLen:       len(s.store.order),
		StoreVersion:   s.workScene.StoreVersion,
		FullPoolDirty:  s.workScene.FullPoolDirty,
		DirtyItemRange: len(s.workScene.DirtyItemRanges),
	}
}

// DevL1Bundle returns a live read-only inspection bundle of Surface, Pacer,
// ChannelBank, SceneStore, Hit Router, and Probe telemetry.
func (s *Surface) DevL1Bundle() ctl.L1Bundle {
	var bundle ctl.L1Bundle
	if s == nil {
		return bundle
	}
	now := s.now()
	resStats := s.residency.Stats(now)
	s.pacerMu.Lock()
	pacerStats := s.pacer.Stats()
	s.pacerMu.Unlock()

	var dirtyBits []string
	var lastWake string
	var areaFrac float32
	if s.dev != nil {
		s.dev.mu.Lock()
		areaFrac = s.dev.lastAreaFrac
		lastWake = s.dev.lastWake.String()
		dm := s.dev.lastDirty
		s.dev.mu.Unlock()
		if dm&(1<<0) != 0 {
			dirtyBits = append(dirtyBits, "motion")
		}
		if dm&(1<<1) != 0 {
			dirtyBits = append(dirtyBits, "commit")
		}
		if dm&(1<<2) != 0 {
			dirtyBits = append(dirtyBits, "full_damage")
		}
	}
	if s.dirtyRender {
		dirtyBits = append(dirtyBits, "pending_render")
	}

	var focused bool
	if s.hasConn.Load() {
		focused = resStats.Focused
	}
	axNodes := 0
	if tr := s.access.SnapshotTree(); tr != nil {
		axNodes = len(tr.Nodes)
	}

	bundle.Surface = ctl.L1SurfaceInfo{
		Viewport:        [2]int{physPixels(s.width, s.scale), physPixels(s.height, s.scale)},
		DIPViewport:     ctl.Rect{W: s.width, H: s.height},
		Scale:           s.scale,
		Visible:         !resStats.Hidden,
		Focused:         focused,
		AccessOn:        s.accessActive.Load(),
		AXNodeCount:     axNodes,
		ResidencyTier:   residencyTierName(resStats.Tier),
		ResidencyIdleNS: resStats.IdleDuration.Nanoseconds(),
		ResidencyNextNS: resStats.NextCheck.Nanoseconds(),
		DirtyBits:       dirtyBits,
		LastWakeReason:  lastWake,
		FrameSeq:        s.FramesRendered,
	}
	bundle.Pacer = ctl.L1PacerInfo{
		RefreshNS:      pacerStats.RefreshNS,
		TargetHz:       pacerStats.TargetHz,
		P95NS:          pacerStats.P95NS,
		SafetyMarginNS: pacerStats.SafetyMarginNS,
		MotionActive:   pacerStats.MotionActive,
		Uncapped:       pacerStats.Uncapped,
		Frames:         max(pacerStats.Frames, s.FramesRendered),
		ColdWakes:      pacerStats.ColdWakes,
	}
	bundle.Channels = s.bank.inspectTracks()
	if s.hitIdx != nil {
		bundle.Hit.RegionCount = s.hitIdx.Len()
	}
	if s.router != nil {
		bundle.Hit.Hovered = s.router.Hovered()
		bundle.Hit.HoveredChain = s.router.HoveredChain(nil)
		bundle.Hit.Pressed = s.router.Pressed()
		bundle.Hit.Captured = s.router.Captured()
		bundle.Hit.Focused = s.router.Focused()
	}
	bundle.Hit.Cursor = cursorName(s.cursor)
	bundle.SceneStore = s.sceneStoreStats()
	bundle.DirtyAreaFrac = areaFrac

	rec := probe.Default()
	if rec != nil {
		sum := rec.Summary()
		attrs := rec.RecentAttributionsSince(nil, 0)
		var scopeAttr []ctl.L1ScopeAttribution
		for i := max(len(attrs)-16, 0); i < len(attrs); i++ {
			a := attrs[i]
			scopeAttr = append(scopeAttr, ctl.L1ScopeAttribution{
				Seq:     a.Seq,
				Frame:   a.Frame,
				ScopeID: a.ScopeID,
				Reason:  attributionReasonName(a.Reason),
			})
		}
		bundle.Probe = ctl.L1ProbeInfo{
			Enabled:      rec.Enabled(),
			Mask:         uint32(rec.Mask()),
			TotalFrames:  max(sum.TotalFrames, s.FramesRendered),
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
			Attributions: scopeAttr,
		}
		for _, r := range tailRecentInputs(rec, 16) {
			bundle.Hit.RecentInput = append(bundle.Hit.RecentInput, ctl.InputEventRecord{
				Seq:          r.Seq,
				TimestampNS:  r.Timestamp.Nanoseconds(),
				X:            r.X,
				Y:            r.Y,
				TargetNodeID: r.HitNodeID,
			})
		}
	}
	tel := s.collectTelemetry()
	bundle.Telemetry = &tel
	return bundle
}

func (s *Surface) now() time.Duration {
	return time.Since(startMonotonicTime)
}

var startMonotonicTime = time.Now()

func tailRecentInputs(rec *probe.Recorder, limit int) []probe.InputRecord {
	if rec == nil {
		return nil
	}
	in := rec.RecentInputs(nil, 0)
	if limit > 0 && len(in) > limit {
		in = in[len(in)-limit:]
	}
	return in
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
	default:
		return "custom"
	}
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
		return "unknown"
	}
}

func attributionReasonName(r probe.AttributionReason) string {
	switch r {
	case probe.ReasonDirtyScope:
		return "dirty_scope"
	case probe.ReasonEnvChange:
		return "env"
	case probe.ReasonStateMutation:
		return "state"
	case probe.ReasonStructuralWatch:
		return "watch"
	case probe.ReasonRootFallback:
		return "root"
	default:
		return "unknown"
	}
}

func rdgPassKindName(k gpu.RDGPassKind) string {
	switch k {
	case gpu.RDGPassScatterPatch:
		return "scatter_patch"
	case gpu.RDGPassGPUCull:
		return "gpu_cull"
	case gpu.RDGPassMainRender:
		return "main_render"
	case gpu.RDGPassLayerPush:
		return "layer_push"
	case gpu.RDGPassLayerPop:
		return "layer_pop"
	case gpu.RDGPassScratchGroup:
		return "scratch_group"
	case gpu.RDGPassComputeROIBlur:
		return "compute_roi_blur"
	case gpu.RDGPassExport:
		return "export"
	default:
		return "unknown"
	}
}

func itemKindName(k scene.ItemKind) string {
	switch k {
	case scene.KindRect:
		return "rect"
	case scene.KindGradient:
		return "gradient"
	case scene.KindShadow:
		return "shadow"
	case scene.KindGlyph:
		return "glyph"
	case scene.KindBezier:
		return "bezier"
	case scene.KindGlyphRun:
		return "glyph_run"
	case scene.KindCurve:
		return "curve"
	case scene.KindImage:
		return "image"
	case scene.KindCustom:
		return "custom"
	case scene.KindBackdrop:
		return "backdrop"
	default:
		return "unknown"
	}
}

// DevXrayBundle returns live GPU Scene pool, RDG pass list, and ChannelBank diagnostics.
func (s *Surface) DevXrayBundle() ctl.XrayBundle {
	if s == nil {
		return ctl.XrayBundle{}
	}
	cullStr := "cpu_drawlist"
	if s.plan.CullMode == scene.CullGPU {
		cullStr = "gpu_cull"
	}
	rdgMode := "imr_l2_scratch"
	if s.plan.Mode == gpu.RDGLowerTBDRMemoryless {
		rdgMode = "tbdr_memoryless"
	}
	passes := make([]ctl.RDGPassSummary, 0, len(s.plan.Passes))
	for i, p := range s.plan.Passes {
		ps := ctl.RDGPassSummary{
			Index:     i,
			Kind:      rdgPassKindName(p.Kind),
			SpanStart: p.SpanStart,
			SpanCount: p.SpanCount,
		}
		if p.TargetIdx >= 0 && int(p.TargetIdx) < len(s.plan.Targets) {
			t := s.plan.Targets[p.TargetIdx]
			ps.TargetW = t.Width
			ps.TargetH = t.Height
			ps.Memoryless = t.Memoryless
		}
		passes = append(passes, ps)
	}
	var areaFrac float32
	if s.dev != nil {
		s.dev.mu.Lock()
		areaFrac = s.dev.lastAreaFrac
		s.dev.mu.Unlock()
	}
	xb := ctl.XrayBundle{
		Backend:    s.backendName(),
		Surfaces:   1,
		CullMode:   cullStr,
		RDGMode:    rdgMode,
		DirtyArea:  areaFrac,
		Passes:     passes,
		SceneStore: s.sceneStoreStats(),
		Telemetry:  s.collectTelemetry(),
		Channels:   s.bank.inspectTracks(),
	}
	if rec := probe.Default(); rec != nil {
		for _, r := range tailRecentInputs(rec, 16) {
			xb.RecentInputs = append(xb.RecentInputs, ctl.InputEventRecord{
				Seq:          r.Seq,
				TimestampNS:  r.Timestamp.Nanoseconds(),
				X:            r.X,
				Y:            r.Y,
				TargetNodeID: r.HitNodeID,
			})
		}
		attrs := rec.RecentAttributionsSince(nil, 0)
		for i := max(len(attrs)-16, 0); i < len(attrs); i++ {
			a := attrs[i]
			out := ctl.ScopeAttributionOut{
				Seq:     a.Seq,
				Frame:   a.Frame,
				ScopeID: a.ScopeID,
				Reason:  a.Reason,
			}
			if meta, ok := ctl.LookupScopeMeta(a.ScopeID); ok {
				out.Label, out.Callsite, out.Trigger = meta.Label, meta.Callsite, meta.Trigger
			}
			xb.RecentScopes = append(xb.RecentScopes, out)
		}
	}
	return xb
}

// DevExplainPixel returns the GPUScene primitive stack and sampled RGBA pixel at surface DIP (x, y).
func (s *Surface) DevExplainPixel(x, y float32) ctl.ExplainPixelResult {
	res := ctl.ExplainPixelResult{X: x, Y: y, Hex: "#00000000"}
	if s == nil {
		return res
	}
	// Sample pixel if backend supports CPU readback.
	if _, ok := s.renderer.(gpu.ReadbackRenderer); ok && s.width > 0 && s.height > 0 {
		sc := max(s.scale, 1)
		pw, ph := physPixels(s.width, sc), physPixels(s.height, sc)
		var pix []byte
		rw, rh, buf := gpu.ReadbackPixels(s.renderer, pw, ph, &pix)
		if len(buf) > 0 && rw > 0 && rh > 0 {
			px := min(max(int(math.Floor(float64(x*sc))), 0), rw-1)
			py := min(max(int(math.Floor(float64(y*sc))), 0), rh-1)
			off := (py*rw + px) * 4
			if off+3 < len(buf) {
				res.RGBA = [4]uint8{buf[off], buf[off+1], buf[off+2], buf[off+3]}
				res.Hex = fmt.Sprintf("#%02X%02X%02X%02X", res.RGBA[0], res.RGBA[1], res.RGBA[2], res.RGBA[3])
			}
		}
	}
	// Build GPUScene primitive stack at (x, y) back-to-front.
	itemToNode := s.workSceneDevNodes()
	for i, it := range s.workScene.Items {
		xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
		lx, ly := x, y
		if int(xfIdx) < len(s.workScene.Transforms) {
			t := s.workScene.Transforms[xfIdx]
			if t.FrontFacing == 0 {
				continue
			}
			var ok bool
			if lx, ly, ok = scene.UnprojectPoint(t, x, y); !ok {
				continue
			}
		}
		if it.Geom[2] <= 0 || it.Geom[3] <= 0 || lx < it.Geom[0] || lx > it.Geom[0]+it.Geom[2] || ly < it.Geom[1] || ly > it.Geom[1]+it.Geom[3] {
			continue
		}
		if !scenePointInClip(&s.workScene, it.ClipIdx, x, y) {
			continue
		}
		k, _, _ := scene.UnpackItemKind(it.Kind)
		var nid uint64
		if i < len(itemToNode) {
			nid = itemToNode[i]
		}
		res.Primitives = append(res.Primitives, ctl.PixelPrimHit{
			Index:     i,
			Kind:      itemKindName(k),
			NodeID:    nid,
			Transform: xfIdx,
			Bounds:    ctl.Rect{X: it.Geom[0], Y: it.Geom[1], W: it.Geom[2], H: it.Geom[3]},
			Opacity:   it.Color0[3],
		})
	}
	if s.hitIdx != nil {
		vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
		hits := s.hitIdx.HitTest(float64(x), float64(y), s.workScene.Transforms, s.workScene.Clips, vp, nil)
		for _, h := range hits {
			res.L2HitIDs = append(res.L2HitIDs, h.NodeID)
		}
	}
	return res
}

func (s *Surface) workSceneDevNodes() []uint64 {
	if s == nil {
		return nil
	}
	var out []uint64
	for _, sid := range s.store.order {
		seg := s.store.byID[sid]
		if seg == nil {
			continue
		}
		if len(seg.DevItemToNode) == len(seg.Items) {
			out = append(out, seg.DevItemToNode...)
		} else {
			for range seg.Items {
				out = append(out, 0)
			}
		}
	}
	return out
}

func scenePointInClip(sc *scene.GPUScene, clipIdx int32, wx, wy float32) bool {
	for step := 0; clipIdx >= 0 && int(clipIdx) < len(sc.Clips) && step < 128; step++ {
		c := sc.Clips[clipIdx]
		lx, ly := wx, wy
		if int(c.XFIdx) < len(sc.Transforms) {
			var ok bool
			if lx, ly, ok = scene.UnprojectPoint(sc.Transforms[c.XFIdx], wx, wy); !ok {
				return false
			}
		}
		if lx < c.Rect[0] || lx > c.Rect[0]+c.Rect[2] || ly < c.Rect[1] || ly > c.Rect[1]+c.Rect[3] {
			return false
		}
		clipIdx = c.ParentIdx
	}
	return true
}

type devEnvView struct {
	Dark         bool    `json:"dark"`
	ReduceMotion bool    `json:"reduce_motion"`
	RightToLeft  bool    `json:"right_to_left"`
	HighContrast bool    `json:"high_contrast"`
	TextScale    float64 `json:"text_scale,omitempty"`
	Scale        float64 `json:"scale"`
	AccessOn     bool    `json:"access_on"`
}

func (s *Surface) handleCtlEnv(args []string) (any, error) {
	return s.runOnSurfaceCtl(func() (any, error) {
		if len(args) == 0 || strings.EqualFold(args[0], "get") {
			return s.snapshotEnvView(), nil
		}
		env := s.env
		var mask input.EnvMask
		for i := 0; i < len(args); i++ {
			kv := strings.SplitN(args[i], "=", 2)
			key := strings.ToLower(kv[0])
			var val string
			if len(kv) == 2 {
				val = kv[1]
			} else if i+1 < len(args) {
				i++
				val = args[i]
			} else {
				return nil, fmt.Errorf("missing value for env key %q", key)
			}
			switch key {
			case "dark":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, err
				}
				env.Dark = b
				mask |= input.EnvDark
			case "reduce_motion", "reduced_motion", "motion":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, err
				}
				env.Preferences.ReduceMotion = b
				mask |= input.EnvPreferences
			case "high_contrast", "contrast":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, err
				}
				env.Preferences.HighContrast = b
				mask |= input.EnvPreferences
			case "rtl", "right_to_left":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, err
				}
				env.RightToLeft = b
				mask |= input.EnvRightToLeft
			case "text_scale":
				f, err := strconv.ParseFloat(val, 64)
				if err != nil || f <= 0 {
					return nil, fmt.Errorf("invalid text_scale %q", val)
				}
				env.Preferences.TextScale = f
				mask |= input.EnvPreferences
			case "scale":
				f, err := strconv.ParseFloat(val, 64)
				if err != nil || f <= 0 {
					return nil, fmt.Errorf("invalid scale %q", val)
				}
				env.Scale = f
				mask |= input.EnvScale
			case "access", "accessibility":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, err
				}
				env.AccessibilityOn = b
				mask |= input.EnvAccessibility
			default:
				return nil, fmt.Errorf("unknown env key %q", key)
			}
		}
		if mask != 0 {
			s.SetEnv(env, mask)
			s.dirtyRender = true
			s.wake()
		}
		return s.snapshotEnvView(), nil
	})
}

func (s *Surface) snapshotEnvView() devEnvView {
	return devEnvView{
		Dark:         s.env.Dark,
		ReduceMotion: s.env.Preferences.ReduceMotion || s.reducedMotion,
		RightToLeft:  s.env.RightToLeft,
		HighContrast: s.env.Preferences.HighContrast,
		TextScale:    s.env.Preferences.TextScale,
		Scale:        float64(s.scale),
		AccessOn:     s.accessActive.Load(),
	}
}

func (s *Surface) handleCtlMotion(args []string) (any, error) {
	return s.runOnSurfaceCtl(func() (any, error) {
		for i := 0; i < len(args); i++ {
			raw := strings.TrimSpace(args[i])
			if raw == "" || strings.EqualFold(raw, "get") || strings.EqualFold(raw, "status") {
				continue
			}
			kv := strings.SplitN(raw, "=", 2)
			key := strings.ToLower(kv[0])
			switch key {
			case "pause":
				s.SetMotionPaused(true)
			case "resume", "play":
				s.SetMotionPaused(false)
			case "reset":
				s.ResetMotionClock()
			case "step":
				stepDur := 16666667 * time.Nanosecond
				val := ""
				if len(kv) == 2 {
					val = kv[1]
				} else if i+1 < len(args) {
					if d, err := time.ParseDuration(args[i+1]); err == nil {
						stepDur = d
						i++
					}
				}
				if val != "" {
					if d, err := time.ParseDuration(val); err == nil {
						stepDur = d
					}
				}
				s.StepMotion(stepDur)
			case "scale":
				val := ""
				if len(kv) == 2 {
					val = kv[1]
				} else if i+1 < len(args) {
					i++
					val = args[i]
				}
				f, err := strconv.ParseFloat(val, 64)
				if err != nil {
					return nil, err
				}
				s.SetMotionScale(f)
			case "reduced", "reduce_motion":
				val := "true"
				if len(kv) == 2 {
					val = kv[1]
				} else if i+1 < len(args) {
					i++
					val = args[i]
				}
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, err
				}
				s.SetReducedMotion(b)
			}
		}
		tracks := s.bank.inspectTracks()
		active := 0
		for _, t := range tracks {
			if t.Active {
				active++
			}
		}
		_, hoverLeases := s.bank.ActiveCounts()
		paused, timeScale := s.MotionClockState()
		return map[string]any{
			"paused":         paused,
			"time_scale":     timeScale,
			"reduced_motion": s.reducedMotion,
			"motion_active":  s.motionActive.Load(),
			"total_tracks":   len(tracks),
			"active_tracks":  active,
			"hover_leases":   hoverLeases,
			"tracks":         tracks,
		}, nil
	})
}
