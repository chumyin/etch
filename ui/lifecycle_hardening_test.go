package ui

import (
	"fmt"
	"testing"
	"time"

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
				_ = Use(c.KeyStr(key), func() testUseDisposer {
					initCount[key]++
					return testUseDisposer{key: key, val: i, disposed: disposedCount}
				})
				_ = Spring(c.KeyStr("m-"+key), float32(i), motion.SpringSpec{Stiffness: 180, Damping: 20})
			}
			if !isSwapped {
				for i := 0; i < 3; i++ {
					key := fmt.Sprintf("old-%d", i)
					_ = Use(c.KeyStr(key), func() testUseDisposer {
						initCount[key]++
						return testUseDisposer{key: key, val: i, disposed: disposedCount}
					})
					_ = Spring(c.KeyStr("m-"+key), float32(i), motion.SpringSpec{Stiffness: 180, Damping: 20})
				}
			} else {
				for i := 0; i < 4; i++ {
					key := fmt.Sprintf("new-%d", i)
					_ = Use(c.KeyStr(key), func() testUseDisposer {
						initCount[key]++
						return testUseDisposer{key: key, val: i, disposed: disposedCount}
					})
					_ = Spring(c.KeyStr("m-"+key), float32(i), motion.SpringSpec{Stiffness: 180, Damping: 20})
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
	rootScope := tv.View.scopes[1]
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
			k := c.KeyStr("label")
			if rich {
				RichText(k,
					TextSpan{Text: "Hello", Color: Hex(0xff0000)},
					TextSpan{Text: "World", Color: Hex(0x00ff00)},
				).FontSize(20)
			} else {
				Text(k, "HelloWorld", text.Style{Size: 20}).Fg(Hex(0xffffff))
			}
		})
	}, TestViewOptions{Width: 180, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	textID := NodeID(0)
	for i := 1; i < len(tv.View.nodes); i++ {
		if tv.View.nodes[i].isAlive() && tv.View.nodes[i].kind == nodeText {
			textID = NodeID(i)
			break
		}
	}
	if textID == 0 {
		t.Fatal("expected label NodeID")
	}
	ct := &tv.View.coldTexts[tv.View.nodes[textID].coldText]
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
		h := Col(c.KeyStr("unc")).Size(Px(120), Px(80)).Scroll(ScrollOpts{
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
		vis := VisibilityVisible
		if !visible.Get(c) {
			vis = VisibilityCollapsed
		}
		Box(c).Size(Px(120), Px(120)).Body(func() {
			h := Col(c.KeyStr("sc")).Size(Px(120), Px(80)).Visibility(vis).
				ScrollState(st, ScrollOpts{Axes: ScrollVertical}).
				Body(func() {
					Box(c).Size(Px(120), Px(240)).Bg(Hex(0x334155))
				})
			scrollNodeID = h.id
			Box(c.KeyStr("bar")).Pos(0, 0).Size(Px(10), Px(10)).TranslateY(st.ProgressY(c).Mul(c, 40)).Bg(Hex(0x38bdf8))
		})
	}, TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	cl := &tv.View.coldLayouts[tv.View.nodes[scrollNodeID].coldLayout]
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
