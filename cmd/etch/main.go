package main

import (
	"fmt"
	"os"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/cmd/etch/internal/buildcmd"
	"github.com/ekesti/etch/cmd/etch/internal/ctlcmd"
	"github.com/ekesti/etch/cmd/etch/internal/devcmd"
	"github.com/ekesti/etch/cmd/etch/internal/i18ncmd"
	"github.com/ekesti/etch/cmd/etch/internal/tracecmd"
)

func main() {
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(args []string) int {
	if len(args) == 0 {
		printUsage()
		return 0
	}
	switch args[0] {
	case "dev":
		return devcmd.Run(args[1:])
	case "ctl":
		return ctlcmd.Run(args[1:])
	case "build":
		return buildcmd.Run(args[1:])
	case "i18n":
		return i18ncmd.Run(args[1:])
	case "trace":
		return tracecmd.Run(args[1:])
	case "version", "-v", "--version":
		fmt.Printf("etch v%s\n", etch.Version)
		return 0
	case "help", "-h", "--help":
		printUsage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "etch: unknown subcommand %q\n\n", args[0])
		printUsage()
		return 2
	}
}

func printUsage() {
	fmt.Print(`etch - Pure-Go desktop UI & GPU framework toolchain

Usage:
  etch <command> [flags] [arguments]

Commands:
  dev       Run app in Standard Dev Mode with Build-Before-Swap & state handover
  ctl       Control and inspect a running Etch dev/probe session
  trace     Export recorded input traces to Perfetto JSON or uitest Go code
  build     Build a release binary or macOS .app bundle
  i18n      Compile, sync, check, and extract multi-locale catalogs
  version   Print Etch version
  help      Show this help

Run 'etch <command> -h' for command-specific flags.
`)
}
