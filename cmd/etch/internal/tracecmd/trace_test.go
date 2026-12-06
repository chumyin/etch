package tracecmd

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
)

func TestTraceExportPerfettoAndGenUITest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	inPath := filepath.Join(dir, "trace.json")
	payload := map[string]any{
		"recording": false,
		"count":     4,
		"events": []engine.TraceEvent{
			{OffsetNS: 0, Event: input.SurfaceEvent{Kind: input.PointerMove, X: 25, Y: 40}},
			{OffsetNS: 16_000_000, Event: input.SurfaceEvent{Kind: input.PointerScroll, X: 25, Y: 40, DY: 18}},
			{OffsetNS: 32_000_000, Event: input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter}},
			{OffsetNS: 48_000_000, Event: input.SurfaceEvent{Kind: input.TextInput, Text: "hi"}},
		},
	}
	raw, err := json.Marshal(payload)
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
	if len(doc.TraceEvents) != 4 || doc.TraceEvents[0].Name != "PointerMove" || doc.TraceEvents[1].Ts != 16000 {
		t.Fatalf("unexpected perfetto events: %+v", doc.TraceEvents)
	}

	goOut := filepath.Join(dir, "replay_test.go")
	stderr.Reset()
	if code := runWithIO([]string{"gen-test", inPath, "-o", goOut, "-pkg", "demo_test", "-name", "replayRecordedFlow"}, &stdout, &stderr); code != 0 {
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
	for _, want := range []string{"package demo_test", "uitest.TestView", "tv.MoveTo(25, 40)", "tv.Wheel(25, 40, 0, 18)", `tv.TypeText("hi")`} {
		if !strings.Contains(text, want) {
			t.Fatalf("generated code missing %q:\n%s", want, text)
		}
	}
}
