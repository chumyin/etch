package binding

import (
	"math"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

func layerActiveTracks(lb *layerBindSlot, mot *motion.Manager) (hasActive, hasSubpixelMotion bool) {
	if mot == nil {
		return false, false
	}
	for _, tr := range [5]motion.TrackID{
		lb.spec.TranslateX, lb.spec.TranslateY,
		lb.spec.ScaleX, lb.spec.ScaleY, lb.spec.Rotation,
	} {
		if tr.IsValid() && mot.IsActive(tr) {
			return true, true
		}
	}
	for _, tr := range [3]motion.TrackID{
		lb.spec.ScrollX, lb.spec.ScrollY, lb.spec.Opacity,
	} {
		if tr.IsValid() && mot.IsActive(tr) {
			return true, false
		}
	}
	return false, false
}

func (t *Table) syncExternalMotion(mot *motion.Manager) {
	if mot == nil || (mot == t.lastMot && mot.MutateSeq() == t.lastMotMutSeq) {
		return
	}
	snapped := mot != t.lastMot || mot.SnapSeq() != t.lastMotSnapSeq
	for _, lkID := range t.motionLinks {
		lk := &t.links[lkID]
		if !lk.alive {
			continue
		}
		if snapped || mot.IsActive(lk.spec.Motion) {
			t.markLinkDirty(lkID)
		} else if v, ok := mot.Value(lk.spec.Motion); ok && v != lk.lastSrc {
			t.markLinkDirty(lkID)
		}
	}
	for _, idx := range t.trackScalars {
		s := &t.scalars[idx]
		if !s.alive || !s.track.IsValid() {
			continue
		}
		v, ok := mot.Value(s.track)
		if snapped || mot.IsActive(s.track) || (ok && v != s.value) {
			s.dirty = true
			if !s.inActiveList {
				s.inActiveList = true
				t.activeScalars = append(t.activeScalars, idx)
			}
		}
	}
	for _, idx := range t.trackExprs {
		e := &t.exprs[idx]
		if !e.alive || e.spec.Op != ExprMotion || !e.spec.Motion.IsValid() {
			continue
		}
		v, ok := mot.Value(e.spec.Motion)
		if snapped || mot.IsActive(e.spec.Motion) || (ok && v != e.value) {
			t.markExprDirty(idx, false)
			if !e.inActiveList {
				e.inActiveList = true
				t.activeExprs = append(t.activeExprs, idx)
			}
		}
	}
	for _, cid := range t.trackColors {
		cb := &t.colors[cid]
		if !cb.alive {
			continue
		}
		if snapped ||
			(cb.spec.OpacityMotion.IsValid() && mot.IsActive(cb.spec.OpacityMotion)) ||
			(cb.spec.MixMotion.IsValid() && mot.IsActive(cb.spec.MixMotion)) {
			t.markColorDirty(cid)
		}
	}
	for _, lid := range t.trackLayers {
		lb := &t.layers[lid]
		if !lb.alive {
			continue
		}
		active, _ := layerActiveTracks(lb, mot)
		if snapped || active {
			t.markLayerDirty(lid)
		}
	}
	t.lastMot = mot
	t.lastMotMutSeq = mot.MutateSeq()
	t.lastMotSnapSeq = mot.SnapSeq()
}

func (t *Table) flushActiveLooks(mot *motion.Manager) {
	for i := 0; i < len(t.activeLooks); {
		id := t.activeLooks[i]
		l := &t.looks[id]
		if !l.alive {
			l.inActiveList = false
			t.activeLooks = swapRemoveAt(t.activeLooks, i)
			continue
		}
		changed := l.dirty
		l.dirty = false
		wasActive := l.active
		nowActive := false
		if mot != nil {
			for ch := range 4 {
				tr := l.tracks[ch]
				if !tr.IsValid() {
					continue
				}
				if v, ok := mot.Value(tr); ok && clamp01f(v) != l.weights[ch] {
					l.weights[ch] = clamp01f(v)
					changed = true
				}
				if mot.IsActive(tr) {
					nowActive = true
					changed = true
				}
			}
		}
		l.active = nowActive
		if changed || (wasActive && !nowActive) {
			t.markLookDepsDirty(id)
		}
		if !nowActive && !l.dirty {
			l.inActiveList = false
			t.activeLooks = swapRemoveAt(t.activeLooks, i)
			continue
		}
		i++
	}
}

func (t *Table) flushActiveScalars(mot *motion.Manager) {
	for i := 0; i < len(t.activeScalars); {
		idx := t.activeScalars[i]
		s := &t.scalars[idx]
		if !s.alive {
			s.inActiveList = false
			t.activeScalars = swapRemoveAt(t.activeScalars, i)
			continue
		}
		changed := s.dirty
		valChanged := false
		s.dirty = false
		wasActive := s.active
		nowActive := false
		if mot != nil && s.track.IsValid() {
			if v, ok := mot.Value(s.track); ok && v != s.value {
				s.value = v
				changed = true
				valChanged = true
			}
			if mot.IsActive(s.track) {
				nowActive = true
				changed = true
			}
		}
		s.active = nowActive
		if changed || (wasActive && !nowActive) {
			t.markScalarDepsDirty(idx, valChanged)
		}
		if !nowActive && !s.dirty {
			s.inActiveList = false
			t.activeScalars = swapRemoveAt(t.activeScalars, i)
			continue
		}
		i++
	}
}

func (t *Table) flushColorBinding(sc *scene.Scene, mot *motion.Manager, id ColorBindingID) bool {
	cb := &t.colors[id]
	if !cb.alive || cb.flushEpoch == t.flushEpoch {
		return false
	}
	cb.flushEpoch = t.flushEpoch
	cb.dirty = false
	opActive := cb.spec.OpacityMotion.IsValid() && mot != nil && mot.IsActive(cb.spec.OpacityMotion)
	mixActive := cb.spec.MixMotion.IsValid() && mot != nil && mot.IsActive(cb.spec.MixMotion)
	if !mixActive && cb.spec.MixExpr != 0 {
		if _, ex := t.exprSlotFor(cb.spec.MixExpr); ex != nil && ex.active {
			mixActive = true
		}
	}
	cb.lastMotion = opActive || mixActive
	if cb.lastMotion && !cb.inMotionList {
		cb.inMotionList = true
		t.motionColors = append(t.motionColors, id)
	}
	if cb.spec.Target == 0 {
		return false
	}
	baseCol := cb.spec.BaseColor
	if cb.spec.Base != 0 {
		baseCol = t.tokenColor(cb.spec.Base)
	}
	col := t.resolveColorFromBase(baseCol, cb.spec.Hover, cb.spec.Press, cb.spec.Focus, cb.spec.Disabled, cb.spec.StateColors, cb.spec.StateColorMask, cb.spec.Look, cb.spec.Mix)
	if cb.spec.MixTarget != 0 || cb.spec.HasMixColor {
		w := float32(0)
		if cb.spec.MixExpr != 0 {
			w = clamp01f(t.exprValueOrZero(cb.spec.MixExpr))
		} else if cb.spec.MixMotion.IsValid() && mot != nil {
			if v, ok := mot.Value(cb.spec.MixMotion); ok {
				w = clamp01f(v)
			}
		} else {
			w = clamp01f(t.scalarValueOrZero(cb.spec.MixScalar))
		}
		if w > 0 {
			targetCol := cb.spec.MixColor
			if cb.spec.MixTarget != 0 {
				targetCol = t.tokenColor(cb.spec.MixTarget)
			}
			col = MixPremul(cb.spec.Mix, col, targetCol, w)
		}
	}
	alphaScale := float32(1)
	if cb.spec.OpacityMotion.IsValid() && mot != nil {
		if v, ok := mot.Value(cb.spec.OpacityMotion); ok {
			alphaScale *= clamp01f(v)
		}
	}
	if cb.spec.OpacityScalar != 0 {
		alphaScale *= clamp01f(t.scalarValueOrZero(cb.spec.OpacityScalar))
	}
	if int(id) < len(t.linkHasParam) && t.linkHasParam[id]&linkParamBitAlpha != 0 {
		alphaScale *= t.linkParamAlpha[id]
	}
	if alphaScale != 1 {
		col[0] *= alphaScale
		col[1] *= alphaScale
		col[2] *= alphaScale
		col[3] *= alphaScale
	}
	scalars := cb.spec.Scalars
	for sIdx := range 4 {
		if cb.spec.ScalarChannels[sIdx] != 0 {
			scalars[sIdx] += t.scalarValueOrZero(cb.spec.ScalarChannels[sIdx])
		}
	}
	if int(id) < len(t.linkHasParam) && t.linkHasParam[id]&(linkParamBitScalar0|linkParamBitScalar1|linkParamBitScalar2|linkParamBitScalar3) != 0 {
		for sIdx := range 4 {
			scalars[sIdx] += t.linkParamScalar[id][sIdx]
		}
	}
	entry := scene.ParamEntry{Color: col, Scalars: scalars}
	if !cb.initialized || entry != cb.last {
		cb.initialized = true
		cb.last = entry
		return sc.Params().Set(cb.spec.Target, entry)
	}
	return false
}

func (t *Table) flushBrushBinding(sc *scene.Scene, bid BrushBindingID) bool {
	if int(bid) >= len(t.brushes) || !t.brushes[bid].alive {
		return false
	}
	bb := &t.brushes[bid]
	bb.dirty = false
	if bb.spec.Target == 0 {
		return false
	}
	c0 := t.resolveColor(bb.spec.StartBase, bb.spec.StartHover, bb.spec.StartPress, bb.spec.StartFocus, 0, bb.spec.Look, bb.spec.Mix)
	c1 := t.resolveColor(bb.spec.EndBase, bb.spec.EndHover, bb.spec.EndPress, bb.spec.EndFocus, 0, bb.spec.Look, bb.spec.Mix)
	if bb.spec.MixScalar != 0 {
		if w := clamp01f(t.scalarValueOrZero(bb.spec.MixScalar)); w > 0 {
			if bb.spec.StartMix != 0 {
				c0 = MixPremul(bb.spec.Mix, c0, t.tokenColor(bb.spec.StartMix), w)
			}
			if bb.spec.EndMix != 0 {
				c1 = MixPremul(bb.spec.Mix, c1, t.tokenColor(bb.spec.EndMix), w)
			}
		}
	}
	gpuB := scene.BrushGPU{
		Kind:   bb.spec.Kind,
		Flags:  bb.spec.Flags,
		P0:     bb.spec.P0,
		P1:     bb.spec.P1,
		Color0: c0,
		Color1: c1,
		Stops:  bb.spec.Stops,
	}
	if !bb.initialized || gpuB != bb.last {
		bb.initialized = true
		bb.last = gpuB
		return sc.Brushes().Set(bb.spec.Target, gpuB)
	}
	return false
}

func (t *Table) flushLayerBinding(sc *scene.Scene, mot *motion.Manager, id LayerBindingID) bool {
	lb := &t.layers[id]
	if !lb.alive || lb.flushEpoch == t.flushEpoch {
		return false
	}
	lb.flushEpoch = t.flushEpoch
	lb.dirty = false
	var hasActiveTrack, subpixelMotion bool
	if lb.hasMotionTracks {
		hasActiveTrack, subpixelMotion = layerActiveTracks(lb, mot)
	}
	_, lookPtr := t.lookSlotFor(lb.spec.Look)
	if lookPtr != nil && lookPtr.active {
		if lb.spec.PressScale != 0 || lb.spec.HoverLiftY != 0 || lb.spec.HoverOpacity != 0 || lb.spec.StateOpacityMask != 0 {
			hasActiveTrack = true
		}
		if mot != nil {
			pressActive := lb.spec.PressScale != 0 && lookPtr.tracks[ChannelPress].IsValid() && mot.IsActive(lookPtr.tracks[ChannelPress])
			hoverActive := lb.spec.HoverLiftY != 0 && lookPtr.tracks[ChannelHover].IsValid() && mot.IsActive(lookPtr.tracks[ChannelHover])
			if pressActive || hoverActive {
				subpixelMotion = true
			}
		}
	}
	var lmask uint16
	if int(id) < len(t.linkHasLayer) {
		lmask = t.linkHasLayer[id]
		if lmask&linkLayerBitActive != 0 {
			hasActiveTrack = true
		}
		if lmask&linkLayerBitActiveSubpixel != 0 {
			subpixelMotion = true
		}
	}
	if hasActiveTrack && !lb.inMotionList {
		lb.inMotionList = true
		t.motionLayers = append(t.motionLayers, id)
	}
	if lb.spec.Target == 0 {
		lb.initialized = true
		lb.lastMotion = hasActiveTrack
		lb.lastSubpixelMotion = subpixelMotion
		return false
	}

	x := lb.spec.BaseX
	y := lb.spec.BaseY
	sx := lb.spec.BaseScaleX
	sy := lb.spec.BaseScaleY
	rot := lb.spec.BaseRot
	op := lb.spec.BaseOpacity
	if mot != nil && lb.hasMotionTracks {
		if v, ok := mot.Value(lb.spec.ScrollX); ok {
			x -= v
		}
		if v, ok := mot.Value(lb.spec.ScrollY); ok {
			y -= v
		}
		if v, ok := mot.Value(lb.spec.TranslateX); ok {
			x += v
		}
		if v, ok := mot.Value(lb.spec.TranslateY); ok {
			y += v
		}
		if v, ok := mot.Value(lb.spec.ScaleX); ok {
			sx *= v
		}
		if v, ok := mot.Value(lb.spec.ScaleY); ok {
			sy *= v
		}
		if v, ok := mot.Value(lb.spec.Rotation); ok {
			rot += v
		}
		if v, ok := mot.Value(lb.spec.Opacity); ok {
			op *= clamp01f(v)
		}
	}
	if lookPtr != nil {
		l := lookPtr
		if lb.spec.PressScale != 0 {
			sDelta := (lb.spec.PressScale - 1) * l.weights[ChannelPress]
			sx *= 1 + sDelta
			sy *= 1 + sDelta
		}
		if lb.spec.HoverLiftY != 0 {
			y += lb.spec.HoverLiftY * l.weights[ChannelHover]
		}
		if lb.spec.HoverOpacity != 0 {
			op *= clamp01f(1 + (lb.spec.HoverOpacity-1)*l.weights[ChannelHover])
		}
		if lb.spec.StateOpacityMask != 0 {
			for _, ch := range lookPrecedenceOrder {
				if lb.spec.StateOpacityMask&(1<<ch) == 0 {
					continue
				}
				if w := l.weights[ch]; w > 0 {
					op = clamp01f(op*(1-w) + lb.spec.StateOpacity[ch]*w)
				}
			}
		}
	}
	if lmask&^linkLayerBitActive != 0 {
		if lmask&linkLayerBitDX != 0 {
			x += t.linkDX[id]
		}
		if lmask&linkLayerBitDY != 0 {
			y += t.linkDY[id]
		}
		if lmask&linkLayerBitScale != 0 {
			sx *= t.linkScale[id]
			sy *= t.linkScale[id]
		}
		if lmask&linkLayerBitScaleX != 0 {
			sx *= t.linkScaleX[id]
		}
		if lmask&linkLayerBitScaleY != 0 {
			sy *= t.linkScaleY[id]
		}
		if lmask&linkLayerBitRot != 0 {
			rot += t.linkRot[id]
		}
		if lmask&linkLayerBitAlpha != 0 {
			op *= clamp01f(t.linkAlpha[id])
		}
	}

	var a, b, c, d float32
	if rot == 0 {
		a, b, c, d = sx, 0, 0, sy
	} else {
		sn, cs := math.Sincos(float64(rot))
		s32, c32 := float32(sn), float32(cs)
		a, b, c, d = c32*sx, s32*sx, -s32*sy, c32*sy
	}
	ox, oy := lb.spec.OriginX, lb.spec.OriginY
	tx, ty := x, y
	if ox != 0 || oy != 0 {
		tx = x + ox - (a*ox + c*oy)
		ty = y + oy - (b*ox + d*oy)
	}
	tr := scene.Transform2D{a, b, c, d, tx, ty}

	firstInit := !lb.initialized
	lb.initialized = true
	lb.lastMotion = hasActiveTrack
	changed := false
	if firstInit || tr != lb.lastTr || op != lb.lastOpacity || subpixelMotion != lb.lastSubpixelMotion {
		lb.lastTr = tr
		lb.lastOpacity = op
		lb.lastSubpixelMotion = subpixelMotion
		if dyChanged, _ := sc.Layers().SetDynamic(lb.spec.Target, tr, op, subpixelMotion); dyChanged {
			changed = true
		}
	}
	if lb.spec.HasClip {
		clip := lb.spec.BaseClip
		flags := lb.spec.ClipFlags
		radii := lb.spec.BaseClipRadii
		if lmask&linkLayerBitClipW != 0 {
			clip.W = float64(maxFloat32f(t.linkClipW[id], 0))
		}
		if lmask&linkLayerBitClipH != 0 {
			clip.H = float64(maxFloat32f(t.linkClipH[id], 0))
		}
		if lmask&linkLayerBitClipRadius != 0 {
			r := maxFloat32f(t.linkClipRadius[id], 0)
			radii = [4]float32{r, r, r, r}
			if r > 0 {
				flags |= scene.LayerClipRounded
			}
		}
		if firstInit || !lb.lastHasClip || clip != lb.lastClip ||
			flags != lb.lastClipFlags ||
			radii != lb.lastClipRadii ||
			lb.spec.ClipMaskSlot != lb.lastClipMask {
			lb.lastHasClip = true
			lb.lastClip = clip
			lb.lastClipFlags = flags
			lb.lastClipRadii = radii
			lb.lastClipMask = lb.spec.ClipMaskSlot
			if sc.Layers().SetClip(lb.spec.Target, flags, clip, radii, lb.spec.ClipMaskSlot) {
				changed = true
			}
		}
	} else if lb.lastHasClip {
		lb.lastHasClip = false
		if sc.Layers().SetClip(lb.spec.Target, 0, geom.RectF{}, [4]float32{}, 0) {
			changed = true
		}
	}
	return changed
}

// Flush updates active Looks and active/dirty Bindings + Links and writes
// resulting deltas straight into sc's Params, Brushes, and Layers tables with
// zero steady-state heap allocations in O(dirty + active) time.
func (t *Table) Flush(sc *scene.Scene, mot *motion.Manager, _ time.Duration) (paramChanged, brushChanged, layerChanged bool) {
	if t == nil || sc == nil {
		return false, false, false
	}
	t.flushEpoch++

	// Detect external track mutations/snaps (SetSpringTarget, ApplyScroll, SetSpringValue, etc.) once per mutation.
	t.syncExternalMotion(mot)

	// 1. Update active Looks and Scalars from their motion tracks, then evaluate dirty Expr DAGs in topological order.
	if len(t.activeLooks) > 0 {
		t.flushActiveLooks(mot)
	}
	if len(t.activeScalars) > 0 {
		t.flushActiveScalars(mot)
	}
	if len(t.activeExprs) > 0 {
		t.flushActiveExprs(mot)
	}
	if len(t.dirtyExprs) > 0 {
		t.flushExprs(mot)
	}

	// 2. Evaluate only targets touched by dirty, active, or recently freed Tier-2 Links.
	if len(t.dirtyLinks) > 0 || len(t.activeLinks) > 0 ||
		len(t.dirtyLinkLayers) > 0 || len(t.dirtyLinkColors) > 0 || len(t.dirtyLinkParams) > 0 {
		if t.flushLinks(sc, mot) {
			paramChanged = true
		}
	}

	// 3. Flush dirty and motion-active ColorBindings -> sc.Params().
	for _, cid := range t.dirtyColors {
		if int(cid) < len(t.colors) && t.flushColorBinding(sc, mot, cid) {
			paramChanged = true
		}
	}
	t.dirtyColors = t.dirtyColors[:0]
	for i := 0; i < len(t.motionColors); {
		cid := t.motionColors[i]
		if int(cid) >= len(t.colors) || !t.colors[cid].alive {
			if int(cid) < len(t.colors) {
				t.colors[cid].inMotionList = false
			}
			t.motionColors = swapRemoveAt(t.motionColors, i)
			continue
		}
		if t.colors[cid].flushEpoch != t.flushEpoch {
			if t.flushColorBinding(sc, mot, cid) {
				paramChanged = true
			}
		}
		if !t.colors[cid].lastMotion {
			t.colors[cid].inMotionList = false
			t.motionColors = swapRemoveAt(t.motionColors, i)
			continue
		}
		i++
	}

	// 4. Flush dirty BrushBindings -> sc.Brushes().
	for _, bid := range t.dirtyBrushes {
		if t.flushBrushBinding(sc, bid) {
			brushChanged = true
		}
	}
	t.dirtyBrushes = t.dirtyBrushes[:0]

	// 5. Clear LayerInMotion for freed mid-motion bindings, then flush dirty and motion-active LayerBindings -> sc.Layers().
	for _, lid := range t.clearMotionLayers {
		if sc.Layers().SetInMotion(lid, false) {
			layerChanged = true
		}
	}
	t.clearMotionLayers = t.clearMotionLayers[:0]

	for _, lid := range t.dirtyLayers {
		if int(lid) < len(t.layers) && t.flushLayerBinding(sc, mot, lid) {
			layerChanged = true
		}
	}
	t.dirtyLayers = t.dirtyLayers[:0]
	for i := 0; i < len(t.motionLayers); {
		lid := t.motionLayers[i]
		if int(lid) >= len(t.layers) || !t.layers[lid].alive {
			if int(lid) < len(t.layers) {
				t.layers[lid].inMotionList = false
			}
			t.motionLayers = swapRemoveAt(t.motionLayers, i)
			continue
		}
		if t.layers[lid].flushEpoch != t.flushEpoch {
			if t.flushLayerBinding(sc, mot, lid) {
				layerChanged = true
			}
		}
		if !t.layers[lid].lastMotion {
			t.layers[lid].inMotionList = false
			t.motionLayers = swapRemoveAt(t.motionLayers, i)
			continue
		}
		i++
	}

	return paramChanged, brushChanged, layerChanged
}
