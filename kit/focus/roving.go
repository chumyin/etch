// Package focus provides headless keyboard navigation, roving focus, typeahead
// matching, selection models, and shared hover-delay coordination for L3 kits.
package focus

import (
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// Orientation configures which arrow keys advance focus in a roving group.
type Orientation uint8

const (
	Horizontal Orientation = iota
	Vertical
	Both
)

// RovingOpts configures RovingController navigation semantics.
type RovingOpts struct {
	Orientation Orientation
	Loop        bool
	RTL         bool
	PageStep    int
}

type rovingItem struct {
	key      ui.NodeKey
	disabled bool
}

// RovingController implements WAI-ARIA roving tabindex across a sequence of
// focusable items inside a ui.Scope. Create and retain it via ui.Use.
type RovingController struct {
	opts   RovingOpts
	items  []rovingItem
	active *ui.State[int]
}

// NewRovingController returns a RovingController initialized at activeIndex.
func NewRovingController(opts RovingOpts, activeIndex ...int) *RovingController {
	initIdx := 0
	if len(activeIndex) > 0 && activeIndex[0] >= 0 {
		initIdx = activeIndex[0]
	}
	return &RovingController{
		opts:   opts,
		active: ui.NewState(initIdx),
	}
}

// SetOpts updates roving configuration while preserving item registrations and state.
func (r *RovingController) SetOpts(opts RovingOpts) {
	if r != nil {
		r.opts = opts
	}
}

// Begin resets item registrations for the current build pass with capacity for count items.
func (r *RovingController) Begin(count int) {
	if r == nil {
		return
	}
	if count < 0 {
		count = 0
	}
	if cap(r.items) < count {
		r.items = make([]rovingItem, count)
	} else {
		r.items = r.items[:count]
		clear(r.items)
	}
}

// Register records key and disabled state at index i for the current build pass.
func (r *RovingController) Register(i int, key ui.NodeKey, disabled bool) {
	if r == nil || i < 0 {
		return
	}
	if i >= len(r.items) {
		grow := make([]rovingItem, i+1)
		copy(grow, r.items)
		r.items = grow
	}
	r.items[i] = rovingItem{key: key, disabled: disabled}
}

// Count returns the number of registered items.
func (r *RovingController) Count() int {
	if r == nil {
		return 0
	}
	return len(r.items)
}

// KeyAt returns the registered NodeKey at index i, or 0 if out of range.
func (r *RovingController) KeyAt(i int) ui.NodeKey {
	if r == nil || i < 0 || i >= len(r.items) {
		return 0
	}
	return r.items[i].key
}

// ActiveIndex returns the currently active item index without subscribing to rebuilds.
func (r *RovingController) ActiveIndex() int {
	if r == nil {
		return 0
	}
	return r.normalizeIndex(r.active.Peek())
}

// TrackActive subscribes the current ui.Scope to active index changes and returns it.
func (r *RovingController) TrackActive(c *ui.Ctx) int {
	if r == nil {
		return 0
	}
	return r.normalizeIndex(r.active.Get(c))
}

// SetActive updates the active item index without moving focus.
func (r *RovingController) SetActive(i int) {
	if r == nil || i < 0 {
		return
	}
	r.active.Set(i)
}

// TabIndex returns 0 for the active focusable item (or first enabled fallback)
// and -1 for all others. Pass c to subscribe to active-index transitions.
func (r *RovingController) TabIndex(c *ui.Ctx, i int) int {
	if r == nil || i < 0 || i >= len(r.items) || r.items[i].disabled {
		return -1
	}
	var cur int
	if c != nil {
		cur = r.TrackActive(c)
	} else {
		cur = r.ActiveIndex()
	}
	if i == cur {
		return 0
	}
	return -1
}

// FocusItem moves keyboard focus to item i (if enabled) and updates ActiveIndex.
func (r *RovingController) FocusItem(c *ui.Ctx, i int) bool {
	if r == nil || i < 0 || i >= len(r.items) || r.items[i].disabled {
		return false
	}
	r.active.Set(i)
	if c != nil && r.items[i].key != 0 {
		c.Focus(r.items[i].key)
	}
	return true
}

// FirstEnabled returns the first non-disabled item index.
func (r *RovingController) FirstEnabled() (int, bool) {
	if r == nil {
		return -1, false
	}
	for i, it := range r.items {
		if !it.disabled {
			return i, true
		}
	}
	return -1, false
}

// LastEnabled returns the last non-disabled item index.
func (r *RovingController) LastEnabled() (int, bool) {
	if r == nil {
		return -1, false
	}
	for i := len(r.items) - 1; i >= 0; i-- {
		if !r.items[i].disabled {
			return i, true
		}
	}
	return -1, false
}

// Move advances from index cur by step (+1 or -1) skipping disabled items.
func (r *RovingController) Move(cur, step int) (int, bool) {
	if r == nil || len(r.items) == 0 || step == 0 {
		return -1, false
	}
	dir := 1
	if step < 0 {
		dir = -1
	}
	n := len(r.items)
	if !r.opts.Loop {
		i := cur + dir
		for i >= 0 && i < n {
			if !r.items[i].disabled {
				return i, i != cur
			}
			i += dir
		}
		return -1, false
	}
	if cur < 0 || cur >= n {
		if dir > 0 {
			return r.FirstEnabled()
		}
		return r.LastEnabled()
	}
	for off := 1; off <= n; off++ {
		idx := (cur + off*dir) % n
		if idx < 0 {
			idx += n
		}
		if !r.items[idx].disabled {
			return idx, true
		}
	}
	return -1, false
}

// HandleKey processes Arrow/Home/End/PageUp/PageDown from currentIndex and, when
// handled, stops propagation and moves focus to the next enabled item.
func (r *RovingController) HandleKey(c *ui.Ctx, cur int, ev *ui.InputEvent) (int, bool) {
	if r == nil || ev == nil || len(r.items) == 0 {
		return cur, false
	}
	dir := r.arrowDelta(ev.Key)
	if dir != 0 {
		nxt, ok := r.Move(cur, dir)
		if ok {
			r.FocusItem(c, nxt)
			ev.StopPropagation()
			return nxt, true
		}
		// Keep focus contained rather than letting arrow keys leak unnecessarily
		// if there are enabled items in a looping group.
		return cur, false
	}
	switch ev.Key {
	case input.KeyHome:
		if nxt, ok := r.FirstEnabled(); ok {
			r.FocusItem(c, nxt)
			ev.StopPropagation()
			return nxt, true
		}
	case input.KeyEnd:
		if nxt, ok := r.LastEnabled(); ok {
			r.FocusItem(c, nxt)
			ev.StopPropagation()
			return nxt, true
		}
	case input.KeyPageUp, input.KeyPageDown:
		step := r.opts.PageStep
		if step <= 0 {
			step = 5
		}
		d := -1
		if ev.Key == input.KeyPageDown {
			d = 1
		}
		nxt := cur
		moved := false
		for range step {
			cand, ok := r.Move(nxt, d)
			if !ok || cand == nxt {
				break
			}
			nxt = cand
			moved = true
		}
		if moved {
			r.FocusItem(c, nxt)
			ev.StopPropagation()
			return nxt, true
		}
	}
	return cur, false
}

func (r *RovingController) arrowDelta(k input.Key) int {
	allowH := r.opts.Orientation == Horizontal || r.opts.Orientation == Both
	allowV := r.opts.Orientation == Vertical || r.opts.Orientation == Both
	switch k {
	case input.KeyLeft:
		if !allowH {
			return 0
		}
		if r.opts.RTL {
			return 1
		}
		return -1
	case input.KeyRight:
		if !allowH {
			return 0
		}
		if r.opts.RTL {
			return -1
		}
		return 1
	case input.KeyUp:
		if allowV {
			return -1
		}
	case input.KeyDown:
		if allowV {
			return 1
		}
	}
	return 0
}

func (r *RovingController) normalizeIndex(i int) int {
	if len(r.items) == 0 {
		return 0
	}
	if i >= 0 && i < len(r.items) && !r.items[i].disabled {
		return i
	}
	if first, ok := r.FirstEnabled(); ok {
		return first
	}
	if i < 0 {
		return 0
	}
	if i >= len(r.items) {
		return len(r.items) - 1
	}
	return i
}
