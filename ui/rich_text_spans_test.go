package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
)

func TestRichTextExtendedSpansBgDecorationAndTypography(t *testing.T) {
	t.Parallel()
	var richID, baseID NodeID

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(420), Px(160)).Bg(Hex(0x0B0F17)).PadAll(8).Gap(12).Body(func() {
			r := RichText(c,
				TextSpan{
					Text:          "BigLink",
					Color:         Hex(0xEF4444),
					Bg:            Hex(0x1D4ED8),
					FontSize:      24,
					Weight:        700,
					Italic:        true,
					LetterSpacing: 2,
					Underline:     true,
				},
				TextSpan{Text: " plain "},
				TextSpan{
					Text:          "Deleted",
					Color:         Hex(0x38BDF8),
					Strikethrough: true,
				},
			).TextStyle(TextStyle{Family: "system-ui", Size: 13}).Fg(Hex(0xE2E8F0))
			richID = r.id

			b := Text(c, "BigLink plain Deleted", TextStyle{Family: "system-ui", Size: 13}).Fg(Hex(0xE2E8F0))
			baseID = b.id
		})
	}, TestViewOptions{Width: 420, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	v := tv.View
	richCT := v.coldTexts.at(int(v.nodes.at(int(richID)).coldText))
	baseCT := v.coldTexts.at(int(v.nodes.at(int(baseID)).coldText))
	ex := v.coldTextExtraOf(richCT)
	if ex == nil {
		t.Fatal("expected coldTextExtra on RichText node")
	}
	if ex.encodedSpans == "" {
		t.Fatal("expected encodedSpans for FontSize/Weight/Italic/LetterSpacing")
	}
	if len(ex.bgSpans) != 1 || ex.bgSpans[0].Start != 0 || ex.bgSpans[0].End != 7 {
		t.Fatalf("unexpected bgSpans: %+v", ex.bgSpans)
	}
	if len(ex.decs) != 2 {
		t.Fatalf("len(ex.decs) = %d, want 2", len(ex.decs))
	}
	if ex.decs[0].Kind != text.Underline || ex.decs[0].InlineRGBA != Hex(0xEF4444).PackRGBA8() {
		t.Fatalf("unexpected dec[0]: %+v", ex.decs[0])
	}
	if ex.decs[1].Kind != text.Strikethrough || ex.decs[1].InlineRGBA != Hex(0x38BDF8).PackRGBA8() {
		t.Fatalf("unexpected dec[1]: %+v", ex.decs[1])
	}

	richLay := richCT.block.Layout()
	baseLay := baseCT.block.Layout()
	if richLay == nil || baseLay == nil {
		t.Fatal("expected shaped layouts")
	}
	if richLay.Width <= baseLay.Width {
		t.Fatalf("expected rich layout width (%v) > plain baseline (%v)", richLay.Width, baseLay.Width)
	}
	if richLay.Height <= baseLay.Height {
		t.Fatalf("expected rich layout height (%v) > plain baseline (%v)", richLay.Height, baseLay.Height)
	}

	// Verify Bg highlight actually paints blue background pixels behind "BigLink".
	rw, _, pix := tv.Readback()
	rects := richLay.SelectionVisual(0, 7, false)
	if len(rects) == 0 {
		t.Fatal("expected non-empty selection rect for span 0")
	}
	nx := int(v.nodes.at(int(richID)).rect[0] + rects[0].X + rects[0].W*0.5)
	ny := int(v.nodes.at(int(richID)).rect[1] + 2)
	off := (ny*rw + nx) * 4
	rPix, bPix := pix[off], pix[off+2]
	if bPix <= rPix {
		t.Fatalf("expected blue-tinted Bg highlight pixel near (%d,%d), got RGBA=(%d,%d,%d,%d)", nx, ny, pix[off], pix[off+1], pix[off+2], pix[off+3])
	}
}

func TestRichTextSpanClickHitTestingAndReuseReset(t *testing.T) {
	t.Parallel()
	usePlain := NewState(false)
	var rtID NodeID
	var spanAClicks, spanBClicks, nodeClicks int

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(360), Px(80)).PadAll(10).Body(func() {
			if usePlain.Get(c) {
				h := Text(c, "Alpha | Beta", TextStyle{})
				rtID = h.id
				return
			}
			h := RichText(c,
				TextSpan{
					Text:  "Alpha",
					Color: Hex(0x38BDF8),
					OnClick: func(ev *InputEvent) {
						spanAClicks++
					},
				},
				TextSpan{Text: " | "},
				TextSpan{
					Text:  "Beta",
					Color: Hex(0xF472B6),
					OnClick: func(ev *InputEvent) {
						spanBClicks++
						ev.StopPropagation()
					},
				},
			).PadTRBL(0, 0, 0, 12).TextStyle(TextStyle{Family: "system-ui", Size: 16}).OnClick(func(*InputEvent) {
				nodeClicks++
			})
			rtID = h.id
		})
	}, TestViewOptions{Width: 360, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	ct := v.coldTexts.at(int(v.nodes.at(int(rtID)).coldText))
	lay := ct.block.Layout()
	if lay == nil {
		t.Fatal("expected shaped RichText layout")
	}
	insets := v.nodeContentInsets(rtID, false)
	wx := v.nodes.at(int(rtID)).rect[0] + insets.Left
	wy := v.nodes.at(int(rtID)).rect[1] + insets.Top

	clickRectCenter := func(start, end int) {
		rects := lay.SelectionVisual(start, end, false)
		if len(rects) == 0 {
			t.Fatalf("empty SelectionVisual for [%d,%d)", start, end)
		}
		x := float64(wx + rects[0].X + rects[0].W*0.5)
		y := float64(wy + rects[0].Y + rects[0].H*0.5)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Clicks: 1})
		tv.StepFrame(16 * time.Millisecond)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Clicks: 1})
		tv.StepFrame(16 * time.Millisecond)
	}

	// Click "Alpha" (0..5): Span A + node OnClick fire (Span A did not StopPropagation).
	clickRectCenter(0, 5)
	if spanAClicks != 1 || spanBClicks != 0 || nodeClicks != 1 {
		t.Fatalf("after clicking Alpha: A=%d B=%d node=%d, want 1/0/1", spanAClicks, spanBClicks, nodeClicks)
	}

	// Click "Beta" (8..12): Span B fires and StopPropagation blocks node OnClick.
	clickRectCenter(8, 12)
	if spanAClicks != 1 || spanBClicks != 1 || nodeClicks != 1 {
		t.Fatalf("after clicking Beta: A=%d B=%d node=%d, want 1/1/1", spanAClicks, spanBClicks, nodeClicks)
	}

	// Click unstyled separator " | " (5..8): only node OnClick fires.
	clickRectCenter(5, 8)
	if spanAClicks != 1 || spanBClicks != 1 || nodeClicks != 2 {
		t.Fatalf("after clicking gap: A=%d B=%d node=%d, want 1/1/2", spanAClicks, spanBClicks, nodeClicks)
	}

	// Rebuild same node with plain Text -> all RichText span metadata and hasSpanClick clear cleanly.
	usePlain.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	ex := v.coldTextExtraOf(ct)
	if ex != nil && (len(ex.spans) != 0 || len(ex.bgSpans) != 0 || len(ex.decs) != 0 || ex.encodedSpans != "" || len(ex.hitSpans) != 0) {
		t.Fatalf("expected plain Text reuse to clear all RichText span state, got %+v", *ex)
	}
	if in := v.nodeInteractIf(rtID); in != nil && in.hasSpanClick {
		t.Fatal("expected hasSpanClick=false after plain Text reuse")
	}
}
