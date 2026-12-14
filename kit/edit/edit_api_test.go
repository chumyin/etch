package edit_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

// Regression: TextInput/TextArea overwrote an external TextBuffer's
// MaxLength/Filter/ReadOnly/... on every build even when opts left them unset.
func TestExternalTextBufferConfigPreserved(t *testing.T) {
	t.Parallel()
	inBuf := edit.NewTextBuffer("")
	inBuf.MaxLength = 3
	inBuf.Filter = strings.ToUpper
	areaBuf := edit.NewTextBuffer("")
	areaBuf.MaxLength = 4
	areaBuf.MaskChar = '*'
	val := ui.NewState("")
	area := ui.NewState("")
	readOnly := ui.NewState(false)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ro := readOnly.Get(c)
		ui.Col(c).Body(func() {
			edit.TextInput(c, val, edit.TextInputOpts{Buffer: inBuf, TestID: "in", ReadOnly: ro}).Size(ui.Px(200), ui.Px(24))
			edit.TextArea(c, area, edit.TextAreaOpts{Buffer: areaBuf, TestID: "area"}).Size(ui.Px(200), ui.Px(60))
		})
	}, uitest.TestViewOptions{Width: 240, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if inBuf.MaxLength != 3 || inBuf.Filter == nil || areaBuf.MaxLength != 4 || areaBuf.MaskChar != '*' {
		t.Fatalf("external buffer config clobbered: in max=%d filter=%v area max=%d mask=%q",
			inBuf.MaxLength, inBuf.Filter != nil, areaBuf.MaxLength, areaBuf.MaskChar)
	}
	tv.FocusTestID(t, "in")
	tv.TypeText("abcd")
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != "ABC" {
		t.Fatalf("typed into external buffer = %q, want ABC (Filter+MaxLength kept)", val.Peek())
	}
	// Opts that are set win while set, and the buffer's own value returns after.
	readOnly.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if !inBuf.ReadOnly {
		t.Fatal("ReadOnly opt not applied to external buffer")
	}
	readOnly.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if inBuf.ReadOnly || inBuf.MaxLength != 3 {
		t.Fatalf("external buffer not restored: ReadOnly=%v MaxLength=%d", inBuf.ReadOnly, inBuf.MaxLength)
	}
}

func TestTextAreaRenderStateScrollAndTextLayout(t *testing.T) {
	t.Parallel()
	val := ui.NewState(strings.Repeat("line\n", 40))
	scroll := ui.NewScrollState()
	var last edit.TextAreaRenderState
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		edit.TextArea(c, val, edit.TextAreaOpts{
			Scroll: scroll,
			TestID: "area",
			Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
				last = st
				ui.Text(c, st.DisplayText).OnLayout(func(b, _ geom.RectF) { st.OnTextLayout(b) })
			},
		}).Size(ui.Px(200), ui.Px(80))
	}, uitest.TestViewOptions{Width: 240, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if last.OnTextLayout == nil {
		t.Fatal("TextAreaRenderState.OnTextLayout is nil")
	}
	scroll.ScrollTo(0, 40)
	val.Set(val.Peek() + "x")
	tv.StepFrame(16 * time.Millisecond)
	if last.ScrollY != 40 || last.ScrollX != 0 {
		t.Fatalf("render state scroll = (%v, %v), want (0, 40)", last.ScrollX, last.ScrollY)
	}
}

func TestTextInputRenderContextMenuReplacesDefault(t *testing.T) {
	t.Parallel()
	val := ui.NewState("hello")
	areaVal := ui.NewState("world")
	var openSeen, areaOpenSeen bool
	var labels []string
	clip := "pasted"
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			edit.TextInput(c, val, edit.TextInputOpts{
				TestID:         "in",
				ReadClipboard:  func() string { return clip },
				WriteClipboard: func(s string) { clip = s },
				RenderContextMenu: func(c *ui.Ctx, p edit.TextContextMenuParts) {
					if p.IsOpen {
						openSeen = true
						labels = labels[:0]
						for _, it := range p.Items {
							labels = append(labels, it.Label)
						}
					}
					opts := p.MenuOpts()
					opts.RenderItem = func(c *ui.Ctx, h ui.Handle, it overlay.MenuItem, _ overlay.MenuRenderItemState) {
						h.TestID("menu-" + it.Label)
					}
					overlay.PopupContextMenu(c, opts)
				},
			}).Size(ui.Px(200), ui.Px(24))
			edit.TextArea(c, areaVal, edit.TextAreaOpts{
				TestID:         "area",
				ReadClipboard:  func() string { return clip },
				WriteClipboard: func(s string) { clip = s },
				RenderContextMenu: func(c *ui.Ctx, p edit.TextContextMenuParts) {
					if p.IsOpen {
						areaOpenSeen = true
					}
					opts := p.MenuOpts()
					opts.RenderItem = func(c *ui.Ctx, h ui.Handle, it overlay.MenuItem, _ overlay.MenuRenderItemState) {
						h.TestID("area-menu-" + it.Label)
					}
					overlay.PopupContextMenu(c, opts)
				},
			}).Size(ui.Px(200), ui.Px(60))
		})
	}, uitest.TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	tv.FocusTestID(t, "in")
	tv.PressKey(input.KeyContextMenu)
	tv.StepFrame(16 * time.Millisecond)
	if !openSeen || len(labels) == 0 {
		t.Fatalf("custom context menu not invoked open with items: open=%v items=%v", openSeen, labels)
	}
	if _, ok := tv.FindByTestID("menu-" + labels[0]); !ok {
		t.Fatalf("custom RenderItem output %q not found", "menu-"+labels[0])
	}
	tv.PressKey(input.KeyEscape)
	tv.StepFrame(16 * time.Millisecond)

	tv.FocusTestID(t, "area")
	tv.PressKey(input.KeyContextMenu)
	tv.StepFrame(16 * time.Millisecond)
	if !areaOpenSeen {
		t.Fatal("TextArea RenderContextMenu not invoked when open")
	}
}
