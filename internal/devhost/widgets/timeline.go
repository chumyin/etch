package widgets

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/input"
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
	tickCache        map[string]*text.Layout
}

func (m *timelineMem) getTickLayout(label string) *text.Layout {
	if m.textSys == nil || label == "" {
		return nil
	}
	if m.tickCache == nil {
		m.tickCache = make(map[string]*text.Layout, 32)
	}
	if lay, ok := m.tickCache[label]; ok {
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
	m.tickCache[label] = lay
	return lay
}

func (m *timelineMem) peekViewport() TimelineViewport {
	tot := len(m.samples)
	mMin, mMax := resolveTimelineSpanBounds(tot, m.opts.MinSpan, m.opts.MaxSpan)
	return m.vpState.Peek().Clamp(tot, mMin, mMax)
}

func (m *timelineMem) commitViewport(next TimelineViewport) {
	tot := len(m.samples)
	mMin, mMax := resolveTimelineSpanBounds(tot, m.opts.MinSpan, m.opts.MaxSpan)
	clamped := next.Clamp(tot, mMin, mMax)
	prev := m.vpState.Peek().Clamp(tot, mMin, mMax)
	if clamped == prev {
		return
	}
	m.vpState.Set(clamped)
	if m.opts.OnViewportChange != nil {
		m.opts.OnViewportChange(clamped)
	}
}

func (m *timelineMem) setHovered(next int) {
	if next < -1 || next >= len(m.samples) {
		next = -1
	}
	if next == m.hoveredIdx {
		return
	}
	m.hoveredIdx = next
	m.rev.Set(m.rev.Peek() + 1)
	if m.opts.OnHover != nil {
		m.opts.OnHover(next)
	}
}

func (m *timelineMem) setSelected(next int) {
	if next < 0 || next >= len(m.samples) {
		return
	}
	if next != m.selectedIdx {
		m.selectedIdx = next
		m.rev.Set(m.rev.Peek() + 1)
	}
	if m.opts.OnSelect != nil {
		m.opts.OnSelect(next)
	}
}

func (m *timelineMem) setCursor(cur input.Cursor) {
	if cur != m.cursor {
		m.cursor = cur
		m.rev.Set(m.rev.Peek() + 1)
	}
}

func (m *timelineMem) setRangeSelection(next TimelineSelection) {
	norm := next.Normalized(len(m.samples))
	if norm == m.sel {
		return
	}
	m.sel = norm
	m.rev.Set(m.rev.Peek() + 1)
	if m.opts.OnSelectionChange != nil {
		m.opts.OnSelectionChange(norm)
	}
}

func (m *timelineMem) updateHoverAt(lx, ly float32, bands timelineBands, vp TimelineViewport) {
	if bands.w <= 0 || bands.chartH <= 0 || lx < 0 || lx > bands.w || ly < bands.chartY || ly >= bands.chartY+bands.chartH {
		m.setHovered(-1)
		return
	}
	m.setHovered(timelineSampleAt(lx, bands.w, vp, len(m.samples)))
}

func (m *timelineMem) updateCursorAt(lx, ly float32, bands timelineBands, vp TimelineViewport) {
	if m.dragMode == tlDragPan || m.dragMode == tlDragMinimapDrag {
		m.setCursor(input.CursorGrabbing)
		return
	}
	if m.dragMode == tlDragMinimapResizeLeft || m.dragMode == tlDragMinimapResizeRight ||
		m.dragMode == tlDragSelectLeft || m.dragMode == tlDragSelectRight {
		m.setCursor(input.CursorResizeEW)
		return
	}
	if bands.minimapH > 0 && ly >= bands.minimapY {
		winLeft, winRight := minimapWindowPx(bands.w, vp, len(m.samples))
		if math.Abs(float64(lx-winLeft)) <= timelineMinimapEdgeHitSlop || math.Abs(float64(lx-winRight)) <= timelineMinimapEdgeHitSlop {
			m.setCursor(input.CursorResizeEW)
			return
		}
		if lx >= winLeft && lx <= winRight {
			m.setCursor(input.CursorGrab)
			return
		}
		m.setCursor(input.CursorPointer)
		return
	}
	if m.sel.Active && len(m.samples) > 0 {
		slPx, srPx := selectionRangePx(bands.w, vp, m.sel)
		if math.Abs(float64(lx-slPx)) <= timelineMinimapEdgeHitSlop || math.Abs(float64(lx-srPx)) <= timelineMinimapEdgeHitSlop {
			m.setCursor(input.CursorResizeEW)
			return
		}
	}
	if bands.rulerH > 0 && ly < bands.rulerH {
		if _, _, ok := hitTestTimelineMarker(lx, bands.w, vp, m.opts.Markers); ok {
			m.setCursor(input.CursorPointer)
			return
		}
		if len(m.samples) > 0 {
			m.setCursor(input.CursorCrosshair)
			return
		}
	}
	if len(m.samples) > 0 {
		m.setCursor(input.CursorCrosshair)
		return
	}
	m.setCursor(input.CursorDefault)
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
	if c.Premul()[3] > 0 {
		return c
	}
	return fallback
}

func clampFloat64(v, minVal, maxVal float64) float64 {
	if math.IsNaN(v) {
		return minVal
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}
