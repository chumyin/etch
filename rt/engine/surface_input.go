package engine

import (
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/rt/pacing"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/transfer"
)

// SetCursor updates the host pointer cursor shape.
func (s *Surface) SetCursor(c geom.Cursor) {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.SetCursor(c)
	}
}

// SetTextInput pushes active IME state and caret geometry to the host.
func (s *Surface) SetTextInput(st geom.TextInputState) {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.SetTextInput(st)
	}
}

// StartDataDrag begins an OS data drag operation on the main thread.
func (s *Surface) StartDataDrag(req geom.DragRequest) {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.StartDataDrag(req)
	}
}

// CancelDataDrag cancels any OS data drag owned by this surface.
func (s *Surface) CancelDataDrag() {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.CancelDataDrag()
	}
}

// SetDropFormats registers the transfer formats accepted by this surface.
func (s *Surface) SetDropFormats(formats []transfer.Format) {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.SetDropFormats(formats)
	}
}

// SetShortcutCapture toggles keyboard shortcut capture mode on the host target.
func (s *Surface) SetShortcutCapture(active bool) {
	if s == nil || s.detached.Load() || s.shortcutCapture == active {
		return
	}
	s.shortcutCapture = active
	if t := s.target.Load(); t != nil && t.OnShortcutCapture != nil {
		t.OnShortcutCapture(active)
	}
}

// ShortcutCapture reports whether shortcut capture mode is active on s.
func (s *Surface) ShortcutCapture() bool {
	if s == nil {
		return false
	}
	return s.shortcutCapture
}

// LastPointerPos returns the most recent surface-local pointer DIP coordinates and
// whether the pointer is currently tracked inside the surface.
func (s *Surface) LastPointerPos() (x, y float32, ok bool) {
	if s == nil || !s.hasPointerPos {
		return 0, 0, false
	}
	return s.lastPointerX, s.lastPointerY, true
}

// DispatchEvent feeds one SurfaceEvent directly into a Surface without a content.Conn.
func (s *Surface) DispatchEvent(ev geom.SurfaceEvent) geom.EventOutcome {
	if s == nil {
		return platform.OutcomeIgnored
	}
	return s.handleEvent(ev)
}

func isPointerOrBlurEvent(k platform.SurfaceEventKind) bool {
	switch k {
	case platform.PointerMove, platform.PointerDown, platform.PointerUp,
		platform.PointerScroll, platform.PointerLeave, platform.PointerCancel, platform.SurfaceBlur:
		return true
	default:
		return false
	}
}

func (s *Surface) applyVisibility(visible bool, now time.Duration) {
	prevTier := s.residency.Tier()
	wasVisible := s.visible
	if wasVisible == visible && !(visible && prevTier == platform.ResidencyLowMemory) {
		return
	}
	s.visible = visible
	s.env.Occluded = !visible
	tier, nextCheck, changed := s.residency.SetHidden(!visible, now)
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
	if visible {
		if prevTier == platform.ResidencyHidden || prevTier == platform.ResidencyLowMemory {
			s.sc.ResetSwapchainHistory()
			s.coldResumeNext = true
			s.markDirtyOnMain(content.DirtyPaint, probe.WakeExplicit)
		} else {
			s.requestFrameOnMain(probe.WakeExplicit)
		}
	}
}

func (s *Surface) applyFocus(focused bool, now time.Duration) {
	if s.focused == focused {
		return
	}
	s.focused = focused
	s.env.Focused = focused
	tier, nextCheck, changed := s.residency.SetFocused(focused, now)
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
}

func (s *Surface) applyAccessibility(on bool, wake probe.WakeReason, notify bool) {
	if s.accessOn == on {
		return
	}
	s.accessOn = on
	s.env.AccessibilityOn = on
	if on {
		s.markDirtyOnMain(content.DirtyAccess, wake)
	}
	if notify && s.cb.OnEnvChanged != nil && !s.detached.Load() {
		s.cb.OnEnvChanged(s, s.env, content.EnvAccessibility)
	}
}

func (s *Surface) handleEvent(ev platform.SurfaceEvent) platform.EventOutcome {
	if s.detached.Load() {
		return platform.OutcomeIgnored
	}
	if ev.Kind == platform.SurfaceFrame {
		return s.renderFrame(ev)
	}
	now := pacing.EventTime(ev, s.nowFn)
	pm := s.probeMask()
	if pm&(probe.MaskPhases|probe.MaskInput) != 0 {
		t0 := platform.MonotonicNow()
		out := s.handleNonFrameEvent(ev, now)
		dur := max(platform.MonotonicNow()-t0, 0)
		if pm&probe.MaskPhases != 0 {
			s.pendingInputNS += dur
		}
		if pm&probe.MaskInput != 0 {
			s.recordInputProbe(ev, now, dur, out)
		}
		return out
	}
	return s.handleNonFrameEvent(ev, now)
}

func (s *Surface) recordInputProbe(ev platform.SurfaceEvent, now, dur time.Duration, out platform.EventOutcome) {
	ir := probe.InputRecord{
		Timestamp: now,
		Duration:  dur,
		Kind:      uint8(ev.Kind),
		Outcome:   uint8(out),
		X:         float32(ev.X),
		Y:         float32(ev.Y),
	}
	if isPointerOrBlurEvent(ev.Kind) {
		if s.lastHit.HasHit {
			ir.Flags |= probe.InputFlagHasHit
			ir.HitNodeID = s.lastHit.Hit.NodeID
			ir.LayerID = uint32(s.lastHit.Hit.Layer)
			ir.ZOrder = s.lastHit.Hit.ZOrder
		}
		if s.lastHit.NeedsL2 {
			ir.Flags |= probe.InputFlagNeedsL2
		}
		if s.lastHit.HoverChanged {
			ir.Flags |= probe.InputFlagHoverChanged
		}
		if s.lastHit.PressChanged {
			ir.Flags |= probe.InputFlagPressChanged
		}
		if s.lastHit.FocusChanged {
			ir.Flags |= probe.InputFlagFocusChanged
		}
	}
	if s.router != nil {
		ir.Captured = s.router.Captured()
		ir.Focused = s.router.Focused()
	}
	s.rt.Probe.RecordInput(ir)
}

func (s *Surface) handleNonFrameEvent(ev platform.SurfaceEvent, now time.Duration) platform.EventOutcome {
	host := s.host()
	switch ev.Kind {
	case platform.SurfaceResize:
		s.syncGeometryFromHost(host)
		s.resizeDriverIfNeeded(max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1), maxFloat32(s.scale, 1))
		s.coldResumeNext = true
		s.markDirtyOnMain(content.DirtyLayout, probe.WakeResize)
	case platform.SurfaceRenew:
		if s.driver != nil {
			_ = s.driver.Renew()
			s.driverW, s.driverH, s.driverScale = 0, 0, 0
			s.resizeDriverIfNeeded(max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1), maxFloat32(s.scale, 1))
		}
		s.coldResumeNext = true
		s.markDirtyOnMain(content.DirtyLayout, probe.WakeResize)
	case platform.SurfaceShown:
		s.applyVisibility(true, now)
	case platform.SurfaceHidden:
		s.applyVisibility(false, now)
	case platform.SurfaceFocus, platform.SurfaceBlur:
		s.applyFocus(ev.Kind == platform.SurfaceFocus, now)
	case platform.AccessibilityOn:
		s.applyAccessibility(true, probe.WakeExplicit, true)
	case platform.AccessibilityOff:
		s.applyAccessibility(false, probe.WakeExplicit, true)
	case platform.SurfaceLowMemory:
		s.MemoryWarning()
	default:
		if tier, nextCheck, changed := s.residency.MarkActive(now); changed {
			s.applyResidency(tier, true)
			s.scheduleResidencyTimer(nextCheck)
		} else if nextCheck > 0 {
			s.scheduleResidencyTimer(nextCheck)
		}
	}

	switch ev.Kind {
	case platform.PointerMove, platform.PointerDown, platform.PointerUp:
		s.lastPointerX = float32(ev.X)
		s.lastPointerY = float32(ev.Y)
		s.hasPointerPos = true
	case platform.PointerLeave, platform.SurfaceBlur:
		s.hasPointerPos = false
	}

	out := platform.OutcomeIgnored
	if s.router != nil && s.hitIndex != nil && isPointerOrBlurEvent(ev.Kind) {
		l1Locked := s.LockL1()
		hadRegions := s.hitIndex.Len() > 0
		var planPtr *scene.FramePlan
		if s.sc != nil {
			planPtr = s.sc.LastPlan()
		}
		res := s.router.HandleEvent(ev, s.hitIndex, planPtr, s.DIPViewport(), s.bindings, s.motion)
		s.UnlockL1(l1Locked)
		s.lastHit = res
		if res.CursorChanged {
			if inp := s.input(); inp != nil {
				inp.SetCursor(res.Cursor)
			}
		}
		if res.HoverChanged || res.PressChanged || res.FocusChanged || res.ScrollHandled {
			dirtyMark := content.DirtyMotion
			if res.FocusChanged && s.AccessibilityOn() {
				dirtyMark |= content.DirtyAccess
			}
			s.markDirtyOnMain(dirtyMark, probe.WakeInput)
		}
		if ev.Kind == platform.PointerMove && hadRegions && !res.NeedsL2 {
			return platform.OutcomeHandled
		}
		if ev.Kind == platform.PointerDown && s.router.ModalDepth() > 0 && !res.HasHit && !res.NeedsL2 {
			return platform.OutcomeHandled
		}
		if ev.Kind == platform.PointerScroll && !res.NeedsL2 && (res.ScrollHandled || (s.router.ModalDepth() > 0 && !res.HasHit)) {
			return platform.OutcomeHandled
		}
	}

	if s.cb.OnEvent != nil && !s.detached.Load() {
		uiLocked := s.lockUI()
		out = s.cb.OnEvent(s, ev)
		s.unlockUI(uiLocked)
		if s.detached.Load() {
			return out
		}
		if out.Consumed() && !s.hasDirty() {
			s.requestFrameOnMain(probe.WakeInput)
		}
	}
	return out
}
