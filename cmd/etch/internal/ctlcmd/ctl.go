package ctlcmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/rt/probe/ctl"

	"github.com/ekesti/etch/cmd/etch/internal/term"
)

type ctlCLIOpts struct {
	addr        string
	jsonOut     bool
	noColor     bool
	limit       int
	limitSet    bool
	maxDepth    int
	maxChildren int
	filter      string
	outPath     string
	timeout     time.Duration
	timeoutSet  bool
	interactive bool
	flat        bool
	help        bool
}

func defaultCtlCLIOpts() ctlCLIOpts {
	return ctlCLIOpts{
		limit:       20,
		maxDepth:    -1,
		maxChildren: -1,
	}
}

func parseCtlArgs(args []string) (ctlCLIOpts, []string, error) {
	opts := defaultCtlCLIOpts()
	var pos []string

	for i := 0; i < len(args); i++ {
		a := args[i]
		// Do not intercept flags belonging to "raw <command...>".
		if len(pos) > 0 && strings.EqualFold(pos[0], "raw") {
			pos = append(pos, args[i:]...)
			break
		}

		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}

		name, val, hasEq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		nextVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("flag %s requires a value", a)
			}
			i++
			return args[i], nil
		}

		switch name {
		case "h", "help":
			opts.help = true
		case "addr":
			v, err := nextVal()
			if err != nil {
				return opts, nil, err
			}
			opts.addr = v
		case "json":
			opts.jsonOut = true
		case "no-color":
			opts.noColor = true
		case "i", "interactive":
			opts.interactive = true
		case "flat", "no-interactive":
			opts.flat = true
		case "filter":
			v, err := nextVal()
			if err != nil {
				return opts, nil, err
			}
			opts.filter = v
		case "o", "out":
			v, err := nextVal()
			if err != nil {
				return opts, nil, err
			}
			opts.outPath = v
		case "timeout":
			v, err := nextVal()
			if err != nil {
				return opts, nil, err
			}
			ms, derr := parseDurationMS(v)
			if derr != nil || ms <= 0 {
				return opts, nil, fmt.Errorf("invalid --timeout %q", v)
			}
			opts.timeout = time.Duration(ms) * time.Millisecond
			opts.timeoutSet = true
		case "limit":
			v, err := nextVal()
			if err != nil {
				return opts, nil, err
			}
			n, perr := strconv.Atoi(v)
			if perr != nil || n < 0 {
				return opts, nil, fmt.Errorf("invalid --limit %q", v)
			}
			opts.limit = n
			opts.limitSet = true
		case "depth":
			v, err := nextVal()
			if err != nil {
				return opts, nil, err
			}
			n, perr := strconv.Atoi(v)
			if perr != nil || n < 0 {
				return opts, nil, fmt.Errorf("invalid --depth %q", v)
			}
			opts.maxDepth = n
		case "max-children":
			v, err := nextVal()
			if err != nil {
				return opts, nil, err
			}
			n, perr := strconv.Atoi(v)
			if perr != nil || n < 0 {
				return opts, nil, fmt.Errorf("invalid --max-children %q", v)
			}
			opts.maxChildren = n
		default:
			if len(pos) > 0 {
				// Forward unknown command-specific flags directly to the ctl command.
				pos = append(pos, a)
				continue
			}
			return opts, nil, fmt.Errorf("unknown flag %q", a)
		}
	}
	return opts, pos, nil
}

func Run(args []string) int {
	return runWithIO(args, os.Stdin, os.Stdout, os.Stderr)
}

func runWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, rest, err := parseCtlArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "etch ctl: %v\n", err)
		return 2
	}
	if opts.help || len(rest) == 0 {
		printCtlUsage(stdout)
		if opts.help {
			return 0
		}
		return 2
	}

	sub := strings.ToLower(rest[0])
	switch sub {
	case "l1":
		sub = ctl.CmdL1State
		rest[0] = sub
	case "cap":
		sub = ctl.CmdFrameCapture
		rest[0] = sub
	case "shot":
		sub = ctl.CmdScreenshot
		rest[0] = sub
	case "when":
		sub = ctl.CmdRule
		rewritten := []string{ctl.CmdRule, "add"}
		if len(rest) > 1 && !strings.HasPrefix(rest[1], "-") && !strings.HasPrefix(strings.TrimSpace(rest[1]), "{") {
			rewritten = append(rewritten, "--on", rest[1])
			rewritten = append(rewritten, rest[2:]...)
		} else {
			rewritten = append(rewritten, rest[1:]...)
		}
		rest = rewritten
	}
	if sub == "raw" && len(rest) < 2 {
		fmt.Fprintln(stderr, "usage: etch ctl raw <command...>")
		return 2
	}

	var (
		cmdLine    string
		cmdTimeout time.Duration
		waitDur    time.Duration
		hasRuleWt  bool
	)
	if sub != "stream" {
		var uerr error
		switch sub {
		case ctl.CmdScreenshot:
			cmdLine, uerr = buildScreenshotCommand(rest, opts)
			cmdTimeout = 15 * time.Second
		case ctl.CmdChain:
			cmdLine, cmdTimeout, uerr = buildChainCommand(rest, opts)
		case ctl.CmdRule:
			cmdLine, cmdTimeout, waitDur, hasRuleWt, uerr = buildRuleCommand(rest, opts)
		default:
			cmdLine, uerr = buildCtlCommand(sub, rest, opts)
		}
		if uerr != nil {
			fmt.Fprintf(stderr, "etch ctl: %v\n", uerr)
			return 2
		}
	}

	addr := resolveCtlAddr(opts.addr)
	if addr == "" {
		fmt.Fprintln(stderr, "etch ctl: no active dev/probe session found (set --addr, ETCH_DEV_CTL, or start 'etch dev')")
		return 1
	}

	cl, err := ctl.Dial(addr)
	if err != nil {
		fmt.Fprintf(stderr, "etch ctl: dial %s: %v\n", addr, err)
		return 1
	}
	defer cl.Close()

	if opts.timeoutSet {
		cl.SetCommandTimeout(opts.timeout)
	} else if cmdTimeout > 0 {
		cl.SetCommandTimeout(cmdTimeout)
	}

	st := term.NewStyler(stdout, opts.noColor)
	width := 0
	if outFile, ok := stdout.(*os.File); ok {
		width, _ = term.Size(int(outFile.Fd()))
	}
	formatOpts := ctlFormatOpts{
		Limit:       opts.limit,
		MaxDepth:    opts.maxDepth,
		MaxChildren: opts.maxChildren,
		Filter:      opts.filter,
		Width:       width,
	}
	if (sub == ctl.CmdExplainInput || sub == ctl.CmdJankBundle || sub == ctl.CmdTasks) && len(rest) == 2 && !opts.limitSet {
		if n, perr := strconv.Atoi(rest[1]); perr == nil && n >= 0 {
			formatOpts.Limit = n
		}
	}

	if sub == "stream" {
		return runCtlStream(cl, rest[1:], opts.jsonOut, st, stdout, stderr)
	}

	resp, err := cl.Command(cmdLine)
	if err != nil {
		fmt.Fprintf(stderr, "etch ctl: %v\n", err)
		return 1
	}
	if !resp.OK {
		if opts.jsonOut {
			fmt.Fprintln(stderr, marshalJSONLine(resp))
		} else {
			fmt.Fprintf(stderr, "%s %s\n", st.BoldRed("etch ctl:"), resp.Error)
		}
		return 1
	}

	if hasRuleWt {
		var added ctl.RuleStatus
		if uerr := json.Unmarshal(resp.Data, &added); uerr != nil || added.ID == "" {
			fmt.Fprintf(stderr, "etch ctl: rule add response missing id: %v\n", uerr)
			return 1
		}
		waitLine := fmt.Sprintf("%s wait %s %d", ctl.CmdRule, added.ID, max(int(waitDur.Milliseconds()), 1000))
		resp, err = cl.Command(waitLine)
		if err != nil {
			fmt.Fprintf(stderr, "etch ctl: %v\n", err)
			return 1
		}
		if !resp.OK {
			if opts.jsonOut {
				fmt.Fprintln(stderr, marshalJSONLine(resp))
			} else {
				fmt.Fprintf(stderr, "%s %s\n", st.BoldRed("etch ctl:"), resp.Error)
			}
			return 1
		}
	}

	exitCode := 0
	if sub == ctl.CmdChain {
		var cr ctl.ChainResult
		if json.Unmarshal(resp.Data, &cr) == nil && !cr.OK {
			exitCode = 1
		}
	} else if sub == ctl.CmdRule && hasJSONKey(resp.Data, "fire_id", "chain") {
		var fr ctl.RuleFireRecord
		if json.Unmarshal(resp.Data, &fr) == nil && !fr.Chain.OK {
			exitCode = 1
		}
	}

	if opts.jsonOut {
		if sub == "trace" && len(rest) >= 2 && strings.EqualFold(rest[1], "stop") && opts.outPath != "" {
			if err := writeTraceOutFile(opts.outPath, resp.Data); err != nil {
				fmt.Fprintf(stderr, "etch ctl: write %s: %v\n", opts.outPath, err)
				return 1
			}
		}
		fmt.Fprintln(stdout, marshalJSONLine(resp))
		return exitCode
	}

	if sub == "trace" && len(rest) >= 2 && strings.EqualFold(rest[1], "stop") && opts.outPath != "" {
		if err := writeTraceOutFile(opts.outPath, resp.Data); err != nil {
			fmt.Fprintf(stderr, "etch ctl: write %s: %v\n", opts.outPath, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s %s\n", st.Green("wrote trace:"), opts.outPath)
		return 0
	}

	if sub == "tree" {
		var nodes []ctlTreeNode
		if err := json.Unmarshal(resp.Data, &nodes); err == nil {
			inFile, okIn := stdin.(*os.File)
			outFile, okOut := stdout.(*os.File)
			tty := okIn && okOut && term.IsTerminal(inFile) && term.IsTerminal(outFile)
			enterInteractive := opts.interactive || (!opts.flat && tty && len(nodes) > 25)
			if enterInteractive && !tty {
				fmt.Fprintln(stderr, "etch ctl: -i requested without TTY, falling back to formatted tree")
				enterInteractive = false
			}
			if enterInteractive {
				highlightFn := func(id uint64) {
					if id == 0 {
						_, _ = cl.Command("highlight off")
						return
					}
					_, _ = cl.Command(fmt.Sprintf("highlight %d", id))
				}
				refreshFn := func() ([]ctlTreeNode, error) {
					r, derr := cl.Command("tree")
					if derr != nil {
						return nil, derr
					}
					if !r.OK {
						return nil, errors.New(r.Error)
					}
					var fresh []ctlTreeNode
					if uerr := json.Unmarshal(r.Data, &fresh); uerr != nil {
						return nil, uerr
					}
					return fresh, nil
				}
				return runInteractiveTree(nodes, st, opts.filter, highlightFn, refreshFn)
			}
			fmt.Fprintln(stdout, formatTreeHuman(nodes, st, formatOpts))
			return 0
		}
	}

	fmt.Fprintln(stdout, formatCtlResponse(sub, resp.Data, st, formatOpts))
	return exitCode
}

func buildCtlCommand(sub string, rest []string, opts ctlCLIOpts) (string, error) {
	switch sub {
	case "reload":
		if len(rest) > 1 {
			return "reload_prepare " + strings.Join(rest[1:], " "), nil
		}
		return "reload_prepare", nil
	case "quit":
		return "app_quit", nil
	case "raw":
		return strings.Join(rest[1:], " "), nil
	case ctl.CmdCapabilities:
		if len(rest) > 1 {
			return "", errors.New("usage: etch ctl capabilities")
		}
		return ctl.CmdCapabilities, nil
	case ctl.CmdAuditLayout:
		if len(rest) > 1 {
			return "", errors.New("usage: etch ctl audit-layout")
		}
		return ctl.CmdAuditLayout, nil
	case ctl.CmdAuditIdle:
		if len(rest) > 1 {
			return "", errors.New("usage: etch ctl audit-idle")
		}
		return ctl.CmdAuditIdle, nil
	case ctl.CmdAuditParity:
		if len(rest) > 1 {
			return "", errors.New("usage: etch ctl audit-parity")
		}
		return ctl.CmdAuditParity, nil
	case ctl.CmdExplainInput:
		return buildLimitCommand(ctl.CmdExplainInput, rest, opts)
	case ctl.CmdExplainPixel:
		if len(rest) != 3 {
			return "", errors.New("usage: etch ctl explain-pixel <x> <y>")
		}
		if !isFiniteNumber(rest[1]) || !isFiniteNumber(rest[2]) {
			return "", fmt.Errorf("invalid coordinates %q %q (usage: etch ctl explain-pixel <x> <y>)", rest[1], rest[2])
		}
		return fmt.Sprintf("%s %s %s", ctl.CmdExplainPixel, rest[1], rest[2]), nil
	case ctl.CmdFrameCapture:
		if len(rest) > 2 {
			return "", errors.New("usage: etch ctl frame-capture [now|last|list|clear]")
		}
		if len(rest) == 2 {
			op := strings.ToLower(rest[1])
			switch op {
			case "now", "last", "list", "clear":
				return ctl.CmdFrameCapture + " " + op, nil
			default:
				return "", fmt.Errorf("unknown frame-capture op %q (usage: etch ctl frame-capture [now|last|list|clear])", rest[1])
			}
		}
		return ctl.CmdFrameCapture, nil
	case ctl.CmdJankBundle:
		return buildLimitCommand(ctl.CmdJankBundle, rest, opts)
	case ctl.CmdTasks:
		if len(rest) == 2 && strings.EqualFold(rest[1], "clear") {
			return ctl.CmdTasks + " clear", nil
		}
		if len(rest) > 2 {
			return "", errors.New("usage: etch ctl tasks [limit|clear]")
		}
		if len(rest) == 2 {
			n, err := strconv.Atoi(rest[1])
			if err != nil || n < 0 {
				return "", fmt.Errorf("invalid limit %q (usage: etch ctl tasks [limit|clear])", rest[1])
			}
			return fmt.Sprintf("%s %d", ctl.CmdTasks, n), nil
		}
		if opts.limitSet {
			return fmt.Sprintf("%s %d", ctl.CmdTasks, opts.limit), nil
		}
		return ctl.CmdTasks, nil
	case ctl.CmdNodeOverride:
		if len(rest) == 1 {
			return ctl.CmdNodeOverride, nil
		}
		op := strings.ToLower(rest[1])
		switch op {
		case "get":
			if len(rest) > 2 {
				return "", errors.New("usage: etch ctl node-override [get|set <json>|clear [id]]")
			}
			return ctl.CmdNodeOverride + " get", nil
		case "set":
			if len(rest) < 3 {
				return "", errors.New("usage: etch ctl node-override set <json>")
			}
			compacted, err := compactJSONArg(strings.Join(rest[2:], " "))
			if err != nil {
				return "", fmt.Errorf("node-override set: %w", err)
			}
			return ctl.CmdNodeOverride + " set " + compacted, nil
		case "clear":
			if len(rest) == 2 {
				return ctl.CmdNodeOverride + " clear", nil
			}
			if len(rest) == 3 {
				return ctl.CmdNodeOverride + " clear " + rest[2], nil
			}
			return "", errors.New("usage: etch ctl node-override clear [id]")
		default:
			return "", fmt.Errorf("unknown node-override op %q (usage: etch ctl node-override [get|set <json>|clear [id]])", rest[1])
		}
	case ctl.CmdVault:
		if len(rest) > 2 {
			return "", errors.New("usage: etch ctl vault [list|clear]")
		}
		if len(rest) == 2 {
			op := strings.ToLower(rest[1])
			switch op {
			case "list", "clear":
				return ctl.CmdVault + " " + op, nil
			default:
				return "", fmt.Errorf("unknown vault op %q (usage: etch ctl vault [list|clear])", rest[1])
			}
		}
		return ctl.CmdVault, nil
	case ctl.CmdDevMount:
		if len(rest) == 1 {
			return ctl.CmdDevMount, nil
		}
		op := strings.ToLower(rest[1])
		switch op {
		case "get":
			if len(rest) > 2 {
				return "", errors.New("usage: etch ctl dev-mount [get|set <json>]")
			}
			return ctl.CmdDevMount + " get", nil
		case "set":
			if len(rest) < 3 {
				return "", errors.New("usage: etch ctl dev-mount set <json>")
			}
			compacted, err := compactJSONArg(strings.Join(rest[2:], " "))
			if err != nil {
				return "", fmt.Errorf("dev-mount set: %w", err)
			}
			return ctl.CmdDevMount + " set " + compacted, nil
		default:
			return "", fmt.Errorf("unknown dev-mount op %q (usage: etch ctl dev-mount [get|set <json>])", rest[1])
		}
	case ctl.CmdCallsites:
		if len(rest) == 1 {
			return ctl.CmdCallsites + " status", nil
		}
		if len(rest) > 2 {
			return "", errors.New("usage: etch ctl callsites [on|off|status]")
		}
		op := strings.ToLower(rest[1])
		switch op {
		case "on", "off", "status":
			return ctl.CmdCallsites + " " + op, nil
		default:
			return "", fmt.Errorf("unknown callsites op %q (usage: etch ctl callsites [on|off|status])", rest[1])
		}
	case ctl.CmdWarnings:
		if len(rest) == 1 {
			return ctl.CmdWarnings, nil
		}
		if len(rest) == 2 && strings.EqualFold(rest[1], "clear") {
			return ctl.CmdWarnings + " clear", nil
		}
		return "", errors.New("usage: etch ctl warnings [clear]")
	case "trace":
		if len(rest) == 1 {
			return "trace status", nil
		}
		op := strings.ToLower(rest[1])
		if op == "replay" && len(rest) >= 3 {
			arg := strings.TrimSpace(rest[2])
			if arg != "" && !strings.HasPrefix(arg, "[") && !strings.HasPrefix(arg, "{") {
				if len(rest) > 3 {
					return "", errors.New("usage: etch ctl trace replay [<file.json>|<json>]")
				}
				raw, err := os.ReadFile(arg)
				if err != nil {
					return "", fmt.Errorf("trace replay read %s: %w", arg, err)
				}
				compacted, err := compactJSONArg(string(raw))
				if err != nil {
					return "", fmt.Errorf("trace replay %s: %w", arg, err)
				}
				return "trace replay " + compacted, nil
			}
			compacted, err := compactJSONArg(strings.Join(rest[2:], " "))
			if err != nil {
				return "", fmt.Errorf("trace replay: %w", err)
			}
			return "trace replay " + compacted, nil
		}
		return strings.Join(rest, " "), nil
	default:
		return strings.Join(rest, " "), nil
	}
}

func writeTraceOutFile(path string, data json.RawMessage) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, trimmed, "", "  "); err != nil {
		pretty.Reset()
		pretty.Write(trimmed)
	}
	pretty.WriteByte('\n')
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, pretty.Bytes(), 0o644)
}

func buildLimitCommand(name string, rest []string, opts ctlCLIOpts) (string, error) {
	if len(rest) > 2 {
		return "", fmt.Errorf("usage: etch ctl %s [limit]", name)
	}
	if len(rest) == 2 {
		n, err := strconv.Atoi(rest[1])
		if err != nil || n < 0 {
			return "", fmt.Errorf("invalid limit %q (usage: etch ctl %s [limit])", rest[1], name)
		}
		return fmt.Sprintf("%s %d", name, n), nil
	}
	if opts.limitSet {
		return fmt.Sprintf("%s %d", name, opts.limit), nil
	}
	return name, nil
}

func isFiniteNumber(s string) bool {
	v, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func compactJSONArg(raw string) (string, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(strings.TrimSpace(raw))); err != nil {
		return "", fmt.Errorf("invalid JSON payload: %w", err)
	}
	return buf.String(), nil
}

func marshalJSONLine(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		b, _ := json.Marshal(v)
		return string(b)
	}
	return strings.TrimRight(buf.String(), "\n")
}

type ctlStreamTick struct {
	Epoch   uint64            `json:"epoch"`
	LastSeq uint64            `json:"last_seq"`
	Summary ctlSummaryPayload `json:"summary"`
}

func runCtlStream(cl *ctl.Client, args []string, jsonOut bool, st term.Styler, stdout, stderr io.Writer) int {
	intervalMs := 250
	var sinceSeq uint64
	if len(args) > 0 {
		_, _ = fmt.Sscanf(args[0], "%d", &intervalMs)
	}
	if len(args) > 1 {
		_, _ = fmt.Sscanf(args[1], "%d", &sinceSeq)
	}
	if err := cl.StartStream(intervalMs, sinceSeq); err != nil {
		fmt.Fprintf(stderr, "etch ctl: stream: %v\n", err)
		return 1
	}
	for {
		resp, rerr := cl.ReadNext()
		if rerr != nil {
			return 0
		}
		if !resp.OK {
			fmt.Fprintf(stderr, "etch ctl: %s\n", resp.Error)
			return 1
		}
		if jsonOut {
			fmt.Fprintln(stdout, string(resp.Data))
			continue
		}
		var tick ctlStreamTick
		if err := json.Unmarshal(resp.Data, &tick); err != nil {
			fmt.Fprintln(stdout, string(resp.Data))
			continue
		}
		jankStr := st.Green(fmt.Sprintf("%d", tick.Summary.JankCount))
		if tick.Summary.JankCount > 0 {
			jankStr = st.BoldRed(fmt.Sprintf("%d", tick.Summary.JankCount))
		}
		fmt.Fprintf(stdout, "%s epoch=%d seq=%d frames=%d wakeups=%d p50=%s p95=%s max=%s jank=%s\n",
			st.Dim(time.Now().Format("15:04:05")),
			tick.Epoch,
			tick.LastSeq,
			tick.Summary.TotalFrames,
			tick.Summary.Wakeups,
			term.FormatDuration(tick.Summary.TotalP50),
			colorDuration(st, tick.Summary.TotalP95, 8*time.Millisecond, 16*time.Millisecond),
			colorDuration(st, tick.Summary.TotalMax, 12*time.Millisecond, 20*time.Millisecond),
			jankStr,
		)
	}
}

func resolveCtlAddr(flagAddr string) string {
	if a := strings.TrimSpace(flagAddr); a != "" {
		return a
	}
	if a := ctl.EnvAddr(); a != "" {
		return a
	}
	if wd, err := os.Getwd(); err == nil {
		if b, rerr := os.ReadFile(filepath.Join(wd, ".etch-dev.addr")); rerr == nil {
			if a := strings.TrimSpace(string(b)); a != "" {
				return a
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(os.TempDir(), "etch-dev.addr")); err == nil {
		if a := strings.TrimSpace(string(b)); a != "" {
			return a
		}
	}
	return ""
}

func printCtlUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: etch ctl [flags] <command> [args...]

Flags:
  --addr <addr>         Control server address (auto-discovers from env/.etch-dev.addr)
  --json                Print raw JSON responses instead of colorized human output
  --no-color            Disable ANSI colors
  --limit <n>           Max recent rows for frames/jank/scopes/lists (default 20, 0=all)
  --depth <n>           Max tree depth for 'tree' (0=unlimited, auto-trims >40 nodes)
  --max-children <n>    Max siblings per node in 'tree' (0=unlimited, auto-trims >40 nodes)
  --filter <substr>     Filter 'tree' nodes by kind, text, label, role, test_id, callsite, or id
  -o, --out <file>      Write output file (used by 'screenshot' and 'trace stop')
  --timeout <dur|ms>    Override command timeout (e.g. 5s, 2000ms)
  -i, --interactive     Open interactive TUI tree navigator (auto on TTY when >25 nodes)
  --flat                Force static trimmed output for 'tree' even on large TTY trees

Commands:
  ping                              Check control connection
  commands                          List all supported server commands
  capabilities                      Show supported DevTools host capabilities & commands
  status                            Show probe, trigger, capture, and runtime status
  summary [reset]                   Show P50/P95/max phase breakdown
  frames [sinceSeq]                 Dump recent frame records
  jank [sinceSeq]                   Dump recorded jank outlier frames
  jank-bundle [limit]               Show slow-frame phase breakdown and capture links
  scopes [sinceSeq]                 Dump scope rebuild attributions
  memory [gc]                       Snapshot atlas/image/GPU/Go heap memory
  overlay <off|damage|clips|rebuilds|layout|hits|all>
  mask <get|set|add|clear> <spec>   Configure probe telemetry mask
  env <get|set ...|reset>           Inspect or override Dark/RTL/Scale/ReduceMotion/Locale
  motion <get|pause|resume|scale <f>|step [ms]>
  tree                              Inspect live ui.View node tree & bounds (auto TUI if >25 nodes)
  pick <x> <y>                      Hit-pick and highlight UI element at (x, y)
  highlight <nodeID|off>            Highlight node bounds in live overlay
  audit-layout                      Audit live view tree for layout, clipping, and visibility issues
  audit-idle                        Check whether motions and dirty scopes have settled
  audit-parity                      Validate live FramePlan integrity and cross-backend pixel parity
  tasks [limit|clear]               Inspect active/recent scope-bound ui.Task goroutines & leaks
  callsites [on|off|status]         Toggle opt-in node creation source file:line attribution
  warnings [clear]                  Inspect deduplicated dev-mode warnings & hints
  explain-input [limit]             Show recent pointer/key dispatch & hit-stack attribution
  explain-pixel <x> <y>             Inspect L0 primitives, color, and L2 hits at pixel (x, y)
  frame-capture [now|last|list|clear]
                                    Capture or inspect L0 FramePlan layers, batches, and damage
  screenshot [-o <png>] [--node <id>] [--pad <dip>] [--crop <x,y,w,h>] [--backend <auto|metal|vulkan|software>] [--inline]
                                    Render & save PNG screenshot of live app without Screen Recording perms (alias: shot)
  chain [--file <spec.json>] [--continue-on-error] [--var k=v] <step>...
                                    Run sequential/conditional commands (steps: wait:50ms, wait-frames:2, wait-idle,
                                    wait-until:cmd?pred, if:prev.ok => cmd, unless:pred => cmd)
  rule <add|list|get|enable|disable|rm|clear|history|test|wait> ...
                                    Manage zero-overhead trigger rules for conditional capture & screenshots
  when <expr> [--post-frames <n>] [--cooldown <dur>] [--once] --do <step> [--wait [dur]]
                                    Shorthand for 'rule add' (e.g. when frame.jank --once --do "screenshot -o jank-{frame}.png")
  node-override [get|set <json>|clear [id]]
                                    Inspect, apply, or clear non-destructive live node overrides
  vault [list|clear]                List or clear preserved dev StateVault entries
  dev-mount [get|set <json>]        Inspect or configure DevTools workbench mount placement
  token <list|set <k> <v>|apply <json>>
  trace <start|stop [-o <file>]|status|replay [<file.json>|<json>]>
                                    Record, save, or replay deterministic input traces
  windows                           List open Etch windows & geometry
  stream [intervalMs] [sinceSeq]    Stream live probe telemetry ticks
  reload [stateFile]                Ask app to snapshot state and exit cleanly
  quit                              Ask running dev app to exit
  raw <command...>                  Send raw line to control server
`)
}
