package devtools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type flatElemRow struct {
	id       uint64
	depth    int
	hasKids  bool
	expanded bool
	hasIssue bool
}

type treeExpandMem struct {
	expanded     map[uint64]bool
	expVer       *ui.State[uint64]
	initDone     bool
	lastSel      uint64
	lastScrollID uint64
	lastRootCnt  int

	cachedRev    uint64
	cachedQ      string
	cachedExp    uint64
	cachedNodes  int
	cachedIssues int
	rows         []flatElemRow
	flatVer      uint64
}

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

func renderElementsTab(c *ui.Ctx, st *Store) {
	splitRatioH := ui.Use(c.KeyStr("elements-split-ratio-h"), func() *ui.State[float32] {
		return ui.NewState[float32](0.50)
	})
	splitRatioV := ui.Use(c.KeyStr("elements-split-ratio-v"), func() *ui.State[float32] {
		return ui.NewState[float32](0.54)
	})

	ui.Responsive(c.KeyStr("elements-resp"), func(c *ui.Ctx, w, _ float32) {
		_ = st.Rev.Get(c)
		vertical := w < 620
		key := "elements-split-h"
		ratio := splitRatioH
		orient := focus.Horizontal
		minFirst, minSecond := float32(220), float32(240)
		defRatio := float32(0.50)
		if vertical {
			key = "elements-split-v"
			ratio = splitRatioV
			orient = focus.Vertical
			minFirst, minSecond = 120, 140
			defRatio = 0.54
		}

		pane.SplitPane(
			c.KeyStr(key),
			ratio,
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
				Orientation:  orient,
				MinFirst:     minFirst,
				MinSecond:    minSecond,
				SashSize:     4,
				DefaultRatio: defRatio,
				Label:        "Elements inspector split",
				TestID:       "devtools-elements-split",
			},
		).Fill()
	})
}

func renderElementsLeftPane(c *ui.Ctx, st *Store) {
	_ = st.Rev.Get(c)
	lens := st.ActiveLens.Get(c)
	selectedID := st.SelectedNodeID.Get(c)
	var pinnedFlexRev uint64
	if st.PinnedFlexRev != nil {
		pinnedFlexRev = st.PinnedFlexRev.Get(c)
	}
	selectedLayer := st.SelectedLayerID.Get(c)
	filterText := st.TreeFilter.Get(c)
	var jumpFocus JumpFocus
	if st.JumpFocus != nil {
		jumpFocus = st.JumpFocus.Get(c)
	}
	var spotlightNodeID uint64
	if jumpFocus.Tab == TabElements && strings.HasPrefix(jumpFocus.TargetKey, "node:") {
		if id, err := strconv.ParseUint(strings.TrimPrefix(jumpFocus.TargetKey, "node:"), 10, 64); err == nil {
			spotlightNodeID = id
		}
	}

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
		// 30px toolbar: L2 | L1 | L0 lens toggle, slim filter, node count, !N warning jump.
		ui.Row(c.KeyStr("left-toolbar")).
			W(ui.Fill).
			H(ui.Px(SubbarH)).
			Pad(ui.PadTRBL(0, 8, 0, 8)).
			Gap(6).
			Align(ui.AlignStart, ui.AlignCenter).
			Bg(ColChrome).
			Clip(ui.ClipRect).
			Body(func() {
				renderLensToggle(c.KeyStr("lens"), st, st.ActiveLens, lens).Shrink(0)

				edit.TextInput(c.KeyStr("tree-filter"), st.TreeFilter, edit.TextInputOpts{
					Purpose:          input.TextPurposeSearch,
					Placeholder:      "Filter...",
					Style:            StyleMonoSmall(),
					TextColor:        &ColText,
					PlaceholderColor: &ColTextDim,
					Label:            "Filter elements",
					TestID:           "devtools-tree-filter",
				}).
					W(ui.Flex(1)).
					Shrink(1).
					MinW(ui.Px(0)).
					H(ui.Px(22)).
					Pad(ui.PadTRBL(0, 7, 0, 7)).
					Radius(CtrlRadius - 1).
					Bg(ColWell).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					FocusBorder(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.75)}).
					LookTransition().
					Align(ui.AlignStart, ui.AlignCenter).
					Clip(ui.ClipRounded)

				countLbl := fmt.Sprintf("%d", len(nodes))
				if lens == LensL0 {
					countLbl = fmt.Sprintf("%dL/%dB", len(activeCap.Layers), len(activeCap.Batches))
				} else if lens == LensL1 {
					countLbl = "L1"
				}
				ui.Text(c, countLbl, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true).Shrink(0)

				if len(auditIssues) > 0 {
					firstIssueID := auditIssues[0].NodeID
					ui.Row(c.KeyStr("audit-jump")).
						H(ui.Px(18)).
						Pad(ui.PadTRBL(0, 5, 0, 5)).
						Radius(3).
						Bg(ColCoralFill).
						HoverBg(ColCoral.WithAlpha(0.28)).
						Border(ui.Border{Width: 1, Color: ColCoral.WithAlpha(0.4)}).
						LookTransition().
						Align(ui.AlignCenter, ui.AlignCenter).
						Shrink(0).
						Cursor(input.CursorPointer).
						OnClick(func(*ui.InputEvent) {
							st.JumpToElement(firstIssueID)
						}).
						Access(ui.Access{
							Role:    input.RoleButton,
							Label:   fmt.Sprintf("%d layout issues", len(auditIssues)),
							TestID:  "devtools-audit-jump",
							Actions: input.ActionPress,
							OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
								if kind == input.AccessPress {
									st.JumpToElement(firstIssueID)
									return true
								}
								return false
							},
						}).
						Body(func() {
							ui.Text(c, fmt.Sprintf("!%d", len(auditIssues)), StyleMonoSmall()).Fg(ColCoral).NoWrap(true)
						})
				}
			})

		HairlineH(c.KeyStr("left-sep"))

		if lens == LensL1 {
			renderL1LensList(c, st)
			return
		}
		if lens == LensL0 {
			renderL0LayersAndBatches(c, st, activeCap, selectedLayer)
			return
		}

		// Expansion state & memoized flat rows for VirtualList.
		mem := ui.Use(c.KeyStr("tree-exp-mem"), func() *treeExpandMem {
			return &treeExpandMem{
				expanded: make(map[uint64]bool),
				expVer:   ui.NewState[uint64](0),
			}
		})
		expVer := mem.expVer.Get(c)

		query := strings.TrimSpace(strings.ToLower(filterText))

		if len(rootIDs) > 0 && (!mem.initDone || mem.lastRootCnt == 0) {
			expandDefaultLevels(mem.expanded, rootIDs, nodeChildren, 2)
			expandAncestors(mem.expanded, nodeByID, selectedID)
			mem.initDone = true
			mem.lastRootCnt = len(rootIDs)
			mem.cachedRev = ^uint64(0) // force re-flatten
		} else if len(rootIDs) == 0 {
			mem.lastRootCnt = 0
		}

		if selectedID != 0 && selectedID != mem.lastSel {
			if expandAncestors(mem.expanded, nodeByID, selectedID) {
				expVer++
				mem.expVer.Set(expVer)
			}
			mem.lastSel = selectedID
		} else if selectedID == 0 {
			mem.lastSel = 0
		}

		if mem.cachedRev != rev || mem.cachedQ != query || mem.cachedExp != expVer ||
			mem.cachedNodes != len(nodes) || mem.cachedIssues != len(auditIssues) {
			mem.rows = buildFlatElemRows(nodes, rootIDs, nodeByID, nodeChildren, issueMap, mem.expanded, query)
			mem.cachedRev = rev
			mem.cachedQ = query
			mem.cachedExp = expVer
			mem.cachedNodes = len(nodes)
			mem.cachedIssues = len(auditIssues)
			mem.flatVer++
		}

		flatRows := mem.rows

		if len(flatRows) == 0 {
			ui.Col(c.KeyStr("tree-empty")).
				W(ui.Fill).
				H(ui.Flex(1)).
				Align(ui.AlignCenter, ui.AlignCenter).
				Gap(6).
				Pad(ui.PadAll(12)).
				Body(func() {
					msg := "No L2 nodes captured yet"
					if query != "" {
						msg = fmt.Sprintf("No nodes match %q", filterText)
					}
					ui.Text(c, msg, StyleMuted()).Fg(ColTextMuted)
					if query == "" {
						DevButton(c.KeyStr("tree-sync-btn"), "Sync Tree", BtnSecondary, DevButtonOpts{
							Icon:      icon.Refresh,
							HasIcon:   true,
							Compact:   true,
							TestID:    "devtools-tree-sync",
							AriaLabel: "Sync L2 element tree",
						}, func() {
							st.RefreshAll()
						})
					}
				})
		} else {
			treeScroll := ui.Use(c.KeyStr("tree-scroll"), func() *ui.ScrollState {
				return ui.NewScrollState()
			})

			if selectedID != 0 && selectedID != mem.lastScrollID {
				mem.lastScrollID = selectedID
				for idx, r := range flatRows {
					if r.id == selectedID {
						ensureRowVisible(treeScroll, idx, 20)
						break
					}
				}
			} else if selectedID == 0 {
				mem.lastScrollID = 0
			}

			// Never include HoveredNodeID in VirtualList Version: hover must not rebuild row
			// subtrees or drop in-flight pointer clicks across tree rows and badges.
			vlVer := mem.flatVer ^ (selectedID * 0x9e3779b97f4a7c15) ^ (pinnedFlexRev * 0xc2b2ae3d27d4eb4f) ^ (spotlightNodeID * 0x517cc1b727220a95)

			ui.Box(c.KeyStr("tree-vl-box")).
				W(ui.Fill).
				H(ui.Flex(1)).
				Clip(ui.ClipRect).
				OnHover(func(entered bool) {
					if !entered {
						st.HoverNode(0)
					}
				}).
				Body(func() {
					collection.VirtualList(c.KeyStr("l2-vlist"), collection.VirtualListOpts{
						Scroll:    treeScroll,
						ItemCount: len(flatRows),
						RowHeight: 20,
						Overscan:  6,
						Version:   vlVer,
						Label:     "L2 UI Node Tree",
						TestID:    "devtools-node-tree",
						AccessChild: func(idx int) input.AccessNode {
							if idx < 0 || idx >= len(flatRows) {
								return input.AccessNode{}
							}
							r := flatRows[idx]
							nd, ok := nodeByID[r.id]
							lbl := fmt.Sprintf("#%d", r.id)
							if ok {
								lbl = fmt.Sprintf("%s#%d %s", nd.Kind, nd.ID, nd.TestID)
							}
							var states input.AccessStates = input.AccessSelectable | input.AccessFocusable
							if r.id == selectedID {
								states |= input.AccessSelected
							}
							return input.AccessNode{
								Role:   input.RoleTreeItem,
								Label:  lbl,
								States: states,
							}
						},
						OnActivate: func(idx int) {
							if idx >= 0 && idx < len(flatRows) {
								st.SelectNode(flatRows[idx].id)
							}
						},
						RenderRow: func(c *ui.Ctx, h ui.Handle, idx int) {
							if idx < 0 || idx >= len(flatRows) {
								return
							}
							row := flatRows[idx]
							nd, ok := nodeByID[row.id]
							if !ok {
								return
							}
							rowID := row.id
							isSel := rowID == selectedID
							isSpot := spotlightNodeID != 0 && rowID == spotlightNodeID

							rowBg := ColPlate
							if isSpot {
								rowBg = ColIceFill.WithAlpha(0.75)
							} else if isSel {
								rowBg = ColActive
							}

							indent := float32(row.depth) * 12
							rh := h.W(ui.Fill).
								H(ui.Px(20)).
								Pad(ui.PadTRBL(0, 6, 0, 4+indent)).
								Gap(4).
								Align(ui.AlignSpaceBetween, ui.AlignCenter).
								Bg(rowBg)
							if isSpot {
								rh = rh.Border(ui.Border{Sides: [4]float32{0, 0, 0, 2.5}, Color: ColIce})
							} else if !isSel {
								rh = rh.HoverBg(ColHover).LookTransition()
							}
							rh.
								Cursor(input.CursorPointer).
								OnHover(func(entered bool) {
									if entered {
										st.HoverNode(rowID)
									} else if st.HoveredNodeID.Peek() == rowID {
										st.HoverNode(0)
									}
								}).
								OnClick(func(*ui.InputEvent) {
									st.SelectNode(rowID)
								}).
								Access(ui.Access{
									Role:  input.RoleTreeItem,
									Label: fmt.Sprintf("%s#%d %s", nd.Kind, nd.ID, nd.TestID),
								}).
								Body(func() {
									renderTreeRowLeft(c, nd, row, mem)
									renderTreeRowBadges(c, st, nd, row)
								})
						},
					}).Fill()
				})
		}

		// 22px horizontal-scrollable Breadcrumb bar at the bottom of the Tree pane.
		if selectedID != 0 {
			chain := st.AncestorChain(selectedID)
			if len(chain) > 0 {
				renderTreeBreadcrumbBar(c, st, chain)
			}
		}
	})
}

func renderLensToggle(c *ui.Ctx, st *Store, active *ui.State[TreeLens], cur TreeLens) ui.Handle {
	return ui.Row(c).
		H(ui.Px(22)).
		Pad(ui.PadAll(2)).
		Gap(1).
		Radius(CtrlRadius).
		Bg(ColWell).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Align(ui.AlignStart, ui.AlignCenter).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Inspector lens",
			TestID: "devtools-lens-switch",
		}).
		Body(func() {
			for _, item := range []struct {
				lens   TreeLens
				label  string
				testID string
			}{
				{LensL2, "L2", "devtools-lens-l2"},
				{LensL1, "L1", "devtools-lens-l1"},
				{LensL0, "L0", "devtools-lens-l0"},
			} {
				it := item
				sel := cur == it.lens
				fg := ColTextMuted
				bg := ui.Color{}
				if sel {
					fg = ColTextStrong
					bg = ColActive
				}
				btn := ui.Row(c.KeyStr(it.label)).
					H(ui.Px(16)).
					Pad(ui.PadTRBL(0, 6, 0, 6)).
					Radius(CtrlRadius - 2).
					Align(ui.AlignCenter, ui.AlignCenter).
					Cursor(input.CursorPointer)
				if bg.A > 0 {
					btn = btn.Bg(bg)
				} else {
					btn = btn.HoverBg(ColHover)
				}
				btn.
					OnClick(func(*ui.InputEvent) {
						active.Set(it.lens)
						if it.lens == LensL1 && st != nil && !st.HasL1State() {
							_ = st.RefreshL1()
						}
					}).
					Access(ui.Access{
						Role:    input.RoleButton,
						Label:   it.label,
						TestID:  it.testID,
						Actions: input.ActionPress,
						OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
							if kind == input.AccessPress {
								active.Set(it.lens)
								if it.lens == LensL1 && st != nil && !st.HasL1State() {
									_ = st.RefreshL1()
								}
								return true
							}
							return false
						},
					}).
					Body(func() {
						ui.Text(c, it.label, StyleMonoSmall()).Fg(fg).NoWrap(true)
					})
			}
		})
}

func renderTreeRowLeft(c *ui.Ctx, nd ui.DevNodeInfo, row flatElemRow, mem *treeExpandMem) {
	ui.Row(c.KeyStr("rl")).
		W(ui.Flex(1)).
		Shrink(1).
		MinW(ui.Px(0)).
		Gap(2).
		Align(ui.AlignStart, ui.AlignCenter).
		Body(func() {
			if row.hasKids {
				chevIco := icon.ChevronRight
				if row.expanded {
					chevIco = icon.ChevronDown
				}
				rowID := row.id
				ui.Box(c.KeyStr("chev")).
					Size(ui.Px(14), ui.Px(16)).
					Align(ui.AlignCenter, ui.AlignCenter).
					Cursor(input.CursorPointer).
					Input(ui.Input{
						Opaque: true,
						OnPointerDown: func(ev *ui.InputEvent) {
							ev.StopPropagation()
						},
						OnClick: func(ev *ui.InputEvent) {
							if mem.expanded[rowID] {
								delete(mem.expanded, rowID)
							} else {
								mem.expanded[rowID] = true
							}
							mem.expVer.Set(mem.expVer.Peek() + 1)
							ev.StopPropagation()
						},
					}).
					Body(func() {
						icon.Icon(c.KeyStr("ico"), chevIco, icon.IconOpts{
							Size:  11,
							Color: ColTextMuted,
						})
					})
			} else {
				ui.Spacer(c.KeyStr("leaf-sp")).Size(ui.Px(14), ui.Px(16))
			}

			var spans [7]ui.TextSpan
			n := 0
			spans[n] = ui.TextSpan{Text: "<", Color: ColTextDim}
			n++
			spans[n] = ui.TextSpan{Text: nd.Kind, Color: KindColor(nd.Kind)}
			n++
			spans[n] = ui.TextSpan{Text: fmt.Sprintf("#%d", nd.ID), Color: ColTextDim}
			n++
			if nd.TestID != "" {
				spans[n] = ui.TextSpan{Text: " #" + nd.TestID, Color: ColIce}
				n++
			} else {
				desc := nd.Text
				if desc == "" {
					desc = nd.Label
				}
				if desc != "" {
					if len(desc) > 28 {
						desc = desc[:27] + "…"
					}
					spans[n] = ui.TextSpan{Text: fmt.Sprintf(" %q", desc), Color: ColStr}
					n++
				}
			}
			spans[n] = ui.TextSpan{Text: fmt.Sprintf(" %.0f×%.0f", nd.Bounds.W, nd.Bounds.H), Color: ColTextDim}
			n++
			spans[n] = ui.TextSpan{Text: ">", Color: ColTextDim}
			n++

			ui.RichText(c.KeyStr("rt"), spans[:n]...).
				TextStyle(StyleMonoSmall()).
				NoWrap(true).
				Truncate(ui.TruncateEnd).
				Shrink(1).
				MinW(ui.Px(0))
		})
}

func renderTreeRowBadges(c *ui.Ctx, st *Store, nd ui.DevNodeInfo, row flatElemRow) {
	hasFlex := nd.FlexDir != ""
	hasScroll := nd.Kind == "Scroll" || nd.ContentW > 0 || nd.ContentH > 0
	if !hasFlex && !hasScroll && !row.hasIssue {
		return
	}
	ui.Row(c.KeyStr("rr")).
		Gap(3).
		Shrink(0).
		Align(ui.AlignEnd, ui.AlignCenter).
		Body(func() {
			if hasFlex {
				renderFlexToggleBadge(c.KeyStr("flx"), st, nd)
			}
			if hasScroll {
				renderMiniBadge(c.KeyStr("scr"), "scroll", ColUnripe, ColUnripeSurface)
			}
			if row.hasIssue {
				renderMiniBadge(c.KeyStr("iss"), "!", ColCoral, ColCoralFill)
			}
		})
}

func renderFlexToggleBadge(c *ui.Ctx, st *Store, nd ui.DevNodeInfo) {
	nodeID := uint64(nd.ID)
	pinned := st != nil && st.IsFlexPinned(nodeID)
	fg := ColHalo
	var bg ui.Color
	borderCol := ColHaloMuted
	var toggleStates input.AccessStates = input.AccessFocusable
	if pinned {
		fg = ColTextStrong
		bg = ColHaloSurface
		borderCol = ColHalo
		toggleStates |= input.AccessChecked
	}

	b := ui.Box(c).
		H(ui.Px(14)).
		Pad(ui.PadTRBL(0, 5, 0, 5)).
		Radius(3).
		Border(ui.Border{Width: 1, Color: borderCol}).
		Cursor(input.CursorPointer).
		Align(ui.AlignCenter, ui.AlignCenter)
	if bg != (ui.Color{}) {
		b = b.Bg(bg)
	}
	if !pinned {
		b = b.HoverBg(ColHaloSurface.WithAlpha(0.55)).LookTransition()
	}
	b.Input(ui.Input{
		Opaque: true,
		OnPointerDown: func(ev *ui.InputEvent) {
			ev.StopPropagation()
		},
		OnClick: func(ev *ui.InputEvent) {
			if st != nil {
				st.TogglePinnedFlex(nodeID)
			}
			ev.StopPropagation()
		},
	}).
		Access(ui.Access{
			Role:    input.RoleButton,
			Label:   fmt.Sprintf("Toggle flex overlay for %s #%d", nd.Kind, nd.ID),
			TestID:  fmt.Sprintf("devtools-flex-toggle-%d", nd.ID),
			States:  toggleStates,
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if kind == input.AccessPress && st != nil {
					st.TogglePinnedFlex(nodeID)
					return true
				}
				return false
			},
		}).
		Body(func() {
			ui.Text(c, "flex", StyleMonoSmall()).Fg(fg).NoWrap(true)
		})
}

func renderMiniBadge(c *ui.Ctx, label string, fg, bg ui.Color) {
	ui.Box(c).
		H(ui.Px(14)).
		Pad(ui.PadTRBL(0, 4, 0, 4)).
		Radius(3).
		Bg(bg).
		Align(ui.AlignCenter, ui.AlignCenter).
		Body(func() {
			ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap(true)
		})
}

func renderTreeBreadcrumbBar(c *ui.Ctx, st *Store, chain []ui.DevNodeInfo) {
	if len(chain) > 5 {
		chain = chain[len(chain)-5:]
	}
	crumbScroll := ui.Use(c.KeyStr("crumb-scroll"), func() *ui.ScrollState {
		return ui.NewScrollState()
	})
	HairlineH(c.KeyStr("crumb-sep"))
	ui.Row(c.KeyStr("breadcrumb-bar")).
		W(ui.Fill).
		H(ui.Px(22)).
		Pad(ui.PadTRBL(0, 6, 0, 6)).
		Gap(3).
		Bg(ColWell).
		Align(ui.AlignStart, ui.AlignCenter).
		Clip(ui.ClipRect).
		ScrollState(crumbScroll, ui.ScrollOpts{Axes: ui.ScrollHorizontal}).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Node ancestors",
			TestID: "devtools-breadcrumb",
		}).
		Body(func() {
			lastIdx := len(chain) - 1
			for i, item := range chain {
				nd := item
				isCur := i == lastIdx
				if i > 0 {
					ui.Text(c.KeyInt(1000+i), "›", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Shrink(0)
				}
				lbl := fmt.Sprintf("%s#%d", nd.Kind, nd.ID)
				if nd.TestID != "" {
					lbl = fmt.Sprintf("%s#%s", nd.Kind, nd.TestID)
				}
				fg := ColTextMuted
				if isCur {
					fg = ColIce
				}
				ui.Box(c.KeyInt(i)).
					H(ui.Px(18)).
					Pad(ui.PadTRBL(0, 4, 0, 4)).
					Radius(3).
					HoverBg(ColHover).
					LookTransition().
					Align(ui.AlignCenter, ui.AlignCenter).
					Shrink(0).
					Cursor(input.CursorPointer).
					OnClick(func(*ui.InputEvent) {
						st.SelectNode(uint64(nd.ID))
					}).
					Body(func() {
						ui.Text(c, lbl, StyleMonoSmall()).Fg(fg).NoWrap(true)
					})
			}
		})
}

func expandDefaultLevels(expanded map[uint64]bool, rootIDs []uint64, children map[uint64][]uint64, maxDepth int) {
	var walk func(ids []uint64, depth int, seen map[uint64]bool)
	seen := make(map[uint64]bool, 64)
	walk = func(ids []uint64, depth int, seen map[uint64]bool) {
		if depth >= maxDepth {
			return
		}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			if len(children[id]) > 0 {
				expanded[id] = true
				walk(children[id], depth+1, seen)
			}
		}
	}
	walk(rootIDs, 0, seen)
}

func expandAncestors(expanded map[uint64]bool, nodeByID map[uint64]ui.DevNodeInfo, targetID uint64) bool {
	changed := false
	cur := targetID
	for steps := 0; cur != 0 && steps < 64; steps++ {
		nd, ok := nodeByID[cur]
		if !ok {
			break
		}
		pid := uint64(nd.Parent)
		if pid != 0 && !expanded[pid] {
			expanded[pid] = true
			changed = true
		}
		cur = pid
	}
	return changed
}

func buildFlatElemRows(
	nodes []ui.DevNodeInfo,
	rootIDs []uint64,
	nodeByID map[uint64]ui.DevNodeInfo,
	nodeChildren map[uint64][]uint64,
	issueMap map[uint64]ctl.LayoutIssue,
	expanded map[uint64]bool,
	query string,
) []flatElemRow {
	if query != "" {
		rows := make([]flatElemRow, 0, 32)
		for _, n := range nodes {
			if nodeMatchesFilter(n, query) {
				id := uint64(n.ID)
				_, hasIssue := issueMap[id]
				rows = append(rows, flatElemRow{
					id:       id,
					depth:    0,
					hasIssue: hasIssue,
				})
			}
		}
		return rows
	}

	rows := make([]flatElemRow, 0, min(len(nodes), 256))
	seen := make(map[uint64]bool, len(nodes))
	var walk func(ids []uint64, depth int)
	walk = func(ids []uint64, depth int) {
		if depth > 64 {
			return
		}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			if _, ok := nodeByID[id]; !ok {
				continue
			}
			seen[id] = true
			kids := nodeChildren[id]
			hasKids := len(kids) > 0
			exp := hasKids && expanded[id]
			_, hasIssue := issueMap[id]
			rows = append(rows, flatElemRow{
				id:       id,
				depth:    depth,
				hasKids:  hasKids,
				expanded: exp,
				hasIssue: hasIssue,
			})
			if exp {
				walk(kids, depth+1)
			}
		}
	}
	walk(rootIDs, 0)
	return rows
}

func ensureRowVisible(scroll *ui.ScrollState, idx int, rowH float32) {
	if scroll == nil || idx < 0 || rowH <= 0 {
		return
	}
	sx, sy := scroll.Offset()
	_, vpH := scroll.ViewportSize()
	if vpH <= 0 {
		return
	}
	top := float32(idx) * rowH
	bot := top + rowH
	if top < sy {
		scroll.ScrollTo(sx, top)
	} else if bot > sy+vpH {
		scroll.ScrollTo(sx, bot-vpH)
	}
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
		ui.Row(c.KeyStr("l0-cap-bar")).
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

				ToolbarGroup(c.KeyStr("l0-cap-acts"), func() {
					DevButton(c.KeyStr("cap-now"), "Capture", BtnPrimary, DevButtonOpts{
						Icon:      icon.Camera,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-l0-capture",
						AriaLabel: "Capture L0 FramePlan",
					}, func() {
						_ = st.CaptureFrameNow()
					})
					if capSum.CaptureID != 0 {
						DevButton(c.KeyStr("open-xray"), "X-Ray", BtnSecondary, DevButtonOpts{
							Icon:      icon.ArrowRight,
							HasIcon:   true,
							Compact:   true,
							TestID:    "devtools-l0-jump-capture",
							AriaLabel: "Open capture in X-Ray Scrubber",
						}, func() {
							st.JumpToCapture(capSum.CaptureID)
						})
					}
				}).Shrink(0)
			})
		HairlineH(c.KeyStr("l0-cap-sep"))

		pane.ScrollArea(c.KeyStr("l0-scroll-area"), l0Scroll, func(c *ui.Ctx) {
			ui.Col(c.KeyStr("l0-body")).W(ui.Fill).Body(func() {
				SectionHeader(c.KeyStr("hdr-layers"), fmt.Sprintf("L0 LAYERS (%d)", len(orderedLayers)), nil)
				if len(orderedLayers) == 0 {
					ui.Box(c.KeyStr("layers-empty")).W(ui.Fill).Pad(ui.PadAll(8)).Body(func() {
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
						indent := float32(fl.depth) * 12
						layerID := l.ID
						ui.Row(c.KeyInt(i)).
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
								ui.Row(c.KeyStr("ll")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
									Chip(c.KeyStr("lid"), fmt.Sprintf("L%d", l.ID), ColOrange, ColAmberFill)
									ui.Text(c, fmt.Sprintf("%dp", l.PrimCount), StyleMonoSmall()).Fg(ColText).NoWrap(true)
									if l.Clip != "" {
										ui.Text(c, l.Clip, StyleMonoSmall()).Fg(ColAmber).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
									}
									if l.Opacity < 1 {
										ui.Text(c, fmt.Sprintf("α%.2f", l.Opacity), StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
									}
									if !l.Visible {
										ui.Text(c, "hidden", StyleMonoSmall()).Fg(ColCoral).NoWrap(true)
									}
								})
								if nid, ok := st.FindNodeForLayer(l.ID); ok {
									devPillButton(c.KeyStr("to-l2"), fmt.Sprintf("→ #%d", nid), ColIce, ColIceSoft, false, fmt.Sprintf("devtools-layer-l2-%d", l.ID), func() {
										st.ActiveLens.Set(LensL2)
										st.SelectNode(nid)
									}).Shrink(0)
								}
							})
					}
				}

				HairlineH(c.KeyStr("l0-mid-sep"))
				SectionHeader(c.KeyStr("hdr-batches"), fmt.Sprintf("DRAW BATCHES (%d)", len(capSum.Batches)), nil)
				if len(capSum.Batches) == 0 {
					ui.Box(c.KeyStr("batches-empty")).W(ui.Fill).Pad(ui.PadAll(8)).Body(func() {
						ui.Text(c, "No batches in active capture", StyleMuted()).Fg(ColTextDim)
					})
				} else {
					for i, b := range capSum.Batches {
						layerID := b.LayerID
						ui.Row(c.KeyInt(10000+i)).
							W(ui.Fill).
							H(ui.Px(24)).
							Pad(ui.PadTRBL(0, 6, 0, 6)).
							Gap(6).
							Align(ui.AlignSpaceBetween, ui.AlignCenter).
							Bg(ColPlate).
							Body(func() {
								ui.Row(c.KeyStr("bl")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
									ui.Text(c, fmt.Sprintf("#%d", b.Index), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
									Chip(c.KeyStr("bk"), b.Kind, ColBlue, ColIceSoft)
									ui.Text(c, fmt.Sprintf("%dp", b.PrimCount), StyleMonoSmall()).Fg(ColText).NoWrap(true)
									if b.BreakReason != "" {
										ui.Text(c, b.BreakReason, StyleMonoSmall()).Fg(ColAmber).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
									}
								})
								devPillButton(c.KeyStr("b-lay"), fmt.Sprintf("L%d", layerID), ColOrange, ColWell, false, "", func() {
									st.SelectedLayerID.Set(layerID)
									if nid, ok := st.FindNodeForLayer(layerID); ok {
										st.SelectNode(nid)
									}
								}).Shrink(0)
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

	subTab := ui.Use(c.KeyStr("insp-subtab"), func() *ui.State[inspSubTabID] {
		return ui.NewState(inspSubStyles)
	})
	activeSub := subTab.Get(c)

	ui.Col(c.KeyStr("right-pane")).Fill().Bg(ColPlate).Body(func() {
		// 30px underline sub-tab bar (Styles | Computed | L1 | Props | L0).
		ui.Row(c.KeyStr("insp-subtabs")).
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
					RenderUnderlineTab(c.KeyStr(string(item.id)), item.label, isActive, ColIce, "", true, onSelect).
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
				}
			})

		HairlineH(c.KeyStr("insp-sep"))

		if !hasNode {
			ui.Col(c.KeyStr("insp-empty")).
				W(ui.Fill).
				H(ui.Flex(1)).
				Align(ui.AlignCenter, ui.AlignCenter).
				Gap(8).
				Pad(ui.PadAll(12)).
				Body(func() {
					ui.Text(c, "Select a node to inspect", StyleMuted()).Fg(ColTextMuted)
					ui.Row(c.KeyStr("empty-acts")).Gap(6).Align(ui.AlignCenter, ui.AlignCenter).Body(func() {
						if len(roots) > 0 {
							firstRoot := roots[0]
							DevButton(c.KeyStr("sel-root"), fmt.Sprintf("Inspect #%d", firstRoot), BtnPrimary, DevButtonOpts{
								Icon:      icon.Target,
								HasIcon:   true,
								Compact:   true,
								TestID:    "devtools-select-root",
								AriaLabel: fmt.Sprintf("Inspect root node #%d", firstRoot),
							}, func() {
								st.SelectNode(firstRoot)
							})
						}
						DevButton(c.KeyStr("sync-all"), "Refresh", BtnSecondary, DevButtonOpts{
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
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 7,
			Label:         "Node inspector details",
			TestID:        "devtools-inspector-scroll",
			RenderVBar:    devScrollVBar,
		}).W(ui.Fill).H(ui.Flex(1))
	})
}

var _ = geom.RectF{}
