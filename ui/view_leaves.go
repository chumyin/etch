package ui

import "github.com/ekesti/etch/internal/rt"

type leafKind uint8

const (
	leafText leafKind = iota + 1
	leafBgColor
	leafFgColor
	leafDraw
)

type pendingLeaf struct {
	kind leafKind
	id   NodeID
	gen  uint32
	str  string
	col  Color
}

type nodeLeafUnsub struct {
	key uint8 // 1=text, 2=bg, 3=fg
	fn  func(*View)
}

type settleCallbackEntry struct {
	scope scopeID
	fn    func()
}

func (v *View) setNodeLeafUnsub(id NodeID, key uint8, fn func(*View)) {
	if v == nil || id == 0 {
		return
	}
	list := v.nodeLeafUnsubs[id]
	for i := range list {
		if list[i].key == key {
			if list[i].fn != nil {
				list[i].fn(v)
			}
			if fn == nil {
				list = append(list[:i], list[i+1:]...)
				if len(list) == 0 {
					delete(v.nodeLeafUnsubs, id)
				} else {
					v.nodeLeafUnsubs[id] = list
				}
			} else {
				list[i].fn = fn
			}
			return
		}
	}
	if fn == nil {
		return
	}
	if v.nodeLeafUnsubs == nil {
		v.nodeLeafUnsubs = make(map[NodeID][]nodeLeafUnsub, 16)
	}
	v.nodeLeafUnsubs[id] = append(list, nodeLeafUnsub{key: key, fn: fn})
}

func (v *View) registerSettleCallback(ch rt.ChannelID, sc scopeID, fn func()) {
	if v == nil || !ch.Valid() || fn == nil {
		return
	}
	if v.settleCallbacks == nil {
		v.settleCallbacks = make(map[rt.ChannelID]settleCallbackEntry, 8)
	}
	v.settleCallbacks[ch] = settleCallbackEntry{scope: sc, fn: fn}
}

func (v *View) clearSettleCallback(ch rt.ChannelID) {
	if v != nil && ch.Valid() && v.settleCallbacks != nil {
		delete(v.settleCallbacks, ch)
	}
}

func (v *View) triggerSettleCallback(ch rt.ChannelID) {
	if v == nil || !ch.Valid() || len(v.settleCallbacks) == 0 {
		return
	}
	ent, ok := v.settleCallbacks[ch]
	if !ok {
		return
	}
	delete(v.settleCallbacks, ch)
	if ent.fn != nil {
		ent.fn()
	}
}

func (v *View) releaseScrollNodeChannels(id NodeID) {
	if v == nil || id == 0 {
		return
	}
	sn := v.scrolls[id]
	if sn == nil || sn.state != nil {
		return
	}
	if v.surf != nil {
		if sn.chX.Valid() {
			v.surf.ReleaseChannel(sn.chX)
		}
		if sn.chY.Valid() {
			v.surf.ReleaseChannel(sn.chY)
		}
	}
	sn.chX, sn.chY = 0, 0
}

func (v *View) hasExitingAncestor(id NodeID) bool {
	for cur := id; cur != 0 && int(cur) < v.nodeLen(); cur = v.hdr(cur).Parent {
		if v.hdr(cur).Flags&nodeFlagExiting != 0 {
			return true
		}
	}
	return false
}

func (v *View) detachNodeLeaves(id NodeID) {
	if v == nil || id == 0 || len(v.nodeLeafUnsubs) == 0 {
		return
	}
	list := v.nodeLeafUnsubs[id]
	if len(list) == 0 {
		return
	}
	delete(v.nodeLeafUnsubs, id)
	for i := range list {
		if list[i].fn != nil {
			list[i].fn(v)
		}
	}
}

func (v *View) enqueueLeaf(entry pendingLeaf) {
	if v == nil || v.detached.Load() || entry.id == 0 {
		return
	}
	v.dirtyMu.Lock()
	coalesced := false
	for i := range v.pendingLeaves {
		p := &v.pendingLeaves[i]
		if p.kind == entry.kind && p.id == entry.id && p.gen == entry.gen {
			p.str, p.col = entry.str, entry.col
			coalesced = true
			break
		}
	}
	if !coalesced {
		v.pendingLeaves = append(v.pendingLeaves, entry)
	}
	v.hasPendingLeaves.Store(true)
	v.dirtyMu.Unlock()
	if entry.kind == leafText {
		v.markLayoutDirty()
	} else {
		v.markEmitDirty()
	}
}

func (v *View) flushPendingLeaves() {
	if v == nil || v.detached.Load() || !v.hasPendingLeaves.Load() {
		return
	}
	v.dirtyMu.Lock()
	v.flushLeavesScratch = append(v.flushLeavesScratch[:0], v.pendingLeaves...)
	clear(v.pendingLeaves)
	v.pendingLeaves = v.pendingLeaves[:0]
	v.hasPendingLeaves.Store(false)
	v.dirtyMu.Unlock()

	for _, lf := range v.flushLeavesScratch {
		if v.resolveLiveNode(uint64(lf.id), lf.gen) != lf.id {
			continue
		}
		switch lf.kind {
		case leafText:
			if tx := v.nodeText(lf.id); tx != nil {
				tx.str, tx.dirty = lf.str, true
				v.markNodeDirty(lf.id, nodeDirtyLayout)
				v.needsLayout.Store(true)
			}
		case leafBgColor:
			vis := v.vis(lf.id)
			vis.BgRGBA, vis.HasBg = lf.col.Premul(), true
			v.markNodeDirty(lf.id, nodeDirtySubtreeEmit)
		case leafFgColor:
			vis := v.vis(lf.id)
			vis.FgRGBA, vis.HasFg = lf.col.Premul(), true
			v.markNodeDirty(lf.id, nodeDirtySubtreeEmit)
		case leafDraw:
			v.markNodeDirty(lf.id, nodeDirtySubtreeEmit)
		}
	}
	clear(v.flushLeavesScratch)
	v.flushLeavesScratch = v.flushLeavesScratch[:0]
}
