package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"sync"
)

type pendingScrollIntoReq struct {
	key  NodeKey
	ref  *Ref
	opts ScrollIntoOpts
}

// ScrollState is an imperative controller and observable handle for a Scroll container.
// Mutations mark only DirtyMotion on the host Surface so scrolling runs at 120 Hz on GPU
// with zero Go tree rebuilds and zero Go layout passes.
type ScrollState struct {
	mu            sync.Mutex
	v             *View
	trackX        motion.TrackID
	trackY        motion.TrackID
	offsetXExpr   binding.ExprID
	progressXExpr binding.ExprID
	offsetYExpr   binding.ExprID
	progressYExpr binding.ExprID
	axes          ScrollAxes
	offsetX       float32
	offsetY       float32
	maxX          float32
	maxY          float32
	contentW      float32
	contentH      float32
	viewportW     float32
	viewportH     float32
	pendHasPos    bool
	pendAnim      bool
	pendX         float32
	pendY         float32
	pendHasDelta  bool
	pendDX        float32
	pendDY        float32
}

// NewScrollState creates a detached ScrollState bound cleanly via Handle.ScrollState.
func NewScrollState() *ScrollState {
	return &ScrollState{}
}

func (s *ScrollState) detach(v *View) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.v == v {
		s.v = nil
		s.trackX = motion.TrackID{}
		s.trackY = motion.TrackID{}
		s.offsetXExpr = 0
		s.progressXExpr = 0
		s.offsetYExpr = 0
		s.progressYExpr = 0
		s.maxX = 0
		s.maxY = 0
	}
	s.mu.Unlock()
}

// OffsetX returns a reactive Float tracking the horizontal scroll offset in DIPs
// directly in L1 rt/binding without triggering L2 scope rebuilds.
func (s *ScrollState) OffsetX(c *Ctx) Float {
	if s == nil {
		return Float{}
	}
	x, _ := s.Offset()
	if c == nil {
		return Float{val: x}
	}
	id := c.allocFloatExpr(floatExpr{
		kind:   floatExprScrollX,
		scroll: s,
		val:    x,
	})
	return Float{val: x, handle: id}
}

// ProgressX returns a normalized [0..1] reactive Float tracking horizontal scroll
// progress directly in L1 rt/binding without triggering L2 scope rebuilds.
func (s *ScrollState) ProgressX(c *Ctx) Float {
	if s == nil {
		return Float{}
	}
	x, _ := s.Offset()
	s.mu.Lock()
	maxX := s.maxX
	s.mu.Unlock()
	var p float32
	if maxX > 0 {
		p = clamp01(x / maxX)
	}
	if c == nil {
		return Float{val: p}
	}
	id := c.allocFloatExpr(floatExpr{
		kind:   floatExprScrollProgressX,
		scroll: s,
		val:    p,
	})
	return Float{val: p, handle: id}
}

// OffsetY returns a reactive Float tracking the vertical scroll offset in DIPs
// directly in L1 rt/binding without triggering L2 scope rebuilds.
func (s *ScrollState) OffsetY(c *Ctx) Float {
	if s == nil {
		return Float{}
	}
	_, y := s.Offset()
	if c == nil {
		return Float{val: y}
	}
	id := c.allocFloatExpr(floatExpr{
		kind:   floatExprScrollY,
		scroll: s,
		val:    y,
	})
	return Float{val: y, handle: id}
}

// ProgressY returns a normalized [0..1] reactive Float tracking vertical scroll
// progress directly in L1 rt/binding without triggering L2 scope rebuilds.
func (s *ScrollState) ProgressY(c *Ctx) Float {
	if s == nil {
		return Float{}
	}
	_, y := s.Offset()
	s.mu.Lock()
	maxY := s.maxY
	s.mu.Unlock()
	var p float32
	if maxY > 0 {
		p = clamp01(y / maxY)
	}
	if c == nil {
		return Float{val: p}
	}
	id := c.allocFloatExpr(floatExpr{
		kind:   floatExprScrollProgressY,
		scroll: s,
		val:    p,
	})
	return Float{val: p, handle: id}
}

// Offset returns the current (x, y) scroll offset in DIPs.
func (s *ScrollState) Offset() (x, y float32) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	v, tx, ty := s.v, s.trackX, s.trackY
	x, y = s.offsetX, s.offsetY
	s.mu.Unlock()
	if v != nil && v.surf != nil && !v.detached.Load() {
		if mot := v.surf.Motion(); mot != nil {
			l1 := v.surf.LockL1()
			if tx.IsValid() {
				if val, ok := mot.Value(tx); ok {
					x = val
				}
			}
			if ty.IsValid() {
				if val, ok := mot.Value(ty); ok {
					y = val
				}
			}
			v.surf.UnlockL1(l1)
		}
	}
	return x, y
}

// ContentSize returns the resolved scrollable content width and height in DIPs.
func (s *ScrollState) ContentSize() (w, h float32) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	w, h = s.contentW, s.contentH
	s.mu.Unlock()
	return w, h
}

// ViewportSize returns the container viewport width and height in DIPs.
func (s *ScrollState) ViewportSize() (w, h float32) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	w, h = s.viewportW, s.viewportH
	s.mu.Unlock()
	return w, h
}

// ScrollTo jumps immediately (clamped to content bounds) to (x, y) with zero rebuild/relayout.
func (s *ScrollState) ScrollTo(x, y float32) {
	if s == nil {
		return
	}
	s.mu.Lock()
	v := s.v
	tx, ty := s.trackX, s.trackY
	axes := s.axes
	maxX := max(s.contentW-s.viewportW, 0)
	maxY := max(s.contentH-s.viewportH, 0)
	if v == nil || (!tx.IsValid() && !ty.IsValid()) {
		s.pendHasPos = true
		s.pendAnim = false
		s.pendX, s.pendY = max(x, 0), max(y, 0)
		s.mu.Unlock()
		return
	}
	cx := min(max(x, 0), maxX)
	cy := min(max(y, 0), maxY)
	if axes&ScrollHorizontal != 0 {
		s.offsetX = cx
	}
	if axes&ScrollVertical != 0 {
		s.offsetY = cy
	}
	s.mu.Unlock()

	if v.surf != nil && !v.detached.Load() {
		changed := false
		if mot := v.surf.Motion(); mot != nil {
			l1 := v.surf.LockL1()
			if tx.IsValid() && axes&ScrollHorizontal != 0 {
				changed = mot.SetScrollOffset(tx, cx) || changed
			}
			if ty.IsValid() && axes&ScrollVertical != 0 {
				changed = mot.SetScrollOffset(ty, cy) || changed
			}
			v.surf.UnlockL1(l1)
		}
		if changed {
			v.surf.MarkDirty(input.DirtyMotion)
		}
	}
}

// AnimateTo smoothly animates scroll offset to (x, y) via L1 scroll physics.
func (s *ScrollState) AnimateTo(x, y float32) {
	if s == nil {
		return
	}
	s.mu.Lock()
	v := s.v
	tx, ty := s.trackX, s.trackY
	axes := s.axes
	maxX := max(s.contentW-s.viewportW, 0)
	maxY := max(s.contentH-s.viewportH, 0)
	if v == nil || (!tx.IsValid() && !ty.IsValid()) {
		s.pendHasPos = true
		s.pendAnim = true
		s.pendX, s.pendY = max(x, 0), max(y, 0)
		s.mu.Unlock()
		return
	}
	cx := min(max(x, 0), maxX)
	cy := min(max(y, 0), maxY)
	s.mu.Unlock()

	if v.surf != nil && !v.detached.Load() {
		changed := false
		if mot := v.surf.Motion(); mot != nil {
			l1 := v.surf.LockL1()
			if tx.IsValid() && axes&ScrollHorizontal != 0 {
				changed = mot.AnimateScrollTo(tx, cx, nil) || changed
			}
			if ty.IsValid() && axes&ScrollVertical != 0 {
				changed = mot.AnimateScrollTo(ty, cy, nil) || changed
			}
			v.surf.UnlockL1(l1)
		}
		if changed {
			v.surf.MarkDirty(input.DirtyMotion)
		}
	}
}

// ScrollBy shifts the scroll offset by (dx, dy) DIPs with zero rebuild/relayout.
func (s *ScrollState) ScrollBy(dx, dy float32) {
	if s == nil {
		return
	}
	x, y := s.Offset()
	s.ScrollTo(x+dx, y+dy)
}

// ApplyScroll feeds a trackpad/wheel delta with rubber-band overscroll & momentum coasting.
func (s *ScrollState) ApplyScroll(dx, dy float32, phase input.ScrollPhase, precise bool, dtSec float64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	v, tx, ty, axes := s.v, s.trackX, s.trackY, s.axes
	if v == nil || (!tx.IsValid() && !ty.IsValid()) {
		s.pendHasDelta = true
		s.pendDX += dx
		s.pendDY += dy
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	if v.surf != nil && !v.detached.Load() {
		changed := false
		if mot := v.surf.Motion(); mot != nil {
			l1 := v.surf.LockL1()
			if tx.IsValid() && axes&ScrollHorizontal != 0 {
				changed = mot.ApplyScroll(tx, dx, phase, precise, dtSec, nil) || changed
			}
			if ty.IsValid() && axes&ScrollVertical != 0 {
				changed = mot.ApplyScroll(ty, dy, phase, precise, dtSec, nil) || changed
			}
			v.surf.UnlockL1(l1)
		}
		if changed {
			v.surf.MarkDirty(input.DirtyMotion)
		}
	}
}

func (v *View) allocColdScroll(cl *coldLayout) *coldScroll {
	if cl.scrollIdx != 0 {
		return &v.coldScrolls[cl.scrollIdx]
	}
	var idx uint32
	if c := len(v.freeScrolls); c > 0 {
		idx = v.freeScrolls[c-1]
		v.freeScrolls = v.freeScrolls[:c-1]
	} else {
		idx = uint32(len(v.coldScrolls))
		v.coldScrolls = append(v.coldScrolls, coldScroll{})
	}
	v.coldScrolls[idx] = coldScroll{}
	cl.scrollIdx = idx
	return &v.coldScrolls[idx]
}

func freeScrollAxisExprs(tbl *binding.Table, offExpr, rawExpr, progExpr *binding.ExprID) {
	if tbl == nil {
		*progExpr = 0
		*rawExpr = 0
		*offExpr = 0
		return
	}
	if *progExpr != 0 {
		tbl.RemoveExpr(*progExpr)
		*progExpr = 0
	}
	if *rawExpr != 0 {
		tbl.RemoveExpr(*rawExpr)
		*rawExpr = 0
	}
	if *offExpr != 0 {
		tbl.RemoveExpr(*offExpr)
		*offExpr = 0
	}
}

func syncScrollAxisExprs(tbl *binding.Table, enabled bool, track motion.TrackID, maxOff float32, offExpr, rawExpr, progExpr *binding.ExprID) {
	if !enabled || !track.IsValid() {
		freeScrollAxisExprs(tbl, offExpr, rawExpr, progExpr)
		return
	}
	offSpec := binding.ExprSpec{Op: binding.ExprMotion, Motion: track}
	if *offExpr == 0 {
		*offExpr = tbl.AddExpr(offSpec)
	} else {
		tbl.UpdateExpr(*offExpr, offSpec)
	}
	rawSpec := binding.ExprSpec{
		Op:     binding.ExprRemap,
		A:      *offExpr,
		Const0: 0,
		Const1: maxOff,
		Const2: 0,
		Const3: 1,
	}
	if *rawExpr == 0 {
		*rawExpr = tbl.AddExpr(rawSpec)
	} else {
		tbl.UpdateExpr(*rawExpr, rawSpec)
	}
	clampSpec := binding.ExprSpec{
		Op:     binding.ExprClamp,
		A:      *rawExpr,
		Const0: 0,
		Const1: 1,
	}
	if *progExpr == 0 {
		*progExpr = tbl.AddExpr(clampSpec)
	} else {
		tbl.UpdateExpr(*progExpr, clampSpec)
	}
}

func (v *View) cleanupScrollLayer(clIdx uint32) {
	if clIdx == 0 || int(clIdx) >= len(v.coldLayouts) {
		return
	}
	cl := &v.coldLayouts[clIdx]
	if cl.scrollIdx == 0 {
		return
	}
	cs := &v.coldScrolls[cl.scrollIdx]
	if v.surf != nil {
		if tbl := v.surf.Bindings(); tbl != nil {
			freeScrollAxisExprs(tbl, &cs.offsetXExpr, &cs.progressXRawExpr, &cs.progressXExpr)
			freeScrollAxisExprs(tbl, &cs.offsetYExpr, &cs.progressYRawExpr, &cs.progressYExpr)
			if cs.layerBind != 0 {
				tbl.FreeLayerBinding(cs.layerBind)
			}
		}
		if sc := v.surf.Scene(); sc != nil && cs.contentLayer != 0 {
			sc.Layers().Free(cs.contentLayer)
		}
	}
	cs.layerBind = 0
	cs.contentLayer = 0
}

func (v *View) freeColdScroll(cl *coldLayout) {
	if cl.scrollIdx == 0 {
		return
	}
	idx := cl.scrollIdx
	cs := &v.coldScrolls[idx]
	if v.surf != nil {
		if tbl := v.surf.Bindings(); tbl != nil {
			freeScrollAxisExprs(tbl, &cs.offsetXExpr, &cs.progressXRawExpr, &cs.progressXExpr)
			freeScrollAxisExprs(tbl, &cs.offsetYExpr, &cs.progressYRawExpr, &cs.progressYExpr)
			if cs.layerBind != 0 {
				tbl.FreeLayerBinding(cs.layerBind)
			}
		}
		if sc := v.surf.Scene(); sc != nil && cs.contentLayer != 0 {
			sc.Layers().Free(cs.contentLayer)
		}
		if mot := v.surf.Motion(); mot != nil {
			if cs.trackX.IsValid() {
				mot.ReleaseScroll(cs.trackX)
			}
			if cs.trackY.IsValid() {
				mot.ReleaseScroll(cs.trackY)
			}
		}
	}
	if cl.hookIdx != 0 && int(cl.hookIdx) < len(v.nodeHooks) {
		hk := &v.nodeHooks[cl.hookIdx]
		if hk.scrollState != nil {
			hk.scrollState.detach(v)
			hk.scrollState = nil
		}
		if hk.onScrollOffset != nil {
			hk.onScrollOffset = nil
			hk.scrollOffsetInit = false
			removeNodeIDFromSlice(&v.scrollOffsetNodes, hk.node)
		}
		hk.snapPointsX = nil
		hk.snapPointsY = nil
	}
	*cs = coldScroll{}
	v.freeScrolls = append(v.freeScrolls, idx)
	cl.scrollIdx = 0
}

func (v *View) pruneDroppedScroll(id NodeID) {
	n := &v.nodes[id]
	if n.layoutFlags&layoutFlagScroll != 0 || n.coldLayout == 0 {
		return
	}
	cl := &v.coldLayouts[n.coldLayout]
	if cl.scrollIdx == 0 {
		return
	}
	if v.coldScrolls[cl.scrollIdx].hitSynced {
		v.removeNodeHitRegion(id)
	}
	v.freeColdScroll(cl)
}

func floatSlicesEqual(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (v *View) attachScrollFacet(id NodeID, st *ScrollState, opts ScrollOpts) {
	n := &v.nodes[id]
	axes := opts.Axes
	if axes == ScrollNone {
		axes = ScrollVertical
	}
	n.layoutFlags |= layoutFlagScroll
	cl := v.allocColdLayout(n)
	cs := v.allocColdScroll(cl)

	needTrackReset := cs.axes != axes ||
		cs.snapIntX != opts.SnapIntervalX || cs.snapIntY != opts.SnapIntervalY ||
		cs.friction != opts.Friction || cs.bounceStiff != opts.BounceStiffness || cs.bounceDamp != opts.BounceDamping

	cs.axes = axes
	cs.snapIntX = opts.SnapIntervalX
	cs.snapIntY = opts.SnapIntervalY
	cs.friction = opts.Friction
	cs.bounceStiff = opts.BounceStiffness
	cs.bounceDamp = opts.BounceDamping

	if st != nil || opts.OnOffset != nil || len(opts.SnapPointsX) > 0 || len(opts.SnapPointsY) > 0 || cl.hookIdx != 0 {
		hk := v.allocNodeHook(id, cl)
		if !floatSlicesEqual(hk.snapPointsX, opts.SnapPointsX) || !floatSlicesEqual(hk.snapPointsY, opts.SnapPointsY) {
			needTrackReset = true
			if len(opts.SnapPointsX) > 0 {
				hk.snapPointsX = append(hk.snapPointsX[:0], opts.SnapPointsX...)
			} else {
				hk.snapPointsX = nil
			}
			if len(opts.SnapPointsY) > 0 {
				hk.snapPointsY = append(hk.snapPointsY[:0], opts.SnapPointsY...)
			} else {
				hk.snapPointsY = nil
			}
		}
		if hk.scrollState != nil && hk.scrollState != st {
			hk.scrollState.detach(v)
		}
		hk.scrollState = st
		if opts.OnOffset == nil {
			if hk.onScrollOffset != nil {
				removeNodeIDFromSlice(&v.scrollOffsetNodes, id)
				hk.onScrollOffset = nil
				hk.scrollOffsetInit = false
			}
		} else {
			if hk.onScrollOffset == nil {
				v.scrollOffsetNodes = append(v.scrollOffsetNodes, id)
				if !hk.scrollOffsetInit {
					hk.scrollOffsetInit = true
					hk.lastScrollX, hk.lastScrollY = v.nodeScrollOffset(id)
				}
			}
			hk.onScrollOffset = opts.OnOffset
		}
	}

	if needTrackReset && v.surf != nil {
		oldX, oldY := v.nodeScrollOffset(id)
		if mot := v.surf.Motion(); mot != nil {
			l1 := v.surf.LockL1()
			if cs.trackX.IsValid() && (axes&ScrollHorizontal == 0 || needTrackReset) {
				mot.ReleaseScroll(cs.trackX)
				cs.trackX = motion.TrackID{}
			}
			if cs.trackY.IsValid() && (axes&ScrollVertical == 0 || needTrackReset) {
				mot.ReleaseScroll(cs.trackY)
				cs.trackY = motion.TrackID{}
			}
			v.surf.UnlockL1(l1)
		}
		if st != nil && (oldX != 0 || oldY != 0) {
			st.mu.Lock()
			if !st.pendHasPos {
				st.pendHasPos = true
				st.pendAnim = false
				st.pendX, st.pendY = oldX, oldY
			}
			st.mu.Unlock()
		} else if st == nil && (oldX != 0 || oldY != 0) {
			cs.pendHasOffset = true
			cs.pendX, cs.pendY = oldX, oldY
		}
		v.markNodeDirty(id, nodeDirtyLayout|nodeDirtyCommit)
	}
}

func (v *View) syncScrollLayoutState(id NodeID, contentW, contentH, vpW, vpH float32) {
	n := &v.nodes[id]
	if n.coldLayout == 0 {
		return
	}
	cl := &v.coldLayouts[n.coldLayout]
	if cl.scrollIdx == 0 {
		return
	}
	cs := &v.coldScrolls[cl.scrollIdx]
	dimsChanged := cs.contentW != contentW || cs.contentH != contentH || cs.viewportW != vpW || cs.viewportH != vpH
	cs.contentW = contentW
	cs.contentH = contentH
	cs.viewportW = vpW
	cs.viewportH = vpH
	if dimsChanged && len(v.coldStickies) > 1 {
		v.markDescendantStickiesDirty(id)
	}

	maxX := max(contentW-vpW, 0)
	maxY := max(contentH-vpH, 0)

	var st *ScrollState
	var snapX, snapY []float32
	if cl.hookIdx != 0 {
		hk := &v.nodeHooks[cl.hookIdx]
		st = hk.scrollState
		snapX = hk.snapPointsX
		snapY = hk.snapPointsY
	}

	if v.surf != nil {
		if mot := v.surf.Motion(); mot != nil {
			l1 := v.surf.LockL1()
			if cs.axes&ScrollHorizontal != 0 {
				if !cs.trackX.IsValid() {
					var initX float32
					if st == nil && cs.pendHasOffset {
						initX = min(max(cs.pendX, 0), maxX)
					}
					cs.trackX = mot.AddScroll(motion.ScrollSpec{
						MinOffset:       0,
						MaxOffset:       maxX,
						ViewportSize:    vpW,
						Friction:        cs.friction,
						BounceStiffness: cs.bounceStiff,
						BounceDamping:   cs.bounceDamp,
						SnapInterval:    cs.snapIntX,
						SnapPoints:      snapX,
					}, initX)
				} else {
					mot.SetScrollBounds(cs.trackX, 0, maxX, vpW)
				}
			}
			if cs.axes&ScrollVertical != 0 {
				if !cs.trackY.IsValid() {
					var initY float32
					if st == nil && cs.pendHasOffset {
						initY = min(max(cs.pendY, 0), maxY)
					}
					cs.trackY = mot.AddScroll(motion.ScrollSpec{
						MinOffset:       0,
						MaxOffset:       maxY,
						ViewportSize:    vpH,
						Friction:        cs.friction,
						BounceStiffness: cs.bounceStiff,
						BounceDamping:   cs.bounceDamp,
						SnapInterval:    cs.snapIntY,
						SnapPoints:      snapY,
					}, initY)
				} else {
					mot.SetScrollBounds(cs.trackY, 0, maxY, vpH)
				}
			}
			v.surf.UnlockL1(l1)
			cs.pendHasOffset = false
			cs.pendX, cs.pendY = 0, 0
		}
	}

	if v.surf != nil {
		if tbl := v.surf.Bindings(); tbl != nil {
			syncScrollAxisExprs(tbl, cs.axes&ScrollHorizontal != 0, cs.trackX, maxX, &cs.offsetXExpr, &cs.progressXRawExpr, &cs.progressXExpr)
			syncScrollAxisExprs(tbl, cs.axes&ScrollVertical != 0, cs.trackY, maxY, &cs.offsetYExpr, &cs.progressYRawExpr, &cs.progressYExpr)
		}
	}

	if st != nil {
		st.mu.Lock()
		st.v = v
		st.trackX = cs.trackX
		st.trackY = cs.trackY
		st.offsetXExpr = cs.offsetXExpr
		st.progressXExpr = cs.progressXExpr
		st.offsetYExpr = cs.offsetYExpr
		st.progressYExpr = cs.progressYExpr
		st.axes = cs.axes
		st.maxX = maxX
		st.maxY = maxY
		st.contentW = contentW
		st.contentH = contentH
		st.viewportW = vpW
		st.viewportH = vpH
		hasPendPos := st.pendHasPos
		pendAnim := st.pendAnim
		px, py := st.pendX, st.pendY
		hasPendDelta := st.pendHasDelta
		pdx, pdy := st.pendDX, st.pendDY
		st.pendHasPos = false
		st.pendHasDelta = false
		st.mu.Unlock()

		if hasPendPos {
			if pendAnim {
				st.AnimateTo(px, py)
			} else {
				st.ScrollTo(px, py)
			}
		}
		if hasPendDelta {
			st.ScrollBy(pdx, pdy)
		}
	}
}

func (v *View) syncScrollContentLayer(id NodeID, parentLayer scene.LayerID, clIdx uint32) scene.LayerID {
	cl := &v.coldLayouts[clIdx]
	cs := &v.coldScrolls[cl.scrollIdx]
	sc := v.surf.Scene()
	tbl := v.surf.Bindings()

	if cs.contentLayer == 0 {
		cs.contentLayer, _ = sc.Layers().Alloc(scene.LayerDesc{
			Parent:    parentLayer,
			Flags:     scene.LayerVisible | scene.LayerSnapOnSettle | scene.LayerExplicitTransform,
			ZOrder:    0,
			Opacity:   1,
			Transform: scene.Transform2D{1, 0, 0, 1, 0, 0},
		})
	} else if cur, ok := sc.Layers().Get(cs.contentLayer); ok && cur.Parent != parentLayer {
		cur.Parent = parentLayer
		sc.Layers().Set(cs.contentLayer, cur)
	}

	if tbl != nil {
		spec := binding.LayerBindingSpec{
			Target:            cs.contentLayer,
			BaseScaleX:        1,
			BaseScaleY:        1,
			ExplicitBaseScale: true,
			BaseOpacity:       1,
			ScrollX:           cs.trackX,
			ScrollY:           cs.trackY,
		}
		if cs.layerBind == 0 {
			cs.layerBind = tbl.AddLayerBinding(spec)
		} else {
			tbl.SetLayerBinding(cs.layerBind, spec)
		}
	}
	return cs.contentLayer
}

func (v *View) dispatchScrollOffsetHooks() {
	if len(v.scrollOffsetNodes) == 0 || v.surf == nil {
		return
	}
	v.scrollOffsetScratch = v.scrollOffsetScratch[:0]
	for _, id := range v.scrollOffsetNodes {
		if id != 0 && int(id) < len(v.nodes) {
			n := &v.nodes[id]
			if n.isAlive() && n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 {
				if hkIdx := v.coldLayouts[n.coldLayout].hookIdx; hkIdx != 0 && v.nodeHooks[hkIdx].onScrollOffset != nil {
					v.scrollOffsetScratch = append(v.scrollOffsetScratch, id)
				}
			}
		}
	}
	for _, id := range v.scrollOffsetScratch {
		if int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
			continue
		}
		clIdx := v.nodes[id].coldLayout
		if clIdx == 0 || int(clIdx) >= len(v.coldLayouts) {
			continue
		}
		hkIdx := v.coldLayouts[clIdx].hookIdx
		if hkIdx == 0 || int(hkIdx) >= len(v.nodeHooks) {
			continue
		}
		hk := &v.nodeHooks[hkIdx]
		fn := hk.onScrollOffset
		if fn == nil {
			continue
		}
		sx, sy := v.nodeScrollOffset(id)
		if !hk.scrollOffsetInit || sx != hk.lastScrollX || sy != hk.lastScrollY {
			hk.scrollOffsetInit = true
			hk.lastScrollX = sx
			hk.lastScrollY = sy
			fn(sx, sy)
		}
	}
	v.scrollOffsetScratch = v.scrollOffsetScratch[:0]
}

func (v *View) nodeScrollOffset(id NodeID) (sx, sy float32) {
	l1 := v.surf.LockL1()
	defer v.surf.UnlockL1(l1)
	return v.nodeScrollOffsetLocked(id)
}

func (v *View) nodeScrollOffsetLocked(id NodeID) (sx, sy float32) {
	if id == 0 || int(id) >= len(v.nodes) {
		return 0, 0
	}
	n := &v.nodes[id]
	if n.layoutFlags&layoutFlagScroll == 0 || n.coldLayout == 0 {
		return 0, 0
	}
	scIdx := v.coldLayouts[n.coldLayout].scrollIdx
	if scIdx == 0 || v.surf == nil {
		return 0, 0
	}
	mot := v.surf.Motion()
	if mot == nil {
		return 0, 0
	}
	cs := &v.coldScrolls[scIdx]
	if cs.trackX.IsValid() {
		if val, ok := mot.Value(cs.trackX); ok {
			sx = val
		}
	}
	if cs.trackY.IsValid() {
		if val, ok := mot.Value(cs.trackY); ok {
			sy = val
		}
	}
	return sx, sy
}

// ScrollIntoView queues key+opts to scroll ancestor Scroll containers minimally
// after layout settles so target + opts.Margin are revealed cleanly.
func (c *Ctx) ScrollIntoView(key NodeKey, opts ScrollIntoOpts) {
	if c == nil || c.v == nil || key == 0 {
		return
	}
	c.v.pendingScrolls = append(c.v.pendingScrolls, pendingScrollIntoReq{key: key, opts: opts})
	if c.v.surf != nil {
		c.v.surf.MarkDirty(input.DirtyLayout)
	}
}

// ScrollIntoView reveals the retained node identified by key + opts.Margin through
// ancestor Scroll containers immediately.
func (v *View) ScrollIntoView(key NodeKey, opts ScrollIntoOpts) {
	if v == nil || v.detached.Load() || key == 0 {
		return
	}
	v.execScrollIntoView(key, opts)
}

func (v *View) flushScrollIntoView() {
	if len(v.pendingScrolls) == 0 {
		return
	}
	for _, req := range v.pendingScrolls {
		if req.ref != nil {
			if id := req.ref.nodeID(); id != 0 {
				v.execScrollIntoViewID(id, req.opts)
			}
			continue
		}
		v.execScrollIntoView(req.key, req.opts)
	}
	v.pendingScrolls = v.pendingScrolls[:0]
}

func (v *View) execScrollIntoView(key NodeKey, opts ScrollIntoOpts) {
	if len(v.keyToNode) == 0 || v.surf == nil {
		return
	}
	tid := v.keyToNode[key]
	if tid == 0 || int(tid) >= len(v.nodes) || !v.nodes[tid].isAlive() {
		return
	}
	v.execScrollIntoViewID(tid, opts)
}

func (v *View) execScrollIntoViewID(tid NodeID, opts ScrollIntoOpts) {
	if tid == 0 || int(tid) >= len(v.nodes) || !v.nodes[tid].isAlive() || v.surf == nil {
		return
	}
	mot := v.surf.Motion()
	if mot == nil {
		return
	}
	l1 := v.surf.LockL1()
	defer v.surf.UnlockL1(l1)
	tn := &v.nodes[tid]
	tx0 := -opts.Margin.Left
	ty0 := -opts.Margin.Top
	tx1 := tn.rect[2] + opts.Margin.Right
	ty1 := tn.rect[3] + opts.Margin.Bottom

	for cur := tid; cur != 0 && int(cur) < len(v.nodes); {
		cn := &v.nodes[cur]
		tx0 += cn.rect[0]
		tx1 += cn.rect[0]
		ty0 += cn.rect[1]
		ty1 += cn.rect[1]

		p := cn.parent
		if v.isPortalNode(cur) {
			break
		}
		if p != 0 && int(p) < len(v.nodes) {
			pn := &v.nodes[p]
			if pn.layoutFlags&layoutFlagScroll != 0 && pn.coldLayout != 0 && v.coldLayouts[pn.coldLayout].scrollIdx != 0 {
				cs := &v.coldScrolls[v.coldLayouts[pn.coldLayout].scrollIdx]
				sx, sy := v.nodeScrollOffsetLocked(p)
				vpW, vpH := cs.viewportW, cs.viewportH
				if cs.axes&ScrollHorizontal != 0 && cs.trackX.IsValid() && vpW > 0 {
					maxX := max(cs.contentW-vpW, 0)
					newX := sx
					if tx0 < sx {
						newX = tx0
					} else if tx1 > sx+vpW {
						newX = tx1 - vpW
					}
					newX = min(max(newX, 0), maxX)
					if newX != sx {
						mot.SetScrollOffset(cs.trackX, newX)
						v.surf.MarkDirty(input.DirtyMotion)
						sx = newX
					}
				}
				if cs.axes&ScrollVertical != 0 && cs.trackY.IsValid() && vpH > 0 {
					maxY := max(cs.contentH-vpH, 0)
					newY := sy
					if ty0 < sy {
						newY = ty0
					} else if ty1 > sy+vpH {
						newY = ty1 - vpH
					}
					newY = min(max(newY, 0), maxY)
					if newY != sy {
						mot.SetScrollOffset(cs.trackY, newY)
						v.surf.MarkDirty(input.DirtyMotion)
						sy = newY
					}
				}
				tx0 -= sx
				tx1 -= sx
				ty0 -= sy
				ty1 -= sy
			}
		}
		cur = p
	}
}
