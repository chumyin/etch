package ui

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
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

func TestViewportAsyncL2DeepScrollRendersRows(t *testing.T) {
	const count = 1000
	const rowH = float32(52)
	surf := rt.NewSurface(nil, 1280, 800, 1)
	var scroll *ScrollState
	src := FixedViewportSource(count, rowH, func(c *Ctx, i int) {
		Row(c).H(Px(rowH)).Bg(Hex(0xFFFFFF)).Body(func() {
			Text(c, fmt.Sprintf("Order #%d", i)).Fg(Hex(0x111827))
		})
	})
	v := NewView(surf, func(c *Ctx) {
		scroll = UseScrollState(c)
		Viewport(c, scroll, src, ViewportOpts{Overscan: 2 * rowH})
	}, ViewOptions{AsyncL2: true, DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	if _, err := v.StepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}

	// Scroll past y=4000 (well beyond initial 2*800+overscan window).
	for i := range 22 {
		now += 8 * time.Millisecond
		surf.HandleEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 400, Y: 400, DY: 200, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
		}, now)
		if _, err := v.StepFrame(8*time.Millisecond, now); err != nil {
			t.Fatalf("scroll StepFrame %d: %v", i, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	// Let AsyncL2 finish rebuilding & L1 consume the updated snapshot.
	deadline := time.Now().Add(500 * time.Millisecond)
	var minTY float32
	var foundRow bool
	for time.Now().Before(deadline) {
		now += 8 * time.Millisecond
		if _, err := v.StepFrame(8*time.Millisecond, now); err != nil {
			t.Fatalf("settle StepFrame: %v", err)
		}
		ws := surf.WorkScene()
		for _, xf := range ws.Transforms {
			if xf.H[1][3] < minTY {
				minTY = xf.H[1][3]
			}
		}
		for _, it := range ws.Items {
			k, _, _ := scene.UnpackItemKind(it.Kind)
			if k != scene.KindGlyphRun || it.Geom[1] < 3500 {
				continue
			}
			xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
			if int(xfIdx) < len(ws.Transforms) {
				screenY := it.Geom[1] + ws.Transforms[xfIdx].H[1][3]
				if screenY >= 0 && screenY <= 800 {
					foundRow = true
					break
				}
			}
		}
		if minTY <= -3000 && foundRow {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if minTY > -3000 {
		t.Fatalf("expected scroll transform TY <= -3000 after deep scroll, got %v", minTY)
	}
	if !foundRow {
		t.Fatalf("expected realized visible KindGlyphRun items in [3500..] after deep AsyncL2 scroll")
	}

	// Drain any prior signal and verify small in-overscan scroll deltas emit 0 ViewportNeeds (proving OriginY updated).
	_ = surf.DrainViewportNeeds(nil)
	now += 8 * time.Millisecond
	surf.HandleEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 400, Y: 400, DY: 10, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
	}, now)
	if _, err := v.StepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("in-overscan StepFrame: %v", err)
	}
	needs := surf.DrainViewportNeeds(nil)
	if len(needs) != 0 {
		t.Fatalf("expected 0 ViewportNeeds on small in-overscan scroll (OriginY should have updated), got %+v", needs)
	}
}
