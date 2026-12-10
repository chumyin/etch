package rt

import (
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/driver"
	sysinput "github.com/ekesti/etch/sys/input"
)

// AccessSync incrementally synchronizes retained accessibility nodes with OS assistive
// technology via driver.DeltaAccessSurface (or UpdateAccessibility fallback).
// When active is false, flush is a zero-allocation no-op.
type AccessSync struct {
	desired      map[uint64]sysinput.AccessNode
	geos         map[uint64]AccessGeo
	childCounts  map[uint64]int
	desiredOrder []uint64
	orders       map[uint64][]uint64
	dirtyOrders  map[uint64]bool
	focus        uint64
	hasFocusSet  bool
	announces    []string
	alerts       []string

	upsertsBuf   []sysinput.AccessNode
	removesBuf   []uint64
	ordersBuf    []sysinput.AccessChildOrder
	announcesBuf []string
	alertsBuf    []string

	committed     map[uint64]sysinput.AccessNode
	committedTree *sysinput.AccessTree
	dirty         bool
	needReset     bool
	wasActive     bool
}

// NewAccessSync constructs an empty incremental accessibility synchronizer.
func NewAccessSync() *AccessSync {
	return &AccessSync{
		desired:     make(map[uint64]sysinput.AccessNode, 32),
		childCounts: make(map[uint64]int, 16),
		orders:      make(map[uint64][]uint64, 8),
		dirtyOrders: make(map[uint64]bool, 8),
		committed:   make(map[uint64]sysinput.AccessNode, 32),
		needReset:   true,
	}
}

// Reset clears the desired accessibility state so subsequent Upserts build a fresh snapshot.
func (a *AccessSync) Reset() {
	if a == nil {
		return
	}
	clear(a.desired)
	clear(a.geos)
	clear(a.childCounts)
	a.desiredOrder = a.desiredOrder[:0]
	for k := range a.orders {
		delete(a.orders, k)
		a.dirtyOrders[k] = true
	}
	a.dirty = true
	clear(a.announces)
	clear(a.alerts)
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

// UpdateBounds refreshes live bounds on desired accessibility nodes without allocating when unchanged.
func (a *AccessSync) UpdateBounds(fn func(id uint64) (geom.RectF, bool)) {
	if a == nil || fn == nil || len(a.desired) == 0 {
		return
	}
	for id, n := range a.desired {
		if r, ok := fn(id); ok && r != n.Bounds {
			n.Bounds = r
			a.desired[id] = n
			a.dirty = true
		}
	}
}

// UpsertGeo records layout-local bounds and transform index for live L1 accessibility bounds updates.
func (a *AccessSync) UpsertGeo(g AccessGeo) {
	if a == nil || g.NodeID == 0 {
		return
	}
	if a.geos == nil {
		a.geos = make(map[uint64]AccessGeo, 32)
	}
	a.geos[g.NodeID] = g
}

// LookupGeo returns the layout-local bounds and transform slot for nodeID if known.
func (a *AccessSync) LookupGeo(id uint64) (AccessGeo, bool) {
	if a == nil || len(a.geos) == 0 {
		return AccessGeo{}, false
	}
	g, ok := a.geos[id]
	return g, ok
}

// ForEachGeo iterates over recorded accessibility node geometries without allocations.
func (a *AccessSync) ForEachGeo(fn func(id uint64, g AccessGeo)) {
	if a == nil || len(a.geos) == 0 || fn == nil {
		return
	}
	for id, g := range a.geos {
		fn(id, g)
	}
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

func (a *AccessSync) deleteNodeOnly(id, parentID uint64) {
	delete(a.desired, id)
	delete(a.geos, id)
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

// Remove deletes nodeID (and cascades to any descendants in desired).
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
	for changed := hadChildren; changed; {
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
	if a == nil || a.focus == nodeID {
		return
	}
	a.focus = nodeID
	a.hasFocusSet = true
	a.dirty = true
}

// Announce queues a polite announcement for AT if enabled.
func (a *AccessSync) Announce(msg string) {
	if a != nil && msg != "" {
		a.announces = append(a.announces, msg)
		a.dirty = true
	}
}

// Alert queues an assertive alert for AT if enabled.
func (a *AccessSync) Alert(msg string) {
	if a != nil && msg != "" {
		a.alerts = append(a.alerts, msg)
		a.dirty = true
	}
}

// flush diffs desired vs committed state and pushes an incremental AccessDelta (or
// full AccessTree fallback) ONLY when active is true.
func (a *AccessSync) flush(active bool, input driver.SurfaceInput) (emitted bool, nodeCount int) {
	if a == nil {
		return false, 0
	}
	if !active {
		a.wasActive = false
		clear(a.announces)
		clear(a.alerts)
		a.announces = a.announces[:0]
		a.alerts = a.alerts[:0]
		return false, 0
	}
	if !a.wasActive {
		a.wasActive = true
		a.needReset = true
		a.dirty = true
	}
	if !a.dirty || input == nil {
		return false, len(a.committed)
	}
	a.dirty = false

	a.upsertsBuf = a.upsertsBuf[:0]
	a.removesBuf = a.removesBuf[:0]
	a.ordersBuf = a.ordersBuf[:0]
	a.announcesBuf = a.announcesBuf[:0]
	a.alertsBuf = a.alertsBuf[:0]

	delta := sysinput.AccessDelta{
		Reset:   a.needReset,
		Upserts: a.upsertsBuf,
		Removes: a.removesBuf,
		Orders:  a.ordersBuf,
	}
	a.needReset = false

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
				delta.Orders = append(delta.Orders, sysinput.AccessChildOrder{
					ParentID: parentID,
					Children: slices.Clone(children),
				})
			}
		}
	} else {
		for parentID := range a.dirtyOrders {
			children := a.orders[parentID]
			delta.Orders = append(delta.Orders, sysinput.AccessChildOrder{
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

	a.upsertsBuf, a.removesBuf, a.ordersBuf = delta.Upserts, delta.Removes, delta.Orders
	if len(delta.Upserts) == 0 && len(delta.Removes) == 0 && len(delta.Orders) == 0 &&
		!delta.SetFocus && len(delta.Announcements) == 0 && len(delta.Alerts) == 0 && !delta.Reset {
		return false, len(a.committed)
	}

	if ds, ok := input.(driver.DeltaAccessSurface); ok {
		ds.ApplyAccessibilityDelta(&delta)
	} else {
		a.committedTree = delta.Apply(a.committedTree)
		input.UpdateAccessibility(a.committedTree)
	}
	return true, len(a.committed)
}

// SnapshotTree returns a point-in-time AccessTree copy from desired accessibility nodes.
func (a *AccessSync) SnapshotTree() *sysinput.AccessTree {
	if a == nil {
		return nil
	}
	if len(a.desired) == 0 {
		return &sysinput.AccessTree{Focus: a.focus}
	}
	t := &sysinput.AccessTree{Focus: a.focus, Nodes: make([]sysinput.AccessNode, 0, len(a.desiredOrder))}
	for _, id := range a.desiredOrder {
		if n, ok := a.desired[id]; ok {
			t.Nodes = append(t.Nodes, cloneAccessNode(n))
		}
	}
	return t
}
