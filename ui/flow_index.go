package ui

import (
	"math"
	"sort"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/sys/input"
)

const (
	flowIndexMinChildren = 32
	maxTextBlockPool     = 128
	flowWindowLeadMargin = float32(64)
)

type flowSpan struct {
	id    NodeID
	start float32
	end   float32
}

type nodeFlowIndex struct {
	owner         NodeID
	spans         []flowSpan
	liveNodes     []NodeID
	inkPad        float32
	maxItemLen    float32
	visStart      int
	visEnd        int
	winLo         float32
	winHi         float32
	winValid      bool
	scrollAnc     NodeID
	lastSX        float32
	lastSY        float32
	relX          float32
	relY          float32
	effLayer      scene.LayerID
	ox            float32
	oy            float32
	horiz         bool
	windowed      bool
	valid         bool
	hasChildLayer bool
}

func (fi *nodeFlowIndex) containsLive(id NodeID) bool {
	if fi == nil || !fi.windowed {
		return true
	}
	for _, nid := range fi.liveNodes {
		if nid == id {
			return true
		}
	}
	return false
}

func (v *View) allocFlowIndex(id NodeID, cl *coldLayout) *nodeFlowIndex {
	if cl.flowIdx != 0 {
		fi := &v.flowIndices[cl.flowIdx]
		fi.owner = id
		return fi
	}
	var idx uint32
	if n := len(v.freeFlowIdx); n > 0 {
		idx = v.freeFlowIdx[n-1]
		v.freeFlowIdx = v.freeFlowIdx[:n-1]
	} else {
		idx = uint32(len(v.flowIndices))
		v.flowIndices = appendSlab(v.flowIndices, nodeFlowIndex{})
	}
	fi := &v.flowIndices[idx]
	spans := fi.spans[:0]
	live := fi.liveNodes[:0]
	*fi = nodeFlowIndex{
		owner:     id,
		spans:     spans,
		liveNodes: live,
	}
	cl.flowIdx = idx
	return fi
}

func (v *View) freeFlowIndex(id NodeID, cl *coldLayout) {
	if cl.flowIdx == 0 {
		return
	}
	idx := cl.flowIdx
	v.removeFlowContainer(id)
	fi := &v.flowIndices[idx]
	spans := fi.spans[:0]
	live := fi.liveNodes[:0]
	*fi = nodeFlowIndex{
		spans:     spans,
		liveNodes: live,
	}
	v.freeFlowIdx = append(v.freeFlowIdx, idx)
	cl.flowIdx = 0
}

func (v *View) addFlowContainer(id NodeID) {
	for _, existing := range v.flowContainers {
		if existing == id {
			return
		}
	}
	v.flowContainers = append(v.flowContainers, id)
}

func (v *View) removeFlowContainer(id NodeID) {
	for i, existing := range v.flowContainers {
		if existing == id {
			last := len(v.flowContainers) - 1
			v.flowContainers[i] = v.flowContainers[last]
			v.flowContainers = v.flowContainers[:last]
			return
		}
	}
}

func (v *View) clearFlowWindowState(parent NodeID, fi *nodeFlowIndex) {
	if fi == nil || !fi.windowed {
		return
	}
	fi.windowed = false
	fi.visStart = 0
	fi.visEnd = 0
	fi.winLo = 0
	fi.winHi = 0
	fi.winValid = false
	fi.liveNodes = fi.liveNodes[:0]
	fi.scrollAnc = 0
	fi.effLayer = 0
	fi.hasChildLayer = false
	v.removeFlowContainer(parent)
}

func (v *View) hasDeferBlockerSubtree(id NodeID) bool {
	w := int(id >> 6)
	return w < len(v.deferBlockerBits) && (v.deferBlockerBits[w]&(uint64(1)<<(id&63))) != 0
}

func (v *View) markDeferBlockerSubtree(id NodeID) {
	if id == 0 {
		return
	}
	if need := int(v.nodes.len()>>6) + 1; len(v.deferBlockerBits) < need {
		if need <= cap(v.deferBlockerBits) {
			oldLen := len(v.deferBlockerBits)
			v.deferBlockerBits = v.deferBlockerBits[:need]
			clear(v.deferBlockerBits[oldLen:])
		} else {
			newCap := max(cap(v.deferBlockerBits)*2, need, 16)
			grown := make([]uint64, need, newCap)
			copy(grown, v.deferBlockerBits)
			v.deferBlockerBits = grown
		}
	}
	for cur := id; cur != 0 && int(cur) < v.nodes.len(); cur = v.nodes.at(int(cur)).parent {
		w := int(cur >> 6)
		mask := uint64(1) << (cur & 63)
		if v.deferBlockerBits[w]&mask != 0 {
			break
		}
		v.deferBlockerBits[w] |= mask
	}
}

func (v *View) clearDeferBlockerBit(id NodeID) {
	w := int(id >> 6)
	if w < len(v.deferBlockerBits) {
		v.deferBlockerBits[w] &^= uint64(1) << (id & 63)
	}
}

// subtreeHasDeferBlocker reports whether id's subtree contains anchors, portals,
// sticky elements, text inputs, or OnLayout callbacks that should not be layout-deferred.
func (v *View) subtreeHasDeferBlocker(id NodeID) bool {
	if !v.hasDeferBlockerSubtree(id) {
		return false
	}
	if v.scanSubtreeDeferBlocker(id) {
		return true
	}
	v.clearDeferBlockerBit(id)
	return false
}

func (v *View) scanSubtreeDeferBlocker(id NodeID) bool {
	n := v.nodes.at(int(id))
	if n.layoutFlags&layoutFlagOnLayout != 0 {
		return true
	}
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if cl.anchorIdx != 0 || cl.stickyIdx != 0 {
			return true
		}
		if cl.hookIdx != 0 {
			hk := v.nodeHooks.at(int(cl.hookIdx))
			if hk.rtAnchorIdx != 0 || hk.onLayout != nil {
				return true
			}
			if hk.interactIdx != 0 {
				in := v.interacts.at(int(hk.interactIdx))
				if in.hasPortal || in.textInputIdx != 0 {
					return true
				}
			}
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if v.scanSubtreeDeferBlocker(ch) {
			return true
		}
	}
	return false
}

func (v *View) itemInkPad(id NodeID, horiz bool) float32 {
	var pad float32
	cur := id
	for depth := 0; depth < 2 && cur != 0 && int(cur) < v.nodes.len(); depth++ {
		n := v.nodes.at(int(cur))
		if n.coldPaint != 0 {
			cp := v.coldPaints.at(int(n.coldPaint))
			for sIdx := cp.shadowIdx; sIdx != 0; sIdx = v.coldShadows.at(int(sIdx)).next {
				sh := v.coldShadows.at(int(sIdx)).shadow
				if !sh.active() || sh.Inset {
					continue
				}
				off := sh.OffsetY
				if horiz {
					off = sh.OffsetX
				}
				if off < 0 {
					off = -off
				}
				ext := off + max(sh.Spread, 0) + max(sh.Blur, 0)*2.5
				if ext > pad {
					pad = ext
				}
			}
			if cp.borderIdx != 0 {
				cb := v.coldBorders.at(int(cp.borderIdx)).border
				if cb.active() && cb.Position != BorderInside {
					bw := cb.Width
					if cb.Sides != ([4]float32{}) {
						if horiz {
							bw = max(cb.Sides[1], cb.Sides[3])
						} else {
							bw = max(cb.Sides[0], cb.Sides[2])
						}
					}
					if cb.Position == BorderCenter {
						bw *= 0.5
					}
					if bw > pad {
						pad = bw
					}
				}
			}
		}
		if n.kind == nodeScope && n.firstChild != 0 && v.nodes.at(int(n.firstChild)).nextSibling == 0 {
			cur = n.firstChild
			continue
		}
		break
	}
	return pad
}

func (v *View) flowChildDisqualified(ch NodeID) bool {
	cn := v.nodes.at(int(ch))
	if cn.zOrder != 0 || v.isEffectiveFloat(ch) || v.isPortalNode(ch) {
		return true
	}
	if cn.coldLayout != 0 {
		cl := v.coldLayouts.at(int(cn.coldLayout))
		if cl.stickyIdx != 0 && v.coldStickies[cl.stickyIdx].flags&stickyActive != 0 {
			return true
		}
	}
	if cn.kind == nodeScope && cn.firstChild != 0 && v.nodes.at(int(cn.firstChild)).nextSibling == 0 {
		inner := cn.firstChild
		in := v.nodes.at(int(inner))
		if in.zOrder != 0 || v.isEffectiveFloat(inner) || v.isPortalNode(inner) {
			return true
		}
		if in.coldLayout != 0 {
			cl := v.coldLayouts.at(int(in.coldLayout))
			if cl.stickyIdx != 0 && v.coldStickies[cl.stickyIdx].flags&stickyActive != 0 {
				return true
			}
		}
	}
	return false
}

func (v *View) updateNodeFlowIndex(parent NodeID, horizontal, rtl, hasFloat bool) {
	n := v.nodes.at(int(parent))
	invalidate := func() {
		if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).flowIdx != 0 {
			fi := &v.flowIndices[v.coldLayouts.at(int(n.coldLayout)).flowIdx]
			fi.valid = false
			fi.spans = fi.spans[:0]
			v.clearFlowWindowState(parent, fi)
		}
	}
	if rtl || hasFloat || v.isPortalNode(parent) || n.firstChild == 0 {
		invalidate()
		return
	}
	// Quick lower-bound check without touching coldLayout until we know child count >= flowIndexMinChildren.
	visCount := 0
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isTransparentEmptyScope(ch) {
			continue
		}
		visCount++
		if visCount >= flowIndexMinChildren {
			break
		}
	}
	if visCount < flowIndexMinChildren {
		invalidate()
		return
	}

	cl := v.allocColdLayout(v.nodes.at(int(parent)))
	fi := v.allocFlowIndex(parent, cl)
	fi.spans = fi.spans[:0]
	fi.horiz = horizontal
	fi.inkPad = 0
	fi.maxItemLen = 0
	prevStart := float32(-math.MaxFloat32)

	for ch := v.nodes.at(int(parent)).firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isTransparentEmptyScope(ch) {
			continue
		}
		if v.flowChildDisqualified(ch) {
			fi.valid = false
			fi.spans = fi.spans[:0]
			v.clearFlowWindowState(parent, fi)
			return
		}
		var start, sz float32
		if horizontal {
			start, sz = cn.rect[0], cn.rect[2]
		} else {
			start, sz = cn.rect[1], cn.rect[3]
		}
		if sz < 0 {
			sz = 0
		}
		end := start + sz
		if start < prevStart {
			fi.valid = false
			fi.spans = fi.spans[:0]
			v.clearFlowWindowState(parent, fi)
			return
		}
		prevStart = start
		if sz > fi.maxItemLen {
			fi.maxItemLen = sz
		}
		if pad := v.itemInkPad(ch, horizontal); pad > fi.inkPad {
			fi.inkPad = pad
		}
		fi.spans = append(fi.spans, flowSpan{id: ch, start: start, end: end})
	}

	if len(fi.spans) < flowIndexMinChildren {
		fi.valid = false
		fi.spans = fi.spans[:0]
		v.clearFlowWindowState(parent, fi)
		return
	}
	fi.valid = true
}

func (fi *nodeFlowIndex) searchWindow(lo, hi float32) (int, int) {
	spans := fi.spans
	n := len(spans)
	if n == 0 || hi < lo {
		return 0, 0
	}
	// Starts are monotonic non-decreasing; any span with end >= lo must have
	// start >= lo - maxItemLen.
	searchLo := lo - fi.maxItemLen
	a := sort.Search(n, func(i int) bool {
		return spans[i].start >= searchLo
	})
	for a < n && spans[a].end < lo {
		a++
	}
	b := sort.Search(n-a, func(i int) bool {
		return spans[a+i].start > hi
	}) + a
	return a, b
}

func (v *View) nextFlowMarkGen(maxNode int) uint32 {
	if len(v.flowMarks) <= maxNode {
		need := maxNode + 1
		if need <= cap(v.flowMarks) {
			old := len(v.flowMarks)
			v.flowMarks = v.flowMarks[:need]
			clear(v.flowMarks[old:])
		} else {
			newCap := max(cap(v.flowMarks)*2, need, 64)
			grown := make([]uint32, need, newCap)
			copy(grown, v.flowMarks)
			v.flowMarks = grown
		}
	}
	v.flowMarkGen++
	if v.flowMarkGen == 0 {
		clear(v.flowMarks)
		v.flowMarkGen = 1
	}
	return v.flowMarkGen
}

func (v *View) nextFlowMarkPair(maxNode int) (uint32, uint32) {
	if len(v.flowMarks) <= maxNode {
		need := maxNode + 1
		if need <= cap(v.flowMarks) {
			old := len(v.flowMarks)
			v.flowMarks = v.flowMarks[:need]
			clear(v.flowMarks[old:])
		} else {
			newCap := max(cap(v.flowMarks)*2, need, 64)
			grown := make([]uint32, need, newCap)
			copy(grown, v.flowMarks)
			v.flowMarks = grown
		}
	}
	if v.flowMarkGen >= ^uint32(0)-1 {
		clear(v.flowMarks)
		v.flowMarkGen = 0
	}
	a := v.flowMarkGen + 1
	b := v.flowMarkGen + 2
	v.flowMarkGen = b
	return a, b
}

func (v *View) clearEvictedDirtyBits(id NodeID) {
	v.nodes.at(int(id)).dirty &^= nodeDirtyBuild | nodeDirtyCommit | nodeDirtySubtreeCommit | nodeDirtyStatePaint
	for p := v.nodes.at(int(id)).parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
		v.nodes.at(int(p)).dirty &^= nodeDirtySubtreeCommit
	}
}

func (v *View) isProtectedFromEviction(id NodeID) bool {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return false
	}
	if id == v.focusedNode || id == v.capturedNode || (v.imeActive && id == v.imeNode) {
		return true
	}
	n := v.nodes.at(int(id))
	if n.layer != 0 {
		if v.isPortalNode(id) || v.isTransitionPromoted(id) {
			return true
		}
		if len(v.goMotionLayers) > 0 {
			if _, ok := v.goMotionLayers[n.layer]; ok {
				return true
			}
		}
	}
	if containsNodeID(v.hoverChain, id) || containsNodeID(v.pressedChain, id) {
		return true
	}
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if cl.anchorIdx != 0 {
			return true
		}
		if cl.transIdx != 0 && v.coldTransitions[cl.transIdx].flags&(transFlagActive|transFlagHiddenSource) != 0 {
			return true
		}
		if cl.hookIdx != 0 {
			hk := v.nodeHooks.at(int(cl.hookIdx))
			if hk.rtAnchorIdx != 0 {
				return true
			}
			if hk.interactIdx != 0 {
				in := v.interacts.at(int(hk.interactIdx))
				if in.hasPortal || in.textInputIdx != 0 {
					return true
				}
			}
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if v.isProtectedFromEviction(ch) {
			return true
		}
	}
	return false
}

// evictSubtreeL1 releases L1 scene/text/hit/layer resources for an offscreen item subtree
// while preserving L2 nodes, scopes, signals, and computed layout geometry.
func (v *View) evictSubtreeL1(id NodeID) bool {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return false
	}
	n := v.nodes.at(int(id))
	_, hasMemo := v.getChunkMemo(id)
	if !hasMemo && n.chunk == 0 && n.layer == 0 && n.coldLayer == 0 && n.coldText == 0 && n.coldLayout == 0 && n.firstChild == 0 {
		n.dirty &^= nodeDirtyCommit | nodeDirtySubtreeCommit | nodeDirtyStatePaint
		return false
	}
	freed := false
	if v.surf != nil && v.surf.Scene() != nil {
		sc := v.surf.Scene()
		if n.chunk != 0 {
			sc.FreeChunk(n.chunk)
			n.chunk = 0
			freed = true
		}
		if n.layer != 0 {
			freed = true
		}
		v.cleanupUnlayered(id)
	}
	if n.coldLayout != 0 {
		if len(v.deferredSubtrees) > 0 {
			v.removeDeferredSubtree(id)
		}
		cl := v.coldLayouts.at(int(n.coldLayout))
		cl.layoutState &^= coldLayoutMaterialized
		if cl.hookIdx != 0 && v.nodeHooks.at(int(cl.hookIdx)).hasHitRegion {
			v.removeNodeHitRegion(id)
			freed = true
		}
		if cl.scrollIdx != 0 {
			if v.coldScrolls[cl.scrollIdx].hitSynced {
				v.removeNodeHitRegion(id)
				freed = true
			}
			v.cleanupScrollLayer(n.coldLayout)
		}
		if cl.stickyIdx != 0 {
			v.cleanupStickyLinks(n.coldLayout)
		}
		if cl.hookIdx != 0 && v.nodeHooks.at(int(cl.hookIdx)).drawIdx != 0 {
			v.clearNodeDrawOnHide(id)
			freed = true
		}
		if cl.flowIdx != 0 {
			v.clearFlowWindowState(id, &v.flowIndices[cl.flowIdx])
		}
	}
	if n.coldText != 0 {
		ct := v.coldTexts.at(int(n.coldText))
		if ex := v.coldTextExtraOf(ct); ex != nil {
			if ex.inWindowList {
				v.removeWindowedText(n.coldText)
			}
			if ex.deferredIdx != 0 {
				v.removeDeferredText(n.coldText)
			}
			ex.winActive = false
			ex.deferredSync = false
		}
		if ct.block != nil {
			if len(v.textBlockPool) < maxTextBlockPool {
				ct.block.Recycle()
				v.textBlockPool = append(v.textBlockPool, ct.block)
			} else {
				ct.block.Free()
			}
			ct.block = nil
			freed = true
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if v.evictSubtreeL1(ch) {
			freed = true
		}
	}
	n.dirty &^= nodeDirtyCommit | nodeDirtySubtreeCommit | nodeDirtyStatePaint
	if hasMemo {
		v.delChunkMemo(id)
		freed = true
	}
	return freed
}

func (v *View) subtreeHasDeferredLayout(id NodeID) bool {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return false
	}
	n := v.nodes.at(int(id))
	if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).layoutState&coldLayoutDeferred != 0 {
		return true
	}
	if n.kind == nodeScope && n.firstChild != 0 && v.nodes.at(int(n.firstChild)).nextSibling == 0 {
		ch := n.firstChild
		cn := v.nodes.at(int(ch))
		if cn.coldLayout != 0 && v.coldLayouts.at(int(cn.coldLayout)).layoutState&coldLayoutDeferred != 0 {
			return true
		}
	}
	return false
}

func (v *View) materializeFlowItemLayout(id NodeID) {
	if !v.subtreeHasDeferredLayout(id) {
		return
	}
	n := v.nodes.at(int(id))
	parent := n.parent
	rtl := v.resolveRTL(id, parent != 0 && v.effectiveDir(parent) == DirRTL)
	var availW, availH float32
	var forceW, forceH bool
	if n.coldLayout != 0 {
		cl := *v.coldLayouts.at(int(n.coldLayout))
		availW = cl.memoAvailW
		availH = cl.memoAvailH
		forceW = cl.memoFlags&memoForceW != 0
		forceH = cl.memoFlags&memoForceH != 0
	} else {
		availW, availH = n.rect[2], n.rect[3]
		forceW, forceH = true, true
	}
	prevBypass := v.layoutDeferBypass
	v.layoutDeferBypass = true
	n.dirty |= nodeDirtyLayout | nodeDirtyCommit
	v.layoutNodeAt(id, n.rect[0], n.rect[1], availW, availH, forceW, forceH, false, rtl)
	v.layoutDeferBypass = prevBypass
	v.nodes.at(int(id)).dirty |= nodeDirtyCommit
}

func (v *View) commitFlowItem(ch NodeID, effLayer scene.LayerID, ox, oy float32, sctx commitScrollCtx) bool {
	cn := v.nodes.at(int(ch))
	if !cn.isVisible() {
		v.hideSubtreeResources(ch)
		return false
	}
	if cn.dirty&nodeDirtyBuild != 0 && cn.coldLayout != 0 {
		if v.liveDraws > 0 || v.liveRtAnchors > 0 {
			v.pruneDroppedDrawAndAnchor(ch)
		}
		v.pruneDroppedScroll(ch)
	}
	v.materializeFlowItemLayout(ch)
	cn = v.nodes.at(int(ch))
	chNeedsLayer := v.nodeNeedsLayer(ch, cn)
	chHasDraw := v.nodeHasDraw(cn)
	if !chNeedsLayer && cn.kind != nodeText && !chHasDraw && cn.firstChild != 0 {
		return v.commitUnlayeredContainer(ch, effLayer, ox, oy, sctx)
	}
	return v.commitSubtree(ch, effLayer, ox, oy, sctx, false)
}

func (v *View) tryCommitFlowWindow(parent NodeID, effLayer scene.LayerID, ox, oy float32, sctx commitScrollCtx) (hasLayer bool, handled bool) {
	pn := v.nodes.at(int(parent))
	if pn.coldLayout == 0 {
		return false, false
	}
	fIdx := v.coldLayouts.at(int(pn.coldLayout)).flowIdx
	if fIdx == 0 {
		return false, false
	}
	fi := &v.flowIndices[fIdx]
	canWindow := fi.valid && sctx.scrollNode != 0 && !sctx.invalid && !sctx.hasZoomOrRotate &&
		int(sctx.scrollNode) < v.nodes.len() && v.nodes.at(int(sctx.scrollNode)).coldLayout != 0
	var scAxes ScrollAxes
	if canWindow {
		if scIdx := v.coldLayouts.at(int(v.nodes.at(int(sctx.scrollNode)).coldLayout)).scrollIdx; scIdx != 0 {
			scAxes = v.coldScrolls[scIdx].axes
		}
		if fi.horiz {
			if scAxes&ScrollHorizontal == 0 || sctx.vpW <= 0 {
				canWindow = false
			}
		} else {
			if scAxes&ScrollVertical == 0 || sctx.vpH <= 0 {
				canWindow = false
			}
		}
	}
	if !canWindow {
		v.clearFlowWindowState(parent, fi)
		return false, false
	}

	sx, sy := v.nodeScrollOffset(sctx.scrollNode)
	var lo, hi float32
	if fi.horiz {
		lo = sx - sctx.relX - scrollDeferOverscan - fi.inkPad
		hi = sx - sctx.relX + sctx.vpW + scrollDeferOverscan + fi.inkPad
	} else {
		lo = sy - sctx.relY - scrollDeferOverscan - fi.inkPad
		hi = sy - sctx.relY + sctx.vpH + scrollDeferOverscan + fi.inkPad
	}

	visA, visB := fi.searchWindow(lo, hi)
	gen := v.nextFlowMarkGen(v.nodes.len())
	for i := visA; i < visB; i++ {
		id := fi.spans[i].id
		if int(id) < len(v.flowMarks) {
			v.flowMarks[id] = gen
		}
	}

	v.flowProtScratch = v.flowProtScratch[:0]
	evictBatch := false
	anyFreed := false
	for _, prevID := range fi.liveNodes {
		if prevID == 0 || int(prevID) >= v.nodes.len() || !v.nodes.at(int(prevID)).isAlive() || v.nodes.at(int(prevID)).parent != parent {
			continue
		}
		if int(prevID) < len(v.flowMarks) && v.flowMarks[prevID] == gen {
			continue
		}
		if !v.nodes.at(int(prevID)).isVisible() {
			if !evictBatch {
				evictBatch = v.beginUnmountHitBatch()
			}
			v.hideSubtreeResources(prevID)
			anyFreed = true
			continue
		}
		if v.isProtectedFromEviction(prevID) {
			if int(prevID) < len(v.flowMarks) {
				v.flowMarks[prevID] = gen
			}
			v.flowProtScratch = append(v.flowProtScratch, prevID)
			continue
		}
		if !evictBatch {
			evictBatch = v.beginUnmountHitBatch()
		}
		if v.evictSubtreeL1(prevID) {
			anyFreed = true
		}
	}
	if evictBatch {
		v.flushUnmountHitBatch()
	}

	seenChildLayer := false
	v.flowLiveScratch = v.flowLiveScratch[:0]
	for _, pid := range v.flowProtScratch {
		if v.commitFlowItem(pid, effLayer, ox, oy, sctx) {
			seenChildLayer = true
		}
		v.flowLiveScratch = append(v.flowLiveScratch, pid)
	}
	for i := visA; i < visB; i++ {
		ch := fi.spans[i].id
		if v.commitFlowItem(ch, effLayer, ox, oy, sctx) {
			seenChildLayer = true
		}
		v.flowLiveScratch = append(v.flowLiveScratch, ch)
	}
	v.flowProtScratch = v.flowProtScratch[:0]

	fi.liveNodes = append(fi.liveNodes[:0], v.flowLiveScratch...)
	v.flowLiveScratch = v.flowLiveScratch[:0]
	fi.visStart = visA
	fi.visEnd = visB
	fi.winLo = lo
	fi.winHi = hi
	fi.winValid = true
	fi.scrollAnc = sctx.scrollNode
	fi.lastSX = sx
	fi.lastSY = sy
	fi.relX = sctx.relX
	fi.relY = sctx.relY
	fi.effLayer = effLayer
	fi.ox = ox
	fi.oy = oy
	fi.windowed = true
	fi.hasChildLayer = seenChildLayer
	v.addFlowContainer(parent)
	if anyFreed {
		v.paintOrderDirty = true
		v.hitOrderDirty = true
	}
	return seenChildLayer, true
}

func (v *View) syncFlowWindows() {
	if len(v.flowContainers) == 0 || v.surf == nil || v.surf.Scene() == nil {
		return
	}
	var needsPostSync bool
	var anyHitDirty bool
	for i := 0; i < len(v.flowContainers); {
		parent := v.flowContainers[i]
		if parent == 0 || int(parent) >= v.nodes.len() || !v.nodes.at(int(parent)).isAlive() || !v.nodes.at(int(parent)).isVisible() {
			last := len(v.flowContainers) - 1
			v.flowContainers[i] = v.flowContainers[last]
			v.flowContainers = v.flowContainers[:last]
			continue
		}
		pn := v.nodes.at(int(parent))
		if pn.coldLayout == 0 {
			last := len(v.flowContainers) - 1
			v.flowContainers[i] = v.flowContainers[last]
			v.flowContainers = v.flowContainers[:last]
			continue
		}
		fIdx := v.coldLayouts.at(int(pn.coldLayout)).flowIdx
		if fIdx == 0 {
			last := len(v.flowContainers) - 1
			v.flowContainers[i] = v.flowContainers[last]
			v.flowContainers = v.flowContainers[:last]
			continue
		}
		fi := &v.flowIndices[fIdx]
		if !fi.valid || !fi.windowed || fi.scrollAnc == 0 || int(fi.scrollAnc) >= v.nodes.len() || !v.nodes.at(int(fi.scrollAnc)).isAlive() {
			v.clearFlowWindowState(parent, fi)
			continue
		}
		sx, sy := v.nodeScrollOffset(fi.scrollAnc)
		if sx == fi.lastSX && sy == fi.lastSY {
			i++
			continue
		}
		sctx := commitScrollCtx{
			scrollNode: fi.scrollAnc,
			vpW:        v.nodes.at(int(fi.scrollAnc)).rect[2],
			vpH:        v.nodes.at(int(fi.scrollAnc)).rect[3],
			relX:       fi.relX,
			relY:       fi.relY,
		}
		var vpLo, vpHi, lo, hi float32
		if fi.horiz {
			vpLo = sx - fi.relX
			vpHi = vpLo + sctx.vpW
			lo = vpLo - scrollDeferOverscan - fi.inkPad
			hi = vpHi + scrollDeferOverscan + fi.inkPad
		} else {
			vpLo = sy - fi.relY
			vpHi = vpLo + sctx.vpH
			lo = vpLo - scrollDeferOverscan - fi.inkPad
			hi = vpHi + scrollDeferOverscan + fi.inkPad
		}
		needLo := vpLo - flowWindowLeadMargin - fi.inkPad
		needHi := vpHi + flowWindowLeadMargin + fi.inkPad
		if fi.winValid && (needLo >= fi.winLo || fi.visStart == 0) && (needHi <= fi.winHi || fi.visEnd == len(fi.spans)) {
			fi.lastSX = sx
			fi.lastSY = sy
			i++
			continue
		}
		newA, newB := fi.searchWindow(lo, hi)
		if newA == fi.visStart && newB == fi.visEnd && len(fi.liveNodes) == newB-newA {
			fi.winLo = lo
			fi.winHi = hi
			fi.winValid = true
			fi.lastSX = sx
			fi.lastSY = sy
			i++
			continue
		}

		gen, prevGen := v.nextFlowMarkPair(v.nodes.len())
		for k := newA; k < newB; k++ {
			id := fi.spans[k].id
			if int(id) < len(v.flowMarks) {
				v.flowMarks[id] = gen
			}
		}

		v.flowProtScratch = v.flowProtScratch[:0]
		evictBatch := false
		for _, prevID := range fi.liveNodes {
			if prevID == 0 || int(prevID) >= v.nodes.len() || !v.nodes.at(int(prevID)).isAlive() || v.nodes.at(int(prevID)).parent != parent {
				continue
			}
			if int(prevID) < len(v.flowMarks) && v.flowMarks[prevID] == gen {
				v.flowMarks[prevID] = prevGen
				continue
			}
			if !v.nodes.at(int(prevID)).isVisible() {
				if !evictBatch {
					evictBatch = v.beginUnmountHitBatch()
				}
				v.hideSubtreeResources(prevID)
				needsPostSync = true
				continue
			}
			if v.isProtectedFromEviction(prevID) {
				v.flowProtScratch = append(v.flowProtScratch, prevID)
				continue
			}
			if !evictBatch {
				evictBatch = v.beginUnmountHitBatch()
			}
			if v.evictSubtreeL1(prevID) {
				needsPostSync = true
			}
		}
		if evictBatch {
			v.flushUnmountHitBatch()
		}

		v.flowLiveScratch = v.flowLiveScratch[:0]
		v.flowLiveScratch = append(v.flowLiveScratch, v.flowProtScratch...)
		v.flowProtScratch = v.flowProtScratch[:0]
		seenChildLayer := fi.hasChildLayer
		for k := newA; k < newB; k++ {
			ch := fi.spans[k].id
			wasLive := int(ch) < len(v.flowMarks) && v.flowMarks[ch] == prevGen
			if !wasLive {
				if v.commitFlowItem(ch, fi.effLayer, fi.ox, fi.oy, sctx) {
					seenChildLayer = true
				}
				needsPostSync = true
				if v.hasHitSubtree(ch) {
					anyHitDirty = true
				}
			}
			v.flowLiveScratch = append(v.flowLiveScratch, ch)
		}

		fi.liveNodes = append(fi.liveNodes[:0], v.flowLiveScratch...)
		v.flowLiveScratch = v.flowLiveScratch[:0]
		fi.visStart = newA
		fi.visEnd = newB
		fi.winLo = lo
		fi.winHi = hi
		fi.winValid = true
		fi.lastSX = sx
		fi.lastSY = sy
		fi.hasChildLayer = seenChildLayer
		i++
	}

	if len(v.deferredSubtrees) > 0 && needsPostSync {
		v.deferredSubtreesDirty = true
		v.syncDeferredSubtrees()
	}
	if needsPostSync {
		v.paintOrderDirty = true
		if anyHitDirty || v.hitOrderDirty {
			v.hitOrderDirty = true
			v.syncHitRegionOrders()
		}
		v.syncPaintOrdersIfNeeded()
		if v.surf != nil {
			v.surf.MarkDirty(input.DirtyPaint)
		}
	}
}

// isInsideEvictedFlowItem checks whether id lies inside a flow-indexed container's
// direct child that is currently outside the active viewport window.
func (v *View) isInsideEvictedFlowItem(id NodeID) (evicted bool, container NodeID) {
	if len(v.flowContainers) == 0 {
		return false, 0
	}
	cur := id
	for cur != 0 && int(cur) < v.nodes.len() {
		p := v.nodes.at(int(cur)).parent
		if p == 0 || int(p) >= v.nodes.len() {
			break
		}
		pn := v.nodes.at(int(p))
		if pn.coldLayout != 0 {
			if fIdx := v.coldLayouts.at(int(pn.coldLayout)).flowIdx; fIdx != 0 {
				fi := &v.flowIndices[fIdx]
				if fi.windowed && !fi.containsLive(cur) {
					return true, p
				}
			}
		}
		cur = p
	}
	return false, 0
}
