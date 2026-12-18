package ctl

import (
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/rt/probe"
)

func TestRuleEngineJankPostFramesDebounceCooldownAndMaxFires(t *testing.T) {
	probe.SetGlobalMask(probe.MaskOff)
	rec := probe.NewRecorder(false)

	var captures []string
	var shotN atomic.Int32
	srv, err := ListenWithOptions("127.0.0.1:0", rec, ServerOptions{
		DisableGlobals: true,
		Commands: map[string]RawCommandHandler{
			CmdScreenshot: func(args []string, rawArgs string) (any, error) {
				req, err := ParseScreenshotArgs(args, rawArgs)
				if err != nil {
					return nil, err
				}
				n := shotN.Add(1)
				captures = append(captures, req.Out)
				return ScreenshotResult{
					Path:   req.Out,
					Width:  100,
					Height: 80,
					Bytes:  int(100 + n),
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("ListenWithOptions: %v", err)
	}
	defer srv.Close()

	cl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// 1. One-shot rule capturing a conditional screenshot 2 frames AFTER a jank frame.
	dir := t.TempDir()
	spec := RuleSpec{
		ID:         "jank-shot",
		Name:       "Capture after jank",
		When:       "frame.jank",
		PostFrames: 2,
		MaxFires:   1,
		Actions: []ChainStep{
			{ID: "shot", Cmd: "screenshot out=" + filepath.Join(dir, "jank-{rule}-f{frame}-hit{hit}.png")},
			{If: "step.shot.bytes > 0", Cmd: "ping"},
		},
	}
	raw, _ := json.Marshal(spec)
	var st RuleStatus
	if err := cl.DoJSON("rule add "+string(raw), &st); err != nil {
		t.Fatalf("rule add: %v", err)
	}
	if !st.Enabled || st.Event != "frame" || !srv.HasActiveRules() || !rec.HasObservers() {
		t.Fatalf("unexpected initial rule status: %+v", st)
	}

	// Start rule wait in background before emitting frames.
	waitCh := make(chan RuleFireRecord, 1)
	waitErrCh := make(chan error, 1)
	go func() {
		wcl, derr := Dial(srv.Addr())
		if derr != nil {
			waitErrCh <- derr
			return
		}
		defer wcl.Close()
		var fr RuleFireRecord
		if werr := wcl.DoJSON("rule wait jank-shot 3000", &fr); werr != nil {
			waitErrCh <- werr
			return
		}
		waitCh <- fr
	}()
	time.Sleep(25 * time.Millisecond)

	// Cold-resume jank frame should NOT trigger when IncludeCold == false.
	rec.Record(probe.FrameRecord{Frame: 1, Total: 30 * time.Millisecond, Flags: probe.FrameFlagColdResume})
	// Normal frame should not trigger.
	rec.Record(probe.FrameRecord{Frame: 2, Total: 4 * time.Millisecond})
	// Real jank frame at Frame=3 -> arms post_frames=2 -> fires on Frame=5!
	rec.Record(probe.FrameRecord{Frame: 3, Total: 25 * time.Millisecond})
	rec.Record(probe.FrameRecord{Frame: 4, Total: 4 * time.Millisecond})
	rec.Record(probe.FrameRecord{Frame: 5, Total: 5 * time.Millisecond})
	// Extra jank frame should NOT fire because MaxFires == 1 auto-disabled the rule.
	rec.Record(probe.FrameRecord{Frame: 6, Total: 25 * time.Millisecond})

	select {
	case werr := <-waitErrCh:
		t.Fatalf("rule wait failed: %v", werr)
	case fr := <-waitCh:
		if fr.RuleID != "jank-shot" || fr.Frame != 5 || fr.Hit != 1 || !fr.Chain.OK {
			t.Fatalf("unexpected fire record: %+v", fr)
		}
		wantPath := filepath.Join(dir, "jank-jank-shot-f5-hit1.png")
		if len(captures) != 1 || captures[0] != wantPath {
			t.Fatalf("captures = %v, want [%s]", captures, wantPath)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for jank-shot rule fire")
	}

	// Because MaxFires==1 auto-disabled the only rule, observer and active flag must drop back to 0!
	if srv.HasActiveRules() || rec.HasObservers() {
		t.Fatalf("expected observer and HasActiveRules to clear after auto-disable (active=%v obs=%v)", srv.HasActiveRules(), rec.HasObservers())
	}

	// Verify DebounceFrames=2 + CooldownFrames=2
	debSpec := RuleSpec{
		ID:             "slow-deb",
		When:           "total_ms >= 10",
		DebounceFrames: 2,
		CooldownFrames: 2,
		Actions:        []ChainStep{{Cmd: "ping"}},
	}
	rawDeb, _ := json.Marshal(debSpec)
	if err := cl.DoJSON("rule add "+string(rawDeb), &st); err != nil {
		t.Fatalf("rule add slow-deb: %v", err)
	}
	// Single slow frame then fast -> streak resets
	rec.Record(probe.FrameRecord{Frame: 10, Total: 12 * time.Millisecond})
	rec.Record(probe.FrameRecord{Frame: 11, Total: 3 * time.Millisecond})
	// Two consecutive slow frames (12, 13) -> fires at 13; 14 within CooldownFrames=2 skipped; 15 & 16 -> fires at 16
	rec.Record(probe.FrameRecord{Frame: 12, Total: 12 * time.Millisecond})
	rec.Record(probe.FrameRecord{Frame: 13, Total: 12 * time.Millisecond})
	rec.Record(probe.FrameRecord{Frame: 14, Total: 12 * time.Millisecond})
	rec.Record(probe.FrameRecord{Frame: 15, Total: 12 * time.Millisecond})
	rec.Record(probe.FrameRecord{Frame: 16, Total: 12 * time.Millisecond})

	time.Sleep(50 * time.Millisecond)
	var debStatus RuleStatus
	if err := cl.DoJSON("rule get slow-deb", &debStatus); err != nil {
		t.Fatalf("rule get slow-deb: %v", err)
	}
	if debStatus.Fires != 2 {
		t.Fatalf("debStatus.Fires = %d, want 2", debStatus.Fires)
	}

	var hist []RuleFireRecord
	if err := cl.DoJSON("rule history slow-deb 10", &hist); err != nil {
		t.Fatalf("rule history: %v", err)
	}
	if len(hist) != 2 || hist[0].Frame != 13 || hist[1].Frame != 16 {
		t.Fatalf("unexpected history: %+v", hist)
	}

	// Test manual fire (`rule test`) and `clear`
	var testFire RuleFireRecord
	if err := cl.DoJSON("rule test jank-shot", &testFire); err != nil {
		t.Fatalf("rule test: %v", err)
	}
	if testFire.Event != "manual" || !testFire.Chain.OK {
		t.Fatalf("unexpected manual testFire: %+v", testFire)
	}

	var clr map[string]any
	if err := cl.DoJSON("rule clear", &clr); err != nil {
		t.Fatalf("rule clear: %v", err)
	}
	if srv.HasActiveRules() || rec.HasObservers() {
		t.Fatal("expected zero observers/active rules after clear")
	}
}

func TestRuleEngineInputScopeAndPollTriggers(t *testing.T) {
	probe.SetGlobalMask(probe.MaskOff)
	rec := probe.NewRecorder(false)

	var layoutIssues atomic.Int32
	srv, err := ListenWithOptions("127.0.0.1:0", rec, ServerOptions{
		DisableGlobals: true,
		Commands: map[string]RawCommandHandler{
			CmdAudit: func(args []string, _ string) (any, error) {
				if len(args) > 0 && args[0] == "layout" {
					issues := []string{}
					if layoutIssues.Load() > 0 {
						issues = append(issues, "overflow")
					}
					return map[string]any{"issues": issues}, nil
				}
				return nil, fmt.Errorf("unexpected audit args: %v", args)
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	cl, err := Dial(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// Input & Scope rules + Poll rule
	for _, spec := range []RuleSpec{
		{ID: "hit-node", When: "input.has_hit && input.hit_node == 42", MaxFires: 1, Actions: []ChainStep{{Cmd: "ping"}}},
		{ID: "root-fb", When: "scope.reason == root_fallback", MaxFires: 1, Actions: []ChainStep{{Cmd: "ping"}}},
		{ID: "poll-layout", Event: "poll", PollCmd: CmdAudit + " layout", PollMS: 50, When: "issues.len > 0", MaxFires: 1, Actions: []ChainStep{{Cmd: "ping"}}},
	} {
		raw, _ := json.Marshal(spec)
		var st RuleStatus
		if err := cl.DoJSON("rule add "+string(raw), &st); err != nil {
			t.Fatalf("rule add %s: %v", spec.ID, err)
		}
	}

	rec.RecordInput(probe.InputRecord{Flags: probe.InputFlagHasHit, HitNodeID: 42})
	rec.RecordScope(7, 11, probe.ReasonRootFallback)
	layoutIssues.Store(1)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var hist []RuleFireRecord
		if err := cl.DoJSON("rule history", &hist); err == nil && len(hist) >= 3 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	var hist []RuleFireRecord
	_ = cl.DoJSON("rule history", &hist)
	t.Fatalf("expected 3 rule fires (input, scope, poll), got %d: %+v", len(hist), hist)
}

func BenchmarkRuleEngineHotFrame(b *testing.B) {
	probe.SetGlobalMask(probe.MaskOff)
	rec := probe.NewRecorder(false)
	srv, err := ListenWithOptions("127.0.0.1:0", rec, ServerOptions{DisableGlobals: true})
	if err != nil {
		b.Fatal(err)
	}
	defer srv.Close()

	e := srv.getOrCreateRuleEngine()
	if _, err := e.add(RuleSpec{
		ID:      "jank",
		When:    "frame.jank || total_ms > 16.6",
		Actions: []ChainStep{{Cmd: "ping"}},
	}); err != nil {
		b.Fatal(err)
	}

	frame := probe.FrameRecord{Frame: 100, Seq: 100, Total: 3 * time.Millisecond, Draws: 20}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.onFrame(frame)
	}
}
