package control

import (
	"math"
	"strconv"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

const (
	defaultTimelineMinSpan     = 8.0
	timelineRulerHeight        = float32(18)
	timelineMinimapHeight      = float32(22)
	timelineMinChartHeight     = float32(24)
	timelineDragSlop           = 3.0
	timelineMinimapEdgeHitSlop = 6.0
	timelineMarkerHitSlop      = 7.0
	timelineMaxTickCache       = 256
)

// TimelineViewport represents the visible sample window of a TimelineChart.
type TimelineViewport struct {
	Start      float64 // fractional index of left visible sample edge
	Span       float64 // number of samples visible across the viewport
	FollowLive bool    // pin Start to keep the newest samples aligned to right edge when total grows
}

func normalizeTimelineSpan(total int, minSpan, maxSpan float64) (tot, minS, maxS float64) {
	if total < 0 {
		total = 0
	}
	tot = float64(total)
	if minSpan <= 0 || math.IsNaN(minSpan) || math.IsInf(minSpan, 0) {
		minSpan = defaultTimelineMinSpan
	}
	if maxSpan <= 0 || math.IsNaN(maxSpan) || math.IsInf(maxSpan, 0) {
		maxSpan = max(tot, minSpan)
	}
	if maxSpan < minSpan {
		maxSpan = minSpan
	}
	return tot, minSpan, maxSpan
}

// Clamp normalizes Start and Span to valid bounds for total samples.
// When FollowLive is true, Start is pinned to keep the newest samples aligned at the right edge.
func (v TimelineViewport) Clamp(total int, minSpan, maxSpan float64) TimelineViewport {
	tot, minS, maxS := normalizeTimelineSpan(total, minSpan, maxSpan)
	span := v.Span
	if span <= 0 || math.IsNaN(span) || math.IsInf(span, 0) {
		span = maxS
	} else {
		span = clampFloat64(span, minS, maxS)
	}
	maxStart := max(tot-span, 0)
	var start float64
	if v.FollowLive {
		start = maxStart
	} else {
		start = clampFloat64(v.Start, 0, maxStart)
	}
	return TimelineViewport{
		Start:      start,
		Span:       span,
		FollowLive: v.FollowLive,
	}
}

// ZoomAt multiplies Span by factor (<1 zooms in, >1 zooms out) while keeping
// the fractional sample at anchorFrac (in [0..1]) pinned in place.
func (v TimelineViewport) ZoomAt(factor, anchorFrac float64, total int, minSpan, maxSpan float64) TimelineViewport {
	cur := v.Clamp(total, minSpan, maxSpan)
	if factor <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return cur
	}
	if math.IsNaN(anchorFrac) {
		anchorFrac = 0.5
	} else {
		anchorFrac = clampFloat64(anchorFrac, 0, 1)
	}

	tot, minS, maxS := normalizeTimelineSpan(total, minSpan, maxSpan)
	anchorSample := cur.Start + anchorFrac*cur.Span
	newSpan := clampFloat64(cur.Span*factor, minS, maxS)
	maxStart := max(tot-newSpan, 0)
	newStart := clampFloat64(anchorSample-anchorFrac*newSpan, 0, maxStart)

	follow := newSpan >= maxS-1e-6 && newStart >= maxStart-1e-6
	return TimelineViewport{
		Start:      newStart,
		Span:       newSpan,
		FollowLive: follow,
	}
}

// PanBy shifts Start by deltaSamples clamped to [0, max(total-Span, 0)].
// Panning left away from the right edge clears FollowLive; panning to within 0.5 samples
// of the right edge snaps to the right edge and enables FollowLive.
func (v TimelineViewport) PanBy(deltaSamples float64, total int, minSpan, maxSpan float64) TimelineViewport {
	cur := v.Clamp(total, minSpan, maxSpan)
	if math.IsNaN(deltaSamples) || math.IsInf(deltaSamples, 0) {
		return cur
	}
	tot, _, _ := normalizeTimelineSpan(total, minSpan, maxSpan)
	maxStart := max(tot-cur.Span, 0)
	nextStart := clampFloat64(cur.Start+deltaSamples, 0, maxStart)
	follow := cur.FollowLive
	if deltaSamples < 0 {
		if nextStart < maxStart {
			follow = false
		}
	} else if deltaSamples > 0 {
		if nextStart >= maxStart-0.5 {
			nextStart = maxStart
			follow = true
		} else {
			follow = false
		}
	}
	return TimelineViewport{
		Start:      nextStart,
		Span:       cur.Span,
		FollowLive: follow,
	}
}

// FitAll resets the viewport to display all samples and enables FollowLive.
func (v TimelineViewport) FitAll(total int, minSpan float64) TimelineViewport {
	tot, minS, _ := normalizeTimelineSpan(total, minSpan, 0)
	return TimelineViewport{
		Start:      0,
		Span:       max(tot, minS),
		FollowLive: true,
	}
}

// CenterOn centers the current Span around sampleIdx, clamped to valid bounds,
// and disables FollowLive.
func (v TimelineViewport) CenterOn(sampleIdx, total int, minSpan, maxSpan float64) TimelineViewport {
	cur := v.Clamp(total, minSpan, maxSpan)
	tot, _, _ := normalizeTimelineSpan(total, minSpan, maxSpan)
	maxStart := max(tot-cur.Span, 0)
	center := float64(sampleIdx) + 0.5
	start := clampFloat64(center-cur.Span*0.5, 0, maxStart)
	return TimelineViewport{
		Start:      start,
		Span:       cur.Span,
		FollowLive: false,
	}
}

// TimelineDragTool selects how plain left-drags across the main chart behave.
type TimelineDragTool uint8

const (
	// TimelineDragPan pans horizontally on plain drag; Shift+Drag or ruler drag selects a range.
	TimelineDragPan TimelineDragTool = iota
	// TimelineDragSelect creates or updates a range selection on plain drag.
	TimelineDragSelect
)

// TimelineSelection represents an inclusive [Start..End] sample range selection.
type TimelineSelection struct {
	Start  int
	End    int
	Active bool
}

// Normalized returns s with Start <= End clamped to [0..total-1] (or inactive if empty).
func (s TimelineSelection) Normalized(total int) TimelineSelection {
	if !s.Active || total <= 0 {
		return TimelineSelection{}
	}
	a, b := s.Start, s.End
	if a > b {
		a, b = b, a
	}
	if a < 0 {
		a = 0
	}
	if b >= total {
		b = total - 1
	}
	if b < a {
		return TimelineSelection{}
	}
	return TimelineSelection{Start: a, End: b, Active: true}
}

// Count returns the number of samples in the normalized selection (0 when inactive).
func (s TimelineSelection) Count() int {
	if !s.Active || s.End < s.Start {
		return 0
	}
	return s.End - s.Start + 1
}

// TimelineMarker annotates a sample index on the ruler and minimap.
type TimelineMarker struct {
	Index int
	Color ui.Color
	Label string
}

// TimelineChartOpts configures an interactive zoomable and draggable TimelineChart.
type TimelineChartOpts struct {
	MaxValue          float32
	MinSpan           float64
	MaxSpan           float64
	BarGap            float32
	Radius            float32
	SelectedIndex     int
	DragTool          TimelineDragTool
	Selection         TimelineSelection
	SelectionColor    ui.Color
	SelectedColor     ui.Color
	HoverColor        ui.Color
	CrosshairColor    ui.Color
	RulerBg           ui.Color
	MinimapBg         ui.Color
	TextColor         ui.Color
	AccentColor       ui.Color
	Thresholds        []ThresholdLine
	Markers           []TimelineMarker
	ShowRuler         bool
	ShowMinimap       bool
	RulerLabel        func(idx int) string
	Label             string
	TestID            string
	OnHover           func(idx int)
	OnSelect          func(idx int)
	OnSelectionChange func(TimelineSelection)
	OnMarkerClick     func(markerIdx, sampleIdx int)
	OnViewportChange  func(TimelineViewport)
}

// TimelineChartParts exposes the pre-wired container and canvas handles plus live state.
type TimelineChartParts struct {
	Root          ui.Handle
	Canvas        ui.Handle
	Viewport      TimelineViewport
	Selection     TimelineSelection
	HoveredIndex  int
	SelectedIndex int
	MaxValue      float32
}

type timelineDragMode uint8

const (
	tlDragNone timelineDragMode = iota
	tlDragPanPending
	tlDragPan
	tlDragSelectPending
	tlDragSelect
	tlDragSelectLeft
	tlDragSelectRight
	tlDragMarkerPending
	tlDragMinimapDrag
	tlDragMinimapResizeLeft
	tlDragMinimapResizeRight
)

type timelineTickKey struct {
	label  string
	accent ui.Color
}

type timelineMem struct {
	bounds           geom.RectF
	hasBounds        bool
	hoveredIdx       int
	selectedIdx      int
	lastOptSelected  int
	sel              TimelineSelection
	lastOptSel       TimelineSelection
	selectAnchorIdx  int
	maxVal           float32
	samples          []BarSample
	opts             TimelineChartOpts
	vpState          *ui.State[TimelineViewport]
	localVP          *ui.State[TimelineViewport]
	rev              *ui.State[uint64]
	dragMode         timelineDragMode
	downX            float32
	downY            float32
	lastX            float32
	downStart        float64
	downSpan         float64
	movedBeyondSlop  bool
	pendingMarkerIdx int
	pendingSampleIdx int
	cursor           input.Cursor
	textSys          *text.System
	tickCache        map[timelineTickKey]*text.Layout
}

func (m *timelineMem) getTickLayout(label string, accent ui.Color) *text.Layout {
	if m.textSys == nil || label == "" {
		return nil
	}
	if m.tickCache == nil {
		m.tickCache = make(map[timelineTickKey]*text.Layout, 32)
	}
	key := timelineTickKey{label: label, accent: accent}
	if lay, ok := m.tickCache[key]; ok {
		return lay
	}
	if len(m.tickCache) >= timelineMaxTickCache {
		clear(m.tickCache)
	}
	lay := m.textSys.Layout(text.Params{
		Text:   label,
		Style:  text.Style{Size: 10},
		NoWrap: true,
	})
	m.tickCache[key] = lay
	return lay
}

type timelineBands struct {
	w        float32
	h        float32
	rulerH   float32
	chartY   float32
	chartH   float32
	minimapY float32
	minimapH float32
}

func computeTimelineBands(w, h float32, showRuler, showMinimap bool) timelineBands {
	if w <= 0 || h <= 0 {
		return timelineBands{}
	}
	var rulerH, minimapH float32
	if showRuler {
		rulerH = timelineRulerHeight
	}
	if showMinimap {
		minimapH = timelineMinimapHeight
	}
	if h < rulerH+minimapH+timelineMinChartHeight {
		avail := h
		if avail <= timelineMinChartHeight {
			return timelineBands{w: w, h: h, chartY: 0, chartH: avail}
		}
		extra := avail - timelineMinChartHeight
		sum := rulerH + minimapH
		if sum > 0 {
			scale := extra / sum
			rulerH *= scale
			minimapH *= scale
		}
	}
	chartH := max(h-rulerH-minimapH, timelineMinChartHeight)
	minimapY := max(h-minimapH, rulerH)
	if rulerH+chartH+minimapH <= h+0.01 {
		minimapY = rulerH + chartH
	}
	return timelineBands{
		w:        w,
		h:        h,
		rulerH:   rulerH,
		chartY:   rulerH,
		chartH:   chartH,
		minimapY: minimapY,
		minimapH: minimapH,
	}
}

func resolveTimelineSpanBounds(total int, minOpt, maxOpt float64) (minS, maxS float64) {
	if total < 0 {
		total = 0
	}
	minS = minOpt
	if minS <= 0 || math.IsNaN(minS) || math.IsInf(minS, 0) {
		minS = defaultTimelineMinSpan
	}
	maxS = max(float64(total), minS)
	if maxOpt > 0 && !math.IsNaN(maxOpt) && !math.IsInf(maxOpt, 0) && maxOpt < maxS {
		maxS = max(maxOpt, minS)
	}
	return minS, maxS
}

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

	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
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

		peekViewport := func() TimelineViewport {
			tot := len(mem.samples)
			mMin, mMax := resolveTimelineSpanBounds(tot, mem.opts.MinSpan, mem.opts.MaxSpan)
			return mem.vpState.Peek().Clamp(tot, mMin, mMax)
		}

		commitViewport := func(next TimelineViewport) {
			tot := len(mem.samples)
			mMin, mMax := resolveTimelineSpanBounds(tot, mem.opts.MinSpan, mem.opts.MaxSpan)
			clamped := next.Clamp(tot, mMin, mMax)
			prev := mem.vpState.Peek().Clamp(tot, mMin, mMax)
			if clamped == prev {
				return
			}
			mem.vpState.Set(clamped)
			if mem.opts.OnViewportChange != nil {
				mem.opts.OnViewportChange(clamped)
			}
		}

		setHovered := func(next int) {
			if next < -1 || next >= len(mem.samples) {
				next = -1
			}
			if next == mem.hoveredIdx {
				return
			}
			mem.hoveredIdx = next
			mem.rev.Set(mem.rev.Peek() + 1)
			if mem.opts.OnHover != nil {
				mem.opts.OnHover(next)
			}
		}

		setSelected := func(next int) {
			if next < 0 || next >= len(mem.samples) {
				return
			}
			if next != mem.selectedIdx {
				mem.selectedIdx = next
				mem.rev.Set(mem.rev.Peek() + 1)
			}
			if mem.opts.OnSelect != nil {
				mem.opts.OnSelect(next)
			}
		}

		setCursor := func(cur input.Cursor) {
			if cur != mem.cursor {
				mem.cursor = cur
				mem.rev.Set(mem.rev.Peek() + 1)
			}
		}

		setRangeSelection := func(next TimelineSelection) {
			norm := next.Normalized(len(mem.samples))
			if norm == mem.sel {
				return
			}
			mem.sel = norm
			mem.rev.Set(mem.rev.Peek() + 1)
			if mem.opts.OnSelectionChange != nil {
				mem.opts.OnSelectionChange(norm)
			}
		}

		updateHoverAt := func(lx, ly float32, bands timelineBands, vp TimelineViewport) {
			if bands.w <= 0 || bands.chartH <= 0 || lx < 0 || lx > bands.w || ly < bands.chartY || ly >= bands.chartY+bands.chartH {
				setHovered(-1)
				return
			}
			setHovered(timelineSampleAt(lx, bands.w, vp, len(mem.samples)))
		}

		updateCursorAt := func(lx, ly float32, bands timelineBands, vp TimelineViewport) {
			if mem.dragMode == tlDragPan || mem.dragMode == tlDragMinimapDrag {
				setCursor(input.CursorGrabbing)
				return
			}
			if mem.dragMode == tlDragMinimapResizeLeft || mem.dragMode == tlDragMinimapResizeRight ||
				mem.dragMode == tlDragSelectLeft || mem.dragMode == tlDragSelectRight {
				setCursor(input.CursorResizeEW)
				return
			}
			if bands.minimapH > 0 && ly >= bands.minimapY {
				winLeft, winRight := minimapWindowPx(bands.w, vp, len(mem.samples))
				if math.Abs(float64(lx-winLeft)) <= timelineMinimapEdgeHitSlop || math.Abs(float64(lx-winRight)) <= timelineMinimapEdgeHitSlop {
					setCursor(input.CursorResizeEW)
					return
				}
				if lx >= winLeft && lx <= winRight {
					setCursor(input.CursorGrab)
					return
				}
				setCursor(input.CursorPointer)
				return
			}
			if mem.sel.Active && len(mem.samples) > 0 {
				slPx, srPx := selectionRangePx(bands.w, vp, mem.sel)
				if math.Abs(float64(lx-slPx)) <= timelineMinimapEdgeHitSlop || math.Abs(float64(lx-srPx)) <= timelineMinimapEdgeHitSlop {
					setCursor(input.CursorResizeEW)
					return
				}
			}
			if bands.rulerH > 0 && ly < bands.rulerH {
				if _, _, ok := hitTestTimelineMarker(lx, bands.w, vp, mem.opts.Markers); ok {
					setCursor(input.CursorPointer)
					return
				}
				if len(mem.samples) > 0 {
					setCursor(input.CursorCrosshair)
					return
				}
			}
			if len(mem.samples) > 0 {
				setCursor(input.CursorCrosshair)
				return
			}
			setCursor(input.CursorDefault)
		}

		label := o.Label
		if label == "" {
			label = "Timeline chart"
		}

		curHover := mem.hoveredIdx
		curSelected := resolvedSelected

		var canvasKey ui.NodeKey
		root := ui.Box(c)
		var canvas ui.Handle
		root.Body(func() {
			canvas = ui.Box(c.KeyStr("canvas")).
				Size(ui.Fill, ui.Fill).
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
			canvasKey = canvas.Key()

			canvas = canvas.
				Input(ui.Input{
					Opaque: true,
					OnPointerHover: func(entered bool, ev *ui.InputEvent) {
						if !entered || ev == nil || !mem.hasBounds {
							setHovered(-1)
							setCursor(input.CursorDefault)
							return
						}
						bands := computeTimelineBands(float32(mem.bounds.W), float32(mem.bounds.H), mem.opts.ShowRuler, mem.opts.ShowMinimap)
						vp := peekViewport()
						updateHoverAt(ev.LocalX, ev.LocalY, bands, vp)
						updateCursorAt(ev.LocalX, ev.LocalY, bands, vp)
					},
					OnPointerDown: func(ev *ui.InputEvent) {
						if ev == nil || ev.Button != 0 || !mem.hasBounds {
							return
						}
						ev.SetCapture()
						ev.StopPropagation()
						ev.PreventDefault()
						c.Focus(canvasKey, ui.FocusOpts{Quiet: true, PreventScroll: true})

						bands := computeTimelineBands(float32(mem.bounds.W), float32(mem.bounds.H), mem.opts.ShowRuler, mem.opts.ShowMinimap)
						vp := peekViewport()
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
								updateCursorAt(lx, ly, bands, vp)
								return
							}
							if lx >= winLeft && lx <= winRight {
								mem.dragMode = tlDragMinimapDrag
								updateCursorAt(lx, ly, bands, vp)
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
								commitViewport(nextVP)
								mem.downStart = nextVP.Start
								mem.downSpan = nextVP.Span
							}
							mem.dragMode = tlDragMinimapDrag
							updateCursorAt(lx, ly, bands, peekViewport())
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
									updateCursorAt(lx, ly, bands, vp)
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
								updateCursorAt(lx, ly, bands, vp)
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
								vp := peekViewport()
								if bands.w > 0 && vp.Span > 0 {
									stepX := lx - mem.lastX
									mem.lastX = lx
									delta := -float64(stepX) / (float64(bands.w) / vp.Span)
									commitViewport(vp.PanBy(delta, tot, mMin, mMax))
								}
								ev.StopPropagation()
							}
						case tlDragPan:
							vp := peekViewport()
							if bands.w > 0 && vp.Span > 0 {
								stepX := lx - mem.lastX
								mem.lastX = lx
								delta := -float64(stepX) / (float64(bands.w) / vp.Span)
								commitViewport(vp.PanBy(delta, tot, mMin, mMax))
							}
							ev.StopPropagation()
						case tlDragSelectPending:
							if math.Abs(float64(lx-mem.downX)) > timelineDragSlop {
								mem.dragMode = tlDragSelect
								mem.movedBeyondSlop = true
								vp := peekViewport()
								if curIdx := timelineSampleClampedAt(lx, bands.w, vp, tot); curIdx >= 0 && mem.selectAnchorIdx >= 0 {
									setRangeSelection(TimelineSelection{
										Start:  mem.selectAnchorIdx,
										End:    curIdx,
										Active: true,
									})
								}
								ev.StopPropagation()
							}
						case tlDragSelect, tlDragSelectLeft, tlDragSelectRight:
							vp := peekViewport()
							if curIdx := timelineSampleClampedAt(lx, bands.w, vp, tot); curIdx >= 0 && mem.selectAnchorIdx >= 0 {
								setRangeSelection(TimelineSelection{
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
								commitViewport(base.PanBy(deltaSamples, tot, mMin, mMax))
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
								commitViewport(TimelineViewport{Start: newStart, Span: newSpan, FollowLive: false})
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
								commitViewport(TimelineViewport{Start: leftEdge, Span: newSpan, FollowLive: false})
							}
							ev.StopPropagation()
						}

						vp := peekViewport()
						updateHoverAt(lx, ly, bands, vp)
						updateCursorAt(lx, ly, bands, vp)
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
							vp := peekViewport()
							if !moved {
								if mode == tlDragMarkerPending {
									if mem.opts.OnMarkerClick != nil {
										mem.opts.OnMarkerClick(pMarker, pSample)
									}
									setSelected(pSample)
								} else if mode == tlDragPanPending || mode == tlDragSelectPending {
									if bands.rulerH > 0 && ev.LocalY <= bands.rulerH+4 {
										if mIdx, sIdx, ok := hitTestTimelineMarker(ev.LocalX, bands.w, vp, mem.opts.Markers); ok {
											if mem.opts.OnMarkerClick != nil {
												mem.opts.OnMarkerClick(mIdx, sIdx)
											}
											setSelected(sIdx)
											updateCursorAt(ev.LocalX, ev.LocalY, bands, vp)
											return
										}
									}
									if ev.LocalY >= bands.chartY && ev.LocalY < bands.chartY+bands.chartH {
										if idx := timelineSampleAt(ev.LocalX, bands.w, vp, len(mem.samples)); idx >= 0 {
											setSelected(idx)
										}
									}
								}
							}
							updateCursorAt(ev.LocalX, ev.LocalY, bands, vp)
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
						setCursor(input.CursorDefault)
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
						vp := peekViewport()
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
						commitViewport(vp)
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
					vp := peekViewport()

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
						setSelected(next)
						commitViewport(ensureVisible(next, vp))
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
						setSelected(next)
						commitViewport(ensureVisible(next, vp))
						ev.StopPropagation()
					case input.KeyEscape:
						if mem.sel.Active {
							setRangeSelection(TimelineSelection{})
							ev.StopPropagation()
						}
					case input.KeyEqual:
						commitViewport(vp.ZoomAt(0.75, 0.5, tot, mMin, mMax))
						ev.StopPropagation()
					case input.KeyMinus:
						commitViewport(vp.ZoomAt(1.33, 0.5, tot, mMin, mMax))
						ev.StopPropagation()
					case input.Key0:
						commitViewport(vp.FitAll(tot, mMin))
						ev.StopPropagation()
					default:
						switch ev.Text {
						case "+":
							commitViewport(vp.ZoomAt(0.75, 0.5, tot, mMin, mMax))
							ev.StopPropagation()
						case "-":
							commitViewport(vp.ZoomAt(1.33, 0.5, tot, mMin, mMax))
							ev.StopPropagation()
						case "0":
							commitViewport(vp.FitAll(tot, mMin))
							ev.StopPropagation()
						}
					}
				}).
				Draw(func(p *paint.Painter, bounds geom.RectF) {
					drawTimelineChart(p, bounds, mem, samples, curVP, curSel, maxVal, curHover, curSelected, o)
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

func timelineSampleAt(lx, w float32, vp TimelineViewport, total int) int {
	if total <= 0 || w <= 0 || vp.Span <= 0 || lx < 0 || lx > w {
		return -1
	}
	sampleFloat := vp.Start + (float64(lx)/float64(w))*vp.Span
	idx := int(math.Floor(sampleFloat))
	if idx < 0 || idx >= total {
		return -1
	}
	return idx
}

func timelineSampleClampedAt(lx, w float32, vp TimelineViewport, total int) int {
	if total <= 0 || w <= 0 || vp.Span <= 0 {
		return -1
	}
	clamped := lx
	if clamped < 0 {
		clamped = 0
	} else if clamped > w {
		clamped = w
	}
	sampleFloat := vp.Start + (float64(clamped)/float64(w))*vp.Span
	idx := int(math.Floor(sampleFloat))
	if idx < 0 {
		return 0
	}
	if idx >= total {
		return total - 1
	}
	return idx
}

func selectionRangePx(w float32, vp TimelineViewport, sel TimelineSelection) (left, right float32) {
	if w <= 0 || vp.Span <= 0 || !sel.Active {
		return 0, 0
	}
	left = float32(((float64(sel.Start) - vp.Start) / vp.Span) * float64(w))
	right = float32(((float64(sel.End+1) - vp.Start) / vp.Span) * float64(w))
	return left, right
}

func minimapWindowPx(w float32, vp TimelineViewport, total int) (left, right float32) {
	if w <= 0 || vp.Span <= 0 {
		return 0, 0
	}
	denom := max(float64(total), vp.Span)
	left = float32((vp.Start / denom) * float64(w))
	right = float32(((vp.Start + vp.Span) / denom) * float64(w))
	if left < 0 {
		left = 0
	}
	if left > w {
		left = w
	}
	if right < left {
		right = left
	}
	if right > w {
		right = w
	}
	return left, right
}

func hitTestTimelineMarker(lx, w float32, vp TimelineViewport, markers []TimelineMarker) (markerIdx, sampleIdx int, ok bool) {
	if w <= 0 || vp.Span <= 0 || len(markers) == 0 {
		return -1, -1, false
	}
	bestDist := timelineMarkerHitSlop + 1e-3
	bestM := -1
	bestS := -1
	for i := range markers {
		mx := ((float64(markers[i].Index) + 0.5 - vp.Start) / vp.Span) * float64(w)
		d := math.Abs(float64(lx) - mx)
		if d < bestDist {
			bestDist = d
			bestM = i
			bestS = markers[i].Index
		}
	}
	if bestM >= 0 {
		return bestM, bestS, true
	}
	return -1, -1, false
}

func niceTimelineTickStep(span float64, width float32) int {
	if span <= 0 || width <= 0 {
		return 1
	}
	maxTicks := max(int(width/72), 2)
	raw := span / float64(maxTicks)
	if raw <= 1 {
		return 1
	}
	pow10 := math.Pow(10, math.Floor(math.Log10(raw)))
	norm := raw / pow10
	var nice float64
	switch {
	case norm <= 1:
		nice = 1
	case norm <= 2:
		nice = 2
	case norm <= 5:
		nice = 5
	default:
		nice = 10
	}
	step := int(math.Round(nice * pow10))
	if step < 1 {
		return 1
	}
	return step
}

func resolveColorOr(c, fallback ui.Color) ui.Color {
	if c.A > 0 {
		return c
	}
	return fallback
}

func drawTimelineChart(
	p *paint.Painter,
	bounds geom.RectF,
	mem *timelineMem,
	samples []BarSample,
	vp TimelineViewport,
	sel TimelineSelection,
	maxVal float32,
	hoveredIdx, selectedIdx int,
	o TimelineChartOpts,
) {
	if p == nil || bounds.W <= 0 || bounds.H <= 0 || vp.Span <= 0 {
		return
	}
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
	hairlinePaint := paint.RGBA(1, 1, 1, 0.14)

	// 1. Ruler band
	if b.rulerH > 0 {
		p.PushClip(geom.RectF{X: 0, Y: 0, W: float64(b.w), H: float64(b.rulerH)})
		p.FillRect(geom.RectF{X: 0, Y: 0, W: float64(b.w), H: float64(b.rulerH)}, rulerBg.Paint())
		p.FillRect(geom.RectF{X: 0, Y: float64(b.rulerH - 1), W: float64(b.w), H: 1}, hairlinePaint)

		if sel.Active && n > 0 {
			sx0, sx1 := selectionRangePx(b.w, vp, sel)
			c0 := max(sx0, 0)
			c1 := min(sx1, b.w)
			if c1 > c0 {
				p.FillRect(geom.RectF{X: float64(c0), Y: 0, W: float64(c1 - c0), H: float64(max(b.rulerH-1, 1))}, accentCol.WithAlpha(0.24).Paint())
				p.FillRect(geom.RectF{X: float64(c0), Y: 0, W: float64(c1 - c0), H: 2}, accentCol.WithAlpha(0.85).Paint())
			}
		}

		step := niceTimelineTickStep(vp.Span, b.w)
		firstTick := max(int(math.Ceil(vp.Start/float64(step)))*step, 0)
		textPaint := textCol.Paint()
		for idx := firstTick; float64(idx) <= vp.Start+vp.Span && (n == 0 || idx < n); idx += step {
			tx := float32(((float64(idx) - vp.Start) / vp.Span) * float64(b.w))
			if tx < -1 || tx > b.w+1 {
				continue
			}
			p.FillRect(geom.RectF{X: float64(tx), Y: float64(max(b.rulerH-6, 0)), W: 1, H: 5}, hairlinePaint)
			if mem != nil && mem.textSys != nil {
				var lbl string
				if o.RulerLabel != nil {
					lbl = o.RulerLabel(idx)
				} else {
					lbl = "#" + strconv.Itoa(idx)
				}
				if lay := mem.getTickLayout(lbl, accentCol); lay != nil && tx+3+lay.Width <= b.w {
					ly := max((b.rulerH-1-lay.Height)*0.5, 0)
					p.Text(paint.PtF{X: tx + 3, Y: ly}, lay, textPaint)
				}
			}
		}

		// Ruler marker diamonds
		cy := (b.rulerH - 1) * 0.5
		mr := float32(4.5)
		var diamond [5]paint.PathCmd
		for i := range o.Markers {
			m := o.Markers[i]
			mx := float32(((float64(m.Index) + 0.5 - vp.Start) / vp.Span) * float64(b.w))
			if mx < -mr-1 || mx > b.w+mr+1 {
				continue
			}
			mCol := resolveColorOr(m.Color, accentCol)
			diamond[0] = paint.PathCmd{Op: paint.PathMove, X0: mx, Y0: cy - mr}
			diamond[1] = paint.PathCmd{Op: paint.PathLine, X0: mx + mr, Y0: cy}
			diamond[2] = paint.PathCmd{Op: paint.PathLine, X0: mx, Y0: cy + mr}
			diamond[3] = paint.PathCmd{Op: paint.PathLine, X0: mx - mr, Y0: cy}
			diamond[4] = paint.PathCmd{Op: paint.PathClose}
			p.FillPath(diamond[:], paint.FillNonZero, mCol.Paint())
		}
		p.PopClip()
	}

	// 2. Main chart band
	if b.chartH > 0 {
		p.PushClip(geom.RectF{X: 0, Y: float64(b.chartY), W: float64(b.w), H: float64(b.chartH)})

		if n > 0 {
			firstIdx := max(int(math.Floor(vp.Start)), 0)
			lastIdx := min(int(math.Ceil(vp.Start+vp.Span)), n)
			pxPerSample := float64(b.w) / vp.Span
			barW := max(float32(pxPerSample)-max(o.BarGap, 0), 1)
			chartBottom := b.chartY + b.chartH

			if selectedIdx >= firstIdx && selectedIdx < lastIdx && o.SelectedColor.A > 0 {
				sx := float32(((float64(selectedIdx) - vp.Start) / vp.Span) * float64(b.w))
				p.FillRect(geom.RectF{X: float64(sx), Y: float64(b.chartY), W: float64(barW), H: float64(b.chartH)}, o.SelectedColor.Paint())
			}

			if sel.Active {
				sx0, sx1 := selectionRangePx(b.w, vp, sel)
				c0 := max(sx0, 0)
				c1 := min(sx1, b.w)
				if c1 > c0 {
					p.FillRect(geom.RectF{X: float64(c0), Y: float64(b.chartY), W: float64(c1 - c0), H: float64(b.chartH)}, selFillCol.Paint())
				}
				edgePaint := accentCol.WithAlpha(0.85).Paint()
				if sx0 >= -1 && sx0 <= b.w+1 {
					p.FillRect(geom.RectF{X: float64(sx0), Y: float64(b.chartY), W: 1.5, H: float64(b.chartH)}, edgePaint)
				}
				if sx1 >= -1 && sx1 <= b.w+1 {
					p.FillRect(geom.RectF{X: float64(max(sx1-1.5, 0)), Y: float64(b.chartY), W: 1.5, H: float64(b.chartH)}, edgePaint)
				}
			}

			if hoveredIdx >= firstIdx && hoveredIdx < lastIdx {
				hx := float32(((float64(hoveredIdx) - vp.Start) / vp.Span) * float64(b.w))
				p.FillRect(geom.RectF{X: float64(hx), Y: float64(b.chartY), W: float64(barW), H: float64(b.chartH)}, hoverCol.Paint())
				cx := hx + barW*0.5
				p.FillRect(geom.RectF{X: float64(cx), Y: float64(b.chartY), W: 1, H: float64(b.chartH)}, crosshairCol.Paint())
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
							X: float64(x0),
							Y: float64(segTop),
							W: float64(barW),
							H: float64(drawH),
						}
						if o.Radius > 0 && j == topSegIdx {
							cr := min(o.Radius, min(barW*0.5, drawH*0.5))
							p.RoundedRect(r, [4]float32{cr, cr, 0, 0}, seg.Color.Paint())
						} else {
							p.FillRect(r, seg.Color.Paint())
						}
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
			p.FillRect(geom.RectF{X: 0, Y: float64(ty), W: float64(b.w), H: 1}, th.Color.Paint())
		}
		p.PopClip()
	}

	// 3. Minimap band
	if b.minimapH > 0 {
		p.PushClip(geom.RectF{X: 0, Y: float64(b.minimapY), W: float64(b.w), H: float64(b.minimapH)})
		p.FillRect(geom.RectF{X: 0, Y: float64(b.minimapY), W: float64(b.w), H: float64(b.minimapH)}, minimapBg.Paint())
		p.FillRect(geom.RectF{X: 0, Y: float64(b.minimapY), W: float64(b.w), H: 1}, hairlinePaint)

		if n > 0 {
			innerY := b.minimapY + 2
			innerH := max(b.minimapH-3, 1)
			cols := int(math.Ceil(float64(b.w)))
			barPaint := accentCol.Paint().MulAlpha(0.55)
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
						p.FillRect(geom.RectF{
							X: float64(px),
							Y: float64(innerY + innerH - bh),
							W: 1,
							H: float64(bh),
						}, barPaint)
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
				p.FillRect(geom.RectF{
					X: float64(mx - 0.5),
					Y: float64(b.minimapY + 1),
					W: 1.5,
					H: float64(max(b.minimapH-1, 1)),
				}, mCol.Paint())
			}
		}

		// Viewport window bracket + dimmed exterior
		winLeft, winRight := minimapWindowPx(b.w, vp, n)
		dimPaint := paint.RGBA(0, 0, 0, 0.45)
		if winLeft > 0 {
			p.FillRect(geom.RectF{X: 0, Y: float64(b.minimapY + 1), W: float64(winLeft), H: float64(max(b.minimapH-1, 1))}, dimPaint)
		}
		if winRight < b.w {
			p.FillRect(geom.RectF{X: float64(winRight), Y: float64(b.minimapY + 1), W: float64(b.w - winRight), H: float64(max(b.minimapH-1, 1))}, dimPaint)
		}

		winW := max(winRight-winLeft, 6)
		if winLeft+winW > b.w {
			winLeft = max(b.w-winW, 0)
		}
		winRect := geom.RectF{
			X: float64(winLeft),
			Y: float64(b.minimapY + 1),
			W: float64(winW),
			H: float64(max(b.minimapH-1, 1)),
		}
		p.FillRect(winRect, accentCol.Paint().MulAlpha(0.12))
		p.StrokeRect(winRect, 1.5, accentCol.Paint())

		handleW := min(float32(4), float32(winRect.W)*0.35)
		if handleW >= 1 {
			accPaint := accentCol.Paint()
			p.FillRect(geom.RectF{X: winRect.X, Y: winRect.Y, W: float64(handleW), H: winRect.H}, accPaint)
			p.FillRect(geom.RectF{X: winRect.X + winRect.W - float64(handleW), Y: winRect.Y, W: float64(handleW), H: winRect.H}, accPaint)
		}

		p.PopClip()
	}
}
