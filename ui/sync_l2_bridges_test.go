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

type testSyncIMEClient struct {
	text   string
	caret  int
	marked input.TextRange
	hasMk  bool
}

func (c *testSyncIMEClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	if r.Start < 0 {
		r.Start = 0
	}
	if r.End > len(c.text) {
		r.End = len(c.text)
	}
	return c.text[r.Start:r.End], r
}

func (c *testSyncIMEClient) Selection() input.TextSelection {
	return input.TextSelection{Range: input.TextRange{Start: c.caret, End: c.caret}}
}

func (c *testSyncIMEClient) MarkedRange() (input.TextRange, bool) {
	return c.marked, c.hasMk
}

func (c *testSyncIMEClient) ReplaceText(r *input.TextRange, s string) {
	if r != nil && r.Start >= 0 && r.End <= len(c.text) {
		c.text = c.text[:r.Start] + s + c.text[r.End:]
		c.caret = r.Start + len(s)
	} else {
		c.text += s
		c.caret = len(c.text)
	}
	c.hasMk = false
}

func (c *testSyncIMEClient) SetMarkedText(_ *input.TextRange, s string, sel input.TextRange) {
	c.marked = input.TextRange{Start: c.caret, End: c.caret + len(s)}
	c.hasMk = s != ""
	_ = sel
}

func (c *testSyncIMEClient) UnmarkText() {
	c.hasMk = false
}

func (c *testSyncIMEClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	return geom.RectF{X: float64(r.Start * 8), Y: 4, W: 2, H: 18}, r, true
}

func (c *testSyncIMEClient) IndexForPoint(x, _ float64) (int, bool) {
	return max(0, min(len(c.text), int(x/8))), true
}

func TestSyncAnchorIMESurfaceAndDnD(t *testing.T) {
	sr := software.NewRenderer(400, 300, 1)
	defer sr.Destroy()

	var (
		anchorBounds atomic.Value // geom.RectF
		imeRef       *Ref
		dragDrops    atomic.Int32
		dragOvers    atomic.Int32
		dropLocalX   atomic.Int32
		imeClient    = &testSyncIMEClient{text: "hello"}
	)
	tx := ConstFloat(0)
	v := NewHeadlessView(sr, 400, 300, 1, func(c *Ctx) {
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
	}, ViewOptions{})
	defer v.Detach()

	// 1. Synchronous anchor resolution via L1 ResolveAnchor.
	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1: %v", err)
	}
	v.syncNodeAnchors()
	b0, ok := anchorBounds.Load().(geom.RectF)
	if !ok {
		t.Fatalf("expected anchorBounds populated")
	}
	surf := v.Surface()
	ws := surf.WorkScene()
	if len(ws.Anchors) == 0 {
		t.Fatalf("expected emitted AnchorDesc on L1")
	}
	if gotR, resolved := surf.ResolveAnchor(ws.Anchors[0].NodeID); !resolved || gotR.W != b0.W {
		t.Fatalf("ResolveAnchor mismatch: ok=%v got=%+v want.W=%v", resolved, gotR, b0.W)
	}

	// 2. Live synchronous TextInputClient with L1 transform projection.
	imeRef.Focus()
	v.resolvePendingFocusAndScroll()
	v.SyncTextInput()
	st := surf.TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatalf("expected live TextInputClient != nil, got Active=%v Client=%v", st.Active, st.Client)
	}
	txt, rng := st.Client.TextForRange(input.TextRange{Start: 0, End: 5})
	if txt != "hello" || rng != (input.TextRange{Start: 0, End: 5}) {
		t.Fatalf("TextForRange = (%q, %+v)", txt, rng)
	}
	st.Client.ReplaceText(&input.TextRange{Start: 5, End: 5}, " world")
	if got, _ := st.Client.TextForRange(input.TextRange{Start: 0, End: 11}); got != "hello world" {
		t.Fatalf("ReplaceText failed: got %q", got)
	}
	if imeClient.text != "hello world" {
		t.Fatalf("expected underlying IME client text updated immediately, got %q", imeClient.text)
	}
	rect, _, okB := st.Client.BoundsForRange(input.TextRange{Start: 2, End: 2})
	if !okB || rect.X <= 0 {
		t.Fatalf("BoundsForRange = (%+v, ok=%v)", rect, okB)
	}

	// 3. Synchronous external Drag-and-Drop negotiation.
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
		t.Fatalf("DataDragOver result: out=%v resolved=%v op=%v", out, drag.Resolved, drag.Operation)
	}
	if dragOvers.Load() == 0 {
		t.Fatalf("expected synchronous OnDragOver to run")
	}
	if dropLocalX.Load() != 25 {
		t.Fatalf("DataDragOver LocalX = %d, want 25", dropLocalX.Load())
	}
	outDrop := v.DispatchEvent(input.SurfaceEvent{
		Kind: input.DataDrop,
		X:    25, Y: 95,
		Drag: drag,
	})
	if outDrop != input.OutcomeHandled {
		t.Fatalf("DataDrop failed: out=%v", outDrop)
	}
	if dragDrops.Load() != 1 {
		t.Fatalf("DataDrop drops=%d, want 1", dragDrops.Load())
	}
	_ = rt.ChannelID(0)
}

func TestSyncTransformedDropTargetAndLiveIME(t *testing.T) {
	sr := software.NewRenderer(400, 300, 1)
	defer sr.Destroy()

	var (
		imeRef     *Ref
		dragOvers  atomic.Int32
		dropLocalX atomic.Int32
		dropLocalY atomic.Int32
		imeClient  = &testSyncIMEClient{text: "abc"}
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
	}, ViewOptions{})
	defer v.Detach()

	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1: %v", err)
	}
	imeRef.Focus()
	v.resolvePendingFocusAndScroll()
	v.SyncTextInput()
	st := v.Surface().TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatalf("expected active TextInputClient")
	}

	if txt, _ := st.Client.TextForRange(input.TextRange{Start: 0, End: 3}); txt != "abc" {
		t.Fatalf("TextForRange = %q, want abc", txt)
	}
	st.Client.ReplaceText(&input.TextRange{Start: 3, End: 3}, "!")
	if txt, _ := st.Client.TextForRange(input.TextRange{Start: 0, End: 4}); txt != "abc!" {
		t.Fatalf("ReplaceText = %q, want abc!", txt)
	}
	if r, _, ok := st.Client.BoundsForRange(input.TextRange{Start: 1, End: 1}); !ok || r.X <= 0 {
		t.Fatalf("BoundsForRange = (%+v, ok=%v)", r, ok)
	}

	// DropTarget is at layout Y=30 plus BindTranslateY=50 -> world Y=[80..160).
	drag := &input.DataDragEvent{
		Offer: transfer.Offer{Formats: []transfer.Format{transfer.Text}, Operations: transfer.Copy},
	}
	outMiss := v.DispatchEvent(input.SurfaceEvent{Kind: input.DataDragOver, X: 25, Y: 45, Drag: drag})
	if outMiss != input.OutcomeIgnored || !drag.Resolved || drag.Operation != transfer.None {
		t.Fatalf("expected miss at layout Y=45 under TranslateY(50), got out=%v resolved=%v op=%v", outMiss, drag.Resolved, drag.Operation)
	}
	drag2 := &input.DataDragEvent{
		Offer: transfer.Offer{Formats: []transfer.Format{transfer.Text}, Operations: transfer.Copy},
	}
	outHit := v.DispatchEvent(input.SurfaceEvent{Kind: input.DataDragOver, X: 25, Y: 105, Drag: drag2})
	if outHit != input.OutcomeHandled || !drag2.Resolved || drag2.Operation != transfer.Copy {
		t.Fatalf("expected hit at transformed Y=105, got out=%v resolved=%v op=%v", outHit, drag2.Resolved, drag2.Operation)
	}
	if dragOvers.Load() == 0 || dropLocalX.Load() != 25 || dropLocalY.Load() != 25 {
		t.Fatalf("transformed drop local coords=(%d,%d) overs=%d, want (25,25)", dropLocalX.Load(), dropLocalY.Load(), dragOvers.Load())
	}
}

func TestSyncL2OutcomesAndCustomScrollPacing(t *testing.T) {
	sr := software.NewRenderer(320, 240, 1)
	defer sr.Destroy()

	var scrollEvents atomic.Int32
	var boxRef *Ref
	imeClient := &testSyncIMEClient{text: "hi"}
	v := NewHeadlessView(sr, 320, 240, 1, func(c *Ctx) {
		if boxRef == nil {
			boxRef = UseRef(c)
		}
		Box(c).Size(Px(320), Px(240)).
			Ref(boxRef).
			Focusable().
			TextInput(TextInputOpts{Client: imeClient}).
			Input(Input{
				OnKeyDown: func(ev *InputEvent) {
					if ev.Key == input.KeyEnter {
						ev.StopPropagation()
					}
				},
				OnCommandEnabled: func(ev *InputEvent) {
					if ev.Text == "copy" {
						ev.StopPropagation()
					}
				},
				OnScroll: func(ev *InputEvent) {
					scrollEvents.Add(1)
					ev.StopPropagation()
				},
			})
	}, ViewOptions{})
	defer v.Detach()

	var wakes atomic.Int32
	v.Surface().SetWakeFunc(func() { wakes.Add(1) })
	if _, err := v.StepFrame(8*time.Millisecond, 8*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1: %v", err)
	}

	// Unfocused / no text input active: unhandled KeyZ returns OutcomeIgnored.
	if out := v.DispatchEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyZ}); out != input.OutcomeIgnored {
		t.Fatalf("unfocused unhandled KeyZ = %v, want OutcomeIgnored", out)
	}

	// Focus node with TextInput: printable unhandled KeyZ returns OutcomeTextInput; Return (handled) returns OutcomeHandled.
	boxRef.Focus()
	v.resolvePendingFocusAndScroll()
	v.SyncTextInput()
	if out := v.DispatchEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyZ}); out != input.OutcomeTextInput {
		t.Fatalf("focused printable KeyZ = %v, want OutcomeTextInput", out)
	}
	if out := v.DispatchEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter}); out != input.OutcomeHandled {
		t.Fatalf("focused handled KeyReturn = %v, want OutcomeHandled", out)
	}
	if out := v.DispatchEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft}); out != input.OutcomeIgnored {
		t.Fatalf("focused unhandled KeyLeft = %v, want OutcomeIgnored", out)
	}

	// SurfaceCommandEnabled returns exact L2 handled state.
	if out := v.DispatchEvent(input.SurfaceEvent{Kind: input.SurfaceCommandEnabled, Text: "copy"}); out != input.OutcomeHandled {
		t.Fatalf("SurfaceCommandEnabled(copy) = %v, want OutcomeHandled", out)
	}
	if out := v.DispatchEvent(input.SurfaceEvent{Kind: input.SurfaceCommandEnabled, Text: "paste"}); out != input.OutcomeIgnored {
		t.Fatalf("SurfaceCommandEnabled(paste) = %v, want OutcomeIgnored", out)
	}

	// Custom L2 OnScroll must trigger Surface scroll gesture pacing + wake.
	wakesBefore := wakes.Load()
	outScroll := v.DispatchEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 50, Y: 50, DY: 12, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
	})
	if outScroll != input.OutcomeHandled || scrollEvents.Load() != 1 {
		t.Fatalf("custom OnScroll out=%v count=%d, want OutcomeHandled/1", outScroll, scrollEvents.Load())
	}
	if wakes.Load() <= wakesBefore {
		t.Fatalf("expected custom L2 OnScroll to request frame wake (wakes %d -> %d)", wakesBefore, wakes.Load())
	}
}

func TestBindTranslateXOnlyTranslatesXAndExpandsShadowBorderBounds(t *testing.T) {
	sr := &software.Renderer{}
	txSt := NewState(float32(25))
	v := NewHeadlessView(sr, 400, 300, 1, func(c *Ctx) {
		Box(c).Float().Pos(40, 50).Size(Px(100), Px(30)).
			Border(Border{Width: 4, Position: BorderOutside, Color: Hex(0xffffff)}).
			Shadow(Shadow{OffsetX: 2, OffsetY: 4, Blur: 10, Color: Hex(0x000000)}).
			BindTranslateX(StateFloat(c, txSt))
	}, ViewOptions{})
	defer v.Detach()

	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame: %v", err)
	}
	snap := v.Surface().ActiveSnapshot()
	ws := v.Surface().WorkScene()
	var found *rt.ChannelBind
	for i := range snap.ChannelBinds {
		cb := &snap.ChannelBinds[i]
		if cb.TargetKind == rt.TargetTransform2D {
			found = cb
			break
		}
	}
	if found == nil {
		t.Fatalf("expected TargetTransform2D ChannelBind, got none")
	}
	if found.AxisX != 1 || found.AxisY != 0 {
		t.Fatalf("BindTranslateX AxisX=%v AxisY=%v, want AxisX=1 AxisY=0", found.AxisX, found.AxisY)
	}
	xf := ws.Transforms[found.TargetSlot]
	if xf.H[0][3] != 25 || xf.H[1][3] != 0 {
		t.Fatalf("BindTranslateX translated (%v, %v), want (25, 0)", xf.H[0][3], xf.H[1][3])
	}
	// Outer border (4) and blur=10 shadow (pad=ceil(25)=25) expand Bounds well beyond 100x30.
	if found.Bounds.X > 40-20 || found.Bounds.Y > 50-20 || found.Bounds.W < 150 || found.Bounds.H < 80 {
		t.Fatalf("expected transform damage Bounds to include outer border & shadow, got %+v", found.Bounds)
	}
}
