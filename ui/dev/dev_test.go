package dev_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/dev"
	"github.com/ekesti/etch/ui/uitest"
)

func writeDevStateJSON(t *testing.T, dir string, state map[string]any) string {
	t.Helper()
	path := filepath.Join(dir, "ui_dev_state.json")
	b, err := json.Marshal(map[string]any{"state": state})
	if err != nil {
		t.Fatalf("marshal ui dev state: %v", err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatalf("write ui dev state: %v", err)
	}
	return path
}

func TestDevInactiveNoOpAndUseState(t *testing.T) {
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_PROBE_ADDR", "")
	t.Setenv("ETCH_DEV_STATE", "")
	t.Setenv("ETCH_DEV_HOST", "")

	unreg := dev.Color("unused", ui.NewState(ui.RGBA(0, 0, 0, 1)))
	unreg()

	var scopedState *ui.State[int]
	tvScoped, err := uitest.NewTestView(func(c *ui.Ctx) {
		scopedState = dev.UseState(c, "inactive.count", 42)
		dev.Persist("inactive.direct", scopedState)()
	}, uitest.TestViewOptions{Width: 100, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView scoped inactive: %v", err)
	}
	tvScoped.StepFrame(0)
	tvScoped.Close()
	if scopedState == nil || scopedState.Peek() != 42 {
		t.Fatalf("expected dev.UseState inactive initial 42, got %v", scopedState)
	}
}

func TestDevTokensAndCtl(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv failed: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	accent := ui.NewState(ui.RGBA(0.1, 0.2, 0.3, 1))
	opacity := ui.NewState(float32(0.8))
	unregC := dev.Color("accent", accent)
	defer unregC()
	unregF := dev.Float("card.opacity", opacity)
	defer unregF()

	builds := 0
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Col(c).Gap(8).Body(func() {
			ui.Box(c).Size(ui.Px(120), ui.Px(40)).
				Bg(ui.StateColor(c, accent)).
				BindOpacity(ui.StateFloat(c, opacity)).
				Access(ui.Access{TestID: "hero-card", Label: "Hero Card"}).
				Body(func() {
					ui.Text(c, "Etch", text.Style{Size: 14})
				})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if builds != 1 {
		t.Fatalf("expected 1 initial build, got %d", builds)
	}

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer cl.Close()

	resp, err := cl.Command(`token set accent #ff8800`)
	if err != nil || !resp.OK {
		t.Fatalf("token set failed: err=%v resp=%+v", err, resp)
	}
	gotColor := accent.Peek()
	if gotColor.R < 0.99 || gotColor.G < 0.50 || gotColor.G > 0.56 || gotColor.B > 0.01 {
		t.Fatalf("unexpected color after token set: %+v", gotColor)
	}

	resp, err = cl.Command(`token apply {"accent": "#224466", "card.opacity": 0.5}`)
	if err != nil || !resp.OK {
		t.Fatalf("token apply failed: err=%v resp=%+v", err, resp)
	}
	if opacity.Peek() != 0.5 {
		t.Fatalf("expected card.opacity=0.5, got %v", opacity.Peek())
	}

	tv.StepFrame(16 * time.Millisecond)
	if builds != 1 {
		t.Fatalf("token color/opacity hot-patch should not rebuild root scope (builds=%d)", builds)
	}
}

func TestPersistAndSchemaMismatchIsolation(t *testing.T) {
	etch.ClearReloadState()
	t.Cleanup(etch.ClearReloadState)

	type goodSchema struct {
		Route string `json:"route"`
		Page  int    `json:"page"`
	}
	type brokenSchema struct {
		Count int `json:"count"`
	}

	tmp := t.TempDir()
	stateFile := writeDevStateJSON(t, tmp, map[string]any{
		"ui.state.good":   goodSchema{Route: "/invoices", Page: 3},
		"ui.state.broken": map[string]any{"count": "not-an-int"},
	})
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", stateFile)

	good := ui.NewState(goodSchema{Route: "/", Page: 1})
	broken := ui.NewState(brokenSchema{Count: 7})

	u1 := dev.Persist("good", good)
	defer u1()
	u2 := dev.Persist("broken", broken)
	defer u2()

	if g := good.Peek(); g.Route != "/invoices" || g.Page != 3 {
		t.Fatalf("expected good schema restored to {/invoices 3}, got %+v", g)
	}
	if b := broken.Peek(); b.Count != 7 {
		t.Fatalf("expected broken schema to retain initial Count=7 safely, got %+v", b)
	}
}

func TestUseStateLazySubSceneAndUnmountCleanup(t *testing.T) {
	etch.ClearReloadState()
	t.Cleanup(etch.ClearReloadState)

	tmp := t.TempDir()
	stateFile := writeDevStateJSON(t, tmp, map[string]any{
		"ui.state.tabB.query": "active-customers",
	})
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", stateFile)

	showTabB := ui.NewState(false)
	var tabBState *ui.State[string]
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		if showTabB.Get(c) {
			ui.Scope(c, func(c *ui.Ctx) {
				tabBState = dev.UseState(c, "tabB.query", "default-query")
				ui.Text(c, tabBState.Get(c), text.Style{Size: 13})
			})
		}
	}, uitest.TestViewOptions{Width: 200, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Frame 1: Tab B not mounted yet.
	tv.StepFrame(0)
	if tabBState != nil {
		t.Fatal("expected Tab B unmounted on frame 1")
	}

	// Frame 2: Switch to Tab B -> lazy dev.UseState claims saved value.
	showTabB.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if tabBState == nil || tabBState.Peek() != "active-customers" {
		t.Fatalf("expected Tab B lazy restore = %q, got %v", "active-customers", tabBState)
	}

	// Unmount Tab B -> Dispose() must unregister hook; remount must start clean at default.
	showTabB.Set(false)
	tv.StepFrame(32 * time.Millisecond)
	showTabB.Set(true)
	tv.StepFrame(48 * time.Millisecond)
	if tabBState.Peek() != "default-query" {
		t.Fatalf("expected fresh mount after unmount cleanup to use default, got %q", tabBState.Peek())
	}
}

func BenchmarkPersistDevInactive(b *testing.B) {
	b.Setenv("ETCH_DEV", "")
	b.Setenv("ETCH_DEV_CTL", "")
	b.Setenv("ETCH_DEV_STATE", "")
	b.Setenv("ETCH_DEV_HOST", "")
	st := ui.NewState(123)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		unsub := dev.Persist("bench.key", st)
		unsub()
	}
}
