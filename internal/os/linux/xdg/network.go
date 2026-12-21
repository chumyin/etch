//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bufio"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"

	"ekesti.dev/etch/internal/os/driver"
)

const (
	nmDest  = "org.freedesktop.NetworkManager"
	nmPath  = dbus.ObjectPath("/org/freedesktop/NetworkManager")
	nmIface = "org.freedesktop.NetworkManager"

	// NM_STATE_CONNECTED_LOCAL = 50, SITE = 60, GLOBAL = 70.
	nmStateConnectedSite = 60
	// NM_METERED_YES = 1, NM_METERED_GUESS_YES = 3.
	nmMeteredYes      = 1
	nmMeteredGuessYes = 3

	procRouteUp = 0x1
)

// Network implements driver.Network via NetworkManager on the system bus,
// falling back to /proc/net/route when NetworkManager is unavailable.
type Network struct {
	bus       *Bus
	onChanged func(driver.NetworkStatus)

	mu       sync.Mutex
	watching bool
	hasLast  bool
	last     driver.NetworkStatus
}

var _ driver.Network = (*Network)(nil)

// NewNetwork creates a Network monitor.
func NewNetwork(bus *Bus, onChanged func(driver.NetworkStatus)) *Network {
	return &Network{bus: bus, onChanged: onChanged}
}

// Status reports current online/metered status.
func (n *Network) Status() driver.NetworkStatus {
	if st, ok := n.nmStatus(); ok {
		return st
	}
	return driver.NetworkStatus{Online: hasDefaultRoute()}
}

// Watch subscribes to NetworkManager StateChanged and PropertiesChanged signals.
func (n *Network) Watch() {
	if n.onChanged == nil {
		return
	}
	n.mu.Lock()
	if n.watching {
		n.mu.Unlock()
		return
	}
	n.watching = true
	n.mu.Unlock()

	emitIfChanged := func() {
		st := n.Status()
		n.mu.Lock()
		changed := !n.hasLast || n.last != st
		n.last = st
		n.hasLast = true
		n.mu.Unlock()
		if changed {
			n.onChanged(st)
		}
	}
	_, err1 := n.bus.subscribeSystem(signalFilter{
		Sender: nmDest,
		Path:   nmPath,
		Iface:  nmIface,
		Member: "StateChanged",
	}, func(*dbus.Signal) { emitIfChanged() })
	_, err2 := n.bus.subscribeSystem(signalFilter{
		Sender: nmDest,
		Path:   nmPath,
		Iface:  dbusPropsIface,
		Member: "PropertiesChanged",
		Arg0:   nmIface,
	}, func(sig *dbus.Signal) {
		if len(sig.Body) < 2 {
			return
		}
		changed, ok := sig.Body[1].(map[string]dbus.Variant)
		if !ok {
			return
		}
		if _, hasState := changed["State"]; !hasState {
			if _, hasMetered := changed["Metered"]; !hasMetered {
				return
			}
		}
		emitIfChanged()
	})
	if err1 != nil && err2 != nil {
		n.mu.Lock()
		n.watching = false
		n.mu.Unlock()
	}
}

func (n *Network) nmStatus() (driver.NetworkStatus, bool) {
	conn, err := n.bus.System()
	if err != nil {
		return driver.NetworkStatus{}, false
	}
	obj := conn.Object(nmDest, nmPath)
	stateVar, err := obj.GetProperty(nmIface + ".State")
	if err != nil {
		return driver.NetworkStatus{}, false
	}
	state, ok := toUint32(stateVar)
	if !ok {
		return driver.NetworkStatus{}, false
	}
	var metered bool
	if mVar, err := obj.GetProperty(nmIface + ".Metered"); err == nil {
		if m, ok := toUint32(mVar); ok {
			metered = m == nmMeteredYes || m == nmMeteredGuessYes
		}
	}
	return driver.NetworkStatus{
		Online:  state >= nmStateConnectedSite,
		Metered: metered,
	}, true
}

func hasDefaultRoute() bool {
	return checkRouteFile("/proc/net/route", hasDefaultIPv4Route) ||
		checkRouteFile("/proc/net/ipv6_route", hasDefaultIPv6Route)
}

func checkRouteFile(path string, fn func(io.Reader) bool) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	return fn(f)
}

func hasDefaultIPv4Route(r io.Reader) bool {
	sc := bufio.NewScanner(r)
	sc.Scan() // header
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 8 || fields[0] == "lo" || fields[1] != "00000000" || fields[7] != "00000000" {
			continue
		}
		if flags, err := strconv.ParseUint(fields[3], 16, 32); err == nil && flags&procRouteUp != 0 {
			return true
		}
	}
	return false
}

func hasDefaultIPv6Route(r io.Reader) bool {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		// Dest prefix 0000...0000 with prefix length 00, RTF_UP set, and non-loopback iface.
		if len(fields) < 10 || fields[0] != "00000000000000000000000000000000" || fields[1] != "00" || fields[9] == "lo" {
			continue
		}
		if flags, err := strconv.ParseUint(fields[8], 16, 32); err == nil && flags&procRouteUp != 0 {
			return true
		}
	}
	return false
}
