package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func init() {
	RegisterL1Tab(renderL1Tab)
}

func renderL1Tab(c *ui.Ctx, st *Store) {
	scrollSt := ui.UseScrollState(c)
	_ = st.Rev.Get(c)

	st.mu.RLock()
	l1 := st.L1State
	xray := st.Xray
	st.mu.RUnlock()

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			renderL1MetricStrip(c, l1, xray)
			renderL1SurfacePacerCard(c, l1)
			renderL1ChannelBankCard(c, l1)
			renderL1SceneStoreRDGCard(c, l1, xray)
			renderL1HitRouterCard(c, st, l1)
			renderL1ProbeWakeCard(c, l1)
		})
	}).Fill()
}

func renderL1MetricStrip(c *ui.Ctx, l1 ctl.L1Bundle, xray ctl.XrayBundle) {
	p95MS := float64(l1.Pacer.P95NS) / 1e6
	segCount := 0
	var storeVer uint64
	if l1.SceneStore != nil {
		segCount = l1.SceneStore.Segments
		storeVer = l1.SceneStore.StoreVersion
	} else if xray.SceneStore != nil {
		segCount = xray.SceneStore.Segments
		storeVer = xray.SceneStore.StoreVersion
	}
	var hoverLeases uint32
	if l1.Telemetry != nil {
		hoverLeases = l1.Telemetry.ActiveHoverLeases
	} else {
		hoverLeases = xray.Telemetry.ActiveHoverLeases
	}

	ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
		DevMetricCell(c, "FRAME SEQ", fmt.Sprintf("#%d", l1.Surface.FrameSeq), ColIce)
		DevMetricCell(c, "PACER HZ / P95", fmt.Sprintf("%.0fHz · %.2fms", max(l1.Pacer.TargetHz, 60), p95MS), ColEmerald)
		DevMetricCell(c, "CHANNELS / LEASES", fmt.Sprintf("%d / %d", len(l1.Channels), hoverLeases), ColViolet)
		DevMetricCell(c, "SCENESTORE", fmt.Sprintf("%d segs · v%d", segCount, storeVer), ColAmber)
		DevMetricCell(c, "DIRTY AREA", fmt.Sprintf("%.1f%%", l1.DirtyAreaFrac*100), ColBlue)
	})
}

func renderL1SurfacePacerCard(c *ui.Ctx, l1 ctl.L1Bundle) {
	DevCard(c, "SURFACE, PACER & RESIDENCY", icon.Cpu, true, func() {
		Chip(c, nonEmptyOr(l1.Surface.ResidencyTier, "active"), ColEmerald, ColEmeraldFill)
		if l1.Pacer.MotionActive {
			Chip(c, "motion-active", ColIce, ColIceFill)
		}
	}, func() {
		s := l1.Surface
		DevKVRow(c, "Viewport", fmt.Sprintf("%dx%d px @ %.2gx (DIP %.0fx%.0f)", s.Viewport[0], s.Viewport[1], maxScale(s.Scale), s.DIPViewport.W, s.DIPViewport.H), ColTextStrong)
		DevKVRow(c, "State", fmt.Sprintf("visible=%v  focused=%v  ax=%v (%d nodes)", s.Visible, s.Focused, s.AccessOn, s.AXNodeCount), ColText)
		DevKVRow(c, "Last Wake", nonEmptyOr(s.LastWakeReason, "none"), ColIce)
		DevKVRow(c, "Pacer Margin / Cold", fmt.Sprintf("%.2f ms · %d cold wakes · %d frames", float64(l1.Pacer.SafetyMarginNS)/1e6, l1.Pacer.ColdWakes, l1.Pacer.Frames), ColEmerald)
		if len(s.DirtyBits) > 0 {
			ui.Row(c).W(ui.Fill).Gap(4).PadXY(0, 2).Cross(ui.AlignCenter).Body(func() {
				ui.Text(c, "Dirty:", StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
				for i, db := range s.DirtyBits {
					ui.Key(c, i, func() {
						Chip(c, db, ColAmber, ColAmberFill)
					})
				}
			})
		}
		if len(s.ActiveTimers) > 0 {
			for i, tm := range s.ActiveTimers {
				if i >= 6 {
					break
				}
				ui.Key(c, tm.ID, func() {
					DevKVRow(c, fmt.Sprintf("Timer #%d (%s)", tm.ID, nonEmptyOr(tm.Name, "oneshot")),
						fmt.Sprintf("next %.1fms · repeat %.1fms", tm.NextFireMS, tm.RepeatMS), ColAmber)
				})
			}
		}
	})
}

func renderL1ChannelBankCard(c *ui.Ctx, l1 ctl.L1Bundle) {
	DevCard(c, fmt.Sprintf("CHANNELBANK TRACKS (%d)", len(l1.Channels)), icon.Zap, true, func() {
		if l1.Telemetry != nil && l1.Telemetry.ActiveHoverLeases > 0 {
			Chip(c, fmt.Sprintf("%d hover leases", l1.Telemetry.ActiveHoverLeases), ColViolet, ColVioletFill)
		}
	}, func() {
		if len(l1.Channels) == 0 {
			ui.Text(c, "No live motion or scroll channels allocated", StyleMuted()).Fg(ColTextDim)
			return
		}
		for i, ch := range l1.Channels {
			if i >= 24 {
				ui.Text(c, fmt.Sprintf("… +%d more channels", len(l1.Channels)-24), StyleMonoSmall()).Fg(ColTextDim)
				break
			}
			ui.Key(c, i, func() {
				fg := ColTextMuted
				bg := ColWell
				if ch.Active {
					fg = ColEmerald
					bg = ColEmeraldFill
				}
				ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(6, 0).Gap(6).Radius(4).Bg(bg).Cross(ui.AlignCenter).Body(func() {
					Chip(c, ch.Kind, ColIce, ColChrome)
					ui.Text(c, fmt.Sprintf("slot:%d·g%d", ch.Slot, ch.Gen), StyleMonoSmall()).Fg(fg).NoWrap()
					ui.Text(c, fmt.Sprintf("%.2f -> %.2f", ch.Value, ch.Target), StyleMonoSmall()).Fg(ColTextStrong).NoWrap()
					if ch.Velocity != 0 {
						ui.Text(c, fmt.Sprintf("v=%.1f", ch.Velocity), StyleMonoSmall()).Fg(ColViolet).NoWrap()
					}
					ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
					if ch.Dragging {
						Chip(c, "drag", ColAmber, ColAmberFill)
					}
					if ch.Bouncing {
						Chip(c, "bounce", ColCoral, ColCoralFill)
					}
					if ch.Active {
						Chip(c, "active", ColEmerald, ColWell)
					}
				})
			})
		}
	})
}

func renderL1SceneStoreRDGCard(c *ui.Ctx, l1 ctl.L1Bundle, xray ctl.XrayBundle) {
	ss := l1.SceneStore
	if ss == nil {
		ss = xray.SceneStore
	}
	var tel ctl.LavenderTelemetry
	if l1.Telemetry != nil {
		tel = *l1.Telemetry
	} else {
		tel = xray.Telemetry
	}

	DevCard(c, "SCENESTORE, GPUSCENE POOLS & RDG", icon.Layers, true, func() {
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
				ui.Key(c, i, func() {
					DevKVRow(c, fmt.Sprintf("Pass #%d %s", p.Index, p.Kind),
						fmt.Sprintf("spans [%d+%d] target %dx%d memless=%v", p.SpanStart, p.SpanCount, p.TargetW, p.TargetH, p.Memoryless), ColIce)
				})
			}
		}
	})
}

func renderL1HitRouterCard(c *ui.Ctx, st *Store, l1 ctl.L1Bundle) {
	h := l1.Hit
	DevCard(c, fmt.Sprintf("HIT ROUTER (%d REGIONS)", h.RegionCount), icon.Crosshair, true, func() {
		if h.HasPointerPos {
			Chip(c, fmt.Sprintf("(%.0f, %.0f)", h.PointerX, h.PointerY), ColIce, ColIceFill)
		}
	}, func() {
		DevKVRow(c, "Pointer States", fmt.Sprintf("hover=#%d · press=#%d · capture=#%d · focus=#%d",
			h.Hovered, h.Pressed, h.Captured, h.Focused), ColTextStrong)
		if h.ModalDepth > 0 || h.Cursor != "" {
			DevKVRow(c, "Modal / Cursor", fmt.Sprintf("modal_depth=%d (active=#%d) · cursor=%s", h.ModalDepth, h.ActiveModalID, nonEmptyOr(h.Cursor, "default")), ColAmber)
		}
		for i, ev := range h.RecentInput {
			if i >= 6 {
				break
			}
			ui.Key(c, i, func() {
				DevKVRow(c, fmt.Sprintf("#%d %s", ev.Seq, ev.Kind),
					fmt.Sprintf("outcome=%s target=#%d (%s)", ev.Outcome, ev.TargetNodeID, nonEmptyOr(ev.TargetTestID, ev.Key)), ColTextMuted)
			})
		}
	})
	_ = st
}

func renderL1ProbeWakeCard(c *ui.Ctx, l1 ctl.L1Bundle) {
	p := l1.Probe
	DevCard(c, "PROBE WAKE HISTOGRAM & SCOPE ATTRIBUTION", icon.Activity, true, func() {
		if p.JankCount > 0 {
			Chip(c, fmt.Sprintf("%d jank", p.JankCount), ColCoral, ColCoralFill)
		}
	}, func() {
		DevKVRow(c, "Frames / Wakeups", fmt.Sprintf("%d frames · %d wakeups · %d root rebuilds", p.TotalFrames, p.Wakeups, p.RootRebuilds), ColTextStrong)
		DevKVRow(c, "P50 / P95 / Max", fmt.Sprintf("%.2fms · %.2fms · %.2fms", float64(p.TotalP50NS)/1e6, float64(p.TotalP95NS)/1e6, float64(p.TotalMaxNS)/1e6), ColEmerald)
		DevKVRow(c, "Wake Breakdown", fmt.Sprintf("input=%d  motion=%d  dirty=%d  env=%d  resize=%d  explicit=%d",
			p.WakeInput, p.WakeMotion, p.WakeDirty, p.WakeEnv, p.WakeResize, p.WakeExplicit), ColTextMuted)

		for i, a := range p.Attributions {
			if i >= 8 {
				break
			}
			ui.Key(c, i, func() {
				DevKVRow(c, fmt.Sprintf("F%d Scope %d", a.Frame, a.ScopeID), strings.TrimSpace(a.Reason), ColViolet)
			})
		}
	})
}

func maxScale(s float32) float32 {
	if s <= 0 {
		return 1
	}
	return s
}
