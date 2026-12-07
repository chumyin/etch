package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
	"testing"
	"time"
)

func TestHitOrderReorderInsertUnhideAndTrailingModal(t *testing.T) {
	t.Parallel()
	// 1. Sibling reorder of overlapping clickable boxes must update topmost hit winner.
	orderFlipped := NewState(false)
	showMiddle := NewState(false)
	hideMiddle := NewState(false)
	hideSecond := NewState(false)
	showModal := NewState(false)

	var lastClick string
	bgClicks := 0
	modalClicks := 0

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(200), Px(200)).Body(func() {
			Box(c).Size(Px(100), Px(100)).Body(func() {
				if !orderFlipped.Get(c) {
					Key(c, "first", func() {
						Box(c).Size(Px(80), Px(80)).Pos(0, 0).OnClick(func(*InputEvent) { lastClick = "first" })
					})
					if showMiddle.Get(c) {
						Key(c, "mid", func() {
							mid := Box(c).Size(Px(80), Px(80)).Pos(0, 0).OnClick(func(*InputEvent) { lastClick = "mid" })
							if hideMiddle.Get(c) {
								mid.hidden()
							}
						})
					}
					Key(c, "second", func() {
						sec := Box(c).Size(Px(80), Px(80)).Pos(0, 0).OnClick(func(*InputEvent) { lastClick = "second" })
						if hideSecond.Get(c) {
							sec.hidden()
						}
					})
				} else {
					Key(c, "second", func() {
						Box(c).Size(Px(80), Px(80)).Pos(0, 0).OnClick(func(*InputEvent) { lastClick = "second" })
					})
					Key(c, "first", func() {
						Box(c).Size(Px(80), Px(80)).Pos(0, 0).OnClick(func(*InputEvent) { lastClick = "first" })
					})
				}
			})

			// Sibling non-interactive list + trailing modal Scope.
			Col(c).Size(Px(100), Px(80)).Pos(100, 0).Body(func() {
				for i := range 50 {
					Key(c, i, func() {
						h := Box(c).Size(Px(80), Px(20))
						if i == 0 {
							h.OnClick(func(*InputEvent) { bgClicks++ })
						}
					})
				}
			})
			Scope(c, func(c *Ctx) {
				if showModal.Get(c) {
					Key(c, "modal", func() {
						Box(c).Size(Px(80), Px(80)).Pos(100, 0).OnClick(func(*InputEvent) { modalClicks++ })
					})
				}
			})
		})
	}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	clickAt := func(x, y float64, ts time.Duration) {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: 0, Timestamp: ts})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: 0, Timestamp: ts + time.Millisecond})
	}

	tv.StepFrame(0)
	// Initial paint order: first < second, so second wins at (20,20).
	clickAt(20, 20, 10*time.Millisecond)
	if lastClick != "second" {
		t.Fatalf("initial click winner = %q, want second", lastClick)
	}

	// Reordering second before first makes first win.
	orderFlipped.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	clickAt(20, 20, 20*time.Millisecond)
	if lastClick != "first" {
		t.Fatalf("reordered click winner = %q, want first", lastClick)
	}

	// Reset order, insert hidden middle sibling, then unhide it: second still beats mid, mid beats first.
	orderFlipped.Set(false)
	showMiddle.Set(true)
	hideMiddle.Set(true)
	tv.StepFrame(16 * time.Millisecond)

	hideMiddle.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	clickAt(20, 20, 30*time.Millisecond)
	if lastClick != "second" {
		t.Fatalf("after unhiding mid with second still last, winner = %q, want second", lastClick)
	}
	hideSecond.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	clickAt(20, 20, 35*time.Millisecond)
	if lastClick != "mid" {
		t.Fatalf("with second hidden after mid unhide, winner = %q, want mid (above first)", lastClick)
	}

	// Verify mid actually sits above first (even when second is hidden/absent? Reorder so mid is last!).
	// Also test trailing modal mounts on top of bgList[0] without losing order on toggle.
	showModal.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	clickAt(120, 10, 40*time.Millisecond)
	if modalClicks != 1 || bgClicks != 0 {
		t.Fatalf("trailing modal click mismatch: modal=%d bg=%d", modalClicks, bgClicks)
	}

	showModal.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	clickAt(120, 10, 50*time.Millisecond)
	if bgClicks != 1 {
		t.Fatalf("expected bg click after unmounting trailing modal, bg=%d", bgClicks)
	}
}

func TestCompactActiveHookListsLifecycle(t *testing.T) {
	t.Parallel()
	mounted := NewState(true)
	enabled := NewState(true)
	onLayoutCount := 0

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(200)).Body(func() {
			if mounted.Get(c) {
				Key(c, "target", func() {
					h := Box(c).Size(Px(100), Px(50))
					if enabled.Get(c) {
						h.OnLayout(func(_, _ geom.RectF) { onLayoutCount++ }).
							CaptureShortcuts(true).
							DropTarget(DropTarget{AcceptFormats: []transfer.Format{transfer.Text}})
					} else {
						h.OnLayout(nil).
							CaptureShortcuts(false)
					}
				})
			}
		})
	}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if len(tv.View.onLayoutNodes) != 1 || len(tv.View.shortcutCaptureNodes) != 1 || len(tv.View.dropTargetNodes) != 1 {
		t.Fatalf("expected 1 active entry in each compact list on mount, got onLayout=%d shortcut=%d drop=%d",
			len(tv.View.onLayoutNodes), len(tv.View.shortcutCaptureNodes), len(tv.View.dropTargetNodes))
	}
	if onLayoutCount != 1 {
		t.Fatalf("expected initial OnLayout call, got %d", onLayoutCount)
	}
	if !tv.Harness.ShortcutCapture() {
		t.Fatal("expected ShortcutCapture() true while CaptureShortcuts node mounted")
	}
	if fmts := tv.Harness.DropFormats(); len(fmts) != 1 || fmts[0] != transfer.Text {
		t.Fatalf("expected [Text] DropFormats(), got %v", fmts)
	}

	// Toggle off in place (reuses node cleanly without leaking compact list entries).
	enabled.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.onLayoutNodes) != 0 || len(tv.View.shortcutCaptureNodes) != 0 || len(tv.View.dropTargetNodes) != 0 {
		t.Fatalf("expected 0 entries after disabling hooks on reuse, got onLayout=%d shortcut=%d drop=%d",
			len(tv.View.onLayoutNodes), len(tv.View.shortcutCaptureNodes), len(tv.View.dropTargetNodes))
	}
	if tv.Harness.ShortcutCapture() {
		t.Fatal("expected ShortcutCapture() false after disabling")
	}
	if fmts := tv.Harness.DropFormats(); len(fmts) != 0 {
		t.Fatalf("expected empty DropFormats() after disabling, got %v", fmts)
	}

	// Re-enable in place.
	enabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.onLayoutNodes) != 1 || len(tv.View.shortcutCaptureNodes) != 1 || len(tv.View.dropTargetNodes) != 1 {
		t.Fatalf("expected 1 active entry in each list after re-enable, got onLayout=%d shortcut=%d drop=%d",
			len(tv.View.onLayoutNodes), len(tv.View.shortcutCaptureNodes), len(tv.View.dropTargetNodes))
	}
	if !tv.Harness.ShortcutCapture() {
		t.Fatal("expected ShortcutCapture() true after re-enable")
	}
	if fmts := tv.Harness.DropFormats(); len(fmts) != 1 || fmts[0] != transfer.Text {
		t.Fatalf("expected [Text] DropFormats() after re-enable, got %v", fmts)
	}

	// Unmount cleanly clears all compact active lists.
	mounted.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.onLayoutNodes) != 0 || len(tv.View.shortcutCaptureNodes) != 0 || len(tv.View.dropTargetNodes) != 0 {
		t.Fatalf("expected 0 entries after unmount, got onLayout=%d shortcut=%d drop=%d",
			len(tv.View.onLayoutNodes), len(tv.View.shortcutCaptureNodes), len(tv.View.dropTargetNodes))
	}
	if tv.Harness.ShortcutCapture() {
		t.Fatal("expected ShortcutCapture() false after unmount")
	}
	if fmts := tv.Harness.DropFormats(); len(fmts) != 0 {
		t.Fatalf("expected empty DropFormats() after unmount, got %v", fmts)
	}
}

func TestFloatSiblingAfterLayeredSiblingWinsHitAndPaintOrder(t *testing.T) {
	t.Parallel()
	underClicks := 0
	overlayClicks := 0

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(200), Px(160)).Body(func() {
			// Earlier sibling owns a layer via TranslateY.
			Box(c).Pos(0, 0).Size(Px(160), Px(100)).TranslateY(F(10)).
				Bg(Hex(0x114488)).OnClick(func(*InputEvent) { underClicks++ })

			// Trailing unlayered float overlay must win over earlier layered sibling.
			Box(c).Float().Pos(0, 0).Size(Px(160), Px(100)).
				Opaque().OnClick(func(*InputEvent) { overlayClicks++ })
		})
	}, TestViewOptions{Width: 200, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 50})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 50, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 50, Button: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)

	if overlayClicks != 1 || underClicks != 0 {
		t.Fatalf("overlayClicks=%d underClicks=%d, want 1, 0", overlayClicks, underClicks)
	}
}
