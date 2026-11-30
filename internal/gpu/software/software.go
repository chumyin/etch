package software

import (
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

// Renderer is the deterministic CPU golden reference backend implementing
// gpu.Renderer and gpu.ReadbackRenderer. Its framebuffer is canonical
// premultiplied RGBA8, converted to BGRA8 only inside damaged regions for
// platform.RenderHost / platform.DamageHost presentation.
type Renderer struct {
	width  int
	height int
	scale  float32

	buf        []byte // premultiplied RGBA8 (width * height * 4)
	presentBuf []byte // premultiplied BGRA8 for RenderHost presentation
	blurSrc    []byte // scratch RGBA8 snapshot for backdrop blur
	blurTmp    []byte // scratch intermediate row-pass RGBA8 for separable blur

	damageScratch [32]image.Rectangle
	dirtyRects    []image.Rectangle

	residency      platform.ResidencyTier
	firstPresented bool
	frameSeq       atomic.Uint64
}

// NewRenderer creates a CPU software Renderer sized to width x height physical pixels.
func NewRenderer(width, height int, scale float32) *Renderer {
	r := &Renderer{}
	r.Resize(width, height, scale)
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
	size := width * height * 4
	if cap(r.buf) >= size {
		r.buf = r.buf[:size]
		clear(r.buf)
	} else {
		r.buf = make([]byte, size)
	}
	if cap(r.presentBuf) >= size {
		r.presentBuf = r.presentBuf[:size]
	} else {
		r.presentBuf = make([]byte, size)
	}
}

// SetResidency trims transient blur/present scratch according to residency tier.
func (r *Renderer) SetResidency(tier platform.ResidencyTier) {
	r.residency = tier
	switch tier {
	case platform.ResidencyTier1A, platform.ResidencyTier1B:
		r.blurSrc = nil
		r.blurTmp = nil
	case platform.ResidencyHidden, platform.ResidencyLowMemory:
		r.blurSrc = nil
		r.blurTmp = nil
		r.presentBuf = nil
	}
}

// Destroy releases internal framebuffers.
func (r *Renderer) Destroy() {
	r.buf = nil
	r.presentBuf = nil
	r.blurSrc = nil
	r.blurTmp = nil
	r.width = 0
	r.height = 0
}

// BeginFrame validates target dimensions against plan.Viewport before rendering.
func (r *Renderer) BeginFrame(plan *scene.FramePlan, _ gpu.Resources) error {
	if plan == nil {
		return nil
	}
	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
	} else if plan.Scale > 0 {
		r.scale = plan.Scale
	}
	return nil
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

	// Clear dirty damage rectangles to transparent black (0, 0, 0, 0) in premultiplied RGBA8.
	stride := r.width * 4
	for _, dr := range r.dirtyRects {
		clearRectRGBA(r.buf, stride, dr)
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

		for i := range prims {
			p := prims[i]
			switch p.Kind {
			case scene.PrimRect:
				r.drawRect(p, layer, plan.Params, scale)
			case scene.PrimShadow:
				r.drawShadow(p, layer, plan.Params, scale)
			case scene.PrimGlyph:
				r.drawGlyph(p, layer, plan.Params, res, scale)
			case scene.PrimImage:
				r.drawImage(p, layer, plan.Params, res, scale, frame)
			case scene.PrimBackdropBlur:
				stats.BlurPasses++
				r.drawBackdropBlur(p, layer, plan.Params, scale)
			case scene.PrimClipMask:
				r.drawClipMask(p, layer, plan.Params, res, scale)
			}
		}
	}

	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

// Present converts damaged regions (or full buffer) to premultiplied BGRA8 and
// presents to host via DamageHost when supported or RenderHost.PresentPixels.
func (r *Renderer) Present(host platform.RenderHost) error {
	if host == nil || r.width <= 0 || r.height <= 0 || len(r.buf) == 0 {
		return nil
	}
	if len(r.dirtyRects) == 0 {
		return nil
	}
	need := r.width * r.height * 4
	if cap(r.presentBuf) < need {
		r.presentBuf = make([]byte, need)
	} else {
		r.presentBuf = r.presentBuf[:need]
	}

	stride := r.width * 4
	for _, dr := range r.dirtyRects {
		rgbaToBGRAMRect(r.presentBuf, r.buf, stride, dr)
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

func (r *Renderer) primitivePixelBounds(p scene.Primitive, layer scene.LayerGPU, scale, expandPx float32) image.Rectangle {
	x, y, w, h := p.Bounds[0], p.Bounds[1], p.Bounds[2], p.Bounds[3]
	if w <= 0 || h <= 0 {
		return image.Rectangle{}
	}
	expandDIP := expandPx / scale
	lx0 := x - expandDIP
	ly0 := y - expandDIP
	lx1 := x + w + expandDIP
	ly1 := y + h + expandDIP

	t := layer.Transform
	p0x, p0y := transformPt(t, lx0, ly0)
	p1x, p1y := transformPt(t, lx1, ly0)
	p2x, p2y := transformPt(t, lx1, ly1)
	p3x, p3y := transformPt(t, lx0, ly1)

	minX := min(min(p0x, p1x), min(p2x, p3x)) * scale
	minY := min(min(p0y, p1y), min(p2y, p3y)) * scale
	maxX := max(max(p0x, p1x), max(p2x, p3x)) * scale
	maxY := max(max(p0y, p1y), max(p2y, p3y)) * scale

	// Add 1px AA guard band so subpixel edges cover boundary pixel centers cleanly.
	rect := image.Rect(
		int(math.Floor(float64(minX)))-1,
		int(math.Floor(float64(minY)))-1,
		int(math.Ceil(float64(maxX)))+1,
		int(math.Ceil(float64(maxY)))+1,
	)

	if layer.ClipTier() != scene.ClipNone {
		c := layer.ClipBounds
		if c[2] <= 0 || c[3] <= 0 {
			return image.Rectangle{}
		}
		clipRect := image.Rect(
			int(math.Floor(float64(c[0]*scale))),
			int(math.Floor(float64(c[1]*scale))),
			int(math.Ceil(float64((c[0]+c[2])*scale))),
			int(math.Ceil(float64((c[1]+c[3])*scale))),
		)
		rect = rect.Intersect(clipRect)
	}
	return rect
}

func (r *Renderer) drawRect(p scene.Primitive, layer scene.LayerGPU, params []scene.ParamEntry, scale float32) {
	fill := gpu.ResolvePrimitiveColor(p, params)
	border := gpu.ResolveExtraColor(p, params)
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

	bounds := r.primitivePixelBounds(p, layer, scale, 1)
	if bounds.Empty() {
		return
	}

	inv, ok := invertTransformPx(layer.Transform, scale)
	if !ok {
		return
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxLocal := p.Bounds[0]*scale + hx
	cyLocal := p.Bounds[1]*scale + hy
	radii := scaleArr4(p.UVOrRadii, scale)

	// Fast path for unrotated 1:1 axis-aligned solid rounded/square rects:
	// fill/blend pure interior spans directly without per-pixel SDF sqrt.
	if borderW <= 0 && layer.ClipTier() <= scene.ClipScissor &&
		layer.Transform[1] == 0 && layer.Transform[2] == 0 &&
		layer.Transform[0] == 1 && layer.Transform[3] == 1 {
		r.drawRectAxisAligned(p, layer, fill, scale, bounds, radii, hx, hy)
		return
	}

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
				clipCov := evalLayerClip(layer, scale, fpx, fpy) * layer.Opacity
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

func (r *Renderer) drawRectAxisAligned(
	p scene.Primitive,
	layer scene.LayerGPU,
	fill gpu.ColorF,
	scale float32,
	bounds image.Rectangle,
	radii [4]float32,
	hx, hy float32,
) {
	wx0 := (p.Bounds[0] + layer.Transform[4]) * scale
	wy0 := (p.Bounds[1] + layer.Transform[5]) * scale
	wx1 := wx0 + p.Bounds[2]*scale
	wy1 := wy0 + p.Bounds[3]*scale
	cxWorld := wx0 + hx
	cyWorld := wy0 + hy

	maxR := min32(hx, hy)
	rTL := clampRadius(radii[0], maxR)
	rTR := clampRadius(radii[1], maxR)
	rBR := clampRadius(radii[2], maxR)
	rBL := clampRadius(radii[3], maxR)
	leftR := max32(rTL, rBL)
	rightR := max32(rTR, rBR)
	topR := max32(rTL, rTR)
	botR := max32(rBL, rBR)

	sr := fill[0] * layer.Opacity
	sg := fill[1] * layer.Opacity
	sb := fill[2] * layer.Opacity
	sa := fill[3] * layer.Opacity
	opaque := sa >= 1
	uR, uG, uB := toUint8(sr), toUint8(sg), toUint8(sb)

	// Compute scissor bounds in pixel-center indices when ClipScissor is active.
	clipMinX, clipMinY := 0, 0
	clipMaxX, clipMaxY := r.width, r.height
	hasScissor := layer.ClipTier() == scene.ClipScissor
	if hasScissor {
		cx := layer.ClipBounds[0] * scale
		cy := layer.ClipBounds[1] * scale
		cx1 := cx + layer.ClipBounds[2]*scale
		cy1 := cy + layer.ClipBounds[3]*scale
		clipMinX = max(clipMinX, int(math.Ceil(float64(cx-0.5))))
		clipMinY = max(clipMinY, int(math.Ceil(float64(cy-0.5))))
		clipMaxX = min(clipMaxX, int(math.Floor(float64(cx1-0.5)))+1)
		clipMaxY = min(clipMaxY, int(math.Floor(float64(cy1-0.5)))+1)
	}

	intY0 := int(math.Ceil(float64(wy0)))
	intY1 := int(math.Floor(float64(wy1)))
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		spanClipMinX := max(area.Min.X, clipMinX)
		spanClipMaxX := min(area.Max.X, clipMaxX)
		spanClipMinY := max(area.Min.Y, clipMinY, intY0)
		spanClipMaxY := min(area.Max.Y, clipMaxY, intY1)

		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride

			innerX0, innerX1 := area.Max.X, area.Min.X
			if py >= spanClipMinY && py < spanClipMaxY && spanClipMinX < spanClipMaxX {
				var xMin, xMax float32
				if fpy >= wy0+topR+0.5 && fpy <= wy1-botR-0.5 {
					xMin, xMax = wx0, wx1
				} else {
					xMin, xMax = wx0+leftR, wx1-rightR
				}
				ix0 := max(spanClipMinX, int(math.Ceil(float64(xMin))))
				ix1 := min(spanClipMaxX, int(math.Floor(float64(xMax))))
				if ix0 < ix1 {
					innerX0, innerX1 = ix0, ix1
					if opaque {
						fillSpanOpaqueRGBA(r.buf[rowOff+ix0*4:rowOff+ix1*4], uR, uG, uB)
					} else {
						blendSpanPremulRGBA(r.buf[rowOff+ix0*4:rowOff+ix1*4], sr, sg, sb, sa)
					}
				}
			}

			// Exact analytical edges outside the pure-interior span.
			if innerX0 >= innerX1 {
				drawRectEdgesRange(r.buf[rowOff:], area.Min.X, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, fill, layer, scale, hasScissor)
			} else {
				if area.Min.X < innerX0 {
					drawRectEdgesRange(r.buf[rowOff:], area.Min.X, innerX0, fpy, cxWorld, cyWorld, hx, hy, radii, fill, layer, scale, hasScissor)
				}
				if innerX1 < area.Max.X {
					drawRectEdgesRange(r.buf[rowOff:], innerX1, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, fill, layer, scale, hasScissor)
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
	fill gpu.ColorF,
	layer scene.LayerGPU,
	scale float32,
	hasScissor bool,
) {
	for px := xStart; px < xEnd; px++ {
		fpx := float32(px) + 0.5
		clipCov := layer.Opacity
		if hasScissor {
			clipCov *= evalLayerClip(layer, scale, fpx, fpy)
		}
		if clipCov <= 0 {
			continue
		}
		dist := sdRoundedBox(fpx-cxWorld, fpy-cyWorld, hx, hy, radii)
		covOut := clamp01(0.5 - dist)
		if covOut <= 0 {
			continue
		}
		m := covOut * clipCov
		blendOverPremul(row[px*4:], fill[0]*m, fill[1]*m, fill[2]*m, fill[3]*m)
	}
}

func fillSpanOpaqueRGBA(dst []byte, r, g, b uint8) {
	px := uint32(r) | uint32(g)<<8 | uint32(b)<<16 | 0xFF000000
	n := len(dst) / 4
	i := 0
	if n >= 2 {
		px64 := uint64(px) | uint64(px)<<32
		for ; i+1 < n; i += 2 {
			off := i * 4
			dst[off+0] = byte(px64)
			dst[off+1] = byte(px64 >> 8)
			dst[off+2] = byte(px64 >> 16)
			dst[off+3] = 255
			dst[off+4] = byte(px64)
			dst[off+5] = byte(px64 >> 8)
			dst[off+6] = byte(px64 >> 16)
			dst[off+7] = 255
		}
	}
	for ; i < n; i++ {
		off := i * 4
		dst[off+0] = r
		dst[off+1] = g
		dst[off+2] = b
		dst[off+3] = 255
	}
}

func blendSpanPremulRGBA(dst []byte, sr, sg, sb, sa float32) {
	const inv255 = float32(1.0 / 255.0)
	invA := 1.0 - sa
	for off := 0; off < len(dst); off += 4 {
		dst[off+0] = toUint8(float32(dst[off+0])*inv255*invA + sr)
		dst[off+1] = toUint8(float32(dst[off+1])*inv255*invA + sg)
		dst[off+2] = toUint8(float32(dst[off+2])*inv255*invA + sb)
		dst[off+3] = toUint8(float32(dst[off+3])*inv255*invA + sa)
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

func (r *Renderer) drawShadow(p scene.Primitive, layer scene.LayerGPU, params []scene.ParamEntry, scale float32) {
	col := gpu.ResolvePrimitiveColor(p, params)
	if col[3] <= 0 {
		return
	}
	blurPx := max32(p.Extra[0]*scale, 0)
	spreadPx := p.Extra[1] * scale
	expandPx := 3*blurPx + max32(spreadPx, 0) + 1

	bounds := r.primitivePixelBounds(p, layer, scale, expandPx)
	if bounds.Empty() {
		return
	}
	inv, ok := invertTransformPx(layer.Transform, scale)
	if !ok {
		return
	}

	hx := max32(p.Bounds[2]*0.5*scale+spreadPx, 0)
	hy := max32(p.Bounds[3]*0.5*scale+spreadPx, 0)
	cxLocal := p.Bounds[0]*scale + p.Bounds[2]*0.5*scale
	cyLocal := p.Bounds[1]*scale + p.Bounds[3]*0.5*scale
	radii := [4]float32{
		max32(p.UVOrRadii[0]*scale+spreadPx, 0),
		max32(p.UVOrRadii[1]*scale+spreadPx, 0),
		max32(p.UVOrRadii[2]*scale+spreadPx, 0),
		max32(p.UVOrRadii[3]*scale+spreadPx, 0),
	}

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
				clipCov := evalLayerClip(layer, scale, fpx, fpy) * layer.Opacity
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

func (r *Renderer) drawGlyph(p scene.Primitive, layer scene.LayerGPU, params []scene.ParamEntry, res gpu.Resources, scale float32) {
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
	bounds := r.primitivePixelBounds(p, layer, scale, 1)
	if bounds.Empty() {
		return
	}
	inv, ok := invertTransformPx(layer.Transform, scale)
	if !ok {
		return
	}

	gx := p.Bounds[0] * scale
	gy := p.Bounds[1] * scale
	gw := p.Bounds[2] * scale
	gh := p.Bounds[3] * scale
	if gw <= 0 || gh <= 0 {
		return
	}

	ink := gpu.ResolvePrimitiveColor(p, params)
	isColored := p.Flags&scene.PrimFlagColored != 0 || p.AtlasKind == scene.AtlasColor
	isSubpixel := p.Flags&scene.PrimFlagSubpixel != 0

	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	if uw <= 0 || vh <= 0 {
		return
	}

	stride := r.width * 4
	pStride := pg.W * pg.BPP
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
				clipCov := evalLayerClip(layer, scale, fpx, fpy) * layer.Opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				tx := (lx - gx) / gw
				ty := (ly - gy) / gh
				if tx < 0 || tx >= 1 || ty < 0 || ty >= 1 {
					continue
				}
				su := u0 + tx*uw
				sv := v0 + ty*vh

				if isSubpixel && pg.BPP == 4 {
					mr, mg, mb, _ := sampleRGBA8(pix, pg.W, pg.H, pStride, u0, v0, uw, vh, su, sv)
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
					sr, sg, sb, sa := sampleRGBA8(pix, pg.W, pg.H, pStride, u0, v0, uw, vh, su, sv)
					if sa <= 0 {
						continue
					}
					m := clipCov
					if ink[3] > 0 && p.ParamID != 0 {
						sr *= ink[0]
						sg *= ink[1]
						sb *= ink[2]
						sa *= ink[3]
					}
					blendOverPremul(r.buf[rowOff+px*4:], sr*m, sg*m, sb*m, sa*m)
				} else {
					cov := sampleA8(pix, pg.W, pg.H, pStride, pg.BPP, u0, v0, uw, vh, su, sv)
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

func (r *Renderer) drawImage(p scene.Primitive, layer scene.LayerGPU, params []scene.ParamEntry, res gpu.Resources, scale float32, frame uint64) {
	if res.Images == nil {
		return
	}
	img, ok := res.Images.Get(p.AuxID, frame)
	if !ok || img.Width <= 0 || img.Height <= 0 || len(img.Pix) == 0 {
		return
	}

	bounds := r.primitivePixelBounds(p, layer, scale, 1)
	if bounds.Empty() {
		return
	}
	inv, ok := invertTransformPx(layer.Transform, scale)
	if !ok {
		return
	}

	ix := p.Bounds[0] * scale
	iy := p.Bounds[1] * scale
	iw := p.Bounds[2] * scale
	ih := p.Bounds[3] * scale
	if iw <= 0 || ih <= 0 {
		return
	}
	hx := iw * 0.5
	hy := ih * 0.5
	cxLocal := ix + hx
	cyLocal := iy + hy
	rad := max32(p.Extra[0]*scale, 0)
	radii := [4]float32{rad, rad, rad, rad}

	tint := gpu.ColorF{1, 1, 1, 1}
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		tint = gpu.ResolvePrimitiveColor(p, params)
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
				clipCov := evalLayerClip(layer, scale, fpx, fpy) * layer.Opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				var edgeCov float32 = 1
				if rad > 0 {
					edgeCov = clamp01(0.5 - sdRoundedBox(lx-cxLocal, ly-cyLocal, hx, hy, radii))
				} else if lx < ix || lx >= ix+iw || ly < iy || ly >= iy+ih {
					edgeCov = 0
				}
				if edgeCov <= 0 {
					continue
				}
				tx := (lx - ix) / iw
				ty := (ly - iy) / ih
				su := u0 + tx*uw
				sv := v0 + ty*vh

				sr, sg, sb, sa := sampleImage(img, u0, v0, uw, vh, su, sv)
				m := edgeCov * clipCov
				blendOverPremul(
					r.buf[rowOff+px*4:],
					sr*tint[0]*m,
					sg*tint[1]*m,
					sb*tint[2]*m,
					sa*tint[3]*m,
				)
			}
		}
	}
}

func (r *Renderer) drawBackdropBlur(p scene.Primitive, layer scene.LayerGPU, params []scene.ParamEntry, scale float32) {
	radiusPx := max32(p.Extra[0]*scale, 0)
	bounds := r.primitivePixelBounds(p, layer, scale, 1)
	if bounds.Empty() {
		return
	}
	inv, ok := invertTransformPx(layer.Transform, scale)
	if !ok {
		return
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	need := len(r.buf)
	if cap(r.blurSrc) < need {
		r.blurSrc = make([]byte, need)
	} else {
		r.blurSrc = r.blurSrc[:need]
	}
	if cap(r.blurTmp) < need {
		r.blurTmp = make([]byte, need)
	} else {
		r.blurTmp = r.blurTmp[:need]
	}

	// Copy the dirty backdrop region + blur kernel halo before writing blended result.
	halo := int(math.Ceil(float64(radiusPx)))
	if halo < 1 {
		halo = 1
	}
	stride := r.width * 4
	blurRegion := bounds.Inset(-halo).Intersect(fullRect)
	if blurRegion.Empty() {
		return
	}
	copyRectRGBA(r.blurSrc, r.buf, stride, blurRegion)

	kRadius := int(math.Round(float64(radiusPx * 0.5)))
	if kRadius > 24 {
		kRadius = 24
	}
	if kRadius >= 1 {
		boxBlurH(r.blurTmp, r.blurSrc, stride, blurRegion, fullRect, kRadius)
		boxBlurV(r.blurSrc, r.blurTmp, stride, bounds.Intersect(fullRect), blurRegion, kRadius)
		boxBlurH(r.blurTmp, r.blurSrc, stride, blurRegion, fullRect, kRadius)
		boxBlurV(r.blurSrc, r.blurTmp, stride, bounds.Intersect(fullRect), blurRegion, kRadius)
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxLocal := p.Bounds[0]*scale + hx
	cyLocal := p.Bounds[1]*scale + hy
	radii := scaleArr4(p.UVOrRadii, scale)

	tint := gpu.ResolvePrimitiveColor(p, params)
	hasTint := p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(fullRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalLayerClip(layer, scale, fpx, fpy) * layer.Opacity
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
				br := float32(r.blurSrc[off+0]) / 255.0
				bg := float32(r.blurSrc[off+1]) / 255.0
				bb := float32(r.blurSrc[off+2]) / 255.0
				ba := float32(r.blurSrc[off+3]) / 255.0
				if hasTint && tint[3] > 0 {
					invTA := 1.0 - tint[3]
					br = tint[0] + br*invTA
					bg = tint[1] + bg*invTA
					bb = tint[2] + bb*invTA
					ba = tint[3] + ba*invTA
				}
				// Lerp between sharp destination and frosted result by m.
				drOld := float32(r.buf[off+0]) / 255.0
				dgOld := float32(r.buf[off+1]) / 255.0
				dbOld := float32(r.buf[off+2]) / 255.0
				daOld := float32(r.buf[off+3]) / 255.0
				r.buf[off+0] = toUint8((br-drOld)*m + drOld)
				r.buf[off+1] = toUint8((bg-dgOld)*m + dgOld)
				r.buf[off+2] = toUint8((bb-dbOld)*m + dbOld)
				r.buf[off+3] = toUint8((ba-daOld)*m + daOld)
			}
		}
	}
}

func (r *Renderer) drawClipMask(p scene.Primitive, layer scene.LayerGPU, params []scene.ParamEntry, res gpu.Resources, scale float32) {
	pa := res.ClipMaskAtlas()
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
	bounds := r.primitivePixelBounds(p, layer, scale, 1)
	if bounds.Empty() {
		return
	}
	inv, ok := invertTransformPx(layer.Transform, scale)
	if !ok {
		return
	}

	mx := p.Bounds[0] * scale
	my := p.Bounds[1] * scale
	mw := p.Bounds[2] * scale
	mh := p.Bounds[3] * scale
	if mw <= 0 || mh <= 0 {
		return
	}
	u0, v0, uw, vh := p.UVOrRadii[0], p.UVOrRadii[1], p.UVOrRadii[2], p.UVOrRadii[3]
	if uw <= 0 || vh <= 0 {
		return
	}
	ink := gpu.ResolvePrimitiveColor(p, params)
	if p.ParamID == 0 && p.Flags&scene.PrimFlagInlineColor == 0 {
		ink = gpu.ColorF{1, 1, 1, 1}
	}

	stride := r.width * 4
	pStride := pg.W * pg.BPP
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
				clipCov := evalLayerClip(layer, scale, fpx, fpy) * layer.Opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				tx := (lx - mx) / mw
				ty := (ly - my) / mh
				if tx < 0 || tx >= 1 || ty < 0 || ty >= 1 {
					continue
				}
				su := u0 + tx*uw
				sv := v0 + ty*vh
				cov := sampleA8(pix, pg.W, pg.H, pStride, pg.BPP, u0, v0, uw, vh, su, sv)
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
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
	dx := max32(qx, 0)
	dy := max32(qy, 0)
	outDist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
	inDist := min32(max32(qx, qy), 0)
	return outDist + inDist - rad
}

func evalLayerClip(layer scene.LayerGPU, scale, fpx, fpy float32) float32 {
	tier := layer.ClipTier()
	if tier == scene.ClipNone {
		return 1
	}
	cx := layer.ClipBounds[0] * scale
	cy := layer.ClipBounds[1] * scale
	cw := layer.ClipBounds[2] * scale
	ch := layer.ClipBounds[3] * scale
	if cw <= 0 || ch <= 0 {
		return 0
	}
	if fpx < cx || fpx > cx+cw || fpy < cy || fpy > cy+ch {
		return 0
	}
	if tier == scene.ClipRoundedSDF || (tier == scene.ClipStencil && (layer.ClipRadii[0] > 0 || layer.ClipRadii[1] > 0 || layer.ClipRadii[2] > 0 || layer.ClipRadii[3] > 0)) {
		hx := cw * 0.5
		hy := ch * 0.5
		radii := scaleArr4(layer.ClipRadii, scale)
		d := sdRoundedBox(fpx-(cx+hx), fpy-(cy+hy), hx, hy, radii)
		return clamp01(0.5 - d)
	}
	return 1
}

// shadowGaussianCov matches MSL smooth Gaussian CDF approximation cleanly.
func shadowGaussianCov(distPx, blurPx float32) float32 {
	if blurPx <= 0 {
		return clamp01(0.5 - distPx)
	}
	sigma := blurPx * 0.5
	z := distPx / (sigma * 1.41421356)
	return float32(0.5 * math.Erfc(float64(z)))
}

func sampleA8(pix []byte, w, h, stride, bpp int, u0, v0, uw, vh, su, sv float32) float32 {
	minX := int(math.Floor(float64(u0)))
	minY := int(math.Floor(float64(v0)))
	maxX := min(int(math.Ceil(float64(u0+uw)))-1, w-1)
	maxY := min(int(math.Ceil(float64(v0+vh)))-1, h-1)
	if minX > maxX || minY > maxY {
		return 0
	}

	x := su - 0.5
	y := sv - 0.5
	x0 := clampInt(int(math.Floor(float64(x))), minX, maxX)
	y0 := clampInt(int(math.Floor(float64(y))), minY, maxY)
	x1 := clampInt(x0+1, minX, maxX)
	y1 := clampInt(y0+1, minY, maxY)
	fx := clamp01(x - float32(int(math.Floor(float64(x)))))
	fy := clamp01(y - float32(int(math.Floor(float64(y)))))

	ch := 0
	if bpp == 4 {
		ch = 3
	}
	v00 := float32(pix[y0*stride+x0*bpp+ch]) / 255.0
	v10 := float32(pix[y0*stride+x1*bpp+ch]) / 255.0
	v01 := float32(pix[y1*stride+x0*bpp+ch]) / 255.0
	v11 := float32(pix[y1*stride+x1*bpp+ch]) / 255.0
	top := v00 + (v10-v00)*fx
	bot := v01 + (v11-v01)*fx
	return top + (bot-top)*fy
}

func sampleRGBA8(pix []byte, w, h, stride int, u0, v0, uw, vh, su, sv float32) (r, g, b, a float32) {
	minX := clampInt(int(math.Floor(float64(u0))), 0, w-1)
	minY := clampInt(int(math.Floor(float64(v0))), 0, h-1)
	maxX := clampInt(int(math.Ceil(float64(u0+uw)))-1, minX, w-1)
	maxY := clampInt(int(math.Ceil(float64(v0+vh)))-1, minY, h-1)

	x := su - 0.5
	y := sv - 0.5
	x0 := clampInt(int(math.Floor(float64(x))), minX, maxX)
	y0 := clampInt(int(math.Floor(float64(y))), minY, maxY)
	x1 := clampInt(x0+1, minX, maxX)
	y1 := clampInt(y0+1, minY, maxY)
	fx := clamp01(x - float32(int(math.Floor(float64(x)))))
	fy := clamp01(y - float32(int(math.Floor(float64(y)))))

	p00 := pix[y0*stride+x0*4:]
	p10 := pix[y0*stride+x1*4:]
	p01 := pix[y1*stride+x0*4:]
	p11 := pix[y1*stride+x1*4:]

	r = bilerpU8(p00[0], p10[0], p01[0], p11[0], fx, fy)
	g = bilerpU8(p00[1], p10[1], p01[1], p11[1], fx, fy)
	b = bilerpU8(p00[2], p10[2], p01[2], p11[2], fx, fy)
	a = bilerpU8(p00[3], p10[3], p01[3], p11[3], fx, fy)
	return r, g, b, a
}

func sampleImage(img gpu.ImageEntry, u0, v0, uw, vh, su, sv float32) (r, g, b, a float32) {
	if img.Format == gpu.FormatA8 {
		cov := sampleA8(img.Pix, img.Width, img.Height, img.Stride, 1, u0, v0, uw, vh, su, sv)
		return cov, cov, cov, cov
	}
	r, g, b, a = sampleRGBA8(img.Pix, img.Width, img.Height, img.Stride, u0, v0, uw, vh, su, sv)
	if img.Format == gpu.FormatBGRA8Premul {
		r, b = b, r
	}
	return r, g, b, a
}

func bilerpU8(c00, c10, c01, c11 uint8, fx, fy float32) float32 {
	const inv255 = float32(1.0 / 255.0)
	v00 := float32(c00) * inv255
	v10 := float32(c10) * inv255
	v01 := float32(c01) * inv255
	v11 := float32(c11) * inv255
	top := v00 + (v10-v00)*fx
	bot := v01 + (v11-v01)*fx
	return top + (bot-top)*fy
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
	const inv255 = float32(1.0 / 255.0)
	invA := 1.0 - sa
	dr := float32(dst[0])*inv255*invA + sr
	dg := float32(dst[1])*inv255*invA + sg
	db := float32(dst[2])*inv255*invA + sb
	da := float32(dst[3])*inv255*invA + sa
	dst[0] = toUint8(dr)
	dst[1] = toUint8(dg)
	dst[2] = toUint8(db)
	dst[3] = toUint8(da)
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
	if rowBytes <= 0 {
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := y*stride + r.Min.X*4
		clear(buf[off : off+rowBytes])
	}
}

func copyRectRGBA(dst, src []byte, stride int, r image.Rectangle) {
	rowBytes := r.Dx() * 4
	if rowBytes <= 0 {
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := y*stride + r.Min.X*4
		copy(dst[off:off+rowBytes], src[off:off+rowBytes])
	}
}

func rgbaToBGRAMRect(dstBGRA, srcRGBA []byte, stride int, r image.Rectangle) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := y * stride
		for x := r.Min.X; x < r.Max.X; x++ {
			off := row + x*4
			s0, s1, s2, s3 := srcRGBA[off+0], srcRGBA[off+1], srcRGBA[off+2], srcRGBA[off+3]
			dstBGRA[off+0] = s2
			dstBGRA[off+1] = s1
			dstBGRA[off+2] = s0
			dstBGRA[off+3] = s3
		}
	}
}

func boxBlurH(dst, src []byte, stride int, target, clampRect image.Rectangle, radius int) {
	span := uint32(radius*2 + 1)
	half := uint32(radius)
	minX, maxX := clampRect.Min.X, clampRect.Max.X-1
	if minX > maxX {
		return
	}
	for y := target.Min.Y; y < target.Max.Y; y++ {
		row := y * stride
		var sr, sg, sb, sa uint32
		xStart := target.Min.X
		for k := -radius; k <= radius; k++ {
			sx := clampInt(xStart+k, minX, maxX)
			off := row + sx*4
			sr += uint32(src[off+0])
			sg += uint32(src[off+1])
			sb += uint32(src[off+2])
			sa += uint32(src[off+3])
		}
		for x := xStart; x < target.Max.X; x++ {
			out := row + x*4
			dst[out+0] = uint8((sr + half) / span)
			dst[out+1] = uint8((sg + half) / span)
			dst[out+2] = uint8((sb + half) / span)
			dst[out+3] = uint8((sa + half) / span)
			if x+1 < target.Max.X {
				leaveX := clampInt(x-radius, minX, maxX)
				enterX := clampInt(x+1+radius, minX, maxX)
				lo := row + leaveX*4
				eo := row + enterX*4
				sr += uint32(src[eo+0]) - uint32(src[lo+0])
				sg += uint32(src[eo+1]) - uint32(src[lo+1])
				sb += uint32(src[eo+2]) - uint32(src[lo+2])
				sa += uint32(src[eo+3]) - uint32(src[lo+3])
			}
		}
	}
}

func boxBlurV(dst, src []byte, stride int, target, clampRect image.Rectangle, radius int) {
	span := uint32(radius*2 + 1)
	half := uint32(radius)
	minY, maxY := clampRect.Min.Y, clampRect.Max.Y-1
	if minY > maxY {
		return
	}
	yStart := target.Min.Y
	for x := target.Min.X; x < target.Max.X; x++ {
		var sr, sg, sb, sa uint32
		colOff := x * 4
		for k := -radius; k <= radius; k++ {
			sy := clampInt(yStart+k, minY, maxY)
			off := sy*stride + colOff
			sr += uint32(src[off+0])
			sg += uint32(src[off+1])
			sb += uint32(src[off+2])
			sa += uint32(src[off+3])
		}
		for y := yStart; y < target.Max.Y; y++ {
			out := y*stride + colOff
			dst[out+0] = uint8((sr + half) / span)
			dst[out+1] = uint8((sg + half) / span)
			dst[out+2] = uint8((sb + half) / span)
			dst[out+3] = uint8((sa + half) / span)
			if y+1 < target.Max.Y {
				leaveY := clampInt(y-radius, minY, maxY)
				enterY := clampInt(y+1+radius, minY, maxY)
				lo := leaveY*stride + colOff
				eo := enterY*stride + colOff
				sr += uint32(src[eo+0]) - uint32(src[lo+0])
				sg += uint32(src[eo+1]) - uint32(src[lo+1])
				sb += uint32(src[eo+2]) - uint32(src[lo+2])
				sa += uint32(src[eo+3]) - uint32(src[lo+3])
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
