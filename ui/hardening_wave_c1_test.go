package ui

import (
	"context"
	"image"
	"image/color"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

func TestWaveC1_UnifiedClockAndTimerHeap(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	afterCount := 0
	everyCount := 0
	baseGoroutines := runtime.NumGoroutine()

	v := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		After(c, true, 50*time.Millisecond, func() { afterCount++ })
		Every(c, true, 100*time.Millisecond, func() { everyCount++ })
		Box(c).Size(Px(32), Px(32))
	}, ViewOptions{DisableTasks: true})

	// Initial build happens at 0ms.
	if _, err := v.StepFrame(16*time.Millisecond, 0); err != nil {
		t.Fatalf("StepFrame 0ms: %v", err)
	}

	// Step past 50ms -> After fires once, Every not yet.
	if _, err := v.StepFrame(16*time.Millisecond, 60*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 60ms: %v", err)
	}
	if afterCount != 1 || everyCount != 0 {
		t.Fatalf("at 60ms: after=%d every=%d, want 1/0", afterCount, everyCount)
	}

	// Simulate a 10s stall jump -> Every catches up at most 1 tick cleanly (no catch-up storm).
	if _, err := v.StepFrame(16*time.Millisecond, 10*time.Second); err != nil {
		t.Fatalf("StepFrame 10s: %v", err)
	}
	if afterCount != 1 || everyCount != 1 {
		t.Fatalf("after 10s jump: after=%d every=%d, want 1/1", afterCount, everyCount)
	}
	if len(v.timerHeap) != 1 {
		t.Fatalf("expected 1 periodic timer left in min-heap after one-shot fired, got %d", len(v.timerHeap))
	}

	v.Detach()
	runtime.Gosched()
	time.Sleep(15 * time.Millisecond)
	if g := runtime.NumGoroutine(); g > baseGoroutines+2 {
		t.Fatalf("goroutine leak after Detach with timers: before=%d after=%d", baseGoroutines, g)
	}
}

func TestWaveC1_RequestFrameAndAnimateFloatZeroSpin(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	target := NewState(float32(0))
	var builds atomic.Int32
	var lastAnim float32
	var ctxRef *Ctx

	v := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		ctxRef = c
		builds.Add(1)
		lastAnim = AnimateFloat(c, target.Get(c), SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
		Box(c).Size(Px(32), Px(32)).Translate(lastAnim, 0)
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	if _, err := v.StepFrame(16*time.Millisecond, now); err != nil {
		t.Fatalf("init StepFrame: %v", err)
	}
	b0 := builds.Load()

	// RequestFrame marks VSync pending without immediate dirty build spin until next StepFrame.
	ctxRef.RequestFrame()
	if !v.hasNextFrame.Load() {
		t.Fatal("expected hasNextFrame=true after RequestFrame")
	}
	if v.needsBuild.Load() {
		t.Fatal("RequestFrame should defer rebuild to VSync promoteVSyncScopes, not spin needsBuild")
	}
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if builds.Load() != b0+1 {
		t.Fatalf("expected 1 rebuild on next VSync after RequestFrame, got %d -> %d", b0, builds.Load())
	}

	// Changing target registers driven channel and animates on StepFrame without dirty-scope spin between frames.
	target.Set(100)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if len(v.drivenChans) == 0 {
		t.Fatal("expected AnimateFloat in motion to register driven channel")
	}
	if v.hasAsyncDirtyScopes() {
		t.Fatal("AnimateFloat must not enqueue dirty scope continuously during build")
	}
	for range 4 {
		now += 16 * time.Millisecond
		_, _ = v.StepFrame(16*time.Millisecond, now)
	}
	if lastAnim <= 0 {
		t.Fatalf("expected AnimateFloat to advance across VSync frames, got %v", lastAnim)
	}
}

func TestWaveC1_AsyncL2StartDetachRace(t *testing.T) {
	for range 8 {
		sr := software.NewRenderer(64, 64, 1)
		v := NewHeadlessView(sr, 64, 64, 1, func(c *Ctx) {
			Box(c).Size(Px(32), Px(32))
		}, ViewOptions{DisableTasks: true})
		v.startAsyncL2()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 10 {
				v.Post(func() {})
				v.wakeL2()
			}
		}()
		go func() {
			defer wg.Done()
			v.Detach()
		}()
		wg.Wait()
		sr.Destroy()
	}
}

func TestWaveC1_StateComparableOklabAndLeafDetach(t *testing.T) {
	type cmpPair struct {
		A int
		B string
	}
	st := NewState(cmpPair{A: 1, B: "x"})
	var builds atomic.Int32
	v0 := NewHeadlessView(nil, 64, 64, 1, func(c *Ctx) {
		builds.Add(1)
		_ = st.Get(c)
		Box(c).Size(Px(16), Px(16))
	}, ViewOptions{DisableTasks: true})
	_, _ = v0.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	if builds.Load() != 1 {
		t.Fatalf("init builds=%d, want 1", builds.Load())
	}
	st.Set(cmpPair{A: 1, B: "x"})
	_, _ = v0.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if builds.Load() != 1 {
		t.Fatalf("equal struct Set triggered rebuild: builds=%d, want 1", builds.Load())
	}
	v0.Detach()

	// Premultiplied Oklab interpolation against transparent black must scale alpha & chromas without black fringe.
	mid := scene.OklabPremulLerp([4]float32{0, 0, 0, 0}, [4]float32{0.8, 0.2, 0.2, 1}, 0.5)
	if mid[3] < 0.45 || mid[3] > 0.55 || mid[0] <= mid[1] {
		t.Fatalf("unexpected OklabPremulLerp transparent midpoint: %+v", mid)
	}

	// TextState -> plain Text reuse detaches leaf subscription, and concurrent off-thread Set + StepFrame is race-free.
	sr := software.NewRenderer(128, 64, 1)
	defer sr.Destroy()
	usePlain := NewState(false)
	dynTxt := NewState("one")
	dynCol := NewState(RGBA(1, 0, 0, 1))
	v := NewHeadlessView(sr, 128, 64, 1, func(c *Ctx) {
		col := StateColor(c, dynCol)
		if usePlain.Get(c) {
			Box(c).Size(Px(128), Px(64)).Bg(RGBA(0, 1, 0, 1)).Body(func() {
				Text(c, "plain")
			})
		} else {
			Box(c).Size(Px(128), Px(64)).Bg(col).Body(func() {
				TextState(c, dynTxt)
			})
		}
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 20 {
			if i%2 == 0 {
				dynTxt.Set("two")
				dynCol.Set(RGBA(0, 0, 1, 1))
			} else {
				dynTxt.Set("three")
				dynCol.Set(RGBA(1, 0, 0, 1))
			}
			time.Sleep(time.Millisecond)
		}
	}()
	for i := range 10 {
		_, _ = v.StepFrame(16*time.Millisecond, time.Duration(32+i*16)*time.Millisecond)
	}
	wg.Wait()

	// Switch to plain Text + static Bg -> leaf subscriptions detach cleanly.
	usePlain.Set(true)
	_, _ = v.StepFrame(16*time.Millisecond, 256*time.Millisecond)
	if len(v.nodeLeafUnsubs) != 0 {
		t.Fatalf("expected all leaf unsubs detached after reuse as plain nodes, got %d", len(v.nodeLeafUnsubs))
	}
}

func TestWaveC1_SelectableSurvivesRebuild(t *testing.T) {
	sr := software.NewRenderer(200, 64, 1)
	defer sr.Destroy()

	tick := NewState(0)
	var txtNode NodeID
	v := NewHeadlessView(sr, 200, 64, 1, func(c *Ctx) {
		_ = tick.Get(c)
		h := Text(c, "hello selectable world").Size(Px(180), Px(32)).Selectable()
		txtNode = h.id
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	setNodeSelectionRange(v, txtNode, 2, 7)
	tick.Set(1)
	_, _ = v.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if tx := v.nodeText(txtNode); tx == nil || !tx.selectable || tx.selStart != 2 || tx.selEnd != 7 {
		t.Fatalf("expected selection (2,7) preserved across rebuild, got %+v", tx)
	}
}

func TestWaveC1_ContextDeepCleanIntermediateScope(t *testing.T) {
	themeKey := NewContext("light")
	theme := NewState("light")
	var leafValue string
	var leafBuilds, midBuilds atomic.Int32

	v := NewHeadlessView(nil, 64, 64, 1, func(c *Ctx) {
		Provide(c, themeKey, theme.Get(c), func() {
			Scope(c, func(c *Ctx) {
				midBuilds.Add(1)
				Scope(c, func(c *Ctx) {
					Scope(c, func(c *Ctx) {
						leafBuilds.Add(1)
						leafValue = Read(c, themeKey)
						Box(c).Size(Px(16), Px(16))
					})
				})
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	if leafValue != "light" || leafBuilds.Load() != 1 || midBuilds.Load() != 1 {
		t.Fatalf("unexpected initial state val=%q leaf=%d mid=%d", leafValue, leafBuilds.Load(), midBuilds.Load())
	}

	theme.Set("dark")
	_, _ = v.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if leafValue != "dark" || leafBuilds.Load() != 2 {
		t.Fatalf("expected context update through clean intermediate scopes, val=%q leafBuilds=%d", leafValue, leafBuilds.Load())
	}
}

func TestWaveC1_PresenceZeroIdleChannelSettleAndExiting(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	show := NewState(false)
	var btnNode NodeID
	var clicks atomic.Int32
	v := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		Box(c).Size(Px(128), Px(128)).Body(func() {
			Presence(c, show.Get(c), PresenceSpec{
				Enter: SpringSpec{Stiffness: 500, Damping: 40, Mass: 1},
				Exit:  SpringSpec{Stiffness: 500, Damping: 40, Mass: 1},
			}, func(c *Ctx, ps PresenceState) {
				Scope(c, func(c *Ctx) {
					btn := Box(c).Size(Px(60), Px(40)).Focusable().OnClick(func(*InputEvent) {
						clicks.Add(1)
					}).BindOpacity(ps.Progress)
					btnNode = btn.id
				})
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if btnNode != 0 || v.surf.ChannelBank().ActiveChannelCount != 0 {
		t.Fatalf("idle Presence should allocate 0 channels and 0 child nodes: btn=%d chans=%d", btnNode, v.surf.ChannelBank().ActiveChannelCount)
	}

	// Show -> allocates 1 spring channel and focusable child.
	show.Set(true)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if btnNode == 0 || !v.isNodeFocusable(btnNode) {
		t.Fatalf("expected mounted child focusable while visible, btn=%d", btnNode)
	}
	if got := v.surf.ChannelBank().ActiveChannelCount; got != 1 {
		t.Fatalf("expected 1 active channel while shown, got %d", got)
	}

	// Hide -> exiting suppresses focusability and hit/click delivery.
	show.Set(false)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if v.isNodeFocusable(btnNode) {
		t.Fatal("expected exiting Presence child to not be focusable")
	}
	v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 10, Button: 0})
	v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 10, Y: 10, Button: 0})
	if clicks.Load() != 0 {
		t.Fatalf("expected clicks blocked on exiting Presence subtree, got %d", clicks.Load())
	}

	// Stale settle notification from previous generation is ignored.
	for ch, ent := range v.settleScopes {
		origGen := ent.gen
		ent.gen = origGen + 99
		v.settleScopes[ch] = ent
		v.onChannelSettled(ch)
		if ent.mem.settled {
			t.Fatal("stale settle generation should have been ignored")
		}
		v.settleScopes[ch] = settleScopeEntry{scope: ent.scope, mem: ent.mem, gen: origGen}
		v.surf.SetNotifySettleSeq(ch, true)
	}

	// Advance until settled -> channel is released completely.
	for i := range 90 {
		now += 16 * time.Millisecond
		_, _ = v.StepFrame(16*time.Millisecond, now)
		if v.surf.ChannelBank().ActiveChannelCount == 0 {
			break
		}
		_ = i
	}
	if v.surf.ChannelBank().ActiveChannelCount != 0 {
		t.Fatalf("expected Presence channel released on settle, remaining=%d", v.surf.ChannelBank().ActiveChannelCount)
	}
}

func TestWaveC1_MotionDisambiguationSpecChangeAndOnSettle(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	keyed := false
	stiff := NewState(float32(300))
	tgt := NewState(float32(0))
	var chA, chB rt.ChannelID
	var settled atomic.Int32

	v := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		f1 := Spring(c, tgt.Get(c), SpringSpec{Stiffness: float64(stiff.Get(c)), Damping: 30, Mass: 1})
		chA, _, _ = vresolveFloatForTest(c, f1)
		_ = keyed
		Key(c, 7, func() {
			f2 := Spring(c, 50, SpringSpec{Stiffness: 400, Damping: 30, Mass: 1})
			chB, _, _ = vresolveFloatForTest(c, f2)
			OnSettle(c, f2, func() { settled.Add(1) })
		})
		// Intentional same-key sibling call inside same build frame must disambiguate instead of colliding.
		Key(c, 7, func() {
			f3 := Spring(c, 75, SpringSpec{Stiffness: 400, Damping: 30, Mass: 1})
			chC, _, _ := vresolveFloatForTest(c, f3)
			if chC == chB {
				t.Fatalf("duplicate keyed motion collided on channel %v", chC)
			}
		})
		Box(c).Size(Px(32), Px(32))
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	if !chA.Valid() || !chB.Valid() || chA == chB {
		t.Fatalf("invalid channels chA=%v chB=%v", chA, chB)
	}

	// Spec change re-sends AnimateChannelSeq cleanly.
	tgt.Set(100)
	stiff.Set(600)
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)

	// Already-at-target OnSettle fires without polling spin.
	if settled.Load() != 1 {
		t.Fatalf("expected OnSettle already at target to fire once without spinning, got %d", settled.Load())
	}
	if v.hasAsyncDirtyScopes() {
		t.Fatal("OnSettle should not continuously spin dirty scopes")
	}
}

func TestWaveC1_ScrollSeqSyncSpringDisposeAndUncontrolled(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	sc := NewScrollState()
	hasScroll := NewState(true)
	var onOffCalls int
	var lastOffY float32

	v := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		if hasScroll.Get(c) {
			Col(c).Size(Px(100), Px(100)).Scroll(ScrollOpts{
				State: sc,
				Axes:  ScrollVertical,
				OnOffset: func(_, y float32) {
					onOffCalls++
					lastOffY = y
				},
			}).Body(func() {
				Box(c).Size(Px(100), Px(600))
			})
		} else {
			Box(c).Size(Px(100), Px(100))
		}
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)

	// AnimateTo triggers spring rather than snapping immediately.
	sc.AnimateTo(0, 200)
	_, gotY := sc.Offset()
	if gotY != 200 {
		t.Fatalf("before drain Offset().y = %v, want pending target 200", gotY)
	}
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	_, midY := sc.Offset()
	if midY <= 0 || midY >= 200 {
		t.Fatalf("expected AnimateTo spring mid-flight offset in (0,200), got %v", midY)
	}
	if onOffCalls == 0 {
		t.Fatalf("expected ScrollOpts.OnOffset to fire during post-frame lifecycle, lastOffY=%v", lastOffY)
	}
	sc.Dispose()

	// Test uncontrolled scroll container channel release when HasScroll turns off.
	unctl := NewState(true)
	var unctlID NodeID
	v2 := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		h := Box(c).Size(Px(100), Px(100))
		unctlID = h.id
		if unctl.Get(c) {
			h.Scroll(ScrollOpts{Axes: ScrollVertical}).Body(func() {
				Box(c).Size(Px(100), Px(400))
			})
		}
	}, ViewOptions{DisableTasks: true})
	defer v2.Detach()
	_, _ = v2.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	sn := v2.scrolls[unctlID]
	if sn == nil || !sn.chY.Valid() {
		t.Fatalf("expected uncontrolled scroll channel created, sn=%+v", sn)
	}
	chY := sn.chY
	if _, ok := v2.surf.ChannelBank().Value(chY); !ok {
		t.Fatalf("expected uncontrolled scroll channel %v live in ChannelBank", chY)
	}
	unctl.Set(false)
	_, _ = v2.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if _, ok := v2.surf.ChannelBank().Value(chY); ok {
		t.Fatalf("expected uncontrolled scroll channel %v released after HasScroll cleared", chY)
	}
}

func TestWaveC1_TransformedLocalCoordsAndDnDQuery(t *testing.T) {
	sr := software.NewRenderer(200, 200, 1)
	defer sr.Destroy()

	var boxNode NodeID
	var dropLX, dropLY float32
	var gotDrop atomic.Bool

	v := NewHeadlessView(sr, 200, 200, 1, func(c *Ctx) {
		b := Box(c).Size(Px(100), Px(100)).Translate(40, 30).
			DragSource(DragSource{
				Threshold: 2,
				OnDragStart: func(*InputEvent) (DragPayload, bool) {
					return DragPayload{Local: "item", Operations: transfer.Copy}, true
				},
			}).
			DropTarget(DropTarget{
				OnDrop: func(de *DragEvent) bool {
					dropLX, dropLY = de.LocalX, de.LocalY
					gotDrop.Store(true)
					return true
				},
			})
		boxNode = b.id
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)

	// Force asyncL2=true read test for nodeLocalCoords + QueryDropTargets.
	v.asyncL2.Store(true)
	lx, ly := v.nodeLocalCoords(boxNode, 65, 55)
	if lx != 25 || ly != 25 {
		t.Fatalf("transformed nodeLocalCoords with asyncL2=true = (%v,%v), want (25,25)", lx, ly)
	}
	id, dlx, dly := v.findMatchingDropTarget(65, 55, nil, true, nil)
	if id != boxNode || dlx != 25 || dly != 25 {
		t.Fatalf("QueryDropTargets mismatch id=%d (%v,%v), want (%d, 25, 25)", id, dlx, dly, boxNode)
	}
	v.asyncL2.Store(false)

	// Dispatch drag start + drop without relying on global syncDragPtr.
	v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 40, Button: 0, Buttons: 1})
	v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 65, Y: 55, Buttons: 1})
	v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 65, Y: 55, Button: 0})
	if !gotDrop.Load() || dropLX != 25 || dropLY != 25 {
		t.Fatalf("expected drop hit at local (25,25), gotDrop=%v local=(%v,%v)", gotDrop.Load(), dropLX, dropLY)
	}
}

type proportionalIMEClient struct {
	text  string
	sel   input.TextSelection
	mk    input.TextRange
	hasMk bool
}

func (m *proportionalIMEClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	n := len(m.text)
	s := min(max(r.Start, 0), n)
	e := min(max(r.End, s), n)
	return m.text[s:e], input.TextRange{Start: s, End: e}
}
func (m *proportionalIMEClient) Selection() input.TextSelection { return m.sel }
func (m *proportionalIMEClient) MarkedRange() (input.TextRange, bool) {
	return m.mk, m.hasMk
}
func (m *proportionalIMEClient) ReplaceText(_ *input.TextRange, _ string) {}
func (m *proportionalIMEClient) SetMarkedText(_ *input.TextRange, _ string, _ input.TextRange) {
}
func (m *proportionalIMEClient) UnmarkText() {}
func (m *proportionalIMEClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	// Line 0: "abCD" at y=0 (w: 'a'=4, 'b'=6, 'C'=14, 'D'=14); Line 1: "xy" at y=20 (w: 'x'=10, 'y'=10)
	rects := []geom.RectF{
		{X: 0, Y: 0, W: 4, H: 16},
		{X: 4, Y: 0, W: 6, H: 16},
		{X: 10, Y: 0, W: 14, H: 16},
		{X: 24, Y: 0, W: 14, H: 16},
		{X: 0, Y: 20, W: 10, H: 16},
		{X: 10, Y: 20, W: 10, H: 16},
	}
	if r.Start == r.End {
		idx := min(max(r.Start, 0), len(rects)-1)
		return geom.RectF{X: rects[idx].X, Y: rects[idx].Y, W: 1, H: 16}, r, true
	}
	return rects[min(max(r.Start, 0), len(rects)-1)], r, true
}
func (m *proportionalIMEClient) IndexForPoint(_, _ float64) (int, bool) { return 0, true }

func TestWaveC1_IMESeqMonotonicAndProportionalBounds(t *testing.T) {
	c := &l1TextInputClient{}
	cl := &proportionalIMEClient{
		text: "abCDxy",
		sel:  input.TextSelection{Range: input.TextRange{Start: 1, End: 1}},
	}
	c.updateFromL2(10, 1, false, 0, cl, geom.RectF{W: 1, H: 16}, geom.RectF{})
	c.ReplaceText(nil, "z")
	seqAfterNode1 := c.seq
	if seqAfterNode1 == 0 {
		t.Fatal("expected non-zero optimistic seq")
	}

	// Switching focus to a new node must NOT reset seq back to 0.
	c.updateFromL2(11, 1, false, 0, cl, geom.RectF{W: 1, H: 16}, geom.RectF{})
	if c.seq < seqAfterNode1 {
		t.Fatalf("seq regressed across node switch: %d < %d", c.seq, seqAfterNode1)
	}

	// Proportional & multi-line bounds: first-line union of "abC" => X=0, W=24; line 1 index at (18, 25) => index 6.
	c.updateFromL2(11, 1, false, c.seq, cl, geom.RectF{W: 1, H: 16}, geom.RectF{})
	rect, _, ok := c.BoundsForRange(input.TextRange{Start: 0, End: 3})
	if !ok || rect.W != 24 || rect.Y != 0 {
		t.Fatalf("expected proportional union W=24 Y=0, got %+v", rect)
	}
	idx, okI := c.IndexForPoint(18, 25)
	if !okI || idx != 6 {
		t.Fatalf("expected multi-line IndexForPoint(18,25) = 6, got %d", idx)
	}
}

func TestWaveC1_SparseLifecycleHoverExitAndAsyncImage(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	showHover := NewState(true)
	var hoverExits atomic.Int32
	var anchorUnmounts atomic.Int32
	var imgLoaded atomic.Bool

	v := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		Col(c).Size(Px(128), Px(128)).Body(func() {
			Box(c).Size(Px(40), Px(40)).Anchor(func(a *NodeAnchor) {
				a.OnUnmount = func() { anchorUnmounts.Add(1) }
			}).FocusTrap().CaptureShortcuts(true)

			res := AsyncImage(c, "logo", func(context.Context) (image.Image, error) {
				img := image.NewRGBA(image.Rect(0, 0, 8, 8))
				for i := range 8 * 8 {
					img.SetRGBA(i%8, i/8, color.RGBA{R: 255, A: 255})
				}
				return img, nil
			})
			_ = res
			if r := c.Resources().Images; r != nil && !imgLoaded.Load() {
				imgLoaded.Store(true)
			}

			if showHover.Get(c) {
				Box(c).Size(Px(60), Px(60)).Input(Input{
					OnPointerHover: func(entered bool, _ *InputEvent) {
						if !entered {
							hoverExits.Add(1)
						}
					},
					OnLayoutHover: func(entered bool, _ *InputEvent) {
						if !entered {
							hoverExits.Add(1)
						}
					},
				})
			}
		})
	}, ViewOptions{})

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	_ = v.WaitTasks(context.Background())

	if len(v.focusTrapNodes) != 1 || len(v.layoutHoverNodes) != 1 || len(v.shortcutCaptureNodes) != 1 {
		t.Fatalf("expected sparse node registration counts 1/1/1, got %d/%d/%d",
			len(v.focusTrapNodes), len(v.layoutHoverNodes), len(v.shortcutCaptureNodes))
	}

	// Move pointer into hovered box (populates both hoverChain and via StepFrame layoutHoverChain), then unmount it.
	v.DispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 55})
	v.markEmitDirty()
	_, _ = v.StepFrame(16*time.Millisecond, 24*time.Millisecond)
	showHover.Set(false)
	_, _ = v.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if hoverExits.Load() == 0 {
		t.Fatal("expected unmounting hovered node to fire hover exit callback")
	}

	v.Detach()
	if anchorUnmounts.Load() == 0 || len(v.nodeAnchors) != 0 {
		t.Fatalf("expected nodeAnchor OnUnmount on Detach and empty map, unmounts=%d len=%d",
			anchorUnmounts.Load(), len(v.nodeAnchors))
	}
	if !imgLoaded.Load() {
		t.Fatal("expected Surface Resources().Images to be wired for AsyncImage")
	}
}
