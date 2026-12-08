package ui

import (
	"testing"
	"time"
)

func TestOverlayFloatInsetAndAnchorFlipClamp(t *testing.T) {
	t.Parallel()
	moveTarget := NewState(false)

	tv, err := NewTestView(func(c *Ctx) {
		topTarget := UseRef(c)
		botTarget := UseRef(c)
		movTarget := UseRef(c)

		ZStack(c).Size(Px(300), Px(200)).Body(func() {
			// Flow Row with 2 flow boxes + 1 float box (must NOT consume flow space or Gap!).
			Row(c).Size(Px(300), Px(60)).Gap(10).Body(func() {
				Box(c).Size(Px(40), Px(20))
				// Stretched horizontal bar via Float + InsetLeft/Right + InsetBottom.
				Box(c).H(Px(10)).Float().InsetLeft(20).InsetRight(30).InsetBottom(5)
				Box(c).Size(Px(40), Px(20))
			})

			// Target near bottom edge (Y=165..185): AnchorBottom overflows 200 -> auto-flips to AnchorTop!
			Box(c).Ref(botTarget).Pos(40, 165).Size(Px(60), Px(20)).Float()

			// Anchor declared BEFORE or AFTER target; bottom-preferring tooltip flips above botTarget.
			Box(c).Float().Size(Px(80), Px(40)).AnchorTo(botTarget, AnchorOpts{
				Side:   AnchorBottom,
				Align:  AnchorCenter,
				Offset: 5,
				Margin: 4,
			})

			// Top-right target (X=260..290, Y=10..30): AnchorRight flips to AnchorLeft, clamped cleanly.
			Box(c).Ref(topTarget).Pos(260, 10).Size(Px(30), Px(20)).Float()
			Box(c).Float().Size(Px(50), Px(24)).AnchorTo(topTarget, AnchorOpts{
				Side:   AnchorRight,
				Align:  AnchorStart,
				Offset: 4,
				Margin: 6,
			})

			// Dynamic target inside scope: moving target updates tooltip on partial relayout.
			y := float32(60)
			if moveTarget.Get(c) {
				y = 100
			}
			Box(c).Ref(movTarget).Pos(100, y).Size(Px(40), Px(20)).Float()
			Box(c).Float().Size(Px(40), Px(20)).AnchorTo(movTarget, AnchorOpts{
				Side:   AnchorBottom,
				Offset: 4,
			})
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	zroot := v.nodes.at(int(v.rootNode)).firstChild
	flowRow := v.nodes.at(int(zroot)).firstChild
	rItem0 := v.nodes.at(int(flowRow)).firstChild
	rFloat := v.nodes.at(int(rItem0)).nextSibling
	rItem1 := v.nodes.at(int(rFloat)).nextSibling

	// Flow Row: item 1 sits at X = 40 + gap(10) = 50 (float contributed 0 width and 0 gap!).
	assertNear(t, "flow item 1 X ignores float", v.nodes.at(int(rItem1)).rect[0], 50)
	// Stretched float inset: X=20, W=300-20-30=250, Y=60-5-10=45, H=10.
	assertNear(t, "float inset X", v.nodes.at(int(rFloat)).rect[0], 20)
	assertNear(t, "float inset W", v.nodes.at(int(rFloat)).rect[2], 250)
	assertNear(t, "float inset Y", v.nodes.at(int(rFloat)).rect[1], 45)
	assertNear(t, "float inset H", v.nodes.at(int(rFloat)).rect[3], 10)

	// Anchor 1 (botTarget at x=40,y=165,60x20): AnchorBottom(off=5,h=40) overflows -> flips AnchorTop:
	// wy = 165 - 40 - 5 = 120; AlignCenter wx = 40 + (60-80)/2 = 30.
	botT := v.nodes.at(int(flowRow)).nextSibling
	ancBot := v.nodes.at(int(botT)).nextSibling
	assertNear(t, "anchor bottom->top flipped X (AlignCenter)", v.nodes.at(int(ancBot)).rect[0], 30)
	assertNear(t, "anchor bottom->top flipped Y", v.nodes.at(int(ancBot)).rect[1], 120)

	// Anchor 2 (topTarget at x=260,y=10,30x20): AnchorRight(off=4,w=50) overflows 300 -> flips AnchorLeft:
	// wx = 260 - 50 - 4 = 206, wy = 10.
	topT := v.nodes.at(int(ancBot)).nextSibling
	ancTop := v.nodes.at(int(topT)).nextSibling
	assertNear(t, "anchor right->left flipped X", v.nodes.at(int(ancTop)).rect[0], 206)
	assertNear(t, "anchor right->left Y", v.nodes.at(int(ancTop)).rect[1], 10)

	// Dynamic target move updates anchored box on partial update.
	movT := v.nodes.at(int(ancTop)).nextSibling
	ancMov := v.nodes.at(int(movT)).nextSibling
	assertNear(t, "anchor initial Y (60+20+4)", v.nodes.at(int(ancMov)).rect[1], 84)

	moveTarget.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	assertNear(t, "anchor moved Y (100+20+4)", v.nodes.at(int(ancMov)).rect[1], 124)

	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}
