package host

import (
	"fmt"
	"math"
	"runtime"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/kit/control"
	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/motion"
	"ekesti.dev/etch/internal/devhost/widgets"
	"ekesti.dev/etch/ui"
)

func (o *Overlay) renderStatusPill(c *ui.Ctx, snap overlayRenderSnap) {
	isBuilding := snap.mode == OverlayBuilding
	isSynced := snap.mode == OverlaySynced
	isIdle := !isBuilding && !isSynced

	label := snap.title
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
		if isBuilding && snap.elapsed >= 150e6 {
			label += fmt.Sprintf(" %.1fs", snap.elapsed.Seconds())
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

	widgets.EdgeDock(c, o.dockState, func(c *ui.Ctx, d widgets.EdgeDockParts) {
		rowLen := ui.UseState[float32](c, 0)
		maxPillLen := max(snap.vpW-edgeMargin*2, 112)
		if d.Vertical {
			maxPillLen = max(snap.vpH-edgeMargin*2, 112)
		}

		bg := devtools.ColChrome.WithAlpha(0.95 * alpha)
		if d.Dragging {
			bg = devtools.ColActive.WithAlpha(0.98 * alpha)
		} else if d.Hovering {
			bg = devtools.ColPlate.WithAlpha(0.96 * alpha)
		}
		borderA := float32(0.24)
		if d.Dragging || d.Hovering {
			borderA = 0.42
		}

		renderPillRow := func() {
			rowH := ui.Row(c).
				H(ui.Px(pillRailSize)).
				W(ui.Hug).
				MaxW(ui.Px(maxPillLen)).
				PadXY(10, 0).
				Gap(7).
				Cross(ui.AlignCenter).
				PassThrough()
			if d.Vertical {
				rowH = rowH.OnLayout(func(b, _ geom.RectF) {
					w := float32(math.Round(b.W*2) / 2)
					if w > 0 {
						rowLen.Set(w)
					}
				})
			}

			rowH.Body(func() {
				renderPillGrip(c, alpha, d.Dragging || d.Hovering)

				// 1. Etch DevTools Toggle Badge + Status Dot.
				badgeAccent := devtools.ColEmerald
				if isBuilding {
					badgeAccent = devtools.ColAmber
				} else if snap.devToolsOpen || isSynced {
					badgeAccent = devtools.ColIce
				} else if snap.jankCount > 0 || snap.warnCount > 0 {
					badgeAccent = devtools.ColCoral
				}
				badgeBg := devtools.ColWell
				badgeBorder := devtools.ColBorder
				if snap.devToolsOpen {
					badgeBg = devtools.ColIceSoft
					badgeBorder = devtools.ColIce.WithAlpha(0.65)
				}
				control.Button(c, func() {
					if !d.Dragging {
						o.triggerToggleDevTools()
					}
				}, control.ButtonOpts{
					Label:           "Toggle Etch DevTools",
					TestID:          "dev-pill-etch-badge",
					KeyShortcuts:    devtools.DevToolsToggleKeyShortcuts(runtime.GOOS),
					PreserveFocus:   true,
					StopPropagation: true,
				}).
					H(ui.Px(24)).
					PadXY(6, 0).
					Gap(4).
					Radius(12).
					Bg(badgeBg).
					Border(ui.Stroke(1, badgeBorder)).
					Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(devtools.ColActive), Spring: ui.SpringSnappy()}).
					Center().
					Body(func() {
						devtools.RenderEtchMark(c, 15, badgeAccent)
						renderPillStatusDot(c, snap, label, isBuilding, isSynced, alpha)
					})

				// 2. Status / Diagnostics Capsule.
				hasDiag := isIdle && (snap.jankCount > 0 || snap.warnCount > 0)
				msgText := label
				msgFg := devtools.ColText.WithAlpha(0.92 * alpha)
				if !isIdle {
					msgFg = devtools.ColTextStrong.WithAlpha(0.98 * alpha)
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
					ui.Text(c, msgText, devtools.StyleLabel()).Fg(msgFg).Truncate(ui.TruncateEnd)
				}
				if hasDiag {
					diagBg := devtools.ColAmberFill
					diagBorder := devtools.ColAmber.WithAlpha(0.45)
					if snap.jankCount > 0 {
						diagBg = devtools.ColCoralFill
						diagBorder = devtools.ColCoral.WithAlpha(0.55)
					}
					ui.Key(c, "pill-diag", func() {
						control.Button(c, func() {
							if !d.Dragging {
								o.triggerOpenWarn()
							}
						}, control.ButtonOpts{
							Label:           "Open diagnostics",
							TestID:          "dev-pill-diag-btn",
							PreserveFocus:   true,
							StopPropagation: true,
						}).
							Shrink(1).
							H(ui.Px(24)).
							PadXY(6, 0).
							Radius(10).
							Bg(diagBg).
							Border(ui.Stroke(1, diagBorder)).
							Cross(ui.AlignCenter).
							Body(msgBody)
					})
				} else {
					ui.Key(c, "pill-msgs", func() {
						ui.Row(c).
							H(ui.Px(24)).
							PadXY(3, 0).
							Cross(ui.AlignCenter).
							Shrink(1).
							Body(msgBody)
					})
				}

				// 3. Picker Reticle Toggle (L3 control.ToggleButton + icon.Crosshair).
				pickState := ui.UseState(c, snap.pickerActive)
				if pickState.Peek() != snap.pickerActive {
					pickState.Set(snap.pickerActive)
				}
				control.ToggleButton(c, pickState, func(c *ui.Ctx, h ui.Node, pressed bool) {
					pickBg := devtools.ColWell
					pickBorder := devtools.ColBorder
					reticleCol := devtools.ColTextMuted.WithAlpha(0.92 * alpha)
					if pressed {
						pickBg = devtools.ColIceSoft
						pickBorder = devtools.ColIce
						reticleCol = devtools.ColIce.WithAlpha(alpha)
					}
					h.
						Size(ui.Px(24), ui.Px(24)).
						Radius(12).
						Bg(pickBg).
						Border(ui.Stroke(1, pickBorder)).
						Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(devtools.ColActive), Spring: ui.SpringSnappy()}).
						Center().
						Body(func() {
							icon.Icon(c, icon.Crosshair, icon.IconOpts{Size: 13.5, Color: reticleCol})
						})
				}, control.ToggleButtonOpts{
					Label:           "Toggle Canvas Picker",
					TestID:          "dev-pill-picker-toggle",
					KeyShortcuts:    devtools.InspectorShortcutLabel(runtime.GOOS),
					PreserveFocus:   true,
					StopPropagation: true,
					OnChange: func(bool) {
						if !d.Dragging {
							o.triggerTogglePicker()
						}
					},
				})

				// 4. Reload Diff Overlay Toggle (L3 control.ToggleButton).
				diffState := ui.UseState(c, snap.diffEnabled)
				if diffState.Peek() != snap.diffEnabled {
					diffState.Set(snap.diffEnabled)
				}
				control.ToggleButton(c, diffState, func(c *ui.Ctx, h ui.Node, pressed bool) {
					diffBg := devtools.ColWell
					diffBorder := devtools.ColBorder
					diffFg := devtools.ColTextMuted
					if pressed {
						diffBg = devtools.ColIceSoft
						diffBorder = devtools.ColIce.WithAlpha(0.65)
						diffFg = devtools.ColIce
					}
					h.
						H(ui.Px(24)).
						PadXY(7, 0).
						Radius(12).
						Bg(diffBg).
						Border(ui.Stroke(1, diffBorder)).
						Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(devtools.ColActive), Spring: ui.SpringSnappy()}).
						Center().
						Body(func() {
							ui.Text(c, "DIFF", devtools.StyleMonoSmall()).Fg(diffFg).NoWrap()
						})
				}, control.ToggleButtonOpts{
					Label:           "Toggle Reload Diff Boxes",
					TestID:          "dev-pill-diff-toggle",
					PreserveFocus:   true,
					StopPropagation: true,
					OnChange: func(bool) {
						if !d.Dragging {
							o.triggerToggleDiff()
						}
					},
				})

				// 5. Override / Scrub Badge when active.
				if snap.overrideActive || snap.scrubActive {
					ovrLabel := "OVR"
					if snap.scrubActive {
						ovrLabel = "SCRUB"
					}
					ui.Key(c, "pill-ovr", func() {
						control.Button(c, func() {
							if !d.Dragging {
								if snap.scrubActive {
									o.triggerExitScrub()
								} else {
									o.triggerOpenOverride()
								}
							}
						}, control.ButtonOpts{
							Label:           "Jump to active override or exit scrub",
							TestID:          "dev-pill-override-badge",
							PreserveFocus:   true,
							StopPropagation: true,
						}).
							H(ui.Px(24)).
							PadXY(7, 0).
							Gap(4).
							Radius(12).
							Bg(devtools.ColAmberFill).
							Border(ui.Stroke(1, devtools.ColAmber.WithAlpha(0.75))).
							Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(devtools.ColActive), Spring: ui.SpringSnappy()}).
							Center().
							Body(func() {
								ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(3).Bg(devtools.ColAmber)
								ui.Text(c, ovrLabel, devtools.StyleMonoSmall()).Fg(devtools.ColAmber).NoWrap()
							})
					})
				}
			})
		}

		d.Handle.
			Radius(pillRadius).
			Bg(bg).
			Border(ui.Stroke(1, devtools.ColBorder.WithAlpha(borderA*2))).
			Shadow(ui.Shadow{Blur: 14, OffsetY: 4, Color: ui.RGBA(0, 0, 0, 0.34*alpha)}).
			Body(func() {
				d.Content(func() {
					if !d.Vertical {
						ui.Key(c, "pill-horiz", renderPillRow)
						return
					}
					length := rowLen.Get(c)
					if length < pillRailSize {
						length = pillRailSize
					}
					ui.Key(c, "pill-vert", func() {
						ui.Box(c).
							Size(ui.Px(pillRailSize), ui.Px(length)).
							PassThrough().
							Body(func() {
								ui.Box(c).
									Absolute().
									Pos(pillRailSize, 0).
									Size(ui.Px(maxPillLen), ui.Px(pillRailSize)).
									TransformOrigin(0, 0).
									Rotate(math.Pi / 2).
									PassThrough().
									Body(renderPillRow)
							})
					})
				})
			})
	}, widgets.EdgeDockOpts{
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
		a = 0.55
	}
	ui.Box(c).Size(ui.Px(2.5), ui.Px(10)).Radius(1.25).Bg(devtools.ColText.WithAlpha(a * alpha))
}

func renderPillStatusDot(c *ui.Ctx, snap overlayRenderSnap, label string, isBuilding, isSynced bool, alpha float32) {
	val := 1.0
	if isBuilding {
		val = 0
	}
	control.Progress(c, val, control.ProgressOpts{
		Indeterminate: isBuilding,
		Label:         label,
	}).
		Size(ui.Px(12), ui.Px(12)).
		Center().
		Body(func() {
			if !isBuilding {
				haloCol := devtools.ColEmerald
				if isSynced {
					haloCol = devtools.ColIce
				}
				coreA := float32(0.85)
				if isSynced {
					coreA = 0.98
				}
				ui.Key(c, "steady", func() {
					ui.Box(c).
						Size(ui.Px(10), ui.Px(10)).
						Radius(5).
						Bg(haloCol.WithAlpha(0.18 * alpha)).
						Center().
						Body(func() {
							ui.Box(c).
								Size(ui.Px(5), ui.Px(5)).
								Radius(2.5).
								Bg(haloCol.WithAlpha(coreA * alpha))
						})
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
				dotA := float32(0.22+0.73*w) * alpha
				r := float32(1.1 + 0.28*w)
				ui.Key(c, i, func() {
					ui.Box(c).
						Absolute().
						Pos(6+dx-r, 6+dy-r).
						Size(ui.Px(r*2), ui.Px(r*2)).
						Radius(r).
						Bg(devtools.ColAmber.WithAlpha(dotA))
				})
			}
		})
}
