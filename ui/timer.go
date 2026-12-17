package ui

import "time"

type scheduledTimerSlot struct {
	view     *View
	heapIdx  int
	delay    time.Duration
	interval time.Duration
	deadline time.Duration
	resetKey uint64
	fn       func()
	oneShot  bool
	fired    bool
	disposed bool
	inHeap   bool
}

func (s *scheduledTimerSlot) disarm() {
	if s == nil {
		return
	}
	v := s.view
	if v == nil {
		s.delay, s.interval, s.deadline, s.fn, s.fired = 0, 0, 0, nil, false
		return
	}
	v.timersMu.Lock()
	v.removeTimerHeapLocked(s)
	s.delay, s.interval, s.deadline, s.fn, s.fired = 0, 0, 0, nil, false
	v.armTimerSchedulerLocked()
	v.timersMu.Unlock()
}

func (s *scheduledTimerSlot) Dispose() {
	if s == nil {
		return
	}
	v := s.view
	if v == nil {
		s.disposed = true
		s.fn = nil
		return
	}
	v.timersMu.Lock()
	s.disposed = true
	v.removeTimerHeapLocked(s)
	s.delay, s.interval, s.deadline, s.fn, s.fired = 0, 0, 0, nil, false
	v.armTimerSchedulerLocked()
	v.timersMu.Unlock()
}

func (s *scheduledTimerSlot) sync(active bool, v *View, resetKey uint64, delay, repeat time.Duration, oneShot bool, fn func()) {
	if !active || fn == nil || v == nil || v.detached.Load() {
		s.disarm()
		return
	}
	if s.view != nil && s.view != v {
		s.disarm()
	}
	v.timersMu.Lock()
	s.view = v
	s.disposed = false
	s.oneShot = oneShot
	s.fn = fn
	if oneShot && s.fired && s.delay == delay && s.resetKey == resetKey {
		v.timersMu.Unlock()
		return
	}
	needArm := !s.inHeap || s.delay != delay || s.interval != repeat || s.resetKey != resetKey || (oneShot && s.fired) || s.deadline == 0
	if needArm {
		now := v.currentTimerNowLocked()
		s.delay, s.interval, s.deadline, s.resetKey, s.fired = delay, repeat, now+delay, resetKey, false
		if s.inHeap {
			v.siftUpTimerLocked(s.heapIdx)
			v.siftDownTimerLocked(s.heapIdx)
		} else {
			s.heapIdx = len(v.timerHeap)
			s.inHeap = true
			v.timerHeap = append(v.timerHeap, s)
			v.siftUpTimerLocked(s.heapIdx)
		}
		v.armTimerSchedulerLocked()
	}
	v.timersMu.Unlock()
}

func (v *View) currentTimerNowLocked() time.Duration {
	now := time.Duration(v.nowNS.Load())
	if v.surf != nil && v.surf.HasConn() {
		if wall := time.Since(v.baseTime); wall > now {
			now = wall
		}
	}
	return now
}

func (v *View) siftUpTimerLocked(idx int) {
	h := v.timerHeap
	item := h[idx]
	for idx > 0 {
		parent := (idx - 1) >> 1
		if h[parent].deadline <= item.deadline {
			break
		}
		h[idx] = h[parent]
		h[idx].heapIdx = idx
		idx = parent
	}
	h[idx] = item
	item.heapIdx = idx
}

func (v *View) siftDownTimerLocked(idx int) {
	h := v.timerHeap
	n := len(h)
	item := h[idx]
	for {
		left := idx*2 + 1
		if left >= n {
			break
		}
		smallest := left
		if right := left + 1; right < n && h[right].deadline < h[left].deadline {
			smallest = right
		}
		if item.deadline <= h[smallest].deadline {
			break
		}
		h[idx] = h[smallest]
		h[idx].heapIdx = idx
		idx = smallest
	}
	h[idx] = item
	item.heapIdx = idx
}

func (v *View) removeTimerHeapLocked(s *scheduledTimerSlot) {
	if !s.inHeap {
		return
	}
	idx := s.heapIdx
	last := len(v.timerHeap) - 1
	if idx < 0 || idx > last || v.timerHeap[idx] != s {
		s.inHeap, s.heapIdx = false, -1
		return
	}
	if idx != last {
		v.timerHeap[idx] = v.timerHeap[last]
		v.timerHeap[idx].heapIdx = idx
	}
	v.timerHeap[last] = nil
	v.timerHeap = v.timerHeap[:last]
	if idx != last {
		v.siftUpTimerLocked(idx)
		v.siftDownTimerLocked(idx)
	}
	s.inHeap, s.heapIdx = false, -1
}

func (v *View) armTimerScheduler() {
	if v == nil {
		return
	}
	v.timersMu.Lock()
	v.armTimerSchedulerLocked()
	v.timersMu.Unlock()
}

func (v *View) armTimerSchedulerLocked() {
	if v.osTimer != nil {
		v.osTimer.Stop()
		v.osTimer = nil
	}
	if v.detached.Load() || v.surf == nil || !v.surf.HasConn() || len(v.timerHeap) == 0 {
		return
	}
	now := v.currentTimerNowLocked()
	wait := max(v.timerHeap[0].deadline-now, 0)
	v.timerGen++
	gen := v.timerGen
	v.osTimer = time.AfterFunc(wait, func() {
		if v.detached.Load() {
			return
		}
		v.Post(func() {
			v.timersMu.Lock()
			match := gen == v.timerGen && !v.detached.Load()
			nowWall := v.currentTimerNowLocked()
			v.timersMu.Unlock()
			if match {
				v.advanceTimers(nowWall)
			}
		})
	})
}

func (v *View) stopTimers() {
	if v == nil {
		return
	}
	v.timersMu.Lock()
	v.timerGen++
	if v.osTimer != nil {
		v.osTimer.Stop()
		v.osTimer = nil
	}
	for _, s := range v.timerHeap {
		s.inHeap = false
		s.heapIdx = -1
		s.disposed = true
	}
	clear(v.timerHeap)
	v.timerHeap = v.timerHeap[:0]
	v.timersMu.Unlock()
}

func (v *View) advanceTimers(now time.Duration) {
	if v == nil || v.detached.Load() {
		return
	}
	var cbs [8]func()
	cbList := cbs[:0]

	v.timersMu.Lock()
	now = v.advanceClock(now)
	for len(v.timerHeap) > 0 {
		top := v.timerHeap[0]
		if top.disposed || top.fn == nil {
			v.removeTimerHeapLocked(top)
			continue
		}
		if now < top.deadline {
			break
		}
		cbList = append(cbList, top.fn)
		if top.oneShot || top.interval <= 0 {
			top.fired = true
			v.removeTimerHeapLocked(top)
		} else {
			// Cap periodic catch-up to 1 tick per advanceTimers call, jumping deadline cleanly past now.
			steps := (now-top.deadline)/top.interval + 1
			top.deadline += steps * top.interval
			v.siftDownTimerLocked(0)
		}
	}
	v.armTimerSchedulerLocked()
	v.timersMu.Unlock()

	for _, cb := range cbList {
		cb()
	}
}

// Every invokes onTick repeatedly via the single-timer View scheduler while active is true.
func Every(c *Ctx, active bool, interval time.Duration, onTick func()) {
	if c == nil {
		return
	}
	slot := Use(c, func() *scheduledTimerSlot { return &scheduledTimerSlot{heapIdx: -1} })
	if !active || interval <= 0 || onTick == nil {
		slot.disarm()
		return
	}
	slot.sync(true, c.v, 0, interval, interval, false, onTick)
}

// After invokes onDone once after delay via the single-timer View scheduler while active is true.
// Pass an optional key to re-arm the timer whenever key or delay changes.
func After(c *Ctx, active bool, delay time.Duration, onDone func(), key ...uint64) {
	if c == nil {
		return
	}
	var resetKey uint64
	if len(key) > 0 {
		resetKey = key[0]
	}
	slot := Use(c, func() *scheduledTimerSlot { return &scheduledTimerSlot{heapIdx: -1} })
	if !active || onDone == nil {
		slot.disarm()
		return
	}
	slot.sync(true, c.v, resetKey, max(delay, 0), 0, true, onDone)
}

// WakeAfter schedules the current reactive scope to rebuild once after delay
// without pumping intermediate frames. Unlike After, WakeAfter does not
// consume a positional hook slot and may be called conditionally or multiple
// times within a single scope build (the earliest requested deadline wins).
func (c *Ctx) WakeAfter(delay time.Duration) {
	if c == nil || c.v == nil || c.curScope == 0 || int(c.curScope) >= len(c.v.scopes) {
		return
	}
	if delay <= 0 {
		c.RequestFrame()
		return
	}
	ss := &c.v.scopes[c.curScope]
	if !ss.hasWakeDelay || delay < ss.wakeDelay {
		ss.wakeDelay = delay
		ss.hasWakeDelay = true
	}
}

func (v *View) syncScopeWakeTimer(scID scopeID) {
	if v == nil || int(scID) >= len(v.scopes) {
		return
	}
	ss := &v.scopes[scID]
	if !ss.hasWakeDelay {
		if ss.wakeSlot != nil {
			ss.wakeSlot.disarm()
		}
		return
	}
	if ss.wakeSlot == nil {
		ss.wakeSlot = &scheduledTimerSlot{heapIdx: -1}
	}
	slot := ss.wakeSlot
	v.timersMu.Lock()
	now := v.currentTimerNowLocked()
	wantDeadline := now + ss.wakeDelay
	slot.view = v
	slot.disposed = false
	slot.oneShot = true
	slot.fired = false
	slot.delay = ss.wakeDelay
	slot.interval = 0
	slot.deadline = wantDeadline
	if slot.fn == nil {
		slot.fn = func() {
			if v.detached.Load() {
				return
			}
			v.markScopeDirtyFlag(scID)
			v.markBuildDirty()
		}
	}
	if slot.inHeap {
		v.siftUpTimerLocked(slot.heapIdx)
		v.siftDownTimerLocked(slot.heapIdx)
	} else {
		slot.heapIdx = len(v.timerHeap)
		slot.inHeap = true
		v.timerHeap = append(v.timerHeap, slot)
		v.siftUpTimerLocked(slot.heapIdx)
	}
	v.armTimerSchedulerLocked()
	v.timersMu.Unlock()
}
