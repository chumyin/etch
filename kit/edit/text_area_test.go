package edit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTextAreaMultilineEnterUpDownTabAndZeroParentRebuild(t *testing.T) {
	val := ui.NewState("alpha beta\nhi\nalpha gamma")
	var submitted string
	var editorKey, expectedKey ui.NodeKey
	var lastRender edit.TextAreaRenderState
	builds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		expectedKey = c.KeyStrID("editor")
		h := edit.TextArea(c.KeyStr("editor"), val, edit.TextAreaOpts{
			Style:     text.Style{Size: 14},
			AcceptTab: true,
			Label:     "Notes",
			OnSubmit:  func(s string) { submitted = s },
			Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
				lastRender = st
				ui.Text(c, st.DisplayText, text.Style{Size: 14})
			},
		}).Size(ui.Px(260), ui.Px(140)).PadAll(8)
		editorKey = h.Key()
	}, uitest.TestViewOptions{Width: 300, Height: 180, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if editorKey == 0 || editorKey != expectedKey {
		t.Fatalf("returned Handle key = %d, want KeyStrID(\"editor\") = %d", editorKey, expectedKey)
	}

	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		found := false
		for _, n := range tree.Nodes {
			if n.Role == input.RoleTextField && n.Label == "Notes" && n.States&input.AccessMultiline != 0 {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected RoleTextField with AccessMultiline, got %+v", tree.Nodes)
		}
	}
	if len(lastRender.LineBoxes) != 3 {
		t.Fatalf("LineBoxes count = %d, want 3", len(lastRender.LineBoxes))
	}

	tv.View.Focus(editorKey)
	st := tv.Harness.TextInputState()
	if !st.Active {
		t.Fatal("expected TextArea TextInput active on Focus")
	}

	// Caret starts at end (line 2, col 11). Up -> end of "hi" (offset 13). Up -> col ~10 on line 0.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	if c := st.Client.Selection().Caret(); c != 13 {
		t.Fatalf("after Up to short line, caret = %d, want 13", c)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	if c := st.Client.Selection().Caret(); c < 8 || c > 10 {
		t.Fatalf("after Up to line 0, caret = %d, expected column preserved near 10", c)
	}

	// Home / End move within current line, not whole document.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	if c := st.Client.Selection().Caret(); c != 0 {
		t.Fatalf("Home on line 0 caret = %d, want 0", c)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	if c := st.Client.Selection().Caret(); c != 10 {
		t.Fatalf("End on line 0 caret = %d, want 10", c)
	}

	// Enter inserts newline; Tab inserts '\t'; Cmd+Enter calls OnSubmit.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	buildsBeforeSteady := builds
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "mid"})
	tv.StepFrame(16 * time.Millisecond)
	if builds != buildsBeforeSteady {
		t.Fatalf("steady TextArea typing rebuilt parent scope (%d -> %d)", buildsBeforeSteady, builds)
	}
	want := "alpha beta\n\tmid\nhi\nalpha gamma"
	if val.Peek() != want {
		t.Fatalf("after Enter+Tab+text, val = %q, want %q", val.Peek(), want)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter, Mods: input.ModSuper})
	if submitted != want {
		t.Fatalf("Cmd+Enter OnSubmit = %q, want %q", submitted, want)
	}
}

func TestTextAreaPointerTripleClickLineSelectAndScroll(t *testing.T) {
	val := ui.NewState("line zero\nline one\nline two\nline three\nline four\nline five\nline six")
	sc := ui.NewScrollState()
	var editorKey ui.NodeKey
	var lastRender edit.TextAreaRenderState

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		editorKey = edit.TextArea(c.KeyStr("editor"), val, edit.TextAreaOpts{
			Style:  text.Style{Size: 14},
			Scroll: sc,
			Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
				lastRender = st
				ui.Text(c, st.DisplayText, text.Style{Size: 14})
			},
		}).Size(ui.Px(220), ui.Px(60)).PadAll(4).Key()
	}, uitest.TestViewOptions{Width: 260, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(editorKey)
	st := tv.Harness.TextInputState()

	// Triple-click on line 1 ("line one", starting at rune/UTF-16 offset 10) selects only line 1.
	r, _, ok := st.Client.BoundsForRange(input.TextRange{Start: 12, End: 12})
	if !ok {
		t.Fatal("BoundsForRange failed")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: r.X, Y: r.Y + r.H*0.5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: r.X, Y: r.Y + r.H*0.5, Button: 0, Clicks: 3})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: r.X, Y: r.Y + r.H*0.5, Button: 0})
	if got := lastRender.Buffer.SelectedText(); got != "line one" {
		t.Fatalf("triple-click SelectedText = %q, want %q", got, "line one")
	}

	// PageDown from start scrolls viewport to keep bottom lines visible.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome, Mods: input.ModSuper})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyPageDown})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyPageDown})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd, Mods: input.ModSuper})
	tv.StepFrame(16 * time.Millisecond)
	_, sy := sc.Offset()
	if sy <= 0 {
		t.Fatalf("expected vertical scroll offset > 0 after moving to bottom, got %.2f", sy)
	}
}

func TestTextAreaCustomRenderPaddingWrapAndScrollCaretCoords(t *testing.T) {
	val := ui.NewState("line zero\nline one\nline two\nline three\nline four\nline five\nline six")
	sc := ui.NewScrollState()
	var editorKey ui.NodeKey
	var lastRender edit.TextAreaRenderState

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		editorKey = edit.TextArea(c.KeyStr("editor"), val, edit.TextAreaOpts{
			Style:  text.Style{Size: 14},
			Scroll: sc,
			Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
				lastRender = st
				ui.Text(c, st.DisplayText, text.Style{Size: 14})
			},
		}).Size(ui.Px(220), ui.Px(60)).PadAll(12).Key()
	}, uitest.TestViewOptions{Width: 260, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(editorKey)
	// Caret is at end of document (line 6). Record its content-space Y before & after scrolling.
	tv.StepFrame(16 * time.Millisecond)
	unscrolledY := lastRender.CaretRect.Y
	sc.ScrollTo(0, 30)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.StepFrame(16 * time.Millisecond)
	scrolledY := lastRender.CaretRect.Y
	if unscrolledY <= 0 {
		t.Fatalf("expected positive CaretRect.Y on line 6, got %.2f", unscrolledY)
	}
	if scrolledY < unscrolledY-2 || scrolledY > unscrolledY+2 {
		t.Fatalf("TextAreaRenderState.CaretRect.Y shifted across scroll (unscrolled=%.2f scrolled=%.2f); must remain in content coordinates", unscrolledY, scrolledY)
	}
}

func TestTextInputAndTextAreaDefaultCaretAndNoOpMarkedText(t *testing.T) {
	inVal := ui.NewState("hi")
	caretCol := ui.Hex(0xFF0000)
	onChanges := 0
	var inKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0xFFFFFF)).Body(func() {
			inKey = edit.TextInput(c.KeyStr("in"), inVal, edit.TextInputOpts{
				Style:      text.Style{Size: 14},
				CaretColor: &caretCol,
				OnChange:   func(string) { onChanges++ },
			}).Size(ui.Px(160), ui.Px(32)).PadXY(8, 0).Key()
		})
	}, uitest.TestViewOptions{Width: 180, Height: 48, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(inKey)
	tv.StepFrame(16 * time.Millisecond)

	// Verify default TextInput (Render == nil) renders the red caret pixel when focused.
	w, h, pix := tv.Readback()
	foundRed := false
	for y := 0; y < h && !foundRed; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			if pix[off] > 200 && pix[off+1] < 50 && pix[off+2] < 50 {
				foundRed = true
				break
			}
		}
	}
	if !foundRed {
		t.Fatal("expected default TextInput to render visible CaretColor when focused")
	}

	// No-op SetMarkedText(nil, "", 0..0) must not spuriously fire OnChange.
	st := tv.Harness.TextInputState()
	st.Client.SetMarkedText(nil, "", input.TextRange{})
	if onChanges != 0 {
		t.Fatalf("no-op SetMarkedText fired OnChange %d times, want 0", onChanges)
	}
}

func TestTextAreaScrollHitTestAndOriginStayStable(t *testing.T) {
	outerScroll := ui.NewScrollState()
	innerScroll := ui.NewScrollState()
	val := ui.NewState("line0 aaa\nline1 bbb\nline2 ccc\nline3 ddd\nline4 eee\nline5 fff\nline6 ggg\nline7 hhh\nline8 iii\nline9 jjj")
	var lastRender edit.TextAreaRenderState

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c.KeyStr("outer")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).ScrollState(outerScroll, ui.ScrollOpts{
			Axes: ui.ScrollVertical,
		}).Body(func() {
			ui.Box(c.KeyStr("topSpacer")).Size(ui.Fill, ui.Px(200))
			edit.TextArea(c.KeyStr("ed"), val, edit.TextAreaOpts{
				Style:  text.Style{Size: 12, LineHeight: 1.5},
				Scroll: innerScroll,
				Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
					lastRender = st
					ui.Text(c, st.DisplayText, text.Style{Size: 12, LineHeight: 1.5})
				},
			}).Size(ui.Px(260), ui.Px(120)).PadXY(12, 10)
			ui.Box(c.KeyStr("botSpacer")).Size(ui.Fill, ui.Px(200))
		})
	}, uitest.TestViewOptions{Width: 300, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Scroll outer container down 160px so TextArea sits at window Y=40..160.
	outerScroll.ScrollTo(0, 160)
	// Scroll inner TextArea down 36px (~2 lines at 18px line height).
	innerScroll.ScrollTo(0, 36)
	tv.StepFrame(16 * time.Millisecond)

	// Click near top of visible text inside TextArea (window Y = 40 + padTop(10) + 8 = 58).
	clickAt := func(x, y float64) {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, X: x, Y: y, Clicks: 1})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, X: x, Y: y})
		tv.StepFrame(16 * time.Millisecond)
	}
	clickAt(40, 58)
	if lastRender.CaretRect.Y < 28 || lastRender.CaretRect.Y > 56 {
		t.Fatalf("scrolled click landed at wrong CaretRect.Y=%.2f (want ~36..54 on line 2, not double-scrolled)", lastRender.CaretRect.Y)
	}

	// Scroll inner TextArea back to 0 and click the same window coordinate: must hit line 0.
	innerScroll.ScrollTo(0, 0)
	tv.StepFrame(16 * time.Millisecond)
	clickAt(40, 58)
	if lastRender.CaretRect.Y > 8 {
		t.Fatalf("after scrolling back to 0, click at line 0 landed at CaretRect.Y=%.2f (want < 8; origin corrupted by prior scroll)", lastRender.CaretRect.Y)
	}
}

func TestTextAreaAutoScrollsCaretOnTypingAndNoWrapHorizontal(t *testing.T) {
	// 1. Vertical auto-scroll when typing via IME ReplaceText beyond viewport height,
	//    while manual scroll-up is preserved across unrelated parent rebuilds.
	scV := ui.NewScrollState()
	valV := ui.NewState("line0")
	bump := ui.NewState(0)
	var keyV ui.NodeKey

	tvV, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = bump.Get(c)
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			keyV = edit.TextArea(c.KeyStr("edV"), valV, edit.TextAreaOpts{
				Style:  text.Style{Size: 12, LineHeight: 1.5},
				Scroll: scV,
			}).Size(ui.Px(180), ui.Px(60)).PadXY(8, 6).Key()
		})
	}, uitest.TestViewOptions{Width: 200, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView vertical: %v", err)
	}
	defer tvV.Close()
	tvV.StepFrame(0)

	tvV.View.Focus(keyV)
	clV := tvV.Harness.TextInputState().Client
	clV.ReplaceText(nil, "\nline1\nline2\nline3\nline4\nline5\nline6")
	tvV.StepFrame(16 * time.Millisecond)
	_, sy := scV.Offset()
	if sy <= 0 {
		t.Fatalf("expected vertical auto-scroll after IME multiline insert, got scrollY=%.2f", sy)
	}

	// Manual scroll back up must not snap back on unrelated parent rebuild.
	scV.ScrollTo(0, 0)
	bump.Set(1)
	tvV.StepFrame(16 * time.Millisecond)
	_, syAfter := scV.Offset()
	if syAfter != 0 {
		t.Fatalf("unrelated parent rebuild snapped manual scroll back to %.2f, want 0", syAfter)
	}

	// 2. Horizontal auto-scroll in NoWrap: true mode.
	scH := ui.NewScrollState()
	valH := ui.NewState("start")
	var keyH ui.NodeKey

	tvH, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			keyH = edit.TextArea(c.KeyStr("edH"), valH, edit.TextAreaOpts{
				Style:  text.Style{Size: 12, LineHeight: 1.5},
				NoWrap: true,
				Scroll: scH,
			}).Size(ui.Px(120), ui.Px(60)).PadXY(8, 6).Key()
		})
	}, uitest.TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView horizontal: %v", err)
	}
	defer tvH.Close()
	tvH.StepFrame(0)

	tvH.View.Focus(keyH)
	clH := tvH.Harness.TextInputState().Client
	clH.ReplaceText(nil, "_very_long_unwrapped_code_identifier_past_right_edge")
	tvH.StepFrame(16 * time.Millisecond)
	sx, _ := scH.Offset()
	if sx <= 0 {
		t.Fatalf("expected horizontal auto-scroll in NoWrap TextArea, got scrollX=%.2f", sx)
	}
}
