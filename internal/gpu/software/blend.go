package software

import (
	"encoding/binary"
	"image"
	"math"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

const inv255 = float32(1.0 / 255.0)

// preparedLayer caches layer-invariant transforms and clip geometry per batch.
type preparedLayer struct {
	layer          scene.LayerGPU
	inv            [6]float32
	invOK          bool
	is3D           bool
	xform3D        scene.Transform3DGPU
	axisAligned    bool
	clipTier       scene.ClipTier
	hasClip        bool
	hasRoundedClip  bool
	clipCornerStyle uint8
	hasClipChain    bool
	scale           float32
	invScale        float32
	clips           []scene.ClipNodeGPU
	shapeAtlas      *atlas.PagedAtlas
	clipPixRect     image.Rectangle // broad bounds for primitivePixelBounds
	scissorRect     image.Rectangle // pixel-center range inside ClipBounds
	clipCX          float32
	clipCY          float32
	clipHX          float32
	clipHY          float32
	clipRadii       [4]float32
	clipSafe        image.Rectangle // interior safe bounds where ClipRoundedSDF == 1
}

const (
	cornerCircular uint8 = iota
	cornerSquircle
	cornerBevel
)

func cornerStyleFromPrimFlags(flags scene.PrimitiveFlags) uint8 {
	if flags&scene.PrimFlagBevel != 0 {
		return cornerBevel
	}
	if flags&scene.PrimFlagSquircle != 0 {
		return cornerSquircle
	}
	return cornerCircular
}

func cornerStyleFromLayerFlags(flags uint16) uint8 {
	if flags&scene.LayerGPUFlagBevelClip != 0 {
		return cornerBevel
	}
	if flags&scene.LayerGPUFlagSquircleClip != 0 {
		return cornerSquircle
	}
	return cornerCircular
}

func cornerStyleFromClipNodeFlags(flags uint16) uint8 {
	if flags&scene.ClipNodeFlagBevel != 0 {
		return cornerBevel
	}
	if flags&scene.ClipNodeFlagSquircle != 0 {
		return cornerSquircle
	}
	return cornerCircular
}

func prepareLayer(layer scene.LayerGPU, xforms3D []scene.Transform3DGPU, scale float32, targetRect image.Rectangle, clips []scene.ClipNodeGPU, res gpu.Resources) preparedLayer {
	var inv [6]float32
	var ok bool
	var is3D bool
	var x3d scene.Transform3DGPU
	var axisAligned bool
	if layer.IsTransform3D() {
		idx := int(layer.Transform[0])
		if idx >= 0 && idx < len(xforms3D) {
			t3d := xforms3D[idx]
			if (!layer.BackfaceCull() || t3d.Meta[0] > 0) && t3d.Meta[1] != 0 {
				is3D = true
				x3d = t3d
				ok = true
			}
		}
	} else {
		inv, ok = invertTransformPx(layer.Transform, scale)
		axisAligned = layer.Transform[1] == 0 && layer.Transform[2] == 0 && layer.Transform[0] == 1 && layer.Transform[3] == 1
	}
	tier := layer.ClipTier()
	hasChain := layer.HasClipChain() && layer.ClipAux != scene.ClipNodeNone && int(layer.ClipAux) < len(clips)
	pl := preparedLayer{
		layer:        layer,
		inv:          inv,
		invOK:        ok,
		is3D:         is3D,
		xform3D:      x3d,
		axisAligned:  axisAligned,
		clipTier:     tier,
		hasClipChain: hasChain,
		scale:        scale,
		invScale:     1.0 / scale,
		clips:        clips,
		shapeAtlas:   res.ShapeAtlas,
	}
	if tier == scene.ClipNone && !hasChain {
		pl.scissorRect = targetRect
		pl.clipSafe = pl.scissorRect
		return pl
	}
	pl.hasClip = true
	cx := layer.ClipBounds[0] * scale
	cy := layer.ClipBounds[1] * scale
	cw := layer.ClipBounds[2] * scale
	ch := layer.ClipBounds[3] * scale
	if cw <= 0 || ch <= 0 {
		if tier == scene.ClipNone && hasChain {
			pl.scissorRect = targetRect
			pl.clipPixRect = pl.scissorRect
			pl.clipSafe = pl.scissorRect
		}
		return pl
	}
	cx1 := cx + cw
	cy1 := cy + ch
	if hasChain {
		pl.clipPixRect = image.Rect(
			int(math.Floor(float64(cx-0.5))),
			int(math.Floor(float64(cy-0.5))),
			int(math.Ceil(float64(cx1+0.5))),
			int(math.Ceil(float64(cy1+0.5))),
		)
		pl.scissorRect = pl.clipPixRect.Intersect(targetRect)
		pl.clipSafe = image.Rectangle{}
		return pl
	}
	pl.clipPixRect = image.Rect(
		int(math.Floor(float64(cx))),
		int(math.Floor(float64(cy))),
		int(math.Ceil(float64(cx1))),
		int(math.Ceil(float64(cy1))),
	)
	pl.scissorRect = image.Rect(
		max(targetRect.Min.X, int(math.Ceil(float64(cx-0.5)))),
		max(targetRect.Min.Y, int(math.Ceil(float64(cy-0.5)))),
		min(targetRect.Max.X, int(math.Floor(float64(cx1-0.5)))+1),
		min(targetRect.Max.Y, int(math.Floor(float64(cy1-0.5)))+1),
	)
	if tier == scene.ClipRoundedSDF || (tier == scene.ClipStencil && (layer.ClipRadii[0] > 0 || layer.ClipRadii[1] > 0 || layer.ClipRadii[2] > 0 || layer.ClipRadii[3] > 0)) {
		pl.hasRoundedClip = true
		pl.clipCornerStyle = cornerStyleFromLayerFlags(layer.Flags)
		pl.clipHX = cw * 0.5
		pl.clipHY = ch * 0.5
		pl.clipCX = cx + pl.clipHX
		pl.clipCY = cy + pl.clipHY
		pl.clipRadii = scaleArr4(layer.ClipRadii, scale)
		maxR := max(max(pl.clipRadii[0], pl.clipRadii[1]), max(pl.clipRadii[2], pl.clipRadii[3]))
		maxR = min(maxR, min(pl.clipHX, pl.clipHY))
		pl.clipSafe = image.Rect(
			max(targetRect.Min.X, int(math.Ceil(float64(cx+maxR)))),
			max(targetRect.Min.Y, int(math.Ceil(float64(cy+maxR)))),
			min(targetRect.Max.X, int(math.Floor(float64(cx1-maxR)))),
			min(targetRect.Max.Y, int(math.Floor(float64(cy1-maxR)))),
		)
	} else {
		pl.clipSafe = pl.scissorRect
	}
	return pl
}

func evalPreparedLayerClip(pl *preparedLayer, px, py int, fpx, fpy float32) float32 {
	if !pl.hasClip {
		return 1
	}
	if px < pl.scissorRect.Min.X || px >= pl.scissorRect.Max.X || py < pl.scissorRect.Min.Y || py >= pl.scissorRect.Max.Y {
		return 0
	}
	if pl.hasClipChain {
		return evalClipChain(pl, fpx, fpy)
	}
	if pl.clipTier == scene.ClipA8Mask {
		cb := pl.layer.ClipBounds
		return evalClipNodeA8Mask(pl.shapeAtlas, pl.layer.ClipAux, cb[0], cb[1], cb[2], cb[3], fpx*pl.invScale, fpy*pl.invScale, pl.scale)
	}
	if !pl.hasRoundedClip {
		return 1
	}
	if px >= pl.clipSafe.Min.X && px < pl.clipSafe.Max.X && py >= pl.clipSafe.Min.Y && py < pl.clipSafe.Max.Y {
		return 1
	}
	d := sdBox(fpx-pl.clipCX, fpy-pl.clipCY, pl.clipHX, pl.clipHY, pl.clipRadii, pl.clipCornerStyle)
	return clamp01(0.5 - d)
}

func evalClipChain(pl *preparedLayer, fpx, fpy float32) float32 {
	wx := fpx * pl.invScale
	wy := fpy * pl.invScale
	cov := float32(1)
	idx := pl.layer.ClipAux
	clips := pl.clips
	scale := pl.scale
	for step := 0; step < 8 && idx != scene.ClipNodeNone && int(idx) < len(clips); step++ {
		node := &clips[idx]
		ix := node.InvXform
		lx := ix[0]*wx + ix[2]*wy + ix[4]
		ly := ix[1]*wx + ix[3]*wy + ix[5]

		bx, by, bw, bh := node.Bounds[0], node.Bounds[1], node.Bounds[2], node.Bounds[3]
		var nodeCov float32
		switch scene.ClipTier(node.Tier) {
		case scene.ClipScissor:
			if bw <= 0 || bh <= 0 {
				return 0
			}
			sd := max(max(bx-lx, lx-(bx+bw)), max(by-ly, ly-(by+bh)))
			nodeCov = clamp01(0.5 - sd*scale)
		case scene.ClipRoundedSDF:
			if bw <= 0 || bh <= 0 {
				return 0
			}
			hx := bw * 0.5
			hy := bh * 0.5
			d := sdBox(lx-(bx+hx), ly-(by+hy), hx, hy, node.Radii, cornerStyleFromClipNodeFlags(node.Flags))
			nodeCov = clamp01(0.5 - d*scale)
		case scene.ClipA8Mask:
			nodeCov = evalClipNodeA8Mask(pl.shapeAtlas, node.Aux, bx, by, bw, bh, lx, ly, scale)
		default:
			nodeCov = 1
		}
		cov *= nodeCov
		if cov <= 0 {
			return 0
		}
		idx = node.ParentIndex
	}
	return cov
}

func evalClipNodeA8Mask(pa *atlas.PagedAtlas, slot uint16, bx, by, bw, bh, lx, ly, scale float32) float32 {
	if bw <= 0 || bh <= 0 {
		if _, _, ok := resolveAtlasPage(pa, slot); !ok {
			return 1
		}
		return 0
	}
	sd := max(max(bx-lx, lx-(bx+bw)), max(by-ly, ly-(by+bh)))
	rectCov := clamp01(0.5 - sd*scale)
	if rectCov <= 0 {
		return 0
	}
	pg, pix, ok := resolveAtlasPage(pa, slot)
	if !ok {
		return rectCov
	}
	tx := clamp01((lx - bx) / bw)
	ty := clamp01((ly - by) / bh)
	su := tx * float32(pg.W)
	sv := ty * float32(pg.H)
	ch := 0
	if pg.BPP == 4 {
		ch = 3
	}
	sb := sampleBox{minX: 0, minY: 0, maxX: pg.W - 1, maxY: pg.H - 1}
	return rectCov * sampleA8Box(pix, pg.W*pg.BPP, pg.BPP, ch, sb, su, sv)
}

func (pl *preparedLayer) unprojectPx(fpx, fpy float32) (lxPx, lyPx float32, ok bool) {
	if !pl.is3D {
		lx, ly := transformPt(pl.inv, fpx, fpy)
		return lx, ly, true
	}
	lx, ly, okU := scene.UnprojectPoint(pl.xform3D, fpx*pl.invScale, fpy*pl.invScale)
	if !okU {
		return 0, 0, false
	}
	return lx * pl.scale, ly * pl.scale, true
}

func (pl *preparedLayer) localPxFromRow(fpx, fpy, lxBase, lyBase float32) (lx, ly float32, ok bool) {
	if pl.is3D {
		return pl.unprojectPx(fpx, fpy)
	}
	return pl.inv[0]*fpx + lxBase, pl.inv[1]*fpx + lyBase, true
}

func (pl *preparedLayer) sdfAAFromStep(d0, ddx, ddy float32) float32 {
	if !pl.is3D {
		return 1.0
	}
	aa := float32(math.Hypot(float64(ddx), float64(ddy)))
	if aa < 1e-4 {
		return 1e-4
	}
	return aa
}

func (pl *preparedLayer) sdfBoxAA(lx, ly, fpx, fpy, cx, cy, hx, hy float32, radii [4]float32, cs uint8) (dist, aa float32) {
	dist = sdBox(lx-cx, ly-cy, hx, hy, radii, cs)
	if !pl.is3D {
		return dist, 1.0
	}
	const step = 0.0625
	const invStep = 16.0
	var dx, dy float32
	if lx1, ly1, ok1 := pl.unprojectPx(fpx+step, fpy); ok1 {
		dx = (sdBox(lx1-cx, ly1-cy, hx, hy, radii, cs) - dist) * invStep
	}
	if lx2, ly2, ok2 := pl.unprojectPx(fpx, fpy+step); ok2 {
		dy = (sdBox(lx2-cx, ly2-cy, hx, hy, radii, cs) - dist) * invStep
	}
	return dist, pl.sdfAAFromStep(dist, dx, dy)
}

func primitivePixelBounds(p *scene.Primitive, pl *preparedLayer, scale, expandPx float32) image.Rectangle {
	x, y, w, h := p.Bounds[0], p.Bounds[1], p.Bounds[2], p.Bounds[3]
	if w <= 0 || h <= 0 {
		return image.Rectangle{}
	}
	expandDIP := expandPx / scale
	lx0 := x - expandDIP
	ly0 := y - expandDIP
	lx1 := x + w + expandDIP
	ly1 := y + h + expandDIP

	var minX, minY, maxX, maxY float32
	if pl.is3D {
		wb, ok := scene.ProjectRect(pl.xform3D.M, driver.RectF{
			X: float64(lx0),
			Y: float64(ly0),
			W: float64(lx1 - lx0),
			H: float64(ly1 - ly0),
		})
		if !ok {
			return image.Rectangle{}
		}
		minX = float32(wb.X) * scale
		minY = float32(wb.Y) * scale
		maxX = float32(wb.X+wb.W) * scale
		maxY = float32(wb.Y+wb.H) * scale
	} else {
		t := pl.layer.Transform
		p0x, p0y := transformPt(t, lx0, ly0)
		p1x, p1y := transformPt(t, lx1, ly0)
		p2x, p2y := transformPt(t, lx1, ly1)
		p3x, p3y := transformPt(t, lx0, ly1)

		minX = min(min(p0x, p1x), min(p2x, p3x)) * scale
		minY = min(min(p0y, p1y), min(p2y, p3y)) * scale
		maxX = max(max(p0x, p1x), max(p2x, p3x)) * scale
		maxY = max(max(p0y, p1y), max(p2y, p3y)) * scale
	}

	pad := 0
	if expandPx > 0 {
		pad = 1
	}
	rect := image.Rect(
		int(math.Floor(float64(minX)))-pad,
		int(math.Floor(float64(minY)))-pad,
		int(math.Ceil(float64(maxX)))+pad,
		int(math.Ceil(float64(maxY)))+pad,
	)

	if pl.hasClip {
		rect = rect.Intersect(pl.clipPixRect)
	}
	return rect
}

func fillSpanOpaqueRGBA(dst []byte, r, g, b uint8) {
	n := len(dst) / 4
	if n <= 0 {
		return
	}
	dst = dst[:n*4]
	px := uint32(r) | uint32(g)<<8 | uint32(b)<<16 | 0xFF000000
	px64 := uint64(px) | uint64(px)<<32

	if len(dst) <= 64 {
		off := 0
		for ; off+8 <= len(dst); off += 8 {
			binary.LittleEndian.PutUint64(dst[off:], px64)
		}
		if off < len(dst) {
			binary.LittleEndian.PutUint32(dst[off:], px)
		}
		return
	}

	_ = dst[31]
	binary.LittleEndian.PutUint64(dst[0:], px64)
	binary.LittleEndian.PutUint64(dst[8:], px64)
	binary.LittleEndian.PutUint64(dst[16:], px64)
	binary.LittleEndian.PutUint64(dst[24:], px64)
	filled := 32
	for filled < len(dst) {
		filled += copy(dst[filled:], dst[:filled])
	}
}

func blendSpanPremulRGBA(dst []byte, sr, sg, sb, sa float32) {
	if sa <= 0 && sr <= 0 && sg <= 0 && sb <= 0 {
		return
	}
	if sa >= 1 {
		fillSpanOpaqueRGBA(dst, toUint8(sr), toUint8(sg), toUint8(sb))
		return
	}
	blendSpanPremulRGBAFrom(dst, dst, sr, sg, sb, sa)
}

func blendSpanPremulRGBAFrom(dst, src []byte, sr, sg, sb, sa float32) {
	n := len(dst) / 4
	if n <= 0 {
		return
	}
	dst = dst[:n*4]
	src = src[:n*4]
	_ = dst[len(dst)-1]
	_ = src[len(src)-1]

	invAFix := uint32(clamp01(1.0-sa)*65536.0 + 0.5)
	srFix := uint32(clamp01(sr)*255.0*65536.0 + 32768.0)
	sgFix := uint32(clamp01(sg)*255.0*65536.0 + 32768.0)
	sbFix := uint32(clamp01(sb)*255.0*65536.0 + 32768.0)
	saFix := uint32(clamp01(sa)*255.0*65536.0 + 32768.0)

	for off := 0; off < len(dst); off += 4 {
		r := min((uint32(src[off+0])*invAFix+srFix)>>16, 255)
		g := min((uint32(src[off+1])*invAFix+sgFix)>>16, 255)
		b := min((uint32(src[off+2])*invAFix+sbFix)>>16, 255)
		a := min((uint32(src[off+3])*invAFix+saFix)>>16, 255)
		dst[off+0] = uint8(r)
		dst[off+1] = uint8(g)
		dst[off+2] = uint8(b)
		dst[off+3] = uint8(a)
	}
}

func blendOverPremul(dst []byte, sr, sg, sb, sa float32) {
	if sa <= 0 && sr <= 0 && sg <= 0 && sb <= 0 {
		return
	}
	if sa >= 1 {
		dst[0] = toUint8(sr)
		dst[1] = toUint8(sg)
		dst[2] = toUint8(sb)
		dst[3] = 255
		return
	}
	_ = dst[3]
	invAFix := uint32(clamp01(1.0-sa)*65536.0 + 0.5)
	srFix := uint32(clamp01(sr)*255.0*65536.0 + 32768.0)
	sgFix := uint32(clamp01(sg)*255.0*65536.0 + 32768.0)
	sbFix := uint32(clamp01(sb)*255.0*65536.0 + 32768.0)
	saFix := uint32(clamp01(sa)*255.0*65536.0 + 32768.0)

	r := min((uint32(dst[0])*invAFix+srFix)>>16, 255)
	g := min((uint32(dst[1])*invAFix+sgFix)>>16, 255)
	b := min((uint32(dst[2])*invAFix+sbFix)>>16, 255)
	a := min((uint32(dst[3])*invAFix+saFix)>>16, 255)
	dst[0] = uint8(r)
	dst[1] = uint8(g)
	dst[2] = uint8(b)
	dst[3] = uint8(a)
}

// blendSubpixelOverPremul performs per-channel LCD subpixel blending using
// premultiplied ink and normalized per-channel coverage (mr, mg, mb) scaled by clipCov.
func blendSubpixelOverPremul(dst []byte, ink gpu.ColorF, mr, mg, mb, clipCov float32) {
	ma := max(mr, max(mg, mb))
	if ma <= 0 || clipCov <= 0 || (ink[3] <= 0 && ink[0] <= 0 && ink[1] <= 0 && ink[2] <= 0) {
		return
	}
	cR := mr * clipCov
	cG := mg * clipCov
	cB := mb * clipCov
	cA := ma * clipCov

	invRFix := uint32(clamp01(1.0-ink[3]*cR)*65536.0 + 0.5)
	invGFix := uint32(clamp01(1.0-ink[3]*cG)*65536.0 + 0.5)
	invBFix := uint32(clamp01(1.0-ink[3]*cB)*65536.0 + 0.5)
	invAFix := uint32(clamp01(1.0-ink[3]*cA)*65536.0 + 0.5)

	srFix := uint32(clamp01(ink[0]*cR)*255.0*65536.0 + 32768.0)
	sgFix := uint32(clamp01(ink[1]*cG)*255.0*65536.0 + 32768.0)
	sbFix := uint32(clamp01(ink[2]*cB)*255.0*65536.0 + 32768.0)
	saFix := uint32(clamp01(ink[3]*cA)*255.0*65536.0 + 32768.0)

	_ = dst[3]
	dst[0] = uint8(min((uint32(dst[0])*invRFix+srFix)>>16, 255))
	dst[1] = uint8(min((uint32(dst[1])*invGFix+sgFix)>>16, 255))
	dst[2] = uint8(min((uint32(dst[2])*invBFix+sbFix)>>16, 255))
	dst[3] = uint8(min((uint32(dst[3])*invAFix+saFix)>>16, 255))
}

func transformPt(t [6]float32, x, y float32) (float32, float32) {
	return t[0]*x + t[2]*y + t[4], t[1]*x + t[3]*y + t[5]
}

func invertTransformPx(t [6]float32, scale float32) ([6]float32, bool) {
	a, b, c, d, tx, ty := t[0], t[1], t[2], t[3], t[4]*scale, t[5]*scale
	det := a*d - b*c
	if det == 0 {
		return [6]float32{}, false
	}
	invDet := 1.0 / det
	ia := d * invDet
	ib := -b * invDet
	ic := -c * invDet
	id := a * invDet
	itx := -(ia*tx + ic*ty)
	ity := -(ib*tx + id*ty)
	return [6]float32{ia, ib, ic, id, itx, ity}, true
}

func scaleArr4(v [4]float32, s float32) [4]float32 {
	return [4]float32{v[0] * s, v[1] * s, v[2] * s, v[3] * s}
}

func selectClampedCornerRadius(px, py, hx, hy float32, r [4]float32) float32 {
	var rad float32
	if px >= 0 {
		if py < 0 {
			rad = r[1] // top-right
		} else {
			rad = r[2] // bottom-right
		}
	} else {
		if py < 0 {
			rad = r[0] // top-left
		} else {
			rad = r[3] // bottom-left
		}
	}
	maxR := min(hx, hy)
	if rad > maxR {
		rad = maxR
	}
	if rad < 0 {
		rad = 0
	}
	return rad
}

func sdBevelBox(px, py, hx, hy float32, r [4]float32) float32 {
	rad := selectClampedCornerRadius(px, py, hx, hy, r)
	ax := abs32(px) - hx
	ay := abs32(py) - hy
	if rad <= 1e-4 {
		mx := max(ax, 0)
		my := max(ay, 0)
		return float32(math.Sqrt(float64(mx*mx+my*my))) + min(max(ax, ay), 0)
	}
	qx := ax + rad
	qy := ay + rad
	if ax <= 0 && ay <= 0 && qx+qy <= rad {
		const invSqrt2 = float32(0.70710678)
		return max(max(ax, ay), (qx+qy-rad)*invSqrt2)
	}
	if qx <= 0 || qy <= 0 {
		mx := max(ax, 0)
		my := max(ay, 0)
		return float32(math.Sqrt(float64(mx*mx+my*my)))
	}
	t := clamp01((qx - qy + rad) / (2.0 * rad))
	dx := qx - t*rad
	dy := qy - (1.0-t)*rad
	return float32(math.Sqrt(float64(dx*dx + dy*dy)))
}

func sdBox(px, py, hx, hy float32, r [4]float32, cs uint8) float32 {
	switch cs {
	case cornerCircular:
		return sdRoundedBox(px, py, hx, hy, r)
	case cornerBevel:
		return sdBevelBox(px, py, hx, hy, r)
	}
	rad := selectClampedCornerRadius(px, py, hx, hy, r)
	qx := abs32(px) - hx + rad
	qy := abs32(py) - hy + rad
	if qx > 0 && qy > 0 {
		if rad <= 1e-4 {
			return float32(math.Sqrt(float64(qx*qx+qy*qy))) - rad
		}
		ux := float64(qx / rad)
		uy := float64(qy / rad)
		u2x := ux * ux
		u2y := uy * uy
		s4 := u2x*u2x + u2y*u2y
		if s4 <= 1e-12 {
			return -rad
		}
		g := math.Pow(s4, -0.75) * math.Sqrt(u2x*u2x*u2x+u2y*u2y*u2y)
		if g < 1e-4 {
			g = 1e-4
		}
		return float32(((math.Pow(s4, 0.25) - 1.0) * float64(rad)) / g)
	}
	return max(qx, qy) - rad
}

func sdRoundedBox(px, py, hx, hy float32, r [4]float32) float32 {
	rad := selectClampedCornerRadius(px, py, hx, hy, r)
	qx := abs32(px) - hx + rad
	qy := abs32(py) - hy + rad
	if qx > 0 && qy > 0 {
		return float32(math.Sqrt(float64(qx*qx+qy*qy))) - rad
	}
	return max(qx, qy) - rad
}

// sdPerSideInnerBox evaluates the inner padding-edge SDF for a per-side rounded
// border using CSS elliptical inner corners (max(R-bx, 0), max(R-by, 0)).
func sdPerSideInnerBox(
	px, py, inHX, inHY, outerHX, outerHY float32,
	outerR [4]float32,
	bt, br, bb, bl float32,
	cs uint8,
) float32 {
	bx := bl
	if px >= 0 {
		bx = br
	}
	by := bb
	if py < 0 {
		by = bt
	}
	r := selectClampedCornerRadius(px, py, outerHX, outerHY, outerR)
	rx := min(max(r-bx, 0), inHX)
	ry := min(max(r-by, 0), inHY)

	ex := abs32(px) - inHX
	ey := abs32(py) - inHY
	if rx <= 1e-4 || ry <= 1e-4 {
		mx := max(ex, 0)
		my := max(ey, 0)
		return float32(math.Sqrt(float64(mx*mx+my*my))) + min(max(ex, ey), 0)
	}
	qx := ex + rx
	qy := ey + ry
	if cs == cornerBevel {
		rx64, ry64 := float64(rx), float64(ry)
		if ex <= 0 && ey <= 0 && (qx*ry+qy*rx) <= rx*ry {
			dDiag := float32((float64(qx)*ry64 + float64(qy)*rx64 - rx64*ry64) / math.Hypot(rx64, ry64))
			return max(max(ex, ey), dDiag)
		}
		if qx <= 0 || qy <= 0 {
			mx := max(ex, 0)
			my := max(ey, 0)
			return float32(math.Sqrt(float64(mx*mx + my*my)))
		}
		denom2 := rx64*rx64 + ry64*ry64
		t := clamp01(float32((float64(qx)*rx64 - float64(qy)*ry64 + ry64*ry64) / denom2))
		dx := qx - t*rx
		dy := qy - (1.0-t)*ry
		return float32(math.Sqrt(float64(dx*dx + dy*dy)))
	}
	if qx > 0 && qy > 0 {
		if cs != cornerSquircle {
			if abs32(rx-ry) <= 1e-4 {
				return float32(math.Sqrt(float64(qx*qx+qy*qy))) - rx
			}
			invRX := 1.0 / float64(rx)
			invRY := 1.0 / float64(ry)
			ux := float64(qx) * invRX
			uy := float64(qy) * invRY
			k0 := math.Sqrt(ux*ux + uy*uy)
			if k0 <= 1e-4 {
				return -min(rx, ry)
			}
			kx := ux * invRX
			ky := uy * invRY
			k1 := math.Sqrt(kx*kx + ky*ky)
			if k1 < 1e-12 {
				k1 = 1e-12
			}
			return float32(k0 * (k0 - 1.0) / k1)
		}
		invRX := 1.0 / float64(rx)
		invRY := 1.0 / float64(ry)
		ux := float64(qx) * invRX
		uy := float64(qy) * invRY
		u2x := ux * ux
		u2y := uy * uy
		s4 := u2x*u2x + u2y*u2y
		if s4 <= 1e-12 {
			return -min(rx, ry)
		}
		q4 := math.Sqrt(math.Sqrt(s4))
		gx := u2x * ux * invRX
		gy := u2y * uy * invRY
		g := (q4 / s4) * math.Sqrt(gx*gx+gy*gy)
		if g < 1e-4 {
			g = 1e-4
		}
		return float32((q4 - 1.0) / g)
	}
	return max(ex, ey)
}

func aaInteriorSpanX(area image.Rectangle, fpy, wx0, wx1, wy0, wy1, leftR, rightR, topR, botR, borderW float32) (int, int) {
	var xMin, xMax float32
	if fpy >= wy0+topR && fpy <= wy1-botR {
		xMin, xMax = wx0+borderW, wx1-borderW
	} else {
		xMin, xMax = wx0+max(leftR, borderW), wx1-max(rightR, borderW)
	}
	ix0 := max(area.Min.X, int(math.Ceil(float64(xMin))))
	ix1 := min(area.Max.X, int(math.Floor(float64(xMax))))
	return ix0, ix1
}

func fastFloor32(x float32) int {
	i := int(x)
	if x < float32(i) {
		i--
	}
	return i
}

func toUint8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255.0 + 0.5)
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

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func fract32(v float32) float32 {
	return v - float32(math.Floor(float64(v)))
}

func ignDither(px, py int) float32 {
	n := fract32(52.9829189 * fract32(0.06711056*float32(px)+0.00583715*float32(py)))
	return (n - 0.5) / 255.0
}

func applyDitherPremulRGBA(r, g, b, a float32, px, py int) (float32, float32, float32) {
	d := ignDither(px, py)
	return min(max(r+d, 0), a), min(max(g+d, 0), a), min(max(b+d, 0), a)
}
