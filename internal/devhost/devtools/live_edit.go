package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type colorSyncMem struct {
	state  *ui.State[ui.Color]
	lastID uint64
	lastBg string
}

type livePaletteEntry struct {
	name string
	hex  string
	col  ui.Color
}

var quickBgPalette = []livePaletteEntry{
	{name: "Plate", hex: "#141519ff", col: ColPlate},
	{name: "Chrome", hex: "#1a1c22ff", col: ColChrome},
	{name: "Ice", hex: "#38bdf8ff", col: ColIce},
	{name: "Emerald", hex: "#34d399ff", col: ColEmerald},
	{name: "Amber", hex: "#fbbf24ff", col: ColAmber},
	{name: "Coral", hex: "#f87171ff", col: ColCoral},
	{name: "Violet", hex: "#a78bfaff", col: ColViolet},
}

func renderLiveEditSection(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	nodeID := uint64(node.ID)

	st.mu.RLock()
	overrides := st.Overrides
	tokens := st.Tokens
	st.mu.RUnlock()

	var nodePatch *ctl.NodeOverridePatch
	for i := range overrides.Active {
		if overrides.Active[i].NodeID == nodeID {
			p := overrides.Active[i]
			nodePatch = &p
			break
		}
	}

	pickerOpen := ui.Use(c.KeyStr("picker-open"), func() *ui.State[bool] { return ui.NewState(false) })
	tokenTarget := ui.Use(c.KeyStr("tok-target"), func() *ui.State[string] { return ui.NewState("") })
	copiedFlag := ui.Use(c.KeyStr("copied-flag"), func() *ui.State[bool] { return ui.NewState(false) })

	isPickerOpen := pickerOpen.Get(c)
	curTokenTarget := tokenTarget.Get(c)
	isCopied := copiedFlag.Get(c)

	curBgHex := node.BgHex
	if nodePatch != nil && nodePatch.Bg != nil {
		curBgHex = *nodePatch.Bg
	}
	curColor := ColChrome
	if parsed, ok := ui.ParseHexColor(curBgHex); ok {
		curColor = parsed
	}
	colMem := ui.Use(c.KeyStr("bg-color-mem"), func() *colorSyncMem {
		return &colorSyncMem{
			state:  ui.NewState(curColor),
			lastID: nodeID,
			lastBg: curBgHex,
		}
	})
	if colMem.lastID != nodeID || (curTokenTarget == "" && colMem.lastBg != curBgHex) {
		colMem.lastID = nodeID
		colMem.lastBg = curBgHex
		colMem.state.Set(curColor)
	}

	isHidden := !node.Visible
	if nodePatch != nil && nodePatch.Hidden != nil {
		isHidden = *nodePatch.Hidden
	}

	effOpacity := effectiveNodeOpacity(node, nodePatch)
	effRadius := node.Radius[0]
	if nodePatch != nil && nodePatch.Radius != nil {
		effRadius = *nodePatch.Radius
	}
	effGap := node.Gap
	if nodePatch != nil && nodePatch.Gap != nil {
		effGap = *nodePatch.Gap
	}
	effW := node.Bounds.W
	if nodePatch != nil && nodePatch.W != nil {
		effW = float64(*nodePatch.W)
	}
	effH := node.Bounds.H
	if nodePatch != nil && nodePatch.H != nil {
		effH = float64(*nodePatch.H)
	}

	ui.Col(c.KeyStr("live-edit-card")).
		W(ui.Fill).
		Radius(6).
		Bg(ColChrome).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Body(func() {
			SectionHeader(c.KeyStr("le-hdr"), "LIVE EDIT & TOKENS", func() {
				if nodePatch != nil {
					devPillButton(c.KeyStr("reset-node"), "Reset Node", ColAmber, ColAmberFill, false, "devtools-reset-node", func() {
						_ = st.ClearNodeOverride(nodeID)
					})
				}
			})
			HairlineH(c.KeyStr("le-sep"))

			ui.Col(c.KeyStr("le-body")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(8).
				Body(func() {
					// Scrubbable numeric properties + Hidden eye toggle.
					ui.Wrap(c.KeyStr("le-props")).
						W(ui.Fill).
						Gap(8).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							renderPropScrub(c.KeyStr("p-w"), "W", effW, 54, ColIce, "Edit Width", "devtools-edit-w", 0, 4096, 1, 0, func(v float64) {
								w := float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, W: &w})
							})
							renderPropScrub(c.KeyStr("p-h"), "H", effH, 54, ColIce, "Edit Height", "devtools-edit-h", 0, 4096, 1, 0, func(v float64) {
								h := float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, H: &h})
							})
							renderPropScrub(c.KeyStr("p-gap"), "Gap", float64(effGap), 48, ColViolet, "Edit Gap", "devtools-edit-gap", 0, 256, 1, 0, func(v float64) {
								g := float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Gap: &g})
							})
							renderPropScrub(c.KeyStr("p-rad"), "Rad", float64(effRadius), 48, ColEmerald, "Edit Radius", "devtools-edit-radius", 0, 256, 1, 0, func(v float64) {
								r := float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Radius: &r})
							})
							renderPropScrub(c.KeyStr("p-op"), "α", float64(effOpacity), 52, ColAmber, "Edit Opacity", "devtools-edit-opacity", 0, 1, 0.05, 2, func(v float64) {
								op := float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Opacity: &op})
							})

							visLabel := "👁 Visible"
							visFg, visBg := ColEmerald, ColEmeraldFill
							if isHidden {
								visLabel = "🚫 Hidden"
								visFg, visBg = ColCoral, ColCoralFill
							}
							devPillButton(c.KeyStr("vis-toggle"), visLabel, visFg, visBg, isHidden, "devtools-edit-hidden", func() {
								next := !isHidden
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Hidden: &next})
							})
						})

					// Background color swatch + quick palette + ColorPicker toggle.
					ui.Wrap(c.KeyStr("le-bg-row")).
						W(ui.Fill).
						Gap(6).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							ui.Text(c, "Bg", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)

							ui.Box(c.KeyStr("bg-swatch")).
								Size(ui.Px(20), ui.Px(20)).
								Radius(4).
								Bg(curColor).
								Border(ui.Border{Width: 1, Color: ColBorderHi}).
								Cursor(input.CursorPointer).
								OnClick(func(*ui.InputEvent) {
									tokenTarget.Set("")
									pickerOpen.Set(!isPickerOpen)
								})

							bgLabel := curBgHex
							if bgLabel == "" {
								bgLabel = "unset"
							}
							ui.Text(c, bgLabel, StyleMonoSmall()).Fg(ColText).NoWrap(true)

							for i, entry := range quickBgPalette {
								pe := entry
								ui.Box(c.KeyInt(i)).
									Size(ui.Px(14), ui.Px(14)).
									Radius(3).
									Bg(pe.col).
									Border(ui.Border{Width: 1, Color: ColBorder}).
									Cursor(input.CursorPointer).
									OnClick(func(*ui.InputEvent) {
										hex := pe.hex
										if curTokenTarget != "" {
											_ = st.ApplyColorToken(curTokenTarget, hex)
										} else {
											_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Bg: &hex})
										}
										colMem.state.Set(pe.col)
									})
							}

							pickBtnLbl := "ColorPicker ▾"
							if isPickerOpen {
								pickBtnLbl = "ColorPicker ▴"
							}
							devPillButton(c.KeyStr("bg-picker-btn"), pickBtnLbl, ColIce, ColWell, isPickerOpen, "devtools-bg-picker-toggle", func() {
								tokenTarget.Set("")
								pickerOpen.Set(!isPickerOpen)
							})
						})

					if isPickerOpen {
						ui.Col(c.KeyStr("picker-popover")).
							W(ui.Fill).
							Pad(ui.PadAll(8)).
							Gap(6).
							Radius(5).
							Bg(ColWell).
							Border(ui.Border{Width: 1, Color: ColBorder}).
							Body(func() {
								targetLbl := fmt.Sprintf("Target: Node #%d Bg", nodeID)
								if curTokenTarget != "" {
									targetLbl = fmt.Sprintf("Target: DevColor %q", curTokenTarget)
								}
								ui.Row(c.KeyStr("pk-hdr")).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
									ui.Text(c, targetLbl, StyleMonoSmall()).Fg(ColIce).NoWrap(true)
									devPillButton(c.KeyStr("pk-close"), "Close", ColTextMuted, ColChrome, false, "devtools-bg-picker-close", func() {
										pickerOpen.Set(false)
									})
								})

								control.ColorPicker(c.KeyStr("bg-picker"), colMem.state, func(c *ui.Ctx, parts control.ColorPickerParts) {
									parts.Root.W(ui.Fill).Gap(6)
									parts.SVPlane.Size(ui.Px(200), ui.Px(76)).Radius(4)
									parts.HueBar.Size(ui.Px(200), ui.Px(12)).Radius(4)
									parts.AlphaBar.Size(ui.Px(200), ui.Px(12)).Radius(4)
								}, control.ColorPickerOpts{
									ShowAlpha: true,
									Label:     "Live edit background color",
									TestID:    "devtools-color-picker",
									OnChange: func(col ui.Color) {
										hex := control.FormatHexRGBA(col)
										if curTokenTarget != "" {
											_ = st.ApplyColorToken(curTokenTarget, hex)
										} else {
											_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Bg: &hex})
										}
									},
								})
							})
					}

					// Named DevColor & DevFloat hot-patch tokens.
					if len(tokens.Colors) > 0 || len(tokens.Floats) > 0 {
						ui.Col(c.KeyStr("tokens-box")).
							W(ui.Fill).
							Pad(ui.PadAll(6)).
							Gap(6).
							Radius(5).
							Bg(ColWell).
							Border(ui.Border{Width: 1, Color: ColHairline}).
							Body(func() {
								ui.Text(c, "DEV TOKENS", StyleSection()).Fg(ColTextDim).NoWrap(true)
								ui.Wrap(c.KeyStr("tokens-wrap")).W(ui.Fill).Gap(6).Body(func() {
									for i, cname := range tokens.Colors {
										name := cname
										activeTok := curTokenTarget == name
										devPillButton(c.KeyInt(2000+i), "◆ "+name, ColIce, ColChrome, activeTok, "devtools-token-color-"+name, func() {
											tokenTarget.Set(name)
											pickerOpen.Set(true)
										})
									}
									for i, fname := range tokens.Floats {
										name := fname
										tokVal := ui.Use(c.KeyInt(3000+i), func() *ui.State[float64] {
											return ui.NewState[float64](8)
										})
										ui.Row(c.KeyInt(4000+i)).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
											ui.Text(c, name, StyleMonoSmall()).Fg(ColViolet).NoWrap(true)
											renderScrubChip(c.KeyStr("ftok"), tokVal.Peek(), 48, ColViolet, "Token "+name, "devtools-token-float-"+name, -512, 1024, 1, 1, func(v float64) {
												tokVal.Set(v)
												_ = st.ApplyFloatToken(name, float32(v))
											})
										})
									}
								})
							})
					}

					// Recessed Go Modifier Snippet card with Copy & Reset buttons.
					renderGoSnippetCard(c, st, overrides.GoSnippet, isCopied, func() {
						if strings.TrimSpace(overrides.GoSnippet) != "" {
							devCopyClipboard(overrides.GoSnippet)
							copiedFlag.Set(true)
						}
					})
				})
		})
}

func renderPropScrub(
	c *ui.Ctx,
	label string,
	val float64,
	width float32,
	accent ui.Color,
	ariaLabel, testID string,
	minVal, maxVal, step float64,
	precision int,
	onChange func(float64),
) {
	ui.Row(c).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
		ui.Text(c, label, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
		renderScrubChip(c.KeyStr("in"), val, width, accent, ariaLabel, testID, minVal, maxVal, step, precision, onChange)
	})
}

func renderGoSnippetCard(c *ui.Ctx, st *Store, snippet string, copied bool, onCopy func()) {
	display := strings.TrimSpace(snippet)
	placeholder := display == ""
	if placeholder {
		display = "// Adjust Box Model or Live Edit controls to emit Go modifiers"
	}

	ui.Col(c.KeyStr("snippet-card")).
		W(ui.Fill).
		Radius(5).
		Bg(ColWell).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Body(func() {
			ui.Row(c.KeyStr("snip-hdr")).
				W(ui.Fill).
				H(ui.Px(26)).
				Pad(ui.PadTRBL(0, 8, 0, 8)).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Bg(ColPlate).
				Body(func() {
					ui.Text(c, "GO MODIFIER SNIPPET", StyleSection()).Fg(ColTextMuted).NoWrap(true)
					ui.Row(c.KeyStr("snip-acts")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
						copyLbl := "Copy"
						copyFg := ColIce
						if copied {
							copyLbl = "Copied"
							copyFg = ColEmerald
						}
						devPillButton(c.KeyStr("copy-btn"), copyLbl, copyFg, ColWell, false, "devtools-snippet-copy", onCopy)
						devPillButton(c.KeyStr("reset-all-btn"), "Reset All", ColCoral, ColWell, false, "devtools-snippet-reset", func() {
							_ = st.ClearNodeOverride(0)
						})
					})
				})
			HairlineH(c.KeyStr("snip-sep"))
			ui.Box(c.KeyStr("snip-code")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Body(func() {
					fg := ColEmerald
					if placeholder {
						fg = ColTextDim
					}
					ui.Text(c, display, StyleMonoSmall()).Fg(fg)
				})
		})
}
