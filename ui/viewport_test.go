package ui

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
)

func TestViewportList1MRSSAndVisibleNodesOnly(t *testing.T) {
	const count = 1_000_000
	runtime.GC()
	var mBefore runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	surf := rt.NewSurface(nil, 800, 600, 1)
	var scroll *ScrollState
	src := FixedViewportSource(count, 24, func(c *Ctx, i int) {
		Row(c).H(Px(24)).Bg(Hex(0x22262E)).Interactive(Style{}.Bg(Hex(0x334155))).Body(func() {
			Text(c, fmt.Sprintf("Row %d", i))
		})
	})

	v := NewView(surf, func(c *Ctx) {
		scroll = UseScrollState(c)
		Viewport(c, scroll, src)
	}, ViewOptions{DisableTasks: true})
	v.RebuildFrame()
	_, _ = v.StepFrame(8*time.Millisecond, 16*time.Millisecond)

	stats := v.Dev().ArenaStats()
	if stats.LiveNodes > 150 {
		t.Fatalf("List1M realized %d live nodes, expected O(visible) <= 150", stats.LiveNodes)
	}

	runtime.GC()
	var mAfter runtime.MemStats
	runtime.ReadMemStats(&mAfter)
	var deltaMiB float64
	if mAfter.HeapAlloc > mBefore.HeapAlloc {
		deltaMiB = float64(mAfter.HeapAlloc-mBefore.HeapAlloc) / (1024 * 1024)
	}
	if deltaMiB > 52.0 {
		t.Fatalf("List1M heap delta %.2f MiB exceeded 52 MiB gate", deltaMiB)
	}

	// Steady scroll within overscan must trigger zero L2 rebuilds.
	scroll.ScrollBy(0, 12)
	v.Surface().HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, DY: -12, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, 32*time.Millisecond)
	_, _ = v.StepFrame(8*time.Millisecond, 32*time.Millisecond)
	rebuildsBefore := v.Dev().Diagnostics().ScopeRebuilds
	for i := range 20 {
		v.Surface().HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, DY: -2, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, time.Duration(40+i*8)*time.Millisecond)
		_, _ = v.StepFrame(8*time.Millisecond, time.Duration(40+i*8)*time.Millisecond)
	}
	if got := v.Dev().Diagnostics().ScopeRebuilds; got != rebuildsBefore {
		t.Fatalf("expected 0 L2 scope rebuilds during in-overscan steady scroll, got +%d", got-rebuildsBefore)
	}

	// Far scroll jumps cleanly to deep item window without allocating 1M nodes.
	scroll.ScrollTo(0, 12_000_000)
	v.RebuildFrame()
	if stats2 := v.Dev().ArenaStats(); stats2.LiveNodes > 150 {
		t.Fatalf("List1M deep scroll realized %d live nodes, want <= 150", stats2.LiveNodes)
	}
}

func TestViewportScrollRealizesNewRows(t *testing.T) {
	const count = 1000
	surf := rt.NewSurface(nil, 800, 600, 1)
	var scroll *ScrollState
	var vpNodeID NodeID
	src := FixedViewportSource(count, 24, func(c *Ctx, i int) {
		Row(c).H(Px(24)).Bg(Hex(0x22262E)).Body(func() {
			Text(c, fmt.Sprintf("VPRow %d", i))
		})
	})
	v := NewView(surf, func(c *Ctx) {
		scroll = UseScrollState(c)
		vpNodeID = Viewport(c, scroll, src).id
	}, ViewOptions{DisableTasks: true})
	v.RebuildFrame()
	_, _ = v.StepFrame(8*time.Millisecond, 16*time.Millisecond)

	now := 32 * time.Millisecond
	for i := range 12 {
		v.Surface().HandleEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 400, Y: 300, DY: 200, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
		}, now)
		_, err := v.StepFrame(16*time.Millisecond, now)
		if err != nil {
			t.Fatalf("scroll StepFrame %d: %v", i, err)
		}
		v.drainSurfaceEvents()
		if v.needsBuild.Load() || v.needsLayout.Load() {
			v.RebuildFrame()
		}
		now += 16 * time.Millisecond
	}
	vp := v.viewports[vpNodeID]
	if vp == nil || vp.start <= 50 {
		t.Fatalf("expected Viewport start > 50 after scroll down, got %+v", vp)
	}
	// Verify realized row text for vp.start exists in live tree.
	want := fmt.Sprintf("VPRow %d", vp.start)
	found := false
	for idx := uint32(1); int(idx) < v.textPool.n; idx++ {
		if tx := v.textSlot(idx); tx != nil && tx.str == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected realized row text %q after Viewport scroll", want)
	}
}
