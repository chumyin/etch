package widgets

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/uibridge"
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
// inside a single ui.Handle.Draw canvas (zero per-bar ui.Box nodes).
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
			Draw(func(cv *ui.Canvas, bounds geom.RectF) {
				drawStackedBarChart(
					uibridge.CanvasEncoder(cv),
					bounds,
					samples,
					maxVal,
					o.BarGap,
					o.Radius,
					curHover,
					curSelected,
					o.HoverColor,
					o.SelectedColor,
					o.Thresholds,
				)
			})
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

func drawStackedBarChart(
	e *rt.Encoder,
	bounds geom.RectF,
	samples []BarSample,
	maxVal, barGap, radius float32,
	hoveredIdx, selectedIdx int,
	hoverCol, selCol ui.Color,
	thresholds []ThresholdLine,
) {
	if e == nil || bounds.W <= 0 || bounds.H <= 0 {
		return
	}
	w := float32(bounds.W)
	h := float32(bounds.H)
	n := len(samples)

	if n > 0 {
		barW, gap := computeBarGeometry(w, n, barGap)
		stride := barW + gap

		hoverRGBA := hoverCol.Premul()
		if hoverCol.Premul()[3] <= 0 {
			hoverRGBA = ui.RGBA(1, 1, 1, 0.12).Premul()
		}
		selRGBA := selCol.Premul()

		for i := range samples {
			x0 := float32(i) * stride
			colRect := geom.RectF{X: bounds.X + float64(x0), Y: bounds.Y, W: float64(barW), H: float64(h)}
			if i == selectedIdx && selCol.Premul()[3] > 0 {
				e.FillRect(colRect, [4]float32{}, selRGBA, 0, scene.KindRect, scene.BucketUnified)
			}
			if i == hoveredIdx {
				e.FillRect(colRect, [4]float32{}, hoverRGBA, 0, scene.KindRect, scene.BucketUnified)
			}

			segs := samples[i].Segments
			if len(segs) == 0 {
				continue
			}

			topSegIdx := -1
			for j := len(segs) - 1; j >= 0; j-- {
				if segs[j].Value > 0 && segs[j].Color.Premul()[3] > 0 {
					topSegIdx = j
					break
				}
			}

			curY := h
			for j := range segs {
				seg := segs[j]
				if seg.Value <= 0 {
					continue
				}
				segH := (seg.Value / maxVal) * h
				segTop := max(curY-segH, 0)
				drawH := curY - segTop
				if drawH > 0 && seg.Color.Premul()[3] > 0 {
					r := geom.RectF{
						X: bounds.X + float64(x0),
						Y: bounds.Y + float64(segTop),
						W: float64(barW),
						H: float64(drawH),
					}
					var radii [4]float32
					if radius > 0 && j == topSegIdx {
						cr := min(radius, min(barW*0.5, drawH*0.5))
						radii = [4]float32{cr, cr, 0, 0}
					}
					e.FillRect(r, radii, seg.Color.Premul(), 0, scene.KindRect, scene.BucketUnified)
				}
				curY = segTop
				if curY <= 0 {
					break
				}
			}
		}
	}

	for i := range thresholds {
		th := thresholds[i]
		if th.Value < 0 || th.Color.Premul()[3] <= 0 {
			continue
		}
		ty := h - (th.Value/maxVal)*h
		if ty < 0 {
			ty = 0
		} else if ty > h-1 {
			ty = max(h-1, 0)
		}
		e.FillRect(geom.RectF{X: bounds.X, Y: bounds.Y + float64(ty), W: float64(w), H: 1}, [4]float32{}, th.Color.Premul(), 0, scene.KindRect, scene.BucketUnified)
	}
}
