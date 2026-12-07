package ctlcmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ekesti/etch/cmd/etch/internal/term"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

type devtoolsTestHarness struct {
	upstream *ctl.Server
	host     *ctl.Server

	mu         sync.Mutex
	mountCfg   ctl.MountConfig
	overrides  []ctl.NodeOverridePatch
	vaultItems map[string]any
	clearedCap bool
}

func newDevToolsTestHarness(t *testing.T) *devtoolsTestHarness {
	t.Helper()
	gap := float32(12)
	bg := "#18181B"
	h := &devtoolsTestHarness{
		mountCfg: ctl.MountConfig{
			Mode:   ctl.MountAttachedPanel,
			Edge:   "right",
			Open:   true,
			Width:  360,
			Height: 640,
		},
		overrides: []ctl.NodeOverridePatch{
			{NodeID: 7, TestID: "card", Gap: &gap, Bg: &bg},
		},
		vaultItems: map[string]any{
			"counter":   42,
			"activeTab": "overview",
		},
	}

	// Upstream Process B server with DisableGlobals: true and view/probe commands.
	upRec := probe.NewRecorder(true)
	upSrv, err := ctl.ListenWithOptions("127.0.0.1:0", upRec, ctl.ServerOptions{
		DisableGlobals: true,
		Commands: map[string]ctl.RawCommandHandler{
			ctl.CmdAudit: func(args []string, _ string) (any, error) {
				sub := "all"
				if len(args) > 0 {
					sub = strings.ToLower(args[0])
				}
				layoutRes := ctl.AuditLayoutResult{
					NodeCount: 42,
					Issues: []ctl.LayoutIssue{
						{
							Kind:         "zero_size",
							NodeID:       9,
							TestID:       "empty-pill",
							Detail:       "visible node laid out at 0x20",
							Bounds:       ctl.Rect{X: 10, Y: 20, W: 0, H: 20},
							ParentBounds: ctl.Rect{X: 0, Y: 0, W: 400, H: 200},
						},
						{
							Kind:   "overflow_x",
							NodeID: 14,
							Label:  "Long Title",
							Detail: "exceeds parent width by 24px",
							Bounds: ctl.Rect{X: 0, Y: 40, W: 424, H: 24},
						},
					},
				}
				idleRes := ctl.AuditIdleResult{
					Idle:          false,
					ActiveMotions: 1,
					PendingScopes: 2,
					Blockers: []ctl.IdleBlocker{
						{Kind: "motion", ID: "dock-x", Detail: "v=12.4"},
						{Kind: "scope", ID: "sidebar.list"},
					},
				}
				parityRes := ctl.AuditParityResult{
					OK:                 true,
					Backend:            "metal",
					Viewport:           [2]int{800, 600},
					Scale:              2,
					PixelChecked:       true,
					MaxDelta:           0,
					TotalPixels:        800 * 600,
					DrawableDeferrals:  2,
					SlabSyncRecoveries: 1,
				}
				switch sub {
				case "layout":
					return layoutRes, nil
				case "idle":
					return idleRes, nil
				case "parity":
					return parityRes, nil
				case "all":
					return ctl.AuditAllResult{Layout: &layoutRes, Idle: &idleRes, Parity: &parityRes}, nil
				default:
					return nil, fmt.Errorf("unknown audit subcommand %q", sub)
				}
			},
			ctl.CmdTasks: func(args []string, _ string) (any, error) {
				if len(args) > 0 && args[0] == "clear" {
					return ctl.TasksResult{ActiveCount: 1, TotalStarted: 2}, nil
				}
				return ctl.TasksResult{
					ActiveCount:    1,
					TotalStarted:   2,
					TotalCanceled:  1,
					TotalRestarts:  1,
					Active: []ctl.TaskInfo{
						{
							ID:      2,
							ScopeID: 7,
							NodeID:  11,
							TestID:  "search-results",
							Key:     "query=go",
							KeyType: "string",
							Status:  "running",
							AgeMS:   42.5,
						},
					},
					History: []ctl.TaskInfo{
						{
							ID:           1,
							ScopeID:      7,
							NodeID:       11,
							Key:          "query=g",
							Status:       "canceled",
							CancelReason: "key_changed",
							DurationMS:   12.0,
							DrainMS:      0.4,
						},
					},
				}, nil
			},
			ctl.CmdInput: func(args []string, _ string) (any, error) {
				if len(args) > 0 && args[0] == "log" {
					args = args[1:]
				}
				events := []ctl.InputEventRecord{
					{
						Seq:          1,
						TimestampNS:  1000,
						Kind:         "PointerMove",
						X:            50,
						Y:            60,
						Outcome:      "Ignored",
						TargetNodeID: 2,
					},
					{
						Seq:          2,
						TimestampNS:  2000,
						Kind:         "PointerDown",
						X:            100,
						Y:            200,
						Outcome:      "Handled",
						TargetNodeID: 7,
						TargetTestID: "submit-btn",
						HitStack:     []uint64{1, 3, 7},
						CapturedBy:   7,
					},
					{
						Seq:         3,
						TimestampNS: 3000,
						Kind:        "KeyDown",
						Key:         "Enter",
						Outcome:     "Blocked",
						BlockedBy:   "modal-scrim",
					},
				}
				lim := 0
				for i := 0; i < len(args); i++ {
					if args[i] == "--limit" && i+1 < len(args) {
						_, _ = fmt.Sscanf(args[i+1], "%d", &lim)
						i++
					} else if _, serr := fmt.Sscanf(args[i], "%d", &lim); serr == nil {
					}
				}
				if lim > 0 && lim < len(events) {
					events = events[len(events)-lim:]
				}
				return ctl.ExplainInputResult{Events: events}, nil
			},
			ctl.CmdNode: func(args []string, rawArgs string) (any, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				if len(args) > 0 && strings.EqualFold(args[0], "override") {
					args = args[1:]
					if idx := strings.Index(strings.ToLower(rawArgs), "override"); idx >= 0 {
						rawArgs = strings.TrimSpace(rawArgs[idx+len("override"):])
					}
				}
				op := "get"
				if len(args) > 0 {
					op = strings.ToLower(args[0])
				}
				switch op {
				case "get":
					cp := slices.Clone(h.overrides)
					return ctl.NodeOverrideResult{
						Active:    cp,
						GoSnippet: `.Gap(12).Bg(ui.Hex(0x18181B))`,
					}, nil
				case "set":
					payload := strings.TrimSpace(strings.TrimPrefix(rawArgs, args[0]))
					var patch ctl.NodeOverridePatch
					if err := json.Unmarshal([]byte(payload), &patch); err != nil {
						return nil, err
					}
					replaced := false
					for i := range h.overrides {
						if h.overrides[i].NodeID == patch.NodeID {
							h.overrides[i] = patch
							replaced = true
							break
						}
					}
					if !replaced {
						h.overrides = append(h.overrides, patch)
					}
					return ctl.NodeOverrideResult{
						Active:    slices.Clone(h.overrides),
						GoSnippet: fmt.Sprintf(`// node #%d updated`, patch.NodeID),
					}, nil
				case "clear":
					if len(args) >= 2 {
						var id uint64
						if _, serr := fmt.Sscanf(args[1], "%d", &id); serr == nil {
							var kept []ctl.NodeOverridePatch
							for _, o := range h.overrides {
								if o.NodeID != id {
									kept = append(kept, o)
								}
							}
							h.overrides = kept
						}
					} else {
						h.overrides = nil
					}
					return ctl.NodeOverrideResult{Active: slices.Clone(h.overrides)}, nil
				default:
					return nil, fmt.Errorf("unknown op %q", op)
				}
			},
			ctl.CmdJank: func(args []string, _ string) (any, error) {
				frames := []ctl.JankFrameEntry{
					{
						Seq:         11,
						TimestampNS: 1000,
						TotalNS:     19_500_000,
						BuildNS:     3_000_000,
						LayoutNS:    6_000_000,
						CommitNS:    1_500_000,
						CompileNS:   4_000_000,
						RenderNS:    5_000_000,
						DirtyScopes: []string{"sidebar.tree"},
						PrimCount:   120,
						BatchCount:  4,
						CaptureID:   2,
					},
					{
						Seq:         12,
						TimestampNS: 2000,
						TotalNS:     24_000_000,
						BuildNS:     4_000_000,
						LayoutNS:    8_000_000,
						CommitNS:    2_000_000,
						CompileNS:   5_000_000,
						RenderNS:    5_000_000,
						DirtyScopes: []string{"dashboard.root", "chart.grid"},
						PrimCount:   240,
						BatchCount:  8,
						CaptureID:   3,
					},
				}
				lim := 0
				for i := 0; i < len(args); i++ {
					if args[i] == "bundle" {
						continue
					}
					if args[i] == "--limit" && i+1 < len(args) {
						_, _ = fmt.Sscanf(args[i+1], "%d", &lim)
						i++
					} else if _, serr := fmt.Sscanf(args[i], "%d", &lim); serr == nil {
					}
				}
				if lim > 0 && lim < len(frames) {
					frames = frames[len(frames)-lim:]
				}
				return ctl.JankBundleResult{
					ThresholdMS: 16.6,
					Frames:      frames,
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("ListenWithOptions upstream: %v", err)
	}
	t.Cleanup(func() { _ = upSrv.Close() })
	h.upstream = upSrv

	// Process A aggregator server proxying unknown commands to upstream.
	hostSrv, err := ctl.ListenWithOptions("127.0.0.1:0", nil, ctl.ServerOptions{
		DisableGlobals: true,
		Capabilities: func() ctl.Capabilities {
			return ctl.Capabilities{
				LiveHost:      true,
				AttachedPanel: true,
				FrameCapture:  true,
				ExplainPixel:  true,
				StateVault:    true,
			}
		},
		Commands: map[string]ctl.RawCommandHandler{
			ctl.CmdPixel: func(args []string, _ string) (any, error) {
				var x, y int
				if len(args) >= 2 {
					_, _ = fmt.Sscanf(args[0], "%d", &x)
					_, _ = fmt.Sscanf(args[1], "%d", &y)
				}
				return ctl.ExplainPixelResult{
					X:    x,
					Y:    y,
					RGBA: [4]uint8{22, 22, 26, 242},
					Hex:  "#16161AF2",
					Primitives: []ctl.PixelPrimHit{
						{
							Index:    2,
							Kind:     "rect",
							LayerID:  1,
							Bounds:   ctl.Rect{X: 0, Y: 0, W: 100, H: 100},
							Opacity:  1.0,
							EarlyZ:   true,
							ColorHex: "#16161AF2",
						},
					},
					L2HitIDs:    []uint64{1, 7},
					L2TopTestID: "card",
					L2TopLabel:  "Summary Card",
				}, nil
			},
			ctl.CmdXray: func(args []string, _ string) (any, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				op := "now"
				if len(args) > 0 {
					op = strings.ToLower(args[0])
				}
				summary := ctl.FrameCaptureSummary{
					CaptureID:   3,
					TimestampNS: 5000,
					Viewport:    [2]int{960, 640},
					Scale:       2,
					PrimCount:   180,
					BatchCount:  6,
					LayerCount:  3,
					EarlyZPrims: 90,
					DamageRects: []ctl.Rect{{X: 0, Y: 0, W: 960, H: 640}},
					Layers:      []ctl.LayerSummary{{ID: 0, Opacity: 1, PrimCount: 150, Visible: true}},
					Batches:     []ctl.BatchSummary{{Index: 0, Kind: "rect", LayerID: 0, PrimCount: 90, BreakReason: "layer_change"}},
				}
				switch op {
				case "list":
					if h.clearedCap {
						return []ctl.FrameCaptureSummary{}, nil
					}
					return []ctl.FrameCaptureSummary{
						{CaptureID: 2, Viewport: [2]int{960, 640}, Scale: 2, PrimCount: 120, BatchCount: 4, LayerCount: 2, EarlyZPrims: 40},
						summary,
					}, nil
				case "clear":
					h.clearedCap = true
					return map[string]any{"cleared": true, "removed": 2}, nil
				default:
					h.clearedCap = false
					return summary, nil
				}
			},
			ctl.CmdVault: func(args []string, _ string) (any, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				op := "list"
				if len(args) > 0 {
					op = strings.ToLower(args[0])
				}
				if op == "clear" {
					n := len(h.vaultItems)
					h.vaultItems = map[string]any{}
					return map[string]any{"cleared": true, "removed": n}, nil
				}
				entries := make([]map[string]any, 0, len(h.vaultItems))
				for k, v := range h.vaultItems {
					entries = append(entries, map[string]any{
						"key":   k,
						"type":  fmt.Sprintf("%T", v),
						"value": v,
					})
				}
				return map[string]any{"entries": entries, "count": len(entries)}, nil
			},
			ctl.CmdMount: func(args []string, rawArgs string) (any, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				if len(args) > 0 && strings.EqualFold(args[0], "set") {
					payload := strings.TrimSpace(strings.TrimPrefix(rawArgs, args[0]))
					var next ctl.MountConfig
					if err := json.Unmarshal([]byte(payload), &next); err != nil {
						return nil, err
					}
					h.mountCfg = next
				}
				return h.mountCfg, nil
			},
		},
		Fallback: func(rawLine string) (ctl.Response, bool, error) {
			cl, derr := ctl.Dial(upSrv.Addr())
			if derr != nil {
				return ctl.Response{}, false, derr
			}
			defer cl.Close()
			resp, cerr := cl.Command(rawLine)
			if cerr != nil {
				return ctl.Response{}, false, cerr
			}
			return resp, true, nil
		},
	})
	if err != nil {
		t.Fatalf("ListenWithOptions host: %v", err)
	}
	t.Cleanup(func() { _ = hostSrv.Close() })
	h.host = hostSrv
	return h
}

func runCLIForTest(addr string, args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	full := append([]string{"--addr", addr}, args...)
	code := runWithIO(full, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestDevToolsCLIJSONAndFormattedOutput(t *testing.T) {
	t.Parallel()
	h := newDevToolsTestHarness(t)
	addr := h.host.Addr()
	colorSt := term.Styler{Enabled: true}
	plainSt := term.Styler{Enabled: false}

	// 1. capabilities (--json + formatted TTY/plain)
	code, out, errOut := runCLIForTest(addr, "--json", "capabilities")
	if code != 0 || errOut != "" {
		t.Fatalf("capabilities --json failed (%d): %s", code, errOut)
	}
	var capResp struct {
		OK   bool             `json:"ok"`
		Data ctl.Capabilities `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &capResp); err != nil || !capResp.OK || !capResp.Data.LiveHost || !capResp.Data.ExplainPixel {
		t.Fatalf("unexpected capabilities JSON: err=%v out=%s", err, out)
	}
	code, humanCap, _ := runCLIForTest(addr, "capabilities")
	if code != 0 || !strings.Contains(humanCap, "Capabilities") || !strings.Contains(humanCap, "live_host=yes") {
		t.Fatalf("unexpected capabilities human output: code=%d out=%s", code, humanCap)
	}

	// 2. audit layout
	code, out, errOut = runCLIForTest(addr, "--json", "audit", "layout")
	if code != 0 || errOut != "" {
		t.Fatalf("audit layout --json failed (%d): %s", code, errOut)
	}
	var layoutResp struct {
		OK   bool                  `json:"ok"`
		Data ctl.AuditLayoutResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &layoutResp); err != nil || !layoutResp.OK || layoutResp.Data.NodeCount != 42 || len(layoutResp.Data.Issues) != 2 {
		t.Fatalf("unexpected audit layout JSON: err=%v out=%s", err, out)
	}
	code, humanLayout, _ := runCLIForTest(addr, "audit", "layout")
	if code != 0 || !strings.Contains(humanLayout, "empty-pill") || !strings.Contains(humanLayout, "overflow_x") {
		t.Fatalf("unexpected audit layout human output: %s", humanLayout)
	}

	// 3. audit idle & audit all
	code, out, _ = runCLIForTest(addr, "--json", "audit", "idle")
	if code != 0 {
		t.Fatalf("audit idle --json failed: %d", code)
	}
	var idleResp struct {
		OK   bool                `json:"ok"`
		Data ctl.AuditIdleResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &idleResp); err != nil || idleResp.Data.Idle || idleResp.Data.ActiveMotions != 1 {
		t.Fatalf("unexpected audit idle JSON: %s", out)
	}
	code, humanIdle, _ := runCLIForTest(addr, "audit", "idle")
	if code != 0 || !strings.Contains(humanIdle, "BUSY") || !strings.Contains(humanIdle, "dock-x") {
		t.Fatalf("unexpected audit idle human output: %s", humanIdle)
	}
	code, humanAll, _ := runCLIForTest(addr, "audit", "all")
	if code != 0 || !strings.Contains(humanAll, "Layout Audit") || !strings.Contains(humanAll, "Idle Audit") {
		t.Fatalf("unexpected audit all human output: %s", humanAll)
	}

	// 4. input [log [limit]]
	code, out, _ = runCLIForTest(addr, "--json", "input", "log", "2")
	if code != 0 {
		t.Fatalf("input log 2 --json failed: %d", code)
	}
	var inputResp struct {
		OK   bool                   `json:"ok"`
		Data ctl.ExplainInputResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &inputResp); err != nil || len(inputResp.Data.Events) != 2 {
		t.Fatalf("expected 2 events from input log 2, got err=%v out=%s", err, out)
	}
	code, humanInput, _ := runCLIForTest(addr, "input", "log")
	if code != 0 || !strings.Contains(humanInput, "submit-btn") || !strings.Contains(humanInput, "modal-scrim") {
		t.Fatalf("unexpected input log human output: %s", humanInput)
	}

	// 5. pixel <x> <y>
	code, out, _ = runCLIForTest(addr, "--json", "pixel", "120", "240")
	if code != 0 {
		t.Fatalf("pixel --json failed: %d", code)
	}
	var pxResp struct {
		OK   bool                   `json:"ok"`
		Data ctl.ExplainPixelResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &pxResp); err != nil || pxResp.Data.Hex != "#16161AF2" || pxResp.Data.X != 120 || pxResp.Data.Y != 240 {
		t.Fatalf("unexpected pixel JSON: %s", out)
	}
	code, humanPx, _ := runCLIForTest(addr, "pixel", "120", "240")
	if code != 0 || !strings.Contains(humanPx, "#16161AF2") || !strings.Contains(humanPx, "Summary Card") {
		t.Fatalf("unexpected pixel human output: %s", humanPx)
	}

	// 6. xray [now|last|list|clear]
	for _, subOp := range []string{"now", "last", "list", "clear"} {
		code, out, errOut = runCLIForTest(addr, "--json", "xray", subOp)
		if code != 0 || errOut != "" {
			t.Fatalf("xray %s --json failed (%d): %s", subOp, code, errOut)
		}
		code, humanCapOut, errOut := runCLIForTest(addr, "xray", subOp)
		if code != 0 || errOut != "" || humanCapOut == "" {
			t.Fatalf("xray %s human failed (%d): %s", subOp, code, errOut)
		}
	}
	// Restore capture state and verify list & single summary formatting.
	_, _, _ = runCLIForTest(addr, "xray", "now")
	code, listHuman, _ := runCLIForTest(addr, "xray", "list")
	if code != 0 || !strings.Contains(listHuman, "Frame Captures") || !strings.Contains(listHuman, "#3") {
		t.Fatalf("unexpected xray list output: %s", listHuman)
	}

	// 7. jank bundle [limit]
	code, out, _ = runCLIForTest(addr, "--json", "jank", "bundle", "1")
	if code != 0 {
		t.Fatalf("jank bundle 1 --json failed: %d", code)
	}
	var jankResp struct {
		OK   bool                 `json:"ok"`
		Data ctl.JankBundleResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &jankResp); err != nil || len(jankResp.Data.Frames) != 1 || jankResp.Data.Frames[0].Seq != 12 {
		t.Fatalf("unexpected jank bundle JSON: %s", out)
	}
	code, humanJank, _ := runCLIForTest(addr, "jank", "bundle")
	if code != 0 || !strings.Contains(humanJank, "dashboard.root") || !strings.Contains(humanJank, "24.00ms") {
		t.Fatalf("unexpected jank bundle human output: %s", humanJank)
	}

	// 8. node override [get|set <json>|clear [id]]
	code, humanOverride, _ := runCLIForTest(addr, "node", "override", "get")
	if code != 0 || !strings.Contains(humanOverride, "#7") || !strings.Contains(humanOverride, ".Gap(12)") {
		t.Fatalf("unexpected node override get output: %s", humanOverride)
	}
	code, out, errOut = runCLIForTest(addr, "--json", "node", "override", "set", "{\n  \"node_id\": 19,\n  \"gap\": 8\n}")
	if code != 0 || errOut != "" {
		t.Fatalf("node override set --json failed (%d): %s", code, errOut)
	}
	var ovResp struct {
		OK   bool                   `json:"ok"`
		Data ctl.NodeOverrideResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &ovResp); err != nil || len(ovResp.Data.Active) != 2 {
		t.Fatalf("unexpected node override set JSON: %s", out)
	}
	code, _, _ = runCLIForTest(addr, "node", "override", "clear", "19")
	if code != 0 {
		t.Fatalf("node override clear 19 failed: %d", code)
	}
	code, out, _ = runCLIForTest(addr, "--json", "node", "override", "clear")
	if code != 0 {
		t.Fatalf("node override clear failed: %d", code)
	}
	if err := json.Unmarshal([]byte(out), &ovResp); err != nil || len(ovResp.Data.Active) != 0 {
		t.Fatalf("expected empty active overrides after clear, got: %s", out)
	}

	// 9. vault [list|clear]
	code, humanVault, _ := runCLIForTest(addr, "vault", "list")
	if code != 0 || !strings.Contains(humanVault, "State Vault") || !strings.Contains(humanVault, "counter") {
		t.Fatalf("unexpected vault list output: %s", humanVault)
	}
	code, out, _ = runCLIForTest(addr, "--json", "vault", "clear")
	if code != 0 || !strings.Contains(out, `"cleared":true`) {
		t.Fatalf("unexpected vault clear JSON: code=%d out=%s", code, out)
	}

	// 10. mount [get|set <json>]
	code, humanMount, _ := runCLIForTest(addr, "mount", "get")
	if code != 0 || !strings.Contains(humanMount, "attached_panel") || !strings.Contains(humanMount, "360x640") {
		t.Fatalf("unexpected mount get output: %s", humanMount)
	}
	code, out, errOut = runCLIForTest(addr, "--json", "mount", "set", `{"mode":"detached_window","open":true,"width":480,"height":720}`)
	if code != 0 || errOut != "" {
		t.Fatalf("mount set --json failed (%d): %s", code, errOut)
	}
	var mountResp struct {
		OK   bool            `json:"ok"`
		Data ctl.MountConfig `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &mountResp); err != nil || mountResp.Data.Mode != ctl.MountDetachedWindow || mountResp.Data.Width != 480 {
		t.Fatalf("unexpected mount set JSON: %s", out)
	}

	// Verify TTY ANSI colorized formatting vs plain formatting on live server responses.
	cl, err := ctl.Dial(addr)
	if err != nil {
		t.Fatalf("Dial host: %v", err)
	}
	defer cl.Close()

	liveChecks := []struct {
		cmdLine string
		sub     string
		want    string
	}{
		{"capabilities", ctl.CmdCapabilities, "Capabilities"},
		{"audit layout", ctl.CmdAudit, "Layout Audit"},
		{"audit idle", ctl.CmdAudit, "Idle Audit"},
		{"tasks", ctl.CmdTasks, "Tasks X-Ray"},
		{"input log", ctl.CmdInput, "Input Attribution"},
		{"pixel 120 240", ctl.CmdPixel, "Explain Pixel"},
		{"xray now", ctl.CmdXray, "Frame Capture"},
		{"jank bundle", ctl.CmdJank, "Jank Bundle"},
		{"node override get", ctl.CmdNode, "Node Overrides"},
		{"vault list", ctl.CmdVault, "State Vault"},
		{"mount get", ctl.CmdMount, "DevTools Mount"},
	}
	for _, tc := range liveChecks {
		resp, cerr := cl.Command(tc.cmdLine)
		if cerr != nil || !resp.OK {
			t.Fatalf("command %q failed: err=%v resp=%+v", tc.cmdLine, cerr, resp)
		}
		colored := formatCtlResponse(tc.sub, resp.Data, colorSt, ctlFormatOpts{Limit: 20})
		if !strings.Contains(colored, "\x1b[") || !strings.Contains(colored, tc.want) {
			t.Fatalf("expected ANSI-colored %q output for %q, got:\n%q", tc.want, tc.cmdLine, colored)
		}
		plain := formatCtlResponse(tc.sub, resp.Data, plainSt, ctlFormatOpts{Limit: 20})
		if strings.Contains(plain, "\x1b[") || !strings.Contains(plain, tc.want) {
			t.Fatalf("expected plain %q output without ANSI escapes for %q, got:\n%q", tc.want, tc.cmdLine, plain)
		}
	}
}

func TestDevToolsCLIValidationAndHelp(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	code := runWithIO([]string{"--help"}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected --help exit 0, got %d", code)
	}
	help := out.String()
	for _, cmd := range []string{
		ctl.CmdCapabilities,
		ctl.CmdAudit,
		ctl.CmdInput,
		ctl.CmdPixel,
		ctl.CmdXray,
		ctl.CmdJank,
		ctl.CmdNode,
		ctl.CmdVault,
		ctl.CmdMount,
	} {
		if !strings.Contains(help, cmd) {
			t.Fatalf("expected help text to include %q, got:\n%s", cmd, help)
		}
	}

	badCases := [][]string{
		{"capabilities", "extra"},
		{"audit", "bogus"},
		{"audit", "layout", "extra"},
		{"tasks", "bogus"},
		{"tasks", "-1"},
		{"input", "-1"},
		{"input", "abc"},
		{"pixel", "10"},
		{"pixel", "x", "20"},
		{"pixel", "NaN", "20"},
		{"xray", "bogus"},
		{"jank", "bundle", "-5"},
		{"node", "override", "set"},
		{"node", "override", "set", "{not-json"},
		{"node", "override", "clear", "1", "2"},
		{"node", "override", "bogus"},
		{"vault", "bogus"},
		{"mount", "set"},
		{"mount", "set", "{not-json"},
		{"mount", "bogus"},
	}
	for _, args := range badCases {
		var o, e bytes.Buffer
		c := runWithIO(args, strings.NewReader(""), &o, &e)
		if c != 2 {
			t.Fatalf("expected exit code 2 for %v, got %d (err=%q)", args, c, e.String())
		}
	}
}

func TestDevToolsFormattersEdgeCases(t *testing.T) {
	t.Parallel()
	plain := term.Styler{Enabled: false}

	if out := formatAuditLayoutHuman(json.RawMessage(`{"node_count":15,"issues":[]}`), plain, 20); !strings.Contains(out, "no layout issues detected") {
		t.Fatalf("unexpected empty audit-layout output: %s", out)
	}
	if out := formatAuditIdleHuman(json.RawMessage(`{"idle":true,"active_motions":0,"pending_scopes":0}`), plain); !strings.Contains(out, "IDLE") {
		t.Fatalf("unexpected idle audit-idle output: %s", out)
	}
	if out := formatTasksHuman(json.RawMessage(`{"active_count":1,"canceling_count":1,"leak_suspects":1,"total_started":3,"total_completed":1,"total_canceled":1,"total_restarts":1,"active":[{"id":3,"scope_id":4,"node_id":9,"test_id":"feed","key":"page=2","status":"canceling","cancel_reason":"unmount","age_ms":900,"drain_ms":650,"leak_suspect":true}]}`), plain, 20); !strings.Contains(out, "LEAK SUSPECTS") || !strings.Contains(out, "page=2") {
		t.Fatalf("unexpected tasks human output: %s", out)
	}
	if out := formatTasksHuman(json.RawMessage(`{"active_count":0,"total_started":0,"total_completed":0,"total_canceled":0,"total_restarts":0}`), plain, 20); !strings.Contains(out, "no active ui.Task goroutines") {
		t.Fatalf("unexpected empty tasks output: %s", out)
	}
	if out := formatAuditParityHuman(json.RawMessage(`{"ok":true,"backend":"metal","viewport":[800,600],"scale":2,"pixel_checked":true,"max_delta":0,"mismatch_pixels":0,"total_pixels":480000,"unrendered_overwrites":1,"drawable_deferrals":2,"render_errors":0,"slab_sync_recoveries":1}`), plain); !strings.Contains(out, "OK") || !strings.Contains(out, "max_delta=0") {
		t.Fatalf("unexpected audit-parity human output: %s", out)
	}
	if out := formatAuditParityHuman(json.RawMessage(`{"ok":false,"backend":"metal","viewport":[800,600],"scale":2,"pixel_checked":true,"max_delta":99,"mismatch_pixels":12,"total_pixels":480000,"first_mismatch_xy":[40,80],"got_rgba":[1,2,3,4],"want_rgba":[100,2,3,4],"unrendered_overwrites":1,"drawable_deferrals":0,"render_errors":0,"slab_sync_recoveries":0,"integrity_issues":["prim 1 OOB"]}`), plain); !strings.Contains(out, "FAIL") || !strings.Contains(out, "prim 1 OOB") {
		t.Fatalf("unexpected failing audit-parity human output: %s", out)
	}
	if out := formatExplainInputHuman(json.RawMessage(`{"events":[]}`), plain, 20); !strings.Contains(out, "no input events recorded") {
		t.Fatalf("unexpected empty explain-input output: %s", out)
	}
	if out := formatExplainPixelHuman(json.RawMessage(`{"x":1,"y":2,"rgba":[0,0,0,0],"hex":"#00000000","primitives":[]}`), plain); !strings.Contains(out, "(none)") {
		t.Fatalf("unexpected empty explain-pixel output: %s", out)
	}
	if out := formatJankBundleHuman(json.RawMessage(`{"threshold_ms":16.6,"frames":[]}`), plain, 20); !strings.Contains(out, "no jank frames recorded") {
		t.Fatalf("unexpected empty jank-bundle output: %s", out)
	}
	if out := formatVaultHuman(json.RawMessage(`["alpha","beta","gamma"]`), plain, 2); !strings.Contains(out, "showing 2 of 3") {
		t.Fatalf("unexpected sliced vault string-list output: %s", out)
	}
}

func TestDevToolsCLIConcurrentRace(t *testing.T) {
	t.Parallel()
	h := newDevToolsTestHarness(t)
	addr := h.host.Addr()

	cmds := [][]string{
		{"--json", "capabilities"},
		{"audit", "layout"},
		{"audit", "idle"},
		{"audit", "parity"},
		{"input", "log", "2"},
		{"pixel", "40", "80"},
		{"xray", "now"},
		{"jank", "bundle", "1"},
		{"node", "override", "get"},
		{"vault", "list"},
		{"mount", "get"},
	}

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < len(cmds); i++ {
				args := cmds[(worker+i)%len(cmds)]
				code, out, errOut := runCLIForTest(addr, args...)
				if code != 0 || strings.TrimSpace(out) == "" || errOut != "" {
					t.Errorf("concurrent cmd %v failed: code=%d out=%q err=%q", args, code, out, errOut)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestCtlCallsitesTreeDisplayAndTraceStopReplayFile(t *testing.T) {
	t.Parallel()
	var replayedRaw string
	srv, err := ctl.ListenWithOptions("127.0.0.1:0", probe.NewRecorder(false), ctl.ServerOptions{
		DisableGlobals: true,
		Commands: map[string]ctl.RawCommandHandler{
			ctl.CmdCallsites: func(args []string, _ string) (any, error) {
				return map[string]bool{"enabled": len(args) > 0 && args[0] == "on"}, nil
			},
			"trace": func(args []string, rawArgs string) (any, error) {
				if len(args) > 0 && args[0] == "stop" {
					return map[string]any{
						"recording": false,
						"count":     1,
						"events":    []map[string]any{{"OffsetNS": 0, "Event": map[string]any{"Kind": 1, "X": 10, "Y": 20}}},
					}, nil
				}
				if len(args) > 0 && args[0] == "replay" {
					replayedRaw = rawArgs
					return map[string]int{"replayed": 1}, nil
				}
				return map[string]any{"recording": false, "count": 0}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	addr := srv.Addr()
	code, out, errOut := runCLIForTest(addr, ctl.CmdCallsites, "on")
	if code != 0 || errOut != "" || !strings.Contains(out, "Callsites:") || !strings.Contains(out, "enabled") {
		t.Fatalf("callsites on failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Render callsite in human tree output.
	treeLine := formatTreeNodeLine(ctlTreeNode{
		ID:       7,
		Kind:     "Box",
		Visible:  true,
		Callsite: "app/main.go:42",
	}, term.NewStyler(io.Discard, true), false, 120)
	if !strings.Contains(treeLine, "@app/main.go:42") {
		t.Fatalf("formatTreeNodeLine missing callsite: %q", treeLine)
	}

	// trace stop -o <file> and trace replay <file>
	tracePath := filepath.Join(t.TempDir(), "recorded.json")
	code, out, errOut = runCLIForTest(addr, "trace", "stop", "-o", tracePath)
	if code != 0 || errOut != "" || !strings.Contains(out, "wrote trace:") {
		t.Fatalf("trace stop -o failed: code=%d out=%q err=%q", code, out, errOut)
	}
	raw, err := os.ReadFile(tracePath)
	if err != nil || !strings.Contains(string(raw), `"events"`) {
		t.Fatalf("trace file invalid: err=%v raw=%q", err, string(raw))
	}
	code, out, errOut = runCLIForTest(addr, "trace", "replay", tracePath)
	if code != 0 || errOut != "" || !strings.Contains(replayedRaw, `"events"`) {
		t.Fatalf("trace replay <file> failed: code=%d out=%q err=%q replayed=%q", code, out, errOut, replayedRaw)
	}

	// Format dev warnings response.
	warnFormatted := formatCtlResponse(ctl.CmdWarnings, json.RawMessage(`{"warnings":[{"code":"duplicate_key","severity":"warning","message":"dup key","hint":"use distinct keys","callsite":"app.go:10","count":2,"last_seen_ns":1}],"total":2}`), term.NewStyler(io.Discard, true), ctlFormatOpts{Limit: 10})
	if !strings.Contains(warnFormatted, "Dev Warnings") || !strings.Contains(warnFormatted, "duplicate_key") || !strings.Contains(warnFormatted, "(x2)") {
		t.Fatalf("unexpected formatWarningsHuman output:\n%s", warnFormatted)
	}
}

func TestCtlV2SessionsDiagAndDidYouMean(t *testing.T) {
	regFile := filepath.Join(t.TempDir(), "sessions.json")
	t.Setenv("ETCH_DEV_SESSIONS_FILE", regFile)

	h := newDevToolsTestHarness(t)
	addr := h.host.Addr()

	// Cross-CWD session registration -> sessions command + auto-discovery without --addr.
	if err := ctl.RegisterSession(ctl.SessionRecord{
		PID:  os.Getpid(),
		Addr: addr,
		CWD:  t.TempDir(),
		App:  "./examples/showcase",
		Mode: "live",
	}); err != nil {
		t.Fatalf("RegisterSession: %v", err)
	}

	var out, errBuf bytes.Buffer
	if code := runWithIO([]string{"sessions"}, strings.NewReader(""), &out, &errBuf); code != 0 || !strings.Contains(out.String(), "./examples/showcase") {
		t.Fatalf("sessions command failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Empty --addr discovers single global session even from different CWD!
	out.Reset()
	errBuf.Reset()
	if code := runWithIO([]string{"--json", ctl.CmdDiag}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("diag --json failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	var diagResp struct {
		OK   bool          `json:"ok"`
		Data ctlDiagBundle `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &diagResp); err != nil || !diagResp.OK || len(diagResp.Data.Audit) == 0 || len(diagResp.Data.Status) == 0 || len(diagResp.Data.JankBundle) == 0 {
		t.Fatalf("unexpected diag JSON: err=%v out=%s", err, out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := runWithIO([]string{ctl.CmdDiag}, strings.NewReader(""), &out, &errBuf); code != 0 || !strings.Contains(out.String(), "Layout Audit") || !strings.Contains(out.String(), "Jank Bundle") {
		t.Fatalf("diag human failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Typo suggestion across client/server.
	code, _, typoErr := runCLIForTest(addr, "framse")
	if code != 1 || !strings.Contains(typoErr, `did you mean "frames"`) {
		t.Fatalf("expected did you mean suggestion for typo, got code=%d err=%q", code, typoErr)
	}

	// Interactive input shorthand formatting & CLI wire construction.
	actOut := formatCtlResponse(ctl.CmdInput, json.RawMessage(`{"action":"click","x":50,"y":30,"node_id":12,"test_id":"save-btn","events":3,"outcome":"Handled"}`), term.NewStyler(io.Discard, true), ctlFormatOpts{})
	if !strings.Contains(actOut, "Input click") || !strings.Contains(actOut, "save-btn") || !strings.Contains(actOut, "Handled") {
		t.Fatalf("unexpected formatInputActionHuman output: %s", actOut)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"click", "--test-id", "save-btn"}, `input click --test-id save-btn`},
		{[]string{"click", "--text", "Save Changes"}, `input click --text "Save Changes"`},
		{[]string{"type", "hello", "world"}, `input type "hello world"`},
		{[]string{"key", "cmd+s"}, `input key cmd+s`},
		{[]string{"scroll", "0", "-120", "--at", "100,80"}, `input scroll 0 -120 --at 100,80`},
	} {
		rebuilt := append([]string{ctl.CmdInput}, tc.args...)
		got, err := buildCtlCommand(ctl.CmdInput, rebuilt, defaultCtlCLIOpts())
		if err != nil || got != tc.want {
			t.Fatalf("buildCtlCommand(%v) = %q, %v; want %q", tc.args, got, err, tc.want)
		}
	}

	xrayOut := formatCtlResponse(ctl.CmdXray, json.RawMessage(`{"capture_id":7,"viewport":[800,600],"scale":2,"prim_count":20,"batch_count":4,"layer_count":2,"early_z_prims":0,"early_z_skip_reason":"below-coverage-threshold","tile_cache_hits":1,"tile_cache_misses":2,"indirect_skip_reason":"too_few_batches"}`), term.NewStyler(io.Discard, true), ctlFormatOpts{})
	for _, want := range []string{"early_z=off(below-coverage-threshold)", "tile_cache=1/2", "indirect=off(too_few_batches)"} {
		if !strings.Contains(xrayOut, want) {
			t.Fatalf("expected %q in xray output:\n%s", want, xrayOut)
		}
	}

	hostFrameOut := formatFramesHuman(json.RawMessage(`[{"Seq":1,"Frame":9,"Total":4000000,"Wake":1,"Draws":3,"Instances":10,"DamageRects":1,"host":{"frame_seq":9,"host_decode_ns":150000,"host_render_app_ns":900000,"host_present_ns":400000,"devtools_contended":true}}]`), term.NewStyler(io.Discard, true), 10)
	if !strings.Contains(hostFrameOut, "host=") || !strings.Contains(hostFrameOut, "+dt") || strings.Contains(hostFrameOut, "host=q:") {
		t.Fatalf("expected compact host timing split in frames output without q: when queue wait <500us:\n%s", hostFrameOut)
	}

	queuedFrameOut := formatFramesHuman(json.RawMessage(`[{"Seq":2,"Frame":10,"Total":4000000,"Wake":1,"Draws":3,"Instances":10,"DamageRects":1,"host":{"frame_seq":10,"host_queue_wait_ns":8200000,"host_decode_ns":150000,"host_render_app_ns":900000,"host_present_ns":400000}}]`), term.NewStyler(io.Discard, true), 10)
	if !strings.Contains(queuedFrameOut, "host=q:") {
		t.Fatalf("expected host=q: queue wait tag when host_queue_wait_ns >= 500us:\n%s", queuedFrameOut)
	}

	jankBundleOut := formatCtlResponse(ctl.CmdJank, json.RawMessage(`{"threshold_ms":8.33,"frames":[{"seq":10,"frame":10,"total_ns":8900000,"build_ns":400000,"layout_ns":100000,"commit_ns":150000,"compile_ns":10000,"render_ns":8200000,"prim_count":100,"batch_count":10,"host":{"frame_seq":10,"host_queue_wait_ns":8200000,"host_decode_ns":4000,"host_render_app_ns":115000,"host_present_ns":13000}}]}`), term.NewStyler(io.Discard, true), ctlFormatOpts{})
	if !strings.Contains(jankBundleOut, "host=q:") {
		t.Fatalf("expected host=q: queue wait tag in jank bundle output:\n%s", jankBundleOut)
	}
}
