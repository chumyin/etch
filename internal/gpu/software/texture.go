package software

import (
	"math"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type sampleBox struct{ minX, minY, maxX, maxY int }

type texSampler struct {
	ready              bool
	desc               gpu.ExternalTextureDesc
	img                gpu.ImageEntry
	sb, uvSB           sampleBox
	u0, v0, uw, vh     float32
	yStride, uvStride  int
	uvScaleX, uvScaleY float32
	isNV12, nearest    bool
}

func makeSampleBox(w, h int, u0, v0, uw, vh float32) (sampleBox, bool) {
	minX, minY := max(int(math.Floor(float64(u0))), 0), max(int(math.Floor(float64(v0))), 0)
	maxX, maxY := min(int(math.Ceil(float64(u0+uw)))-1, w-1), min(int(math.Ceil(float64(v0+vh)))-1, h-1)
	if w <= 0 || h <= 0 || minX > maxX || minY > maxY {
		return sampleBox{}, false
	}
	return sampleBox{minX: minX, minY: minY, maxX: maxX, maxY: maxY}, true
}

func normalizeUVRect(u0, v0, du, dv float32, w, h int, forceNorm bool) (float32, float32, float32, float32) {
	if du <= 0 || dv <= 0 {
		return 0, 0, float32(w), float32(h)
	}
	if forceNorm || (u0 >= 0 && v0 >= 0 && u0+du <= 1.0001 && v0+dv <= 1.0001 && (w > 1 || h > 1)) {
		return u0 * float32(w), v0 * float32(h), du * float32(w), dv * float32(h)
	}
	return u0, v0, du, dv
}

func makeImageSampler(img gpu.ImageEntry, uv [4]float32, forceNorm, nearest bool) texSampler {
	u0, v0, uw, vh := normalizeUVRect(uv[0], uv[1], uv[2], uv[3], img.Width, img.Height, forceNorm)
	sb, ok := makeSampleBox(img.Width, img.Height, u0, v0, uw, vh)
	if !ok {
		return texSampler{}
	}
	return texSampler{ready: true, img: img, sb: sb, u0: u0, v0: v0, uw: uw, vh: vh, nearest: nearest}
}

func makeExternalTexSampler(reg *gpu.TextureRegistry, texID uint16, uv [4]float32, nearest bool) texSampler {
	if reg == nil || texID == 0 {
		return texSampler{}
	}
	entry, ok := reg.Get(texID)
	d := entry.Desc
	if !ok || !entry.HasCur || d.Width <= 0 || d.Height <= 0 || len(d.CPUPixels) == 0 {
		return texSampler{}
	}
	u0, v0, uw, vh := normalizeUVRect(uv[0], uv[1], uv[2], uv[3], d.Width, d.Height, false)
	sb, sbOK := makeSampleBox(d.Width, d.Height, u0, v0, uw, vh)
	if !sbOK {
		return texSampler{}
	}
	s := texSampler{ready: true, desc: d, sb: sb, u0: u0, v0: v0, uw: uw, vh: vh, nearest: nearest}
	if d.Format == gpu.TexFormatNV12 {
		ys, uvw, uvh := d.CPUStride, (d.Width+1)/2, (d.Height+1)/2
		if ys <= 0 {
			ys = d.Width
		}
		uvs := d.CPUChromaStride
		if uvs <= 0 {
			uvs = uvw * 2
		}
		if len(d.CPUPixels) < (d.Height-1)*ys+d.Width || len(d.CPUChroma) < (uvh-1)*uvs+uvw*2 {
			return texSampler{}
		}
		s.isNV12, s.yStride, s.uvStride = true, ys, uvs
		s.uvSB = sampleBox{minX: 0, minY: 0, maxX: uvw - 1, maxY: uvh - 1}
		s.uvScaleX, s.uvScaleY = float32(uvw)/float32(d.Width), float32(uvh)/float32(d.Height)
		return s
	}
	ys := d.CPUStride
	if ys <= 0 {
		ys = d.Width * 4
	}
	if len(d.CPUPixels) < (d.Height-1)*ys+d.Width*4 {
		return texSampler{}
	}
	fmt := gpu.FormatRGBA8Premul
	if d.Format == gpu.TexFormatBGRA8Premul {
		fmt = gpu.FormatBGRA8Premul
	}
	s.img = gpu.ImageEntry{Pix: d.CPUPixels, Width: d.Width, Height: d.Height, Stride: ys, Format: fmt}
	return s
}

func (s *texSampler) sampleNormalized(u, v float32) [4]float32 {
	if !s.ready {
		return [4]float32{}
	}
	su, sv := s.u0+clamp01(u)*s.uw, s.v0+clamp01(v)*s.vh
	if s.isNV12 {
		r, g, b, a := sampleNV12(s.desc.CPUPixels, s.yStride, s.desc.CPUChroma, s.uvStride, s.sb, s.uvSB, su, sv, s.uvScaleX, s.uvScaleY, s.nearest, s.desc.ColorSpace, s.desc.Range)
		return [4]float32{r, g, b, a}
	}
	r, g, b, a := sampleImage(s.img, s.sb, su, sv, s.nearest)
	return [4]float32{r, g, b, a}
}

func bilinearTapCoords(sb sampleBox, su, sv float32) (x0, y0, x1, y1 int, fx, fy float32) {
	su = min(max(su, float32(sb.minX)+0.5), float32(sb.maxX)+0.5)
	sv = min(max(sv, float32(sb.minY)+0.5), float32(sb.maxY)+0.5)
	x, y := su-0.5, sv-0.5
	fxInt, fyInt := fastFloor32(x), fastFloor32(y)
	x0, y0 = min(max(fxInt, sb.minX), sb.maxX), min(max(fyInt, sb.minY), sb.maxY)
	return x0, y0, min(x0+1, sb.maxX), min(y0+1, sb.maxY), clamp01(x - float32(fxInt)), clamp01(y - float32(fyInt))
}

func bilerpU8(c00, c10, c01, c11 uint8, fx, fy float32) float32 {
	top := float32(c00) + (float32(c10)-float32(c00))*fx
	bot := float32(c01) + (float32(c11)-float32(c01))*fx
	return (top + (bot-top)*fy) * inv255
}

func sampleChannelBox(pix []byte, stride, bpp, ch int, sb sampleBox, su, sv float32, nearest bool) float32 {
	if nearest {
		return float32(pix[min(max(fastFloor32(sv), sb.minY), sb.maxY)*stride+min(max(fastFloor32(su), sb.minX), sb.maxX)*bpp+ch]) * inv255
	}
	x0, y0, x1, y1, fx, fy := bilinearTapCoords(sb, su, sv)
	y0Off, y1Off := y0*stride+ch, y1*stride+ch
	return bilerpU8(pix[y0Off+x0*bpp], pix[y0Off+x1*bpp], pix[y1Off+x0*bpp], pix[y1Off+x1*bpp], fx, fy)
}

func sampleRGBA8Box(pix []byte, stride int, sb sampleBox, su, sv float32) (r, g, b, a float32) {
	x0, y0, x1, y1, fx, fy := bilinearTapCoords(sb, su, sv)
	row0, row1, x0Off, x1Off := y0*stride, y1*stride, x0*4, x1*4
	p00, p10, p01, p11 := pix[row0+x0Off:], pix[row0+x1Off:], pix[row1+x0Off:], pix[row1+x1Off:]
	return bilerpU8(p00[0], p10[0], p01[0], p11[0], fx, fy), bilerpU8(p00[1], p10[1], p01[1], p11[1], fx, fy),
		bilerpU8(p00[2], p10[2], p01[2], p11[2], fx, fy), bilerpU8(p00[3], p10[3], p01[3], p11[3], fx, fy)
}

func sampleRGBA8Nearest(pix []byte, stride int, sb sampleBox, su, sv float32) (r, g, b, a float32) {
	off := min(max(fastFloor32(sv), sb.minY), sb.maxY)*stride + min(max(fastFloor32(su), sb.minX), sb.maxX)*4
	return float32(pix[off+0]) * inv255, float32(pix[off+1]) * inv255, float32(pix[off+2]) * inv255, float32(pix[off+3]) * inv255
}

func sampleImage(img gpu.ImageEntry, sb sampleBox, su, sv float32, nearest bool) (r, g, b, a float32) {
	if img.Format == gpu.FormatA8 {
		cov := sampleChannelBox(img.Pix, img.Stride, 1, 0, sb, su, sv, nearest)
		return cov, cov, cov, cov
	}
	if nearest {
		r, g, b, a = sampleRGBA8Nearest(img.Pix, img.Stride, sb, su, sv)
	} else {
		r, g, b, a = sampleRGBA8Box(img.Pix, img.Stride, sb, su, sv)
	}
	if img.Format == gpu.FormatBGRA8Premul {
		r, b = b, r
	}
	return r, g, b, a
}

func sampleNV12(
	yPix []byte, yStride int, uvPix []byte, uvStride int,
	ySB, uvSB sampleBox, su, sv, uvScaleX, uvScaleY float32,
	nearest bool, cs gpu.YCbCrColorSpace, rng gpu.YCbCrRange,
) (r, g, b, a float32) {
	yVal := sampleChannelBox(yPix, yStride, 1, 0, ySB, su, sv, nearest)
	cbVal := sampleChannelBox(uvPix, uvStride, 2, 0, uvSB, su*uvScaleX, sv*uvScaleY, nearest)
	crVal := sampleChannelBox(uvPix, uvStride, 2, 1, uvSB, su*uvScaleX, sv*uvScaleY, nearest)
	y, cb, cr := yVal, cbVal-0.5, crVal-0.5
	if rng != gpu.YCbCrRangeFull {
		y = clamp01((yVal - 16.0/255.0) * (255.0 / 219.0))
		cb, cr = (cbVal-128.0/255.0)*(255.0/224.0), (crVal-128.0/255.0)*(255.0/224.0)
	}
	switch cs {
	case gpu.YCbCrBT601:
		r, g, b = y+1.402*cr, y-0.34413629*cb-0.71413629*cr, y+1.772*cb
	case gpu.YCbCrBT2020:
		r, g, b = y+1.4746*cr, y-0.16455313*cb-0.57135313*cr, y+1.8814*cb
	default:
		r, g, b = y+1.5748*cr, y-0.18732427*cb-0.46812427*cr, y+1.8556*cb
	}
	return clamp01(r), clamp01(g), clamp01(b), 1
}

func resolveAtlasPage(pa *atlas.PagedAtlas, pageID uint16) (*atlas.Page, []byte, bool) {
	if pa == nil {
		return nil, nil, false
	}
	pg := pa.Page(atlas.PageID(pageID))
	if pg == nil || !pg.Active() || pg.W <= 0 || pg.H <= 0 || pg.Pixels() == nil {
		return nil, nil, false
	}
	return pg, pg.Pixels(), true
}

func (r *Renderer) rasterizeGlyphRect(
	sc *scene.GPUScene, tgt *renderTarget, res gpu.Resources,
	xf scene.TransformGPU, clipIdx int32, zB, scale float32,
	gx, gy, gw, gh float32, uvRect [4]float32,
	page uint16, atlasKind scene.AtlasKind, ink [4]float32, isEmoji, snapText, nearest bool,
) {
	if gw <= 0 || gh <= 0 || uvRect[2] <= 0 || uvRect[3] <= 0 {
		return
	}
	unitScale := math.Abs(float64(xf.H[0][0]-1)) < 1e-4 && math.Abs(float64(xf.H[1][1]-1)) < 1e-4
	if snapText && xf.IsAxisAligned != 0 && xf.IsPersp == 0 && unitScale {
		gx, gy = float32(math.Round(float64(gx*scale)))/scale, float32(math.Round(float64(gy*scale)))/scale
	}
	if res.AtlasLocker != nil {
		res.AtlasLocker.Lock()
		defer res.AtlasLocker.Unlock()
	}
	pa := res.AtlasFor(atlasKind)
	if pa == nil && isEmoji {
		pa = res.ColorAtlas
	}
	pg, pix, ok := resolveAtlasPage(pa, page)
	if !ok {
		return
	}
	u0, v0, uw, vh := normalizeUVRect(uvRect[0], uvRect[1], uvRect[2], uvRect[3], pg.W, pg.H, true)
	sb, sbOK := makeSampleBox(pg.W, pg.H, u0, v0, uw, vh)
	if !sbOK {
		return
	}
	bounds := projectLocalToPixelRect(xf, geom.RectF{X: float64(gx - xf.InvScaleMax), Y: float64(gy - xf.InvScaleMax), W: float64(gw + 2*xf.InvScaleMax), H: float64(gh + 2*xf.InvScaleMax)}, scale, tgt.rect())
	pStride, ch := pg.W*pg.BPP, 0
	if pg.BPP == 4 {
		ch = 3
	}
	invScale, invGW, invGH, ox := 1.0/scale, 1.0/gw, 1.0/gh, tgt.originX
	for py := bounds.Min.Y; py < bounds.Max.Y; py++ {
		row := tgt.rowAt(py)
		for px := bounds.Min.X; px < bounds.Max.X; px++ {
			lx, ly, clipCov, okU := evalPixelClipAndLocal(sc, tgt, xf, clipIdx, zB, px, py, invScale, scale)
			if !okU {
				continue
			}
			rx, ry := (lx-gx)*invGW, (ly-gy)*invGH
			if rx < 0 || rx > 1 || ry < 0 || ry > 1 {
				continue
			}
			su, sv := u0+rx*uw, v0+ry*vh
			var sr, sg, sbC, sa float32
			if isEmoji && pg.BPP == 4 {
				if nearest {
					sr, sg, sbC, sa = sampleRGBA8Nearest(pix, pStride, sb, su, sv)
				} else {
					sr, sg, sbC, sa = sampleRGBA8Box(pix, pStride, sb, su, sv)
				}
				a := ink[3] * clipCov
				sr, sg, sbC, sa = sr*a, sg*a, sbC*a, sa*a
			} else {
				cov := sampleChannelBox(pix, pStride, pg.BPP, ch, sb, su, sv, nearest)
				if cov <= 0 {
					continue
				}
				// Unified stem-darkening grayscale curve (ADR-006 / Exp E2 / VK-5).
				m := float32(math.Pow(float64(cov), 0.84)) * clipCov
				sr, sg, sbC, sa = ink[0]*m, ink[1]*m, ink[2]*m, ink[3]*m
			}
			if sa > 0 || sr > 0 || sg > 0 || sbC > 0 {
				blendOverPremul(row[(px-ox)*4:], sr, sg, sbC, sa)
				tgt.depth[tgt.depthIndex(px, py)] = zB
			}
		}
	}
}

func (r *Renderer) drawGlyph(sc *scene.GPUScene, tgt *renderTarget, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, aux uint8, zB float32, res gpu.Resources, scale float32) {
	ink := resolveItemColor(it, flags, paramID, sc.Params)
	ak := scene.AtlasKind(aux)
	isEmoji := flags&scene.FlagColorEmoji != 0 || ak == scene.AtlasColor
	if isEmoji && ak == scene.AtlasMask {
		ak = scene.AtlasColor
	}
	r.rasterizeGlyphRect(sc, tgt, res, xf, it.ClipIdx, zB, scale,
		it.Geom[0], it.Geom[1], it.Geom[2], it.Geom[3], it.Param,
		uint16(max(it.Extra0, 0)), ak, ink, isEmoji, flags&scene.FlagSnapText != 0, flags&scene.FlagFilterNearest != 0)
}

func (r *Renderer) drawGlyphRun(sc *scene.GPUScene, tgt *renderTarget, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, zB float32, res gpu.Resources, scale float32, stats *gpu.FrameStats) {
	glyphStart, chunkLen, gScale := int(math.Float32bits(it.Param[0])), int(it.Param[1]), it.Param[2]
	if chunkLen <= 0 {
		chunkLen = int(it.Geom[3])
	}
	if glyphStart < 0 || chunkLen <= 0 || glyphStart+chunkLen > len(sc.Glyphs) {
		return
	}
	if gScale <= 0 {
		gScale = 1
	}
	ink, snapText, nearest := resolveItemColor(it, flags, paramID, sc.Params), flags&scene.FlagSnapText != 0, flags&scene.FlagFilterNearest != 0
	for sub := range chunkLen {
		gi := sc.Glyphs[glyphStart+sub]
		if int(gi.MetricIdx) >= len(sc.GlyphMetrics) {
			continue
		}
		stats.Instances++
		gm := sc.GlyphMetrics[gi.MetricIdx]
		page := uint16(gm.Page)
		if page == 0 && it.Extra0 > 0 {
			page = uint16(it.Extra0)
		}
		ak := scene.AtlasKind(gm.AtlasKind)
		isEmoji := (scene.ItemFlags(gi.Flags)&scene.FlagColorEmoji != 0) || ak == scene.AtlasColor
		if isEmoji && ak == scene.AtlasMask {
			ak = scene.AtlasColor
		}
		r.rasterizeGlyphRect(sc, tgt, res, xf, it.ClipIdx, zB, scale,
			it.Geom[0]+float32(gi.DXQ4)*0.0625*gScale, it.Geom[1]+float32(gi.DYQ4)*0.0625*gScale,
			gm.W*gScale, gm.H*gScale, [4]float32{gm.U0, gm.V0, gm.DU, gm.DV}, page, ak, ink, isEmoji, snapText, nearest)
	}
}

func (r *Renderer) drawImage(sc *scene.GPUScene, tgt *renderTarget, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, aux uint8, zB float32, res gpu.Resources, scale float32) {
	bounds := itemPixelBounds(it, xf, 1.5*xf.InvScaleMax, scale, tgt.rect())
	tint := resolveItemColor(it, flags, paramID, sc.Params)
	if bounds.Empty() || (tint[3] <= 0 && tint[0] <= 0 && tint[1] <= 0 && tint[2] <= 0) {
		return
	}
	assetID := uint16(paramID)
	if flags&scene.FlagParamColor != 0 || assetID == 0 {
		assetID = uint16(aux)
	}
	nearest := flags&scene.FlagFilterNearest != 0
	var samp texSampler
	if flags&scene.FlagExternalTex != 0 {
		samp = makeExternalTexSampler(res.Textures, assetID, it.Param, nearest)
	} else if res.Images != nil {
		if entry, ok := res.Images.Get(assetID, res.Images.Frame()); ok {
			samp = makeImageSampler(entry, it.Param, false, nearest)
		}
	} else if res.ColorAtlas != nil {
		if res.AtlasLocker != nil {
			res.AtlasLocker.Lock()
			defer res.AtlasLocker.Unlock()
		}
		if pg, pix, ok := resolveAtlasPage(res.ColorAtlas, uint16(aux)); ok && pg.BPP == 4 {
			samp = makeImageSampler(gpu.ImageEntry{Pix: pix, Width: pg.W, Height: pg.H, Stride: pg.W * 4, Format: gpu.FormatRGBA8Premul}, it.Param, true, nearest)
		}
	}
	if !samp.ready {
		return
	}
	hasSDF := it.Extra0 != 0 || flags&(scene.FlagRadii4Packed|scene.FlagSquircle|scene.FlagBevel) != 0
	pxScale, invScale, invW, invH, ox := scale/max(xf.InvScaleMax, 1e-4), 1.0/scale, 1.0/max(it.Geom[2], 1e-6), 1.0/max(it.Geom[3], 1e-6), tgt.originX
	for py := bounds.Min.Y; py < bounds.Max.Y; py++ {
		row := tgt.rowAt(py)
		for px := bounds.Min.X; px < bounds.Max.X; px++ {
			lx, ly, clipCov, okU := evalPixelClipAndLocal(sc, tgt, xf, it.ClipIdx, zB, px, py, invScale, scale)
			if !okU {
				continue
			}
			edgeCov := float32(1)
			if hasSDF {
				edgeCov = clamp01(0.5 - evalItemBoxSDF(it, flags, lx, ly)*pxScale)
			} else if lx < it.Geom[0] || lx >= it.Geom[0]+it.Geom[2] || ly < it.Geom[1] || ly >= it.Geom[1]+it.Geom[3] {
				edgeCov = 0
			}
			if edgeCov <= 0 {
				continue
			}
			c := samp.sampleNormalized((lx-it.Geom[0])*invW, (ly-it.Geom[1])*invH)
			m := edgeCov * clipCov
			if sr, sg, sbC, sa := c[0]*tint[0]*m, c[1]*tint[1]*m, c[2]*tint[2]*m, c[3]*tint[3]*m; sa > 0 || sr > 0 || sg > 0 || sbC > 0 {
				blendOverPremul(row[(px-ox)*4:], sr, sg, sbC, sa)
				tgt.depth[tgt.depthIndex(px, py)] = zB
			}
		}
	}
}
