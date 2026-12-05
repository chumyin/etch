package devtools

import (
	"fmt"
	"time"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/motion"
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
	TabL1,
	TabPerf,
	TabControls,
	TabVault,
}

func tabTestID(id TabID) string {
	switch id {
	case TabElements:
		return "devtools-tab-elements"
	case TabL1:
		return "devtools-tab-l1"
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

func mountIcon(m ctl.MountMode) icon.Def {
	switch m {
	case ctl.MountAttachedPanel:
		return icon.PanelRight
	case ctl.MountDetachedWindow:
		return icon.AppWindow
	default:
		return icon.LayoutGrid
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
	scrubPrim := st.ScrubMaxPrim.Get(c)
	scrubBatch := st.ScrubMaxBatch.Get(c)
	var jumpFocus JumpFocus
	if st.JumpFocus != nil {
		jumpFocus = st.JumpFocus.Get(c)
	}
	var toastMsg string
	if st.ToastMessage != nil {
		toastMsg = st.ToastMessage.Get(c)
	}

	st.mu.RLock()
	caps := st.Capabilities
	auditLayout := st.AuditLayout
	activeCap := st.ActiveCapture
	env := st.Env
	lastErr := st.LastError
	st.mu.RUnlock()

	scrubActive := scrubPrim >= 0 || scrubBatch >= 0

	ui.Col(c.KeyStr("devtools-root")).
		Fill().
		Bg(ColPlate).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Etch DevTools Workbench",
			TestID: "devtools-workbench",
		}).
		OnKeyDown(func(ev *ui.InputEvent) {
			if ev == nil || ev.Key != input.KeyEscape {
				return
			}
			if st.ScrubMaxPrim.Peek() >= 0 || st.ScrubMaxBatch.Peek() >= 0 {
				st.ExitScrub()
				ev.StopPropagation()
				return
			}
			if st.ToastMessage != nil && st.ToastMessage.Peek() != "" {
				st.ClearToast()
				ev.StopPropagation()
				return
			}
			if st.JumpFocus != nil && st.JumpFocus.Peek().TargetKey != "" {
				st.ClearJumpFocus()
				ev.StopPropagation()
			}
		}).
		Body(func() {
			renderWorkbenchHeader(c, st, activeTab, pickerOn, curMount, caps, auditLayout, env)
			HairlineH(c.KeyStr("hdr-sep"))

			bannerSpec := motion.TransitionSpec{
				Duration: 140 * time.Millisecond,
				Bezier:   [4]float32{0.22, 1, 0.36, 1},
			}
			hasJumpBanner := jumpFocus.SourceLabel != "" && jumpFocus.TargetKey != "" && jumpFocus.BackTab != ""
			var scrubMsg string
			if scrubActive {
				if scrubBatch >= 0 {
					scrubMsg = fmt.Sprintf("SCRUBBING Cap #%d · Batch #%d (Frozen)", activeCap.CaptureID, scrubBatch)
				} else {
					scrubMsg = fmt.Sprintf("SCRUBBING Cap #%d · Prim 0..%d (Frozen)", activeCap.CaptureID, scrubPrim)
				}
			}

			ui.ZStack(c.KeyStr("viewport-stack")).
				W(ui.Fill).
				H(ui.Flex(1)).
				Clip(ui.ClipRect).
				Body(func() {
					ui.Box(c.KeyStr("tab-viewport")).
						Fill().
						Bg(ColPlate).
						Clip(ui.ClipRect).
						Body(func() {
							switch activeTab {
							case TabElements:
								renderElementsTab(c, st)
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
						})

					// Floating banner dock at bottom-center: animated Presence pills never shift viewport layout.
					ui.Col(c.KeyStr("floating-banners")).
						Fill().
						ZOrder(25).
						PassThrough().
						Align(ui.AlignEnd, ui.AlignCenter).
						Pad(ui.PadXY(10, 10)).
						Gap(6).
						Body(func() {
							ui.Presence(c.KeyStr("pres-err"), lastErr != "", bannerSpec, func(c *ui.Ctx, ps ui.PresenceState) {
								DevStatusBanner(
									c.KeyStr("err-banner"),
									icon.AlertTriangle,
									lastErr,
									ColCoral,
									ColCoralFill.WithAlpha(0.95),
									"devtools-error-banner",
									"", "", nil,
									"Dismiss error",
									"devtools-dismiss-err",
									func() {
										st.mu.Lock()
										st.LastError = ""
										st.mu.Unlock()
										st.bump()
									},
								).
									MaxW(ui.Px(460)).
									TranslateY(ui.Lerp(c, 12, 0, ps.Progress)).
									Opacity(ps.Progress)
							})

							ui.Presence(c.KeyStr("pres-toast"), toastMsg != "", bannerSpec, func(c *ui.Ctx, ps ui.PresenceState) {
								DevStatusBanner(
									c.KeyStr("toast-banner"),
									icon.Check,
									toastMsg,
									ColEmerald,
									ColEmeraldFill.WithAlpha(0.95),
									"devtools-toast-banner",
									"", "", nil,
									"Dismiss notification",
									"devtools-toast-dismiss",
									func() {
										st.ClearToast()
									},
								).
									MaxW(ui.Px(460)).
									TranslateY(ui.Lerp(c, 12, 0, ps.Progress)).
									Opacity(ps.Progress)
							})

							ui.Presence(c.KeyStr("pres-jump"), hasJumpBanner, bannerSpec, func(c *ui.Ctx, ps ui.PresenceState) {
								DevStatusBanner(
									c.KeyStr("jump-banner"),
									icon.RotateCcw,
									"From "+jumpFocus.SourceLabel,
									ColIce,
									ColIceFill.WithAlpha(0.95),
									"devtools-jump-banner",
									"Back",
									"devtools-jump-back",
									func() {
										st.JumpBack()
									},
									"Dismiss jump context",
									"devtools-jump-dismiss",
									func() {
										st.ClearJumpFocus()
									},
								).
									MaxW(ui.Px(460)).
									TranslateY(ui.Lerp(c, 12, 0, ps.Progress)).
									Opacity(ps.Progress)
							})

							ui.Presence(c.KeyStr("pres-scrub"), scrubActive, bannerSpec, func(c *ui.Ctx, ps ui.PresenceState) {
								DevStatusBanner(
									c.KeyStr("scrub-banner"),
									icon.Film,
									scrubMsg,
									ColAmber,
									ColAmberFill.WithAlpha(0.95),
									"devtools-scrub-banner",
									"Exit to Live",
									"devtools-scrub-exit-banner",
									func() {
										st.ExitScrub()
									},
									"", "", nil,
								).
									MaxW(ui.Px(460)).
									TranslateY(ui.Lerp(c, 12, 0, ps.Progress)).
									Opacity(ps.Progress)
							})
						})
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
		H(ui.Px(HeaderH)).
		Bg(ColChrome).
		Body(func() {
			ui.Responsive(c.KeyStr("hdr-resp"), func(c *ui.Ctx, w, _ float32) {
				_ = st.Rev.Get(c)
				activeTab = st.ActiveTab.Get(c)
				pickerOn = st.PickerActive.Get(c)
				curMount = st.Mount.Get(c)
				st.mu.RLock()
				caps = st.Capabilities
				auditLayout = st.AuditLayout
				env = st.Env
				st.mu.RUnlock()

				ultraCompact := w < 380
				compact := w < 540
				showPickLabel := w >= 620
				showRTL := w >= 520
				showTabIcons := w >= 540
				issueCount := len(auditLayout.Issues)

				hdrPadX := float32(8)
				hdrGap := float32(6)
				leftGap := float32(6)
				rightGap := float32(4)
				if ultraCompact {
					hdrPadX = 5
					hdrGap = 4
					leftGap = 3
					rightGap = 2
				}

				ui.Row(c.KeyStr("header")).
					Fill().
					Pad(ui.PadTRBL(0, hdrPadX, 0, hdrPadX)).
					Gap(hdrGap).
					Align(ui.AlignSpaceBetween, ui.AlignCenter).
					Bg(ColChrome).
					Body(func() {
						// Left cluster: Pick button | 1px hairline | Icon Underline Tabs.
						ui.Row(c.KeyStr("hdr-left")).
							W(ui.Flex(1)).
							H(ui.Fill).
							Gap(leftGap).
							Align(ui.AlignStart, ui.AlignCenter).
							Shrink(1).
							MinW(ui.Px(0)).
							Clip(ui.ClipRect).
							Body(func() {
								pickLbl := ""
								if showPickLabel {
									pickLbl = "Inspect"
								}
								DevButton(c.KeyStr("picker"), pickLbl, BtnToggle, DevButtonOpts{
									Icon:      icon.Crosshair,
									HasIcon:   true,
									Compact:   true,
									Active:    pickerOn,
									Accent:    ColIce,
									Fill:      ColIceFill,
									TestID:    "devtools-pick-toggle",
									AriaLabel: "Toggle element picker",
								}, func() {
									st.TogglePicker()
								}).Shrink(0)

								ToolbarDivider(c.KeyStr("pick-sep"))

								tabGap := float32(2)
								if ultraCompact {
									tabGap = 1
								}
								ui.Row(c.KeyStr("tabs")).
									H(ui.Fill).
									Gap(tabGap).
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
											lbl := tabDisplayLabel(tab, compact, ultraCompact)
											ico, hasIco := tabIcon(tab)
											if !showTabIcons {
												hasIco = false
											}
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
											RenderUnderlineTabWithIcon(c.KeyStr(string(tab)), lbl, ico, hasIco, isActive, ColIce, badge, compact, onSelect).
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

						// Right cluster: RTL quick toggle | Mount switcher | Refresh | Close.
						ui.Row(c.KeyStr("hdr-right")).
							H(ui.Fill).
							Gap(rightGap).
							Align(ui.AlignEnd, ui.AlignCenter).
							Shrink(0).
							Clip(ui.ClipRect).
							Body(func() {
								if showRTL {
									DevButton(c.KeyStr("rtl"), "RTL", BtnToggle, DevButtonOpts{
										Compact:   true,
										Active:    env.RightToLeft,
										Accent:    ColIce,
										Fill:      ColIceFill,
										TestID:    "devtools-rtl-toggle",
										AriaLabel: "Toggle RTL layout",
									}, func() {
										_ = st.SetEnv(fmt.Sprintf("rtl=%t", !env.RightToLeft))
									}).Shrink(0)
								}

								mMode := curMount.Mode
								if mMode == "" {
									mMode = ctl.MountInWindow
								}
								mLbl := mountShortLabel(mMode)
								if ultraCompact {
									mLbl = ""
								}
								DevButton(c.KeyStr("mount-cycle"), mLbl, BtnSecondary, DevButtonOpts{
									Icon:      mountIcon(mMode),
									HasIcon:   true,
									Compact:   true,
									TestID:    "devtools-mount-cycle",
									AriaLabel: "Cycle DevTools mount mode",
								}, func() {
									next := nextMountMode(mMode, caps)
									_ = st.RequestMount(ctl.MountConfig{
										Mode:   next,
										Edge:   curMount.Edge,
										Open:   true,
										Width:  curMount.Width,
										Height: curMount.Height,
									})
								}).Shrink(0)

								ToolbarDivider(c.KeyStr("act-sep"))

								DevIconButton(c.KeyStr("refresh"), icon.Refresh, BtnQuiet, DevButtonOpts{
									Compact:   true,
									TestID:    "devtools-refresh-btn",
									AriaLabel: "Refresh telemetry",
								}, func() {
									_ = st.RefreshForTab(activeTab)
								}).Shrink(0)

								DevIconButton(c.KeyStr("close"), icon.Close, BtnQuiet, DevButtonOpts{
									Compact:   true,
									TestID:    "devtools-close",
									AriaLabel: "Close DevTools",
								}, func() {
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
	h := ui.Row(c).
		H(ui.Px(22)).
		Radius(4).
		Align(ui.AlignCenter, ui.AlignCenter).
		Focusable().
		Cursor(input.CursorPointer).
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
	if bg != (ui.Color{}) {
		h = h.Bg(bg)
	}
	if !active {
		h = h.HoverBg(ColHover)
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
	borderCol := ColHairline
	if active {
		borderCol = ColIce.WithAlpha(0.65)
	}

	h := ui.Row(c).
		H(ui.Px(22)).
		Pad(ui.PadTRBL(0, 7, 0, 7)).
		Radius(4).
		Bg(bg).
		Border(ui.Border{Width: 1, Color: borderCol}).
		Align(ui.AlignCenter, ui.AlignCenter).
		Focusable().
		Cursor(input.CursorPointer).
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
		})
	if !active {
		h = h.HoverBg(ColHover)
	}
	return h.Body(func() {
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
