// Isolated L1 FLIP layout-transition subsystem for ChannelBank.
package rt

import (
	"math"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/motion"
)

type flipEntry struct {
	key, parentKey uint64
	bounds         geom.RectF
	bindIdx        int
}

type activeFLIP struct {
	key, parentKey                     uint64
	bindIdx                            int
	springX, springY, springW, springH motion.SpringState
}

func (b *ChannelBank) findActiveFLIP(key uint64) *activeFLIP {
	for i := range b.flips {
		if b.flips[i].key == key {
			return &b.flips[i]
		}
	}
	return nil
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
	flags := cb.FLIPFlags
	if flags == 0 {
		flags = FLIPFlagPosition
	}
	var dx, dy, dw, dh float32
	if flags&FLIPFlagPosition != 0 {
		dx, dy = float32(prev.bounds.X-relRect.X), float32(prev.bounds.Y-relRect.Y)
	}
	if flags&FLIPFlagSize != 0 {
		dw, dh = float32(prev.bounds.W-relRect.W), float32(prev.bounds.H-relRect.H)
	}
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
	if fl := b.findActiveFLIP(cb.FLIPKey); fl != nil {
		fl.bindIdx, fl.parentKey = bindIdx, cb.FLIPParentKey
		retarget := func(sp *motion.SpringState, d float32) { sp.OffsetValue(float64(d)); sp.SetTarget(0, spec) }
		retarget(&fl.springX, dx)
		retarget(&fl.springY, dy)
		retarget(&fl.springW, dw)
		retarget(&fl.springH, dh)
		return
	}
	if math.Abs(float64(dx)) > 0.5 || math.Abs(float64(dy)) > 0.5 || math.Abs(float64(dw)) > 0.5 || math.Abs(float64(dh)) > 0.5 {
		mk := func(d float32) motion.SpringState {
			sp := motion.NewSpringState(float64(d), spec)
			sp.SetTarget(0, spec)
			return sp
		}
		b.flips = append(b.flips, activeFLIP{key: cb.FLIPKey, parentKey: cb.FLIPParentKey, bindIdx: bindIdx, springX: mk(dx), springY: mk(dy), springW: mk(dw), springH: mk(dh)})
	}
}

func (b *ChannelBank) finishFLIPInstallLocked(meta *SceneMeta) {
	kept := b.flips[:0]
	for _, fl := range b.flips {
		entry, ok := b.flipCurr[fl.key]
		if !ok || entry.bindIdx < 0 || entry.bindIdx >= len(meta.ChannelBinds) {
			continue
		}
		if cb := &meta.ChannelBinds[entry.bindIdx]; cb.TargetKind != TargetTransform2D || cb.TargetSlot == 0 || cb.FLIPKey != fl.key {
			continue
		}
		fl.bindIdx = entry.bindIdx
		kept = append(kept, fl)
	}
	b.flips = kept
	b.flipPrev, b.flipCurr = b.flipCurr, b.flipPrev
}

func (b *ChannelBank) stepFLIPLocked(dt time.Duration, reducedMotion bool) bool {
	stillActive := false
	for i := range b.flips {
		fl := &b.flips[i]
		fl.springX.Step(dt, reducedMotion)
		fl.springY.Step(dt, reducedMotion)
		fl.springW.Step(dt, reducedMotion)
		fl.springH.Step(dt, reducedMotion)
		stillActive = stillActive || fl.springX.Active() || fl.springY.Active() || fl.springW.Active() || fl.springH.Active()
	}
	return stillActive
}

func (b *ChannelBank) prepareXFFlipIdxLocked(meta *SceneMeta, nXFs int) {
	if cap(b.xfFlipIdx) < nXFs {
		b.xfFlipIdx = make([]int, nXFs)
	}
	if cap(b.xfAnimating) < nXFs {
		b.xfAnimating = make([]bool, nXFs)
	}
	b.xfFlipIdx, b.xfAnimating = b.xfFlipIdx[:nXFs], b.xfAnimating[:nXFs]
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
		if fl.bindIdx < 0 || fl.bindIdx >= len(meta.ChannelBinds) {
			continue
		}
		if slot := int(meta.ChannelBinds[fl.bindIdx].TargetSlot); slot <= 0 || slot >= nXFs {
			continue
		}
		if fl.springX.Active() || fl.springY.Active() || fl.springW.Active() || fl.springH.Active() ||
			math.Abs(fl.springX.Value()) > 1e-4 || math.Abs(fl.springY.Value()) > 1e-4 ||
			math.Abs(fl.springW.Value()) > 1e-4 || math.Abs(fl.springH.Value()) > 1e-4 {
			kept = append(kept, fl)
		}
	}
	b.flips = kept
}
