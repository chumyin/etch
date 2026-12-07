package devtools

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type motionSpeedOption string

const (
	speedPause motionSpeedOption = "pause"
	speed01x   motionSpeedOption = "0.1x"
	speed025x  motionSpeedOption = "0.25x"
	speed1x    motionSpeedOption = "1x"
)

var motionSpeedChoices = []motionSpeedOption{
	speedPause,
	speed01x,
	speed025x,
	speed1x,
}

var envScaleChoices = []string{"1x", "2x", "3x"}

type overlayModeSpec struct {
	mode  string
	label string
	color ui.Color
	fill  ui.Color
}

var overlayModes = []overlayModeSpec{
	{mode: "off", label: "Off", color: ColTextMuted, fill: ColWell},
	{mode: "damage", label: "Damage", color: ColCoral, fill: ColCoralFill},
	{mode: "layout", label: "Layout", color: ColViolet, fill: ColVioletFill},
	{mode: "hits", label: "Hits", color: ColIce, fill: ColIceFill},
	{mode: "clips", label: "Clips", color: ColAmber, fill: ColAmberFill},
	{mode: "rebuilds", label: "Rebuilds", color: ColEmerald, fill: ColEmeraldFill},
	{mode: "all", label: "All", color: ColOrange, fill: ColAmberFill},
}

type ctrlNavMem struct {
	bodyY       float32
	auditY      float32
	lastJumpRev uint64
}

func renderControlsTab(c *ui.Ctx, st *Store) {
	ctrlScroll := ui.Use(c, func() *ui.ScrollState {
		return ui.NewScrollState()
	})
	navMem := ui.Use(c, func() *ctrlNavMem {
		return &ctrlNavMem{}
	})

	ui.Col(c).
		Fill().
		Bg(ColWell).
		Body(func() {
			ui.Responsive(c, func(c *ui.Ctx, w, _ float32) {
				_ = st.Rev.Get(c)
				var jumpFocus JumpFocus
				if st.JumpFocus != nil {
					jumpFocus = st.JumpFocus.Get(c)
				}
				showAudit := st.ShowAuditOverlay != nil && st.ShowAuditOverlay.Get(c)
				pinCount := st.PinnedFlexCount()
				if st.PinnedFlexRev != nil {
					_ = st.PinnedFlexRev.Get(c)
				}
				st.mu.RLock()
				env := st.Env
				mot := st.Motion
				overlayMode := st.OverlayMask
				auditIdle := st.AuditIdle
				auditLayout := st.AuditLayout
				warnings := st.Warnings
				inputs := st.Inputs.Events
				st.mu.RUnlock()

				wide := w >= 480
				auditSpot := jumpFocus.Tab == TabControls && jumpFocus.TargetKey == "controls-audit"
				if auditSpot && jumpFocus.Rev != navMem.lastJumpRev {
					navMem.lastJumpRev = jumpFocus.Rev
					if navMem.auditY > navMem.bodyY {
						ctrlScroll.ScrollTo(0, max(navMem.auditY-navMem.bodyY, 0))
					}
				}

				pane.ScrollArea(c, ctrlScroll, func(c *ui.Ctx) {
					ui.Col(c).
						W(ui.Fill).
						Bg(ColWell).
						Pad(ui.PadXY(10, 8)).
						Gap(7).
						OnLayout(func(b, _ geom.RectF) {
							navMem.bodyY = float32(b.Y)
						}).
						Body(func() {
							renderEnvSimSection(c, st, env, wide)
							renderMotionClockSection(c, st, mot, auditIdle, wide)
							renderOverlayMaskSection(c, st, overlayMode, showAudit, pinCount, wide)
							ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
								navMem.auditY = float32(b.Y)
							}).Body(func() {
								ui.Col(c).W(ui.Fill).Gap(7).Body(func() {
									if len(warnings.Warnings) > 0 {
										renderDevWarningsSection(c, st, warnings, auditSpot)
									}
									renderAuditIssuesSection(c, st, auditLayout, auditSpot)
								})
							})
							renderInputAttributionSection(c, st, inputs)
						})
				}, pane.ScrollAreaOpts{
					Axes:          ui.ScrollVertical,
					ScrollbarSize: 7,
					Label:         "DevTools controls",
					TestID:        "devtools-controls-scroll",
					RenderVBar:    devScrollVBar,
				}).Fill()
			})
		})
}

func renderEnvSimSection(c *ui.Ctx, st *Store, env EnvState, wide bool) {
	scaleStr := "1x"
	switch {
	case math.Abs(env.Scale-3) < 0.25:
		scaleStr = "3x"
	case math.Abs(env.Scale-2) < 0.25:
		scaleStr = "2x"
	}

	scaleState := ui.Use(c, func() *ui.State[string] {
		return ui.NewState(scaleStr)
	})
	if scaleState.Peek() != scaleStr {
		scaleState.Set(scaleStr)
	}

	DevCard(c, "ENVIRONMENT OVERRIDES", icon.Sliders, true, func() {
		DevButton(c, "Reset", BtnQuiet, DevButtonOpts{
			Icon:      icon.RotateCcw,
			HasIcon:   true,
			Compact:   true,
			TestID:    "devtools-env-reset",
			AriaLabel: "Reset environment overrides",
		}, func() {
			_ = st.SetEnv("reset")
		})
	}, func() {
		ui.Row(c).W(ui.Fill).H(ui.Px(26)).Gap(8).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Text(c, "Display Scale", StyleLabel()).Fg(ColTextStrong).NoWrap(true)
			DevSegmented(c, scaleState, envScaleChoices,
				func(s string) string { return s },
				nil,
				func(s string) string { return "devtools-env-scale-" + s },
				"devtools-env-scale",
				"Display scale override",
				false,
				func(s string) {
					_ = st.SetEnv("scale=" + strings.TrimSuffix(s, "x"))
				},
			)
		})

		HairlineH(c)

		renderSwitchCell := func(label string, on bool, accent ui.Color, testID, ariaLabel string, onToggle func()) ui.Handle {
			return DevSettingRow(c, label, "", func() {
				DevSwitch(c, on, accent, testID, ariaLabel, onToggle)
			}).H(ui.Px(26))
		}

		if wide {
			ui.Key(c, "wide", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(26)).Gap(14).Body(func() {
					renderSwitchCell("Dark Theme", env.Dark, ColIce, "devtools-env-dark", "Toggle dark theme override", func() {
						_ = st.SetEnv(fmt.Sprintf("dark=%t", !env.Dark))
					}).W(ui.Flex(1)).MinW(ui.Px(0))
					renderSwitchCell("RTL Layout", env.RightToLeft, ColEmerald, "devtools-env-rtl", "Toggle RTL layout override", func() {
						_ = st.SetEnv(fmt.Sprintf("rtl=%t", !env.RightToLeft))
					}).W(ui.Flex(1)).MinW(ui.Px(0))
				})
				HairlineH(c)
				ui.Row(c).W(ui.Fill).H(ui.Px(26)).Gap(14).Body(func() {
					renderSwitchCell("Hi-Contrast", env.HighContrast, ColAmber, "devtools-env-high-contrast", "Toggle high contrast override", func() {
						_ = st.SetEnv(fmt.Sprintf("high_contrast=%t", !env.HighContrast))
					}).W(ui.Flex(1)).MinW(ui.Px(0))
					renderSwitchCell("Reduce Motion", env.ReduceMotion, ColViolet, "devtools-env-reduce-motion", "Toggle reduce motion override", func() {
						_ = st.SetEnv(fmt.Sprintf("reduce_motion=%t", !env.ReduceMotion))
					}).W(ui.Flex(1)).MinW(ui.Px(0))
				})
			})
		} else {
			ui.Key(c, "narrow", func() {
				renderSwitchCell("Dark Theme", env.Dark, ColIce, "devtools-env-dark", "Toggle dark theme override", func() {
					_ = st.SetEnv(fmt.Sprintf("dark=%t", !env.Dark))
				})
				HairlineH(c)
				renderSwitchCell("RTL Layout", env.RightToLeft, ColEmerald, "devtools-env-rtl", "Toggle RTL layout override", func() {
					_ = st.SetEnv(fmt.Sprintf("rtl=%t", !env.RightToLeft))
				})
				HairlineH(c)
				renderSwitchCell("Hi-Contrast", env.HighContrast, ColAmber, "devtools-env-high-contrast", "Toggle high contrast override", func() {
					_ = st.SetEnv(fmt.Sprintf("high_contrast=%t", !env.HighContrast))
				})
				HairlineH(c)
				renderSwitchCell("Reduce Motion", env.ReduceMotion, ColViolet, "devtools-env-reduce-motion", "Toggle reduce motion override", func() {
					_ = st.SetEnv(fmt.Sprintf("reduce_motion=%t", !env.ReduceMotion))
				})
			})
		}
	})
}

func renderMotionClockSection(c *ui.Ctx, st *Store, mot engine.MotionClockState, auditIdle ctl.AuditIdleResult, wide bool) {
	curSpeed := speed1x
	switch {
	case mot.Paused:
		curSpeed = speedPause
	case mot.TimeScale > 0 && math.Abs(mot.TimeScale-0.1) < 0.03:
		curSpeed = speed01x
	case mot.TimeScale > 0 && math.Abs(mot.TimeScale-0.25) < 0.05:
		curSpeed = speed025x
	}

	speedState := ui.Use(c, func() *ui.State[motionSpeedOption] {
		return ui.NewState(curSpeed)
	})
	if speedState.Peek() != curSpeed {
		speedState.Set(curSpeed)
	}

	statusTxt := fmt.Sprintf("%.2fx · %d active", maxFloat(mot.TimeScale, 1), auditIdle.ActiveMotions)
	statusCol := ColTextMuted
	if mot.Paused {
		statusTxt = fmt.Sprintf("PAUSED · %d active", auditIdle.ActiveMotions)
		statusCol = ColAmber
	}

	DevCard(c, "MOTION CLOCK", icon.Play, true, func() {
		ui.Text(c, statusTxt, StyleMonoSmall()).Fg(statusCol).NoWrap(true)
	}, func() {
		renderSpeedSeg := func() {
			DevSegmented(c, speedState, motionSpeedChoices,
				func(opt motionSpeedOption) string {
					if opt == speedPause {
						return "Pause"
					}
					return string(opt)
				},
				func(opt motionSpeedOption) (icon.Def, bool) {
					if opt == speedPause {
						return icon.Pause, true
					}
					return icon.Def{}, false
				},
				func(opt motionSpeedOption) string {
					if opt == speedPause {
						return "devtools-motion-Pause"
					}
					return "devtools-motion-" + string(opt)
				},
				"devtools-motion-speed",
				"Motion timescale",
				true,
				func(m motionSpeedOption) {
					if m == speedPause {
						if !mot.Paused {
							_ = st.ToggleMotionPause()
						}
						return
					}
					if mot.Paused {
						_ = st.ToggleMotionPause()
					}
					switch m {
					case speed01x:
						_ = st.SetMotionScale(0.1)
					case speed025x:
						_ = st.SetMotionScale(0.25)
					case speed1x:
						_ = st.SetMotionScale(1.0)
					}
				},
			)
		}
		renderMotActs := func() {
			DevButton(c, "+1f", BtnSecondary, DevButtonOpts{
				Icon:      icon.StepForward,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-motion-step",
				AriaLabel: "Step motion clock 1 frame",
			}, func() {
				_ = st.StepMotion()
			})

			DevButton(c, "Idle Check", BtnQuiet, DevButtonOpts{
				Icon:      icon.Refresh,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-motion-audit",
				AriaLabel: "Run idle audit",
			}, func() {
				_ = st.RefreshAudits()
			})

			DevButton(c, "L1 Runtime", BtnQuiet, DevButtonOpts{
				Icon:      icon.Cpu,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-motion-open-l1",
				AriaLabel: "Open L1 Runtime tab",
			}, func() {
				st.JumpToL1()
			})
		}

		if wide {
			ui.Key(c, "wide", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(24)).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
					renderSpeedSeg()
					ToolbarGroup(c, renderMotActs).Shrink(0)
				})
			})
		} else {
			ui.Key(c, "narrow", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(24)).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(renderSpeedSeg)
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(renderMotActs)
			})
		}

		// Compact idle / blocker status line(s).
		if auditIdle.Idle && len(auditIdle.Blockers) == 0 {
			ui.Key(c, "idle-ok", func() {
				ui.Row(c).W(ui.Fill).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					icon.Icon(c, icon.Check, icon.IconOpts{Size: 12, Color: ColEmerald}).Shrink(0)
					ui.Text(c, "Surface idle (0 tracks, 0 pending scopes)", StyleMonoSmall()).
						Fg(ColEmerald).
						NoWrap(true).
						Truncate(ui.TruncateEnd).
						Shrink(1).
						MinW(ui.Px(0))
				})
			})
		} else if len(auditIdle.Blockers) == 0 {
			ui.Key(c, "idle-tick", func() {
				ui.Text(c, fmt.Sprintf("Ticking: %d motion(s), %d pending scope(s)", auditIdle.ActiveMotions, auditIdle.PendingScopes), StyleMonoSmall()).
					W(ui.Fill).
					Fg(ColAmber).
					NoWrap(true).
					Truncate(ui.TruncateEnd).
					Shrink(1).
					MinW(ui.Px(0))
			})
		} else {
			ui.Key(c, "blockers", func() {
				limit := min(len(auditIdle.Blockers), 3)
				for i := 0; i < limit; i++ {
					b := auditIdle.Blockers[i]
					nid, hasNode := parseBlockerNodeID(b.ID)
					ui.Key(c, i, func() {
						row := ui.Row(c).
							W(ui.Fill).
							H(ui.Px(24)).
							Pad(ui.PadTRBL(0, 8, 0, 8)).
							Gap(6).
							Radius(CtrlRadius).
							Bg(ColWell).
							Border(ui.Border{Width: 1, Color: ColHairline}).
							Align(ui.AlignSpaceBetween, ui.AlignCenter)
						if hasNode {
							row = row.HoverBg(ColHover).PressBg(ColActive).LookTransition().Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
								st.JumpToElement(nid)
							})
						}
						row.Body(func() {
							ui.Row(c).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
								ui.Text(c, b.Kind, StyleMonoSmall()).Fg(ColAmber).NoWrap(true)
								idCol := ColText
								if hasNode {
									idCol = ColIce
								}
								ui.Text(c, b.ID, StyleMonoSmall()).Fg(idCol).NoWrap(true)
								if b.Detail != "" {
									ui.Key(c, "det", func() {
										ui.Text(c, b.Detail, StyleMonoSmall()).
											Fg(ColTextMuted).
											NoWrap(true).
											Truncate(ui.TruncateEnd).
											Shrink(1).
											MinW(ui.Px(0))
									})
								}
							})
							if hasNode {
								ui.Key(c, "go", func() {
									icon.Icon(c, icon.ArrowRight, icon.IconOpts{Size: 12, Color: ColIce}).Shrink(0)
								})
							}
						})
					})
				}
			})
		}
	})
}

func renderOverlayMaskSection(c *ui.Ctx, st *Store, activeMode string, showAudit bool, pinCount int, wide bool) {
	if activeMode == "" {
		activeMode = "off"
	}

	DevCard(c, "GPU OVERLAYS & PINS", icon.Eye, true, func() {
		DevBadge(c, strings.ToUpper(activeMode), ColIce, ColIceFill, ColIce.WithAlpha(0.45))
	}, func() {
		renderModeBtn := func(i int, sp overlayModeSpec) ui.Handle {
			isSel := strings.EqualFold(activeMode, sp.mode)
			var h ui.Handle
			ui.Key(c, i, func() {
				h = DevButton(c, sp.label, BtnToggle, DevButtonOpts{
					Compact:   true,
					Active:    isSel,
					Accent:    sp.color,
					Fill:      sp.fill,
					TestID:    "devtools-overlay-" + sp.mode,
					AriaLabel: "Overlay mode " + sp.label,
				}, func() {
					_ = st.SetOverlayMask(sp.mode)
				})
			})
			return h
		}

		if wide {
			ui.Key(c, "wide", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					for i, sp := range overlayModes {
						renderModeBtn(i, sp).W(ui.Flex(1)).MinW(ui.Px(0))
					}
				})
			})
		} else {
			ui.Key(c, "narrow", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					for i := 0; i < 4; i++ {
						renderModeBtn(i, overlayModes[i]).W(ui.Flex(1)).MinW(ui.Px(0))
					}
				})
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					for i := 4; i < len(overlayModes); i++ {
						renderModeBtn(i, overlayModes[i]).W(ui.Flex(1)).MinW(ui.Px(0))
					}
				})
			})
		}

		HairlineH(c)

		DevSettingRow(c, "Audit Outlines", "", func() {
			if pinCount > 0 {
				ui.Key(c, "clear-flex-pins", func() {
					DevButton(c, fmt.Sprintf("Clear Flex (%d)", pinCount), BtnDanger, DevButtonOpts{
						Icon:      icon.Pin,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-clear-flex-pins",
						AriaLabel: "Clear pinned flex overlays",
					}, func() {
						st.ClearPinnedFlex()
					})
				})
			}
			DevSwitch(c, showAudit, ColEmerald, "devtools-overlay-audit-outlines", "Audit Outlines", func() {
				st.SetShowAuditOverlay(!showAudit)
			})
		}).H(ui.Px(26))
	})
}

func renderDevWarningsSection(c *ui.Ctx, st *Store, res ctl.DevWarningsResult, spotlight bool) {
	DevSpotlightCard(c, fmt.Sprintf("L2 WARNINGS (%d)", len(res.Warnings)), icon.AlertTriangle, true, spotlight, nil, func() {
		ui.Col(c).W(ui.Fill).Gap(4).TestID("devtools-controls-warnings").Body(func() {
			limit := min(len(res.Warnings), 6)
			for i := 0; i < limit; i++ {
				w := res.Warnings[i]
				nid := w.NodeID
				sid := w.ScopeID
				ui.Key(c, i, func() {
					row := ui.Row(c).
						W(ui.Fill).
						H(ui.Px(22)).
						Pad(ui.PadTRBL(0, 8, 0, 8)).
						Gap(6).
						Radius(CtrlRadius).
						Bg(ColWell).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						TestID(fmt.Sprintf("devtools-warning-row-%d", i))
					if nid != 0 || sid != 0 {
						row = row.HoverBg(ColHover).PressBg(ColActive).LookTransition().Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
							if nid != 0 {
								st.JumpToElement(nid)
							} else if sid != 0 {
								st.JumpToScope(sid)
							}
						})
					}
					row.Body(func() {
						ui.Row(c).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
							ui.Text(c, w.Code, StyleMonoSmall()).Fg(ColAmber).NoWrap(true)
							if nid != 0 {
								ui.Key(c, "nid", func() {
									ui.Text(c, fmt.Sprintf("#%d", nid), StyleMonoSmall()).Fg(ColIce).NoWrap(true)
								})
							} else if sid != 0 {
								ui.Key(c, "sid", func() {
									ui.Text(c, fmt.Sprintf("S%d", sid), StyleMonoSmall()).Fg(ColIce).NoWrap(true)
								})
							}
							detail := w.Message
							if w.Callsite != "" {
								detail = w.Callsite + " — " + detail
							}
							if detail != "" {
								ui.Key(c, "det", func() {
									ui.Text(c, detail, StyleMonoSmall()).
										Fg(ColTextMuted).
										NoWrap(true).
										Truncate(ui.TruncateEnd).
										Shrink(1).
										MinW(ui.Px(0))
								})
							}
						})
						if nid != 0 || sid != 0 {
							ui.Key(c, "go", func() {
								icon.Icon(c, icon.ArrowRight, icon.IconOpts{Size: 12, Color: ColIce}).Shrink(0)
							})
						}
					})
				})
			}
			if len(res.Warnings) > limit {
				ui.Key(c, "warn-more", func() {
					ui.Text(c, fmt.Sprintf("+%d more warning(s) via `etch ctl warnings`", len(res.Warnings)-limit), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
				})
			}
		})
	})
}

func renderAuditIssuesSection(c *ui.Ctx, st *Store, audit ctl.AuditLayoutResult, spotlight bool) {
	DevSpotlightCard(c, fmt.Sprintf("LAYOUT ISSUES (%d)", len(audit.Issues)), icon.AlertTriangle, true, spotlight, func() {
		DevButton(c, "Audit", BtnSecondary, DevButtonOpts{
			Icon:      icon.Search,
			HasIcon:   true,
			Compact:   true,
			TestID:    "devtools-controls-audit",
			AriaLabel: "Run layout audit",
		}, func() {
			_ = st.RefreshAudits()
		})
	}, func() {
		if len(audit.Issues) == 0 {
			ui.Key(c, "iss-ok", func() {
				ui.Row(c).W(ui.Fill).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					icon.Icon(c, icon.Check, icon.IconOpts{Size: 12, Color: ColEmerald}).Shrink(0)
					ui.Text(c, "0 layout issues detected across tree", StyleMonoSmall()).
						Fg(ColEmerald).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
				})
			})
			return
		}
		ui.Key(c, "iss-list", func() {
			limit := min(len(audit.Issues), 4)
			for i := 0; i < limit; i++ {
				iss := audit.Issues[i]
				nid := iss.NodeID
				ui.Key(c, i, func() {
					row := ui.Row(c).
						W(ui.Fill).
						H(ui.Px(22)).
						Pad(ui.PadTRBL(0, 8, 0, 8)).
						Gap(6).
						Radius(CtrlRadius).
						Bg(ColWell).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						Align(ui.AlignSpaceBetween, ui.AlignCenter)
					if nid != 0 {
						row = row.HoverBg(ColHover).PressBg(ColActive).LookTransition().Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
							st.JumpToElement(nid)
						})
					}
					row.Body(func() {
						ui.Row(c).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
							ui.Text(c, iss.Kind, StyleMonoSmall()).Fg(ColCoral).NoWrap(true)
							if nid != 0 {
								ui.Key(c, "nid", func() {
									ui.Text(c, fmt.Sprintf("#%d", nid), StyleMonoSmall()).Fg(ColIce).NoWrap(true)
								})
							}
							if iss.Detail != "" {
								ui.Key(c, "det", func() {
									ui.Text(c, iss.Detail, StyleMonoSmall()).
										Fg(ColTextMuted).
										NoWrap(true).
										Truncate(ui.TruncateEnd).
										Shrink(1).
										MinW(ui.Px(0))
								})
							}
						})
						if nid != 0 {
							ui.Key(c, "go", func() {
								icon.Icon(c, icon.ArrowRight, icon.IconOpts{Size: 12, Color: ColIce}).Shrink(0)
							})
						}
					})
				})
			}
			if len(audit.Issues) > limit {
				ui.Key(c, "iss-more", func() {
					ui.Text(c, fmt.Sprintf("+%d more issue(s) visible in Elements tree", len(audit.Issues)-limit), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
				})
			}
		})
	})
}

func renderInputAttributionSection(c *ui.Ctx, st *Store, events []ctl.InputEventRecord) {
	DevCard(c, fmt.Sprintf("RECENT INPUT DISPATCH (%d)", len(events)), icon.Target, true, func() {
		DevButton(c, "Refresh", BtnQuiet, DevButtonOpts{
			Icon:      icon.Refresh,
			HasIcon:   true,
			Compact:   true,
			TestID:    "devtools-inputs-refresh",
			AriaLabel: "Refresh input attribution",
		}, func() {
			_ = st.RefreshControls()
		})
	}, func() {
		if len(events) == 0 {
			ui.Key(c, "empty", func() {
				ui.Text(c, "No recent pointer or keyboard events.", StyleMonoSmall()).
					W(ui.Fill).Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
			})
			return
		}
		ui.Key(c, "list", func() {
			limit := min(len(events), 4)
			for i := 0; i < limit; i++ {
				ev := events[i]
				targetID := ev.TargetNodeID
				outCol := ColEmerald
				if strings.Contains(strings.ToLower(ev.Outcome), "block") || strings.Contains(strings.ToLower(ev.Outcome), "miss") || ev.BlockedBy != "" {
					outCol = ColCoral
				}

				detail := fmt.Sprintf("(%.0f,%.0f)", ev.X, ev.Y)
				if ev.Key != "" {
					detail = "key:" + ev.Key
				}
				targetTxt := "—"
				if targetID != 0 {
					targetTxt = fmt.Sprintf("#%d", targetID)
					if ev.TargetTestID != "" {
						targetTxt += " " + ev.TargetTestID
					}
				}

				ui.Key(c, i, func() {
					row := ui.Row(c).
						W(ui.Fill).
						H(ui.Px(22)).
						Pad(ui.PadTRBL(0, 8, 0, 8)).
						Gap(6).
						Radius(CtrlRadius).
						Bg(ColWell).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						Align(ui.AlignSpaceBetween, ui.AlignCenter)
					if targetID != 0 {
						row = row.HoverBg(ColHover).PressBg(ColActive).LookTransition().Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
							st.HoverNode(targetID)
							st.JumpToElement(targetID)
						})
					}
					row.Body(func() {
						ui.Row(c).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
							ui.Text(c, fmt.Sprintf("#%d", ev.Seq), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
							ui.Text(c, ev.Kind, StyleMonoSmall()).Fg(ColIce).NoWrap(true)
							ui.Text(c, ev.Outcome, StyleMonoSmall()).Fg(outCol).NoWrap(true)
							ui.Text(c, detail, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
						})
						ui.Text(c, targetTxt, StyleMonoSmall()).
							Fg(ColIce).
							NoWrap(true).
							Truncate(ui.TruncateEnd).
							Shrink(0)
					})
				})
			}
		})
	})
}

func renderVaultTab(c *ui.Ctx, st *Store) {
	_ = st.Rev.Get(c)
	st.mu.RLock()
	keys := st.VaultKeys
	tokens := st.Tokens
	st.mu.RUnlock()

	confirmClear := ui.UseState(c, false)
	confirming := confirmClear.Get(c)

	vaultScroll := ui.Use(c, func() *ui.ScrollState {
		return ui.NewScrollState()
	})

	pane.ScrollArea(c, vaultScroll, func(c *ui.Ctx) {
		ui.Col(c).
			W(ui.Fill).
			Bg(ColWell).
			Pad(ui.PadXY(10, 10)).
			Gap(10).
			Body(func() {
				DevCard(c, fmt.Sprintf("SESSION STATE VAULT (%d)", len(keys)), icon.Database, true, func() {
					ToolbarGroup(c, func() {
						DevButton(c, "Refresh", BtnQuiet, DevButtonOpts{
							Icon:      icon.Refresh,
							HasIcon:   true,
							Compact:   true,
							TestID:    "devtools-vault-refresh",
							AriaLabel: "Refresh StateVault",
						}, func() {
							_ = st.RefreshVault()
						})
						if confirming {
							ui.Key(c, "confirm", func() {
								DevButton(c, "Confirm", BtnDanger, DevButtonOpts{
									Compact:   true,
									TestID:    "devtools-vault-clear-confirm",
									AriaLabel: "Confirm clear StateVault",
								}, func() {
									confirmClear.Set(false)
									_ = st.ClearVault()
								})
								DevButton(c, "Cancel", BtnSecondary, DevButtonOpts{
									Compact:   true,
									TestID:    "devtools-vault-clear-cancel",
									AriaLabel: "Cancel clear StateVault",
								}, func() {
									confirmClear.Set(false)
								})
							})
						} else {
							ui.Key(c, "clear", func() {
								DevButton(c, "Clear", BtnDanger, DevButtonOpts{
									Icon:      icon.Trash,
									HasIcon:   true,
									Compact:   true,
									TestID:    "devtools-vault-clear",
									AriaLabel: "Clear StateVault",
								}, func() {
									confirmClear.Set(true)
								})
							})
						}
					})
				}, func() {
					if len(keys) == 0 {
						ui.Key(c, "empty", func() {
							ui.Text(c, "No persisted StateVault entries active.", StyleMonoSmall()).
								W(ui.Fill).Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
						})
						return
					}
					ui.Key(c, "pills", func() {
						ui.Wrap(c).W(ui.Fill).Gap(6).Body(func() {
							for i, k := range keys {
								ns := "vault"
								rest := k
								if dot := strings.IndexByte(k, '.'); dot > 0 {
									ns = k[:dot]
									rest = k[dot+1:]
								}
								ui.Key(c, i, func() {
									ui.Row(c).
										H(ui.Px(24)).
										Pad(ui.PadTRBL(0, 7, 0, 5)).
										Gap(6).
										Radius(CtrlRadius).
										Bg(ColWell).
										Border(ui.Border{Width: 1, Color: ColHairline}).
										Align(ui.AlignStart, ui.AlignCenter).
										Body(func() {
											Chip(c, ns, ColIce, ColIceSoft)
											ui.Text(c, rest, StyleMonoSmall()).Fg(ColText).NoWrap(true)
										})
								})
							}
						})
					})
				})

				if len(tokens.Colors) > 0 || len(tokens.Floats) > 0 {
					ui.Key(c, "vt-tok-card", func() {
						DevCard(c, fmt.Sprintf("REGISTERED TOKENS (%d)", len(tokens.Colors)+len(tokens.Floats)), icon.Sliders, true, nil, func() {
							ui.Wrap(c).W(ui.Fill).Gap(6).Body(func() {
								ui.Key(c, "c", func() {
									for i, cname := range tokens.Colors {
										ui.Key(c, i, func() {
											Chip(c, "◆ "+cname, ColIce, ColIceSoft)
										})
									}
								})
								ui.Key(c, "f", func() {
									for i, fname := range tokens.Floats {
										ui.Key(c, i, func() {
											Chip(c, fname, ColViolet, ColVioletFill)
										})
									}
								})
							})
						})
					})
				}
			})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "Session state vault",
		TestID:        "devtools-vault-scroll",
		RenderVBar:    devScrollVBar,
	}).Fill()
}

func parseBlockerNodeID(id string) (uint64, bool) {
	if !strings.HasPrefix(id, "node:") {
		return 0, false
	}
	raw := strings.TrimPrefix(id, "node:")
	if slash := strings.IndexByte(raw, '/'); slash >= 0 {
		raw = raw[:slash]
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || v == 0 {
		return 0, false
	}
	return v, true
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
