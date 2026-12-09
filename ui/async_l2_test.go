package ui

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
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

func TestCaseBSegmentReuseRefreshesTransformIdx(t *testing.T) {
	showSpin := NewState(false)
	label := NewState("value-0")
	scroll := NewScrollState()
	var labelID NodeID

	v := NewHeadlessView(nil, 800, 600, 1, func(c *Ctx) {
		Col(c).Size(Px(800), Px(600)).Bg(Hex(0xFFFFFF)).Body(func() {
			Scope(c, func(c *Ctx) {
				if showSpin.Get(c) {
					ang := Tween(c, true, 0, 6.28, motion.TweenSpec{Duration: time.Second, Repeat: -1}, 0)
					Box(c).Size(Px(24), Px(24)).Bg(Hex(0x3B82F6)).BindRotate(ang)
				}
			})
			Col(c).Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).Size(Px(800), Px(400)).Body(func() {
				h := TextState(c, label).Size(Px(120), Px(24)).Fg(Hex(0x111111))
				labelID = h.id
				Box(c).Size(Px(100), Px(800))
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	scrollYOffset := float32(42)
	dt := 8 * time.Millisecond
	now := 16 * time.Millisecond
	if _, err := v.StepFrame(dt, now); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}
	scroll.ScrollTo(0, scrollYOffset)
	now += dt
	if _, err := v.StepFrame(dt, now); err != nil {
		t.Fatalf("scroll StepFrame: %v", err)
	}
	tx0 := v.nodeText(labelID)
	if tx0 == nil || !tx0.segValid {
		t.Fatalf("expected valid retained TextState segment, got %+v", tx0)
	}

	// Mounting the rotating box shifts Scroll's transform slot via Case B reuse.
	showSpin.Set(true)
	now += dt
	if _, err := v.StepFrame(dt, now); err != nil {
		t.Fatalf("toggle StepFrame: %v", err)
	}

	// Fast-path TextState update must still target Scroll's live transform slot (TY == -42), never the spinner's slot.
	label.Set("value-1")
	now += dt
	if _, err := v.StepFrame(dt, now); err != nil {
		t.Fatalf("update StepFrame: %v", err)
	}
	ws := v.Surface().WorkScene()
	foundGlyphRun := false
	for _, it := range ws.Items {
		k, _, _ := scene.UnpackItemKind(it.Kind)
		if k != scene.KindGlyphRun {
			continue
		}
		foundGlyphRun = true
		gotXF, _ := scene.UnpackXFFlags(it.XFFlags)
		if int(gotXF) >= len(ws.Transforms) {
			t.Fatalf("TextState GlyphRun XFIdx=%d out of range (%d)", gotXF, len(ws.Transforms))
		}
		gotTY := ws.Transforms[gotXF].H[1][3]
		if gotTY != -scrollYOffset {
			t.Fatalf("TextState GlyphRun XFIdx=%d has TY=%v, want %v (Scroll transform)", gotXF, gotTY, -scrollYOffset)
		}
	}
	if !foundGlyphRun {
		t.Fatalf("expected at least one KindGlyphRun item in WorkScene (%d items)", len(ws.Items))
	}
}

func TestTextStateLiveUpdateAcrossAccessibilityToggle(t *testing.T) {
	showSpin := NewState(false)
	kpis := [4]*State[string]{
		NewState("$84,254"),
		NewState("2,431"),
		NewState("3.28%"),
		NewState("$94.12"),
	}
	scroll := NewScrollState()

	v := NewHeadlessView(nil, 1280, 800, 1, func(c *Ctx) {
		Col(c).Size(Px(1280), Px(800)).Bg(Hex(0xFFFFFF)).Body(func() {
			Scope(c, func(c *Ctx) {
				if showSpin.Get(c) {
					ang := Tween(c, true, 0, 6.28, motion.TweenSpec{Duration: time.Second, Repeat: -1}, 0)
					Box(c).Size(Px(24), Px(24)).Bg(Hex(0x3B82F6)).BindRotate(ang)
				}
			})
			Col(c).Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).Size(Px(1280), Px(720)).Body(func() {
				Row(c).Size(Px(1000), Px(140)).Gap(16).Body(func() {
					for k := range kpis {
						idx := k
						Key(c, idx, func() {
							Col(c).Size(Px(230), Px(140)).Bg(Hex(0xFAFAFA)).Body(func() {
								Text(c, fmt.Sprintf("Metric %d", idx)).Size(Px(120), Px(18)).Fg(Hex(0x64748B))
								TextState(c, kpis[idx]).Size(Px(160), Px(32)).Fg(Hex(0x0F172A))
							})
						})
					}
				})
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	dt := 8 * time.Millisecond
	now := 16 * time.Millisecond
	if _, err := v.StepFrame(dt, now); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}

	assertKpiGlyphRuns := func(phase string, wantTexts [4]string) {
		t.Helper()
		ws := v.Surface().WorkScene()
		var kpiRuns [4][]scene.Item
		for _, it := range ws.Items {
			k, _, _ := scene.UnpackItemKind(it.Kind)
			if k != scene.KindGlyphRun || it.Geom[1] < 40 {
				continue
			}
			card := int((it.Geom[0] + 10) / 246)
			if card >= 0 && card < 4 {
				kpiRuns[card] = append(kpiRuns[card], it)
			}
		}
		for i := range 4 {
			if len(kpiRuns[i]) != 1 {
				t.Fatalf("%s: card %d expected exactly 1 KindGlyphRun item, got %d (%+v)", phase, i, len(kpiRuns[i]), kpiRuns[i])
			}
			it := kpiRuns[i][0]
			wantCount := uint32(len([]rune(wantTexts[i])))
			if uint32(it.Geom[3]) != wantCount {
				t.Fatalf("%s: card %d glyph count = %v, want %d for %q", phase, i, it.Geom[3], wantCount, wantTexts[i])
			}
		}
	}

	// Frame 2: OS Accessibility becomes active (simulating _AXXMIGCopyAttributeValue) + spinner mounts.
	v.Surface().HandleEvent(input.SurfaceEvent{Kind: input.AccessibilityOn}, now)
	showSpin.Set(true)
	now += dt
	if _, err := v.StepFrame(dt, now); err != nil {
		t.Fatalf("ax+spin StepFrame: %v", err)
	}

	var latest [4]string
	for tick := 1; tick <= 10; tick++ {
		latest = [4]string{
			fmt.Sprintf("$%d,%03d", 84+tick, tick*13),
			fmt.Sprintf("%d", 2400+tick*17),
			fmt.Sprintf("3.%02d%%", 10+tick),
			fmt.Sprintf("$%d.%02d", 90+tick, tick*7),
		}
		for i := range 4 {
			kpis[i].Set(latest[i])
		}
		now += dt
		if _, err := v.StepFrame(dt, now); err != nil {
			t.Fatalf("ax tick %d StepFrame: %v", tick, err)
		}
	}
	assertKpiGlyphRuns("accessOn", latest)

	// Toggle AccessibilityOff and update again with different lengths; retained fast path must resume cleanly.
	v.Surface().HandleEvent(input.SurfaceEvent{Kind: input.AccessibilityOff}, now)
	now += dt
	if _, err := v.StepFrame(dt, now); err != nil {
		t.Fatalf("ax off StepFrame: %v", err)
	}
	latest = [4]string{"$99", "1,234,567", "9.99%", "$102.50"}
	for i := range 4 {
		kpis[i].Set(latest[i])
	}
	now += dt
	if _, err := v.StepFrame(dt, now); err != nil {
		t.Fatalf("post-ax-off tick StepFrame: %v", err)
	}
	assertKpiGlyphRuns("accessOff", latest)
}
