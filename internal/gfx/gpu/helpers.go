package gpu

import (
	"math"
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/internal/gfx/scene"
)

// TransformScale returns the column-axis scale magnitudes (sx, sy) and minimum isotropic scale
// derived from a 2D affine matrix.
func TransformScale(t scene.Transform2D) (sx, sy, rScale float32) {
	sx = float32(math.Hypot(float64(t[0]), float64(t[1])))
	sy = float32(math.Hypot(float64(t[2]), float64(t[3])))
	return sx, sy, min(sx, sy)
}

// FrameFenceTracker reports a renderer's in-flight submission state to PSORetirer.
// gen is odd while a frame is actively encoding before submission (0 or even when idle).
type FrameFenceTracker interface {
	FrameFenceState() (gen, submitted, completed uint64, alive bool)
}

type psoWait struct {
	r                FrameFenceTracker
	needGen, needFnc uint64
	latched          bool
}

type retiredPSO[T any] struct {
	val   T
	waits []psoWait
}

// PSORetirer defers releasing replaced device-shared pipelines until every live
// renderer has finished all frames that could reference them.
type PSORetirer[T any] struct {
	mu         sync.Mutex
	hasPending atomic.Bool
	renderers  map[FrameFenceTracker]struct{}
	retired    []retiredPSO[T]
}

func (p *PSORetirer[T]) Register(r FrameFenceTracker) {
	if p == nil || r == nil {
		return
	}
	p.mu.Lock()
	if p.renderers == nil {
		p.renderers = make(map[FrameFenceTracker]struct{}, 4)
	}
	p.renderers[r] = struct{}{}
	p.mu.Unlock()
}

func (p *PSORetirer[T]) Unregister(r FrameFenceTracker, release func(T)) {
	if p == nil || r == nil {
		return
	}
	p.mu.Lock()
	delete(p.renderers, r)
	p.drainLocked(false, release)
	p.mu.Unlock()
}

func (p *PSORetirer[T]) Retire(val T, release func(T)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	var waits []psoWait
	for r := range p.renderers {
		if gen, sub, comp, alive := r.FrameFenceState(); alive {
			if gen&1 != 0 {
				waits = append(waits, psoWait{r: r, needGen: gen})
			} else if sub > 0 && comp < sub {
				waits = append(waits, psoWait{r: r, needGen: gen, needFnc: sub, latched: true})
			}
		}
	}
	if len(waits) == 0 {
		p.mu.Unlock()
		release(val)
		return
	}
	p.retired = append(p.retired, retiredPSO[T]{val: val, waits: waits})
	p.hasPending.Store(true)
	p.mu.Unlock()
}

func (p *PSORetirer[T]) Drain(all bool, release func(T)) {
	if p == nil || (!all && !p.hasPending.Load()) {
		return
	}
	p.mu.Lock()
	p.drainLocked(all, release)
	p.mu.Unlock()
}

func (p *PSORetirer[T]) drainLocked(all bool, release func(T)) {
	kept := p.retired[:0]
	for _, rec := range p.retired {
		if all {
			release(rec.val)
			continue
		}
		rem := rec.waits[:0]
		for _, w := range rec.waits {
			if _, ok := p.renderers[w.r]; !ok {
				continue
			}
			gen, sub, comp, alive := w.r.FrameFenceState()
			if !alive {
				continue
			}
			if !w.latched {
				if gen <= w.needGen {
					rem = append(rem, w)
					continue
				}
				w.needFnc, w.latched = sub, true
			}
			if w.needFnc > 0 && comp < w.needFnc {
				rem = append(rem, w)
			}
		}
		if len(rem) == 0 {
			release(rec.val)
		} else {
			rec.waits = rem
			kept = append(kept, rec)
		}
	}
	clear(p.retired[len(kept):])
	p.retired = kept
	p.hasPending.Store(len(kept) > 0)
}
