package engine

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

func TestCtlInputHighLevelCommands(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	rec := probe.NewRecorderMask(probe.MaskDefault)
	srv, err := ctl.StartEnv(rec)
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	var seen []input.SurfaceEvent
	s := NewSurface(SurfaceOptions{
		Now:              func() time.Duration { return 50 * time.Millisecond },
		NoResidencyTimer: true,
		Callbacks: Callbacks{
			OnEvent: func(_ *Surface, ev input.SurfaceEvent) input.EventOutcome {
				seen = append(seen, ev)
				return input.OutcomeHandled
			},
		},
	})
	defer s.Detach()
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  300,
		InitialHeight: 200,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, RefreshPeriod: time.Second / 60},
	})
	s.Hit().Add(hit.Region{
		NodeID: 12,
		Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40},
		Flags:  hit.FlagPressable | hit.FlagHoverable | hit.FlagFocusable,
	})
	s.StepFrame(input.SurfaceEvent{Timestamp: 50 * time.Millisecond, RefreshPeriod: time.Second / 60})

	unregTarget := ctl.RegisterNodeTargetLookup(func(q ctl.NodeTargetQuery) (ctl.NodeTargetMatch, bool, error) {
		if q.TestID == "save-btn" || q.Text == "Save Changes" {
			return ctl.NodeTargetMatch{
				NodeID:       12,
				TestID:       "save-btn",
				Text:         "Save Changes",
				ScreenBounds: ctl.Rect{X: 10, Y: 10, W: 80, H: 40},
			}, true, nil
		}
		return ctl.NodeTargetMatch{}, false, nil
	})
	defer unregTarget()

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var clickRes ctl.InputActionResult
	if err := cl.DoJSON(`input click --test-id save-btn`, &clickRes); err != nil {
		t.Fatalf("input click --test-id: %v", err)
	}
	if clickRes.Action != "click" || clickRes.X != 50 || clickRes.Y != 30 || clickRes.NodeID != 12 || clickRes.Events != 3 {
		t.Fatalf("unexpected clickRes: %+v", clickRes)
	}

	var dblRes ctl.InputActionResult
	if err := cl.DoJSON(`input dblclick --text "Save Changes"`, &dblRes); err != nil {
		t.Fatalf("input dblclick --text: %v", err)
	}
	if dblRes.Action != "dblclick" || dblRes.Events != 5 || seen[len(seen)-2].Clicks != 2 {
		t.Fatalf("unexpected dblRes/events: %+v", dblRes)
	}

	var rclickRes ctl.InputActionResult
	if err := cl.DoJSON(`input rclick 50 30`, &rclickRes); err != nil {
		t.Fatalf("input rclick: %v", err)
	}
	if rclickRes.Action != "rclick" || seen[len(seen)-1].Button != input.ButtonSecondary {
		t.Fatalf("unexpected rclickRes: %+v", rclickRes)
	}

	var typeRes ctl.InputActionResult
	if err := cl.DoJSON(`input type "hello world"`, &typeRes); err != nil {
		t.Fatalf("input type: %v", err)
	}
	if typeRes.Action != "type" || typeRes.Text != "hello world" || seen[len(seen)-1].Kind != input.TextInput || seen[len(seen)-1].Text != "hello world" {
		t.Fatalf("unexpected typeRes: %+v lastEv=%+v", typeRes, seen[len(seen)-1])
	}

	var keyRes ctl.InputActionResult
	if err := cl.DoJSON(`input key cmd+shift+k`, &keyRes); err != nil {
		t.Fatalf("input key: %v", err)
	}
	pressEv := seen[len(seen)-2]
	if pressEv.Kind != input.KeyPressed || pressEv.Key != input.KeyK || pressEv.Mods != (input.ModSuper|input.ModShift) {
		t.Fatalf("unexpected key press event: %+v", pressEv)
	}

	var scrollRes ctl.InputActionResult
	if err := cl.DoJSON(`input scroll 0 -120 --at 100,80`, &scrollRes); err != nil {
		t.Fatalf("input scroll: %v", err)
	}
	scrollEv := seen[len(seen)-1]
	if scrollEv.Kind != input.PointerScroll || scrollEv.DY != -120 || scrollEv.X != 100 || scrollEv.Y != 80 {
		t.Fatalf("unexpected scroll event: %+v", scrollEv)
	}
}
