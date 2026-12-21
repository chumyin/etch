package host

import (
	"math"
	"runtime"
	"strings"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt/probe"
	"ekesti.dev/etch/kit/control"
	kitoverlay "ekesti.dev/etch/kit/overlay"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/motion"
	"ekesti.dev/etch/ui"
)

func (o *Overlay) renderRoot(c *ui.Ctx) {
	if o.rev != nil {
		_ = o.rev.Get(c)
	}
	snap := o.renderSnap
	st := o.renderStore

	// Transparent PassThrough root keeps clearCol=[0,0,0,0] so Process A only intercepts
	// interactive Pill 2.0, Drawer, Error Card, or Scrub Banner regions.
	ui.Box(c).Fill().PassThrough().Body(func() {
		if snap.diffActive {
			for i, box := range snap.diffBoxes {
				r := box.Rect
				if r.Empty() {
					continue
				}
				x := float32(r.Min.X)
				y := float32(r.Min.Y)
				w := float32(r.Dx())
				h := float32(r.Dy())
				col := devtools.ColIce
				fillCol := devtools.ColIceSoft
				tag := "~"
				switch box.Kind {
				case "added":
					col = devtools.ColEmerald
					fillCol = devtools.ColEmeraldFill
					tag = "+"
				case "removed":
					col = devtools.ColCoral
					fillCol = devtools.ColCoralFill
					tag = "-"
				}
				ui.Key(c, i, func() {
					ui.Box(c).
						Absolute().
						PassThrough().
						Pos(x-1, y-1).
						Size(ui.Px(w+2), ui.Px(h+2)).
						Radius(5).
						Border(ui.Stroke(1, ui.RGBA(1, 1, 1, 0.48*snap.diffAlpha)))
					ui.Box(c).
						Absolute().
						PassThrough().
						Pos(x, y).
						Size(ui.Px(w), ui.Px(h)).
						Radius(4).
						Bg(fillCol.WithAlpha(0.20 * snap.diffAlpha)).
						Border(ui.Stroke(1.75, col.WithAlpha(0.88*snap.diffAlpha)))
					if w >= 22 && h >= 14 {
						ui.Box(c).
							Absolute().
							PassThrough().
							Pos(x+2, max(y-14, 2)).
							PadXY(4, 1).
							Radius(3).
							Bg(devtools.ColChrome.WithAlpha(0.92 * snap.diffAlpha)).
							Border(ui.Stroke(1, col.WithAlpha(0.70*snap.diffAlpha))).
							Body(func() {
								ui.Text(c, tag+box.Kind, devtools.StyleMonoSmall()).Fg(col.WithAlpha(snap.diffAlpha)).NoWrap()
							})
					}
				})
			}
		}

		// GPU debug overlays (damage / layout / hits / rebuilds / all) in one single canvas pass.
		if snap.debugMode != probe.OverlayOff && snap.mode != OverlayError {
			appVP := inWindowAppViewport(snap)
			ui.Key(c, "gpu-debug-overlay", func() {
				renderDebugOverlayCanvas(c, st, snap, appVP)
			})
		}

		// Canvas Inspector (0 primitives when drawer closed and picker off).
		if st != nil {
			appVP := inWindowAppViewport(snap)
			ui.Key(c, "canvas-inspector", func() {
				renderCanvasInspector(c, st, snap.vpW, snap.vpH, appVP, snap.pickerActive, snap.devToolsOpen)
			})
		}

		// Temporary animated hints for external `etch ctl` commands (reticles, frames, viewfinder, HUD toasts).
		if len(snap.ctlHints) > 0 && snap.mode != OverlayError {
			appVP := inWindowAppViewport(snap)
			ui.Key(c, "ctl-overlay-hints", func() {
				renderCtlOverlayHints(c, snap.ctlHints, appVP, snap.scrubActive)
			})
		}

		// On-canvas Frozen Scrub banner so user can always exit scrub mode cleanly.
		if snap.scrubActive && snap.mode != OverlayError {
			ui.Key(c, "scrub-canvas-banner", func() {
				o.renderScrubCanvasBanner(c, snap)
			})
		}

		// In-Window DevTools split drawer (MountInWindow).
		if snap.inWindowOpen && st != nil && snap.mode != OverlayError {
			ui.Key(c, "inwindow-drawer", func() {
				o.renderInWindowDrawer(c, st, snap)
			})
		}

		switch snap.mode {
		case OverlayHidden:
			if snap.alwaysShowPill {
				ui.Key(c, "status-pill", func() {
					o.renderStatusPill(c, snap)
				})
			}
		case OverlayBuilding, OverlaySynced:
			ui.Key(c, "status-pill", func() {
				o.renderStatusPill(c, snap)
			})
		case OverlayError:
			ui.Key(c, "error-card", func() {
				o.renderErrorCard(c, snap)
			})
		}
	})
}

type inWindowSashState struct {
	dragging ui.State[bool]
	hovered  ui.State[bool]
	startExt float32
}

func clampInWindowExtent(req, vp float32) float32 {
	if vp <= 0 {
		return req
	}
	maxExt := vp * 0.75
	if maxExt < 120 {
		maxExt = min(vp, 120)
	}
	minExt := min(float32(220), maxExt)
	return min(max(req, minExt), maxExt)
}

func inWindowAppViewport(snap overlayRenderSnap) geom.RectF {
	full := geom.RectF{X: 0, Y: 0, W: float64(snap.vpW), H: float64(snap.vpH)}
	if !snap.inWindowOpen || snap.mode == OverlayError || snap.vpW <= 0 || snap.vpH <= 0 {
		return full
	}
	edge := strings.ToLower(strings.TrimSpace(snap.inWindowEdge))
	if edge == "" {
		edge = "bottom"
	}
	switch edge {
	case "right":
		reqW := float32(snap.inWindowW)
		if reqW <= 0 {
			reqW = 420
		}
		dw := clampInWindowExtent(reqW, snap.vpW)
		return geom.RectF{X: 0, Y: 0, W: float64(max(snap.vpW-dw, 0)), H: float64(snap.vpH)}
	case "left":
		reqW := float32(snap.inWindowW)
		if reqW <= 0 {
			reqW = 420
		}
		dw := clampInWindowExtent(reqW, snap.vpW)
		return geom.RectF{X: float64(dw), Y: 0, W: float64(max(snap.vpW-dw, 0)), H: float64(snap.vpH)}
	case "top":
		reqH := float32(snap.inWindowH)
		if reqH <= 0 {
			reqH = 280
		}
		dh := clampInWindowExtent(reqH, snap.vpH)
		return geom.RectF{X: 0, Y: float64(dh), W: float64(snap.vpW), H: float64(max(snap.vpH-dh, 0))}
	default:
		reqH := float32(snap.inWindowH)
		if reqH <= 0 {
			reqH = 280
		}
		dh := clampInWindowExtent(reqH, snap.vpH)
		return geom.RectF{X: 0, Y: 0, W: float64(snap.vpW), H: float64(max(snap.vpH-dh, 0))}
	}
}

func (o *Overlay) renderInWindowDrawer(c *ui.Ctx, st *devtools.Store, snap overlayRenderSnap) {
	ui.Scope(c, func(c *ui.Ctx) {
		edge := strings.ToLower(strings.TrimSpace(snap.inWindowEdge))
		if edge == "" {
			edge = "bottom"
		}
		spring := motion.SpringSpec{
			Stiffness:    360,
			Damping:      38,
			Mass:         1,
			RetargetMode: motion.RetargetPreserveVelocity,
		}.ForDIP()

		initState := ui.UseState(c, false)
		initialized := initState.Peek()
		if !initialized {
			initState.Set(true)
		}
		sash := ui.Use[inWindowSashState](c)
		isDragging := sash.dragging.Get(c)
		isHovered := sash.hovered.Get(c)
		sp := spring
		sp.Instant = !initialized || isDragging

		var dx, dy, dw, dh float32
		switch edge {
		case "right":
			reqW := float32(snap.inWindowW)
			if reqW <= 0 {
				reqW = 420
			}
			targetW := clampInWindowExtent(reqW, snap.vpW)
			dw = ui.Spring(c, targetW, sp).Observe(c)
			dh = snap.vpH
			dx = max(snap.vpW-dw, 0)
			dy = 0
		case "left":
			reqW := float32(snap.inWindowW)
			if reqW <= 0 {
				reqW = 420
			}
			targetW := clampInWindowExtent(reqW, snap.vpW)
			dw = ui.Spring(c, targetW, sp).Observe(c)
			dh = snap.vpH
			dx = 0
			dy = 0
		case "top":
			reqH := float32(snap.inWindowH)
			if reqH <= 0 {
				reqH = 280
			}
			targetH := clampInWindowExtent(reqH, snap.vpH)
			dw = snap.vpW
			dh = ui.Spring(c, targetH, sp).Observe(c)
			dx = 0
			dy = 0
		default:
			reqH := float32(snap.inWindowH)
			if reqH <= 0 {
				reqH = 280
			}
			targetH := clampInWindowExtent(reqH, snap.vpH)
			dw = snap.vpW
			dh = ui.Spring(c, targetH, sp).Observe(c)
			dx = 0
			dy = max(snap.vpH-dh, 0)
		}

		const sashSize float32 = 4
		var sx, sy, sw, sh float32
		sashCursor := input.CursorResizeNS
		curExt := dh
		vpExt := snap.vpH
		switch edge {
		case "right":
			sx, sy, sw, sh = 0, 0, sashSize, dh
			sashCursor = input.CursorResizeEW
			curExt = dw
			vpExt = snap.vpW
		case "left":
			sx, sy, sw, sh = max(dw-sashSize, 0), 0, sashSize, dh
			sashCursor = input.CursorResizeEW
			curExt = dw
			vpExt = snap.vpW
		case "top":
			sx, sy, sw, sh = 0, max(dh-sashSize, 0), dw, sashSize
		default:
			sx, sy, sw, sh = 0, 0, dw, sashSize
		}

		sashBg := devtools.ColHairline
		if isDragging {
			sashBg = devtools.ColIce
		} else if isHovered {
			sashBg = devtools.ColBorderHi
		}

		ui.Col(c).
			Absolute().
			Pos(dx, dy).
			Size(ui.Px(dw), ui.Px(dh)).
			Bg(devtools.ColPlate).
			Border(ui.Stroke(1, devtools.ColBorder)).
			Shadow(ui.Shadow{Blur: 18, OffsetY: -4, Color: ui.RGBA(0, 0, 0, 0.36)}).
			Clip(ui.ClipRect).
			Opaque().
			OnClick(func(ev *ui.InputEvent) {
				if ev != nil {
					ev.StopPropagation()
				}
			}).
			Access(ui.Access{
				Role:   input.RoleGroup,
				Label:  "Etch DevTools Drawer",
				TestID: "dev-inwindow-drawer",
			}).
			Body(func() {
				ui.Memo(c, st, devtools.RenderView)

				ui.Box(c).
					Absolute().
					Pos(sx, sy).
					Size(ui.Px(sw), ui.Px(sh)).
					Clip(ui.ClipRect).
					ZOrder(10).
					Bg(sashBg).
					OnPan(ui.PanOpts{
						Slop:       -1,
						Cursor:     sashCursor,
						DragCursor: sashCursor,
						OnHover:    func(entered bool) { sash.hovered.Set(entered) },
						OnPan: func(ev *ui.PanEvent) {
							if ev == nil {
								return
							}
							switch ev.Phase {
							case ui.PanStart:
								sash.dragging.Set(true)
								sash.startExt = curExt
							case ui.PanMove:
								var next float32
								switch edge {
								case "right":
									next = sash.startExt - ev.DX
								case "left":
									next = sash.startExt + ev.DX
								case "top":
									next = sash.startExt + ev.DY
								default:
									next = sash.startExt - ev.DY
								}
								clamped := int(math.Round(float64(clampInWindowExtent(next, vpExt))))
								cfg := st.Mount.Peek()
								if edge == "left" || edge == "right" {
									if cfg.Width == clamped {
										return
									}
									cfg.Width = clamped
								} else {
									if cfg.Height == clamped {
										return
									}
									cfg.Height = clamped
								}
								st.Mount.Set(cfg)
								if st.OnMountRequest != nil {
									st.OnMountRequest(cfg)
								}
							case ui.PanEnd, ui.PanCancel:
								sash.dragging.Set(false)
							}
						},
					}).
					Access(ui.Access{
						Role:   input.RoleSplitter,
						Label:  "Resize DevTools drawer",
						TestID: "dev-inwindow-sash",
					})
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
	copyBg := devtools.ColChrome
	copyBorder := devtools.ColBorder
	if snap.copied {
		copyLabel = "Copied"
		copyBg = devtools.ColEmeraldFill
		copyBorder = devtools.ColEmerald.WithAlpha(0.60)
	}

	errOpen := ui.UseState(c, true)
	if !errOpen.Peek() {
		errOpen.Set(true)
	}
	kitoverlay.AlertDialog(c, errOpen, func(c *ui.Ctx, d kitoverlay.DialogParts) {
		d.Backdrop.Bg(devtools.ColBackdrop)
		d.Panel.
			W(ui.Px(cardW)).
			H(ui.Px(cardH)).
			Radius(12).
			PadAll(18).
			Gap(12).
			Bg(devtools.ColPlate).
			Border(ui.Stroke(1.25, devtools.ColCoral.WithAlpha(0.70))).
			Shadow(ui.Shadow{Blur: 28, OffsetY: 12, Color: ui.RGBA(0, 0, 0, 0.50)}).
			Body(func() {
				ui.OnWindowShortcut(c, input.KeyC, devtools.PrimaryMod(), o.triggerCopy, ui.ShortcutOpts{ModalExempt: true})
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
									Cross(ui.AlignCenter).
									Gap(8).
									Body(func() {
										ui.Box(c).Size(ui.Px(8), ui.Px(8)).Radius(4).Bg(devtools.ColCoral)
										ui.Text(c, "Etch  ·  "+title, devtools.StyleTitle()).Fg(devtools.ColCoral).Truncate(ui.TruncateEnd)
									})
								ui.Text(c, "Window stayed live — fix and save a file to reload automatically", devtools.StyleBody()).
									Fg(devtools.ColTextMuted).Truncate(ui.TruncateEnd)
							})

						ui.Row(c).
							Align(ui.AlignEnd, ui.AlignCenter).
							Gap(8).
							Body(func() {
								control.Button(c, o.triggerCopy, control.ButtonOpts{
									Label:        copyLabel,
									TestID:       "dev-overlay-copy",
									KeyShortcuts: devtools.CopyShortcutLabel(runtime.GOOS),
								}).
									Radius(7).
									PadXY(10, 6).
									Bg(copyBg).
									Border(ui.Stroke(1, copyBorder)).
									Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(devtools.ColActive), Spring: ui.SpringSnappy()}).
									Body(func() {
										ui.Text(c, copyLabel, devtools.StyleLabel()).Fg(devtools.ColTextStrong).NoWrap()
									})

								control.Button(c, o.triggerDismiss, control.ButtonOpts{
									Label:        "Dismiss",
									TestID:       "dev-overlay-dismiss",
									KeyShortcuts: "Escape",
								}).
									Radius(7).
									PadXY(10, 6).
									Bg(devtools.ColChrome).
									Border(ui.Stroke(1, devtools.ColBorder)).
									Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(devtools.ColActive), Spring: ui.SpringSnappy()}).
									Body(func() {
										ui.Text(c, "Dismiss", devtools.StyleLabel()).Fg(devtools.ColTextStrong).NoWrap()
									})
							})
					})

				ui.Col(c).
					W(ui.Fill).
					H(ui.Flex(1)).
					MinH(ui.Px(48)).
					Radius(8).
					PadAll(12).
					Bg(devtools.ColWell).
					Border(ui.Stroke(1, devtools.ColHairline)).
					Clip(ui.ClipRounded).
					Body(func() {
						detail := snap.detail
						if detail == "" {
							detail = title
						}
						pane.ScrollArea(c, o.errScroll, func(c *ui.Ctx) {
							ui.Text(c, detail, devtools.StyleMono()).W(ui.Fill).Fg(devtools.ColTextStrong)
						}, pane.ScrollAreaOpts{
							RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
								if !bar.Visible {
									return
								}
								bar.Track.W(ui.Px(6)).PadXY(1, 2)
								thumbCol := devtools.ColBorderHi
								if bar.Dragging {
									thumbCol = devtools.ColIce
								} else if bar.Hovered {
									thumbCol = devtools.ColTextMuted
								}
								bar.Thumb.Radius(3).Bg(thumbCol)
							},
						})
					})

				ui.Row(c).
					W(ui.Fill).
					Align(ui.AlignSpaceBetween, ui.AlignCenter).
					Body(func() {
						ui.Text(c, "Press Esc to dismiss overlay  ·  Save a file or press [r] in terminal to retry", devtools.StyleMuted()).
							Fg(devtools.ColTextDim).Truncate(ui.TruncateEnd)
					})
			})
	}, kitoverlay.DialogOpts{
		Label:      title,
		TestID:     "dev-overlay-error-card",
		Transition: ui.TransitionSpec{Instant: true},
		OnDismiss: func(ui.DismissReason) {
			o.triggerDismiss()
		},
	})
}

func (o *Overlay) renderScrubCanvasBanner(c *ui.Ctx, snap overlayRenderSnap) {
	w := min(float32(290), max(snap.vpW-24, 140))
	x := max((snap.vpW-w)*0.5, 8)
	y := float32(10)
	if snap.inWindowOpen && strings.EqualFold(snap.inWindowEdge, "top") {
		y = float32(max(snap.inWindowH, 160)) + 10
	}
	control.Button(c, func() {
		o.triggerExitScrub()
	}, control.ButtonOpts{
		Label:         "Exit Scrub Mode",
		TestID:        "dev-scrub-canvas-banner",
		PreserveFocus: true,
	}).
		Absolute().
		ZOrder(12).
		Pos(x, y).
		W(ui.Px(w)).
		H(ui.Px(26)).
		PadXY(10, 0).
		Gap(6).
		Radius(13).
		Bg(devtools.ColChrome.WithAlpha(0.95)).
		Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(devtools.ColActive), Spring: ui.SpringSnappy()}).
		Border(ui.Stroke(1, devtools.ColAmber.WithAlpha(0.85))).
		Center().
		Body(func() {
			ui.Box(c).Size(ui.Px(7), ui.Px(7)).Radius(3.5).Bg(devtools.ColAmber)
			ui.Text(c, "FROZEN SCRUB · Click or Esc to Exit", devtools.StyleMonoSmall()).
				Fg(devtools.ColAmber).Truncate(ui.TruncateEnd)
		})
}
