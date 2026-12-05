//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/accel"
	"github.com/ekesti/etch/internal/os/driver"
)

const (
	PortalDest = "org.freedesktop.portal.Desktop"
	PortalPath = dbus.ObjectPath("/org/freedesktop/portal/desktop")

	AppearanceSettingsNS     = "org.freedesktop.appearance"
	GnomeInterfaceSettingsNS = "org.gnome.desktop.interface"
	GnomeWMSettingsNS        = "org.gnome.desktop.wm.preferences"
	GnomePeripheralsMouseNS  = "org.gnome.desktop.peripherals.mouse"

	FileChooserPortalIface     = "org.freedesktop.portal.FileChooser"
	SettingsPortalIface        = "org.freedesktop.portal.Settings"
	GlobalShortcutsPortalIface = "org.freedesktop.portal.GlobalShortcuts"
	InhibitPortalIface         = "org.freedesktop.portal.Inhibit"
	OpenURIPortalIface         = "org.freedesktop.portal.OpenURI"
	PortalRequestIface         = "org.freedesktop.portal.Request"
	PortalSessionIface         = "org.freedesktop.portal.Session"
)

// Portal wraps XDG Desktop Portal calls, request/response correlation,
// settings monitoring, file choosers, and global shortcuts over godbus.
type Portal struct {
	bus *Bus

	mu                sync.Mutex
	closed            bool
	registered        bool
	requestListening  bool
	settingsListening bool
	unsubResp         func()
	unsubOwner        func()
	nextToken         int
	requests          map[dbus.ObjectPath]func(code uint32, results map[string]dbus.Variant)
	settingsListeners []func(ns, key string, val dbus.Variant)

	shortcuts portalShortcuts
}

// NewPortal creates a Portal helper backed by bus.
func NewPortal(bus *Bus) *Portal {
	return &Portal{
		bus:      bus,
		requests: map[dbus.ObjectPath]func(uint32, map[string]dbus.Variant){},
	}
}

func (p *Portal) registerOnce(conn *dbus.Conn) {
	p.mu.Lock()
	if p.registered {
		p.mu.Unlock()
		return
	}
	p.registered = true
	p.mu.Unlock()

	id := strings.TrimSuffix(DesktopEntryID(), ".desktop")
	_ = conn.Object(PortalDest, PortalPath).Call(
		"org.freedesktop.host.portal.Registry.Register", 0,
		id, map[string]dbus.Variant{},
	).Err
}

// Version returns the version property of a portal interface, or 0 if unavailable.
func (p *Portal) Version(iface string) uint32 {
	conn, err := p.bus.Session()
	if err != nil {
		return 0
	}
	p.registerOnce(conn)
	var v dbus.Variant
	err = conn.Object(PortalDest, PortalPath).Call(
		"org.freedesktop.DBus.Properties.Get", 0, iface, "version",
	).Store(&v)
	if err != nil {
		return 0
	}
	ver, _ := toUint32(v)
	return ver
}

// ReadAllSettings reads all settings for the given namespaces from
// org.freedesktop.portal.Settings.
func (p *Portal) ReadAllSettings(namespaces ...string) (map[string]map[string]dbus.Variant, bool) {
	conn, err := p.bus.Session()
	if err != nil {
		return nil, false
	}
	p.registerOnce(conn)
	var all map[string]map[string]dbus.Variant
	err = conn.Object(PortalDest, PortalPath).Call(
		SettingsPortalIface+".ReadAll", 0, namespaces,
	).Store(&all)
	if err != nil {
		return nil, false
	}
	return all, true
}

// ReadSetting reads a single setting from org.freedesktop.portal.Settings.
func (p *Portal) ReadSetting(namespace, key string) (any, bool) {
	conn, err := p.bus.Session()
	if err != nil {
		return nil, false
	}
	p.registerOnce(conn)
	var v dbus.Variant
	err = conn.Object(PortalDest, PortalPath).Call(
		SettingsPortalIface+".Read", 0, namespace, key,
	).Store(&v)
	if err != nil {
		return nil, false
	}
	return unwrapVariant(v), true
}

// WatchSettings subscribes to SettingChanged signals from the Settings portal.
func (p *Portal) WatchSettings(fn func(ns, key string, val dbus.Variant)) {
	p.mu.Lock()
	p.settingsListeners = append(p.settingsListeners, fn)
	if p.settingsListening {
		p.mu.Unlock()
		return
	}
	p.settingsListening = true
	p.mu.Unlock()

	_, _ = p.bus.subscribeSession(signalFilter{
		Path:   PortalPath,
		Iface:  SettingsPortalIface,
		Member: "SettingChanged",
	}, func(sig *dbus.Signal) {
		if len(sig.Body) < 3 {
			return
		}
		ns, ok1 := sig.Body[0].(string)
		key, ok2 := sig.Body[1].(string)
		if !ok1 || !ok2 {
			return
		}
		val, _ := sig.Body[2].(dbus.Variant)
		p.mu.Lock()
		listeners := append([]func(string, string, dbus.Variant){}, p.settingsListeners...)
		p.mu.Unlock()
		for _, l := range listeners {
			l(ns, key, val)
		}
	})
}

// ColorScheme reads org.freedesktop.appearance color-scheme (falling back to
// org.gnome.desktop.interface color-scheme): 1 = dark, 2 = light, 0 = no preference.
func (p *Portal) ColorScheme() (uint32, bool) {
	if v, ok := p.ReadSetting(AppearanceSettingsNS, "color-scheme"); ok {
		if n, ok := toUint32(v); ok && n != 0 {
			return n, true
		}
	}
	if v, ok := p.ReadSetting(GnomeInterfaceSettingsNS, "color-scheme"); ok {
		if s, ok := toString(v); ok {
			switch s {
			case "prefer-dark":
				return 1, true
			case "prefer-light":
				return 2, true
			}
		}
	}
	return 0, false
}

// ButtonLayout reads window decoration button layout (e.g. "appmenu:minimize,maximize,close")
// from the settings portal, returning ("", "") if unset.
func (p *Portal) ButtonLayout() (start, end string) {
	v, ok := p.ReadSetting(GnomeWMSettingsNS, "button-layout")
	if !ok {
		return "", ""
	}
	raw, ok := toString(v)
	if !ok || raw == "" {
		return "", ""
	}
	return parseButtonLayout(raw)
}

func parseButtonLayout(raw string) (start, end string) {
	filter := func(side string) string {
		var kept []string
		for _, part := range strings.Split(side, ",") {
			switch strings.TrimSpace(part) {
			case "minimize", "maximize", "close":
				kept = append(kept, strings.TrimSpace(part))
			}
		}
		return strings.Join(kept, ",")
	}
	if left, right, ok := strings.Cut(raw, ":"); ok {
		return filter(left), filter(right)
	}
	return filter(raw), ""
}

// UIFont reads the desktop interface font family from the settings portal
// (stripping style/size suffix such as "Cantarell 11" -> "Cantarell").
func (p *Portal) UIFont() string {
	v, ok := p.ReadSetting(GnomeInterfaceSettingsNS, "font-name")
	if !ok {
		return ""
	}
	spec, ok := toString(v)
	if !ok {
		return ""
	}
	return parseFontFamily(spec)
}

func parseFontFamily(spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	if comma := strings.IndexByte(spec, ','); comma >= 0 {
		spec = strings.TrimSpace(spec[:comma])
	}
	fields := strings.Fields(spec)
	// Strip trailing font size if numeric.
	for len(fields) > 0 {
		last := strings.TrimSuffix(strings.TrimSuffix(fields[len(fields)-1], "px"), "pt")
		if _, err := strconv.ParseFloat(last, 64); err == nil {
			fields = fields[:len(fields)-1]
			continue
		}
		break
	}
	// Strip trailing style/weight keywords commonly appended in Pango specs.
	for len(fields) > 1 {
		switch strings.ToLower(fields[len(fields)-1]) {
		case "regular", "normal", "bold", "italic", "oblique", "medium", "light",
			"thin", "semibold", "semi-bold", "demibold", "extrabold", "ultrabold",
			"black", "heavy", "condensed", "expanded", "book":
			fields = fields[:len(fields)-1]
		default:
			return strings.Join(fields, " ")
		}
	}
	return strings.Join(fields, " ")
}

// FontRendering reads font antialiasing/hinting/subpixel preferences from the
// settings portal.
func (p *Portal) FontRendering() driver.FontRendering {
	all, ok := p.ReadAllSettings(GnomeInterfaceSettingsNS)
	if !ok {
		return driver.FontRendering{}
	}
	ns := all[GnomeInterfaceSettingsNS]
	if ns == nil {
		return driver.FontRendering{}
	}
	var r driver.FontRendering
	if s, ok := toString(ns["font-hinting"]); ok {
		switch s {
		case "none", "slight", "medium", "full":
			r.Hinting = s
		}
	}
	if s, ok := toString(ns["font-rgba-order"]); ok {
		switch s {
		case "rgb", "bgr", "vrgb", "vbgr":
			r.Subpixels = s
		}
	}
	if s, ok := toString(ns["font-antialiasing"]); ok {
		switch s {
		case "none":
			r.Antialias = "none"
		case "grayscale":
			r.Antialias = "gray"
		case "rgba":
			r.Antialias = "subpixel"
		}
	}
	return r
}

// DoubleClick reads the double-click time threshold from the settings portal,
// defaulting to 400ms / 5px.
func (p *Portal) DoubleClick() driver.DoubleClick {
	ms := 400
	if v, ok := p.ReadSetting(GnomePeripheralsMouseNS, "double-click"); ok {
		if n, ok := toUint32(v); ok && n > 0 {
			ms = int(n)
		}
	}
	return driver.DoubleClick{
		Time: time.Duration(ms) * time.Millisecond,
		DX:   5,
		DY:   5,
	}
}

// Preferences reads desktop accessibility/appearance preferences from the
// Settings portal (reduced motion, accent color, high contrast, text scale).
func (p *Portal) Preferences() driver.Preferences {
	all, ok := p.ReadAllSettings(AppearanceSettingsNS, GnomeInterfaceSettingsNS)
	if !ok {
		return driver.Preferences{}
	}
	return portalPreferences(all)
}

func portalPreferences(all map[string]map[string]dbus.Variant) driver.Preferences {
	var prefs driver.Preferences
	app := all[AppearanceSettingsNS]
	gnome := all[GnomeInterfaceSettingsNS]

	prefs.ReduceMotion = portalReducesMotion(all)
	if v, ok := app["accent-color"]; ok {
		if rgb, ok := toRGBFloat64(v); ok {
			if rgb[0] >= 0 && rgb[0] <= 1 && rgb[1] >= 0 && rgb[1] <= 1 && rgb[2] >= 0 && rgb[2] <= 1 {
				clamp := func(f float64) uint8 { return uint8(f*255 + 0.5) }
				prefs.Accent = driver.Color{R: clamp(rgb[0]), G: clamp(rgb[1]), B: clamp(rgb[2]), A: 255}
			}
		}
	}
	if v, ok := app["contrast"]; ok {
		if n, ok := toUint32(v); ok && n == 1 {
			prefs.HighContrast = true
		}
	}
	if !prefs.HighContrast {
		if v, ok := gnome["gtk-theme"]; ok {
			if s, ok := toString(v); ok && strings.Contains(strings.ToLower(s), "highcontrast") {
				prefs.HighContrast = true
			}
		}
	}
	if v, ok := gnome["text-scaling-factor"]; ok {
		if f, ok := toFloat64(v); ok && f >= 0.5 && f <= 5 {
			prefs.TextScale = f
		}
	}
	return prefs
}

func portalReducesMotion(all map[string]map[string]dbus.Variant) bool {
	if app := all[AppearanceSettingsNS]; app != nil {
		if v, ok := app["reduced-motion"]; ok {
			if n, ok := toUint32(v); ok {
				return n == 1
			}
		}
	}
	if gnome := all[GnomeInterfaceSettingsNS]; gnome != nil {
		if v, ok := gnome["enable-animations"]; ok {
			if b, ok := toBool(v); ok {
				return !b
			}
		}
	}
	return false
}

func (p *Portal) ensureRequestListener() error {
	p.mu.Lock()
	if p.requestListening {
		p.mu.Unlock()
		return nil
	}
	p.requestListening = true
	p.mu.Unlock()

	unsubResp, err := p.bus.subscribeSession(signalFilter{
		Iface:  PortalRequestIface,
		Member: "Response",
	}, func(sig *dbus.Signal) {
		p.mu.Lock()
		done := p.requests[sig.Path]
		if done != nil {
			delete(p.requests, sig.Path)
		}
		p.mu.Unlock()
		if done == nil || len(sig.Body) < 2 {
			return
		}
		code, _ := toUint32(sig.Body[0])
		results, _ := sig.Body[1].(map[string]dbus.Variant)
		done(code, results)
	})
	if err != nil {
		p.mu.Lock()
		p.requestListening = false
		p.mu.Unlock()
		return err
	}
	unsubOwner, _ := p.bus.subscribeSession(signalFilter{
		Path:   "/org/freedesktop/DBus",
		Iface:  "org.freedesktop.DBus",
		Member: "NameOwnerChanged",
		Arg0:   PortalDest,
	}, p.handlePortalOwnerChanged)

	p.mu.Lock()
	p.unsubResp = unsubResp
	p.unsubOwner = unsubOwner
	p.mu.Unlock()
	return nil
}

func (p *Portal) handlePortalOwnerChanged(sig *dbus.Signal) {
	if len(sig.Body) < 3 {
		return
	}
	oldOwner, _ := sig.Body[1].(string)
	newOwner, _ := sig.Body[2].(string)
	if oldOwner == newOwner {
		return
	}
	p.mu.Lock()
	closed := p.closed
	p.registered = false
	pending := p.requests
	p.requests = map[dbus.ObjectPath]func(uint32, map[string]dbus.Variant){}
	p.shortcuts.session = ""
	p.shortcuts.busy = false
	hasShortcuts := len(p.shortcuts.shortcuts) > 0
	p.mu.Unlock()

	for _, done := range pending {
		if done != nil {
			done(2 /* portal restarted/error */, nil)
		}
	}
	if !closed && newOwner != "" && hasShortcuts {
		if err := p.syncShortcuts(); err != nil {
			log.Printf("etch: global shortcuts resync after portal restart: %v", err)
		}
	}
}

// CallRequest invokes a portal method whose final argument is an options
// a{sv} dict containing handle_token, invoking done when the Response signal
// arrives. It returns the request object path for cancellation.
func (p *Portal) CallRequest(
	iface, method string,
	args []any,
	options map[string]dbus.Variant,
	done func(code uint32, results map[string]dbus.Variant),
) (dbus.ObjectPath, error) {
	conn, err := p.bus.Session()
	if err != nil {
		return "", err
	}
	p.registerOnce(conn)
	if err := p.ensureRequestListener(); err != nil {
		return "", err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return "", fmt.Errorf("xdg: portal closed")
	}
	p.nextToken++
	token := "etch" + strconv.Itoa(p.nextToken)
	sender := ""
	for _, n := range conn.Names() {
		if strings.HasPrefix(n, ":") {
			sender = strings.ReplaceAll(strings.TrimPrefix(n, ":"), ".", "_")
			break
		}
	}
	expectedPath := dbus.ObjectPath(string(PortalPath) + "/request/" + sender + "/" + token)
	p.requests[expectedPath] = done
	p.mu.Unlock()

	opts := make(map[string]dbus.Variant, len(options)+1)
	for k, v := range options {
		opts[k] = v
	}
	opts["handle_token"] = dbus.MakeVariant(token)

	callArgs := make([]any, 0, len(args)+1)
	callArgs = append(callArgs, args...)
	callArgs = append(callArgs, opts)

	var handle dbus.ObjectPath
	err = conn.Object(PortalDest, PortalPath).Call(iface+"."+method, 0, callArgs...).Store(&handle)
	if err != nil {
		p.mu.Lock()
		delete(p.requests, expectedPath)
		p.mu.Unlock()
		return "", err
	}
	if handle != "" && handle != expectedPath {
		p.mu.Lock()
		if fn := p.requests[expectedPath]; fn != nil {
			delete(p.requests, expectedPath)
			p.requests[handle] = fn
		}
		p.mu.Unlock()
	}
	if handle == "" {
		handle = expectedPath
	}
	return handle, nil
}

// CloseRequest cancels an open portal request and drops its response handler.
func (p *Portal) CloseRequest(handle dbus.ObjectPath) {
	if handle == "" {
		return
	}
	p.mu.Lock()
	delete(p.requests, handle)
	p.mu.Unlock()
	if conn, err := p.bus.Session(); err == nil {
		_ = conn.Object(PortalDest, handle).Call(PortalRequestIface+".Close", 0).Err
	}
}

func (p *Portal) closeSession(sess dbus.ObjectPath) {
	if sess == "" {
		return
	}
	if conn, err := p.bus.Session(); err == nil {
		_ = conn.Object(PortalDest, sess).Call(PortalSessionIface+".Close", 0).Err
	}
}

// Close cancels any open portal requests (invoking their response handlers as
// canceled so awaiting callers unblock) and closes any active GlobalShortcuts
// session.
func (p *Portal) Close() {
	p.mu.Lock()
	p.closed = true
	pending := p.requests
	p.requests = map[dbus.ObjectPath]func(uint32, map[string]dbus.Variant){}
	sess := p.shortcuts.session
	p.shortcuts.session = ""
	unsubAct := p.shortcuts.unsubAct
	unsubChange := p.shortcuts.unsubChange
	unsubResp := p.unsubResp
	unsubOwner := p.unsubOwner
	p.shortcuts.unsubAct = nil
	p.shortcuts.unsubChange = nil
	p.unsubResp = nil
	p.unsubOwner = nil
	p.mu.Unlock()

	if unsubResp != nil {
		unsubResp()
	}
	if unsubOwner != nil {
		unsubOwner()
	}
	if unsubAct != nil {
		unsubAct()
	}
	if unsubChange != nil {
		unsubChange()
	}
	conn, connErr := p.bus.Session()
	for handle, done := range pending {
		if connErr == nil {
			_ = conn.Object(PortalDest, handle).Call(PortalRequestIface+".Close", 0).Err
		}
		if done != nil {
			done(1 /* canceled */, nil)
		}
	}
	p.closeSession(sess)
}

// --- FileChooser Portal ---

type portalFilterRule struct {
	Type    uint32 // 0 = glob, 1 = MIME type
	Pattern string
}

type portalFilter struct {
	Name  string
	Rules []portalFilterRule
}

func buildPortalFilters(filters []driver.FileFilter) []portalFilter {
	var items []portalFilter
	for _, f := range filters {
		var rules []portalFilterRule
		for _, e := range f.Extensions {
			e = strings.TrimPrefix(e, ".")
			if e == "" {
				continue
			}
			if e == "*" {
				rules = append(rules, portalFilterRule{Type: 0, Pattern: "*"})
				continue
			}
			rules = append(rules, portalFilterRule{Type: 0, Pattern: "*." + e})
			if up := strings.ToUpper(e); up != e {
				rules = append(rules, portalFilterRule{Type: 0, Pattern: "*." + up})
			}
		}
		for _, m := range f.MIMETypes {
			if m != "" {
				rules = append(rules, portalFilterRule{Type: 1, Pattern: m})
			}
		}
		if len(rules) == 0 {
			continue
		}
		name := f.Name
		if name == "" {
			name = strings.Join(append(slices.Clip(f.Extensions), f.MIMETypes...), ", ")
		}
		items = append(items, portalFilter{Name: name, Rules: rules})
	}
	return items
}

func portalDefaultPath(defaultPath string, save bool) (folder, name string) {
	if defaultPath == "" {
		return "", ""
	}
	isDir := strings.HasSuffix(defaultPath, string(filepath.Separator))
	if !isDir {
		if st, err := os.Stat(defaultPath); err == nil && st.IsDir() {
			isDir = true
		}
	}
	dir := defaultPath
	if !isDir {
		if save {
			name = filepath.Base(defaultPath)
		}
		if !strings.ContainsRune(defaultPath, filepath.Separator) {
			return "", name
		}
		dir = filepath.Dir(defaultPath)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs, name
	}
	return dir, name
}

func decodeFileURIs(results map[string]dbus.Variant) []string {
	v, ok := results["uris"]
	if !ok {
		return nil
	}
	uris, ok := unwrapVariant(v).([]string)
	if !ok {
		return nil
	}
	paths := make([]string, 0, len(uris))
	for _, raw := range uris {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "file" || u.Path == "" || (u.Host != "" && u.Host != "localhost") || strings.ContainsRune(u.Path, 0) {
			continue
		}
		paths = append(paths, u.Path)
	}
	return paths
}

func openDialogOptions(parentHandle string, opts *driver.OpenDialogOptions) map[string]dbus.Variant {
	options := map[string]dbus.Variant{
		"modal": dbus.MakeVariant(parentHandle != ""),
	}
	if opts.ButtonLabel != "" {
		options["accept_label"] = dbus.MakeVariant(opts.ButtonLabel)
	}
	if opts.Multiple {
		options["multiple"] = dbus.MakeVariant(true)
	}
	if opts.OpenDirectories {
		options["directory"] = dbus.MakeVariant(true)
	} else if f := buildPortalFilters(opts.Filters); len(f) > 0 {
		options["filters"] = dbus.MakeVariant(f)
	}
	if folder, _ := portalDefaultPath(opts.DefaultPath, false); folder != "" {
		options["current_folder"] = dbus.MakeVariant(append([]byte(folder), 0))
	}
	return options
}

func saveDialogOptions(parentHandle string, opts *driver.SaveDialogOptions) map[string]dbus.Variant {
	options := map[string]dbus.Variant{
		"modal": dbus.MakeVariant(parentHandle != ""),
	}
	if opts.ButtonLabel != "" {
		options["accept_label"] = dbus.MakeVariant(opts.ButtonLabel)
	}
	if f := buildPortalFilters(opts.Filters); len(f) > 0 {
		options["filters"] = dbus.MakeVariant(f)
	}
	folder, name := portalDefaultPath(opts.DefaultPath, true)
	if name != "" {
		options["current_name"] = dbus.MakeVariant(name)
	}
	if folder != "" {
		options["current_folder"] = dbus.MakeVariant(append([]byte(folder), 0))
	}
	return options
}

// ShowOpenDialog opens a native desktop file chooser via XDG FileChooser Portal.
// Returns a cancel function (nil on synchronous error).
func (p *Portal) ShowOpenDialog(
	parentHandle string,
	opts *driver.OpenDialogOptions,
	cb func(paths []string, err error),
) (cancel func()) {
	if opts == nil {
		opts = &driver.OpenDialogOptions{}
	}
	tx := driver.CurrentTexts()
	title := opts.Title
	if title == "" {
		if opts.OpenDirectories {
			title = tx.SelectFolder
		} else {
			title = tx.Open
		}
	}
	options := openDialogOptions(parentHandle, opts)

	var once sync.Once
	finish := func(paths []string, err error) {
		once.Do(func() { cb(paths, err) })
	}
	handle, err := p.CallRequest(FileChooserPortalIface, "OpenFile", []any{parentHandle, title}, options,
		func(code uint32, results map[string]dbus.Variant) {
			switch code {
			case 0:
				finish(decodeFileURIs(results), nil)
			case 1:
				finish(nil, nil)
			default:
				finish(nil, fmt.Errorf("etch: file chooser portal failed (code %d)", code))
			}
		})
	if err != nil {
		finish(nil, fmt.Errorf("etch: file chooser portal: %w", err))
		return nil
	}
	return func() {
		p.CloseRequest(handle)
		finish(nil, nil)
	}
}

// ShowSaveDialog opens a native desktop save dialog via XDG FileChooser Portal.
func (p *Portal) ShowSaveDialog(
	parentHandle string,
	opts *driver.SaveDialogOptions,
	cb func(path string, err error),
) (cancel func()) {
	if opts == nil {
		opts = &driver.SaveDialogOptions{}
	}
	title := opts.Title
	if title == "" {
		title = driver.CurrentTexts().Save
	}
	options := saveDialogOptions(parentHandle, opts)

	var once sync.Once
	finish := func(path string, err error) {
		once.Do(func() { cb(path, err) })
	}
	handle, err := p.CallRequest(FileChooserPortalIface, "SaveFile", []any{parentHandle, title}, options,
		func(code uint32, results map[string]dbus.Variant) {
			switch code {
			case 0:
				if paths := decodeFileURIs(results); len(paths) > 0 {
					finish(paths[0], nil)
					return
				}
				finish("", nil)
			case 1:
				finish("", nil)
			default:
				finish("", fmt.Errorf("etch: save dialog portal failed (code %d)", code))
			}
		})
	if err != nil {
		finish("", fmt.Errorf("etch: save dialog portal: %w", err))
		return nil
	}
	return func() {
		p.CloseRequest(handle)
		finish("", nil)
	}
}

// --- GlobalShortcuts Portal ---

type portalShortcut struct {
	accel.Accelerator
	description string
}

type portalShortcutSpec struct {
	ID    string
	Props map[string]dbus.Variant
}

type portalShortcuts struct {
	available   bool
	shortcuts   map[int]portalShortcut
	session     dbus.ObjectPath
	busy        bool
	stale       bool
	onPressed   func(id int, activationToken string)
	onBound     func(id int, trigger string)
	unsubAct    func()
	unsubChange func()
}

// SetHotkeyCallbacks configures callbacks invoked when global shortcuts are
// bound or activated.
func (p *Portal) SetHotkeyCallbacks(onPressed func(id int, activationToken string), onBound func(id int, trigger string)) {
	p.mu.Lock()
	p.shortcuts.onPressed = onPressed
	p.shortcuts.onBound = onBound
	p.mu.Unlock()
}

// RegisterHotkey binds a global shortcut through org.freedesktop.portal.GlobalShortcuts.
func (p *Portal) RegisterHotkey(id int, acc, description string) error {
	a, err := accel.Parse(acc, "linux")
	if err != nil {
		return err
	}
	p.mu.Lock()
	avail := p.shortcuts.available
	p.mu.Unlock()
	if !avail {
		if p.Version(GlobalShortcutsPortalIface) == 0 {
			return fmt.Errorf("etch: global shortcuts require a desktop with the GlobalShortcuts portal: %w", driver.ErrUnsupported)
		}
		unsubAct, _ := p.bus.subscribeSession(signalFilter{
			Path:   PortalPath,
			Iface:  GlobalShortcutsPortalIface,
			Member: "Activated",
		}, p.handleShortcutActivated)
		unsubChange, _ := p.bus.subscribeSession(signalFilter{
			Path:   PortalPath,
			Iface:  GlobalShortcutsPortalIface,
			Member: "ShortcutsChanged",
		}, p.handleShortcutsChanged)
		p.mu.Lock()
		if !p.shortcuts.available {
			p.shortcuts.available = true
			p.shortcuts.unsubAct = unsubAct
			p.shortcuts.unsubChange = unsubChange
		} else {
			p.mu.Unlock()
			if unsubAct != nil {
				unsubAct()
			}
			if unsubChange != nil {
				unsubChange()
			}
			p.mu.Lock()
		}
		p.mu.Unlock()
	}
	p.mu.Lock()
	if p.shortcuts.shortcuts == nil {
		p.shortcuts.shortcuts = map[int]portalShortcut{}
	}
	p.shortcuts.shortcuts[id] = portalShortcut{Accelerator: a, description: description}
	p.mu.Unlock()
	if err := p.syncShortcuts(); err != nil {
		p.mu.Lock()
		delete(p.shortcuts.shortcuts, id)
		p.mu.Unlock()
		return err
	}
	return nil
}

// UnregisterHotkey unbinds a global shortcut.
func (p *Portal) UnregisterHotkey(id int) {
	p.mu.Lock()
	_, ok := p.shortcuts.shortcuts[id]
	if ok {
		delete(p.shortcuts.shortcuts, id)
	}
	p.mu.Unlock()
	if ok {
		if err := p.syncShortcuts(); err != nil {
			log.Printf("etch: global shortcuts: %v", err)
		}
	}
}

func (p *Portal) shortcutSpecsLocked() []portalShortcutSpec {
	ids := make([]int, 0, len(p.shortcuts.shortcuts))
	for id := range p.shortcuts.shortcuts {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]portalShortcutSpec, len(ids))
	for i, id := range ids {
		s := p.shortcuts.shortcuts[id]
		desc := s.description
		if desc == "" {
			desc = s.String()
		}
		out[i] = portalShortcutSpec{
			ID: s.String(),
			Props: map[string]dbus.Variant{
				"description":       dbus.MakeVariant(desc),
				"preferred_trigger": dbus.MakeVariant(s.XDGTrigger()),
			},
		}
	}
	return out
}

func shortcutSessionToken() string {
	return "etch_" + strings.Map(func(r rune) rune {
		if r < 0x80 && (r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return r
		}
		return '_'
	}, strings.TrimSuffix(DesktopEntryID(), ".desktop"))
}

func (p *Portal) syncShortcuts() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	if p.shortcuts.busy {
		p.shortcuts.stale = true
		p.mu.Unlock()
		return nil
	}
	oldSess := p.shortcuts.session
	p.shortcuts.session = ""
	specs := p.shortcutSpecsLocked()
	if len(specs) == 0 {
		p.shortcuts.stale = false
		p.mu.Unlock()
		p.closeSession(oldSess)
		return nil
	}
	p.shortcuts.busy = true
	p.shortcuts.stale = false
	p.mu.Unlock()

	p.closeSession(oldSess)
	options := map[string]dbus.Variant{
		"session_handle_token": dbus.MakeVariant(shortcutSessionToken()),
		"shortcuts":            dbus.MakeVariant(specs),
	}
	_, err := p.CallRequest(GlobalShortcutsPortalIface, "CreateSession", nil, options,
		func(code uint32, results map[string]dbus.Variant) {
			p.mu.Lock()
			closed := p.closed
			if closed {
				p.shortcuts.busy = false
				p.shortcuts.stale = false
				p.mu.Unlock()
				return
			}
			p.mu.Unlock()

			sessStr, _ := toString(results["session_handle"])
			session := dbus.ObjectPath(sessStr)
			if code != 0 || session == "" {
				p.mu.Lock()
				p.shortcuts.busy = false
				stale := p.shortcuts.stale
				p.shortcuts.stale = false
				p.mu.Unlock()
				log.Printf("etch: global shortcuts: the desktop portal did not create a session (response %d)", code)
				p.reportShortcuts(nil, false)
				if stale {
					if err := p.syncShortcuts(); err != nil {
						log.Printf("etch: global shortcuts: %v", err)
					}
				}
				return
			}
			p.mu.Lock()
			p.shortcuts.stale = false
			empty := len(p.shortcuts.shortcuts) == 0
			if empty {
				p.shortcuts.busy = false
				p.mu.Unlock()
				p.closeSession(session)
				return
			}
			p.shortcuts.session = session
			p.mu.Unlock()
			if err := p.bindShortcuts(); err != nil {
				p.mu.Lock()
				p.shortcuts.busy = false
				p.shortcuts.stale = false
				p.mu.Unlock()
				log.Printf("etch: global shortcuts: %v", err)
				p.reportShortcuts(nil, false)
			}
		})
	if err != nil {
		p.mu.Lock()
		p.shortcuts.busy = false
		p.shortcuts.stale = false
		p.mu.Unlock()
		if strings.Contains(err.Error(), "Error.NotAllowed") {
			return fmt.Errorf("etch: global shortcuts on Wayland need the app installed, with its desktop entry %s: %w", DesktopEntryID(), err)
		}
		return fmt.Errorf("etch: global shortcuts: %w", err)
	}
	return nil
}

func (p *Portal) bindShortcuts() error {
	p.mu.Lock()
	sess := p.shortcuts.session
	specs := p.shortcutSpecsLocked()
	p.mu.Unlock()
	_, err := p.CallRequest(GlobalShortcutsPortalIface, "BindShortcuts",
		[]any{sess, specs, ""}, nil,
		func(code uint32, results map[string]dbus.Variant) {
			p.mu.Lock()
			p.shortcuts.busy = false
			closed := p.closed
			stale := p.shortcuts.stale
			p.shortcuts.stale = false
			p.mu.Unlock()
			if closed {
				return
			}
			if code != 0 {
				log.Printf("etch: global shortcuts: the desktop did not bind them (response %d)", code)
				p.reportShortcuts(nil, false)
			} else {
				p.reportShortcuts(extractShortcutTriggers(results["shortcuts"]), false)
			}
			if stale {
				if err := p.syncShortcuts(); err != nil {
					log.Printf("etch: global shortcuts: %v", err)
				}
			}
		})
	return err
}

func extractShortcutTriggers(v any) map[string]string {
	keys := map[string]string{}
	raw := unwrapVariant(v)
	items, ok := raw.([][]any)
	if !ok {
		return keys
	}
	for _, item := range items {
		if len(item) < 2 {
			continue
		}
		id, ok := item[0].(string)
		if !ok {
			continue
		}
		props, _ := item[1].(map[string]dbus.Variant)
		trig, _ := toString(props["trigger_description"])
		keys[id] = trig
	}
	return keys
}

func (p *Portal) reportShortcuts(keys map[string]string, changed bool) {
	type item struct {
		id int
		s  portalShortcut
	}
	p.mu.Lock()
	onBound := p.shortcuts.onBound
	list := make([]item, 0, len(p.shortcuts.shortcuts))
	for id, s := range p.shortcuts.shortcuts {
		list = append(list, item{id: id, s: s})
	}
	p.mu.Unlock()
	slices.SortFunc(list, func(a, b item) int { return a.id - b.id })
	for _, it := range list {
		k, listed := keys[it.s.String()]
		if changed && !listed {
			continue
		}
		if k == "" {
			log.Printf("etch: global shortcuts: the desktop bound no keys to %s", it.s.Accelerator)
		}
		if onBound != nil {
			onBound(it.id, k)
		}
	}
}

func (p *Portal) handleShortcutsChanged(sig *dbus.Signal) {
	if len(sig.Body) < 2 {
		return
	}
	sess, _ := toString(sig.Body[0])
	p.mu.Lock()
	cur := p.shortcuts.session
	p.mu.Unlock()
	if cur == "" || dbus.ObjectPath(sess) != cur {
		return
	}
	p.reportShortcuts(extractShortcutTriggers(sig.Body[1]), true)
}

func (p *Portal) handleShortcutActivated(sig *dbus.Signal) {
	if len(sig.Body) < 4 {
		return
	}
	sess, _ := toString(sig.Body[0])
	name, _ := toString(sig.Body[1])
	opts, _ := sig.Body[3].(map[string]dbus.Variant)
	token, _ := toString(opts["activation_token"])

	p.mu.Lock()
	cur := p.shortcuts.session
	onPressed := p.shortcuts.onPressed
	foundID := 0
	found := false
	if cur != "" && dbus.ObjectPath(sess) == cur {
		for id, s := range p.shortcuts.shortcuts {
			if s.String() == name {
				foundID = id
				found = true
				break
			}
		}
	}
	p.mu.Unlock()
	if found && onPressed != nil {
		onPressed(foundID, token)
	}
}
