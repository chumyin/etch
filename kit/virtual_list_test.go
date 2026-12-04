package kit_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestVirtualList1MRecyclingAndVersionRefresh(t *testing.T) {
	const count = 1_000_000
	const itemH = float32(40)
	var scroll ui.ScrollState
	ver := ui.NewState(uint64(1))
	renders := make(map[int]int)
	totalRenders := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		v := ver.Get(c)
		ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0xFFFFFF)).Body(func() {
			kit.VirtualList(c, kit.VirtualListOpts{
				Count:          count,
				ItemHeight:     itemH,
				ViewportHeight: 240,
				Overscan:       2,
				Version:        v,
				Scroll:         &scroll,
				Render: func(c *ui.Ctx, index int) {
					renders[index]++
					totalRenders++
					ui.Row(c).Size(ui.Fill, ui.Fill).PadXY(10, 0).Bg(ui.Hex(0xF1F5F9)).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							ui.Text(c, fmt.Sprintf("v%d row %d", v, index), text.Style{Size: 13}).
								Fg(ui.Hex(0x0F172A)).NoWrap(true)
						})
				},
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// poolSize = ceil(240/40) + 2*2 + 2 = 12 slots (out of 1,000,000 items).
	if totalRenders != 12 {
		t.Fatalf("initial totalRenders = %d, want 12", totalRenders)
	}
	if ch := tv.Harness.Surface.Scene().Slab().LiveChunks(); ch >= 60 {
		t.Fatalf("expected tiny bounded chunk count (<60) for 1M list, got %d", ch)
	}

	// Scroll down past overscan so row 0 recycles to row 12: ONLY changed slots rebuild (<= 3 slots).
	rendersBefore := totalRenders
	for range 3 {
		tv.SendEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 200, Y: 120, DY: 44,
			Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: 16 * time.Millisecond,
		})
		tv.StepFrame(16 * time.Millisecond)
	}
	deltaRenders := totalRenders - rendersBefore
	if deltaRenders == 0 || deltaRenders > 4 {
		t.Fatalf("expected incremental slot recycling (1..4 rebuilds), got %d", deltaRenders)
	}

	// Bumping Version refreshes all active slots cleanly in one frame.
	rendersBeforeVer := totalRenders
	ver.Set(2)
	tv.StepFrame(16 * time.Millisecond)
	if got := totalRenders - rendersBeforeVer; got != 12 {
		t.Fatalf("version bump rebuilt %d slots, want 12", got)
	}

	// Programmatic ScrollTo updates recycled slots cleanly in one frame.
	rendersBeforeJump := totalRenders
	scroll.ScrollTo(0, 5000)
	tv.StepFrame(32 * time.Millisecond)
	if got := totalRenders - rendersBeforeJump; got != 12 {
		t.Fatalf("programmatic ScrollTo rebuilt %d slots, want 12", got)
	}
	if renders[125] == 0 {
		t.Fatalf("expected row 125 (y=5000) to render after programmatic ScrollTo")
	}
}

func TestVirtualListSmallCountAndPixelParity(t *testing.T) {
	const count = 3
	const itemH = float32(36)

	var vScroll ui.ScrollState
	tvVirt, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0xFFFFFF)).Body(func() {
			kit.VirtualList(c, kit.VirtualListOpts{
				Count:          count,
				ItemHeight:     itemH,
				ViewportHeight: 200,
				Overscan:       1,
				Scroll:         &vScroll,
				Render: func(c *ui.Ctx, index int) {
					ui.Row(c).Size(ui.Fill, ui.Fill).PadXY(12, 0).Bg(ui.Hex(0xE2E8F0)).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							ui.Text(c, fmt.Sprintf("Item %d", index), text.Style{Size: 13}).
								Fg(ui.Hex(0x0F172A)).NoWrap(true)
						})
				},
			})
		})
	}, uitest.TestViewOptions{Width: 360, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView virt: %v", err)
	}
	defer tvVirt.Close()
	tvVirt.StepFrame(0)

	var rScroll ui.ScrollState
	tvRef, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0xFFFFFF)).Body(func() {
			ui.Col(c).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(&rScroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Body(func() {
					for index := range count {
						ui.Row(c.KeyInt(index)).Size(ui.Fill, ui.Px(itemH)).PadXY(12, 0).Bg(ui.Hex(0xE2E8F0)).
							Align(ui.AlignStart, ui.AlignCenter).
							Body(func() {
								ui.Text(c, fmt.Sprintf("Item %d", index), text.Style{Size: 13}).
									Fg(ui.Hex(0x0F172A)).NoWrap(true)
							})
					}
				})
		})
	}, uitest.TestViewOptions{Width: 360, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView ref: %v", err)
	}
	defer tvRef.Close()
	tvRef.StepFrame(0)

	_, _, got := tvVirt.Readback()
	_, _, want := tvRef.Readback()
	if !bytes.Equal(got, want) {
		t.Fatalf("VirtualList pixel mismatch vs plain non-virtualized list")
	}
}

func TestTwoPositionalVirtualListsInSameScope(t *testing.T) {
	var leftScroll, rightScroll ui.ScrollState
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Fill, ui.Fill).Body(func() {
			kit.VirtualList(c, kit.VirtualListOpts{
				Count:          100,
				ItemHeight:     30,
				ViewportHeight: 180,
				Scroll:         &leftScroll,
				Render: func(c *ui.Ctx, index int) {
					ui.Text(c, fmt.Sprintf("Left %d", index), text.Style{Size: 12}).Fg(ui.Hex(0x0F172A))
				},
			})
			kit.VirtualList(c, kit.VirtualListOpts{
				Count:          200,
				ItemHeight:     30,
				ViewportHeight: 180,
				Scroll:         &rightScroll,
				Render: func(c *ui.Ctx, index int) {
					ui.Text(c, fmt.Sprintf("Right %d", index), text.Style{Size: 12}).Fg(ui.Hex(0x0F172A))
				},
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 180, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	leftScroll.ScrollTo(0, 600)
	tv.StepFrame(16 * time.Millisecond)
	_, ly := leftScroll.Offset()
	_, ry := rightScroll.Offset()
	if ly < 500 || ry != 0 {
		t.Fatalf("expected independent positional VirtualList scroll states: leftY=%v rightY=%v", ly, ry)
	}
}
