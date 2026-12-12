package pacing

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/os/input"
)

func TestPacerAndResidencyStatsNonMutating(t *testing.T) {
	t.Parallel()
	var nilP *Pacer
	if got := nilP.Stats(); got.RefreshNS != 0 {
		t.Fatalf("nil Pacer Stats = %+v, want zero", got)
	}
	var nilR *Residency
	if got := nilR.Stats(time.Second); got.Tier != 0 || got.NextCheck != 0 {
		t.Fatalf("nil Residency Stats = %+v, want zero", got)
	}

	p := NewPacer(Config{
		RefreshPeriod: time.Second / 120,
		SafetyMargin:  2 * time.Millisecond,
		Uncapped:      true,
	})
	p.SetMotionActive(true)
	p.BeginFrame(10*time.Millisecond, 0)
	p.EndFrame(13 * time.Millisecond)
	p.BeginFrame(20*time.Millisecond, 0)
	p.EndFrame(25 * time.Millisecond)

	ps := p.Stats()
	if ps.RefreshNS != (time.Second / 120).Nanoseconds() {
		t.Fatalf("RefreshNS=%d, want %d", ps.RefreshNS, (time.Second / 120).Nanoseconds())
	}
	if math.Abs(ps.TargetHz-120) > 0.1 {
		t.Fatalf("TargetHz=%v, want ~120", ps.TargetHz)
	}
	if ps.P95NS != (5 * time.Millisecond).Nanoseconds() {
		t.Fatalf("P95NS=%d, want 5ms", ps.P95NS)
	}
	if ps.SafetyMarginNS != (2*time.Millisecond).Nanoseconds() || !ps.MotionActive || !ps.Uncapped {
		t.Fatalf("unexpected flags/margin: %+v", ps)
	}
	if ps.Frames != 2 || ps.ColdWakes != 1 {
		t.Fatalf("Frames=%d ColdWakes=%d, want 2/1", ps.Frames, ps.ColdWakes)
	}
	if p.Request(25*time.Millisecond) != input.FrameImmediate {
		t.Fatalf("expected uncapped FrameImmediate")
	}

	// Verify Residency.Stats does not mutate r.started or r.tier.
	r := NewResidency(ResidencyConfig{
		Tier1ADelay: 2 * time.Second,
		Tier1BDelay: 10 * time.Second,
		HiddenDelay: 500 * time.Millisecond,
	})
	rs0 := r.Stats(time.Second)
	if r.started || r.Tier() != gpu.ResidencyActive {
		t.Fatalf("Stats mutated unstarted Residency: started=%v tier=%v", r.started, r.Tier())
	}
	if rs0.Tier != gpu.ResidencyActive || rs0.IdleDuration != 0 || rs0.NextCheck != 2*time.Second {
		t.Fatalf("unexpected initial ResidencyStats: %+v", rs0)
	}

	r.MarkActive(100 * time.Millisecond)
	rs1 := r.Stats(3100 * time.Millisecond) // 3s idle -> Tier1A without mutating r.tier
	if rs1.Tier != gpu.ResidencyTier1A || rs1.IdleDuration != 3*time.Second || rs1.NextCheck != 7*time.Second {
		t.Fatalf("unexpected Tier1A ResidencyStats: %+v", rs1)
	}
	if r.Tier() != gpu.ResidencyActive {
		t.Fatalf("Stats mutated r.tier to %v, want ResidencyActive", r.Tier())
	}

	r.SetLowMemory(true, 3200*time.Millisecond)
	rsLow := r.Stats(3200 * time.Millisecond)
	if rsLow.Tier != gpu.ResidencyLowMemory || !rsLow.LowMemory || rsLow.NextCheck != 0 {
		t.Fatalf("unexpected LowMemory ResidencyStats: %+v", rsLow)
	}
}
