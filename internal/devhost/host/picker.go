package host

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/geom"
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
	colPickerIce     = devtools.ColIce
	colPickerFill    = devtools.ColIceSoft
	colPickerPad     = devtools.ColEmerald
	colPickerGap     = devtools.ColViolet
	colPickerAmber   = devtools.ColAmber
	colPickerAudit   = devtools.ColCoral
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

// HandleEvent intercepts pointer hover/click and Esc when picker mode is active.
func (p *HostPicker) HandleEvent(ev driver.SurfaceEvent) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	if !p.active {
		p.mu.Unlock()
		return false
	}
	now := time.Now()
	switch ev.Kind {
	case input.KeyPressed:
		if ev.Key == input.KeyEscape {
			p.mu.Unlock()
			p.SetActive(false)
			return true
		}
		p.mu.Unlock()
		return false
	case input.PointerMove:
		if !p.lastMoveAt.IsZero() && now.Sub(p.lastMoveAt) < pickerThrottleInterval &&
			math.Abs(ev.X-p.lastX) < pickerMinMoveDeltaDIPs &&
			math.Abs(ev.Y-p.lastY) < pickerMinMoveDeltaDIPs {
			p.mu.Unlock()
			return true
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
		return true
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
		return true
	case input.PointerUp, input.PointerCancel:
		p.mu.Unlock()
		return true
	default:
		p.mu.Unlock()
		return false
	}
}

func resolveInspectorNodeBounds(n ui.DevNodeInfo) geom.RectF {
	if n.ScreenBounds.W > 0 || n.ScreenBounds.H > 0 {
		return n.ScreenBounds
	}
	return n.Bounds
}

func renderCanvasInspector(c *ui.Ctx, st *devtools.Store, vpW, vpH float32, pickerActive, devToolsOpen bool) {
	if st == nil {
		return
	}
	hoveredID := st.HoveredNodeID.Get(c)
	selectedID := st.SelectedNodeID.Get(c)
	showAudit := st.ShowAuditOverlay.Get(c)
	_ = st.PinnedFlexRev.Get(c)
	pinnedNodes := st.PinnedFlexNodes()
	if !pickerActive && !devToolsOpen && !showAudit && hoveredID == 0 && len(pinnedNodes) == 0 {
		return
	}

	if devToolsOpen && selectedID != 0 {
		if n, ok := st.GetNode(selectedID); ok {
			b := resolveInspectorNodeBounds(n)
			if b.W > 0 && b.H > 0 {
				renderInspectorOutline(c, b, n.Pad, colPickerIce, 1.5, uint64(n.ID) == hoveredID, false)
			}
		}
	}

	if hoveredID != 0 {
		if n, ok := st.GetNode(hoveredID); ok {
			b := resolveInspectorNodeBounds(n)
			if b.W > 0 && b.H > 0 {
				renderInspectorOutline(c, b, n.Pad, colPickerIce, 1.75, true, true)
				renderNodeTooltip(c, n, b, vpW, vpH)
				if n.Gap > 0 && (n.FlexDir == "row" || n.FlexDir == "col" || n.FlexDir == "column") {
					renderFlexGapGuides(c, st, n)
				}
			}
		}
	}

	for _, pn := range pinnedNodes {
		if pn.ID == ui.NodeID(hoveredID) {
			continue
		}
		renderFlexGapGuides(c, st, pn)
	}

	if showAudit {
		for _, iss := range st.AuditIssuesSnapshot() {
			if iss.NodeID == 0 {
				continue
			}
			if n, ok := st.GetNode(iss.NodeID); ok {
				b := resolveInspectorNodeBounds(n)
				if b.W <= 0 || b.H <= 0 {
					continue
				}
				ui.Key(c, fmt.Sprintf("audit-%d-%s", iss.NodeID, iss.Kind), func() {
					ui.Box(c).
						Float().
						PassThrough().
						Pos(float32(b.X), float32(b.Y)).
						Size(ui.Px(float32(b.W)), ui.Px(float32(b.H))).
						Border(ui.Border{Width: 1.5, Color: colPickerAudit.WithAlpha(0.85), Style: ui.BorderDashed})
				})
			}
		}
	}
}

func renderInspectorOutline(c *ui.Ctx, b geom.RectF, pad [4]float32, col ui.Color, width float32, showPad, dashedClip bool) {
	x, y, w, h := float32(b.X), float32(b.Y), float32(b.W), float32(b.H)
	ui.Box(c).
		Float().
		PassThrough().
		Pos(x, y).
		Size(ui.Px(w), ui.Px(h)).
		Bg(colPickerFill.WithAlpha(0.22)).
		Border(ui.Stroke(width, col.WithAlpha(0.88)))

	if showPad {
		pt, pr, pb, pl := pad[0], pad[1], pad[2], pad[3]
		if pt > 0 && h > pt {
			ui.Box(c).Float().PassThrough().Pos(x, y).Size(ui.Px(w), ui.Px(min(pt, h))).Bg(colPickerPad.WithAlpha(0.22))
		}
		if pb > 0 && h > pb {
			ui.Box(c).Float().PassThrough().Pos(x, y+max(h-pb, 0)).Size(ui.Px(w), ui.Px(min(pb, h))).Bg(colPickerPad.WithAlpha(0.22))
		}
		midH := max(h-pt-pb, 0)
		if midH > 0 {
			if pl > 0 && w > pl {
				ui.Box(c).Float().PassThrough().Pos(x, y+pt).Size(ui.Px(min(pl, w)), ui.Px(midH)).Bg(colPickerPad.WithAlpha(0.22))
			}
			if pr > 0 && w > pr {
				ui.Box(c).Float().PassThrough().Pos(x+max(w-pr, 0), y+pt).Size(ui.Px(min(pr, w)), ui.Px(midH)).Bg(colPickerPad.WithAlpha(0.22))
			}
		}
	}
	if dashedClip {
		ui.Box(c).
			Float().
			PassThrough().
			Pos(x-1, y-1).
			Size(ui.Px(w+2), ui.Px(h+2)).
			Border(ui.Border{Width: 1, Color: colPickerAmber.WithAlpha(0.45), Style: ui.BorderDashed})
	}
}

func renderFlexGapGuides(c *ui.Ctx, st *devtools.Store, parent ui.DevNodeInfo) {
	pb := resolveInspectorNodeBounds(parent)
	if pb.W <= 0 || pb.H <= 0 {
		return
	}
	children := st.NodeChildrenIDs(uint64(parent.ID))
	if len(children) < 2 {
		return
	}
	isRow := parent.FlexDir == "row"
	for i := 0; i+1 < len(children); i++ {
		c1, ok1 := st.GetNode(children[i])
		c2, ok2 := st.GetNode(children[i+1])
		if !ok1 || !ok2 {
			continue
		}
		b1 := resolveInspectorNodeBounds(c1)
		b2 := resolveInspectorNodeBounds(c2)
		if isRow {
			gx0 := float32(b1.X + b1.W)
			gx1 := float32(b2.X)
			if gx1 > gx0+0.5 {
				ui.Key(c, fmt.Sprintf("gap-r-%d-%d", parent.ID, i), func() {
					ui.Box(c).Float().PassThrough().Pos(gx0, float32(pb.Y)).Size(ui.Px(gx1-gx0), ui.Px(float32(pb.H))).
						Bg(colPickerGap.WithAlpha(0.20)).
						Border(ui.Border{Width: 1, Color: colPickerGap.WithAlpha(0.65), Style: ui.BorderDashed})
				})
			}
		} else {
			gy0 := float32(b1.Y + b1.H)
			gy1 := float32(b2.Y)
			if gy1 > gy0+0.5 {
				ui.Key(c, fmt.Sprintf("gap-c-%d-%d", parent.ID, i), func() {
					ui.Box(c).Float().PassThrough().Pos(float32(pb.X), gy0).Size(ui.Px(float32(pb.W)), ui.Px(gy1-gy0)).
						Bg(colPickerGap.WithAlpha(0.20)).
						Border(ui.Border{Width: 1, Color: colPickerGap.WithAlpha(0.65), Style: ui.BorderDashed})
				})
			}
		}
	}
}

func renderNodeTooltip(c *ui.Ctx, n ui.DevNodeInfo, b geom.RectF, vpW, vpH float32) {
	tag := devtools.FormatNodeShort(n)
	dims := fmt.Sprintf("%.0f×%.0f", b.W, b.H)
	tx := min(max(float32(b.X), 6), max(vpW-220, 6))
	ty := float32(b.Y) - 24
	if ty < 6 {
		ty = min(float32(b.Y+b.H)+4, max(vpH-28, 6))
	}
	ui.Row(c).
		Float().
		PassThrough().
		ZOrder(20).
		Pos(tx, ty).
		H(ui.Px(20)).
		PadXY(7, 0).
		Gap(6).
		Radius(5).
		Bg(devtools.ColChrome.WithAlpha(0.96)).
		Border(ui.Stroke(1, devtools.ColIce.WithAlpha(0.65))).
		Shadow(ui.Shadow{Blur: 10, OffsetY: 2, Color: ui.RGBA(0, 0, 0, 0.35)}).
		Cross(ui.AlignCenter).
		Body(func() {
			ui.Text(c, trimTextWithEllipsis(tag, 28), devtools.StyleMonoSmall()).Fg(devtools.ColTextStrong).NoWrap()
			ui.Text(c, dims, devtools.StyleMonoSmall()).Fg(devtools.ColIce).NoWrap()
		})
}
