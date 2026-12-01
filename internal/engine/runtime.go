// Package engine implements Etch's L1 retained reactive runtime, binding
// OS windows and surfaces (content.Content) to pacing, retained scenes,
// GPU SurfaceDrivers, device-shared atlases/images, and telemetry.
package engine

import (
	"sync"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/pacing"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/probe"
	"github.com/ekesti/etch/internal/text"
)

// RuntimeOptions configures an app- or harness-scoped L1 Runtime.
type RuntimeOptions struct {
	AtlasPool        text.AtlasPoolOptions
	ImageBudgetBytes uint64
	Backend          string
	Probe            *probe.Recorder
	Residency        pacing.ResidencyConfig
}

// Runtime owns device-shared L0/L1 resources across all attached windows,
// flyouts, and popovers (AtlasPool, text.System, ImageCache, Paths, and Probe).
type Runtime struct {
	AtlasPool    *text.AtlasPool
	Text         *text.System
	Images       *gpu.ImageCache
	Paths        *PathCache
	Backend      string
	Probe        *probe.Recorder
	ResidencyCfg pacing.ResidencyConfig

	mu       sync.Mutex
	surfaces map[*Surface]struct{}
	closed   bool
}

// NewRuntime constructs a Runtime sharing one multi-page AtlasPool, text.System,
// ImageCache, and PathCache across surfaces.
func NewRuntime(opts RuntimeOptions) *Runtime {
	pool := text.NewAtlasPool(opts.AtlasPool)
	rec := opts.Probe
	if rec == nil {
		rec = probe.Default()
	}
	rt := &Runtime{
		AtlasPool:    pool,
		Text:         text.NewWithPool(pool),
		Images:       gpu.NewImageCache(opts.ImageBudgetBytes),
		Backend:      opts.Backend,
		Probe:        rec,
		ResidencyCfg: opts.Residency,
		surfaces:     make(map[*Surface]struct{}, 4),
	}
	rt.Paths = NewPathCache(rt)
	return rt
}

// Resources snapshots the GPU-visible AtlasPool pages and ImageCache for FramePlan execution.
func (r *Runtime) Resources() gpu.Resources {
	if r == nil {
		return gpu.Resources{}
	}
	if r.AtlasPool == nil {
		return gpu.Resources{Images: r.Images}
	}
	return gpu.Resources{
		MaskAtlas:   r.AtlasPool.Mask,
		ShapeAtlas:  r.AtlasPool.Shape,
		ColorAtlas:  r.AtlasPool.Color,
		Images:      r.Images,
		AtlasLocker: r.AtlasPool.RLocker(),
	}
}

// RegisterSurface attaches s to r for shared memory-pressure fan-out and
// reports whether the Runtime is still open.
func (r *Runtime) RegisterSurface(s *Surface) bool {
	if r == nil || s == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	r.surfaces[s] = struct{}{}
	return true
}

// UnregisterSurface removes s from r's surface registry.
func (r *Runtime) UnregisterSurface(s *Surface) {
	if r == nil || s == nil {
		return
	}
	r.mu.Lock()
	delete(r.surfaces, s)
	r.mu.Unlock()
}

// Surfaces returns the count of currently attached surfaces.
func (r *Runtime) Surfaces() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	n := len(r.surfaces)
	r.mu.Unlock()
	return n
}

// SnapshotMemory returns a goroutine-safe snapshot combining live lock-free
// AtlasPool/ImageCache byte counts, latest Probe scene cardinality, and optional
// Go heap/GC metrics.
func (r *Runtime) SnapshotMemory(includeGoMemStats bool) probe.MemSample {
	var out probe.MemSample
	if r == nil {
		if includeGoMemStats {
			probe.FillGoMemStats(&out)
		}
		return out
	}
	if r.Probe != nil {
		var buf [64]probe.MemSample
		if recent := r.Probe.RecentMemory(buf[:0], 0); len(recent) > 0 {
			out = recent[len(recent)-1]
		}
	}
	if r.AtlasPool != nil {
		out.AtlasMaskBytes = r.AtlasPool.Mask.BackingBytes()
		out.AtlasShapeBytes = r.AtlasPool.Shape.BackingBytes()
		out.AtlasColorBytes = r.AtlasPool.Color.BackingBytes()
	}
	if r.Images != nil {
		out.ImageCacheBytes = r.Images.UsedBytes()
	}
	if includeGoMemStats {
		probe.FillGoMemStats(&out)
	}
	return out
}

// SetResidency applies tier to shared AtlasPool, ImageCache, and PathCache resources.
func (r *Runtime) SetResidency(tier platform.ResidencyTier) {
	if r == nil {
		return
	}
	if r.AtlasPool != nil {
		r.AtlasPool.SetResidency(tier)
	}
	if r.Text != nil {
		switch tier {
		case platform.ResidencyLowMemory:
			r.Text.TrimMemory()
		case platform.ResidencyHidden:
			r.Text.ReleaseShaping()
		}
	}
	if r.Images != nil {
		r.Images.SetResidency(tier, r.Images.Frame())
	}
	if r.Paths != nil {
		switch tier {
		case platform.ResidencyLowMemory:
			r.Paths.Clear()
		case platform.ResidencyHidden:
			r.Paths.Trim(r.Paths.Cap() / 4)
		}
	}
}

// SyncResidency aggregates residency tiers across all registered Surfaces,
// choosing the most-active tier (lowest numeric ResidencyTier) for shared caches,
// or ResidencyHidden when no surfaces remain attached.
func (r *Runtime) SyncResidency() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	if len(r.surfaces) == 0 {
		r.mu.Unlock()
		r.SetResidency(platform.ResidencyHidden)
		return
	}
	best := platform.ResidencyLowMemory
	for s := range r.surfaces {
		if t := s.ResidencyTier(); t < best {
			best = t
		}
	}
	r.mu.Unlock()
	r.SetResidency(best)
}

// MemoryWarning trims shared caches under OS memory pressure and forwards
// ResidencyLowMemory to every registered Surface without clobbering LowMemory mid-loop.
func (r *Runtime) MemoryWarning() {
	if r == nil {
		return
	}
	r.SetResidency(platform.ResidencyLowMemory)
	r.mu.Lock()
	snap := make([]*Surface, 0, len(r.surfaces))
	for s := range r.surfaces {
		snap = append(snap, s)
	}
	r.mu.Unlock()
	for _, s := range snap {
		s.setMemoryWarning(false)
	}
}

// Close detaches any remaining registered surfaces, shuts down the shared text
// engine, and prevents further registrations.
func (r *Runtime) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	snap := make([]*Surface, 0, len(r.surfaces))
	for s := range r.surfaces {
		snap = append(snap, s)
	}
	clear(r.surfaces)
	r.mu.Unlock()
	for _, s := range snap {
		s.Detach()
	}
	if r.Paths != nil {
		r.Paths.Clear()
	}
	if r.Text != nil {
		r.Text.CloseEngine()
	}
}
