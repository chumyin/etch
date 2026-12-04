//go:build windows && (amd64 || arm64)

package windows

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

// TestNetworkStatus checks the reading of the connectivity hint: online
// with a route beyond the computer, as macOS and Linux, and metered as
// Microsoft's guidance says.
func TestNetworkStatus(t *testing.T) {
	const (
		unknown, none, local, internet, portal, hidden = 0, 1, 2, 3, 4, 5
		unrestricted, fixed, variable                  = 1, 2, 3
	)
	for _, tt := range []struct {
		hint nlNetworkConnectivityHint
		want driver.NetworkStatus
	}{
		{nlNetworkConnectivityHint{Level: none}, driver.NetworkStatus{}},
		{nlNetworkConnectivityHint{Level: hidden}, driver.NetworkStatus{}},
		{nlNetworkConnectivityHint{Level: unknown}, driver.NetworkStatus{Online: true}},
		{nlNetworkConnectivityHint{Level: local, Cost: unrestricted}, driver.NetworkStatus{Online: true}},
		{nlNetworkConnectivityHint{Level: portal, Cost: unrestricted}, driver.NetworkStatus{Online: true}},
		{nlNetworkConnectivityHint{Level: internet, Cost: unrestricted}, driver.NetworkStatus{Online: true}},
		{nlNetworkConnectivityHint{Level: internet, Cost: fixed}, driver.NetworkStatus{Online: true, Metered: true}},
		{nlNetworkConnectivityHint{Level: internet, Cost: variable}, driver.NetworkStatus{Online: true, Metered: true}},
		{nlNetworkConnectivityHint{Level: internet, Cost: unrestricted, Roaming: 1}, driver.NetworkStatus{Online: true, Metered: true}},
		{nlNetworkConnectivityHint{Level: internet, Cost: unrestricted, OverLimit: 1}, driver.NetworkStatus{Online: true, Metered: true}},
		{nlNetworkConnectivityHint{Level: internet, Cost: unrestricted, ApproachingLimit: 1}, driver.NetworkStatus{Online: true, Metered: true}},
	} {
		if got := networkStatus(tt.hint); got != tt.want {
			t.Errorf("networkStatus(%+v) = %+v, want %+v", tt.hint, got, tt.want)
		}
	}
}
