//go:build darwin && !ios

package darwin

import (
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ekesti/etch/internal/platform"
)

var (
	accessClassTestOnce sync.Once
	accessNoteTestOnce  sync.Once
	accessNoteTestCall  uintptr
	accessNoteTestHook  func(id)
)

// A native accessibility notification can synchronously call back into Etch.
// Keep one callback for its ABI, rather than leaking one per test or element.
func observeAccessNotes(t *testing.T, hook func(id)) {
	t.Helper()
	loadAccess()
	accessNoteTestOnce.Do(func() {
		accessNoteTestCall = purego.NewCallback(func(obj, _ uintptr) {
			if accessNoteTestHook != nil {
				accessNoteTestHook(id(obj))
			}
		})
	})
	previous := postAccessNote
	postAccessNote, accessNoteTestHook = accessNoteTestCall, hook
	t.Cleanup(func() { postAccessNote, accessNoteTestHook = previous, nil })
}

func accessFixture(t testing.TB) *surface {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	load()
	accessClassTestOnce.Do(registerAccessClass)
	b := &Backend{byAccess: map[id]*accessElement{}}
	s := &surface{w: &window{b: b}}
	withPool(func() { s.view = send(send(class("NSView"), "alloc"), "init") })
	previous := theBackend
	theBackend = b
	t.Cleanup(func() {
		withPool(func() {
			s.w.closed = true
			s.destroyAccess()
			release(s.view)
		})
		theBackend = previous
	})
	return s
}

func accessPair(child uint64) *platform.AccessTree {
	return &platform.AccessTree{Nodes: []platform.AccessNode{
		{ID: 1, Parent: -1, Role: platform.RoleGroup},
		{ID: child, Parent: 0, Role: platform.RoleButton, Label: "Button"},
	}}
}

func TestAccessibilityNotificationQueuesLatestTree(t *testing.T) {
	s := accessFixture(t)
	s.UpdateAccessibility(accessPair(2))
	removed, root := s.elements[2].obj, s.elements[1].obj
	called := false
	latest := accessPair(5)
	latest.Nodes[0].Controls = []uint64{5}
	observeAccessNotes(t, func(obj id) {
		if obj == removed && !called {
			called = true
			s.UpdateAccessibility(accessPair(4))
			s.UpdateAccessibility(latest)
		}
	})
	// Removing node 2 posts AXUIElementDestroyed. A nested update used to
	// remove node 3 from the outer transaction and panic at el.linked.
	s.UpdateAccessibility(accessPair(3))
	if !called || len(s.elements) != 2 || s.elements[5] == nil || s.elements[3] != nil || s.elements[4] != nil {
		t.Fatal("nested updates did not settle on the latest complete tree")
	}
	if len(s.access.Nodes) != 2 || s.access.Nodes[1].ID != 5 || s.updating {
		t.Fatal("the published accessibility tree does not match its native elements")
	}
	if links := s.elements[1].linked; s.elements[1].obj != root || len(links) != 1 || links[0] != s.elements[5].obj || len(s.w.b.byAccess) != 2 {
		t.Fatal("the latest tree lost its control links or leaked retired native elements")
	}
}

func TestAccessibilityNotificationCanDestroySurface(t *testing.T) {
	s := accessFixture(t)
	s.UpdateAccessibility(accessPair(2))
	removed := s.elements[2].obj
	called := false
	observeAccessNotes(t, func(obj id) {
		if obj == removed && !called {
			called = true
			s.UpdateAccessibility(accessPair(4))
			s.w.closed = true
			s.destroyAccess()
		}
	})
	s.UpdateAccessibility(accessPair(3))
	if !called || len(s.elements) != 0 || len(s.w.b.byAccess) != 0 || s.topLevel != 0 || len(s.access.Nodes) != 0 || s.updating {
		t.Fatal("surface destruction left accessibility objects or resumed a stale update")
	}
	// A late frame cannot resurrect a destroyed surface's native elements.
	s.UpdateAccessibility(accessPair(4))
	if len(s.elements) != 0 {
		t.Fatal("late update resurrected destroyed accessibility elements")
	}
}

func TestAccessibilityDestroyNotificationIsReentrant(t *testing.T) {
	s := accessFixture(t)
	s.UpdateAccessibility(accessPair(2))
	calls := 0
	observeAccessNotes(t, func(obj id) {
		calls++
		s.destroyAccess()
		s.UpdateAccessibility(accessPair(3))
	})
	s.destroyAccess()
	if calls != 2 || len(s.elements) != 0 || len(s.w.b.byAccess) != 0 || s.topLevel != 0 || len(s.access.Nodes) != 0 {
		t.Fatal("recursive destruction released an element twice or allowed it to be recreated")
	}
}

type accessEventHandler struct {
	platform.WindowHandler
	events []platform.SurfaceEventKind
}

func (h *accessEventHandler) SurfaceEvent(ev platform.SurfaceEvent) platform.EventOutcome {
	h.events = append(h.events, ev.Kind)
	return platform.OutcomeIgnored
}

func TestAccessibilityLeaseRetiresAndReactivates(t *testing.T) {
	s := accessFixture(t)
	h := &accessEventHandler{}
	s.w.h = h
	now := time.Unix(1_700_000_000, 0)
	s.accessNow = func() time.Time { return now }
	s.accessVoiceOver = func() bool { return false }

	s.accessRequested()
	s.UpdateAccessibility(accessPair(2))
	if !s.accessOn || len(s.elements) != 2 || !slices.Equal(h.events, []platform.SurfaceEventKind{platform.AccessibilityOn}) {
		t.Fatalf("unexpected initial AX state: on=%v elems=%d events=%v", s.accessOn, len(s.elements), h.events)
	}

	// Reading an element refreshes the lease before accessLeaseTTL expires.
	now = now.Add(accessLeaseTTL - time.Second)
	if el := s.w.b.accessElementOf(s.elements[2].obj); el == nil {
		t.Fatal("expected element to resolve while lease is active")
	}
	now = now.Add(accessLeaseTTL - time.Second)
	if s.maybeRetireAccess() || !s.accessOn {
		t.Fatal("accessibility retired while within refreshed query lease")
	}

	// Once quiet past accessLeaseTTL, the bridge tears down and emits AccessibilityOff.
	now = now.Add(time.Second)
	if !s.maybeRetireAccess() || s.accessOn || s.accessDead {
		t.Fatalf("expected accessibility lease retirement without permanent death: on=%v dead=%v", s.accessOn, s.accessDead)
	}
	if len(s.elements) != 0 || len(s.w.b.byAccess) != 0 || s.topLevel != 0 {
		t.Fatalf("retired lease left native elements or topLevel alive: elems=%d byAccess=%d top=%v", len(s.elements), len(s.w.b.byAccess), s.topLevel)
	}

	// A subsequent AT query cleanly reactivates accessibility.
	s.accessRequested()
	s.UpdateAccessibility(accessPair(3))
	want := []platform.SurfaceEventKind{platform.AccessibilityOn, platform.AccessibilityOff, platform.AccessibilityOn}
	if !slices.Equal(h.events, want) || !s.accessOn || s.elements[3] == nil {
		t.Fatalf("reactivation mismatch: events=%v want=%v on=%v", h.events, want, s.accessOn)
	}
}

func TestAccessibilityVoiceOverKeepsBridgeActive(t *testing.T) {
	s := accessFixture(t)
	h := &accessEventHandler{}
	s.w.h = h
	now := time.Unix(1_700_000_000, 0)
	s.accessNow = func() time.Time { return now }
	s.accessVoiceOver = func() bool { return true }

	s.accessRequested()
	s.UpdateAccessibility(accessPair(2))
	now = now.Add(10 * accessLeaseTTL)
	if s.maybeRetireAccess() || !s.accessOn || len(s.elements) != 2 {
		t.Fatalf("VoiceOver active should prevent lease retirement: on=%v elems=%d events=%v", s.accessOn, len(s.elements), h.events)
	}
}

func TestAccessibilityTopLevelUnchangedReusesArray(t *testing.T) {
	s := accessFixture(t)
	s.UpdateAccessibility(accessPair(2))
	firstTop := s.topLevel
	if firstTop == 0 {
		t.Fatal("expected topLevel array after initial update")
	}
	tree2 := accessPair(2)
	tree2.Nodes[1].Label = "Updated"
	s.UpdateAccessibility(tree2)
	if s.topLevel != firstTop {
		t.Fatalf("topLevel array recreated when top-level IDs did not change: %v -> %v", firstTop, s.topLevel)
	}
}

func TestAccessibilityDeltaNativePatch(t *testing.T) {
	s := accessFixture(t)
	var d platform.DeltaAccessSurface = s
	d.ApplyAccessibilityDelta(&platform.AccessDelta{
		Upserts: []platform.AccessNode{
			{ID: 1, ParentID: 0, Role: platform.RoleGroup, Label: "Root"},
			{ID: 2, ParentID: 1, Role: platform.RoleButton, Label: "Save", TestID: "btn-save"},
		},
	})
	if el := s.elements[2]; el == nil || el.node.TestID != "btn-save" {
		t.Fatalf("unexpected node 2 after initial delta: %+v", el)
	}
	obj2 := s.elements[2].obj
	d.ApplyAccessibilityDelta(&platform.AccessDelta{
		Upserts: []platform.AccessNode{
			{ID: 2, ParentID: 1, Role: platform.RoleButton, Label: "Saved", TestID: "btn-save"},
		},
		SetFocus: true,
		Focus:    2,
	})
	if s.elements[2] == nil || s.elements[2].obj != obj2 || s.elements[2].node.Label != "Saved" || s.access.Focus != 2 {
		t.Fatalf("incremental delta did not reuse element or update label/focus")
	}
}

func TestAccessibilityDeltaInPlaceFastPath(t *testing.T) {
	s := accessFixture(t)
	var d platform.DeltaAccessSurface = s

	const count = 2000
	initNodes := make([]platform.AccessNode, count)
	initNodes[0] = platform.AccessNode{ID: 1, Parent: -1, Role: platform.RoleGroup, Label: "Root"}
	for i := 1; i < count; i++ {
		initNodes[i] = platform.AccessNode{
			ID:       uint64(i + 1),
			ParentID: 1,
			Role:     platform.RoleTextField,
			Label:    "Item",
			Value:    "v0",
			Bounds:   platform.RectF{X: 8, Y: float64(i * 24), W: 200, H: 20},
		}
	}
	d.ApplyAccessibilityDelta(&platform.AccessDelta{Upserts: initNodes})
	if len(s.access.Nodes) != count || s.elements[1000] == nil {
		t.Fatalf("unexpected initial tree size=%d el1000=%v", len(s.access.Nodes), s.elements[1000])
	}

	slicePtr := &s.access.Nodes[0]
	el1000 := s.elements[1000]
	obj1000 := el1000.obj
	idx1000 := el1000.treeIdx

	var noteCount int
	var reentered bool
	observeAccessNotes(t, func(obj id) {
		if obj == obj1000 {
			noteCount++
		}
	})

	// Single-leaf non-structural update must patch in place without cloning s.access.Nodes.
	d.ApplyAccessibilityDelta(&platform.AccessDelta{
		Upserts: []platform.AccessNode{
			{
				ID:       1000,
				ParentID: 1,
				Role:     platform.RoleTextField,
				Label:    "ItemUpdated",
				Value:    "v1",
				Bounds:   platform.RectF{X: 8, Y: 999 * 24, W: 240, H: 22},
			},
		},
		SetFocus: true,
		Focus:    1000,
	})
	if &s.access.Nodes[0] != slicePtr {
		t.Fatal("in-place fast path reallocated s.access.Nodes slice")
	}
	if s.elements[1000] != el1000 || el1000.obj != obj1000 {
		t.Fatal("in-place fast path did not reuse native element")
	}
	if el1000.node.Value != "v1" || s.access.Nodes[idx1000].Value != "v1" || s.access.Nodes[idx1000].Label != "ItemUpdated" || s.access.Focus != 1000 {
		t.Fatalf("in-place fast path left stale state: node=%+v treeNode=%+v focus=%d", el1000.node, s.access.Nodes[idx1000], s.access.Focus)
	}
	if noteCount < 2 {
		t.Fatalf("expected AXValueChanged + AXFocusedUIElementChanged notifications, got %d", noteCount)
	}

	// Reentrant delta inside a notification must queue to accessPending and settle cleanly.
	observeAccessNotes(t, func(obj id) {
		if obj == obj1000 && !reentered {
			reentered = true
			d.ApplyAccessibilityDelta(&platform.AccessDelta{
				Upserts: []platform.AccessNode{
					{ID: 2001, ParentID: 1, Role: platform.RoleButton, Label: "Nested"},
				},
			})
		}
	})
	d.ApplyAccessibilityDelta(&platform.AccessDelta{
		Upserts: []platform.AccessNode{
			{ID: 1000, ParentID: 1, Role: platform.RoleTextField, Label: "ItemUpdated", Value: "v2"},
		},
	})
	if !reentered || s.updating || len(s.access.Nodes) != count+1 || s.elements[2001] == nil || s.elements[2001].node.Label != "Nested" {
		t.Fatalf("reentrant delta during in-place patch did not settle: reentered=%v updating=%v len=%d el2001=%v",
			reentered, s.updating, len(s.access.Nodes), s.elements[2001])
	}

	// Structural removal/role change must fall back cleanly to UpdateAccessibility.
	d.ApplyAccessibilityDelta(&platform.AccessDelta{
		Removes: []uint64{2001},
		Upserts: []platform.AccessNode{
			{ID: 1000, ParentID: 1, Role: platform.RoleButton, Label: "ChangedRole"},
		},
	})
	if len(s.access.Nodes) != count || s.elements[2001] != nil || s.elements[1000].node.Role != platform.RoleButton {
		t.Fatalf("structural fallback failed: len=%d el2001=%v role=%v", len(s.access.Nodes), s.elements[2001], s.elements[1000].node.Role)
	}

	// Verify O(1) allocations on a 2,000-node tree for repeated single-node patch.
	observeAccessNotes(t, nil)
	patchDelta := platform.AccessDelta{
		Upserts: []platform.AccessNode{
			{ID: 500, ParentID: 1, Role: platform.RoleTextField, Label: "Item", Value: "steady", Bounds: platform.RectF{X: 8, Y: 499 * 24, W: 200, H: 20}},
		},
	}
	d.ApplyAccessibilityDelta(&patchDelta)
	allocs := testing.AllocsPerRun(50, func() {
		patchDelta.Upserts[0].Bounds.W = 201
		d.ApplyAccessibilityDelta(&patchDelta)
		patchDelta.Upserts[0].Bounds.W = 200
		d.ApplyAccessibilityDelta(&patchDelta)
	})
	if allocs >= 20 {
		t.Fatalf("expected O(1) allocs (<20) for single-node delta patch on %d nodes, got %.1f", count, allocs)
	}
}
