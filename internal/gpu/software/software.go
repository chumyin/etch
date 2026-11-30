package software

import (
	"encoding/binary"
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

const inv255 = float32(1.0 / 255.0)

// erfcLUT stores 0.5*erfc(z) sampled uniformly on [0, 4.0] for fast shadow evaluation.
var erfcLUT [513]float32

func init() {
	const step = 4.0 / 512.0
	for i := range erfcLUT {
		erfcLUT[i] = float32(0.5 * math.Erfc(float64(i)*step))
	}
}

// Renderer is the deterministic CPU golden reference backend implementing
// gpu.Renderer and gpu.ReadbackRenderer. Its framebuffer is canonical
// premultiplied RGBA8, converted to BGRA8 only inside damaged regions for
// platform.RenderHost / platform.DamageHost presentation.
type Renderer struct {
	host   platform.RenderHost
	width  int
	height int
	scale  float32

	buf              []byte    // premultiplied RGBA8 (width * height * 4)
	presentBuf       []byte    // premultiplied BGRA8 for RenderHost presentation
	blurSrc          []byte    // packed RGBA8 snapshot for backdrop blur
	blurTmp          []byte    // packed intermediate RGBA8 for separable blur
	blurColSums      []uint32  // reusable column accumulators for row-major boxBlurV
	shadowCovScratch []float32 // reusable 1D coverage cache for axis-aligned shadow bands

	damageScratch [32]image.Rectangle
	dirtyRects    []image.Rectangle
	damageUnion   image.Rectangle

	residency      platform.ResidencyTier
	firstPresented bool
	presentValid   bool
	frameSeq       atomic.Uint64
}

// NewRenderer creates an offscreen CPU software Renderer sized to width x height physical pixels.
func NewRenderer(width, height int, scale float32) *Renderer {
	r := &Renderer{}
	r.Resize(width, height, scale)
	return r
}

// NewHostRenderer creates a CPU software Renderer bound to host for Present().
func NewHostRenderer(host platform.RenderHost) *Renderer {
	r := &Renderer{host: host}
	if host != nil {
		dw, dh, ds := host.Size()
		if ds <= 0 {
			ds = 1
		}
		w := max(int(math.Round(dw*ds)), 1)
		h := max(int(math.Round(dh*ds)), 1)
		r.Resize(w, h, float32(ds))
	} else {
		r.Resize(1, 1, 1)
	}
	return r
}

// Caps reports capabilities of the software golden backend.
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:          gpu.BackendSoftware,
		UnifiedMemory:    true,
		PartialDamage:    true,
		SubpixelText:     true,
		BackdropBlur:     true,
		MaxTextureSize:   16384,
		MaxInFlight:      1,
		HardwareMSAA:     0,
		NativeCompositor: false,
	}
}

// Resize resizes the internal RGBA8 framebuffer when dimensions change.
func (r *Renderer) Resize(width, height int, scale float32) {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	if scale <= 0 {
		scale = 1
	}
	r.scale = scale
	if width == r.width && height == r.height {
		return
	}
	r.width = width
	r.height = height
	r.presentValid = false
	size := width * height * 4
	if size == 0 {
		r.buf = nil
		r.presentBuf = nil
		return
	}
	if cap(r.buf) >= size && cap(r.buf) <= size*2 {
		r.buf = r.buf[:size]
		clear(r.buf)
	} else {
		r.buf = make([]byte, size)
	}
	if cap(r.presentBuf) > size*2 {
		r.presentBuf = nil
	}
}

// SetResidency trims transient blur/present scratch according to residency tier.
func (r *Renderer) SetResidency(tier platform.ResidencyTier) {
	r.residency = tier
	switch tier {
	case platform.ResidencyTier1A, platform.ResidencyTier1B:
		r.blurSrc = nil
		r.blurTmp = nil
		r.blurColSums = nil
		r.shadowCovScratch = nil
	case platform.ResidencyHidden, platform.ResidencyLowMemory:
		r.blurSrc = nil
		r.blurTmp = nil
		r.blurColSums = nil
		r.shadowCovScratch = nil
		r.presentBuf = nil
		r.presentValid = false
	}
}

// Destroy releases internal framebuffers.
func (r *Renderer) Destroy() {
	r.buf = nil
	r.presentBuf = nil
	r.blurSrc = nil
	r.blurTmp = nil
	r.blurColSums = nil
	r.shadowCovScratch = nil
	r.presentValid = false
	r.width = 0
	r.height = 0
}

// Render executes plan into the persistent RGBA8 framebuffer, clipping work to
// plan.DamageRects when !plan.FullDamage.
func (r *Renderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if plan == nil || r.width <= 0 || r.height <= 0 {
		return stats, nil
	}
	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	frame := r.frameSeq.Add(1)
	fullRect := image.Rect(0, 0, r.width, r.height)

	// Build clamped dirty rect slice without heap allocation for <= 32 rects.
	r.dirtyRects = r.damageScratch[:0]
	if plan.FullDamage || plan.BufferAge == 0 {
		r.dirtyRects = append(r.dirtyRects, fullRect)
		stats.FullDamage = true
	} else {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if !clamped.Empty() {
				r.dirtyRects = append(r.dirtyRects, clamped)
			}
		}
		if len(r.dirtyRects) == 0 {
			stats.EncodeNS = time.Since(start).Nanoseconds()
			return stats, nil
		}
	}
	stats.DamageRects = uint32(len(r.dirtyRects))

	var damageUnion image.Rectangle
	for _, dr := range r.dirtyRects {
		if damageUnion.Empty() {
			damageUnion = dr
		} else {
			damageUnion = damageUnion.Union(dr)
		}
	}
	r.damageUnion = damageUnion

	// Skip clearing dirty rects completely covered by an opaque, borderless,
	// non-rounded, axis-aligned background PrimRect in the first visible batch.
	bgCoverRect := firstOpaqueBackgroundCover(plan, scale, r.width, r.height)
	stride := r.width * 4
	for _, dr := range r.dirtyRects {
		if !dr.In(bgCoverRect) {
			clearRectRGBA(r.buf, stride, dr)
		}
	}

	// Render every draw batch clipped to each active damage rectangle.
	for _, batch := range plan.Batches {
		if batch.Range.Count == 0 {
			continue
		}
		if int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}

		startIdx := int(batch.Range.Start)
		endIdx := startIdx + int(batch.Range.Count)
		if startIdx < 0 || endIdx > len(plan.Primitives) {
			continue
		}
		prims := plan.Primitives[startIdx:endIdx]

		stats.Draws++
		stats.Instances += uint32(len(prims))

		pl := prepareLayer(layer, scale, r.width, r.height)
		if !pl.invOK || (pl.hasClip && pl.clipPixRect.Empty()) {
			continue
		}

		for i := range prims {
			p := &prims[i]
			switch p.Kind {
			case scene.PrimRect:
				r.drawRect(p, &pl, plan.Params, scale)
			case scene.PrimShadow:
				r.drawShadow(p, &pl, plan.Params, scale)
			case scene.PrimGlyph:
				r.drawGlyph(p, &pl, plan.Params, res, scale)
			case scene.PrimImage:
				r.drawImage(p, &pl, plan.Params, res, scale, frame)
			case scene.PrimBackdropBlur:
				stats.BlurPasses++
				r.drawBackdropBlur(p, &pl, plan.Params, scale)
			case scene.PrimClipMask:
				r.drawClipMask(p, &pl, plan.Params, res, scale)
			}
		}
	}

	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

func firstOpaqueBackgroundCover(plan *scene.FramePlan, scale float32, width, height int) image.Rectangle {
	for _, batch := range plan.Batches {
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}
		startIdx := int(batch.Range.Start)
		endIdx := startIdx + int(batch.Range.Count)
		if startIdx < 0 || endIdx > len(plan.Primitives) {
			continue
		}
		p := &plan.Primitives[startIdx]
		if layer.Opacity >= 1 &&
			p.Kind == scene.PrimRect &&
			p.Extra[0] <= 0 &&
			p.UVOrRadii[0] <= 0 && p.UVOrRadii[1] <= 0 && p.UVOrRadii[2] <= 0 && p.UVOrRadii[3] <= 0 &&
			layer.ClipTier() <= scene.ClipScissor &&
			layer.Transform[1] == 0 && layer.Transform[2] == 0 &&
			layer.Transform[0] == 1 && layer.Transform[3] == 1 {
			fill := gpu.ResolvePrimitiveColor(*p, plan.Params)
			if fill[3] >= 1 {
				wx0 := (p.Bounds[0] + layer.Transform[4]) * scale
				wy0 := (p.Bounds[1] + layer.Transform[5]) * scale
				wx1 := wx0 + p.Bounds[2]*scale
				wy1 := wy0 + p.Bounds[3]*scale
				if wx1 > wx0 && wy1 > wy0 {
					pl := prepareLayer(layer, scale, width, height)
					cov := image.Rect(
						int(math.Ceil(float64(wx0))),
						int(math.Ceil(float64(wy0))),
						int(math.Floor(float64(wx1))),
						int(math.Floor(float64(wy1))),
					)
					return cov.Intersect(pl.scissorRect)
				}
			}
		}
		break
	}
	return image.Rectangle{}
}

// Present converts damaged regions (or full buffer) to premultiplied BGRA8 and
// presents to the configured RenderHost via DamageHost when supported or PresentPixels.
func (r *Renderer) Present() error {
	host := r.host
	if host == nil || r.width <= 0 || r.height <= 0 || len(r.buf) == 0 {
		return nil
	}
	if len(r.dirtyRects) == 0 {
		return nil
	}
	need := r.width * r.height * 4
	if cap(r.presentBuf) < need || cap(r.presentBuf) > need*2 {
		r.presentBuf = make([]byte, need)
		r.presentValid = false
	} else {
		r.presentBuf = r.presentBuf[:need]
	}

	stride := r.width * 4
	if !r.presentValid {
		rgbaToBGRAMRect(r.presentBuf, r.buf, stride, image.Rect(0, 0, r.width, r.height))
		r.presentValid = true
	} else {
		for _, dr := range r.dirtyRects {
			rgbaToBGRAMRect(r.presentBuf, r.buf, stride, dr)
		}
	}

	if dh, ok := host.(platform.DamageHost); ok && host.Caps().Has(platform.CapNativeDamage) {
		dh.PresentDamage(r.presentBuf, stride, r.width, r.height, r.dirtyRects)
	} else {
		host.PresentPixels(r.presentBuf, stride, r.width, r.height)
	}
	if !r.firstPresented {
		r.firstPresented = true
		host.FirstFrame()
	}
	r.dirtyRects = r.dirtyRects[:0]
	return nil
}

// Readback copies the canonical premultiplied RGBA8 framebuffer into dst (or
// allocates if dst is nil/small) and returns stride, width, height, ok.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if r.width <= 0 || r.height <= 0 || len(r.buf) < r.width*r.height*4 {
		return 0, 0, 0, false
	}
	stride = r.width * 4
	need := stride * r.height
	if len(dst) < need {
		return stride, r.width, r.height, false
	}
	copy(dst[:need], r.buf[:need])
	return stride, r.width, r.height, true
}

// Pixels returns a read-only view of the internal canonical premultiplied RGBA8 buffer.
func (r *Renderer) Pixels() []byte {
	return r.buf
}

// preparedLayer caches layer-invariant transforms and clip geometry per batch.
type preparedLayer struct {
	layer          scene.LayerGPU
	inv            [6]float32
	invOK          bool
	axisAligned    bool
	clipTier       scene.ClipTier
	hasClip        bool
	hasRoundedClip bool
	clipPixRect    image.Rectangle // broad bounds for primitivePixelBounds
	scissorRect    image.Rectangle // pixel-center range inside ClipBounds
	clipCX         float32
	clipCY         float32
	clipHX         float32
	clipHY         float32
	clipRadii      [4]float32
	clipSafe       image.Rectangle // interior safe bounds where ClipRoundedSDF == 1
}

func prepareLayer(layer scene.LayerGPU, scale float32, width, height int) preparedLayer {
	inv, ok := invertTransformPx(layer.Transform, scale)
	tier := layer.ClipTier()
	pl := preparedLayer{
		layer:       layer,
		inv:         inv,
		invOK:       ok,
		axisAligned: layer.Transform[1] == 0 && layer.Transform[2] == 0 && layer.Transform[0] == 1 && layer.Transform[3] == 1,
		clipTier:    tier,
	}
	if tier == scene.ClipNone {
		pl.scissorRect = image.Rect(0, 0, width, height)
		pl.clipSafe = pl.scissorRect
		return pl
	}
	pl.hasClip = true
	cx := layer.ClipBounds[0] * scale
	cy := layer.ClipBounds[1] * scale
	cw := layer.ClipBounds[2] * scale
	ch := layer.ClipBounds[3] * scale
	if cw <= 0 || ch <= 0 {
		return pl
	}
	cx1 := cx + cw
	cy1 := cy + ch
	pl.clipPixRect = image.Rect(
		int(math.Floor(float64(cx))),
		int(math.Floor(float64(cy))),
		int(math.Ceil(float64(cx1))),
		int(math.Ceil(float64(cy1))),
	)
	pl.scissorRect = image.Rect(
		max(0, int(math.Ceil(float64(cx-0.5)))),
		max(0, int(math.Ceil(float64(cy-0.5)))),
		min(width, int(math.Floor(float64(cx1-0.5)))+1),
		min(height, int(math.Floor(float64(cy1-0.5)))+1),
	)
	if tier == scene.ClipRoundedSDF || (tier == scene.ClipStencil && (layer.ClipRadii[0] > 0 || layer.ClipRadii[1] > 0 || layer.ClipRadii[2] > 0 || layer.ClipRadii[3] > 0)) {
		pl.hasRoundedClip = true
		pl.clipHX = cw * 0.5
		pl.clipHY = ch * 0.5
		pl.clipCX = cx + pl.clipHX
		pl.clipCY = cy + pl.clipHY
		pl.clipRadii = scaleArr4(layer.ClipRadii, scale)
		maxR := max32(max32(pl.clipRadii[0], pl.clipRadii[1]), max32(pl.clipRadii[2], pl.clipRadii[3]))
		maxR = min32(maxR, min32(pl.clipHX, pl.clipHY))
		pl.clipSafe = image.Rect(
			max(0, int(math.Ceil(float64(cx+maxR)))),
			max(0, int(math.Ceil(float64(cy+maxR)))),
			min(width, int(math.Floor(float64(cx1-maxR)))),
			min(height, int(math.Floor(float64(cy1-maxR)))),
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
	if !pl.hasRoundedClip {
		return 1
	}
	if px >= pl.clipSafe.Min.X && px < pl.clipSafe.Max.X && py >= pl.clipSafe.Min.Y && py < pl.clipSafe.Max.Y {
		return 1
	}
	d := sdRoundedBox(fpx-pl.clipCX, fpy-pl.clipCY, pl.clipHX, pl.clipHY, pl.clipRadii)
	return clamp01(0.5 - d)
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

	t := pl.layer.Transform
	p0x, p0y := transformPt(t, lx0, ly0)
	p1x, p1y := transformPt(t, lx1, ly0)
	p2x, p2y := transformPt(t, lx1, ly1)
	p3x, p3y := transformPt(t, lx0, ly1)

	minX := min(min(p0x, p1x), min(p2x, p3x)) * scale
	minY := min(min(p0y, p1y), min(p2y, p3y)) * scale
	maxX := max(max(p0x, p1x), max(p2x, p3x)) * scale
	maxY := max(max(p0y, p1y), max(p2y, p3y)) * scale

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

func (r *Renderer) drawRect(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	if pl.axisAligned && pl.clipTier <= scene.ClipScissor {
		r.drawRectAxisAligned(p, pl, params, scale)
		return
	}
	bounds := primitivePixelBounds(p, pl, scale, 1)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	fill := gpu.ResolvePrimitiveColor(*p, params)
	border := gpu.ResolveExtraColor(*p, params)
	borderW := p.Extra[0] * scale
	if p.Flags&scene.PrimFlagHairline != 0 && p.Extra[0] > 0 && borderW < 1 {
		borderW = 1
	}
	if borderW <= 0 {
		border = gpu.ColorF{}
	}
	if fill[3] <= 0 && border[3] <= 0 {
		return
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxLocal := p.Bounds[0]*scale + hx
	cyLocal := p.Bounds[1]*scale + hy
	radii := scaleArr4(p.UVOrRadii, scale)

	inv := pl.inv
	opacity := pl.layer.Opacity
	stride := r.width * 4
	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				dist := sdRoundedBox(lx-cxLocal, ly-cyLocal, hx, hy, radii)
				covOut := clamp01(0.5 - dist)
				if covOut <= 0 {
					continue
				}

				var sr, sg, sb, sa float32
				if borderW > 0 {
					covIn := clamp01(0.5 - (dist + borderW))
					wBorder := max32(covOut-covIn, 0)
					sr = fill[0]*covIn + border[0]*wBorder
					sg = fill[1]*covIn + border[1]*wBorder
					sb = fill[2]*covIn + border[2]*wBorder
					sa = fill[3]*covIn + border[3]*wBorder
				} else {
					sr = fill[0] * covOut
					sg = fill[1] * covOut
					sb = fill[2] * covOut
					sa = fill[3] * covOut
				}
				blendOverPremul(r.buf[rowOff+px*4:], sr*clipCov, sg*clipCov, sb*clipCov, sa*clipCov)
			}
		}
	}
}

func (r *Renderer) drawRectAxisAligned(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	if p.Bounds[2] <= 0 || p.Bounds[3] <= 0 {
		return
	}
	wx0 := (p.Bounds[0] + pl.layer.Transform[4]) * scale
	wy0 := (p.Bounds[1] + pl.layer.Transform[5]) * scale
	wx1 := wx0 + p.Bounds[2]*scale
	wy1 := wy0 + p.Bounds[3]*scale

	bounds := image.Rect(
		int(math.Floor(float64(wx0))),
		int(math.Floor(float64(wy0))),
		int(math.Ceil(float64(wx1))),
		int(math.Ceil(float64(wy1))),
	).Intersect(pl.scissorRect)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	fill := gpu.ResolvePrimitiveColor(*p, params)
	border := gpu.ResolveExtraColor(*p, params)
	borderW := p.Extra[0] * scale
	if p.Flags&scene.PrimFlagHairline != 0 && p.Extra[0] > 0 && borderW < 1 {
		borderW = 1
	}
	if borderW <= 0 {
		borderW = 0
		border = gpu.ColorF{}
	}
	if fill[3] <= 0 && border[3] <= 0 {
		return
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxWorld := wx0 + hx
	cyWorld := wy0 + hy
	radii := scaleArr4(p.UVOrRadii, scale)

	maxR := min32(hx, hy)
	rTL := clampRadius(radii[0], maxR)
	rTR := clampRadius(radii[1], maxR)
	rBR := clampRadius(radii[2], maxR)
	rBL := clampRadius(radii[3], maxR)
	leftR := max32(rTL, rBL)
	rightR := max32(rTR, rBR)
	topR := max32(rTL, rTR)
	botR := max32(rBL, rBR)

	opacity := pl.layer.Opacity
	hasFill := fill[3] > 0
	sr := fill[0] * opacity
	sg := fill[1] * opacity
	sb := fill[2] * opacity
	sa := fill[3] * opacity
	opaque := hasFill && sa >= 1
	uR, uG, uB := toUint8(sr), toUint8(sg), toUint8(sb)

	intY0 := int(math.Ceil(float64(wy0 + borderW)))
	intY1 := int(math.Floor(float64(wy1 - borderW)))
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		spanClipMinY := max(area.Min.Y, intY0)
		spanClipMaxY := min(area.Max.Y, intY1)
		var firstRow []byte

		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride

			innerX0, innerX1 := area.Max.X, area.Min.X
			if py >= spanClipMinY && py < spanClipMaxY {
				var xMin, xMax float32
				if fpy >= wy0+topR && fpy <= wy1-botR {
					xMin, xMax = wx0+borderW, wx1-borderW
				} else {
					xMin, xMax = wx0+max32(leftR, borderW), wx1-max32(rightR, borderW)
				}
				ix0 := max(area.Min.X, int(math.Ceil(float64(xMin))))
				ix1 := min(area.Max.X, int(math.Floor(float64(xMax))))
				if ix0 < ix1 {
					innerX0, innerX1 = ix0, ix1
					if hasFill {
						dstSpan := r.buf[rowOff+ix0*4 : rowOff+ix1*4]
						if opaque {
							if len(firstRow) >= len(dstSpan) {
								copy(dstSpan, firstRow[:len(dstSpan)])
							} else {
								fillSpanOpaqueRGBA(dstSpan, uR, uG, uB)
								firstRow = dstSpan
							}
						} else {
							blendSpanPremulRGBA(dstSpan, sr, sg, sb, sa)
						}
					}
				}
			}

			// Exact analytical edges outside the pure-interior span.
			if innerX0 >= innerX1 {
				drawRectEdgesRange(r.buf[rowOff:], area.Min.X, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
			} else {
				if area.Min.X < innerX0 {
					drawRectEdgesRange(r.buf[rowOff:], area.Min.X, innerX0, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
				}
				if innerX1 < area.Max.X {
					drawRectEdgesRange(r.buf[rowOff:], innerX1, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
				}
			}
		}
	}
}

func drawRectEdgesRange(
	row []byte,
	xStart, xEnd int,
	fpy, cxWorld, cyWorld, hx, hy float32,
	radii [4]float32,
	fill, border gpu.ColorF,
	borderW, opacity float32,
) {
	hasBorder := borderW > 0
	for px := xStart; px < xEnd; px++ {
		fpx := float32(px) + 0.5
		dist := sdRoundedBox(fpx-cxWorld, fpy-cyWorld, hx, hy, radii)
		covOut := clamp01(0.5 - dist)
		if covOut <= 0 {
			continue
		}
		if hasBorder {
			covIn := clamp01(0.5 - (dist + borderW))
			wBorder := max32(covOut-covIn, 0)
			sr := (fill[0]*covIn + border[0]*wBorder) * opacity
			sg := (fill[1]*covIn + border[1]*wBorder) * opacity
			sb := (fill[2]*covIn + border[2]*wBorder) * opacity
			sa := (fill[3]*covIn + border[3]*wBorder) * opacity
			blendOverPremul(row[px*4:], sr, sg, sb, sa)
		} else {
			m := covOut * opacity
			blendOverPremul(row[px*4:], fill[0]*m, fill[1]*m, fill[2]*m, fill[3]*m)
		}
	}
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
	n := len(dst) / 4
	if n <= 0 {
		return
	}
	dst = dst[:n*4]
	_ = dst[len(dst)-1]

	invAFix := uint32(clamp01(1.0-sa)*65536.0 + 0.5)
	srFix := uint32(clamp01(sr)*255.0*65536.0 + 32768.0)
	sgFix := uint32(clamp01(sg)*255.0*65536.0 + 32768.0)
	sbFix := uint32(clamp01(sb)*255.0*65536.0 + 32768.0)
	saFix := uint32(clamp01(sa)*255.0*65536.0 + 32768.0)

	for off := 0; off < len(dst); off += 4 {
		r := (uint32(dst[off+0])*invAFix + srFix) >> 16
		g := (uint32(dst[off+1])*invAFix + sgFix) >> 16
		b := (uint32(dst[off+2])*invAFix + sbFix) >> 16
		a := (uint32(dst[off+3])*invAFix + saFix) >> 16
		if r > 255 {
			r = 255
		}
		if g > 255 {
			g = 255
		}
		if b > 255 {
			b = 255
		}
		if a > 255 {
			a = 255
		}
		dst[off+0] = uint8(r)
		dst[off+1] = uint8(g)
		dst[off+2] = uint8(b)
		dst[off+3] = uint8(a)
	}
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
		r := (uint32(src[off+0])*invAFix + srFix) >> 16
		g := (uint32(src[off+1])*invAFix + sgFix) >> 16
		b := (uint32(src[off+2])*invAFix + sbFix) >> 16
		a := (uint32(src[off+3])*invAFix + saFix) >> 16
		if r > 255 {
			r = 255
		}
		if g > 255 {
			g = 255
		}
		if b > 255 {
			b = 255
		}
		if a > 255 {
			a = 255
		}
		dst[off+0] = uint8(r)
		dst[off+1] = uint8(g)
		dst[off+2] = uint8(b)
		dst[off+3] = uint8(a)
	}
}

func clampRadius(r, maxR float32) float32 {
	if r < 0 {
		return 0
	}
	if r > maxR {
		return maxR
	}
	return r
}

func (r *Renderer) drawShadow(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	blurPx := max32(p.Extra[0]*scale, 0)
	spreadPx := p.Extra[1] * scale
	expandPx := 3*blurPx + max32(spreadPx, 0) + 1

	bounds := primitivePixelBounds(p, pl, scale, expandPx)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	col := gpu.ResolvePrimitiveColor(*p, params)
	if col[3] <= 0 {
		return
	}

	hx := max32(p.Bounds[2]*0.5*scale+spreadPx, 0)
	hy := max32(p.Bounds[3]*0.5*scale+spreadPx, 0)
	radii := [4]float32{
		max32(p.UVOrRadii[0]*scale+spreadPx, 0),
		max32(p.UVOrRadii[1]*scale+spreadPx, 0),
		max32(p.UVOrRadii[2]*scale+spreadPx, 0),
		max32(p.UVOrRadii[3]*scale+spreadPx, 0),
	}

	if pl.axisAligned && pl.clipTier <= scene.ClipScissor && hx > 0 && hy > 0 {
		r.drawShadowAxisAligned(p, pl, col, blurPx, scale, bounds, hx, hy, radii)
		return
	}

	cxLocal := p.Bounds[0]*scale + p.Bounds[2]*0.5*scale
	cyLocal := p.Bounds[1]*scale + p.Bounds[3]*0.5*scale
	inv := pl.inv
	opacity := pl.layer.Opacity
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				d := sdRoundedBox(lx-cxLocal, ly-cyLocal, hx, hy, radii)
				var cov float32
				if blurPx <= 0.5 {
					cov = clamp01(0.5 - d)
				} else {
					cov = shadowGaussianCov(d, blurPx)
				}
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
				blendOverPremul(r.buf[rowOff+px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
			}
		}
	}
}

func (r *Renderer) drawShadowAxisAligned(
	p *scene.Primitive,
	pl *preparedLayer,
	col gpu.ColorF,
	blurPx, scale float32,
	bounds image.Rectangle,
	hx, hy float32,
	radii [4]float32,
) {
	bounds = bounds.Intersect(pl.scissorRect)
	if bounds.Empty() {
		return
	}

	cxWorld := (p.Bounds[0] + p.Bounds[2]*0.5 + pl.layer.Transform[4]) * scale
	cyWorld := (p.Bounds[1] + p.Bounds[3]*0.5 + pl.layer.Transform[5]) * scale
	wx0, wx1 := cxWorld-hx, cxWorld+hx
	wy0, wy1 := cyWorld-hy, cyWorld+hy

	maxR := min32(hx, hy)
	rTL := clampRadius(radii[0], maxR)
	rTR := clampRadius(radii[1], maxR)
	rBR := clampRadius(radii[2], maxR)
	rBL := clampRadius(radii[3], maxR)
	leftR := max32(rTL, rBL)
	rightR := max32(rTR, rBR)
	topR := max32(rTL, rTR)
	botR := max32(rBL, rBR)

	var solidMargin float32 = 0.5
	if blurPx > 0.5 {
		solidMargin = 4.0 * (blurPx * 0.5) * 1.41421356
	}

	opacity := pl.layer.Opacity
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}

		// Middle Y band where distance is purely 1D horizontal (left/right) or solid interior.
		midBandY0 := max(area.Min.Y, int(math.Ceil(float64(wy0+max32(topR, solidMargin)))))
		midBandY1 := min(area.Max.Y, int(math.Floor(float64(wy1-max32(botR, solidMargin)))))
		hasMidBand := midBandY0 < midBandY1

		var leftEnd, solidX0, solidX1, rightStart int
		var leftCov, rightCov []float32
		if hasMidBand {
			splitX := clampInt(int(math.Floor(float64(cxWorld-0.5)))+1, area.Min.X, area.Max.X)
			rawSolidX0 := int(math.Ceil(float64(wx0 + solidMargin)))
			rawSolidX1 := int(math.Floor(float64(wx1 - solidMargin)))
			if rawSolidX0 <= rawSolidX1 {
				solidX0 = clampInt(rawSolidX0, area.Min.X, area.Max.X)
				solidX1 = clampInt(rawSolidX1, solidX0, area.Max.X)
				leftEnd = solidX0
				rightStart = solidX1
			} else {
				solidX0, solidX1 = splitX, splitX
				leftEnd = splitX
				rightStart = splitX
			}
			leftW := leftEnd - area.Min.X
			rightW := area.Max.X - rightStart
			needCov := leftW + rightW
			if needCov > 0 {
				if cap(r.shadowCovScratch) < needCov {
					r.shadowCovScratch = make([]float32, needCov)
				} else {
					r.shadowCovScratch = r.shadowCovScratch[:needCov]
				}
				leftCov = r.shadowCovScratch[:leftW]
				rightCov = r.shadowCovScratch[leftW:needCov]
				for i := 0; i < leftW; i++ {
					fpx := float32(area.Min.X+i) + 0.5
					leftCov[i] = evalShadowCov(wx0-fpx, blurPx) * opacity
				}
				for i := 0; i < rightW; i++ {
					fpx := float32(rightStart+i) + 0.5
					rightCov[i] = evalShadowCov(fpx-wx1, blurPx) * opacity
				}
			}
		}

		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride

			if hasMidBand && py >= midBandY0 && py < midBandY1 {
				for i, m := range leftCov {
					if m > 0 {
						px := area.Min.X + i
						blendOverPremul(r.buf[rowOff+px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
					}
				}
				if solidX0 < solidX1 {
					blendSpanPremulRGBA(r.buf[rowOff+solidX0*4:rowOff+solidX1*4], col[0]*opacity, col[1]*opacity, col[2]*opacity, col[3]*opacity)
				}
				for i, m := range rightCov {
					if m > 0 {
						px := rightStart + i
						blendOverPremul(r.buf[rowOff+px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
					}
				}
				continue
			}

			// Top/bottom straight band + 2D corners.
			var dVert, xMin, xMax float32
			if fpy <= cyWorld {
				dVert = wy0 - fpy
				d := max32(fpy-wy0, 0)
				xMin = wx0 + max32(leftR, d)
				xMax = wx1 - max32(rightR, d)
			} else {
				dVert = fpy - wy1
				d := max32(wy1-fpy, 0)
				xMin = wx0 + max32(leftR, d)
				xMax = wx1 - max32(rightR, d)
			}

			ix0 := max(area.Min.X, int(math.Ceil(float64(xMin))))
			ix1 := min(area.Max.X, int(math.Floor(float64(xMax))))
			if ix0 < ix1 {
				cov := evalShadowCov(dVert, blurPx)
				if cov > 0 {
					m := cov * opacity
					blendSpanPremulRGBA(r.buf[rowOff+ix0*4:rowOff+ix1*4], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
				}
				if area.Min.X < ix0 {
					drawShadowCornersRange(r.buf[rowOff:], area.Min.X, ix0, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
				}
				if ix1 < area.Max.X {
					drawShadowCornersRange(r.buf[rowOff:], ix1, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
				}
			} else {
				drawShadowCornersRange(r.buf[rowOff:], area.Min.X, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
			}
		}
	}
}

func drawShadowCornersRange(
	row []byte,
	xStart, xEnd int,
	fpy, cxWorld, cyWorld, hx, hy float32,
	radii [4]float32,
	blurPx, opacity float32,
	col gpu.ColorF,
) {
	for px := xStart; px < xEnd; px++ {
		fpx := float32(px) + 0.5
		d := sdRoundedBox(fpx-cxWorld, fpy-cyWorld, hx, hy, radii)
		cov := evalShadowCov(d, blurPx)
		if cov <= 0 {
			continue
		}
		m := cov * opacity
		blendOverPremul(row[px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
	}
}

func evalShadowCov(d, blurPx float32) float32 {
	if blurPx <= 0.5 {
		return clamp01(0.5 - d)
	}
	return shadowGaussianCov(d, blurPx)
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

func (r *Renderer) drawGlyph(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, res gpu.Resources, scale float32) {
	bounds := primitivePixelBounds(p, pl, scale, 0)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}
	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	if uw <= 0 || vh <= 0 {
		return
	}
	pa := res.AtlasFor(p.AtlasKind)
	if pa == nil {
		return
	}
	pg := pa.Page(atlas.PageID(p.AuxID))
	if pg == nil || !pg.Active() {
		return
	}
	pix := pg.Pixels()
	if pix == nil || pg.W <= 0 || pg.H <= 0 {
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
	pStride := pg.W * pg.BPP

	if pl.axisAligned {
		wx := (p.Bounds[0] + pl.layer.Transform[4]) * scale
		wy := (p.Bounds[1] + pl.layer.Transform[5]) * scale
		if dstX, dstY, srcX, srcY, _, _, ok := isIntAligned1to1(wx, wy, gw, gh, u0, v0, uw, vh, pg.W, pg.H); ok {
			r.drawGlyph1to1(p, pl, bounds, pix, pStride, pg.BPP, dstX, dstY, srcX, srcY, ink, isColored, isSubpixel)
			return
		}
	}

	sb, sbOK := makeSampleBox(pg.W, pg.H, u0, v0, uw, vh)
	if !sbOK {
		return
	}

	gx := p.Bounds[0] * scale
	gy := p.Bounds[1] * scale
	inv := pl.inv
	invGW := 1.0 / gw
	invGH := 1.0 / gh
	opacity := pl.layer.Opacity
	stride := r.width * 4
	ch := 0
	if pg.BPP == 4 {
		ch = 3
	}
	tintColored := ink[3] > 0 && p.ParamID != 0

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			lxBase := inv[2]*fpy + inv[4]
			lyBase := inv[3]*fpy + inv[5]
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx := inv[0]*fpx + lxBase
				ly := inv[1]*fpx + lyBase
				tx := (lx - gx) * invGW
				ty := (ly - gy) * invGH
				if tx < 0 || tx >= 1 || ty < 0 || ty >= 1 {
					continue
				}
				su := u0 + tx*uw
				sv := v0 + ty*vh

				if isSubpixel && pg.BPP == 4 {
					mr, mg, mb, _ := sampleRGBA8Box(pix, pStride, sb, su, sv)
					ma := max32(mr, max32(mg, mb))
					if ma <= 0 {
						continue
					}
					blendOverPremul(
						r.buf[rowOff+px*4:],
						ink[0]*mr*clipCov,
						ink[1]*mg*clipCov,
						ink[2]*mb*clipCov,
						ink[3]*ma*clipCov,
					)
				} else if isColored && pg.BPP == 4 {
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
					blendOverPremul(r.buf[rowOff+px*4:], sr*clipCov, sg*clipCov, sbC*clipCov, sa*clipCov)
				} else {
					cov := sampleA8Box(pix, pStride, pg.BPP, ch, sb, su, sv)
					if cov <= 0 {
						continue
					}
					m := cov * clipCov
					blendOverPremul(r.buf[rowOff+px*4:], ink[0]*m, ink[1]*m, ink[2]*m, ink[3]*m)
				}
			}
		}
	}
}

func (r *Renderer) drawGlyph1to1(
	p *scene.Primitive,
	pl *preparedLayer,
	bounds image.Rectangle,
	pix []byte,
	pStride, bpp, dstX, dstY, srcX, srcY int,
	ink gpu.ColorF,
	isColored, isSubpixel bool,
) {
	opacity := pl.layer.Opacity
	stride := r.width * 4
	ch := 0
	if bpp == 4 {
		ch = 3
	}
	tintColored := ink[3] > 0 && p.ParamID != 0
	noRoundedClip := !pl.hasRoundedClip

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			srcRow := (srcY + (py - dstY)) * pStride
			for px := area.Min.X; px < area.Max.X; px++ {
				clipCov := opacity
				if !noRoundedClip {
					fpx := float32(px) + 0.5
					clipCov *= evalPreparedLayerClip(pl, px, py, fpx, fpy)
					if clipCov <= 0 {
						continue
					}
				}
				sx := srcX + (px - dstX)
				if isSubpixel && bpp == 4 {
					off := srcRow + sx*4
					mr := float32(pix[off+0]) * inv255
					mg := float32(pix[off+1]) * inv255
					mb := float32(pix[off+2]) * inv255
					ma := max32(mr, max32(mg, mb))
					if ma <= 0 {
						continue
					}
					blendOverPremul(
						r.buf[rowOff+px*4:],
						ink[0]*mr*clipCov,
						ink[1]*mg*clipCov,
						ink[2]*mb*clipCov,
						ink[3]*ma*clipCov,
					)
				} else if isColored && bpp == 4 {
					off := srcRow + sx*4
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
					blendOverPremul(r.buf[rowOff+px*4:], sr*clipCov, sg*clipCov, sb*clipCov, sa*clipCov)
				} else {
					covByte := pix[srcRow+sx*bpp+ch]
					if covByte == 0 {
						continue
					}
					m := float32(covByte) * inv255 * clipCov
					blendOverPremul(r.buf[rowOff+px*4:], ink[0]*m, ink[1]*m, ink[2]*m, ink[3]*m)
				}
			}
		}
	}
}

func (r *Renderer) drawImage(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, res gpu.Resources, scale float32, frame uint64) {
	rad := max32(p.Extra[0]*scale, 0)
	var expandPx float32
	if rad > 0 {
		expandPx = 1
	}
	bounds := primitivePixelBounds(p, pl, scale, expandPx)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}
	if res.Images == nil {
		return
	}
	img, ok := res.Images.Get(p.AuxID, frame)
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
	hasTint := p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0
	if hasTint {
		tint = gpu.ResolvePrimitiveColor(*p, params)
	}
	if tint[3] <= 0 {
		return
	}

	// Normalize pixel-rect UVs vs normalized [0..1] UVs uniformly.
	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	if uw <= 0 || vh <= 0 {
		u0, v0, uw, vh = 0, 0, float32(img.Width), float32(img.Height)
	} else if u0 >= 0 && v0 >= 0 && u0+uw <= 1.0001 && v0+vh <= 1.0001 && (img.Width > 1 || img.Height > 1) {
		u0 *= float32(img.Width)
		uw *= float32(img.Width)
		v0 *= float32(img.Height)
		vh *= float32(img.Height)
	}

	if rad <= 0 && pl.axisAligned {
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
	radii := [4]float32{rad, rad, rad, rad}
	inv := pl.inv
	invIW := 1.0 / iw
	invIH := 1.0 / ih
	opacity := pl.layer.Opacity
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			lxBase := inv[2]*fpy + inv[4]
			lyBase := inv[3]*fpy + inv[5]
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx := inv[0]*fpx + lxBase
				ly := inv[1]*fpx + lyBase
				var edgeCov float32 = 1
				if rad > 0 {
					edgeCov = clamp01(0.5 - sdRoundedBox(lx-cxLocal, ly-cyLocal, hx, hy, radii))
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

				sr, sg, sbC, sa := sampleImageBox(img, sb, su, sv)
				m := edgeCov * clipCov
				blendOverPremul(
					r.buf[rowOff+px*4:],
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
	stride := r.width * 4
	noRoundedClip := !pl.hasRoundedClip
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
			rowOff := py * stride
			srcRow := (srcY + (py - dstY)) * img.Stride
			for px := area.Min.X; px < area.Max.X; px++ {
				clipCov := opacity
				if !noRoundedClip {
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
					c := float32(covByte) * inv255
					m := c * clipCov
					blendOverPremul(r.buf[rowOff+px*4:], tint[0]*m, tint[1]*m, tint[2]*m, tint[3]*m)
					continue
				}
				off := srcRow + sx*4
				s0, s1, s2, s3 := img.Pix[off+0], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3]
				if isBGRA {
					s0, s2 = s2, s0
				}
				if s3 == 255 && identityTint && clipCov >= 1 {
					dst := r.buf[rowOff+px*4:]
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
				blendOverPremul(r.buf[rowOff+px*4:], sr, sg, sb, sa)
			}
		}
	}
}

func (r *Renderer) drawBackdropBlur(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	bounds := primitivePixelBounds(p, pl, scale, 1)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	var activeArea image.Rectangle
	for _, dr := range r.dirtyRects {
		inter := bounds.Intersect(dr).Intersect(fullRect)
		if !inter.Empty() {
			if activeArea.Empty() {
				activeArea = inter
			} else {
				activeArea = activeArea.Union(inter)
			}
		}
	}
	if activeArea.Empty() {
		return
	}

	radiusPx := max32(p.Extra[0]*scale, 0)
	kRadius := int(math.Round(float64(radiusPx * 0.5)))
	if kRadius > 24 {
		kRadius = 24
	}
	halo := 2 * kRadius
	blurRegion := activeArea.Inset(-halo).Intersect(fullRect)
	if blurRegion.Empty() {
		return
	}

	localStride := blurRegion.Dx() * 4
	need := localStride * blurRegion.Dy()
	if cap(r.blurSrc) < need {
		r.blurSrc = make([]byte, need)
	} else {
		r.blurSrc = r.blurSrc[:need]
	}
	if kRadius >= 1 {
		if cap(r.blurTmp) < need {
			r.blurTmp = make([]byte, need)
		} else {
			r.blurTmp = r.blurTmp[:need]
		}
	}

	copyRectPackedRGBA(r.blurSrc, r.buf, localStride, r.width*4, blurRegion)

	if kRadius >= 1 {
		pass1Area := activeArea.Inset(-kRadius).Intersect(blurRegion)
		localFull := image.Rect(0, 0, blurRegion.Dx(), blurRegion.Dy())
		localPass1 := pass1Area.Sub(blurRegion.Min)
		localActive := activeArea.Sub(blurRegion.Min)

		h1Target := image.Rect(localPass1.Min.X, 0, localPass1.Max.X, localFull.Max.Y)
		h2Target := image.Rect(localActive.Min.X, localPass1.Min.Y, localActive.Max.X, localPass1.Max.Y)

		boxBlurH(r.blurTmp, r.blurSrc, localStride, h1Target, localFull, kRadius)
		boxBlurV(r.blurSrc, r.blurTmp, localStride, localPass1, localFull, kRadius, &r.blurColSums)
		boxBlurH(r.blurTmp, r.blurSrc, localStride, h2Target, localPass1, kRadius)
		boxBlurV(r.blurSrc, r.blurTmp, localStride, localActive, localPass1, kRadius, &r.blurColSums)
	}

	tint := gpu.ResolvePrimitiveColor(*p, params)
	hasTint := (p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0) && tint[3] > 0

	if pl.axisAligned && pl.clipTier <= scene.ClipScissor && pl.layer.Opacity >= 1 {
		r.drawBackdropBlurAxisAligned(p, pl, blurRegion, localStride, tint, hasTint, scale)
		return
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxLocal := p.Bounds[0]*scale + hx
	cyLocal := p.Bounds[1]*scale + hy
	radii := scaleArr4(p.UVOrRadii, scale)
	inv := pl.inv
	opacity := pl.layer.Opacity
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(fullRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			blurRowOff := (py - blurRegion.Min.Y) * localStride
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				cov := clamp01(0.5 - sdRoundedBox(lx-cxLocal, ly-cyLocal, hx, hy, radii))
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
				off := rowOff + px*4
				bOff := blurRowOff + (px-blurRegion.Min.X)*4
				compositeBlurPixel(r.buf[off:], r.blurSrc[bOff:], tint, hasTint, m)
			}
		}
	}
}

func (r *Renderer) drawBackdropBlurAxisAligned(
	p *scene.Primitive,
	pl *preparedLayer,
	blurRegion image.Rectangle,
	localStride int,
	tint gpu.ColorF,
	hasTint bool,
	scale float32,
) {
	wx0 := (p.Bounds[0] + pl.layer.Transform[4]) * scale
	wy0 := (p.Bounds[1] + pl.layer.Transform[5]) * scale
	wx1 := wx0 + p.Bounds[2]*scale
	wy1 := wy0 + p.Bounds[3]*scale
	bounds := image.Rect(
		int(math.Floor(float64(wx0))),
		int(math.Floor(float64(wy0))),
		int(math.Ceil(float64(wx1))),
		int(math.Ceil(float64(wy1))),
	).Intersect(pl.scissorRect)
	if bounds.Empty() {
		return
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxWorld := wx0 + hx
	cyWorld := wy0 + hy
	radii := scaleArr4(p.UVOrRadii, scale)

	maxR := min32(hx, hy)
	rTL := clampRadius(radii[0], maxR)
	rTR := clampRadius(radii[1], maxR)
	rBR := clampRadius(radii[2], maxR)
	rBL := clampRadius(radii[3], maxR)
	leftR := max32(rTL, rBL)
	rightR := max32(rTR, rBR)
	topR := max32(rTL, rTR)
	botR := max32(rBL, rBR)

	intY0 := int(math.Ceil(float64(wy0)))
	intY1 := int(math.Floor(float64(wy1)))
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		spanMinY := max(area.Min.Y, intY0)
		spanMaxY := min(area.Max.Y, intY1)
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			blurRowOff := (py - blurRegion.Min.Y) * localStride

			innerX0, innerX1 := area.Max.X, area.Min.X
			if py >= spanMinY && py < spanMaxY {
				var xMin, xMax float32
				if fpy >= wy0+topR && fpy <= wy1-botR {
					xMin, xMax = wx0, wx1
				} else {
					xMin, xMax = wx0+leftR, wx1-rightR
				}
				ix0 := max(area.Min.X, int(math.Ceil(float64(xMin))))
				ix1 := min(area.Max.X, int(math.Floor(float64(xMax))))
				if ix0 < ix1 {
					innerX0, innerX1 = ix0, ix1
					dstSpan := r.buf[rowOff+ix0*4 : rowOff+ix1*4]
					srcSpan := r.blurSrc[blurRowOff+(ix0-blurRegion.Min.X)*4 : blurRowOff+(ix1-blurRegion.Min.X)*4]
					if hasTint {
						blendSpanPremulRGBAFrom(dstSpan, srcSpan, tint[0], tint[1], tint[2], tint[3])
					} else {
						copy(dstSpan, srcSpan)
					}
				}
			}

			if innerX0 >= innerX1 {
				drawBackdropBlurEdgesRange(r.buf[rowOff:], r.blurSrc[blurRowOff:], blurRegion.Min.X, area.Min.X, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
			} else {
				if area.Min.X < innerX0 {
					drawBackdropBlurEdgesRange(r.buf[rowOff:], r.blurSrc[blurRowOff:], blurRegion.Min.X, area.Min.X, innerX0, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
				}
				if innerX1 < area.Max.X {
					drawBackdropBlurEdgesRange(r.buf[rowOff:], r.blurSrc[blurRowOff:], blurRegion.Min.X, innerX1, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
				}
			}
		}
	}
}

func drawBackdropBlurEdgesRange(
	dstRow, blurRow []byte,
	blurMinX, xStart, xEnd int,
	fpy, cxWorld, cyWorld, hx, hy float32,
	radii [4]float32,
	tint gpu.ColorF,
	hasTint bool,
) {
	for px := xStart; px < xEnd; px++ {
		fpx := float32(px) + 0.5
		cov := clamp01(0.5 - sdRoundedBox(fpx-cxWorld, fpy-cyWorld, hx, hy, radii))
		if cov <= 0 {
			continue
		}
		compositeBlurPixel(dstRow[px*4:], blurRow[(px-blurMinX)*4:], tint, hasTint, cov)
	}
}

func compositeBlurPixel(dst, blur []byte, tint gpu.ColorF, hasTint bool, m float32) {
	br := float32(blur[0]) * inv255
	bg := float32(blur[1]) * inv255
	bb := float32(blur[2]) * inv255
	ba := float32(blur[3]) * inv255
	if hasTint {
		invTA := 1.0 - tint[3]
		br = tint[0] + br*invTA
		bg = tint[1] + bg*invTA
		bb = tint[2] + bb*invTA
		ba = tint[3] + ba*invTA
	}
	drOld := float32(dst[0]) * inv255
	dgOld := float32(dst[1]) * inv255
	dbOld := float32(dst[2]) * inv255
	daOld := float32(dst[3]) * inv255
	dst[0] = toUint8((br-drOld)*m + drOld)
	dst[1] = toUint8((bg-dgOld)*m + dgOld)
	dst[2] = toUint8((bb-dbOld)*m + dbOld)
	dst[3] = toUint8((ba-daOld)*m + daOld)
}

func (r *Renderer) drawClipMask(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, res gpu.Resources, scale float32) {
	bounds := primitivePixelBounds(p, pl, scale, 0)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}
	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	if uw <= 0 || vh <= 0 {
		return
	}
	pa := res.ShapeAtlas
	if pa == nil {
		return
	}
	pg := pa.Page(atlas.PageID(p.AuxID))
	if pg == nil || !pg.Active() {
		return
	}
	pix := pg.Pixels()
	if pix == nil || pg.W <= 0 || pg.H <= 0 {
		return
	}

	mw := p.Bounds[2] * scale
	mh := p.Bounds[3] * scale
	if mw <= 0 || mh <= 0 {
		return
	}
	ink := gpu.ColorF{1, 1, 1, 1}
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		ink = gpu.ResolvePrimitiveColor(*p, params)
	}
	pStride := pg.W * pg.BPP

	if pl.axisAligned {
		wx := (p.Bounds[0] + pl.layer.Transform[4]) * scale
		wy := (p.Bounds[1] + pl.layer.Transform[5]) * scale
		if dstX, dstY, srcX, srcY, _, _, ok := isIntAligned1to1(wx, wy, mw, mh, u0, v0, uw, vh, pg.W, pg.H); ok {
			r.drawClipMask1to1(pl, bounds, pix, pStride, pg.BPP, dstX, dstY, srcX, srcY, ink)
			return
		}
	}

	sb, sbOK := makeSampleBox(pg.W, pg.H, u0, v0, uw, vh)
	if !sbOK {
		return
	}

	mx := p.Bounds[0] * scale
	my := p.Bounds[1] * scale
	inv := pl.inv
	invMW := 1.0 / mw
	invMH := 1.0 / mh
	opacity := pl.layer.Opacity
	stride := r.width * 4
	ch := 0
	if pg.BPP == 4 {
		ch = 3
	}

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			lxBase := inv[2]*fpy + inv[4]
			lyBase := inv[3]*fpy + inv[5]
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx := inv[0]*fpx + lxBase
				ly := inv[1]*fpx + lyBase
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
				blendOverPremul(r.buf[rowOff+px*4:], ink[0]*m, ink[1]*m, ink[2]*m, ink[3]*m)
			}
		}
	}
}

func (r *Renderer) drawClipMask1to1(
	pl *preparedLayer,
	bounds image.Rectangle,
	pix []byte,
	pStride, bpp, dstX, dstY, srcX, srcY int,
	ink gpu.ColorF,
) {
	opacity := pl.layer.Opacity
	stride := r.width * 4
	ch := 0
	if bpp == 4 {
		ch = 3
	}
	noRoundedClip := !pl.hasRoundedClip

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			srcRow := (srcY + (py - dstY)) * pStride
			for px := area.Min.X; px < area.Max.X; px++ {
				clipCov := opacity
				if !noRoundedClip {
					fpx := float32(px) + 0.5
					clipCov *= evalPreparedLayerClip(pl, px, py, fpx, fpy)
					if clipCov <= 0 {
						continue
					}
				}
				covByte := pix[srcRow+(srcX+(px-dstX))*bpp+ch]
				if covByte == 0 {
					continue
				}
				m := float32(covByte) * inv255 * clipCov
				blendOverPremul(r.buf[rowOff+px*4:], ink[0]*m, ink[1]*m, ink[2]*m, ink[3]*m)
			}
		}
	}
}

// --- Pure geometry, SDF, sampling, and blending helpers (mirrored in MSL) ---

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

func sdRoundedBox(px, py, hx, hy float32, r [4]float32) float32 {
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
	maxR := min32(hx, hy)
	if rad > maxR {
		rad = maxR
	}
	if rad < 0 {
		rad = 0
	}
	qx := abs32(px) - hx + rad
	qy := abs32(py) - hy + rad
	if qx > 0 && qy > 0 {
		return float32(math.Sqrt(float64(qx*qx+qy*qy))) - rad
	}
	return max32(qx, qy) - rad
}

// shadowGaussianCov evaluates 0.5*erfc(z) via linear interpolation of erfcLUT.
func shadowGaussianCov(distPx, blurPx float32) float32 {
	if blurPx <= 0 {
		return clamp01(0.5 - distPx)
	}
	sigma := blurPx * 0.5
	z := distPx / (sigma * 1.41421356)
	const scaleLUT = float32(512.0 / 4.0)
	if z >= 0 {
		if z >= 4.0 {
			return 0
		}
		pos := z * scaleLUT
		idx := int(pos)
		frac := pos - float32(idx)
		return erfcLUT[idx] + (erfcLUT[idx+1]-erfcLUT[idx])*frac
	}
	az := -z
	if az >= 4.0 {
		return 1
	}
	pos := az * scaleLUT
	idx := int(pos)
	frac := pos - float32(idx)
	return 1.0 - (erfcLUT[idx] + (erfcLUT[idx+1]-erfcLUT[idx])*frac)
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

func fastFloor(x float32) int {
	xi := int(x)
	if float32(xi) > x {
		xi--
	}
	return xi
}

func sampleA8Box(pix []byte, stride, bpp, ch int, sb sampleBox, su, sv float32) float32 {
	x := su - 0.5
	y := sv - 0.5
	fxInt := fastFloor(x)
	fyInt := fastFloor(y)
	fx := clamp01(x - float32(fxInt))
	fy := clamp01(y - float32(fyInt))

	x0 := clampInt(fxInt, sb.minX, sb.maxX)
	y0 := clampInt(fyInt, sb.minY, sb.maxY)
	x1 := min(x0+1, sb.maxX)
	y1 := min(y0+1, sb.maxY)

	y0Off := y0*stride + ch
	y1Off := y1*stride + ch
	x0Off := x0 * bpp
	x1Off := x1 * bpp
	return bilerpU8(pix[y0Off+x0Off], pix[y0Off+x1Off], pix[y1Off+x0Off], pix[y1Off+x1Off], fx, fy)
}

func sampleRGBA8Box(pix []byte, stride int, sb sampleBox, su, sv float32) (r, g, b, a float32) {
	x := su - 0.5
	y := sv - 0.5
	fxInt := fastFloor(x)
	fyInt := fastFloor(y)
	fx := clamp01(x - float32(fxInt))
	fy := clamp01(y - float32(fyInt))

	x0 := clampInt(fxInt, sb.minX, sb.maxX)
	y0 := clampInt(fyInt, sb.minY, sb.maxY)
	x1 := min(x0+1, sb.maxX)
	y1 := min(y0+1, sb.maxY)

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

func bilerpU8(c00, c10, c01, c11 uint8, fx, fy float32) float32 {
	v00 := float32(c00)
	v10 := float32(c10)
	v01 := float32(c01)
	v11 := float32(c11)
	top := v00 + (v10-v00)*fx
	bot := v01 + (v11-v01)*fx
	return (top + (bot-top)*fy) * inv255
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

	r := (uint32(dst[0])*invAFix + srFix) >> 16
	g := (uint32(dst[1])*invAFix + sgFix) >> 16
	b := (uint32(dst[2])*invAFix + sbFix) >> 16
	a := (uint32(dst[3])*invAFix + saFix) >> 16
	if r > 255 {
		r = 255
	}
	if g > 255 {
		g = 255
	}
	if b > 255 {
		b = 255
	}
	if a > 255 {
		a = 255
	}
	dst[0] = uint8(r)
	dst[1] = uint8(g)
	dst[2] = uint8(b)
	dst[3] = uint8(a)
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

func clearRectRGBA(buf []byte, stride int, r image.Rectangle) {
	rowBytes := r.Dx() * 4
	if rowBytes <= 0 || r.Dy() <= 0 {
		return
	}
	if rowBytes == stride && r.Min.X == 0 {
		off := r.Min.Y * stride
		clear(buf[off : off+r.Dy()*stride])
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := y*stride + r.Min.X*4
		clear(buf[off : off+rowBytes])
	}
}

func copyRectPackedRGBA(dstPacked, srcFull []byte, dstStride, srcStride int, r image.Rectangle) {
	rowBytes := r.Dx() * 4
	if rowBytes <= 0 || r.Dy() <= 0 {
		return
	}
	srcXOff := r.Min.X * 4
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dstOff := (y - r.Min.Y) * dstStride
		srcOff := y*srcStride + srcXOff
		copy(dstPacked[dstOff:dstOff+rowBytes], srcFull[srcOff:srcOff+rowBytes])
	}
}

func rgbaToBGRAMRect(dstBGRA, srcRGBA []byte, stride int, r image.Rectangle) {
	nPx := r.Dx()
	if nPx <= 0 || r.Dy() <= 0 {
		return
	}
	rowBytes := nPx * 4
	xOff := r.Min.X * 4
	const maskGA = uint64(0xFF00FF00FF00FF00)
	const maskR = uint64(0x000000FF000000FF)
	const maskB = uint64(0x00FF000000FF0000)

	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := y*stride + xOff
		srcRow := srcRGBA[off : off+rowBytes]
		dstRow := dstBGRA[off : off+rowBytes]
		_ = srcRow[rowBytes-1]
		_ = dstRow[rowBytes-1]
		i := 0
		for ; i+8 <= rowBytes; i += 8 {
			v := binary.LittleEndian.Uint64(srcRow[i:])
			swizzled := (v & maskGA) | ((v & maskR) << 16) | ((v & maskB) >> 16)
			binary.LittleEndian.PutUint64(dstRow[i:], swizzled)
		}
		if i < rowBytes {
			s0, s1, s2, s3 := srcRow[i+0], srcRow[i+1], srcRow[i+2], srcRow[i+3]
			dstRow[i+0] = s2
			dstRow[i+1] = s1
			dstRow[i+2] = s0
			dstRow[i+3] = s3
		}
	}
}

func boxBlurH(dst, src []byte, stride int, target, clampRect image.Rectangle, radius int) {
	minX, maxX := clampRect.Min.X, clampRect.Max.X-1
	if target.Empty() || minX > maxX {
		return
	}
	span := uint32(radius*2 + 1)
	half := uint32(radius)
	recip := uint32((1<<20 + span - 1) / span)

	xStart, xEnd := target.Min.X, target.Max.X
	midStart := max(xStart, minX+radius)
	midEnd := min(xEnd-1, maxX-radius)

	for y := target.Min.Y; y < target.Max.Y; y++ {
		row := y * stride
		var sr, sg, sb, sa uint32
		for k := -radius; k <= radius; k++ {
			sx := clampInt(xStart+k, minX, maxX)
			off := row + sx*4
			sr += uint32(src[off+0])
			sg += uint32(src[off+1])
			sb += uint32(src[off+2])
			sa += uint32(src[off+3])
		}

		if midStart >= midEnd {
			for x := xStart; x < xEnd; x++ {
				out := row + x*4
				dst[out+0] = uint8(((sr + half) * recip) >> 20)
				dst[out+1] = uint8(((sg + half) * recip) >> 20)
				dst[out+2] = uint8(((sb + half) * recip) >> 20)
				dst[out+3] = uint8(((sa + half) * recip) >> 20)
				if x+1 < xEnd {
					lo := row + clampInt(x-radius, minX, maxX)*4
					eo := row + clampInt(x+1+radius, minX, maxX)*4
					sr += uint32(src[eo+0]) - uint32(src[lo+0])
					sg += uint32(src[eo+1]) - uint32(src[lo+1])
					sb += uint32(src[eo+2]) - uint32(src[lo+2])
					sa += uint32(src[eo+3]) - uint32(src[lo+3])
				}
			}
			continue
		}

		// Left clamped edge: [xStart, midStart).
		for x := xStart; x < midStart; x++ {
			out := row + x*4
			dst[out+0] = uint8(((sr + half) * recip) >> 20)
			dst[out+1] = uint8(((sg + half) * recip) >> 20)
			dst[out+2] = uint8(((sb + half) * recip) >> 20)
			dst[out+3] = uint8(((sa + half) * recip) >> 20)
			lo := row + clampInt(x-radius, minX, maxX)*4
			eo := row + clampInt(x+1+radius, minX, maxX)*4
			sr += uint32(src[eo+0]) - uint32(src[lo+0])
			sg += uint32(src[eo+1]) - uint32(src[lo+1])
			sb += uint32(src[eo+2]) - uint32(src[lo+2])
			sa += uint32(src[eo+3]) - uint32(src[lo+3])
		}

		// Branchless interior: [midStart, midEnd).
		for x := midStart; x < midEnd; x++ {
			out := row + x*4
			dst[out+0] = uint8(((sr + half) * recip) >> 20)
			dst[out+1] = uint8(((sg + half) * recip) >> 20)
			dst[out+2] = uint8(((sb + half) * recip) >> 20)
			dst[out+3] = uint8(((sa + half) * recip) >> 20)
			lo := row + (x-radius)*4
			eo := row + (x+1+radius)*4
			sr += uint32(src[eo+0]) - uint32(src[lo+0])
			sg += uint32(src[eo+1]) - uint32(src[lo+1])
			sb += uint32(src[eo+2]) - uint32(src[lo+2])
			sa += uint32(src[eo+3]) - uint32(src[lo+3])
		}

		// Right clamped edge: [midEnd, xEnd).
		for x := midEnd; x < xEnd; x++ {
			out := row + x*4
			dst[out+0] = uint8(((sr + half) * recip) >> 20)
			dst[out+1] = uint8(((sg + half) * recip) >> 20)
			dst[out+2] = uint8(((sb + half) * recip) >> 20)
			dst[out+3] = uint8(((sa + half) * recip) >> 20)
			if x+1 < xEnd {
				lo := row + clampInt(x-radius, minX, maxX)*4
				eo := row + clampInt(x+1+radius, minX, maxX)*4
				sr += uint32(src[eo+0]) - uint32(src[lo+0])
				sg += uint32(src[eo+1]) - uint32(src[lo+1])
				sb += uint32(src[eo+2]) - uint32(src[lo+2])
				sa += uint32(src[eo+3]) - uint32(src[lo+3])
			}
		}
	}
}

func boxBlurV(dst, src []byte, stride int, target, clampRect image.Rectangle, radius int, colSums *[]uint32) {
	w := target.Dx()
	minY, maxY := clampRect.Min.Y, clampRect.Max.Y-1
	if w <= 0 || target.Dy() <= 0 || minY > maxY {
		return
	}
	span := uint32(radius*2 + 1)
	half := uint32(radius)
	recip := uint32((1<<20 + span - 1) / span)

	needSums := w * 4
	if cap(*colSums) < needSums {
		*colSums = make([]uint32, needSums)
	} else {
		*colSums = (*colSums)[:needSums]
	}
	sums := *colSums
	clear(sums)
	_ = sums[needSums-1]

	xOff := target.Min.X * 4
	yStart := target.Min.Y
	for k := -radius; k <= radius; k++ {
		sy := clampInt(yStart+k, minY, maxY)
		srcOff := sy*stride + xOff
		srcRow := src[srcOff : srcOff+needSums]
		_ = srcRow[needSums-1]
		for i := 0; i < needSums; i += 4 {
			sums[i+0] += uint32(srcRow[i+0])
			sums[i+1] += uint32(srcRow[i+1])
			sums[i+2] += uint32(srcRow[i+2])
			sums[i+3] += uint32(srcRow[i+3])
		}
	}

	for y := yStart; y < target.Max.Y; y++ {
		dstOff := y*stride + xOff
		dstRow := dst[dstOff : dstOff+needSums]
		_ = dstRow[needSums-1]
		for i := 0; i < needSums; i += 4 {
			dstRow[i+0] = uint8(((sums[i+0] + half) * recip) >> 20)
			dstRow[i+1] = uint8(((sums[i+1] + half) * recip) >> 20)
			dstRow[i+2] = uint8(((sums[i+2] + half) * recip) >> 20)
			dstRow[i+3] = uint8(((sums[i+3] + half) * recip) >> 20)
		}
		if y+1 < target.Max.Y {
			leaveY := clampInt(y-radius, minY, maxY)
			enterY := clampInt(y+1+radius, minY, maxY)
			if leaveY != enterY {
				lo := leaveY*stride + xOff
				eo := enterY*stride + xOff
				leaveRow := src[lo : lo+needSums]
				enterRow := src[eo : eo+needSums]
				_ = leaveRow[needSums-1]
				_ = enterRow[needSums-1]
				for i := 0; i < needSums; i += 4 {
					sums[i+0] += uint32(enterRow[i+0]) - uint32(leaveRow[i+0])
					sums[i+1] += uint32(enterRow[i+1]) - uint32(leaveRow[i+1])
					sums[i+2] += uint32(enterRow[i+2]) - uint32(leaveRow[i+2])
					sums[i+3] += uint32(enterRow[i+3]) - uint32(leaveRow[i+3])
				}
			}
		}
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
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

func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func max32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
