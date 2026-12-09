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
	renderControlsTab = renderControlsTabImpl
}

var scalePresets = []float64{1.0, 1.25, 1.5, 2.0}

func renderControlsTabImpl(c *ui.Ctx, st *Store) {
	scrollSt := ui.UseScrollState(c)
	_ = st.Rev.Get(c)
	auditOverlay := st.ShowAuditOverlay.Get(c)
	callsites := st.CallsitesEnabled.Get(c)

	st.mu.RLock()
	env := st.Env
	al := st.AuditLayout
	ai := st.AuditIdle
	ap := st.AuditParity
	warns := st.Warnings.Warnings
	inputs := st.Inputs.Events
	st.mu.RUnlock()

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			// Environment Overrides.
			DevCard(c, "ENVIRONMENT OVERRIDES", icon.Sliders, true, nil, func() {
				DevSettingRow(c, "Dark Appearance", "Override Process B system dark/light theme preference", func() {
					DevSwitch(c, env.Dark, ColIce, "devtools-env-dark", "Dark Theme", func() {
						st.SetEnvToggle("dark", !env.Dark)
					})
				})
				HairlineH(c)
				DevSettingRow(c, "Reduced Motion", "Snap ChannelBank springs and transitions", func() {
					DevSwitch(c, env.ReduceMotion, ColViolet, "devtools-env-motion", "Reduced Motion", func() {
						st.SetEnvToggle("reduced-motion", !env.ReduceMotion)
					})
				})
				HairlineH(c)
				DevSettingRow(c, "Right-to-Left (RTL)", "Flip bidirectional layout resolution on surface", func() {
					DevSwitch(c, env.RightToLeft, ColAmber, "devtools-env-rtl", "RTL Layout", func() {
						st.SetEnvToggle("rtl", !env.RightToLeft)
					})
				})
				HairlineH(c)
				DevSettingRow(c, "High Contrast", "Enable high-contrast UI tokens", func() {
					DevSwitch(c, env.HighContrast, ColEmerald, "devtools-env-contrast", "High Contrast", func() {
						st.SetEnvToggle("contrast", !env.HighContrast)
					})
				})
				HairlineH(c)
				DevSettingRow(c, "DPI Scale Override", "Simulate HiDPI backing scale factors", func() {
					ui.Row(c).Gap(4).Cross(ui.AlignCenter).Body(func() {
						for _, sc := range scalePresets {
							s := sc
							act := absF32(float32(env.Scale-s)) < 0.05
							ui.Key(c, int(s*100), func() {
								DevButton(c, fmt.Sprintf("%.2gx", s), BtnToggle, DevButtonOpts{
									Compact: true,
									Active:  act,
									Accent:  ColIce,
								}, func() {
									st.SetScaleOverride(s)
								})
							})
						}
					})
				})
			})

			// Host Diagnostics Toggles.
			DevCard(c, "HOST OVERLAY & CAPTURE", icon.Eye, true, func() {
				DevButton(c, "Run Audits", BtnSecondary, DevButtonOpts{
					Icon:      icon.Refresh,
					HasIcon:   true,
					Compact:   true,
					TestID:    "devtools-run-audits-btn",
					AriaLabel: "Run Layout Idle and Parity Audits",
				}, func() {
					st.RefreshMask(RefreshMaskControls)
				})
			}, func() {
				DevSettingRow(c, "Layout Audit Overlay", "Highlight zero-size, overlap, and overflow bounds", func() {
					DevSwitch(c, auditOverlay, ColAmber, "devtools-ctrl-audit-overlay", "Layout Audit Overlay", func() {
						st.ShowAuditOverlay.Set(!st.ShowAuditOverlay.Peek())
						if st.OnOverlayPinsChange != nil {
							st.OnOverlayPinsChange()
						}
					})
				})
				HairlineH(c)
				DevSettingRow(c, "Capture Go Callsites", "Record runtime source file:line on newly built nodes", func() {
					DevSwitch(c, callsites, ColViolet, "devtools-ctrl-callsites", "Capture Go Callsites", func() {
						st.ToggleCallsites(!st.CallsitesEnabled.Peek())
					})
				})
			})

			// Audits Summary (Layout, Idle, Parity).
			DevCard(c, "RUNTIME AUDITS (LAYOUT · IDLE · PARITY)", icon.Check, true, nil, func() {
				lCol := ColEmerald
				lLabel := "0 issues"
				if len(al.Issues) > 0 {
					lCol = ColCoral
					lLabel = fmt.Sprintf("%d issues", len(al.Issues))
				}
				DevKVRow(c, "Layout Audit", fmt.Sprintf("%s across %d nodes", lLabel, al.NodeCount), lCol)

				iCol := ColEmerald
				iState := "IDLE"
				if !ai.Idle && (len(ai.Blockers) > 0 || ai.ActiveChannels > 0) {
					iCol = ColAmber
					iState = "ACTIVE"
				}
				DevKVRow(c, "Idle Audit", fmt.Sprintf("%s · channels=%d · leases=%d · timers=%d · tasks=%d",
					iState, ai.ActiveChannels, ai.ActiveHoverLeases, ai.ActiveTimers, ai.ActiveTasks), iCol)

				pCol := ColEmerald
				pState := "PASS"
				if ap.Backend != "" && !ap.OK {
					pCol = ColCoral
					pState = "FAIL"
				}
				DevKVRow(c, "Oracle Parity", fmt.Sprintf("%s · %s max_delta=%d mismatch=%.2f%% errs=%d",
					pState, nonEmptyOr(ap.Backend, "auto"), ap.MaxDelta, ap.MismatchPct, ap.RenderErrors), pCol)

				for idx, iss := range al.Issues {
					if idx >= 8 {
						break
					}
					nid := uint64(iss.NodeID)
					ui.Key(c, idx, func() {
						ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(6, 0).Gap(6).Radius(4).Bg(ColCoralFill).Cross(ui.AlignCenter).
							Cursor(input.CursorPointer).
							OnClick(func(*ui.InputEvent) {
								st.HighlightNode(nid)
								st.JumpTo(TabElements, "", fmt.Sprintf("Node #%d", nid), "Controls Audit")
							}).
							Body(func() {
								Chip(c, iss.Kind, ColCoral, ColWell)
								ui.Text(c, iss.Detail, StyleMonoSmall()).Fg(ColTextStrong).Ellipsis()
							})
					})
				}
			})

			if len(warns) > 0 || len(inputs) > 0 {
				DevCard(c, fmt.Sprintf("WARNINGS (%d) & RECENT INPUTS (%d)", len(warns), len(inputs)), icon.AlertTriangle, true, nil, func() {
					for i, w := range warns {
						if i >= 6 {
							break
						}
						ui.Key(c, i, func() {
							DevKVRow(c, w.Code, w.Message, ColAmber)
						})
					}
					for i, ev := range inputs {
						if i >= 6 {
							break
						}
						ui.Key(c, 100+i, func() {
							DevKVRow(c, fmt.Sprintf("#%d %s", ev.Seq, ev.Kind),
								fmt.Sprintf("%s -> #%d (%s)", ev.Outcome, ev.TargetNodeID, nonEmptyOr(ev.TargetTestID, ev.Key)), ColIce)
						})
					}
				})
			}
		})
	}).Fill()
	_ = ctl.CmdAudit
}
