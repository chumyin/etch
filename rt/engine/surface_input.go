package engine

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/pacing"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
	"time"
)

type offscreenSurfaceInput struct {
	s *Surface
}

var (
	_ driver.SurfaceInput       = (*offscreenSurfaceInput)(nil)
	_ driver.DeltaAccessSurface = (*offscreenSurfaceInput)(nil)
)

func (o *offscreenSurfaceInput) SetCursor(c driver.Cursor) {
	if o == nil || o.s == nil {
		return
	}
	o.s.curCursor = c
	if t := o.s.target.Load(); t != nil && t.OnCursor != nil {
		t.OnCursor(c)
	}
}

func (o *offscreenSurfaceInput) SetTextInput(st driver.TextInputState) {
	if o == nil || o.s == nil {
		return
	}
	o.s.curTextInput = st
	if t := o.s.target.Load(); t != nil && t.OnTextInput != nil {
		t.OnTextInput(st)
	}
}

func (o *offscreenSurfaceInput) UpdateAccessibility(tree *driver.AccessTree) {
	if o == nil || o.s == nil {
		return
	}
	o.s.curAccessTree = tree
	cnt := 0
	if tree != nil {
		cnt = len(tree.Nodes)
	}
	o.s.NoteAccessSync(cnt, "direct-tree")
	if t := o.s.target.Load(); t != nil && t.OnAccessTree != nil {
		t.OnAccessTree(tree)
	}
}

func (o *offscreenSurfaceInput) ApplyAccessibilityDelta(delta *driver.AccessDelta) {
	if o == nil || o.s == nil || delta == nil {
		return
	}
	o.s.curAccessTree = delta.Apply(o.s.curAccessTree)
	cnt := 0
	if o.s.curAccessTree != nil {
		cnt = len(o.s.curAccessTree.Nodes)
	}
	o.s.NoteAccessSync(cnt, "direct-delta")
	if t := o.s.target.Load(); t != nil {
		if t.OnAccessDelta != nil {
			t.OnAccessDelta(delta)
		}
		if t.OnAccessTree != nil {
			t.OnAccessTree(o.s.curAccessTree)
		}
	}
}

func (*offscreenSurfaceInput) StartDataDrag(driver.DragRequest) {}
func (*offscreenSurfaceInput) CancelDataDrag()                 {}
func (*offscreenSurfaceInput) SetDropFormats([]transfer.Format) {
}

// Cursor returns the last cursor shape set on s.
func (s *Surface) Cursor() input.Cursor {
	if s == nil {
		return 0
	}
	return s.curCursor
}

// TextInputState returns the last IME state set on s.
func (s *Surface) TextInputState() input.TextInputState {
	if s == nil {
		return input.TextInputState{}
	}
	return s.curTextInput
}

// AccessTree returns the latest committed accessibility tree snapshot for s.
func (s *Surface) AccessTree() *input.AccessTree {
	if s == nil {
		return nil
	}
	return s.curAccessTree
}

// SetAccessibility enables or disables assistive technology updates on s.
func (s *Surface) SetAccessibility(enabled bool) {
	if s == nil || s.detached.Load() {
		return
	}
	s.applyAccessibility(enabled, probe.WakeDirty, true)
}

// SetCursor updates the host pointer cursor shape.
func (s *Surface) SetCursor(c input.Cursor) {
	if s == nil || s.detached.Load() {
		return
	}
	s.curCursor = c
	if inp := s.input(); inp != nil {
		inp.SetCursor(c)
		if t := s.target.Load(); t != nil && t.input != nil && t.OnCursor != nil {
			t.OnCursor(c)
		}
	}
}

// SetTextInput pushes active IME state and caret geometry to the host.
func (s *Surface) SetTextInput(st input.TextInputState) {
	if s == nil || s.detached.Load() {
		return
	}
	s.curTextInput = st
	if inp := s.input(); inp != nil {
		inp.SetTextInput(st)
		if t := s.target.Load(); t != nil && t.input != nil && t.OnTextInput != nil {
			t.OnTextInput(st)
		}
	}
}

// StartDataDrag begins an OS data drag operation on the main thread.
func (s *Surface) StartDataDrag(req input.DragRequest) {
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

// CanShowDefinition reports whether the attached platform surface supports
// native dictionary/definition Look Up popovers.
func (s *Surface) CanShowDefinition() bool {
	if s == nil {
		return false
	}
	c := s.conn.Load()
	if c == nil || c.Surface == nil {
		return false
	}
	_, ok := c.Surface.(driver.DefinitionSurface)
	return ok
}

// ShowDefinition displays the platform's definition Look Up popover for word at
// surface DIP coordinates (x, y) styled with style.
func (s *Surface) ShowDefinition(word string, x, y float64, style text.Style) bool {
	if s == nil || word == "" {
		return false
	}
	c := s.conn.Load()
	if c == nil || c.Surface == nil {
		return false
	}
	ds, ok := c.Surface.(driver.DefinitionSurface)
	if !ok {
		return false
	}
	return ds.ShowDefinition(word, x, y, driver.DefinitionFont{
		Family: style.Family,
		Size:   float64(style.FontSize()),
		Weight: style.Weight,
		Italic: style.Italic,
	})
}

// DispatchEvent feeds one SurfaceEvent directly into a Surface without a content.Conn.
func (s *Surface) DispatchEvent(ev input.SurfaceEvent) input.EventOutcome {
	if s == nil {
		return driver.OutcomeIgnored
	}
	return s.handleEvent(ev)
}

func isPointerOrBlurEvent(k driver.SurfaceEventKind) bool {
	switch k {
	case driver.PointerMove, driver.PointerDown, driver.PointerUp,
		driver.PointerScroll, driver.PointerLookUp, driver.PointerLeave, driver.PointerCancel, driver.SurfaceBlur:
		return true
	default:
		return false
	}
}

func (s *Surface) applyVisibility(visible bool, now time.Duration) {
	prevTier := s.residency.Tier()
	wasVisible := s.visible
	if wasVisible == visible && !(visible && prevTier == driver.ResidencyLowMemory) {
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
		s.frameRequested.Store(false)
		if prevTier == driver.ResidencyHidden || prevTier == driver.ResidencyLowMemory {
			s.sc.ResetSwapchainHistory()
			s.coldResumeNext = true
			s.markDirtyOnMain(content.DirtyPaint, probe.WakeExplicit)
		} else {
			s.requestFrameOnMain(probe.WakeExplicit)
		}
	} else {
		s.cancelAmbientTimer()
		s.demoteOverlays(false)
		s.syncHostFrameRate(0)
	}
}

func (s *Surface) applyFocus(focused bool, now time.Duration) {
	if s.focused == focused {
		return
	}
	prevTier := s.residency.Tier()
	s.focused = focused
	s.env.Focused = focused
	tier, nextCheck, changed := s.residency.SetFocused(focused, now)
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
	if focused && prevTier != driver.ResidencyActive {
		s.frameRequested.Store(false)
		if prevTier == driver.ResidencyHidden || prevTier == driver.ResidencyLowMemory {
			s.sc.ResetSwapchainHistory()
			s.coldResumeNext = true
			s.markDirtyOnMain(content.DirtyPaint, probe.WakeExplicit)
		} else {
			s.requestFrameOnMain(probe.WakeExplicit)
		}
	}
}

func (s *Surface) applyAccessibility(on bool, wake probe.WakeReason, notify bool) {
	if s.accessOn == on {
		return
	}
	s.accessOn = on
	s.env.AccessibilityOn = on
	if on {
		s.markDirtyOnMain(content.DirtyAccess, wake)
	} else {
		s.NoteAccessSync(0, "disabled")
	}
	if notify && s.cb.OnEnvChanged != nil && !s.detached.Load() {
		s.cb.OnEnvChanged(s, s.env, content.EnvAccessibility)
	}
}

// NoteAccessSync records the latest accessibility sync node count, timestamp, and reason for L1 inspection.
func (s *Surface) NoteAccessSync(nodeCount int, reason string) {
	if s == nil {
		return
	}
	if nodeCount < 0 {
		nodeCount = 0
	}
	s.axNodeCount.Store(int32(nodeCount))
	var ns int64
	if s.nowFn != nil {
		ns = s.nowFn().Nanoseconds()
	}
	s.axLastSyncNS.Store(ns)
	s.axSyncMu.Lock()
	s.axLastSyncReason = reason
	s.axSyncMu.Unlock()
}

// AccessSyncInfo returns the latest committed AX node count, sync reason, and timestamp (ns).
func (s *Surface) AccessSyncInfo() (nodeCount int, reason string, lastNS int64) {
	if s == nil {
		return 0, "", 0
	}
	nodeCount = int(s.axNodeCount.Load())
	lastNS = s.axLastSyncNS.Load()
	s.axSyncMu.Lock()
	reason = s.axLastSyncReason
	s.axSyncMu.Unlock()
	return nodeCount, reason, lastNS
}

func (s *Surface) setPendingAccessReason(why string) {
	if s == nil {
		return
	}
	s.axSyncMu.Lock()
	s.pendingAccessWhy = why
	s.axSyncMu.Unlock()
}

func (s *Surface) consumeAccessReason() string {
	if s == nil {
		return ""
	}
	s.axSyncMu.Lock()
	why := s.pendingAccessWhy
	s.pendingAccessWhy = ""
	s.axSyncMu.Unlock()
	return why
}

func (s *Surface) handleEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if s.detached.Load() {
		return driver.OutcomeIgnored
	}
	if ev.Kind == driver.SurfaceFrame {
		return s.renderFrame(ev)
	}
	now := pacing.EventTime(ev, s.nowFn)
	if s.dev != nil && s.dev.tracing.Load() {
		s.dev.recordTraceEvent(ev, now)
	}
	var preCap uint64
	if s.dev != nil && s.router != nil {
		preCap = s.router.Captured()
	}
	pm := s.probeMask()
	var out driver.EventOutcome
	if pm&(probe.MaskPhases|probe.MaskInput) != 0 {
		t0 := driver.MonotonicNow()
		out = s.handleNonFrameEvent(ev, now)
		dur := max(driver.MonotonicNow()-t0, 0)
		if pm&probe.MaskPhases != 0 {
			s.pendingInputNS += dur
		}
		if pm&probe.MaskInput != 0 {
			s.recordInputProbe(ev, now, dur, out)
		}
	} else {
		out = s.handleNonFrameEvent(ev, now)
	}
	if s.dev != nil {
		s.dev.recordDiagInput(s, ev, now, out, preCap)
	}
	return out
}

func (s *Surface) recordInputProbe(ev driver.SurfaceEvent, now, dur time.Duration, out driver.EventOutcome) {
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

func (s *Surface) handleNonFrameEvent(ev driver.SurfaceEvent, now time.Duration) driver.EventOutcome {
	host := s.host()
	switch ev.Kind {
	case driver.SurfaceResize:
		prevVP, prevScale := s.DIPViewport(), s.scale
		s.syncGeometryFromHost(host)
		s.resizeDriverIfNeeded(max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1), maxFloat32(s.scale, 1))
		s.coldResumeNext = true
		s.markDirtyOnMain(content.DirtyLayout, probe.WakeResize)
		if s.cb.OnResize != nil && !s.detached.Load() && (s.DIPViewport() != prevVP || s.scale != prevScale) {
			uiLocked := s.lockUI()
			s.cb.OnResize(s)
			s.unlockUI(uiLocked)
		}
	case driver.SurfaceRenew:
		if s.driver != nil {
			_ = s.driver.Renew()
			s.driverW, s.driverH, s.driverScale = 0, 0, 0
			s.resizeDriverIfNeeded(max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1), maxFloat32(s.scale, 1))
		}
		s.coldResumeNext = true
		s.markDirtyOnMain(content.DirtyLayout, probe.WakeResize)
	case driver.SurfaceShown:
		s.applyVisibility(true, now)
	case driver.SurfaceHidden:
		s.applyVisibility(false, now)
	case driver.SurfaceFocus, driver.SurfaceBlur:
		s.applyFocus(ev.Kind == driver.SurfaceFocus, now)
	case driver.AccessibilityOn:
		s.applyAccessibility(true, probe.WakeExplicit, true)
	case driver.AccessibilityOff:
		s.applyAccessibility(false, probe.WakeExplicit, true)
	case driver.SurfaceLowMemory:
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
	case driver.PointerMove, driver.PointerDown, driver.PointerUp:
		s.lastPointerX = float32(ev.X)
		s.lastPointerY = float32(ev.Y)
		s.hasPointerPos = true
	case driver.PointerLeave, driver.SurfaceBlur:
		s.hasPointerPos = false
	}

	out := driver.OutcomeIgnored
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
			s.SetCursor(res.Cursor)
		}
		var dirtyMark input.DirtyScope
		if res.LookChanged || res.ScrollHandled {
			dirtyMark |= content.DirtyMotion
		}
		if res.FocusChanged && s.AccessibilityOn() {
			dirtyMark |= content.DirtyAccess
		}
		if dirtyMark != 0 {
			s.markDirtyOnMain(dirtyMark, probe.WakeInput)
		}
		if ev.Kind == driver.PointerMove && hadRegions && !res.NeedsL2 {
			return driver.OutcomeHandled
		}
		if ev.Kind == driver.PointerDown && s.router.ModalDepth() > 0 && !res.HasHit && !res.NeedsL2 {
			return driver.OutcomeHandled
		}
		if ev.Kind == driver.PointerScroll && !res.NeedsL2 && (res.ScrollHandled || (s.router.ModalDepth() > 0 && !res.HasHit)) {
			return driver.OutcomeHandled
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
