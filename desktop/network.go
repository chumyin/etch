//go:build !js

package desktop

import (
	"sync"

	"github.com/ekesti/etch/internal/host"
	"github.com/ekesti/etch/internal/platform"
)

// NetworkModule reports whether the computer is online.
type NetworkModule struct {
	mu       sync.Mutex
	watching bool
	last     NetworkStatus

	onChanged host.Listeners[func(NetworkStatus)]
}

// Network reports whether the computer is online.
var Network = &NetworkModule{}

// NetworkStatus is the state of the computer's network connection.
type NetworkStatus struct {
	Online  bool `json:"online"`
	Metered bool `json:"metered"`
}

// Status returns the computer's current network state.
func (n *NetworkModule) Status() NetworkStatus {
	host.NeedsApp("Network.Status")
	return host.OnMainValue(func() NetworkStatus { return networkStatus(host.Backend().Network().Status()) })
}

// OnChanged is called on the main thread when the computer's network state changes.
func (n *NetworkModule) OnChanged(fn func(status NetworkStatus)) (off func()) {
	off = n.onChanged.Add(fn, false)
	n.mu.Lock()
	start := !n.watching
	n.watching = true
	n.mu.Unlock()
	if start {
		host.WhenReady(func() {
			b := host.Backend().Network()
			b.Watch()
			s := networkStatus(b.Status())
			n.mu.Lock()
			n.last = s
			n.mu.Unlock()
		})
	}
	return off
}

func (n *NetworkModule) changed(status NetworkStatus) {
	n.mu.Lock()
	same := status == n.last
	n.last = status
	n.mu.Unlock()
	if !same {
		host.Fire1(&n.onChanged, status)
	}
}

func networkStatus(s platform.NetworkStatus) NetworkStatus {
	return NetworkStatus{Online: s.Online, Metered: s.Metered}
}

var _ platform.Network
