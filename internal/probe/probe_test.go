package probe

import (
	"sync"
	"testing"
	"time"
)

func TestRecorderDisabledAndEnabledLifecycle(t *testing.T) {
	r := NewRecorder(false)
	SetEnabled(false)
	if r.Enabled() {
		t.Fatal("expected disabled recorder when both local and global flags are off")
	}

	r.NoteWakeup()
	r.Record(FrameRecord{Total: time.Millisecond, RootRebuild: true})
	r.RecordScope(1, 42, ReasonDirtyScope)
	if r.Frames() != 0 || r.Wakeups() != 0 || r.RootRebuilds() != 0 {
		t.Fatalf("disabled recorder recorded events: frames=%d wakeups=%d root=%d", r.Frames(), r.Wakeups(), r.RootRebuilds())
	}

	r.SetEnabled(true)
	for i := range 300 {
		rec := FrameRecord{
			Timestamp:     time.Duration(i) * 16 * time.Millisecond,
			Total:         time.Duration(100+i) * time.Microsecond,
			UploadedBytes: 64,
			Wake:          WakeInput,
			RootRebuild:   i%10 == 0,
			FullDamage:    i == 0,
		}
		rec.Phases[PhaseCompile] = time.Duration(10+i) * time.Microsecond
		r.Record(rec)
		r.RecordScope(uint64(i+1), uint32(i%8), ReasonStateMutation)
	}

	if got := r.Frames(); got != 300 {
		t.Fatalf("Frames() = %d, want 300", got)
	}
	if got := r.RootRebuilds(); got != 30 {
		t.Fatalf("RootRebuilds() = %d, want 30", got)
	}

	recent := r.Recent(nil)
	if len(recent) != ringCap {
		t.Fatalf("len(Recent) = %d, want %d", len(recent), ringCap)
	}
	if recent[0].Frame != 45 || recent[len(recent)-1].Frame != 300 {
		t.Fatalf("unexpected ring bounds: first=%d last=%d", recent[0].Frame, recent[len(recent)-1].Frame)
	}

	attrs := r.RecentAttributions(nil)
	if len(attrs) != ringCap || attrs[0].Frame != 45 || attrs[len(attrs)-1].Frame != 300 {
		t.Fatalf("unexpected attribution ring: len=%d", len(attrs))
	}

	sum := r.Summary()
	if sum.Buffered != ringCap || sum.TotalFrames != 300 || sum.AvgUploadBytes != 64 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if sum.TotalMax < sum.TotalP95 || sum.TotalP95 < sum.TotalP50 {
		t.Fatalf("monotonic percentiles violated: %+v", sum)
	}
	if sum.PhaseMax[PhaseCompile] < sum.PhaseP95[PhaseCompile] || sum.PhaseP95[PhaseCompile] == 0 {
		t.Fatalf("unexpected compile phase summary: p95=%v max=%v", sum.PhaseP95[PhaseCompile], sum.PhaseMax[PhaseCompile])
	}

	r.Reset()
	if r.Frames() != 0 || len(r.Recent(recent)) != 0 || len(r.RecentAttributions(attrs)) != 0 {
		t.Fatal("Reset did not clear recorder state")
	}
}

func TestRecorderConcurrentRace(t *testing.T) {
	r := NewRecorder(true)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var scratch [ringCap]FrameRecord
			for i := range 200 {
				r.NoteWakeup()
				r.Record(FrameRecord{Total: time.Microsecond * time.Duration(i+1)})
				r.RecordScope(uint64(i+1), uint32(id), ReasonDirtyScope)
				if i%25 == 0 {
					_ = r.Summary()
					_ = r.Recent(scratch[:0])
				}
			}
		}(g)
	}
	wg.Wait()
	if got := r.Frames(); got != 800 {
		t.Fatalf("Frames() = %d, want 800", got)
	}
}

func TestParseOverlayMode(t *testing.T) {
	cases := []struct {
		in   string
		want OverlayMode
	}{
		{"", OverlayOff},
		{"off", OverlayOff},
		{"damage", OverlayDamage},
		{"clips", OverlayClipTiers},
		{"1", OverlayAll},
		{"ALL", OverlayAll},
		{"unknown", OverlayOff},
	}
	for _, tc := range cases {
		if got := ParseOverlayMode(tc.in); got != tc.want {
			t.Fatalf("ParseOverlayMode(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func BenchmarkProbeDisabled(b *testing.B) {
	r := NewRecorder(false)
	SetEnabled(false)
	rec := FrameRecord{Total: time.Millisecond}
	b.ReportAllocs()
	for b.Loop() {
		r.Record(rec)
	}
}

func BenchmarkProbeRecordEnabled(b *testing.B) {
	r := NewRecorder(true)
	rec := FrameRecord{Total: time.Millisecond, DirtyMask: 1}
	b.ReportAllocs()
	for b.Loop() {
		r.Record(rec)
	}
}
