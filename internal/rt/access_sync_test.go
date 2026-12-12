package rt

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/driver"
	sysinput "github.com/ekesti/etch/internal/os/input"
)

type captureDeltaSurface struct {
	driver.Surface
	deltas []sysinput.AccessDelta
}

func (c *captureDeltaSurface) ApplyAccessibilityDelta(d *sysinput.AccessDelta) {
	cp := *d
	cp.Upserts = append([]sysinput.AccessNode(nil), d.Upserts...)
	cp.Removes = append([]uint64(nil), d.Removes...)
	cp.Announcements = append([]string(nil), d.Announcements...)
	cp.Alerts = append([]string(nil), d.Alerts...)
	c.deltas = append(c.deltas, cp)
}

func TestAccessSyncUnchangedNodesZeroAlloc(t *testing.T) {
	a := NewAccessSync()
	nodes := []sysinput.AccessNode{
		{
			ID:           1,
			Role:         sysinput.RoleButton,
			Label:        "Save",
			Bounds:       geom.RectF{X: 10, Y: 20, W: 80, H: 30},
			Controls:     []uint64{2, 3},
			DescribedBy:  []uint64{4},
			ErrorMessage: []uint64{5},
			TextRuns:     []sysinput.AccessTextRun{{Start: 0, End: 4, Family: "Inter", Size: 14}},
			LineBoxes:    []sysinput.AccessLineBox{{Line: 0, Count: 1, Bounds: geom.RectF{W: 30, H: 14}}},
		},
		{
			ID:       2,
			ParentID: 1,
			Role:     sysinput.RoleText,
			Label:    "Details",
			Bounds:   geom.RectF{X: 10, Y: 60, W: 120, H: 20},
		},
	}
	geos := []AccessGeo{
		{NodeID: 1, XFIdx: 0, Local: nodes[0].Bounds},
		{NodeID: 2, XFIdx: 0, Local: nodes[1].Bounds},
	}

	// Prime initial clone + map capacity.
	a.Sync(nodes, geos, 1)
	a.Sync(nodes, geos, 1)

	allocs := testing.AllocsPerRun(50, func() {
		a.Sync(nodes, geos, 1)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on unchanged AccessSync.Sync, got %.1f", allocs)
	}
}

func TestAccessSyncCloneIsolationNoticesAndFlush(t *testing.T) {
	a := NewAccessSync()
	controls := []uint64{10, 20}
	n1 := sysinput.AccessNode{
		ID:       1,
		Role:     sysinput.RoleButton,
		Label:    "Open",
		Bounds:   geom.RectF{X: 0, Y: 0, W: 50, H: 20},
		Controls: controls,
	}
	a.Upsert(n1)
	// Mutating caller slice after Upsert must not affect retained state.
	controls[0] = 999
	tree := a.SnapshotTree()
	if tree == nil || len(tree.Nodes) != 1 || tree.Nodes[0].Controls[0] != 10 {
		t.Fatalf("caller mutation leaked into AccessSync: %+v", tree)
	}

	// Notices survive Reset and flush cleanly to active DeltaAccessSurface.
	a.Announce("ready")
	a.Alert("check")
	a.Sync([]sysinput.AccessNode{{ID: 1, Role: sysinput.RoleButton, Label: "Open", Bounds: geom.RectF{W: 50, H: 20}, Controls: []uint64{10, 20}}}, nil, 1)

	capSurf := &captureDeltaSurface{}
	emitted, cnt := a.flush(true, capSurf)
	if !emitted || cnt != 1 || len(capSurf.deltas) != 1 {
		t.Fatalf("initial flush: emitted=%v cnt=%d deltas=%d", emitted, cnt, len(capSurf.deltas))
	}
	d := capSurf.deltas[0]
	if !d.Reset || len(d.Upserts) != 1 || !d.SetFocus || d.Focus != 1 || len(d.Announcements) != 1 || len(d.Alerts) != 1 {
		t.Fatalf("unexpected initial delta: %+v", d)
	}

	// Removing node 1 emits Removes in incremental delta.
	a.Sync(nil, nil, 0)
	emitted, cnt = a.flush(true, capSurf)
	if !emitted || cnt != 0 || len(capSurf.deltas) != 2 {
		t.Fatalf("remove flush: emitted=%v cnt=%d deltas=%d", emitted, cnt, len(capSurf.deltas))
	}
	if len(capSurf.deltas[1].Removes) != 1 || capSurf.deltas[1].Removes[0] != 1 {
		t.Fatalf("expected Remove [1], got %+v", capSurf.deltas[1].Removes)
	}

	// Inactive flush drains queued notices without emitting deltas.
	a.Announce("dropped")
	a.Alert("dropped-alert")
	if emitted, _ := a.flush(false, capSurf); emitted {
		t.Fatalf("inactive flush must not emit delta")
	}
	if ann, alt := a.TakeNotices(); len(ann) != 0 || len(alt) != 0 {
		t.Fatalf("inactive flush must drain notices, got (%v, %v)", ann, alt)
	}
}
