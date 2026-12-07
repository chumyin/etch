package ui_test

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"testing"
	"time"
	"unicode/utf16"
)

type confTextClient struct {
	units []uint16
	caret int
}

func (c *confTextClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	s := max(0, min(r.Start, len(c.units)))
	e := max(s, min(r.End, len(c.units)))
	return string(utf16.Decode(c.units[s:e])), input.TextRange{Start: s, End: e}
}

func (c *confTextClient) Selection() input.TextSelection {
	return input.TextSelection{Range: input.TextRange{Start: c.caret, End: c.caret}}
}

func (c *confTextClient) MarkedRange() (input.TextRange, bool) { return input.TextRange{}, false }

func (c *confTextClient) ReplaceText(r *input.TextRange, text string) {
	s, e := c.caret, c.caret
	if r != nil {
		s = max(0, min(r.Start, len(c.units)))
		e = max(s, min(r.End, len(c.units)))
	}
	ins := utf16.Encode([]rune(text))
	next := make([]uint16, 0, len(c.units)-(e-s)+len(ins))
	next = append(next, c.units[:s]...)
	next = append(next, ins...)
	next = append(next, c.units[e:]...)
	c.units = next
	c.caret = s + len(ins)
}

func (c *confTextClient) SetMarkedText(*input.TextRange, string, input.TextRange) {}
func (c *confTextClient) UnmarkText()                                             {}
func (c *confTextClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	idx := max(0, min(r.Start, len(c.units)))
	return geom.RectF{X: float64(idx * 8), Y: 2, W: 2, H: 16}, input.TextRange{Start: idx, End: idx}, true
}
func (c *confTextClient) IndexForPoint(x, _ float64) (int, bool) {
	return max(0, min(int(x/8), len(c.units))), true
}

func TestL23VirtualClockZeroLagConformance(t *testing.T) {
	t.Parallel()
	client := &confTextClient{units: utf16.Encode([]rune("hi")), caret: 2}
	showModal := ui.NewState(false)
	dragEnters := 0
	dragOvers := 0
	drops := 0
	dismissed := 0
	var fieldRef *ui.Ref

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Gap(8).Pad(ui.PadAll(8)).Body(func() {
			fieldRef = ui.UseRef(c)
			ui.Box(c).Ref(fieldRef).Size(ui.Px(180), ui.Px(28)).
				Focusable().
				TextInput(ui.TextInputOpts{Client: client, Purpose: input.TextPurposeNormal})

			ui.Row(c).Size(ui.Fill, ui.Px(80)).Gap(12).Body(func() {
				ui.Box(c).Size(ui.Px(60), ui.Px(60)).
					DragSource(ui.DragSource{
						OnDragStart: func(*ui.InputEvent) (ui.DragPayload, bool) {
							return ui.DragPayload{
								Data:       transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("item-1")))),
								Operations: transfer.Copy,
							}, true
						},
					})
				ui.Box(c).Size(ui.Px(80), ui.Px(60)).
					DropTarget(ui.DropTarget{
						AcceptFormats: []transfer.Format{transfer.Text},
						OnDragEnter:   func(*ui.DragEvent) { dragEnters++ },
						OnDragOver:    func(*ui.DragEvent) transfer.Operation { dragOvers++; return transfer.Copy },
						OnDrop:        func(*ui.DragEvent) bool { drops++; return true },
					})
			})

			if showModal.Get(c) {
				ui.Key(c, "modal", func() {
					ui.Portal(c, ui.PortalOpts{
						Modal:            true,
						DismissOnOutside: true,
						DismissOnEscape:  true,
						FocusTrap:        true,
						OnDismiss: func() {
							dismissed++
							showModal.Set(false)
						},
					}).Pos(140, 20).Size(ui.Px(140), ui.Px(80)).Body(func() {
						ui.Box(c).Size(ui.Px(100), ui.Px(24)).Focusable()
					})
				})
			}
		})
	}, uitest.TestViewOptions{Width: 320, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// 1. Focus -> same-frame IME activation at translated origin (8,8) + caret (16,2) = (24,10).
	fieldRef.Focus()
	if st := tv.Harness.TextInputState(); !st.Active || st.Caret.X != 24 || st.Caret.Y != 10 {
		t.Fatalf("unexpected IME state on focus: %+v", st)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "!"})
	if st := tv.Harness.TextInputState(); st.Text != "hi!" || st.Start != 3 {
		t.Fatalf("expected committed TextInput 'hi!' sel=3, got %q sel=%d..%d", st.Text, st.Start, st.End)
	}

	// 2. Same-frame DnD threshold start + immediate OnDragEnter + OnDragOver in dst bounds.
	// src center: (8+30, 8+28+8+30) = (38, 74); dst range X=[8+60+12=80 .. 160], Y=[44..104].
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 38, Y: 74})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 74})
	if dragEnters != 1 || dragOvers < 1 {
		t.Fatalf("expected zero-lag drag start+enter+over on same move, enters=%d overs=%d", dragEnters, dragOvers)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 100, Y: 74})
	if drops != 1 {
		t.Fatalf("drops = %d, want 1", drops)
	}

	// 3. Modal portal FocusTrap + Escape dismisses + restores previous focus to imeField!
	showModal.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if mDepth := tv.Harness.Surface.Router().ModalDepth(); mDepth != 1 {
		t.Fatalf("ModalDepth = %d, want 1", mDepth)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(32 * time.Millisecond)
	if dismissed != 1 {
		t.Fatalf("dismissed = %d, want 1", dismissed)
	}
	if mDepth := tv.Harness.Surface.Router().ModalDepth(); mDepth != 0 {
		t.Fatalf("after dismiss ModalDepth = %d, want 0", mDepth)
	}
}

func TestL23InteractiveChurn10K(t *testing.T) {
	t.Parallel()
	const N = 10000
	mounted := ui.NewState(true)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			if mounted.Get(c) {
				for i := range N {
					ui.Key(c, i, func() {
						h := ui.Box(c).Size(ui.Px(20), ui.Px(4)).
							Bg(ui.Hex(0x334455)).
							Cursor(input.CursorPointer)
						switch i % 4 {
						case 0:
							h.Focusable().Access(ui.Access{Role: input.RoleButton, Label: "Btn"})
						case 1:
							h.OnClick(func(*ui.InputEvent) {})
						case 2:
							h.DragSource(ui.DragSource{OnDragStart: func(*ui.InputEvent) (ui.DragPayload, bool) { return ui.DragPayload{}, false }})
						case 3:
							h.DropTarget(ui.DropTarget{AcceptFormats: []transfer.Format{transfer.Text}})
						}
					})
				}
			}
		})
	}, uitest.TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	sc := tv.Harness.Surface.Scene()
	tbl := tv.Harness.Surface.Bindings()
	mot := tv.Harness.Surface.Motion()
	hitIdx := tv.Harness.Surface.Hit()

	baseLayers := sc.Layers().LiveCount()
	baseParams := sc.Params().LiveCount()
	baseBrushes := len(sc.Brushes().Entries())
	baseChunks := sc.Slab().LiveChunks()
	baseBindings := tbl.LiveBindings()
	baseMotion := mot.ActiveCount()
	baseHits := hitIdx.Len()

	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)
	if stats := tv.View.Dev().ArenaStats(); stats.LiveNodes < N {
		t.Fatalf("LiveNodes = %d, want >= %d", stats.LiveNodes, N)
	}
	if tree, _ := tv.Harness.AccessTree(); tree == nil || len(tree.Nodes) < N/4 {
		t.Fatalf("expected >= %d AccessNodes when AT enabled, got %v", N/4, tree)
	}

	mounted.Set(false)
	tv.StepFrame(16 * time.Millisecond)

	if stats := tv.View.Dev().ArenaStats(); stats.LiveNodes > 2 {
		t.Fatalf("arena node leak after unmount: LiveNodes = %d", stats.LiveNodes)
	}
	if tree, _ := tv.Harness.AccessTree(); tree != nil && len(tree.Nodes) > 2 {
		t.Fatalf("AccessTree node leak after unmount: len = %d", len(tree.Nodes))
	}
	if got := sc.Layers().LiveCount(); got != baseLayers {
		t.Fatalf("LayerTable leak: got %d, want baseline %d", got, baseLayers)
	}
	if got := sc.Params().LiveCount(); got != baseParams {
		t.Fatalf("ParamTable leak: got %d, want baseline %d", got, baseParams)
	}
	if got := len(sc.Brushes().Entries()); got != baseBrushes {
		t.Fatalf("BrushTable leak: got %d, want baseline %d", got, baseBrushes)
	}
	if got := sc.Slab().LiveChunks(); got != baseChunks {
		t.Fatalf("ChunkSlab leak: got %d, want baseline %d", got, baseChunks)
	}
	if got := tbl.LiveBindings(); got != baseBindings {
		t.Fatalf("binding.Table leak: got %d, want baseline %d", got, baseBindings)
	}
	if got := mot.ActiveCount(); got != baseMotion {
		t.Fatalf("motion.Manager leak: got %d, want baseline %d", got, baseMotion)
	}
	if got := hitIdx.Len(); got != baseHits {
		t.Fatalf("hit.Index leak: got %d, want baseline %d", got, baseHits)
	}

	tv.Harness.SetAccessibility(false)
}

func BenchmarkHoverSweep100Nodes(b *testing.B) {
	builds, layouts := 0, 0
	var hovers int
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Row(c).Size(ui.Fill, ui.Fill).OnLayout(func(_, _ geom.RectF) {
			layouts++
		}).Body(func() {
			for i := range 100 {
				ui.Key(c, i, func() {
					ui.Box(c).Size(ui.Px(10), ui.Px(100)).
						Cursor(input.CursorPointer).
						OnHover(func(bool) { hovers++ })
				})
			}
		})
	}, uitest.TestViewOptions{Width: 1000, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if builds != 1 || layouts != 1 {
		b.Fatalf("initial builds=%d layouts=%d, want 1,1", builds, layouts)
	}

	ev := input.SurfaceEvent{Kind: input.PointerMove, Y: 50}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev.X = float64((i%100)*10 + 5)
		ev.Timestamp = time.Duration(i+1) * time.Millisecond
		tv.SendEvent(ev)
	}
	b.StopTimer()
	if builds != 1 || layouts != 1 {
		b.Fatalf("hover sweep triggered rebuild/relayout: builds=%d layouts=%d", builds, layouts)
	}
	if b.N > 0 && hovers == 0 {
		b.Fatal("expected hover callbacks during sweep")
	}
}

func BenchmarkWheelScroll3000Rows(b *testing.B) {
	builds, layouts := 0, 0
	sc := ui.NewScrollState()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).
			Scroll(ui.ScrollOpts{State: sc, Axes: ui.ScrollVertical}).
			OnLayout(func(_, _ geom.RectF) { layouts++ }).
			Body(func() {
				for i := range 3000 {
					ui.Key(c, i, func() {
						ui.Box(c).Size(ui.Px(300), ui.Px(20))
					})
				}
			})
	}, uitest.TestViewOptions{Width: 300, Height: 600, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if builds != 1 || layouts != 1 {
		b.Fatalf("initial builds=%d layouts=%d, want 1,1", builds, layouts)
	}

	ev := input.SurfaceEvent{
		Kind:          input.PointerScroll,
		X:             150,
		Y:             300,
		Precise:       true,
		ScrollPhase:   input.ScrollPhaseChanged,
		RefreshPeriod: 16666667 * time.Nanosecond,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			ev.DY = -12
		} else {
			ev.DY = 12
		}
		ev.Timestamp = time.Duration(i+1) * time.Millisecond
		tv.SendEvent(ev)
	}
	b.StopTimer()
	if builds != 1 || layouts != 1 {
		b.Fatalf("wheel scroll triggered rebuild/relayout: builds=%d layouts=%d", builds, layouts)
	}
}

func buildNestedBubbleChain(c *ui.Ctx, depth int, hits *int) {
	if depth == 0 {
		ui.Box(c).Size(ui.Px(100), ui.Px(100)).Input(ui.Input{
			OnPointerDown: func(*ui.InputEvent) { *hits++ },
		})
		return
	}
	ui.Box(c).Size(ui.Fill, ui.Fill).Input(ui.Input{
		OnPointerDown: func(*ui.InputEvent) { *hits++ },
	}).Body(func() {
		buildNestedBubbleChain(c, depth-1, hits)
	})
}

func BenchmarkInputBubbleDepth10(b *testing.B) {
	builds, layouts := 0, 0
	hits := 0
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Box(c).Size(ui.Fill, ui.Fill).
			OnLayout(func(_, _ geom.RectF) { layouts++ }).
			Body(func() {
				buildNestedBubbleChain(c, 9, &hits)
			})
	}, uitest.TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if builds != 1 || layouts != 1 {
		b.Fatalf("initial builds=%d layouts=%d, want 1,1", builds, layouts)
	}

	down := input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 50}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		down.Timestamp = time.Duration(i+1) * time.Millisecond
		tv.SendEvent(down)
	}
	b.StopTimer()
	if builds != 1 || layouts != 1 {
		b.Fatalf("input bubble triggered rebuild/relayout: builds=%d layouts=%d", builds, layouts)
	}
	if hits != b.N*10 {
		b.Fatalf("hits = %d, want %d (10x b.N)", hits, b.N*10)
	}
}

func BenchmarkReactiveColor1000Interactive120Hz(b *testing.B) {
	col := ui.NewState(ui.Hex(0x224488))
	builds, layouts := 0, 0

	rt, v := newOffscreenBenchView(400, 400, "software", func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).OnLayout(func(_, _ geom.RectF) { layouts++ }).Body(func() {
			for i := range 1000 {
				ui.Key(c, i, func() {
					h := ui.Box(c).Size(ui.Px(40), ui.Px(10)).
						Focusable().
						Cursor(input.CursorPointer).
						OnClick(func(*ui.InputEvent) {})
					if i == 0 {
						h.Bg(ui.StateColor(c, col))
					}
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	if builds != 1 || layouts != 1 {
		b.Fatalf("initial builds=%d layouts=%d, want 1,1", builds, layouts)
	}
	c0 := ui.Hex(0x224488)
	c1 := ui.Hex(0xcc5522)
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			col.Set(c1)
		} else {
			col.Set(c0)
		}
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 || layouts != 1 {
		b.Fatalf("120Hz color tick triggered rebuild/relayout: builds=%d layouts=%d", builds, layouts)
	}
}

func BenchmarkDragMove120Hz(b *testing.B) {
	builds, layouts := 0, 0
	overs := 0
	payloadData := transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("drag"))))
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Row(c).Size(ui.Fill, ui.Fill).OnLayout(func(_, _ geom.RectF) { layouts++ }).Body(func() {
			ui.Box(c).Size(ui.Px(80), ui.Px(80)).DragSource(ui.DragSource{
				Threshold: 4,
				OnDragStart: func(*ui.InputEvent) (ui.DragPayload, bool) {
					return ui.DragPayload{Data: payloadData, Operations: transfer.Copy}, true
				},
			})
			ui.Box(c).Size(ui.Px(200), ui.Px(80)).DropTarget(ui.DropTarget{
				AcceptFormats: []transfer.Format{transfer.Text},
				OnDragOver:    func(*ui.DragEvent) transfer.Operation { overs++; return transfer.Copy },
				OnDrop:        func(*ui.DragEvent) bool { return true },
			})
		})
	}, uitest.TestViewOptions{Width: 320, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 140, Y: 40})
	if overs == 0 {
		b.Fatal("expected drag to be active before benchmark loop")
	}

	mv := input.SurfaceEvent{Kind: input.PointerMove, Y: 40}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mv.X = float64(140 + (i % 60))
		mv.Timestamp = time.Duration(i+10) * time.Millisecond
		tv.SendEvent(mv)
	}
	b.StopTimer()
	if builds != 1 || layouts != 1 {
		b.Fatalf("drag move triggered rebuild/relayout: builds=%d layouts=%d", builds, layouts)
	}
}
