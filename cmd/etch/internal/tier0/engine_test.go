package tier0

import (
	"context"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func tier0RepoRootDir(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// file is .../etch/cmd/etch/internal/tier0/engine_test.go -> 4 levels up is repo root.
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
}

func buildTier0TestGoMod(t testing.TB, repoRoot string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "go.mod"))
	if err != nil {
		t.Fatalf("read repo go.mod: %v", err)
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	replacedModule := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "module ") {
			lines[i] = "module tier0testapp"
			replacedModule = true
			break
		}
	}
	if !replacedModule {
		t.Fatalf("repo go.mod missing module directive")
	}
	var sb strings.Builder
	sb.WriteString(strings.TrimRight(strings.Join(lines, "\n"), "\n"))
	sb.WriteString("\n\nrequire ekesti.dev/etch v0.0.0\n\nreplace ekesti.dev/etch => ")
	sb.WriteString(repoRoot)
	sb.WriteByte('\n')
	return sb.String()
}

func writeTier0TestApp(t testing.TB, dir, repoRoot, src string) string {
	t.Helper()
	goMod := buildTier0TestGoMod(t, repoRoot)

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	if sumBytes, err := os.ReadFile(filepath.Join(repoRoot, "go.sum")); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "go.sum"), sumBytes, 0o644)
	}
	mainPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return mainPath
}

const sampleTier0Source = `package main

import (
	"time"

	"ekesti.dev/etch"
	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/ui"
)

const buildConst = "v1"

type CustomSize float32

func customWidget(c *ui.Ctx, title string, w CustomSize, pad float32, weight int, dur time.Duration, active bool) {
	_ = dur
	ui.Box(c).Size(ui.Px(float32(w)), ui.Px(40)).PadAll(pad).Bg(ui.Hex(0x1E5AD2)).Body(func() {
		ui.Box(c).Size(ui.Px(20), ui.Px(20)).Bg(ui.RGBA(0.1, 0.2, 0.3, 0.25))
		if active {
			ui.Text(c, title, text.Style{Size: 16, Weight: weight})
		}
	})
}

func renderScreen(c *ui.Ctx) {
	const localConst = 99
	var arr [4]byte
	_ = arr[0]
	_ = 1 << 3
	true := 1
	_ = true
	m := map[int]string{1: "one"}
	_ = m
	switch localConst {
	case 99:
		_ = 2 + 3
	}
	type tagged struct {
		X int ` + "`json:\"x\"`" + `
	}
	_ = tagged{X: -8}
	customWidget(c, "Hello", 240, 12.5, 600, 150*time.Millisecond, len(buildConst) > 0)
	_ = etch.Version
}

func main() {}
`

func TestTier0OverlayInstrumentBuildAndDiff(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Tier 0 overlay go build test in -short mode")
	}
	repoRoot := tier0RepoRootDir(t)
	appDir := t.TempDir()
	ovDir := filepath.Join(t.TempDir(), "overlay")
	mainPath := writeTier0TestApp(t, appDir, repoRoot, sampleTier0Source)

	eng := NewEngine(appDir, ".", "", ovDir)
	ovJSON, slots, err := eng.PrepareOverlay(context.Background())
	if err != nil {
		t.Fatalf("PrepareOverlay: %v", err)
	}
	if ovJSON == "" || slots < 8 {
		t.Fatalf("expected non-empty overlay with >=8 slots, got json=%q slots=%d", ovJSON, slots)
	}

	// Verify 1:1 line count preservation in the instrumented overlay file.
	origLines := strings.Count(sampleTier0Source, "\n")
	entries, err := os.ReadDir(ovDir)
	if err != nil {
		t.Fatal(err)
	}
	var instContent string
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), "_main.go") {
			b, rerr := os.ReadFile(filepath.Join(ovDir, ent.Name()))
			if rerr != nil {
				t.Fatal(rerr)
			}
			instContent = string(b)
			break
		}
	}
	if instContent == "" {
		t.Fatal("instrumented main.go overlay not found")
	}
	if gotLines := strings.Count(instContent, "\n"); gotLines != origLines {
		t.Fatalf("overlay altered line count: orig=%d inst=%d", origLines, gotLines)
	}

	// Verify overlay.json only replaces files inside the user's module (never inside
	// etch / GOMODCACHE, which Go rejects with "Files beneath GOMODCACHE must not be replaced").
	ovRaw, err := os.ReadFile(ovJSON)
	if err != nil {
		t.Fatalf("read overlay.json: %v", err)
	}
	var parsedOverlay struct {
		Replace map[string]string `json:"Replace"`
	}
	if err := json.Unmarshal(ovRaw, &parsedOverlay); err != nil {
		t.Fatalf("unmarshal overlay.json: %v", err)
	}
	cleanAppDir := filepath.Clean(appDir)
	for origPath := range parsedOverlay.Replace {
		rel, rerr := filepath.Rel(cleanAppDir, origPath)
		if rerr != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("overlay replaces file outside user module (%s): %s", cleanAppDir, origPath)
		}
	}

	// Verify generated -overlay file compiles cleanly via `go build -tags etch_dev_param -overlay`.
	outBin := filepath.Join(t.TempDir(), "tier0app")
	buildCmd := exec.Command("go", "build", "-tags", BuildTags(""), "-overlay", ovJSON, "-o", outBin, ".")
	buildCmd.Dir = appDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build -overlay failed: %v\n%s\n--- instrumented source ---\n%s", err, out, instContent)
	}

	// 1. Comment & whitespace-only edit -> tier 0 no-op (0 patches).
	commentEdit := strings.Replace(sampleTier0Source, `func renderScreen(c *ui.Ctx) {`, "// updated header comment\nfunc renderScreen(c *ui.Ctx) {\n", 1)
	if err := os.WriteFile(mainPath, []byte(commentEdit), 0o644); err != nil {
		t.Fatal(err)
	}
	patches, canTier0, reason := eng.DiffFiles([]string{mainPath})
	if !canTier0 || len(patches) != 0 {
		t.Fatalf("expected comment edit to be Tier 0 no-op, got patches=%d canTier0=%v reason=%q", len(patches), canTier0, reason)
	}

	// 2. Edit multiple typed literals (negative float/int, hex uint, CustomSize int->float, string, weight, duration).
	litEdit := sampleTier0Source
	litEdit = strings.Replace(litEdit, `Bg(ui.Hex(0x1E5AD2))`, `Bg(ui.Hex(0xFF4400))`, 1)
	litEdit = strings.Replace(litEdit, `Bg(ui.RGBA(0.1, 0.2, 0.3, 0.25))`, `Bg(ui.RGBA(0.1, 0.2, 0.3, 0.75))`, 1)
	litEdit = strings.Replace(litEdit, `Size: 16, Weight: weight`, `Size: 22.5, Weight: weight`, 1)
	litEdit = strings.Replace(litEdit, `"Hello", 240, 12.5, 600, 150*time.Millisecond`, `"World", 310.5, 20, 700, 250*time.Millisecond`, 1)
	litEdit = strings.Replace(litEdit, `_ = tagged{X: -8}`, `_ = tagged{X: 16}`, 1)
	if err := os.WriteFile(mainPath, []byte(litEdit), 0o644); err != nil {
		t.Fatal(err)
	}
	patches, canTier0, reason = eng.DiffFiles([]string{mainPath})
	if !canTier0 || len(patches) != 9 {
		t.Fatalf("expected 9 Tier 0 literal patches, got %+v canTier0=%v reason=%q", patches, canTier0, reason)
	}
	eng.CommitPatches(patches)

	// Re-diffing without further changes returns 0 patches.
	patches2, canTier0, _ := eng.DiffFiles([]string{mainPath})
	if !canTier0 || len(patches2) != 0 {
		t.Fatalf("expected 0 patches after CommitPatches, got %+v canTier0=%v", patches2, canTier0)
	}

	// Reverting back to original source produces exact reverse patches.
	if err := os.WriteFile(mainPath, []byte(sampleTier0Source), 0o644); err != nil {
		t.Fatal(err)
	}
	revPatches, canTier0, reason := eng.DiffFiles([]string{mainPath})
	if !canTier0 || len(revPatches) != 9 {
		t.Fatalf("expected 9 reverse patches on revert, got %+v canTier0=%v reason=%q", revPatches, canTier0, reason)
	}
	eng.CommitPatches(revPatches)

	// 3. Structural / excluded edits promote cleanly to Tier 1.
	badCases := []struct {
		name string
		old  string
		new  string
	}{
		{name: "const_edit", old: `const buildConst = "v1"`, new: `const buildConst = "v2"`},
		{name: "local_const_edit", old: `const localConst = 99`, new: `const localConst = 100`},
		{name: "shift_literal_edit", old: `_ = 1 << 3`, new: `_ = 1 << 4`},
		{name: "untyped_const_add_edit", old: `_ = 2 + 3`, new: `_ = 2 + 4`},
		{name: "kind_mismatch", old: `"Hello", 240`, new: `123, 240`},
		{name: "structural_stmt", old: `_ = etch.Version`, new: `_ = etch.Version; _ = c`},
		{name: "syntax_error", old: `func main() {}`, new: `func main( {}`},
	}
	for _, bc := range badCases {
		t.Run(bc.name, func(t *testing.T) {
			edited := strings.Replace(sampleTier0Source, bc.old, bc.new, 1)
			if err := os.WriteFile(mainPath, []byte(edited), 0o644); err != nil {
				t.Fatal(err)
			}
			_, ok, r := eng.DiffFiles([]string{mainPath})
			if ok || r == "" {
				t.Fatalf("%s: expected Tier 1 promotion (canTier0=false), got ok=%v reason=%q", bc.name, ok, r)
			}
		})
	}
}

func BenchmarkTier0DiffFiles(b *testing.B) {
	ovDir := filepath.Join(b.TempDir(), "overlay")
	appDir := b.TempDir()
	repoRoot := tier0RepoRootDir(b)

	eng := NewEngine(appDir, ".", "", ovDir)
	mainPath := writeTier0TestApp(b, appDir, repoRoot, sampleTier0Source)
	if _, _, err := eng.PrepareOverlay(context.Background()); err != nil {
		b.Fatalf("PrepareOverlay: %v", err)
	}
	edited := strings.Replace(sampleTier0Source, `0x1E5AD2`, `0xFF4400`, 1)
	if err := os.WriteFile(mainPath, []byte(edited), 0o644); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		patches, ok, _ := eng.DiffFiles([]string{mainPath})
		if !ok || len(patches) != 1 {
			b.Fatalf("unexpected diff result: ok=%v len=%d", ok, len(patches))
		}
	}
}

func TestTier0PrepareOverlayReleasesTypecheckHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping Tier 0 memory release test in -short mode")
	}
	repoRoot := tier0RepoRootDir(t)
	appDir := t.TempDir()
	ovDir := filepath.Join(t.TempDir(), "overlay")
	mainPath := writeTier0TestApp(t, appDir, repoRoot, sampleTier0Source)

	eng := NewEngine(appDir, ".", "", ovDir)
	ovJSON, slots, err := eng.PrepareOverlay(context.Background())
	if err != nil {
		t.Fatalf("PrepareOverlay: %v", err)
	}
	if ovJSON == "" || slots < 8 {
		t.Fatalf("expected non-empty overlay with >=8 slots, got json=%q slots=%d", ovJSON, slots)
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	t.Logf("post-PrepareOverlay mem: heap_alloc=%.2f MiB, heap_inuse=%.2f MiB, heap_retained=%.2f MiB",
		float64(ms.HeapAlloc)/(1024*1024),
		float64(ms.HeapInuse)/(1024*1024),
		float64(ms.HeapSys-ms.HeapReleased)/(1024*1024),
	)
	const maxPostPrepareHeapBytes = 12 * 1024 * 1024
	if ms.HeapAlloc >= maxPostPrepareHeapBytes {
		t.Fatalf("expected post-PrepareOverlay HeapAlloc < 12 MiB after cleanup, got %.2f MiB", float64(ms.HeapAlloc)/(1024*1024))
	}

	// Ensure DiffFiles continues to function cleanly without AST/types caches.
	edited := strings.Replace(sampleTier0Source, `0x1E5AD2`, `0xFF4400`, 1)
	if err := os.WriteFile(mainPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	patches, canTier0, reason := eng.DiffFiles([]string{mainPath})
	if !canTier0 || len(patches) != 1 {
		t.Fatalf("expected 1 Tier 0 literal patch after cleanup, got %+v canTier0=%v reason=%q", patches, canTier0, reason)
	}
}

func TestTier0BuildTags(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"", "etch_dev_param"},
		{"   ", "etch_dev_param"},
		{"foo", "foo,etch_dev_param"},
		{"foo bar", "foo,bar,etch_dev_param"},
		{"foo,bar", "foo,bar,etch_dev_param"},
		{"etch_dev_param", "etch_dev_param"},
		{"foo,etch_dev_param,bar", "foo,etch_dev_param,bar"},
		{"foo etch_dev_param bar", "foo,etch_dev_param,bar"},
	}
	for _, tc := range cases {
		if got := BuildTags(tc.in); got != tc.want {
			t.Errorf("BuildTags(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
