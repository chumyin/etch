//go:build !js

package desktop

import (
	"testing"
	"time"

	"github.com/ekesti/etch/internal/host"
	"github.com/ekesti/etch/internal/testwait"
)

func TestPower(t *testing.T) {
	var got []string
	record := func(event string) func() { return func() { got = append(got, event) } }
	offs := []func(){
		Power.OnSuspend(record("suspend")),
		Power.OnResume(record("resume")),
		Power.OnLockScreen(record("lock")),
		Power.OnUnlockScreen(record("unlock")),
	}
	defer func() {
		for _, off := range offs {
			off()
		}
	}()
	testwait.Until(t, "the backend asked to watch power events", func() bool { return host.OnMainValue(func() bool { return fb.Watching }) })
	host.OnMain(func() {
		for _, e := range []string{"suspend", "resume", "lock-screen", "unlock-screen", "unknown"} {
			fb.EmitPower(e)
		}
	})
	if want := "suspend resume lock unlock"; join(got) != want {
		t.Errorf("events = %q, want %q", join(got), want)
	}

	release := Power.KeepAwake("testing", true)
	if n := host.OnMainValue(func() int { return fb.Awake }); n != 1 {
		t.Errorf("awake = %d", n)
	}
	release()
	release() // once
	if n := host.OnMainValue(func() int { return fb.Awake }); n != 0 {
		t.Errorf("awake after release = %d", n)
	}

	release = Power.KeepRunning("serving")
	if n := host.OnMainValue(func() int { return fb.Running }); n != 1 {
		t.Errorf("running = %d", n)
	}
	if n := host.OnMainValue(func() int { return fb.Awake }); n != 0 {
		t.Errorf("KeepRunning kept the computer awake (%d)", n)
	}
	release()
	release() // once
	if n := host.OnMainValue(func() int { return fb.Running }); n != 0 {
		t.Errorf("running after release = %d", n)
	}
	if Power.IsOnBattery() || Power.IdleTime() != 42*time.Second {
		t.Error("IsOnBattery or IdleTime")
	}
}

func join(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += " "
		}
		out += x
	}
	return out
}
