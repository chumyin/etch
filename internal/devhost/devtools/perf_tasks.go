package devtools

import (
	"fmt"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func init() {
	renderTasksSubViewFn = renderTasksSubView
}

func renderTasksSubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.UseScrollState(c)
	tr := snap.tasks

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
				DevMetricCell(c, "ACTIVE TASKS", fmt.Sprintf("%d", tr.ActiveCount), ColIce)
				DevMetricCell(c, "STARTED", fmt.Sprintf("%d", tr.TotalStarted), ColEmerald)
				DevMetricCell(c, "RESTARTS", fmt.Sprintf("%d", tr.TotalRestarts), ColAmber)
				DevMetricCell(c, "LEAK SUSPECTS", fmt.Sprintf("%d", tr.LeakSuspects), ColCoral)
			})

			renderTaskListCard(c, st, fmt.Sprintf("RUNNING SCOPE TASKS (%d)", len(tr.Active)), tr.Active, true)
			renderTaskListCard(c, st, fmt.Sprintf("TASK HISTORY (%d)", len(tr.History)), tr.History, false)
		})
	}).Fill()
}

func renderTaskListCard(c *ui.Ctx, st *Store, title string, items []ctl.TaskInfo, running bool) {
	DevCard(c, title, icon.Zap, true, nil, func() {
		if len(items) == 0 {
			lbl := "No completed tasks recorded"
			if running {
				lbl = "No active ui.Task goroutines"
			}
			ui.Text(c, lbl, StyleMuted()).Fg(ColTextDim)
			return
		}
		for i, t := range items {
			tk := t
			if i >= 24 {
				ui.Text(c, fmt.Sprintf("… +%d more tasks", len(items)-24), StyleMonoSmall()).Fg(ColTextDim)
				break
			}
			ui.Key(c, tk.ID+uint64(i)*100, func() {
				col := ColEmerald
				if tk.LeakSuspect || tk.Status == "canceled" {
					col = ColCoral
				} else if tk.Status == "completed" {
					col = ColTextMuted
				}
				dur := tk.DurationMS
				if running && tk.AgeMS > 0 {
					dur = tk.AgeMS
				}
				ui.Row(c).
					W(ui.Fill).
					H(ui.Px(22)).
					PadXY(6, 0).
					Gap(6).
					Radius(4).
					Bg(ColWell).
					Cross(ui.AlignCenter).
					Cursor(input.CursorPointer).
					OnClick(func(*ui.InputEvent) {
						if tk.NodeID != 0 {
							st.HighlightNode(tk.NodeID)
							st.JumpTo(TabElements, "", fmt.Sprintf("Node #%d", tk.NodeID), "Tasks")
						}
					}).
					Body(func() {
						Chip(c, nonEmptyOr(tk.Status, "running"), col, ColChrome)
						ui.Text(c, nonEmptyOr(tk.Key, fmt.Sprintf("task#%d", tk.ID)), StyleMonoSmall()).Fg(ColTextStrong).Ellipsis()
						ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
						ui.Text(c, fmt.Sprintf("S%d · %.1fms · r=%d", tk.ScopeID, dur, tk.Restarts), StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
						if tk.Callsite != "" {
							ui.Text(c, tk.Callsite, StyleMonoSmall()).Fg(ColViolet).NoWrap()
						}
					})
			})
		}
	})
}
