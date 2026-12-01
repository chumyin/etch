package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
)

func testAbsRect(v *View, id NodeID) [4]float32 {
	var ax, ay float32
	w, h := v.nodes[id].rect[2], v.nodes[id].rect[3]
	for cur := id; cur != 0; cur = v.nodes[cur].parent {
		ax += v.nodes[cur].rect[0]
		ay += v.nodes[cur].rect[1]
	}
	return [4]float32{ax, ay, w, h}
}

func assertNear(t *testing.T, label string, got, want float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > 0.5 {
		t.Fatalf("%s: got %.2f, want %.2f", label, got, want)
	}
}

func TestSolverBorderBoxPctAspectAndFreezeLoop(t *testing.T) {
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(400), Px(300)).Body(func() {
			// Border-box with thick asymmetric border + padding on fixed container.
			Row(c).Size(Px(200), Px(80)).Border(Border{Width: 6, Sides: [4]float32{4, 8, 12, 16}, Color: RGBA(1, 1, 1, 1)}).Pad(PadTRBL(2, 4, 6, 8)).Body(func() {
				Box(c).Fill()
			})
			// Double-percent regression check inside Wrap: 50% of 400 = 200.
			Wrap(c).W(Px(400)).H(Hug).Body(func() {
				Box(c).W(Pct(0.5)).H(Px(20))
				Box(c).W(Pct(0.5)).H(Px(20))
			})
			// Freeze-loop surplus: Row 300px wide, A capped at MaxW 60, B & C split remaining 240 -> 120 each.
			Row(c).Size(Px(300), Px(30)).Body(func() {
				Box(c).W(Flex(1)).H(Px(20)).MaxW(Px(60))
				Box(c).W(Flex(1)).H(Px(20))
				Box(c).W(Flex(1)).H(Px(20))
			})
			// Freeze-loop deficit shrink: Row 100px wide, A=80 min 70 (shrink 1), B=80 min 10 (shrink 1) -> deficit 60 split 30/30 -> 50 clipped to 70, remaining 50 cut -> B=30.
			Row(c).Size(Px(100), Px(30)).Body(func() {
				Box(c).Size(Px(80), Px(20)).MinW(Px(70)).Shrink(1)
				Box(c).Size(Px(80), Px(20)).MinW(Px(10)).Shrink(1)
			})
			// Aspect ratio: fixed width 90, aspect 1.5 -> height 60.
			Box(c).W(Px(90)).H(Hug).Aspect(1.5)
		})
	}, TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	rootCol := v.nodes[v.rootNode].firstChild
	r1 := v.nodes[rootCol].firstChild
	r1Child := v.nodes[r1].firstChild
	assertNear(t, "borderBox parent W", v.nodes[r1].rect[2], 200)
	assertNear(t, "borderBox child X (16+8)", v.nodes[r1Child].rect[0], 24)
	assertNear(t, "borderBox child Y (4+2)", v.nodes[r1Child].rect[1], 6)
	assertNear(t, "borderBox child W (200-24-12)", v.nodes[r1Child].rect[2], 164)
	assertNear(t, "borderBox child H (80-6-18)", v.nodes[r1Child].rect[3], 56)

	wrapRow := v.nodes[r1].nextSibling
	w1 := v.nodes[wrapRow].firstChild
	w2 := v.nodes[w1].nextSibling
	assertNear(t, "wrap Pct(0.5) W1", v.nodes[w1].rect[2], 200)
	assertNear(t, "wrap Pct(0.5) X2", v.nodes[w2].rect[0], 200)
	assertNear(t, "wrap Pct(0.5) W2", v.nodes[w2].rect[2], 200)
	assertNear(t, "wrap 1-line H", v.nodes[wrapRow].rect[3], 20)

	surplusRow := v.nodes[wrapRow].nextSibling
	sA := v.nodes[surplusRow].firstChild
	sB := v.nodes[sA].nextSibling
	sC := v.nodes[sB].nextSibling
	assertNear(t, "surplus frozen MaxW", v.nodes[sA].rect[2], 60)
	assertNear(t, "surplus redistributed B", v.nodes[sB].rect[2], 120)
	assertNear(t, "surplus redistributed C", v.nodes[sC].rect[2], 120)

	shrinkRow := v.nodes[surplusRow].nextSibling
	shA := v.nodes[shrinkRow].firstChild
	shB := v.nodes[shA].nextSibling
	assertNear(t, "shrink frozen MinW", v.nodes[shA].rect[2], 70)
	assertNear(t, "shrink redistributed B", v.nodes[shB].rect[2], 30)

	aspectBox := v.nodes[shrinkRow].nextSibling
	assertNear(t, "aspect W", v.nodes[aspectBox].rect[2], 90)
	assertNear(t, "aspect H (90/1.5)", v.nodes[aspectBox].rect[3], 60)
}

func TestSolverBaselineNestedAndMeasureCacheDepth20(t *testing.T) {
	// 20-deep nested Hug Row/Col tree must NOT trigger O(2^D) layout blowup.
	start := time.Now()
	tv, err := NewTestView(func(c *Ctx) {
		var build func(depth int)
		build = func(depth int) {
			if depth == 0 {
				Box(c).Size(Px(10), Px(10))
				return
			}
			if depth%2 == 0 {
				Row(c).Size(Hug, Hug).Body(func() { build(depth - 1) })
			} else {
				Col(c).Size(Hug, Hug).Body(func() { build(depth - 1) })
			}
		}
		build(20)
	}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	tv.StepFrame(0)
	elapsed := time.Since(start)
	defer tv.Close()
	if elapsed > 200*time.Millisecond {
		t.Fatalf("20-deep Hug tree layout took %v (expected < 5ms for O(N) cache)", elapsed)
	}

	// Verify baseline alignment across mixed font sizes and nested padded Box.
	tvBase, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(300), Hug).Align(AlignStart, AlignBaseline).Body(func() {
			Text(c, "Small", text.Style{Size: 12}).Fg(RGBA(1, 1, 1, 1))
			Text(c, "Large", text.Style{Size: 28}).Fg(RGBA(1, 1, 1, 1))
			Box(c).Size(Hug, Hug).Pad(PadAll(12)).Body(func() {
				Text(c, "Boxed", text.Style{Size: 14}).Fg(RGBA(1, 1, 1, 1))
			})
		})
	}, TestViewOptions{Width: 300, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView baseline: %v", err)
	}
	defer tvBase.Close()
	tvBase.StepFrame(0)

	vb := tvBase.View
	row := vb.nodes[vb.rootNode].firstChild
	tSmall := vb.nodes[row].firstChild
	tLarge := vb.nodes[tSmall].nextSibling
	boxNode := vb.nodes[tLarge].nextSibling
	tBoxed := vb.nodes[boxNode].firstChild

	bSmall := vb.nodes[tSmall].rect[1] + vb.nodeBaseline(tSmall)
	bLarge := vb.nodes[tLarge].rect[1] + vb.nodeBaseline(tLarge)
	bBoxed := vb.nodes[boxNode].rect[1] + vb.nodes[tBoxed].rect[1] + vb.nodeBaseline(tBoxed)
	assertNear(t, "baseline small vs large", bSmall, bLarge)
	assertNear(t, "baseline boxed vs large", bBoxed, bLarge)
}

func TestSolverRelayoutBoundaryIsolationAndRTLFlip(t *testing.T) {
	label := NewState("init")
	tv, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(400), Px(200)).Body(func() {
			// Fixed-size container is an automatic RelayoutBoundary.
			Box(c).Size(Px(120), Px(40)).RelayoutBoundary().Body(func() {
				TextState(c, label, text.Style{Size: 14}).Fg(RGBA(1, 1, 1, 1))
			})
			Col(c).Size(Px(200), Px(200)).Body(func() {
				for i := range 1000 {
					c.KeyInt(i)
					Box(c).Size(Px(20), Px(1))
				}
			})
		})
	}, TestViewOptions{Width: 400, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	rootRow := v.nodes[v.rootNode].firstChild
	sibCol := v.nodes[rootRow].nextSibling
	_ = sibCol
	genBefore := v.layoutGen
	firstSib := v.nodes[v.nodes[v.nodes[rootRow].firstChild].nextSibling].firstChild
	sibGenBefore := v.coldLayouts[v.nodes[firstSib].coldLayout].cache[1].gen

	label.Set("updated-text")
	tv.StepFrame(16 * time.Millisecond)

	if v.layoutGen <= genBefore {
		t.Fatalf("expected layoutGen to advance")
	}
	// Sibling list must NOT have been re-laid-out during boundary-isolated relayout!
	sibGenAfter := v.coldLayouts[v.nodes[firstSib].coldLayout].cache[1].gen
	if sibGenAfter != sibGenBefore {
		t.Fatalf("relayout leaked past boundary: sib cache gen changed from %d to %d", sibGenBefore, sibGenAfter)
	}

	// Verify RTL flip swaps horizontal positions and re-flips back cleanly.
	tvRTL, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(200), Px(40)).Body(func() {
			Box(c).Size(Px(40), Px(20))
			Box(c).Size(Px(60), Px(20))
			Row(c).Dir(DirLTR).Size(Px(80), Px(20)).Body(func() {
				Box(c).Size(Px(20), Px(10))
				Box(c).Size(Px(30), Px(10))
			})
		})
	}, TestViewOptions{Width: 200, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView RTL: %v", err)
	}
	defer tvRTL.Close()
	tvRTL.StepFrame(0)

	vr := tvRTL.View
	r := vr.nodes[vr.rootNode].firstChild
	a := vr.nodes[r].firstChild
	b := vr.nodes[a].nextSibling
	assertNear(t, "LTR child A x", vr.nodes[a].rect[0], 0)
	assertNear(t, "LTR child B x", vr.nodes[b].rect[0], 40)

	tvRTL.SetEnv(geom.Env{RightToLeft: true}, geom.EnvRightToLeft)
	tvRTL.StepFrame(16 * time.Millisecond)
	r = vr.nodes[vr.rootNode].firstChild
	a = vr.nodes[r].firstChild
	b = vr.nodes[a].nextSibling
	forcedLTR := vr.nodes[b].nextSibling
	la := vr.nodes[forcedLTR].firstChild
	lb := vr.nodes[la].nextSibling
	assertNear(t, "RTL child A x (200-40)", vr.nodes[a].rect[0], 160)
	assertNear(t, "RTL child B x (200-40-60)", vr.nodes[b].rect[0], 100)
	assertNear(t, fmt.Sprintf("forced DirLTR inside RTL child 0"), vr.nodes[la].rect[0], 0)
	assertNear(t, fmt.Sprintf("forced DirLTR inside RTL child 1"), vr.nodes[lb].rect[0], 20)

	tvRTL.SetEnv(geom.Env{RightToLeft: false}, geom.EnvRightToLeft)
	tvRTL.StepFrame(16 * time.Millisecond)
	assertNear(t, "restored LTR child A x", vr.nodes[a].rect[0], 0)
}
