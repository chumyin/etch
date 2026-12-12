package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/hit"
	"github.com/ekesti/etch/internal/os/input"
)

func TestWaveBE1TransactionalFastEmitPreservesDirtyOnAbort(t *testing.T) {
	colorA := NewState(0)
	expandB := NewState(false)

	app := func(c *Ctx) {
		Col(c).Size(Px(400), Px(300)).Bg(Hex(0x111827)).Body(func() {
			Scope(c, func(c *Ctx) {
				bg := Hex(0x2563EB)
				if colorA.Get(c) > 0 {
					bg = Hex(0x16A34A)
				}
				Box(c).Size(Px(100), Px(40)).Bg(bg)
			})
			Scope(c, func(c *Ctx) {
				if expandB.Get(c) {
					// Introduces a structural child Scope -> forces Case A mid-loop abort!
					Scope(c, func(c *Ctx) {
						Box(c).Size(Px(120), Px(40)).Bg(Hex(0xDC2626))
					})
				} else {
					Box(c).Size(Px(120), Px(40)).Bg(Hex(0x4B5563))
				}
			})
		})
	}

	surf := rt.NewSurface(nil, 400, 300, 1)
	v := newView(surf, app, ViewOptions{DisableTasks: true})
	v.StepFrame(8*time.Millisecond, 8*time.Millisecond)

	// Dirty Scope A (leaf) AND Scope B (mounts structural child Scope -> aborts Case A after Scope A encodes).
	colorA.Set(1)
	expandB.Set(true)
	v.StepFrame(8*time.Millisecond, 16*time.Millisecond)

	ws := surf.WorkScene()
	var foundGreen, foundRed bool
	for _, it := range ws.Items {
		if it.Color0[1] > 0.5 && it.Color0[0] < 0.2 {
			foundGreen = true
		}
		if it.Color0[0] > 0.7 && it.Color0[1] < 0.2 {
			foundRed = true
		}
	}
	if !foundGreen || !foundRed {
		t.Fatalf("expected BOTH Scope A update (green=%v) and Scope B update (red=%v) preserved after transactional Case A abort", foundGreen, foundRed)
	}
}

func TestWaveBE2CanvasPushTransformInDynamicScrollAndBorderHit(t *testing.T) {
	var scrollID NodeID
	var cardID NodeID

	app := func(c *Ctx) {
		Box(c).Size(Px(400), Px(400)).Bg(Hex(0x0F172A)).Body(func() {
			sb := Box(c).Size(Px(300), Px(200)).Scroll(ScrollOpts{Axes: ScrollVertical}).Body(func() {
				Box(c).Size(Px(300), Px(600)).Body(func() {
					Draw(c, func(cv *Canvas, r geom.RectF) {
						cv.PushTransform(scene.Transform2D{1, 0, 0, 1, 20, 30})
						cv.FillRect(geom.RectF{X: 0, Y: 0, W: 60, H: 20}, Hex(0x38BDF8))
						cv.PopTransform()
					}).Size(Px(100), Px(60))

					card := Box(c).Pos(50, 50).Size(Px(100), Px(60)).Radius(12).
						Border(Border{Width: 8, Color: Hex(0xF59E0B)}).
						HitSlop(Edge{Top: 4, Right: 4, Bottom: 4, Left: 4}).
						OnClick(func(*InputEvent) {})
					cardID = card.id
				})
			})
			scrollID = sb.id
		})
	}

	surf := rt.NewSurface(nil, 400, 400, 1)
	v := newView(surf, app, ViewOptions{DisableTasks: true})
	v.StepFrame(8*time.Millisecond, 8*time.Millisecond)

	// Scroll down 40px: Canvas.PushTransform Draw rect & card must both shift by -40px in Y via L1 TransformNode hierarchy!
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 100, Y: 100, DY: 40, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, 16*time.Millisecond)
	v.StepFrame(8*time.Millisecond, 16*time.Millisecond)

	if scReg, ok := surf.HitIndex().LookupNode(uint64(scrollID)); !ok || scReg.Flags&hit.FlagScrollable == 0 {
		t.Fatalf("expected registered scrollable hit region for scrollID=%d, ok=%v", scrollID, ok)
	}
	// Border pixels (edge y=50 shifted up by -40 => y=12) and outside border slop (48, 30) must hit cardID cleanly.
	hitsBorder := surf.HitIndex().HitTest(100, 12, surf.WorkScene().Transforms, surf.WorkScene().Clips, geom.RectF{W: 400, H: 400}, nil)
	var hitCardBorder bool
	for _, h := range hitsBorder {
		if h.NodeID == uint64(cardID) {
			hitCardBorder = true
		}
	}
	if !hitCardBorder {
		t.Fatalf("expected border pixel of cardID=%d under scrolled L1 transform to hit without border-inset clip, hits=%+v", cardID, hitsBorder)
	}
	hitsSlop := surf.HitIndex().HitTest(48, 30, surf.WorkScene().Transforms, surf.WorkScene().Clips, geom.RectF{W: 400, H: 400}, nil)
	var hitCardSlop bool
	for _, h := range hitsSlop {
		if h.NodeID == uint64(cardID) {
			hitCardSlop = true
		}
	}
	if !hitCardSlop {
		t.Fatalf("expected 4px HitSlop pixel at (48, 30) to hit scrolled cardID=%d, hits=%+v", cardID, hitsSlop)
	}
	// Verify Canvas.PushTransform item's XF composes dynamically with parent scroll transform (tx=20, ty < 30).
	var foundCanvasXF bool
	for _, it := range surf.WorkScene().Items {
		if it.Geom[2] == 60 && it.Geom[3] == 20 {
			xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
			if xfIdx != 0 && surf.WorkScene().Transforms[xfIdx].H[1][3] < 30 {
				foundCanvasXF = true
			}
		}
	}
	if !foundCanvasXF {
		t.Fatalf("expected Canvas.PushTransform item XF to compose dynamically with parent scroll transform")
	}
}
