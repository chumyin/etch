package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func renderElementsRightPane(c *ui.Ctx, st *Store) {
	subTab := ui.Use(c, func() *ui.State[string] { return ui.NewState("styles") })
	scrollSt := ui.UseScrollState(c)
	_ = st.Rev.Get(c)
	selID := st.SelectedNodeID.Get(c)
	activeSub := subTab.Get(c)

	node, ok := st.GetNode(selID)

	ui.Col(c).Fill().Body(func() {
		// Inspector Sub-tabs Header.
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(SubbarH)).
			Bg(ColChrome).
			PadXY(8, 0).
			Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				subs := []string{"styles", "computed", "markup"}
				DevSegmented(c, subTab, subs,
					func(s string) string {
						switch s {
						case "computed":
							return "Box Model"
						case "markup":
							return "Markup / AX"
						default:
							return "Styles / Edit"
						}
					},
					nil,
					func(s string) string { return "devtools-insp-sub-" + s },
					"devtools-inspector-subtabs",
					"Inspector Sub-Tabs",
					true,
					nil,
				)
				if ok {
					ToolbarGroup(c, func() {
						DevIconButton(c, icon.Target, BtnQuiet, DevButtonOpts{
							Compact:   true,
							TestID:    "devtools-focus-node-btn",
							AriaLabel: "Focus Selected Node",
						}, func() {
							st.FocusNodeUpstream(uint64(node.ID))
						})
						DevIconButton(c, icon.Pin, BtnToggle, DevButtonOpts{
							Compact:   true,
							Active:    st.IsFlexPinned(uint64(node.ID)),
							Accent:    ColViolet,
							TestID:    "devtools-pin-flex-btn",
							AriaLabel: "Pin Flex Overlay Guides",
						}, func() {
							st.TogglePinFlex(uint64(node.ID))
						})
					})
				}
			})

		HairlineH(c)

		pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
			ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(8).Gap(8).Body(func() {
				if !ok {
					renderNoSelectionSummary(c, st)
					return
				}

				// Node Header Card.
				renderSelectedNodeHeader(c, st, node)

				switch activeSub {
				case "computed":
					renderComputedSubTab(c, st, node)
				case "markup":
					renderMarkupAccessSubTab(c, st, node)
				default:
					renderStylesSubTab(c, st, node)
				}
			})
		}).W(ui.Fill).H(ui.Flex(1))
	})
}

func renderNoSelectionSummary(c *ui.Ctx, st *Store) {
	st.mu.RLock()
	nCount := len(st.Nodes)
	issues := st.AuditLayout.Issues
	st.mu.RUnlock()

	DevCard(c, "ELEMENT INSPECTOR", icon.Layers, true, nil, func() {
		ui.Text(c, fmt.Sprintf("Select any node from the L2/L1/L0 tree or use the Picker (%d nodes loaded).", nCount), StyleBody()).Fg(ColTextMuted)
	})

	if len(issues) > 0 {
		DevCard(c, fmt.Sprintf("LAYOUT AUDIT ISSUES (%d)", len(issues)), icon.AlertTriangle, true, nil, func() {
			for idx, iss := range issues {
				if idx >= 12 {
					ui.Text(c, fmt.Sprintf("… +%d more issues", len(issues)-12), StyleMonoSmall()).Fg(ColTextDim)
					break
				}
				nid := uint64(iss.NodeID)
				ui.Key(c, idx, func() {
					ui.Row(c).
						W(ui.Fill).
						H(ui.Px(24)).
						PadXY(6, 0).
						Gap(6).
						Radius(4).
						Bg(ColCoralFill).
						Cross(ui.AlignCenter).
						Cursor(input.CursorPointer).
						OnClick(func(*ui.InputEvent) { st.HighlightNode(nid) }).
						Body(func() {
							Chip(c, iss.Kind, ColCoral, ColWell)
							ui.Text(c, iss.Detail, StyleMonoSmall()).Fg(ColTextStrong).Ellipsis()
						})
				})
			}
		})
	}
}

func renderSelectedNodeHeader(c *ui.Ctx, st *Store, n ui.DevNodeInfo) {
	ui.Col(c).W(ui.Fill).H(ui.Hug).PadXY(8, 6).Gap(4).Radius(CardRadius).Bg(ColTrackBg).Border(ui.Stroke(1, ColHairline)).Body(func() {
		ui.Row(c).W(ui.Fill).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Row(c).Gap(6).Cross(ui.AlignCenter).Shrink(1).Body(func() {
				Chip(c, n.Kind, KindColor(n.Kind), ColWell)
				if n.TestID != "" {
					Chip(c, "#"+n.TestID, ColIce, ColIceFill)
				}
				if n.SegmentID != 0 {
					Chip(c, fmt.Sprintf("seg:%d", n.SegmentID), ColEmerald, ColEmeraldFill)
				}
				if n.LayerID != 0 {
					Chip(c, fmt.Sprintf("layer:%d", n.LayerID), ColAmber, ColAmberFill)
				}
			})
			ui.Text(c, fmt.Sprintf("#%d", n.ID), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
		})
		ui.Row(c).W(ui.Fill).Gap(8).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Text(c, fmt.Sprintf("%.1f×%.1f @ (%.1f, %.1f)", n.Bounds.W, n.Bounds.H, n.Bounds.X, n.Bounds.Y), StyleMonoSmall()).Fg(ColText).NoWrap()
			if n.Callsite != "" {
				ui.Text(c, n.Callsite, StyleMonoSmall()).Fg(ColViolet).Ellipsis()
			}
		})
	})
}

func renderMarkupAccessSubTab(c *ui.Ctx, st *Store, n ui.DevNodeInfo) {
	DevCard(c, "NODE ATTRIBUTES", icon.Layers, true, nil, func() {
		DevKVRow(c, "ID / Parent", fmt.Sprintf("#%d -> #%d", n.ID, n.Parent), ColTextStrong)
		DevKVRow(c, "Scope / Segment", fmt.Sprintf("Scope %d / Seg %d", n.ScopeID, n.SegmentID), ColAmber)
		DevKVRow(c, "Transform / Layer", fmt.Sprintf("xf:%d / layer:%d", n.TransformIdx, n.LayerID), ColViolet)
		DevKVRow(c, "Children / Rebuilds", fmt.Sprintf("%d kids / %d rebuilds", n.ChildCount, n.RebuildCount), ColText)
		if n.Callsite != "" {
			DevKVRow(c, "Callsite", n.Callsite, ColIce)
		}
		if n.Text != "" {
			DevKVRow(c, "Text", fmt.Sprintf("%q", n.Text), ColStr)
		}
	})

	DevCard(c, "ACCESSIBILITY & INPUT", icon.Target, true, nil, func() {
		roleName := n.RoleName
		if roleName == "" {
			roleName = fmt.Sprintf("role(%d)", n.Role)
		}
		DevKVRow(c, "Role", roleName, ColIce)
		DevKVRow(c, "Label", nonEmptyOr(n.Label, "—"), ColTextStrong)
		DevKVRow(c, "Value", nonEmptyOr(n.Value, "—"), ColText)
		DevKVRow(c, "Flags", strings.TrimSpace(fmt.Sprintf("%s %s %s %s",
			boolTag(n.Focused, "focused"),
			boolTag(n.Hovered, "hovered"),
			boolTag(n.Pressed, "pressed"),
			boolTag(n.Disabled, "disabled"),
		)), ColEmerald)
	})
}

func nonEmptyOr(v, fb string) string {
	if strings.TrimSpace(v) == "" {
		return fb
	}
	return v
}

func boolTag(on bool, lbl string) string {
	if !on {
		return ""
	}
	return "[" + lbl + "]"
}

var _ = icon.Close
