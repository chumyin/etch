package ctlcmd

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/cmd/etch/internal/term"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestParseCtlArgsPostSubcommand(t *testing.T) {
	t.Parallel()
	opts, rest, err := parseCtlArgs([]string{"tree", "-i", "--depth", "4", "--max-children=8", "--filter", "btn", "--limit", "10", "--no-color"})
	if err != nil {
		t.Fatalf("parseCtlArgs unexpected error: %v", err)
	}
	if !opts.interactive || opts.maxDepth != 4 || opts.maxChildren != 8 || opts.filter != "btn" || opts.limit != 10 || !opts.noColor {
		t.Fatalf("unexpected opts parsed: %+v", opts)
	}
	if len(rest) != 1 || rest[0] != "tree" {
		t.Fatalf("unexpected positional args: %v", rest)
	}

	rawOpts, rawRest, err := parseCtlArgs([]string{"raw", "env", "set", "--foo"})
	if err != nil {
		t.Fatalf("parseCtlArgs raw unexpected error: %v", err)
	}
	if rawOpts.jsonOut {
		t.Fatalf("expected default jsonOut=false")
	}
	if strings.Join(rawRest, " ") != "raw env set --foo" {
		t.Fatalf("expected raw args untouched, got %v", rawRest)
	}
}

func TestCtlHumanFormatters(t *testing.T) {
	t.Parallel()
	colorSt := term.Styler{Enabled: true}
	plainSt := term.Styler{Enabled: false}

	statusRaw := json.RawMessage(`{
		"mask": 3,
		"mask_names": "frames+scopes",
		"overlay": "damage",
		"has_storage": true,
		"epoch": 4,
		"frames": 120,
		"wakeups": 125,
		"root_rebuilds": 2,
		"jank_count": 1,
		"trigger": {"state":"armed","mask":1,"post_frames":4,"budget_ns":16666666,"one_shot":true,"has_incident":false},
		"capture": {"active":true,"count":32,"capacity":512,"wrap":true},
		"runtime": {"backend":"metal","surfaces":1}
	}`)
	colOut := formatStatusHuman(statusRaw, colorSt)
	if !strings.Contains(colOut, "\x1b[") || !strings.Contains(colOut, "metal") || !strings.Contains(colOut, "damage") {
		t.Fatalf("unexpected color status output: %q", colOut)
	}
	plainOut := formatStatusHuman(statusRaw, plainSt)
	if strings.Contains(plainOut, "\x1b[") || !strings.Contains(plainOut, "frames+scopes") {
		t.Fatalf("unexpected plain status output: %q", plainOut)
	}

	summaryRaw := json.RawMessage(`{
		"Epoch": 2,
		"TotalFrames": 60,
		"Wakeups": 62,
		"RootRebuilds": 1,
		"JankCount": 0,
		"Buffered": 60,
		"TotalP50": 1200000,
		"TotalP95": 3500000,
		"TotalMax": 6100000,
		"PhaseP95": [100000,0,500000,400000,200000,800000,900000,300000,0],
		"PhaseMax": [200000,0,900000,700000,300000,1400000,1800000,500000,0],
		"AvgUploadBytes": 4096,
		"FullDamageCnt": 1,
		"ClipTierMax": [4,2,0,0],
		"WakeHist": [0,15,30,10,0,1,4]
	}`)
	sumOut := FormatSummaryHuman(summaryRaw, plainSt)
	if !strings.Contains(sumOut, "1.20ms") || !strings.Contains(sumOut, "gpu-encode") || !strings.Contains(sumOut, "4.0 KiB") {
		t.Fatalf("unexpected summary output: %s", sumOut)
	}

	memRaw := json.RawMessage(`{
		"snapshot": {
			"Frame": 44,
			"AtlasMaskBytes": 2097152,
			"AtlasShapeBytes": 1048576,
			"AtlasColorBytes": 524288,
			"ImageCacheBytes": 16384,
			"PurgeableBytes": 8192,
			"HeapAlloc": 8388608,
			"HeapSys": 16777216,
			"TotalAlloc": 16777216,
			"NumGC": 3,
			"LastPauseNS": 450000,
			"GCCPUFraction": 0.012,
			"ResidencyTier": 1,
			"HasGoMemStats": true,
			"LiveChunks": 12,
			"LivePrims": 240,
			"LiveLayers": 8,
			"LiveParams": 16,
			"LiveBindings": 9,
			"ActiveMotions": 2,
			"HitRegions": 14,
			"ArenaNodeCap": 64,
			"ArenaNodeLive": 18,
			"ArenaTextCap": 16,
			"ArenaBytes": 32768
		}
	}`)
	memOut := FormatMemoryHuman(memRaw, plainSt)
	for _, want := range []string{"2.0 MiB", "8.0 MiB", "chunks=12", "heap_sys=16.0 MiB", "last_pause=", "gc_cpu=1.20%", "ui arena:", "nodes=18/64", "texts_cap=16"} {
		if !strings.Contains(memOut, want) {
			t.Fatalf("expected %q in memory output:\n%s", want, memOut)
		}
	}

	framesRaw := json.RawMessage(`[
		{"Seq":1,"Frame":1,"Total":1000000,"Wake":1,"wake_source":"timer:blink","Flags":0,"Draws":3,"Instances":10,"DamageRects":1,"layout_nodes_visited":14,"commit_nodes_visited":9,"text_shapes_cold":2,"glyphs_rasterized":5},
		{"Seq":2,"Frame":2,"Total":18000000,"Wake":3,"Flags":4,"Draws":9,"Instances":42,"FullDamage":true,"gc_cycles":1,"gc_pause_ns":650000},
		{"Seq":3,"Frame":3,"Total":1500000,"Wake":2,"Flags":2,"Draws":4,"Instances":12,"DamageRects":2}
	]`)
	framesOut := formatFramesHuman(framesRaw, plainSt, 0)
	if !strings.Contains(framesOut, "src:timer:blink") || !strings.Contains(framesOut, "gc=1/") || !strings.Contains(framesOut, "lay=14/com=9") || !strings.Contains(framesOut, "txt=2/gly=5") {
		t.Fatalf("expected wake_source, gc, and sub-counters in frames output, got: %s", framesOut)
	}
	framesOut = formatFramesHuman(framesRaw, plainSt, 2)
	if !strings.Contains(framesOut, "showing latest 2 of 3") || !strings.Contains(framesOut, "JANK") || !strings.Contains(framesOut, "FULL") {
		t.Fatalf("unexpected frames output: %s", framesOut)
	}

	scopesRaw := json.RawMessage(`[{"Seq":1,"Frame":5,"ScopeID":7,"Reason":2,"label":"header-bar","via":"State.Set","trigger":"State.Set","callsite":"ui/header.go:42"},{"Seq":2,"Frame":6,"ScopeID":8,"Reason":4}]`)
	scopesOut := formatScopesHuman(scopesRaw, plainSt, 0)
	if !strings.Contains(scopesOut, "header-bar") || !strings.Contains(scopesOut, "via=State.Set") || !strings.Contains(scopesOut, "ui/header.go:42") {
		t.Fatalf("expected scope metadata in formatScopesHuman output, got: %s", scopesOut)
	}
	scopesOut = formatScopesHuman(scopesRaw, plainSt, 1)
	if !strings.Contains(scopesOut, "root_fallback") || !strings.Contains(scopesOut, "showing latest 1 of 2") {
		t.Fatalf("unexpected scopes output: %s", scopesOut)
	}

	winsRaw := json.RawMessage(`[{"id":1,"title":"Etch Demo","state_key":"main","x":10,"y":20,"width":1200,"height":800,"focused":true}]`)
	winsOut := formatWindowsHuman(winsRaw, plainSt)
	if !strings.Contains(winsOut, "Etch Demo") || !strings.Contains(winsOut, "1200x800") || !strings.Contains(winsOut, "focused") {
		t.Fatalf("unexpected windows output: %s", winsOut)
	}

	i18nRaw := json.RawMessage(`{"locale":"en-XA","dev_override":"en-XA","pseudo":true,"supported_languages":["en","ja","zh-Hans"],"catalogs":[{"name":"locales","source":"en","messages":10,"languages":["en","ja","zh-Hans"]}]}`)
	i18nOut := formatI18nHuman(i18nRaw, plainSt)
	for _, want := range []string{"en-XA", "[pseudo]", "en, ja, zh-Hans", "messages=10"} {
		if !strings.Contains(i18nOut, want) {
			t.Fatalf("expected %q in i18n output:\n%s", want, i18nOut)
		}
	}

	genericOut := formatGenericJSONHuman(json.RawMessage(`{"dark":true,"scale":2}`), plainSt, 10)
	if !strings.Contains(genericOut, "dark: true") || !strings.Contains(genericOut, "scale: 2") {
		t.Fatalf("unexpected generic output: %s", genericOut)
	}
}

func TestStaticTreeTrimmingAndFilter(t *testing.T) {
	t.Parallel()
	nodes := []ctlTreeNode{
		{ID: 1, Kind: "Root", Bounds: ctlRect{0, 0, 800, 600}, Visible: true},
		{ID: 2, Parent: 1, Kind: "Column", Bounds: ctlRect{0, 0, 800, 600}, Visible: true},
		{ID: 3, Parent: 2, Kind: "Row", Bounds: ctlRect{0, 0, 400, 40}, Visible: true},
		{ID: 4, Parent: 3, Kind: "Button", TestID: "save-btn", Text: strings.Repeat("VeryLongButtonLabel", 5), Visible: true},
		{ID: 5, Parent: 2, Kind: "Label", Text: "First", Visible: true},
		{ID: 6, Parent: 2, Kind: "Label", Text: "Second", Visible: true},
		{ID: 7, Parent: 2, Kind: "Label", Text: "Third", Visible: true},
	}
	st := term.Styler{Enabled: false}

	// Depth=1 + MaxChildren=2 should trim depth>=2 and omit siblings beyond 2.
	trimmed := formatTreeHuman(nodes, st, ctlFormatOpts{MaxDepth: 2, MaxChildren: 2, Width: 80})
	if !strings.Contains(trimmed, "… +2 more children") {
		t.Fatalf("expected max-children truncation note, got:\n%s", trimmed)
	}
	if !strings.Contains(trimmed, "… +1 descendants") {
		t.Fatalf("expected max-depth truncation note, got:\n%s", trimmed)
	}

	// Text truncation on node 4.
	full := formatTreeHuman(nodes, st, ctlFormatOpts{MaxDepth: 0, MaxChildren: 0, Width: 80})
	if !strings.Contains(full, "…") {
		t.Fatalf("expected long text to be truncated with ellipsis, got:\n%s", full)
	}

	// Filter should keep ancestor chain 1 -> 2 -> 3 -> 4 and exclude unrelated 5..7.
	filtered := formatTreeHuman(nodes, st, ctlFormatOpts{Filter: "save-btn"})
	if !strings.Contains(filtered, "Button #4") || !strings.Contains(filtered, "Column #2") || strings.Contains(filtered, "Label #5") {
		t.Fatalf("unexpected filter output:\n%s", filtered)
	}
}

func TestInteractiveTreeBrowserNavigation(t *testing.T) {
	t.Parallel()
	nodes := []ctlTreeNode{
		{ID: 1, Kind: "Root", Bounds: ctlRect{0, 0, 800, 600}, Visible: true},
		{ID: 2, Parent: 1, Kind: "Panel", Visible: true},
		{ID: 3, Parent: 2, Kind: "Button", TestID: "submit", Text: "Submit Order", Visible: true},
		{ID: 4, Parent: 1, Kind: "Footer", Text: "Ready", Visible: true},
	}

	var highlighted []uint64
	refreshed := false
	pr, pw := io.Pipe()
	var out bytes.Buffer

	tb := newTreeBrowser(
		pr,
		&out,
		term.Styler{Enabled: false},
		100,
		24,
		nodes,
		func(id uint64) { highlighted = append(highlighted, id) },
		func() ([]ctlTreeNode, error) {
			refreshed = true
			return append(nodes, ctlTreeNode{ID: 5, Parent: 1, Kind: "Status", Text: "Reloaded", Visible: true}), nil
		},
	)

	done := make(chan struct{})
	go func() {
		defer close(done)
		tb.run()
	}()

	// Navigate down to Button #3, toggle collapse/expand on Panel, filter "/submit",
	// toggle live highlight 'H', trigger refresh 'r', clear Esc, then quit 'q'.
	seq := [][]byte{
		{0x1b, '[', 'B'}, // Down -> #2 Panel
		{0x1b, '[', 'B'}, // Down -> #3 Button
		{0x1b, '[', 'D'}, // Left -> jump to parent #2 Panel
		{'\r'},           // Enter -> collapse Panel
		{'\r'},           // Enter -> expand Panel
		{'/'},            // filter mode
		{'s', 'u', 'b'},  // type "sub"
		{'\r'},           // lock filter
		{'H'},            // disable live highlight
		{'H'},            // re-enable live highlight
		{'r'},            // refresh tree
		{0x1b},           // Esc clears filter
		{'q'},            // quit
	}
	for _, k := range seq {
		if _, err := pw.Write(k); err != nil {
			t.Fatalf("write key: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = pw.Close()
	<-done

	rendered := out.String()
	if !strings.Contains(rendered, "ETCH TREE") || !strings.Contains(rendered, "Submit Order") {
		t.Fatalf("expected rendered TUI output with header and inspector details, got:\n%s", rendered)
	}
	if !refreshed {
		t.Fatalf("expected refresh callback to be invoked")
	}
	if len(highlighted) < 3 || highlighted[len(highlighted)-1] != 0 {
		t.Fatalf("expected highlight calls ending with 0 (off) on quit, got %v", highlighted)
	}
}

func TestCtlSummaryCadenceAndAliasNormalization(t *testing.T) {
	t.Parallel()
	cmd, err := buildCtlCommand("l1-state", []string{"l1-state"}, defaultCtlCLIOpts())
	if err != nil || cmd != "l1-state" {
		t.Fatalf("buildCtlCommand l1-state = (%q, %v)", cmd, err)
	}
	raw := []byte(`{"TotalFrames":120,"Wakeups":120,"RootRebuilds":1,"JankCount":0,"Buffered":120,"TotalP50":600000,"TotalP95":900000,"TotalMax":1200000,"ActiveIntervals":100,"DtP50":8333333,"DtP90":8400000,"DtP95":16666667,"DtMax":16700000,"MissedVSyncCnt":10,"EffectiveFPS":110.2}`)
	out := FormatSummaryHuman(raw, term.NewStyler(io.Discard, true))
	if !strings.Contains(out, "cadence:") || !strings.Contains(out, "fps=110.2") || !strings.Contains(out, "missed_vsync=10/100") {
		t.Fatalf("expected cadence summary line in formatted output, got:\n%s", out)
	}
}

func TestCtlL1AliasEndToEnd(t *testing.T) {
	t.Parallel()
	rec := probe.NewRecorderMask(probe.MaskFrame)
	srv, err := ctl.ListenWithOptions("127.0.0.1:0", rec, ctl.ServerOptions{
		Commands: map[string]ctl.RawCommandHandler{
			ctl.CmdL1: func(_ []string, _ string) (any, error) {
				return ctl.L1StateResult{
					TimestampNS: 42,
					Surface: ctl.L1SurfaceInfo{
						FrameSeq: 99,
						AccessOn: true,
					},
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("ListenWithOptions: %v", err)
	}
	defer func() { _ = srv.Close() }()

	var out, errBuf bytes.Buffer
	code := runWithIO([]string{"--addr", srv.Addr(), "--json", "l1"}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("runWithIO l1 exited %d, stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"frame_seq":99`) || !strings.Contains(out.String(), `"access_on":true`) {
		t.Fatalf("unexpected l1 output: %s", out.String())
	}

	// Verify human-formatted `etch ctl l1` includes GPU IO & custom material summary cleanly.
	l1WithGPU := ctl.L1StateResult{
		Surface: ctl.L1SurfaceInfo{
			Viewport:         [2]int{800, 600},
			Scale:            2,
			AccessOn:         true,
			AXNodeCount:      17,
			AXLastSyncReason: "reset:tree",
			ResidencyTier:    "active",
			FrameSeq:         12,
			ActiveTimers:     []ctl.L1TimerInfo{{ID: 1, Name: "blink", RepeatMS: 500, NextFireMS: 210}},
		},
		Scene:   ctl.L1SceneInfo{Layers: 2, Primitives: 5, Batches: 2, ExportPasses: 1, CustomDraws: 1},
		GPUIO: ctl.L1GPUIOInfo{
			Caps: ctl.L1GPUCapsInfo{Backend: "metal", ExternalTexture: true, ExternalYCbCr: true, SubtreeExport: true, CustomShaders: true},
			ExternalTextures: []ctl.L1ExternalTextureInfo{
				{ID: 1, Gen: 1, Kind: "iosurface", Width: 640, Height: 480, Format: "rgba8", WatcherCount: 1},
			},
			Materials: []ctl.L1MaterialInfo{
				{ID: 2, Gen: 1, Name: "fx-bloom", BlendMode: "add", ReadsBackdrop: true, Backends: []string{"metal", "software"}},
			},
			ExportPasses: []ctl.L1ExportPassInfo{
				{ExportID: 9, LayerID: 3, Width: 200, Height: 100, ExportOnly: true},
			},
			LayerEffectPasses: 2,
		},
	}
	raw, _ := json.Marshal(l1WithGPU)
	human := formatCtlResponse(ctl.CmdL1, raw, term.NewStyler(io.Discard, true), ctlFormatOpts{Limit: 10})
	for _, want := range []string{"L1 Runtime State", "17:reset:tree", "timers:", "blink(rep=500ms,next=210ms)", "gpu_io:", "backend=metal", "layer_effects=2", "iosurface", "fx-bloom", "[backdrop]", "export #9"} {
		if !strings.Contains(human, want) {
			t.Fatalf("expected %q in human l1 output, got:\n%s", want, human)
		}
	}
}
