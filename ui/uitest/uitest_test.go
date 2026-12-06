package uitest_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestUITestQueriesInputAnnouncementsWaitTasksAndGolden(t *testing.T) {
	clicks := ui.NewState(0)
	status := ui.NewState("idle")
	announceFlag := ui.NewState(false)
	darkSeen := false
	hcSeen := false
	rtlSeen := false
	var scaleSeen float32
	var keys []input.Key

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		darkSeen = c.Env().Dark
		hcSeen = c.HighContrast()
		rtlSeen = c.Env().RightToLeft
		scaleSeen = c.TextScale()
		if announceFlag.Get(c) {
			c.Announce("Saved item")
			c.Alert("Critical check")
		}
		if clicks.Get(c) > 0 {
			ui.Task(c, "bg-finish", func(ctx context.Context) {
				time.Sleep(5 * time.Millisecond)
				status.Set("done")
			})
		}
		ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Pad(ui.PadAll(8)).Gap(8).Body(func() {
			ui.Box(c.KeyStr("inc")).Size(ui.Px(120), ui.Px(32)).Bg(ui.Hex(0x2563eb)).
				Focusable().
				Access(ui.Access{
					Role:   input.RoleButton,
					Label:  "Increment",
					TestID: "inc-btn",
				}).
				OnClick(func(*ui.InputEvent) {
					clicks.Set(clicks.Peek() + 1)
					announceFlag.Set(true)
				}).
				Input(ui.Input{
					OnKeyDown: func(ev *ui.InputEvent) {
						keys = append(keys, ev.Key)
					},
				}).
				Body(func() {
					ui.Text(c, "Increment", text.Style{Size: 14})
				})

			ui.Box(c.KeyStr("status")).Size(ui.Px(160), ui.Px(24)).Access(ui.Access{
				Role:   input.RoleStatus,
				Label:  "Status: " + status.Get(c),
				TestID: "status-lbl",
			}).Body(func() {
				ui.Text(c, "Status: "+status.Get(c), text.Style{Size: 13})
			})
		})
	}, uitest.TestViewOptions{Width: 280, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// 1. High-level queries (FindByTestID, FindByRole, FindAllByRole, FindByText).
	btn := tv.MustFindByTestID(t, "inc-btn")
	if btn.Role != input.RoleButton || btn.Bounds.W != 120 {
		t.Fatalf("FindByTestID(inc-btn) = %+v", btn)
	}
	if _, ok := tv.FindByRole(input.RoleStatus, ""); !ok {
		t.Fatal("FindByRole(RoleStatus) failed")
	}
	if all := tv.FindAllByRole(input.RoleButton); len(all) != 1 {
		t.Fatalf("FindAllByRole(RoleButton) = %d, want 1", len(all))
	}
	if _, ok := tv.FindByText("Status: idle"); !ok {
		t.Fatal("FindByText failed")
	}

	// 2. Click triggers OnClick + ui.Task + Announcements surviving Settle.
	tv.Click(btn)
	if clicks.Peek() != 1 {
		t.Fatalf("clicks after Click = %d, want 1", clicks.Peek())
	}
	tv.WaitTasks(t, 2*time.Second)
	if status.Peek() != "done" {
		t.Fatalf("status after WaitTasks = %q, want done", status.Peek())
	}
	if got := tv.MustFindByTestID(t, "status-lbl").Label; got != "Status: done" {
		t.Fatalf("status-lbl Label = %q, want Status: done", got)
	}

	ann := tv.Announcements()
	alerts := tv.Alerts()
	if len(ann) == 0 || ann[0] != "Saved item" || len(alerts) == 0 || alerts[0] != "Critical check" {
		t.Fatalf("Announcements=%v Alerts=%v after Settle, want Saved item / Critical check", ann, alerts)
	}
	tv.ClearAnnouncements()
	if len(tv.Announcements()) != 0 || len(tv.Alerts()) != 0 {
		t.Fatal("ClearAnnouncements did not clear captured announcements/alerts")
	}

	// 3. Key press & env overrides.
	tv.Focus(btn.Key)
	tv.PressKey(input.KeyEnter)
	if len(keys) == 0 || keys[0] != input.KeyEnter {
		t.Fatalf("PressKey captured keys = %v, want KeyEnter", keys)
	}
	tv.SetDark(true)
	tv.SetRTL(true)
	tv.SetHighContrast(true)
	tv.SetTextScale(1.25)
	if !darkSeen || !rtlSeen || !hcSeen || scaleSeen != 1.25 {
		t.Fatalf("env overrides mismatch: dark=%v rtl=%v hc=%v scale=%v", darkSeen, rtlSeen, hcSeen, scaleSeen)
	}
	cx, cy := btn.Center()
	tv.Wheel(cx, cy, 0, 12)
	tv.Drag(cx, cy, cx+20, cy)

	// 4. Snapshot + AssertGolden round-trip.
	snap := tv.Snapshot()
	if snap == nil || snap.Bounds().Dx() != 280 || snap.Bounds().Dy() != 160 {
		t.Fatalf("unexpected Snapshot: %+v", snap)
	}
	goldenPath := filepath.Join(t.TempDir(), "goldens", "card.png")
	t.Setenv("ETCH_UPDATE_GOLDENS", "1")
	tv.AssertGolden(t, goldenPath)
	t.Setenv("ETCH_UPDATE_GOLDENS", "")
	tv.AssertGolden(t, goldenPath)
}
