package shell

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/os/mock"
)

func TestFileIcon(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	data, err := FileIcon(dir, 24)
	if err != nil {
		t.Fatal(err)
	}
	if img, err := png.Decode(bytes.NewReader(data)); err != nil || img.Bounds().Dx() != 24 {
		t.Errorf("FileIcon: %v, %v", img, err)
	}
	if _, err := FileIcon(dir, 0); err == nil {
		t.Error("FileIcon of size 0 did not fail")
	}
	if _, err := FileIcon(filepath.Join(dir, "missing"), 16); err == nil {
		t.Error("FileIcon of a missing file did not fail")
	}
}

func TestTypeIcon(t *testing.T) {
	t.Parallel()
	data, err := TypeIcon(".pdf", 24)
	if err != nil {
		t.Fatal(err)
	}
	if img, err := png.Decode(bytes.NewReader(data)); err != nil || img.Bounds().Dx() != 24 {
		t.Errorf("TypeIcon: %v, %v", img, err)
	}
	if _, err := TypeIcon("pdf", 0); err == nil {
		t.Error("TypeIcon of size 0 did not fail")
	}
}

func TestTrashItemRelativePath(t *testing.T) {
	t.Chdir(t.TempDir())
	defer func() { mock.Trashed = nil }()
	if err := TrashItem(filepath.Join("notes", "old.txt")); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if want := []string{filepath.Join(wd, "notes", "old.txt")}; !slices.Equal(mock.Trashed, want) {
		t.Errorf("TrashItem passed %q, want %q", mock.Trashed, want)
	}
}

func TestTrashItemResultRelativePath(t *testing.T) {
	t.Chdir(t.TempDir())
	defer func() { mock.Trashed = nil }()
	trashPath, err := TrashItemResult(filepath.Join("docs", "report.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	wantSrc := filepath.Join(wd, "docs", "report.pdf")
	if !slices.Equal(mock.Trashed, []string{wantSrc}) {
		t.Errorf("TrashItemResult recorded %q, want %q", mock.Trashed, wantSrc)
	}
	if trashPath == "" {
		t.Error("TrashItemResult returned an empty trash path")
	}
}

// TestPreviewItemRelativePath checks that a relative path reaches the
// backend absolute, as the preview needs a file URL.
func TestPreviewItemRelativePath(t *testing.T) {
	t.Chdir(t.TempDir())
	defer func() { mock.Previewed = nil }()
	if err := PreviewItem(filepath.Join("notes", "old.txt")); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if want := []string{filepath.Join(wd, "notes", "old.txt")}; !slices.Equal(mock.Previewed, want) {
		t.Errorf("PreviewItem passed %q, want %q", mock.Previewed, want)
	}
}

func TestInstalledApps(t *testing.T) {
	mock.Apps = []driver.Application{
		{Name: "zed", ID: "dev.zed.Zed", Path: "/Applications/Zed.app"},
		{Name: "Calculator", ID: "com.apple.calculator", Path: "/System/Applications/Calculator.app"},
		{Name: "Arc", ID: "company.thebrowser.Browser", Path: "/Applications/Arc.app"},
	}
	defer func() { mock.Apps, mock.Opened = nil, nil }()
	apps, err := InstalledApps()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range apps {
		names = append(names, a.Name)
	}
	if want := []string{"Arc", "Calculator", "zed"}; !slices.Equal(names, want) {
		t.Errorf("InstalledApps: %v, want %v", names, want)
	}
	if err := LaunchApp(apps[1]); err != nil || !slices.Equal(mock.Opened, []string{"/System/Applications/Calculator.app"}) {
		t.Errorf("LaunchApp: %v, opened %v", err, mock.Opened)
	}
	if err := LaunchApp(InstalledApp{Name: "nothing"}); err == nil {
		t.Error("LaunchApp of an app without a path did not fail")
	}
}

func TestDefaultApp(t *testing.T) {
	defer func() { mock.DefaultAppURLs = nil }()
	app, err := DefaultApp("https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if app.Path == "" {
		t.Error("DefaultApp returned an app without a path")
	}
	if want := []string{"https://example.com"}; !slices.Equal(mock.DefaultAppURLs, want) {
		t.Errorf("DefaultApp passed %q, want %q", mock.DefaultAppURLs, want)
	}
}

func TestCapabilityProbes(t *testing.T) {
	checks := []struct {
		name string
		flag driver.Capability
		fn   func() bool
	}{
		{"TraySupported", driver.CapTray, TraySupported},
		{"GlobalShortcutsSupported", driver.CapGlobalShortcut, GlobalShortcutsSupported},
		{"SecretsSupported", driver.CapSecrets, SecretsSupported},
		{"LoginItemSupported", driver.CapLoginItem, LoginItemSupported},
		{"PreviewItemSupported", driver.CapPreviewItem, PreviewItemSupported},
		{"TrashSupported", driver.CapTrash, TrashSupported},
		{"RecentDocumentsSupported", driver.CapRecentDocuments, RecentDocumentsSupported},
	}
	t.Cleanup(func() {
		host.OnMain(func() { fb.UnsupportedCaps = 0 })
	})
	for _, c := range checks {
		if !c.fn() {
			t.Fatalf("%s() = false with CapAll, want true", c.name)
		}
		host.OnMain(func() { fb.UnsupportedCaps = c.flag })
		if c.fn() {
			t.Fatalf("%s() = true with flag disabled, want false", c.name)
		}
		host.OnMain(func() { fb.UnsupportedCaps = 0 })
	}
}

func TestShowItemInFolder(t *testing.T) {
	defer func() { mock.Revealed = nil }()
	if err := ShowItemInFolder(""); err == nil {
		t.Fatal("ShowItemInFolder(\"\") succeeded, want error")
	}
	if err := ShowItemInFolder("/tmp/example.txt"); err != nil {
		t.Fatalf("ShowItemInFolder: %v", err)
	}
	if want := []string{"/tmp/example.txt"}; !slices.Equal(mock.Revealed, want) {
		t.Errorf("ShowItemInFolder passed %q, want %q", mock.Revealed, want)
	}
}
