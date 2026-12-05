package ui_test

import (
	"bytes"
	"fmt"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"strings"
	"testing"
	"time"
)

func TestScrollVisibleWindowCullsLongTextAndUpdatesOnScrollAndEdit(t *testing.T) {
	t.Parallel()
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

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c.KeyStr("scroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
			ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
			Bg(ui.Hex(0x0A0F1C)).
			Pad(ui.Edge{Left: 20, Right: 20, Top: 20, Bottom: 20}).
			Body(func() {
				ui.TextState(c, doc, text.Style{Size: 16, LineHeight: 1.5}).Fg(ui.Hex(0xF8FAFC))
			})
	}, uitest.TestViewOptions{Width: 640, Height: 300, Scale: 1, Backend: "software"})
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
	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 320, Y: 150, DY: 40,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: 24 * time.Millisecond,
	})
	tv.StepFrame(8 * time.Millisecond)
	if bp := countBrightPixels(); bp < 100 {
		t.Fatalf("expected rendered text pixels near bottom after scroll, got bright=%d", bp)
	}
}

func TestScrollDeferredTextSyncParity(t *testing.T) {
	t.Parallel()
	buildGridView := func(wideInit bool) (*uitest.TestView, *ui.State[bool], *ui.ScrollState) {
		wide := ui.NewState(wideInit)
		scrollSt := ui.NewScrollState()
		bodies := make([]string, 120)
		for i := range bodies {
			bodies[i] = fmt.Sprintf("Card %03d summary: mixed 中文排版 and English metrics force wrapping across reflow.", i+1)
		}
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			gridW := float32(660)
			cardW := float32(204)
			if wide.Get(c) {
				gridW = 900
				cardW = 168
			}
			ui.Col(c.KeyStr("scroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Bg(ui.Hex(0x0A0F1C)).
				Pad(ui.Edge{Left: 16, Right: 16, Top: 16, Bottom: 16}).
				Body(func() {
					ui.Wrap(c.KeyStr("wrapGrid")).Size(ui.Px(gridW), ui.Hug).Gap(10).Body(func() {
						for i := range bodies {
							ui.Col(c.KeyInt(i)).Size(ui.Px(cardW), ui.Hug).Bg(ui.Hex(0x162033)).Radius(8).
								Pad(ui.Edge{Left: 10, Right: 10, Top: 8, Bottom: 8}).Gap(4).
								Body(func() {
									ui.Text(c, fmt.Sprintf("Item #%03d", i+1), text.Style{Size: 12, Weight: 600}).Fg(ui.Hex(0xF8FAFC))
									ui.Text(c, bodies[i], text.Style{Size: 11, LineHeight: 1.35}).Fg(ui.Hex(0x94A3B8))
								})
						}
					})
				})
		}, uitest.TestViewOptions{Width: 960, Height: 480, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		tv.StepFrame(0)
		return tv, wide, scrollSt
	}

	tv, wide, scrollSt := buildGridView(true)
	defer tv.Close()
	chunksInit := tv.Harness.Surface.Scene().Slab().LiveChunks()
	// Frame 0 already defers offscreen card TextBlocks (120 bg chunks + ~50% visible card texts << 360).
	if chunksInit >= 260 {
		t.Fatalf("expected Frame-0 offscreen text deferral to cap initial live chunks (<260), got %d", chunksInit)
	}

	// Reflow wide -> narrow: offscreen card TextBlocks remain deferred until scrolled near viewport.
	wide.Set(false)
	tv.StepFrame(8 * time.Millisecond)
	chunksReflow := tv.Harness.Surface.Scene().Slab().LiveChunks()
	if chunksReflow >= 260 {
		t.Fatalf("expected offscreen deferred sync to bound live chunks on reflow: before=%d after=%d", chunksInit, chunksReflow)
	}

	// Scroll to middle and compare pixel-for-pixel against a fresh non-deferred view built directly at narrow width.
	_, ch := scrollSt.ContentSize()
	_, vh := scrollSt.ViewportSize()
	midY := max(ch*0.5-vh*0.5, 0)
	scrollSt.ScrollTo(0, midY)
	tv.StepFrame(8 * time.Millisecond)
	_, _, gotMid := tv.Readback()
	gotMidCopy := append([]byte(nil), gotMid...)

	ref, _, refScroll := buildGridView(false)
	defer ref.Close()
	refScroll.ScrollTo(0, midY)
	ref.StepFrame(8 * time.Millisecond)
	_, _, wantMid := ref.Readback()
	if !bytes.Equal(gotMidCopy, wantMid) {
		t.Fatalf("scrolled deferred mid-viewport framebuffer mismatch vs fresh reference (scrollY=%.1f)", midY)
	}

	// Scroll further via PointerScroll and confirm pixel parity holds at bottom-ish scroll offsets too.
	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 480, Y: 240, DY: 600,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: 24 * time.Millisecond,
	})
	tv.StepFrame(8 * time.Millisecond)
	ref.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 480, Y: 240, DY: 600,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: 24 * time.Millisecond,
	})
	ref.StepFrame(8 * time.Millisecond)
	_, _, gotBot := tv.Readback()
	_, _, wantBot := ref.Readback()
	if !bytes.Equal(gotBot, wantBot) {
		t.Fatal("wheel-scrolled deferred framebuffer mismatch vs fresh reference")
	}

	// Toggle width back while scrolled and confirm live chunks stay bounded.
	wide.Set(true)
	tv.StepFrame(8 * time.Millisecond)
	if got := tv.Harness.Surface.Scene().Slab().LiveChunks(); got >= 260 {
		t.Fatalf("expected deferred sync to keep live chunks bounded on reverse reflow: got=%d init=%d", got, chunksInit)
	}
}
