package uidev_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/internal/devhost/devparam"
	"ekesti.dev/etch/internal/devhost/uidev"
	"ekesti.dev/etch/internal/uibridge"
	"ekesti.dev/etch/ui"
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

	unreg := uidev.Color("unused", ui.NewState(ui.RGBA(0, 0, 0, 1)))
	unreg()

	var scopedState *ui.State[int]
	v := ui.New(func(c *ui.Ctx) {
		scopedState = uidev.UseState(c, "inactive.count", 42)
		uidev.Persist("inactive.direct", scopedState)()
	}, ui.ViewOptions{DisableTasks: true})
	uibridge.RebuildFrame(v)
	v.Detach()
	if scopedState == nil || scopedState.Peek() != 42 {
		t.Fatalf("expected uidev.UseState inactive initial 42, got %v", scopedState)
	}
}

func TestDevTokensAndHotPatch(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_STATE", "")
	t.Setenv("ETCH_DEV_HOST", "")

	accent := ui.NewState(ui.RGBA(0.1, 0.2, 0.3, 1))
	opacity := ui.NewState(float32(0.8))
	unregC := uidev.Color("accent", accent)
	defer unregC()
	unregF := uidev.Float("card.opacity", opacity)
	defer unregF()

	builds := 0
	innerBuilds := 0
	v := ui.New(func(c *ui.Ctx) {
		builds++
		ui.Col(c).Gap(8).Body(func() {
			ui.Scope(c, func(c *ui.Ctx) {
				innerBuilds++
				h := ui.Box(c).Size(ui.Px(120), ui.Px(40)).
					Bg(accent.Get(c)).
					Access(ui.Access{TestID: "hero-card", Label: "Hero Card"}).
					Body(func() {
						ui.Text(c, "Etch", text.Style{Size: 14})
					})
				h.Bind().Opacity(ui.Spring(c, opacity.Get(c), ui.SpringSpec{Instant: true}))
			})
		})
	}, ui.ViewOptions{DisableTasks: true})
	defer v.Detach()
	uibridge.RebuildFrame(v)
	if builds != 1 || innerBuilds != 1 {
		t.Fatalf("expected 1 initial root/inner build, got root=%d inner=%d", builds, innerBuilds)
	}

	accent.Set(ui.Hex(0xff8800))
	opacity.Set(0.5)
	if _, err := uibridge.StepFrame(v, 16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame: %v", err)
	}
	if builds != 1 {
		t.Fatalf("token color/opacity hot-patch should not rebuild root scope (builds=%d)", builds)
	}
	if innerBuilds != 2 {
		t.Fatalf("expected scoped hero-card rebuild on token patch, got innerBuilds=%d", innerBuilds)
	}
}

func TestPersistAndSchemaMismatchIsolation(t *testing.T) {
	devparam.ClearReloadState()
	t.Cleanup(devparam.ClearReloadState)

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

	u1 := uidev.Persist("good", good)
	defer u1()
	u2 := uidev.Persist("broken", broken)
	defer u2()

	if g := good.Peek(); g.Route != "/invoices" || g.Page != 3 {
		t.Fatalf("expected good schema restored to {/invoices 3}, got %+v", g)
	}
	if b := broken.Peek(); b.Count != 7 {
		t.Fatalf("expected broken schema to retain initial Count=7 safely, got %+v", b)
	}
}

func TestUseStateLazySubSceneAndUnmountCleanup(t *testing.T) {
	devparam.ClearReloadState()
	t.Cleanup(devparam.ClearReloadState)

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
	v := ui.New(func(c *ui.Ctx) {
		if showTabB.Get(c) {
			ui.Scope(c, func(c *ui.Ctx) {
				tabBState = uidev.UseState(c, "tabB.query", "default-query")
				ui.Text(c, tabBState.Get(c), text.Style{Size: 13})
			})
		}
	}, ui.ViewOptions{DisableTasks: true})
	defer v.Detach()

	// Frame 1: Tab B not mounted yet.
	uibridge.RebuildFrame(v)
	if tabBState != nil {
		t.Fatal("expected Tab B unmounted on frame 1")
	}

	// Frame 2: Switch to Tab B -> lazy uidev.UseState claims saved value.
	showTabB.Set(true)
	if _, err := uibridge.StepFrame(v, 16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 2: %v", err)
	}
	if tabBState == nil || tabBState.Peek() != "active-customers" {
		t.Fatalf("expected Tab B lazy restore = %q, got %v", "active-customers", tabBState)
	}

	// Unmount Tab B -> Dispose() must unregister hook; remount must start clean at default.
	showTabB.Set(false)
	if _, err := uibridge.StepFrame(v, 16*time.Millisecond, 32*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 3: %v", err)
	}
	showTabB.Set(true)
	if _, err := uibridge.StepFrame(v, 16*time.Millisecond, 48*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 4: %v", err)
	}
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
		unsub := uidev.Persist("bench.key", st)
		unsub()
	}
}
