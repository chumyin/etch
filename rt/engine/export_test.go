package engine

import (
	"time"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe"
)

func SurfaceHasConnForTest(s *Surface) bool {
	return s.attachedConn() != nil
}

func SurfaceScheduleResidencyTimerForTest(s *Surface, nextCheck time.Duration) {
	s.scheduleResidencyTimer(nextCheck)
}

func SurfaceOnResidencyTimerForTest(s *Surface, gen uint64) {
	s.onResidencyTimer(gen)
}

func SurfaceResidencyTimerStateForTest(s *Surface) (gen uint64, active bool) {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	return s.timerGen, s.timerActive
}

func SurfaceBumpResidencyTimerGenForTest(s *Surface) uint64 {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	s.timerGen++
	return s.timerGen
}

func SurfaceApplyAccessibilityForTest(s *Surface, on bool, wake probe.WakeReason, notify bool) {
	s.applyAccessibility(on, wake, notify)
}

func SetSurfaceTargetInputForTest(t *SurfaceTarget, inp driver.SurfaceInput) {
	t.input = inp
}

func AccessSyncPendingNotificationsForTest(a *AccessSync) (announces, alerts int) {
	return len(a.announces), len(a.alerts)
}

func AccessSyncDesiredCountsForTest(a *AccessSync) (orderLen, desiredLen int) {
	return len(a.desiredOrder), len(a.desired)
}

func AccessSyncDirtyForTest(a *AccessSync) bool {
	return a.dirty
}

func SetAccessSyncDirtyForTest(a *AccessSync, dirty bool) {
	a.dirty = dirty
}
