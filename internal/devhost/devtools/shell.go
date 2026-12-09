package devtools

import (
	"fmt"
	"time"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func init() {
	RegisterRootRenderer(renderShell)
}

var workbenchTabs = []TabID{
	TabElements,
	TabL1,
	TabPerf,
	TabControls,
	TabVault,
}

func tabTestID(id TabID) string {
	return "devtools-tab-" + string(id)
}

func tabDisplayLabel(id TabID, compact, ultraCompact bool) string {
	switch id {
	case TabElements:
		if ultraCompact {
			return "L2"
		}
		if compact {
			return "Elem"
		}
		return "Elements"
	case TabL1:
		return "L1"
	case TabPerf:
		if ultraCompact {
			return "Prf"
		}
		return "Perf"
	case TabControls:
		if ultraCompact {
			return "Ctl"
		}
		if compact {
			return "Ctrl"
		}
		return "Controls"
	case TabVault:
		if ultraCompact {
			return "Vlt"
		}
		return "Vault"
	default:
		return string(id)
	}
}

func tabIcon(id TabID) (icon.Def, bool) {
	switch id {
	case TabElements:
		return icon.Layers, true
	case TabL1:
		return icon.Cpu, true
	case TabPerf:
		return icon.Activity, true
	case TabControls:
		return icon.Sliders, true
	case TabVault:
		return icon.Database, true
	default:
		return icon.Def{}, false
	}
}

func tabAccent(id TabID) ui.Color {
	switch id {
	case TabElements:
		return ColIce
	case TabL1:
		return ColEmerald
	case TabPerf:
		return ColAmber
	case TabControls:
		return ColViolet
	case TabVault:
		return ColBlue
	default:
		return ColIce
	}
}

func mountIcon(m ctl.MountMode) icon.Def {
	switch m {
	case ctl.MountAttachedPanel:
		return icon.PanelRight
	case ctl.MountDetachedWindow:
		return icon.ExternalLink
	default:
		return icon.AppWindow
	}
}

func renderShell(c *ui.Ctx, st *Store) {
	if c == nil || st == nil {
		return
	}
	ui.Responsive(c, func(c *ui.Ctx, w, _ float32) {
		compact := w < 540
		ultraCompact := w < 380

		_ = st.Rev.Get(c)
		activeTab := st.ActiveTab.Get(c)
		pickerOn := st.PickerActive.Get(c)
		mountCfg := st.Mount.Get(c)
		jf := st.JumpFocus.Get(c)
		toast := st.ToastMessage.Get(c)

		st.mu.RLock()
		layoutIssues := len(st.AuditLayout.Issues)
		warnTotal := len(st.Warnings.Warnings)
		caps := st.Capabilities
		lastErr := st.LastError
		st.mu.RUnlock()

		ui.Col(c).Fill().Bg(ColWell).Opaque().Body(func() {
			// Primary Header Bar.
			ui.Row(c).
				W(ui.Fill).
				H(ui.Px(HeaderH)).
				Bg(ColChrome).
				PadXY(8, 0).
				Gap(6).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.Row(c).H(ui.Fill).Gap(6).Cross(ui.AlignCenter).Shrink(1).Body(func() {
						ui.Row(c).H(ui.Fill).Gap(6).Cross(ui.AlignCenter).Body(func() {
							RenderEtchMark(c, 16, tabAccent(activeTab))
							if !ultraCompact {
								ui.Text(c, "Etch", StyleTitle()).Fg(ColTextStrong).NoWrap()
							}
						})

						DevIconButton(c, icon.Crosshair, BtnToggle, DevButtonOpts{
							Compact:   true,
							Active:    pickerOn,
							Accent:    ColIce,
							TestID:    "devtools-picker-btn",
							AriaLabel: "Toggle Inspect Element Picker",
						}, func() {
							st.TogglePicker(!st.PickerActive.Peek())
						})

						ToolbarDivider(c)

						// Underline Tabs.
						ui.Row(c).H(ui.Fill).Gap(2).Cross(ui.AlignCenter).Body(func() {
							for _, tid := range workbenchTabs {
								t := tid
								ico, hasIco := tabIcon(t)
								badge := ""
								if t == TabElements && layoutIssues > 0 {
									badge = fmt.Sprintf("%d", layoutIssues)
								} else if t == TabControls && warnTotal > 0 {
									badge = fmt.Sprintf("%d", warnTotal)
								}
								ui.Key(c, t, func() {
									RenderUnderlineTabWithIcon(
										c,
										tabDisplayLabel(t, compact, ultraCompact),
										ico,
										hasIco && !ultraCompact,
										activeTab == t,
										tabAccent(t),
										badge,
										compact,
										func() { st.SetTab(t) },
									).Access(ui.Access{TestID: tabTestID(t)})
								})
							}
						})
					})

					// Right toolbar controls: Refresh + Mount modes.
					ui.Row(c).H(ui.Fill).Gap(4).Cross(ui.AlignCenter).Body(func() {
						DevIconButton(c, icon.Refresh, BtnQuiet, DevButtonOpts{
							Compact:   true,
							TestID:    "devtools-refresh-btn",
							AriaLabel: "Refresh active tab telemetry",
						}, func() {
							_ = st.RefreshForTab(activeTab)
						})

						modes := []ctl.MountMode{ctl.MountInWindow}
						if caps.AttachedPanel {
							modes = append(modes, ctl.MountAttachedPanel)
						}
						modes = append(modes, ctl.MountDetachedWindow)

						for _, mm := range modes {
							m := mm
							lbl := "Drawer"
							if m == ctl.MountAttachedPanel {
								lbl = "Wing"
							} else if m == ctl.MountDetachedWindow {
								lbl = "Window"
							}
							ui.Key(c, m, func() {
								DevIconButton(c, mountIcon(m), BtnToggle, DevButtonOpts{
									Compact:   true,
									Active:    mountCfg.Mode == m,
									Accent:    ColIce,
									TestID:    "devtools-mount-" + string(m),
									AriaLabel: "Mount in " + lbl,
								}, func() {
									next := mountCfg
									next.Mode = m
									next.Open = true
									st.SetMountMode(next)
								})
							})
						}
					})
				})

			HairlineH(c)

			// Jump-to breadcrumb spotlight bar when navigated across panes.
			if jf.TargetKey != "" {
				ui.Key(c, "jump-bar", func() {
					ui.Row(c).
						W(ui.Fill).
						H(ui.Px(26)).
						Bg(ColHaloSurface).
						PadXY(10, 0).
						Gap(8).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							ui.Row(c).Gap(6).Cross(ui.AlignCenter).Body(func() {
								icon.Icon(c, icon.ArrowRight, icon.IconOpts{Size: 11.5, Color: ColIce})
								ui.Text(c, fmt.Sprintf("Focused %s from %s", jf.TargetKey, jf.SourceLabel), StyleMonoSmall()).Fg(ColTextStrong).Ellipsis()
							})
							DevButton(c, "Return", BtnSecondary, DevButtonOpts{
								Compact:   true,
								TestID:    "devtools-jump-return",
								AriaLabel: "Return to previous DevTools pane",
							}, func() {
								st.ReturnFromJump()
							})
						})
					HairlineH(c)
				})
			}

			if lastErr != "" {
				ui.Key(c, "err-bar", func() {
					ui.Row(c).
						W(ui.Fill).
						H(ui.Px(24)).
						Bg(ColCoralFill).
						PadXY(10, 0).
						Gap(6).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							ui.Row(c).Gap(6).Cross(ui.AlignCenter).Shrink(1).Body(func() {
								icon.Icon(c, icon.AlertTriangle, icon.IconOpts{Size: 11.5, Color: ColCoral})
								ui.Text(c, lastErr, StyleMonoSmall()).Fg(ColCoral).Ellipsis()
							})
						})
					HairlineH(c)
				})
			}

			// Active Tab Body.
			ui.Box(c).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0)).Body(func() {
				switch activeTab {
				case TabL1:
					RenderL1Tab(c, st)
				case TabPerf:
					RenderPerfTab(c, st)
				case TabControls:
					renderControlsTab(c, st)
				case TabVault:
					renderVaultTab(c, st)
				default:
					renderElementsTab(c, st)
				}

				// Floating toast confirmation.
				DevPresence(c, toast != "", func(op ui.Float) {
					ui.Box(c).
						Float().
						InsetRight(12).
						InsetBottom(12).
						MaxW(ui.Px(360)).
						BindOpacity(op).
						Body(func() {
							DevStatusBanner(
								c, icon.Check, toast, ColLife, ColLifeSurface,
								"devtools-toast", "", "", nil, "Dismiss", "devtools-toast-dismiss",
								func() { st.ToastMessage.Set("") },
							)
						})
				})
			})
		})
	})
}

var (
	renderControlsTab = func(c *ui.Ctx, st *Store) {
		ui.Box(c).Fill().Center().Body(func() {
			ui.Text(c, "Controls tab loading…", StyleMuted()).Fg(ColTextMuted)
		})
	}
	renderVaultTab = func(c *ui.Ctx, st *Store) {
		ui.Box(c).Fill().Center().Body(func() {
			ui.Text(c, "Vault tab loading…", StyleMuted()).Fg(ColTextMuted)
		})
	}
)

var _ = time.Second
