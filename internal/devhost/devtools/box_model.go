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

	ui.Col(c).
		W(ui.Fill).
		Gap(5).
		Align(ui.AlignCenter, ui.AlignStart).
		Body(func() {
			// Clean 216x108 concentric box model without -/+ stepper clutter.
			ui.Col(c).
				Size(ui.Px(216), ui.Px(108)).
				Pad(ui.PadTRBL(3, 6, 3, 6)).
				Gap(2).
				Radius(4).
				Bg(ColEmeraldFill).
				Border(ui.Border{Width: 1, Color: ColEmerald.WithAlpha(0.55), Style: ui.BorderDashed}).
				Align(ui.AlignCenter, ui.AlignSpaceBetween).
				Body(func() {
					// Top edge: label + top padding.
					ui.Row(c).
						W(ui.Fill).
						H(ui.Px(18)).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							ui.Text(c, "padding", StyleMonoSmall()).Fg(ColEmerald).NoWrap(true)
							renderInlineScrubToken(c, float64(effPad[0]), 32, ColEmerald, "Pad Top", "devtools-computed-pad-top", 0, 512, 1, 0, true, func(v float64) {
								pad := effPad
								pad[0] = float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
							})
							ui.Spacer(c).Size(ui.Px(42), ui.Px(12))
						})

					// Middle row: left padding | content core | right padding.
					ui.Row(c).
						W(ui.Fill).
						H(ui.Flex(1)).
						Gap(4).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							renderInlineScrubToken(c, float64(effPad[3]), 32, ColEmerald, "Pad Left", "devtools-computed-pad-left", 0, 512, 1, 0, true, func(v float64) {
								pad := effPad
								pad[3] = float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
							})

							ui.Row(c).
								W(ui.Flex(1)).
								H(ui.Fill).
								Gap(2).
								Radius(3).
								Bg(ColWell).
								Border(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.7)}).
								Align(ui.AlignCenter, ui.AlignCenter).
								Body(func() {
									renderInlineScrubToken(c, effW, 42, ColIce, "Content Width", "devtools-computed-w", 0, 4096, 1, 0, false, func(v float64) {
										w := float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, W: &w})
									})
									ui.Text(c, "×", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
									renderInlineScrubToken(c, effH, 42, ColIce, "Content Height", "devtools-computed-h", 0, 4096, 1, 0, false, func(v float64) {
										h := float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, H: &h})
									})
								})

							renderInlineScrubToken(c, float64(effPad[1]), 32, ColEmerald, "Pad Right", "devtools-computed-pad-right", 0, 512, 1, 0, true, func(v float64) {
								pad := effPad
								pad[1] = float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
							})
						})

					// Bottom edge: bottom padding.
					ui.Row(c).
						W(ui.Fill).
						H(ui.Px(18)).
						Align(ui.AlignCenter, ui.AlignCenter).
						Body(func() {
							renderInlineScrubToken(c, float64(effPad[2]), 32, ColEmerald, "Pad Bottom", "devtools-computed-pad-bottom", 0, 512, 1, 0, true, func(v float64) {
								pad := effPad
								pad[2] = float32(v)
								_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
							})
						})
				})

			// Dense computed telemetry rows.
			ui.Col(c).
				W(ui.Fill).
				Pad(ui.PadTRBL(5, 7, 5, 7)).
				Gap(1).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Body(func() {
					renderPropKV(c, "origin", fmt.Sprintf("(%.0f, %.0f)", node.Bounds.X, node.Bounds.Y), ColNum)
					renderPropKV(c, "children", fmt.Sprintf("%d", node.ChildCount), ColNum)
					if node.FlexDir != "" || node.MainAlign != "" || node.CrossAlign != "" {
						alignStr := fmt.Sprintf("%s · %s · %s", nonEmptyOr(node.FlexDir, "none"), nonEmptyOr(node.MainAlign, "start"), nonEmptyOr(node.CrossAlign, "start"))
						ui.Key(c, "ct-align", func() {
							renderPropKV(c, "align", alignStr, ColAttr)
						})
					}
					if node.Kind == "Scroll" || node.ContentW > 0 || node.ContentH > 0 {
						ui.Key(c, "ct-scroll", func() {
							renderPropKV(c, "scroll", fmt.Sprintf("(%.0f, %.0f) / %.0f×%.0f", node.ScrollX, node.ScrollY, node.ContentW, node.ContentH), ColOrange)
						})
					}
					renderPropKV(c, "clip", nonEmptyOr(node.Clip, "none"), ColAmber)
					renderPropKV(c, "radius", formatRadiiReadout(node.Radius), ColNum)
					if node.Role != "" || node.Label != "" {
						ui.Key(c, "ct-a11y", func() {
							renderPropKV(c, "a11y", fmt.Sprintf("%s · %q", nonEmptyOr(node.Role, "—"), nonEmptyOr(node.Label, node.Text)), ColIce)
						})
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

	ui.Col(c).
		W(ui.Fill).
		Gap(6).
		Body(func() {
			ui.Col(c).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(2).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Body(func() {
					renderPropKV(c, "id", fmt.Sprintf("#%d", node.ID), ColIce)
					renderPropKV(c, "kind", node.Kind, KindColor(node.Kind))
					if node.TestID != "" {
						ui.Key(c, "p-tid", func() {
							renderPropKV(c, "testID", fmt.Sprintf("%q", node.TestID), ColStr)
						})
					}
					renderPropKV(c, "parent", fmt.Sprintf("#%d", node.Parent), ColTextMuted)
					if node.Role != "" {
						ui.Key(c, "p-role", func() {
							renderPropKV(c, "role", node.Role, ColAttr)
						})
					}
					if lbl := nonEmptyOr(node.Label, node.Text); lbl != "" {
						ui.Key(c, "p-lbl", func() {
							renderPropKV(c, "label", fmt.Sprintf("%q", lbl), ColStr)
						})
					}
					if node.Callsite != "" {
						ui.Key(c, "p-callsite", func() {
							renderPropKV(c, "callsite", node.Callsite, ColAmber)
						})
					}
					callsitesOn := st != nil && st.CallsitesEnabled != nil && st.CallsitesEnabled.Get(c)
					ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
						ui.Text(c, "callsites", StyleMonoSmall()).Fg(ColTextMuted)
						btnLbl := "Enable Callsites"
						if callsitesOn {
							btnLbl = "Disable Callsites"
						}
						DevButton(c, btnLbl, BtnQuiet, DevButtonOpts{
							Compact:   true,
							TestID:    "devtools-callsites-toggle",
							AriaLabel: btnLbl,
						}, func() {
							_ = st.ToggleCallsites(!callsitesOn)
						})
					})
				})

			ui.Col(c).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(2).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Body(func() {
					renderPropKV(c, "scopeID", fmt.Sprintf("S%d", node.ScopeID), ColAmber)
					renderPropKV(c, "rebuilds", fmt.Sprintf("%d", node.RebuildCount), ColNum)
					renderPropKV(c, "visible", fmt.Sprintf("%t", node.Visible), ColKeyword)
					if node.FlexDir != "" {
						ui.Key(c, "p-fd", func() {
							renderPropKV(c, "flexDir", node.FlexDir, ColAttr)
						})
					}
					if node.MainAlign != "" {
						ui.Key(c, "p-ma", func() {
							renderPropKV(c, "mainAlign", node.MainAlign, ColText)
						})
					}
					if node.CrossAlign != "" {
						ui.Key(c, "p-ca", func() {
							renderPropKV(c, "crossAlign", node.CrossAlign, ColText)
						})
					}
					if node.ActiveTasks > 0 {
						ui.Key(c, "p-at", func() {
							renderPropKV(c, "activeTasks", fmt.Sprintf("%d", node.ActiveTasks), ColIce)
						})
					}
				})

			if activeTasks, histTasks := st.TasksForScope(node.ScopeID); len(activeTasks) > 0 || len(histTasks) > 0 {
				ui.Key(c, "props-tasks", func() {
					ui.Col(c).
						W(ui.Fill).
						Pad(ui.PadAll(8)).
						Gap(4).
						Radius(4).
						Bg(ColRuleBg).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						Body(func() {
							ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
								ui.Text(c, fmt.Sprintf("SCOPE TASKS (S%d)", node.ScopeID), StyleSection()).Fg(ColTextMuted).NoWrap(true)
								DevButton(c, "Tasks X-Ray →", BtnQuiet, DevButtonOpts{
									Compact:   true,
									TestID:    "devtools-props-open-tasks",
									AriaLabel: "Open Tasks X-Ray sub-view",
								}, func() {
									st.JumpToTasks()
								})
							})
							ui.Key(c, "act", func() {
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
									ui.Key(c, i, func() {
										renderPropKV(c, fmt.Sprintf("T%d", ti.ID), detail, col)
									})
								}
							})
							ui.Key(c, "hist", func() {
								maxHist := min(len(histTasks), 3)
								for i := range maxHist {
									ti := histTasks[i]
									col := ColTextMuted
									lbl := ti.Status
									if ti.CancelReason != "" {
										lbl += ":" + ti.CancelReason
									}
									ui.Key(c, i, func() {
										renderPropKV(c, fmt.Sprintf("T%d", ti.ID), fmt.Sprintf("%s %q %.1fms", lbl, ti.Key, ti.DurationMS), col)
									})
								}
							})
						})
				})
			}

			if dirty {
				ui.Key(c, "props-act", func() {
					ui.Row(c).W(ui.Fill).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
						DevButton(c, "Reset Node Overrides", BtnDanger, DevButtonOpts{
							Icon:      icon.RotateCcw,
							HasIcon:   true,
							Compact:   true,
							TestID:    "devtools-reset-node",
							AriaLabel: "Reset node overrides",
						}, func() {
							_ = st.ClearNodeOverride(nodeID)
						})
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

	ui.Col(c).
		W(ui.Fill).
		Gap(6).
		Body(func() {
			ui.Col(c).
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
					renderPropKV(c, "layerID", layerStr, ColOrange)
					if activeCap.CaptureID != 0 {
						ui.Key(c, "cap-on", func() {
							renderPropKV(c, "capture", fmt.Sprintf("#%d (%d prims / %d batches)", activeCap.CaptureID, activeCap.PrimCount, activeCap.BatchCount), ColEmerald)
						})
					} else {
						ui.Key(c, "cap-off", func() {
							renderPropKV(c, "capture", "none", ColTextDim)
						})
					}
					if matchedLayer != nil {
						ui.Key(c, "matched-layer", func() {
							renderPropKV(c, "layerPrims", fmt.Sprintf("%d", matchedLayer.PrimCount), ColNum)
							renderPropKV(c, "layerClip", nonEmptyOr(matchedLayer.Clip, "none"), ColAmber)
							renderPropKV(c, "layerAlpha", fmt.Sprintf("%.2f", matchedLayer.Opacity), ColNum)
						})
					}
					if len(matchedBatches) > 0 {
						ui.Key(c, "matched-batches", func() {
							for i, b := range matchedBatches {
								if i >= 4 {
									break
								}
								desc := fmt.Sprintf("%s · %dp", b.Kind, b.PrimCount)
								if b.BreakReason != "" {
									desc += " · " + b.BreakReason
								}
								ui.Key(c, i, func() {
									renderPropKV(c, fmt.Sprintf("batch#%d", b.Index), desc, ColBlue)
								})
							}
						})
					}
				})

			ui.Wrap(c).
				W(ui.Fill).
				Gap(6).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					DevButton(c, "Perf X-Ray", BtnPrimary, DevButtonOpts{
						Icon:      icon.Activity,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-l0-open-perf",
						AriaLabel: "Open in Perf X-Ray",
					}, func() {
						st.ActiveTab.Set(TabPerf)
						_ = st.RefreshForTab(TabPerf)
					})
					DevButton(c, "L1 Runtime", BtnSecondary, DevButtonOpts{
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
						ui.Key(c, "view-layer", func() {
							DevButton(c, fmt.Sprintf("Filter L%d", lid), BtnToggle, DevButtonOpts{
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
			ui.RichText(c,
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
	mem := ui.Use(c, func() *scrubSyncMem {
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

	return edit.NumberInput(c, mem.val, func(c *ui.Ctx, parts edit.NumberInputParts) {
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
				ui.Box(c).Size(ui.Px(2), ui.Px(8)).Radius(1).Bg(accent.WithAlpha(0.45))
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
