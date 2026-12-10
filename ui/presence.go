package ui

import "github.com/ekesti/etch/rt"

// PresenceSpec configures enter and exit springs (or tween transitions when
// EnterTransition/ExitTransition are non-nil) for ui.Presence.
type PresenceSpec struct {
	Enter            SpringSpec
	Exit             SpringSpec
	EnterTransition  *TransitionSpec
	ExitTransition   *TransitionSpec
	KeepMounted      bool
	SkipInitialEnter bool
}

// PresenceSpecFromTransition adapts a TransitionSpec into a PresenceSpec so kit
// overlays and disclosures share ui.Presence without duplicating transition logic.
func PresenceSpecFromTransition(spec TransitionSpec) PresenceSpec {
	if spec.Instant || (spec.Duration <= 0 && spec.Delay <= 0) {
		inst := SpringSpec{Instant: true}
		return PresenceSpec{Enter: inst, Exit: inst}
	}
	cp := spec
	return PresenceSpec{EnterTransition: &cp, ExitTransition: &cp}
}

// PresenceState is passed to ui.Presence's body builder with an L1 Progress
// channel [0..1], and whether the subtree is currently Entering, Exiting, or Closed
// (KeepMounted only).
type PresenceState struct {
	Progress Float
	Entering bool
	Exiting  bool
	Closed   bool
}

type presenceMem struct {
	v                   *View
	ch                  rt.ChannelID
	gen                 uint64
	pendingCmdSeq       uint64
	curVal              float32
	hasRendered         bool
	mounted             bool
	exiting             bool
	settled             bool
	keepMountedRendered bool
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
		} else if spec.KeepMounted {
			fn(c, PresenceState{Progress: ConstFloat(0), Closed: true})
		}
		return Handle{}
	}
	enterSpec := spec.Enter
	enterInstant := enterSpec.Instant
	enterKind := rt.ChanSpring
	enterAnim := rt.AnimSpec{Kind: rt.ChanSpring, Spring: enterSpec}
	if spec.EnterTransition != nil {
		tr := *spec.EnterTransition
		enterInstant = tr.Instant || (tr.Duration <= 0 && tr.Delay <= 0)
		enterKind = rt.ChanTransition
		enterAnim = rt.AnimSpec{Kind: rt.ChanTransition, Transition: tr}
	} else if !enterSpec.Instant && enterSpec.Stiffness <= 0 {
		enterSpec = defaultPresenceSpring()
		enterAnim.Spring = enterSpec
	}

	exitSpec := spec.Exit
	exitInstant := exitSpec.Instant
	exitAnim := rt.AnimSpec{Kind: rt.ChanSpring, Spring: exitSpec}
	if spec.ExitTransition != nil {
		tr := *spec.ExitTransition
		exitInstant = tr.Instant || (tr.Duration <= 0 && tr.Delay <= 0)
		exitAnim = rt.AnimSpec{Kind: rt.ChanTransition, Transition: tr}
	} else if !exitSpec.Instant && exitSpec.Stiffness <= 0 {
		exitSpec = defaultPresenceSpring()
		exitAnim.Spring = exitSpec
	}

	mem := Use(c, func() *presenceMem { return &presenceMem{v: c.v} })
	dirty := visible || mem.mounted || mem.settled || (spec.KeepMounted && !mem.keepMountedRendered)
	return scopeWithNodeKey(c, 0, dirty, func(c *Ctx) {
		v := c.v
		renderClosedKeepMounted := func() {
			mem.hasRendered = true
			mem.keepMountedRendered = true
			fn(c, PresenceState{Progress: ConstFloat(0), Closed: true})
		}
		if !visible && !mem.mounted {
			mem.hasRendered = true
			if spec.KeepMounted {
				renderClosedKeepMounted()
			}
			return
		}
		initVal := float32(0)
		snapInitialEnter := !mem.hasRendered && visible && spec.SkipInitialEnter
		if visible && (enterInstant || snapInitialEnter) {
			initVal = 1
		}
		mem.hasRendered = true

		ensureCh := func() bool {
			if !mem.ch.Valid() {
				var seq uint64
				mem.ch, seq = v.surf.CreateChannelSeq(enterKind, initVal)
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
			mem.keepMountedRendered = false
			if !mem.mounted {
				mem.mounted = true
				mem.exiting = false
				mem.settled = false
				mem.gen++
				if !ensureCh() {
					fn(c, PresenceState{Progress: ConstFloat(1)})
					return
				}
				if enterInstant || snapInitialEnter {
					mem.pendingCmdSeq = v.surf.SetChannelSeq(mem.ch, 1)
					mem.curVal = 1
				} else {
					mem.pendingCmdSeq = v.surf.SetChannelSeq(mem.ch, 0)
					mem.pendingCmdSeq = v.surf.AnimateChannelSeq(mem.ch, 1, enterAnim)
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
				if enterInstant || snapInitialEnter {
					mem.pendingCmdSeq = v.surf.SetChannelSeq(mem.ch, 1)
					mem.curVal = 1
				} else {
					mem.pendingCmdSeq = v.surf.AnimateChannelSeq(mem.ch, 1, enterAnim)
				}
			} else {
				_ = ensureCh()
			}
		} else if mem.mounted {
			if !mem.exiting {
				if exitInstant {
					mem.mounted = false
					mem.exiting = false
					mem.settled = false
					mem.gen++
					releaseCh()
					if spec.KeepMounted {
						renderClosedKeepMounted()
					}
					return
				}
				mem.keepMountedRendered = false
				mem.exiting = true
				mem.settled = false
				mem.gen++
				_ = ensureCh()
				mem.pendingCmdSeq = v.surf.AnimateChannelSeq(mem.ch, 0, exitAnim)
				v.setSettleScope(mem.ch, c.curScope, mem, mem.gen)
			} else if mem.settled {
				mem.mounted = false
				mem.exiting = false
				mem.settled = false
				mem.gen++
				releaseCh()
				if spec.KeepMounted {
					renderClosedKeepMounted()
				}
				return
			} else {
				_ = ensureCh()
			}
		}

		if !mem.mounted || !mem.ch.Valid() {
			if spec.KeepMounted {
				renderClosedKeepMounted()
			}
			return
		}
		prog := Float{
			val:    mem.curVal,
			handle: c.allocFloatExpr(floatExpr{kind: floatExprChannel, ch: mem.ch, val: mem.curVal}),
		}
		entering := visible && !enterInstant && mem.curVal < 1
		if mem.exiting {
			c.exitingDepth++
			defer func() { c.exitingDepth-- }()
		}
		fn(c, PresenceState{Progress: prog, Entering: entering, Exiting: mem.exiting})
	})
}
