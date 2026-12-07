package engine

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	backend "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

// EnvOverride overrides individual environment fields for dev testing without
// altering the OS display or system preferences.
type EnvOverride struct {
	Dark         *bool    `json:"dark,omitempty"`
	ReduceMotion *bool    `json:"reduce_motion,omitempty"`
	RightToLeft  *bool    `json:"right_to_left,omitempty"`
	HighContrast *bool    `json:"high_contrast,omitempty"`
	TextScale    *float64 `json:"text_scale,omitempty"`
	Scale        *float64 `json:"scale,omitempty"`
	Locale       *string  `json:"locale,omitempty"`
}

// MotionClockState reports the dev-mode virtual motion clock status.
type MotionClockState struct {
	TimeScale    float64 `json:"time_scale"`
	Paused       bool    `json:"paused"`
	VirtualNowNS int64   `json:"virtual_now_ns"`
}

// TraceEvent captures a single timestamped SurfaceEvent recorded for replay.
type TraceEvent struct {
	OffsetNS int64              `json:"offset_ns"`
	Event    input.SurfaceEvent `json:"event"`
}

// DebugRect specifies a screen-space DIP overlay outline rendered in the probe overlay chunk.
type DebugRect struct {
	Rect      geom.RectF `json:"rect"`
	Color     uint32     `json:"color,omitempty"`
	FillColor uint32     `json:"fill_color,omitempty"`
	Stroke    float32    `json:"stroke,omitempty"`
}

type surfaceDevState struct {
	mu sync.Mutex

	// Motion time-scaling / pause / step state.
	motionInit   bool
	motionPaused bool
	motionScale  float64
	lastRawTime  time.Duration
	virtualTime  time.Duration
	stepPending  bool

	// Environment overrides.
	hasRawEnv      bool
	rawEnv         content.Env
	override       EnvOverride
	hasEnvOverride bool
	applyingEnv    bool

	// Input trace recording.
	tracing    atomic.Bool
	traceStart time.Duration
	traceHasT0 bool
	traceBuf   []TraceEvent

	// Layout / element highlight debug rectangles.
	debugRects []DebugRect
	debugVer   uint64

	// Input dispatch diagnostics ring (allocated lazily inside ensureDev).
	inputRing      *inputDiagRing
	diagHitScratch []hit.Region

	// Cached offscreen screenshot renderer (nil until first screenshot).
	captureCache *backend.CaptureCache

	// Control plane unregistrations.
	ctlUnsubs []func()
}

func (s *Surface) ensureDev() *surfaceDevState {
	if s.dev == nil {
		s.dev = &surfaceDevState{
			motionScale: 1.0,
			inputRing:   &inputDiagRing{},
		}
	} else if s.dev.inputRing == nil {
		s.dev.inputRing = &inputDiagRing{}
	}
	return s.dev
}

func (d *surfaceDevState) setRawEnv(env content.Env) {
	d.mu.Lock()
	d.rawEnv = env
	d.hasRawEnv = true
	d.mu.Unlock()
}

func (d *surfaceDevState) hasAnyOverrideLocked() bool {
	return d.override.Dark != nil ||
		d.override.ReduceMotion != nil ||
		d.override.RightToLeft != nil ||
		d.override.HighContrast != nil ||
		d.override.TextScale != nil ||
		d.override.Scale != nil ||
		d.override.Locale != nil
}

func (d *surfaceDevState) applyEnvOverride(base content.Env) content.Env {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.hasEnvOverride {
		return base
	}
	out := base
	if d.override.Dark != nil {
		out.Dark = *d.override.Dark
	}
	if d.override.ReduceMotion != nil {
		out.Preferences.ReduceMotion = *d.override.ReduceMotion
	}
	if d.override.RightToLeft != nil {
		out.RightToLeft = *d.override.RightToLeft
	}
	if d.override.HighContrast != nil {
		out.Preferences.HighContrast = *d.override.HighContrast
	}
	if d.override.TextScale != nil && *d.override.TextScale > 0 {
		ts := *d.override.TextScale
		if ts < 0.5 {
			ts = 0.5
		} else if ts > 3.0 {
			ts = 3.0
		}
		out.Preferences.TextScale = ts
	}
	if d.override.Scale != nil && *d.override.Scale > 0 {
		out.Scale = *d.override.Scale
	}
	if d.override.Locale != nil {
		out.Locale = *d.override.Locale
	}
	return out
}

func (d *surfaceDevState) overrideMask() content.EnvMask {
	d.mu.Lock()
	defer d.mu.Unlock()
	var m content.EnvMask
	if d.override.Dark != nil {
		m |= content.EnvDark
	}
	if d.override.ReduceMotion != nil || d.override.HighContrast != nil || d.override.TextScale != nil {
		m |= content.EnvPreferences
	}
	if d.override.RightToLeft != nil {
		m |= content.EnvRightToLeft
	}
	if d.override.Scale != nil {
		m |= content.EnvScale
	}
	if d.override.Locale != nil {
		m |= content.EnvLocale
	}
	return m
}

func (d *surfaceDevState) mapAnimTime(raw time.Duration) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.motionInit {
		d.motionInit = true
		d.lastRawTime = raw
		d.virtualTime = raw
		if d.motionScale <= 0 {
			d.motionScale = 1.0
		}
		return d.virtualTime
	}
	if d.motionPaused {
		d.lastRawTime = raw
		return d.virtualTime
	}
	dt := raw - d.lastRawTime
	d.lastRawTime = raw
	if dt > 0 {
		scale := d.motionScale
		if scale <= 0 {
			scale = 1.0
		}
		d.virtualTime += time.Duration(float64(dt) * scale)
	}
	return d.virtualTime
}

func (d *surfaceDevState) isMotionPaused() bool {
	d.mu.Lock()
	paused := d.motionPaused
	if paused && d.stepPending {
		d.stepPending = false
		paused = false
	}
	d.mu.Unlock()
	return paused
}

func (d *surfaceDevState) recordTraceEvent(ev input.SurfaceEvent, now time.Duration) {
	d.mu.Lock()
	if !d.traceHasT0 {
		d.traceHasT0 = true
		d.traceStart = now
	}
	off := now - d.traceStart
	if off < 0 {
		off = 0
	}
	// Strip transient Drag pointers when cloning into trace buffer? Keep shallow copy of value fields.
	d.traceBuf = append(d.traceBuf, TraceEvent{
		OffsetNS: off.Nanoseconds(),
		Event:    ev,
	})
	d.mu.Unlock()
}

func (d *surfaceDevState) copyDebugRects(dst []DebugRect) ([]DebugRect, uint64) {
	d.mu.Lock()
	ver := d.debugVer
	dst = append(dst[:0], d.debugRects...)
	d.mu.Unlock()
	return dst, ver
}

// SetMotionTimeScale sets the virtual animation clock speed multiplier (clamped to [0.01, 16]).
func (s *Surface) SetMotionTimeScale(scale float64) {
	if s == nil || s.detached.Load() {
		return
	}
	if scale < 0.01 {
		scale = 0.01
	} else if scale > 16 {
		scale = 16
	}
	d := s.ensureDev()
	d.mu.Lock()
	d.motionScale = scale
	d.mu.Unlock()
}

// SetMotionPaused pauses or resumes L1 motion progression without discarding active animations.
func (s *Surface) SetMotionPaused(paused bool) {
	if s == nil || s.detached.Load() {
		return
	}
	d := s.ensureDev()
	d.mu.Lock()
	wasPaused := d.motionPaused
	d.motionPaused = paused
	if wasPaused && !paused {
		d.lastRawTime = s.nowFn()
	}
	d.mu.Unlock()
	if !paused {
		s.MarkDirty(input.DirtyMotion)
	}
}

// StepMotion advances the paused virtual animation clock by dt (defaults to ~16.67ms when <= 0)
// and schedules a single frame.
func (s *Surface) StepMotion(dt time.Duration) {
	if s == nil || s.detached.Load() {
		return
	}
	if dt <= 0 {
		dt = 16667 * time.Microsecond
	}
	d := s.ensureDev()
	d.mu.Lock()
	if !d.motionInit {
		d.motionInit = true
		d.lastRawTime = s.nowFn()
		d.virtualTime = d.lastRawTime
	}
	d.virtualTime += dt
	d.stepPending = true
	d.mu.Unlock()
	s.MarkDirty(input.DirtyMotion)
}

// MotionClockState returns the current dev motion clock settings.
func (s *Surface) MotionClockState() MotionClockState {
	if s == nil || s.dev == nil {
		return MotionClockState{TimeScale: 1.0}
	}
	s.dev.mu.Lock()
	st := MotionClockState{
		TimeScale:    s.dev.motionScale,
		Paused:       s.dev.motionPaused,
		VirtualNowNS: s.dev.virtualTime.Nanoseconds(),
	}
	s.dev.mu.Unlock()
	if st.TimeScale <= 0 {
		st.TimeScale = 1.0
	}
	return st
}

// SetEnvOverride merges override into the Surface's raw environment and triggers an env update.
func (s *Surface) SetEnvOverride(ov EnvOverride) {
	if s == nil || s.detached.Load() {
		return
	}
	d := s.ensureDev()
	d.mu.Lock()
	if !d.hasRawEnv {
		d.rawEnv = s.env
		d.hasRawEnv = true
	}
	if ov.Dark != nil {
		v := *ov.Dark
		d.override.Dark = &v
	}
	if ov.ReduceMotion != nil {
		v := *ov.ReduceMotion
		d.override.ReduceMotion = &v
	}
	if ov.RightToLeft != nil {
		v := *ov.RightToLeft
		d.override.RightToLeft = &v
	}
	if ov.HighContrast != nil {
		v := *ov.HighContrast
		d.override.HighContrast = &v
	}
	if ov.TextScale != nil && *ov.TextScale > 0 {
		v := *ov.TextScale
		d.override.TextScale = &v
	}
	if ov.Scale != nil && *ov.Scale > 0 {
		v := *ov.Scale
		d.override.Scale = &v
	}
	if ov.Locale != nil {
		v := *ov.Locale
		d.override.Locale = &v
	}
	d.hasEnvOverride = d.hasAnyOverrideLocked()
	raw := d.rawEnv
	d.mu.Unlock()

	mask := content.EnvDark | content.EnvPreferences | content.EnvRightToLeft | content.EnvScale | content.EnvLocale
	d.mu.Lock()
	d.applyingEnv = true
	d.mu.Unlock()
	s.handleEnvChanged(raw, mask)
	d.mu.Lock()
	d.applyingEnv = false
	d.mu.Unlock()
	s.markDirtyOnMain(content.DirtyTree|content.DirtyLayout|content.DirtyPaint, probe.WakeEnv)
}

// ClearEnvOverrides removes all active dev environment overrides and restores the raw OS environment.
func (s *Surface) ClearEnvOverrides() {
	if s == nil || s.dev == nil || s.detached.Load() {
		return
	}
	d := s.dev
	d.mu.Lock()
	if !d.hasEnvOverride {
		d.mu.Unlock()
		return
	}
	d.override = EnvOverride{}
	d.hasEnvOverride = false
	raw := d.rawEnv
	hasRaw := d.hasRawEnv
	d.mu.Unlock()
	if !hasRaw {
		raw = s.env
	}
	mask := content.EnvDark | content.EnvPreferences | content.EnvRightToLeft | content.EnvScale | content.EnvLocale
	s.handleEnvChanged(raw, mask)
	s.markDirtyOnMain(content.DirtyTree|content.DirtyLayout|content.DirtyPaint, probe.WakeEnv)
}

// EnvOverrides returns the currently active dev environment overrides.
func (s *Surface) EnvOverrides() EnvOverride {
	if s == nil || s.dev == nil {
		return EnvOverride{}
	}
	s.dev.mu.Lock()
	ov := s.dev.override
	s.dev.mu.Unlock()
	return ov
}

// StartTrace begins recording incoming input SurfaceEvents on s for deterministic replay.
func (s *Surface) StartTrace() {
	if s == nil || s.detached.Load() {
		return
	}
	d := s.ensureDev()
	d.mu.Lock()
	d.traceHasT0 = false
	d.traceStart = 0
	d.traceBuf = d.traceBuf[:0]
	d.tracing.Store(true)
	d.mu.Unlock()
}

// StopTrace stops recording and returns a copy of the captured TraceEvents.
func (s *Surface) StopTrace() []TraceEvent {
	if s == nil || s.dev == nil {
		return nil
	}
	d := s.dev
	d.tracing.Store(false)
	d.mu.Lock()
	out := make([]TraceEvent, len(d.traceBuf))
	copy(out, d.traceBuf)
	d.mu.Unlock()
	return out
}

// TraceStatus reports whether trace recording is active and how many events are buffered.
func (s *Surface) TraceStatus() (recording bool, count int) {
	if s == nil || s.dev == nil {
		return false, 0
	}
	recording = s.dev.tracing.Load()
	s.dev.mu.Lock()
	count = len(s.dev.traceBuf)
	s.dev.mu.Unlock()
	return recording, count
}

// ReplayTrace dispatches recorded TraceEvents into s with monotonic relative timestamps.
func (s *Surface) ReplayTrace(events []TraceEvent) {
	if s == nil || s.detached.Load() || len(events) == 0 {
		return
	}
	baseNow := s.nowFn()
	for _, te := range events {
		ev := te.Event
		ev.Timestamp = baseNow + time.Duration(te.OffsetNS)*time.Nanosecond
		s.DispatchEvent(ev)
	}
}

// SetDebugRects updates the dev overlay highlight rectangles rendered on top of the scene.
func (s *Surface) SetDebugRects(rects []DebugRect) {
	if s == nil || s.detached.Load() {
		return
	}
	if len(rects) == 0 && s.dev == nil {
		return
	}
	d := s.ensureDev()
	d.mu.Lock()
	d.debugRects = append(d.debugRects[:0], rects...)
	d.debugVer++
	d.mu.Unlock()
	s.MarkDirty(input.DirtyPaint)
}

func (s *Surface) detachDev() {
	if s == nil || s.dev == nil {
		return
	}
	d := s.dev
	d.tracing.Store(false)
	d.mu.Lock()
	unsubs := append([]func(){}, d.ctlUnsubs...)
	d.ctlUnsubs = nil
	cc := d.captureCache
	d.captureCache = nil
	d.debugRects = nil
	d.traceBuf = nil
	d.inputRing = nil
	d.diagHitScratch = nil
	d.mu.Unlock()
	if cc != nil {
		cc.Close()
	}
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
	s.dev = nil
}

func (s *Surface) runOnSurface(fn func() (any, error)) (any, error) {
	if s == nil || s.detached.Load() {
		return nil, errors.New("engine: surface detached")
	}
	if post := s.postFn(); post != nil {
		type result struct {
			v   any
			err error
		}
		ch := make(chan result, 1)
		post(func() {
			if s.detached.Load() {
				ch <- result{err: errors.New("engine: surface detached")}
				return
			}
			v, err := fn()
			ch <- result{v: v, err: err}
		})
		select {
		case res := <-ch:
			return res.v, res.err
		case <-time.After(1500 * time.Millisecond):
			return nil, errors.New("engine: main thread control request timed out")
		}
	}
	return fn()
}

func (s *Surface) attachDevControl() {
	if s == nil || s.detached.Load() || ctl.Active() == nil {
		return
	}
	d := s.ensureDev()
	d.mu.Lock()
	alreadyRegistered := len(d.ctlUnsubs) > 0
	d.mu.Unlock()
	if alreadyRegistered {
		return
	}

	var unsubs []func()
	if s.rt != nil {
		rt := s.rt
		unsubs = append(unsubs, ctl.RegisterHooks(ctl.Hooks{
			Info: func() ctl.RuntimeInfo {
				return ctl.RuntimeInfo{
					Backend:  rt.Backend,
					Surfaces: rt.Surfaces(),
				}
			},
			SnapshotMemory: func(includeGC bool) probe.MemSample {
				return rt.SnapshotMemory(includeGC)
			},
		}))
	}

	unsubs = append(unsubs, ctl.RegisterCommand("env", func(args []string) (any, error) {
		return s.handleCtlEnv(args)
	}))
	unsubs = append(unsubs, ctl.RegisterCommand("motion", func(args []string) (any, error) {
		return s.handleCtlMotion(args)
	}))
	unsubs = append(unsubs, ctl.RegisterRawCommand("trace", func(args []string, rawArgs string) (any, error) {
		return s.handleCtlTrace(args, rawArgs)
	}))
	unsubs = append(unsubs, ctl.RegisterCommand(ctl.CmdInput, func(args []string) (any, error) {
		return s.handleCtlInput(args)
	}))
	unsubs = append(unsubs, ctl.RegisterCommand(ctl.CmdL1, func(_ []string) (any, error) {
		return s.runOnSurface(func() (any, error) {
			return s.DevL1State(), nil
		})
	}))
	unsubs = append(unsubs, ctl.RegisterRawCommand(ctl.CmdScreenshot, func(args []string, rawArgs string) (any, error) {
		return s.handleCtlScreenshot(args, rawArgs)
	}))

	d.mu.Lock()
	if s.detached.Load() {
		d.mu.Unlock()
		for _, fn := range unsubs {
			fn()
		}
		return
	}
	d.ctlUnsubs = append(d.ctlUnsubs, unsubs...)
	d.mu.Unlock()
}

type envStatusView struct {
	Dark         bool    `json:"dark"`
	ReduceMotion bool    `json:"reduce_motion"`
	RightToLeft  bool    `json:"right_to_left"`
	HighContrast bool    `json:"high_contrast"`
	TextScale    float64 `json:"text_scale,omitempty"`
	Scale        float64 `json:"scale"`
	Locale       string  `json:"locale"`
}

func (s *Surface) currentEnvView() envStatusView {
	ts := s.env.Preferences.TextScale
	if ts <= 0 {
		ts = 1.0
	}
	return envStatusView{
		Dark:         s.env.Dark,
		ReduceMotion: s.env.Preferences.ReduceMotion,
		RightToLeft:  s.env.RightToLeft,
		HighContrast: s.env.Preferences.HighContrast,
		TextScale:    ts,
		Scale:        s.env.Scale,
		Locale:       s.env.Locale,
	}
}

func (s *Surface) handleCtlEnv(args []string) (any, error) {
	sub := "get"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "get", "status":
		return s.runOnSurface(func() (any, error) {
			return s.currentEnvView(), nil
		})
	case "reset", "clear":
		return s.runOnSurface(func() (any, error) {
			s.ClearEnvOverrides()
			return s.currentEnvView(), nil
		})
	case "set":
		if len(args) < 2 {
			return nil, errors.New("usage: env set <key=value|dark|light|rtl|ltr|reduce-motion|contrast|scale|locale> ...")
		}
		ov, err := parseEnvOverrideArgs(args[1:])
		if err != nil {
			return nil, err
		}
		return s.runOnSurface(func() (any, error) {
			s.SetEnvOverride(ov)
			return s.currentEnvView(), nil
		})
	default:
		ov, err := parseEnvOverrideArgs(args)
		if err != nil {
			return nil, fmt.Errorf("unknown env subcommand %q (%v)", sub, err)
		}
		return s.runOnSurface(func() (any, error) {
			s.SetEnvOverride(ov)
			return s.currentEnvView(), nil
		})
	}
}

func parseEnvOverrideArgs(args []string) (EnvOverride, error) {
	var ov EnvOverride
	for i := 0; i < len(args); i++ {
		tok := strings.TrimSpace(args[i])
		if tok == "" {
			continue
		}
		if eq := strings.IndexByte(tok, '='); eq > 0 {
			k := strings.ToLower(strings.TrimSpace(tok[:eq]))
			v := strings.TrimSpace(tok[eq+1:])
			if err := applyEnvKV(&ov, k, v); err != nil {
				return EnvOverride{}, err
			}
			continue
		}
		low := strings.ToLower(tok)
		if i+1 < len(args) {
			if _, perr := strconv.ParseBool(strings.TrimSpace(args[i+1])); perr == nil {
				switch low {
				case "dark", "rtl", "right_to_left", "reduce-motion", "reduce_motion", "reducemotion", "contrast", "high-contrast", "high_contrast":
					if err := applyEnvKV(&ov, low, strings.TrimSpace(args[i+1])); err != nil {
						return EnvOverride{}, err
					}
					i++
					continue
				}
			}
		}
		switch low {
		case "dark":
			b := true
			ov.Dark = &b
		case "light":
			b := false
			ov.Dark = &b
		case "rtl":
			b := true
			ov.RightToLeft = &b
		case "ltr":
			b := false
			ov.RightToLeft = &b
		case "reduce-motion", "reduce_motion", "reducemotion":
			b := true
			ov.ReduceMotion = &b
		case "contrast", "high-contrast", "high_contrast":
			b := true
			ov.HighContrast = &b
		case "scale", "locale", "text-scale", "text_scale", "textscale":
			if i+1 >= len(args) {
				return EnvOverride{}, fmt.Errorf("missing value for %s", tok)
			}
			i++
			if err := applyEnvKV(&ov, low, args[i]); err != nil {
				return EnvOverride{}, err
			}
		default:
			return EnvOverride{}, fmt.Errorf("unrecognized env option %q", tok)
		}
	}
	return ov, nil
}

func applyEnvKV(ov *EnvOverride, k, v string) error {
	switch k {
	case "dark":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}
		ov.Dark = &b
	case "rtl", "right_to_left":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}
		ov.RightToLeft = &b
	case "reduce_motion", "reduce-motion", "reducemotion":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}
		ov.ReduceMotion = &b
	case "contrast", "high_contrast", "high-contrast":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}
		ov.HighContrast = &b
	case "scale":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return fmt.Errorf("invalid scale %q", v)
		}
		ov.Scale = &f
	case "text_scale", "text-scale", "textscale":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return fmt.Errorf("invalid text_scale %q", v)
		}
		ov.TextScale = &f
	case "locale":
		ov.Locale = &v
	default:
		return fmt.Errorf("unknown env key %q", k)
	}
	return nil
}

func (s *Surface) handleCtlMotion(args []string) (any, error) {
	sub := "get"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "get", "status":
		return s.MotionClockState(), nil
	case "pause":
		return s.runOnSurface(func() (any, error) {
			s.SetMotionPaused(true)
			return s.MotionClockState(), nil
		})
	case "resume":
		return s.runOnSurface(func() (any, error) {
			s.SetMotionPaused(false)
			return s.MotionClockState(), nil
		})
	case "scale":
		if len(args) < 2 {
			return nil, errors.New("usage: motion scale <factor>")
		}
		f, err := strconv.ParseFloat(args[1], 64)
		if err != nil {
			return nil, fmt.Errorf("invalid scale %q: %w", args[1], err)
		}
		return s.runOnSurface(func() (any, error) {
			s.SetMotionTimeScale(f)
			return s.MotionClockState(), nil
		})
	case "step":
		dt := 16667 * time.Microsecond
		if len(args) > 1 {
			ms, err := strconv.ParseFloat(args[1], 64)
			if err != nil || ms <= 0 {
				return nil, fmt.Errorf("invalid step ms %q", args[1])
			}
			dt = time.Duration(ms * float64(time.Millisecond))
		}
		return s.runOnSurface(func() (any, error) {
			s.StepMotion(dt)
			return s.MotionClockState(), nil
		})
	default:
		return nil, fmt.Errorf("unknown motion subcommand %q", sub)
	}
}

func (s *Surface) handleCtlTrace(args []string, rawArgs string) (any, error) {
	sub := "status"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "status":
		rec, cnt := s.TraceStatus()
		return map[string]any{"recording": rec, "count": cnt}, nil
	case "start":
		s.StartTrace()
		rec, cnt := s.TraceStatus()
		return map[string]any{"recording": rec, "count": cnt}, nil
	case "stop":
		events := s.StopTrace()
		return map[string]any{"recording": false, "count": len(events), "events": events}, nil
	case "replay":
		var payloadEvents []TraceEvent
		hasPayload := false
		if len(args) > 1 {
			rest := ""
			if idx := strings.Index(strings.ToLower(rawArgs), "replay"); idx >= 0 {
				rest = strings.TrimSpace(rawArgs[idx+len("replay"):])
			} else {
				rest = strings.TrimSpace(strings.Join(args[1:], " "))
			}
			if rest != "" {
				var err error
				payloadEvents, err = parseTraceReplayPayload([]byte(rest))
				if err != nil {
					return nil, fmt.Errorf("trace replay: %w", err)
				}
				hasPayload = true
			}
		}
		return s.runOnSurface(func() (any, error) {
			if hasPayload {
				s.ReplayTrace(payloadEvents)
				return map[string]any{"replayed": len(payloadEvents)}, nil
			}
			d := s.dev
			if d == nil {
				return map[string]any{"replayed": 0}, nil
			}
			d.mu.Lock()
			buf := append([]TraceEvent(nil), d.traceBuf...)
			d.mu.Unlock()
			s.ReplayTrace(buf)
			return map[string]any{"replayed": len(buf)}, nil
		})
	default:
		return nil, fmt.Errorf("unknown trace subcommand %q", sub)
	}
}

func parseTraceReplayPayload(raw []byte) ([]TraceEvent, error) {
	var arr []TraceEvent
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr, nil
	}
	var wrap struct {
		Events []TraceEvent `json:"events"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, err
	}
	return wrap.Events, nil
}

type surfaceScreenshotCapture struct {
	rgba     []byte
	stride   int
	fullW    int
	fullH    int
	scale    float32
	backend  string
	frameSeq uint64
	renderMS float64
}

func (s *Surface) handleCtlScreenshot(args []string, rawArgs string) (any, error) {
	req, err := ctl.ParseScreenshotArgs(args, rawArgs)
	if err != nil {
		return nil, err
	}

	var nodeBounds *ctl.Rect
	if req.NodeID > 0 {
		rect, ok, berr := ctl.ResolveNodeBounds(req.NodeID)
		if berr != nil {
			return nil, fmt.Errorf("screenshot node %d: %w", req.NodeID, berr)
		}
		if !ok {
			return nil, fmt.Errorf("screenshot: node %d not found", req.NodeID)
		}
		nodeBounds = &rect
	}

	rawCap, err := s.runOnSurface(func() (any, error) {
		if s.sc == nil {
			return nil, errors.New("screenshot: surface scene unavailable")
		}
		vp := s.viewport
		sc := s.scale
		if sc <= 0 {
			sc = 1
		}
		w, h := vp.Dx(), vp.Dy()
		if w <= 0 || h <= 0 {
			return nil, errors.New("screenshot: surface viewport is empty")
		}
		targetScale := sc
		if req.Scale > 0 && req.Scale != sc {
			targetScale = req.Scale
			w = max(int(float64(w)*float64(targetScale)/float64(sc)+0.5), 1)
			h = max(int(float64(h)*float64(targetScale)/float64(sc)+0.5), 1)
		}
		targetVP := image.Rect(0, 0, w, h)
		frameSeq := s.frameSeq
		wantAuto := req.Backend == "" || strings.EqualFold(req.Backend, "auto")

		// Fast zero-render path when the live surface renderer already supports direct readback
		// and size/scale matches.
		if wantAuto && targetScale == sc && s.driver != nil && s.driver.Renderer() != nil {
			r := s.driver.Renderer()
			t0 := time.Now()
			if pix, stride, ok := backend.ReadbackDirect(r, w, h); ok {
				return surfaceScreenshotCapture{
					rgba:     pix,
					stride:   stride,
					fullW:    w,
					fullH:    h,
					scale:    targetScale,
					backend:  r.Caps().Backend.String(),
					frameSeq: frameSeq,
					renderMS: float64(time.Since(t0).Microseconds()) / 1000.0,
				}, nil
			}
		}

		// Non-destructive read-only plan snapshot when already compiled at matching viewport;
		// otherwise compile at the requested scale.
		var plan scene.FramePlan
		snapOK := false
		if targetScale == sc {
			plan, snapOK = s.sc.SnapshotPlan(targetVP, targetScale)
		}
		if !snapOK {
			compiled := s.sc.Compile(targetVP, targetScale, 0)
			if compiled == nil {
				return nil, errors.New("screenshot: failed to compile scene")
			}
			plan = *compiled
		}
		backend.MarkFullSyncPlan(&plan)

		var res gpu.Resources
		pref := strings.TrimSpace(req.Backend)
		if s.rt != nil {
			res = s.rt.Resources()
			if pref == "" && s.rt.Backend != "" {
				pref = s.rt.Backend
			}
		}
		d := s.ensureDev()
		d.mu.Lock()
		if d.captureCache == nil {
			d.captureCache = &backend.CaptureCache{}
		}
		cache := d.captureCache
		d.mu.Unlock()

		rgba, stride, usedBackend, renderDur, capErr := cache.CapturePlan(pref, &plan, res, w, h, targetScale)
		if capErr != nil {
			return nil, capErr
		}
		return surfaceScreenshotCapture{
			rgba:     rgba,
			stride:   stride,
			fullW:    w,
			fullH:    h,
			scale:    targetScale,
			backend:  usedBackend,
			frameSeq: frameSeq,
			renderMS: float64(renderDur.Microseconds()) / 1000.0,
		}, nil
	})
	if err != nil {
		return nil, err
	}
	cap := rawCap.(surfaceScreenshotCapture)

	// Encode PNG and write disk output OFF the main/UI thread.
	var cropArr *[4]float32
	if req.Crop != nil {
		arr := [4]float32{req.Crop.X, req.Crop.Y, req.Crop.W, req.Crop.H}
		cropArr = &arr
	}
	var nb *backend.CropRect
	if nodeBounds != nil {
		nb = &backend.CropRect{X: nodeBounds.X, Y: nodeBounds.Y, W: nodeBounds.W, H: nodeBounds.H}
	}
	cropPx, cropDIPRect, err := backend.ResolveCropRect(backend.CropRequest{
		NodeID: req.NodeID,
		Pad:    req.Pad,
		Crop:   cropArr,
		CropPx: req.CropPx,
	}, cap.fullW, cap.fullH, cap.scale, nb)
	if err != nil {
		return nil, err
	}
	var cropDIP *ctl.Rect
	if cropDIPRect != nil {
		cropDIP = &ctl.Rect{X: cropDIPRect.X, Y: cropDIPRect.Y, W: cropDIPRect.W, H: cropDIPRect.H}
	}
	pngBytes, shaHex, encodeDur, err := backend.EncodeScreenshotPNG(cap.rgba, cap.stride, cap.fullW, cap.fullH, cropPx)
	if err != nil {
		return nil, err
	}
	if req.Out != "" {
		if err := backend.WriteScreenshotFile(req.Out, pngBytes); err != nil {
			return nil, err
		}
	}

	res := ctl.ScreenshotResult{
		Path:       req.Out,
		Width:      cropPx.Dx(),
		Height:     cropPx.Dy(),
		FullWidth:  cap.fullW,
		FullHeight: cap.fullH,
		Scale:      cap.scale,
		Backend:    cap.backend,
		Format:     "png",
		Bytes:      len(pngBytes),
		SHA256:     shaHex,
		FrameSeq:   cap.frameSeq,
		NodeID:     req.NodeID,
		Crop:       cropDIP,
		RenderMS:   cap.renderMS,
		EncodeMS:   float64(encodeDur.Microseconds()) / 1000.0,
	}
	if req.Inline || req.Out == "" {
		if len(pngBytes) > backend.MaxInlinePNGBytes {
			return nil, fmt.Errorf("screenshot: inline PNG %d bytes exceeds %d limit; pass out=<path>", len(pngBytes), backend.MaxInlinePNGBytes)
		}
		res.PNGBase64 = base64.StdEncoding.EncodeToString(pngBytes)
	}
	return res, nil
}
