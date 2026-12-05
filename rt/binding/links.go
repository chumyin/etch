package binding

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

// LinkTargetKind identifies which GPU field a Tier-2 Link drives.
type LinkTargetKind uint8

const (
	LinkLayerDX LinkTargetKind = iota
	LinkLayerDY
	LinkLayerScale
	LinkLayerRot
	LinkLayerOpacity
	LinkLayerClipW
	LinkLayerClipH
	LinkParamAlpha
	LinkParamScalar0
	LinkParamScalar1
	LinkParamScalar2
	LinkParamScalar3
	LinkLayerScaleX
	LinkLayerScaleY
	LinkLayerClipRadius
)

const (
	linkLayerBitDX uint16 = 1 << iota
	linkLayerBitDY
	linkLayerBitScale
	linkLayerBitRot
	linkLayerBitAlpha
	linkLayerBitClipW
	linkLayerBitClipH
	linkLayerBitActive
	linkLayerBitScaleX
	linkLayerBitScaleY
	linkLayerBitClipRadius
	linkLayerBitActiveSubpixel
)

const (
	linkParamBitAlpha uint8 = 1 << iota
	linkParamBitScalar0
	linkParamBitScalar1
	linkParamBitScalar2
	linkParamBitScalar3
	linkParamBitActive
)

// LinkSpec maps a scalar Motion track, Look channel, ScalarID, or ExprID through
// [InMin..InMax] -> [OutMin..OutMax] (or direct identity when Expr != 0 and InMin == InMax)
// directly onto a GPU slot.
type LinkSpec struct {
	Motion      motion.TrackID
	Look        LookID
	Channel     LookChannel
	Scalar      ScalarID
	Expr        ExprID
	TargetKind  LinkTargetKind
	LayerBind   LayerBindingID
	ColorBind   ColorBindingID
	TargetParam scene.ParamID
	InMin       float32
	InMax       float32
	OutMin      float32
	OutMax      float32
	Clamp       bool
	// KeepSnapped keeps LayerInMotion cleared for transform links (such as
	// scroll-driven sticky pinning) so text stays pixel-snapped in lockstep with
	// its parent layer.
	KeepSnapped bool
}

type linkSlot struct {
	alive      bool
	dirty      bool
	lastActive bool
	targetGen  uint32
	spec       LinkSpec
	last       float32
	lastSrc    float32
}

func (t *Table) attachLinkDeps(id LinkID, spec LinkSpec) uint32 {
	var targGen uint32
	if spec.LayerBind != 0 && int(spec.LayerBind) < len(t.layers) && t.layers[spec.LayerBind].alive {
		targGen = t.layers[spec.LayerBind].gen
		t.layers[spec.LayerBind].links = appendUniqueID(t.layers[spec.LayerBind].links, id)
	} else if spec.ColorBind != 0 && int(spec.ColorBind) < len(t.colors) && t.colors[spec.ColorBind].alive {
		targGen = t.colors[spec.ColorBind].gen
		t.colors[spec.ColorBind].links = appendUniqueID(t.colors[spec.ColorBind].links, id)
	} else if pid := int(spec.TargetParam); pid > 0 {
		if pid >= len(t.paramLinkTargets) {
			grow := make([][]LinkID, pid+1)
			copy(grow, t.paramLinkTargets)
			t.paramLinkTargets = grow
		}
		t.paramLinkTargets[pid] = appendUniqueID(t.paramLinkTargets[pid], id)
	}
	if spec.Motion.IsValid() {
		t.motionLinks = appendUniqueID(t.motionLinks, id)
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.linkDeps = appendUniqueID(l.linkDeps, id)
	}
	if _, scSlot := t.scalarSlotFor(spec.Scalar); scSlot != nil {
		scSlot.linkDeps = appendUniqueID(scSlot.linkDeps, id)
	}
	if _, ex := t.exprSlotFor(spec.Expr); ex != nil {
		t.addExprEdgeUnique(&ex.outLinkHead, uint32(id))
	}
	return targGen
}

func (t *Table) detachLinkDeps(id LinkID, lk *linkSlot) {
	if _, l := t.lookSlotFor(lk.spec.Look); l != nil {
		l.linkDeps = swapRemoveID(l.linkDeps, id)
	}
	if _, scSlot := t.scalarSlotFor(lk.spec.Scalar); scSlot != nil {
		scSlot.linkDeps = swapRemoveID(scSlot.linkDeps, id)
	}
	if _, ex := t.exprSlotFor(lk.spec.Expr); ex != nil {
		t.removeExprEdge(&ex.outLinkHead, uint32(id))
	}
	if lk.spec.Motion.IsValid() {
		t.motionLinks = swapRemoveID(t.motionLinks, id)
	}
	if lk.lastActive {
		t.activeLinks = swapRemoveID(t.activeLinks, id)
	}
	if lk.spec.LayerBind != 0 && int(lk.spec.LayerBind) < len(t.layers) &&
		t.layers[lk.spec.LayerBind].alive && t.layers[lk.spec.LayerBind].gen == lk.targetGen {
		lb := lk.spec.LayerBind
		t.layers[lb].links = swapRemoveID(t.layers[lb].links, id)
		t.dirtyLinkLayers = appendUniqueID(t.dirtyLinkLayers, lb)
		t.markLayerDirty(lb)
	} else if lk.spec.ColorBind != 0 && int(lk.spec.ColorBind) < len(t.colors) &&
		t.colors[lk.spec.ColorBind].alive && t.colors[lk.spec.ColorBind].gen == lk.targetGen {
		cb := lk.spec.ColorBind
		t.colors[cb].links = swapRemoveID(t.colors[cb].links, id)
		t.dirtyLinkColors = appendUniqueID(t.dirtyLinkColors, cb)
		t.markColorDirty(cb)
	} else if pid := int(lk.spec.TargetParam); pid > 0 && pid < len(t.paramLinkTargets) {
		t.paramLinkTargets[pid] = swapRemoveID(t.paramLinkTargets[pid], id)
		t.dirtyLinkParams = appendUniqueID(t.dirtyLinkParams, lk.spec.TargetParam)
	}
}

// AddLink registers a Tier-2 declarative range-mapped link.
func (t *Table) AddLink(spec LinkSpec) LinkID {
	var id LinkID
	if n := len(t.freeLinks); n > 0 {
		id = t.freeLinks[n-1]
		t.freeLinks = t.freeLinks[:n-1]
	} else {
		id = LinkID(len(t.links))
		t.links = append(t.links, linkSlot{})
	}
	targGen := t.attachLinkDeps(id, spec)
	t.links[id] = linkSlot{alive: true, targetGen: targGen, spec: spec}
	t.markLinkDirty(id)
	return id
}

// SetLink updates Link id in place, re-wiring old/new reverse dependencies cleanly.
func (t *Table) SetLink(id LinkID, spec LinkSpec) bool {
	if id == 0 || int(id) >= len(t.links) || !t.links[id].alive {
		return false
	}
	lk := &t.links[id]
	if lk.spec == spec {
		return true
	}
	t.detachLinkDeps(id, lk)
	targGen := t.attachLinkDeps(id, spec)
	*lk = linkSlot{alive: true, targetGen: targGen, spec: spec}
	t.markLinkDirty(id)
	return true
}

// FreeLink releases id and recomputes only its target's link accumulators on the next Flush.
func (t *Table) FreeLink(id LinkID) {
	if id == 0 || int(id) >= len(t.links) || !t.links[id].alive {
		return
	}
	lk := &t.links[id]
	t.detachLinkDeps(id, lk)
	*lk = linkSlot{}
	t.freeLinks = append(t.freeLinks, id)
}

func (t *Table) resetLinkLayer(lb LayerBindingID) {
	if int(lb) < len(t.linkHasLayer) {
		t.linkHasLayer[lb] = 0
		t.linkDX[lb] = 0
		t.linkDY[lb] = 0
		t.linkScale[lb] = 1
		t.linkScaleX[lb] = 1
		t.linkScaleY[lb] = 1
		t.linkRot[lb] = 0
		t.linkAlpha[lb] = 1
		t.linkClipW[lb] = 0
		t.linkClipH[lb] = 0
		t.linkClipRadius[lb] = 0
	}
}

func (t *Table) resetLinkColor(cb ColorBindingID) {
	if int(cb) < len(t.linkHasParam) {
		t.linkHasParam[cb] = 0
		t.linkParamAlpha[cb] = 1
		t.linkParamScalar[cb] = [4]float32{}
	}
}

func (t *Table) prepareLinkScratch() {
	nL := len(t.layers)
	oldL := len(t.linkHasLayer)
	if nL > cap(t.linkHasLayer) {
		growF := func(prev []float32, fill float32) []float32 {
			dst := make([]float32, nL)
			copy(dst, prev)
			for i := oldL; i < nL; i++ {
				dst[i] = fill
			}
			return dst
		}
		t.linkDX = growF(t.linkDX, 0)
		t.linkDY = growF(t.linkDY, 0)
		t.linkScale = growF(t.linkScale, 1)
		t.linkScaleX = growF(t.linkScaleX, 1)
		t.linkScaleY = growF(t.linkScaleY, 1)
		t.linkRot = growF(t.linkRot, 0)
		t.linkAlpha = growF(t.linkAlpha, 1)
		t.linkClipW = growF(t.linkClipW, 0)
		t.linkClipH = growF(t.linkClipH, 0)
		t.linkClipRadius = growF(t.linkClipRadius, 0)
		has := make([]uint16, nL)
		copy(has, t.linkHasLayer)
		t.linkHasLayer = has
		ep := make([]uint64, nL)
		copy(ep, t.linkLayerEvalEpoch)
		t.linkLayerEvalEpoch = ep
	} else if nL > oldL {
		t.linkDX = t.linkDX[:nL]
		t.linkDY = t.linkDY[:nL]
		t.linkScale = t.linkScale[:nL]
		t.linkScaleX = t.linkScaleX[:nL]
		t.linkScaleY = t.linkScaleY[:nL]
		t.linkRot = t.linkRot[:nL]
		t.linkAlpha = t.linkAlpha[:nL]
		t.linkClipW = t.linkClipW[:nL]
		t.linkClipH = t.linkClipH[:nL]
		t.linkClipRadius = t.linkClipRadius[:nL]
		t.linkHasLayer = t.linkHasLayer[:nL]
		t.linkLayerEvalEpoch = t.linkLayerEvalEpoch[:nL]
		clear(t.linkDX[oldL:])
		clear(t.linkDY[oldL:])
		clear(t.linkRot[oldL:])
		clear(t.linkClipW[oldL:])
		clear(t.linkClipH[oldL:])
		clear(t.linkClipRadius[oldL:])
		clear(t.linkHasLayer[oldL:])
		clear(t.linkLayerEvalEpoch[oldL:])
		for i := oldL; i < nL; i++ {
			t.linkScale[i] = 1
			t.linkScaleX[i] = 1
			t.linkScaleY[i] = 1
			t.linkAlpha[i] = 1
		}
	}
	nC := len(t.colors)
	oldC := len(t.linkHasParam)
	if nC > cap(t.linkHasParam) {
		sc := make([][4]float32, nC)
		copy(sc, t.linkParamScalar)
		t.linkParamScalar = sc
		al := make([]float32, nC)
		copy(al, t.linkParamAlpha)
		for i := oldC; i < nC; i++ {
			al[i] = 1
		}
		t.linkParamAlpha = al
		hp := make([]uint8, nC)
		copy(hp, t.linkHasParam)
		t.linkHasParam = hp
		ep := make([]uint64, nC)
		copy(ep, t.linkColorEvalEpoch)
		t.linkColorEvalEpoch = ep
	} else if nC > oldC {
		t.linkParamScalar = t.linkParamScalar[:nC]
		t.linkParamAlpha = t.linkParamAlpha[:nC]
		t.linkHasParam = t.linkHasParam[:nC]
		t.linkColorEvalEpoch = t.linkColorEvalEpoch[:nC]
		clear(t.linkParamScalar[oldC:])
		clear(t.linkHasParam[oldC:])
		clear(t.linkColorEvalEpoch[oldC:])
		for i := oldC; i < nC; i++ {
			t.linkParamAlpha[i] = 1
		}
	}
	nP := len(t.paramLinkTargets)
	oldP := len(t.linkParamTargetEvalEpoch)
	if nP > cap(t.linkParamTargetEvalEpoch) {
		ep := make([]uint64, nP)
		copy(ep, t.linkParamTargetEvalEpoch)
		t.linkParamTargetEvalEpoch = ep
		ps := make([][4]float32, nP)
		copy(ps, t.paramLinkScalars)
		t.paramLinkScalars = ps
	} else if nP > oldP {
		t.linkParamTargetEvalEpoch = t.linkParamTargetEvalEpoch[:nP]
		t.paramLinkScalars = t.paramLinkScalars[:nP]
		clear(t.linkParamTargetEvalEpoch[oldP:])
		clear(t.paramLinkScalars[oldP:])
	}
}

func (t *Table) evalLinkValue(mot *motion.Manager, lk *linkSlot) (out float32, srcActive, changed bool) {
	wasDirty := lk.dirty
	lk.dirty = false
	srcVal := float32(0)
	hasExpr := lk.spec.Expr != 0
	if hasExpr {
		srcVal, srcActive = t.exprValueAndActive(lk.spec.Expr)
	} else if lk.spec.Motion.IsValid() && mot != nil {
		srcVal, _ = mot.Value(lk.spec.Motion)
		srcActive = mot.IsActive(lk.spec.Motion)
	} else if lk.spec.Scalar != 0 {
		if _, scSlot := t.scalarSlotFor(lk.spec.Scalar); scSlot != nil {
			srcVal = scSlot.value
			srcActive = scSlot.active
		}
	} else if _, look := t.lookSlotFor(lk.spec.Look); look != nil {
		if int(lk.spec.Channel) < len(look.weights) {
			srcVal = look.weights[lk.spec.Channel]
		}
		srcActive = look.active
	}
	lk.lastSrc = srcVal
	span := lk.spec.InMax - lk.spec.InMin
	if hasExpr && span == 0 {
		out = srcVal
		if lk.spec.Clamp {
			out = clamp01f(out)
		}
	} else {
		norm := float32(0)
		if span != 0 {
			norm = (srcVal - lk.spec.InMin) / span
		}
		if lk.spec.Clamp {
			norm = clamp01f(norm)
		}
		out = lk.spec.OutMin + (lk.spec.OutMax-lk.spec.OutMin)*norm
	}
	changed = out != lk.last || srcActive != lk.lastActive || wasDirty
	lk.last = out
	lk.lastActive = srcActive
	return out, srcActive, changed
}

func (t *Table) flushLinks(sc *scene.Scene, mot *motion.Manager) (paramChanged bool) {
	t.prepareLinkScratch()
	t.evalLinkLayers = t.evalLinkLayers[:0]
	t.evalLinkColors = t.evalLinkColors[:0]
	t.evalLinkParams = t.evalLinkParams[:0]

	enqueueLink := func(id LinkID) {
		if int(id) >= len(t.links) || !t.links[id].alive {
			return
		}
		lk := &t.links[id]
		if lb := lk.spec.LayerBind; lb != 0 && int(lb) < len(t.layers) &&
			t.layers[lb].alive && t.layers[lb].gen == lk.targetGen &&
			t.linkLayerEvalEpoch[lb] != t.flushEpoch {
			t.linkLayerEvalEpoch[lb] = t.flushEpoch
			t.evalLinkLayers = append(t.evalLinkLayers, lb)
		} else if cb := lk.spec.ColorBind; cb != 0 && int(cb) < len(t.colors) &&
			t.colors[cb].alive && t.colors[cb].gen == lk.targetGen &&
			t.linkColorEvalEpoch[cb] != t.flushEpoch {
			t.linkColorEvalEpoch[cb] = t.flushEpoch
			t.evalLinkColors = append(t.evalLinkColors, cb)
		} else if pid := lk.spec.TargetParam; pid != 0 && int(pid) < len(t.linkParamTargetEvalEpoch) &&
			t.linkParamTargetEvalEpoch[pid] != t.flushEpoch {
			t.linkParamTargetEvalEpoch[pid] = t.flushEpoch
			t.evalLinkParams = append(t.evalLinkParams, pid)
		}
	}
	for _, id := range t.dirtyLinks {
		enqueueLink(id)
	}
	for _, id := range t.activeLinks {
		enqueueLink(id)
	}
	for _, lb := range t.dirtyLinkLayers {
		if lb != 0 && int(lb) < len(t.layers) && t.layers[lb].alive && t.linkLayerEvalEpoch[lb] != t.flushEpoch {
			t.linkLayerEvalEpoch[lb] = t.flushEpoch
			t.evalLinkLayers = append(t.evalLinkLayers, lb)
		}
	}
	for _, cb := range t.dirtyLinkColors {
		if cb != 0 && int(cb) < len(t.colors) && t.colors[cb].alive && t.linkColorEvalEpoch[cb] != t.flushEpoch {
			t.linkColorEvalEpoch[cb] = t.flushEpoch
			t.evalLinkColors = append(t.evalLinkColors, cb)
		}
	}
	for _, pid := range t.dirtyLinkParams {
		if pid != 0 && int(pid) < len(t.linkParamTargetEvalEpoch) && t.linkParamTargetEvalEpoch[pid] != t.flushEpoch {
			t.linkParamTargetEvalEpoch[pid] = t.flushEpoch
			t.evalLinkParams = append(t.evalLinkParams, pid)
		}
	}
	t.dirtyLinks = t.dirtyLinks[:0]
	t.activeLinks = t.activeLinks[:0]
	t.dirtyLinkLayers = t.dirtyLinkLayers[:0]
	t.dirtyLinkColors = t.dirtyLinkColors[:0]
	t.dirtyLinkParams = t.dirtyLinkParams[:0]

	for _, lb := range t.evalLinkLayers {
		t.resetLinkLayer(lb)
		slot := &t.layers[lb]
		targetDirty := false
		for _, id := range slot.links {
			lk := &t.links[id]
			if !lk.alive {
				continue
			}
			out, srcActive, changed := t.evalLinkValue(mot, lk)
			if changed {
				targetDirty = true
			}
			if srcActive {
				t.activeLinks = append(t.activeLinks, id)
				t.linkHasLayer[lb] |= linkLayerBitActive
			}
			switch lk.spec.TargetKind {
			case LinkLayerDX:
				t.linkHasLayer[lb] |= linkLayerBitDX
				t.linkDX[lb] += out
				if srcActive && !lk.spec.KeepSnapped {
					t.linkHasLayer[lb] |= linkLayerBitActiveSubpixel
				}
			case LinkLayerDY:
				t.linkHasLayer[lb] |= linkLayerBitDY
				t.linkDY[lb] += out
				if srcActive && !lk.spec.KeepSnapped {
					t.linkHasLayer[lb] |= linkLayerBitActiveSubpixel
				}
			case LinkLayerScale:
				t.linkHasLayer[lb] |= linkLayerBitScale
				t.linkScale[lb] *= out
				if srcActive && !lk.spec.KeepSnapped {
					t.linkHasLayer[lb] |= linkLayerBitActiveSubpixel
				}
			case LinkLayerScaleX:
				t.linkHasLayer[lb] |= linkLayerBitScaleX
				t.linkScaleX[lb] *= out
				if srcActive && !lk.spec.KeepSnapped {
					t.linkHasLayer[lb] |= linkLayerBitActiveSubpixel
				}
			case LinkLayerScaleY:
				t.linkHasLayer[lb] |= linkLayerBitScaleY
				t.linkScaleY[lb] *= out
				if srcActive && !lk.spec.KeepSnapped {
					t.linkHasLayer[lb] |= linkLayerBitActiveSubpixel
				}
			case LinkLayerRot:
				t.linkHasLayer[lb] |= linkLayerBitRot
				t.linkRot[lb] += out
				if srcActive && !lk.spec.KeepSnapped {
					t.linkHasLayer[lb] |= linkLayerBitActiveSubpixel
				}
			case LinkLayerOpacity:
				t.linkHasLayer[lb] |= linkLayerBitAlpha
				t.linkAlpha[lb] *= out
			case LinkLayerClipW:
				t.linkHasLayer[lb] |= linkLayerBitClipW
				t.linkClipW[lb] = out
			case LinkLayerClipH:
				t.linkHasLayer[lb] |= linkLayerBitClipH
				t.linkClipH[lb] = out
			case LinkLayerClipRadius:
				t.linkHasLayer[lb] |= linkLayerBitClipRadius
				t.linkClipRadius[lb] = out
			}
		}
		if targetDirty {
			t.markLayerDirty(lb)
		}
	}

	for _, cb := range t.evalLinkColors {
		t.resetLinkColor(cb)
		slot := &t.colors[cb]
		targetDirty := false
		for _, id := range slot.links {
			lk := &t.links[id]
			if !lk.alive {
				continue
			}
			out, srcActive, changed := t.evalLinkValue(mot, lk)
			if changed {
				targetDirty = true
			}
			if srcActive {
				t.activeLinks = append(t.activeLinks, id)
				t.linkHasParam[cb] |= linkParamBitActive
			}
			switch lk.spec.TargetKind {
			case LinkParamAlpha:
				t.linkHasParam[cb] |= linkParamBitAlpha
				t.linkParamAlpha[cb] *= clamp01f(out)
			case LinkParamScalar0:
				t.linkHasParam[cb] |= linkParamBitScalar0
				t.linkParamScalar[cb][0] += out
			case LinkParamScalar1:
				t.linkHasParam[cb] |= linkParamBitScalar1
				t.linkParamScalar[cb][1] += out
			case LinkParamScalar2:
				t.linkHasParam[cb] |= linkParamBitScalar2
				t.linkParamScalar[cb][2] += out
			case LinkParamScalar3:
				t.linkHasParam[cb] |= linkParamBitScalar3
				t.linkParamScalar[cb][3] += out
			}
		}
		if targetDirty {
			t.markColorDirty(cb)
		}
	}

	for _, pid := range t.evalLinkParams {
		if int(pid) >= len(t.paramLinkTargets) {
			continue
		}
		var scalars [4]float32
		targetDirty := false
		for _, id := range t.paramLinkTargets[pid] {
			lk := &t.links[id]
			if !lk.alive {
				continue
			}
			out, srcActive, changed := t.evalLinkValue(mot, lk)
			if changed {
				targetDirty = true
			}
			if srcActive {
				t.activeLinks = append(t.activeLinks, id)
			}
			switch lk.spec.TargetKind {
			case LinkParamAlpha, LinkParamScalar0:
				scalars[0] += out
			case LinkParamScalar1:
				scalars[1] += out
			case LinkParamScalar2:
				scalars[2] += out
			case LinkParamScalar3:
				scalars[3] += out
			}
		}
		if targetDirty || scalars != t.paramLinkScalars[pid] {
			t.paramLinkScalars[pid] = scalars
			if sc.Params().SetScalars(pid, scalars) {
				paramChanged = true
			}
		}
	}
	return paramChanged
}
