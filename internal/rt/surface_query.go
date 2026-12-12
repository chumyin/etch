package rt

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt/hit"
)

func (s *Surface) projectWithXF(xfIdx uint16, r geom.RectF) geom.RectF {
	if int(xfIdx) < len(s.workScene.Transforms) {
		if pr, ok := scene.ProjectRectH(s.workScene.Transforms[xfIdx], r); ok {
			return pr
		}
	}
	return r
}

func (s *Surface) lookupNodeGeo(nodeID uint64, gen uint32, checkGen, preferAccess bool) (geom.RectF, uint16, bool) {
	if preferAccess && s.access != nil {
		if g, ok := s.access.LookupGeo(nodeID); ok {
			return g.Local, g.XFIdx, true
		}
	}
	if s.hitIdx != nil {
		var reg hit.Region
		var ok bool
		if checkGen {
			reg, ok = s.hitIdx.Lookup(nodeID, gen)
		} else {
			reg, ok = s.hitIdx.LookupNode(nodeID)
		}
		if ok {
			return reg.Bounds, reg.XFIdx, true
		}
	}
	if !preferAccess && s.access != nil {
		if g, ok := s.access.LookupGeo(nodeID); ok {
			return g.Local, g.XFIdx, true
		}
	}
	return geom.RectF{}, 0, false
}

// ResolveAnchor projects nodeID's layout anchor through live L1 transforms into surface DIPs.
func (s *Surface) ResolveAnchor(nodeID uint64) (geom.RectF, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, false
	}
	anchors := s.workScene.Anchors
	xfs := s.workScene.Transforms
	if idx, ok := s.anchorIdx[nodeID]; ok && idx < len(anchors) && anchors[idx].NodeID == nodeID {
		a := anchors[idx]
		if a.Visible && int(a.XFIdx) < len(xfs) {
			return scene.ProjectRectH(xfs[a.XFIdx], a.LocalRect)
		}
		return geom.RectF{}, false
	}
	for _, a := range anchors {
		if a.NodeID == nodeID {
			if a.Visible && int(a.XFIdx) < len(xfs) {
				return scene.ProjectRectH(xfs[a.XFIdx], a.LocalRect)
			}
			return geom.RectF{}, false
		}
	}
	return geom.RectF{}, false
}

func (s *Surface) findRectSizeBind(nodeID uint64, gen uint32) (bounds geom.RectF, w, h float64, xf uint16, ok bool) {
	if s.curMeta == nil {
		return geom.RectF{}, 0, 0, 0, false
	}
	for i := range s.curMeta.ChannelBinds {
		cb := &s.curMeta.ChannelBinds[i]
		if cb.TargetKind == TargetRectSize && cb.NodeID == nodeID && cb.NodeGen == gen && int(cb.ItemSlot) < len(s.workScene.Items) {
			it := &s.workScene.Items[cb.ItemSlot]
			xf, _ = scene.UnpackXFFlags(it.XFFlags)
			return cb.Bounds, float64(max(it.Geom[2]-cb.FromScalar[0], 0)), float64(max(it.Geom[3]-cb.FromScalar[1], 0)), xf, true
		}
	}
	return geom.RectF{}, 0, 0, 0, false
}

// ResolveNodeBoundsSync returns nodeID's live L1-transformed surface bounds for synchronous L1/L2 callers.
func (s *Surface) ResolveNodeBoundsSync(nodeID uint64, gen uint32) (geom.RectF, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, false
	}
	if r, ok := s.ResolveAnchor(nodeID); ok {
		return r, true
	}
	b, xfIdx, ok := s.lookupNodeGeo(nodeID, gen, true, false)
	if cbBounds, w, h, cbXF, hasBind := s.findRectSizeBind(nodeID, gen); hasBind {
		if !ok {
			b, xfIdx, ok = cbBounds, cbXF, true
		}
		b.W, b.H = w, h
	}
	if !ok {
		return geom.RectF{}, false
	}
	return s.projectWithXF(xfIdx, b), true
}

// ProjectNodeRect transforms node-local bounds through live L1 transforms into surface DIPs.
func (s *Surface) ProjectNodeRect(nodeID uint64, gen uint32, local geom.RectF) (geom.RectF, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, false
	}
	base, xfIdx, ok := s.lookupNodeGeo(nodeID, gen, true, false)
	if !ok {
		return geom.RectF{}, false
	}
	xfLocal := geom.RectF{X: base.X + local.X, Y: base.Y + local.Y, W: local.W, H: local.H}
	return s.projectWithXF(xfIdx, xfLocal), true
}

// WorldToLocalNode maps surface coordinates into nodeID's local coordinate space using live L1 transforms.
func (s *Surface) WorldToLocalNode(nodeID uint64, wx, wy float64) (float64, float64, bool) {
	if s == nil || nodeID == 0 || s.hitIdx == nil || wx != wx || wy != wy {
		return 0, 0, false
	}
	return s.hitIdx.WorldToLocal(nodeID, wx, wy, s.workScene.Transforms)
}
