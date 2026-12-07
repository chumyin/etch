package i18ncmd

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func etchRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate etch go.mod")
		}
		dir = parent
	}
}

func TestSyncAndCheckDriftAndPluralTrimming(t *testing.T) {
	dir := t.TempDir()
	locDir := filepath.Join(dir, "locales")
	if err := os.MkdirAll(locDir, 0o755); err != nil {
		t.Fatal(err)
	}
	en := `{
  "@@locale": "en",
  "greeting": "Hello",
  "sheets": "{count, plural, =0 {Empty} one {# sheet} other {{total} sheets}}",
  "tagQuery": "{not, select, yes {Tag is not {value}} other {Tag is {value}}}"
}`
	ja := `{
  "@@locale": "ja",
  "greeting": "こんにちは",
  "staleKey": "old"
}`
	if err := os.WriteFile(filepath.Join(locDir, "en.json"), []byte(en), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locDir, "ja.json"), []byte(ja), 0o644); err != nil {
		t.Fatal(err)
	}

	syncRes, err := Sync(SyncOptions{Dir: locDir, Source: "en"})
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(syncRes.Targets) != 1 || syncRes.Targets[0].Added != 2 || syncRes.Targets[0].Removed != 1 {
		t.Fatalf("unexpected sync stats: %+v", syncRes.Targets)
	}

	jaSynced, err := os.ReadFile(filepath.Join(locDir, "ja.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(jaSynced), "one {") || !strings.Contains(string(jaSynced), "=0 {Empty}") {
		t.Fatalf("expected ja.json plural branches trimmed: %s", jaSynced)
	}
	if strings.Contains(string(jaSynced), "staleKey") {
		t.Fatalf("expected staleKey pruned from ja.json: %s", jaSynced)
	}

	chkRes, err := Check(CheckOptions{Dir: locDir, Source: "en"})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(chkRes.Errors) > 0 {
		t.Fatalf("Check reported errors: %v", chkRes.Errors)
	}

	// Non-strict passed, strict fails because added keys are untranslated ("new").
	strictRes, err := Check(CheckOptions{Dir: locDir, Source: "en", Strict: true})
	if err != nil {
		t.Fatalf("Check strict: %v", err)
	}
	if len(strictRes.Errors) == 0 {
		t.Fatal("expected strict Check to report untranslated entries")
	}

	// Mutate English source text -> Sync must mark target greeting as needs_review.
	enUpdated := strings.ReplaceAll(en, `"Hello"`, `"Hi there"`)
	if err := os.WriteFile(filepath.Join(locDir, "en.json"), []byte(enUpdated), 0o644); err != nil {
		t.Fatal(err)
	}
	syncRes2, err := Sync(SyncOptions{Dir: locDir, Source: "en"})
	if err != nil {
		t.Fatalf("Sync after edit: %v", err)
	}
	if syncRes2.Targets[0].NeedsReview < 1 {
		t.Fatalf("expected needs_review >= 1 after source edit, got %+v", syncRes2.Targets[0])
	}

	// Break placeholder parity in ja.json -> Check must report placeholder error.
	badJA := strings.ReplaceAll(string(jaSynced), "{total}", "{wrong}")
	if err := os.WriteFile(filepath.Join(locDir, "ja.json"), []byte(badJA), 0o644); err != nil {
		t.Fatal(err)
	}
	badRes, err := Check(CheckOptions{Dir: locDir, Source: "en"})
	if err != nil || len(badRes.Errors) == 0 {
		t.Fatalf("expected placeholder mismatch error, got err=%v res=%+v", err, badRes)
	}
}

func TestExtractAndUnusedKeyScan(t *testing.T) {
	dir := t.TempDir()
	locDir := filepath.Join(dir, "locales")
	appDir := filepath.Join(dir, "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcGo := `package app

import "github.com/ekesti/etch/i18n"

func Title() string {
	return i18n.T("Open Notebook", "Window title")
}
`
	if err := os.WriteFile(filepath.Join(appDir, "app.go"), []byte(srcGo), 0o644); err != nil {
		t.Fatal(err)
	}

	ext, err := Extract(ExtractOptions{
		Dir:      locDir,
		Source:   "en",
		ScanDirs: []string{dir},
	})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if ext.Found != 1 || ext.Added != 1 {
		t.Fatalf("unexpected Extract result: %+v", ext)
	}

	if _, err := Generate(GenOptions{Dir: locDir, Source: "en", Pkg: "locales"}); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	// app.go uses i18n.T(...) rather than locales.OpenNotebook(), so Check -scan
	// must flag unused key until app references locales.OpenNotebook().
	unusedRes, err := Check(CheckOptions{Dir: locDir, Source: "en", Pkg: "locales", ScanDirs: []string{dir}})
	if err != nil || len(unusedRes.Errors) == 0 {
		t.Fatalf("expected unused key warning/error, got %+v err=%v", unusedRes, err)
	}
}

func TestGenerateCompilesAndExecutesZeroAllocCatalog(t *testing.T) {
	repoRoot := etchRepoRoot(t)
	tmp := t.TempDir()
	locDir := filepath.Join(tmp, "locales")
	if err := os.MkdirAll(locDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locDir, "en.json"), []byte(`{
  "@@locale": "en",
  "untitled": "Untitled",
  "words": "{count, plural, =0 {No words} one {# word} other {{total} words}}",
  "tagIs": "{not, select, yes {Tag is not {value}} other {Tag is {value}}}",
  "createTag": "Create #{tag}"
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locDir, "zh-Hans.json"), []byte(`{
  "@@locale": "zh-Hans",
  "untitled": "未命名",
  "words": "{count, plural, =0 {尚无字数} other {{total} 字}}",
  "tagIs": "{not, select, yes {标签不是 {value}} other {标签是 {value}}}",
  "createTag": "创建 #{tag}"
}`), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Generate(GenOptions{Dir: locDir, Source: "en", Pkg: "locales", Lookup: true})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !slices.Equal(res.Languages, []string{"en", "zh-Hans"}) || res.Messages != 4 {
		t.Fatalf("unexpected GenResult: %+v", res)
	}

	if sumData, serr := os.ReadFile(filepath.Join(repoRoot, "go.sum")); serr == nil {
		_ = os.WriteFile(filepath.Join(tmp, "go.sum"), sumData, 0o644)
	}
	goMod := "module example.com/testcat\n\ngo 1.26\n\nrequire github.com/ekesti/etch v0.0.0\nreplace github.com/ekesti/etch => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	testCode := `package locales

import (
	"strings"
	"testing"
)

func TestCompiledCatalog(t *testing.T) {
	if got := In("zh-Hans").Untitled(); got != "未命名" {
		t.Fatalf("zh-Hans Untitled = %q", got)
	}
	if got := In("en").Words(0, "0"); got != "No words" {
		t.Fatalf("en Words(0) = %q", got)
	}
	if got := In("en").Words(1, "1"); got != "1 word" {
		t.Fatalf("en Words(1) = %q", got)
	}
	if got := In("en").Words(5, "5"); got != "5 words" {
		t.Fatalf("en Words(5) = %q", got)
	}
	if got := In("zh-Hans").Words(5, "5"); got != "5 字" {
		t.Fatalf("zh-Hans Words(5) = %q", got)
	}
	if got := In("zh-Hans").TagIs("yes", "work"); got != "标签不是 work" {
		t.Fatalf("zh-Hans TagIs = %q", got)
	}
	if got := In("en").CreateTag("todo"); got != "Create #todo" {
		t.Fatalf("CreateTag = %q", got)
	}
	if got := UntitledText().In("zh-Hans"); got != "未命名" {
		t.Fatalf("UntitledText = %q", got)
	}
	if !strings.HasPrefix(In("en-XA").Untitled(), "[") {
		t.Fatalf("en-XA Untitled = %q", In("en-XA").Untitled())
	}
	if !Has("words") || Has("missing") {
		t.Fatal("Has mismatch")
	}
	if got, ok := Lookup("zh-Hans", "untitled"); !ok || got != "未命名" {
		t.Fatalf("Lookup = %q, %v", got, ok)
	}
	if got, ok := FormatWith("zh-Hans", "createTag", func(a string) string { return "{" + a + "}" }); !ok || got != "创建 #{tag}" {
		t.Fatalf("FormatWith = %q, %v", got, ok)
	}
	allocs := testing.AllocsPerRun(100, func() {
		_ = In("zh-Hans").Untitled()
	})
	if allocs != 0 {
		t.Fatalf("static lookup allocs = %v, want 0", allocs)
	}
}
`
	if err := os.WriteFile(filepath.Join(locDir, "catalog_exec_test.go"), []byte(testCode), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-mod=mod", "-count=1", "./locales")
	cmd.Dir = tmp
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test generated catalog failed: %v\n%s", err, out)
	}
}

func TestApplyI18nConfigFromManifest(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	if err := os.WriteFile(filepath.Join(tmp, "etch.json"), []byte(`{"i18n":{"dir":"strings","source":"ja","lookup":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("gen", flag.ContinueOnError)
	dir := fs.String("dir", "locales", "")
	source := fs.String("source", "en", "")
	lookup := fs.Bool("lookup", false, "")
	if err := fs.Parse([]string{"-source", "fr"}); err != nil {
		t.Fatal(err)
	}
	if err := applyI18nConfig(fs, dir, source, lookup); err != nil {
		t.Fatal(err)
	}
	if *dir != "strings" || *source != "fr" || !*lookup {
		t.Fatalf("got dir=%q source=%q lookup=%v, want strings/fr/true", *dir, *source, *lookup)
	}
}
