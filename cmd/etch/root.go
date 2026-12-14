package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ekesti/etch/internal/version"
)

type exitError struct {
	code    int
	msg     string
	printed bool
}

func (e *exitError) Error() string { return e.msg }

func newRootCmd(stdout, stderr io.Writer) *cobra.Command {
	var noColor bool

	root := &cobra.Command{
		Use:                        "etch",
		Short:                      "Pure-Go desktop UI, Metal/GPU runtime, and release toolchain",
		Version:                    version.Version,
		SilenceErrors:              true,
		SilenceUsage:               true,
		SuggestionsMinimumDistance: 2,
		Example: strings.TrimSpace(`
  # Run app in dev mode with live Build-Before-Swap & i18n watch
  $ etch dev

  # Inspect or switch locale of a running dev app
  $ etch ctl i18n locale zh-Hans

  # Build, sign, and package a macOS bundle from etch.json
  $ etch build --bundle
  $ etch package --checksums dist/darwin-arm64/MyApp.app
`),
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetVersionTemplate("etch v{{.Version}}\n")
	root.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable ANSI color output")

	root.AddGroup(
		&cobra.Group{ID: "dev", Title: "Development"},
		&cobra.Group{ID: "build", Title: "Build & Release"},
		&cobra.Group{ID: "tools", Title: "Tooling"},
	)

	root.AddCommand(
		newDevCmd(),
		newCtlCmd(),
		newTraceCmd(),
		newBuildCmd(),
		newShadersCmd(),
		newIconCmd(),
		newSignCmd(),
		newNotarizeCmd(),
		newPackageCmd(),
		newI18nCmd(),
		newVersionCmd(),
		newCompletionCmd(root),
	)

	installStyledHelp(root)
	registerCompletions(root)
	return root
}

func executeCLI(args []string, stdout, stderr io.Writer) int {
	root := newRootCmd(stdout, stderr)
	root.SetArgs(args)

	target, err := root.ExecuteC()
	if err == nil {
		return 0
	}

	noColor := hasNoColorArg(args)
	if ee, ok := err.(*exitError); ok {
		renderCLIError(stderr, root, target, ee, noColor)
		if ee.code != 0 {
			return ee.code
		}
		return 1
	}

	renderCLIError(stderr, root, target, err, noColor)
	return 2
}

func hasNoColorArg(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--no-color" || a == "-no-color" || a == "--no-color=true" {
			return true
		}
	}
	return false
}

func forwardChangedFlags(cmd *cobra.Command, names ...string) []string {
	var out []string
	for _, name := range names {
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
		if sv, ok := f.Value.(interface{ GetSlice() []string }); ok {
			for _, elem := range sv.GetSlice() {
				out = append(out, "--"+name, elem)
			}
			continue
		}
		out = append(out, "--"+name, f.Value.String())
	}
	return out
}

func runSubprocessExit(code int) error {
	if code == 0 {
		return nil
	}
	return &exitError{code: code, printed: true}
}

func requireSubcommandRunE(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())
	}
	return cmd.Help()
}
