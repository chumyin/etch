package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func renderPerfTasksSubView(c *ui.Ctx, st *Store) {
	if c == nil || st == nil {
		return
	}
	st.mu.RLock()
	tasks := st.Tasks
	st.mu.RUnlock()

	var jumpFocus JumpFocus
	if st.JumpFocus != nil {
		jumpFocus = st.JumpFocus.Get(c)
	}
	spotlight := jumpFocus.Tab == TabPerf && jumpFocus.SubView == "tasks"

	ui.Col(c.KeyStr("tasks-root")).W(ui.Fill).Pad(ui.PadXY(8, 8)).Gap(8).Body(func() {
		DevSpotlightCard(c.KeyStr("tasks-summary"), "UI.TASK GOROUTINE X-RAY", icon.Cpu, true, spotlight, func() {
			ToolbarGroup(c.KeyStr("acts"), func() {
				if tasks.LeakSuspects > 0 {
					DevBadge(c.KeyStr("leak"), fmt.Sprintf("%d LEAK?", tasks.LeakSuspects), ColCoral, ColCoralFill, ColCoral.WithAlpha(0.55))
				} else if tasks.ActiveCount > 0 {
					DevBadge(c.KeyStr("live"), fmt.Sprintf("%d ACTIVE", tasks.ActiveCount), ColEmerald, ColEmeraldFill, ColEmerald.WithAlpha(0.50))
				} else {
					DevBadge(c.KeyStr("idle"), "IDLE", ColTextMuted, ColWell, ColHairline)
				}
				DevButton(c.KeyStr("sync"), "Sync", BtnQuiet, DevButtonOpts{
					Icon:      icon.Refresh,
					HasIcon:   true,
					Compact:   true,
					TestID:    "devtools-tasks-refresh",
					AriaLabel: "Refresh ui.Task telemetry",
				}, func() {
					_ = st.RefreshTasks()
				})
				if len(tasks.History) > 0 {
					DevButton(c.KeyStr("clear"), "Clear", BtnSecondary, DevButtonOpts{
						Icon:      icon.RotateCcw,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-tasks-clear",
						AriaLabel: "Clear ui.Task history",
					}, func() {
						_ = st.ClearTaskHistory()
					})
				}
			})
		}, func() {
			ui.Row(c.KeyStr("r1")).W(ui.Fill).H(ui.Px(18)).Gap(6).Body(func() {
				renderFixedKVCell(c.KeyStr("act"), "Active", fmt.Sprintf("%d", tasks.ActiveCount), ColIce)
				renderFixedKVCell(c.KeyStr("can"), "Canceling", fmt.Sprintf("%d", tasks.CancelingCount), ColAmber)
				leakCol := ColEmerald
				if tasks.LeakSuspects > 0 {
					leakCol = ColCoral
				}
				renderFixedKVCell(c.KeyStr("lk"), "Leaks", fmt.Sprintf("%d", tasks.LeakSuspects), leakCol)
			})
			ui.Row(c.KeyStr("r2")).W(ui.Fill).H(ui.Px(18)).Gap(6).Body(func() {
				renderFixedKVCell(c.KeyStr("st"), "Started", fmt.Sprintf("%d", tasks.TotalStarted), ColText)
				renderFixedKVCell(c.KeyStr("dn"), "Done", fmt.Sprintf("%d", tasks.TotalCompleted), ColEmerald)
				renderFixedKVCell(c.KeyStr("cn"), "Canceled", fmt.Sprintf("%d", tasks.TotalCanceled), ColAmber)
				renderFixedKVCell(c.KeyStr("rs"), "Restarts", fmt.Sprintf("%d", tasks.TotalRestarts), ColViolet)
			})
		})

		DevCard(c.KeyStr("tasks-active"), fmt.Sprintf("ACTIVE GOROUTINES (%d)", len(tasks.Active)), icon.Activity, true, nil, func() {
			if len(tasks.Active) == 0 {
				ui.Text(c, "No active ui.Task goroutines", StyleMuted()).Fg(ColTextDim)
				return
			}
			for i, ti := range tasks.Active {
				if i > 0 {
					HairlineH(c.KeyInt(20000 + i))
				}
				renderTaskInfoRow(c.KeyInt(i), st, ti, true)
			}
		})

		DevCard(c.KeyStr("tasks-history"), fmt.Sprintf("RECENT HISTORY (%d)", len(tasks.History)), icon.Layers, true, nil, func() {
			if len(tasks.History) == 0 {
				ui.Text(c, "No completed or canceled ui.Task runs recorded yet", StyleMuted()).Fg(ColTextDim)
				return
			}
			for i, ti := range tasks.History {
				if i > 0 {
					HairlineH(c.KeyInt(30000 + i))
				}
				renderTaskInfoRow(c.KeyInt(1000+i), st, ti, false)
			}
		})
	})
}

func renderTaskInfoRow(c *ui.Ctx, st *Store, ti ctl.TaskInfo, active bool) {
	statusLabel := strings.ToUpper(ti.Status)
	statusFG, statusBG := ColEmerald, ColEmeraldFill
	if ti.LeakSuspect {
		statusLabel = "LEAK?"
		statusFG, statusBG = ColCoral, ColCoralFill
	} else if ti.Status == "canceling" {
		statusFG, statusBG = ColAmber, ColAmberFill
	} else if ti.Status == "canceled" {
		statusFG, statusBG = ColAmber, ColAmberFill
	} else if !active && ti.Status == "done" {
		statusFG, statusBG = ColTextMuted, ColWell
	}

	var timeText string
	if active {
		if ti.DrainMS > 0 {
			timeText = fmt.Sprintf("age %.0fms · drain %.0fms", ti.AgeMS, ti.DrainMS)
		} else {
			timeText = fmt.Sprintf("age %.1fms", ti.AgeMS)
		}
	} else {
		timeText = fmt.Sprintf("dur %.1fms", ti.DurationMS)
		if ti.DrainMS > 0 {
			timeText += fmt.Sprintf(" · drain %.1fms", ti.DrainMS)
		}
	}

	keyLine := fmt.Sprintf("T%d %q", ti.ID, ti.Key)
	if ti.KeyType != "" {
		keyLine += fmt.Sprintf(" (%s)", ti.KeyType)
	}

	ui.Row(c).W(ui.Fill).PadXY(0, 3).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
		ui.Col(c.KeyStr("l")).Gap(2).Shrink(1).MinW(ui.Px(0)).Body(func() {
			ui.Row(c.KeyStr("top")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				Chip(c.KeyStr("st"), statusLabel, statusFG, statusBG).Shrink(0)
				if ti.CancelReason != "" {
					Chip(c.KeyStr("rsn"), ti.CancelReason, ColTextMuted, ColWell).Shrink(0)
				}
				if ti.Restarts > 0 {
					Chip(c.KeyStr("rst"), fmt.Sprintf("×%d", ti.Restarts), ColViolet, ColVioletFill).Shrink(0)
				}
				ui.Text(c, keyLine, StyleMonoSmall()).Fg(ColTextStrong).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
			})
			ownerMeta := timeText
			if ti.TestID != "" {
				ownerMeta += " · #" + ti.TestID
			} else if ti.Label != "" {
				ownerMeta += fmt.Sprintf(" · %q", ti.Label)
			}
			ui.Text(c, ownerMeta, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd)
		})

		if ti.NodeID != 0 || ti.ScopeID != 0 {
			nid := ti.NodeID
			sid := ti.ScopeID
			targetLbl := fmt.Sprintf("→ S%d", sid)
			if nid != 0 {
				targetLbl = fmt.Sprintf("→ #%d", nid)
			}
			devPillButton(c.KeyStr("jump"), targetLbl, ColIce, ColIceSoft, false, fmt.Sprintf("devtools-task-jump-%d", ti.ID), func() {
				if nid != 0 {
					st.JumpToElement(nid)
				} else {
					st.JumpToScope(sid)
				}
			}).Shrink(0)
		}
	})
}
