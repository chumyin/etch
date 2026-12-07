package ctlcmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ekesti/etch/cmd/etch/internal/term"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func formatCapabilitiesHuman(data json.RawMessage, st term.Styler) string {
	var caps ctl.Capabilities
	if err := json.Unmarshal(data, &caps); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Capabilities"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d commands)", len(caps.Commands))))

	fmt.Fprintf(&b, "  %-12s live_host=%s  attached_panel=%s  frame_capture=%s  explain_pixel=%s  state_vault=%s  screenshot=%s  chain=%s  rules=%s",
		st.Gray("features:"),
		formatBoolFlag(st, caps.LiveHost),
		formatBoolFlag(st, caps.AttachedPanel),
		formatBoolFlag(st, caps.FrameCapture),
		formatBoolFlag(st, caps.ExplainPixel),
		formatBoolFlag(st, caps.StateVault),
		formatBoolFlag(st, caps.Screenshot),
		formatBoolFlag(st, caps.Chain),
		formatBoolFlag(st, caps.Rules),
	)
	if len(caps.Commands) > 0 {
		cmds := make([]string, len(caps.Commands))
		for i, c := range caps.Commands {
			cmds[i] = st.Cyan(c)
		}
		fmt.Fprintf(&b, "\n  %-12s %s", st.Gray("commands:"), strings.Join(cmds, ", "))
	}
	return b.String()
}

func formatAuditLayoutHuman(data json.RawMessage, st term.Styler, limit int) string {
	if !hasJSONKey(data, "node_count", "issues") {
		return ""
	}
	var res ctl.AuditLayoutResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Layout Audit"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d nodes, %d issues)", res.NodeCount, len(res.Issues))))
	if len(res.Issues) == 0 {
		fmt.Fprintf(&b, "  %s", st.BoldGreen("no layout issues detected"))
		return b.String()
	}

	shown, total := sliceLeading(res.Issues, limit)
	fmt.Fprintf(&b, "  %s\n", st.Gray("KIND              NODE    TARGET              BOUNDS              DETAIL"))
	for _, iss := range shown {
		kindRaw := fmt.Sprintf("%-16s", term.TruncateEnd(iss.Kind, 16))
		kindStr := st.Yellow(kindRaw)
		if strings.Contains(iss.Kind, "overflow") || strings.Contains(iss.Kind, "clip") || strings.Contains(iss.Kind, "overlap") {
			kindStr = st.BoldRed(kindRaw)
		}
		nodeStr := st.Bold(fmt.Sprintf("%-6s", fmt.Sprintf("#%d", iss.NodeID)))
		target := formatTargetLabel(iss.TestID, iss.Label)
		var targetStr string
		if target == "" {
			targetStr = st.Dim(fmt.Sprintf("%-18s", "-"))
		} else {
			targetStr = st.Cyan(fmt.Sprintf("%-18s", term.TruncateEnd(target, 18)))
		}
		bounds := formatRect(iss.Bounds)
		detail := term.TruncateEnd(iss.Detail, 60)
		if iss.ParentBounds.W > 0 || iss.ParentBounds.H > 0 {
			detail += " " + st.Dim("(parent "+formatRect(iss.ParentBounds)+")")
		}
		fmt.Fprintf(&b, "  %s  %s  %s  %-18s  %s\n",
			kindStr,
			nodeStr,
			targetStr,
			bounds,
			detail,
		)
	}
	if len(shown) < total {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatAuditIdleHuman(data json.RawMessage, st term.Styler) string {
	if !hasJSONKey(data, "idle", "active_motions", "pending_scopes", "blockers") {
		return ""
	}
	var res ctl.AuditIdleResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	stateBadge := st.BoldYellow("BUSY")
	if res.Idle {
		stateBadge = st.BoldGreen("IDLE")
	}
	fmt.Fprintf(&b, "%s  %s\n", st.BoldCyan("Idle Audit"), stateBadge)
	tasksSeg := ""
	if res.ActiveTasks > 0 {
		tasksSeg = fmt.Sprintf("  active_tasks=%d", res.ActiveTasks)
	}
	if res.ActiveTimers > 0 {
		tasksSeg += fmt.Sprintf("  active_timers=%d", res.ActiveTimers)
	}
	fmt.Fprintf(&b, "  %-12s active_motions=%d  pending_scopes=%d%s  blockers=%d",
		st.Gray("counters:"), res.ActiveMotions, res.PendingScopes, tasksSeg, len(res.Blockers),
	)
	if len(res.Blockers) > 0 {
		fmt.Fprintf(&b, "\n  %s\n", st.Gray("blockers:"))
		for _, blk := range res.Blockers {
			detail := ""
			if blk.Detail != "" {
				detail = "  " + st.Dim(term.TruncateEnd(blk.Detail, 60))
			}
			fmt.Fprintf(&b, "    • [%s] %s%s\n", st.Yellow(blk.Kind), st.Bold(blk.ID), detail)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatAuditParityHuman(data json.RawMessage, st term.Styler) string {
	if !hasJSONKey(data, "pixel_checked", "unrendered_overwrites", "max_delta") {
		return ""
	}
	var res ctl.AuditParityResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	badge := st.BoldRed("FAIL")
	if res.OK {
		badge = st.BoldGreen("OK")
	}
	fmt.Fprintf(&b, "%s  %s\n", st.BoldCyan("GPU Parity Audit"), badge)
	fmt.Fprintf(&b, "  %-12s backend=%s  viewport=%dx%d @ %.2gx\n",
		st.Gray("target:"), res.Backend, res.Viewport[0], res.Viewport[1], res.Scale,
	)
	if res.PixelChecked {
		fmt.Fprintf(&b, "  %-12s max_delta=%d  mismatched=%d/%d (%.2f%%)",
			st.Gray("pixels:"), res.MaxDelta, res.MismatchPixels, res.TotalPixels, res.MismatchPct,
		)
		if res.MismatchPixels > 0 {
			fmt.Fprintf(&b, "  first=(%d,%d) got=%v want=%v",
				res.FirstMismatchXY[0], res.FirstMismatchXY[1], res.GotRGBA, res.WantRGBA,
			)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "  %-12s deferrals=%d  overwrites=%d  recoveries=%d  render_errors=%d",
		st.Gray("host sync:"), res.DrawableDeferrals, res.UnrenderedOverwrites, res.SlabSyncRecoveries, res.RenderErrors,
	)
	if len(res.IntegrityIssues) > 0 {
		fmt.Fprintf(&b, "\n  %s\n", st.Gray("issues:"))
		for _, iss := range res.IntegrityIssues {
			fmt.Fprintf(&b, "    • %s\n", st.Red(iss))
		}
	}
	if res.Note != "" {
		fmt.Fprintf(&b, "\n  %-12s %s", st.Gray("note:"), st.Dim(res.Note))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatExplainInputHuman(data json.RawMessage, st term.Styler, limit int) string {
	var events []ctl.InputEventRecord
	switch {
	case data[0] == '[':
		if err := json.Unmarshal(data, &events); err != nil {
			return ""
		}
	case hasJSONKey(data, "events"):
		var res ctl.ExplainInputResult
		if err := json.Unmarshal(data, &res); err != nil {
			return ""
		}
		events = res.Events
	default:
		return ""
	}

	var b strings.Builder
	b.WriteString(st.BoldCyan("Input Attribution"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d events)", len(events))))
	if len(events) == 0 {
		fmt.Fprintf(&b, "  %s", st.Dim("no input events recorded"))
		return b.String()
	}

	shown, total := sliceTrailing(events, limit)
	fmt.Fprintf(&b, "  %s\n", st.Gray("SEQ    KIND            INPUT           OUTCOME     TARGET              ATTRIBUTION"))
	for _, ev := range shown {
		inputStr := fmt.Sprintf("(%s,%s)", fmtCoord(ev.X), fmtCoord(ev.Y))
		if ev.Key != "" {
			inputStr = ev.Key
			if ev.X != 0 || ev.Y != 0 {
				inputStr += fmt.Sprintf("@%s,%s", fmtCoord(ev.X), fmtCoord(ev.Y))
			}
		}
		target := "-"
		if ev.TargetNodeID != 0 || ev.TargetTestID != "" {
			if ev.TargetNodeID != 0 && ev.TargetTestID != "" {
				target = fmt.Sprintf("#%d (%s)", ev.TargetNodeID, ev.TargetTestID)
			} else if ev.TargetNodeID != 0 {
				target = fmt.Sprintf("#%d", ev.TargetNodeID)
			} else {
				target = ev.TargetTestID
			}
		}
		var attr []string
		if len(ev.HitStack) > 0 {
			stack := make([]string, len(ev.HitStack))
			for i, id := range ev.HitStack {
				stack[i] = fmt.Sprintf("%d", id)
			}
			attr = append(attr, "stack=["+strings.Join(stack, ">")+"]")
		}
		if ev.CapturedBy != 0 {
			attr = append(attr, st.Cyan(fmt.Sprintf("cap=#%d", ev.CapturedBy)))
		}
		if ev.BlockedBy != "" {
			attr = append(attr, st.Red("blocked="+ev.BlockedBy))
		}
		attrStr := st.Dim("-")
		if len(attr) > 0 {
			attrStr = strings.Join(attr, " ")
		}

		fmt.Fprintf(&b, "  %-5d  %s  %-14s  %s  %-18s  %s\n",
			ev.Seq,
			st.Cyan(fmt.Sprintf("%-14s", term.TruncateEnd(ev.Kind, 14))),
			term.TruncateEnd(inputStr, 14),
			colorOutcome(st, fmt.Sprintf("%-10s", term.TruncateEnd(ev.Outcome, 10)), ev.Outcome),
			term.TruncateEnd(target, 18),
			attrStr,
		)
	}
	if len(shown) < total {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing latest %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatExplainPixelHuman(data json.RawMessage, st term.Styler) string {
	if !hasJSONKey(data, "x", "y", "rgba", "hex", "primitives") {
		return ""
	}
	var res ctl.ExplainPixelResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Explain Pixel"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d, %d)", res.X, res.Y)))

	hexStr := res.Hex
	if hexStr == "" {
		hexStr = fmt.Sprintf("#%02X%02X%02X%02X", res.RGBA[0], res.RGBA[1], res.RGBA[2], res.RGBA[3])
	}
	fmt.Fprintf(&b, "  %-12s %s  %s\n",
		st.Gray("pixel:"),
		st.Bold(hexStr),
		st.Dim(fmt.Sprintf("rgba(%d, %d, %d, %d)", res.RGBA[0], res.RGBA[1], res.RGBA[2], res.RGBA[3])),
	)
	if len(res.L2HitIDs) > 0 || res.L2TopTestID != "" || res.L2TopLabel != "" {
		var l2 []string
		if top := formatTargetLabel(res.L2TopTestID, res.L2TopLabel); top != "" {
			l2 = append(l2, "top="+st.Cyan(top))
		}
		if len(res.L2HitIDs) > 0 {
			ids := make([]string, len(res.L2HitIDs))
			for i, id := range res.L2HitIDs {
				ids[i] = fmt.Sprintf("#%d", id)
			}
			l2 = append(l2, "hits=["+strings.Join(ids, " > ")+"]")
		}
		fmt.Fprintf(&b, "  %-12s %s\n", st.Gray("l2 hit:"), strings.Join(l2, "  "))
	}
	if len(res.Primitives) == 0 {
		fmt.Fprintf(&b, "  %-12s %s", st.Gray("primitives:"), st.Dim("(none)"))
		return b.String()
	}

	fmt.Fprintf(&b, "  %s %s\n", st.Gray("primitives:"), st.Dim(fmt.Sprintf("(%d)", len(res.Primitives))))
	fmt.Fprintf(&b, "    %s\n", st.Gray("IDX  KIND         LAYER  BOUNDS              OPACITY  COLOR      FLAGS"))
	for _, p := range res.Primitives {
		var flags []string
		if p.EarlyZ {
			flags = append(flags, st.Green("early-z"))
		}
		if p.Clipped {
			flags = append(flags, st.Yellow("clipped"))
		}
		flagStr := st.Dim("-")
		if len(flags) > 0 {
			flagStr = strings.Join(flags, ",")
		}
		colorStr := st.Dim(fmt.Sprintf("%-9s", "-"))
		if p.ColorHex != "" {
			colorStr = fmt.Sprintf("%-9s", p.ColorHex)
		}
		fmt.Fprintf(&b, "    %-3d  %s  %-5d  %-18s  %-7.2f  %s  %s\n",
			p.Index,
			st.Cyan(fmt.Sprintf("%-11s", term.TruncateEnd(p.Kind, 11))),
			p.LayerID,
			formatRect(p.Bounds),
			p.Opacity,
			colorStr,
			flagStr,
		)
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatFrameCaptureHuman(data json.RawMessage, st term.Styler, limit int) string {
	if data[0] == '[' {
		var list []ctl.FrameCaptureSummary
		if err := json.Unmarshal(data, &list); err != nil {
			return ""
		}
		return formatFrameCaptureListHuman(list, st, limit)
	}
	if hasJSONKey(data, "captures") {
		var wrap struct {
			Captures []ctl.FrameCaptureSummary `json:"captures"`
		}
		if err := json.Unmarshal(data, &wrap); err != nil {
			return ""
		}
		return formatFrameCaptureListHuman(wrap.Captures, st, limit)
	}
	if !hasJSONKey(data, "capture_id", "viewport", "prim_count", "batch_count", "layer_count", "layers", "batches") {
		return formatKVTitle("Frame Capture", data, st)
	}
	var capSummary ctl.FrameCaptureSummary
	if err := json.Unmarshal(data, &capSummary); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Frame Capture"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(#%d)", capSummary.CaptureID)))
	fmt.Fprintf(&b, "  %-12s %dx%d @ %.2gx\n",
		st.Gray("viewport:"), capSummary.Viewport[0], capSummary.Viewport[1], capSummary.Scale,
	)
	indirectSummary := "off"
	if capSummary.IndirectActive {
		indirectSummary = fmt.Sprintf("on(%d)", capSummary.IndirectGroups)
	} else if capSummary.IndirectSkipReason != "" {
		indirectSummary = fmt.Sprintf("off(%s)", capSummary.IndirectSkipReason)
	}
	earlyZSummary := fmt.Sprintf("%d", capSummary.EarlyZPrims)
	if !capSummary.EarlyZActive && capSummary.EarlyZSkipReason != "" {
		earlyZSummary = fmt.Sprintf("off(%s)", capSummary.EarlyZSkipReason)
	}
	tileCacheSeg := ""
	if capSummary.TileCacheHits > 0 || capSummary.TileCacheMisses > 0 {
		tileCacheSeg = fmt.Sprintf("  tile_cache=%d/%d", capSummary.TileCacheHits, capSummary.TileCacheMisses)
	}
	fmt.Fprintf(&b, "  %-12s prims=%s  batches=%s  layers=%d  early_z=%s%s  indirect=%s  damage=%d",
		st.Gray("counts:"),
		st.Bold(fmt.Sprintf("%d", capSummary.PrimCount)),
		st.Bold(fmt.Sprintf("%d", capSummary.BatchCount)),
		capSummary.LayerCount,
		earlyZSummary,
		tileCacheSeg,
		indirectSummary,
		len(capSummary.DamageRects),
	)
	if len(capSummary.DamageRects) > 0 {
		rects := make([]string, 0, min(len(capSummary.DamageRects), 4))
		for i, r := range capSummary.DamageRects {
			if i >= 4 {
				rects = append(rects, fmt.Sprintf("+%d more", len(capSummary.DamageRects)-4))
				break
			}
			rects = append(rects, formatRect(r))
		}
		fmt.Fprintf(&b, "\n  %-12s %s", st.Gray("damage:"), strings.Join(rects, "  "))
	}
	if len(capSummary.Layers) > 0 {
		fmt.Fprintf(&b, "\n  %s\n", st.Gray("layers:"))
		fmt.Fprintf(&b, "    %s\n", st.Gray("ID   PARENT  OPACITY  PRIMS  VIS    CLIP"))
		for _, l := range capSummary.Layers {
			vis := st.Dim(fmt.Sprintf("%-5s", "no"))
			if l.Visible {
				vis = st.Green(fmt.Sprintf("%-5s", "yes"))
			}
			clip := st.Dim("-")
			if l.Clip != "" {
				clip = term.TruncateEnd(l.Clip, 24)
			}
			fmt.Fprintf(&b, "    %-3d  %-6d  %-7.2f  %-5d  %s  %s\n",
				l.ID, l.Parent, l.Opacity, l.PrimCount, vis, clip,
			)
		}
	}
	if len(capSummary.Batches) > 0 {
		if len(capSummary.Layers) == 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "  %s\n", st.Gray("batches:"))
		fmt.Fprintf(&b, "    %s\n", st.Gray("IDX  KIND         LAYER  PRIMS  BREAK REASON"))
		for _, bt := range capSummary.Batches {
			reason := st.Dim("-")
			if bt.BreakReason != "" {
				reason = st.Yellow(bt.BreakReason)
			}
			fmt.Fprintf(&b, "    %-3d  %s  %-5d  %-5d  %s\n",
				bt.Index,
				st.Cyan(fmt.Sprintf("%-11s", term.TruncateEnd(bt.Kind, 11))),
				bt.LayerID,
				bt.PrimCount,
				reason,
			)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatFrameCaptureListHuman(list []ctl.FrameCaptureSummary, st term.Styler, limit int) string {
	var b strings.Builder
	b.WriteString(st.BoldCyan("Frame Captures"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d stored)", len(list))))
	if len(list) == 0 {
		fmt.Fprintf(&b, "  %s", st.Dim("no frame captures recorded"))
		return b.String()
	}
	shown, total := sliceLeading(list, limit)
	fmt.Fprintf(&b, "  %s\n", st.Gray("ID    VIEWPORT      SCALE  PRIMS  BATCHES  LAYERS  EARLY-Z  DMG"))
	for _, c := range shown {
		fmt.Fprintf(&b, "  #%-3d  %-12s  %-5.2g  %-5d  %-7d  %-6d  %-7d  %d\n",
			c.CaptureID,
			fmt.Sprintf("%dx%d", c.Viewport[0], c.Viewport[1]),
			c.Scale,
			c.PrimCount,
			c.BatchCount,
			c.LayerCount,
			c.EarlyZPrims,
			len(c.DamageRects),
		)
	}
	if len(shown) < total {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatJankBundleHuman(data json.RawMessage, st term.Styler, limit int) string {
	var res ctl.JankBundleResult
	switch {
	case data[0] == '[':
		if err := json.Unmarshal(data, &res.Frames); err != nil {
			return ""
		}
	case hasJSONKey(data, "threshold_ms", "frames"):
		if err := json.Unmarshal(data, &res); err != nil {
			return ""
		}
	default:
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Jank Bundle"))
	if res.ThresholdMS > 0 {
		fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(threshold %.1fms, %d frames)", res.ThresholdMS, len(res.Frames))))
	} else {
		fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d frames)", len(res.Frames))))
	}
	if len(res.Frames) == 0 {
		fmt.Fprintf(&b, "  %s", st.Green("no jank frames recorded"))
		return b.String()
	}

	warnDur := 8 * time.Millisecond
	dangerDur := 16 * time.Millisecond
	if res.ThresholdMS > 0 {
		dangerDur = time.Duration(res.ThresholdMS * float64(time.Millisecond))
		warnDur = dangerDur / 2
	}

	shown, total := sliceTrailing(res.Frames, limit)
	fmt.Fprintf(&b, "  %s\n", st.Gray("SEQ    TOTAL     BUILD     LAYOUT    COMMIT    COMPILE   RENDER    PRIMS/B  CAP   SCOPES"))
	for _, f := range shown {
		capStr := st.Dim(fmt.Sprintf("%-4s", "-"))
		if f.CaptureID != 0 {
			capStr = st.Cyan(fmt.Sprintf("%-4s", fmt.Sprintf("#%d", f.CaptureID)))
		}
		scopesStr := st.Dim("-")
		if len(f.DirtyScopes) > 0 {
			scopesStr = term.TruncateEnd(strings.Join(f.DirtyScopes, ","), 32)
		} else if f.WakeSource != "" {
			scopesStr = st.Blue("src:" + f.WakeSource)
		} else if f.WakeReason != "" {
			scopesStr = st.Dim("wake:" + f.WakeReason)
		}
		if f.GCCycles > 0 || f.GCPauseNS > 0 {
			gcTag := st.Red(fmt.Sprintf("gc=%d/%s", f.GCCycles, term.FormatDuration(time.Duration(f.GCPauseNS))))
			if scopesStr == st.Dim("-") {
				scopesStr = gcTag
			} else {
				scopesStr += " " + gcTag
			}
		}
		if f.Host != nil {
			timing := fmt.Sprintf("%s/%s/%s",
				term.FormatDuration(time.Duration(f.Host.HostDecodeNS)),
				term.FormatDuration(time.Duration(f.Host.HostRenderAppNS)),
				term.FormatDuration(time.Duration(f.Host.HostPresentNS)),
			)
			hStr := "host=" + timing
			if f.Host.HostQueueWaitNS >= 500_000 {
				hStr = fmt.Sprintf("host=q:%s,%s",
					term.FormatDuration(time.Duration(f.Host.HostQueueWaitNS)),
					timing,
				)
			}
			if f.Host.DevToolsContended {
				hStr += "+dt"
			}
			hTag := st.Cyan(hStr)
			if scopesStr == st.Dim("-") {
				scopesStr = hTag
			} else {
				scopesStr += " " + hTag
			}
		}
		pb := "-"
		if f.PrimCount > 0 || f.BatchCount > 0 {
			pb = fmt.Sprintf("%d/%d", f.PrimCount, f.BatchCount)
		}
		fmt.Fprintf(&b, "  %-5d  %s  %-8s  %-8s  %-8s  %-8s  %-8s  %-7s  %s  %s\n",
			f.Seq,
			colorDurationPadded(st, time.Duration(f.TotalNS), warnDur, dangerDur, 8),
			term.FormatDuration(time.Duration(f.BuildNS)),
			term.FormatDuration(time.Duration(f.LayoutNS)),
			term.FormatDuration(time.Duration(f.CommitNS)),
			term.FormatDuration(time.Duration(f.CompileNS)),
			term.FormatDuration(time.Duration(f.RenderNS)),
			pb,
			capStr,
			scopesStr,
		)
	}
	if len(shown) < total {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing latest %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatNodeOverrideHuman(data json.RawMessage, st term.Styler) string {
	if !hasJSONKey(data, "active", "go_snippet") {
		return formatKVTitle("Node Overrides", data, st)
	}
	var res ctl.NodeOverrideResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Node Overrides"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d active)", len(res.Active))))
	if len(res.Active) == 0 {
		fmt.Fprintf(&b, "  %s", st.Dim("no active node overrides"))
	} else {
		for _, p := range res.Active {
			idLabel := st.Bold(fmt.Sprintf("#%d", p.NodeID))
			if p.TestID != "" {
				idLabel += " " + st.Cyan("("+p.TestID+")")
			}
			var props []string
			if p.Pad != nil {
				props = append(props, fmt.Sprintf("pad=[%s,%s,%s,%s]", fmtCoord(p.Pad[0]), fmtCoord(p.Pad[1]), fmtCoord(p.Pad[2]), fmtCoord(p.Pad[3])))
			}
			if p.Gap != nil {
				props = append(props, "gap="+fmtCoord(*p.Gap))
			}
			if p.W != nil {
				props = append(props, "w="+fmtCoord(*p.W))
			}
			if p.H != nil {
				props = append(props, "h="+fmtCoord(*p.H))
			}
			if p.Radius != nil {
				props = append(props, "radius="+fmtCoord(*p.Radius))
			}
			if p.Opacity != nil {
				props = append(props, fmt.Sprintf("opacity=%.2f", *p.Opacity))
			}
			if p.Bg != nil {
				props = append(props, "bg="+*p.Bg)
			}
			if p.Hidden != nil {
				props = append(props, fmt.Sprintf("hidden=%v", *p.Hidden))
			}
			if len(props) == 0 {
				props = append(props, st.Dim("(none)"))
			}
			fmt.Fprintf(&b, "  %s  %s\n", idLabel, strings.Join(props, "  "))
		}
	}
	if res.GoSnippet != "" {
		if len(res.Active) == 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "  %s\n", st.Gray("go snippet:"))
		for _, line := range strings.Split(strings.TrimRight(res.GoSnippet, "\n"), "\n") {
			fmt.Fprintf(&b, "    %s\n", st.Green(line))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatVaultHuman(data json.RawMessage, st term.Styler, limit int) string {
	var val any
	if err := json.Unmarshal(data, &val); err != nil {
		return ""
	}
	switch v := val.(type) {
	case []any:
		return formatVaultSliceHuman("State Vault", v, nil, st, limit)
	case map[string]any:
		for _, listKey := range []string{"entries", "items", "keys"} {
			if rawList, ok := v[listKey]; ok {
				if items, okList := rawList.([]any); okList {
					meta := make(map[string]any, len(v))
					for k, mv := range v {
						if k != listKey {
							meta[k] = mv
						}
					}
					return formatVaultSliceHuman("State Vault", items, meta, st, limit)
				}
			}
		}
		return formatKVTitle("State Vault", data, st)
	default:
		return st.BoldCyan("State Vault") + "  " + formatScalar(v, st)
	}
}

func formatVaultSliceHuman(title string, items []any, meta map[string]any, st term.Styler, limit int) string {
	var b strings.Builder
	b.WriteString(st.BoldCyan(title))
	fmt.Fprintf(&b, " %s", st.Dim(fmt.Sprintf("(%d entries)", len(items))))
	if len(meta) > 0 {
		b.WriteByte('\n')
		writeKVMap(&b, meta, st, "  ")
	}
	if len(items) == 0 {
		if len(meta) == 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "  %s", st.Dim("(empty)"))
		return b.String()
	}
	if len(meta) == 0 {
		b.WriteByte('\n')
	}
	shown, total := sliceLeading(items, limit)
	for _, it := range shown {
		switch obj := it.(type) {
		case map[string]any:
			key, _ := obj["key"].(string)
			typ, _ := obj["type"].(string)
			if key != "" {
				var parts []string
				if typ != "" {
					parts = append(parts, st.Yellow(typ))
				}
				if bval, ok := obj["bytes"]; ok {
					parts = append(parts, fmt.Sprintf("bytes=%s", formatScalar(bval, st)))
				} else if sval, ok := obj["size"]; ok {
					parts = append(parts, fmt.Sprintf("size=%s", formatScalar(sval, st)))
				}
				if val, ok := obj["value"]; ok {
					parts = append(parts, "value="+formatScalar(val, st))
				}
				if len(parts) > 0 {
					fmt.Fprintf(&b, "  • %s  %s\n", st.Cyan(key), strings.Join(parts, "  "))
					continue
				}
			}
			fmt.Fprintf(&b, "  •\n")
			writeKVMap(&b, obj, st, "    ")
		default:
			fmt.Fprintf(&b, "  • %s\n", formatScalar(it, st))
		}
	}
	if len(shown) < total {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatTasksHuman(data json.RawMessage, st term.Styler, limit int) string {
	if !hasJSONKey(data, "active_count", "total_started") {
		return ""
	}
	var res ctl.TasksResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	badge := st.BoldGreen("CLEAN")
	if res.LeakSuspects > 0 {
		badge = st.BoldRed(fmt.Sprintf("%d LEAK SUSPECTS", res.LeakSuspects))
	} else if res.CancelingCount > 0 {
		badge = st.BoldYellow(fmt.Sprintf("%d CANCELING", res.CancelingCount))
	} else if res.ActiveCount > 0 {
		badge = st.BoldCyan(fmt.Sprintf("%d RUNNING", res.ActiveCount))
	}
	fmt.Fprintf(&b, "%s  %s\n", st.BoldCyan("Tasks X-Ray"), badge)
	fmt.Fprintf(&b, "  %-12s active=%d  canceling=%d  started=%d  done=%d  canceled=%d  restarts=%d\n",
		st.Gray("counters:"),
		res.ActiveCount, res.CancelingCount, res.TotalStarted, res.TotalCompleted, res.TotalCanceled, res.TotalRestarts,
	)

	formatOwner := func(ti ctl.TaskInfo) string {
		owner := fmt.Sprintf("S%d", ti.ScopeID)
		if ti.NodeID != 0 {
			owner = fmt.Sprintf("#%d/S%d", ti.NodeID, ti.ScopeID)
		}
		if lbl := formatTargetLabel(ti.TestID, ti.Label); lbl != "" {
			owner += " " + lbl
		}
		return term.TruncateEnd(owner, 26)
	}

	if len(res.Active) > 0 {
		shown, total := sliceLeading(res.Active, limit)
		fmt.Fprintf(&b, "  %s\n", st.Gray("ACTIVE:"))
		fmt.Fprintf(&b, "    %s\n", st.Gray("ID     STATUS       AGE/DRAIN    RESTARTS  OWNER                       KEY"))
		for _, ti := range shown {
			statusRaw := fmt.Sprintf("%-11s", strings.ToUpper(ti.Status))
			statusStr := st.BoldGreen(statusRaw)
			if ti.LeakSuspect {
				statusStr = st.BoldRed(fmt.Sprintf("%-11s", "LEAK?"))
			} else if ti.Status == "canceling" {
				statusStr = st.BoldYellow(statusRaw)
			}
			timing := fmt.Sprintf("%.1fms", ti.AgeMS)
			if ti.DrainMS > 0 {
				timing = fmt.Sprintf("%.0f/%.0fms", ti.AgeMS, ti.DrainMS)
			}
			keyStr := term.TruncateEnd(ti.Key, 36)
			if ti.CancelReason != "" {
				keyStr += " " + st.Dim("("+ti.CancelReason+")")
			}
			fmt.Fprintf(&b, "    %-5s  %s  %-11s  %-8d  %-26s  %s\n",
				fmt.Sprintf("T%d", ti.ID),
				statusStr,
				timing,
				ti.Restarts,
				formatOwner(ti),
				keyStr,
			)
		}
		if len(shown) < total {
			fmt.Fprintf(&b, "    %s\n", st.Dim(fmt.Sprintf("… showing %d of %d active (use --limit 0 for all)", len(shown), total)))
		}
	} else {
		fmt.Fprintf(&b, "  %s\n", st.Dim("no active ui.Task goroutines"))
	}

	if len(res.History) > 0 {
		shown, total := sliceLeading(res.History, limit)
		fmt.Fprintf(&b, "  %s\n", st.Gray("RECENT HISTORY:"))
		for _, ti := range shown {
			tag := st.Green("[done]")
			if ti.Status == "canceled" {
				reason := ti.CancelReason
				if reason == "" {
					reason = "-"
				}
				tag = st.Yellow("[canceled:" + reason + "]")
			}
			fmt.Fprintf(&b, "    • T%d %s  dur=%.1fms", ti.ID, tag, ti.DurationMS)
			if ti.DrainMS > 0 {
				fmt.Fprintf(&b, " drain=%.1fms", ti.DrainMS)
			}
			if ti.Restarts > 0 {
				fmt.Fprintf(&b, " restarts=%d", ti.Restarts)
			}
			fmt.Fprintf(&b, "  owner=%s  key=%s\n", formatOwner(ti), term.TruncateEnd(ti.Key, 32))
		}
		if len(shown) < total {
			fmt.Fprintf(&b, "    %s\n", st.Dim(fmt.Sprintf("… showing %d of %d history entries", len(shown), total)))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatDevMountHuman(data json.RawMessage, st term.Styler) string {
	if !hasJSONKey(data, "mode", "open", "edge") {
		return formatKVTitle("DevTools Mount", data, st)
	}
	var cfg ctl.MountConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ""
	}
	state := st.Dim("closed")
	if cfg.Open {
		state = st.BoldGreen("open")
	}
	mode := string(cfg.Mode)
	if mode == "" {
		mode = "unset"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n", st.BoldCyan("DevTools Mount"), state)
	var parts []string
	parts = append(parts, "mode="+st.Cyan(mode))
	if cfg.Edge != "" {
		parts = append(parts, "edge="+st.Bold(cfg.Edge))
	}
	if cfg.Width > 0 || cfg.Height > 0 {
		parts = append(parts, fmt.Sprintf("size=%dx%d", cfg.Width, cfg.Height))
	}
	fmt.Fprintf(&b, "  %s", strings.Join(parts, "  "))
	return b.String()
}

func hasJSONKey(data json.RawMessage, keys ...string) bool {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

func sliceTrailing[T any](items []T, limit int) ([]T, int) {
	total := len(items)
	if limit > 0 && total > limit {
		return items[total-limit:], total
	}
	return items, total
}

func sliceLeading[T any](items []T, limit int) ([]T, int) {
	total := len(items)
	if limit > 0 && total > limit {
		return items[:limit], total
	}
	return items, total
}

func formatBoolFlag(st term.Styler, v bool) string {
	if v {
		return st.Green("yes")
	}
	return st.Dim("no")
}

func formatTargetLabel(testID, label string) string {
	if testID != "" && label != "" {
		return testID + " (" + label + ")"
	}
	if testID != "" {
		return testID
	}
	return label
}

func formatRect(r ctl.Rect) string {
	return fmt.Sprintf("%s,%s %sx%s", fmtCoord(r.X), fmtCoord(r.Y), fmtCoord(r.W), fmtCoord(r.H))
}

func fmtCoord(v float32) string {
	if v == float32(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.1f", v)
}

func colorDurationPadded(st term.Styler, d, warn, danger time.Duration, width int) string {
	txt := fmt.Sprintf("%-*s", width, term.FormatDuration(d))
	switch {
	case danger > 0 && d >= danger:
		return st.BoldRed(txt)
	case warn > 0 && d >= warn:
		return st.Yellow(txt)
	default:
		return st.Green(txt)
	}
}

func colorOutcome(st term.Styler, padded, raw string) string {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "block") || strings.Contains(low, "drop") || strings.Contains(low, "fail"):
		return st.Red(padded)
	case strings.Contains(low, "handl") || strings.Contains(low, "deliver") || strings.Contains(low, "ok"):
		return st.Green(padded)
	default:
		return st.Yellow(padded)
	}
}

func formatWarningsHuman(data json.RawMessage, st term.Styler, limit int) string {
	var res ctl.DevWarningsResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	badge := st.BoldGreen("0")
	if len(res.Warnings) > 0 {
		badge = st.BoldYellow(fmt.Sprintf("%d", len(res.Warnings)))
	}
	fmt.Fprintf(&b, "%s (%s unique, %d total)\n", st.BoldCyan("Dev Warnings"), badge, res.Total)
	if len(res.Warnings) == 0 {
		fmt.Fprintf(&b, "  %s", st.BoldGreen("no dev warnings recorded"))
		return b.String()
	}
	shown, total := sliceLeading(res.Warnings, limit)
	for _, w := range shown {
		loc := ""
		if w.Callsite != "" {
			loc = " " + st.Dim("@"+w.Callsite)
		}
		cnt := ""
		if w.Count > 1 {
			cnt = " " + st.Dim(fmt.Sprintf("(x%d)", w.Count))
		}
		fmt.Fprintf(&b, "  • [%s] %s%s%s\n", st.Yellow(w.Code), w.Message, loc, cnt)
		if w.Hint != "" {
			fmt.Fprintf(&b, "      %s %s\n", st.Gray("hint:"), st.Dim(w.Hint))
		}
	}
	if len(shown) < total {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatFocusHuman(data json.RawMessage, st term.Styler) string {
	var res ctl.FocusStateResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Focus State"))
	if res.FocusedNodeID == 0 && res.RouterFocused == 0 {
		fmt.Fprintf(&b, "  %s", st.Dim("(none)"))
	} else {
		fmt.Fprintf(&b, "  node=#%d  router=#%d", res.FocusedNodeID, res.RouterFocused)
	}
	target := formatTargetLabel(res.TestID, res.Label)
	if res.Kind != "" || target != "" {
		fmt.Fprintf(&b, "\n  %-12s %s %s", st.Gray("target:"), st.Cyan(res.Kind), target)
	}
	fmt.Fprintf(&b, "\n  %-12s text_editing=%s  ime_active=%s",
		st.Gray("input:"),
		formatBoolFlag(st, res.TextEditing),
		formatBoolFlag(st, res.IMEActive),
	)
	if len(res.ModalStack) > 0 {
		fmt.Fprintf(&b, "  modals=%v", res.ModalStack)
	}
	if res.Bounds != nil {
		fmt.Fprintf(&b, "\n  %-12s %s", st.Gray("bounds:"), formatRect(*res.Bounds))
	}
	if res.ScreenBounds != nil {
		fmt.Fprintf(&b, "\n  %-12s %s", st.Gray("screen:"), formatRect(*res.ScreenBounds))
	}
	return b.String()
}

func formatInputActionHuman(data json.RawMessage, st term.Styler) string {
	var res ctl.InputActionResult
	if err := json.Unmarshal(data, &res); err != nil || res.Action == "" {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s", st.BoldCyan("Input"), st.Bold(res.Action))
	if res.NodeID != 0 {
		fmt.Fprintf(&b, " #%d", res.NodeID)
	}
	if res.TestID != "" {
		fmt.Fprintf(&b, " (%s)", st.Yellow(res.TestID))
	}
	if res.Key != "" {
		fmt.Fprintf(&b, " key=%s", st.Cyan(res.Key))
	}
	if res.Text != "" {
		fmt.Fprintf(&b, " text=%q", res.Text)
	}
	if res.X != 0 || res.Y != 0 {
		fmt.Fprintf(&b, " @(%s,%s)", fmtCoord(res.X), fmtCoord(res.Y))
	}
	if res.DX != 0 || res.DY != 0 {
		fmt.Fprintf(&b, " delta=(%s,%s)", fmtCoord(res.DX), fmtCoord(res.DY))
	}
	if res.Outcome != "" {
		fmt.Fprintf(&b, " -> %s", colorOutcome(st, res.Outcome, res.Outcome))
	}
	fmt.Fprintf(&b, " %s", st.Dim(fmt.Sprintf("(%d events)", res.Events)))
	return b.String()
}
