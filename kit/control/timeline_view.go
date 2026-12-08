package control

import (
	"math"
	"strconv"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TimelineChart renders an interactive, horizontally zoomable and draggable
// stacked-bar timeline inside a single GPU-retained Canvas with optional ruler
// ticks/markers and overview minimap.
func TimelineChart(
	c *ui.Ctx,
	samples []BarSample,
	viewport *ui.State[TimelineViewport],
	render func(c *ui.Ctx, parts TimelineChartParts),
	opts ...TimelineChartOpts,
) {
	if render == nil {
		return
	}
	var o TimelineChartOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	ui.Boundary(c, func(c *ui.Ctx) {
		n := len(samples)
		minS, maxS := resolveTimelineSpanBounds(n, o.MinSpan, o.MaxSpan)

		mem := ui.Use(c, func() *timelineMem {
			return &timelineMem{
				hoveredIdx:      -1,
				selectedIdx:     o.SelectedIndex,
				lastOptSelected: o.SelectedIndex,
				localVP:         ui.NewState(TimelineViewport{}.FitAll(n, minS).Clamp(n, minS, maxS)),
				rev:             ui.NewState(uint64(0)),
			}
		})
		_ = mem.rev.Get(c)
		if c != nil && c.Runtime() != nil && c.Runtime().Text != nil {
			mem.textSys = c.Runtime().Text
		}

		vpState := viewport
		if vpState == nil {
			vpState = mem.localVP
		}
		mem.vpState = vpState

		if o.SelectedIndex != mem.lastOptSelected {
			mem.lastOptSelected = o.SelectedIndex
			mem.selectedIdx = o.SelectedIndex
		}
		if o.Selection != mem.lastOptSel {
			mem.lastOptSel = o.Selection
			mem.sel = o.Selection
		}
		mem.sel = mem.sel.Normalized(n)
		curSel := mem.sel

		if mem.hoveredIdx >= n {
			mem.hoveredIdx = -1
		}
		resolvedSelected := mem.selectedIdx
		if resolvedSelected < 0 || resolvedSelected >= n {
			resolvedSelected = -1
		}

		rawVP := vpState.Get(c)
		curVP := rawVP.Clamp(n, minS, maxS)
		maxVal := resolveChartMaxValue(samples, o.Thresholds, o.MaxValue)

		mem.samples = samples
		mem.opts = o
		mem.maxVal = maxVal

		label := o.Label
		if label == "" {
			label = "Timeline chart"
		}

		curHover := mem.hoveredIdx
		curSelected := resolvedSelected

		canvasRef := ui.UseRef(c)
		root := ui.Box(c)
		var canvas ui.Handle
		root.Body(func() {
			canvas = ui.Box(c).
				Ref(canvasRef).
				Fill().
				Focusable().
				Access(ui.Access{
					Role:   input.RoleGroup,
					Label:  label,
					TestID: o.TestID,
					States: input.AccessFocusable,
				}).
				OnLayout(func(bounds, _ geom.RectF) {
					mem.bounds = bounds
					mem.hasBounds = bounds.W > 0 && bounds.H > 0
				})

			canvas = canvas.
				Input(ui.Input{
					Opaque: true,
					OnPointerHover: func(entered bool, ev *ui.InputEvent) {
						if !entered || ev == nil || !mem.hasBounds {
							mem.setHovered(-1)
							mem.setCursor(input.CursorDefault)
							return
						}
						bands := computeTimelineBands(float32(mem.bounds.W), float32(mem.bounds.H), mem.opts.ShowRuler, mem.opts.ShowMinimap)
						vp := mem.peekViewport()
						mem.updateHoverAt(ev.LocalX, ev.LocalY, bands, vp)
						mem.updateCursorAt(ev.LocalX, ev.LocalY, bands, vp)
					},
					OnPointerDown: func(ev *ui.InputEvent) {
						if ev == nil || ev.Button != 0 || !mem.hasBounds {
							return
						}
						ev.SetCapture()
						ev.StopPropagation()
						ev.PreventDefault()
						canvasRef.Focus(ui.FocusOpts{Quiet: true, PreventScroll: true})

						bands := computeTimelineBands(float32(mem.bounds.W), float32(mem.bounds.H), mem.opts.ShowRuler, mem.opts.ShowMinimap)
						vp := mem.peekViewport()
						lx, ly := ev.LocalX, ev.LocalY
						mem.downX = lx
						mem.downY = ly
						mem.lastX = lx
						mem.downStart = vp.Start
						mem.downSpan = vp.Span
						mem.movedBeyondSlop = false
						mem.pendingMarkerIdx = -1
						mem.pendingSampleIdx = -1

						if bands.minimapH > 0 && ly >= bands.minimapY {
							mem.movedBeyondSlop = true
							winLeft, winRight := minimapWindowPx(bands.w, vp, len(mem.samples))
							dLeft := math.Abs(float64(lx - winLeft))
							dRight := math.Abs(float64(lx - winRight))
							if dLeft <= timelineMinimapEdgeHitSlop || dRight <= timelineMinimapEdgeHitSlop {
								if dLeft <= dRight {
									mem.dragMode = tlDragMinimapResizeLeft
								} else {
									mem.dragMode = tlDragMinimapResizeRight
								}
								mem.updateCursorAt(lx, ly, bands, vp)
								return
							}
							if lx >= winLeft && lx <= winRight {
								mem.dragMode = tlDragMinimapDrag
								mem.updateCursorAt(lx, ly, bands, vp)
								return
							}
							// Click outside viewport bracket: jump window center to cursor immediately.
							if bands.w > 0 {
								denom := max(float64(len(mem.samples)), vp.Span)
								cursorSample := (float64(lx) / float64(bands.w)) * denom
								targetStart := cursorSample - vp.Span*0.5
								tot := len(mem.samples)
								mMin, mMax := resolveTimelineSpanBounds(tot, mem.opts.MinSpan, mem.opts.MaxSpan)
								nextVP := vp.PanBy(targetStart-vp.Start, tot, mMin, mMax)
								mem.commitViewport(nextVP)
								mem.downStart = nextVP.Start
								mem.downSpan = nextVP.Span
							}
							mem.dragMode = tlDragMinimapDrag
							mem.updateCursorAt(lx, ly, bands, mem.peekViewport())
							return
						}

						if bands.rulerH > 0 && ly < bands.rulerH {
							if mIdx, sIdx, ok := hitTestTimelineMarker(lx, bands.w, vp, mem.opts.Markers); ok {
								mem.dragMode = tlDragMarkerPending
								mem.pendingMarkerIdx = mIdx
								mem.pendingSampleIdx = sIdx
								return
							}
							if mem.sel.Active && len(mem.samples) > 0 {
								slPx, srPx := selectionRangePx(bands.w, vp, mem.sel)
								dL := math.Abs(float64(lx - slPx))
								dR := math.Abs(float64(lx - srPx))
								if dL <= timelineMinimapEdgeHitSlop || dR <= timelineMinimapEdgeHitSlop {
									if dL <= dR {
										mem.dragMode = tlDragSelectLeft
										mem.selectAnchorIdx = mem.sel.End
									} else {
										mem.dragMode = tlDragSelectRight
										mem.selectAnchorIdx = mem.sel.Start
									}
									mem.movedBeyondSlop = true
									mem.updateCursorAt(lx, ly, bands, vp)
									return
								}
							}
							if len(mem.samples) > 0 {
								mem.selectAnchorIdx = timelineSampleClampedAt(lx, bands.w, vp, len(mem.samples))
								mem.dragMode = tlDragSelectPending
								return
							}
							mem.dragMode = tlDragNone
							return
						}

						if mem.sel.Active && len(mem.samples) > 0 {
							slPx, srPx := selectionRangePx(bands.w, vp, mem.sel)
							dL := math.Abs(float64(lx - slPx))
							dR := math.Abs(float64(lx - srPx))
							if dL <= timelineMinimapEdgeHitSlop || dR <= timelineMinimapEdgeHitSlop {
								if dL <= dR {
									mem.dragMode = tlDragSelectLeft
									mem.selectAnchorIdx = mem.sel.End
								} else {
									mem.dragMode = tlDragSelectRight
									mem.selectAnchorIdx = mem.sel.Start
								}
								mem.movedBeyondSlop = true
								mem.updateCursorAt(lx, ly, bands, vp)
								return
							}
						}

						if (mem.opts.DragTool == TimelineDragSelect || ev.Mods&input.ModShift != 0) && len(mem.samples) > 0 {
							mem.selectAnchorIdx = timelineSampleClampedAt(lx, bands.w, vp, len(mem.samples))
							mem.dragMode = tlDragSelectPending
							return
						}

						mem.dragMode = tlDragPanPending
					},
					OnPointerMove: func(ev *ui.InputEvent) {
						if ev == nil || !mem.hasBounds {
							return
						}
						bands := computeTimelineBands(float32(mem.bounds.W), float32(mem.bounds.H), mem.opts.ShowRuler, mem.opts.ShowMinimap)
						lx, ly := ev.LocalX, ev.LocalY
						tot := len(mem.samples)
						mMin, mMax := resolveTimelineSpanBounds(tot, mem.opts.MinSpan, mem.opts.MaxSpan)

						switch mem.dragMode {
						case tlDragPanPending:
							dx := lx - mem.downX
							if math.Abs(float64(dx)) > timelineDragSlop {
								mem.dragMode = tlDragPan
								mem.movedBeyondSlop = true
								vp := mem.peekViewport()
								if bands.w > 0 && vp.Span > 0 {
									stepX := lx - mem.lastX
									mem.lastX = lx
									delta := -float64(stepX) / (float64(bands.w) / vp.Span)
									mem.commitViewport(vp.PanBy(delta, tot, mMin, mMax))
								}
								ev.StopPropagation()
							}
						case tlDragPan:
							vp := mem.peekViewport()
							if bands.w > 0 && vp.Span > 0 {
								stepX := lx - mem.lastX
								mem.lastX = lx
								delta := -float64(stepX) / (float64(bands.w) / vp.Span)
								mem.commitViewport(vp.PanBy(delta, tot, mMin, mMax))
							}
							ev.StopPropagation()
						case tlDragSelectPending:
							if math.Abs(float64(lx-mem.downX)) > timelineDragSlop {
								mem.dragMode = tlDragSelect
								mem.movedBeyondSlop = true
								vp := mem.peekViewport()
								if curIdx := timelineSampleClampedAt(lx, bands.w, vp, tot); curIdx >= 0 && mem.selectAnchorIdx >= 0 {
									mem.setRangeSelection(TimelineSelection{
										Start:  mem.selectAnchorIdx,
										End:    curIdx,
										Active: true,
									})
								}
								ev.StopPropagation()
							}
						case tlDragSelect, tlDragSelectLeft, tlDragSelectRight:
							vp := mem.peekViewport()
							if curIdx := timelineSampleClampedAt(lx, bands.w, vp, tot); curIdx >= 0 && mem.selectAnchorIdx >= 0 {
								mem.setRangeSelection(TimelineSelection{
									Start:  mem.selectAnchorIdx,
									End:    curIdx,
									Active: true,
								})
							}
							ev.StopPropagation()
						case tlDragMarkerPending:
							if math.Hypot(float64(lx-mem.downX), float64(ly-mem.downY)) > timelineDragSlop {
								mem.movedBeyondSlop = true
								mem.dragMode = tlDragNone
							}
						case tlDragMinimapDrag:
							if bands.w > 0 {
								denom := max(float64(tot), mem.downSpan)
								deltaSamples := (float64(lx-mem.downX) / float64(bands.w)) * denom
								base := TimelineViewport{Start: mem.downStart, Span: mem.downSpan, FollowLive: false}
								mem.commitViewport(base.PanBy(deltaSamples, tot, mMin, mMax))
							}
							ev.StopPropagation()
						case tlDragMinimapResizeLeft:
							if bands.w > 0 {
								denom := max(float64(tot), mem.downSpan)
								rightEdge := mem.downStart + mem.downSpan
								cursorSample := clampFloat64((float64(lx)/float64(bands.w))*denom, 0, rightEdge-mMin)
								newSpan := clampFloat64(rightEdge-cursorSample, mMin, mMax)
								maxStart := max(float64(tot)-newSpan, 0)
								newStart := clampFloat64(rightEdge-newSpan, 0, maxStart)
								mem.commitViewport(TimelineViewport{Start: newStart, Span: newSpan, FollowLive: false})
							}
							ev.StopPropagation()
						case tlDragMinimapResizeRight:
							if bands.w > 0 {
								denom := max(float64(tot), mem.downSpan)
								leftEdge := mem.downStart
								maxRight := max(float64(tot), leftEdge+mMin)
								if maxRight > leftEdge+mMax {
									maxRight = leftEdge + mMax
								}
								cursorSample := clampFloat64((float64(lx)/float64(bands.w))*denom, leftEdge+mMin, maxRight)
								newSpan := clampFloat64(cursorSample-leftEdge, mMin, mMax)
								mem.commitViewport(TimelineViewport{Start: leftEdge, Span: newSpan, FollowLive: false})
							}
							ev.StopPropagation()
						}

						vp := mem.peekViewport()
						mem.updateHoverAt(lx, ly, bands, vp)
						mem.updateCursorAt(lx, ly, bands, vp)
					},
					OnPointerUp: func(ev *ui.InputEvent) {
						if ev == nil || ev.Button != 0 {
							return
						}
						if mem.dragMode == tlDragNone && !mem.movedBeyondSlop {
							ev.ReleaseCapture()
							return
						}
						mode := mem.dragMode
						moved := mem.movedBeyondSlop
						pMarker := mem.pendingMarkerIdx
						pSample := mem.pendingSampleIdx
						mem.dragMode = tlDragNone
						mem.pendingMarkerIdx = -1
						mem.pendingSampleIdx = -1
						ev.ReleaseCapture()
						ev.StopPropagation()

						if mem.hasBounds {
							bands := computeTimelineBands(float32(mem.bounds.W), float32(mem.bounds.H), mem.opts.ShowRuler, mem.opts.ShowMinimap)
							vp := mem.peekViewport()
							if !moved {
								if mode == tlDragMarkerPending {
									if mem.opts.OnMarkerClick != nil {
										mem.opts.OnMarkerClick(pMarker, pSample)
									}
									mem.setSelected(pSample)
								} else if mode == tlDragPanPending || mode == tlDragSelectPending {
									if bands.rulerH > 0 && ev.LocalY <= bands.rulerH+4 {
										if mIdx, sIdx, ok := hitTestTimelineMarker(ev.LocalX, bands.w, vp, mem.opts.Markers); ok {
											if mem.opts.OnMarkerClick != nil {
												mem.opts.OnMarkerClick(mIdx, sIdx)
											}
											mem.setSelected(sIdx)
											mem.updateCursorAt(ev.LocalX, ev.LocalY, bands, vp)
											return
										}
									}
									if ev.LocalY >= bands.chartY && ev.LocalY < bands.chartY+bands.chartH {
										if idx := timelineSampleAt(ev.LocalX, bands.w, vp, len(mem.samples)); idx >= 0 {
											mem.setSelected(idx)
										}
									}
								}
							}
							mem.updateCursorAt(ev.LocalX, ev.LocalY, bands, vp)
						}
					},
					OnPointerCancel: func(ev *ui.InputEvent) {
						mem.dragMode = tlDragNone
						mem.movedBeyondSlop = false
						mem.pendingMarkerIdx = -1
						mem.pendingSampleIdx = -1
						if ev != nil {
							ev.ReleaseCapture()
						}
						mem.setCursor(input.CursorDefault)
					},
					OnScroll: func(ev *ui.InputEvent) {
						if ev == nil || !mem.hasBounds || mem.bounds.W <= 0 {
							return
						}
						if ev.DX == 0 && ev.DY == 0 {
							return
						}
						tot := len(mem.samples)
						mMin, mMax := resolveTimelineSpanBounds(tot, mem.opts.MinSpan, mem.opts.MaxSpan)
						vp := mem.peekViewport()
						w := float64(mem.bounds.W)
						anchorFrac := clampFloat64(float64(ev.LocalX)/w, 0, 1)

						if ev.DX != 0 {
							deltaSamples := (float64(ev.DX) / w) * vp.Span
							vp = vp.PanBy(deltaSamples, tot, mMin, mMax)
						}
						if ev.DY != 0 {
							dy := float64(ev.DY)
							if !ev.Precise && math.Abs(dy) < 4 {
								dy *= 24
							}
							factor := clampFloat64(math.Pow(1.0025, -dy), 0.5, 2.0)
							vp = vp.ZoomAt(factor, anchorFrac, tot, mMin, mMax)
						}
						mem.commitViewport(vp)
						ev.StopPropagation()
						ev.PreventDefault()
					},
				}).
				OnKeyDown(func(ev *ui.InputEvent) {
					if ev == nil {
						return
					}
					tot := len(mem.samples)
					mMin, mMax := resolveTimelineSpanBounds(tot, mem.opts.MinSpan, mem.opts.MaxSpan)
					vp := mem.peekViewport()

					ensureVisible := func(idx int, cur TimelineViewport) TimelineViewport {
						if idx < 0 || idx >= tot {
							return cur
						}
						if float64(idx) < cur.Start {
							return cur.PanBy(float64(idx)-cur.Start, tot, mMin, mMax)
						}
						if float64(idx+1) > cur.Start+cur.Span {
							return cur.PanBy(float64(idx+1)-(cur.Start+cur.Span), tot, mMin, mMax)
						}
						return cur
					}

					switch ev.Key {
					case input.KeyLeft:
						if tot == 0 {
							return
						}
						next := mem.selectedIdx
						if next <= 0 {
							next = 0
						} else {
							next--
						}
						mem.setSelected(next)
						mem.commitViewport(ensureVisible(next, vp))
						ev.StopPropagation()
					case input.KeyRight:
						if tot == 0 {
							return
						}
						next := mem.selectedIdx
						if next < 0 {
							next = 0
						} else if next+1 < tot {
							next++
						}
						mem.setSelected(next)
						mem.commitViewport(ensureVisible(next, vp))
						ev.StopPropagation()
					case input.KeyEscape:
						if mem.sel.Active {
							mem.setRangeSelection(TimelineSelection{})
							ev.StopPropagation()
						}
					case input.KeyEqual:
						mem.commitViewport(vp.ZoomAt(0.75, 0.5, tot, mMin, mMax))
						ev.StopPropagation()
					case input.KeyMinus:
						mem.commitViewport(vp.ZoomAt(1.33, 0.5, tot, mMin, mMax))
						ev.StopPropagation()
					case input.Key0:
						mem.commitViewport(vp.FitAll(tot, mMin))
						ev.StopPropagation()
					default:
						switch ev.Text {
						case "+":
							mem.commitViewport(vp.ZoomAt(0.75, 0.5, tot, mMin, mMax))
							ev.StopPropagation()
						case "-":
							mem.commitViewport(vp.ZoomAt(1.33, 0.5, tot, mMin, mMax))
							ev.StopPropagation()
						case "0":
							mem.commitViewport(vp.FitAll(tot, mMin))
							ev.StopPropagation()
						}
					}
				}).

			if mem.cursor != 0 {
				canvas = canvas.Cursor(mem.cursor)
			} else if n > 0 {
				canvas = canvas.Cursor(input.CursorCrosshair)
			}
		})

		render(c, TimelineChartParts{
			Root:          root,
			Canvas:        canvas,
			Viewport:      curVP,
			Selection:     curSel,
			HoveredIndex:  curHover,
			SelectedIndex: curSelected,
			MaxValue:      maxVal,
		})
	})
}

