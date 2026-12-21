package ctl

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ekesti.dev/etch/internal/rt/probe"
)

func TestControlServerLoopbackLifecycleAndStream(t *testing.T) {
	t.Setenv("ETCH_PROBE_ADDR", "")
	if srv, err := ListenEnv(probe.NewRecorder(false), Hooks{}); srv != nil || err != nil {
		t.Fatalf("ListenEnv with empty env = (%v, %v), want (nil, nil)", srv, err)
	}
	if _, err := Listen("0.0.0.0:9999", probe.NewRecorder(false), Hooks{}); err == nil {
		t.Fatal("expected non-loopback 0.0.0.0 bind to be rejected")
	}

	rec := probe.NewRecorder(false)
	tag := probe.RegisterSpanTag("ctl.test.span")
	srv, err := Listen("127.0.0.1:0", rec, Hooks{
		Info: func() RuntimeInfo {
			return RuntimeInfo{Backend: "metal", Surfaces: 2}
		},
		SnapshotMemory: func(includeGC bool) probe.MemSample {
			var s probe.MemSample
			if includeGC {
				probe.FillGoMemStats(&s)
			}
			return s
		},
	})
	if err != nil {
		t.Fatalf("Listen loopback failed: %v", err)
	}
	defer srv.Close()

	cl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial loopback failed: %v", err)
	}
	defer cl.Close()

	// Toggle mask & overlay live via probe.
	resp, err := cl.Command("probe mask set all")
	if err != nil || !resp.OK || rec.Mask() != probe.MaskAll {
		t.Fatalf("probe mask set all failed: err=%v resp=%+v mask=%v", err, resp, rec.Mask())
	}
	resp, err = cl.Command("probe overlay set damage")
	if err != nil || !resp.OK || rec.Overlay() != probe.OverlayDamage {
		t.Fatalf("probe overlay set damage failed: err=%v resp=%+v", err, resp)
	}

	// Verify status includes runtime hook info.
	resp, err = cl.Command("status")
	if err != nil || !resp.OK {
		t.Fatalf("status failed: err=%v resp=%+v", err, resp)
	}
	var st statusView
	if err := json.Unmarshal(resp.Data, &st); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if st.MaskNames != "all" || st.Overlay != "damage" || st.Runtime == nil || st.Runtime.Backend != "metal" || st.Runtime.Surfaces != 2 {
		t.Fatalf("unexpected statusView: %+v", st)
	}

	// Trigger arm, record slow frame + postFrames, dump incident cleanly.
	if resp, err := cl.Command("probe trigger arm jank 2 5"); err != nil || !resp.OK {
		t.Fatalf("probe trigger arm failed: %v %+v", err, resp)
	}
	rec.RecordInput(probe.InputRecord{Kind: 1, HitNodeID: 42, Flags: probe.InputFlagHasHit})
	rec.RecordSpan(tag, 1, 2*time.Millisecond)
	rec.Record(probe.FrameRecord{Timestamp: 100 * time.Millisecond, Total: 12 * time.Millisecond, Draws: 3})
	rec.Record(probe.FrameRecord{Timestamp: 116 * time.Millisecond, Total: 300 * time.Microsecond})
	rec.Record(probe.FrameRecord{Timestamp: 1100 * time.Millisecond, Total: 300 * time.Microsecond})

	resp, err = cl.Command("probe trigger dump")
	if err != nil || !resp.OK {
		t.Fatalf("probe trigger dump failed: %v %+v", err, resp)
	}
	var inc probe.IncidentSnapshot
	if err := json.Unmarshal(resp.Data, &inc, ctlJSONOptions); err != nil {
		t.Fatalf("unmarshal incident: %v", err)
	}
	if len(inc.Frames) != 3 || len(inc.Inputs) != 1 || len(inc.Spans) != 1 {
		t.Fatalf("unexpected frozen incident: %+v", inc)
	}
	if _, err := cl.Command("probe trigger clear"); err != nil {
		t.Fatalf("probe trigger clear failed: %v", err)
	}

	// Capture start/stop/dump/release + buckets + spans + memory --gc.
	if _, err := cl.Command("probe capture start 64 nowrap"); err != nil {
		t.Fatalf("probe capture start: %v", err)
	}
	rec.Record(probe.FrameRecord{Timestamp: 2200 * time.Millisecond, Total: 250 * time.Microsecond})
	resp, err = cl.Command("probe capture dump --limit 1")
	if err != nil || !resp.OK {
		t.Fatalf("probe capture dump: %v %+v", err, resp)
	}
	var capFrames []probe.FrameRecord
	if err := json.Unmarshal(resp.Data, &capFrames, ctlJSONOptions); err != nil || len(capFrames) != 1 {
		t.Fatalf("expected 1 captured frame: err=%v len=%d", err, len(capFrames))
	}
	if _, err := cl.Command("probe capture release"); err != nil {
		t.Fatalf("probe capture release: %v", err)
	}

	resp, err = cl.Command("frames --limit 2")
	if err != nil || !resp.OK {
		t.Fatalf("frames --limit 2 failed: %v %+v", err, resp)
	}
	var limFrames []probe.FrameRecord
	if err := json.Unmarshal(resp.Data, &limFrames, ctlJSONOptions); err != nil || len(limFrames) != 2 {
		t.Fatalf("expected 2 limited frames: err=%v len=%d", err, len(limFrames))
	}

	resp, err = cl.Command("buckets -1")
	if err != nil || !resp.OK {
		t.Fatalf("buckets failed: %v", err)
	}
	var buckets []probe.SecondBucket
	if err := json.Unmarshal(resp.Data, &buckets, ctlJSONOptions); err != nil || len(buckets) < 3 {
		t.Fatalf("expected >=3 second buckets: err=%v len=%d", err, len(buckets))
	}

	resp, err = cl.Command("memory")
	if err != nil || !resp.OK {
		t.Fatalf("memory failed: %v", err)
	}
	var mbNoFlag memoryBundle
	if err := json.Unmarshal(resp.Data, &mbNoFlag, ctlJSONOptions); err != nil || !mbNoFlag.Snapshot.HasGoMemStats || mbNoFlag.Snapshot.HeapAlloc == 0 || mbNoFlag.Snapshot.HeapSys == 0 {
		t.Fatalf("expected live Go MemStats on default memory query: err=%v mb=%+v", err, mbNoFlag)
	}

	resp, err = cl.Command("memory gc")
	if err != nil || !resp.OK {
		t.Fatalf("memory gc failed: %v", err)
	}
	var mb memoryBundle
	if err := json.Unmarshal(resp.Data, &mb, ctlJSONOptions); err != nil || !mb.Snapshot.HasGoMemStats || mb.Snapshot.HeapAlloc == 0 || mb.Snapshot.HeapSys == 0 {
		t.Fatalf("unexpected memory gc payload: err=%v mb=%+v", err, mb)
	}

	// Test NDJSON stream in a separate connection while recording frames under -race.
	streamCl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial stream: %v", err)
	}
	defer streamCl.Close()
	if err := streamCl.StartStream(50, 0); err != nil {
		t.Fatalf("StartStream: %v", err)
	}
	if r0, err := streamCl.ReadNext(); err != nil || !r0.OK {
		t.Fatalf("initial stream tick failed: %v %+v", err, r0)
	}
	rec.Record(probe.FrameRecord{Timestamp: 2300 * time.Millisecond, Total: 190 * time.Microsecond})
	r1, err := streamCl.ReadNext()
	if err != nil || !r1.OK {
		t.Fatalf("delta stream tick failed: %v %+v", err, r1)
	}
	var tick streamTick
	if err := json.Unmarshal(r1.Data, &tick, ctlJSONOptions); err != nil || len(tick.Frames) != 1 {
		t.Fatalf("expected 1 delta frame in stream tick: err=%v tick=%+v", err, tick)
	}

	if _, err := cl.Command("probe release"); err != nil {
		t.Fatalf("probe release failed: %v", err)
	}
	if rec.HasStorage() {
		t.Fatal("probe release via ctl did not clear probeStore")
	}

	// Unknown command should suggest close match.
	badResp, err := cl.Command("framse")
	if err != nil || badResp.OK || !strings.Contains(badResp.Error, `did you mean "frames"`) {
		t.Fatalf("expected did-you-mean suggestion for 'framse', got err=%v resp=%+v", err, badResp)
	}
}

func runControlServerConcurrentRace(t *testing.T, rec *probe.Recorder, dialTarget string, dialErrLabel string, clients int) {
	t.Helper()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 80 {
			rec.Record(probe.FrameRecord{
				Timestamp: time.Duration(i*16) * time.Millisecond,
				Total:     200 * time.Microsecond,
			})
			time.Sleep(time.Millisecond)
		}
	}()

	for range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cl, err := Dial(dialTarget)
			if err != nil {
				t.Errorf("Dial %s failed: %v", dialErrLabel, err)
				return
			}
			defer cl.Close()
			for range 10 {
				if resp, err := cl.Command("summary"); err != nil || !resp.OK {
					t.Errorf("concurrent summary failed: err=%v resp=%+v", err, resp)
				}
			}
			_, _ = cl.Command("quit")
		}()
	}
	wg.Wait()
}

func TestControlServerUnixSocketAndConcurrentRace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix domain socket path test uses POSIX socket path")
	}
	// Use /tmp so socket path stays well within Darwin's 104-byte sun_path limit inside nix-shell TMPDIR.
	dir, err := os.MkdirTemp("/tmp", "etch-ctl-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "p.sock")
	rec := probe.NewRecorderMask(probe.MaskAll)
	srv, err := Listen("unix://"+sockPath, rec, Hooks{})
	if err != nil {
		t.Fatalf("Listen unix failed: %v", err)
	}
	defer srv.Close()

	runControlServerConcurrentRace(t, rec, sockPath, "unix", 1)
}

func TestControlServerTCPConcurrentRace(t *testing.T) {
	rec := probe.NewRecorderMask(probe.MaskAll)
	srv, err := Listen("127.0.0.1:0", rec, Hooks{})
	if err != nil {
		t.Fatalf("Listen tcp failed: %v", err)
	}
	defer srv.Close()

	runControlServerConcurrentRace(t, rec, srv.Addr(), "tcp", 4)
}

func TestControlRegistryPingCommandsAndEnvSingleton(t *testing.T) {
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_PROBE_ADDR", "")
	if srv, err := StartEnv(probe.NewRecorder(false)); srv != nil || err != nil {
		t.Fatalf("StartEnv with unset env = (%v, %v), want (nil, nil)", srv, err)
	}
	if Active() != nil {
		t.Fatal("expected Active() == nil when unstarted")
	}

	unregCmd := RegisterRawCommand("token", func(args []string, rawArgs string) (any, error) {
		return map[string]any{"argc": len(args), "raw": rawArgs}, nil
	})
	defer unregCmd()
	unregHook := RegisterHooks(Hooks{
		Info: func() RuntimeInfo { return RuntimeInfo{Backend: "software", Surfaces: 3} },
	})
	defer unregHook()

	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	rec := probe.NewRecorderMask(probe.MaskDefault)
	srv, err := StartEnv(rec)
	if err != nil || srv == nil {
		t.Fatalf("StartEnv failed: srv=%v err=%v", srv, err)
	}
	defer func() { _ = CloseActive() }()
	if srv2, err := StartEnv(rec); err != nil || srv2 != srv {
		t.Fatalf("StartEnv idempotency failed: %v %v", srv2, err)
	}
	if Active() != srv {
		t.Fatal("Active() did not return singleton server")
	}

	cl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer cl.Close()

	resp, err := cl.Command("ping")
	if err != nil || !resp.OK {
		t.Fatalf("ping failed: err=%v resp=%+v", err, resp)
	}
	resp, err = cl.Command("commands")
	if err != nil || !resp.OK {
		t.Fatalf("commands failed: err=%v resp=%+v", err, resp)
	}
	var cmds []string
	if err := json.Unmarshal(resp.Data, &cmds); err != nil {
		t.Fatalf("unmarshal commands: %v", err)
	}
	foundToken := false
	for _, c := range cmds {
		if c == "token" {
			foundToken = true
		}
	}
	if !foundToken {
		t.Fatalf("commands list missing registered 'token': %v", cmds)
	}

	resp, err = cl.Command(`token apply {"bg": "#112233"}`)
	if err != nil || !resp.OK {
		t.Fatalf("registered raw command failed: err=%v resp=%+v", err, resp)
	}
	var tokOut struct {
		Argc int    `json:"argc"`
		Raw  string `json:"raw"`
	}
	if err := json.Unmarshal(resp.Data, &tokOut); err != nil {
		t.Fatalf("unmarshal token: %v", err)
	}
	if tokOut.Argc != 3 || tokOut.Raw != `apply {"bg": "#112233"}` {
		t.Fatalf("unexpected raw command dispatch: %+v", tokOut)
	}

	resp, err = cl.Command("probe overlay set layout")
	if err != nil || !resp.OK || rec.Overlay() != probe.OverlayLayout {
		t.Fatalf("probe overlay set layout failed: err=%v resp=%+v overlay=%v", err, resp, rec.Overlay())
	}
	resp, err = cl.Command("probe overlay set hits")
	if err != nil || !resp.OK || rec.Overlay() != probe.OverlayHits {
		t.Fatalf("probe overlay set hits failed: err=%v resp=%+v overlay=%v", err, resp, rec.Overlay())
	}
}

func TestControlServerLargePayload8MiBAndCommandDeadline(t *testing.T) {
	unsub := RegisterRawCommand("echo-large", func(_ []string, rawArgs string) (any, error) {
		return map[string]int{"len": len(rawArgs)}, nil
	})
	defer unsub()

	rec := probe.NewRecorder(false)
	srv, err := Listen("127.0.0.1:0", rec, Hooks{})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srv.Close()

	cl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	// Payloads > 64 KiB (200 KiB) must succeed on both Client and Server scanners.
	big := strings.Repeat("x", 200*1024)
	resp, err := cl.Command("echo-large " + big)
	if err != nil || !resp.OK {
		t.Fatalf("large payload command failed: err=%v resp=%+v", err, resp)
	}
	var out struct {
		Len int `json:"len"`
	}
	if err := json.Unmarshal(resp.Data, &out); err != nil || out.Len != len(big) {
		t.Fatalf("echo-large len=%d (err=%v), want %d", out.Len, err, len(big))
	}

	// Unresponsive peer must fail within CommandTimeout instead of blocking forever.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		if c, aerr := ln.Accept(); aerr == nil {
			accepted <- c
		}
	}()
	slowCl, err := Dial(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer slowCl.Close()
	defer func() {
		select {
		case c := <-accepted:
			_ = c.Close()
		default:
		}
	}()
	slowCl.SetCommandTimeout(60 * time.Millisecond)
	start := time.Now()
	if _, err := slowCl.Command("ping"); err == nil {
		t.Fatal("expected stalled peer Command to time out")
	} else if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("Command timeout took too long: %s", time.Since(start))
	}
}

func TestControlServerScopesEnrichment(t *testing.T) {
	unsub := RegisterScopeMetaLookup(func(scopeID uint32) (ScopeMeta, bool) {
		if scopeID == 12 {
			return ScopeMeta{ScopeID: 12, Label: "inspector-panel", Callsite: "dev/panel.go:18", Trigger: "State.Set"}, true
		}
		return ScopeMeta{}, false
	})
	defer unsub()

	rec := probe.NewRecorderMask(probe.MaskAttribution)
	rec.RecordScope(7, 12, probe.ReasonStateMutation)

	srv, err := Listen("127.0.0.1:0", rec, Hooks{})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srv.Close()

	cl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var out []ScopeAttributionOut
	if err := cl.DoJSON("scopes", &out); err != nil {
		t.Fatalf("scopes: %v", err)
	}
	if len(out) != 1 || out[0].ScopeID != 12 || out[0].Label != "inspector-panel" || out[0].Trigger != "State.Set" || out[0].Callsite != "dev/panel.go:18" {
		t.Fatalf("unexpected enriched scopes payload: %+v", out)
	}
}

func TestResponseDataOmitzeroSemantics(t *testing.T) {
	// Nil Data is omitted cleanly.
	b, err := json.Marshal(Response{OK: true})
	if err != nil {
		t.Fatalf("marshal nil data: %v", err)
	}
	if string(b) != `{"ok":true}` {
		t.Fatalf("nil data marshaled as %s, want {\"ok\":true}", b)
	}

	// Empty array/object/null JSON values must be preserved (not dropped by omitempty).
	for _, tc := range []struct {
		raw  jsontext.Value
		want string
	}{
		{jsontext.Value(`[]`), `{"ok":true,"data":[]}`},
		{jsontext.Value(`{}`), `{"ok":true,"data":{}}`},
		{jsontext.Value(`null`), `{"ok":true,"data":null}`},
	} {
		got, err := json.Marshal(Response{OK: true, Data: tc.raw})
		if err != nil {
			t.Fatalf("marshal %s: %v", tc.raw, err)
		}
		if string(got) != tc.want {
			t.Fatalf("marshal %s = %s, want %s", tc.raw, got, tc.want)
		}
	}
}

func TestControlServerOverlayWireConsistency(t *testing.T) {
	rec := probe.NewRecorderMask(probe.MaskDefault)
	srv, err := Listen("127.0.0.1:0", rec, Hooks{})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srv.Close()

	cl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	for _, tc := range []struct {
		cmd      string
		wantWire string
		wantMode probe.OverlayMode
	}{
		{"probe overlay", "off", probe.OverlayOff},
		{"probe overlay damage", "damage", probe.OverlayDamage},
		{"probe overlay layout", "layout", probe.OverlayLayout},
		{"probe overlay hits", "hits", probe.OverlayHits},
		{"probe overlay rebuilds", "rebuilds", probe.OverlayRebuildHotspots},
		{"probe overlay all", "all", probe.OverlayAll},
		{"probe overlay none", "off", probe.OverlayOff},
		{"probe overlay set off", "off", probe.OverlayOff},
	} {
		var out struct {
			Overlay string `json:"overlay"`
		}
		if err := cl.DoJSON(tc.cmd, &out); err != nil {
			t.Fatalf("%q failed: %v", tc.cmd, err)
		}
		if out.Overlay != tc.wantWire || rec.Overlay() != tc.wantMode {
			t.Fatalf("%q -> wire=%q mode=%v, want wire=%q mode=%v", tc.cmd, out.Overlay, rec.Overlay(), tc.wantWire, tc.wantMode)
		}
	}
}

func TestControlServerStatusAndPerfSurfaceWarnings(t *testing.T) {
	rec := probe.NewRecorderMask(probe.MaskAll)
	rec.Record(probe.FrameRecord{Timestamp: 16 * time.Millisecond, Total: 2 * time.Millisecond})

	unreg := RegisterWarningsLookup(func() (DevWarningsResult, bool) {
		return DevWarningsResult{
			Total: 2,
			Warnings: []DevDiagnostic{
				{
					Code:     "l2_anim_heavy_scope",
					Severity: "warning",
					Message:  "observed channel rebuilt root scope#1 (42 nodes) during animation",
					Hint:     "Use ui.Spring/Transition + Node.Bind() or Node.Animate for visuals",
					ScopeID:  1,
					Callsite: "app/view.go:88",
					Count:    1,
				},
				{
					Code:     "frequent_root_rebuild",
					Severity: "warning",
					Message:  "root scope rebuilt 10 times in 160ms",
					ScopeID:  1,
					Count:    1,
				},
			},
		}, true
	})
	defer unreg()

	srv, err := Listen("127.0.0.1:0", rec, Hooks{})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srv.Close()

	cl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var st statusView
	if err := cl.DoJSON("status", &st); err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.WarningsCount != 2 {
		t.Fatalf("status warnings_count = %d, want 2", st.WarningsCount)
	}
	if len(st.WarningCodes) != 2 || st.WarningCodes[0] != "l2_anim_heavy_scope" || st.WarningCodes[1] != "frequent_root_rebuild" {
		t.Fatalf("status warning_codes = %v, want [l2_anim_heavy_scope frequent_root_rebuild]", st.WarningCodes)
	}
	if !strings.Contains(st.TopWarning, "l2_anim_heavy_scope") || !strings.Contains(st.TopWarning, "app/view.go:88") {
		t.Fatalf("status top_warning = %q, expected code and callsite", st.TopWarning)
	}

	var perf PerfSummaryResult
	if err := cl.DoJSON(CmdPerf, &perf); err != nil {
		t.Fatalf("perf: %v", err)
	}
	if perf.TotalFrames != 1 || perf.WarningsCount != 2 {
		t.Fatalf("perf = %+v, want TotalFrames=1 WarningsCount=2", perf)
	}
	if len(perf.WarningCodes) != 2 || perf.WarningCodes[0] != "l2_anim_heavy_scope" {
		t.Fatalf("perf warning_codes = %v, want [l2_anim_heavy_scope frequent_root_rebuild]", perf.WarningCodes)
	}
	if !strings.Contains(perf.TopWarning, "app/view.go:88") {
		t.Fatalf("perf top_warning = %q, expected callsite", perf.TopWarning)
	}

	var sum PerfSummaryResult
	if err := cl.DoJSON("summary", &sum); err != nil {
		t.Fatalf("summary: %v", err)
	}
	if sum.WarningsCount != 2 || len(sum.WarningCodes) != 2 {
		t.Fatalf("summary warnings = (%d, %v), want (2, 2 codes)", sum.WarningsCount, sum.WarningCodes)
	}
}
