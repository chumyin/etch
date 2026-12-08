package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
)

func (n *hotNode) hasVisualPaint() bool {
	return n.flags&nodeFlagHasBg != 0 || n.coldPaint != 0
}

func (v *View) nodeRadii(n *hotNode) [4]float32 {
	if n.coldPaint != 0 {
		cp := v.coldPaints.at(int(n.coldPaint))
		if cp.flags&paintFlagCorners != 0 {
			return cp.radii
		}
	}
	if n.radius != 0 {
		r := n.radius
		return [4]float32{r, r, r, r}
	}
	return [4]float32{}
}

func (v *View) commitScale() float32 {
	if v.surf != nil {
		if s := float32(v.surf.Scale()); s > 0 {
			return s
		}
	}
	return 1
}

func snapEdgeDIP(val, scale float32) float32 {
	return float32(math.Round(float64(val)*float64(scale))) / scale
}

func (v *View) snapRectDIP(x, y, w, h float32) (sx, sy, sw, sh float32) {
	s := v.commitScale()
	x0 := snapEdgeDIP(x, s)
	y0 := snapEdgeDIP(y, s)
	x1 := snapEdgeDIP(x+w, s)
	y1 := snapEdgeDIP(y+h, s)
	sw = max(x1-x0, 0)
	sh = max(y1-y0, 0)
	if w > 0 && sw == 0 {
		sw = 1 / s
	}
	if h > 0 && sh == 0 {
		sh = 1 / s
	}
	return x0, y0, sw, sh
}

func colorResActive(res *colorBindingRes) bool {
	return res.param != 0 || res.bind != 0 || res.link != 0 || res.ownTok != 0 ||
		res.mixTok != 0 || res.baseTokSlot != 0 || res.mixTokSlot != 0 ||
		res.scSlot != 0 || res.opSlot != 0 || res.scalar != 0 || res.opSc != 0
}

func (v *View) slotStateColor(slot uint32) *State[Color] {
	if slot == 0 || int(slot) >= len(v.sharedTokens) || !v.sharedTokens[slot].alive {
		return nil
	}
	return v.sharedTokens[slot].state
}

func (v *View) slotStateScalar(slot uint32) *State[float32] {
	if slot == 0 || int(slot) >= len(v.sharedScalars) || !v.sharedScalars[slot].alive {
		return nil
	}
	return v.sharedScalars[slot].state
}

func (v *View) materializeColorSlot(slot *uint32, col Color, allowBuild bool) (param scene.ParamID, literalRGBA uint32, isLiteral bool) {
	if col.handle == 0 {
		if *slot == 0 {
			return 0, col.PackRGBA8(), true
		}
		res := &v.colorBinds[*slot]
		if allowBuild && colorResActive(res) {
			v.freeColorBind(slot)
		} else if !allowBuild && res.param != 0 {
			return res.param, 0, !res.isInterned && !res.isSharedParam
		}
		return 0, col.PackRGBA8(), true
	}
	if !allowBuild {
		if *slot != 0 && v.colorBinds[*slot].param != 0 {
			return v.colorBinds[*slot].param, 0, false
		}
		return 0, col.PackRGBA8(), true
	}
	res := v.allocColorBind(slot)
	p, lit, isLit := v.materializeColor(res, col, true)
	if !colorResActive(res) {
		v.freeColorBind(slot)
	}
	return p, lit, isLit
}

func (v *View) nodeFilterBlurRadius(cp *coldPaint, backdrop bool) float32 {
	if cp == nil || cp.filterIdx == 0 {
		return 0
	}
	var radius float32
	for fIdx := cp.filterIdx; fIdx != 0; fIdx = v.coldFilters[fIdx].next {
		cf := v.coldFilters[fIdx]
		if cf.backdrop == backdrop && cf.filter.Kind == FilterKindBlur && cf.filter.Value > 0 {
			if radius == 0 {
				radius = cf.filter.Value
			} else {
				radius = float32(math.Hypot(float64(radius), float64(cf.filter.Value)))
			}
		}
	}
	return radius
}

// nodeColorFilter composes active non-blur Rec.709 color filters in declaration order
// into affine form rgb' = a*rgb + beta*lum(rgb) + gamma.
func (v *View) nodeColorFilter(cp *coldPaint, backdrop bool) (cf [3]float32, active bool) {
	if cp == nil || cp.filterIdx == 0 {
		return [3]float32{}, false
	}
	a := float32(1)
	var beta, gamma float32
	for fIdx := cp.filterIdx; fIdx != 0; fIdx = v.coldFilters[fIdx].next {
		f := v.coldFilters[fIdx]
		if f.backdrop != backdrop || !f.filter.active() {
			continue
		}
		switch f.filter.Kind {
		case FilterKindBrightness:
			b := max(f.filter.Value, 0)
			a *= b
			beta *= b
			gamma *= b
		case FilterKindContrast:
			k := max(f.filter.Value, 0)
			a *= k
			beta *= k
			gamma = gamma*k + 0.5*(1-k)
		case FilterKindSaturate:
			s := max(f.filter.Value, 0)
			beta += (1 - s) * a
			a *= s
		case FilterKindGrayscale:
			g := min(max(f.filter.Value, 0), 1)
			s := 1 - g
			beta += (1 - s) * a
			a *= s
		}
	}
	if a == 1 && beta == 0 && gamma == 0 {
		return [3]float32{}, false
	}
	return [3]float32{a, beta, gamma}, true
}

func (v *View) syncNodeBrush(slot *uint32, x, y, w, h float32) scene.BrushID {
	if *slot == 0 || v.surf == nil || v.surf.Scene() == nil {
		return 0
	}
	bs := &v.brushSlots[*slot]
	if !bs.active || !bs.brush.Active() {
		v.freeBrushSlot(slot)
		return 0
	}
	rect := [4]float32{x, y, w, h}
	if !bs.dirty && bs.lastRect == rect && bs.brushID != 0 {
		return bs.brushID
	}

	b := &bs.brush
	var flags uint32
	switch b.Spread {
	case SpreadRepeat:
		flags |= scene.BrushSpreadRepeat
	case SpreadReflect:
		flags |= scene.BrushSpreadReflect
	default:
		flags |= scene.BrushSpreadClamp
	}
	switch b.Space {
	case MixOklab:
		flags |= scene.BrushFlagInterpOKLab
	case MixLinear:
		flags |= scene.BrushFlagInterpLinear
	}

	var bgpu scene.BrushGPU
	bgpu.Flags = flags
	switch b.Kind {
	case BrushLinear:
		bgpu.Kind = scene.BrushLinearGradient
		bgpu.P0 = [2]float32{x + b.P0[0]*w, y + b.P0[1]*h}
		bgpu.P1 = [2]float32{x + b.P1[0]*w, y + b.P1[1]*h}
	case BrushRadial:
		bgpu.Kind = scene.BrushRadialGradient
		maxDim := max(w, h)
		bgpu.P0 = [2]float32{x + b.P0[0]*w, y + b.P0[1]*h}
		bgpu.P1 = [2]float32{b.P1[0] * maxDim, b.P1[1] * maxDim}
	case BrushConic:
		bgpu.Kind = scene.BrushConicGradient
		bgpu.P0 = [2]float32{x + b.P0[0]*w, y + b.P0[1]*h}
		bgpu.P1 = b.P1
	default:
		v.freeBrushSlot(slot)
		return 0
	}

	nStops := b.StopCount()
	var stackStops [16]scene.GradientStopGPU
	var stops []scene.GradientStopGPU
	if nStops <= len(stackStops) {
		stops = stackStops[:nStops]
	} else {
		stops = make([]scene.GradientStopGPU, nStops)
	}
	anyAlpha := false
	for i := range nStops {
		gs := b.StopAt(i)
		p := gs.Color.Premul()
		if p[3] > 0 {
			anyAlpha = true
		}
		stops[i] = scene.GradientStopGPU{Color: p, Offset: gs.Offset}
	}
	if !anyAlpha {
		v.freeBrushSlot(slot)
		return 0
	}

	useMulti := len(stops) > 2 ||
		(len(stops) == 2 && (stops[0].Offset >= stops[1].Offset || (b.Spread != SpreadPad && (stops[0].Offset > 0 || stops[1].Offset < 1))))

	if len(stops) == 1 {
		bgpu.Color0 = stops[0].Color
		bgpu.Color1 = stops[0].Color
		bgpu.Stops = [2]float32{0, 1}
	} else if useMulti {
		bgpu.Color0 = stops[0].Color
		bgpu.Color1 = stops[len(stops)-1].Color
		bgpu.Stops = [2]float32{0, 1}
	} else {
		bgpu.Color0 = stops[0].Color
		bgpu.Color1 = stops[1].Color
		bgpu.Stops = [2]float32{stops[0].Offset, stops[1].Offset}
	}

	bt := v.surf.Scene().Brushes()
	if useMulti {
		if bs.brushID == 0 {
			bs.brushID, _ = bt.AllocMultiStop(bgpu, stops)
		} else {
			bt.SetMultiStop(bs.brushID, bgpu, stops)
		}
	} else {
		if bs.brushID == 0 {
			bs.brushID, _ = bt.Alloc(bgpu)
		} else {
			// Ensure any prior multi-stop span is released if stop count shrank to 2.
			bt.SetMultiStop(bs.brushID, bgpu, nil)
			bt.Set(bs.brushID, bgpu)
		}
	}
	bs.lastRect = rect
	bs.dirty = false
	return bs.brushID
}

func borderOutwardExpansion(effBorder borderSpec) (exp [4]float32, any bool) {
	var factor float32
	switch effBorder.Position {
	case BorderCenter:
		factor = 0.5
	case BorderOutside:
		factor = 1.0
	default:
		return [4]float32{}, false
	}
	if effBorder.Sides != ([4]float32{}) {
		exp = [4]float32{
			max(effBorder.Sides[0], 0) * factor,
			max(effBorder.Sides[1], 0) * factor,
			max(effBorder.Sides[2], 0) * factor,
			max(effBorder.Sides[3], 0) * factor,
		}
		any = exp[0] > 0 || exp[1] > 0 || exp[2] > 0 || exp[3] > 0
		return exp, any
	}
	if effBorder.Width > 0 {
		e := effBorder.Width * factor
		return [4]float32{e, e, e, e}, true
	}
	return [4]float32{}, false
}

func cornerStyleFlag(cs CornerStyle) scene.PrimitiveFlags {
	switch cs {
	case CornerContinuous:
		return scene.PrimFlagSquircle
	case CornerBevel:
		return scene.PrimFlagBevel
	default:
		return 0
	}
}

func (v *View) appendRectPrimitive(
	layer scene.LayerID,
	x, y, w, h float32,
	radii [4]float32,
	cs CornerStyle,
	hasBg bool, fillBrushID scene.BrushID, fillParam scene.ParamID, fillLitRGBA uint32,
	hasBorder bool, effBorder borderSpec, borderBrushID scene.BrushID, borderParam scene.ParamID,
) {
	flags := cornerStyleFlag(cs)
	if hasBorder && effBorder.Sides == ([4]float32{}) && effBorder.Width > 0 && effBorder.Width*v.commitScale() <= 1.01 {
		flags |= scene.PrimFlagHairline
	}
	useGrad := hasBg && fillBrushID != 0
	pParam := fillParam
	pLit := fillLitRGBA
	var pAux uint16
	if useGrad {
		flags |= scene.PrimFlagGradient
		pAux = uint16(fillBrushID)
		pParam = 0
		pLit = 0
	}
	useSolidFill := hasBg && !useGrad && (pParam != 0 || pLit != 0)
	if !useGrad && !useSolidFill && !hasBorder {
		return
	}

	bParam := borderParam
	if hasBorder && borderBrushID != 0 {
		flags |= scene.PrimFlagBorderGradient
		bParam = scene.ParamID(borderBrushID)
	} else if !hasBorder || bParam == 0 {
		hasBorder = false
		bParam = 0
	}
	if !useGrad && !useSolidFill && !hasBorder {
		return
	}

	if hasBorder && effBorder.Sides != [4]float32{} {
		pr := scene.PerSideBorderRectPrimitive(layer, x, y, w, h, radii, effBorder.Sides, pParam, bParam, flags)
		if useGrad {
			pr.AuxID = pAux
		} else if pParam == 0 && pLit != 0 {
			pr = pr.WithInlineColor(pLit)
		}
		v.primBuf = append(v.primBuf, pr)
		return
	}
	if hasBorder && effBorder.Style != 0 {
		pr := scene.StyledBorderRectPrimitive(
			layer, x, y, w, h, radii, effBorder.Style,
			effBorder.Width, effBorder.DashPeriod, effBorder.DashLen, effBorder.DashPhase,
			pParam, bParam, flags,
		)
		if useGrad {
			pr.AuxID = pAux
		} else if pParam == 0 && pLit != 0 {
			pr = pr.WithInlineColor(pLit)
		}
		v.primBuf = append(v.primBuf, pr)
		return
	}
	var bw float32
	if hasBorder {
		bw = effBorder.Width
	}
	if useGrad || pParam != 0 || bParam != 0 || cs != CornerCircular {
		pr := scene.Primitive{
			Kind:         scene.PrimRect,
			Flags:        flags,
			LayerID:      layer,
			AuxID:        pAux,
			ParamID:      pParam,
			ExtraParamID: bParam,
			Bounds:       [4]float32{x, y, w, h},
			UVOrRadii:    radii,
			Extra:        [4]float32{bw},
		}
		if !useGrad && pParam == 0 && pLit != 0 {
			pr = pr.WithInlineColor(pLit)
		}
		v.primBuf = append(v.primBuf, pr)
		return
	}
	if pLit != 0 {
		v.primBuf = append(v.primBuf, scene.InlineRectPrimitive(layer, x, y, w, h, radii, 0, pLit))
	}
}

func (v *View) appendOuterShadowPrimitive(cs *coldShadow, radii [4]float32, corner CornerStyle, layer scene.LayerID, x, y, w, h float32, wasBuilt bool) {
	if cs == nil || !cs.shadow.active() || cs.shadow.Inset {
		return
	}
	sp, spRGBA, isLit := v.materializeColorSlot(&cs.colorRes, cs.shadow.Color, wasBuilt)
	if !isLit && sp == 0 {
		spRGBA = cs.shadow.Color.PackRGBA8()
		isLit = true
	}
	if sp == 0 && spRGBA == 0 {
		return
	}
	pr := scene.ShadowPrimitive(
		layer,
		x+cs.shadow.OffsetX, y+cs.shadow.OffsetY, w, h,
		radii, cs.shadow.Blur, cs.shadow.Spread, sp,
	)
	pr.Flags |= cornerStyleFlag(corner)
	if sp == 0 {
		pr = pr.WithInlineColor(spRGBA)
	}
	v.primBuf = append(v.primBuf, pr)
}

func (v *View) nodeHasBackdropEffect(n *hotNode) bool {
	if n.coldPaint == 0 {
		return false
	}
	cp := v.coldPaints.at(int(n.coldPaint))
	if cp.blurIdx != 0 {
		bl := v.coldBlurs[cp.blurIdx].blur
		if bl.Backdrop && bl.Radius > 0 {
			return true
		}
	}
	if v.nodeFilterBlurRadius(cp, true) > 0 {
		return true
	}
	_, hasBdCF := v.nodeColorFilter(cp, true)
	if hasBdCF {
		return true
	}
	return cp.backdropEffectIdx != 0 && v.coldCustomEffects[cp.backdropEffectIdx].matID != 0
}

func (v *View) appendNodeBackdropPrimitives(id NodeID, layer scene.LayerID, x, y, w, h float32) {
	if w <= 0 || h <= 0 {
		return
	}
	n := v.nodes.at(int(id))
	if n.coldPaint == 0 {
		return
	}
	cp := v.coldPaints.at(int(n.coldPaint))
	radii := v.nodeRadii(n)
	corner := cp.cornerStyle()
	var bl *Blur
	if cp.blurIdx != 0 {
		bl = &v.coldBlurs[cp.blurIdx].blur
	}

	var backdropBlurRadius float32
	if cp.filterIdx != 0 {
		var prev uint32
		for fIdx := cp.filterIdx; fIdx != 0; {
			cf := &v.coldFilters[fIdx]
			nxt := cf.next
			if !cf.filter.active() {
				if prev == 0 {
					cp.filterIdx = nxt
				} else {
					v.coldFilters[prev].next = nxt
				}
				*cf = coldFilter{}
				v.freeFilters = append(v.freeFilters, fIdx)
				fIdx = nxt
				continue
			}
			if cf.backdrop && cf.filter.Kind == FilterKindBlur && cf.filter.Value > 0 {
				if backdropBlurRadius == 0 {
					backdropBlurRadius = cf.filter.Value
				} else {
					backdropBlurRadius = float32(math.Hypot(float64(backdropBlurRadius), float64(cf.filter.Value)))
				}
			}
			prev = fIdx
			fIdx = nxt
		}
	}
	bdCF, hasBdCF := v.nodeColorFilter(cp, true)
	var bdCFParam scene.ParamID
	if hasBdCF && v.surf != nil && v.surf.Scene() != nil {
		scalars := [4]float32{bdCF[0], bdCF[1], bdCF[2], 1}
		if cp.backdropFilterParam == 0 {
			cp.backdropFilterParam, _ = v.surf.Scene().Params().Alloc(scene.ParamEntry{Scalars: scalars})
		} else {
			v.surf.Scene().Params().SetScalars(cp.backdropFilterParam, scalars)
		}
		bdCFParam = cp.backdropFilterParam
	} else if cp.backdropFilterParam != 0 {
		if v.surf != nil && v.surf.Scene() != nil {
			v.surf.Scene().Params().Free(cp.backdropFilterParam)
		}
		cp.backdropFilterParam = 0
	}
	if bl != nil && bl.Radius > 0 && bl.Backdrop {
		blurFlags := cornerStyleFlag(corner)
		var pr scene.Primitive
		if bl.Progressive {
			pr = scene.ProgressiveBackdropBlurPrimitive(
				layer, x, y, w, h, radii, bl.Radius, bl.DirX, bl.DirY, bl.StartFrac, blurFlags,
			)
		} else {
			pr = scene.BackdropBlurPrimitive(
				layer, x, y, w, h, radii, bl.Radius,
			)
			pr.Flags |= blurFlags
		}
		pr.ExtraParamID = bdCFParam
		v.primBuf = append(v.primBuf, pr)
	} else if backdropBlurRadius > 0 || hasBdCF {
		pr := scene.BackdropBlurPrimitive(layer, x, y, w, h, radii, backdropBlurRadius)
		pr.Flags |= cornerStyleFlag(corner)
		pr.ExtraParamID = bdCFParam
		v.primBuf = append(v.primBuf, pr)
	}
	if cp.backdropEffectIdx != 0 {
		ce := &v.coldCustomEffects[cp.backdropEffectIdx]
		if ce.matID == 0 {
			v.freeCustomEffectSlot(&cp.backdropEffectIdx)
			return
		}
		if v.surf != nil && v.surf.Scene() != nil {
			sc := v.surf.Scene()
			if ce.u1 != ([4]float32{}) || ce.u2 != ([4]float32{}) {
				pe := scene.ParamEntry{Color: ce.u1, Scalars: ce.u2}
				if ce.paramID == 0 {
					ce.paramID, _ = sc.Params().Alloc(pe)
				} else {
					sc.Params().Set(ce.paramID, pe)
				}
			} else if ce.paramID != 0 {
				sc.Params().Free(ce.paramID)
				ce.paramID = 0
			}

			needBinding := ce.tex[0] != 0 || ce.tex[1] != 0 || ce.tex[2] != 0 || ce.backdropBlur > 0
			if needBinding {
				bind := scene.CustomTexBinding{
					Tex:          [4]uint16{0, ce.tex[0], ce.tex[1], ce.tex[2]},
					BackdropBlur: ce.backdropBlur,
					Flags:        scene.CustomBindBackdrop,
				}
				if ce.bindingID == 0 {
					ce.bindingID, _ = sc.CustomBindings().Alloc(bind)
				} else {
					sc.CustomBindings().Set(ce.bindingID, bind)
				}
			} else if ce.bindingID != 0 {
				sc.CustomBindings().Free(ce.bindingID)
				ce.bindingID = 0
			}

			flags := cornerStyleFlag(corner)
			if ce.filterNearest {
				flags |= scene.PrimFlagFilterNearest
			}
			tint := ce.tint
			if tint == 0 {
				tint = scene.PackRGBA8(255, 255, 255, 255)
			}
			var pr scene.Primitive
			if ce.bindingID != 0 {
				pr = scene.CustomPrimitiveMultiTex(
					layer, ce.matID, x, y, w, h, radii, ce.u0, ce.paramID, ce.bindingID, tint, flags,
				)
			} else {
				pr = scene.CustomPrimitive(
					layer, ce.matID, x, y, w, h, radii, ce.u0, ce.paramID, 0, tint, flags,
				)
			}
			v.primBuf = append(v.primBuf, pr)
		}
	}
}

func (v *View) appendNodePrimitives(id NodeID, layer scene.LayerID, x, y float32, skipOuterShadow, skipBackdrop bool) {
	n := v.nodes.at(int(id))
	sx, sy, sw, sh := v.snapRectDIP(x, y, n.rect[2], n.rect[3])
	v.appendNodePrimitivesBox(id, layer, sx, sy, sw, sh, skipOuterShadow, skipBackdrop)
}

func (v *View) appendNodePrimitivesBox(id NodeID, layer scene.LayerID, x, y, w, h float32, skipOuterShadow, skipBackdrop bool) {
	n := v.nodes.at(int(id))
	if w <= 0 || h <= 0 {
		return
	}
	if !n.hasVisualPaint() {
		return
	}
	var cp *coldPaint
	var shadowHeadIdx uint32
	var cb *coldBorder
	if n.coldPaint != 0 {
		cp = v.coldPaints.at(int(n.coldPaint))
		shadowHeadIdx = cp.shadowIdx
		if cp.borderIdx != 0 {
			cb = v.coldBorders.at(int(cp.borderIdx))
		}
	}

	wasBuilt := n.dirty&nodeDirtyBuild != 0
	radii := v.nodeRadii(n)
	corner := CornerCircular
	if cp != nil {
		corner = cp.cornerStyle()
	}

	// Clean up shadow resources for inactive slots, and free trailing tail slots
	// if the node rebuilt with all shadows inactive.
	if shadowHeadIdx != 0 {
		anyShadowActive := false
		for sIdx := shadowHeadIdx; sIdx != 0; {
			cs := v.coldShadows.at(int(sIdx))
			if !cs.shadow.active() {
				if cs.colorRes != 0 {
					v.freeColorBind(&cs.colorRes)
				}
			} else {
				anyShadowActive = true
			}
			sIdx = cs.next
		}
		if !anyShadowActive {
			if next := v.coldShadows.at(int(shadowHeadIdx)).next; next != 0 {
				v.freeColdShadowChain(next)
				v.coldShadows.at(int(shadowHeadIdx)).next = 0
			}
			shadowHeadIdx = 0
		}
	}

	// 1. Outer shadows (drawn in order before backdrop blur and fill, unless already placed outside clip layer).
	if !skipOuterShadow && shadowHeadIdx != 0 {
		for sIdx := shadowHeadIdx; sIdx != 0; {
			cs := v.coldShadows.at(int(sIdx))
			if cs.shadow.active() && !cs.shadow.Inset {
				v.appendOuterShadowPrimitive(cs, radii, corner, layer, x, y, w, h, wasBuilt)
			}
			sIdx = cs.next
		}
	}

	// 2. Backdrop blur/filter primitive (samples scene behind this node before its translucent Bg + crisp Border draw on top).
	if !skipBackdrop {
		v.appendNodeBackdropPrimitives(id, layer, x, y, w, h)
	}

	// 3. Background + Border.
	baseHasBg := n.flags&nodeFlagHasBg != 0 && (n.bgRGBA != 0 || (cp != nil && cp.bgHandle != 0))
	baseHasBorder := cb != nil && cb.border.active()

	if !baseHasBg && cp != nil && cp.bgRes != 0 {
		v.freeColorBind(&cp.bgRes)
	}
	if !baseHasBorder && cb != nil {
		if cb.colorRes != 0 {
			v.freeColorBind(&cb.colorRes)
		}
		if cb.internedParam != 0 {
			v.surf.Scene().Params().ReleaseColor(cb.internedParam)
			cb.internedParam = 0
		}
	}

	csp, cse := v.nodeStatePaint(id)
	if csp != nil && !csp.hasTrans && cse != nil && cse.look != 0 {
		v.freeColdStateLookBindings(cse)
	}
	var animLook binding.LookID
	if csp != nil && csp.hasTrans && cse != nil && cse.look != 0 {
		animLook = cse.look
	}

	hasBg := baseHasBg
	hasBorder := baseHasBorder
	var effBorder borderSpec
	if baseHasBorder {
		effBorder = cb.border
	}

	var fillParam scene.ParamID
	var fillLitRGBA uint32
	var fillBrushID scene.BrushID
	bgOverridden := false
	if animLook != 0 && cspHasMask(csp, stateMaskBg) {
		var basePremul [4]float32
		if baseHasBg {
			basePremul = unpackRGBA8Premul(n.bgRGBA)
		}
		fillParam = v.syncAnimatedStateColor(&cse.bgParam, &cse.bgBind, basePremul, csp.bgRGBA, csp.masks, stateMaskBg, animLook)
		hasBg = fillParam != 0
		bgOverridden = hasBg
	} else {
		if cse != nil && cse.bgBind != 0 {
			v.syncAnimatedStateColor(&cse.bgParam, &cse.bgBind, [4]float32{}, [4]uint32{}, [4]uint8{}, 0, 0)
		}
		effRGBA, effHasBg, ov := resolveInstantStateBg(n.bgRGBA, baseHasBg, csp)
		if ov {
			hasBg = effHasBg
			fillLitRGBA = effRGBA
			bgOverridden = true
		} else if baseHasBg {
			if cp != nil && cp.bgHandle != 0 {
				fillParam, fillLitRGBA, _ = v.materializeColorSlot(&cp.bgRes, Color{handle: cp.bgHandle}, wasBuilt)
				if fillParam == 0 && fillLitRGBA == 0 {
					fillLitRGBA = n.bgRGBA
				}
			} else {
				fillLitRGBA = n.bgRGBA
				if cp != nil && cp.bgRes != 0 {
					if wasBuilt {
						v.freeColorBind(&cp.bgRes)
					} else if v.colorBinds[cp.bgRes].param != 0 {
						fillParam = v.colorBinds[cp.bgRes].param
					}
				}
			}
		}
	}
	if cp != nil && cp.brushIdx != 0 {
		if !bgOverridden {
			fillBrushID = v.syncNodeBrush(&cp.brushIdx, x, y, w, h)
			if fillBrushID != 0 {
				hasBg = true
			}
		} else if !v.brushSlots[cp.brushIdx].active {
			v.freeBrushSlot(&cp.brushIdx)
		}
	}

	var borderParam scene.ParamID
	var borderBrushID scene.BrushID
	borderOverridden := false
	if animLook != 0 && cspHasMask(csp, stateMaskBorder) {
		v.releaseInstantStateBorderParam(cse)
		geomB, hasGeom := v.resolveAnimatedBorderGeom(effBorder, baseHasBorder, csp, cse)
		if hasGeom {
			borderParam = v.syncAnimatedStateBorder(csp, cse, effBorder, baseHasBorder)
			effBorder = geomB
			hasBorder = borderParam != 0 || geomB.active()
			borderOverridden = hasBorder
		} else {
			v.syncAnimatedStateColor(&cse.borderParam, &cse.borderBind, [4]float32{}, [4]uint32{}, [4]uint8{}, 0, 0)
			hasBorder = false
		}
	} else {
		if cse != nil && cse.borderBind != 0 {
			v.syncAnimatedStateColor(&cse.borderParam, &cse.borderBind, [4]float32{}, [4]uint32{}, [4]uint8{}, 0, 0)
		}
		stBorder, stHasBorder, ov := resolveInstantStateBorder(effBorder, baseHasBorder, csp, cse)
		if ov {
			effBorder = stBorder
			hasBorder = stHasBorder
			borderOverridden = stHasBorder
			if hasBorder {
				rgba := effBorder.Color.PackRGBA8()
				cseMut := v.allocColdStateExtra(csp)
				if cseMut.stateBorderParam == 0 || cseMut.stateBorderRGBA != rgba {
					nextP, _ := v.surf.Scene().Params().InternColor(effBorder.Color.Premul())
					if cseMut.stateBorderParam != 0 {
						v.surf.Scene().Params().ReleaseColor(cseMut.stateBorderParam)
					}
					cseMut.stateBorderParam = nextP
					cseMut.stateBorderRGBA = rgba
				}
				borderParam = cseMut.stateBorderParam
			} else {
				v.releaseInstantStateBorderParam(cse)
			}
		} else {
			v.releaseInstantStateBorderParam(cse)
			if baseHasBorder && cb != nil {
				if cb.brushIdx != 0 {
					exp, _ := borderOutwardExpansion(effBorder)
					borderBrushID = v.syncNodeBrush(&cb.brushIdx, x-exp[3], y-exp[0], w+exp[3]+exp[1], h+exp[0]+exp[2])
				}
				if borderBrushID == 0 {
					if cb.border.Color.handle == 0 {
						if wasBuilt && cb.colorRes != 0 {
							v.freeColorBind(&cb.colorRes)
						}
						if wasBuilt || cb.internedParam == 0 {
							nextP, _ := v.surf.Scene().Params().InternColor(cb.border.Color.Premul())
							if prevP := cb.internedParam; prevP != 0 {
								v.surf.Scene().Params().ReleaseColor(prevP)
							}
							cb.internedParam = nextP
						}
						borderParam = cb.internedParam
					} else {
						if cb.internedParam != 0 {
							v.surf.Scene().Params().ReleaseColor(cb.internedParam)
							cb.internedParam = 0
						}
						bp, _, okLit := v.materializeColorSlot(&cb.colorRes, cb.border.Color, wasBuilt)
						if bp == 0 && okLit {
							bp, _ = v.surf.Scene().Params().InternColor(cb.border.Color.Premul())
							if bp != 0 {
								res := v.allocColorBind(&cb.colorRes)
								res.param = bp
								res.isInterned = true
							}
						}
						borderParam = bp
					}
				}
			}
		}
	}
	if !baseHasBorder && cb != nil && cb.brushIdx != 0 {
		v.freeBrushSlot(&cb.brushIdx)
	} else if borderOverridden && cb != nil && cb.brushIdx != 0 && !v.brushSlots[cb.brushIdx].active {
		v.freeBrushSlot(&cb.brushIdx)
	}

	if hasBg || hasBorder {
		exp, hasExp := borderOutwardExpansion(effBorder)
		if hasBorder && hasExp {
			var expRadii [4]float32
			cornerExpand := [4]float32{
				max(exp[0], exp[3]),
				max(exp[0], exp[1]),
				max(exp[2], exp[1]),
				max(exp[2], exp[3]),
			}
			for i, r := range radii {
				if r > 0 {
					expRadii[i] = r + cornerExpand[i]
				}
			}
			bx, by := x-exp[3], y-exp[0]
			bwBox, bhBox := w+exp[3]+exp[1], h+exp[0]+exp[2]
			opaqueSolidOutside := hasBg && effBorder.Position == BorderOutside &&
				effBorder.Sides == ([4]float32{}) && effBorder.Style == 0 &&
				fillBrushID == 0 && borderBrushID == 0 &&
				!borderOverridden && cb != nil && cb.border.Color.handle == 0 && cb.border.Color.A >= 1
			if opaqueSolidOutside {
				v.appendRectPrimitive(layer, bx, by, bwBox, bhBox, expRadii, corner, true, fillBrushID, fillParam, fillLitRGBA, true, effBorder, borderBrushID, borderParam)
			} else {
				if hasBg {
					v.appendRectPrimitive(layer, x, y, w, h, radii, corner, true, fillBrushID, fillParam, fillLitRGBA, false, borderSpec{}, 0, 0)
				}
				v.appendRectPrimitive(layer, bx, by, bwBox, bhBox, expRadii, corner, false, 0, 0, 0, true, effBorder, borderBrushID, borderParam)
			}
		} else {
			v.appendRectPrimitive(layer, x, y, w, h, radii, corner, hasBg, fillBrushID, fillParam, fillLitRGBA, hasBorder, effBorder, borderBrushID, borderParam)
		}
	}

	// 4. Inset shadows (drawn in order after fill/border).
	for sIdx := shadowHeadIdx; sIdx != 0; {
		cs := v.coldShadows.at(int(sIdx))
		if cs.shadow.active() && cs.shadow.Inset {
			sp, spRGBA, isLit := v.materializeColorSlot(&cs.colorRes, cs.shadow.Color, wasBuilt)
			if !isLit && sp == 0 {
				spRGBA = cs.shadow.Color.PackRGBA8()
				isLit = true
			}
			if sp != 0 || spRGBA != 0 {
				flags := cornerStyleFlag(corner)
				pr := scene.InsetShadowPrimitive(
					layer, x, y, w, h, radii,
					cs.shadow.Blur, cs.shadow.Spread, cs.shadow.OffsetX, cs.shadow.OffsetY,
					sp, flags,
				)
				if sp == 0 {
					pr = pr.WithInlineColor(spRGBA)
				}
				v.primBuf = append(v.primBuf, pr)
			}
		}
		sIdx = cs.next
	}
}

func (v *View) resolveFloatBinding(f Float) (st *State[float32], trk motion.TrackID, linkKind floatExprKind, linkA, linkB float32, okLink bool) {
	if f.handle == 0 {
		return nil, motion.TrackID{}, 0, 0, 0, false
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	if !ok {
		return nil, motion.TrackID{}, 0, 0, 0, false
	}
	switch fe.kind {
	case floatExprState:
		return fe.state, motion.TrackID{}, 0, 0, 0, false
	case floatExprTrack:
		return nil, fe.track, 0, 0, 0, false
	case floatExprLerp:
		return fe.tSt, fe.tTrk, fe.tKind, fe.a, fe.b, true
	}
	return nil, motion.TrackID{}, 0, 0, 0, false
}

// materializeColor realizes reactive Color into a retained ParamID + binding.ColorBindingID
// when col.handle != 0, reusing existing bindings whenever structural signature matches.
func (v *View) materializeColor(res *colorBindingRes, col Color, allowBuild bool) (param scene.ParamID, literalRGBA uint32, isLiteral bool) {
	if col.handle == 0 {
		if allowBuild && colorResActive(res) {
			v.freeColorRes(res)
		} else if !allowBuild && res.param != 0 {
			return res.param, 0, !res.isInterned && !res.isSharedParam
		}
		return 0, col.PackRGBA8(), true
	}
	if !allowBuild {
		if res.param != 0 {
			return res.param, 0, false
		}
		return 0, col.PackRGBA8(), true
	}
	expr, ok := v.ctx.colorExprAt(col.handle)
	if !ok {
		return 0, col.PackRGBA8(), true
	}

	sc := v.surf.Scene()
	tbl := v.surf.Bindings()

	if expr.kind == colorExprState {
		if expr.baseState == nil {
			return 0, col.PackRGBA8(), true
		}
		if res.param != 0 && res.isSharedParam && v.slotStateColor(res.baseTokSlot) == expr.baseState && res.sig.kind == colorExprState {
			return res.param, 0, false
		}
		v.freeColorRes(res)
		tokSlot, _, p := v.acquireStateColorSlot(expr.baseState)
		if p == 0 {
			v.releaseStateColorSlot(tokSlot)
			return 0, col.PackRGBA8(), true
		}
		*res = colorBindingRes{
			param:         p,
			baseTokSlot:   tokSlot,
			isSharedParam: true,
			sig:           colorSig{kind: colorExprState},
		}
		return p, 0, false
	}

	// Unified reactive Mix / Alpha / MixAlpha binding via ColorBindingSpec.
	hasMix := expr.kind == colorExprMix || expr.kind == colorExprMixAlpha
	mixIsExpr := hasMix && v.floatUsesExpr(expr.mixFloat)
	opIsExpr := expr.hasAlpha && v.floatUsesExpr(expr.alphaFloat)
	var mixSt, opSt *State[float32]
	var mixMot, opMot motion.TrackID
	var opLinkKind floatExprKind
	var opLinkA, opLinkB float32
	var hasOpLink bool
	if !mixIsExpr {
		mixSt, mixMot, _, _, _, _ = v.resolveFloatBinding(expr.mixFloat)
	}
	if !opIsExpr {
		opSt, opMot, opLinkKind, opLinkA, opLinkB, hasOpLink = v.resolveFloatBinding(expr.alphaFloat)
	}

	mixVal := clamp01(expr.mixFloat.val)
	alphaVal := clamp01(expr.alphaFloat.val)
	wantAlphaScalar := expr.hasAlpha && !opIsExpr && !hasOpLink && opSt == nil && !opMot.IsValid() && alphaVal != 1
	litHash := hashColorPair(expr.baseLit, expr.mixLit)
	var exprHash uint64
	if mixIsExpr || opIsExpr {
		exprHash = fnvOffset64
		if mixIsExpr {
			exprHash = fnvMixU64(exprHash, v.hashFloatExpr(expr.mixFloat))
		}
		if opIsExpr {
			exprHash = fnvMixU64(exprHash, v.hashFloatExpr(expr.alphaFloat)^0x9e3779b97f4a7c15)
		}
	}

	// Reuse existing ColorBindingID in place when expression shape matches!
	canReuseInPlace := res.param != 0 && !res.isSharedParam && !res.isInterned && res.bind != 0 &&
		res.sig.kind == expr.kind &&
		v.slotStateColor(res.baseTokSlot) == expr.baseState &&
		v.slotStateColor(res.mixTokSlot) == expr.mixState &&
		v.slotStateScalar(res.scSlot) == mixSt &&
		v.slotStateScalar(res.opSlot) == opSt &&
		res.sig.space == expr.space &&
		res.sig.hasMix == hasMix &&
		res.sig.mixMot == mixMot &&
		res.sig.opMotion == opMot &&
		res.sig.linkKind == opLinkKind &&
		res.sig.litHash == litHash &&
		res.sig.exprHash == exprHash &&
		(!hasOpLink || (res.sig.linkA == opLinkA && res.sig.linkB == opLinkB))

	if canReuseInPlace {
		if hasMix && !mixIsExpr && mixSt == nil && !mixMot.IsValid() && res.scalar != 0 {
			tbl.SetScalar(res.scalar, mixVal)
		}
		if wantAlphaScalar && res.opSc != 0 {
			tbl.SetScalar(res.opSc, alphaVal)
		} else if !wantAlphaScalar && !opIsExpr && expr.hasAlpha && !hasOpLink && opSt == nil && !opMot.IsValid() && res.opSc != 0 {
			tbl.SetScalar(res.opSc, 1)
		}
		return res.param, 0, false
	}

	v.freeColorRes(res)

	var baseTokSlot, mixTokSlot uint32
	var baseTok, mixTok binding.TokenID
	if expr.baseState != nil {
		baseTokSlot, baseTok, _ = v.acquireStateColorSlot(expr.baseState)
	}
	if hasMix && expr.mixState != nil {
		mixTokSlot, mixTok, _ = v.acquireStateColorSlot(expr.mixState)
	}
	var scSlot, opSlot uint32
	var mixScID, opScID binding.ScalarID
	if hasMix && !mixIsExpr {
		if mixSt != nil {
			scSlot, mixScID = v.acquireStateScalarSlot(mixSt)
		} else if !mixMot.IsValid() {
			mixScID = tbl.AddScalar(mixVal)
		}
	}
	if opSt != nil && !hasOpLink && !opIsExpr {
		opSlot, opScID = v.acquireStateScalarSlot(opSt)
	} else if wantAlphaScalar {
		opScID = tbl.AddScalar(alphaVal)
	}

	p, okAlloc := sc.Params().Alloc(scene.ParamEntry{Color: col.Premul()})
	if !okAlloc {
		v.releaseStateColorSlot(baseTokSlot)
		v.releaseStateColorSlot(mixTokSlot)
		if scSlot != 0 {
			v.releaseStateScalarSlot(scSlot)
		} else if mixScID != 0 {
			tbl.FreeScalar(nil, mixScID)
		}
		if opSlot != 0 {
			v.releaseStateScalarSlot(opSlot)
		} else if opScID != 0 {
			tbl.FreeScalar(nil, opScID)
		}
		return 0, col.PackRGBA8(), true
	}

	var exprs [8]binding.ExprID
	var exprCount uint8
	var extraScalarSlots [4]uint32
	var extraScalarCount uint8
	addExpr := func(id binding.ExprID) {
		if id != 0 && int(exprCount) < len(exprs) {
			exprs[exprCount] = id
			exprCount++
		}
	}
	addExtraScalar := func(slot uint32) {
		if slot != 0 && int(extraScalarCount) < len(extraScalarSlots) {
			extraScalarSlots[extraScalarCount] = slot
			extraScalarCount++
		}
	}

	var mixExprID binding.ExprID
	if mixIsExpr {
		mixExprID = v.compileFloatExpr(tbl, expr.mixFloat, addExpr, addExtraScalar)
	}

	spec := binding.ColorBindingSpec{
		Target:        p,
		Base:          baseTok,
		BaseColor:     expr.baseLit,
		MixTarget:     mixTok,
		MixColor:      expr.mixLit,
		HasMixColor:   hasMix && mixTok == 0,
		Mix:           expr.space,
		MixScalar:     mixScID,
		MixMotion:     mixMot,
		MixExpr:       mixExprID,
		OpacityScalar: opScID,
		OpacityMotion: opMot,
	}
	bind := tbl.AddColorBinding(spec)

	var lk binding.LinkID
	if opIsExpr {
		opExprID := v.compileFloatExpr(tbl, expr.alphaFloat, addExpr, addExtraScalar)
		if opExprID != 0 {
			lk = tbl.AddLink(binding.LinkSpec{
				Expr:       opExprID,
				TargetKind: binding.LinkParamAlpha,
				ColorBind:  bind,
				InMin:      0,
				InMax:      1,
				OutMin:     0,
				OutMax:     1,
				Clamp:      true,
			})
		}
	} else if hasOpLink {
		ls := binding.LinkSpec{
			TargetKind: binding.LinkParamAlpha,
			ColorBind:  bind,
			InMin:      0,
			InMax:      1,
			OutMin:     opLinkA,
			OutMax:     opLinkB,
			Clamp:      true,
		}
		if opLinkKind == floatExprState && opSt != nil {
			opSlot, ls.Scalar = v.acquireStateScalarSlot(opSt)
		} else if opLinkKind == floatExprTrack && opMot.IsValid() {
			ls.Motion = opMot
		}
		if ls.Scalar != 0 || ls.Motion.IsValid() {
			lk = tbl.AddLink(ls)
		}
	}

	*res = colorBindingRes{
		param:            p,
		bind:             bind,
		link:             lk,
		baseTokSlot:      baseTokSlot,
		mixTokSlot:       mixTokSlot,
		scalar:           mixScID,
		scSlot:           scSlot,
		opSc:             opScID,
		opSlot:           opSlot,
		exprs:            exprs,
		exprCount:        exprCount,
		extraScalarSlots: extraScalarSlots,
		extraScalarCount: extraScalarCount,
		sig: colorSig{
			kind:     expr.kind,
			baseTok:  baseTok,
			mixTok:   mixTok,
			litHash:  litHash,
			exprHash: exprHash,
			space:    expr.space,
			scalar:   mixScID,
			opScalar: opScID,
			opMotion: opMot,
			mixMot:   mixMot,
			hasMix:   hasMix,
			linkKind: opLinkKind,
			linkA:    opLinkA,
			linkB:    opLinkB,
		},
	}
	return p, 0, false
}
