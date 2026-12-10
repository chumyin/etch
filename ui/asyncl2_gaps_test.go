package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

type testAsyncIMEClient struct {
	text   string
	caret  int
	marked input.TextRange
	hasMk  bool
}

func (c *testAsyncIMEClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	if r.Start < 0 {
		r.Start = 0
	}
	if r.End > len(c.text) {
		r.End = len(c.text)
	}
	return c.text[r.Start:r.End], r
}

func (c *testAsyncIMEClient) Selection() input.TextSelection {
	return input.TextSelection{Range: input.TextRange{Start: c.caret, End: c.caret}}
}

func (c *testAsyncIMEClient) MarkedRange() (input.TextRange, bool) {
	return c.marked, c.hasMk
}

func (c *testAsyncIMEClient) ReplaceText(r *input.TextRange, s string) {
	if r != nil && r.Start >= 0 && r.End <= len(c.text) {
		c.text = c.text[:r.Start] + s + c.text[r.End:]
		c.caret = r.Start + len(s)
	} else {
		c.text += s
		c.caret = len(c.text)
	}
	c.hasMk = false
}

func (c *testAsyncIMEClient) SetMarkedText(_ *input.TextRange, s string, sel input.TextRange) {
	c.marked = input.TextRange{Start: c.caret, End: c.caret + len(s)}
	c.hasMk = s != ""
	_ = sel
}

func (c *testAsyncIMEClient) UnmarkText() {
	c.hasMk = false
}

func (c *testAsyncIMEClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	return geom.RectF{X: float64(r.Start * 8), Y: 4, W: 2, H: 18}, r, true
}

func (c *testAsyncIMEClient) IndexForPoint(x, _ float64) (int, bool) {
	return max(0, min(len(c.text), int(x/8))), true
}

func postAndWait(t *testing.T, v *View, fn func()) {
	t.Helper()
	done := make(chan struct{})
	v.Post(func() {
		defer close(done)
		fn()
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for L2 Post")
	}
}

func TestAsyncL2AnchorIMESurfaceAndDnD(t *testing.T) {
	sr := software.NewRenderer(400, 300, 1)
	defer sr.Destroy()

	var (
		anchorBounds atomic.Value // geom.RectF
		imeRef       *Ref
		dragDrops    atomic.Int32
		dragOvers    atomic.Int32
		dropLocalX   atomic.Int32
		imeClient    = &testAsyncIMEClient{text: "hello"}
	)
	tx := ConstFloat(0)
	var v *View
	v = NewHeadlessView(sr, 400, 300, 1, func(c *Ctx) {
		if imeRef == nil {
			imeRef = UseRef(c)
		}
		tx = Spring(c, 0, SpringSpec{Stiffness: 300, Damping: 30})
		Col(c).Size(Px(400), Px(300)).Body(func() {
			Box(c).Size(Px(100), Px(30)).
				BindTranslateX(tx).
				Anchor(func(a *NodeAnchor) {
					anchorBounds.Store(a.Bounds)
				})
			Box(c).Size(Px(200), Px(40)).
				Ref(imeRef).
				Focusable().
				TextInput(TextInputOpts{Client: imeClient})
			Box(c).Size(Px(200), Px(80)).
				DropTarget(DropTarget{
					AcceptFormats: []transfer.Format{transfer.Text},
					OnDragOver: func(de *DragEvent) transfer.Operation {
						dragOvers.Add(1)
						dropLocalX.Store(int32(de.LocalX))
						return transfer.Copy
					},
					OnDrop: func(de *DragEvent) bool {
						dragDrops.Add(1)
						b, err := de.Data.Read(transfer.Text)
						return err == nil && string(b) == "payload"
					},
				})
		})
	}, ViewOptions{AsyncL2: true})
	defer v.Detach()

	// 1. Anchor resolution via L1 anchorsSnap under AsyncL2.
	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1: %v", err)
	}
	postAndWait(t, v, func() {
		v.syncNodeAnchors()
	})
	b0, ok := anchorBounds.Load().(geom.RectF)
	if !ok {
		t.Fatalf("expected anchorBounds populated")
	}
	// Shift the underlying L1 transform on Surface directly and step L1 frame.
	surf := v.Surface()
	ws := surf.WorkScene()
	if len(ws.Anchors) == 0 {
		t.Fatalf("expected emitted AnchorDesc on L1")
	}
	if gotR, resolved := surf.ResolveAnchor(ws.Anchors[0].NodeID); !resolved || gotR.W != b0.W {
		t.Fatalf("ResolveAnchor mismatch: ok=%v got=%+v want.W=%v", resolved, gotR, b0.W)
	}

	// 2. Live IME TextInputClient across AsyncL2 boundary.
	postAndWait(t, v, func() {
		imeRef.Focus()
		v.resolvePendingFocusAndScroll()
		v.SyncTextInput()
	})
	st := surf.TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatalf("expected live AsyncL2 TextInputClient != nil, got Active=%v Client=%v", st.Active, st.Client)
	}
	txt, rng := st.Client.TextForRange(input.TextRange{Start: 0, End: 5})
	if txt != "hello" || rng != (input.TextRange{Start: 0, End: 5}) {
		t.Fatalf("l1TextInputClient.TextForRange = (%q, %+v)", txt, rng)
	}
	st.Client.ReplaceText(&input.TextRange{Start: 5, End: 5}, " world")
	if got, _ := st.Client.TextForRange(input.TextRange{Start: 0, End: 11}); got != "hello world" {
		t.Fatalf("l1TextInputClient.ReplaceText failed: got %q", got)
	}
	rect, _, okB := st.Client.BoundsForRange(input.TextRange{Start: 2, End: 2})
	if !okB || rect.X <= 0 {
		t.Fatalf("l1TextInputClient.BoundsForRange = (%+v, ok=%v)", rect, okB)
	}

	// 3. Synchronous external Drag-and-Drop negotiation under AsyncL2 without blocking L1.
	drag := &input.DataDragEvent{
		Offer: transfer.Offer{Formats: []transfer.Format{transfer.Text}, Operations: transfer.Copy},
		Data:  transfer.TextData("payload"),
	}
	out := v.DispatchEvent(input.SurfaceEvent{
		Kind: input.DataDragOver,
		X:    25, Y: 95,
		Drag: drag,
	})
	if out != input.OutcomeHandled || !drag.Resolved || drag.Operation != transfer.Copy {
		t.Fatalf("AsyncL2 DataDragOver immediate L1 result: out=%v resolved=%v op=%v", out, drag.Resolved, drag.Operation)
	}
	// Trigger L2 drain so L2 callbacks run and verify local coordinates + TextInput sync.
	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 2: %v", err)
	}
	postAndWait(t, v, func() {})
	if dragOvers.Load() == 0 {
		t.Fatalf("expected L2 OnDragOver to run asynchronously")
	}
	if dropLocalX.Load() != 25 {
		t.Fatalf("AsyncL2 DataDragOver LocalX = %d, want 25", dropLocalX.Load())
	}
	if imeClient.text != "hello world" {
		t.Fatalf("expected L2 IME client text to sync asynchronously, got %q", imeClient.text)
	}
	outDrop := v.DispatchEvent(input.SurfaceEvent{
		Kind: input.DataDrop,
		X:    25, Y: 95,
		Drag: drag,
	})
	if outDrop != input.OutcomeHandled {
		t.Fatalf("AsyncL2 DataDrop failed: out=%v", outDrop)
	}
	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 3: %v", err)
	}
	postAndWait(t, v, func() {})
	if dragDrops.Load() != 1 {
		t.Fatalf("AsyncL2 DataDrop L2 drops=%d, want 1", dragDrops.Load())
	}
	_ = rt.ChannelID(0)
}

func TestAsyncL2TransformedDropTargetAndStallIsolation(t *testing.T) {
	sr := software.NewRenderer(400, 300, 1)
	defer sr.Destroy()

	var (
		imeRef     *Ref
		dragOvers  atomic.Int32
		dropLocalX atomic.Int32
		dropLocalY atomic.Int32
		imeClient  = &testAsyncIMEClient{text: "abc"}
	)
	ty := ConstFloat(50)
	v := NewHeadlessView(sr, 400, 300, 1, func(c *Ctx) {
		if imeRef == nil {
			imeRef = UseRef(c)
		}
		Col(c).Size(Px(400), Px(300)).Body(func() {
			Box(c).Size(Px(100), Px(30)).
				Ref(imeRef).
				Focusable().
				TextInput(TextInputOpts{Client: imeClient})
			Box(c).Size(Px(200), Px(80)).
				BindTranslateY(ty).
				DropTarget(DropTarget{
					AcceptFormats: []transfer.Format{transfer.Text},
					OnDragOver: func(de *DragEvent) transfer.Operation {
						dragOvers.Add(1)
						dropLocalX.Store(int32(de.LocalX))
						dropLocalY.Store(int32(de.LocalY))
						return transfer.Copy
					},
				})
		})
	}, ViewOptions{AsyncL2: true})
	defer v.Detach()

	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1: %v", err)
	}
	postAndWait(t, v, func() {
		imeRef.Focus()
		v.resolvePendingFocusAndScroll()
		v.SyncTextInput()
	})
	st := v.Surface().TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatalf("expected active L1 TextInputClient")
	}

	// Block L2 goroutine for 100ms; L1 IME & DnD must respond immediately without blocking.
	entered := make(chan struct{})
	release := make(chan struct{})
	v.Post(func() {
		close(entered)
		<-release
	})
	<-entered

	start := time.Now()
	if txt, _ := st.Client.TextForRange(input.TextRange{Start: 0, End: 3}); txt != "abc" {
		close(release)
		t.Fatalf("TextForRange while L2 stalled = %q, want abc", txt)
	}
	st.Client.ReplaceText(&input.TextRange{Start: 3, End: 3}, "!")
	if txt, _ := st.Client.TextForRange(input.TextRange{Start: 0, End: 4}); txt != "abc!" {
		close(release)
		t.Fatalf("optimistic ReplaceText while L2 stalled = %q, want abc!", txt)
	}
	if r, _, ok := st.Client.BoundsForRange(input.TextRange{Start: 1, End: 1}); !ok || r.X <= 0 {
		close(release)
		t.Fatalf("BoundsForRange while L2 stalled = (%+v, ok=%v)", r, ok)
	}

	// DropTarget is at layout Y=30 plus BindTranslateY=50 -> world Y=[80..160).
	drag := &input.DataDragEvent{
		Offer: transfer.Offer{Formats: []transfer.Format{transfer.Text}, Operations: transfer.Copy},
	}
	outMiss := v.DispatchEvent(input.SurfaceEvent{Kind: input.DataDragOver, X: 25, Y: 45, Drag: drag})
	if outMiss != input.OutcomeIgnored || !drag.Resolved || drag.Operation != transfer.None {
		close(release)
		t.Fatalf("expected miss at layout Y=45 under TranslateY(50), got out=%v resolved=%v op=%v", outMiss, drag.Resolved, drag.Operation)
	}
	drag2 := &input.DataDragEvent{
		Offer: transfer.Offer{Formats: []transfer.Format{transfer.Text}, Operations: transfer.Copy},
	}
	outHit := v.DispatchEvent(input.SurfaceEvent{Kind: input.DataDragOver, X: 25, Y: 105, Drag: drag2})
	elapsed := time.Since(start)
	close(release)

	if outHit != input.OutcomeHandled || !drag2.Resolved || drag2.Operation != transfer.Copy {
		t.Fatalf("expected hit at transformed Y=105, got out=%v resolved=%v op=%v", outHit, drag2.Resolved, drag2.Operation)
	}
	if elapsed > 20*time.Millisecond {
		t.Fatalf("L1 IME+DnD stalled on blocked L2: elapsed=%v", elapsed)
	}

	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 2: %v", err)
	}
	postAndWait(t, v, func() {})
	if dragOvers.Load() == 0 || dropLocalX.Load() != 25 || dropLocalY.Load() != 25 {
		t.Fatalf("transformed drop local coords=(%d,%d) overs=%d, want (25,25)", dropLocalX.Load(), dropLocalY.Load(), dragOvers.Load())
	}
}
