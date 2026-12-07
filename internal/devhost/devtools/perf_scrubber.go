package devtools

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// -----------------------------------------------------------------------------
// Sub-view 2: Scrubber (RenderDoc-lite Frame Capture & Draw-Order Scrubber)
// -----------------------------------------------------------------------------

func renderScrubberSubView(c *ui.Ctx, st *Store, snap perfSnapshot, selCapIdx, scrubPrim, scrubBatch int) {
	scrubbing := scrubPrim >= 0 || scrubBatch >= 0
	capSum := snap.activeCap
	hasCap := capSum.CaptureID != 0 || capSum.PrimCount > 0 || len(capSum.Batches) > 0 || len(capSum.Layers) > 0

	// Clear Capture <-> Scrub Mode header & action bar (structured non-wrapping rows).
	ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColChrome).Pad(ui.PadXY(10, 8)).Gap(6).Body(func() {
		ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				if scrubbing {
					ui.Key(c, "mode-scrub", func() {
						DevBadge(c, fmt.Sprintf("FROZEN SCRUB · Cap #%d", capSum.CaptureID), ColAmber, ColAmberFill, ColAmber.WithAlpha(0.7)).Shrink(1).MinW(ui.Px(0))
					})
				} else if hasCap {
					ui.Key(c, "mode-live", func() {
						DevBadge(c, fmt.Sprintf("LIVE · Cap #%d", capSum.CaptureID), ColIce, ColIceFill, ColIce.WithAlpha(0.5)).Shrink(1).MinW(ui.Px(0))
					})
				} else {
					ui.Key(c, "mode-none", func() {
						DevBadge(c, "NO CAPTURE", ColTextDim, ColWell, ColHairline).Shrink(0)
					})
				}
				DevBadge(c, fmt.Sprintf("%d/8 FIFO", len(snap.captures)), ColTextMuted, ColWell, ColHairline).Shrink(0)
			})

		ui.Row(c).W(ui.Fill).H(ui.Px(24)).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
			DevButton(c, "Capture Now", BtnPrimary, DevButtonOpts{
				Icon:      icon.Camera,
				HasIcon:   true,
				Compact:   true,
				TestID:    "perf-capture-now",
				AriaLabel: "Capture Frame",
			}, func() {
				_ = st.CaptureFrameNow()
			})
			if hasCap {
				ui.Key(c, "export", func() {
					DevButton(c, "Export", BtnSecondary, DevButtonOpts{
						Icon:      icon.Copy,
						HasIcon:   true,
						Compact:   true,
						TestID:    "perf-scrub-export",
						AriaLabel: "Export Capture JSON",
					}, func() {
						_, _ = st.ExportCaptureJSON(capSum.CaptureID)
					})
				})
			}
			resetVariant := BtnQuiet
			resetLbl := "Reset"
			if scrubbing {
				resetVariant = BtnDanger
				resetLbl = "Exit to Live"
			}
			DevButton(c, resetLbl, resetVariant, DevButtonOpts{
				Icon:      icon.Close,
				HasIcon:   scrubbing,
				Compact:   true,
				TestID:    "perf-scrub-reset",
				AriaLabel: "Reset Full Frame",
			}, func() {
				st.ExitScrub()
				if !scrubbing {
					st.SetScrubLimit(-1, -1)
				}
			})
		})

		if len(snap.captures) > 0 {
			ui.Key(c, "cap-bar", func() {
				ui.Wrap(c).W(ui.Fill).H(ui.Hug).Gap(5).
					Align(ui.AlignStart, ui.AlignCenter).
					Body(func() {
						for i, cp := range snap.captures {
							cp := cp
							active := cp.CaptureID == capSum.CaptureID || i == selCapIdx
							ui.Key(c, i, func() {
								DevButton(c, fmt.Sprintf("Cap #%d · %dp/%db", cp.CaptureID, cp.PrimCount, cp.BatchCount), BtnToggle, DevButtonOpts{
									Icon:      icon.Film,
									HasIcon:   true,
									Compact:   true,
									Active:    active,
									Accent:    ColIce,
									Fill:      ColIceFill,
									TestID:    fmt.Sprintf("perf-capture-chip-%d", cp.CaptureID),
									AriaLabel: fmt.Sprintf("Capture #%d", cp.CaptureID),
								}, func() {
									st.JumpToCapture(cp.CaptureID)
								})
							})
						}
					})
			})
		}
	})
	HairlineH(c)

	if !hasCap {
		ui.Key(c, "no-cap", func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadXY(10, 12)).Body(func() {
				ui.Text(c, "No active FramePlan capture — click Capture Now to snapshot primitives and batches.", StyleMonoSmall()).
					Fg(ColTextDim).Shrink(1).MinW(ui.Px(0))
			})
		})
		return
	}

	ui.Key(c, "has-cap", func() {
		// Summary metrics & EarlyZ bar.
		earlyZRatio := float32(0)
		if capSum.PrimCount > 0 && capSum.EarlyZPrims > 0 {
			earlyZRatio = min(float32(capSum.EarlyZPrims)/float32(capSum.PrimCount), 1)
		}
		ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Pad(ui.PadXY(8, 5)).Gap(5).Body(func() {
			ui.Wrap(c).W(ui.Fill).H(ui.Hug).Gap(10).Body(func() {
				renderMonoKV(c, "Cap", fmt.Sprintf("#%d", capSum.CaptureID), ColIce)
				renderMonoKV(c, "Prims", strconv.Itoa(capSum.PrimCount), ColText)
				renderMonoKV(c, "Batches", strconv.Itoa(capSum.BatchCount), ColBlue)
				renderMonoKV(c, "Layers", strconv.Itoa(capSum.LayerCount), ColOrange)
				renderMonoKV(c, "EarlyZ", fmt.Sprintf("%.0f%%", earlyZRatio*100), ColEmerald)
				if capSum.Viewport[0] > 0 && capSum.Viewport[1] > 0 {
					ui.Key(c, "vp", func() {
						renderMonoKV(c, "VP", fmt.Sprintf("%dx%d@%.1fx", capSum.Viewport[0], capSum.Viewport[1], capSum.Scale), ColTextMuted)
					})
				}
			})

			ui.Row(c).W(ui.Fill).H(ui.Px(5)).
				Radius(3).
				Bg(ColTrackBg).
				Clip(ui.ClipRounded).
				Access(ui.Access{
					Role:   input.RoleGroup,
					Label:  "EarlyZ Efficiency Bar",
					TestID: "perf-earlyz-bar",
				}).
				Body(func() {
					if earlyZRatio > 0 {
						ui.Key(c, "fill", func() {
							ui.Box(c).W(ui.Pct(max(earlyZRatio, 0.005))).H(ui.Fill).Bg(ColEmerald)
						})
					}
				})
		})
		HairlineH(c)

		// Draw-Order Primitive & Batch scrubber sliders + steppers.
		renderScrubberSlider(c, scrubberSliderCfg{
			title:       "Prim",
			curVal:      scrubPrim,
			maxVal:      capSum.PrimCount,
			accent:      ColIce,
			label:       "Draw-Order Primitive Scrubber",
			testID:      "perf-prim-scrubber",
			decTestID:   "perf-prim-step-dec",
			incTestID:   "perf-prim-step-inc",
			valuePrefix: "0..",
			onSet: func(next int) {
				st.SetScrubLimit(next, -1)
			},
		})
		HairlineH(c)

		maxBatchIdx := max(len(capSum.Batches)-1, 0)
		renderScrubberSlider(c, scrubberSliderCfg{
			title:       "Batch",
			curVal:      scrubBatch,
			maxVal:      maxBatchIdx,
			disabled:    len(capSum.Batches) == 0,
			accent:      ColBlue,
			label:       "Draw-Order Batch Scrubber",
			testID:      "perf-batch-scrubber",
			decTestID:   "perf-batch-step-dec",
			incTestID:   "perf-batch-step-inc",
			valuePrefix: "#",
			onSet: func(next int) {
				st.SetScrubLimit(-1, next)
			},
		})
		HairlineH(c)

		// Dense clickable batch list (VirtualList).
		renderScrubberBatchList(c, st, capSum.Batches, scrubBatch)

		// Scene Layers strip.
		if len(capSum.Layers) > 0 {
			ui.Key(c, "layer-strip", func() {
				HairlineH(c)
				renderCaptureLayerStrip(c, st, capSum.Layers)
			})
		}
	})
}

type scrubberSliderCfg struct {
	title       string
	curVal      int
	maxVal      int
	disabled    bool
	accent      ui.Color
	label       string
	testID      string
	decTestID   string
	incTestID   string
	valuePrefix string
	onSet       func(int)
}

func renderScrubberSlider(c *ui.Ctx, cfg scrubberSliderCfg) {
	upper := max(cfg.maxVal, 0)
	desired := float64(upper)
	if cfg.curVal >= 0 {
		desired = min(max(float64(cfg.curVal), 0), float64(upper))
	}
	sliderVal := ui.Use(c, func() *ui.State[float64] {
		return ui.NewState(desired)
	})
	if sliderVal.Peek() != desired {
		sliderVal.Set(desired)
	}

	trackW := ui.Use(c, func() *ui.State[float32] {
		return ui.NewState[float32](280)
	})

	readout := fmt.Sprintf("All (%d)", upper)
	if cfg.disabled {
		readout = "None"
	} else if cfg.curVal >= 0 {
		readout = fmt.Sprintf("%s%d / %d", cfg.valuePrefix, cfg.curVal, upper)
	}

	effectiveCur := upper
	if cfg.curVal >= 0 {
		effectiveCur = min(cfg.curVal, upper)
	}

	ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Pad(ui.PadXY(10, 7)).Gap(4).Body(func() {
		ui.Row(c).W(ui.Fill).H(ui.Hug).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).Gap(6).Body(func() {
			ui.RichText(c,
				ui.TextSpan{Text: cfg.title + " ", Color: ColTextMuted},
				ui.TextSpan{Text: readout, Color: cfg.accent},
			).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))

			ui.Row(c).H(ui.Hug).Gap(4).Shrink(0).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				if upper >= 10 {
					ui.Key(c, "dec10", func() {
						renderActionPill(c, "-10", ColTextMuted, ColWell, ColBorder,
							"Decrease "+cfg.title+" by 10", cfg.decTestID+"10", func() {
								if cfg.disabled {
									return
								}
								cfg.onSet(max(effectiveCur-10, 0))
							})
					})
				}
				renderActionPill(c, "-", ColText, ColWell, ColBorder,
					"Decrease "+cfg.title, cfg.decTestID, func() {
						if cfg.disabled {
							return
						}
						cfg.onSet(max(effectiveCur-1, 0))
					})
				renderActionPill(c, "+", ColText, ColWell, ColBorder,
					"Increase "+cfg.title, cfg.incTestID, func() {
						if cfg.disabled {
							return
						}
						cfg.onSet(min(effectiveCur+1, upper))
					})
				if upper >= 10 {
					ui.Key(c, "inc10", func() {
						renderActionPill(c, "+10", ColTextMuted, ColWell, ColBorder,
							"Increase "+cfg.title+" by 10", cfg.incTestID+"10", func() {
								if cfg.disabled {
									return
								}
								cfg.onSet(min(effectiveCur+10, upper))
							})
					})
				}
			})
		})

		maxSlider := float64(max(upper, 1))
		control.Slider(c, sliderVal, func(c *ui.Ctx, parts control.SliderParts) {
			tw := trackW.Get(c)
			parts.Root.W(ui.Fill).H(ui.Px(28)).
				Align(ui.AlignStart, ui.AlignCenter).
				OnLayout(func(bounds, _ geom.RectF) {
					if bounds.W > 0 && float32(bounds.W) != trackW.Peek() {
						trackW.Set(float32(bounds.W))
					}
				})
			parts.Track.W(ui.Fill).H(ui.Px(28)).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Px(6)).Radius(3).
						Bg(ColTrackBg).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						Clip(ui.ClipRounded).
						Body(func() {
							if parts.Fraction > 0 {
								ui.Key(c, "fill", func() {
									ui.Box(c).W(ui.Pct(max(parts.Fraction, 0.005))).H(ui.Fill).Bg(cfg.accent)
								})
							}
						})
				})
			thumbCol := ColText
			if parts.Dragging {
				thumbCol = cfg.accent
			}
			thumbX := parts.Fraction * max(tw-16, 0)
			parts.Thumb.Float().Pos(thumbX, 6).Size(ui.Px(16), ui.Px(16)).Radius(8).
				Bg(thumbCol).Border(ui.Border{Width: 2, Color: cfg.accent})
		}, control.SliderOpts{
			Min:      0,
			Max:      maxSlider,
			Step:     1,
			Disabled: cfg.disabled,
			Label:    cfg.label,
			TestID:   cfg.testID,
			ValueText: func(v float64) string {
				return fmt.Sprintf("%.0f / %d", v, upper)
			},
			OnChange: func(v float64) {
				cfg.onSet(int(math.Round(v)))
			},
		})
	})
}

func renderScrubberBatchList(c *ui.Ctx, st *Store, batches []ctl.BatchSummary, scrubBatch int) {
	ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Body(func() {
		ui.Wrap(c).W(ui.Fill).H(ui.Hug).
			Bg(ColChrome).
			Pad(ui.PadXY(8, 4)).
			Gap(8).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				batchTxt := "All"
				if scrubBatch >= 0 {
					batchTxt = fmt.Sprintf("#%d", scrubBatch)
				}
				ui.RichText(c,
					ui.TextSpan{Text: "BATCHES ", Color: ColTextMuted},
					ui.TextSpan{Text: batchTxt, Color: ColBlue},
				).TextStyle(StyleSection()).NoWrap(true)

				ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
					renderBreakTag(c, "layer", ColOrange)
					renderBreakTag(c, "clip", ColAmber)
					renderBreakTag(c, "kind", ColViolet)
					renderBreakTag(c, "blend", ColCoral)
				})
			})
		HairlineH(c)

		if len(batches) == 0 {
			ui.Key(c, "empty", func() {
				ui.Row(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadXY(8, 6)).Body(func() {
					ui.Text(c, "No GPU batches recorded in capture.", StyleMonoSmall()).Fg(ColTextDim)
				})
			})
			return
		}

		ui.Key(c, "has-batches", func() {
			// Compute cumulative primitive ranges per batch.
			primStarts := make([]int, len(batches))
			running := 0
			for i, b := range batches {
				primStarts[i] = running
				running += b.PrimCount
			}

			const rowH = float32(24)
			listH := min(float32(len(batches))*rowH, 120)
			listScroll := ui.Use(c, func() *ui.ScrollState {
				return ui.NewScrollState()
			})

			if len(batches) <= 48 {
				ui.Key(c, "small-list", func() {
					pane.ScrollArea(c, listScroll, func(c *ui.Ctx) {
						ui.Col(c).W(ui.Fill).H(ui.Hug).
							Access(ui.Access{
								Role:   input.RoleList,
								Label:  "Draw-Order Batch List",
								TestID: "perf-batch-list",
							}).
							Body(func() {
								for idx, b := range batches {
									pStart := primStarts[idx]
									pEnd := pStart + max(b.PrimCount-1, 0)
									if b.PrimCount == 0 {
										pEnd = pStart
									}
									ui.Key(c, idx, func() {
										h := ui.Row(c).W(ui.Fill).H(ui.Px(rowH)).
											OnClick(func(*ui.InputEvent) {
												st.SetScrubLimit(-1, b.Index)
											})
										renderBatchRow(c, st, h, idx, b, pStart, pEnd, scrubBatch)
									})
								}
							})
					}, pane.ScrollAreaOpts{
						Axes:          ui.ScrollVertical,
						ScrollbarSize: 5,
						Label:         "Batch List Scroll",
						RenderVBar:    devScrollVBar,
					}).W(ui.Fill).H(ui.Px(listH)).Bg(ColWell)
				})
				return
			}

			ui.Key(c, "virt-list", func() {
				ver := uint64(len(batches))<<32 | uint64(uint32(scrubBatch+1))
				collection.VirtualList(c, collection.VirtualListOpts{
					Scroll:         listScroll,
					ItemCount:      len(batches),
					RowHeight:      rowH,
					ViewportHeight: listH,
					Overscan:       1,
					Version:        ver,
					Label:          "Draw-Order Batch List",
					TestID:         "perf-batch-list",
					Container: func(c *ui.Ctx) ui.Handle {
						return ui.Col(c).W(ui.Fill).H(ui.Px(listH)).Bg(ColWell)
					},
					OnActivate: func(idx int) {
						if idx >= 0 && idx < len(batches) {
							st.SetScrubLimit(-1, batches[idx].Index)
						}
					},
					RenderRow: func(c *ui.Ctx, h ui.Handle, idx int) {
						b := batches[idx]
						pStart := primStarts[idx]
						pEnd := pStart + max(b.PrimCount-1, 0)
						if b.PrimCount == 0 {
							pEnd = pStart
						}
						renderBatchRow(c, st, h, idx, b, pStart, pEnd, scrubBatch)
					},
				})
			})
		})
	})
}

func renderBatchRow(c *ui.Ctx, st *Store, h ui.Handle, idx int, b ctl.BatchSummary, pStart, pEnd, scrubBatch int) {
	breakCol := breakReasonColor(b.BreakReason)
	selected := scrubBatch == b.Index
	bg := ColPlate
	if idx%2 == 1 {
		bg = ColChrome
	}
	if selected {
		bg = ColActive
	}

	h.Bg(bg).
		HoverBg(ColHover).
		PressBg(ColActive).
		LookTransition().
		Border(ui.Border{Sides: [4]float32{0, 0, 1, 0}, Color: ColHairline}).
		Pad(ui.PadTRBL(0, 8, 0, 0)).
		Gap(6).
		Align(ui.AlignStart, ui.AlignCenter).
		Cursor(input.CursorPointer).
		Access(ui.Access{
			Role:    input.RoleButton,
			Label:   fmt.Sprintf("Batch %d %s (%d prims)", b.Index, b.Kind, b.PrimCount),
			TestID:  fmt.Sprintf("perf-batch-%d", b.Index),
			States:  input.AccessFocusable,
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if kind == input.AccessPress {
					st.SetScrubLimit(-1, b.Index)
					return true
				}
				return false
			},
		}).
		Body(func() {
			ui.Box(c).W(ui.Px(3)).H(ui.Fill).Bg(breakCol).Shrink(0)
			ui.RichText(c,
				ui.TextSpan{Text: fmt.Sprintf("#%d ", b.Index), Color: ColIce},
				ui.TextSpan{Text: b.Kind + " ", Color: KindColor(b.Kind)},
				ui.TextSpan{Text: fmt.Sprintf("%d..%d (%dp)", pStart, pEnd, b.PrimCount), Color: ColText},
			).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))

			ui.Row(c).H(ui.Hug).Gap(4).Shrink(0).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				if shortBrk := shortBreakLabel(b.BreakReason); shortBrk != "" {
					ui.Key(c, "brk", func() {
						Chip(c, shortBrk, breakCol, ColWell)
					})
				}
				Chip(c, fmt.Sprintf("L%d", b.LayerID), ColOrange, ColWell)
			})
		})
}

func shortBreakLabel(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "layer_change":
		return "layer"
	case "clip_change":
		return "clip"
	case "kind_change":
		return "kind"
	case "blend_change":
		return "blend"
	case "atlas_kind_change":
		return "atlas"
	case "atlas_page_change":
		return "page"
	case "flags_change":
		return "flags"
	case "slab_non_contiguous":
		return "slab"
	case "order_change":
		return "order"
	default:
		return strings.TrimSpace(reason)
	}
}

func renderBreakTag(c *ui.Ctx, label string, col ui.Color) {
	ui.Row(c).H(ui.Hug).Gap(3).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
		ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(2).Bg(col)
		ui.Text(c, label, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
	})
}

func breakReasonColor(reason string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "layer_change":
		return ColOrange
	case "clip_change":
		return ColAmber
	case "kind_change", "atlas_kind_change", "atlas_page_change":
		return ColViolet
	case "blend_change":
		return ColCoral
	default:
		return ColBlue
	}
}

func renderCaptureLayerStrip(c *ui.Ctx, st *Store, layers []ctl.LayerSummary) {
	ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Pad(ui.PadXY(8, 5)).Gap(4).Body(func() {
		ui.Text(c, "SCENE LAYERS", StyleSection()).Fg(ColTextMuted).NoWrap(true)
		ui.Wrap(c).W(ui.Fill).H(ui.Hug).Gap(5).Body(func() {
			for i, layer := range layers {
				layer := layer
				fg := ColOrange
				if !layer.Visible {
					fg = ColTextDim
				}
				label := fmt.Sprintf("L%d · %dp · α%.2f", layer.ID, layer.PrimCount, layer.Opacity)
				if layer.Clip != "" {
					label += " · " + layer.Clip
				}
				ui.Key(c, i, func() {
					renderActionPill(c, label, fg, ColChrome, ColHairline,
						fmt.Sprintf("Layer %d", layer.ID), fmt.Sprintf("perf-layer-%d", layer.ID), func() {
							st.JumpToLayer(layer.ID)
						})
				})
			}
		})
	})
}
