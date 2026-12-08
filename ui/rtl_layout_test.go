package ui

import (
	"testing"
	"time"
)

func TestPadLogicalStartEndAndStyleComposition(t *testing.T) {
	t.Parallel()
	useLogical := NewState(true)

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Dir(DirRTL).Size(Px(200), Px(300)).Body(func() {
			// Start=20, End=4 in RTL -> Right=20, Left=4 -> child starts at X=4.
			Box(c).Size(Px(100), Px(40)).PadStart(20).PadEnd(4).Body(func() {
				Box(c).Size(Px(30), Px(20))
			})

			// PadLogical(PadTRBL(2, 6, 3, 18)) in RTL -> Left=6, Right=18 -> child starts at X=6.
			Box(c).Size(Px(100), Px(40)).PadLogical(PadTRBL(2, 6, 3, 18)).Body(func() {
				Box(c).Size(Px(30), Px(20))
			})

			// PadXY + PadStart composes Top/Bottom=8, End=10, Start=24 -> RTL Left=10, Right=24.
			Box(c).Size(Px(100), Px(40)).PadXY(10, 8).PadStart(24).Body(func() {
				Box(c).Size(Px(30), Px(20))
			})

			// PadStart(24) overridden by PadTRBL(1, 30, 1, 12) clears logical flag -> physical Left=12.
			Box(c).Size(Px(100), Px(40)).PadStart(24).PadTRBL(1, 30, 1, 12).Body(func() {
				Box(c).Size(Px(30), Px(20))
			})

			// Toggle from PadStart (logical) to Pad (physical) clears extraFlagLogicalPad cleanly.
			b := Box(c).Size(Px(100), Px(40))
			if useLogical.Get(c) {
				b = b.PadStart(20).PadEnd(5)
			} else {
				b = b.Pad(PadTRBL(0, 5, 0, 20))
			}
			b.Body(func() {
				Box(c).Size(Px(30), Px(20))
			})
		})
	}, TestViewOptions{Width: 200, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	col := v.nodes.at(int(v.rootNode)).firstChild
	nStartEnd := v.nodes.at(int(col)).firstChild
	nLogEdge := v.nodes.at(int(nStartEnd)).nextSibling
	nStyleMix := v.nodes.at(int(nLogEdge)).nextSibling
	nMerged := v.nodes.at(int(nStyleMix)).nextSibling
	nToggle := v.nodes.at(int(nMerged)).nextSibling

	// Notice in RTL a Box still flows its child at insets.Left in LTR child-pos (Box lays out content at insets.Left),
	//Wait: verify via nodeContentInsets directly AND child rect!
	insSE := v.nodeContentInsets(nStartEnd, true)
	assertNear(t, "PadStart/PadEnd RTL insets.Left (end=4)", insSE.Left, 4)
	assertNear(t, "PadStart/PadEnd RTL insets.Right (start=20)", insSE.Right, 20)

	insLE := v.nodeContentInsets(nLogEdge, true)
	assertNear(t, "PadLogical RTL insets.Left", insLE.Left, 6)
	assertNear(t, "PadLogical RTL insets.Right", insLE.Right, 18)

	insMix := v.nodeContentInsets(nStyleMix, true)
	assertNear(t, "Style Mix RTL insets.Left (end=10)", insMix.Left, 10)
	assertNear(t, "Style Mix RTL insets.Right (start=24)", insMix.Right, 24)
	assertNear(t, "Style Mix RTL insets.Top", insMix.Top, 8)

	insMrg := v.nodeContentInsets(nMerged, true)
	assertNear(t, "Merged physical override RTL insets.Left", insMrg.Left, 12)
	assertNear(t, "Merged physical override RTL insets.Right", insMrg.Right, 30)

	insTog1 := v.nodeContentInsets(nToggle, true)
	assertNear(t, "Toggle RTL initial logical Left (end=5)", insTog1.Left, 5)
	assertNear(t, "Toggle RTL initial logical Right (start=20)", insTog1.Right, 20)
	// Box inside DirRTL aligns child to start (right edge): 100 - Right(20) - 30 = 50.
	assertNear(t, "Toggle RTL initial logical child X", v.nodes.at(int(v.nodes.at(int(nToggle)).firstChild)).rect[0], 50)
	useLogical.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	insTog2 := v.nodeContentInsets(nToggle, true)
	assertNear(t, "Toggle RTL switched physical Left", insTog2.Left, 20)
	assertNear(t, "Toggle RTL switched physical Right", insTog2.Right, 5)
	assertNear(t, "Toggle RTL switched physical child X", v.nodes.at(int(v.nodes.at(int(nToggle)).firstChild)).rect[0], 65)
}

func TestAnchorToRTLMirroring(t *testing.T) {
	t.Parallel()

	tv, err := NewTestView(func(c *Ctx) {
		rtlTarget := UseRef(c)
		ZStack(c).Dir(DirRTL).Size(Px(300), Px(200)).Body(func() {
			Box(c).Ref(rtlTarget).Pos(100, 40).Size(Px(80), Px(20)).Float()

			// AnchorBottom + AnchorStart + CrossOffset(6) in RTL aligns right edges shifted left by 6:
			// tx(100) + tw(80) - aw(30) - 6 = 144.
			Box(c).Float().Size(Px(30), Px(24)).AnchorTo(rtlTarget, AnchorOpts{
				Side:        AnchorBottom,
				Align:       AnchorStart,
				Offset:      4,
				CrossOffset: 6,
			})

			// AnchorBottom + AnchorEnd + CrossOffset(6) in RTL aligns left edges shifted left by 6:
			// tx(100) - 6 = 94.
			Box(c).Float().Size(Px(30), Px(24)).AnchorTo(rtlTarget, AnchorOpts{
				Side:        AnchorBottom,
				Align:       AnchorEnd,
				Offset:      4,
				CrossOffset: 6,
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
	tgt := v.nodes.at(int(zroot)).firstChild
	ancStart := v.nodes.at(int(tgt)).nextSibling
	ancEnd := v.nodes.at(int(ancStart)).nextSibling

	assertNear(t, "AnchorStart RTL X", v.nodes.at(int(ancStart)).rect[0], 144)
	assertNear(t, "AnchorStart RTL Y", v.nodes.at(int(ancStart)).rect[1], 64)
	assertNear(t, "AnchorEnd RTL X", v.nodes.at(int(ancEnd)).rect[0], 94)
	assertNear(t, "AnchorEnd RTL Y", v.nodes.at(int(ancEnd)).rect[1], 64)
}
