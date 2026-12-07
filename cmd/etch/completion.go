package main

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ekesti/etch/cmd/etch/internal/appconfig"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func newCompletionCmd(root *cobra.Command) *cobra.Command {
	var noDesc bool
	cmd := &cobra.Command{
		Use:                   "completion [bash|zsh|fish|powershell]",
		GroupID:               "tools",
		Short:                 "Generate dynamic shell completion script (uses etch __complete)",
		DisableFlagsInUseLine: true,
		ValidArgs:             []string{"bash", "zsh", "fish", "powershell"},
		Args:                  cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		Long: "Generates shell autocompletion scripts powered by Etch's live __complete server (completing subcommands, flags, ctl protocol verbs, platforms, icons, and project locales from etch.json).",
		Example: strings.TrimSpace(`
  # Zsh (current session):
  $ source <(etch completion zsh)

  # Zsh (persistent):
  $ etch completion zsh > "${fpath[1]}/_etch"

  # Bash:
  $ source <(etch completion bash)

  # Fish:
  $ etch completion fish | source

  # PowerShell:
  $ etch completion powershell | Out-String | Invoke-Expression
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			switch args[0] {
			case "bash":
				return root.GenBashCompletionV2(out, !noDesc)
			case "zsh":
				if noDesc {
					return root.GenZshCompletionNoDesc(out)
				}
				return root.GenZshCompletion(out)
			case "fish":
				return root.GenFishCompletion(out, !noDesc)
			case "powershell":
				if noDesc {
					return root.GenPowerShellCompletion(out)
				}
				return root.GenPowerShellCompletionWithDesc(out)
			default:
				return fmt.Errorf("unsupported shell %q", args[0])
			}
		},
	}
	cmd.Flags().BoolVar(&noDesc, "no-descriptions", false, "disable completion descriptions")
	return cmd
}

func registerCompletions(root *cobra.Command) {
	if cmd := findSub(root, "dev"); cmd != nil {
		_ = cmd.RegisterFlagCompletionFunc("overlay", fixedCompletions(
			"off\tDisable overlays",
			"damage\tFlash dirty damage rects",
			"clips\tVisualize clip rects",
			"rebuilds\tHighlight scope rebuilds",
			"layout\tShow box layout bounds",
			"hits\tVisualize hit-test regions",
			"all\tEnable all overlays",
		))
		_ = cmd.RegisterFlagCompletionFunc("probe", fixedCompletions(
			"off\tDisable probe telemetry",
			"default\tStandard frame & event spans",
			"all\tFull verbose telemetry",
		))
	}

	if cmd := findSub(root, "build"); cmd != nil {
		_ = cmd.RegisterFlagCompletionFunc("platform", fixedCompletions(
			"darwin/arm64\tmacOS Apple Silicon",
			"darwin/amd64\tmacOS Intel",
			"darwin/universal\tmacOS Universal (arm64 + amd64)",
			"linux/amd64\tLinux x86_64",
			"linux/arm64\tLinux ARM64",
			"windows/amd64\tWindows x64",
			"windows/arm64\tWindows ARM64",
		))
		_ = cmd.RegisterFlagCompletionFunc("icon", extCompletions("icon", "png", "svg", "icns", "ico"))
		_ = cmd.RegisterFlagCompletionFunc("config", extCompletions("json"))
	}

	if cmd := findSub(root, "icon"); cmd != nil {
		_ = cmd.RegisterFlagCompletionFunc("format", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			return completeCSV(toComplete, []string{
				"car\tmacOS compiled Assets.car (Xcode actool)",
				"icns\tmacOS Apple Icon Image",
				"ico\tWindows multi-size icon",
				"png\tLinux PNG icon",
			})
		})
		_ = cmd.RegisterFlagCompletionFunc("in", extCompletions("icon", "png", "svg", "icns", "ico", "car"))
		_ = cmd.RegisterFlagCompletionFunc("png", extCompletions("png"))
	}

	if cmd := findSub(root, "package"); cmd != nil {
		_ = cmd.RegisterFlagCompletionFunc("format", func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			return completeCSV(toComplete, []string{
				"dmg\tmacOS compressed disk image",
				"tar.gz\tPortable Linux tarball",
				"deb\tDebian / Ubuntu .deb package",
				"zip\tCross-platform zip archive",
			})
		})
		_ = cmd.RegisterFlagCompletionFunc("arch", fixedCompletions("arm64", "amd64", "universal", "386"))
		_ = cmd.RegisterFlagCompletionFunc("config", extCompletions("json"))
		cmd.ValidArgsFunction = func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return []string{"app", "AppDir", "exe"}, cobra.ShellCompDirectiveFilterFileExt
		}
	}

	if cmd := findSub(root, "sign"); cmd != nil {
		_ = cmd.RegisterFlagCompletionFunc("identity", completeSigningIdentities)
		_ = cmd.RegisterFlagCompletionFunc("config", extCompletions("json"))
		_ = cmd.RegisterFlagCompletionFunc("entitlements", extCompletions("plist"))
		_ = cmd.RegisterFlagCompletionFunc("cert", extCompletions("pfx", "p12"))
	}

	if cmd := findSub(root, "notarize"); cmd != nil {
		cmd.ValidArgsFunction = func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return []string{"app", "dmg", "pkg", "zip"}, cobra.ShellCompDirectiveFilterFileExt
		}
	}

	if cmd := findSub(root, "ctl"); cmd != nil {
		cmd.ValidArgsFunction = completeCtlArgs
		_ = cmd.RegisterFlagCompletionFunc("out", extCompletions("png", "json"))
	}

	if i18nCmd := findSub(root, "i18n"); i18nCmd != nil {
		for _, subName := range []string{"gen", "sync", "check", "extract"} {
			if sub := findSub(i18nCmd, subName); sub != nil {
				_ = sub.RegisterFlagCompletionFunc("source", completeProjectLocales(false))
			}
		}
	}
}

func completeCtlArgs(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		specs := ctl.CommandCatalog()
		out := make([]string, 0, len(specs)+1)
		for _, s := range specs {
			out = append(out, s.Name+"\t"+s.Summary)
		}
		out = append(out, "raw\tSend raw protocol command verbatim")
		return filterPrefix(out, toComplete), cobra.ShellCompDirectiveNoFileComp
	}

	verb := strings.ToLower(args[0])
	switch verb {
	case "i18n":
		if len(args) == 1 {
			return filterPrefix([]string{"locale\tInspect or switch dev locale"}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		if len(args) == 2 && args[1] == "locale" {
			return completeProjectLocales(true)(nil, nil, toComplete)
		}
	case "env":
		if len(args) == 1 {
			return filterPrefix([]string{
				"dark\tSet dark mode (on/off)",
				"rtl\tSet right-to-left layout (on/off)",
				"scale\tOverride display scale factor",
				"reduce-motion\tToggle reduced motion (on/off)",
				"locale\tOverride locale tag",
				"reset\tReset all env overrides",
			}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		if len(args) == 2 && args[1] == "locale" {
			return completeProjectLocales(true)(nil, nil, toComplete)
		}
	case "windows":
		if len(args) == 1 {
			return filterPrefix([]string{"resize\tResize window (windows resize <w> <h> [id])"}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
	case "audit":
		if len(args) == 1 {
			return filterPrefix([]string{"layout", "idle", "parity", "all"}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
	case "probe":
		if len(args) == 1 {
			return filterPrefix([]string{"mask", "overlay", "trigger", "capture", "reset", "release"}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
	case "input":
		if len(args) == 1 {
			return filterPrefix([]string{"click", "rclick", "dblclick", "hover", "type", "key", "scroll", "log"}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
	case "trace":
		if len(args) == 1 {
			return filterPrefix([]string{"start", "stop", "status", "replay", "clear"}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
	case "motion":
		if len(args) == 1 {
			return filterPrefix([]string{"pause", "resume", "scale", "step", "reset"}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
	case "session":
		if len(args) == 1 {
			return filterPrefix([]string{"reload-prepare", "reload-clear", "quit"}, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

func completeProjectLocales(includeDevSpecial bool) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		var items []string
		if cfg, err := appconfig.Load("."); err == nil {
			if cfg.I18n == nil {
				cfg.I18n = &appconfig.I18nConfig{Dir: "locales", Source: "en"}
			}
			if langs, lerr := cfg.DiscoverLanguages(); lerr == nil {
				for _, l := range langs {
					items = append(items, l+"\tApp catalog locale")
				}
			}
		}
		if includeDevSpecial {
			items = append(items,
				"en-XA\tPseudo-accents & text expansion",
				"ar-XB\tPseudo-RTL bidirectional layout",
				"reset\tRestore system locale",
			)
		}
		return filterPrefix(items, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func completeSigningIdentities(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	items := []string{"-\tAd-hoc local signature"}
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "security", "find-identity", "-v", "-p", "codesigning").Output(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if q1 := strings.IndexByte(line, '"'); q1 >= 0 {
					if q2 := strings.LastIndexByte(line, '"'); q2 > q1 {
						items = append(items, line[q1+1:q2])
					}
				}
			}
		}
	}
	return filterPrefix(items, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func completeCSV(toComplete string, entries []string) ([]string, cobra.ShellCompDirective) {
	prefix := ""
	cur := toComplete
	used := make(map[string]bool)
	if idx := strings.LastIndexByte(toComplete, ','); idx >= 0 {
		prefix = toComplete[:idx+1]
		cur = toComplete[idx+1:]
		for _, prev := range strings.Split(toComplete[:idx], ",") {
			if p := strings.TrimSpace(prev); p != "" {
				used[p] = true
			}
		}
	}
	var out []string
	for _, entry := range entries {
		val, _, _ := strings.Cut(entry, "\t")
		if used[val] {
			continue
		}
		if strings.HasPrefix(val, cur) {
			out = append(out, prefix+entry)
		}
	}
	return out, cobra.ShellCompDirectiveNoSpace | cobra.ShellCompDirectiveNoFileComp
}

func fixedCompletions(entries ...string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return filterPrefix(entries, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func extCompletions(exts ...string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return exts, cobra.ShellCompDirectiveFilterFileExt
	}
}

func filterPrefix(entries []string, prefix string) []string {
	if prefix == "" {
		return entries
	}
	var out []string
	for _, e := range entries {
		val, _, _ := strings.Cut(e, "\t")
		if strings.HasPrefix(val, prefix) {
			out = append(out, e)
		}
	}
	return out
}

func findSub(parent *cobra.Command, name string) *cobra.Command {
	for _, c := range parent.Commands() {
		if c.Name() == name {
			return c
		}
	}
	return nil
}
