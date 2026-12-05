package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"math"
	"testing"
	"time"
)

func TestScrollGPUOnlyZeroRelayoutSnapAndScrollIntoView(t *testing.T) {
	t.Parallel()
	red := RGBA(1, 0, 0, 1)
	green := RGBA(0, 1, 0, 1)
	blue := RGBA(0, 0, 1, 1)

	st := NewScrollState()
	var targetKey NodeKey

	tv, err := NewTestView(func(c *Ctx) {
		targetKey = c.KeyStrID("deepTarget")
		Col(c).Size(Px(120), Px(80)).ScrollState(st, ScrollOpts{
			Axes:          ScrollVertical,
			SnapIntervalY: 40,
		}).Body(func() {
			Box(c).Size(Px(120), Px(40)).Bg(red)
			Box(c).Size(Px(120), Px(40)).Bg(green)
			Box(c).Size(Px(120), Px(40)).Bg(blue)
			c.KeyStr("deepTarget")
			Box(c).Size(Px(120), Px(40)).Bg(red)
		})
	}, TestViewOptions{Width: 120, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	cw, ch := st.ContentSize()
	vw, vh := st.ViewportSize()
	assertNear(t, "scroll contentW", cw, 120)
	assertNear(t, "scroll contentH", ch, 160)
	assertNear(t, "scroll viewportW", vw, 120)
	assertNear(t, "scroll viewportH", vh, 80)

	// Frame 0: Y=[0..40) red, Y=[40..80) green.
	px := func(x, y int) [4]byte {
		w, h, rgba := tv.Readback()
		if x < 0 || y < 0 || x >= w || y >= h {
			return [4]byte{}
		}
		i := (y*w + x) * 4
		return [4]byte{rgba[i], rgba[i+1], rgba[i+2], rgba[i+3]}
	}
	if p := px(20, 20); p[0] < 240 {
		t.Fatalf("expected red at (20,20), got %v", p)
	}
	if p := px(20, 60); p[1] < 240 {
		t.Fatalf("expected green at (20,60), got %v", p)
	}

	// ScrollTo(0, 40) MUST shift content with ZERO Go rebuilds and ZERO Go relayouts!
	genBefore := v.layoutGen
	st.ScrollTo(0, 40)
	tv.StepFrame(16 * time.Millisecond)
	if v.layoutGen != genBefore {
		t.Fatalf("expected 0 Go relayouts during ScrollTo, layoutGen advanced %d -> %d", genBefore, v.layoutGen)
	}
	if p := px(20, 20); p[1] < 240 {
		t.Fatalf("after ScrollTo(40) expected green at (20,20), got %v", p)
	}
	if p := px(20, 60); p[2] < 240 {
		t.Fatalf("after ScrollTo(40) expected blue at (20,60), got %v", p)
	}

	// Overscroll bounce + snap back cleanly.
	st.ApplyScroll(0, 120, input.ScrollPhaseChanged, true, 0.016)
	st.ApplyScroll(0, 0, input.ScrollPhaseEnded, true, 0.016)
	tv.Settle(180)
	_, yOff := st.Offset()
	if yOff < 0 || yOff > 80.5 || math.Mod(float64(math.Round(float64(yOff))), 40) > 1 {
		t.Fatalf("expected settled snap/clamped offset within [0..80] multiple of 40, got %.2f", yOff)
	}

	// Scroll back to 0 then ScrollIntoView(deepTarget at Y=[120..160)) with Bottom margin 0 -> offset 80.
	st.ScrollTo(0, 0)
	tv.StepFrame(16 * time.Millisecond)
	v.ScrollIntoView(targetKey, ScrollIntoOpts{})
	tv.StepFrame(16 * time.Millisecond)
	_, yOff2 := st.Offset()
	assertNear(t, "ScrollIntoView bottom item offset", yOff2, 80)
	if p := px(20, 60); p[0] < 240 {
		t.Fatalf("after ScrollIntoView expected deepTarget red at (20,60), got %v", p)
	}
}

func TestScrollNestedVisibleRectAnd2DScroll(t *testing.T) {
	t.Parallel()
	outerSt := NewScrollState()
	innerSt := NewScrollState()
	var childVis geom.RectF

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(100), Px(80)).ScrollState(outerSt, ScrollOpts{Axes: ScrollBoth}).Body(func() {
			Col(c).Pos(50, 0).Size(Px(150), Px(160)).ScrollState(innerSt, ScrollOpts{Axes: ScrollVertical}).Body(func() {
				Box(c).Size(Px(150), Px(100)).OnLayout(func(_, vis geom.RectF) {
					childVis = vis
				})
				Box(c).Size(Px(150), Px(100))
			})
		})
	}, TestViewOptions{Width: 100, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Inner scroll viewport sits at x=50 inside outer 100x80 -> only X=[0..50), Y=[0..80) visible initially.
	if math.Abs(childVis.W-50) > 0.5 || math.Abs(childVis.H-80) > 0.5 {
		t.Fatalf("expected nested VisibleRect W=50 H=80, got %+v", childVis)
	}

	// Scroll outer right by 40, inner down by 30, then query nodeBoundsAndVisible directly.
	outerSt.ScrollTo(40, 0)
	innerSt.ScrollTo(0, 30)
	tv.StepFrame(16 * time.Millisecond)

	v := tv.View
	outer := v.nodes[v.rootNode].firstChild
	inner := v.nodes[outer].firstChild
	leaf := v.nodes[inner].firstChild
	_, visAfter := v.nodeBoundsAndVisible(leaf)
	// Outer scrolled X=40 -> inner is at world x=10..100 (clip [0..100] shows leaf X=[0..90));
	// inner scrolled Y=30 -> leaf Y=[0..100] starts at outer Y=-30 -> clipped to Y=[30..100) (H=70).
	assertNear(t, "nested scrolled VisibleRect X", float32(visAfter.X), 0)
	assertNear(t, "nested scrolled VisibleRect W", float32(visAfter.W), 90)
	assertNear(t, "nested scrolled VisibleRect Y", float32(visAfter.Y), 30)
	assertNear(t, "nested scrolled VisibleRect H", float32(visAfter.H), 70)
}

func TestScrollBottomReversalSteadyFramesWithProbe(t *testing.T) {
	st := NewScrollState()
	rec := probe.NewRecorder(true)
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(240), Px(160)).ScrollState(st, ScrollOpts{
			Axes: ScrollVertical,
		}).Body(func() {
			for i := 0; i < 16; i++ {
				Box(c).Size(Px(240), Px(40)).Bg(RGBA(0.2, 0.3, 0.5, 1))
			}
		})
	}, TestViewOptions{
		Width:     240,
		Height:    160,
		Scale:     2,
		RefreshHz: 120,
		Backend:   "software",
		Probe:     rec,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	const frameDT = 8333 * time.Microsecond
	ts := frameDT

	// Drive downward trackpad scroll past bottom maxOffset (640 - 160 = 480).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 120, Y: 80, DY: 520, Precise: true, ScrollPhase: input.ScrollPhaseBegan, Timestamp: ts, RefreshPeriod: frameDT})
	tv.StepFrame(frameDT)
	ts += frameDT
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 120, Y: 80, DY: 60, Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts, RefreshPeriod: frameDT})
	tv.StepFrame(frameDT)
	ts += frameDT
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 120, Y: 80, DY: 20, Precise: true, ScrollPhase: input.ScrollPhaseEnded, Timestamp: ts, RefreshPeriod: frameDT})

	// Step several bounce frames, plus an OS momentum tail pushing further out of bounds.
	for i := 0; i < 4; i++ {
		tv.StepFrame(frameDT)
		_, beforeSend := st.Offset()
		ts += frameDT
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 120, Y: 80, DY: 6, Precise: true, Momentum: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts, RefreshPeriod: frameDT})
		_, afterSend := st.Offset()
		if afterSend != beforeSend {
			t.Fatalf("momentum tail mutated offset during active bounce: %.2f -> %.2f", beforeSend, afterSend)
		}
	}
	genBeforeReversal := tv.View.layoutGen

	// Touch down lightly (MayBegin) then immediately reverse upward.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 120, Y: 80, Precise: true, ScrollPhase: input.ScrollPhaseMayBegin, Timestamp: ts, RefreshPeriod: frameDT})
	ts += frameDT
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 120, Y: 80, DY: -30, Precise: true, ScrollPhase: input.ScrollPhaseBegan, Timestamp: ts, RefreshPeriod: frameDT})
	tv.StepFrame(frameDT)
	_, yStartRev := st.Offset()

	for i := 0; i < 8; i++ {
		ts += frameDT
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 120, Y: 80, DY: -40, Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts, RefreshPeriod: frameDT})
		tv.StepFrame(frameDT)
	}
	ts += frameDT
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 120, Y: 80, DY: 0, Precise: true, ScrollPhase: input.ScrollPhaseEnded, Timestamp: ts, RefreshPeriod: frameDT})
	tv.StepFrame(frameDT)

	_, yEndRev := st.Offset()
	if yEndRev >= yStartRev-50 {
		t.Fatalf("expected crisp upward reversal at bottom, got start=%.2f end=%.2f", yStartRev, yEndRev)
	}
	if tv.View.layoutGen != genBeforeReversal {
		t.Fatalf("expected 0 Go relayouts across bottom turnaround, layoutGen %d -> %d", genBeforeReversal, tv.View.layoutGen)
	}

	sum := rec.Summary()
	if sum.RootRebuilds > 1 {
		t.Fatalf("expected <=1 root rebuilds (initial only), got %d", sum.RootRebuilds)
	}
	if sum.JankCount != 0 {
		t.Fatalf("expected 0 jank frames in probe across scroll reversal, got %d (max=%v)", sum.JankCount, sum.TotalMax)
	}
}

func TestScrollDropOnRebuildCleansFacetAndHitRegion(t *testing.T) {
	t.Parallel()
	scrollable := NewState(true)
	stLeaf := NewScrollState()
	stContainer := NewScrollState()
	var clickKey NodeKey

	tv, err := NewTestView(func(c *Ctx) {
		on := scrollable.Get(c)
		clickKey = c.KeyStrID("clickable")
		Col(c).Size(Px(120), Px(240)).Body(func() {
			leaf := Box(c).Size(Px(120), Px(80))
			if on {
				leaf = leaf.ScrollState(stLeaf, ScrollOpts{Axes: ScrollVertical})
			}
			cont := Col(c).Size(Px(120), Px(80))
			if on {
				cont = cont.ScrollState(stContainer, ScrollOpts{Axes: ScrollVertical})
			}
			cont.Body(func() {
				Box(c).Size(Px(120), Px(120))
			})
			c.KeyStr("clickable")
			clickBox := Box(c).Size(Px(120), Px(80)).OnClick(func(*InputEvent) {})
			if on {
				clickBox = clickBox.Scroll(ScrollOpts{Axes: ScrollVertical})
			}
		})
	}, TestViewOptions{Width: 120, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	hitIdx := tv.Harness.Surface.Hit()
	if hitIdx == nil || hitIdx.Len() != 3 {
		t.Fatalf("expected 3 hit regions initially, got %d", hitIdx.Len())
	}
	clickID := tv.View.keyToNode[clickKey]
	if reg, ok := hitIdx.Find(uint64(clickID)); !ok || reg.Flags&hit.FlagScrollable == 0 {
		t.Fatalf("expected clickable node initially FlagScrollable, ok=%v flags=%v", ok, reg.Flags)
	}

	scrollable.Set(false)
	tv.StepFrame(16 * time.Millisecond)

	if got := hitIdx.Len(); got != 1 {
		t.Fatalf("expected 1 hit region (clickable only) after dropping Scroll, got %d", got)
	}
	if reg, ok := hitIdx.Find(uint64(clickID)); !ok || reg.Flags&hit.FlagScrollable != 0 {
		t.Fatalf("expected clickable node FlagScrollable cleared after dropping Scroll, ok=%v flags=%v", ok, reg.Flags)
	}
	stLeaf.mu.Lock()
	leafBound := stLeaf.v != nil || stLeaf.trackY.IsValid()
	stLeaf.mu.Unlock()
	if leafBound {
		t.Fatalf("expected leaf ScrollState detached after Scroll removal")
	}
	stContainer.mu.Lock()
	contBound := stContainer.v != nil || stContainer.trackY.IsValid()
	stContainer.mu.Unlock()
	if contBound {
		t.Fatalf("expected container ScrollState detached after Scroll removal")
	}
}
