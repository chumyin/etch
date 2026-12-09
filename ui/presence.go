package ui

import "github.com/ekesti/etch/rt"

// PresenceSpec configures enter and exit springs for ui.Presence.
type PresenceSpec struct {
	Enter SpringSpec
	Exit  SpringSpec
}

// PresenceState is passed to ui.Presence's body builder with an L1 Progress
// channel [0..1] and whether the subtree is currently playing an exit transition.
type PresenceState struct {
	Progress Float
	Exiting  bool
}

type presenceMem struct {
	ch      rt.ChannelID
	mounted bool
	exiting bool
	settled bool
}

type settleScopeEntry struct {
	scope ScopeID
	mem   *presenceMem
}

func defaultPresenceSpring() SpringSpec {
	return SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}
}

func (v *View) setSettleScope(ch rt.ChannelID, sc ScopeID, mem *presenceMem) {
	if v == nil || v.surf == nil || !ch.Valid() || sc == 0 {
		return
	}
	if v.settleScopes == nil {
		v.settleScopes = make(map[rt.ChannelID]settleScopeEntry)
	}
	v.settleScopes[ch] = settleScopeEntry{scope: sc, mem: mem}
	v.surf.SetChannelNotifySettle(ch, true)
}

func (v *View) clearSettleScope(ch rt.ChannelID) {
	if v == nil || !ch.Valid() {
		return
	}
	if v.settleScopes != nil {
		delete(v.settleScopes, ch)
	}
	if v.surf != nil {
		v.surf.SetChannelNotifySettle(ch, false)
	}
}

func (v *View) onChannelSettled(ch rt.ChannelID) {
	if v == nil || v.settleScopes == nil || !ch.Valid() {
		return
	}
	entry, ok := v.settleScopes[ch]
	if !ok {
		return
	}
	delete(v.settleScopes, ch)
	if entry.mem != nil {
		entry.mem.settled = true
	}
	v.markScopeDirtyFlag(entry.scope)
	v.markBuildDirty()
}

// Presence mounts fn while visible is true and keeps it mounted across its exit
// animation, unmounting on L1 settle without intermediate L2 rebuilds.
func Presence(c *Ctx, visible bool, spec PresenceSpec, fn func(*Ctx, PresenceState)) Handle {
	if fn == nil {
		return Handle{}
	}
	if c == nil || c.v == nil || c.v.surf == nil {
		if visible {
			fn(c, PresenceState{Progress: ConstFloat(1)})
		}
		return Handle{}
	}
	enterSpec := spec.Enter
	if !enterSpec.Instant && enterSpec.Stiffness <= 0 {
		enterSpec = defaultPresenceSpring()
	}
	exitSpec := spec.Exit
	if !exitSpec.Instant && exitSpec.Stiffness <= 0 {
		exitSpec = defaultPresenceSpring()
	}

	return scopeWithNodeKey(c, 0, true, func(c *Ctx) {
		v := c.v
		mem := Use(c, func() *presenceMem { return &presenceMem{} })
		initVal := float32(0)
		if visible && enterSpec.Instant {
			initVal = 1
		}
		sl, isNew := c.acquireMotionSlot(rt.ChanSpring, initVal)
		if sl == nil || !sl.ch.Valid() {
			if visible {
				fn(c, PresenceState{Progress: ConstFloat(1)})
			}
			return
		}
		mem.ch = sl.ch

		if visible {
			if !mem.mounted {
				mem.mounted = true
				mem.exiting = false
				mem.settled = false
				if enterSpec.Instant {
					v.surf.SetChannel(sl.ch, 1)
					sl.curVal = 1
				} else {
					if !isNew {
						v.surf.SetChannel(sl.ch, 0)
					}
					v.surf.AnimateChannel(sl.ch, 1, rt.AnimSpec{Kind: rt.ChanSpring, Spring: enterSpec})
					sl.curVal = 0
				}
			} else if mem.exiting {
				mem.exiting = false
				mem.settled = false
				v.clearSettleScope(sl.ch)
				if enterSpec.Instant {
					v.surf.SetChannel(sl.ch, 1)
					sl.curVal = 1
				} else {
					v.surf.AnimateChannel(sl.ch, 1, rt.AnimSpec{Kind: rt.ChanSpring, Spring: enterSpec})
				}
			}
		} else if mem.mounted {
			if !mem.exiting {
				if exitSpec.Instant {
					mem.mounted = false
					mem.exiting = false
					mem.settled = false
					v.clearSettleScope(sl.ch)
					v.surf.SetChannel(sl.ch, 0)
				} else {
					mem.exiting = true
					mem.settled = false
					v.surf.AnimateChannel(sl.ch, 0, rt.AnimSpec{Kind: rt.ChanSpring, Spring: exitSpec})
					v.setSettleScope(sl.ch, c.curScope, mem)
				}
			} else if mem.settled {
				mem.mounted = false
				mem.exiting = false
				mem.settled = false
				v.clearSettleScope(sl.ch)
			}
		}

		if !mem.mounted {
			return
		}
		prog := Float{
			val:    sl.curVal,
			handle: c.allocFloatExpr(floatExpr{kind: floatExprChannel, ch: sl.ch, val: sl.curVal}),
		}
		fn(c, PresenceState{Progress: prog, Exiting: mem.exiting})
	})
}
