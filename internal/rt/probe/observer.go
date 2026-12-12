package probe

import (
	"slices"
	"sync"
)

// EventObserver receives live, post-unlock telemetry callbacks whenever events
// are recorded on a Recorder. Mask elevates the effective telemetry Mask while
// the observer is registered without mutating Recorder's explicit local mask.
type EventObserver struct {
	Mask    Mask
	OnFrame func(FrameRecord)
	OnInput func(InputRecord)
	OnScope func(ScopeAttribution)
}

type registeredObserver struct {
	id  uint64
	obs EventObserver
}

type observerSnapshot struct {
	frame []func(FrameRecord)
	input []func(InputRecord)
	scope []func(ScopeAttribution)
}

// Observe attaches obs to r and returns an idempotent unregister callback.
// When no observers are registered, event dispatch performs a single atomic load
// with zero allocations or mutex acquisitions.
func (r *Recorder) Observe(obs EventObserver) func() {
	if r == nil || (obs.Mask == MaskOff && obs.OnFrame == nil && obs.OnInput == nil && obs.OnScope == nil) {
		return func() {}
	}
	r.obsMu.Lock()
	r.obsNextID++
	id := r.obsNextID
	r.obsList = append(r.obsList, registeredObserver{id: id, obs: obs})
	r.rebuildObserversLocked()
	r.obsMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.obsMu.Lock()
			for i := range r.obsList {
				if r.obsList[i].id == id {
					r.obsList = slices.Delete(r.obsList, i, i+1)
					break
				}
			}
			r.rebuildObserversLocked()
			r.obsMu.Unlock()
		})
	}
}

// HasObservers reports whether any live event observers are registered on r.
func (r *Recorder) HasObservers() bool {
	return r != nil && r.obs.Load() != nil
}

func (r *Recorder) hasFrameObservers() bool {
	if r == nil {
		return false
	}
	snap := r.obs.Load()
	return snap != nil && len(snap.frame) > 0
}

func (r *Recorder) hasInputObservers() bool {
	if r == nil {
		return false
	}
	snap := r.obs.Load()
	return snap != nil && len(snap.input) > 0
}

func (r *Recorder) hasScopeObservers() bool {
	if r == nil {
		return false
	}
	snap := r.obs.Load()
	return snap != nil && len(snap.scope) > 0
}

func (r *Recorder) rebuildObserversLocked() {
	if len(r.obsList) == 0 {
		r.obsMask.Store(uint32(MaskOff))
		r.obs.Store(nil)
		return
	}
	var mask Mask
	var frameFns []func(FrameRecord)
	var inputFns []func(InputRecord)
	var scopeFns []func(ScopeAttribution)
	for i := range r.obsList {
		o := r.obsList[i].obs
		mask |= o.Mask
		if o.OnFrame != nil {
			frameFns = append(frameFns, o.OnFrame)
		}
		if o.OnInput != nil {
			inputFns = append(inputFns, o.OnInput)
		}
		if o.OnScope != nil {
			scopeFns = append(scopeFns, o.OnScope)
		}
	}
	r.obsMask.Store(uint32(mask))
	if len(frameFns) == 0 && len(inputFns) == 0 && len(scopeFns) == 0 {
		r.obs.Store(nil)
		return
	}
	r.obs.Store(&observerSnapshot{
		frame: frameFns,
		input: inputFns,
		scope: scopeFns,
	})
}

func (r *Recorder) notifyFrame(rec FrameRecord) {
	if r == nil {
		return
	}
	snap := r.obs.Load()
	if snap == nil {
		return
	}
	for _, fn := range snap.frame {
		fn(rec)
	}
}

func (r *Recorder) notifyInput(rec InputRecord) {
	if r == nil {
		return
	}
	snap := r.obs.Load()
	if snap == nil {
		return
	}
	for _, fn := range snap.input {
		fn(rec)
	}
}

func (r *Recorder) notifyScope(attr ScopeAttribution) {
	if r == nil {
		return
	}
	snap := r.obs.Load()
	if snap == nil {
		return
	}
	for _, fn := range snap.scope {
		fn(attr)
	}
}
