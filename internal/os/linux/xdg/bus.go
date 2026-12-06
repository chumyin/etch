//go:build linux && !android && (amd64 || arm64)

// Package xdg implements Linux desktop integration over D-Bus and FreeDesktop
// specifications: XDG Desktop Portals, StatusNotifierItem + DBusMenu tray
// icons, AT-SPI2 accessibility, notifications, power, network, Secret Service
// credentials, trash, desktop entries/icons, and URL scheme / autostart setup.
package xdg

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	dbusDest       = "org.freedesktop.DBus"
	dbusPath       = dbus.ObjectPath("/org/freedesktop/DBus")
	dbusPropsIface = "org.freedesktop.DBus.Properties"
)

type signalHandler func(*dbus.Signal)

type signalFilter struct {
	Path   dbus.ObjectPath
	Iface  string
	Member string
	Arg0   string
}

func (f signalFilter) matchOptions() []dbus.MatchOption {
	var opts []dbus.MatchOption
	if f.Path != "" {
		opts = append(opts, dbus.WithMatchObjectPath(f.Path))
	}
	if f.Iface != "" {
		opts = append(opts, dbus.WithMatchInterface(f.Iface))
	}
	if f.Member != "" {
		opts = append(opts, dbus.WithMatchMember(f.Member))
	}
	if f.Arg0 != "" {
		opts = append(opts, dbus.WithMatchArg(0, f.Arg0))
	}
	return opts
}

type signalSub struct {
	filter  signalFilter
	handler signalHandler
}

func (s signalSub) matches(sig *dbus.Signal) bool {
	f := s.filter
	if f.Path != "" && sig.Path != f.Path {
		return false
	}
	if f.Iface != "" || f.Member != "" {
		dot := strings.LastIndexByte(sig.Name, '.')
		if dot < 0 {
			return false
		}
		if f.Iface != "" && sig.Name[:dot] != f.Iface {
			return false
		}
		if f.Member != "" && sig.Name[dot+1:] != f.Member {
			return false
		}
	}
	if f.Arg0 != "" {
		if len(sig.Body) == 0 {
			return false
		}
		if v, ok := sig.Body[0].(string); !ok || v != f.Arg0 {
			return false
		}
	}
	return true
}

func parseNameOwnerChanged(sig *dbus.Signal) (name, oldOwner, newOwner string, ok bool) {
	if sig.Name != dbusDest+".NameOwnerChanged" || len(sig.Body) < 3 {
		return "", "", "", false
	}
	name, ok1 := sig.Body[0].(string)
	oldOwner, ok2 := sig.Body[1].(string)
	newOwner, ok3 := sig.Body[2].(string)
	return name, oldOwner, newOwner, ok1 && ok2 && ok3
}

// busEndpoint holds one lazily opened D-Bus connection (session or system) and
// its active signal subscriptions.
type busEndpoint struct {
	conn *dbus.Conn
	done chan struct{}
	ch   chan *dbus.Signal
	subs map[uint64]signalSub
}

// Bus manages shared lazy Session and System D-Bus connections and routes
// subscribed signals onto the caller's main thread via dispatch.
type Bus struct {
	mu       sync.Mutex
	dispatch func(func())
	appName  string
	session  busEndpoint
	system   busEndpoint
	nextSub  uint64
	closed   bool
}

// NewBus creates a Bus manager. dispatch marshals signal callbacks onto the
// backend's main thread; if nil, callbacks run directly on the signal goroutine.
func NewBus(dispatch func(func())) *Bus {
	return &Bus{
		dispatch: dispatch,
		session:  busEndpoint{subs: map[uint64]signalSub{}},
		system:   busEndpoint{subs: map[uint64]signalSub{}},
	}
}

// SetAppName sets the human-readable application name used by notifications,
// tray items, and inhibitors.
func (b *Bus) SetAppName(name string) {
	b.mu.Lock()
	b.appName = name
	b.mu.Unlock()
}

// AppName returns the configured application name or "Etch".
func (b *Bus) AppName() string {
	b.mu.Lock()
	name := b.appName
	b.mu.Unlock()
	if name == "" {
		return "Etch"
	}
	return name
}

// Session returns a shared connection to the session D-Bus, connecting lazily.
func (b *Bus) Session() (*dbus.Conn, error) { return b.connect(&b.session, false) }

// System returns a shared connection to the system D-Bus, connecting lazily.
func (b *Bus) System() (*dbus.Conn, error) { return b.connect(&b.system, true) }

func (b *Bus) connect(ep *busEndpoint, system bool) (*dbus.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fmt.Errorf("xdg: bus closed")
	}
	if ep.conn != nil {
		return ep.conn, nil
	}
	var (
		conn *dbus.Conn
		err  error
	)
	if system {
		conn, err = dbus.ConnectSystemBus()
	} else {
		conn, err = dbus.ConnectSessionBus()
	}
	if err != nil {
		return nil, err
	}
	ep.conn = conn
	ep.ch = make(chan *dbus.Signal, 64)
	ep.done = make(chan struct{})
	conn.Signal(ep.ch)
	go b.pump(ep, ep.ch, ep.done)
	return conn, nil
}

// Close closes any open session and system bus connections and stops signal
// pumps.
func (b *Bus) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	eps := [2]busEndpoint{b.session, b.system}
	b.session = busEndpoint{subs: map[uint64]signalSub{}}
	b.system = busEndpoint{subs: map[uint64]signalSub{}}
	b.mu.Unlock()

	for _, ep := range eps {
		if ep.conn != nil {
			ep.conn.RemoveSignal(ep.ch)
			close(ep.done)
			_ = ep.conn.Close()
		}
	}
}

func (b *Bus) subscribeSession(filter signalFilter, handler signalHandler) (func(), error) {
	return b.subscribe(&b.session, false, filter, handler)
}

func (b *Bus) subscribeSystem(filter signalFilter, handler signalHandler) (func(), error) {
	return b.subscribe(&b.system, true, filter, handler)
}

func (b *Bus) subscribeNameOwnerChanged(dest string, fn func(oldOwner, newOwner string)) (func(), error) {
	return b.subscribeSession(signalFilter{
		Path:   dbusPath,
		Iface:  dbusDest,
		Member: "NameOwnerChanged",
		Arg0:   dest,
	}, func(sig *dbus.Signal) {
		if _, oldOwner, newOwner, ok := parseNameOwnerChanged(sig); ok && oldOwner != newOwner {
			fn(oldOwner, newOwner)
		}
	})
}

func (b *Bus) subscribe(ep *busEndpoint, system bool, filter signalFilter, handler signalHandler) (func(), error) {
	conn, err := b.connect(ep, system)
	if err != nil {
		return func() {}, err
	}
	opts := filter.matchOptions()
	if err := conn.AddMatchSignal(opts...); err != nil {
		return func() {}, err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = conn.RemoveMatchSignal(opts...)
		return func() {}, fmt.Errorf("xdg: bus closed")
	}
	b.nextSub++
	id := b.nextSub
	ep.subs[id] = signalSub{filter: filter, handler: handler}
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			closed := b.closed
			delete(ep.subs, id)
			b.mu.Unlock()
			if !closed {
				_ = conn.RemoveMatchSignal(opts...)
			}
		})
	}, nil
}

func (b *Bus) dispatchSignal(ep *busEndpoint, sig *dbus.Signal) {
	b.mu.Lock()
	var matched []signalHandler
	for _, sub := range ep.subs {
		if sub.matches(sig) {
			matched = append(matched, sub.handler)
		}
	}
	disp := b.dispatch
	b.mu.Unlock()

	if len(matched) == 0 {
		return
	}
	run := func() {
		for _, fn := range matched {
			fn(sig)
		}
	}
	if disp != nil {
		disp(run)
	} else {
		run()
	}
}

func (b *Bus) pump(ep *busEndpoint, ch <-chan *dbus.Signal, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case sig, ok := <-ch:
			if !ok || sig == nil {
				return
			}
			b.dispatchSignal(ep, sig)
		}
	}
}

var (
	processPIDStr = strconv.Itoa(os.Getpid())

	fallbackDesktopEntryID = sync.OnceValue(func() string {
		exe, _ := os.Executable()
		if exe == "" {
			return "etch.desktop"
		}
		return filepath.Base(exe) + ".desktop"
	})
)

// DesktopEntryID returns the filename of the app's desktop entry (e.g. "app.desktop").
func DesktopEntryID() string {
	if p := os.Getenv("GIO_LAUNCHED_DESKTOP_FILE"); p != "" {
		if pidStr := os.Getenv("GIO_LAUNCHED_DESKTOP_FILE_PID"); pidStr == "" || pidStr == processPIDStr {
			return filepath.Base(p)
		}
	}
	if p := os.Getenv("BAMF_DESKTOP_FILE_HINT"); p != "" {
		return filepath.Base(p)
	}
	return fallbackDesktopEntryID()
}

func desktopAppID() string {
	return strings.TrimSuffix(DesktopEntryID(), ".desktop")
}

func unwrapVariant(v any) any {
	for {
		dv, ok := v.(dbus.Variant)
		if !ok {
			return v
		}
		v = dv.Value()
	}
}

func toFloat64(v any) (float64, bool) {
	switch x := unwrapVariant(v).(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int32:
		return float64(x), true
	case uint32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	}
	return 0, false
}

func toUint32(v any) (uint32, bool) {
	switch x := unwrapVariant(v).(type) {
	case uint32:
		return x, true
	case int32:
		if x >= 0 {
			return uint32(x), true
		}
	case uint64:
		if x <= math.MaxUint32 {
			return uint32(x), true
		}
	case int64:
		if x >= 0 && x <= math.MaxUint32 {
			return uint32(x), true
		}
	}
	return 0, false
}

func toString(v any) (string, bool) {
	switch x := unwrapVariant(v).(type) {
	case string:
		return x, true
	case dbus.ObjectPath:
		return string(x), true
	}
	return "", false
}

func toBool(v any) (bool, bool) {
	b, ok := unwrapVariant(v).(bool)
	return b, ok
}

func toRGBFloat64(v any) ([3]float64, bool) {
	sl, ok := unwrapVariant(v).([]any)
	if !ok || len(sl) != 3 {
		return [3]float64{}, false
	}
	var out [3]float64
	for i := range 3 {
		f, ok := toFloat64(sl[i])
		if !ok {
			return [3]float64{}, false
		}
		out[i] = f
	}
	return out, true
}

func xdgDir(env, fallback string) string {
	if v := os.Getenv(env); v != "" && filepath.IsAbs(v) {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, fallback)
}

func xdgSearchDirs(homeEnv, homeFallback, dirsEnv, dirsFallback string) []string {
	var dirs []string
	if home := xdgDir(homeEnv, homeFallback); home != "" {
		dirs = append(dirs, home)
	}
	env := os.Getenv(dirsEnv)
	if env == "" {
		env = dirsFallback
	}
	for d := range strings.SplitSeq(env, ":") {
		if d != "" && filepath.IsAbs(d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// scanINI iterates non-comment Key=Value entries in INI-style FreeDesktop
// files (.desktop, mimeapps.list). Returning false from fn stops scanning.
func scanINI(data []byte, fn func(section, key, val string) bool) {
	section := ""
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			section = line
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			if !fn(section, strings.TrimSpace(k), strings.TrimSpace(v)) {
				return
			}
		}
	}
}

func splitSemicolon(v string) []string {
	if v == "" {
		return nil
	}
	out := make([]string, 0, strings.Count(v, ";")+1)
	for p := range strings.SplitSeq(v, ";") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
