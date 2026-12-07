package offscreen

import (
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// OffscreenViewOptions configures a headless / 3D-mapped OffscreenView.
type OffscreenViewOptions struct {
	Runtime        *engine.Runtime
	Backend        string
	Width          float64
	Height         float64
	Scale          float32
	Env            input.Env
	ViewOptions    ui.ViewOptions
	Post           func(func())
	OnRequestFrame func()
	OnReady        func()
	OnCursor       func(input.Cursor)
	OnTextInput    func(input.TextInputState)
	OnAccessDelta  func(*input.AccessDelta)
	OnAccessTree   func(*input.AccessTree)
}

// OffscreenView pairs a retained ui.View with a headless rt/engine.Surface
// supporting full input, cursor, IME, accessibility, and zero-copy texture export.
type OffscreenView struct {
	v    *ui.View
	surf *engine.Surface
}

// NewOffscreenView constructs a ui.View bound to a headless offscreen Surface.
func NewOffscreenView(root func(*ui.Ctx), opts OffscreenViewOptions) *OffscreenView {
	v, _ := ui.BindSurface(root, opts.ViewOptions, func(cb engine.Callbacks) (*engine.Runtime, *engine.Surface, error) {
		surf := engine.NewOffscreenSurface(engine.OffscreenSurfaceOptions{
			Runtime:          opts.Runtime,
			Callbacks:        cb,
			Backend:          opts.Backend,
			Width:            opts.Width,
			Height:           opts.Height,
			Scale:            opts.Scale,
			InitialEnv:       opts.Env,
			Post:             opts.Post,
			OnRequestFrame:   opts.OnRequestFrame,
			OnReady:          opts.OnReady,
			OnCursor:         opts.OnCursor,
			OnTextInput:      opts.OnTextInput,
			OnAccessDelta:    opts.OnAccessDelta,
			OnAccessTree:     opts.OnAccessTree,
			NoResidencyTimer: true,
		})
		return surf.Runtime(), surf, nil
	})
	return &OffscreenView{v: v, surf: v.Surface()}
}

// View returns the underlying retained ui.View.
func (o *OffscreenView) View() *ui.View {
	if o == nil {
		return nil
	}
	return o.v
}

// Surface returns the underlying headless rt/engine.Surface.
func (o *OffscreenView) Surface() *engine.Surface {
	if o == nil {
		return nil
	}
	return o.surf
}

// Render steps one frame on the offscreen surface.
func (o *OffscreenView) Render() {
	if o == nil || o.surf == nil {
		return
	}
	o.surf.StepFrame(input.SurfaceEvent{Kind: input.SurfaceFrame})
}

// NeedsFrame reports whether the offscreen view has pending dirty work or motion.
func (o *OffscreenView) NeedsFrame() bool {
	return o != nil && o.surf != nil && o.surf.NeedsFrame()
}

// ExportTexture returns a zero-copy GPU or software descriptor for the rendered surface.
func (o *OffscreenView) ExportTexture() (gpu.ExternalTextureDesc, bool) {
	if o == nil || o.surf == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	return o.surf.ExportTexture()
}

// ExportPassTexture returns a zero-copy descriptor for an ExportTexture subtree pass.
func (o *OffscreenView) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if o == nil || o.surf == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	return o.surf.ExportPassTexture(exportID)
}

// Readback captures the rendered surface as tightly packed RGBA8 pixels.
func (o *OffscreenView) Readback() (width, height int, rgba []byte) {
	if o == nil || o.surf == nil {
		return 0, 0, nil
	}
	return o.surf.Capture()
}

// ReadbackExportPass captures an ExportTexture subtree pass as RGBA8 pixels.
func (o *OffscreenView) ReadbackExportPass(exportID uint16, dst []byte) (stride, width, height int, ok bool) {
	if o == nil || o.surf == nil {
		return 0, 0, 0, false
	}
	return o.surf.ReadbackExportPass(exportID, dst)
}

// DispatchEvent forwards a synthesized input.SurfaceEvent to the offscreen view.
func (o *OffscreenView) DispatchEvent(ev input.SurfaceEvent) input.EventOutcome {
	if o == nil || o.surf == nil {
		return input.OutcomeIgnored
	}
	return o.surf.DispatchEvent(ev)
}

// Resize updates logical DIP size and DPI scale on the offscreen view.
func (o *OffscreenView) Resize(widthDIP, heightDIP float64, scale float32) {
	if o != nil && o.surf != nil {
		o.surf.Resize(widthDIP, heightDIP, scale)
	}
}

// SetAccessibility toggles assistive technology sync on the offscreen view.
func (o *OffscreenView) SetAccessibility(enabled bool) {
	if o != nil && o.surf != nil {
		o.surf.SetAccessibility(enabled)
	}
}

// Cursor returns the active cursor requested by widgets inside the offscreen view.
func (o *OffscreenView) Cursor() input.Cursor {
	if o == nil || o.surf == nil {
		return 0
	}
	return o.surf.Cursor()
}

// TextInputState returns the active IME state for the focused widget.
func (o *OffscreenView) TextInputState() input.TextInputState {
	if o == nil || o.surf == nil {
		return input.TextInputState{}
	}
	return o.surf.TextInputState()
}

// AccessTree returns the latest accessibility tree snapshot.
func (o *OffscreenView) AccessTree() *input.AccessTree {
	if o == nil || o.surf == nil {
		return nil
	}
	return o.surf.AccessTree()
}

// Close detaches the View and its headless Surface cleanly.
func (o *OffscreenView) Close() {
	if o != nil && o.v != nil {
		o.v.Detach()
	}
}

// SurfaceMap maps 3D rays or projected 2D coordinates into local DIP coordinates
// inside an OffscreenView (UI-in-3D pointer/ray-cast picking).
type SurfaceMap interface {
	MapRay(origin, dir [3]float64) (xDIP, yDIP, t float64, hit bool)
	MapPoint(screenX, screenY float64) (xDIP, yDIP float64, hit bool)
}

// PlanarSurfaceMap maps rays onto an oriented 3D rectangle defined by top-left
// Origin, top-edge vector UAxis, and left-edge vector VAxis (U right, V down).
// The front face normal is cross(VAxis, UAxis) in right-handed coordinates.
type PlanarSurfaceMap struct {
	Origin      [3]float64
	UAxis       [3]float64
	VAxis       [3]float64
	WidthDIP    float64
	HeightDIP   float64
	DoubleSided bool
}

func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func dot3(a, b [3]float64) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

// MapRay intersects the ray origin + t*dir (t >= 0) with the planar quad.
func (m *PlanarSurfaceMap) MapRay(origin, dir [3]float64) (xDIP, yDIP, t float64, hit bool) {
	if m == nil || m.WidthDIP <= 0 || m.HeightDIP <= 0 {
		return 0, 0, 0, false
	}
	if !m.DoubleSided {
		normal := cross3(m.VAxis, m.UAxis)
		if dot3(dir, normal) >= 0 {
			return 0, 0, 0, false
		}
	}
	pvec := cross3(dir, m.VAxis)
	det := dot3(m.UAxis, pvec)
	if math.Abs(det) < 1e-9 {
		return 0, 0, 0, false
	}
	invDet := 1.0 / det
	tvec := [3]float64{origin[0] - m.Origin[0], origin[1] - m.Origin[1], origin[2] - m.Origin[2]}
	const uvEps = 1e-6
	u := dot3(tvec, pvec) * invDet
	if u < -uvEps || u > 1+uvEps {
		return 0, 0, 0, false
	}
	qvec := cross3(tvec, m.UAxis)
	v := dot3(dir, qvec) * invDet
	if v < -uvEps || v > 1+uvEps {
		return 0, 0, 0, false
	}
	t = dot3(m.VAxis, qvec) * invDet
	if t < -uvEps {
		return 0, 0, 0, false
	}
	if t < 0 {
		t = 0
	}
	u = min(max(u, 0), 1)
	v = min(max(v, 0), 1)
	return u * m.WidthDIP, v * m.HeightDIP, t, true
}

// MapPoint returns false on 3D planar maps; project through the camera into MapRay instead.
func (*PlanarSurfaceMap) MapPoint(_, _ float64) (float64, float64, bool) {
	return 0, 0, false
}

// ProjectiveSurfaceMap maps 2D screen/window points onto a perspective-warped
// screen quad (Corners ordered top-left, top-right, bottom-right, bottom-left)
// into local DIP coordinates via exact 3x3 inverse planar homography.
type ProjectiveSurfaceMap struct {
	Corners   [4][2]float64
	WidthDIP  float64
	HeightDIP float64
}

func (m *ProjectiveSurfaceMap) inverseHomography() ([9]float64, bool) {
	x0, y0 := m.Corners[0][0], m.Corners[0][1]
	x1, y1 := m.Corners[1][0], m.Corners[1][1]
	x2, y2 := m.Corners[2][0], m.Corners[2][1]
	x3, y3 := m.Corners[3][0], m.Corners[3][1]

	dx1 := x1 - x2
	dx2 := x3 - x2
	dx3 := x0 - x1 + x2 - x3
	dy1 := y1 - y2
	dy2 := y3 - y2
	dy3 := y0 - y1 + y2 - y3

	detG := dx1*dy2 - dy1*dx2
	if math.Abs(detG) < 1e-12 {
		return [9]float64{}, false
	}
	g := (dx3*dy2 - dy3*dx2) / detG
	h := (dx1*dy3 - dy1*dx3) / detG

	a := x1 - x0 + g*x1
	b := x3 - x0 + h*x3
	c := x0
	d := y1 - y0 + g*y1
	e := y3 - y0 + h*y3
	f := y0

	// Compute adjugate/inverse of 3x3 homography:
	// [a b c]
	// [d e f]
	// [g h 1]
	m00 := e*1 - f*h
	m01 := c*h - b*1
	m02 := b*f - c*e
	m10 := f*g - d*1
	m11 := a*1 - c*g
	m12 := c*d - a*f
	m20 := d*h - e*g
	m21 := b*g - a*h
	m22 := a*e - b*d
	det := a*m00 + b*m10 + c*m20
	if math.Abs(det) < 1e-12 {
		return [9]float64{}, false
	}
	inv := 1.0 / det
	return [9]float64{
		m00 * inv, m01 * inv, m02 * inv,
		m10 * inv, m11 * inv, m12 * inv,
		m20 * inv, m21 * inv, m22 * inv,
	}, true
}

// MapPoint unprojects (screenX, screenY) onto local DIP coordinates inside the quad.
func (m *ProjectiveSurfaceMap) MapPoint(screenX, screenY float64) (xDIP, yDIP float64, hit bool) {
	if m == nil || m.WidthDIP <= 0 || m.HeightDIP <= 0 {
		return 0, 0, false
	}
	inv, ok := m.inverseHomography()
	if !ok {
		return 0, 0, false
	}
	w := inv[6]*screenX + inv[7]*screenY + inv[8]
	if math.Abs(w) < 1e-12 {
		return 0, 0, false
	}
	const uvEps = 1e-6
	u := (inv[0]*screenX + inv[1]*screenY + inv[2]) / w
	v := (inv[3]*screenX + inv[4]*screenY + inv[5]) / w
	if u < -uvEps || u > 1+uvEps || v < -uvEps || v > 1+uvEps {
		return 0, 0, false
	}
	u = min(max(u, 0), 1)
	v = min(max(v, 0), 1)
	return u * m.WidthDIP, v * m.HeightDIP, true
}

// MapRay returns false on 2D projective maps.
func (*ProjectiveSurfaceMap) MapRay(_, _ [3]float64) (float64, float64, float64, bool) {
	return 0, 0, 0, false
}

// SurfaceRouteTarget pairs a spatial SurfaceMap with its destination OffscreenView.
type SurfaceRouteTarget struct {
	View *OffscreenView
	Map  SurfaceMap
}

// SurfaceInputRouter dispatches 3D ray-cast and projected 2D pointer/keyboard
// events across multiple OffscreenView targets with hover, pointer capture,
// and keyboard focus tracking.
type SurfaceInputRouter struct {
	targets    []SurfaceRouteTarget
	hoverIdx   int
	captureIdx int
	focusIdx   int
}

// NewSurfaceInputRouter constructs an empty SurfaceInputRouter.
func NewSurfaceInputRouter() *SurfaceInputRouter {
	return &SurfaceInputRouter{
		hoverIdx:   -1,
		captureIdx: -1,
		focusIdx:   -1,
	}
}

// Add registers a mapped OffscreenView target and returns its index.
func (r *SurfaceInputRouter) Add(view *OffscreenView, m SurfaceMap) int {
	r.targets = append(r.targets, SurfaceRouteTarget{View: view, Map: m})
	return len(r.targets) - 1
}

// HoveredIndex returns the currently hovered target index, or -1 if none.
func (r *SurfaceInputRouter) HoveredIndex() int {
	if r == nil {
		return -1
	}
	return r.hoverIdx
}

// FocusedIndex returns the currently focused target index, or -1 if none.
func (r *SurfaceInputRouter) FocusedIndex() int {
	if r == nil {
		return -1
	}
	return r.focusIdx
}

func (r *SurfaceInputRouter) pickRay(origin, dir [3]float64) (idx int, x, y float64, ok bool) {
	bestIdx := -1
	bestT := math.Inf(1)
	var bestX, bestY float64
	for i, tgt := range r.targets {
		if tgt.View == nil || tgt.Map == nil {
			continue
		}
		lx, ly, t, hit := tgt.Map.MapRay(origin, dir)
		if hit && t < bestT {
			bestT = t
			bestIdx = i
			bestX = lx
			bestY = ly
		}
	}
	return bestIdx, bestX, bestY, bestIdx >= 0
}

func (r *SurfaceInputRouter) pickPoint(sx, sy float64) (idx int, x, y float64, ok bool) {
	for i := len(r.targets) - 1; i >= 0; i-- {
		tgt := r.targets[i]
		if tgt.View == nil || tgt.Map == nil {
			continue
		}
		if lx, ly, hit := tgt.Map.MapPoint(sx, sy); hit {
			return i, lx, ly, true
		}
	}
	return -1, 0, 0, false
}

func (r *SurfaceInputRouter) dispatchMappedPointer(idx int, x, y float64, ev input.SurfaceEvent) input.EventOutcome {
	if idx != r.hoverIdx {
		if r.hoverIdx >= 0 && r.hoverIdx < len(r.targets) && r.targets[r.hoverIdx].View != nil {
			leave := ev
			leave.Kind = input.PointerLeave
			r.targets[r.hoverIdx].View.DispatchEvent(leave)
		}
		r.hoverIdx = idx
	}
	if idx < 0 || idx >= len(r.targets) || r.targets[idx].View == nil {
		return input.OutcomeIgnored
	}
	ev.X = x
	ev.Y = y
	return r.targets[idx].View.DispatchEvent(ev)
}

func mapUnclampedPlaneRay(m *PlanarSurfaceMap, origin, dir [3]float64) (x, y float64, ok bool) {
	if m == nil || m.WidthDIP <= 0 || m.HeightDIP <= 0 {
		return 0, 0, false
	}
	pvec := cross3(dir, m.VAxis)
	det := dot3(m.UAxis, pvec)
	if math.Abs(det) < 1e-9 {
		return 0, 0, false
	}
	invDet := 1.0 / det
	tvec := [3]float64{origin[0] - m.Origin[0], origin[1] - m.Origin[1], origin[2] - m.Origin[2]}
	u := dot3(tvec, pvec) * invDet
	qvec := cross3(tvec, m.UAxis)
	v := dot3(dir, qvec) * invDet
	return u * m.WidthDIP, v * m.HeightDIP, true
}

func mapUnclampedProjective(m *ProjectiveSurfaceMap, sx, sy float64) (x, y float64, ok bool) {
	if m == nil || m.WidthDIP <= 0 || m.HeightDIP <= 0 {
		return 0, 0, false
	}
	inv, ok := m.inverseHomography()
	if !ok {
		return 0, 0, false
	}
	w := inv[6]*sx + inv[7]*sy + inv[8]
	if math.Abs(w) < 1e-12 {
		return 0, 0, false
	}
	u := (inv[0]*sx + inv[1]*sy + inv[2]) / w
	v := (inv[3]*sx + inv[4]*sy + inv[5]) / w
	return u * m.WidthDIP, v * m.HeightDIP, true
}

// RouteRay dispatches a pointer event cast along 3D ray origin + t*dir.
func (r *SurfaceInputRouter) RouteRay(origin, dir [3]float64, ev input.SurfaceEvent) input.EventOutcome {
	if r == nil {
		return input.OutcomeIgnored
	}
	if r.captureIdx >= 0 && r.captureIdx < len(r.targets) {
		tgt := r.targets[r.captureIdx]
		var x, y float64
		var ok bool
		if pm, isPlanar := tgt.Map.(*PlanarSurfaceMap); isPlanar {
			x, y, ok = mapUnclampedPlaneRay(pm, origin, dir)
		} else if tgt.Map != nil {
			x, y, _, ok = tgt.Map.MapRay(origin, dir)
		}
		var out input.EventOutcome
		if ok && tgt.View != nil {
			ev.X = x
			ev.Y = y
			out = tgt.View.DispatchEvent(ev)
		}
		if (ev.Kind == input.PointerUp || ev.Kind == input.PointerCancel) && ev.Buttons == 0 {
			r.captureIdx = -1
			if hitIdx, _, _, hitOK := r.pickRay(origin, dir); hitOK {
				r.hoverIdx = hitIdx
			} else {
				r.dispatchMappedPointer(-1, 0, 0, ev)
			}
		}
		return out
	}

	idx, x, y, hit := r.pickRay(origin, dir)
	if !hit {
		return r.dispatchMappedPointer(-1, 0, 0, ev)
	}
	if ev.Kind == input.PointerDown {
		r.captureIdx = idx
		r.focusIdx = idx
	}
	return r.dispatchMappedPointer(idx, x, y, ev)
}

// RoutePoint dispatches a pointer event at 2D screen coordinates (screenX, screenY).
func (r *SurfaceInputRouter) RoutePoint(screenX, screenY float64, ev input.SurfaceEvent) input.EventOutcome {
	if r == nil {
		return input.OutcomeIgnored
	}
	if r.captureIdx >= 0 && r.captureIdx < len(r.targets) {
		tgt := r.targets[r.captureIdx]
		var x, y float64
		var ok bool
		if pm, isProj := tgt.Map.(*ProjectiveSurfaceMap); isProj {
			x, y, ok = mapUnclampedProjective(pm, screenX, screenY)
		} else if tgt.Map != nil {
			x, y, ok = tgt.Map.MapPoint(screenX, screenY)
		}
		var out input.EventOutcome
		if ok && tgt.View != nil {
			ev.X = x
			ev.Y = y
			out = tgt.View.DispatchEvent(ev)
		}
		if (ev.Kind == input.PointerUp || ev.Kind == input.PointerCancel) && ev.Buttons == 0 {
			r.captureIdx = -1
			if hitIdx, _, _, hitOK := r.pickPoint(screenX, screenY); hitOK {
				r.hoverIdx = hitIdx
			} else {
				r.dispatchMappedPointer(-1, 0, 0, ev)
			}
		}
		return out
	}

	idx, x, y, hit := r.pickPoint(screenX, screenY)
	if !hit {
		return r.dispatchMappedPointer(-1, 0, 0, ev)
	}
	if ev.Kind == input.PointerDown {
		r.captureIdx = idx
		r.focusIdx = idx
	}
	return r.dispatchMappedPointer(idx, x, y, ev)
}

// RouteFocusEvent forwards keyboard/IME events to the currently focused target
// (falling back to the first target if none was explicitly clicked).
func (r *SurfaceInputRouter) RouteFocusEvent(ev input.SurfaceEvent) input.EventOutcome {
	if r == nil || len(r.targets) == 0 {
		return input.OutcomeIgnored
	}
	idx := r.focusIdx
	if idx < 0 || idx >= len(r.targets) {
		idx = 0
	}
	if r.targets[idx].View == nil {
		return input.OutcomeIgnored
	}
	return r.targets[idx].View.DispatchEvent(ev)
}
