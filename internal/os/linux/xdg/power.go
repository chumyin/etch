//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"ekesti.dev/etch/internal/os/driver"
)

const (
	login1Dest           = "org.freedesktop.login1"
	gnomeScreenSaverDest = "org.gnome.ScreenSaver"
	screenSaverDest      = "org.freedesktop.ScreenSaver"
	screenSaverPath      = dbus.ObjectPath("/org/freedesktop/ScreenSaver")
	screenSaverIface     = "org.freedesktop.ScreenSaver"
)

// Power implements driver.Power over logind, ScreenSaver, Portal Inhibit, and
// /sys/class/power_supply with zero GLib/GIO dependencies.
type Power struct {
	bus     *Bus
	portal  *Portal
	onEvent func(event string)

	mu           sync.Mutex
	watching     bool
	watchingShut bool
}

var _ driver.Power = (*Power)(nil)

// NewPower creates a Power monitor/inhibitor.
func NewPower(bus *Bus, portal *Portal, onEvent func(event string)) *Power {
	return &Power{bus: bus, portal: portal, onEvent: onEvent}
}

// Watch subscribes to logind PrepareForSleep (system bus) and ScreenSaver
// ActiveChanged (session bus).
func (p *Power) Watch() {
	if p.onEvent == nil {
		return
	}
	p.mu.Lock()
	if p.watching {
		p.mu.Unlock()
		return
	}
	p.watching = true
	p.mu.Unlock()

	emitBool := func(trueEv, falseEv string) signalHandler {
		return func(sig *dbus.Signal) {
			if len(sig.Body) == 0 {
				return
			}
			if v, ok := toBool(sig.Body[0]); ok {
				if v {
					p.onEvent(trueEv)
				} else {
					p.onEvent(falseEv)
				}
			}
		}
	}

	_, _ = p.bus.subscribeSystem(signalFilter{
		Sender: login1Dest,
		Path:   "/org/freedesktop/login1",
		Iface:  "org.freedesktop.login1.Manager",
		Member: "PrepareForSleep",
	}, emitBool("suspend", "resume"))

	lockHandler := emitBool("lock-screen", "unlock-screen")
	for _, iface := range [2]string{gnomeScreenSaverDest, screenSaverIface} {
		_, _ = p.bus.subscribeSession(signalFilter{
			Sender: iface,
			Iface:  iface,
			Member: "ActiveChanged",
		}, lockHandler)
	}
}

// WatchShutdown subscribes to logind PrepareForShutdown on the system bus
// and invokes onShutdown when active == true.
func (p *Power) WatchShutdown(onShutdown func()) {
	if onShutdown == nil {
		return
	}
	p.mu.Lock()
	if p.watchingShut {
		p.mu.Unlock()
		return
	}
	p.watchingShut = true
	p.mu.Unlock()

	_, _ = p.bus.subscribeSystem(signalFilter{
		Sender: login1Dest,
		Path:   "/org/freedesktop/login1",
		Iface:  "org.freedesktop.login1.Manager",
		Member: "PrepareForShutdown",
	}, func(sig *dbus.Signal) {
		handlePrepareForShutdown(sig, onShutdown)
	})
}

func handlePrepareForShutdown(sig *dbus.Signal, onShutdown func()) {
	if sig == nil || onShutdown == nil || len(sig.Body) == 0 {
		return
	}
	if active, ok := toBool(sig.Body[0]); ok && active {
		onShutdown()
	}
}

// KeepRunning is a no-op on Linux.
func (*Power) KeepRunning(string) func() { return func() {} }

// KeepAwake inhibits suspend (and idle when display is true) through the
// XDG Inhibit portal, falling back to org.freedesktop.ScreenSaver.
func (p *Power) KeepAwake(display bool, reason string) func() {
	const (
		inhibitSuspend = 4
		inhibitIdle    = 8
	)
	flags := uint32(inhibitSuspend)
	if display {
		flags |= inhibitIdle
	}
	if p.portal != nil {
		if release, ok := p.portal.inhibit(flags, reason); ok {
			return release
		}
	}

	conn, err := p.bus.Session()
	if err != nil {
		return func() {}
	}
	var cookie uint32
	if err := conn.Object(screenSaverDest, screenSaverPath).Call(
		screenSaverIface+".Inhibit", 0, p.bus.AppName(), reason,
	).Store(&cookie); err != nil {
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = conn.Object(screenSaverDest, screenSaverPath).Call(
				screenSaverIface+".UnInhibit", 0, cookie,
			).Err
		})
	}
}

// OnBattery reports whether the system is discharging a non-peripheral battery
// with no online AC/USB mains supply.
func (*Power) OnBattery() bool {
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b))
	}
	supplies, _ := filepath.Glob("/sys/class/power_supply/*")
	discharging := false
	for _, s := range supplies {
		switch read(s, "type") {
		case "Mains", "USB":
			if read(s, "online") == "1" {
				return false
			}
		case "Battery":
			if read(s, "scope") != "Device" && read(s, "status") == "Discharging" {
				discharging = true
			}
		}
	}
	return discharging
}

// IdleTime returns session idle duration from Mutter IdleMonitor or
// org.freedesktop.ScreenSaver.
func (p *Power) IdleTime() time.Duration {
	conn, err := p.bus.Session()
	if err != nil {
		return 0
	}
	var ms uint64
	if err := conn.Object("org.gnome.Mutter.IdleMonitor", "/org/gnome/Mutter/IdleMonitor/Core").Call(
		"org.gnome.Mutter.IdleMonitor.GetIdletime", 0,
	).Store(&ms); err == nil {
		return time.Duration(ms) * time.Millisecond
	}
	var sec uint32
	if err := conn.Object(screenSaverDest, screenSaverPath).Call(
		screenSaverIface+".GetSessionIdleTime", 0,
	).Store(&sec); err == nil {
		return time.Duration(sec) * time.Second
	}
	return 0
}
