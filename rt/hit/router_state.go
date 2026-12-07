package hit

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"math"
)

type hoverEntry struct {
	node       uint64
	look       binding.LookID
	hasHandler bool
}

func (r *Router) queryModalHits(idx *Index, plan *scene.FramePlan, viewport geom.RectF, x, y float64) []Region {
	r.hitsBuf = r.filterModalHits(idx.HitTestAll(r.hitsBuf[:0], plan, viewport, float32(x), float32(y)), plan)
	return r.hitsBuf
}

func (r *Router) applyHoverFromHits(hits []Region, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	if len(hits) > 0 {
		res.Hit = hits[0]
		res.HasHit = true
		r.setHoverChain(hits, tbl, mot, res)
		r.setCursor(res, hits[0].Cursor)
		if hitsAnyHandler(hits) {
			res.NeedsL2 = true
		}
		return
	}
	r.setHoverChain(nil, tbl, mot, res)
	r.setCursor(res, input.CursorDefault)
}

func (r *Router) handlePointerMove(ev input.SurfaceEvent, idx *Index, plan *scene.FramePlan, viewport geom.RectF, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	r.momentumNode = 0
	if r.capturedNode != 0 && idx != nil {
		slop := r.policy.DragSlop
		if slop <= 0 {
			slop = input.TouchSlop
		}
		if !r.dragSlop && math.Hypot(ev.X-r.downX, ev.Y-r.downY) >= slop {
			r.dragSlop = true
		}
		if capReg, ok := idx.Find(r.capturedNode); ok && r.regionAllowed(&capReg, plan) {
			res.Hit = capReg
			res.HasHit = true
			res.DragExceeded = r.dragSlop
			res.NeedsL2 = capReg.HasHandler
			r.setCursor(res, capReg.Cursor)
			return
		}
		// Captured region vanished or fell behind active modal; clear stale capture.
		r.clearPress(tbl, mot, res)
		r.capturedNode = 0
		r.dragSlop = false
		res.NeedsL2 = true
	}
	if idx != nil {
		hits := r.queryModalHits(idx, plan, viewport, ev.X, ev.Y)
		r.applyHoverFromHits(hits, tbl, mot, res)
	}
}

func (r *Router) handlePointerDown(ev input.SurfaceEvent, idx *Index, plan *scene.FramePlan, viewport geom.RectF, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	r.momentumNode = 0
	if ev.Button != 0 && r.capturedNode != 0 && idx != nil {
		if capReg, ok := idx.Find(r.capturedNode); ok && r.regionAllowed(&capReg, plan) {
			res.Hit = capReg
			res.HasHit = true
			res.NeedsL2 = capReg.HasHandler
			return
		}
	}
	if idx == nil {
		return
	}
	hits := r.queryModalHits(idx, plan, viewport, ev.X, ev.Y)
	if len(hits) == 0 {
		if ev.Button == 0 {
			r.clearPress(tbl, mot, res)
			r.capturedNode = 0
			r.dragSlop = false
			if r.modalLen > 0 {
				r.setHoverChain(nil, tbl, mot, res)
				r.setCursor(res, input.CursorDefault)
				top := r.modals[r.modalLen-1]
				if top.DismissOnOut && !r.policy.NoAutoModalDismiss {
					res.DismissedModal = top.ID
					res.NeedsL2 = true
				}
			}
			if r.focusedNode != 0 && !r.policy.NoAutoFocusClear {
				r.setFocusWithRes(0, 0, tbl, mot, res)
			}
		}
		return
	}
	reg := hits[0]
	res.Hit = reg
	res.HasHit = true
	r.setHoverChain(hits, tbl, mot, res)
	r.setCursor(res, reg.Cursor)
	if ev.Button == 0 {
		r.downX, r.downY = ev.X, ev.Y
		r.dragSlop = false
		if reg.Flags&(FlagPressable|FlagCapturable|FlagDraggable) != 0 || reg.HasHandler {
			r.setPress(reg.NodeID, reg.Look, tbl, mot, res)
		} else {
			r.clearPress(tbl, mot, res)
		}
		if reg.Flags&(FlagCapturable|FlagDraggable) != 0 || (!r.policy.NoPressCapture && reg.Flags&FlagPressable != 0) {
			r.capturedNode = reg.NodeID
		} else {
			r.capturedNode = 0
		}
		if reg.Flags&FlagFocusable != 0 && reg.Flags&FlagPreserveFocus == 0 {
			r.setFocusWithRes(reg.NodeID, reg.Look, tbl, mot, res)
		} else if r.focusedNode != 0 && !r.policy.NoAutoFocusClear && reg.Flags&FlagPreserveFocus == 0 {
			r.setFocusWithRes(0, 0, tbl, mot, res)
		}
	}
	if hitsAnyHandler(hits) || res.FocusChanged {
		res.NeedsL2 = true
	}
}

func (r *Router) handlePointerUp(ev input.SurfaceEvent, idx *Index, plan *scene.FramePlan, viewport geom.RectF, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	if ev.Button != 0 {
		if r.capturedNode != 0 && idx != nil {
			if capReg, ok := idx.Find(r.capturedNode); ok && r.regionAllowed(&capReg, plan) {
				res.Hit = capReg
				res.HasHit = true
				res.NeedsL2 = capReg.HasHandler
			}
		} else if idx != nil {
			hits := r.queryModalHits(idx, plan, viewport, ev.X, ev.Y)
			if len(hits) > 0 {
				res.Hit = hits[0]
				res.HasHit = true
				res.NeedsL2 = hits[0].HasHandler
			}
		}
		return
	}
	var prevPressed uint64
	var prevWasHandler bool
	var prevFlags NodeFlags
	if r.pressedNode != 0 {
		prevPressed = r.pressedNode
		if idx != nil {
			if pr, ok := idx.Find(prevPressed); ok {
				prevWasHandler = pr.HasHandler
				prevFlags = pr.Flags
			}
		}
	}
	res.DragExceeded = r.dragSlop
	dragCanceled := r.dragSlop && (prevFlags&FlagDraggable != 0 || ev.Pointer == input.PointerTouch)
	r.clearPress(tbl, mot, res)
	r.capturedNode = 0
	if idx != nil {
		hits := r.queryModalHits(idx, plan, viewport, ev.X, ev.Y)
		r.applyHoverFromHits(hits, tbl, mot, res)
		if !ev.Canceled && prevPressed != 0 && !dragCanceled {
			for i := range hits {
				if hits[i].NodeID == prevPressed {
					res.ClickedNode = prevPressed
					break
				}
			}
		}
	}
	if prevWasHandler || res.ClickedNode != 0 {
		res.NeedsL2 = true
	}
	r.dragSlop = false
}

func (r *Router) handlePointerScroll(ev input.SurfaceEvent, idx *Index, plan *scene.FramePlan, viewport geom.RectF, mot *motion.Manager, res *RouterResult) {
	if idx == nil {
		return
	}
	var target Region
	found := false
	if !ev.Momentum {
		if r.scrollNode != 0 && (ev.ScrollPhase == input.ScrollPhaseChanged ||
			ev.ScrollPhase == input.ScrollPhaseEnded ||
			ev.ScrollPhase == input.ScrollPhaseCancelled) {
			if lockReg, ok := idx.Find(r.scrollNode); ok && r.regionAllowed(&lockReg, plan) {
				target = lockReg
				found = true
			} else {
				r.scrollNode = 0
			}
		}
	} else {
		r.scrollNode = 0
		if r.momentumNode != 0 && (ev.ScrollPhase == input.ScrollPhaseBegan ||
			ev.ScrollPhase == input.ScrollPhaseChanged ||
			ev.ScrollPhase == input.ScrollPhaseEnded ||
			ev.ScrollPhase == input.ScrollPhaseCancelled) {
			if lockReg, ok := idx.Find(r.momentumNode); ok && r.regionAllowed(&lockReg, plan) {
				target = lockReg
				found = true
			} else {
				r.momentumNode = 0
			}
		}
	}

	if !found {
		r.hitsBuf = r.filterModalHits(idx.HitTestScroll(r.hitsBuf[:0], plan, viewport, float32(ev.X), float32(ev.Y)), plan)
		hits := r.hitsBuf
		for i := range hits {
			h := &hits[i]
			if h.Flags&FlagScrollHandler != 0 {
				target = *h
				found = true
				break
			}
			if h.Flags&FlagScrollable == 0 && !h.ScrollX.IsValid() && !h.ScrollY.IsValid() {
				continue
			}
			if h.HasHandler && !h.ScrollX.IsValid() && !h.ScrollY.IsValid() {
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

	needsL2 := found && (target.Flags&FlagScrollHandler != 0 || (target.HasHandler && !target.ScrollX.IsValid() && !target.ScrollY.IsValid()))

	if !ev.Momentum {
		if ev.ScrollPhase == input.ScrollPhaseMayBegin || ev.ScrollPhase == input.ScrollPhaseBegan {
			r.momentumNode = 0
		}
		if found && (ev.ScrollPhase == input.ScrollPhaseMayBegin ||
			ev.ScrollPhase == input.ScrollPhaseBegan ||
			(ev.ScrollPhase == input.ScrollPhaseChanged && r.scrollNode == 0)) &&
			(ev.DX != 0 || ev.DY != 0 || needsL2) {
			r.scrollNode = target.NodeID
		} else if ev.ScrollPhase == input.ScrollPhaseEnded {
			if r.scrollNode != 0 {
				r.momentumNode = r.scrollNode
			} else if found && (ev.DX != 0 || ev.DY != 0 || needsL2) {
				r.momentumNode = target.NodeID
			}
			r.scrollNode = 0
		} else if ev.ScrollPhase == input.ScrollPhaseCancelled {
			r.scrollNode = 0
			r.momentumNode = 0
		}
	} else {
		if ev.ScrollPhase == input.ScrollPhaseEnded || ev.ScrollPhase == input.ScrollPhaseCancelled {
			r.momentumNode = 0
		} else if found && r.momentumNode == 0 {
			r.momentumNode = target.NodeID
		}
	}

	if !found {
		return
	}
	res.Hit = target
	res.HasHit = true
	res.ScrollTarget = target.NodeID
	if needsL2 {
		res.NeedsL2 = true
		return
	}
	if mot != nil {
		applied := false
		if target.ScrollX.IsValid() && (ev.DX != 0 || ev.ScrollPhase != input.ScrollPhaseNone) {
			if mot.ApplyScrollMomentum(target.ScrollX, float32(ev.DX), ev.ScrollPhase, ev.Precise, ev.Momentum, 0, nil) {
				applied = true
			}
		}
		if target.ScrollY.IsValid() && (ev.DY != 0 || ev.ScrollPhase != input.ScrollPhaseNone) {
			if mot.ApplyScrollMomentum(target.ScrollY, float32(ev.DY), ev.ScrollPhase, ev.Precise, ev.Momentum, 0, nil) {
				applied = true
			}
		}
		if applied {
			res.ScrollHandled = true
			res.NeedsL2 = false
			return
		}
	}
	res.NeedsL2 = true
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
				res.LookChanged = true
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
				res.LookChanged = true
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

func (r *Router) setFocusWithRes(nodeID uint64, look binding.LookID, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	oldLook := r.focusedLook
	if r.SetFocus(nodeID, look, tbl, mot) {
		res.FocusChanged = true
		res.NeedsL2 = true
		newLook := r.focusedLook
		if tbl != nil && oldLook != newLook && (oldLook != 0 || newLook != 0) {
			res.LookChanged = true
		}
	}
}

func (r *Router) setPress(node uint64, look binding.LookID, tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	if r.pressedNode == node && r.pressedLook == look {
		return
	}
	if tbl != nil && r.pressedLook != 0 && r.pressedLook != look {
		tbl.SetLookFlag(mot, r.pressedLook, binding.LookPressed, false)
		res.LookChanged = true
	}
	r.pressedNode = node
	r.pressedLook = look
	if tbl != nil && node != 0 && look != 0 {
		tbl.SetLookFlag(mot, look, binding.LookPressed, true)
		res.LookChanged = true
	}
	res.PressChanged = true
}

func (r *Router) clearPress(tbl *binding.Table, mot *motion.Manager, res *RouterResult) {
	if r.pressedNode == 0 && r.pressedLook == 0 {
		return
	}
	if tbl != nil && r.pressedLook != 0 {
		tbl.SetLookFlag(mot, r.pressedLook, binding.LookPressed, false)
		res.LookChanged = true
	}
	r.pressedNode = 0
	r.pressedLook = 0
	res.PressChanged = true
}

func (r *Router) setCursor(res *RouterResult, c input.Cursor) {
	res.Cursor = c
	if r.cursor != c {
		r.cursor = c
		res.CursorChanged = true
	}
}
