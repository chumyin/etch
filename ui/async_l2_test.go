package ui

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
)

func TestAsyncL2Real30msStallZeroL1Drop(t *testing.T) {
	var txState *State[float32]
	var stallReq atomic.Bool
	var stallDone atomic.Bool
	var builds atomic.Int32
	stallStarted := make(chan struct{})

	v := NewHeadlessView(nil, 800, 600, 1, func(c *Ctx) {
		n := builds.Add(1)
		if txState == nil {
			txState = UseState(c, float32(0))
		}
		if stallReq.Load() && !stallDone.Swap(true) {
			close(stallStarted)
			time.Sleep(35 * time.Millisecond)
		}
		tx := Spring(c, txState.Get(c), SpringSnappy)
		Col(c).Size(Px(800), Px(600)).Bg(Hex(0x111827)).Body(func() {
			Box(c).Float().Pos(10, 10).Size(Px(100), Px(30)).Bg(Hex(0x3B82F6)).BindTranslateX(tx)
			Text(c, map[bool]string{false: "before", true: "after"}[n > 1])
		})
	}, ViewOptions{AsyncL2: true, DisableTasks: true})
	defer v.Detach()

	// Start L1 spring animation and trigger a real 35ms L2 rebuild stall on background actor.
	dt := 8 * time.Millisecond
	now := 16 * time.Millisecond
	txState.Set(180)
	// Wait briefly until first spring snapshot reaches L1.
	for range 20 {
		v.StepFrame(dt, now)
		now += dt
		if v.Surface().ChannelBank().ActiveChannelCount > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	stallReq.Store(true)
	v.Post(func() {
		v.markScopeDirtyFlag(1)
		v.markBuildDirty()
	})
	<-stallStarted

	// Drive 120Hz L1 ticks during the 35ms L2 sleep; L1 must never block and must render smoothly.
	l1RendersDuringStall := 0
	t0 := time.Now()
	for time.Since(t0) < 25*time.Millisecond {
		rendered, err := v.StepFrame(dt, now)
		now += dt
		if err != nil {
			t.Fatalf("StepFrame during L2 stall: %v", err)
		}
		if rendered {
			l1RendersDuringStall++
		}
		time.Sleep(4 * time.Millisecond)
	}
	if l1RendersDuringStall < 3 {
		t.Fatalf("expected >= 3 unblocked L1 renders during 35ms L2 rebuild stall, got %d", l1RendersDuringStall)
	}

	// Wait for the stalled L2 snapshot to finish publishing.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		_, _ = v.StepFrame(dt, now)
		now += dt
		if builds.Load() >= 2 && v.Surface().WorkScene().SnapGen >= 2 {
			return
		}
		time.Sleep(4 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for async L2 post-stall snapshot: builds=%d snapGen=%d", builds.Load(), v.Surface().WorkScene().SnapGen)
}

func TestAsyncL2ConcurrentEmitAndL1HitIndexRace(t *testing.T) {
	tick := NewState(0)
	v := NewHeadlessView(nil, 800, 600, 1, func(c *Ctx) {
		n := tick.Get(c)
		Col(c).Size(Px(800), Px(600)).Bg(Hex(0x0F172A)).Body(func() {
			for i := range 8 {
				Key(c, (n%2)*100+i, func() {
					Row(c).Size(Px(300), Px(40)).Bg(Hex(0x1E293B)).
						Focusable().
						Interactive(Style{}.Bg(Hex(0x334155))).
						OnClick(func(*InputEvent) {}).
						Access(Access{Role: input.RoleButton, Label: fmt.Sprintf("Btn-%d-%d", n, i)}).
						Body(func() {
							Text(c, fmt.Sprintf("Item %d-%d", n, i))
						})
				})
			}
		})
	}, ViewOptions{AsyncL2: true, DisableTasks: true})
	defer v.Detach()

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; ; i++ {
			select {
			case <-stop:
				return
			default:
				tick.Set(i)
				time.Sleep(250 * time.Microsecond)
			}
		}
	}()

	dt := 8 * time.Millisecond
	now := 16 * time.Millisecond
	for i := range 100 {
		y := float64(20 + (i%8)*40)
		v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 60, Y: y})
		if i%5 == 0 {
			v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 60, Y: y, Clicks: 1})
			v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 60, Y: y})
		}
		_, err := v.StepFrame(dt, now)
		if err != nil {
			t.Fatalf("StepFrame[%d]: %v", i, err)
		}
		now += dt
		time.Sleep(400 * time.Microsecond)
	}
	close(stop)
	<-done
}
