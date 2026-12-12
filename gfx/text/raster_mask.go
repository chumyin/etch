package text

import (
	"github.com/ekesti/etch/internal/gfx/atlas"
	"github.com/ekesti/etch/internal/gfx/scene"
)

// mask returns a coverage mask cached under key in the shape atlas.
func (s *System) mask(key uint64, draw func() (w, h int, pix []byte)) glyphImg {
	return s.maskWithAsk(key, draw, true)
}

// tryMask is mask without asking for room on miss.
func (s *System) tryMask(key uint64, draw func() (w, h int, pix []byte)) glyphImg {
	return s.maskWithAsk(key, draw, false)
}

func markMaskOutLocked(p *atlasPool, key uint64, w, h int) {
	p.leftOut(scene.AtlasShape, w, h)
	if p.outMasks == nil {
		p.outMasks = map[uint64]struct{}{}
	}
	p.outMasks[key] = struct{}{}
}

func (s *System) maskWithAsk(key uint64, draw func() (w, h int, pix []byte), ask bool) glyphImg {
	if s == nil || s.pool == nil || s.closed.Load() {
		return glyphImg{}
	}
	s.pool.mu.Lock()
	defer s.pool.mu.Unlock()
	if s.closed.Load() {
		return glyphImg{}
	}
	p := s.pool
	frame := p.frame.Load()
	if e, ok := p.masks[key]; ok {
		touchEntry(p, e, frame)
		return e.glyphImg
	}
	if g, ok := p.transient[key]; ok {
		p.transientUses++
		return g
	}
	if _, out := p.outMasks[key]; out {
		return glyphImg{}
	}
	last, seen := p.recent[key]
	lasting := seen && last != frame
	seenAt := frame
	if lasting {
		seenAt--
	}
	w, h, pix := draw()
	if w <= 0 || h <= 0 {
		return glyphImg{}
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
			return glyphImg{}
		}
		markMaskOutLocked(p, key, w, h)
		return glyphImg{}
	}
	p.Shape.Put(slot, pix, w)
	p.atlasUploadBytes.Add(uint64(len(pix)))
	g := glyphImg{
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

// MaskRetained allocates a coverage mask directly in the lasting zone of shapeAtlas
// without waiting for two-frame transient promotion, for retained L1/L2 scenes.
func (s *System) maskRetained(key uint64, draw func() (w, h int, pix []byte)) glyphImg {
	return s.maskRetainedOrigin(key, func() (origin [2]float32, w, h int, pix []byte) {
		w, h, pix = draw()
		return [2]float32{}, w, h, pix
	})
}

// MaskRetainedOrigin allocates a coverage mask directly in shapeAtlas and
// retains its logical origin [Left, Top] inside the cached GlyphImage so callers
// never need to recompute bounds on cache hit.
func (s *System) maskRetainedOrigin(key uint64, draw func() (origin [2]float32, w, h int, pix []byte)) glyphImg {
	if s == nil || s.pool == nil || s.closed.Load() {
		return glyphImg{}
	}
	s.pool.mu.Lock()
	defer s.pool.mu.Unlock()
	if s.closed.Load() {
		return glyphImg{}
	}
	p := s.pool
	frame := p.frame.Load()
	if e, ok := p.masks[key]; ok {
		touchEntry(p, e, frame)
		return e.glyphImg
	}
	if _, out := p.outMasks[key]; out {
		return glyphImg{}
	}
	origin, w, h, pix := draw()
	if w <= 0 || h <= 0 || pix == nil {
		return glyphImg{}
	}
	slot, ok := p.Shape.Alloc(w, h, frame)
	if !ok {
		markMaskOutLocked(p, key, w, h)
		return glyphImg{}
	}
	p.Shape.Put(slot, pix, w)
	p.atlasUploadBytes.Add(uint64(len(pix)))
	g := glyphImg{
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

// Unkeep lets the masks cached under keys go as the atlas makes room for
// the frame being painted (MakeRoom), unless it draws them again first.
func (s *System) unkeep(keys []uint64) {
	if s == nil || s.pool == nil || s.closed.Load() {
		return
	}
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
