package ui

import (
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/os/input"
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

	v := newView(surf, func(c *Ctx) {
		scroll = UseScrollState(c)
		Viewport(c, scroll, src)
	}, ViewOptions{DisableTasks: true})
	v.RebuildFrame()
	_, _ = v.StepFrame(8*time.Millisecond, 16*time.Millisecond)

	stats := v.Dev().arenaStats()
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
	v.surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, DY: -12, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, 32*time.Millisecond)
	_, _ = v.StepFrame(8*time.Millisecond, 32*time.Millisecond)
	rebuildsBefore := v.Dev().Diagnostics().ScopeRebuilds
	for i := range 20 {
		v.surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, DY: -2, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, time.Duration(40+i*8)*time.Millisecond)
		_, _ = v.StepFrame(8*time.Millisecond, time.Duration(40+i*8)*time.Millisecond)
	}
	if got := v.Dev().Diagnostics().ScopeRebuilds; got != rebuildsBefore {
		t.Fatalf("expected 0 L2 scope rebuilds during in-overscan steady scroll, got +%d", got-rebuildsBefore)
	}

	// Far scroll jumps cleanly to deep item window without allocating 1M nodes.
	scroll.ScrollTo(0, 12_000_000)
	v.RebuildFrame()
	if stats2 := v.Dev().arenaStats(); stats2.LiveNodes > 150 {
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
	v := newView(surf, func(c *Ctx) {
		scroll = UseScrollState(c)
		vpNodeID = Viewport(c, scroll, src).id
	}, ViewOptions{DisableTasks: true})
	v.RebuildFrame()
	_, _ = v.StepFrame(8*time.Millisecond, 16*time.Millisecond)

	now := 32 * time.Millisecond
	for i := range 12 {
		v.surf.HandleEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 400, Y: 300, DY: 200, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
		}, now)
		_, err := v.StepFrame(16*time.Millisecond, now)
		if err != nil {
			t.Fatalf("scroll StepFrame %d: %v", i, err)
		}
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

func TestViewportDeepScrollRendersRows(t *testing.T) {
	const count = 1000
	const rowH = float32(52)
	surf := rt.NewSurface(nil, 1280, 800, 1)
	var scroll *ScrollState
	src := FixedViewportSource(count, rowH, func(c *Ctx, i int) {
		Row(c).H(Px(rowH)).Bg(Hex(0xFFFFFF)).Body(func() {
			Text(c, fmt.Sprintf("Order #%d", i)).Fg(Hex(0x111827))
		})
	})
	v := newView(surf, func(c *Ctx) {
		scroll = UseScrollState(c)
		Viewport(c, scroll, src, ViewportOpts{Overscan: 2 * rowH})
	}, ViewOptions{DisableTasks: true})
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
	}
	// Run extra frame ticks so synchronous L2 settles viewport window & L1 consumes updated snapshot.
	var minTY float32
	var foundRow bool
	for range 8 {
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
	}
	if minTY > -3000 {
		t.Fatalf("expected scroll transform TY <= -3000 after deep scroll, got %v", minTY)
	}
	if !foundRow {
		t.Fatalf("expected realized visible KindGlyphRun items in [3500..] after deep scroll")
	}

	// Verify small in-overscan scroll deltas emit 0 ViewportNeeds (proving OriginY updated).
	var needs []rt.ViewportNeed
	surf.SetViewportNeedSink(func(n rt.ViewportNeed) {
		needs = append(needs, n)
		v.onViewportNeed(n)
	})
	defer surf.SetViewportNeedSink(v.onViewportNeed)
	now += 8 * time.Millisecond
	surf.HandleEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 400, Y: 400, DY: 10, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
	}, now)
	if _, err := v.StepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("in-overscan StepFrame: %v", err)
	}
	if len(needs) != 0 {
		t.Fatalf("expected 0 ViewportNeeds on small in-overscan scroll (OriginY should have updated), got %+v", needs)
	}
}

func TestSubPaneViewportPreservesBoundsAndScrollabilityAcrossRebuilds(t *testing.T) {
	surf := rt.NewSurface(nil, 800, 700, 1)
	tick := NewState(0)
	var scroll *ScrollState
	src := FixedViewportSource(20, 20, func(c *Ctx, i int) {
		Box(c).H(Px(20)).Bg(Hex(0x222222)).Body(func() {
			Text(c, fmt.Sprintf("Item %d-%d", i, tick.Get(c))).Fg(Hex(0xffffff))
		})
	})
	v := newView(surf, func(c *Ctx) {
		_ = tick.Get(c)
		scroll = UseScrollState(c)
		Col(c).Size(Px(300), Px(240)).Body(func() {
			Viewport(c, scroll, src)
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	if _, err := v.StepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}
	_, contH := scroll.ContentSize()
	_, vpH := scroll.ViewportSize()
	if maxY := contH - vpH; math.Abs(float64(maxY-160)) > 1 || math.Abs(float64(vpH-240)) > 1 {
		t.Fatalf("initial sub-pane Viewport contH=%v vpH=%v maxY=%v, want contH=400 vpH=240 maxY=160", contH, vpH, maxY)
	}

	// Rebuild inside larger 800x700 window must preserve 240px pane maxY (not clamp to 700px).
	tick.Set(1)
	now += 8 * time.Millisecond
	if _, err := v.StepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("rebuild StepFrame: %v", err)
	}
	_, contH = scroll.ContentSize()
	_, vpH = scroll.ViewportSize()
	if maxY := contH - vpH; math.Abs(float64(maxY-160)) > 1 || math.Abs(float64(vpH-240)) > 1 {
		t.Fatalf("post-rebuild sub-pane Viewport contH=%v vpH=%v maxY=%v, want maxY=160 (window height 700 must not clobber)", contH, vpH, maxY)
	}

	scroll.ScrollTo(0, 100)
	now += 8 * time.Millisecond
	if _, err := v.StepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("scroll StepFrame: %v", err)
	}
	if _, offY := scroll.Offset(); math.Abs(float64(offY-100)) > 1 {
		t.Fatalf("sub-pane Viewport scroll Y = %v, want 100", offY)
	}
}

func TestReusedNodeClearsViewportFlagViaPersistentMask(t *testing.T) {
	surf := rt.NewSurface(nil, 400, 300, 1)
	showVP := NewState(true)
	src := FixedViewportSource(5, 20, func(c *Ctx, i int) {
		Box(c).H(Px(20))
	})
	var colID NodeID
	v := newView(surf, func(c *Ctx) {
		scroll := UseScrollState(c)
		if showVP.Get(c) {
			colID = Viewport(c, scroll, src).id
		} else {
			colID = Col(c).Size(Fill, Fill).Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).id
		}
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	if _, err := v.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1: %v", err)
	}
	if v.hdr(colID).Flags&nodeFlagViewport == 0 {
		t.Fatalf("expected node %d to have nodeFlagViewport when built by Viewport", colID)
	}

	showVP.Set(false)
	if _, err := v.StepFrame(8*time.Millisecond, 24*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 2: %v", err)
	}
	if v.hdr(colID).Flags&nodeFlagViewport != 0 {
		t.Fatalf("expected reused node %d to clear nodeFlagViewport, got flags=%b", colID, v.hdr(colID).Flags)
	}
}
