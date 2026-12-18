package ui

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gpu/software"
)

func TestSpacerMainAxisOnlyInRowAndCol(t *testing.T) {
	sr := software.NewRenderer(300, 200, 1)
	defer sr.Destroy()

	var rowRect, belowRect, colRect, sideRect geom.RectF
	v := newHeadlessView(sr, 300, 200, 1, func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Body(func() {
			Row(c).Size(Fill, Hug).OnLayout(func(b, _ geom.RectF) {
				rowRect = b
			}).Body(func() {
				Box(c).Size(Px(40), Px(20))
				Spacer(c)
				Box(c).Size(Px(50), Px(20))
			})
			Box(c).Size(Fill, Px(30)).OnLayout(func(b, _ geom.RectF) {
				belowRect = b
			})
			Row(c).Size(Fill, Px(100)).Body(func() {
				Col(c).Size(Hug, Fill).OnLayout(func(b, _ geom.RectF) {
					colRect = b
				}).Body(func() {
					Box(c).Size(Px(45), Px(16))
					Spacer(c)
					Box(c).Size(Px(30), Px(16))
				})
				Box(c).Size(Px(50), Px(40)).OnLayout(func(b, _ geom.RectF) {
					sideRect = b
				})
			})
		})
	}, ViewOptions{})
	defer v.Detach()
	if _, err := v.stepFrame(0, 0); err != nil {
		t.Fatalf("stepFrame: %v", err)
	}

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
