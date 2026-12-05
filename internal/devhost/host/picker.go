package host

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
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
	colIceFill     = paint.HexA(0x38BDF82E)
	colIceHairline = paint.HexA(0x38BDF8CC)
	colIceTick     = paint.Hex(0x38BDF8)
	colPadFill     = paint.HexA(0x34D3992E)
	colGapFill     = paint.HexA(0xA78BFA38)
	colGapGuide    = paint.HexA(0xA78BFA99)
	colClipAmber   = paint.Hex(0xFBBF24)
	colAuditCoral  = paint.Hex(0xF87171)
)

// renderCanvasInspector renders the Chrome DevTools-grade canvas overlay and
// floating auto-flipping precision HUD callout inside Process A's overlay.
// Emits 0 primitives when picker is inactive and DevTools is closed or idle.
func renderCanvasInspector(c *ui.Ctx, st *devtools.Store, vpW, vpH float32, pickerActive, devToolsOpen bool) {
	if c == nil || st == nil || vpW <= 0 || vpH <= 0 {
		return
	}
	hoveredID := st.HoveredNodeID.Peek()
	selectedID := st.SelectedNodeID.Peek()
	targetID := hoveredID
	if targetID == 0 {
		targetID = selectedID
	}
	if !pickerActive && (!devToolsOpen || targetID == 0) {
		return
	}

	var (
		node        ui.DevNodeInfo
		hasNode     bool
		children    []ui.DevNodeInfo
		issueLabel  string
		issueBounds []geom.RectF
	)
	if targetID != 0 {
		if n, ok := st.NodeByID[targetID]; ok {
			node = n
			hasNode = true
			if (n.FlexDir == "row" || n.FlexDir == "col") && n.Gap > 0 {
				for _, cid := range st.NodeChildren[targetID] {
					if ch, ok := st.NodeByID[cid]; ok && ch.Visible && ch.Bounds.W > 0 && ch.Bounds.H > 0 {
						children = append(children, ch)
					}
				}
				slices.SortFunc(children, func(a, b ui.DevNodeInfo) int {
					if n.FlexDir == "row" {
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
			}
		}
	}
	for _, iss := range st.AuditLayout.Issues {
		if iss.NodeID == targetID && targetID != 0 && issueLabel == "" {
			issueLabel = iss.Kind
		}
		if iss.Bounds.W > 0 && iss.Bounds.H > 0 {
			if iss.NodeID == targetID || pickerActive {
				issueBounds = append(issueBounds, geom.RectF{
					X: float64(iss.Bounds.X),
					Y: float64(iss.Bounds.Y),
					W: float64(iss.Bounds.W),
					H: float64(iss.Bounds.H),
				})
			}
		}
	}

	canvasBox := ui.Box(c.KeyStr("inspector-canvas")).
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
	canvasBox.Draw(func(p *paint.Painter, _ geom.RectF) {
		if p == nil {
			return
		}
		if hasNode && node.Bounds.W > 0 && node.Bounds.H > 0 {
			paintInspectedNodeOverlay(p, node, children, issueLabel != "")
		}
		for _, ib := range issueBounds {
			drawDashedRect(p, ib, 4, 3, 1.5, colAuditCoral)
		}
	})

	if hasNode && node.Bounds.W > 0 && node.Bounds.H > 0 {
		renderInspectorHUDCallout(c, node, issueLabel, vpW, vpH)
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

	// 3. Flex / Stack Gap visualization (Violet #A78BFA38 gap bands + dashed axis guide).
	if (node.FlexDir == "row" || node.FlexDir == "col") && node.Gap > 0 {
		guideRect := contentRect
		if guideRect.W <= 0 || guideRect.H <= 0 {
			guideRect = b
		}
		if node.FlexDir == "row" {
			cy := float32(guideRect.Y + guideRect.H*0.5)
			drawDashedLine(p, paint.PtF{X: float32(guideRect.X), Y: cy}, paint.PtF{X: float32(guideRect.X + guideRect.W), Y: cy}, 4, 4, 1, colGapGuide)
			for i := 0; i+1 < len(children); i++ {
				gx0 := children[i].Bounds.X + children[i].Bounds.W
				gx1 := children[i+1].Bounds.X
				if gx1 > gx0 {
					p.FillRect(geom.RectF{X: gx0, Y: guideRect.Y, W: gx1 - gx0, H: guideRect.H}, colGapFill)
				}
			}
		} else {
			cx := float32(guideRect.X + guideRect.W*0.5)
			drawDashedLine(p, paint.PtF{X: cx, Y: float32(guideRect.Y)}, paint.PtF{X: cx, Y: float32(guideRect.Y + guideRect.H)}, 4, 4, 1, colGapGuide)
			for i := 0; i+1 < len(children); i++ {
				gy0 := children[i].Bounds.Y + children[i].Bounds.H
				gy1 := children[i+1].Bounds.Y
				if gy1 > gy0 {
					p.FillRect(geom.RectF{X: guideRect.X, Y: gy0, W: guideRect.W, H: gy1 - gy0}, colGapFill)
				}
			}
		}
	}

	// 4. Clip mask outline (Amber) and direct audit marker (Coral dashed).
	if node.Clip != "" {
		clipRect := geom.RectF{X: b.X - 1, Y: b.Y - 1, W: b.W + 2, H: b.H + 2}
		p.StrokeRect(clipRect, 1.5, colClipAmber)
	}
	if hasAudit {
		drawDashedRect(p, b, 4, 3, 1.5, colAuditCoral)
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

func renderInspectorHUDCallout(c *ui.Ctx, node ui.DevNodeInfo, issueLabel string, vpW, vpH float32) {
	hudW := ui.Use(c.KeyStr("hud-w"), func() *ui.State[float32] { return ui.NewState[float32](220) })
	hudH := ui.Use(c.KeyStr("hud-h"), func() *ui.State[float32] { return ui.NewState[float32](48) })

	hx, hy := computeHUDPosition(node.Bounds, hudW.Get(c), hudH.Get(c), vpW, vpH)

	ui.Col(c.KeyStr("inspector-hud")).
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
			ui.Row(c.KeyStr("hud-head")).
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
				ui.Row(c.KeyStr("hud-chips")).
					Gap(4).
					Align(ui.AlignStart, ui.AlignCenter).
					PassThrough().
					Body(func() {
						if hasPad {
							devtools.Chip(c.KeyStr("chip-pad"), fmtPadCompact(node.Pad), devtools.ColEmerald, devtools.ColWell).PassThrough()
						}
						if hasGap {
							devtools.Chip(c.KeyStr("chip-gap"), "gap "+fmtDim(float64(node.Gap)), devtools.ColViolet, devtools.ColWell).PassThrough()
						}
						if hasLayer {
							devtools.Chip(c.KeyStr("chip-layer"), fmt.Sprintf("L%d", node.LayerID), devtools.ColBlue, devtools.ColWell).PassThrough()
						}
						if hasRebuild {
							devtools.Chip(c.KeyStr("chip-reb"), fmt.Sprintf("rebuild×%d", node.RebuildCount), devtools.ColAmber, devtools.ColWell).PassThrough()
						}
						if hasClip {
							devtools.Chip(c.KeyStr("chip-clip"), "clip:"+node.Clip, devtools.ColAmber, devtools.ColWell).PassThrough()
						}
						if hasIssue {
							devtools.Chip(c.KeyStr("chip-issue"), issueLabel, devtools.ColCoral, devtools.ColCoralFill).PassThrough()
						}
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
	inFlight    atomic.Bool
}

func (p *pickerController) reset() {
	p.mu.Lock()
	p.hasLastPick = false
	p.lastPickAt = time.Time{}
	p.mu.Unlock()
}

func (p *pickerController) allowPickMove(x, y float64, now time.Time) bool {
	if p.inFlight.Load() {
		return false
	}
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

func localPickNodeAt(st *devtools.Store, x, y float64) (uint64, bool) {
	if st == nil || len(st.Nodes) == 0 {
		return 0, false
	}
	for i := len(st.Nodes) - 1; i >= 0; i-- {
		nd := st.Nodes[i]
		if !nd.Visible || nd.Kind == "Scope" || nd.Bounds.W <= 0 || nd.Bounds.H <= 0 {
			continue
		}
		if x >= nd.Bounds.X && x <= nd.Bounds.X+nd.Bounds.W &&
			y >= nd.Bounds.Y && y <= nd.Bounds.Y+nd.Bounds.H {
			return uint64(nd.ID), true
		}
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
			px := int(math.Round(ev.X))
			py := int(math.Round(ev.Y))
			m.picker.reset()
			st.SetPickerActive(false)
			_ = h.OpenDevTools()
			if h.bridge != nil {
				go func() {
					_ = st.JumpToPixel(px, py)
					h.postMain(func() {
						h.syncOverlayFromMount()
						h.renderCompositeOnMain()
					})
				}()
			} else {
				_ = st.JumpToPixel(px, py)
			}
			h.syncOverlayFromMount()
			h.renderCompositeOnMain()
			return driver.OutcomeHandled
		}

		// Left click selects the hovered/picked node, switches to Elements, opens DevTools, exits Picker.
		if ev.Button == 0 {
			targetID := h.pickSelectAt(st, ev.X, ev.Y)
			if targetID != 0 {
				st.SelectNode(targetID)
			}
			st.ActiveTab.Set(devtools.TabElements)
			m.picker.reset()
			st.SetPickerActive(false)
			_ = h.OpenDevTools()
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
	if h.bridge == nil || !h.bridge.hasUpstream() {
		id, _ := localPickNodeAt(st, x, y)
		st.HoverNode(id)
		h.syncOverlayFromMount()
		h.renderCompositeOnMain()
		return
	}
	m := h.mount
	if !m.picker.inFlight.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer m.picker.inFlight.Store(false)
		resp, err := h.bridge.upstreamCommand(fmt.Sprintf("pick %d %d", int(math.Round(x)), int(math.Round(y))))
		if err != nil || !resp.OK {
			return
		}
		var hits []ui.DevNodeInfo
		if len(resp.Data) > 0 {
			_ = json.Unmarshal(resp.Data, &hits)
		}
		h.postMain(func() {
			if !st.PickerActive.Peek() {
				return
			}
			var topID uint64
			if len(hits) > 0 {
				topID = uint64(hits[0].ID)
				if _, ok := st.NodeByID[topID]; !ok {
					seedPickedNodes(st, hits)
				}
			}
			st.HoverNode(topID)
			h.syncOverlayFromMount()
			h.renderCompositeOnMain()
		})
	}()
}

func (h *Host) pickSelectAt(st *devtools.Store, x, y float64) uint64 {
	if h.bridge != nil && h.bridge.hasUpstream() {
		if resp, err := h.bridge.upstreamCommand(fmt.Sprintf("pick %d %d", int(math.Round(x)), int(math.Round(y)))); err == nil && resp.OK && len(resp.Data) > 0 {
			var hits []ui.DevNodeInfo
			if jerr := json.Unmarshal(resp.Data, &hits); jerr == nil && len(hits) > 0 {
				topID := uint64(hits[0].ID)
				if _, ok := st.NodeByID[topID]; !ok {
					seedPickedNodes(st, hits)
				}
				return topID
			}
		}
	}
	if id, ok := localPickNodeAt(st, x, y); ok {
		return id
	}
	return st.HoveredNodeID.Peek()
}

func seedPickedNodes(st *devtools.Store, hits []ui.DevNodeInfo) {
	if st == nil || len(hits) == 0 {
		return
	}
	if st.NodeByID == nil {
		st.NodeByID = make(map[uint64]ui.DevNodeInfo, len(hits))
	}
	for _, nd := range hits {
		id := uint64(nd.ID)
		if _, exists := st.NodeByID[id]; !exists {
			st.NodeByID[id] = nd
			st.Nodes = append(st.Nodes, nd)
		}
	}
}

func isOverrideActive(st *devtools.Store) (overrideActive, scrubActive bool, warnCount, jankCount int) {
	if st == nil {
		return false, false, 0, 0
	}
	scrubActive = st.ScrubMaxPrim.Peek() >= 0 || st.ScrubMaxBatch.Peek() >= 0
	motionActive := st.Motion.Paused || (st.Motion.TimeScale != 0 && math.Abs(st.Motion.TimeScale-1) > 1e-4)
	envActive := st.Env.RightToLeft || st.Env.HighContrast || st.Env.ReduceMotion ||
		len(st.Overrides.Active) > 0 || (st.OverlayMask != "" && strings.ToLower(st.OverlayMask) != "off")
	overrideActive = scrubActive || motionActive || envActive
	warnCount = len(st.AuditLayout.Issues)
	budgetMS := st.JankBundle.ThresholdMS
	if budgetMS <= 0 {
		budgetMS = 16.6
	}
	for _, f := range st.JankBundle.Frames {
		if float64(f.TotalNS)/float64(time.Millisecond) > budgetMS {
			jankCount++
		}
	}
	return overrideActive, scrubActive, warnCount, jankCount
}
