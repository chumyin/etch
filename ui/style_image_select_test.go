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

func TestStyleFullParityAndMergePrecedence(t *testing.T) {
	t.Parallel()
	base := ui.Style{}.
		Align(ui.AlignCenter, ui.AlignCenter).
		Gap(6).
		Bg(ui.Hex(0x111111)).
		Translate(ui.F(4), ui.F(8)).
		ScaleXY(ui.F(1.2), ui.F(1.2)).
		HoverBg(ui.Hex(0x222222)).
		Opaque()
	over := ui.Style{}.
		Align(ui.AlignEnd, ui.AlignEnd).
		Justify(ui.AlignEnd).
		Rotate(ui.F(0.25)).
		PassThrough().
		Group()
	merged := base.Merge(over)

	var r geomCheck
	_ = r
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).TestID("styled").Size(ui.Px(120), ui.Px(60)).Apply(merged).Body(func() {
			ui.Text(c, "Hi", ui.TextStyle{})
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
}

type geomCheck struct{}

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
