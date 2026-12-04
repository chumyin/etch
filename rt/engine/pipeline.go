package engine

import (
	"sync"

	"github.com/ekesti/etch/internal/os/content"
)

// AsyncPipeline reports whether s decouples UI build/layout onto an
// asynchronous background worker while keeping L1 input, motion stepping,
// binding flushes, and GPU frame encoding non-blocking on the render thread.
func (s *Surface) AsyncPipeline() bool {
	return s != nil && s.asyncPipeline.Load()
}

// SetAsyncPipeline enables or disables the double-buffered async UI/Render
// pipeline. Disabling flushes and stops any active background UI worker before
// returning.
func (s *Surface) SetAsyncPipeline(enabled bool) {
	if s == nil {
		return
	}
	if enabled {
		if s.detached.Load() {
			return
		}
		s.pipeMu.Lock()
		if !s.detached.Load() {
			s.startPipelineLocked()
			s.asyncPipeline.Store(true)
		}
		s.pipeMu.Unlock()
		return
	}
	s.stopPipeline()
}

// LockL1 acquires the Surface's L1 scene/binding/motion lock when AsyncPipeline
// is enabled, returning whether a lock was taken so callers can unconditionally
// pass the token to UnlockL1.
func (s *Surface) LockL1() bool {
	if s == nil || !s.asyncPipeline.Load() {
		return false
	}
	s.l1Mu.Lock()
	return true
}

// UnlockL1 releases the L1 lock previously acquired by LockL1.
func (s *Surface) UnlockL1(locked bool) {
	if locked {
		s.l1Mu.Unlock()
	}
}

func (s *Surface) lockUI() bool {
	if s == nil || !s.asyncPipeline.Load() {
		return false
	}
	s.uiMu.Lock()
	return true
}

func (s *Surface) unlockUI(locked bool) {
	if locked {
		s.uiMu.Unlock()
	}
}

// FlushPipeline blocks until any pending or in-flight async UI build/layout pass
// finishes and its commit-dirty state is queued back onto s.
func (s *Surface) FlushPipeline() {
	if s == nil || !s.asyncPipeline.Load() {
		return
	}
	s.pipeMu.Lock()
	for s.pipeRunning && !s.pipeStopping && (s.pipePendingDirty != 0 || s.pipeWorking) {
		s.pipeCond.Wait()
	}
	s.pipeMu.Unlock()
}

func (s *Surface) startPipelineLocked() {
	if s.pipeCond == nil {
		s.pipeCond = sync.NewCond(&s.pipeMu)
	}
	s.pipeStopping = false
	if s.pipeRunning {
		return
	}
	s.pipeRunning = true
	s.pipeWg.Add(1)
	go s.uiWorkerLoop()
}

func (s *Surface) stopPipeline() {
	if s == nil {
		return
	}
	s.pipeMu.Lock()
	if s.pipeCond == nil {
		s.pipeCond = sync.NewCond(&s.pipeMu)
	}
	if !s.pipeRunning {
		s.pipePendingDirty = 0
		s.pipeWorking = false
		s.pipeStopping = false
		s.pipeMu.Unlock()
		s.asyncPipeline.Store(false)
		return
	}
	for s.pipePendingDirty != 0 || s.pipeWorking {
		if s.pipeStopping {
			break
		}
		s.pipeCond.Wait()
	}
	s.pipeStopping = true
	s.pipeCond.Broadcast()
	s.pipeMu.Unlock()

	s.pipeWg.Wait()

	s.pipeMu.Lock()
	s.pipeRunning = false
	s.pipeStopping = false
	s.pipePendingDirty = 0
	s.pipeWorking = false
	s.pipeMu.Unlock()
	s.asyncPipeline.Store(false)
}

func (s *Surface) enqueueAsyncBuild(dirty content.DirtyScope) {
	if s == nil || dirty == 0 || s.detached.Load() {
		return
	}
	s.pipeMu.Lock()
	if s.pipeRunning && !s.pipeStopping {
		s.pipePendingDirty |= dirty
		s.pipeCond.Signal()
	}
	s.pipeMu.Unlock()
}

func (s *Surface) uiWorkerLoop() {
	defer s.pipeWg.Done()
	for {
		s.pipeMu.Lock()
		for s.pipePendingDirty == 0 && !s.pipeStopping {
			s.pipeCond.Wait()
		}
		if s.pipeStopping {
			s.pipePendingDirty = 0
			s.pipeWorking = false
			s.pipeCond.Broadcast()
			s.pipeMu.Unlock()
			return
		}
		dirty := s.pipePendingDirty
		s.pipePendingDirty = 0
		s.pipeWorking = true
		s.pipeMu.Unlock()

		if !s.detached.Load() {
			s.uiMu.Lock()
			if !s.detached.Load() {
				s.runBuildLayoutPhase(&dirty, false, nil)
			}
			s.uiMu.Unlock()
			if !s.detached.Load() {
				commitDirty := (dirty &^ (content.DirtyTree | content.DirtyLayout)) | content.DirtyPaint
				s.MarkDirty(commitDirty)
			}
		}

		s.pipeMu.Lock()
		s.pipeWorking = false
		s.pipeCond.Broadcast()
		s.pipeMu.Unlock()
	}
}
