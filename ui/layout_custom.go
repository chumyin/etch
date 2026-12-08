package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

// Size2D holds resolved 2D dimensions in DIPs for CustomLayout.
type Size2D struct {
	W float32
	H float32
}

// Constraints specifies inclusive min/max bounds in DIPs for CustomLayout measurement.
type Constraints struct {
	MinW float32
	MaxW float32
	MinH float32
	MaxH float32
}

// CustomLayout allows custom 2-pass Measure + Arrange containers inside ui without heap churn.
//
// In v1.x, CustomLayout keeps its 2-method contract stable; new layout queries
// and capabilities are added as methods on *LayoutCtx and fields on Constraints
// rather than adding required methods to CustomLayout.
type CustomLayout interface {
	Measure(lc *LayoutCtx, avail Constraints) Size2D
	Arrange(lc *LayoutCtx, final Size2D)
}

// LayoutCtx is passed synchronously to CustomLayout.Measure and Arrange during layout.
type LayoutCtx struct {
	v          *View
	parent     NodeID
	insets     Edge
	childBase  int
	childCount int
	rtl        bool
}

// ChildCount returns the number of flow (non-collapsed, non-float) children in the container.
func (lc *LayoutCtx) ChildCount() int {
	if lc == nil {
		return 0
	}
	return lc.childCount
}

// MeasureChild measures child i within Constraints c and returns its clamped Size2D.
func (lc *LayoutCtx) MeasureChild(i int, c Constraints) Size2D {
	if lc == nil || i < 0 || i >= lc.childCount {
		return Size2D{}
	}
	ch := lc.v.customChildScratch[lc.childBase+i]
	maxW := c.MaxW
	if maxW <= 0 && c.MinW <= 0 && c.MaxW == 0 {
		maxW = math.MaxFloat32
	}
	maxH := c.MaxH
	if maxH <= 0 && c.MinH <= 0 && c.MaxH == 0 {
		maxH = math.MaxFloat32
	}
	if maxW < c.MinW {
		maxW = c.MinW
	}
	if maxH < c.MinH {
		maxH = c.MinH
	}
	fw := c.MinW == maxW && maxW < math.MaxFloat32*0.5
	fh := c.MinH == maxH && maxH < math.MaxFloat32*0.5
	availW := maxW
	if fw {
		availW = c.MinW
	}
	availH := maxH
	if fh {
		availH = c.MinH
	}
	mw, mh, _ := lc.v.measureNode(ch, availW, availH, fw, fh, lc.rtl)
	mw = min(max(mw, c.MinW), maxW)
	mh = min(max(mh, c.MinH), maxH)
	return Size2D{W: mw, H: mh}
}

// PlaceChild positions and sizes flow child i in content-relative DIPs.
func (lc *LayoutCtx) PlaceChild(i int, x, y, w, h float32) {
	if lc == nil || i < 0 || i >= lc.childCount {
		return
	}
	ch := lc.v.customChildScratch[lc.childBase+i]
	lc.v.layoutNodeAt(ch, lc.insets.Left+x, lc.insets.Top+y, max(w, 0), max(h, 0), true, true, true, lc.rtl)
}

// VisibleRect returns this container's local clipped visible rectangle against the
// viewport and all enclosing clip/scroll containers.
func (lc *LayoutCtx) VisibleRect() geom.RectF {
	if lc == nil || lc.v == nil || lc.parent == 0 {
		return geom.RectF{}
	}
	_, vis := lc.v.nodeBoundsAndVisible(lc.parent)
	return vis
}

func (v *View) layoutCustom(id NodeID, custom CustomLayout, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH, measureOnly bool) (usedW, usedH, outBaseline float32, hasFloat bool) {
	n := v.nodes.at(int(id))
	base := len(v.customChildScratch)

	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if !measureOnly && (cn.isCollapsed() || v.isTransparentEmptyScope(ch)) {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if v.isEffectiveFloat(ch) {
			hasFloat = true
			continue
		}
		if cn.isCollapsed() || v.isTransparentEmptyScope(ch) {
			continue
		}
		v.customChildScratch = append(v.customChildScratch, ch)
	}
	cnt := len(v.customChildScratch) - base
	lc := LayoutCtx{
		v:          v,
		parent:     id,
		insets:     insets,
		childBase:  base,
		childCount: cnt,
		rtl:        rtl,
	}

	cMinW, cMaxW := innerW, innerW
	if hugW {
		cMinW = 0
		cMaxW = innerW
	}
	cMinH, cMaxH := innerH, innerH
	if hugH {
		cMinH = 0
		cMaxH = innerH
	}
	measured := custom.Measure(&lc, Constraints{
		MinW: cMinW,
		MaxW: cMaxW,
		MinH: cMinH,
		MaxH: cMaxH,
	})
	usedW = max(measured.W, 0)
	usedH = max(measured.H, 0)
	if !measureOnly {
		finW, finH := innerW, innerH
		if hugW {
			finW = usedW
		}
		if hugH {
			finH = usedH
		}
		custom.Arrange(&lc, Size2D{W: finW, H: finH})
	}
	if cnt > 0 {
		ch0 := v.customChildScratch[base]
		if b := v.nodeBaseline(ch0); b > 0 {
			outBaseline = v.nodes.at(int(ch0)).rect[1] + b
		}
	}
	v.customChildScratch = v.customChildScratch[:base]
	return usedW, usedH, outBaseline, hasFloat
}

func (v *View) nodeBoundsAndVisible(id NodeID) (bounds, visible geom.RectF) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return geom.RectF{}, geom.RectF{}
	}
	n := v.nodes.at(int(id))
	w, h := n.rect[2], n.rect[3]
	visX0, visY0 := float32(0), float32(0)
	visX1, visY1 := w, h
	var accX, accY float32

	for cur := id; cur != 0 && int(cur) < v.nodes.len(); {
		cn := v.nodes.at(int(cur))
		dx, dy := cn.rect[0], cn.rect[1]
		visX0 += dx
		visX1 += dx
		visY0 += dy
		visY1 += dy
		accX += dx
		accY += dy

		p := cn.parent
		if p != 0 && int(p) < v.nodes.len() && !v.isPortalNode(cur) {
			pn := v.nodes.at(int(p))
			if pn.layoutFlags&layoutFlagScroll != 0 {
				sx, sy := v.nodeScrollOffset(p)
				visX0 -= sx
				visX1 -= sx
				visY0 -= sy
				visY1 -= sy
				accX -= sx
				accY -= sy
			}
			if pn.layoutFlags&layoutFlagScroll != 0 || (pn.coldLayer != 0 && v.coldLayers.at(int(pn.coldLayer)).clip != ClipNone) {
				visX0 = max(visX0, 0)
				visY0 = max(visY0, 0)
				visX1 = min(visX1, pn.rect[2])
				visY1 = min(visY1, pn.rect[3])
			}
		}
		cur = p
	}

	vpW, vpH := v.lastLayoutW, v.lastLayoutH
	if vpW <= 0 && v.surf != nil {
		vp := v.surf.DIPViewport()
		vpW, vpH = float32(vp.W), float32(vp.H)
	}
	if vpW > 0 {
		visX0 = max(visX0, 0)
		visX1 = min(visX1, vpW)
	}
	if vpH > 0 {
		visY0 = max(visY0, 0)
		visY1 = min(visY1, vpH)
	}

	bounds = geom.RectF{X: float64(accX), Y: float64(accY), W: float64(w), H: float64(h)}
	if visX1 <= visX0 || visY1 <= visY0 {
		return bounds, geom.RectF{}
	}
	return bounds, geom.RectF{
		X: float64(visX0 - accX),
		Y: float64(visY0 - accY),
		W: float64(visX1 - visX0),
		H: float64(visY1 - visY0),
	}
}

func (v *View) layerWorldTransform(lid scene.LayerID) (scene.Transform2D, bool) {
	if v == nil || v.surf == nil {
		return scene.IdentityTransform(), false
	}
	sc := v.surf.Scene()
	if sc == nil {
		return scene.IdentityTransform(), false
	}
	if plan := sc.LastPlan(); plan != nil && int(lid) < len(plan.Layers) {
		return plan.Layers[lid].Transform, true
	}
	var chain [16]scene.LayerID
	depth := 0
	cur := lid
	for cur != 0 && depth < len(chain) {
		desc, ok := sc.Layers().Get(cur)
		if !ok {
			return scene.IdentityTransform(), false
		}
		chain[depth] = cur
		depth++
		cur = desc.Parent
	}
	tr := scene.IdentityTransform()
	for i := depth - 1; i >= 0; i-- {
		desc, _ := sc.Layers().Get(chain[i])
		tr = scene.MulTransform(tr, desc.Transform)
	}
	return tr, true
}

// nodeScreenBounds returns id's post-transform axis-aligned bounding box in DIP viewport space.
func (v *View) nodeScreenBounds(id NodeID) (geom.RectF, bool) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return geom.RectF{}, false
	}
	n := v.nodes.at(int(id))
	w, h := n.rect[2], n.rect[3]
	lx, ly := float32(0), float32(0)
	ownerLayer := scene.LayerID(0)
	hasOwnerLayer := false

	for cur := id; cur != 0 && int(cur) < v.nodes.len(); {
		cn := v.nodes.at(int(cur))
		if cn.layer != 0 {
			ownerLayer = scene.LayerID(cn.layer)
			hasOwnerLayer = true
			break
		}
		lx += cn.rect[0]
		ly += cn.rect[1]
		if v.isPortalNode(cur) {
			break
		}
		p := cn.parent
		if p != 0 && int(p) < v.nodes.len() {
			pn := v.nodes.at(int(p))
			if pn.layoutFlags&layoutFlagScroll != 0 && pn.coldLayout != 0 && int(pn.coldLayout) < v.coldLayouts.len() {
				cs := &v.coldScrolls[v.coldLayouts.at(int(pn.coldLayout)).scrollIdx]
				if cs.contentLayer != 0 {
					ownerLayer = cs.contentLayer
					hasOwnerLayer = true
					break
				}
				sx, sy := v.nodeScrollOffset(p)
				lx -= sx
				ly -= sy
			}
		}
		cur = p
	}

	if hasOwnerLayer {
		if worldTr, ok := v.layerWorldTransform(ownerLayer); ok {
			if w > 0 && h > 0 {
				return scene.TransformRect(worldTr, geom.RectF{X: float64(lx), Y: float64(ly), W: float64(w), H: float64(h)}), true
			}
			wx := lx*worldTr[0] + ly*worldTr[2] + worldTr[4]
			wy := lx*worldTr[1] + ly*worldTr[3] + worldTr[5]
			return geom.RectF{X: float64(wx), Y: float64(wy), W: float64(w), H: float64(h)}, true
		}
	}
	b, _ := v.nodeBoundsAndVisible(id)
	return b, true
}

func (v *View) dispatchOnLayoutHooks() bool {
	if len(v.onLayoutNodes) == 0 {
		return false
	}
	v.onLayoutScratch = v.onLayoutScratch[:0]
	for _, id := range v.onLayoutNodes {
		if id != 0 && int(id) < v.nodes.len() && v.nodes.at(int(id)).isAlive() && !v.nodes.at(int(id)).isCollapsed() {
			if clIdx := v.nodes.at(int(id)).coldLayout; clIdx != 0 {
				if hkIdx := v.coldLayouts.at(int(clIdx)).hookIdx; hkIdx != 0 && v.nodeHooks.at(int(hkIdx)).onLayout != nil {
					v.onLayoutScratch = append(v.onLayoutScratch, id)
				}
			}
		}
	}
	if len(v.onLayoutScratch) == 0 {
		return false
	}
	firedAny := false
	for _, id := range v.onLayoutScratch {
		if int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
			continue
		}
		clIdx := v.nodes.at(int(id)).coldLayout
		if clIdx == 0 {
			continue
		}
		hIdx := v.coldLayouts.at(int(clIdx)).hookIdx
		if hIdx == 0 || int(hIdx) >= v.nodeHooks.len() {
			continue
		}
		hk := v.nodeHooks.at(int(hIdx))
		if hk.onLayout == nil {
			continue
		}
		bounds, vis := v.nodeBoundsAndVisible(id)
		if hk.lastOnLayoutGen != v.onLayoutGen && (!hk.firedOnce || bounds != hk.lastBounds || vis != hk.lastVisible) {
			hk.lastOnLayoutGen = v.onLayoutGen
			hk.lastBounds = bounds
			hk.lastVisible = vis
			hk.firedOnce = true
			fn := hk.onLayout
			fn(bounds, vis)
			firedAny = true
		}
	}
	v.onLayoutScratch = v.onLayoutScratch[:0]
	return firedAny
}

func (v *View) rebuildDirtyScopesInPlace() bool {
	if v.surf == nil {
		return false
	}
	v.scopeDrainBuf = v.surf.DrainDirtyScopes(v.scopeDrainBuf[:0])
	if len(v.scopeDrainBuf) == 0 {
		return false
	}
	anyMarked := false
	for _, rawID := range v.scopeDrainBuf {
		scID := ScopeID(rawID)
		if int(scID) < v.scopes.len() && v.scopes.at(int(scID)).alive {
			v.markScopeDirtyFlag(scID)
			anyMarked = true
		}
	}
	if !anyMarked {
		return false
	}

	prevFull := v.fullLayoutNeeded
	if v.scopes.at(1).dirty {
		v.runScopeBuild(&v.ctx, 1, false)
	}
	for len(v.dirtyScopes) > 0 {
		v.scopeRunBuf = v.scopeRunBuf[:0]
		for _, scID := range v.dirtyScopes {
			if scID < 2 || int(scID) >= v.scopes.len() {
				continue
			}
			ss := v.scopes.at(int(scID))
			if ss.alive && ss.dirty && ss.hasBuilder() && ss.node != 0 {
				v.scopeRunBuf = append(v.scopeRunBuf, scID)
			}
		}
		v.dirtyScopes = v.dirtyScopes[:0]
		if len(v.scopeRunBuf) == 0 {
			break
		}
		for i := 1; i < len(v.scopeRunBuf); i++ {
			cur := v.scopeRunBuf[i]
			curD := v.scopes.at(int(cur)).depth
			j := i - 1
			for j >= 0 && v.scopes.at(int(v.scopeRunBuf[j])).depth > curD {
				v.scopeRunBuf[j+1] = v.scopeRunBuf[j]
				j--
			}
			v.scopeRunBuf[j+1] = cur
		}
		for _, scID := range v.scopeRunBuf {
			ss := v.scopes.at(int(scID))
			if !ss.alive || !ss.dirty || !ss.hasBuilder() || ss.node == 0 {
				continue
			}
			baseDepth := len(v.ctx.ctxStack)
			v.ctx.ctxStack = append(v.ctx.ctxStack, ss.inheritedCtx...)
			if len(ss.inheritedCtx) > 0 {
				v.ctx.syncEnvCache()
			}
			v.runScopeBuild(&v.ctx, scID, false)
			clear(v.ctx.ctxStack[baseDepth:])
			v.ctx.ctxStack = v.ctx.ctxStack[:baseDepth]
			if len(ss.inheritedCtx) > 0 {
				v.ctx.syncEnvCache()
			}
		}
	}
	v.fullLayoutNeeded = v.fullLayoutNeeded || prevFull
	return true
}
