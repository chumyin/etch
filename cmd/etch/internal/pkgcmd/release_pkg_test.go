package pkgcmd

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ekesti/etch/cmd/etch/internal/appconfig"
)

func makeTestPNG(t *testing.T, sz int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))
	for y := range sz {
		for x := range sz {
			img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 110, B: 230, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBuildDebFlatAndRPMFlat(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	iconPath := filepath.Join(dir, "icon.png")
	if err := os.WriteFile(iconPath, makeTestPNG(t, 128), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &appconfig.Config{
		Name:      "Incipit",
		Slug:      "incipit",
		ID:        "fm.elm.incipit",
		Version:   "1.0.0-alpha.15",
		Copyright: "Copyright © 2026 Example",
		License:   "AGPL-3.0-only",
		URLSchemes: []string{
			"incipit",
		},
		FileAssociations: []appconfig.FileAssociation{
			{Ext: []string{"inc"}, Name: "Incipit Doc"},
		},
		Linux: appconfig.LinuxConfig{
			Comment: "Story studio",
			Command: []string{"incipit"},
		},
	}

	stage := filepath.Join(dir, "stage")
	if err := os.MkdirAll(filepath.Join(stage, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "incipit"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "data", "theme.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, ".app-files"), []byte("incipit\ndata\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	desktopFiles, err := WriteLinuxDesktopFiles(cfg, stage, "incipit", iconPath)
	if err != nil {
		t.Fatalf("WriteLinuxDesktopFiles: %v", err)
	}
	if len(desktopFiles) != 3 {
		t.Fatalf("expected png + xml + desktop (3 files), got %v", desktopFiles)
	}

	installed := []string{"incipit", "data", ".app-files", "incipit.png", "incipit.xml", "incipit.desktop"}

	debPath, err := BuildDebFlat(cfg, stage, "incipit", "amd64", installed, iconPath)
	if err != nil {
		t.Fatalf("BuildDebFlat: %v", err)
	}
	if filepath.Base(debPath) != "incipit_1.0.0~alpha.15_amd64.deb" {
		t.Fatalf("unexpected deb filename: %s", filepath.Base(debPath))
	}
	rawDeb, err := os.ReadFile(debPath)
	if err != nil {
		t.Fatal(err)
	}
	members := parseArMembers(t, rawDeb[len("!<arch>\n"):])
	ctlFiles := readTarGzMap(t, members["control.tar.gz"])
	ctl := string(ctlFiles["./control"])
	if !strings.Contains(ctl, "Package: incipit\n") || !strings.Contains(ctl, "Version: 1.0.0~alpha.15\n") {
		t.Fatalf("unexpected deb control:\n%s", ctl)
	}
	dataFiles := readTarGzMap(t, members["data.tar.gz"])
	for _, want := range []string{
		"./opt/incipit/incipit",
		"./opt/incipit/data/theme.json",
		"./opt/incipit/.app-files",
		"./usr/share/applications/incipit.desktop",
		"./usr/share/mime/packages/incipit.xml",
		"./usr/share/icons/hicolor/256x256/apps/incipit.png",
		"./usr/share/icons/hicolor/512x512/apps/incipit.png",
		"./usr/bin/incipit",
	} {
		if _, ok := dataFiles[want]; !ok {
			t.Fatalf("deb data.tar.gz missing %q", want)
		}
	}

	rpmPath, err := BuildRPMFlat(cfg, stage, "incipit", "amd64", installed, iconPath)
	if err != nil {
		t.Fatalf("BuildRPMFlat: %v", err)
	}
	if filepath.Base(rpmPath) != "incipit-1.0.0~alpha.15-1.x86_64.rpm" {
		t.Fatalf("unexpected rpm filename: %s", filepath.Base(rpmPath))
	}
	rawRPM, err := os.ReadFile(rpmPath)
	if err != nil {
		t.Fatal(err)
	}
	// Verify RPM lead magic (0xedabeedb) and header magic (0x8eade801).
	if len(rawRPM) < 112 || !bytes.Equal(rawRPM[:4], []byte{0xed, 0xab, 0xee, 0xdb}) {
		t.Fatalf("RPM missing lead magic")
	}
	if !bytes.Equal(rawRPM[96:100], []byte{0x8e, 0xad, 0xe8, 0x01}) {
		t.Fatalf("RPM missing signature header magic at offset 96")
	}
	// Parse signature header length to locate main header and gzip CPIO payload.
	sigNIndex := binary.BigEndian.Uint32(rawRPM[104:108])
	sigHSize := binary.BigEndian.Uint32(rawRPM[108:112])
	sigEnd := 96 + 16 + int(sigNIndex)*16 + int(sigHSize)
	if rem := sigEnd % 8; rem != 0 {
		sigEnd += 8 - rem
	}
	if !bytes.Equal(rawRPM[sigEnd:sigEnd+4], []byte{0x8e, 0xad, 0xe8, 0x01}) {
		t.Fatalf("RPM missing main header magic at offset %d", sigEnd)
	}
	mainNIndex := binary.BigEndian.Uint32(rawRPM[sigEnd+8 : sigEnd+12])
	mainHSize := binary.BigEndian.Uint32(rawRPM[sigEnd+12 : sigEnd+16])
	payloadStart := sigEnd + 16 + int(mainNIndex)*16 + int(mainHSize)

	gz, err := gzip.NewReader(bytes.NewReader(rawRPM[payloadStart:]))
	if err != nil {
		t.Fatalf("RPM gzip payload open: %v", err)
	}
	defer gz.Close()
	cpioBytes, err := io.ReadAll(gz)
	if err != nil {
		t.Fatalf("RPM gzip payload read: %v", err)
	}
	cpioStr := string(cpioBytes)
	for _, want := range []string{
		"070701",
		"./opt/incipit/incipit",
		"./opt/incipit/data/theme.json",
		"./usr/share/applications/incipit.desktop",
		"./usr/share/mime/packages/incipit.xml",
		"./usr/bin/incipit",
		"TRAILER!!!",
	} {
		if !strings.Contains(cpioStr, want) {
			t.Fatalf("RPM CPIO payload missing %q", want)
		}
	}
}

func TestInstallScriptsAndNSISRender(t *testing.T) {
	t.Parallel()
	cfg := &appconfig.Config{
		Name:      "Incipit",
		Slug:      "incipit",
		ID:        "fm.elm.incipit",
		Version:   "1.0.0-alpha.15",
		Copyright: "Copyright © 2026 Example",
		URLSchemes: []string{
			"incipit",
		},
		FileAssociations: []appconfig.FileAssociation{
			{Ext: []string{"md"}, Name: "Markdown"},
		},
		Linux: appconfig.LinuxConfig{
			Command: []string{"incipit"},
		},
		Updates: &appconfig.UpdatesConfig{
			PublicKey:    "e4/9vEg7YHXubs0aHgZYBZ2zv+SiAXIcWgbzNg3N29g=",
			FeedURL:      "https://incipit.updates.elm.fm",
			URL:          "https://incipit.data.elm.fm",
			ArtifactsURL: "https://incipit.data.elm.fm/releases/v{version}",
		},
	}

	sh := RenderInstallScript(InstallScriptOptions{Config: cfg, Channel: "prerelease"})
	for _, want := range []string{
		"Made by etch build.",
		"app-update-artifact-v2",
		"channel='prerelease'",
		"feed='https://incipit.updates.elm.fm/'",
		"public_key='e4/9vEg7YHXubs0aHgZYBZ2zv+SiAXIcWgbzNg3N29g='",
		"INCIPIT_DOWNLOAD_URL",
	} {
		if !strings.Contains(sh, want) {
			t.Fatalf("install.sh missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(sh), "mygo") {
		t.Fatal("install.sh must not reference mygo")
	}

	ps1 := RenderInstallPS1(cfg)
	for _, want := range []string{
		"Made by etch build.",
		"$setupPrefix = 'incipit-setup-'",
		"$releases = 'https://incipit.data.elm.fm/releases/v1.0.0-alpha.15/'",
		"$env:INCIPIT_DOWNLOAD_URL",
	} {
		if !strings.Contains(ps1, want) {
			t.Fatalf("install.ps1 missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(ps1), "mygo") {
		t.Fatal("install.ps1 must not reference mygo")
	}

	nsi, err := RenderNSISScript(cfg, "incipit-setup-1.0.0-alpha.15-amd64.exe", "Incipit.exe", "  File \"Incipit.exe\"\n", "")
	if err != nil {
		t.Fatalf("RenderNSISScript: %v", err)
	}
	for _, want := range []string{
		"Unicode true",
		`Software\Microsoft\Windows\CurrentVersion\Uninstall\fm.elm.incipit`,
		`InstallDir "$LOCALAPPDATA\Programs\Incipit"`,
		`DisplayVersion`,
		"ETCH_APP_DIR",
	} {
		if !strings.Contains(nsi, want) {
			t.Fatalf("NSIS script missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(nsi), "mygo") {
		t.Fatal("NSIS script must not reference mygo")
	}
}
