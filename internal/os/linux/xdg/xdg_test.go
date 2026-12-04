//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/driver"
)

func makeTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestEncodeSNIPixmapARGB32(t *testing.T) {
	raw := makeTestPNG(t, 2, 2, color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 0x80})
	pm, err := encodeSNIPixmap(raw, false, true)
	if err != nil {
		t.Fatalf("encodeSNIPixmap: %v", err)
	}
	if pm.Width != 2 || pm.Height != 2 || len(pm.Pixels) != 16 {
		t.Fatalf("unexpected pixmap shape: %dx%d len=%d", pm.Width, pm.Height, len(pm.Pixels))
	}
	want := []byte{0x80, 0x11, 0x22, 0x33}
	if !bytes.Equal(pm.Pixels[:4], want) {
		t.Fatalf("first pixel = %x, want ARGB %x", pm.Pixels[:4], want)
	}

	tplDark, err := encodeSNIPixmap(raw, true, true)
	if err != nil {
		t.Fatalf("encodeSNIPixmap template dark: %v", err)
	}
	if tplDark.Pixels[0] != 0x80 || tplDark.Pixels[1] != 0xf0 {
		t.Fatalf("template dark pixel = %x, want alpha 0x80 and light RGB 0xf0", tplDark.Pixels[:4])
	}

	tplLight, err := encodeSNIPixmap(raw, true, false)
	if err != nil {
		t.Fatalf("encodeSNIPixmap template light: %v", err)
	}
	if tplLight.Pixels[0] != 0x80 || tplLight.Pixels[1] != 0x1e {
		t.Fatalf("template light pixel = %x, want alpha 0x80 and dark RGB 0x1e", tplLight.Pixels[:4])
	}
}

func TestEncodeNotifyImageScalesLargeImage(t *testing.T) {
	raw := makeTestPNG(t, 512, 256, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	img, ok := encodeNotifyImage(raw)
	if !ok {
		t.Fatal("encodeNotifyImage returned false")
	}
	if img.Width != 256 || img.Height != 128 {
		t.Fatalf("scaled size = %dx%d, want 256x128", img.Width, img.Height)
	}
	if !img.HasAlpha || img.BitsPerSample != 8 || img.Channels != 4 {
		t.Fatalf("unexpected format: alpha=%v bits=%d ch=%d", img.HasAlpha, img.BitsPerSample, img.Channels)
	}
	if len(img.Data) != int(img.Height*img.Rowstride) {
		t.Fatalf("data len = %d, want %d", len(img.Data), img.Height*img.Rowstride)
	}
}

func TestDBusMenuLayoutAndClickDispatch(t *testing.T) {
	var clicked []int
	tr := &Tray{
		onMenuClick: func(id int) { clicked = append(clicked, id) },
		menuRev:     1,
	}
	tr.rebuildMenuLocked(&driver.Menu{
		Items: []*driver.MenuItem{
			{ID: 10, Type: driver.MenuItemNormal, Label: "Open_File", Enabled: true, Visible: true, Accelerator: "CmdOrCtrl+O"},
			{ID: 11, Type: driver.MenuItemSeparator, Enabled: true, Visible: true},
			{
				ID: 12, Type: driver.MenuItemSubmenu, Label: "Mode", Enabled: true, Visible: true,
				Submenu: &driver.Menu{
					Items: []*driver.MenuItem{
						{ID: 13, Type: driver.MenuItemCheckbox, Label: "Dark", Enabled: true, Visible: true, Checked: true},
					},
				},
			},
		},
	})

	rev, layout, derr := tr.menuGetLayout(0, -1, nil)
	if derr != nil {
		t.Fatalf("menuGetLayout error: %v", derr)
	}
	if rev != 1 || layout.ID != 0 || len(layout.Children) != 3 {
		t.Fatalf("unexpected root layout: rev=%d id=%d children=%d", rev, layout.ID, len(layout.Children))
	}

	first := layout.Children[0].Value().(dbusMenuLayout)
	if got := first.Props["label"].Value().(string); got != "Open__File" {
		t.Fatalf("label = %q, want escaped %q", got, "Open__File")
	}
	sub := layout.Children[2].Value().(dbusMenuLayout)
	if len(sub.Children) != 1 {
		t.Fatalf("submenu children = %d, want 1", len(sub.Children))
	}
	chk := sub.Children[0].Value().(dbusMenuLayout)
	if chk.Props["toggle-type"].Value().(string) != "checkmark" || chk.Props["toggle-state"].Value().(int32) != 1 {
		t.Fatalf("unexpected checkbox props: %+v", chk.Props)
	}

	if err := tr.menuEvent(chk.ID, "clicked", dbus.MakeVariant(""), 0); err != nil {
		t.Fatalf("menuEvent error: %v", err)
	}
	if !slices.Equal(clicked, []int{13}) {
		t.Fatalf("clicked = %v, want [13]", clicked)
	}
}

func TestParseFontFamilyAndButtonLayout(t *testing.T) {
	cases := map[string]string{
		"Cantarell 11":            "Cantarell",
		"Noto Sans Regular 10.5":  "Noto Sans",
		"Inter SemiBold 10pt":     "Inter",
		"DejaVu Sans, Sans 12":    "DejaVu Sans",
		"IBM Plex Sans Medium 11": "IBM Plex Sans",
	}
	for in, want := range cases {
		if got := parseFontFamily(in); got != want {
			t.Errorf("parseFontFamily(%q) = %q, want %q", in, got, want)
		}
	}

	s, e := parseButtonLayout("appmenu:minimize,maximize,close")
	if s != "" || e != "minimize,maximize,close" {
		t.Fatalf("parseButtonLayout = (%q, %q)", s, e)
	}
	s, e = parseButtonLayout("close,minimize:menu")
	if s != "close,minimize" || e != "" {
		t.Fatalf("parseButtonLayout = (%q, %q)", s, e)
	}
}

func TestTrashItemResultPureGo(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "xdg-data"))

	src := filepath.Join(tmp, "hello world.txt")
	if err := os.WriteFile(src, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst, err := TrashItemResult(src)
	if err != nil {
		t.Fatalf("TrashItemResult: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("original file still exists: %v", err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "payload" {
		t.Fatalf("trashed file content = %q err=%v", data, err)
	}
	infoPath := filepath.Join(filepath.Dir(filepath.Dir(dst)), "info", filepath.Base(dst)+".trashinfo")
	infoRaw, err := os.ReadFile(infoPath)
	if err != nil {
		t.Fatalf("read .trashinfo: %v", err)
	}
	gotPath, ok := parseTrashInfoPath(infoRaw)
	if !ok || gotPath != src {
		t.Fatalf("parseTrashInfoPath = (%q, %v), want (%q, true)", gotPath, ok, src)
	}

	// Trashing a second file with the same name must produce a unique slot.
	if err := os.WriteFile(src, []byte("payload2"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst2, err := TrashItemResult(src)
	if err != nil {
		t.Fatalf("second TrashItemResult: %v", err)
	}
	if dst2 == dst {
		t.Fatalf("duplicate trash path %q", dst2)
	}
}

func TestDesktopEntryAndExecParsing(t *testing.T) {
	raw := []byte(`[Desktop Entry]
Type=Application
Name=My App
Exec=/usr/bin/my-app --flag "arg with spaces" %U
Icon=my-app
MimeType=text/plain;x-scheme-handler/myapp;
`)
	e := parseDesktopEntry("my-app.desktop", "/usr/share/applications/my-app.desktop", raw)
	if e.Name != "My App" || e.Icon != "my-app" || len(e.MimeTypes) != 2 {
		t.Fatalf("unexpected desktop entry: %+v", e)
	}
	args := parseDesktopExec(e.Exec)
	want := []string{"/usr/bin/my-app", "--flag", "arg with spaces"}
	if !slices.Equal(args, want) {
		t.Fatalf("parseDesktopExec = %q, want %q", args, want)
	}
}

func TestBuildPortalFilters(t *testing.T) {
	filters := buildPortalFilters([]driver.FileFilter{
		{Name: "Images", Extensions: []string{".png", "*"}, MIMETypes: []string{"image/*"}},
	})
	if len(filters) != 1 || filters[0].Name != "Images" {
		t.Fatalf("unexpected filters: %+v", filters)
	}
	if len(filters[0].Rules) != 4 { // *.png, *.PNG, *, image/*
		t.Fatalf("rules = %+v, want 4 rules", filters[0].Rules)
	}
}

func TestATSPIPathsRolesStatesAndDelta(t *testing.T) {
	wid, nid, isRoot, ok := parseATSPIPath(atspiAppRootPath)
	if !ok || !isRoot || wid != 0 || nid != 0 {
		t.Fatalf("parse root = (%d,%d,%v,%v)", wid, nid, isRoot, ok)
	}
	wid, nid, isRoot, ok = parseATSPIPath("/org/a11y/atspi/accessible/etch/w7/n42")
	if !ok || isRoot || wid != 7 || nid != 42 {
		t.Fatalf("parse node = (%d,%d,%v,%v)", wid, nid, isRoot, ok)
	}

	if got := atspiRole(driver.RoleTextField, driver.AccessPassword); got != atspiRolePasswordText {
		t.Fatalf("password role = %d, want %d", got, atspiRolePasswordText)
	}
	if got := atspiRole(driver.RoleButton, 0); got != atspiRolePushButton {
		t.Fatalf("button role = %d, want %d", got, atspiRolePushButton)
	}
	bits := atspiStatesBitset(driver.AccessFocusable|driver.AccessChecked, true, false)
	if len(bits) != 2 || bits[0]&(1<<11) == 0 || bits[0]&(1<<4) == 0 {
		t.Fatalf("unexpected state bitset: %x", bits)
	}

	a := NewATSPI(NewBus(nil), nil, nil)
	a.RegisterWindow(1, "Demo", nil)
	a.UpdateTree(1, "Demo", &driver.AccessTree{
		Focus: 10,
		Nodes: []driver.AccessNode{
			{ID: 10, Parent: -1, Role: driver.RoleButton, Label: "Submit"},
		},
	})
	a.ApplyDelta(1, "Demo", &driver.AccessDelta{
		Upserts: []driver.AccessNode{
			{ID: 20, ParentID: 10, Role: driver.RoleText, Label: "Caption"},
		},
	})
	w := a.windows[1]
	if w == nil || len(w.childrenOf[0]) != 1 || len(w.childrenOf[10]) != 1 || w.childrenOf[10][0] != 20 {
		t.Fatalf("unexpected AT-SPI tree children: %+v", w.childrenOf)
	}
}

func TestURLSchemeRegistrationPureGo(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))

	if err := RegisterURLScheme("etchtest", "dev.etch.test", "Etch Test"); err != nil {
		t.Fatalf("RegisterURLScheme: %v", err)
	}
	if !IsURLSchemeRegistered("etchtest", "dev.etch.test") {
		t.Fatal("IsURLSchemeRegistered = false after register")
	}
	if err := UnregisterURLScheme("etchtest", "dev.etch.test", "Etch Test"); err != nil {
		t.Fatalf("UnregisterURLScheme: %v", err)
	}
	if IsURLSchemeRegistered("etchtest", "dev.etch.test") {
		t.Fatal("IsURLSchemeRegistered = true after unregister")
	}
}

func TestOpenAtLogin(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))

	if OpenAtLogin("dev.etch.autostart") {
		t.Fatal("OpenAtLogin = true before SetOpenAtLogin")
	}
	if err := SetOpenAtLogin(true, "dev.etch.autostart", "Etch Autostart", "--background"); err != nil {
		t.Fatalf("SetOpenAtLogin(true): %v", err)
	}
	if !OpenAtLogin("dev.etch.autostart") {
		t.Fatal("OpenAtLogin = false after SetOpenAtLogin(true)")
	}
	if err := SetOpenAtLogin(false, "dev.etch.autostart", "", ""); err != nil {
		t.Fatalf("SetOpenAtLogin(false): %v", err)
	}
	if OpenAtLogin("dev.etch.autostart") {
		t.Fatal("OpenAtLogin = true after SetOpenAtLogin(false)")
	}
}

func TestAppImageOf(t *testing.T) {
	tmp := t.TempDir()
	img := filepath.Join(tmp, "App.AppImage")
	_ = os.WriteFile(img, []byte("appimage"), 0o755)
	mount := filepath.Join(tmp, ".mount_App")
	_ = os.MkdirAll(filepath.Join(mount, "usr", "bin"), 0o755)
	inside := filepath.Join(mount, "usr", "bin", "app")
	other := filepath.Join(tmp, "elsewhere", "app")
	for _, c := range []struct {
		name          string
		img, dir, exe string
		want          string
	}{
		{"its own", img, mount, inside, img},
		{"inherited from another", img, mount, other, ""},
		{"the mount itself", img, mount, mount, ""},
		{"none", "", "", inside, ""},
		{"relative", "App.AppImage", mount, inside, ""},
		{"not a file", tmp, mount, inside, ""},
		{"a mount that is gone", img, filepath.Join(tmp, "gone"), inside, ""},
	} {
		if got := appImageOf(c.img, c.dir, c.exe); got != c.want {
			t.Errorf("%s: appImageOf(%q, %q, %q) = %q, want %q", c.name, c.img, c.dir, c.exe, got, c.want)
		}
	}
}
