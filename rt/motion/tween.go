package motion

import (
	"math"
	"time"
)

// Cadence selects a track's target refresh pacing.
type Cadence uint8

const (
	// CadenceDefault runs at the surface's native display refresh rate.
	CadenceDefault Cadence = iota
	// CadenceAmbient paces low-urgency ambient animations (carets, spinners, pulses, shimmers) at AmbientFPS (30 Hz).
	CadenceAmbient
)

// AmbientFPS is the default frame rate for CadenceAmbient tracks.
const AmbientFPS float32 = 30

// CurveKind selects an analytic easing waveform when TweenSpec.Curve is nil.
type CurveKind uint8

const (
	// CurveBezier evaluates Bezier (or Linear when Bezier is zero).
	CurveBezier CurveKind = iota
	// CurveCosine evaluates 0.5 - 0.5*cos(2*pi*u): starts at 0 (from), reaches 1 (to) at u=0.5, returns to 0 at u=1.
	CurveCosine
)

// TweenSpec configures a parameterized time-based easing or pulsing track.
type TweenSpec struct {
	Duration time.Duration
	Delay    time.Duration
	// Bezier holds CSS/UI cubic-bezier control points [x1, y1, x2, y2]. Zero selects Linear.
	Bezier [4]float32
	// Curve optionally overrides Bezier with any arbitrary normalized curve f(t in [0..1]).
	Curve     func(float32) float32
	Repeat    int       // 0 = once, -1 = infinite loop, N > 0 = repeat N additional cycles
	Reverse   bool      // ping-pong back and forth across cycles
	Instant   bool      // snap immediately to target on start/retarget (e.g. reduced-motion override)
	Cadence   Cadence   // target pacing cadence (default = native display refresh; ambient = 30 Hz)
	MaxFPS    float32   // > 0 caps target FPS for pacing (e.g. 30); 0 uses Cadence
	CurveKind CurveKind // analytic curve selection when Curve is nil
}

// EffectiveFPS returns the requested FPS cap for s, or 0 for native display refresh.
func (s TweenSpec) EffectiveFPS() float32 {
	if s.MaxFPS > 0 {
		return s.MaxFPS
	}
	if s.Cadence == CadenceAmbient {
		return AmbientFPS
	}
	return 0
}

var (
	// EaseStandard is a responsive desktop UI easing curve [0.2, 0.0, 0.0, 1.0].
	EaseStandard = [4]float32{0.2, 0.0, 0.0, 1.0}
	// EaseInOut is a symmetric ease-in-out curve [0.42, 0.0, 0.58, 1.0].
	EaseInOut = [4]float32{0.42, 0.0, 0.58, 1.0}
	// EaseOutCubic eases smoothly into the final target [0.33, 1.0, 0.68, 1.0].
	EaseOutCubic = [4]float32{0.33, 1.0, 0.68, 1.0}
)

type tweenSlot struct {
	alive    bool
	active   bool
	gen      uint16
	spec     TweenSpec
	started  bool
	elapsed  time.Duration
	from     float32
	to       float32
	value    float32
	onSettle func()
	observer func()
}

// TweenInfo describes a live tween track's configuration and playback phase.
type TweenInfo struct {
	From           float32
	To             float32
	Value          float32
	Spec           TweenSpec
	Elapsed        time.Duration
	Active         bool
	InDelay        bool
	DelayRemaining time.Duration
	HasCustomCurve bool
}

// PacingHint summarizes the aggregate frame pacing requirements of all active tracks.
type PacingHint struct {
	// FullRate is true when any active spring, scroll, transition, stepper, or
	// full-rate tween needs display-rate frames immediately.
	FullRate bool
	// TargetFPS holds the highest requested FPS among active ambient tracks (> 0
	// only when FullRate is false and at least one ambient track is past Delay).
	TargetFPS float64
	// WaitDelay holds the minimum remaining delay across active delayed tracks
	// when FullRate is false and TargetFPS == 0.
	WaitDelay time.Duration
	// AmbientOnly is true when ActiveCount > 0 and !FullRate.
	AmbientOnly bool
}

// AddTween creates a timed tween track animating from -> to.
func (m *Manager) AddTween(spec TweenSpec, from, to float32, onSettle func()) TrackID {
	if m == nil {
		return TrackID{}
	}
	from = sanitizeFloat32(from)
	to = sanitizeFloat32(to)
	if spec.Duration < 0 {
		spec.Duration = 0
	}
	if spec.Delay < 0 {
		spec.Delay = 0
	}
	for bi := range 4 {
		spec.Bezier[bi] = sanitizeFloat32(spec.Bezier[bi])
	}

	var slotIdx uint32
	if n := len(m.freeTweens); n > 0 {
		slotIdx = m.freeTweens[n-1]
		m.freeTweens = m.freeTweens[:n-1]
	} else {
		slotIdx = uint32(len(m.tweens))
		m.tweens = append(m.tweens, tweenSlot{})
	}
	tw := &m.tweens[slotIdx]
	gen := tw.gen + 1
	if gen == 0 {
		gen = 1
	}
	active := !spec.Instant && !m.reducedMotion && (spec.Duration > 0 || spec.Delay > 0 || spec.Repeat < 0)
	initVal := from
	if !active {
		if !(spec.Repeat < 0 && (spec.Reverse || spec.CurveKind == CurveCosine)) {
			initVal = to
		}
		if onSettle != nil {
			m.pending = append(m.pending, settleTask{fn: onSettle})
			onSettle = nil
		}
	}
	*tw = tweenSlot{
		alive:    true,
		active:   active,
		gen:      gen,
		spec:     spec,
		from:     from,
		to:       to,
		value:    initVal,
		onSettle: onSettle,
	}
	if active {
		m.activeCount++
	} else {
		m.snapSeq++
	}
	m.mutateSeq++
	return TrackID{Kind: TrackTween, Gen: gen, Slot: slotIdx}
}

// RestartTween restarts an existing tween track cleanly from from toward to with spec.
func (m *Manager) RestartTween(id TrackID, spec TweenSpec, from, to float32, onSettle func()) bool {
	if m == nil || id.Kind != TrackTween || int(id.Slot) >= len(m.tweens) {
		return false
	}
	tw := &m.tweens[id.Slot]
	if !tw.alive || tw.gen != id.Gen {
		return false
	}
	from = sanitizeFloat32(from)
	to = sanitizeFloat32(to)
	if spec.Duration < 0 {
		spec.Duration = 0
	}
	if spec.Delay < 0 {
		spec.Delay = 0
	}
	for bi := range 4 {
		spec.Bezier[bi] = sanitizeFloat32(spec.Bezier[bi])
	}
	wasActive := tw.active
	active := !spec.Instant && !m.reducedMotion && (spec.Duration > 0 || spec.Delay > 0 || spec.Repeat < 0)
	tw.spec = spec
	tw.from = from
	tw.to = to
	tw.elapsed = 0
	tw.started = false
	if onSettle != nil {
		tw.onSettle = onSettle
	} else {
		tw.onSettle = nil
	}
	if !active {
		rest := to
		if spec.Repeat < 0 && (spec.Reverse || spec.CurveKind == CurveCosine) {
			rest = from
		}
		if tw.value != rest {
			m.snapSeq++
		}
		tw.value = rest
		tw.active = false
		if wasActive {
			m.activeCount--
		}
		if tw.onSettle != nil {
			fn := tw.onSettle
			tw.onSettle = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn})
		}
		if tw.observer != nil {
			fn := tw.observer
			tw.observer = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
		}
	} else {
		if tw.value != from {
			m.snapSeq++
		}
		tw.value = from
		tw.active = true
		if !wasActive {
			m.activeCount++
		}
	}
	m.mutateSeq++
	return true
}

// AnchorSleep anchors active delayed/ambient tweens to frame timestamp now right before
// an engine sleep timer is armed, so waking later advances elapsed by the full sleep duration.
func (m *Manager) AnchorSleep(now time.Duration) {
	if m == nil || m.activeCount == 0 {
		return
	}
	m.hasTime = true
	m.lastNow = now
	m.wasIdle = false
	for i := 1; i < len(m.tweens); i++ {
		tw := &m.tweens[i]
		if !tw.alive || !tw.active {
			continue
		}
		if !tw.started && (tw.spec.Delay > 0 || tw.spec.EffectiveFPS() > 0) {
			tw.started = true
		}
	}
}

// StopTween stops id immediately and sets its value to val cleanly.
func (m *Manager) StopTween(id TrackID, val float32) bool {
	return m.Snap(id, val)
}

// InspectTween returns playback state and timing metadata for a live tween track.
func (m *Manager) InspectTween(id TrackID) (TweenInfo, bool) {
	if m == nil || id.Kind != TrackTween || int(id.Slot) >= len(m.tweens) {
		return TweenInfo{}, false
	}
	tw := &m.tweens[id.Slot]
	if !tw.alive || tw.gen != id.Gen {
		return TweenInfo{}, false
	}
	var delayRem time.Duration
	inDelay := false
	if tw.active && tw.spec.Delay > 0 && tw.elapsed < tw.spec.Delay {
		inDelay = true
		delayRem = tw.spec.Delay - tw.elapsed
	}
	return TweenInfo{
		From:           tw.from,
		To:             tw.to,
		Value:          tw.value,
		Spec:           tw.spec,
		Elapsed:        tw.elapsed,
		Active:         tw.active,
		InDelay:        inDelay,
		DelayRemaining: delayRem,
		HasCustomCurve: tw.spec.Curve != nil,
	}, true
}

// PacingHint reports the aggregate target FPS or sleep delay across all active tracks.
func (m *Manager) PacingHint() PacingHint {
	if m == nil || m.activeCount == 0 {
		return PacingHint{}
	}
	for i := 1; i < len(m.springs); i++ {
		if m.springs[i].alive && m.springs[i].active {
			return PacingHint{FullRate: true}
		}
	}
	for i := 1; i < len(m.scrolls); i++ {
		if m.scrolls[i].alive && m.scrolls[i].active {
			return PacingHint{FullRate: true}
		}
	}
	for i := 1; i < len(m.transitions); i++ {
		if m.transitions[i].alive && m.transitions[i].active {
			return PacingHint{FullRate: true}
		}
	}
	for i := 1; i < len(m.steppers); i++ {
		if m.steppers[i].alive {
			return PacingHint{FullRate: true}
		}
	}
	var out PacingHint
	for i := 1; i < len(m.tweens); i++ {
		tw := &m.tweens[i]
		if !tw.alive || !tw.active {
			continue
		}
		if tw.spec.Delay > 0 && tw.elapsed < tw.spec.Delay {
			rem := tw.spec.Delay - tw.elapsed
			if out.WaitDelay == 0 || rem < out.WaitDelay {
				out.WaitDelay = rem
			}
			continue
		}
		fps := float64(tw.spec.EffectiveFPS())
		if fps <= 0 {
			return PacingHint{FullRate: true}
		}
		if fps > out.TargetFPS {
			out.TargetFPS = fps
		}
	}
	if out.TargetFPS > 0 || out.WaitDelay > 0 {
		out.AmbientOnly = true
	}
	return out
}

// RetargetTween restarts tw smoothly from its current value toward newTo.
func (m *Manager) RetargetTween(id TrackID, spec TweenSpec, newTo float32, onSettle func()) bool {
	if m == nil || id.Kind != TrackTween || int(id.Slot) >= len(m.tweens) {
		return false
	}
	tw := &m.tweens[id.Slot]
	if !tw.alive || tw.gen != id.Gen {
		return false
	}
	wasActive := tw.active
	tw.spec = spec
	if tw.spec.Duration < 0 {
		tw.spec.Duration = 0
	}
	if tw.spec.Delay < 0 {
		tw.spec.Delay = 0
	}
	for bi := range 4 {
		tw.spec.Bezier[bi] = sanitizeFloat32(tw.spec.Bezier[bi])
	}
	tw.from = tw.value
	tw.to = sanitizeFloat32(newTo)
	tw.elapsed = 0
	tw.started = false
	if onSettle != nil {
		tw.onSettle = onSettle
	}
	if tw.spec.Instant || m.reducedMotion || (tw.spec.Duration == 0 && tw.spec.Delay == 0 && tw.spec.Repeat >= 0) {
		if tw.value != tw.to {
			m.snapSeq++
		}
		tw.value = tw.to
		tw.active = false
		if wasActive {
			m.activeCount--
		}
		if tw.onSettle != nil {
			fn := tw.onSettle
			tw.onSettle = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn})
		}
		if tw.observer != nil {
			fn := tw.observer
			tw.observer = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
		}
	} else {
		tw.active = true
		if !wasActive {
			m.activeCount++
		}
	}
	m.mutateSeq++
	return true
}

// ReleaseTween frees a tween track slot.
func (m *Manager) ReleaseTween(id TrackID) bool {
	if m == nil || id.Kind != TrackTween || id.Slot == 0 || int(id.Slot) >= len(m.tweens) {
		return false
	}
	tw := &m.tweens[id.Slot]
	if !tw.alive || tw.gen != id.Gen {
		return false
	}
	if tw.active {
		m.activeCount--
	}
	m.mutateSeq++
	gen := tw.gen
	*tw = tweenSlot{gen: gen}
	m.freeTweens = append(m.freeTweens, id.Slot)
	return true
}

func (tw *tweenSlot) step(dt, rawDT time.Duration, reducedMotion bool) bool {
	if reducedMotion {
		target := tw.to
		if tw.spec.Repeat < 0 && (tw.spec.Reverse || tw.spec.CurveKind == CurveCosine) {
			target = tw.from
		}
		changed := tw.value != target
		tw.value = target
		tw.active = false
		return changed
	}

	stepDT := dt
	if tw.spec.Delay > 0 || tw.spec.EffectiveFPS() > 0 || tw.spec.Repeat < 0 {
		stepDT = rawDT
	}
	if !tw.started {
		tw.started = true
	} else if stepDT > 0 {
		tw.elapsed += stepDT
	}
	if tw.elapsed < tw.spec.Delay {
		return false
	}
	runElapsed := tw.elapsed - tw.spec.Delay
	dur := tw.spec.Duration
	if dur <= 0 {
		changed := tw.value != tw.to
		tw.value = tw.to
		tw.active = false
		return changed
	}

	cycle := int(runElapsed / dur)
	var u float64
	if tw.spec.Repeat >= 0 && cycle > tw.spec.Repeat {
		u = 1
		if tw.spec.Reverse && (tw.spec.Repeat&1 == 1) {
			u = 0
		}
		tw.active = false
	} else {
		rem := runElapsed - time.Duration(cycle)*dur
		u = float64(rem) / float64(dur)
		if tw.spec.Reverse && cycle%2 == 1 {
			u = 1 - u
		}
	}

	eased := evalTweenCurve(tw.spec, u)
	nextVal := tw.from + (tw.to-tw.from)*eased
	changed := nextVal != tw.value
	tw.value = nextVal
	return changed
}

func evalTweenCurve(spec TweenSpec, u float64) float32 {
	if u <= 0 {
		u = 0
	} else if u >= 1 {
		u = 1
	}
	if spec.Curve != nil {
		return sanitizeFloat32(spec.Curve(float32(u)))
	}
	if spec.CurveKind == CurveCosine {
		return float32(0.5 - 0.5*math.Cos(2*math.Pi*u))
	}
	bz := spec.Bezier
	if bz == ([4]float32{}) {
		return float32(u)
	}
	return float32(solveCubicBezier(float64(bz[0]), float64(bz[1]), float64(bz[2]), float64(bz[3]), u))
}

func solveCubicBezier(x1, y1, x2, y2, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	if math.Abs(x1-y1) < 1e-6 && math.Abs(x2-y2) < 1e-6 {
		return x
	}
	x1 = sanitizeFloat64(x1)
	y1 = sanitizeFloat64(y1)
	x2 = sanitizeFloat64(x2)
	y2 = sanitizeFloat64(y2)
	if !(x1 >= 0) {
		x1 = 0
	} else if x1 > 1 {
		x1 = 1
	}
	if !(x2 >= 0) {
		x2 = 0
	} else if x2 > 1 {
		x2 = 1
	}

	sampleX := func(t float64) float64 {
		it := 1 - t
		return 3*it*it*t*x1 + 3*it*t*t*x2 + t*t*t
	}
	sampleDX := func(t float64) float64 {
		it := 1 - t
		return 3*it*it*x1 + 6*it*t*(x2-x1) + 3*t*t*(1-x2)
	}
	sampleY := func(t float64) float64 {
		it := 1 - t
		return 3*it*it*t*y1 + 3*it*t*t*y2 + t*t*t
	}

	lo, hi := 0.0, 1.0
	t := x
	for range 8 {
		err := sampleX(t) - x
		if math.Abs(err) < 1e-6 {
			return sampleY(t)
		}
		if err < 0 {
			lo = t
		} else {
			hi = t
		}
		dx := sampleDX(t)
		if math.Abs(dx) > 1e-5 {
			nt := t - err/dx
			if nt > lo && nt < hi {
				t = nt
				continue
			}
		}
		t = 0.5 * (lo + hi)
	}
	return sampleY(t)
}
