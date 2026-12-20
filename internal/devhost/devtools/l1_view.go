package devtools

import (
	"fmt"
	"strings"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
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
	xray := st.Xray
	mot := st.Motion
	jankCount := len(filterJankFrames(st.JankBundle.Frames, st.Frames))
	st.mu.RUnlock()

	l1Scroll := ui.Use[ui.ScrollState](c)
	navMem := ui.Use[l1NavMem](c, func(s *l1NavMem) {
		s.cardY = make(map[string]float32, 6)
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
		Access(ui.Access{Role: input.RoleGroup, Label: "L1 Runtime Observability", TestID: "devtools-l1-tab"}).
		Body(func() {
			devResponsive(c, func(c *ui.Ctx, w, _ float32) {
				narrow := w < 420
				wide := w >= 580

				sections := []struct {
					key   string
					label string
					short string
				}{
					{"l1-pacer", "Pacer", "Pacer"},
					{"l1-wake", "Wakeups", "Wake"},
					{"l1-hit", "Hit Router", "Hit"},
					{"l1-motion", "Motion", "Mot"},
					{"l1-scene", "SceneStore", "Scene"},
				}

				ui.Col(c).Fill().Body(func() {
					ui.Row(c).
						W(ui.Fill).
						H(ui.Px(28)).
						Bg(ColChrome).
						PadXY(8, 2).
						Gap(4).
						Cross(ui.AlignCenter).
						Clip(ui.ClipRect).
						Body(func() {
							for i, sec := range sections {
								section := sec
								lbl := section.label
								if narrow {
									lbl = section.short
								}
								ui.Key(c, i, func() {
									DevButton(c, lbl, BtnToggle, DevButtonOpts{
										Compact:   true,
										Active:    activeSpot == section.key,
										Accent:    ColIce,
										Fill:      ColIceFill,
										TestID:    "devtools-l1-nav-" + section.key,
										AriaLabel: "Jump to " + section.label,
									}, func() {
										scrollToSection(section.key)
									}).W(ui.Flex(1))
								})
							}
						})

					HairlineH(c)

					pane.ScrollArea(c, l1Scroll, func(c *ui.Ctx) {
						ui.Col(c).
							W(ui.Fill).
							H(ui.Hug).
							Bg(ColWell).
							PadXY(10, 8).
							Gap(8).
							OnLayout(func(bounds, _ geom.RectF) {
								navMem.bodyY = float32(bounds.Y)
							}).
							Body(func() {
								ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
									navMem.cardY["l1-pacer"] = float32(b.Y)
								}).Body(func() {
									renderL1SurfacePacerCard(c, st, l1, xray, activeSpot == "l1-pacer", wide)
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
									renderL1MotionCard(c, st, l1, mot, activeSpot == "l1-motion", wide)
								})
								ui.Box(c).W(ui.Fill).H(ui.Hug).OnLayout(func(b, _ geom.RectF) {
									navMem.cardY["l1-scene"] = float32(b.Y)
								}).Body(func() {
									renderL1SceneStoreRDGCard(c, l1, xray, activeSpot == "l1-scene", wide)
								})
							})
					}, pane.ScrollAreaOpts{
						Axes:          ui.ScrollVertical,
						ScrollbarSize: 7,
						Label:         "L1 runtime scroll",
						TestID:        "devtools-l1-scroll",
						RenderVBar:    devScrollVBar,
					}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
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

func renderL1SurfacePacerCard(c *ui.Ctx, st *Store, l1 ctl.L1Bundle, xray ctl.XrayBundle, spotlight, wide bool) {
	tier := nonEmptyOr(l1.Surface.ResidencyTier, "Active")
	tierFg, tierBg := residencyBadgeColors(tier)
	hzStr := "--"
	if l1.Pacer.TargetHz > 0 {
		hzStr = fmt.Sprintf("%.0f Hz", l1.Pacer.TargetHz)
	}
	p95Str := fmt.Sprintf("%.2f ms", float64(l1.Pacer.P95NS)/1e6)

	segCount := 0
	var storeVer uint64
	if l1.SceneStore != nil {
		segCount, storeVer = l1.SceneStore.Segments, l1.SceneStore.StoreVersion
	} else if xray.SceneStore != nil {
		segCount, storeVer = xray.SceneStore.Segments, xray.SceneStore.StoreVersion
	}

	DevSpotlightCard(c, "SURFACE & FRAME PACER", icon.Cpu, true, spotlight, func() {
		ToolbarGroup(c, func() {
			DevBadge(c, tier, tierFg, tierBg, tierFg.WithAlpha(0.45))
			DevButton(c, "Sync", BtnQuiet, DevButtonOpts{
				Icon:      icon.Refresh,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-l1-refresh",
				AriaLabel: "Refresh L1 runtime state",
			}, func() {
				st.RefreshL1()
			})
			DevButton(c, "Perf", BtnSecondary, DevButtonOpts{
				Icon:      icon.Activity,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-l1-open-perf",
				AriaLabel: "Open Performance Timeline",
			}, func() {
				st.SetTab(TabPerf)
			})
		})
	}, func() {
		ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
			if wide {
				ui.Key(c, "wide", func() {
					ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
						DevMetricCell(c, "TARGET", hzStr, ColIce)
						DevMetricCell(c, "PACER P95", p95Str, ColEmerald)
						DevMetricCell(c, "COLD WAKES", fmt.Sprintf("%d", l1.Pacer.ColdWakes), ColAmber)
						DevMetricCell(c, "FRAME SEQ", fmt.Sprintf("#%d", l1.Surface.FrameSeq), ColTextStrong)
						DevMetricCell(c, "SCENESTORE", fmt.Sprintf("%dseg · v%d", segCount, storeVer), ColViolet)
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
						DevMetricCell(c, "SCENESTORE", fmt.Sprintf("%dseg · v%d", segCount, storeVer), ColViolet)
					})
				})
			}

			ui.Row(c).W(ui.Fill).H(ui.Px(20)).Gap(4).Body(func() {
				DevStatusLight(c, "Focus", l1.Surface.Focused, ColEmerald, "devtools-l1-light-focus")
				DevStatusLight(c, "Motion", l1.Pacer.MotionActive, ColAmber, "devtools-l1-light-motion")
				DevStatusLight(c, "FullDmg", l1.DirtyAreaFrac >= 0.99, ColCoral, "devtools-l1-light-fulldmg")
				DevStatusLight(c, "Dirty", len(l1.Surface.DirtyBits) > 0, ColAmber, "devtools-l1-light-dirty")
			})

			metaParts := []string{
				fmt.Sprintf("%dx%d@%.2gx (DIP %.0fx%.0f)", l1.Surface.Viewport[0], l1.Surface.Viewport[1], maxScale(l1.Surface.Scale), l1.Surface.DIPViewport.W, l1.Surface.DIPViewport.H),
				"Wake:" + nonEmptyOr(l1.Surface.LastWakeReason, "idle"),
				fmt.Sprintf("Dirty:%.1f%%", l1.DirtyAreaFrac*100),
			}
			if len(l1.Surface.DirtyBits) > 0 {
				metaParts = append(metaParts, strings.Join(l1.Surface.DirtyBits, ","))
			}
			ui.Text(c, strings.Join(metaParts, " · "), StyleMonoSmall()).W(ui.Fill).Fg(ColTextMuted).Truncate(ui.TruncateEnd)
		})
	})
}

func renderL1WakeupCard(c *ui.Ctx, st *Store, l1 ctl.L1Bundle, storedJank int, spotlight, wide bool) {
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
		ui.Row(c).W(ui.Fill).H(ui.Px(8)).Radius(4).Bg(ColWell).Border(ui.Stroke(1, ColHairline)).Clip(ui.ClipRounded).Body(func() {
			if totalWakes == 0 {
				ui.Box(c).Fill().Bg(ColTrackBg)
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

		ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(8).Body(func() {
			renderMonoKV(c, "Wakeups", fmt.Sprintf("%d", p.Wakeups), ColTextStrong)
			renderMonoKV(c, "Frames", fmt.Sprintf("%d", p.TotalFrames), ColText)
			renderMonoKV(c, "RootReb", fmt.Sprintf("%d", p.RootRebuilds), ColCoral)
			renderMonoKV(c, "P95", fmt.Sprintf("%.2fms", float64(p.TotalP95NS)/1e6), ColEmerald)
		})

		renderWakeCell := func(id int, name string, cnt uint64, col ui.Color) {
			cCol := col
			if cnt == 0 {
				cCol = ColTextDim
			}
			ui.Key(c, id, func() {
				ui.Row(c).W(ui.Flex(1)).MinW(ui.Px(0)).H(ui.Px(17)).Gap(4).Cross(ui.AlignCenter).Clip(ui.ClipRect).Body(func() {
					ui.Box(c).Size(ui.Px(5), ui.Px(5)).Radius(2.5).Bg(cCol)
					ui.Text(c, name, StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
					ui.Text(c, fmt.Sprintf("%d", cnt), StyleMonoSmall()).Fg(cCol).Truncate(ui.TruncateEnd)
				})
			})
		}
		if wide {
			ui.Key(c, "wide", func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(17)).Gap(6).Body(func() {
					for i, wk := range wakes {
						renderWakeCell(i, wk.name, wk.cnt, wk.col)
					}
				})
			})
		} else {
			ui.Key(c, "narrow", func() {
				ui.Col(c).W(ui.Fill).H(ui.Hug).Gap(3).Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Px(17)).Gap(6).Body(func() {
						for i := range 3 {
							renderWakeCell(i, wakes[i].name, wakes[i].cnt, wakes[i].col)
						}
					})
					ui.Row(c).W(ui.Fill).H(ui.Px(17)).Gap(6).Body(func() {
						for i := 3; i < 6; i++ {
							renderWakeCell(i, wakes[i].name, wakes[i].cnt, wakes[i].col)
						}
					})
				})
			})
		}

		for i, a := range p.Attributions {
			if i >= 6 {
				break
			}
			attr := a
			ui.Key(c, 100+i, func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(6, 0).Radius(3).Bg(ColWell).
					Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColHover), Spring: ui.SpringSnappy()}).
					Cursor(input.CursorPointer).
					OnClick(func(*ui.InputEvent) {
						if attr.ScopeID != 0 {
							st.JumpToScope(uint32(attr.ScopeID))
						}
					}).
					Body(func() {
						DevKVRow(c, fmt.Sprintf("F%d · S%d", attr.Frame, attr.ScopeID), strings.TrimSpace(attr.Reason), ColViolet)
					})
			})
		}
	})
}

func renderL1HitRouterCard(c *ui.Ctx, st *Store, l1 ctl.L1Bundle, spotlight, wide bool) {
	h := l1.Hit
	DevSpotlightCard(c, fmt.Sprintf("HIT ROUTER (%d REGIONS)", h.RegionCount), icon.Crosshair, true, spotlight, func() {
		if h.Cursor != "" {
			DevBadge(c, h.Cursor, ColTextMuted, ColWell, ColHairline)
		}
	}, func() {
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
		modTxt, modCol := "Modal: 0", ColTextDim
		if h.ModalDepth > 0 {
			modTxt = fmt.Sprintf("Modal: %d (#%d)", h.ModalDepth, h.ActiveModalID)
			modCol = ColCoral
		}
		ui.Row(c).W(ui.Fill).H(ui.Px(16)).Gap(8).Align(ui.AlignSpaceBetween, ui.AlignCenter).Clip(ui.ClipRect).Body(func() {
			ui.Text(c, ptrTxt, StyleMonoSmall()).Fg(ColTextMuted).Truncate(ui.TruncateEnd)
			ui.Text(c, modTxt, StyleMonoSmall()).Fg(modCol).NoWrap()
		})

		if len(h.HoveredChain) > 1 {
			ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(4).Cross(ui.AlignCenter).Clip(ui.ClipRect).Body(func() {
				ui.Text(c, "Chain:", StyleMonoSmall()).Fg(ColTextDim).NoWrap()
				limit := min(len(h.HoveredChain), 5)
				for i := range limit {
					nid := h.HoveredChain[i]
					ui.Key(c, i, func() {
						DevButton(c, fmt.Sprintf("#%d", nid), BtnQuiet, DevButtonOpts{
							Compact:   true,
							Accent:    ColIce,
							TestID:    fmt.Sprintf("devtools-l1-chain-%d", nid),
							AriaLabel: fmt.Sprintf("Inspect hovered node #%d", nid),
						}, func() {
							st.JumpToElement(nid)
						})
					})
				}
			})
		}

		if len(h.RecentInput) == 0 {
			ui.Text(c, "No recent L1 input dispatch records.", StyleMonoSmall()).Fg(ColTextDim)
			return
		}
		limit := min(len(h.RecentInput), 4)
		for i := range limit {
			ev := h.RecentInput[len(h.RecentInput)-1-i]
			outCol := ColEmerald
			lowOut := strings.ToLower(ev.Outcome)
			if strings.Contains(lowOut, "block") || strings.Contains(lowOut, "ignore") || ev.BlockedBy != "" {
				outCol = ColCoral
			}
			targetID := ev.TargetNodeID
			ui.Key(c, i, func() {
				ui.Row(c).
					W(ui.Fill).
					H(ui.Px(22)).
					PadXY(8, 0).
					Gap(6).
					Radius(CtrlRadius).
					Bg(ColWell).
					Border(ui.Stroke(1, ColHairline)).
					Align(ui.AlignSpaceBetween, ui.AlignCenter).
					Body(func() {
						ui.Row(c).Gap(5).Cross(ui.AlignCenter).Shrink(1).Body(func() {
							ui.Text(c, fmt.Sprintf("#%d", ev.Seq), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
							ui.Text(c, ev.Kind, StyleMonoSmall()).Fg(ColIce).NoWrap()
							ui.Text(c, ev.Outcome, StyleMonoSmall()).Fg(outCol).NoWrap()
							if ev.BlockedBy != "" {
								ui.Text(c, ev.BlockedBy, StyleMonoSmall()).Fg(ColCoral).Truncate(ui.TruncateEnd)
							}
						})
						if targetID != 0 {
							lbl := fmt.Sprintf("#%d", targetID)
							if ev.TargetTestID != "" {
								lbl += " " + ev.TargetTestID
							}
							DevButton(c, lbl, BtnQuiet, DevButtonOpts{
								Icon:      icon.ArrowRight,
								HasIcon:   true,
								Compact:   true,
								Accent:    ColIce,
								TestID:    fmt.Sprintf("devtools-l1-input-node-%d-%d", i, targetID),
								AriaLabel: fmt.Sprintf("Inspect node #%d", targetID),
							}, func() {
								st.JumpToElement(targetID)
							})
						}
					})
			})
		}
	})
}

func renderL1NodeLinkCell(c *ui.Ctx, st *Store, label string, nodeID uint64, fg, bg ui.Color, testID string) {
	if nodeID == 0 {
		ui.Row(c).
			W(ui.Flex(1)).
			H(ui.Px(22)).
			PadXY(7, 0).
			Radius(CtrlRadius).
			Bg(ColWell).
			Border(ui.Stroke(1, ColHairline)).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Access(ui.Access{Role: input.RoleStatus, Label: label + ": none", TestID: testID}).
			Body(func() {
				ui.Text(c, label, StyleMonoSmall()).Fg(ColTextDim).NoWrap()
				ui.Text(c, "—", StyleMonoSmall()).Fg(ColTextDim).NoWrap()
			})
		return
	}
	DevButton(c, fmt.Sprintf("%s #%d", label, nodeID), BtnToggle, DevButtonOpts{
		Icon:      icon.Layers,
		HasIcon:   true,
		Compact:   true,
		Active:    true,
		Accent:    fg,
		Fill:      bg,
		TestID:    testID,
		AriaLabel: fmt.Sprintf("Inspect %s node #%d", label, nodeID),
	}, func() {
		st.JumpToElement(nodeID)
	}).W(ui.Flex(1))
}

func renderL1MotionCard(c *ui.Ctx, st *Store, l1 ctl.L1Bundle, mot MotionClockState, spotlight, wide bool) {
	activeCnt := 0
	for _, ch := range l1.Channels {
		if ch.Active {
			activeCnt++
		}
	}
	var hoverLeases uint32
	if l1.Telemetry != nil {
		hoverLeases = l1.Telemetry.ActiveInteractiveLeases
	}
	scaleVal := mot.TimeScale
	if scaleVal <= 0 {
		scaleVal = 1
	}

	DevSpotlightCard(c, fmt.Sprintf("CHANNELBANK MOTION (%d ACTIVE / %d TOTAL)", activeCnt, len(l1.Channels)), icon.Play, true, spotlight, func() {
		ToolbarGroup(c, func() {
			pLbl, pIco := "Pause", icon.Pause
			if mot.Paused {
				pLbl, pIco = "Resume", icon.Play
			}
			DevButton(c, pLbl, BtnToggle, DevButtonOpts{
				Icon:      pIco,
				HasIcon:   true,
				Compact:   true,
				Active:    mot.Paused,
				Accent:    ColAmber,
				Fill:      ColAmberFill,
				TestID:    "devtools-l1-motion-pause",
				AriaLabel: pLbl + " motion clock",
			}, func() {
				_ = st.ToggleMotionPause()
			})
			DevButton(c, "+1f", BtnSecondary, DevButtonOpts{
				Icon:      icon.StepForward,
				HasIcon:   true,
				Compact:   true,
				TestID:    "devtools-l1-motion-step",
				AriaLabel: "Step motion clock one frame",
			}, func() {
				_ = st.StepMotion()
			})
		})
	}, func() {
		ui.Row(c).W(ui.Fill).H(ui.Px(18)).Gap(8).Body(func() {
			renderMonoKV(c, "Tracks", fmt.Sprintf("%d", len(l1.Channels)), ColIce)
			renderMonoKV(c, "Leases", fmt.Sprintf("%d", hoverLeases), ColViolet)
			renderMonoKV(c, "Scale", fmt.Sprintf("%.2gx", scaleVal), ColAmber)
		})

		if len(l1.Channels) == 0 {
			ui.Text(c, "All ChannelBank tracks settled (0 active animations).", StyleMonoSmall()).Fg(ColTextDim)
			return
		}
		limit := min(len(l1.Channels), 16)
		for i := range limit {
			tr := l1.Channels[i]
			kindCol := ColIce
			switch tr.Kind {
			case "scroll":
				kindCol = ColOrange
			case "tween":
				kindCol = ColViolet
			case "transition":
				kindCol = ColEmerald
			}
			stateTxt, stateCol := "settled", ColTextDim
			if tr.Dragging {
				stateTxt, stateCol = "dragging", ColIce
			} else if tr.Bouncing {
				stateTxt, stateCol = "bouncing", ColAmber
			} else if tr.Active {
				stateTxt, stateCol = "active", ColEmerald
			}
			ui.Key(c, i, func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(8, 0).Gap(6).Radius(CtrlRadius).Bg(ColWell).Border(ui.Stroke(1, ColHairline)).Align(ui.AlignSpaceBetween, ui.AlignCenter).Clip(ui.ClipRect).Body(func() {
					ui.Row(c).W(ui.Flex(1)).MinW(ui.Px(0)).Gap(6).Cross(ui.AlignCenter).Clip(ui.ClipRect).Body(func() {
						Chip(c, tr.Kind, kindCol, ColTrackBg)
						ui.Text(c, fmt.Sprintf("#%d:%d", tr.Slot, tr.Gen), StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
						ui.Text(c, fmt.Sprintf("%.2f → %.2f (v=%.1f)", tr.Value, tr.Target, tr.Velocity), StyleMonoSmall()).Fg(ColText).Truncate(ui.TruncateEnd)
					})
					ui.Text(c, stateTxt, StyleMonoSmall()).Fg(stateCol).NoWrap()
				})
			})
		}
	})
	_ = wide
}

func renderL1SceneStoreRDGCard(c *ui.Ctx, l1 ctl.L1Bundle, xray ctl.XrayBundle, spotlight, wide bool) {
	ss := l1.SceneStore
	if ss == nil {
		ss = xray.SceneStore
	}
	var tel ctl.RenderTelemetry
	if l1.Telemetry != nil {
		tel = *l1.Telemetry
	} else {
		tel = xray.Telemetry
	}

	DevSpotlightCard(c, "SCENESTORE, GPUSCENE POOLS & RDG", icon.Layers, true, spotlight, func() {
		cull := "CPU Cull"
		if tel.CullMode != 0 {
			cull = "GPU Cull"
		}
		Chip(c, cull, ColBlue, ColHaloSurface)
	}, func() {
		if ss != nil {
			DevKVRow(c, "Retained Store", fmt.Sprintf("%d segments · order_len=%d · version=%d · dirty_ranges=%d (full_dirty=%v)",
				ss.Segments, ss.OrderLen, ss.StoreVersion, ss.DirtyItemRange, ss.FullPoolDirty), ColAmber)
		}
		DevKVRow(c, "GPUScene Pools", fmt.Sprintf("items=%d · params=%d · xforms=%d · clips=%d · glyph_runs=%d",
			tel.ItemCount, tel.ParamCount, tel.TransformCount, tel.ClipCount, tel.GlyphRunCount), ColTextStrong)
		DevKVRow(c, "RDG & Buffers", fmt.Sprintf("memless_depth=%d · scratch=%d KB · buf_age_hits=%d · snap_build=%.2fms",
			tel.MemorylessDepth, tel.ScratchRTBytes/1024, tel.BufferAgeHits, float64(tel.SnapshotBuildNS)/1e6), ColEmerald)

		if len(xray.Passes) > 0 {
			HairlineH(c)
			for i, p := range xray.Passes {
				if i >= 12 {
					break
				}
				pass := p
				ui.Key(c, i, func() {
					DevKVRow(c, fmt.Sprintf("Pass #%d %s", pass.Index, pass.Kind),
						fmt.Sprintf("spans [%d+%d] target %dx%d memless=%v", pass.SpanStart, pass.SpanCount, pass.TargetW, pass.TargetH, pass.Memoryless), ColIce)
				})
			}
		}
	})
	_ = wide
}

func maxScale(s float32) float32 {
	if s <= 0 {
		return 1
	}
	return s
}
