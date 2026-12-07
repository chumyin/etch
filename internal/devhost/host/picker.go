package host

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

const (
	pickerThrottleInterval = 33 * time.Millisecond // <= 30Hz
	pickerMinMoveDeltaDIPs = 4.0
)

var (
	// Cosmofi Starfield canvas overlay tokens (muted mineral/botanical tints so underlying text stays crisp).
	colIceFill     = paint.HexA(0xA19EC224)
	colIceHairline = paint.HexA(0xA19EC2CC)
	colIceTick     = paint.Hex(0xA19EC2)
	colPadFill     = paint.HexA(0x7DAD9626)
	colGapFill     = paint.HexA(0xC88DA52E)
	colGapGuide    = paint.HexA(0xC88DA599)
	colFlexOutline = paint.HexA(0xA19EC2B8)
	colFlexChild   = paint.HexA(0xA19EC266)
	colClipAmber   = paint.Hex(0xBD9976)
	colAuditCoral  = paint.Hex(0xDC8789)
)

type liveNodeGeometry struct {
	bounds  geom.RectF
	visible geom.RectF
	clip    geom.RectF
	hasClip bool
}

func isPureTranslationVisible(l scene.LayerGPU) bool {
	return l.Visible() &&
		math.Abs(float64(l.Transform[0]-1)) < 1e-4 &&
		math.Abs(float64(l.Transform[3]-1)) < 1e-4 &&
		math.Abs(float64(l.Transform[1])) < 1e-4 &&
		math.Abs(float64(l.Transform[2])) < 1e-4
}

// resolveLiveNodeGeometry computes a DevNodeInfo's live DIP bounds, ancestor clip,
// and clipped visible bounds using live FramePlan.Layers transforms without IPC.
func resolveLiveNodeGeometry(node ui.DevNodeInfo, byID map[uint64]ui.DevNodeInfo, layers []scene.LayerGPU, vpW, vpH float32) liveNodeGeometry {
	var chain [64]ui.DevNodeInfo
	depth := 0
	chain[depth] = node
	depth++
	curID := uint64(node.Parent)
	for curID != 0 && depth < len(chain) {
		pn, ok := byID[curID]
		if !ok {
			break
		}
		chain[depth] = pn
		depth++
		curID = uint64(pn.Parent)
	}

	var (
		accDX, accDY float64
		clip         geom.RectF
		hasClip      bool
	)
	for i := depth - 1; i >= 0; i-- {
		cur := chain[i]
		if cur.Portal {
			accDX, accDY = 0, 0
			clip = geom.RectF{}
			hasClip = false
		}
		if cur.LayerID != 0 && int(cur.LayerID) < len(layers) && isPureTranslationVisible(layers[cur.LayerID]) {
			accDX = float64(layers[cur.LayerID].Transform[4]) - cur.Bounds.X
			accDY = float64(layers[cur.LayerID].Transform[5]) - cur.Bounds.Y
		}
		curLive := geom.RectF{
			X: cur.Bounds.X + accDX,
			Y: cur.Bounds.Y + accDY,
			W: cur.Bounds.W,
			H: cur.Bounds.H,
		}
		if i > 0 {
			if cur.ScrollLayerID != 0 || cur.Clip != "" || cur.ContentW > 0 || cur.ContentH > 0 {
				if !hasClip {
					clip = curLive
					hasClip = true
				} else {
					clip = intersectRectF(clip, curLive)
				}
			}
			if cur.ScrollLayerID != 0 && cur.LayerID != 0 && int(cur.ScrollLayerID) < len(layers) && int(cur.LayerID) < len(layers) {
				clipL := layers[cur.LayerID]
				contentL := layers[cur.ScrollLayerID]
				if isPureTranslationVisible(clipL) && isPureTranslationVisible(contentL) {
					accDX += float64(contentL.Transform[4]-clipL.Transform[4]) + float64(cur.ScrollX)
					accDY += float64(contentL.Transform[5]-clipL.Transform[5]) + float64(cur.ScrollY)
				}
			}
		}
	}

	bounds := geom.RectF{
		X: node.Bounds.X + accDX,
		Y: node.Bounds.Y + accDY,
		W: node.Bounds.W,
		H: node.Bounds.H,
	}
	visible := bounds
	if hasClip {
		visible = intersectRectF(visible, clip)
	}
	if vpW > 0 && vpH > 0 {
		visible = intersectRectF(visible, geom.RectF{X: 0, Y: 0, W: float64(vpW), H: float64(vpH)})
	}
	return liveNodeGeometry{
		bounds:  bounds,
		visible: visible,
		clip:    clip,
		hasClip: hasClip,
	}
}

func resolveInspectorTargetGeometry(st *devtools.Store, layers []scene.LayerGPU, vpW, vpH float32, targetID uint64) (liveNodeGeometry, bool) {
	if st == nil || targetID == 0 {
		return liveNodeGeometry{}, false
	}
	_, nodeByID, _ := st.SnapshotNodes()
	n, ok := nodeByID[targetID]
	if !ok {
		return liveNodeGeometry{}, false
	}
	return resolveLiveNodeGeometry(n, nodeByID, layers, vpW, vpH), true
}

func collectLiveFlexChildren(parent ui.DevNodeInfo, nodeByID map[uint64]ui.DevNodeInfo, nodeChildren map[uint64][]uint64, appLayers []scene.LayerGPU, vpW, vpH float32) []ui.DevNodeInfo {
	if parent.FlexDir != "row" && parent.FlexDir != "col" {
		return nil
	}
	var children []ui.DevNodeInfo
	for _, cid := range nodeChildren[uint64(parent.ID)] {
		if ch, ok := nodeByID[cid]; ok && ch.Visible && ch.Bounds.W > 0 && ch.Bounds.H > 0 {
			cg := resolveLiveNodeGeometry(ch, nodeByID, appLayers, vpW, vpH)
			ch.Bounds = cg.bounds
			children = append(children, ch)
		}
	}
	slices.SortFunc(children, func(a, b ui.DevNodeInfo) int {
		if parent.FlexDir == "row" {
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

func computePinnedFlexLiveUnion(st *devtools.Store, layers []scene.LayerGPU, vpW, vpH float32) geom.RectF {
	ids := st.PinnedFlexSnapshot()
	if len(ids) == 0 {
		return geom.RectF{}
	}
	_, nodeByID, _ := st.SnapshotNodes()
	var u geom.RectF
	hasU := false
	for _, id := range ids {
		n, ok := nodeByID[id]
		if !ok {
			continue
		}
		g := resolveLiveNodeGeometry(n, nodeByID, layers, vpW, vpH)
		if g.visible.W <= 0 || g.visible.H <= 0 {
			continue
		}
		if !hasU {
			u = g.visible
			hasU = true
		} else {
			u = unionRectF(u, g.visible)
		}
	}
	return u
}

type pinnedFlexPaint struct {
	node     ui.DevNodeInfo
	geom     liveNodeGeometry
	children []ui.DevNodeInfo
}

// renderCanvasInspector renders Chrome DevTools-grade canvas overlays, pinned flex
// container guides, optional audit outlines, and the auto-flipping HUD callout.
// Emits 0 primitives when picker/pins/audits are off and DevTools is closed or idle.
func renderCanvasInspector(c *ui.Ctx, st *devtools.Store, appLayers []scene.LayerGPU, vpW, vpH float32, pickerActive, devToolsOpen bool) {
	if c == nil || st == nil || vpW <= 0 || vpH <= 0 {
		return
	}
	hoveredID := st.HoveredNodeID.Peek()
	targetID := hoveredID
	pinnedIDs := st.PinnedFlexSnapshot()
	showAudit := st.ShowAuditOverlay != nil && st.ShowAuditOverlay.Peek()
	if !pickerActive && !showAudit && len(pinnedIDs) == 0 && (!devToolsOpen || targetID == 0) {
		return
	}

	var (
		node        ui.DevNodeInfo
		targetGeom  liveNodeGeometry
		hasNode     bool
		children    []ui.DevNodeInfo
		issueLabel  string
		issueBounds []geom.RectF
		pinnedFlex  []pinnedFlexPaint
	)
	_, nodeByID, nodeChildren := st.SnapshotNodes()
	auditLayout := st.SnapshotAuditLayout()
	if targetID != 0 {
		if n, ok := nodeByID[targetID]; ok {
			node = n
			targetGeom = resolveLiveNodeGeometry(n, nodeByID, appLayers, vpW, vpH)
			node.Bounds = targetGeom.bounds
			hasNode = true
			if n.Gap > 0 {
				children = collectLiveFlexChildren(n, nodeByID, nodeChildren, appLayers, vpW, vpH)
			}
		}
	}
	for _, pid := range pinnedIDs {
		pn, ok := nodeByID[pid]
		if !ok {
			continue
		}
		pg := resolveLiveNodeGeometry(pn, nodeByID, appLayers, vpW, vpH)
		if pg.visible.W <= 0 || pg.visible.H <= 0 {
			continue
		}
		pn.Bounds = pg.bounds
		pinnedFlex = append(pinnedFlex, pinnedFlexPaint{
			node:     pn,
			geom:     pg,
			children: collectLiveFlexChildren(pn, nodeByID, nodeChildren, appLayers, vpW, vpH),
		})
	}
	for _, iss := range auditLayout.Issues {
		if iss.NodeID == targetID && targetID != 0 && issueLabel == "" {
			issueLabel = iss.Kind
		}
		if (iss.NodeID == targetID && targetID != 0) || showAudit {
			if iss.NodeID != 0 {
				if in, ok := nodeByID[iss.NodeID]; ok {
					ig := resolveLiveNodeGeometry(in, nodeByID, appLayers, vpW, vpH)
					if ig.visible.W > 0 && ig.visible.H > 0 {
						issueBounds = append(issueBounds, ig.visible)
					}
					continue
				}
			}
			if iss.Bounds.W > 0 && iss.Bounds.H > 0 {
				issueBounds = append(issueBounds, geom.RectF{
					X: float64(iss.Bounds.X),
					Y: float64(iss.Bounds.Y),
					W: float64(iss.Bounds.W),
					H: float64(iss.Bounds.H),
				})
			}
		}
	}

	canvasBox := ui.Box(c).
		Float().
		Pos(0, 0).
		Size(ui.Px(vpW), ui.Px(vpH)).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "DevTools Canvas Inspector",
			TestID: "dev-picker-canvas",
		})
	if !pickerActive {
		canvasBox = canvasBox.PassThrough()
	} else {
		canvasBox = canvasBox.Cursor(input.CursorCrosshair)
	}
	showTarget := hasNode && targetGeom.visible.W > 0 && targetGeom.visible.H > 0
	canvasBox.Draw(func(p *paint.Painter, _ geom.RectF) {
		if p == nil {
			return
		}
		for i := range pinnedFlex {
			pf := &pinnedFlex[i]
			if pf.geom.hasClip {
				p.PushClip(pf.geom.clip)
			}
			paintPinnedFlexOverlay(p, pf.node, pf.children)
			if pf.geom.hasClip {
				p.PopClip()
			}
		}
		if showTarget {
			if targetGeom.hasClip {
				p.PushClip(targetGeom.clip)
			}
			paintInspectedNodeOverlay(p, node, children, issueLabel != "")
			if targetGeom.hasClip {
				p.PopClip()
			}
		}
		for _, ib := range issueBounds {
			drawDashedRect(p, ib, 4, 3, 1.5, colAuditCoral)
		}
	})

	if showTarget {
		renderInspectorHUDCallout(c, node, targetGeom.visible, issueLabel, vpW, vpH)
	}
}

func paintInspectedNodeOverlay(p *paint.Painter, node ui.DevNodeInfo, children []ui.DevNodeInfo, hasAudit bool) {
	b := node.Bounds
	padT := float64(max(node.Pad[0], 0))
	padR := float64(max(node.Pad[1], 0))
	padB := float64(max(node.Pad[2], 0))
	padL := float64(max(node.Pad[3], 0))

	// 1. Padding bands (translucent Emerald #34D3992E).
	if padT > 0 {
		h := min(padT, b.H)
		p.FillRect(geom.RectF{X: b.X, Y: b.Y, W: b.W, H: h}, colPadFill)
	}
	if padB > 0 {
		h := min(padB, b.H)
		p.FillRect(geom.RectF{X: b.X, Y: b.Y + b.H - h, W: b.W, H: h}, colPadFill)
	}
	midH := max(b.H-padT-padB, 0)
	if padL > 0 && midH > 0 {
		w := min(padL, b.W)
		p.FillRect(geom.RectF{X: b.X, Y: b.Y + padT, W: w, H: midH}, colPadFill)
	}
	if padR > 0 && midH > 0 {
		w := min(padR, b.W)
		p.FillRect(geom.RectF{X: b.X + b.W - w, Y: b.Y + padT, W: w, H: midH}, colPadFill)
	}

	// 2. Content box (translucent Optical Ice #38BDF82E + crisp 1px #38BDF8CC border + corner ticks).
	contentRect := geom.RectF{
		X: b.X + padL,
		Y: b.Y + padT,
		W: max(b.W-padL-padR, 0),
		H: max(b.H-padT-padB, 0),
	}
	if contentRect.W > 0 && contentRect.H > 0 {
		p.FillRect(contentRect, colIceFill)
		if padT > 0 || padR > 0 || padB > 0 || padL > 0 {
			p.StrokeRect(contentRect, 1, colIceHairline)
		}
	} else {
		p.FillRect(b, colIceFill)
	}
	p.StrokeRect(b, 1, colIceHairline)

	// Corner tick handles.
	tick := min(float64(5), min(b.W, b.H)*0.25)
	if tick >= 1.5 {
		x0, y0 := float32(b.X), float32(b.Y)
		x1, y1 := float32(b.X+b.W), float32(b.Y+b.H)
		tl := float32(tick)
		p.Line(paint.PtF{X: x0, Y: y0}, paint.PtF{X: x0 + tl, Y: y0}, 1.5, colIceTick)
		p.Line(paint.PtF{X: x0, Y: y0}, paint.PtF{X: x0, Y: y0 + tl}, 1.5, colIceTick)
		p.Line(paint.PtF{X: x1 - tl, Y: y0}, paint.PtF{X: x1, Y: y0}, 1.5, colIceTick)
		p.Line(paint.PtF{X: x1, Y: y0}, paint.PtF{X: x1, Y: y0 + tl}, 1.5, colIceTick)
		p.Line(paint.PtF{X: x0, Y: y1}, paint.PtF{X: x0 + tl, Y: y1}, 1.5, colIceTick)
		p.Line(paint.PtF{X: x0, Y: y1 - tl}, paint.PtF{X: x0, Y: y1}, 1.5, colIceTick)
		p.Line(paint.PtF{X: x1 - tl, Y: y1}, paint.PtF{X: x1, Y: y1}, 1.5, colIceTick)
		p.Line(paint.PtF{X: x1, Y: y1 - tl}, paint.PtF{X: x1, Y: y1}, 1.5, colIceTick)
	}

	// 3. Flex / Stack Gap visualization (Remnant #C88DA5 gap bands + dashed axis guide).
	paintFlexGuidesAndGaps(p, node, contentRect, children, false)

	// 4. Clip mask outline (Regolith) and direct audit marker (Afterglow dashed).
	if node.Clip != "" {
		clipRect := geom.RectF{X: b.X - 1, Y: b.Y - 1, W: b.W + 2, H: b.H + 2}
		p.StrokeRect(clipRect, 1.5, colClipAmber)
	}
	if hasAudit {
		drawDashedRect(p, b, 4, 3, 1.5, colAuditCoral)
	}
}

func paintPinnedFlexOverlay(p *paint.Painter, node ui.DevNodeInfo, children []ui.DevNodeInfo) {
	b := node.Bounds
	if b.W <= 0 || b.H <= 0 {
		return
	}
	contentRect := geom.RectF{
		X: b.X + float64(max(node.Pad[3], 0)),
		Y: b.Y + float64(max(node.Pad[0], 0)),
		W: max(b.W-float64(max(node.Pad[3], 0)+max(node.Pad[1], 0)), 0),
		H: max(b.H-float64(max(node.Pad[0], 0)+max(node.Pad[2], 0)), 0),
	}
	drawDashedRect(p, b, 4, 3, 1.25, colFlexOutline)
	paintFlexGuidesAndGaps(p, node, contentRect, children, true)
	for _, ch := range children {
		drawDashedRect(p, ch.Bounds, 3, 3, 1, colFlexChild)
	}
}

func paintFlexGuidesAndGaps(p *paint.Painter, node ui.DevNodeInfo, contentRect geom.RectF, children []ui.DevNodeInfo, forceGuide bool) {
	if (node.FlexDir != "row" && node.FlexDir != "col") || (!forceGuide && node.Gap <= 0) {
		return
	}
	guideRect := contentRect
	if guideRect.W <= 0 || guideRect.H <= 0 {
		guideRect = node.Bounds
	}
	if node.FlexDir == "row" {
		cy := float32(guideRect.Y + guideRect.H*0.5)
		drawDashedLine(p, paint.PtF{X: float32(guideRect.X), Y: cy}, paint.PtF{X: float32(guideRect.X + guideRect.W), Y: cy}, 4, 4, 1, colGapGuide)
		if node.Gap > 0 {
			for i := 0; i+1 < len(children); i++ {
				gx0 := children[i].Bounds.X + children[i].Bounds.W
				gx1 := children[i+1].Bounds.X
				if gx1 > gx0 {
					p.FillRect(geom.RectF{X: gx0, Y: guideRect.Y, W: gx1 - gx0, H: guideRect.H}, colGapFill)
				}
			}
		}
		return
	}
	cx := float32(guideRect.X + guideRect.W*0.5)
	drawDashedLine(p, paint.PtF{X: cx, Y: float32(guideRect.Y)}, paint.PtF{X: cx, Y: float32(guideRect.Y + guideRect.H)}, 4, 4, 1, colGapGuide)
	if node.Gap > 0 {
		for i := 0; i+1 < len(children); i++ {
			gy0 := children[i].Bounds.Y + children[i].Bounds.H
			gy1 := children[i+1].Bounds.Y
			if gy1 > gy0 {
				p.FillRect(geom.RectF{X: guideRect.X, Y: gy0, W: guideRect.W, H: gy1 - gy0}, colGapFill)
			}
		}
	}
}

func drawDashedRect(p *paint.Painter, r geom.RectF, dash, gap, width float32, col paint.Color) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	x0, y0 := float32(r.X), float32(r.Y)
	x1, y1 := float32(r.X+r.W), float32(r.Y+r.H)
	drawDashedLine(p, paint.PtF{X: x0, Y: y0}, paint.PtF{X: x1, Y: y0}, dash, gap, width, col)
	drawDashedLine(p, paint.PtF{X: x1, Y: y0}, paint.PtF{X: x1, Y: y1}, dash, gap, width, col)
	drawDashedLine(p, paint.PtF{X: x1, Y: y1}, paint.PtF{X: x0, Y: y1}, dash, gap, width, col)
	drawDashedLine(p, paint.PtF{X: x0, Y: y1}, paint.PtF{X: x0, Y: y0}, dash, gap, width, col)
}

func drawDashedLine(p *paint.Painter, a, b paint.PtF, dash, gap, width float32, col paint.Color) {
	dx := b.X - a.X
	dy := b.Y - a.Y
	total := float32(math.Hypot(float64(dx), float64(dy)))
	if total <= 0 || dash <= 0 {
		return
	}
	ux := dx / total
	uy := dy / total
	step := dash + max(gap, 1)
	for dist := float32(0); dist < total; dist += step {
		end := min(dist+dash, total)
		p0 := paint.PtF{X: a.X + ux*dist, Y: a.Y + uy*dist}
		p1 := paint.PtF{X: a.X + ux*end, Y: a.Y + uy*end}
		p.Line(p0, p1, width, col)
	}
}

func renderInspectorHUDCallout(c *ui.Ctx, node ui.DevNodeInfo, anchor geom.RectF, issueLabel string, vpW, vpH float32) {
	hudW := ui.UseState(c, float32(220))
	hudH := ui.UseState(c, float32(48))

	if anchor.W <= 0 || anchor.H <= 0 {
		anchor = node.Bounds
	}
	hx, hy := computeHUDPosition(anchor, hudW.Get(c), hudH.Get(c), vpW, vpH)

	ui.Col(c).
		Float().
		Pos(hx, hy).
		Size(ui.Hug, ui.Hug).
		MaxW(ui.Px(max(vpW-16, 160))).
		Radius(6).
		Pad(ui.PadXY(8, 6)).
		Gap(4).
		Bg(devtools.ColPillBg).
		Border(ui.Border{Width: 1, Color: devtools.ColBorder}).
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
				Align(ui.AlignStart, ui.AlignCenter).
				PassThrough().
				Body(func() {
					ui.Text(c, node.Kind, devtools.StyleMono()).Fg(devtools.KindColor(node.Kind)).NoWrap(true)
					ui.Text(c, fmt.Sprintf("#%d", node.ID), devtools.StyleMono()).Fg(devtools.ColTextMuted).NoWrap(true)
					if node.TestID != "" {
						ui.Text(c, fmt.Sprintf("%q", node.TestID), devtools.StyleMono()).Fg(devtools.ColIce).NoWrap(true)
					}
					ui.Text(c, fmt.Sprintf("%s×%s", fmtDim(node.Bounds.W), fmtDim(node.Bounds.H)), devtools.StyleMono()).
						Fg(devtools.ColText).
						NoWrap(true)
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
						Align(ui.AlignStart, ui.AlignCenter).
						PassThrough().
						Body(func() {
							if hasPad {
								ui.Key(c, "pad", func() {
									devtools.Chip(c, fmtPadCompact(node.Pad), devtools.ColEmerald, devtools.ColWell).PassThrough()
								})
							}
							if hasGap {
								ui.Key(c, "gap", func() {
									devtools.Chip(c, "gap "+fmtDim(float64(node.Gap)), devtools.ColViolet, devtools.ColWell).PassThrough()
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

func computeHUDPosition(elem geom.RectF, hudW, hudH, vpW, vpH float32) (x, y float32) {
	const margin = float32(8)
	if hudW <= 0 {
		hudW = 200
	}
	if hudH <= 0 {
		hudH = 44
	}
	y = float32(elem.Y) - hudH - margin
	if y < margin {
		below := float32(elem.Y+elem.H) + margin
		if below+hudH <= vpH-margin {
			y = below
		} else if vpH-hudH-margin >= margin {
			y = min(max(below, margin), vpH-hudH-margin)
		} else {
			y = margin
		}
	}
	x = float32(elem.X)
	maxX := max(vpW-hudW-margin, margin)
	if x > maxX {
		x = maxX
	}
	if x < margin {
		x = margin
	}
	return x, y
}

func fmtDim(v float64) string {
	r := math.Round(v)
	if math.Abs(v-r) < 0.05 {
		return fmt.Sprintf("%.0f", r)
	}
	return fmt.Sprintf("%.1f", v)
}

func fmtPadCompact(pad [4]float32) string {
	if pad[0] == pad[1] && pad[1] == pad[2] && pad[2] == pad[3] {
		return "pad " + fmtDim(float64(pad[0]))
	}
	if pad[0] == pad[2] && pad[1] == pad[3] {
		return fmt.Sprintf("pad %s/%s", fmtDim(float64(pad[0])), fmtDim(float64(pad[1])))
	}
	return fmt.Sprintf("pad %s/%s/%s/%s",
		fmtDim(float64(pad[0])), fmtDim(float64(pad[1])), fmtDim(float64(pad[2])), fmtDim(float64(pad[3])))
}

type pickerController struct {
	mu          sync.Mutex
	lastPickAt  time.Time
	lastPickX   float64
	lastPickY   float64
	hasLastPick bool
}

func (p *pickerController) reset() {
	p.mu.Lock()
	p.hasLastPick = false
	p.lastPickAt = time.Time{}
	p.mu.Unlock()
}

func (p *pickerController) allowPickMove(x, y float64, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.hasLastPick {
		if math.Hypot(x-p.lastPickX, y-p.lastPickY) < pickerMinMoveDeltaDIPs {
			return false
		}
		if now.Sub(p.lastPickAt) < pickerThrottleInterval {
			return false
		}
	}
	p.lastPickX = x
	p.lastPickY = y
	p.lastPickAt = now
	p.hasLastPick = true
	return true
}

func (p *pickerController) recordPick(x, y float64, now time.Time) {
	p.mu.Lock()
	p.lastPickX = x
	p.lastPickY = y
	p.lastPickAt = now
	p.hasLastPick = true
	p.mu.Unlock()
}

func localPickNodeAt(st *devtools.Store, appLayers []scene.LayerGPU, vpW, vpH float32, x, y float64) (uint64, bool) {
	nodes, byID, _ := st.SnapshotNodes()
	if len(nodes) == 0 {
		return 0, false
	}

	depthOf := func(id uint64) int {
		depth := 0
		cur := id
		for steps := 0; steps < 64; steps++ {
			n, ok := byID[cur]
			if !ok || n.Parent == 0 {
				break
			}
			depth++
			cur = uint64(n.Parent)
		}
		return depth
	}

	better := func(d int, area float64, idx int, bestD int, bestArea float64, bestIdx int) bool {
		if d != bestD {
			return d > bestD
		}
		if math.Abs(area-bestArea) > 1e-3 {
			return area < bestArea
		}
		return idx > bestIdx
	}

	var (
		hasConcrete      bool
		bestConcreteID   uint64
		bestConcreteD    int
		bestConcreteArea float64
		bestConcreteIdx  int

		hasScope      bool
		bestScopeID   uint64
		bestScopeD    int
		bestScopeArea float64
		bestScopeIdx  int
	)

	for i, nd := range nodes {
		if !nd.Visible || nd.Bounds.W <= 0 || nd.Bounds.H <= 0 {
			continue
		}
		g := resolveLiveNodeGeometry(nd, byID, appLayers, vpW, vpH)
		if g.visible.W <= 0 || g.visible.H <= 0 {
			continue
		}
		if x < g.visible.X || x > g.visible.X+g.visible.W ||
			y < g.visible.Y || y > g.visible.Y+g.visible.H {
			continue
		}
		id := uint64(nd.ID)
		d := depthOf(id)
		area := g.bounds.W * g.bounds.H
		if nd.Kind == "Scope" {
			if !hasScope || better(d, area, i, bestScopeD, bestScopeArea, bestScopeIdx) {
				hasScope = true
				bestScopeID = id
				bestScopeD = d
				bestScopeArea = area
				bestScopeIdx = i
			}
			continue
		}
		if !hasConcrete || better(d, area, i, bestConcreteD, bestConcreteArea, bestConcreteIdx) {
			hasConcrete = true
			bestConcreteID = id
			bestConcreteD = d
			bestConcreteArea = area
			bestConcreteIdx = i
		}
	}
	if hasConcrete {
		return bestConcreteID, true
	}
	if hasScope {
		return bestScopeID, true
	}
	return 0, false
}

func (h *Host) isPickerActive() bool {
	if h == nil || h.mount == nil {
		return false
	}
	return h.mount.isPickerActive()
}

func (h *Host) handlePickerEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	m := h.mount
	if m == nil {
		return driver.OutcomeIgnored
	}
	st := m.ensureStore()
	if st == nil || !st.PickerActive.Peek() {
		return driver.OutcomeIgnored
	}

	switch ev.Kind {
	case driver.KeyPressed:
		if ev.Key == driver.KeyEscape {
			m.picker.reset()
			st.SetPickerActive(false)
			h.syncOverlayFromMount()
			h.renderCompositeOnMain()
			return driver.OutcomeHandled
		}
		return driver.OutcomeIgnored

	case driver.PointerMove:
		now := h.nowFn()
		if !m.picker.allowPickMove(ev.X, ev.Y, now) {
			return driver.OutcomeHandled
		}
		h.pickHoverAt(st, ev.X, ev.Y)
		return driver.OutcomeHandled

	case driver.PointerDown:
		// Shift+Click or right-click triggers X-Ray pixel inspection.
		if ev.Mods&driver.ModShift != 0 || ev.Button == 2 {
			h.pickerConsumedDown = true
			px := int(math.Round(ev.X))
			py := int(math.Round(ev.Y))
			m.picker.reset()
			st.SetPickerActive(false)
			_ = h.OpenDevTools()
			_ = st.JumpToPixel(px, py)
			h.syncOverlayFromMount()
			h.renderCompositeOnMain()
			return driver.OutcomeHandled
		}

		// Left click selects the hovered/picked node, switches to Elements, opens DevTools, exits Picker.
		if ev.Button == 0 {
			h.pickerConsumedDown = true
			if st.NodeCount() == 0 {
				px, py := ev.X, ev.Y
				m.enqueueAsync(func() {
					_ = st.RefreshTreeSync()
				}, func() {
					if targetID := h.pickSelectAt(st, px, py); targetID != 0 {
						st.SelectNode(targetID)
					}
					st.ActiveTab.Set(devtools.TabElements)
					_ = h.OpenDevTools()
					h.syncOverlayFromMount()
					h.renderCompositeOnMain()
				})
			} else {
				targetID := h.pickSelectAt(st, ev.X, ev.Y)
				if targetID != 0 {
					st.SelectNode(targetID)
				}
				st.ActiveTab.Set(devtools.TabElements)
				_ = h.OpenDevTools()
			}
			m.picker.reset()
			st.SetPickerActive(false)
			h.syncOverlayFromMount()
			h.renderCompositeOnMain()
		}
		return driver.OutcomeHandled

	case driver.PointerUp, driver.PointerCancel:
		return driver.OutcomeHandled
	}
	return driver.OutcomeIgnored
}

func (h *Host) pickHoverAt(st *devtools.Store, x, y float64) {
	h.pickerLastX = x
	h.pickerLastY = y
	dw, dh, _ := h.currentSurfaceSize()
	id, _ := localPickNodeAt(st, h.liveAppLayers(), float32(dw), float32(dh), x, y)
	st.HoverNode(id)
	h.syncOverlayFromMount()
	h.renderCompositeOnMain()
}

func (h *Host) pickSelectAt(st *devtools.Store, x, y float64) uint64 {
	dw, dh, _ := h.currentSurfaceSize()
	if id, ok := localPickNodeAt(st, h.liveAppLayers(), float32(dw), float32(dh), x, y); ok {
		return id
	}
	return st.HoveredNodeID.Peek()
}

func isOverrideActive(st *devtools.Store) (overrideActive, scrubActive bool, warnCount, jankCount int) {
	if st == nil {
		return false, false, 0, 0
	}
	return st.DiagnosticsSummary()
}
