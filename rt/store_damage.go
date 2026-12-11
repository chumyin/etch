package rt

import (
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

type localDamageRec struct {
	xfIdx uint16
	rect  geom.RectF
}

func (st *SceneStore) applyBatchDirty(dirty *DirtyGrid, batch *CommitBatch, trackFirst bool) {
	if dirty == nil || batch == nil {
		return
	}
	if !batch.HasExplicitDamage || batch.FullDamage || (trackFirst && !st.dirtyApplied) {
		dirty.MarkFull()
	} else {
		for _, dr := range batch.DamageRects {
			dirty.MarkRect(dr)
		}
	}
	if trackFirst {
		st.dirtyApplied = true
	}
}

func (st *SceneStore) recordDeltaLocalDamage(batch *CommitBatch) {
	if batch == nil || !batch.HasExplicitDamage || batch.FullDamage {
		return
	}
	for i := range batch.Deltas {
		d := &batch.Deltas[i]
		if d.ID == 0 || len(d.LocalDamage) == 0 {
			continue
		}
		var xfIdx uint16
		if seg := st.byID[d.ID]; seg != nil {
			xfIdx = seg.globalBaseXF
		}
		for _, lr := range d.LocalDamage {
			st.pendingLocalDmg = append(st.pendingLocalDmg, localDamageRec{xfIdx: xfIdx, rect: lr})
		}
	}
}

// recordWorkRangeDamage projects the current world bounds of work.Items[start:end] into pendingWorldDmg
// BEFORE work.Transforms or segment mappings are mutated.
func (st *SceneStore) recordWorkRangeDamage(work *scene.GPUScene, start, end uint32) {
	if work == nil || end <= start {
		return
	}
	lim := min(int(end), min(len(work.Items), len(work.Bounds)))
	for i := int(start); i < lim; i++ {
		b := &work.Bounds[i]
		if b.LX1 <= b.LX0 || b.LY1 <= b.LY0 {
			continue
		}
		xf, _ := scene.UnpackXFFlags(work.Items[i].XFFlags)
		lr := cullBoundsRect(b)
		if int(xf) < len(work.Transforms) {
			if sr, ok := scene.ProjectRectH(work.Transforms[xf], lr); ok {
				if sr.W > 0 && sr.H > 0 {
					st.pendingWorldDmg = append(st.pendingWorldDmg, sr)
				}
				continue
			}
		}
		st.pendingWorldDmg = append(st.pendingWorldDmg, lr)
	}
}

func (st *SceneStore) recordLocalRangeDamage(work *scene.GPUScene, start, end uint32) {
	if work == nil || end <= start {
		return
	}
	lim := min(int(end), min(len(work.Items), len(work.Bounds)))
	for i := int(start); i < lim; i++ {
		b := &work.Bounds[i]
		if b.LX1 <= b.LX0 || b.LY1 <= b.LY0 {
			continue
		}
		xf, _ := scene.UnpackXFFlags(work.Items[i].XFFlags)
		st.pendingLocalDmg = append(st.pendingLocalDmg, localDamageRec{xfIdx: xf, rect: cullBoundsRect(b)})
	}
}

// FlushLocalDamage projects L1-derived item damage and queued L2 LocalDamage through live transforms into dirty.
func (st *SceneStore) FlushLocalDamage(work *scene.GPUScene, dirty *DirtyGrid) {
	if st == nil || work == nil || dirty == nil {
		return
	}
	for _, wr := range st.pendingWorldDmg {
		if wr.W > 0 && wr.H > 0 {
			dirty.MarkRect(wr)
		}
	}
	for _, rec := range st.pendingLocalDmg {
		lr := rec.rect
		if lr.W <= 0 || lr.H <= 0 {
			continue
		}
		if int(rec.xfIdx) < len(work.Transforms) {
			if sr, ok := scene.ProjectRectH(work.Transforms[rec.xfIdx], lr); ok {
				dirty.MarkRect(sr)
			}
			continue
		}
		dirty.MarkRect(lr)
	}
	st.pendingWorldDmg = st.pendingWorldDmg[:0]
	st.pendingLocalDmg = st.pendingLocalDmg[:0]
}

func maxItemRadius(it *scene.Item) float32 {
	if _, fl := scene.UnpackXFFlags(it.XFFlags); fl&scene.FlagRadii4Packed != 0 {
		bits := math.Float32bits(it.Extra0)
		return float32(max(max(bits&0xff, (bits>>8)&0xff), max((bits>>16)&0xff, (bits>>24)&0xff)))
	}
	return max(it.Extra0, 0)
}

func rectHeightDiffStrip(oldIt, newIt *scene.Item, oldB, newB *scene.CullBounds) (geom.RectF, bool) {
	kind, _, _ := scene.UnpackItemKind(oldIt.Kind)
	if kind != scene.KindRect || oldIt.Kind != newIt.Kind || oldIt.XFFlags != newIt.XFFlags ||
		oldIt.ClipIdx != newIt.ClipIdx || oldIt.Color0 != newIt.Color0 || oldIt.Param != newIt.Param || oldIt.Extra0 != newIt.Extra0 ||
		oldIt.Geom[0] != newIt.Geom[0] || oldIt.Geom[1] != newIt.Geom[1] || oldIt.Geom[2] != newIt.Geom[2] || oldIt.Geom[3] == newIt.Geom[3] ||
		oldIt.Geom[2] <= 0 || oldIt.Geom[3] <= 0 || newIt.Geom[3] <= 0 ||
		oldB.SpanID != newB.SpanID || oldB.PSOBucket != newB.PSOBucket {
		return geom.RectF{}, false
	}
	pad := float64(maxItemRadius(oldIt) + max(oldIt.Param[0], 0) + 2)
	y0 := float64(oldIt.Geom[1]+min(oldIt.Geom[3], newIt.Geom[3])) - pad
	y1 := float64(oldIt.Geom[1]+max(oldIt.Geom[3], newIt.Geom[3])) + pad
	return geom.RectF{X: float64(oldIt.Geom[0]) - pad, Y: y0, W: float64(oldIt.Geom[2]) + 2*pad, H: max(y1-y0, 0)}, true
}

func cullBoundsRect(b *scene.CullBounds) geom.RectF {
	return geom.RectF{X: float64(b.LX0), Y: float64(b.LY0), W: float64(b.LX1 - b.LX0), H: float64(b.LY1 - b.LY0)}
}

func (st *SceneStore) collectSegItemDamage(work *scene.GPUScene, seg *storeSeg, d *SegmentDelta, recordDamage bool) (itemsChanged, glyphsChanged bool) {
	glyphsChanged = !slices.Equal(seg.Glyphs, d.Glyphs) || !slices.Equal(seg.GlyphMetrics, d.GlyphMetrics)
	paramsDiff := (len(seg.Params) > 0 || len(d.Params) > 0) && !slices.Equal(seg.Params, d.Params)
	brushesDiff := (len(seg.Brushes) > 0 || len(d.Brushes) > 0 || len(seg.GradStops) > 0 || len(d.GradStops) > 0) &&
		(!slices.Equal(seg.Brushes, d.Brushes) || !slices.Equal(seg.GradStops, d.GradStops))

	itemPayloadDiff := func(it *scene.Item) bool {
		kind, pid, _ := scene.UnpackItemKind(it.Kind)
		return (glyphsChanged && (kind == scene.KindGlyphRun || kind == scene.KindGlyph)) ||
			(brushesDiff && kind == scene.KindGradient) ||
			(paramsDiff && pid != 0)
	}
	resolveOldXF := func(xfFlags uint32) uint16 {
		raw, _ := scene.UnpackXFFlags(xfFlags)
		return remapBaseXF(raw, seg.BaseXF, seg.globalBaseXF)
	}
	resolveNewXF := func(xfFlags uint32) uint16 {
		raw, _ := scene.UnpackXFFlags(xfFlags)
		return remapBaseXF(raw, d.BaseXF, seg.globalBaseXF)
	}
	addOldWorldDmg := func(xf uint16, r geom.RectF) {
		if !recordDamage || r.W <= 0 || r.H <= 0 {
			return
		}
		if work != nil && int(xf) < len(work.Transforms) {
			if sr, ok := scene.ProjectRectH(work.Transforms[xf], r); ok {
				if sr.W > 0 && sr.H > 0 {
					st.pendingWorldDmg = append(st.pendingWorldDmg, sr)
				}
				return
			}
		}
		st.pendingWorldDmg = append(st.pendingWorldDmg, r)
	}
	addDmg := func(xf uint16, r geom.RectF) {
		if recordDamage && r.W > 0 && r.H > 0 {
			st.pendingLocalDmg = append(st.pendingLocalDmg, localDamageRec{xfIdx: xf, rect: r})
		}
	}

	oldN, newN := len(seg.Items), len(d.Items)
	if oldN == newN && oldN == len(seg.Bounds) && newN == len(d.Bounds) {
		for i := range oldN {
			oi, ni := &seg.Items[i], &d.Items[i]
			ob, nb := &seg.Bounds[i], &d.Bounds[i]
			pDiff := itemPayloadDiff(ni)
			if *oi == *ni && *ob == *nb && !pDiff {
				continue
			}
			itemsChanged = true
			if !pDiff {
				if strip, ok := rectHeightDiffStrip(oi, ni, ob, nb); ok {
					addDmg(resolveNewXF(ni.XFFlags), strip)
					continue
				}
			}
			addOldWorldDmg(resolveOldXF(oi.XFFlags), cullBoundsRect(ob))
			addDmg(resolveNewXF(ni.XFFlags), cullBoundsRect(nb))
		}
		return itemsChanged, glyphsChanged
	}

	itemsChanged = true
	prefix := 0
	for prefix < oldN && prefix < newN && prefix < len(seg.Bounds) && prefix < len(d.Bounds) &&
		seg.Items[prefix] == d.Items[prefix] && seg.Bounds[prefix] == d.Bounds[prefix] && !itemPayloadDiff(&d.Items[prefix]) {
		prefix++
	}
	oldEnd, newEnd := oldN, newN
	for oldEnd > prefix && newEnd > prefix && oldEnd-1 < len(seg.Bounds) && newEnd-1 < len(d.Bounds) &&
		seg.Items[oldEnd-1] == d.Items[newEnd-1] && seg.Bounds[oldEnd-1] == d.Bounds[newEnd-1] && !itemPayloadDiff(&d.Items[newEnd-1]) {
		oldEnd--
		newEnd--
	}
	for i := prefix; i < oldEnd && i < len(seg.Bounds); i++ {
		addOldWorldDmg(resolveOldXF(seg.Items[i].XFFlags), cullBoundsRect(&seg.Bounds[i]))
	}
	for i := prefix; i < newEnd && i < len(d.Bounds); i++ {
		addDmg(resolveNewXF(d.Items[i].XFFlags), cullBoundsRect(&d.Bounds[i]))
	}
	return itemsChanged, glyphsChanged
}

func (st *SceneStore) recordSharedXFDamage(work *scene.GPUScene, meta *SceneMeta, batch *CommitBatch) {
	nWF := len(work.Transforms)
	if nWF == 0 {
		return
	}
	if cap(st.xfDirtyScratch) < nWF {
		st.xfDirtyScratch = make([]bool, nWF)
	} else {
		st.xfDirtyScratch = st.xfDirtyScratch[:nWF]
		clear(st.xfDirtyScratch)
	}
	anyXFDirty := false
	limitXF := min(len(st.sharedXFs), len(batch.Transforms))
	hasNodeCmp := len(st.sharedXFNodes) == len(st.sharedXFs) && len(batch.TransformNodes) == len(batch.Transforms)
	for i := 0; i < limitXF && i < nWF; i++ {
		if st.sharedXFs[i] != batch.Transforms[i] || (hasNodeCmp && st.sharedXFNodes[i] != batch.TransformNodes[i]) {
			st.xfDirtyScratch[i] = true
			anyXFDirty = true
		}
	}
	for i := limitXF; i < len(st.sharedXFs) && i < nWF; i++ {
		st.xfDirtyScratch[i] = true
		anyXFDirty = true
	}
	for i := 1; i < len(meta.TransformNodes) && i < nWF; i++ {
		if par := int(meta.TransformNodes[i].Parent); par < nWF && st.xfDirtyScratch[par] {
			st.xfDirtyScratch[i] = true
			anyXFDirty = true
		}
	}

	nClips := len(work.Clips)
	if cap(st.clipDirtyScratch) < nClips {
		st.clipDirtyScratch = make([]bool, nClips)
	} else {
		st.clipDirtyScratch = st.clipDirtyScratch[:nClips]
		clear(st.clipDirtyScratch)
	}
	anyClipDirty := false
	for i := 0; i < len(st.sharedClips) && i < nClips; i++ {
		if i >= len(batch.Clips) || st.sharedClips[i] != batch.Clips[i] {
			st.clipDirtyScratch[i] = true
			anyClipDirty = true
		}
	}
	for i := 0; i < nClips; i++ {
		c := work.Clips[i]
		if (c.ParentIdx >= 0 && int(c.ParentIdx) < nClips && st.clipDirtyScratch[c.ParentIdx]) ||
			(int(c.XFIdx) < nWF && st.xfDirtyScratch[c.XFIdx]) {
			st.clipDirtyScratch[i] = true
			anyClipDirty = true
		}
	}
	if !anyXFDirty && !anyClipDirty {
		return
	}

	for _, id := range st.order {
		seg := st.byID[id]
		if seg == nil || !seg.inOrder {
			continue
		}
		hit := (int(seg.globalBaseXF) < nWF && st.xfDirtyScratch[seg.globalBaseXF]) ||
			(seg.globalBaseClip >= 0 && int(seg.globalBaseClip) < nClips && st.clipDirtyScratch[seg.globalBaseClip])
		if !hit {
			lim := min(int(seg.itemEnd), len(work.Items))
			for i := int(seg.itemStart); i < lim; i++ {
				xf, _ := scene.UnpackXFFlags(work.Items[i].XFFlags)
				cl := work.Items[i].ClipIdx
				if (int(xf) < nWF && st.xfDirtyScratch[xf]) || (cl >= 0 && int(cl) < nClips && st.clipDirtyScratch[cl]) {
					hit = true
					break
				}
			}
		}
		if hit {
			st.recordWorkRangeDamage(work, seg.itemStart, seg.itemEnd)
			seg.sharedMoved = true
		}
	}
}
