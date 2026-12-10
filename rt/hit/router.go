package hit

import (
	"slices"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/sys/input"
)

type RouterResult struct {
	Hit                                                Region
	HasHit                                             bool
	ClickedNode, ScrollTarget, DismissedModal          uint64
	ClickedGen, ScrollGen, ScrollChX, ScrollChY        uint32
	ScrollHandled, HoverChanged, PressChanged          bool
	FocusChanged, CursorChanged, DragExceeded, NeedsL2 bool
	Cursor                                             input.Cursor
}

const (
	maxHoverChain = 8
	maxModalStack = 8
)

type ModalScope struct {
	ID           uint64
	MinZOrder    int32
	DismissOnOut bool
}
type RouterPolicy struct {
	NoAutoFocusClear, NoAutoModalDismiss, NoPressCapture bool
	DragSlop                                             float64
}
type nodeGen struct {
	node uint64
	gen  uint32
}
type Router struct {
	mu                                           sync.Mutex
	hoverChain                                   [maxHoverChain]nodeGen
	hoverHandlers                                uint8
	hoverLen, modalLen                           int
	modals                                       [maxModalStack]ModalScope
	pressed, captured, scroll, momentum, focused nodeGen
	downX, downY                                 float64
	dragSlop                                     bool
	cursor                                       input.Cursor
	policy                                       RouterPolicy
	hitsBuf                                      []Region
}

func NewRouter() *Router { return &Router{} }
func (r *Router) SetPolicy(p RouterPolicy) {
	r.mu.Lock()
	r.policy = p
	r.mu.Unlock()
}
func (r *Router) Policy() RouterPolicy {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.policy
}
func (r *Router) Hovered() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hoverChain[0].node
}
func (r *Router) Pressed() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pressed.node
}
func (r *Router) PressedGen() uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pressed.gen
}
func (r *Router) Captured() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.captured.node
}
func (r *Router) Focused() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.focused.node
}
func (r *Router) ClearModals() {
	r.mu.Lock()
	r.modalLen = 0
	r.mu.Unlock()
}
func (r *Router) SetFocused(nodeID uint64, gen uint32) {
	r.mu.Lock()
	r.focused = pickNG(nodeID != 0, nodeGen{nodeID, gen})
	r.mu.Unlock()
}
func (r *Router) HoveredChain(dst []uint64) []uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := dst[:0]
	for i := range r.hoverLen {
		out = append(out, r.hoverChain[i].node)
	}
	return out
}
func (r *Router) PushModal(scope ModalScope) bool {
	if r == nil || scope.ID == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.modalLen {
		if r.modals[i].ID == scope.ID {
			r.modals[i] = scope
			return true
		}
	}
	if r.modalLen >= maxModalStack {
		return false
	}
	r.modals[r.modalLen], r.modalLen = scope, r.modalLen+1
	var dummy RouterResult
	r.clearLive(&dummy, !r.policy.NoAutoFocusClear)
	r.cursor = input.CursorDefault
	return true
}
func (r *Router) PopModal(id uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := r.modalLen - 1; i >= 0 && id != 0; i-- {
		if r.modals[i].ID == id {
			copy(r.modals[i:r.modalLen-1], r.modals[i+1:r.modalLen])
			r.modalLen--
			return true
		}
	}
	return false
}
func (r *Router) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	var dummy RouterResult
	r.modalLen, r.downX, r.downY, r.cursor, r.hitsBuf = 0, 0, 0, input.CursorDefault, r.hitsBuf[:0]
	r.clearLive(&dummy, true)
}

// RefreshHover re-evaluates hover targets and cursor at (x, y) after L1 transforms
// or snapshot updates without disturbing active pointer capture.
func (r *Router) RefreshHover(x, y float64, idx *Index, xforms []scene.TransformGPU, clips []scene.ClipNode, viewport geom.RectF) RouterResult {
	var res RouterResult
	if r == nil || idx == nil {
		return res
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.captured.node != 0 {
		return res
	}
	r.applyHover(r.queryHits(idx, xforms, clips, viewport, x, y, true), &res)
	return res
}

// QueryHits returns hit regions at (x, y) filtered by the active modal scope.
func (r *Router) QueryHits(idx *Index, xforms []scene.TransformGPU, clips []scene.ClipNode, viewport geom.RectF, x, y float64, stopOpaque bool, dst []Region) []Region {
	if idx == nil {
		return dst[:0]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	hits := idx.hitTest(x, y, xforms, clips, viewport, dst[:0], stopOpaque, false)
	if r.modalLen > 0 {
		minZ, n := r.modals[r.modalLen-1].MinZOrder, 0
		for _, h := range hits {
			if h.ZOrder >= minZ {
				hits[n], n = h, n+1
			}
		}
		hits = hits[:n]
	}
	return hits
}
func (r *Router) Handle(ev input.SurfaceEvent, idx *Index, xforms []scene.TransformGPU, clips []scene.ClipNode, viewport geom.RectF) RouterResult {
	var res RouterResult
	if r == nil {
		return res
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	switch ev.Kind {
	case input.PointerMove:
		r.handleMove(ev, idx, xforms, clips, viewport, &res)
	case input.PointerDown:
		r.handleDown(ev, idx, xforms, clips, viewport, &res)
	case input.PointerUp:
		r.handleUp(ev, idx, xforms, clips, viewport, &res)
	case input.PointerLeave:
		res.NeedsL2 = r.captured.node != 0
		r.setHoverChain(nil, &res)
		if r.captured.node == 0 {
			r.setCursor(&res, input.CursorDefault)
		}
	case input.PointerCancel:
		r.clearPress(&res)
		r.scroll, r.momentum, res.NeedsL2 = nodeGen{}, nodeGen{}, true
	case input.PointerScroll:
		r.handleScroll(ev, idx, xforms, clips, viewport, &res)
	case input.PointerLookUp:
		if hits := r.queryHits(idx, xforms, clips, viewport, ev.X, ev.Y, true); len(hits) > 0 {
			res.Hit, res.HasHit, res.NeedsL2 = hits[0], true, slices.ContainsFunc(hits, func(h Region) bool { return h.HasHandler })
		}
	case input.SurfaceBlur:
		r.clearLive(&res, !r.policy.NoAutoFocusClear)
		r.setCursor(&res, input.CursorDefault)
		res.NeedsL2 = true
	}
	return res
}
