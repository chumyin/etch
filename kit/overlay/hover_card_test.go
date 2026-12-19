package overlay_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestHoverCardDelayBridgeInteractiveClickAndClose(t *testing.T) {
	t.Parallel()
	openDelay := 120 * time.Millisecond
	closeDelay := 100 * time.Millisecond
	cardBtnClicks := 0
	var openChanges []bool

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			overlay.HoverCard(c,
				func(c *ui.Ctx, h ui.Handle, _ bool) {
					h.Pos(20, 20).Size(ui.Px(80), ui.Px(28)).Focusable().
						Access(ui.Access{Role: input.RoleLink, Label: "Alice"}).
						Body(func() {
							ui.Text(c, "@alice", text.Style{Size: 13})
						})
				},
				func(c *ui.Ctx, hc overlay.HoverCardContent) {
					hc.Handle.Size(ui.Px(140), ui.Px(60)).TestID("hc-card").Body(func() {
						ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).
							Focusable().
							TestID("hc-follow").
							Access(ui.Access{Role: input.RoleButton, Label: "Follow"}).
							OnClick(func(*ui.InputEvent) {
								cardBtnClicks++
							})
					})
				},
				overlay.HoverCardOpts{
					OpenDelay:  openDelay,
					CloseDelay: closeDelay,
					Label:      "Alice profile",
					OnOpenChange: func(v bool) {
						openChanges = append(openChanges, v)
					},
				},
			)
		})
	}, uitest.TestViewOptions{Width: 320, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Hover trigger: must NOT open before OpenDelay elapses.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 30, Timestamp: 10 * time.Millisecond})
	stepDuration(tv, 64*time.Millisecond)
	if _, ok := tv.FindByTestID("hc-card"); ok {
		t.Fatal("HoverCard opened before OpenDelay elapsed")
	}

	// Wait past OpenDelay -> card opens.
	stepDuration(tv, 100*time.Millisecond)
	tv.Settle(10)
	card := tv.MustFindByTestID(t, "hc-card")
	if card.Role != input.RolePopup {
		t.Fatalf("HoverCard role = %v, want RolePopup", card.Role)
	}

	// Bridge pointer from trigger (20..100, 20..48) across gap (Offset 4 -> y=52..112) onto card.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 50, Timestamp: 200 * time.Millisecond})
	stepDuration(tv, 32*time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 50, Y: 70, Timestamp: 232 * time.Millisecond})
	stepDuration(tv, 200*time.Millisecond)
	if _, ok := tv.FindByTestID("hc-card"); !ok {
		t.Fatal("HoverCard closed while pointer bridged onto card")
	}

	// Click interactive button inside card (not PassThrough!).
	tv.ClickTestID(t, "hc-follow")
	tv.StepFrame(16 * time.Millisecond)
	if cardBtnClicks != 1 {
		t.Fatalf("cardBtnClicks = %d, want 1", cardBtnClicks)
	}

	// Leave both trigger and card -> stays open during CloseDelay, then closes.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 280, Y: 190, Timestamp: 500 * time.Millisecond})
	stepDuration(tv, 48*time.Millisecond)
	if _, ok := tv.FindByTestID("hc-card"); !ok {
		t.Fatal("HoverCard closed before CloseDelay elapsed")
	}
	stepDuration(tv, 120*time.Millisecond)
	tv.Settle(10)
	if _, ok := tv.FindByTestID("hc-card"); ok {
		t.Fatal("HoverCard stayed open after CloseDelay elapsed")
	}
	if len(openChanges) != 2 || !openChanges[0] || openChanges[1] {
		t.Fatalf("openChanges = %v, want [true false]", openChanges)
	}
	tv.AssertNoDevWarnings(t)
}

func TestHoverCardEscapeDismissAndFocusRestore(t *testing.T) {
	t.Parallel()
	var trigKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			trigKey = overlay.HoverCard(c,
				func(c *ui.Ctx, h ui.Handle, _ bool) {
					h.Pos(20, 20).Size(ui.Px(80), ui.Px(28)).Focusable().
						Access(ui.Access{Role: input.RoleLink, Label: "User"})
				},
				func(c *ui.Ctx, hc overlay.HoverCardContent) {
					hc.Handle.Size(ui.Px(140), ui.Px(60)).TestID("hc-esc").Body(func() {
						ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).
							Focusable().TestID("hc-inner")
					})
				},
				overlay.HoverCardOpts{
					OpenDelay:     0,
					HasOpenDelay:  true,
					CloseDelay:    0,
					HasCloseDelay: true,
					Label:         "User card",
				},
			).Key()
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Open card on hover, focus inner button, press Escape -> closes and restores focus to trigger.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 40, Y: 30, Timestamp: 10 * time.Millisecond})
	tv.Settle(10)
	inner := tv.MustFindByTestID(t, "hc-inner")
	tv.View().Focus(inner.Key)
	tv.StepFrame(16 * time.Millisecond)

	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEscape})
	tv.Settle(10)
	if _, ok := tv.FindByTestID("hc-esc"); ok {
		t.Fatal("expected Escape to dismiss HoverCard")
	}
	if !tv.View().IsFocused(trigKey) {
		t.Fatal("expected Escape dismissal from inside HoverCard to restore focus to trigger")
	}
	tv.AssertNoDevWarnings(t)
}

func TestHoverCardModalNotExempt(t *testing.T) {
	t.Parallel()
	dlgOpen := ui.NewState(false)
	cardBtnClicks := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			el := ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).Focusable().
				Access(ui.Access{Role: input.RoleLink, Label: "Profile"})
			overlay.AttachHoverCard(c, el, func(c *ui.Ctx, hc overlay.HoverCardContent) {
				hc.Handle.Size(ui.Px(140), ui.Px(60)).TestID("hc-modal-card").Body(func() {
					ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).TestID("hc-modal-btn").
						OnClick(func(*ui.InputEvent) { cardBtnClicks++ })
				})
			}, overlay.HoverCardOpts{
				OpenDelay:    0,
				HasOpenDelay: true,
				CloseDelay:   500 * time.Millisecond,
				Label:        "Profile card",
			})
			overlay.Dialog(c, dlgOpen, func(c *ui.Ctx, d overlay.DialogParts) {
				d.Panel.Size(ui.Px(120), ui.Px(60)).Body(func() {
					ui.Text(c, "Modal", text.Style{Size: 12})
				})
			}, overlay.DialogOpts{Label: "Blocking modal"})
		})
	}, uitest.TestViewOptions{Width: 320, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Open hover card, then open modal dialog -> hover card is NOT ModalExempt so it must not be clickable.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 30, Y: 20, Timestamp: 10 * time.Millisecond})
	tv.Settle(10)
	tv.MustFindByTestID(t, "hc-modal-card")
	btnBounds := tv.MustFindByTestID(t, "hc-modal-btn").Bounds

	dlgOpen.Set(true)
	tv.Settle(10)
	tv.ClickAt(btnBounds.X+btnBounds.W/2, btnBounds.Y+btnBounds.H/2)
	tv.StepFrame(16 * time.Millisecond)
	if cardBtnClicks != 0 {
		t.Fatalf("HoverCard must have ModalExempt=false; got %d clicks through modal", cardBtnClicks)
	}
	tv.AssertNoDevWarnings(t)
}

func TestAttachHoverCardKeyedByHandleSwapIsolation(t *testing.T) {
	t.Parallel()
	useHandleB := ui.NewState(false)
	var afterStateVal int

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			var el ui.Handle
			if !useHandleB.Get(c) {
				ui.Key(c, "hc-a", func() {
					el = ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).Focusable().
						Access(ui.Access{Role: input.RoleLink, Label: "HandleA"})
				})
			} else {
				ui.Key(c, "hc-b", func() {
					el = ui.Box(c).Pos(10, 10).Size(ui.Px(80), ui.Px(28)).Focusable().
						Access(ui.Access{Role: input.RoleLink, Label: "HandleB"})
				})
			}
			overlay.AttachHoverCard(c, el, func(c *ui.Ctx, hc overlay.HoverCardContent) {
				hc.Handle.Size(ui.Px(100), ui.Px(40)).TestID("hc-swap-card")
			}, overlay.HoverCardOpts{
				OpenDelay:    0,
				HasOpenDelay: true,
				CloseDelay:   300 * time.Millisecond,
				Label:        "Card",
			})
			s := ui.UseState(c, 10)
			if s.Peek() == 10 {
				s.Set(77)
			}
			afterStateVal = s.Get(c)
		})
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Open hover card on handle-a.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 30, Y: 20, Timestamp: 10 * time.Millisecond})
	tv.Settle(10)
	tv.MustFindByTestID(t, "hc-swap-card")

	// Swap to handle-b -> hover card open state must NOT alias onto handle-b.
	useHandleB.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByTestID("hc-swap-card"); ok {
		t.Fatal("HoverCard open state aliased from handle-a to handle-b")
	}
	if afterStateVal != 77 {
		t.Fatalf("afterStateVal = %d, want 77", afterStateVal)
	}
	tv.AssertNoDevWarnings(t)
}
