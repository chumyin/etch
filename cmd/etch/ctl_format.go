package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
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

func formatCtlResponse(sub string, data json.RawMessage, st styler, opts ctlFormatOpts) string {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return st.green("ok")
	}

	switch sub {
	case "status":
		if out := formatStatusHuman(trimmed, st); out != "" {
			return out
		}
	case "summary":
		if out := formatSummaryHuman(trimmed, st); out != "" {
			return out
		}
	case "memory":
		if out := formatMemoryHuman(trimmed, st); out != "" {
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

func formatStatusHuman(data json.RawMessage, st styler) string {
	var s ctlStatusPayload
	if err := json.Unmarshal(data, &s); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.boldCyan("Probe Status"))
	b.WriteByte('\n')

	overlayVal := s.Overlay
	if overlayVal == "" {
		overlayVal = "off"
	}
	if overlayVal == "off" {
		overlayVal = st.dim("off")
	} else {
		overlayVal = st.boldGreen(overlayVal)
	}
	jankStr := st.green("0")
	if s.JankCount > 0 {
		jankStr = st.boldRed(fmt.Sprintf("%d", s.JankCount))
	}
	maskNames := s.MaskNames
	if maskNames == "" {
		maskNames = "none"
	}

	fmt.Fprintf(&b, "  %-14s %s %s  %s %s  %s %s  %s %s\n",
		st.gray("counters:"),
		st.dim("epoch"), st.bold(fmt.Sprintf("%d", s.Epoch)),
		st.dim("frames"), st.bold(fmt.Sprintf("%d", s.Frames)),
		st.dim("wakeups"), fmt.Sprintf("%d", s.Wakeups),
		st.dim("jank"), jankStr,
	)
	fmt.Fprintf(&b, "  %-14s %d  %s %s\n",
		st.gray("rebuilds:"),
		s.RootRebuild,
		st.dim("overlay:"),
		overlayVal,
	)
	fmt.Fprintf(&b, "  %-14s %s %s  %s %v\n",
		st.gray("mask:"),
		st.cyan(maskNames),
		st.dim(fmt.Sprintf("(0x%02x)", s.Mask)),
		st.dim("storage:"), s.HasStorage,
	)
	if s.Runtime != nil {
		fmt.Fprintf(&b, "  %-14s %s  %s %d\n",
			st.gray("runtime:"),
			st.boldGreen(s.Runtime.Backend),
			st.dim("surfaces:"), s.Runtime.Surfaces,
		)
	}
	trigState := s.Trigger.State
	if trigState == "" {
		trigState = "idle"
	}
	trigStyled := st.dim(trigState)
	if s.Trigger.HasIncident {
		trigStyled = st.boldYellow(trigState + " (incident)")
	}
	fmt.Fprintf(&b, "  %-14s %s  %s %s  %s %d  %s %v\n",
		st.gray("trigger:"),
		trigStyled,
		st.dim("budget:"), formatDuration(time.Duration(s.Trigger.BudgetNS)),
		st.dim("post:"), s.Trigger.PostFrames,
		st.dim("one-shot:"), s.Trigger.OneShot,
	)
	capState := st.dim("inactive")
	if s.Capture.Active {
		capState = st.boldGreen("active")
	}
	fmt.Fprintf(&b, "  %-14s %s  %d/%d  %s %v",
		st.gray("capture:"),
		capState,
		s.Capture.Count, s.Capture.Capacity,
		st.dim("wrap:"), s.Capture.Wrap,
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

func formatSummaryHuman(data json.RawMessage, st styler) string {
	var s ctlSummaryPayload
	if err := json.Unmarshal(data, &s); err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(st.boldCyan("Probe Summary"))
	fmt.Fprintf(&b, " %s\n", st.dim(fmt.Sprintf("(epoch %d, buffered %d frames)", s.Epoch, s.Buffered)))

	jankStr := st.green(fmt.Sprintf("%d", s.JankCount))
	if s.JankCount > 0 {
		jankStr = st.boldRed(fmt.Sprintf("%d", s.JankCount))
	}
	fmt.Fprintf(&b, "  %-12s frames=%s  wakeups=%d  root_rebuilds=%d  jank=%s\n",
		st.gray("activity:"),
		st.bold(fmt.Sprintf("%d", s.TotalFrames)),
		s.Wakeups, s.RootRebuilds, jankStr,
	)
	fmt.Fprintf(&b, "  %-12s p50=%s  p95=%s  max=%s  %s=%s\n",
		st.gray("frame time:"),
		st.boldGreen(formatDuration(s.TotalP50)),
		colorDuration(st, s.TotalP95, 8*time.Millisecond, 16*time.Millisecond),
		colorDuration(st, s.TotalMax, 12*time.Millisecond, 20*time.Millisecond),
		st.dim("avg_upload"), formatBytes(s.AvgUploadBytes),
	)
	fmt.Fprintf(&b, "  %-12s full_damage=%d  cold_resume=%d  overlay_frames=%d",
		st.gray("pipeline:"),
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
			st.cyan(name),
			formatDuration(p95),
			formatDuration(mx),
		))
	}
	if len(phases) > 0 {
		b.WriteByte('\n')
		b.WriteString(st.gray("  phases:\n"))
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
		fmt.Fprintf(&b, "\n  %-12s %s", st.gray("wakes:"), strings.Join(wakes, "  "))
	}

	if len(s.ClipTierMax) >= 4 {
		fmt.Fprintf(&b, "\n  %-12s scissor=%d  sdf=%d  stencil=%d  a8=%d",
			st.gray("clip tiers:"),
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

func formatMemoryHuman(data json.RawMessage, st styler) string {
	var m ctlMemoryBundle
	if err := json.Unmarshal(data, &m); err != nil {
		return ""
	}
	s := m.Snapshot
	var b strings.Builder
	b.WriteString(st.boldCyan("Memory & Scene Residency"))
	fmt.Fprintf(&b, " %s\n", st.dim(fmt.Sprintf("(frame %d, tier %d)", s.Frame, s.ResidencyTier)))
	fmt.Fprintf(&b, "  %-12s mask=%s  shape=%s  color=%s  images=%s  purgeable=%s\n",
		st.gray("gpu/atlas:"),
		st.bold(formatBytes(s.AtlasMaskBytes)),
		st.bold(formatBytes(s.AtlasShapeBytes)),
		st.bold(formatBytes(s.AtlasColorBytes)),
		formatBytes(s.ImageCacheBytes),
		formatBytes(s.PurgeableBytes),
	)
	fmt.Fprintf(&b, "  %-12s chunks=%d  prims=%d  layers=%d  params=%d  bindings=%d  motions=%d  hits=%d",
		st.gray("retained:"),
		s.LiveChunks, s.LivePrims, s.LiveLayers, s.LiveParams, s.LiveBindings, s.ActiveMotions, s.HitRegions,
	)
	if s.HasGoMemStats {
		fmt.Fprintf(&b, "\n  %-12s heap_alloc=%s  total_alloc=%s  num_gc=%d",
			st.gray("go heap:"),
			st.boldGreen(formatBytes(s.HeapAlloc)),
			formatBytes(s.TotalAlloc),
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

func formatFramesHuman(data json.RawMessage, st styler, limit int) string {
	var frames []ctlFramePayload
	if err := json.Unmarshal(data, &frames); err != nil {
		return ""
	}
	if len(frames) == 0 {
		return st.dim("no frame records in buffer")
	}
	total := len(frames)
	start := 0
	if limit > 0 && total > limit {
		start = total - limit
	}
	shown := frames[start:]

	var b strings.Builder
	b.WriteString(st.boldCyan("Frames"))
	fmt.Fprintf(&b, " %s\n", st.dim(fmt.Sprintf("(%d recorded)", total)))
	fmt.Fprintf(&b, "  %s\n", st.gray("FRAME    SEQ    WAKE      TOTAL     DRAWS  INST   DMG   FLAGS"))
	for _, f := range shown {
		wake := "unknown"
		if int(f.Wake) < len(probeWakeNames) {
			wake = probeWakeNames[f.Wake]
		}
		var flags []string
		if f.Flags&(1<<2) != 0 {
			flags = append(flags, st.boldRed("JANK"))
		}
		if f.Flags&(1<<0) != 0 {
			flags = append(flags, st.yellow("cold"))
		}
		if f.Flags&(1<<1) != 0 {
			flags = append(flags, st.magenta("ovl"))
		}
		if f.RootRebuild {
			flags = append(flags, st.yellow("root"))
		} else if f.RebuiltScopes > 0 {
			flags = append(flags, st.cyan(fmt.Sprintf("scopes:%d", f.RebuiltScopes)))
		}
		if f.Skipped {
			flags = append(flags, st.red("skip"))
		}
		dmg := fmt.Sprintf("%d", f.DamageRects)
		if f.FullDamage {
			dmg = st.yellow("FULL")
		}
		flagStr := st.dim("-")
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
		fmt.Fprintf(&b, "  %s", st.dim(fmt.Sprintf("… showing latest %d of %d (use --limit 0 for all)", len(shown), total)))
	}
	return strings.TrimRight(b.String(), "\n")
}

type ctlScopePayload struct {
	Seq     uint64 `json:"Seq"`
	Frame   uint64 `json:"Frame"`
	ScopeID uint32 `json:"ScopeID"`
	Reason  uint8  `json:"Reason"`
}

func formatScopesHuman(data json.RawMessage, st styler, limit int) string {
	var scopes []ctlScopePayload
	if err := json.Unmarshal(data, &scopes); err != nil {
		return ""
	}
	if len(scopes) == 0 {
		return st.dim("no scope rebuild attributions buffered")
	}
	reasons := [...]string{"dirty_scope", "env_change", "state_mutation", "structural_watch", "root_fallback"}
	total := len(scopes)
	start := 0
	if limit > 0 && total > limit {
		start = total - limit
	}
	shown := scopes[start:]

	var b strings.Builder
	b.WriteString(st.boldCyan("Scope Rebuilds"))
	fmt.Fprintf(&b, " %s\n", st.dim(fmt.Sprintf("(%d recorded)", total)))
	for _, s := range shown {
		reason := fmt.Sprintf("reason(%d)", s.Reason)
		if int(s.Reason) < len(reasons) {
			reason = reasons[s.Reason]
		}
		fmt.Fprintf(&b, "  frame %-6d seq %-5d scope %-4d %s\n",
			s.Frame, s.Seq, s.ScopeID, st.yellow(reason),
		)
	}
	if start > 0 {
		fmt.Fprintf(&b, "  %s", st.dim(fmt.Sprintf("… showing latest %d of %d (use --limit 0 for all)", len(shown), total)))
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

func formatWindowsHuman(data json.RawMessage, st styler) string {
	var wins []ctlWindowPayload
	if err := json.Unmarshal(data, &wins); err != nil {
		return ""
	}
	if len(wins) == 0 {
		return st.dim("no open windows")
	}
	var b strings.Builder
	b.WriteString(st.boldCyan("Windows"))
	b.WriteByte('\n')
	for _, w := range wins {
		var flags []string
		if w.Focused {
			flags = append(flags, st.green("focused"))
		}
		if w.Maximized {
			flags = append(flags, st.cyan("max"))
		}
		if w.FullScreen {
			flags = append(flags, st.magenta("fullscreen"))
		}
		flagStr := ""
		if len(flags) > 0 {
			flagStr = "  [" + strings.Join(flags, ", ") + "]"
		}
		keyStr := ""
		if w.StateKey != "" {
			keyStr = " " + st.dim("("+w.StateKey+")")
		}
		fmt.Fprintf(&b, "  #%d  %s%s  %dx%d @ (%d,%d)%s\n",
			w.ID, st.bold(w.Title), keyStr, w.Width, w.Height, w.X, w.Y, flagStr,
		)
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatEnvHuman(data json.RawMessage, st styler) string {
	return formatKVTitle("Environment Overrides", data, st)
}

func formatMotionHuman(data json.RawMessage, st styler) string {
	return formatKVTitle("Motion Clock", data, st)
}

func formatPickHuman(data json.RawMessage, st styler) string {
	return formatKVTitle("Hit Pick", data, st)
}

func formatTokenHuman(data json.RawMessage, st styler) string {
	return formatKVTitle("Theme Tokens", data, st)
}

func formatKVTitle(title string, data json.RawMessage, st styler) string {
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return ""
	}
	if len(obj) == 0 {
		return st.boldCyan(title) + " " + st.dim("(empty)")
	}
	var b strings.Builder
	b.WriteString(st.boldCyan(title))
	b.WriteByte('\n')
	writeKVMap(&b, obj, st, "  ")
	return strings.TrimRight(b.String(), "\n")
}

func formatGenericJSONHuman(data json.RawMessage, st styler, limit int) string {
	var val any
	if err := json.Unmarshal(data, &val); err != nil {
		return string(data)
	}
	switch v := val.(type) {
	case map[string]any:
		if len(v) == 0 {
			return st.dim("(empty object)")
		}
		var b strings.Builder
		writeKVMap(&b, v, st, "")
		return strings.TrimRight(b.String(), "\n")
	case []any:
		if len(v) == 0 {
			return st.dim("(empty list)")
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
				fmt.Fprintf(&b, "%s\n", st.gray(fmt.Sprintf("[%d]", i)))
				writeKVMap(&b, obj, st, "  ")
			default:
				fmt.Fprintf(&b, "  • %s\n", formatScalar(item, st))
			}
		}
		if len(shown) < total {
			fmt.Fprintf(&b, "%s\n", st.dim(fmt.Sprintf("… showing %d of %d (use --limit 0 for all)", len(shown), total)))
		}
		return strings.TrimRight(b.String(), "\n")
	default:
		return formatScalar(v, st)
	}
}

func writeKVMap(b *strings.Builder, m map[string]any, st styler, indent string) {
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
				fmt.Fprintf(b, "%s%s: %s\n", indent, st.cyan(k), st.dim("{}"))
			} else {
				fmt.Fprintf(b, "%s%s:\n", indent, st.cyan(k))
				writeKVMap(b, nested, st, indent+"  ")
			}
		case []any:
			if len(nested) == 0 {
				fmt.Fprintf(b, "%s%s: %s\n", indent, st.cyan(k), st.dim("[]"))
			} else if len(nested) <= 6 && isScalarSlice(nested) {
				parts := make([]string, len(nested))
				for i, item := range nested {
					parts[i] = formatScalar(item, st)
				}
				fmt.Fprintf(b, "%s%s: [%s]\n", indent, st.cyan(k), strings.Join(parts, ", "))
			} else {
				fmt.Fprintf(b, "%s%s: %s\n", indent, st.cyan(k), st.dim(fmt.Sprintf("(%d items)", len(nested))))
			}
		default:
			fmt.Fprintf(b, "%s%s: %s\n", indent, st.cyan(k), formatScalar(val, st))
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

func formatScalar(v any, st styler) string {
	switch x := v.(type) {
	case nil:
		return st.dim("null")
	case bool:
		if x {
			return st.green("true")
		}
		return st.red("false")
	case float64:
		if x == float64(int64(x)) {
			return st.yellow(fmt.Sprintf("%d", int64(x)))
		}
		return st.yellow(fmt.Sprintf("%.3g", x))
	case string:
		return truncateEnd(x, 80)
	default:
		return fmt.Sprint(x)
	}
}

func colorDuration(st styler, d, warn, danger time.Duration) string {
	txt := formatDuration(d)
	switch {
	case danger > 0 && d >= danger:
		return st.boldRed(txt)
	case warn > 0 && d >= warn:
		return st.yellow(txt)
	default:
		return st.green(txt)
	}
}
