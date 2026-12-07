package engine

import (
	"github.com/ekesti/etch/internal/os/driver"
	sysinput "github.com/ekesti/etch/sys/input"
	"slices"
)

// AccessSync incrementally synchronizes retained accessibility nodes with OS assistive
// technology via platform.DeltaAccessSurface (or UpdateAccessibility fallback).
// When Surface.AccessibilityOn() is false, Flush is a zero-cost no-op.
type AccessSync struct {
	desired      map[uint64]driver.AccessNode
	childCounts  map[uint64]int
	desiredOrder []uint64 // stable desired emission order
	orders       map[uint64][]uint64
	dirtyOrders  map[uint64]bool
	focus        uint64
	hasFocusSet  bool
	announces    []string
	alerts       []string

	upsertsBuf   []driver.AccessNode
	removesBuf   []uint64
	ordersBuf    []driver.AccessChildOrder
	announcesBuf []string
	alertsBuf    []string

	committed     map[uint64]driver.AccessNode
	committedTree *driver.AccessTree
	dirty         bool
	needReset     bool
	wasActive     bool
}

// NewAccessSync constructs an empty incremental accessibility synchronizer.
func NewAccessSync() *AccessSync {
	return &AccessSync{
		desired:     make(map[uint64]driver.AccessNode, 32),
		childCounts: make(map[uint64]int, 16),
		orders:      make(map[uint64][]uint64, 8),
		dirtyOrders: make(map[uint64]bool, 8),
		committed:   make(map[uint64]driver.AccessNode, 32),
		needReset:   true,
	}
}

// Reset clears the desired accessibility state so subsequent Upserts build a fresh snapshot.
func (a *AccessSync) Reset() {
	if a == nil {
		return
	}
	clear(a.desired)
	clear(a.childCounts)
	a.desiredOrder = a.desiredOrder[:0]
	for k := range a.orders {
		delete(a.orders, k)
		a.dirtyOrders[k] = true
	}
	a.dirty = true
	a.announces = a.announces[:0]
	a.alerts = a.alerts[:0]
}

func cloneAccessNode(n driver.AccessNode) driver.AccessNode {
	n.Controls = slices.Clone(n.Controls)
	n.DescribedBy = slices.Clone(n.DescribedBy)
	n.ErrorMessage = slices.Clone(n.ErrorMessage)
	n.TextRuns = slices.Clone(n.TextRuns)
	n.LineBoxes = slices.Clone(n.LineBoxes)
	return n
}

// Upsert inserts or updates node n cleanly in place.
func (a *AccessSync) Upsert(n sysinput.AccessNode) {
	if a == nil || n.ID == 0 {
		return
	}
	if prev, ok := a.desired[n.ID]; !ok {
		a.desiredOrder = append(a.desiredOrder, n.ID)
		if n.ParentID != 0 {
			a.childCounts[n.ParentID]++
		}
		n = cloneAccessNode(n)
	} else {
		if prev.Equal(n) {
			return
		}
		if prev.ParentID != n.ParentID {
			if prev.ParentID != 0 {
				if c := a.childCounts[prev.ParentID] - 1; c > 0 {
					a.childCounts[prev.ParentID] = c
				} else {
					delete(a.childCounts, prev.ParentID)
				}
			}
			if n.ParentID != 0 {
				a.childCounts[n.ParentID]++
			}
		}
		n = cloneAccessNode(n)
	}
	a.desired[n.ID] = n
	a.dirty = true
}

func (a *AccessSync) deleteNodeOnly(id uint64, parentID uint64) {
	delete(a.desired, id)
	delete(a.orders, id)
	a.dirtyOrders[id] = true
	if parentID != 0 {
		if c := a.childCounts[parentID] - 1; c > 0 {
			a.childCounts[parentID] = c
		} else {
			delete(a.childCounts, parentID)
		}
	}
	if a.focus == id {
		a.focus = 0
		a.hasFocusSet = true
	}
}

// Remove deletes nodeID (and cascades to any descendants in desired) for incremental removal.
func (a *AccessSync) Remove(nodeID uint64) {
	if a == nil || nodeID == 0 {
		return
	}
	n, ok := a.desired[nodeID]
	if !ok {
		return
	}
	hadChildren := a.childCounts[nodeID] > 0
	delete(a.childCounts, nodeID)
	a.deleteNodeOnly(nodeID, n.ParentID)
	if hadChildren {
		// Cascade deletion only when removed nodes actually had children in desired.
		for changed := true; changed; {
			changed = false
			for id, cur := range a.desired {
				if cur.ParentID != 0 {
					if _, parentExists := a.desired[cur.ParentID]; !parentExists {
						if a.childCounts[id] > 0 {
							changed = true
						}
						delete(a.childCounts, id)
						a.deleteNodeOnly(id, 0)
					}
				}
			}
		}
	}
	if len(a.desiredOrder) > len(a.desired)*2+16 {
		compacted := a.desiredOrder[:0]
		for _, id := range a.desiredOrder {
			if _, ok := a.desired[id]; ok {
				compacted = append(compacted, id)
			}
		}
		a.desiredOrder = compacted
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
		a.announces = a.announces[:0]
		a.alerts = a.alerts[:0]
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
	input := s.input()
	if input == nil {
		return false
	}
	a.dirty = false

	a.upsertsBuf = a.upsertsBuf[:0]
	a.removesBuf = a.removesBuf[:0]
	a.ordersBuf = a.ordersBuf[:0]
	a.announcesBuf = a.announcesBuf[:0]
	a.alertsBuf = a.alertsBuf[:0]

	delta := driver.AccessDelta{
		Reset:   a.needReset,
		Upserts: a.upsertsBuf,
		Removes: a.removesBuf,
		Orders:  a.ordersBuf,
	}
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
		if !had || !prev.Equal(cur) {
			delta.Upserts = append(delta.Upserts, cur)
			a.committed[id] = cur
		}
	}
	a.desiredOrder = compacted

	if delta.Reset {
		for parentID, children := range a.orders {
			if len(children) > 0 {
				delta.Orders = append(delta.Orders, driver.AccessChildOrder{
					ParentID: parentID,
					Children: slices.Clone(children),
				})
			}
		}
	} else {
		for parentID := range a.dirtyOrders {
			children := a.orders[parentID]
			delta.Orders = append(delta.Orders, driver.AccessChildOrder{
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
		a.announcesBuf = append(a.announcesBuf, a.announces...)
		delta.Announcements = a.announcesBuf
		clear(a.announces)
		a.announces = a.announces[:0]
	}
	if len(a.alerts) > 0 {
		a.alertsBuf = append(a.alertsBuf, a.alerts...)
		delta.Alerts = a.alertsBuf
		clear(a.alerts)
		a.alerts = a.alerts[:0]
	}

	// Save backing capacities cleanly for next Flush.
	a.upsertsBuf = delta.Upserts
	a.removesBuf = delta.Removes
	a.ordersBuf = delta.Orders

	if len(delta.Upserts) == 0 && len(delta.Removes) == 0 && len(delta.Orders) == 0 &&
		!delta.SetFocus && len(delta.Announcements) == 0 && len(delta.Alerts) == 0 && !delta.Reset {
		return false
	}

	if ds, ok := input.(driver.DeltaAccessSurface); ok {
		ds.ApplyAccessibilityDelta(&delta)
	} else {
		a.committedTree = delta.Apply(a.committedTree)
		input.UpdateAccessibility(a.committedTree)
	}
	why := s.consumeAccessReason()
	syncReason := "delta"
	switch {
	case delta.Reset && why != "":
		syncReason = "reset:" + why
	case delta.Reset:
		syncReason = "reset"
	case why != "":
		syncReason = why
	}
	s.NoteAccessSync(len(a.committed), syncReason)
	return true
}
