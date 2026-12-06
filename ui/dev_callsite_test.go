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
		ui.Col(c.KeyStr("root")).Body(func() {
			targetKey = ui.Box(c.KeyStr("box1")).Size(ui.Px(40), ui.Px(20)).Key()
			if showExtra.Get(c) {
				ui.Box(c.KeyStr("box2")).Size(ui.Px(40), ui.Px(20)).
					AccessLabel(0, "extra-callsite")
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

	// Enable callsites and trigger a node build -> accurate file:line recorded.
	tv.View.Dev().SetCallsites(true)
	if !tv.View.Dev().CallsitesEnabled() {
		t.Fatal("expected CallsitesEnabled() == true")
	}
	showExtra.Set(true)
	tv.StepFrame(0)

	var foundExtra *ui.DevNodeInfo
	snap := tv.View.Dev().TreeSnapshot()
	for i := range snap {
		if snap[i].Label == "extra-callsite" {
			foundExtra = &snap[i]
		}
		_ = targetKey
	}
	if foundExtra == nil || !strings.Contains(foundExtra.Callsite, "dev_callsite_test.go:") {
		t.Fatalf("expected extra-callsite Callsite referencing dev_callsite_test.go, got %+v", foundExtra)
	}

	// Disable callsites -> clears recorded map and stops capturing.
	tv.View.Dev().SetCallsites(false)
	for _, nd := range tv.View.Dev().TreeSnapshot() {
		if nd.Callsite != "" {
			t.Fatalf("expected Callsite cleared after disable, got %+v", nd)
		}
	}
}
