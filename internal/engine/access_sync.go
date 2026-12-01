package engine

import (
	"slices"

	"github.com/ekesti/etch/internal/platform"
)

// AccessSync incrementally synchronizes retained accessibility nodes with OS assistive
// technology via platform.DeltaAccessSurface (or UpdateAccessibility fallback).
// When Surface.AccessibilityOn() is false, Flush is a zero-cost no-op.
type AccessSync struct {
	desired      map[uint64]platform.AccessNode
	desiredOrder []uint64 // stable desired emission order
	orders       map[uint64][]uint64
	dirtyOrders  map[uint64]bool
	focus        uint64
	hasFocusSet  bool
	announces    []string
	alerts       []string

	committed     map[uint64]platform.AccessNode
	committedTree *platform.AccessTree
	dirty         bool
	needReset     bool
	wasActive     bool
}

// NewAccessSync constructs an empty incremental accessibility synchronizer.
func NewAccessSync() *AccessSync {
	return &AccessSync{
		desired:     make(map[uint64]platform.AccessNode, 32),
		orders:      make(map[uint64][]uint64, 8),
		dirtyOrders: make(map[uint64]bool, 8),
		committed:   make(map[uint64]platform.AccessNode, 32),
		needReset:   true,
	}
}

// Reset clears the desired accessibility state so subsequent Upserts build a fresh snapshot.
func (a *AccessSync) Reset() {
	if a == nil {
		return
	}
	clear(a.desired)
	a.desiredOrder = a.desiredOrder[:0]
	for k := range a.orders {
		delete(a.orders, k)
		a.dirtyOrders[k] = true
	}
	a.dirty = true
}

// Upsert inserts or updates node n cleanly in place.
func (a *AccessSync) Upsert(n platform.AccessNode) {
	if a == nil || n.ID == 0 {
		return
	}
	if _, ok := a.desired[n.ID]; !ok {
		a.desiredOrder = append(a.desiredOrder, n.ID)
	}
	a.desired[n.ID] = n
	a.dirty = true
}

// Remove deletes nodeID (and cascades to any descendants in desired) for incremental removal.
func (a *AccessSync) Remove(nodeID uint64) {
	if a == nil || nodeID == 0 {
		return
	}
	if _, ok := a.desired[nodeID]; !ok {
		return
	}
	delete(a.desired, nodeID)
	delete(a.orders, nodeID)
	a.dirtyOrders[nodeID] = true
	if a.focus == nodeID {
		a.focus = 0
		a.hasFocusSet = true
	}
	// Cascade deletion to descendants so desired stays consistent with AccessDelta.Apply.
	for changed := true; changed; {
		changed = false
		for id, n := range a.desired {
			if n.ParentID != 0 {
				if _, parentExists := a.desired[n.ParentID]; !parentExists {
					delete(a.desired, id)
					delete(a.orders, id)
					a.dirtyOrders[id] = true
					if a.focus == id {
						a.focus = 0
						a.hasFocusSet = true
					}
					changed = true
				}
			}
		}
	}
	a.dirty = true
}

// SetChildOrder sets explicit sibling order for parentID (0 for top-level).
func (a *AccessSync) SetChildOrder(parentID uint64, children []uint64) {
	if a == nil {
		return
	}
	prev, had := a.orders[parentID]
	if had && slices.Equal(prev, children) {
		return
	}
	if len(children) == 0 {
		if !had {
			return
		}
		a.orders[parentID] = prev[:0]
	} else {
		a.orders[parentID] = append(prev[:0], children...)
	}
	a.dirtyOrders[parentID] = true
	a.dirty = true
}

// SetFocus updates the focused accessibility node ID.
func (a *AccessSync) SetFocus(nodeID uint64) {
	if a == nil {
		return
	}
	if a.focus != nodeID {
		a.focus = nodeID
		a.hasFocusSet = true
		a.dirty = true
	}
}

// Announce queues a polite announcement for AT if enabled.
func (a *AccessSync) Announce(msg string) {
	if a == nil {
		return
	}
	if msg != "" {
		a.announces = append(a.announces, msg)
		a.dirty = true
	}
}

// Alert queues an assertive alert for AT if enabled.
func (a *AccessSync) Alert(msg string) {
	if a == nil {
		return
	}
	if msg != "" {
		a.alerts = append(a.alerts, msg)
		a.dirty = true
	}
}

// Flush diffs desired vs committed state and pushes an incremental AccessDelta (or
// full AccessTree fallback) ONLY when s.AccessibilityOn() is true. Returns true if emitted.
func (a *AccessSync) Flush(s *Surface) bool {
	if a == nil || s == nil {
		return false
	}
	if !s.AccessibilityOn() {
		a.wasActive = false
		return false
	}
	if !a.wasActive {
		a.wasActive = true
		a.needReset = true
		a.dirty = true
	}
	if !a.dirty {
		return false
	}
	if s.conn == nil || s.conn.Surface == nil {
		return false
	}
	a.dirty = false

	var delta platform.AccessDelta
	delta.Reset = a.needReset
	a.needReset = false

	// Removed nodes.
	if !delta.Reset {
		for id := range a.committed {
			if _, ok := a.desired[id]; !ok {
				delta.Removes = append(delta.Removes, id)
				delete(a.committed, id)
			}
		}
	} else {
		clear(a.committed)
	}

	// Compact desiredOrder in place and flush new/modified nodes.
	compacted := a.desiredOrder[:0]
	for _, id := range a.desiredOrder {
		cur, ok := a.desired[id]
		if !ok {
			continue
		}
		compacted = append(compacted, id)
		prev, had := a.committed[id]
		if !had || !accessNodeEqual(prev, cur) {
			delta.Upserts = append(delta.Upserts, cur)
			a.committed[id] = cur
		}
	}
	a.desiredOrder = compacted

	if delta.Reset {
		for parentID, children := range a.orders {
			if len(children) > 0 {
				delta.Orders = append(delta.Orders, platform.AccessChildOrder{
					ParentID: parentID,
					Children: slices.Clone(children),
				})
			}
		}
	} else {
		for parentID := range a.dirtyOrders {
			children := a.orders[parentID]
			delta.Orders = append(delta.Orders, platform.AccessChildOrder{
				ParentID: parentID,
				Children: slices.Clone(children),
			})
			if len(children) == 0 {
				delete(a.orders, parentID)
			}
		}
	}
	clear(a.dirtyOrders)

	if a.hasFocusSet || delta.Reset {
		delta.SetFocus = true
		delta.Focus = a.focus
		a.hasFocusSet = false
	}
	if len(a.announces) > 0 {
		delta.Announcements = append([]string(nil), a.announces...)
		a.announces = a.announces[:0]
	}
	if len(a.alerts) > 0 {
		delta.Alerts = append([]string(nil), a.alerts...)
		a.alerts = a.alerts[:0]
	}

	if len(delta.Upserts) == 0 && len(delta.Removes) == 0 && len(delta.Orders) == 0 &&
		!delta.SetFocus && len(delta.Announcements) == 0 && len(delta.Alerts) == 0 && !delta.Reset {
		return false
	}

	a.committedTree = delta.Apply(a.committedTree)
	if ds, ok := s.conn.Surface.(platform.DeltaAccessSurface); ok {
		ds.ApplyAccessibilityDelta(&delta)
	} else {
		s.conn.Surface.UpdateAccessibility(a.committedTree)
	}
	return true
}

func accessNodeEqual(a, b platform.AccessNode) bool {
	return a.ID == b.ID &&
		a.ParentID == b.ParentID &&
		a.Parent == b.Parent &&
		a.Bounds == b.Bounds &&
		a.Min == b.Min &&
		a.Max == b.Max &&
		a.Now == b.Now &&
		a.Step == b.Step &&
		a.Label == b.Label &&
		a.Value == b.Value &&
		a.Placeholder == b.Placeholder &&
		a.Description == b.Description &&
		a.TestID == b.TestID &&
		a.KeyShortcuts == b.KeyShortcuts &&
		a.RoleDescription == b.RoleDescription &&
		a.Role == b.Role &&
		a.States == b.States &&
		a.Current == b.Current &&
		a.AutoComplete == b.AutoComplete &&
		a.Actions == b.Actions &&
		a.HasPopup == b.HasPopup &&
		a.SelStart == b.SelStart &&
		a.SelEnd == b.SelEnd &&
		a.Level == b.Level &&
		a.PosInSet == b.PosInSet &&
		a.SetSize == b.SetSize &&
		slices.Equal(a.Controls, b.Controls) &&
		slices.Equal(a.DescribedBy, b.DescribedBy) &&
		slices.Equal(a.ErrorMessage, b.ErrorMessage)
}
