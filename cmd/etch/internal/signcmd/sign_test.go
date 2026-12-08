package signcmd

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBuildCodesignArgs(t *testing.T) {
	t.Parallel()
	adhoc := buildCodesignArgs("/tmp/Demo.app", "-", "", false)
	if slices.Contains(adhoc, "runtime") || slices.Contains(adhoc, "--timestamp") {
		t.Fatalf("ad-hoc signing should not include hardened runtime or timestamp: %v", adhoc)
	}
	devID := buildCodesignArgs("/tmp/Demo.app", "Developer ID Application: Test (TEAM)", "/tmp/ent.plist", false)
	for _, want := range []string{"--force", "--sign", "Developer ID Application: Test (TEAM)", "--options", "runtime", "--timestamp", "--entitlements", "/tmp/ent.plist", "/tmp/Demo.app"} {
		if !slices.Contains(devID, want) {
			t.Fatalf("Developer ID args missing %q: %v", want, devID)
		}
	}
}

func TestNotaryAuthMaterializationAndPrecedence(t *testing.T) {
	pem := "-----BEGIN PRIVATE KEY-----\nTESTKEYDATA\n-----END PRIVATE KEY-----"
	b64 := base64.StdEncoding.EncodeToString([]byte(pem))

	// Base64 key materializes as 0600 temp file and cleans up.
	args, cleanup, err := resolveNotaryAuthArgs(NotarizeOptions{
		Key:    b64,
		KeyID:  "KEY123",
		Issuer: "ISSUER456",
	})
	if err != nil {
		t.Fatalf("resolveNotaryAuthArgs(b64): %v", err)
	}
	var keyPath string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--key" {
			keyPath = args[i+1]
		}
	}
	if keyPath == "" {
		t.Fatalf("missing --key in %v", args)
	}
	st, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat temp .p8: %v", err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("temp .p8 permissions = %v, want 0600", st.Mode().Perm())
	}
	data, _ := os.ReadFile(keyPath)
	if string(data) != pem {
		t.Fatalf("decoded key = %q, want %q", string(data), pem)
	}
	cleanup()
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("expected temp .p8 cleanup")
	}

	// Missing credentials returns clean error.
	t.Setenv("ETCH_APPLE_API_KEY", "")
	t.Setenv("ETCH_APPLE_API_KEY_ID", "")
	t.Setenv("ETCH_APPLE_ID", "")
	t.Setenv("ETCH_APPLE_KEYCHAIN_PROFILE", "")
	if _, _, err := resolveNotaryAuthArgs(NotarizeOptions{}); err == nil {
		t.Fatal("expected error when no notarization credentials exist")
	}
}

func TestParseNotaryResult(t *testing.T) {
	t.Parallel()
	raw := []byte("Conducting pre-submission checks...\n{\"id\":\"abc-123\",\"message\":\"Package Approved\",\"status\":\"Accepted\"}\n")
	res, ok := parseNotaryResult(raw)
	if !ok || res.ID != "abc-123" || res.Status != "Accepted" {
		t.Fatalf("unexpected parsed result: %+v ok=%v", res, ok)
	}
}

func TestLiveAdHocSignAndNestedHelperOrderOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS codesign verification test")
	}
	dir := t.TempDir()
	modDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(modDir, "go.mod"), []byte("module example.com/signtest\n\ngo 1.24\n"), 0o644)
	_ = os.WriteFile(filepath.Join(modDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)

	appDir := filepath.Join(dir, "SignDemo.app")
	macOSDir := filepath.Join(appDir, "Contents", "MacOS")
	resBinDir := filepath.Join(appDir, "Contents", "Resources", "bin")
	_ = os.MkdirAll(macOSDir, 0o755)
	_ = os.MkdirAll(resBinDir, 0o755)

	mainBin := filepath.Join(macOSDir, "SignDemo")
	helperBin := filepath.Join(resBinDir, "helper")
	if cmd := exec.Command("go", "build", "-o", mainBin, "."); true {
		cmd.Dir = modDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build main: %v\n%s", err, out)
		}
	}
	if cmd := exec.Command("go", "build", "-o", helperBin, "."); true {
		cmd.Dir = modDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build helper: %v\n%s", err, out)
		}
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
	<key>CFBundleExecutable</key><string>SignDemo</string>
	<key>CFBundleIdentifier</key><string>com.test.signdemo</string>
	<key>CFBundleName</key><string>SignDemo</string>
	<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>`
	_ = os.WriteFile(filepath.Join(appDir, "Contents", "Info.plist"), []byte(plist), 0o644)

	nested, err := findNestedSignables(appDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(nested) != 1 || !strings.HasSuffix(nested[0], "helper") {
		t.Fatalf("expected helper in nested signables (and not mainExec), got %v", nested)
	}
	if err := Sign(Options{Artifact: appDir, Identity: "-"}); err != nil {
		t.Fatalf("Sign(ad-hoc): %v", err)
	}
	if err := Verify(appDir); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}
