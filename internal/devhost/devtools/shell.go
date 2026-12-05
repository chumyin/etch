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

type tabDef struct {
	id    TabID
	label string
}

var workbenchTabs = []TabID{
	TabElements,
	TabPerf,
	TabControls,
	TabVault,
}

func tabLabel(id TabID) string {
	switch id {
	case TabElements:
		return "Elements"
	case TabPerf:
		return "Perf & X-Ray"
	case TabControls:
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

func mountLabel(m ctl.MountMode) string {
	switch m {
	case ctl.MountInWindow:
		return "In-Window"
	case ctl.MountAttachedPanel:
		return "Outside"
	case ctl.MountDetachedWindow:
		return "Window"
	default:
		return string(m)
	}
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
	auditIdle := st.AuditIdle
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
			renderWorkbenchHeader(c, st, activeTab, pickerOn, curMount, caps, auditLayout, auditIdle, lastErr)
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
	auditIdle ctl.AuditIdleResult,
	lastErr string,
) {
	healthCol := ColEmerald
	if lastErr != "" || len(auditLayout.Issues) > 0 {
		healthCol = ColCoral
	} else if !auditIdle.Idle {
		healthCol = ColAmber
	}

	ui.Row(c.KeyStr("header")).
		W(ui.Fill).
		H(ui.Px(38)).
		Pad(ui.PadTRBL(0, 10, 0, 10)).
		Gap(8).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Bg(ColChrome).
		Body(func() {
			// Left cluster: brand emblem, live health dot, segmented tab switcher.
			ui.Row(c.KeyStr("hdr-left")).
				Gap(8).
				Align(ui.AlignStart, ui.AlignCenter).
				Shrink(1).
				Body(func() {
					RenderEtchMark(c.KeyStr("mark"), 16, ColIce)

					ui.Row(c.KeyStr("brand")).
						Gap(6).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							lblStyle := StyleLabel()
							lblStyle.Weight = 600
							ui.Text(c, "Etch", lblStyle).Fg(ColText).NoWrap(true)
							ui.Box(c.KeyStr("health-dot")).
								Size(ui.Px(7), ui.Px(7)).
								Radius(4).
								Bg(healthCol)
						})

					renderSegmented(c.KeyStr("tabs"), st.ActiveTab, workbenchTabs, tabLabel, nil, "devtools-tabs", "Workbench tabs", func(t TabID) {
						switch t {
						case TabElements:
							_ = st.RefreshTree()
						case TabPerf:
							_ = st.RefreshPerf()
						case TabControls:
							_ = st.RefreshControls()
							_ = st.RefreshAudits()
						case TabVault:
							_ = st.RefreshVault()
						}
					})
				})

			// Right cluster: clickable audit pills, picker toggle, refresh, 3-way mount switcher.
			ui.Row(c.KeyStr("hdr-right")).
				Gap(6).
				Align(ui.AlignEnd, ui.AlignCenter).
				Body(func() {
					// Audit-layout health pill.
					layoutLabel := "Layout OK"
					layoutFg := ColEmerald
					layoutBg := ColEmeraldFill
					if n := len(auditLayout.Issues); n > 0 {
						layoutLabel = fmt.Sprintf("Layout %d", n)
						layoutFg = ColCoral
						layoutBg = ColCoralFill
					}
					devPillButton(c.KeyStr("audit-layout"), layoutLabel, layoutFg, layoutBg, false, "devtools-audit-layout-pill", func() {
						st.ActiveTab.Set(TabElements)
						st.ActiveLens.Set(LensL2)
						if len(auditLayout.Issues) > 0 && auditLayout.Issues[0].NodeID != 0 {
							st.SelectNode(auditLayout.Issues[0].NodeID)
						}
						_ = st.RefreshAudits()
					})

					// Audit-idle health pill.
					idleLabel := "Idle"
					idleFg := ColEmerald
					idleBg := ColEmeraldFill
					if !auditIdle.Idle {
						blockers := len(auditIdle.Blockers)
						if blockers == 0 {
							blockers = auditIdle.ActiveMotions + auditIdle.PendingScopes
						}
						idleLabel = fmt.Sprintf("Ticking %d", max(blockers, 1))
						idleFg = ColAmber
						idleBg = ColAmberFill
					}
					devPillButton(c.KeyStr("audit-idle"), idleLabel, idleFg, idleBg, false, "devtools-audit-idle-pill", func() {
						st.ActiveTab.Set(TabControls)
						_ = st.RefreshAudits()
						_ = st.RefreshControls()
					})

					// Picker crosshair toggle button.
					pickFg := ColTextMuted
					pickBg := ColWell
					if pickerOn {
						pickFg = ColIce
						pickBg = ColIceFill
					}
					devPillButton(c.KeyStr("picker"), "⊕ Pick", pickFg, pickBg, pickerOn, "devtools-picker-btn", func() {
						st.TogglePicker()
					})

					// Refresh button.
					devPillButton(c.KeyStr("refresh"), "↻", ColTextMuted, ColWell, false, "devtools-refresh-btn", func() {
						st.RefreshAll()
					})

					// 3-way Mount Switcher gating Outside via Capabilities.AttachedPanel.
					mountState := ui.Use(c.KeyStr("mount-mode-state"), func() *ui.State[ctl.MountMode] {
						return ui.NewState(curMount.Mode)
					})
					if curMount.Mode != "" && mountState.Peek() != curMount.Mode {
						mountState.Set(curMount.Mode)
					}
					renderSegmented(c.KeyStr("mount"), mountState, mountModes, mountLabel,
						func(m ctl.MountMode) bool {
							return m == ctl.MountAttachedPanel && !caps.AttachedPanel
						},
						"devtools-mount-switcher", "Mount mode",
						func(m ctl.MountMode) {
							_ = st.RequestMount(ctl.MountConfig{
								Mode:   m,
								Edge:   curMount.Edge,
								Open:   true,
								Width:  curMount.Width,
								Height: curMount.Height,
							})
						},
					)
				})
		})
}

func renderErrorStrip(c *ui.Ctx, st *Store, errMsg string) {
	ui.Row(c.KeyStr("err-strip")).
		W(ui.Fill).
		H(ui.Px(24)).
		Pad(ui.PadTRBL(0, 10, 0, 10)).
		Gap(8).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Bg(ColCoralFill).
		Body(func() {
			ui.Text(c, errMsg, StyleMonoSmall()).
				Fg(ColCoral).
				MaxLines(1).
				Truncate(ui.TruncateEnd).
				NoWrap(true).
				Shrink(1)
			devPillButton(c.KeyStr("dismiss-err"), "Dismiss", ColCoral, ColWell, false, "devtools-dismiss-err", func() {
				st.mu.Lock()
				st.LastError = ""
				st.mu.Unlock()
				st.bump()
			})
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
			H(ui.Px(26)).
			PadAll(2).
			Gap(2).
			Radius(6).
			Bg(ColWell).
			Border(ui.Border{Width: 1, Color: ColHairline}).
			Align(ui.AlignStart, ui.AlignCenter)

		parts.Indicator.
			Bg(ColActive).
			Radius(4).
			Border(ui.Border{Width: 1, Color: ColBorder})

		parts.RenderItems(func(c *ui.Ctx, h ui.Handle, item T, st nav.SegmentedItemState) {
			fg := ColTextMuted
			if st.Disabled {
				fg = ColTextDim
			} else if st.Selected {
				fg = ColIce
			}
			h.H(ui.Px(20)).
				Pad(ui.PadTRBL(0, 8, 0, 8)).
				Radius(4).
				Align(ui.AlignCenter, ui.AlignCenter).
				Body(func() {
					ui.Text(c, labelFn(item), StyleLabel()).Fg(fg).NoWrap(true)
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
		H(ui.Px(24)).
		Pad(ui.PadTRBL(0, 8, 0, 8)).
		Radius(5).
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

func devCopyClipboard(text string) {
	defer func() { _ = recover() }()
	clipboard.Clipboard.WriteText(text)
}
