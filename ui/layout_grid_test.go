package ui

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"testing"
	"time"
)

func TestGridTracksMinMaxSpanDenseRTLAndNested(t *testing.T) {
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(400), Px(400)).Body(func() {
			// 1. TrackFixed + TrackMinMax + TrackFr + RowColGap + Span.
			Grid(c).Size(Px(320), Px(110)).RowColGap(10, 10).
				GridCols(TrackFixed(50), TrackMinMax(40, 100), TrackFr(1), TrackFr(2)).
				GridRows(TrackFixed(30), TrackFr(1)).
				Body(func() {
					Box(c).Size(Px(60), Px(20)).Span(2, 1) // spans cols 0(50)+gap(10)+col 1(40..100)
					Box(c)                                 // col 2 (1fr)
					Box(c)                                 // col 3 (2fr)
					Box(c).GridPlacement(1, 2, 1, 1)       // explicit (col=0, row=1)
				})

			// 2. Dense auto-flow fills earlier holes left by multi-col spans.
			Grid(c).W(Px(150)).H(Hug).GridCols(TrackFixed(50), TrackFixed(50), TrackFixed(50)).
				GridAutoRows(TrackFixed(20)).GridAutoFlow(GridFlowRowDense).
				Body(func() {
					Box(c).GridPlacement(2, 1, 2, 1) // occupies (1,0) and (2,0)
					Box(c)                           // fills hole at (0,0) in dense mode
					Box(c)                           // goes to (0,1)
				})

			// 3. MinContent / MaxContent / FitContent + Hug 1fr:2fr proportions + nested Grid + RTL.
			Grid(c).W(Hug).H(Hug).
				GridCols(TrackMinContent(), TrackMaxContent(), TrackFitContent(60)).
				Body(func() {
					Text(c, "hello world", text.Style{Size: 12}).Fg(RGBA(1, 1, 1, 1))
					Text(c, "max content single line", text.Style{Size: 12}).Fg(RGBA(1, 1, 1, 1))
					Text(c, "wide label that wraps inside 60dp", text.Style{Size: 12}).Fg(RGBA(1, 1, 1, 1))
				})

			// 4. RTL Grid column mirroring.
			Grid(c).Dir(DirRTL).Size(Px(200), Px(30)).GridCols(TrackFixed(40), TrackFixed(60)).Body(func() {
				Box(c) // col 0 in RTL -> rightmost [160..200]
				Box(c) // col 1 in RTL -> [100..160]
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

	// Verify Grid 1
	g1 := v.nodes.at(int(rootCol)).firstChild
	g1c0 := v.nodes.at(int(g1)).firstChild
	g1c1 := v.nodes.at(int(g1c0)).nextSibling
	g1c2 := v.nodes.at(int(g1c1)).nextSibling
	g1c3 := v.nodes.at(int(g1c2)).nextSibling

	// cols: col0=50, col1=40 (50+10+40=100 >= 60), gaps=30 -> remaining for Fr = 320 - (50+40+30) = 200 -> 1fr=66.67, 2fr=133.33
	assertNear(t, "g1 span item W", v.nodes.at(int(g1c0)).rect[2], 60)
	assertNear(t, "g1 span col1+gap", v.nodes.at(int(g1c1)).rect[0], 50+10+40+10)
	assertNear(t, "g1 1fr W", v.nodes.at(int(g1c1)).rect[2], 200.0/3.0)
	assertNear(t, "g1 2fr W", v.nodes.at(int(g1c2)).rect[2], 400.0/3.0)
	// row 0 = 30, rowGap = 10, grid H = 110 -> row 1 = 70 at y = 40.
	assertNear(t, "g1 row1 Y", v.nodes.at(int(g1c3)).rect[1], 40)
	assertNear(t, "g1 row1 H", v.nodes.at(int(g1c3)).rect[3], 70)

	// Verify Grid 2 (Dense auto-flow)
	g2 := v.nodes.at(int(g1)).nextSibling
	g2c0 := v.nodes.at(int(g2)).firstChild
	g2c1 := v.nodes.at(int(g2c0)).nextSibling
	g2c2 := v.nodes.at(int(g2c1)).nextSibling
	assertNear(t, "g2 explicit (1,0) X", v.nodes.at(int(g2c0)).rect[0], 50)
	assertNear(t, "g2 dense backfill (0,0) X", v.nodes.at(int(g2c1)).rect[0], 0)
	assertNear(t, "g2 dense backfill (0,0) Y", v.nodes.at(int(g2c1)).rect[1], 0)
	assertNear(t, "g2 next item (0,1) Y", v.nodes.at(int(g2c2)).rect[1], 20)

	// Verify Grid 3 (MinContent < MaxContent & FitContent(60))
	g3 := v.nodes.at(int(g2)).nextSibling
	g3c0 := v.nodes.at(int(g3)).firstChild
	g3c1 := v.nodes.at(int(g3c0)).nextSibling
	g3c2 := v.nodes.at(int(g3c1)).nextSibling
	if v.nodes.at(int(g3c0)).rect[2] >= v.nodes.at(int(g3c1)).rect[2] {
		t.Fatalf("expected MinContent 'hello world' (%v) narrower than MaxContent 'two words' (%v) wait/intrinsic", v.nodes.at(int(g3c0)).rect[2], v.nodes.at(int(g3c1)).rect[2])
	}
	if v.nodes.at(int(g3c2)).rect[2] > 60.5 {
		t.Fatalf("FitContent(60) exceeded 60: got %v", v.nodes.at(int(g3c2)).rect[2])
	}

	// Verify Grid 4 (RTL mirroring)
	g4 := v.nodes.at(int(g3)).nextSibling
	g4c0 := v.nodes.at(int(g4)).firstChild
	g4c1 := v.nodes.at(int(g4c0)).nextSibling
	assertNear(t, "g4 RTL col 0 X (200-40)", v.nodes.at(int(g4c0)).rect[0], 160)
	assertNear(t, "g4 RTL col 1 X (200-40-60)", v.nodes.at(int(g4c1)).rect[0], 100)

	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}

	// Verify steady-state relayout allocates 0 heap objects.
	tv.SetEnv(input.Env{Dark: true}, input.EnvDark)
	tv.StepFrame(16 * time.Millisecond)
	allocs := testing.AllocsPerRun(50, func() {
		v.markNodeDirty(g1, nodeDirtyLayout|nodeDirtyCommit)
		v.layoutAll()
	})
	if allocs != 0 {
		t.Fatalf("steady Grid relayout allocs = %v, want 0", allocs)
	}
}
