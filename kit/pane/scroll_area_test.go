package pane_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestScrollAreaThumbSizingDragTrackClickAndARIA(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()
	var lastVBar pane.ScrollbarParts
	var rootKey ui.NodeKey
	rootBuilds := 0
	contentBuilds := 0

	// Viewport 200x200, Content 200x1000 -> MaxOffset = 800, ThumbSize = 200*(200/1000) = 40, Travel = 160.
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		h := pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			contentBuilds++
			ui.Box(c).Size(ui.Px(200), ui.Px(1000)).Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			MinThumbSize:  24,
			ScrollbarSize: 10,
			Label:         "Main feed",
			TestID:        "main-scroll",
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				lastVBar = bar
				bar.Track.Bg(ui.Hex(0x334155))
				bar.Thumb.Bg(ui.Hex(0x94A3B8)).Radius(4)
			},
		}).Size(ui.Px(200), ui.Px(200))
		rootKey = h.Key()
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	if rootKey == 0 {
		t.Fatal("expected non-zero NodeKey bound via c.KeyStr on ScrollArea root")
	}
	vw, vh := scroll.ViewportSize()
	cw, ch := scroll.ContentSize()
	assertNear32(t, "viewport W", vw, 200, 0.5)
	assertNear32(t, "viewport H", vh, 200, 0.5)
	assertNear32(t, "content W", cw, 200, 0.5)
	assertNear32(t, "content H", ch, 1000, 0.5)

	if !lastVBar.Visible {
		t.Fatal("expected vertical scrollbar Visible=true when contentH > viewportH")
	}
	assertNear32(t, "ThumbSize", lastVBar.ThumbSize, 40, 0.5)
	assertNear32(t, "ThumbOffset initial", lastVBar.ThumbOffset, 0, 0.5)
	assertNear32(t, "MaxOffset", lastVBar.MaxOffset, 800, 0.5)

	// Verify RoleScroll ARIA node.
	tree, _ := tv.Harness().AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree")
	}
	foundScroll := false
	for _, n := range tree.Nodes {
		if n.Role == input.RoleScroll && n.Label == "Main feed" && n.TestID == "main-scroll" {
			foundScroll = true
			break
		}
	}
	if !foundScroll {
		t.Fatalf("expected RoleScroll node in %+v", tree.Nodes)
	}

	// Hover & drag vertical thumb at x=195, y=20 down by 80 DIPs (half of travel=160 -> offset=400).
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 195, Y: 20})
	tv.StepFrame(16 * time.Millisecond)
	if !lastVBar.Hovered {
		t.Fatal("expected ScrollbarParts.Hovered=true when pointer over thumb")
	}

	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 195, Y: 20, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if !lastVBar.Dragging {
		t.Fatal("expected ScrollbarParts.Dragging=true during thumb drag")
	}

	// Move pointer outside track horizontally (x=50) while captured to verify pointer capture.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 50, Y: 100})
	tv.StepFrame(16 * time.Millisecond)
	_, sy := scroll.Offset()
	assertNear32(t, "scroll Y after +80px thumb drag", sy, 400, 1.0)

	// Drag past bottom -> clamped to 800.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 50, Y: 250})
	tv.StepFrame(16 * time.Millisecond)
	_, sy = scroll.Offset()
	assertNear32(t, "scroll Y clamped at max", sy, 800, 1.0)

	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 50, Y: 250})
	tv.StepFrame(16 * time.Millisecond)
	if lastVBar.Dragging {
		t.Fatal("expected ScrollbarParts.Dragging=false after PointerUp")
	}

	// Track click near top (y=20, above thumb which is now at y=160..200) jumps back to 0.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 195, Y: 20})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 195, Y: 20, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 195, Y: 20})
	tv.StepFrame(16 * time.Millisecond)
	_, sy = scroll.Offset()
	assertNear32(t, "scroll Y after top track click jump", sy, 0, 1.0)

	// Track click at middle (y=100) jumps near 400.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 195, Y: 100})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 195, Y: 100, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 195, Y: 100})
	tv.StepFrame(16 * time.Millisecond)
	_, sy = scroll.Offset()
	assertNear32(t, "scroll Y after center track click jump", sy, 400, 1.0)

	// Wheel scroll inside viewport updates scroll offset without rebuilding root or content.
	prevRoot := rootBuilds
	prevContent := contentBuilds
	tv.SendEvent(uitest.Event{
		Kind: uitest.PointerMove,
		X:    100,
		Y:    100,
	})
	tv.SendEvent(uitest.Event{
		Kind:        uitest.PointerScroll,
		X:           100,
		Y:           100,
		DY:          80,
		Precise:     true,
		ScrollPhase: input.ScrollPhaseChanged,
		Timestamp:   100 * time.Millisecond,
	})
	tv.StepFrame(16 * time.Millisecond)
	_, syAfterWheel := scroll.Offset()
	if syAfterWheel <= 400 {
		t.Fatalf("expected wheel scroll to advance offset past 400, got %.2f", syAfterWheel)
	}
	if rootBuilds != prevRoot || contentBuilds != prevContent {
		t.Fatalf("wheel scroll rebuilt parent/content unexpectedly: root %d->%d content %d->%d",
			prevRoot, rootBuilds, prevContent, contentBuilds)
	}
}

func TestScrollAreaMinThumbSizeAndHiddenWhenContentFits(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()
	contentH := ui.NewState[float32](4000)
	var lastVBar pane.ScrollbarParts

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		h := contentH.Get(c)
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).Size(ui.Px(200), ui.Px(h)).Bg(ui.Hex(0x0F172A))
		}, pane.ScrollAreaOpts{
			MinThumbSize:  28,
			ScrollbarSize: 8,
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				lastVBar = bar
				bar.Track.Bg(ui.Hex(0x1E293B))
				bar.Thumb.Bg(ui.Hex(0x64748B))
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// 200*(200/4000) = 10 < MinThumbSize(28), so ThumbSize clamps to 28.
	if !lastVBar.Visible {
		t.Fatal("expected Visible=true for 4000px content")
	}
	assertNear32(t, "MinThumbSize clamp", lastVBar.ThumbSize, 28, 0.5)

	// Shrink content to 150px (< viewport 200px) -> bar hides cleanly.
	contentH.Set(150)
	tv.StepFrame(16 * time.Millisecond)
	if lastVBar.Visible {
		t.Fatalf("expected Visible=false when contentH(150) <= viewportH(200), got %+v", lastVBar)
	}
	assertNear32(t, "MaxOffset when fits", lastVBar.MaxOffset, 0, 0.1)
}

func TestScrollAreaBothAxesHorizontalThumbDrag(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()
	var lastVBar, lastHBar pane.ScrollbarParts

	// Viewport 200x200, Content 600x600, ScrollbarSize=10.
	// Because both bars are visible, track lengths = 200 - 10 = 190.
	// ThumbSize = 190 * (200/600) = 63.333, Travel = 190 - 63.333 = 126.667, MaxOffset = 400.
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).Size(ui.Px(600), ui.Px(600)).Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollBoth,
			MinThumbSize:  24,
			ScrollbarSize: 10,
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				lastVBar = bar
				bar.Track.Bg(ui.Hex(0x334155))
				bar.Thumb.Bg(ui.Hex(0x94A3B8))
			},
			RenderHBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				lastHBar = bar
				bar.Track.Bg(ui.Hex(0x334155))
				bar.Thumb.Bg(ui.Hex(0x94A3B8))
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if !lastVBar.Visible || !lastHBar.Visible {
		t.Fatalf("expected both bars visible, got v=%v h=%v", lastVBar.Visible, lastHBar.Visible)
	}
	assertNear32(t, "H ThumbSize", lastHBar.ThumbSize, 190*(200.0/600.0), 0.5)
	assertNear32(t, "H MaxOffset", lastHBar.MaxOffset, 400, 0.5)

	// Drag horizontal thumb at (20, 195) right by half travel (~63.33px) -> scroll X ~ 200.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 20, Y: 195})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 20, Y: 195, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 83.33, Y: 195})
	tv.StepFrame(16 * time.Millisecond)
	sx, sy := scroll.Offset()
	assertNear32(t, "horizontal drag scroll X", sx, 200, 2.0)
	assertNear32(t, "vertical scroll Y unchanged", sy, 0, 0.5)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 83.33, Y: 195})
	tv.StepFrame(16 * time.Millisecond)
}

func TestScrollAreaRTLSidePlacement(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).Size(ui.Px(600), ui.Px(600)).Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollBoth,
			Dir:           ui.DirRTL,
			MinThumbSize:  24,
			ScrollbarSize: 10,
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				bar.Track.Bg(ui.Hex(0x334155))
				bar.Thumb.Bg(ui.Hex(0x94A3B8))
			},
			RenderHBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				bar.Track.Bg(ui.Hex(0x334155))
				bar.Thumb.Bg(ui.Hex(0x94A3B8))
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// In RTL, clicking the right edge (x=195, y=10) does NOT hit the vertical bar (it is on the left).
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 195, Y: 10, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 195, Y: 80})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 195, Y: 80})
	tv.StepFrame(16 * time.Millisecond)
	_, sy := scroll.Offset()
	assertNear32(t, "right edge does not scroll in RTL", sy, 0, 0.5)

	// Drag vertical thumb on the LEFT edge (x=5, y=20) down by half travel (~63.33px) -> scroll Y ~ 200.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 5, Y: 20})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 5, Y: 20, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 5, Y: 83.33})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 5, Y: 83.33})
	tv.StepFrame(16 * time.Millisecond)
	_, sy = scroll.Offset()
	assertNear32(t, "left vertical bar scrolls Y in RTL", sy, 200, 2.5)

	// Horizontal track starts at x=10 in RTL (leaving [0,10) corner gap). Drag from x=30 right by 63.33 -> scroll X ~ 200.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 30, Y: 195})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 30, Y: 195, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 93.33, Y: 195})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 93.33, Y: 195})
	tv.StepFrame(16 * time.Millisecond)
	sx, _ := scroll.Offset()
	assertNear32(t, "horizontal bar right of left corner gap scrolls X in RTL", sx, 200, 2.5)
}

func TestScrollAreaNonOverflowAuditClean(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).Size(ui.Px(120), ui.Px(80)).Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 8,
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				bar.Track.Bg(ui.Hex(0x334155))
				bar.Thumb.Bg(ui.Hex(0x94A3B8))
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	audit := uibridge.AuditLayout(tv.View())
	if len(audit.Issues) > 0 {
		t.Fatalf("non-overflow ScrollArea reported layout audit issues: %+v", audit.Issues)
	}
}

func TestScrollAreaScrollbarTrackBodyPreservesThumbAndAppendsCaller(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).Size(ui.Px(200), ui.Px(1000)).Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			MinThumbSize:  24,
			ScrollbarSize: 10,
			Label:         "Feed",
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				// Calling Track.Body from the renderer must append to the thumb, not replace it.
				bar.Track.Bg(ui.Hex(0x334155)).Body(func() {
					bar.Thumb.Bg(ui.Hex(0x94A3B8)).Radius(4)
					ui.Box(c).TestID("bar-extra").Size(ui.Px(2), ui.Px(2))
				})
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	if _, ok := tv.FindByTestID("bar-extra"); !ok {
		t.Fatal("caller-appended scrollbar child missing")
	}
	// The thumb must still be draggable: drag +80px along the 160px travel -> offset 400.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 195, Y: 20})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 195, Y: 20, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 195, Y: 100})
	tv.StepFrame(16 * time.Millisecond)
	_, sy := scroll.Offset()
	assertNear32(t, "scroll Y after thumb drag through Track.Body", sy, 400, 1.0)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 195, Y: 100})
}

func hasRectWithColor(tv *uitest.TestView, col ui.Color) (scene.Item, bool) {
	want := col.Premul()
	abs := func(v float32) float32 {
		if v < 0 {
			return -v
		}
		return v
	}
	for _, it := range uibridge.Surface(tv.View()).WorkScene().Items {
		k, _, _ := scene.UnpackItemKind(it.Kind)
		if k != scene.KindRect {
			continue
		}
		if abs(it.Color0[0]-want[0]) < 0.02 && abs(it.Color0[1]-want[1]) < 0.02 &&
			abs(it.Color0[2]-want[2]) < 0.02 && abs(it.Color0[3]-want[3]) < 0.02 {
			return it, true
		}
	}
	return scene.Item{}, false
}

func TestScrollAreaBuiltInStyleOverlayAndReserveGutter(t *testing.T) {
	t.Parallel()
	thumbCol := ui.RGBA(0.2, 0.7, 0.9, 1)
	hoverCol := ui.RGBA(0.95, 0.4, 0.2, 1)
	scroll := ui.NewScrollState()
	var contentW float32
	var onOffsetCalls int

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).W(ui.Fill).H(ui.Px(800)).Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 12,
			ScrollOpts: ui.ScrollOpts{
				OnOffset: func(_, _ float32) { onOffsetCalls++ },
			},
			Scrollbar: pane.ScrollbarStyle{
				Enabled:        true,
				ThumbColor:     thumbCol,
				HoverColor:     hoverCol,
				Thickness:      4,
				HoverThickness: 8,
				Inset:          2,
				EndInset:       4,
				Radius:         4,
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	_ = contentW
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Zero layout disruption: overlay scrollbar does not shrink content width.
	cw, _ := scroll.ContentSize()
	assertNear32(t, "overlay content width", cw, 200, 0.5)

	// Resting thumb painted with ThumbColor and Thickness=4.
	it, ok := hasRectWithColor(tv, thumbCol)
	if !ok {
		t.Fatal("expected built-in ScrollbarStyle thumb rect with ThumbColor")
	}
	assertNear32(t, "resting thumb thickness", it.Geom[2], 4, 0.5)

	// Hovering scrollbar track switches to HoverColor & HoverThickness=8.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 194, Y: 20})
	tv.StepFrame(16 * time.Millisecond)
	it, ok = hasRectWithColor(tv, hoverCol)
	if !ok {
		t.Fatal("expected built-in ScrollbarStyle hover rect with HoverColor")
	}
	assertNear32(t, "hovered thumb thickness", it.Geom[2], 8, 0.5)

	// Dragging built-in thumb scrolls and invokes ScrollOpts.OnOffset passthrough.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: 194, Y: 20, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 194, Y: 80})
	tv.StepFrame(16 * time.Millisecond)
	_, sy := scroll.Offset()
	if sy <= 0 || onOffsetCalls == 0 {
		t.Fatalf("expected built-in thumb drag scroll > 0 and OnOffset calls > 0, got sy=%.2f calls=%d", sy, onOffsetCalls)
	}
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: 194, Y: 80})
}

func TestScrollAreaAutoHideFadeAndReserveGutter(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()
	var lastBar pane.ScrollbarParts

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).W(ui.Fill).H(ui.Px(800)).TestID("gutter-content").Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 10,
			Scrollbar: pane.ScrollbarStyle{
				AutoHide:      true,
				IdleDelay:     120 * time.Millisecond,
				FadeDuration:  80 * time.Millisecond,
				ReserveGutter: true,
			},
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				lastBar = bar
				bar.Thumb.Bg(ui.Hex(0x94A3B8))
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness().SetAccessibility(true)
	tv.StepFrame(0)

	// ReserveGutter reserves ScrollbarSize (10px) from content box width (200 - 10 = 190).
	if n, ok := tv.FindByTestID("gutter-content"); !ok || n.Bounds.W < 189 || n.Bounds.W > 191 {
		t.Fatalf("expected ReserveGutter content width ~190, got ok=%v node=%+v", ok, n)
	}

	// AutoHide starts inactive (hidden).
	if lastBar.Active {
		t.Fatal("expected AutoHide scrollbar initially inactive")
	}

	// Wheel scroll wakes scrollbar active=true.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 80, Y: 80})
	tv.SendEvent(uitest.Event{
		Kind:        uitest.PointerScroll,
		X:           80,
		Y:           80,
		DY:          60,
		Precise:     true,
		ScrollPhase: input.ScrollPhaseChanged,
		Timestamp:   10 * time.Millisecond,
	})
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	if !lastBar.Active {
		t.Fatal("expected AutoHide scrollbar active after scroll")
	}

	// After IdleDelay elapses, scrollbar returns to inactive (fades out).
	tv.StepFrame(150 * time.Millisecond)
	tv.StepFrame(100 * time.Millisecond)
	if lastBar.Active {
		t.Fatal("expected AutoHide scrollbar to become inactive after IdleDelay")
	}
}

func TestScrollAreaAutoHideNoPerTickRebuildAndAccurateDelay(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()
	var lastBar pane.ScrollbarParts
	barBuilds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).W(ui.Fill).H(ui.Px(2000)).Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 10,
			Scrollbar: pane.ScrollbarStyle{
				AutoHide:     true,
				IdleDelay:    200 * time.Millisecond,
				FadeDuration: 80 * time.Millisecond,
			},
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				barBuilds++
				lastBar = bar
				bar.Thumb.Bg(ui.Hex(0x94A3B8))
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if lastBar.Active {
		t.Fatal("expected AutoHide scrollbar initially inactive")
	}

	// First scroll tick wakes active: false -> true (1 rebuild).
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 80, Y: 80})
	tv.SendEvent(uitest.Event{
		Kind:        uitest.PointerScroll,
		X:           80,
		Y:           80,
		DY:          20,
		Precise:     true,
		ScrollPhase: input.ScrollPhaseChanged,
		Timestamp:   16 * time.Millisecond,
	})
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	if !lastBar.Active {
		t.Fatal("expected scrollbar active after first scroll")
	}
	buildsAfterWake := barBuilds

	// 10 more consecutive scroll ticks (total 160ms, still within 200ms IdleDelay) must NOT rebuild scrollbar scope.
	for i := range 10 {
		ts := time.Duration(48+i*16) * time.Millisecond
		tv.SendEvent(uitest.Event{
			Kind:        uitest.PointerScroll,
			X:           80,
			Y:           80,
			DY:          20,
			Precise:     true,
			ScrollPhase: input.ScrollPhaseChanged,
			Timestamp:   ts,
		})
		tv.StepFrame(16 * time.Millisecond)
	}
	if barBuilds != buildsAfterWake {
		t.Fatalf("scrollbar scope rebuilt during continuous scrolling: before=%d after=%d", buildsAfterWake, barBuilds)
	}

	// Last scroll ran around t=192ms. Stepping past the original deadline (t=232ms)
	// must extend auto-hide rather than hiding early!
	tv.StepFrame(80 * time.Millisecond)
	if !lastBar.Active {
		t.Fatal("expected scrollbar to stay active within IdleDelay after last scroll tick")
	}

	// After IdleDelay elapses past the last scroll tick, scrollbar hides promptly.
	tv.StepFrame(180 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	if lastBar.Active {
		t.Fatal("expected scrollbar to become inactive after IdleDelay following last scroll tick")
	}
}

func TestScrollAreaNonAutoHideZeroRebuildOnScroll(t *testing.T) {
	t.Parallel()
	scroll := ui.NewScrollState()
	barBuilds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		pane.ScrollArea(c, scroll, func(c *ui.Ctx) {
			ui.Box(c).W(ui.Fill).H(ui.Px(2000)).Bg(ui.Hex(0x1E293B))
		}, pane.ScrollAreaOpts{
			Axes:          ui.ScrollVertical,
			ScrollbarSize: 10,
			Scrollbar: pane.ScrollbarStyle{
				AutoHide: false,
			},
			RenderVBar: func(c *ui.Ctx, bar pane.ScrollbarParts) {
				barBuilds++
				bar.Thumb.Bg(ui.Hex(0x94A3B8))
			},
		}).Size(ui.Px(200), ui.Px(200))
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	tv.StepFrame(16 * time.Millisecond)
	baseBuilds := barBuilds

	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: 80, Y: 80})
	for i := range 10 {
		tv.SendEvent(uitest.Event{
			Kind:        uitest.PointerScroll,
			X:           80,
			Y:           80,
			DY:          30,
			Precise:     true,
			ScrollPhase: input.ScrollPhaseChanged,
			Timestamp:   time.Duration(32+i*16) * time.Millisecond,
		})
		tv.StepFrame(16 * time.Millisecond)
	}
	if barBuilds != baseBuilds {
		t.Fatalf("non-AutoHide scrollbar rebuilt on scroll: before=%d after=%d", baseBuilds, barBuilds)
	}
}

// Regression: any non-zero ScrollbarStyle (e.g. AutoHide or ReserveGutter
// alone) activated the built-in styled renderer; only Enabled may.
func TestScrollAreaBuiltinRendererRequiresEnabled(t *testing.T) {
	t.Parallel()
	thumbCol := ui.RGBA(0.1, 0.8, 0.3, 1)
	for _, enabled := range []bool{false, true} {
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			pane.ScrollArea(c, ui.NewScrollState(), func(c *ui.Ctx) {
				ui.Box(c).W(ui.Fill).H(ui.Px(800))
			}, pane.ScrollAreaOpts{
				Axes:      ui.ScrollVertical,
				Scrollbar: pane.ScrollbarStyle{Enabled: enabled, ThumbColor: thumbCol, Thickness: 4, ReserveGutter: true},
			}).Size(ui.Px(200), ui.Px(200))
		}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		tv.StepFrame(0)
		_, drawn := hasRectWithColor(tv, thumbCol)
		tv.Close()
		if drawn != enabled {
			t.Fatalf("Enabled=%v: built-in thumb drawn=%v", enabled, drawn)
		}
	}
}
