package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ekesti/etch/cmd/etch/internal/ctlcmd"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

func newCtlCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:                        "ctl",
		GroupID:                    "dev",
		Short:                      "Inspect and control a running Etch dev/probe session",
		Long:                       "Connects to a running Etch app over its DevTools control socket. Protocol subcommands are generated directly from ctl.CommandCatalog().",
		SuggestionsMinimumDistance: 2,
		RunE:                       requireSubcommandRunE,
		Example: strings.TrimSpace(`
  $ etch ctl status
  $ etch ctl tree --filter "Settings" --depth 6
  $ etch ctl windows resize 1024 720
  $ etch ctl i18n locale zh-Hans
  $ etch ctl screenshot --out frame.png
`),
	}

	pf := cmd.PersistentFlags()
	pf.String("addr", "", "control socket/address (auto-discovered if omitted)")
	pf.Bool("json", false, "emit raw JSON output")
	pf.Duration("timeout", 0, "control dial/command timeout")

	cmd.AddGroup(
		&cobra.Group{ID: "session", Title: "Session & Server"},
		&cobra.Group{ID: "ui", Title: "UI Inspection"},
		&cobra.Group{ID: "input", Title: "Interactive Input & Trace"},
		&cobra.Group{ID: "audit", Title: "Audits"},
		&cobra.Group{ID: "perf", Title: "Performance & Telemetry"},
		&cobra.Group{ID: "capture", Title: "Capture & Automation"},
		&cobra.Group{ID: "env", Title: "Environment & Overrides"},
		&cobra.Group{ID: "util", Title: "Utilities"},
	)

	for _, spec := range ctl.CommandCatalog() {
		cmd.AddCommand(newCtlSpecCmd(spec))
	}

	cmd.AddCommand(
		newCtlSessionsCmd(),
		newCtlRawCmd(),
	)

	// Hidden top-level shortcuts supported by ctlcmd for muscle memory.
	for _, shortcut := range []string{"click", "rclick", "dblclick", "hover", "type", "key", "scroll", "drag", "when"} {
		sc := shortcut
		cmd.AddCommand(&cobra.Command{
			Use:                sc,
			Hidden:             true,
			DisableFlagParsing: true,
			RunE: func(c *cobra.Command, args []string) error {
				fwd := forwardCtlPersistentFlags(c)
				fwd = append(fwd, sc)
				fwd = append(fwd, args...)
				return runSubprocessExit(ctlcmd.Run(fwd))
			},
		})
	}

	return cmd
}

func newCtlSpecCmd(spec ctl.CommandSpec) *cobra.Command {
	use := spec.Name
	if spec.Usage != "" {
		use += " " + spec.Usage
	}

	var longBuf strings.Builder
	longBuf.WriteString(spec.Summary)
	if len(spec.Subcommands) > 0 {
		longBuf.WriteString("\n\nSubcommands:")
		maxLen := 0
		for _, sub := range spec.Subcommands {
			if len(sub.Name) > maxLen {
				maxLen = len(sub.Name)
			}
		}
		for _, sub := range spec.Subcommands {
			pad := strings.Repeat(" ", maxLen-len(sub.Name)+2)
			fmt.Fprintf(&longBuf, "\n  %s%s%s", sub.Name, pad, sub.Summary)
		}
	}

	subCmd := &cobra.Command{
		Use:     use,
		Aliases: spec.Aliases,
		GroupID: spec.Group,
		Short:   spec.Summary,
		Long:    longBuf.String(),
		Args:    cobra.ArbitraryArgs,
		FParseErrWhitelist: cobra.FParseErrWhitelist{
			UnknownFlags: true,
		},
		ValidArgsFunction: completeCtlVerbArgs(spec),
		RunE: func(c *cobra.Command, args []string) error {
			fwd := forwardCtlPersistentFlags(c)
			fwd = append(fwd, forwardChangedFlags(c, spec.Flags...)...)
			fwd = append(fwd, spec.Name)
			fwd = append(fwd, args...)
			return runSubprocessExit(ctlcmd.Run(fwd))
		},
	}

	bindCtlSpecFlags(subCmd, spec.Flags)
	if spec.Name == ctl.CmdInput {
		// Stop pflag parsing at the first positional subcommand (click/scroll/drag/type/key/log)
		// so negative deltas (e.g. `scroll 400 420 0 -30`) and selector flags (--node/--test-id/--text/--at)
		// pass verbatim to ctlcmd without requiring `--`.
		subCmd.Flags().SetInterspersed(false)
	}
	return subCmd
}

func bindCtlSpecFlags(cmd *cobra.Command, names []string) {
	f := cmd.Flags()
	if slices.Contains(names, "filter") {
		f.String("filter", "", "filter tree nodes by substring")
	}
	if slices.Contains(names, "depth") {
		f.Int("depth", -1, "max UI tree depth (-1 = auto)")
	}
	if slices.Contains(names, "max-children") {
		f.Int("max-children", -1, "max children per node in tree output")
	}
	if slices.Contains(names, "interactive") {
		f.BoolP("interactive", "i", false, "open interactive tree navigator")
	}
	if slices.Contains(names, "flat") {
		f.Bool("flat", false, "print tree without hierarchy indentation")
	}
	if slices.Contains(names, "out") {
		f.StringP("out", "o", "", "output file path")
		_ = cmd.RegisterFlagCompletionFunc("out", extCompletions("png", "json"))
	}
	if slices.Contains(names, "limit") {
		f.Int("limit", 20, "max items returned by list commands")
	}
}

func newCtlSessionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "sessions",
		GroupID: "util",
		Short:   "List discovered active Etch dev/probe sessions",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			fwd := forwardCtlPersistentFlags(c)
			fwd = append(fwd, "sessions")
			return runSubprocessExit(ctlcmd.Run(fwd))
		},
	}
}

func newCtlRawCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "raw <command> [args...]",
		GroupID:           "util",
		Short:             "Send raw protocol command and arguments verbatim",
		ValidArgsFunction: completeCtlRawArgs,
		RunE: func(c *cobra.Command, args []string) error {
			fwd := forwardCtlPersistentFlags(c)
			fwd = append(fwd, "raw")
			fwd = append(fwd, args...)
			return runSubprocessExit(ctlcmd.Run(fwd))
		},
	}
	// Stop flag parsing at the first positional <command> so flags belonging
	// to the raw protocol command itself are preserved verbatim while still
	// honoring ctl's persistent --addr/--json/--timeout flags before it.
	cmd.Flags().SetInterspersed(false)
	return cmd
}

func forwardCtlPersistentFlags(cmd *cobra.Command) []string {
	var out []string
	// Persistent flags live on parent `ctl` (inherited flags).
	for _, name := range []string{"addr", "json", "timeout"} {
		f := cmd.Flags().Lookup(name)
		if f == nil || !f.Changed {
			continue
		}
		if f.Value.Type() == "bool" {
			if f.Value.String() == "true" {
				out = append(out, "--"+name)
			} else {
				out = append(out, fmt.Sprintf("--%s=%s", name, f.Value.String()))
			}
			continue
		}
		out = append(out, "--"+name, f.Value.String())
	}
	if f := cmd.Root().PersistentFlags().Lookup("no-color"); f != nil && f.Changed && f.Value.String() == "true" {
		out = append(out, "--no-color")
	}
	return out
}
