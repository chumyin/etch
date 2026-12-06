package ui_test

import (
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestRequestDrawRepaintsTargetWithoutRebuilding(t *testing.T) {
	builds := 0
	baseDraws := 0
	overDraws := 0
	var overKey ui.NodeKey
	var view *ui.View

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		view = c.View()
		overKey = c.KeyStrID("over")
		ui.Box(c.KeyStr("root")).Fill().Body(func() {
			ui.Box(c.KeyStr("base")).Fill().Draw(func(p *paint.Painter, bounds geom.RectF) {
				baseDraws++
				p.FillRect(bounds, paint.RGBA(1, 1, 1, 1))
			})
			ui.Box(c.KeyStr("over")).Float().Fill().PassThrough().DrawOver(func(p *paint.Painter, bounds geom.RectF) {
				overDraws++
				p.FillRect(geom.RectF{W: 2, H: 16}, paint.RGBA(0, 0, 0, 1))
			})
		})
	}, uitest.TestViewOptions{Width: 100, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatal(err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	b0, d0, o0 := builds, baseDraws, overDraws
	view.RequestDraw(overKey)
	tv.StepFrame(16 * time.Millisecond)
	if builds != b0 {
		t.Fatalf("RequestDraw rebuilt view: builds %d -> %d", b0, builds)
	}
	if baseDraws != d0 {
		t.Fatalf("RequestDraw repainted sibling Draw node: baseDraws %d -> %d", d0, baseDraws)
	}
	if overDraws != o0+1 {
		t.Fatalf("RequestDraw overDraws = %d -> %d, want +1", o0, overDraws)
	}
}

func TestRequestFrameAndRequestDrawAreThreadSafe(t *testing.T) {
	var overKey ui.NodeKey
	var view *ui.View
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		view = c.View()
		ui.Box(c.KeyStr("root")).Fill().Body(func() {
			over := ui.Box(c.KeyStr("over")).Float().Fill().PassThrough().DrawOver(func(p *paint.Painter, bounds geom.RectF) {
				p.FillRect(geom.RectF{W: 2, H: 16}, paint.RGBA(0, 0, 0, 1))
			})
			overKey = over.Key()
		})
	}, uitest.TestViewOptions{Width: 100, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatal(err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				view.RequestFrame()
				view.RequestDraw(overKey)
			}
		}
	}()
	for range 20 {
		tv.StepFrame(16 * time.Millisecond)
	}
	close(stop)
	wg.Wait()
}

func TestRequestDrawInsideDrawCallbackAnimatesWithoutMotionTracks(t *testing.T) {
	builds := 0
	draws := 0
	var contentKey ui.NodeKey
	var view *ui.View

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		view = c.View()
		ui.Box(c.KeyStr("root")).Fill().Body(func() {
			b := ui.Box(c.KeyStr("content")).Fill().Draw(func(p *paint.Painter, bounds geom.RectF) {
				draws++
				p.FillRect(bounds, paint.RGBA(1, 1, 1, 1))
				if draws < 5 {
					view.RequestDraw(contentKey)
				}
			})
			contentKey = b.Key()
		})
	}, uitest.TestViewOptions{Width: 100, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatal(err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	b0 := builds
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if builds != b0 {
		t.Fatalf("builds = %d -> %d, want 0 rebuilds during RequestDraw animation", b0, builds)
	}
	if draws != 5 {
		t.Fatalf("draws = %d, want 5", draws)
	}
	if tv.FramePending() {
		t.Fatal("expected FramePending() == false after final non-requesting Draw")
	}
}
