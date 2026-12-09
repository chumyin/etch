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

func strPtr(s string) *string { return &s }
