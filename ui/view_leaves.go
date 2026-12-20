package ui

import "ekesti.dev/etch/internal/rt"

type pendingDraw struct {
	id  NodeID
	gen uint32
}

type settleCallbackEntry struct {
	scope scopeID
	fn    func()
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

func (v *View) enqueuePendingDraw(entry pendingDraw) {
	if v == nil || v.detached.Load() || entry.id == 0 {
		return
	}
	v.dirtyMu.Lock()
	coalesced := false
	for i := range v.pendingDraws {
		p := &v.pendingDraws[i]
		if p.id == entry.id && p.gen == entry.gen {
			coalesced = true
			break
		}
	}
	if !coalesced {
		v.pendingDraws = append(v.pendingDraws, entry)
	}
	v.hasPendingDraws.Store(true)
	v.dirtyMu.Unlock()
	v.markEmitDirty()
}

func (v *View) flushPendingDraws() {
	if v == nil || v.detached.Load() || !v.hasPendingDraws.Load() {
		return
	}
	v.dirtyMu.Lock()
	v.flushDrawsScratch = append(v.flushDrawsScratch[:0], v.pendingDraws...)
	v.pendingDraws = v.pendingDraws[:0]
	v.hasPendingDraws.Store(false)
	v.dirtyMu.Unlock()

	for _, dr := range v.flushDrawsScratch {
		if v.resolveLiveNode(uint64(dr.id), dr.gen) != dr.id {
			continue
		}
		v.markNodeDirty(dr.id, nodeDirtySubtreeEmit)
	}
	v.flushDrawsScratch = v.flushDrawsScratch[:0]
}
