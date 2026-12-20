package devtools

import (
	"fmt"
	"strings"

	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/kit/focus"
	"ekesti.dev/etch/kit/nav"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

type inspSubTabID string

const (
	inspSubStyles   inspSubTabID = "styles"
	inspSubComputed inspSubTabID = "computed"
	inspSubL1       inspSubTabID = "l1"
	inspSubProps    inspSubTabID = "props"
	inspSubL0       inspSubTabID = "l0"
)

var inspSubOrder = []inspSubTabID{
	inspSubStyles,
	inspSubComputed,
	inspSubL1,
	inspSubProps,
	inspSubL0,
}

func inspSubLabel(id inspSubTabID) string {
	switch id {
	case inspSubStyles:
		return "Styles"
	case inspSubComputed:
		return "Computed"
	case inspSubL1:
		return "L1"
	case inspSubProps:
		return "Props"
	case inspSubL0:
		return "L0"
	default:
		return string(id)
	}
}

func inspSubTestID(id inspSubTabID) string {
	return "devtools-insp-tab-" + string(id)
}

func renderElementsRightPane(c *ui.Ctx, st *Store) {
	_ = st.Rev.Get(c)
	selID := st.SelectedNodeID.Get(c)
	subTab := ui.UseState(c, inspSubStyles)
	activeSub := subTab.Get(c)

	st.mu.RLock()
	node, hasNode := st.NodeByID[selID]
	roots := append([]uint64(nil), st.RootIDs...)
	st.mu.RUnlock()

	ui.Col(c).Fill().Bg(ColPlate).Body(func() {
		// 30px Starfield underline sub-tab bar (Styles | Computed | L1 | Props | L0) via nav.Tabs.
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(SubbarH)).
			Bg(ColChrome).
			PadXY(6, 0).
			Gap(4).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Clip(ui.ClipRect).
			Body(func() {
				nav.Tabs(c, subTab, inspSubOrder, func(c *ui.Ctx, api nav.TabsAPI[inspSubTabID]) {
					api.TabList(c, func(renderTabItems func(func(c *ui.Ctx, h ui.Node, item inspSubTabID, ts nav.TabState))) {
						renderTabItems(func(c *ui.Ctx, h ui.Node, item inspSubTabID, ts nav.TabState) {
							ui.Key(c, "insp-tab-body", func() {
								StyleUnderlineTabHandle(c, h, inspSubLabel(item), icon.Def{}, false, ts.Selected, ColIce, "", true)
							})
						})
					}).H(ui.Fill).Gap(2).Cross(ui.AlignCenter).Shrink(1)
				}, nav.TabsOpts[inspSubTabID]{
					Orientation: focus.Horizontal,
					Activation:  nav.TabAutomatic,
					ItemLabel:   inspSubLabel,
					ItemTestID:  inspSubTestID,
					Label:       "Inspector sub-tabs",
					TestID:      "devtools-inspector-subtabs",
					OnChange: func(item inspSubTabID) {
						if item == inspSubL1 && st != nil && !st.HasL1State() {
							st.RefreshL1()
						}
					},
				})

				if hasNode {
					ToolbarGroup(c, func() {
						DevIconButton(c, icon.Target, BtnQuiet, DevButtonOpts{
							Compact:   true,
							TestID:    "devtools-focus-node-btn",
							AriaLabel: "Focus selected node",
						}, func() {
							st.FocusNodeUpstream(uint64(node.ID))
						})
						DevIconButton(c, icon.Pin, BtnToggle, DevButtonOpts{
							Compact:   true,
							Active:    st.IsFlexPinned(uint64(node.ID)),
							Accent:    ColViolet,
							Fill:      ColVioletFill,
							TestID:    "devtools-pin-flex-btn",
							AriaLabel: "Pin Flex Overlay Guides",
						}, func() {
							st.TogglePinFlex(uint64(node.ID))
						})
					})
				}
			})

		HairlineH(c)

		if !hasNode {
			ui.Key(c, "insp-empty", func() {
				renderNoSelectionSummary(c, st, roots)
			})
			return
		}

		ui.Key(c, "insp-body", func() {
			inspScroll := ui.Use[ui.ScrollState](c)
			pane.ScrollArea(c, inspScroll, func(c *ui.Ctx) {
				ui.Col(c).
					W(ui.Fill).
					H(ui.Hug).
					PadAll(8).
					Gap(8).
					Body(func() {
						renderSelectedNodeHeader(c, node)
						ui.Key(c, activeSub, func() {
							switch activeSub {
							case inspSubComputed:
								renderComputedSubTab(c, st, node)
							case inspSubL1:
								renderNodeL1SubTab(c, st, node)
							case inspSubProps:
								renderPropsSubTab(c, st, node)
							case inspSubL0:
								renderL0SubTab(c, st, node)
							default:
								renderStylesSubTab(c, st, node)
							}
						})
					})
			}, pane.ScrollAreaOpts{
				Axes:          ui.ScrollVertical,
				ScrollbarSize: 7,
				Label:         "Node inspector details",
				TestID:        "devtools-inspector-scroll",
				RenderVBar:    devScrollVBar,
			}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
		})
	})
}

func renderNoSelectionSummary(c *ui.Ctx, st *Store, roots []uint64) {
	st.mu.RLock()
	nCount := len(st.Nodes)
	issues := append([]ctl.LayoutIssue(nil), st.AuditLayout.Issues...)
	st.mu.RUnlock()

	scrollSt := ui.Use[ui.ScrollState](c)
	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(8).Body(func() {
			DevCard(c, "ELEMENT INSPECTOR", icon.Layers, true, nil, func() {
				ui.Text(c, fmt.Sprintf("Select any node in the tree or click Inspect (%d nodes loaded).", nCount), StyleBody()).Fg(ColTextMuted)
				ui.Row(c).Gap(6).Cross(ui.AlignCenter).Body(func() {
					if len(roots) > 0 {
						firstRoot := roots[0]
						DevButton(c, fmt.Sprintf("Inspect #%d", firstRoot), BtnPrimary, DevButtonOpts{
							Icon:      icon.Target,
							HasIcon:   true,
							Compact:   true,
							TestID:    "devtools-select-root",
							AriaLabel: fmt.Sprintf("Inspect root node #%d", firstRoot),
						}, func() {
							st.SelectNode(firstRoot)
						})
					}
					DevButton(c, "Refresh", BtnSecondary, DevButtonOpts{
						Icon:      icon.Refresh,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-insp-refresh",
						AriaLabel: "Refresh Elements tree",
					}, func() {
						_ = st.RefreshForTab(TabElements)
					})
				})
			})

			if len(issues) > 0 {
				DevCard(c, fmt.Sprintf("LAYOUT AUDIT ISSUES (%d)", len(issues)), icon.AlertTriangle, true, nil, func() {
					for idx, iss := range issues {
						if idx >= 12 {
							ui.Text(c, fmt.Sprintf("… +%d more issues", len(issues)-12), StyleMonoSmall()).Fg(ColTextDim)
							break
						}
						nid := iss.NodeID
						issue := iss
						ui.Key(c, idx, func() {
							ui.Row(c).
								W(ui.Fill).
								H(ui.Px(24)).
								PadXY(6, 0).
								Gap(6).
								Radius(4).
								Bg(ColCoralFill).
								Cross(ui.AlignCenter).
								Clip(ui.ClipRect).
								Cursor(input.CursorPointer).
								Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColCoral.WithAlpha(0.28)), Spring: ui.SpringSnappy()}).
								OnClick(func(*ui.InputEvent) { st.SelectNode(nid) }).
								Body(func() {
									Chip(c, issue.Kind, ColCoral, ColWell)
									ui.Text(c, issue.Detail, StyleMonoSmall()).Fg(ColTextStrong).Truncate(ui.TruncateEnd)
								})
						})
					}
				})
			}
		})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "Inspector overview",
		TestID:        "devtools-inspector-overview",
		RenderVBar:    devScrollVBar,
	}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
}

func renderSelectedNodeHeader(c *ui.Ctx, n ui.DevNodeInfo) {
	ui.Col(c).W(ui.Fill).H(ui.Hug).PadXY(8, 6).Gap(4).Radius(CardRadius).Bg(ColTrackBg).Border(ui.Stroke(1, ColHairline)).Body(func() {
		ui.Row(c).W(ui.Fill).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Clip(ui.ClipRect).Body(func() {
			ui.Row(c).W(ui.Flex(1)).MinW(ui.Px(0)).Gap(6).Cross(ui.AlignCenter).Shrink(1).Clip(ui.ClipRect).Body(func() {
				Chip(c, n.Kind, KindColor(n.Kind), ColWell)
				if n.TestID != "" {
					ui.Box(c).
						H(ui.Px(16)).
						MinW(ui.Px(0)).
						Shrink(1).
						Radius(3).
						PadXY(5, 0).
						Bg(ColIceFill).
						Border(ui.Stroke(1, ColHairline)).
						Cross(ui.AlignCenter).
						Clip(ui.ClipRect).
						Body(func() {
							ui.Text(c, "#"+n.TestID, StyleMonoSmall()).Fg(ColIce).Truncate(ui.TruncateEnd)
						})
				}
				if n.SegmentID != 0 {
					Chip(c, fmt.Sprintf("seg:%d", n.SegmentID), ColEmerald, ColEmeraldFill)
				}
				if n.LayerID != 0 {
					Chip(c, fmt.Sprintf("L%d", n.LayerID), ColAmber, ColAmberFill)
				}
			})
			ui.Text(c, fmt.Sprintf("#%d", n.ID), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
		})
		ui.Row(c).W(ui.Fill).Gap(8).Align(ui.AlignSpaceBetween, ui.AlignCenter).Clip(ui.ClipRect).Body(func() {
			ui.Text(c, fmt.Sprintf("%.1f×%.1f @ (%.1f, %.1f)", n.Bounds.W, n.Bounds.H, n.Bounds.X, n.Bounds.Y), StyleMonoSmall()).Fg(ColText).NoWrap()
			if n.Callsite != "" {
				ui.Text(c, n.Callsite, StyleMonoSmall()).Fg(ColViolet).Truncate(ui.TruncateEnd)
			}
		})
	})
}

func renderNodeL1SubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	st.mu.RLock()
	l1 := st.L1State
	st.mu.RUnlock()

	nodeID := uint64(node.ID)
	isHovered := l1.Hit.Hovered == nodeID
	if !isHovered {
		for _, hid := range l1.Hit.HoveredChain {
			if hid == nodeID {
				isHovered = true
				break
			}
		}
	}
	isPressed := l1.Hit.Pressed == nodeID
	isFocused := l1.Hit.Focused == nodeID
	isCaptured := l1.Hit.Captured == nodeID

	ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(8).Body(func() {
		DevCard(c, "L1 HIT ROUTER & SCOPE", icon.Cpu, true, func() {
			DevButton(c, "Sync", BtnQuiet, DevButtonOpts{
				Icon:      icon.Refresh,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-insp-l1-refresh",
				AriaLabel: "Refresh L1 state for node",
			}, func() {
				st.RefreshL1()
			})
		}, func() {
			if isHovered || isFocused || isPressed || isCaptured {
				ui.Wrap(c).W(ui.Fill).Gap(5).Body(func() {
					if isHovered {
						DevBadge(c, "Hovered", ColIce, ColIceFill, ColIce.WithAlpha(0.5))
					}
					if isFocused {
						DevBadge(c, "Focused", ColEmerald, ColEmeraldFill, ColEmerald.WithAlpha(0.5))
					}
					if isPressed {
						DevBadge(c, "Pressed", ColAmber, ColAmberFill, ColAmber.WithAlpha(0.5))
					}
					if isCaptured {
						DevBadge(c, "Captured", ColViolet, ColVioletFill, ColViolet.WithAlpha(0.5))
					}
				})
			}
			renderPropKV(c, "scopeID", fmt.Sprintf("S%d", node.ScopeID), ColAmber)
			renderPropKV(c, "segmentID", fmt.Sprintf("seg:%d", node.SegmentID), ColEmerald)
			renderPropKV(c, "transformIdx", fmt.Sprintf("xf:%d", node.TransformIdx), ColViolet)
			renderPropKV(c, "layerID", fmt.Sprintf("L%d", node.LayerID), ColOrange)
			renderPropKV(c, "rebuilds", fmt.Sprintf("%d", node.RebuildCount), ColNum)
			if l1.SceneStore != nil {
				renderPropKV(c, "sceneStore", fmt.Sprintf("%d segs / %d order (v%d)", l1.SceneStore.Segments, l1.SceneStore.OrderLen, l1.SceneStore.StoreVersion), ColIce)
			}
		})

		DevCard(c, "PACER & MOTION", icon.Activity, true, nil, func() {
			renderPropKV(c, "activeChannels", fmt.Sprintf("%d", len(l1.Channels)), ColIce)
			renderPropKV(c, "hitRegions", fmt.Sprintf("%d", l1.Hit.RegionCount), ColTextMuted)
			renderPropKV(c, "lastWake", nonEmptyOr(l1.Surface.LastWakeReason, "idle"), ColEmerald)
			ui.Row(c).W(ui.Fill).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				DevButton(c, "L1 Runtime →", BtnSecondary, DevButtonOpts{
					Icon:      icon.Cpu,
					HasIcon:   true,
					Compact:   true,
					TestID:    "devtools-insp-open-l1",
					AriaLabel: "Open L1 Runtime tab",
				}, func() {
					st.JumpToL1()
				})
			})
		})
	})
}

func renderPropsSubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	nodeID := uint64(node.ID)
	_, dirty := st.OverrideForNode(nodeID)
	callsitesOn := st != nil && st.CallsitesEnabled != nil && st.CallsitesEnabled.Get(c)
	activeTasks, histTasks := st.TasksForScope(node.ScopeID)

	ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
		ui.Col(c).
			W(ui.Fill).
			PadAll(8).
			Gap(2).
			Radius(4).
			Bg(ColRuleBg).
			Border(ui.Stroke(1, ColHairline)).
			Body(func() {
				renderPropKV(c, "id", fmt.Sprintf("#%d", node.ID), ColIce)
				renderPropKV(c, "kind", node.Kind, KindColor(node.Kind))
				if node.TestID != "" {
					ui.Key(c, "p-tid", func() {
						renderPropKV(c, "testID", fmt.Sprintf("%q", node.TestID), ColStr)
					})
				}
				renderPropKV(c, "parent", fmt.Sprintf("#%d", node.Parent), ColTextMuted)
				roleStr := nonEmptyOr(node.RoleName, fmt.Sprintf("role(%d)", node.Role))
				renderPropKV(c, "role", roleStr, ColAttr)
				if lbl := nonEmptyOr(node.Label, node.Text); lbl != "" {
					ui.Key(c, "p-lbl", func() {
						renderPropKV(c, "label", fmt.Sprintf("%q", lbl), ColStr)
					})
				}
				if node.Value != "" {
					ui.Key(c, "p-val", func() {
						renderPropKV(c, "value", fmt.Sprintf("%q", node.Value), ColText)
					})
				}
				if node.Callsite != "" {
					ui.Key(c, "p-callsite", func() {
						renderPropKV(c, "callsite", node.Callsite, ColAmber)
					})
				}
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
						st.ToggleCallsites(!callsitesOn)
					})
				})
			})

		ui.Col(c).
			W(ui.Fill).
			PadAll(8).
			Gap(2).
			Radius(4).
			Bg(ColRuleBg).
			Border(ui.Stroke(1, ColHairline)).
			Body(func() {
				renderPropKV(c, "scopeID", fmt.Sprintf("S%d", node.ScopeID), ColAmber)
				renderPropKV(c, "rebuilds", fmt.Sprintf("%d", node.RebuildCount), ColNum)
				renderPropKV(c, "visible", fmt.Sprintf("%t", node.Visible), ColKeyword)
				if node.Deferred {
					renderPropKV(c, "deferred", "true", ColAmber)
				}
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
				flags := strings.TrimSpace(fmt.Sprintf("%s %s %s %s",
					boolTag(node.Focused, "focused"),
					boolTag(node.Hovered, "hovered"),
					boolTag(node.Pressed, "pressed"),
					boolTag(node.Disabled, "disabled"),
				))
				if flags != "" {
					renderPropKV(c, "state", flags, ColEmerald)
				}
				if node.ActiveTasks > 0 {
					ui.Key(c, "p-at", func() {
						renderPropKV(c, "activeTasks", fmt.Sprintf("%d", node.ActiveTasks), ColIce)
					})
				}
			})

		if len(activeTasks) > 0 || len(histTasks) > 0 {
			ui.Key(c, "props-tasks", func() {
				ui.Col(c).
					W(ui.Fill).
					PadAll(8).
					Gap(4).
					Radius(4).
					Bg(ColRuleBg).
					Border(ui.Stroke(1, ColHairline)).
					Body(func() {
						ui.Row(c).W(ui.Fill).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
							ui.Text(c, fmt.Sprintf("SCOPE TASKS (S%d)", node.ScopeID), StyleSection()).Fg(ColTextMuted).NoWrap()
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
								lbl := ti.Status
								if ti.CancelReason != "" {
									lbl += ":" + ti.CancelReason
								}
								ui.Key(c, i, func() {
									renderPropKV(c, fmt.Sprintf("T%d", ti.ID), fmt.Sprintf("%s %q %.1fms", lbl, ti.Key, ti.DurationMS), ColTextMuted)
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
						st.ClearNodeOverride(nodeID)
					})
				})
			})
		}
	})
}

func renderL0SubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	st.mu.RLock()
	activeCap := st.ActiveCapture
	dump := st.ActiveDump
	st.mu.RUnlock()

	nodeID := uint64(node.ID)
	var matchedItems []ctl.FrameCaptureItem
	for _, it := range dump.Items {
		if it.NodeID == nodeID {
			matchedItems = append(matchedItems, it)
		}
	}

	ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
		ui.Col(c).
			W(ui.Fill).
			PadAll(8).
			Gap(2).
			Radius(4).
			Bg(ColRuleBg).
			Border(ui.Stroke(1, ColHairline)).
			Body(func() {
				layerStr := "inherited (L0)"
				if node.LayerID != 0 {
					layerStr = fmt.Sprintf("L%d", node.LayerID)
				}
				renderPropKV(c, "layerID", layerStr, ColOrange)
				if activeCap.CaptureID != 0 {
					ui.Key(c, "cap-on", func() {
						renderPropKV(c, "capture", fmt.Sprintf("#%d (%d items / %d spans / %d passes)",
							activeCap.CaptureID, activeCap.ItemCount, activeCap.SpanCount, activeCap.PassCount), ColEmerald)
					})
					if activeCap.EarlyZPrims > 0 {
						renderPropKV(c, "earlyZ", fmt.Sprintf("%d prims", activeCap.EarlyZPrims), ColIce)
					}
					if activeCap.RDGMode != "" {
						renderPropKV(c, "rdgMode", activeCap.RDGMode, ColViolet)
					}
				} else {
					ui.Key(c, "cap-off", func() {
						renderPropKV(c, "capture", "none (click Capture)", ColTextDim)
					})
				}

				if len(matchedItems) > 0 {
					ui.Key(c, "matched-items", func() {
						limit := min(len(matchedItems), 6)
						for i := range limit {
							it := matchedItems[i]
							desc := fmt.Sprintf("%s · %.0f×%.0f@(%.0f,%.0f) clip:%d xf:%d",
								it.Kind, it.Bounds.W, it.Bounds.H, it.Bounds.X, it.Bounds.Y, it.ClipIdx, it.XFIdx)
							ui.Key(c, i, func() {
								renderPropKV(c, fmt.Sprintf("item#%d", it.Index), desc, ColIce)
							})
						}
					})
				}
			})

		ui.Wrap(c).W(ui.Fill).Gap(6).Cross(ui.AlignCenter).Body(func() {
			DevButton(c, "Perf X-Ray", BtnPrimary, DevButtonOpts{
				Icon:      icon.Activity,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-l0-open-perf",
				AriaLabel: "Open in Perf X-Ray",
			}, func() {
				st.SetTab(TabPerf)
			})
			DevButton(c, "Frame Scrubber →", BtnSecondary, DevButtonOpts{
				Icon:      icon.Film,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-l0-open-scrub",
				AriaLabel: "Open Frame Scrubber",
			}, func() {
				st.JumpTo(TabPerf, "scrubber", "", "Elements L0")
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
		})
	})
}

func boolTag(on bool, lbl string) string {
	if !on {
		return ""
	}
	return "[" + lbl + "]"
}

var _ = icon.Close
