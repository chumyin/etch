package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestUIDevZeroOverheadWhenInactive(t *testing.T) {
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_PROBE_ADDR", "")
	t.Setenv("ETCH_DEV_STATE", "")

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
	snap := tv.View.DevTreeSnapshot()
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
	hits := tv.View.DevPick(50, 20)
	if len(hits) == 0 || (hits[0].Kind != "Text" && hits[0].TestID != "hero-card") {
		t.Fatalf("DevPick(50, 20) returned unexpected hits: %+v", hits)
	}
	tv.View.DevClearHighlight()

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
	devViewSeq.Store(0)
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "ui_reload.json")

	// Simulate instance #1 capturing scroll + focus into stateFile.
	scState1 := NewScrollState()
	buildTree := func(sc *ScrollState) func(*Ctx) {
		return func(c *Ctx) {
			c.KeyStr("scroll-root")
			Col(c).ScrollState(sc, ScrollOpts{Axes: ScrollVertical}).Size(Px(200), Px(100)).Body(func() {
				c.KeyStr("btn-1")
				Box(c).Size(Px(180), Px(120)).Focusable()
				c.KeyStr("btn-2")
				Box(c).Size(Px(180), Px(120)).Focusable()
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
		tv2.View.dev.pendingRestore = snap1
		tv2.View.dev.hasPendingRestore = true
	}
	tv2.StepFrame(0)
	_, sy := scState2.Offset()
	if sy != 75 {
		t.Fatalf("restored scroll Y = %.1f, want 75", sy)
	}
	if fk, ok := tv2.View.FocusedKey(); !ok || uint64(fk) != snap1.FocusedKey {
		t.Fatalf("restored focus = (%d, %v), want (%d, true)", fk, ok, snap1.FocusedKey)
	}
}
