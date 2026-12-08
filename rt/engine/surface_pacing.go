package engine

import (
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"time"
)

const residencyTimerSlack = 100 * time.Millisecond

// Post schedules fn onto the UI/host main thread associated with s.
func (s *Surface) Post(fn func()) bool {
	if s == nil || fn == nil || s.detached.Load() {
		return false
	}
	if post := s.postFn(); post != nil {
		post(fn)
		return true
	}
	return false
}

// MarkDirty marks scoped dirty bits on s thread-safely and schedules one frame if needed.
// MarkDirty marks scope bits dirty and schedules a frame on the main thread when
// idle. While a frame is actively rendering, use RequestNextFrame for work that
// must survive the current frame's post-commit dirty drain.
func (s *Surface) MarkDirty(scope input.DirtyScope) {
	s.markDirtyWithWake(scope, probe.WakeDirty, false)
}

// MarkDirtyWithSource behaves like MarkDirty while tagging the wakeup with
// source (e.g. a callsite or custom owner label) when idle.
func (s *Surface) MarkDirtyWithSource(scope input.DirtyScope, source string) {
	if s == nil || scope == content.DirtyNone || s.detached.Load() {
		return
	}
	if source != "" {
		s.recordWakeSource(source)
	}
	s.markDirtyWithWake(scope, probe.WakeDirty, false)
}

func (s *Surface) setEvalTimerSource(src string) {
	if s == nil {
		return
	}
	s.wakeSrcMu.Lock()
	s.evalTimerSrc = src
	if src != "" || s.pendingWakeSrc != "" {
		s.hasWakeSrc.Store(true)
	} else {
		s.hasWakeSrc.Store(false)
	}
	s.wakeSrcMu.Unlock()
}

func (s *Surface) recordWakeSource(src string) {
	if s == nil || src == "" {
		return
	}
	s.wakeSrcMu.Lock()
	if s.pendingWakeSrc == "" {
		s.pendingWakeSrc = src
		s.hasWakeSrc.Store(true)
	}
	s.wakeSrcMu.Unlock()
}

func (s *Surface) captureEvalTimerWakeSource() {
	if s == nil || !s.hasWakeSrc.Load() {
		return
	}
	s.wakeSrcMu.Lock()
	if s.pendingWakeSrc == "" && s.evalTimerSrc != "" {
		s.pendingWakeSrc = s.evalTimerSrc
		s.hasWakeSrc.Store(true)
	}
	s.wakeSrcMu.Unlock()
}

func (s *Surface) consumeWakeSource() string {
	if s == nil || !s.hasWakeSrc.Load() {
		return ""
	}
	s.wakeSrcMu.Lock()
	src := s.pendingWakeSrc
	s.pendingWakeSrc = ""
	s.hasWakeSrc.Store(s.evalTimerSrc != "")
	s.wakeSrcMu.Unlock()
	return src
}

// RequestNextFrame queues dirty scope bits for the next frame without being
// cleared by the active frame's post-commit dirty drain.
func (s *Surface) RequestNextFrame(scope input.DirtyScope) {
	if s == nil || scope == content.DirtyNone || s.detached.Load() {
		return
	}
	if !s.inRenderFrame.Load() {
		s.MarkDirty(scope)
		return
	}
	for {
		old := s.nextFrameDirty.Load()
		next := old | uint32(scope)
		if next == old || s.nextFrameDirty.CompareAndSwap(old, next) {
			break
		}
	}
}

func (s *Surface) markDirtyOnMain(scope content.DirtyScope, reason probe.WakeReason) {
	s.markDirtyWithWake(scope, reason, true)
}

func (s *Surface) hasDirty() bool {
	if c := s.conn.Load(); c != nil {
		return c.Dirty() != content.DirtyNone || s.dirtyBits.Load() != 0
	}
	return s.dirtyBits.Load() != 0
}

func (s *Surface) markDirtyWithWake(scope content.DirtyScope, reason probe.WakeReason, onMain bool) {
	if s == nil || scope == content.DirtyNone || s.detached.Load() {
		return
	}
	for {
		old := s.dirtyBits.Load()
		next := old | uint32(scope)
		if next == old || s.dirtyBits.CompareAndSwap(old, next) {
			break
		}
	}
	s.wakeReason.CompareAndSwap(uint32(probe.WakeNone), uint32(reason))
	if s.hasWakeSrc.Load() {
		s.captureEvalTimerWakeSource()
	}
	if s.inRenderFrame.Load() {
		return
	}
	if onMain {
		s.requestFrameOnMain(reason)
		return
	}
	if postFn := s.postFn(); postFn != nil {
		if !s.framePosted.Swap(true) {
			postFn(s.postFrameFn)
		}
		return
	}
	s.requestFrameOnMain(reason)
}

func (s *Surface) postRequestFrame() {
	s.framePosted.Store(false)
	if s.detached.Load() {
		return
	}
	if s.hasDirty() || s.wakeReason.Load() != uint32(probe.WakeNone) {
		reason := probe.WakeReason(s.wakeReason.Load())
		if reason == probe.WakeNone {
			reason = probe.WakeDirty
		}
		s.requestFrameOnMain(reason)
	}
}

func (s *Surface) wakeDrawableReady() {
	if s.detached.Load() {
		return
	}
	if !s.drawableWaitPosted.CompareAndSwap(false, true) {
		return
	}
	if postFn := s.postFn(); postFn != nil {
		postFn(s.postDrawableFn)
		return
	}
	s.callFrameNow()
}

func (s *Surface) callFrameNow() {
	s.drawableWaitPosted.Store(false)
	if s.detached.Load() {
		return
	}
	if h := s.host(); h != nil {
		h.FrameNow()
	}
}

// RequestFrame asks the attached RenderHost for the next frame on the main thread,
// coalescing duplicate requests until the next SurfaceFrame executes.
func (s *Surface) RequestFrame(reason probe.WakeReason) {
	if s == nil {
		return
	}
	s.requestFrameOnMain(reason)
}

func (s *Surface) syncHostFrameRate(fps float64) {
	if s == nil {
		return
	}
	if fps < 0 {
		fps = 0
	}
	if fps == s.lastTargetFPS {
		return
	}
	s.lastTargetFPS = fps
	if h := s.host(); h != nil {
		h.SetFrameRate(fps)
	}
}

func (s *Surface) cancelAmbientTimer() {
	if s == nil {
		return
	}
	s.ambientSleeping.Store(false)
	if id := TimerID(s.ambientTimerID.Swap(0)); id != 0 {
		s.CancelTimer(id)
	}
}

func (s *Surface) wakeAmbientMotion() {
	s.ambientTimerID.Store(0)
	s.ambientSleeping.Store(false)
	if s.detached.Load() {
		return
	}
	if s.hasDirty() {
		s.requestFrameOnMain(probe.WakeDirty)
		return
	}
	if s.activeMotionCountL1() > 0 {
		s.requestFrameOnMain(probe.WakeMotion)
	}
}

func (s *Surface) armAmbientTimer(name string, delay, animNow time.Duration) {
	s.cancelAmbientTimer()
	if s == nil || s.detached.Load() || s.timerStopped.Load() {
		return
	}
	if s.motion != nil {
		locked := s.LockL1()
		s.motion.AnchorSleep(animNow)
		s.UnlockL1(locked)
	}
	if delay < time.Millisecond {
		delay = time.Millisecond
	}
	s.ambientSleeping.Store(true)
	id := s.AddNamedTimer(name, delay, 0, s.wakeAmbientMotion)
	if id == 0 {
		s.ambientSleeping.Store(false)
		return
	}
	s.ambientTimerID.Store(uint64(id))
	if s.detached.Load() || s.timerStopped.Load() {
		if prev := TimerID(s.ambientTimerID.Swap(0)); prev != 0 {
			s.CancelTimer(prev)
		}
		s.ambientSleeping.Store(false)
	}
}

// NeedsFrame reports whether s has a pending frame request, dirty state, or active full-rate motion.
func (s *Surface) NeedsFrame() bool {
	if s == nil || s.detached.Load() {
		return false
	}
	return s.frameRequested.Load() || s.hasDirty() || s.nextFrameDirty.Load() != 0 ||
		(!s.overlaysActive.Load() && !s.ambientSleeping.Load() && s.activeMotionCountL1() > 0)
}

func (s *Surface) requestFrameOnMain(reason probe.WakeReason) {
	if s.detached.Load() || s.inRenderFrame.Load() {
		return
	}
	s.cancelAmbientTimer()
	if s.frameRequested.Swap(true) {
		return
	}
	s.wakeReason.CompareAndSwap(uint32(probe.WakeNone), uint32(reason))
	if s.hasWakeSrc.Load() {
		s.captureEvalTimerWakeSource()
	}
	host := s.host()
	if host == nil {
		t := s.target.Load()
		if t == nil {
			s.frameRequested.Store(false)
			return
		}
		if t.OnRequestFrame != nil {
			t.OnRequestFrame()
		}
		return
	}
	now := s.nowFn()
	if pm := s.probeMask(); pm != probe.MaskOff {
		s.rt.Probe.NoteWakeupReason(reason)
	}
	urgency := s.pacer.Request(now)
	host.RequestFrame(urgency)
}

func (s *Surface) restoreDirty(dirty content.DirtyScope) {
	if dirty == 0 || s.detached.Load() {
		return
	}
	for {
		old := s.dirtyBits.Load()
		next := old | uint32(dirty)
		if next == old || s.dirtyBits.CompareAndSwap(old, next) {
			break
		}
	}
}

func (s *Surface) drainDirty() content.DirtyScope {
	d := content.DirtyScope(s.dirtyBits.Swap(0))
	if c := s.conn.Load(); c != nil {
		d |= c.DrainDirty()
	}
	return d
}

func (s *Surface) drainDirtyMask(mask content.DirtyScope) content.DirtyScope {
	if mask == content.DirtyNone {
		return content.DirtyNone
	}
	var d content.DirtyScope
	for {
		old := s.dirtyBits.Load()
		hit := old & uint32(mask)
		if hit == 0 {
			break
		}
		if s.dirtyBits.CompareAndSwap(old, old&^uint32(mask)) {
			d |= content.DirtyScope(hit)
			break
		}
	}
	if c := s.conn.Load(); c != nil {
		d |= c.DrainDirtyMask(mask)
	}
	return d
}

// NoteScopeRebuilt records a retained scope rebuild on the current frame when Probe is enabled.
func (s *Surface) NoteScopeRebuilt(scopeID uint32, reason probe.AttributionReason) {
	pm := s.probeMask()
	if pm == probe.MaskOff {
		return
	}
	s.frameRebuiltScopes.Add(1)
	if pm&probe.MaskAttribution != 0 {
		s.rt.Probe.RecordScope(s.frameSeq.Load(), scopeID, reason)
	}
}

// ProbeEnabled reports whether any probe telemetry bit is active on s.
func (s *Surface) ProbeEnabled() bool {
	return s != nil && s.probeMask() != probe.MaskOff
}

// AddLayoutSubCounters records visited layout node and cold text shaping counters for the current frame.
func (s *Surface) AddLayoutSubCounters(nodesVisited, textShapesCold uint32, textShapeNS int64) {
	if s == nil || s.probeMask() == probe.MaskOff {
		return
	}
	if nodesVisited > 0 {
		s.frameLayoutNodes.Add(nodesVisited)
	}
	if textShapesCold > 0 {
		s.frameTextShapesCold.Add(textShapesCold)
	}
	if textShapeNS > 0 {
		s.frameTextShapeNS.Add(textShapeNS)
	}
}

// AddCommitSubCounters records visited commit node and cold text shaping counters for the current frame.
func (s *Surface) AddCommitSubCounters(nodesVisited, textShapesCold uint32, textShapeNS int64) {
	if s == nil || s.probeMask() == probe.MaskOff {
		return
	}
	if nodesVisited > 0 {
		s.frameCommitNodes.Add(nodesVisited)
	}
	if textShapesCold > 0 {
		s.frameTextShapesCold.Add(textShapesCold)
	}
	if textShapeNS > 0 {
		s.frameTextShapeNS.Add(textShapeNS)
	}
}

// MarkScopeDirty marks scopeID dirty from any goroutine and schedules a DirtyTree frame.
func (s *Surface) MarkScopeDirty(scopeID uint32) {
	if s == nil || s.detached.Load() || scopeID == 0 {
		return
	}
	s.scopeMu.Lock()
	s.pendingScopes.Mark(scopeID)
	s.scopeMu.Unlock()
	s.pendingWakeScope.CompareAndSwap(0, scopeID)
	s.MarkDirty(input.DirtyTree)
}

// TakeScopeDirty clears and reports whether scopeID has a pending dirty bit.
func (s *Surface) TakeScopeDirty(scopeID uint32) bool {
	if s == nil || s.detached.Load() || scopeID == 0 {
		return false
	}
	s.scopeMu.Lock()
	taken := s.pendingScopes.Take(scopeID)
	s.scopeMu.Unlock()
	if !taken && s.bindings != nil {
		taken = s.bindings.Scopes.Take(scopeID)
	}
	return taken
}

// DrainDirtyScopes merges goroutine-pending dirty scopes and L1 Watch*-dirtied
// binding scopes into dst[:0] in ascending order with zero steady-state allocations.
func (s *Surface) DrainDirtyScopes(dst []uint32) []uint32 {
	if s == nil {
		return dst[:0]
	}
	var merged *binding.ScopeSet
	if s.bindings != nil {
		merged = &s.bindings.Scopes
	}
	s.scopeMu.Lock()
	if s.pendingScopes.HasDirty() {
		if merged != nil {
			out := s.pendingScopes.Drain(dst)
			s.scopeMu.Unlock()
			for _, id := range out {
				merged.Mark(id)
			}
			return merged.Drain(out[:0])
		}
		out := s.pendingScopes.Drain(dst)
		s.scopeMu.Unlock()
		return out
	}
	s.scopeMu.Unlock()
	if merged != nil {
		return merged.Drain(dst)
	}
	return dst[:0]
}

// ResidencyTier returns s's latest observed ResidencyTier safely from any goroutine.
func (s *Surface) ResidencyTier() gpu.ResidencyTier {
	if s == nil {
		return gpu.ResidencyLowMemory
	}
	return gpu.ResidencyTier(s.resTier.Load())
}

// SetResidency applies an explicit geom.ResidencyTier to a Surface and its driver/runtime.
func (s *Surface) SetResidency(tier gpu.ResidencyTier) {
	if s == nil || s.detached.Load() {
		return
	}
	s.applyResidency(tier, true)
}

func (s *Surface) applyResidency(tier driver.ResidencyTier, syncRuntime bool) {
	s.resTier.Store(uint32(tier))
	if host := s.host(); host != nil {
		host.SetResidency(tier)
	}
	if s.driver != nil {
		s.driver.SetResidency(tier)
	}
	if syncRuntime && s.rt != nil {
		s.rt.SyncResidency()
	}
	if tier >= gpu.ResidencyTier1B {
		if cb := s.cb.OnResidency; cb != nil && !s.detached.Load() {
			if !s.inRenderFrame.Load() && s.uiMu.TryLock() {
				cb(s, tier)
				s.uiMu.Unlock()
			} else {
				s.storePendingResidencyTrim(tier)
			}
		}
	}
}

func (s *Surface) storePendingResidencyTrim(tier gpu.ResidencyTier) {
	want := uint32(tier)
	for {
		cur := s.pendingResidencyTrim.Load()
		if cur >= want {
			return
		}
		if s.pendingResidencyTrim.CompareAndSwap(cur, want) {
			return
		}
	}
}

func (s *Surface) flushPendingResidencyTrimLocked() {
	p := s.pendingResidencyTrim.Swap(0)
	if p == 0 || s.detached.Load() {
		return
	}
	if cb := s.cb.OnResidency; cb != nil {
		cb(s, gpu.ResidencyTier(p))
	}
}

func (s *Surface) onResidencyTimer(gen uint64) {
	if s.timerStopped.Load() || s.detached.Load() {
		return
	}
	s.timerMu.Lock()
	if s.timerStopped.Load() || !s.timerActive || gen != s.timerGen {
		s.timerMu.Unlock()
		return
	}
	s.timerActive = false
	s.timerMu.Unlock()
	if post := s.postFn(); post != nil {
		post(s.evalResidencyFn)
	}
}

func (s *Surface) scheduleResidencyTimer(nextCheck time.Duration) {
	if s.noResTimer || s.timerStopped.Load() || s.detached.Load() {
		return
	}
	ith, useHostTimer := s.host().(driver.IdleTimerHost)
	s.timerMu.Lock()
	if s.timerStopped.Load() || s.detached.Load() {
		s.timerMu.Unlock()
		return
	}
	if nextCheck <= 0 {
		if s.timerActive {
			if s.resTimer != nil && !s.resTimer.Stop() {
				s.timerGen++
				s.resTimer = nil
			}
			s.timerActive = false
			s.timerMu.Unlock()
			if useHostTimer {
				ith.CancelIdleTimer()
			}
			return
		}
		s.timerMu.Unlock()
		return
	}
	deadline := s.nowFn() + nextCheck
	if s.timerActive && (s.resTimer != nil || useHostTimer) {
		delta := deadline - s.resDeadline
		if delta < 0 {
			delta = -delta
		}
		if delta < residencyTimerSlack {
			s.timerMu.Unlock()
			return
		}
		if s.resTimer != nil && !s.resTimer.Stop() {
			// Previous timer already fired and its callback may still be waiting on timerMu.
			// Supersede it with a fresh generation so the stale callback is ignored.
			s.timerGen++
			s.resTimer = nil
		}
	}
	s.resDeadline = deadline
	s.timerActive = true
	if useHostTimer {
		if s.resTimer != nil {
			if !s.resTimer.Stop() {
				s.timerGen++
			}
			s.resTimer = nil
		}
		s.timerMu.Unlock()
		ith.ScheduleIdleTimer(nextCheck, s.hostIdleTimerFn)
		return
	}
	if s.resTimer == nil {
		gen := s.timerGen
		s.resTimer = time.AfterFunc(nextCheck, func() { s.onResidencyTimer(gen) })
	} else {
		s.resTimer.Reset(nextCheck)
	}
	s.timerMu.Unlock()
}

func (s *Surface) onHostIdleTimer() {
	if s.timerStopped.Load() || s.detached.Load() {
		return
	}
	s.timerMu.Lock()
	s.timerActive = false
	s.timerMu.Unlock()
	s.EvalResidency()
}

// EvalResidency evaluates scheduled idle/hidden residency transitions using s.nowFn().
func (s *Surface) EvalResidency() gpu.ResidencyTier {
	if s == nil || s.detached.Load() {
		return s.ResidencyTier()
	}
	tier, nextCheck, changed := s.residency.Eval(s.nowFn())
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
	return tier
}

// MemoryWarning drops caches under OS memory pressure immediately.
func (s *Surface) MemoryWarning() {
	if s == nil {
		return
	}
	s.setMemoryWarning(true)
}

func (s *Surface) setMemoryWarning(syncRuntime bool) {
	if s == nil || s.detached.Load() {
		return
	}
	tier, nextCheck, changed := s.residency.SetLowMemory(true, s.nowFn())
	if changed {
		s.applyResidency(tier, syncRuntime)
	}
	s.scheduleResidencyTimer(nextCheck)
}

// ClearMemoryWarning exits low-memory pressure state cleanly.
func (s *Surface) ClearMemoryWarning() {
	if s == nil || s.detached.Load() {
		return
	}
	tier, nextCheck, changed := s.residency.SetLowMemory(false, s.nowFn())
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
}
