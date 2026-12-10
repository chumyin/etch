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
	v             *View
	ch            rt.ChannelID
	gen           uint64
	pendingCmdSeq uint64
	curVal        float32
	mounted       bool
	exiting       bool
	settled       bool
}

func (m *presenceMem) Dispose() {
	if m == nil || m.v == nil {
		return
	}
	if m.ch.Valid() {
		m.v.clearSettleScope(m.ch)
		if m.v.surf != nil {
			m.v.surf.ReleaseChannel(m.ch)
		}
		m.ch = 0
	}
	m.mounted, m.exiting, m.settled = false, false, false
}

type settleScopeEntry struct {
	scope ScopeID
	mem   *presenceMem
	gen   uint64
}

func defaultPresenceSpring() SpringSpec {
	return SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}
}

func (v *View) setSettleScope(ch rt.ChannelID, sc ScopeID, mem *presenceMem, gen uint64) {
	if v == nil || v.surf == nil || !ch.Valid() || sc == 0 {
		return
	}
	if v.settleScopes == nil {
		v.settleScopes = make(map[rt.ChannelID]settleScopeEntry)
	}
	v.settleScopes[ch] = settleScopeEntry{scope: sc, mem: mem, gen: gen}
	v.surf.SetNotifySettleSeq(ch, true)
}

func (v *View) clearSettleScope(ch rt.ChannelID) {
	if v == nil || !ch.Valid() {
		return
	}
	if v.settleScopes != nil {
		delete(v.settleScopes, ch)
	}
	if v.surf != nil {
		if _, hasCB := v.settleCallbacks[ch]; !hasCB {
			v.surf.SetNotifySettleSeq(ch, false)
		}
	}
}

func (v *View) onChannelSettled(ch rt.ChannelID) {
	if v == nil || !ch.Valid() {
		return
	}
	if v.settleScopes != nil {
		if entry, ok := v.settleScopes[ch]; ok {
			delete(v.settleScopes, ch)
			if entry.mem == nil || entry.mem.gen == entry.gen {
				if entry.mem != nil {
					entry.mem.settled = true
				}
				v.markScopeDirtyFlag(entry.scope)
				v.markBuildDirty()
			}
		}
	}
	v.triggerSettleCallback(ch)
}

// Presence mounts fn while visible is true and keeps it mounted across its exit
// animation, unmounting on L1 settle without intermediate L2 rebuilds or idle channel allocations.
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

	mem := Use(c, func() *presenceMem { return &presenceMem{v: c.v} })
	dirty := visible || mem.mounted || mem.settled
	return scopeWithNodeKey(c, 0, dirty, func(c *Ctx) {
		v := c.v
		if !visible && !mem.mounted {
			return
		}
		initVal := float32(0)
		if visible && enterSpec.Instant {
			initVal = 1
		}

		ensureCh := func() bool {
			if !mem.ch.Valid() {
				var seq uint64
				mem.ch, seq = v.surf.CreateChannelSeq(rt.ChanSpring, initVal)
				mem.pendingCmdSeq = seq
				mem.curVal = initVal
			} else if mem.pendingCmdSeq == 0 || v.surf.CmdDrainedSeq() >= mem.pendingCmdSeq {
				mem.pendingCmdSeq = 0
				if val, ok := v.surf.ChannelBank().Value(mem.ch); ok {
					mem.curVal = val
				}
			}
			return mem.ch.Valid()
		}
		releaseCh := func() {
			if mem.ch.Valid() {
				v.clearSettleScope(mem.ch)
				v.surf.ReleaseChannel(mem.ch)
				mem.ch = 0
				mem.pendingCmdSeq = 0
				mem.curVal = 0
			}
		}

		if visible {
			if !mem.mounted {
				mem.mounted = true
				mem.exiting = false
				mem.settled = false
				mem.gen++
				if !ensureCh() {
					fn(c, PresenceState{Progress: ConstFloat(1)})
					return
				}
				if enterSpec.Instant {
					mem.pendingCmdSeq = v.surf.SetChannelSeq(mem.ch, 1)
					mem.curVal = 1
				} else {
					mem.pendingCmdSeq = v.surf.SetChannelSeq(mem.ch, 0)
					mem.pendingCmdSeq = v.surf.AnimateChannelSeq(mem.ch, 1, rt.AnimSpec{Kind: rt.ChanSpring, Spring: enterSpec})
					mem.curVal = 0
				}
			} else if mem.exiting {
				mem.exiting = false
				mem.settled = false
				mem.gen++
				v.clearSettleScope(mem.ch)
				if !ensureCh() {
					fn(c, PresenceState{Progress: ConstFloat(1)})
					return
				}
				if enterSpec.Instant {
					mem.pendingCmdSeq = v.surf.SetChannelSeq(mem.ch, 1)
					mem.curVal = 1
				} else {
					mem.pendingCmdSeq = v.surf.AnimateChannelSeq(mem.ch, 1, rt.AnimSpec{Kind: rt.ChanSpring, Spring: enterSpec})
				}
			} else {
				_ = ensureCh()
			}
		} else if mem.mounted {
			if !mem.exiting {
				if exitSpec.Instant {
					mem.mounted = false
					mem.exiting = false
					mem.settled = false
					mem.gen++
					releaseCh()
					return
				}
				mem.exiting = true
				mem.settled = false
				mem.gen++
				_ = ensureCh()
				mem.pendingCmdSeq = v.surf.AnimateChannelSeq(mem.ch, 0, rt.AnimSpec{Kind: rt.ChanSpring, Spring: exitSpec})
				v.setSettleScope(mem.ch, c.curScope, mem, mem.gen)
			} else if mem.settled {
				mem.mounted = false
				mem.exiting = false
				mem.settled = false
				mem.gen++
				releaseCh()
				return
			} else {
				_ = ensureCh()
			}
		}

		if !mem.mounted || !mem.ch.Valid() {
			return
		}
		prog := Float{
			val:    mem.curVal,
			handle: c.allocFloatExpr(floatExpr{kind: floatExprChannel, ch: mem.ch, val: mem.curVal}),
		}
		if mem.exiting {
			c.exitingDepth++
			defer func() { c.exitingDepth-- }()
		}
		fn(c, PresenceState{Progress: prog, Exiting: mem.exiting})
	})
}
