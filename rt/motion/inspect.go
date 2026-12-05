package motion

// TrackSnapshot describes a single live animation or scroll track in Manager.
type TrackSnapshot struct {
	ID       TrackID `json:"id"`
	Kind     string  `json:"kind"`
	Active   bool    `json:"active"`
	Value    float32 `json:"value"`
	Target   float32 `json:"target"`
	Velocity float32 `json:"velocity,omitempty"`
	Dragging bool    `json:"dragging,omitempty"`
	Bouncing bool    `json:"bouncing,omitempty"`
}

// ManagerStats summarizes live track counts and sampled track states for L1 diagnostics.
type ManagerStats struct {
	ActiveCount    int             `json:"active_count"`
	Springs        int             `json:"springs"`
	Tweens         int             `json:"tweens"`
	Scrolls        int             `json:"scrolls"`
	Transitions    int             `json:"transitions"`
	Steppers       int             `json:"steppers"`
	PendingSettles int             `json:"pending_settles"`
	ReducedMotion  bool            `json:"reduced_motion"`
	Tracks         []TrackSnapshot `json:"tracks,omitempty"`
}

// Snapshot inspects all live tracks and steppers in O(N) on demand without
// perturbing Step or allocating during normal animation ticks. When maxTracks > 0,
// active tracks are prioritized first up to maxTracks.
func (m *Manager) Snapshot(maxTracks int) ManagerStats {
	if m == nil {
		return ManagerStats{}
	}
	stats := ManagerStats{
		ActiveCount:    m.activeCount,
		PendingSettles: len(m.pending),
		ReducedMotion:  m.reducedMotion,
	}

	canAppend := func() bool {
		return maxTracks <= 0 || len(stats.Tracks) < maxTracks
	}

	// Pass 1: count all alive instances and collect active tracks first.
	for i := 1; i < len(m.springs); i++ {
		s := &m.springs[i]
		if !s.alive {
			continue
		}
		stats.Springs++
		if s.active && canAppend() {
			stats.Tracks = append(stats.Tracks, TrackSnapshot{
				ID:       TrackID{Kind: TrackSpring, Gen: s.gen, Slot: uint32(i)},
				Kind:     "spring",
				Active:   true,
				Value:    float32(s.value),
				Target:   float32(s.target),
				Velocity: float32(s.velocity),
			})
		}
	}
	for i := 1; i < len(m.tweens); i++ {
		tw := &m.tweens[i]
		if !tw.alive {
			continue
		}
		stats.Tweens++
		if tw.active && canAppend() {
			stats.Tracks = append(stats.Tracks, TrackSnapshot{
				ID:     TrackID{Kind: TrackTween, Gen: tw.gen, Slot: uint32(i)},
				Kind:   "tween",
				Active: true,
				Value:  tw.value,
				Target: tw.to,
			})
		}
	}
	for i := 1; i < len(m.scrolls); i++ {
		sc := &m.scrolls[i]
		if !sc.alive {
			continue
		}
		stats.Scrolls++
		if sc.active && canAppend() {
			stats.Tracks = append(stats.Tracks, scrollSnapshot(uint32(i), sc))
		}
	}
	for i := 1; i < len(m.transitions); i++ {
		tr := &m.transitions[i]
		if !tr.alive {
			continue
		}
		stats.Transitions++
		if tr.active && canAppend() {
			stats.Tracks = append(stats.Tracks, TrackSnapshot{
				ID:     TrackID{Kind: TrackTransition, Gen: tr.gen, Slot: uint32(i)},
				Kind:   "transition",
				Active: true,
				Value:  tr.value,
				Target: tr.to,
			})
		}
	}
	for i := 1; i < len(m.steppers); i++ {
		if m.steppers[i].alive {
			stats.Steppers++
		}
	}

	// Pass 2: fill remaining capacity with settled alive tracks.
	if !canAppend() {
		return stats
	}
	for i := 1; i < len(m.springs) && canAppend(); i++ {
		s := &m.springs[i]
		if s.alive && !s.active {
			stats.Tracks = append(stats.Tracks, TrackSnapshot{
				ID:       TrackID{Kind: TrackSpring, Gen: s.gen, Slot: uint32(i)},
				Kind:     "spring",
				Active:   false,
				Value:    float32(s.value),
				Target:   float32(s.target),
				Velocity: float32(s.velocity),
			})
		}
	}
	for i := 1; i < len(m.tweens) && canAppend(); i++ {
		tw := &m.tweens[i]
		if tw.alive && !tw.active {
			stats.Tracks = append(stats.Tracks, TrackSnapshot{
				ID:     TrackID{Kind: TrackTween, Gen: tw.gen, Slot: uint32(i)},
				Kind:   "tween",
				Active: false,
				Value:  tw.value,
				Target: tw.to,
			})
		}
	}
	for i := 1; i < len(m.scrolls) && canAppend(); i++ {
		sc := &m.scrolls[i]
		if sc.alive && !sc.active {
			stats.Tracks = append(stats.Tracks, scrollSnapshot(uint32(i), sc))
		}
	}
	for i := 1; i < len(m.transitions) && canAppend(); i++ {
		tr := &m.transitions[i]
		if tr.alive && !tr.active {
			stats.Tracks = append(stats.Tracks, TrackSnapshot{
				ID:     TrackID{Kind: TrackTransition, Gen: tr.gen, Slot: uint32(i)},
				Kind:   "transition",
				Active: false,
				Value:  tr.value,
				Target: tr.to,
			})
		}
	}
	return stats
}

func scrollSnapshot(slot uint32, sc *scrollSlot) TrackSnapshot {
	targ := float32(sc.offset)
	if sc.hasSnap {
		targ = float32(sc.target)
	}
	return TrackSnapshot{
		ID:       TrackID{Kind: TrackScroll, Gen: sc.gen, Slot: slot},
		Kind:     "scroll",
		Active:   sc.active,
		Value:    float32(sc.offset),
		Target:   targ,
		Velocity: float32(sc.velocity),
		Dragging: sc.dragging,
		Bouncing: sc.bouncing,
	}
}
