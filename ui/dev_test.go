package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/devparam"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestUIDevZeroOverheadWhenInactive(t *testing.T) {
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_PROBE_ADDR", "")
	t.Setenv("ETCH_DEV_STATE", "")
	t.Setenv("ETCH_DEV_HOST", "")

	if unsafe.Sizeof(hotNode{}) != 96 {
		t.Fatalf("hotNode size = %d, want 96", unsafe.Sizeof(hotNode{}))
	}

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(100), Px(40)).Bg(RGBA(0.2, 0.3, 0.4, 1)).Body(func() {
			Text(c, "hello", text.Style{Size: 14})
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	if tv.View.dev != nil {
		t.Fatal("expected View.dev == nil when dev mode / ctl is inactive")
	}
	tv.StepFrame(0)
	tv.StepFrame(16 * time.Millisecond)

	unreg := DevColor("unused", NewState(RGBA(0, 0, 0, 1)))
	unreg()

	var scopedState *State[int]
	var tvScopedErr error
	tvScoped, tvScopedErr := NewTestView(func(c *Ctx) {
		scopedState = UseDevState(c, "inactive.count", 42)
		PersistDev("inactive.direct", scopedState)()
	}, TestViewOptions{Width: 100, Height: 60, Scale: 1, Backend: "software"})
	if tvScopedErr != nil {
		t.Fatalf("NewTestView scoped inactive: %v", tvScopedErr)
	}
	tvScoped.StepFrame(0)
	tvScoped.Close()
	if scopedState == nil || scopedState.Peek() != 42 {
		t.Fatalf("expected UseDevState inactive initial 42, got %v", scopedState)
	}

	st := NewState(RGBA(0.2, 0.4, 0.6, 1))
	allocs := testing.AllocsPerRun(20, func() {
		st.Set(RGBA(0.2, 0.4, 0.6, 1)) // equal no-op
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on no-op State.Set, got %v", allocs)
	}

	frameAllocs := testing.AllocsPerRun(20, func() {
		tv.StepFrame(32 * time.Millisecond)
	})
	if frameAllocs != 0 {
		t.Fatalf("expected 0 allocs on steady StepFrame when dev mode inactive, got %v", frameAllocs)
	}
}

func TestUIDevInspectorPickTokensAndCtl(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv failed: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	accent := NewState(RGBA(0.1, 0.2, 0.3, 1))
	opacity := NewState(float32(0.8))
	unregC := DevColor("accent", accent)
	defer unregC()
	unregF := DevFloat("card.opacity", opacity)
	defer unregF()

	builds := 0
	tv, err := NewTestView(func(c *Ctx) {
		builds++
		c.KeyStr("root")
		Col(c).Gap(8).Body(func() {
			c.KeyStr("card")
			Box(c).Size(Px(120), Px(40)).
				Bg(StateColor(c, accent)).
				Opacity(StateFloat(c, opacity)).
				Access(Access{TestID: "hero-card", Label: "Hero Card"}).
				Body(func() {
					Text(c, "Etch", text.Style{Size: 14})
				})
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if builds != 1 {
		t.Fatalf("expected 1 initial build, got %d", builds)
	}

	// Verify tree snapshot + TestID + Label.
	snap := tv.View.Dev().TreeSnapshot()
	foundHero := false
	for _, n := range snap {
		if n.TestID == "hero-card" {
			foundHero = true
			if n.Bounds.W != 120 || n.Bounds.H != 40 || n.Label != "Hero Card" {
				t.Fatalf("unexpected hero-card bounds/label: %+v", n)
			}
		}
	}
	if !foundHero {
		t.Fatalf("hero-card missing in DevTreeSnapshot: %+v", snap)
	}

	// Pick inside hero card.
	hits := tv.View.Dev().Pick(50, 20)
	if len(hits) == 0 || (hits[0].Kind != "Text" && hits[0].TestID != "hero-card") {
		t.Fatalf("DevPick(50, 20) returned unexpected hits: %+v", hits)
	}
	tv.View.Dev().ClearHighlight()

	// Exercise ctl tree, pick, highlight, token apply with 0 rebuilds for color token!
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
		t.Fatalf("token color/gap hot-patch should not rebuild root scope (builds=%d)", builds)
	}

	// Verify ctl `tree` command returns JSON nodes.
	resp, err = cl.Command("tree")
	if err != nil || !resp.OK {
		t.Fatalf("ctl tree failed: err=%v resp=%+v", err, resp)
	}
	var ctlTree []DevNodeInfo
	if err := json.Unmarshal(resp.Data, &ctlTree); err != nil || len(ctlTree) == 0 {
		t.Fatalf("unmarshal ctl tree failed: err=%v len=%d", err, len(ctlTree))
	}
}

func TestUIDevScrollAndFocusHandover(t *testing.T) {
	etch.ClearReloadState()
	t.Cleanup(etch.ClearReloadState)
	devViewSeq.Store(0)
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "ui_reload.json")

	// Simulate instance #1 capturing scroll + focus into stateFile.
	scState1 := NewScrollState()
	buildTree := func(sc *ScrollState) func(*Ctx) {
		return func(c *Ctx) {
			Key(c, "scroll-root", func() {
				Col(c).ScrollState(sc, ScrollOpts{Axes: ScrollVertical}).Size(Px(200), Px(100)).Body(func() {
					Key(c, "btn-1", func() {
						Box(c).Size(Px(180), Px(120)).Focusable()
					})
					Key(c, "btn-2", func() {
						Box(c).Size(Px(180), Px(120)).Focusable()
					})
				})
			})
		}
	}

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_STATE", "")

	tv1, err := NewTestView(buildTree(scState1), TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #1: %v", err)
	}
	tv1.StepFrame(0)
	scState1.ScrollTo(0, 75)
	tv1.StepFrame(16 * time.Millisecond)
	var btn2Key NodeKey
	for i := 1; i < len(tv1.View.nodes); i++ {
		if tv1.View.nodes[i].flags&nodeFlagExplicitKey != 0 && tv1.View.nodes[i].isAlive() {
			k := tv1.View.nodes[i].key
			if tv1.View.isNodeFocusable(NodeID(i)) {
				btn2Key = k
			}
		}
	}
	tv1.View.Focus(btn2Key, FocusOpts{Quiet: true, PreventScroll: true})
	snap1 := tv1.View.captureDevViewSnapshot()
	tv1.Close()

	if len(snap1.Scrolls) != 1 || snap1.Scrolls[0].Y != 75 || snap1.FocusedKey == 0 {
		t.Fatalf("unexpected captured ui dev snapshot: %+v", snap1)
	}

	viewPayload, err := json.Marshal(snap1)
	if err != nil {
		t.Fatalf("marshal ui view snapshot: %v", err)
	}
	envelope, _ := json.Marshal(map[string]any{
		"state": map[string]json.RawMessage{
			"ui.view.1": viewPayload,
		},
	})
	if err := os.WriteFile(stateFile, envelope, 0o600); err != nil {
		t.Fatalf("write stateFile: %v", err)
	}

	// Simulate fresh View #2 starting with ETCH_DEV_STATE restoring scroll & focus.
	t.Setenv("ETCH_DEV_STATE", stateFile)
	devViewSeq.Store(0)
	scState2 := NewScrollState()
	tv2, err := NewTestView(buildTree(scState2), TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView #2: %v", err)
	}
	defer tv2.Close()
	if tv2.View.dev == nil {
		t.Fatal("expected View.dev != nil under ETCH_DEV=1")
	}
	if !tv2.View.dev.hasPendingRestore {
		t.Fatal("expected attachDev to load ui.view.1 pendingRestore automatically from ETCH_DEV_STATE")
	}
	tv2.StepFrame(0)
	_, sy := scState2.Offset()
	if sy != 75 {
		t.Fatalf("restored scroll Y = %.1f, want 75", sy)
	}
	if fk, ok := tv2.View.FocusedKey(); !ok || uint64(fk) != snap1.FocusedKey {
		t.Fatalf("restored focus = (%d, %v), want (%d, true)", fk, ok, snap1.FocusedKey)
	}
	if tv2.View.dev.hasPendingRestore {
		t.Fatal("expected hasPendingRestore cleared once scroll + focus claimed")
	}
}

func writeUIDevStateJSON(t *testing.T, dir string, state map[string]any) string {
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

func TestUIPersistDevAndSchemaMismatchIsolation(t *testing.T) {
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
	stateFile := writeUIDevStateJSON(t, tmp, map[string]any{
		"ui.state.good":   goodSchema{Route: "/invoices", Page: 3},
		"ui.state.broken": map[string]any{"count": "not-an-int"},
	})
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", stateFile)

	good := NewState(goodSchema{Route: "/", Page: 1})
	broken := NewState(brokenSchema{Count: 7})

	u1 := PersistDev("good", good)
	defer u1()
	u2 := PersistDev("broken", broken)
	defer u2()

	if g := good.Peek(); g.Route != "/invoices" || g.Page != 3 {
		t.Fatalf("expected good schema restored to {/invoices 3}, got %+v", g)
	}
	if b := broken.Peek(); b.Count != 7 {
		t.Fatalf("expected broken schema to retain initial Count=7 safely, got %+v", b)
	}
}

func TestUIUseDevStateLazySubSceneAndUnmountCleanup(t *testing.T) {
	etch.ClearReloadState()
	t.Cleanup(etch.ClearReloadState)

	tmp := t.TempDir()
	stateFile := writeUIDevStateJSON(t, tmp, map[string]any{
		"ui.state.tabB.query": "active-customers",
	})
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", stateFile)

	showTabB := NewState(false)
	var tabBState *State[string]
	tv, err := NewTestView(func(c *Ctx) {
		if showTabB.Get(c) {
			ScopeWhen(c, true, func(c *Ctx) {
				tabBState = UseDevState(c, "tabB.query", "default-query")
				Text(c, tabBState.Get(c), text.Style{Size: 13})
			})
		}
	}, TestViewOptions{Width: 200, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Frame 1: Tab B not mounted yet.
	tv.StepFrame(0)
	if tabBState != nil {
		t.Fatal("expected Tab B unmounted on frame 1")
	}

	// Frame 2: Switch to Tab B -> lazy UseDevState claims saved value.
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

func TestUIMultiPassScrollAndFocusRestoreForLazySubScene(t *testing.T) {
	etch.ClearReloadState()
	t.Cleanup(etch.ClearReloadState)
	devViewSeq.Store(0)

	origNow := devViewNowFn
	now := time.Unix(1700000100, 0)
	devViewNowFn = func() time.Time { return now }
	t.Cleanup(func() { devViewNowFn = origNow })

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", "")

	scState := NewScrollState()
	showSub := NewState(false)
	itemsLoaded := NewState(false)
	tick := NewState(0)
	var scrollKey, btnKey NodeKey

	buildFn := func(c *Ctx) {
		_ = tick.Get(c)
		Col(c).Size(Px(200), Px(100)).Body(func() {
			sub := showSub.Get(c)
			loaded := itemsLoaded.Get(c)
			if sub {
				sh := Col(c.KeyStr("sub-scroll")).ScrollState(scState, ScrollOpts{Axes: ScrollVertical}).Size(Px(200), Px(100))
				scrollKey = sh.Key()
				sh.Body(func() {
					bh := Box(c.KeyStr("sub-btn")).Size(Px(180), Px(80)).Focusable()
					btnKey = bh.Key()
					if loaded {
						c.KeyStr("sub-item-2")
						Box(c).Size(Px(180), Px(160))
					}
				})
			}
		})
	}

	// Derive exact NodeKeys with sub-scene visible.
	showSub.Set(true)
	tvKeys, err := NewTestView(buildFn, TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView keys: %v", err)
	}
	tvKeys.StepFrame(0)
	tvKeys.Close()
	if scrollKey == 0 || btnKey == 0 {
		t.Fatalf("failed to resolve scrollKey=%d btnKey=%d", scrollKey, btnKey)
	}

	// Now simulate restarted View starting on root (sub-scene hidden).
	showSub.Set(false)
	itemsLoaded.Set(false)
	tv, err := NewTestView(buildFn, TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView restart: %v", err)
	}
	defer tv.Close()

	tv.View.dev.pendingRestore = devViewSnapshot{
		Scrolls: []devScrollEntry{
			{Key: uint64(scrollKey), X: 0, Y: 75},
			{Key: 999999999, X: 0, Y: 50}, // deleted container must expire eventually
		},
		FocusedKey:   uint64(btnKey),
		FocusVisible: true,
	}
	tv.View.dev.restoreDeadline = now.Add(devViewRestoreWindow)
	tv.View.dev.hasPendingRestore = true

	// Frame 1: sub-scene unmounted -> nothing claimed yet.
	tv.StepFrame(0)
	if !tv.View.dev.hasPendingRestore || len(tv.View.dev.pendingRestore.Scrolls) != 2 {
		t.Fatalf("expected both scroll entries retained before sub-scene mounts, got %+v", tv.View.dev.pendingRestore)
	}

	// Frame 2: sub-scene mounts with empty scroll list -> focus claimed immediately, scroll awaits items!
	now = now.Add(100 * time.Millisecond)
	showSub.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if fk, ok := tv.View.FocusedKey(); !ok || fk != btnKey {
		t.Fatalf("expected sub-btn focused on mount, got (%d, %v) want %d", fk, ok, btnKey)
	}
	if tv.View.dev.pendingRestore.FocusedKey != 0 {
		t.Fatal("expected FocusedKey cleared once claimed")
	}
	if _, sy := scState.Offset(); sy != 0 {
		t.Fatalf("expected scroll Y=0 before async items load, got %.1f", sy)
	}
	if !tv.View.dev.hasPendingRestore || len(tv.View.dev.pendingRestore.Scrolls) != 2 {
		t.Fatalf("expected scroll entries still waiting for contentH > viewportH, got %+v", tv.View.dev.pendingRestore)
	}

	// Frame 3: async items populate scroll list -> sub-scroll claims Y=75 cleanly!
	now = now.Add(100 * time.Millisecond)
	itemsLoaded.Set(true)
	tv.StepFrame(32 * time.Millisecond)
	if _, sy := scState.Offset(); sy != 75 {
		t.Fatalf("expected restored scroll Y=75 after items loaded, got %.1f", sy)
	}
	if len(tv.View.dev.pendingRestore.Scrolls) != 1 || tv.View.dev.pendingRestore.Scrolls[0].Key != 999999999 {
		t.Fatalf("expected only deleted scroll key left unclaimed, got %+v", tv.View.dev.pendingRestore.Scrolls)
	}

	// Frame 4: clock passes restore window -> next layout expires deleted key cleanly.
	now = now.Add(2 * time.Second)
	tick.Set(1)
	tv.StepFrame(48 * time.Millisecond)
	if tv.View.dev.hasPendingRestore {
		t.Fatal("expected deleted restore entry to expire past devViewRestoreWindow")
	}
}

func BenchmarkUIPersistDevInactive(b *testing.B) {
	b.Setenv("ETCH_DEV", "")
	b.Setenv("ETCH_DEV_CTL", "")
	b.Setenv("ETCH_DEV_STATE", "")
	b.Setenv("ETCH_DEV_HOST", "")
	st := NewState(123)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		unsub := PersistDev("bench.key", st)
		unsub()
	}
}

func TestUIDevParamLiveRebuildAndUseInitStaleGuard(t *testing.T) {
	etch.ClearReloadState()
	t.Cleanup(etch.ClearReloadState)

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", "")

	useInits := 0
	var gotLabel string
	var gotWidth float64

	tv, err := NewTestView(func(c *Ctx) {
		counter := Use(c, func() *State[int] {
			useInits++
			// Initializer literal runs with DevParam build depth suspended -> cannot hot-patch cleanly!
			return NewState(etch.DevParam[int](1, 100))
		})
		Scope(c, func(c *Ctx) {
			w := etch.DevParam[float32](2, 120)
			lbl := etch.DevParam[string](3, "Hello")
			gotLabel = lbl
			Box(c).Size(Px(w), Px(40)).OnLayout(func(bounds, _ geom.RectF) {
				gotWidth = bounds.W
			}).Body(func() {
				Text(c, fmt.Sprintf("%s:%d", lbl, counter.Get(c)), text.Style{Size: 14})
			})
		})
	}, TestViewOptions{Width: 400, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if useInits != 1 || gotLabel != "Hello" || gotWidth != 120 {
		t.Fatalf("initial build mismatch: useInits=%d label=%q width=%v", useInits, gotLabel, gotWidth)
	}

	// Patching render-path slots 2 & 3 rebuilds cleanly without recreating Use slot!
	applied, stale, reason := devparam.ApplyPatches([]devparam.Patch{
		{ID: 2, Kind: "float", Value: "260"},
		{ID: 3, Kind: "string", Value: "Patched"},
	})
	if stale || applied != 2 || reason != "" {
		t.Fatalf("ApplyDevParamPatches failed: applied=%d stale=%v reason=%q", applied, stale, reason)
	}
	tv.StepFrame(16 * time.Millisecond)

	if useInits != 1 {
		t.Fatalf("expected Use slot preserved across Tier 0 rebuild (useInits=%d)", useInits)
	}
	if gotLabel != "Patched" || gotWidth != 260 {
		t.Fatalf("after Tier 0 patch: label=%q width=%v, want Patched / 260", gotLabel, gotWidth)
	}

	// Patching slot 1 (from Use init) must report stale=true so supervisor promotes to Tier 1.
	applied, stale, _ = devparam.ApplyPatches([]devparam.Patch{
		{ID: 1, Kind: "int", Value: "999"},
	})
	if !stale || applied != 0 {
		t.Fatalf("expected Use init slot 1 to report stale=true, got applied=%d stale=%v", applied, stale)
	}
}
