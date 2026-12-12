package ui

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
)

func TestFlexRowInHugColWithMinHeightAndRelayoutTextSync(t *testing.T) {
	t.Parallel()
	tick := NewState(0)
	var rowID, descID, ctrlID NodeID
	v := newHeadlessView(nil, 460, 400, 2, func(c *Ctx) {
		_ = tick.Get(c)
		Col(c).W(Px(440)).Body(func() {
			Col(c).Shrink(0).W(Pct(1)).MinW(Px(0)).Body(func() {
				row := Row(c).W(Pct(1)).MinW(Px(0)).MinH(Px(44)).
					Align(AlignSpaceBetween, AlignCenter).
					Gap(16).PadXY(16, 12).Body(func() {
					Col(c).W(Flex(1)).MinW(Px(0)).Gap(2).Body(func() {
						Text(c, "Spacing", text.Style{Size: 14, LineHeight: 20.0 / 14.0}).W(Pct(1)).MinW(Px(0))
						d := Text(c, "From compact to loose: a body line's height over its text's size; headings, lists and code follows in proportion.",
							text.Style{Size: 12, LineHeight: 16.0 / 12.0}).W(Pct(1)).MinW(Px(0))
						descID = d.id
					})
					ctrl := Box(c).W(Px(124)).H(Px(32))
					ctrlID = ctrl.id
				})
				rowID = row.id
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	checkFrame := func(label string) {
		t.Helper()
		rowBox := v.box(rowID)
		descBox := v.box(descID)
		ctrlBox := v.box(ctrlID)
		if descBox.Rect[2] <= 0 || descBox.Rect[3] <= 16 {
			t.Fatalf("%s: expected wrapped multi-line desc, got rect=%v", label, descBox.Rect)
		}
		// Row height must fit top/bottom pad (24) + title (20) + gap (2) + wrapped desc height.
		wantMinRowH := float32(24 + 20 + 2) + descBox.Rect[3] - 0.5
		if rowBox.Rect[3] < wantMinRowH {
			t.Fatalf("%s: row height %.1f crushed below wrapped content %.1f (desc=%v)", label, rowBox.Rect[3], wantMinRowH, descBox.Rect)
		}
		// Description box must not overlap the right-hand control.
		if descBox.AbsX+descBox.Rect[2] > ctrlBox.AbsX-15.5 {
			t.Fatalf("%s: desc right %.1f overlaps control left %.1f", label, descBox.AbsX+descBox.Rect[2], ctrlBox.AbsX)
		}
		// Underlying shaped text.Layout must remain wrapped at descBox.Rect[2], not clobbered by measureNode.
		tx := v.nodeText(descID)
		if tx == nil || tx.layout == nil {
			t.Fatalf("%s: missing text layout", label)
		}
		if math.Abs(float64(tx.layout.Params.Width-descBox.Rect[2])) > 0.5 {
			t.Fatalf("%s: tx.layout.Params.Width=%.1f desynced from desc rect width %.1f", label, tx.layout.Params.Width, descBox.Rect[2])
		}
		if tx.layout.Width > descBox.Rect[2]+1.0 {
			t.Fatalf("%s: shaped text width %.1f overflows desc rect width %.1f", label, tx.layout.Width, descBox.Rect[2])
		}
	}

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	checkFrame("frame1")

	// Trigger a parent relayout on frame 2 (the exact path where measureNode previously clobbered tx.layout).
	tick.Set(1)
	v.markNodeDirty(v.rootNode, nodeDirtyLayout)
	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	checkFrame("frame2")
}

func TestMeasureFitContentFlyoutMenuDoesNotInflateToWorkArea(t *testing.T) {
	t.Parallel()
	var menuID, rowID, sepID, shortcutID NodeID
	v := newHeadlessView(nil, 240, 200, 2, func(c *Ctx) {
		menu := Col(c).MinW(Px(180)).Align(AlignStart, AlignStretch).PadAll(5).Gap(2).Body(func() {
			r := Row(c).Align(AlignStart, AlignCenter).PadXY(8, 5).Gap(8).Body(func() {
				Box(c).Size(Px(14), Px(14))
				Text(c, "Open Alongside", text.Style{Size: 13}).NoWrap()
				Box(c).W(Flex(1)).MinW(Px(16)).H(Px(1))
				sc := Text(c, "Cmd+D", text.Style{Size: 12}).NoWrap()
				shortcutID = sc.id
			})
			rowID = r.id
			sep := Box(c).W(Flex(1)).H(Px(1))
			sepID = sep.id
		})
		menuID = menu.id
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	w, h := v.MeasureFitContent(1728, 0)
	if w < 180 || w > 340 {
		t.Fatalf("MeasureFitContent(1728, 0) inflated menu width: got %.1fx%.1f, want tight [180..340]", w, h)
	}
	if h <= 0 || h > 200 {
		t.Fatalf("MeasureFitContent(1728, 0) unexpected height %.1f", h)
	}

	v.surf.Resize(w, h, 2)
	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	menuBox, rowBox, sepBox, scBox := v.box(menuID), v.box(rowID), v.box(sepID), v.box(shortcutID)
	innerW := menuBox.Rect[2] - 10
	if math.Abs(float64(sepBox.Rect[2]-innerW)) > 1.0 {
		t.Fatalf("separator width %.1f != menu inner width %.1f", sepBox.Rect[2], innerW)
	}
	wantRight := rowBox.AbsX + rowBox.Rect[2] - 8
	gotRight := scBox.AbsX + scBox.Rect[2]
	if math.Abs(float64(gotRight-wantRight)) > 1.5 {
		t.Fatalf("shortcut right %.1f not flush with row right %.1f", gotRight, wantRight)
	}
}

func TestHugWrapWithFlexChildDoesNotInflate(t *testing.T) {
	t.Parallel()
	v := newHeadlessView(nil, 200, 100, 1, func(c *Ctx) {
		Wrap(c).Gap(8).Body(func() {
			Box(c).Size(Px(60), Px(24))
			Box(c).W(Flex(1)).MinW(Px(20)).H(Px(24))
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	w, h := v.MeasureFitContent(1728, 0)
	if math.Abs(float64(w-88)) > 1.0 || math.Abs(float64(h-24)) > 1.0 {
		t.Fatalf("hug Wrap inflated: got %.1fx%.1f, want 88x24", w, h)
	}
}

func TestHugBoxAndZStackWithFillLayerAndScopeLifting(t *testing.T) {
	t.Parallel()
	var zID, bgID, targetID, btnID NodeID
	v := newHeadlessView(nil, 1200, 800, 1, func(c *Ctx) {
		Col(c).Fill().Align(AlignStart, AlignStart).Body(func() {
			z := ZStack(c).Body(func() {
				bg := Box(c).Fill()
				bgID = bg.id
				Box(c).Size(Px(80), Px(28))
			})
			zID = z.id

			Box(c).Size(Px(32), Px(32)).Body(func() {
				Boundary(c, func(c *Ctx) {
					t1 := Box(c).Fill()
					targetID = t1.id
					b1 := Box(c).Fill()
					btnID = b1.id
					Box(c).Float().Size(Px(10), Px(10))
				})
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	if r := v.box(zID).Rect; r[2] != 80 || r[3] != 28 {
		t.Fatalf("hug ZStack inflated: got %v, want 80x28", r)
	}
	if r := v.box(bgID).Rect; r[2] != 80 || r[3] != 28 {
		t.Fatalf("ZStack Fill background did not stretch to resolved content: got %v, want 80x28", r)
	}
	if r := v.box(targetID).Rect; r[2] != 32 || r[3] != 32 {
		t.Fatalf("multi-fill Boundary target collapsed: got %v, want 32x32", r)
	}
	if r := v.box(btnID).Rect; r[2] != 32 || r[3] != 32 {
		t.Fatalf("multi-fill Boundary sibling collapsed: got %v, want 32x32", r)
	}
}

func TestHugCrossLinearAndGridAutoRowWithFillChild(t *testing.T) {
	t.Parallel()
	var rowID, divID, gridID, cellID NodeID
	v := newHeadlessView(nil, 1200, 800, 1, func(c *Ctx) {
		Col(c).Fill().Align(AlignStart, AlignStart).Body(func() {
			r := Row(c).W(Px(300)).Align(AlignStart, AlignStart).Body(func() {
				d := Box(c).W(Px(1)).H(Flex(1))
				divID = d.id
				Box(c).Size(Px(80), Px(24))
			})
			rowID = r.id

			g := Grid(c).W(Px(200)).GridCols(TrackFixed(100), TrackFixed(100)).Body(func() {
				fc := Box(c).W(Px(100)).H(Flex(1))
				cellID = fc.id
				Box(c).Size(Px(100), Px(30))
			})
			gridID = g.id
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	if r := v.box(rowID).Rect; r[2] != 300 || r[3] != 24 {
		t.Fatalf("hug-cross Row inflated: got %v, want 300x24", r)
	}
	if r := v.box(divID).Rect; r[2] != 1 || r[3] != 24 {
		t.Fatalf("hug-cross Row Fill divider did not stretch to 24: got %v", r)
	}
	if r := v.box(gridID).Rect; r[2] != 200 || r[3] != 30 {
		t.Fatalf("Grid auto row with H(Flex(1)) child inflated: got %v, want 200x30", r)
	}
	if r := v.box(cellID).Rect; r[2] != 100 || r[3] != 30 {
		t.Fatalf("Grid auto row Fill cell did not stretch to 30: got %v", r)
	}
}

func TestFixedColStretchAutoWidthRowWithFlexWrappingText(t *testing.T) {
	t.Parallel()
	var rowID, descID, ctrlID NodeID
	v := newHeadlessView(nil, 460, 400, 2, func(c *Ctx) {
		Col(c).W(Px(440)).Align(AlignStart, AlignStretch).Body(func() {
			r := Row(c).Align(AlignSpaceBetween, AlignCenter).Gap(16).PadXY(16, 12).Body(func() {
				Col(c).W(Flex(1)).MinW(Px(0)).Gap(2).Body(func() {
					d := Text(c, "From compact to loose: a body line's height over its text's size; headings, lists and code follows in proportion.",
						text.Style{Size: 12, LineHeight: 16.0 / 12.0}).W(Pct(1)).MinW(Px(0))
					descID = d.id
				})
				ctrl := Box(c).W(Px(124)).H(Px(32))
				ctrlID = ctrl.id
			})
			rowID = r.id
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	rowBox, descBox, ctrlBox := v.box(rowID), v.box(descID), v.box(ctrlID)
	if descBox.Rect[3] <= 16 {
		t.Fatalf("expected multi-line wrapped desc in auto-width Row under stretched Col, got rect=%v", descBox.Rect)
	}
	if rowBox.Rect[3] < descBox.Rect[3]+23.5 {
		t.Fatalf("row height %.1f crushed below wrapped desc %.1f", rowBox.Rect[3], descBox.Rect[3]+24)
	}
	if descBox.AbsX+descBox.Rect[2] > ctrlBox.AbsX-15.5 {
		t.Fatalf("desc right %.1f overlaps control left %.1f", descBox.AbsX+descBox.Rect[2], ctrlBox.AbsX)
	}
}
