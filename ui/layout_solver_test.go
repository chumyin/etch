package ui

import (
	"fmt"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"math"
	"testing"
	"time"
)

func testAbsRect(v *View, id NodeID) [4]float32 {
	var ax, ay float32
	w, h := v.nodes.at(int(id)).rect[2], v.nodes.at(int(id)).rect[3]
	for cur := id; cur != 0; cur = v.nodes.at(int(cur)).parent {
		ax += v.nodes.at(int(cur)).rect[0]
		ay += v.nodes.at(int(cur)).rect[1]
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
	t.Parallel()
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
	rootCol := v.nodes.at(int(v.rootNode)).firstChild
	r1 := v.nodes.at(int(rootCol)).firstChild
	r1Child := v.nodes.at(int(r1)).firstChild
	assertNear(t, "borderBox parent W", v.nodes.at(int(r1)).rect[2], 200)
	assertNear(t, "borderBox child X (16+8)", v.nodes.at(int(r1Child)).rect[0], 24)
	assertNear(t, "borderBox child Y (4+2)", v.nodes.at(int(r1Child)).rect[1], 6)
	assertNear(t, "borderBox child W (200-24-12)", v.nodes.at(int(r1Child)).rect[2], 164)
	assertNear(t, "borderBox child H (80-6-18)", v.nodes.at(int(r1Child)).rect[3], 56)

	wrapRow := v.nodes.at(int(r1)).nextSibling
	w1 := v.nodes.at(int(wrapRow)).firstChild
	w2 := v.nodes.at(int(w1)).nextSibling
	assertNear(t, "wrap Pct(0.5) W1", v.nodes.at(int(w1)).rect[2], 200)
	assertNear(t, "wrap Pct(0.5) X2", v.nodes.at(int(w2)).rect[0], 200)
	assertNear(t, "wrap Pct(0.5) W2", v.nodes.at(int(w2)).rect[2], 200)
	assertNear(t, "wrap 1-line H", v.nodes.at(int(wrapRow)).rect[3], 20)

	surplusRow := v.nodes.at(int(wrapRow)).nextSibling
	sA := v.nodes.at(int(surplusRow)).firstChild
	sB := v.nodes.at(int(sA)).nextSibling
	sC := v.nodes.at(int(sB)).nextSibling
	assertNear(t, "surplus frozen MaxW", v.nodes.at(int(sA)).rect[2], 60)
	assertNear(t, "surplus redistributed B", v.nodes.at(int(sB)).rect[2], 120)
	assertNear(t, "surplus redistributed C", v.nodes.at(int(sC)).rect[2], 120)

	shrinkRow := v.nodes.at(int(surplusRow)).nextSibling
	shA := v.nodes.at(int(shrinkRow)).firstChild
	shB := v.nodes.at(int(shA)).nextSibling
	assertNear(t, "shrink frozen MinW", v.nodes.at(int(shA)).rect[2], 70)
	assertNear(t, "shrink redistributed B", v.nodes.at(int(shB)).rect[2], 30)

	aspectBox := v.nodes.at(int(shrinkRow)).nextSibling
	assertNear(t, "aspect W", v.nodes.at(int(aspectBox)).rect[2], 90)
	assertNear(t, "aspect H (90/1.5)", v.nodes.at(int(aspectBox)).rect[3], 60)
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
	row := vb.nodes.at(int(vb.rootNode)).firstChild
	tSmall := vb.nodes.at(int(row)).firstChild
	tLarge := vb.nodes.at(int(tSmall)).nextSibling
	boxNode := vb.nodes.at(int(tLarge)).nextSibling
	tBoxed := vb.nodes.at(int(boxNode)).firstChild

	bSmall := vb.nodes.at(int(tSmall)).rect[1] + vb.nodeBaseline(tSmall)
	bLarge := vb.nodes.at(int(tLarge)).rect[1] + vb.nodeBaseline(tLarge)
	bBoxed := vb.nodes.at(int(boxNode)).rect[1] + vb.nodes.at(int(tBoxed)).rect[1] + vb.nodeBaseline(tBoxed)
	assertNear(t, "baseline small vs large", bSmall, bLarge)
	assertNear(t, "baseline boxed vs large", bBoxed, bLarge)
}

func TestSolverRelayoutBoundaryIsolationAndRTLFlip(t *testing.T) {
	t.Parallel()
	label := NewState("init")
	tv, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(400), Px(200)).Body(func() {
			// Fixed-size container is an automatic RelayoutBoundary.
			Box(c).Size(Px(120), Px(40)).RelayoutBoundary().Body(func() {
				TextState(c, label, text.Style{Size: 14}).Fg(RGBA(1, 1, 1, 1))
			})
			Col(c).Size(Px(200), Px(200)).Body(func() {
				for i := range 1000 {
					Key(c, i, func() {
						Box(c).Size(Px(20), Px(1))
					})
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
	rootRow := v.nodes.at(int(v.rootNode)).firstChild
	sibCol := v.nodes.at(int(rootRow)).nextSibling
	_ = sibCol
	genBefore := v.layoutGen
	firstSib := v.nodes.at(int(v.nodes.at(int(v.nodes.at(int(rootRow)).firstChild)).nextSibling)).firstChild
	sibGenBefore := v.coldLayouts.at(int(v.nodes.at(int(firstSib)).coldLayout)).cacheGen

	label.Set("updated-text")
	tv.StepFrame(16 * time.Millisecond)

	if v.layoutGen <= genBefore {
		t.Fatalf("expected layoutGen to advance")
	}
	// Sibling list must NOT have been re-laid-out during boundary-isolated relayout!
	sibGenAfter := v.coldLayouts.at(int(v.nodes.at(int(firstSib)).coldLayout)).cacheGen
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
	r := vr.nodes.at(int(vr.rootNode)).firstChild
	a := vr.nodes.at(int(r)).firstChild
	b := vr.nodes.at(int(a)).nextSibling
	assertNear(t, "LTR child A x", vr.nodes.at(int(a)).rect[0], 0)
	assertNear(t, "LTR child B x", vr.nodes.at(int(b)).rect[0], 40)

	tvRTL.SetEnv(input.Env{RightToLeft: true}, input.EnvRightToLeft)
	tvRTL.StepFrame(16 * time.Millisecond)
	r = vr.nodes.at(int(vr.rootNode)).firstChild
	a = vr.nodes.at(int(r)).firstChild
	b = vr.nodes.at(int(a)).nextSibling
	forcedLTR := vr.nodes.at(int(b)).nextSibling
	la := vr.nodes.at(int(forcedLTR)).firstChild
	lb := vr.nodes.at(int(la)).nextSibling
	assertNear(t, "RTL child A x (200-40)", vr.nodes.at(int(a)).rect[0], 160)
	assertNear(t, "RTL child B x (200-40-60)", vr.nodes.at(int(b)).rect[0], 100)
	assertNear(t, fmt.Sprintf("forced DirLTR inside RTL child 0"), vr.nodes.at(int(la)).rect[0], 0)
	assertNear(t, fmt.Sprintf("forced DirLTR inside RTL child 1"), vr.nodes.at(int(lb)).rect[0], 20)

	tvRTL.SetEnv(input.Env{RightToLeft: false}, input.EnvRightToLeft)
	tvRTL.StepFrame(16 * time.Millisecond)
	assertNear(t, "restored LTR child A x", vr.nodes.at(int(a)).rect[0], 0)
}

func TestSolverInlineShrinkZeroColdAllocAndWeights(t *testing.T) {
	t.Parallel()
	tv, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(100), Px(40)).Body(func() {
			Box(c).Size(Px(60), Px(20)).Shrink(1)
			Box(c).Size(Px(60), Px(20)).Shrink(0)
			Box(c).Size(Px(60), Px(20)).Shrink(2.5)
		})
		// Empty leaf with Shrink(1) and Shrink(0) inside fixed container must not allocate coldLayout.
		Box(c).Size(Px(50), Px(10)).Shrink(1)
		Box(c).Size(Px(50), Px(10)).Shrink(0)
	}, TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	rootRow := v.nodes.at(int(v.rootNode)).firstChild
	s1 := v.nodes.at(int(rootRow)).firstChild
	s0 := v.nodes.at(int(s1)).nextSibling
	sCustom := v.nodes.at(int(s0)).nextSibling
	if v.nodes.at(int(s1)).coldLayout != 0 {
		t.Fatalf("Shrink(1) empty leaf allocated coldLayout=%d, want 0", v.nodes.at(int(s1)).coldLayout)
	}
	if v.nodes.at(int(s0)).coldLayout != 0 {
		t.Fatalf("Shrink(0) empty leaf allocated coldLayout=%d, want 0", v.nodes.at(int(s0)).coldLayout)
	}
	if v.nodes.at(int(sCustom)).coldLayout == 0 {
		t.Fatalf("Shrink(2.5) failed to allocate coldLayout")
	}

	// Row width=100, 3 items x 60 = 180 -> deficit=80.
	// Shrink weights: 1 + 0 + 2.5 = 3.5 -> s1 loses 80/3.5=22.86 -> 37.14; s0 stays 60; sCustom loses 80*2.5/3.5=57.14 -> 2.86.
	assertNear(t, "Shrink(1) width", v.nodes.at(int(s1)).rect[2], 60-80/3.5)
	assertNear(t, "Shrink(0) width", v.nodes.at(int(s0)).rect[2], 60)
	assertNear(t, "Shrink(2.5) width", v.nodes.at(int(sCustom)).rect[2], 60-80*2.5/3.5)
	if err := v.Dev().AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}

func TestSolverMeasureCacheIndependenceLRUGuards(t *testing.T) {
	t.Parallel()
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(300), Px(400)).Body(func() {
			// Wrapped text inside Hug container must re-wrap when availW shrinks below measured width.
			Text(c, "one two three four five six seven eight nine ten", text.Style{Size: 16}).Fg(RGBA(1, 1, 1, 1))
			// Wrap container must re-break lines when availW changes.
			Wrap(c).Size(Hug, Hug).Gap(4).Body(func() {
				for range 6 {
					Box(c).Size(Px(40), Px(15))
				}
			})
			// Pct child depends on availW/availH so must NOT mark indepW/indepH.
			Box(c).Size(Pct(0.5), Pct(0.25))
			// Fill child depends on availW so must NOT mark indepW.
			Box(c).W(Fill).H(Px(20))
			// Fixed child with Aspect/MinMax inside Hug container.
			Box(c).W(Px(60)).H(Hug).Aspect(2.0).MinW(Px(40)).MaxW(Px(80))
		})
	}, TestViewOptions{Width: 300, Height: 400, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	rootCol := v.nodes.at(int(v.rootNode)).firstChild
	txtNode := v.nodes.at(int(rootCol)).firstChild
	wrapNode := v.nodes.at(int(txtNode)).nextSibling
	pctNode := v.nodes.at(int(wrapNode)).nextSibling
	fillNode := v.nodes.at(int(pctNode)).nextSibling
	aspectNode := v.nodes.at(int(fillNode)).nextSibling

	// Measure at wide availW=260, then narrow availW=100, then wide again, checking 4-slot LRU returns exact dims.
	wWideT, hWideT, _ := v.measureNode(txtNode, 260, 400, false, false, false)
	wNarT, hNarT, _ := v.measureNode(txtNode, 100, 400, false, false, false)
	if !(hNarT > hWideT && wNarT < wWideT) {
		t.Fatalf("wrapped text cache mis-hit: wide=(%.1f,%.1f) narrow=(%.1f,%.1f)", wWideT, hWideT, wNarT, hNarT)
	}
	wWideT2, hWideT2, _ := v.measureNode(txtNode, 260, 400, false, false, false)
	assertNear(t, "text LRU wide W", wWideT2, wWideT)
	assertNear(t, "text LRU wide H", hWideT2, hWideT)

	wWideWr, hWideWr, _ := v.measureNode(wrapNode, 260, 400, false, false, false)
	wNarWr, hNarWr, _ := v.measureNode(wrapNode, 100, 400, false, false, false)
	if !(hNarWr > hWideWr && wNarWr <= 100) {
		t.Fatalf("wrap LRU cache mis-hit: wide=(%.1f,%.1f) narrow=(%.1f,%.1f)", wWideWr, hWideWr, wNarWr, hNarWr)
	}

	wp1, hp1, _ := v.measureNode(pctNode, 200, 100, false, false, false)
	wp2, hp2, _ := v.measureNode(pctNode, 120, 60, false, false, false)
	assertNear(t, "pct W 200", wp1, 100)
	assertNear(t, "pct H 100", hp1, 25)
	assertNear(t, "pct W 120", wp2, 60)
	assertNear(t, "pct H 60", hp2, 15)

	wf1, _, _ := v.measureNode(fillNode, 200, 100, false, false, false)
	wf2, _, _ := v.measureNode(fillNode, 90, 100, false, false, false)
	assertNear(t, "fill W 200", wf1, 200)
	assertNear(t, "fill W 90", wf2, 90)

	wa, ha, _ := v.measureNode(aspectNode, 200, 100, false, false, false)
	assertNear(t, "aspect cached W", wa, 60)
	assertNear(t, "aspect cached H", ha, 30)
}

func TestSolverHugLinearFastPathAndPass3SkipParity(t *testing.T) {
	t.Parallel()
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(400), Px(400)).Gap(4).Body(func() {
			// 1. layoutLinearHugMain fast path (AlignStart + AlignStretch) with Min/Max/Aspect.
			Row(c).Size(Hug, Hug).Gap(5).Body(func() {
				Box(c).Size(Px(30), Px(20))
				Box(c).Size(Px(40), Px(50))
				Box(c).W(Px(40)).H(Hug).Aspect(2.0).MinH(Px(15))
			})
			// 2. layoutLinearHugMain with mid-loop AlignSelf triggering backfill!
			Row(c).Size(Hug, Hug).Align(AlignStart, AlignStart).Body(func() {
				Box(c).Size(Px(20), Px(10))
				Box(c).Size(Px(20), Px(60))
				Box(c).Size(Px(20), Px(20)).AlignSelf(AlignCenter)
				Box(c).Size(Px(20), Px(20)).AlignSelf(AlignEnd)
			})
			// 3. layoutLinearHugMain RTL + AlignBaseline.
			Row(c).Dir(DirRTL).Size(Hug, Hug).Align(AlignStart, AlignBaseline).Body(func() {
				Text(c, "A", text.Style{Size: 12}).Fg(RGBA(1, 1, 1, 1))
				Text(c, "B", text.Style{Size: 24}).Fg(RGBA(1, 1, 1, 1))
			})
			// 4. Non-hug linear container exercising Pass-3 skip (AlignStart, LTR, AlignStretch).
			Row(c).Size(Px(200), Px(30)).Gap(10).Body(func() {
				Box(c).Size(Px(40), Px(20))
				Box(c).W(Flex(1)).H(Px(20))
				Box(c).Size(Px(30), Px(20))
			})
		})
	}, TestViewOptions{Width: 400, Height: 400, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	rootCol := v.nodes.at(int(v.rootNode)).firstChild

	rHug := v.nodes.at(int(rootCol)).firstChild
	assertNear(t, "hugRow W (30+5+40+5+40)", v.nodes.at(int(rHug)).rect[2], 120)
	assertNear(t, "hugRow H", v.nodes.at(int(rHug)).rect[3], 50)
	h3 := v.nodes.at(int(v.nodes.at(int(v.nodes.at(int(rHug)).firstChild)).nextSibling)).nextSibling
	assertNear(t, "hugRow aspect child H", v.nodes.at(int(h3)).rect[3], 20)

	rBackfill := v.nodes.at(int(rHug)).nextSibling
	b0 := v.nodes.at(int(rBackfill)).firstChild
	b1 := v.nodes.at(int(b0)).nextSibling
	b2 := v.nodes.at(int(b1)).nextSibling
	b3 := v.nodes.at(int(b2)).nextSibling
	assertNear(t, "backfill start Y", v.nodes.at(int(b0)).rect[1], 0)
	assertNear(t, "backfill tall H", v.nodes.at(int(b1)).rect[3], 60)
	assertNear(t, "backfill AlignSelf Center Y", v.nodes.at(int(b2)).rect[1], 20)
	assertNear(t, "backfill AlignSelf End Y", v.nodes.at(int(b3)).rect[1], 40)

	rRTL := v.nodes.at(int(rBackfill)).nextSibling
	tA := v.nodes.at(int(rRTL)).firstChild
	tB := v.nodes.at(int(tA)).nextSibling
	if !(v.nodes.at(int(tA)).rect[0] > v.nodes.at(int(tB)).rect[0]) {
		t.Fatalf("RTL hug row did not mirror: A.x=%.1f B.x=%.1f", v.nodes.at(int(tA)).rect[0], v.nodes.at(int(tB)).rect[0])
	}
	assertNear(t, "RTL hug baseline match", v.nodes.at(int(tA)).rect[1]+v.nodeBaseline(tA), v.nodes.at(int(tB)).rect[1]+v.nodeBaseline(tB))

	rFixed := v.nodes.at(int(rRTL)).nextSibling
	f0 := v.nodes.at(int(rFixed)).firstChild
	f1 := v.nodes.at(int(f0)).nextSibling
	f2 := v.nodes.at(int(f1)).nextSibling
	assertNear(t, "pass3-skip f0 X", v.nodes.at(int(f0)).rect[0], 0)
	assertNear(t, "pass3-skip f1 X", v.nodes.at(int(f1)).rect[0], 50)
	assertNear(t, "pass3-skip f1 W", v.nodes.at(int(f1)).rect[2], 110)
	assertNear(t, "pass3-skip f2 X", v.nodes.at(int(f2)).rect[0], 170)

	if err := v.Dev().AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}

func TestSolverTaffyArchetypesParity(t *testing.T) {
	t.Parallel()
	// Representative Taffy-style seeded trees exercising nested fixed, wide random,
	// deep Fill+pad, deep Pure Auto, and SuperDeep chains must pass AuditParity(0).
	buildCase := func(kind string) func(*Ctx) {
		return func(c *Ctx) {
			Row(c).Size(Px(800), Px(600)).Body(func() {
				var rec func(depth, branch int, pad float32, w, h Size)
				rec = func(depth, branch int, pad float32, w, h Size) {
					rb := Row(c).Size(w, h).Shrink(1)
					if pad > 0 {
						rb = rb.PadAll(pad)
					}
					if depth > 0 {
						rb.Body(func() {
							for range branch {
								rec(depth-1, branch, pad, w, h)
							}
						})
					}
				}
				switch kind {
				case "HugeNested":
					rec(3, 4, 0, Px(10), Px(10))
				case "DeepAuto":
					rec(5, 2, 4, Fill, Auto)
				case "DeepAutoPure":
					rec(5, 2, 4, Auto, Auto)
				case "SuperDeepPureAuto":
					var chain func(d int)
					chain = func(d int) {
						if d == 0 {
							return
						}
						Row(c).Shrink(1).PadAll(2).Body(func() {
							chain(d - 1)
						})
					}
					chain(30)
				case "WideRandom":
					for i := range 80 {
						w := Px(float32(20 + (i*17)%100))
						h := Px(float32(10 + (i*13)%40))
						if i%5 == 0 {
							w = Auto
						} else if i%7 == 0 {
							w = Pct(0.25)
						}
						Row(c).Size(w, h).Shrink(1).Body(func() {
							Box(c).Size(Px(8), Px(8))
							Box(c).Size(Auto, Px(8))
						})
					}
				}
			})
		}
	}

	for _, name := range []string{"HugeNested", "DeepAuto", "DeepAutoPure", "SuperDeepPureAuto", "WideRandom"} {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tv, err := NewTestView(buildCase(name), TestViewOptions{Width: 800, Height: 600, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView(%s): %v", name, err)
			}
			defer tv.Close()
			tv.StepFrame(0)
			if err := tv.View.Dev().AuditParity(0); err != nil {
				t.Fatalf("AuditParity(%s): %v", name, err)
			}
		})
	}
}

func TestSolverFirstFrameLazyColdMemoAndImplicitBoundary(t *testing.T) {
	t.Parallel()
	// 1. Frame-1 plain containers omit coldLayout, while Scope/Text/RelayoutBoundary/Baseline allocate it.
	tv, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(400), Px(200)).Body(func() {
			Box(c).Size(Px(80), Px(40)).Body(func() {
				Row(c).Size(Auto, Auto).Body(func() {
					Box(c).Size(Px(15), Px(15))
				})
			})
			Row(c).Size(Auto, Auto).Body(func() {
				Box(c).Size(Px(15), Px(15))
			})
			Box(c).Size(Px(80), Px(40)).RelayoutBoundary().Body(func() {
				Box(c).Size(Px(10), Px(10))
			})
			Row(c).Size(Auto, Auto).Body(func() {
				Text(c, "base", text.Style{Size: 16}).Fg(RGBA(1, 1, 1, 1))
			})
		})
	}, TestViewOptions{Width: 400, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	if v.nodes.at(int(v.rootNode)).coldLayout == 0 {
		t.Fatalf("root nodeScope should allocate coldLayout")
	}
	rootRow := v.nodes.at(int(v.rootNode)).firstChild
	plainFixed := v.nodes.at(int(rootRow)).firstChild
	plainBoxAuto := v.nodes.at(int(plainFixed)).firstChild
	measuredAuto := v.nodes.at(int(plainFixed)).nextSibling
	explicitBound := v.nodes.at(int(measuredAuto)).nextSibling
	baselineRow := v.nodes.at(int(explicitBound)).nextSibling
	txtChild := v.nodes.at(int(baselineRow)).firstChild

	if v.nodes.at(int(rootRow)).coldLayout != 0 {
		t.Fatalf("plain fixed rootRow allocated coldLayout=%d on Frame 1", v.nodes.at(int(rootRow)).coldLayout)
	}
	if v.nodes.at(int(plainFixed)).coldLayout != 0 {
		t.Fatalf("plainFixed container allocated coldLayout=%d on Frame 1", v.nodes.at(int(plainFixed)).coldLayout)
	}
	if v.nodes.at(int(plainBoxAuto)).coldLayout != 0 {
		t.Fatalf("plain Auto child inside Box allocated coldLayout=%d on Frame 1", v.nodes.at(int(plainBoxAuto)).coldLayout)
	}
	if v.nodes.at(int(measuredAuto)).coldLayout == 0 {
		t.Fatalf("Auto container measured via measureNode should cache in coldLayout")
	}
	if v.nodes.at(int(explicitBound)).coldLayout == 0 {
		t.Fatalf("explicit RelayoutBoundary should allocate coldLayout on Frame 1")
	}
	if v.nodes.at(int(txtChild)).coldLayout != 0 {
		t.Fatalf("nodeText should cache metrics on coldText without allocating coldLayout on Frame 1 (got %d)", v.nodes.at(int(txtChild)).coldLayout)
	}
	if v.nodes.at(int(baselineRow)).coldLayout == 0 {
		t.Fatalf("baseline-bearing Row should allocate coldLayout on Frame 1")
	}

	// 2. Implicit SizeFixed x SizeFixed relayout boundary isolates an inner Scope resize on Frame 2 without coldLayout.
	// 3. Also test Frame-2 promotion of clean plain container A during a sibling relayout, hitting memo on Frame 3.
	boxW := NewState(float32(30))
	msgSibling := NewState("s0")
	var sibColLayouts int
	tvDyn, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(500), Px(100)).Body(func() {
			// Implicit SizeFixed x SizeFixed boundary without .RelayoutBoundary(), baseline, or Pad/Gap.
			Box(c).Size(Px(160), Px(40)).Body(func() {
				Scope(c, func(c *Ctx) {
					Box(c).Size(Px(boxW.Get(c)), Px(20))
				})
			})
			// Plain clean container A whose memo should stay 0 on Frame 1 and promote on Frame 2 full layout.
			Row(c).Size(Px(100), Px(40)).Body(func() {
				Box(c).Size(Px(25), Px(20))
				sibColLayouts++
			})
			// Hug sibling B with TextState that bubbles relayout to root Row on Frame 3 & 4.
			Col(c).Size(Hug, Hug).Body(func() {
				TextState(c, msgSibling, text.Style{Size: 14}).Fg(RGBA(1, 1, 1, 1))
			})
		})
	}, TestViewOptions{Width: 500, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView dyn: %v", err)
	}
	defer tvDyn.Close()
	tvDyn.StepFrame(0)

	vd := tvDyn.View
	r0 := vd.nodes.at(int(vd.rootNode)).firstChild
	implBox := vd.nodes.at(int(r0)).firstChild
	plainA := vSibling(vd, implBox)
	implScope := vd.nodes.at(int(implBox)).firstChild
	implChild := vd.nodes.at(int(implScope)).firstChild

	if vd.nodes.at(int(implBox)).coldLayout != 0 {
		t.Fatalf("implicit FixedxFixed box should start with coldLayout=0, got %d", vd.nodes.at(int(implBox)).coldLayout)
	}
	if vd.nodes.at(int(plainA)).coldLayout != 0 {
		t.Fatalf("plainA should start with coldLayout=0, got %d", vd.nodes.at(int(plainA)).coldLayout)
	}
	assertNear(t, "implicit boundary initial child W", vd.nodes.at(int(implChild)).rect[2], 30)

	// Mutate inside implicit FixedxFixed boundary -> Scope grows, bubbles to implBox, tryDirtyBoundariesRelayout handles it directly!
	gen1 := vd.layoutGen
	boxW.Set(95)
	tvDyn.StepFrame(16 * time.Millisecond)

	if vd.layoutGen != gen1+1 {
		t.Fatalf("expected layoutGen=%d, got %d", gen1+1, vd.layoutGen)
	}
	assertNear(t, "implicit boundary resized child W", vd.nodes.at(int(implChild)).rect[2], 95)
	if vd.nodes.at(int(plainA)).coldLayout != 0 {
		t.Fatalf("implicit boundary leaked to full relayout: plainA promoted coldLayout=%d", vd.nodes.at(int(plainA)).coldLayout)
	}
	if sibColLayouts != 1 {
		t.Fatalf("unexpected rebuild count %d", sibColLayouts)
	}

	// Mutate Hug sibling B -> triggers full layout on Frame 3 (v.layoutGen > 1), promoting clean plainA's coldLayout memo!
	msgSibling.Set("longer sibling state")
	tvDyn.StepFrame(32 * time.Millisecond)
	if vd.nodes.at(int(plainA)).coldLayout == 0 {
		t.Fatalf("expected clean plainA container to promote coldLayout memo during sibling relayout")
	}

	// Subsequent Hug sibling change hits plainA's subtree-skip memo cleanly.
	memoGen := vd.coldLayouts.at(int(vd.nodes.at(int(plainA)).coldLayout)).cacheGen
	msgSibling.Set("even longer sibling state!")
	tvDyn.StepFrame(48 * time.Millisecond)
	if vd.coldLayouts.at(int(vd.nodes.at(int(plainA)).coldLayout)).cacheGen != memoGen {
		t.Fatalf("plainA cacheGen changed (%d -> %d); expected Frame 3+ subtree memo skip", memoGen, vd.coldLayouts.at(int(vd.nodes.at(int(plainA)).coldLayout)).cacheGen)
	}
	if err := vd.Dev().AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}

func vSibling(v *View, id NodeID) NodeID {
	return v.nodes.at(int(id)).nextSibling
}

func TestLayoutLinearSinglePassParityWithFallback(t *testing.T) {
	t.Parallel()
	st := text.Style{Family: "system-ui", Size: 13}
	refs := map[string]*Ref{
		"rf0": NewRef(), "rf1": NewRef(), "rf2": NewRef(),
		"rft0": NewRef(), "rft1": NewRef(), "rft2": NewRef(),
		"rst0": NewRef(), "rst1": NewRef(),
		"rat0": NewRef(), "rat1": NewRef(),
		"ct1": NewRef(), "ct2": NewRef(),
	}
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(320), Px(400)).Gap(6).PadAll(8).Body(func() {
			// All-fixed Row (pure fast path)
			Row(c).Size(Fill, Px(30)).Gap(4).Body(func() {
				Box(c).Ref(refs["rf0"]).Size(Px(40), Px(20))
				Box(c).Ref(refs["rf1"]).Size(Pct(0.5), Fill)
				Box(c).Ref(refs["rf2"]).Size(Px(30), Px(10))
			})
			// Fixed prefix + Flex tail (prefix fast path -> general tail fallback)
			Row(c).Size(Fill, Px(30)).Gap(4).Body(func() {
				Box(c).Ref(refs["rft0"]).Size(Px(50), Px(20))
				Box(c).Ref(refs["rft1"]).Size(Flex(1), Fill)
				Box(c).Ref(refs["rft2"]).Size(Px(20), Px(20))
			})
			// Fixed prefix + Shrink tail (crosses deficit path)
			Row(c).Size(Px(100), Px(30)).Gap(4).Body(func() {
				Box(c).Ref(refs["rst0"]).Size(Px(60), Px(20))
				Box(c).Ref(refs["rst1"]).Size(Px(60), Px(20)).Shrink(1)
			})
			// Fixed prefix + AlignEnd / AlignBaseline tail
			Row(c).Size(Fill, Px(40)).Gap(4).Body(func() {
				Box(c).Ref(refs["rat0"]).Size(Px(30), Px(16))
				Box(c).Ref(refs["rat1"]).Size(Px(30), Px(12)).AlignSelf(AlignEnd)
				Text(c, "Baseline", st).AlignSelf(AlignBaseline)
			})
			// Column fixed + leaf Text fast path (hug main axis Text, AlignStart & AlignStretch)
			Col(c).Size(Fill, Px(120)).Gap(4).Body(func() {
				Box(c).Size(Px(40), Px(18))
				Text(c, "Multi-line wrapped text inside fixed Col fast path", st).Ref(refs["ct1"])
				Text(c, "Stretched text", st).Ref(refs["ct2"]).AlignSelf(AlignStretch)
			})
		})
	}, TestViewOptions{Width: 340, Height: 420, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	nodeOf := func(name string) *hotNode { return v.nodes.at(int(refs[name].nodeID())) }
	// row-fixed innerW = 320 - 16 = 304: pct(0.5) = 152
	assertNear(t, "rf0 x", nodeOf("rf0").rect[0], 0)
	assertNear(t, "rf1 x", nodeOf("rf1").rect[0], 44)
	assertNear(t, "rf1 w", nodeOf("rf1").rect[2], 152)
	assertNear(t, "rf1 h (crossFill)", nodeOf("rf1").rect[3], 30)
	assertNear(t, "rf2 x", nodeOf("rf2").rect[0], 200)

	// row-flex-tail innerW = 304: 50 + 4 + flex + 4 + 20 = 304 -> flex = 226
	assertNear(t, "rft0 x", nodeOf("rft0").rect[0], 0)
	assertNear(t, "rft1 x", nodeOf("rft1").rect[0], 54)
	assertNear(t, "rft1 w", nodeOf("rft1").rect[2], 226)
	assertNear(t, "rft2 x", nodeOf("rft2").rect[0], 284)

	// row-shrink-tail innerW = 100: 60 + 4 + 60 = 124 (deficit 24 on rst1) -> rst1 w = 36
	assertNear(t, "rst0 w", nodeOf("rst0").rect[2], 60)
	assertNear(t, "rst1 x", nodeOf("rst1").rect[0], 64)
	assertNear(t, "rst1 w", nodeOf("rst1").rect[2], 36)

	// row-align-tail: rat1 aligned to bottom of 40px row
	assertNear(t, "rat0 y", nodeOf("rat0").rect[1], 0)
	assertNear(t, "rat1 y", nodeOf("rat1").rect[1], 28)

	// col-text: ct1 placed below ct0 (18 + 4 = 22), AlignStart shrinks to line width <= 304; ct2 AlignStretch fills 304
	ct1 := nodeOf("ct1")
	assertNear(t, "ct1 y", ct1.rect[1], 22)
	if ct1.rect[2] <= 0 || ct1.rect[2] > 304 {
		t.Fatalf("expected AlignStart text width in (0, 304], got %v", ct1.rect[2])
	}
	if ct1.rect[3] <= 0 {
		t.Fatalf("expected non-zero wrapped text height, got %v", ct1.rect[3])
	}
	assertNear(t, "ct2 w (AlignStretch)", nodeOf("ct2").rect[2], 304)
	if err := v.Dev().AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}
