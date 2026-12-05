package host

import (
	"fmt"
	"image"
	"math"
	"slices"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	kitoverlay "github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type overlayRenderSnap struct {
	mode           OverlayMode
	alwaysShowPill bool
	title          string
	detail         string
	elapsed        time.Duration
	buildDur       time.Duration
	alpha          float32
	copied         bool
	diffActive     bool
	diffAlpha      float32
	diffRects      []image.Rectangle
	vpW, vpH       float32

	pickerActive      bool
	devToolsOpen      bool
	inWindowOpen      bool
	inWindowEdge      string
	inWindowW         int
	inWindowH         int
	hoveredNodeID     uint64
	selectedNodeID    uint64
	storeRev          uint64
	pinnedFlexRev     uint64
	pinnedFlexCount   int
	showAuditOverlay  bool
	pinnedLiveUnion   geom.RectF
	liveTargetBounds  geom.RectF
	liveTargetVisible geom.RectF
	liveTargetClip    geom.RectF
	hasLiveTargetClip bool
	overrideActive    bool
	scrubActive       bool
	warnCount         int
	jankCount         int
}

func overlaySnapEqual(a, b overlayRenderSnap) bool {
	return a.mode == b.mode &&
		a.alwaysShowPill == b.alwaysShowPill &&
		a.title == b.title &&
		a.detail == b.detail &&
		a.elapsed == b.elapsed &&
		a.buildDur == b.buildDur &&
		a.alpha == b.alpha &&
		a.copied == b.copied &&
		a.diffActive == b.diffActive &&
		a.diffAlpha == b.diffAlpha &&
		a.vpW == b.vpW &&
		a.vpH == b.vpH &&
		a.pickerActive == b.pickerActive &&
		a.devToolsOpen == b.devToolsOpen &&
		a.inWindowOpen == b.inWindowOpen &&
		a.inWindowEdge == b.inWindowEdge &&
		a.inWindowW == b.inWindowW &&
		a.inWindowH == b.inWindowH &&
		a.hoveredNodeID == b.hoveredNodeID &&
		a.selectedNodeID == b.selectedNodeID &&
		a.storeRev == b.storeRev &&
		a.pinnedFlexRev == b.pinnedFlexRev &&
		a.pinnedFlexCount == b.pinnedFlexCount &&
		a.showAuditOverlay == b.showAuditOverlay &&
		a.pinnedLiveUnion == b.pinnedLiveUnion &&
		a.liveTargetBounds == b.liveTargetBounds &&
		a.liveTargetVisible == b.liveTargetVisible &&
		a.liveTargetClip == b.liveTargetClip &&
		a.hasLiveTargetClip == b.hasLiveTargetClip &&
		a.overrideActive == b.overrideActive &&
		a.scrubActive == b.scrubActive &&
		a.warnCount == b.warnCount &&
		a.jankCount == b.jankCount &&
		slices.Equal(a.diffRects, b.diffRects)
}

func (o *Overlay) nowDur() time.Duration {
	if o.nowFn == nil {
		return 0
	}
	d := o.nowFn().Sub(o.baseTime)
	if d < 0 {
		return 0
	}
	return d
}

func (o *Overlay) ensureUI(vpW, vpH float64, scale float32) bool {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return false
	}
	if o.surf != nil && o.view != nil && o.capR != nil {
		o.mu.Unlock()
		return true
	}
	o.mu.Unlock()

	capR := &overlayCaptureRenderer{}
	rt := engine.NewRuntime(engine.RuntimeOptions{
		AtlasPool: text.AtlasPoolOptions{
			MaxMaskPages: 1,
			MaxPageSize:  512,
		},
	})
	var surf *engine.Surface
	v, err := ui.BindSurface(o.renderRoot, ui.ViewOptions{}, func(cb engine.Callbacks) (*engine.Runtime, *engine.Surface, error) {
		surf = engine.NewSurface(engine.SurfaceOptions{
			Runtime:          rt,
			Callbacks:        cb,
			Renderer:         capR,
			NoResidencyTimer: true,
			Now:              o.nowDur,
		})
		return rt, surf, nil
	})
	if err != nil || surf == nil {
		if surf != nil {
			surf.Detach()
		}
		rt.Close()
		return false
	}
	surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  vpW,
		InitialHeight: vpH,
		InitialScale:  scale,
		Post:          func(fn func()) { fn() },
	})

	errScroll := ui.NewScrollState()
	dockState := ui.NewState(kitoverlay.DockState{Edge: kitoverlay.DockBottom, Offset: 0.5})
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		v.Detach()
		surf.Detach()
		rt.Close()
		return false
	}
	if o.surf != nil && o.view != nil && o.capR != nil {
		o.mu.Unlock()
		v.Detach()
		surf.Detach()
		rt.Close()
		return true
	}
	o.rt = rt
	o.surf = surf
	o.view = v
	o.capR = capR
	o.errScroll = errScroll
	o.dockState = dockState
	o.uiW = vpW
	o.uiH = vpH
	o.uiScale = scale
	o.mu.Unlock()
	return true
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
		viewport = image.Rect(0, 0, defaultWidth, defaultHeight)
	}

	o.mu.Lock()
	mode := o.mode
	alwaysShowPill := o.alwaysShowPill
	title := o.title
	detail := o.detail
	started := o.started
	buildDur := o.buildDur
	copiedUntil := o.copiedUntil
	prevRectPx = o.prevOverlayRectPx
	forceStep := o.forceStep
	o.forceStep = false
	st := o.store
	appLayers := o.appLayers
	devToolsOpen := o.devToolsOpen
	inWindowOpen := o.inWindowOpen
	inWindowCfg := o.inWindowCfg
	overrideActive := o.overrideActive
	scrubActive := o.scrubActive
	warnCount := o.warnCount
	jankCount := o.jankCount

	var pickerActive, showAuditOverlay bool
	var hoveredNodeID, selectedNodeID, storeRev, pinnedFlexRev uint64
	var pinnedFlexCount int
	if st != nil {
		pickerActive = st.PickerActive.Peek()
		hoveredNodeID = st.HoveredNodeID.Peek()
		selectedNodeID = st.SelectedNodeID.Peek()
		storeRev = st.Rev.Peek()
		pinnedFlexCount = st.PinnedFlexCount()
		if st.PinnedFlexRev != nil {
			pinnedFlexRev = st.PinnedFlexRev.Peek()
		}
		if st.ShowAuditOverlay != nil {
			showAuditOverlay = st.ShowAuditOverlay.Peek()
		}
	}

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
	inspectorActive := pickerActive || showAuditOverlay || pinnedFlexCount > 0 || (devToolsOpen && hoveredNodeID != 0)
	active = mode != OverlayHidden || diffActive || alwaysShowPill || inWindowOpen || inspectorActive
	o.lastMode = mode
	o.lastActive = active
	if !active {
		o.prevOverlayRectPx = image.Rectangle{}
		o.hasLastSnap = false
		o.mu.Unlock()
		return gpu.Resources{}, prevRectPx, false, false
	}
	o.mu.Unlock()

	if dst == nil {
		return gpu.Resources{}, prevRectPx, false, false
	}

	vpW := float32(viewport.Dx()) / scale
	vpH := float32(viewport.Dy()) / scale

	snap := overlayRenderSnap{
		mode:             mode,
		alwaysShowPill:   alwaysShowPill,
		title:            title,
		detail:           detail,
		buildDur:         buildDur,
		diffActive:       diffActive,
		diffRects:        diffRects,
		vpW:              vpW,
		vpH:              vpH,
		pickerActive:     pickerActive,
		devToolsOpen:     devToolsOpen,
		inWindowOpen:     inWindowOpen,
		inWindowEdge:     inWindowCfg.Edge,
		inWindowW:        inWindowCfg.Width,
		inWindowH:        inWindowCfg.Height,
		hoveredNodeID:    hoveredNodeID,
		selectedNodeID:   selectedNodeID,
		storeRev:         storeRev,
		pinnedFlexRev:    pinnedFlexRev,
		pinnedFlexCount:  pinnedFlexCount,
		showAuditOverlay: showAuditOverlay,
		overrideActive:   overrideActive,
		scrubActive:      scrubActive,
		warnCount:        warnCount,
		jankCount:        jankCount,
	}
	if inspectorActive && hoveredNodeID != 0 && st != nil {
		if g, ok := resolveInspectorTargetGeometry(st, appLayers, vpW, vpH, hoveredNodeID); ok {
			snap.liveTargetBounds = g.bounds
			snap.liveTargetVisible = g.visible
			snap.liveTargetClip = g.clip
			snap.hasLiveTargetClip = g.hasClip
		}
	}
	if pinnedFlexCount > 0 && st != nil {
		snap.pinnedLiveUnion = computePinnedFlexLiveUnion(st, appLayers, vpW, vpH)
	}

	if diffActive {
		rem := float32(1) - float32(max(diffElapsed, 0))/float32(diffDisplayTTL)
		if rem < 0 {
			rem = 0
		}
		snap.diffAlpha = rem * rem
		animateMore = true
	}

	switch mode {
	case OverlayHidden:
		snap.alpha = 1
	case OverlayBuilding:
		snap.elapsed = max(now.Sub(started), 0)
		snap.alpha = 1
		animateMore = true
	case OverlaySynced:
		snap.elapsed = max(now.Sub(started), 0)
		if alwaysShowPill {
			snap.alpha = 1
		} else {
			prog := float32(snap.elapsed) / float32(syncedDisplayTTL)
			alpha := float32(1)
			if prog > 0.55 {
				fade := (prog - 0.55) / 0.45
				alpha = 1 - fade*fade
			}
			if alpha < 0 {
				alpha = 0
			}
			snap.alpha = alpha
		}
		if buildDur > 0 {
			snap.detail = formatMS(buildDur)
		}
		if snap.elapsed < syncedDisplayTTL {
			animateMore = true
		}
	case OverlayError:
		snap.alpha = 1
		if !copiedUntil.IsZero() && now.Before(copiedUntil) {
			snap.copied = true
			animateMore = true
		}
	}

	if !o.ensureUI(float64(vpW), float64(vpH), scale) {
		return gpu.Resources{}, prevRectPx, false, false
	}
	resized := o.uiW != float64(vpW) || o.uiH != float64(vpH) || o.uiScale != scale
	if resized {
		o.surf.Resize(float64(vpW), float64(vpH), scale)
		o.uiW = float64(vpW)
		o.uiH = float64(vpH)
		o.uiScale = scale
	}

	if mode == OverlayError {
		errKey := title + "\x00" + detail
		if o.lastErrKey != errKey {
			o.lastErrKey = errKey
			if o.errScroll != nil {
				o.errScroll.ScrollTo(0, 0)
			}
		}
	} else {
		o.lastErrKey = ""
	}

	snapChanged := !o.hasLastSnap || !overlaySnapEqual(o.lastSnap, snap)
	if snapChanged {
		o.snap = snap
		o.lastSnap = snap
		o.hasLastSnap = true
		o.surf.MarkScopeDirty(1)
		o.surf.MarkDirty(input.DirtyTree | input.DirtyLayout | input.DirtyPaint)
	}
	hasActiveMotion := o.surf.Motion() != nil && (o.surf.Motion().ActiveCount() > 0 || o.surf.Motion().PendingSettleCount() > 0)
	hasPendingScopes := o.surf.Bindings() != nil && o.surf.Bindings().Scopes.Count() > 0
	if o.capR.plan == nil || snapChanged || resized || hasActiveMotion || hasPendingScopes || forceStep {
		o.renderLayers = appLayers
		o.surf.StepFrame(input.SurfaceEvent{
			Kind:      input.SurfaceFrame,
			Timestamp: o.nowDur(),
			Paced:     false,
		})
	}
	if mot := o.surf.Motion(); mot != nil && (mot.ActiveCount() > 0 || mot.PendingSettleCount() > 0) {
		animateMore = true
	}
	if bnd := o.surf.Bindings(); bnd != nil && bnd.Scopes.Count() > 0 {
		animateMore = true
	}

	if o.capR == nil || o.capR.plan == nil {
		return gpu.Resources{}, prevRectPx, false, false
	}

	copyCapturedFramePlan(dst, o.capR.plan, viewport, scale)

	curRectPx := computeTightOverlayBoundsPx(dst, viewport, scale)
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

	return o.capR.res, prevRectPx, true, animateMore
}

type overlayCaptureRenderer struct {
	plan *scene.FramePlan
	res  gpu.Resources
}

var (
	_ gpu.Renderer    = (*overlayCaptureRenderer)(nil)
	_ gpu.FrameWaiter = (*overlayCaptureRenderer)(nil)
)

func (r *overlayCaptureRenderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:        gpu.BackendSoftware,
		PartialDamage:  true,
		MaxTextureSize: 4096,
		MaxInFlight:    1,
	}
}

func (r *overlayCaptureRenderer) BufferAge() int                   { return 0 }
func (r *overlayCaptureRenderer) Present() error                   { return nil }
func (r *overlayCaptureRenderer) Resize(_, _ int, _ float32) error { return nil }
func (r *overlayCaptureRenderer) SetResidency(gpu.ResidencyTier)   {}
func (r *overlayCaptureRenderer) Destroy()                         {}
func (r *overlayCaptureRenderer) Ready(func()) bool                { return true }

func (r *overlayCaptureRenderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	r.plan = plan
	r.res = res
	return gpu.FrameStats{}, nil
}

func copyCapturedFramePlan(dst, src *scene.FramePlan, viewport image.Rectangle, scale float32) {
	dst.Viewport = viewport
	dst.Scale = scale
	dst.BufferAge = 0
	dst.LayersVersion = src.LayersVersion
	dst.LayersResolveSeq = src.LayersResolveSeq
	dst.LayerOrderSeq = src.LayerOrderSeq
	dst.Flags = src.Flags

	dst.Primitives = append(dst.Primitives[:0], src.Primitives...)
	dst.Layers = append(dst.Layers[:0], src.Layers...)
	dst.LayerPaintRank = append(dst.LayerPaintRank[:0], src.LayerPaintRank...)
	dst.Clips = append(dst.Clips[:0], src.Clips...)
	dst.Params = append(dst.Params[:0], src.Params...)
	dst.Brushes = append(dst.Brushes[:0], src.Brushes...)
	dst.GradientStops = append(dst.GradientStops[:0], src.GradientStops...)
	dst.CurveShapes = append(dst.CurveShapes[:0], src.CurveShapes...)
	dst.CurveSegs = append(dst.CurveSegs[:0], src.CurveSegs...)
	dst.CurveBands = append(dst.CurveBands[:0], src.CurveBands...)
	dst.CurveIndices = append(dst.CurveIndices[:0], src.CurveIndices...)
	dst.Batches = append(dst.Batches[:0], src.Batches...)
	dst.BatchBounds = append(dst.BatchBounds[:0], src.BatchBounds...)
	dst.EarlyZBatches = dst.EarlyZBatches[:0]
	dst.EarlyZBatchBounds = dst.EarlyZBatchBounds[:0]
	dst.EarlyZOrders = dst.EarlyZOrders[:0]
	dst.EarlyZTotalPrims = 0
	dst.IndirectGroups = dst.IndirectGroups[:0]
	dst.PrimIndices = dst.PrimIndices[:0]
	dst.PrimDepths = dst.PrimDepths[:0]
	dst.Transforms3D = append(dst.Transforms3D[:0], src.Transforms3D...)
	dst.Passes = append(dst.Passes[:0], src.Passes...)
	dst.PassOps = append(dst.PassOps[:0], src.PassOps...)
	dst.CachedLayers = dst.CachedLayers[:0]
	dst.CompositorLayers = dst.CompositorLayers[:0]

	nPrims := uint32(len(dst.Primitives))
	if nPrims > 0 {
		dst.SlabDirty = append(dst.SlabDirty[:0], scene.SlabRange{Start: 0, Count: nPrims})
		dst.SlabReallocated = true
	} else {
		dst.SlabDirty = dst.SlabDirty[:0]
		dst.SlabReallocated = false
	}
	if len(dst.Layers) > 0 {
		dst.LayerDirty = append(dst.LayerDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dst.Layers))})
		dst.LayersDirty = true
	} else {
		dst.LayerDirty = dst.LayerDirty[:0]
		dst.LayersDirty = false
	}
	if len(dst.Params) > 0 {
		dst.ParamDirty = append(dst.ParamDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dst.Params))})
	} else {
		dst.ParamDirty = dst.ParamDirty[:0]
	}
	if len(dst.Brushes) > 0 {
		dst.BrushDirty = append(dst.BrushDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dst.Brushes))})
	} else {
		dst.BrushDirty = dst.BrushDirty[:0]
	}
	dst.ClipsDirty = len(dst.Clips) > 0
	dst.StopsDirty = len(dst.GradientStops) > 0
	dst.CurvesDirty = len(dst.CurveShapes) > 0
	dst.Transforms3DDirty = len(dst.Transforms3D) > 0
	dst.IndirectDirty = false
	dst.Stats = src.Stats
	dst.Stats.LivePrimitives = int(nPrims)
	dst.Stats.DirtyPrimitives = int(nPrims)
	dst.Stats.BatchCount = len(dst.Batches)
}

func computeTightOverlayBoundsPx(plan *scene.FramePlan, viewport image.Rectangle, scale float32) image.Rectangle {
	var dipBounds geom.RectF
	has := false
	for i := range plan.Primitives {
		p := &plan.Primitives[i]
		if p.Bounds[2] <= 0 || p.Bounds[3] <= 0 {
			continue
		}
		lb := p.LocalBounds()
		if lb.W <= 0 || lb.H <= 0 {
			continue
		}
		wb := lb
		if int(p.LayerID) < len(plan.Layers) {
			l := plan.Layers[p.LayerID]
			if !l.Visible() {
				continue
			}
			wb = scene.TransformRect(l.Transform, lb)
			if l.ClipTier() != scene.ClipNone {
				cr := geom.RectF{
					X: float64(l.ClipBounds[0]),
					Y: float64(l.ClipBounds[1]),
					W: float64(l.ClipBounds[2]),
					H: float64(l.ClipBounds[3]),
				}
				wb = intersectRectF(wb, cr)
				if wb.W <= 0 || wb.H <= 0 {
					continue
				}
			}
		}
		if !has {
			dipBounds = wb
			has = true
		} else {
			dipBounds = unionRectF(dipBounds, wb)
		}
	}
	if !has {
		return image.Rectangle{}
	}
	return image.Rect(
		int(math.Floor(dipBounds.X*float64(scale))),
		int(math.Floor(dipBounds.Y*float64(scale))),
		int(math.Ceil((dipBounds.X+dipBounds.W)*float64(scale))),
		int(math.Ceil((dipBounds.Y+dipBounds.H)*float64(scale))),
	).Intersect(viewport)
}

func intersectRectF(a, b geom.RectF) geom.RectF {
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func unionRectF(a, b geom.RectF) geom.RectF {
	x0 := min(a.X, b.X)
	y0 := min(a.Y, b.Y)
	x1 := max(a.X+a.W, b.X+b.W)
	y1 := max(a.Y+a.H, b.Y+b.H)
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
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

	dst.Viewport = viewport
	dst.Scale = scale
	dst.BufferAge = 0
	dst.Flags = 0
	dst.Primitives = append(dst.Primitives[:0],
		scene.InlineRectPrimitive(0, 0, 0, vpW, vpH, [4]float32{}, 0, premulRGBA(15, 18, 26, 255)),
	)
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
	dst.Batches = append(dst.Batches[:0], scene.DrawBatch{
		Range:  scene.SlabRange{Start: 0, Count: 1},
		Shader: scene.ShaderSDF,
	})
	dst.BatchBounds = append(dst.BatchBounds[:0], geom.RectF{X: 0, Y: 0, W: float64(vpW), H: float64(vpH)})
	dst.SlabDirty = append(dst.SlabDirty[:0], scene.SlabRange{Start: 0, Count: 1})
	dst.LayerDirty = append(dst.LayerDirty[:0], scene.ParamRange{Start: 0, Count: 1})
	dst.LayersDirty = true
	dst.SlabReallocated = true
	dst.FullDamage = true
	dst.DamageRects = append(dst.DamageRects[:0], viewport)
	dst.DamageUnion = viewport
	dst.LayersVersion++
	dst.LayersResolveSeq++
	dst.LayerOrderSeq++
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
