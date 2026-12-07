package ui_test

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestStyleInteractiveMergePrecedence(t *testing.T) {
	t.Parallel()
	base := ui.Style{}.
		Bg(ui.Hex(0xFF0000)).
		Fg(ui.Hex(0x222222)).
		Opacity(0.8).
		Border(ui.Stroke(4, ui.Hex(0x00FF00)))
	over := ui.Style{}.
		Bg(ui.Hex(0x0000FF)).
		Opacity(0.5)
	merged := base.Merge(over)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().Bg(ui.Hex(0x000000)).Body(func() {
			ui.Box(c).TestID("styled").
				Size(ui.Px(120), ui.Px(60)).
				Bg(ui.Hex(0x202020)).
				Hover(merged)
		})
	}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	n := tv.MustFindByTestID(t, "styled")
	if n.Bounds.W != 120 || n.Bounds.H != 60 {
		t.Fatalf("unexpected bounds: %+v", n.Bounds)
	}
	tv.Hover(n)
	tv.Settle(30)

	w, _, px := tv.Readback()
	pix := func(x, y int) (r, g, b uint8) {
		i := (y*w + x) * 4
		return px[i], px[i+1], px[i+2]
	}
	// Interior should reflect over.Bg (0x0000FF) blended at over.Opacity (0.5) over black -> blue ~128, red ~0.
	ir, ig, ib := pix(60, 30)
	if ir > 20 || ig > 20 || ib < 90 || ib > 165 {
		t.Fatalf("expected merged hover interior (~0,0,128), got (%d,%d,%d)", ir, ig, ib)
	}
	// Border pixel (x=1, y=30) should preserve base.Border (0x00FF00) at over.Opacity (0.5) -> green ~128.
	br, bg, bb := pix(1, 30)
	if bg < 80 || br > 25 || bb > 25 {
		t.Fatalf("expected preserved base hover border (~0,128,0), got (%d,%d,%d)", br, bg, bb)
	}
}

func TestAsyncImageLifecycleAndZeroLeaks(t *testing.T) {
	t.Parallel()
	mounted := ui.NewState(true)
	imgKey := ui.NewState("one")

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		if !mounted.Get(c) {
			ui.Box(c).Size(ui.Px(64), ui.Px(64))
			return
		}
		k := imgKey.Get(c)
		ui.AsyncImage(c, k, func(ctx context.Context) (image.Image, error) {
			if k == "err" {
				return nil, errors.New("decode failed")
			}
			img := image.NewNRGBA(image.Rect(0, 0, 16, 12))
			for y := 0; y < 12; y++ {
				for x := 0; x < 16; x++ {
					img.SetNRGBA(x, y, color.NRGBA{R: 0x33, G: 0x88, B: 0xEE, A: 0xFF})
				}
			}
			return img, nil
		}, ui.AsyncImageOpts{
			Width:  64,
			Height: 48,
			Fit:    ui.ImageFitContain,
			Alt:    "sample " + k,
			Placeholder: func(c *ui.Ctx) ui.Handle {
				return ui.Box(c).TestID("placeholder").Size(ui.Px(64), ui.Px(48))
			},
			Error: func(c *ui.Ctx, e error) ui.Handle {
				return ui.Text(c, e.Error(), ui.TextStyle{}).TestID("img-err")
			},
		})
	}, uitest.TestViewOptions{Width: 160, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.WaitTasks(t, 2*time.Second)
	tv.StepFrame(0)
	if _, ok := tv.FindByRole(input.RoleImage, "sample one"); !ok {
		t.Fatalf("expected loaded image with RoleImage + Alt label")
	}
	if tv.Harness.Runtime.Images.UsedBytes() == 0 {
		t.Fatalf("expected ImageCache UsedBytes > 0 while mounted")
	}

	// Swap key -> old pinned handle released and new error fallback shown with 0 bytes retained.
	imgKey.Set("err")
	tv.StepFrame(0)
	tv.WaitTasks(t, 2*time.Second)
	tv.StepFrame(0)
	tv.MustFindByTestID(t, "img-err")
	if got := tv.Harness.Runtime.Images.UsedBytes(); got != 0 {
		t.Fatalf("expected 0 cached bytes after switching to error key, got %d", got)
	}

	// Reload valid key then unmount -> 0 bytes leaked.
	imgKey.Set("two")
	tv.StepFrame(0)
	tv.WaitTasks(t, 2*time.Second)
	tv.StepFrame(0)
	if tv.Harness.Runtime.Images.UsedBytes() == 0 {
		t.Fatalf("expected ImageCache UsedBytes > 0 for key two")
	}
	mounted.Set(false)
	tv.StepFrame(0)
	if got := tv.Harness.Runtime.Images.UsedBytes(); got != 0 {
		t.Fatalf("expected 0 ImageCacheBytes after AsyncImage unmount, got %d", got)
	}
}

func TestSelectableTextDragWordSelectCopyAndParamZeroLeak(t *testing.T) {
	t.Parallel()
	mounted := ui.NewState(true)
	var copied string
	var clipBuf string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		if !mounted.Get(c) {
			ui.Box(c).Size(ui.Px(100), ui.Px(40))
			return
		}
		ui.Box(c).Pos(10, 10).Size(ui.Px(220), ui.Px(40)).Body(func() {
			ui.Text(c, "Hello selectable world", ui.TextStyle{Size: 16}).
				TestID("seltext").
				Selectable(ui.SelectableOpts{
					WriteClipboard: func(s string) { clipBuf = s },
					OnCopy: func(s string) {
						copied = s
					},
				})
		})
	}, uitest.TestViewOptions{Width: 260, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	baseParams := tv.Harness.Surface.Scene().Params().LiveCount()

	node := tv.MustFindByTestID(t, "seltext")
	tv.Hover(node)
	if got := tv.Cursor(); got != input.CursorText {
		t.Fatalf("expected CursorText on Selectable text, got %v", got)
	}

	// Double-click inside the first word ("Hello") and copy with Cmd+C.
	tv.DoubleClick(node)
	tv.PressKey(input.KeyC, input.ModSuper)
	if copied == "" {
		t.Fatalf("expected non-empty double-click copied text")
	}
	if clipBuf != copied {
		t.Fatalf("clipboard mismatch: got %q, want %q", clipBuf, copied)
	}

	// Select All (Cmd+A) + Copy (Cmd+C) -> exact full string.
	copied = ""
	tv.PressKey(input.KeyA, input.ModSuper)
	tv.PressKey(input.KeyC, input.ModSuper)
	if copied != "Hello selectable world" {
		t.Fatalf("Cmd+A/Cmd+C mismatch: got %q", copied)
	}
	if clipBuf != "Hello selectable world" {
		t.Fatalf("Cmd+A/Cmd+C clipboard mismatch: got %q", clipBuf)
	}

	// Drag across substring + unmount must release selection ParamID back to baseline.
	tv.Drag(node.Bounds.X+2, node.Bounds.Y+8, node.Bounds.X+40, node.Bounds.Y+8)
	mounted.Set(false)
	tv.StepFrame(0)
	if got := tv.Harness.Surface.Scene().Params().LiveCount(); got > baseParams {
		t.Fatalf("selection ParamID leaked on unmount: got %d > base %d", got, baseParams)
	}
}

func TestDynamicCursorSyncsOnCommitWhileHovered(t *testing.T) {
	t.Parallel()
	cur := ui.NewState(input.CursorText)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).TestID("editor").Size(ui.Px(120), ui.Px(60)).Cursor(cur.Get(c))
	}, uitest.TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	node := tv.MustFindByTestID(t, "editor")
	tv.Hover(node)
	if got := tv.Cursor(); got != input.CursorText {
		t.Fatalf("initial hover cursor = %v, want CursorText", got)
	}

	// Updating cursor on the hovered node without moving the pointer must sync on commit.
	cur.Set(input.CursorResizeEW)
	tv.StepFrame(16 * 1e6)
	if got := tv.Cursor(); got != input.CursorResizeEW {
		t.Fatalf("updated cursor while hovered = %v, want CursorResizeEW", got)
	}

	cur.Set(input.CursorText)
	tv.StepFrame(32 * 1e6)
	if got := tv.Cursor(); got != input.CursorText {
		t.Fatalf("restored cursor while hovered = %v, want CursorText", got)
	}
}
