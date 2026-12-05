package engine

import (
	"image"
	"math"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/probe"
)

const (
	damageFlashCap = 16
	damageFlashTTL = 260 * time.Millisecond
)

type damageFlash struct {
	rect image.Rectangle
	born time.Duration
	full bool
}

type probeOverlay struct {
	layer         scene.LayerID
	chunk         scene.ChunkID
	activePrims   uint32
	lastMode      probe.OverlayMode
	lastDebugVer  uint64
	prims         []scene.Primitive
	dmgScratch    []image.Rectangle
	flashes       [damageFlashCap]damageFlash
	flashCount    int
	lastFlashStep time.Duration
	attrs         []probe.ScopeAttribution
	hitBoundsBuf  []geom.RectF
	debugBuf      []DebugRect
}

func (o *probeOverlay) active() bool { return o != nil && o.chunk != 0 }

func (o *probeOverlay) primCount() uint32 {
	if o == nil || o.chunk == 0 {
		return 0
	}
	return o.activePrims
}

func (o *probeOverlay) free(sc *scene.Scene) bool {
	changed := false
	if sc != nil {
		if o.chunk != 0 {
			sc.FreeChunk(o.chunk)
			o.chunk = 0
			changed = true
		}
		if o.layer != 0 {
			sc.SetOverlayLayer(0)
			sc.Layers().Free(o.layer)
			o.layer = 0
			changed = true
		}
	}
	o.activePrims = 0
	o.lastMode = probe.OverlayOff
	o.lastDebugVer = 0
	o.dmgScratch = o.dmgScratch[:0]
	o.flashCount = 0
	o.lastFlashStep = 0
	o.hitBoundsBuf = o.hitBoundsBuf[:0]
	o.debugBuf = o.debugBuf[:0]
	return changed
}

func (o *probeOverlay) pruneExpiredFlashes(now time.Duration) {
	dst := 0
	for i := 0; i < o.flashCount; i++ {
		if now-o.flashes[i].born < damageFlashTTL {
			o.flashes[dst] = o.flashes[i]
			dst++
		}
	}
	o.flashCount = dst
}

func (o *probeOverlay) pushFlash(r image.Rectangle, full bool, now time.Duration) {
	for i := 0; i < o.flashCount; i++ {
		if o.flashes[i].full == full && o.flashes[i].rect == r {
			o.flashes[i].born = now
			return
		}
	}
	if o.flashCount < damageFlashCap {
		o.flashes[o.flashCount] = damageFlash{rect: r, born: now, full: full}
		o.flashCount++
		return
	}
	oldestIdx := 0
	for i := 1; i < o.flashCount; i++ {
		if o.flashes[i].born < o.flashes[oldestIdx].born {
			oldestIdx = i
		}
	}
	o.flashes[oldestIdx] = damageFlash{rect: r, born: now, full: full}
}

func (o *probeOverlay) syncBeforeFrame(s *Surface, dirty content.DirtyScope, motionActive bool, now time.Duration) (changed, fading bool) {
	if s == nil || s.rt == nil || s.rt.Probe == nil || s.sc == nil {
		return false, false
	}
	mode := s.rt.Probe.Overlay()
	var debugVer uint64
	o.debugBuf = o.debugBuf[:0]
	if s.dev != nil {
		o.debugBuf, debugVer = s.dev.copyDebugRects(o.debugBuf)
	}
	if mode == probe.OverlayOff && len(o.debugBuf) == 0 {
		return o.free(s.sc), false
	}

	showDamage := mode == probe.OverlayDamage || mode == probe.OverlayAll
	showClips := mode == probe.OverlayClipTiers || mode == probe.OverlayAll
	showRebuilds := mode == probe.OverlayRebuildHotspots || mode == probe.OverlayAll
	showHits := mode == probe.OverlayHits || mode == probe.OverlayAll

	if showDamage {
		o.pruneExpiredFlashes(now)
		fading = o.flashCount > 0
	} else {
		o.flashCount = 0
	}

	// Only rebuild overlay geometry when overlay state, active flash fade, debug rects, or scene content changed.
	flashTick := fading && now != o.lastFlashStep
	if o.chunk != 0 && o.lastMode == mode && o.lastDebugVer == debugVer && dirty == 0 && !motionActive && !flashTick && !(o.flashCount == 0 && o.lastFlashStep != 0) {
		return false, fading
	}
	o.lastMode = mode
	o.lastDebugVer = debugVer
	if fading {
		o.lastFlashStep = now
	} else {
		o.lastFlashStep = 0
	}

	if o.layer == 0 {
		lid, ok := s.sc.Layers().Alloc(scene.LayerDesc{
			Parent:  0,
			Flags:   scene.LayerVisible,
			ZOrder:  1 << 20,
			Opacity: 1,
		})
		if !ok {
			return false, fading
		}
		o.layer = lid
		s.sc.SetOverlayLayer(lid)
	}

	scale := maxFloat32(s.scale, 1)
	invScale := 1 / scale
	vp := s.DIPViewport()
	o.prims = o.prims[:0]

	if showDamage {
		for i := 0; i < o.flashCount; i++ {
			fl := o.flashes[i]
			age := now - fl.born
			if age < 0 {
				age = 0
			}
			rem := 1.0 - float32(age)/float32(damageFlashTTL)
			if rem <= 0 {
				continue
			}
			// Smooth quadratic ease-out fade keeps scrolling calm and non-strobing.
			alphaFrac := rem * rem
			if fl.full {
				if vp.W > 0 && vp.H > 0 {
					a := uint8(clamp01(alphaFrac) * 200)
					o.prims = append(o.prims, scene.InlineRectPrimitive(o.layer, 4, 4, min(float32(vp.W)-8, 44), 6, [4]float32{2, 2, 2, 2}, 0, packPremulRGBA8(245, 158, 11, a)))
				}
				continue
			}
			x := float32(fl.rect.Min.X) * invScale
			y := float32(fl.rect.Min.Y) * invScale
			w := float32(fl.rect.Dx()) * invScale
			h := float32(fl.rect.Dy()) * invScale
			if w > 0 && h > 0 {
				fillA := uint8(clamp01(alphaFrac) * 18)
				edgeA := uint8(clamp01(alphaFrac) * 175)
				o.appendOutline(x, y, w, h, 1, packPremulRGBA8(245, 158, 11, fillA), packPremulRGBA8(245, 158, 11, edgeA))
			}
		}
	}

	if showClips {
		o.appendClipTierOutlines(s.sc)
	}

	if showRebuilds && vp.W > 0 {
		var barCol uint32
		switch {
		case dirty&content.DirtyTree != 0:
			barCol = packPremulRGBA8(244, 67, 54, 215)
		case dirty&content.DirtyLayout != 0:
			barCol = packPremulRGBA8(250, 204, 21, 215)
		default:
			barCol = packPremulRGBA8(74, 222, 128, 215)
		}
		barW := min(float32(vp.W), 64)
		o.prims = append(o.prims, scene.InlineRectPrimitive(o.layer, float32(vp.W)-barW-4, 4, barW, 5, [4]float32{2, 2, 2, 2}, 0, barCol))

		o.attrs = s.rt.Probe.RecentAttributions(o.attrs[:0])
		if len(o.attrs) > 0 {
			start := max(len(o.attrs)-6, 0)
			bx := float32(vp.W) - 4
			for k := len(o.attrs) - 1; k >= start; k-- {
				bx -= 10
				if bx < 4 {
					break
				}
				var dotCol uint32
				if o.attrs[k].Reason == probe.ReasonRootFallback {
					dotCol = packPremulRGBA8(244, 67, 54, 220)
				} else {
					dotCol = packPremulRGBA8(56, 189, 248, 220)
				}
				o.prims = append(o.prims, scene.InlineRectPrimitive(o.layer, bx, 12, 8, 4, [4]float32{}, 0, dotCol))
			}
		}
	}

	if showHits && s.hitIndex != nil {
		o.hitBoundsBuf = s.hitIndex.AppendLiveRegionBounds(o.hitBoundsBuf[:0], s.sc)
		fillCol := packPremulRGBA8(34, 211, 238, 10)
		edgeCol := packPremulRGBA8(34, 211, 238, 165)
		for _, r := range o.hitBoundsBuf {
			o.appendOutline(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 1, fillCol, edgeCol)
		}
	}

	if len(o.debugBuf) > 0 {
		// DebugRect.Color and FillColor must be premultiplied scene.PackRGBA8 (0xAABBGGRR).
		for _, dr := range o.debugBuf {
			edge := dr.Color
			if edge == 0 {
				edge = packPremulRGBA8(99, 102, 241, 165)
			}
			fill := dr.FillColor
			stroke := dr.Stroke
			if stroke <= 0 {
				stroke = 1
			}
			o.appendOutline(float32(dr.Rect.X), float32(dr.Rect.Y), float32(dr.Rect.W), float32(dr.Rect.H), stroke, fill, edge)
		}
	}

	if o.chunk == 0 {
		o.chunk = s.sc.AllocChunk(o.layer, 1<<20, o.prims)
		if o.chunk != 0 {
			o.activePrims = uint32(len(o.prims))
		} else {
			o.activePrims = 0
		}
		return o.chunk != 0, fading
	}
	if !s.sc.UpdateChunk(o.chunk, o.prims) {
		o.chunk = s.sc.AllocChunk(o.layer, 1<<20, o.prims)
	}
	if o.chunk != 0 {
		o.activePrims = uint32(len(o.prims))
	} else {
		o.activePrims = 0
	}
	return true, fading
}

func (o *probeOverlay) appendClipTierOutlines(sc *scene.Scene) {
	plan := sc.LastPlan()
	if plan == nil {
		return
	}
	for i := range plan.Layers {
		if scene.LayerID(i) == o.layer {
			continue
		}
		lg := &plan.Layers[i]
		if !lg.Visible() || lg.Opacity <= 0 {
			continue
		}
		if !lg.HasClipChain() && (lg.ClipBounds[2] <= 0 || lg.ClipBounds[3] <= 0) {
			continue
		}
		tier := lg.ClipTier()
		if tier == scene.ClipNone {
			continue
		}
		x, y, w, h := lg.ClipBounds[0], lg.ClipBounds[1], lg.ClipBounds[2], lg.ClipBounds[3]
		if !(w > 0 && h > 0) {
			continue
		}
		var fillCol, edgeCol uint32
		switch tier {
		case scene.ClipScissor:
			fillCol = packPremulRGBA8(76, 217, 100, 14)
			edgeCol = packPremulRGBA8(76, 217, 100, 170)
		case scene.ClipRoundedSDF:
			fillCol = packPremulRGBA8(0, 188, 212, 14)
			edgeCol = packPremulRGBA8(0, 188, 212, 170)
		case scene.ClipStencil:
			fillCol = packPremulRGBA8(255, 152, 0, 14)
			edgeCol = packPremulRGBA8(255, 152, 0, 170)
		case scene.ClipA8Mask:
			fillCol = packPremulRGBA8(224, 64, 251, 14)
			edgeCol = packPremulRGBA8(224, 64, 251, 170)
		}
		o.appendOutline(x, y, w, h, 1, fillCol, edgeCol)
	}
}

func (o *probeOverlay) recordDamage(s *Surface, dirty content.DirtyScope, motionActive bool, now time.Duration) {
	if s == nil || s.rt == nil || s.rt.Probe == nil || s.sc == nil {
		return
	}
	mode := s.rt.Probe.Overlay()
	if mode != probe.OverlayDamage && mode != probe.OverlayAll {
		return
	}
	var full bool
	o.dmgScratch, full = s.sc.LastAppDamageRects(o.dmgScratch[:0])
	if full {
		o.pushFlash(image.Rectangle{}, true, now)
		return
	}
	if len(o.dmgScratch) > 0 && (dirty != 0 || motionActive) {
		for _, r := range o.dmgScratch {
			if !r.Empty() {
				o.pushFlash(r, false, now)
			}
		}
	}
}

func (o *probeOverlay) appendOutline(x, y, w, h, stroke float32, fillRGBA, edgeRGBA uint32) {
	if !(w > 0 && h > 0) || math.IsNaN(float64(x)) || math.IsNaN(float64(y)) {
		return
	}
	if fillRGBA != 0 {
		o.prims = append(o.prims, scene.InlineRectPrimitive(o.layer, x, y, w, h, [4]float32{}, 0, fillRGBA))
	}
	t := min(stroke, min(w, h)*0.5)
	if t <= 0 {
		return
	}
	o.prims = append(o.prims,
		scene.InlineRectPrimitive(o.layer, x, y, w, t, [4]float32{}, 0, edgeRGBA),
		scene.InlineRectPrimitive(o.layer, x, y+h-t, w, t, [4]float32{}, 0, edgeRGBA),
		scene.InlineRectPrimitive(o.layer, x, y+t, t, max(h-2*t, 0), [4]float32{}, 0, edgeRGBA),
		scene.InlineRectPrimitive(o.layer, x+w-t, y+t, t, max(h-2*t, 0), [4]float32{}, 0, edgeRGBA),
	)
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func packPremulRGBA8(r, g, b, a uint8) uint32 {
	if a == 255 {
		return scene.PackRGBA8(r, g, b, 255)
	}
	if a == 0 {
		return 0
	}
	pr := uint8((uint16(r)*uint16(a) + 127) / 255)
	pg := uint8((uint16(g)*uint16(a) + 127) / 255)
	pb := uint8((uint16(b)*uint16(a) + 127) / 255)
	return scene.PackRGBA8(pr, pg, pb, a)
}
