package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type colorSyncMem struct {
	state  *ui.State[ui.Color]
	lastID uint64
	lastBg string
}

func renderStylesSubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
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
	effPad := node.Pad
	if nodePatch != nil && nodePatch.Pad != nil {
		effPad = *nodePatch.Pad
	}
	effW := node.Bounds.W
	if nodePatch != nil && nodePatch.W != nil {
		effW = float64(*nodePatch.W)
	}
	effH := node.Bounds.H
	if nodePatch != nil && nodePatch.H != nil {
		effH = float64(*nodePatch.H)
	}

	ui.Col(c.KeyStr("styles-root")).
		W(ui.Fill).
		Gap(4).
		Body(func() {
			// On-demand top diff strip — rendered ONLY when active overrides exist.
			if len(overrides.Active) > 0 {
				ui.Row(c.KeyStr("diff-strip")).
					W(ui.Fill).
					H(ui.Px(24)).
					Pad(ui.PadTRBL(0, 8, 0, 8)).
					Gap(6).
					Radius(4).
					Bg(ColAmberFill).
					Border(ui.Border{Width: 1, Color: ColAmber.WithAlpha(0.35)}).
					Align(ui.AlignSpaceBetween, ui.AlignCenter).
					Body(func() {
						ui.Text(c, fmt.Sprintf("%d override(s)", len(overrides.Active)), StyleMonoSmall()).
							Fg(ColAmber).
							NoWrap(true).
							Shrink(1).
							MinW(ui.Px(0))
						ui.Row(c.KeyStr("diff-acts")).Gap(4).Shrink(0).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
							copyLbl := "Copy Go"
							copyIco := icon.Copy
							copyAccent := ColIce
							if isCopied {
								copyLbl = "Copied"
								copyIco = icon.Check
								copyAccent = ColEmerald
							}
							DevButton(c.KeyStr("copy-btn"), copyLbl, BtnToggle, DevButtonOpts{
								Icon:      copyIco,
								HasIcon:   true,
								Compact:   true,
								Active:    true,
								Accent:    copyAccent,
								Fill:      ColWell,
								TestID:    "devtools-snippet-copy",
								AriaLabel: "Copy Go override snippet",
							}, func() {
								if strings.TrimSpace(overrides.GoSnippet) != "" {
									devCopyClipboard(overrides.GoSnippet)
									copiedFlag.Set(true)
								}
							})
							DevButton(c.KeyStr("reset-all-btn"), "Reset", BtnDanger, DevButtonOpts{
								Icon:      icon.RotateCcw,
								HasIcon:   true,
								Compact:   true,
								TestID:    "devtools-snippet-reset",
								AriaLabel: "Reset all node overrides",
							}, func() {
								copiedFlag.Set(false)
								_ = st.ClearNodeOverride(0)
							})
						})
					})
			}

			// Monospace Chrome-style CSS/Etch rule block.
			ui.Col(c.KeyStr("rule-block")).
				W(ui.Fill).
				Pad(ui.PadTRBL(5, 7, 5, 7)).
				Gap(1).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Body(func() {
					// Selector header: Row#2 .hero-card {
					var selSpans [4]ui.TextSpan
					sn := 0
					selSpans[sn] = ui.TextSpan{Text: fmt.Sprintf("%s#%d", node.Kind, node.ID), Color: KindColor(node.Kind)}
					sn++
					if node.TestID != "" {
						selSpans[sn] = ui.TextSpan{Text: " ." + node.TestID, Color: ColIce}
						sn++
					}
					selSpans[sn] = ui.TextSpan{Text: " {", Color: ColTextDim}
					sn++
					ui.RichText(c.KeyStr("rule-sel"), selSpans[:sn]...).
						TextStyle(StyleMonoSmall()).
						NoWrap(true).
						Truncate(ui.TruncateEnd).
						W(ui.Fill)

					// size: W × H;
					renderRuleLine(c.KeyStr("ln-size"), "size", func() {
						renderInlineScrubToken(c.KeyStr("w"), effW, 44, ColNum, "Edit Width", "devtools-edit-w", 0, 4096, 1, 0, false, func(v float64) {
							w := float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, W: &w})
						})
						ui.Text(c, "×", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
						renderInlineScrubToken(c.KeyStr("h"), effH, 44, ColNum, "Edit Height", "devtools-edit-h", 0, 4096, 1, 0, false, func(v float64) {
							h := float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, H: &h})
						})
						ui.Text(c, ";", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
					})

					// pad: T R B L;
					renderRuleLine(c.KeyStr("ln-pad"), "pad", func() {
						renderInlineScrubToken(c.KeyStr("pt"), float64(effPad[0]), 32, ColEmerald, "Pad Top", "devtools-pad-top", 0, 512, 1, 0, false, func(v float64) {
							p := effPad
							p[0] = float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &p})
						})
						renderInlineScrubToken(c.KeyStr("pr"), float64(effPad[1]), 32, ColEmerald, "Pad Right", "devtools-pad-right", 0, 512, 1, 0, false, func(v float64) {
							p := effPad
							p[1] = float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &p})
						})
						renderInlineScrubToken(c.KeyStr("pb"), float64(effPad[2]), 32, ColEmerald, "Pad Bottom", "devtools-pad-bottom", 0, 512, 1, 0, false, func(v float64) {
							p := effPad
							p[2] = float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &p})
						})
						renderInlineScrubToken(c.KeyStr("pl"), float64(effPad[3]), 32, ColEmerald, "Pad Left", "devtools-pad-left", 0, 512, 1, 0, false, func(v float64) {
							p := effPad
							p[3] = float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &p})
						})
						ui.Text(c, ";", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
					})

					// gap: N;
					renderRuleLine(c.KeyStr("ln-gap"), "gap", func() {
						renderInlineScrubToken(c.KeyStr("gap"), float64(effGap), 40, ColViolet, "Edit Gap", "devtools-edit-gap", 0, 256, 1, 0, false, func(v float64) {
							g := float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Gap: &g})
						})
						ui.Text(c, ";", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
					})

					// flex: dir · mainAlign;
					if node.FlexDir != "" {
						renderRuleLine(c.KeyStr("ln-flex"), "flex", func() {
							flexVal := node.FlexDir
							if node.MainAlign != "" {
								flexVal += " · " + node.MainAlign
							}
							ui.Text(c, flexVal+";", StyleMonoSmall()).Fg(ColStr).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
						})
					}

					// radius: R;
					renderRuleLine(c.KeyStr("ln-rad"), "radius", func() {
						renderInlineScrubToken(c.KeyStr("rad"), float64(effRadius), 40, ColNum, "Edit Radius", "devtools-edit-radius", 0, 256, 1, 0, false, func(v float64) {
							r := float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Radius: &r})
						})
						ui.Text(c, ";", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
					})

					// opacity: 0.92;
					renderRuleLine(c.KeyStr("ln-op"), "opacity", func() {
						renderInlineScrubToken(c.KeyStr("op"), float64(effOpacity), 44, ColAmber, "Edit Opacity", "devtools-edit-opacity", 0, 1, 0.05, 2, false, func(v float64) {
							op := float32(v)
							_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Opacity: &op})
						})
						ui.Text(c, ";", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
					})

					// bg: [■] #1e293bff;
					renderRuleLine(c.KeyStr("ln-bg"), "bg", func() {
						bgLabel := curBgHex
						if bgLabel == "" {
							bgLabel = "unset"
						}
						ui.Row(c.KeyStr("bg-tok")).
							Gap(4).
							Align(ui.AlignStart, ui.AlignCenter).
							Cursor(input.CursorPointer).
							OnClick(func(*ui.InputEvent) {
								tokenTarget.Set("")
								pickerOpen.Set(!isPickerOpen)
							}).
							Access(ui.Access{
								Role:    input.RoleButton,
								Label:   "Background color " + bgLabel,
								TestID:  "devtools-bg-picker-toggle",
								Actions: input.ActionPress,
								OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
									if kind == input.AccessPress {
										tokenTarget.Set("")
										pickerOpen.Set(!isPickerOpen)
										return true
									}
									return false
								},
							}).
							Body(func() {
								ui.Box(c.KeyStr("sw")).
									Size(ui.Px(12), ui.Px(12)).
									Radius(2).
									Bg(curColor).
									Border(ui.Border{Width: 1, Color: ColBorderHi})
								ui.Text(c, bgLabel, StyleMonoSmall()).Fg(ColStr).NoWrap(true)
							})
						ui.Text(c, ";", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
					})

					// clip: rounded;
					renderRuleLine(c.KeyStr("ln-clip"), "clip", func() {
						ui.Text(c, nonEmptyOr(node.Clip, "none")+";", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
					})

					// visible: true | false;
					renderRuleLine(c.KeyStr("ln-vis"), "visible", func() {
						visStr := "true"
						visCol := ColEmerald
						if isHidden {
							visStr = "false"
							visCol = ColCoral
						}
						ui.Box(c.KeyStr("vis-tog")).
							H(ui.Px(16)).
							Pad(ui.PadTRBL(0, 4, 0, 4)).
							Radius(2).
							Bg(ColWell).
							Border(ui.Border{Width: 1, Color: ColHairline}).
							Align(ui.AlignCenter, ui.AlignCenter).
							Cursor(input.CursorPointer).
							OnClick(func(*ui.InputEvent) {
								next := !isHidden
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Hidden: &next})
							}).
							Access(ui.Access{
								Role:    input.RoleButton,
								Label:   "Toggle visibility",
								TestID:  "devtools-edit-hidden",
								Actions: input.ActionPress,
								OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
									if kind == input.AccessPress {
										next := !isHidden
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Hidden: &next})
										return true
									}
									return false
								},
							}).
							Body(func() {
								ui.Text(c, visStr, StyleMonoSmall()).Fg(visCol).NoWrap(true)
							})
						ui.Text(c, ";", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
					})

					ui.Text(c.KeyStr("rule-end"), "}", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
				})

			// Collapsible inline ColorPicker (never takes vertical space when closed).
			if isPickerOpen {
				ui.Col(c.KeyStr("picker-popover")).
					W(ui.Fill).
					Pad(ui.PadAll(8)).
					Gap(6).
					Radius(4).
					Bg(ColWell).
					Border(ui.Border{Width: 1, Color: ColBorder}).
					Body(func() {
						targetLbl := fmt.Sprintf("Node #%d bg", nodeID)
						if curTokenTarget != "" {
							targetLbl = fmt.Sprintf("DevColor %q", curTokenTarget)
						}
						ui.Row(c.KeyStr("pk-hdr")).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
							ui.Text(c, targetLbl, StyleMonoSmall()).Fg(ColIce).NoWrap(true).Shrink(1).MinW(ui.Px(0))
							DevIconButton(c.KeyStr("pk-close"), icon.Close, BtnQuiet, DevButtonOpts{
								Compact:   true,
								TestID:    "devtools-bg-picker-close",
								AriaLabel: "Close color picker",
							}, func() {
								pickerOpen.Set(false)
							}).Shrink(0)
						})

						control.ColorPicker(c.KeyStr("bg-picker"), colMem.state, func(c *ui.Ctx, parts control.ColorPickerParts) {
							parts.Root.W(ui.Fill).Gap(5)
							parts.SVPlane.W(ui.Fill).H(ui.Px(68)).Radius(3)
							parts.HueBar.W(ui.Fill).H(ui.Px(10)).Radius(3)
							parts.AlphaBar.W(ui.Fill).H(ui.Px(10)).Radius(3)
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

			// Optional compact Tokens inline override rows.
			if len(tokens.Colors) > 0 || len(tokens.Floats) > 0 {
				ui.Row(c.KeyStr("tokens-box")).
					W(ui.Fill).
					Pad(ui.PadTRBL(4, 7, 4, 7)).
					Gap(6).
					Radius(4).
					Bg(ColRuleBg).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					Align(ui.AlignStart, ui.AlignCenter).
					Body(func() {
						ui.Text(c, "TOKENS", StyleSection()).Fg(ColTextDim).NoWrap(true).Shrink(0)
						ui.Wrap(c.KeyStr("tokens-wrap")).W(ui.Flex(1)).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
							for i, cname := range tokens.Colors {
								name := cname
								activeTok := curTokenTarget == name
								DevButton(c.KeyInt(2000+i), cname, BtnToggle, DevButtonOpts{
									Compact:   true,
									Active:    activeTok,
									Accent:    ColIce,
									Fill:      ColIceFill,
									TestID:    "devtools-token-color-" + name,
									AriaLabel: "Edit color token " + name,
								}, func() {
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
									ui.Text(c, name+":", StyleMonoSmall()).Fg(ColAttr).NoWrap(true)
									renderInlineScrubToken(c.KeyStr("ftok"), tokVal.Peek(), 40, ColViolet, "Token "+name, "devtools-token-float-"+name, -512, 1024, 1, 1, false, func(v float64) {
										tokVal.Set(v)
										_ = st.ApplyFloatToken(name, float32(v))
									})
								})
							}
						})
					})
			}
		})
}

func renderRuleLine(c *ui.Ctx, prop string, body func()) {
	ui.Row(c).
		W(ui.Fill).
		H(ui.Hug).
		Pad(ui.PadTRBL(0, 0, 0, 8)).
		Gap(4).
		Align(ui.AlignStart, ui.AlignCenter).
		Body(func() {
			ui.Text(c.KeyStr("k"), prop+":", StyleMonoSmall()).
				W(ui.Px(52)).
				Fg(ColAttr).
				NoWrap(true).
				Shrink(0)
			ui.Wrap(c.KeyStr("v")).
				W(ui.Flex(1)).
				Gap(4).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(body)
		})
}
