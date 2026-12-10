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
	v := NewHeadlessView(nil, 460, 400, 2, func(c *Ctx) {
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
