package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ekesti/etch/rt/probe/ctl"
)

func runCtlCmd(args []string) int {
	fs := flag.NewFlagSet("ctl", flag.ContinueOnError)
	addrFlag := fs.String("addr", "", "control server address (auto-discovers from env/.etch-dev.addr if empty)")
	jsonOut := fs.Bool("json", false, "print raw JSON response")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		printCtlUsage()
		return 2
	}

	addr := resolveCtlAddr(*addrFlag)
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

	sub := strings.ToLower(rest[0])
	if sub == "stream" {
		intervalMs := 250
		var sinceSeq uint64
		if len(rest) > 1 {
			_, _ = fmt.Sscanf(rest[1], "%d", &intervalMs)
		}
		if len(rest) > 2 {
			_, _ = fmt.Sscanf(rest[2], "%d", &sinceSeq)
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
			fmt.Println(string(resp.Data))
		}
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
		if *jsonOut {
			b, _ := json.Marshal(resp)
			fmt.Fprintln(os.Stderr, string(b))
		} else {
			fmt.Fprintf(os.Stderr, "etch ctl: %s\n", resp.Error)
		}
		return 1
	}

	if *jsonOut || len(resp.Data) == 0 {
		if *jsonOut {
			b, _ := json.Marshal(resp)
			fmt.Println(string(b))
		} else {
			fmt.Println("ok")
		}
		return 0
	}

	var pretty bytes.Buffer
	if err := json.Indent(&pretty, resp.Data, "", "  "); err == nil {
		fmt.Println(pretty.String())
	} else {
		fmt.Println(string(resp.Data))
	}
	return 0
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
	fmt.Print(`Usage: etch ctl [--addr <addr>] [--json] <command> [args...]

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
  tree                              Snapshot live ui.View node tree & bounds
  pick <x> <y>                      Hit-pick and highlight UI element at (x, y)
  highlight <nodeID|off>            Highlight node bounds in live overlay
  token <list|set <k> <v>|apply <json>>
  trace <start|stop|status|replay>  Record or replay deterministic input traces
  windows                           List open Etch windows & geometry
  reload [noquit]                   Trigger dev reload state capture (and optional quit)
  quit                              Ask the running Etch app to quit
  stream [intervalMs] [sinceSeq]    Stream NDJSON live telemetry ticks
  raw <line...>                     Send a raw command line
`)
}
