package ui

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
)

func TestHandleBlurProgressiveBackdropEmit(t *testing.T) {
	t.Parallel()

	progressive := NewState(true)
	dirX := NewState(float32(3))
	dirY := NewState(float32(-4))
	startFrac := NewState(float32(0.35))

	surf := rt.NewSurface(nil, 400, 300, 1)
	v := newView(surf, func(c *Ctx) {
		Box(c).Pos(20, 40).Size(Px(200), Px(80)).Blur(Blur{
			Radius:      14,
			Backdrop:    true,
			Progressive: progressive.Get(c),
			DirX:        dirX.Get(c),
			DirY:        dirY.Get(c),
			StartFrac:   startFrac.Get(c),
		})
	}, ViewOptions{DisableTasks: true})

	step := func() *scene.GPUScene {
		v.RebuildFrame()
		_, _ = v.StepFrame(8*time.Millisecond, 16*time.Millisecond)
		return surf.WorkScene()
	}

	assertBackdrop := func(ws *scene.GPUScene, wantR, wantDX, wantDY, wantStart float32) {
		t.Helper()
		var foundOp *scene.LayerOp
		for i := range ws.LayerOps {
			if ws.LayerOps[i].Kind == scene.LayerOpBackdrop {
				foundOp = &ws.LayerOps[i]
				break
			}
		}
		if foundOp == nil {
			t.Fatalf("missing LayerOpBackdrop in %+v", ws.LayerOps)
		}
		if foundOp.BlurRadius != wantR {
			t.Fatalf("LayerOp.BlurRadius = %v, want %v", foundOp.BlurRadius, wantR)
		}
		if math.Abs(float64(foundOp.ProgDir[0]-wantDX)) > 1e-5 || math.Abs(float64(foundOp.ProgDir[1]-wantDY)) > 1e-5 {
			t.Fatalf("LayerOp.ProgDir = %v, want [%v %v]", foundOp.ProgDir, wantDX, wantDY)
		}
		if math.Abs(float64(foundOp.ProgStartFrac-wantStart)) > 1e-5 {
			t.Fatalf("LayerOp.ProgStartFrac = %v, want %v", foundOp.ProgStartFrac, wantStart)
		}

		var foundItem *scene.Item
		for i := range ws.Items {
			k, _, _ := scene.UnpackItemKind(ws.Items[i].Kind)
			if k == scene.KindBackdrop {
				foundItem = &ws.Items[i]
				break
			}
		}
		if foundItem == nil {
			t.Fatalf("missing KindBackdrop item")
		}
		if math.Abs(float64(foundItem.Param[0]-wantR)) > 1e-5 ||
			math.Abs(float64(foundItem.Param[1]-wantDX)) > 1e-5 ||
			math.Abs(float64(foundItem.Param[2]-wantDY)) > 1e-5 ||
			math.Abs(float64(foundItem.Param[3]-wantStart)) > 1e-5 {
			t.Fatalf("KindBackdrop.Param = %v, want [%v %v %v %v]", foundItem.Param, wantR, wantDX, wantDY, wantStart)
		}
	}

	// 1. Non-unit diagonal direction is normalized to unit length (3/5, -4/5).
	assertBackdrop(step(), 14, 0.6, -0.8, 0.35)

	// 2. Zero direction with Progressive=true defaults to (0, -1), StartFrac clamps to [0, 1].
	dirX.Set(0)
	dirY.Set(0)
	startFrac.Set(1.5)
	assertBackdrop(step(), 14, 0, -1, 1)

	// 3. Disabling Progressive clears ProgDir and ProgStartFrac and triggers re-emit.
	progressive.Set(false)
	assertBackdrop(step(), 14, 0, 0, 0)
}
