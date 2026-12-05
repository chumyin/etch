package ctlcmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ekesti/etch/cmd/etch/internal/term"
	"github.com/ekesti/etch/rt/probe/ctl"
)

type ctlFormatOpts struct {
	Limit       int
	MaxDepth    int
	MaxChildren int
	Filter      string
	Width       int
}

var probePhaseNames = [...]string{
	"input",
	"animate",
	"build",
	"layout",
	"commit",
	"compile",
	"gpu-encode",
	"gpu-present",
	"access",
}

var probeWakeNames = [...]string{
	"none",
	"input",
	"motion",
	"dirty",
	"env",
	"resize",
	"explicit",
}

func formatCtlResponse(sub string, data json.RawMessage, st term.Styler, opts ctlFormatOpts) string {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return st.Green("ok")
	}

	switch sub {
	case "status":
		if out := formatStatusHuman(trimmed, st); out != "" {
			return out
		}
	case "summary":
		if out := FormatSummaryHuman(trimmed, st); out != "" {
			return out
		}
	case "memory":
		if out := FormatMemoryHuman(trimmed, st); out != "" {
			return out
		}
	case "frames", "jank":
		if out := formatFramesHuman(trimmed, st, opts.Limit); out != "" {
			return out
		}
	case "scopes":
		if out := formatScopesHuman(trimmed, st, opts.Limit); out != "" {
			return out
		}
	case "windows":
		if out := formatWindowsHuman(trimmed, st); out != "" {
			return out
		}
	case "env":
		if out := formatEnvHuman(trimmed, st); out != "" {
			return out
		}
	case "motion":
		if out := formatMotionHuman(trimmed, st); out != "" {
			return out
		}
	case "pick":
		if out := formatPickHuman(trimmed, st); out != "" {
			return out
		}
	case "token":
		if out := formatTokenHuman(trimmed, st); out != "" {
			return out
		}
	case ctl.CmdCapabilities:
		if out := formatCapabilitiesHuman(trimmed, st); out != "" {
			return out
		}
	case ctl.CmdAuditLayout:
		if out := formatAuditLayoutHuman(trimmed, st, opts.Limit); out != "" {
			return out
		}
	case ctl.CmdAuditIdle:
		if out := formatAuditIdleHuman(trimmed, st); out != "" {
			return out
		}
	case ctl.CmdExplainInput:
		if out := formatExplainInputHuman(trimmed, st, opts.Limit); out != "" {
			return out
		}
	case ctl.CmdExplainPixel:
		if out := formatExplainPixelHuman(trimmed, st); out != "" {
			return out
		}
	case ctl.CmdFrameCapture:
		if out := formatFrameCaptureHuman(trimmed, st, opts.Limit); out != "" {
			return out
		}
	case ctl.CmdJankBundle:
		if out := formatJankBundleHuman(trimmed, st, opts.Limit); out != "" {
			return out
		}
	case ctl.CmdNodeOverride:
		if out := formatNodeOverrideHuman(trimmed, st); out != "" {
			return out
		}
	case ctl.CmdVault:
		if out := formatVaultHuman(trimmed, st, opts.Limit); out != "" {
			return out
		}
	case ctl.CmdDevMount:
		if out := formatDevMountHuman(trimmed, st); out != "" {
			return out
		}
	}

	return formatGenericJSONHuman(trimmed, st, opts.Limit)
}

type ctlStatusPayload struct {
	Mask        uint32 `json:"mask"`
	MaskNames   string `json:"mask_names"`
	Overlay     string `json:"overlay"`
	HasStorage  bool   `json:"has_storage"`
	Epoch       uint64 `json:"epoch"`
	Frames      uint64 `json:"frames"`
	Wakeups     uint64 `json:"wakeups"`
	RootRebuild uint64 `json:"root_rebuilds"`
	JankCount   uint64 `json:"jank_count"`
	Trigger     struct {
		State       string `json:"state"`
		Mask        uint8  `json:"mask"`
		PostFrames  uint16 `json:"post_frames"`
		BudgetNS    int64  `json:"budget_ns"`
		OneShot     bool   `json:"one_shot"`
		HasIncident bool   `json:"has_incident"`
	} `json:"trigger"`
	Capture struct {
		Active   bool `json:"active"`
		Count    int  `json:"count"`
		Capacity int  `json:"capacity"`
		Wrap     bool `json:"wrap"`
	} `json:"capture"`
	Runtime *struct {
		Backend  string `json:"backend"`
		Surfaces int    `json:"surfaces"`
	} `json:"runtime,omitempty"`
}

func formatStatusHuman(data json.RawMessage, st term.Styler) string {
	var s ctlStatusPayload
	if err := json.Unmarshal(data, &s); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Probe Status"))
	b.WriteByte('\n')

	overlayVal := s.Overlay
	if overlayVal == "" {
		overlayVal = "off"
	}
	if overlayVal == "off" {
		overlayVal = st.Dim("off")
	} else {
		overlayVal = st.BoldGreen(overlayVal)
	}
	jankStr := st.Green("0")
	if s.JankCount > 0 {
		jankStr = st.BoldRed(fmt.Sprintf("%d", s.JankCount))
	}
	maskNames := s.MaskNames
	if maskNames == "" {
		maskNames = "none"
	}

	fmt.Fprintf(&b, "  %-14s %s %s  %s %s  %s %s  %s %s\n",
		st.Gray("counters:"),
		st.Dim("epoch"), st.Bold(fmt.Sprintf("%d", s.Epoch)),
		st.Dim("frames"), st.Bold(fmt.Sprintf("%d", s.Frames)),
		st.Dim("wakeups"), fmt.Sprintf("%d", s.Wakeups),
		st.Dim("jank"), jankStr,
	)
	fmt.Fprintf(&b, "  %-14s %d  %s %s\n",
		st.Gray("rebuilds:"),
		s.RootRebuild,
		st.Dim("overlay:"),
		overlayVal,
	)
	fmt.Fprintf(&b, "  %-14s %s %s  %s %v\n",
		st.Gray("mask:"),
		st.Cyan(maskNames),
		st.Dim(fmt.Sprintf("(0x%02x)", s.Mask)),
		st.Dim("storage:"), s.HasStorage,
	)
	if s.Runtime != nil {
		fmt.Fprintf(&b, "  %-14s %s  %s %d\n",
			st.Gray("runtime:"),
			st.BoldGreen(s.Runtime.Backend),
			st.Dim("surfaces:"), s.Runtime.Surfaces,
		)
	}
	trigState := s.Trigger.State
	if trigState == "" {
		trigState = "idle"
	}
	trigStyled := st.Dim(trigState)
	if s.Trigger.HasIncident {
		trigStyled = st.BoldYellow(trigState + " (incident)")
	}
	fmt.Fprintf(&b, "  %-14s %s  %s %s  %s %d  %s %v\n",
		st.Gray("trigger:"),
		trigStyled,
		st.Dim("budget:"), term.FormatDuration(time.Duration(s.Trigger.BudgetNS)),
		st.Dim("post:"), s.Trigger.PostFrames,
		st.Dim("one-shot:"), s.Trigger.OneShot,
	)
	capState := st.Dim("inactive")
	if s.Capture.Active {
		capState = st.BoldGreen("active")
	}
	fmt.Fprintf(&b, "  %-14s %s  %d/%d  %s %v",
		st.Gray("capture:"),
		capState,
		s.Capture.Count, s.Capture.Capacity,
		st.Dim("wrap:"), s.Capture.Wrap,
	)
	return b.String()
}

type ctlSummaryPayload struct {
	Epoch          uint64          `json:"Epoch"`
	TotalFrames    uint64          `json:"TotalFrames"`
	Wakeups        uint64          `json:"Wakeups"`
	RootRebuilds   uint64          `json:"RootRebuilds"`
	JankCount      uint64          `json:"JankCount"`
	Buffered       int             `json:"Buffered"`
	ColdResumeCnt  int             `json:"ColdResumeCnt"`
	OverlayFrames  int             `json:"OverlayFrames"`
	TotalP50       time.Duration   `json:"TotalP50"`
	TotalP95       time.Duration   `json:"TotalP95"`
	TotalMax       time.Duration   `json:"TotalMax"`
	PhaseP95       []time.Duration `json:"PhaseP95"`
	PhaseMax       []time.Duration `json:"PhaseMax"`
	AvgUploadBytes uint64          `json:"AvgUploadBytes"`
	FullDamageCnt  int             `json:"FullDamageCnt"`
	ClipTierMax    []uint16        `json:"ClipTierMax"`
	WakeHist       []uint64        `json:"WakeHist"`
}

func FormatSummaryHuman(data json.RawMessage, st term.Styler) string {
	var s ctlSummaryPayload
	if err := json.Unmarshal(data, &s); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Probe Summary"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(epoch %d, buffered %d frames)", s.Epoch, s.Buffered)))

	jankStr := st.Green(fmt.Sprintf("%d", s.JankCount))
	if s.JankCount > 0 {
		jankStr = st.BoldRed(fmt.Sprintf("%d", s.JankCount))
	}
	fmt.Fprintf(&b, "  %-12s frames=%s  wakeups=%d  root_rebuilds=%d  jank=%s\n",
		st.Gray("activity:"),
		st.Bold(fmt.Sprintf("%d", s.TotalFrames)),
		s.Wakeups, s.RootRebuilds, jankStr,
	)
	fmt.Fprintf(&b, "  %-12s p50=%s  p95=%s  max=%s  %s=%s\n",
		st.Gray("frame time:"),
		st.BoldGreen(term.FormatDuration(s.TotalP50)),
		colorDuration(st, s.TotalP95, 8*time.Millisecond, 16*time.Millisecond),
		colorDuration(st, s.TotalMax, 12*time.Millisecond, 20*time.Millisecond),
		st.Dim("avg_upload"), term.FormatBytes(s.AvgUploadBytes),
	)
	fmt.Fprintf(&b, "  %-12s full_damage=%d  cold_resume=%d  overlay_frames=%d",
		st.Gray("pipeline:"),
		s.FullDamageCnt, s.ColdResumeCnt, s.OverlayFrames,
	)

	var phases []string
	for i, name := range probePhaseNames {
		var p95, mx time.Duration
		if i < len(s.PhaseP95) {
			p95 = s.PhaseP95[i]
		}
		if i < len(s.PhaseMax) {
			mx = s.PhaseMax[i]
		}
		if p95 == 0 && mx == 0 {
			continue
		}
		phases = append(phases, fmt.Sprintf("%-11s p95=%-8s max=%s",
			st.Cyan(name),
			term.FormatDuration(p95),
			term.FormatDuration(mx),
		))
	}
	if len(phases) > 0 {
		b.WriteByte('\n')
		b.WriteString(st.Gray("  phases:\n"))
		for _, p := range phases {
			fmt.Fprintf(&b, "    %s\n", p)
		}
		// trim trailing newline before wakes if needed
		trimmed := strings.TrimSuffix(b.String(), "\n")
		b.Reset()
		b.WriteString(trimmed)
	}

	var wakes []string
	for i, name := range probeWakeNames {
		if i < len(s.WakeHist) && s.WakeHist[i] > 0 {
			wakes = append(wakes, fmt.Sprintf("%s=%d", name, s.WakeHist[i]))
		}
	}
	if len(wakes) > 0 {
		fmt.Fprintf(&b, "\n  %-12s %s", st.Gray("wakes:"), strings.Join(wakes, "  "))
	}

	if len(s.ClipTierMax) >= 4 {
		fmt.Fprintf(&b, "\n  %-12s scissor=%d  sdf=%d  stencil=%d  a8=%d",
			st.Gray("clip tiers:"),
			s.ClipTierMax[0], s.ClipTierMax[1], s.ClipTierMax[2], s.ClipTierMax[3],
		)
	}
	return b.String()
}

type ctlMemSample struct {
	Frame           uint64 `json:"Frame"`
	AtlasMaskBytes  uint64 `json:"AtlasMaskBytes"`
	AtlasShapeBytes uint64 `json:"AtlasShapeBytes"`
	AtlasColorBytes uint64 `json:"AtlasColorBytes"`
	ImageCacheBytes uint64 `json:"ImageCacheBytes"`
	PurgeableBytes  uint64 `json:"PurgeableBytes"`
	HeapAlloc       uint64 `json:"HeapAlloc"`
	TotalAlloc      uint64 `json:"TotalAlloc"`
	NumGC           uint32 `json:"NumGC"`
	ResidencyTier   uint8  `json:"ResidencyTier"`
	HasGoMemStats   bool   `json:"HasGoMemStats"`
	LiveChunks      uint32 `json:"LiveChunks"`
	LivePrims       uint32 `json:"LivePrims"`
	LiveLayers      uint32 `json:"LiveLayers"`
	LiveParams      uint32 `json:"LiveParams"`
	LiveBindings    uint32 `json:"LiveBindings"`
	ActiveMotions   uint32 `json:"ActiveMotions"`
	HitRegions      uint32 `json:"HitRegions"`
}

type ctlMemoryBundle struct {
	Snapshot ctlMemSample   `json:"snapshot"`
	Recent   []ctlMemSample `json:"recent"`
}

func FormatMemoryHuman(data json.RawMessage, st term.Styler) string {
	var m ctlMemoryBundle
	if err := json.Unmarshal(data, &m); err != nil {
		return ""
	}
	s := m.Snapshot
	var b strings.Builder
	b.WriteString(st.BoldCyan("Memory & Scene Residency"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(frame %d, tier %d)", s.Frame, s.ResidencyTier)))
	fmt.Fprintf(&b, "  %-12s mask=%s  shape=%s  color=%s  images=%s  purgeable=%s\n",
		st.Gray("gpu/atlas:"),
		st.Bold(term.FormatBytes(s.AtlasMaskBytes)),
		st.Bold(term.FormatBytes(s.AtlasShapeBytes)),
		st.Bold(term.FormatBytes(s.AtlasColorBytes)),
		term.FormatBytes(s.ImageCacheBytes),
		term.FormatBytes(s.PurgeableBytes),
	)
	fmt.Fprintf(&b, "  %-12s chunks=%d  prims=%d  layers=%d  params=%d  bindings=%d  motions=%d  hits=%d",
		st.Gray("retained:"),
		s.LiveChunks, s.LivePrims, s.LiveLayers, s.LiveParams, s.LiveBindings, s.ActiveMotions, s.HitRegions,
	)
	if s.HasGoMemStats {
		fmt.Fprintf(&b, "\n  %-12s heap_alloc=%s  total_alloc=%s  num_gc=%d",
			st.Gray("go heap:"),
			st.BoldGreen(term.FormatBytes(s.HeapAlloc)),
			term.FormatBytes(s.TotalAlloc),
			s.NumGC,
		)
	}
	return b.String()
}

type ctlFramePayload struct {
	Seq           uint64        `json:"Seq"`
	Frame         uint64        `json:"Frame"`
	Total         time.Duration `json:"Total"`
	FrameBudget   time.Duration `json:"FrameBudget"`
	Wake          uint8         `json:"Wake"`
	Flags         uint8         `json:"Flags"`
	RebuiltScopes uint32        `json:"RebuiltScopes"`
	RootRebuild   bool          `json:"RootRebuild"`
	Skipped       bool          `json:"Skipped"`
	Draws         uint32        `json:"Draws"`
	Instances     uint32        `json:"Instances"`
	UploadedBytes uint64        `json:"UploadedBytes"`
	DamageRects   uint32        `json:"DamageRects"`
	FullDamage    bool          `json:"FullDamage"`
}

func formatFramesHuman(data json.RawMessage, st term.Styler, limit int) string {
	var frames []ctlFramePayload
	if err := json.Unmarshal(data, &frames); err != nil {
		return ""
	}
	if len(frames) == 0 {
		return st.Dim("no frame records in buffer")
	}
	total := len(frames)
	start := 0
	if limit > 0 && total > limit {
		start = total - limit
	}
	shown := frames[start:]

	var b strings.Builder
	b.WriteString(st.BoldCyan("Frames"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d recorded)", total)))
	fmt.Fprintf(&b, "  %s\n", st.Gray("FRAME    SEQ    WAKE      TOTAL     DRAWS  INST   DMG   FLAGS"))
	for _, f := range shown {
		wake := "unknown"
		if int(f.Wake) < len(probeWakeNames) {
			wake = probeWakeNames[f.Wake]
		}
		var flags []string
		if f.Flags&(1<<2) != 0 {
			flags = append(flags, st.BoldRed("JANK"))
		}
		if f.Flags&(1<<0) != 0 {
			flags = append(flags, st.Yellow("cold"))
		}
		if f.Flags&(1<<1) != 0 {
			flags = append(flags, st.Magenta("ovl"))
		}
		if f.RootRebuild {
			flags = append(flags, st.Yellow("root"))
		} else if f.RebuiltScopes > 0 {
			flags = append(flags, st.Cyan(fmt.Sprintf("scopes:%d", f.RebuiltScopes)))
		}
		if f.Skipped {
			flags = append(flags, st.Red("skip"))
		}
		dmg := fmt.Sprintf("%d", f.DamageRects)
		if f.FullDamage {
			dmg = st.Yellow("FULL")
		}
		flagStr := st.Dim("-")
		if len(flags) > 0 {
			flagStr = strings.Join(flags, ",")
		}
		fmt.Fprintf(&b, "  %-7d  %-5d  %-8s  %-8s  %-5d  %-5d  %-4s  %s\n",
			f.Frame, f.Seq, wake,
			colorDuration(st, f.Total, 8*time.Millisecond, 16*time.Millisecond),
			f.Draws, f.Instances, dmg, flagStr,
		)
	}
	if start > 0 {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing latest %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

type ctlScopePayload struct {
	Seq     uint64 `json:"Seq"`
	Frame   uint64 `json:"Frame"`
	ScopeID uint32 `json:"ScopeID"`
	Reason  uint8  `json:"Reason"`
}

func formatScopesHuman(data json.RawMessage, st term.Styler, limit int) string {
	var scopes []ctlScopePayload
	if err := json.Unmarshal(data, &scopes); err != nil {
		return ""
	}
	if len(scopes) == 0 {
		return st.Dim("no scope rebuild attributions buffered")
	}
	reasons := [...]string{"dirty_scope", "env_change", "state_mutation", "structural_watch", "root_fallback"}
	total := len(scopes)
	start := 0
	if limit > 0 && total > limit {
		start = total - limit
	}
	shown := scopes[start:]

	var b strings.Builder
	b.WriteString(st.BoldCyan("Scope Rebuilds"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d recorded)", total)))
	for _, s := range shown {
		reason := fmt.Sprintf("reason(%d)", s.Reason)
		if int(s.Reason) < len(reasons) {
			reason = reasons[s.Reason]
		}
		fmt.Fprintf(&b, "  frame %-6d seq %-5d scope %-4d %s\n",
			s.Frame, s.Seq, s.ScopeID, st.Yellow(reason),
		)
	}
	if start > 0 {
		fmt.Fprintf(&b, "  %s", st.Dim(fmt.Sprintf("… showing latest %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

type ctlWindowPayload struct {
	ID         int    `json:"id"`
	Title      string `json:"title"`
	StateKey   string `json:"state_key,omitempty"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Maximized  bool   `json:"maximized,omitempty"`
	FullScreen bool   `json:"fullscreen,omitempty"`
	Focused    bool   `json:"focused,omitempty"`
}

func formatWindowsHuman(data json.RawMessage, st term.Styler) string {
	var wins []ctlWindowPayload
	if err := json.Unmarshal(data, &wins); err != nil {
		return ""
	}
	if len(wins) == 0 {
		return st.Dim("no open windows")
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Windows"))
	b.WriteByte('\n')
	for _, w := range wins {
		var flags []string
		if w.Focused {
			flags = append(flags, st.Green("focused"))
		}
		if w.Maximized {
			flags = append(flags, st.Cyan("max"))
		}
		if w.FullScreen {
			flags = append(flags, st.Magenta("fullscreen"))
		}
		flagStr := ""
		if len(flags) > 0 {
			flagStr = "  [" + strings.Join(flags, ", ") + "]"
		}
		keyStr := ""
		if w.StateKey != "" {
			keyStr = " " + st.Dim("("+w.StateKey+")")
		}
		fmt.Fprintf(&b, "  #%d  %s%s  %dx%d @ (%d,%d)%s\n",
			w.ID, st.Bold(w.Title), keyStr, w.Width, w.Height, w.X, w.Y, flagStr,
		)
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatEnvHuman(data json.RawMessage, st term.Styler) string {
	return formatKVTitle("Environment Overrides", data, st)
}

func formatMotionHuman(data json.RawMessage, st term.Styler) string {
	return formatKVTitle("Motion Clock", data, st)
}

func formatPickHuman(data json.RawMessage, st term.Styler) string {
	return formatKVTitle("Hit Pick", data, st)
}

func formatTokenHuman(data json.RawMessage, st term.Styler) string {
	return formatKVTitle("Theme Tokens", data, st)
}

func formatKVTitle(title string, data json.RawMessage, st term.Styler) string {
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return ""
	}
	if len(obj) == 0 {
		return st.BoldCyan(title) + " " + st.Dim("(empty)")
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan(title))
	b.WriteByte('\n')
	writeKVMap(&b, obj, st, "  ")
	return strings.TrimRight(b.String(), "\n")
}

func formatGenericJSONHuman(data json.RawMessage, st term.Styler, limit int) string {
	var val any
	if err := json.Unmarshal(data, &val); err != nil {
		return string(data)
	}
	switch v := val.(type) {
	case map[string]any:
		if len(v) == 0 {
			return st.Dim("(empty object)")
		}
		var b strings.Builder
		writeKVMap(&b, v, st, "")
		return strings.TrimRight(b.String(), "\n")
	case []any:
		if len(v) == 0 {
			return st.Dim("(empty list)")
		}
		total := len(v)
		shown := v
		if limit > 0 && total > limit {
			shown = v[:limit]
		}
		var b strings.Builder
		for i, item := range shown {
			switch obj := item.(type) {
			case map[string]any:
				fmt.Fprintf(&b, "%s\n", st.Gray(fmt.Sprintf("[%d]", i)))
				writeKVMap(&b, obj, st, "  ")
			default:
				fmt.Fprintf(&b, "  • %s\n", formatScalar(item, st))
			}
		}
		if len(shown) < total {
			fmt.Fprintf(&b, "%s\n", st.Dim(fmt.Sprintf("… showing %d of %d (use --limit 0 for all)", len(shown), total)))
		}
		return strings.TrimRight(b.String(), "\n")
	default:
		return formatScalar(v, st)
	}
}

func writeKVMap(b *strings.Builder, m map[string]any, st term.Styler, indent string) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		val := m[k]
		switch nested := val.(type) {
		case map[string]any:
			if len(nested) == 0 {
				fmt.Fprintf(b, "%s%s: %s\n", indent, st.Cyan(k), st.Dim("{}"))
			} else {
				fmt.Fprintf(b, "%s%s:\n", indent, st.Cyan(k))
				writeKVMap(b, nested, st, indent+"  ")
			}
		case []any:
			if len(nested) == 0 {
				fmt.Fprintf(b, "%s%s: %s\n", indent, st.Cyan(k), st.Dim("[]"))
			} else if len(nested) <= 6 && isScalarSlice(nested) {
				parts := make([]string, len(nested))
				for i, item := range nested {
					parts[i] = formatScalar(item, st)
				}
				fmt.Fprintf(b, "%s%s: [%s]\n", indent, st.Cyan(k), strings.Join(parts, ", "))
			} else {
				fmt.Fprintf(b, "%s%s: %s\n", indent, st.Cyan(k), st.Dim(fmt.Sprintf("(%d items)", len(nested))))
			}
		default:
			fmt.Fprintf(b, "%s%s: %s\n", indent, st.Cyan(k), formatScalar(val, st))
		}
	}
}

func isScalarSlice(items []any) bool {
	for _, it := range items {
		switch it.(type) {
		case map[string]any, []any:
			return false
		}
	}
	return true
}

func formatScalar(v any, st term.Styler) string {
	switch x := v.(type) {
	case nil:
		return st.Dim("null")
	case bool:
		if x {
			return st.Green("true")
		}
		return st.Red("false")
	case float64:
		if x == float64(int64(x)) {
			return st.Yellow(fmt.Sprintf("%d", int64(x)))
		}
		return st.Yellow(fmt.Sprintf("%.3g", x))
	case string:
		return term.TruncateEnd(x, 80)
	default:
		return fmt.Sprint(x)
	}
}

func colorDuration(st term.Styler, d, warn, danger time.Duration) string {
	txt := term.FormatDuration(d)
	switch {
	case danger > 0 && d >= danger:
		return st.BoldRed(txt)
	case warn > 0 && d >= warn:
		return st.Yellow(txt)
	default:
		return st.Green(txt)
	}
}

func formatCapabilitiesHuman(data json.RawMessage, st term.Styler) string {
	var caps ctl.Capabilities
	if err := json.Unmarshal(data, &caps); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.BoldCyan("Capabilities"))
	fmt.Fprintf(&b, " %s\n", st.Dim(fmt.Sprintf("(%d commands)", len(caps.Commands))))

	fmt.Fprintf(&b, "  %-12s live_host=%s  attached_panel=%s  frame_capture=%s  explain_pixel=%s  state_vault=%s",
		st.Gray("features:"),
		formatBoolFlag(st, caps.LiveHost),
		formatBoolFlag(st, caps.AttachedPanel),
		formatBoolFlag(st, caps.FrameCapture),
		formatBoolFlag(st, caps.ExplainPixel),
		formatBoolFlag(st, caps.StateVault),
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
	fmt.Fprintf(&b, "  %-12s active_motions=%d  pending_scopes=%d  blockers=%d",
		st.Gray("counters:"), res.ActiveMotions, res.PendingScopes, len(res.Blockers),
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
	fmt.Fprintf(&b, "  %-12s prims=%s  batches=%s  layers=%d  early_z=%d  damage=%d",
		st.Gray("counts:"),
		st.Bold(fmt.Sprintf("%d", capSummary.PrimCount)),
		st.Bold(fmt.Sprintf("%d", capSummary.BatchCount)),
		capSummary.LayerCount,
		capSummary.EarlyZPrims,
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
