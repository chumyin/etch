package software

import (
	"image"
	"math"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type renderTarget struct {
	buf                   []byte
	depth                 []float32
	width, height, stride int
	originX, originY      int
	roi                   geom.RectF
	active                bool
}

func (t *renderTarget) rect() image.Rectangle {
	return image.Rect(t.originX, t.originY, t.originX+t.width, t.originY+t.height)
}

func (t *renderTarget) rowAt(py int) []byte {
	off := (py - t.originY) * t.stride
	return t.buf[off : off+t.stride]
}

func (t *renderTarget) depthIndex(px, py int) int {
	return (py-t.originY)*t.width + (px - t.originX)
}

func (t *renderTarget) ensure(w, h, ox, oy int, roi geom.RectF, needDepth bool) {
	t.width, t.height, t.stride, t.originX, t.originY, t.roi, t.active = w, h, w*4, ox, oy, roi, true
	pixLen := t.stride * h
	if pixLen <= 0 {
		t.buf, t.depth = t.buf[:0], t.depth[:0]
		return
	}
	t.buf = growBytes(t.buf, pixLen)
	if needDepth {
		if dLen := w * h; cap(t.depth) < dLen {
			t.depth = make([]float32, dLen)
		} else {
			t.depth = t.depth[:dLen]
		}
	}
}

func growBytes(b []byte, n int) []byte {
	if cap(b) >= n {
		return b[:n]
	}
	return make([]byte, n)
}

func (t *renderTarget) clear(clearCol [4]float32, clearDepth bool) {
	if len(t.buf) > 0 {
		if clearCol == [4]float32{} {
			clear(t.buf)
		} else {
			r, g, b, a := toUint8(clearCol[0]), toUint8(clearCol[1]), toUint8(clearCol[2]), toUint8(clearCol[3])
			for i := 0; i < len(t.buf); i += 4 {
				t.buf[i+0], t.buf[i+1], t.buf[i+2], t.buf[i+3] = r, g, b, a
			}
		}
	}
	if clearDepth {
		for i := range t.depth {
			t.depth[i] = 1.0
		}
	}
}

func (t *renderTarget) clearRects(clearCol [4]float32, clearDepth bool, rects []image.Rectangle) {
	var cr, cg, cb, ca uint8
	hasCol := clearCol != [4]float32{}
	if hasCol {
		cr, cg, cb, ca = toUint8(clearCol[0]), toUint8(clearCol[1]), toUint8(clearCol[2]), toUint8(clearCol[3])
	}
	tRect := t.rect()
	for _, rc := range rects {
		rc = rc.Intersect(tRect)
		if rc.Empty() {
			continue
		}
		x0, x1 := (rc.Min.X-t.originX)*4, (rc.Max.X-t.originX)*4
		for py := rc.Min.Y; py < rc.Max.Y; py++ {
			row := t.rowAt(py)[x0:x1]
			if !hasCol {
				clear(row)
			} else {
				for i := 0; i < len(row); i += 4 {
					row[i+0], row[i+1], row[i+2], row[i+3] = cr, cg, cb, ca
				}
			}
			if clearDepth {
				dOff := (py-t.originY)*t.width + (rc.Min.X - t.originX)
				dRow := t.depth[dOff : dOff+rc.Dx()]
				for i := range dRow {
					dRow[i] = 1.0
				}
			}
		}
	}
}

// Renderer is the deterministic CPU Reference Oracle implementing gpu.Renderer,
// gpu.ReadbackRenderer, gpu.OffscreenTargetExporter, and gpu.ExportPassReader.
type Renderer struct {
	width, height  int
	scale          float32
	lastScale      float32
	lastClearColor [4]float32
	hasRendered    bool
	partialDirty   bool

	buf, customBack []byte
	depthBuf        []float32
	mainTarget      renderTarget
	targets         []renderTarget
	layerStack      []int32
	roiTargets      []int32
	exportRTs       map[uint16]*renderTarget
	activeDirtyBuf  []geom.RectF
	dirtyPxRects    []image.Rectangle
	blurTmp         []float32
	blurKernel      []float32
	compiler        gpu.RDGCompiler
	fallbackPlan    gpu.RDGPlan
}

var (
	_ gpu.Renderer                = (*Renderer)(nil)
	_ gpu.ReadbackRenderer        = (*Renderer)(nil)
	_ gpu.OffscreenTargetExporter = (*Renderer)(nil)
	_ gpu.ExportPassReader        = (*Renderer)(nil)
)

// NewRenderer creates an offscreen CPU Reference Oracle sized to width x height physical pixels.
func NewRenderer(width, height int, scale float32) *Renderer {
	r := &Renderer{exportRTs: make(map[uint16]*renderTarget, 4)}
	_ = r.Resize(width, height, scale)
	return r
}

// Caps returns the software Reference Oracle's capabilities.
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend: gpu.BackendSoftware, UnifiedMemory: true,
		BackdropBlur: true, ExternalTexture: true, ExternalYCbCr: true,
		SubtreeExport: true, CustomShaders: true, SupportsComputeROIBlur: true,
		MaxMemorylessDepth: gpu.DefaultMaxMemorylessDepth, IMRScratchBudgetBytes: gpu.DefaultIMRScratchBudgetBytes,
		MaxTextureSize: 8192, MaxInFlight: 1,
	}
}

// Resize resizes the internal RGBA8 framebuffer and float32 depth buffer when dimensions change.
func (r *Renderer) Resize(width, height int, scale float32) error {
	width, height = max(width, 0), max(height, 0)
	if scale <= 0 {
		scale = 1
	}
	scaleChanged := scale != r.scale
	r.scale = scale
	if width == r.width && height == r.height && !scaleChanged {
		return nil
	}
	r.width, r.height, r.hasRendered = width, height, false
	pixLen, depLen := width*height*4, width*height
	if pixLen == 0 {
		r.buf, r.depthBuf, r.mainTarget = nil, nil, renderTarget{}
		return nil
	}
	r.buf = growBytes(r.buf, pixLen)
	clear(r.buf)
	if cap(r.depthBuf) >= depLen {
		r.depthBuf = r.depthBuf[:depLen]
	} else {
		r.depthBuf = make([]float32, depLen)
	}
	r.mainTarget = renderTarget{
		buf: r.buf, depth: r.depthBuf, width: width, height: height, stride: width * 4,
		roi: geom.RectF{W: float64(width) / float64(scale), H: float64(height) / float64(scale)}, active: true,
	}
	return nil
}

// BufferAge reports 0 before first render or after resize, and 1 once rendered.
func (r *Renderer) BufferAge() uint32 {
	if r.hasRendered {
		return 1
	}
	return 0
}

// ResetSession implements gpu.SessionResetter for live-host reload transitions.
func (r *Renderer) ResetSession() {
	if r == nil {
		return
	}
	r.hasRendered = false
	clear(r.exportRTs)
}

// Present completes the frame (no-op for offscreen Reference Oracle).
func (r *Renderer) Present() error { return nil }

// SetResidency releases transient scratch allocations under hidden or low-memory pressure.
func (r *Renderer) SetResidency(tier gpu.ResidencyTier) {
	if tier == gpu.ResidencyHidden || tier == gpu.ResidencyLowMemory {
		r.blurTmp, r.blurKernel, r.customBack, r.targets, r.activeDirtyBuf, r.dirtyPxRects = nil, nil, nil, nil, nil, nil
	}
}

// Destroy releases all internal framebuffers and export targets.
func (r *Renderer) Destroy() {
	r.buf, r.depthBuf, r.mainTarget, r.layerStack, r.roiTargets = nil, nil, renderTarget{}, nil, nil
	clear(r.exportRTs)
	r.SetResidency(gpu.ResidencyLowMemory)
	r.width, r.height, r.hasRendered = 0, 0, false
}

// Pixels returns a direct view of the internal canonical premultiplied RGBA8 framebuffer.
func (r *Renderer) Pixels() []byte { return r.buf }

// Readback copies the canonical premultiplied RGBA8 framebuffer into dst.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	return copyTargetReadback(&r.mainTarget, dst)
}

// ExportOffscreenTexture exposes the rendered main target as a SoftwareBuffer ExternalTextureDesc.
func (r *Renderer) ExportOffscreenTexture() (gpu.ExternalTextureDesc, bool) {
	return exportTargetDesc(&r.mainTarget)
}

// ExportPassTexture exposes a persistent exported RDGPassExport target by exportID.
func (r *Renderer) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if r == nil || exportID == 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	return exportTargetDesc(r.exportRTs[exportID])
}

// ReadbackExportPass copies a persistent exported RDGPassExport target into dst as premultiplied RGBA8.
func (r *Renderer) ReadbackExportPass(exportID uint16, dst []byte) (stride, width, height int, ok bool) {
	if r == nil || exportID == 0 {
		return 0, 0, 0, false
	}
	return copyTargetReadback(r.exportRTs[exportID], dst)
}

func copyTargetReadback(rt *renderTarget, dst []byte) (stride, width, height int, ok bool) {
	if rt == nil || !rt.active || rt.width <= 0 || rt.height <= 0 || len(rt.buf) < rt.stride*rt.height {
		return 0, 0, 0, false
	}
	need := rt.stride * rt.height
	if len(dst) < need {
		return rt.stride, rt.width, rt.height, false
	}
	copy(dst[:need], rt.buf[:need])
	return rt.stride, rt.width, rt.height, true
}

func exportTargetDesc(rt *renderTarget) (gpu.ExternalTextureDesc, bool) {
	if rt == nil || !rt.active || rt.width <= 0 || rt.height <= 0 || len(rt.buf) < rt.stride*rt.height {
		return gpu.ExternalTextureDesc{}, false
	}
	return gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: rt.width, Height: rt.height,
		Format: gpu.TexFormatRGBA8Premul, Premultiplied: true, BackendHint: gpu.BackendSoftware,
		CPUPixels: rt.buf, CPUStride: rt.stride,
	}, true
}

func (r *Renderer) buildActiveDirty(sc *scene.GPUScene, scale float32, clearCol [4]float32) bool {
	r.activeDirtyBuf = r.activeDirtyBuf[:0]
	r.dirtyPxRects = r.dirtyPxRects[:0]
	if !r.hasRendered || sc == nil || sc.FullPoolDirty || len(sc.DirtyRects) == 0 || scale != r.lastScale || clearCol != r.lastClearColor {
		return false
	}
	r.activeDirtyBuf = append(r.activeDirtyBuf[:0], sc.DirtyRects...)
	vpW, vpH := float64(r.width)/float64(scale), float64(r.height)/float64(scale)
	for i := range sc.LayerOps {
		op := sc.LayerOps[i]
		if op.Kind == scene.LayerOpExport && !op.ExportOnly {
			r.activeDirtyBuf = r.activeDirtyBuf[:0]
			return false
		}
		pad := float64(op.EffectPad)
		if op.BlurRadius > 0 {
			pad = max(pad, math.Ceil(float64(op.BlurRadius)*3))
		}
		x0, y0 := max(op.Bounds.X-pad, 0), max(op.Bounds.Y-pad, 0)
		x1, y1 := min(op.Bounds.X+op.Bounds.W+pad, vpW), min(op.Bounds.Y+op.Bounds.H+pad, vpH)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		b := geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		for j := range r.activeDirtyBuf {
			dr := &r.activeDirtyBuf[j]
			if dr.X < b.X+b.W && dr.X+dr.W > b.X && dr.Y < b.Y+b.H && dr.Y+dr.H > b.Y {
				ux0, uy0 := min(dr.X, b.X), min(dr.Y, b.Y)
				ux1, uy1 := max(dr.X+dr.W, b.X+b.W), max(dr.Y+dr.H, b.Y+b.H)
				*dr = geom.RectF{X: ux0, Y: uy0, W: ux1 - ux0, H: uy1 - uy0}
			}
		}
	}
	for _, dr := range r.activeDirtyBuf {
		px0 := max(int(math.Floor(dr.X*float64(scale))), 0)
		py0 := max(int(math.Floor(dr.Y*float64(scale))), 0)
		px1 := min(int(math.Ceil((dr.X+dr.W)*float64(scale))), r.width)
		py1 := min(int(math.Ceil((dr.Y+dr.H)*float64(scale))), r.height)
		if px1 > px0 && py1 > py0 {
			r.dirtyPxRects = append(r.dirtyPxRects, image.Rect(px0, py0, px1, py1))
		}
	}
	// Iteratively merge any overlapping pixel rects so partial-dirty passes never double-blend.
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(r.dirtyPxRects); i++ {
			for j := i + 1; j < len(r.dirtyPxRects); {
				if r.dirtyPxRects[i].Overlaps(r.dirtyPxRects[j]) {
					r.dirtyPxRects[i] = r.dirtyPxRects[i].Union(r.dirtyPxRects[j])
					last := len(r.dirtyPxRects) - 1
					r.dirtyPxRects[j] = r.dirtyPxRects[last]
					r.dirtyPxRects = r.dirtyPxRects[:last]
					merged = true
				} else {
					j++
				}
			}
		}
	}
	var areaPx int64
	for _, rc := range r.dirtyPxRects {
		areaPx += int64(rc.Dx()) * int64(rc.Dy())
	}
	if len(r.dirtyPxRects) == 0 || float64(areaPx) >= float64(r.width)*float64(r.height)*0.55 {
		r.activeDirtyBuf = r.activeDirtyBuf[:0]
		r.dirtyPxRects = r.dirtyPxRects[:0]
		return false
	}
	return true
}

func (r *Renderer) intersectsDirty(tgt *renderTarget, bounds image.Rectangle) bool {
	if bounds.Empty() {
		return false
	}
	if !r.partialDirty || tgt != &r.mainTarget {
		return true
	}
	for _, dr := range r.dirtyPxRects {
		if bounds.Overlaps(dr) {
			return true
		}
	}
	return false
}

func (r *Renderer) forEachClippedRect(tgt *renderTarget, bounds image.Rectangle, fn func(sub image.Rectangle)) {
	if bounds.Empty() {
		return
	}
	if !r.partialDirty || tgt != &r.mainTarget {
		fn(bounds)
		return
	}
	for _, dr := range r.dirtyPxRects {
		if sub := bounds.Intersect(dr); !sub.Empty() {
			fn(sub)
		}
	}
}

// Render executes sc according to plan (compiling an RDGPlan automatically if plan is nil).
func (r *Renderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	var stats gpu.FrameStats
	if r.width <= 0 || r.height <= 0 {
		return stats, gpu.ErrFrameSkipped
	}
	t0 := time.Now()
	scale := r.scale
	if sc != nil && sc.Scale > 0 {
		scale = sc.Scale
	}
	if scale <= 0 {
		scale = 1
	}
	r.mainTarget = renderTarget{
		buf: r.buf, depth: r.depthBuf, width: r.width, height: r.height, stride: r.width * 4,
		roi: geom.RectF{W: float64(r.width) / float64(scale), H: float64(r.height) / float64(scale)}, active: true,
	}
	var clearCol [4]float32
	if sc != nil {
		clearCol = sc.ClearColor
	}
	r.partialDirty = r.buildActiveDirty(sc, scale, clearCol)
	if r.partialDirty {
		r.mainTarget.clearRects(clearCol, true, r.dirtyPxRects)
	} else {
		r.mainTarget.clear(clearCol, true)
	}
	if sc == nil {
		r.hasRendered, r.lastScale, r.lastClearColor = true, scale, clearCol
		r.partialDirty = false
		stats.FullDamage, stats.DamageRects = true, 1
		stats.EncodeNS = time.Since(t0).Nanoseconds()
		return stats, nil
	}
	if plan == nil {
		r.compiler.Compile(sc, r.Caps(), scene.CullCPU, r.mainTarget.roi, &r.fallbackPlan)
		plan = &r.fallbackPlan
	}
	r.executePlan(sc, plan, res, scale, &stats)
	r.hasRendered, r.lastScale, r.lastClearColor = true, scale, clearCol
	if r.partialDirty {
		stats.FullDamage, stats.DamageRects = false, uint32(len(r.dirtyPxRects))
	} else {
		stats.FullDamage, stats.DamageRects = true, 1
	}
	r.partialDirty = false
	stats.EncodeNS = time.Since(t0).Nanoseconds()
	return stats, nil
}

func resolveROIPixelOrigin(roi geom.RectF, scale float32) (int, int) {
	return int(math.Floor(roi.X * float64(scale))), int(math.Floor(roi.Y * float64(scale)))
}
