package ui

import (
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
	"math"
	"slices"
)

var fileListFormats = []transfer.Format{transfer.FileList}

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
	armed          bool
	routerCaptured bool
	sourceID       NodeID
	startX         float64
	startY         float64
	downEv         input.SurfaceEvent
}

type activeDragSession struct {
	seq         uint64
	state       DragState
	sourceID    NodeID
	hoverTarget NodeID
	formats     []transfer.Format
	onEnd       func(transfer.Result)
}

func (v *View) setNodeDragSource(id NodeID, ds DragSource) {
	in := v.allocNodeInteract(id)
	v.allocDragSourceSlot(in, ds)
	in.hasDragSource = ds.OnDragStart != nil
}

func (v *View) setNodeDropTarget(id NodeID, dt DropTarget) {
	in := v.allocNodeInteract(id)
	prevDrop := in.hasDropTarget
	v.allocDropTargetSlot(in, dt)
	wantDrop := dt.OnDragOver != nil || dt.OnDrop != nil || dt.OnDragEnter != nil || dt.OnDragLeave != nil || len(dt.AcceptFormats) > 0
	in.hasDropTarget = wantDrop
	if wantDrop != prevDrop {
		if wantDrop {
			v.dropTargetNodes = append(v.dropTargetNodes, id)
		} else {
			removeNodeIDFromSlice(&v.dropTargetNodes, id)
		}
		v.dropFormatsDirty = true
	} else if wantDrop {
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

func (v *View) armPendingDrag(hitID NodeID, ev input.SurfaceEvent) {
	v.clearPendingDrag()
	if ev.Button != 0 || hitID == 0 {
		return
	}
	for cur := hitID; cur != 0 && int(cur) < v.nodes.len() && v.nodes.at(int(cur)).isAlive(); cur = v.nodes.at(int(cur)).parent {
		if in := v.nodeInteractIf(cur); in != nil && in.hasDragSource {
			if ds := in.dragSourceAt(v); ds != nil && ds.OnDragStart != nil {
				routerCaptured := false
				if v.surf != nil && v.surf.Router() != nil && v.surf.Router().Captured() == 0 {
					v.surf.Router().SetCapture(uint64(cur))
					routerCaptured = true
				}
				v.pendingDrag = pendingDragReq{
					armed:          true,
					routerCaptured: routerCaptured,
					sourceID:       cur,
					startX:         ev.X,
					startY:         ev.Y,
					downEv:         ev,
				}
				return
			}
		}
		if v.isPortalNode(cur) {
			if in := v.nodeInteractIf(cur); in != nil {
				if po := in.portalAt(v); po != nil && po.Modal {
					break
				}
			}
		}
	}
}

func (v *View) clearPendingDrag() {
	if v.pendingDrag.routerCaptured && !v.activeDrag.state.Active && v.capturedNode == 0 && v.surf != nil && v.surf.Router() != nil {
		if v.surf.Router().Captured() == uint64(v.pendingDrag.sourceID) {
			v.surf.Router().ReleaseCapture()
		}
	}
	v.pendingDrag = pendingDragReq{}
}

func (v *View) maybeStartDragOnMove(ev input.SurfaceEvent) bool {
	if !v.pendingDrag.armed || v.activeDrag.state.Active {
		return false
	}
	srcID := v.pendingDrag.sourceID
	if !v.isNodeVisibleInTree(srcID) || v.isNodeInExitingPresence(srcID) {
		v.clearPendingDrag()
		return false
	}
	in := v.nodeInteractIf(srcID)
	ds := in.dragSourceAt(v)
	if in == nil || !in.hasDragSource || ds == nil || ds.OnDragStart == nil {
		v.clearPendingDrag()
		return false
	}
	thresh := float64(ds.Threshold)
	if thresh <= 0 {
		thresh = input.TouchSlop
	}
	if math.Hypot(ev.X-v.pendingDrag.startX, ev.Y-v.pendingDrag.startY) < thresh {
		return false
	}

	ie, slot := v.borrowInputEvent()
	v.fillInputEventBase(ie, v.pendingDrag.downEv, srcID)
	ie.Phase = PhaseTarget
	ie.currentID = srcID
	ie.Current = v.nodes.at(int(srcID)).key
	ie.LocalX, ie.LocalY = v.nodeLocalCoords(srcID, float32(v.pendingDrag.startX), float32(v.pendingDrag.startY))

	v.pendingDrag = pendingDragReq{}
	payload, ok := ds.OnDragStart(ie)
	v.releaseInputEvent(slot)
	if !ok {
		if v.surf != nil && v.surf.Router() != nil && v.surf.Router().Captured() == uint64(srcID) && v.capturedNode != srcID {
			v.surf.Router().ReleaseCapture()
		}
		return false
	}

	fmts := payload.Data.Formats()
	if payload.Operations == 0 {
		payload.Operations = transfer.Copy
	}
	v.dragSeq++
	seq := v.dragSeq
	v.activeDrag = activeDragSession{
		seq: seq,
		state: DragState{
			Active:    true,
			SourceKey: nodeKeySafe(v, srcID),
			WindowX:   float32(ev.X),
			WindowY:   float32(ev.Y),
			Payload:   payload,
		},
		sourceID: srcID,
		formats:  fmts,
		onEnd:    ds.OnDragEnd,
	}

	v.capturedNode = srcID
	if v.surf != nil && v.surf.Router() != nil {
		v.surf.Router().SetCapture(uint64(srcID))
	}

	if payload.Native && v.surf != nil {
		v.surf.StartDataDrag(input.DragRequest{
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
				if v.activeDrag.state.Active && v.activeDrag.seq == seq {
					v.finishActiveDrag(res, false)
				}
			},
		})
		return true
	}

	// Evaluate same-frame DropTarget enter + over immediately so there is zero 1-frame lag.
	v.updateInternalDragOver(ev)
	return true
}

func (v *View) fillInternalDragEvent(target NodeID, wx, wy float32) *DragEvent {
	lx, ly := v.nodeLocalCoords(target, wx, wy)
	p := &v.activeDrag.state.Payload
	v.dragEventScratch = DragEvent{
		LocalX:  lx,
		LocalY:  ly,
		WindowX: wx,
		WindowY: wy,
		Data:    p.Data,
		Local:   p.Local,
		Formats: v.activeDrag.formats,
		Allowed: p.Operations.Allowed(),
	}
	return &v.dragEventScratch
}

func (v *View) findMatchingDropTarget(wx, wy float32, formats []transfer.Format, isLocal bool) NodeID {
	if v.surf == nil {
		return 0
	}
	idx := v.surf.Hit()
	if idx == nil {
		return 0
	}
	plan := v.surf.Scene().LastPlan()
	hits := idx.HitTestAll(v.layoutHitScratch[:0], plan, v.surf.DIPViewport(), wx, wy)
	if r := v.surf.Router(); r != nil && r.ModalDepth() > 0 {
		hits = r.FilterHits(hits, plan)
	}
	v.layoutHitScratch = hits
	topModal := v.topModalPortal()
	for i := range hits {
		if target := v.matchDropChain(NodeID(hits[i].NodeID), formats, isLocal); target != 0 {
			if topModal == nil || v.isDescendantOrEqual(target, topModal.id) {
				return target
			}
		}
	}
	return 0
}

func (v *View) matchDropChain(start NodeID, offered []transfer.Format, isLocal bool) NodeID {
	for cur := start; cur != 0 && int(cur) < v.nodes.len() && v.nodes.at(int(cur)).isAlive(); cur = v.nodes.at(int(cur)).parent {
		if v.isNodeInExitingPresence(cur) {
			continue
		}
		in := v.nodeInteractIf(cur)
		if in != nil && in.hasDropTarget {
			if dt := in.dropTargetAt(v); dt != nil {
				if len(dt.AcceptFormats) == 0 {
					if isLocal || len(offered) > 0 {
						return cur
					}
				} else if _, ok := transfer.PreferredFormat(offered, dt.AcceptFormats...); ok {
					return cur
				}
			}
		}
		if v.isPortalNode(cur) && in != nil {
			if po := in.portalAt(v); po != nil && po.Modal {
				break
			}
		}
	}
	return 0
}

func (v *View) updateInternalDragOver(ev input.SurfaceEvent) {
	if !v.activeDrag.state.Active || v.activeDrag.state.Payload.Native {
		return
	}
	wx, wy := float32(ev.X), float32(ev.Y)
	v.activeDrag.state.WindowX = wx
	v.activeDrag.state.WindowY = wy

	nextTarget := v.findMatchingDropTarget(wx, wy, v.activeDrag.formats, v.activeDrag.state.Payload.Local != nil)
	prevTarget := v.activeDrag.hoverTarget
	var de *DragEvent
	if nextTarget != 0 {
		de = v.fillInternalDragEvent(nextTarget, wx, wy)
	}
	if prevTarget != nextTarget {
		if prevTarget != 0 {
			if dt := v.nodeInteractIf(prevTarget).dropTargetAt(v); dt != nil && dt.OnDragLeave != nil {
				dt.OnDragLeave()
			}
		}
		v.activeDrag.hoverTarget = nextTarget
		if nextTarget != 0 {
			if dt := v.nodeInteractIf(nextTarget).dropTargetAt(v); dt != nil && dt.OnDragEnter != nil {
				dt.OnDragEnter(de)
			}
		}
	}

	eff := transfer.None
	if nextTarget != 0 {
		if dt := v.nodeInteractIf(nextTarget).dropTargetAt(v); dt != nil {
			if dt.OnDragOver != nil {
				eff = dt.OnDragOver(de)
			} else if dt.OnDrop != nil {
				eff = de.Allowed
			}
		}
	}
	v.activeDrag.state.Effect = eff
}

func (v *View) dropInternalDrag(ev input.SurfaceEvent) {
	if !v.activeDrag.state.Active {
		return
	}
	wx, wy := float32(ev.X), float32(ev.Y)
	if wx != v.activeDrag.state.WindowX || wy != v.activeDrag.state.WindowY {
		v.updateInternalDragOver(ev)
	} else {
		nextTarget := v.findMatchingDropTarget(wx, wy, v.activeDrag.formats, v.activeDrag.state.Payload.Local != nil)
		if nextTarget != v.activeDrag.hoverTarget {
			v.updateInternalDragOver(ev)
		}
	}

	target := v.activeDrag.hoverTarget
	eff := transfer.None
	if target != 0 {
		if dt := v.nodeInteractIf(target).dropTargetAt(v); dt != nil {
			overEff := v.activeDrag.state.Effect
			if dt.OnDragOver != nil && overEff == transfer.None {
				if dt.OnDragLeave != nil {
					dt.OnDragLeave()
				}
			} else {
				de := v.fillInternalDragEvent(target, wx, wy)
				de.Effect = overEff
				accepted := true
				if dt.OnDrop != nil {
					accepted = dt.OnDrop(de)
				}
				if accepted {
					eff = de.Effect
					if eff == transfer.None {
						eff = de.Allowed
					}
				} else if dt.OnDragLeave != nil {
					dt.OnDragLeave()
				}
			}
		}
	}
	v.finishActiveDrag(transfer.Result{Operation: eff}, false)
}

func (v *View) cancelActiveDrag(escaped bool) {
	v.clearPendingDrag()
	if !v.activeDrag.state.Active {
		return
	}
	if v.activeDrag.state.Payload.Native && v.surf != nil {
		v.surf.CancelDataDrag()
	}
	v.finishActiveDrag(transfer.Result{Operation: transfer.None, Canceled: true, Escaped: escaped}, false)
}

func (v *View) finishActiveDrag(res transfer.Result, skipLeave bool) {
	if !v.activeDrag.state.Active {
		return
	}
	if !skipLeave && res.Canceled && v.activeDrag.hoverTarget != 0 {
		if dt := v.nodeInteractIf(v.activeDrag.hoverTarget).dropTargetAt(v); dt != nil && dt.OnDragLeave != nil {
			dt.OnDragLeave()
		}
	}
	onEnd := v.activeDrag.onEnd
	v.activeDrag = activeDragSession{}
	v.dragEventScratch = DragEvent{}
	v.capturedNode = 0
	if v.surf != nil && v.surf.Router() != nil {
		v.surf.Router().ReleaseCapture()
	}
	if onEnd != nil {
		onEnd(res)
	}
}

func (v *View) onNodeRemovedDrag(id NodeID) {
	if v.pendingDrag.armed && v.pendingDrag.sourceID == id {
		v.clearPendingDrag()
	}
	if v.activeDrag.state.Active {
		if v.activeDrag.sourceID == id {
			v.cancelActiveDrag(false)
		} else if v.activeDrag.hoverTarget == id {
			v.activeDrag.hoverTarget = 0
			v.activeDrag.state.Effect = transfer.None
		}
	}
	if v.osDropTarget == id {
		v.osDropTarget = 0
	}
}

func (v *View) handleExternalDragEvent(ev input.SurfaceEvent) input.EventOutcome {
	wx, wy := float32(ev.X), float32(ev.Y)
	switch ev.Kind {
	case input.DataDragLeave, input.FileDragLeave:
		if v.osDropTarget != 0 {
			if dt := v.nodeInteractIf(v.osDropTarget).dropTargetAt(v); dt != nil && dt.OnDragLeave != nil {
				dt.OnDragLeave()
			}
			v.osDropTarget = 0
			return input.OutcomeHandled
		}
		return input.OutcomeIgnored

	case input.DataDragOver, input.DataDrop:
		if ev.Drag == nil {
			return input.OutcomeIgnored
		}
		formats := ev.Drag.Formats
		if len(formats) == 0 {
			formats = ev.Drag.Offer.Formats
		}
		if ev.Drag.HasFiles && len(formats) == 0 {
			formats = fileListFormats
		}
		target := v.findMatchingDropTarget(wx, wy, formats, ev.Drag.Local != nil)
		if target == 0 {
			if v.osDropTarget != 0 {
				if dt := v.nodeInteractIf(v.osDropTarget).dropTargetAt(v); dt != nil && dt.OnDragLeave != nil {
					dt.OnDragLeave()
				}
				v.osDropTarget = 0
			}
			if ev.Kind == input.DataDrop {
				ev.Drag.Operation = transfer.None
				ev.Drag.Resolved = true
			}
			return input.OutcomeIgnored
		}
		dt := v.nodeInteractIf(target).dropTargetAt(v)
		if dt == nil {
			return input.OutcomeIgnored
		}
		de := v.fillExternalDragEvent(target, wx, wy, ev.Drag, formats, ev.Files)
		if ev.Kind == input.DataDragOver && target != v.osDropTarget {
			if v.osDropTarget != 0 {
				if prev := v.nodeInteractIf(v.osDropTarget).dropTargetAt(v); prev != nil && prev.OnDragLeave != nil {
					prev.OnDragLeave()
				}
			}
			v.osDropTarget = target
			if dt.OnDragEnter != nil {
				dt.OnDragEnter(de)
			}
		}
		if ev.Kind == input.DataDragOver {
			eff := de.Allowed
			if dt.OnDragOver != nil {
				eff = dt.OnDragOver(de)
			}
			ev.Drag.Operation = eff
			ev.Drag.Resolved = true
			return input.OutcomeHandled
		}
		v.osDropTarget = 0
		eff := de.Allowed
		if dt.OnDragOver != nil {
			eff = dt.OnDragOver(de)
			if eff == transfer.None {
				if dt.OnDragLeave != nil {
					dt.OnDragLeave()
				}
				ev.Drag.Operation = transfer.None
				ev.Drag.Resolved = true
				return input.OutcomeHandled
			}
		}
		de.Effect = eff
		accepted := true
		if dt.OnDrop != nil {
			accepted = dt.OnDrop(de)
		}
		if accepted {
			ev.Drag.Operation = de.Effect
			if ev.Drag.Operation == transfer.None {
				ev.Drag.Operation = de.Allowed
			}
		} else {
			if dt.OnDragLeave != nil {
				dt.OnDragLeave()
			}
			ev.Drag.Operation = transfer.None
		}
		ev.Drag.Resolved = true
		return input.OutcomeHandled

	case input.FileDragOver, input.FileDrop:
		formats := fileListFormats
		target := v.findMatchingDropTarget(wx, wy, formats, false)
		if target == 0 {
			if v.osDropTarget != 0 {
				if prev := v.nodeInteractIf(v.osDropTarget).dropTargetAt(v); prev != nil && prev.OnDragLeave != nil {
					prev.OnDragLeave()
				}
				v.osDropTarget = 0
			}
			return input.OutcomeIgnored
		}
		dt := v.nodeInteractIf(target).dropTargetAt(v)
		if dt == nil {
			return input.OutcomeIgnored
		}
		de := v.fillExternalDragEvent(target, wx, wy, nil, formats, ev.Files)
		if ev.Kind == input.FileDragOver && target != v.osDropTarget {
			if v.osDropTarget != 0 {
				if prev := v.nodeInteractIf(v.osDropTarget).dropTargetAt(v); prev != nil && prev.OnDragLeave != nil {
					prev.OnDragLeave()
				}
			}
			v.osDropTarget = target
			if dt.OnDragEnter != nil {
				dt.OnDragEnter(de)
			}
		}
		if ev.Kind == input.FileDragOver {
			eff := transfer.Copy
			if dt.OnDragOver != nil {
				eff = dt.OnDragOver(de)
			}
			if eff != transfer.None {
				return input.OutcomeHandled
			}
			return input.OutcomeIgnored
		}
		v.osDropTarget = 0
		eff := transfer.Copy
		if dt.OnDragOver != nil {
			eff = dt.OnDragOver(de)
			if eff == transfer.None {
				if dt.OnDragLeave != nil {
					dt.OnDragLeave()
				}
				return input.OutcomeIgnored
			}
		}
		de.Effect = eff
		if dt.OnDrop != nil && dt.OnDrop(de) {
			return input.OutcomeHandled
		}
		if dt.OnDragLeave != nil {
			dt.OnDragLeave()
		}
		return input.OutcomeIgnored
	}
	return input.OutcomeIgnored
}

func (v *View) fillExternalDragEvent(target NodeID, wx, wy float32, d *input.DataDragEvent, formats []transfer.Format, files []string) *DragEvent {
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
	v.dragEventScratch = de
	return &v.dragEventScratch
}

func (v *View) syncDropFormats() {
	if !v.dropFormatsDirty || v.surf == nil {
		return
	}
	v.dropFormatsDirty = false
	fmts := v.dropFormatsScratch[:0]
	if len(v.dropTargetNodes) > 0 {
		for _, id := range v.dropTargetNodes {
			in := v.nodeInteractIf(id)
			if in == nil || !in.hasDropTarget || !v.isNodeVisibleInTree(id) || v.isNodeInExitingPresence(id) {
				continue
			}
			if dt := in.dropTargetAt(v); dt != nil {
				for _, f := range dt.AcceptFormats {
					if !slices.Contains(fmts, f) {
						fmts = append(fmts, f)
					}
				}
			}
		}
	}
	v.dropFormatsScratch = fmts
	if !slices.Equal(v.lastDropFormats, fmts) {
		v.lastDropFormats = append(v.lastDropFormats[:0], fmts...)
		v.surf.SetDropFormats(v.lastDropFormats)
	}
}
