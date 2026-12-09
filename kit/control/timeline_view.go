package control

import (
	"math"
	"strconv"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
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
		if ts := c.TextSystem(); ts != nil {
			mem.textSys = ts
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
				Draw(func(cv *ui.Canvas, bounds geom.RectF) {
					drawTimelineChart(cv.Encoder(), bounds, mem, samples, curVP, curSel, maxVal, curHover, curSelected, o)
				})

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

func emitTimelineText(e *rt.Encoder, lay *text.Layout, originX, originY float32, color [4]float32) {
	if e == nil || lay == nil {
		return
	}
	snap := e.Snapshot()
	if snap == nil {
		return
	}
	var glyphInputs [64]scene.GlyphPosInput
	buf := glyphInputs[:0]
	for li := range lay.Lines {
		line := &lay.Lines[li]
		for gi := range line.Glyphs {
			g := line.Glyphs[gi]
			if g.Object {
				continue
			}
			gw, gh := max(g.Advance, 1), max(g.Size, 1)
			var mIdx uint16
			found := false
			for mi := range snap.Scene.GlyphMetrics {
				gm := snap.Scene.GlyphMetrics[mi]
				if gm.W == gw && gm.H == gh {
					mIdx = uint16(mi)
					found = true
					break
				}
			}
			if !found {
				mIdx = uint16(len(snap.Scene.GlyphMetrics))
				snap.Scene.GlyphMetrics = append(snap.Scene.GlyphMetrics, scene.GlyphMetric{W: gw, H: gh})
			}
			buf = append(buf, scene.GlyphPosInput{
				X:         g.X,
				Y:         line.GlyphY(g),
				MetricIdx: mIdx,
				Flags:     uint16(scene.FlagSnapText),
				LineIdx:   uint32(li),
			})
		}
	}
	if len(buf) > 0 {
		e.EmitGlyphRun(buf, originX, originY, color, 0, scene.BucketUnified)
	}
}

func emitTimelineDiamond(e *rt.Encoder, cx, cy, r float32, col [4]float32) {
	if e == nil || r <= 0 || col[3] <= 0 {
		return
	}
	snap := e.Snapshot()
	if snap == nil {
		return
	}
	ct := scene.NewCurveTable()
	shapeID, bbox, ok := ct.Intern(0, true, func(cb *scene.CurveBuilder) {
		cb.MoveTo(cx, cy-r)
		cb.LineTo(cx+r, cy)
		cb.LineTo(cx, cy+r)
		cb.LineTo(cx-r, cy)
		cb.Close()
	})
	if !ok || int(shapeID) >= len(ct.Shapes()) {
		return
	}
	sc := &snap.Scene
	if len(sc.CurveShapes) == 0 {
		sc.CurveShapes = append(sc.CurveShapes, scene.CurveShapeGPU{})
	}
	segOff := uint32(len(sc.CurveSegs))
	bandOff := uint32(len(sc.CurveBands))
	idxOff := uint32(len(sc.CurveIndices))
	outIdx := uint32(len(sc.CurveShapes))

	sc.CurveSegs = append(sc.CurveSegs, ct.Segs()...)
	for _, ix := range ct.Indices() {
		sc.CurveIndices = append(sc.CurveIndices, ix+segOff)
	}
	for _, b := range ct.Bands() {
		sc.CurveBands = append(sc.CurveBands, scene.CurveBandGPU{
			Start: b.Start + idxOff,
			Count: b.Count,
		})
	}
	sh := ct.Shapes()[shapeID]
	sh.SegStart += segOff
	sh.HBandStart += bandOff
	sh.VBandStart += bandOff
	sc.CurveShapes = append(sc.CurveShapes, sh)

	e.EmitItem(
		scene.KindCurve,
		0,
		0,
		scene.PackXFFlags(e.CurrentTransform(), 0),
		[4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]},
		col,
		[4]float32{math.Float32frombits(outIdx), bbox[0], bbox[1], 0},
		0,
		bbox,
		scene.BucketUnified,
	)
}

func emitStrokeRect(e *rt.Encoder, r geom.RectF, thickness float32, col [4]float32) {
	if e == nil || r.W <= 0 || r.H <= 0 || thickness <= 0 || col[3] <= 0 {
		return
	}
	t := float64(thickness)
	if t*2 > r.W {
		t = r.W * 0.5
	}
	if t*2 > r.H {
		t = r.H * 0.5
	}
	e.FillRect(geom.RectF{X: r.X, Y: r.Y, W: r.W, H: t}, [4]float32{}, col, 0, scene.KindRect, scene.BucketUnified)
	e.FillRect(geom.RectF{X: r.X, Y: r.Y + r.H - t, W: r.W, H: t}, [4]float32{}, col, 0, scene.KindRect, scene.BucketUnified)
	if r.H > t*2 {
		e.FillRect(geom.RectF{X: r.X, Y: r.Y + t, W: t, H: r.H - t*2}, [4]float32{}, col, 0, scene.KindRect, scene.BucketUnified)
		e.FillRect(geom.RectF{X: r.X + r.W - t, Y: r.Y + t, W: t, H: r.H - t*2}, [4]float32{}, col, 0, scene.KindRect, scene.BucketUnified)
	}
}

func drawTimelineChart(
	e *rt.Encoder,
	bounds geom.RectF,
	mem *timelineMem,
	samples []BarSample,
	vp TimelineViewport,
	sel TimelineSelection,
	maxVal float32,
	hoveredIdx, selectedIdx int,
	o TimelineChartOpts,
) {
	if e == nil || bounds.W <= 0 || bounds.H <= 0 || vp.Span <= 0 {
		return
	}
	bx := float32(bounds.X)
	by := float32(bounds.Y)
	w := float32(bounds.W)
	h := float32(bounds.H)
	b := computeTimelineBands(w, h, o.ShowRuler, o.ShowMinimap)
	n := len(samples)

	accentCol := resolveColorOr(o.AccentColor, ui.Hex(0x38BDF8))
	selFillCol := resolveColorOr(o.SelectionColor, accentCol.WithAlpha(0.18))
	rulerBg := resolveColorOr(o.RulerBg, ui.RGBA(0.08, 0.10, 0.14, 0.92))
	minimapBg := resolveColorOr(o.MinimapBg, ui.RGBA(0.06, 0.08, 0.11, 0.95))
	textCol := resolveColorOr(o.TextColor, ui.RGBA(0.78, 0.84, 0.92, 0.90))
	hoverCol := resolveColorOr(o.HoverColor, ui.RGBA(1, 1, 1, 0.10))
	crosshairCol := resolveColorOr(o.CrosshairColor, ui.RGBA(1, 1, 1, 0.28))
	hairlineRGBA := ui.RGBA(1, 1, 1, 0.14).Premul()

	// 1. Ruler band
	if b.rulerH > 0 {
		e.PushClipRect([4]float32{bx, by, b.w, b.rulerH}, [4]float32{}, 0)
		e.FillRect(geom.RectF{X: bounds.X, Y: bounds.Y, W: float64(b.w), H: float64(b.rulerH)}, [4]float32{}, rulerBg.Premul(), 0, scene.KindRect, scene.BucketUnified)
		e.FillRect(geom.RectF{X: bounds.X, Y: bounds.Y + float64(b.rulerH-1), W: float64(b.w), H: 1}, [4]float32{}, hairlineRGBA, 0, scene.KindRect, scene.BucketUnified)

		if sel.Active && n > 0 {
			sx0, sx1 := selectionRangePx(b.w, vp, sel)
			c0 := max(sx0, 0)
			c1 := min(sx1, b.w)
			if c1 > c0 {
				e.FillRect(geom.RectF{X: bounds.X + float64(c0), Y: bounds.Y, W: float64(c1 - c0), H: float64(max(b.rulerH-1, 1))}, [4]float32{}, accentCol.WithAlpha(0.24).Premul(), 0, scene.KindRect, scene.BucketUnified)
				e.FillRect(geom.RectF{X: bounds.X + float64(c0), Y: bounds.Y, W: float64(c1 - c0), H: 2}, [4]float32{}, accentCol.WithAlpha(0.85).Premul(), 0, scene.KindRect, scene.BucketUnified)
			}
		}

		step := niceTimelineTickStep(vp.Span, b.w)
		firstTick := max(int(math.Ceil(vp.Start/float64(step)))*step, 0)
		textRGBA := textCol.Premul()
		for idx := firstTick; float64(idx) <= vp.Start+vp.Span && (n == 0 || idx < n); idx += step {
			tx := float32(((float64(idx) - vp.Start) / vp.Span) * float64(b.w))
			if tx < -1 || tx > b.w+1 {
				continue
			}
			e.FillRect(geom.RectF{X: bounds.X + float64(tx), Y: bounds.Y + float64(max(b.rulerH-6, 0)), W: 1, H: 5}, [4]float32{}, hairlineRGBA, 0, scene.KindRect, scene.BucketUnified)
			if mem != nil && mem.textSys != nil {
				var lbl string
				if o.RulerLabel != nil {
					lbl = o.RulerLabel(idx)
				} else {
					lbl = "#" + strconv.Itoa(idx)
				}
				if lay := mem.getTickLayout(lbl, accentCol); lay != nil && tx+3+lay.Width <= b.w {
					ly := max((b.rulerH-1-lay.Height)*0.5, 0)
					emitTimelineText(e, lay, bx+tx+3, by+ly, textRGBA)
				}
			}
		}

		// Ruler marker diamonds
		cy := (b.rulerH - 1) * 0.5
		mr := float32(4.5)
		for i := range o.Markers {
			m := o.Markers[i]
			mx := float32(((float64(m.Index) + 0.5 - vp.Start) / vp.Span) * float64(b.w))
			if mx < -mr-1 || mx > b.w+mr+1 {
				continue
			}
			mCol := resolveColorOr(m.Color, accentCol)
			emitTimelineDiamond(e, bx+mx, by+cy, mr, mCol.Premul())
		}
		e.PopClip()
	}

	// 2. Main chart band
	if b.chartH > 0 {
		e.PushClipRect([4]float32{bx, by + b.chartY, b.w, b.chartH}, [4]float32{}, 0)

		if n > 0 {
			firstIdx := max(int(math.Floor(vp.Start)), 0)
			lastIdx := min(int(math.Ceil(vp.Start+vp.Span)), n)
			pxPerSample := float64(b.w) / vp.Span
			barW := max(float32(pxPerSample)-max(o.BarGap, 0), 1)
			chartBottom := b.chartY + b.chartH

			if selectedIdx >= firstIdx && selectedIdx < lastIdx && o.SelectedColor.A > 0 {
				sx := float32(((float64(selectedIdx) - vp.Start) / vp.Span) * float64(b.w))
				e.FillRect(geom.RectF{X: bounds.X + float64(sx), Y: bounds.Y + float64(b.chartY), W: float64(barW), H: float64(b.chartH)}, [4]float32{}, o.SelectedColor.Premul(), 0, scene.KindRect, scene.BucketUnified)
			}

			if sel.Active {
				sx0, sx1 := selectionRangePx(b.w, vp, sel)
				c0 := max(sx0, 0)
				c1 := min(sx1, b.w)
				if c1 > c0 {
					e.FillRect(geom.RectF{X: bounds.X + float64(c0), Y: bounds.Y + float64(b.chartY), W: float64(c1 - c0), H: float64(b.chartH)}, [4]float32{}, selFillCol.Premul(), 0, scene.KindRect, scene.BucketUnified)
				}
				edgeRGBA := accentCol.WithAlpha(0.85).Premul()
				if sx0 >= -1 && sx0 <= b.w+1 {
					e.FillRect(geom.RectF{X: bounds.X + float64(sx0), Y: bounds.Y + float64(b.chartY), W: 1.5, H: float64(b.chartH)}, [4]float32{}, edgeRGBA, 0, scene.KindRect, scene.BucketUnified)
				}
				if sx1 >= -1 && sx1 <= b.w+1 {
					e.FillRect(geom.RectF{X: bounds.X + float64(max(sx1-1.5, 0)), Y: bounds.Y + float64(b.chartY), W: 1.5, H: float64(b.chartH)}, [4]float32{}, edgeRGBA, 0, scene.KindRect, scene.BucketUnified)
				}
			}

			if hoveredIdx >= firstIdx && hoveredIdx < lastIdx {
				hx := float32(((float64(hoveredIdx) - vp.Start) / vp.Span) * float64(b.w))
				e.FillRect(geom.RectF{X: bounds.X + float64(hx), Y: bounds.Y + float64(b.chartY), W: float64(barW), H: float64(b.chartH)}, [4]float32{}, hoverCol.Premul(), 0, scene.KindRect, scene.BucketUnified)
				cx := hx + barW*0.5
				e.FillRect(geom.RectF{X: bounds.X + float64(cx), Y: bounds.Y + float64(b.chartY), W: 1, H: float64(b.chartH)}, [4]float32{}, crosshairCol.Premul(), 0, scene.KindRect, scene.BucketUnified)
			}

			for i := firstIdx; i < lastIdx; i++ {
				segs := samples[i].Segments
				if len(segs) == 0 {
					continue
				}
				x0 := float32(((float64(i) - vp.Start) / vp.Span) * float64(b.w))

				topSegIdx := -1
				for j := len(segs) - 1; j >= 0; j-- {
					if segs[j].Value > 0 && segs[j].Color.A > 0 {
						topSegIdx = j
						break
					}
				}

				curY := chartBottom
				for j := range segs {
					seg := segs[j]
					if seg.Value <= 0 {
						continue
					}
					segH := (seg.Value / maxVal) * b.chartH
					segTop := max(curY-segH, b.chartY)
					drawH := curY - segTop
					if drawH > 0 && seg.Color.A > 0 {
						r := geom.RectF{
							X: bounds.X + float64(x0),
							Y: bounds.Y + float64(segTop),
							W: float64(barW),
							H: float64(drawH),
						}
						var radii [4]float32
						if o.Radius > 0 && j == topSegIdx {
							cr := min(o.Radius, min(barW*0.5, drawH*0.5))
							radii = [4]float32{cr, cr, 0, 0}
						}
						e.FillRect(r, radii, seg.Color.Premul(), 0, scene.KindRect, scene.BucketUnified)
					}
					curY = segTop
					if curY <= b.chartY {
						break
					}
				}
			}
		}

		for i := range o.Thresholds {
			th := o.Thresholds[i]
			if th.Value < 0 || th.Color.A <= 0 {
				continue
			}
			ty := b.chartY + b.chartH - (th.Value/maxVal)*b.chartH
			if ty < b.chartY {
				ty = b.chartY
			} else if ty > b.chartY+b.chartH-1 {
				ty = max(b.chartY+b.chartH-1, b.chartY)
			}
			e.FillRect(geom.RectF{X: bounds.X, Y: bounds.Y + float64(ty), W: float64(b.w), H: 1}, [4]float32{}, th.Color.Premul(), 0, scene.KindRect, scene.BucketUnified)
		}
		e.PopClip()
	}

	// 3. Minimap band
	if b.minimapH > 0 {
		e.PushClipRect([4]float32{bx, by + b.minimapY, b.w, b.minimapH}, [4]float32{}, 0)
		e.FillRect(geom.RectF{X: bounds.X, Y: bounds.Y + float64(b.minimapY), W: float64(b.w), H: float64(b.minimapH)}, [4]float32{}, minimapBg.Premul(), 0, scene.KindRect, scene.BucketUnified)
		e.FillRect(geom.RectF{X: bounds.X, Y: bounds.Y + float64(b.minimapY), W: float64(b.w), H: 1}, [4]float32{}, hairlineRGBA, 0, scene.KindRect, scene.BucketUnified)

		if n > 0 {
			innerY := b.minimapY + 2
			innerH := max(b.minimapH-3, 1)
			cols := int(math.Ceil(float64(b.w)))
			barRGBA := accentCol.WithAlpha(accentCol.A * 0.55).Premul()
			denom := max(float64(n), vp.Span)
			for px := 0; px < cols; px++ {
				s0 := int(math.Floor((float64(px) / float64(b.w)) * denom))
				s1 := int(math.Ceil((float64(px+1) / float64(b.w)) * denom))
				if s0 >= n {
					break
				}
				if s0 < 0 {
					s0 = 0
				}
				if s1 <= s0 {
					s1 = s0 + 1
				}
				if s1 > n {
					s1 = n
				}
				var bucketMax float32
				for si := s0; si < s1; si++ {
					var sum float32
					segs := samples[si].Segments
					for sj := range segs {
						if segs[sj].Value > 0 {
							sum += segs[sj].Value
						}
					}
					if sum > bucketMax {
						bucketMax = sum
					}
				}
				if bucketMax > 0 {
					bh := min((bucketMax/maxVal)*innerH, innerH)
					if bh > 0 {
						e.FillRect(geom.RectF{
							X: bounds.X + float64(px),
							Y: bounds.Y + float64(innerY+innerH-bh),
							W: 1,
							H: float64(bh),
						}, [4]float32{}, barRGBA, 0, scene.KindRect, scene.BucketUnified)
					}
				}
			}

			// Minimap marker ticks
			for i := range o.Markers {
				m := o.Markers[i]
				if m.Index < 0 || m.Index >= n {
					continue
				}
				mx := float32(((float64(m.Index) + 0.5) / denom) * float64(b.w))
				mCol := resolveColorOr(m.Color, accentCol)
				e.FillRect(geom.RectF{
					X: bounds.X + float64(mx-0.5),
					Y: bounds.Y + float64(b.minimapY+1),
					W: 1.5,
					H: float64(max(b.minimapH-1, 1)),
				}, [4]float32{}, mCol.Premul(), 0, scene.KindRect, scene.BucketUnified)
			}
		}

		// Viewport window bracket + dimmed exterior
		winLeft, winRight := minimapWindowPx(b.w, vp, n)
		dimRGBA := [4]float32{0, 0, 0, 0.45}
		if winLeft > 0 {
			e.FillRect(geom.RectF{X: bounds.X, Y: bounds.Y + float64(b.minimapY+1), W: float64(winLeft), H: float64(max(b.minimapH-1, 1))}, [4]float32{}, dimRGBA, 0, scene.KindRect, scene.BucketUnified)
		}
		if winRight < b.w {
			e.FillRect(geom.RectF{X: bounds.X + float64(winRight), Y: bounds.Y + float64(b.minimapY+1), W: float64(b.w - winRight), H: float64(max(b.minimapH-1, 1))}, [4]float32{}, dimRGBA, 0, scene.KindRect, scene.BucketUnified)
		}

		winW := max(winRight-winLeft, 6)
		if winLeft+winW > b.w {
			winLeft = max(b.w-winW, 0)
		}
		winRect := geom.RectF{
			X: bounds.X + float64(winLeft),
			Y: bounds.Y + float64(b.minimapY+1),
			W: float64(winW),
			H: float64(max(b.minimapH-1, 1)),
		}
		e.FillRect(winRect, [4]float32{}, accentCol.WithAlpha(accentCol.A*0.12).Premul(), 0, scene.KindRect, scene.BucketUnified)
		emitStrokeRect(e, winRect, 1.5, accentCol.Premul())

		handleW := min(float32(4), float32(winRect.W)*0.35)
		if handleW >= 1 {
			accRGBA := accentCol.Premul()
			e.FillRect(geom.RectF{X: winRect.X, Y: winRect.Y, W: float64(handleW), H: winRect.H}, [4]float32{}, accRGBA, 0, scene.KindRect, scene.BucketUnified)
			e.FillRect(geom.RectF{X: winRect.X + winRect.W - float64(handleW), Y: winRect.Y, W: float64(handleW), H: winRect.H}, [4]float32{}, accRGBA, 0, scene.KindRect, scene.BucketUnified)
		}

		e.PopClip()
	}
}
