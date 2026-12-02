package ui

import (
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/transfer"
)

// DragPayload carries in-app (Local) and cross-app serialized (Data) representations
// produced synchronously when a DragSource crosses its threshold.
type DragPayload struct {
	Data       transfer.Data
	Local      any
	Operations transfer.Operation
	Preview    []byte // premultiplied BGRA, 1 pixel per DIP (used when Native is true)
	PreviewW   int
	PreviewH   int
	HotX       int
	HotY       int
	Native     bool
}

// DragEvent delivers active drag/drop payload negotiation to DropTarget callbacks.
// The pointer passed to callbacks is stack-allocated for the callback duration only.
type DragEvent struct {
	LocalX  float32
	LocalY  float32
	WindowX float32
	WindowY float32
	Data    transfer.Data
	Local   any
	Formats []transfer.Format
	Files   []string
	Allowed transfer.Operation
	Effect  transfer.Operation
}

// HasFormat reports whether fmt is offered by the drag payload or files list.
func (e *DragEvent) HasFormat(fmt transfer.Format) bool {
	if e == nil {
		return false
	}
	for _, f := range e.Formats {
		if f == fmt {
			return true
		}
	}
	return false
}

// Preferred selects the highest-priority format accepted by both caller preference and drag payload.
func (e *DragEvent) Preferred(formats ...transfer.Format) (transfer.Format, bool) {
	if e == nil {
		return "", false
	}
	return transfer.PreferredFormat(e.Formats, formats...)
}

// DragSource makes a node draggable once pointer movement exceeds Threshold DIPs
// (defaulting to geom.TouchSlop).
type DragSource struct {
	Threshold   float32
	OnDragStart func(*InputEvent) (DragPayload, bool)
	OnDragEnd   func(transfer.Result)
}

// DropTarget accepts compatible drags over a node using multi-type format negotiation.
type DropTarget struct {
	AcceptFormats []transfer.Format
	OnDragEnter   func(*DragEvent)
	OnDragOver    func(*DragEvent) transfer.Operation
	OnDragLeave   func()
	OnDrop        func(*DragEvent) bool
}

// DragState describes an active in-progress drag observable during build or input handlers.
type DragState struct {
	Active    bool
	SourceKey NodeKey
	WindowX   float32
	WindowY   float32
	Payload   DragPayload
	Effect    transfer.Operation
}

type pendingDragReq struct {
	armed    bool
	sourceID NodeID
	startX   float64
	startY   float64
	downEv   geom.SurfaceEvent
}

type activeDragSession struct {
	state       DragState
	sourceID    NodeID
	hoverTarget NodeID
	formats     []transfer.Format
	onEnd       func(transfer.Result)
}

func (v *View) setNodeDragSource(id NodeID, ds DragSource) {
	in := v.allocNodeInteract(id)
	in.dragSource = ds
	in.hasDragSource = ds.OnDragStart != nil
}

func (v *View) setNodeDropTarget(id NodeID, dt DropTarget) {
	in := v.allocNodeInteract(id)
	in.dropTarget = dt
	in.hasDropTarget = dt.OnDragOver != nil || dt.OnDrop != nil || dt.OnDragEnter != nil || dt.OnDragLeave != nil || len(dt.AcceptFormats) > 0
	if in.hasDropTarget {
		v.dropFormatsDirty = true
	}
}

// ActiveDrag returns the active drag session if one is currently in progress.
func (c *Ctx) ActiveDrag() (DragState, bool) {
	if c == nil || c.v == nil {
		return DragState{}, false
	}
	return c.v.ActiveDrag()
}

// ActiveDrag returns the active drag session if one is currently in progress.
func (v *View) ActiveDrag() (DragState, bool) {
	if v == nil || !v.activeDrag.state.Active {
		return DragState{}, false
	}
	return v.activeDrag.state, true
}

func (v *View) armPendingDrag(hitID NodeID, ev geom.SurfaceEvent) {
	v.pendingDrag = pendingDragReq{}
	if ev.Button != 0 || hitID == 0 {
		return
	}
	for cur := hitID; cur != 0 && int(cur) < len(v.nodes) && v.nodes[cur].isAlive(); cur = v.nodes[cur].parent {
		if in := v.nodeInteractIf(cur); in != nil && in.hasDragSource && in.dragSource.OnDragStart != nil {
			v.pendingDrag = pendingDragReq{
				armed:    true,
				sourceID: cur,
				startX:   ev.X,
				startY:   ev.Y,
				downEv:   ev,
			}
			return
		}
	}
}

func (v *View) maybeStartDragOnMove(ev geom.SurfaceEvent) bool {
	if !v.pendingDrag.armed || v.activeDrag.state.Active {
		return false
	}
	srcID := v.pendingDrag.sourceID
	if !v.isNodeVisibleInTree(srcID) {
		v.pendingDrag = pendingDragReq{}
		return false
	}
	in := v.nodeInteractIf(srcID)
	if in == nil || !in.hasDragSource || in.dragSource.OnDragStart == nil {
		v.pendingDrag = pendingDragReq{}
		return false
	}
	thresh := float64(in.dragSource.Threshold)
	if thresh <= 0 {
		thresh = geom.TouchSlop
	}
	if math.Hypot(ev.X-v.pendingDrag.startX, ev.Y-v.pendingDrag.startY) < thresh {
		return false
	}

	var ie InputEvent
	v.fillInputEventBase(&ie, v.pendingDrag.downEv, srcID)
	ie.Phase = PhaseTarget
	ie.currentID = srcID
	ie.Current = v.nodes[srcID].key
	ie.LocalX, ie.LocalY = v.nodeLocalCoords(srcID, float32(v.pendingDrag.startX), float32(v.pendingDrag.startY))

	v.pendingDrag = pendingDragReq{}
	payload, ok := in.dragSource.OnDragStart(&ie)
	if !ok {
		return false
	}

	fmts := payload.Data.Formats()
	if payload.Operations == 0 {
		payload.Operations = transfer.Copy
	}
	v.activeDrag = activeDragSession{
		state: DragState{
			Active:    true,
			SourceKey: nodeKeySafe(v, srcID),
			WindowX:   float32(ev.X),
			WindowY:   float32(ev.Y),
			Payload:   payload,
		},
		sourceID: srcID,
		formats:  fmts,
		onEnd:    in.dragSource.OnDragEnd,
	}

	v.capturedNode = srcID
	if v.surf != nil && v.surf.Router() != nil {
		v.surf.Router().SetCapture(uint64(srcID))
	}

	if payload.Native && v.surf != nil {
		v.surf.StartDataDrag(geom.DragRequest{
			Data:       payload.Data,
			Operations: payload.Operations,
			X:          ev.X,
			Y:          ev.Y,
			Preview:    payload.Preview,
			Width:      payload.PreviewW,
			Height:     payload.PreviewH,
			HotX:       payload.HotX,
			HotY:       payload.HotY,
			Done: func(res transfer.Result) {
				v.finishActiveDrag(res, false)
			},
		})
		return true
	}

	// Evaluate same-frame DropTarget enter + over immediately so there is zero 1-frame lag.
	v.updateInternalDragOver(ev)
	return true
}

func (v *View) buildInternalDragEvent(target NodeID, wx, wy float32) DragEvent {
	lx, ly := v.nodeLocalCoords(target, wx, wy)
	p := &v.activeDrag.state.Payload
	return DragEvent{
		LocalX:  lx,
		LocalY:  ly,
		WindowX: wx,
		WindowY: wy,
		Data:    p.Data,
		Local:   p.Local,
		Formats: v.activeDrag.formats,
		Allowed: p.Operations.Allowed(),
	}
}

func (v *View) findMatchingDropTarget(wx, wy float32, formats []transfer.Format, isLocal bool) NodeID {
	if v.surf == nil {
		return 0
	}
	idx := v.surf.Hit()
	if idx == nil {
		return 0
	}
	hits := idx.HitTestScroll(v.layoutHitScratch[:0], v.surf.Scene().LastPlan(), v.surf.DIPViewport(), wx, wy)
	v.layoutHitScratch = hits
	if r := v.surf.Router(); r != nil && r.ModalDepth() > 0 {
		// Filter out hits blocked behind active modal if router has modal stack.
		plan := v.surf.Scene().LastPlan()
		for i := range hits {
			if target := v.matchDropChain(NodeID(hits[i].NodeID), formats, isLocal); target != 0 {
				if v.regionAllowedByModal(hits[i], r, plan) {
					return target
				}
			}
		}
		return 0
	}
	for i := range hits {
		if target := v.matchDropChain(NodeID(hits[i].NodeID), formats, isLocal); target != 0 {
			return target
		}
	}
	return 0
}

func (v *View) regionAllowedByModal(reg hit.Region, r *hit.Router, plan *scene.FramePlan) bool {
	if top := v.topModalPortal(); top != nil {
		return v.isDescendantOrEqual(NodeID(reg.NodeID), top.id)
	}
	return true
}

func (v *View) matchDropChain(start NodeID, offered []transfer.Format, isLocal bool) NodeID {
	for cur := start; cur != 0 && int(cur) < len(v.nodes) && v.nodes[cur].isAlive(); cur = v.nodes[cur].parent {
		in := v.nodeInteractIf(cur)
		if in == nil || !in.hasDropTarget {
			continue
		}
		if len(in.dropTarget.AcceptFormats) == 0 {
			if isLocal || len(offered) > 0 {
				return cur
			}
			continue
		}
		if _, ok := transfer.PreferredFormat(offered, in.dropTarget.AcceptFormats...); ok {
			return cur
		}
	}
	return 0
}

func (v *View) updateInternalDragOver(ev geom.SurfaceEvent) {
	if !v.activeDrag.state.Active || v.activeDrag.state.Payload.Native {
		return
	}
	wx, wy := float32(ev.X), float32(ev.Y)
	v.activeDrag.state.WindowX = wx
	v.activeDrag.state.WindowY = wy

	nextTarget := v.findMatchingDropTarget(wx, wy, v.activeDrag.formats, v.activeDrag.state.Payload.Local != nil)
	prevTarget := v.activeDrag.hoverTarget
	if prevTarget != nextTarget {
		if prevTarget != 0 {
			if in := v.nodeInteractIf(prevTarget); in != nil && in.hasDropTarget && in.dropTarget.OnDragLeave != nil {
				in.dropTarget.OnDragLeave()
			}
		}
		v.activeDrag.hoverTarget = nextTarget
		if nextTarget != 0 {
			if in := v.nodeInteractIf(nextTarget); in != nil && in.hasDropTarget && in.dropTarget.OnDragEnter != nil {
				de := v.buildInternalDragEvent(nextTarget, wx, wy)
				in.dropTarget.OnDragEnter(&de)
			}
		}
	}

	eff := transfer.None
	if nextTarget != 0 {
		if in := v.nodeInteractIf(nextTarget); in != nil && in.hasDropTarget {
			de := v.buildInternalDragEvent(nextTarget, wx, wy)
			if in.dropTarget.OnDragOver != nil {
				eff = in.dropTarget.OnDragOver(&de)
			} else if in.dropTarget.OnDrop != nil {
				eff = de.Allowed
			}
		}
	}
	v.activeDrag.state.Effect = eff
}

func (v *View) dropInternalDrag(ev geom.SurfaceEvent) {
	if !v.activeDrag.state.Active {
		return
	}
	wx, wy := float32(ev.X), float32(ev.Y)
	if wx != v.activeDrag.state.WindowX || wy != v.activeDrag.state.WindowY {
		v.updateInternalDragOver(ev)
	}

	target := v.activeDrag.hoverTarget
	eff := transfer.None
	if target != 0 {
		if in := v.nodeInteractIf(target); in != nil && in.hasDropTarget {
			de := v.buildInternalDragEvent(target, wx, wy)
			de.Effect = v.activeDrag.state.Effect
			accepted := true
			if in.dropTarget.OnDrop != nil {
				accepted = in.dropTarget.OnDrop(&de)
			}
			if accepted {
				eff = de.Effect
				if eff == transfer.None {
					eff = de.Allowed
				}
			} else if in.dropTarget.OnDragLeave != nil {
				in.dropTarget.OnDragLeave()
			}
		}
	}
	v.finishActiveDrag(transfer.Result{Operation: eff}, false)
}

func (v *View) cancelActiveDrag(escaped bool) {
	v.pendingDrag = pendingDragReq{}
	if !v.activeDrag.state.Active {
		return
	}
	if v.activeDrag.state.Payload.Native && v.surf != nil {
		v.surf.CancelDataDrag()
	}
	v.finishActiveDrag(transfer.Result{Operation: transfer.None, Canceled: true, Escaped: escaped}, true)
}

func (v *View) finishActiveDrag(res transfer.Result, skipLeave bool) {
	if !v.activeDrag.state.Active {
		return
	}
	if !skipLeave && res.Canceled && v.activeDrag.hoverTarget != 0 {
		if in := v.nodeInteractIf(v.activeDrag.hoverTarget); in != nil && in.hasDropTarget && in.dropTarget.OnDragLeave != nil {
			in.dropTarget.OnDragLeave()
		}
	}
	srcID := v.activeDrag.sourceID
	onEnd := v.activeDrag.onEnd
	v.activeDrag = activeDragSession{}
	v.capturedNode = 0
	if v.surf != nil && v.surf.Router() != nil {
		v.surf.Router().ReleaseCapture()
	}
	if onEnd != nil && (srcID == 0 || (int(srcID) < len(v.nodes) && v.nodes[srcID].isAlive())) {
		onEnd(res)
	}
}

func (v *View) onNodeRemovedDrag(id NodeID) {
	if v.pendingDrag.armed && v.pendingDrag.sourceID == id {
		v.pendingDrag = pendingDragReq{}
	}
	if v.activeDrag.state.Active {
		if v.activeDrag.sourceID == id {
			v.cancelActiveDrag(true)
		} else if v.activeDrag.hoverTarget == id {
			v.activeDrag.hoverTarget = 0
		}
	}
	if v.osDropTarget == id {
		v.osDropTarget = 0
	}
}

func (v *View) handleExternalDragEvent(ev geom.SurfaceEvent) geom.EventOutcome {
	wx, wy := float32(ev.X), float32(ev.Y)
	switch ev.Kind {
	case geom.DataDragLeave, geom.FileDragLeave:
		if v.osDropTarget != 0 {
			if in := v.nodeInteractIf(v.osDropTarget); in != nil && in.hasDropTarget && in.dropTarget.OnDragLeave != nil {
				in.dropTarget.OnDragLeave()
			}
			v.osDropTarget = 0
			return geom.OutcomeHandled
		}
		return geom.OutcomeIgnored

	case geom.DataDragOver, geom.DataDrop:
		if ev.Drag == nil {
			return geom.OutcomeIgnored
		}
		formats := ev.Drag.Formats
		if len(formats) == 0 {
			formats = ev.Drag.Offer.Formats
		}
		if ev.Drag.HasFiles && len(formats) == 0 {
			formats = []transfer.Format{transfer.FileList}
		}
		target := v.findMatchingDropTarget(wx, wy, formats, ev.Drag.Local != nil)
		if ev.Kind == geom.DataDragOver && target != v.osDropTarget {
			if v.osDropTarget != 0 {
				if in := v.nodeInteractIf(v.osDropTarget); in != nil && in.hasDropTarget && in.dropTarget.OnDragLeave != nil {
					in.dropTarget.OnDragLeave()
				}
			}
			v.osDropTarget = target
			if target != 0 {
				if in := v.nodeInteractIf(target); in != nil && in.hasDropTarget && in.dropTarget.OnDragEnter != nil {
					de := v.buildExternalDragEvent(target, wx, wy, ev.Drag, formats, ev.Files)
					in.dropTarget.OnDragEnter(&de)
				}
			}
		}
		if target == 0 {
			if ev.Kind == geom.DataDrop {
				v.osDropTarget = 0
			}
			return geom.OutcomeIgnored
		}
		in := v.nodeInteractIf(target)
		de := v.buildExternalDragEvent(target, wx, wy, ev.Drag, formats, ev.Files)
		if ev.Kind == geom.DataDragOver {
			eff := de.Allowed
			if in.dropTarget.OnDragOver != nil {
				eff = in.dropTarget.OnDragOver(&de)
			}
			ev.Drag.Operation = eff
			ev.Drag.Resolved = true
			return geom.OutcomeHandled
		}
		v.osDropTarget = 0
		eff := de.Allowed
		if in.dropTarget.OnDragOver != nil {
			eff = in.dropTarget.OnDragOver(&de)
		}
		de.Effect = eff
		accepted := true
		if in.dropTarget.OnDrop != nil {
			accepted = in.dropTarget.OnDrop(&de)
		}
		if accepted {
			ev.Drag.Operation = de.Effect
			if ev.Drag.Operation == transfer.None {
				ev.Drag.Operation = de.Allowed
			}
		} else {
			ev.Drag.Operation = transfer.None
		}
		ev.Drag.Resolved = true
		return geom.OutcomeHandled

	case geom.FileDragOver, geom.FileDrop:
		formats := []transfer.Format{transfer.FileList}
		target := v.findMatchingDropTarget(wx, wy, formats, false)
		if ev.Kind == geom.FileDragOver && target != v.osDropTarget {
			if v.osDropTarget != 0 {
				if in := v.nodeInteractIf(v.osDropTarget); in != nil && in.hasDropTarget && in.dropTarget.OnDragLeave != nil {
					in.dropTarget.OnDragLeave()
				}
			}
			v.osDropTarget = target
			if target != 0 {
				if in := v.nodeInteractIf(target); in != nil && in.hasDropTarget && in.dropTarget.OnDragEnter != nil {
					de := v.buildExternalDragEvent(target, wx, wy, nil, formats, ev.Files)
					in.dropTarget.OnDragEnter(&de)
				}
			}
		}
		if target == 0 {
			if ev.Kind == geom.FileDrop {
				v.osDropTarget = 0
			}
			return geom.OutcomeIgnored
		}
		in := v.nodeInteractIf(target)
		de := v.buildExternalDragEvent(target, wx, wy, nil, formats, ev.Files)
		if ev.Kind == geom.FileDragOver {
			eff := transfer.Copy
			if in.dropTarget.OnDragOver != nil {
				eff = in.dropTarget.OnDragOver(&de)
			}
			if eff != transfer.None {
				return geom.OutcomeHandled
			}
			return geom.OutcomeIgnored
		}
		v.osDropTarget = 0
		if in.dropTarget.OnDrop != nil && in.dropTarget.OnDrop(&de) {
			return geom.OutcomeHandled
		}
		return geom.OutcomeIgnored
	}
	return geom.OutcomeIgnored
}

func (v *View) buildExternalDragEvent(target NodeID, wx, wy float32, d *geom.DataDragEvent, formats []transfer.Format, files []string) DragEvent {
	lx, ly := v.nodeLocalCoords(target, wx, wy)
	de := DragEvent{
		LocalX:  lx,
		LocalY:  ly,
		WindowX: wx,
		WindowY: wy,
		Formats: formats,
		Files:   files,
		Allowed: transfer.Copy,
	}
	if d != nil {
		de.Data = d.Data
		de.Local = d.Local
		if op := d.Offer.Operations.Allowed(); op != 0 {
			de.Allowed = op
		}
	}
	return de
}

func (v *View) syncDropFormats() {
	if !v.dropFormatsDirty || v.surf == nil {
		return
	}
	v.dropFormatsDirty = false
	fmts := v.dropFormatsScratch[:0]
	for i := 1; i < len(v.interacts); i++ {
		in := &v.interacts[i]
		if in.node == 0 || !in.hasDropTarget || !v.isNodeVisibleInTree(in.node) {
			continue
		}
		for _, f := range in.dropTarget.AcceptFormats {
			if !slices.Contains(fmts, f) {
				fmts = append(fmts, f)
			}
		}
	}
	v.dropFormatsScratch = fmts
	if !slices.Equal(v.lastDropFormats, fmts) {
		v.lastDropFormats = append(v.lastDropFormats[:0], fmts...)
		v.surf.SetDropFormats(v.lastDropFormats)
	}
}
