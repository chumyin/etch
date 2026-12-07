package ui_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func waitUntilDone(t *testing.T, v *ui.View, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	if err := v.WaitTasks(ctx); err != nil {
		t.Fatalf("WaitTasks: %v (active=%d)", err, v.ActiveTasks())
	}
}

func waitChan(t *testing.T, ch <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", label)
	}
}

func TestTaskMountStateWriteAndUnmountCancel(t *testing.T) {
	t.Parallel()

	enabled := ui.NewState(true)
	status := ui.NewState("loading")
	startedCh := make(chan struct{})
	canceledCh := make(chan struct{})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(240), ui.Px(80)).Body(func() {
			if enabled.Get(c) {
				ui.Task(c, "fetch", func(ctx context.Context) {
					close(startedCh)
					status.Set("loaded")
					<-ctx.Done()
					close(canceledCh)
				})
			}
			ui.TextState(c, status, text.Style{Size: 14}).Fg(ui.Hex(0xFFFFFF))
		})
	}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	waitChan(t, startedCh, "task start")

	// Give the goroutine a brief moment to execute status.Set if scheduled after startedCh close.
	deadline := time.Now().Add(2 * time.Second)
	for status.Peek() != "loaded" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if status.Peek() != "loaded" {
		t.Fatalf("status = %q, want loaded", status.Peek())
	}
	tv.StepFrame(16 * time.Millisecond)

	if got := tv.View.ActiveTasks(); got != 1 {
		t.Fatalf("ActiveTasks = %d, want 1", got)
	}

	// Conditional branch unmounts Task -> cancels ctx without blocking UI thread.
	enabled.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	waitChan(t, canceledCh, "task unmount cancel")
	waitUntilDone(t, tv.View, 2*time.Second)

	if got := tv.View.ActiveTasks(); got != 0 {
		t.Fatalf("ActiveTasks after unmount = %d, want 0", got)
	}
}

func TestTaskKeyChangeCancelsPreviousAndRestarts(t *testing.T) {
	t.Parallel()

	query := ui.NewState("a")
	tick := ui.NewState(0)
	result := ui.NewState("")

	var (
		mu         sync.Mutex
		starts     []string
		startedA   = make(chan struct{})
		canceledA  = make(chan struct{})
		startedB   = make(chan struct{})
		releaseB   = make(chan struct{})
		staleWrote atomic.Bool
	)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = tick.Get(c)
		q := query.Get(c)
		ui.Col(c).Size(ui.Px(240), ui.Px(80)).Body(func() {
			ui.Task(c, q, func(ctx context.Context) {
				mu.Lock()
				starts = append(starts, q)
				mu.Unlock()
				if q == "a" {
					close(startedA)
					<-ctx.Done()
					if ctx.Err() == nil {
						staleWrote.Store(true)
						result.Set("stale-a")
					}
					close(canceledA)
					return
				}
				close(startedB)
				<-releaseB
				if ctx.Err() == nil {
					result.Set("fresh-b")
				}
			})
			ui.Text(c, result.Get(c), text.Style{Size: 14}).Fg(ui.Hex(0xFFFFFF))
		})
	}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer func() {
		select {
		case <-releaseB:
		default:
			close(releaseB)
		}
		tv.Close()
		waitUntilDone(t, tv.View, 2*time.Second)
	}()

	tv.StepFrame(0)
	waitChan(t, startedA, "start of key a")

	// Rebuilding with unchanged key must NOT restart Task "a".
	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	tick.Set(2)
	tv.StepFrame(16 * time.Millisecond)

	mu.Lock()
	countBeforeSwitch := len(starts)
	mu.Unlock()
	if countBeforeSwitch != 1 {
		t.Fatalf("starts before key switch = %d, want 1", countBeforeSwitch)
	}

	// Changing key "a" -> "b" cancels "a" and starts "b".
	query.Set("b")
	tv.StepFrame(16 * time.Millisecond)
	waitChan(t, canceledA, "cancel of key a")
	waitChan(t, startedB, "start of key b")

	close(releaseB)
	deadline := time.Now().Add(2 * time.Second)
	for result.Peek() != "fresh-b" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if result.Peek() != "fresh-b" {
		t.Fatalf("result = %q, want fresh-b", result.Peek())
	}
	if staleWrote.Load() {
		t.Fatal("canceled task attempted stale write")
	}

	// Unchanged key "b" rebuilds still do not restart.
	tick.Set(3)
	tv.StepFrame(16 * time.Millisecond)
	mu.Lock()
	finalStarts := append([]string(nil), starts...)
	mu.Unlock()
	if len(finalStarts) != 2 || finalStarts[0] != "a" || finalStarts[1] != "b" {
		t.Fatalf("starts = %v, want [a b]", finalStarts)
	}
}

func TestTaskDetachCancelsAndWaitTasksTimeout(t *testing.T) {
	t.Parallel()

	ctxCanceledCh := make(chan struct{})
	unblockExit := make(chan struct{})
	startedCh := make(chan struct{})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Task(c, 1, func(ctx context.Context) {
			close(startedCh)
			<-ctx.Done()
			close(ctxCanceledCh)
			<-unblockExit
		})
	}, uitest.TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}

	tv.StepFrame(0)
	waitChan(t, startedCh, "task start")

	// Detach must cancel ctx immediately without blocking on goroutine exit.
	detachStart := time.Now()
	tv.Close()
	if elapsed := time.Since(detachStart); elapsed > 500*time.Millisecond {
		t.Fatalf("Detach blocked for %v; expected non-blocking cancel", elapsed)
	}
	waitChan(t, ctxCanceledCh, "task ctx canceled on Detach")

	shortCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := tv.View.WaitTasks(shortCtx); err != context.DeadlineExceeded {
		t.Fatalf("WaitTasks(shortTimeout) = %v, want context.DeadlineExceeded", err)
	}

	close(unblockExit)
	waitUntilDone(t, tv.View, 2*time.Second)
}

func TestTaskParentContextCancellation(t *testing.T) {
	t.Parallel()

	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()

	startedCh := make(chan struct{})
	canceledCh := make(chan struct{})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Task(c, "bg", func(ctx context.Context) {
			close(startedCh)
			<-ctx.Done()
			close(canceledCh)
		})
	}, uitest.TestViewOptions{
		Width:   160,
		Height:  80,
		Scale:   1,
		Backend: "software",
		Context: parentCtx,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	waitChan(t, startedCh, "task start")

	parentCancel()
	waitChan(t, canceledCh, "parent context cancel")
	waitUntilDone(t, tv.View, 2*time.Second)
}

func TestTaskForReorderPreservesAndFilterCancels(t *testing.T) {
	t.Parallel()

	items := ui.NewState([]int{1, 2, 3})
	var (
		mu       sync.Mutex
		starts   = map[int]int{}
		canceled = map[int]chan struct{}{
			1: make(chan struct{}),
			2: make(chan struct{}),
			3: make(chan struct{}),
		}
		allStarted sync.WaitGroup
	)
	allStarted.Add(3)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(240), ui.Px(160)).Body(func() {
			ui.For(c, items.Get(c), func(id int) int { return id }, func(c *ui.Ctx, id int) {
				ui.Task(c, id, func(ctx context.Context) {
					mu.Lock()
					starts[id]++
					isFirst := starts[id] == 1
					mu.Unlock()
					if isFirst {
						allStarted.Done()
					}
					<-ctx.Done()
					close(canceled[id])
				})
				ui.Row(c).Size(ui.Fill, ui.Px(24))
			})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	doneStart := make(chan struct{})
	go func() {
		allStarted.Wait()
		close(doneStart)
	}()
	waitChan(t, doneStart, "all For tasks start")

	// Reordering preserves scopes and must not restart or cancel tasks.
	items.Set([]int{3, 1, 2})
	tv.StepFrame(16 * time.Millisecond)

	mu.Lock()
	for _, id := range []int{1, 2, 3} {
		if starts[id] != 1 {
			mu.Unlock()
			t.Fatalf("after reorder starts[%d] = %d, want 1", id, starts[id])
		}
	}
	mu.Unlock()

	select {
	case <-canceled[2]:
		t.Fatal("task 2 canceled unexpectedly during reorder")
	default:
	}

	// Filtering out item 2 cancels only item 2's task; 1 and 3 keep running.
	items.Set([]int{3, 1})
	tv.StepFrame(16 * time.Millisecond)
	waitChan(t, canceled[2], "task 2 cancel on filter")

	deadline := time.Now().Add(2 * time.Second)
	for tv.View.ActiveTasks() != 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := tv.View.ActiveTasks(); got != 2 {
		t.Fatalf("ActiveTasks after filtering 1 of 3 = %d, want 2", got)
	}
	select {
	case <-canceled[1]:
		t.Fatal("task 1 canceled unexpectedly")
	case <-canceled[3]:
		t.Fatal("task 3 canceled unexpectedly")
	default:
	}

	tv.Close()
	waitUntilDone(t, tv.View, 2*time.Second)
}

func TestTaskAuditParitySuppressesSideEffects(t *testing.T) {
	t.Parallel()

	var launchCount atomic.Int32
	startedCh := make(chan struct{})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(200), ui.Px(80)).Bg(ui.Hex(0x1E293B)).Body(func() {
			ui.Task(c, "once", func(ctx context.Context) {
				if launchCount.Add(1) == 1 {
					close(startedCh)
				}
				<-ctx.Done()
			})
			ui.Text(c, "hello", text.Style{Size: 14}).Fg(ui.Hex(0xFFFFFF))
		})
	}, uitest.TestViewOptions{Width: 200, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	waitChan(t, startedCh, "live view task start")

	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
	if err := tv.View.Dev().AuditParity(0); err != nil {
		t.Fatalf("View.Dev().AuditParity: %v", err)
	}
	if got := launchCount.Load(); got != 1 {
		t.Fatalf("expected DisableTasks during AuditParity: launchCount = %d, want 1", got)
	}
}

func TestTaskNilFnCancelsAndClearsKey(t *testing.T) {
	t.Parallel()

	fnActive := ui.NewState(true)
	startedCh := make(chan struct{})
	canceledCh := make(chan struct{})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(240), ui.Px(80)).Body(func() {
			var fn func(context.Context)
			if fnActive.Get(c) {
				fn = func(ctx context.Context) {
					close(startedCh)
					<-ctx.Done()
					close(canceledCh)
				}
			}
			ui.Task(c, "k", fn)
			ui.Text(c, "sibling", text.Style{Size: 14}).Fg(ui.Hex(0xFFFFFF))
		})
	}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	waitChan(t, startedCh, "initial task start")

	fnActive.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	waitChan(t, canceledCh, "nil fn task cancel")
	waitUntilDone(t, tv.View, 2*time.Second)

	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}

func BenchmarkTaskUnchangedKey(b *testing.B) {
	tick := ui.NewState(0)
	nopTask := func(ctx context.Context) {
		<-ctx.Done()
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = tick.Get(c)
		ui.Task(c, "steady", nopTask)
	}, uitest.TestViewOptions{Width: 128, Height: 64, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 1; b.Loop(); i++ {
		tick.Set(i)
		tv.StepFrame(16 * time.Millisecond)
	}
	b.StopTimer()
	tv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = tv.View.WaitTasks(ctx)
}
