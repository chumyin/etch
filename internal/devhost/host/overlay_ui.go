package host

import (
	"fmt"
	"math"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/kit/control"
	kitoverlay "github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func (o *Overlay) renderRoot(c *ui.Ctx) {
	snap := o.snap

	// Transparent pass-through root container so only the pill, drawer, error card,
	// or active picker canvas intercept input while keeping overlay damage tight.
	c.Key("overlay-root")
	ui.Box(c).Fill().PassThrough().Body(func() {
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
					PassThrough().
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
					PassThrough().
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

		// Chrome-grade canvas inspector (0 primitives when closed & picker off).
		if o.store != nil {
			c.Key("canvas-inspector")
			renderCanvasInspector(c, o.store, o.renderLayers, snap.vpW, snap.vpH, snap.pickerActive, snap.devToolsOpen)
		}

		// On-canvas Scrub indicator banner so user can always exit scrub mode cleanly.
		if snap.scrubActive && snap.mode != OverlayError {
			c.Key("scrub-canvas-banner")
			o.renderScrubCanvasBanner(c, snap)
		}

		// In-window DevTools split drawer (MountInWindow).
		if snap.inWindowOpen && o.store != nil && snap.mode != OverlayError {
			c.Key("inwindow-drawer")
			renderInWindowDrawer(c, o.store, snap)
		}

		switch snap.mode {
		case OverlayHidden:
			if snap.alwaysShowPill {
				c.Key("status-pill")
				o.renderStatusPill(c, snap)
			}
		case OverlayBuilding, OverlaySynced:
			c.Key("status-pill")
			o.renderStatusPill(c, snap)
		case OverlayError:
			c.Key("error-card")
			o.renderErrorCard(c, snap)
		}
	})
}

type inWindowSashState struct {
	dragging *ui.State[bool]
	hovered  *ui.State[bool]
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

func renderInWindowDrawer(c *ui.Ctx, st *devtools.Store, snap overlayRenderSnap) {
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

	initState := ui.Use(c.KeyStr("drawer-init"), func() *ui.State[bool] { return ui.NewState(false) })
	initialized := initState.Peek()
	if !initialized {
		initState.Set(true)
	}

	sash := ui.Use(c.KeyStr("drawer-sash-state"), func() *inWindowSashState {
		return &inWindowSashState{
			dragging: ui.NewState(false),
			hovered:  ui.NewState(false),
		}
	})
	isDragging := sash.dragging.Get(c)
	isHovered := sash.hovered.Get(c)
	snapMotion := !initialized || isDragging

	var dx, dy, dw, dh float32
	switch edge {
	case "right":
		reqW := float32(snap.inWindowW)
		if reqW <= 0 {
			reqW = 420
		}
		targetW := clampInWindowExtent(reqW, snap.vpW)
		dw = ui.AnimateFloatSnap(c, targetW, snapMotion, spring)
		dh = snap.vpH
		dx = max(snap.vpW-dw, 0)
		dy = 0
	case "left":
		reqW := float32(snap.inWindowW)
		if reqW <= 0 {
			reqW = 420
		}
		targetW := clampInWindowExtent(reqW, snap.vpW)
		dw = ui.AnimateFloatSnap(c, targetW, snapMotion, spring)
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
		dh = ui.AnimateFloatSnap(c, targetH, snapMotion, spring)
		dx = 0
		dy = 0
	default: // "bottom"
		reqH := float32(snap.inWindowH)
		if reqH <= 0 {
			reqH = 280
		}
		targetH := clampInWindowExtent(reqH, snap.vpH)
		dw = snap.vpW
		dh = ui.AnimateFloatSnap(c, targetH, snapMotion, spring)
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
	default: // "bottom"
		sx, sy, sw, sh = 0, 0, dw, sashSize
	}

	sashBg := devtools.ColHairline
	if isDragging {
		sashBg = devtools.ColIce
	} else if isHovered {
		sashBg = devtools.ColBorderHi
	}

	ui.Col(c.KeyStr("drawer-shell")).
		Float().
		Pos(dx, dy).
		Size(ui.Px(dw), ui.Px(dh)).
		Bg(devtools.ColPlate).
		Border(ui.Border{Width: 1, Color: devtools.ColBorder}).
		Shadow(ui.Shadow{Blur: 18, OffsetY: -4, Color: ui.RGBA(0, 0, 0, 0.36)}).
		Clip(ui.ClipRect).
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
			devtools.RenderView(c, st)

			ui.Box(c.KeyStr("drawer-sash")).
				Float().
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
							default: // "bottom"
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
}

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

func renderPickerReticle(c *ui.Ctx, col paint.Color) {
	ui.Box(c).
		Size(ui.Px(14), ui.Px(14)).
		PassThrough().
		Draw(func(p *paint.Painter, b geom.RectF) {
			if p == nil || b.W <= 0 || b.H <= 0 {
				return
			}
			cx := float32(b.X + b.W*0.5)
			cy := float32(b.Y + b.H*0.5)
			p.StrokeCircle(paint.PtF{X: cx, Y: cy}, 4.0, 1.25, col)
			p.Line(paint.PtF{X: cx, Y: float32(b.Y) + 0.5}, paint.PtF{X: cx, Y: cy - 2.8}, 1.25, col)
			p.Line(paint.PtF{X: cx, Y: cy + 2.8}, paint.PtF{X: cx, Y: float32(b.Y+b.H) - 0.5}, 1.25, col)
			p.Line(paint.PtF{X: float32(b.X) + 0.5, Y: cy}, paint.PtF{X: cx - 2.8, Y: cy}, 1.25, col)
			p.Line(paint.PtF{X: cx + 2.8, Y: cy}, paint.PtF{X: float32(b.X+b.W) - 0.5, Y: cy}, 1.25, col)
			p.Circle(paint.PtF{X: cx, Y: cy}, 1.1, col)
		})
}

func (o *Overlay) renderScrubCanvasBanner(c *ui.Ctx, snap overlayRenderSnap) {
	w := min(float32(280), max(snap.vpW-24, 140))
	x := max((snap.vpW-w)*0.5, 8)
	y := float32(10)
	if snap.inWindowOpen && strings.EqualFold(snap.inWindowEdge, "top") {
		y = float32(snap.inWindowH) + 10
	}
	c.Key("scrub-banner-btn")
	control.Button(c, func() {
		o.triggerExitScrub()
	}, control.ButtonOpts{
		Label:         "Exit Scrub Mode",
		TestID:        "dev-scrub-canvas-banner",
		PreserveFocus: true,
	}).
		Float().
		ZOrder(12).
		Pos(x, y).
		W(ui.Px(w)).
		H(ui.Px(26)).
		Pad(ui.PadXY(10, 0)).
		Gap(6).
		Radius(13).
		Bg(devtools.ColChrome.WithAlpha(0.95)).
		HoverBg(devtools.ColActive).
		Border(ui.Border{Width: 1, Color: devtools.ColAmber.WithAlpha(0.85)}).
		Align(ui.AlignCenter, ui.AlignCenter).
		Body(func() {
			ui.Box(c.KeyStr("dot")).Size(ui.Px(7), ui.Px(7)).Radius(3.5).Bg(devtools.ColAmber)
			ui.Text(c, "FROZEN SCRUB · Click or Esc to Exit", devtools.StyleMonoSmall()).
				Fg(devtools.ColAmber).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
		})
}
