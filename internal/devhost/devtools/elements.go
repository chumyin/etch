package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type treeAutoExpandMem struct {
	initDone bool
	lastRev  uint64
}

func renderElementsTab(c *ui.Ctx, st *Store) {
	splitRatio := ui.Use(c.KeyStr("elements-split-ratio"), func() *ui.State[float32] {
		return ui.NewState[float32](0.46)
	})

	pane.SplitPane(
		c.KeyStr("elements-split"),
		splitRatio,
		func(c *ui.Ctx, first ui.Handle) {
			first.Bg(ColPlate).Body(func() {
				renderElementsLeftPane(c, st)
			})
		},
		func(c *ui.Ctx, second ui.Handle) {
			second.Bg(ColPlate).Body(func() {
				renderElementsRightPane(c, st)
			})
		},
		func(c *ui.Ctx, sash ui.Handle, ss pane.SashState) {
			bg := ColHairline
			if ss.Dragging {
				bg = ColIce
			} else if ss.Hovered || ss.Focused {
				bg = ColBorderHi
			}
			sash.Bg(bg)
		},
		pane.SplitPaneOpts{
			Orientation:  focus.Horizontal,
			MinFirst:     210,
			MinSecond:    250,
			SashSize:     5,
			DefaultRatio: 0.46,
			Label:        "Elements inspector split",
			TestID:       "devtools-elements-split",
		},
	).Fill()
}

func renderElementsLeftPane(c *ui.Ctx, st *Store) {
	lens := st.ActiveLens.Get(c)
	selectedID := st.SelectedNodeID.Get(c)
	hoveredID := st.HoveredNodeID.Get(c)
	selectedLayer := st.SelectedLayerID.Get(c)
	filterText := st.TreeFilter.Get(c)

	st.mu.RLock()
	nodes := st.Nodes
	nodeByID := st.NodeByID
	nodeChildren := st.NodeChildren
	rootIDs := st.RootIDs
	auditIssues := st.AuditLayout.Issues
	activeCap := st.ActiveCapture
	rev := st.Rev.Peek()
	st.mu.RUnlock()

	issueMap := make(map[uint64]ctl.LayoutIssue, len(auditIssues))
	for _, iss := range auditIssues {
		if _, exists := issueMap[iss.NodeID]; !exists {
			issueMap[iss.NodeID] = iss
		}
	}

	ui.Col(c.KeyStr("left-pane")).Fill().Bg(ColPlate).Body(func() {
		// Top toolbar: L2 | L0 lens switch + filter input + count chip.
		ui.Row(c.KeyStr("left-toolbar")).
			W(ui.Fill).
			H(ui.Px(34)).
			Pad(ui.PadTRBL(4, 8, 4, 8)).
			Gap(6).
			Align(ui.AlignStart, ui.AlignCenter).
			Bg(ColChrome).
			Body(func() {
				renderSegmented(c.KeyStr("lens"), st.ActiveLens, []TreeLens{LensL2, LensL0},
					func(l TreeLens) string {
						if l == LensL0 {
							return "L0"
						}
						return "L2"
					},
					nil, "devtools-lens-switch", "Inspector lens", nil,
				)

				edit.TextInput(c.KeyStr("tree-filter"), st.TreeFilter, edit.TextInputOpts{
					Purpose:          input.TextPurposeSearch,
					Placeholder:      "Filter #id, TestID, kind, scope...",
					Style:            StyleMonoSmall(),
					TextColor:        &ColText,
					PlaceholderColor: &ColTextDim,
					Label:            "Filter elements",
					TestID:           "devtools-tree-filter",
				}).
					W(ui.Flex(1)).
					H(ui.Px(24)).
					Pad(ui.PadTRBL(0, 8, 0, 8)).
					Radius(5).
					Bg(ColWell).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					Align(ui.AlignStart, ui.AlignCenter).
					Clip(ui.ClipRect)

				countLbl := fmt.Sprintf("%d", len(nodes))
				if lens == LensL0 {
					countLbl = fmt.Sprintf("%dL/%dB", len(activeCap.Layers), len(activeCap.Batches))
				}
				Chip(c.KeyStr("count-chip"), countLbl, ColTextMuted, ColWell)
			})

		HairlineH(c.KeyStr("left-sep"))

		if lens == LensL0 {
			renderL0LayersAndBatches(c, st, activeCap, selectedLayer)
			return
		}

		// Ancestor breadcrumb trail for selected node.
		if selectedID != 0 {
			chain := st.AncestorChain(selectedID)
			if len(chain) > 0 {
				if len(chain) > 4 {
					chain = chain[len(chain)-4:]
				}
				ui.Row(c.KeyStr("breadcrumb-bar")).
					W(ui.Fill).
					H(ui.Px(24)).
					Pad(ui.PadTRBL(0, 8, 0, 8)).
					Align(ui.AlignStart, ui.AlignCenter).
					Bg(ColWell).
					Clip(ui.ClipRect).
					Body(func() {
						nav.Breadcrumb(c.KeyStr("crumbs"), chain, func(c *ui.Ctx, h ui.Handle, nd ui.DevNodeInfo, bst nav.BreadcrumbItemState) {
							fg := ColTextMuted
							if bst.IsCurrent {
								fg = ColIce
							}
							lbl := nd.Kind
							if nd.TestID != "" {
								lbl = nd.TestID
							} else {
								lbl = fmt.Sprintf("%s#%d", nd.Kind, nd.ID)
							}
							h.H(ui.Px(18)).
								Pad(ui.PadTRBL(0, 4, 0, 4)).
								Radius(3).
								Align(ui.AlignCenter, ui.AlignCenter).
								Shrink(1).
								Body(func() {
									ui.Text(c, lbl, StyleMonoSmall()).
										Fg(fg).
										MaxLines(1).
										Truncate(ui.TruncateEnd).
										NoWrap(true)
								})
						}, nav.BreadcrumbOpts[ui.DevNodeInfo]{
							Label:  "Node ancestors",
							TestID: "devtools-breadcrumb",
							OnNavigate: func(nd ui.DevNodeInfo, _ int) {
								st.SelectNode(uint64(nd.ID))
							},
							RenderSeparator: func(c *ui.Ctx, _ int) {
								ui.Text(c, "›", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
							},
						}).W(ui.Fill).Gap(2).Align(ui.AlignStart, ui.AlignCenter)
					})
				HairlineH(c.KeyStr("crumb-sep"))
			}
		}

		// L2 TreeView inside vertical ScrollArea.
		treeSt := ui.Use(c.KeyStr("tree-state"), func() *collection.TreeState[uint64] {
			return collection.NewTreeState[uint64](focus.SelectionSingle)
		})
		expMem := ui.Use(c.KeyStr("tree-exp-mem"), func() *treeAutoExpandMem {
			return &treeAutoExpandMem{}
		})

		query := strings.TrimSpace(strings.ToLower(filterText))
		displayRoots := rootIDs
		var getChildren func(uint64) []uint64
		if query != "" {
			var filtered []uint64
			for _, n := range nodes {
				if nodeMatchesFilter(n, query) {
					filtered = append(filtered, uint64(n.ID))
				}
			}
			displayRoots = filtered
			getChildren = func(uint64) []uint64 { return nil }
		} else {
			getChildren = func(id uint64) []uint64 { return nodeChildren[id] }
			if len(rootIDs) > 0 && (!expMem.initDone || expMem.lastRev != rev) {
				if !expMem.initDone {
					treeSt.ExpandAll(rootIDs, getChildren)
					expMem.initDone = true
				}
				expMem.lastRev = rev
			}
		}

		if selectedID != 0 && !treeSt.Selection.IsSelected(selectedID) {
			treeSt.Selection.Select(selectedID)
		} else if selectedID == 0 && len(treeSt.Selection.Items()) > 0 {
			treeSt.Selection.Clear()
		}

		if len(displayRoots) == 0 {
			ui.Col(c.KeyStr("tree-empty")).
				W(ui.Fill).
				H(ui.Flex(1)).
				Align(ui.AlignCenter, ui.AlignCenter).
				Gap(6).
				Pad(ui.PadAll(16)).
				Body(func() {
					msg := "No L2 nodes captured yet"
					if query != "" {
						msg = fmt.Sprintf("No nodes match %q", filterText)
					}
					ui.Text(c, msg, StyleBody()).Fg(ColTextMuted)
					if query == "" {
						devPillButton(c.KeyStr("tree-sync-btn"), "Sync Tree", ColIce, ColIceFill, false, "devtools-tree-sync", func() {
							st.RefreshAll()
						})
					}
				})
			return
		}

		treeScroll := ui.Use(c.KeyStr("tree-scroll"), func() *ui.ScrollState {
			return ui.NewScrollState()
		})

		pane.ScrollArea(c.KeyStr("tree-scroll-area"), treeScroll, func(c *ui.Ctx) {
			collection.TreeView(c.KeyStr("l2-tree"), displayRoots, treeSt,
				func(c *ui.Ctx, h ui.Handle, id uint64, tState collection.TreeNodeState[uint64]) {
					nd, ok := nodeByID[id]
					if !ok {
						return
					}
					isSel := id == selectedID || tState.Selected
					isHov := id == hoveredID
					_, hasIssue := issueMap[id]

					rowBg := ColPlate
					if isSel {
						rowBg = ColActive
					} else if isHov {
						rowBg = ColHover
					}

					indent := float32(max(tState.Level-1, 0)) * 12
					h.W(ui.Fill).
						H(ui.Px(24)).
						Pad(ui.PadTRBL(0, 8, 0, 6+indent)).
						Gap(4).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Bg(rowBg).
						OnHover(func(entered bool) {
							if entered {
								st.HoverNode(id)
							} else if st.HoveredNodeID.Peek() == id {
								st.HoverNode(0)
							}
						}).
						OnClick(func(*ui.InputEvent) {
							st.SelectNode(id)
						}).
						Body(func() {
							// Left side: chevron, audit dot, kind chip, #ID, TestID, label/text.
							ui.Row(c.KeyStr("row-l")).
								Gap(4).
								Align(ui.AlignStart, ui.AlignCenter).
								W(ui.Flex(1)).
								Shrink(1).
								Body(func() {
									if tState.Expandable {
										glyph := "▸"
										if tState.Expanded {
											glyph = "▾"
										}
										ui.Box(c.KeyStr("chev")).
											Size(ui.Px(14), ui.Px(18)).
											Align(ui.AlignCenter, ui.AlignCenter).
											Cursor(input.CursorPointer).
											Input(ui.Input{
												Opaque: true,
												OnPointerDown: func(ev *ui.InputEvent) {
													ev.StopPropagation()
												},
												OnClick: func(ev *ui.InputEvent) {
													treeSt.Toggle(id)
													ev.StopPropagation()
												},
											}).
											Body(func() {
												ui.Text(c, glyph, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
											})
									} else {
										ui.Box(c.KeyStr("leaf-pad")).Size(ui.Px(14), ui.Px(18))
									}

									if hasIssue {
										ui.Box(c.KeyStr("warn-dot")).
											Size(ui.Px(6), ui.Px(6)).
											Radius(3).
											Bg(ColCoral)
									}

									kCol := KindColor(nd.Kind)
									ui.Text(c, nd.Kind, StyleMonoSmall()).Fg(kCol).NoWrap(true)
									ui.Text(c, fmt.Sprintf("#%d", nd.ID), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)

									if nd.TestID != "" {
										ui.Box(c.KeyStr("tid")).
											H(ui.Px(16)).
											Pad(ui.PadTRBL(0, 5, 0, 5)).
											Radius(3).
											Bg(ColIceSoft).
											Align(ui.AlignCenter, ui.AlignCenter).
											Shrink(1).
											Body(func() {
												ui.Text(c, fmt.Sprintf("%q", nd.TestID), StyleMonoSmall()).
													Fg(ColIce).
													MaxLines(1).
													Truncate(ui.TruncateEnd).
													NoWrap(true)
											})
									}

									desc := nd.Label
									if desc == "" {
										desc = nd.Text
									}
									if desc != "" {
										ui.Text(c, desc, StyleMuted()).
											Fg(ColTextMuted).
											MaxLines(1).
											Truncate(ui.TruncateEnd).
											NoWrap(true).
											Shrink(1)
									}
								})

							// Right side: hot rebuild badge, clickable LayerID badge, dimensions.
							ui.Row(c.KeyStr("row-r")).
								Gap(4).
								Align(ui.AlignEnd, ui.AlignCenter).
								Body(func() {
									if nd.RebuildCount > 1 {
										Chip(c.KeyStr("reb"), fmt.Sprintf("⚡%d", nd.RebuildCount), ColAmber, ColAmberFill)
									}
									if nd.LayerID != 0 {
										layerID := nd.LayerID
										ui.Box(c.KeyStr("lay")).
											H(ui.Px(16)).
											Pad(ui.PadTRBL(0, 5, 0, 5)).
											Radius(3).
											Bg(ColAmberFill).
											Border(ui.Border{Width: 1, Color: ColHairline}).
											Align(ui.AlignCenter, ui.AlignCenter).
											Cursor(input.CursorPointer).
											Input(ui.Input{
												Opaque: true,
												OnPointerDown: func(ev *ui.InputEvent) {
													ev.StopPropagation()
												},
												OnClick: func(ev *ui.InputEvent) {
													st.JumpToLayer(layerID)
													ev.StopPropagation()
												},
											}).
											Body(func() {
												ui.Text(c, fmt.Sprintf("L%d", layerID), StyleMonoSmall()).Fg(ColOrange).NoWrap(true)
											})
									}
									dims := fmt.Sprintf("%.0f×%.0f", nd.Bounds.W, nd.Bounds.H)
									ui.Text(c, dims, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
								})
						})
				},
				collection.TreeOpts[uint64]{
					Label:         "L2 UI Node Tree",
					TestID:        "devtools-node-tree",
					SelectionMode: focus.SelectionSingle,
					GetChildren:   getChildren,
					ItemLabel: func(id uint64) string {
						if n, ok := nodeByID[id]; ok {
							return fmt.Sprintf("%s#%d %s", n.Kind, n.ID, n.TestID)
						}
						return fmt.Sprintf("#%d", id)
					},
					OnChange: func(sel []uint64) {
						if len(sel) > 0 && sel[0] != st.SelectedNodeID.Peek() {
							st.SelectNode(sel[0])
						}
					},
				},
			).W(ui.Fill)
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 7,
			Label:         "Node tree scroll",
			TestID:        "devtools-tree-scroll",
			RenderVBar:    devScrollVBar,
		}).W(ui.Fill).H(ui.Flex(1))
	})
}

func nodeMatchesFilter(n ui.DevNodeInfo, q string) bool {
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(n.Kind), q) ||
		strings.Contains(strings.ToLower(n.TestID), q) ||
		strings.Contains(strings.ToLower(n.Label), q) ||
		strings.Contains(strings.ToLower(n.Text), q) {
		return true
	}
	idStr := fmt.Sprintf("#%d", n.ID)
	if strings.Contains(idStr, q) || strings.Contains(fmt.Sprintf("%d", n.ID), q) {
		return true
	}
	scopeStr := fmt.Sprintf("scope:%d", n.ScopeID)
	if strings.Contains(scopeStr, q) {
		return true
	}
	if n.LayerID != 0 && strings.Contains(fmt.Sprintf("l%d", n.LayerID), q) {
		return true
	}
	return false
}

func renderL0LayersAndBatches(c *ui.Ctx, st *Store, capSum ctl.FrameCaptureSummary, selectedLayer uint32) {
	l0Scroll := ui.Use(c.KeyStr("l0-scroll"), func() *ui.ScrollState {
		return ui.NewScrollState()
	})

	// Build parent -> child layers for indented hierarchy display.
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

	ui.Col(c.KeyStr("l0-root")).Fill().Body(func() {
		// Capture header strip.
		ui.Row(c.KeyStr("l0-cap-bar")).
			W(ui.Fill).
			H(ui.Px(30)).
			Pad(ui.PadTRBL(0, 8, 0, 8)).
			Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Bg(ColWell).
			Body(func() {
				capTitle := "No active FramePlan capture"
				if capSum.CaptureID != 0 {
					capTitle = fmt.Sprintf("Cap #%d · %d prims · %d batches", capSum.CaptureID, capSum.PrimCount, capSum.BatchCount)
				}
				ui.Text(c, capTitle, StyleMonoSmall()).
					Fg(ColEmerald).
					MaxLines(1).
					Truncate(ui.TruncateEnd).
					NoWrap(true).
					Shrink(1)

				ui.Row(c.KeyStr("l0-cap-acts")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
					devPillButton(c.KeyStr("cap-now"), "Capture", ColIce, ColIceFill, false, "devtools-l0-capture", func() {
						_ = st.CaptureFrameNow()
					})
					if capSum.CaptureID != 0 {
						devPillButton(c.KeyStr("open-xray"), "X-Ray →", ColEmerald, ColEmeraldFill, false, "devtools-l0-jump-capture", func() {
							st.JumpToCapture(capSum.CaptureID)
						})
					}
				})
			})
		HairlineH(c.KeyStr("l0-cap-sep"))

		pane.ScrollArea(c.KeyStr("l0-scroll-area"), l0Scroll, func(c *ui.Ctx) {
			ui.Col(c.KeyStr("l0-body")).W(ui.Fill).Body(func() {
				SectionHeader(c.KeyStr("hdr-layers"), fmt.Sprintf("L0 SCENE LAYERS (%d)", len(orderedLayers)), nil)
				if len(orderedLayers) == 0 {
					ui.Box(c.KeyStr("layers-empty")).W(ui.Fill).Pad(ui.PadAll(10)).Body(func() {
						ui.Text(c, "Capture a frame to inspect L0 layers", StyleMuted()).Fg(ColTextDim)
					})
				} else {
					for i, fl := range orderedLayers {
						l := fl.layer
						isSel := l.ID == selectedLayer
						bg := ColPlate
						if isSel {
							bg = ColActive
						}
						indent := float32(fl.depth) * 14
						layerID := l.ID
						ui.Row(c.KeyInt(i)).
							W(ui.Fill).
							H(ui.Px(26)).
							Pad(ui.PadTRBL(0, 8, 0, 8+indent)).
							Gap(6).
							Align(ui.AlignSpaceBetween, ui.AlignCenter).
							Bg(bg).
							Cursor(input.CursorPointer).
							OnClick(func(*ui.InputEvent) {
								st.SelectedLayerID.Set(layerID)
							}).
							Body(func() {
								ui.Row(c.KeyStr("ll")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).Body(func() {
									Chip(c.KeyStr("lid"), fmt.Sprintf("L%d", l.ID), ColOrange, ColAmberFill)
									ui.Text(c, fmt.Sprintf("%dp", l.PrimCount), StyleMonoSmall()).Fg(ColText).NoWrap(true)
									if l.Clip != "" {
										Chip(c.KeyStr("lclip"), l.Clip, ColAmber, ColWell)
									}
									if l.Opacity < 1 {
										ui.Text(c, fmt.Sprintf("α%.2f", l.Opacity), StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
									}
									if !l.Visible {
										Chip(c.KeyStr("lhid"), "hidden", ColCoral, ColCoralFill)
									}
								})
								if nid, ok := st.FindNodeForLayer(l.ID); ok {
									devPillButton(c.KeyStr("to-l2"), fmt.Sprintf("→ #%d", nid), ColIce, ColIceSoft, false, fmt.Sprintf("devtools-layer-l2-%d", l.ID), func() {
										st.ActiveLens.Set(LensL2)
										st.SelectNode(nid)
									})
								}
							})
					}
				}

				HairlineH(c.KeyStr("l0-mid-sep"))
				SectionHeader(c.KeyStr("hdr-batches"), fmt.Sprintf("GPU DRAW BATCHES (%d)", len(capSum.Batches)), nil)
				if len(capSum.Batches) == 0 {
					ui.Box(c.KeyStr("batches-empty")).W(ui.Fill).Pad(ui.PadAll(10)).Body(func() {
						ui.Text(c, "No batches in active capture", StyleMuted()).Fg(ColTextDim)
					})
				} else {
					for i, b := range capSum.Batches {
						layerID := b.LayerID
						ui.Row(c.KeyInt(10000+i)).
							W(ui.Fill).
							H(ui.Px(26)).
							Pad(ui.PadTRBL(0, 8, 0, 8)).
							Gap(6).
							Align(ui.AlignSpaceBetween, ui.AlignCenter).
							Bg(ColPlate).
							Body(func() {
								ui.Row(c.KeyStr("bl")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).Body(func() {
									ui.Text(c, fmt.Sprintf("#%d", b.Index), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
									Chip(c.KeyStr("bk"), b.Kind, ColBlue, ColIceSoft)
									ui.Text(c, fmt.Sprintf("%dp", b.PrimCount), StyleMonoSmall()).Fg(ColText).NoWrap(true)
									if b.BreakReason != "" {
										Chip(c.KeyStr("br"), b.BreakReason, ColAmber, ColAmberFill)
									}
								})
								devPillButton(c.KeyStr("b-lay"), fmt.Sprintf("L%d", layerID), ColOrange, ColWell, false, "", func() {
									st.SelectedLayerID.Set(layerID)
									if nid, ok := st.FindNodeForLayer(layerID); ok {
										st.SelectNode(nid)
									}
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
	selectedID := st.SelectedNodeID.Get(c)

	st.mu.RLock()
	node, hasNode := st.NodeByID[selectedID]
	nodeCount := len(st.Nodes)
	issueCount := len(st.AuditLayout.Issues)
	roots := st.RootIDs
	st.mu.RUnlock()

	ui.Col(c.KeyStr("right-pane")).Fill().Bg(ColPlate).Body(func() {
		// Inspector header.
		ui.Row(c.KeyStr("insp-hdr")).
			W(ui.Fill).
			H(ui.Px(34)).
			Pad(ui.PadTRBL(0, 10, 0, 10)).
			Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Bg(ColChrome).
			Body(func() {
				if hasNode {
					ui.Row(c.KeyStr("ih-l")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).Body(func() {
						Chip(c.KeyStr("ih-kind"), node.Kind, KindColor(node.Kind), ColWell)
						ui.Text(c, fmt.Sprintf("#%d", node.ID), StyleMono()).Fg(ColText).NoWrap(true)
						if node.TestID != "" {
							Chip(c.KeyStr("ih-tid"), fmt.Sprintf("%q", node.TestID), ColIce, ColIceSoft)
						}
						if node.ScopeID != 0 {
							ui.Text(c, fmt.Sprintf("S%d", node.ScopeID), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
						}
					})
					ui.Row(c.KeyStr("ih-r")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
						if node.RebuildCount > 1 {
							Chip(c.KeyStr("ih-reb"), fmt.Sprintf("⚡%d", node.RebuildCount), ColAmber, ColAmberFill)
						}
						if node.LayerID != 0 {
							lid := node.LayerID
							devPillButton(c.KeyStr("ih-lay"), fmt.Sprintf("L%d", lid), ColOrange, ColAmberFill, false, "devtools-insp-layer-btn", func() {
								st.JumpToLayer(lid)
							})
						}
					})
				} else {
					ui.Text(c, "NODE INSPECTOR", StyleSection()).Fg(ColTextMuted).NoWrap(true)
					ui.Text(c, fmt.Sprintf("%d nodes · %d issues", nodeCount, issueCount), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
				}
			})

		HairlineH(c.KeyStr("insp-sep"))

		if !hasNode {
			ui.Col(c.KeyStr("insp-empty")).
				W(ui.Fill).
				H(ui.Flex(1)).
				Align(ui.AlignCenter, ui.AlignCenter).
				Gap(8).
				Pad(ui.PadAll(18)).
				Body(func() {
					RenderEtchMark(c.KeyStr("empty-mark"), 28, ColIce)
					ui.Text(c, "Select an L2 node to inspect Box Model & Live Edit", StyleBody()).Fg(ColTextMuted)
					ui.Row(c.KeyStr("empty-acts")).Gap(8).Align(ui.AlignCenter, ui.AlignCenter).Body(func() {
						if len(roots) > 0 {
							firstRoot := roots[0]
							devPillButton(c.KeyStr("sel-root"), fmt.Sprintf("Inspect Root #%d", firstRoot), ColIce, ColIceFill, false, "devtools-select-root", func() {
								st.SelectNode(firstRoot)
							})
						}
						devPillButton(c.KeyStr("sync-all"), "Refresh Snapshot", ColTextMuted, ColWell, false, "devtools-insp-refresh", func() {
							st.RefreshAll()
						})
					})
				})
			return
		}

		inspScroll := ui.Use(c.KeyStr("insp-scroll"), func() *ui.ScrollState {
			return ui.NewScrollState()
		})

		pane.ScrollArea(c.KeyStr("insp-scroll-area"), inspScroll, func(c *ui.Ctx) {
			ui.Col(c.KeyStr("insp-content")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(8).
				Body(func() {
					renderBoxModelSection(c, st, node)
					renderLiveEditSection(c, st, node)
				})
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 7,
			Label:         "Node inspector details",
			TestID:        "devtools-inspector-scroll",
			RenderVBar:    devScrollVBar,
		}).W(ui.Fill).H(ui.Flex(1))
	})
}
