package rt

import (
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/driver"
	sysinput "github.com/ekesti/etch/internal/os/input"
)

// AccessSync incrementally synchronizes retained accessibility nodes with OS assistive
// technology via driver.DeltaAccessSurface (or UpdateAccessibility fallback).
// When active is false, flush is a zero-allocation no-op.
type AccessSync struct {
	desiredNodes []sysinput.AccessNode
	desiredIdx   map[uint64]int
	prevNodes    []sysinput.AccessNode
	prevIdx      map[uint64]int
	geos         map[uint64]AccessGeo
	focus        uint64
	hasFocusSet  bool
	announces    []string
	alerts       []string

	upsertsBuf   []sysinput.AccessNode
	removesBuf   []uint64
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
		desiredNodes: make([]sysinput.AccessNode, 0, 32),
		desiredIdx:   make(map[uint64]int, 32),
		prevNodes:    make([]sysinput.AccessNode, 0, 32),
		prevIdx:      make(map[uint64]int, 32),
		committed:    make(map[uint64]sysinput.AccessNode, 32),
		needReset:    true,
	}
}

// Reset clears the desired accessibility state so subsequent Upserts build a fresh snapshot
// while retaining previous cloned nodes for zero-allocation reuse of unchanged entries.
func (a *AccessSync) Reset() {
	if a == nil {
		return
	}
	if a.prevIdx == nil {
		a.prevIdx = make(map[uint64]int, len(a.desiredIdx))
	}
	a.prevNodes, a.desiredNodes = a.desiredNodes, a.prevNodes
	clear(a.desiredNodes)
	a.desiredNodes = a.desiredNodes[:0]
	a.prevIdx, a.desiredIdx = a.desiredIdx, a.prevIdx
	clear(a.desiredIdx)
	clear(a.geos)
	a.dirty = true
}

func cloneAccessNode(n driver.AccessNode) driver.AccessNode {
	n.Controls = slices.Clone(n.Controls)
	n.DescribedBy = slices.Clone(n.DescribedBy)
	n.ErrorMessage = slices.Clone(n.ErrorMessage)
	n.TextRuns = slices.Clone(n.TextRuns)
	n.LineBoxes = slices.Clone(n.LineBoxes)
	return n
}

// Sync replaces desired accessibility nodes, geos, and focus in one pass without
// re-cloning unchanged nodes.
func (a *AccessSync) Sync(nodes []sysinput.AccessNode, geos []AccessGeo, focus uint64) {
	if a == nil {
		return
	}
	a.Reset()
	for _, n := range nodes {
		a.Upsert(n)
	}
	for _, g := range geos {
		a.UpsertGeo(g)
	}
	if focus != 0 || len(nodes) > 0 {
		a.SetFocus(focus)
	}
}

// UpdateBounds refreshes live bounds on desired accessibility nodes without allocating when unchanged.
func (a *AccessSync) UpdateBounds(fn func(id uint64) (geom.RectF, bool)) {
	if a == nil || fn == nil || len(a.desiredNodes) == 0 {
		return
	}
	for i := range a.desiredNodes {
		n := &a.desiredNodes[i]
		if r, ok := fn(n.ID); ok && r != n.Bounds {
			n.Bounds = r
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

// Upsert inserts or updates node n cleanly in place, skipping slice clones when unchanged.
func (a *AccessSync) Upsert(n sysinput.AccessNode) {
	if a == nil || n.ID == 0 {
		return
	}
	if a.desiredIdx == nil {
		a.desiredIdx = make(map[uint64]int, 32)
	}
	if idx, ok := a.desiredIdx[n.ID]; ok {
		if a.desiredNodes[idx].Equal(n) {
			return
		}
		a.desiredNodes[idx] = cloneAccessNode(n)
		a.dirty = true
		return
	}
	var stored sysinput.AccessNode
	if pi, ok := a.prevIdx[n.ID]; ok && a.prevNodes[pi].Equal(n) {
		stored = a.prevNodes[pi]
	} else if prev, ok := a.committed[n.ID]; ok && prev.Equal(n) {
		stored = prev
	} else {
		stored = cloneAccessNode(n)
	}
	a.desiredIdx[n.ID] = len(a.desiredNodes)
	a.desiredNodes = append(a.desiredNodes, stored)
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

// TakeNotices drains and returns pending accessibility announcements and alerts.
func (a *AccessSync) TakeNotices() (announces, alerts []string) {
	if a == nil {
		return nil, nil
	}
	if len(a.announces) > 0 {
		announces = append([]string(nil), a.announces...)
		clear(a.announces)
		a.announces = a.announces[:0]
	}
	if len(a.alerts) > 0 {
		alerts = append([]string(nil), a.alerts...)
		clear(a.alerts)
		a.alerts = a.alerts[:0]
	}
	return announces, alerts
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
	a.announcesBuf = a.announcesBuf[:0]
	a.alertsBuf = a.alertsBuf[:0]

	delta := sysinput.AccessDelta{
		Reset:   a.needReset,
		Upserts: a.upsertsBuf,
		Removes: a.removesBuf,
	}
	a.needReset = false

	if !delta.Reset {
		for id := range a.committed {
			if _, ok := a.desiredIdx[id]; !ok {
				delta.Removes = append(delta.Removes, id)
				delete(a.committed, id)
			}
		}
	} else {
		clear(a.committed)
	}

	for i := range a.desiredNodes {
		cur := a.desiredNodes[i]
		prev, had := a.committed[cur.ID]
		if !had || !prev.Equal(cur) {
			delta.Upserts = append(delta.Upserts, cur)
			a.committed[cur.ID] = cur
		}
	}
	clear(a.prevNodes)
	a.prevNodes = a.prevNodes[:0]
	clear(a.prevIdx)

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

	a.upsertsBuf, a.removesBuf = delta.Upserts, delta.Removes
	if len(delta.Upserts) == 0 && len(delta.Removes) == 0 &&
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
	if len(a.desiredNodes) == 0 {
		return &sysinput.AccessTree{Focus: a.focus}
	}
	t := &sysinput.AccessTree{Focus: a.focus, Nodes: make([]sysinput.AccessNode, 0, len(a.desiredNodes))}
	for i := range a.desiredNodes {
		t.Nodes = append(t.Nodes, cloneAccessNode(a.desiredNodes[i]))
	}
	return t
}
