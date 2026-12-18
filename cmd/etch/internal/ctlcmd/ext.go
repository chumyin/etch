package ctlcmd

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

func buildScreenshotCommand(rest []string, opts ctlCLIOpts) (string, error) {
	req := ctl.ScreenshotRequest{}
	if len(rest) > 1 && strings.HasPrefix(strings.TrimSpace(rest[1]), "{") {
		parsed, err := ctl.ParseScreenshotArgs(rest[1:], strings.Join(rest[1:], " "))
		if err != nil {
			return "", err
		}
		req = parsed
	} else {
		parsed, err := ctl.ParseScreenshotArgs(rest[1:], strings.Join(rest[1:], " "))
		if err != nil {
			return "", err
		}
		req = parsed
	}
	if opts.outPath != "" && req.Out == "" {
		req.Out = opts.outPath
	}
	if req.Out != "" {
		abs, err := filepath.Abs(req.Out)
		if err == nil {
			req.Out = abs
		}
	} else if !req.Inline && !opts.jsonOut {
		req.Out = filepath.Join(os.TempDir(), fmt.Sprintf("etch-shot-%d.png", time.Now().UnixMilli()))
	}
	b, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	return ctl.CmdScreenshot + " " + string(b), nil
}

func buildChainCommand(rest []string, opts ctlCLIOpts) (string, time.Duration, error) {
	var spec ctl.ChainSpec
	var stepRaw []string
	var specFile string
	var specJSON string
	continueOnErr := false
	vars := make(map[string]string)

	args := rest[1:]
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if !strings.HasPrefix(tok, "-") || tok == "-" {
			stepRaw = append(stepRaw, tok)
			continue
		}
		name, val, hasEq := strings.Cut(strings.TrimLeft(tok, "-"), "=")
		nextVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("chain: flag %s requires a value", tok)
			}
			i++
			return args[i], nil
		}
		switch strings.ToLower(name) {
		case "file", "f":
			v, err := nextVal()
			if err != nil {
				return "", 0, err
			}
			specFile = v
		case "spec", "json-spec":
			v, err := nextVal()
			if err != nil {
				return "", 0, err
			}
			specJSON = v
		case "continue-on-error":
			continueOnErr = true
		case "var":
			v, err := nextVal()
			if err != nil {
				return "", 0, err
			}
			k, vv, ok := strings.Cut(v, "=")
			if !ok || strings.TrimSpace(k) == "" {
				return "", 0, fmt.Errorf("chain: invalid --var %q (expected k=v)", v)
			}
			vars[strings.TrimSpace(k)] = vv
		case "do", "step":
			v, err := nextVal()
			if err != nil {
				return "", 0, err
			}
			stepRaw = append(stepRaw, v)
		case "timeout":
			v, err := nextVal()
			if err != nil {
				return "", 0, err
			}
			ms, err := parseDurationMS(v)
			if err != nil || ms <= 0 {
				return "", 0, fmt.Errorf("chain: invalid --timeout %q", v)
			}
			spec.TimeoutMS = ms
		default:
			return "", 0, fmt.Errorf("chain: unknown flag %q", tok)
		}
	}

	if specFile != "" {
		raw, err := os.ReadFile(specFile)
		if err != nil {
			return "", 0, fmt.Errorf("chain: read %s: %w", specFile, err)
		}
		if err := json.Unmarshal(raw, &spec); err != nil {
			return "", 0, fmt.Errorf("chain: parse %s: %w", specFile, err)
		}
	} else if specJSON != "" {
		if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
			return "", 0, fmt.Errorf("chain: parse --spec: %w", err)
		}
	} else if len(stepRaw) == 1 && strings.HasPrefix(strings.TrimSpace(stepRaw[0]), "{") {
		if err := json.Unmarshal([]byte(stepRaw[0]), &spec); err != nil {
			return "", 0, fmt.Errorf("chain: parse JSON spec: %w", err)
		}
		stepRaw = nil
	}

	for _, rawStep := range stepRaw {
		st, err := parseCLIChainStep(rawStep)
		if err != nil {
			return "", 0, err
		}
		spec.Steps = append(spec.Steps, st)
	}
	if len(spec.Steps) == 0 {
		return "", 0, errors.New("usage: etch ctl chain [--file spec.json] [--continue-on-error] [--var k=v] <step> [<step>...]")
	}
	if continueOnErr {
		f := false
		spec.StopOnErr = &f
	}
	if len(vars) > 0 {
		if spec.Vars == nil {
			spec.Vars = make(map[string]string, len(vars))
		}
		for k, v := range vars {
			spec.Vars[k] = v
		}
	}
	if opts.timeoutSet && spec.TimeoutMS == 0 {
		spec.TimeoutMS = int(opts.timeout.Milliseconds())
	}

	b, err := json.Marshal(spec)
	if err != nil {
		return "", 0, err
	}
	cmdTimeout := 30 * time.Second
	if spec.TimeoutMS > 0 {
		cmdTimeout = time.Duration(spec.TimeoutMS)*time.Millisecond + 5*time.Second
	}
	return ctl.CmdChain + " " + string(b), cmdTimeout, nil
}

func buildRuleCommand(rest []string, opts ctlCLIOpts) (cmdLine string, cmdTimeout time.Duration, waitDur time.Duration, hasWait bool, err error) {
	if len(rest) == 1 {
		return ctl.CmdRule + " list", 0, 0, false, nil
	}
	sub := strings.ToLower(rest[1])
	switch sub {
	case "list":
		if len(rest) > 2 {
			return "", 0, 0, false, errors.New("usage: etch ctl rule list")
		}
		return ctl.CmdRule + " list", 0, 0, false, nil
	case "clear":
		if len(rest) > 2 {
			return "", 0, 0, false, errors.New("usage: etch ctl rule clear")
		}
		return ctl.CmdRule + " clear", 0, 0, false, nil
	case "get", "enable", "disable", "remove", "rm", "del", "delete", "test", "fire":
		if len(rest) != 3 {
			return "", 0, 0, false, fmt.Errorf("usage: etch ctl rule %s <id>", sub)
		}
		if sub == "test" || sub == "fire" {
			return ctl.CmdRule + " " + sub + " " + rest[2], 30 * time.Second, 0, false, nil
		}
		return ctl.CmdRule + " " + sub + " " + rest[2], 0, 0, false, nil
	case "history":
		if len(rest) > 4 {
			return "", 0, 0, false, errors.New("usage: etch ctl rule history [id] [limit]")
		}
		return ctl.CmdRule + " " + strings.Join(rest[1:], " "), 0, 0, false, nil
	case "wait":
		if len(rest) < 3 || len(rest) > 4 {
			return "", 0, 0, false, errors.New("usage: etch ctl rule wait <id> [timeout]")
		}
		ms := 10000
		if len(rest) == 4 {
			parsed, perr := parseDurationMS(rest[3])
			if perr != nil || parsed <= 0 {
				return "", 0, 0, false, fmt.Errorf("rule wait: invalid timeout %q", rest[3])
			}
			ms = parsed
		}
		wd := time.Duration(ms) * time.Millisecond
		return fmt.Sprintf("%s wait %s %d", ctl.CmdRule, rest[2], ms), wd + 5*time.Second, 0, false, nil
	case "add":
		return buildRuleAddCommand(rest[2:], opts)
	default:
		return "", 0, 0, false, fmt.Errorf("unknown rule subcommand %q (expected add|list|get|enable|disable|rm|clear|history|test|wait)", rest[1])
	}
}

func buildRuleAddCommand(args []string, _ ctlCLIOpts) (cmdLine string, cmdTimeout time.Duration, waitDur time.Duration, hasWait bool, err error) {
	if len(args) == 1 && strings.HasPrefix(strings.TrimSpace(args[0]), "{") {
		compacted, cerr := compactJSONArg(args[0])
		if cerr != nil {
			return "", 0, 0, false, cerr
		}
		return ctl.CmdRule + " add " + compacted, 0, 0, false, nil
	}

	var spec ctl.RuleSpec
	var specFile string
	var posExpr []string
	var doSteps []string
	continueOnErr := false

	for i := 0; i < len(args); i++ {
		tok := args[i]
		if !strings.HasPrefix(tok, "-") || tok == "-" {
			posExpr = append(posExpr, tok)
			continue
		}
		name, val, hasEq := strings.Cut(strings.TrimLeft(tok, "-"), "=")
		nextVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("rule add: flag %s requires a value", tok)
			}
			i++
			return args[i], nil
		}
		switch strings.ToLower(name) {
		case "file", "f":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			specFile = v
		case "on", "when":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			spec.When = v
		case "event":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			spec.Event = v
		case "poll-cmd":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			spec.PollCmd = v
			if spec.Event == "" {
				spec.Event = "poll"
			}
		case "poll-ms", "poll":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			ms, derr := parseDurationMS(v)
			if derr != nil || ms < 0 {
				return "", 0, 0, false, fmt.Errorf("rule add: invalid --poll %q", v)
			}
			spec.PollMS = ms
		case "id":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			spec.ID = v
		case "name":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			spec.Name = v
		case "post-frames", "post":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			n, aerr := strconv.Atoi(v)
			if aerr != nil || n < 0 {
				return "", 0, 0, false, fmt.Errorf("rule add: invalid --post-frames %q", v)
			}
			spec.PostFrames = n
		case "debounce", "debounce-frames":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			n, aerr := strconv.Atoi(v)
			if aerr != nil || n < 0 {
				return "", 0, 0, false, fmt.Errorf("rule add: invalid --debounce %q", v)
			}
			spec.DebounceFrames = n
		case "cooldown":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			ms, derr := parseDurationMS(v)
			if derr != nil || ms < 0 {
				return "", 0, 0, false, fmt.Errorf("rule add: invalid --cooldown %q", v)
			}
			spec.CooldownMS = ms
		case "cooldown-frames":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			n, aerr := strconv.Atoi(v)
			if aerr != nil || n < 0 {
				return "", 0, 0, false, fmt.Errorf("rule add: invalid --cooldown-frames %q", v)
			}
			spec.CooldownFrames = n
		case "once":
			spec.MaxFires = 1
		case "max", "max-fires":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			n, aerr := strconv.Atoi(v)
			if aerr != nil || n < 0 {
				return "", 0, 0, false, fmt.Errorf("rule add: invalid --max %q", v)
			}
			spec.MaxFires = n
		case "include-cold":
			spec.IncludeCold = true
		case "disabled":
			spec.Disabled = true
		case "continue-on-error":
			continueOnErr = true
		case "do", "step", "action":
			v, perr := nextVal()
			if perr != nil {
				return "", 0, 0, false, perr
			}
			doSteps = append(doSteps, v)
		case "wait":
			hasWait = true
			if hasEq {
				ms, derr := parseDurationMS(val)
				if derr != nil || ms <= 0 {
					return "", 0, 0, false, fmt.Errorf("rule add: invalid --wait %q", val)
				}
				waitDur = time.Duration(ms) * time.Millisecond
			} else if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				if ms, derr := parseDurationMS(args[i+1]); derr == nil && ms > 0 {
					i++
					waitDur = time.Duration(ms) * time.Millisecond
				}
			}
			if waitDur <= 0 {
				waitDur = 10 * time.Second
			}
		default:
			return "", 0, 0, false, fmt.Errorf("rule add: unknown flag %q", tok)
		}
	}

	if specFile != "" {
		raw, rerr := os.ReadFile(specFile)
		if rerr != nil {
			return "", 0, 0, false, fmt.Errorf("rule add: read %s: %w", specFile, rerr)
		}
		if uerr := json.Unmarshal(raw, &spec); uerr != nil {
			return "", 0, 0, false, fmt.Errorf("rule add: parse %s: %w", specFile, uerr)
		}
	}
	if spec.When == "" && len(posExpr) > 0 {
		spec.When = strings.Join(posExpr, " ")
	}
	for _, rawStep := range doSteps {
		st, serr := parseCLIChainStep(rawStep)
		if serr != nil {
			return "", 0, 0, false, serr
		}
		spec.Actions = append(spec.Actions, st)
	}
	if len(spec.Actions) == 0 {
		return "", 0, 0, false, errors.New("rule add: at least one --do <action> (or actions in --file) is required")
	}
	if continueOnErr {
		f := false
		spec.StopOnErr = &f
	}
	if _, cerr := ctl.CompileRulePred(spec.Event, spec.When); cerr != nil && spec.Event != "poll" {
		return "", 0, 0, false, cerr
	}

	b, merr := json.Marshal(spec)
	if merr != nil {
		return "", 0, 0, false, merr
	}
	if hasWait {
		cmdTimeout = waitDur + 5*time.Second
	}
	return ctl.CmdRule + " add " + string(b), cmdTimeout, waitDur, hasWait, nil
}

// parseCLIChainStep parses a concise CLI step DSL into a ctl.ChainStep:
//
//	[id=<name>] [if:<pred> => | unless:<pred> =>] (<cmd> | wait:<dur> | wait-frames:<n> | wait-idle[:<dur>] | wait-until:<cmd>?<pred>[@<dur>])
func parseCLIChainStep(raw string) (ctl.ChainStep, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ctl.ChainStep{}, errors.New("chain step cannot be empty")
	}
	if strings.HasPrefix(s, "{") {
		var st ctl.ChainStep
		if err := json.Unmarshal([]byte(s), &st); err != nil {
			return ctl.ChainStep{}, fmt.Errorf("chain step JSON: %w", err)
		}
		return st, nil
	}

	var st ctl.ChainStep
	// Optional leading guard: "if:<pred> => <rest>" or "unless:<pred> => <rest>"
	for {
		low := strings.ToLower(s)
		if strings.HasPrefix(low, "if:") || strings.HasPrefix(low, "unless:") {
			idx := strings.Index(s, "=>")
			if idx < 0 {
				return ctl.ChainStep{}, fmt.Errorf("chain step guard requires '=>': %q", raw)
			}
			guardPart := strings.TrimSpace(s[:idx])
			s = strings.TrimSpace(s[idx+2:])
			if strings.HasPrefix(strings.ToLower(guardPart), "if:") {
				st.If = strings.TrimSpace(guardPart[3:])
			} else {
				st.Unless = strings.TrimSpace(guardPart[7:])
			}
			continue
		}
		if strings.HasPrefix(low, "[id=") {
			end := strings.IndexByte(s, ']')
			if end < 0 {
				return ctl.ChainStep{}, fmt.Errorf("chain step missing ']': %q", raw)
			}
			st.ID = strings.TrimSpace(s[4:end])
			s = strings.TrimSpace(s[end+1:])
			continue
		}
		break
	}

	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "wait:"):
		v := strings.TrimSpace(s[5:])
		ms, err := parseDurationMS(v)
		if err != nil || ms <= 0 {
			return ctl.ChainStep{}, fmt.Errorf("invalid wait duration %q", v)
		}
		st.WaitMS = ms
		return st, nil

	case strings.HasPrefix(low, "wait-frames:"):
		v := strings.TrimSpace(s[len("wait-frames:"):])
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return ctl.ChainStep{}, fmt.Errorf("invalid wait-frames count %q", v)
		}
		st.WaitFrames = n
		return st, nil

	case low == "wait-idle" || strings.HasPrefix(low, "wait-idle:"):
		ms := 5000
		if strings.HasPrefix(low, "wait-idle:") {
			v := strings.TrimSpace(s[len("wait-idle:"):])
			parsed, err := parseDurationMS(v)
			if err != nil || parsed <= 0 {
				return ctl.ChainStep{}, fmt.Errorf("invalid wait-idle timeout %q", v)
			}
			ms = parsed
		}
		st.WaitIdleMS = ms
		return st, nil

	case strings.HasPrefix(low, "wait-until:"):
		body := strings.TrimSpace(s[len("wait-until:"):])
		cmdPart, predPart, ok := strings.Cut(body, "?")
		if !ok || strings.TrimSpace(cmdPart) == "" || strings.TrimSpace(predPart) == "" {
			return ctl.ChainStep{}, fmt.Errorf("wait-until expects <cmd>?<pred>[@timeout], got %q", body)
		}
		timeoutMS := 5000
		if predOnly, tStr, hasAt := strings.Cut(predPart, "@"); hasAt {
			parsed, err := parseDurationMS(strings.TrimSpace(tStr))
			if err != nil || parsed <= 0 {
				return ctl.ChainStep{}, fmt.Errorf("invalid wait-until timeout %q", tStr)
			}
			timeoutMS = parsed
			predPart = predOnly
		}
		st.WaitUntil = &ctl.WaitUntilSpec{
			Cmd:       strings.TrimSpace(cmdPart),
			Predicate: strings.TrimSpace(predPart),
			TimeoutMS: timeoutMS,
		}
		return st, nil
	}

	st.Cmd = resolveScreenshotOutArg(s)
	return st, nil
}

func resolveScreenshotOutArg(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) < 2 {
		return cmd
	}
	head := strings.ToLower(fields[0])
	if head != ctl.CmdScreenshot && head != "shot" {
		return cmd
	}
	if head == "shot" {
		fields[0] = ctl.CmdScreenshot
	}
	for i := 1; i < len(fields); i++ {
		f := fields[i]
		if f == "-o" || f == "--out" {
			if i+1 < len(fields) {
				if abs, err := filepath.Abs(fields[i+1]); err == nil {
					fields[i+1] = abs
				}
				i++
			}
			continue
		}
		for _, pfx := range []string{"out=", "o=", "--out=", "-o="} {
			if strings.HasPrefix(strings.ToLower(f), pfx) {
				rawPath := f[len(pfx):]
				if abs, err := filepath.Abs(rawPath); err == nil {
					fields[i] = f[:len(pfx)] + abs
				}
				break
			}
		}
	}
	return strings.Join(fields, " ")
}

func parseDurationMS(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("empty duration")
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	return max(int(d.Milliseconds()), 1), nil
}
