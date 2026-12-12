package pacing

import (
	"time"

	"github.com/ekesti/etch/internal/gfx/gpu"
)

// PacerStats reports a read-only snapshot of per-surface frame pacing telemetry.
type PacerStats struct {
	RefreshNS      int64   `json:"refresh_ns"`
	TargetHz       float64 `json:"target_hz"`
	P95NS          int64   `json:"p95_ns"`
	SafetyMarginNS int64   `json:"safety_margin_ns"`
	MotionActive   bool    `json:"motion_active"`
	Uncapped       bool    `json:"uncapped"`
	Frames         uint64  `json:"frames"`
	ColdWakes      uint64  `json:"cold_wakes"`
}

// Stats returns a read-only snapshot of p without mutating p's sample ring or cache.
func (p *Pacer) Stats() PacerStats {
	if p == nil {
		return PacerStats{}
	}
	refresh := p.RefreshPeriod()
	hz := 0.0
	if refresh > 0 {
		hz = float64(time.Second) / float64(refresh)
	}
	margin := p.cfg.SafetyMargin
	if margin <= 0 {
		margin = defaultMargin
	}
	return PacerStats{
		RefreshNS:      refresh.Nanoseconds(),
		TargetHz:       hz,
		P95NS:          p.p95ReadOnly().Nanoseconds(),
		SafetyMarginNS: margin.Nanoseconds(),
		MotionActive:   p.motionActive,
		Uncapped:       p.cfg.Uncapped,
		Frames:         p.frames,
		ColdWakes:      p.coldWakes,
	}
}

func (p *Pacer) p95ReadOnly() time.Duration {
	if p.count == 0 {
		return 0
	}
	if !p.p95Dirty {
		return p.p95Cache
	}
	var sorted [pacerWindow]time.Duration
	n := p.count
	copy(sorted[:n], p.samples[:n])
	for i := 1; i < n; i++ {
		v := sorted[i]
		j := i - 1
		for j >= 0 && sorted[j] > v {
			sorted[j+1] = sorted[j]
			j--
		}
		sorted[j+1] = v
	}
	idx := (n*95+99)/100 - 1
	idx = min(max(idx, 0), n-1)
	return sorted[idx]
}

// ResidencyStats reports a read-only snapshot of the surface residency state machine.
type ResidencyStats struct {
	Tier         gpu.ResidencyTier `json:"tier"`
	Focused      bool              `json:"focused"`
	Hidden       bool              `json:"hidden"`
	LowMemory    bool              `json:"low_memory"`
	IdleDuration time.Duration     `json:"idle_duration"`
	NextCheck    time.Duration     `json:"next_check"`
}

// Stats computes the current residency tier, idle duration, and next check delay
// at monotonic time now without mutating r's internal state.
func (r *Residency) Stats(now time.Duration) ResidencyStats {
	if r == nil {
		return ResidencyStats{}
	}
	lastActive := r.lastActive
	if !r.started {
		lastActive = now
	}
	cfg := resolveResidencyConfig(r.cfg)
	idle := max(now-lastActive, 0)

	var (
		tier      gpu.ResidencyTier
		nextCheck time.Duration
	)
	switch {
	case r.lowMemory:
		tier = gpu.ResidencyLowMemory
		nextCheck = 0
	case r.hidden:
		elapsed := max(now-r.hiddenSince, 0)
		if !r.started {
			elapsed = 0
		}
		if elapsed >= cfg.HiddenDelay {
			tier = gpu.ResidencyHidden
			nextCheck = 0
		} else {
			tier = r.visibleTierAt(lastActive, now, cfg)
			nextCheck = cfg.HiddenDelay - elapsed
		}
	default:
		tier1ADelay := r.tier1ADelay(cfg)
		switch {
		case idle >= cfg.Tier1BDelay:
			tier = gpu.ResidencyTier1B
			nextCheck = 0
		case idle >= tier1ADelay:
			tier = gpu.ResidencyTier1A
			nextCheck = cfg.Tier1BDelay - idle
		default:
			tier = gpu.ResidencyActive
			nextCheck = tier1ADelay - idle
		}
	}

	return ResidencyStats{
		Tier:         tier,
		Focused:      r.focused,
		Hidden:       r.hidden,
		LowMemory:    r.lowMemory,
		IdleDuration: idle,
		NextCheck:    nextCheck,
	}
}

func (r *Residency) visibleTierAt(lastActive, now time.Duration, cfg ResidencyConfig) gpu.ResidencyTier {
	elapsed := max(now-lastActive, 0)
	switch {
	case elapsed >= cfg.Tier1BDelay:
		return gpu.ResidencyTier1B
	case elapsed >= r.tier1ADelay(cfg):
		return gpu.ResidencyTier1A
	default:
		return gpu.ResidencyActive
	}
}
