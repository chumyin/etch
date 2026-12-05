package host

import (
	"fmt"
	"math"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/ui"
)

func (o *Overlay) renderRoot(c *ui.Ctx) {
	snap := o.snap

	// Transparent root container so pill/diff overlay damage bounds remain tight
	// over live application content and only emit primitives when visible.
	c.Key("overlay-root")
	ui.Box(c).Fill().Body(func() {
		if snap.diffActive {
			for i, r := range snap.diffRects {
				if r.Empty() {
					continue
				}
				x := float32(r.Min.X)
				y := float32(r.Min.Y)
				w := float32(r.Dx())
				h := float32(r.Dy())
				// Outer subtle light halo so dark diff outlines stay legible on dark themes.
				c.Key(fmt.Sprintf("diff-halo-%d", i))
				ui.Box(c).
					Float().
					Pos(x-1, y-1).
					Size(ui.Px(w+2), ui.Px(h+2)).
					Radius(6).
					Border(ui.Border{
						Width: 1,
						Color: ui.RGBA(1, 1, 1, 0.59*snap.diffAlpha),
					})
				// Crisp monochrome changed-region outline + faint fill.
				c.Key(fmt.Sprintf("diff-box-%d", i))
				ui.Box(c).
					Float().
					Pos(x, y).
					Size(ui.Px(w), ui.Px(h)).
					Radius(5).
					Bg(ui.RGBA(24.0/255.0, 24.0/255.0, 27.0/255.0, 0.08*snap.diffAlpha)).
					Border(ui.Border{
						Width: 2,
						Color: ui.RGBA(24.0/255.0, 24.0/255.0, 27.0/255.0, 0.82*snap.diffAlpha),
					})
			}
		}

		switch snap.mode {
		case OverlayBuilding:
			c.Key("status-pill")
			o.renderStatusPill(c, snap, false)
		case OverlaySynced:
			c.Key("status-pill")
			o.renderStatusPill(c, snap, true)
		case OverlayError:
			c.Key("error-card")
			o.renderErrorCard(c, snap)
		}
	})
}

func (o *Overlay) renderStatusPill(c *ui.Ctx, snap overlayRenderSnap, synced bool) {
	label := snap.title
	if snap.detail != "" {
		label += " · " + snap.detail
	} else if !synced {
		label += "…"
	}
	if !synced && snap.elapsed >= 150e6 { // 150ms
		label += fmt.Sprintf("  %.1fs", snap.elapsed.Seconds())
	}

	alpha := snap.alpha
	bottomMargin := float32(18)
	if snap.vpH < 80 {
		bottomMargin = 4
	}
	maxPillW := max(snap.vpW-16, 112)

	ui.Col(c).
		Fill().
		Align(ui.AlignEnd, ui.AlignCenter).
		Pad(ui.Edge{Bottom: bottomMargin}).
		Body(func() {
			progressVal := 1.0
			if !synced {
				progressVal = 0
			}
			ui.Row(c).
				MinW(ui.Px(112)).
				MaxW(ui.Px(maxPillW)).
				H(ui.Px(34)).
				Radius(17).
				Align(ui.AlignStart, ui.AlignCenter).
				Pad(ui.PadTRBL(0, 15, 0, 12)).
				Gap(9).
				Bg(ui.RGBA(22.0/255.0, 22.0/255.0, 26.0/255.0, 0.95*alpha)).
				Border(ui.Border{
					Width: 1,
					Color: ui.RGBA(1, 1, 1, 0.15*alpha),
				}).
				Shadow(ui.Shadow{
					Blur:    14,
					OffsetY: 4,
					Color:   ui.RGBA(0, 0, 0, 0.30*alpha),
				}).
				Body(func() {
					control.Progress(c, progressVal, control.ProgressOpts{
						Indeterminate: !synced,
						Label:         label,
					}).
						Size(ui.Px(12), ui.Px(12)).
						Align(ui.AlignCenter, ui.AlignCenter).
						Body(func() {
							if synced {
								ui.Box(c).
									Size(ui.Px(10), ui.Px(10)).
									Radius(5).
									Bg(ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, 0.18*alpha)).
									Align(ui.AlignCenter, ui.AlignCenter).
									Body(func() {
										ui.Box(c).
											Size(ui.Px(5), ui.Px(5)).
											Radius(2.5).
											Bg(ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, 0.96*alpha))
									})
								return
							}
							phase := snap.elapsed.Seconds() * 2.1 * 2 * math.Pi
							const dots = 6
							const orbitR = 4.5
							for i := range dots {
								ang := phase + float64(i)*(2*math.Pi/dots)
								dx := float32(math.Cos(ang)) * orbitR
								dy := float32(math.Sin(ang)) * orbitR
								w := float32(i+1) / dots
								dotA := float32(0.18+0.77*w) * alpha
								r := float32(1.1 + 0.28*w)
								ui.Box(c).
									Float().
									Pos(6+dx-r, 6+dy-r).
									Size(ui.Px(r*2), ui.Px(r*2)).
									Radius(r).
									Bg(ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, dotA))
							}
						})

					ui.Text(c, label, text.Style{
						Family: "system-ui",
						Size:   12,
						Weight: 500,
					}).
						Fg(ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, 0.99*alpha)).
						NoWrap(true).
						Truncate(ui.TruncateEnd)
				})
		})
}

func (o *Overlay) renderErrorCard(c *ui.Ctx, snap overlayRenderSnap) {
	cardW := min(snap.vpW-48, float32(680))
	if cardW < 240 {
		cardW = max(snap.vpW-16, 160)
	}
	cardH := min(snap.vpH-48, float32(380))
	if cardH < 140 {
		cardH = max(snap.vpH-16, 100)
	}

	title := snap.title
	if title == "" {
		title = "Compile Error"
	}
	copyLabel := "Copy Error"
	copyBg := ui.RGBA(35.0/255.0, 39.0/255.0, 54.0/255.0, 0.96)
	copyBorder := ui.RGBA(1, 1, 1, 0.14)
	if snap.copied {
		copyLabel = "Copied"
		copyBg = ui.RGBA(22.0/255.0, 101.0/255.0, 52.0/255.0, 0.90)
		copyBorder = ui.RGBA(74.0/255.0, 222.0/255.0, 128.0/255.0, 0.55)
	}

	// Backdrop scrim blocks clicks to the frozen underlying window.
	ui.Box(c).
		Fill().
		Bg(ui.RGBA(10.0/255.0, 12.0/255.0, 18.0/255.0, 0.77)).
		Align(ui.AlignCenter, ui.AlignCenter).
		OnClick(func(*ui.InputEvent) {}).
		Body(func() {
			ui.Col(c).
				W(ui.Px(cardW)).
				H(ui.Px(cardH)).
				Radius(12).
				PadAll(18).
				Gap(12).
				Bg(ui.RGBA(20.0/255.0, 22.0/255.0, 30.0/255.0, 0.98)).
				Border(ui.Border{
					Width: 1.25,
					Color: ui.RGBA(239.0/255.0, 68.0/255.0, 68.0/255.0, 0.68),
				}).
				Shadow(ui.Shadow{
					Blur:    28,
					OffsetY: 12,
					Color:   ui.RGBA(0, 0, 0, 0.50),
				}).
				OnClick(func(ev *ui.InputEvent) {
					if ev != nil {
						ev.StopPropagation()
					}
				}).
				Body(func() {
					// Header row: status dot + title/subtitle on left, interactive L3 action buttons on right.
					ui.Row(c).
						W(ui.Fill).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Gap(12).
						Body(func() {
							ui.Col(c).
								W(ui.Flex(1)).
								Shrink(1).
								Gap(3).
								Body(func() {
									ui.Row(c).
										Align(ui.AlignStart, ui.AlignCenter).
										Gap(8).
										Body(func() {
											ui.Box(c).
												Size(ui.Px(8), ui.Px(8)).
												Radius(4).
												Bg(ui.Hex(0xEF4444))
											ui.Text(c, "Etch  ·  "+title, text.Style{
												Family: "system-ui",
												Size:   15,
												Weight: 700,
											}).
												Fg(ui.Hex(0xFCA5A5)).
												NoWrap(true).
												Truncate(ui.TruncateEnd)
										})
									ui.Text(c, "Window stayed live — fix and save a file to reload automatically", text.Style{
										Family: "system-ui",
										Size:   11.5,
										Weight: 400,
									}).
										Fg(ui.RGBA(168.0/255.0, 178.0/255.0, 200.0/255.0, 0.94)).
										NoWrap(true).
										Truncate(ui.TruncateEnd)
								})

							ui.Row(c).
								Align(ui.AlignEnd, ui.AlignCenter).
								Gap(8).
								Body(func() {
									control.Button(c, o.triggerCopy, control.ButtonOpts{
										Label:        copyLabel,
										TestID:       "dev-overlay-copy",
										KeyShortcuts: "Mod+C",
									}).
										Radius(7).
										Pad(ui.PadXY(10, 6)).
										Bg(copyBg).
										Border(ui.Border{
											Width: 1,
											Color: copyBorder,
										}).
										Body(func() {
											ui.Text(c, copyLabel, text.Style{
												Family: "system-ui",
												Size:   11.5,
												Weight: 600,
											}).
												Fg(ui.Hex(0xF1F5F9)).
												NoWrap(true)
										})

									control.Button(c, o.triggerDismiss, control.ButtonOpts{
										Label:        "Dismiss",
										TestID:       "dev-overlay-dismiss",
										KeyShortcuts: "Escape",
									}).
										Radius(7).
										Pad(ui.PadXY(10, 6)).
										Bg(ui.RGBA(35.0/255.0, 39.0/255.0, 54.0/255.0, 0.96)).
										Border(ui.Border{
											Width: 1,
											Color: ui.RGBA(1, 1, 1, 0.14),
										}).
										Body(func() {
											ui.Text(c, "Dismiss", text.Style{
												Family: "system-ui",
												Size:   11.5,
												Weight: 600,
											}).
												Fg(ui.Hex(0xE2E8F0)).
												NoWrap(true)
										})
								})
						})

					// Scrollable error diagnostic well.
					ui.Col(c).
						W(ui.Fill).
						H(ui.Flex(1)).
						MinH(ui.Px(48)).
						Radius(8).
						PadAll(12).
						Bg(ui.RGBA(12.0/255.0, 14.0/255.0, 20.0/255.0, 0.94)).
						Border(ui.Border{
							Width: 1,
							Color: ui.RGBA(1, 1, 1, 0.10),
						}).
						Clip(ui.ClipRounded).
						ScrollState(o.errScroll, ui.ScrollOpts{
							Axes: ui.ScrollVertical,
						}).
						Body(func() {
							detail := snap.detail
							if detail == "" {
								detail = title
							}
							ui.Text(c, detail, text.Style{
								Family:     "monospace",
								Size:       12,
								Weight:     400,
								LineHeight: 1.4,
							}).
								W(ui.Fill).
								Fg(ui.RGBA(241.0/255.0, 245.0/255.0, 249.0/255.0, 0.98))
						})

					// Footer hint.
					ui.Row(c).
						W(ui.Fill).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							ui.Text(c, "Press Esc to dismiss overlay  ·  Ctrl+C or [r] in terminal to retry", text.Style{
								Family: "system-ui",
								Size:   11,
								Weight: 500,
							}).
								Fg(ui.RGBA(148.0/255.0, 163.0/255.0, 184.0/255.0, 0.86)).
								NoWrap(true).
								Truncate(ui.TruncateEnd)
						})
				})
		})
}
