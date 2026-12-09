package ui

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
)

type lazyTestRow struct {
	id   int
	name string
	val  string
}

func TestForLazyOffscreenRealizationScrollFilterSortAndAccess(t *testing.T) {
	allRows := make([]lazyTestRow, 3000)
	for i := range allRows {
		allRows[i] = lazyTestRow{
			id:   i + 1,
			name: fmt.Sprintf("Row %04d", i+1),
			val:  fmt.Sprintf("$%d.%02d", 100+i, i%100),
		}
	}

	makeApp := func(rowsSt *State[[]lazyTestRow], sc *ScrollState) func(*Ctx) {
		return func(c *Ctx) {
			Col(c).Size(Fill, Fill).Bg(Hex(0xF8FAFC)).
				Clip(ClipRect).Scroll(ScrollOpts{State: sc, Axes: ScrollVertical}).
				Body(func() {
					Col(c).Size(Fill, Hug).Body(func() {
						For(c, rowsSt.Get(c), func(r lazyTestRow) int { return r.id }, func(rc *Ctx, r lazyTestRow) {
							Row(rc).Size(Fill, Px(52)).Align(AlignStart, AlignCenter).PadXY(16, 0).Gap(12).Bg(Hex(0xFFFFFF)).
								Access(Access{Role: input.RoleListItem, Label: r.name}).Body(func() {
								Box(rc).Size(Px(24), Px(24)).Radius(12).Bg(Hex(0x4F46E5))
								Box(rc).Size(Px(180), Hug).Body(func() {
									Text(rc, r.name, text.Style{Size: 13}).Fg(Hex(0x0F172A)).NoWrap()
								})
								Box(rc).Size(Flex(1), Hug).Body(func() {
									Text(rc, r.val, text.Style{Size: 13, Weight: 600}).Fg(Hex(0x334155)).NoWrap()
								})
							})
						})
					})
				})
		}
	}

	lazyRows := NewState(slices.Clone(allRows))
	lazyScroll := NewScrollState()
	rLazy := &software.Renderer{}
	surfLazy := rt.NewSurface(rLazy, 800, 600, 1)
	vLazy := NewView(surfLazy, makeApp(lazyRows, lazyScroll), ViewOptions{DisableTasks: true, SyncL2: true})
	vLazy.StepFrame(8*time.Millisecond, 8*time.Millisecond)

	stats0 := vLazy.Dev().ArenaStats()
	if stats0.LiveNodes >= 4500 {
		t.Fatalf("expected lazy initial LiveNodes < 4500 for 3000 rows, got %d", stats0.LiveNodes)
	}
	_, ch := lazyScroll.ContentSize()
	wantCH := float32(3000 * 52)
	if ch != wantCH {
		t.Fatalf("ContentH = %.1f, want %.1f", ch, wantCH)
	}

	// Build an eager reference view (dev overlay enabled disables lazy For deferral).
	eagerRows := NewState(slices.Clone(allRows))
	eagerScroll := NewScrollState()
	rEager := &software.Renderer{}
	surfEager := rt.NewSurface(rEager, 800, 600, 1)
	vEager := NewView(surfEager, makeApp(eagerRows, eagerScroll), ViewOptions{DisableTasks: true, SyncL2: true})
	vEager.Dev().SetDiagnostics(true)
	vEager.RebuildFrame()
	vEager.StepFrame(8*time.Millisecond, 8*time.Millisecond)
	eagerStats := vEager.Dev().ArenaStats()
	if eagerStats.LiveNodes <= 20000 {
		t.Fatalf("expected eager reference LiveNodes > 20000, got %d", eagerStats.LiveNodes)
	}

	checkParity := func(label string, sy float32) {
		t.Helper()
		lazyScroll.ScrollTo(0, sy)
		vLazy.StepFrame(8*time.Millisecond, 16*time.Millisecond)
		vLazy.StepFrame(8*time.Millisecond, 24*time.Millisecond)

		eagerScroll.ScrollTo(0, sy)
		vEager.StepFrame(8*time.Millisecond, 16*time.Millisecond)
		vEager.StepFrame(8*time.Millisecond, 24*time.Millisecond)

		if !bytes.Equal(rLazy.Pixels(), rEager.Pixels()) {
			t.Fatalf("%s (sy=%.0f): pixel mismatch between lazy For and eager reference", label, sy)
		}
	}

	// Scroll to midpoint and bottom, verifying pixel parity.
	checkParity("midpoint", 78000)
	checkParity("bottom", 155400)

	// Filter 3000 -> 1200 -> 3000 while keeping bounded LiveNodes.
	filtered := slices.Clone(allRows[:1200])
	lazyRows.Set(filtered)
	eagerRows.Set(slices.Clone(filtered))
	vLazy.StepFrame(8*time.Millisecond, 32*time.Millisecond)
	vEager.StepFrame(8*time.Millisecond, 32*time.Millisecond)
	_, chFiltered := lazyScroll.ContentSize()
	if chFiltered != float32(1200*52) {
		t.Fatalf("filtered ContentH = %.1f, want %.1f", chFiltered, float32(1200*52))
	}
	checkParity("filtered-top", 0)
	checkParity("filtered-mid", 30000)

	// Restore 3000 rows & reverse sort.
	rev := slices.Clone(allRows)
	slices.Reverse(rev)
	lazyRows.Set(rev)
	eagerRows.Set(slices.Clone(rev))
	vLazy.StepFrame(8*time.Millisecond, 40*time.Millisecond)
	vEager.StepFrame(8*time.Millisecond, 40*time.Millisecond)
	checkParity("reverse-sorted-mid", 78000)

	if statsAfter := vLazy.Dev().ArenaStats(); statsAfter.LiveNodes >= 10000 {
		t.Fatalf("expected lazy LiveNodes after scroll/filter/sort < 10000, got %d", statsAfter.LiveNodes)
	}

	// Toggling AccessibilityOn must preserve bounded lazy For realization while exposing visible AX nodes.
	surfLazy.SetEnv(input.Env{AccessibilityOn: true}, input.EnvAccessibility)
	vLazy.StepFrame(8*time.Millisecond, 48*time.Millisecond)
	if statsAcc := vLazy.Dev().ArenaStats(); statsAcc.LiveNodes >= 10000 {
		t.Fatalf("expected AccessibilityOn to keep lazy LiveNodes < 10000, got %d", statsAcc.LiveNodes)
	}
	if tree := surfLazy.AccessTree(); tree == nil || len(tree.Nodes) == 0 {
		t.Fatalf("expected AccessibilityOn to expose realized visible AX nodes, got %+v", tree)
	}
}
