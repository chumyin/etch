// Isolated L1 FLIP layout-transition subsystem for ChannelBank.
package rt

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/motion"
)

type flipEntry struct {
	key, parentKey uint64
	bounds         geom.RectF
	bindIdx        int
}

type activeFLIP struct {
	key, parentKey   uint64
	bindIdx          int
	springX, springY motion.SpringState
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
	spec := (motion.SpringSpec{Stiffness: 320, Damping: 32, Mass: 1}).ForDIP()
	if cb.HasFLIPSpec {
		spec = motion.SpringSpec{
			Stiffness: float64(cb.SpringStiffness), Damping: float64(cb.SpringDamping),
			Mass: float64(cb.SpringMass), SettleEps: float64(cb.SpringSettleEps), VelocityEps: float64(cb.SpringVelocityEps),
		}
		if spec.SettleEps <= 0 {
			spec = spec.ForDIP()
		}
	}
	for fi := range b.flips {
		if b.flips[fi].key == cb.FLIPKey {
			fl := &b.flips[fi]
			fl.bindIdx, fl.parentKey = bindIdx, cb.FLIPParentKey
			fl.springX.Value += float64(dx)
			fl.springY.Value += float64(dy)
			fl.springX.SetTarget(0, spec)
			fl.springY.SetTarget(0, spec)
			return
		}
	}
	if math.Abs(float64(dx)) > 0.5 || math.Abs(float64(dy)) > 0.5 {
		sx, sy := motion.NewSpringState(float64(dx), spec), motion.NewSpringState(float64(dy), spec)
		sx.SetTarget(0, spec)
		sy.SetTarget(0, spec)
		b.flips = append(b.flips, activeFLIP{key: cb.FLIPKey, parentKey: cb.FLIPParentKey, bindIdx: bindIdx, springX: sx, springY: sy})
	}
}

func (b *ChannelBank) finishFLIPInstallLocked(meta *SceneMeta) {
	kept := b.flips[:0]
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
		kept = append(kept, fl)
	}
	b.flips = kept
	b.flipPrev, b.flipCurr = b.flipCurr, b.flipPrev
}

func (b *ChannelBank) stepFLIPLocked(dtSec float64, reducedMotion bool) bool {
	stillActive := false
	for i := range b.flips {
		ax := b.flips[i].springX.Step(dtSec, reducedMotion)
		ay := b.flips[i].springY.Step(dtSec, reducedMotion)
		stillActive = stillActive || ax || ay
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
		b.xfFlipIdx[i], b.xfAnimating[i] = -1, false
	}
	for fi := range b.flips {
		if bi := b.flips[fi].bindIdx; bi >= 0 && bi < len(meta.ChannelBinds) {
			if slot := int(meta.ChannelBinds[bi].TargetSlot); slot > 0 && slot < len(b.xfFlipIdx) {
				b.xfFlipIdx[slot] = fi
			}
		}
	}
}

func (b *ChannelBank) compactSettledFLIPLocked(meta *SceneMeta, nXFs int) {
	kept := b.flips[:0]
	for _, fl := range b.flips {
		bi := fl.bindIdx
		if bi < 0 || bi >= len(meta.ChannelBinds) {
			continue
		}
		if slot := int(meta.ChannelBinds[bi].TargetSlot); slot <= 0 || slot >= nXFs {
			continue
		}
		if fl.springX.Active || fl.springY.Active || math.Abs(fl.springX.Value) > 1e-4 || math.Abs(fl.springY.Value) > 1e-4 {
			kept = append(kept, fl)
		}
	}
	b.flips = kept
}
