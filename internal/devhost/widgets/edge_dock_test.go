package widgets_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/devhost/widgets"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestEdgeDockSnapMorphSizeAnimationAndClick(t *testing.T) {
	t.Parallel()
	dock := ui.NewState(widgets.DockState{Edge: widgets.DockBottom, Offset: 0.5})
	wideContent := ui.NewState(false)
	clicks := 0
	var dockChanges int
	var lastVertical bool

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		isWide := wideContent.Get(c)
		ui.Box(c).Fill().Bg(ui.Hex(0xF8FAFC)).Body(func() {
			widgets.EdgeDock(c, dock, func(c *ui.Ctx, d widgets.EdgeDockParts) {
				lastVertical = d.Vertical
				w, h := float32(80), float32(30)
				if d.Vertical {
					w, h = 34, 90
				} else if isWide {
					w, h = 180, 34
				}
				d.Handle.
					Radius(15).
					Bg(ui.Hex(0x16161A)).
					Body(func() {
						d.Content(func() {
							ui.Box(c).Size(ui.Px(w), ui.Px(h))
						})
					})
			}, widgets.EdgeDockOpts{
				Margin:       18,
				DragSlop:     4,
				TestID:       "dock-pill",
				OnDockChange: func(widgets.DockState) { dockChanges++ },
				OnClick:      func(*ui.InputEvent) { clicks++ },
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	pillBounds := func() geom.RectF {
		for _, n := range tv.View.Dev().TreeSnapshot() {
			if n.TestID == "dock-pill" {
				return n.Bounds
			}
		}
		t.Fatal("dock-pill node not found")
		return geom.RectF{}
	}

	tv.StepFrame(0)
	// Frame 1 spawns centered at bottom with exact margin 18: x=(400-80)/2=160, y=300-30-18=252.
	if b := pillBounds(); b != (geom.RectF{X: 160, Y: 252, W: 80, H: 30}) {
		t.Fatalf("initial dock bounds = %+v, want {160 252 80 30}", b)
	}
	if lastVertical {
		t.Fatal("expected horizontal initial orientation")
	}

	// 1. Click below slop fires OnClick without changing dock state.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 200, Y: 267, Button: 0, Timestamp: 10 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 202, Y: 268, Timestamp: 20 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 202, Y: 268, Button: 0, Timestamp: 30 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if clicks != 1 || dockChanges != 0 {
		t.Fatalf("below-slop click mismatch: clicks=%d dockChanges=%d", clicks, dockChanges)
	}

	// 2. Toggle wider content -> shell size smoothly interpolates 80 -> 180 while staying horizontally centered.
	wideContent.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	if mid := pillBounds(); !(mid.W > 80 && mid.W < 180) {
		t.Fatalf("expected mid-flight animated shell width in (80, 180), got %+v", mid)
	}
	tv.Settle(180)
	if b := pillBounds(); b != (geom.RectF{X: 110, Y: 248, W: 180, H: 34}) {
		t.Fatalf("settled expanded bounds = %+v, want {110 248 180 34}", b)
	}

	// 3. Resize viewport 400x300 -> 600x400 preserves centered bottom anchor proportionally.
	wideContent.Set(false)
	tv.Settle(180)
	tv.Resize(600, 400, 1)
	tv.Settle(180)
	if b := pillBounds(); b.X != 260 || b.Y != 352 {
		t.Fatalf("resized bottom-center bounds = %+v, want X=260 Y=352", b)
	}

	// 4. Drag near left boundary -> morphs live to Vertical=true and snaps into left margin on release.
	b := pillBounds()
	cx := b.X + b.W*0.5
	cy := b.Y + b.H*0.5
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: cx, Y: cy, Button: 0, Timestamp: 100 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 28, Y: 200, Timestamp: 120 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if !lastVertical {
		t.Fatal("expected live morph to Vertical=true while dragging near left boundary")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 28, Y: 200, Button: 0, Timestamp: 136 * time.Millisecond})
	tv.Settle(180)
	if got := dock.Peek(); got.Edge != widgets.DockLeft {
		t.Fatalf("expected settled Edge=DockLeft, got %+v", got)
	}
	if b := pillBounds(); b.X != 18 || b.W != 34 || b.H != 90 {
		t.Fatalf("settled DockLeft bounds = %+v, want X=18 W=34 H=90", b)
	}

	// 5. Drag to top boundary -> morphs back to Horizontal (Vertical=false) and snaps cleanly.
	b = pillBounds()
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 35, Y: b.Y + 45, Button: 0, Timestamp: 200 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 300, Y: 24, Timestamp: 220 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if lastVertical {
		t.Fatal("expected live morph to Vertical=false when dragging near top boundary")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 300, Y: 24, Button: 0, Timestamp: 236 * time.Millisecond})
	tv.Settle(180)
	if got := dock.Peek(); got.Edge != widgets.DockTop {
		t.Fatalf("expected settled Edge=DockTop, got %+v", got)
	}
	if b := pillBounds(); b.Y != 18 || b.W != 80 || b.H != 30 {
		t.Fatalf("settled DockTop bounds = %+v, want Y=18 W=80 H=30", b)
	}
}

func TestWaveD2_EdgeDockL1Translate(t *testing.T) {
	t.Parallel()
	dock := ui.NewState(widgets.DockState{Edge: widgets.DockBottom, Offset: 0.5})
	var dockBuilds int
	tvDock, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			widgets.EdgeDock(c, dock, func(c *ui.Ctx, d widgets.EdgeDockParts) {
				dockBuilds++
				d.Handle.Body(func() {
					d.Content(func() {
						ui.Box(c).Size(ui.Px(80), ui.Px(30))
					})
				})
			}, widgets.EdgeDockOpts{Margin: 16})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView EdgeDock: %v", err)
	}
	defer tvDock.Close()
	tvDock.StepFrame(0)

	dock.Set(widgets.DockState{Edge: widgets.DockTop, Offset: 0.5})
	tvDock.StepFrame(16 * time.Millisecond)
	buildsAfterStart := dockBuilds
	tvDock.StepFrame(16 * time.Millisecond)
	tvDock.StepFrame(16 * time.Millisecond)
	if dockBuilds != buildsAfterStart {
		t.Fatalf("expected 0 L2 EdgeDock rebuilds during L1 BindTranslate flight, got %d -> %d", buildsAfterStart, dockBuilds)
	}
	if n := uibridge.Surface(tvDock.View).ChannelBank().ActiveChannelCount; n == 0 {
		t.Fatal("expected active L1 BindTranslate spring channels on EdgeDock")
	}
	tvDock.Settle(180)
	if n := uibridge.Surface(tvDock.View).ChannelBank().ActiveChannelCount; n != 0 {
		t.Fatalf("expected EdgeDock spring channels settled, got %d", n)
	}
}
