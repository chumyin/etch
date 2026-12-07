package engine

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
)

func (s *Surface) tryPromoteOverlaysLocked(animNow time.Duration, cbMotionActive, overlayFading, scrollGestureActive bool) bool {
	if s == nil || s.detached.Load() || !s.visible || s.driver == nil || s.sc == nil || s.bindings == nil || s.motion == nil {
		return false
	}
	if s.env.Preferences.ReduceMotion || cbMotionActive || overlayFading || scrollGestureActive || s.overlay.active() {
		return false
	}
	if s.hasDirty() || s.nextFrameDirty.Load() != 0 || s.motion.PendingSettleCount() > 0 {
		return false
	}
	if s.dev != nil && s.dev.isMotionPaused() {
		return false
	}
	syncOv := s.syncOverlaysFn()
	if syncOv == nil {
		return false
	}

	activeLayers, ok := s.bindings.ActiveLayerMotionOverlays(s.motion)
	if !ok || len(activeLayers) == 0 {
		return false
	}

	candidateSet := make(map[scene.LayerID]bool, len(activeLayers))
	for _, al := range activeLayers {
		if candidateSet[al.Target] {
			return false
		}
		candidateSet[al.Target] = true
	}

	type promotedItem struct {
		rank  int32
		layer driver.OverlayLayer
	}
	items := make([]promotedItem, 0, len(activeLayers))
	for _, al := range activeLayers {
		ov, rank, itemOK := s.buildOverlayLayerLocked(al, animNow, candidateSet)
		if !itemOK {
			return false
		}
		items = append(items, promotedItem{rank: rank, layer: ov})
	}
	slices.SortFunc(items, func(a, b promotedItem) int {
		return cmp.Compare(a.rank, b.rank)
	})
	overlays := make([]driver.OverlayLayer, len(items))
	for i := range items {
		overlays[i] = items[i].layer
	}

	if !syncOv(overlays) {
		return false
	}

	s.loweredLayers = s.loweredLayers[:0]
	for _, ol := range overlays {
		lid := scene.LayerID(ol.ID)
		s.sc.SetLayerSuppressed(lid, true)
		s.loweredLayers = append(s.loweredLayers, lid)
	}
	if _, err := s.driver.FrameWithTiming(s.viewport, s.scale, false); err != nil {
		for _, lid := range s.loweredLayers {
			s.sc.SetLayerSuppressed(lid, false)
		}
		s.loweredLayers = s.loweredLayers[:0]
		syncOv(nil)
		return false
	}
	if s.motion != nil {
		s.motion.AnchorSleep(animNow)
	}
	s.overlaysActive.Store(true)
	return true
}

func toDriverOverlayProp(p binding.OverlayProp) driver.OverlayProp {
	switch p {
	case binding.OverlayPropOpacity:
		return driver.OverlayPropOpacity
	case binding.OverlayPropTranslateX:
		return driver.OverlayPropTranslateX
	case binding.OverlayPropTranslateY:
		return driver.OverlayPropTranslateY
	case binding.OverlayPropScale:
		return driver.OverlayPropScale
	case binding.OverlayPropScaleX:
		return driver.OverlayPropScaleX
	case binding.OverlayPropScaleY:
		return driver.OverlayPropScaleY
	case binding.OverlayPropRotate:
		return driver.OverlayPropRotate
	default:
		return driver.OverlayPropOpacity
	}
}

func (s *Surface) buildOverlayLayerLocked(al binding.ActiveLayerOverlay, _ time.Duration, candidateSet map[scene.LayerID]bool) (driver.OverlayLayer, int32, bool) {
	if s.sc == nil || s.motion == nil {
		return driver.OverlayLayer{}, 0, false
	}
	// Resolve current transform values of animated channels to reconstruct un-animated
	// rest geometry and compute worst-case animation padding for occlusion tests.
	var curDX, curDY, curRot float32
	curSX, curSY := float32(1), float32(1)
	hasOpacityAnim := false

	type resolvedAnim struct {
		prop driver.OverlayProp
		info motion.TweenInfo
	}
	resolved := make([]resolvedAnim, 0, len(al.Anims))
	for _, a := range al.Anims {
		info, ok := s.motion.InspectTween(a.Track)
		if !ok || !info.Active || info.InDelay || info.HasCustomCurve || info.Spec.Duration <= 0 {
			return driver.OverlayLayer{}, 0, false
		}
		prop := toDriverOverlayProp(a.Prop)
		resolved = append(resolved, resolvedAnim{prop: prop, info: info})
		switch prop {
		case driver.OverlayPropOpacity:
			hasOpacityAnim = true
		case driver.OverlayPropTranslateX:
			curDX = info.Value
		case driver.OverlayPropTranslateY:
			curDY = info.Value
		case driver.OverlayPropScale:
			if info.Value <= 0 {
				return driver.OverlayLayer{}, 0, false
			}
			curSX, curSY = info.Value, info.Value
		case driver.OverlayPropScaleX:
			if info.Value <= 0 {
				return driver.OverlayLayer{}, 0, false
			}
			curSX = info.Value
		case driver.OverlayPropScaleY:
			if info.Value <= 0 {
				return driver.OverlayLayer{}, 0, false
			}
			curSY = info.Value
		case driver.OverlayPropRotate:
			curRot = info.Value
		}
	}

	if al.BaseRot != 0 || curRot != 0 {
		return driver.OverlayLayer{}, 0, false
	}

	var pad geom.RectF
	var minDX, maxDX, minDY, maxDY float64
	maxScaleRatioX, maxScaleRatioY := 1.0, 1.0
	hasRotate := false
	for _, r := range resolved {
		lo := float64(min(r.info.From, r.info.To))
		hi := float64(max(r.info.From, r.info.To))
		if r.info.Spec.Curve != nil {
			continue
		}
		switch r.prop {
		case driver.OverlayPropTranslateX:
			minDX += lo - float64(curDX)
			maxDX += hi - float64(curDX)
		case driver.OverlayPropTranslateY:
			minDY += lo - float64(curDY)
			maxDY += hi - float64(curDY)
		case driver.OverlayPropScale:
			if curSX > 0 {
				maxScaleRatioX = max(maxScaleRatioX, hi/float64(curSX))
				maxScaleRatioY = max(maxScaleRatioY, hi/float64(curSY))
			}
		case driver.OverlayPropScaleX:
			if curSX > 0 {
				maxScaleRatioX = max(maxScaleRatioX, hi/float64(curSX))
			}
		case driver.OverlayPropScaleY:
			if curSY > 0 {
				maxScaleRatioY = max(maxScaleRatioY, hi/float64(curSY))
			}
		case driver.OverlayPropRotate:
			hasRotate = true
		}
	}
	if minDX < 0 {
		pad.X += minDX
		pad.W += -minDX
	}
	if maxDX > 0 {
		pad.W += maxDX
	}
	if minDY < 0 {
		pad.Y += minDY
		pad.H += -minDY
	}
	if maxDY > 0 {
		pad.H += maxDY
	}

	cand, ok := s.sc.InspectOverlayCandidate(al.Target, pad, candidateSet)
	if !ok {
		return driver.OverlayLayer{}, 0, false
	}

	// Reconstruct un-animated rect in world DIPs (undoing current tween translate/scale).
	rect := cand.Rect
	rect.X -= float64(curDX)
	rect.Y -= float64(curDY)
	if curSX != 1 || curSY != 1 {
		rect.X -= float64(al.OriginX) * float64(1-curSX)
		rect.Y -= float64(al.OriginY) * float64(1-curSY)
		rect.W /= float64(curSX)
		rect.H /= float64(curSY)
	}
	if maxScaleRatioX > 1 || maxScaleRatioY > 1 || hasRotate {
		extraW := rect.W * max(maxScaleRatioX-1, 0)
		extraH := rect.H * max(maxScaleRatioY-1, 0)
		if hasRotate {
			diag := math.Hypot(rect.W, rect.H)
			extraW = max(extraW, diag-rect.W)
			extraH = max(extraH, diag-rect.H)
		}
		if extraW > 0 || extraH > 0 {
			expPad := geom.RectF{
				X: pad.X - extraW/2,
				Y: pad.Y - extraH/2,
				W: pad.W + extraW,
				H: pad.H + extraH,
			}
			cand, ok = s.sc.InspectOverlayCandidate(al.Target, expPad, candidateSet)
			if !ok {
				return driver.OverlayLayer{}, 0, false
			}
		}
	}

	anchorX := float32(0.5)
	anchorY := float32(0.5)
	if rect.W > 0 && al.OriginX != 0 {
		anchorX = clamp01(al.OriginX / float32(rect.W))
	}
	if rect.H > 0 && al.OriginY != 0 {
		anchorY = clamp01(al.OriginY / float32(rect.H))
	}

	baseOp := clamp01(cand.ParentOpacity * al.BaseOpacity)
	if !hasOpacityAnim {
		if plan := s.sc.LastPlan(); plan != nil && int(al.Target) < len(plan.Layers) {
			baseOp = plan.Layers[al.Target].Opacity
		}
	}

	ovAnims := make([]driver.OverlayAnim, 0, len(resolved))
	for _, r := range resolved {
		curve := driver.OverlayCurveLinear
		if r.info.Spec.CurveKind == motion.CurveCosine {
			curve = driver.OverlayCurveCosine
		} else if r.info.Spec.Bezier != ([4]float32{}) {
			curve = driver.OverlayCurveBezier
		}
		from := r.info.From
		to := r.info.To
		if r.prop == driver.OverlayPropOpacity {
			from = clamp01(from) * baseOp
			to = clamp01(to) * baseOp
		}
		elapsed := r.info.Elapsed - r.info.Spec.Delay
		if elapsed < 0 {
			elapsed = 0
		}
		ovAnims = append(ovAnims, driver.OverlayAnim{
			Prop:        r.prop,
			Curve:       curve,
			From:        from,
			To:          to,
			Bezier:      r.info.Spec.Bezier,
			Duration:    r.info.Spec.Duration,
			Elapsed:     elapsed,
			Repeat:      r.info.Spec.Repeat,
			Autoreverse: r.info.Spec.Reverse,
		})
	}

	return driver.OverlayLayer{
		ID:           uint64(al.Target),
		Rect:         rect,
		CornerRadius: cand.CornerRadius,
		Color:        cand.Color,
		Opacity:      baseOp,
		AnchorX:      anchorX,
		AnchorY:      anchorY,
		TranslateX:   al.BaseX,
		TranslateY:   al.BaseY,
		ScaleX:       al.BaseScaleX,
		ScaleY:       al.BaseScaleY,
		Rotate:       al.BaseRot,
		ZOrder:       cand.ZOrder,
		HasClip:      cand.HasClip,
		ClipRect:     cand.ClipRect,
		ClipRadius:   cand.ClipRadius,
		Anims:        ovAnims,
	}, int32(cand.ZOrder), true
}

func (s *Surface) demoteOverlays(renderNow bool) {
	if s == nil {
		return
	}
	if !s.overlaysActive.Load() && len(s.loweredLayers) == 0 {
		return
	}
	l1Locked := s.LockL1()
	s.demoteOverlaysLocked(renderNow)
	s.UnlockL1(l1Locked)
}

func (s *Surface) demoteOverlaysLocked(renderNow bool) {
	if !s.overlaysActive.Swap(false) && len(s.loweredLayers) == 0 {
		return
	}
	if syncOv := s.syncOverlaysFn(); syncOv != nil {
		syncOv(nil)
	}
	if s.sc != nil {
		s.sc.ClearSuppressedLayers()
	}
	s.loweredLayers = s.loweredLayers[:0]
	if renderNow && s.driver != nil && !s.detached.Load() {
		now := s.nowFn()
		if s.motion != nil {
			s.motion.Step(now, s.env.Preferences.ReduceMotion)
		}
		if s.bindings != nil && s.sc != nil {
			s.bindings.Flush(s.sc, s.motion, now)
		}
		_, _ = s.driver.FrameWithTiming(s.viewport, s.scale, false)
	}
}
