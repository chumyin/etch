// Isolated L1 FLIP layout-transition subsystem for ChannelBank.
//
// Invariants:
//   - Pure L1 position delta interpolation: detects layout-origin changes between
//     consecutive SceneMeta installs for TargetTransform2D binds sharing the same
//     (FLIPKey, FLIPParentKey) without invoking L2 callbacks.
//   - Instant / resize cancellation: FLIPInstant or surface layout resizes immediately
//     drop active FLIP springs so stale deltas are never replayed.
//   - Slot-order compaction: active FLIPs map into xfFlipIdx during topological
//     transform evaluation and compact in a separate forward pass.
package rt

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/motion"
)

type flipEntry struct {
	key       uint64
	parentKey uint64
	bounds    geom.RectF
	bindIdx   int
}

type activeFLIP struct {
	key       uint64
	parentKey uint64
	bindIdx   int
	springX   motion.SpringState
	springY   motion.SpringState
}

func removeActiveFLIP(flips []activeFLIP, key uint64) []activeFLIP {
	kept := flips[:0]
	for _, fl := range flips {
		if fl.key != key {
			kept = append(kept, fl)
		}
	}
	return kept
}

func (b *ChannelBank) beginFLIPInstallLocked(resized bool) {
	if resized {
		b.flips = b.flips[:0]
	}
	clear(b.flipCurr)
}

func (b *ChannelBank) recordFLIPBindLocked(cb *ChannelBind, bindIdx int, resized bool) {
	relRect := cb.FLIPRelRect
	if relRect.W <= 0 && relRect.H <= 0 {
		relRect = cb.Bounds
	}
	b.flipCurr[cb.FLIPKey] = flipEntry{key: cb.FLIPKey, parentKey: cb.FLIPParentKey, bounds: relRect, bindIdx: bindIdx}
	if (cb.HasFLIPSpec && cb.FLIPInstant) || resized {
		b.flips = removeActiveFLIP(b.flips, cb.FLIPKey)
		return
	}
	prev, ok := b.flipPrev[cb.FLIPKey]
	if !ok || prev.parentKey != cb.FLIPParentKey {
		return
	}
	dx, dy := float32(prev.bounds.X-relRect.X), float32(prev.bounds.Y-relRect.Y)
	spec := motion.SpringSpec{Stiffness: 320, Damping: 32, Mass: 1}
	if cb.HasFLIPSpec {
		spec = motion.SpringSpec{
			Stiffness: float64(cb.SpringStiffness),
			Damping:   float64(cb.SpringDamping),
			Mass:      float64(cb.SpringMass),
		}
	}
	for fi := range b.flips {
		if b.flips[fi].key == cb.FLIPKey {
			fl := &b.flips[fi]
			fl.bindIdx = bindIdx
			fl.parentKey = cb.FLIPParentKey
			fl.springX.Value += float64(dx)
			fl.springY.Value += float64(dy)
			fl.springX.SetTarget(0, spec)
			fl.springY.SetTarget(0, spec)
			return
		}
	}
	if math.Abs(float64(dx)) > 0.5 || math.Abs(float64(dy)) > 0.5 {
		sx := motion.NewSpringState(float64(dx), spec)
		sx.SetTarget(0, spec)
		sy := motion.NewSpringState(float64(dy), spec)
		sy.SetTarget(0, spec)
		b.flips = append(b.flips, activeFLIP{key: cb.FLIPKey, parentKey: cb.FLIPParentKey, bindIdx: bindIdx, springX: sx, springY: sy})
	}
}

func (b *ChannelBank) finishFLIPInstallLocked(meta *SceneMeta) {
	keptFlips := b.flips[:0]
	for _, fl := range b.flips {
		entry, ok := b.flipCurr[fl.key]
		if !ok || entry.bindIdx < 0 || entry.bindIdx >= len(meta.ChannelBinds) {
			continue
		}
		cb := &meta.ChannelBinds[entry.bindIdx]
		if cb.TargetKind != TargetTransform2D || cb.TargetSlot == 0 || cb.FLIPKey != fl.key {
			continue
		}
		fl.bindIdx = entry.bindIdx
		keptFlips = append(keptFlips, fl)
	}
	b.flips = keptFlips
	b.flipPrev, b.flipCurr = b.flipCurr, b.flipPrev
}

func (b *ChannelBank) stepFLIPLocked(dtSec float64, reducedMotion bool) bool {
	stillActive := false
	for i := range b.flips {
		ax := b.flips[i].springX.Step(dtSec, reducedMotion)
		ay := b.flips[i].springY.Step(dtSec, reducedMotion)
		if ax || ay {
			stillActive = true
		}
	}
	return stillActive
}

func (b *ChannelBank) prepareXFFlipIdxLocked(meta *SceneMeta, nXFs int) {
	if cap(b.xfFlipIdx) < nXFs {
		b.xfFlipIdx = make([]int, nXFs)
	} else {
		b.xfFlipIdx = b.xfFlipIdx[:nXFs]
	}
	if cap(b.xfAnimating) < nXFs {
		b.xfAnimating = make([]bool, nXFs)
	} else {
		b.xfAnimating = b.xfAnimating[:nXFs]
	}
	for i := range b.xfFlipIdx {
		b.xfFlipIdx[i] = -1
		b.xfAnimating[i] = false
	}
	for fi := range b.flips {
		bi := b.flips[fi].bindIdx
		if bi >= 0 && bi < len(meta.ChannelBinds) {
			if slot := int(meta.ChannelBinds[bi].TargetSlot); slot > 0 && slot < len(b.xfFlipIdx) {
				b.xfFlipIdx[slot] = fi
			}
		}
	}
}

func (b *ChannelBank) compactSettledFLIPLocked(meta *SceneMeta, nXFs int) {
	// Compact settled/out-of-range FLIPs in a separate forward sweep so slot-order
	// traversal above never aliases or overwrites unvisited b.flips entries.
	keptFlips := b.flips[:0]
	for _, fl := range b.flips {
		bi := fl.bindIdx
		if bi < 0 || bi >= len(meta.ChannelBinds) {
			continue
		}
		if slot := int(meta.ChannelBinds[bi].TargetSlot); slot <= 0 || slot >= nXFs {
			continue
		}
		if fl.springX.Active || fl.springY.Active || math.Abs(fl.springX.Value) > 1e-4 || math.Abs(fl.springY.Value) > 1e-4 {
			keptFlips = append(keptFlips, fl)
		}
	}
	b.flips = keptFlips
}
