package overlay

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// DockEdge identifies the viewport boundary an EdgeDock is currently anchored against.
type DockEdge uint8

const (
	DockBottom DockEdge = iota
	DockTop
	DockLeft
	DockRight
)

// IsVertical reports whether e is a vertical side boundary (DockLeft or DockRight).
func (e DockEdge) IsVertical() bool {
	return e == DockLeft || e == DockRight
}

// DockState stores the normalized anchor state of an EdgeDock: which edge it is
// docked to and its normalized [0..1] fraction along that edge.
type DockState struct {
	Edge   DockEdge
	Offset float32
}

// EdgeDockOpts configures a headless draggable EdgeDock container.
type EdgeDockOpts struct {
	Margin         float32           // Boundary inset in DIPs (default 14).
	Spring         motion.SpringSpec // Snap/glide spring (default SpringSnappy.ForDIP()).
	SizeSpring     motion.SpringSpec // Morph width/height spring (default SpringSnappy.ForDIP()).
	ThrowLookahead float32           // Velocity lookahead seconds on release (default 0.14).
	DragSlop       float32           // Pointer drag threshold DIPs (default 4; <0 disables).
	AllowSideMorph *bool             // Whether DockLeft/DockRight report Vertical=true (default true).
	DisableDrag    bool
	Label          string
	TestID         string
	OnDockChange   func(DockState)
	OnClick        func(*ui.InputEvent)
}

// EdgeDockParts exposes the pre-positioned, drag-wired Handle and live orientation
// state passed to EdgeDock's render callback.
type EdgeDockParts struct {
	Handle   ui.Handle
	Edge     DockEdge
	Vertical bool
	Dragging bool
	Hovering bool

	// Content wraps the inner dock content so EdgeDock can measure its natural
	// size without constraint clipping and smoothly spring-morph Handle's bounds.
	Content func(body func()) ui.Handle
}

type edgeDockCtrl struct {
	fallbackDock   *ui.State[DockState]
	dragging       *ui.State[bool]
	hovering       *ui.State[bool]
	dragX          *ui.State[float32]
	dragY          *ui.State[float32]
	vpW            *ui.State[float32]
	vpH            *ui.State[float32]
	natW           *ui.State[float32]
	natH           *ui.State[float32]
	hasMeasured    bool
	posInitialized bool

	curX       float32
	curY       float32
	dragStartX float32
	dragStartY float32
	lastShellW float32
	lastShellH float32
	lastVPW    float32
	lastVPH    float32
	relVelX    float32
	relVelY    float32
	hasThrow   bool
}

// EdgeDock renders a headless draggable floating dock anchored to any viewport
// boundary. Dragging smoothly tracks the pointer, morphs orientation live when
// approaching left/right boundaries (Vertical=true), throws/snaps to the nearest
// boundary on release via spring physics, and smoothly animates size changes.
func EdgeDock(
	c *ui.Ctx,
	dock *ui.State[DockState],
	render func(c *ui.Ctx, d EdgeDockParts),
	opts ...EdgeDockOpts,
) {
	if c == nil || render == nil {
		return
	}
	var o EdgeDockOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	margin := o.Margin
	if margin <= 0 {
		margin = 14
	}
	posSpring := o.Spring
	if posSpring == (motion.SpringSpec{}) {
		posSpring = motion.SpringSnappy.ForDIP()
	}
	sizeSpring := o.SizeSpring
	if sizeSpring == (motion.SpringSpec{}) {
		sizeSpring = motion.SpringSnappy.ForDIP()
	}
	lookahead := o.ThrowLookahead
	if lookahead <= 0 {
		lookahead = 0.14
	}
	allowMorph := true
	if o.AllowSideMorph != nil {
		allowMorph = *o.AllowSideMorph
	}

	ui.Box(c).Float().Pos(0, 0).Fill().PassThrough().Body(func() {
		ui.ScopeWhen(c, true, func(c *ui.Ctx) {
			ctrl := ui.Use(c, func() *edgeDockCtrl {
				return &edgeDockCtrl{
					fallbackDock: ui.NewState(DockState{Edge: DockBottom, Offset: 0.5}),
					dragging:     ui.NewState(false),
					hovering:     ui.NewState(false),
					dragX:        ui.NewState[float32](0),
					dragY:        ui.NewState[float32](0),
					vpW:          ui.NewState[float32](0),
					vpH:          ui.NewState[float32](0),
					natW:         ui.NewState[float32](0),
					natH:         ui.NewState[float32](0),
				}
			})

			dockSt := dock
			if dockSt == nil {
				dockSt = ctrl.fallbackDock
			}

			vp := c.Viewport()
			vpW := ctrl.vpW.Get(c)
			vpH := ctrl.vpH.Get(c)
			if vpW <= 0 {
				vpW = float32(vp.W)
			}
			if vpH <= 0 {
				vpH = float32(vp.H)
			}
			if vpW <= 0 {
				vpW = 320
			}
			if vpH <= 0 {
				vpH = 200
			}

			resized := ctrl.lastVPW > 0 && ctrl.lastVPH > 0 && (vpW != ctrl.lastVPW || vpH != ctrl.lastVPH)
			ctrl.lastVPW = vpW
			ctrl.lastVPH = vpH

			isDragging := ctrl.dragging.Get(c)
			isHovering := ctrl.hovering.Get(c)
			ds := dockSt.Get(c)
			ds.Offset = clampDock01(ds.Offset)
			natW := ctrl.natW.Get(c)
			natH := ctrl.natH.Get(c)

			measured := natW > 0 && natH > 0
			if measured && !ctrl.hasMeasured {
				ctrl.hasMeasured = true
			}

			var curW, curH float32
			if measured {
				szSp := sizeSpring
				if !ctrl.posInitialized {
					szSp.Instant = true
				}
				curW = ui.AnimateFloat(c, natW, szSp)
				curH = ui.AnimateFloat(c, natH, szSp)
				ctrl.lastShellW = curW
				ctrl.lastShellH = curH
			}

			targetX, targetY := dockAnchorPos(ds.Edge, ds.Offset, vpW, vpH, curW, curH, margin)
			liveEdge := ds.Edge
			if isDragging {
				dx := ctrl.dragX.Get(c)
				dy := ctrl.dragY.Get(c)
				minPos := float32(4)
				maxX := max(vpW-max(curW, ctrl.lastShellW)-minPos, minPos)
				maxY := max(vpH-max(curH, ctrl.lastShellH)-minPos, minPos)
				targetX = min(max(dx, minPos), maxX)
				targetY = min(max(dy, minPos), maxY)
				cx := targetX + max(curW, 1)*0.5
				cy := targetY + max(curH, 1)*0.5
				liveEdge = nearestDockEdge(vpW, vpH, cx, cy, allowMorph)
			}

			xSpec := posSpring
			ySpec := posSpring
			if !isDragging && ctrl.hasThrow {
				xSpec.InitialVelocity = float64(ctrl.relVelX)
				ySpec.InitialVelocity = float64(ctrl.relVelY)
				ctrl.relVelX = 0
				ctrl.relVelY = 0
				ctrl.hasThrow = false
			}

			snapPos := isDragging || !ctrl.posInitialized || resized
			if snapPos {
				xSpec.Instant = true
				ySpec.Instant = true
			}
			animX := ui.AnimateFloat(c, targetX, xSpec)
			animY := ui.AnimateFloat(c, targetY, ySpec)
			ctrl.curX = animX
			ctrl.curY = animY
			if measured && !ctrl.posInitialized {
				ctrl.posInitialized = true
			}

			vertical := allowMorph && liveEdge.IsVertical()

			// Anchor inner natural content relative to the active edge so width/height
			// transitions expand smoothly away from the docked side without edge flicker.
			contentFX, contentFY := float32(0), float32(0)
			if measured {
				switch liveEdge {
				case DockBottom:
					contentFX = (curW - natW) * clampDock01(ds.Offset)
					contentFY = curH - natH
				case DockTop:
					contentFX = (curW - natW) * clampDock01(ds.Offset)
					contentFY = 0
				case DockLeft:
					contentFX = 0
					contentFY = (curH - natH) * clampDock01(ds.Offset)
				case DockRight:
					contentFX = curW - natW
					contentFY = (curH - natH) * clampDock01(ds.Offset)
				}
			}

			// Single direct in-flow Fill child forwards SizeFill to nodeScope so
			// pure DirtyLayout resizes trigger OnLayout and rebuild in place.
			ui.Box(c).Fill().PassThrough().
				OnLayout(func(b, _ geom.RectF) {
					if b.W > 0 {
						ctrl.vpW.Set(float32(b.W))
					}
					if b.H > 0 {
						ctrl.vpH.Set(float32(b.H))
					}
				}).
				Body(func() {
					h := ui.Box(c).Float().Pos(animX, animY).Clip(ui.ClipRounded)
					if measured {
						h = h.Size(ui.Px(curW), ui.Px(curH))
					} else {
						h = h.Size(ui.Hug, ui.Hug)
					}

					if o.Label != "" || o.TestID != "" {
						h = h.Access(ui.Access{
							Role:   input.RoleStatus,
							Label:  o.Label,
							TestID: o.TestID,
						})
					}

					if !o.DisableDrag {
						h = h.OnPan(ui.PanOpts{
							Slop:    o.DragSlop,
							OnHover: func(entered bool) { ctrl.hovering.Set(entered) },
							OnClick: o.OnClick,
							OnPan: func(ev *ui.PanEvent) {
								switch ev.Phase {
								case ui.PanStart:
									ctrl.dragStartX = ctrl.curX
									ctrl.dragStartY = ctrl.curY
									ctrl.hasThrow = false
									ctrl.dragX.Set(ctrl.curX + ev.DX)
									ctrl.dragY.Set(ctrl.curY + ev.DY)
									ctrl.dragging.Set(true)
								case ui.PanMove:
									ctrl.dragX.Set(ctrl.dragStartX + ev.DX)
									ctrl.dragY.Set(ctrl.dragStartY + ev.DY)
								case ui.PanEnd, ui.PanCancel:
									cw := ctrl.vpW.Peek()
									ch := ctrl.vpH.Peek()
									if cw <= 0 || ch <= 0 {
										curVP := c.Viewport()
										if cw <= 0 {
											cw = float32(curVP.W)
										}
										if ch <= 0 {
											ch = float32(curVP.H)
										}
									}
									if cw <= 0 {
										cw = vpW
									}
									if ch <= 0 {
										ch = vpH
									}
									w := max(ctrl.lastShellW, 1)
									ht := max(ctrl.lastShellH, 1)
									px := ctrl.dragStartX + ev.DX
									py := ctrl.dragStartY + ev.DY
									if ev.Phase == ui.PanEnd {
										throwDX := ev.VelX * lookahead
										throwDY := ev.VelY * lookahead
										maxThrow := max(min(cw, ch)*0.22, margin*2)
										if mag := float32(math.Hypot(float64(throwDX), float64(throwDY))); mag > maxThrow {
											scale := maxThrow / mag
											throwDX *= scale
											throwDY *= scale
										}
										projCX := px + w*0.5 + throwDX
										projCY := py + ht*0.5 + throwDY
										nextEdge := nearestDockEdge(cw, ch, projCX, projCY, allowMorph)
										nextOff := dockEdgeOffset(nextEdge, px+w*0.5, py+ht*0.5, cw, ch, w, ht, margin)
										nextState := DockState{Edge: nextEdge, Offset: nextOff}
										ctrl.relVelX = ev.VelX
										ctrl.relVelY = ev.VelY
										ctrl.hasThrow = ev.VelX != 0 || ev.VelY != 0
										prev := dockSt.Peek()
										dockSt.Set(nextState)
										if prev != nextState && o.OnDockChange != nil {
											o.OnDockChange(nextState)
										}
									}
									ctrl.dragging.Set(false)
								}
							},
						})
					} else if o.OnClick != nil {
						h = h.Input(ui.Input{Opaque: true, OnClick: o.OnClick})
					}

					parts := EdgeDockParts{
						Handle:   h,
						Edge:     liveEdge,
						Vertical: vertical,
						Dragging: isDragging,
						Hovering: isHovering,
						Content: func(body func()) ui.Handle {
							box := ui.Box(c).Size(ui.Hug, ui.Hug).
								OnLayout(func(bounds, _ geom.RectF) {
									bw := float32(math.Round(bounds.W*2) / 2)
									bh := float32(math.Round(bounds.H*2) / 2)
									if bw > 0 {
										ctrl.natW.Set(bw)
									}
									if bh > 0 {
										ctrl.natH.Set(bh)
									}
								})
							if measured {
								box = box.Float().Pos(contentFX, contentFY)
							}
							if body != nil {
								box = box.Body(body)
							}
							return box
						},
					}
					render(c, parts)
				})
		})
	})
}

func clampDock01(v float32) float32 {
	if !(v >= 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func nearestDockEdge(vpW, vpH, cx, cy float32, allowSide bool) DockEdge {
	// Signed distances to each boundary preserve ordering even when velocity
	// lookahead projects outside [0, vpW] x [0, vpH].
	dBottom := vpH - cy
	dTop := cy
	bestEdge := DockBottom
	bestDist := dBottom
	if dTop < bestDist {
		bestEdge = DockTop
		bestDist = dTop
	}
	if allowSide {
		dLeft := cx
		dRight := vpW - cx
		if dLeft < bestDist {
			bestEdge = DockLeft
			bestDist = dLeft
		}
		if dRight < bestDist {
			bestEdge = DockRight
		}
	}
	return bestEdge
}

func dockEdgeOffset(edge DockEdge, cx, cy, vpW, vpH, w, h, m float32) float32 {
	if edge.IsVertical() {
		span := vpH - 2*m - h
		if span <= 1 {
			return 0.5
		}
		return clampDock01((cy - h*0.5 - m) / span)
	}
	span := vpW - 2*m - w
	if span <= 1 {
		return 0.5
	}
	return clampDock01((cx - w*0.5 - m) / span)
}

func dockAnchorPos(edge DockEdge, offset, vpW, vpH, w, h, m float32) (x, y float32) {
	off := clampDock01(offset)
	availX := max(vpW-2*m-w, 0)
	availY := max(vpH-2*m-h, 0)
	switch edge {
	case DockTop:
		return m + availX*off, m
	case DockLeft:
		return m, m + availY*off
	case DockRight:
		return max(vpW-w-m, m), m + availY*off
	default: // DockBottom
		return m + availX*off, max(vpH-h-m, m)
	}
}
