package hit

import (
	"github.com/ekesti/etch/gfx/geom"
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
type Router struct {
	hoverChain   [maxHoverChain]hoverEntry
	hoverLen     int
	modals       [maxModalStack]ModalScope
	modalLen     int
	pressedNode  uint64
	capturedNode uint64
	scrollNode   uint64
	momentumNode uint64
	focusedNode  uint64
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
func hitsAnyHandler(hits []Region) bool {
	for i := range hits {
		if hits[i].HasHandler {
			return true
		}
	}
	return false
}
