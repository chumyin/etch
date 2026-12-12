package uitest

import (
	"context"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TestViewOptions configures an isolated virtual-clock L2 test/benchmark harness.
type TestViewOptions struct {
	Width              int
	Height             int
	Scale              float64
	RefreshHz          float64
	Backend            string
	Resources          gpu.Resources
	ReducedMotion      *bool
	RespectTextScale   *bool
	Context            context.Context
	DisableTasks       bool
	DisableDiagnostics bool
}

// Harness owns the headless L1 rt.Surface, virtual clock, and L0 gpu.Renderer
// backing a TestView with zero rt/engine or internal/* dependencies.
type Harness struct {
	surface  *rt.Surface
	Renderer gpu.Renderer
	View     *ui.View

	resources         gpu.Resources
	rdg               gpu.RDGCompiler
	plan              gpu.RDGPlan
	dirtyRects        []geom.RectF
	now               time.Duration
	width             float32
	height            float32
	scale             float32
	pxW               int
	pxH               int
	pending           atomic.Bool
	renderedAny       bool
	cursor            input.Cursor
	textInput         input.TextInputState
	accessTree        *input.AccessTree
	announces         []string
	alerts            []string
	lastAnnouncements []string
	lastAlerts        []string
	defs              []DefinitionRecord
	baseEnv           input.Env
	hasBaseEnv        bool
	override          EnvOverride
	readbackBuf       []byte
}

// TestView pairs a ui.View with a deterministic virtual-clock Harness.
type TestView struct {
	View    *ui.View
	Harness *Harness
	backend string
	rootFn  func(*ui.Ctx)
	opts    TestViewOptions
}

// NewTestView constructs an isolated virtual-clock L2 TestView backed by
// *rt.Surface and rt.NewOffscreenRenderer ("software" Reference Oracle by default).
func NewTestView(root func(*ui.Ctx), opts TestViewOptions) (*TestView, error) {
	w := opts.Width
	if w <= 0 {
		w = 800
	}
	h := opts.Height
	if h <= 0 {
		h = 600
	}
	scale := float32(opts.Scale)
	if scale <= 0 {
		scale = 1
	}
	backend := opts.Backend
	if backend == "" {
		backend = "software"
	}
	pxW := max(int(math.Round(float64(w)*float64(scale))), 1)
	pxH := max(int(math.Round(float64(h)*float64(scale))), 1)

	var (
		r   gpu.Renderer
		err error
	)
	if backend != "noop" && backend != "none" {
		r, err = rt.NewOffscreenRenderer(backend, pxW, pxH, scale)
		if err != nil {
			return nil, err
		}
	}

	// Keep rt.Surface's internal renderer nil so Harness drives r.Render with
	// physical pixel dimensions and opts.Resources cleanly.
	surf := rt.NewSurface(nil, float32(w), float32(h), scale)
	surf.SetResources(opts.Resources)
	if opts.ReducedMotion != nil {
		surf.SetReducedMotion(*opts.ReducedMotion)
	}
	env := input.Env{Scale: float64(scale), Focused: true, Active: true}
	if opts.ReducedMotion != nil {
		env.Preferences.ReduceMotion = *opts.ReducedMotion
	}
	surf.SetEnv(env, input.EnvAll)

	harness := &Harness{
		surface:    surf,
		Renderer:   r,
		resources:  opts.Resources,
		width:      float32(w),
		height:     float32(h),
		scale:      scale,
		pxW:        pxW,
		pxH:        pxH,
		baseEnv:    env,
		hasBaseEnv: true,
	}
	harness.pending.Store(true)
	surf.SetWakeFunc(func() {
		harness.pending.Store(true)
	})
	surf.SetDefinitionFunc(func(word string, x, y float64, family string, size float64, weight int, italic bool) bool {
		harness.defs = append(harness.defs, DefinitionRecord{
			Text: word,
			X:    x,
			Y:    y,
			Font: DefinitionFont{Family: family, Size: size, Weight: weight, Italic: italic},
		})
		return true
	})

	vOpts := ui.ViewOptions{
		ReducedMotion:    opts.ReducedMotion,
		RespectTextScale: opts.RespectTextScale,
		Context:          opts.Context,
		DisableTasks:     opts.DisableTasks,
	}
	v := uibridge.NewView(surf, root, &vOpts).(*ui.View)
	harness.View = v
	if !opts.DisableDiagnostics {
		v.Dev().SetDiagnostics(true)
	}
	return &TestView{
		View:    v,
		Harness: harness,
		backend: backend,
		rootFn:  root,
		opts:    opts,
	}, nil
}

// StepFrame advances the virtual clock by dt, runs L2/L1 frame stepping, and
// renders to the offscreen gpu.Renderer when dirty or on initial frame.
func (h *Harness) StepFrame(dt time.Duration) bool {
	if h == nil || h.View == nil || h.surface == nil {
		return false
	}
	if dt < 0 {
		dt = 0
	}
	h.pending.Store(false)
	h.now += dt
	rendered, _ := h.View.StepFrame(dt, h.now)
	ann, alt := h.surface.TakeNotices()
	h.announces = append(h.announces, ann...)
	h.alerts = append(h.alerts, alt...)
	h.lastAnnouncements = append(h.lastAnnouncements[:0], ann...)
	h.lastAlerts = append(h.lastAlerts[:0], alt...)
	if h.surface.AccessibilityOn() {
		tree := h.surface.AccessTree()
		if tree == nil {
			tree = &input.AccessTree{}
		}
		tree.Announcements = append([]string(nil), ann...)
		tree.Alerts = append([]string(nil), alt...)
		h.accessTree = tree
	} else {
		h.accessTree = nil
	}
	if rendered || !h.renderedAny {
		if h.Renderer != nil {
			h.renderScene()
		} else {
			h.renderedAny = true
		}
		return true
	}
	return false
}

func (h *Harness) activeResources() gpu.Resources {
	res := h.resources
	if h.surface != nil {
		sres := h.surface.ResolvedResources()
		if sres.MaskAtlas != nil {
			res.MaskAtlas = sres.MaskAtlas
		}
		if sres.ColorAtlas != nil {
			res.ColorAtlas = sres.ColorAtlas
		}
		if sres.ShapeAtlas != nil {
			res.ShapeAtlas = sres.ShapeAtlas
		}
		if sres.Images != nil {
			res.Images = sres.Images
		}
		if sres.Textures != nil {
			res.Textures = sres.Textures
		}
		if sres.Materials != nil {
			res.Materials = sres.Materials
		}
		if sres.AtlasLocker != nil {
			res.AtlasLocker = sres.AtlasLocker
		}
	}
	return res
}

func (h *Harness) renderScene() {
	if h.Renderer == nil || h.surface == nil {
		return
	}
	ws := h.surface.WorkScene()
	age := h.Renderer.BufferAge()
	rects, areaFrac, full := h.surface.CommitDirtyRects(age, h.dirtyRects[:0])
	h.dirtyRects = rects
	ws.DirtyRects = append(ws.DirtyRects[:0], rects...)
	cull := rt.SelectSceneCullMode(h.Renderer.Caps(), ws, areaFrac, full)
	vp := geom.RectF{W: float64(h.width), H: float64(h.height)}
	h.rdg.Compile(ws, h.Renderer.Caps(), cull, vp, &h.plan)

	stats, err := h.Renderer.Render(ws, &h.plan, h.activeResources())
	if err != nil {
		return
	}
	h.surface.LastStats = stats
	_ = h.Renderer.Present()
	h.renderedAny = true
}

// Advance advances the harness virtual clock without stepping a frame.
func (h *Harness) Advance(dt time.Duration) time.Duration {
	if h == nil {
		return 0
	}
	if dt > 0 {
		h.now += dt
	}
	return h.now
}

// Resize updates logical DIP dimensions and DPI scale on both Surface and Renderer.
func (h *Harness) Resize(w, height int, scale float64) {
	if h == nil || h.surface == nil {
		return
	}
	sc := float32(scale)
	if sc <= 0 {
		sc = h.scale
	}
	h.width, h.height, h.scale = float32(w), float32(height), sc
	h.pxW = max(int(math.Round(float64(w)*float64(sc))), 1)
	h.pxH = max(int(math.Round(float64(height)*float64(sc))), 1)
	h.surface.Resize(h.width, h.height, h.scale)
	if h.Renderer != nil {
		_ = h.Renderer.Resize(h.pxW, h.pxH, h.scale)
	}
	h.pending.Store(true)
}

// SendEvent dispatches a synthesized input.SurfaceEvent synchronously to the View.
func (h *Harness) SendEvent(ev input.SurfaceEvent) input.EventOutcome {
	if h == nil || h.View == nil {
		return input.OutcomeIgnored
	}
	if ev.Timestamp == 0 {
		ev.Timestamp = h.now
	}
	out := h.View.DispatchEvent(ev)
	h.syncCursorAfterEvent(ev)
	return out
}

func (h *Harness) syncCursorAfterEvent(ev input.SurfaceEvent) {
	if h == nil || h.surface == nil {
		return
	}
	switch ev.Kind {
	case input.PointerMove, input.PointerDown, input.PointerUp, input.PointerLeave, input.PointerCancel, input.SurfaceBlur:
		h.cursor = h.surface.HitCursorAtTarget()
	}
}

// Readback reads back the offscreen framebuffer as a fresh slice of tightly packed premultiplied RGBA8 pixels.
func (h *Harness) Readback() (w, height int, rgba []byte) {
	if h == nil {
		return 0, 0, nil
	}
	r := h.Renderer
	if r == nil && h.surface != nil {
		tmp, err := rt.NewOffscreenRenderer("software", h.pxW, h.pxH, h.scale)
		if err != nil {
			return 0, 0, nil
		}
		defer tmp.Destroy()
		ws := h.surface.WorkScene()
		vp := geom.RectF{W: float64(h.width), H: float64(h.height)}
		cull := rt.SelectSceneCullMode(tmp.Caps(), ws, 1, true)
		var plan gpu.RDGPlan
		var rdg gpu.RDGCompiler
		rdg.Compile(ws, tmp.Caps(), cull, vp, &plan)
		if _, err := tmp.Render(ws, &plan, h.activeResources()); err != nil {
			return 0, 0, nil
		}
		_ = tmp.Present()
		r = tmp
	}
	w, height, px := gpu.ReadbackPixels(r, h.pxW, h.pxH, &h.readbackBuf)
	if len(px) == 0 {
		return w, height, nil
	}
	return w, height, append([]byte(nil), px...)
}

// SetAccessibility enables or disables accessibility emission on the surface.
func (h *Harness) SetAccessibility(on bool) {
	if h == nil || h.View == nil {
		return
	}
	kind := input.AccessibilityOff
	if on {
		kind = input.AccessibilityOn
	}
	h.View.DispatchEvent(input.SurfaceEvent{Kind: kind, Timestamp: h.now})
	h.pending.Store(true)
}

// AccessTree returns the latest accessibility tree snapshot if available.
func (h *Harness) AccessTree() (*input.AccessTree, bool) {
	if h == nil {
		return nil, false
	}
	if h.surface != nil && h.surface.AccessibilityOn() {
		tree := h.surface.AccessTree()
		if tree == nil {
			tree = &input.AccessTree{}
		}
		tree.Announcements = append([]string(nil), h.lastAnnouncements...)
		tree.Alerts = append([]string(nil), h.lastAlerts...)
		h.accessTree = tree
		return tree, true
	}
	if h.accessTree == nil {
		return nil, false
	}
	return h.accessTree, true
}

// Announcements returns recorded accessibility announcements.
func (h *Harness) Announcements() []string {
	if h == nil || len(h.announces) == 0 {
		return nil
	}
	return append([]string(nil), h.announces...)
}

// Alerts returns recorded accessibility alerts.
func (h *Harness) Alerts() []string {
	if h == nil || len(h.alerts) == 0 {
		return nil
	}
	return append([]string(nil), h.alerts...)
}

// ClearAnnouncements clears recorded accessibility announcements and alerts.
func (h *Harness) ClearAnnouncements() {
	if h != nil {
		h.announces = h.announces[:0]
		h.alerts = h.alerts[:0]
	}
}

// TextInputState returns the current IME / text input state.
func (h *Harness) TextInputState() input.TextInputState {
	if h == nil {
		return input.TextInputState{}
	}
	if h.surface != nil {
		if ti := h.surface.TextInputState(); ti.Active || ti.Text != "" {
			return ti
		}
	}
	return h.textInput
}

// Cursor returns the active pointer cursor shape.
func (h *Harness) Cursor() input.Cursor {
	if h == nil {
		return 0
	}
	if h.surface != nil && h.surface.Cursor() != 0 {
		return h.surface.Cursor()
	}
	return h.cursor
}

// Definitions returns recorded ShowDefinition invocations.
func (h *Harness) Definitions() []DefinitionRecord {
	if h == nil || len(h.defs) == 0 {
		return nil
	}
	return append([]DefinitionRecord(nil), h.defs...)
}

// FramePending reports whether the harness has a pending frame or active tasks.
func (h *Harness) FramePending() bool {
	if h == nil {
		return false
	}
	return h.pending.Load() || (h.View != nil && h.View.ActiveTasks() > 0)
}

// Close destroys the offscreen renderer.
func (h *Harness) Close() {
	if h != nil && h.Renderer != nil {
		h.Renderer.Destroy()
		h.Renderer = nil
	}
}

func (tv *TestView) StepFrame(dt time.Duration) bool { return tv.Harness.StepFrame(dt) }

// Settle steps frames until idle or maxFrames (default 60) is reached, returning
// the number of frames stepped.
func (tv *TestView) Settle(maxFrames ...int) int {
	if tv == nil || tv.Harness == nil {
		return 0
	}
	limit := 60
	if len(maxFrames) > 0 && maxFrames[0] > 0 {
		limit = maxFrames[0]
	}
	stepped := 0
	for i := 0; i < limit; i++ {
		if !tv.StepFrame(16 * time.Millisecond) {
			break
		}
		stepped++
	}
	return stepped
}

func (tv *TestView) Advance(dt time.Duration) time.Duration {
	return tv.Harness.Advance(dt)
}
func (tv *TestView) Resize(w, h int, scale float64) { tv.Harness.Resize(w, h, scale) }
func (tv *TestView) SetEnv(env input.Env, mask input.EnvMask) {
	if tv == nil || tv.Harness == nil || tv.Harness.surface == nil {
		return
	}
	tv.Harness.baseEnv = env
	tv.Harness.hasBaseEnv = true
	tv.Harness.surface.SetEnv(env, mask)
	tv.Harness.pending.Store(true)
}
func (tv *TestView) SendEvent(ev input.SurfaceEvent) input.EventOutcome {
	return tv.Harness.SendEvent(ev)
}
func (tv *TestView) Readback() (w, h int, rgba []byte) { return tv.Harness.Readback() }

func (tv *TestView) Close() {
	if tv == nil {
		return
	}
	if tv.View != nil {
		tv.View.Detach()
	}
	if tv.Harness != nil {
		tv.Harness.Close()
	}
}

// AuditParity renders a fresh full rebuild from scratch at current state and compares
// pixel output against tv's incremental state.
func (tv *TestView) AuditParity(maxDelta int) error {
	w, hPx, got := tv.Readback()
	if w <= 0 || hPx <= 0 || len(got) == 0 {
		return tv.View.Dev().AuditParity(float64(maxDelta))
	}
	sc := float64(tv.Harness.surface.Scale())
	if sc <= 0 {
		sc = 1
	}
	dipW := max(int(float64(w)/sc+0.5), 1)
	dipH := max(int(float64(hPx)/sc+0.5), 1)
	fresh, err := NewTestView(tv.rootFn, TestViewOptions{
		Width:              dipW,
		Height:             dipH,
		Scale:              sc,
		RefreshHz:          tv.opts.RefreshHz,
		Backend:            tv.backend,
		Resources:          tv.opts.Resources,
		ReducedMotion:      tv.opts.ReducedMotion,
		RespectTextScale:   tv.opts.RespectTextScale,
		DisableTasks:       true,
		DisableDiagnostics: true,
	})
	if err != nil {
		return err
	}
	defer fresh.Close()
	fresh.Harness.surface.SetEnv(tv.Harness.surface.Env(), input.EnvAll)
	fresh.StepFrame(0)
	_, _, want := fresh.Readback()
	return comparePixels("ui-incremental-vs-full", got, want, w, hPx, maxDelta)
}

func comparePixels(label string, got, want []byte, w, h, maxDelta int) error {
	need := w * h * 4
	if len(got) < need || len(want) < need {
		return fmt.Errorf("%s: short pixel buffer got=%d want=%d need=%d", label, len(got), len(want), need)
	}
	for y := 0; y < h; y++ {
		row := y * w * 4
		for x := 0; x < w; x++ {
			i := row + x*4
			for ch := 0; ch < 4; ch++ {
				d := int(got[i+ch]) - int(want[i+ch])
				if d < 0 {
					d = -d
				}
				if d > maxDelta {
					return fmt.Errorf("%s: pixel mismatch at (%d,%d) ch=%d got=%v want=%v (delta=%d > %d)",
						label, x, y, ch, got[i:i+4], want[i:i+4], d, maxDelta)
				}
			}
		}
	}
	return nil
}
