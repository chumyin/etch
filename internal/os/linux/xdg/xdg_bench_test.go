//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func setupBenchXDGEnv(b *testing.B, numApps, numGlobs int) (dataDir, desktopFile, samplePNG string) {
	b.Helper()
	tmp := b.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	dataDir = filepath.Join(tmp, "data")
	appDir := filepath.Join(dataDir, "applications")
	mimeDir := filepath.Join(dataDir, "mime")
	iconDir := filepath.Join(dataDir, "icons", "hicolor", "48x48", "apps")
	mimeIconDir := filepath.Join(dataDir, "icons", "hicolor", "48x48", "mimetypes")
	for _, d := range []string{cfgDir, appDir, mimeDir, iconDir, mimeIconDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			b.Fatal(err)
		}
	}

	b.Setenv("XDG_CONFIG_HOME", cfgDir)
	b.Setenv("XDG_CONFIG_DIRS", cfgDir)
	b.Setenv("XDG_DATA_HOME", dataDir)
	b.Setenv("XDG_DATA_DIRS", dataDir)
	b.Setenv("XDG_CURRENT_DESKTOP", "niri")
	b.Setenv("LANG", "en_US.UTF-8")
	b.Setenv("LC_ALL", "")
	b.Setenv("LC_MESSAGES", "")
	b.Setenv("LANGUAGE", "")

	// Generate realistic multi-locale .desktop entries.
	for i := range numApps {
		name := fmt.Sprintf("org.example.app%03d.desktop", i)
		var buf strings.Builder
		fmt.Fprintf(&buf, "[Desktop Entry]\nType=Application\nName=Example App %d\n", i)
		for _, loc := range []string{"de", "es", "fr", "ja", "ko", "pt_BR", "ru", "zh_CN", "zh_TW"} {
			fmt.Fprintf(&buf, "Name[%s]=App %d (%s)\n", loc, i, loc)
		}
		fmt.Fprintf(&buf, "Comment=Sample desktop entry %d\nExec=/bin/true %%u\nIcon=app-%03d\n", i, i)
		if i == numApps-1 {
			buf.WriteString("MimeType=text/plain;application/x-compressed-tar;x-scheme-handler/https;\n")
		} else {
			fmt.Fprintf(&buf, "MimeType=application/x-demo-%d;text/x-demo-%d;\n", i, i)
		}
		buf.WriteString("Categories=Utility;\n")
		p := filepath.Join(appDir, name)
		if err := os.WriteFile(p, []byte(buf.String()), 0o644); err != nil {
			b.Fatal(err)
		}
		if i == numApps-1 {
			desktopFile = p
		}
	}

	// Generate realistic mimeapps.list.
	mimeapps := fmt.Sprintf("[Default Applications]\nx-scheme-handler/https=org.example.app%03d.desktop;\napplication/x-compressed-tar=org.example.app%03d.desktop;\n", numApps-1, numApps-1)
	if err := os.WriteFile(filepath.Join(cfgDir, "mimeapps.list"), []byte(mimeapps), 0o644); err != nil {
		b.Fatal(err)
	}

	// Generate realistic ~1000-line shared-mime-info globs2 database.
	var globs strings.Builder
	globs.WriteString("# generated globs2 for benchmark\n")
	for i := range numGlobs {
		fmt.Fprintf(&globs, "50:application/x-ext-%d:*.ext%d\n", i, i)
	}
	globs.WriteString("50:application/gzip:*.gz\n")
	globs.WriteString("50:application/x-compressed-tar:*.tar.gz\n")
	globs.WriteString("50:image/png:*.png\n")
	globs.WriteString("50:text/x-makefile:Makefile*\n")
	if err := os.WriteFile(filepath.Join(mimeDir, "globs2"), []byte(globs.String()), 0o644); err != nil {
		b.Fatal(err)
	}

	// Generate 48x48 icons so FileIcon/TypeIcon exercise lookup + scaling.
	img := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := range 48 {
		for x := range 48 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 5), G: uint8(y * 5), B: 180, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		b.Fatal(err)
	}
	iconName := fmt.Sprintf("app-%03d.png", numApps-1)
	if err := os.WriteFile(filepath.Join(iconDir, iconName), pngBuf.Bytes(), 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mimeIconDir, "image-png.png"), pngBuf.Bytes(), 0o644); err != nil {
		b.Fatal(err)
	}
	samplePNG = filepath.Join(tmp, "sample.png")
	if err := os.WriteFile(samplePNG, pngBuf.Bytes(), 0o644); err != nil {
		b.Fatal(err)
	}
	return dataDir, desktopFile, samplePNG
}

func BenchmarkDesktopEntryID(b *testing.B) {
	b.Setenv("GIO_LAUNCHED_DESKTOP_FILE", "")
	b.Setenv("BAMF_DESKTOP_FILE_HINT", "")
	b.ReportAllocs()
	for b.Loop() {
		if DesktopEntryID() == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkParseDesktopEntry(b *testing.B) {
	b.Setenv("LANG", "zh_CN.UTF-8")
	b.Setenv("LC_ALL", "")
	b.Setenv("LC_MESSAGES", "")
	b.Setenv("LANGUAGE", "")
	raw := []byte(`[Desktop Entry]
Type=Application
Name=Visual Studio Code
Name[de]=Visual Studio Code
Name[fr]=Visual Studio Code
Name[ja]=Visual Studio Code
Name[zh_CN]=Visual Studio Code 中文
Comment=Code Editing. Redefined.
Exec=/usr/bin/code --unity-launch %F
Icon=vscode
Terminal=false
Categories=TextEditor;Development;IDE;
MimeType=text/plain;inode/directory;application/x-code-workspace;
OnlyShowIn=GNOME;KDE;niri;
`)
	b.ReportAllocs()
	for b.Loop() {
		e := parseDesktopEntry("code.desktop", "/usr/share/applications/code.desktop", raw)
		if e.Name == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkApplications(b *testing.B) {
	setupBenchXDGEnv(b, 100, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		apps, err := Applications()
		if err != nil || len(apps) != 100 {
			b.Fatalf("Applications = %d, %v", len(apps), err)
		}
	}
}

func BenchmarkDefaultApp(b *testing.B) {
	setupBenchXDGEnv(b, 100, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		app, err := DefaultApp("/tmp/archive.tar.gz")
		if err != nil || app.ID == "" {
			b.Fatalf("DefaultApp = %+v, %v", app, err)
		}
	}
}

func BenchmarkGuessMIMEType(b *testing.B) {
	setupBenchXDGEnv(b, 10, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if mt := guessMIMEType("/tmp/backup.tar.gz"); mt != "application/x-compressed-tar" {
			b.Fatalf("guessMIMEType = %q", mt)
		}
	}
}

func BenchmarkFileIcon(b *testing.B) {
	_, desktopFile, _ := setupBenchXDGEnv(b, 10, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pngBytes, err := FileIcon(desktopFile, 32)
		if err != nil || len(pngBytes) == 0 {
			b.Fatalf("FileIcon = %d, %v", len(pngBytes), err)
		}
	}
}

func BenchmarkTypeIcon(b *testing.B) {
	setupBenchXDGEnv(b, 10, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pngBytes, err := TypeIcon(".png", 32)
		if err != nil || len(pngBytes) == 0 {
			b.Fatalf("TypeIcon = %d, %v", len(pngBytes), err)
		}
	}
}

func BenchmarkBusSignalMatchAndDispatch(b *testing.B) {
	bus := NewBus(nil)
	ep := &bus.session
	var hits int
	filters := []signalFilter{
		{Path: PortalPath, Iface: SettingsPortalIface, Member: "SettingChanged"},
		{Iface: PortalRequestIface, Member: "Response"},
		{Path: dbusPath, Iface: dbusDest, Member: "NameOwnerChanged", Arg0: PortalDest},
		{Path: notifyPath, Iface: notifyIface, Member: "ActionInvoked"},
		{Path: notifyPath, Iface: notifyIface, Member: "NotificationClosed"},
		{Path: dbusPath, Iface: dbusDest, Member: "NameOwnerChanged", Arg0: notifyDest},
		{Path: PortalPath, Iface: GlobalShortcutsPortalIface, Member: "Activated"},
		{Path: PortalPath, Iface: GlobalShortcutsPortalIface, Member: "ShortcutsChanged"},
	}
	for i, f := range filters {
		ep.subs[uint64(i+1)] = signalSub{filter: f, handler: func(*dbus.Signal) { hits++ }}
	}
	sig := &dbus.Signal{
		Path: PortalPath,
		Name: SettingsPortalIface + ".SettingChanged",
		Body: []any{AppearanceSettingsNS, "color-scheme", dbus.MakeVariant(uint32(1))},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		bus.dispatchSignal(ep, sig)
	}
	if hits == 0 {
		b.Fatal("no hits")
	}
}

func BenchmarkPortalSettingsLive(b *testing.B) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		b.Skip("DBUS_SESSION_BUS_ADDRESS not set")
	}
	bus := NewBus(nil)
	defer bus.Close()
	portal := NewPortal(bus)
	defer portal.Close()
	portal.WatchSettings(func(string, string, dbus.Variant) {})

	b.Run("DoubleClick", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if dc := portal.DoubleClick(); dc.Time <= 0 {
				b.Fatal("invalid double click")
			}
		}
	})
	b.Run("ColorScheme", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = portal.ColorScheme()
		}
	})
	b.Run("ButtonLayout", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = portal.ButtonLayout()
		}
	})
	b.Run("AllThemeQueries", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = portal.ColorScheme()
			_, _ = portal.ButtonLayout()
			_ = portal.UIFont()
			_ = portal.FontRendering()
			_ = portal.DoubleClick()
			_ = portal.Preferences()
		}
	})
}

func BenchmarkStartupWatchSettingsLive(b *testing.B) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		b.Skip("DBUS_SESSION_BUS_ADDRESS not set")
	}
	b.ReportAllocs()
	for b.Loop() {
		bus := NewBus(nil)
		portal := NewPortal(bus)
		portal.WatchSettings(func(string, string, dbus.Variant) {})
		portal.Close()
		bus.Close()
	}
}

func TestPortalSettingsCacheLiveUpdateAndInvalidation(t *testing.T) {
	p := NewPortal(NewBus(nil))
	defer p.Close()

	// Seed a loaded cache as if WatchSettings + ReadAll completed.
	p.mu.Lock()
	p.settingsWatchStarted = true
	p.settingsListening = true
	p.settingsLoaded = true
	p.settingsAvailable = true
	p.settingsCache = map[string]map[string]dbus.Variant{
		AppearanceSettingsNS:     {"color-scheme": dbus.MakeVariant(uint32(2))},
		GnomeWMSettingsNS:        {"button-layout": dbus.MakeVariant("appmenu:minimize,maximize,close")},
		GnomePeripheralsMouseNS:  {"double-click": dbus.MakeVariant(uint32(500))},
		GnomeInterfaceSettingsNS: {"font-name": dbus.MakeVariant("Inter 11")},
	}
	p.rebuildDerivedSettingsLocked()
	p.mu.Unlock()

	if scheme, ok := p.ColorScheme(); !ok || scheme != 2 {
		t.Fatalf("ColorScheme = (%d, %v), want (2, true)", scheme, ok)
	}
	if s, e := p.ButtonLayout(); s != "" || e != "minimize,maximize,close" {
		t.Fatalf("ButtonLayout = (%q, %q)", s, e)
	}
	if got := p.UIFont(); got != "Inter" {
		t.Fatalf("UIFont = %q, want Inter", got)
	}
	if dc := p.DoubleClick(); dc.Time.Milliseconds() != 500 {
		t.Fatalf("DoubleClick = %v, want 500ms", dc.Time)
	}

	// Simulate SettingChanged updating color-scheme to dark (1) and button-layout.
	var notified int
	p.mu.Lock()
	p.settingsListeners = append(p.settingsListeners, func(ns, key string, _ dbus.Variant) {
		notified++
		if key == "color-scheme" {
			if scheme, ok := p.ColorScheme(); !ok || scheme != 1 {
				t.Errorf("ColorScheme inside SettingChanged callback = (%d, %v), want (1, true)", scheme, ok)
			}
		}
	})
	p.mu.Unlock()

	p.handleSettingChanged(&dbus.Signal{
		Path: PortalPath,
		Name: SettingsPortalIface + ".SettingChanged",
		Body: []any{AppearanceSettingsNS, "color-scheme", dbus.MakeVariant(uint32(1))},
	})
	p.handleSettingChanged(&dbus.Signal{
		Path: PortalPath,
		Name: SettingsPortalIface + ".SettingChanged",
		Body: []any{GnomeWMSettingsNS, "button-layout", dbus.MakeVariant("close,minimize:")},
	})
	if notified != 2 {
		t.Fatalf("notified = %d, want 2", notified)
	}
	if s, e := p.ButtonLayout(); s != "close,minimize" || e != "" {
		t.Fatalf("updated ButtonLayout = (%q, %q)", s, e)
	}

	// Simulate portal restart via NameOwnerChanged: cache must invalidate.
	p.handlePortalOwnerChanged(":1.10", ":1.11")
	p.mu.Lock()
	loaded := p.settingsLoaded
	p.mu.Unlock()
	if loaded {
		t.Fatal("settingsLoaded still true after NameOwnerChanged")
	}
}

func TestAppsCachesInvalidateOnDiskMutations(t *testing.T) {
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "config")
	data := filepath.Join(tmp, "data")
	appDir := filepath.Join(data, "applications")
	mimeDir := filepath.Join(data, "mime")
	for _, d := range []string{cfg, appDir, mimeDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_CONFIG_DIRS", cfg)
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_DATA_DIRS", data)
	t.Setenv("XDG_CURRENT_DESKTOP", "niri")

	// 1. globs2 cache invalidation on atomic rewrite.
	globsPath := filepath.Join(mimeDir, "globs2")
	if err := writeFileAtomic(globsPath, []byte("50:application/x-first:*.custom\n")); err != nil {
		t.Fatal(err)
	}
	if got := guessMIMEType("/tmp/test.custom"); got != "application/x-first" {
		t.Fatalf("first guessMIMEType = %q", got)
	}
	if err := writeFileAtomic(globsPath, []byte("50:application/x-second:*.custom\n")); err != nil {
		t.Fatal(err)
	}
	if got := guessMIMEType("/tmp/test.custom"); got != "application/x-second" {
		t.Fatalf("updated guessMIMEType = %q, want application/x-second", got)
	}

	// 2. Desktop entry + mimeapps cache invalidation on file add & mimeapps update.
	if err := writeFileAtomic(filepath.Join(appDir, "a.desktop"), []byte("[Desktop Entry]\nType=Application\nName=App A\nExec=/bin/true\n")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(cfg, "mimeapps.list"), []byte("[Default Applications]\napplication/x-second=a.desktop;\n")); err != nil {
		t.Fatal(err)
	}
	if app, err := DefaultApp("/tmp/test.custom"); err != nil || app.ID != "a.desktop" {
		t.Fatalf("first DefaultApp = (%+v, %v), want a.desktop", app, err)
	}

	if err := writeFileAtomic(filepath.Join(appDir, "b.desktop"), []byte("[Desktop Entry]\nType=Application\nName=App B\nExec=/bin/true\n")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(cfg, "mimeapps.list"), []byte("[Default Applications]\napplication/x-second=b.desktop;\n")); err != nil {
		t.Fatal(err)
	}
	if app, err := DefaultApp("/tmp/test.custom"); err != nil || app.ID != "b.desktop" {
		t.Fatalf("updated DefaultApp = (%+v, %v), want b.desktop", app, err)
	}
}

func TestAppsCacheInvalidatesOnHomeChangeAndSymlinkRetarget(t *testing.T) {
	tmp := t.TempDir()
	home1 := filepath.Join(tmp, "home1")
	home2 := filepath.Join(tmp, "home2")
	for _, d := range []string{
		filepath.Join(home1, ".local", "share", "applications"),
		filepath.Join(home2, ".local", "share", "applications"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeFileAtomic(filepath.Join(home1, ".local", "share", "applications", "h1.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Home1\nExec=/bin/true\n")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(home2, ".local", "share", "applications", "h2.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Home2\nExec=/bin/true\n")); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_DATA_DIRS", filepath.Join(tmp, "empty-sys"))
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(tmp, "empty-cfg"))
	t.Setenv("XDG_CURRENT_DESKTOP", "niri")

	t.Setenv("HOME", home1)
	apps1, err := Applications()
	if err != nil || len(apps1) != 1 || apps1[0].ID != "h1.desktop" {
		t.Fatalf("home1 Applications = %+v, %v", apps1, err)
	}
	t.Setenv("HOME", home2)
	apps2, err := Applications()
	if err != nil || len(apps2) != 1 || apps2[0].ID != "h2.desktop" {
		t.Fatalf("home2 Applications = %+v, %v", apps2, err)
	}

	// Symlinked applications dir retargeting (NixOS generation swap).
	gen1 := filepath.Join(tmp, "gen1")
	gen2 := filepath.Join(tmp, "gen2")
	symBase := filepath.Join(tmp, "profile")
	for _, d := range []string{gen1, gen2, symBase} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeFileAtomic(filepath.Join(gen1, "g1.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Gen1\nExec=/bin/true\n")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(gen2, "g2.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Gen2\nExec=/bin/true\n")); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(symBase, "applications")
	if err := os.Symlink(gen1, linkPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", symBase)
	appsG1, err := Applications()
	if err != nil || len(appsG1) != 1 || appsG1[0].ID != "g1.desktop" {
		t.Fatalf("gen1 Applications = %+v, %v", appsG1, err)
	}
	tmpLink := filepath.Join(symBase, ".applications.next")
	if err := os.Symlink(gen2, tmpLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpLink, linkPath); err != nil {
		t.Fatal(err)
	}
	appsG2, err := Applications()
	if err != nil || len(appsG2) != 1 || appsG2[0].ID != "g2.desktop" {
		t.Fatalf("gen2 Applications after symlink swap = %+v, %v", appsG2, err)
	}
}
