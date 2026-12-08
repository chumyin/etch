package engine_test

import (
	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	sysmenu "github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/sys/transfer"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func BenchmarkSurfaceParamFrame(b *testing.B) {
	benchmarkSurfaceParamFrame(b, probe.NewRecorder(false))
}

func BenchmarkSurfaceParamFrameMaskFrameOnly(b *testing.B) {
	benchmarkSurfaceParamFrame(b, probe.NewRecorderMask(probe.MaskFrame))
}

func BenchmarkSurfaceParamFrameProbeEnabled(b *testing.B) {
	benchmarkSurfaceParamFrame(b, probe.NewRecorder(true))
}

func TestSurfaceResidencyTimerStaleFireRace(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	var postCalls atomic.Int32
	var nowNS atomic.Int64
	nowNS.Store(int64(time.Second))

	surf := engine.NewSurface(engine.SurfaceOptions{
		Runtime:  rt,
		Renderer: software.NewRenderer(32, 32, 1),
		Now:      func() time.Duration { return time.Duration(nowNS.Load()) },
	})
	defer surf.Detach()

	surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  32,
		InitialHeight: 32,
		InitialScale:  1,
		Post: func(fn func()) {
			postCalls.Add(1)
			fn()
		},
	})

	// Schedule a timer at gen0, then simulate an already-fired callback from gen0
	// arriving after scheduleResidencyTimer cancelled or superseded it.
	engine.SurfaceScheduleResidencyTimerForTest(surf, 5*time.Second)
	staleGen, _ := engine.SurfaceResidencyTimerStateForTest(surf)

	// Supersede by cancelling (nextCheck <= 0) when timer is already stopped/cancelled,
	// or bumping generation as happens when Stop() returns false.
	curGen := engine.SurfaceBumpResidencyTimerGenForTest(surf)

	// Stale callback must not clear timerActive or post EvalResidency.
	engine.SurfaceOnResidencyTimerForTest(surf, staleGen)
	if postCalls.Load() != 0 {
		t.Fatalf("stale timer generation posted %d times, want 0", postCalls.Load())
	}
	_, active := engine.SurfaceResidencyTimerStateForTest(surf)
	if !active {
		t.Fatal("stale timer callback cleared timerActive for newer generation")
	}

	// Current generation callback fires cleanly and posts EvalResidency.
	engine.SurfaceOnResidencyTimerForTest(surf, curGen)
	if postCalls.Load() != 1 {
		t.Fatalf("current timer generation posted %d times, want 1", postCalls.Load())
	}

	// Exercise real concurrent timer expiry + rescheduling + cancellation under -race.
	for i := range 20 {
		nowNS.Add(int64(200 * time.Millisecond))
		engine.SurfaceScheduleResidencyTimerForTest(surf, time.Millisecond)
		if i%2 == 0 {
			nowNS.Add(int64(200 * time.Millisecond))
			engine.SurfaceScheduleResidencyTimerForTest(surf, 500*time.Millisecond)
		} else {
			engine.SurfaceScheduleResidencyTimerForTest(surf, 0)
		}
	}
}

func TestSurfaceEventClockIsolatedFromFutureTargetPresent(t *testing.T) {
	t.Parallel()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 160, Height: 120, Probe: probe.NewRecorder(false)})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Runtime.Probe.SetMask(probe.MaskFrame | probe.MaskInput)
	h.Surface.MarkDirty(content.DirtyTree)

	// Dispatch a SurfaceFrame with TargetPresent 16ms ahead of wall clock.
	h.SendEvent(driver.SurfaceEvent{
		Kind:          driver.SurfaceFrame,
		Timestamp:     100 * time.Millisecond,
		TargetPresent: 116 * time.Millisecond,
		RefreshPeriod: 16 * time.Millisecond,
	})
	// Subsequent input at 103ms must record 103ms, NOT clamped forward to 116ms.
	h.SendEvent(driver.SurfaceEvent{
		Kind:      driver.PointerMove,
		Timestamp: 103 * time.Millisecond,
		X:         10,
		Y:         10,
	})
	inputs := h.Runtime.Probe.RecentInputs(nil, 0)
	if len(inputs) == 0 || inputs[len(inputs)-1].Timestamp != 103*time.Millisecond {
		t.Fatalf("expected InputRecord.Timestamp=103ms (not clamped to 116ms), got %+v", inputs)
	}
}

func TestSurfaceInFrameMarkDirtyNoDoubleFrameReadyBlankConnRaceAndHooks(t *testing.T) {
	t.Parallel()
	// 1. In-frame MarkDirty during OnBuild/OnLayout/OnCommit must NOT queue a redundant second frame,
	//    and OnLayout!=nil with dirty==0 must NOT fire Ready() prematurely on a blank frame.
	var builds, layouts, commits, readyCount, fitCalls, detachCalls int
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width: 160, Height: 120,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				builds++
				s.MarkDirty(content.DirtyLayout | content.DirtyParam)
			},
			OnLayout: func(s *engine.Surface, _ content.DirtyScope) {
				layouts++
				s.MarkDirty(content.DirtyPaint)
			},
			OnCommit: func(s *engine.Surface, _ content.DirtyScope) {
				commits++
				s.MarkDirty(content.DirtyPaint | content.DirtyParam)
			},
			OnFit: func(s *engine.Surface) bool {
				fitCalls++
				return true
			},
			OnDetach: func(s *engine.Surface) {
				detachCalls++
				// Runtime and Conn must still be intact inside OnDetach.
				if s.Runtime() == nil || !engine.SurfaceHasConnForTest(s) {
					t.Error("expected Runtime and Conn intact inside OnDetach")
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	h.SetReady(func() { readyCount++ })

	// Idle frame with dirty==0 and OnLayout!=nil must NOT fire Ready().
	h.SendEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Timestamp: 4 * time.Millisecond})
	if readyCount != 0 || layouts != 0 {
		t.Fatalf("expected no Ready/Layout on blank dirty==0 frame, got ready=%d layouts=%d", readyCount, layouts)
	}

	// Single DirtyTree frame: OnBuild -> OnLayout -> OnCommit must fold in-frame dirty bits into 1 frame.
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(8 * time.Millisecond)
	if builds != 1 || layouts != 1 || commits != 1 || readyCount != 1 {
		t.Fatalf("unexpected counts after 1 frame: builds=%d layouts=%d commits=%d ready=%d", builds, layouts, commits, readyCount)
	}
	if h.ConnDirty() != content.DirtyNone || h.StepFrame(16*time.Millisecond) {
		t.Fatalf("expected 0 pending dirty/follow-up frame after in-frame folding, dirty=%v", h.ConnDirty())
	}

	// OnFit callback wired to Conn.Fit.
	if !h.HasConnFit() || !h.CallConnFit() || fitCalls != 1 {
		t.Fatalf("expected Conn.Fit wired to OnFit, fitCalls=%d", fitCalls)
	}

	// 2. Visible active rendering clears one-shot ResidencyLowMemory latch.
	h.Surface.MemoryWarning()
	if h.Surface.ResidencyTier() != driver.ResidencyLowMemory {
		t.Fatalf("expected ResidencyLowMemory, got %v", h.Surface.ResidencyTier())
	}
	h.Surface.MarkDirty(content.DirtyParam)
	h.StepFrame(24 * time.Millisecond)
	if h.Surface.ResidencyTier() != driver.ResidencyActive {
		t.Fatalf("expected visible active render to clear ResidencyLowMemory latch, got %v", h.Surface.ResidencyTier())
	}

	// 3. Concurrent MarkDirty + Detach under -race fires OnDetach cleanly once.
	surf := h.Surface
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 100 {
			surf.MarkDirty(content.DirtyParam)
		}
	}()
	h.Close()
	wg.Wait()
	if detachCalls != 1 {
		t.Fatalf("expected OnDetach once, got %d", detachCalls)
	}
}

func TestAccessSyncOffDropsNotificationsRemoveCompactsAndUpsertClones(t *testing.T) {
	t.Parallel()
	acc := engine.NewAccessSync()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  200,
		Height: 120,
		Callbacks: engine.Callbacks{
			OnAccess: func(s *engine.Surface) {
				acc.Flush(s)
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	// 1. Notifications queued while AccessibilityOn() == false are dropped on Flush and Reset.
	acc.Announce("drop-while-off")
	acc.Alert("alert-while-off")
	if acc.Flush(h.Surface) {
		t.Fatal("expected Flush to return false while AccessibilityOff")
	}
	if announces, alerts := engine.AccessSyncPendingNotificationsForTest(acc); announces != 0 || alerts != 0 {
		t.Fatalf("expected announces/alerts cleared when AccessibilityOff, got %d %d", announces, alerts)
	}
	acc.Announce("drop-on-reset")
	acc.Alert("alert-on-reset")
	acc.Reset()
	if announces, alerts := engine.AccessSyncPendingNotificationsForTest(acc); announces != 0 || alerts != 0 {
		t.Fatalf("expected announces/alerts cleared on Reset, got %d %d", announces, alerts)
	}

	// 2. Remove churn compacts desiredOrder proactively.
	for i := uint64(1); i <= 40; i++ {
		acc.Upsert(driver.AccessNode{ID: i, Role: driver.RoleButton, Label: "btn"})
	}
	for i := uint64(1); i <= 38; i++ {
		acc.Remove(i)
	}
	if orderLen, desiredLen := engine.AccessSyncDesiredCountsForTest(acc); orderLen > desiredLen*2+16 {
		t.Fatalf("expected desiredOrder compacted on churn, len=%d desired=%d", orderLen, desiredLen)
	}

	// 3. Upsert clones slice fields so caller mutation cannot alias desired or corrupt diffs.
	controls := []uint64{10}
	described := []uint64{11}
	errMsgs := []uint64{12}
	runs := []driver.AccessTextRun{{Family: "Mono", Start: 0, End: 2}}
	boxes := []driver.AccessLineBox{{Line: 0, Count: 1, Bounds: driver.RectF{W: 20, H: 14}}}
	acc.Upsert(driver.AccessNode{
		ID:           99,
		Role:         driver.RoleTextField,
		Label:        "Field",
		Controls:     controls,
		DescribedBy:  described,
		ErrorMessage: errMsgs,
		TextRuns:     runs,
		LineBoxes:    boxes,
	})
	// Turn accessibility on and commit node 99.
	h.SendEvent(driver.SurfaceEvent{Kind: driver.AccessibilityOn})
	h.Surface.MarkDirty(content.DirtyAccess)
	h.StepFrame(8 * time.Millisecond)

	// Caller mutates all original slices BEFORE second Upsert.
	controls[0] = 777
	described[0] = 888
	errMsgs[0] = 999
	runs[0].Family = "Mutated"
	boxes[0].Line = 42

	acc.Upsert(driver.AccessNode{
		ID:           99,
		Role:         driver.RoleTextField,
		Label:        "Field",
		Controls:     controls,
		DescribedBy:  described,
		ErrorMessage: errMsgs,
		TextRuns:     runs,
		LineBoxes:    boxes,
	})
	_, genBefore := h.AccessTree()
	if !acc.Flush(h.Surface) {
		t.Fatal("expected Flush to detect update when caller mutated slices after prior Upsert")
	}
	treeAfter, genAfter := h.AccessTree()
	if genAfter <= genBefore || treeAfter == nil {
		t.Fatalf("expected updated access tree gen > %d, got %d", genBefore, genAfter)
	}
	var found *driver.AccessNode
	for i := range treeAfter.Nodes {
		if treeAfter.Nodes[i].ID == 99 {
			found = &treeAfter.Nodes[i]
			break
		}
	}
	if found == nil || len(found.Controls) != 1 || found.Controls[0] != 777 || found.TextRuns[0].Family != "Mutated" {
		t.Fatalf("expected updated cloned fields in committed AccessTree, got %+v", found)
	}
}

type testTextInputClient struct{}

func (*testTextInputClient) TextForRange(r driver.TextRange) (string, driver.TextRange) {
	return "", r
}
func (*testTextInputClient) Selection() driver.TextSelection { return driver.TextSelection{} }
func (*testTextInputClient) MarkedRange() (driver.TextRange, bool) {
	return driver.TextRange{}, false
}
func (*testTextInputClient) ReplaceText(*driver.TextRange, string)                     {}
func (*testTextInputClient) SetMarkedText(*driver.TextRange, string, driver.TextRange) {}
func (*testTextInputClient) UnmarkText()                                               {}
func (*testTextInputClient) BoundsForRange(driver.TextRange) (driver.RectF, driver.TextRange, bool) {
	return driver.RectF{}, driver.TextRange{}, false
}
func (*testTextInputClient) IndexForPoint(float64, float64) (int, bool) { return 0, false }

type standaloneInputStub struct {
	cursor   driver.Cursor
	textIn   driver.TextInputState
	tree     *driver.AccessTree
	deltaCnt int
}

func (s *standaloneInputStub) SetCursor(c driver.Cursor)                { s.cursor = c }
func (s *standaloneInputStub) SetTextInput(t driver.TextInputState)     { s.textIn = t }
func (s *standaloneInputStub) UpdateAccessibility(t *driver.AccessTree) { s.tree = t }
func (s *standaloneInputStub) ApplyAccessibilityDelta(d *driver.AccessDelta) {
	s.tree = d.Apply(s.tree)
	s.deltaCnt++
}
func (s *standaloneInputStub) StartDataDrag(driver.DragRequest) {}
func (s *standaloneInputStub) CancelDataDrag()                  {}
func (s *standaloneInputStub) SetDropFormats([]transfer.Format) {}
func (s *standaloneInputStub) Send(ev driver.SurfaceEvent) driver.EventOutcome {
	return driver.OutcomeIgnored
}
func (s *standaloneInputStub) Clock() time.Duration { return 0 }

func TestSurfaceTargetStandaloneWithoutConnOrWindow(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	acc := engine.NewAccessSync()
	inp := &standaloneInputStub{}
	readyCount := 0
	var lastEnv content.Env

	s := engine.NewSurface(engine.SurfaceOptions{
		Runtime:          rt,
		NoResidencyTimer: true,
		Callbacks: engine.Callbacks{
			OnBuild: func(surf *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree != 0 {
					acc.Upsert(driver.AccessNode{ID: 1, Role: driver.RoleTextField, Label: "Standalone", Value: "Standalone"})
				}
			},
			OnEnvChanged: func(_ *engine.Surface, env content.Env, _ content.EnvMask) {
				lastEnv = env
			},
			OnAccess: func(surf *engine.Surface) {
				acc.Flush(surf)
			},
		},
	})
	defer s.Detach()

	tgt := engine.SurfaceTarget{
		InitialWidth:  160,
		InitialHeight: 90,
		InitialScale:  1,
		InitialEnv:    content.Env{AccessibilityOn: true, Scale: 1},
		OnReady:       func() { readyCount++ },
	}
	engine.SetSurfaceTargetInputForTest(&tgt, inp)
	s.AttachTarget(tgt)
	if engine.SurfaceHasConnForTest(s) {
		t.Fatal("expected standalone SurfaceTarget not to synthesize content.Conn")
	}

	s.MarkDirty(content.DirtyTree | content.DirtyAccess)
	s.StepFrame(driver.SurfaceEvent{Timestamp: 8 * time.Millisecond})
	if readyCount != 1 {
		t.Fatalf("expected OnReady called once on standalone SurfaceTarget, got %d", readyCount)
	}
	if !inp.textIn.Active || inp.textIn.Text != "Standalone" {
		t.Fatalf("expected IME routed through SurfaceTarget.Input, got %+v", inp.textIn)
	}
	if inp.deltaCnt == 0 || inp.tree == nil || len(inp.tree.Nodes) != 1 || inp.tree.Nodes[0].Label != "Standalone" {
		t.Fatalf("expected AccessSync routed through SurfaceTarget.Input, tree=%+v deltaCnt=%d", inp.tree, inp.deltaCnt)
	}

	// Standalone Resize, SetEnv, and Capture work without Host or Conn.
	s.Resize(200, 100, 2)
	if s.Viewport() != image.Rect(0, 0, 400, 200) || s.Scale() != 2 {
		t.Fatalf("unexpected Resize viewport=%v scale=%v", s.Viewport(), s.Scale())
	}
	s.SetEnv(content.Env{Dark: true, Scale: 2, AccessibilityOn: true}, content.EnvDark)
	if !s.Env().Dark || !lastEnv.Dark {
		t.Fatalf("expected standalone Env.Dark=true, got env=%+v last=%+v", s.Env(), lastEnv)
	}
	s.StepFrame(driver.SurfaceEvent{Timestamp: 16 * time.Millisecond})
	w, h, pix := s.Capture()
	if w != 400 || h != 200 || len(pix) != w*h*4 {
		t.Fatalf("expected standalone Capture 400x200, got %dx%d len=%d", w, h, len(pix))
	}
}

func TestSurfaceAndHarnessInteractionSeams(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.SetCursor(input.CursorText)
	if got := h.Cursor(); got != input.CursorText {
		t.Fatalf("Cursor = %v, want CursorText", got)
	}

	client := &testTextInputClient{}
	wantCaret := geom.RectF{X: 12, Y: 24, W: 2, H: 18}
	h.Surface.SetTextInput(input.TextInputState{
		Active:  true,
		Purpose: input.TextPurposeSearch,
		Caret:   wantCaret,
		Text:    "etch",
		Start:   1,
		End:     4,
		Client:  client,
	})
	gotIME := h.TextInputState()
	if !gotIME.Active || gotIME.Caret != wantCaret || gotIME.Client != client || gotIME.Purpose != input.TextPurposeSearch {
		t.Fatalf("TextInputState mismatch: %+v", gotIME)
	}

	var doneRes transfer.Result
	h.Surface.StartDataDrag(input.DragRequest{
		Data:       transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("drag")))),
		Operations: transfer.Copy | transfer.Move,
		X:          10,
		Y:          20,
		Done:       func(r transfer.Result) { doneRes = r },
	})
	if req := h.DataDrag(); req == nil || req.X != 10 {
		t.Fatalf("expected active DataDrag, got %+v", req)
	}
	h.FinishDataDrag(transfer.Result{Operation: transfer.Copy})
	if doneRes.Operation != transfer.Copy || h.DataDrag() != nil {
		t.Fatalf("FinishDataDrag mismatch: done=%+v drag=%+v", doneRes, h.DataDrag())
	}
	h.Surface.StartDataDrag(input.DragRequest{Operations: transfer.Move})
	h.Surface.CancelDataDrag()
	if h.DataDrag() != nil {
		t.Fatalf("CancelDataDrag did not clear drag")
	}

	h.Surface.SetDropFormats([]transfer.Format{transfer.Text, transfer.FileList})

	h.SetAccessibility(true)
	if !h.Surface.AccessibilityOn() {
		t.Fatal("expected AccessibilityOn after SetAccessibility(true)")
	}
	acc := engine.NewAccessSync()
	acc.Upsert(input.AccessNode{ID: 1, Role: input.RoleButton, Label: "Run"})
	acc.Flush(h.Surface)
	tree, _ := h.AccessTree()
	if tree == nil || len(tree.Nodes) != 1 || tree.Nodes[0].Label != "Run" {
		t.Fatalf("unexpected AccessTree: %+v", tree)
	}
	h.SetAccessibility(false)
	if h.Surface.AccessibilityOn() {
		t.Fatal("expected !AccessibilityOn after SetAccessibility(false)")
	}

	var capEvents []bool
	s := engine.NewSurface(engine.SurfaceOptions{Runtime: h.Runtime, NoResidencyTimer: true})
	defer s.Detach()
	s.AttachTarget(engine.SurfaceTarget{
		InitialWidth:      100,
		InitialHeight:     100,
		InitialScale:      1,
		OnShortcutCapture: func(on bool) { capEvents = append(capEvents, on) },
	})
	s.SetShortcutCapture(true)
	s.SetShortcutCapture(true) // idempotent
	s.SetShortcutCapture(false)
	if s.ShortcutCapture() || len(capEvents) != 2 || !capEvents[0] || capEvents[1] {
		t.Fatalf("unexpected OnShortcutCapture sequence: active=%v events=%v", s.ShortcutCapture(), capEvents)
	}

	// AccessibilityOn() strictly reflects toggled AccessibilityOff even if InitialEnv started true.
	var envChanges int
	s2 := engine.NewSurface(engine.SurfaceOptions{
		Runtime:          h.Runtime,
		NoResidencyTimer: true,
		Callbacks: engine.Callbacks{
			OnEnvChanged: func(_ *engine.Surface, env input.Env, mask input.EnvMask) {
				if mask&input.EnvAccessibility != 0 {
					envChanges++
				}
			},
		},
	})
	s2.AttachTarget(engine.SurfaceTarget{
		InitialWidth:      100,
		InitialHeight:     100,
		InitialScale:      1,
		InitialEnv:        input.Env{AccessibilityOn: true, Scale: 1},
		OnShortcutCapture: func(on bool) { capEvents = append(capEvents, on) },
	})
	s2.SetShortcutCapture(true)
	engine.SurfaceApplyAccessibilityForTest(s2, false, 0, true)
	if s2.AccessibilityOn() || envChanges == 0 {
		t.Fatalf("expected AccessibilityOn=false after AccessibilityOff and OnEnvChanged notified (on=%v envChanges=%d)", s2.AccessibilityOn(), envChanges)
	}
	// Detach cleanly notifies OnShortcutCapture(false).
	capLenBefore := len(capEvents)
	s2.Detach()
	if len(capEvents) != capLenBefore+1 || capEvents[len(capEvents)-1] {
		t.Fatalf("Detach did not notify OnShortcutCapture(false): events=%v", capEvents)
	}

	// Harness DropFormats & ShortcutCapture + Surface.LastPointerPos + AccessSync no-op Upsert.
	h.Surface.SetDropFormats([]transfer.Format{transfer.Text})
	if fmts := h.DropFormats(); len(fmts) != 1 || fmts[0] != transfer.Text {
		t.Fatalf("Harness.DropFormats = %v, want [text/plain]", fmts)
	}
	h.Surface.SetShortcutCapture(true)
	if !h.ShortcutCapture() {
		t.Fatal("expected Harness.ShortcutCapture = true")
	}
	h.Surface.SetShortcutCapture(false)
	h.SendEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 42, Y: 77})
	if px, py, okP := h.Surface.LastPointerPos(); !okP || px != 42 || py != 77 {
		t.Fatalf("LastPointerPos = (%v,%v,%v), want (42,77,true)", px, py, okP)
	}
	h.SendEvent(driver.SurfaceEvent{Kind: driver.PointerLeave})
	if _, _, okP := h.Surface.LastPointerPos(); okP {
		t.Fatal("expected LastPointerPos ok=false after PointerLeave")
	}
	syncTest := engine.NewAccessSync()
	an := input.AccessNode{ID: 7, Role: input.RoleButton, Label: "Save", Controls: []uint64{8}}
	syncTest.Upsert(an)
	engine.SetAccessSyncDirtyForTest(syncTest, false)
	if allocs := testing.AllocsPerRun(20, func() {
		syncTest.Upsert(an)
	}); allocs != 0 || engine.AccessSyncDirtyForTest(syncTest) {
		t.Fatalf("expected 0 allocs and dirty=false on identical AccessSync.Upsert, got allocs=%v dirty=%v", allocs, engine.AccessSyncDirtyForTest(syncTest))
	}
}

func TestSurfaceExcludesDevHostWaitFromAppJank(t *testing.T) {
	t.Parallel()
	// TODO(lavender-wave3): wire Lavender FrameWait/DevHost IPC wait spy onto rt.Surface.
	spy := software.NewRenderer(120, 90, 1)
	rec := probe.NewRecorderMask(probe.MaskFrame | probe.MaskPhases | probe.MaskJank)
	rt := engine.NewRuntime(engine.RuntimeOptions{Probe: rec})
	defer rt.Close()

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Runtime:   rt,
		Width:     120,
		Height:    90,
		Renderer:  spy,
		RefreshHz: 120,
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	// Warm up past initial cold-resume frame.
	h.Surface.MarkDirty(content.DirtyPaint)
	if !h.StepFrame(8 * time.Millisecond) {
		t.Fatal("warmup StepFrame did not run")
	}

	// Frame with 15ms DevHost IPC wait on an 8.33ms budget must NOT flag app JANK.
	spy.sleep.Store(int64(15 * time.Millisecond))
	spy.reportHost.Store(true)
	h.Surface.MarkDirty(content.DirtyPaint)
	if !h.StepFrame(8 * time.Millisecond) {
		t.Fatal("host-wait StepFrame did not run")
	}
	recs := rec.Recent(nil)
	last := recs[len(recs)-1]
	if last.Flags&probe.FrameFlagJank != 0 {
		t.Fatalf("expected no FrameFlagJank for DevHost wait frame, got flags=%v total=%v hostWait=%v",
			last.Flags, last.Total, last.HostWait)
	}
	if last.HostWait < 15*time.Millisecond {
		t.Fatalf("HostWait = %v, want >= 15ms", last.HostWait)
	}
	if last.Total >= 8*time.Millisecond {
		t.Fatalf("Total = %v, want < 8ms with HostWait excluded", last.Total)
	}

	// Frame with 15ms real encode/render work MUST flag JANK.
	spy.reportHost.Store(false)
	h.Surface.MarkDirty(content.DirtyPaint)
	if !h.StepFrame(8 * time.Millisecond) {
		t.Fatal("real-jank StepFrame did not run")
	}
	recs = rec.Recent(nil)
	last = recs[len(recs)-1]
	if last.Flags&probe.FrameFlagJank == 0 {
		t.Fatalf("expected FrameFlagJank when real GPU/encode stalls 15ms, got total=%v flags=%v", last.Total, last.Flags)
	}
}
