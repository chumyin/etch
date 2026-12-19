package main

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

var (
	badgeSVGDoc = svg.MustParse([]byte(`<svg viewBox="0 0 64 64" width="64" height="64">
  <defs>
    <linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#6366F1"/>
      <stop offset="100%" stop-color="#EC4899"/>
    </linearGradient>
  </defs>
  <rect x="4" y="4" width="56" height="56" rx="16" fill="url(#g)"/>
  <circle cx="32" cy="28" r="11" fill="#FFFFFF" fill-opacity="0.92"/>
  <path d="M16 47 C22 38, 42 38, 48 47" stroke="#FFFFFF" stroke-width="5" fill="none" stroke-linecap="round"/>
</svg>`))

	monoIconSVGDoc = svg.MustParse([]byte(`<svg viewBox="0 0 24 24" width="24" height="24">
  <path d="M12 2 L14.9 8.6 L22 9.3 L16.6 14 L18.2 21 L12 17.3 L5.8 21 L7.4 14 L2 9.3 L9.1 8.6 Z" fill="currentColor"/>
</svg>`))
)

type strokePoint struct {
	x, y float32
}

type inkStroke struct {
	color ui.Color
	width float32
	pts   []strokePoint
}

type chartDataset struct {
	name   string
	labels []string
	values []float32
}

var datasets = []chartDataset{
	{
		name:   "Revenue",
		labels: []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun"},
		values: []float32{42, 68, 55, 84, 76, 95},
	},
	{
		name:   "FPS",
		labels: []string{"T0", "T1", "T2", "T3", "T4", "T5"},
		values: []float32{118, 120, 114, 120, 119, 120},
	},
}

var brushColors = []ui.Color{
	ui.Hex(0x6366F1),
	ui.Hex(0x10B981),
	ui.Hex(0xF59E0B),
	ui.Hex(0xEC4899),
	ui.Hex(0x0F172A),
}

// Model holds interactive state for the Canvas, SVG & Procedural Image example.
type Model struct {
	DatasetIdx   *ui.State[int]
	SelectedBar  *ui.State[int]
	BrushColor   *ui.State[ui.Color]
	BrushWidth   *ui.State[float64]
	TintIdx      *ui.State[int]
	PatternMode  *ui.State[int]
	StrokeCount  *ui.State[int]
	Scroll       *ui.ScrollState
	drawing      bool
	strokes      []inkStroke
	procImgCache *procImageSlot
}

type procImageSlot struct {
	res     ui.Resources
	mode    int
	handle  gpu.ImageHandle
	hasInit bool
}

func (s *procImageSlot) Dispose() {
	if s != nil && s.res != nil && s.handle.Valid() {
		s.res.DeleteImage(s.handle)
		s.handle = gpu.ImageHandle{}
	}
}

// NewModel initializes deterministic state for the canvas-svg example.
func NewModel() *Model {
	return &Model{
		DatasetIdx:  ui.NewState(0),
		SelectedBar: ui.NewState(3),
		BrushColor:  ui.NewState(brushColors[0]),
		BrushWidth:  ui.NewState(4.0),
		TintIdx:     ui.NewState(0),
		PatternMode: ui.NewState(0),
		StrokeCount: ui.NewState(0),
		Scroll:      ui.NewScrollState(),
	}
}

// ClearStrokes removes all freehand drawing strokes.
func (m *Model) ClearStrokes() {
	m.strokes = nil
	m.drawing = false
	m.StrokeCount.Set(0)
}

type palette struct {
	bg, card, surface, border, fg, muted, accent ui.Color
}

func themePalette(dark bool) palette {
	if dark {
		return palette{
			bg:      ui.Hex(0x0B1020),
			card:    ui.Hex(0x131A2E),
			surface: ui.Hex(0x1A233D),
			border:  ui.Hex(0x2A365A),
			fg:      ui.Hex(0xF1F5F9),
			muted:   ui.Hex(0x94A3B8),
			accent:  ui.Hex(0x818CF8),
		}
	}
	return palette{
		bg:      ui.Hex(0xF4F6FB),
		card:    ui.Hex(0xFFFFFF),
		surface: ui.Hex(0xF8FAFC),
		border:  ui.Hex(0xDCE2F0),
		fg:      ui.Hex(0x0F172A),
		muted:   ui.Hex(0x64748B),
		accent:  ui.Hex(0x4F46E5),
	}
}

func chipButton(c *ui.Ctx, p palette, testID, label string, active bool, onClick func()) ui.Handle {
	bg, fg, br := p.surface, p.fg, p.border
	if active {
		bg, fg, br = p.accent, ui.Hex(0xFFFFFF), p.accent
	}
	return control.Button(c, onClick, control.ButtonOpts{
		Label:  label,
		TestID: testID,
	}).
		H(ui.Px(28)).
		PadXY(10, 0).
		Center().
		Radius(7).
		Bg(bg).
		Border(ui.Stroke(1, br)).
		Cursor(input.CursorPointer).
		Body(func() {
			ui.Text(c, label).FontSize(12).Weight(600).Fg(fg).NoWrap()
		})
}

func buildProceduralImage(mode, size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		ny := float64(y) / float64(max(size-1, 1))
		for x := range size {
			nx := float64(x) / float64(max(size-1, 1))
			var r, g, b float64
			switch mode {
			case 0: // Concentric wave rings
				d := math.Hypot(nx-0.5, ny-0.5)
				v := 0.5 + 0.5*math.Sin(d*28.0)
				r = 0.15 + 0.65*v*nx
				g = 0.25 + 0.55*v
				b = 0.55 + 0.45*(1-ny)
			case 1: // Diagonal gradient checker
				cx, cy := int(nx*8), int(ny*8)
				check := float64((cx+cy)%2)*0.4 + 0.6
				r = (0.2 + 0.75*nx) * check
				g = (0.2 + 0.65*ny) * check
				b = (0.85 - 0.5*nx) * check
			default: // Harmonic interference mesh
				w := 0.5 + 0.25*math.Sin(nx*18.0)*math.Cos(ny*18.0) + 0.25*math.Sin((nx+ny)*12.0)
				r = 0.9 * w
				g = 0.35 + 0.55*(1-w)
				b = 0.5 + 0.45*math.Sin(nx*6.283)
			}
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(min(max(r*255, 0), 255)),
				G: uint8(min(max(g*255, 0), 255)),
				B: uint8(min(max(b*255, 0), 255)),
				A: 255,
			})
		}
	}
	return img
}

func shapeLabel(ts *text.System, s string, size float32, weight int) *text.Layout {
	if ts == nil {
		return nil
	}
	return ts.Shape(text.Params{
		Text: s,
		Style: text.Style{
			Size:   size,
			Weight: weight,
		},
	})
}

func drawChart(cv *ui.Canvas, rect geom.RectF, ts *text.System, ds chartDataset, selected int, p palette) {
	w, h := float32(rect.W), float32(rect.H)
	if w <= 40 || h <= 40 {
		return
	}
	cv.PushTranslate(float32(rect.X), float32(rect.Y))
	defer cv.PopTransform()

	// Rounded card clip with subtle linear gradient backdrop.
	localRect := geom.RectF{W: float64(w), H: float64(h)}
	cv.PushRoundedClip(localRect, [4]float32{10, 10, 10, 10})
	defer cv.PopClip()

	cv.FillBrush(localRect, [4]float32{10, 10, 10, 10}, ui.LinearGradient(180,
		ui.ColorStop(0, p.surface),
		ui.ColorStop(1, p.card),
	))

	padL, padR, padT, padB := float32(18), float32(18), float32(28), float32(34)
	plotW := w - padL - padR
	plotH := h - padT - padB

	// Gridlines
	maxVal := float32(120)
	for _, v := range ds.values {
		if v > maxVal {
			maxVal = v * 1.1
		}
	}
	for i := range 4 {
		y := padT + plotH*float32(i)/3.0
		cv.Line([2]float32{padL, y}, [2]float32{padL + plotW, y}, 1, p.border)
	}

	n := len(ds.values)
	stepX := plotW / float32(n)
	barW := min(stepX*0.56, 36)

	var linePB svg.PathBuilder
	var areaPB svg.PathBuilder
	for i, val := range ds.values {
		cx := padL + stepX*(float32(i)+0.5)
		frac := min(max(val/maxVal, 0), 1)
		bh := max(frac*plotH, 4)
		bx := cx - barW*0.5
		by := padT + plotH - bh

		// Bar gradient fill
		barBrush := ui.LinearGradient(180,
			ui.ColorStop(0, ui.Hex(0x818CF8)),
			ui.ColorStop(1, ui.Hex(0x4F46E5)),
		)
		if i == selected {
			barBrush = ui.LinearGradient(180,
				ui.ColorStop(0, ui.Hex(0xF472B6)),
				ui.ColorStop(1, ui.Hex(0xEC4899)),
			)
		}
		cv.FillBrush(geom.RectF{X: float64(bx), Y: float64(by), W: float64(barW), H: float64(bh)}, [4]float32{6, 6, 2, 2}, barBrush)

		if i == 0 {
			linePB.MoveTo(cx, by)
			areaPB.MoveTo(cx, padT+plotH)
			areaPB.LineTo(cx, by)
		} else {
			linePB.LineTo(cx, by)
			areaPB.LineTo(cx, by)
		}
		if i == n-1 {
			areaPB.LineTo(cx, padT+plotH)
			areaPB.Close()
		}

		// X-axis label
		if lay := shapeLabel(ts, ds.labels[i], 11, 500); lay != nil {
			cv.DrawText(cx-lay.Width*0.5, padT+plotH+10, lay, p.muted)
		}
	}

	// Translucent sparkline area + stroked trend line using svg.PathBuilder.
	cv.FillPathBrush(areaPB.Build(), svg.FillNonZero, ui.LinearGradient(180,
		ui.ColorStop(0, ui.HexA(0x10B98144)),
		ui.ColorStop(1, ui.HexA(0x10B98105)),
	))
	cv.StrokePath(linePB.Build(), svg.StrokeStyle{
		Width: 2.2,
		Cap:   svg.CapRound,
		Join:  svg.JoinRound,
	}, ui.Hex(0x10B981))

	// Data node dots and selected value callout.
	for i, val := range ds.values {
		cx := padL + stepX*(float32(i)+0.5)
		cy := padT + plotH*(1-min(max(val/maxVal, 0), 1))
		col := ui.Hex(0x10B981)
		r := float32(3.5)
		if i == selected {
			col = ui.Hex(0xEC4899)
			r = 5.5
			if lay := shapeLabel(ts, fmt.Sprintf("%s: %.0f", ds.labels[i], val), 11, 700); lay != nil {
				pillW := lay.Width + 14
				px := min(max(cx-pillW*0.5, 6), w-pillW-6)
				py := max(cy-28, 4)
				cv.FillRoundedRect(geom.RectF{X: float64(px), Y: float64(py), W: float64(pillW), H: 20}, [4]float32{6, 6, 6, 6}, col)
				cv.DrawText(px+7, py+3, lay, ui.Hex(0xFFFFFF))
			}
		}
		cv.FillCircle(cx, cy, r, col)
		cv.FillCircle(cx, cy, r*0.45, ui.Hex(0xFFFFFF))
	}

	// Decorative rotated vector emblem showcasing Canvas transforms + RadialGradient.
	cv.PushTranslate(w-32, 24)
	cv.PushRotate(0.45)
	cv.FillBrush(geom.RectF{X: -12, Y: -12, W: 24, H: 24}, [4]float32{6, 6, 6, 6}, ui.RadialGradient(0.35, 0.35, 0, 0.75,
		ui.ColorStop(0, ui.HexA(0xFBBF24CC)),
		ui.ColorStop(1, ui.HexA(0xF9731640)),
	))
	cv.PopTransform()
	cv.PopTransform()

	// Embedded SVG drawn directly on Canvas.
	cv.DrawSVG(badgeSVGDoc, geom.RectF{X: 10, Y: 6, W: 18, H: 18})
}

func drawFreehand(cv *ui.Canvas, rect geom.RectF, strokes []inkStroke, p palette) {
	w, h := float32(rect.W), float32(rect.H)
	if w <= 0 || h <= 0 {
		return
	}
	cv.PushTranslate(float32(rect.X), float32(rect.Y))
	defer cv.PopTransform()

	localRect := geom.RectF{W: float64(w), H: float64(h)}
	cv.PushRoundedClip(localRect, [4]float32{10, 10, 10, 10})
	defer cv.PopClip()

	cv.FillRoundedRect(localRect, [4]float32{10, 10, 10, 10}, p.surface)

	// Subtle dot grid
	for y := float32(20); y < h; y += 20 {
		for x := float32(20); x < w; x += 20 {
			cv.FillCircle(x, y, 1.0, p.border)
		}
	}

	for _, st := range strokes {
		if len(st.pts) == 0 {
			continue
		}
		if len(st.pts) == 1 {
			cv.FillCircle(st.pts[0].x, st.pts[0].y, st.width*0.5, st.color)
			continue
		}
		var pb svg.PathBuilder
		pb.MoveTo(st.pts[0].x, st.pts[0].y)
		for i := 1; i < len(st.pts); i++ {
			midX := (st.pts[i-1].x + st.pts[i].x) * 0.5
			midY := (st.pts[i-1].y + st.pts[i].y) * 0.5
			pb.QuadTo(st.pts[i-1].x, st.pts[i-1].y, midX, midY)
		}
		last := st.pts[len(st.pts)-1]
		pb.LineTo(last.x, last.y)
		cv.StrokePath(pb.Build(), svg.StrokeStyle{
			Width: st.width,
			Cap:   svg.CapRound,
			Join:  svg.JoinRound,
		}, st.color)
	}
}

// Root builds the Canvas, SVG & Procedural Image showcase UI.
func Root(c *ui.Ctx, m *Model) {
	if m == nil {
		m = ui.Use(c, NewModel)
	}
	p := themePalette(c.Env().Dark)
	dsIdx := m.DatasetIdx.Get(c) % len(datasets)
	ds := datasets[dsIdx]
	selectedBar := m.SelectedBar.Get(c)
	brushCol := m.BrushColor.Get(c)
	brushW := m.BrushWidth.Get(c)
	tintIdx := m.TintIdx.Get(c)
	patternMode := m.PatternMode.Get(c)
	strokeCount := m.StrokeCount.Get(c)

	tintColors := []ui.Color{
		ui.Hex(0x6366F1),
		ui.Hex(0x10B981),
		ui.Hex(0xF59E0B),
		ui.Hex(0xEC4899),
	}
	activeTint := tintColors[tintIdx%len(tintColors)]

	// Upload procedural image cleanly inside a disposable slot.
	slot := ui.Use(c, func() *procImageSlot { return &procImageSlot{} })
	if !slot.hasInit || slot.mode != patternMode {
		slot.Dispose()
		slot.mode = patternMode
		slot.hasInit = true
		slot.res = c.Resources()
		if slot.res != nil {
			if imgH, err := slot.res.UploadImage(buildProceduralImage(patternMode, 128)); err == nil {
				slot.handle = imgH
			}
		}
	}

	ts := c.TextSystem()

	ui.Col(c).Fill().Bg(p.bg).Scroll(ui.ScrollOpts{State: m.Scroll}).Body(func() {
		ui.Col(c).W(ui.Fill).PadAll(20).Gap(16).Body(func() {
			// Header
			ui.Row(c).W(ui.Fill).Justify(ui.AlignSpaceBetween).Cross(ui.AlignCenter).Gap(12).Body(func() {
				ui.Col(c).Gap(2).Body(func() {
					ui.Text(c, "Canvas, SVG & Procedural Images").FontSize(22).Weight(700).Fg(p.fg)
					ui.Text(c, "Retained ui.Canvas charts, freehand pointer drawing, crisp gfx/svg tinting, and uploaded ui.Image textures.").
						FontSize(13).Fg(p.muted)
				})
				ui.SVG(c, badgeSVGDoc, ui.SVGOpts{Width: 36, Height: 36, Alt: "Etch Badge"})
			})

			// Interactive Chart Card
			ui.Col(c).W(ui.Fill).Bg(p.card).Radius(14).PadAll(16).Gap(12).Border(ui.Stroke(1, p.border)).Body(func() {
				ui.Row(c).W(ui.Fill).Justify(ui.AlignSpaceBetween).Cross(ui.AlignCenter).Gap(8).Body(func() {
					ui.Col(c).Gap(2).Body(func() {
						ui.Text(c, "Interactive Bar + Sparkline Chart").FontSize(15).Weight(700).Fg(p.fg)
						ui.Text(c, "Click any bar column to inspect its exact value.").FontSize(12).Fg(p.muted)
					})
					ui.Row(c).Gap(6).Body(func() {
						for i, d := range datasets {
							i := i
							chipButton(c, p, "dataset-"+d.name, d.name, i == dsIdx, func() {
								m.DatasetIdx.Set(i)
							})
						}
					})
				})

				var chartW float32 = 760
				ui.Box(c).W(ui.Fill).H(ui.Px(190)).Radius(10).Border(ui.Stroke(1, p.border)).
					TestID("chart-canvas").
					OnLayout(func(bounds, _ geom.RectF) {
						chartW = float32(bounds.W)
					}).
					OnPointerDown(func(ev *ui.InputEvent) {
						padL, padR := float32(18), float32(18)
						plotW := max(chartW-padL-padR, 1)
						idx := int(((ev.LocalX - padL) / plotW) * float32(len(ds.values)))
						idx = min(max(idx, 0), len(ds.values)-1)
						m.SelectedBar.Set(idx)
					}).
					Cursor(input.CursorPointer).
					Draw(func(cv *ui.Canvas, rect geom.RectF) {
						drawChart(cv, rect, ts, ds, selectedBar, p)
					})
			})

			// Bottom split: Freehand Drawing Pad + SVG & Procedural Image showcase
			ui.Row(c).W(ui.Fill).Gap(16).Cross(ui.AlignStart).Body(func() {
				// Freehand Drawing Pad
				ui.Col(c).W(ui.Flex(1.25)).Bg(p.card).Radius(14).PadAll(16).Gap(10).Border(ui.Stroke(1, p.border)).Body(func() {
					ui.Row(c).W(ui.Fill).Justify(ui.AlignSpaceBetween).Cross(ui.AlignCenter).Body(func() {
						ui.Col(c).Gap(2).Body(func() {
							ui.Text(c, "Freehand Drawing Pad").FontSize(15).Weight(700).Fg(p.fg)
							ui.Text(c, fmt.Sprintf("%d stroke(s) captured via pointer events", strokeCount)).
								FontSize(12).Fg(p.muted).TestID("stroke-count")
						})
						chipButton(c, p, "clear-canvas", "Clear", false, func() {
							m.ClearStrokes()
						})
					})

					// Swatches + width toggle
					ui.Row(c).W(ui.Fill).Justify(ui.AlignSpaceBetween).Cross(ui.AlignCenter).Gap(8).Body(func() {
						ui.Row(c).Gap(6).Body(func() {
							for i, col := range brushColors {
								col := col
								br := p.border
								if col == brushCol {
									br = p.fg
								}
								ui.Box(c).Size(ui.Px(22), ui.Px(22)).Radius(11).Bg(col).
									Border(ui.Stroke(2, br)).
									Cursor(input.CursorPointer).
									TestID(fmt.Sprintf("swatch-%d", i)).
									OnClick(func(*ui.InputEvent) { m.BrushColor.Set(col) })
							}
						})
						ui.Row(c).Gap(4).Body(func() {
							for _, w := range []float64{2, 4, 8} {
								w := w
								chipButton(c, p, fmt.Sprintf("width-%.0f", w), fmt.Sprintf("%.0fpx", w), brushW == w, func() {
									m.BrushWidth.Set(w)
								})
							}
						})
					})

					ui.Box(c).W(ui.Fill).H(ui.Px(190)).Radius(10).Border(ui.Stroke(1, p.border)).
						Cursor(input.CursorCrosshair).
						TestID("draw-pad").
						Input(ui.Input{
							OnPointerDown: func(ev *ui.InputEvent) {
								ev.SetCapture()
								m.drawing = true
								m.strokes = append(m.strokes, inkStroke{
									color: brushCol,
									width: float32(brushW),
									pts:   []strokePoint{{x: ev.LocalX, y: ev.LocalY}},
								})
								m.StrokeCount.Set(len(m.strokes))
							},
							OnPointerMove: func(ev *ui.InputEvent) {
								if !m.drawing || len(m.strokes) == 0 {
									return
								}
								s := &m.strokes[len(m.strokes)-1]
								s.pts = append(s.pts, strokePoint{x: ev.LocalX, y: ev.LocalY})
								m.StrokeCount.Set(len(m.strokes))
							},
							OnPointerUp: func(ev *ui.InputEvent) {
								if m.drawing {
									m.drawing = false
									ev.ReleaseCapture()
								}
							},
							OnPointerCancel: func(ev *ui.InputEvent) {
								m.drawing = false
								ev.ReleaseCapture()
							},
						}).
						Draw(func(cv *ui.Canvas, rect geom.RectF) {
							drawFreehand(cv, rect, m.strokes, p)
						})
				})

				// SVG Scaling/Tinting & Procedural Image Card
				ui.Col(c).W(ui.Flex(1)).Bg(p.card).Radius(14).PadAll(16).Gap(12).Border(ui.Stroke(1, p.border)).Body(func() {
					ui.Text(c, "gfx/svg Scaling & Tinting").FontSize(15).Weight(700).Fg(p.fg)
					ui.Row(c).W(ui.Fill).Justify(ui.AlignSpaceBetween).Cross(ui.AlignEnd).PadXY(8, 6).Radius(10).Bg(p.surface).Body(func() {
						ui.SVG(c, monoIconSVGDoc, ui.SVGOpts{Width: 22, Height: 22, CurrentColor: activeTint, Alt: "Star 22px"})
						ui.SVG(c, monoIconSVGDoc, ui.SVGOpts{Width: 38, Height: 38, CurrentColor: activeTint, Alt: "Star 38px"})
						ui.SVG(c, monoIconSVGDoc, ui.SVGOpts{Width: 56, Height: 56, Tint: activeTint, Alt: "Star 56px"})
						ui.SVG(c, badgeSVGDoc, ui.SVGOpts{Width: 56, Height: 56, Alt: "Color Badge"})
					})
					ui.Row(c).Gap(6).Body(func() {
						for i, label := range []string{"Indigo", "Emerald", "Amber", "Pink"} {
							i := i
							chipButton(c, p, fmt.Sprintf("tint-%d", i), label, tintIdx == i, func() {
								m.TintIdx.Set(i)
							})
						}
					})

					ui.Row(c).W(ui.Fill).Justify(ui.AlignSpaceBetween).Cross(ui.AlignCenter).Body(func() {
						ui.Text(c, "Procedural ui.Image").FontSize(14).Weight(700).Fg(p.fg)
						chipButton(c, p, "next-pattern", "Next Pattern", false, func() {
							m.PatternMode.Update(func(v *int) { *v = (*v + 1) % 3 })
						})
					})
					ui.Row(c).W(ui.Fill).Gap(10).Cross(ui.AlignCenter).Body(func() {
						if slot.handle.Valid() {
							ui.Image(c, slot.handle, ui.ImageOpts{
								Width:  88,
								Height: 88,
								Radius: 12,
								Fit:    ui.ImageFitCover,
								Alt:    "Procedural Texture",
							})
						}
						ui.Col(c).W(ui.Flex(1)).Gap(4).Body(func() {
							names := []string{"Wave Rings", "Gradient Checker", "Harmonic Mesh"}
							ui.Text(c, names[patternMode%len(names)]).FontSize(13).Weight(600).Fg(p.fg).TestID("pattern-name")
							ui.Text(c, "128x128 RGBA generated in Go and uploaded via c.UploadImage.").
								FontSize(12).Fg(p.muted)
						})
					})
				})
			})
		})
	})
}
