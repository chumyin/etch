package host

import (
	"fmt"
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/kit/control"
	kitoverlay "github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/ui"
)

func (o *Overlay) renderStatusPill(c *ui.Ctx, snap overlayRenderSnap) {
	isBuilding := snap.mode == OverlayBuilding
	isSynced := snap.mode == OverlaySynced
	isIdle := !isBuilding && !isSynced

	label := snap.title
	if snap.alwaysShowPill {
		if isIdle {
			label = "Live"
		} else {
			if isSynced {
				label = "Synced"
			}
			if snap.detail != "" {
				label += " · " + snap.detail
			} else if isBuilding {
				label += "…"
			}
			if isBuilding && snap.elapsed >= 150e6 { // 150ms
				label += fmt.Sprintf("  %.1fs", snap.elapsed.Seconds())
			}
		}
	} else {
		if isIdle {
			label = "Live"
		} else {
			if snap.detail != "" {
				label += " · " + snap.detail
			} else if isBuilding {
				label += "…"
			}
			if isBuilding && snap.elapsed >= 150e6 { // 150ms
				label += fmt.Sprintf("  %.1fs", snap.elapsed.Seconds())
			}
		}
	}

	const (
		pillRailSize float32 = 36
		pillRadius   float32 = 18
	)

	edgeMargin := float32(18)
	if snap.vpH < 80 {
		edgeMargin = 4
	}
	alpha := snap.alpha
	pillSpring := motion.SpringSpec{
		Stiffness:    320,
		Damping:      36,
		Mass:         1,
		RetargetMode: motion.RetargetPreserveVelocity,
	}.ForDIP()

	kitoverlay.EdgeDock(c, o.dockState, func(c *ui.Ctx, d kitoverlay.EdgeDockParts) {
		rowLen := ui.Use(c, func() *ui.State[float32] {
			return ui.NewState[float32](0)
		})

		maxPillLen := max(snap.vpW-edgeMargin*2, 112)
		if d.Vertical {
			maxPillLen = max(snap.vpH-edgeMargin*2, 112)
		}

		bg := ui.RGBA(22.0/255.0, 22.0/255.0, 26.0/255.0, 0.95*alpha)
		if d.Dragging {
			bg = ui.RGBA(30.0/255.0, 30.0/255.0, 36.0/255.0, 0.98*alpha)
		} else if d.Hovering {
			bg = ui.RGBA(27.0/255.0, 27.0/255.0, 32.0/255.0, 0.96*alpha)
		}
		borderA := float32(0.15)
		if d.Dragging || d.Hovering {
			borderA = 0.28
		}
		sh := ui.Shadow{
			Blur:    14,
			OffsetY: 4,
			Color:   ui.RGBA(0, 0, 0, 0.30*alpha),
		}
		if d.Dragging {
			sh = ui.Shadow{
				Blur:    20,
				OffsetY: 8,
				Color:   ui.RGBA(0, 0, 0, 0.40*alpha),
			}
		}

		renderPillRow := func() {
			if !snap.alwaysShowPill {
				textA := float32(0.88)
				if !isIdle {
					textA = 0.99
				}
				row := ui.Row(c).
					MaxW(ui.Px(maxPillLen)).
					H(ui.Px(pillRailSize)).
					Align(ui.AlignStart, ui.AlignCenter).
					Pad(ui.PadTRBL(0, 14, 0, 12)).
					Gap(8).
					OnLayout(func(b, _ geom.RectF) {
						if bw := float32(math.Round(b.W*2) / 2); bw > 0 {
							rowLen.Set(bw)
						}
					})
				if !isIdle {
					row = row.MinW(ui.Px(112))
				}
				row.Body(func() {
					c.Key("pill-grip")
					renderPillGrip(c, alpha, d.Dragging || d.Hovering)
					c.Key("pill-status")
					renderPillStatusDot(c, snap, label, isBuilding, isSynced, alpha)
					c.Key("pill-label")
					ui.Text(c, label, text.Style{
						Family: "system-ui",
						Size:   12,
						Weight: 500,
					}).
						Fg(ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, textA*alpha)).
						NoWrap(true).
						Truncate(ui.TruncateEnd)
				})
				return
			}

			// Pill 2.0: Segmented Optical Instrument Pill.
			row := ui.Row(c).
				MaxW(ui.Px(maxPillLen)).
				H(ui.Px(pillRailSize)).
				Align(ui.AlignStart, ui.AlignCenter).
				Pad(ui.PadTRBL(0, 8, 0, 8)).
				Gap(6).
				OnLayout(func(b, _ geom.RectF) {
					if bw := float32(math.Round(b.W*2) / 2); bw > 0 {
						rowLen.Set(bw)
					}
				})
			if !isIdle {
				row = row.MinW(ui.Px(132))
			}
			row.Body(func() {
				c.Key("pill-grip")
				renderPillGrip(c, alpha, d.Dragging || d.Hovering)

				// 1. Etch Badge (EtchMark + status dot inside clickable chip -> ToggleDevTools).
				badgeAccent := devtools.ColEmerald
				if isBuilding {
					badgeAccent = devtools.ColAmber
				} else if snap.devToolsOpen || isSynced {
					badgeAccent = devtools.ColIce
				} else if snap.jankCount > 0 || snap.warnCount > 0 {
					badgeAccent = devtools.ColCoral
				}
				badgeBg := devtools.ColChrome
				badgeBorder := devtools.ColHairline
				if snap.devToolsOpen {
					badgeBg = devtools.ColIceSoft
					badgeBorder = devtools.ColIce.WithAlpha(0.55)
				}
				c.Key("pill-etch-badge")
				control.Button(c, func() {
					if !d.Dragging {
						o.triggerToggleDevTools()
					}
				}, control.ButtonOpts{
					Label:         "Toggle Etch DevTools",
					TestID:        "dev-pill-etch-badge",
					PreserveFocus: true,
				}).
					Shrink(0).
					H(ui.Px(24)).
					Pad(ui.PadXY(5, 0)).
					Gap(4).
					Radius(12).
					Bg(badgeBg).
					Border(ui.Border{Width: 1, Color: badgeBorder}).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						c.Key("badge-mark")
						devtools.RenderEtchMark(c, 15, badgeAccent)
						c.Key("badge-dot")
						renderPillStatusDot(c, snap, label, isBuilding, isSynced, alpha)
					})

				// 2. Messages (elastic capsule, clickable button when jank/warning indicator active).
				hasDiag := isIdle && (snap.jankCount > 0 || snap.warnCount > 0)
				msgText := label
				msgFg := devtools.ColText.WithAlpha(0.90 * alpha)
				if !isIdle {
					msgFg = devtools.ColText.WithAlpha(0.99 * alpha)
				}
				if hasDiag {
					switch {
					case snap.jankCount > 0 && snap.warnCount > 0:
						msgText = fmt.Sprintf("Jank %d · !%d", snap.jankCount, snap.warnCount)
						msgFg = devtools.ColCoral
					case snap.jankCount > 0:
						msgText = fmt.Sprintf("Jank %d", snap.jankCount)
						msgFg = devtools.ColCoral
					default:
						msgText = fmt.Sprintf("Warn %d", snap.warnCount)
						msgFg = devtools.ColAmber
					}
				}
				msgBody := func() {
					c.Key("pill-label")
					ui.Text(c, msgText, devtools.StyleLabel()).
						Fg(msgFg).
						NoWrap(true).
						Truncate(ui.TruncateEnd)
				}
				if hasDiag {
					diagBg := devtools.ColAmberFill
					diagBorder := devtools.ColAmber.WithAlpha(0.45)
					if snap.jankCount > 0 {
						diagBg = devtools.ColCoralFill
						diagBorder = devtools.ColCoral.WithAlpha(0.55)
					}
					c.Key("pill-messages-diag")
					control.Button(c, func() {
						if !d.Dragging {
							o.triggerOpenWarn()
						}
					}, control.ButtonOpts{
						Label:         "Open diagnostics",
						TestID:        "dev-pill-diag-btn",
						PreserveFocus: true,
					}).
						Shrink(1).
						H(ui.Px(24)).
						Pad(ui.PadXY(6, 0)).
						Radius(10).
						Bg(diagBg).
						Border(ui.Border{Width: 1, Color: diagBorder}).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(msgBody)
				} else {
					c.Key("pill-messages")
					ui.Row(c).
						H(ui.Px(24)).
						Pad(ui.PadXY(4, 0)).
						Align(ui.AlignStart, ui.AlignCenter).
						Shrink(1).
						Body(msgBody)
				}

				// 3. Picker Toggle (crisp 14x14 pure-geometry vector crosshair reticle).
				pickBg := devtools.ColChrome
				pickBorder := devtools.ColHairline
				reticleCol := paint.Color{R: devtools.ColTextMuted.R, G: devtools.ColTextMuted.G, B: devtools.ColTextMuted.B, A: 0.9 * alpha}
				if snap.pickerActive {
					pickBg = devtools.ColIceSoft
					pickBorder = devtools.ColIce
					reticleCol = paint.Color{R: devtools.ColIce.R, G: devtools.ColIce.G, B: devtools.ColIce.B, A: alpha}
				}
				c.Key("pill-picker-toggle")
				control.Button(c, func() {
					if !d.Dragging {
						o.triggerTogglePicker()
					}
				}, control.ButtonOpts{
					Label:         "Toggle Canvas Picker",
					TestID:        "dev-pill-picker-toggle",
					PreserveFocus: true,
				}).
					Shrink(0).
					Size(ui.Px(24), ui.Px(24)).
					Radius(12).
					Bg(pickBg).
					Border(ui.Border{Width: 1, Color: pickBorder}).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						c.Key("picker-reticle")
						renderPickerReticle(c, reticleCol)
					})

				// 4. Override Badge (compact ColAmber dot/chip shown ONLY when scrub or Env/Motion override active).
				if snap.overrideActive {
					ovrLabel := "OVR"
					if snap.scrubActive {
						ovrLabel = "SCRUB"
					}
					c.Key("pill-override-badge")
					control.Button(c, func() {
						if !d.Dragging {
							o.triggerOpenOverride()
						}
					}, control.ButtonOpts{
						Label:         "Jump to active override",
						TestID:        "dev-pill-override-badge",
						PreserveFocus: true,
					}).
						Shrink(0).
						H(ui.Px(22)).
						Pad(ui.PadXY(6, 0)).
						Gap(4).
						Radius(11).
						Bg(devtools.ColAmberFill).
						Border(ui.Border{Width: 1, Color: devtools.ColAmber.WithAlpha(0.7)}).
						Align(ui.AlignCenter, ui.AlignCenter).
						Body(func() {
							ui.Box(c.KeyStr("ovr-dot")).Size(ui.Px(6), ui.Px(6)).Radius(3).Bg(devtools.ColAmber)
							ui.Text(c, ovrLabel, devtools.StyleMonoSmall()).Fg(devtools.ColAmber).NoWrap(true)
						})
				}
			})
		}

		d.Handle.
			Radius(pillRadius).
			Bg(bg).
			Border(ui.Border{
				Width: 1,
				Color: devtools.ColBorder.WithAlpha(max(borderA*alpha*3.5, 0.25)),
			}).
			Shadow(sh).
			Body(func() {
				d.Content(func() {
					if !d.Vertical {
						c.Key("pill-horiz")
						renderPillRow()
						return
					}

					length := rowLen.Get(c)
					if length < pillRailSize {
						length = pillRailSize
					}
					c.Key("pill-vert")
					ui.Box(c).
						Size(ui.Px(pillRailSize), ui.Px(length)).
						PassThrough().
						Body(func() {
							// Fixed (maxPillLen x 36) wrapper lets the inner Row measure its full
							// natural length without being constrained by the 36px vertical rail,
							// then rotates [0..L] x [0..36] onto [0..36] x [0..L] around (0,0) at Pos(36,0).
							c.Key("pill-vert-rot")
							ui.Box(c).
								Float().
								Pos(pillRailSize, 0).
								Size(ui.Px(maxPillLen), ui.Px(pillRailSize)).
								TransformOrigin(0, 0).
								Rotate(ui.F(math.Pi / 2)).
								PassThrough().
								Body(renderPillRow)
						})
				})
			})
	}, kitoverlay.EdgeDockOpts{
		Margin:     edgeMargin,
		Spring:     pillSpring,
		SizeSpring: pillSpring,
		DragSlop:   4,
		Label:      label,
		TestID:     "dev-reload-pill",
	})
}

func renderPillGrip(c *ui.Ctx, alpha float32, active bool) {
	a := float32(0.28)
	if active {
		a = 0.52
	}
	col := ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, a*alpha)
	ui.Box(c).Size(ui.Px(2.5), ui.Px(10)).Radius(1.25).Bg(col)
}

func renderPillStatusDot(c *ui.Ctx, snap overlayRenderSnap, label string, isBuilding, isSynced bool, alpha float32) {
	progressVal := 1.0
	if isBuilding {
		progressVal = 0
	}
	control.Progress(c, progressVal, control.ProgressOpts{
		Indeterminate: isBuilding,
		Label:         label,
	}).
		Size(ui.Px(12), ui.Px(12)).
		Align(ui.AlignCenter, ui.AlignCenter).
		Body(func() {
			if !isBuilding {
				haloA := float32(0.14)
				coreA := float32(0.72)
				if isSynced {
					haloA = 0.18
					coreA = 0.96
				}
				c.Key("status-dot-steady")
				ui.Box(c).
					Size(ui.Px(10), ui.Px(10)).
					Radius(5).
					Bg(ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, haloA*alpha)).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						c.Key("status-dot-core")
						ui.Box(c).
							Size(ui.Px(5), ui.Px(5)).
							Radius(2.5).
							Bg(ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, coreA*alpha))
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
				c.Key(fmt.Sprintf("status-dot-orbit-%d", i))
				ui.Box(c).
					Float().
					Pos(6+dx-r, 6+dy-r).
					Size(ui.Px(r*2), ui.Px(r*2)).
					Radius(r).
					Bg(ui.RGBA(244.0/255.0, 244.0/255.0, 245.0/255.0, dotA))
			}
		})
}
