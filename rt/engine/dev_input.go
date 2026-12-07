package engine

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

func (s *Surface) nowDuration() time.Duration {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Duration(time.Now().UnixNano())
}

func (s *Surface) handleCtlInputRaw(args []string, rawArgs string) (any, error) {
	tokens, err := splitQuotedArgs(rawArgs)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return s.handleCtlInput(args)
	}
	verb := strings.ToLower(tokens[0])
	switch verb {
	case "log", "clear":
		return s.handleCtlInput(tokens)
	case "click", "rclick", "dblclick", "hover":
		return s.handleCtlPointerAction(verb, tokens[1:])
	case "type":
		return s.handleCtlTypeAction(tokens[1:], rawArgs)
	case "key":
		return s.handleCtlKeyAction(tokens[1:])
	case "scroll":
		return s.handleCtlScrollAction(tokens[1:])
	default:
		if _, perr := strconv.Atoi(tokens[0]); perr == nil || strings.HasPrefix(tokens[0], "--limit") {
			return s.handleCtlInput(tokens)
		}
		return nil, fmt.Errorf("unknown input subcommand %q (usage: input <click|rclick|dblclick|hover|type|key|scroll|log> ...)", tokens[0])
	}
}

func (s *Surface) handleCtlPointerAction(verb string, rest []string) (any, error) {
	x, y, match, err := resolvePointerTarget(rest)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", verb, err)
	}

	resAny, err := s.runOnSurface(func() (any, error) {
		ts := s.nowDuration()
		events := 0
		lastOutcome := input.OutcomeIgnored
		dispatch := func(ev input.SurfaceEvent) {
			events++
			if o := s.DispatchEvent(ev); o.Consumed() || lastOutcome == input.OutcomeIgnored {
				lastOutcome = o
			}
		}

		dispatch(input.SurfaceEvent{Kind: input.PointerMove, X: float64(x), Y: float64(y), Timestamp: ts})
		switch verb {
		case "hover":
		case "click":
			dispatch(input.SurfaceEvent{Kind: input.PointerDown, X: float64(x), Y: float64(y), Button: input.ButtonPrimary, Clicks: 1, Timestamp: ts + time.Millisecond})
			dispatch(input.SurfaceEvent{Kind: input.PointerUp, X: float64(x), Y: float64(y), Button: input.ButtonPrimary, Clicks: 1, Timestamp: ts + 16*time.Millisecond})
		case "rclick":
			dispatch(input.SurfaceEvent{Kind: input.PointerDown, X: float64(x), Y: float64(y), Button: input.ButtonSecondary, Clicks: 1, Timestamp: ts + time.Millisecond})
			dispatch(input.SurfaceEvent{Kind: input.PointerUp, X: float64(x), Y: float64(y), Button: input.ButtonSecondary, Clicks: 1, Timestamp: ts + 16*time.Millisecond})
		case "dblclick":
			dispatch(input.SurfaceEvent{Kind: input.PointerDown, X: float64(x), Y: float64(y), Button: input.ButtonPrimary, Clicks: 1, Timestamp: ts + time.Millisecond})
			dispatch(input.SurfaceEvent{Kind: input.PointerUp, X: float64(x), Y: float64(y), Button: input.ButtonPrimary, Clicks: 1, Timestamp: ts + 16*time.Millisecond})
			dispatch(input.SurfaceEvent{Kind: input.PointerDown, X: float64(x), Y: float64(y), Button: input.ButtonPrimary, Clicks: 2, Timestamp: ts + 32*time.Millisecond})
			dispatch(input.SurfaceEvent{Kind: input.PointerUp, X: float64(x), Y: float64(y), Button: input.ButtonPrimary, Clicks: 2, Timestamp: ts + 48*time.Millisecond})
		}
		s.RequestFrame(probe.WakeInput)
		return ctl.InputActionResult{
			Action:  verb,
			X:       x,
			Y:       y,
			NodeID:  match.NodeID,
			TestID:  match.TestID,
			Events:  events,
			Outcome: inputOutcomeName(lastOutcome),
		}, nil
	})
	return resAny, err
}

func (s *Surface) handleCtlTypeAction(tokens []string, rawArgs string) (any, error) {
	if len(tokens) == 0 {
		return nil, errors.New("usage: input type <text>")
	}
	text := strings.Join(tokens, " ")
	if len(tokens) == 1 {
		text = tokens[0]
	} else {
		// When multiple unquoted tokens arrived over TCP without quotes, preserve the exact remainder after "type".
		trimmed := strings.TrimSpace(rawArgs)
		if len(trimmed) >= 4 && strings.EqualFold(trimmed[:4], "type") {
			rem := strings.TrimLeft(trimmed[4:], " \t")
			if !(strings.HasPrefix(rem, `"`) || strings.HasPrefix(rem, `'`)) {
				text = rem
			}
		}
	}
	if text == "" {
		return nil, errors.New("usage: input type <text>")
	}

	resAny, err := s.runOnSurface(func() (any, error) {
		ts := s.nowDuration()
		o := s.DispatchEvent(input.SurfaceEvent{
			Kind:      input.TextInput,
			Text:      text,
			Timestamp: ts,
		})
		s.RequestFrame(probe.WakeInput)
		return ctl.InputActionResult{
			Action:  "type",
			Text:    text,
			Events:  1,
			Outcome: inputOutcomeName(o),
		}, nil
	})
	return resAny, err
}

func (s *Surface) handleCtlKeyAction(tokens []string) (any, error) {
	if len(tokens) != 1 {
		return nil, errors.New("usage: input key <combo> (e.g. Enter, cmd+s, ctrl+shift+k)")
	}
	combo := strings.TrimSpace(tokens[0])
	key, mods, err := parseKeyCombo(combo)
	if err != nil {
		return nil, err
	}
	txt := printableKeyText(key, mods)

	resAny, err := s.runOnSurface(func() (any, error) {
		ts := s.nowDuration()
		o1 := s.DispatchEvent(input.SurfaceEvent{
			Kind:      input.KeyPressed,
			Key:       key,
			Mods:      mods,
			Text:      txt,
			Timestamp: ts,
		})
		o2 := s.DispatchEvent(input.SurfaceEvent{
			Kind:      input.KeyReleased,
			Key:       key,
			Mods:      mods,
			Timestamp: ts + time.Millisecond,
		})
		outcome := o1
		if !o1.Consumed() && o2.Consumed() {
			outcome = o2
		}
		s.RequestFrame(probe.WakeInput)
		return ctl.InputActionResult{
			Action:  "key",
			Key:     combo,
			Events:  2,
			Outcome: inputOutcomeName(outcome),
		}, nil
	})
	return resAny, err
}

func (s *Surface) handleCtlScrollAction(tokens []string) (any, error) {
	var pos []string
	var targetTokens []string
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if strings.HasPrefix(tok, "--") {
			targetTokens = append(targetTokens, tok)
			if !strings.Contains(tok, "=") && i+1 < len(tokens) {
				i++
				targetTokens = append(targetTokens, tokens[i])
			}
			continue
		}
		pos = append(pos, tok)
	}
	if len(pos) != 2 {
		return nil, errors.New("usage: input scroll <dx> <dy> [--at <x>,<y>|--node <id>|--test-id <id>|--text <str>]")
	}
	dx, err := strconv.ParseFloat(pos[0], 64)
	if err != nil || math.IsNaN(dx) || math.IsInf(dx, 0) {
		return nil, fmt.Errorf("scroll: invalid dx %q", pos[0])
	}
	dy, err := strconv.ParseFloat(pos[1], 64)
	if err != nil || math.IsNaN(dy) || math.IsInf(dy, 0) {
		return nil, fmt.Errorf("scroll: invalid dy %q", pos[1])
	}

	var (
		hasTarget bool
		tx, ty    float32
		match     ctl.NodeTargetMatch
	)
	if len(targetTokens) > 0 {
		hasTarget = true
		tx, ty, match, err = resolvePointerTarget(targetTokens)
		if err != nil {
			return nil, fmt.Errorf("scroll: %w", err)
		}
	}

	resAny, err := s.runOnSurface(func() (any, error) {
		x, y := tx, ty
		if !hasTarget {
			vp := s.DIPViewport()
			x = float32(vp.W / 2)
			y = float32(vp.H / 2)
		}
		ts := s.nowDuration()
		s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: float64(x), Y: float64(y), Timestamp: ts})
		o := s.DispatchEvent(input.SurfaceEvent{
			Kind:      input.PointerScroll,
			X:         float64(x),
			Y:         float64(y),
			DX:        dx,
			DY:        dy,
			Precise:   true,
			Timestamp: ts + time.Millisecond,
		})
		s.RequestFrame(probe.WakeInput)
		return ctl.InputActionResult{
			Action:  "scroll",
			X:       x,
			Y:       y,
			DX:      float32(dx),
			DY:      float32(dy),
			NodeID:  match.NodeID,
			TestID:  match.TestID,
			Events:  2,
			Outcome: inputOutcomeName(o),
		}, nil
	})
	return resAny, err
}

func resolvePointerTarget(tokens []string) (float32, float32, ctl.NodeTargetMatch, error) {
	if len(tokens) == 0 {
		return 0, 0, ctl.NodeTargetMatch{}, errors.New("target required (<x> <y> | --node <id> | --test-id <id> | --text <str>)")
	}
	var (
		query ctl.NodeTargetQuery
		hasQ  bool
		pos   []string
	)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if !strings.HasPrefix(tok, "--") {
			pos = append(pos, tok)
			continue
		}
		name, val, hasEq := strings.Cut(strings.TrimPrefix(tok, "--"), "=")
		nextVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(tokens) {
				return "", fmt.Errorf("--%s requires a value", name)
			}
			i++
			return tokens[i], nil
		}
		switch strings.ToLower(name) {
		case "node":
			v, err := nextVal()
			if err != nil {
				return 0, 0, ctl.NodeTargetMatch{}, err
			}
			id, perr := strconv.ParseUint(v, 10, 64)
			if perr != nil || id == 0 {
				return 0, 0, ctl.NodeTargetMatch{}, fmt.Errorf("invalid --node %q", v)
			}
			query.NodeID = id
			hasQ = true
		case "test-id", "id":
			v, err := nextVal()
			if err != nil {
				return 0, 0, ctl.NodeTargetMatch{}, err
			}
			query.TestID = v
			hasQ = true
		case "text":
			v, err := nextVal()
			if err != nil {
				return 0, 0, ctl.NodeTargetMatch{}, err
			}
			query.Text = v
			hasQ = true
		case "label":
			v, err := nextVal()
			if err != nil {
				return 0, 0, ctl.NodeTargetMatch{}, err
			}
			query.Label = v
			hasQ = true
		case "at":
			v, err := nextVal()
			if err != nil {
				return 0, 0, ctl.NodeTargetMatch{}, err
			}
			parts := strings.Split(v, ",")
			if len(parts) != 2 {
				return 0, 0, ctl.NodeTargetMatch{}, fmt.Errorf("invalid --at %q (want x,y)", v)
			}
			pos = append(pos, strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
		default:
			return 0, 0, ctl.NodeTargetMatch{}, fmt.Errorf("unknown target flag --%s", name)
		}
	}

	if hasQ {
		if len(pos) > 0 {
			return 0, 0, ctl.NodeTargetMatch{}, fmt.Errorf("unexpected positional args %v alongside target selector", pos)
		}
		m, ok, err := ctl.ResolveNodeTarget(query)
		if err != nil {
			return 0, 0, ctl.NodeTargetMatch{}, err
		}
		if !ok {
			return 0, 0, ctl.NodeTargetMatch{}, errors.New("no matching visible UI node found")
		}
		r := m.ScreenBounds
		if r.W <= 0 || r.H <= 0 {
			r = m.Bounds
		}
		return r.X + r.W/2, r.Y + r.H/2, m, nil
	}

	if len(pos) == 1 && strings.Contains(pos[0], ",") {
		parts := strings.Split(pos[0], ",")
		if len(parts) == 2 {
			pos = []string{strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])}
		}
	}
	if len(pos) != 2 {
		return 0, 0, ctl.NodeTargetMatch{}, errors.New("expected coordinates <x> <y> or --node/--test-id/--text")
	}
	xf, err := strconv.ParseFloat(pos[0], 32)
	if err != nil || math.IsNaN(xf) || math.IsInf(xf, 0) {
		return 0, 0, ctl.NodeTargetMatch{}, fmt.Errorf("invalid x %q", pos[0])
	}
	yf, err := strconv.ParseFloat(pos[1], 32)
	if err != nil || math.IsNaN(yf) || math.IsInf(yf, 0) {
		return 0, 0, ctl.NodeTargetMatch{}, fmt.Errorf("invalid y %q", pos[1])
	}
	return float32(xf), float32(yf), ctl.NodeTargetMatch{}, nil
}

func parseKeyCombo(combo string) (input.Key, input.Modifiers, error) {
	if combo == "" {
		return input.KeyUnknown, 0, errors.New("empty key combo")
	}
	if combo == "+" {
		k, ok := input.KeyNamed("equal")
		if ok {
			return k, input.ModShift, nil
		}
	}
	parts := strings.Split(combo, "+")
	var mods input.Modifiers
	keyTok := parts[len(parts)-1]
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "cmd", "command", "super", "meta", "win":
			mods |= input.ModSuper
		case "ctrl", "control":
			mods |= input.ModCtrl
		case "alt", "opt", "option":
			mods |= input.ModAlt
		case "shift":
			mods |= input.ModShift
		default:
			return input.KeyUnknown, 0, fmt.Errorf("unknown key modifier %q", p)
		}
	}
	key, ok := input.KeyNamed(keyTok)
	if !ok {
		return input.KeyUnknown, 0, fmt.Errorf("unknown key %q", keyTok)
	}
	return key, mods, nil
}

func printableKeyText(key input.Key, mods input.Modifiers) string {
	if mods&(input.ModCtrl|input.ModAlt|input.ModSuper) != 0 {
		return ""
	}
	shift := mods&input.ModShift != 0
	if key >= input.KeyA && key <= input.KeyZ {
		r := rune('a' + int(key-input.KeyA))
		if shift {
			r = unicode.ToUpper(r)
		}
		return string(r)
	}
	if key >= input.Key0 && key <= input.Key9 && !shift {
		return string(rune('0' + int(key-input.Key0)))
	}
	if key == input.KeySpace {
		return " "
	}
	return ""
}

func splitQuotedArgs(raw string) ([]string, error) {
	var (
		out   []string
		cur   strings.Builder
		inTok bool
		quote rune
		esc   bool
	)
	for _, r := range raw {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
			inTok = true
		case quote != 0:
			if r == '\\' && quote == '"' {
				esc = true
				continue
			}
			if r == quote {
				quote = 0
				inTok = true
				continue
			}
			cur.WriteRune(r)
			inTok = true
		case r == '\\':
			esc = true
			inTok = true
		case r == '"' || r == '\'':
			quote = r
			inTok = true
		case unicode.IsSpace(r):
			if inTok {
				out = append(out, cur.String())
				cur.Reset()
				inTok = false
			}
		default:
			cur.WriteRune(r)
			inTok = true
		}
	}
	if esc || quote != 0 {
		return nil, errors.New("unterminated quote in input command")
	}
	if inTok {
		out = append(out, cur.String())
	}
	return out, nil
}

func inputOutcomeName(o input.EventOutcome) string {
	switch o {
	case input.OutcomeHandled:
		return "Handled"
	case input.OutcomeTextInput:
		return "TextInput"
	case input.OutcomeDeferred:
		return "Deferred"
	default:
		return "Ignored"
	}
}
