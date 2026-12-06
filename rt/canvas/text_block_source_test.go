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

func TestTextBlockDocSubChunksLocalEditDamage(t *testing.T) {
	var sb strings.Builder
	for i := range 200 {
		fmt.Fprintf(&sb, "Para %04d: Mixed 汉字 and ASCII prose line wrapping inside retained document.\n", i)
	}
	src := text.NewSource(sb.String())

	var tb *canvas.TextBlock
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   800,
		Height:  600,
		Backend: "software",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				tb = canvas.NewTextBlock(s, canvas.TextBlockSpec{
					Layer:      0,
					ZOrder:     1,
					InlineRGBA: scene.PackRGBA8(15, 23, 42, 255),
					Source:     src,
					Params: text.Params{
						Style: text.Style{Size: 15, LineHeight: 1.45},
						Width: 640,
					},
					JoinedRuns: true,
					Opaque:     true,
				})
				tb.SetVisibleWindow(0, 600)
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

	chunksBefore := tb.ChunkIDs(nil)
	if len(chunksBefore) <= 4 {
		t.Fatalf("expected >4 per-paragraph sub-chunks in visible window, got %d", len(chunksBefore))
	}

	// Edit a middle visible paragraph without changing its line count.
	dl := tb.DocLayout()
	editPara := dl.ParagraphAtY(240)
	bStart, _ := src.ParagraphByteRange(editPara)
	src.Edit(bStart+len("Para 0000:"), 0, " ok")
	tb.NotifySourceEdit()
	h.StepFrame(8 * time.Millisecond)

	chunksAfter := tb.ChunkIDs(nil)
	if len(chunksAfter) != len(chunksBefore) {
		t.Fatalf("expected chunk count preserved on same-line-count edit: %d -> %d", len(chunksBefore), len(chunksAfter))
	}
	sameCount := 0
	for i := range chunksBefore {
		if chunksBefore[i] == chunksAfter[i] {
			sameCount++
		}
	}
	if sameCount != len(chunksBefore) {
		t.Fatalf("expected all retained sub-chunk IDs reused in place, matched %d/%d", sameCount, len(chunksBefore))
	}

	rects, full := h.Surface.Scene().LastAppDamageRects(nil)
	if full || len(rects) == 0 {
		t.Fatalf("expected narrow partial damage rect for single-paragraph edit, got full=%v rects=%+v", full, rects)
	}
	dirtyH := 0
	for _, r := range rects {
		dirtyH += r.Dy()
	}
	if dirtyH*4 >= 600 {
		t.Fatalf("expected single-paragraph edit damage height < 25%% of viewport (600), got %d (%+v)", dirtyH, rects)
	}

	allocs := testing.AllocsPerRun(20, func() {
		if tb.Sync() {
			t.Fatal("steady Sync should return false")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on steady DocLayout sub-chunk Sync(), got %v", allocs)
	}
}

func TestTextBlockDocSubChunksScrollRetentionAndInvalidation(t *testing.T) {
	t.Parallel()
	src := text.NewSource(buildLargeMultiParaText(32 * 1024))
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 800, Height: 600, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	tb := canvas.NewTextBlock(h.Surface, canvas.TextBlockSpec{
		Layer:      0,
		ZOrder:     2,
		InlineRGBA: scene.PackRGBA8(240, 240, 240, 255),
		Source:     src,
		Params: text.Params{
			Style: text.Style{Size: 14, LineHeight: 1.4},
			Width: 600,
		},
	})
	tb.SetVisibleWindow(0, 500)
	tb.Sync()

	first := tb.ChunkIDs(nil)
	if len(first) < 4 {
		t.Fatalf("expected >=4 visible chunks, got %d", len(first))
	}
	// Slight scroll keeps overlapping chunks retained and frees exited ones.
	tb.SetVisibleWindow(220, 720)
	tb.Sync()
	second := tb.ChunkIDs(nil)
	if len(second) < 4 {
		t.Fatalf("expected >=4 visible chunks after scroll, got %d", len(second))
	}
	inSecond := make(map[scene.ChunkID]bool, len(second))
	for _, id := range second {
		inSecond[id] = true
	}
	kept := 0
	freed := 0
	slab := h.Surface.Scene().Slab()
	for _, id := range first {
		if inSecond[id] {
			kept++
		} else {
			freed++
			if prims := slab.ChunkPrimitives(id); len(prims) != 0 {
				t.Fatalf("expected exited chunk %v freed, still had %d prims", id, len(prims))
			}
		}
	}
	if kept == 0 || freed == 0 {
		t.Fatalf("expected both kept overlap (%d) and freed scrolled-off (%d) chunks", kept, freed)
	}

	// Verify SetOrigin, SetColor, SetDecorations, SetZOrder, SetLayer, ClearChunks, Free.
	tb.SetOrigin(20, 12)
	tb.Sync()
	for _, id := range tb.ChunkIDs(nil) {
		prims := slab.ChunkPrimitives(id)
		if len(prims) == 0 || prims[0].Bounds[0] < 19 {
			t.Fatalf("expected SetOrigin(20,12) applied to sub-chunk %v, got %+v", id, prims)
		}
	}

	newCol := scene.PackRGBA8(10, 200, 120, 255)
	tb.SetColor(0, newCol)
	tb.Sync()
	if prims := slab.ChunkPrimitives(tb.ChunkID()); len(prims) == 0 || prims[0].InlineColor != newCol {
		t.Fatalf("expected SetColor propagated to sub-chunks, got %+v", prims)
	}

	rStart, rEnd := src.ParagraphRuneRange(tb.DocLayout().ParagraphAtY(240))
	tb.SetDecorations([]canvas.TextDecorationSpan{{Start: rStart, End: min(rStart+6, rEnd), Kind: text.Underline}})
	tb.Sync()

	tb.SetZOrder(9)
	tb.SetLayer(0)
	tb.Sync()

	tb.ClearChunks()
	if tb.HasChunks() || len(tb.ChunkIDs(nil)) != 0 {
		t.Fatalf("expected ClearChunks to release all sub-chunks")
	}
	if !tb.Sync() || len(tb.ChunkIDs(nil)) == 0 {
		t.Fatalf("expected Sync after ClearChunks to re-emit sub-chunks")
	}
	tb.Free()
	if tb.HasChunks() || len(tb.ChunkIDs(nil)) != 0 {
		t.Fatalf("expected Free to leave HasChunks() == false")
	}
}

func TestTextBlockDocSubChunksGiantSingleParagraphBanding(t *testing.T) {
	t.Parallel()
	const unit = "Long unwrapped single paragraph segment wrapping across lines repeatedly without newline. "
	src := text.NewSource(strings.Repeat(unit, 160))
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 640, Height: 480, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	tb := canvas.NewTextBlock(h.Surface, canvas.TextBlockSpec{
		Layer:      0,
		ZOrder:     1,
		InlineRGBA: scene.PackRGBA8(245, 245, 245, 255),
		Source:     src,
		Params: text.Params{
			Style: text.Style{Size: 14, LineHeight: 1.4},
			Width: 320,
		},
	})
	defer tb.Free()

	tb.SetVisibleWindow(0, 900)
	tb.Sync()

	lines := tb.DocLayout().ParagraphLines(0)
	if len(lines) <= 40 {
		t.Fatalf("expected >40 wrapped lines in giant single paragraph, got %d", len(lines))
	}
	ids := tb.ChunkIDs(nil)
	if len(ids) < 3 {
		t.Fatalf("expected giant single paragraph to split across >=3 line bands in [0,900), got %d chunks", len(ids))
	}
	slab := h.Surface.Scene().Slab()
	for _, id := range ids {
		for _, pr := range slab.ChunkPrimitives(id) {
			if pr.Bounds[1]+pr.Bounds[3] < -40 || pr.Bounds[1] > 940 {
				t.Fatalf("banded primitive outside visible window [0,900): %+v", pr.Bounds)
			}
		}
	}
}
