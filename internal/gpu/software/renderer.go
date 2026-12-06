package software

import (
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

// Renderer is the deterministic CPU golden reference backend implementing
// gpu.Renderer and gpu.ReadbackRenderer. Its framebuffer is canonical
// premultiplied RGBA8, converted to BGRA8 only inside damaged regions for
// platform.RenderHost / platform.DamageHost presentation.
type renderTarget struct {
	buf     []byte
	width   int
	height  int
	stride  int
	originX int
	originY int
}

func (t *renderTarget) rect() image.Rectangle {
	return image.Rect(t.originX, t.originY, t.originX+t.width, t.originY+t.height)
}

func (t *renderTarget) rowAt(py int) []byte {
	off := (py - t.originY) * t.stride
	return t.buf[off : off+t.stride]
}

type transientRT struct {
	target  renderTarget
	backing []byte
	inUse   bool
}

type Renderer struct {
	host   driver.RenderHost
	width  int
	height int
	scale  float32

	buf              []byte // premultiplied RGBA8 (width * height * 4)
	presentBuf       []byte // premultiplied BGRA8 for RenderHost presentation
	target            renderTarget
	blurSrc           []byte                           // packed RGBA8 snapshot for backdrop blur
	customBackdropBuf []byte                           // packed RGBA8 snapshot for ReadsBackdrop custom shaders
	blurMips          [gpu.MaxProgressiveLevels][]byte // pooled Dual-Kawase blur pyramid buffers
	blurProgTmp      []byte                           // pooled scratch for progressive mip tent filter
	blurFullTmp      []byte                           // pooled scratch for full-res element blur upsample
	rtPool           []transientRT
	exportRTs        map[uint16]*transientRT
	passRTIdx        []int
	passExportIDs    []uint16
	passDirtyScratch [1]image.Rectangle
	shadowCovScratch []float32 // reusable 1D coverage cache for axis-aligned shadow bands

	damageScratch [32]image.Rectangle
	dirtyRects    []image.Rectangle
	damageUnion   image.Rectangle

	residency      driver.ResidencyTier
	firstPresented bool
	hasRendered    bool
	presentValid   bool
	frameSeq       atomic.Uint64
	overlayDirty   *[32]image.Rectangle
}

// NewRenderer creates an offscreen CPU software Renderer sized to width x height physical pixels.
func NewRenderer(width, height int, scale float32) *Renderer {
	r := &Renderer{}
	r.Resize(width, height, scale)
	return r
}

// NewHostRenderer creates a CPU software Renderer bound to host for Present().
func NewHostRenderer(host driver.RenderHost) *Renderer {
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
		ExternalTexture:  true,
		ExternalYCbCr:    true,
		SubtreeExport:    true,
		CustomShaders:    true,
		MaxTextureSize:   16384,
		MaxInFlight:      1,
		HardwareMSAA:     0,
		NativeCompositor: false,
	}
}

// ExportOffscreenTexture exposes the retained software framebuffer slice cleanly.
func (r *Renderer) ExportOffscreenTexture() (gpu.ExternalTextureDesc, bool) {
	if r == nil || r.width <= 0 || r.height <= 0 || len(r.buf) < r.width*r.height*4 {
		return gpu.ExternalTextureDesc{}, false
	}
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         r.width,
		Height:        r.height,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		BackendHint:   gpu.BackendSoftware,
		CPUPixels:     r.buf,
		CPUStride:     r.width * 4,
	}, true
}

// BufferAge reports the age of the retained backing framebuffer.
func (r *Renderer) BufferAge() int {
	if r.hasRendered {
		return 1
	}
	return 0
}

// Resize resizes the internal RGBA8 framebuffer when dimensions change.
func (r *Renderer) Resize(width, height int, scale float32) error {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	if scale <= 0 {
		scale = 1
	}
	scaleChanged := scale != r.scale
	r.scale = scale
	if width == r.width && height == r.height && !scaleChanged {
		return nil
	}
	r.width = width
	r.height = height
	r.hasRendered = false
	r.presentValid = false
	r.dirtyRects = r.dirtyRects[:0]
	r.damageUnion = image.Rectangle{}
	size := width * height * 4
	if size == 0 {
		r.buf = nil
		r.presentBuf = nil
		return nil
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
	return nil
}

func (r *Renderer) releaseBlurAndPassScratch() {
	r.blurSrc = nil
	r.blurMips = [gpu.MaxProgressiveLevels][]byte{}
	r.blurProgTmp = nil
	r.blurFullTmp = nil
	r.shadowCovScratch = nil
	r.rtPool = nil
	r.passRTIdx = nil
	r.passExportIDs = nil
	clear(r.exportRTs)
}

// SetResidency trims transient blur/present scratch according to residency tier.
func (r *Renderer) SetResidency(tier driver.ResidencyTier) {
	r.residency = tier
	switch tier {
	case driver.ResidencyTier1A, driver.ResidencyTier1B:
		r.releaseBlurAndPassScratch()
	case driver.ResidencyHidden, driver.ResidencyLowMemory:
		r.releaseBlurAndPassScratch()
		r.presentBuf = nil
		r.presentValid = false
	}
}

var (
	_ gpu.Renderer                = (*Renderer)(nil)
	_ gpu.ReadbackRenderer        = (*Renderer)(nil)
	_ gpu.SessionResetter         = (*Renderer)(nil)
	_ gpu.OffscreenTargetExporter = (*Renderer)(nil)
	_ gpu.ExportPassReader        = (*Renderer)(nil)
	_ gpu.OverlayRenderer  = (*Renderer)(nil)
)

// Destroy releases internal framebuffers.
func (r *Renderer) Destroy() {
	r.buf = nil
	r.presentBuf = nil
	r.target = renderTarget{}
	r.releaseBlurAndPassScratch()
	r.dirtyRects = nil
	r.overlayDirty = nil
	r.hasRendered = false
	r.presentValid = false
	r.width = 0
	r.height = 0
}

// ResetSession resets frame history and damage state while preserving the backing framebuffer.
func (r *Renderer) ResetSession() {
	r.hasRendered = false
	r.presentValid = false
	r.dirtyRects = r.dirtyRects[:0]
	r.damageUnion = image.Rectangle{}
}

// RenderOverlay composites a secondary host-owned FramePlan over the current
// framebuffer without clearing previous contents.
func (r *Renderer) RenderOverlay(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if plan == nil || len(plan.Batches) == 0 || r.width <= 0 || r.height <= 0 || len(r.buf) < r.width*r.height*4 {
		return stats, nil
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	if r.overlayDirty == nil {
		r.overlayDirty = new([32]image.Rectangle)
	}
	ovDirty := r.overlayDirty[:0]
	if plan.FullDamage || len(plan.DamageRects) == 0 {
		ovDirty = append(ovDirty, fullRect)
		stats.FullDamage = true
	} else {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if clamped.Empty() {
				continue
			}
			if clamped == fullRect || len(ovDirty) >= len(r.overlayDirty) {
				ovDirty = append(ovDirty[:0], fullRect)
				stats.FullDamage = true
				break
			}
			ovDirty = append(ovDirty, clamped)
		}
	}
	if len(ovDirty) == 0 {
		return stats, nil
	}
	stats.DamageRects = uint32(len(ovDirty))

	frame := r.frameSeq.Add(1)
	prevDirty := r.dirtyRects
	prevUnion := r.damageUnion

	r.dirtyRects = ovDirty
	r.damageUnion = rectSliceUnion(ovDirty)
	if res.AtlasLocker != nil {
		res.AtlasLocker.Lock()
	}
	r.target = renderTarget{
		buf:    r.buf,
		width:  r.width,
		height: r.height,
		stride: r.width * 4,
	}
	if plan.Flags&scene.PlanHasPasses != 0 && len(plan.Passes) > 0 {
		r.renderPassGraph(plan, res, scale, frame, &stats)
	} else {
		r.renderBatchRange(plan.Batches, plan, res, scale, frame, &stats)
	}
	if res.AtlasLocker != nil {
		res.AtlasLocker.Unlock()
	}

	// Merge overlay dirty rects back into r.dirtyRects so Present covers both layers.
	merged := r.damageScratch[:0]
	for _, dr := range prevDirty {
		if !dr.Empty() && len(merged) < len(r.damageScratch) {
			merged = append(merged, dr)
		}
	}
	for _, dr := range ovDirty {
		if len(merged) >= len(r.damageScratch) {
			merged = append(merged[:0], fullRect)
			break
		}
		merged = append(merged, dr)
	}
	if len(merged) == 0 {
		merged = append(merged, fullRect)
	}
	r.dirtyRects = merged
	r.damageUnion = prevUnion.Union(r.damageUnion)
	r.hasRendered = true
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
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
	stats.FullDamage = r.collectDamage(plan, fullRect)
	if len(r.dirtyRects) == 0 {
		r.damageUnion = image.Rectangle{}
		stats.EncodeNS = time.Since(start).Nanoseconds()
		return stats, nil
	}
	stats.DamageRects = uint32(len(r.dirtyRects))
	r.damageUnion = rectSliceUnion(r.dirtyRects)

	if res.AtlasLocker != nil {
		res.AtlasLocker.Lock()
	}
	r.target = renderTarget{
		buf:    r.buf,
		width:  r.width,
		height: r.height,
		stride: r.width * 4,
	}

	if plan.Flags&scene.PlanHasPasses != 0 && len(plan.Passes) > 0 {
		r.renderPassGraph(plan, res, scale, frame, &stats)
	} else {
		bgCoverRect := firstOpaqueBackgroundCover(plan.Batches, plan, scale, r.width, r.height, res)
		for _, dr := range r.dirtyRects {
			if !dr.In(bgCoverRect) {
				clearTargetRectRGBA(&r.target, dr)
			}
		}
		r.renderBatchRange(plan.Batches, plan, res, scale, frame, &stats)
	}

	if res.AtlasLocker != nil {
		res.AtlasLocker.Unlock()
	}
	r.hasRendered = true
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

func localDamageBounds(layer scene.LayerGPU, damageUnion image.Rectangle, invScale float32) (minX, minY, maxX, maxY float32) {
	tx, ty := layer.Transform[4], layer.Transform[5]
	minX = float32(damageUnion.Min.X-4)*invScale - tx
	minY = float32(damageUnion.Min.Y-4)*invScale - ty
	maxX = float32(damageUnion.Max.X+4)*invScale - tx
	maxY = float32(damageUnion.Max.Y+4)*invScale - ty
	return minX, minY, maxX, maxY
}

func (r *Renderer) renderBatchRange(batches []scene.DrawBatch, plan *scene.FramePlan, res gpu.Resources, scale float32, frame uint64, stats *gpu.FrameStats) {
	for _, batch := range batches {
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[batch.LayerID]
		crossLayer := batch.Clip == scene.ClipNone && !layer.HasClipChain()
		if !crossLayer && (!layer.Visible() || layer.Opacity <= 0) {
			continue
		}
		startIdx := int(batch.Range.Start)
		endIdx := startIdx + int(batch.Range.Count)
		if startIdx < 0 || endIdx > len(plan.Primitives) {
			continue
		}

		curLayerID := batch.LayerID
		var pl preparedLayer
		plOK := false
		if layer.Visible() && layer.Opacity > 0 {
			pl = prepareLayer(layer, plan.Transforms3D, scale, r.target.rect(), plan.Clips, res)
			plOK = pl.invOK && (!pl.hasClip || !pl.clipPixRect.Empty())
		}
		if !crossLayer && (!plOK || (pl.hasClip && pl.clipPixRect.Intersect(r.damageUnion).Empty())) {
			continue
		}

		useLocalCull := plOK && pl.axisAligned && !pl.is3D
		var dmgMinX, dmgMinY, dmgMaxX, dmgMaxY float32
		if useLocalCull {
			dmgMinX, dmgMinY, dmgMaxX, dmgMaxY = localDamageBounds(pl.layer, r.damageUnion, pl.invScale)
		}

		prims := plan.Primitives[startIdx:endIdx]
		stats.Draws++
		stats.Instances += uint32(len(prims))

		for i := range prims {
			p := &prims[i]
			if crossLayer && p.LayerID != curLayerID {
				curLayerID = p.LayerID
				plOK = false
				useLocalCull = false
				if int(curLayerID) < len(plan.Layers) {
					l := plan.Layers[curLayerID]
					if l.Visible() && l.Opacity > 0 {
						pl = prepareLayer(l, plan.Transforms3D, scale, r.target.rect(), plan.Clips, res)
						plOK = pl.invOK && (!pl.hasClip || !pl.clipPixRect.Empty())
						if plOK && pl.axisAligned && !pl.is3D {
							useLocalCull = true
							dmgMinX, dmgMinY, dmgMaxX, dmgMaxY = localDamageBounds(pl.layer, r.damageUnion, pl.invScale)
						}
					}
				}
			}
			if !plOK {
				continue
			}
			if useLocalCull {
				switch p.Kind {
				case scene.PrimRect, scene.PrimGlyph, scene.PrimImage, scene.PrimDecoration, scene.PrimCurve, scene.PrimCustom:
					if p.Bounds[1] > dmgMaxY || p.Bounds[1]+p.Bounds[3] < dmgMinY ||
						p.Bounds[0] > dmgMaxX || p.Bounds[0]+p.Bounds[2] < dmgMinX {
						continue
					}
				}
			}
			switch p.Kind {
			case scene.PrimRect:
				r.drawRect(p, &pl, plan.Params, plan.Brushes, plan.GradientStops, scale)
			case scene.PrimShadow:
				r.drawShadow(p, &pl, plan.Params, scale)
			case scene.PrimDecoration:
				r.drawDecoration(p, &pl, plan.Params, scale)
			case scene.PrimGlyph:
				r.drawGlyph(p, &pl, plan.Params, res, scale)
			case scene.PrimImage:
				r.drawImage(p, &pl, plan.Params, res, scale, frame)
			case scene.PrimBackdropBlur:
				stats.BlurPasses++
				r.drawBackdropBlur(p, &pl, plan.Params, scale)
			case scene.PrimClipMask:
				r.drawClipMask(p, &pl, plan.Params, res, scale)
			case scene.PrimCurve:
				r.drawCurve(p, &pl, plan.Params, plan.Brushes, plan.GradientStops, plan.CurveShapes, plan.CurveSegs, plan.CurveBands, plan.CurveIndices, scale)
			case scene.PrimCustom:
				stats.CustomDraws++
				r.drawCustom(p, &pl, plan, res, scale)
			}
		}
	}
}

// collectDamage populates r.dirtyRects without heap allocation for <= 32 rects.
func (r *Renderer) collectDamage(plan *scene.FramePlan, fullRect image.Rectangle) (fullDamage bool) {
	r.dirtyRects = r.damageScratch[:0]
	if plan.FullDamage || plan.BufferAge == 0 || !r.hasRendered {
		r.dirtyRects = append(r.dirtyRects, fullRect)
		return true
	}
	for _, dr := range plan.DamageRects {
		if clamped := dr.Intersect(fullRect); !clamped.Empty() {
			r.dirtyRects = append(r.dirtyRects, clamped)
		}
	}
	return false
}

func rectSliceUnion(rects []image.Rectangle) image.Rectangle {
	var u image.Rectangle
	for _, r := range rects {
		if u.Empty() {
			u = r
		} else {
			u = u.Union(r)
		}
	}
	return u
}

func firstOpaqueBackgroundCover(batches []scene.DrawBatch, plan *scene.FramePlan, scale float32, width, height int, res gpu.Resources) image.Rectangle {
	for _, batch := range batches {
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		startIdx := int(batch.Range.Start)
		endIdx := startIdx + int(batch.Range.Count)
		if startIdx < 0 || endIdx > len(plan.Primitives) {
			continue
		}
		p := &plan.Primitives[startIdx]
		layerID := batch.LayerID
		if batch.Clip == scene.ClipNone && !plan.Layers[batch.LayerID].HasClipChain() {
			if int(p.LayerID) >= len(plan.Layers) {
				continue
			}
			layerID = p.LayerID
		}
		layer := plan.Layers[layerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}
		if layer.Opacity >= 1 &&
			!layer.HasClipChain() &&
			p.Kind == scene.PrimRect &&
			p.Flags&scene.PrimFlagGradient == 0 &&
			p.Extra[0] <= 0 &&
			p.UVOrRadii[0] <= 0 && p.UVOrRadii[1] <= 0 && p.UVOrRadii[2] <= 0 && p.UVOrRadii[3] <= 0 &&
			!layer.IsTransform3D() &&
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
					pl := prepareLayer(layer, plan.Transforms3D, scale, image.Rect(0, 0, width, height), plan.Clips, res)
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
