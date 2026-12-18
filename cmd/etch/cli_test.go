package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

func TestRootHelpGroupsAndColorControl(t *testing.T) {
	var out, errBuf bytes.Buffer
	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "1")

	code := executeCLI([]string{"--help"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("etch --help exited %d, stderr=%s", code, errBuf.String())
	}
	colored := out.String()
	if !strings.Contains(colored, "\x1b[") {
		t.Fatalf("expected ANSI escape codes with CLICOLOR_FORCE=1")
	}
	for _, want := range []string{"DEVELOPMENT", "BUILD & RELEASE", "TOOLING", "dev", "ctl", "build", "keygen", "shaders", "icon", "sign", "notarize", "package", "i18n", "completion"} {
		if !strings.Contains(colored, want) {
			t.Fatalf("root --help missing %q:\n%s", want, colored)
		}
	}

	// --no-color disables ANSI escapes cleanly.
	out.Reset()
	errBuf.Reset()
	code = executeCLI([]string{"--no-color", "--help"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("etch --no-color --help exited %d", code)
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Fatalf("expected no ANSI codes with --no-color:\n%s", out.String())
	}
}

func TestSubcommandHelpAndVersion(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, args := range [][]string{
		{"build", "--help"},
		{"shaders", "--help"},
		{"i18n", "--help"},
		{"ctl", "--help"},
		{"completion", "--help"},
	} {
		var out, errBuf bytes.Buffer
		if code := executeCLI(args, &out, &errBuf); code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, errBuf.String())
		}
		if !strings.Contains(out.String(), "USAGE") {
			t.Fatalf("%v help missing USAGE:\n%s", args, out.String())
		}
	}

	var out, errBuf bytes.Buffer
	if code := executeCLI([]string{"version"}, &out, &errBuf); code != 0 {
		t.Fatalf("version exited %d", code)
	}
	if !strings.Contains(out.String(), "etch v") {
		t.Fatalf("unexpected version output: %q", out.String())
	}

	out.Reset()
	if code := executeCLI([]string{"--version"}, &out, &errBuf); code != 0 {
		t.Fatalf("--version exited %d", code)
	}
	if !strings.Contains(out.String(), "etch v") {
		t.Fatalf("unexpected --version output: %q", out.String())
	}
}

func TestStyledErrorAndTypoSuggestions(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "1")

	var out, errBuf bytes.Buffer
	code := executeCLI([]string{"bild"}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("etch bild exited %d, want 2", code)
	}
	stderr := errBuf.String()
	for _, want := range []string{"\x1b[", "error:", `unknown command "bild"`, "Did you mean:", "build", "etch --help"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("error output missing %q:\n%s", want, stderr)
		}
	}
	// Must not dump full multi-screen command list on typo.
	if strings.Contains(stderr, "DEVELOPMENT") {
		t.Fatalf("typo error should print concise hint, not full usage wall:\n%s", stderr)
	}
}

func TestDynamicCompleteServerAndShellScripts(t *testing.T) {
	t.Setenv("NO_COLOR", "1")

	// Set up a temporary workspace with etch.json + locales for project-aware completion.
	tmp := t.TempDir()
	t.Chdir(tmp)
	_ = os.WriteFile(filepath.Join(tmp, "etch.json"), []byte(`{"name":"Demo","i18n":{"dir":"locales","source":"en"}}`), 0o644)
	_ = os.MkdirAll(filepath.Join(tmp, "locales"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "locales", "en.json"), []byte(`{"hi":"Hi"}`), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "locales", "ja.json"), []byte(`{"hi":"こんにちは"}`), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "locales", "zh-Hans.json"), []byte(`{"hi":"你好"}`), 0o644)

	runComplete := func(args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		full := append([]string{"__complete"}, args...)
		code := executeCLI(full, &out, &errBuf)
		if code != 0 {
			t.Fatalf("__complete %v exited %d: stderr=%s", args, code, errBuf.String())
		}
		return out.String()
	}

	// Root command completion.
	rootComp := runComplete("")
	for _, want := range []string{"build\t", "ctl\t", "dev\t", "icon\t", "package\t"} {
		if !strings.Contains(rootComp, want) {
			t.Fatalf("root completion missing %q:\n%s", want, rootComp)
		}
	}

	// ctl subcommand completion.
	ctlComp := runComplete("ctl", "")
	for _, want := range []string{"status\t", "tree\t", "i18n\t", "windows\t", "env\t", "raw\t"} {
		if !strings.Contains(ctlComp, want) {
			t.Fatalf("ctl completion missing %q:\n%s", want, ctlComp)
		}
	}

	// Project-aware ctl i18n locale completion.
	locComp := runComplete("ctl", "i18n", "locale", "")
	for _, want := range []string{"en\t", "ja\t", "zh-Hans\t", "en-XA\t", "ar-XB\t", "reset\t"} {
		if !strings.Contains(locComp, want) {
			t.Fatalf("ctl i18n locale completion missing %q:\n%s", want, locComp)
		}
	}

	// build --platform completion.
	platComp := runComplete("build", "--platform", "")
	for _, want := range []string{"darwin/universal\t", "linux/amd64\t", "windows/arm64\t"} {
		if !strings.Contains(platComp, want) {
			t.Fatalf("build --platform completion missing %q:\n%s", want, platComp)
		}
	}

	// CSV flag completion for package --format.
	csvComp := runComplete("package", "--format", "dmg,")
	if strings.Contains(csvComp, "dmg,dmg") {
		t.Fatalf("CSV completion repeated already selected format:\n%s", csvComp)
	}
	for _, want := range []string{"dmg,tar.gz\t", "dmg,deb\t", "dmg,zip\t"} {
		if !strings.Contains(csvComp, want) {
			t.Fatalf("CSV completion missing %q:\n%s", want, csvComp)
		}
	}

	// dev --overlay completion.
	if ov := runComplete("dev", "--overlay", ""); !strings.Contains(ov, "damage\t") {
		t.Fatalf("dev --overlay completion missing damage:\n%s", ov)
	}

	// Generate completion scripts for all 4 shells and confirm they wire __complete.
	for _, sh := range []string{"bash", "zsh", "fish", "powershell"} {
		var out, errBuf bytes.Buffer
		if code := executeCLI([]string{"completion", sh}, &out, &errBuf); code != 0 {
			t.Fatalf("completion %s exited %d: %s", sh, code, errBuf.String())
		}
		if !strings.Contains(out.String(), "__complete") {
			t.Fatalf("completion %s script does not invoke __complete:\n%s", sh, out.String())
		}
	}

	// Ensure etch i18n check works end-to-end via Cobra reading etch.json.
	var chkOut, chkErr bytes.Buffer
	if code := executeCLI([]string{"i18n", "check"}, &chkOut, &chkErr); code != 0 {
		t.Fatalf("etch i18n check failed (%d): %s %s", code, chkOut.String(), chkErr.String())
	}
}

func TestGeneratedCtlCommandsHelpAndLiveCompletion(t *testing.T) {
	t.Setenv("NO_COLOR", "1")

	// 1. Grouped ctl --help shows all sections and utilities.
	var ctlHelp, errBuf bytes.Buffer
	if code := executeCLI([]string{"ctl", "--help"}, &ctlHelp, &errBuf); code != 0 {
		t.Fatalf("ctl --help exited %d: %s", code, errBuf.String())
	}
	for _, want := range []string{"SESSION & SERVER", "UI INSPECTION", "PERFORMANCE & TELEMETRY", "ENVIRONMENT & OVERRIDES", "UTILITIES", "tree", "windows", "sessions", "raw"} {
		if !strings.Contains(ctlHelp.String(), want) {
			t.Fatalf("ctl --help missing %q:\n%s", want, ctlHelp.String())
		}
	}

	// 2. Per-command ctl tree --help exposes only tree-relevant flags.
	var treeHelp bytes.Buffer
	if code := executeCLI([]string{"ctl", "tree", "--help"}, &treeHelp, &errBuf); code != 0 {
		t.Fatalf("ctl tree --help exited %d: %s", code, errBuf.String())
	}
	for _, want := range []string{"--filter", "--depth", "--max-children", "--interactive", "--flat", "--addr", "--json"} {
		if !strings.Contains(treeHelp.String(), want) {
			t.Fatalf("ctl tree --help missing %q:\n%s", want, treeHelp.String())
		}
	}
	if strings.Contains(treeHelp.String(), "--out") {
		t.Fatalf("ctl tree --help should not advertise --out:\n%s", treeHelp.String())
	}

	// 3. Typo suggestion works cleanly on ctl and i18n subcommands.
	var typoOut, typoErr bytes.Buffer
	if code := executeCLI([]string{"ctl", "tre"}, &typoOut, &typoErr); code != 2 {
		t.Fatalf("ctl tre exited %d, want 2", code)
	}
	if !strings.Contains(typoErr.String(), "unknown command") || !strings.Contains(typoErr.String(), "Did you mean:") || !strings.Contains(typoErr.String(), "tree") {
		t.Fatalf("expected unknown command / Did you mean: tree, got:\n%s", typoErr.String())
	}

	var i18nTypoOut, i18nTypoErr bytes.Buffer
	if code := executeCLI([]string{"--no-color", "i18n", "chek"}, &i18nTypoOut, &i18nTypoErr); code != 2 {
		t.Fatalf("i18n chek exited %d, want 2", code)
	}
	if !strings.Contains(i18nTypoErr.String(), "Did you mean:") || !strings.Contains(i18nTypoErr.String(), "check") {
		t.Fatalf("expected Did you mean: check, got:\n%s", i18nTypoErr.String())
	}

	// 4. Live server completion probe returns runtime values and merges static fallbacks.
	srv, err := ctl.ListenWithOptions("127.0.0.1:0", nil, ctl.ServerOptions{
		DisableGlobals: true,
		Commands: map[string]ctl.RawCommandHandler{
			"my-custom-cmd": func(_ []string, _ string) (any, error) {
				return map[string]bool{"ok": true}, nil
			},
			"i18n": func(_ []string, _ string) (any, error) {
				return map[string]any{"supported_languages": []string{"en", "ko", "fr"}}, nil
			},
			"windows": func(_ []string, _ string) (any, error) {
				return []map[string]any{{"id": 42, "title": "Editor", "width": 1200, "height": 800}}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("ctl.ListenWithOptions: %v", err)
	}
	defer srv.Close()

	runLiveComp := func(args ...string) string {
		t.Helper()
		var out, eb bytes.Buffer
		full := append([]string{"__complete", "ctl", "--addr", srv.Addr()}, args...)
		if code := executeCLI(full, &out, &eb); code != 0 {
			t.Fatalf("__complete ctl %v exited %d: %s", args, code, eb.String())
		}
		return out.String()
	}

	if got := runLiveComp("i18n", "locale", ""); !strings.Contains(got, "ko\t") || !strings.Contains(got, "fr\t") {
		t.Fatalf("live i18n locale completion missing ko/fr:\n%s", got)
	}
	if got := runLiveComp("windows", "resize", "800", "600", ""); !strings.Contains(got, "42\t") {
		t.Fatalf("live windows resize completion missing window ID 42:\n%s", got)
	}
	if got := runLiveComp("raw", ""); !strings.Contains(got, "my-custom-cmd\t") || !strings.Contains(got, "tree\t") {
		t.Fatalf("live raw completion missing custom/builtin commands:\n%s", got)
	}

	// 5. Fast fail when ctl socket is unreachable.
	start := time.Now()
	var deadOut, deadErr bytes.Buffer
	if code := executeCLI([]string{"__complete", "ctl", "--addr", "127.0.0.1:1", "probe", ""}, &deadOut, &deadErr); code != 0 {
		t.Fatalf("unreachable completion exited %d: %s", code, deadErr.String())
	}
	if !strings.Contains(deadOut.String(), "overlay\t") {
		t.Fatalf("expected static probe fallback when live server unreachable:\n%s", deadOut.String())
	}
	if dur := time.Since(start); dur > 500*time.Millisecond {
		t.Fatalf("unreachable completion took %v, expected fast fail", dur)
	}
}

func TestForwardChangedFlagsSlice(t *testing.T) {
	t.Parallel()
	cmd := newDevCmd()
	if err := cmd.ParseFlags([]string{
		"--watch", ".",
		"--watch", "/path/two",
		"--watch-tokens", "a.json,b.json",
		"--live",
	}); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}
	got := forwardChangedFlags(cmd, "watch", "watch-tokens", "live")
	want := []string{
		"--watch", ".",
		"--watch", "/path/two",
		"--watch-tokens", "a.json",
		"--watch-tokens", "b.json",
		"--live",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("forwardChangedFlags = %#v, want %#v", got, want)
	}
}

func TestGoToolInvocationFormatting(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("ETCH_CLI_INVOCATION", "")

	for _, tc := range []struct {
		arg0 string
		want bool
	}{
		{"/var/folders/27/abc/T/go-build123456/b001/exe/etch", true},
		{"/Users/dev/Library/Caches/go-build/63/63685b-d/etch", true},
		{"/home/dev/.cache/go-build/ab/deadbeef-d/etch", true},
		{`C:\Users\dev\AppData\Local\go-build\ab\deadbeef-d\etch.exe`, true},
		{"/usr/local/bin/etch", false},
		{"/Users/dev/go/bin/etch", false},
		{"etch", false},
	} {
		if got := invokedViaGoTool(tc.arg0); got != tc.want {
			t.Errorf("invokedViaGoTool(%q) = %v, want %v", tc.arg0, got, tc.want)
		}
	}

	t.Setenv("ETCH_CLI_INVOCATION", "go tool etch")
	var out, errBuf bytes.Buffer
	if code := executeCLI([]string{"--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("go tool etch --help exited %d: %s", code, errBuf.String())
	}
	help := out.String()
	for _, want := range []string{
		"go tool etch <command> [flags]",
		"$ go tool etch dev",
		"$ go tool etch build --bundle",
		"Run 'go tool etch <command> --help'",
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("go tool help missing %q:\n%s", want, help)
		}
	}

	// Subcommand usage & error hints also render `go tool etch`.
	out.Reset()
	errBuf.Reset()
	if code := executeCLI([]string{"notarize", "--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("notarize --help exited %d: %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "go tool etch notarize [flags]") ||
		!strings.Contains(out.String(), "ETCH_APPLE_API_KEY=... ETCH_APPLE_API_KEY_ID=... go tool etch notarize") {
		t.Fatalf("notarize help did not rewrite invocation prefix:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := executeCLI([]string{"bild"}, &out, &errBuf); code != 2 {
		t.Fatalf("typo exited %d, want 2", code)
	}
	if !strings.Contains(errBuf.String(), "Run 'go tool etch --help'") {
		t.Fatalf("typo error hint missing go tool etch prefix:\n%s", errBuf.String())
	}
}

func TestKeygenAndSingleDashLongFlags(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	keyDir := filepath.Join(t.TempDir(), "keys")

	var out, errBuf bytes.Buffer
	if code := executeCLI([]string{"keygen", "-o", keyDir}, &out, &errBuf); code != 0 {
		t.Fatalf("etch keygen exited %d: stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"publicKey":`) || !strings.Contains(out.String(), "etch.json") {
		t.Fatalf("unexpected keygen output:\n%s", out.String())
	}
	// Single-dash long flag `-force` must work identically to `--force`.
	out.Reset()
	errBuf.Reset()
	if code := executeCLI([]string{"keygen", "-o", keyDir, "-force"}, &out, &errBuf); code != 0 {
		t.Fatalf("etch keygen -force exited %d: stderr=%s", code, errBuf.String())
	}

	// Single-dash long flag `-help` / build flags normalize cleanly.
	out.Reset()
	errBuf.Reset()
	if code := executeCLI([]string{"build", "-help"}, &out, &errBuf); code != 0 {
		t.Fatalf("etch build -help exited %d: stderr=%s", code, errBuf.String())
	}
	for _, want := range []string{"--release", "--sign", "--notarize", "--skip-notarize", "--skip-installer", "--update-key"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("build --help missing %q:\n%s", want, out.String())
		}
	}
}
