package probe

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/internal/os/input"
)

// MaxSpanTags caps the fixed process-wide span tag registry so Probe storage
// stays bounded and pointer-free with zero hot-path map lookups.
const MaxSpanTags = 128

// InputFlags captures compact per-event routing telemetry.
type InputFlags uint8

const (
	InputFlagHasHit InputFlags = 1 << iota
	InputFlagNeedsL2
	InputFlagHoverChanged
	InputFlagPressChanged
	InputFlagFocusChanged
)

// InputRecord logs one pointer, key, scroll, or focus event routed by Surface.
type InputRecord struct {
	Seq       uint64
	Timestamp time.Duration
	Duration  time.Duration
	Kind      uint8
	Flags     InputFlags
	Outcome   uint8
	X, Y      float32
	HitNodeID uint64
	LayerID   uint32
	ZOrder    int32
	Captured  uint64
	Focused   uint64
}

// MemSample records a bounded, lock-free snapshot of GPU/atlas/scene residency
// and (when explicitly requested) sampled Go heap/GC statistics.
type MemSample struct {
	Seq             uint64
	Frame           uint64
	Timestamp       time.Duration
	ImageCacheBytes uint64
	PurgeableBytes  uint64
	HeapAlloc       uint64
	HeapSys         uint64
	TotalAlloc      uint64
	NumGC           uint32
	LastPauseNS     uint64
	GCCPUFraction   float64
	ResidencyTier   uint8
	HasGoMemStats   bool
	HitRegions      uint32
	ArenaNodeCap    uint32
	ArenaNodeLive   uint32
	ArenaTextCap    uint32
	ArenaBytes      uint64
}

// SpanTag identifies one registered app or L2 timing span slot (1..MaxSpanTags).
type SpanTag uint16

// SpanRecord stores one timing sample for a registered SpanTag.
type SpanRecord struct {
	Seq      uint64
	Frame    uint64
	Tag      SpanTag
	Duration time.Duration
}

// SpanTagStats aggregates count and total/max latency for one SpanTag.
type SpanTagStats struct {
	Tag     SpanTag
	Count   uint64
	TotalNS time.Duration
	MaxNS   time.Duration
}

var (
	spanTagMu    sync.Mutex
	spanTagCount atomic.Uint32
	spanTagNames [MaxSpanTags]string
)

// RegisterSpanTag interns name into a bounded fixed tag slot (0 if table full or empty).
func RegisterSpanTag(name string) SpanTag {
	if name == "" {
		return 0
	}
	spanTagMu.Lock()
	defer spanTagMu.Unlock()
	n := int(spanTagCount.Load())
	for i := range n {
		if spanTagNames[i] == name {
			return SpanTag(i + 1)
		}
	}
	if n >= MaxSpanTags {
		return 0
	}
	spanTagNames[n] = name
	spanTagCount.Store(uint32(n + 1))
	return SpanTag(n + 1)
}

// SpanTagName resolves a registered SpanTag back to its name cleanly without locks.
func SpanTagName(tag SpanTag) string {
	if tag == 0 {
		return ""
	}
	n := spanTagCount.Load()
	if uint32(tag) > n {
		return ""
	}
	return spanTagNames[tag-1]
}

// RecordInput appends rec into the bounded input/hit ring when MaskInput is enabled.
func (r *Recorder) RecordInput(rec InputRecord) {
	wantRing := r.Has(MaskInput)
	hasObs := r.hasInputObservers()
	if !wantRing && !hasObs {
		return
	}
	r.mu.Lock()
	wantRing = r.Has(MaskInput)
	hasObs = r.hasInputObservers()
	if wantRing || hasObs {
		rec.Seq = r.seq.Add(1)
		if wantRing {
			st := r.ensureStoreLocked()
			st.inputRing[st.inputHead] = rec
			st.inputHead = (st.inputHead + 1) & (inputRingCap - 1)
			if st.inputCount < inputRingCap {
				st.inputCount++
			}
		}
	}
	r.mu.Unlock()
	if hasObs {
		r.notifyInput(rec)
	}
}

// RecentInputs appends buffered InputRecords with Seq > sinceSeq in chronological order.
func (r *Recorder) RecentInputs(dst []InputRecord, sinceSeq uint64) []InputRecord {
	dst = dst[:0]
	if r == nil {
		return dst
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.store.Load()
	if st == nil || st.inputCount == 0 {
		return dst
	}
	start := (st.inputHead - st.inputCount) & (inputRingCap - 1)
	for i := range st.inputCount {
		rec := st.inputRing[(start+i)&(inputRingCap-1)]
		if rec.Seq > sinceSeq {
			dst = append(dst, rec)
		}
	}
	return dst
}

// FillGoMemStats populates Go runtime heap and GC counters on s cleanly.
func FillGoMemStats(s *MemSample) {
	if s == nil {
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	s.HeapAlloc = ms.HeapAlloc
	s.HeapSys = ms.HeapSys
	s.TotalAlloc = ms.TotalAlloc
	s.NumGC = ms.NumGC
	if ms.NumGC > 0 {
		s.LastPauseNS = ms.PauseNs[(ms.NumGC+255)%256]
	}
	s.GCCPUFraction = ms.GCCPUFraction
	s.HasGoMemStats = true
}

// RecordMemory stores s in the bounded memory sample ring when MaskMemory is enabled.
// readGoMemStats is run BEFORE acquiring the ring lock and only when explicitly requested
// (outside frame latency timing).
func (r *Recorder) RecordMemory(s MemSample, readGoMemStats bool) {
	if r == nil || !r.Has(MaskMemory) {
		return
	}
	if readGoMemStats {
		FillGoMemStats(&s)
	}
	r.mu.Lock()
	if r.Has(MaskMemory) {
		st := r.ensureStoreLocked()
		s.Seq = r.seq.Add(1)
		st.memRing[st.memHead] = s
		st.memHead = (st.memHead + 1) & (memRingCap - 1)
		if st.memCount < memRingCap {
			st.memCount++
		}
	}
	r.mu.Unlock()
}

// RecentMemory appends buffered MemSamples with Seq > sinceSeq in chronological order.
func (r *Recorder) RecentMemory(dst []MemSample, sinceSeq uint64) []MemSample {
	dst = dst[:0]
	if r == nil {
		return dst
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.store.Load()
	if st == nil || st.memCount == 0 {
		return dst
	}
	start := (st.memHead - st.memCount) & (memRingCap - 1)
	for i := range st.memCount {
		rec := st.memRing[(start+i)&(memRingCap-1)]
		if rec.Seq > sinceSeq {
			dst = append(dst, rec)
		}
	}
	return dst
}

// RecordSpan records a custom app or L2 timing sample for tag when MaskSpans is active.
func (r *Recorder) RecordSpan(tag SpanTag, frame uint64, d time.Duration) {
	if r == nil || tag == 0 || int(tag) > MaxSpanTags || !r.Has(MaskSpans) {
		return
	}
	if d < 0 {
		d = 0
	}
	r.mu.Lock()
	if r.Has(MaskSpans) {
		st := r.ensureStoreLocked()
		seq := r.seq.Add(1)
		st.spanRing[st.spanHead] = SpanRecord{
			Seq:      seq,
			Frame:    frame,
			Tag:      tag,
			Duration: d,
		}
		st.spanHead = (st.spanHead + 1) & (spanRingCap - 1)
		if st.spanCount < spanRingCap {
			st.spanCount++
		}
		stat := &st.spanStats[tag-1]
		stat.Tag = tag
		stat.Count++
		stat.TotalNS += d
		if d > stat.MaxNS {
			stat.MaxNS = d
		}
	}
	r.mu.Unlock()
}

// RecentSpans appends buffered SpanRecords with Seq > sinceSeq in chronological order.
func (r *Recorder) RecentSpans(dst []SpanRecord, sinceSeq uint64) []SpanRecord {
	dst = dst[:0]
	if r == nil {
		return dst
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.store.Load()
	if st == nil || st.spanCount == 0 {
		return dst
	}
	start := (st.spanHead - st.spanCount) & (spanRingCap - 1)
	for i := range st.spanCount {
		rec := st.spanRing[(start+i)&(spanRingCap-1)]
		if rec.Seq > sinceSeq {
			dst = append(dst, rec)
		}
	}
	return dst
}

// SpanStats appends non-empty aggregated SpanTagStats into dst[:0].
func (r *Recorder) SpanStats(dst []SpanTagStats) []SpanTagStats {
	dst = dst[:0]
	if r == nil {
		return dst
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.store.Load()
	if st == nil {
		return dst
	}
	for i := range MaxSpanTags {
		if st.spanStats[i].Count > 0 {
			dst = append(dst, st.spanStats[i])
		}
	}
	return dst
}

// TraceEvent records one timestamped host input event for perf trace export and replay.
type TraceEvent struct {
	OffsetNS int64              `json:"offset_ns"`
	Event    input.SurfaceEvent `json:"event"`
}
