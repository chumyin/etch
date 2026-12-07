package devtools

import (
	"fmt"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type inspSubTabID string

const (
	inspSubStyles   inspSubTabID = "styles"
	inspSubComputed inspSubTabID = "computed"
	inspSubL1       inspSubTabID = "l1"
	inspSubProps    inspSubTabID = "props"
	inspSubL0       inspSubTabID = "l0"
)

var inspSubTabs = []struct {
	id     inspSubTabID
	label  string
	testID string
}{
	{inspSubStyles, "Styles", "devtools-insp-tab-styles"},
	{inspSubComputed, "Computed", "devtools-insp-tab-computed"},
	{inspSubL1, "L1", "devtools-insp-tab-l1"},
	{inspSubProps, "Props", "devtools-insp-tab-props"},
	{inspSubL0, "L0", "devtools-insp-tab-l0"},
}

func renderL0LayersAndBatches(c *ui.Ctx, st *Store, capSum ctl.FrameCaptureSummary, selectedLayer uint32) {
	l0Scroll := ui.Use(c, func() *ui.ScrollState {
		return ui.NewScrollState()
	})

	childrenByParent := make(map[uint32][]ctl.LayerSummary, len(capSum.Layers))
	layerSet := make(map[uint32]bool, len(capSum.Layers))
	for _, l := range capSum.Layers {
		layerSet[l.ID] = true
	}
	var rootLayers []ctl.LayerSummary
	for _, l := range capSum.Layers {
		if l.Parent == 0 || !layerSet[l.Parent] || l.Parent == l.ID {
			rootLayers = append(rootLayers, l)
		} else {
			childrenByParent[l.Parent] = append(childrenByParent[l.Parent], l)
		}
	}

	type flatLayer struct {
		layer ctl.LayerSummary
		depth int
	}
	var orderedLayers []flatLayer
	seenLayer := make(map[uint32]bool, len(capSum.Layers))
	var walkLayers func(items []ctl.LayerSummary, depth int)
	walkLayers = func(items []ctl.LayerSummary, depth int) {
		if depth > 16 {
			return
		}
		for _, l := range items {
			if seenLayer[l.ID] {
				continue
			}
			seenLayer[l.ID] = true
			orderedLayers = append(orderedLayers, flatLayer{layer: l, depth: depth})
			walkLayers(childrenByParent[l.ID], depth+1)
		}
	}
	walkLayers(rootLayers, 0)

	ui.Col(c).Fill().Body(func() {
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(26)).
			Pad(ui.PadTRBL(0, 6, 0, 6)).
			Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Bg(ColWell).
			Clip(ui.ClipRect).
			Body(func() {
				capTitle := "No active FramePlan capture"
				if capSum.CaptureID != 0 {
					capTitle = fmt.Sprintf("Cap #%d · %dp · %db", capSum.CaptureID, capSum.PrimCount, capSum.BatchCount)
				}
				ui.Text(c, capTitle, StyleMonoSmall()).
					Fg(ColEmerald).
					MaxLines(1).
					Truncate(ui.TruncateEnd).
					NoWrap(true).
					Shrink(1).
					MinW(ui.Px(0))

				ToolbarGroup(c, func() {
					DevButton(c, "Capture", BtnPrimary, DevButtonOpts{
						Icon:      icon.Camera,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-l0-capture",
						AriaLabel: "Capture L0 FramePlan",
					}, func() {
						_ = st.CaptureFrameNow()
					})
					if capSum.CaptureID != 0 {
						ui.Key(c, "open-xray", func() {
							DevButton(c, "X-Ray", BtnSecondary, DevButtonOpts{
								Icon:      icon.ArrowRight,
								HasIcon:   true,
								Compact:   true,
								TestID:    "devtools-l0-jump-capture",
								AriaLabel: "Open capture in X-Ray Scrubber",
							}, func() {
								st.JumpToCapture(capSum.CaptureID)
							})
						})
					}
				}).Shrink(0)
			})
		HairlineH(c)

		pane.ScrollArea(c, l0Scroll, func(c *ui.Ctx) {
			ui.Col(c).W(ui.Fill).Body(func() {
				SectionHeader(c, fmt.Sprintf("L0 LAYERS (%d)", len(orderedLayers)), nil)
				if len(orderedLayers) == 0 {
					ui.Key(c, "layers-empty", func() {
						ui.Box(c).W(ui.Fill).Pad(ui.PadAll(8)).Body(func() {
							ui.Text(c, "Capture a frame to inspect L0 layers", StyleMuted()).Fg(ColTextDim)
						})
					})
				} else {
					for i, fl := range orderedLayers {
						l := fl.layer
						isSel := l.ID == selectedLayer
						bg := ColPlate
						if isSel {
							bg = ColActive
						}
						indent := float32(fl.depth) * 12
						layerID := l.ID
						ui.Key(c, i, func() {
							ui.Row(c).
								W(ui.Fill).
								H(ui.Px(24)).
								Pad(ui.PadTRBL(0, 6, 0, 6+indent)).
								Gap(6).
								Align(ui.AlignSpaceBetween, ui.AlignCenter).
								Bg(bg).
								Cursor(input.CursorPointer).
								OnClick(func(*ui.InputEvent) {
									st.SelectedLayerID.Set(layerID)
								}).
								Body(func() {
									ui.Row(c).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
										Chip(c, fmt.Sprintf("L%d", l.ID), ColOrange, ColAmberFill)
										ui.Text(c, fmt.Sprintf("%dp", l.PrimCount), StyleMonoSmall()).Fg(ColText).NoWrap(true)
										if l.Clip != "" {
											ui.Key(c, "clip", func() {
												ui.Text(c, l.Clip, StyleMonoSmall()).Fg(ColAmber).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
											})
										}
										if l.Opacity < 1 {
											ui.Key(c, "opacity", func() {
												ui.Text(c, fmt.Sprintf("α%.2f", l.Opacity), StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
											})
										}
										if !l.Visible {
											ui.Key(c, "hidden", func() {
												ui.Text(c, "hidden", StyleMonoSmall()).Fg(ColCoral).NoWrap(true)
											})
										}
									})
									if nid, ok := st.FindNodeForLayer(l.ID); ok {
										ui.Key(c, "to-l2", func() {
											devPillButton(c, fmt.Sprintf("→ #%d", nid), ColIce, ColIceSoft, false, fmt.Sprintf("devtools-layer-l2-%d", l.ID), func() {
												st.ActiveLens.Set(LensL2)
												st.SelectNode(nid)
											}).Shrink(0)
										})
									}
								})
						})
					}
				}

				HairlineH(c)
				SectionHeader(c, fmt.Sprintf("DRAW BATCHES (%d)", len(capSum.Batches)), nil)
				if len(capSum.Batches) == 0 {
					ui.Key(c, "batches-empty", func() {
						ui.Box(c).W(ui.Fill).Pad(ui.PadAll(8)).Body(func() {
							ui.Text(c, "No batches in active capture", StyleMuted()).Fg(ColTextDim)
						})
					})
				} else {
					for i, b := range capSum.Batches {
						layerID := b.LayerID
						ui.Key(c, i, func() {
							ui.Row(c).
								W(ui.Fill).
								H(ui.Px(24)).
								Pad(ui.PadTRBL(0, 6, 0, 6)).
								Gap(6).
								Align(ui.AlignSpaceBetween, ui.AlignCenter).
								Bg(ColPlate).
								Body(func() {
									ui.Row(c).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
										ui.Text(c, fmt.Sprintf("#%d", b.Index), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
										Chip(c, b.Kind, ColBlue, ColIceSoft)
										ui.Text(c, fmt.Sprintf("%dp", b.PrimCount), StyleMonoSmall()).Fg(ColText).NoWrap(true)
										if b.BreakReason != "" {
											ui.Key(c, "brk", func() {
												ui.Text(c, b.BreakReason, StyleMonoSmall()).Fg(ColAmber).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
											})
										}
									})
									devPillButton(c, fmt.Sprintf("L%d", layerID), ColOrange, ColWell, false, "", func() {
										st.SelectedLayerID.Set(layerID)
										if nid, ok := st.FindNodeForLayer(layerID); ok {
											st.SelectNode(nid)
										}
									}).Shrink(0)
								})
						})
					}
				}
			})
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 7,
			Label:         "L0 layers and batches",
			TestID:        "devtools-l0-scroll",
			RenderVBar:    devScrollVBar,
		}).W(ui.Fill).H(ui.Flex(1))
	})
}

func renderElementsRightPane(c *ui.Ctx, st *Store) {
	_ = st.Rev.Get(c)
	selectedID := st.SelectedNodeID.Get(c)

	st.mu.RLock()
	node, hasNode := st.NodeByID[selectedID]
	roots := st.RootIDs
	st.mu.RUnlock()

	subTab := ui.UseState(c, inspSubStyles)
	activeSub := subTab.Get(c)

	ui.Col(c).Fill().Bg(ColPlate).Body(func() {
		// 30px underline sub-tab bar (Styles | Computed | L1 | Props | L0).
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(SubbarH)).
			Pad(ui.PadTRBL(0, 6, 0, 6)).
			Gap(2).
			Align(ui.AlignStart, ui.AlignCenter).
			Bg(ColChrome).
			Clip(ui.ClipRect).
			Body(func() {
				for _, td := range inspSubTabs {
					item := td
					isActive := activeSub == item.id
					onSelect := func() {
						subTab.Set(item.id)
						if item.id == inspSubL1 && st != nil && !st.HasL1State() {
							_ = st.RefreshL1()
						}
					}
					states := input.AccessFocusable | input.AccessSelectable
					if isActive {
						states |= input.AccessSelected
					}
					ui.Key(c, item.id, func() {
						RenderUnderlineTab(c, item.label, isActive, ColIce, "", true, onSelect).
							Shrink(0).
							Access(ui.Access{
								Role:    input.RoleTab,
								Label:   item.label,
								TestID:  item.testID,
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
					})
				}
			})

		HairlineH(c)

		if !hasNode {
			ui.Key(c, "insp-empty", func() {
				ui.Col(c).
					W(ui.Fill).
					H(ui.Flex(1)).
					Align(ui.AlignCenter, ui.AlignCenter).
					Gap(8).
					Pad(ui.PadAll(12)).
					Body(func() {
						ui.Text(c, "Select a node to inspect", StyleMuted()).Fg(ColTextMuted)
						ui.Row(c).Gap(6).Align(ui.AlignCenter, ui.AlignCenter).Body(func() {
							if len(roots) > 0 {
								firstRoot := roots[0]
								ui.Key(c, "sel-root", func() {
									DevButton(c, fmt.Sprintf("Inspect #%d", firstRoot), BtnPrimary, DevButtonOpts{
										Icon:      icon.Target,
										HasIcon:   true,
										Compact:   true,
										TestID:    "devtools-select-root",
										AriaLabel: fmt.Sprintf("Inspect root node #%d", firstRoot),
									}, func() {
										st.SelectNode(firstRoot)
									})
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
			})
			return
		}

		ui.Key(c, "insp-body", func() {
			inspScroll := ui.Use(c, func() *ui.ScrollState {
				return ui.NewScrollState()
			})

			pane.ScrollArea(c, inspScroll, func(c *ui.Ctx) {
				ui.Col(c).
					W(ui.Fill).
					Pad(ui.PadAll(8)).
					Gap(8).
					Body(func() {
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
			}).W(ui.Fill).H(ui.Flex(1))
		})
	})
}

var _ = geom.RectF{}
