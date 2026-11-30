package text

import (
	"image"
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/internal/atlas"
)

const (
	atlasMask = iota
	atlasShape
	atlasColor
)

const (
	defaultMaskPageSize  = 1024
	defaultMaxMaskPages  = 16
	defaultMaxShapePages = 4
	defaultMaxColorPages = 8
	initAtlasPageSize    = 256
)

// AtlasPoolOptions configures a device-shared AtlasPool. Zero fields select
// defaults suitable for retained GPU text and CPU software fallback.
type AtlasPoolOptions struct {
	StagingOnly   bool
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
	mu   sync.RWMutex
	opts AtlasPoolOptions

	Mask, Shape, Color *atlas.PagedAtlas

	frame       atomic.Uint64
	glyphs      map[glyphKey]*atlasEntry
	blankGlyphs int
	places      map[placeKey]placement
	lastPlaceKey placeKey
	lastPlace   placement
	lastPlaceOK bool
	runs        map[runKey]*atlasEntry
	masks       map[uint64]*atlasEntry
	transient   map[uint64]GlyphImage
	recent      map[uint64]uint64
	transientUses uint64

	subpixel  bool
	rooms     int
	full      [3]bool
	want      [3]int
	wantSize  [3]image.Point
	failed    int
	outGlyphs map[glyphKey]struct{}
	outRuns   map[runKey]struct{}
	outMasks  map[uint64]struct{}
}

// NewAtlasPool creates a new multi-page atlas pool with opts.
func NewAtlasPool(opts AtlasPoolOptions) *AtlasPool {
	opts = resolvePoolOptions(opts)
	p := &AtlasPool{
		opts:      opts,
		glyphs:    map[glyphKey]*atlasEntry{},
		places:    map[placeKey]placement{},
		runs:      map[runKey]*atlasEntry{},
		masks:     map[uint64]*atlasEntry{},
		transient: map[uint64]GlyphImage{},
		recent:    map[uint64]uint64{},
	}
	p.frame.Store(1)
	p.initAtlases()
	return p
}

// Options returns the resolved configuration of p.
func (p *AtlasPool) Options() AtlasPoolOptions { return p.opts }

func (p *AtlasPool) initAtlases() {
	p.Mask = atlas.NewPaged(atlas.Options{
		BPP:         1,
		InitialSize: initAtlasPageSize,
		MaxPageSize: p.opts.MaxPageSize,
		MaxPages:    p.opts.MaxMaskPages,
		StagingOnly: p.opts.StagingOnly,
	})
	p.Shape = atlas.NewPaged(atlas.Options{
		BPP:         1,
		InitialSize: initAtlasPageSize,
		MaxPageSize: p.opts.MaxPageSize,
		MaxPages:    p.opts.MaxShapePages,
		StagingOnly: p.opts.StagingOnly,
	})
	p.Color = atlas.NewPaged(atlas.Options{
		BPP:           4,
		InitialSize:   initAtlasPageSize,
		MaxPageSize:   p.opts.MaxPageSize,
		MaxPages:      p.opts.MaxColorPages,
		LazyFirstPage: true,
		StagingOnly:   p.opts.StagingOnly,
	})
}

func (p *AtlasPool) atlasFor(kind int) *atlas.PagedAtlas {
	switch kind {
	case atlasShape:
		return p.Shape
	case atlasColor:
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
	p.lastPlaceOK = false
	clear(p.runs)
	clear(p.masks)
	clear(p.transient)
	clear(p.recent)
	p.forgetLeftOut()
	p.rooms = 0
}

func (p *AtlasPool) forgetLeftOut() {
	p.full, p.want = [3]bool{}, [3]int{}
	p.wantSize = [3]image.Point{}
	clear(p.outGlyphs)
	clear(p.outRuns)
	clear(p.outMasks)
}

func (p *AtlasPool) forgetLeftOutKind(kind int) {
	p.full[kind], p.want[kind] = false, 0
	p.wantSize[kind] = image.Point{}
	if kind == atlasShape {
		clear(p.outMasks)
		return
	}
	clear(p.outGlyphs)
	clear(p.outRuns)
}

func (p *AtlasPool) leftOut(kind, w, h int) {
	p.full[kind] = true
	p.want[kind] += (w + 1) * (h + 1)
	p.wantSize[kind].X = max(p.wantSize[kind].X, w+1)
	p.wantSize[kind].Y = max(p.wantSize[kind].Y, h+1)
	p.failed++
}

func (p *AtlasPool) deletePageEntriesLocked(kind int, page atlas.PageID) {
	if kind == atlasShape {
		for k, e := range p.masks {
			if e.Page == uint16(page) {
				delete(p.masks, k)
			}
		}
		return
	}
	color := kind == atlasColor
	for k, e := range p.glyphs {
		if e.OK && e.inColor() == color && e.Page == uint16(page) {
			delete(p.glyphs, k)
		}
	}
	for k, e := range p.runs {
		if e.inColor() == color && e.Page == uint16(page) {
			delete(p.runs, k)
		}
	}
}

func (p *AtlasPool) deleteGlyphEntriesLocked(color bool) {
	for k, e := range p.glyphs {
		if !color && !e.OK || e.OK && e.inColor() == color {
			delete(p.glyphs, k)
		}
	}
	for k, e := range p.runs {
		if e.inColor() == color {
			delete(p.runs, k)
		}
	}
}

func (p *AtlasPool) makeRoomKindLocked(kind int) {
	a := p.atlasFor(kind)
	if kind == atlasShape {
		clear(p.transient)
		a.ResetTransient()
	}
	size := p.wantSize[kind]
	madeRoom := false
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
		}
	}
	p.forgetLeftOutKind(kind)
}

func (p *AtlasPool) shrinkShapeAtlasLocked() bool {
	reclaimed := p.Shape.Shrink(1)
	if len(reclaimed) == 0 {
		return false
	}
	for _, id := range reclaimed {
		p.deletePageEntriesLocked(atlasShape, id)
	}
	clear(p.transient)
	clear(p.recent)
	p.forgetLeftOutKind(atlasShape)
	p.rooms = 0
	return true
}

func (p *AtlasPool) shrinkAtlasesLocked() bool {
	shrunk := p.shrinkShapeAtlasLocked()
	if rec := p.Mask.Shrink(1); len(rec) > 0 {
		for _, id := range rec {
			p.deletePageEntriesLocked(atlasMask, id)
		}
		p.forgetLeftOutKind(atlasMask)
		shrunk = true
	}
	if rec := p.Color.Shrink(0); len(rec) > 0 {
		for _, id := range rec {
			p.deletePageEntriesLocked(atlasColor, id)
		}
		p.forgetLeftOutKind(atlasColor)
		shrunk = true
	}
	if shrunk {
		p.rooms = 0
	}
	return shrunk
}
