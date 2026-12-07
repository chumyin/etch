package pane

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// ScrollbarOrientation identifies the axis of a ScrollArea scrollbar.
type ScrollbarOrientation uint8

const (
	ScrollVertical ScrollbarOrientation = iota
	ScrollHorizontal
)

// ScrollbarParts exposes the headless track and thumb handles alongside live
// geometry and interaction state to custom ScrollArea scrollbar renderers.
type ScrollbarParts struct {
	Orientation ScrollbarOrientation
	Track       ui.Handle
	Thumb       ui.Handle
	Progress    ui.Float
	ThumbSize   float32
	ThumbOffset float32
	MaxOffset   float32
	Visible     bool
	Dragging    bool
	Hovered     bool
}

// ScrollAreaOpts configures a headless ScrollArea viewport and optional custom scrollbars.
type ScrollAreaOpts struct {
	Axes          ui.ScrollAxes
	Dir           ui.Dir
	MinThumbSize  float32
	ScrollbarSize float32
	Label         string
	Description   string
	TestID        string
	RenderVBar    func(c *ui.Ctx, bar ScrollbarParts)
	RenderHBar    func(c *ui.Ctx, bar ScrollbarParts)
}

type scrollAreaState struct {
	fallbackScroll *ui.ScrollState
	layoutTick     *ui.State[int]
	hOffset        *ui.State[float32]

	vDragState *ui.State[bool]
	hDragState *ui.State[bool]
	vHover     *ui.State[bool]
	hHover     *ui.State[bool]
	vTrackLen  *ui.State[float32]
	hTrackLen  *ui.State[float32]

	vpW, vpH float32
	cw, ch   float32
	lastX    float32

	vTrackLenVal       float32
	vTrackForVPH       float32
	vTrackForBottomGap float32

	hTrackLenVal      float32
	hTrackForVPW      float32
	hTrackForRightGap float32

	vDragging        bool
	vDragStartPos    float32
	vDragStartScroll float32
	vTrackHovered    bool
	vThumbHovered    bool

	hDragging        bool
	hDragStartPos    float32
	hDragStartScroll float32
	hTrackHovered    bool
	hThumbHovered    bool
}

// ScrollArea builds a clipped GPU-scrollable viewport overlaid with headless
// vertical and/or horizontal scrollbar tracks and draggable thumbs.
func ScrollArea(
	c *ui.Ctx,
	scroll *ui.ScrollState,
	renderContent func(c *ui.Ctx),
	opts ...ScrollAreaOpts,
) ui.Handle {
	root := ui.ZStack(c)
	if c == nil {
		return root
	}

	var o ScrollAreaOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	isRTL := c.Env().RightToLeft
	if o.Dir != ui.DirAuto {
		root = root.Dir(o.Dir)
		isRTL = o.Dir == ui.DirRTL
	}
	axes := o.Axes
	if axes == ui.ScrollNone {
		axes = ui.ScrollVertical
	}
	minThumbSize := o.MinThumbSize
	if minThumbSize <= 0 {
		minThumbSize = 24
	}
	barSize := o.ScrollbarSize
	if barSize <= 0 {
		barSize = 8
	}

	root.Body(func() {
		st := ui.Use(c, func() *scrollAreaState {
			return &scrollAreaState{
				fallbackScroll: ui.NewScrollState(),
				layoutTick:     ui.NewState(0),
				hOffset:        ui.NewState[float32](0),
				vDragState:     ui.NewState(false),
				hDragState:     ui.NewState(false),
				vHover:         ui.NewState(false),
				hHover:         ui.NewState(false),
				vTrackLen:      ui.NewState[float32](0),
				hTrackLen:      ui.NewState[float32](0),
			}
		})

		sc := scroll
		if sc == nil {
			sc = st.fallbackScroll
		}

		viewport := ui.Box(c).
			Fill().
			Clip(ui.ClipRect).
			Scroll(ui.ScrollOpts{
				State: sc, Axes: axes,
				OnOffset: func(x, _ float32) {
					if o.RenderHBar != nil && axes&ui.ScrollHorizontal != 0 && x != st.lastX {
						st.lastX = x
						st.hOffset.Set(x)
					}
				},
			}).
			Access(ui.Access{
				Role:        input.RoleScroll,
				Label:       o.Label,
				Description: o.Description,
				TestID:      o.TestID,
			}).
			OnLayout(func(bounds, _ geom.RectF) {
				vw, vh := float32(bounds.W), float32(bounds.H)
				cw, ch := sc.ContentSize()
				if vw != st.vpW || vh != st.vpH || cw != st.cw || ch != st.ch {
					st.vpW, st.vpH = vw, vh
					st.cw, st.ch = cw, ch
					st.layoutTick.Set(st.layoutTick.Peek() + 1)
				}
			})

		viewport.Body(func() {
			if renderContent == nil {
				return
			}
			cwBox := ui.Box(c)
			if axes&ui.ScrollHorizontal == 0 {
				cwBox = cwBox.W(ui.Fill)
			}
			if axes&ui.ScrollVertical == 0 {
				cwBox = cwBox.H(ui.Fill)
			}
			cwBox.OnLayout(func(bounds, _ geom.RectF) {
				cw, ch := float32(bounds.W), float32(bounds.H)
				vw, vh := sc.ViewportSize()
				if vw <= 0 {
					vw = st.vpW
				}
				if vh <= 0 {
					vh = st.vpH
				}
				if cw != st.cw || ch != st.ch || vw != st.vpW || vh != st.vpH {
					st.cw, st.ch = cw, ch
					st.vpW, st.vpH = vw, vh
					st.layoutTick.Set(st.layoutTick.Peek() + 1)
				}
			}).Body(func() {
				renderContent(c)
			})
		})

		if o.RenderVBar == nil && o.RenderHBar == nil {
			return
		}

		ui.ScopeWhen(c, true, func(c *ui.Ctx) {
			_ = st.layoutTick.Get(c)
			if o.RenderHBar != nil && axes&ui.ScrollHorizontal != 0 {
				_ = st.hOffset.Get(c)
			}
			vDragging := st.vDragState.Get(c)
			hDragging := st.hDragState.Get(c)
			vHovered := st.vHover.Get(c)
			hHovered := st.hHover.Get(c)
			measuredVTrack := st.vTrackLen.Get(c)
			measuredHTrack := st.hTrackLen.Get(c)

			vpW, vpH := sc.ViewportSize()
			if vpW <= 0 {
				vpW = st.vpW
			}
			if vpH <= 0 {
				vpH = st.vpH
			}
			cw, ch := sc.ContentSize()
			if cw <= 0 {
				cw = st.cw
			}
			if ch <= 0 {
				ch = st.ch
			}

			maxX := max(cw-vpW, 0)
			maxY := max(ch-vpH, 0)
			vVisible := o.RenderVBar != nil && axes&ui.ScrollVertical != 0 && vpH > 0 && ch > vpH+0.01
			hVisible := o.RenderHBar != nil && axes&ui.ScrollHorizontal != 0 && vpW > 0 && cw > vpW+0.01

			if !vVisible && st.vDragging {
				st.vDragging = false
				vDragging = false
				st.vDragState.Set(false)
			}
			if !hVisible && st.hDragging {
				st.hDragging = false
				hDragging = false
				st.hDragState.Set(false)
			}

			bottomGap := float32(0)
			if hVisible {
				bottomGap = barSize
			}
			rightGap := float32(0)
			if vVisible {
				rightGap = barSize
			}

			curX, curY := sc.Offset()

			ui.Box(c).Fill().PassThrough().Clip(ui.ClipRect).Body(func() {
				if o.RenderVBar != nil {
					vTrackLen := max(vpH-bottomGap, 0)
					if measuredVTrack > 0 && st.vTrackForVPH == vpH && st.vTrackForBottomGap == bottomGap {
						vTrackLen = measuredVTrack
					}

					var vThumbSize, vTravel, vThumbOffset float32
					if vVisible && vTrackLen > 0 && ch > 0 {
						minT := min(minThumbSize, vTrackLen)
						vThumbSize = clampRange(vTrackLen*(vpH/ch), minT, vTrackLen)
						vTravel = max(vTrackLen-vThumbSize, 0)
						if maxY > 0 {
							vThumbOffset = clamp01(curY/maxY) * vTravel
						}
					}

					progY := sc.ProgressY(c)

					vTrack := ui.Box(c).
						Float().
						InsetTop(0).
						InsetBottom(bottomGap).
						W(ui.Px(barSize)).
						PreserveFocus().
						Cursor(input.CursorDefault)
					if isRTL {
						vTrack = vTrack.InsetLeft(0)
					} else {
						vTrack = vTrack.InsetRight(0)
					}
					if !vVisible {
						vTrack = vTrack.Collapsed()
					} else {
						vTrack = vTrack.
							OnLayout(func(bounds, _ geom.RectF) {
								tl := float32(bounds.H)
								if tl != st.vTrackLenVal || st.vTrackForVPH != vpH || st.vTrackForBottomGap != bottomGap {
									st.vTrackLenVal = tl
									st.vTrackForVPH = vpH
									st.vTrackForBottomGap = bottomGap
									st.vTrackLen.Set(tl)
								}
							}).
							Input(ui.Input{
								Opaque:        true,
								PreserveFocus: true,
								OnPointerHover: func(entered bool, _ *ui.InputEvent) {
									st.vTrackHovered = entered
									st.vHover.Set(st.vTrackHovered || st.vThumbHovered)
								},
								OnPointerDown: func(ev *ui.InputEvent) {
									if ev.Button != 0 || !vVisible || vTravel <= 0 || maxY <= 0 {
										return
									}
									targetTop := clampRange(ev.LocalY-vThumbSize*0.5, 0, vTravel)
									targetY := (targetTop / vTravel) * maxY
									cx, _ := sc.Offset()
									sc.ScrollTo(cx, targetY)
									ev.StopPropagation()
								},
							})
					}

					var vThumb ui.Handle
					vTrack.Body(func() {
						vThumb = ui.Box(c).
							Size(ui.Fill, ui.Px(vThumbSize)).
							Pos(0, 0).
							BindTranslateY(progY.Mul(c, vTravel)).
							PreserveFocus().
							Cursor(input.CursorDefault).
							Input(ui.Input{
								Opaque:        true,
								PreserveFocus: true,
								OnPointerHover: func(entered bool, _ *ui.InputEvent) {
									st.vThumbHovered = entered
									st.vHover.Set(st.vTrackHovered || st.vThumbHovered)
								},
								OnPointerDown: func(ev *ui.InputEvent) {
									if ev.Button != 0 || !vVisible {
										return
									}
									ev.SetCapture()
									st.vDragging = true
									st.vDragState.Set(true)
									st.vDragStartPos = ev.WindowY
									_, sy := sc.Offset()
									st.vDragStartScroll = sy
									ev.StopPropagation()
								},
								OnPointerMove: func(ev *ui.InputEvent) {
									if !st.vDragging || vTravel <= 0 || maxY <= 0 {
										return
									}
									deltaPx := ev.WindowY - st.vDragStartPos
									targetY := clampRange(st.vDragStartScroll+deltaPx*(maxY/vTravel), 0, maxY)
									cx, _ := sc.Offset()
									sc.ScrollTo(cx, targetY)
									ev.StopPropagation()
								},
								OnPointerUp: func(ev *ui.InputEvent) {
									if !st.vDragging {
										return
									}
									st.vDragging = false
									st.vDragState.Set(false)
									ev.ReleaseCapture()
									ev.StopPropagation()
								},
								OnPointerCancel: func(ev *ui.InputEvent) {
									if !st.vDragging {
										return
									}
									st.vDragging = false
									st.vDragState.Set(false)
									ev.ReleaseCapture()
									ev.StopPropagation()
								},
							})
					})

					o.RenderVBar(c, ScrollbarParts{
						Orientation: ScrollVertical,
						Track:       vTrack,
						Thumb:       vThumb,
						Progress:    progY,
						ThumbSize:   vThumbSize,
						ThumbOffset: vThumbOffset,
						MaxOffset:   maxY,
						Visible:     vVisible,
						Dragging:    vDragging,
						Hovered:     vHovered,
					})
				}

				if o.RenderHBar != nil {
					hTrackLen := max(vpW-rightGap, 0)
					if measuredHTrack > 0 && st.hTrackForVPW == vpW && st.hTrackForRightGap == rightGap {
						hTrackLen = measuredHTrack
					}

					var hThumbSize, hTravel, hThumbOffset, progXVal float32
					if hVisible && hTrackLen > 0 && cw > 0 {
						minT := min(minThumbSize, hTrackLen)
						hThumbSize = clampRange(hTrackLen*(vpW/cw), minT, hTrackLen)
						hTravel = max(hTrackLen-hThumbSize, 0)
						if maxX > 0 {
							progXVal = clamp01(curX / maxX)
							hThumbOffset = progXVal * hTravel
						}
					}

					hTrack := ui.Box(c).
						Float().
						InsetBottom(0).
						H(ui.Px(barSize)).
						PreserveFocus().
						Cursor(input.CursorDefault)
					if isRTL {
						hTrack = hTrack.InsetLeft(rightGap).InsetRight(0)
					} else {
						hTrack = hTrack.InsetLeft(0).InsetRight(rightGap)
					}
					if !hVisible {
						hTrack = hTrack.Collapsed()
					} else {
						hTrack = hTrack.
							OnLayout(func(bounds, _ geom.RectF) {
								tl := float32(bounds.W)
								if tl != st.hTrackLenVal || st.hTrackForVPW != vpW || st.hTrackForRightGap != rightGap {
									st.hTrackLenVal = tl
									st.hTrackForVPW = vpW
									st.hTrackForRightGap = rightGap
									st.hTrackLen.Set(tl)
								}
							}).
							Input(ui.Input{
								Opaque:        true,
								PreserveFocus: true,
								OnPointerHover: func(entered bool, _ *ui.InputEvent) {
									st.hTrackHovered = entered
									st.hHover.Set(st.hTrackHovered || st.hThumbHovered)
								},
								OnPointerDown: func(ev *ui.InputEvent) {
									if ev.Button != 0 || !hVisible || hTravel <= 0 || maxX <= 0 {
										return
									}
									targetLeft := clampRange(ev.LocalX-hThumbSize*0.5, 0, hTravel)
									targetX := (targetLeft / hTravel) * maxX
									_, cy := sc.Offset()
									sc.ScrollTo(targetX, cy)
									ev.StopPropagation()
								},
							})
					}

					var hThumb ui.Handle
					hTrack.Body(func() {
						hThumb = ui.Box(c).
							Size(ui.Px(hThumbSize), ui.Fill).
							Pos(0, 0).
							TranslateX(hThumbOffset).
							PreserveFocus().
							Cursor(input.CursorDefault).
							Input(ui.Input{
								Opaque:        true,
								PreserveFocus: true,
								OnPointerHover: func(entered bool, _ *ui.InputEvent) {
									st.hThumbHovered = entered
									st.hHover.Set(st.hTrackHovered || st.hThumbHovered)
								},
								OnPointerDown: func(ev *ui.InputEvent) {
									if ev.Button != 0 || !hVisible {
										return
									}
									ev.SetCapture()
									st.hDragging = true
									st.hDragState.Set(true)
									st.hDragStartPos = ev.WindowX
									sx, _ := sc.Offset()
									st.hDragStartScroll = sx
									ev.StopPropagation()
								},
								OnPointerMove: func(ev *ui.InputEvent) {
									if !st.hDragging || hTravel <= 0 || maxX <= 0 {
										return
									}
									deltaPx := ev.WindowX - st.hDragStartPos
									targetX := clampRange(st.hDragStartScroll+deltaPx*(maxX/hTravel), 0, maxX)
									_, cy := sc.Offset()
									sc.ScrollTo(targetX, cy)
									ev.StopPropagation()
								},
								OnPointerUp: func(ev *ui.InputEvent) {
									if !st.hDragging {
										return
									}
									st.hDragging = false
									st.hDragState.Set(false)
									ev.ReleaseCapture()
									ev.StopPropagation()
								},
								OnPointerCancel: func(ev *ui.InputEvent) {
									if !st.hDragging {
										return
									}
									st.hDragging = false
									st.hDragState.Set(false)
									ev.ReleaseCapture()
									ev.StopPropagation()
								},
							})
					})

					o.RenderHBar(c, ScrollbarParts{
						Orientation: ScrollHorizontal,
						Track:       hTrack,
						Thumb:       hThumb,
						Progress:    ui.Float{}.Add(c, progXVal),
						ThumbSize:   hThumbSize,
						ThumbOffset: hThumbOffset,
						MaxOffset:   maxX,
						Visible:     hVisible,
						Dragging:    hDragging,
						Hovered:     hHovered,
					})
				}
			})
		})
	})

	return root
}
