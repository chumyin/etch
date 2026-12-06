package probe

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRecorderObserveFrameInputScope(t *testing.T) {
	SetGlobalMask(MaskOff)
	r := NewRecorder(false)
	if r.Enabled() || r.HasObservers() {
		t.Fatal("expected clean disabled recorder")
	}

	var frames []FrameRecord
	var inputs []InputRecord
	var scopes []ScopeAttribution

	unsubFrame := r.Observe(EventObserver{
		Mask: MaskFrame | MaskJank,
		OnFrame: func(rec FrameRecord) {
			frames = append(frames, rec)
		},
	})
	unsubInput := r.Observe(EventObserver{
		Mask: MaskInput,
		OnInput: func(rec InputRecord) {
			inputs = append(inputs, rec)
		},
	})
	unsubScope := r.Observe(EventObserver{
		Mask: MaskAttribution,
		OnScope: func(attr ScopeAttribution) {
			scopes = append(scopes, attr)
		},
	})

	if !r.HasObservers() {
		t.Fatal("expected HasObservers=true")
	}
	wantMask := MaskFrame | MaskJank | MaskInput | MaskAttribution
	if got := r.Mask(); got != wantMask {
		t.Fatalf("Mask() = %v, want %v", got, wantMask)
	}

	r.Record(FrameRecord{Total: 25 * time.Millisecond, RootRebuild: true})
	r.RecordInput(InputRecord{Kind: 1, X: 12, Y: 34, HitNodeID: 99})
	r.RecordScope(1, 77, ReasonRootFallback)

	if len(frames) != 1 || frames[0].Frame != 1 || frames[0].Flags&FrameFlagJank == 0 {
		t.Fatalf("unexpected frame observation: %+v", frames)
	}
	if len(inputs) != 1 || inputs[0].HitNodeID != 99 {
		t.Fatalf("unexpected input observation: %+v", inputs)
	}
	if len(scopes) != 1 || scopes[0].ScopeID != 77 || scopes[0].Reason != ReasonRootFallback {
		t.Fatalf("unexpected scope observation: %+v", scopes)
	}

	// Unregister frame and input; scope mask should remain, local mask should stay MaskOff.
	unsubFrame()
	unsubInput()
	if got := r.Mask(); got != MaskAttribution {
		t.Fatalf("after partial unsub Mask() = %v, want MaskAttribution", got)
	}

	r.Record(FrameRecord{Total: 2 * time.Millisecond})
	r.RecordInput(InputRecord{Kind: 2})
	if len(frames) != 1 || len(inputs) != 1 {
		t.Fatalf("received events after unregister: frames=%d inputs=%d", len(frames), len(inputs))
	}

	// Re-subscribing after setting manual local mask should restore manual mask without clobbering it.
	r.SetMask(MaskGPU)
	unsubScope()
	unsubScope() // idempotent
	if r.HasObservers() {
		t.Fatal("expected HasObservers=false after unregistering all")
	}
	if got := r.Mask(); got != MaskGPU {
		t.Fatalf("after full unsub Mask() = %v, want MaskGPU", got)
	}
}

func TestRecorderObserverReentrancyAndSelfUnregister(t *testing.T) {
	SetGlobalMask(MaskOff)
	r := NewRecorder(false)

	var seen atomic.Int32
	var unsub func()
	unsub = r.Observe(EventObserver{
		Mask: MaskFrame,
		OnFrame: func(rec FrameRecord) {
			seen.Add(1)
			// Safe because observers run strictly after r.mu.Unlock().
			_ = r.Frames()
			_ = r.Summary()
			unsub()
		},
	})

	r.Record(FrameRecord{Total: time.Millisecond})
	r.Record(FrameRecord{Total: time.Millisecond})

	if got := seen.Load(); got != 1 {
		t.Fatalf("seen = %d, want 1", got)
	}
	if r.HasObservers() {
		t.Fatal("expected self-unregistered observer to clear HasObservers")
	}
}

func TestRecorderObserveWithoutMaskStillNotifiesWithoutRingAlloc(t *testing.T) {
	SetGlobalMask(MaskOff)
	r := NewRecorder(false)
	var count int
	unsub := r.Observe(EventObserver{
		OnFrame: func(FrameRecord) { count++ },
		OnInput: func(InputRecord) { count++ },
		OnScope: func(ScopeAttribution) { count++ },
	})
	defer unsub()

	r.Record(FrameRecord{Total: time.Millisecond})
	r.RecordInput(InputRecord{Kind: 1})
	r.RecordScope(1, 2, ReasonDirtyScope)

	if count != 3 {
		t.Fatalf("count = %d, want 3", count)
	}
	if r.HasStorage() {
		t.Fatal("expected zero ring storage allocation when observer Mask is 0")
	}
}

func TestRecorderObserveConcurrentRace(t *testing.T) {
	SetGlobalMask(MaskOff)
	r := NewRecorder(false)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				unsub := r.Observe(EventObserver{
					Mask:    MaskFrame | MaskInput | MaskAttribution,
					OnFrame: func(FrameRecord) {},
					OnInput: func(InputRecord) {},
					OnScope: func(ScopeAttribution) {},
				})
				r.Record(FrameRecord{Total: time.Microsecond * time.Duration(i+1)})
				r.RecordInput(InputRecord{Kind: uint8(id)})
				r.RecordScope(uint64(i+1), uint32(id), ReasonDirtyScope)
				unsub()
			}
		}(g)
	}
	wg.Wait()
	if r.HasObservers() {
		t.Fatal("expected HasObservers=false after all workers unregistered")
	}
}

func BenchmarkRecorderDisabledWithObserverHook(b *testing.B) {
	SetGlobalMask(MaskOff)
	r := NewRecorder(false)
	rec := FrameRecord{Total: 2 * time.Millisecond, Draws: 10}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		r.Record(rec)
	}
}

func BenchmarkRecorderFrameWithObserver(b *testing.B) {
	SetGlobalMask(MaskOff)
	r := NewRecorder(false)
	unsub := r.Observe(EventObserver{
		Mask:    MaskFrame,
		OnFrame: func(FrameRecord) {},
	})
	defer unsub()
	rec := FrameRecord{Total: 2 * time.Millisecond, Draws: 10}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		r.Record(rec)
	}
}
