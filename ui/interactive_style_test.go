package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/sys/input"
)

func readbackPixelAt(tv *TestView, x, y int) (r, g, b, a uint8) {
	w, h, rgba := tv.Readback()
	if x < 0 || y < 0 || x >= w || y >= h || len(rgba) < (y*w+x+1)*4 {
		return 0, 0, 0, 0
	}
	i := (y*w + x) * 4
	return rgba[i], rgba[i+1], rgba[i+2], rgba[i+3]
}

func approxChannel(got, want uint8, tol int) bool {
	d := int(got) - int(want)
	if d < 0 {
		d = -d
	}
	return d <= tol
}

func TestInteractiveStylePrecedenceAndDisabled(t *testing.T) {
	t.Parallel()
	cBase := RGBA(0.2, 0.2, 0.2, 1)
	cHover := RGBA(0.2, 0.8, 0.2, 1)
	cFocus := RGBA(0.2, 0.4, 0.9, 1)
	cPress := RGBA(0.9, 0.2, 0.2, 1)
	cDisabled := RGBA(0.5, 0.5, 0.5, 1)

	disabled := NewState(false)
	builds := 0
	tv, err := NewTestView(func(c *Ctx) {
		builds++
		Box(c).
			Size(Px(100), Px(60)).
			Bg(cBase).
			HoverBg(cHover).
			Focus(Style{}.Bg(cFocus)).
			PressBg(cPress).
			DisabledStyle(Style{}.Bg(cDisabled)).
			Focusable().
			Disabled(disabled.Get(c))
	}, TestViewOptions{Width: 120, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if tv.Harness.Surface.Bindings().LiveLooks() != 0 {
		t.Fatalf("expected 0 LookIDs for instant interactive style, got %d", tv.Harness.Surface.Bindings().LiveLooks())
	}

	assertRGB := func(label string, wr, wg, wb uint8) {
		t.Helper()
		r, g, b, _ := readbackPixelAt(tv, 50, 30)
		if !approxChannel(r, wr, 4) || !approxChannel(g, wg, 4) || !approxChannel(b, wb, 4) {
			t.Fatalf("%s pixel = (%d,%d,%d), want ~(%d,%d,%d)", label, r, g, b, wr, wg, wb)
		}
	}

	// Base state.
	assertRGB("base", 51, 51, 51)

	// Hover overrides Base.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 30, Timestamp: time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("hover", 51, 204, 51)
	if builds != 1 {
		t.Fatalf("hover triggered rebuild: builds=%d", builds)
	}

	// Tab focuses (focusVisible=true) -> Focus overrides Hover.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab, Timestamp: 2 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("hover+focus", 51, 102, 230)

	// Press overrides Focus and Hover (mouse PointerDown clears focusVisible on click,
	// so also test Focus becoming visible via KeyTab while Press is still held).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 30, Button: 0, Buttons: 1, Timestamp: 3 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("hover+press", 230, 51, 51)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab, Timestamp: 4 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("hover+focus+press (Press beats Focus)", 230, 51, 51)

	// Release drops Press -> back to Focus (over Hover).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 30, Button: 0, Buttons: 0, Timestamp: 5 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("hover+focus after up", 51, 102, 230)

	// Blur drops Focus -> back to Hover.
	tv.View.Blur()
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("hover after blur", 51, 204, 51)
	if builds != 1 {
		t.Fatalf("focus/press interactions triggered rebuild: builds=%d", builds)
	}

	// Disabled overrides everything and suppresses Hover and Press.
	disabled.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("disabled while hovered", 128, 128, 128)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 30, Button: 0, Buttons: 1, Timestamp: 5 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("disabled while pressed", 128, 128, 128)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 30, Button: 0, Buttons: 0, Timestamp: 6 * time.Millisecond})

	// Leave hover, re-enable -> returns to Base.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 115, Y: 75, Timestamp: 7 * time.Millisecond})
	disabled.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	assertRGB("re-enabled base", 51, 51, 51)
}

func TestInteractiveStyleFocusVisibleAndTextInput(t *testing.T) {
	t.Parallel()
	cBase := RGBA(0.1, 0.1, 0.1, 1)
	cFocus := RGBA(0.9, 0.7, 0.1, 1)
	cBorder := RGBA(0.1, 0.8, 0.9, 1)
	client := newTestUTF16TextClient("hi", 2)
	var btnRef *Ref

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Gap(10).Body(func() {
			btnRef = UseRef(c)
			Box(c).Ref(btnRef).
				Size(Px(100), Px(40)).
				Bg(cBase).
				FocusBorder(Border{Width: 4, Color: cBorder}).
				Focusable()
			Box(c).
				Size(Px(100), Px(40)).
				Bg(cBase).
				Focus(Style{}.Bg(cFocus)).
				Focusable().
				TextInput(TextInputOpts{Client: client, Purpose: input.TextPurposeNormal})
		})
	}, TestViewOptions{Width: 120, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Mouse click on plain button moves focus WITHOUT activating FocusBorder (:focus-visible).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 20, Button: 0, Buttons: 1, Timestamp: time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 20, Button: 0, Buttons: 0, Timestamp: 2 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if !btnRef.IsFocused() {
		t.Fatal("expected btn to hold focus after click")
	}
	r, g, b, _ := readbackPixelAt(tv, 2, 20)
	if approxChannel(g, 204, 20) && approxChannel(b, 230, 20) {
		t.Fatalf("mouse click on button unexpectedly activated FocusBorder: border pixel=(%d,%d,%d)", r, g, b)
	}

	// Blur and keyboard Tab onto btn -> FocusBorder DOES appear.
	tv.View.Blur()
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab, Timestamp: 3 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	r, g, b, _ = readbackPixelAt(tv, 1, 20)
	if !approxChannel(r, 26, 20) || !approxChannel(g, 204, 20) || !approxChannel(b, 230, 20) {
		t.Fatalf("keyboard Tab FocusBorder border pixel = (%d,%d,%d), want ~(26,204,230)", r, g, b)
	}

	// Mouse click on TextInput DOES activate Focus style (:focus-visible matches text inputs).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 70, Button: 0, Buttons: 1, Timestamp: 4 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 70, Button: 0, Buttons: 0, Timestamp: 5 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	r, g, b, _ = readbackPixelAt(tv, 50, 70)
	if !approxChannel(r, 230, 10) || !approxChannel(g, 179, 10) || !approxChannel(b, 26, 10) {
		t.Fatalf("mouse click on TextInput Focus pixel = (%d,%d,%d), want ~(230,179,26)", r, g, b)
	}
}

func TestInteractiveStyleShorthandsAndMerging(t *testing.T) {
	t.Parallel()
	cBase := RGBA(0.1, 0.1, 0.1, 1)
	cHoverBg := RGBA(0.8, 0.2, 0.2, 1)
	cHoverBdr := RGBA(0.2, 0.2, 0.9, 1)

	tv, err := NewTestView(func(c *Ctx) {
		// Chained HoverBg + Hover(Border) merges without clobbering either.
		Box(c).
			Size(Px(80), Px(60)).
			Bg(cBase).
			HoverBg(cHoverBg).
			Hover(Style{}.Border(Border{Width: 4, Color: cHoverBdr}))
	}, TestViewOptions{Width: 100, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 30, Timestamp: time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)

	// Center pixel gets cHoverBg, edge pixel gets cHoverBdr.
	cr, cg, cb, _ := readbackPixelAt(tv, 40, 30)
	if !approxChannel(cr, 204, 8) || !approxChannel(cg, 51, 8) || !approxChannel(cb, 51, 8) {
		t.Fatalf("merged HoverBg center pixel = (%d,%d,%d), want ~(204,51,51)", cr, cg, cb)
	}
	er, eg, eb, _ := readbackPixelAt(tv, 1, 30)
	if !approxChannel(er, 51, 20) || !approxChannel(eg, 51, 20) || !approxChannel(eb, 230, 20) {
		t.Fatalf("merged Hover Border edge pixel = (%d,%d,%d), want ~(51,51,230)", er, eg, eb)
	}
}

func TestInteractiveStyleFgAndOpacity(t *testing.T) {
	t.Parallel()
	builds := 0
	tv, err := NewTestView(func(c *Ctx) {
		builds++
		Col(c).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			Box(c).
				Size(Px(100), Px(40)).
				Bg(RGBA(1, 0, 0, 1)).
				Hover(Style{}.Opacity(0.25))
			Row(c).
				Size(Px(100), Px(40)).
				Body(func() {
					Text(c, "████", text.Style{Size: 20, Weight: 700}).
						Fg(RGBA(0.2, 0.2, 0.2, 1)).
						Hover(Style{}.Fg(RGBA(0, 1, 0, 1)))
				})
		})
	}, TestViewOptions{Width: 120, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	r0, _, _, _ := readbackPixelAt(tv, 50, 20)
	if !approxChannel(r0, 255, 4) {
		t.Fatalf("initial opBox red = %d, want ~255", r0)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 20, Timestamp: time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	r1, _, _, _ := readbackPixelAt(tv, 50, 20)
	if !approxChannel(r1, 64, 8) {
		t.Fatalf("hovered opBox red (opacity 0.25) = %d, want ~64", r1)
	}

	// Hover text directly and check green rises.
	var maxG0 uint8
	for x := 2; x < 70; x++ {
		_, g, _, _ := readbackPixelAt(tv, x, 50)
		if g > maxG0 {
			maxG0 = g
		}
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 10, Y: 50, Timestamp: 2 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	var maxG1 uint8
	for x := 2; x < 70; x++ {
		_, g, _, _ := readbackPixelAt(tv, x, 50)
		if g > maxG1 {
			maxG1 = g
		}
	}
	if maxG1 <= maxG0+100 {
		t.Fatalf("hovered Text Fg max green = %d (base %d), expected bright green", maxG1, maxG0)
	}
	if builds != 1 {
		t.Fatalf("expected 0 extra rebuilds for Fg/Opacity hover, got builds=%d", builds)
	}
}

func TestInteractiveStyleRebuildStability(t *testing.T) {
	t.Parallel()
	label := NewState("v1")
	tv, err := NewTestView(func(c *Ctx) {
		Row(c).
			Size(Px(100), Px(40)).
			Bg(RGBA(0.2, 0.2, 0.2, 1)).
			HoverBg(RGBA(0.9, 0.2, 0.2, 1)).
			Body(func() {
				Text(c, label.Get(c), text.Style{Size: 12}).Fg(RGBA(1, 1, 1, 1))
			})
	}, TestViewOptions{Width: 120, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 90, Y: 20, Timestamp: time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	r, _, _, _ := readbackPixelAt(tv, 90, 20)
	if !approxChannel(r, 230, 8) {
		t.Fatalf("hovered red before rebuild = %d, want ~230", r)
	}

	// Trigger scope rebuild while pointer remains hovered.
	label.Set("v2")
	tv.StepFrame(16 * time.Millisecond)
	r2, _, _, _ := readbackPixelAt(tv, 90, 20)
	if !approxChannel(r2, 230, 8) {
		t.Fatalf("hovered red after rebuild dropped/flickered: got %d, want ~230", r2)
	}
}

func TestInteractiveStyle3000RowsZeroLookAndZeroAlloc(t *testing.T) {
	builds := 0
	cBase := RGBA(0.15, 0.15, 0.15, 1)
	cHover := RGBA(0.3, 0.6, 0.9, 1)

	tv, err := NewTestView(func(c *Ctx) {
		builds++
		Col(c).Size(Fill, Fill).Body(func() {
			for i := range 3000 {
				Key(c, i, func() {
					Box(c).
						Size(Px(200), Px(20)).
						Bg(cBase).
						HoverBg(cHover)
				})
			}
		})
	}, TestViewOptions{Width: 200, Height: 600, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if builds != 1 {
		t.Fatalf("initial builds = %d, want 1", builds)
	}
	if looks := tv.Harness.Surface.Bindings().LiveLooks(); looks != 0 {
		t.Fatalf("expected 0 LookIDs across 3000 instant-hover rows, got %d", looks)
	}

	// Warm up one hover cycle outside AllocsPerRun.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 10, Timestamp: time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	r, g, b, _ := readbackPixelAt(tv, 50, 10)
	if !approxChannel(b, 230, 8) || !approxChannel(g, 153, 8) || !approxChannel(r, 77, 8) {
		t.Fatalf("row 0 hover pixel = (%d,%d,%d), want ~(77,153,230)", r, g, b)
	}

	rowIdx := 0
	allocs := testing.AllocsPerRun(50, func() {
		rowIdx = (rowIdx + 1) % 25
		y := float64(rowIdx*20 + 10)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: y, Timestamp: time.Duration(rowIdx+2) * time.Millisecond})
		tv.StepFrame(16 * time.Millisecond)
	})
	if allocs != 0 {
		t.Fatalf("steady 3000-row instant hover sweep allocs = %v, want 0", allocs)
	}
	if builds != 1 {
		t.Fatalf("hover sweep triggered rebuild: builds=%d", builds)
	}
	if looks := tv.Harness.Surface.Bindings().LiveLooks(); looks != 0 {
		t.Fatalf("expected 0 LookIDs after hover sweep, got %d", looks)
	}
}

func TestInteractiveStyleLazyLookTransitionLifecycle(t *testing.T) {
	t.Parallel()
	builds := 0
	cBase := RGBA(0, 0, 0, 1)
	cHover := RGBA(1, 0, 0, 1)

	tv, err := NewTestView(func(c *Ctx) {
		builds++
		Col(c).Size(Fill, Fill).Body(func() {
			for i := range 100 {
				Key(c, i, func() {
					Box(c).
						Size(Px(100), Px(10)).
						Bg(cBase).
						HoverBg(cHover).
						LookTransition(binding.DefaultLookSpec)
				})
			}
		})
	}, TestViewOptions{Width: 120, Height: 1000, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tbl := tv.Harness.Surface.Bindings()
	if looks := tbl.LiveLooks(); looks != 0 {
		t.Fatalf("at rest expected 0 LookIDs for 100 LookTransition nodes, got %d", looks)
	}

	// Hover node 0 -> allocates exactly 1 LookID and interpolates mid-spring.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 5, Timestamp: time.Millisecond})
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if looks := tbl.LiveLooks(); looks != 1 {
		t.Fatalf("while hovering 1 node expected 1 LookID, got %d", looks)
	}
	midR, _, _, _ := readbackPixelAt(tv, 50, 5)
	if midR == 0 || midR == 255 {
		t.Fatalf("expected smooth intermediate hover red during LookTransition, got %d", midR)
	}

	// Leave hover and settle -> LookID must be reclaimed to 0 and pixel returns to base.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 115, Y: 5, Timestamp: 100 * time.Millisecond})
	tv.Settle(180)

	if looks := tbl.LiveLooks(); looks != 0 {
		t.Fatalf("after settle expected LookID reclaimed to 0, got %d", looks)
	}
	if len(tv.View.activeStateLookNodes) != 0 {
		t.Fatalf("expected activeStateLookNodes empty after settle, got %d", len(tv.View.activeStateLookNodes))
	}
	endR, endG, endB, _ := readbackPixelAt(tv, 50, 5)
	if endR != 0 || endG != 0 || endB != 0 {
		t.Fatalf("settled base pixel = (%d,%d,%d), want (0,0,0)", endR, endG, endB)
	}
	if builds != 1 {
		t.Fatalf("LookTransition lifecycle triggered rebuild: builds=%d", builds)
	}
}

func TestInteractiveStyleVariadicLookTransitionDefault(t *testing.T) {
	t.Parallel()
	cBase := RGBA(0, 0, 0, 1)
	cHover := RGBA(0, 1, 0, 1)

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).
			Size(Px(80), Px(40)).
			Bg(cBase).
			HoverBg(cHover).
			LookTransition()
	}, TestViewOptions{Width: 100, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20, Timestamp: time.Millisecond})
	for range 3 {
		tv.StepFrame(16 * time.Millisecond)
	}
	_, midG, _, _ := readbackPixelAt(tv, 20, 20)
	if midG == 0 || midG == 255 {
		t.Fatalf("expected 0-arg LookTransition() to animate with DefaultLookSpec, got green=%d", midG)
	}
	tv.Settle(180)
	_, endG, _, _ := readbackPixelAt(tv, 20, 20)
	if endG != 255 {
		t.Fatalf("settled hover green = %d, want 255", endG)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 95, Y: 20, Timestamp: 200 * time.Millisecond})
	tv.Settle(180)
	if looks := tv.Harness.Surface.Bindings().LiveLooks(); looks != 0 {
		t.Fatalf("expected settled 0-arg LookTransition LookID reclaimed to 0 after unhover, got %d", looks)
	}
}
