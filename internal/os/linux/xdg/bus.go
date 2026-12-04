//go:build linux && !android && (amd64 || arm64)

// Package xdg implements GTK-free Linux desktop integration over D-Bus
// (github.com/godbus/dbus/v5) and FreeDesktop specifications: XDG Desktop
// Portals, StatusNotifierItem + DBusMenu tray icons, notifications, power,
// network, Secret Service credentials, trash, and desktop entries/icons.
package xdg

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/godbus/dbus/v5"
)

// SignalHandler handles an incoming D-Bus signal.
type SignalHandler func(*dbus.Signal)

type signalSub struct {
	id      uint64
	match   dbus.MatchOption
	opts    []dbus.MatchOption
	sender  string
	path    dbus.ObjectPath
	iface   string
	member  string
	arg0    string
	handler SignalHandler
}

// Bus manages shared lazy Session and System D-Bus connections and routes
// subscribed signals onto the caller's main thread via dispatch.
type Bus struct {
	mu       sync.Mutex
	dispatch func(func())
	appName  string

	session     *dbus.Conn
	sessionDone chan struct{}
	sessionCh   chan *dbus.Signal
	sessionSubs map[uint64]signalSub

	system     *dbus.Conn
	systemDone chan struct{}
	systemCh   chan *dbus.Signal
	systemSubs map[uint64]signalSub

	nextSub uint64
	closed  bool
}

// NewBus creates a Bus manager. dispatch marshals signal callbacks onto the
// backend's main thread; if nil, callbacks run directly on the signal goroutine.
func NewBus(dispatch func(func())) *Bus {
	return &Bus{
		dispatch:    dispatch,
		sessionSubs: map[uint64]signalSub{},
		systemSubs:  map[uint64]signalSub{},
	}
}

// SetAppName sets the human-readable application name used by notifications and
// inhibitors.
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
func (b *Bus) Session() (*dbus.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fmt.Errorf("xdg: bus closed")
	}
	if b.session != nil {
		return b.session, nil
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	b.session = conn
	b.sessionCh = make(chan *dbus.Signal, 64)
	b.sessionDone = make(chan struct{})
	conn.Signal(b.sessionCh)
	go b.pump(b.sessionCh, b.sessionDone, false)
	return conn, nil
}

// System returns a shared connection to the system D-Bus, connecting lazily.
func (b *Bus) System() (*dbus.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fmt.Errorf("xdg: bus closed")
	}
	if b.system != nil {
		return b.system, nil
	}
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	b.system = conn
	b.systemCh = make(chan *dbus.Signal, 32)
	b.systemDone = make(chan struct{})
	conn.Signal(b.systemCh)
	go b.pump(b.systemCh, b.systemDone, true)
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
	sess, sessDone, sessCh := b.session, b.sessionDone, b.sessionCh
	sys, sysDone, sysCh := b.system, b.systemDone, b.systemCh
	b.session, b.system = nil, nil
	b.sessionSubs = map[uint64]signalSub{}
	b.systemSubs = map[uint64]signalSub{}
	b.mu.Unlock()

	if sess != nil {
		sess.RemoveSignal(sessCh)
		close(sessDone)
		_ = sess.Close()
	}
	if sys != nil {
		sys.RemoveSignal(sysCh)
		close(sysDone)
		_ = sys.Close()
	}
}

// SignalFilter matches incoming D-Bus signals. Empty fields act as wildcards.
type SignalFilter struct {
	Sender string
	Path   dbus.ObjectPath
	Iface  string
	Member string
	Arg0   string
}

func (f SignalFilter) matchOptions() []dbus.MatchOption {
	var opts []dbus.MatchOption
	if f.Sender != "" {
		opts = append(opts, dbus.WithMatchSender(f.Sender))
	}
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

func (s signalSub) matches(sig *dbus.Signal) bool {
	if s.path != "" && sig.Path != s.path {
		return false
	}
	if s.iface != "" && s.member != "" {
		if sig.Name != s.iface+"."+s.member {
			return false
		}
	} else if s.member != "" {
		if sig.Name != s.member && !hasDotSuffix(sig.Name, s.member) {
			return false
		}
	}
	if s.arg0 != "" {
		if len(sig.Body) == 0 {
			return false
		}
		if v, ok := sig.Body[0].(string); !ok || v != s.arg0 {
			return false
		}
	}
	return true
}

func hasDotSuffix(full, member string) bool {
	n, m := len(full), len(member)
	return n > m && full[n-m-1] == '.' && full[n-m:] == member
}

// SubscribeSession subscribes to signals matching filter on the session bus.
// The returned function removes the subscription.
func (b *Bus) SubscribeSession(filter SignalFilter, handler SignalHandler) (func(), error) {
	return b.subscribe(false, filter, handler)
}

// SubscribeSystem subscribes to signals matching filter on the system bus.
func (b *Bus) SubscribeSystem(filter SignalFilter, handler SignalHandler) (func(), error) {
	return b.subscribe(true, filter, handler)
}

func (b *Bus) subscribe(system bool, filter SignalFilter, handler SignalHandler) (func(), error) {
	var (
		conn *dbus.Conn
		err  error
	)
	if system {
		conn, err = b.System()
	} else {
		conn, err = b.Session()
	}
	if err != nil {
		return func() {}, err
	}
	opts := filter.matchOptions()
	if err := conn.AddMatchSignal(opts...); err != nil {
		return func() {}, err
	}
	b.mu.Lock()
	b.nextSub++
	id := b.nextSub
	sub := signalSub{
		id:      id,
		opts:    opts,
		sender:  filter.Sender,
		path:    filter.Path,
		iface:   filter.Iface,
		member:  filter.Member,
		arg0:    filter.Arg0,
		handler: handler,
	}
	if system {
		b.systemSubs[id] = sub
	} else {
		b.sessionSubs[id] = sub
	}
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			if system {
				delete(b.systemSubs, id)
			} else {
				delete(b.sessionSubs, id)
			}
			b.mu.Unlock()
			_ = conn.RemoveMatchSignal(opts...)
		})
	}, nil
}

func (b *Bus) pump(ch <-chan *dbus.Signal, done <-chan struct{}, system bool) {
	for {
		select {
		case <-done:
			return
		case sig, ok := <-ch:
			if !ok || sig == nil {
				return
			}
			b.mu.Lock()
			subsMap := b.sessionSubs
			if system {
				subsMap = b.systemSubs
			}
			var matched []SignalHandler
			for _, sub := range subsMap {
				if sub.matches(sig) {
					matched = append(matched, sub.handler)
				}
			}
			disp := b.dispatch
			b.mu.Unlock()

			if len(matched) == 0 {
				continue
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
	}
}

// DesktopEntryID returns the filename of the app's desktop entry (e.g. "app.desktop").
func DesktopEntryID() string {
	for _, env := range []string{"GIO_LAUNCHED_DESKTOP_FILE", "BAMF_DESKTOP_FILE_HINT"} {
		if p := os.Getenv(env); p != "" {
			return filepath.Base(p)
		}
	}
	exe, _ := os.Executable()
	if exe == "" {
		return "etch.desktop"
	}
	return filepath.Base(exe) + ".desktop"
}

// UnwrapVariant strips any nested dbus.Variant wrappers.
func UnwrapVariant(v any) any {
	for {
		dv, ok := v.(dbus.Variant)
		if !ok {
			return v
		}
		v = dv.Value()
	}
}

// ToFloat64 converts numeric D-Bus values to float64.
func ToFloat64(v any) (float64, bool) {
	v = UnwrapVariant(v)
	switch x := v.(type) {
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

// ToUint32 converts unsigned/signed D-Bus integers to uint32.
func ToUint32(v any) (uint32, bool) {
	v = UnwrapVariant(v)
	switch x := v.(type) {
	case uint32:
		return x, true
	case int32:
		if x >= 0 {
			return uint32(x), true
		}
	case uint64:
		return uint32(x), true
	case int64:
		if x >= 0 {
			return uint32(x), true
		}
	}
	return 0, false
}

// ToString converts a D-Bus string or ObjectPath variant to string.
func ToString(v any) (string, bool) {
	v = UnwrapVariant(v)
	switch x := v.(type) {
	case string:
		return x, true
	case dbus.ObjectPath:
		return string(x), true
	}
	return "", false
}

// ToBool converts a D-Bus bool variant to bool.
func ToBool(v any) (bool, bool) {
	v = UnwrapVariant(v)
	b, ok := v.(bool)
	return b, ok
}

// ToTupleFloat64 extracts a D-Bus struct/tuple of N float64 values (e.g. "(ddd)").
func ToTupleFloat64(v any, n int) ([]float64, bool) {
	v = UnwrapVariant(v)
	if sl, ok := v.([]any); ok && len(sl) == n {
		out := make([]float64, n)
		for i, item := range sl {
			f, ok := ToFloat64(item)
			if !ok {
				return nil, false
			}
			out[i] = f
		}
		return out, true
	}
	rv := reflect.ValueOf(v)
	if rv.IsValid() && rv.Kind() == reflect.Slice && rv.Len() == n {
		out := make([]float64, n)
		for i := range n {
			f, ok := ToFloat64(rv.Index(i).Interface())
			if !ok {
				return nil, false
			}
			out[i] = f
		}
		return out, true
	}
	return nil, false
}

// XDGDir returns the XDG base directory from env or ~/<fallback>.
func XDGDir(env, fallback string) string {
	if v := os.Getenv(env); v != "" && filepath.IsAbs(v) {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, fallback)
}
