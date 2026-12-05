package devtools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func findCaptureForFrame(rec probe.FrameRecord, jank ctl.JankBundleResult, captures []ctl.FrameCaptureSummary) (uint64, bool) {
	for _, jf := range jank.Frames {
		if jf.CaptureID != 0 && ((rec.Seq != 0 && jf.Seq == rec.Seq) || (rec.Timestamp > 0 && jf.TimestampNS == rec.Timestamp.Nanoseconds())) {
			return jf.CaptureID, true
		}
	}
	if rec.Timestamp > 0 {
		ts := rec.Timestamp.Nanoseconds()
		for _, cp := range captures {
			if cp.CaptureID != 0 && cp.TimestampNS == ts {
				return cp.CaptureID, true
			}
		}
	}
	if rec.Flags&probe.FrameFlagJank != 0 && len(captures) > 0 && captures[0].CaptureID != 0 {
		return captures[0].CaptureID, true
	}
	return 0, false
}

func jankEntryKey(entry ctl.JankFrameEntry, idx int) uint64 {
	if entry.Seq != 0 {
		return entry.Seq
	}
	if entry.TimestampNS > 0 {
		return uint64(entry.TimestampNS)
	}
	return uint64(idx + 1)
}

func renderJankTriageSection(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], snap perfSnapshot) {
	thr := snap.jank.ThresholdMS
	if thr <= 0 {
		thr = 16.6
	}
	outCol, outBg := ColEmerald, ColEmeraldFill
	if len(snap.jank.Frames) > 0 {
		outCol, outBg = ColCoral, ColCoralFill
	}
	var selJankSeq uint64
	if st.SelectedJankSeq != nil {
		selJankSeq = st.SelectedJankSeq.Peek()
	}

	DevCard(c.KeyStr("sec-jank"), fmt.Sprintf("JANK OUTLIERS > %.1fms", thr), icon.Flame, true, func() {
		DevBadge(c.KeyStr("cnt"), fmt.Sprintf("%d outliers", len(snap.jank.Frames)), outCol, outBg, outCol.WithAlpha(0.45))
	}, func() {
		if len(snap.jank.Frames) == 0 {
			ui.Row(c.KeyStr("no-jank")).W(ui.Fill).H(ui.Hug).Gap(6).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					icon.Icon(c.KeyStr("ok-ico"), icon.Check, icon.IconOpts{Size: 13, Color: ColEmerald}).Shrink(0)
					ui.Text(c, "No slow frames captured above budget.", StyleMonoSmall()).
						Fg(ColTextDim).Shrink(1).MinW(ui.Px(0))
				})
			return
		}

		for i, entry := range snap.jank.Frames {
			key := jankEntryKey(entry, i)
			isSel := selJankSeq != 0 && key == selJankSeq
			renderJankRow(c.KeyInt(i), st, subView, snap, i, key, entry, isSel)
			if isSel {
				renderJankWaterfallDetailCard(c.KeyStr(fmt.Sprintf("wf-%d", key)), st, subView, snap, entry, thr)
			}
			if i+1 < len(snap.jank.Frames) {
				HairlineH(c.KeyStr("jank-sep-" + strconv.Itoa(i)))
			}
		}
	})
}

func renderJankRow(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], snap perfSnapshot, idx int, key uint64, entry ctl.JankFrameEntry, selected bool) {
	totalMS := float64(entry.TotalNS) / 1e6
	phases := []struct {
		name string
		ns   int64
		col  ui.Color
	}{
		{"Build", entry.BuildNS, ColIce},
		{"Layout", entry.LayoutNS, ColViolet},
		{"Commit", entry.CommitNS, ColBlue},
		{"Compile", entry.CompileNS, ColAmber},
		{"GPU", entry.RenderNS, ColEmerald},
	}

	topName := "GPU"
	var topNS int64
	for _, ph := range phases {
		if ph.ns > topNS {
			topNS = ph.ns
			topName = ph.name
		}
	}

	bg := ColPlate
	if selected {
		bg = ColActive
	}
	chev := icon.ChevronRight
	if selected {
		chev = icon.ChevronDown
	}

	toggleSelect := func() {
		if selected {
			st.SelectJank(0)
		} else {
			st.SelectJank(key)
		}
	}

	ui.Col(c).W(ui.Fill).H(ui.Hug).
		Bg(bg).
		HoverBg(ColHover).
		PressBg(ColActive).
		FocusBorder(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.7)}).
		LookTransition().
		Radius(CtrlRadius).
		Pad(ui.PadXY(8, 7)).
		Gap(5).
		Focusable().
		Cursor(input.CursorPointer).
		Access(ui.Access{
			Role:    input.RoleButton,
			Label:   fmt.Sprintf("Inspect Jank Frame %d", key),
			TestID:  fmt.Sprintf("perf-jank-card-%d", key),
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if kind == input.AccessPress {
					toggleSelect()
					return true
				}
				return false
			},
		}).
		OnClick(func(*ui.InputEvent) {
			toggleSelect()
		}).
		Body(func() {
			ui.Row(c.KeyStr("top")).W(ui.Fill).H(ui.Hug).Gap(6).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.Row(c.KeyStr("meta-grp")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
						icon.Icon(c.KeyStr("chev"), chev, icon.IconOpts{
							Size:  12,
							Color: ColTextMuted,
						}).Shrink(0)
						ui.RichText(c.KeyStr("meta"),
							ui.TextSpan{Text: fmt.Sprintf("Seq #%d ", key), Color: ColTextStrong},
							ui.TextSpan{Text: fmt.Sprintf("%.2fms ", totalMS), Color: ColCoral},
							ui.TextSpan{Text: fmt.Sprintf("· Peak %s (%.1fms) · %dp/%db", topName, float64(topNS)/1e6, entry.PrimCount, entry.BatchCount), Color: ColTextMuted},
						).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
					})

					if entry.CaptureID != 0 {
						DevButton(c.KeyStr("inspect"), fmt.Sprintf("Cap #%d", entry.CaptureID), BtnToggle, DevButtonOpts{
							Icon:      icon.Film,
							HasIcon:   true,
							Compact:   true,
							Active:    true,
							Accent:    ColIce,
							Fill:      ColIceFill,
							StopProp:  true,
							TestID:    fmt.Sprintf("perf-jank-inspect-%d", entry.CaptureID),
							AriaLabel: fmt.Sprintf("Inspect in X-Ray #%d", entry.CaptureID),
						}, func() {
							st.JumpToCapture(entry.CaptureID)
							subView.Set(perfSubScrubber)
						})
					}
				})

			if entry.Cause != "" {
				ui.Text(c.KeyStr("cause"), entry.Cause, StyleMonoSmall()).
					Fg(ColAmber).NoWrap(true).Truncate(ui.TruncateEnd).W(ui.Fill)
			}

			// Proportional 4px phase micro-bar.
			ui.Row(c.KeyStr("phase-bar")).W(ui.Fill).H(ui.Px(4)).
				Radius(2).
				Bg(ColWell).
				Clip(ui.ClipRounded).
				Body(func() {
					hasPos := false
					for pi, ph := range phases {
						if ph.ns <= 0 {
							continue
						}
						hasPos = true
						ui.Box(c.KeyInt(pi)).W(ui.Flex(float32(ph.ns))).H(ui.Fill).Bg(ph.col)
					}
					if !hasPos {
						ui.Box(c.KeyStr("none")).W(ui.Fill).H(ui.Fill).Bg(ColCoral.WithAlpha(0.45))
					}
				})

			if len(entry.DirtyScopes) > 0 {
				ui.Wrap(c.KeyStr("scopes")).W(ui.Fill).H(ui.Hug).Gap(4).Body(func() {
					for si, scope := range entry.DirtyScopes {
						scope := scope
						DevButton(c.KeyInt(si), scope, BtnSecondary, DevButtonOpts{
							Compact:   true,
							StopProp:  true,
							TestID:    fmt.Sprintf("perf-jank-scope-%d-%d", idx, si),
							AriaLabel: "Scope " + scope,
						}, func() {
							selectScopeNodeOrFilter(st, snap.nodes, scope)
						})
					}
				})
			}
		})
}

func synthesizeJankCause(entry ctl.JankFrameEntry) string {
	if entry.Cause != "" {
		return entry.Cause
	}
	parts := make([]string, 0, 3)
	if entry.RootRebuild {
		parts = append(parts, "Root rebuild")
	} else if entry.RebuiltScopes > 0 {
		parts = append(parts, fmt.Sprintf("%d rebuilt scopes", entry.RebuiltScopes))
	}
	if entry.WakeReason != "" && entry.WakeReason != "none" {
		parts = append(parts, "Wake:"+entry.WakeReason)
	}
	if entry.FullDamage {
		parts = append(parts, "Full damage")
	}
	if entry.BlurPasses > 0 {
		parts = append(parts, fmt.Sprintf("%d blur passes", entry.BlurPasses))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("Frame exceeded budget with %dp / %db", entry.PrimCount, entry.BatchCount)
	}
	return strings.Join(parts, " · ")
}

func renderJankWaterfallDetailCard(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], snap perfSnapshot, entry ctl.JankFrameEntry, thr float64) {
	totalNS := entry.TotalNS
	if totalNS <= 0 {
		totalNS = entry.InputNS + entry.AnimateNS + entry.BuildNS + entry.LayoutNS + entry.CommitNS + entry.CompileNS + entry.RenderNS + entry.AccessNS
	}
	totalMS := float64(totalNS) / 1e6
	overMS := max(totalMS-thr, 0)

	type wfPhase struct {
		name string
		ns   int64
		col  ui.Color
	}
	phases := make([]wfPhase, 0, 8)
	if entry.InputNS > 0 {
		phases = append(phases, wfPhase{"Input", entry.InputNS, ColTextMuted})
	}
	if entry.AnimateNS > 0 {
		phases = append(phases, wfPhase{"Animate", entry.AnimateNS, ColLife})
	}
	phases = append(phases,
		wfPhase{"Build", entry.BuildNS, ColIce},
		wfPhase{"Layout", entry.LayoutNS, ColViolet},
		wfPhase{"Commit", entry.CommitNS, ColBlue},
		wfPhase{"Compile", entry.CompileNS, ColAmber},
		wfPhase{"GPU Render", entry.RenderNS, ColEmerald},
	)
	if entry.AccessNS > 0 {
		phases = append(phases, wfPhase{"Access", entry.AccessNS, ColOrange})
	}

	ui.Col(c).
		W(ui.Fill).
		H(ui.Hug).
		Bg(ColChrome).
		Pad(ui.PadXY(10, 9)).
		Gap(7).
		Radius(CtrlRadius).
		Border(ui.Border{Width: 1, Color: ColCoral.WithAlpha(0.75)}).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  fmt.Sprintf("Jank Waterfall Frame %d", entry.Seq),
			TestID: "perf-jank-waterfall",
		}).
		Body(func() {
			ui.Row(c.KeyStr("wf-hdr")).W(ui.Fill).H(ui.Hug).Gap(6).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.RichText(c.KeyStr("wf-title"),
						ui.TextSpan{Text: fmt.Sprintf("WATERFALL · Seq #%d ", entry.Seq), Color: ColIce},
						ui.TextSpan{Text: fmt.Sprintf("%.2fms ", totalMS), Color: ColCoral},
						ui.TextSpan{Text: fmt.Sprintf("(+%.2fms > %.1fms)", overMS, thr), Color: ColTextMuted},
					).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))

					DevIconButton(c.KeyStr("wf-close"), icon.Close, BtnQuiet, DevButtonOpts{
						Compact:   true,
						StopProp:  true,
						TestID:    "perf-jank-waterfall-close",
						AriaLabel: "Close Waterfall Detail",
					}, func() {
						st.SelectJank(0)
					}).Shrink(0)
				})

			// Root-cause banner.
			ui.Row(c.KeyStr("wf-cause")).W(ui.Fill).H(ui.Hug).Pad(ui.PadXY(8, 5)).Gap(6).
				Radius(CtrlRadius-1).
				Bg(ColCoralFill.WithAlpha(0.65)).
				Border(ui.Border{Width: 1, Color: ColCoral.WithAlpha(0.4)}).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					icon.Icon(c.KeyStr("ico"), icon.AlertTriangle, icon.IconOpts{Size: 13, Color: ColCoral}).Shrink(0)
					ui.Text(c.KeyStr("txt"), synthesizeJankCause(entry), StyleMonoSmall()).
						Fg(ColTextStrong).Shrink(1).MinW(ui.Px(0))
				})

			for pi, ph := range phases {
				pct := float32(0)
				if totalNS > 0 && ph.ns > 0 {
					pct = min(max(float32(ph.ns)/float32(totalNS), 0.02), 1)
				}
				phMS := float64(ph.ns) / 1e6
				pctWhole := float64(0)
				if totalNS > 0 {
					pctWhole = float64(ph.ns) * 100.0 / float64(totalNS)
				}
				ui.Row(c.KeyInt(100+pi)).W(ui.Fill).H(ui.Px(17)).Gap(6).
					Align(ui.AlignStart, ui.AlignCenter).
					Body(func() {
						ui.Text(c.KeyStr("n"), ph.name, StyleMonoSmall()).W(ui.Px(74)).Fg(ColTextMuted).NoWrap(true).Shrink(0)
						ui.Row(c.KeyStr("trk")).W(ui.Flex(1)).MinW(ui.Px(40)).H(ui.Px(7)).
							Radius(3).Bg(ColWell).Border(ui.Border{Width: 1, Color: ColHairline}).Clip(ui.ClipRounded).
							Body(func() {
								if pct > 0 {
									ui.Box(c.KeyStr("fill")).W(ui.Pct(pct)).H(ui.Fill).Bg(ph.col)
								}
							})
						ui.Text(c.KeyStr("v"), fmt.Sprintf("%.2fms (%2.0f%%)", phMS, pctWhole), StyleMonoSmall()).
							W(ui.Px(82)).Fg(ph.col).NoWrap(true).Shrink(0)
					})
			}

			// L1 & L0 Signal Badges + Clickable Scope IDs.
			ui.Wrap(c.KeyStr("wf-sigs")).W(ui.Fill).H(ui.Hug).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				renderMonoKV(c.KeyStr("wf-pb"), "Scene", fmt.Sprintf("%dp / %db", entry.PrimCount, entry.BatchCount), ColTextStrong)
				if entry.ResidencyTier != "" {
					DevBadge(c.KeyStr("wf-res"), "Res:"+entry.ResidencyTier, ColEmerald, ColEmeraldFill, ColEmerald.WithAlpha(0.4))
				}
				if entry.UploadedBytes > 0 {
					DevBadge(c.KeyStr("wf-up"), "Up:"+fmtBytes(entry.UploadedBytes), ColAmber, ColAmberFill, ColAmber.WithAlpha(0.4))
				}
				if entry.ClipTiers != [4]uint16{} {
					DevBadge(c.KeyStr("wf-cl"), fmt.Sprintf("Clips %d/%d/%d/%d", entry.ClipTiers[0], entry.ClipTiers[1], entry.ClipTiers[2], entry.ClipTiers[3]), ColViolet, ColVioletFill, ColViolet.WithAlpha(0.4))
				}
				for si, sid := range entry.ScopeIDs {
					sid := sid
					DevButton(c.KeyInt(2000+si), fmt.Sprintf("Scope S%d", sid), BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    true,
						Accent:    ColAmber,
						Fill:      ColAmberFill,
						StopProp:  true,
						TestID:    fmt.Sprintf("perf-waterfall-scope-%d", sid),
						AriaLabel: fmt.Sprintf("Inspect Scope S%d in Elements", sid),
					}, func() {
						st.JumpToScope(sid)
					})
				}
			})

			ui.Wrap(c.KeyStr("wf-acts")).W(ui.Fill).H(ui.Hug).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				if entry.CaptureID != 0 {
					DevButton(c.KeyStr("wf-cap"), fmt.Sprintf("Scrub L0 Cap #%d", entry.CaptureID), BtnPrimary, DevButtonOpts{
						Icon:      icon.Film,
						HasIcon:   true,
						Compact:   true,
						StopProp:  true,
						TestID:    "perf-waterfall-inspect-cap",
						AriaLabel: "Inspect in Draw-Order Scrubber",
					}, func() {
						st.JumpToCapture(entry.CaptureID)
						subView.Set(perfSubScrubber)
					})
				} else {
					DevButton(c.KeyStr("wf-snap"), "Snap L0 Frame", BtnPrimary, DevButtonOpts{
						Icon:      icon.Camera,
						HasIcon:   true,
						Compact:   true,
						StopProp:  true,
						TestID:    "perf-waterfall-snap-l0",
						AriaLabel: "Capture L0 Frame",
					}, func() {
						_ = st.CaptureFrameNow()
						subView.Set(perfSubScrubber)
					})
				}
				DevButton(c.KeyStr("wf-l1"), "L1 Runtime", BtnSecondary, DevButtonOpts{
					Icon:      icon.Cpu,
					HasIcon:   true,
					Compact:   true,
					StopProp:  true,
					TestID:    "perf-waterfall-l1",
					AriaLabel: "Open L1 Runtime tab",
				}, func() {
					target := "l1-pacer"
					if entry.RootRebuild || entry.RebuiltScopes > 0 || entry.WakeReason != "" {
						target = "l1-wake"
					}
					st.JumpToL1Section(target, fmt.Sprintf("Perf Jank #%d", entry.Seq))
				})
				DevButton(c.KeyStr("wf-atlas"), "Atlas Memory", BtnSecondary, DevButtonOpts{
					Icon:      icon.Grid,
					HasIcon:   true,
					Compact:   true,
					StopProp:  true,
					TestID:    "perf-waterfall-atlas",
					AriaLabel: "Open Atlas Memory",
				}, func() {
					st.JumpToAtlas(fmt.Sprintf("Perf Jank #%d", entry.Seq))
				})
				if len(snap.nodes) > 0 {
					firstID := uint64(snap.nodes[0].ID)
					DevButton(c.KeyStr("wf-elem"), "Elements", BtnQuiet, DevButtonOpts{
						Icon:      icon.Layers,
						HasIcon:   true,
						Compact:   true,
						StopProp:  true,
						TestID:    "perf-waterfall-elements",
						AriaLabel: "Jump to Elements Tree",
					}, func() {
						id := st.SelectedNodeID.Peek()
						if id == 0 {
							id = firstID
						}
						st.JumpToElement(id)
					})
				}
			})
		})
}

func selectScopeNodeOrFilter(st *Store, nodes []ui.DevNodeInfo, scope string) {
	if st == nil {
		return
	}
	for _, n := range nodes {
		if n.TestID == scope || n.Label == scope {
			jumpToElementNode(st, uint64(n.ID))
			return
		}
	}
	trimmed := strings.TrimPrefix(scope, "node:")
	if id, err := strconv.ParseUint(trimmed, 10, 64); err == nil && id != 0 {
		jumpToElementNode(st, id)
		return
	}
	st.TreeFilter.Set(scope)
	st.ActiveTab.Set(TabElements)
}
