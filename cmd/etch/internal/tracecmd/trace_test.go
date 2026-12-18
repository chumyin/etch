package tracecmd

import (
	"bytes"
	"encoding/json/v2"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt/probe"
)

func TestTraceExportPerfettoAndGenUITest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	inPath := filepath.Join(dir, "trace.json")
	payload := map[string]any{
		"recording": false,
		"count":     5,
		"events": []probe.TraceEvent{
			{OffsetNS: 0, Event: input.SurfaceEvent{Kind: input.PointerMove, X: 25, Y: 40}},
			{OffsetNS: 8_000_000, Event: input.SurfaceEvent{Kind: input.PointerDown, X: 25, Y: 40, Button: 0, Clicks: 1}},
			{OffsetNS: 12_000_000, Event: input.SurfaceEvent{Kind: input.PointerUp, X: 25, Y: 40, Button: 0, Clicks: 1}},
			{OffsetNS: 16_000_000, Event: input.SurfaceEvent{Kind: input.PointerScroll, X: 25, Y: 40, DY: 18}},
			{OffsetNS: 32_000_000, Event: input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter}},
			{OffsetNS: 40_000_000, Event: input.SurfaceEvent{Kind: input.KeyReleased, Key: input.KeyEnter}},
			{OffsetNS: 48_000_000, Event: input.SurfaceEvent{Kind: input.TextInput, Text: "hi"}},
		},
		"frames": []probe.FrameRecord{
			{Seq: 1, Timestamp: 10 * time.Millisecond, Total: 4 * time.Millisecond, Draws: 7},
		},
	}
	raw, err := json.Marshal(payload, durationNanoOpts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	perfettoPath := filepath.Join(dir, "out.perfetto.json")
	var stdout, stderr bytes.Buffer
	if code := runWithIO([]string{"export", inPath, "-o", perfettoPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("export exit=%d stderr=%s", code, stderr.String())
	}
	pBytes, err := os.ReadFile(perfettoPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TraceEvents []perfettoEvent `json:"traceEvents"`
	}
	if err := json.Unmarshal(pBytes, &doc); err != nil {
		t.Fatalf("unmarshal perfetto: %v", err)
	}
	if len(doc.TraceEvents) != 8 || doc.TraceEvents[0].Name != "PointerMove" || doc.TraceEvents[7].Ph != "X" || doc.TraceEvents[7].Dur != 4000 {
		t.Fatalf("unexpected perfetto events (want 7 input + 1 X frame slice): %+v", doc.TraceEvents)
	}

	goOut := filepath.Join(dir, "replay_test.go")
	stderr.Reset()
	if code := runWithIO([]string{"gen-test", "-o", goOut, "-pkg", "demo_test", "--", inPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("gen-test exit=%d stderr=%s", code, stderr.String())
	}
	src, err := os.ReadFile(goOut)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, goOut, src, parser.AllErrors); err != nil {
		t.Fatalf("generated Go test failed parser: %v\n%s", err, src)
	}
	text := string(src)
	for _, want := range []string{
		"package demo_test",
		"func replayTrace(t testing.TB, tv *uitest.TestView)",
		"tv.MoveTo(25, 40)",
		"tv.ClickAt(25, 40)",
		"tv.Scroll(25, 40, 0, 18)",
		`tv.TypeText("hi")`,
		"sys/input",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("generated code missing %q:\n%s", want, text)
		}
	}

	// Events that use only high-level helpers must omit unused sys/input import.
	simpleCode, err := GenerateUITest([]probe.TraceEvent{
		{OffsetNS: 0, Event: input.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 20}},
		{OffsetNS: 10, Event: input.SurfaceEvent{Kind: input.PointerUp, X: 10, Y: 20}},
	}, "demo_test", "")
	if err != nil {
		t.Fatalf("GenerateUITest simple: %v", err)
	}
	if strings.Contains(string(simpleCode), "sys/input") {
		t.Fatalf("unexpected unused sys/input import in simple generated code:\n%s", simpleCode)
	}
}
