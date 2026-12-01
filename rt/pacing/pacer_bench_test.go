package pacing

import (
	"testing"
	"time"
)

func BenchmarkPacerTick(b *testing.B) {
	const refresh = time.Second / 120
	b.Run("cold_wake", func(b *testing.B) {
		p := NewPacer(Config{RefreshPeriod: refresh})
		now := time.Second
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_ = p.Request(now)
			p.BeginFrame(now, refresh)
			p.EndFrame(now + 1200*time.Microsecond)
			now += 50 * time.Millisecond
		}
	})
	b.Run("steady_120hz", func(b *testing.B) {
		p := NewPacer(Config{RefreshPeriod: refresh})
		now := time.Second
		for range 32 {
			p.BeginFrame(now, refresh)
			p.EndFrame(now + 1500*time.Microsecond)
			now += refresh
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_ = p.Request(now)
			p.BeginFrame(now, refresh)
			p.EndFrame(now + 1500*time.Microsecond)
			_ = p.JITStart(now, now+refresh)
			now += refresh
		}
	})
	b.Run("jit_p95_cached", func(b *testing.B) {
		p := NewPacer(Config{RefreshPeriod: refresh})
		for i := range 32 {
			p.RecordCost(time.Millisecond + time.Duration(i%8)*250*time.Microsecond)
		}
		_ = p.P95()
		now := time.Second
		target := now + refresh
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_ = p.JITStart(now, target)
		}
	})
}

func BenchmarkResidencyTransitions(b *testing.B) {
	r := NewResidency(ResidencyConfig{})
	t0 := time.Second
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		r.MarkActive(t0)
		r.Eval(t0 + 2500*time.Millisecond)
		r.Eval(t0 + 20*time.Second)
		r.SetHidden(true, t0+21*time.Second)
		r.Eval(t0 + 21500*time.Millisecond)
		r.SetHidden(false, t0+22*time.Second)
		t0 += 25 * time.Second
	}
}
