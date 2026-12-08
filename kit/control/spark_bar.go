package control

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// BarSegment represents one stacked slice inside a BarSample column.
type BarSegment struct {
	Value float32
	Color ui.Color
	Label string
}

// BarSample represents one vertical stacked bar in a StackedBarChart.
type BarSample struct {
	ID       uint64
	Label    string
	Segments []BarSegment
}

// ThresholdLine draws a horizontal reference line across a StackedBarChart.
type ThresholdLine struct {
	Value float32
	Color ui.Color
	Label string
}

// StackedBarChartOpts configures a GPU-retained single-canvas StackedBarChart.
type StackedBarChartOpts struct {
	MaxValue      float32
	BarGap        float32
	Radius        float32
	SelectedIndex int
	SelectedColor ui.Color
	HoverColor    ui.Color
	Thresholds    []ThresholdLine
	Label         string
	TestID        string
	OnHover       func(idx int)
	OnSelect      func(idx int)
}

// StackedBarChartParts exposes the single retained Canvas handle and live
// hover/selection/scale state for a StackedBarChart.
type StackedBarChartParts struct {
	Canvas        ui.Handle
	HoveredIndex  int
	SelectedIndex int
	MaxValue      float32
}

type stackedBarMem struct {
	bounds          geom.RectF
	hasBounds       bool
	hoveredIdx      int
	selectedIdx     int
	lastOptSelected int
	maxVal          float32
	samples         []BarSample
	opts            StackedBarChartOpts
	rev             *ui.State[uint64]
}

// StackedBarChart renders a high-density interactive stacked bar histogram
func StackedBarChart(
	c *ui.Ctx,
	samples []BarSample,
	render func(c *ui.Ctx, parts StackedBarChartParts),
	opts ...StackedBarChartOpts,
) {
	if render == nil {
		return
	}
	var o StackedBarChartOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	ui.Boundary(c, func(c *ui.Ctx) {
		mem := ui.Use(c, func() *stackedBarMem {
			return &stackedBarMem{
				hoveredIdx:      -1,
				selectedIdx:     o.SelectedIndex,
				lastOptSelected: o.SelectedIndex,
				rev:             ui.NewState(uint64(0)),
			}
		})
		_ = mem.rev.Get(c)

		if o.SelectedIndex != mem.lastOptSelected {
			mem.lastOptSelected = o.SelectedIndex
			mem.selectedIdx = o.SelectedIndex
		}

		n := len(samples)
		if mem.hoveredIdx >= n {
			mem.hoveredIdx = -1
		}
		resolvedSelected := mem.selectedIdx
		if resolvedSelected < 0 || resolvedSelected >= n {
			resolvedSelected = -1
		}

		maxVal := resolveChartMaxValue(samples, o.Thresholds, o.MaxValue)
		mem.samples = samples
		mem.opts = o
		mem.maxVal = maxVal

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

		hitFromEvent := func(ev *ui.InputEvent) int {
			if ev == nil || !mem.hasBounds {
				return -1
			}
			return hitTestBar(mem.bounds, ev.WindowX, ev.WindowY, len(mem.samples), mem.opts.BarGap)
		}

		label := o.Label
		if label == "" {
			label = "Stacked bar chart"
		}

		curHover := mem.hoveredIdx
		curSelected := resolvedSelected

		canvas := ui.Box(c).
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
			}).
			Input(ui.Input{
				Opaque: true,
				OnPointerHover: func(entered bool, ev *ui.InputEvent) {
					if !entered {
						setHovered(-1)
						return
					}
					if idx := hitFromEvent(ev); idx >= 0 {
						setHovered(idx)
					}
				},
				OnPointerMove: func(ev *ui.InputEvent) {
					setHovered(hitFromEvent(ev))
				},
				OnClick: func(ev *ui.InputEvent) {
					idx := hitFromEvent(ev)
					if idx < 0 {
						idx = mem.hoveredIdx
					}
					if idx >= 0 {
						setSelected(idx)
					}
				},
			}).
			OnKeyDown(func(ev *ui.InputEvent) {
				if ev == nil || len(mem.samples) == 0 {
					return
				}
				cur := mem.selectedIdx
				switch ev.Key {
				case input.KeyLeft:
					if cur <= 0 {
						setSelected(0)
					} else {
						setSelected(cur - 1)
					}
					ev.StopPropagation()
				case input.KeyRight:
					if cur < 0 {
						setSelected(0)
					} else if cur+1 < len(mem.samples) {
						setSelected(cur + 1)
					}
					ev.StopPropagation()
				case input.KeyHome:
					setSelected(0)
					ev.StopPropagation()
				case input.KeyEnd:
					setSelected(len(mem.samples) - 1)
					ev.StopPropagation()
				}
			}).
		if n > 0 {
			canvas = canvas.Cursor(input.CursorPointer)
		}

		render(c, StackedBarChartParts{
			Canvas:        canvas,
			HoveredIndex:  curHover,
			SelectedIndex: curSelected,
			MaxValue:      maxVal,
		})
	})
}

func resolveChartMaxValue(samples []BarSample, thresholds []ThresholdLine, override float32) float32 {
	if override > 0 {
		return override
	}
	var maxVal float32
	for i := range samples {
		var sum float32
		for j := range samples[i].Segments {
			v := samples[i].Segments[j].Value
			if v > 0 {
				sum += v
			}
		}
		if sum > maxVal {
			maxVal = sum
		}
	}
	for i := range thresholds {
		if thresholds[i].Value > maxVal {
			maxVal = thresholds[i].Value
		}
	}
	if maxVal <= 0 {
		return 1
	}
	return maxVal
}

func computeBarGeometry(width float32, count int, barGap float32) (barW, gap float32) {
	if count <= 0 || width <= 0 {
		return 0, 0
	}
	gap = max(barGap, 0)
	barW = (width - gap*float32(count-1)) / float32(count)
	if barW <= 0 {
		if count > 1 {
			gap = (width / float32(count)) * 0.25
			barW = (width - gap*float32(count-1)) / float32(count)
		} else {
			gap = 0
			barW = width
		}
	}
	return barW, gap
}

func hitTestBar(bounds geom.RectF, wx, wy float32, count int, barGap float32) int {
	if count <= 0 || bounds.W <= 0 || bounds.H <= 0 {
		return -1
	}
	lx := wx - float32(bounds.X)
	ly := wy - float32(bounds.Y)
	if lx < 0 || lx > float32(bounds.W) || ly < 0 || ly > float32(bounds.H) {
		return -1
	}
	barW, gap := computeBarGeometry(float32(bounds.W), count, barGap)
	stride := barW + gap
	if stride <= 0 {
		return -1
	}
	idx := int(lx / stride)
	if idx < 0 {
		return 0
	}
	if idx >= count {
		return count - 1
	}
	return idx
}

