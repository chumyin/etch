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
	st.mu.RLock()
	env := st.Env
	mot := st.Motion
	overlayMode := st.OverlayMask
	auditIdle := st.AuditIdle
	inputs := st.Inputs.Events
	st.mu.RUnlock()

	ctrlScroll := ui.Use(c.KeyStr("ctrl-scroll"), func() *ui.ScrollState {
		return ui.NewScrollState()
	})

	pane.ScrollArea(c.KeyStr("ctrl-scroll-area"), ctrlScroll, func(c *ui.Ctx) {
		ui.Col(c.KeyStr("ctrl-body")).
			W(ui.Fill).
			Pad(ui.PadAll(10)).
			Gap(10).
			Body(func() {
				renderEnvSimCard(c, st, env)
				renderMotionTimeLabCard(c, st, mot, auditIdle)
				renderOverlayModesCard(c, st, overlayMode)
				renderInputAttributionCard(c, st, inputs)
			})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "DevTools controls",
		TestID:        "devtools-controls-scroll",
		RenderVBar:    devScrollVBar,
	}).Fill()
}

func renderEnvSimCard(c *ui.Ctx, st *Store, env EnvState) {
	scaleStr := "1x"
	switch {
	case math.Abs(env.Scale-3) < 0.25:
		scaleStr = "3x"
	case math.Abs(env.Scale-2) < 0.25:
		scaleStr = "2x"
	}
	scaleState := ui.Use(c.KeyStr("env-scale-state"), func() *ui.State[string] {
		return ui.NewState(scaleStr)
	})
	if scaleState.Peek() != scaleStr {
		scaleState.Set(scaleStr)
	}

	ui.Col(c.KeyStr("env-card")).
		W(ui.Fill).
		Radius(6).
		Bg(ColChrome).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Body(func() {
			SectionHeader(c.KeyStr("env-hdr"), "ENVIRONMENT SIMULATION", func() {
				devPillButton(c.KeyStr("env-reset"), "Reset", ColTextMuted, ColWell, false, "devtools-env-reset", func() {
					_ = st.SetEnv("reset")
				})
			})
			HairlineH(c.KeyStr("env-sep"))

			ui.Wrap(c.KeyStr("env-wrap")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(8).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					themeLbl := "☀ Light"
					themeFg, themeBg := ColAmber, ColAmberFill
					if env.Dark {
						themeLbl = "☾ Dark"
						themeFg, themeBg = ColIce, ColIceFill
					}
					devPillButton(c.KeyStr("env-dark"), themeLbl, themeFg, themeBg, env.Dark, "devtools-env-dark", func() {
						_ = st.SetEnv(fmt.Sprintf("dark=%t", !env.Dark))
					})

					ui.Row(c.KeyStr("scale-grp")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
						ui.Text(c, "Scale", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
						renderSegmented(c.KeyStr("env-scale"), scaleState, envScaleChoices, func(s string) string { return s }, nil, "devtools-env-scale", "Display scale override", func(s string) {
							_ = st.SetEnv("scale=" + strings.TrimSuffix(s, "x"))
						})
					})

					togglePill(c.KeyStr("env-rtl"), "RTL", env.RightToLeft, "devtools-env-rtl", func() {
						_ = st.SetEnv(fmt.Sprintf("rtl=%t", !env.RightToLeft))
					})
					togglePill(c.KeyStr("env-rm"), "ReduceMotion", env.ReduceMotion, "devtools-env-reduce-motion", func() {
						_ = st.SetEnv(fmt.Sprintf("reduce_motion=%t", !env.ReduceMotion))
					})
					togglePill(c.KeyStr("env-hc"), "HighContrast", env.HighContrast, "devtools-env-high-contrast", func() {
						_ = st.SetEnv(fmt.Sprintf("high_contrast=%t", !env.HighContrast))
					})
				})
		})
}

func renderMotionTimeLabCard(c *ui.Ctx, st *Store, mot engine.MotionClockState, auditIdle ctl.AuditIdleResult) {
	curSpeed := speed1x
	switch {
	case mot.Paused:
		curSpeed = speedPause
	case mot.TimeScale > 0 && math.Abs(mot.TimeScale-0.1) < 0.03:
		curSpeed = speed01x
	case mot.TimeScale > 0 && math.Abs(mot.TimeScale-0.25) < 0.05:
		curSpeed = speed025x
	}
	speedState := ui.Use(c.KeyStr("mot-speed-state"), func() *ui.State[motionSpeedOption] {
		return ui.NewState(curSpeed)
	})
	if speedState.Peek() != curSpeed {
		speedState.Set(curSpeed)
	}

	ui.Col(c.KeyStr("motion-card")).
		W(ui.Fill).
		Radius(6).
		Bg(ColChrome).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Body(func() {
			statusTxt := fmt.Sprintf("%.2fx · %d active · %d dirty", maxFloat(mot.TimeScale, 1), auditIdle.ActiveMotions, auditIdle.PendingScopes)
			if mot.Paused {
				statusTxt = fmt.Sprintf("PAUSED · %d active · %d dirty", auditIdle.ActiveMotions, auditIdle.PendingScopes)
			}
			SectionHeader(c.KeyStr("mot-hdr"), "MOTION TIME LAB", func() {
				ui.Text(c, statusTxt, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
			})
			HairlineH(c.KeyStr("mot-sep"))

			ui.Col(c.KeyStr("mot-body")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(8).
				Body(func() {
					ui.Wrap(c.KeyStr("mot-ctrls")).
						W(ui.Fill).
						Gap(8).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							renderSegmented(c.KeyStr("mot-seg"), speedState, motionSpeedChoices,
								func(m motionSpeedOption) string {
									if m == speedPause {
										return "Pause"
									}
									return string(m)
								},
								nil, "devtools-motion-speed", "Motion timescale",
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

							devPillButton(c.KeyStr("mot-step"), "+1f Step", ColIce, ColIceFill, false, "devtools-motion-step", func() {
								_ = st.StepMotion()
							})

							devPillButton(c.KeyStr("mot-audit"), "Check Idle", ColTextMuted, ColWell, false, "devtools-motion-audit", func() {
								_ = st.RefreshAudits()
							})
						})

					// Live clickable AuditIdle blockers list.
					ui.Col(c.KeyStr("blockers-box")).
						W(ui.Fill).
						Pad(ui.PadAll(6)).
						Gap(4).
						Radius(5).
						Bg(ColWell).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						Body(func() {
							if auditIdle.Idle && len(auditIdle.Blockers) == 0 {
								ui.Text(c, "✓ Surface idle — 0 active motion tracks, 0 pending scopes", StyleMonoSmall()).
									Fg(ColEmerald)
							} else if len(auditIdle.Blockers) == 0 {
								ui.Text(c, fmt.Sprintf("Ticking: %d motion(s), %d pending scope(s)", auditIdle.ActiveMotions, auditIdle.PendingScopes), StyleMonoSmall()).
									Fg(ColAmber)
							} else {
								for i, blk := range auditIdle.Blockers {
									b := blk
									nid, hasNode := parseBlockerNodeID(b.ID)
									row := ui.Row(c.KeyInt(i)).
										W(ui.Fill).
										H(ui.Px(22)).
										Pad(ui.PadTRBL(0, 6, 0, 6)).
										Gap(6).
										Radius(4).
										Bg(ColPlate).
										Align(ui.AlignSpaceBetween, ui.AlignCenter)
									if hasNode {
										row = row.Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
											st.SelectNode(nid)
											st.ActiveTab.Set(TabElements)
										})
									}
									row.Body(func() {
										ui.Row(c.KeyStr("bl")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).Body(func() {
											Chip(c.KeyStr("bk"), b.Kind, ColAmber, ColAmberFill)
											idCol := ColText
											if hasNode {
												idCol = ColIce
											}
											ui.Text(c, b.ID, StyleMonoSmall()).Fg(idCol).NoWrap(true)
											if b.Detail != "" {
												ui.Text(c, b.Detail, StyleMonoSmall()).
													Fg(ColTextMuted).
													MaxLines(1).
													Truncate(ui.TruncateEnd).
													NoWrap(true).
													Shrink(1)
											}
										})
										if hasNode {
											ui.Text(c, "→ node", StyleMonoSmall()).Fg(ColIce).NoWrap(true)
										}
									})
								}
							}
						})
				})
		})
}

func renderOverlayModesCard(c *ui.Ctx, st *Store, activeMode string) {
	if activeMode == "" {
		activeMode = "off"
	}

	ui.Col(c.KeyStr("overlay-card")).
		W(ui.Fill).
		Radius(6).
		Bg(ColChrome).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Body(func() {
			SectionHeader(c.KeyStr("ov-hdr"), "GPU OVERLAY MASKS", func() {
				ui.Text(c, "mode: "+activeMode, StyleMonoSmall()).Fg(ColIce).NoWrap(true)
			})
			HairlineH(c.KeyStr("ov-sep"))

			ui.Wrap(c.KeyStr("ov-wrap")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(6).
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
				})
		})
}

func renderInputAttributionCard(c *ui.Ctx, st *Store, events []ctl.InputEventRecord) {
	ui.Col(c.KeyStr("input-card")).
		W(ui.Fill).
		Radius(6).
		Bg(ColChrome).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Body(func() {
			SectionHeader(c.KeyStr("in-hdr"), fmt.Sprintf("RECENT INPUT ATTRIBUTION (%d)", len(events)), func() {
				devPillButton(c.KeyStr("in-ref"), "Refresh", ColTextMuted, ColWell, false, "devtools-inputs-refresh", func() {
					_ = st.RefreshControls()
				})
			})
			HairlineH(c.KeyStr("in-sep"))

			ui.Col(c.KeyStr("in-list")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(4).
				Body(func() {
					if len(events) == 0 {
						ui.Text(c, "No recent pointer or keyboard events recorded", StyleMuted()).Fg(ColTextDim)
						return
					}
					limit := min(len(events), 12)
					for i := 0; i < limit; i++ {
						ev := events[i]
						targetID := ev.TargetNodeID
						outCol := ColEmerald
						outBg := ColEmeraldFill
						if strings.Contains(strings.ToLower(ev.Outcome), "block") || strings.Contains(strings.ToLower(ev.Outcome), "miss") || ev.BlockedBy != "" {
							outCol = ColCoral
							outBg = ColCoralFill
						}

						detail := fmt.Sprintf("(%.0f,%.0f)", ev.X, ev.Y)
						if ev.Key != "" {
							detail = "key:" + ev.Key
						}
						targetTxt := "no target"
						if targetID != 0 {
							targetTxt = fmt.Sprintf("#%d", targetID)
							if ev.TargetTestID != "" {
								targetTxt += " " + fmt.Sprintf("%q", ev.TargetTestID)
							}
						}

						row := ui.Row(c.KeyInt(i)).
							W(ui.Fill).
							H(ui.Px(24)).
							Pad(ui.PadTRBL(0, 8, 0, 8)).
							Gap(6).
							Radius(4).
							Bg(ColWell).
							Border(ui.Border{Width: 1, Color: ColHairline}).
							Align(ui.AlignSpaceBetween, ui.AlignCenter)
						if targetID != 0 {
							row = row.Cursor(input.CursorPointer).OnClick(func(*ui.InputEvent) {
								st.HoverNode(targetID)
								st.SelectNode(targetID)
							})
						}
						row.Body(func() {
							ui.Row(c.KeyStr("ev-l")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).Body(func() {
								ui.Text(c, fmt.Sprintf("#%d", ev.Seq), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
								Chip(c.KeyStr("ev-k"), ev.Kind, ColIce, ColIceSoft)
								Chip(c.KeyStr("ev-o"), ev.Outcome, outCol, outBg)
								ui.Text(c, detail, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
								if ev.BlockedBy != "" {
									Chip(c.KeyStr("ev-blk"), "blocked:"+ev.BlockedBy, ColAmber, ColAmberFill)
								}
							})
							ui.Text(c, targetTxt, StyleMonoSmall()).
								Fg(ColIce).
								MaxLines(1).
								Truncate(ui.TruncateEnd).
								NoWrap(true)
						})
					}
				})
		})
}

func renderVaultTab(c *ui.Ctx, st *Store) {
	st.mu.RLock()
	keys := st.VaultKeys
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
			Pad(ui.PadAll(10)).
			Gap(10).
			Body(func() {
				ui.Col(c.KeyStr("vault-card")).
					W(ui.Fill).
					Radius(6).
					Bg(ColChrome).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					Body(func() {
						SectionHeader(c.KeyStr("vt-hdr"), fmt.Sprintf("SESSION STATE VAULT (%d KEYS)", len(keys)), func() {
							ui.Row(c.KeyStr("vt-acts")).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
								devPillButton(c.KeyStr("vt-ref"), "Refresh", ColTextMuted, ColWell, false, "devtools-vault-refresh", func() {
									_ = st.RefreshVault()
								})
								if confirming {
									devPillButton(c.KeyStr("vt-confirm-yes"), "Confirm Clear", ColCoral, ColCoralFill, true, "devtools-vault-clear-confirm", func() {
										confirmClear.Set(false)
										_ = st.ClearVault()
									})
									devPillButton(c.KeyStr("vt-confirm-no"), "Cancel", ColTextMuted, ColWell, false, "devtools-vault-clear-cancel", func() {
										confirmClear.Set(false)
									})
								} else {
									devPillButton(c.KeyStr("vt-clear"), "Clear Vault", ColCoral, ColWell, false, "devtools-vault-clear", func() {
										confirmClear.Set(true)
									})
								}
							})
						})
						HairlineH(c.KeyStr("vt-sep"))

						ui.Box(c.KeyStr("vt-content")).W(ui.Fill).Pad(ui.PadAll(10)).Body(func() {
							if len(keys) == 0 {
								ui.Text(c, "No persisted StateVault entries active", StyleBody()).Fg(ColTextDim)
								return
							}
							ui.Wrap(c.KeyStr("vt-pills")).W(ui.Fill).Gap(8).Body(func() {
								for i, k := range keys {
									ns := "vault"
									rest := k
									if dot := strings.IndexByte(k, '.'); dot > 0 {
										ns = k[:dot]
										rest = k[dot+1:]
									}
									ui.Row(c.KeyInt(i)).
										H(ui.Px(26)).
										Pad(ui.PadTRBL(0, 8, 0, 6)).
										Gap(6).
										Radius(5).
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
					})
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
