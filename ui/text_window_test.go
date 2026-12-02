package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/ui"
)

func TestScrollVisibleWindowCullsLongTextAndUpdatesOnScrollAndEdit(t *testing.T) {
	var b strings.Builder
	for i := range 240 {
		if i == 120 {
			b.WriteString("MIDDLE_MARKER_LINE_TO_REVEAL\n")
		} else if i == 220 {
			b.WriteString("BOTTOM_MARKER_LINE_TO_REVEAL\n")
		} else {
			fmt.Fprintf(&b, "Line %03d: Scrollable document content with consistent metrics and glyphs.\n", i)
		}
	}
	doc := ui.NewState(b.String())
	scrollSt := ui.NewScrollState()

	tv, err := ui.NewTestView(func(c *ui.Ctx) {
		ui.Col(c.KeyStr("scroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
			ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
			Bg(ui.Hex(0x0A0F1C)).
			Pad(ui.Edge{Left: 20, Right: 20, Top: 20, Bottom: 20}).
			Body(func() {
				ui.TextState(c, doc, text.Style{Size: 16, LineHeight: 1.5}).Fg(ui.Hex(0xF8FAFC))
			})
	}, ui.TestViewOptions{Width: 640, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	// Total runes across 240 lines > 15,000, while viewport + 2*overscan (~812px) fits ~34 lines.
	st0 := tv.Harness.Surface.Scene().Slab().Stats()
	if st0.LivePrimitives > 3500 {
		t.Fatalf("expected long scrolling text to be windowed at Y=0, got LivePrimitives=%d (>3500)", st0.LivePrimitives)
	}

	countBrightPixels := func() int {
		_, _, pix := tv.Readback()
		bright := 0
		for i := 0; i+3 < len(pix); i += 4 {
			if pix[i] > 100 || pix[i+1] > 100 || pix[i+2] > 100 {
				bright++
			}
		}
		return bright
	}

	if bp := countBrightPixels(); bp < 200 {
		t.Fatalf("expected rendered text pixels at top, got bright=%d", bp)
	}

	// Scroll to middle via ScrollTo: newly revealed lines must be emitted and visible.
	_, ch := scrollSt.ContentSize()
	_, vh := scrollSt.ViewportSize()
	midY := max(ch/2-vh/2, 0)
	scrollSt.ScrollTo(0, midY)
	tv.StepFrame(8 * time.Millisecond)

	if bp := countBrightPixels(); bp < 200 {
		t.Fatalf("expected rendered text pixels after ScrollTo mid (%.1f), got bright=%d", midY, bp)
	}
	stMid := tv.Harness.Surface.Scene().Slab().Stats()
	if stMid.LivePrimitives > 4500 {
		t.Fatalf("expected windowed emission at mid scroll, got LivePrimitives=%d", stMid.LivePrimitives)
	}

	// Edit text while scrolled to middle: visible pixels must change immediately without emitting all lines.
	_, _, beforeEdit := tv.Readback()
	beforeCopy := append([]byte(nil), beforeEdit...)
	lines := strings.SplitAfter(doc.Peek(), "MIDDLE_MARKER_LINE_TO_REVEAL\n")
	if len(lines) != 2 {
		t.Fatalf("expected split at middle marker")
	}
	doc.Set(lines[0] + "EDITED_VISIBLE_INSERTION\n" + lines[1])
	tv.StepFrame(8 * time.Millisecond)

	_, _, afterEdit := tv.Readback()
	diff := 0
	for i := range beforeCopy {
		if beforeCopy[i] != afterEdit[i] {
			diff++
		}
	}
	if diff == 0 {
		t.Fatal("expected mid-document edit to visibly update scrolled viewport pixels immediately")
	}

	// Scroll to bottom via wheel event and confirm content still renders cleanly.
	scrollSt.ScrollTo(0, max(ch-vh-40, 0))
	tv.StepFrame(8 * time.Millisecond)
	tv.SendEvent(geom.SurfaceEvent{
		Kind: geom.PointerScroll, X: 320, Y: 150, DY: 40,
		Precise: true, ScrollPhase: geom.ScrollPhaseChanged, Timestamp: 24 * time.Millisecond,
	})
	tv.StepFrame(8 * time.Millisecond)
	if bp := countBrightPixels(); bp < 100 {
		t.Fatalf("expected rendered text pixels near bottom after scroll, got bright=%d", bp)
	}
}
