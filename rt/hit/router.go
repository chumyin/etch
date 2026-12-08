package hit

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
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
	LookChanged    bool
	PressChanged   bool
	FocusChanged   bool
	Cursor         input.Cursor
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
	hoverChain   [maxHoverChain]hoverEntry
	hoverLen     int
	modals       [maxModalStack]ModalScope
	modalLen     int
	pressedNode  uint64
	pressedLook  binding.LookID
	capturedNode uint64
	scrollNode   uint64
	momentumNode uint64
	focusedNode  uint64
	focusedLook  binding.LookID
	downX, downY float64
	dragSlop     bool
	cursor       input.Cursor
	policy       RouterPolicy
	hitsBuf      []Region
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

// Hovered returns the topmost hovered NodeID (0 if none).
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
func (r *Router) Cursor() input.Cursor {
	if r == nil {
		return input.CursorDefault
	}
	return r.cursor
}

// SyncCursor updates the router's cached cursor when the currently hovered or
// captured region's cursor changes during a UI commit, returning true if the
// cursor shape changed.
func (r *Router) SyncCursor(c input.Cursor) bool {
	if r == nil || r.cursor == c {
		return false
	}
	r.cursor = c
	return true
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
	r.momentumNode = 0
	r.dragSlop = false
	if !r.policy.NoAutoFocusClear {
		r.SetFocus(0, 0, tbl, mot)
	}
	r.cursor = input.CursorDefault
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
	if r.momentumNode == nodeID {
		r.momentumNode = 0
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
func (r *Router) HandleEvent(ev input.SurfaceEvent, idx *Index, plan *scene.FramePlan, viewport geom.RectF, tbl *binding.Table, mot *motion.Manager) RouterResult {
	var res RouterResult
	if r == nil {
		return res
	}

	switch ev.Kind {
	case input.PointerMove:
		r.handlePointerMove(ev, idx, plan, viewport, tbl, mot, &res)

	case input.PointerDown:
		r.handlePointerDown(ev, idx, plan, viewport, tbl, mot, &res)

	case input.PointerUp:
		r.handlePointerUp(ev, idx, plan, viewport, tbl, mot, &res)

	case input.PointerLeave:
		if r.capturedNode != 0 {
			res.NeedsL2 = true
		}
		r.setHoverChain(nil, tbl, mot, &res)
		if r.capturedNode == 0 {
			r.setCursor(&res, input.CursorDefault)
		}

	case input.PointerCancel:
		r.clearPress(tbl, mot, &res)
		r.capturedNode = 0
		r.scrollNode = 0
		r.momentumNode = 0
		r.dragSlop = false
		res.NeedsL2 = true

	case input.PointerScroll:
		r.handlePointerScroll(ev, idx, plan, viewport, mot, &res)

	case input.PointerLookUp:
		if idx != nil {
			if hits := r.queryModalHits(idx, plan, viewport, ev.X, ev.Y); len(hits) > 0 {
				res.Hit = hits[0]
				res.HasHit = true
				res.NeedsL2 = hitsAnyHandler(hits)
			}
		}

	case input.SurfaceBlur:
		r.clearPress(tbl, mot, &res)
		r.setHoverChain(nil, tbl, mot, &res)
		r.capturedNode = 0
		r.scrollNode = 0
		r.momentumNode = 0
		r.dragSlop = false
		if !r.policy.NoAutoFocusClear {
			oldLook := r.focusedLook
			if r.SetFocus(0, 0, tbl, mot) {
				res.FocusChanged = true
				if tbl != nil && oldLook != 0 {
					res.LookChanged = true
				}
			}
		}
		r.setCursor(&res, input.CursorDefault)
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
