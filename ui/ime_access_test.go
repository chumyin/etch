package ui

import (
	"fmt"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"testing"
	"time"
	"unicode/utf16"
)

type testUTF16TextClient struct {
	units      []uint16
	selStart   int
	selEnd     int
	marked     input.TextRange
	hasMark    bool
	lastPointX float64
	lastPointY float64
}

func newTestUTF16TextClient(s string, caret int) *testUTF16TextClient {
	u := utf16.Encode([]rune(s))
	return &testUTF16TextClient{
		units:    u,
		selStart: caret,
		selEnd:   caret,
	}
}

func (c *testUTF16TextClient) String() string {
	return string(utf16.Decode(c.units))
}

func (c *testUTF16TextClient) clamp(i int) int {
	return max(0, min(i, len(c.units)))
}

func (c *testUTF16TextClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	r.Start, r.End = c.clamp(min(r.Start, r.End)), c.clamp(max(r.Start, r.End))
	return string(utf16.Decode(c.units[r.Start:r.End])), r
}

func (c *testUTF16TextClient) Selection() input.TextSelection {
	return input.TextSelection{Range: input.TextRange{Start: c.selStart, End: c.selEnd}}
}

func (c *testUTF16TextClient) MarkedRange() (input.TextRange, bool) {
	return c.marked, c.hasMark
}

func (c *testUTF16TextClient) ReplaceText(r *input.TextRange, text string) {
	rep := input.TextRange{Start: c.selStart, End: c.selEnd}
	if r != nil {
		rep = *r
	} else if c.hasMark {
		rep = c.marked
	}
	rep.Start, rep.End = c.clamp(min(rep.Start, rep.End)), c.clamp(max(rep.Start, rep.End))
	ins := utf16.Encode([]rune(text))
	next := make([]uint16, 0, len(c.units)-(rep.End-rep.Start)+len(ins))
	next = append(next, c.units[:rep.Start]...)
	next = append(next, ins...)
	next = append(next, c.units[rep.End:]...)
	c.units = next
	caret := rep.Start + len(ins)
	c.selStart, c.selEnd = caret, caret
	c.hasMark = false
	c.marked = input.TextRange{}
}

func (c *testUTF16TextClient) SetMarkedText(r *input.TextRange, text string, sel input.TextRange) {
	rep := input.TextRange{Start: c.selStart, End: c.selEnd}
	if r != nil {
		rep = *r
	} else if c.hasMark {
		rep = c.marked
	}
	rep.Start, rep.End = c.clamp(min(rep.Start, rep.End)), c.clamp(max(rep.Start, rep.End))
	ins := utf16.Encode([]rune(text))
	next := make([]uint16, 0, len(c.units)-(rep.End-rep.Start)+len(ins))
	next = append(next, c.units[:rep.Start]...)
	next = append(next, ins...)
	next = append(next, c.units[rep.End:]...)
	c.units = next
	if len(ins) > 0 {
		c.hasMark = true
		c.marked = input.TextRange{Start: rep.Start, End: rep.Start + len(ins)}
	} else {
		c.hasMark = false
		c.marked = input.TextRange{}
	}
	c.selStart = c.clamp(rep.Start + sel.Start)
	c.selEnd = c.clamp(rep.Start + sel.End)
}

func (c *testUTF16TextClient) UnmarkText() {
	c.hasMark = false
	c.marked = input.TextRange{}
}

func (c *testUTF16TextClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	idx := c.clamp(r.Start)
	return geom.RectF{X: float64(idx) * 8, Y: 4, W: 2, H: 16}, input.TextRange{Start: idx, End: idx}, true
}

func (c *testUTF16TextClient) IndexForPoint(x, y float64) (int, bool) {
	c.lastPointX, c.lastPointY = x, y
	return c.clamp(int(x / 8)), true
}

func TestIMETextInputClientCaretSyncScrollCompositionAndBlur(t *testing.T) {
	t.Parallel()
	client := newTestUTF16TextClient("a😀b", 3) // 'a' (1) + '😀' (2) = caret at UTF-16 offset 3
	showField := NewState(true)
	sc := NewScrollState()
	var fieldRef *Ref

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Pad(Edge{Left: 30, Top: 50}).Body(func() {
			Col(c).Size(Px(220), Px(100)).Clip(ClipRect).Scroll(ScrollOpts{State: sc, Axes: ScrollVertical}).Body(func() {
				if showField.Get(c) {
					Key(c, "field-group", func() {
						fieldRef = UseRef(c)
						Box(c).Ref(fieldRef).Size(Px(200), Px(30)).Focusable().TextInput(TextInputOpts{Client: client, Purpose: input.TextPurposeNormal})
						Box(c).Size(Px(200), Px(260))
					})
				}
			})
		})
	}, TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Same-frame Focus activates TextInput with translated window-space caret rect:
	// origin = (30, 50), local caret at offset 3 -> (24, 4) => window (54, 54).
	fieldRef.Focus()
	st := tv.Harness.TextInputState()
	if !st.Active {
		t.Fatal("expected TextInputState.Active = true on Focus")
	}
	if st.Caret.X != 54 || st.Caret.Y != 54 || st.Caret.W != 2 || st.Caret.H != 16 {
		t.Fatalf("caret rect = %+v, want {X:54 Y:54 W:2 H:16}", st.Caret)
	}
	if st.Text != "a😀b" || st.Start != 3 || st.End != 3 {
		t.Fatalf("text/sel = %q (%d..%d), want a😀b (3..3)", st.Text, st.Start, st.End)
	}

	// Point hit-testing on exposed Client translates window coordinates to node-local.
	if idx, ok := st.Client.IndexForPoint(54, 54); !ok || idx != 3 || client.lastPointX != 24 || client.lastPointY != 4 {
		t.Fatalf("IndexForPoint(54,54) -> (%d,%v) local=(%.1f,%.1f), want (3,true) local=(24,4)",
			idx, ok, client.lastPointX, client.lastPointY)
	}

	// Scroll ancestor container cleanly updates IME caret Y on commit/scroll frame.
	sc.ScrollTo(0, 20)
	tv.StepFrame(16 * time.Millisecond)
	st = tv.Harness.TextInputState()
	if st.Caret.Y != 34 {
		t.Fatalf("after scroll(0,20), Caret.Y = %.1f, want 34", st.Caret.Y)
	}

	// Preedit composition followed by commit updates client UTF-16 units and TextInputState.
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextComposition, Text: "nihon", Caret: 5})
	if m, ok := client.MarkedRange(); !ok || m != (input.TextRange{Start: 3, End: 8}) {
		t.Fatalf("MarkedRange = (%+v, %v), want ({3 8}, true)", m, ok)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "日本", Replace: true, From: 3, To: 8})
	if got := client.String(); got != "a😀日本b" {
		t.Fatalf("client text after IME commit = %q, want a😀日本b", got)
	}
	st = tv.Harness.TextInputState()
	if st.Start != 5 || st.End != 5 {
		t.Fatalf("after commit selection = %d..%d, want 5..5", st.Start, st.End)
	}

	// Blur deactivates IME cleanly.
	tv.View.Blur()
	if st := tv.Harness.TextInputState(); st.Active {
		t.Fatalf("expected Active=false on Blur, got %+v", st)
	}

	// Re-focus then unmount node also deactivates IME cleanly.
	fieldRef.Focus()
	if st := tv.Harness.TextInputState(); !st.Active {
		t.Fatal("expected Active=true after re-Focus")
	}
	showField.Set(false)
	tv.StepFrame(32 * time.Millisecond)
	if st := tv.Harness.TextInputState(); st.Active {
		t.Fatalf("expected Active=false after focused TextInput node unmounts, got %+v", st)
	}
}

type mockVirtualListProvider struct {
	countQueries int
	totalRows    int
	clickedRow   int
}

func (m *mockVirtualListProvider) AccessChildCount() int {
	m.countQueries++
	return m.totalRows
}

func (m *mockVirtualListProvider) AccessChild(index int) input.AccessNode {
	return input.AccessNode{
		Role:     input.RoleListItem,
		Label:    fmt.Sprintf("Row %d", index),
		Bounds:   geom.RectF{X: 0, Y: float64(index * 24), W: 200, H: 24},
		States:   input.AccessFocusable,
		Actions:  input.ActionPress | input.ActionScrollIntoView,
		PosInSet: index + 1,
		SetSize:  m.totalRows,
	}
}

func (m *mockVirtualListProvider) AccessAction(index int, action input.AccessActionKind, _ input.SurfaceEvent) bool {
	if action == input.AccessPress {
		m.clickedRow = index
		return true
	}
	return false
}

func TestAccessibilityLazyZeroCostAndVirtualProvider10K(t *testing.T) {
	t.Parallel()
	prov := &mockVirtualListProvider{totalRows: 10000, clickedRow: -1}
	btnClicks := 0
	var btnRef, panelRef, listRef *Ref
	announceNow := false
	sc := NewScrollState()

	tv, err := NewTestView(func(c *Ctx) {
		if announceNow {
			c.Announce("Loaded 10000 rows")
			c.Alert("Ready")
			announceNow = false
		}
		Col(c).Body(func() {
			panelRef = UseRef(c)
			Box(c).Ref(panelRef).Size(Px(200), Px(40)).Access(Access{
				Role:  input.RoleRegion,
				Label: "Details Panel",
			})
			btnRef = UseRef(c)
			Box(c).Ref(btnRef).Size(Px(120), Px(32)).Focusable().Access(Access{
				Role:     input.RoleButton,
				Label:    "Toggle Panel",
				Controls: []*Ref{panelRef},
			}).OnClick(func(*InputEvent) {
				btnClicks++
			}).Body(func() {
				Text(c, "Toggle", text.Style{})
			})
			// Virtualized list with only a tiny header/viewport node inside UI, backed by 10k AT rows.
			listRef = UseRef(c)
			Col(c).Ref(listRef).Size(Px(200), Px(200)).Scroll(ScrollOpts{State: sc, Axes: ScrollVertical}).Access(Access{
				Role:  input.RoleList,
				Label: "Huge List",
			}).AccessVirtual(prov).Body(func() {
				for i := 0; i < 10; i++ {
					Key(c, i, func() {
						Box(c).Size(Px(200), Px(20))
					})
				}
			})
		})
	}, TestViewOptions{Width: 320, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// 1. When AccessibilityOn() == false: zero AX tree materialization, zero provider queries, no-op Announce/Alert.
	v := tv.View
	if v.surf.AccessibilityOn() {
		t.Fatal("expected AccessibilityOn() == false initially")
	}
	if v.accessSync != nil {
		t.Fatal("expected v.accessSync == nil while AT is inactive")
	}
	if prov.countQueries != 0 {
		t.Fatalf("expected 0 AccessProvider queries when AT inactive, got %d", prov.countQueries)
	}
	v.Announce("ignored")
	v.Alert("ignored")
	if v.accessSync != nil {
		t.Fatal("expected Announce/Alert to stay no-op while AT inactive")
	}

	stats := v.Dev().ArenaStats()
	if stats.LiveNodes >= 40 {
		t.Fatalf("expected < 40 live UI nodes for virtual list, got %d", stats.LiveNodes)
	}

	// 2. Enable AT: lazy sync builds full AccessTree including 10,000 virtual rows!
	announceNow = true
	tv.Harness.SetAccessibility(true)
	tv.View.surf.MarkScopeDirty(1)
	tv.StepFrame(16 * time.Millisecond)

	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree after SetAccessibility(true)")
	}
	if prov.countQueries != 1 {
		t.Fatalf("expected AccessProvider queried once on AX enable, got %d", prov.countQueries)
	}
	if len(tree.Nodes) < 10000 {
		t.Fatalf("expected >= 10000 AccessNodes from virtual provider, got %d", len(tree.Nodes))
	}
	if len(tree.Announcements) != 1 || tree.Announcements[0] != "Loaded 10000 rows" {
		t.Fatalf("Announcements = %v, want [Loaded 10000 rows]", tree.Announcements)
	}
	if len(tree.Alerts) != 1 || tree.Alerts[0] != "Ready" {
		t.Fatalf("Alerts = %v, want [Ready]", tree.Alerts)
	}

	// Verify Controls resolution & virtual row #5000 action routing.
	btnID := btnRef.nodeID()
	panelID := panelRef.nodeID()
	var foundBtn, foundVirt5000 bool
	for _, n := range tree.Nodes {
		if n.ID == uint64(btnID) {
			foundBtn = true
			if n.Role != input.RoleButton || n.Label != "Toggle Panel" {
				t.Fatalf("btn access node mismatch: %+v", n)
			}
			if len(n.Controls) != 1 || n.Controls[0] != uint64(panelID) {
				t.Fatalf("btn.Controls = %v, want [%d]", n.Controls, panelID)
			}
		}
		if n.Label == "Row 5000" {
			foundVirt5000 = true
		}
	}
	if !foundBtn || !foundVirt5000 {
		t.Fatalf("foundBtn=%v foundVirt5000=%v", foundBtn, foundVirt5000)
	}

	listID := listRef.nodeID()
	tv.SendEvent(input.SurfaceEvent{
		Kind:   input.AccessAction,
		ID:     virtualAccessID(listID, 5000),
		Action: input.AccessPress,
	})
	if prov.clickedRow != 5000 {
		t.Fatalf("virtual AccessAction clickedRow = %d, want 5000", prov.clickedRow)
	}

	// Real node AccessFocus & AccessPress dispatch.
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: uint64(btnID), Action: input.AccessFocus})
	if !btnRef.IsFocused() {
		t.Fatal("expected AccessFocus action to focus btnRef")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: uint64(btnID), Action: input.AccessPress})
	if btnClicks != 1 {
		t.Fatalf("expected AccessPress action to invoke OnClick, btnClicks=%d", btnClicks)
	}

	// 3. Disable AT: provider is not queried on subsequent tree rebuilds.
	prevQueries := prov.countQueries
	tv.Harness.SetAccessibility(false)
	v.surf.MarkScopeDirty(1)
	tv.StepFrame(32 * time.Millisecond)
	if prov.countQueries != prevQueries {
		t.Fatalf("expected zero AccessProvider queries after AT disabled, got %d vs %d", prov.countQueries, prevQueries)
	}
}

func TestAccessTextRunsLineBoxesAndScrollIntoViewAction(t *testing.T) {
	t.Parallel()
	sc := NewScrollState()
	wantRuns := []input.AccessTextRun{{Family: "Mono", Start: 0, End: 4, Weight: 700}}
	wantBoxes := []input.AccessLineBox{{Line: 0, Bounds: geom.RectF{X: 12, Y: 14, W: 80, H: 18}}}

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(160)).Body(func() {
			Box(c).Size(Px(100), Px(30)).Focusable().Access(Access{
				Role:  input.RoleButton,
				Label: "Outside",
			})
			Col(c).Size(Px(200), Px(80)).Scroll(ScrollOpts{State: sc, Axes: ScrollVertical}).Body(func() {
				Box(c).Size(Px(120), Px(32)).Focusable().OnClick(func(*InputEvent) {}).Access(Access{
					Role:  input.RoleButton,
					Label: "Inside",
				})
				Box(c).Size(Px(160), Px(100)).Focusable().Access(Access{
					Role:      input.RoleTextField,
					Label:     "Editor",
					TextRuns:  wantRuns,
					LineBoxes: wantBoxes,
				})
			})
		})
	}, TestViewOptions{Width: 240, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	byLabel := make(map[string]input.AccessNode, len(tree.Nodes))
	for _, n := range tree.Nodes {
		byLabel[n.Label] = n
	}
	if out, ok := byLabel["Outside"]; !ok || out.Actions&input.ActionScrollIntoView != 0 {
		t.Fatalf("Outside node Actions=%v, must not advertise ActionScrollIntoView", out.Actions)
	}
	if in, ok := byLabel["Inside"]; !ok || in.Actions&input.ActionScrollIntoView == 0 {
		t.Fatalf("Inside node Actions=%v, expected ActionScrollIntoView inside scroll container", in.Actions)
	}
	ed, ok := byLabel["Editor"]
	if !ok {
		t.Fatal("missing Editor access node")
	}
	if ed.Actions&input.ActionScrollIntoView == 0 {
		t.Fatalf("Editor expected ActionScrollIntoView, got %v", ed.Actions)
	}
	if len(ed.TextRuns) != 1 || ed.TextRuns[0].Family != "Mono" || ed.TextRuns[0].Weight != 700 {
		t.Fatalf("TextRuns = %+v, want %+v", ed.TextRuns, wantRuns)
	}
	if len(ed.LineBoxes) != 1 || ed.LineBoxes[0].Bounds != wantBoxes[0].Bounds {
		t.Fatalf("LineBoxes = %+v, want %+v", ed.LineBoxes, wantBoxes)
	}
}

func TestAddDescribedBySurvivesAccessAndExitingPresenceExcludedFromAX(t *testing.T) {
	t.Parallel()
	showTip := NewState(true)

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Body(func() {
			tipRef := UseRef(c)
			Box(c).Size(Px(100), Px(30)).Focusable().
				// Attach DescribedBy BEFORE Access() to verify Access() preserves extraDescribedBy.
				AddDescribedBy(tipRef).
				Access(Access{
					Role:  input.RoleButton,
					Label: "ActionBtn",
				})
			Presence(c, showTip.Get(c), TransitionSpec{Duration: 80 * time.Millisecond}, func(c *Ctx, _ PresenceState) {
				Box(c).Ref(tipRef).Size(Px(80), Px(20)).Access(Access{
					Role:  input.RoleTooltip,
					Label: "HintTip",
				})
			})
		})
	}, TestViewOptions{Width: 240, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tree, _ := tv.Harness.AccessTree()
	var btnNode *input.AccessNode
	hasTip := false
	for i := range tree.Nodes {
		if tree.Nodes[i].Label == "ActionBtn" {
			btnNode = &tree.Nodes[i]
		}
		if tree.Nodes[i].Role == input.RoleTooltip {
			hasTip = true
		}
	}
	if btnNode == nil || len(btnNode.DescribedBy) != 1 || !hasTip {
		t.Fatalf("expected ActionBtn DescribedBy=[tip] + RoleTooltip, got btn=%+v hasTip=%v", btnNode, hasTip)
	}

	// Start exiting Presence -> RoleTooltip disappears from AX tree immediately while fading out.
	showTip.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	tree, _ = tv.Harness.AccessTree()
	for _, n := range tree.Nodes {
		if n.Role == input.RoleTooltip {
			t.Fatalf("exiting Presence tooltip still present in AX tree: %+v", n)
		}
	}
}

func TestAccessibilityBoundsReflectTranslations(t *testing.T) {
	t.Parallel()
	var tv *TestView
	offX := NewState[float32](12)
	offY := NewState[float32](-20)
	dynY := NewState[float32](15)

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Pos(10, 30).Size(Px(200), Px(160)).
			Translate(offX.Get(c), offY.Get(c)).
			Body(func() {
				Box(c).Pos(5, 8).Size(Px(80), Px(24)).
					BindTranslateY(StateFloat(c, dynY)).
					Access(Access{
						Role:  input.RoleButton,
						Label: "TranslatedBtn",
					})
			})
	}, TestViewOptions{Width: 300, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	findBtn := func() input.AccessNode {
		tree, _ := tv.Harness.AccessTree()
		for _, n := range tree.Nodes {
			if n.Label == "TranslatedBtn" {
				return n
			}
		}
		t.Fatal("TranslatedBtn not found in AccessTree")
		return input.AccessNode{}
	}

	got := findBtn()
	// X = outer(10 + 12) + child(5) = 27; Y = outer(30 - 20) + child(8 + 15) = 33
	if got.Bounds.X != 27 || got.Bounds.Y != 33 {
		t.Fatalf("initial translated bounds = %+v, want X=27 Y=33", got.Bounds)
	}

	offY.Set(-5)
	dynY.Set(25)
	tv.StepFrame(16 * time.Millisecond)
	got = findBtn()
	// X = 27; Y = outer(30 - 5) + child(8 + 25) = 58
	if got.Bounds.X != 27 || got.Bounds.Y != 58 {
		t.Fatalf("updated translated bounds = %+v, want X=27 Y=58", got.Bounds)
	}
}

func TestAccessBoundsIncludeLayerScaleAndTransformOrigin(t *testing.T) {
	t.Parallel()
	scale := NewState(float32(0.5))

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(400), Px(300)).Body(func() {
			Box(c).
				Pos(0, 0).Size(Px(200), Px(100)).
				TransformOrigin(0.5, 0.5).
				BindScale(StateFloat(c, scale)).
				Translate(100, 20).
				Access(Access{Role: input.RoleButton, Label: "ScaledBox"}).
				Body(func() {
					Box(c).
						Pos(20, 10).Size(Px(40), Px(20)).
						Access(Access{Role: input.RoleButton, Label: "ScaledInner"})
				})
		})
	}, TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	findNode := func(label string) input.AccessNode {
		tree, _ := tv.Harness.AccessTree()
		for _, n := range tree.Nodes {
			if n.Label == label {
				return n
			}
		}
		t.Fatalf("%q not found in AccessTree", label)
		return input.AccessNode{}
	}

	// Outer: rect(0,0,200,100), origin(100,50), scale 0.5, tx=100, ty=20
	// => X = 100 + 100*(1-0.5) = 150, Y = 20 + 50*(1-0.5) = 45, W = 100, H = 50
	// Inner: local(20,10,40,20) => X = 150 + 0.5*20 = 160, Y = 45 + 0.5*10 = 50, W = 20, H = 10
	gotOuter := findNode("ScaledBox")
	if gotOuter.Bounds != (geom.RectF{X: 150, Y: 45, W: 100, H: 50}) {
		t.Fatalf("ScaledBox bounds = %+v, want {150 45 100 50}", gotOuter.Bounds)
	}
	gotInner := findNode("ScaledInner")
	if gotInner.Bounds != (geom.RectF{X: 160, Y: 50, W: 20, H: 10}) {
		t.Fatalf("ScaledInner bounds = %+v, want {160 50 20 10}", gotInner.Bounds)
	}
}

func TestAccessibilityOffReleasesViewSyncState(t *testing.T) {
	t.Parallel()
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(240), Px(200)).Body(func() {
			for i := range 20 {
				Box(c).Size(Px(240), Px(24)).Access(Access{
					Role:  input.RoleButton,
					Label: fmt.Sprintf("Row %d", i),
				})
			}
		})
	}, TestViewOptions{Width: 240, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.Harness.SetAccessibility(true)
	tv.View.surf.MarkScopeDirty(1)
	tv.StepFrame(16 * time.Millisecond)
	if tv.View.accessSync == nil || tv.View.accessLiveGen == nil {
		t.Fatal("expected View accessSync and accessLiveGen populated when AT is active")
	}
	tree, _ := tv.Harness.AccessTree()
	if tree == nil || len(tree.Nodes) < 20 {
		t.Fatalf("expected >= 20 AccessNodes, got %v", tree)
	}

	// Disabling AT must flush and release View.accessSync + accessLiveGen.
	tv.Harness.SetAccessibility(false)
	tv.StepFrame(32 * time.Millisecond)
	if tv.View.accessSync != nil || tv.View.accessLiveGen != nil {
		t.Fatal("expected View accessSync/accessLiveGen released on AccessibilityOff")
	}

	// Re-enabling AT must rebuild AccessTree cleanly.
	tv.Harness.SetAccessibility(true)
	tv.View.surf.MarkScopeDirty(1)
	tv.StepFrame(48 * time.Millisecond)
	if tv.View.accessSync == nil {
		t.Fatal("expected View accessSync re-created after re-enabling AT")
	}
	tree2, _ := tv.Harness.AccessTree()
	if tree2 == nil || len(tree2.Nodes) < 20 {
		t.Fatalf("expected rebuilt >= 20 AccessNodes after reactivation, got %v", tree2)
	}
}
