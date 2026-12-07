package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func resolveAtlasPage(pa *atlas.PagedAtlas, pageID uint16) (*atlas.Page, []byte, bool) {
	if pa == nil {
		return nil, nil, false
	}
	pg := pa.Page(atlas.PageID(pageID))
	if pg == nil || !pg.Active() {
		return nil, nil, false
	}
	pix := pg.Pixels()
	if pix == nil || pg.W <= 0 || pg.H <= 0 {
		return nil, nil, false
	}
	return pg, pix, true
}

func isIntAligned1to1(wx, wy, w, h, u0, v0, uw, vh float32, texW, texH int) (dstX, dstY, srcX, srcY, spanW, spanH int, ok bool) {
	if w != uw || h != vh || w <= 0 || h <= 0 {
		return 0, 0, 0, 0, 0, 0, false
	}
	dstX = int(wx)
	dstY = int(wy)
	spanW = int(w)
	spanH = int(h)
	srcX = int(u0)
	srcY = int(v0)
	if float32(dstX) != wx || float32(dstY) != wy || float32(spanW) != w || float32(spanH) != h ||
		float32(srcX) != u0 || float32(srcY) != v0 {
		return 0, 0, 0, 0, 0, 0, false
	}
	if srcX < 0 || srcY < 0 || srcX+spanW > texW || srcY+spanH > texH {
		return 0, 0, 0, 0, 0, 0, false
	}
	return dstX, dstY, srcX, srcY, spanW, spanH, true
}

func resolveGlyphPlacement(p *scene.Primitive, pl *preparedLayer, scale float32) (bounds image.Rectangle, wx, wy, gx, gy float32) {
	gx = p.Bounds[0] * scale
	gy = p.Bounds[1] * scale
	if !pl.is3D {
		t := pl.layer.Transform
		if p.Flags&scene.PrimFlagSnapText != 0 && pl.layer.SnapText() && scene.IsUnitTranslation(t) {
			rawWX := (t[0]*p.Bounds[0] + t[4]) * scale
			rawWY := (t[3]*p.Bounds[1] + t[5]) * scale
			wx = float32(math.Round(float64(rawWX)))
			wy = float32(math.Round(float64(rawWY)))
			gwPx := p.Bounds[2] * t[0] * scale
			ghPx := p.Bounds[3] * t[3] * scale
			if gwPx > 0 && ghPx > 0 {
				bounds = image.Rect(
					int(math.Floor(float64(wx))),
					int(math.Floor(float64(wy))),
					int(math.Ceil(float64(wx+gwPx))),
					int(math.Ceil(float64(wy+ghPx))),
				)
				if pl.hasClip {
					bounds = bounds.Intersect(pl.clipPixRect)
				}
			}
			if t[0] > 0 {
				gx += (wx - rawWX) / t[0]
			}
			if t[3] > 0 {
				gy += (wy - rawWY) / t[3]
			}
			return bounds, wx, wy, gx, gy
		}
		wx = (p.Bounds[0] + t[4]) * scale
		wy = (p.Bounds[1] + t[5]) * scale
	}
	bounds = primitivePixelBounds(p, pl, scale, 0)
	return bounds, wx, wy, gx, gy
}

func (r *Renderer) drawGlyph(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, res gpu.Resources, scale float32) {
	bounds, wx, wy, gx, gy := resolveGlyphPlacement(p, pl, scale)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}
	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	if uw <= 0 || vh <= 0 {
		return
	}
	pg, pix, ok := resolveAtlasPage(res.AtlasFor(p.AtlasKind), p.AuxID)
	if !ok {
		return
	}
	gw := p.Bounds[2] * scale
	gh := p.Bounds[3] * scale
	if gw <= 0 || gh <= 0 {
		return
	}

	ink := gpu.ResolvePrimitiveColor(*p, params)
	isColored := p.Flags&scene.PrimFlagColored != 0 || p.AtlasKind == scene.AtlasColor
	isSubpixel := p.Flags&scene.PrimFlagSubpixel != 0

	if pg.BPP != 4 || (!isSubpixel && !isColored) {
		r.drawMaskPage(p, pl, pg, pix, bounds, wx, wy, gx, gy, ink, scale)
		return
	}

	pStride := pg.W * pg.BPP
	if pl.axisAligned {
		if dstX, dstY, srcX, srcY, _, _, ok := isIntAligned1to1(wx, wy, gw, gh, u0, v0, uw, vh, pg.W, pg.H); ok {
			r.drawColorGlyph1to1(p, pl, bounds, pix, pStride, dstX, dstY, srcX, srcY, ink, isSubpixel)
			return
		}
	}

	sb, sbOK := makeSampleBox(pg.W, pg.H, u0, v0, uw, vh)
	if !sbOK {
		return
	}

	inv := pl.inv
	invGW := 1.0 / gw
	invGH := 1.0 / gh
	opacity := pl.layer.Opacity
	ox := r.target.originX
	tintColored := ink[3] > 0 && (p.Flags&scene.PrimFlagInlineColor != 0 || p.ParamID != 0)

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			lxBase := inv[2]*fpy + inv[4]
			lyBase := inv[3]*fpy + inv[5]
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly, okU := pl.localPxFromRow(fpx, fpy, lxBase, lyBase)
				if !okU {
					continue
				}
				tx := (lx - gx) * invGW
				ty := (ly - gy) * invGH
				if tx < 0 || tx >= 1 || ty < 0 || ty >= 1 {
					continue
				}
				su := u0 + tx*uw
				sv := v0 + ty*vh

				if isSubpixel {
					mr, mg, mb, _ := sampleRGBA8Box(pix, pStride, sb, su, sv)
					blendSubpixelOverPremul(row[(px-ox)*4:], ink, mr, mg, mb, clipCov)
				} else {
					sr, sg, sbC, sa := sampleRGBA8Box(pix, pStride, sb, su, sv)
					if sa <= 0 {
						continue
					}
					if tintColored {
						sr *= ink[0]
						sg *= ink[1]
						sbC *= ink[2]
						sa *= ink[3]
					}
					blendOverPremul(row[(px-ox)*4:], sr*clipCov, sg*clipCov, sbC*clipCov, sa*clipCov)
				}
			}
		}
	}
}

func (r *Renderer) drawColorGlyph1to1(
	p *scene.Primitive,
	pl *preparedLayer,
	bounds image.Rectangle,
	pix []byte,
	pStride, dstX, dstY, srcX, srcY int,
	ink gpu.ColorF,
	isSubpixel bool,
) {
	opacity := pl.layer.Opacity
	ox := r.target.originX
	tintColored := ink[3] > 0 && (p.Flags&scene.PrimFlagInlineColor != 0 || p.ParamID != 0)
	noComplexClip := !pl.hasRoundedClip && !pl.hasClipChain && pl.clipTier != scene.ClipA8Mask

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			srcRow := (srcY + (py - dstY)) * pStride
			for px := area.Min.X; px < area.Max.X; px++ {
				clipCov := opacity
				if !noComplexClip {
					fpx := float32(px) + 0.5
					clipCov *= evalPreparedLayerClip(pl, px, py, fpx, fpy)
					if clipCov <= 0 {
						continue
					}
				}
				off := srcRow + (srcX+(px-dstX))*4
				if isSubpixel {
					mr := float32(pix[off+0]) * inv255
					mg := float32(pix[off+1]) * inv255
					mb := float32(pix[off+2]) * inv255
					blendSubpixelOverPremul(row[(px-ox)*4:], ink, mr, mg, mb, clipCov)
				} else {
					sa := float32(pix[off+3]) * inv255
					if sa <= 0 {
						continue
					}
					sr := float32(pix[off+0]) * inv255
					sg := float32(pix[off+1]) * inv255
					sb := float32(pix[off+2]) * inv255
					if tintColored {
						sr *= ink[0]
						sg *= ink[1]
						sb *= ink[2]
						sa *= ink[3]
					}
					blendOverPremul(row[(px-ox)*4:], sr*clipCov, sg*clipCov, sb*clipCov, sa*clipCov)
				}
			}
		}
	}
}

func (r *Renderer) drawClipMask(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, res gpu.Resources, scale float32) {
	bounds := primitivePixelBounds(p, pl, scale, 0)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}
	pg, pix, ok := resolveAtlasPage(res.ShapeAtlas, p.AuxID)
	if !ok {
		return
	}
	ink := gpu.ColorF{1, 1, 1, 1}
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		ink = gpu.ResolvePrimitiveColor(*p, params)
	}
	wx := (p.Bounds[0] + pl.layer.Transform[4]) * scale
	wy := (p.Bounds[1] + pl.layer.Transform[5]) * scale
	r.drawMaskPage(p, pl, pg, pix, bounds, wx, wy, p.Bounds[0]*scale, p.Bounds[1]*scale, ink, scale)
}

// drawMaskPage rasterizes an A8 (or alpha-channel) atlas mask primitive for both
// drawGlyph (mask glyphs) and drawClipMask, taking a 1:1 fast path when axis-aligned.
func (r *Renderer) drawMaskPage(
	p *scene.Primitive,
	pl *preparedLayer,
	pg *atlas.Page,
	pix []byte,
	bounds image.Rectangle,
	wx, wy, mx, my float32,
	ink gpu.ColorF,
	scale float32,
) {
	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	mw := p.Bounds[2] * scale
	mh := p.Bounds[3] * scale
	if mw <= 0 || mh <= 0 || uw <= 0 || vh <= 0 {
		return
	}

	pStride := pg.W * pg.BPP
	ch := 0
	if pg.BPP == 4 {
		ch = 3
	}

	if pl.axisAligned {
		if dstX, dstY, srcX, srcY, _, _, ok := isIntAligned1to1(wx, wy, mw, mh, u0, v0, uw, vh, pg.W, pg.H); ok {
			r.drawMaskPage1to1(pl, bounds, pix, pStride, pg.BPP, ch, dstX, dstY, srcX, srcY, ink)
			return
		}
	}

	sb, sbOK := makeSampleBox(pg.W, pg.H, u0, v0, uw, vh)
	if !sbOK {
		return
	}

	inv := pl.inv
	invMW := 1.0 / mw
	invMH := 1.0 / mh
	opacity := pl.layer.Opacity
	ox := r.target.originX

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			lxBase := inv[2]*fpy + inv[4]
			lyBase := inv[3]*fpy + inv[5]
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly, okU := pl.localPxFromRow(fpx, fpy, lxBase, lyBase)
				if !okU {
					continue
				}
				tx := (lx - mx) * invMW
				ty := (ly - my) * invMH
				if tx < 0 || tx >= 1 || ty < 0 || ty >= 1 {
					continue
				}
				su := u0 + tx*uw
				sv := v0 + ty*vh
				cov := sampleA8Box(pix, pStride, pg.BPP, ch, sb, su, sv)
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
				blendOverPremul(row[(px-ox)*4:], ink[0]*m, ink[1]*m, ink[2]*m, ink[3]*m)
			}
		}
	}
}

func (r *Renderer) drawMaskPage1to1(
	pl *preparedLayer,
	bounds image.Rectangle,
	pix []byte,
	pStride, bpp, ch, dstX, dstY, srcX, srcY int,
	ink gpu.ColorF,
) {
	opacity := pl.layer.Opacity
	ox := r.target.originX
	noComplexClip := !pl.hasRoundedClip && !pl.hasClipChain && pl.clipTier != scene.ClipA8Mask

	if noComplexClip {
		inkR := clamp01(ink[0] * opacity)
		inkG := clamp01(ink[1] * opacity)
		inkB := clamp01(ink[2] * opacity)
		inkA := clamp01(ink[3] * opacity)
		if inkA <= 0 && inkR <= 0 && inkG <= 0 && inkB <= 0 {
			return
		}
		// Pre-scaled by 65536 so multiplying by covByte (0..255) directly gives
		// fixed-point 0..(255<<16) with zero float conversions in the inner loop.
		sRFix := uint32(inkR*65536.0 + 0.5)
		sGFix := uint32(inkG*65536.0 + 0.5)
		sBFix := uint32(inkB*65536.0 + 0.5)
		sAFix := uint32(inkA*65536.0 + 0.5)
		opaqueInk := inkA >= 1
		uR, uG, uB := toUint8(inkR), toUint8(inkG), toUint8(inkB)

		for _, dr := range r.dirtyRects {
			area := bounds.Intersect(dr).Intersect(pl.scissorRect)
			if area.Empty() {
				continue
			}
			for py := area.Min.Y; py < area.Max.Y; py++ {
				row := r.target.rowAt(py)
				srcRow := (srcY + (py - dstY)) * pStride
				srcOff := srcRow + (srcX+(area.Min.X-dstX))*bpp + ch
				dstOff := (area.Min.X - ox) * 4
				for px := area.Min.X; px < area.Max.X; px++ {
					covByte := pix[srcOff]
					srcOff += bpp
					if covByte == 0 {
						dstOff += 4
						continue
					}
					dst := row[dstOff : dstOff+4 : dstOff+4]
					dstOff += 4
					if covByte == 255 && opaqueInk {
						dst[0] = uR
						dst[1] = uG
						dst[2] = uB
						dst[3] = 255
						continue
					}
					cov := uint32(covByte)
					// Exact /255 for sAFix*cov <= 65536*255 via (x + 128 + ((x + 128) >> 8)) >> 8.
					saScaled := sAFix * cov
					sa16 := (saScaled + 128 + ((saScaled + 128) >> 8)) >> 8
					invAFix := uint32(65536) - sa16
					rVal := (uint32(dst[0])*invAFix + sRFix*cov + 32768) >> 16
					gVal := (uint32(dst[1])*invAFix + sGFix*cov + 32768) >> 16
					bVal := (uint32(dst[2])*invAFix + sBFix*cov + 32768) >> 16
					aVal := (uint32(dst[3])*invAFix + saScaled + 32768) >> 16
					dst[0] = uint8(min(rVal, 255))
					dst[1] = uint8(min(gVal, 255))
					dst[2] = uint8(min(bVal, 255))
					dst[3] = uint8(min(aVal, 255))
				}
			}
		}
		return
	}

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			srcRow := (srcY + (py - dstY)) * pStride
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := opacity * evalPreparedLayerClip(pl, px, py, fpx, fpy)
				if clipCov <= 0 {
					continue
				}
				covByte := pix[srcRow+(srcX+(px-dstX))*bpp+ch]
				if covByte == 0 {
					continue
				}
				m := float32(covByte) * inv255 * clipCov
				blendOverPremul(row[(px-ox)*4:], ink[0]*m, ink[1]*m, ink[2]*m, ink[3]*m)
			}
		}
	}
}

func (r *Renderer) drawImage(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, res gpu.Resources, scale float32, frame uint64) {
	radii := [4]float32{
		max(p.Extra[0]*scale, 0),
		max(p.Extra[1]*scale, 0),
		max(p.Extra[2]*scale, 0),
		max(p.Extra[3]*scale, 0),
	}
	hasRadius := radii[0] > 0 || radii[1] > 0 || radii[2] > 0 || radii[3] > 0
	var expandPx float32
	if hasRadius {
		expandPx = 1
	}
	bounds := primitivePixelBounds(p, pl, scale, expandPx)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}
	if p.AtlasKind == scene.ImageSourceExternal {
		r.drawExternalImage(p, pl, params, res, scale, radii, hasRadius, bounds)
		return
	}
	if res.Images == nil {
		return
	}
	imgFrame := res.Images.Frame()
	if imgFrame == 0 {
		imgFrame = frame
	}
	img, ok := res.Images.Get(p.AuxID, imgFrame)
	if !ok || img.Width <= 0 || img.Height <= 0 || len(img.Pix) == 0 {
		return
	}

	ix := p.Bounds[0] * scale
	iy := p.Bounds[1] * scale
	iw := p.Bounds[2] * scale
	ih := p.Bounds[3] * scale
	if iw <= 0 || ih <= 0 {
		return
	}

	tint := gpu.ColorF{1, 1, 1, 1}
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		tint = gpu.ResolvePrimitiveColor(*p, params)
	}
	if tint[3] <= 0 {
		return
	}

	// Normalize pixel-rect UVs vs normalized [0..1] UVs uniformly.
	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	if uw <= 0 || vh <= 0 {
		u0, v0, uw, vh = 0, 0, float32(img.Width), float32(img.Height)
	} else if p.Flags&scene.PrimFlagNormalizedUV != 0 ||
		(u0 >= 0 && v0 >= 0 && u0+uw <= 1.0001 && v0+vh <= 1.0001 && (img.Width > 1 || img.Height > 1)) {
		u0 *= float32(img.Width)
		uw *= float32(img.Width)
		v0 *= float32(img.Height)
		vh *= float32(img.Height)
	}

	if !hasRadius && pl.axisAligned {
		wx := (p.Bounds[0] + pl.layer.Transform[4]) * scale
		wy := (p.Bounds[1] + pl.layer.Transform[5]) * scale
		if dstX, dstY, srcX, srcY, _, _, ok := isIntAligned1to1(wx, wy, iw, ih, u0, v0, uw, vh, img.Width, img.Height); ok {
			r.drawImage1to1(pl, bounds, img, dstX, dstY, srcX, srcY, tint)
			return
		}
	}

	sb, sbOK := makeSampleBox(img.Width, img.Height, u0, v0, uw, vh)
	if !sbOK {
		return
	}

	hx := iw * 0.5
	hy := ih * 0.5
	cxLocal := ix + hx
	cyLocal := iy + hy
	inv := pl.inv
	invIW := 1.0 / iw
	invIH := 1.0 / ih
	opacity := pl.layer.Opacity
	ox := r.target.originX
	isNearest := p.Flags&scene.PrimFlagFilterNearest != 0
	cornerStyle := cornerStyleFromPrimFlags(p.Flags)

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			lxBase := inv[2]*fpy + inv[4]
			lyBase := inv[3]*fpy + inv[5]
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly, okU := pl.localPxFromRow(fpx, fpy, lxBase, lyBase)
				if !okU {
					continue
				}
				var edgeCov float32 = 1
				if hasRadius {
					dist, aa := pl.sdfBoxAA(lx, ly, fpx, fpy, cxLocal, cyLocal, hx, hy, radii, cornerStyle)
					edgeCov = clamp01(0.5 - dist/aa)
				} else if lx < ix || lx >= ix+iw || ly < iy || ly >= iy+ih {
					edgeCov = 0
				}
				if edgeCov <= 0 {
					continue
				}
				tx := (lx - ix) * invIW
				ty := (ly - iy) * invIH
				su := u0 + tx*uw
				sv := v0 + ty*vh

				var sr, sg, sbC, sa float32
				if isNearest {
					sr, sg, sbC, sa = sampleImageNearest(img, sb, su, sv)
				} else {
					sr, sg, sbC, sa = sampleImageBox(img, sb, su, sv)
				}
				m := edgeCov * clipCov
				blendOverPremul(
					row[(px-ox)*4:],
					sr*tint[0]*m,
					sg*tint[1]*m,
					sbC*tint[2]*m,
					sa*tint[3]*m,
				)
			}
		}
	}
}

func (r *Renderer) drawImage1to1(
	pl *preparedLayer,
	bounds image.Rectangle,
	img gpu.ImageEntry,
	dstX, dstY, srcX, srcY int,
	tint gpu.ColorF,
) {
	opacity := pl.layer.Opacity
	ox := r.target.originX
	noComplexClip := !pl.hasRoundedClip && !pl.hasClipChain && pl.clipTier != scene.ClipA8Mask
	identityTint := tint[0] == 1 && tint[1] == 1 && tint[2] == 1 && tint[3] == 1
	isA8 := img.Format == gpu.FormatA8
	isBGRA := img.Format == gpu.FormatBGRA8Premul

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			srcRow := (srcY + (py - dstY)) * img.Stride
			for px := area.Min.X; px < area.Max.X; px++ {
				clipCov := opacity
				if !noComplexClip {
					fpx := float32(px) + 0.5
					clipCov *= evalPreparedLayerClip(pl, px, py, fpx, fpy)
					if clipCov <= 0 {
						continue
					}
				}
				sx := srcX + (px - dstX)
				if isA8 {
					covByte := img.Pix[srcRow+sx]
					if covByte == 0 {
						continue
					}
					m := float32(covByte) * inv255 * clipCov
					blendOverPremul(row[(px-ox)*4:], tint[0]*m, tint[1]*m, tint[2]*m, tint[3]*m)
					continue
				}
				off := srcRow + sx*4
				s0, s1, s2, s3 := img.Pix[off+0], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3]
				if isBGRA {
					s0, s2 = s2, s0
				}
				if s3 == 255 && identityTint && clipCov >= 1 {
					dst := row[(px-ox)*4:]
					dst[0] = s0
					dst[1] = s1
					dst[2] = s2
					dst[3] = 255
					continue
				}
				if s3 == 0 && s0 == 0 && s1 == 0 && s2 == 0 {
					continue
				}
				sr := float32(s0) * inv255 * tint[0] * clipCov
				sg := float32(s1) * inv255 * tint[1] * clipCov
				sb := float32(s2) * inv255 * tint[2] * clipCov
				sa := float32(s3) * inv255 * tint[3] * clipCov
				blendOverPremul(row[(px-ox)*4:], sr, sg, sb, sa)
			}
		}
	}
}

type sampleBox struct {
	minX, minY, maxX, maxY int
}

func makeSampleBox(w, h int, u0, v0, uw, vh float32) (sampleBox, bool) {
	if w <= 0 || h <= 0 {
		return sampleBox{}, false
	}
	minX := max(int(math.Floor(float64(u0))), 0)
	minY := max(int(math.Floor(float64(v0))), 0)
	maxX := min(int(math.Ceil(float64(u0+uw)))-1, w-1)
	maxY := min(int(math.Ceil(float64(v0+vh)))-1, h-1)
	if minX > maxX || minY > maxY {
		return sampleBox{}, false
	}
	return sampleBox{minX: minX, minY: minY, maxX: maxX, maxY: maxY}, true
}

func bilinearTapCoords(sb sampleBox, su, sv float32) (x0, y0, x1, y1 int, fx, fy float32) {
	su = min(max(su, float32(sb.minX)+0.5), float32(sb.maxX)+0.5)
	sv = min(max(sv, float32(sb.minY)+0.5), float32(sb.maxY)+0.5)
	x := su - 0.5
	y := sv - 0.5
	fxInt := fastFloor32(x)
	fyInt := fastFloor32(y)
	fx = clamp01(x - float32(fxInt))
	fy = clamp01(y - float32(fyInt))

	x0 = min(max(fxInt, sb.minX), sb.maxX)
	y0 = min(max(fyInt, sb.minY), sb.maxY)
	x1 = min(x0+1, sb.maxX)
	y1 = min(y0+1, sb.maxY)
	return x0, y0, x1, y1, fx, fy
}

func sampleA8Box(pix []byte, stride, bpp, ch int, sb sampleBox, su, sv float32) float32 {
	x0, y0, x1, y1, fx, fy := bilinearTapCoords(sb, su, sv)

	y0Off := y0*stride + ch
	y1Off := y1*stride + ch
	x0Off := x0 * bpp
	x1Off := x1 * bpp
	return bilerpU8(pix[y0Off+x0Off], pix[y0Off+x1Off], pix[y1Off+x0Off], pix[y1Off+x1Off], fx, fy)
}

func sampleRGBA8Box(pix []byte, stride int, sb sampleBox, su, sv float32) (r, g, b, a float32) {
	x0, y0, x1, y1, fx, fy := bilinearTapCoords(sb, su, sv)

	row0 := y0 * stride
	row1 := y1 * stride
	x0Off := x0 * 4
	x1Off := x1 * 4
	p00 := pix[row0+x0Off:]
	p10 := pix[row0+x1Off:]
	p01 := pix[row1+x0Off:]
	p11 := pix[row1+x1Off:]

	r = bilerpU8(p00[0], p10[0], p01[0], p11[0], fx, fy)
	g = bilerpU8(p00[1], p10[1], p01[1], p11[1], fx, fy)
	b = bilerpU8(p00[2], p10[2], p01[2], p11[2], fx, fy)
	a = bilerpU8(p00[3], p10[3], p01[3], p11[3], fx, fy)
	return r, g, b, a
}

func sampleImageBox(img gpu.ImageEntry, sb sampleBox, su, sv float32) (r, g, b, a float32) {
	if img.Format == gpu.FormatA8 {
		cov := sampleA8Box(img.Pix, img.Stride, 1, 0, sb, su, sv)
		return cov, cov, cov, cov
	}
	r, g, b, a = sampleRGBA8Box(img.Pix, img.Stride, sb, su, sv)
	if img.Format == gpu.FormatBGRA8Premul {
		r, b = b, r
	}
	return r, g, b, a
}

func sampleImageNearest(img gpu.ImageEntry, sb sampleBox, su, sv float32) (r, g, b, a float32) {
	x := min(max(fastFloor32(su), sb.minX), sb.maxX)
	y := min(max(fastFloor32(sv), sb.minY), sb.maxY)
	if img.Format == gpu.FormatA8 {
		cov := float32(img.Pix[y*img.Stride+x]) * inv255
		return cov, cov, cov, cov
	}
	off := y*img.Stride + x*4
	s0, s1, s2, s3 := img.Pix[off+0], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3]
	if img.Format == gpu.FormatBGRA8Premul {
		s0, s2 = s2, s0
	}
	return float32(s0) * inv255, float32(s1) * inv255, float32(s2) * inv255, float32(s3) * inv255
}

func bilerpU8(c00, c10, c01, c11 uint8, fx, fy float32) float32 {
	v00 := float32(c00)
	v10 := float32(c10)
	v01 := float32(c01)
	v11 := float32(c11)
	top := v00 + (v10-v00)*fx
	bot := v01 + (v11-v01)*fx
	return (top + (bot-top)*fy) * inv255
}

func (r *Renderer) drawExternalImage(
	p *scene.Primitive,
	pl *preparedLayer,
	params []scene.ParamEntry,
	res gpu.Resources,
	scale float32,
	radii [4]float32,
	hasRadius bool,
	bounds image.Rectangle,
) {
	if res.Textures == nil {
		return
	}
	entry, ok := res.Textures.Get(p.AuxID)
	desc := entry.Desc
	if !ok || !entry.HasCur || desc.Width <= 0 || desc.Height <= 0 || len(desc.CPUPixels) == 0 {
		return
	}

	ix := p.Bounds[0] * scale
	iy := p.Bounds[1] * scale
	iw := p.Bounds[2] * scale
	ih := p.Bounds[3] * scale
	if iw <= 0 || ih <= 0 {
		return
	}

	tint := gpu.ColorF{1, 1, 1, 1}
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		tint = gpu.ResolvePrimitiveColor(*p, params)
	}
	if tint[3] <= 0 {
		return
	}

	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	if uw <= 0 || vh <= 0 {
		u0, v0, uw, vh = 0, 0, float32(desc.Width), float32(desc.Height)
	} else if p.Flags&scene.PrimFlagNormalizedUV != 0 ||
		(u0 >= 0 && v0 >= 0 && u0+uw <= 1.0001 && v0+vh <= 1.0001 && (desc.Width > 1 || desc.Height > 1)) {
		u0 *= float32(desc.Width)
		uw *= float32(desc.Width)
		v0 *= float32(desc.Height)
		vh *= float32(desc.Height)
	}

	sb, sbOK := makeSampleBox(desc.Width, desc.Height, u0, v0, uw, vh)
	if !sbOK {
		return
	}

	var uvW, uvH, yStride, uvStride int
	var uvSB sampleBox
	isNV12 := desc.Format == gpu.TexFormatNV12
	if isNV12 {
		yStride = desc.CPUStride
		if yStride <= 0 {
			yStride = desc.Width
		}
		if len(desc.CPUPixels) < (desc.Height-1)*yStride+desc.Width || len(desc.CPUChroma) == 0 {
			return
		}
		uvW = (desc.Width + 1) / 2
		uvH = (desc.Height + 1) / 2
		uvStride = desc.CPUChromaStride
		if uvStride <= 0 {
			uvStride = uvW * 2
		}
		if len(desc.CPUChroma) < (uvH-1)*uvStride+uvW*2 {
			return
		}
		uvSB = sampleBox{minX: 0, minY: 0, maxX: uvW - 1, maxY: uvH - 1}
	} else {
		yStride = desc.CPUStride
		if yStride <= 0 {
			yStride = desc.Width * 4
		}
		if len(desc.CPUPixels) < (desc.Height-1)*yStride+desc.Width*4 {
			return
		}
	}

	hx := iw * 0.5
	hy := ih * 0.5
	cxLocal := ix + hx
	cyLocal := iy + hy
	inv := pl.inv
	invIW := 1.0 / iw
	invIH := 1.0 / ih
	opacity := pl.layer.Opacity
	ox := r.target.originX
	isNearest := p.Flags&scene.PrimFlagFilterNearest != 0
	cornerStyle := cornerStyleFromPrimFlags(p.Flags)
	imgEntry := gpu.ImageEntry{
		Pix:    desc.CPUPixels,
		Width:  desc.Width,
		Height: desc.Height,
		Stride: yStride,
		Format: gpu.FormatRGBA8Premul,
	}
	if desc.Format == gpu.TexFormatBGRA8Premul {
		imgEntry.Format = gpu.FormatBGRA8Premul
	}
	uvScaleX := float32(uvW) / float32(desc.Width)
	uvScaleY := float32(uvH) / float32(desc.Height)

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			lxBase := inv[2]*fpy + inv[4]
			lyBase := inv[3]*fpy + inv[5]
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly, okU := pl.localPxFromRow(fpx, fpy, lxBase, lyBase)
				if !okU {
					continue
				}
				var edgeCov float32 = 1
				if hasRadius {
					dist, aa := pl.sdfBoxAA(lx, ly, fpx, fpy, cxLocal, cyLocal, hx, hy, radii, cornerStyle)
					edgeCov = clamp01(0.5 - dist/aa)
				} else if lx < ix || lx >= ix+iw || ly < iy || ly >= iy+ih {
					edgeCov = 0
				}
				if edgeCov <= 0 {
					continue
				}
				tx := (lx - ix) * invIW
				ty := (ly - iy) * invIH
				su := u0 + tx*uw
				sv := v0 + ty*vh

				var sr, sg, sbC, sa float32
				if isNV12 {
					sr, sg, sbC, sa = sampleNV12(
						desc.CPUPixels, yStride,
						desc.CPUChroma, uvStride,
						sb, uvSB, su, sv, uvScaleX, uvScaleY,
						isNearest, desc.ColorSpace, desc.Range,
					)
				} else if isNearest {
					sr, sg, sbC, sa = sampleImageNearest(imgEntry, sb, su, sv)
				} else {
					sr, sg, sbC, sa = sampleImageBox(imgEntry, sb, su, sv)
				}
				m := edgeCov * clipCov
				blendOverPremul(
					row[(px-ox)*4:],
					sr*tint[0]*m,
					sg*tint[1]*m,
					sbC*tint[2]*m,
					sa*tint[3]*m,
				)
			}
		}
	}
}

func sampleNV12(
	yPix []byte, yStride int,
	uvPix []byte, uvStride int,
	ySB, uvSB sampleBox,
	su, sv, uvScaleX, uvScaleY float32,
	nearest bool,
	cs gpu.YCbCrColorSpace,
	rng gpu.YCbCrRange,
) (r, g, b, a float32) {
	var yVal, cbVal, crVal float32
	if nearest {
		yx := min(max(fastFloor32(su), ySB.minX), ySB.maxX)
		yy := min(max(fastFloor32(sv), ySB.minY), ySB.maxY)
		yVal = float32(yPix[yy*yStride+yx]) * inv255

		cx := min(max(fastFloor32(su*uvScaleX), uvSB.minX), uvSB.maxX)
		cy := min(max(fastFloor32(sv*uvScaleY), uvSB.minY), uvSB.maxY)
		cOff := cy*uvStride + cx*2
		cbVal = float32(uvPix[cOff]) * inv255
		crVal = float32(uvPix[cOff+1]) * inv255
	} else {
		yVal = sampleA8Box(yPix, yStride, 1, 0, ySB, su, sv)
		x0, y0, x1, y1, fx, fy := bilinearTapCoords(uvSB, su*uvScaleX, sv*uvScaleY)
		row0 := y0 * uvStride
		row1 := y1 * uvStride
		c00 := uvPix[row0+x0*2:]
		c10 := uvPix[row0+x1*2:]
		c01 := uvPix[row1+x0*2:]
		c11 := uvPix[row1+x1*2:]
		cbVal = bilerpU8(c00[0], c10[0], c01[0], c11[0], fx, fy)
		crVal = bilerpU8(c00[1], c10[1], c01[1], c11[1], fx, fy)
	}

	var y, cb, cr float32
	if rng == gpu.YCbCrRangeFull {
		y = yVal
		cb = cbVal - 0.5
		cr = crVal - 0.5
	} else {
		y = clamp01((yVal - 16.0/255.0) * (255.0 / 219.0))
		cb = (cbVal - 128.0/255.0) * (255.0 / 224.0)
		cr = (crVal - 128.0/255.0) * (255.0 / 224.0)
	}

	switch cs {
	case gpu.YCbCrBT601:
		r = y + 1.402*cr
		g = y - 0.34413629*cb - 0.71413629*cr
		b = y + 1.772*cb
	case gpu.YCbCrBT2020:
		r = y + 1.4746*cr
		g = y - 0.16455313*cb - 0.57135313*cr
		b = y + 1.8814*cb
	default: // BT.709
		r = y + 1.5748*cr
		g = y - 0.18732427*cb - 0.46812427*cr
		b = y + 1.8556*cb
	}
	return clamp01(r), clamp01(g), clamp01(b), 1
}
