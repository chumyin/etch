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

type scrollAxisState struct {
	dragState    *ui.State[bool]
	hover        *ui.State[bool]
	trackLen     *ui.State[float32]
	trackLenVal  float32
	trackForVP   float32
	trackForGap  float32
	dragging     bool
	dragStartPos float32
	dragStartOff float32
	trackHovered bool
	thumbHovered bool
}

func newScrollAxisState() scrollAxisState {
	return scrollAxisState{
		dragState: ui.NewState(false),
		hover:     ui.NewState(false),
		trackLen:  ui.NewState[float32](0),
	}
}

type scrollAreaState struct {
	fallbackScroll *ui.ScrollState
	layoutTick     *ui.State[int]
	vpW, vpH       float32
	cw, ch         float32
	vAxis, hAxis   scrollAxisState
}

// ScrollArea builds a clipped GPU-scrollable viewport overlaid with headless
// vertical and/or horizontal scrollbar tracks and draggable thumbs driven
// directly by ui.ScrollState / rt.ChannelBank progress expressions.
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
				vAxis:          newScrollAxisState(),
				hAxis:          newScrollAxisState(),
			}
		})

		sc := scroll
		if sc == nil {
			sc = st.fallbackScroll
		}

		syncBounds := func(vw, vh, cw, ch float32) {
			if vw != st.vpW || vh != st.vpH || cw != st.cw || ch != st.ch {
				st.vpW, st.vpH = vw, vh
				st.cw, st.ch = cw, ch
				st.layoutTick.Set(st.layoutTick.Peek() + 1)
			}
		}

		viewport := ui.Box(c).
			Fill().
			Clip(ui.ClipRect).
			Scroll(ui.ScrollOpts{State: sc, Axes: axes}).
			Access(ui.Access{
				Role:        input.RoleScroll,
				Label:       o.Label,
				Description: o.Description,
				TestID:      o.TestID,
			}).
			OnLayout(func(bounds, _ geom.RectF) {
				cw, ch := sc.ContentSize()
				if cw <= 0 {
					cw = st.cw
				}
				if ch <= 0 {
					ch = st.ch
				}
				syncBounds(float32(bounds.W), float32(bounds.H), cw, ch)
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
				vw, vh := sc.ViewportSize()
				if vw <= 0 {
					vw = st.vpW
				}
				if vh <= 0 {
					vh = st.vpH
				}
				syncBounds(vw, vh, float32(bounds.W), float32(bounds.H))
			}).Body(func() {
				renderContent(c)
			})
		})

		if o.RenderVBar == nil && o.RenderHBar == nil {
			return
		}

		ui.Boundary(c, func(c *ui.Ctx) {
			_ = st.layoutTick.Get(c)
			vDragging := st.vAxis.dragState.Get(c)
			hDragging := st.hAxis.dragState.Get(c)
			vHovered := st.vAxis.hover.Get(c)
			hHovered := st.hAxis.hover.Get(c)
			measuredVTrack := st.vAxis.trackLen.Get(c)
			measuredHTrack := st.hAxis.trackLen.Get(c)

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

			if !vVisible && st.vAxis.dragging {
				st.vAxis.dragging = false
				vDragging = false
				st.vAxis.dragState.Set(false)
			}
			if !hVisible && st.hAxis.dragging {
				st.hAxis.dragging = false
				hDragging = false
				st.hAxis.dragState.Set(false)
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
					buildScrollbar(c, scrollbarConfig{
						orient:        ScrollVertical,
						sc:            sc,
						ax:            &st.vAxis,
						isRTL:         isRTL,
						vpExtent:      vpH,
						contentExtent: ch,
						curOffset:     curY,
						maxOffset:     maxY,
						otherGap:      bottomGap,
						barSize:       barSize,
						minThumbSize:  minThumbSize,
						measuredTrack: measuredVTrack,
						visible:       vVisible,
						dragging:      vDragging,
						hovered:       vHovered,
						render:        o.RenderVBar,
					})
				}
				if o.RenderHBar != nil {
					buildScrollbar(c, scrollbarConfig{
						orient:        ScrollHorizontal,
						sc:            sc,
						ax:            &st.hAxis,
						isRTL:         isRTL,
						vpExtent:      vpW,
						contentExtent: cw,
						curOffset:     curX,
						maxOffset:     maxX,
						otherGap:      rightGap,
						barSize:       barSize,
						minThumbSize:  minThumbSize,
						measuredTrack: measuredHTrack,
						visible:       hVisible,
						dragging:      hDragging,
						hovered:       hHovered,
						render:        o.RenderHBar,
					})
				}
			})
		})
	})

	return root
}

type scrollbarConfig struct {
	orient        ScrollbarOrientation
	sc            *ui.ScrollState
	ax            *scrollAxisState
	isRTL         bool
	vpExtent      float32
	contentExtent float32
	curOffset     float32
	maxOffset     float32
	otherGap      float32
	barSize       float32
	minThumbSize  float32
	measuredTrack float32
	visible       bool
	dragging      bool
	hovered       bool
	render        func(c *ui.Ctx, bar ScrollbarParts)
}

func buildScrollbar(c *ui.Ctx, cfg scrollbarConfig) {
	isVert := cfg.orient == ScrollVertical
	trackLen := max(cfg.vpExtent-cfg.otherGap, 0)
	if cfg.measuredTrack > 0 && cfg.ax.trackForVP == cfg.vpExtent && cfg.ax.trackForGap == cfg.otherGap {
		trackLen = cfg.measuredTrack
	}

	var thumbSize, travel, thumbOffset float32
	if cfg.visible && trackLen > 0 && cfg.contentExtent > 0 {
		minT := min(cfg.minThumbSize, trackLen)
		thumbSize = clampRange(trackLen*(cfg.vpExtent/cfg.contentExtent), minT, trackLen)
		travel = max(trackLen-thumbSize, 0)
		if cfg.maxOffset > 0 {
			thumbOffset = clamp01(cfg.curOffset/cfg.maxOffset) * travel
		}
	}

	var prog ui.Float
	if isVert {
		prog = cfg.sc.ProgressY(c)
	} else {
		prog = cfg.sc.ProgressX(c)
	}

	track := ui.Box(c).
		Float().
		PreserveFocus().
		Cursor(input.CursorDefault)
	if isVert {
		track = track.
			InsetTop(0).
			InsetBottom(cfg.otherGap).
			W(ui.Px(cfg.barSize))
		if cfg.isRTL {
			track = track.InsetLeft(0)
		} else {
			track = track.InsetRight(0)
		}
	} else {
		track = track.
			InsetBottom(0).
			H(ui.Px(cfg.barSize))
		if cfg.isRTL {
			track = track.InsetLeft(cfg.otherGap).InsetRight(0)
		} else {
			track = track.InsetLeft(0).InsetRight(cfg.otherGap)
		}
	}

	scrollToAxis := func(target float32) {
		cx, cy := cfg.sc.Offset()
		if isVert {
			cfg.sc.ScrollTo(cx, target)
		} else {
			cfg.sc.ScrollTo(target, cy)
		}
	}

	pointerPos := func(ev *ui.InputEvent) float32 {
		if isVert {
			return ev.WindowY
		}
		return ev.WindowX
	}

	localPos := func(ev *ui.InputEvent) float32 {
		if isVert {
			return ev.LocalY
		}
		return ev.LocalX
	}

	if !cfg.visible {
		track = track.Collapsed()
	} else {
		track = track.
			OnLayout(func(bounds, _ geom.RectF) {
				tl := float32(bounds.W)
				if isVert {
					tl = float32(bounds.H)
				}
				if tl != cfg.ax.trackLenVal || cfg.ax.trackForVP != cfg.vpExtent || cfg.ax.trackForGap != cfg.otherGap {
					cfg.ax.trackLenVal = tl
					cfg.ax.trackForVP = cfg.vpExtent
					cfg.ax.trackForGap = cfg.otherGap
					cfg.ax.trackLen.Set(tl)
				}
			}).
			Input(ui.Input{
				Opaque:        true,
				PreserveFocus: true,
				OnPointerHover: func(entered bool, _ *ui.InputEvent) {
					cfg.ax.trackHovered = entered
					cfg.ax.hover.Set(cfg.ax.trackHovered || cfg.ax.thumbHovered)
				},
				OnPointerDown: func(ev *ui.InputEvent) {
					if ev.Button != 0 || !cfg.visible || travel <= 0 || cfg.maxOffset <= 0 {
						return
					}
					targetPos := clampRange(localPos(ev)-thumbSize*0.5, 0, travel)
					scrollToAxis((targetPos / travel) * cfg.maxOffset)
					ev.StopPropagation()
				},
			})
	}

	var thumb ui.Handle
	track.Body(func() {
		// The custom renderer runs inside Track's body (on every exit path, including the
		// collapsed-thumb one) so Track.Body(...) from the renderer composes with the thumb
		// instead of replacing it, and extra children append after it.
		defer func() {
			cfg.render(c, ScrollbarParts{
				Orientation: cfg.orient,
				Track:       track,
				Thumb:       thumb,
				Progress:    prog,
				ThumbSize:   thumbSize,
				ThumbOffset: thumbOffset,
				MaxOffset:   cfg.maxOffset,
				Visible:     cfg.visible,
				Dragging:    cfg.dragging,
				Hovered:     cfg.hovered,
			})
		}()
		thumb = ui.Box(c).
			Pos(0, 0).
			PreserveFocus().
			Cursor(input.CursorDefault)
		if !cfg.visible {
			thumb = thumb.Collapsed()
			return
		}
		if isVert {
			thumb = thumb.
				Size(ui.Fill, ui.Px(thumbSize)).
				BindTranslateY(prog.Mul(c, travel))
		} else {
			thumb = thumb.
				Size(ui.Px(thumbSize), ui.Fill).
				BindTranslateX(prog.Mul(c, travel))
		}

		endDrag := func(ev *ui.InputEvent) {
			if !cfg.ax.dragging {
				return
			}
			cfg.ax.dragging = false
			cfg.ax.dragState.Set(false)
			ev.ReleaseCapture()
			ev.StopPropagation()
		}

		thumb = thumb.Input(ui.Input{
			Opaque:        true,
			PreserveFocus: true,
			OnPointerHover: func(entered bool, _ *ui.InputEvent) {
				cfg.ax.thumbHovered = entered
				cfg.ax.hover.Set(cfg.ax.trackHovered || cfg.ax.thumbHovered)
			},
			OnPointerDown: func(ev *ui.InputEvent) {
				if ev.Button != 0 || !cfg.visible {
					return
				}
				ev.SetCapture()
				cfg.ax.dragging = true
				cfg.ax.dragState.Set(true)
				cfg.ax.dragStartPos = pointerPos(ev)
				sx, sy := cfg.sc.Offset()
				if isVert {
					cfg.ax.dragStartOff = sy
				} else {
					cfg.ax.dragStartOff = sx
				}
				ev.StopPropagation()
			},
			OnPointerMove: func(ev *ui.InputEvent) {
				if !cfg.ax.dragging || travel <= 0 || cfg.maxOffset <= 0 {
					return
				}
				deltaPx := pointerPos(ev) - cfg.ax.dragStartPos
				target := clampRange(cfg.ax.dragStartOff+deltaPx*(cfg.maxOffset/travel), 0, cfg.maxOffset)
				scrollToAxis(target)
				ev.StopPropagation()
			},
			OnPointerUp:     endDrag,
			OnPointerCancel: endDrag,
		})
	})
}
