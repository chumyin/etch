// Package probe provides zero-overhead frame telemetry, phase timing rings,
// wakeup/rebuild attribution, and debug overlay toggles across L1 and L2.
// When disabled, checks compile down to a single atomic load with zero mutex
// acquisition or heap allocations.
package probe

import (
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const ringCap = 256

// Phase identifies a pipeline stage within a single rendered frame.
type Phase uint8

const (
	PhaseInput Phase = iota
	PhaseAnimate
	PhaseBuild
	PhaseLayout
	PhaseCommit
	PhaseCompile
	PhaseGPUEncode
	PhaseGPUPresent
	PhaseAccess
	PhaseCount
)

func (p Phase) String() string {
	switch p {
	case PhaseInput:
		return "input"
	case PhaseAnimate:
		return "animate"
	case PhaseBuild:
		return "build"
	case PhaseLayout:
		return "layout"
	case PhaseCommit:
		return "commit"
	case PhaseCompile:
		return "compile"
	case PhaseGPUEncode:
		return "gpu-encode"
	case PhaseGPUPresent:
		return "gpu-present"
	case PhaseAccess:
		return "access"
	default:
		return "unknown"
	}
}

// WakeReason identifies why a frame was scheduled.
type WakeReason uint8

const (
	WakeNone WakeReason = iota
	WakeInput
	WakeMotion
	WakeDirty
	WakeEnv
	WakeResize
	WakeExplicit
)

func (w WakeReason) String() string {
	switch w {
	case WakeNone:
		return "none"
	case WakeInput:
		return "input"
	case WakeMotion:
		return "motion"
	case WakeDirty:
		return "dirty"
	case WakeEnv:
		return "env"
	case WakeResize:
		return "resize"
	case WakeExplicit:
		return "explicit"
	default:
		return "unknown"
	}
}

// AttributionReason explains why a retained scope or root pass rebuilt.
type AttributionReason uint8

const (
	ReasonDirtyScope AttributionReason = iota
	ReasonEnvChange
	ReasonStateMutation
	ReasonStructuralWatch
	ReasonRootFallback
)

// OverlayMode configures optional in-GPU debug visualizations rendered in L1.4.
type OverlayMode uint8

const (
	OverlayOff OverlayMode = iota
	OverlayDamage
	OverlayClipTiers
	OverlayRebuildHotspots
	OverlayAll
)

// ParseOverlayMode parses ETCH_PROBE_OVERLAY values.
func ParseOverlayMode(v string) OverlayMode {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "off", "no", "none":
		return OverlayOff
	case "damage":
		return OverlayDamage
	case "clips", "clip", "cliptiers":
		return OverlayClipTiers
	case "rebuilds", "rebuild", "hotspots":
		return OverlayRebuildHotspots
	case "1", "true", "on", "yes", "all":
		return OverlayAll
	default:
		return OverlayOff
	}
}

// FrameRecord holds pointer-free per-frame telemetry sampled by Recorder.
type FrameRecord struct {
	Frame           uint64
	Timestamp       time.Duration
	Total           time.Duration
	Phases          [PhaseCount]time.Duration
	DirtyMask       uint8
	Wake            WakeReason
	RebuiltScopes   uint32
	RootRebuild     bool
	Skipped         bool
	Draws           uint32
	Instances       uint32
	UploadedBytes   uint64
	DamageRects     uint32
	BlurPasses      uint32
	FullDamage      bool
	AtlasMaskBytes  uint64
	AtlasShapeBytes uint64
	AtlasColorBytes uint64
	ImageCacheBytes uint64
}

// ScopeAttribution records why a specific retained scope ran on a frame.
type ScopeAttribution struct {
	Frame   uint64
	ScopeID uint32
	Reason  AttributionReason
}

// Summary aggregates p50/p95/max timings and rebuild counters over buffered frames.
type Summary struct {
	TotalFrames    uint64
	Wakeups        uint64
	RootRebuilds   uint64
	Buffered       int
	TotalP50       time.Duration
	TotalP95       time.Duration
	TotalMax       time.Duration
	PhaseP95       [PhaseCount]time.Duration
	PhaseMax       [PhaseCount]time.Duration
	AvgUploadBytes uint64
	FullDamageCnt  int
}

var (
	globalEnabled atomic.Bool
	defaultRec    = NewRecorder(parseBoolEnv(os.Getenv("ETCH_PROBE")))
)

func init() {
	if parseBoolEnv(os.Getenv("ETCH_PROBE")) {
		globalEnabled.Store(true)
	}
	if mode := ParseOverlayMode(os.Getenv("ETCH_PROBE_OVERLAY")); mode != OverlayOff {
		defaultRec.SetOverlay(mode)
	}
}

func parseBoolEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// Enabled reports whether global probe recording is turned on.
func Enabled() bool { return globalEnabled.Load() }

// SetEnabled enables or disables global probe recording across all Recorders.
func SetEnabled(v bool) { globalEnabled.Store(v) }

// Default returns the process-wide default probe Recorder.
func Default() *Recorder { return defaultRec }

// Recorder captures fixed-ring frame telemetry and scope rebuild attributions.
type Recorder struct {
	enabled      atomic.Bool
	overlay      atomic.Uint32
	frames       atomic.Uint64
	wakeups      atomic.Uint64
	rootRebuilds atomic.Uint64

	mu        sync.Mutex
	head      int
	count     int
	ring      [ringCap]FrameRecord
	attrHead  int
	attrCount int
	attrRing  [ringCap]ScopeAttribution
}

// NewRecorder creates a Recorder initialized to enabled.
func NewRecorder(enabled bool) *Recorder {
	r := &Recorder{}
	r.enabled.Store(enabled)
	return r
}

// Enabled reports whether r or the global probe switch is enabled.
func (r *Recorder) Enabled() bool {
	if r == nil {
		return false
	}
	return r.enabled.Load() || globalEnabled.Load()
}

// SetEnabled sets r's local enable flag.
func (r *Recorder) SetEnabled(v bool) {
	if r != nil {
		r.enabled.Store(v)
	}
}

// Overlay returns the active debug overlay mode on r.
func (r *Recorder) Overlay() OverlayMode {
	if r == nil {
		return OverlayOff
	}
	return OverlayMode(r.overlay.Load())
}

// SetOverlay sets the debug overlay mode on r.
func (r *Recorder) SetOverlay(m OverlayMode) {
	if r != nil {
		r.overlay.Store(uint32(m))
	}
}

// Frames returns total recorded frame count.
func (r *Recorder) Frames() uint64 {
	if r == nil {
		return 0
	}
	return r.frames.Load()
}

// Wakeups returns total wakeup count recorded on r.
func (r *Recorder) Wakeups() uint64 {
	if r == nil {
		return 0
	}
	return r.wakeups.Load()
}

// RootRebuilds returns total root rebuilds recorded on r.
func (r *Recorder) RootRebuilds() uint64 {
	if r == nil {
		return 0
	}
	return r.rootRebuilds.Load()
}

// NoteWakeup increments wakeup attribution when enabled using a lock-free atomic add.
func (r *Recorder) NoteWakeup() {
	if !r.Enabled() {
		return
	}
	r.wakeups.Add(1)
}

// Record pushes rec into r's fixed ring buffer if enabled.
func (r *Recorder) Record(rec FrameRecord) {
	if !r.Enabled() {
		return
	}
	r.mu.Lock()
	n := r.frames.Add(1)
	if rec.Frame == 0 {
		rec.Frame = n
	}
	if rec.RootRebuild {
		r.rootRebuilds.Add(1)
	}
	r.ring[r.head] = rec
	r.head = (r.head + 1) & (ringCap - 1)
	if r.count < ringCap {
		r.count++
	}
	r.mu.Unlock()
}

// RecordScope pushes a scope rebuild attribution event if enabled.
func (r *Recorder) RecordScope(frame uint64, scopeID uint32, reason AttributionReason) {
	if !r.Enabled() {
		return
	}
	r.mu.Lock()
	r.attrRing[r.attrHead] = ScopeAttribution{
		Frame:   frame,
		ScopeID: scopeID,
		Reason:  reason,
	}
	r.attrHead = (r.attrHead + 1) & (ringCap - 1)
	if r.attrCount < ringCap {
		r.attrCount++
	}
	r.mu.Unlock()
}

// Reset clears all buffered samples and counters on r.
func (r *Recorder) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.head, r.count = 0, 0
	r.attrHead, r.attrCount = 0, 0
	r.frames.Store(0)
	r.wakeups.Store(0)
	r.rootRebuilds.Store(0)
	r.mu.Unlock()
}

// Recent appends buffered FrameRecords in chronological order to dst[:0].
func (r *Recorder) Recent(dst []FrameRecord) []FrameRecord {
	dst = dst[:0]
	if r == nil {
		return dst
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == 0 {
		return dst
	}
	start := (r.head - r.count) & (ringCap - 1)
	for i := range r.count {
		dst = append(dst, r.ring[(start+i)&(ringCap-1)])
	}
	return dst
}

// RecentAttributions appends buffered ScopeAttributions in chronological order to dst[:0].
func (r *Recorder) RecentAttributions(dst []ScopeAttribution) []ScopeAttribution {
	dst = dst[:0]
	if r == nil {
		return dst
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.attrCount == 0 {
		return dst
	}
	start := (r.attrHead - r.attrCount) & (ringCap - 1)
	for i := range r.attrCount {
		dst = append(dst, r.attrRing[(start+i)&(ringCap-1)])
	}
	return dst
}

// Summary computes zero-allocation p50/p95/max timings over buffered frames.
func (r *Recorder) Summary() Summary {
	var s Summary
	if r == nil {
		return s
	}
	s.TotalFrames = r.frames.Load()
	s.Wakeups = r.wakeups.Load()
	s.RootRebuilds = r.rootRebuilds.Load()

	var snap [ringCap]FrameRecord
	r.mu.Lock()
	n := r.count
	if n > 0 {
		start := (r.head - n) & (ringCap - 1)
		for i := range n {
			snap[i] = r.ring[(start+i)&(ringCap-1)]
		}
	}
	r.mu.Unlock()

	s.Buffered = n
	if n == 0 {
		return s
	}

	var buf [ringCap]time.Duration
	var uploadSum uint64
	for i := range n {
		rec := &snap[i]
		buf[i] = rec.Total
		uploadSum += rec.UploadedBytes
		if rec.FullDamage {
			s.FullDamageCnt++
		}
	}
	slices.Sort(buf[:n])
	s.TotalP50 = buf[(n-1)/2]
	s.TotalP95 = buf[((n*95+99)/100)-1]
	s.TotalMax = buf[n-1]
	s.AvgUploadBytes = uploadSum / uint64(n)

	p95Idx := min(max(((n*95+99)/100)-1, 0), n-1)
	for ph := range PhaseCount {
		for i := range n {
			buf[i] = snap[i].Phases[ph]
		}
		slices.Sort(buf[:n])
		s.PhaseP95[ph] = buf[p95Idx]
		s.PhaseMax[ph] = buf[n-1]
	}
	return s
}
