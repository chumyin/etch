package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
)

func TestBulkUnmountBatchHitRemoval(t *testing.T) {
	t.Parallel()
	showList := NewState(true)
	keepClicks := 0
	goneClicks := 0

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Fill, Fill).Bg(Hex(0xFFFFFF)).Body(func() {
			Row(c).Size(Px(160), Px(36)).Bg(Hex(0x2563EB)).
				OnClick(func(*InputEvent) { keepClicks++ }).
				Body(func() { Text(c, "Keep", text.Style{Size: 13}).Fg(Hex(0xFFFFFF)) })
			if showList.Get(c) {
				Key(c, "list", func() {
					Col(c).Size(Fill, Fill).Body(func() {
						for i := range 240 {
							Key(c, i, func() {
								Row(c).Size(Px(200), Px(24)).Bg(Hex(0xF1F5F9)).
									HoverBg(Hex(0xE2E8F0)).
									OnClick(func(*InputEvent) { goneClicks++ }).
									Body(func() { Text(c, fmt.Sprintf("Item %d", i), text.Style{Size: 12}).Fg(Hex(0x0F172A)) })
							})
						}
					})
				})
			}
		})
	}, TestViewOptions{Width: 400, Height: 600, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	hitsBefore := tv.View.surf.Hit().Len()
	if hitsBefore < 200 {
		t.Fatalf("expected >=200 hit regions before unmount, got %d", hitsBefore)
	}

	// Unmount all 240 hit-bearing rows at once.
	showList.Set(false)
	tv.StepFrame(8 * time.Millisecond)

	hitsAfter := tv.View.surf.Hit().Len()
	if hitsAfter != 1 {
		t.Fatalf("expected only keepBtn (1 hit region) after bulk unmount, got %d", hitsAfter)
	}

	// Verify kept button still receives clicks cleanly and unmounted area receives none.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 18, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 18})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 80, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 80})
	tv.StepFrame(8 * time.Millisecond)
	if keepClicks != 1 || goneClicks != 0 {
		t.Fatalf("unexpected clicks after unmount: keep=%d gone=%d", keepClicks, goneClicks)
	}
}
