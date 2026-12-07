package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	for _, want := range []string{"DEVELOPMENT", "BUILD & RELEASE", "TOOLING", "dev", "ctl", "build", "icon", "sign", "notarize", "package", "i18n", "completion"} {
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
