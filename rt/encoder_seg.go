package rt

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

// BeginScene binds Encoder directly to txn (and its owning SceneStore) for direct-to-store
// segment encoding with zero intermediate FrameSnapshot staging.
//
// When sharedTables is true (full/ordered walk), txn owns fresh Transforms, TransformNodes,
// Clips, and OS layer slices, initialized with the identity root transform at slot 0.
// When sharedTables is false (incremental dirty-segment update), Encoder reads the store's
// committed shared transform and clip tables directly so items keep their exact global slots.
func (e *Encoder) BeginScene(txn *SceneTxn, sharedTables bool) {
	if e == nil || txn == nil {
		return
	}
	e.seg = nil
	scale := txn.Scale
	if scale <= 0 {
		scale = 1
	}
	e.snap = nil
	e.txn = txn
	e.snapGen = txn.Gen
	e.scale = scale
	e.resetStacks()

	if sharedTables {
		txn.HasSharedXFs = true
		txn.HasOSLayers = true
		txn.Transforms = append(txn.Transforms[:0], scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, scale, false))
		txn.TransformNodes = append(txn.TransformNodes[:0], TransformNode{Local2D: scene.IdentityTransform()})
		txn.Clips = txn.Clips[:0]
		e.readXFs = nil
		e.readClips = nil
	} else if txn.store != nil {
		e.readXFs = txn.store.sharedXFs
		e.readClips = txn.store.sharedClips
	} else {
		e.readXFs = nil
		e.readClips = nil
	}
	e.openNextSegment()
}

// EndScene detaches Encoder from the active SceneTxn.
func (e *Encoder) EndScene() {
	if e == nil {
		return
	}
	e.seg = nil
	e.txn = nil
	e.readXFs = nil
	e.readClips = nil
}

func (e *Encoder) openNextSegment() {
	if e == nil || e.txn == nil {
		return
	}
	p := e.txn.acquireOpenPayload()
	p.BaseXF = e.curTransform
	p.BaseClip = e.curClip
	e.seg = p
	e.curSpan = 0
	clear(e.metricMap)
}

// SegmentHasContent reports whether any primitive, layer op, hit, bind, anchor,
// accessibility node, or viewport has been encoded into the currently open segment.
func (e *Encoder) SegmentHasContent() bool {
	if e == nil || e.seg == nil {
		return false
	}
	return e.seg.hasContent()
}

// SegmentLayerOpCount returns the number of LayerOps encoded into the currently open segment.
func (e *Encoder) SegmentLayerOpCount() int {
	if e == nil {
		return 0
	}
	if e.seg != nil {
		return len(e.seg.LayerOps)
	}
	if e.snap != nil {
		return len(e.snap.Scene.LayerOps)
	}
	return 0
}

// SegmentSpanCount returns the number of Spans encoded into the currently open segment.
func (e *Encoder) SegmentSpanCount() int {
	if e == nil {
		return 0
	}
	if e.seg != nil {
		return len(e.seg.Spans)
	}
	if e.snap != nil {
		return len(e.snap.Scene.Spans)
	}
	return 0
}

// OpenSegmentBase returns the inherited BaseXF and BaseClip captured when the open segment began.
func (e *Encoder) OpenSegmentBase() (uint16, int32) {
	if e == nil || e.seg == nil {
		return 0, scene.ClipNone
	}
	return e.seg.BaseXF, e.seg.BaseClip
}

// ResetOpenSegmentBase discards the open segment's base XF/clip capture when it is still empty
// (used after reusing a retained segment so the next chrome segment inherits current state).
func (e *Encoder) ResetOpenSegmentBase() {
	if e == nil || e.seg == nil || e.seg.hasContent() {
		return
	}
	e.seg.BaseXF = e.curTransform
	e.seg.BaseClip = e.curClip
}

// CommitSegment seals the currently open store-owned segment payload, attaches it to the
// active SceneTxn under id (with optional dynamic headroom and local damage), and opens
// a fresh pooled segment payload for subsequent emissions. Zero slice copies occur.
func (e *Encoder) CommitSegment(id SegmentID, originX, originY float32, devOn, dynamic bool, localDmg []geom.RectF) {
	if e == nil || e.txn == nil || e.seg == nil {
		return
	}
	p := e.seg
	p.OriginX, p.OriginY = originX, originY
	p.DevOn = devOn
	if devOn && len(p.Items) > 0 && len(p.DevItemToNode) < len(p.Items) {
		for len(p.DevItemToNode) < len(p.Items) {
			p.DevItemToNode = append(p.DevItemToNode, 0)
		}
	}
	e.txn.commitOpenPayload(id, p, dynamic, localDmg)
	e.seg = nil
	e.openNextSegment()
}

// SetSegmentContext sets the encoder's active transform/clip/axis-clip context directly
// for re-encoding an existing retained segment in place against the store's shared tables.
func (e *Encoder) SetSegmentContext(xfIdx uint16, clipIdx int32, axisRect bool, axisClip [4]float32, inDynamicXF bool) {
	if e == nil {
		return
	}
	e.xfStack = e.xfStack[:0]
	e.clipStack = e.clipStack[:0]
	e.clipMeta = e.clipMeta[:0]
	e.spanStack = e.spanStack[:0]
	e.curTransform = xfIdx
	e.curClip = clipIdx
	e.curSpan = 0
	e.dynamicClipDepth = 0
	if inDynamicXF {
		e.dynamicXFDepth = 1
	} else {
		e.dynamicXFDepth = 0
	}
	if axisRect && clipIdx >= 0 {
		e.clipMeta = append(e.clipMeta, clipMetaEntry{
			axisRect:   true,
			xfIdx:      xfIdx,
			dynXFDepth: e.dynamicXFDepth,
			rect:       axisClip,
			parentIdx:  scene.ClipNone,
			parentMeta: -1,
		})
	}
	if e.seg != nil {
		e.seg.BaseXF = xfIdx
		e.seg.BaseClip = clipIdx
	}
}

// CurrentClipSnap returns the active ClipNode if curClip >= 0.
func (e *Encoder) CurrentClipSnap() (has bool, node scene.ClipNode) {
	if e == nil || e.curClip < 0 {
		return false, scene.ClipNode{}
	}
	clips := e.clips()
	if int(e.curClip) >= len(clips) {
		return false, scene.ClipNode{}
	}
	return true, clips[e.curClip]
}

// AxisClipSnap reports whether the top of the clip stack is a collapsed axis-aligned rect clip at the active transform.
func (e *Encoder) AxisClipSnap() (bool, [4]float32) {
	if e == nil || len(e.clipMeta) == 0 || e.curClip < 0 {
		return false, [4]float32{}
	}
	top := e.clipMeta[len(e.clipMeta)-1]
	if !top.axisRect || top.xfIdx != e.curTransform || top.parentIdx != scene.ClipNone {
		return false, [4]float32{}
	}
	return true, top.rect
}

// OpenSegmentLocalBounds returns the untransformed local-space bounding box of items in the open segment.
func (e *Encoder) OpenSegmentLocalBounds() (geom.RectF, bool) {
	if e == nil || e.seg == nil {
		return geom.RectF{}, false
	}
	return computeSliceLocalBounds(e.seg.Items, e.seg.Bounds, 0)
}

// OpenSegmentScreenBounds returns the projected screen-space bounding box of items and LayerOps in the open segment.
func (e *Encoder) OpenSegmentScreenBounds() (geom.RectF, bool) {
	if e == nil || e.seg == nil {
		return geom.RectF{}, false
	}
	return computeSliceScreenBounds(e.seg.Items, e.seg.Bounds, e.seg.LayerOps, e.transforms(), 0, 0)
}

func computeSliceLocalBounds(items []scene.Item, bounds []scene.CullBounds, itemStart int) (geom.RectF, bool) {
	var out geom.RectF
	has := false
	for i := itemStart; i < len(items) && i < len(bounds); i++ {
		bd := bounds[i]
		if bd.LX1 <= bd.LX0 || bd.LY1 <= bd.LY0 {
			continue
		}
		lb := geom.RectF{X: float64(bd.LX0), Y: float64(bd.LY0), W: float64(bd.LX1 - bd.LX0), H: float64(bd.LY1 - bd.LY0)}
		if !has {
			out, has = lb, true
		} else {
			out = unionRectF(out, lb)
		}
	}
	return out, has
}

func computeSliceScreenBounds(items []scene.Item, bounds []scene.CullBounds, layerOps []scene.LayerOp, xfs []scene.TransformGPU, itemStart, layerOpStart int) (geom.RectF, bool) {
	var out geom.RectF
	has := false
	addRect := func(r geom.RectF) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if !has {
			out, has = r, true
		} else {
			out = unionRectF(out, r)
		}
	}
	for i := itemStart; i < len(items) && i < len(bounds); i++ {
		bd := bounds[i]
		if bd.LX1 <= bd.LX0 || bd.LY1 <= bd.LY0 {
			continue
		}
		xfIdx, _ := scene.UnpackXFFlags(bd.XFFlags)
		lb := geom.RectF{X: float64(bd.LX0), Y: float64(bd.LY0), W: float64(bd.LX1 - bd.LX0), H: float64(bd.LY1 - bd.LY0)}
		if int(xfIdx) < len(xfs) {
			if pr, ok := scene.ProjectRectH(xfs[xfIdx], lb); ok {
				addRect(pr)
				continue
			}
		}
		addRect(lb)
	}
	for i := layerOpStart; i < len(layerOps); i++ {
		addRect(layerOps[i].Bounds)
	}
	return out, has
}

// ComputeRangeLocalBounds returns the untransformed local-space bounding box of items since itemStart.
func ComputeRangeLocalBounds(sc *scene.GPUScene, itemStart int) (geom.RectF, bool) {
	if sc == nil {
		return geom.RectF{}, false
	}
	return computeSliceLocalBounds(sc.Items, sc.Bounds, itemStart)
}

// ComputeRangeScreenBounds returns the projected screen-space bounding box of items/LayerOps since itemStart.
func ComputeRangeScreenBounds(sc *scene.GPUScene, itemStart, layerOpStart int) (geom.RectF, bool) {
	if sc == nil {
		return geom.RectF{}, false
	}
	return computeSliceScreenBounds(sc.Items, sc.Bounds, sc.LayerOps, sc.Transforms, itemStart, layerOpStart)
}
