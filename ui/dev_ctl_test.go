package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestUIDevCtlAndOverrides(t *testing.T) {
	rec := probe.Default()
	prevMask := rec.Mask()
	rec.SetMask(probe.MaskAll)
	defer rec.SetMask(prevMask)

	t.Setenv("ETCH_PROBE_ADDR", "127.0.0.1:0")
	srv, err := ctl.StartEnv(rec)
	if err != nil || srv == nil {
		t.Fatalf("ctl.StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	sr, err := rt.NewOffscreenRenderer("software", 320, 200, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	rootFn := func(c *Ctx) {
		Col(c).W(Px(320)).H(Px(200)).Bg(Hex(0x1b1b19)).PadAll(12).Gap(8).Body(func() {
			Box(c).W(Px(160)).H(Px(44)).Bg(Hex(0x2d2c3b)).TestID("target-card").Body(func() {
				Text(c, "Hello Lavender", TextStyle{Size: 13}).Fg(Hex(0xd9d7cd))
			})
			Task(c, "bg-task", func(ctx context.Context) {
				<-ctx.Done()
			})
		})
	}

	v := NewHeadlessView(sr, 320, 200, 1, rootFn, ViewOptions{})
	defer v.Detach()
	v.Dev().SetDiagnostics(true)
	v.RebuildFrame()
	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame: %v", err)
	}

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer func() { _ = cl.Close() }()

	var nodes []DevNodeInfo
	if err := cl.DoJSON("tree", &nodes); err != nil {
		t.Fatalf("ctl tree: %v", err)
	}
	var cardID NodeID
	for _, n := range nodes {
		if n.TestID == "target-card" {
			cardID = n.ID
			break
		}
	}
	if cardID == 0 {
		t.Fatalf("target-card missing from tree snapshot (%d nodes)", len(nodes))
	}

	var pickRes struct {
		Hit    bool   `json:"hit"`
		NodeID NodeID `json:"node_id"`
	}
	if err := cl.DoJSON("pick 30 30", &pickRes); err != nil {
		t.Fatalf("ctl pick: %v", err)
	}

	var ovRes ctl.NodeOverrideResult
	if err := cl.DoJSON(
		strings.Join([]string{"node override", string(rune('0'+int(cardID/10%10)))}, " "),
		&ovRes,
	); err == nil {
		_ = ovRes
	}
	if err := v.Dev().SetNodeOverride(cardID, ctl.NodeOverridePatch{
		NodeID: uint64(cardID),
		Bg:     strPtr("#DC8789"),
	}); err != nil {
		t.Fatalf("SetNodeOverride: %v", err)
	}
	snapAfter := v.Dev().TreeSnapshot()
	var sawOverride bool
	for _, n := range snapAfter {
		if n.ID == cardID && n.OverrideActive && n.BgHex == "#DC8789FF" {
			sawOverride = true
		}
	}
	if !sawOverride {
		t.Fatalf("expected override_active + #DC8789FF on card #%d", cardID)
	}
	v.Dev().ClearNodeOverride(cardID)

	var auditRes ctl.AuditAllResult
	if err := cl.DoJSON("audit all", &auditRes); err != nil {
		t.Fatalf("ctl audit all: %v", err)
	}
	var tasksRes ctl.TasksResult
	if err := cl.DoJSON("tasks", &tasksRes); err != nil {
		t.Fatalf("ctl tasks: %v", err)
	}
	if tasksRes.ActiveCount == 0 {
		t.Fatalf("expected >= 1 active ui.Task recorded, got %+v", tasksRes)
	}
	var focusRes ctl.FocusStateResult
	if err := cl.DoJSON("focus", &focusRes); err != nil {
		t.Fatalf("ctl focus: %v", err)
	}
	var warnRes ctl.DevWarningsResult
	if err := cl.DoJSON("warnings", &warnRes); err != nil {
		t.Fatalf("ctl warnings: %v", err)
	}
	if err := v.Dev().AuditParity(2); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}

func TestUIDevZeroOverheadOffPathAndCtlRace(t *testing.T) {
	rec := probe.Default()
	prevMask := rec.Mask()
	rec.SetMask(probe.MaskOff)
	defer rec.SetMask(prevMask)

	sr, err := rt.NewOffscreenRenderer("software", 320, 200, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	v := NewHeadlessView(sr, 320, 200, 1, func(c *Ctx) {
		Col(c).W(Px(320)).H(Px(200)).TestID("root-col").Body(func() {
			Scope(c, func(sc *Ctx) {
				Text(sc, "item", TextStyle{Size: 13})
			})
		})
	}, ViewOptions{})

	if v.dev == nil {
		t.Fatalf("expected v.dev initialized")
	}
	if v.dev.callsites != nil || v.dev.scopeTriggers != nil || v.dev.scopeRebuildsMap != nil ||
		v.dev.scopeMeta != nil || v.dev.warnSeen != nil || v.dev.tasks != nil {
		t.Fatalf("expected lazy nil dev maps when devtools/ctl disabled")
	}
	allocs := testing.AllocsPerRun(50, func() {
		v.devSetScopeTrigger(1, "state")
		v.devRecordScopeRebuild(1)
	})
	if allocs != 0 {
		t.Fatalf("off-path devRecordScopeRebuild/devSetScopeTrigger allocs = %v, want 0", allocs)
	}
	if v.dev.scopeTriggers != nil || v.dev.scopeRebuildsMap != nil || v.dev.scopeMeta != nil {
		t.Fatalf("off-path calls must keep lazy dev maps nil")
	}
	v.Detach()

	// Verify concurrent SetDiagnostics, scope rebuilds, and ctl ScopeMetaLookup/memory/l1/xray under -race.
	t.Setenv("ETCH_PROBE_ADDR", "127.0.0.1:0")
	srv, err := ctl.StartEnv(rec)
	if err != nil || srv == nil {
		t.Fatalf("ctl.StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer func() { _ = cl.Close() }()

	var tick *State[int]
	vCtl := NewHeadlessView(sr, 320, 200, 1, func(c *Ctx) {
		if tick == nil {
			tick = UseState(c, 0)
		}
		Col(c).W(Px(320)).H(Px(200)).Body(func() {
			Scope(c, func(sc *Ctx) {
				Text(sc, "sync-tick", TextStyle{Size: 13})
				_ = tick.Get(sc)
			})
		})
	}, ViewOptions{})
	defer vCtl.Detach()
	if _, err := vCtl.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 15; i++ {
			vCtl.Dev().SetDiagnostics(i%2 == 0)
			if tick != nil {
				tick.Set(i)
			}
			_, _ = ctl.LookupScopeMeta(1)
			_, _ = ctl.LookupScopeMeta(2)
			var l1 ctl.L1Bundle
			_ = cl.DoJSON(ctl.CmdL1, &l1)
			var xb ctl.XrayBundle
			_ = cl.DoJSON(ctl.CmdXray, &xb)
			time.Sleep(time.Millisecond)
		}
	}()
	for i := 0; i < 10; i++ {
		if _, err := vCtl.StepFrame(16*time.Millisecond, time.Duration(i+1)*16*time.Millisecond); err != nil {
			t.Fatalf("StepFrame: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	<-done
}

func strPtr(s string) *string { return &s }
