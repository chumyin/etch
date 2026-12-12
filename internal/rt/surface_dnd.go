package rt

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/rt/hit"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/sys/transfer"
)

func (s *Surface) rebuildDropTargets(targets []DropTargetDesc) {
	if len(targets) == 0 {
		if s.dropTargetByNode != nil {
			clear(s.dropTargetByNode)
		}
		return
	}
	if s.dropTargetByNode == nil {
		s.dropTargetByNode = make(map[uint64]DropTargetDesc, max(len(targets), 8))
	} else {
		clear(s.dropTargetByNode)
	}
	for _, dt := range targets {
		if dt.NodeID != 0 {
			s.dropTargetByNode[dt.NodeID] = dt
		}
	}
}

// SetInternalDragActive informs L1 whether an internal L2 pointer drag is in progress
// so PointerMove/PointerUp events carry L1-resolved DropHits without extra L2 queries.
func (s *Surface) SetInternalDragActive(active bool) {
	if s != nil {
		s.internalDragActive.Store(active)
	}
}

func dropTargetAccepts(desc DropTargetDesc, formats []transfer.Format, isLocal bool) bool {
	if len(desc.AcceptFormats) == 0 {
		return isLocal || len(formats) > 0
	}
	if len(formats) == 0 {
		return isLocal
	}
	_, ok := transfer.PreferredFormat(formats, desc.AcceptFormats...)
	return ok
}

// QueryDropTargets queries matching drop targets at (wx, wy) in front-to-back hit order.
func (s *Surface) QueryDropTargets(wx, wy float64, formats []transfer.Format, isLocal bool, dst []DropHit) []DropHit {
	return s.HitDropTargets(wx, wy, formats, isLocal, dst)
}

// HitDropTargets queries live L1 hit geometry at (wx, wy) and returns matching DropHits front-to-back.
func (s *Surface) HitDropTargets(wx, wy float64, formats []transfer.Format, isLocal bool, dst []DropHit) []DropHit {
	out := dst[:0]
	if s == nil || s.hitIdx == nil || len(s.dropTargetByNode) == 0 {
		return out
	}
	vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
	s.dropTargetHitsBuf = s.router.QueryHits(s.hitIdx, s.workScene.Transforms, s.workScene.Clips, vp, wx, wy, false, s.dropTargetHitsBuf[:0])
	for _, h := range s.dropTargetHitsBuf {
		desc, ok := s.dropTargetByNode[h.NodeID]
		if !ok {
			if h.Flags&hit.FlagOpaque != 0 && h.ZOrder > 0 {
				break
			}
			continue
		}
		if !dropTargetAccepts(desc, formats, isLocal) {
			continue
		}
		lx, ly, okL := s.hitIdx.WorldToLocal(h.NodeID, wx, wy, s.workScene.Transforms)
		if !okL {
			lx, ly = wx-h.Bounds.X, wy-h.Bounds.Y
		}
		out = append(out, DropHit{
			NodeID: h.NodeID,
			Gen:    desc.Gen,
			LocalX: float32(lx),
			LocalY: float32(ly),
		})
	}
	return out
}

func (s *Surface) handleDragEventL1(ev input.SurfaceEvent) input.EventOutcome {
	if ev.Kind == input.DataDragLeave || ev.Kind == input.FileDragLeave {
		s.pushEvent(Event{Kind: EventKindInput, Input: ev})
		return input.OutcomeHandled
	}

	var formats []transfer.Format
	var offered transfer.Offer
	isLocal := false
	if ev.Kind == input.FileDragOver || ev.Kind == input.FileDrop {
		formats = []transfer.Format{transfer.FileList, transfer.URIList}
		if ev.Drag != nil {
			offered = ev.Drag.Offer
			isLocal = ev.Drag.Local != nil || ev.Drag.Session != ""
		}
	} else if ev.Drag != nil {
		offered = ev.Drag.Offer
		formats = offered.Formats
		if len(formats) == 0 {
			formats = ev.Drag.Formats
		}
		isLocal = ev.Drag.Local != nil || ev.Drag.Session != ""
	}

	var hitsTmp [4]DropHit
	hits := s.HitDropTargets(ev.X, ev.Y, formats, isLocal, hitsTmp[:0])
	outEv := Event{Kind: EventKindInput, Input: ev}
	outEv.DropHitCount = uint8(min(len(hits), len(outEv.DropHits)))
	copy(outEv.DropHits[:], hits[:outEv.DropHitCount])

	if len(hits) > 0 {
		desc := s.dropTargetByNode[hits[0].NodeID]
		srcOps := offered.Operations.Allowed()
		op := transfer.Negotiate(srcOps, transfer.None, offered.Suggested)
		if ev.Drag != nil {
			ev.Drag.Resolved = true
			ev.Drag.Operation = op
			if len(desc.AcceptFormats) == 0 {
				ev.Drag.Formats = offered.Formats
			} else if len(offered.Formats) > 0 {
				var matched []transfer.Format
				for _, want := range desc.AcceptFormats {
					for _, have := range offered.Formats {
						if want == have {
							matched = append(matched, want)
							break
						}
					}
				}
				ev.Drag.Formats = matched
			}
		}
		s.pushEvent(outEv)
		return input.OutcomeHandled
	}

	if ev.Drag != nil {
		ev.Drag.Resolved = true
		ev.Drag.Operation = transfer.None
		ev.Drag.Formats = nil
	}
	s.pushEvent(outEv)
	return input.OutcomeIgnored
}
