package ui_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTaskDevXRayTelemetryLifecycleAndCtlCommand(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	srv, err := ctl.StartEnv(probe.Default())
	if err != nil {
		t.Fatalf("ctl.StartEnv: %v", err)
	}
	t.Cleanup(func() { _ = ctl.CloseActive() })

	query := ui.NewState("alpha")
	enabled := ui.NewState(true)
	startedAlpha := make(chan struct{})
	startedBeta := make(chan struct{})
	unblockLeaked := make(chan struct{})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(320), ui.Px(120)).Body(func() {
			if enabled.Get(c) {
				ui.Key(c, "worker", func() {
					ui.Scope(c, func(c *ui.Ctx) {
						q := query.Get(c)
						ui.Task(c, q, func(ctx context.Context) {
							switch q {
							case "alpha":
								close(startedAlpha)
								<-ctx.Done()
							case "beta":
								close(startedBeta)
								<-ctx.Done()
							default:
								<-ctx.Done()
							}
						})
						ui.Box(c).Size(ui.Fill, ui.Px(32)).Access(ui.Access{
							TestID: "task-owner",
							Label:  "Worker Card",
						})
					})
				})
			}
		})
	}, uitest.TestViewOptions{Width: 320, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer func() {
		select {
		case <-unblockLeaked:
		default:
			close(unblockLeaked)
		}
		tv.Close()
		waitUntilDone(t, tv.View, 2*time.Second)
	}()

	tv.StepFrame(0)
	waitChan(t, startedAlpha, "alpha task start")

	// 1. L2 node attribution shows ActiveTasks == 1 on the owning Scope node (#2/+worker box)
	//    and DevTasksSnapshot shows the live task.
	treeNodes := tv.View.Dev().TreeSnapshot()
	var ownerNode *ui.DevNodeInfo
	for i := range treeNodes {
		if treeNodes[i].ActiveTasks > 0 {
			ownerNode = &treeNodes[i]
			break
		}
	}
	if ownerNode == nil || ownerNode.ActiveTasks != 1 {
		t.Fatalf("expected an L2 node with ActiveTasks=1, got nodes=%+v", treeNodes)
	}

	snap := tv.View.Dev().TasksSnapshot(0)
	if snap.ActiveCount != 1 || len(snap.Active) != 1 || snap.Active[0].Key != "alpha" || snap.Active[0].Status != "running" {
		t.Fatalf("unexpected initial tasks snapshot: %+v", snap)
	}

	// 2. ctl `tasks` command returns identical telemetry over the control socket.
	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cl.Close()

	var cliRes ctl.TasksResult
	if err := cl.DoJSON(ctl.CmdTasks, &cliRes); err != nil {
		t.Fatalf("ctl DoJSON(tasks): %v", err)
	}
	if cliRes.ActiveCount != 1 || len(cliRes.Active) != 1 || cliRes.Active[0].Key != "alpha" {
		t.Fatalf("unexpected ctl tasks payload: %+v", cliRes)
	}

	// 3. Key change restarts with CancelReason="key_changed" recorded in history.
	query.Set("beta")
	tv.StepFrame(16 * time.Millisecond)
	waitChan(t, startedBeta, "beta task start")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap = tv.View.Dev().TasksSnapshot(0)
		if snap.TotalCanceled >= 1 && len(snap.History) >= 1 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if snap.TotalCanceled < 1 || snap.TotalRestarts < 1 || len(snap.History) < 1 {
		t.Fatalf("expected canceled alpha history and restart count: %+v", snap)
	}
	if snap.History[0].CancelReason != "key_changed" || snap.History[0].Key != "alpha" {
		t.Fatalf("expected history[0] key_changed alpha, got %+v", snap.History[0])
	}
	if snap.ActiveCount != 1 || snap.Active[0].Key != "beta" || snap.Active[0].Restarts != 1 {
		t.Fatalf("expected active beta with restarts=1, got %+v", snap.Active)
	}

	// 4. Unmount cancels beta with CancelReason="unmount", and `tasks clear` clears history.
	enabled.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	waitUntilDone(t, tv.View, 2*time.Second)

	snap = tv.View.Dev().TasksSnapshot(0)
	if snap.ActiveCount != 0 || snap.TotalCanceled != 2 || len(snap.History) != 2 {
		t.Fatalf("expected 0 active and 2 canceled history entries, got %+v", snap)
	}
	if snap.History[0].CancelReason != "unmount" {
		t.Fatalf("expected latest cancel reason unmount, got %+v", snap.History[0])
	}

	resp, err := cl.Command(ctl.CmdTasks + " clear")
	if err != nil || !resp.OK {
		t.Fatalf("tasks clear failed: resp=%+v err=%v", resp, err)
	}
	var cleared ctl.TasksResult
	if err := json.Unmarshal(resp.Data, &cleared); err != nil {
		t.Fatalf("unmarshal cleared tasks: %v", err)
	}
	if len(cleared.History) != 0 {
		t.Fatalf("expected cleared history, got %+v", cleared.History)
	}
}
