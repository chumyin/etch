package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

type colorSyncMem struct {
	state  *ui.State[ui.Color]
	lastID uint64
	lastBg string
}

func renderStylesSubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	nodeID := uint64(node.ID)
	nodePatch, hasPatch := st.OverrideForNode(nodeID)

	st.mu.RLock()
	goSnippet := st.Overrides.GoSnippet
	st.mu.RUnlock()

	pickerOpen := ui.UseState(c, false)
	isPickerOpen := pickerOpen.Get(c)

	curBgHex := node.BgHex
	if hasPatch && nodePatch.Bg != nil {
		curBgHex = *nodePatch.Bg
	}
	curColor := ColChrome
	if parsed, ok := ui.ParseHexColor(curBgHex); ok {
		curColor = parsed
	}
	colMem := ui.Use(c, func() *colorSyncMem {
		return &colorSyncMem{state: ui.NewState(curColor), lastID: nodeID, lastBg: curBgHex}
	})
	if colMem.lastID != nodeID || colMem.lastBg != curBgHex {
		colMem.lastID, colMem.lastBg = nodeID, curBgHex
		colMem.state.Set(curColor)
	}

	isHidden := !node.Visible
	if hasPatch && nodePatch.Hidden != nil {
		isHidden = *nodePatch.Hidden
	}
	effOpacity := effectiveNodeOpacity(node, nodePatch, hasPatch)
	effRadius := node.Radius[0]
	if hasPatch && nodePatch.Radius != nil {
		effRadius = *nodePatch.Radius
	}
	effGap := node.Gap
	if hasPatch && nodePatch.Gap != nil {
		effGap = *nodePatch.Gap
	}

	DevCard(c, "LIVE NON-DESTRUCTIVE OVERRIDES", icon.Sliders, true, func() {
		if hasPatch {
			DevButton(c, "Reset Node", BtnDanger, DevButtonOpts{
				Compact:   true,
				TestID:    "devtools-override-reset-btn",
				AriaLabel: "Clear overrides for selected node",
			}, func() {
				st.ClearNodeOverride(nodeID)
			})
		}
	}, func() {
		DevSettingRow(c, "Visible", "Toggle node hidden state without mutating source", func() {
			DevSwitch(c, !isHidden, ColEmerald, "devtools-override-visible", "Toggle Node Visibility", func() {
				h := !isHidden
				st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Hidden: &h})
			})
		})

		HairlineH(c)

		renderOverrideSlider(c, "Opacity", effOpacity, 0, 1, 0.05, func(v float64) {
			f := float32(v)
			st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Opacity: &f})
		})
		renderOverrideSlider(c, "Corner Radius", effRadius, 0, 32, 1, func(v float64) {
			f := float32(v)
			st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Radius: &f})
		})
		renderOverrideSlider(c, "Flex Gap", effGap, 0, 48, 1, func(v float64) {
			f := float32(v)
			st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Gap: &f})
		})

		HairlineH(c)

		// Background color swatch + collapsible HSV picker.
		ui.Row(c).W(ui.Fill).H(ui.Px(26)).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Text(c, "Background", StyleLabel()).Fg(ColTextStrong).NoWrap()
			ui.Row(c).Gap(6).Cross(ui.AlignCenter).Body(func() {
				ui.Box(c).Size(ui.Px(16), ui.Px(16)).Radius(3).Bg(curColor).Border(ui.Stroke(1, ColBorder))
				ui.Text(c, nonEmptyOr(curBgHex, "none"), StyleMonoSmall()).Fg(ColStr).NoWrap()
				DevButton(c, "Edit Color", BtnToggle, DevButtonOpts{
					Compact:   true,
					Active:    isPickerOpen,
					TestID:    "devtools-override-color-btn",
					AriaLabel: "Toggle Color Picker",
				}, func() {
					pickerOpen.Set(!isPickerOpen)
				})
			})
		})

		if isPickerOpen {
			ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(6).Gap(6).Radius(5).Bg(ColWell).Border(ui.Stroke(1, ColHairline)).Body(func() {
				control.ColorPicker(c, colMem.state, func(c *ui.Ctx, p control.ColorPickerParts) {
					p.Root.W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
						p.SVPlane.W(ui.Fill).H(ui.Px(96)).Radius(4)
						p.HueBar.W(ui.Fill).H(ui.Px(12)).Radius(4)
						p.AlphaBar.W(ui.Fill).H(ui.Px(12)).Radius(4)
					})
				}, control.ColorPickerOpts{
					ShowAlpha: true,
					Label:     "Node background color picker",
					OnChange: func(col ui.Color) {
						bgHex := colorToHexRGBA(col)
						st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Bg: &bgHex})
					},
				})
			})
		}
	})

	if strings.TrimSpace(goSnippet) != "" {
		DevCard(c, "EXPORTABLE GO SNIPPET", icon.Copy, true, func() {
			DevButton(c, "Copy", BtnSecondary, DevButtonOpts{
				Compact:   true,
				TestID:    "devtools-copy-snippet-btn",
				AriaLabel: "Copy Go override snippet",
			}, func() {
				st.CopyText(goSnippet, "Copied Go override snippet")
			})
		}, func() {
			ui.Text(c, goSnippet, StyleMonoSmall()).Fg(ColKeyword)
		})
	}
}

func renderOverrideSlider(c *ui.Ctx, label string, cur, minV, maxV, step float32, onCommit func(float64)) {
	valSt := ui.UseState(c, float64(cur))
	if absF32(float32(valSt.Peek())-cur) > step*0.4 {
		valSt.Set(float64(cur))
	}
	v := valSt.Get(c)
	ui.Row(c).W(ui.Fill).H(ui.Px(24)).Gap(8).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
		ui.Text(c, label, StyleLabel()).W(ui.Px(88)).Fg(ColText).NoWrap()
		control.Slider(c, valSt, func(c *ui.Ctx, sp control.SliderParts) {
			sp.Root.W(ui.Flex(1)).H(ui.Px(18)).Center().Body(func() {
				sp.Track.W(ui.Fill).H(ui.Px(4)).Radius(2).Bg(ColWell).Border(ui.Stroke(1, ColHairline)).Body(func() {
					ui.Box(c).W(ui.Pct(sp.Fraction)).H(ui.Fill).Radius(2).Bg(ColIce)
					sp.Thumb.Float().Pos(0, -4).Size(ui.Px(12), ui.Px(12)).Radius(6).Bg(ColTextStrong).Border(ui.Stroke(1, ColIce))
				})
			})
		}, control.SliderOpts{
			Min:         float64(minV),
			Max:         float64(maxV),
			Step:        float64(step),
			Label:       label,
			OnChangeEnd: onCommit,
		})
		ui.Text(c, fmt.Sprintf("%.2f", v), StyleMonoSmall()).W(ui.Px(40)).Fg(ColNum).NoWrap()
	})
}

func effectiveNodeOpacity(n ui.DevNodeInfo, p ctl.NodeOverridePatch, hasPatch bool) float32 {
	if hasPatch && p.Opacity != nil {
		return *p.Opacity
	}
	if n.Opacity <= 0 && n.Visible {
		return 1
	}
	return n.Opacity
}

func colorToHexRGBA(col ui.Color) string {
	r := uint8(clamp01(col.R)*255 + 0.5)
	g := uint8(clamp01(col.G)*255 + 0.5)
	b := uint8(clamp01(col.B)*255 + 0.5)
	a := uint8(clamp01(col.A)*255 + 0.5)
	if a == 255 {
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", r, g, b, a)
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
