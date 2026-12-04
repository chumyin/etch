//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bufio"
	"os"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/driver"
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
)

// Network implements driver.Network via NetworkManager on the system bus,
// falling back to /proc/net/route when NetworkManager is unavailable.
type Network struct {
	bus       *Bus
	onChanged func(driver.NetworkStatus)

	mu       sync.Mutex
	watching bool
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
	n.mu.Lock()
	if n.watching {
		n.mu.Unlock()
		return
	}
	n.watching = true
	n.mu.Unlock()

	notify := func(*dbus.Signal) {
		if n.onChanged != nil {
			n.onChanged(n.Status())
		}
	}
	_, _ = n.bus.subscribeSystem(signalFilter{
		Path:   nmPath,
		Iface:  nmIface,
		Member: "StateChanged",
	}, notify)
	_, _ = n.bus.subscribeSystem(signalFilter{
		Path:   nmPath,
		Iface:  "org.freedesktop.DBus.Properties",
		Member: "PropertiesChanged",
		Arg0:   nmIface,
	}, notify)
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
	if f, err := os.Open("/proc/net/route"); err == nil {
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		sc.Scan() // header
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) >= 4 && fields[1] == "00000000" {
				return true
			}
		}
	}
	if f, err := os.Open("/proc/net/ipv6_route"); err == nil {
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			// Dest prefix 0000...0000 with prefix length 00 and non-loopback iface.
			if len(fields) >= 10 && fields[0] == "00000000000000000000000000000000" && fields[1] == "00" && fields[9] != "lo" {
				return true
			}
		}
	}
	return false
}
