package devtools

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type scrubSyncMem struct {
	val     *ui.State[float64]
	lastExt float64
	inited  bool
}

func renderComputedSubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	nodeID := uint64(node.ID)

	st.mu.RLock()
	activeOverrides := st.Overrides.Active
	st.mu.RUnlock()

	var nodePatch *ctl.NodeOverridePatch
	for i := range activeOverrides {
		if activeOverrides[i].NodeID == nodeID {
			p := activeOverrides[i]
			nodePatch = &p
			break
		}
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

	ui.Col(c.KeyStr("computed-root")).
		W(ui.Fill).
		Gap(5).
		Align(ui.AlignCenter, ui.AlignStart).
		Body(func() {
			// Clean 216x108 concentric box model without -/+ stepper clutter.
			ui.Col(c.KeyStr("bm-padding-box")).
				Size(ui.Px(216), ui.Px(108)).
				Pad(ui.PadTRBL(3, 6, 3, 6)).
				Gap(2).
				Radius(4).
				Bg(ColEmeraldFill).
				Border(ui.Border{Width: 1, Color: ColEmerald.WithAlpha(0.55), Style: ui.BorderDashed}).
				Align(ui.AlignCenter, ui.AlignSpaceBetween).
				Body(func() {
					// Top edge: label + top padding.
					ui.Row(c.KeyStr("bm-pad-top-row")).
						W(ui.Fill).
						H(ui.Px(18)).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							ui.Text(c, "padding", StyleMonoSmall()).Fg(ColEmerald).NoWrap(true)
							renderInlineScrubToken(c.KeyStr("pad-top"), float64(effPad[0]), 32, ColEmerald, "Pad Top", "devtools-computed-pad-top", 0, 512, 1, 0, true, func(v float64) {
								pad := effPad
								pad[0] = float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
							})
							ui.Spacer(c.KeyStr("pad-top-bal")).Size(ui.Px(42), ui.Px(12))
						})

					// Middle row: left padding | content core | right padding.
					ui.Row(c.KeyStr("bm-mid-row")).
						W(ui.Fill).
						H(ui.Flex(1)).
						Gap(4).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							renderInlineScrubToken(c.KeyStr("pad-left"), float64(effPad[3]), 32, ColEmerald, "Pad Left", "devtools-computed-pad-left", 0, 512, 1, 0, true, func(v float64) {
								pad := effPad
								pad[3] = float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
							})

							ui.Row(c.KeyStr("bm-content-core")).
								W(ui.Flex(1)).
								H(ui.Fill).
								Gap(2).
								Radius(3).
								Bg(ColWell).
								Border(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.7)}).
								Align(ui.AlignCenter, ui.AlignCenter).
								Body(func() {
									renderInlineScrubToken(c.KeyStr("box-w"), effW, 42, ColIce, "Content Width", "devtools-computed-w", 0, 4096, 1, 0, false, func(v float64) {
										w := float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, W: &w})
									})
									ui.Text(c, "×", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
									renderInlineScrubToken(c.KeyStr("box-h"), effH, 42, ColIce, "Content Height", "devtools-computed-h", 0, 4096, 1, 0, false, func(v float64) {
										h := float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, H: &h})
									})
								})

							renderInlineScrubToken(c.KeyStr("pad-right"), float64(effPad[1]), 32, ColEmerald, "Pad Right", "devtools-computed-pad-right", 0, 512, 1, 0, true, func(v float64) {
								pad := effPad
								pad[1] = float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
							})
						})

					// Bottom edge: bottom padding.
					ui.Row(c.KeyStr("bm-pad-bot-row")).
						W(ui.Fill).
						H(ui.Px(18)).
						Align(ui.AlignCenter, ui.AlignCenter).
						Body(func() {
							renderInlineScrubToken(c.KeyStr("pad-bottom"), float64(effPad[2]), 32, ColEmerald, "Pad Bottom", "devtools-computed-pad-bottom", 0, 512, 1, 0, true, func(v float64) {
								pad := effPad
								pad[2] = float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
							})
						})
				})

			// Dense computed telemetry rows.
			ui.Col(c.KeyStr("computed-tele")).
				W(ui.Fill).
				Pad(ui.PadTRBL(5, 7, 5, 7)).
				Gap(1).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Body(func() {
					renderPropKV(c.KeyStr("ct-orig"), "origin", fmt.Sprintf("(%.0f, %.0f)", node.Bounds.X, node.Bounds.Y), ColNum)
					renderPropKV(c.KeyStr("ct-kids"), "children", fmt.Sprintf("%d", node.ChildCount), ColNum)
					if node.FlexDir != "" || node.MainAlign != "" || node.CrossAlign != "" {
						alignStr := fmt.Sprintf("%s · %s · %s", nonEmptyOr(node.FlexDir, "none"), nonEmptyOr(node.MainAlign, "start"), nonEmptyOr(node.CrossAlign, "start"))
						renderPropKV(c.KeyStr("ct-align"), "align", alignStr, ColAttr)
					}
					if node.Kind == "Scroll" || node.ContentW > 0 || node.ContentH > 0 {
						renderPropKV(c.KeyStr("ct-scroll"), "scroll", fmt.Sprintf("(%.0f, %.0f) / %.0f×%.0f", node.ScrollX, node.ScrollY, node.ContentW, node.ContentH), ColOrange)
					}
					renderPropKV(c.KeyStr("ct-clip"), "clip", nonEmptyOr(node.Clip, "none"), ColAmber)
					renderPropKV(c.KeyStr("ct-rad"), "radius", formatRadiiReadout(node.Radius), ColNum)
					if node.Role != "" || node.Label != "" {
						renderPropKV(c.KeyStr("ct-a11y"), "a11y", fmt.Sprintf("%s · %q", nonEmptyOr(node.Role, "—"), nonEmptyOr(node.Label, node.Text)), ColIce)
					}
				})
		})
}

func renderPropsSubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	nodeID := uint64(node.ID)

	st.mu.RLock()
	activeOverrides := st.Overrides.Active
	st.mu.RUnlock()

	var dirty bool
	for i := range activeOverrides {
		if activeOverrides[i].NodeID == nodeID {
			dirty = true
			break
		}
	}

	ui.Col(c.KeyStr("props-root")).
		W(ui.Fill).
		Gap(6).
		Body(func() {
			ui.Col(c.KeyStr("props-id")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(2).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Body(func() {
					renderPropKV(c.KeyStr("p-id"), "id", fmt.Sprintf("#%d", node.ID), ColIce)
					renderPropKV(c.KeyStr("p-kind"), "kind", node.Kind, KindColor(node.Kind))
					if node.TestID != "" {
						renderPropKV(c.KeyStr("p-tid"), "testID", fmt.Sprintf("%q", node.TestID), ColStr)
					}
					renderPropKV(c.KeyStr("p-parent"), "parent", fmt.Sprintf("#%d", node.Parent), ColTextMuted)
					if node.Role != "" {
						renderPropKV(c.KeyStr("p-role"), "role", node.Role, ColAttr)
					}
					if lbl := nonEmptyOr(node.Label, node.Text); lbl != "" {
						renderPropKV(c.KeyStr("p-lbl"), "label", fmt.Sprintf("%q", lbl), ColStr)
					}
					if node.Callsite != "" {
						renderPropKV(c.KeyStr("p-callsite"), "callsite", node.Callsite, ColAmber)
					}
					callsitesOn := st != nil && st.CallsitesEnabled != nil && st.CallsitesEnabled.Get(c)
					ui.Row(c.KeyStr("p-cs-row")).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
						ui.Text(c, "callsites", StyleMonoSmall()).Fg(ColTextMuted)
						btnLbl := "Enable Callsites"
						if callsitesOn {
							btnLbl = "Disable Callsites"
						}
						DevButton(c.KeyStr("p-cs-toggle"), btnLbl, BtnQuiet, DevButtonOpts{
							Compact:   true,
							TestID:    "devtools-callsites-toggle",
							AriaLabel: btnLbl,
						}, func() {
							_ = st.ToggleCallsites(!callsitesOn)
						})
					})
				})

			ui.Col(c.KeyStr("props-scope")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(2).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Body(func() {
					renderPropKV(c.KeyStr("p-sc"), "scopeID", fmt.Sprintf("S%d", node.ScopeID), ColAmber)
					renderPropKV(c.KeyStr("p-reb"), "rebuilds", fmt.Sprintf("%d", node.RebuildCount), ColNum)
					renderPropKV(c.KeyStr("p-vis"), "visible", fmt.Sprintf("%t", node.Visible), ColKeyword)
					if node.FlexDir != "" {
						renderPropKV(c.KeyStr("p-fd"), "flexDir", node.FlexDir, ColAttr)
					}
					if node.MainAlign != "" {
						renderPropKV(c.KeyStr("p-ma"), "mainAlign", node.MainAlign, ColText)
					}
					if node.CrossAlign != "" {
						renderPropKV(c.KeyStr("p-ca"), "crossAlign", node.CrossAlign, ColText)
					}
					if node.ActiveTasks > 0 {
						renderPropKV(c.KeyStr("p-at"), "activeTasks", fmt.Sprintf("%d", node.ActiveTasks), ColIce)
					}
				})

			if activeTasks, histTasks := st.TasksForScope(node.ScopeID); len(activeTasks) > 0 || len(histTasks) > 0 {
				ui.Col(c.KeyStr("props-tasks")).
					W(ui.Fill).
					Pad(ui.PadAll(8)).
					Gap(4).
					Radius(4).
					Bg(ColRuleBg).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					Body(func() {
						ui.Row(c.KeyStr("pt-hdr")).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
							ui.Text(c, fmt.Sprintf("SCOPE TASKS (S%d)", node.ScopeID), StyleSection()).Fg(ColTextMuted).NoWrap(true)
							DevButton(c.KeyStr("pt-xray"), "Tasks X-Ray →", BtnQuiet, DevButtonOpts{
								Compact:   true,
								TestID:    "devtools-props-open-tasks",
								AriaLabel: "Open Tasks X-Ray sub-view",
							}, func() {
								st.JumpToTasks()
							})
						})
						for i, ti := range activeTasks {
							col := ColEmerald
							lbl := "RUN"
							if ti.LeakSuspect {
								col = ColCoral
								lbl = "LEAK?"
							} else if ti.Status == "canceling" {
								col = ColAmber
								lbl = "CANCEL"
							}
							detail := fmt.Sprintf("%s %q %.0fms", lbl, ti.Key, ti.AgeMS)
							if ti.Restarts > 0 {
								detail += fmt.Sprintf(" ×%d", ti.Restarts)
							}
							renderPropKV(c.KeyInt(i), fmt.Sprintf("T%d", ti.ID), detail, col)
						}
						maxHist := min(len(histTasks), 3)
						for i := range maxHist {
							ti := histTasks[i]
							col := ColTextMuted
							lbl := ti.Status
							if ti.CancelReason != "" {
								lbl += ":" + ti.CancelReason
							}
							renderPropKV(c.KeyInt(1000+i), fmt.Sprintf("T%d", ti.ID), fmt.Sprintf("%s %q %.1fms", lbl, ti.Key, ti.DurationMS), col)
						}
					})
			}

			if dirty {
				ui.Row(c.KeyStr("props-act")).W(ui.Fill).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
					DevButton(c.KeyStr("reset-node"), "Reset Node Overrides", BtnDanger, DevButtonOpts{
						Icon:      icon.RotateCcw,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-reset-node",
						AriaLabel: "Reset node overrides",
					}, func() {
						_ = st.ClearNodeOverride(nodeID)
					})
				})
			}
		})
}

func renderL0SubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	st.mu.RLock()
	activeCap := st.ActiveCapture
	st.mu.RUnlock()

	var matchedLayer *ctl.LayerSummary
	for i := range activeCap.Layers {
		if activeCap.Layers[i].ID == node.LayerID && node.LayerID != 0 {
			l := activeCap.Layers[i]
			matchedLayer = &l
			break
		}
	}

	var matchedBatches []ctl.BatchSummary
	if node.LayerID != 0 {
		for _, b := range activeCap.Batches {
			if b.LayerID == node.LayerID {
				matchedBatches = append(matchedBatches, b)
			}
		}
	}

	ui.Col(c.KeyStr("l0-sub-root")).
		W(ui.Fill).
		Gap(6).
		Body(func() {
			ui.Col(c.KeyStr("l0-card")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(2).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Body(func() {
					layerStr := "inherited (L0)"
					if node.LayerID != 0 {
						layerStr = fmt.Sprintf("L%d", node.LayerID)
					}
					renderPropKV(c.KeyStr("l0-lid"), "layerID", layerStr, ColOrange)
					if activeCap.CaptureID != 0 {
						renderPropKV(c.KeyStr("l0-cap"), "capture", fmt.Sprintf("#%d (%d prims / %d batches)", activeCap.CaptureID, activeCap.PrimCount, activeCap.BatchCount), ColEmerald)
					} else {
						renderPropKV(c.KeyStr("l0-cap"), "capture", "none", ColTextDim)
					}
					if matchedLayer != nil {
						renderPropKV(c.KeyStr("l0-prims"), "layerPrims", fmt.Sprintf("%d", matchedLayer.PrimCount), ColNum)
						renderPropKV(c.KeyStr("l0-clip"), "layerClip", nonEmptyOr(matchedLayer.Clip, "none"), ColAmber)
						renderPropKV(c.KeyStr("l0-op"), "layerAlpha", fmt.Sprintf("%.2f", matchedLayer.Opacity), ColNum)
					}
					if len(matchedBatches) > 0 {
						for i, b := range matchedBatches {
							if i >= 4 {
								break
							}
							desc := fmt.Sprintf("%s · %dp", b.Kind, b.PrimCount)
							if b.BreakReason != "" {
								desc += " · " + b.BreakReason
							}
							renderPropKV(c.KeyInt(i), fmt.Sprintf("batch#%d", b.Index), desc, ColBlue)
						}
					}
				})

			ui.Wrap(c.KeyStr("l0-acts")).
				W(ui.Fill).
				Gap(6).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					DevButton(c.KeyStr("open-perf"), "Perf X-Ray", BtnPrimary, DevButtonOpts{
						Icon:      icon.Activity,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-l0-open-perf",
						AriaLabel: "Open in Perf X-Ray",
					}, func() {
						st.ActiveTab.Set(TabPerf)
						_ = st.RefreshForTab(TabPerf)
					})
					DevButton(c.KeyStr("open-l1"), "L1 Runtime", BtnSecondary, DevButtonOpts{
						Icon:      icon.Cpu,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-l0-open-l1",
						AriaLabel: "Open L1 Runtime tab",
					}, func() {
						st.JumpToL1()
					})
					if node.LayerID != 0 {
						lid := node.LayerID
						DevButton(c.KeyStr("view-layer"), fmt.Sprintf("Filter L%d", lid), BtnToggle, DevButtonOpts{
							Icon:      icon.Layers,
							HasIcon:   true,
							Compact:   true,
							Active:    true,
							Accent:    ColOrange,
							Fill:      ColAmberFill,
							TestID:    "devtools-insp-layer-btn",
							AriaLabel: fmt.Sprintf("Filter Layer L%d", lid),
						}, func() {
							st.JumpToLayer(lid)
						})
					}
				})
		})
}

func renderPropKV(c *ui.Ctx, key, val string, valCol ui.Color) {
	ui.Row(c).
		W(ui.Fill).
		H(ui.Px(16)).
		Gap(6).
		Align(ui.AlignStart, ui.AlignCenter).
		Body(func() {
			ui.RichText(c.KeyStr("kv"),
				ui.TextSpan{Text: key + ": ", Color: ColAttr},
				ui.TextSpan{Text: val + ";", Color: valCol},
			).
				TextStyle(StyleMonoSmall()).
				NoWrap(true).
				Truncate(ui.TruncateEnd).
				Shrink(1).
				MinW(ui.Px(0))
		})
}

func renderInlineScrubToken(
	c *ui.Ctx,
	extVal float64,
	width float32,
	accent ui.Color,
	label, testID string,
	minVal, maxVal, step float64,
	precision int,
	dashZero bool,
	onChange func(float64),
) ui.Handle {
	mem := ui.Use(c.KeyStr("mem-"+testID), func() *scrubSyncMem {
		return &scrubSyncMem{
			val:     ui.NewState(extVal),
			lastExt: extVal,
			inited:  true,
		}
	})
	if !mem.inited || math.Abs(extVal-mem.lastExt) > 1e-4 {
		mem.lastExt = extVal
		mem.inited = true
		mem.val.Set(extVal)
	}

	opts := edit.NumberInputOpts{
		Min:              minVal,
		Max:              maxVal,
		HasMin:           true,
		HasMax:           maxVal > minVal,
		Step:             step,
		LargeStep:        step * 10,
		Precision:        precision,
		HasPrecision:     true,
		AllowWheel:       true,
		AllowScrub:       true,
		ScrubSensitivity: 3,
		Style:            StyleMonoSmall(),
		TextColor:        &accent,
		Label:            label,
		TestID:           testID,
		OnChange: func(v float64) {
			mem.lastExt = v
			if onChange != nil {
				onChange(v)
			}
		},
	}
	if dashZero {
		opts.Format = func(v float64) string {
			if math.Abs(v) < 1e-6 {
				return "-"
			}
			return strconv.FormatFloat(v, 'f', precision, 64)
		}
		opts.Parse = func(s string) (float64, bool) {
			s = strings.TrimSpace(s)
			if s == "-" || s == "" {
				return 0, true
			}
			v, err := strconv.ParseFloat(s, 64)
			return v, err == nil
		}
	}

	return edit.NumberInput(c.KeyStr("num-"+testID), mem.val, func(c *ui.Ctx, parts edit.NumberInputParts) {
		borderCol := ColHairline
		if parts.Scrubbing {
			borderCol = accent
		}
		parts.Root.
			Size(ui.Px(width), ui.Px(17)).
			Radius(2).
			Bg(ColWell.WithAlpha(0.6)).
			Border(ui.Border{Width: 1, Color: borderCol}).
			Gap(1).
			Pad(ui.PadTRBL(0, 2, 0, 2)).
			Align(ui.AlignStart, ui.AlignCenter)

		parts.DecrementBtn.Collapsed()
		parts.IncrementBtn.Collapsed()

		parts.ScrubHandle.
			Size(ui.Px(6), ui.Px(14)).
			Cursor(input.CursorResizeEW).
			Align(ui.AlignCenter, ui.AlignCenter).
			Body(func() {
				ui.Box(c.KeyStr("grip")).Size(ui.Px(2), ui.Px(8)).Radius(1).Bg(accent.WithAlpha(0.45))
			})

		parts.Input.
			W(ui.Flex(1)).
			H(ui.Px(16)).
			Align(ui.AlignStart, ui.AlignCenter)
	}, opts)
}

func formatRadiiReadout(r [4]float32) string {
	if r[0] == r[1] && r[0] == r[2] && r[0] == r[3] {
		return fmt.Sprintf("%.0f", r[0])
	}
	return fmt.Sprintf("%.0f %.0f %.0f %.0f", r[0], r[1], r[2], r[3])
}

func effectiveNodeOpacity(node ui.DevNodeInfo, patch *ctl.NodeOverridePatch) float32 {
	if patch != nil && patch.Opacity != nil {
		return *patch.Opacity
	}
	if node.Opacity > 0 {
		return node.Opacity
	}
	return 1
}

func nonEmptyOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
