package devtools

import (
	"fmt"
	"strings"

	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/ui"
)

func renderTasksSubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.Use[ui.ScrollState](c)
	tasks := snap.tasks

	var jumpFocus JumpFocus
	if st.JumpFocus != nil {
		jumpFocus = st.JumpFocus.Get(c)
	}
	spotlight := jumpFocus.Tab == TabPerf && jumpFocus.SubView == "tasks"

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			DevSpotlightCard(c, "UI.TASK GOROUTINE X-RAY", icon.Cpu, true, spotlight, func() {
				ToolbarGroup(c, func() {
					if tasks.LeakSuspects > 0 {
						DevBadge(c, fmt.Sprintf("%d LEAK?", tasks.LeakSuspects), ColCoral, ColCoralFill, ColCoral.WithAlpha(0.55))
					} else if tasks.ActiveCount > 0 {
						DevBadge(c, fmt.Sprintf("%d ACTIVE", tasks.ActiveCount), ColEmerald, ColEmeraldFill, ColEmerald.WithAlpha(0.50))
					} else {
						DevBadge(c, "IDLE", ColTextMuted, ColWell, ColHairline)
					}
					DevButton(c, "Sync", BtnQuiet, DevButtonOpts{
						Icon:      icon.Refresh,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-tasks-refresh",
						AriaLabel: "Refresh ui.Task telemetry",
					}, func() {
						st.RefreshTasks()
					})
					if len(tasks.History) > 0 {
						DevButton(c, "Clear", BtnSecondary, DevButtonOpts{
							Icon:      icon.RotateCcw,
							HasIcon:   true,
							Compact:   true,
							TestID:    "devtools-tasks-clear",
							AriaLabel: "Clear ui.Task history",
						}, func() {
							st.ClearTaskHistory()
						})
					}
				})
			}, func() {
				ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
					DevMetricCell(c, "ACTIVE", fmt.Sprintf("%d", tasks.ActiveCount), ColIce)
					DevMetricCell(c, "CANCELING", fmt.Sprintf("%d", tasks.CancelingCount), ColAmber)
					leakCol := ColEmerald
					if tasks.LeakSuspects > 0 {
						leakCol = ColCoral
					}
					DevMetricCell(c, "LEAKS", fmt.Sprintf("%d", tasks.LeakSuspects), leakCol)
				})
				ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
					DevMetricCell(c, "STARTED", fmt.Sprintf("%d", tasks.TotalStarted), ColTextStrong)
					DevMetricCell(c, "DONE", fmt.Sprintf("%d", tasks.TotalCompleted), ColEmerald)
					DevMetricCell(c, "CANCELED", fmt.Sprintf("%d", tasks.TotalCanceled), ColAmber)
					DevMetricCell(c, "RESTARTS", fmt.Sprintf("%d", tasks.TotalRestarts), ColViolet)
				})
			})

			DevCard(c, fmt.Sprintf("ACTIVE GOROUTINES (%d)", len(tasks.Active)), icon.Activity, true, nil, func() {
				if len(tasks.Active) == 0 {
					ui.Text(c, "No active ui.Task goroutines", StyleMuted()).Fg(ColTextDim)
					return
				}
				for i, ti := range tasks.Active {
					task := ti
					ui.Key(c, i, func() {
						if i > 0 {
							HairlineH(c)
						}
						renderTaskInfoRow(c, st, task, true)
					})
				}
			})

			DevCard(c, fmt.Sprintf("RECENT HISTORY (%d)", len(tasks.History)), icon.Layers, true, nil, func() {
				if len(tasks.History) == 0 {
					ui.Text(c, "No completed or canceled ui.Task runs recorded yet", StyleMuted()).Fg(ColTextDim)
					return
				}
				for i, ti := range tasks.History {
					if i >= 32 {
						ui.Text(c, fmt.Sprintf("… +%d more runs", len(tasks.History)-32), StyleMonoSmall()).Fg(ColTextDim)
						break
					}
					task := ti
					ui.Key(c, i, func() {
						if i > 0 {
							HairlineH(c)
						}
						renderTaskInfoRow(c, st, task, false)
					})
				}
			})
		})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "Task Inspector",
		TestID:        "perf-tasks-scroll",
		RenderVBar:    devScrollVBar,
	}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
}

func renderTaskInfoRow(c *ui.Ctx, st *Store, ti ctl.TaskInfo, active bool) {
	statusLabel := strings.ToUpper(nonEmptyOr(ti.Status, "running"))
	statusFG, statusBG := ColEmerald, ColEmeraldFill
	if ti.LeakSuspect {
		statusLabel = "LEAK?"
		statusFG, statusBG = ColCoral, ColCoralFill
	} else if ti.Status == "canceling" || ti.Status == "canceled" {
		statusFG, statusBG = ColAmber, ColAmberFill
	} else if !active && (ti.Status == "done" || ti.Status == "completed") {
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

	ui.Row(c).W(ui.Fill).PadXY(0, 4).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
		ui.Col(c).W(ui.Flex(1)).Gap(2).Shrink(1).Body(func() {
			ui.Row(c).Gap(5).Cross(ui.AlignCenter).Body(func() {
				Chip(c, statusLabel, statusFG, statusBG)
				if ti.CancelReason != "" {
					Chip(c, ti.CancelReason, ColTextMuted, ColWell)
				}
				if ti.Restarts > 0 {
					Chip(c, fmt.Sprintf("×%d", ti.Restarts), ColViolet, ColVioletFill)
				}
				ui.Text(c, keyLine, StyleMonoSmall()).Fg(ColTextStrong).Truncate(ui.TruncateEnd)
			})
			ownerMeta := timeText
			if ti.Callsite != "" {
				ownerMeta += " · " + ti.Callsite
			}
			if ti.TestID != "" {
				ownerMeta += " · #" + ti.TestID
			} else if ti.Label != "" {
				ownerMeta += fmt.Sprintf(" · %q", ti.Label)
			}
			ui.Text(c, ownerMeta, StyleMonoSmall()).Fg(ColTextDim).Truncate(ui.TruncateEnd)
		})

		if ti.NodeID != 0 || ti.ScopeID != 0 {
			nid := ti.NodeID
			sid := ti.ScopeID
			targetLbl := fmt.Sprintf("S%d →", sid)
			if nid != 0 {
				targetLbl = fmt.Sprintf("#%d →", nid)
			}
			DevButton(c, targetLbl, BtnToggle, DevButtonOpts{
				Compact:   true,
				Active:    true,
				Accent:    ColIce,
				Fill:      ColIceFill,
				TestID:    fmt.Sprintf("devtools-task-jump-%d", ti.ID),
				AriaLabel: "Jump to task owner",
			}, func() {
				if nid != 0 {
					st.JumpToElement(nid)
				} else {
					st.JumpToScope(sid)
				}
			})
		}
	})
}
