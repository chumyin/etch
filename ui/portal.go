package ui

import (
	"cmp"
	"math"
	"slices"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

type PortalOpts struct {
	ZOrder                                       int32
	Modal, ModalExempt                           bool
	DismissOnOutside, DismissOnEscape, FocusTrap bool
	AnchorRef                                    *Ref
	Anchor                                       AnchorOpts
	OnDismiss                                    func()
}

type portalEntry struct {
	node        NodeID
	seq         uint32
	zOrder      int32
	opts        PortalOpts
	modalActive bool
}

func Portal(c *Ctx, opts PortalOpts) Handle {
	h := Box(c).Float().Portal(opts)
	if h.id == 0 || c == nil || c.v == nil {
		return h
	}
	c.v.headers[h.id].HitFlags |= uint16(hit.FlagOpaque)
	if opts.FocusTrap {
		h = h.FocusTrap()
	}
	if opts.AnchorRef != nil {
		h = h.AnchorTo(opts.AnchorRef, opts.Anchor)
	}
	c.v.upsertPortalStack(h.id, opts)
	c.v.syncPortalStack()
	return h
}

func (v *View) upsertPortalStack(id NodeID, opts PortalOpts) {
	for i := range v.portalStack {
		if v.portalStack[i].node == id {
			v.portalStack[i].opts = opts
			v.portalStack[i].zOrder = cmp.Or(opts.ZOrder, v.portalStack[i].zOrder, 1000+int32(v.portalStack[i].seq))
			return
		}
	}
	v.portalSeq++
	v.portalStack = append(v.portalStack, portalEntry{node: id, seq: v.portalSeq, zOrder: cmp.Or(opts.ZOrder, 1000+int32(v.portalSeq)), opts: opts})
}

func (v *View) syncPortalStack() {
	if v == nil {
		return
	}
	var router *hit.Router
	if v.surf != nil {
		router = v.surf.Router()
	}
	for id, opts := range v.portals {
		if v.isPortalNode(id) {
			v.upsertPortalStack(id, opts)
		}
	}
	kept := v.portalStack[:0]
	for _, pe := range v.portalStack {
		opts, ok := v.portals[pe.node]
		if !ok || !v.isPortalNode(pe.node) {
			if pe.modalActive && router != nil {
				router.PopModal(uint64(pe.node))
			}
			continue
		}
		pe.opts = opts
		if pe.opts.ZOrder == 0 && v.headers[pe.node].ZOrder < pe.zOrder {
			v.headers[pe.node].ZOrder = pe.zOrder
		}
		if want := opts.Modal && v.isNodeVisibleInTree(pe.node); want != pe.modalActive {
			if router != nil && want {
				router.PushModal(hit.ModalScope{ID: uint64(pe.node), MinZOrder: pe.zOrder, DismissOnOut: opts.DismissOnOutside})
			} else if router != nil {
				router.PopModal(uint64(pe.node))
			}
			pe.modalActive = want
		}
		kept = append(kept, pe)
	}
	orderChanged := len(kept) != len(v.portalStack)
	if !orderChanged {
		for i := range kept {
			if kept[i].node != v.portalStack[i].node || kept[i].zOrder != v.portalStack[i].zOrder {
				orderChanged = true
				break
			}
		}
	}
	v.portalStack = kept
	slices.SortFunc(v.portalStack, func(a, b portalEntry) int {
		if a.zOrder != b.zOrder {
			return int(a.zOrder - b.zOrder)
		}
		return int(a.seq) - int(b.seq)
	})
	if v.hasEmittedOnce && orderChanged {
		for _, pe := range v.portalStack {
			if pe.node != 0 && int(pe.node) < len(v.boxes) && v.headers[pe.node].Flags&nodeFlagEmitted != 0 {
				b := &v.boxes[pe.node]
				if b.Rect[2] > 0 && b.Rect[3] > 0 {
					v.recordNodeScreenDamage(pe.node, b.Rect[2], b.Rect[3])
				}
			}
		}
	}
}

func (v *View) isPortalNode(id NodeID) bool {
	return id != 0 && v.nodeAlive(id) && v.headers[id].Flags&nodeFlagPortal != 0
}
func (v *View) isModalPortalNode(id NodeID) bool { return v.isPortalNode(id) && v.portals[id].Modal }
func (v *View) isVisiblePortal(p *portalEntry) bool {
	return v.isPortalNode(p.node) && v.isNodeVisibleInTree(p.node)
}

func (v *View) topModalPortal() *portalEntry {
	v.syncPortalStack()
	for i := len(v.portalStack) - 1; i >= 0; i-- {
		if p := &v.portalStack[i]; p.opts.Modal && v.isVisiblePortal(p) {
			return p
		}
	}
	return nil
}

func (v *View) isInModalExemptPortal(id NodeID) bool {
	v.syncPortalStack()
	return slices.ContainsFunc(v.portalStack, func(p portalEntry) bool {
		return p.opts.ModalExempt && v.isVisiblePortal(&p) && v.isDescendantOrEqual(id, p.node)
	})
}

func (v *View) dismissModalByID(id NodeID) {
	v.syncPortalStack()
	for i := len(v.portalStack) - 1; i >= 0; i-- {
		if p := v.portalStack[i]; p.node == id && p.opts.DismissOnOutside && p.opts.OnDismiss != nil {
			p.opts.OnDismiss()
			return
		}
	}
}

func (v *View) maybeDismissTopPortalOutside(ev input.SurfaceEvent, _ hit.RouterResult, target NodeID) bool {
	v.syncPortalStack()
	for i := len(v.portalStack) - 1; ev.Button == 0 && i >= 0; i-- {
		if p := &v.portalStack[i]; v.isVisiblePortal(p) {
			if target != 0 && v.isDescendantOrEqual(target, p.node) {
				if p.opts.Modal || p.opts.ModalExempt {
					return false
				}
				continue
			}
			if p.opts.DismissOnOutside && p.opts.OnDismiss != nil {
				p.opts.OnDismiss()
			}
			if p.opts.Modal {
				return true
			}
		}
	}
	return false
}

func (v *View) dismissTopPortalOnEscape() bool { return v.dismissTopPortalAboveTargetOnEscape(0) }
func (v *View) dismissTopPortalAboveTargetOnEscape(target NodeID) bool {
	v.syncPortalStack()
	for i := len(v.portalStack) - 1; i >= 0; i-- {
		if p := &v.portalStack[i]; v.isVisiblePortal(p) {
			if target != 0 && (v.isDescendantOrEqual(target, p.node) || (p.opts.AnchorRef != nil && p.opts.AnchorRef.nodeID() == target)) {
				return false
			}
			if p.opts.DismissOnEscape && p.opts.OnDismiss != nil {
				p.opts.OnDismiss()
				return true
			}
			if p.opts.Modal {
				return false
			}
		}
	}
	return false
}

func (v *View) MeasureFitContent(maxW, maxH float32) (w, h float32) {
	if v == nil || v.detached.Load() {
		return 0, 0
	}
	if !v.builtOnce && v.surf != nil {
		v.RebuildFrame()
	}
	if !v.nodeAlive(v.rootNode) {
		return 0, 0
	}
	v.layoutGen = max(v.layoutGen, 1)
	if maxW <= 0 {
		maxW = math.MaxFloat32 / 4
	}
	if maxH <= 0 {
		maxH = math.MaxFloat32 / 4
	}
	target := v.rootNode
	if fc := v.headers[v.rootNode].FirstChild; fc != 0 && v.headers[fc].NextSibling == 0 {
		target = fc
	}
	w, h, _ = v.measureNode(target, maxW, maxH, false, false, v.surf != nil && v.surf.Env().RightToLeft)
	return w, h
}

type Flyout struct {
	Window *etch.Window
	View   *View
}

func NewFlyout(surf *rt.Surface, opts etch.FlyoutOptions, root func(*Ctx), viewOpts ...ViewOptions) *Flyout {
	var vo ViewOptions
	if len(viewOpts) > 0 {
		vo = viewOpts[0]
	}
	v := NewView(surf, root, vo)
	opts.Content = v.Content()
	return &Flyout{Window: etch.NewFlyout(opts), View: v}
}
func (f *Flyout) Show() {
	if f != nil && f.Window != nil {
		f.Window.Show()
	}
}
func (f *Flyout) Hide() {
	if f != nil && f.Window != nil {
		f.Window.Hide()
	}
}
func (f *Flyout) SetAnchor(r etch.Rectangle) {
	if f != nil && f.Window != nil {
		f.Window.SetAnchor(r)
	}
}
func (f *Flyout) Close() {
	if f != nil {
		f.View.Detach()
		if f.Window != nil {
			f.Window.Close()
		}
	}
}
