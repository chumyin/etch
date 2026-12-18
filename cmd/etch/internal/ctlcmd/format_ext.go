package ctlcmd

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"github.com/ekesti/etch/cmd/etch/internal/term"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

func formatScreenshotHuman(data jsontext.Value, st term.Styler) string {
	if !hasJSONKey(data, "width", "height", "sha256") {
		return ""
	}
	var res ctl.ScreenshotResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Screenshot"))
	if res.Path != "" {
		fmt.Fprintf(&b, "  %s", st.BoldGreen(res.Path))
	} else if res.PNGBase64 != "" {
		fmt.Fprintf(&b, "  %s", st.Dim("(inline base64 PNG)"))
	}
	b.WriteByte('\n')

	fmt.Fprintf(&b, "  %-12s %dx%d", st.Gray("image:"), res.Width, res.Height)
	if res.FullWidth != res.Width || res.FullHeight != res.Height {
		fmt.Fprintf(&b, " %s", st.Dim(fmt.Sprintf("(cropped from %dx%d)", res.FullWidth, res.FullHeight)))
	}
	fmt.Fprintf(&b, " @ %.2gx  backend=%s  size=%.1f KB\n",
		res.Scale, st.Cyan(res.Backend), float64(res.Bytes)/1024.0,
	)
	if res.NodeID > 0 || res.Crop != nil {
		fmt.Fprintf(&b, "  %-12s", st.Gray("region:"))
		if res.NodeID > 0 {
			fmt.Fprintf(&b, " node=#%d", res.NodeID)
		}
		if res.Crop != nil {
			fmt.Fprintf(&b, " crop=(%.1f,%.1f %.1fx%.1f)", res.Crop.X, res.Crop.Y, res.Crop.W, res.Crop.H)
		}
		b.WriteByte('\n')
	}
	shortSHA := res.SHA256
	if len(shortSHA) > 12 {
		shortSHA = shortSHA[:12]
	}
	fmt.Fprintf(&b, "  %-12s sha256=%s  render=%.2fms  encode=%.2fms",
		st.Gray("timing:"), shortSHA, res.RenderMS, res.EncodeMS,
	)
	if res.FrameSeq > 0 {
		fmt.Fprintf(&b, "  frame=%d", res.FrameSeq)
	}
	return b.String()
}

func formatChainHuman(data jsontext.Value, st term.Styler) string {
	if !hasJSONKey(data, "executed", "succeeded", "steps") {
		return ""
	}
	var res ctl.ChainResult
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}
	var b strings.Builder
	badge := st.BoldGreen("OK")
	if !res.OK {
		badge = st.BoldRed("FAIL")
	}
	fmt.Fprintf(&b, "%s  %s  %s\n",
		st.BoldCyan("Chain"),
		badge,
		st.Dim(fmt.Sprintf("(%d ok, %d skipped, %d failed in %.2fms)", res.Succeeded, res.Skipped, res.Failed, res.DurationMS)),
	)
	for _, s := range res.Steps {
		icon := st.Green("✓")
		switch s.Status {
		case "skipped":
			icon = st.Dim("•")
		case "error":
			icon = st.BoldRed("✗")
		}
		label := s.Cmd
		if label == "" {
			label = s.Kind
		}
		idTag := ""
		if s.ID != "" {
			idTag = st.Cyan("["+s.ID+"]") + " "
		}
		fmt.Fprintf(&b, "  %s [%d] %s%-36s  %7.2fms  %s\n",
			icon,
			s.Index,
			idTag,
			term.TruncateEnd(label, 36),
			s.DurationMS,
			summarizeStepOutcome(s, st),
		)
	}
	return strings.TrimRight(b.String(), "\n")
}

func summarizeStepOutcome(s ctl.ChainStepResult, st term.Styler) string {
	if s.Status == "skipped" {
		return st.Dim("skipped")
	}
	if !s.OK {
		return st.Red(term.TruncateEnd(s.Error, 64))
	}
	if len(s.Data) == 0 {
		return st.Green("ok")
	}
	var m map[string]any
	if err := json.Unmarshal(s.Data, &m); err == nil {
		if path, ok := m["path"].(string); ok && path != "" {
			return st.Green("shot=" + path)
		}
		if issues, ok := m["issues"].([]any); ok {
			return fmt.Sprintf("issues=%d", len(issues))
		}
		if idle, ok := m["idle"].(bool); ok {
			return fmt.Sprintf("idle=%v", idle)
		}
		if pong, ok := m["pong"].(bool); ok && pong {
			return st.Green("pong")
		}
	}
	return st.Dim(term.TruncateEnd(string(s.Data), 52))
}

func formatRuleHuman(data jsontext.Value, st term.Styler, limit int) string {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if strings.HasPrefix(trimmed, "[") {
		if strings.Contains(trimmed, `"fire_id"`) {
			var hist []ctl.RuleFireRecord
			if err := json.Unmarshal(data, &hist); err == nil {
				return formatRuleHistoryList(hist, st, limit)
			}
		}
		var list []ctl.RuleStatus
		if err := json.Unmarshal(data, &list); err == nil {
			return formatRuleStatusList(list, st)
		}
		return ""
	}
	if hasJSONKey(data, "fire_id", "rule_id", "chain") {
		var fr ctl.RuleFireRecord
		if err := json.Unmarshal(data, &fr); err == nil {
			return formatRuleFireRecord(fr, st)
		}
	}
	if hasJSONKey(data, "id", "enabled", "action_count") {
		var rs ctl.RuleStatus
		if err := json.Unmarshal(data, &rs); err == nil {
			return formatRuleSingleStatus(rs, st)
		}
	}
	var kv map[string]any
	if err := json.Unmarshal(data, &kv); err == nil {
		if cleared, ok := kv["cleared"].(bool); ok && cleared {
			return fmt.Sprintf("%s cleared %v rule(s)", st.Green("rule:"), kv["removed"])
		}
		if rm, ok := kv["removed"].(string); ok && rm != "" {
			return fmt.Sprintf("%s removed %s", st.Green("rule:"), st.Bold(rm))
		}
	}
	return ""
}

func formatRuleStatusList(list []ctl.RuleStatus, st term.Styler) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", st.BoldCyan("Rules"), st.Dim(fmt.Sprintf("(%d registered)", len(list))))
	if len(list) == 0 {
		fmt.Fprintf(&b, "  %s", st.Dim("no rules registered"))
		return b.String()
	}
	fmt.Fprintf(&b, "  %s\n", st.Gray("ID          STATE     EVENT   FIRES  ACTIONS  CONDITION"))
	for _, r := range list {
		state := st.BoldGreen("enabled ")
		if !r.Enabled {
			state = st.Dim("disabled")
		}
		fires := fmt.Sprintf("%d", r.Fires)
		if r.MaxFires > 0 {
			fires = fmt.Sprintf("%d/%d", r.Fires, r.MaxFires)
		}
		cond := r.When
		if cond == "" {
			cond = "(always)"
		}
		fmt.Fprintf(&b, "  %-10s  %s  %-6s  %-5s  %-7d  %s\n",
			st.Bold(term.TruncateEnd(r.ID, 10)),
			state,
			r.Event,
			fires,
			r.ActionCount,
			term.TruncateEnd(cond, 44),
		)
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatRuleSingleStatus(r ctl.RuleStatus, st term.Styler) string {
	var b strings.Builder
	badge := st.BoldGreen("ENABLED")
	if !r.Enabled {
		badge = st.Dim("DISABLED")
	}
	fmt.Fprintf(&b, "%s  %s  %s\n", st.BoldCyan("Rule"), st.Bold(r.ID), badge)
	fmt.Fprintf(&b, "  %-10s event=%s  when=%q  actions=%d  fires=%d",
		st.Gray("trigger:"), r.Event, r.When, r.ActionCount, r.Fires,
	)
	if r.MaxFires > 0 {
		fmt.Fprintf(&b, "/%d", r.MaxFires)
	}
	if r.PostFrames > 0 {
		fmt.Fprintf(&b, "  post_frames=%d", r.PostFrames)
	}
	if r.DebounceFrames > 1 {
		fmt.Fprintf(&b, "  debounce=%d", r.DebounceFrames)
	}
	if r.CooldownMS > 0 {
		fmt.Fprintf(&b, "  cooldown=%dms", r.CooldownMS)
	}
	if r.CooldownFrames > 0 {
		fmt.Fprintf(&b, "  cooldown_frames=%d", r.CooldownFrames)
	}
	return b.String()
}

func formatRuleFireRecord(fr ctl.RuleFireRecord, st term.Styler) string {
	var b strings.Builder
	badge := st.BoldGreen("FIRED")
	if !fr.Chain.OK {
		badge = st.BoldRed("FIRED (CHAIN FAILED)")
	}
	fmt.Fprintf(&b, "%s  %s  %s  %s\n",
		st.BoldCyan("Rule"),
		st.Bold(fr.RuleID),
		badge,
		st.Dim(fmt.Sprintf("fire#%d hit=%d frame=%d event=%s", fr.FireID, fr.Hit, fr.Frame, fr.Event)),
	)
	chainRaw, _ := json.Marshal(fr.Chain)
	b.WriteString(formatChainHuman(chainRaw, st))
	return b.String()
}

func formatRuleHistoryList(hist []ctl.RuleFireRecord, st term.Styler, limit int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", st.BoldCyan("Rule History"), st.Dim(fmt.Sprintf("(%d fires)", len(hist))))
	if len(hist) == 0 {
		fmt.Fprintf(&b, "  %s", st.Dim("no rule fires recorded"))
		return b.String()
	}
	shown, total := sliceLeading(hist, limit)
	for _, fr := range shown {
		badge := st.Green("OK")
		if !fr.Chain.OK {
			badge = st.BoldRed("FAIL")
		}
		ts := ""
		if fr.TimestampNS > 0 {
			ts = time.Unix(0, fr.TimestampNS).Format("15:04:05")
		}
		fmt.Fprintf(&b, "  • #%-3d %-10s hit=%-2d frame=%-5d %-5s %s  %s\n",
			fr.FireID, st.Bold(fr.RuleID), fr.Hit, fr.Frame, fr.Event, badge, st.Dim(ts),
		)
	}
	if len(shown) < total {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}
