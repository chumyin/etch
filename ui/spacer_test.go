package ui

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
)

func TestSpacerMainAxisOnlyInRowAndCol(t *testing.T) {
	var rowRect, belowRect, colRect, sideRect geom.RectF

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Body(func() {
			// Hug-height Row with Spacer must hug its 20px children instead of stretching to 200px.
			Row(c.KeyStr("topRow")).Size(Fill, Hug).OnLayout(func(b, _ geom.RectF) {
				rowRect = b
			}).Body(func() {
				Box(c.KeyStr("left")).Size(Px(40), Px(20))
				Spacer(c)
				Box(c.KeyStr("right")).Size(Px(50), Px(20))
			})
			Box(c.KeyStr("below")).Size(Fill, Px(30)).OnLayout(func(b, _ geom.RectF) {
				belowRect = b
			})
			// Hug-width Col inside a Row with vertical Spacer must hug its 45px children.
			Row(c.KeyStr("bottomRow")).Size(Fill, Px(100)).Body(func() {
				Col(c.KeyStr("hugCol")).Size(Hug, Fill).OnLayout(func(b, _ geom.RectF) {
					colRect = b
				}).Body(func() {
					Box(c.KeyStr("cTop")).Size(Px(45), Px(16))
					Spacer(c)
					Box(c.KeyStr("cBot")).Size(Px(30), Px(16))
				})
				Box(c.KeyStr("side")).Size(Px(50), Px(40)).OnLayout(func(b, _ geom.RectF) {
					sideRect = b
				})
			})
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if rowRect.H != 20 {
		t.Fatalf("Hug Row height with Spacer = %.1f, want 20", rowRect.H)
	}
	if belowRect.Y != 20 {
		t.Fatalf("sibling below Hug Row Y = %.1f, want 20", belowRect.Y)
	}
	if colRect.W != 45 {
		t.Fatalf("Hug Col width with Spacer = %.1f, want 45", colRect.W)
	}
	if sideRect.X != 45 {
		t.Fatalf("sibling beside Hug Col X = %.1f, want 45", sideRect.X)
	}
}
