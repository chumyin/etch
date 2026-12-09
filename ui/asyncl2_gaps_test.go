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
	v.runOnL2Sync(50*time.Millisecond, func() {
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
	v.runOnL2Sync(50*time.Millisecond, func() {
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
		t.Fatalf("asyncTextInputClient.TextForRange = (%q, %+v)", txt, rng)
	}
	st.Client.ReplaceText(&input.TextRange{Start: 5, End: 5}, " world")
	if got, _ := st.Client.TextForRange(input.TextRange{Start: 0, End: 11}); got != "hello world" {
		t.Fatalf("asyncTextInputClient.ReplaceText failed: got %q", got)
	}
	rect, _, okB := st.Client.BoundsForRange(input.TextRange{Start: 2, End: 2})
	if !okB || rect.X <= 0 {
		t.Fatalf("asyncTextInputClient.BoundsForRange = (%+v, ok=%v)", rect, okB)
	}

	// 3. Synchronous external Drag-and-Drop negotiation under AsyncL2.
	drag := &input.DataDragEvent{
		Offer:   transfer.Offer{Formats: []transfer.Format{transfer.Text}, Operations: transfer.Copy},
		Formats: []transfer.Format{transfer.Text},
		Data:    transfer.TextData("payload"),
	}
	out := v.DispatchEvent(input.SurfaceEvent{
		Kind: input.DataDragOver,
		X:    25, Y: 95,
		Drag: drag,
	})
	if out != input.OutcomeHandled || !drag.Resolved || drag.Operation != transfer.Copy || dragOvers.Load() == 0 {
		t.Fatalf("AsyncL2 DataDragOver failed: out=%v resolved=%v op=%v overs=%d", out, drag.Resolved, drag.Operation, dragOvers.Load())
	}
	if dropLocalX.Load() != 25 {
		t.Fatalf("AsyncL2 DataDragOver LocalX = %d, want 25", dropLocalX.Load())
	}
	outDrop := v.DispatchEvent(input.SurfaceEvent{
		Kind: input.DataDrop,
		X:    25, Y: 95,
		Drag: drag,
	})
	if outDrop != input.OutcomeHandled || dragDrops.Load() != 1 {
		t.Fatalf("AsyncL2 DataDrop failed: out=%v drops=%d", outDrop, dragDrops.Load())
	}
	_ = rt.ChannelID(0)
}
