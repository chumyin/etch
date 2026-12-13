package devtools

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestCrossPlatformShortcutMatchingAndLabels(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		if !IsDevToolsToggleKey(goos, input.KeyF12, 0) {
			t.Fatalf("%s: F12 should toggle DevTools", goos)
		}
		if IsDevToolsToggleKey(goos, input.KeyF12, input.ModCtrl) {
			t.Fatalf("%s: Ctrl+F12 should not toggle DevTools", goos)
		}
		if !IsDevToolsToggleKey(goos, input.KeyI, input.ModCtrl|input.ModShift) {
			t.Fatalf("%s: Ctrl+Shift+I should toggle DevTools", goos)
		}
		if IsDevToolsToggleKey(goos, input.KeyI, input.ModSuper|input.ModAlt) {
			t.Fatalf("%s: Cmd+Opt+I must not trigger on non-darwin", goos)
		}
		if !IsInspectorToggleKey(goos, input.KeyC, input.ModCtrl|input.ModShift) {
			t.Fatalf("%s: Ctrl+Shift+C should toggle inspector", goos)
		}
		if IsInspectorToggleKey(goos, input.KeyC, input.ModSuper|input.ModShift) {
			t.Fatalf("%s: ModSuper+Shift+C must not trigger on non-darwin", goos)
		}
		if got := PlatformPrimaryModLabel(goos); got != "Ctrl" {
			t.Fatalf("%s: PlatformPrimaryModLabel = %q, want Ctrl", goos, got)
		}
		if got := CopyShortcutLabel(goos); got != "Ctrl+C" {
			t.Fatalf("%s: CopyShortcutLabel = %q, want Ctrl+C", goos, got)
		}
		if got := DevToolsToggleShortcutLabel(goos); got != "Ctrl+Shift+I" {
			t.Fatalf("%s: DevToolsToggleShortcutLabel = %q, want Ctrl+Shift+I", goos, got)
		}
		if got := DevToolsToggleKeyShortcuts(goos); got != "Ctrl+Shift+I F12" {
			t.Fatalf("%s: DevToolsToggleKeyShortcuts = %q", goos, got)
		}
		if got := InspectorShortcutLabel(goos); got != "Ctrl+Shift+C" {
			t.Fatalf("%s: InspectorShortcutLabel = %q", goos, got)
		}
	}

	if !IsDevToolsToggleKey("darwin", input.KeyF12, 0) {
		t.Fatal("darwin: F12 should toggle DevTools")
	}
	if !IsDevToolsToggleKey("darwin", input.KeyI, input.ModSuper|input.ModAlt) {
		t.Fatal("darwin: Cmd+Opt+I should toggle DevTools")
	}
	if IsDevToolsToggleKey("darwin", input.KeyI, input.ModCtrl|input.ModShift) {
		t.Fatal("darwin: Ctrl+Shift+I should not match darwin DevTools toggle")
	}
	if !IsInspectorToggleKey("darwin", input.KeyC, input.ModSuper|input.ModShift) {
		t.Fatal("darwin: Cmd+Shift+C should toggle inspector")
	}
	if got := CopyShortcutLabel("darwin"); got != "Cmd+C" {
		t.Fatalf("darwin: CopyShortcutLabel = %q, want Cmd+C", got)
	}
	if got := DevToolsToggleShortcutLabel("darwin"); got != "Cmd+Opt+I" {
		t.Fatalf("darwin: DevToolsToggleShortcutLabel = %q, want Cmd+Opt+I", got)
	}

	for _, s := range []string{
		DevToolsToggleKeyShortcuts("windows"),
		DevToolsToggleKeyShortcuts("linux"),
		CopyShortcutLabel("windows"),
		CopyShortcutLabel("linux"),
		InspectorShortcutLabel("windows"),
		InspectorShortcutLabel("linux"),
		RefreshShortcutKeyShortcuts("windows"),
		RefreshShortcutKeyShortcuts("linux"),
	} {
		if strings.ContainsAny(s, "⌘⌥⇧⌫") {
			t.Fatalf("non-macOS shortcut label contains macOS glyph: %q", s)
		}
	}
}

func TestFormatBackendDisplayNameAndXrayRendering(t *testing.T) {
	cases := map[string]string{
		"":         "Auto",
		"auto":     "Auto",
		"metal":    "Metal",
		"d3d12":    "D3D12",
		"vulkan":   "Vulkan",
		"vk":       "Vulkan",
		"software": "Software",
		"sw":       "Software",
	}
	for in, want := range cases {
		if got := FormatBackendDisplayName(in); got != want {
			t.Fatalf("FormatBackendDisplayName(%q) = %q, want %q", in, got, want)
		}
	}

	for _, backend := range []string{"d3d12", "vulkan", "metal", "software"} {
		cli := &mockDevClient{
			caps: ctl.Capabilities{LiveHost: true},
			resp: map[string]any{
				ctl.CmdXray: ctl.XrayBundle{
					Backend:  backend,
					Surfaces: 1,
					CullMode: "cpu",
					RDGMode:  "imr_l2_scratch",
				},
				ctl.CmdAudit + " parity": ctl.AuditParityResult{
					OK:      true,
					Backend: backend,
				},
			},
		}
		st := NewStore(cli)
		st.ActiveTab.Set(TabPerf)
		st.PerfSubView.Set("xray")
		_ = st.RefreshForTabSync(TabPerf)

		sr, err := rt.NewOffscreenRenderer("software", 960, 640, 1)
		if err != nil {
			t.Fatalf("NewOffscreenRenderer: %v", err)
		}
		view := uibridge.NewHeadlessView(sr, 960, 640, 1, func(c *ui.Ctx) {
			RenderView(c, st)
		}, ui.ViewOptions{}).(*ui.View)

		renderTestViewPass(t, view, "backend-"+backend)
		wantText := FormatBackendDisplayName(backend)
		found := false
		for _, n := range view.Dev().TreeSnapshot() {
			if n.Text == wantText {
				found = true
				break
			}
		}
		view.Detach()
		sr.Destroy()
		if !found {
			t.Fatalf("expected X-Ray view to display backend %q", wantText)
		}
	}
}

func TestWorkbenchShortcutsCloseInspectorAndRefresh(t *testing.T) {
	st, _ := newRichParityStore()
	mountReq := make(chan ctl.MountConfig, 4)
	st.Mount.Set(ctl.MountConfig{Mode: ctl.MountDetachedWindow, Open: true, Width: 800, Height: 600})
	st.OnMountRequest = func(cfg ctl.MountConfig) {
		mountReq <- cfg
	}
	var pickToggles []bool
	st.OnPickToggle = func(on bool) {
		pickToggles = append(pickToggles, on)
	}

	sr, err := rt.NewOffscreenRenderer("software", 800, 560, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 800, 560, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.ViewOptions{}).(*ui.View)
	defer view.Detach()

	renderTestViewPass(t, view, "shortcuts-init")

	// Inspector shortcut toggles PickerActive.
	uibridge.DispatchEvent(view, driver.SurfaceEvent{
		Kind:      driver.KeyPressed,
		Key:       input.KeyC,
		Mods:      input.ModPrimary | input.ModShift,
		Timestamp: 32 * time.Millisecond,
	})
	if len(pickToggles) != 1 || !pickToggles[0] || !st.PickerActive.Peek() {
		t.Fatalf("expected ModPrimary+Shift+C to activate picker, got toggles=%v active=%v", pickToggles, st.PickerActive.Peek())
	}

	// F12 closes DevTools via OnMountRequest(Open=false).
	uibridge.DispatchEvent(view, driver.SurfaceEvent{
		Kind:      driver.KeyPressed,
		Key:       input.KeyF12,
		Timestamp: 48 * time.Millisecond,
	})
	select {
	case cfg := <-mountReq:
		if cfg.Open {
			t.Fatalf("expected F12 to close DevTools (Open=false), got %+v", cfg)
		}
	default:
		t.Fatal("expected F12 to invoke OnMountRequest")
	}

	// Re-open and test platform close chord (Cmd+Opt+I on darwin, Ctrl+Shift+I on Win/Linux).
	st.Mount.Set(ctl.MountConfig{Mode: ctl.MountDetachedWindow, Open: true, Width: 800, Height: 600})
	toggleMods := input.ModCtrl | input.ModShift
	if runtime.GOOS == "darwin" {
		toggleMods = input.ModSuper | input.ModAlt
	}
	uibridge.DispatchEvent(view, driver.SurfaceEvent{
		Kind:      driver.KeyPressed,
		Key:       input.KeyI,
		Mods:      toggleMods,
		Timestamp: 64 * time.Millisecond,
	})
	select {
	case cfg := <-mountReq:
		if cfg.Open {
			t.Fatalf("expected DevTools toggle chord to close DevTools (Open=false), got %+v", cfg)
		}
	default:
		t.Fatal("expected DevTools toggle chord to invoke OnMountRequest")
	}

	// Verify Close & Inspect buttons publish platform KeyShortcuts via accessibility tree.
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 800, Height: 560, Backend: "software"})
	if err != nil {
		t.Fatalf("uitest.NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tree := tv.AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree")
	}
	shortcutsByTestID := make(map[string]string, len(tree.Nodes))
	for _, n := range tree.Nodes {
		if n.TestID != "" {
			shortcutsByTestID[n.TestID] = n.KeyShortcuts
		}
	}
	if got := shortcutsByTestID["devtools-close"]; got != DevToolsToggleKeyShortcuts(runtime.GOOS) {
		t.Fatalf("devtools-close KeyShortcuts = %q, want %q", got, DevToolsToggleKeyShortcuts(runtime.GOOS))
	}
	if got := shortcutsByTestID["devtools-pick-toggle"]; got != InspectorShortcutLabel(runtime.GOOS) {
		t.Fatalf("devtools-pick-toggle KeyShortcuts = %q, want %q", got, InspectorShortcutLabel(runtime.GOOS))
	}
}
