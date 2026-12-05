package host

import (
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
)

type OverlayMode uint8

const (
	OverlayHidden OverlayMode = iota
	OverlayBuilding
	OverlaySynced
	OverlayError
)

const (
	syncedDisplayTTL = 1200 * time.Millisecond
	diffDisplayTTL   = 900 * time.Millisecond
)

// Overlay builds isolated GPU FramePlans for Process A's live-reload pill,
// error card, and cross-reload diff highlights, composited via gpu.OverlayRenderer.
type Overlay struct {
	mu       sync.Mutex
	nowFn    func() time.Time
	mode     OverlayMode
	title    string
	detail   string
	started  time.Time
	buildDur time.Duration

	diffEnabled bool
	diffRects   []image.Rectangle
	diffStarted time.Time

	textPool          *text.AtlasPool
	textSys           *text.System
	prevOverlayRectPx image.Rectangle
	lastMode          OverlayMode
	lastActive        bool
}

// NewOverlay initializes an isolated text pool and overlay state builder.
func NewOverlay(nowFn func() time.Time) *Overlay {
	if nowFn == nil {
		nowFn = time.Now
	}
	pool := text.NewAtlasPool(text.AtlasPoolOptions{
		MaxMaskPages: 1,
		MaxPageSize:  512,
	})
	sys := text.NewWithPool(pool)
	return &Overlay{
		nowFn:    nowFn,
		textPool: pool,
		textSys:  sys,
	}
}

// Close releases the overlay text layout engine.
func (o *Overlay) Close() {
	o.mu.Lock()
	sys := o.textSys
	o.textSys = nil
	o.mu.Unlock()
	if sys != nil {
		sys.CloseEngine()
	}
}

func (o *Overlay) SetHidden() {
	o.mu.Lock()
	o.mode = OverlayHidden
	o.title = ""
	o.detail = ""
	o.mu.Unlock()
}

func (o *Overlay) SetBuilding(reason string) {
	o.mu.Lock()
	if o.mode != OverlayBuilding || o.detail != reason {
		if o.mode != OverlayBuilding {
			o.started = o.nowFn()
		}
		o.mode = OverlayBuilding
		o.title = "Rebuilding"
		o.detail = strings.TrimSpace(reason)
	}
	o.mu.Unlock()
}

func (o *Overlay) SetSynced(dur time.Duration) {
	o.mu.Lock()
	o.mode = OverlaySynced
	o.title = "Reloaded"
	o.detail = ""
	o.buildDur = dur
	o.started = o.nowFn()
	o.mu.Unlock()
}

func (o *Overlay) SetError(title, details string) {
	o.mu.Lock()
	o.mode = OverlayError
	if title == "" {
		title = "Compile Error"
	}
	o.title = title
	o.detail = strings.TrimSpace(details)
	o.started = o.nowFn()
	o.mu.Unlock()
}

func (o *Overlay) Mode() OverlayMode {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.mode
}

// SetDiffEnabled toggles cross-reload changed-area highlight boxes.
func (o *Overlay) SetDiffEnabled(enabled bool) {
	o.mu.Lock()
	o.diffEnabled = enabled
	if !enabled {
		o.diffRects = nil
	}
	o.mu.Unlock()
}

// DiffEnabled reports whether cross-reload changed-area highlighting is active.
func (o *Overlay) DiffEnabled() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.diffEnabled
}

// SetDiffRects replaces the fading reload-diff boxes with rects in viewport DIPs.
func (o *Overlay) SetDiffRects(rects []image.Rectangle) {
	o.mu.Lock()
	if o.diffEnabled && len(rects) > 0 {
		o.diffRects = append(o.diffRects[:0], rects...)
		o.diffStarted = o.nowFn()
	} else {
		o.diffRects = nil
	}
	o.mu.Unlock()
}

// IsActive reports whether any overlay pill, error card, or diff flash needs compositing.
func (o *Overlay) IsActive(now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.mode != OverlayHidden {
		return true
	}
	return o.diffEnabled && len(o.diffRects) > 0 && now.Sub(o.diffStarted) < diffDisplayTTL
}

// ResetPrevRect clears cached previous overlay damage tracking (e.g., on Tier 2 window recreate).
func (o *Overlay) ResetPrevRect() {
	o.mu.Lock()
	o.prevOverlayRectPx = image.Rectangle{}
	o.lastMode = OverlayHidden
	o.lastActive = false
	o.mu.Unlock()
}

func (o *Overlay) hasPrevRect() bool {
	o.mu.Lock()
	hasPrev := !o.prevOverlayRectPx.Empty()
	o.mu.Unlock()
	return hasPrev
}

// BuildPlan builds an isolated secondary FramePlan and Resources for
// gpu.OverlayRenderer without mutating the app's FramePlan or atlas state.
// prevRectPx returns the prior overlay's pixel bounds so the caller can repair
// underlying app pixels before compositing or clearing it.
func (o *Overlay) BuildPlan(dst *scene.FramePlan, viewport image.Rectangle, scale float32, now time.Time) (res gpu.Resources, prevRectPx image.Rectangle, active bool, animateMore bool) {
	if scale <= 0 {
		scale = 1
	}
	if viewport.Empty() {
		viewport = image.Rect(0, 0, 960, 640)
	}

	o.mu.Lock()
	mode := o.mode
	title := o.title
	detail := o.detail
	started := o.started
	buildDur := o.buildDur
	prevRectPx = o.prevOverlayRectPx

	if mode == OverlaySynced && now.Sub(started) >= syncedDisplayTTL {
		o.mode = OverlayHidden
		mode = OverlayHidden
	}
	diffActive := false
	var diffRects []image.Rectangle
	var diffElapsed time.Duration
	if o.diffEnabled && len(o.diffRects) > 0 {
		diffElapsed = now.Sub(o.diffStarted)
		if diffElapsed < diffDisplayTTL {
			diffActive = true
			diffRects = append(diffRects, o.diffRects...)
		} else {
			o.diffRects = nil
		}
	}
	active = mode != OverlayHidden || diffActive
	o.lastMode = mode
	o.lastActive = active
	if !active {
		o.prevOverlayRectPx = image.Rectangle{}
		o.mu.Unlock()
		return gpu.Resources{}, prevRectPx, false, false
	}
	o.mu.Unlock()

	if dst == nil {
		return gpu.Resources{}, prevRectPx, false, false
	}

	vpW := float32(viewport.Dx()) / scale
	vpH := float32(viewport.Dy()) / scale

	resetOverlayPlan(dst, viewport, scale, vpW, vpH)

	var rectPrims []scene.Primitive
	var glyphPrims []scene.Primitive
	var overlayBoundsDIP image.Rectangle

	if diffActive {
		rem := float32(1) - float32(max(diffElapsed, 0))/float32(diffDisplayTTL)
		if rem < 0 {
			rem = 0
		}
		diffAlpha := rem * rem
		var diffBounds image.Rectangle
		rectPrims, diffBounds = appendDiffRectPrimitives(dst, rectPrims, 0, diffRects, diffAlpha)
		overlayBoundsDIP = unionNonEmpty(overlayBoundsDIP, diffBounds)
		animateMore = true
	}

	switch mode {
	case OverlayBuilding:
		elapsed := max(now.Sub(started), 0)
		pillRects, pillGlyphs, pillBounds := o.buildPillOverlay(dst, 0, vpW, vpH, scale, elapsed, title, detail, false, 1)
		rectPrims = append(rectPrims, pillRects...)
		glyphPrims = append(glyphPrims, pillGlyphs...)
		overlayBoundsDIP = unionNonEmpty(overlayBoundsDIP, pillBounds)
		animateMore = true
	case OverlaySynced:
		elapsed := max(now.Sub(started), 0)
		prog := float32(elapsed) / float32(syncedDisplayTTL)
		alpha := float32(1)
		if prog > 0.55 {
			fade := (prog - 0.55) / 0.45
			alpha = 1 - fade*fade
		}
		if alpha < 0 {
			alpha = 0
		}
		if buildDur > 0 {
			detail = formatMS(buildDur)
		}
		pillRects, pillGlyphs, pillBounds := o.buildPillOverlay(dst, 0, vpW, vpH, scale, elapsed, title, detail, true, alpha)
		rectPrims = append(rectPrims, pillRects...)
		glyphPrims = append(glyphPrims, pillGlyphs...)
		overlayBoundsDIP = unionNonEmpty(overlayBoundsDIP, pillBounds)
		if elapsed < syncedDisplayTTL {
			animateMore = true
		}
	case OverlayError:
		errRects, errGlyphs, errBounds := o.buildErrorOverlay(dst, 0, vpW, vpH, scale, title, detail)
		rectPrims = append(rectPrims, errRects...)
		glyphPrims = append(glyphPrims, errGlyphs...)
		overlayBoundsDIP = unionNonEmpty(overlayBoundsDIP, errBounds)
	}

	dipBox := geom.RectF{
		X: float64(overlayBoundsDIP.Min.X),
		Y: float64(overlayBoundsDIP.Min.Y),
		W: float64(overlayBoundsDIP.Dx()),
		H: float64(overlayBoundsDIP.Dy()),
	}
	if len(rectPrims) > 0 {
		start := uint32(len(dst.Primitives))
		dst.Primitives = append(dst.Primitives, rectPrims...)
		dst.Batches = append(dst.Batches, scene.DrawBatch{
			Range:  scene.SlabRange{Start: start, Count: uint32(len(rectPrims))},
			Shader: scene.ShaderSDF,
		})
		dst.BatchBounds = append(dst.BatchBounds, dipBox)
	}
	if len(glyphPrims) > 0 {
		start := uint32(len(dst.Primitives))
		dst.Primitives = append(dst.Primitives, glyphPrims...)
		dst.Batches = append(dst.Batches, scene.DrawBatch{
			Range:     scene.SlabRange{Start: start, Count: uint32(len(glyphPrims))},
			AtlasPage: 0,
			AtlasKind: scene.AtlasMask,
			Shader:    scene.ShaderGlyphMask,
		})
		dst.BatchBounds = append(dst.BatchBounds, dipBox)
	}

	nPrims := uint32(len(dst.Primitives))
	if nPrims > 0 {
		dst.SlabDirty = append(dst.SlabDirty[:0], scene.SlabRange{Start: 0, Count: nPrims})
		dst.SlabReallocated = true
	}
	if len(dst.Params) > 1 {
		dst.ParamDirty = append(dst.ParamDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dst.Params))})
	}
	dst.Stats.LivePrimitives = int(nPrims)
	dst.Stats.DirtyPrimitives = int(nPrims)
	dst.Stats.BatchCount = len(dst.Batches)

	curRectPx := image.Rect(
		int(math.Floor(float64(overlayBoundsDIP.Min.X)*float64(scale))),
		int(math.Floor(float64(overlayBoundsDIP.Min.Y)*float64(scale))),
		int(math.Ceil(float64(overlayBoundsDIP.Max.X)*float64(scale))),
		int(math.Ceil(float64(overlayBoundsDIP.Max.Y)*float64(scale))),
	).Intersect(viewport)

	o.mu.Lock()
	o.prevOverlayRectPx = curRectPx
	o.mu.Unlock()

	if !curRectPx.Empty() {
		dst.FullDamage = false
		dst.DamageRects = append(dst.DamageRects[:0], curRectPx)
		dst.DamageUnion = curRectPx
	} else {
		dst.FullDamage = true
		dst.DamageRects = append(dst.DamageRects[:0], viewport)
		dst.DamageUnion = viewport
	}

	if o.textPool != nil {
		res.MaskAtlas = o.textPool.Mask
	}
	return res, prevRectPx, true, animateMore
}

func resetOverlayPlan(dst *scene.FramePlan, viewport image.Rectangle, scale, vpW, vpH float32) {
	dst.Viewport = viewport
	dst.Scale = scale
	dst.BufferAge = 1
	dst.Flags = 0
	dst.Primitives = dst.Primitives[:0]
	dst.Layers = append(dst.Layers[:0], scene.LayerGPU{
		Transform:  scene.IdentityTransform(),
		ClipBounds: [4]float32{0, 0, vpW, vpH},
		Opacity:    1,
		Flags:      scene.LayerGPUFlagVisible,
	})
	dst.LayerPaintRank = append(dst.LayerPaintRank[:0], 0)
	dst.Clips = dst.Clips[:0]
	dst.Params = append(dst.Params[:0], scene.ParamEntry{})
	dst.Brushes = dst.Brushes[:0]
	dst.GradientStops = dst.GradientStops[:0]
	dst.CurveShapes = dst.CurveShapes[:0]
	dst.CurveSegs = dst.CurveSegs[:0]
	dst.CurveBands = dst.CurveBands[:0]
	dst.CurveIndices = dst.CurveIndices[:0]
	dst.Transforms3D = dst.Transforms3D[:0]
	dst.Batches = dst.Batches[:0]
	dst.BatchBounds = dst.BatchBounds[:0]
	dst.EarlyZBatches = dst.EarlyZBatches[:0]
	dst.EarlyZBatchBounds = dst.EarlyZBatchBounds[:0]
	dst.EarlyZOrders = dst.EarlyZOrders[:0]
	dst.EarlyZTotalPrims = 0
	dst.IndirectGroups = dst.IndirectGroups[:0]
	dst.IndirectDirty = false
	dst.PrimIndices = dst.PrimIndices[:0]
	dst.PrimDepths = dst.PrimDepths[:0]
	dst.Passes = dst.Passes[:0]
	dst.PassOps = dst.PassOps[:0]
	dst.CachedLayers = dst.CachedLayers[:0]
	dst.CompositorLayers = dst.CompositorLayers[:0]
	dst.SlabDirty = dst.SlabDirty[:0]
	dst.ParamDirty = dst.ParamDirty[:0]
	dst.BrushDirty = dst.BrushDirty[:0]
	dst.LayerDirty = append(dst.LayerDirty[:0], scene.ParamRange{Start: 0, Count: 1})
	dst.LayersDirty = true
	dst.ClipsDirty = false
	dst.StopsDirty = false
	dst.CurvesDirty = false
	dst.Transforms3DDirty = false
	dst.SlabReallocated = false
	dst.LayersVersion++
	dst.LayersResolveSeq++
	dst.LayerOrderSeq++
}

func buildStandbyBackdropPlan(dst *scene.FramePlan, viewport image.Rectangle, scale float32) {
	if scale <= 0 {
		scale = 1
	}
	if viewport.Empty() {
		viewport = image.Rect(0, 0, defaultWidth, defaultHeight)
	}
	vpW := float32(viewport.Dx()) / scale
	vpH := float32(viewport.Dy()) / scale
	resetOverlayPlan(dst, viewport, scale, vpW, vpH)
	dst.BufferAge = 0
	dst.Primitives = append(dst.Primitives[:0],
		scene.InlineRectPrimitive(0, 0, 0, vpW, vpH, [4]float32{}, 0, premulRGBA(15, 18, 26, 255)),
	)
	dst.Batches = append(dst.Batches[:0], scene.DrawBatch{
		Range:  scene.SlabRange{Start: 0, Count: 1},
		Shader: scene.ShaderSDF,
	})
	dst.BatchBounds = append(dst.BatchBounds[:0], geom.RectF{X: 0, Y: 0, W: float64(vpW), H: float64(vpH)})
	dst.SlabDirty = append(dst.SlabDirty[:0], scene.SlabRange{Start: 0, Count: 1})
	dst.SlabReallocated = true
	dst.FullDamage = true
	dst.DamageRects = append(dst.DamageRects[:0], viewport)
	dst.DamageUnion = viewport
}

func unionNonEmpty(a, b image.Rectangle) image.Rectangle {
	if a.Empty() {
		return b
	}
	if b.Empty() {
		return a
	}
	return a.Union(b)
}

func allocOverlayParam(dst *scene.FramePlan, r, g, b, a uint8) scene.ParamID {
	id := scene.ParamID(len(dst.Params))
	af := float32(a) / 255.0
	dst.Params = append(dst.Params, scene.ParamEntry{
		Color: [4]float32{
			(float32(r) / 255.0) * af,
			(float32(g) / 255.0) * af,
			(float32(b) / 255.0) * af,
			af,
		},
	})
	return id
}

func (o *Overlay) buildPillOverlay(dst *scene.FramePlan, layer scene.LayerID, vpW, vpH, scale float32, elapsed time.Duration, title, detail string, synced bool, alpha float32) (rects, glyphs []scene.Primitive, bounds image.Rectangle) {
	label := title
	if detail != "" {
		label += " · " + detail
	} else if !synced {
		label += "…"
	}
	if !synced && elapsed >= 150*time.Millisecond {
		label += fmt.Sprintf("  %.1fs", elapsed.Seconds())
	}

	maxTextW := max(vpW-76, 60)
	lay := o.layoutText(label, maxTextW, 12, 500, "system-ui", 1)
	var textW, textH float32
	if lay != nil {
		textW = lay.Width
		textH = lay.Height
	} else {
		textW = float32(len(label)) * 6.8
		textH = 15
	}

	const (
		padLeft    float32 = 34
		padRight   float32 = 16
		pillH      float32 = 34
		rad        float32 = pillH * 0.5
		shadowBlur float32 = 14
		shadowOffY float32 = 4
	)
	pillW := min(max(textW+padLeft+padRight, 112), max(vpW-16, 112))
	bottomMargin := float32(18)
	if vpH < 80 {
		bottomMargin = 4
	}
	pillX := max((vpW-pillW)*0.5, 8)
	pillY := max(vpH-pillH-bottomMargin, 4)

	// Minimalist monochrome pill with real analytic Gaussian shadows and a 1px SDF hairline border.
	radii := [4]float32{rad, rad, rad, rad}
	keyShadow := scene.ShadowPrimitive(layer, pillX, pillY+shadowOffY, pillW, pillH, radii, shadowBlur, 0, 0).
		WithInlineColor(premulRGBA(0, 0, 0, uint8(float32(64)*alpha)))
	contactShadow := scene.ShadowPrimitive(layer, pillX, pillY+1.5, pillW, pillH, radii, 4, 0, 0).
		WithInlineColor(premulRGBA(0, 0, 0, uint8(float32(42)*alpha)))
	borderParam := allocOverlayParam(dst, 255, 255, 255, uint8(float32(38)*alpha))
	bgCol := premulRGBA(22, 22, 26, uint8(float32(242)*alpha))

	rects = append(rects,
		keyShadow,
		contactShadow,
		scene.InlineRectPrimitiveBorder(layer, pillX, pillY, pillW, pillH, radii, 1, bgCol, borderParam),
	)

	// Minimalist monochrome status indicator at left inside the pill.
	cx := pillX + 18
	cy := pillY + pillH*0.5
	if synced {
		rects = append(rects,
			scene.InlineRectPrimitive(layer, cx-5, cy-5, 10, 10, [4]float32{5, 5, 5, 5}, 0, premulRGBA(244, 244, 245, uint8(float32(46)*alpha))),
			scene.InlineRectPrimitive(layer, cx-2.4, cy-2.4, 4.8, 4.8, [4]float32{2.4, 2.4, 2.4, 2.4}, 0, premulRGBA(244, 244, 245, uint8(float32(245)*alpha))),
		)
	} else {
		phase := elapsed.Seconds() * 2.1 * 2 * math.Pi
		const dots = 6
		const orbitR = 4.6
		for i := range dots {
			ang := phase + float64(i)*(2*math.Pi/dots)
			dx := float32(math.Cos(ang)) * orbitR
			dy := float32(math.Sin(ang)) * orbitR
			w := float32(i+1) / dots
			dotA := uint8(float64(0.18+0.77*w) * 255 * float64(alpha))
			r := float32(1.15 + 0.30*w)
			rects = append(rects, scene.InlineRectPrimitive(
				layer, cx+dx-r, cy+dy-r, r*2, r*2, [4]float32{r, r, r, r}, 0, premulRGBA(244, 244, 245, dotA),
			))
		}
	}

	textColor := premulRGBA(244, 244, 245, uint8(float32(252)*alpha))
	textY := pillY + max((pillH-textH)*0.5, 4)
	glyphs = o.appendLayoutPrimitives(layer, lay, pillX+padLeft, textY, textColor, scale)

	// Cover full 3*sigma Gaussian blur tail + offset so fade-out restores cleanly without haloing.
	shadowPad := float32(math.Ceil(float64(shadowBlur)*3)) + 2
	bounds = image.Rect(
		int(math.Floor(float64(pillX-shadowPad))),
		int(math.Floor(float64(pillY+shadowOffY-shadowPad))),
		int(math.Ceil(float64(pillX+pillW+shadowPad))),
		int(math.Ceil(float64(pillY+pillH+shadowOffY+shadowPad))),
	)
	return rects, glyphs, bounds
}

func (o *Overlay) buildErrorOverlay(dst *scene.FramePlan, layer scene.LayerID, vpW, vpH, scale float32, title, detail string) (rects, glyphs []scene.Primitive, bounds image.Rectangle) {
	rects = append(rects, scene.InlineRectPrimitive(layer, 0, 0, vpW, vpH, [4]float32{}, 0, premulRGBA(10, 12, 18, 196)))

	cardW := min(vpW-48, float32(680))
	if cardW < 240 {
		cardW = max(vpW-16, 160)
	}
	cardH := min(vpH-48, float32(360))
	if cardH < 140 {
		cardH = max(vpH-16, 100)
	}
	cardX := (vpW - cardW) * 0.5
	cardY := (vpH - cardH) * 0.5

	cardRadii := [4]float32{12, 12, 12, 12}
	wellRadii := [4]float32{8, 8, 8, 8}
	cardBorder := allocOverlayParam(dst, 239, 68, 68, 175)
	wellBorder := allocOverlayParam(dst, 255, 255, 255, 24)

	rects = append(rects,
		scene.ShadowPrimitive(layer, cardX, cardY+10, cardW, cardH, cardRadii, 28, 0, 0).
			WithInlineColor(premulRGBA(0, 0, 0, 128)),
		scene.ShadowPrimitive(layer, cardX, cardY+2, cardW, cardH, cardRadii, 6, 0, 0).
			WithInlineColor(premulRGBA(0, 0, 0, 72)),
		scene.InlineRectPrimitiveBorder(layer, cardX, cardY, cardW, cardH, cardRadii, 1.25, premulRGBA(20, 22, 30, 248), cardBorder),
		scene.InlineRectPrimitiveBorder(layer, cardX+18, cardY+70, cardW-36, cardH-110, wellRadii, 1, premulRGBA(12, 14, 20, 240), wellBorder),
	)

	headText := "Etch  ·  " + title
	subText := "Window stayed live — fix and save a file to reload automatically"
	footText := "Ctrl+C or press [r] in terminal to retry"

	glyphs = append(glyphs, o.appendTextPrimitives(layer, headText, cardX+20, cardY+18, cardW-40, 15, 700, "system-ui", premulRGBA(252, 165, 165, 255), scale, 1)...)
	glyphs = append(glyphs, o.appendTextPrimitives(layer, subText, cardX+20, cardY+42, cardW-40, 12, 400, "system-ui", premulRGBA(168, 178, 200, 240), scale, 1)...)
	if detail != "" {
		glyphs = append(glyphs, o.appendTextPrimitives(layer, detail, cardX+28, cardY+82, cardW-56, 12, 400, "monospace", premulRGBA(241, 245, 249, 250), scale, 12)...)
	}
	glyphs = append(glyphs, o.appendTextPrimitives(layer, footText, cardX+20, cardY+cardH-28, cardW-40, 11.5, 500, "system-ui", premulRGBA(148, 163, 184, 220), scale, 1)...)

	bounds = image.Rect(0, 0, int(math.Ceil(float64(vpW))), int(math.Ceil(float64(vpH))))
	return rects, glyphs, bounds
}

func (o *Overlay) layoutText(body string, width, size float32, weight int, family string, maxLines int) *text.Layout {
	if o.textSys == nil || body == "" || width <= 8 {
		return nil
	}
	return o.textSys.Layout(text.Params{
		Text:     body,
		Width:    width,
		MaxLines: maxLines,
		Style: text.Style{
			Family: family,
			Size:   size,
			Weight: weight,
		},
	})
}

func (o *Overlay) appendLayoutPrimitives(layer scene.LayerID, l *text.Layout, x, y float32, rgba uint32, scale float32) []scene.Primitive {
	if o.textSys == nil || l == nil || len(l.Lines) == 0 {
		return nil
	}
	var out []scene.Primitive
	for li := range l.Lines {
		prevLen := len(out)
		out = o.textSys.AppendLinePrimitives(out, l, li, layer, 0, rgba, scale, 0, false)
		for i := prevLen; i < len(out); i++ {
			out[i].Bounds[0] += x
			out[i].Bounds[1] += y
		}
	}
	return out
}

func (o *Overlay) appendTextPrimitives(layer scene.LayerID, body string, x, y, width, size float32, weight int, family string, rgba uint32, scale float32, maxLines int) []scene.Primitive {
	return o.appendLayoutPrimitives(layer, o.layoutText(body, width, size, weight, family, maxLines), x, y, rgba, scale)
}

func appendDiffRectPrimitives(dstPlan *scene.FramePlan, dst []scene.Primitive, layer scene.LayerID, rects []image.Rectangle, alpha float32) ([]scene.Primitive, image.Rectangle) {
	fillCol := premulRGBA(24, 24, 27, uint8(float32(20)*alpha))
	haloParam := allocOverlayParam(dstPlan, 255, 255, 255, uint8(float32(150)*alpha))
	lineParam := allocOverlayParam(dstPlan, 24, 24, 27, uint8(float32(190)*alpha))

	var bounds image.Rectangle
	for _, r := range rects {
		if r.Empty() {
			continue
		}
		x := float32(r.Min.X)
		y := float32(r.Min.Y)
		w := float32(r.Dx())
		h := float32(r.Dy())

		dst = append(dst,
			scene.InlineRectPrimitiveBorder(layer, x-1, y-1, w+2, h+2, [4]float32{6, 6, 6, 6}, 1, 0, haloParam),
			scene.InlineRectPrimitiveBorder(layer, x, y, w, h, [4]float32{5, 5, 5, 5}, 1.5, fillCol, lineParam),
		)

		bounds = unionNonEmpty(bounds, image.Rect(r.Min.X-3, r.Min.Y-3, r.Max.X+3, r.Max.Y+3))
	}
	return dst, bounds
}

func premulRGBA(r, g, b, a uint8) uint32 {
	if a == 255 {
		return scene.PackRGBA8(r, g, b, 255)
	}
	if a == 0 {
		return 0
	}
	pr := uint8((uint16(r)*uint16(a) + 127) / 255)
	pg := uint8((uint16(g)*uint16(a) + 127) / 255)
	pb := uint8((uint16(b)*uint16(a) + 127) / 255)
	return scene.PackRGBA8(pr, pg, pb, a)
}

func formatMS(d time.Duration) string {
	if d < time.Millisecond {
		return fmt.Sprintf("%dµs", d.Microseconds())
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}
