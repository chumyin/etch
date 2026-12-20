package host

import (
	"fmt"
	"math"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/ui"
)

// renderCtlOverlayHints renders temporary, strictly PassThrough animated visual
// cues showing where an external `etch ctl` client is looking or acting on the
// live canvas (reticles, expanding ripples, drag trails, bounding frames,
// viewport capture viewfinder brackets, and a floating HUD toast stack).
func renderCtlOverlayHints(c *ui.Ctx, hints []overlayCtlHintSnap, appVP geom.RectF, scrubActive bool) {
	if c == nil || len(hints) == 0 || appVP.W <= 0 || appVP.H <= 0 {
		return
	}

	// Clip all spatial & HUD hints to the active application viewport so they never
	// bleed over an in-window DevTools drawer.
	ui.Box(c).
		Absolute().
		PassThrough().
		ZOrder(9).
		Pos(float32(appVP.X), float32(appVP.Y)).
		Size(ui.Px(float32(appVP.W)), ui.Px(float32(appVP.H))).
		Clip(ui.ClipRect).
		Body(func() {
			vpW := float32(appVP.W)
			vpH := float32(appVP.H)
			offX := float32(appVP.X)
			offY := float32(appVP.Y)

			// 1. Spatial hints (viewport viewfinder, target rect, point reticle, drag trail).
			for idx, h := range hints {
				alpha := h.enter * h.fade
				if alpha <= 0.01 {
					continue
				}
				key := h.ev.Seq
				if key == 0 {
					key = uint64(idx + 1)
				}
				ui.Key(c, key, func() {
					switch h.ev.HintKind {
					case devtools.CtlHintViewport:
						renderCtlViewportHint(c, h, vpW, vpH, alpha)
					case devtools.CtlHintRect:
						renderCtlRectHint(c, h, offX, offY, vpW, vpH, alpha)
					case devtools.CtlHintPoint:
						renderCtlPointHint(c, h, offX, offY, vpW, vpH, alpha)
					case devtools.CtlHintDrag:
						renderCtlDragHint(c, h, offX, offY, vpW, vpH, alpha)
					}
				})
			}

			// 2. Floating top-right Agent Ctl HUD toast stack (up to 3 newest active messages).
			hudTop := float32(12)
			if scrubActive {
				hudTop = 44
			}
			maxToastW := min(float32(340), max(vpW-24, 140))
			startIdx := max(len(hints)-3, 0)
			ui.Col(c).
				Absolute().
				PassThrough().
				ZOrder(11).
				InsetTop(hudTop).
				InsetRight(12).
				MaxW(ui.Px(maxToastW)).
				Gap(5).
				Cross(ui.AlignEnd).
				Body(func() {
					// Render newest toast on top.
					for i := len(hints) - 1; i >= startIdx; i-- {
						h := hints[i]
						alpha := h.enter * h.fade
						if alpha <= 0.01 {
							continue
						}
						key := h.ev.Seq
						if key == 0 {
							key = uint64(i + 1)
						}
						ui.Key(c, key, func() {
							renderCtlHUDToast(c, h, alpha, maxToastW)
						})
					}
				})
		})
}

func renderCtlViewportHint(c *ui.Ctx, h overlayCtlHintSnap, vpW, vpH, alpha float32) {
	accent := h.ev.Accent()
	// Subtle camera shutter veil flash on capture/screenshot commands.
	if h.ev.Category == devtools.CtlCatCapture && h.flash > 0.01 {
		ui.Box(c).
			Absolute().
			PassThrough().
			Pos(0, 0).
			Size(ui.Px(vpW), ui.Px(vpH)).
			Bg(accent.WithAlpha(0.065 * h.flash))
	}

	// Perimeter pulse border.
	borderAlpha := (0.28 + 0.35*h.flash) * alpha
	ui.Box(c).
		Absolute().
		PassThrough().
		Pos(2, 2).
		Size(ui.Px(max(vpW-4, 1)), ui.Px(max(vpH-4, 1))).
		Radius(6).
		Border(ui.Stroke(1.5, accent.WithAlpha(borderAlpha)))

	// Animated viewfinder corner brackets contracting smoothly inward from 18px -> 8px.
	inset := float32(8) + (1-h.enter)*10
	arm := min(float32(24), min(vpW, vpH)*0.15)
	if arm < 8 {
		arm = 8
	}
	thick := float32(2.25)
	col := accent.WithAlpha(0.92 * alpha)

	// Top-left bracket
	ui.Box(c).Absolute().PassThrough().Pos(inset, inset).Size(ui.Px(arm), ui.Px(thick)).Radius(1).Bg(col)
	ui.Box(c).Absolute().PassThrough().Pos(inset, inset).Size(ui.Px(thick), ui.Px(arm)).Radius(1).Bg(col)
	// Top-right bracket
	rx := max(vpW-inset-arm, 0)
	ui.Box(c).Absolute().PassThrough().Pos(rx, inset).Size(ui.Px(arm), ui.Px(thick)).Radius(1).Bg(col)
	ui.Box(c).Absolute().PassThrough().Pos(max(vpW-inset-thick, 0), inset).Size(ui.Px(thick), ui.Px(arm)).Radius(1).Bg(col)
	// Bottom-left bracket
	by := max(vpH-inset-thick, 0)
	ui.Box(c).Absolute().PassThrough().Pos(inset, by).Size(ui.Px(arm), ui.Px(thick)).Radius(1).Bg(col)
	ui.Box(c).Absolute().PassThrough().Pos(inset, max(vpH-inset-arm, 0)).Size(ui.Px(thick), ui.Px(arm)).Radius(1).Bg(col)
	// Bottom-right bracket
	ui.Box(c).Absolute().PassThrough().Pos(rx, by).Size(ui.Px(arm), ui.Px(thick)).Radius(1).Bg(col)
	ui.Box(c).Absolute().PassThrough().Pos(max(vpW-inset-thick, 0), max(vpH-inset-arm, 0)).Size(ui.Px(thick), ui.Px(arm)).Radius(1).Bg(col)
}

func renderCtlRectHint(c *ui.Ctx, h overlayCtlHintSnap, offX, offY, vpW, vpH, alpha float32) {
	if !h.ev.HasRect || h.ev.Rect.W <= 0 || h.ev.Rect.H <= 0 {
		return
	}
	accent := h.ev.Accent()
	fillCol := h.ev.FillColor()

	// Smoothly settle from +7px outset onto exact target rect bounds.
	outset := (1 - h.enter) * 7
	x := float32(h.ev.Rect.X) - offX - outset
	y := float32(h.ev.Rect.Y) - offY - outset
	w := float32(h.ev.Rect.W) + outset*2
	ht := float32(h.ev.Rect.H) + outset*2

	// Crisp outer contrast halo.
	ui.Box(c).
		Absolute().
		PassThrough().
		Pos(x-1, y-1).
		Size(ui.Px(w+2), ui.Px(ht+2)).
		Radius(6).
		Border(ui.Stroke(1, ui.RGBA(1, 1, 1, 0.36*alpha)))

	// Animated fill + accent stroke.
	fillA := (0.14 + 0.12*h.flash) * alpha
	ui.Box(c).
		Absolute().
		PassThrough().
		Pos(x, y).
		Size(ui.Px(w), ui.Px(ht)).
		Radius(5).
		Bg(fillCol.WithAlpha(fillA)).
		Border(ui.Stroke(1.85, accent.WithAlpha(0.92*alpha)))

	// Floating callout badge pinned neatly near top-left of target rect.
	tagX := clampF32(x, 6, max(vpW-190, 6))
	tagY := y - 22
	if tagY < 6 {
		tagY = min(y+ht+4, max(vpH-24, 6))
	}
	renderCtlSpatialTag(c, h, tagX, tagY, alpha)
}

func renderCtlPointHint(c *ui.Ctx, h overlayCtlHintSnap, offX, offY, vpW, vpH, alpha float32) {
	if !h.ev.HasPoint {
		return
	}
	accent := h.ev.Accent()

	// Optional soft highlight of the target element/primitive rect behind the reticle.
	if h.ev.HasRect && h.ev.Rect.W > 0 && h.ev.Rect.H > 0 {
		rx := float32(h.ev.Rect.X) - offX
		ry := float32(h.ev.Rect.Y) - offY
		rw := float32(h.ev.Rect.W)
		rh := float32(h.ev.Rect.H)
		ui.Box(c).
			Absolute().
			PassThrough().
			Pos(rx, ry).
			Size(ui.Px(rw), ui.Px(rh)).
			Radius(4).
			Bg(h.ev.FillColor().WithAlpha(0.11 * alpha)).
			Border(ui.Stroke(1.25, accent.WithAlpha(0.58*alpha)))
	}

	cx := h.ev.X - offX
	cy := h.ev.Y - offY

	// Expanding radar ripple ring (12px -> 48px).
	rippleD := 12 + h.ripple*36
	rippleAlpha := (1 - h.ripple*0.85) * h.fade * 0.85
	if rippleAlpha > 0.02 {
		ui.Box(c).
			Absolute().
			PassThrough().
			Pos(cx-rippleD*0.5, cy-rippleD*0.5).
			Size(ui.Px(rippleD), ui.Px(rippleD)).
			Radius(rippleD * 0.5).
			Border(ui.Stroke(1.6, accent.WithAlpha(rippleAlpha)))
	}

	// Crisp reticle ring + crosshair ticks + glowing core dot.
	renderReticleAt(c, cx, cy, accent, alpha, h.enter)

	// Floating callout badge beside the point (flips cleanly near viewport edges).
	slideY := (1 - h.enter) * 6
	tagX := cx + 14
	if tagX > vpW-196 {
		tagX = max(cx-186, 6)
	}
	tagY := cy - 11 - slideY
	if tagY < 6 {
		tagY = min(cy+14, max(vpH-24, 6))
	} else if tagY > vpH-24 {
		tagY = max(cy-28, 6)
	}
	renderCtlSpatialTag(c, h, tagX, tagY, alpha)
}

func renderCtlDragHint(c *ui.Ctx, h overlayCtlHintSnap, offX, offY, vpW, vpH, alpha float32) {
	if !h.ev.HasPoint {
		return
	}
	accent := h.ev.Accent()
	x1, y1 := h.ev.X-offX, h.ev.Y-offY
	x2, y2 := x1, y1
	if h.ev.HasPoint2 {
		x2, y2 = h.ev.X2-offX, h.ev.Y2-offY
	}

	// Start anchor ring.
	ui.Box(c).
		Absolute().
		PassThrough().
		Pos(x1-5, y1-5).
		Size(ui.Px(10), ui.Px(10)).
		Radius(5).
		Bg(devtools.ColChrome.WithAlpha(0.88 * alpha)).
		Border(ui.Stroke(1.6, accent.WithAlpha(0.85*alpha)))

	// Animated dotted trajectory from start -> end.
	dx := x2 - x1
	dy := y2 - y1
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	steps := min(max(int(dist/18), 3), 12)
	for i := 1; i < steps; i++ {
		t := float32(i) / float32(steps)
		if t > h.enter {
			continue
		}
		px := x1 + dx*t
		py := y1 + dy*t
		dotA := (0.35 + 0.55*t) * alpha
		ui.Key(c, i, func() {
			ui.Box(c).
				Absolute().
				PassThrough().
				Pos(px-2.25, py-2.25).
				Size(ui.Px(4.5), ui.Px(4.5)).
				Radius(2.25).
				Bg(accent.WithAlpha(dotA))
		})
	}

	// End ripple + reticle.
	rippleD := 12 + h.ripple*34
	rippleAlpha := (1 - h.ripple*0.85) * h.fade * 0.80
	if rippleAlpha > 0.02 {
		ui.Box(c).
			Absolute().
			PassThrough().
			Pos(x2-rippleD*0.5, y2-rippleD*0.5).
			Size(ui.Px(rippleD), ui.Px(rippleD)).
			Radius(rippleD * 0.5).
			Border(ui.Stroke(1.5, accent.WithAlpha(rippleAlpha)))
	}
	renderReticleAt(c, x2, y2, accent, alpha, h.enter)

	tagX := clampF32(x2+14, 6, max(vpW-210, 6))
	tagY := clampF32(y2-11, 6, max(vpH-24, 6))
	renderCtlSpatialTag(c, h, tagX, tagY, alpha)
}

func renderReticleAt(c *ui.Ctx, cx, cy float32, accent ui.Color, alpha, enter float32) {
	ringD := 14 + (1-enter)*6
	// Dark contrast halo for legibility on light backgrounds.
	ui.Box(c).
		Absolute().
		PassThrough().
		Pos(cx-ringD*0.5-1, cy-ringD*0.5-1).
		Size(ui.Px(ringD+2), ui.Px(ringD+2)).
		Radius((ringD + 2) * 0.5).
		Border(ui.Stroke(1.2, devtools.ColWell.WithAlpha(0.70*alpha)))
	// Bright accent ring.
	ui.Box(c).
		Absolute().
		PassThrough().
		Pos(cx-ringD*0.5, cy-ringD*0.5).
		Size(ui.Px(ringD), ui.Px(ringD)).
		Radius(ringD * 0.5).
		Border(ui.Stroke(1.65, accent.WithAlpha(0.95*alpha)))

	// 4 short crosshair ticks.
	tickLen := float32(5)
	tickGap := ringD*0.5 + 1.5
	tickCol := accent.WithAlpha(0.88 * alpha)
	ui.Box(c).Absolute().PassThrough().Pos(cx-0.75, cy-tickGap-tickLen).Size(ui.Px(1.5), ui.Px(tickLen)).Bg(tickCol)
	ui.Box(c).Absolute().PassThrough().Pos(cx-0.75, cy+tickGap).Size(ui.Px(1.5), ui.Px(tickLen)).Bg(tickCol)
	ui.Box(c).Absolute().PassThrough().Pos(cx-tickGap-tickLen, cy-0.75).Size(ui.Px(tickLen), ui.Px(1.5)).Bg(tickCol)
	ui.Box(c).Absolute().PassThrough().Pos(cx+tickGap, cy-0.75).Size(ui.Px(tickLen), ui.Px(1.5)).Bg(tickCol)

	// Center pin dot.
	ui.Box(c).
		Absolute().
		PassThrough().
		Pos(cx-2.5, cy-2.5).
		Size(ui.Px(5), ui.Px(5)).
		Radius(2.5).
		Bg(accent.WithAlpha(alpha)).
		Border(ui.Stroke(1, devtools.ColWell.WithAlpha(0.85*alpha)))
}

func renderCtlSpatialTag(c *ui.Ctx, h overlayCtlHintSnap, x, y, alpha float32) {
	accent := h.ev.Accent()
	text := "ctl " + h.ev.VerbLabel()
	if h.ev.NodeLabel != "" {
		text += " · " + h.ev.NodeLabel
	} else if h.ev.NodeID != 0 {
		text += fmt.Sprintf(" · #%d", h.ev.NodeID)
	}
	ui.Row(c).
		Absolute().
		PassThrough().
		Pos(x, y).
		H(ui.Px(20)).
		MaxW(ui.Px(220)).
		PadXY(6, 0).
		Gap(5).
		Radius(5).
		Bg(devtools.ColChrome.WithAlpha(0.94 * alpha)).
		Border(ui.Stroke(1, accent.WithAlpha(0.72*alpha))).
		Cross(ui.AlignCenter).
		Body(func() {
			ui.Box(c).PassThrough().Size(ui.Px(5.5), ui.Px(5.5)).Radius(2.75).Bg(accent.WithAlpha(alpha))
			ui.Text(c, text, devtools.StyleMonoSmall()).PassThrough().Fg(devtools.ColTextStrong.WithAlpha(alpha)).Truncate(ui.TruncateEnd)
		})
}

func renderCtlHUDToast(c *ui.Ctx, h overlayCtlHintSnap, alpha, maxW float32) {
	accent := h.ev.Accent()
	slideX := (1 - h.enter) * 14
	durTxt := formatCtlDur(h.ev.Duration)
	ui.Row(c).
		PassThrough().
		TranslateX(slideX).
		H(ui.Px(26)).
		MaxW(ui.Px(maxW)).
		PadXY(8, 0).
		Gap(6).
		Radius(8).
		Bg(devtools.ColChrome.WithAlpha(0.94 * alpha)).
		Border(ui.Stroke(1, accent.WithAlpha((0.55+0.35*h.flash)*alpha))).
		Shadow(ui.Shadow{Blur: 12, OffsetY: 3, Color: ui.RGBA(0, 0, 0, 0.34*alpha)}).
		Cross(ui.AlignCenter).
		Access(ui.Access{
			Label:  "ctl " + h.ev.VerbLabel() + " " + h.ev.Summary,
			TestID: fmt.Sprintf("dev-ctl-hud-toast-%d", h.ev.Seq),
		}).
		Body(func() {
			icon.Icon(c, h.ev.IconDef(), icon.IconOpts{
				Size:  12,
				Color: accent.WithAlpha(alpha),
			}).PassThrough()
			ui.Box(c).
				PassThrough().
				H(ui.Px(16)).
				PadXY(4, 0).
				Radius(3).
				Bg(h.ev.FillColor().WithAlpha(0.90 * alpha)).
				Center().
				Body(func() {
					ui.Text(c, h.ev.VerbLabel(), devtools.StyleMonoSmall()).PassThrough().Fg(accent.WithAlpha(alpha)).NoWrap()
				})
			if h.ev.Summary != "" && h.ev.Summary != h.ev.VerbLabel() {
				ui.Text(c, h.ev.Summary, devtools.StyleMonoSmall()).
					PassThrough().
					Shrink(1).
					Fg(devtools.ColTextStrong.WithAlpha(0.95 * alpha)).
					Truncate(ui.TruncateEnd)
			}
			if durTxt != "" {
				ui.Text(c, durTxt, devtools.StyleMonoSmall()).
					PassThrough().
					Fg(devtools.ColTextDim.WithAlpha(0.90 * alpha)).
					NoWrap()
			}
		})
}

func formatCtlDur(d interface{ Microseconds() int64 }) string {
	us := d.Microseconds()
	if us <= 0 {
		return ""
	}
	if us < 1000 {
		return fmt.Sprintf("%dµs", us)
	}
	ms := float64(us) / 1000.0
	if ms < 10 {
		return fmt.Sprintf("%.1fms", ms)
	}
	return fmt.Sprintf("%.0fms", ms)
}

func clampF32(v, lo, hi float32) float32 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
