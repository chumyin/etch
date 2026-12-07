package ui_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestViewTrimMemoryAfterLargeUnmount(t *testing.T) {
	t.Parallel()

	showLarge := ui.NewState(true)
	rowCount := ui.NewState(2000)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		if showLarge.Get(c) {
			nRows := rowCount.Get(c)
			rows := make([]int, nRows)
			for i := range rows {
				rows[i] = i
			}
			ui.Col(c).Size(ui.Px(480), ui.Px(320)).Scroll(ui.ScrollOpts{Axes: ui.ScrollVertical}).Body(func() {
				ui.For(c, rows, func(i int) int { return i }, func(c *ui.Ctx, i int) {
					ui.Row(c).Size(ui.Fill, ui.Px(28)).PadXY(8, 0).
						Bg(ui.Hex(0x1E293B)).OnClick(func(*ui.InputEvent) {}).Body(func() {
						ui.Text(c, fmt.Sprintf("item-%d", i), text.Style{Size: 13}).Fg(ui.Hex(0xE2E8F0))
					})
				})
			})
			return
		}
		ui.Col(c).Size(ui.Px(480), ui.Px(320)).PadAll(12).Body(func() {
			ui.Text(c, "compact-page", text.Style{Size: 16}).Fg(ui.Hex(0xFFFFFF))
		})
	}, uitest.TestViewOptions{Width: 480, Height: 320, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	highStats := tv.View.Dev().ArenaStats()
	if highStats.LiveNodes < 4000 {
		t.Fatalf("expected large initial mount (>= 4000 live nodes), got %d", highStats.LiveNodes)
	}

	// Pattern 1: For list shrink inside the same root container (2,000 -> 2 rows).
	rowCount.Set(2)
	tv.StepFrame(16 * time.Millisecond)
	preListTrim := tv.View.Dev().ArenaStats()
	if preListTrim.LiveNodes > 12 {
		t.Fatalf("expected <= 12 live nodes after list shrink, got %d", preListTrim.LiveNodes)
	}
	tv.Harness.Surface.MemoryWarning()
	postListTrim := tv.View.Dev().ArenaStats()
	if postListTrim.TotalBytes >= preListTrim.TotalBytes/5 {
		t.Fatalf("expected >80%% ArenaStats.TotalBytes reduction on list shrink after MemoryWarning, got pre=%d post=%d",
			preListTrim.TotalBytes, postListTrim.TotalBytes)
	}
	if postListTrim.LiveNodes != preListTrim.LiveNodes || postListTrim.LiveScopes != preListTrim.LiveScopes {
		t.Fatalf("expected live counts preserved across list trim: liveNodes %d->%d liveScopes %d->%d",
			preListTrim.LiveNodes, postListTrim.LiveNodes, preListTrim.LiveScopes, postListTrim.LiveScopes)
	}
	tv.Harness.Surface.ClearMemoryWarning()
	tv.StepFrame(16 * time.Millisecond)
	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity after list shrink trim: %v", err)
	}

	// Re-mount 2,000 rows, then test Pattern 2: distinct-key page switch to small-root.
	rowCount.Set(2000)
	tv.StepFrame(16 * time.Millisecond)
	showLarge.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	preSwitchTrim := tv.View.Dev().ArenaStats()
	if preSwitchTrim.LiveNodes > 10 {
		t.Fatalf("expected <= 10 live nodes after page switch, got %d", preSwitchTrim.LiveNodes)
	}

	tv.Harness.Surface.MemoryWarning()
	postSwitchTrim := tv.View.Dev().ArenaStats()
	if postSwitchTrim.TotalBytes >= preSwitchTrim.TotalBytes/2 {
		t.Fatalf("expected >50%% ArenaStats.TotalBytes reduction on distinct-key page switch after MemoryWarning, got pre=%d post=%d",
			preSwitchTrim.TotalBytes, postSwitchTrim.TotalBytes)
	}
	if postSwitchTrim.LiveNodes != preSwitchTrim.LiveNodes || postSwitchTrim.LiveScopes != preSwitchTrim.LiveScopes {
		t.Fatalf("expected live counts preserved across switch trim: liveNodes %d->%d liveScopes %d->%d",
			preSwitchTrim.LiveNodes, postSwitchTrim.LiveNodes, preSwitchTrim.LiveScopes, postSwitchTrim.LiveScopes)
	}

	tv.Harness.Surface.ClearMemoryWarning()
	tv.StepFrame(16 * time.Millisecond)
	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity after switch trim: %v", err)
	}

	showLarge.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	rebuiltStats := tv.View.Dev().ArenaStats()
	if rebuiltStats.LiveNodes != highStats.LiveNodes {
		t.Fatalf("expected re-mount live nodes %d, got %d", highStats.LiveNodes, rebuiltStats.LiveNodes)
	}
	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity after re-mount: %v", err)
	}
}
