package ui

import (
	"github.com/ekesti/etch/rt/motion"
)

// PresencePhase identifies the lifecycle phase of a subtree managed by Presence.
type PresencePhase uint8

const (
	PresenceEntering PresencePhase = iota
	PresencePresent
	PresenceExiting
)

// PresenceState passes lifecycle phase, normalized master progress, and exit
// coordination hooks to a Presence subtree builder.
type PresenceState struct {
	Phase    PresencePhase
	Shown    bool
	Entering bool
	Exiting  bool
	Progress Float
	// WaitFor registers an animating Float (e.g. a custom ui.Spring or Tween)
	// in PresenceCustom so unmount waits until every waited track settles.
	WaitFor func(f Float)
	// Done manually completes PresenceExiting in PresenceCustom.
	Done func()
}

type presenceStatus uint8

const (
	presenceUnmounted presenceStatus = iota
	presenceEntering
	presencePresent
	presenceExiting
)

type presenceSlot struct {
	key            NodeKey
	childKey       NodeKey
	childScope     ScopeID
	status         presenceStatus
	shown          bool
	gen            uint64
	track          motion.TrackID
	waitRem        int
	waitSawAny     bool
	exitDoneCalled bool
	used           bool
}

func (v *View) setScopeExitingPresence(scID ScopeID, exiting bool) {
	if v == nil || scID == 0 || int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		return
	}
	ss := &v.scopes[scID]
	if ss.exitingPresence == exiting {
		return
	}
	ss.exitingPresence = exiting
	if exiting {
		v.exitingPresenceCount++
	} else if v.exitingPresenceCount > 0 {
		v.exitingPresenceCount--
	}
}

func (v *View) isNodeInExitingPresence(id NodeID) bool {
	if v == nil || v.exitingPresenceCount == 0 || id == 0 || int(id) >= len(v.nodes) {
		return false
	}
	for sc := v.nodes[id].scope; sc != 0 && int(sc) < len(v.scopes); sc = v.scopes[sc].parent {
		if v.scopes[sc].exitingPresence {
			return true
		}
	}
	return false
}

func findPresenceSlot(ss *scopeSlot, nk NodeKey) int {
	if cur := ss.presenceCursor; cur < len(ss.presences) && ss.presences[cur].key == nk {
		ss.presenceCursor = cur + 1
		return cur
	}
	if ss.presenceIndex != nil {
		if idx, ok := ss.presenceIndex[nk]; ok && idx < len(ss.presences) && ss.presences[idx].key == nk {
			ss.presenceCursor = idx + 1
			return idx
		}
		return -1
	}
	for i := range ss.presences {
		if ss.presences[i].key == nk {
			ss.presenceCursor = i + 1
			return i
		}
	}
	return -1
}

func (v *View) lookupPresenceSlotLive(scID ScopeID, nk NodeKey) *presenceSlot {
	if v == nil || v.detached.Load() || scID == 0 || int(scID) >= len(v.scopes) {
		return nil
	}
	ss := &v.scopes[scID]
	if !ss.alive {
		return nil
	}
	for i := range ss.presences {
		if ss.presences[i].key == nk {
			return &ss.presences[i]
		}
	}
	return nil
}

func acquirePresenceSlot(c *Ctx, key any) (ScopeID, NodeKey, *presenceSlot) {
	parentScope := c.curScope
	nk := c.KeyID(key)
	ss := &c.v.scopes[parentScope]
	if idx := findPresenceSlot(ss, nk); idx >= 0 {
		ps := &ss.presences[idx]
		ps.used = true
		return parentScope, nk, ps
	}
	newIdx := len(ss.presences)
	// Derive an isolated child Scope key so user keys inside body never collide with key itself.
	childHash := fnvMixU32(fnvMixByte(uint64(nk), 0x70), 0x50524553)
	if childHash == 0 {
		childHash = 1
	}
	ss.presences = append(ss.presences, presenceSlot{
		key:      nk,
		childKey: NodeKey(childHash),
		status:   presenceUnmounted,
		used:     true,
	})
	ss.presenceCursor = newIdx + 1
	if ss.presenceIndex != nil {
		ss.presenceIndex[nk] = newIdx
	} else if len(ss.presences) > 8 {
		ss.presenceIndex = make(map[NodeKey]int, len(ss.presences)*2)
		for i := range ss.presences {
			ss.presenceIndex[ss.presences[i].key] = i
		}
	}
	return parentScope, nk, &ss.presences[newIdx]
}

// Presence manages declarative enter/exit choreography using one master-clock
// motion.Transition track (Progress 0 -> 1 on enter, 1 -> 0 on exit).
//
// When shown becomes false, the subtree stays mounted in PresenceExiting
// (with hit-testing and focus suppressed automatically) until spec finishes,
// then deterministically unmounts and frees GPU/layer/anchor/binding resources.
// Flipping shown back to true mid-exit reverses smoothly in place without flicker.
func Presence(c *Ctx, key any, shown bool, spec motion.TransitionSpec, body func(c *Ctx, st PresenceState)) {
	if body == nil {
		return
	}
	if c == nil || c.v == nil || c.v.surf == nil || c.curScope == 0 {
		if shown {
			body(c, PresenceState{
				Phase:    PresencePresent,
				Shown:    true,
				Progress: F(1),
				WaitFor:  func(Float) {},
				Done:     func() {},
			})
		}
		return
	}
	v := c.v
	mot := v.surf.Motion()
	parentScope, nk, ps := acquirePresenceSlot(c, key)

	if !shown && ps.status == presenceUnmounted {
		return
	}

	makeEnterSettle := func(expectedGen uint64) func() {
		return func() {
			p := v.lookupPresenceSlotLive(parentScope, nk)
			if p == nil || p.gen != expectedGen || p.status != presenceEntering {
				return
			}
			p.status = presencePresent
			if p.childScope != 0 && int(p.childScope) < len(v.scopes) && v.scopes[p.childScope].alive {
				v.enqueueDirtyScope(p.childScope)
			}
		}
	}
	makeExitSettle := func(expectedGen uint64) func() {
		return func() {
			p := v.lookupPresenceSlotLive(parentScope, nk)
			if p == nil || p.gen != expectedGen || p.status != presenceExiting {
				return
			}
			p.status = presenceUnmounted
			if p.childScope != 0 {
				v.setScopeExitingPresence(p.childScope, false)
			}
			if mot != nil && p.track.IsValid() {
				mot.Release(p.track)
				p.track = motion.TrackID{}
			}
			v.enqueueDirtyScope(parentScope)
		}
	}

	needChildRebuild := false
	if shown {
		switch ps.status {
		case presenceUnmounted:
			ps.gen++
			ps.track = mot.AddTransition(spec, 0, 1, nil)
			if mot.IsActive(ps.track) {
				ps.status = presenceEntering
				mot.SetOnSettle(ps.track, makeEnterSettle(ps.gen))
			} else {
				ps.status = presencePresent
			}
			needChildRebuild = true
		case presenceExiting:
			// Re-entering mid-exit: cancel pending exit settle and smoothly reverse in place.
			ps.gen++
			if ps.childScope != 0 {
				v.setScopeExitingPresence(ps.childScope, false)
			}
			mot.RetargetTransition(ps.track, spec, 1, nil)
			if mot.IsActive(ps.track) {
				ps.status = presenceEntering
				mot.SetOnSettle(ps.track, makeEnterSettle(ps.gen))
			} else {
				ps.status = presencePresent
			}
			needChildRebuild = true
		}
	} else {
		if ps.status == presenceEntering || ps.status == presencePresent {
			ps.gen++
			ps.status = presenceExiting
			if ps.childScope != 0 {
				v.setScopeExitingPresence(ps.childScope, true)
			}
			mot.RetargetTransition(ps.track, spec, 0, makeExitSettle(ps.gen))
			needChildRebuild = true
		}
	}

	ps.shown = shown
	if needChildRebuild && ps.childScope != 0 && int(ps.childScope) < len(v.scopes) && v.scopes[ps.childScope].alive {
		v.scopes[ps.childScope].dirty = true
	}

	Scope(c, ps.childKey, func(c *Ctx) {
		p := v.lookupPresenceSlotLive(parentScope, nk)
		if p == nil || p.status == presenceUnmounted {
			return
		}
		p.childScope = c.curScope
		phase := PresencePresent
		switch p.status {
		case presenceEntering:
			phase = PresenceEntering
		case presenceExiting:
			phase = PresenceExiting
		}
		v.setScopeExitingPresence(c.curScope, phase == PresenceExiting)

		curProgress := float32(1)
		if val, ok := mot.Value(p.track); ok {
			curProgress = val
		} else if !p.shown {
			curProgress = 0
		}
		var progFloat Float
		if p.track.IsValid() {
			id := c.allocFloatExpr(floatExpr{
				kind:  floatExprTrack,
				track: p.track,
				val:   curProgress,
			})
			progFloat = Float{val: curProgress, handle: id}
		} else {
			progFloat = F(curProgress)
		}

		st := PresenceState{
			Phase:    phase,
			Shown:    p.shown,
			Entering: phase == PresenceEntering,
			Exiting:  phase == PresenceExiting,
			Progress: progFloat,
			WaitFor:  func(Float) {},
			Done:     func() {},
		}
		body(c, st)
	})
}

// PresenceCustom manages enter/exit lifecycle choreography driven by user-supplied
// motion tracks (via st.WaitFor(f)) or explicit completion (st.Done()).
//
// When shown flips to false, the subtree stays mounted in PresenceExiting
// (hit-testing and focus suppressed) until all tracks registered with WaitFor
// during the exit build settle, or Done() is invoked.
func PresenceCustom(c *Ctx, key any, shown bool, body func(c *Ctx, st PresenceState)) {
	if body == nil {
		return
	}
	if c == nil || c.v == nil || c.v.surf == nil || c.curScope == 0 {
		if shown {
			body(c, PresenceState{
				Phase:    PresencePresent,
				Shown:    true,
				Progress: F(1),
				WaitFor:  func(Float) {},
				Done:     func() {},
			})
		}
		return
	}
	v := c.v
	mot := v.surf.Motion()
	parentScope, nk, ps := acquirePresenceSlot(c, key)

	if !shown && ps.status == presenceUnmounted {
		return
	}

	completeExit := func(expectedGen uint64) {
		p := v.lookupPresenceSlotLive(parentScope, nk)
		if p == nil || p.gen != expectedGen || p.status != presenceExiting {
			return
		}
		p.status = presenceUnmounted
		p.waitRem = 0
		if p.childScope != 0 {
			v.setScopeExitingPresence(p.childScope, false)
		}
		v.enqueueDirtyScope(parentScope)
	}

	needChildRebuild := false
	enteredExitNow := false
	if shown {
		switch ps.status {
		case presenceUnmounted:
			ps.gen++
			ps.status = presencePresent
			ps.waitRem = 0
			ps.waitSawAny = false
			ps.exitDoneCalled = false
			needChildRebuild = true
		case presenceExiting:
			ps.gen++
			ps.status = presencePresent
			ps.waitRem = 0
			ps.waitSawAny = false
			ps.exitDoneCalled = false
			if ps.childScope != 0 {
				v.setScopeExitingPresence(ps.childScope, false)
			}
			needChildRebuild = true
		}
	} else if ps.status != presenceExiting {
		ps.gen++
		ps.status = presenceExiting
		ps.waitRem = 0
		ps.waitSawAny = false
		ps.exitDoneCalled = false
		if ps.childScope != 0 {
			v.setScopeExitingPresence(ps.childScope, true)
		}
		needChildRebuild = true
		enteredExitNow = true
	}

	ps.shown = shown
	curGen := ps.gen

	if needChildRebuild && ps.childScope != 0 && int(ps.childScope) < len(v.scopes) && v.scopes[ps.childScope].alive {
		v.scopes[ps.childScope].dirty = true
	}

	Scope(c, ps.childKey, func(c *Ctx) {
		p := v.lookupPresenceSlotLive(parentScope, nk)
		if p == nil || p.status == presenceUnmounted {
			return
		}
		p.childScope = c.curScope
		phase := PresencePresent
		if p.status == presenceExiting {
			phase = PresenceExiting
		}
		v.setScopeExitingPresence(c.curScope, phase == PresenceExiting)

		if phase == PresenceExiting {
			p.waitRem = 0
			p.waitSawAny = false
			p.exitDoneCalled = false
		}
		prog := F(1)
		if phase == PresenceExiting {
			prog = F(0)
		}

		st := PresenceState{
			Phase:    phase,
			Shown:    p.shown,
			Exiting:  phase == PresenceExiting,
			Progress: prog,
			WaitFor: func(f Float) {
				pl := v.lookupPresenceSlotLive(parentScope, nk)
				if pl == nil || pl.status != presenceExiting || pl.gen != curGen || mot == nil {
					return
				}
				pl.waitSawAny = true
				trk, ok := c.resolveTrackID(f)
				if !ok || !mot.IsActive(trk) {
					return
				}
				pl.waitRem++
				mot.SetOnSettle(trk, func() {
					p2 := v.lookupPresenceSlotLive(parentScope, nk)
					if p2 == nil || p2.status != presenceExiting || p2.gen != curGen {
						return
					}
					if p2.waitRem > 0 {
						p2.waitRem--
					}
					if p2.waitRem == 0 {
						completeExit(curGen)
					}
				})
			},
			Done: func() {
				p2 := v.lookupPresenceSlotLive(parentScope, nk)
				if p2 == nil || p2.status != presenceExiting || p2.gen != curGen {
					return
				}
				p2.exitDoneCalled = true
				completeExit(curGen)
			},
		}
		body(c, st)

		if phase == PresenceExiting && enteredExitNow {
			if p2 := v.lookupPresenceSlotLive(parentScope, nk); p2 != nil && p2.gen == curGen && p2.status == presenceExiting {
				if p2.exitDoneCalled || (p2.waitSawAny && p2.waitRem == 0) {
					completeExit(curGen)
				}
			}
		}
	})
}
