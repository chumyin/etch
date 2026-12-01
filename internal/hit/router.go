package hit

import (
	"math"

	"github.com/ekesti/etch/internal/binding"
	"github.com/ekesti/etch/internal/motion"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

// RouterResult summarizes L1 state changes produced by handling one SurfaceEvent.
type RouterResult struct {
	Hit           Region
	HasHit        bool
	ClickedNode   uint64
	HoverChanged  bool
	PressChanged  bool
	FocusChanged  bool
	Cursor        platform.Cursor
	CursorChanged bool
	DragExceeded  bool
	// NeedsL2 reports whether any affected node declared HasHandler or triggered a click/focus semantic event.
	NeedsL2 bool
}

// Router manages Hover, Press, Pointer Capture, Drag Slop, Cursor, and Focus
// transitions directly against binding.Table and motion.Manager with 0 allocations.
type Router struct {
	hoveredNode  uint64
	hoveredLook  binding.LookID
	pressedNode  uint64
	pressedLook  binding.LookID
	capturedNode uint64
	focusedNode  uint64
	focusedLook  binding.LookID
	downX, downY float64
	dragSlop     bool
	cursor       platform.Cursor
}

// NewRouter constructs a clean pointer/focus Router.
func NewRouter() *Router { return &Router{} }

func (r *Router) Hovered() uint64          { return r.hoveredNode }
func (r *Router) Pressed() uint64          { return r.pressedNode }
func (r *Router) Captured() uint64         { return r.capturedNode }
func (r *Router) Focused() uint64          { return r.focusedNode }
func (r *Router) Cursor() platform.Cursor  { return r.cursor }

// SetFocus transfers keyboard focus to nodeID (0 clears focus) and updates LookFocused.
func (r *Router) SetFocus(nodeID uint64, look binding.LookID, tbl *binding.Table, mot *motion.Manager) bool {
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
func (r *Router) HandleEvent(ev platform.SurfaceEvent, idx *Index, plan *scene.FramePlan, viewport platform.RectF, tbl *binding.Table, mot *motion.Manager) RouterResult {
	var res RouterResult
	if r == nil {
		return res
	}

	switch ev.Kind {
	case platform.PointerMove:
		if r.capturedNode != 0 && idx != nil {
			if !r.dragSlop && math.Hypot(ev.X-r.downX, ev.Y-r.downY) >= platform.TouchSlop {
				r.dragSlop = true
			}
			if capReg, ok := idx.Find(r.capturedNode); ok {
				res.Hit = capReg
				res.HasHit = true
				res.DragExceeded = r.dragSlop
				res.NeedsL2 = capReg.HasHandler
				r.setCursor(&res, capReg.Cursor)
				return res
			}
			// Captured region vanished between frames; clear stale capture.
			r.clearPress(tbl, mot, &res)
			r.capturedNode = 0
			r.dragSlop = false
		}
		if idx != nil {
			reg, ok := idx.HitTest(plan, viewport, float32(ev.X), float32(ev.Y))
			if ok {
				res.Hit = reg
				res.HasHit = true
				r.setHover(reg.NodeID, reg.Look, tbl, mot, &res)
				r.setCursor(&res, reg.Cursor)
				res.NeedsL2 = reg.HasHandler
			} else {
				r.setHover(0, 0, tbl, mot, &res)
				r.setCursor(&res, platform.CursorDefault)
			}
		}

	case platform.PointerDown:
		if ev.Button != 0 && r.capturedNode != 0 && idx != nil {
			if capReg, ok := idx.Find(r.capturedNode); ok {
				res.Hit = capReg
				res.HasHit = true
				res.NeedsL2 = capReg.HasHandler
				return res
			}
		}
		if idx == nil {
			return res
		}
		reg, ok := idx.HitTest(plan, viewport, float32(ev.X), float32(ev.Y))
		if !ok {
			if ev.Button == 0 && r.focusedNode != 0 {
				if r.SetFocus(0, 0, tbl, mot) {
					res.FocusChanged = true
					res.NeedsL2 = true
				}
			}
			return res
		}
		res.Hit = reg
		res.HasHit = true
		r.setHover(reg.NodeID, reg.Look, tbl, mot, &res)
		r.setCursor(&res, reg.Cursor)
		if ev.Button == 0 {
			r.downX, r.downY = ev.X, ev.Y
			r.dragSlop = false
			if reg.Flags&(FlagPressable|FlagCapturable|FlagDraggable) != 0 || reg.HasHandler {
				r.setPress(reg.NodeID, reg.Look, tbl, mot, &res)
			}
			if reg.Flags&(FlagCapturable|FlagDraggable|FlagPressable) != 0 {
				r.capturedNode = reg.NodeID
			}
			if reg.Flags&FlagFocusable != 0 {
				if r.SetFocus(reg.NodeID, reg.Look, tbl, mot) {
					res.FocusChanged = true
				}
			} else if r.focusedNode != 0 {
				if r.SetFocus(0, 0, tbl, mot) {
					res.FocusChanged = true
				}
			}
		}
		if reg.HasHandler || res.FocusChanged {
			res.NeedsL2 = true
		}

	case platform.PointerUp:
		if ev.Button != 0 {
			if r.capturedNode != 0 && idx != nil {
				if capReg, ok := idx.Find(r.capturedNode); ok {
					res.Hit = capReg
					res.HasHit = true
					res.NeedsL2 = capReg.HasHandler
				}
			} else if idx != nil {
				if reg, ok := idx.HitTest(plan, viewport, float32(ev.X), float32(ev.Y)); ok {
					res.Hit = reg
					res.HasHit = true
					res.NeedsL2 = reg.HasHandler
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
			reg, ok := idx.HitTest(plan, viewport, float32(ev.X), float32(ev.Y))
			if ok {
				res.Hit = reg
				res.HasHit = true
				r.setHover(reg.NodeID, reg.Look, tbl, mot, &res)
				r.setCursor(&res, reg.Cursor)
				if !ev.Canceled && prevPressed != 0 && reg.NodeID == prevPressed && !r.dragSlop {
					res.ClickedNode = reg.NodeID
				}
				if reg.HasHandler {
					res.NeedsL2 = true
				}
			} else {
				r.setHover(0, 0, tbl, mot, &res)
				r.setCursor(&res, platform.CursorDefault)
			}
		}
		if prevWasHandler || res.ClickedNode != 0 {
			res.NeedsL2 = true
		}
		r.dragSlop = false

	case platform.PointerLeave:
		r.setHover(0, 0, tbl, mot, &res)
		if r.capturedNode == 0 {
			r.setCursor(&res, platform.CursorDefault)
		}

	case platform.PointerCancel:
		r.clearPress(tbl, mot, &res)
		r.capturedNode = 0
		r.dragSlop = false
		res.NeedsL2 = true

	case platform.SurfaceBlur:
		r.clearPress(tbl, mot, &res)
		r.setHover(0, 0, tbl, mot, &res)
		r.capturedNode = 0
		r.dragSlop = false
		if r.SetFocus(0, 0, tbl, mot) {
			res.FocusChanged = true
		}
		r.setCursor(&res, platform.CursorDefault)
		res.NeedsL2 = true
	}
	return res
}

func (r *Router) setHover(node uint64, look binding.LookID, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	if r.hoveredNode == node && r.hoveredLook == look {
		return
	}
	if tbl != nil && r.hoveredLook != 0 && r.hoveredLook != look {
		tbl.SetLookFlag(mot, r.hoveredLook, binding.LookHovered, false)
	}
	r.hoveredNode = node
	r.hoveredLook = look
	if tbl != nil && node != 0 && look != 0 {
		tbl.SetLookFlag(mot, look, binding.LookHovered, true)
	}
	res.HoverChanged = true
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

func (r *Router) setCursor(res *RouterResult, c platform.Cursor) {
	res.Cursor = c
	if r.cursor != c {
		r.cursor = c
		res.CursorChanged = true
	}
}
