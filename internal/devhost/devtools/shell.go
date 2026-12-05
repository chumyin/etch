package devtools

import (
	"fmt"

	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/clipboard"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func init() {
	RegisterRootRenderer(renderShell)
}

var workbenchTabs = []TabID{
	TabElements,
	TabPerf,
	TabControls,
	TabVault,
}

func tabTestID(id TabID) string {
	switch id {
	case TabElements:
		return "devtools-tab-elements"
	case TabPerf:
		return "devtools-tab-perf"
	case TabControls:
		return "devtools-tab-controls"
	case TabVault:
		return "devtools-tab-vault"
	default:
		return "devtools-tab-" + string(id)
	}
}

func tabDisplayLabel(id TabID, compact bool) string {
	switch id {
	case TabElements:
		if compact {
			return "Elem"
		}
		return "Elements"
	case TabPerf:
		return "Perf"
	case TabControls:
		if compact {
			return "Ctrl"
		}
		return "Controls"
	case TabVault:
		return "Vault"
	default:
		return string(id)
	}
}

var mountModes = []ctl.MountMode{
	ctl.MountInWindow,
	ctl.MountAttachedPanel,
	ctl.MountDetachedWindow,
}

func mountShortLabel(m ctl.MountMode) string {
	switch m {
	case ctl.MountInWindow:
		return "In"
	case ctl.MountAttachedPanel:
		return "Wing"
	case ctl.MountDetachedWindow:
		return "Win"
	default:
		return "In"
	}
}

func nextMountMode(cur ctl.MountMode, caps ctl.Capabilities) ctl.MountMode {
	var avail []ctl.MountMode
	for _, m := range mountModes {
		if m == ctl.MountAttachedPanel && !caps.AttachedPanel {
			continue
		}
		avail = append(avail, m)
	}
	if len(avail) == 0 {
		return ctl.MountInWindow
	}
	for i, m := range avail {
		if m == cur {
			return avail[(i+1)%len(avail)]
		}
	}
	return avail[0]
}

func renderShell(c *ui.Ctx, st *Store) {
	if c == nil || st == nil {
		return
	}

	_ = st.Rev.Get(c)
	activeTab := st.ActiveTab.Get(c)
	pickerOn := st.PickerActive.Get(c)
	curMount := st.Mount.Get(c)

	st.mu.RLock()
	caps := st.Capabilities
	auditLayout := st.AuditLayout
	env := st.Env
	lastErr := st.LastError
	st.mu.RUnlock()

	ui.Col(c.KeyStr("devtools-root")).
		Fill().
		Bg(ColPlate).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Etch DevTools Workbench",
			TestID: "devtools-workbench",
		}).
		Body(func() {
			renderWorkbenchHeader(c, st, activeTab, pickerOn, curMount, caps, auditLayout, env)
			HairlineH(c.KeyStr("hdr-sep"))

			if lastErr != "" {
				renderErrorStrip(c, st, lastErr)
			}

			ui.Box(c.KeyStr("tab-viewport")).
				W(ui.Fill).
				H(ui.Flex(1)).
				Bg(ColPlate).
				Clip(ui.ClipRect).
				Body(func() {
					switch activeTab {
					case TabElements:
						renderElementsTab(c, st)
					case TabPerf:
						RenderPerfTab(c, st)
					case TabControls:
						renderControlsTab(c, st)
					case TabVault:
						renderVaultTab(c, st)
					default:
						renderElementsTab(c, st)
					}
				})
		})
}

func renderWorkbenchHeader(
	c *ui.Ctx,
	st *Store,
	activeTab TabID,
	pickerOn bool,
	curMount ctl.MountConfig,
	caps ctl.Capabilities,
	auditLayout ctl.AuditLayoutResult,
	env EnvState,
) {
	ui.Box(c.KeyStr("hdr-wrap")).
		W(ui.Fill).
		H(ui.Px(30)).
		Bg(ColChrome).
		Body(func() {
			ui.Responsive(c.KeyStr("hdr-resp"), func(c *ui.Ctx, w, _ float32) {
				compact := w < 400
				showPickLabel := w >= 540
				showRTL := w >= 460
				issueCount := len(auditLayout.Issues)

				ui.Row(c.KeyStr("header")).
					Fill().
					Pad(ui.PadTRBL(0, 6, 0, 6)).
					Gap(4).
					Align(ui.AlignSpaceBetween, ui.AlignCenter).
					Bg(ColChrome).
					Body(func() {
						// Left cluster: Pick toggle | 1px hairline | Underline Tabs.
						ui.Row(c.KeyStr("hdr-left")).
							W(ui.Flex(1)).
							H(ui.Fill).
							Gap(4).
							Align(ui.AlignStart, ui.AlignCenter).
							Shrink(1).
							MinW(ui.Px(0)).
							Clip(ui.ClipRect).
							Body(func() {
								pickLbl := "⊕"
								if showPickLabel {
									pickLbl = "⊕ Pick"
								}
								pickFg := ColTextMuted
								var pickBg ui.Color
								if pickerOn {
									pickFg = ColIce
									pickBg = ColIceFill
								}
								devToolbarButton(c.KeyStr("picker"), pickLbl, pickFg, pickBg, pickerOn, !showPickLabel, "devtools-pick-toggle", "Toggle element picker", func() {
									st.TogglePicker()
								}).Shrink(0)

								ui.Box(c.KeyStr("pick-sep")).
									W(ui.Px(1)).
									H(ui.Px(16)).
									Bg(ColHairline).
									Shrink(0)

								ui.Row(c.KeyStr("tabs")).
									H(ui.Fill).
									Gap(2).
									Align(ui.AlignStart, ui.AlignCenter).
									Shrink(1).
									MinW(ui.Px(0)).
									Access(ui.Access{
										Role:   input.RoleTabList,
										Label:  "Workbench tabs",
										TestID: "devtools-tabs",
									}).
									Body(func() {
										for _, t := range workbenchTabs {
											tab := t
											isActive := activeTab == tab
											lbl := tabDisplayLabel(tab, compact)
											badge := ""
											if tab == TabControls && issueCount > 0 && !compact {
												badge = fmt.Sprintf("%d", issueCount)
											}
											onSelect := func() {
												st.ActiveTab.Set(tab)
												_ = st.RefreshForTab(tab)
											}
											states := input.AccessFocusable | input.AccessSelectable
											if isActive {
												states |= input.AccessSelected
											}
											RenderUnderlineTab(c.KeyStr(string(tab)), lbl, isActive, ColIce, badge, compact, onSelect).
												Shrink(0).
												Access(ui.Access{
													Role:    input.RoleTab,
													Label:   lbl,
													TestID:  tabTestID(tab),
													States:  states,
													Actions: input.ActionPress,
													OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
														if kind == input.AccessPress {
															onSelect()
															return true
														}
														return false
													},
												})
										}
									})
							})

						// Right cluster: RTL quick toggle, Mount cycler, Refresh, Close.
						ui.Row(c.KeyStr("hdr-right")).
							H(ui.Fill).
							Gap(3).
							Align(ui.AlignEnd, ui.AlignCenter).
							Shrink(0).
							Clip(ui.ClipRect).
							Body(func() {
								if showRTL {
									rtlFg := ColTextMuted
									var rtlBg ui.Color
									if env.RightToLeft {
										rtlFg = ColIce
										rtlBg = ColIceFill
									}
									devToolbarButton(c.KeyStr("rtl"), "RTL", rtlFg, rtlBg, env.RightToLeft, false, "devtools-rtl-toggle", "Toggle RTL layout", func() {
										_ = st.SetEnv(fmt.Sprintf("rtl=%t", !env.RightToLeft))
									}).Shrink(0)
								}

								mMode := curMount.Mode
								if mMode == "" {
									mMode = ctl.MountInWindow
								}
								mLbl := mountShortLabel(mMode)
								devToolbarButton(c.KeyStr("mount-cycle"), mLbl, ColTextMuted, ColWell, false, false, "devtools-mount-cycle", "Cycle DevTools mount mode", func() {
									next := nextMountMode(mMode, caps)
									_ = st.RequestMount(ctl.MountConfig{
										Mode:   next,
										Edge:   curMount.Edge,
										Open:   true,
										Width:  curMount.Width,
										Height: curMount.Height,
									})
								}).Shrink(0)

								devToolbarButton(c.KeyStr("refresh"), "↻", ColTextMuted, ui.Color{}, false, true, "devtools-refresh-btn", "Refresh telemetry", func() {
									_ = st.RefreshForTab(activeTab)
								}).Shrink(0)

								devToolbarButton(c.KeyStr("close"), "×", ColTextMuted, ui.Color{}, false, true, "devtools-close", "Close DevTools", func() {
									cfg := curMount
									if cfg.Mode == "" {
										cfg.Mode = ctl.MountInWindow
									}
									cfg.Open = false
									_ = st.RequestMount(cfg)
								}).Shrink(0)
							})
					})
			})
		})
}

func devToolbarButton(
	c *ui.Ctx,
	label string,
	fg, bg ui.Color,
	active, iconOnly bool,
	testID, ariaLabel string,
	onClick func(),
) ui.Handle {
	hovered := ui.Use(c.KeyStr("tb-hov"), func() *ui.State[bool] { return ui.NewState(false) })
	isHov := hovered.Get(c)

	curBg := bg
	if isHov && !active {
		curBg = ColHover
	}

	h := ui.Row(c).
		H(ui.Px(22)).
		Radius(4).
		Align(ui.AlignCenter, ui.AlignCenter).
		Focusable().
		Cursor(input.CursorPointer).
		OnHover(func(entered bool) { hovered.Set(entered) }).
		OnClick(func(*ui.InputEvent) {
			if onClick != nil {
				onClick()
			}
		}).
		OnKeyDown(func(ev *ui.InputEvent) {
			if onClick != nil && (ev.Key == input.KeyEnter || ev.Key == input.KeySpace) {
				onClick()
				ev.StopPropagation()
			}
		}).
		Access(ui.Access{
			Role:    input.RoleButton,
			Label:   ariaLabel,
			TestID:  testID,
			States:  input.AccessFocusable,
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if kind == input.AccessPress && onClick != nil {
					onClick()
					return true
				}
				return false
			},
		})
	if iconOnly {
		h = h.W(ui.Px(22))
	} else {
		h = h.Pad(ui.PadTRBL(0, 6, 0, 6))
	}
	if curBg != (ui.Color{}) {
		h = h.Bg(curBg)
	}
	if active {
		h = h.Border(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.5)})
	} else if bg == ColWell {
		h = h.Border(ui.Border{Width: 1, Color: ColHairline})
	}
	return h.Body(func() {
		ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap(true)
	})
}

func renderErrorStrip(c *ui.Ctx, st *Store, errMsg string) {
	ui.Row(c.KeyStr("err-strip")).
		W(ui.Fill).
		H(ui.Px(22)).
		Pad(ui.PadTRBL(0, 8, 0, 8)).
		Gap(6).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Bg(ColCoralFill).
		Body(func() {
			ui.Text(c, errMsg, StyleMonoSmall()).
				Fg(ColCoral).
				MaxLines(1).
				Truncate(ui.TruncateEnd).
				NoWrap(true).
				Shrink(1).
				MinW(ui.Px(0))
			devPillButton(c.KeyStr("dismiss-err"), "Dismiss", ColCoral, ColWell, false, "devtools-dismiss-err", func() {
				st.mu.Lock()
				st.LastError = ""
				st.mu.Unlock()
				st.bump()
			}).Shrink(0)
		})
}

func renderSegmented[T comparable](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	labelFn func(T) string,
	disabledFn func(T) bool,
	testID, ariaLabel string,
	onChange func(T),
) ui.Handle {
	return nav.Segmented(c, active, items, func(c *ui.Ctx, parts nav.SegmentedParts[T]) {
		parts.Root.
			H(ui.Px(24)).
			PadAll(2).
			Gap(2).
			Radius(5).
			Bg(ColWell).
			Border(ui.Border{Width: 1, Color: ColHairline}).
			Align(ui.AlignStart, ui.AlignCenter)

		parts.Indicator.
			Bg(ColActive).
			Radius(3).
			Border(ui.Border{Width: 1, Color: ColBorder})

		parts.RenderItems(func(c *ui.Ctx, h ui.Handle, item T, st nav.SegmentedItemState) {
			fg := ColTextMuted
			if st.Disabled {
				fg = ColTextDim
			} else if st.Selected {
				fg = ColIce
			}
			h.H(ui.Px(18)).
				Pad(ui.PadTRBL(0, 7, 0, 7)).
				Radius(3).
				Align(ui.AlignCenter, ui.AlignCenter).
				Body(func() {
					ui.Text(c, labelFn(item), StyleMonoSmall()).Fg(fg).NoWrap(true)
				})
		})
	}, nav.SegmentedOpts[T]{
		ItemLabel:    labelFn,
		ItemDisabled: disabledFn,
		Spring:       ui.SpringSnappy,
		Label:        ariaLabel,
		TestID:       testID,
		OnChange:     onChange,
	})
}

func devPillButton(
	c *ui.Ctx,
	label string,
	fg, bg ui.Color,
	active bool,
	testID string,
	onClick func(),
) ui.Handle {
	hovered := ui.Use(c.KeyStr("hov"), func() *ui.State[bool] { return ui.NewState(false) })
	isHov := hovered.Get(c)

	curBg := bg
	borderCol := ColHairline
	if active {
		borderCol = ColIce.WithAlpha(0.65)
	} else if isHov {
		curBg = ColHover
		borderCol = ColBorder
	}

	return ui.Row(c).
		H(ui.Px(22)).
		Pad(ui.PadTRBL(0, 7, 0, 7)).
		Radius(4).
		Bg(curBg).
		Border(ui.Border{Width: 1, Color: borderCol}).
		Align(ui.AlignCenter, ui.AlignCenter).
		Focusable().
		Cursor(input.CursorPointer).
		OnHover(func(entered bool) { hovered.Set(entered) }).
		OnClick(func(*ui.InputEvent) {
			if onClick != nil {
				onClick()
			}
		}).
		OnKeyDown(func(ev *ui.InputEvent) {
			if onClick != nil && (ev.Key == input.KeyEnter || ev.Key == input.KeySpace) {
				onClick()
				ev.StopPropagation()
			}
		}).
		Access(ui.Access{
			Role:    input.RoleButton,
			Label:   label,
			TestID:  testID,
			States:  input.AccessFocusable,
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if kind == input.AccessPress && onClick != nil {
					onClick()
					return true
				}
				return false
			},
		}).
		Body(func() {
			ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap(true)
		})
}

func devScrollVBar(c *ui.Ctx, bar pane.ScrollbarParts) {
	bar.Track.Bg(ColWell).Radius(4)
	thumbCol := ColBorder
	if bar.Dragging {
		thumbCol = ColIce
	} else if bar.Hovered {
		thumbCol = ColBorderHi
	}
	bar.Thumb.Bg(thumbCol).Radius(3)
}

var copyClipboardFunc = func(text string) {
	defer func() { _ = recover() }()
	clipboard.Clipboard.WriteText(text)
}

func devCopyClipboard(text string) {
	if copyClipboardFunc != nil {
		copyClipboardFunc(text)
	}
}
