package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func init() {
	RegisterL1Tab(renderL1Tab)
}

type l1NavMem struct {
	bodyY       float32
	cardY       map[string]float32
	lastJumpRev uint64
}

func renderL1Tab(c *ui.Ctx, st *Store) {
	if c == nil || st == nil {
		return
	}
	_ = st.Rev.Get(c)
	var jumpFocus JumpFocus
	if st.JumpFocus != nil {
		jumpFocus = st.JumpFocus.Get(c)
	}
	st.mu.RLock()
	l1 := st.L1State
	jankCount := len(st.JankBundle.Frames)
	st.mu.RUnlock()

	l1Scroll := ui.Use(c, func() *ui.ScrollState {
		return ui.NewScrollState()
	})
	navMem := ui.Use(c, func() *l1NavMem {
		return &l1NavMem{cardY: make(map[string]float32, 6)}
	})

	activeSpot := ""
	if jumpFocus.Tab == TabL1 && jumpFocus.TargetKey != "" {
		activeSpot = jumpFocus.TargetKey
		if jumpFocus.Rev != navMem.lastJumpRev {
			navMem.lastJumpRev = jumpFocus.Rev
			if y, ok := navMem.cardY[activeSpot]; ok {
				l1Scroll.ScrollTo(0, max(y-navMem.bodyY, 0))
			}
		}
	}

	scrollToSection := func(sec string) {
		if y, ok := navMem.cardY[sec]; ok {
			l1Scroll.ScrollTo(0, max(y-navMem.bodyY, 0))
		}
	}

	ui.Col(c).
		Fill().
		Bg(ColWell).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "L1 Runtime Observability",
			TestID: "devtools-l1-tab",
		}).
		Body(func() {
			ui.Responsive(c, func(c *ui.Ctx, w, _ float32) {
				_ = st.Rev.Get(c)
				if st.JumpFocus != nil {
					_ = st.JumpFocus.Get(c)
				}
				narrow := w < 380
				wide := w >= 580

				ui.Col(c).Fill().Body(func() {
					// Fixed single-line section jump bar for fast L1 navigation across Pacer, Wakeups, Hit, Motion, Bindings.
					sections := []struct {
						key   string
						label string
						short string
					}{
						{"l1-pacer", "Pacer", "Pacer"},
						{"l1-wake", "Wakeups", "Wake"},
						{"l1-hit", "Hit Router", "Hit"},
						{"l1-motion", "Motion", "Mot"},
						{"l1-bindings", "Bindings", "Bind"},
						{"l1-gpuio", "GPU IO", "GPU"},
					}
					ui.Row(c).
						W(ui.Fill).
						H(ui.Px(26)).
						Bg(ColChrome).
						Pad(ui.PadXY(8, 2)).
						Gap(4).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							for i, sec := range sections {
								sec := sec
								lbl := sec.label
								if narrow {
									lbl = sec.short
								}
								isSpot := activeSpot == sec.key
								ui.Key(c, i, func() {
									DevButton(c, lbl, BtnToggle, DevButtonOpts{
										Compact:   true,
										Active:    isSpot,
										Accent:    ColIce,
										Fill:      ColIceFill,
										TestID:    "devtools-l1-nav-" + sec.key,
										AriaLabel: "Jump to " + sec.label,
									}, func() {
										scrollToSection(sec.key)
									}).W(ui.Flex(1)).MinW(ui.Px(0))
								})
							}
						})
					HairlineH(c)

					pane.ScrollArea(c, l1Scroll, func(c *ui.Ctx) {
						ui.Col(c).
							W(ui.Fill).
							H(ui.Hug).
							Bg(ColWell).
							Pad(ui.PadXY(10, 6)).
							Gap(6).
							OnLayout(func(bounds, _ geom.RectF) {
								navMem.bodyY = float32(bounds.Y)
							}).
							Body(func() {
								ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
									navMem.cardY["l1-pacer"] = float32(b.Y)
								}).Body(func() {
									renderL1SurfacePacerCard(c, st, l1, activeSpot == "l1-pacer", wide)
								})
								ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
									navMem.cardY["l1-wake"] = float32(b.Y)
								}).Body(func() {
									renderL1WakeupCard(c, st, l1, jankCount, activeSpot == "l1-wake", wide)
								})
								ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
									navMem.cardY["l1-hit"] = float32(b.Y)
								}).Body(func() {
									renderL1HitRouterCard(c, st, l1, activeSpot == "l1-hit", wide)
								})
								ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
									navMem.cardY["l1-motion"] = float32(b.Y)
								}).Body(func() {
									renderL1MotionCard(c, st, l1, activeSpot == "l1-motion", wide)
								})
								ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
									navMem.cardY["l1-bindings"] = float32(b.Y)
								}).Body(func() {
									renderL1BindingsCard(c, st, l1, activeSpot == "l1-bindings", wide)
								})
								ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
									navMem.cardY["l1-gpuio"] = float32(b.Y)
								}).Body(func() {
									renderL1GPUIO(c, l1, activeSpot == "l1-gpuio", wide)
								})
							})
					}, pane.ScrollAreaOpts{
						Axes:          ui.ScrollVertical,
						ScrollbarSize: 7,
						Label:         "L1 runtime scroll",
						TestID:        "devtools-l1-scroll",
						RenderVBar:    devScrollVBar,
					}).W(ui.Fill).H(ui.Flex(1))
				})
			})
		})
}

func residencyBadgeColors(tier string) (fg, bg ui.Color) {
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case "active", "residencyactive":
		return ColEmerald, ColEmeraldFill
	case "tier1a", "residencytier1a":
		return ColIce, ColIceFill
	case "tier1b", "residencytier1b":
		return ColAmber, ColAmberFill
	case "hidden", "residencyhidden":
		return ColTextMuted, ColWell
	case "lowmemory", "residencylowmemory":
		return ColCoral, ColCoralFill
	default:
		return ColIce, ColIceFill
	}
}

func renderL1SurfacePacerCard(c *ui.Ctx, st *Store, l1 ctl.L1StateResult, spotlight, wide bool) {
	tier := l1.Surface.ResidencyTier
	if tier == "" {
		tier = "Active"
	}
	tierFg, tierBg := residencyBadgeColors(tier)
	hzStr := "--"
	if l1.Pacer.TargetHz > 0 {
		hzStr = fmt.Sprintf("%.0f Hz", l1.Pacer.TargetHz)
	}
	p95Str := fmt.Sprintf("%.2f ms", float64(l1.Pacer.P95NS)/1e6)

	DevSpotlightCard(c, "SURFACE & FRAME PACER", icon.Cpu, true, spotlight, func() {
		ToolbarGroup(c, func() {
			DevBadge(c, tier, tierFg, tierBg, tierFg.WithAlpha(0.45))
			DevButton(c, "Refresh", BtnQuiet, DevButtonOpts{
				Icon:      icon.Refresh,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-l1-refresh",
				AriaLabel: "Refresh L1 runtime state",
			}, func() {
				_ = st.RefreshL1()
			})
			DevButton(c, "Perf", BtnSecondary, DevButtonOpts{
				Icon:      icon.Activity,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-l1-open-perf",
				AriaLabel: "Open Performance Timeline",
			}, func() {
				st.ActiveTab.Set(TabPerf)
				_ = st.RefreshPerf()
			})
		})
	}, func() {
		// Static-width KPI layout: 1x5 when wide, 3+2 when narrow (zero live reflow).
		ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
			if wide {
				ui.Key(c, "wide", func() {
					ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
						DevMetricCell(c, "TARGET", hzStr, ColIce)
						DevMetricCell(c, "PACER P95", p95Str, ColEmerald)
						DevMetricCell(c, "COLD WAKES", fmt.Sprintf("%d", l1.Pacer.ColdWakes), ColAmber)
						DevMetricCell(c, "FRAME SEQ", fmt.Sprintf("#%d", l1.Surface.FrameSeq), ColTextStrong)
						DevMetricCell(c, "L0 SCENE", fmt.Sprintf("%dp / %db", l1.Scene.Primitives, l1.Scene.Batches), ColViolet)
					})
				})
			} else {
				ui.Key(c, "narrow", func() {
					ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
						DevMetricCell(c, "TARGET", hzStr, ColIce)
						DevMetricCell(c, "PACER P95", p95Str, ColEmerald)
						DevMetricCell(c, "COLD WAKES", fmt.Sprintf("%d", l1.Pacer.ColdWakes), ColAmber)
					})
					ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
						DevMetricCell(c, "FRAME SEQ", fmt.Sprintf("#%d", l1.Surface.FrameSeq), ColTextStrong)
						DevMetricCell(c, "L0 SCENE", fmt.Sprintf("%dp / %db", l1.Scene.Primitives, l1.Scene.Batches), ColViolet)
					})
				})
			}

			// Fixed 4-slot status light bar: lights animate in place without mount/unmount reflow.
			ui.Row(c).W(ui.Fill).H(ui.Px(20)).Gap(4).Body(func() {
				DevStatusLight(c, "Focus", l1.Surface.Focused, ColEmerald, "devtools-l1-light-focus")
				DevStatusLight(c, "Motion", l1.Pacer.MotionActive, ColAmber, "devtools-l1-light-motion")
				DevStatusLight(c, "FullDmg", l1.Scene.FullDamage, ColCoral, "devtools-l1-light-fulldmg")
				DevStatusLight(c, "Dirty", len(l1.Surface.DirtyBits) > 0, ColAmber, "devtools-l1-light-dirty")
			})

			// Fixed 1-line surface/wake/dirty metadata strip.
			metaParts := []string{
				fmt.Sprintf("%dx%d@%.1fx", l1.Surface.Viewport[0], l1.Surface.Viewport[1], max(l1.Surface.Scale, 1)),
			}
			if l1.Surface.LastWakeReason != "" {
				metaParts = append(metaParts, "Wake:"+l1.Surface.LastWakeReason)
			} else {
				metaParts = append(metaParts, "Wake:idle")
			}
			if l1.Scene.FullDamage {
				metaParts = append(metaParts, "Dmg:full")
			} else {
				metaParts = append(metaParts, fmt.Sprintf("Dmg:%d", l1.Scene.DamageRects))
			}
			if len(l1.Surface.DirtyBits) > 0 {
				metaParts = append(metaParts, strings.Join(l1.Surface.DirtyBits, ","))
			}
			ui.Row(c).W(ui.Fill).H(ui.Px(16)).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				ui.Text(c, strings.Join(metaParts, " · "), StyleMonoSmall()).
					W(ui.Fill).Fg(ColTextMuted).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
			})
		})
	})
}

func renderL1WakeupCard(c *ui.Ctx, st *Store, l1 ctl.L1StateResult, storedJank int, spotlight, wide bool) {
	p := l1.Probe
	wakes := []struct {
		name string
		cnt  uint64
		col  ui.Color
	}{
		{"Input", p.WakeInput, ColIce},
		{"Motion", p.WakeMotion, ColEmerald},
		{"Dirty", p.WakeDirty, ColAmber},
		{"Env", p.WakeEnv, ColViolet},
		{"Resize", p.WakeResize, ColOrange},
		{"Explicit", p.WakeExplicit, ColBlue},
	}
	var totalWakes uint64
	for _, w := range wakes {
		totalWakes += w.cnt
	}

	jankNum := max(int(p.JankCount), storedJank)
	jankCol, jankFill := ColEmerald, ColEmeraldFill
	if jankNum > 0 {
		jankCol, jankFill = ColCoral, ColCoralFill
	}

	DevSpotlightCard(c, "WAKEUP & REBUILD ATTRIBUTION", icon.Zap, true, spotlight, func() {
		DevButton(c, fmt.Sprintf("%d Jank", jankNum), BtnToggle, DevButtonOpts{
			Icon:      icon.Flame,
			HasIcon:   jankNum > 0,
			Compact:   true,
			Active:    true,
			Accent:    jankCol,
			Fill:      jankFill,
			TestID:    "devtools-l1-open-jank",
			AriaLabel: "Inspect Jank in Performance tab",
		}, func() {
			st.JumpToJank(0)
		})
	}, func() {
		// Proportional wake reason distribution bar.
		ui.Row(c).W(ui.Fill).H(ui.Px(8)).
			Radius(4).
			Bg(ColWell).
			Border(ui.Border{Width: 1, Color: ColHairline}).
			Clip(ui.ClipRounded).
			Body(func() {
				if totalWakes == 0 {
					ui.Key(c, "empty", func() {
						ui.Box(c).W(ui.Fill).H(ui.Fill).Bg(ColTrackBg)
					})
					return
				}
				for i, w := range wakes {
					if w.cnt == 0 {
						continue
					}
					ui.Key(c, i, func() {
						ui.Box(c).W(ui.Flex(float32(w.cnt))).H(ui.Fill).Bg(w.col)
					})
				}
			})

		// Compact fixed-slot summary + wake breakdown (zero wrap reflow).
		ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(8).Body(func() {
			renderFixedKVCell(c, "Wakeups", fmt.Sprintf("%d", p.Wakeups), ColTextStrong)
			renderFixedKVCell(c, "Frames", fmt.Sprintf("%d", p.TotalFrames), ColText)
			renderFixedKVCell(c, "RootReb", fmt.Sprintf("%d", p.RootRebuilds), ColCoral)
		})

		renderWakeLegendCell := func(id int, name string, cnt uint64, col ui.Color) {
			cCol := col
			if cnt == 0 {
				cCol = ColTextDim
			}
			ui.Key(c, id, func() {
				ui.Row(c).W(ui.Flex(1)).MinW(ui.Px(0)).H(ui.Px(17)).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					ui.Box(c).Size(ui.Px(5), ui.Px(5)).Radius(2.5).Bg(cCol).Shrink(0)
					ui.Text(c, name, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true).Shrink(0)
					ui.Text(c, fmt.Sprintf("%d", cnt), StyleMonoSmall()).Fg(cCol).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
				})
			})
		}
		if wide {
			ui.Key(c, "wide", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(17)).Gap(6).Body(func() {
					for i, wk := range wakes {
						renderWakeLegendCell(i, wk.name, wk.cnt, wk.col)
					}
				})
			})
		} else {
			ui.Key(c, "narrow", func() {
				ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(3).Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Px(17)).Gap(6).Body(func() {
						for i := 0; i < 3; i++ {
							renderWakeLegendCell(i, wakes[i].name, wakes[i].cnt, wakes[i].col)
						}
					})
					ui.Row(c).W(ui.Fill).H(ui.Px(17)).Gap(6).Body(func() {
						for i := 3; i < 6; i++ {
							renderWakeLegendCell(i, wakes[i].name, wakes[i].cnt, wakes[i].col)
						}
					})
				})
			})
		}
	})
}

func renderL1HitRouterCard(c *ui.Ctx, st *Store, l1 ctl.L1StateResult, spotlight, wide bool) {
	h := l1.Hit
	DevSpotlightCard(c, fmt.Sprintf("HIT ROUTER (%d REGIONS)", h.RegionCount), icon.Crosshair, true, spotlight, func() {
		if h.Cursor != "" {
			ui.Key(c, "cur", func() {
				DevBadge(c, h.Cursor, ColTextMuted, ColWell, ColHairline)
			})
		}
	}, func() {
		// Responsive fixed grid for hit router targets: 1x4 when wide, 2x2 when narrow (zero reflow).
		if wide {
			ui.Key(c, "wide", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(6).Body(func() {
					renderL1NodeLinkCell(c, st, "Hover", h.Hovered, ColIce, ColIceFill, "devtools-l1-hit-hovered")
					renderL1NodeLinkCell(c, st, "Focus", h.Focused, ColEmerald, ColEmeraldFill, "devtools-l1-hit-focused")
					renderL1NodeLinkCell(c, st, "Press", h.Pressed, ColAmber, ColAmberFill, "devtools-l1-hit-pressed")
					renderL1NodeLinkCell(c, st, "Capt", h.Captured, ColViolet, ColVioletFill, "devtools-l1-hit-captured")
				})
			})
		} else {
			ui.Key(c, "narrow", func() {
				ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(5).Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(6).Body(func() {
						renderL1NodeLinkCell(c, st, "Hover", h.Hovered, ColIce, ColIceFill, "devtools-l1-hit-hovered")
						renderL1NodeLinkCell(c, st, "Focus", h.Focused, ColEmerald, ColEmeraldFill, "devtools-l1-hit-focused")
					})
					ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(6).Body(func() {
						renderL1NodeLinkCell(c, st, "Press", h.Pressed, ColAmber, ColAmberFill, "devtools-l1-hit-pressed")
						renderL1NodeLinkCell(c, st, "Capt", h.Captured, ColViolet, ColVioletFill, "devtools-l1-hit-captured")
					})
				})
			})
		}

		ptrTxt := "Pointer: —"
		if h.HasPointerPos {
			ptrTxt = fmt.Sprintf("Pointer: (%.0f, %.0f)", h.PointerX, h.PointerY)
		}
		modTxt := "Modal: 0"
		modCol := ColTextDim
		if h.ModalDepth > 0 {
			modTxt = fmt.Sprintf("Modal: %d (#%d)", h.ModalDepth, h.ActiveModalID)
			modCol = ColCoral
		}
		ui.Row(c).W(ui.Fill).H(ui.Px(16)).Gap(8).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Text(c, ptrTxt, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
			ui.Text(c, modTxt, StyleMonoSmall()).Fg(modCol).NoWrap(true).Shrink(0)
		})

		if len(h.HoveredChain) > 1 {
			ui.Key(c, "chain", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					ui.Text(c, "Chain:", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Shrink(0)
					limit := min(len(h.HoveredChain), 4)
					for i := 0; i < limit; i++ {
						nid := h.HoveredChain[i]
						ui.Key(c, i, func() {
							DevButton(c, fmt.Sprintf("#%d", nid), BtnQuiet, DevButtonOpts{
								Compact:   true,
								Accent:    ColIce,
								TestID:    fmt.Sprintf("devtools-l1-chain-%d", nid),
								AriaLabel: fmt.Sprintf("Inspect hovered node #%d", nid),
							}, func() {
								st.JumpToElement(nid)
							}).Shrink(1).MinW(ui.Px(0))
						})
					}
				})
			})
		}

		if len(h.RecentInput) == 0 {
			ui.Key(c, "empty", func() {
				ui.Text(c, "No recent L1 input dispatch records.", StyleMonoSmall()).
					W(ui.Fill).Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
			})
			return
		}
		ui.Key(c, "recent", func() {
			limit := min(len(h.RecentInput), 4)
			for i := 0; i < limit; i++ {
				ev := h.RecentInput[len(h.RecentInput)-1-i]
				outCol := ColEmerald
				if strings.Contains(strings.ToLower(ev.Outcome), "block") || strings.Contains(strings.ToLower(ev.Outcome), "ignore") || ev.BlockedBy != "" {
					outCol = ColAmber
				}
				targetID := ev.TargetNodeID
				ui.Key(c, i, func() {
					row := ui.Row(c).
						W(ui.Fill).
						H(ui.Px(20)).
						Pad(ui.PadTRBL(0, 8, 0, 8)).
						Gap(6).
						Radius(CtrlRadius).
						Bg(ColWell).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						HoverBg(ColHover).
						LookTransition().
						Align(ui.AlignSpaceBetween, ui.AlignCenter)
					row.Body(func() {
						ui.Row(c).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
							ui.Text(c, fmt.Sprintf("#%d", ev.Seq), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
							ui.Text(c, ev.Kind, StyleMonoSmall()).Fg(ColIce).NoWrap(true)
							ui.Text(c, ev.Outcome, StyleMonoSmall()).Fg(outCol).NoWrap(true)
							if ev.BlockedBy != "" {
								ui.Key(c, "blk", func() {
									ui.Text(c, ev.BlockedBy, StyleMonoSmall()).Fg(ColCoral).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
								})
							}
						})
						if targetID != 0 {
							lbl := fmt.Sprintf("#%d", targetID)
							if ev.TargetTestID != "" {
								lbl += " " + ev.TargetTestID
							}
							ui.Key(c, "tgt", func() {
								DevButton(c, lbl, BtnQuiet, DevButtonOpts{
									Icon:      icon.ArrowRight,
									HasIcon:   true,
									Compact:   true,
									Accent:    ColIce,
									TestID:    fmt.Sprintf("devtools-l1-input-node-%d-%d", i, targetID),
									AriaLabel: fmt.Sprintf("Inspect node #%d", targetID),
								}, func() {
									st.JumpToElement(targetID)
								}).Shrink(0)
							})
						} else {
							ui.Key(c, "none", func() {
								ui.Text(c, "—", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Shrink(0)
							})
						}
					})
				})
			}
		})
	})
}

func renderL1NodeLinkCell(c *ui.Ctx, st *Store, label string, nodeID uint64, fg, bg ui.Color, testID string) {
	if nodeID == 0 {
		ui.Key(c, "empty", func() {
			ui.Row(c).
				W(ui.Flex(1)).
				MinW(ui.Px(0)).
				H(ui.Px(22)).
				Pad(ui.PadTRBL(0, 7, 0, 7)).
				Radius(CtrlRadius).
				Bg(ColWell).
				Border(ui.Border{Width: 1, Color: ColHairline}).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Access(ui.Access{
					Role:   input.RoleStatus,
					Label:  label + ": none",
					TestID: testID,
				}).
				Body(func() {
					ui.Text(c, label, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Shrink(0)
					ui.Text(c, "—", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Shrink(0)
				})
		})
		return
	}
	ui.Key(c, "btn", func() {
		DevButton(c, fmt.Sprintf("%s #%d", label, nodeID), BtnToggle, DevButtonOpts{
			Icon:      icon.ExternalLink,
			HasIcon:   true,
			Compact:   true,
			Active:    true,
			Accent:    fg,
			Fill:      bg,
			TestID:    testID,
			AriaLabel: fmt.Sprintf("Select %s node #%d in Elements", label, nodeID),
		}, func() {
			st.JumpToElement(nodeID)
		}).W(ui.Flex(1)).MinW(ui.Px(0))
	})
}

func renderL1MotionCard(c *ui.Ctx, st *Store, l1 ctl.L1StateResult, spotlight, wide bool) {
	m := l1.Motion
	DevSpotlightCard(c, fmt.Sprintf("MOTION TRACKS (%d ACTIVE)", m.ActiveCount), icon.Play, true, spotlight, func() {
		ToolbarGroup(c, func() {
			pLbl, pIco := "Pause", icon.Pause
			if m.Paused {
				pLbl, pIco = "Resume", icon.Play
			}
			DevButton(c, pLbl, BtnToggle, DevButtonOpts{
				Icon:      pIco,
				HasIcon:   true,
				Compact:   true,
				Active:    m.Paused,
				Accent:    ColAmber,
				Fill:      ColAmberFill,
				TestID:    "devtools-l1-motion-pause",
				AriaLabel: pLbl + " motion clock",
			}, func() {
				_ = st.ToggleMotionPause()
				_ = st.RefreshL1()
			})
			DevButton(c, "+1f", BtnSecondary, DevButtonOpts{
				Icon:      icon.StepForward,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-l1-motion-step",
				AriaLabel: "Step motion clock one frame",
			}, func() {
				_ = st.StepMotion()
				_ = st.RefreshL1()
			})
		})
	}, func() {
		scaleVal := m.TimeScale
		if scaleVal <= 0 {
			scaleVal = 1
		}
		if wide {
			ui.Key(c, "wide", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(6).Body(func() {
					renderFixedKVCell(c, "Spr", fmt.Sprintf("%d", m.Springs), ColIce)
					renderFixedKVCell(c, "Twn", fmt.Sprintf("%d", m.Tweens), ColViolet)
					renderFixedKVCell(c, "Scr", fmt.Sprintf("%d", m.Scrolls), ColOrange)
					renderFixedKVCell(c, "Trn", fmt.Sprintf("%d", m.Transitions), ColEmerald)
					renderFixedKVCell(c, "Stp", fmt.Sprintf("%d", m.Steppers), ColBlue)
					renderFixedKVCell(c, "Scale", fmt.Sprintf("%.2fx", scaleVal), ColAmber)
				})
			})
		} else {
			ui.Key(c, "narrow", func() {
				ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(3).Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(6).Body(func() {
						renderFixedKVCell(c, "Springs", fmt.Sprintf("%d", m.Springs), ColIce)
						renderFixedKVCell(c, "Tweens", fmt.Sprintf("%d", m.Tweens), ColViolet)
						renderFixedKVCell(c, "Scrolls", fmt.Sprintf("%d", m.Scrolls), ColOrange)
					})
					ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(6).Body(func() {
						renderFixedKVCell(c, "Trans", fmt.Sprintf("%d", m.Transitions), ColEmerald)
						renderFixedKVCell(c, "Steps", fmt.Sprintf("%d", m.Steppers), ColBlue)
						renderFixedKVCell(c, "Scale", fmt.Sprintf("%.2fx", scaleVal), ColAmber)
					})
				})
			})
		}

		if len(m.Tracks) == 0 {
			ui.Key(c, "empty", func() {
				ui.Text(c, "All motion tracks settled (0 active animations).", StyleMonoSmall()).
					W(ui.Fill).Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
			})
			return
		}
		ui.Key(c, "tracks", func() {
			limit := min(len(m.Tracks), 12)
			for i := 0; i < limit; i++ {
				tr := m.Tracks[i]
				kindCol := ColIce
				switch tr.Kind {
				case "scroll":
					kindCol = ColOrange
				case "tween":
					kindCol = ColViolet
				case "transition":
					kindCol = ColEmerald
				case "stepper":
					kindCol = ColBlue
				}
				stateTxt := "settled"
				stateCol := ColTextDim
				if tr.Active {
					stateTxt = "active"
					stateCol = ColEmerald
				}
				if tr.Dragging {
					stateTxt = "dragging"
					stateCol = ColIce
				} else if tr.Bouncing {
					stateTxt = "bouncing"
					stateCol = ColAmber
				}
				ui.Key(c, i, func() {
					ui.Row(c).
						W(ui.Fill).
						H(ui.Px(20)).
						Pad(ui.PadTRBL(0, 8, 0, 8)).
						Gap(6).
						Radius(CtrlRadius).
						Bg(ColWell).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						HoverBg(ColHover).
						LookTransition().
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							ui.Row(c).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
								DevBadge(c, tr.Kind, kindCol, ColTrackBg, ColHairline)
								ui.Text(c, fmt.Sprintf("#%d:%d", tr.Slot, tr.Gen), StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
								ui.Text(c, fmt.Sprintf("%.2f → %.2f (v=%.1f)", tr.Value, tr.Target, tr.Velocity), StyleMonoSmall()).
									Fg(ColText).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
							})
							ui.Text(c, stateTxt, StyleMonoSmall()).Fg(stateCol).NoWrap(true).Shrink(0)
						})
				})
			}
		})
	})
}

func renderL1BindingsCard(c *ui.Ctx, st *Store, l1 ctl.L1StateResult, spotlight, wide bool) {
	b := l1.Bindings
	DevSpotlightCard(c, fmt.Sprintf("REACTIVE BINDINGS (EPOCH %d)", b.Epoch), icon.Layers, true, spotlight, func() {
		DevBadge(c, fmt.Sprintf("%d pending scopes", b.PendingScopeCount), ColAmber, ColAmberFill, ColAmber.WithAlpha(0.45))
	}, func() {
		if wide {
			ui.Key(c, "wide", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(6).Body(func() {
					renderFixedKVCell(c, "Tok", fmt.Sprintf("%d", b.Tokens), ColText)
					renderFixedKVCell(c, "Look", fmt.Sprintf("%d/%d", b.ActiveLooks, b.Looks), ColIce)
					renderFixedKVCell(c, "Scl", fmt.Sprintf("%d/%d", b.ActiveScalars, b.Scalars), ColViolet)
					renderFixedKVCell(c, "Exp", fmt.Sprintf("%d/%d", b.ActiveExprs, b.Exprs), ColBlue)
					renderFixedKVCell(c, "Col", fmt.Sprintf("%d", b.Colors), ColEmerald)
					renderFixedKVCell(c, "Lnk", fmt.Sprintf("%d/%d", b.ActiveLinks, b.Links), ColAmber)
				})
			})
		} else {
			ui.Key(c, "narrow", func() {
				ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(3).Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(6).Body(func() {
						renderFixedKVCell(c, "Tok", fmt.Sprintf("%d", b.Tokens), ColText)
						renderFixedKVCell(c, "Looks", fmt.Sprintf("%d/%d", b.ActiveLooks, b.Looks), ColIce)
						renderFixedKVCell(c, "Scalars", fmt.Sprintf("%d/%d", b.ActiveScalars, b.Scalars), ColViolet)
					})
					ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(6).Body(func() {
						renderFixedKVCell(c, "Exprs", fmt.Sprintf("%d/%d", b.ActiveExprs, b.Exprs), ColBlue)
						renderFixedKVCell(c, "Colors", fmt.Sprintf("%d", b.Colors), ColEmerald)
						renderFixedKVCell(c, "Links", fmt.Sprintf("%d/%d", b.ActiveLinks, b.Links), ColAmber)
					})
				})
			})
		}

		if len(b.PendingScopeIDs) > 0 {
			ui.Key(c, "pending-scopes", func() {
				ui.Wrap(c).W(ui.Fill).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					ui.Text(c, "Pending:", StyleMonoSmall()).Fg(ColAmber).NoWrap(true)
					for i, sid := range b.PendingScopeIDs {
						sid := sid
						ui.Key(c, i, func() {
							DevButton(c, fmt.Sprintf("S%d", sid), BtnToggle, DevButtonOpts{
								Compact:   true,
								Active:    true,
								Accent:    ColAmber,
								Fill:      ColAmberFill,
								TestID:    fmt.Sprintf("devtools-l1-scope-%d", sid),
								AriaLabel: fmt.Sprintf("Jump to Scope S%d in Elements", sid),
							}, func() {
								st.JumpToScope(sid)
							})
						})
					}
				})
			})
		}

		if len(l1.Probe.Attributions) > 0 {
			ui.Key(c, "attr-scopes", func() {
				ui.Wrap(c).W(ui.Fill).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					ui.Text(c, "Recent Rebuilds:", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
					start := max(len(l1.Probe.Attributions)-10, 0)
					for i := len(l1.Probe.Attributions) - 1; i >= start; i-- {
						a := l1.Probe.Attributions[i]
						sid := a.ScopeID
						ui.Key(c, i, func() {
							DevButton(c, fmt.Sprintf("S%d · %s", sid, a.Reason), BtnSecondary, DevButtonOpts{
								Compact:   true,
								TestID:    fmt.Sprintf("devtools-l1-attr-scope-%d", sid),
								AriaLabel: fmt.Sprintf("Jump to rebuilt Scope S%d", sid),
							}, func() {
								st.JumpToScope(sid)
							})
						})
					}
				})
			})
		}
	})
}

// renderFixedKVCell draws an equal-width compact mono label/value pair with zero wrap reflow.
func renderFixedKVCell(c *ui.Ctx, label, value string, valCol ui.Color) {
	ui.Row(c).W(ui.Flex(1)).MinW(ui.Px(0)).H(ui.Px(18)).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
		ui.Text(c, label, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Shrink(0)
		ui.Text(c, value, StyleMonoSmall()).Fg(valCol).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
	})
}

func renderL1GPUIO(c *ui.Ctx, l1 ctl.L1StateResult, spotlight, wide bool) {
	g := l1.GPUIO
	backend := nonEmptyOr(g.Caps.Backend, "unknown")
	DevSpotlightCard(c, "GPU IO & CUSTOM INTEROP", icon.Layers, true, spotlight, func() {
		DevBadge(c, backend, ColIce, ColIceFill, ColIce.WithAlpha(0.45))
	}, func() {
		ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(5).
			Access(ui.Access{
				Role:   input.RoleGroup,
				Label:  "GPU IO and Custom Material Interop",
				TestID: "devtools-l1-gpuio-card",
			}).
			Body(func() {
				customStr := fmt.Sprintf("%d (%db)", g.CustomPrimCount, g.CustomBatchCount)
				customShort := fmt.Sprintf("%d", g.CustomPrimCount)
				if g.LayerEffectPasses > 0 {
					customStr = fmt.Sprintf("%d (%db/%dfx)", g.CustomPrimCount, g.CustomBatchCount, g.LayerEffectPasses)
					customShort = fmt.Sprintf("%d+%dfx", g.CustomPrimCount, g.LayerEffectPasses)
				}
				if wide {
					ui.Key(c, "wide", func() {
						ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
							DevMetricCell(c, "EXT TEX", fmt.Sprintf("%d (w:%d)", len(g.ExternalTextures), g.TotalTextureWatchers), ColIce)
							DevMetricCell(c, "MATERIALS", fmt.Sprintf("%d (ret:%d)", len(g.Materials), g.RetiredMaterials), ColViolet)
							DevMetricCell(c, "EXPORTS", fmt.Sprintf("%d", len(g.ExportPasses)), ColEmerald)
							DevMetricCell(c, "CUSTOM DRAWS", customStr, ColAmber)
						})
					})
				} else {
					ui.Key(c, "narrow", func() {
						ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
							DevMetricCell(c, "EXT TEX", fmt.Sprintf("%d (w:%d)", len(g.ExternalTextures), g.TotalTextureWatchers), ColIce)
							DevMetricCell(c, "MATERIALS", fmt.Sprintf("%d", len(g.Materials)), ColViolet)
						})
						ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
							DevMetricCell(c, "EXPORTS", fmt.Sprintf("%d", len(g.ExportPasses)), ColEmerald)
							DevMetricCell(c, "CUSTOM DRAWS", customShort, ColAmber)
						})
					})
				}

				ui.Row(c).W(ui.Fill).H(ui.Px(20)).Gap(4).Body(func() {
					DevStatusLight(c, "ExtTex", g.Caps.ExternalTexture, ColIce, "devtools-l1-gpuio-exttex")
					DevStatusLight(c, "YCbCr", g.Caps.ExternalYCbCr, ColEmerald, "devtools-l1-gpuio-ycbcr")
					DevStatusLight(c, "Export", g.Caps.SubtreeExport, ColViolet, "devtools-l1-gpuio-export")
					DevStatusLight(c, "Custom", g.Caps.CustomShaders, ColAmber, "devtools-l1-gpuio-custom")
				})

				const maxRows = 4
				if len(g.ExternalTextures) > 0 {
					ui.Key(c, "tex-list", func() {
						n := min(len(g.ExternalTextures), maxRows)
						ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(2).Body(func() {
							ui.Text(c, "External Textures", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
							for i := range n {
								et := g.ExternalTextures[i]
								cs := ""
								if et.ColorSpace != "" {
									cs = " · " + et.ColorSpace + "/" + et.Range
								}
								line := fmt.Sprintf("#%d g%d · %dx%d · %s · %s%s · w:%d",
									et.ID, et.Gen, et.Width, et.Height, et.Kind, et.Format, cs, et.WatcherCount)
								ui.Key(c, i, func() {
									ui.Row(c).W(ui.Fill).H(ui.Px(16)).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
										ui.Text(c, line, StyleMonoSmall()).W(ui.Fill).Fg(ColText).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
									})
								})
							}
							if len(g.ExternalTextures) > maxRows {
								ui.Key(c, "more", func() {
									ui.Text(c, fmt.Sprintf("+%d more textures", len(g.ExternalTextures)-maxRows), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
								})
							}
						})
					})
				}

				if len(g.Materials) > 0 {
					ui.Key(c, "mat-list", func() {
						n := min(len(g.Materials), maxRows)
						ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(2).Body(func() {
							ui.Text(c, "Custom Materials", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
							for i := range n {
								mt := g.Materials[i]
								bks := "none"
								if len(mt.Backends) > 0 {
									bks = strings.Join(mt.Backends, ",")
								}
								bdTag := ""
								if mt.ReadsBackdrop {
									bdTag = " · [backdrop]"
								}
								line := fmt.Sprintf("#%d g%d · %s (%s) · tex:%d%s · [%s]",
									mt.ID, mt.Gen, mt.Name, mt.BlendMode, mt.ExpectsTextures, bdTag, bks)
								ui.Key(c, i, func() {
									ui.Row(c).W(ui.Fill).H(ui.Px(16)).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
										ui.Text(c, line, StyleMonoSmall()).W(ui.Fill).Fg(ColViolet).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
									})
								})
							}
							if len(g.Materials) > maxRows {
								ui.Key(c, "more", func() {
									ui.Text(c, fmt.Sprintf("+%d more materials", len(g.Materials)-maxRows), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
								})
							}
						})
					})
				}

				if len(g.ExportPasses) > 0 {
					ui.Key(c, "exp-list", func() {
						n := min(len(g.ExportPasses), maxRows)
						ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(2).Body(func() {
							ui.Text(c, "Export Passes", StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
							for i := range n {
								ep := g.ExportPasses[i]
								mode := "mirror"
								if ep.ExportOnly {
									mode = "export_only"
								}
								line := fmt.Sprintf("exp#%d · L%d · %dx%d · %s",
									ep.ExportID, ep.LayerID, ep.Width, ep.Height, mode)
								ui.Key(c, i, func() {
									ui.Row(c).W(ui.Fill).H(ui.Px(16)).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
										ui.Text(c, line, StyleMonoSmall()).W(ui.Fill).Fg(ColEmerald).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
									})
								})
							}
							if len(g.ExportPasses) > maxRows {
								ui.Key(c, "more", func() {
									ui.Text(c, fmt.Sprintf("+%d more exports", len(g.ExportPasses)-maxRows), StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
								})
							}
						})
					})
				}
			})
	})
}

// renderL1LensList renders a compact L1 runtime & scopes explorer inside Elements left pane when LensL1 is active.
func renderL1LensList(c *ui.Ctx, st *Store) {
	st.mu.RLock()
	l1 := st.L1State
	st.mu.RUnlock()

	l1LensScroll := ui.Use(c, func() *ui.ScrollState {
		return ui.NewScrollState()
	})

	ui.Col(c).Fill().Body(func() {
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(28)).
			Pad(ui.PadTRBL(0, 8, 0, 8)).
			Gap(6).
			Bg(ColWell).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				tier := nonEmptyOr(l1.Surface.ResidencyTier, "Active")
				ui.Text(c, fmt.Sprintf("L1 · %s · %d tracks · %d hits", tier, l1.Motion.ActiveCount, l1.Hit.RegionCount), StyleMonoSmall()).
					Fg(ColIce).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
				ToolbarGroup(c, func() {
					DevButton(c, "Sync", BtnQuiet, DevButtonOpts{
						Icon:      icon.Refresh,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-lens-l1-refresh",
						AriaLabel: "Refresh L1 runtime state",
					}, func() {
						_ = st.RefreshL1()
					})
					DevButton(c, "L1 Tab", BtnSecondary, DevButtonOpts{
						Icon:      icon.Cpu,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-lens-l1-open-tab",
						AriaLabel: "Open full L1 Runtime tab",
					}, func() {
						st.JumpToL1()
					})
				})
			})
		HairlineH(c)

		pane.ScrollArea(c, l1LensScroll, func(c *ui.Ctx) {
			ui.Col(c).W(ui.Fill).Pad(ui.PadXY(8, 8)).Gap(8).Body(func() {
				renderL1HitRouterCard(c, st, l1, false, false)
				renderL1BindingsCard(c, st, l1, false, false)
				renderL1MotionCard(c, st, l1, false, false)
			})
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 6,
			Label:         "L1 lens explorer",
			TestID:        "devtools-l1-lens-scroll",
			RenderVBar:    devScrollVBar,
		}).W(ui.Fill).H(ui.Flex(1))
	})
}

// renderNodeL1SubTab renders the L1 Runtime inspector sub-tab for the selected L2 node.
func renderNodeL1SubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	st.mu.RLock()
	l1 := st.L1State
	st.mu.RUnlock()

	nodeID := uint64(node.ID)
	isHovered := l1.Hit.Hovered == nodeID
	if !isHovered {
		for _, hid := range l1.Hit.HoveredChain {
			if hid == nodeID {
				isHovered = true
				break
			}
		}
	}
	isPressed := l1.Hit.Pressed == nodeID
	isFocused := l1.Hit.Focused == nodeID
	isCaptured := l1.Hit.Captured == nodeID

	ui.Col(c).W(ui.Fill).Gap(8).Body(func() {
		DevCard(c, "L1 HIT ROUTER & SCOPE", icon.Cpu, true, func() {
			DevButton(c, "Sync", BtnQuiet, DevButtonOpts{
				Icon:      icon.Refresh,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-insp-l1-refresh",
				AriaLabel: "Refresh L1 state for node",
			}, func() {
				_ = st.RefreshL1()
			})
		}, func() {
			ui.Wrap(c).W(ui.Fill).Gap(5).Body(func() {
				if isHovered {
					ui.Key(c, "h", func() {
						DevBadge(c, "Hovered", ColIce, ColIceFill, ColIce.WithAlpha(0.5))
					})
				}
				if isFocused {
					ui.Key(c, "f", func() {
						DevBadge(c, "Focused", ColEmerald, ColEmeraldFill, ColEmerald.WithAlpha(0.5))
					})
				}
				if isPressed {
					ui.Key(c, "p", func() {
						DevBadge(c, "Pressed", ColAmber, ColAmberFill, ColAmber.WithAlpha(0.5))
					})
				}
				if isCaptured {
					ui.Key(c, "c", func() {
						DevBadge(c, "Captured", ColViolet, ColVioletFill, ColViolet.WithAlpha(0.5))
					})
				}
				if !isHovered && !isFocused && !isPressed && !isCaptured {
					ui.Key(c, "idle", func() {
						DevBadge(c, "Router: Idle", ColTextDim, ColWell, ColHairline)
					})
				}
			})

			ui.Col(c).W(ui.Fill).Gap(2).Body(func() {
				renderPropKV(c, "scopeID", fmt.Sprintf("S%d", node.ScopeID), ColAmber)
				renderPropKV(c, "rebuilds", fmt.Sprintf("%d", node.RebuildCount), ColNum)
				renderPropKV(c, "residency", nonEmptyOr(l1.Surface.ResidencyTier, "Active"), ColEmerald)
				renderPropKV(c, "activeMotions", fmt.Sprintf("%d", l1.Motion.ActiveCount), ColIce)
				renderPropKV(c, "bindingLinks", fmt.Sprintf("%d/%d", l1.Bindings.ActiveLinks, l1.Bindings.Links), ColViolet)
			})
		})

		ui.Wrap(c).W(ui.Fill).Gap(6).Body(func() {
			DevButton(c, "Open L1 Runtime →", BtnPrimary, DevButtonOpts{
				Icon:      icon.Cpu,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-insp-open-l1",
				AriaLabel: "Open L1 Runtime tab",
			}, func() {
				st.JumpToL1()
			})
			if node.LayerID != 0 {
				lid := node.LayerID
				ui.Key(c, "open-l0", func() {
					DevButton(c, fmt.Sprintf("Inspect L%d →", lid), BtnSecondary, DevButtonOpts{
						Icon:      icon.Layers,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-insp-l1-open-l0",
						AriaLabel: fmt.Sprintf("Jump to Layer L%d", lid),
					}, func() {
						st.JumpToLayer(lid)
					})
				})
			}
		})
	})
}
