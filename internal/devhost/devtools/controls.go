package devtools

import (
	"fmt"
	"math"
	"strconv"
	"strings"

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

func renderControlsTab(c *ui.Ctx, st *Store) {
	_ = st.Rev.Get(c)
	st.mu.RLock()
	env := st.Env
	mot := st.Motion
	overlayMode := st.OverlayMask
	auditIdle := st.AuditIdle
	auditLayout := st.AuditLayout
	inputs := st.Inputs.Events
	st.mu.RUnlock()
	showAudit := st.ShowAuditOverlay != nil && st.ShowAuditOverlay.Get(c)
	pinCount := st.PinnedFlexCount()
	_ = st.PinnedFlexRev != nil && func() bool { _ = st.PinnedFlexRev.Get(c); return true }()

	ctrlScroll := ui.Use(c.KeyStr("ctrl-scroll"), func() *ui.ScrollState {
		return ui.NewScrollState()
	})

	pane.ScrollArea(c.KeyStr("ctrl-scroll-area"), ctrlScroll, func(c *ui.Ctx) {
		ui.Col(c.KeyStr("ctrl-body")).
			W(ui.Fill).
			Bg(ColPlate).
			Body(func() {
				renderEnvSimSection(c, st, env)
				HairlineH(c.KeyStr("sep-1"))
				renderMotionClockSection(c, st, mot, auditIdle)
				HairlineH(c.KeyStr("sep-2"))
				renderOverlayMaskSection(c, st, overlayMode, showAudit, pinCount)
				HairlineH(c.KeyStr("sep-3"))
				renderAuditIssuesSection(c, st, auditLayout)
				HairlineH(c.KeyStr("sep-4"))
				renderInputAttributionSection(c, st, inputs)
			})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "DevTools controls",
		TestID:        "devtools-controls-scroll",
		RenderVBar:    devScrollVBar,
	}).Fill()
}

func renderEnvSimSection(c *ui.Ctx, st *Store, env EnvState) {
	scaleStr := "1x"
	switch {
	case math.Abs(env.Scale-3) < 0.25:
		scaleStr = "3x"
	case math.Abs(env.Scale-2) < 0.25:
		scaleStr = "2x"
	}

	ui.Col(c.KeyStr("env-sec")).W(ui.Fill).Body(func() {
		SectionHeader(c.KeyStr("env-hdr"), "ENVIRONMENT", func() {
			devPillButton(c.KeyStr("env-reset"), "Reset", ColTextMuted, ColWell, false, "devtools-env-reset", func() {
				_ = st.SetEnv("reset")
			})
		})

		ui.Wrap(c.KeyStr("env-wrap")).
			W(ui.Fill).
			Pad(ui.PadTRBL(6, 8, 6, 8)).
			Gap(5).
			Align(ui.AlignStart, ui.AlignCenter).
			Body(func() {
				themeLbl := "Light"
				themeFg, themeBg := ColAmber, ColAmberFill
				if env.Dark {
					themeLbl = "Dark"
					themeFg, themeBg = ColIce, ColIceFill
				}
				devPillButton(c.KeyStr("env-dark"), themeLbl, themeFg, themeBg, env.Dark, "devtools-env-dark", func() {
					_ = st.SetEnv(fmt.Sprintf("dark=%t", !env.Dark))
				})

				togglePill(c.KeyStr("env-rtl"), "RTL", env.RightToLeft, "devtools-env-rtl", func() {
					_ = st.SetEnv(fmt.Sprintf("rtl=%t", !env.RightToLeft))
				})
				togglePill(c.KeyStr("env-hc"), "Hi-Contrast", env.HighContrast, "devtools-env-high-contrast", func() {
					_ = st.SetEnv(fmt.Sprintf("high_contrast=%t", !env.HighContrast))
				})
				togglePill(c.KeyStr("env-rm"), "ReduceMotion", env.ReduceMotion, "devtools-env-reduce-motion", func() {
					_ = st.SetEnv(fmt.Sprintf("reduce_motion=%t", !env.ReduceMotion))
				})

				ui.Row(c.KeyStr("scale-grp")).
					Gap(2).
					Align(ui.AlignStart, ui.AlignCenter).
					Access(ui.Access{
						Role:   input.RoleGroup,
						Label:  "Display scale override",
						TestID: "devtools-env-scale",
					}).
					Body(func() {
						for _, s := range envScaleChoices {
							sc := s
							active := sc == scaleStr
							fg, bg := ColTextMuted, ColWell
							if active {
								fg, bg = ColIce, ColIceFill
							}
							devPillButton(c.KeyStr("sc-"+sc), sc, fg, bg, active, "devtools-env-scale-"+sc, func() {
								_ = st.SetEnv("scale=" + strings.TrimSuffix(sc, "x"))
							})
						}
					})
			})
	})
}

func renderMotionClockSection(c *ui.Ctx, st *Store, mot engine.MotionClockState, auditIdle ctl.AuditIdleResult) {
	curSpeed := speed1x
	switch {
	case mot.Paused:
		curSpeed = speedPause
	case mot.TimeScale > 0 && math.Abs(mot.TimeScale-0.1) < 0.03:
		curSpeed = speed01x
	case mot.TimeScale > 0 && math.Abs(mot.TimeScale-0.25) < 0.05:
		curSpeed = speed025x
	}

	ui.Col(c.KeyStr("motion-sec")).W(ui.Fill).Body(func() {
		statusTxt := fmt.Sprintf("%.2fx · %d active", maxFloat(mot.TimeScale, 1), auditIdle.ActiveMotions)
		if mot.Paused {
			statusTxt = fmt.Sprintf("PAUSED · %d active", auditIdle.ActiveMotions)
		}
		SectionHeader(c.KeyStr("mot-hdr"), "MOTION CLOCK", func() {
			ui.Text(c, statusTxt, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
		})

		ui.Col(c.KeyStr("mot-body")).
			W(ui.Fill).
			Pad(ui.PadTRBL(6, 8, 6, 8)).
			Gap(5).
			Body(func() {
				ui.Wrap(c.KeyStr("mot-ctrls")).
					W(ui.Fill).
					Gap(5).
					Align(ui.AlignStart, ui.AlignCenter).
					Body(func() {
						ui.Row(c.KeyStr("mot-spd")).
							Gap(2).
							Align(ui.AlignStart, ui.AlignCenter).
							Access(ui.Access{
								Role:   input.RoleGroup,
								Label:  "Motion timescale",
								TestID: "devtools-motion-speed",
							}).
							Body(func() {
								for _, opt := range motionSpeedChoices {
									m := opt
									lbl := string(m)
									if m == speedPause {
										lbl = "Pause"
									}
									active := m == curSpeed
									fg, bg := ColTextMuted, ColWell
									if active {
										fg, bg = ColIce, ColIceFill
									}
									devPillButton(c.KeyStr("spd-"+lbl), lbl, fg, bg, active, "devtools-motion-"+lbl, func() {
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
									})
								}
							})

						devPillButton(c.KeyStr("mot-step"), "+1f", ColIce, ColIceFill, false, "devtools-motion-step", func() {
							_ = st.StepMotion()
						})

						devPillButton(c.KeyStr("mot-audit"), "Idle?", ColTextMuted, ColWell, false, "devtools-motion-audit", func() {
							_ = st.RefreshAudits()
						})
					})

				// Compact idle / blocker status line(s).
				if auditIdle.Idle && len(auditIdle.Blockers) == 0 {
					ui.Text(c, "✓ Surface idle (0 tracks, 0 pending scopes)", StyleMonoSmall()).
						Fg(ColEmerald).
						NoWrap(true).
						Truncate(ui.TruncateEnd)
				} else if len(auditIdle.Blockers) == 0 {
					ui.Text(c, fmt.Sprintf("Ticking: %d motion(s), %d pending scope(s)", auditIdle.ActiveMotions, auditIdle.PendingScopes), StyleMonoSmall()).
						Fg(ColAmber).
						NoWrap(true).
						Truncate(ui.TruncateEnd)
				} else {
					limit := min(len(auditIdle.Blockers), 2)
					for i := 0; i < limit; i++ {
						b := auditIdle.Blockers[i]
						nid, hasNode := parseBlockerNodeID(b.ID)
						row := ui.Row(c.KeyInt(i)).
							W(ui.Fill).
							H(ui.Px(20)).
							Pad(ui.PadTRBL(0, 6, 0, 6)).
							Gap(5).
							Radius(3).
							Bg(ColWell).
							Align(ui.AlignSpaceBetween, ui.AlignCenter)
						if hasNode {
							row = row.Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
								st.SelectNode(nid)
								st.ActiveTab.Set(TabElements)
							})
						}
						row.Body(func() {
							ui.Row(c.KeyStr("bl")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
								ui.Text(c, b.Kind, StyleMonoSmall()).Fg(ColAmber).NoWrap(true)
								idCol := ColText
								if hasNode {
									idCol = ColIce
								}
								ui.Text(c, b.ID, StyleMonoSmall()).Fg(idCol).NoWrap(true)
								if b.Detail != "" {
									ui.Text(c, b.Detail, StyleMonoSmall()).
										Fg(ColTextMuted).
										NoWrap(true).
										Truncate(ui.TruncateEnd).
										Shrink(1).
										MinW(ui.Px(0))
								}
							})
							if hasNode {
								ui.Text(c, "→", StyleMonoSmall()).Fg(ColIce).NoWrap(true).Shrink(0)
							}
						})
					}
				}
			})
	})
}

func renderOverlayMaskSection(c *ui.Ctx, st *Store, activeMode string, showAudit bool, pinCount int) {
	if activeMode == "" {
		activeMode = "off"
	}

	ui.Col(c.KeyStr("overlay-sec")).W(ui.Fill).Body(func() {
		SectionHeader(c.KeyStr("ov-hdr"), "OVERLAY MASK & INSPECTOR", func() {
			ui.Text(c, activeMode, StyleMonoSmall()).Fg(ColIce).NoWrap(true)
		})

		ui.Wrap(c.KeyStr("ov-wrap")).
			W(ui.Fill).
			Pad(ui.PadTRBL(6, 8, 6, 8)).
			Gap(5).
			Body(func() {
				for i, spec := range overlayModes {
					sp := spec
					isSel := strings.EqualFold(activeMode, sp.mode)
					fg := ColTextMuted
					bg := ColWell
					if isSel {
						fg = sp.color
						bg = sp.fill
					}
					devPillButton(c.KeyInt(i), sp.label, fg, bg, isSel, "devtools-overlay-"+sp.mode, func() {
						_ = st.SetOverlayMask(sp.mode)
					})
				}
				togglePill(c.KeyStr("audit-outlines"), "Audit Outlines", showAudit, "devtools-overlay-audit-outlines", func() {
					st.SetShowAuditOverlay(!showAudit)
				})
				if pinCount > 0 {
					devPillButton(c.KeyStr("clear-flex-pins"), fmt.Sprintf("Clear Flex (%d)", pinCount), ColHalo, ColHaloSurface, true, "devtools-clear-flex-pins", func() {
						st.ClearPinnedFlex()
					})
				}
			})
	})
}

func renderAuditIssuesSection(c *ui.Ctx, st *Store, audit ctl.AuditLayoutResult) {
	ui.Col(c.KeyStr("issues-sec")).W(ui.Fill).Body(func() {
		SectionHeader(c.KeyStr("iss-hdr"), fmt.Sprintf("LAYOUT ISSUES (%d)", len(audit.Issues)), func() {
			devPillButton(c.KeyStr("iss-ref"), "Audit", ColTextMuted, ColWell, false, "devtools-controls-audit", func() {
				_ = st.RefreshAudits()
			})
		})

		ui.Col(c.KeyStr("iss-list")).
			W(ui.Fill).
			Pad(ui.PadTRBL(5, 8, 5, 8)).
			Gap(3).
			Body(func() {
				if len(audit.Issues) == 0 {
					ui.Text(c, "✓ 0 layout issues", StyleMonoSmall()).Fg(ColEmerald).NoWrap(true)
					return
				}
				limit := min(len(audit.Issues), 3)
				for i := 0; i < limit; i++ {
					iss := audit.Issues[i]
					nid := iss.NodeID
					row := ui.Row(c.KeyInt(i)).
						W(ui.Fill).
						H(ui.Px(20)).
						Pad(ui.PadTRBL(0, 6, 0, 6)).
						Gap(5).
						Radius(3).
						Bg(ColWell).
						Align(ui.AlignSpaceBetween, ui.AlignCenter)
					if nid != 0 {
						row = row.Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
							st.ActiveLens.Set(LensL2)
							st.SelectNode(nid)
							st.ActiveTab.Set(TabElements)
						})
					}
					row.Body(func() {
						ui.Row(c.KeyStr("il")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
							ui.Text(c, iss.Kind, StyleMonoSmall()).Fg(ColCoral).NoWrap(true)
							if nid != 0 {
								ui.Text(c, fmt.Sprintf("#%d", nid), StyleMonoSmall()).Fg(ColIce).NoWrap(true)
							}
							if iss.Detail != "" {
								ui.Text(c, iss.Detail, StyleMonoSmall()).
									Fg(ColTextMuted).
									NoWrap(true).
									Truncate(ui.TruncateEnd).
									Shrink(1).
									MinW(ui.Px(0))
							}
						})
						if nid != 0 {
							ui.Text(c, "→", StyleMonoSmall()).Fg(ColIce).NoWrap(true).Shrink(0)
						}
					})
				}
				if len(audit.Issues) > limit {
					ui.Text(c, fmt.Sprintf("+%d more issue(s)", len(audit.Issues)-limit), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
				}
			})
	})
}

func renderInputAttributionSection(c *ui.Ctx, st *Store, events []ctl.InputEventRecord) {
	ui.Col(c.KeyStr("input-sec")).W(ui.Fill).Body(func() {
		SectionHeader(c.KeyStr("in-hdr"), fmt.Sprintf("INPUT (%d)", len(events)), func() {
			devPillButton(c.KeyStr("in-ref"), "Refresh", ColTextMuted, ColWell, false, "devtools-inputs-refresh", func() {
				_ = st.RefreshControls()
			})
		})

		ui.Col(c.KeyStr("in-list")).
			W(ui.Fill).
			Pad(ui.PadTRBL(5, 8, 5, 8)).
			Gap(3).
			Body(func() {
				if len(events) == 0 {
					ui.Text(c, "No recent pointer or keyboard events", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
					return
				}
				limit := min(len(events), 3)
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

					row := ui.Row(c.KeyInt(i)).
						W(ui.Fill).
						H(ui.Px(22)).
						Pad(ui.PadTRBL(0, 6, 0, 6)).
						Gap(5).
						Radius(3).
						Bg(ColWell).
						Align(ui.AlignSpaceBetween, ui.AlignCenter)
					if targetID != 0 {
						row = row.Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
							st.HoverNode(targetID)
							st.SelectNode(targetID)
						})
					}
					row.Body(func() {
						ui.Row(c.KeyStr("ev-l")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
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

	confirmClear := ui.Use(c.KeyStr("vault-confirm"), func() *ui.State[bool] {
		return ui.NewState(false)
	})
	confirming := confirmClear.Get(c)

	vaultScroll := ui.Use(c.KeyStr("vault-scroll"), func() *ui.ScrollState {
		return ui.NewScrollState()
	})

	pane.ScrollArea(c.KeyStr("vault-scroll-area"), vaultScroll, func(c *ui.Ctx) {
		ui.Col(c.KeyStr("vault-body")).
			W(ui.Fill).
			Bg(ColPlate).
			Body(func() {
				SectionHeader(c.KeyStr("vt-hdr"), fmt.Sprintf("SESSION STATE VAULT (%d)", len(keys)), func() {
					ui.Row(c.KeyStr("vt-acts")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
						devPillButton(c.KeyStr("vt-ref"), "Refresh", ColTextMuted, ColWell, false, "devtools-vault-refresh", func() {
							_ = st.RefreshVault()
						})
						if confirming {
							devPillButton(c.KeyStr("vt-confirm-yes"), "Confirm", ColCoral, ColCoralFill, true, "devtools-vault-clear-confirm", func() {
								confirmClear.Set(false)
								_ = st.ClearVault()
							})
							devPillButton(c.KeyStr("vt-confirm-no"), "Cancel", ColTextMuted, ColWell, false, "devtools-vault-clear-cancel", func() {
								confirmClear.Set(false)
							})
						} else {
							devPillButton(c.KeyStr("vt-clear"), "Clear", ColCoral, ColWell, false, "devtools-vault-clear", func() {
								confirmClear.Set(true)
							})
						}
					})
				})

				ui.Box(c.KeyStr("vt-content")).W(ui.Fill).Pad(ui.PadTRBL(6, 8, 8, 8)).Body(func() {
					if len(keys) == 0 {
						ui.Text(c, "No persisted StateVault entries active", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
						return
					}
					ui.Wrap(c.KeyStr("vt-pills")).W(ui.Fill).Gap(5).Body(func() {
						for i, k := range keys {
							ns := "vault"
							rest := k
							if dot := strings.IndexByte(k, '.'); dot > 0 {
								ns = k[:dot]
								rest = k[dot+1:]
							}
							ui.Row(c.KeyInt(i)).
								H(ui.Px(22)).
								Pad(ui.PadTRBL(0, 6, 0, 5)).
								Gap(5).
								Radius(4).
								Bg(ColWell).
								Border(ui.Border{Width: 1, Color: ColHairline}).
								Align(ui.AlignStart, ui.AlignCenter).
								Body(func() {
									Chip(c.KeyStr("ns"), ns, ColIce, ColIceSoft)
									ui.Text(c, rest, StyleMonoSmall()).Fg(ColText).NoWrap(true)
								})
						}
					})
				})

				if len(tokens.Colors) > 0 || len(tokens.Floats) > 0 {
					HairlineH(c.KeyStr("vt-tok-sep"))
					SectionHeader(c.KeyStr("vt-tok-hdr"), fmt.Sprintf("REGISTERED TOKENS (%d)", len(tokens.Colors)+len(tokens.Floats)), nil)
					ui.Wrap(c.KeyStr("vt-toks")).W(ui.Fill).Pad(ui.PadTRBL(6, 8, 8, 8)).Gap(5).Body(func() {
						for i, cname := range tokens.Colors {
							Chip(c.KeyInt(100+i), "◆ "+cname, ColIce, ColIceSoft)
						}
						for i, fname := range tokens.Floats {
							Chip(c.KeyInt(500+i), fname, ColViolet, ColVioletFill)
						}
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

func togglePill(c *ui.Ctx, label string, on bool, testID string, onClick func()) {
	fg, bg := ColTextMuted, ColWell
	prefix := "○ "
	if on {
		fg, bg = ColEmerald, ColEmeraldFill
		prefix = "● "
	}
	devPillButton(c, prefix+label, fg, bg, on, testID, onClick)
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
