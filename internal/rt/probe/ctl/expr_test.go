package ctl

import (
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/rt/probe"
)

func TestCompileAndEvalRulePredicates(t *testing.T) {
	p, err := CompileRulePred("", "(jank || frame.total_ms > 12.5ms) && !cold_resume")
	if err != nil {
		t.Fatalf("CompileRulePred: %v", err)
	}
	if p.EventKind() != "frame" {
		t.Fatalf("EventKind = %q, want frame", p.EventKind())
	}
	wantMask := probe.MaskFrame | probe.MaskJank
	if p.RequiredMask() != wantMask {
		t.Fatalf("RequiredMask = %v, want %v", p.RequiredMask(), wantMask)
	}

	// Normal fast frame -> false
	if p.EvalFrame(&probe.FrameRecord{Total: 4 * time.Millisecond}) {
		t.Fatal("expected fast frame not to match")
	}
	// Slow frame with ColdResume -> false
	if p.EvalFrame(&probe.FrameRecord{Total: 25 * time.Millisecond, Flags: probe.FrameFlagJank | probe.FrameFlagColdResume}) {
		t.Fatal("expected cold resume frame not to match")
	}
	// Slow non-cold frame -> true
	if !p.EvalFrame(&probe.FrameRecord{Total: 14 * time.Millisecond}) {
		t.Fatal("expected 14ms frame to match")
	}
	// Jank flag -> true
	if !p.EvalFrame(&probe.FrameRecord{Total: 2 * time.Millisecond, Flags: probe.FrameFlagJank}) {
		t.Fatal("expected jank flag frame to match")
	}

	// Phase timing, wake enum, and modulo cadence
	pPhase, err := CompileRulePred("frame", "wake == input && phase.gpu_present_ms >= 2ms && frame.every 5")
	if err != nil {
		t.Fatalf("CompileRulePred phase: %v", err)
	}
	if pPhase.RequiredMask()&(probe.MaskFrame|probe.MaskPhases) == 0 {
		t.Fatalf("unexpected phase mask %v", pPhase.RequiredMask())
	}
	var rec probe.FrameRecord
	rec.Frame = 10
	rec.Wake = probe.WakeInput
	rec.Phases[probe.PhaseGPUPresent] = 2500 * time.Microsecond
	if !pPhase.EvalFrame(&rec) {
		t.Fatal("expected wake+phase+every predicate to match")
	}
	rec.Frame = 11
	if pPhase.EvalFrame(&rec) {
		t.Fatal("expected frame=11 not to match every 5")
	}

	// Input predicate
	pIn, err := CompileRulePred("", "input.has_hit && input.x >= 100 && !input.focus_changed")
	if err != nil {
		t.Fatalf("CompileRulePred input: %v", err)
	}
	if pIn.EventKind() != "input" || pIn.RequiredMask() != probe.MaskInput {
		t.Fatalf("input event/mask = %q / %v", pIn.EventKind(), pIn.RequiredMask())
	}
	if !pIn.EvalInput(&probe.InputRecord{Flags: probe.InputFlagHasHit, X: 120}) {
		t.Fatal("expected input record to match")
	}

	// Scope predicate
	pSc, err := CompileRulePred("", "scope.reason == root_fallback && scope.id == 42")
	if err != nil {
		t.Fatalf("CompileRulePred scope: %v", err)
	}
	if pSc.EventKind() != "scope" || pSc.RequiredMask() != probe.MaskAttribution {
		t.Fatalf("scope event/mask = %q / %v", pSc.EventKind(), pSc.RequiredMask())
	}
	if !pSc.EvalScope(&probe.ScopeAttribution{ScopeID: 42, Reason: probe.ReasonRootFallback}) {
		t.Fatal("expected scope record to match")
	}

	// Invalid mixed events should fail clearly
	if _, err := CompileRulePred("", "frame.jank && input.has_hit"); err == nil {
		t.Fatal("expected error mixing frame and input fields")
	}
	if _, err := CompileRulePred("", "bogus.field == 1"); err == nil {
		t.Fatal("expected error for unknown field")
	}
}

func TestEvalJSONPredAndTemplate(t *testing.T) {
	var data any
	raw := `{"idle":false,"issues":[{"kind":"clip","node_id":7}],"ok":true,"name":"MainPanel"}`
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}

	ok, err := EvalJSONPred("!idle && issues.len > 0 && issues.0.kind == \"clip\" && name ~= main", data)
	if err != nil {
		t.Fatalf("EvalJSONPred: %v", err)
	}
	if !ok {
		t.Fatal("expected JSON predicate to evaluate true")
	}

	ok2, err := EvalJSONPred("issues.0.node_id == 99 || missing_field.exists", data)
	if err != nil {
		t.Fatalf("EvalJSONPred false case: %v", err)
	}
	if ok2 {
		t.Fatal("expected JSON predicate to evaluate false")
	}

	out := ExpandTemplate("shot-{rule}-{hit}-{frame}-{seq}-{ts_ms}-{vars.dir}-{prev.issues.0.kind}-{step.shot.path}", TemplateContext{
		Frame:  42,
		Seq:    99,
		TSNS:   123_000_000,
		RuleID: "r1",
		Hit:    3,
		Vars:   map[string]string{"dir": "/tmp/out"},
		Prev:   data,
		Steps: map[string]any{
			"shot": map[string]any{"path": "/tmp/out/a.png"},
		},
	})
	want := "shot-r1-3-42-99-123-/tmp/out-clip-/tmp/out/a.png"
	if out != want {
		t.Fatalf("ExpandTemplate = %q, want %q", out, want)
	}
}

func BenchmarkCompiledFramePred(b *testing.B) {
	p, err := CompileRulePred("", "(jank || total_ms > 8.3 || draws > 100) && !cold_resume")
	if err != nil {
		b.Fatal(err)
	}
	rec := probe.FrameRecord{
		Frame: 120,
		Total: 4 * time.Millisecond,
		Draws: 24,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if p.EvalFrame(&rec) {
			b.Fatal("unexpected match")
		}
	}
}
