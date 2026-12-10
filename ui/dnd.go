package ui

import (
	"cmp"
	"math"
	"slices"

	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

var fileListFormats = []transfer.Format{transfer.FileList}

type DragPayload struct {
	Data               transfer.Data
	Local              any
	Operations         transfer.Operation
	Preview            []byte
	PreviewW, PreviewH int
	HotX, HotY         int
	Native             bool
}

type DragEvent struct {
	LocalX, LocalY, WindowX, WindowY float32
	Data                             transfer.Data
	Local                            any
	Formats                          []transfer.Format
	Files                            []string
	Allowed, Effect                  transfer.Operation
}

func (e *DragEvent) HasFormat(fmt transfer.Format) bool {
	return e != nil && slices.Contains(e.Formats, fmt)
}
func (e *DragEvent) Preferred(formats ...transfer.Format) (transfer.Format, bool) {
	if e == nil {
		return "", false
	}
	return transfer.PreferredFormat(e.Formats, formats...)
}

type DragSource struct {
	Threshold   float32
	OnDragStart func(*InputEvent) (DragPayload, bool)
	OnDragEnd   func(transfer.Result)
}

type DropTarget struct {
	AcceptFormats []transfer.Format
	OnDragEnter   func(*DragEvent)
	OnDragOver    func(*DragEvent) transfer.Operation
	OnDragLeave   func()
	OnDrop        func(*DragEvent) bool
}

type DragState struct {
	Active           bool
	SourceKey        NodeKey
	WindowX, WindowY float32
	Payload          DragPayload
	Effect           transfer.Operation
}

type pendingDragReq struct {
	armed          bool
	sourceID       NodeID
	startX, startY float64
	downEv         input.SurfaceEvent
}

type activeDragSession struct {
	seq                   uint64
	state                 DragState
	sourceID, hoverTarget NodeID
	formats               []transfer.Format
	onEnd                 func(transfer.Result)
}

func (c *Ctx) ActiveDrag() (DragState, bool) {
	if c == nil {
		return DragState{}, false
	}
	return c.v.ActiveDrag()
}
func (v *View) ActiveDrag() (DragState, bool) {
	if v == nil || !v.activeDrag.state.Active {
		return DragState{}, false
	}
	return v.activeDrag.state, true
}
func (v *View) clearPendingDrag() { v.pendingDrag = pendingDragReq{} }

func (v *View) armPendingDrag(hitID NodeID, ev input.SurfaceEvent) {
	v.pendingDrag = pendingDragReq{}
	for cur := hitID; ev.Button == 0 && cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
		if ds, ok := v.dragSources[cur]; ok && ds.OnDragStart != nil {
			v.pendingDrag = pendingDragReq{true, cur, ev.X, ev.Y, ev}
			return
		}
		if v.isModalPortalNode(cur) {
			break
		}
	}
}

func (v *View) maybeStartDragOnMove(ev input.SurfaceEvent) bool {
	if !v.pendingDrag.armed || v.activeDrag.state.Active {
		return false
	}
	srcID := v.pendingDrag.sourceID
	ds, ok := v.dragSources[srcID]
	if !v.nodeAlive(srcID) || !ok || ds.OnDragStart == nil {
		v.clearPendingDrag()
		return false
	}
	thresh := cmp.Or(max(float64(ds.Threshold), 0), input.TouchSlop)
	if math.Hypot(ev.X-v.pendingDrag.startX, ev.Y-v.pendingDrag.startY) < thresh {
		return false
	}
	ie, slot := v.borrowInputEvent()
	v.fillInputEventBase(ie, v.pendingDrag.downEv, srcID)
	ie.Phase, ie.currentID, ie.Current = PhaseTarget, srcID, nodeKeySafe(v, srcID)
	ie.LocalX, ie.LocalY = v.nodeLocalCoords(srcID, float32(v.pendingDrag.startX), float32(v.pendingDrag.startY))
	v.pendingDrag = pendingDragReq{}
	payload, started := ds.OnDragStart(ie)
	v.releaseInputEvent(slot)
	if !started {
		return false
	}
	payload.Operations = cmp.Or(payload.Operations, transfer.Copy)
	v.dragSeq++
	seq := v.dragSeq
	v.activeDrag = activeDragSession{seq: seq, sourceID: srcID, formats: payload.Data.Formats(), onEnd: ds.OnDragEnd, state: DragState{true, nodeKeySafe(v, srcID), float32(ev.X), float32(ev.Y), payload, 0}}
	v.setCapturedNode(srcID)
	if payload.Native {
		req := input.DragRequest{
			Data: payload.Data, Operations: payload.Operations, X: ev.X, Y: ev.Y,
			Preview: payload.Preview, Width: payload.PreviewW, Height: payload.PreviewH, HotX: payload.HotX, HotY: payload.HotY,
			Done: func(res transfer.Result) {
				if v.activeDrag.state.Active && v.activeDrag.seq == seq {
					v.endActiveDrag(res, false)
				}
			},
		}
		v.eachSurface(func(s any) {
			if sd, ok := s.(interface{ StartDataDrag(input.DragRequest) }); ok {
				sd.StartDataDrag(req)
			}
		})
	} else {
		if v.surf != nil {
			v.surf.SetInternalDragActive(true)
		}
		v.stepInternalDrag(ev, false, nil)
	}
	return true
}

func (v *View) dropTargetAcceptsNode(id NodeID, formats []transfer.Format, isLocal bool, topModal *portalEntry) bool {
	if id == 0 || !v.nodeAlive(id) || v.hdr(id).Flags&nodeFlagHidden != 0 {
		return false
	}
	if topModal != nil && !v.isDescendantOrEqual(id, topModal.node) {
		return false
	}
	dt, ok := v.dropTargets[id]
	if !ok {
		return false
	}
	if _, okFmt := transfer.PreferredFormat(formats, dt.AcceptFormats...); okFmt {
		return true
	}
	return len(dt.AcceptFormats) == 0 && (isLocal || len(formats) > 0)
}

func (v *View) findMatchingDropTarget(wx, wy float32, formats []transfer.Format, isLocal bool, l1Hits []rt.DropHit) (NodeID, float32, float32) {
	topModal := v.topModalPortal()
	for _, dh := range l1Hits {
		if id := v.resolveLiveNode(dh.NodeID, dh.Gen); v.dropTargetAcceptsNode(id, formats, isLocal, topModal) {
			return id, dh.LocalX, dh.LocalY
		}
	}
	if v.surf != nil && !v.asyncL2.Load() {
		var tmp [4]rt.DropHit
		for _, dh := range v.surf.HitDropTargets(float64(wx), float64(wy), formats, isLocal, tmp[:0]) {
			if id := v.resolveLiveNode(dh.NodeID, dh.Gen); v.dropTargetAcceptsNode(id, formats, isLocal, topModal) {
				return id, dh.LocalX, dh.LocalY
			}
		}
	}
	return 0, 0, 0
}

func (v *View) callDragLeave(id NodeID) {
	if dt, ok := v.dropTargets[id]; id != 0 && ok && dt.OnDragLeave != nil {
		dt.OnDragLeave()
	}
}

func (v *View) negotiateDrop(hoverNode *NodeID, next NodeID, de *DragEvent, isDrop bool) (transfer.Operation, bool) {
	if next == 0 {
		v.callDragLeave(*hoverNode)
		*hoverNode = 0
		return transfer.None, false
	}
	dt := v.dropTargets[next]
	if !isDrop && *hoverNode != next {
		v.callDragLeave(*hoverNode)
		*hoverNode = next
		if dt.OnDragEnter != nil {
			dt.OnDragEnter(de)
		}
	}
	eff := de.Allowed
	if dt.OnDragOver != nil {
		eff = dt.OnDragOver(de)
	}
	if !isDrop {
		return eff, eff != transfer.None
	}
	*hoverNode = 0
	if de.Effect = eff; (dt.OnDragOver != nil && eff == transfer.None) || (dt.OnDrop != nil && !dt.OnDrop(de)) {
		v.callDragLeave(next)
		return transfer.None, false
	}
	if de.Effect == transfer.None {
		de.Effect = de.Allowed
	}
	return de.Effect, true
}

func (v *View) stepInternalDrag(ev input.SurfaceEvent, isDrop bool, dropHits []rt.DropHit) {
	if !v.activeDrag.state.Active || (!isDrop && v.activeDrag.state.Payload.Native) {
		return
	}
	wx, wy, p := float32(ev.X), float32(ev.Y), &v.activeDrag.state.Payload
	next, lx, ly := v.findMatchingDropTarget(wx, wy, v.activeDrag.formats, p.Local != nil, dropHits)
	if next == 0 {
		lx, ly = 0, 0
	}
	de := DragEvent{lx, ly, wx, wy, p.Data, p.Local, v.activeDrag.formats, nil, p.Operations.Allowed(), 0}
	if !isDrop || wx != v.activeDrag.state.WindowX || wy != v.activeDrag.state.WindowY || next != v.activeDrag.hoverTarget {
		v.activeDrag.state.WindowX, v.activeDrag.state.WindowY = wx, wy
		v.activeDrag.state.Effect, _ = v.negotiateDrop(&v.activeDrag.hoverTarget, next, &de, false)
	}
	if isDrop {
		eff, _ := v.negotiateDrop(&v.activeDrag.hoverTarget, v.activeDrag.hoverTarget, &de, true)
		v.endActiveDrag(transfer.Result{Operation: eff}, false)
	}
}

func (v *View) cancelActiveDrag(escaped bool) {
	v.clearPendingDrag()
	v.endActiveDrag(transfer.Result{Operation: transfer.None, Canceled: true, Escaped: escaped}, true)
}

func (v *View) endActiveDrag(res transfer.Result, cancelNative bool) {
	if !v.activeDrag.state.Active {
		return
	}
	if v.surf != nil {
		v.surf.SetInternalDragActive(false)
		v.surf.SetDragOverFeedback(0, transfer.None)
	}
	if cancelNative && v.activeDrag.state.Payload.Native {
		v.eachSurface(func(s any) {
			if cd, ok := s.(interface{ CancelDataDrag() }); ok {
				cd.CancelDataDrag()
			}
		})
	}
	if res.Canceled {
		v.callDragLeave(v.activeDrag.hoverTarget)
	}
	onEnd := v.activeDrag.onEnd
	v.activeDrag = activeDragSession{}
	v.setCapturedNode(0)
	if onEnd != nil {
		onEnd(res)
	}
}

func (v *View) handleExternalDragEvent(ev input.SurfaceEvent, dropHits []rt.DropHit) input.EventOutcome {
	if ev.Kind == input.DataDragLeave || ev.Kind == input.FileDragLeave {
		if v.surf != nil {
			v.surf.SetDragOverFeedback(0, transfer.None)
		}
		if v.osDropTarget != 0 {
			_, _ = v.negotiateDrop(&v.osDropTarget, 0, nil, false)
			v.lastSyncDragOutcome = input.OutcomeHandled
			return input.OutcomeHandled
		}
		v.lastSyncDragOutcome = input.OutcomeIgnored
		return input.OutcomeIgnored
	}
	isDrop, isData := ev.Kind == input.DataDrop || ev.Kind == input.FileDrop, ev.Kind == input.DataDragOver || ev.Kind == input.DataDrop
	formats, isLocal := fileListFormats, false
	if isData {
		if ev.Drag == nil {
			v.lastSyncDragOutcome = input.OutcomeIgnored
			return input.OutcomeIgnored
		}
		formats, isLocal = ev.Drag.Offer.Formats, ev.Drag.Local != nil || ev.Drag.Session != ""
		if len(formats) == 0 {
			formats = ev.Drag.Formats
		}
		if ev.Drag.HasFiles && len(formats) == 0 {
			formats = fileListFormats
		}
	}
	wx, wy := float32(ev.X), float32(ev.Y)
	target, lx, ly := v.findMatchingDropTarget(wx, wy, formats, isLocal, dropHits)
	if target == 0 {
		lx, ly = 0, 0
	}
	de := DragEvent{lx, ly, wx, wy, transfer.Data{}, nil, formats, ev.Files, transfer.Copy, 0}
	if isData {
		de.Data, de.Local = ev.Drag.Data, ev.Drag.Local
		if op := ev.Drag.Offer.Operations.Allowed(); op != 0 {
			de.Allowed = op
		}
	}
	eff, ok := v.negotiateDrop(&v.osDropTarget, target, &de, isDrop)
	if v.surf != nil {
		if isDrop || target == 0 {
			v.surf.SetDragOverFeedback(0, transfer.None)
		} else {
			v.surf.SetDragOverFeedback(uint64(target), eff)
		}
	}
	if isData {
		ev.Drag.Operation, ev.Drag.Resolved = eff, true
		if v.syncDragPtr != nil && !v.asyncL2.Load() {
			v.syncDragPtr.Operation = eff
			v.syncDragPtr.Resolved = true
		}
		v.lastSyncDragOutcome = input.OutcomeHandled
		return input.OutcomeHandled
	}
	if ok {
		v.lastSyncDragOutcome = input.OutcomeHandled
		return input.OutcomeHandled
	}
	v.lastSyncDragOutcome = input.OutcomeIgnored
	return input.OutcomeIgnored
}

func (v *View) syncDropFormats() {
	if v.surf == nil {
		return
	}
	var fmts []transfer.Format
	for id, dt := range v.dropTargets {
		if v.nodeAlive(id) && v.hdr(id).Flags&nodeFlagHidden == 0 {
			for _, f := range dt.AcceptFormats {
				if !slices.Contains(fmts, f) {
					fmts = append(fmts, f)
				}
			}
		}
	}
	if !slices.Equal(v.lastDropFormats, fmts) {
		v.lastDropFormats = append(v.lastDropFormats[:0], fmts...)
		fmtsCopy := append([]transfer.Format(nil), v.lastDropFormats...)
		v.eachSurface(func(s any) {
			if df, ok := s.(interface{ SetDropFormats([]transfer.Format) }); ok {
				df.SetDropFormats(fmtsCopy)
			}
		})
	}
}
