package ctlcmd

import (
	"encoding/json"
	"errors"
	"fmt"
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
	maxDepth    int
	maxChildren int
	filter      string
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
	opts, rest, err := parseCtlArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch ctl: %v\n", err)
		return 2
	}
	if opts.help || len(rest) == 0 {
		printCtlUsage()
		if opts.help {
			return 0
		}
		return 2
	}

	addr := resolveCtlAddr(opts.addr)
	if addr == "" {
		fmt.Fprintln(os.Stderr, "etch ctl: no active dev/probe session found (set --addr, ETCH_DEV_CTL, or start 'etch dev')")
		return 1
	}

	cl, err := ctl.Dial(addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch ctl: dial %s: %v\n", addr, err)
		return 1
	}
	defer cl.Close()

	st := term.NewStyler(os.Stdout, opts.noColor)
	width, _ := term.Size(int(os.Stdout.Fd()))
	formatOpts := ctlFormatOpts{
		Limit:       opts.limit,
		MaxDepth:    opts.maxDepth,
		MaxChildren: opts.maxChildren,
		Filter:      opts.filter,
		Width:       width,
	}

	sub := strings.ToLower(rest[0])
	if sub == "stream" {
		return runCtlStream(cl, rest[1:], opts.jsonOut, st)
	}

	var cmdLine string
	switch sub {
	case "reload":
		if len(rest) > 1 {
			cmdLine = "reload_prepare " + strings.Join(rest[1:], " ")
		} else {
			cmdLine = "reload_prepare"
		}
	case "quit":
		cmdLine = "app_quit"
	case "raw":
		if len(rest) < 2 {
			fmt.Fprintln(os.Stderr, "usage: etch ctl raw <command...>")
			return 2
		}
		cmdLine = strings.Join(rest[1:], " ")
	default:
		cmdLine = strings.Join(rest, " ")
	}

	resp, err := cl.Command(cmdLine)
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch ctl: %v\n", err)
		return 1
	}
	if !resp.OK {
		if opts.jsonOut {
			b, _ := json.Marshal(resp)
			fmt.Fprintln(os.Stderr, string(b))
		} else {
			fmt.Fprintf(os.Stderr, "%s %s\n", st.BoldRed("etch ctl:"), resp.Error)
		}
		return 1
	}

	if opts.jsonOut {
		b, _ := json.Marshal(resp)
		fmt.Println(string(b))
		return 0
	}

	if sub == "tree" {
		var nodes []ctlTreeNode
		if err := json.Unmarshal(resp.Data, &nodes); err == nil {
			tty := term.IsTerminal(os.Stdin) && term.IsTerminal(os.Stdout)
			enterInteractive := opts.interactive || (!opts.flat && tty && len(nodes) > 25)
			if enterInteractive && !tty {
				fmt.Fprintln(os.Stderr, "etch ctl: -i requested without TTY, falling back to formatted tree")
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
			fmt.Println(formatTreeHuman(nodes, st, formatOpts))
			return 0
		}
	}

	fmt.Println(formatCtlResponse(sub, resp.Data, st, formatOpts))
	return 0
}

type ctlStreamTick struct {
	Epoch   uint64            `json:"epoch"`
	LastSeq uint64            `json:"last_seq"`
	Summary ctlSummaryPayload `json:"summary"`
}

func runCtlStream(cl *ctl.Client, args []string, jsonOut bool, st term.Styler) int {
	intervalMs := 250
	var sinceSeq uint64
	if len(args) > 0 {
		_, _ = fmt.Sscanf(args[0], "%d", &intervalMs)
	}
	if len(args) > 1 {
		_, _ = fmt.Sscanf(args[1], "%d", &sinceSeq)
	}
	if err := cl.StartStream(intervalMs, sinceSeq); err != nil {
		fmt.Fprintf(os.Stderr, "etch ctl: stream: %v\n", err)
		return 1
	}
	for {
		resp, rerr := cl.ReadNext()
		if rerr != nil {
			return 0
		}
		if !resp.OK {
			fmt.Fprintf(os.Stderr, "etch ctl: %s\n", resp.Error)
			return 1
		}
		if jsonOut {
			fmt.Println(string(resp.Data))
			continue
		}
		var tick ctlStreamTick
		if err := json.Unmarshal(resp.Data, &tick); err != nil {
			fmt.Println(string(resp.Data))
			continue
		}
		jankStr := st.Green(fmt.Sprintf("%d", tick.Summary.JankCount))
		if tick.Summary.JankCount > 0 {
			jankStr = st.BoldRed(fmt.Sprintf("%d", tick.Summary.JankCount))
		}
		fmt.Printf("%s epoch=%d seq=%d frames=%d wakeups=%d p50=%s p95=%s max=%s jank=%s\n",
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

func printCtlUsage() {
	fmt.Print(`Usage: etch ctl [flags] <command> [args...]

Flags:
  --addr <addr>         Control server address (auto-discovers from env/.etch-dev.addr)
  --json                Print raw JSON responses instead of colorized human output
  --no-color            Disable ANSI colors
  --limit <n>           Max recent rows for frames/jank/scopes/lists (default 20, 0=all)
  --depth <n>           Max tree depth for 'tree' (0=unlimited, auto-trims >40 nodes)
  --max-children <n>    Max siblings per node in 'tree' (0=unlimited, auto-trims >40 nodes)
  --filter <substr>     Filter 'tree' nodes by kind, text, label, role, test_id, or id
  -i, --interactive     Open interactive TUI tree navigator (auto on TTY when >25 nodes)
  --flat                Force static trimmed output for 'tree' even on large TTY trees

Commands:
  ping                              Check control connection
  commands                          List all supported server commands
  status                            Show probe, trigger, capture, and runtime status
  summary [reset]                   Show P50/P95/max phase breakdown
  frames [sinceSeq]                 Dump recent frame records
  jank [sinceSeq]                   Dump recorded jank outlier frames
  scopes [sinceSeq]                 Dump scope rebuild attributions
  memory [gc]                       Snapshot atlas/image/GPU/Go heap memory
  overlay <off|damage|clips|rebuilds|layout|hits|all>
  mask <get|set|add|clear> <spec>   Configure probe telemetry mask
  env <get|set ...|reset>           Inspect or override Dark/RTL/Scale/ReduceMotion/Locale
  motion <get|pause|resume|scale <f>|step [ms]>
  tree                              Inspect live ui.View node tree & bounds (auto TUI if >25 nodes)
  pick <x> <y>                      Hit-pick and highlight UI element at (x, y)
  highlight <nodeID|off>            Highlight node bounds in live overlay
  token <list|set <k> <v>|apply <json>>
  trace <start|stop|status|replay>  Record or replay deterministic input traces
  windows                           List open Etch windows & geometry
  stream [intervalMs] [sinceSeq]    Stream live probe telemetry ticks
  reload [stateFile]                Ask app to snapshot state and exit cleanly
  quit                              Ask running dev app to exit
  raw <command...>                  Send raw line to control server
`)
}
