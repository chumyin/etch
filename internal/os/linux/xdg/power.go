//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/driver"
)

// Power implements driver.Power over logind, ScreenSaver, Portal Inhibit, and
// /sys/class/power_supply with zero GLib/GIO dependencies.
type Power struct {
	bus     *Bus
	portal  *Portal
	onEvent func(event string)

	mu       sync.Mutex
	watching bool
}

var _ driver.Power = (*Power)(nil)

// NewPower creates a Power monitor/inhibitor.
func NewPower(bus *Bus, portal *Portal, onEvent func(event string)) *Power {
	return &Power{bus: bus, portal: portal, onEvent: onEvent}
}

// Watch subscribes to logind PrepareForSleep (system bus) and ScreenSaver
// ActiveChanged (session bus).
func (p *Power) Watch() {
	p.mu.Lock()
	if p.watching {
		p.mu.Unlock()
		return
	}
	p.watching = true
	p.mu.Unlock()

	_, _ = p.bus.subscribeSystem(signalFilter{
		Path:   "/org/freedesktop/login1",
		Iface:  "org.freedesktop.login1.Manager",
		Member: "PrepareForSleep",
	}, func(sig *dbus.Signal) {
		if len(sig.Body) == 0 || p.onEvent == nil {
			return
		}
		if sleeping, ok := toBool(sig.Body[0]); ok {
			if sleeping {
				p.onEvent("suspend")
			} else {
				p.onEvent("resume")
			}
		}
	})

	for _, iface := range []string{"org.gnome.ScreenSaver", "org.freedesktop.ScreenSaver"} {
		_, _ = p.bus.subscribeSession(signalFilter{
			Iface:  iface,
			Member: "ActiveChanged",
		}, func(sig *dbus.Signal) {
			if len(sig.Body) == 0 || p.onEvent == nil {
				return
			}
			if locked, ok := toBool(sig.Body[0]); ok {
				if locked {
					p.onEvent("lock-screen")
				} else {
					p.onEvent("unlock-screen")
				}
			}
		})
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
	conn, err := p.bus.Session()
	if err != nil {
		return func() {}
	}
	if p.portal != nil {
		p.portal.registerOnce(conn)
	}
	var handle dbus.ObjectPath
	err = conn.Object(PortalDest, PortalPath).Call(
		InhibitPortalIface+".Inhibit", 0,
		"", flags, map[string]dbus.Variant{"reason": dbus.MakeVariant(reason)},
	).Store(&handle)
	if err == nil && handle != "" && p.portal != nil {
		var once sync.Once
		return func() {
			once.Do(func() {
				p.portal.CloseRequest(handle)
			})
		}
	}

	var cookie uint32
	err = conn.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").Call(
		"org.freedesktop.ScreenSaver.Inhibit", 0, p.bus.AppName(), reason,
	).Store(&cookie)
	if err != nil {
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = conn.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").Call(
				"org.freedesktop.ScreenSaver.UnInhibit", 0, cookie,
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
	if err := conn.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").Call(
		"org.freedesktop.ScreenSaver.GetSessionIdleTime", 0,
	).Store(&sec); err == nil {
		return time.Duration(sec) * time.Second
	}
	return 0
}
