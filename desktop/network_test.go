//go:build !js

package desktop

import (
	"encoding/json/v2"
	"testing"

	"github.com/ekesti/etch/internal/host"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/wait"
)

func TestNetwork(t *testing.T) {
	set := func(online, metered bool) {
		host.OnMain(func() { fb.Online, fb.Metered = online, metered })
	}
	set(true, false)
	defer set(false, false)
	if s := Network.Status(); s != (NetworkStatus{Online: true}) {
		t.Errorf("Status = %+v, want online", s)
	}
	set(true, true)
	if s := Network.Status(); s != (NetworkStatus{Online: true, Metered: true}) {
		t.Errorf("Status = %+v, want online and metered", s)
	}

	var got []NetworkStatus
	mainOK := true
	off := Network.OnChanged(func(s NetworkStatus) {
		got = append(got, s)
		mainOK = mainOK && host.IsMainThread()
	})
	defer off()
	wait.Until(t, "the backend asked to watch the network", func() bool { return host.OnMainValue(func() bool { return fb.WatchingNetwork }) })

	// The status when watching started is the one changes are told from,
	// and a report that changes nothing calls no listener.
	host.OnMain(func() {
		fb.EmitNetwork(platform.NetworkStatus{Online: true, Metered: true})
		fb.EmitNetwork(platform.NetworkStatus{Online: false})
		fb.EmitNetwork(platform.NetworkStatus{Online: false})
		fb.EmitNetwork(platform.NetworkStatus{Online: true})
	})
	want := []NetworkStatus{{}, {Online: true}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("changes = %+v, want %+v", got, want)
	}
	if !mainOK {
		t.Error("OnChanged did not run on the main thread")
	}

	off()
	host.OnMain(func() { fb.EmitNetwork(platform.NetworkStatus{Metered: true}) })
	if len(got) != len(want) {
		t.Errorf("changes after off = %+v, want %+v", got, want)
	}
}

// TestNetworkStatusJSON checks the status's JSON, which pages get through
// an event.
func TestNetworkStatusJSON(t *testing.T) {
	b, err := json.Marshal(NetworkStatus{Online: true, Metered: true})
	if err != nil || string(b) != `{"online":true,"metered":true}` {
		t.Errorf("JSON = %s, %v", b, err)
	}
}
