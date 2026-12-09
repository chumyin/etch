package devtools

import (
	"fmt"
	"strconv"
	"strings"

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
	expanded    map[uint64]bool
	expVer      *ui.State[uint64]
	initDone    bool
	cachedRev   uint64
	cachedQ     string
	cachedExp   uint64
	cachedNodes int
	rows        []flatElemRow
}

func renderElementsTab(c *ui.Ctx, st *Store) {
	splitRatioH := ui.Use(c, func() *ui.State[float32] { return ui.NewState[float32](0.48) })
	splitRatioV := ui.Use(c, func() *ui.State[float32] { return ui.NewState[float32](0.50) })

	ui.Responsive(c, func(c *ui.Ctx, w, _ float32) {
		_ = st.Rev.Get(c)
		vertical := w < 620
		ratio := splitRatioH
		orient := focus.Horizontal
		minFirst, minSecond := float32(210), float32(230)
		defRatio := float32(0.48)
		if vertical {
			ratio = splitRatioV
			orient = focus.Vertical
			minFirst, minSecond = 120, 140
			defRatio = 0.50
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
	activeLens := st.ActiveLens.Get(c)
	auditOn := st.ShowAuditOverlay.Get(c)
	callsitesOn := st.CallsitesEnabled.Get(c)

	ui.Col(c).Fill().Body(func() {
		// Top Lens + Filter Bar.
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(SubbarH)).
			Bg(ColChrome).
			PadXY(8, 0).
			Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				lenses := []TreeLens{LensL2, LensL1, LensL0}
				DevSegmented(c, st.ActiveLens, lenses,
					func(l TreeLens) string {
						switch l {
						case LensL2:
							return "L2 UI"
						case LensL1:
							return "L1 Segs"
						default:
							return "L0 Scene"
						}
					},
					nil,
					func(l TreeLens) string { return "devtools-lens-" + string(l) },
					"devtools-lens-switch",
					"Select Inspector Tree Lens",
					true,
					func(l TreeLens) {
						if l == LensL0 {
							_ = st.RefreshForTab(TabElements)
						}
					},
				)
				ToolbarGroup(c, func() {
					DevIconButton(c, icon.AlertTriangle, BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    auditOn,
						Accent:    ColAmber,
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
						TestID:    "devtools-callsites-btn",
						AriaLabel: "Toggle Source Callsites",
					}, func() {
						st.ToggleCallsites(!st.CallsitesEnabled.Peek())
					})
				})
			})

		HairlineH(c)

		// Filter input.
		ui.Row(c).W(ui.Fill).H(ui.Px(32)).Bg(ColPlate).PadXY(8, 4).Gap(6).Cross(ui.AlignCenter).Body(func() {
			DevTextInput(c, st.TreeFilter, "Filter nodes, #test_id, Kind, callsite…", "Filter UI tree", "devtools-tree-filter", nil).
				W(ui.Flex(1))
			if st.TreeFilter.Get(c) != "" {
				DevIconButton(c, icon.Close, BtnQuiet, DevButtonOpts{
					Compact:   true,
					AriaLabel: "Clear filter",
				}, func() {
					st.TreeFilter.Set("")
				})
			}
		})

		HairlineH(c)

		ui.Box(c).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0)).Body(func() {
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
	hovID := st.HoveredNodeID.Get(c)
	filter := strings.ToLower(strings.TrimSpace(st.TreeFilter.Get(c)))

	st.mu.RLock()
	nodeLen := len(st.Nodes)
	if !mem.initDone && len(st.RootIDs) > 0 {
		for _, r := range st.RootIDs {
			mem.expanded[r] = true
			for _, ch := range st.NodeChildren[r] {
				mem.expanded[ch] = true
			}
		}
		mem.initDone = true
	}
	rev := st.Rev.Peek()
	if mem.cachedRev != rev || mem.cachedQ != filter || mem.cachedExp != expVer || mem.cachedNodes != nodeLen {
		issueSet := make(map[uint64]bool, len(st.AuditLayout.Issues))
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
			var walk func(id uint64, depth int)
			walk = func(id uint64, depth int) {
				kids := st.NodeChildren[id]
				exp := mem.expanded[id]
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
	}
	rows := mem.rows
	st.mu.RUnlock()

	if len(rows) == 0 {
		ui.Box(c).Fill().Center().Body(func() {
			ui.Text(c, "No matching L2 UI nodes", StyleMuted()).Fg(ColTextDim)
		})
		return
	}

	ui.Viewport(c, scrollSt, ui.FixedViewportSource(len(rows), 24, func(c *ui.Ctx, i int) {
		row := rows[i]
		n, ok := st.GetNode(row.id)
		if !ok {
			return
		}
		isSel := selID == row.id
		isHov := hovID == row.id

		bg := ColPlate
		if isSel {
			bg = ColHaloSurface
		} else if isHov {
			bg = ColHover
		}
		indent := float32(6 + min(row.depth, 12)*12)

		h := ui.Row(c).
			W(ui.Fill).
			H(ui.Px(24)).
			Pad(ui.PadTRBL(0, 8, 0, indent)).
			Gap(4).
			Bg(bg).
			Cross(ui.AlignCenter).
			Cursor(input.CursorPointer).
			OnHover(func(on bool) {
				if on {
					st.HoverNode(row.id)
				} else if st.HoveredNodeID.Peek() == row.id {
					st.HoverNode(0)
				}
			}).
			OnClick(func(*ui.InputEvent) {
				st.HighlightNode(row.id)
			}).
			Access(ui.Access{
				Role:   input.RoleTreeItem,
				Label:  FormatNodeShort(n),
				TestID: fmt.Sprintf("devtools-tree-node-%d", row.id),
			})
		if !isSel {
			h = h.Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy)
		}
		h.Body(func() {
			if row.hasKids {
				ico := icon.ChevronRight
				if row.expanded {
					ico = icon.ChevronDown
				}
				ui.Box(c).Size(ui.Px(16), ui.Px(16)).Center().OnClick(func(ev *ui.InputEvent) {
					mem.expanded[row.id] = !mem.expanded[row.id]
					mem.expVer.Set(mem.expVer.Peek() + 1)
					if ev != nil {
						ev.StopPropagation()
					}
				}).Body(func() {
					icon.Icon(c, ico, icon.IconOpts{Size: 11, Color: ColTextMuted})
				})
			} else {
				ui.Spacer(c).Size(ui.Px(16), ui.Px(16))
			}

			ui.Text(c, n.Kind, StyleMonoSmall()).Fg(KindColor(n.Kind)).NoWrap()
			if n.TestID != "" {
				ui.Text(c, "#"+n.TestID, StyleMonoSmall()).Fg(ColIce).NoWrap()
			} else if n.Text != "" {
				ui.Text(c, fmt.Sprintf("%q", n.Text), StyleMonoSmall()).Fg(ColStr).Ellipsis()
			} else if n.Label != "" {
				ui.Text(c, fmt.Sprintf("%q", n.Label), StyleMonoSmall()).Fg(ColTextMuted).Ellipsis()
			}
			ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
			if n.Deferred {
				Chip(c, "deferred", ColTextDim, ColWell)
			}
			if n.SegmentID != 0 {
				ui.Text(c, fmt.Sprintf("seg:%d", n.SegmentID), StyleMonoSmall()).Fg(ColAmber).NoWrap()
			}
			if row.hasIssue {
				icon.Icon(c, icon.AlertTriangle, icon.IconOpts{Size: 11, Color: ColCoral})
			}
			ui.Text(c, fmt.Sprintf("#%d", row.id), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
		})
	}), ui.ViewportOpts{Overscan: 160}).Fill()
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
	st.mu.RUnlock()

	if len(segNodes) == 0 {
		ui.Box(c).Fill().Center().Body(func() {
			ui.Text(c, "No Scope / Segment owners in view", StyleMuted()).Fg(ColTextDim)
		})
		return
	}

	ui.Viewport(c, scrollSt, ui.FixedViewportSource(len(segNodes), 24, func(c *ui.Ctx, i int) {
		n := segNodes[i]
		id := uint64(n.ID)
		isSel := selID == id
		bg := ColPlate
		if isSel {
			bg = ColHaloSurface
		}
		h := ui.Row(c).
			W(ui.Fill).
			H(ui.Px(24)).
			PadXY(8, 0).
			Gap(6).
			Bg(bg).
			Cross(ui.AlignCenter).
			Cursor(input.CursorPointer).
			OnClick(func(*ui.InputEvent) { st.HighlightNode(id) })
		if !isSel {
			h = h.Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy)
		}
		h.Body(func() {
			ui.Text(c, fmt.Sprintf("S%d", n.ScopeID), StyleMonoSmall()).Fg(ColAmber).NoWrap()
			if n.SegmentID != 0 {
				Chip(c, fmt.Sprintf("seg:%d", n.SegmentID), ColLife, ColLifeSurface)
			}
			ui.Text(c, n.Kind, StyleMonoSmall()).Fg(KindColor(n.Kind)).NoWrap()
			if n.TestID != "" {
				ui.Text(c, "#"+n.TestID, StyleMonoSmall()).Fg(ColIce).Ellipsis()
			}
			ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
			if n.TransformIdx != 0 {
				ui.Text(c, fmt.Sprintf("xf:%d", n.TransformIdx), StyleMonoSmall()).Fg(ColViolet).NoWrap()
			}
			ui.Text(c, fmt.Sprintf("node #%d", n.ID), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
		})
	}), ui.ViewportOpts{Overscan: 160}).Fill()
}

func renderL0SceneLens(c *ui.Ctx, st *Store) {
	scrollSt := ui.UseScrollState(c)
	_ = st.Rev.Get(c)
	filter := strings.ToLower(strings.TrimSpace(st.TreeFilter.Get(c)))

	st.mu.RLock()
	items := st.ActiveDump.Items
	spans := st.ActiveDump.Spans
	capID := st.ActiveDump.Summary.CaptureID
	st.mu.RUnlock()

	var shown []ctl.FrameCaptureItem
	for _, it := range items {
		if filter == "" || strings.Contains(strings.ToLower(it.Kind), filter) ||
			strings.Contains(strconv.FormatUint(it.NodeID, 10), filter) {
			shown = append(shown, it)
		}
	}

	ui.Col(c).Fill().Body(func() {
		ui.Row(c).W(ui.Fill).H(ui.Px(24)).Bg(ColChrome).PadXY(8, 0).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Text(c, fmt.Sprintf("Capture #%d · %d spans · %d items", capID, len(spans), len(items)), StyleMonoSmall()).Fg(ColTextMuted).Ellipsis()
			DevButton(c, "Snap", BtnSecondary, DevButtonOpts{
				Compact:   true,
				TestID:    "devtools-l0-snap-btn",
				AriaLabel: "Capture GPUScene snapshot",
			}, func() {
				_ = st.CaptureSnapshotNow()
			})
		})
		HairlineH(c)
		if len(shown) == 0 {
			ui.Box(c).Fill().Center().Body(func() {
				ui.Text(c, "No GPUScene items captured yet — click Snap", StyleMuted()).Fg(ColTextDim)
			})
			return
		}
		ui.Viewport(c, scrollSt, ui.FixedViewportSource(len(shown), 24, func(c *ui.Ctx, i int) {
			it := shown[i]
			h := ui.Row(c).
				W(ui.Fill).
				H(ui.Px(24)).
				PadXY(8, 0).
				Gap(6).
				Bg(ColPlate).
				Cross(ui.AlignCenter).
				Cursor(input.CursorPointer).
				Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy).
				OnClick(func(*ui.InputEvent) {
					if it.NodeID != 0 {
						st.HighlightNode(it.NodeID)
					}
				})
			h.Body(func() {
				ui.Text(c, fmt.Sprintf("#%d", it.Index), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
				Chip(c, it.Kind, ColIce, ColIceFill)
				ui.Text(c, fmt.Sprintf("%.0fx%.0f@(%.0f,%.0f)", it.Bounds.W, it.Bounds.H, it.Bounds.X, it.Bounds.Y), StyleMonoSmall()).Fg(ColTextMuted).Ellipsis()
				ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
				if it.ClipIdx >= 0 {
					ui.Text(c, fmt.Sprintf("clip:%d", it.ClipIdx), StyleMonoSmall()).Fg(ColAmber).NoWrap()
				}
				if it.NodeID != 0 {
					ui.Text(c, fmt.Sprintf("-> #%d", it.NodeID), StyleMonoSmall()).Fg(ColEmerald).NoWrap()
				}
			})
		}), ui.ViewportOpts{Overscan: 160}).W(ui.Fill).H(ui.Flex(1))
	})
}

func nodeMatchesFilter(n ui.DevNodeInfo, q string) bool {
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(n.Kind), q) ||
		strings.Contains(strings.ToLower(n.TestID), q) ||
		strings.Contains(strings.ToLower(n.Label), q) ||
		strings.Contains(strings.ToLower(n.Text), q) ||
		strings.Contains(strings.ToLower(n.Callsite), q) ||
		strings.Contains(strconv.FormatUint(uint64(n.ID), 10), q)
}
