// Package engine implements Etch's L1 retained reactive runtime, binding
// OS windows and surfaces (content.Content) to pacing, retained scenes,
// GPU SurfaceDrivers, device-shared atlases/images, and telemetry.
package engine

import (
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/pacing"
	"github.com/ekesti/etch/rt/probe"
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
// flyouts, and popovers (AtlasPool, text.System, ImageCache, PathCache attachment, and Probe).
type Runtime struct {
	AtlasPool    *text.AtlasPool
	Text         *text.System
	Images       *gpu.ImageCache
	Textures     *gpu.TextureRegistry
	Materials    *gpu.MaterialRegistry
	Backend      string
	Probe        *probe.Recorder
	ResidencyCfg pacing.ResidencyConfig

	pathMu         sync.Mutex
	pathCache      atomic.Pointer[any]
	residencyHooks []func(gpu.ResidencyTier)
	closeHooks     []func()

	mu       sync.Mutex
	surfaces map[*Surface]struct{}
	closed   bool
}

// NewRuntime constructs a Runtime sharing one multi-page AtlasPool, text.System,
// and ImageCache across surfaces.
func NewRuntime(opts RuntimeOptions) *Runtime {
	pool := text.NewAtlasPool(opts.AtlasPool)
	rec := opts.Probe
	if rec == nil {
		rec = probe.Default()
	}
	return &Runtime{
		AtlasPool:    pool,
		Text:         text.NewWithPool(pool),
		Images:       gpu.NewImageCache(opts.ImageBudgetBytes),
		Textures:     gpu.NewTextureRegistry(),
		Materials:    gpu.NewMaterialRegistry(),
		Backend:      opts.Backend,
		Probe:        rec,
		ResidencyCfg: opts.Residency,
		surfaces:     make(map[*Surface]struct{}, 4),
	}
}

// PathCache returns the attached retained PathCache (as any) lock-free, or nil
// before the first canvas attaches one.
func (r *Runtime) PathCache() any {
	if r == nil {
		return nil
	}
	p := r.pathCache.Load()
	if p == nil {
		return nil
	}
	return *p
}

// EnsurePathCache lazily initializes and attaches a single retained PathCache per Runtime.
func (r *Runtime) EnsurePathCache(build func() (cache any, onResidency func(gpu.ResidencyTier), onClose func())) any {
	if r == nil || build == nil {
		return nil
	}
	if p := r.pathCache.Load(); p != nil {
		return *p
	}
	r.pathMu.Lock()
	defer r.pathMu.Unlock()
	if p := r.pathCache.Load(); p != nil {
		return *p
	}
	cache, onRes, onClose := build()
	r.pathCache.Store(&cache)
	if onRes != nil {
		r.residencyHooks = append(r.residencyHooks, onRes)
	}
	if onClose != nil {
		r.closeHooks = append(r.closeHooks, onClose)
	}
	return cache
}

// RegisterResidencyHook registers a callback invoked on SetResidency(tier).
func (r *Runtime) RegisterResidencyHook(fn func(gpu.ResidencyTier)) {
	if r == nil || fn == nil {
		return
	}
	r.pathMu.Lock()
	r.residencyHooks = append(r.residencyHooks, fn)
	r.pathMu.Unlock()
}

// Resources snapshots the GPU-visible AtlasPool pages and ImageCache for FramePlan execution.
func (r *Runtime) Resources() gpu.Resources {
	if r == nil {
		return gpu.Resources{}
	}
	if r.AtlasPool == nil {
		return gpu.Resources{
			Images:    r.Images,
			Textures:  r.Textures,
			Materials: r.Materials,
		}
	}
	return gpu.Resources{
		MaskAtlas:   r.AtlasPool.Mask,
		ShapeAtlas:  r.AtlasPool.Shape,
		ColorAtlas:  r.AtlasPool.Color,
		Images:      r.Images,
		Textures:    r.Textures,
		Materials:   r.Materials,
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
func (r *Runtime) SetResidency(tier gpu.ResidencyTier) {
	if r == nil {
		return
	}
	if r.AtlasPool != nil {
		r.AtlasPool.SetResidency(tier)
	}
	if r.Text != nil {
		switch tier {
		case gpu.ResidencyLowMemory:
			r.Text.TrimMemory()
		case gpu.ResidencyHidden:
			r.Text.ReleaseShaping()
		}
	}
	if r.Images != nil {
		r.Images.SetResidency(tier, r.Images.Frame())
	}
	r.pathMu.Lock()
	hooks := r.residencyHooks
	r.pathMu.Unlock()
	for _, fn := range hooks {
		fn(tier)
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
		r.SetResidency(gpu.ResidencyHidden)
		return
	}
	best := gpu.ResidencyLowMemory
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
	r.SetResidency(gpu.ResidencyLowMemory)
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
	r.pathMu.Lock()
	chooks := r.closeHooks
	r.pathMu.Unlock()
	for _, fn := range chooks {
		fn()
	}
	if r.Text != nil {
		r.Text.CloseEngine()
	}
	if r.Textures != nil {
		r.Textures.Close()
	}
	if r.Materials != nil {
		r.Materials.Close()
	}
}
