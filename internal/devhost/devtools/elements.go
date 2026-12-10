package devtools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/nav"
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
}

func renderElementsTab(c *ui.Ctx, st *Store) {
	splitRatioH := ui.Use(c, func() *ui.State[float32] { return ui.NewState[float32](0.50) })
	splitRatioV := ui.Use(c, func() *ui.State[float32] { return ui.NewState[float32](0.54) })

	ui.Responsive(c, func(c *ui.Ctx, w, _ float32) {
		_ = st.Rev.Get(c)
		vertical := w < 620
		ratio := splitRatioH
		orient := focus.Horizontal
		minFirst, minSecond := float32(220), float32(230)
		defRatio := float32(0.50)
		if vertical {
			ratio = splitRatioV
			orient = focus.Vertical
			minFirst, minSecond = 120, 140
			defRatio = 0.54
		}

		ui.Key(c, vertical, func() {
			pane.SplitPane(
				c,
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
	})
}

func renderElementsLeftPane(c *ui.Ctx, st *Store) {
	_ = st.Rev.Get(c)
	activeLens := st.ActiveLens.Get(c)
	auditOn := st.ShowAuditOverlay.Get(c)
	callsitesOn := st.CallsitesEnabled.Get(c)
	filterText := st.TreeFilter.Get(c)

	st.mu.RLock()
	nodeLen := len(st.Nodes)
	auditIssues := st.AuditLayout.Issues
	activeDump := st.ActiveDump
	st.mu.RUnlock()

	ui.Col(c).Fill().Bg(ColPlate).Body(func() {
		// Compact 30px Starfield lens + filter + count + audit jump toolbar.
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(SubbarH)).
			Bg(ColChrome).
			PadXY(6, 0).
			Gap(5).
			Cross(ui.AlignCenter).
			Clip(ui.ClipRect).
			Body(func() {
				lenses := []TreeLens{LensL2, LensL1, LensL0}
				DevSegmented(c, st.ActiveLens, lenses,
					func(l TreeLens) string {
						switch l {
						case LensL2:
							return "L2"
						case LensL1:
							return "L1"
						default:
							return "L0"
						}
					},
					nil,
					func(l TreeLens) string { return "devtools-lens-" + string(l) },
					"devtools-lens-switch",
					"Select Inspector Tree Lens",
					true,
					func(l TreeLens) {
						if l == LensL0 || l == LensL1 {
							_ = st.RefreshForTab(TabElements)
						}
					},
				)

				DevTextInput(c, st.TreeFilter, "Filter...", "Filter elements", "devtools-tree-filter", nil).
					W(ui.Flex(1)).
					Shrink(1).
					H(ui.Px(22))

				if filterText != "" {
					ui.Key(c, "clr-flt", func() {
						DevIconButton(c, icon.Close, BtnQuiet, DevButtonOpts{
							Compact:   true,
							AriaLabel: "Clear filter",
						}, func() {
							st.TreeFilter.Set("")
						})
					})
				}

				countLbl := fmt.Sprintf("%d", nodeLen)
				switch activeLens {
				case LensL0:
					countLbl = fmt.Sprintf("%dS/%dI", len(activeDump.Spans), len(activeDump.Items))
				case LensL1:
					countLbl = "L1"
				}
				ui.Text(c, countLbl, StyleMonoSmall()).Fg(ColTextMuted).NoWrap()

				if len(auditIssues) > 0 {
					firstIssueID := uint64(auditIssues[0].NodeID)
					ui.Key(c, "audit-jump", func() {
						ui.Row(c).
							H(ui.Px(18)).
							PadXY(5, 0).
							Radius(3).
							Bg(ColCoralFill).
							Border(ui.Stroke(1, ColCoral.WithAlpha(0.45))).
							Interactive(ui.Style{}.Bg(ColCoral.WithAlpha(0.28)), ui.SpringSnappy).
							Center().
							Cursor(input.CursorPointer).
							OnClick(func(*ui.InputEvent) {
								st.SelectNode(firstIssueID)
							}).
							Access(ui.Access{
								Role:    input.RoleButton,
								Label:   fmt.Sprintf("%d layout issues", len(auditIssues)),
								TestID:  "devtools-audit-jump",
								Actions: input.ActionPress,
								OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
									if kind == input.AccessPress {
										st.SelectNode(firstIssueID)
										return true
									}
									return false
								},
							}).
							Body(func() {
								ui.Text(c, fmt.Sprintf("!%d", len(auditIssues)), StyleMonoSmall()).Fg(ColCoral).NoWrap()
							})
					})
				}

				ToolbarGroup(c, func() {
					DevIconButton(c, icon.AlertTriangle, BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    auditOn,
						Accent:    ColAmber,
						Fill:      ColAmberFill,
						TestID:    "devtools-audit-overlay-btn",
						AriaLabel: "Toggle Layout Audit Overlay",
					}, func() {
						st.ShowAuditOverlay.Set(!st.ShowAuditOverlay.Peek())
						if st.OnOverlayPinsChange != nil {
							st.OnOverlayPinsChange()
						}
					})
					DevIconButton(c, icon.Pin, BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    callsitesOn,
						Accent:    ColViolet,
						Fill:      ColVioletFill,
						TestID:    "devtools-callsites-btn",
						AriaLabel: "Toggle Source Callsites",
					}, func() {
						st.ToggleCallsites(!st.CallsitesEnabled.Peek())
					})
				})
			})

		HairlineH(c)

		ui.Box(c).
			W(ui.Fill).
			H(ui.Flex(1)).
			MinH(ui.Px(0)).
			Clip(ui.ClipRect).
			Body(func() {
				ui.Key(c, activeLens, func() {
					switch activeLens {
					case LensL1:
						renderL1SegmentsLens(c, st)
					case LensL0:
						renderL0SceneLens(c, st)
					default:
						renderL2TreeLens(c, st)
					}
				})
			})
	})
}

func renderL2TreeLens(c *ui.Ctx, st *Store) {
	mem := ui.Use(c, func() *treeExpandMem {
		return &treeExpandMem{
			expanded: make(map[uint64]bool),
			expVer:   ui.NewState[uint64](0),
		}
	})
	scrollSt := ui.UseScrollState(c)
	_ = st.Rev.Get(c)
	expVer := mem.expVer.Get(c)
	selID := st.SelectedNodeID.Get(c)
	var pinnedFlexRev uint64
	if st.PinnedFlexRev != nil {
		pinnedFlexRev = st.PinnedFlexRev.Get(c)
	}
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
	filter := strings.ToLower(strings.TrimSpace(st.TreeFilter.Get(c)))

	st.mu.RLock()
	nodeLen := len(st.Nodes)
	issueCount := len(st.AuditLayout.Issues)
	rev := st.Rev.Peek()

	if len(st.RootIDs) > 0 && (!mem.initDone || mem.lastRootCnt == 0) {
		expandDefaultLevels(mem.expanded, st.RootIDs, st.NodeChildren, 2)
		expandAncestors(mem.expanded, st.NodeByID, selID)
		mem.initDone = true
		mem.lastRootCnt = len(st.RootIDs)
		mem.cachedRev = ^uint64(0)
	} else if len(st.RootIDs) == 0 {
		mem.lastRootCnt = 0
	}

	if selID != 0 && selID != mem.lastSel {
		if expandAncestors(mem.expanded, st.NodeByID, selID) {
			expVer++
			mem.expVer.Set(expVer)
		}
		mem.lastSel = selID
	} else if selID == 0 {
		mem.lastSel = 0
	}

	if mem.cachedRev != rev || mem.cachedQ != filter || mem.cachedExp != expVer || mem.cachedNodes != nodeLen || mem.cachedIssues != issueCount {
		issueSet := make(map[uint64]bool, issueCount)
		for _, iss := range st.AuditLayout.Issues {
			issueSet[uint64(iss.NodeID)] = true
		}
		mem.rows = mem.rows[:0]
		if filter != "" {
			for _, n := range st.Nodes {
				id := uint64(n.ID)
				if nodeMatchesFilter(n, filter) {
					mem.rows = append(mem.rows, flatElemRow{
						id:       id,
						depth:    0,
						hasKids:  len(st.NodeChildren[id]) > 0,
						expanded: mem.expanded[id],
						hasIssue: issueSet[id],
					})
				}
			}
		} else {
			seen := make(map[uint64]bool, len(st.Nodes))
			var walk func(id uint64, depth int)
			walk = func(id uint64, depth int) {
				if depth > 64 || seen[id] {
					return
				}
				if _, ok := st.NodeByID[id]; !ok {
					return
				}
				seen[id] = true
				kids := st.NodeChildren[id]
				exp := len(kids) > 0 && mem.expanded[id]
				mem.rows = append(mem.rows, flatElemRow{
					id:       id,
					depth:    depth,
					hasKids:  len(kids) > 0,
					expanded: exp,
					hasIssue: issueSet[id],
				})
				if exp {
					for _, k := range kids {
						walk(k, depth+1)
					}
				}
			}
			for _, r := range st.RootIDs {
				walk(r, 0)
			}
		}
		mem.cachedRev = rev
		mem.cachedQ = filter
		mem.cachedExp = expVer
		mem.cachedNodes = nodeLen
		mem.cachedIssues = issueCount
	}
	rows := mem.rows
	st.mu.RUnlock()

	if selID != 0 && selID != mem.lastScrollID {
		mem.lastScrollID = selID
		for idx, r := range rows {
			if r.id == selID {
				ensureRowVisible(scrollSt, idx, 20)
				break
			}
		}
	} else if selID == 0 {
		mem.lastScrollID = 0
	}

	_ = pinnedFlexRev // subscribe badge rebuilds when flex pins toggle

	ui.Col(c).Fill().Body(func() {
		if len(rows) == 0 {
			ui.Col(c).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0)).Center().Gap(8).PadAll(12).Body(func() {
				msg := "No L2 nodes captured yet"
				if filter != "" {
					msg = fmt.Sprintf("No nodes match %q", st.TreeFilter.Peek())
				}
				ui.Text(c, msg, StyleMuted()).Fg(ColTextDim)
				if filter == "" {
					DevButton(c, "Sync Tree", BtnSecondary, DevButtonOpts{
						Icon:      icon.Refresh,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-tree-sync",
						AriaLabel: "Sync L2 element tree",
					}, func() {
						_ = st.RefreshAll()
					})
				}
			})
		} else {
			ui.Box(c).
				W(ui.Fill).
				H(ui.Flex(1)).
				MinH(ui.Px(0)).
				Clip(ui.ClipRect).
				OnHover(func(entered bool) {
					if !entered {
						st.HoverNode(0)
					}
				}).
				Body(func() {
					ui.Viewport(c, scrollSt, ui.FixedViewportSource(len(rows), 20, func(c *ui.Ctx, i int) {
						row := rows[i]
						nd, ok := st.GetNode(row.id)
						if !ok {
							return
						}
						rowID := row.id
						isSel := selID == rowID
						isSpot := spotlightNodeID != 0 && rowID == spotlightNodeID

						bg := ColPlate
						if isSpot {
							bg = ColIceFill.WithAlpha(0.75)
						} else if isSel {
							bg = ColActive
						}
						indent := float32(min(row.depth, 12)) * 12

						h := ui.Row(c).
							W(ui.Fill).
							H(ui.Px(20)).
							Pad(ui.PadTRBL(0, 6, 0, 4+indent)).
							Gap(4).
							Bg(bg).
							Cross(ui.AlignCenter).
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
								Role:   input.RoleTreeItem,
								Label:  FormatNodeShort(nd),
								TestID: fmt.Sprintf("devtools-tree-node-%d", rowID),
							})
						if isSpot {
							h = h.Border(ui.StrokeSides(0, 0, 0, 2.5, ColIce))
						} else if !isSel {
							h = h.Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy)
						}
						h.Body(func() {
							renderTreeRowLeft(c, nd, row, mem)
							renderTreeRowBadges(c, st, nd, row)
						})
					}), ui.ViewportOpts{Overscan: 160}).
						W(ui.Fill).
						H(ui.Fill).
						Access(ui.Access{
							Role:   input.RoleTree,
							Label:  "L2 UI Node Tree",
							TestID: "devtools-node-tree",
						})
				})
		}

		if selID != 0 {
			if chain := ancestorChain(st, selID); len(chain) > 0 {
				ui.Key(c, "crumb", func() {
					renderTreeBreadcrumbBar(c, st, chain)
				})
			}
		}
	})
}

func renderTreeRowLeft(c *ui.Ctx, nd ui.DevNodeInfo, row flatElemRow, mem *treeExpandMem) {
	ui.Row(c).
		W(ui.Flex(1)).
		Shrink(1).
		Gap(2).
		Cross(ui.AlignCenter).
		Body(func() {
			if row.hasKids {
				chevIco := icon.ChevronRight
				if row.expanded {
					chevIco = icon.ChevronDown
				}
				rowID := row.id
				ui.Key(c, "chev", func() {
					ui.Box(c).
						Size(ui.Px(14), ui.Px(16)).
						Center().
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
							icon.Icon(c, chevIco, icon.IconOpts{Size: 11, Color: ColTextMuted})
						})
				})
			} else {
				ui.Key(c, "leaf-sp", func() {
					ui.Spacer(c).Size(ui.Px(14), ui.Px(16))
				})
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

			ui.RichText(c, spans[:n]...).TextStyle(StyleMonoSmall()).Ellipsis()
		})
}

func renderTreeRowBadges(c *ui.Ctx, st *Store, nd ui.DevNodeInfo, row flatElemRow) {
	hasFlex := nd.FlexDir != ""
	hasScroll := nd.Kind == "Scroll" || nd.ContentW > 0 || nd.ContentH > 0
	hasTasks := nd.ActiveTasks > 0
	if !hasFlex && !hasScroll && !hasTasks && !row.hasIssue && !nd.Deferred {
		return
	}
	ui.Row(c).Gap(3).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
		if nd.Deferred {
			ui.Key(c, "def", func() {
				renderMiniBadge(c, "defer", ColTextDim, ColWell)
			})
		}
		if hasTasks {
			ui.Key(c, "tsk", func() {
				renderMiniBadge(c, fmt.Sprintf("T:%d", nd.ActiveTasks), ColIce, ColIceFill)
			})
		}
		if hasFlex {
			ui.Key(c, "flx", func() {
				renderFlexToggleBadge(c, st, nd)
			})
		}
		if hasScroll {
			ui.Key(c, "scr", func() {
				renderMiniBadge(c, "scroll", ColUnripe, ColUnripeSurface)
			})
		}
		if row.hasIssue {
			ui.Key(c, "iss", func() {
				renderMiniBadge(c, "!", ColCoral, ColCoralFill)
			})
		}
	})
}

func renderFlexToggleBadge(c *ui.Ctx, st *Store, nd ui.DevNodeInfo) {
	nodeID := uint64(nd.ID)
	pinned := st != nil && st.IsFlexPinned(nodeID)
	fg := ColHalo
	var bg ui.Color
	borderCol := ColHaloMuted
	toggleStates := input.AccessFocusable
	if pinned {
		fg = ColTextStrong
		bg = ColHaloSurface
		borderCol = ColHalo
		toggleStates |= input.AccessChecked
	}

	b := ui.Box(c).
		H(ui.Px(14)).
		PadXY(5, 0).
		Radius(3).
		Border(ui.Stroke(1, borderCol)).
		Cursor(input.CursorPointer).
		Center()
	if bg != (ui.Color{}) {
		b = b.Bg(bg)
	}
	if !pinned {
		b = b.Interactive(ui.Style{}.Bg(ColHaloSurface.WithAlpha(0.55)), ui.SpringSnappy)
	}
	b.Input(ui.Input{
		Opaque: true,
		OnPointerDown: func(ev *ui.InputEvent) {
			ev.StopPropagation()
		},
		OnClick: func(ev *ui.InputEvent) {
			if st != nil {
				st.TogglePinFlex(nodeID)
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
					st.TogglePinFlex(nodeID)
					return true
				}
				return false
			},
		}).
		Body(func() {
			ui.Text(c, "flex", StyleMonoSmall()).Fg(fg).NoWrap()
		})
}

func renderMiniBadge(c *ui.Ctx, label string, fg, bg ui.Color) {
	ui.Box(c).H(ui.Px(14)).PadXY(4, 0).Radius(3).Bg(bg).Center().Body(func() {
		ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap()
	})
}

func renderTreeBreadcrumbBar(c *ui.Ctx, st *Store, chain []ui.DevNodeInfo) {
	if len(chain) > 5 {
		chain = chain[len(chain)-5:]
	}
	crumbScroll := ui.UseScrollState(c)
	HairlineH(c)
	ui.Box(c).
		W(ui.Fill).
		H(ui.Px(22)).
		PadXY(6, 0).
		Bg(ColWell).
		Cross(ui.AlignCenter).
		Clip(ui.ClipRect).
		Scroll(ui.ScrollOpts{State: crumbScroll, Axes: ui.ScrollHorizontal}).
		Body(func() {
			nav.Breadcrumb(c, chain, func(c *ui.Ctx, h ui.Handle, nd ui.DevNodeInfo, bs nav.BreadcrumbItemState) {
				lbl := fmt.Sprintf("%s#%d", nd.Kind, nd.ID)
				if nd.TestID != "" {
					lbl = fmt.Sprintf("%s#%s", nd.Kind, nd.TestID)
				}
				fg := ColTextMuted
				if bs.IsCurrent {
					fg = ColIce
				}
				ih := h.H(ui.Px(18)).PadXY(4, 0).Radius(3).Center()
				if !bs.IsCurrent {
					ih = ih.Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy)
				}
				ih.Body(func() {
					ui.Text(c, lbl, StyleMonoSmall()).Fg(fg).NoWrap()
				})
			}, nav.BreadcrumbOpts[ui.DevNodeInfo]{
				Label:  "Node ancestors",
				TestID: "devtools-breadcrumb",
				ItemLabel: func(nd ui.DevNodeInfo) string {
					return FormatNodeShort(nd)
				},
				OnNavigate: func(nd ui.DevNodeInfo, _ int) {
					st.SelectNode(uint64(nd.ID))
				},
				RenderSeparator: func(c *ui.Ctx, _ int) {
					ui.Text(c, "›", StyleMonoSmall()).Fg(ColTextDim).NoWrap()
				},
			}).H(ui.Fill).Gap(3).Cross(ui.AlignCenter)
		})
}

func renderL1SegmentsLens(c *ui.Ctx, st *Store) {
	scrollSt := ui.UseScrollState(c)
	_ = st.Rev.Get(c)
	selID := st.SelectedNodeID.Get(c)
	filter := strings.ToLower(strings.TrimSpace(st.TreeFilter.Get(c)))

	st.mu.RLock()
	var segNodes []ui.DevNodeInfo
	for _, n := range st.Nodes {
		if n.ScopeID != 0 || n.SegmentID != 0 || n.Kind == "Scope" || n.LayerID != 0 {
			if filter == "" || nodeMatchesFilter(n, filter) || strings.Contains(strconv.FormatUint(n.SegmentID, 10), filter) {
				segNodes = append(segNodes, n)
			}
		}
	}
	l1 := st.L1State
	st.mu.RUnlock()

	ui.Col(c).Fill().Body(func() {
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(26)).
			Bg(ColChrome).
			PadXY(8, 0).
			Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				ui.Text(c, fmt.Sprintf("%d L1 scopes/segs · %d channels", len(segNodes), len(l1.Channels)), StyleMonoSmall()).Fg(ColTextMuted).Ellipsis()
				DevButton(c, "X-Ray →", BtnSecondary, DevButtonOpts{
					Compact:   true,
					TestID:    "devtools-l1-xray-btn",
					AriaLabel: "Open L1 Runtime panel",
				}, func() {
					st.JumpTo(TabL1, "", "", "L1 Lens")
				})
			})
		HairlineH(c)

		if len(segNodes) == 0 && len(l1.Channels) == 0 {
			ui.Box(c).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0)).Center().Body(func() {
				ui.Text(c, "No Scope / Segment owners in view", StyleMuted()).Fg(ColTextDim)
			})
			return
		}

		pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
			ui.Col(c).
				W(ui.Fill).
				H(ui.Hug).
				OnHover(func(entered bool) {
					if !entered {
						st.HoverNode(0)
					}
				}).
				Body(func() {
					for i, n := range segNodes {
						node := n
						id := uint64(node.ID)
						isSel := selID == id
						bg := ColPlate
						if isSel {
							bg = ColActive
						}
						ui.Key(c, i, func() {
							h := ui.Row(c).
								W(ui.Fill).
								H(ui.Px(22)).
								PadXY(8, 0).
								Gap(6).
								Bg(bg).
								Cross(ui.AlignCenter).
								Cursor(input.CursorPointer).
								OnHover(func(entered bool) {
									if entered {
										st.HoverNode(id)
									} else if st.HoveredNodeID.Peek() == id {
										st.HoverNode(0)
									}
								}).
								OnClick(func(*ui.InputEvent) {
									st.SelectNode(id)
								})
							if !isSel {
								h = h.Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy)
							}
							h.Body(func() {
								ui.Text(c, fmt.Sprintf("S%d", node.ScopeID), StyleMonoSmall()).Fg(ColAmber).NoWrap()
								if node.SegmentID != 0 {
									Chip(c, fmt.Sprintf("seg:%d", node.SegmentID), ColLife, ColLifeSurface)
								}
								if node.LayerID != 0 {
									Chip(c, fmt.Sprintf("L%d", node.LayerID), ColOrange, ColUnripeSurface)
								}
								ui.Text(c, node.Kind, StyleMonoSmall()).Fg(KindColor(node.Kind)).NoWrap()
								if node.TestID != "" {
									ui.Text(c, "#"+node.TestID, StyleMonoSmall()).Fg(ColIce).Ellipsis()
								}
								ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
								if node.TransformIdx != 0 {
									ui.Text(c, fmt.Sprintf("xf:%d", node.TransformIdx), StyleMonoSmall()).Fg(ColViolet).NoWrap()
								}
								ui.Text(c, fmt.Sprintf("#%d", node.ID), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
							})
						})
					}
				})
		}, pane.ScrollAreaOpts{
			Label:      "L1 Scope Segments",
			TestID:     "devtools-l1-lens-scroll",
			RenderVBar: devScrollVBar,
		}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
	})
}

func renderL0SceneLens(c *ui.Ctx, st *Store) {
	scrollSt := ui.UseScrollState(c)
	_ = st.Rev.Get(c)
	filter := strings.ToLower(strings.TrimSpace(st.TreeFilter.Get(c)))

	st.mu.RLock()
	items := st.ActiveDump.Items
	spans := st.ActiveDump.Spans
	passes := st.ActiveDump.Passes
	sum := st.ActiveDump.Summary
	st.mu.RUnlock()

	var shown []ctl.FrameCaptureItem
	for _, it := range items {
		if filter == "" || strings.Contains(strings.ToLower(it.Kind), filter) ||
			strings.Contains(strconv.FormatUint(it.NodeID, 10), filter) {
			shown = append(shown, it)
		}
	}

	const maxInlineItems = 400
	truncatedCount := 0
	if len(shown) > maxInlineItems {
		truncatedCount = len(shown) - maxInlineItems
		shown = shown[:maxInlineItems]
	}

	ui.Col(c).Fill().Body(func() {
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(26)).
			Bg(ColChrome).
			PadXY(8, 0).
			Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				ui.Text(c, fmt.Sprintf("Cap #%d · %dP · %dS · %dI", sum.CaptureID, len(passes), len(spans), len(items)), StyleMonoSmall()).Fg(ColTextMuted).Ellipsis()
				ToolbarGroup(c, func() {
					DevButton(c, "Capture", BtnSecondary, DevButtonOpts{
						Icon:      icon.Camera,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-l0-snap-btn",
						AriaLabel: "Capture GPUScene snapshot",
					}, func() {
						_ = st.CaptureSnapshotNow()
					})
					DevButton(c, "X-Ray →", BtnSecondary, DevButtonOpts{
						Compact:   true,
						TestID:    "devtools-l0-xray-btn",
						AriaLabel: "Open L0 Frame Scrubber",
					}, func() {
						st.JumpTo(TabPerf, "scrubber", "", "L0 Scene")
					})
				})
			})
		HairlineH(c)

		if len(shown) == 0 && len(spans) == 0 && len(passes) == 0 {
			ui.Box(c).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0)).Center().Body(func() {
				ui.Text(c, "No GPUScene capture yet — click Capture", StyleMuted()).Fg(ColTextDim)
			})
			return
		}

		pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
			ui.Col(c).
				W(ui.Fill).
				H(ui.Hug).
				Gap(2).
				OnHover(func(entered bool) {
					if !entered {
						st.HoverNode(0)
					}
				}).
				Body(func() {
					if sum.CaptureID != 0 {
						ui.Row(c).W(ui.Fill).H(ui.Hug).PadXY(8, 4).Gap(6).Cross(ui.AlignCenter).Bg(ColWell).Body(func() {
							Chip(c, fmt.Sprintf("%dx%d@%.0fx", sum.Viewport[0], sum.Viewport[1], sum.Scale), ColTextMuted, ColTrackBg)
							if sum.CullMode != "" {
								Chip(c, sum.CullMode, ColIce, ColIceFill)
							}
							if sum.EarlyZPrims > 0 {
								Chip(c, fmt.Sprintf("EZ:%d", sum.EarlyZPrims), ColEmerald, ColEmeraldFill)
							}
							if sum.FullDamage {
								Chip(c, "full-dmg", ColAmber, ColAmberFill)
							} else if sum.DirtyAreaFrac > 0 {
								Chip(c, fmt.Sprintf("dmg %.0f%%", sum.DirtyAreaFrac*100), ColEmerald, ColEmeraldFill)
							}
						})
					}

					if len(spans) > 0 {
						SectionHeader(c, fmt.Sprintf("DRAW SPANS (%d)", len(spans)), nil)
						for i, sp := range spans {
							span := sp
							ui.Key(c, "sp-"+strconv.Itoa(i), func() {
								ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(8, 0).Gap(6).Cross(ui.AlignCenter).Body(func() {
									ui.Text(c, fmt.Sprintf("Span#%d", span.Index), StyleMonoSmall()).Fg(ColViolet).NoWrap()
									ui.Text(c, fmt.Sprintf("[%d..%d]", span.FirstItem, span.FirstItem+span.ItemCount), StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
									if span.DepthBiasPassA {
										Chip(c, "PassA", ColEmerald, ColEmeraldFill)
									}
									ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
									ui.Text(c, fmt.Sprintf("%.0f×%.0f", span.Bounds.W, span.Bounds.H), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
								})
							})
						}
					}

					SectionHeader(c, fmt.Sprintf("SCENE ITEMS (%d)", len(shown)), nil)
					for _, item := range shown {
						it := item
						ui.Key(c, "it-"+strconv.Itoa(it.Index), func() {
							h := ui.Row(c).
								W(ui.Fill).
								H(ui.Px(22)).
								PadXY(8, 0).
								Gap(6).
								Bg(ColPlate).
								Cross(ui.AlignCenter).
								Cursor(input.CursorPointer).
								Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy).
								OnHover(func(entered bool) {
									if it.NodeID == 0 {
										return
									}
									if entered {
										st.HoverNode(it.NodeID)
									} else if st.HoveredNodeID.Peek() == it.NodeID {
										st.HoverNode(0)
									}
								}).
								OnClick(func(*ui.InputEvent) {
									if it.NodeID != 0 {
										st.SelectNode(it.NodeID)
									}
								})
							h.Body(func() {
								ui.Text(c, fmt.Sprintf("#%d", it.Index), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
								Chip(c, it.Kind, ColIce, ColIceFill)
								ui.Text(c, fmt.Sprintf("%.0f×%.0f@(%.0f,%.0f)", it.Bounds.W, it.Bounds.H, it.Bounds.X, it.Bounds.Y), StyleMonoSmall()).Fg(ColTextMuted).Ellipsis()
								ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
								if it.ClipIdx >= 0 {
									ui.Text(c, fmt.Sprintf("clip:%d", it.ClipIdx), StyleMonoSmall()).Fg(ColAmber).NoWrap()
								}
								if it.NodeID != 0 {
									ui.Text(c, fmt.Sprintf("→ #%d", it.NodeID), StyleMonoSmall()).Fg(ColEmerald).NoWrap()
								}
							})
						})
					}

					if truncatedCount > 0 {
						ui.Row(c).W(ui.Fill).H(ui.Px(28)).PadXY(8, 0).Align(ui.AlignSpaceBetween, ui.AlignCenter).Bg(ColWell).Body(func() {
							ui.Text(c, fmt.Sprintf("+%d more items in capture", truncatedCount), StyleMonoSmall()).Fg(ColTextDim)
							DevButton(c, "Open Scrubber", BtnQuiet, DevButtonOpts{Compact: true}, func() {
								st.JumpTo(TabPerf, "scrubber", "", "L0 Scene")
							})
						})
					}
				})
		}, pane.ScrollAreaOpts{
			Label:      "L0 GPUScene Items",
			TestID:     "devtools-l0-lens-scroll",
			RenderVBar: devScrollVBar,
		}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
	})
}

func ancestorChain(st *Store, targetID uint64) []ui.DevNodeInfo {
	if st == nil || targetID == 0 {
		return nil
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	var revChain []ui.DevNodeInfo
	cur := targetID
	for steps := 0; cur != 0 && steps < 64; steps++ {
		nd, ok := st.NodeByID[cur]
		if !ok {
			break
		}
		revChain = append(revChain, nd)
		cur = uint64(nd.Parent)
	}
	for l, r := 0, len(revChain)-1; l < r; l, r = l+1, r-1 {
		revChain[l], revChain[r] = revChain[r], revChain[l]
	}
	return revChain
}

func expandDefaultLevels(expanded map[uint64]bool, rootIDs []uint64, children map[uint64][]uint64, maxDepth int) {
	seen := make(map[uint64]bool, 64)
	var walk func(ids []uint64, depth int)
	walk = func(ids []uint64, depth int) {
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
				walk(children[id], depth+1)
			}
		}
	}
	walk(rootIDs, 0)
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
		strings.Contains(strings.ToLower(n.Text), q) ||
		strings.Contains(strings.ToLower(n.Callsite), q) {
		return true
	}
	if strings.Contains(strconv.FormatUint(uint64(n.ID), 10), q) {
		return true
	}
	if n.ScopeID != 0 && strings.Contains(fmt.Sprintf("scope:%d", n.ScopeID), q) {
		return true
	}
	if n.LayerID != 0 && strings.Contains(fmt.Sprintf("l%d", n.LayerID), q) {
		return true
	}
	return false
}
