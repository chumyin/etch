package text

import (
	"math"
	"sync/atomic"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/scene"
)

// A Shade is how light the color of text is, from 0 (dark) to Shades-1
// (light). Core Text's font smoothing, which AppKit draws text with,
// emboldens glyphs more the lighter their color is, in four steps of its
// relative luminance: the glyphs of its fonts are rasterized for each.
type Shade uint8

// Shades is the number of shades of text.
const Shades = 4

// Thick is a shade beyond the others, for text drawn thicker: with Core
// Text's font smoothing at its strongest, whatever the text's color and
// the user's setting, as Ghostty's font-thicken draws it. Engines that do
// not thicken glyphs draw them as for other text.
const Thick Shade = Shades

// Flat is a shade beyond the others, for text drawn without font
// smoothing, whatever its color: thinner, as browsers draw text styled
// -webkit-font-smoothing: antialiased on macOS. Engines that do not
// smooth fonts draw it as other text.
const Flat Shade = Shades + 1

// shadeFor returns the shade that glyphs of f for text of shade are drawn
// for.
func (f *Font) shadeFor(shade Shade) Shade {
	switch {
	case shade == Thick && f.thickens:
		return Thick
	case !f.shaded:
		return 0
	case shade == Flat:
		return Flat
	}
	return min(shade, Shades-1)
}

// ShadeOf returns the shade of text of an sRGB color: its relative
// luminance rounded to a quarter, as Core Text rounds it, and at most 3/4.
func ShadeOf(r, g, b uint8) Shade {
	y := 0.2126*linear[r] + 0.7152*linear[g] + 0.0722*linear[b]
	return Shade(min(y*Shades+0.5, Shades-1))
}

// linear maps sRGB values to linear light.
var linear = func() (t [256]float32) {
	for i := range t {
		v := float64(i) / 255
		if v <= 0.04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+0.055)/1.055, 2.4)
		}
		t[i] = float32(v)
	}
	return t
}()

type glyphKey struct {
	face     glyphFaceKey
	font     *Font
	id       uint32
	scale    uint32 // pixels per DIP, in 1/256
	subX     uint8  // the position within a pixel, of placement.n
	shade    Shade
	subpixel bool
	// stroke is the width of a stroke of the glyph's outline in 1/16
	// pixels (StrokeGlyph), 0 for the glyph itself; shadow is 1 + the
	// standard deviation of the blur of its shadow in 1/16 pixels
	// (ShadowGlyph), 0 for none.
	stroke uint16
	shadow uint16
}

// placement is how the system's text stack places glyphs of a font at a
// scale horizontally: at n positions within a pixel, the nearest to their
// pen if round, else the one left of it.
type placement struct {
	n     int
	round bool
}

type placeKey struct {
	face     glyphFaceKey
	font     *Font
	scale    uint32
	subpixel bool
}

// GlyphImage is a rasterized glyph or shape mask stored in a paged atlas.
type GlyphImage struct {
	// Gen is the page generation when this entry was placed, allowing retained
	// GPU buffers to detect reclaimed pages in O(1).
	Gen uint64
	// Left and Top place the bitmap relative to the glyph's origin on the
	// baseline, in pixels: Top is usually negative.
	Left, Top float32
	// Page, X, Y, W, and H locate the bitmap inside its PagedAtlas page.
	Page       uint16
	X, Y, W, H uint16
	// OK is false for glyphs without pixels, such as spaces.
	OK bool
	// Colored marks emoji/color glyphs in ColorAtlas; Subpixel marks LCD
	// subpixel coverage masks in ColorAtlas.
	Colored, Subpixel bool
	// Thin marks glyphs of fonts too thin for standard antialiasing.
	Thin bool
	// Shape is true for vector/icon masks placed in ShapeAtlas.
	Shape bool
}

// AtlasKind returns the AtlasPool sheet containing g.
func (g GlyphImage) AtlasKind() scene.AtlasKind {
	if g.Shape {
		return scene.AtlasShape
	}
	if g.inColor() {
		return scene.AtlasColor
	}
	return scene.AtlasMask
}

// AtlasRef returns a lightweight handle identifying g's atlas page and generation.
func (g GlyphImage) AtlasRef() scene.AtlasRef {
	return scene.AtlasRef{
		Kind: g.AtlasKind(),
		Page: atlas.PageID(g.Page),
		Gen:  g.Gen,
	}
}

// PrimitiveFlags returns the scene.PrimitiveFlags matching g's sampling mode.
func (g GlyphImage) PrimitiveFlags() scene.PrimitiveFlags {
	var flags scene.PrimitiveFlags
	if g.Subpixel {
		flags |= scene.PrimFlagSubpixel
	}
	if g.Colored {
		flags |= scene.PrimFlagColored
	}
	return flags
}

// inColor reports whether the glyph is in the color atlas.
func (g GlyphImage) inColor() bool { return g.Colored || g.Subpixel }

// atlasEntry is a cached glyph or mask.
type atlasEntry struct {
	GlyphImage
	used atomic.Uint64 // the last frame that drew it
}

func newAtlasEntry(g GlyphImage, frame uint64) *atlasEntry {
	e := &atlasEntry{GlyphImage: g}
	e.used.Store(frame)
	return e
}

func touchEntry(p *AtlasPool, e *atlasEntry, frame uint64) {
	for {
		prev := e.used.Load()
		if prev == frame {
			return
		}
		if e.used.CompareAndSwap(prev, frame) {
			if e.OK {
				p.atlasForImage(e.GlyphImage).Touch(atlas.PageID(e.Page), frame)
			}
			return
		}
	}
}

// BeginFrame starts painting a frame: the masks drawn for the previous
// frame alone are forgotten. When s shares an AtlasPool, the pool owner steps
// pool-wide BeginFrame once per frame.
func (s *System) BeginFrame() {
	if !s.sharedPool {
		s.pool.BeginFrame()
	}
}

// TransientUses returns how many times Mask returned a mask drawn for the
// frame being painted alone, since the pool started.
func (s *System) TransientUses() uint64 {
	s.pool.mu.RLock()
	defer s.pool.mu.RUnlock()
	return s.pool.transientUses
}

// Full reports whether an atlas filled up during the frame being painted
// and left out glyphs or masks it draws. MakeRoom then makes room for them.
func (s *System) Full() bool {
	return s.pool.Full()
}

// MaskFull reports whether the glyph or shape coverage atlas left out a
// glyph or mask, as distinct from the color atlas.
func (s *System) MaskFull() bool {
	return s.pool.MaskFull()
}

// ShapeFull reports whether the shape atlas left out a mask during the
// frame being painted.
func (s *System) ShapeFull() bool {
	return s.pool.ShapeFull()
}

// MakeRoom reclaims cold unpinned pages or expands oversized shape pages in
// any atlas that filled up during the frame without disturbing pinned pages.
func (s *System) MakeRoom() {
	s.pool.MakeRoom()
}

// Glyph rasterizes glyph id of a font at scale pixels per DIP whose pen
// is x device pixels from the left, for text of a shade, placed as the
// system's text stack places glyphs: at one of the positions within a
// pixel it draws them at. Left is relative to the pixel x is in. Glyphs on
// opaque backgrounds may be subpixel ones, when the system's settings
// (TextParams) ask for subpixel antialiasing.
func (s *System) Glyph(f *Font, id uint32, scale, x float32, shade Shade, opaque bool) GlyphImage {
	return s.glyph(f, id, scale, x, shade, opaque, 0, 0, nil)
}

// StrokeGlyph returns the coverage mask of a stroke width device pixels
// wide along the outline of the glyph Glyph returns for the same
// arguments, centered on it and round at its corners, placed as that
// glyph is: a mask glyph, for color glyphs too, which strokes the edge of
// their pixels. Text stroked under its fill (CSS's paint-order: stroke
// fill) shows the half outside the glyph.
func (s *System) StrokeGlyph(f *Font, id uint32, scale, x float32, shade Shade, opaque bool, width float32) GlyphImage {
	w := min(max(width*16+0.5, 1), 128*16) // at most 128 pixels
	return s.glyph(f, id, scale, x, shade, opaque, uint16(w), 0, (*System).rasterizeStroke)
}

// ShadowGlyph returns the coverage mask of the glyph Glyph returns for the
// same arguments blurred by a Gaussian of standard deviation sigma device
// pixels, placed as that glyph is, wider by the blur: a mask glyph, for
// color glyphs too, of their pixels' alpha, which a text's shadow (CSS's
// text-shadow) paints in its color.
func (s *System) ShadowGlyph(f *Font, id uint32, scale, x float32, shade Shade, opaque bool, sigma float32) GlyphImage {
	b := min(max(sigma*16+0.5, 0), 64*16) // at most 64 pixels
	return s.glyph(f, id, scale, x, shade, opaque, 0, 1+uint16(b), (*System).rasterizeShadow)
}

// glyph returns the glyph of Glyph, or with stroke the mask of a stroke
// stroke/16 pixels wide along it, or with shadow the mask of it blurred
// by (shadow-1)/16 pixels, which derive rasterizes (StrokeGlyph,
// ShadowGlyph): apps that stroke and shadow no text do not link it.
// Lock acquires the atlas lock (and layout lock when the engine does not
// support concurrent rasterization) for batched Locked calls.
func (s *System) Lock() {
	eng := s.ensureEngine()
	layoutLocked := eng != nil && !s.concurrentRaster
	if layoutLocked {
		s.mu.Lock()
	}
	s.pool.mu.Lock()
	s.lockedLayout = layoutLocked
}

// Unlock releases the locks acquired with Lock.
func (s *System) Unlock() {
	layoutLocked := s.lockedLayout
	s.lockedLayout = false
	s.pool.mu.Unlock()
	if layoutLocked {
		s.mu.Unlock()
	}
}

// GlyphLocked is Glyph with lock already held by Lock.
func (s *System) GlyphLocked(f *Font, id uint32, scale, x float32, shade Shade, opaque bool) GlyphImage {
	if s.eng == nil || s.closed.Load() {
		return GlyphImage{}
	}
	return s.glyphLocked(s.eng, f, id, scale, x, shade, opaque, 0, 0, nil)
}

// GlyphRetained returns a translation-invariant glyph entry for retained GPU
// text layers, keyed by font, glyph ID, scale, font-smoothing shade, and
// subpixel mode (dx = 0).
func (s *System) GlyphRetained(f *Font, id uint32, scale float32, shade Shade, opaque bool) GlyphImage {
	if f == nil || s.closed.Load() {
		return GlyphImage{}
	}
	atomic.StoreUint64(&f.lastUsed, s.fontUseSeq.Add(1))
	p := s.pool
	sh := f.shadeFor(shade)
	subpixel := opaque && p.subpixel.Load()
	face, fallbackFont := fontCacheKey(f)
	key := glyphKey{face: face, font: fallbackFont, id: id, scale: uint32(scale*256 + 0.5), shade: sh, subpixel: subpixel}

	// Fast shared read path: zero write-lock contention on glyph cache hits.
	p.mu.RLock()
	if entry, ok := p.glyphs[key]; ok {
		touchEntry(p, entry, p.frame.Load())
		g := entry.GlyphImage
		p.mu.RUnlock()
		return g
	}
	if _, out := p.outGlyphs[key]; out {
		p.mu.RUnlock()
		return GlyphImage{}
	}
	p.mu.RUnlock()

	e := s.ensureEngine()
	if e == nil {
		return GlyphImage{}
	}
	if s.concurrentRaster {
		p.mu.Lock()
		if s.closed.Load() {
			p.mu.Unlock()
			return GlyphImage{}
		}
		img := s.glyphRetainedLocked(e, f, id, scale, shade, opaque)
		p.mu.Unlock()
		return img
	}

	s.mu.Lock()
	p.mu.Lock()
	if s.closed.Load() {
		p.mu.Unlock()
		s.mu.Unlock()
		return GlyphImage{}
	}
	img := s.glyphRetainedLocked(e, f, id, scale, shade, opaque)
	p.mu.Unlock()
	s.mu.Unlock()
	return img
}

// GlyphRetainedLocked is GlyphRetained with lock already held by Lock.
func (s *System) GlyphRetainedLocked(f *Font, id uint32, scale float32, shade Shade, opaque bool) GlyphImage {
	if s.eng == nil || s.closed.Load() {
		return GlyphImage{}
	}
	return s.glyphRetainedLocked(s.eng, f, id, scale, shade, opaque)
}

func (s *System) glyphRetainedLocked(eng engine, f *Font, id uint32, scale float32, shade Shade, opaque bool) GlyphImage {
	if f == nil {
		return GlyphImage{}
	}
	p := s.pool
	frame := p.frame.Load()
	sh := f.shadeFor(shade)
	subpixel := opaque && p.subpixel.Load()
	face, fallbackFont := fontCacheKey(f)
	key := glyphKey{face: face, font: fallbackFont, id: id, scale: uint32(scale*256 + 0.5), shade: sh, subpixel: subpixel}
	e, ok := p.glyphs[key]
	if !ok {
		if _, out := p.outGlyphs[key]; out {
			return GlyphImage{}
		}
		failed := p.failed
		g := s.rasterizeWith(eng, f, id, scale, 0, key.shade, key.subpixel)
		e = newAtlasEntry(g, frame)
		if p.failed == failed {
			if !g.OK && g.W == 0 {
				if p.blankGlyphs >= 2048 {
					for k, existing := range p.glyphs {
						if !existing.OK && existing.W == 0 {
							delete(p.glyphs, k)
						}
					}
					p.blankGlyphs = 0
				}
				p.blankGlyphs++
			}
			p.glyphs[key] = e
		} else {
			if p.outGlyphs == nil {
				p.outGlyphs = map[glyphKey]struct{}{}
			}
			p.outGlyphs[key] = struct{}{}
		}
	} else {
		touchEntry(p, e, frame)
	}
	return e.GlyphImage
}

func (s *System) glyph(f *Font, id uint32, scale, x float32, shade Shade, opaque bool, stroke, shadow uint16, derive func(s *System, f *Font, id uint32, scale, dx float32, shade Shade, amount float32) GlyphImage) GlyphImage {
	if f == nil || s.closed.Load() {
		return GlyphImage{}
	}
	atomic.StoreUint64(&f.lastUsed, s.fontUseSeq.Add(1))
	// Fast shared read path on glyph cache hits (zero write-lock contention).
	if stroke == 0 && shadow == 0 {
		s.pool.mu.RLock()
		p := s.pool
		frame := p.frame.Load()
		sh := f.shadeFor(shade)
		subpixel := opaque && p.subpixel.Load()
		if q, _, carry, known := s.placeCached(f, scale, subpixel, x); known {
			face, fallbackFont := fontCacheKey(f)
			key := glyphKey{face: face, font: fallbackFont, id: id, scale: uint32(scale*256 + 0.5), subX: uint8(q), shade: sh, subpixel: subpixel}
			if e, ok := p.glyphs[key]; ok {
				touchEntry(p, e, frame)
				g := e.GlyphImage
				g.Left += carry
				p.mu.RUnlock()
				return g
			}
			if _, out := p.outGlyphs[key]; out {
				p.mu.RUnlock()
				return GlyphImage{}
			}
		}
		p.mu.RUnlock()
	}

	eng := s.ensureEngine()
	if eng == nil {
		return GlyphImage{}
	}
	if s.concurrentRaster {
		s.pool.mu.Lock()
		img := s.glyphLocked(eng, f, id, scale, x, shade, opaque, stroke, shadow, derive)
		s.pool.mu.Unlock()
		return img
	}

	s.mu.Lock()
	s.pool.mu.Lock()
	img := s.glyphLocked(eng, f, id, scale, x, shade, opaque, stroke, shadow, derive)
	s.pool.mu.Unlock()
	s.mu.Unlock()
	return img
}

func (s *System) glyphLocked(eng engine, f *Font, id uint32, scale, x float32, shade Shade, opaque bool, stroke, shadow uint16, derive func(s *System, f *Font, id uint32, scale, dx float32, shade Shade, amount float32) GlyphImage) GlyphImage {
	if f == nil {
		return GlyphImage{}
	}
	p := s.pool
	frame := p.frame.Load()
	shade = f.shadeFor(shade)
	subpixel := opaque && p.subpixel.Load()
	q, n, carry := s.placeWith(eng, f, scale, subpixel, x)
	face, fallbackFont := fontCacheKey(f)
	key := glyphKey{face: face, font: fallbackFont, id: id, scale: uint32(scale*256 + 0.5), subX: uint8(q), shade: shade, subpixel: subpixel, stroke: stroke, shadow: shadow}
	e, ok := p.glyphs[key]
	if !ok {
		if _, out := p.outGlyphs[key]; out {
			return GlyphImage{}
		}
		failed := p.failed
		var g GlyphImage
		switch {
		case stroke > 0:
			g = derive(s, f, id, scale, float32(q)/float32(n), key.shade, float32(stroke)/16)
		case shadow > 0:
			g = derive(s, f, id, scale, float32(q)/float32(n), key.shade, float32(shadow-1)/16)
		default:
			g = s.rasterizeWith(eng, f, id, scale, float32(q)/float32(n), key.shade, key.subpixel)
		}
		e = newAtlasEntry(g, frame)
		if p.failed == failed { // not left out of a full atlas
			if !g.OK && g.W == 0 {
				if p.blankGlyphs >= 2048 {
					for k, existing := range p.glyphs {
						if !existing.OK && existing.W == 0 {
							delete(p.glyphs, k)
						}
					}
					p.blankGlyphs = 0
				}
				p.blankGlyphs++
			}
			p.glyphs[key] = e
		} else {
			if p.outGlyphs == nil {
				p.outGlyphs = map[glyphKey]struct{}{}
			}
			p.outGlyphs[key] = struct{}{}
		}
	} else {
		touchEntry(p, e, frame)
	}
	g := e.GlyphImage
	g.Left += carry
	return g
}

// Origin returns where Glyph puts the origin of a glyph of f whose pen is
// x device pixels from the left: at the position within a pixel the
// system's text stack draws it at.
func (s *System) Origin(f *Font, scale, x float32, opaque bool) float32 {
	if f == nil {
		return x
	}
	s.Lock()
	defer s.Unlock()
	q, n, carry := s.placeWith(s.eng, f, scale, opaque && s.pool.subpixel.Load(), x)
	return float32(math.Floor(float64(x))) + carry + float32(q)/float32(n)
}

func resolveSubpixelPos(pl placement, x float32) (q, n int, carry float32) {
	frac := float64(x) - math.Floor(float64(x))
	if pl.round {
		if q = int(math.Floor(frac*float64(pl.n) + 0.5)); q == pl.n {
			return 0, pl.n, 1
		}
		return q, pl.n, 0
	}
	return min(int(frac*float64(pl.n)), pl.n-1), pl.n, 0
}

func (s *System) placeCached(f *Font, scale float32, subpixel bool, x float32) (q, n int, carry float32, ok bool) {
	p := s.pool
	face, fallbackFont := fontCacheKey(f)
	pk := placeKey{face, fallbackFont, uint32(scale*256 + 0.5), subpixel}
	pl, ok := p.places[pk]
	if !ok {
		return 0, 1, 0, false
	}
	q, n, carry = resolveSubpixelPos(pl, x)
	return q, n, carry, true
}

// place returns where the system's text stack draws a glyph of f whose pen
// is at x: at position q of the n within a pixel, carry pixels right of
// the pixel x is in. Caller holds s.Lock().
func (s *System) place(f *Font, scale float32, subpixel bool, x float32) (q, n int, carry float32) {
	return s.placeWith(s.eng, f, scale, subpixel, x)
}

func (s *System) placeWith(eng engine, f *Font, scale float32, subpixel bool, x float32) (q, n int, carry float32) {
	p := s.pool
	face, fallbackFont := fontCacheKey(f)
	pk := placeKey{face, fallbackFont, uint32(scale*256 + 0.5), subpixel}
	pl, ok := p.places[pk]
	if !ok {
		pl.n, pl.round = eng.positions(f, scale, subpixel)
		pl.n = max(pl.n, 1)
		if len(p.places) >= 4096 {
			clear(p.places)
		}
		p.places[pk] = pl
	}
	return resolveSubpixelPos(pl, x)
}

// Baseline returns where the system's text stack draws a baseline that is
// y device pixels from the top: on a whole pixel.
func (s *System) Baseline(y float32) float32 {
	return s.ensureEngine().baseline(y)
}

// BaselineLocked is Baseline with lock already held by Lock.
func (s *System) BaselineLocked(y float32) float32 {
	return s.eng.baseline(y)
}

func (s *System) rasterizeWith(eng engine, f *Font, id uint32, scale, dx float32, shade Shade, subpixel bool) GlyphImage {
	b := eng.glyph(f, id, scale, dx, shade, subpixel)
	if b.w <= 0 || b.h <= 0 || b.w > 2048 || b.h > 2048 {
		return GlyphImage{}
	}
	kind := scene.AtlasMask
	if b.color || b.subpixel {
		kind = scene.AtlasColor
	}
	slot, ok := s.alloc(kind, b.w, b.h)
	if !ok {
		return GlyphImage{}
	}
	a := s.pool.atlasFor(kind)
	if kind == scene.AtlasColor {
		a.Put(slot, b.pix, 4*b.w)
	} else {
		a.Put(slot, b.pix, b.w)
	}
	return GlyphImage{
		OK: true, Colored: b.color, Subpixel: b.subpixel, Thin: f.thin && !b.color,
		Page: uint16(slot.Page), X: slot.X, Y: slot.Y, W: slot.W, H: slot.H,
		Left: float32(b.left), Top: float32(b.top), Gen: slot.Gen,
	}
}

// rasterizeStroke puts the mask of a stroke width pixels wide along the
// outline of a glyph into the mask atlas (StrokeGlyph).
func (s *System) rasterizeStroke(f *Font, id uint32, scale, dx float32, shade Shade, width float32) GlyphImage {
	b := s.eng.glyph(f, id, scale, dx, shade, false)
	if b.w <= 0 || b.h <= 0 || b.w > 2048 || b.h > 2048 {
		return GlyphImage{}
	}
	b = strokeBitmap(b, width/2)
	if b.w > 2048 || b.h > 2048 {
		return GlyphImage{}
	}
	slot, ok := s.alloc(scene.AtlasMask, b.w, b.h)
	if !ok {
		return GlyphImage{}
	}
	s.pool.Mask.Put(slot, b.pix, b.w)
	return GlyphImage{
		OK:   true,
		Page: uint16(slot.Page), X: slot.X, Y: slot.Y, W: slot.W, H: slot.H,
		Left: float32(b.left), Top: float32(b.top), Gen: slot.Gen,
	}
}

// rasterizeShadow puts the mask of a glyph blurred by sigma pixels into
// the mask atlas (ShadowGlyph).
func (s *System) rasterizeShadow(f *Font, id uint32, scale, dx float32, shade Shade, sigma float32) GlyphImage {
	b := s.eng.glyph(f, id, scale, dx, shade, false)
	if b.w <= 0 || b.h <= 0 || b.w > 2048 || b.h > 2048 {
		return GlyphImage{}
	}
	b = blurBitmap(b, sigma)
	if b.w > 2048 || b.h > 2048 {
		return GlyphImage{}
	}
	slot, ok := s.alloc(scene.AtlasMask, b.w, b.h)
	if !ok {
		return GlyphImage{}
	}
	s.pool.Mask.Put(slot, b.pix, b.w)
	return GlyphImage{
		OK:   true,
		Page: uint16(slot.Page), X: slot.X, Y: slot.Y, W: slot.W, H: slot.H,
		Left: float32(b.left), Top: float32(b.top), Gen: slot.Gen,
	}
}

// TextParams returns how renderers correct the coverage of glyphs, as
// the system's settings say, for the frame being painted, and has glyphs
// on opaque backgrounds take subpixel antialiasing if they ask for it.
func (s *System) TextParams() TextParams {
	s.Lock()
	defer s.Unlock()
	p, subpixel := s.eng.textParams()
	s.pool.subpixel.Store(subpixel)
	return p
}

// alloc finds lasting room in an atlas, or records that it is full. s.pool.mu is held.
func (s *System) alloc(kind scene.AtlasKind, w, h int) (atlas.Slot, bool) {
	p := s.pool
	a := p.atlasFor(kind)
	if slot, ok := a.Alloc(w, h, p.frame.Load()); ok {
		return slot, true
	}
	p.leftOut(kind, w, h)
	return atlas.Slot{}, false
}

// Mask returns a coverage mask cached under key in the shape atlas.
func (s *System) Mask(key uint64, draw func() (w, h int, pix []byte)) GlyphImage {
	return s.mask(key, draw, true)
}

// TryMask is Mask without asking for room on miss.
func (s *System) TryMask(key uint64, draw func() (w, h int, pix []byte)) GlyphImage {
	return s.mask(key, draw, false)
}

func (s *System) mask(key uint64, draw func() (w, h int, pix []byte), ask bool) GlyphImage {
	s.pool.mu.Lock()
	defer s.pool.mu.Unlock()
	p := s.pool
	frame := p.frame.Load()
	if e, ok := p.masks[key]; ok {
		if e.used.Load() != frame {
			e.used.Store(frame)
			p.Shape.Touch(atlas.PageID(e.Page), frame)
		}
		return e.GlyphImage
	}
	if g, ok := p.transient[key]; ok {
		p.transientUses++
		return g
	}
	if _, out := p.outMasks[key]; out {
		return GlyphImage{}
	}
	last, seen := p.recent[key]
	lasting := seen && last != frame
	seenAt := frame
	if lasting {
		seenAt--
	}
	w, h, pix := draw()
	if w <= 0 || h <= 0 {
		return GlyphImage{}
	}
	var slot atlas.Slot
	var ok bool
	if pix != nil {
		if lasting {
			slot, ok = p.Shape.Alloc(w, h, frame)
			if !ok && p.rooms > 0 {
				slot, ok = p.Shape.AllocTransient(w, h)
				if ok {
					lasting = false
				}
			}
		} else {
			slot, ok = p.Shape.AllocTransient(w, h)
		}
	}
	if !ok {
		p.recent[key] = seenAt
		if !ask {
			return GlyphImage{}
		}
		p.leftOut(scene.AtlasShape, w, h)
		if p.outMasks == nil {
			p.outMasks = map[uint64]struct{}{}
		}
		p.outMasks[key] = struct{}{}
		return GlyphImage{}
	}
	p.Shape.Put(slot, pix, w)
	g := GlyphImage{
		OK: true, Shape: true,
		Page: uint16(slot.Page), X: slot.X, Y: slot.Y, W: slot.W, H: slot.H,
		Gen: slot.Gen,
	}
	if lasting {
		delete(p.recent, key)
		p.masks[key] = newAtlasEntry(g, frame)
	} else {
		p.transient[key] = g
		p.recent[key] = seenAt
		p.transientUses++
	}
	return g
}

// MaskRetained allocates a coverage mask directly in the lasting zone of ShapeAtlas
// without waiting for two-frame transient promotion, for retained L1/L2 scenes.
func (s *System) MaskRetained(key uint64, draw func() (w, h int, pix []byte)) GlyphImage {
	return s.MaskRetainedOrigin(key, func() (origin [2]float32, w, h int, pix []byte) {
		w, h, pix = draw()
		return [2]float32{}, w, h, pix
	})
}

// MaskRetainedOrigin allocates a coverage mask directly in ShapeAtlas and
// retains its logical origin [Left, Top] inside the cached GlyphImage so callers
// never need to recompute bounds on cache hit.
func (s *System) MaskRetainedOrigin(key uint64, draw func() (origin [2]float32, w, h int, pix []byte)) GlyphImage {
	s.pool.mu.Lock()
	defer s.pool.mu.Unlock()
	p := s.pool
	frame := p.frame.Load()
	if e, ok := p.masks[key]; ok {
		if e.used.Load() != frame {
			e.used.Store(frame)
			p.Shape.Touch(atlas.PageID(e.Page), frame)
		}
		return e.GlyphImage
	}
	if _, out := p.outMasks[key]; out {
		return GlyphImage{}
	}
	origin, w, h, pix := draw()
	if w <= 0 || h <= 0 || pix == nil {
		return GlyphImage{}
	}
	slot, ok := p.Shape.Alloc(w, h, frame)
	if !ok {
		p.leftOut(scene.AtlasShape, w, h)
		if p.outMasks == nil {
			p.outMasks = map[uint64]struct{}{}
		}
		p.outMasks[key] = struct{}{}
		return GlyphImage{}
	}
	p.Shape.Put(slot, pix, w)
	g := GlyphImage{
		OK: true, Shape: true,
		Left: origin[0], Top: origin[1],
		Page: uint16(slot.Page), X: slot.X, Y: slot.Y, W: slot.W, H: slot.H,
		Gen: slot.Gen,
	}
	delete(p.recent, key)
	delete(p.transient, key)
	p.masks[key] = newAtlasEntry(g, frame)
	return g
}

// ColorSpan overrides glyph color inside rune range [Start, End) with Param (or InlineRGBA when Param == 0).
type ColorSpan struct {
	Start      int
	End        int
	Param      scene.ParamID
	InlineRGBA uint32
}

// ResolveColorAt returns the (param, inlineRGBA) applying to cluster across sorted spans,
// advancing cursorPtr monotonically when glyphs progress forward in cluster order.
func ResolveColorAt(spans []ColorSpan, cluster int, defaultParam scene.ParamID, defaultRGBA uint32, cursorPtr *int) (scene.ParamID, uint32) {
	if len(spans) == 0 {
		return defaultParam, defaultRGBA
	}
	si := 0
	if cursorPtr != nil {
		si = *cursorPtr
	}
	if si < 0 {
		si = 0
	} else if si >= len(spans) {
		si = len(spans) - 1
	}
	if spans[si].Start > cluster {
		// Fallback to binary search on RTL / out-of-order clusters.
		lo, hi := 0, si
		for lo < hi {
			mid := lo + (hi-lo)/2
			if spans[mid].End <= cluster {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		si = lo
	} else {
		for si < len(spans) && spans[si].End <= cluster {
			si++
		}
	}
	if cursorPtr != nil {
		*cursorPtr = si
	}
	if si < len(spans) && cluster >= spans[si].Start && cluster < spans[si].End {
		return spans[si].Param, spans[si].InlineRGBA
	}
	return defaultParam, defaultRGBA
}

// AppendLinePrimitives appends retained scene.Primitive glyph quads for line li
// of l in layout-local DIPs at scale pixels per DIP. When colorParam is 0,
// inlineRGBA sets PrimFlagInlineColor.
func (s *System) AppendLinePrimitives(dst []scene.Primitive, l *Layout, li int, layerID scene.LayerID, colorParam scene.ParamID, inlineRGBA uint32, scale float32, shade Shade, opaque bool) []scene.Primitive {
	return s.AppendLinePrimitivesSpanned(dst, l, li, layerID, colorParam, inlineRGBA, nil, scale, shade, opaque)
}

// AppendLinePrimitivesSpanned appends retained glyph quads for line li, resolving
// per-cluster colors from sorted spans in one RLock pass per line.
func (s *System) AppendLinePrimitivesSpanned(dst []scene.Primitive, l *Layout, li int, layerID scene.LayerID, defaultParam scene.ParamID, defaultRGBA uint32, spans []ColorSpan, scale float32, shade Shade, opaque bool) []scene.Primitive {
	if l == nil || li < 0 || li >= len(l.Lines) || scale <= 0 || s.closed.Load() {
		return dst
	}
	line := &l.Lines[li]
	if len(line.Glyphs) == 0 {
		return dst
	}
	invScale := 1 / scale
	scaledQ := uint32(scale*256 + 0.5)
	p := s.pool
	subpixelAllowed := opaque && p.subpixel.Load()

	// Pre-narrow sorted spans to [line.Start, line.End).
	if len(spans) > 0 {
		lo, hi := 0, len(spans)
		for lo < hi {
			mid := lo + (hi-lo)/2
			if spans[mid].End <= line.Start {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		spans = spans[lo:]
		lo, hi = 0, len(spans)
		for lo < hi {
			mid := lo + (hi-lo)/2
			if spans[mid].Start < line.End {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		spans = spans[:lo]
	}
	spanCursor := 0

	var (
		lastFont     *Font
		face         glyphFaceKey
		fallbackFont *Font
		sh           Shade
		subpixel     bool
	)

	p.mu.RLock()
	rlocked := true
	frame := p.frame.Load()
	for i := range line.Glyphs {
		gl := &line.Glyphs[i]
		f := gl.Font
		if f == nil || gl.Object {
			continue
		}
		if f != lastFont {
			lastFont = f
			atomic.StoreUint64(&f.lastUsed, s.fontUseSeq.Add(1))
			sh = f.shadeFor(shade)
			subpixel = subpixelAllowed
			face, fallbackFont = fontCacheKey(f)
		}
		key := glyphKey{face: face, font: fallbackFont, id: gl.ID, scale: scaledQ, shade: sh, subpixel: subpixel}
		var img GlyphImage
		if entry, ok := p.glyphs[key]; ok {
			touchEntry(p, entry, frame)
			img = entry.GlyphImage
		} else if _, out := p.outGlyphs[key]; !out {
			p.mu.RUnlock()
			rlocked = false
			img = s.GlyphRetained(f, gl.ID, scale, shade, opaque)
			p.mu.RLock()
			rlocked = true
			frame = p.frame.Load()
		}
		if !img.OK {
			continue
		}
		cParam, cRGBA := defaultParam, defaultRGBA
		if len(spans) > 0 {
			cParam, cRGBA = ResolveColorAt(spans, line.GlyphCluster(*gl), defaultParam, defaultRGBA, &spanCursor)
		}
		dst = appendRetainedGlyphPrimitive(dst, img, gl.X, line.GlyphY(*gl), invScale, layerID, cParam, cRGBA)
	}
	if rlocked {
		p.mu.RUnlock()
	}
	return dst
}

func appendRetainedGlyphPrimitive(dst []scene.Primitive, img GlyphImage, x, y, invScale float32, layerID scene.LayerID, colorParam scene.ParamID, inlineRGBA uint32) []scene.Primitive {
	flags := img.PrimitiveFlags() | scene.PrimFlagSnapText
	if colorParam == 0 {
		flags |= scene.PrimFlagInlineColor
	}
	pr := scene.GlyphPrimitive(
		layerID,
		img.AtlasKind(),
		img.Page,
		x+img.Left*invScale, y+img.Top*invScale,
		float32(img.W)*invScale, float32(img.H)*invScale,
		float32(img.X), float32(img.Y), float32(img.W), float32(img.H),
		flags,
		colorParam,
	)
	pr.InlineColor = inlineRGBA
	return append(dst, pr)
}

// Unkeep lets the masks cached under keys go as the atlas makes room for
// the frame being painted (MakeRoom), unless it draws them again first.
func (s *System) Unkeep(keys []uint64) {
	s.pool.mu.Lock()
	defer s.pool.mu.Unlock()
	p := s.pool
	frame := p.frame.Load()
	for _, k := range keys {
		if e, ok := p.masks[k]; ok && e.used.Load() == frame {
			e.used.Store(0)
			p.recent[k] = frame - 1
		}
	}
}

// GlyphBitmap rasterizes a glyph of f for drawing on the CPU, as the text
// of SVG documents is drawn, and keeps it nowhere: at scale pixels per
// DIP, its origin dx pixels right of the left edge of a pixel (0 ≤ dx <
// 1), unshaded, or with stroke > 0 the stroke of its outline stroke
// pixels wide (StrokeGlyph). It returns w×h bytes of coverage, color
// glyphs' alpha, placed left and top pixels from the glyph's origin.
func (s *System) GlyphBitmap(f *Font, id uint32, scale, dx, stroke float32) (left, top, w, h int, pix []byte) {
	if f == nil {
		return
	}
	s.Lock()
	defer s.Unlock()
	b := s.eng.glyph(f, id, scale, dx, f.shadeFor(Flat), false)
	if b.w <= 0 || b.h <= 0 || b.w > 2048 || b.h > 2048 {
		return
	}
	if stroke > 0 {
		b = strokeBitmap(b, min(stroke, 128)/2)
		return b.left, b.top, b.w, b.h, b.pix
	}
	// A copy: engines may draw the next glyph into the same memory.
	cov := make([]byte, b.w*b.h)
	for i := range cov {
		switch {
		case b.color:
			cov[i] = b.pix[4*i+3]
		case b.subpixel:
			cov[i] = max(b.pix[4*i], b.pix[4*i+1], b.pix[4*i+2])
		default:
			cov[i] = b.pix[i]
		}
	}
	return b.left, b.top, b.w, b.h, cov
}
