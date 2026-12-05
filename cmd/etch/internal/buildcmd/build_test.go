package buildcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildBundleCreatesAppStructure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/bundleapp\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bundleOut, err := Execute(Options{
		WorkDir:  dir,
		Pkg:      ".",
		Bundle:   true,
		AppName:  "Demo",
		BundleID: "com.test.demo",
		Version:  "1.2.3",
		Strip:    true,
	})
	if err != nil {
		t.Fatalf("Execute --bundle failed: %v", err)
	}
	binPath := filepath.Join(bundleOut, "Contents", "MacOS", "Demo")
	if st, serr := os.Stat(binPath); serr != nil || st.IsDir() || st.Size() == 0 {
		t.Fatalf("missing bundled binary %s: st=%v err=%v", binPath, st, serr)
	}
	plistBytes, err := os.ReadFile(filepath.Join(bundleOut, "Contents", "Info.plist"))
	if err != nil {
		t.Fatalf("read Info.plist failed: %v", err)
	}
	plist := string(plistBytes)
	for _, want := range []string{"<string>Demo</string>", "<string>com.test.demo</string>", "<string>1.2.3</string>"} {
		if !strings.Contains(plist, want) {
			t.Fatalf("Info.plist missing %s:\n%s", want, plist)
		}
	}
}
