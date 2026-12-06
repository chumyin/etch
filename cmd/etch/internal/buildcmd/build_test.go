package buildcmd

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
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
	iconSrc := filepath.Join(dir, "demo.icns")
	if err := os.WriteFile(iconSrc, []byte("icns-stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	bundleOut, err := Execute(Options{
		WorkDir:    dir,
		Pkg:        ".",
		Bundle:     true,
		TargetOS:   "darwin",
		TargetArch: "arm64",
		AppName:    "Demo",
		BundleID:   "com.test.demo",
		Version:    "1.2.3",
		Icon:       iconSrc,
		URLSchemes: []string{"demo", "etch+app"},
		Strip:      true,
	})
	if err != nil {
		t.Fatalf("Execute --bundle failed: %v", err)
	}
	binPath := filepath.Join(bundleOut, "Contents", "MacOS", "Demo")
	if st, serr := os.Stat(binPath); serr != nil || st.IsDir() || st.Size() == 0 {
		t.Fatalf("missing bundled binary %s: st=%v err=%v", binPath, st, serr)
	}
	if _, err := os.Stat(filepath.Join(bundleOut, "Contents", "Resources", "demo.icns")); err != nil {
		t.Fatalf("missing Resources icon: %v", err)
	}
	plistBytes, err := os.ReadFile(filepath.Join(bundleOut, "Contents", "Info.plist"))
	if err != nil {
		t.Fatalf("read Info.plist failed: %v", err)
	}
	plist := string(plistBytes)
	for _, want := range []string{
		"<string>Demo</string>",
		"<string>com.test.demo</string>",
		"<string>1.2.3</string>",
		"<key>CFBundleIconFile</key>",
		"<string>demo.icns</string>",
		"<string>13.0</string>",
		"<string>etch+app</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Fatalf("Info.plist missing %s:\n%s", want, plist)
		}
	}
}

func makeMinimalICO() []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&b, binary.LittleEndian, uint16(1)) // icon type
	_ = binary.Write(&b, binary.LittleEndian, uint16(1)) // 1 image
	// ICONDIRENTRY (16 bytes): 16x16, PNG payload at offset 22 (len=8)
	b.Write([]byte{16, 16, 0, 0})
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))  // planes
	_ = binary.Write(&b, binary.LittleEndian, uint16(32)) // bpp
	_ = binary.Write(&b, binary.LittleEndian, uint32(8))  // bytes in res
	_ = binary.Write(&b, binary.LittleEndian, uint32(22)) // offset
	b.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	return b.Bytes()
}

func utf16Bytes(s string) []byte {
	var out []byte
	for _, c := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, c)
	}
	return out
}

func TestBuildBundleWindowsEmbedsResourcesAndGUI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		arch      string
		console   bool
		wantSub   uint16
	}{
		{"amd64", false, 2}, // IMAGE_SUBSYSTEM_WINDOWS_GUI
		{"arm64", true, 3},  // IMAGE_SUBSYSTEM_WINDOWS_CUI
	} {
		t.Run(tc.arch, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/winbundle\n\ngo 1.24\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			icoPath := filepath.Join(dir, "app.ico")
			if err := os.WriteFile(icoPath, makeMinimalICO(), 0o644); err != nil {
				t.Fatal(err)
			}

			exeOut, err := Execute(Options{
				WorkDir:    dir,
				Pkg:        ".",
				Bundle:     true,
				TargetOS:   "windows",
				TargetArch: tc.arch,
				AppName:    "WinDemo",
				BundleID:   "com.test.windemo",
				Version:    "2.3.4",
				Icon:       icoPath,
				Console:    tc.console,
				Strip:      true,
			})
			if err != nil {
				t.Fatalf("Execute windows --bundle failed: %v", err)
			}
			if !strings.HasSuffix(exeOut, ".exe") || strings.Contains(exeOut, ".app") {
				t.Fatalf("unexpected Windows bundle output path %q", exeOut)
			}
			// Temporary .syso must have been cleaned up.
			if matches, _ := filepath.Glob(filepath.Join(dir, "*.syso")); len(matches) != 0 {
				t.Fatalf("expected temporary .syso cleanup, left %v", matches)
			}

			pf, err := pe.Open(exeOut)
			if err != nil {
				t.Fatalf("pe.Open(%s): %v", exeOut, err)
			}
			defer pf.Close()
			if oh, ok := pf.OptionalHeader.(*pe.OptionalHeader64); !ok || oh.Subsystem != tc.wantSub {
				t.Fatalf("PE Subsystem = %#v, want %d", pf.OptionalHeader, tc.wantSub)
			}
			rsrc := pf.Section(".rsrc")
			if rsrc == nil {
				t.Fatal("expected .rsrc section in bundled Windows PE")
			}
			data, err := rsrc.Data()
			if err != nil {
				t.Fatalf("rsrc.Data: %v", err)
			}
			if !bytes.Contains(data, utf16Bytes("EtchIdentifier")) || !bytes.Contains(data, utf16Bytes("com.test.windemo")) {
				t.Fatal(".rsrc missing VS_VERSION_INFO EtchIdentifier / BundleID")
			}
			if !bytes.Contains(data, []byte("PerMonitorV2")) {
				t.Fatal(".rsrc missing PerMonitorV2 DPI manifest")
			}
		})
	}
}

func TestBuildBundleLinuxCreatesAppDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/linuxbundle\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svgPath := filepath.Join(dir, "app.svg")
	if err := os.WriteFile(svgPath, []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644); err != nil {
		t.Fatal(err)
	}

	appDir, err := Execute(Options{
		WorkDir:    dir,
		Pkg:        ".",
		Bundle:     true,
		TargetOS:   "linux",
		TargetArch: "amd64",
		AppName:    "LinuxDemo",
		BundleID:   "com.test.linuxdemo",
		Icon:       svgPath,
		URLSchemes: []string{"etch"},
		Strip:      true,
	})
	if err != nil {
		t.Fatalf("Execute linux --bundle failed: %v", err)
	}
	if !strings.HasSuffix(appDir, ".AppDir") {
		t.Fatalf("expected .AppDir suffix, got %q", appDir)
	}
	if st, err := os.Stat(filepath.Join(appDir, "usr", "bin", "LinuxDemo")); err != nil || st.Size() == 0 {
		t.Fatalf("missing AppDir binary: st=%v err=%v", st, err)
	}
	if _, err := os.Stat(filepath.Join(appDir, "usr", "share", "icons", "hicolor", "scalable", "apps", "LinuxDemo.svg")); err != nil {
		t.Fatalf("missing AppDir hicolor svg icon: %v", err)
	}
	desktop, err := os.ReadFile(filepath.Join(appDir, "LinuxDemo.desktop"))
	if err != nil {
		t.Fatalf("read .desktop: %v", err)
	}
	for _, want := range []string{"Name=LinuxDemo", "Exec=LinuxDemo %U", "StartupWMClass=com.test.linuxdemo", "MimeType=x-scheme-handler/etch;"} {
		if !strings.Contains(string(desktop), want) {
			t.Fatalf(".desktop missing %s:\n%s", want, string(desktop))
		}
	}

	// Reject unsupported --bundle TargetOS.
	if _, err := Execute(Options{WorkDir: dir, Pkg: ".", Bundle: true, TargetOS: "plan9", TargetArch: "amd64", AppName: "Bad"}); err == nil {
		t.Fatal("expected error for unsupported --bundle target OS")
	}
	// Reject path separators or control chars in AppName.
	if _, err := Execute(Options{WorkDir: dir, Pkg: ".", Bundle: true, TargetOS: "linux", TargetArch: "amd64", AppName: "Bad/Name"}); err == nil {
		t.Fatal("expected error for slash in AppName")
	}

	// Spaces in AppName + relative Icon + no-icon omission.
	appDirSp, err := Execute(Options{
		WorkDir:    dir,
		Pkg:        ".",
		Bundle:     true,
		TargetOS:   "linux",
		TargetArch: "amd64",
		AppName:    "My Demo App",
	})
	if err != nil {
		t.Fatalf("Execute linux --bundle with space name failed: %v", err)
	}
	deskSp, err := os.ReadFile(filepath.Join(appDirSp, "My Demo App.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(deskSp), `Exec="My Demo App" %U`) || strings.Contains(string(deskSp), "\nIcon=") {
		t.Fatalf("unexpected desktop entry for space-named iconless bundle:\n%s", string(deskSp))
	}
	appRun, err := os.ReadFile(filepath.Join(appDirSp, "AppRun"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(appRun), `'My Demo App'`) {
		t.Fatalf("expected quoted binary name in AppRun:\n%s", string(appRun))
	}
}

