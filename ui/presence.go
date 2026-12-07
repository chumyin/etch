package ui

import (
	"fmt"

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

var (
	noopWaitFor = func(Float) {}
	noopDone    = func() {}
)

type presenceStatus uint8

const (
	presenceUnmounted presenceStatus = iota
	presenceEntering
	presencePresent
	presenceExiting
)

type presenceSlot struct {
	gen            uint64
	body           func(*Ctx, PresenceState)
	scopeFn        func(*Ctx)
	track          motion.TrackID
	waitSpill      []motion.TrackID
	waitTracks     [4]motion.TrackID
	key            NodeKey
	childKey       NodeKey
	childScope     ScopeID
	waitRem        int32
	status         presenceStatus
	waitTrackLen   uint8
	shown          bool
	waitSawAny     bool
	exitDoneCalled bool
	used           bool
}

func (p *presenceSlot) resetWaitTracks() {
	p.waitRem = 0
	p.waitTrackLen = 0
	p.waitSpill = p.waitSpill[:0]
	p.waitSawAny = false
	p.exitDoneCalled = false
}

func (p *presenceSlot) hasWaitedTrack(trk motion.TrackID) bool {
	for i := uint8(0); i < p.waitTrackLen; i++ {
		if p.waitTracks[i] == trk {
			return true
		}
	}
	for _, t := range p.waitSpill {
		if t == trk {
			return true
		}
	}
	return false
}

func (p *presenceSlot) addWaitedTrack(trk motion.TrackID) {
	if int(p.waitTrackLen) < len(p.waitTracks) {
		p.waitTracks[p.waitTrackLen] = trk
		p.waitTrackLen++
		return
	}
	p.waitSpill = append(p.waitSpill, trk)
}

func (v *View) clearExitingSubtreeInteraction(id NodeID) {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return
	}
	v.removeNodeHitRegion(id)
	v.removeFromHoverChains(id, true)
	v.onNodeRemovedDrag(id)
	if in := v.nodeInteractIf(id); in != nil && in.hasDropTarget {
		v.dropFormatsDirty = true
	}
	for ch := v.nodes[id].firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		v.clearExitingSubtreeInteraction(ch)
	}
}

func (v *View) restoreExitingSubtreeCommit(id NodeID) {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return
	}
	if clIdx := v.nodes[id].coldLayout; clIdx != 0 {
		cl := &v.coldLayouts[clIdx]
		if cl.hookIdx != 0 || cl.scrollIdx != 0 {
			v.markNodeDirty(id, nodeDirtyCommit)
		}
	}
	if in := v.nodeInteractIf(id); in != nil && in.hasDropTarget {
		v.dropFormatsDirty = true
	}
	for ch := v.nodes[id].firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		v.restoreExitingSubtreeCommit(ch)
	}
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
		if ss.node != 0 {
			v.clearExitingSubtreeInteraction(ss.node)
		}
	} else {
		if v.exitingPresenceCount > 0 {
			v.exitingPresenceCount--
		}
		if ss.node != 0 {
			v.restoreExitingSubtreeCommit(ss.node)
		}
	}
	v.onScopeExitingPresenceChanged(scID, exiting)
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

func acquirePresenceSlot(c *Ctx) (ScopeID, NodeKey, *presenceSlot) {
	parentScope := c.curScope
	ss := &c.v.scopes[parentScope]
	nk := c.consumeSlotKey(&ss.presencePosOrd, 3)
	idx := findPresenceSlot(ss, nk)
	if idx >= 0 && ss.presences[idx].used {
		if c.v.dev != nil {
			c.v.emitDevWarning("duplicate_presence_key", "warning",
				fmt.Sprintf("sc=%d:p=%d:k=%d", parentScope, c.curParent, nk),
				fmt.Sprintf("duplicate ui.Presence key under parent #%d in scope %d — disambiguated to prevent slot aliasing", c.curParent, parentScope),
				"use distinct keys or wrap repeated items in ui.Scope / keyed container Body",
				c.curParent, parentScope, captureCallerLoc(3))
		}
		for occ := uint32(1); ; occ++ {
			cand := deriveDuplicateSlotKey(nk, occ)
			i := findPresenceSlot(ss, cand)
			if i < 0 || !ss.presences[i].used {
				nk = cand
				idx = i
				break
			}
		}
	}
	if idx >= 0 {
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

func makePresenceEnterSettle(v *View, parentScope ScopeID, nk NodeKey, expectedGen uint64) func() {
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

func makePresenceExitSettle(v *View, parentScope ScopeID, nk NodeKey, mot *motion.Manager, expectedGen uint64) func() {
	return func() {
		p := v.lookupPresenceSlotLive(parentScope, nk)
		if p == nil || p.gen != expectedGen || p.status != presenceExiting {
			return
		}
		p.status = presenceUnmounted
		if p.childScope != 0 {
			v.setScopeExitingPresence(p.childScope, false)
			p.childScope = 0
		}
		if mot != nil && p.track.IsValid() {
			mot.Release(p.track)
			p.track = motion.TrackID{}
		}
		v.enqueueDirtyScope(parentScope)
	}
}

func makePresenceScopeFn(v *View, parentScope ScopeID, nk NodeKey) func(*Ctx) {
	return func(c *Ctx) {
		p := v.lookupPresenceSlotLive(parentScope, nk)
		if p == nil || p.status == presenceUnmounted {
			if p != nil {
				p.childScope = 0
			}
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

		var mot *motion.Manager
		if v.surf != nil {
			mot = v.surf.Motion()
		}
		curProgress := float32(1)
		if mot != nil {
			l1 := v.surf.LockL1()
			val, ok := mot.Value(p.track)
			v.surf.UnlockL1(l1)
			if ok {
				curProgress = val
			} else if !p.shown {
				curProgress = 0
			}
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

		if p.body != nil {
			p.body(c, PresenceState{
				Phase:    phase,
				Shown:    p.shown,
				Entering: phase == PresenceEntering,
				Exiting:  phase == PresenceExiting,
				Progress: progFloat,
				WaitFor:  noopWaitFor,
				Done:     noopDone,
			})
		}
	}
}

// PresenceEffect defines composable GPU-driven enter/exit visual transforms applied via Handle.PresenceEffect.
type PresenceEffect struct {
	fade      bool
	hasScale  bool
	scaleFrom float32
	hasSlide  bool
	slideX    float32
	slideY    float32
}

// PresenceFade fades opacity 0 -> 1 on enter and 1 -> 0 on exit.
func PresenceFade() PresenceEffect { return PresenceEffect{fade: true} }

// PresenceScale scales from from -> 1 on enter and 1 -> from on exit.
func PresenceScale(from float32) PresenceEffect {
	return PresenceEffect{hasScale: true, scaleFrom: from}
}

// PresenceSlide translates from (dx, dy) -> (0, 0) on enter and back on exit.
func PresenceSlide(dx, dy float32) PresenceEffect {
	return PresenceEffect{hasSlide: true, slideX: dx, slideY: dy}
}

// PresenceScaleFade combines PresenceScale(from) and PresenceFade().
func PresenceScaleFade(from float32) PresenceEffect {
	return PresenceEffect{fade: true, hasScale: true, scaleFrom: from}
}

// PresenceSlideFade combines PresenceSlide(dx, dy) and PresenceFade().
func PresenceSlideFade(dx, dy float32) PresenceEffect {
	return PresenceEffect{fade: true, hasSlide: true, slideX: dx, slideY: dy}
}

// Combine merges other onto e, enabling both effects cleanly on one Handle.
func (e PresenceEffect) Combine(other PresenceEffect) PresenceEffect {
	if other.fade {
		e.fade = true
	}
	if other.hasScale {
		e.hasScale = true
		e.scaleFrom = other.scaleFrom
	}
	if other.hasSlide {
		e.hasSlide = true
		e.slideX = other.slideX
		e.slideY = other.slideY
	}
	return e
}

// PresenceEffect applies st.Progress via eff onto h using zero-rebuild GPU tracks.
func (h Handle) PresenceEffect(st PresenceState, eff PresenceEffect) Handle {
	if h.id == 0 || h.c == nil {
		return h
	}
	if eff.fade {
		h = h.Opacity(st.Progress)
	}
	if eff.hasScale {
		h = h.Scale(Lerp(h.c, eff.scaleFrom, 1, st.Progress))
	}
	if eff.hasSlide {
		h = h.Translate(Lerp(h.c, eff.slideX, 0, st.Progress), Lerp(h.c, eff.slideY, 0, st.Progress))
	}
	return h
}

// PresenceOpts configures asymmetric enter/exit specs or spring-driven PresenceWith transitions.
type PresenceOpts struct {
	Enter  TransitionSpec
	Exit   TransitionSpec
	Spring *SpringSpec
}

// Presence manages declarative enter/exit choreography using one master-clock
// motion.Transition track (Progress 0 -> 1 on enter, 1 -> 0 on exit).
func Presence(c *Ctx, shown bool, spec TransitionSpec, body func(c *Ctx, st PresenceState)) {
	PresenceWith(c, shown, PresenceOpts{Enter: spec, Exit: spec}, body)
}

// PresenceWith manages declarative enter/exit choreography with optional separate Enter/Exit
// TransitionSpecs or a Spring-driven Progress track.
func PresenceWith(c *Ctx, shown bool, opts PresenceOpts, body func(c *Ctx, st PresenceState)) {
	if body == nil {
		return
	}
	if c == nil || c.v == nil || c.v.surf == nil || c.curScope == 0 {
		if c != nil {
			c.hasNextKey = false
		}
		if shown {
			body(c, PresenceState{
				Phase:    PresencePresent,
				Shown:    true,
				Progress: F(1),
				WaitFor:  noopWaitFor,
				Done:     noopDone,
			})
		}
		return
	}
	v := c.v
	mot := v.surf.Motion()
	parentScope, nk, ps := acquirePresenceSlot(c)

	if !shown && ps.status == presenceUnmounted {
		ps.childScope = 0
		return
	}

	enterSpec := opts.Enter
	exitSpec := opts.Exit
	if exitSpec.Duration == 0 && exitSpec.Delay == 0 && exitSpec.Bezier == ([4]float32{}) && exitSpec.Curve == nil && !exitSpec.Instant && !exitSpec.NoProportionalReverse {
		exitSpec = enterSpec
	}

	needChildRebuild := false
	if shown {
		switch ps.status {
		case presenceUnmounted:
			ps.gen++
			if mot != nil {
				l1 := v.surf.LockL1()
				if opts.Spring != nil {
					ps.track = mot.AddSpring(*opts.Spring, 0, 1, nil)
				} else {
					ps.track = mot.AddTransition(enterSpec, 0, 1, nil)
				}
				active := mot.IsActive(ps.track)
				if active {
					ps.status = presenceEntering
					mot.SetOnSettle(ps.track, makePresenceEnterSettle(v, parentScope, nk, ps.gen))
				} else {
					ps.status = presencePresent
				}
				v.surf.UnlockL1(l1)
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
			if mot != nil && ps.track.IsValid() {
				l1 := v.surf.LockL1()
				if opts.Spring != nil {
					mot.SetSpringTarget(ps.track, 1, opts.Spring, nil)
				} else {
					mot.RetargetTransition(ps.track, enterSpec, 1, nil)
				}
				active := mot.IsActive(ps.track)
				if active {
					ps.status = presenceEntering
					mot.SetOnSettle(ps.track, makePresenceEnterSettle(v, parentScope, nk, ps.gen))
				} else {
					ps.status = presencePresent
				}
				v.surf.UnlockL1(l1)
			} else {
				ps.status = presencePresent
			}
			needChildRebuild = true
		}
	} else if ps.status == presenceEntering || ps.status == presencePresent {
		ps.gen++
		active := false
		if mot != nil && ps.track.IsValid() {
			l1 := v.surf.LockL1()
			if opts.Spring != nil {
				mot.SetSpringTarget(ps.track, 0, opts.Spring, nil)
			} else {
				mot.RetargetTransition(ps.track, exitSpec, 0, nil)
			}
			active = mot.IsActive(ps.track)
			if !active {
				mot.Release(ps.track)
				ps.track = motion.TrackID{}
				v.surf.UnlockL1(l1)
			} else {
				ps.status = presenceExiting
				mot.SetOnSettle(ps.track, makePresenceExitSettle(v, parentScope, nk, mot, ps.gen))
				v.surf.UnlockL1(l1)
			}
		}
		if !active {
			ps.status = presenceUnmounted
			ps.shown = false
			if ps.childScope != 0 {
				v.setScopeExitingPresence(ps.childScope, false)
				ps.childScope = 0
			}
			return
		}
		if ps.childScope != 0 {
			v.setScopeExitingPresence(ps.childScope, true)
		}
		needChildRebuild = true
	}

	ps.shown = shown
	ps.body = body
	if ps.scopeFn == nil {
		ps.scopeFn = makePresenceScopeFn(v, parentScope, nk)
	}
	if needChildRebuild && ps.childScope != 0 && int(ps.childScope) < len(v.scopes) && v.scopes[ps.childScope].alive {
		v.markScopeDirtyFlag(ps.childScope)
	}

	scopeWithNodeKey(c, ps.childKey, false, ps.scopeFn)
}

func completePresenceCustomExit(v *View, parentScope ScopeID, nk NodeKey, expectedGen uint64) {
	p := v.lookupPresenceSlotLive(parentScope, nk)
	if p == nil || p.gen != expectedGen || p.status != presenceExiting {
		return
	}
	p.status = presenceUnmounted
	p.resetWaitTracks()
	if p.childScope != 0 {
		v.setScopeExitingPresence(p.childScope, false)
		p.childScope = 0
	}
	v.enqueueDirtyScope(parentScope)
}

func makePresenceCustomScopeFn(v *View, parentScope ScopeID, nk NodeKey) func(*Ctx) {
	return func(c *Ctx) {
		p := v.lookupPresenceSlotLive(parentScope, nk)
		if p == nil || p.status == presenceUnmounted {
			if p != nil {
				p.childScope = 0
			}
			return
		}
		p.childScope = c.curScope
		curGen := p.gen
		phase := PresencePresent
		if p.status == presenceExiting {
			phase = PresenceExiting
		}
		v.setScopeExitingPresence(c.curScope, phase == PresenceExiting)

		var mot *motion.Manager
		if v.surf != nil {
			mot = v.surf.Motion()
		}
		prog := F(1)
		waitFn := noopWaitFor
		doneFn := noopDone
		if phase == PresenceExiting {
			p.resetWaitTracks()
			prog = F(0)
			waitFn = func(f Float) {
				pl := v.lookupPresenceSlotLive(parentScope, nk)
				if pl == nil || pl.status != presenceExiting || pl.gen != curGen || mot == nil {
					return
				}
				pl.waitSawAny = true
				trk, ok := c.resolveTrackID(f)
				if !ok || pl.hasWaitedTrack(trk) {
					return
				}
				l1 := v.surf.LockL1()
				if !mot.IsActive(trk) {
					v.surf.UnlockL1(l1)
					return
				}
				pl.addWaitedTrack(trk)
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
						completePresenceCustomExit(v, parentScope, nk, curGen)
					}
				})
				v.surf.UnlockL1(l1)
			}
			doneFn = func() {
				p2 := v.lookupPresenceSlotLive(parentScope, nk)
				if p2 == nil || p2.status != presenceExiting || p2.gen != curGen {
					return
				}
				p2.exitDoneCalled = true
				completePresenceCustomExit(v, parentScope, nk, curGen)
			}
		}

		if p.body != nil {
			p.body(c, PresenceState{
				Phase:    phase,
				Shown:    p.shown,
				Exiting:  phase == PresenceExiting,
				Progress: prog,
				WaitFor:  waitFn,
				Done:     doneFn,
			})
		}

		if phase == PresenceExiting {
			if p2 := v.lookupPresenceSlotLive(parentScope, nk); p2 != nil && p2.gen == curGen && p2.status == presenceExiting {
				if p2.exitDoneCalled || (p2.waitSawAny && p2.waitRem == 0) {
					completePresenceCustomExit(v, parentScope, nk, curGen)
				}
			}
		}
	}
}

// PresenceCustom manages enter/exit lifecycle choreography driven by user-supplied
// motion tracks (via st.WaitFor(f)) or explicit completion (st.Done()).
//
// When shown flips to false, the subtree stays mounted in PresenceExiting
// (hit-testing and focus suppressed) until all tracks registered with WaitFor
// during the exit build settle, or Done() is invoked.
func PresenceCustom(c *Ctx, shown bool, body func(c *Ctx, st PresenceState)) {
	if body == nil {
		return
	}
	if c == nil || c.v == nil || c.v.surf == nil || c.curScope == 0 {
		if c != nil {
			c.hasNextKey = false
		}
		if shown {
			body(c, PresenceState{
				Phase:    PresencePresent,
				Shown:    true,
				Progress: F(1),
				WaitFor:  noopWaitFor,
				Done:     noopDone,
			})
		}
		return
	}
	v := c.v
	parentScope, nk, ps := acquirePresenceSlot(c)

	if !shown && ps.status == presenceUnmounted {
		ps.childScope = 0
		return
	}

	needChildRebuild := false
	if shown {
		switch ps.status {
		case presenceUnmounted:
			ps.gen++
			ps.status = presencePresent
			ps.resetWaitTracks()
			needChildRebuild = true
		case presenceExiting:
			ps.gen++
			ps.status = presencePresent
			ps.resetWaitTracks()
			if ps.childScope != 0 {
				v.setScopeExitingPresence(ps.childScope, false)
			}
			needChildRebuild = true
		}
	} else if ps.status != presenceExiting {
		ps.gen++
		ps.status = presenceExiting
		ps.resetWaitTracks()
		if ps.childScope != 0 {
			v.setScopeExitingPresence(ps.childScope, true)
		}
		needChildRebuild = true
	}

	ps.shown = shown
	ps.body = body
	if ps.scopeFn == nil {
		ps.scopeFn = makePresenceCustomScopeFn(v, parentScope, nk)
	}
	if needChildRebuild && ps.childScope != 0 && int(ps.childScope) < len(v.scopes) && v.scopes[ps.childScope].alive {
		v.markScopeDirtyFlag(ps.childScope)
	}

	scopeWithNodeKey(c, ps.childKey, false, ps.scopeFn)
}
