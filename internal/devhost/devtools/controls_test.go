package devtools

import (
	"slices"
	"testing"

	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

func TestControlsAndVaultTabsRenderCleanly(t *testing.T) {
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true, StateVault: true},
		resp: map[string]any{
			"env":                   EnvState{Dark: true, Scale: 2},
			ctl.CmdAudit + " layout": ctl.AuditLayoutResult{NodeCount: 5},
			ctl.CmdAudit + " idle":   ctl.AuditIdleResult{Idle: true, ActiveChannels: 1},
			ctl.CmdAudit + " parity": ctl.AuditParityResult{OK: true, Backend: "metal", MaxDelta: 0},
			ctl.CmdWarnings:          ctl.DevWarningsResult{Total: 1, Warnings: []ctl.DevDiagnostic{{Code: "perf", Message: "sample warning"}}},
			ctl.CmdInput + " --limit=32": ctl.ExplainInputResult{
				Events: []ctl.InputEventRecord{{Seq: 4, Kind: "key_down", Outcome: "handled", Key: "Tab"}},
			},
			ctl.CmdVault + " list": map[string]any{"keys": []string{"counter", "route"}, "total_bytes": 64},
		},
	}

	st := NewStore(cli)
	sr, err := rt.NewOffscreenRenderer("software", 960, 640, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 960, 640, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.ViewOptions{}).(*ui.View)
	defer view.Detach()

	st.ActiveTab.Set(TabControls)
	if err := st.RefreshForTabSync(TabControls); err != nil {
		t.Fatalf("RefreshForTabSync(TabControls): %v", err)
	}
	renderTestViewPass(t, view, "tab-controls")

	st.ActiveTab.Set(TabVault)
	if err := st.RefreshForTabSync(TabVault); err != nil {
		t.Fatalf("RefreshForTabSync(TabVault): %v", err)
	}
	renderTestViewPass(t, view, "tab-vault")

	st.SetEnvToggle("rtl", true)
	st.SetScaleOverride(1.5)
	st.ClearVault()
	for _, want := range []string{"env rtl on", "env scale 1.50", "vault clear"} {
		if !slices.Contains(cli.cmds, want) {
			t.Fatalf("missing command %q in %v", want, cli.cmds)
		}
	}
}
