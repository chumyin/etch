package ui

import (
	"reflect"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
)

func typeHasPointers(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.UnsafePointer, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func, reflect.Interface, reflect.String:
		return true
	case reflect.Array:
		return typeHasPointers(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if typeHasPointers(t.Field(i).Type) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func TestHotNodeSizeAndPointersAndColdTextSize(t *testing.T) {
	t.Parallel()
	if sz := unsafe.Sizeof(hotNode{}); sz != 96 {
		t.Fatalf("hotNode size = %d, want 96", sz)
	}
	if typeHasPointers(reflect.TypeOf(hotNode{})) {
		t.Fatal("hotNode must contain 0 GC pointers")
	}
	if sz := unsafe.Sizeof(coldText{}); sz > 192 {
		t.Fatalf("coldText size = %d, want <= 192", sz)
	}
}

func TestRichTextSpansAndTruncateEnd(t *testing.T) {
	t.Parallel()
	widthSt := NewState(float32(400))
	var rtNode NodeID

	tv, err := NewTestView(func(c *Ctx) {
		w := widthSt.Get(c)
		Box(c).Size(Px(w), Px(40)).Bg(Hex(0x0B0F17)).Body(func() {
			h := RichText(c,
				TextSpan{Text: "αβ ", Color: Hex(0xFF4444)},
				TextSpan{Text: "mid "},
				TextSpan{Text: "tail-with-many-words-overflowing", Color: Hex(0x44FF88)},
			).
				Font("system-ui").
				FontSize(13).
				Weight(500).
				LineHeight(1.2).
				LetterSpacing(0.2).
				Color(Hex(0xE2E8F0)).
				W(Px(w)).
				NoWrap(true).
				Truncate(TruncateEnd)
			rtNode = h.id
		})
	}, TestViewOptions{Width: 420, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	v := tv.View
	n := &v.nodes[rtNode]
	ct := &v.coldTexts[n.coldText]

	if want := "αβ mid tail-with-many-words-overflowing"; ct.str != want {
		t.Fatalf("ct.str = %q, want %q", ct.str, want)
	}
	ex := v.coldTextExtraOf(ct)
	if ex == nil || len(ex.spans) != 2 {
		t.Fatalf("len(ex.spans) = %v, want 2", ex)
	}
	if ex.spans[0].Start != 0 || ex.spans[0].End != 3 {
		t.Fatalf("span[0] rune range = [%d,%d), want [0,3)", ex.spans[0].Start, ex.spans[0].End)
	}
	if ex.spans[1].Start != 7 || ex.spans[1].End != 39 {
		t.Fatalf("span[1] rune range = [%d,%d), want [7,39)", ex.spans[1].Start, ex.spans[1].End)
	}

	lWide := ct.block.Layout()
	if lWide == nil {
		t.Fatal("expected non-nil wide layout")
	}
	if lWide.Truncated {
		t.Fatalf("expected wide (400px) RichText not to truncate, got Truncated=true width=%v", lWide.Width)
	}

	// Verify both inline span colors and base Fg color are emitted in the scene chunk.
	primsWide := tv.Harness.Surface.Scene().Slab().ChunkPrimitives(ct.block.ChunkID())
	var sawRed, sawGreen, sawBase bool
	wantRed := Hex(0xFF4444).PackRGBA8()
	wantGreen := Hex(0x44FF88).PackRGBA8()
	wantBase := Hex(0xE2E8F0).PackRGBA8()
	for _, p := range primsWide {
		if p.Kind != scene.PrimGlyph {
			continue
		}
		if p.ParamID != 0 {
			sawBase = true
		} else if p.Flags&scene.PrimFlagInlineColor != 0 {
			switch p.InlineColor {
			case wantRed:
				sawRed = true
			case wantGreen:
				sawGreen = true
			case wantBase:
				sawBase = true
			}
		}
	}
	if !sawRed || !sawGreen || !sawBase {
		t.Fatalf("expected red span, green span, and base Fg glyphs; got red=%v green=%v base=%v", sawRed, sawGreen, sawBase)
	}

	// Calling SetColorSpans with identical spans must not mark chunkDirty.
	ct.block.SetColorSpans(ex.spans)
	if ct.block.Sync() {
		t.Fatal("expected SetColorSpans with equal spans to skip re-sync")
	}

	// Shrink container to 80px: must truncate with ellipsis cleanly and keep width <= 80.
	widthSt.Set(80)
	tv.StepFrame(16 * time.Millisecond)

	if p := ct.block.Params(); p.Width != 80 || p.MaxLines != 1 {
		t.Fatalf("narrow Params = (Width:%v, MaxLines:%d), want (80, 1)", p.Width, p.MaxLines)
	}
	lNarrow := ct.block.Layout()
	if lNarrow == nil || !lNarrow.Truncated || len(lNarrow.Lines) != 1 {
		t.Fatalf("expected single truncated line at 80px, got %+v", lNarrow)
	}
	if lNarrow.Lines[0].Width > 80+1e-3 {
		t.Fatalf("truncated line width %v exceeds 80px", lNarrow.Lines[0].Width)
	}
	primsNarrow := tv.Harness.Surface.Scene().Slab().ChunkPrimitives(ct.block.ChunkID())
	if len(primsNarrow) == 0 {
		t.Fatal("expected non-empty glyph primitives at 80px")
	}
	for _, p := range primsNarrow {
		if p.Bounds[0]+p.Bounds[2] > 82 {
			t.Fatalf("glyph primitive overflowed 80px box: bounds=%v", p.Bounds)
		}
	}
}

func TestResponsiveAndResponsiveClass(t *testing.T) {
	t.Parallel()
	if got := ClassifyWidth(0); got != SizeCompact {
		t.Fatalf("ClassifyWidth(0) = %v, want SizeCompact", got)
	}
	if got := ClassifyWidth(519.9); got != SizeCompact {
		t.Fatalf("ClassifyWidth(519.9) = %v, want SizeCompact", got)
	}
	if got := ClassifyWidth(520); got != SizeMedium {
		t.Fatalf("ClassifyWidth(520) = %v, want SizeMedium", got)
	}
	if got := ClassifyWidth(879.9); got != SizeMedium {
		t.Fatalf("ClassifyWidth(879.9) = %v, want SizeMedium", got)
	}
	if got := ClassifyWidth(880); got != SizeExpanded {
		t.Fatalf("ClassifyWidth(880) = %v, want SizeExpanded", got)
	}

	parentBuilds := 0
	respBuilds := 0
	classBuilds := 0
	var lastRespW float32
	var lastCls SizeClass
	var lastClsW float32

	tv, err := NewTestView(func(c *Ctx) {
		parentBuilds++
		Col(c).Fill().Body(func() {
			Responsive(c, func(c *Ctx, w, h float32) {
				respBuilds++
				lastRespW = w
				col := Hex(0xEF4444)
				if w >= 880 {
					col = Hex(0x22C55E)
				} else if w >= 520 {
					col = Hex(0x3B82F6)
				}
				Box(c).Fill().Bg(col)
			}).H(Px(50))

			ResponsiveClass(c, func(c *Ctx, cls SizeClass, w, h float32) {
				classBuilds++
				lastCls = cls
				lastClsW = w
				Box(c).Fill().Bg(Hex(0x1E293B))
			}).H(Px(50))
		})
	}, TestViewOptions{Width: 340, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if parentBuilds != 1 {
		t.Fatalf("parentBuilds on frame 0 = %d, want 1", parentBuilds)
	}
	if lastRespW != 340 {
		t.Fatalf("lastRespW at 340 = %v, want 340", lastRespW)
	}
	if lastCls != SizeCompact || lastClsW != 340 {
		t.Fatalf("ResponsiveClass at 340 = (%v, %v), want (SizeCompact, 340)", lastCls, lastClsW)
	}

	// Sub-breakpoint resize: 340 -> 400.
	// Responsive rebuilds; ResponsiveClass MUST NOT rebuild; parent MUST NOT rebuild.
	respBefore := respBuilds
	classBefore := classBuilds
	tv.Resize(400, 120, 1)
	tv.StepFrame(16 * time.Millisecond)

	if parentBuilds != 1 {
		t.Fatalf("parentBuilds after 340->400 = %d, want 1", parentBuilds)
	}
	if respBuilds != respBefore+1 || lastRespW != 400 {
		t.Fatalf("Responsive after 340->400: builds=%d->%d w=%v", respBefore, respBuilds, lastRespW)
	}
	if classBuilds != classBefore {
		t.Fatalf("ResponsiveClass rebuilt on sub-breakpoint 340->400: %d -> %d", classBefore, classBuilds)
	}

	// Cross 520 breakpoint: 400 -> 640 (SizeMedium).
	respBefore = respBuilds
	classBefore = classBuilds
	tv.Resize(640, 120, 1)
	tv.StepFrame(16 * time.Millisecond)

	if parentBuilds != 1 {
		t.Fatalf("parentBuilds after 400->640 = %d, want 1", parentBuilds)
	}
	if respBuilds != respBefore+1 || lastRespW != 640 {
		t.Fatalf("Responsive after 400->640: builds=%d->%d w=%v", respBefore, respBuilds, lastRespW)
	}
	if classBuilds != classBefore+1 || lastCls != SizeMedium || lastClsW != 640 {
		t.Fatalf("ResponsiveClass after 400->640: builds=%d->%d cls=%v w=%v", classBefore, classBuilds, lastCls, lastClsW)
	}

	// Sub-breakpoint resize within SizeMedium: 640 -> 700.
	classBefore = classBuilds
	tv.Resize(700, 120, 1)
	tv.StepFrame(16 * time.Millisecond)
	if classBuilds != classBefore {
		t.Fatalf("ResponsiveClass rebuilt on sub-breakpoint 640->700: %d -> %d", classBefore, classBuilds)
	}

	// Cross 880 breakpoint: 700 -> 1000 (SizeExpanded).
	respBefore = respBuilds
	classBefore = classBuilds
	tv.Resize(1000, 120, 1)
	tv.StepFrame(16 * time.Millisecond)

	if parentBuilds != 1 {
		t.Fatalf("parentBuilds after 700->1000 = %d, want 1", parentBuilds)
	}
	if respBuilds != respBefore+1 || lastRespW != 1000 {
		t.Fatalf("Responsive after 700->1000: builds=%d->%d w=%v", respBefore, respBuilds, lastRespW)
	}
	if classBuilds != classBefore+1 || lastCls != SizeExpanded || lastClsW != 1000 {
		t.Fatalf("ResponsiveClass after 700->1000: builds=%d->%d cls=%v w=%v", classBefore, classBuilds, lastCls, lastClsW)
	}

	// Sub-threshold 0.25 DIP change must NOT trigger Responsive rebuild.
	subWidth := NewState(float32(300))
	subBuilds := 0
	tvSub, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(subWidth.Get(c)), Px(40)).Body(func() {
			Responsive(c, func(c *Ctx, w, h float32) {
				subBuilds++
				Box(c).Fill()
			})
		})
	}, TestViewOptions{Width: 400, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView sub-threshold: %v", err)
	}
	defer tvSub.Close()
	tvSub.StepFrame(0)
	beforeSub := subBuilds
	subWidth.Set(300.25)
	tvSub.StepFrame(16 * time.Millisecond)
	if subBuilds != beforeSub {
		t.Fatalf("expected 0.25 DIP change not to rebuild Responsive: %d -> %d", beforeSub, subBuilds)
	}
}

func TestFlexRowShrinkTruncatedTextNextToBadge(t *testing.T) {
	t.Parallel()
	rowW := NewState(float32(400))
	bump := NewState(0)
	var richID, textID, badge1ID, badge2ID NodeID

	tv, err := NewTestView(func(c *Ctx) {
		w := rowW.Get(c)
		_ = bump.Get(c)
		Col(c).Size(Px(w), Px(80)).Bg(Hex(0x0B0F17)).Body(func() {
			Row(c).Size(Px(w), Px(30)).Align(AlignStart, AlignCenter).Body(func() {
				richID = RichText(c,
					TextSpan{Text: "ERR ", Color: Hex(0xEF4444)},
					TextSpan{Text: "Long diagnostic label that overflows 160px easily when shrunk", Color: Hex(0xF8FAFC)},
				).FontSize(13).NoWrap(true).Truncate(TruncateEnd).Shrink(1).MinW(Px(0)).id

				badge1ID = Box(c).Size(Px(40), Px(22)).Bg(Hex(0x22C55E)).Shrink(0).id
			})
			Row(c).Size(Px(w), Px(30)).Align(AlignStart, AlignCenter).Body(func() {
				textID = Text(c, "Another very long plain text label overflowing 160px", text.Style{Size: 13}).
					Fg(Hex(0xF8FAFC)).NoWrap(true).Truncate(TruncateEnd).Shrink(1).id

				badge2ID = Box(c).Size(Px(40), Px(22)).Bg(Hex(0x22C55E)).Shrink(0).id
			})
		})
	}, TestViewOptions{Width: 420, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Frame 0: wide layout (400px).
	tv.StepFrame(0)
	v := tv.View
	if v.nodes[richID].rect[2]+v.nodes[badge1ID].rect[2] > 400+1e-3 {
		t.Fatalf("wide row overflow: rich=%v badge=%v", v.nodes[richID].rect[2], v.nodes[badge1ID].rect[2])
	}

	// Frame 1: resize row from 400px -> 160px.
	// Text/RichText must shrink to 120px (160 - 40) and update TextBlock maxW cleanly.
	rowW.Set(160)
	tv.StepFrame(16 * time.Millisecond)

	for _, pair := range []struct {
		name  string
		txt   NodeID
		badge NodeID
	}{
		{"RichText+MinW(0)", richID, badge1ID},
		{"Text+defaultMinW", textID, badge2ID},
	} {
		tr := v.nodes[pair.txt].rect
		br := v.nodes[pair.badge].rect
		if tr[2] > 120+1e-3 || tr[2] < 119 {
			t.Fatalf("%s rect width = %v, want 120", pair.name, tr[2])
		}
		if br[0] < 120-1e-3 || br[2] != 40 {
			t.Fatalf("%s badge rect = %v, want x=120 w=40", pair.name, br)
		}
		ct := &v.coldTexts[v.nodes[pair.txt].coldText]
		if ct.lastMaxW != 120 {
			t.Fatalf("%s ct.lastMaxW = %v, want 120", pair.name, ct.lastMaxW)
		}
		if pw := ct.block.Params().Width; pw != 120 {
			t.Fatalf("%s block Params.Width = %v, want 120", pair.name, pw)
		}
		l := ct.block.Layout()
		if l == nil || !l.Truncated || l.Width > 120+1e-3 {
			t.Fatalf("%s expected truncated layout <= 120px, got %+v", pair.name, l)
		}
		for _, gl := range l.Lines[0].Glyphs {
			if gl.X+gl.Advance > br[0]+1e-3 {
				t.Fatalf("%s glyph advance (%v+%v) exceeds badge x=%v", pair.name, gl.X, gl.Advance, br[0])
			}
		}
		prims := tv.Harness.Surface.Scene().Slab().ChunkPrimitives(ct.block.ChunkID())
		for _, p := range prims {
			if p.Bounds[0]+p.Bounds[2] > br[0]+2 {
				t.Fatalf("%s glyph primitive (%v) overlaps badge at x=%v", pair.name, p.Bounds, br[0])
			}
		}
	}

	// Verify badge pixels at (140, 15) remain pure green (not overwritten by text).
	rw, rh, px := tv.Readback()
	if rw < 160 || rh < 30 {
		t.Fatalf("unexpected readback %dx%d", rw, rh)
	}
	off := (15*rw + 140) * 4
	r, g, b := px[off], px[off+1], px[off+2]
	if g < 180 || r > 60 || b > 120 {
		t.Fatalf("expected pure green badge pixel at (140,15), got RGBA(%d,%d,%d)", r, g, b)
	}

	// Trigger a rebuild at the same 160px width so memoValid hits on MinW(0) text node;
	// verify maxW remains 120 (not overwritten by measureNode's 160px availW).
	bump.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	ctRich := &v.coldTexts[v.nodes[richID].coldText]
	if ctRich.block.Params().Width != 120 {
		t.Fatalf("after memoized relayout at 160px: block Params.Width = %v, want 120", ctRich.block.Params().Width)
	}
}
