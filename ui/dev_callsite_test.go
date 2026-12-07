package ui_test

import (
	"strings"
	"testing"

	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestDevCallsiteAttributionZeroDefaultAndOptIn(t *testing.T) {
	t.Parallel()
	var targetKey ui.NodeKey
	showExtra := ui.NewState(false)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			targetKey = ui.Box(c).Size(ui.Px(40), ui.Px(20)).Key()
			if showExtra.Get(c) {
				ui.Key(c, "extra", func() {
					ui.Box(c).Size(ui.Px(40), ui.Px(20)).
						Access(ui.Access{Label: "extra-callsite"})
				})
			}
		})
	}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Default: callsites disabled (zero allocation / callstack overhead).
	if tv.View.Dev().CallsitesEnabled() {
		t.Fatal("expected CallsitesEnabled() == false by default")
	}
	for _, nd := range tv.View.Dev().TreeSnapshot() {
		if nd.Callsite != "" {
			t.Fatalf("unexpected Callsite populated while disabled: %+v", nd)
		}
	}

	// Enable callsites without changing app state -> already-mounted box1 AND newly mounted box2 get callsites.
	tv.View.Dev().SetCallsites(true)
	if !tv.View.Dev().CallsitesEnabled() {
		t.Fatal("expected CallsitesEnabled() == true")
	}
	tv.StepFrame(0)
	var foundExisting *ui.DevNodeInfo
	for i := range tv.View.Dev().TreeSnapshot() {
		nd := tv.View.Dev().TreeSnapshot()[i]
		if ui.NodeKey(nd.Key) == targetKey {
			foundExisting = &nd
			break
		}
	}
	if foundExisting == nil || !strings.Contains(foundExisting.Callsite, "dev_callsite_test.go:") {
		t.Fatalf("expected already-mounted box1 Callsite referencing dev_callsite_test.go, got %+v", foundExisting)
	}

	showExtra.Set(true)
	tv.StepFrame(0)

	var foundExtra *ui.DevNodeInfo
	snap := tv.View.Dev().TreeSnapshot()
	for i := range snap {
		if snap[i].Label == "extra-callsite" {
			foundExtra = &snap[i]
		}
	}
	if foundExtra == nil || !strings.Contains(foundExtra.Callsite, "dev_callsite_test.go:") {
		t.Fatalf("expected extra-callsite Callsite referencing dev_callsite_test.go, got %+v", foundExtra)
	}

	// Concurrent SetCallsites/CallsitesEnabled toggles across goroutines while building/unmounting under -race.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 40 {
			tv.View.Dev().SetCallsites(i%2 == 0)
			_ = tv.View.Dev().CallsitesEnabled()
		}
	}()
	for range 10 {
		showExtra.Set(false)
		tv.StepFrame(0)
		showExtra.Set(true)
		tv.StepFrame(0)
	}
	<-done

	tv.View.Dev().SetCallsites(true)
	tv.StepFrame(0)
	var afterToggle *ui.DevNodeInfo
	for _, nd := range tv.View.Dev().TreeSnapshot() {
		if nd.Label == "extra-callsite" {
			n := nd
			afterToggle = &n
			break
		}
	}
	if afterToggle == nil || !strings.Contains(afterToggle.Callsite, "dev_callsite_test.go:") {
		t.Fatalf("expected extra-callsite Callsite after re-enable, got %+v", afterToggle)
	}

	// Disable callsites -> clears recorded map and stops capturing.
	tv.View.Dev().SetCallsites(false)
	for _, nd := range tv.View.Dev().TreeSnapshot() {
		if nd.Callsite != "" {
			t.Fatalf("expected Callsite cleared after disable, got %+v", nd)
		}
	}
}
