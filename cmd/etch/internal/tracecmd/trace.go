package tracecmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
)

// Run executes the `etch trace` subcommand and returns an exit code.
func Run(args []string) int {
	return runWithIO(args, os.Stdout, os.Stderr)
}

func runWithIO(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printTraceUsage(stdout)
		return 0
	}
	sub := strings.ToLower(args[0])
	switch sub {
	case "export":
		return runExport(args[1:], stdout, stderr)
	case "gen-test":
		return runGenTest(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "etch trace: unknown subcommand %q\n\n", args[0])
		printTraceUsage(stderr)
		return 2
	}
}

func printTraceUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: etch trace <command> [flags] <input.json>

Commands:
  export <in.json> [-o <out.perfetto.json>]
      Convert recorded TraceEvent JSON to Chrome/Perfetto Trace Event JSON.
  gen-test <in.json> [-o <out_test.go>] [-pkg <pkg>] [-name <TestName>]
      Generate a Go ui/uitest replay test file from recorded TraceEvent JSON.
`)
}

// ParseTraceEvents reads either a JSON array of engine.TraceEvent or a
// {"events":[...]} envelope as produced by `etch ctl trace stop`.
func ParseTraceEvents(data []byte) ([]engine.TraceEvent, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil, errors.New("empty trace input")
	}
	if data[0] == '[' {
		var out []engine.TraceEvent
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, err
		}
		return out, nil
	}
	var env struct {
		Events []engine.TraceEvent `json:"events"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, err
	}
	return env.Events, nil
}

type perfettoTrace struct {
	TraceEvents []perfettoEvent `json:"traceEvents"`
}

type perfettoEvent struct {
	Name string         `json:"name"`
	Cat  string         `json:"cat"`
	Ph   string         `json:"ph"`
	Ts   int64          `json:"ts"`
	Pid  int            `json:"pid"`
	Tid  int            `json:"tid"`
	Args map[string]any `json:"args,omitempty"`
}

// ExportPerfettoJSON converts recorded TraceEvents into Chrome/Perfetto Trace Event Format.
func ExportPerfettoJSON(events []engine.TraceEvent) ([]byte, error) {
	out := perfettoTrace{
		TraceEvents: make([]perfettoEvent, 0, len(events)),
	}
	for _, te := range events {
		args := map[string]any{
			"kind": int(te.Event.Kind),
		}
		if te.Event.X != 0 || te.Event.Y != 0 {
			args["x"] = te.Event.X
			args["y"] = te.Event.Y
		}
		if te.Event.DX != 0 || te.Event.DY != 0 {
			args["dx"] = te.Event.DX
			args["dy"] = te.Event.DY
		}
		if te.Event.Key != 0 {
			args["key"] = int(te.Event.Key)
			args["mods"] = int(te.Event.Mods)
		}
		if te.Event.Text != "" {
			args["text"] = te.Event.Text
		}
		out.TraceEvents = append(out.TraceEvents, perfettoEvent{
			Name: surfaceEventKindName(te.Event.Kind),
			Cat:  "input",
			Ph:   "i",
			Ts:   te.OffsetNS / 1000,
			Pid:  1,
			Tid:  1,
			Args: args,
		})
	}
	return json.MarshalIndent(out, "", "  ")
}

// GenerateUITest formats a runnable Go test targeting github.com/ekesti/etch/ui/uitest.
func GenerateUITest(events []engine.TraceEvent, pkgName, testName string) ([]byte, error) {
	if pkgName == "" {
		pkgName = "app_test"
	}
	if testName == "" {
		testName = "TestTraceReplay"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", pkgName)
	b.WriteString("import (\n")
	b.WriteString("\t\"testing\"\n")
	b.WriteString("\t\"time\"\n\n")
	b.WriteString("\t\"github.com/ekesti/etch/sys/input\"\n")
	b.WriteString("\t\"github.com/ekesti/etch/ui/uitest\"\n")
	b.WriteString(")\n\n")
	fmt.Fprintf(&b, "func %s(t *testing.T, tv *uitest.TestView) {\n", testName)
	b.WriteString("\tt.Helper()\n")
	b.WriteString("\tvar prevOffsetNS int64\n")
	for _, te := range events {
		fmt.Fprintf(&b, "\tif dt := %d - prevOffsetNS; dt > 0 { tv.Advance(time.Duration(dt) * time.Nanosecond) }\n", te.OffsetNS)
		fmt.Fprintf(&b, "\tprevOffsetNS = %d\n", te.OffsetNS)
		switch te.Event.Kind {
		case input.PointerMove:
			fmt.Fprintf(&b, "\ttv.MoveTo(%s, %s)\n", fmtFloat(te.Event.X), fmtFloat(te.Event.Y))
		case input.PointerScroll:
			fmt.Fprintf(&b, "\ttv.Wheel(%s, %s, %s, %s)\n", fmtFloat(te.Event.X), fmtFloat(te.Event.Y), fmtFloat(te.Event.DX), fmtFloat(te.Event.DY))
		case input.TextInput:
			fmt.Fprintf(&b, "\ttv.TypeText(%s)\n", strconv.Quote(te.Event.Text))
		case input.KeyPressed:
			fmt.Fprintf(&b, "\ttv.PressKey(input.Key(%d), input.Modifiers(%d))\n", te.Event.Key, te.Event.Mods)
		default:
			fmt.Fprintf(&b, "\ttv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceEventKind(%d), X: %s, Y: %s, DX: %s, DY: %s, Key: input.Key(%d), Mods: input.Modifiers(%d), Text: %s})\n",
				te.Event.Kind, fmtFloat(te.Event.X), fmtFloat(te.Event.Y), fmtFloat(te.Event.DX), fmtFloat(te.Event.DY), te.Event.Key, te.Event.Mods, strconv.Quote(te.Event.Text))
		}
	}
	b.WriteString("\ttv.StepFrame(16 * time.Millisecond)\n")
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return nil, fmt.Errorf("format generated test: %w", err)
	}
	return formatted, nil
}

func fmtFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func surfaceEventKindName(k input.SurfaceEventKind) string {
	switch k {
	case input.PointerMove:
		return "PointerMove"
	case input.PointerDown:
		return "PointerDown"
	case input.PointerUp:
		return "PointerUp"
	case input.PointerScroll:
		return "PointerScroll"
	case input.KeyPressed:
		return "KeyPressed"
	case input.KeyReleased:
		return "KeyReleased"
	case input.TextInput:
		return "TextInput"
	default:
		return fmt.Sprintf("Event(%d)", k)
	}
}

func runExport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("trace export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	outPath := fs.String("o", "", "output Perfetto JSON file path (default stdout)")
	inPath, err := parseFlagAndPositional(fs, args)
	if err != nil || inPath == "" {
		if err != nil {
			fmt.Fprintf(stderr, "etch trace export: %v\n", err)
		} else {
			fmt.Fprintln(stderr, "usage: etch trace export <in.json> [-o <out.perfetto.json>]")
		}
		return 2
	}
	raw, err := os.ReadFile(inPath)
	if err != nil {
		fmt.Fprintf(stderr, "etch trace export: %v\n", err)
		return 1
	}
	events, err := ParseTraceEvents(raw)
	if err != nil {
		fmt.Fprintf(stderr, "etch trace export: parse %s: %v\n", inPath, err)
		return 1
	}
	encoded, err := ExportPerfettoJSON(events)
	if err != nil {
		fmt.Fprintf(stderr, "etch trace export: %v\n", err)
		return 1
	}
	if *outPath != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			fmt.Fprintf(stderr, "etch trace export: %v\n", err)
			return 1
		}
		if err := os.WriteFile(*outPath, append(encoded, '\n'), 0o644); err != nil {
			fmt.Fprintf(stderr, "etch trace export: %v\n", err)
			return 1
		}
		return 0
	}
	_, _ = fmt.Fprintln(stdout, string(encoded))
	return 0
}

func runGenTest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("trace gen-test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	outPath := fs.String("o", "", "output Go test file path (default stdout)")
	pkg := fs.String("pkg", "app_test", "package name for generated test")
	name := fs.String("name", "TestTraceReplay", "test helper function name")
	inPath, err := parseFlagAndPositional(fs, args)
	if err != nil || inPath == "" {
		if err != nil {
			fmt.Fprintf(stderr, "etch trace gen-test: %v\n", err)
		} else {
			fmt.Fprintln(stderr, "usage: etch trace gen-test <in.json> [-o <out_test.go>] [-pkg <pkg>] [-name <TestName>]")
		}
		return 2
	}
	raw, err := os.ReadFile(inPath)
	if err != nil {
		fmt.Fprintf(stderr, "etch trace gen-test: %v\n", err)
		return 1
	}
	events, err := ParseTraceEvents(raw)
	if err != nil {
		fmt.Fprintf(stderr, "etch trace gen-test: parse %s: %v\n", inPath, err)
		return 1
	}
	code, err := GenerateUITest(events, *pkg, *name)
	if err != nil {
		fmt.Fprintf(stderr, "etch trace gen-test: %v\n", err)
		return 1
	}
	if *outPath != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			fmt.Fprintf(stderr, "etch trace gen-test: %v\n", err)
			return 1
		}
		if err := os.WriteFile(*outPath, code, 0o644); err != nil {
			fmt.Fprintf(stderr, "etch trace gen-test: %v\n", err)
			return 1
		}
		return 0
	}
	_, _ = stdout.Write(code)
	return 0
}

func parseFlagAndPositional(fs *flag.FlagSet, args []string) (string, error) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	if err := fs.Parse(flags); err != nil {
		return "", err
	}
	if fs.NArg() > 0 {
		return fs.Arg(0), nil
	}
	if len(pos) > 0 {
		return pos[0], nil
	}
	return "", nil
}
