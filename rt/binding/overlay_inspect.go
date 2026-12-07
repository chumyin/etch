package binding

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

// OverlayProp identifies an animatable property on a lowered compositor overlay layer.
type OverlayProp uint8

const (
	OverlayPropOpacity OverlayProp = iota
	OverlayPropTranslateX
	OverlayPropTranslateY
	OverlayPropScale
	OverlayPropScaleX
	OverlayPropScaleY
	OverlayPropRotate
)

// ActiveLayerAnim pairs an active OS-lowerable property on a LayerBinding with its driving Tween TrackID.
type ActiveLayerAnim struct {
	Prop  OverlayProp
	Track motion.TrackID
}

// ActiveLayerOverlay describes one active LayerBinding whose animated properties are
// exclusively driven by lowerable Tween tracks.
type ActiveLayerOverlay struct {
	Target      scene.LayerID
	BaseOpacity float32
	BaseX       float32
	BaseY       float32
	OriginX     float32
	OriginY     float32
	BaseScaleX  float32
	BaseScaleY  float32
	BaseRot     float32
	Anims       []ActiveLayerAnim
}

// ActiveLayerMotionOverlays inspects t and mot and reports whether every active animation
// across the entire binding table and motion manager consists solely of active, post-delay,
// analytic Tween tracks directly driving LayerBinding transform/opacity channels.
func (t *Table) ActiveLayerMotionOverlays(mot *motion.Manager) ([]ActiveLayerOverlay, bool) {
	if t == nil || mot == nil {
		return nil, false
	}
	totalActive := mot.ActiveCount()
	if totalActive == 0 {
		return nil, false
	}
	if len(t.activeLooks) > 0 || len(t.activeScalars) > 0 || len(t.activeExprs) > 0 ||
		len(t.activeLinks) > 0 || len(t.motionColors) > 0 || len(t.motionLayers) == 0 {
		return nil, false
	}

	var seen [16]motion.TrackID
	seenN := 0
	var seenExtra []motion.TrackID
	addMatchedTrack := func(id motion.TrackID) {
		for i := range seenN {
			if seen[i] == id {
				return
			}
		}
		for _, x := range seenExtra {
			if x == id {
				return
			}
		}
		if seenN < len(seen) {
			seen[seenN] = id
			seenN++
		} else {
			seenExtra = append(seenExtra, id)
		}
	}

	out := make([]ActiveLayerOverlay, 0, len(t.motionLayers))
	for _, lid := range t.motionLayers {
		if int(lid) >= len(t.layers) || !t.layers[lid].alive {
			continue
		}
		lb := &t.layers[lid]
		if !lb.lastMotion || lb.spec.Target == 0 {
			continue
		}
		if int(lid) < len(t.linkHasLayer) && t.linkHasLayer[lid] != 0 {
			return nil, false
		}
		if lb.spec.HoverLiftY != 0 || lb.spec.HoverOpacity != 0 || lb.spec.PressScale != 0 || lb.spec.StateOpacityMask != 0 {
			if _, l := t.lookSlotFor(lb.spec.Look); l != nil && l.active {
				return nil, false
			}
		}
		if (lb.spec.ScrollX.IsValid() && mot.IsActive(lb.spec.ScrollX)) ||
			(lb.spec.ScrollY.IsValid() && mot.IsActive(lb.spec.ScrollY)) {
			return nil, false
		}

		checkTween := func(tr motion.TrackID) bool {
			if tr.Kind != motion.TrackTween {
				return false
			}
			info, ok := mot.InspectTween(tr)
			return ok && info.Active && !info.InDelay && !info.HasCustomCurve && info.Spec.Duration > 0
		}

		var anims []ActiveLayerAnim
		if lb.spec.Opacity.IsValid() && mot.IsActive(lb.spec.Opacity) {
			if !checkTween(lb.spec.Opacity) {
				return nil, false
			}
			addMatchedTrack(lb.spec.Opacity)
			anims = append(anims, ActiveLayerAnim{Prop: OverlayPropOpacity, Track: lb.spec.Opacity})
		}
		if lb.spec.TranslateX.IsValid() && mot.IsActive(lb.spec.TranslateX) {
			if !checkTween(lb.spec.TranslateX) {
				return nil, false
			}
			addMatchedTrack(lb.spec.TranslateX)
			anims = append(anims, ActiveLayerAnim{Prop: OverlayPropTranslateX, Track: lb.spec.TranslateX})
		}
		if lb.spec.TranslateY.IsValid() && mot.IsActive(lb.spec.TranslateY) {
			if !checkTween(lb.spec.TranslateY) {
				return nil, false
			}
			addMatchedTrack(lb.spec.TranslateY)
			anims = append(anims, ActiveLayerAnim{Prop: OverlayPropTranslateY, Track: lb.spec.TranslateY})
		}

		sxActive := lb.spec.ScaleX.IsValid() && mot.IsActive(lb.spec.ScaleX)
		syActive := lb.spec.ScaleY.IsValid() && mot.IsActive(lb.spec.ScaleY)
		if sxActive && syActive && lb.spec.ScaleX == lb.spec.ScaleY {
			if !checkTween(lb.spec.ScaleX) {
				return nil, false
			}
			addMatchedTrack(lb.spec.ScaleX)
			anims = append(anims, ActiveLayerAnim{Prop: OverlayPropScale, Track: lb.spec.ScaleX})
		} else {
			if sxActive {
				if !checkTween(lb.spec.ScaleX) {
					return nil, false
				}
				addMatchedTrack(lb.spec.ScaleX)
				anims = append(anims, ActiveLayerAnim{Prop: OverlayPropScaleX, Track: lb.spec.ScaleX})
			}
			if syActive {
				if !checkTween(lb.spec.ScaleY) {
					return nil, false
				}
				addMatchedTrack(lb.spec.ScaleY)
				anims = append(anims, ActiveLayerAnim{Prop: OverlayPropScaleY, Track: lb.spec.ScaleY})
			}
		}

		if lb.spec.Rotation.IsValid() && mot.IsActive(lb.spec.Rotation) {
			if !checkTween(lb.spec.Rotation) {
				return nil, false
			}
			addMatchedTrack(lb.spec.Rotation)
			anims = append(anims, ActiveLayerAnim{Prop: OverlayPropRotate, Track: lb.spec.Rotation})
		}
		if len(anims) == 0 {
			continue
		}
		out = append(out, ActiveLayerOverlay{
			Target:      lb.spec.Target,
			BaseOpacity: lb.spec.BaseOpacity,
			BaseX:       lb.spec.BaseX,
			BaseY:       lb.spec.BaseY,
			OriginX:     lb.spec.OriginX,
			OriginY:     lb.spec.OriginY,
			BaseScaleX:  lb.spec.BaseScaleX,
			BaseScaleY:  lb.spec.BaseScaleY,
			BaseRot:     lb.spec.BaseRot,
			Anims:       anims,
		})
	}
	matched := seenN + len(seenExtra)
	if len(out) == 0 || matched != totalActive {
		return nil, false
	}
	return out, true
}
