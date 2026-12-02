package ui

import (
	"math"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
)

// PortalOpts configures an out-of-clip top-level overlay portal subtree.
type PortalOpts struct {
	ZOrder           int32
	Modal            bool
	DismissOnOutside bool
	DismissOnEscape  bool
	FocusTrap        bool
	AnchorKey        NodeKey
	Anchor           AnchorOpts
	OnDismiss        func()
}

type portalEntry struct {
	id          NodeID
	layer       scene.LayerID
	zOrder      int32
	opts        PortalOpts
	modalActive bool
	modalScope  hit.ModalScope
}

// Portal creates an out-of-flow floating Box overlay promoted to a root-parented
// portal layer with optional modal input barrier, anchoring, focus trap, and dismissal.
func Portal(c *Ctx, opts PortalOpts) Handle {
	return Box(c).Float().Portal(opts)
}

func (v *View) setNodePortal(id NodeID, opts PortalOpts) {
	in := v.allocNodeInteract(id)
	in.portal = opts
	in.hasPortal = true
	in.opaque = true
	if opts.FocusTrap {
		in.focusTrap = true
		in.focus.Trap = true
		in.focus.RestoreFocus = true
		v.ensureTrapEntry(id, true)
	}
	if opts.AnchorKey != 0 {
		Handle{c: &v.ctx, id: id}.AnchorTo(opts.AnchorKey, opts.Anchor)
	}
	v.upsertPortalStack(id, opts)
}

func (v *View) upsertPortalStack(id NodeID, opts PortalOpts) {
	z := opts.ZOrder
	if z == 0 {
		z = 1000 + int32(len(v.portalStack))
	}
	for i := range v.portalStack {
		if v.portalStack[i].id == id {
			v.portalStack[i].opts = opts
			v.portalStack[i].zOrder = opts.ZOrder
			if v.portalStack[i].zOrder == 0 {
				v.portalStack[i].zOrder = 1000 + int32(i)
			}
			return
		}
	}
	v.portalStack = append(v.portalStack, portalEntry{
		id:     id,
		zOrder: z,
		opts:   opts,
	})
}

func (v *View) removePortalEntry(id NodeID) {
	for i := len(v.portalStack) - 1; i >= 0; i-- {
		if v.portalStack[i].id == id {
			v.portalStack = append(v.portalStack[:i], v.portalStack[i+1:]...)
		}
	}
	if v.surf != nil && v.surf.Router() != nil {
		v.surf.Router().PopModal(uint64(id))
	}
}

func (v *View) isPortalNode(id NodeID) bool {
	in := v.nodeInteractIf(id)
	return in != nil && in.hasPortal
}

func (v *View) portalEffectiveZ(id NodeID) int32 {
	for i := range v.portalStack {
		if v.portalStack[i].id == id {
			return v.portalStack[i].zOrder
		}
	}
	if in := v.nodeInteractIf(id); in != nil && in.hasPortal && in.portal.ZOrder != 0 {
		return in.portal.ZOrder
	}
	return 1000
}

func (v *View) setPortalLayer(id NodeID, layer scene.LayerID, z int32) {
	for i := range v.portalStack {
		if v.portalStack[i].id == id {
			v.portalStack[i].layer = layer
			v.portalStack[i].zOrder = z
			return
		}
	}
}

func (v *View) topVisiblePortal() *portalEntry {
	for i := len(v.portalStack) - 1; i >= 0; i-- {
		p := &v.portalStack[i]
		if v.isNodeVisibleInTree(p.id) {
			in := v.nodeInteractIf(p.id)
			if in != nil && in.hasPortal {
				return p
			}
		}
	}
	return nil
}

func (v *View) topModalPortal() *portalEntry {
	for i := len(v.portalStack) - 1; i >= 0; i-- {
		p := &v.portalStack[i]
		if p.opts.Modal && v.isNodeVisibleInTree(p.id) {
			in := v.nodeInteractIf(p.id)
			if in != nil && in.hasPortal {
				return p
			}
		}
	}
	return nil
}

func (v *View) syncPortalModals() {
	if len(v.portalStack) == 0 || v.surf == nil {
		return
	}
	r := v.surf.Router()
	tbl := v.surf.Bindings()
	mot := v.surf.Motion()

	// Prune unmounted or rebuilt-without-Portal entries, and ensure router modals match live portals.
	kept := v.portalStack[:0]
	for i := range v.portalStack {
		p := v.portalStack[i]
		in := v.nodeInteractIf(p.id)
		if p.id == 0 || int(p.id) >= len(v.nodes) || !v.nodes[p.id].isAlive() || in == nil || !in.hasPortal {
			if r != nil {
				r.PopModal(uint64(p.id))
			}
			continue
		}
		if r != nil {
			wantActive := p.opts.Modal && v.isNodeVisibleInTree(p.id) && p.layer != 0
			wantScope := hit.ModalScope{
				ID:           uint64(p.id),
				Layer:        p.layer,
				MinZOrder:    p.zOrder,
				DismissOnOut: p.opts.DismissOnOutside,
			}
			if !wantActive {
				if p.modalActive {
					r.PopModal(uint64(p.id))
					p.modalActive = false
					p.modalScope = hit.ModalScope{}
				}
			} else if !p.modalActive || p.modalScope != wantScope {
				if p.modalActive {
					r.PopModal(uint64(p.id))
				}
				p.modalActive = r.PushModal(wantScope, tbl, mot)
				if p.modalActive {
					p.modalScope = wantScope
				} else {
					p.modalScope = hit.ModalScope{}
				}
			}
		}
		kept = append(kept, p)
	}
	v.portalStack = kept
}

func (v *View) maybeDismissTopPortalOutside(ev geom.SurfaceEvent, lh hit.RouterResult, target NodeID) bool {
	if ev.Button != 0 {
		return false
	}
	top := v.topVisiblePortal()
	if top == nil {
		return false
	}
	if !top.opts.DismissOnOutside {
		return top.opts.Modal && (target == 0 || !v.isDescendantOrEqual(target, top.id))
	}
	outside := lh.DismissedModal == uint64(top.id) || target == 0 || !v.isDescendantOrEqual(target, top.id)
	if !outside {
		return false
	}
	onDismiss := top.opts.OnDismiss
	isModal := top.opts.Modal
	if onDismiss != nil {
		onDismiss()
	}
	return isModal
}

// MeasureFitContent measures the retained root tree's preferred DIP width & height
// constrained within optional maxW/maxH bounds (0 means unbounded / viewport default).
func (v *View) MeasureFitContent(maxW, maxH float32) (w, h float32) {
	if v == nil || v.detached.Load() {
		return 0, 0
	}
	if !v.builtOnce && v.surf != nil {
		v.onBuild(v.surf, geom.DirtyTree)
	}
	if v.rootNode == 0 || !v.nodes[v.rootNode].isAlive() {
		return 0, 0
	}
	v.layoutGen++
	if v.layoutGen == 0 {
		v.layoutGen = 1
	}
	availW := float32(math.MaxFloat32 / 4)
	if maxW > 0 {
		availW = maxW
	}
	availH := float32(math.MaxFloat32 / 4)
	if maxH > 0 {
		availH = maxH
	}
	rootRTL := v.surf != nil && v.surf.Env().RightToLeft
	// Measure single child if root scope wraps the content container; fall back to rootNode otherwise.
	target := v.rootNode
	if fc := v.nodes[v.rootNode].firstChild; fc != 0 && v.nodes[fc].nextSibling == 0 {
		target = fc
	}
	w, h, _ = v.measureNode(target, availW, availH, false, false, rootRTL)
	return w, h
}

func (v *View) onFit(s *engine.Surface) bool {
	if v == nil || v.detached.Load() || s == nil {
		return false
	}
	_, maxW := s.FitWidths()
	w, h := v.MeasureFitContent(float32(maxW), 0)
	if w <= 0 && h <= 0 {
		return false
	}
	s.ReportContentSize(float64(w), float64(h))
	return true
}

// Flyout hosts an independent secondary ui.View inside an OS-native etch.Window flyout
// with automatic FitContent measurement wired through engine.Callbacks.OnFit.
type Flyout struct {
	Window *etch.Window
	View   *View
}

// NewFlyout creates an OS flyout hosting a retained ui.View and wires View as opts.Content.
func NewFlyout(rt *engine.Runtime, opts etch.FlyoutOptions, root func(*Ctx), viewOpts ViewOptions) *Flyout {
	v := NewView(rt, root, viewOpts)
	opts.Content = v.Content()
	w := etch.NewFlyout(opts)
	return &Flyout{Window: w, View: v}
}

// Show displays the flyout window (triggering OnFit sizing when FitContent is enabled).
func (f *Flyout) Show() {
	if f != nil && f.Window != nil {
		f.Window.Show()
	}
}

// Hide hides the flyout window without unmounting its View.
func (f *Flyout) Hide() {
	if f != nil && f.Window != nil {
		f.Window.Hide()
	}
}

// SetAnchor repositions the flyout relative to a new parent DIP anchor rectangle.
func (f *Flyout) SetAnchor(anchor etch.Rectangle) {
	if f != nil && f.Window != nil {
		f.Window.SetAnchor(anchor)
	}
}

// Close detaches the View and closes the underlying flyout window.
func (f *Flyout) Close() {
	if f == nil {
		return
	}
	if f.View != nil {
		f.View.Detach()
	}
	if f.Window != nil {
		f.Window.Close()
	}
}
