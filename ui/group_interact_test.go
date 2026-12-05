package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/sys/input"
)

func renderChildBadge(c *Ctx, builds *int) {
	Scope(c, func(c *Ctx) {
		*builds++
		gh := GroupHover(c)
		gp := GroupPress(c)
		Row(c).Size(Px(160), Px(40)).Body(func() {
			// Opacity and Scale driven across file/Scope boundary without prop drilling.
			Box(c).
				Size(Px(40), Px(40)).
				Bg(RGBA(1, 0, 0, 1)).
				Opacity(Lerp(c, 0.25, 1.0, gh)).
				TransformOrigin(0.5, 0.5).
				Scale(Lerp(c, 0.5, 1.0, gh))

			// Bg Mix driven by GroupPress over GroupHover boundary cleanly.
			Box(c).
				Size(Px(40), Px(40)).
				Bg(Mix(c, RGBA(0.1, 0.1, 0.1, 1), RGBA(0, 0, 1, 1), gp))

			// Text Fg driven by GroupHover across Scope boundary.
			Text(c, "████", text.Style{Size: 20, Weight: 700}).
				Fg(Mix(c, RGBA(0.2, 0.2, 0.2, 1), RGBA(0, 1, 0, 1), gh))
		})
	})
}

func TestGroupInteractCrossScopeAndFunctionZeroRebuild(t *testing.T) {
	t.Parallel()
	parentBuilds := 0
	childBuilds := 0

	tv, err := NewTestView(func(c *Ctx) {
		parentBuilds++
		Col(c).
			Size(Px(200), Px(80)).
			Bg(RGBA(0, 0, 0, 1)).
			Group().
			Body(func() {
				renderChildBadge(c, &childBuilds)
			})
	}, TestViewOptions{Width: 220, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if parentBuilds != 1 || childBuilds != 1 {
		t.Fatalf("initial builds = (%d,%d), want (1,1)", parentBuilds, childBuilds)
	}
	if looks := tv.Harness.Surface.Bindings().LiveLooks(); looks != 1 {
		t.Fatalf("expected 1 group LookID, got %d", looks)
	}

	// Base state: child 1 red*0.25 ~ 64 (actually Scaled 0.5 centered in 40x40 -> covers x=10..30, y=10..30),
	// child 2 dark gray (26,26,26) at x=60, child 3 text muted gray.
	r0, _, _, _ := readbackPixelAt(tv, 20, 20)
	if !approxChannel(r0, 64, 8) {
		t.Fatalf("base group child opacity red at center = %d, want ~64", r0)
	}
	// Edge of scaled-down 0.5 box at (2,20) should still show card black!
	rEdge0, _, _, _ := readbackPixelAt(tv, 2, 20)
	if rEdge0 > 10 {
		t.Fatalf("base group child scale=0.5 corner should be uncovered, got red=%d", rEdge0)
	}

	// Hover parent group -> instant snap: Opacity 1.0 (255), Scale 1.0 (edge covered!), Text green brightens.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 60, Timestamp: time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)

	r1, _, _, _ := readbackPixelAt(tv, 20, 20)
	rEdge1, _, _, _ := readbackPixelAt(tv, 2, 20)
	if !approxChannel(r1, 255, 4) || !approxChannel(rEdge1, 255, 4) {
		t.Fatalf("hovered group child red (center=%d, edge=%d), want ~(255,255)", r1, rEdge1)
	}
	var maxG uint8
	for x := 82; x < 155; x++ {
		_, g, _, _ := readbackPixelAt(tv, x, 10)
		if g > maxG {
			maxG = g
		}
	}
	if maxG < 180 {
		t.Fatalf("hovered GroupHover Text Fg max green = %d, want bright green", maxG)
	}

	// Press parent group -> child 2 turns blue via GroupPress!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 180, Y: 60, Button: 0, Buttons: 1, Timestamp: 2 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	_, _, bPress, _ := readbackPixelAt(tv, 60, 20)
	if !approxChannel(bPress, 255, 8) {
		t.Fatalf("pressed GroupPress child 2 blue = %d, want ~255", bPress)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 180, Y: 60, Button: 0, Buttons: 0, Timestamp: 3 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	_, _, bUp, _ := readbackPixelAt(tv, 60, 20)
	if bUp > 40 {
		t.Fatalf("released GroupPress child 2 blue = %d, want dark gray", bUp)
	}

	if parentBuilds != 1 || childBuilds != 1 {
		t.Fatalf("Group hover/press triggered rebuild: parent=%d child=%d", parentBuilds, childBuilds)
	}
}

func TestGroupInteractLookTransitionBothOrders(t *testing.T) {
	t.Parallel()
	builds := 0
	spec := binding.DefaultLookSpec

	tv, err := NewTestView(func(c *Ctx) {
		builds++
		Col(c).Size(Px(200), Px(100)).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			// Order A: LookTransition before Group
			Box(c.KeyStr("gA")).
				Size(Px(200), Px(40)).
				LookTransition(spec).
				Group().
				Body(func() {
					Box(c).Size(Px(40), Px(40)).Bg(Mix(c, RGBA(0.1, 0.1, 0.1, 1), RGBA(1, 0, 0, 1), GroupHover(c)))
				})
			// Order B: Group before LookTransition
			Box(c.KeyStr("gB")).
				Size(Px(200), Px(40)).
				Group().
				LookTransition(spec).
				Body(func() {
					Box(c).Size(Px(40), Px(40)).Bg(Mix(c, RGBA(0.1, 0.1, 0.1, 1), RGBA(0, 0, 1, 1), GroupHover(c)))
				})
		})
	}, TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Hover Group A -> smoothly interpolates mid-spring.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 20, Timestamp: time.Millisecond})
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}
	midR, _, _, _ := readbackPixelAt(tv, 20, 20)
	if midR <= 30 || midR >= 245 {
		t.Fatalf("Order A LookTransition Group mid-spring red = %d, expected smooth interpolation", midR)
	}
	tv.Settle(180)
	endR, _, _, _ := readbackPixelAt(tv, 20, 20)
	if !approxChannel(endR, 255, 6) {
		t.Fatalf("Order A settled hovered red = %d, want ~255", endR)
	}

	// Hover Group B -> smoothly interpolates mid-spring.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 60, Timestamp: 100 * time.Millisecond})
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}
	_, _, midB, _ := readbackPixelAt(tv, 20, 60)
	if midB <= 30 || midB >= 245 {
		t.Fatalf("Order B LookTransition Group mid-spring blue = %d, expected smooth interpolation", midB)
	}
	if builds != 1 {
		t.Fatalf("animated Group hover triggered rebuild: builds=%d", builds)
	}
}

func TestGroupInteractNestedScopingAndNoAncestor(t *testing.T) {
	t.Parallel()
	noAncVal := float32(-1)
	tv, err := NewTestView(func(c *Ctx) {
		noAncVal = GroupHover(c).Value()
		Col(c).Size(Px(200), Px(100)).Group().Body(func() {
			// Outer sibling binds to outer Group.
			Box(c.KeyStr("outerInd")).
				Size(Px(50), Px(40)).
				Bg(Mix(c, RGBA(0, 0, 0, 1), RGBA(0, 1, 0, 1), GroupHover(c)))
			// Inner Group shadows outer Group.
			Row(c.KeyStr("innerGrp")).
				Size(Px(200), Px(40)).
				Group().
				Body(func() {
					Box(c.KeyStr("innerInd")).
						Size(Px(50), Px(40)).
						Bg(Mix(c, RGBA(0, 0, 0, 1), RGBA(0, 0, 1, 1), GroupHover(c)))
				})
		})
	}, TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if noAncVal != 0 {
		t.Fatalf("GroupHover without ancestor = %v, want 0", noAncVal)
	}

	// Hover outer Group only (y=20) -> outerInd turns green, innerInd stays black.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 150, Y: 20, Timestamp: time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	_, gOuter, _, _ := readbackPixelAt(tv, 25, 20)
	_, _, bInner, _ := readbackPixelAt(tv, 25, 60)
	if !approxChannel(gOuter, 255, 6) || bInner > 10 {
		t.Fatalf("outer hover: outerGreen=%d innerBlue=%d, want ~(255, 0)", gOuter, bInner)
	}

	// Hover inner Group (y=60) -> BOTH outerInd (ancestor hovered) and innerInd light up.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 150, Y: 60, Timestamp: 2 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	_, gOuter2, _, _ := readbackPixelAt(tv, 25, 20)
	_, _, bInner2, _ := readbackPixelAt(tv, 25, 60)
	if !approxChannel(gOuter2, 255, 6) || !approxChannel(bInner2, 255, 6) {
		t.Fatalf("inner hover: outerGreen=%d innerBlue=%d, want ~(255, 255)", gOuter2, bInner2)
	}
}

func TestGroupInteractUnmountCleanup(t *testing.T) {
	t.Parallel()
	show := NewState(true)
	tv, err := NewTestView(func(c *Ctx) {
		Scope(c, func(c *Ctx) {
			if !show.Get(c) {
				return
			}
			Box(c).Size(Px(100), Px(50)).Group().Body(func() {
				Box(c).Size(Px(20), Px(20)).Bg(Mix(c, RGBA(0, 0, 0, 1), RGBA(1, 0, 0, 1), GroupHover(c)))
			})
		})
	}, TestViewOptions{Width: 120, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tbl := tv.Harness.Surface.Bindings()
	if looks := tbl.LiveLooks(); looks != 1 {
		t.Fatalf("mounted group LookIDs = %d, want 1", looks)
	}

	show.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if looks := tbl.LiveLooks(); looks != 0 {
		t.Fatalf("after unmount group LookIDs = %d, want 0 (leak)", looks)
	}
}
