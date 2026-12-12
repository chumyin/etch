package rt

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/os/input"
)

type devEnvView struct {
	Dark         bool    `json:"dark"`
	ReduceMotion bool    `json:"reduce_motion"`
	RightToLeft  bool    `json:"right_to_left"`
	HighContrast bool    `json:"high_contrast"`
	TextScale    float64 `json:"text_scale,omitempty"`
	Scale        float64 `json:"scale"`
	Locale       string  `json:"locale,omitempty"`
	AccessOn     bool    `json:"access_on"`
}

type devMotionState struct {
	Paused        bool                `json:"paused"`
	TimeScale     float64             `json:"time_scale"`
	ReducedMotion bool                `json:"reduced_motion"`
	MotionActive  bool                `json:"motion_active"`
	TotalTracks   int                 `json:"total_tracks"`
	ActiveTracks  int                 `json:"active_tracks"`
	HoverLeases   int                 `json:"hover_leases"`
	Tracks        []ctl.L1MotionTrack `json:"tracks,omitempty"`
}

func parseDevBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "on", "yes":
		return true, nil
	case "off", "no":
		return false, nil
	default:
		return strconv.ParseBool(raw)
	}
}

func (s *Surface) handleCtlEnv(args []string) (any, error) {
	return s.runOnSurfaceCtl(func() (any, error) {
		if len(args) == 0 || strings.EqualFold(args[0], "get") {
			return s.snapshotEnvView(), nil
		}
		d := s.ensureDev()
		if len(args) == 1 && strings.EqualFold(args[0], "reset") {
			var resetEnv input.Env
			if d.hasBaseEnv {
				resetEnv = d.baseEnv
				if resetEnv.Scale <= 0 && d.baseScale > 0 {
					resetEnv.Scale = float64(d.baseScale)
				}
				d.hasBaseEnv = false
			} else if s.scale > 0 {
				resetEnv.Scale = float64(s.scale)
			}
			s.SetEnv(resetEnv, input.EnvAll)
			s.SetReducedMotion(resetEnv.Preferences.ReduceMotion)
			s.dirtyRender = true
			s.wake()
			return s.snapshotEnvView(), nil
		}
		if strings.EqualFold(args[0], "set") {
			args = args[1:]
			if len(args) == 0 {
				return nil, errors.New("usage: env <get|set <k> <v>|set <k=v>|reset>")
			}
		}
		if !d.hasBaseEnv {
			d.baseEnv = s.env
			d.baseScale = s.scale
			d.hasBaseEnv = true
		}
		env := s.env
		var mask input.EnvMask
		for i := 0; i < len(args); i++ {
			k, val, hasEq := strings.Cut(args[i], "=")
			key := strings.ToLower(k)
			if !hasEq {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("missing value for env key %q", key)
				}
				i++
				val = args[i]
			}
			isReset := strings.EqualFold(val, "reset")
			switch key {
			case "dark":
				if isReset {
					env.Dark = d.baseEnv.Dark
				} else {
					b, err := parseDevBool(val)
					if err != nil {
						return nil, err
					}
					env.Dark = b
				}
				mask |= input.EnvDark
			case "reduce-motion", "reduced-motion", "reduce_motion", "reduced_motion", "motion":
				if isReset {
					env.Preferences.ReduceMotion = d.baseEnv.Preferences.ReduceMotion
				} else {
					b, err := parseDevBool(val)
					if err != nil {
						return nil, err
					}
					env.Preferences.ReduceMotion = b
				}
				mask |= input.EnvPreferences
			case "high-contrast", "high_contrast", "contrast":
				if isReset {
					env.Preferences.HighContrast = d.baseEnv.Preferences.HighContrast
				} else {
					b, err := parseDevBool(val)
					if err != nil {
						return nil, err
					}
					env.Preferences.HighContrast = b
				}
				mask |= input.EnvPreferences
			case "rtl", "right_to_left", "right-to-left":
				if isReset {
					env.RightToLeft = d.baseEnv.RightToLeft
				} else {
					b, err := parseDevBool(val)
					if err != nil {
						return nil, err
					}
					env.RightToLeft = b
				}
				mask |= input.EnvRightToLeft
			case "text_scale", "text-scale":
				if isReset {
					env.Preferences.TextScale = d.baseEnv.Preferences.TextScale
				} else {
					f, err := strconv.ParseFloat(val, 64)
					if err != nil || f <= 0 {
						return nil, fmt.Errorf("invalid text_scale %q", val)
					}
					env.Preferences.TextScale = f
				}
				mask |= input.EnvPreferences
			case "scale":
				if isReset {
					if d.baseEnv.Scale > 0 {
						env.Scale = d.baseEnv.Scale
					} else if d.baseScale > 0 {
						env.Scale = float64(d.baseScale)
					}
				} else {
					f, err := strconv.ParseFloat(val, 64)
					if err != nil || f <= 0 {
						return nil, fmt.Errorf("invalid scale %q", val)
					}
					env.Scale = f
				}
				mask |= input.EnvScale
			case "locale":
				if isReset {
					env.Locale = d.baseEnv.Locale
				} else {
					env.Locale = strings.TrimSpace(val)
				}
				mask |= input.EnvLocale
			case "access", "accessibility":
				if isReset {
					env.AccessibilityOn = d.baseEnv.AccessibilityOn
				} else {
					b, err := parseDevBool(val)
					if err != nil {
						return nil, err
					}
					env.AccessibilityOn = b
				}
				mask |= input.EnvAccessibility
			default:
				return nil, fmt.Errorf("unknown env key %q", key)
			}
		}
		if mask != 0 {
			s.SetEnv(env, mask)
			s.dirtyRender = true
			s.wake()
		}
		return s.snapshotEnvView(), nil
	})
}

func (s *Surface) snapshotEnvView() devEnvView {
	return devEnvView{
		Dark:         s.env.Dark,
		ReduceMotion: s.env.Preferences.ReduceMotion || s.reducedMotion,
		RightToLeft:  s.env.RightToLeft,
		HighContrast: s.env.Preferences.HighContrast,
		TextScale:    s.env.Preferences.TextScale,
		Scale:        float64(s.scale),
		Locale:       s.env.Locale,
		AccessOn:     s.accessActive.Load(),
	}
}

func (s *Surface) handleCtlMotion(args []string) (any, error) {
	return s.runOnSurfaceCtl(func() (any, error) {
		for i := 0; i < len(args); i++ {
			raw := strings.TrimSpace(args[i])
			if raw == "" || strings.EqualFold(raw, "get") || strings.EqualFold(raw, "status") {
				continue
			}
			k, val, hasEq := strings.Cut(raw, "=")
			nextArg := func() (string, bool) {
				if hasEq {
					return val, true
				}
				if i+1 < len(args) {
					i++
					return args[i], true
				}
				return "", false
			}
			switch strings.ToLower(k) {
			case "pause":
				s.SetMotionPaused(true)
			case "resume", "play":
				s.SetMotionPaused(false)
			case "reset":
				s.ResetMotionClock()
			case "step":
				stepDur := 16666667 * time.Nanosecond
				if hasEq {
					if d, err := time.ParseDuration(val); err == nil {
						stepDur = d
					}
				} else if i+1 < len(args) {
					if d, err := time.ParseDuration(args[i+1]); err == nil {
						stepDur = d
						i++
					}
				}
				s.StepMotion(stepDur)
			case "scale":
				v, ok := nextArg()
				if !ok {
					return nil, errors.New("motion scale requires a float value")
				}
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					return nil, err
				}
				s.SetMotionScale(f)
			case "reduced", "reduce_motion", "reduce-motion", "reduced-motion":
				v, ok := nextArg()
				if !ok {
					v = "true"
				}
				b, err := parseDevBool(v)
				if err != nil {
					return nil, err
				}
				s.SetReducedMotion(b)
			default:
				return nil, fmt.Errorf("unknown motion subcommand %q", k)
			}
		}
		tracks := s.bank.inspectTracks()
		active := 0
		for _, t := range tracks {
			if t.Active {
				active++
			}
		}
		_, hoverLeases := s.bank.ActiveCounts()
		paused, timeScale := s.MotionClockState()
		return devMotionState{
			Paused:        paused,
			TimeScale:     timeScale,
			ReducedMotion: s.reducedMotion,
			MotionActive:  s.motionActive.Load(),
			TotalTracks:   len(tracks),
			ActiveTracks:  active,
			HoverLeases:   hoverLeases,
			Tracks:        tracks,
		}, nil
	})
}
