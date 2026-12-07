package text

import (
	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"image"
	"sync"
	"sync/atomic"
)

const (
	defaultMaskPageSize  = 1024
	defaultMaxMaskPages  = 16
	defaultMaxShapePages = 4
	defaultMaxColorPages = 8
	initAtlasPageSize    = 256
	initMaskPageSize     = 512
)

// AtlasPoolOptions configures a device-shared AtlasPool. Zero fields select
// defaults suitable for retained GPU text and CPU software fallback.
type AtlasPoolOptions struct {
	MaxMaskPages  int
	MaxShapePages int
	MaxColorPages int
	MaxPageSize   int
}

func resolvePoolOptions(opts AtlasPoolOptions) AtlasPoolOptions {
	if opts.MaxMaskPages <= 0 {
		opts.MaxMaskPages = defaultMaxMaskPages
	}
	if opts.MaxShapePages <= 0 {
		opts.MaxShapePages = defaultMaxShapePages
	}
	if opts.MaxColorPages <= 0 {
		opts.MaxColorPages = defaultMaxColorPages
	}
	if opts.MaxPageSize <= 0 {
		opts.MaxPageSize = defaultMaskPageSize
	}
	return opts
}

// AtlasPool holds the shared glyph, vector-shape, and color/subpixel paged
// atlases and their lookup tables so multiple windows and flyouts on one
// GPU device share cached rasterized bitmaps without duplicating atlases.
type AtlasPool struct {
	id   uint32
	mu   sync.RWMutex
	opts AtlasPoolOptions

	Mask, Shape, Color *atlas.PagedAtlas

	faceMu     sync.RWMutex
	faceIDs    map[glyphFaceKey]uint32
	nextFaceID uint32

	frame         atomic.Uint64
	glyphs        map[glyphKey]*atlasEntry
	blankGlyphs   int
	places        map[placeKey]placement
	runs          map[runFaceKey]map[string]*atlasEntry
	masks         map[uint64]*atlasEntry
	transient     map[uint64]GlyphImage
	recent        map[uint64]uint64
	transientUses uint64

	subpixel   atomic.Bool
	rooms      int
	overflowed bool
	full       [3]bool
	wantSize   [3]image.Point
	failed     int
	outGlyphs  map[glyphKey]struct{}
	outRuns    map[runFaceKey]map[string]struct{}
	outMasks   map[uint64]struct{}

	glyphsRasterized atomic.Uint64
	atlasUploadBytes atomic.Uint64
}

// GlyphsRasterized returns the monotonic count of glyph/mask bitmaps rasterized into p.
func (p *AtlasPool) GlyphsRasterized() uint64 {
	if p == nil {
		return 0
	}
	return p.glyphsRasterized.Load()
}

// AtlasUploadBytes returns cumulative pixel bytes uploaded into p's paged atlases.
func (p *AtlasPool) AtlasUploadBytes() uint64 {
	if p == nil {
		return 0
	}
	return p.atlasUploadBytes.Load()
}

var _ scene.AtlasPinner = (*AtlasPool)(nil)

var nextAtlasPoolID atomic.Uint32

// NewAtlasPool creates a new multi-page atlas pool with opts.
func NewAtlasPool(opts AtlasPoolOptions) *AtlasPool {
	opts = resolvePoolOptions(opts)
	id := nextAtlasPoolID.Add(1)
	if id == 0 {
		id = nextAtlasPoolID.Add(1)
	}
	p := &AtlasPool{
		id:        id,
		opts:      opts,
		faceIDs:   map[glyphFaceKey]uint32{},
		glyphs:    map[glyphKey]*atlasEntry{},
		places:    map[placeKey]placement{},
		runs:      map[runFaceKey]map[string]*atlasEntry{},
		masks:     map[uint64]*atlasEntry{},
		transient: map[uint64]GlyphImage{},
		recent:    map[uint64]uint64{},
	}
	p.frame.Store(1)
	p.initAtlases()
	return p
}

// faceKey returns a compact zero-string cache identifier (faceID, faceFlags, fallbackFont)
// for f in p, interning f.face on first use and caching (p.id, faceID) atomically on f.
func (p *AtlasPool) faceKey(f *Font) (uint32, uint8, *Font) {
	if f == nil {
		return 0, 0, nil
	}
	flags := faceFlagsOf(f)
	if p == nil || p.id == 0 || !f.face.valid {
		return 0, flags, f
	}
	if packed := atomic.LoadUint64(&f.faceCache); uint32(packed>>32) == p.id {
		if id := uint32(packed); id != 0 {
			return id, flags, nil
		}
	}
	id := p.internFace(f.face)
	atomic.StoreUint64(&f.faceCache, uint64(p.id)<<32|uint64(id))
	return id, flags, nil
}

func (p *AtlasPool) internFace(k glyphFaceKey) uint32 {
	k.shaded = false
	k.thickens = false
	k.color = false
	p.faceMu.RLock()
	id := p.faceIDs[k]
	p.faceMu.RUnlock()
	if id != 0 {
		return id
	}
	p.faceMu.Lock()
	if id = p.faceIDs[k]; id == 0 {
		p.nextFaceID++
		if p.nextFaceID == 0 {
			p.nextFaceID++
		}
		id = p.nextFaceID
		if p.faceIDs == nil {
			p.faceIDs = map[glyphFaceKey]uint32{}
		}
		p.faceIDs[k] = id
	}
	p.faceMu.Unlock()
	return id
}

// Options returns the resolved configuration of p.
func (p *AtlasPool) Options() AtlasPoolOptions { return p.opts }

// Frame returns the current monotonic pool frame counter.
func (p *AtlasPool) Frame() uint64 {
	if p == nil {
		return 0
	}
	return p.frame.Load()
}

func (p *AtlasPool) initAtlases() {
	p.Mask = atlas.NewPaged(atlas.Options{
		BPP:         1,
		InitialSize: min(initMaskPageSize, p.opts.MaxPageSize),
		MaxPageSize: p.opts.MaxPageSize,
		MaxPages:    p.opts.MaxMaskPages,
	})
	p.Shape = atlas.NewPaged(atlas.Options{
		BPP:         1,
		InitialSize: initAtlasPageSize,
		MaxPageSize: p.opts.MaxPageSize,
		MaxPages:    p.opts.MaxShapePages,
	})
	p.Color = atlas.NewPaged(atlas.Options{
		BPP:           4,
		InitialSize:   initAtlasPageSize,
		MaxPageSize:   p.opts.MaxPageSize,
		MaxPages:      p.opts.MaxColorPages,
		LazyFirstPage: true,
	})
}

// WithRLock runs fn while holding p's read lock, serializing atlas reads (such
// as GPU AtlasSync) cleanly with concurrent rasterization mutations.
func (p *AtlasPool) WithRLock(fn func()) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	fn()
}

// RLocker returns a sync.Locker locking and unlocking p's read lock.
func (p *AtlasPool) RLocker() sync.Locker {
	return p.mu.RLocker()
}

// Reset clears every active page and cached entry in the pool (used for
// explicit device loss or isolated pool reuse).
func (p *AtlasPool) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resetAllLocked()
}

// BeginFrame starts a pool-wide paint pass, resetting transient shape allocations
// and missed-allocation flags across all systems sharing p.
func (p *AtlasPool) BeginFrame() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.beginFrameLocked()
}

func (p *AtlasPool) beginFrameLocked() {
	p.Shape.ResetTransient()
	clear(p.transient)
	p.forgetLeftOut()
	if !p.overflowed {
		p.rooms = 0
	}
	p.overflowed = false
}

// EndFrame ages stale mask recency entries and advances the pool frame counter
// once per composited frame across all systems sharing p.
func (p *AtlasPool) EndFrame() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.endFrameLocked()
}

func (p *AtlasPool) endFrameLocked() {
	curFrame := p.frame.Load()
	for k, f := range p.recent {
		if curFrame-f >= 8 {
			delete(p.recent, k)
		}
	}
	p.frame.Store(curFrame + 1)
}

// Full reports whether any atlas in p overflowed during the current frame.
func (p *AtlasPool) Full() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.full[scene.AtlasMask] || p.full[scene.AtlasShape] || p.full[scene.AtlasColor]
}

// MaskFull reports whether the glyph or shape coverage atlas overflowed this frame.
func (p *AtlasPool) MaskFull() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.full[scene.AtlasMask] || p.full[scene.AtlasShape]
}

// ShapeFull reports whether the shape atlas overflowed this frame.
func (p *AtlasPool) ShapeFull() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.full[scene.AtlasShape]
}

// MakeRoom reclaims cold unpinned pages or grows oversized pages across any
// overflowed atlas in p without disturbing pinned pages unless forced.
func (p *AtlasPool) MakeRoom() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.makeRoomLocked()
}

func (p *AtlasPool) makeRoomLocked() {
	p.rooms++
	p.overflowed = true
	forced := false
	for kind := range 3 {
		if p.full[kind] {
			if p.makeRoomKindLocked(scene.AtlasKind(kind)) {
				forced = true
			}
		}
	}
	p.forgetLeftOut()
	if forced {
		p.rooms = 0
		p.overflowed = false
	}
}

// Shrink frees cold unpinned backing pages across all atlases in p.
func (p *AtlasPool) Shrink() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.shrinkAtlasesLocked()
}

// RepackEpoch returns the cumulative forced-repack epoch across all atlases in p.
func (p *AtlasPool) RepackEpoch() uint64 {
	var e uint64
	if p.Mask != nil {
		e += p.Mask.RepackEpoch()
	}
	if p.Shape != nil {
		e += p.Shape.RepackEpoch()
	}
	if p.Color != nil {
		e += p.Color.RepackEpoch()
	}
	return e
}

// SetResidency applies OS residency transitions across all atlases in p.
func (p *AtlasPool) SetResidency(tier gpu.ResidencyTier) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch tier {
	case gpu.ResidencyTier1B:
		return p.shrinkShapeAtlasLocked()
	case gpu.ResidencyHidden:
		return p.shrinkAtlasesLocked()
	case gpu.ResidencyLowMemory:
		clear(p.transient)
		clear(p.recent)
		p.forgetLeftOut()
		shrunk := p.shrinkAtlasesLocked()
		for _, pair := range []struct {
			kind scene.AtlasKind
			a    *atlas.PagedAtlas
		}{
			{scene.AtlasMask, p.Mask},
			{scene.AtlasShape, p.Shape},
			{scene.AtlasColor, p.Color},
		} {
			if rec := pair.a.Shrink(0); len(rec) > 0 {
				for _, id := range rec {
					p.deletePageEntriesLocked(pair.kind, id)
				}
				p.forgetLeftOutKind(pair.kind)
				shrunk = true
			}
		}
		if shrunk {
			p.rooms = 0
		}
		return shrunk
	default:
		return false
	}
}

func (p *AtlasPool) atlasFor(kind scene.AtlasKind) *atlas.PagedAtlas {
	switch kind {
	case scene.AtlasShape:
		return p.Shape
	case scene.AtlasColor:
		return p.Color
	default:
		return p.Mask
	}
}

func (p *AtlasPool) atlasForImage(g GlyphImage) *atlas.PagedAtlas {
	if g.Shape {
		return p.Shape
	}
	if g.inColor() {
		return p.Color
	}
	return p.Mask
}

// MaskValid reports whether shape page at generation gen is still live, lock-safely.
func (p *AtlasPool) MaskValid(page atlas.PageID, gen uint64) bool {
	if p == nil || p.Shape == nil || gen == 0 {
		return false
	}
	return p.Shape.PageGenLockFree(page) == gen
}

// ForgetMask removes key from retained and transient mask maps so an outer cache
// (such as PathCache) can bound AtlasPool mask metadata cleanly.
func (p *AtlasPool) ForgetMask(key uint64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.masks, key)
	delete(p.recent, key)
	delete(p.transient, key)
	if p.outMasks != nil {
		delete(p.outMasks, key)
	}
}

// MaskCount returns the number of entries in p.masks safely.
func (p *AtlasPool) MaskCount() int {
	if p == nil {
		return 0
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.masks)
}

// PageGen returns the active generation of page in kind, or 0 if inactive.
func (p *AtlasPool) PageGen(kind scene.AtlasKind, page atlas.PageID) uint64 {
	if p == nil {
		return 0
	}
	a := p.atlasFor(kind)
	if a == nil {
		return 0
	}
	return a.PageGenLockFree(page)
}

// PinPage implements scene.AtlasPinner, pinning page at matching generation.
func (p *AtlasPool) PinPage(kind scene.AtlasKind, page atlas.PageID, gen uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.atlasFor(kind)
	if a == nil {
		return false
	}
	return a.PinGen(page, gen)
}

// UnpinPage implements scene.AtlasPinner, releasing a page pin at matching generation.
func (p *AtlasPool) UnpinPage(kind scene.AtlasKind, page atlas.PageID, gen uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.atlasFor(kind)
	if a == nil {
		return false
	}
	return a.UnpinGen(page, gen)
}

// Pin pins the page holding g against eviction and shrink until Unpin is called
// a matching number of times, rejecting stale page generations.
func (p *AtlasPool) Pin(g GlyphImage) bool {
	if !g.OK {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.atlasForImage(g).PinGen(atlas.PageID(g.Page), g.Gen)
}

// Unpin decrements the pin count on the page holding g when its generation matches.
func (p *AtlasPool) Unpin(g GlyphImage) bool {
	if !g.OK {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.atlasForImage(g).UnpinGen(atlas.PageID(g.Page), g.Gen)
}

func (p *AtlasPool) resetAllLocked() {
	p.Mask.ForceReset()
	p.Mask.Shrink(1)
	p.Shape.ForceReset()
	p.Shape.Shrink(1)
	p.Color.ForceReset()
	p.Color.Shrink(0)
	p.resetEntriesLocked()
}

func (p *AtlasPool) resetEntriesLocked() {
	clear(p.glyphs)
	p.blankGlyphs = 0
	clear(p.places)
	clear(p.runs)
	clear(p.masks)
	clear(p.transient)
	clear(p.recent)
	p.forgetLeftOut()
	p.rooms = 0
}

func (p *AtlasPool) forgetLeftOut() {
	p.full = [3]bool{}
	p.wantSize = [3]image.Point{}
	clear(p.outGlyphs)
	clear(p.outRuns)
	clear(p.outMasks)
}

func (p *AtlasPool) forgetLeftOutKind(kind scene.AtlasKind) {
	p.full[kind] = false
	p.wantSize[kind] = image.Point{}
	if kind == scene.AtlasShape {
		clear(p.outMasks)
		return
	}
	clear(p.outGlyphs)
	clear(p.outRuns)
}

func (p *AtlasPool) leftOut(kind scene.AtlasKind, w, h int) {
	p.full[kind] = true
	p.wantSize[kind].X = max(p.wantSize[kind].X, w+1)
	p.wantSize[kind].Y = max(p.wantSize[kind].Y, h+1)
	p.failed++
}

func (p *AtlasPool) deletePageEntriesLocked(kind scene.AtlasKind, page atlas.PageID) {
	if kind == scene.AtlasShape {
		for k, e := range p.masks {
			if e.Page == uint16(page) {
				delete(p.masks, k)
			}
		}
		return
	}
	color := kind == scene.AtlasColor
	for k, e := range p.glyphs {
		if e.OK && e.inColor() == color && e.Page == uint16(page) {
			delete(p.glyphs, k)
		}
	}
	for rk, m := range p.runs {
		for k, e := range m {
			if e.inColor() == color && e.Page == uint16(page) {
				delete(m, k)
			}
		}
		if len(m) == 0 {
			delete(p.runs, rk)
		}
	}
}

func (p *AtlasPool) deleteFontEntriesLocked(evicted []*Font) {
	if len(evicted) == 0 {
		return
	}
	gone := make(map[*Font]struct{}, len(evicted))
	for _, f := range evicted {
		gone[f] = struct{}{}
	}
	for k := range p.glyphs {
		if k.font != nil {
			if _, ok := gone[k.font]; ok {
				delete(p.glyphs, k)
			}
		}
	}
	for k := range p.places {
		if k.font != nil {
			if _, ok := gone[k.font]; ok {
				delete(p.places, k)
			}
		}
	}
	for rk := range p.runs {
		if rk.font != nil {
			if _, ok := gone[rk.font]; ok {
				delete(p.runs, rk)
			}
		}
	}
	for rk := range p.outRuns {
		if rk.font != nil {
			if _, ok := gone[rk.font]; ok {
				delete(p.outRuns, rk)
			}
		}
	}
}

func (p *AtlasPool) makeRoomKindLocked(kind scene.AtlasKind) bool {
	a := p.atlasFor(kind)
	if kind == scene.AtlasShape {
		clear(p.transient)
		a.ResetTransient()
	}
	size := p.wantSize[kind]
	madeRoom := false
	forced := false
	if size.X > 0 && size.Y > 0 {
		maxW, maxH := a.MaxPageDims()
		if size.X > maxW || size.Y > maxH {
			if id, reclaimed, changed := a.EnsurePageFor(size.X, size.Y, p.frame.Load()); changed {
				if reclaimed {
					p.deletePageEntriesLocked(kind, id)
				}
				madeRoom = true
			}
		}
	}
	if !madeRoom {
		if id, ok := a.ReclaimColdPage(p.frame.Load()); ok {
			p.deletePageEntriesLocked(kind, id)
			madeRoom = true
		}
	}
	if !madeRoom && p.rooms > 1 {
		if id, ok := a.ResetUnpinnedPage(); ok {
			p.deletePageEntriesLocked(kind, id)
			forced = true
		} else if id, _, ok := a.EvictColdestPinned(size.X, size.Y); ok {
			p.deletePageEntriesLocked(kind, id)
			forced = true
		}
	}
	p.forgetLeftOutKind(kind)
	return forced
}

func (p *AtlasPool) shrinkShapeAtlasLocked() bool {
	reclaimed := p.Shape.Shrink(1)
	if len(reclaimed) == 0 {
		return false
	}
	for _, id := range reclaimed {
		p.deletePageEntriesLocked(scene.AtlasShape, id)
	}
	clear(p.transient)
	clear(p.recent)
	p.forgetLeftOutKind(scene.AtlasShape)
	p.rooms = 0
	return true
}

func (p *AtlasPool) shrinkAtlasesLocked() bool {
	shrunk := p.shrinkShapeAtlasLocked()
	if rec := p.Mask.Shrink(1); len(rec) > 0 {
		for _, id := range rec {
			p.deletePageEntriesLocked(scene.AtlasMask, id)
		}
		p.forgetLeftOutKind(scene.AtlasMask)
		shrunk = true
	}
	if rec := p.Color.Shrink(0); len(rec) > 0 {
		for _, id := range rec {
			p.deletePageEntriesLocked(scene.AtlasColor, id)
		}
		p.forgetLeftOutKind(scene.AtlasColor)
		shrunk = true
	}
	if shrunk {
		p.rooms = 0
	}
	return shrunk
}
