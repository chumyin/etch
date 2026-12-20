package host

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/ui"
)

const (
	pickerThrottleInterval = 33 * time.Millisecond // <= 30Hz
	pickerMinMoveDeltaDIPs = 4.0
)

var (
	colPickerIce   = devtools.ColIce
	colPickerFill  = devtools.ColIceSoft
	colPickerPad   = devtools.ColEmerald
	colPickerGap   = devtools.ColViolet
	colPickerAmber = devtools.ColAmber
	colPickerAudit = devtools.ColCoral
)

// HostPicker handles interactive canvas inspection (throttled hover highlight +
// click-to-select + Esc cancel) directly inside Process A before Process B events.
type HostPicker struct {
	mu           sync.Mutex
	active       bool
	lastMoveAt   time.Time
	lastX, lastY float64
	hoverNodeID  uint64
	lastHitName  string

	pickFn      func(wx, wy float32) (nodeID uint64, label string, ok bool)
	syncHoverFn func(nodeID uint64)
	selectFn    func(nodeID uint64)
	onChange    func(active bool)
}

func NewHostPicker(
	pickFn func(wx, wy float32) (uint64, string, bool),
	syncHoverFn func(nodeID uint64),
	selectFn func(nodeID uint64),
	onChange func(active bool),
) *HostPicker {
	return &HostPicker{
		pickFn:      pickFn,
		syncHoverFn: syncHoverFn,
		selectFn:    selectFn,
		onChange:    onChange,
	}
}

func (p *HostPicker) Active() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.active
}

func (p *HostPicker) SetActive(active bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	changed := p.active != active
	p.active = active
	if !active {
		p.hoverNodeID = 0
		p.lastHitName = ""
	}
	syncFn := p.syncHoverFn
	cb := p.onChange
	p.mu.Unlock()

	if !active && syncFn != nil {
		syncFn(0)
	}
	if changed && cb != nil {
		cb(active)
	}
}

// HandleEvent intercepts pointer hover/click, drag-region queries, and Esc when picker mode is active.
func (p *HostPicker) HandleEvent(ev driver.SurfaceEvent) (driver.EventOutcome, bool) {
	if p == nil {
		return driver.OutcomeIgnored, false
	}
	p.mu.Lock()
	if !p.active {
		p.mu.Unlock()
		return driver.OutcomeIgnored, false
	}
	now := time.Now()
	switch ev.Kind {
	case input.DragRegionAt:
		p.mu.Unlock()
		return driver.OutcomeIgnored, true
	case input.KeyPressed:
		if ev.Key == input.KeyEscape {
			p.mu.Unlock()
			p.SetActive(false)
			return driver.OutcomeHandled, true
		}
		p.mu.Unlock()
		return driver.OutcomeIgnored, false
	case input.PointerMove:
		if !p.lastMoveAt.IsZero() && now.Sub(p.lastMoveAt) < pickerThrottleInterval &&
			math.Abs(ev.X-p.lastX) < pickerMinMoveDeltaDIPs &&
			math.Abs(ev.Y-p.lastY) < pickerMinMoveDeltaDIPs {
			p.mu.Unlock()
			return driver.OutcomeHandled, true
		}
		p.lastMoveAt = now
		p.lastX, p.lastY = ev.X, ev.Y
		pickFn, syncFn := p.pickFn, p.syncHoverFn
		prevHover := p.hoverNodeID
		p.mu.Unlock()

		var nid uint64
		var label string
		if pickFn != nil {
			if gotID, gotLabel, ok := pickFn(float32(ev.X), float32(ev.Y)); ok {
				nid, label = gotID, gotLabel
			}
		}
		p.mu.Lock()
		p.hoverNodeID = nid
		p.lastHitName = label
		p.mu.Unlock()
		if nid != prevHover && syncFn != nil {
			syncFn(nid)
		}
		return driver.OutcomeHandled, true
	case input.PointerDown:
		pickFn, selectFn := p.pickFn, p.selectFn
		nid := p.hoverNodeID
		p.mu.Unlock()

		if pickFn != nil {
			if gotID, _, ok := pickFn(float32(ev.X), float32(ev.Y)); ok && gotID != 0 {
				nid = gotID
			}
		}
		if nid != 0 && selectFn != nil {
			selectFn(nid)
		}
		p.SetActive(false)
		return driver.OutcomeHandled, true
	case input.PointerUp, input.PointerCancel:
		p.mu.Unlock()
		return driver.OutcomeHandled, true
	default:
		p.mu.Unlock()
		return driver.OutcomeIgnored, false
	}
}

func resolveInspectorNodeBounds(n ui.DevNodeInfo) geom.RectF {
	if n.ScreenBounds.W > 0 || n.ScreenBounds.H > 0 {
		return n.ScreenBounds
	}
	return n.Bounds
}

func resolveInspectorClip(node ui.DevNodeInfo, bounds, clipVP geom.RectF) (clipRect geom.RectF, useClip bool, visible bool) {
	if bounds.W <= 0 || bounds.H <= 0 {
		return geom.RectF{}, false, false
	}
	vpInter := intersectInspectorRect(bounds, clipVP)
	if vpInter.W <= 0 || vpInter.H <= 0 {
		return geom.RectF{}, false, false
	}
	if node.VisibleRect.W > 0 && node.VisibleRect.H > 0 {
		eff := intersectInspectorRect(node.VisibleRect, clipVP)
		if eff.W <= 0 || eff.H <= 0 {
			return geom.RectF{}, false, false
		}
		if inter := intersectInspectorRect(bounds, eff); inter.W > 0 && inter.H > 0 {
			return eff, true, true
		}
	}
	return clipVP, true, true
}

func renderCanvasInspector(c *ui.Ctx, st *devtools.Store, vpW, vpH float32, appVP geom.RectF, pickerActive, devToolsOpen bool) {
	if c == nil || st == nil || vpW <= 0 || vpH <= 0 {
		return
	}
	fullVP := geom.RectF{X: 0, Y: 0, W: float64(vpW), H: float64(vpH)}
	clipVP := fullVP
	if appVP.W > 0 && appVP.H > 0 {
		clipVP = intersectInspectorRect(fullVP, appVP)
	}
	if clipVP.W <= 0 || clipVP.H <= 0 {
		return
	}
	hoveredID := st.HoveredNodeID.Get(c)
	showAudit := st.ShowAuditOverlay.Get(c)
	_ = st.PinnedFlexRev.Get(c)
	pinnedNodes := st.PinnedFlexNodes()
	// Chrome-like hover-only inspector: never keep a sticky box on SelectedNodeID alone.
	if !pickerActive && !showAudit && len(pinnedNodes) == 0 && (!devToolsOpen || hoveredID == 0) {
		return
	}

	var (
		hoveredNode ui.DevNodeInfo
		hasHovered  bool
		issueLabel  string
		issueRects  []geom.RectF
		pinnedPaint []pinnedFlexEntry
	)
	if hoveredID != 0 {
		if n, ok := st.GetNode(hoveredID); ok {
			hoveredNode = n
			hasHovered = true
		}
	}
	for _, pn := range pinnedNodes {
		pb := resolveInspectorNodeBounds(pn)
		if pb.W <= 0 || pb.H <= 0 {
			continue
		}
		pinnedPaint = append(pinnedPaint, pinnedFlexEntry{
			node:     pn,
			bounds:   pb,
			children: collectLiveInspectorChildren(st, pn),
		})
	}
	for _, iss := range st.AuditIssuesSnapshot() {
		if iss.NodeID == hoveredID && hoveredID != 0 && issueLabel == "" {
			issueLabel = iss.Kind
		}
		if (iss.NodeID == hoveredID && hoveredID != 0) || showAudit {
			if iss.NodeID != 0 {
				if in, ok := st.GetNode(iss.NodeID); ok {
					ib := resolveInspectorNodeBounds(in)
					if ib.W > 0 && ib.H > 0 {
						issueRects = append(issueRects, ib)
					}
					continue
				}
			}
			if iss.Bounds.W > 0 && iss.Bounds.H > 0 {
				issueRects = append(issueRects, geom.RectF{
					X: float64(iss.Bounds.X),
					Y: float64(iss.Bounds.Y),
					W: float64(iss.Bounds.W),
					H: float64(iss.Bounds.H),
				})
			}
		}
	}

	var hovBounds geom.RectF
	var hovClip geom.RectF
	var hovUseClip bool
	var hovChildren []ui.DevNodeInfo
	if hasHovered {
		hovBounds = resolveInspectorNodeBounds(hoveredNode)
		var visible bool
		hovClip, hovUseClip, visible = resolveInspectorClip(hoveredNode, hovBounds, clipVP)
		if !visible {
			hasHovered = false
		} else if hoveredNode.Gap > 0 {
			hovChildren = collectLiveInspectorChildren(st, hoveredNode)
		}
	}

	canvasBox := ui.Box(c).
		Absolute().
		Pos(0, 0).
		Size(ui.Px(vpW), ui.Px(vpH)).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "DevTools Canvas Inspector",
			TestID: "dev-picker-canvas",
		})
	canvasBox = canvasBox.PassThrough()
	if pickerActive {
		canvasBox = canvasBox.Cursor(input.CursorCrosshair)
	}
	canvasBox.Draw(func(cv *ui.Canvas, _ geom.RectF) {
		if cv == nil {
			return
		}
		for i := range pinnedPaint {
			pf := &pinnedPaint[i]
			pClip, pUseClip, pVis := resolveInspectorClip(pf.node, pf.bounds, clipVP)
			if !pVis {
				continue
			}
			if pUseClip {
				cv.PushClip(pClip)
			}
			paintPinnedFlexCanvas(cv, pf.node, pf.bounds, pf.children)
			if pUseClip {
				cv.PopClip()
			}
		}
		if hasHovered {
			if hovUseClip {
				cv.PushClip(hovClip)
			}
			paintHoveredNodeCanvas(cv, hoveredNode, hovBounds, hovChildren, issueLabel != "")
			if hovUseClip {
				cv.PopClip()
			}
		}
		if len(issueRects) > 0 {
			cv.PushClip(clipVP)
			for _, ir := range issueRects {
				drawCanvasDashedRect(cv, ir, 4, 3, 1.5, colPickerAudit.WithAlpha(0.9))
			}
			cv.PopClip()
		}
	})

	if hasHovered {
		anchor := intersectInspectorRect(hovBounds, hovClip)
		if anchor.W <= 0 || anchor.H <= 0 {
			anchor = hovBounds
		}
		renderInspectorHUDCallout(c, hoveredNode, hovBounds, anchor, issueLabel, clipVP)
	}
}

type pinnedFlexEntry struct {
	node     ui.DevNodeInfo
	bounds   geom.RectF
	children []ui.DevNodeInfo
}

func intersectInspectorRect(a, b geom.RectF) geom.RectF {
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func collectLiveInspectorChildren(st *devtools.Store, parent ui.DevNodeInfo) []ui.DevNodeInfo {
	if parent.FlexDir != "row" && parent.FlexDir != "col" && parent.FlexDir != "column" {
		return nil
	}
	var children []ui.DevNodeInfo
	for _, cid := range st.NodeChildrenIDs(uint64(parent.ID)) {
		ch, ok := st.GetNode(cid)
		if !ok || !ch.Visible {
			continue
		}
		b := resolveInspectorNodeBounds(ch)
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		ch.Bounds = b
		ch.ScreenBounds = b
		children = append(children, ch)
	}
	isRow := parent.FlexDir == "row"
	slices.SortFunc(children, func(a, b ui.DevNodeInfo) int {
		if isRow {
			if a.Bounds.X < b.Bounds.X {
				return -1
			}
			if a.Bounds.X > b.Bounds.X {
				return 1
			}
			return 0
		}
		if a.Bounds.Y < b.Bounds.Y {
			return -1
		}
		if a.Bounds.Y > b.Bounds.Y {
			return 1
		}
		return 0
	})
	return children
}

func paintHoveredNodeCanvas(cv *ui.Canvas, node ui.DevNodeInfo, b geom.RectF, children []ui.DevNodeInfo, hasAudit bool) {
	padT := float64(max(node.Pad[0], 0))
	padR := float64(max(node.Pad[1], 0))
	padB := float64(max(node.Pad[2], 0))
	padL := float64(max(node.Pad[3], 0))

	padCol := colPickerPad.WithAlpha(0.18)
	if padT > 0 {
		cv.FillRect(geom.RectF{X: b.X, Y: b.Y, W: b.W, H: min(padT, b.H)}, padCol)
	}
	if padB > 0 {
		h := min(padB, b.H)
		cv.FillRect(geom.RectF{X: b.X, Y: b.Y + b.H - h, W: b.W, H: h}, padCol)
	}
	midH := max(b.H-padT-padB, 0)
	if padL > 0 && midH > 0 {
		cv.FillRect(geom.RectF{X: b.X, Y: b.Y + padT, W: min(padL, b.W), H: midH}, padCol)
	}
	if padR > 0 && midH > 0 {
		w := min(padR, b.W)
		cv.FillRect(geom.RectF{X: b.X + b.W - w, Y: b.Y + padT, W: w, H: midH}, padCol)
	}

	contentRect := geom.RectF{
		X: b.X + padL,
		Y: b.Y + padT,
		W: max(b.W-padL-padR, 0),
		H: max(b.H-padT-padB, 0),
	}
	fillCol := colPickerFill.WithAlpha(0.16)
	lineCol := colPickerIce.WithAlpha(0.84)
	if contentRect.W > 0 && contentRect.H > 0 {
		cv.FillRect(contentRect, fillCol)
		if padT > 0 || padR > 0 || padB > 0 || padL > 0 {
			cv.Border(contentRect, [4]float32{}, 1, lineCol.WithAlpha(0.55))
		}
	} else {
		cv.FillRect(b, fillCol)
	}
	cv.Border(b, [4]float32{}, 1, lineCol)

	// Corner tick handles for crisp Chrome DevTools precision.
	tick := min(float64(5), min(b.W, b.H)*0.25)
	if tick >= 1.5 {
		x0, y0 := float32(b.X), float32(b.Y)
		x1, y1 := float32(b.X+b.W), float32(b.Y+b.H)
		tl := float32(tick)
		tc := colPickerIce
		cv.Line([2]float32{x0, y0}, [2]float32{x0 + tl, y0}, 1.5, tc)
		cv.Line([2]float32{x0, y0}, [2]float32{x0, y0 + tl}, 1.5, tc)
		cv.Line([2]float32{x1 - tl, y0}, [2]float32{x1, y0}, 1.5, tc)
		cv.Line([2]float32{x1, y0}, [2]float32{x1, y0 + tl}, 1.5, tc)
		cv.Line([2]float32{x0, y1}, [2]float32{x0 + tl, y1}, 1.5, tc)
		cv.Line([2]float32{x0, y1 - tl}, [2]float32{x0, y1}, 1.5, tc)
		cv.Line([2]float32{x1 - tl, y1}, [2]float32{x1, y1}, 1.5, tc)
		cv.Line([2]float32{x1, y1 - tl}, [2]float32{x1, y1}, 1.5, tc)
	}

	paintCanvasFlexGuides(cv, node, b, contentRect, children, false)

	if node.Clip != "" {
		clipRect := geom.RectF{X: b.X - 1, Y: b.Y - 1, W: b.W + 2, H: b.H + 2}
		drawCanvasDashedRect(cv, clipRect, 4, 3, 1.25, colPickerAmber.WithAlpha(0.85))
	}
	if hasAudit {
		drawCanvasDashedRect(cv, b, 4, 3, 1.5, colPickerAudit)
	}
}

func paintPinnedFlexCanvas(cv *ui.Canvas, node ui.DevNodeInfo, b geom.RectF, children []ui.DevNodeInfo) {
	if b.W <= 0 || b.H <= 0 {
		return
	}
	contentRect := geom.RectF{
		X: b.X + float64(max(node.Pad[3], 0)),
		Y: b.Y + float64(max(node.Pad[0], 0)),
		W: max(b.W-float64(max(node.Pad[3], 0)+max(node.Pad[1], 0)), 0),
		H: max(b.H-float64(max(node.Pad[0], 0)+max(node.Pad[2], 0)), 0),
	}
	drawCanvasDashedRect(cv, b, 4, 3, 1.25, colPickerIce.WithAlpha(0.72))
	paintCanvasFlexGuides(cv, node, b, contentRect, children, true)
	for _, ch := range children {
		drawCanvasDashedRect(cv, ch.Bounds, 3, 3, 1, colPickerIce.WithAlpha(0.42))
	}
}

func paintCanvasFlexGuides(cv *ui.Canvas, node ui.DevNodeInfo, bounds, contentRect geom.RectF, children []ui.DevNodeInfo, forceGuide bool) {
	isRow := node.FlexDir == "row"
	isCol := node.FlexDir == "col" || node.FlexDir == "column"
	if (!isRow && !isCol) || (!forceGuide && node.Gap <= 0) {
		return
	}
	guideRect := contentRect
	if guideRect.W <= 0 || guideRect.H <= 0 {
		guideRect = bounds
	}
	gapFill := colPickerGap.WithAlpha(0.18)
	gapGuide := colPickerGap.WithAlpha(0.65)
	if isRow {
		cy := float32(guideRect.Y + guideRect.H*0.5)
		drawCanvasDashedLine(cv, [2]float32{float32(guideRect.X), cy}, [2]float32{float32(guideRect.X + guideRect.W), cy}, 4, 4, 1, gapGuide)
		if node.Gap > 0 {
			for i := 0; i+1 < len(children); i++ {
				gx0 := children[i].Bounds.X + children[i].Bounds.W
				gx1 := children[i+1].Bounds.X
				if gx1 > gx0+0.5 {
					gr := geom.RectF{X: gx0, Y: guideRect.Y, W: gx1 - gx0, H: guideRect.H}
					cv.FillRect(gr, gapFill)
					drawCanvasDashedRect(cv, gr, 3, 3, 1, gapGuide)
				}
			}
		}
		return
	}
	cx := float32(guideRect.X + guideRect.W*0.5)
	drawCanvasDashedLine(cv, [2]float32{cx, float32(guideRect.Y)}, [2]float32{cx, float32(guideRect.Y + guideRect.H)}, 4, 4, 1, gapGuide)
	if node.Gap > 0 {
		for i := 0; i+1 < len(children); i++ {
			gy0 := children[i].Bounds.Y + children[i].Bounds.H
			gy1 := children[i+1].Bounds.Y
			if gy1 > gy0+0.5 {
				gr := geom.RectF{X: guideRect.X, Y: gy0, W: guideRect.W, H: gy1 - gy0}
				cv.FillRect(gr, gapFill)
				drawCanvasDashedRect(cv, gr, 3, 3, 1, gapGuide)
			}
		}
	}
}

func drawCanvasDashedRect(cv *ui.Canvas, r geom.RectF, dash, gap, width float32, col ui.Color) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	x0, y0 := float32(r.X), float32(r.Y)
	x1, y1 := float32(r.X+r.W), float32(r.Y+r.H)
	drawCanvasDashedLine(cv, [2]float32{x0, y0}, [2]float32{x1, y0}, dash, gap, width, col)
	drawCanvasDashedLine(cv, [2]float32{x1, y0}, [2]float32{x1, y1}, dash, gap, width, col)
	drawCanvasDashedLine(cv, [2]float32{x1, y1}, [2]float32{x0, y1}, dash, gap, width, col)
	drawCanvasDashedLine(cv, [2]float32{x0, y1}, [2]float32{x0, y0}, dash, gap, width, col)
}

func drawCanvasDashedLine(cv *ui.Canvas, a, b [2]float32, dash, gap, width float32, col ui.Color) {
	dx, dy := b[0]-a[0], b[1]-a[1]
	total := float32(math.Hypot(float64(dx), float64(dy)))
	if total <= 0 || dash <= 0 {
		return
	}
	ux, uy := dx/total, dy/total
	step := dash + max(gap, 1)
	for dist := float32(0); dist < total; dist += step {
		end := min(dist+dash, total)
		cv.Line([2]float32{a[0] + ux*dist, a[1] + uy*dist}, [2]float32{a[0] + ux*end, a[1] + uy*end}, width, col)
	}
}

func renderInspectorHUDCallout(c *ui.Ctx, node ui.DevNodeInfo, bounds, anchor geom.RectF, issueLabel string, vp geom.RectF) {
	hudW := ui.UseState(c, float32(220))
	hudH := ui.UseState(c, float32(46))

	if anchor.W <= 0 || anchor.H <= 0 {
		anchor = bounds
	}
	hx, hy := computeHUDPositionInRect(anchor, hudW.Get(c), hudH.Get(c), vp)

	// Keep the HUD callout at the same sibling ZOrder as canvasBox (emitted immediately after
	// canvasBox) so it always sits above the highlight canvas while sharing identical occlusion
	// rules beneath the In-Window DevTools drawer and status chrome.
	ui.Col(c).
		Absolute().
		Pos(hx, hy).
		Size(ui.Hug, ui.Hug).
		MaxW(ui.Px(max(float32(vp.W)-16, 160))).
		Radius(6).
		PadXY(8, 6).
		Gap(4).
		Bg(devtools.ColPillBg).
		Border(ui.Stroke(1, devtools.ColBorder)).
		Shadow(ui.Shadow{Blur: 12, OffsetY: 4, Color: ui.RGBA(0, 0, 0, 0.42)}).
		PassThrough().
		OnLayout(func(b, _ geom.RectF) {
			if b.W > 0 {
				hudW.Set(float32(math.Round(b.W)))
			}
			if b.H > 0 {
				hudH.Set(float32(math.Round(b.H)))
			}
		}).
		Access(ui.Access{
			Role:   input.RoleStatus,
			Label:  fmt.Sprintf("%s #%d", node.Kind, node.ID),
			TestID: "dev-inspector-hud",
		}).
		Body(func() {
			ui.Row(c).
				Gap(5).
				Cross(ui.AlignCenter).
				PassThrough().
				Body(func() {
					ui.Text(c, node.Kind, devtools.StyleMono()).Fg(devtools.KindColor(node.Kind)).NoWrap()
					ui.Text(c, fmt.Sprintf("#%d", node.ID), devtools.StyleMono()).Fg(devtools.ColTextMuted).NoWrap()
					if node.TestID != "" {
						ui.Text(c, fmt.Sprintf("%q", node.TestID), devtools.StyleMono()).Fg(devtools.ColIce).NoWrap()
					}
					ui.Text(c, fmt.Sprintf("%s×%s", fmtDimHUD(bounds.W), fmtDimHUD(bounds.H)), devtools.StyleMono()).
						Fg(devtools.ColText).
						NoWrap()
				})

			hasPad := node.Pad[0] > 0 || node.Pad[1] > 0 || node.Pad[2] > 0 || node.Pad[3] > 0
			hasGap := node.Gap > 0
			hasLayer := node.LayerID > 0
			hasRebuild := node.RebuildCount > 0
			hasClip := node.Clip != ""
			hasIssue := issueLabel != ""
			if hasPad || hasGap || hasLayer || hasRebuild || hasClip || hasIssue {
				ui.Key(c, "hud-chips", func() {
					ui.Row(c).
						Gap(4).
						Cross(ui.AlignCenter).
						PassThrough().
						Body(func() {
							if hasPad {
								ui.Key(c, "pad", func() {
									devtools.Chip(c, fmtPadCompactHUD(node.Pad), devtools.ColEmerald, devtools.ColWell).PassThrough()
								})
							}
							if hasGap {
								ui.Key(c, "gap", func() {
									devtools.Chip(c, "gap "+fmtDimHUD(float64(node.Gap)), devtools.ColViolet, devtools.ColWell).PassThrough()
								})
							}
							if hasLayer {
								ui.Key(c, "layer", func() {
									devtools.Chip(c, fmt.Sprintf("L%d", node.LayerID), devtools.ColBlue, devtools.ColWell).PassThrough()
								})
							}
							if hasRebuild {
								ui.Key(c, "reb", func() {
									devtools.Chip(c, fmt.Sprintf("rebuild×%d", node.RebuildCount), devtools.ColAmber, devtools.ColWell).PassThrough()
								})
							}
							if hasClip {
								ui.Key(c, "clip", func() {
									devtools.Chip(c, "clip:"+node.Clip, devtools.ColAmber, devtools.ColWell).PassThrough()
								})
							}
							if hasIssue {
								ui.Key(c, "issue", func() {
									devtools.Chip(c, issueLabel, devtools.ColCoral, devtools.ColCoralFill).PassThrough()
								})
							}
						})
				})
			}
		})
}

func computeHUDPositionInRect(elem geom.RectF, hudW, hudH float32, vp geom.RectF) (x, y float32) {
	const margin = float32(8)
	if hudW <= 0 {
		hudW = 200
	}
	if hudH <= 0 {
		hudH = 44
	}
	minX := float32(vp.X) + margin
	minY := float32(vp.Y) + margin
	maxX := max(float32(vp.X+vp.W)-hudW-margin, minX)
	maxY := max(float32(vp.Y+vp.H)-hudH-margin, minY)

	y = float32(elem.Y) - hudH - margin
	if y < minY {
		below := float32(elem.Y+elem.H) + margin
		if below <= maxY {
			y = below
		} else {
			y = min(max(below, minY), maxY)
		}
	} else if y > maxY {
		y = maxY
	}
	x = float32(elem.X)
	if x > maxX {
		x = maxX
	}
	if x < minX {
		x = minX
	}
	return x, y
}

func fmtDimHUD(v float64) string {
	r := math.Round(v)
	if math.Abs(v-r) < 0.05 {
		return fmt.Sprintf("%.0f", r)
	}
	return fmt.Sprintf("%.1f", v)
}

func fmtPadCompactHUD(pad [4]float32) string {
	if pad[0] == pad[1] && pad[1] == pad[2] && pad[2] == pad[3] {
		return "pad " + fmtDimHUD(float64(pad[0]))
	}
	if pad[0] == pad[2] && pad[1] == pad[3] {
		return fmt.Sprintf("pad %s/%s", fmtDimHUD(float64(pad[0])), fmtDimHUD(float64(pad[1])))
	}
	return fmt.Sprintf("pad %s/%s/%s/%s",
		fmtDimHUD(float64(pad[0])), fmtDimHUD(float64(pad[1])), fmtDimHUD(float64(pad[2])), fmtDimHUD(float64(pad[3])))
}
