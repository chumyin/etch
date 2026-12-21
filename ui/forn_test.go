package ui

import (
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/svg"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/gpu/software"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt"
)

func TestForNList1MRSSAndVisibleNodesOnly(t *testing.T) {
	const count = 1_000_000
	runtime.GC()
	var mBefore runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	surf := rt.NewSurface(nil, 800, 600, 1)
	var scroll *ScrollState

	v := newView(surf, func(c *Ctx) {
		scroll = Use[ScrollState](c)
		Col(c).Fill().Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).Body(func() {
			ForN(c, count, func(c *Ctx, i int) {
				Row(c).H(Px(24)).Bg(Hex(0x22262E)).Interactive(Interactive{Hover: Visual{}.Bg(Hex(0x334155))}).Body(func() {
					Text(c, fmt.Sprintf("Row %d", i))
				})
			}, ForOpts{UniformExtent: 24})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()
	v.rebuildFrame()
	_, _ = v.stepFrame(8*time.Millisecond, 16*time.Millisecond)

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
	_, _ = v.stepFrame(8*time.Millisecond, 32*time.Millisecond)
	rebuildsBefore := v.Dev().Diagnostics().ScopeRebuilds
	for i := range 20 {
		v.surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, DY: -2, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, time.Duration(40+i*8)*time.Millisecond)
		_, _ = v.stepFrame(8*time.Millisecond, time.Duration(40+i*8)*time.Millisecond)
	}
	if got := v.Dev().Diagnostics().ScopeRebuilds; got != rebuildsBefore {
		t.Fatalf("expected 0 L2 scope rebuilds during in-overscan steady scroll, got +%d", got-rebuildsBefore)
	}

	// Far scroll jumps cleanly to deep item window without allocating 1M nodes.
	scroll.ScrollTo(0, 12_000_000)
	v.rebuildFrame()
	if stats2 := v.Dev().arenaStats(); stats2.LiveNodes > 150 {
		t.Fatalf("List1M deep scroll realized %d live nodes, want <= 150", stats2.LiveNodes)
	}
}

func TestForNScrollRealizesNewRows(t *testing.T) {
	const count = 1000
	surf := rt.NewSurface(nil, 800, 600, 1)
	var scroll *ScrollState
	var scrollNodeID NodeID
	v := newView(surf, func(c *Ctx) {
		scroll = Use[ScrollState](c)
		scrollNodeID = Col(c).Fill().Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).Body(func() {
			ForN(c, count, func(c *Ctx, i int) {
				Row(c).H(Px(24)).Bg(Hex(0x22262E)).Body(func() {
					Text(c, fmt.Sprintf("VPRow %d", i))
				})
			}, ForOpts{UniformExtent: 24})
		}).id
	}, RootOpts{DisableTasks: true})
	defer v.Detach()
	v.rebuildFrame()
	_, _ = v.stepFrame(8*time.Millisecond, 16*time.Millisecond)

	now := 32 * time.Millisecond
	for i := range 12 {
		v.surf.HandleEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 400, Y: 300, DY: 200, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
		}, now)
		_, err := v.stepFrame(16*time.Millisecond, now)
		if err != nil {
			t.Fatalf("scroll StepFrame %d: %v", i, err)
		}
		if v.needsBuild.Load() || v.needsLayout.Load() {
			v.rebuildFrame()
		}
		now += 16 * time.Millisecond
	}
	sn := v.scrolls[scrollNodeID]
	if sn == nil || len(sn.forWindows) == 0 || sn.forWindows[0].start <= 50 {
		t.Fatalf("expected ForN window start > 50 after scroll down, got scroll=%+v", sn)
	}
	win := sn.forWindows[0]
	want := fmt.Sprintf("VPRow %d", win.start)
	found := false
	for idx := uint32(1); int(idx) < v.textPool.n; idx++ {
		if tx := v.textSlot(idx); tx != nil && tx.str == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected realized row text %q after ForN scroll", want)
	}
}

func TestForNDeepScrollRendersRows(t *testing.T) {
	const count = 1000
	const rowH = float32(52)
	surf := rt.NewSurface(nil, 1280, 800, 1)
	var scroll *ScrollState
	v := newView(surf, func(c *Ctx) {
		scroll = Use[ScrollState](c)
		Col(c).Fill().Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).Body(func() {
			ForN(c, count, func(c *Ctx, i int) {
				Row(c).H(Px(rowH)).Bg(Hex(0xFFFFFF)).Body(func() {
					Text(c, fmt.Sprintf("Order #%d", i)).Fg(Hex(0x111827))
				})
			}, ForOpts{UniformExtent: rowH, Overscan: 2 * rowH})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	if _, err := v.stepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}

	// Scroll past y=4000 (well beyond initial window).
	for i := range 22 {
		now += 8 * time.Millisecond
		surf.HandleEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 400, Y: 400, DY: 200, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
		}, now)
		if _, err := v.stepFrame(8*time.Millisecond, now); err != nil {
			t.Fatalf("scroll StepFrame %d: %v", i, err)
		}
	}
	var minTY float32
	var foundRow bool
	for range 8 {
		now += 8 * time.Millisecond
		if _, err := v.stepFrame(8*time.Millisecond, now); err != nil {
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
	if _, err := v.stepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("in-overscan StepFrame: %v", err)
	}
	if len(needs) != 0 {
		t.Fatalf("expected 0 ViewportNeeds on small in-overscan scroll (OriginY should have updated), got %+v", needs)
	}
}

func TestSubPaneForNPreservesBoundsAndScrollabilityAcrossRebuilds(t *testing.T) {
	surf := rt.NewSurface(nil, 800, 700, 1)
	tick := NewState(0)
	var scroll *ScrollState
	v := newView(surf, func(c *Ctx) {
		_ = tick.Get(c)
		scroll = Use[ScrollState](c)
		Col(c).Size(Px(300), Px(240)).Body(func() {
			Col(c).Fill().Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).Body(func() {
				ForN(c, 20, func(c *Ctx, i int) {
					Box(c).H(Px(20)).Bg(Hex(0x222222)).Body(func() {
						Text(c, fmt.Sprintf("Item %d-%d", i, tick.Get(c))).Fg(Hex(0xffffff))
					})
				}, ForOpts{UniformExtent: 20})
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	if _, err := v.stepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}
	_, contH := scroll.ContentSize()
	_, vpH := scroll.ViewportSize()
	if maxY := contH - vpH; math.Abs(float64(maxY-160)) > 1 || math.Abs(float64(vpH-240)) > 1 {
		t.Fatalf("initial sub-pane ForN contH=%v vpH=%v maxY=%v, want contH=400 vpH=240 maxY=160", contH, vpH, maxY)
	}

	// Rebuild inside larger 800x700 window must preserve 240px pane maxY (not clamp to 700px).
	tick.Set(1)
	now += 8 * time.Millisecond
	if _, err := v.stepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("rebuild StepFrame: %v", err)
	}
	_, contH = scroll.ContentSize()
	_, vpH = scroll.ViewportSize()
	if maxY := contH - vpH; math.Abs(float64(maxY-160)) > 1 || math.Abs(float64(vpH-240)) > 1 {
		t.Fatalf("post-rebuild sub-pane ForN contH=%v vpH=%v maxY=%v, want maxY=160 (window height 700 must not clobber)", contH, vpH, maxY)
	}

	scroll.ScrollTo(0, 100)
	now += 8 * time.Millisecond
	if _, err := v.stepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("scroll StepFrame: %v", err)
	}
	if _, offY := scroll.Offset(); math.Abs(float64(offY-100)) > 1 {
		t.Fatalf("sub-pane ForN scroll Y = %v, want 100", offY)
	}
}

func TestForNVariableHeightFenwick(t *testing.T) {
	surf := rt.NewSurface(nil, 400, 200, 1)
	var built int
	var scroll ScrollState
	v := newView(surf, func(c *Ctx) {
		Col(c).Size(Px(400), Px(200)).Scroll(ScrollOpts{State: &scroll, Axes: ScrollVertical}).Body(func() {
			Col(c).Size(Fill, Hug).Body(func() {
				ForN(c, 200, func(ic *Ctx, i int) {
					built++
					h := float32(20 + (i%3)*15)
					Box(ic).Size(Fill, Px(h))
				})
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	if _, err := v.stepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame: %v", err)
	}
	if built >= 200 {
		t.Fatalf("variable ForN built all %d items, expected lazy virtualization < 200", built)
	}
}

func TestForNUniformCrossAxisFillAndWideContent(t *testing.T) {
	// 1. Cross-axis Fill items with zero intrinsic width must fill the scroll viewport width
	//    even when prefix/suffix spacers are emitted.
	var row0Ref Ref
	var scroll ScrollState
	surf := rt.NewSurface(nil, 300, 200, 1)
	v := newView(surf, func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Scroll(ScrollOpts{State: &scroll, Axes: ScrollVertical}).Body(func() {
			ForN(c, 500, func(ic *Ctx, i int) {
				h := Box(ic).Size(Fill, Px(20))
				if i == 0 {
					h.Ref(&row0Ref)
				}
			}, ForOpts{UniformExtent: 20})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()
	if _, err := v.stepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1: %v", err)
	}
	b0, ok := row0Ref.Bounds()
	if !ok || math.Abs(b0.W-300) > 1 || math.Abs(b0.H-20) > 1 {
		t.Fatalf("ForN Fill row0 bounds = (%+v, ok=%v), want W=300 H=20", b0, ok)
	}

	// 2. Fixed-width wide rows inside ScrollBoth must still report full ContentW = 600.
	var scrollWide ScrollState
	surf2 := rt.NewSurface(nil, 300, 200, 1)
	v2 := newView(surf2, func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Scroll(ScrollOpts{State: &scrollWide, Axes: ScrollBoth}).Body(func() {
			ForN(c, 500, func(ic *Ctx, _ int) {
				Box(ic).Size(Px(600), Px(20))
			}, ForOpts{UniformExtent: 20})
		})
	}, RootOpts{DisableTasks: true})
	defer v2.Detach()
	if _, err := v2.stepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 2: %v", err)
	}
	contW, _ := scrollWide.ContentSize()
	if math.Abs(float64(contW-600)) > 1 {
		t.Fatalf("ForN wide rows ContentW = %v, want 600", contW)
	}
}

func TestForNSVGRowsRetainSegmentsAndSkipSpuriousScrollRefills(t *testing.T) {
	const (
		rowCount = 200
		rowH     = float32(60)
	)
	doc := svg.NewDoc(24, 24,
		svg.FillOp(svg.WrapPath(svg.RectPath(2, 2, 20, 20, 0, 0)), svg.CurrentColorPaint()),
	)

	sw := software.NewRenderer(320, 300, 1)
	defer sw.Destroy()
	var scroll *ScrollState
	var rowBuilds int
	v := newHeadlessView(sw, 320, 300, 1, func(c *Ctx) {
		scroll = Use[ScrollState](c)
		Col(c).Fill().Bg(Hex(0x000000)).Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).Body(func() {
			ForN(c, rowCount, func(ic *Ctx, i int) {
				rowBuilds++
				Row(ic).H(Px(rowH)).Gap(8).Body(func() {
					SVG(ic, doc, SVGOpts{Width: 24, Height: 24}).Fg(Hex(0xFF3300))
					Text(ic, fmt.Sprintf("icon-%d", i)).Fg(Hex(0xFFFFFF))
				})
			}, ForOpts{UniformExtent: rowH})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	if _, err := v.stepFrame(16*time.Millisecond, now); err != nil {
		t.Fatalf("initial stepFrame: %v", err)
	}
	initRows := rowBuilds
	initSVGEmit := v.svgEmitCount
	if initRows < 5 || initSVGEmit != uint32(initRows) {
		t.Fatalf("initial ForN SVG emit mismatch: rows=%d svgEmitCount=%d", initRows, initSVGEmit)
	}

	// 1. In-overscan scroll must trigger 0 row rebuilds and 0 scene re-emits (snapGen unchanged).
	snapBefore := v.snapGen
	buildsBefore := rowBuilds
	now += 16 * time.Millisecond
	v.surf.HandleEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 100, Y: 100, DY: 80, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
	}, now)
	if _, err := v.stepFrame(16*time.Millisecond, now); err != nil {
		t.Fatalf("in-overscan stepFrame 1: %v", err)
	}
	now += 16 * time.Millisecond
	if _, err := v.stepFrame(16*time.Millisecond, now); err != nil {
		t.Fatalf("in-overscan stepFrame 2: %v", err)
	}
	if rowBuilds != buildsBefore || v.snapGen != snapBefore {
		t.Fatalf("in-overscan scroll triggered spurious L2 work: rowBuilds %d->%d snapGen %d->%d",
			buildsBefore, rowBuilds, snapBefore, v.snapGen)
	}

	// 2. Scroll past prefetch threshold: only newly entered rows should emit SVG curves;
	//    surviving overlapping rows must reuse their retained segments in O(1).
	for range 3 {
		now += 16 * time.Millisecond
		v.surf.HandleEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 100, Y: 100, DY: 60, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
		}, now)
		if _, err := v.stepFrame(16*time.Millisecond, now); err != nil {
			t.Fatalf("refill scroll stepFrame: %v", err)
		}
	}
	now += 16 * time.Millisecond
	if _, err := v.stepFrame(16*time.Millisecond, now); err != nil {
		t.Fatalf("refill settle stepFrame: %v", err)
	}
	addedRows := rowBuilds - buildsBefore
	if addedRows <= 0 {
		t.Fatalf("expected ForN refill past overscan to build new rows, got addedRows=%d", addedRows)
	}
	if v.svgEmitCount == 0 || v.svgEmitCount >= initSVGEmit {
		t.Fatalf("expected surviving SVG rows to reuse retained segments (svgEmitCount=%d, full window=%d, addedRows=%d)",
			v.svgEmitCount, initSVGEmit, addedRows)
	}

	// Verify surviving and newly realized orange SVG glyphs actually rendered pixels in the viewport.
	pix := sw.Pixels()
	stride := 320 * 4
	orangePx := 0
	for y := 0; y < 300; y++ {
		row := pix[y*stride:]
		for x := 0; x < 30; x++ {
			if row[x*4+0] > 200 && row[x*4+1] < 100 && row[x*4+2] < 40 && row[x*4+3] > 200 {
				orangePx++
			}
		}
	}
	if orangePx < 1000 {
		t.Fatalf("expected rendered orange SVG icons after retained-segment refill, got only %d pixels", orangePx)
	}
}
