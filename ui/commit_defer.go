package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/sys/input"
)

type layoutScrollCtx struct {
	scrollNode NodeID
	axes       ScrollAxes
	sx         float32
	sy         float32
	vpW        float32
	vpH        float32
	relX       float32
	relY       float32
	invalid    bool
}

type deferredSubtreeEntry struct {
	node      NodeID
	scrollAnc NodeID
	relX      float32
	relY      float32
	w         float32
	h         float32
	ox        float32
	oy        float32
	layer     scene.LayerID
	invalid   bool
}

func (v *View) isScrollRectOffscreenFrom(sc layoutScrollCtx, relX, relY, w, h float32) bool {
	if sc.axes&ScrollVertical != 0 && sc.vpH > 0 {
		if relY+h < sc.sy-scrollDeferOverscan || relY > sc.sy+sc.vpH+scrollDeferOverscan {
			return true
		}
	}
	if sc.axes&ScrollHorizontal != 0 && sc.vpW > 0 {
		if relX+w < sc.sx-scrollDeferOverscan || relX > sc.sx+sc.vpW+scrollDeferOverscan {
			return true
		}
	}
	return false
}

func (v *View) subtreeHasPortalOrAnchor(id NodeID) bool {
	if v.liveAnchors == 0 && len(v.portalConfigs) <= 1 {
		return false
	}
	return v.scanSubtreePortalOrAnchor(id)
}

func (v *View) scanSubtreePortalOrAnchor(id NodeID) bool {
	n := v.nodes.at(int(id))
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if cl.anchorIdx != 0 {
			return true
		}
		if cl.hookIdx != 0 {
			hk := v.nodeHooks.at(int(cl.hookIdx))
			if hk.rtAnchorIdx != 0 {
				return true
			}
			if hk.interactIdx != 0 && v.interacts.at(int(hk.interactIdx)).hasPortal {
				return true
			}
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if v.scanSubtreePortalOrAnchor(ch) {
			return true
		}
	}
	return false
}

func (v *View) fixedBoundaryHeight(id NodeID) (float32, bool) {
	cur := id
	for cur != 0 && int(cur) < v.nodes.len() {
		n := v.nodes.at(int(cur))
		if n.kind == nodeScope {
			ch := n.firstChild
			if ch != 0 && v.nodes.at(int(ch)).nextSibling == 0 {
				cur = ch
				continue
			}
			return 0, false
		}
		if n.isCollapsed() || n.isFloat() || v.nodeNeedsLayer(cur, n) || v.isPortalNode(cur) ||
			n.layoutFlags&(layoutFlagOnLayout|layoutFlagCustom) != 0 {
			return 0, false
		}
		szH := n.sizeAt(1)
		if szH.Kind != SizeFixed {
			return 0, false
		}
		h := max(szH.Val, 0)
		if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).extraIdx != 0 {
			_, _, minH, maxH, _ := v.sizeLimits(cur, 0, math.MaxFloat32)
			h = min(max(h, minH), maxH)
		}
		return h, true
	}
	return 0, false
}

func (v *View) ensureDeferredSubtreeIdx(id NodeID) {
	if int(id) >= len(v.deferredSubtreeIdx) {
		need := int(id) + 1
		if need <= cap(v.deferredSubtreeIdx) {
			oldLen := len(v.deferredSubtreeIdx)
			v.deferredSubtreeIdx = v.deferredSubtreeIdx[:need]
			clear(v.deferredSubtreeIdx[oldLen:])
		} else {
			newCap := max(cap(v.deferredSubtreeIdx)*2, need)
			grown := make([]uint32, need, newCap)
			copy(grown, v.deferredSubtreeIdx)
			v.deferredSubtreeIdx = grown
		}
	}
}

func (v *View) upsertDeferredSubtree(e deferredSubtreeEntry) {
	if sn := e.scrollAnc; sn != 0 && int(sn) < v.nodes.len() && v.nodes.at(int(sn)).coldLayout != 0 {
		if scIdx := v.coldLayouts.at(int(v.nodes.at(int(sn)).coldLayout)).scrollIdx; scIdx != 0 {
			v.coldScrolls[scIdx].deferredSubtreePosValid = false
		}
	}
	v.deferredSubtreesDirty = true
	foundAnc := false
	for _, anc := range v.deferredSubtreeScrollAncs {
		if anc == e.scrollAnc {
			foundAnc = true
			break
		}
	}
	if !foundAnc {
		v.deferredSubtreeScrollAncs = append(v.deferredSubtreeScrollAncs, e.scrollAnc)
	}
	v.ensureDeferredSubtreeIdx(e.node)
	if idx1 := v.deferredSubtreeIdx[e.node]; idx1 != 0 {
		pos := int(idx1) - 1
		if pos < len(v.deferredSubtrees) && v.deferredSubtrees[pos].node == e.node {
			v.deferredSubtrees[pos] = e
			return
		}
	}
	v.deferredSubtrees = append(v.deferredSubtrees, e)
	v.deferredSubtreeIdx[e.node] = uint32(len(v.deferredSubtrees))
}

func (v *View) removeDeferredSubtreeAt(i int) {
	nid := v.deferredSubtrees[i].node
	last := len(v.deferredSubtrees) - 1
	if i != last {
		moved := v.deferredSubtrees[last]
		v.deferredSubtrees[i] = moved
		if int(moved.node) < len(v.deferredSubtreeIdx) {
			v.deferredSubtreeIdx[moved.node] = uint32(i + 1)
		}
	}
	v.deferredSubtrees = v.deferredSubtrees[:last]
	if int(nid) < len(v.deferredSubtreeIdx) {
		v.deferredSubtreeIdx[nid] = 0
	}
}

func (v *View) removeDeferredSubtree(id NodeID) {
	if id == 0 || int(id) >= len(v.deferredSubtreeIdx) {
		return
	}
	pos := int(v.deferredSubtreeIdx[id]) - 1
	if pos < 0 || pos >= len(v.deferredSubtrees) || v.deferredSubtrees[pos].node != id {
		v.deferredSubtreeIdx[id] = 0
		return
	}
	v.removeDeferredSubtreeAt(pos)
}

func (v *View) syncDeferredSubtrees() {
	if len(v.deferredSubtrees) == 0 {
		v.deferredSubtreesDirty = false
		v.deferredSubtreeScrollAncs = v.deferredSubtreeScrollAncs[:0]
		return
	}
	if !v.deferredSubtreesDirty {
		anyChanged := len(v.deferredSubtreeScrollAncs) == 0
		for _, anc := range v.deferredSubtreeScrollAncs {
			if anc == 0 || int(anc) >= v.nodes.len() || !v.nodes.at(int(anc)).isAlive() || v.nodes.at(int(anc)).coldLayout == 0 {
				anyChanged = true
				break
			}
			scIdx := v.coldLayouts.at(int(v.nodes.at(int(anc)).coldLayout)).scrollIdx
			if scIdx == 0 {
				anyChanged = true
				break
			}
			cs := &v.coldScrolls[scIdx]
			if !cs.deferredSubtreePosValid {
				anyChanged = true
				break
			}
			sx, sy := v.nodeScrollOffset(anc)
			if sx != cs.deferredSubtreeSX || sy != cs.deferredSubtreeSY {
				anyChanged = true
				break
			}
		}
		if !anyChanged {
			return
		}
	}
	v.deferredSubtreesDirty = false
	v.deferredSubtreeScans++
	v.deferredSubtreeScrollAncs = v.deferredSubtreeScrollAncs[:0]

	var moved [8]NodeID
	var movedSX [8]float32
	var movedSY [8]float32
	movedCount := 0
	var lastAnc NodeID
	var lastSX, lastSY float32
	var lastStatic bool

	for i := 0; i < len(v.deferredSubtrees); {
		e := v.deferredSubtrees[i]
		id := e.node
		if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() || !v.nodes.at(int(id)).isVisible() {
			v.removeDeferredSubtreeAt(i)
			continue
		}
		clIdx := v.nodes.at(int(id)).coldLayout
		if clIdx == 0 || v.coldLayouts.at(int(clIdx)).layoutState&coldLayoutDeferred == 0 {
			v.removeDeferredSubtreeAt(i)
			continue
		}
		anc := e.scrollAnc
		if anc == lastAnc && lastStatic {
			i++
			continue
		}
		aliveAnc := anc != 0 && int(anc) < v.nodes.len() && v.nodes.at(int(anc)).isAlive() &&
			v.nodes.at(int(anc)).coldLayout != 0 && v.coldLayouts.at(int(v.nodes.at(int(anc)).coldLayout)).scrollIdx != 0
		if !aliveAnc || e.invalid {
			v.removeDeferredSubtreeAt(i)
			v.materializeDeferredSubtree(e)
			continue
		}
		scIdx := v.coldLayouts.at(int(v.nodes.at(int(anc)).coldLayout)).scrollIdx
		cs := &v.coldScrolls[scIdx]
		var sx, sy float32
		if anc == lastAnc {
			sx, sy = lastSX, lastSY
		} else {
			sx, sy = v.nodeScrollOffset(anc)
			lastAnc = anc
			lastSX, lastSY = sx, sy
			lastStatic = cs.deferredSubtreePosValid && sx == cs.deferredSubtreeSX && sy == cs.deferredSubtreeSY
			if lastStatic {
				i++
				continue
			}
			recorded := false
			for m := range movedCount {
				if moved[m] == anc {
					recorded = true
					break
				}
			}
			if !recorded && movedCount < len(moved) {
				moved[movedCount] = anc
				movedSX[movedCount] = sx
				movedSY[movedCount] = sy
				movedCount++
			}
		}
		vpW, vpH := v.nodes.at(int(anc)).rect[2], v.nodes.at(int(anc)).rect[3]
		off := (cs.axes&ScrollVertical != 0 && vpH > 0 && (e.relY+e.h < sy-scrollDeferOverscan || e.relY > sy+vpH+scrollDeferOverscan)) ||
			(cs.axes&ScrollHorizontal != 0 && vpW > 0 && (e.relX+e.w < sx-scrollDeferOverscan || e.relX > sx+vpW+scrollDeferOverscan))
		if off {
			keptAnc := false
			for _, existing := range v.deferredSubtreeScrollAncs {
				if existing == anc {
					keptAnc = true
					break
				}
			}
			if !keptAnc {
				v.deferredSubtreeScrollAncs = append(v.deferredSubtreeScrollAncs, anc)
			}
			i++
			continue
		}
		v.removeDeferredSubtreeAt(i)
		v.materializeDeferredSubtree(e)
	}
	for m := range movedCount {
		anc := moved[m]
		if int(anc) < v.nodes.len() && v.nodes.at(int(anc)).coldLayout != 0 {
			if scIdx := v.coldLayouts.at(int(v.nodes.at(int(anc)).coldLayout)).scrollIdx; scIdx != 0 {
				v.coldScrolls[scIdx].deferredSubtreeSX = movedSX[m]
				v.coldScrolls[scIdx].deferredSubtreeSY = movedSY[m]
				v.coldScrolls[scIdx].deferredSubtreePosValid = true
			}
		}
	}
	if v.hitOrderDirty {
		v.syncHitRegionOrders()
	}
}

func (v *View) materializeDeferredSubtree(e deferredSubtreeEntry) {
	id := e.node
	n := v.nodes.at(int(id))
	clIdx := n.coldLayout
	if clIdx == 0 {
		return
	}
	cl := *v.coldLayouts.at(int(clIdx))
	v.coldLayouts.at(int(clIdx)).layoutState = (cl.layoutState &^ coldLayoutDeferred) | coldLayoutMaterialized

	prevBypass := v.layoutDeferBypass
	v.layoutDeferBypass = true
	v.nodes.at(int(id)).dirty |= nodeDirtyLayout | nodeDirtyCommit
	v.layoutNodeAt(id, n.rect[0], n.rect[1], cl.memoAvailW, cl.memoAvailH,
		cl.memoFlags&memoForceW != 0, cl.memoFlags&memoForceH != 0, false, cl.memoFlags&memoRTL != 0)
	v.layoutDeferBypass = prevBypass

	v.nodes.at(int(id)).dirty |= nodeDirtyCommit
	sctx := v.resolveScrollCtxForContainer(v.nodes.at(int(id)).parent)
	v.commitUnlayeredContainer(id, e.layer, e.ox, e.oy, sctx)
	if v.hasHitSubtree(id) {
		v.hitOrderDirty = true
	}
	if v.surf != nil {
		v.surf.MarkDirty(input.DirtyPaint)
	}
}
