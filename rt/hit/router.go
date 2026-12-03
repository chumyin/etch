package hit

import (
	"math"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
)

// RouterResult summarizes L1 state changes produced by handling one SurfaceEvent.
type RouterResult struct {
	Hit            Region
	HasHit         bool
	ClickedNode    uint64
	ScrollTarget   uint64
	ScrollHandled  bool
	DismissedModal uint64
	HoverChanged   bool
	PressChanged   bool
	FocusChanged   bool
	Cursor         geom.Cursor
	CursorChanged  bool
	DragExceeded   bool
	// NeedsL2 reports whether any affected node declared HasHandler or triggered a click/focus/dismiss/fallback-scroll event.
	NeedsL2 bool
}

const (
	maxHoverChain = 8
	maxModalStack = 8
)

// ModalScope defines an active modal barrier on Router. Regions below the
// modal's (LayerPaintRank, MinZOrder) threshold are blocked from hover, clicks,
// and scroll.
type ModalScope struct {
	ID           uint64
	Layer        scene.LayerID
	MinZOrder    int32
	DismissOnOut bool
}

type hoverEntry struct {
	node       uint64
	look       binding.LookID
	hasHandler bool
}

// RouterPolicy configures optional delegation of Router-owned behavioral defaults.
// Zero value preserves built-in focus clearing, modal auto-dismissal, press capture,
// and geom.TouchSlop drag thresholds.
type RouterPolicy struct {
	NoAutoFocusClear   bool
	NoAutoModalDismiss bool
	NoPressCapture     bool
	DragSlop           float64 // <= 0 defaults to geom.TouchSlop
}

// Router manages Hover, Press, Pointer Capture, Drag Slop, Cursor, Focus, and
// Modal barriers directly against binding.Table and motion.Manager with 0 allocations.
type Router struct {
	hoverChain     [maxHoverChain]hoverEntry
	hoverLen       int
	modals         [maxModalStack]ModalScope
	modalLen       int
	pressedNode    uint64
	pressedLook    binding.LookID
	capturedNode   uint64
	scrollNode     uint64
	lastScrollTime time.Duration
	focusedNode    uint64
	focusedLook    binding.LookID
	downX, downY   float64
	dragSlop       bool
	cursor         geom.Cursor
	policy         RouterPolicy
	hitsBuf        []Region
}

// NewRouter constructs a clean pointer/focus Router.
func NewRouter() *Router { return &Router{} }

// SetPolicy configures behavioral delegation overrides on r.
func (r *Router) SetPolicy(p RouterPolicy) {
	if r != nil {
		r.policy = p
	}
}

// Policy returns the active behavioral policy on r.
func (r *Router) Policy() RouterPolicy {
	if r == nil {
		return RouterPolicy{}
	}
	return r.policy
}

func (r *Router) Hovered() uint64 {
	if r == nil || r.hoverLen == 0 {
		return 0
	}
	return r.hoverChain[0].node
}

// HoveredChain appends the active hovered NodeIDs (front-to-back) into dst[:0].
func (r *Router) HoveredChain(dst []uint64) []uint64 {
	out := dst[:0]
	if r == nil {
		return out
	}
	for i := range r.hoverLen {
		out = append(out, r.hoverChain[i].node)
	}
	return out
}

// Pressed returns the currently pressed NodeID (0 if none).
func (r *Router) Pressed() uint64 {
	if r == nil {
		return 0
	}
	return r.pressedNode
}

// Captured returns the currently pointer-captured NodeID (0 if none).
func (r *Router) Captured() uint64 {
	if r == nil {
		return 0
	}
	return r.capturedNode
}

// Focused returns the currently keyboard-focused NodeID (0 if none).
func (r *Router) Focused() uint64 {
	if r == nil {
		return 0
	}
	return r.focusedNode
}

// Cursor returns the active cursor shape resolved by the router.
func (r *Router) Cursor() geom.Cursor {
	if r == nil {
		return geom.CursorDefault
	}
	return r.cursor
}

// ModalDepth returns the number of active modal barriers on r.
func (r *Router) ModalDepth() int {
	if r == nil {
		return 0
	}
	return r.modalLen
}

// ActiveModal returns the topmost active ModalScope, if any.
func (r *Router) ActiveModal() (ModalScope, bool) {
	if r == nil || r.modalLen == 0 {
		return ModalScope{}, false
	}
	return r.modals[r.modalLen-1], true
}

// PushModal activates a modal barrier scope (or updates an existing scope matching
// scope.ID in place without reordering the stack or clearing live pointer state).
func (r *Router) PushModal(scope ModalScope, tbl *binding.Table, mot *motion.Manager) bool {
	if r == nil || scope.ID == 0 {
		return false
	}
	for i := 0; i < r.modalLen; i++ {
		if r.modals[i].ID == scope.ID {
			r.modals[i] = scope
			return true
		}
	}
	if r.modalLen >= maxModalStack {
		return false
	}
	r.modals[r.modalLen] = scope
	r.modalLen++
	var dummy RouterResult
	r.setHoverChain(nil, tbl, mot, &dummy)
	r.clearPress(tbl, mot, &dummy)
	r.capturedNode = 0
	r.scrollNode = 0
	r.dragSlop = false
	if !r.policy.NoAutoFocusClear {
		r.SetFocus(0, 0, tbl, mot)
	}
	r.cursor = geom.CursorDefault
	return true
}

// PopModal removes the modal barrier matching id (preserving outer scopes).
func (r *Router) PopModal(id uint64) bool {
	if r == nil || id == 0 || r.modalLen == 0 {
		return false
	}
	for i := r.modalLen - 1; i >= 0; i-- {
		if r.modals[i].ID == id {
			copy(r.modals[i:r.modalLen-1], r.modals[i+1:r.modalLen])
			r.modalLen--
			r.modals[r.modalLen] = ModalScope{}
			return true
		}
	}
	return false
}

// SetCapture sets explicit pointer capture to nodeID (0 releases).
func (r *Router) SetCapture(nodeID uint64) {
	if r != nil {
		r.capturedNode = nodeID
		if nodeID == 0 {
			r.dragSlop = false
		}
	}
}

// ReleaseCapture clears any active pointer capture.
func (r *Router) ReleaseCapture() {
	if r != nil {
		r.capturedNode = 0
		r.dragSlop = false
	}
}

// InvalidateNode clears capture, scroll-lock, press, focus, and hover references
// to a removed or unmounted nodeID without perturbing unrelated ancestor hovers.
func (r *Router) InvalidateNode(nodeID uint64, tbl *binding.Table, mot *motion.Manager) {
	if r == nil || nodeID == 0 {
		return
	}
	var dummy RouterResult
	if r.capturedNode == nodeID {
		r.capturedNode = 0
		r.dragSlop = false
	}
	if r.scrollNode == nodeID {
		r.scrollNode = 0
	}
	if r.pressedNode == nodeID {
		r.clearPress(tbl, mot, &dummy)
	}
	if r.focusedNode == nodeID {
		r.SetFocus(0, 0, tbl, mot)
	}
	r.removeHoverNode(nodeID, tbl, mot)
}

// SetFocus transfers keyboard focus to nodeID (0 clears focus) and updates LookFocused.
func (r *Router) SetFocus(nodeID uint64, look binding.LookID, tbl *binding.Table, mot *motion.Manager) bool {
	if nodeID == 0 {
		look = 0
	}
	if r == nil || (r.focusedNode == nodeID && r.focusedLook == look) {
		return false
	}
	if tbl != nil && r.focusedLook != 0 && r.focusedLook != look {
		tbl.SetLookFlag(mot, r.focusedLook, binding.LookFocused, false)
	}
	r.focusedNode = nodeID
	r.focusedLook = look
	if tbl != nil && nodeID != 0 && look != 0 {
		tbl.SetLookFlag(mot, look, binding.LookFocused, true)
	}
	return true
}

// HandleEvent processes pointer/focus lifecycle events against idx and updates Look flags.
func (r *Router) HandleEvent(ev geom.SurfaceEvent, idx *Index, plan *scene.FramePlan, viewport geom.RectF, tbl *binding.Table, mot *motion.Manager) RouterResult {
	var res RouterResult
	if r == nil {
		return res
	}

	switch ev.Kind {
	case geom.PointerMove:
		if r.capturedNode != 0 && idx != nil {
			slop := r.policy.DragSlop
			if slop <= 0 {
				slop = geom.TouchSlop
			}
			if !r.dragSlop && math.Hypot(ev.X-r.downX, ev.Y-r.downY) >= slop {
				r.dragSlop = true
			}
			if capReg, ok := idx.Find(r.capturedNode); ok && r.regionAllowed(&capReg, plan) {
				res.Hit = capReg
				res.HasHit = true
				res.DragExceeded = r.dragSlop
				res.NeedsL2 = capReg.HasHandler
				r.setCursor(&res, capReg.Cursor)
				return res
			}
			// Captured region vanished or fell behind active modal; clear stale capture.
			r.clearPress(tbl, mot, &res)
			r.capturedNode = 0
			r.dragSlop = false
			res.NeedsL2 = true
		}
		if idx != nil {
			r.hitsBuf = r.filterModalHits(idx.HitTestAll(r.hitsBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y)), plan)
			hits := r.hitsBuf
			if len(hits) > 0 {
				res.Hit = hits[0]
				res.HasHit = true
				r.setHoverChain(hits, tbl, mot, &res)
				r.setCursor(&res, hits[0].Cursor)
				if hitsAnyHandler(hits) {
					res.NeedsL2 = true
				}
			} else {
				r.setHoverChain(nil, tbl, mot, &res)
				r.setCursor(&res, geom.CursorDefault)
			}
		}

	case geom.PointerDown:
		if ev.Button != 0 && r.capturedNode != 0 && idx != nil {
			if capReg, ok := idx.Find(r.capturedNode); ok && r.regionAllowed(&capReg, plan) {
				res.Hit = capReg
				res.HasHit = true
				res.NeedsL2 = capReg.HasHandler
				return res
			}
		}
		if idx == nil {
			return res
		}
		r.hitsBuf = r.filterModalHits(idx.HitTestAll(r.hitsBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y)), plan)
		hits := r.hitsBuf
		if len(hits) == 0 {
			if ev.Button == 0 {
				if r.modalLen > 0 {
					r.setHoverChain(nil, tbl, mot, &res)
					r.setCursor(&res, geom.CursorDefault)
					top := r.modals[r.modalLen-1]
					if top.DismissOnOut && !r.policy.NoAutoModalDismiss {
						res.DismissedModal = top.ID
						res.NeedsL2 = true
					}
				}
				if r.focusedNode != 0 && !r.policy.NoAutoFocusClear {
					if r.SetFocus(0, 0, tbl, mot) {
						res.FocusChanged = true
						res.NeedsL2 = true
					}
				}
			}
			return res
		}
		reg := hits[0]
		res.Hit = reg
		res.HasHit = true
		r.setHoverChain(hits, tbl, mot, &res)
		r.setCursor(&res, reg.Cursor)
		if ev.Button == 0 {
			r.downX, r.downY = ev.X, ev.Y
			r.dragSlop = false
			if reg.Flags&(FlagPressable|FlagCapturable|FlagDraggable) != 0 || reg.HasHandler {
				r.setPress(reg.NodeID, reg.Look, tbl, mot, &res)
			}
			if reg.Flags&(FlagCapturable|FlagDraggable) != 0 || (!r.policy.NoPressCapture && reg.Flags&FlagPressable != 0) {
				r.capturedNode = reg.NodeID
			}
			if reg.Flags&FlagFocusable != 0 {
				if r.SetFocus(reg.NodeID, reg.Look, tbl, mot) {
					res.FocusChanged = true
				}
			} else if r.focusedNode != 0 && !r.policy.NoAutoFocusClear && reg.Flags&FlagPreserveFocus == 0 {
				if r.SetFocus(0, 0, tbl, mot) {
					res.FocusChanged = true
				}
			}
		}
		if hitsAnyHandler(hits) || res.FocusChanged {
			res.NeedsL2 = true
		}

	case geom.PointerUp:
		if ev.Button != 0 {
			if r.capturedNode != 0 && idx != nil {
				if capReg, ok := idx.Find(r.capturedNode); ok && r.regionAllowed(&capReg, plan) {
					res.Hit = capReg
					res.HasHit = true
					res.NeedsL2 = capReg.HasHandler
				}
			} else if idx != nil {
				r.hitsBuf = r.filterModalHits(idx.HitTestAll(r.hitsBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y)), plan)
				hits := r.hitsBuf
				if len(hits) > 0 {
					res.Hit = hits[0]
					res.HasHit = true
					res.NeedsL2 = hits[0].HasHandler
				}
			}
			return res
		}
		var prevPressed uint64
		var prevWasHandler bool
		if r.pressedNode != 0 {
			prevPressed = r.pressedNode
			if idx != nil {
				if pr, ok := idx.Find(prevPressed); ok {
					prevWasHandler = pr.HasHandler
				}
			}
		}
		r.clearPress(tbl, mot, &res)
		r.capturedNode = 0
		if idx != nil {
			r.hitsBuf = r.filterModalHits(idx.HitTestAll(r.hitsBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y)), plan)
			hits := r.hitsBuf
			if len(hits) > 0 {
				reg := hits[0]
				res.Hit = reg
				res.HasHit = true
				r.setHoverChain(hits, tbl, mot, &res)
				r.setCursor(&res, reg.Cursor)
				if !ev.Canceled && prevPressed != 0 && reg.NodeID == prevPressed && !r.dragSlop {
					res.ClickedNode = reg.NodeID
				}
				if hitsAnyHandler(hits) {
					res.NeedsL2 = true
				}
			} else {
				r.setHoverChain(nil, tbl, mot, &res)
				r.setCursor(&res, geom.CursorDefault)
			}
		}
		if prevWasHandler || res.ClickedNode != 0 {
			res.NeedsL2 = true
		}
		r.dragSlop = false

	case geom.PointerLeave:
		if r.capturedNode != 0 {
			res.NeedsL2 = true
		}
		r.setHoverChain(nil, tbl, mot, &res)
		if r.capturedNode == 0 {
			r.setCursor(&res, geom.CursorDefault)
		}

	case geom.PointerCancel:
		r.clearPress(tbl, mot, &res)
		r.capturedNode = 0
		r.scrollNode = 0
		r.dragSlop = false
		res.NeedsL2 = true

	case geom.PointerScroll:
		dtSec := 1.0 / 60.0
		rawDtSec := dtSec
		if ev.Timestamp > 0 {
			if r.lastScrollTime > 0 && ev.Timestamp > r.lastScrollTime {
				raw := (ev.Timestamp - r.lastScrollTime).Seconds()
				if raw < 0.001 {
					raw = 0.001
				}
				rawDtSec = raw
				dtSec = min(raw, 0.05)
			}
			r.lastScrollTime = ev.Timestamp
		}
		applyDt := dtSec
		if ev.ScrollPhase == geom.ScrollPhaseEnded {
			applyDt = rawDtSec
		}
		if idx == nil {
			return res
		}
		var target Region
		found := false
		if r.scrollNode != 0 && (ev.ScrollPhase == geom.ScrollPhaseChanged ||
			ev.ScrollPhase == geom.ScrollPhaseEnded ||
			ev.ScrollPhase == geom.ScrollPhaseCancelled) {
			if lockReg, ok := idx.Find(r.scrollNode); ok && r.regionAllowed(&lockReg, plan) {
				target = lockReg
				found = true
			} else {
				r.scrollNode = 0
			}
		}
		if !found {
			r.hitsBuf = r.filterModalHits(idx.HitTestScroll(r.hitsBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y)), plan)
			hits := r.hitsBuf
			for i := range hits {
				h := &hits[i]
				if h.Flags&FlagScrollable == 0 && !h.ScrollX.IsValid() && !h.ScrollY.IsValid() {
					continue
				}
				if h.HasHandler {
					target = *h
					found = true
					break
				}
				if (ev.DX != 0 && h.ScrollX.IsValid()) ||
					(ev.DY != 0 && h.ScrollY.IsValid()) ||
					(ev.DX == 0 && ev.DY == 0 && (h.ScrollX.IsValid() || h.ScrollY.IsValid())) {
					target = *h
					found = true
					break
				}
			}
		}
		if (ev.ScrollPhase == geom.ScrollPhaseMayBegin || ev.ScrollPhase == geom.ScrollPhaseBegan ||
			(ev.ScrollPhase == geom.ScrollPhaseChanged && r.scrollNode == 0)) &&
			found && (ev.DX != 0 || ev.DY != 0 || target.HasHandler) {
			r.scrollNode = target.NodeID
		} else if ev.ScrollPhase == geom.ScrollPhaseEnded || ev.ScrollPhase == geom.ScrollPhaseCancelled {
			r.scrollNode = 0
		}
		if !found {
			return res
		}
		res.Hit = target
		res.HasHit = true
		res.ScrollTarget = target.NodeID
		if target.HasHandler {
			res.NeedsL2 = true
			return res
		}
		if mot != nil {
			applied := false
			if target.ScrollX.IsValid() && (ev.DX != 0 || ev.ScrollPhase != geom.ScrollPhaseNone) {
				if mot.ApplyScrollMomentum(target.ScrollX, float32(ev.DX), ev.ScrollPhase, ev.Precise, ev.Momentum, applyDt, nil) {
					applied = true
				}
			}
			if target.ScrollY.IsValid() && (ev.DY != 0 || ev.ScrollPhase != geom.ScrollPhaseNone) {
				if mot.ApplyScrollMomentum(target.ScrollY, float32(ev.DY), ev.ScrollPhase, ev.Precise, ev.Momentum, applyDt, nil) {
					applied = true
				}
			}
			if applied {
				res.ScrollHandled = true
				res.NeedsL2 = false
				return res
			}
		}
		res.NeedsL2 = true

	case geom.SurfaceBlur:
		r.clearPress(tbl, mot, &res)
		r.setHoverChain(nil, tbl, mot, &res)
		r.capturedNode = 0
		r.scrollNode = 0
		r.dragSlop = false
		if !r.policy.NoAutoFocusClear && r.SetFocus(0, 0, tbl, mot) {
			res.FocusChanged = true
		}
		r.setCursor(&res, geom.CursorDefault)
		res.NeedsL2 = true
	}
	return res
}

func modalBarrierKey(m ModalScope, plan *scene.FramePlan) (k0, k1 int64) {
	if m.Layer != 0 && plan != nil && int(m.Layer) < len(plan.LayerPaintRank) {
		return int64(plan.LayerPaintRank[m.Layer]), int64(m.MinZOrder)
	}
	return 0, int64(m.MinZOrder)
}

func regionAllowedByModal(reg *Region, m ModalScope, plan *scene.FramePlan) bool {
	r0, r1, _ := regionSortKey(reg, plan)
	m0, m1 := modalBarrierKey(m, plan)
	return r0 > m0 || (r0 == m0 && r1 >= m1)
}

func (r *Router) regionAllowed(reg *Region, plan *scene.FramePlan) bool {
	if r.modalLen == 0 {
		return true
	}
	return regionAllowedByModal(reg, r.modals[r.modalLen-1], plan)
}

// FilterHits filters hits in place to only those allowed by the topmost active ModalScope.
func (r *Router) FilterHits(hits []Region, plan *scene.FramePlan) []Region {
	if r == nil {
		return hits
	}
	return r.filterModalHits(hits, plan)
}

func (r *Router) filterModalHits(hits []Region, plan *scene.FramePlan) []Region {
	if r.modalLen == 0 || len(hits) == 0 {
		return hits
	}
	top := r.modals[r.modalLen-1]
	n := 0
	for i := range hits {
		if regionAllowedByModal(&hits[i], top, plan) {
			hits[n] = hits[i]
			n++
		}
	}
	return hits[:n]
}

func hitsAnyHandler(hits []Region) bool {
	for i := range hits {
		if hits[i].HasHandler {
			return true
		}
	}
	return false
}

func (r *Router) setHoverChain(hits []Region, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	var next [maxHoverChain]hoverEntry
	nextLen := 0
	for i := range hits {
		h := &hits[i]
		if h.NodeID == 0 {
			continue
		}
		if i > 0 && h.Flags&FlagHoverable == 0 && h.Look == 0 {
			continue
		}
		dup := false
		for j := range nextLen {
			if next[j].node == h.NodeID {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		next[nextLen] = hoverEntry{node: h.NodeID, look: h.Look, hasHandler: h.HasHandler}
		nextLen++
		if nextLen == maxHoverChain {
			break
		}
	}

	if nextLen == r.hoverLen {
		same := true
		for i := range nextLen {
			if r.hoverChain[i] != next[i] {
				same = false
				break
			}
		}
		if same {
			return
		}
	}

	for i := range r.hoverLen {
		old := r.hoverChain[i]
		keepNode := false
		for j := range nextLen {
			if next[j].node == old.node {
				keepNode = true
				break
			}
		}
		if !keepNode && old.hasHandler {
			res.NeedsL2 = true
			break
		}
	}
	if !res.NeedsL2 {
		for i := range nextLen {
			if !next[i].hasHandler {
				continue
			}
			wasPresent := false
			for j := range r.hoverLen {
				if r.hoverChain[j].node == next[i].node {
					wasPresent = true
					break
				}
			}
			if !wasPresent {
				res.NeedsL2 = true
				break
			}
		}
	}

	if tbl != nil {
		for i := range r.hoverLen {
			oldLook := r.hoverChain[i].look
			if oldLook == 0 {
				continue
			}
			keep := false
			for j := range nextLen {
				if next[j].look == oldLook {
					keep = true
					break
				}
			}
			if !keep {
				tbl.SetLookFlag(mot, oldLook, binding.LookHovered, false)
			}
		}
		for i := range nextLen {
			newLook := next[i].look
			if newLook == 0 {
				continue
			}
			wasActive := false
			for j := range r.hoverLen {
				if r.hoverChain[j].look == newLook {
					wasActive = true
					break
				}
			}
			if !wasActive {
				tbl.SetLookFlag(mot, newLook, binding.LookHovered, true)
			}
		}
	}

	r.hoverChain = next
	r.hoverLen = nextLen
	res.HoverChanged = true
}

func (r *Router) removeHoverNode(nodeID uint64, tbl *binding.Table, mot *motion.Manager) {
	pos := -1
	for i := range r.hoverLen {
		if r.hoverChain[i].node == nodeID {
			pos = i
			break
		}
	}
	if pos < 0 {
		return
	}
	oldLook := r.hoverChain[pos].look
	copy(r.hoverChain[pos:r.hoverLen-1], r.hoverChain[pos+1:r.hoverLen])
	r.hoverLen--
	r.hoverChain[r.hoverLen] = hoverEntry{}
	if tbl != nil && oldLook != 0 {
		keep := false
		for i := range r.hoverLen {
			if r.hoverChain[i].look == oldLook {
				keep = true
				break
			}
		}
		if !keep {
			tbl.SetLookFlag(mot, oldLook, binding.LookHovered, false)
		}
	}
}

func (r *Router) setPress(node uint64, look binding.LookID, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	if r.pressedNode == node && r.pressedLook == look {
		return
	}
	if tbl != nil && r.pressedLook != 0 && r.pressedLook != look {
		tbl.SetLookFlag(mot, r.pressedLook, binding.LookPressed, false)
	}
	r.pressedNode = node
	r.pressedLook = look
	if tbl != nil && node != 0 && look != 0 {
		tbl.SetLookFlag(mot, look, binding.LookPressed, true)
	}
	res.PressChanged = true
}

func (r *Router) clearPress(tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	if r.pressedNode == 0 && r.pressedLook == 0 {
		return
	}
	if tbl != nil && r.pressedLook != 0 {
		tbl.SetLookFlag(mot, r.pressedLook, binding.LookPressed, false)
	}
	r.pressedNode = 0
	r.pressedLook = 0
	res.PressChanged = true
}

func (r *Router) setCursor(res *RouterResult, c geom.Cursor) {
	res.Cursor = c
	if r.cursor != c {
		r.cursor = c
		res.CursorChanged = true
	}
}
