package engine

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/probe"
)

type probeOverlay struct {
	layer        scene.LayerID
	chunk        scene.ChunkID
	activePrims  uint32
	lastMode     probe.OverlayMode
	lastDebugVer uint64
	prims        []scene.Primitive
	lastDmg      []image.Rectangle
	lastFull     bool
	attrs        []probe.ScopeAttribution
	hitBoundsBuf []geom.RectF
	debugBuf     []DebugRect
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
			sc.Layers().Free(o.layer)
			o.layer = 0
			changed = true
		}
	}
	o.activePrims = 0
	o.lastMode = probe.OverlayOff
	o.lastDebugVer = 0
	o.lastDmg = o.lastDmg[:0]
	o.lastFull = false
	o.hitBoundsBuf = o.hitBoundsBuf[:0]
	o.debugBuf = o.debugBuf[:0]
	return changed
}

func (o *probeOverlay) syncBeforeFrame(s *Surface, dirty content.DirtyScope, motionActive bool) (changed bool) {
	if s == nil || s.rt == nil || s.rt.Probe == nil || s.sc == nil {
		return false
	}
	mode := s.rt.Probe.Overlay()
	var debugVer uint64
	o.debugBuf = o.debugBuf[:0]
	if s.dev != nil {
		o.debugBuf, debugVer = s.dev.copyDebugRects(o.debugBuf)
	}
	if mode == probe.OverlayOff && len(o.debugBuf) == 0 {
		return o.free(s.sc)
	}

	// Only rebuild overlay geometry when overlay state, debug rects, or scene content changed.
	if o.chunk != 0 && o.lastMode == mode && o.lastDebugVer == debugVer && dirty == 0 && !motionActive {
		return false
	}
	o.lastMode = mode
	o.lastDebugVer = debugVer

	if o.layer == 0 {
		lid, ok := s.sc.Layers().Alloc(scene.LayerDesc{
			Parent:  0,
			Flags:   scene.LayerVisible,
			ZOrder:  1 << 20,
			Opacity: 1,
		})
		if !ok {
			return false
		}
		o.layer = lid
	}

	scale := maxFloat32(s.scale, 1)
	invScale := 1 / scale
	vp := s.DIPViewport()
	o.prims = o.prims[:0]

	showDamage := mode == probe.OverlayDamage || mode == probe.OverlayAll
	showClips := mode == probe.OverlayClipTiers || mode == probe.OverlayAll
	showRebuilds := mode == probe.OverlayRebuildHotspots || mode == probe.OverlayAll
	showHits := mode == probe.OverlayHits || mode == probe.OverlayAll

	if showDamage {
		if o.lastFull && vp.W > 0 && vp.H > 0 {
			// Compact corner FULL indicator (<1% viewport area) so the overlay itself
			// never triggers DamageTracker's 75% FullDamage escalation loop.
			o.prims = append(o.prims, scene.InlineRectPrimitive(o.layer, 4, 4, min(float32(vp.W)-8, 44), 6, [4]float32{2, 2, 2, 2}, 0, packPremulRGBA8(255, 82, 48, 220)))
		} else {
			for _, r := range o.lastDmg {
				x := float32(r.Min.X) * invScale
				y := float32(r.Min.Y) * invScale
				w := float32(r.Dx()) * invScale
				h := float32(r.Dy()) * invScale
				if w > 0 && h > 0 {
					o.appendOutline(x, y, w, h, 1.5, packPremulRGBA8(255, 160, 0, 48), packPremulRGBA8(255, 160, 0, 220))
				}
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
			barCol = packPremulRGBA8(244, 67, 54, 235)
		case dirty&content.DirtyLayout != 0:
			barCol = packPremulRGBA8(255, 214, 0, 235)
		default:
			barCol = packPremulRGBA8(76, 217, 100, 235)
		}
		barW := min(float32(vp.W), 64)
		o.prims = append(o.prims, scene.InlineRectPrimitive(o.layer, float32(vp.W)-barW-4, 4, barW, 6, [4]float32{2, 2, 2, 2}, 0, barCol))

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
					dotCol = packPremulRGBA8(244, 67, 54, 235)
				} else {
					dotCol = packPremulRGBA8(56, 189, 248, 235)
				}
				o.prims = append(o.prims, scene.InlineRectPrimitive(o.layer, bx, 13, 8, 4, [4]float32{}, 0, dotCol))
			}
		}
	}

	if showHits && s.hitIndex != nil {
		o.hitBoundsBuf = s.hitIndex.AppendRegionBounds(o.hitBoundsBuf[:0], s.sc.LastPlan())
		fillCol := packPremulRGBA8(34, 211, 238, 28)
		edgeCol := packPremulRGBA8(34, 211, 238, 220)
		for _, r := range o.hitBoundsBuf {
			o.appendOutline(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 1, fillCol, edgeCol)
		}
	}

	if len(o.debugBuf) > 0 {
		for _, dr := range o.debugBuf {
			edge := dr.Color
			if edge == 0 {
				edge = packPremulRGBA8(99, 102, 241, 240)
			}
			fill := dr.FillColor
			if fill == 0 {
				fill = packPremulRGBA8(99, 102, 241, 36)
			}
			stroke := dr.Stroke
			if stroke <= 0 {
				stroke = 1.5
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
		return o.chunk != 0
	}
	if !s.sc.UpdateChunk(o.chunk, o.prims) {
		o.chunk = s.sc.AllocChunk(o.layer, 1<<20, o.prims)
	}
	if o.chunk != 0 {
		o.activePrims = uint32(len(o.prims))
	} else {
		o.activePrims = 0
	}
	return true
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
			fillCol = packPremulRGBA8(76, 217, 100, 36)
			edgeCol = packPremulRGBA8(76, 217, 100, 220)
		case scene.ClipRoundedSDF:
			fillCol = packPremulRGBA8(0, 188, 212, 36)
			edgeCol = packPremulRGBA8(0, 188, 212, 220)
		case scene.ClipStencil:
			fillCol = packPremulRGBA8(255, 152, 0, 36)
			edgeCol = packPremulRGBA8(255, 152, 0, 220)
		case scene.ClipA8Mask:
			fillCol = packPremulRGBA8(224, 64, 251, 36)
			edgeCol = packPremulRGBA8(224, 64, 251, 220)
		}
		o.appendOutline(x, y, w, h, 1.5, fillCol, edgeCol)
	}
}

func (o *probeOverlay) recordDamage(s *Surface, dirty content.DirtyScope, motionActive bool) {
	if s == nil || s.rt == nil || s.rt.Probe == nil || s.sc == nil {
		return
	}
	if s.rt.Probe.Overlay() == probe.OverlayOff {
		return
	}
	if dirty != 0 || motionActive {
		o.lastDmg, o.lastFull = s.sc.Damage().LastCommittedRects(o.lastDmg[:0])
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
