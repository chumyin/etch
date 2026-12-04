//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/driver"
)

// TestLiveTrayDBusWireRoundtrip creates a real Tray on the live session D-Bus
// and queries every exported SNI & DBusMenu method/property from a second
// independent D-Bus connection to verify exact wire signatures and callbacks.
func TestLiveTrayDBusWireRoundtrip(t *testing.T) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("DBUS_SESSION_BUS_ADDRESS not set")
	}

	bus := NewBus(nil)
	defer bus.Close()
	bus.SetAppName("EtchTrayWireTest")
	portal := NewPortal(bus)

	var (
		clicked      atomic.Int32
		rightClicked atomic.Int32
		menuClicked  atomic.Int32
	)
	th := testTrayHandler{
		onClick:      func() { clicked.Add(1) },
		onRightClick: func() { rightClicked.Add(1) },
	}
	tr, err := NewTray(bus, portal, th, func(id int) { menuClicked.Store(int32(id)) }, nil)
	if err != nil {
		t.Fatalf("NewTray: %v", err)
	}
	defer tr.Destroy()

	tr.SetID("etch-wire-test")
	tr.SetTitle("Wire Title")
	tr.SetToolTip("Wire Tooltip")
	tr.SetActivatable(true)
	if err := tr.SetImage(makeTestPNG(t, 16, 16, color.NRGBA{R: 10, G: 200, B: 100, A: 255}), false); err != nil {
		t.Fatalf("SetImage: %v", err)
	}
	tr.SetMenu(&driver.Menu{
		Items: []*driver.MenuItem{
			{ID: 101, Type: driver.MenuItemNormal, Label: "Say_Hi", Enabled: true, Visible: true, Accelerator: "Ctrl+H"},
			{ID: 102, Type: driver.MenuItemSeparator, Enabled: true, Visible: true},
			{
				ID: 103, Type: driver.MenuItemSubmenu, Label: "More", Enabled: true, Visible: true,
				Submenu: &driver.Menu{
					Items: []*driver.MenuItem{
						{ID: 104, Type: driver.MenuItemRadio, Label: "Opt A", Enabled: true, Visible: true, Checked: true},
					},
				},
			},
		},
	})

	// Second independent D-Bus client simulating KDE/Waybar/GNOME AppIndicator host.
	client, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatalf("ConnectSessionBus client: %v", err)
	}
	defer client.Close()

	sniObj := client.Object(tr.serviceName, sniObjectPath)

	// 1. Introspectable
	var xmlStr string
	if err := sniObj.Call("org.freedesktop.DBus.Introspectable.Introspect", 0).Store(&xmlStr); err != nil {
		t.Fatalf("SNI Introspect: %v", err)
	}
	if !bytes.Contains([]byte(xmlStr), []byte("org.kde.StatusNotifierItem")) {
		t.Fatalf("SNI introspect XML missing interface")
	}

	// 2. Properties.GetAll
	var allProps map[string]dbus.Variant
	if err := sniObj.Call("org.freedesktop.DBus.Properties.GetAll", 0, sniIface).Store(&allProps); err != nil {
		t.Fatalf("SNI Properties.GetAll: %v", err)
	}
	if got, _ := ToString(allProps["Id"]); got != "etch-wire-test" {
		t.Fatalf("SNI Id = %q, want etch-wire-test", got)
	}
	if got, _ := ToString(allProps["Title"]); got != "Wire Title" {
		t.Fatalf("SNI Title = %q, want Wire Title", got)
	}
	if isMenu, ok := ToBool(allProps["ItemIsMenu"]); !ok || isMenu {
		t.Fatalf("SNI ItemIsMenu = %v (%v), want false when SetActivatable(true)", isMenu, ok)
	}
	if menuPath, _ := ToString(allProps["Menu"]); menuPath != string(dbusMenuObjectPath) {
		t.Fatalf("SNI Menu = %q, want %q", menuPath, dbusMenuObjectPath)
	}

	// 3. Methods Activate / SecondaryActivate / ContextMenu
	if err := sniObj.Call(sniIface+".Activate", 0, int32(10), int32(20)).Err; err != nil {
		t.Fatalf("SNI Activate: %v", err)
	}
	if err := sniObj.Call(sniIface+".SecondaryActivate", 0, int32(10), int32(20)).Err; err != nil {
		t.Fatalf("SNI SecondaryActivate: %v", err)
	}
	if err := sniObj.Call(sniIface+".ContextMenu", 0, int32(10), int32(20)).Err; err != nil {
		t.Fatalf("SNI ContextMenu: %v", err)
	}
	if clicked.Load() != 1 || rightClicked.Load() != 2 {
		t.Fatalf("click counts = (%d, %d), want (1, 2)", clicked.Load(), rightClicked.Load())
	}

	// 4. com.canonical.dbusmenu GetLayout + GetGroupProperties + GetProperty + Event
	menuObj := client.Object(tr.serviceName, dbusMenuObjectPath)
	var rev uint32
	var layout DBusMenuLayout
	if err := menuObj.Call(dbusMenuIface+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&rev, &layout); err != nil {
		t.Fatalf("DBusMenu GetLayout: %v", err)
	}
	if rev < 2 || len(layout.Children) != 3 {
		t.Fatalf("DBusMenu GetLayout rev=%d children=%d", rev, len(layout.Children))
	}

	var groupProps []DBusMenuGroupProp
	if err := menuObj.Call(dbusMenuIface+".GetGroupProperties", 0, []int32{1, 3}, []string{"label", "enabled"}).Store(&groupProps); err != nil {
		t.Fatalf("DBusMenu GetGroupProperties: %v", err)
	}
	if len(groupProps) != 2 {
		t.Fatalf("GetGroupProperties len = %d, want 2", len(groupProps))
	}

	var lblVar dbus.Variant
	if err := menuObj.Call(dbusMenuIface+".GetProperty", 0, int32(1), "label").Store(&lblVar); err != nil {
		t.Fatalf("DBusMenu GetProperty: %v", err)
	}
	if got, _ := ToString(lblVar); got != "Say__Hi" {
		t.Fatalf("GetProperty(1, label) = %q, want Say__Hi", got)
	}

	// Click item 4 (Opt A, itemID=104) via DBusMenu Event.
	if err := menuObj.Call(dbusMenuIface+".Event", 0, int32(4), "clicked", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
		t.Fatalf("DBusMenu Event: %v", err)
	}
	if got := menuClicked.Load(); got != 104 {
		t.Fatalf("menuClicked = %d, want 104", got)
	}

	// Dynamic in-place item update via UpdateItem -> ItemsPropertiesUpdated.
	tr.UpdateItem(&driver.MenuItem{ID: 101, Type: driver.MenuItemNormal, Label: "Updated", Enabled: false, Visible: true})
	if err := menuObj.Call(dbusMenuIface+".GetProperty", 0, int32(1), "label").Store(&lblVar); err != nil {
		t.Fatalf("DBusMenu GetProperty after UpdateItem: %v", err)
	}
	if got, _ := ToString(lblVar); got != "Updated" {
		t.Fatalf("updated label = %q, want Updated", got)
	}
	var enVar dbus.Variant
	if err := menuObj.Call(dbusMenuIface+".GetProperty", 0, int32(1), "enabled").Store(&enVar); err != nil {
		t.Fatalf("DBusMenu GetProperty enabled: %v", err)
	}
	if en, ok := ToBool(enVar); !ok || en {
		t.Fatalf("updated enabled = %v (%v), want false", en, ok)
	}

	// AboutToShow & Properties.Get
	var needUpdate bool
	if err := menuObj.Call(dbusMenuIface+".AboutToShow", 0, int32(0)).Store(&needUpdate); err != nil {
		t.Fatalf("DBusMenu AboutToShow: %v", err)
	}
	var verVar dbus.Variant
	if err := menuObj.Call("org.freedesktop.DBus.Properties.Get", 0, dbusMenuIface, "Version").Store(&verVar); err != nil {
		t.Fatalf("DBusMenu Properties.Get Version: %v", err)
	}
	if v, ok := ToUint32(verVar); !ok || v != 3 {
		t.Fatalf("DBusMenu Version = %v (%v), want 3", v, ok)
	}
}

type testTrayHandler struct {
	onClick      func()
	onRightClick func()
	onAppear     func()
}

func (h testTrayHandler) Clicked() {
	if h.onClick != nil {
		h.onClick()
	}
}
func (h testTrayHandler) RightClicked() {
	if h.onRightClick != nil {
		h.onRightClick()
	}
}
func (h testTrayHandler) AppearanceChanged() {
	if h.onAppear != nil {
		h.onAppear()
	}
}

// TestLiveATSPIDBusWireRoundtrip exports an AT-SPI2 subtree onto the session
// bus (or a11y bus if reachable) and calls Accessible/Component/Action/Text
// methods from a second D-Bus client to verify every wire signature and action
// dispatch path.
func TestLiveATSPIDBusWireRoundtrip(t *testing.T) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("DBUS_SESSION_BUS_ADDRESS not set")
	}

	// Use a dedicated session bus connection as test bus so the test works
	// reliably even if org.a11y.Bus is inactive on the host.
	srvConn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatalf("ConnectSessionBus srv: %v", err)
	}
	defer srvConn.Close()

	bus := NewBus(nil)
	defer bus.Close()
	bus.SetAppName("EtchATSPITest")

	a := NewATSPI(bus, nil, nil)
	a.conn = srvConn
	a.busName = srvConn.Names()[0]
	if err := a.exportRoot(srvConn); err != nil {
		t.Fatalf("exportRoot: %v", err)
	}

	var gotAction atomic.Int64
	a.RegisterWindow(1, "Main Window", func(ev driver.SurfaceEvent) {
		if ev.Kind == driver.AccessAction {
			gotAction.Store(int64(ev.ID)*100 + int64(ev.Action))
		}
	})
	a.UpdateTree(1, "Main Window", &driver.AccessTree{
		Focus: 10,
		Nodes: []driver.AccessNode{
			{ID: 10, Parent: -1, Role: driver.RoleButton, Label: "Click Me", Description: "Runs action", TestID: "btn-main", KeyShortcuts: "Ctrl+Enter", Bounds: driver.RectF{X: 12, Y: 24, W: 100, H: 36}, States: driver.AccessFocusable},
			{ID: 20, Parent: -1, Role: driver.RoleTextField, Label: "Search", Value: "你好Etch", Bounds: driver.RectF{X: 12, Y: 70, W: 200, H: 32}, States: driver.AccessFocusable},
		},
	})

	cliConn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatalf("ConnectSessionBus cli: %v", err)
	}
	defer cliConn.Close()

	// 1. Root application children
	rootObj := cliConn.Object(a.busName, atspiAppRootPath)
	var rootChildren []atspiRef
	if err := rootObj.Call(atspiAccessIface+".GetChildren", 0).Store(&rootChildren); err != nil {
		t.Fatalf("root GetChildren: %v", err)
	}
	if len(rootChildren) != 1 || rootChildren[0].Path != a.windowPath(1) {
		t.Fatalf("rootChildren = %+v", rootChildren)
	}

	// 2. Window children
	winObj := cliConn.Object(a.busName, a.windowPath(1))
	var winChildren []atspiRef
	if err := winObj.Call(atspiAccessIface+".GetChildren", 0).Store(&winChildren); err != nil {
		t.Fatalf("win GetChildren: %v", err)
	}
	if len(winChildren) != 2 {
		t.Fatalf("winChildren = %+v, want 2", winChildren)
	}

	// 3. Button node Accessible + Component + Action
	btnObj := cliConn.Object(a.busName, a.nodePath(1, 10))
	var role uint32
	if err := btnObj.Call(atspiAccessIface+".GetRole", 0).Store(&role); err != nil {
		t.Fatalf("btn GetRole: %v", err)
	}
	if role != atspiRolePushButton {
		t.Fatalf("btn role = %d, want %d", role, atspiRolePushButton)
	}
	var extents atspiRect
	if err := btnObj.Call(atspiCompIface+".GetExtents", 0, uint32(0)).Store(&extents); err != nil {
		t.Fatalf("btn GetExtents: %v", err)
	}
	if extents != (atspiRect{X: 12, Y: 24, W: 100, H: 36}) {
		t.Fatalf("btn extents = %+v", extents)
	}
	var did bool
	if err := btnObj.Call(atspiActionIface+".DoAction", 0, int32(0)).Store(&did); err != nil {
		t.Fatalf("btn DoAction: %v", err)
	}
	if !did || gotAction.Load() != 10*100+int64(driver.AccessPress) {
		t.Fatalf("DoAction did=%v gotAction=%d", did, gotAction.Load())
	}

	// 4. Text node UTF-8 rune slicing
	txtObj := cliConn.Object(a.busName, a.nodePath(1, 20))
	var chCount int32
	if err := txtObj.Call(atspiTextIface+".GetCharacterCount", 0).Store(&chCount); err != nil {
		t.Fatalf("txt GetCharacterCount: %v", err)
	}
	if chCount != 6 {
		t.Fatalf("chCount = %d, want 6 for 你好Etch", chCount)
	}
	var sub string
	if err := txtObj.Call(atspiTextIface+".GetText", 0, int32(0), int32(2)).Store(&sub); err != nil {
		t.Fatalf("txt GetText: %v", err)
	}
	if sub != "你好" {
		t.Fatalf("GetText(0,2) = %q, want 你好", sub)
	}

	// 5. Delta update adds child under button and removes text node
	a.ApplyDelta(1, "Main Window", &driver.AccessDelta{
		Upserts: []driver.AccessNode{{ID: 30, ParentID: 10, Role: driver.RoleText, Label: "Sub"}},
		Removes: []uint64{20},
	})
	var btnKids []atspiRef
	if err := btnObj.Call(atspiAccessIface+".GetChildren", 0).Store(&btnKids); err != nil {
		t.Fatalf("btn GetChildren after delta: %v", err)
	}
	if len(btnKids) != 1 || btnKids[0].Path != a.nodePath(1, 30) {
		t.Fatalf("btnKids = %+v", btnKids)
	}
}

// TestLivePortalPowerNetworkAppsSecrets exercises live host D-Bus services
// cleanly without opening visible popups on the user's screen.
func TestLivePortalPowerNetworkAppsSecrets(t *testing.T) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("DBUS_SESSION_BUS_ADDRESS not set")
	}
	bus := NewBus(nil)
	defer bus.Close()
	bus.SetAppName("EtchLiveProbe")
	portal := NewPortal(bus)

	// Portal versions & settings
	settingsVer := portal.Version(SettingsPortalIface)
	fcVer := portal.Version(FileChooserPortalIface)
	t.Logf("Portals: Settings=v%d FileChooser=v%d Inhibit=v%d OpenURI=v%d GlobalShortcuts=v%d",
		settingsVer, fcVer, portal.Version(InhibitPortalIface), portal.Version(OpenURIPortalIface), portal.Version(GlobalShortcutsPortalIface))
	if settingsVer == 0 {
		t.Log("xdg-desktop-portal Settings unavailable on host")
	} else {
		scheme, _ := portal.ColorScheme()
		t.Logf("ColorScheme=%d UIFont=%q FontRendering=%+v DoubleClick=%+v",
			scheme, portal.UIFont(), portal.FontRendering(), portal.DoubleClick())
	}

	// Power
	pwr := NewPower(bus, portal, nil)
	pwr.Watch()
	_ = pwr.OnBattery()
	_ = pwr.IdleTime()
	if rel := pwr.KeepAwake(false, "etch unit test"); rel != nil {
		rel()
	}
	pwr.KeepRunning("test")()

	// Network
	netMon := NewNetwork(bus, nil)
	netMon.Watch()
	st := netMon.Status()
	t.Logf("Network status: %+v (hasDefaultRoute=%v)", st, hasDefaultRoute())

	// Notifications support check + JPEG image encoding
	notif := NewNotifications(bus, nil)
	if !notif.Supported() {
		t.Fatal("Notifications.Supported() = false with active session bus")
	}
	var jpgBuf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	for y := range 300 {
		for x := range 400 {
			img.SetNRGBA(x, y, color.NRGBA{R: 120, G: 80, B: 200, A: 255})
		}
	}
	if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	if enc, ok := EncodeNotifyImage(jpgBuf.Bytes()); !ok || enc.Width != 256 || enc.Height != 192 {
		t.Fatalf("EncodeNotifyImage(JPEG) = (%dx%d, %v), want (256x192, true)", enc.Width, enc.Height, ok)
	}

	// Applications & MIME & Icons
	apps, err := Applications()
	if err != nil {
		t.Fatalf("Applications: %v", err)
	}
	t.Logf("Discovered %d installed desktop applications", len(apps))
	if mt := GuessMIMEType(t.TempDir()); mt != "inode/directory" {
		t.Fatalf("GuessMIMEType(dir) = %q, want inode/directory", mt)
	}
	if mt := GuessMIMEType("/tmp/demo.png"); mt != "image/png" {
		t.Fatalf("GuessMIMEType(.png) = %q, want image/png", mt)
	}

	// Secrets: check missing secret or ErrUnsupported cleanly (don't trigger interactive unlock prompts).
	sec := NewSecrets()
	_, secErr := sec.Secret("dev.etch.nonexistent.service.test", "missing-account")
	if secErr != nil && !errors.Is(secErr, driver.ErrSecretNotFound) && !errors.Is(secErr, driver.ErrUnsupported) {
		t.Logf("Secrets.Secret returned non-fatal host error (e.g. locked keyring): %v", secErr)
	}
}

func TestDesktopEntryFiltersAndIconLookup(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "niri")
	shown := ParseDesktopEntry("a.desktop", "/a.desktop", []byte("[Desktop Entry]\nType=Application\nName=A\nExec=/bin/true\nOnlyShowIn=niri;sway;\n"))
	if !shown.ShouldShow() {
		t.Fatal("expected OnlyShowIn=niri to be shown")
	}
	hidden := ParseDesktopEntry("b.desktop", "/b.desktop", []byte("[Desktop Entry]\nType=Application\nName=B\nExec=/bin/true\nNotShowIn=niri;\n"))
	if hidden.ShouldShow() {
		t.Fatal("expected NotShowIn=niri to be hidden")
	}
	noDisp := ParseDesktopEntry("c.desktop", "/c.desktop", []byte("[Desktop Entry]\nType=Application\nName=C\nExec=/bin/true\nNoDisplay=true\n"))
	if noDisp.ShouldShow() {
		t.Fatal("expected NoDisplay=true to be hidden")
	}

	// Custom icon theme in temp XDG_DATA_HOME.
	tmp := t.TempDir()
	t.Setenv("XDG_DATA_HOME", tmp)
	iconPath := filepath.Join(tmp, "icons", "hicolor", "48x48", "apps", "etch-custom-icon.png")
	if err := os.MkdirAll(filepath.Dir(iconPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(iconPath, makeTestPNG(t, 48, 48, color.NRGBA{R: 1, G: 2, B: 3, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	gotPNG, ok := LookupIconPNG([]string{"etch-custom-icon"}, 32)
	if !ok {
		t.Fatal("LookupIconPNG failed to find custom icon")
	}
	dec, err := png.Decode(bytes.NewReader(gotPNG))
	if err != nil || dec.Bounds().Dx() != 32 || dec.Bounds().Dy() != 32 {
		t.Fatalf("scaled icon = %v err=%v, want 32x32", dec.Bounds(), err)
	}

	// Trash with CJK filename.
	cjkFile := filepath.Join(tmp, "测试 文件.txt")
	if err := os.WriteFile(cjkFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	trashed, err := TrashItemResult(cjkFile)
	if err != nil {
		t.Fatalf("TrashItemResult CJK: %v", err)
	}
	if _, err := os.Stat(trashed); err != nil {
		t.Fatalf("trashed CJK file missing: %v", err)
	}
	_ = slices.Contains([]string{}, "")
	_ = time.Second
}
