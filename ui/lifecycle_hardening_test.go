package ui

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

type testUseDisposer struct {
	key      string
	val      int
	disposed map[string]int
}

func (d testUseDisposer) Dispose() {
	if d.disposed != nil {
		d.disposed[d.key]++
	}
}

func TestScopePruningKeySwapOver8Slots(t *testing.T) {
	t.Parallel()
	swap := NewState(false)
	initCount := map[string]int{}
	disposedCount := map[string]int{}

	tv, err := NewTestView(func(c *Ctx) {
		isSwapped := swap.Get(c)
		Box(c).Fill().Body(func() {
			// 10 Use/Spring slots (>8 activates ss.useIndex and ss.motionIndex):
			// swap drops old-0..2 and adds new-0..3 so len(out) >= prevLen.
			for i := 3; i < 10; i++ {
				key := fmt.Sprintf("keep-%d", i)
				Key(c, key, func() {
					_ = Use(c, func() testUseDisposer {
						initCount[key]++
						return testUseDisposer{key: key, val: i, disposed: disposedCount}
					})
					_ = Spring(c, float32(i), motion.SpringSpec{Stiffness: 180, Damping: 20})
				})
			}
			if !isSwapped {
				for i := 0; i < 3; i++ {
					key := fmt.Sprintf("old-%d", i)
					Key(c, key, func() {
						_ = Use(c, func() testUseDisposer {
							initCount[key]++
							return testUseDisposer{key: key, val: i, disposed: disposedCount}
						})
						_ = Spring(c, float32(i), motion.SpringSpec{Stiffness: 180, Damping: 20})
					})
				}
			} else {
				for i := 0; i < 4; i++ {
					key := fmt.Sprintf("new-%d", i)
					Key(c, key, func() {
						_ = Use(c, func() testUseDisposer {
							initCount[key]++
							return testUseDisposer{key: key, val: i, disposed: disposedCount}
						})
						_ = Spring(c, float32(i), motion.SpringSpec{Stiffness: 180, Damping: 20})
					})
				}
			}
		})
	}, TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	// First swap: drops old-0..2, adds new-0..3 (total grows 10 -> 11, triggering stale-index bug before fix).
	swap.Set(true)
	tv.StepFrame(16 * time.Millisecond)

	// Re-rebuild without changing keys to confirm kept & new keys still hit ss.useIndex without re-initializing.
	tv.View.surf.MarkScopeDirty(1)
	tv.StepFrame(16 * time.Millisecond)

	for i := 0; i < 3; i++ {
		if d := disposedCount[fmt.Sprintf("old-%d", i)]; d != 1 {
			t.Fatalf("expected old-%d disposed once, got %d", i, d)
		}
	}
	for i := 3; i < 10; i++ {
		key := fmt.Sprintf("keep-%d", i)
		if got := initCount[key]; got != 1 {
			t.Fatalf("expected %s initialized once across key swap, got %d", key, got)
		}
		if d := disposedCount[key]; d != 0 {
			t.Fatalf("expected %s not disposed, got %d", key, d)
		}
	}
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("new-%d", i)
		if got := initCount[key]; got != 1 {
			t.Fatalf("expected %s initialized once after index rebuild, got %d", key, got)
		}
	}
	rootScope := *tv.View.scopes.at(1)
	if len(rootScope.uses) != 11 || len(rootScope.motions) != 11 {
		t.Fatalf("expected 11 live uses and motions after swap, got uses=%d motions=%d", len(rootScope.uses), len(rootScope.motions))
	}
	if len(rootScope.useIndex) != 11 || len(rootScope.motionIndex) != 11 {
		t.Fatalf("expected rebuilt indices len=11, got useIndex=%d motionIndex=%d", len(rootScope.useIndex), len(rootScope.motionIndex))
	}
}

func TestRichTextToPlainTextReuseClearsSpans(t *testing.T) {
	t.Parallel()
	useRich := NewState(true)

	tv, err := NewTestView(func(c *Ctx) {
		rich := useRich.Get(c)
		Box(c).Fill().Bg(Hex(0x000000)).Body(func() {
			Key(c, "label", func() {
				if rich {
					RichText(c,
						TextSpan{Text: "Hello", Color: Hex(0xff0000)},
						TextSpan{Text: "World", Color: Hex(0x00ff00)},
					).FontSize(20)
				} else {
					Text(c, "HelloWorld", text.Style{Size: 20}).Fg(Hex(0xffffff))
				}
			})
		})
	}, TestViewOptions{Width: 180, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	textID := NodeID(0)
	for i := 1; i < tv.View.nodes.len(); i++ {
		if tv.View.nodes.at(int(i)).isAlive() && tv.View.nodes.at(int(i)).kind == nodeText {
			textID = NodeID(i)
			break
		}
	}
	if textID == 0 {
		t.Fatal("expected label NodeID")
	}
	ct := tv.View.coldTexts.at(int(tv.View.nodes.at(int(textID)).coldText))
	if ex := tv.View.coldTextExtraOf(ct); ex == nil || len(ex.spans) != 2 {
		t.Fatalf("expected 2 RichText spans initially")
	}

	useRich.Set(false)
	tv.StepFrame(16 * time.Millisecond)

	if ex := tv.View.coldTextExtraOf(ct); ex != nil && len(ex.spans) != 0 {
		t.Fatalf("expected plain Text reuse to clear RichText spans, got %d spans", len(ex.spans))
	}
}

func TestUncontrolledScrollPreservesOffsetOnSnapChange(t *testing.T) {
	t.Parallel()
	snap := NewState([]float32{0, 60, 120})
	var scrollID NodeID

	tv, err := NewTestView(func(c *Ctx) {
		pts := snap.Get(c)
		h := Col(c).Size(Px(120), Px(80)).Scroll(ScrollOpts{
			Axes:        ScrollVertical,
			SnapPointsY: pts,
		}).Body(func() {
			Box(c).Size(Px(120), Px(240)).Bg(Hex(0x1e293b))
		})
		scrollID = h.id
	}, TestViewOptions{Width: 120, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	const frameDT = 16 * time.Millisecond
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 40, Y: 40, DY: 60, Precise: true, ScrollPhase: input.ScrollPhaseBegan, Timestamp: frameDT, RefreshPeriod: frameDT})
	tv.StepFrame(frameDT)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 40, Y: 40, DY: 0, Precise: true, ScrollPhase: input.ScrollPhaseEnded, Timestamp: 2 * frameDT, RefreshPeriod: frameDT})
	tv.Settle(30)

	_, beforeY := tv.View.nodeScrollOffset(scrollID)
	if beforeY < 45 {
		t.Fatalf("expected uncontrolled scroll offset around 60 before snap change, got %.2f", beforeY)
	}

	snap.Set([]float32{0, 60, 120, 180})
	tv.StepFrame(frameDT)
	_, afterY := tv.View.nodeScrollOffset(scrollID)
	assertNear(t, "uncontrolled scroll Y after snap change", afterY, beforeY)
}

func TestScrollCleanupZeroesExprIDs(t *testing.T) {
	t.Parallel()
	visible := NewState(true)
	st := NewScrollState()
	var scrollNodeID NodeID

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(120), Px(120)).Body(func() {
			h := Col(c).Size(Px(120), Px(80))
			if !visible.Get(c) {
				h = h.Collapsed()
			}
			h = h.Scroll(ScrollOpts{State: st, Axes: ScrollVertical}).
				Body(func() {
					Box(c).Size(Px(120), Px(240)).Bg(Hex(0x334155))
				})
			scrollNodeID = h.id
			Box(c).Pos(0, 0).Size(Px(10), Px(10)).BindTranslateY(st.ProgressY(c).Mul(c, 40)).Bg(Hex(0x38bdf8))
		})
	}, TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	cl := tv.View.coldLayouts.at(int(tv.View.nodes.at(int(scrollNodeID)).coldLayout))
	cs := &tv.View.coldScrolls[cl.scrollIdx]
	if cs.offsetYExpr == 0 || cs.progressYRawExpr == 0 || cs.progressYExpr == 0 {
		t.Fatalf("expected scroll Y ExprIDs allocated initially")
	}

	for range 3 {
		visible.Set(false)
		tv.StepFrame(16 * time.Millisecond)
		if cs.offsetYExpr != 0 || cs.progressYRawExpr != 0 || cs.progressYExpr != 0 {
			t.Fatalf("expected cleanupScrollLayer to zero all ExprIDs, got offset=%d raw=%d prog=%d",
				cs.offsetYExpr, cs.progressYRawExpr, cs.progressYExpr)
		}
		visible.Set(true)
		tv.StepFrame(16 * time.Millisecond)
		if cs.offsetYExpr == 0 || cs.progressYRawExpr == 0 || cs.progressYExpr == 0 {
			t.Fatalf("expected scroll Y ExprIDs re-allocated cleanly when shown again")
		}
	}
}

func TestDirectChildStickySpansScrollContent(t *testing.T) {
	t.Parallel()
	st := NewScrollState()

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(100), Px(100)).Bg(Hex(0x000000)).
			Scroll(ScrollOpts{State: st, Axes: ScrollVertical}).
			Body(func() {
				// Direct child of Scroll container (parent == scrollID): contentH is 300.
				Box(c).Size(Px(100), Px(20)).Bg(Hex(0x0000ff)).Sticky(StickyTop(0))
				Box(c).Size(Px(100), Px(280)).Bg(Hex(0x00ff00))
			})
	}, TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	// Scroll to 150 (> viewport height 100): direct child sticky header must remain pinned at Y=0..20.
	st.ScrollTo(0, 150)
	tv.StepFrame(16 * time.Millisecond)

	w, _, pix := tv.Readback()
	topIdx := (10*w + 20) * 4
	if pix[topIdx+2] < 240 || pix[topIdx+1] > 15 {
		t.Fatalf("expected direct-child sticky header pinned blue at (20,10) after scroll=150, got rgba=(%d,%d,%d,%d)",
			pix[topIdx], pix[topIdx+1], pix[topIdx+2], pix[topIdx+3])
	}
	bodyIdx := (40*w + 20) * 4
	if pix[bodyIdx+1] < 240 {
		t.Fatalf("expected green body below sticky header at (20,40), got rgba=(%d,%d,%d,%d)",
			pix[bodyIdx], pix[bodyIdx+1], pix[bodyIdx+2], pix[bodyIdx+3])
	}
}

func TestAnchorToTracksGPUScrollOnDirtyMotion(t *testing.T) {
	t.Parallel()
	st := NewScrollState()

	tv, err := NewTestView(func(c *Ctx) {
		targetRef := UseRef(c)
		ZStack(c).Size(Px(160), Px(160)).Bg(Hex(0x000000)).Body(func() {
			Col(c).Size(Px(100), Px(160)).
				Scroll(ScrollOpts{State: st, Axes: ScrollVertical}).
				Body(func() {
					Box(c).Size(Px(100), Px(60)).Bg(Hex(0x111111))
					Box(c).Ref(targetRef).Size(Px(40), Px(20)).Bg(Hex(0x0000ff))
					Box(c).Size(Px(100), Px(200)).Bg(Hex(0x111111))
				})
			Box(c).Size(Px(20), Px(20)).Bg(Hex(0xff0000)).
				AnchorTo(targetRef, AnchorOpts{Side: AnchorRight, Align: AnchorStart, Offset: 4})
		})
	}, TestViewOptions{Width: 160, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	px := func(x, y int) [4]byte {
		w, _, rgba := tv.Readback()
		off := (y*w + x) * 4
		return [4]byte{rgba[off], rgba[off+1], rgba[off+2], rgba[off+3]}
	}
	// Target starts at Y=60..80, X=0..40; popover starts at X=44..64, Y=60..80.
	if got := px(54, 70); got[0] < 240 {
		t.Fatalf("expected red popover initially at (54,70), got %v", got)
	}

	genBefore := tv.View.layoutGen
	st.ScrollTo(0, 40)
	tv.StepFrame(16 * time.Millisecond)

	if tv.View.layoutGen != genBefore {
		t.Fatalf("expected 0 Go relayouts on ScrollTo DirtyMotion frame, layoutGen %d -> %d", genBefore, tv.View.layoutGen)
	}
	// After scrolling Y by 40, target moves to Y=20..40 and popover must follow to Y=20..40.
	if got := px(54, 30); got[0] < 240 {
		t.Fatalf("expected red popover to track scrolled target to (54,30), got %v", got)
	}
	if got := px(54, 70); got[0] > 20 {
		t.Fatalf("expected old popover position (54,70) cleared after scroll, got %v", got)
	}
}

func TestNestedResponsiveSettlesInOneFrame(t *testing.T) {
	t.Parallel()
	var innerW, innerH float32
	var innerBuilds int

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(200), Px(100)).Body(func() {
			Responsive(c, func(c *Ctx, ow, oh float32) {
				if ow <= 0 || oh <= 0 {
					return
				}
				Box(c).Size(Px(ow-40), Px(oh-20)).Body(func() {
					Responsive(c, func(c *Ctx, iw, ih float32) {
						innerBuilds++
						innerW, innerH = iw, ih
						Box(c).Fill().Bg(Hex(0x22c55e))
					})
				})
			})
		})
	}, TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Single frame 0 must settle both outer and nested inner Responsive cleanly.
	tv.StepFrame(0)
	assertNear(t, "nested inner Responsive width", innerW, 160)
	assertNear(t, "nested inner Responsive height", innerH, 80)
	if innerBuilds == 0 {
		t.Fatal("expected inner Responsive to build in frame 0")
	}
}

func TestScrollStateOffsetXAndProgressX(t *testing.T) {
	t.Parallel()
	st := NewScrollState()

	tv, err := NewTestView(func(c *Ctx) {
		ZStack(c).Size(Px(100), Px(60)).Bg(Hex(0x000000)).Body(func() {
			Row(c).Size(Px(100), Px(60)).
				Scroll(ScrollOpts{State: st, Axes: ScrollHorizontal}).
				Body(func() {
					Box(c).Size(Px(300), Px(60)).Bg(Hex(0x1e293b))
				})
			// Knob moves X from 0 -> 80 via ProgressX (maxX = 200), while second indicator uses OffsetX*0.25.
			Box(c).Pos(0, 10).Size(Px(10), Px(10)).
				BindTranslateX(st.ProgressX(c).Mul(c, 80)).Bg(Hex(0xff0000))
			Box(c).Pos(0, 35).Size(Px(10), Px(10)).
				BindTranslateX(st.OffsetX(c).Mul(c, 0.25)).Bg(Hex(0x00ff00))
		})
	}, TestViewOptions{Width: 100, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	genBefore := tv.View.layoutGen

	// Scroll halfway horizontally (100 of 200 maxX): ProgressX=0.5 -> x=40, OffsetX*0.25 -> x=25.
	st.ScrollTo(100, 0)
	tv.StepFrame(16 * time.Millisecond)
	if tv.View.layoutGen != genBefore {
		t.Fatalf("expected 0 Go relayouts driving ProgressX/OffsetX, layoutGen %d -> %d", genBefore, tv.View.layoutGen)
	}

	w, _, pix := tv.Readback()
	progIdx := (15*w + 45) * 4
	if pix[progIdx] < 240 {
		t.Fatalf("expected red ProgressX knob centered near x=45, y=15, got rgba=(%d,%d,%d,%d)",
			pix[progIdx], pix[progIdx+1], pix[progIdx+2], pix[progIdx+3])
	}
	offIdx := (40*w + 30) * 4
	if pix[offIdx+1] < 240 {
		t.Fatalf("expected green OffsetX knob centered near x=30, y=40, got rgba=(%d,%d,%d,%d)",
			pix[offIdx], pix[offIdx+1], pix[offIdx+2], pix[offIdx+3])
	}
}

func TestLongSessionChurnZeroLeaks(t *testing.T) {
	t.Parallel()
	showInner := NewState(true)
	scrollSt := NewScrollState()
	grad := LinearGradient(90, ColorStop(0, Hex(0x38bdf8)), ColorStop(1, Hex(0x6366f1)))

	tv, err := NewTestView(func(c *Ctx) {
		on := showInner.Get(c)
		// Persistent outer Grid ensures v.liveGrids stays > 0 so gridTracks compaction is exercised.
		Grid(c).GridCols(TrackFr(1), TrackFr(1)).GridRows(TrackFr(1)).Size(Px(240), Px(160)).Body(func() {
			Box(c).Bg(Hex(0x0f172a))
			if on {
				Key(c, "churn", func() {
					Box(c).Body(func() {
						Task(c, "churn-task", func(ctx context.Context) {
							<-ctx.Done()
						})
						Presence(c, true, TransitionSpec{Duration: 0}, func(c *Ctx, _ PresenceState) {
							Col(c).Size(Px(120), Px(100)).
								BgBrush(grad).
								BackdropFilters(FilterBlur(8)).
								Shadow(Shadow{Blur: 4, Color: RGBA(0, 0, 0, 0.5)}).
								Scroll(ScrollOpts{State: scrollSt, Axes: ScrollVertical}).
								Body(func() {
									Box(c).Size(Px(120), Px(20)).Sticky(StickyTop(0))
									Grid(c).
										GridCols(TrackFixed(40), TrackFr(1)).GridRows(TrackFixed(20), TrackFixed(20)).
										Body(func() {
											Box(c).Size(Px(40), Px(20))
											Box(c).Size(Px(40), Px(20))
										})
								})
						})
						Portal(c, PortalOpts{Modal: false}).Size(Px(60), Px(30)).Bg(Hex(0x1e293b))
					})
				})
			}
		})
	}, TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	cycles := 1000
	for i := range cycles {
		showInner.Set(i%2 == 1)
		tv.StepFrame(16 * time.Millisecond)
	}
	showInner.Set(false)
	tv.StepFrame(16 * time.Millisecond)

	tv.View.TrimMemory(gpu.ResidencyTier1B)
	tv.View.TrimMemory(gpu.ResidencyLowMemory)

	v := tv.View
	if len(v.gridTracks) > 8 || cap(v.gridTracks) > 64 {
		t.Fatalf("gridTracks leaked after %d churn cycles: len=%d cap=%d", cycles, len(v.gridTracks), cap(v.gridTracks))
	}
	if len(v.coldGrids) > 4 {
		t.Fatalf("coldGrids not trimmed: len=%d", len(v.coldGrids))
	}
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer waitCancel()
	if err := tv.View.WaitTasks(waitCtx); err != nil {
		t.Fatalf("WaitTasks: %v", err)
	}
	if n := v.ActiveTasks(); n != 0 {
		t.Fatalf("expected 0 active tasks after unmount, got %d", n)
	}
	liveFilters := len(v.coldFilters) - 1 - len(v.freeFilters)
	if liveFilters != 0 {
		t.Fatalf("expected 0 live coldFilters, got %d", liveFilters)
	}
	liveBrushes := len(v.brushSlots) - 1 - len(v.freeBrushSlots)
	if liveBrushes != 0 {
		t.Fatalf("expected 0 live brushSlots, got %d", liveBrushes)
	}
	liveShadows := v.coldShadows.len() - 1 - len(v.freeShadows)
	if liveShadows != 0 {
		t.Fatalf("expected 0 live coldShadows, got %d", liveShadows)
	}
	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity after churn & TrimMemory: %v", err)
	}
}

func TestIdleZeroWakeupsAtRest(t *testing.T) {
	t.Parallel()
	everyActive := NewState(true)
	presenceShown := NewState(true)
	scrollSt := NewScrollState()
	var afterDone atomic.Bool

	tv, err := NewTestView(func(c *Ctx) {
		ev := everyActive.Get(c)
		sh := presenceShown.Get(c)
		Box(c).Size(Px(160), Px(160)).Bg(Hex(0x000000)).Body(func() {
			x := Spring(c, 40, motion.SpringSpec{Stiffness: 180, Damping: 20})
			Col(c).Size(Px(160), Px(100)).Pos(x.Value(), 0).
				Scroll(ScrollOpts{State: scrollSt, Axes: ScrollVertical}).
				Body(func() {
					Box(c).Size(Px(160), Px(300)).Bg(Hex(0x1e293b))
				})
			After(c, true, 0, func() {
				afterDone.Store(true)
			})
			Every(c, ev, 16*time.Millisecond, func() {
				everyActive.Set(false)
			})
			Presence(c, sh, TransitionSpec{Duration: 32 * time.Millisecond}, func(c *Ctx, _ PresenceState) {
				Box(c).Size(Px(40), Px(40)).Bg(Hex(0x22c55e))
			})
			Task(c, "quick-task", func(ctx context.Context) {
				// Completes immediately without calling State updates in loop.
			})
		})
	}, TestViewOptions{Width: 160, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	scrollSt.ApplyScroll(0, 80, input.ScrollPhaseEnded, true, 0.016)
	tv.StepFrame(16 * time.Millisecond)
	presenceShown.Set(false)
	tv.Settle(120)
	// Give After(0) / Every / Presence exit a couple extra ticks if needed, then verify settle.
	for range 5 {
		tv.StepFrame(16 * time.Millisecond)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := tv.View.WaitTasks(waitCtx); err != nil {
		t.Fatalf("WaitTasks: %v", err)
	}

	tv.Harness.Surface.SetResidency(gpu.ResidencyTier1B)
	tv.StepFrame(16 * time.Millisecond)

	mot := tv.Harness.Surface.Motion()
	if mot.ActiveCount() != 0 || mot.PendingSettleCount() != 0 {
		t.Fatalf("expected 0 active/pending motion tracks at rest, got active=%d pending=%d", mot.ActiveCount(), mot.PendingSettleCount())
	}
	if n := tv.View.ActiveTasks(); n != 0 {
		t.Fatalf("expected 0 active tasks at rest, got %d", n)
	}
	if !afterDone.Load() {
		t.Fatal("expected After(0) callback to have fired and settled")
	}

	// Strictly 0 frames rendered across 10 subsequent idle ticks!
	for i := range 10 {
		if rendered := tv.StepFrame(16 * time.Millisecond); rendered {
			t.Fatalf("unexpected frame wakeup at idle tick %d", i)
		}
	}
}
