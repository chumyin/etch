package canvas_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
)

func buildLargeMultiParaText(targetBytes int) string {
	const body = "The quick brown fox jumps over the lazy dog inside Etch retained TextBlock. "
	var b strings.Builder
	b.Grow(targetBytes + 128)
	for i := 0; b.Len() < targetBytes; i++ {
		fmt.Fprintf(&b, "Line %05d: %s\n", i, body)
	}
	return b.String()
}

func TestTextBlock1MColdOpenAndSourceEdit(t *testing.T) {
	doc := buildLargeMultiParaText(1 << 20)
	src := text.NewSource(doc)

	var tb *canvas.TextBlock
	var fgParam, selParam scene.ParamID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   800,
		Height:  600,
		Backend: "software",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				fgParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.95, 0.98, 1)})
				selParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.25, 0.45, 0.9, 0.4)})
				tb = canvas.NewTextBlock(s, canvas.TextBlockSpec{
					Layer:    0,
					ZOrder:   1,
					FgParam:  fgParam,
					SelParam: selParam,
					Source:   src,
					Params: text.Params{
						Style: text.Style{Size: 14},
						Width: 640,
					},
					JoinedRuns: true,
					Opaque:     true,
				})
				tb.Sync()
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&(content.DirtyLayout|content.DirtyPaint) != 0 && tb != nil {
					tb.Sync()
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	if !tb.HasContent() {
		t.Fatal("expected HasContent() == true")
	}
	dl := tb.DocLayout()
	if dl == nil {
		t.Fatal("expected DocLayout to be active when Source is attached")
	}
	totalParas := dl.ParagraphCount()
	shapedCold := dl.ShapedCount()
	if totalParas < 5000 {
		t.Fatalf("expected >5000 paragraphs in 1 MiB doc, got %d", totalParas)
	}
	if shapedCold == 0 || shapedCold*10 >= totalParas {
		t.Fatalf("expected cold open to shape << 10%% of paragraphs, got %d / %d", shapedCold, totalParas)
	}

	// Size() must only shape active window and still report full Fenwick TotalHeight.
	w, totalH := tb.Size()
	if w <= 0 || totalH <= 0 {
		t.Fatalf("expected positive Size(), got (%v, %v)", w, totalH)
	}
	if dl.ShapedCount() != shapedCold {
		t.Fatalf("Size() unexpectedly shaped extra paragraphs: %d -> %d", shapedCold, dl.ShapedCount())
	}

	// Scroll to deep offset ~60% down the document.
	scrollY := totalH * 0.60
	tb.SetVisibleWindow(scrollY, scrollY+600)
	h.StepFrame(8 * time.Millisecond)

	shapedScrolled := dl.ShapedCount()
	if shapedScrolled <= shapedCold || shapedScrolled*10 >= totalParas {
		t.Fatalf("expected scroll to shape only new window (<< 10%%), got %d / %d", shapedScrolled, totalParas)
	}

	// Verify emitted primitives all fall within [scrollY-40, scrollY+640).
	prims := h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())
	if len(prims) == 0 {
		t.Fatal("expected glyph primitives in scrolled visible window")
	}
	for i, pr := range prims {
		if pr.Bounds[1]+pr.Bounds[3] < scrollY-40 || pr.Bounds[1] > scrollY+640 {
			t.Fatalf("prim %d outside visible window [%v, %v): Y=%v H=%v", i, scrollY, scrollY+600, pr.Bounds[1], pr.Bounds[3])
		}
	}

	// Edit a visible paragraph in Source and verify only that paragraph is re-shaped & no root rebuild occurs.
	rebuildsBefore := h.Runtime.Probe.Summary().RootRebuilds
	opsBefore := dl.ShapeOps()
	editPara := dl.ParagraphAtY(scrollY + 120)
	bStart, _ := src.ParagraphByteRange(editPara)
	src.Edit(bStart+len("Line 00000: "), 0, "[PATCHED] ")
	tb.NotifySourceEdit()
	h.StepFrame(8 * time.Millisecond)

	if h.Runtime.Probe.Summary().RootRebuilds != rebuildsBefore {
		t.Fatalf("Source edit triggered root rebuild: %d -> %d", rebuildsBefore, h.Runtime.Probe.Summary().RootRebuilds)
	}
	opsDelta := dl.ShapeOps() - opsBefore
	if opsDelta == 0 || opsDelta > 2 {
		t.Fatalf("expected Source.Edit to shape only edited paragraph, got opsDelta=%d", opsDelta)
	}

	// Foreground / selection / IME window mapping on DocLayout-backed TextBlock.
	rStart, rEnd := src.ParagraphRuneRange(editPara)
	tb.SetFgSpans([]text.ColorSpan{{Start: rStart, End: rEnd, InlineRGBA: scene.PackRGBA8(255, 180, 90, 255)}})
	tb.SetBgSpans([]canvas.TextBgSpan{{Start: rStart, End: rStart + 10, InlineRGBA: scene.PackRGBA8(40, 80, 120, 180)}})
	tb.SetDecorations([]canvas.TextDecorationSpan{{Start: rStart, End: rStart + 10, Kind: text.Underline}})
	// Even a full-document Select All must only emit visible selection rects without shaping offscreen paragraphs.
	shapedBeforeSel := dl.ShapedCount()
	tb.SetSelection(0, src.RuneLen(), rStart+5, true)
	tb.Sync()
	tb.SyncIME(12, 24, driver.TextPurposeNormal, true)
	if dl.ShapedCount() != shapedBeforeSel {
		t.Fatalf("selection/IME shaped offscreen paragraphs: %d -> %d", shapedBeforeSel, dl.ShapedCount())
	}
	tis := h.TextInputState()
	if !tis.Active || tis.Caret.H <= 0 {
		t.Fatalf("expected active IME state, got %+v", tis)
	}
	if tis.Text != src.Paragraph(editPara) || tis.Start != 0 || tis.End != rEnd-rStart {
		t.Fatalf("expected IME window mapped to paragraph %d, got textLen=%d start=%d end=%d", editPara, len(tis.Text), tis.Start, tis.End)
	}

	// Steady-frame Sync must allocate 0 bytes/op.
	allocs := testing.AllocsPerRun(20, func() {
		if tb.Sync() {
			t.Fatal("steady Sync should return false")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on steady DocLayout TextBlock.Sync(), got %v", allocs)
	}

	// Verify SetSource switches cleanly and empty Source reports HasContent() == false.
	emptySrc := text.NewSource("")
	tb.SetSource(emptySrc)
	if tb.HasContent() {
		t.Fatal("expected HasContent() == false for empty Source")
	}
	tb.Sync()
	if dl := tb.DocLayout(); dl == nil || dl.ParagraphCount() != 1 {
		t.Fatalf("expected 1 paragraph after SetSource(empty), got %v", dl)
	}
}

func TestTextBlockAutoDocLayoutThresholdAndFallbackMaterialize(t *testing.T) {
	t.Parallel()
	largeDoc := buildLargeMultiParaText(24 * 1024)
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 400, Height: 300, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	tb := canvas.NewTextBlock(h.Surface, canvas.TextBlockSpec{
		Layer:      0,
		ZOrder:     1,
		InlineRGBA: scene.PackRGBA8(240, 240, 240, 255),
		Params: text.Params{
			Text:  largeDoc,
			Style: text.Style{Size: 14},
			Width: 320,
		},
	})
	defer tb.Free()

	tb.Sync()
	dl := tb.DocLayout()
	if dl == nil {
		t.Fatal("expected >= 16 KiB wrapped multi-paragraph TextBlock to auto-enable DocLayout")
	}
	if dl.ShapedCount() >= dl.ParagraphCount() {
		t.Fatalf("expected lazy partial shaping, got %d / %d", dl.ShapedCount(), dl.ParagraphCount())
	}

	// Explicit Layout() fallback materializes the complete *text.Layout cleanly.
	full := tb.Layout()
	if full == nil || len(full.Lines) < dl.ParagraphCount() {
		t.Fatalf("expected materialized Layout with all paragraphs, got %v", full)
	}
	if dl.ShapedCount() != dl.ParagraphCount() {
		t.Fatalf("expected all paragraphs shaped after MaterializeLayout, got %d / %d", dl.ShapedCount(), dl.ParagraphCount())
	}
}

func TestTextBlockSetTextPreservesDocLayout(t *testing.T) {
	t.Parallel()
	largeDoc := buildLargeMultiParaText(24 * 1024)
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 400, Height: 300, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	tb := canvas.NewTextBlock(h.Surface, canvas.TextBlockSpec{
		Layer:      0,
		ZOrder:     1,
		InlineRGBA: scene.PackRGBA8(240, 240, 240, 255),
		Params: text.Params{
			Text:  largeDoc,
			Style: text.Style{Size: 14},
			Width: 320,
		},
	})
	defer tb.Free()

	tb.Sync()
	dl := tb.DocLayout()
	if dl == nil {
		t.Fatal("expected DocLayout for 24 KiB wrapped doc")
	}

	opsBefore := dl.ShapeOps()
	edited := strings.Replace(largeDoc, "Line 00001:", "Line XXXXX:", 1)
	if !tb.SetText(edited) {
		t.Fatal("expected SetText to return true")
	}
	tb.Sync()
	if tb.DocLayout() != dl {
		t.Fatal("expected SetText to preserve existing DocLayout instance")
	}
	if ops := dl.ShapeOps() - opsBefore; ops != 1 {
		t.Fatalf("expected SetText diff to reshape only 1 paragraph, got %d", ops)
	}
	if dl.Source().String() != edited {
		t.Fatal("DocLayout Source text did not match edited string")
	}
}

func TestTextBlockSetText240LinesMidEdit(t *testing.T) {
	t.Parallel()
	var sb strings.Builder
	for i := range 240 {
		if i == 120 {
			sb.WriteString("MIDDLE_MARKER_LINE_TO_REVEAL\n")
		} else if i == 220 {
			sb.WriteString("BOTTOM_MARKER_LINE_TO_REVEAL\n")
		} else {
			fmt.Fprintf(&sb, "Line %03d: Scrollable document content with consistent metrics and glyphs.\n", i)
		}
	}
	orig := sb.String()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 640, Height: 300, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	tb := canvas.NewTextBlock(h.Surface, canvas.TextBlockSpec{
		Layer:      0,
		ZOrder:     1,
		InlineRGBA: scene.PackRGBA8(248, 250, 252, 255),
		Params: text.Params{
			Text:  orig,
			Style: text.Style{Size: 16, LineHeight: 1.5},
			Width: 600,
		},
	})
	defer tb.Free()

	tb.SetVisibleWindow(0, 812)
	tb.Sync()
	_, _ = tb.Size()

	tb.SetVisibleWindow(4946, 5758)
	tb.Sync()
	_, h1 := tb.Size()

	parts := strings.SplitAfter(orig, "MIDDLE_MARKER_LINE_TO_REVEAL\n")
	edited := parts[0] + "EDITED_VISIBLE_INSERTION\n" + parts[1]
	tb.SetText(edited)
	_, h2 := tb.Size()
	if !tb.Sync() {
		t.Fatal("expected Sync() after SetText to return true")
	}
	if h2 == h1 {
		t.Fatalf("expected height change after newline insert: h1=%.1f h2=%.1f", h1, h2)
	}
}
