package engine

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/input"
)

type mockIdleTimerHost struct {
	scheduleCount int
	cancelCount   int
	lastDelay     time.Duration
	lastFn        func()
}

func (m *mockIdleTimerHost) Caps() driver.HostCaps                    { return 0 }
func (m *mockIdleTimerHost) Native() driver.SurfaceNative             { return driver.SurfaceNative{} }
func (m *mockIdleTimerHost) Size() (float64, float64, float64)        { return 32, 32, 1 }
func (m *mockIdleTimerHost) RefreshRate() float64                     { return 60 }
func (m *mockIdleTimerHost) Occluded() bool                           { return false }
func (m *mockIdleTimerHost) WideGamut() bool                          { return false }
func (m *mockIdleTimerHost) ShowsMaterial() bool                      { return false }
func (m *mockIdleTimerHost) RequestFrame(driver.FrameUrgency)         {}
func (m *mockIdleTimerHost) FrameNow()                                {}
func (m *mockIdleTimerHost) SetFrameRate(float64)                     {}
func (m *mockIdleTimerHost) SetResidency(driver.ResidencyTier)        {}
func (m *mockIdleTimerHost) SetBackground(driver.Color)               {}
func (m *mockIdleTimerHost) SetOpaque(bool)                           {}
func (m *mockIdleTimerHost) FirstFrame()                              {}
func (m *mockIdleTimerHost) PresentPixels([]byte, int, int, int)      {}

func (m *mockIdleTimerHost) ScheduleIdleTimer(delay time.Duration, fn func()) {
	m.scheduleCount++
	m.lastDelay = delay
	m.lastFn = fn
}

func (m *mockIdleTimerHost) CancelIdleTimer() {
	m.cancelCount++
	m.lastFn = nil
}

func TestSurfaceIdleTimerHostReschedulesEarlyFireAndCancelsOnDetach(t *testing.T) {
	t.Parallel()
	rt := NewRuntime(RuntimeOptions{Backend: "software"})
	defer rt.Close()

	var nowNS atomic.Int64
	nowNS.Store(int64(time.Second))

	mh := &mockIdleTimerHost{}
	s := NewSurface(SurfaceOptions{
		Runtime: rt,
		Now:     func() time.Duration { return time.Duration(nowNS.Load()) },
	})
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  32,
		InitialHeight: 32,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, Focused: true},
		host:          mh,
	})

	if mh.scheduleCount != 1 {
		t.Fatalf("ScheduleIdleTimer count = %d, want 1", mh.scheduleCount)
	}
	if mh.lastDelay != 2500*time.Millisecond {
		t.Fatalf("first ScheduleIdleTimer delay = %v, want 2.5s", mh.lastDelay)
	}
	if mh.lastFn == nil {
		t.Fatal("ScheduleIdleTimer received nil callback")
	}
	s.timerMu.Lock()
	resTimer := s.resTimer
	timerActive := s.timerActive
	s.timerMu.Unlock()
	if resTimer != nil {
		t.Fatal("expected Go resTimer == nil when host implements driver.IdleTimerHost")
	}
	if !timerActive {
		t.Fatal("expected timerActive == true after ScheduleIdleTimer")
	}

	// Simulate host timer firing 50ms early (within residencyTimerSlack = 100ms).
	// onHostIdleTimer must clear timerActive so EvalResidency re-arms instead of stalling.
	nowNS.Add(int64(2450 * time.Millisecond))
	earlyFn := mh.lastFn
	earlyFn()

	if got := s.ResidencyTier(); got != gpu.ResidencyActive {
		t.Fatalf("tier after early fire = %v, want ResidencyActive", got)
	}
	if mh.scheduleCount != 2 {
		t.Fatalf("ScheduleIdleTimer count after early fire = %d, want 2", mh.scheduleCount)
	}
	if mh.lastDelay != 50*time.Millisecond {
		t.Fatalf("re-armed ScheduleIdleTimer delay = %v, want 50ms", mh.lastDelay)
	}

	// Fire remaining 50ms -> transitions to Tier1A and arms Tier1B timer.
	nowNS.Add(int64(50 * time.Millisecond))
	mh.lastFn()
	if got := s.ResidencyTier(); got != gpu.ResidencyTier1A {
		t.Fatalf("tier at deadline = %v, want ResidencyTier1A", got)
	}
	if mh.scheduleCount != 3 {
		t.Fatalf("ScheduleIdleTimer count at Tier1A = %d, want 3", mh.scheduleCount)
	}

	// Detach must cancel the host idle timer.
	s.Detach()
	if mh.cancelCount == 0 {
		t.Fatal("expected Surface.Detach to call CancelIdleTimer on IdleTimerHost")
	}
}
