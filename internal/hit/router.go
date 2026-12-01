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

const maxHoverChain = 8

type hoverEntry struct {
	node uint64
	look binding.LookID
}

// Router manages Hover, Press, Pointer Capture, Drag Slop, Cursor, and Focus
// transitions directly against binding.Table and motion.Manager with 0 allocations.
type Router struct {
	hoverChain   [maxHoverChain]hoverEntry
	hoverLen     int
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

func (r *Router) Pressed() uint64         { return r.pressedNode }
func (r *Router) Captured() uint64        { return r.capturedNode }
func (r *Router) Focused() uint64         { return r.focusedNode }
func (r *Router) Cursor() platform.Cursor { return r.cursor }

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
			var hitBuf [16]Region
			hits := idx.HitTestAll(hitBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y))
			if len(hits) > 0 {
				res.Hit = hits[0]
				res.HasHit = true
				r.setHoverChain(hits, tbl, mot, &res)
				r.setCursor(&res, hits[0].Cursor)
				res.NeedsL2 = hitsAnyHandler(hits)
			} else {
				r.setHoverChain(nil, tbl, mot, &res)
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
		var hitBuf [16]Region
		hits := idx.HitTestAll(hitBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y))
		if len(hits) == 0 {
			if ev.Button == 0 && r.focusedNode != 0 {
				if r.SetFocus(0, 0, tbl, mot) {
					res.FocusChanged = true
					res.NeedsL2 = true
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
		if hitsAnyHandler(hits) || res.FocusChanged {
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
			var hitBuf [16]Region
			hits := idx.HitTestAll(hitBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y))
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
				r.setCursor(&res, platform.CursorDefault)
			}
		}
		if prevWasHandler || res.ClickedNode != 0 {
			res.NeedsL2 = true
		}
		r.dragSlop = false

	case platform.PointerLeave:
		r.setHoverChain(nil, tbl, mot, &res)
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
		r.setHoverChain(nil, tbl, mot, &res)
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
		next[nextLen] = hoverEntry{node: h.NodeID, look: h.Look}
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
