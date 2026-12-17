package ui

import (
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt"
	pubinput "github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

func TestWakeAfterConditionalAndLerpActive(t *testing.T) {
	armed := NewState(false)
	target := NewState[float32](0)
	builds := 0
	lerpActive := false

	v := newView(rt.NewSurface(nil, 300, 200, 1), func(c *Ctx) {
		builds++
		if armed.Get(c) {
			c.WakeAfter(50 * time.Millisecond)
		}
		sp := Spring(c, target.Get(c), SpringSpec{Stiffness: 300, Damping: 30, Mass: 1})
		derived := Lerp(c, 10, 100, sp)
		lerpActive = derived.Active(c)
		Box(c).Size(Px(40), Px(40)).BindTranslateX(derived)
	}, ViewOptions{})
	defer v.Detach()

	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if lerpActive {
		t.Fatal("expected idle Lerp to be inactive")
	}

	armed.Set(true)
	target.Set(1)
	v.stepFrame(16*time.Millisecond, 32*time.Millisecond)
	if !lerpActive {
		t.Fatal("expected active spring Lerp to report Active(c)=true")
	}
	beforeWakeBuilds := builds

	// Advance past WakeAfter(50ms).
	v.stepFrame(60*time.Millisecond, 92*time.Millisecond)
	if builds <= beforeWakeBuilds {
		t.Fatalf("expected WakeAfter to dirty scope; builds stayed at %d", builds)
	}
}

func TestBorderOverlayPassThroughSubtreeAndRetainedClipDraw(t *testing.T) {
	pass := NewState(true)
	childHits := 0
	drawCalls := 0
	var innerBounds geom.RectF

	v := newView(rt.NewSurface(nil, 300, 200, 1), func(c *Ctx) {
		Box(c).Size(Px(200), Px(100)).
			Clip(ClipRounded).Radius(12).
			Border(Border{Width: 4, Color: RGBA(1, 0, 0, 1), Position: BorderOverlay}).
			PassThroughSubtree(pass.Get(c)).
			Body(func() {
				Box(c).Fill().
					OnLayout(func(b, _ geom.RectF) { innerBounds = b }).
					OnClick(func(*InputEvent) { childHits++ }).
					Draw(func(cv *Canvas, r geom.RectF) {
						drawCalls++
						cv.PushClip(r)
						cv.FillRect(r, RGBA(0, 1, 0, 1))
						cv.PopClip()
					})
			})
	}, ViewOptions{})
	defer v.Detach()

	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if innerBounds.W != 200 || innerBounds.H != 100 {
		t.Fatalf("BorderOverlay should not inset layout; got %+v", innerBounds)
	}

	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 50, Button: 0})
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 50, Button: 0})
	if childHits != 0 {
		t.Fatalf("PassThroughSubtree(true) failed to suppress child click; hits=%d", childHits)
	}

	pass.Set(false)
	v.stepFrame(16*time.Millisecond, 32*time.Millisecond)
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 50, Button: 0})
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 50, Button: 0})
	if childHits != 1 {
		t.Fatalf("PassThroughSubtree(false) should restore child click; hits=%d", childHits)
	}
	if drawCalls == 0 {
		t.Fatal("expected Draw callback to execute")
	}
}

func TestPointerCancelOnDragOutAndDragSourceChildClick(t *testing.T) {
	pressed := false
	canceled := 0
	closeClicks := 0
	dragsStarted := 0
	droppedLocal := ""
	seenActiveDrag := false

	v := newView(rt.NewSurface(nil, 400, 300, 1), func(c *Ctx) {
		Scope(c, func(c *Ctx) {
			_, seenActiveDrag = c.ActiveDrag()
		})
		Col(c).Fill().Body(func() {
			// Button 1: uncaptured press -> drag out -> release outside must fire OnPointerCancel.
			Box(c).Size(Px(100), Px(40)).Input(Input{
				OnPointerDown:   func(*InputEvent) { pressed = true },
				OnPointerUp:     func(*InputEvent) { pressed = false },
				OnPointerCancel: func(*InputEvent) { pressed = false; canceled++ },
			})
			// Row 2: DragSource parent with an interactive close button child + DropTarget sibling.
			Row(c).Size(Px(200), Px(40)).
				DragSource(DragSource{
					Threshold: 3,
					OnDragStart: func(*InputEvent) (DragPayload, bool) {
						dragsStarted++
						return DragPayload{Local: "card-42"}, true
					},
				}).
				Body(func() {
					Box(c).Size(Px(24), Px(24)).OnClick(func(*InputEvent) { closeClicks++ })
				})
			Box(c).Size(Px(200), Px(60)).DropTarget(DropTarget{
				AcceptFormats: []transfer.Format{"application/x-custom"},
				OnDrop: func(de *DragEvent) bool {
					if s, ok := de.Local.(string); ok {
						droppedLocal = s
						return true
					}
					return false
				},
			})
		})
	}, ViewOptions{})
	defer v.Detach()

	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)

	// 1. Press inside button 1 (Y=20), release outside (Y=250).
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20, Button: 0})
	if !pressed {
		t.Fatal("expected pressed=true after PointerDown")
	}
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 250, Button: 0})
	if pressed || canceled != 1 {
		t.Fatalf("expected drag-out release to cancel pressed state; pressed=%v canceled=%d", pressed, canceled)
	}

	// 2. Press on child close button (X=10, Y=50) with 6px jitter inside close button -> must click, not drag.
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 50, Button: 0})
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 16, Y: 52})
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 16, Y: 52, Button: 0})
	if closeClicks != 1 || dragsStarted != 0 {
		t.Fatalf("expected child button click without parent drag; closeClicks=%d dragsStarted=%d", closeClicks, dragsStarted)
	}

	// 3. Drag parent row (X=100, Y=55) onto DropTarget (X=100, Y=110) with local-only payload.
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 100, Y: 55, Button: 0})
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 110})
	v.stepFrame(16*time.Millisecond, 32*time.Millisecond)
	if !seenActiveDrag {
		t.Fatal("expected Scope reading ActiveDrag() to rebuild when drag starts without Preview")
	}
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 100, Y: 110, Button: 0})
	v.stepFrame(16*time.Millisecond, 48*time.Millisecond)
	if droppedLocal != "card-42" || seenActiveDrag {
		t.Fatalf("expected local drop and ActiveDrag reset; dropped=%q active=%v", droppedLocal, seenActiveDrag)
	}
}

func TestFocusScopeDirtyQuietBuildFocusPortalWithinAndProvideView(t *testing.T) {
	ctxKey := NewContext(false)
	quietFocus := NewState(false)
	var btnA, btnB, popItem, hostBox Ref
	var aFocused, aVisible, hostWithin, gotCtx bool

	v := newView(rt.NewSurface(nil, 400, 300, 1), func(c *Ctx) {
		ProvideView(c, ctxKey, true)
		if quietFocus.Get(c) {
			btnA.Focus(FocusOpts{Quiet: true, PreventScroll: true})
		}
		Col(c).Ref(&hostBox).Fill().Body(func() {
			Scope(c, func(c *Ctx) {
				gotCtx = ctxKey.Get(c)
				aFocused = btnA.IsFocused()
				aVisible = btnA.IsFocusVisible()
				hostWithin = hostBox.FocusWithin()
				Box(c).Ref(&btnA).Size(Px(80), Px(30)).Focusable()
				Box(c).Ref(&btnB).Size(Px(80), Px(30)).Focusable().TextInput(TextInputOpts{NoInputMethod: true})
			})
		})
		Portal(c, PortalOpts{AnchorRef: &btnA}).Body(func() {
			Box(c).Ref(&popItem).Size(Px(80), Px(30)).Focusable()
		})
	}, ViewOptions{})
	defer v.Detach()

	v.dispatchEvent(input.SurfaceEvent{Kind: input.SurfaceFocus})
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if !gotCtx {
		t.Fatal("expected ProvideView value to be readable in child Scope")
	}

	// Tab focuses btnA with visible ring and rebuilds focus-reading Scope automatically.
	v.dispatchEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	v.stepFrame(16*time.Millisecond, 32*time.Millisecond)
	if !aFocused || !aVisible {
		t.Fatalf("expected Tab focus to update Scope; focused=%v visible=%v", aFocused, aVisible)
	}

	// Focus inside Portal anchored to btnA counts as FocusWithin(hostBox).
	popItem.Focus()
	v.stepFrame(16*time.Millisecond, 48*time.Millisecond)
	if !hostWithin {
		t.Fatal("expected FocusWithin to follow Portal AnchorRef back to hostBox")
	}

	// Build-time Focus(Quiet: true) focuses btnA with IsFocusVisible()==false in the same frame.
	quietFocus.Set(true)
	v.stepFrame(16*time.Millisecond, 64*time.Millisecond)
	if !aFocused || aVisible {
		t.Fatalf("expected build-time Quiet focus to settle in-frame; focused=%v visible=%v", aFocused, aVisible)
	}

	// NoInputMethod with nil Client still routes printable keys to OutcomeTextInput.
	btnB.Focus()
	out := v.dispatchEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Text: "a"})
	if out != input.OutcomeTextInput {
		t.Fatalf("expected NoInputMethod printable key to return OutcomeTextInput, got %v", out)
	}
}

func TestAccessPressEventKindFloatExprBoundsAndConcurrentResources(t *testing.T) {
	var btnRef Ref
	var capturedKind EventKind
	clicked := false
	unbounded := NewState[float32](0.5)
	var exceedClamped, exceedRemap, exceedUpscale, exceedUnbounded bool

	v := newView(rt.NewSurface(nil, 300, 200, 1), func(c *Ctx) {
		raw := UseSpringState(c, 0, SpringSpec{Stiffness: 300, Damping: 30, Mass: 1}).Float(c)
		clampedLerp := Lerp(c, 0.38, 1.0, raw.Clamp(c, 0, 1))
		prog := Spring(c, 1, SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}, 0)
		remapped := prog.Remap(c, 0, 1, 0.9, 1.0)
		upscale := Lerp(c, 0.9, 1.5, prog)
		stateF := StateFloat(c, unbounded)
		exceedClamped = c.v.scaleFloatExceedsUnit(clampedLerp)
		exceedRemap = c.v.scaleFloatExceedsUnit(remapped)
		exceedUpscale = c.v.scaleFloatExceedsUnit(upscale)
		exceedUnbounded = c.v.scaleFloatExceedsUnit(stateF)

		Box(c).Fill().Input(Input{
			OnCapture: func(ev *InputEvent) {
				if ev != nil {
					capturedKind = ev.Kind
				}
			},
		}).Body(func() {
			Box(c).Ref(&btnRef).Size(Px(80), Px(30)).
				Access(Access{Role: pubinput.RoleButton, Label: "Act"}).
				OnClick(func(*InputEvent) { clicked = true })
		})
	}, ViewOptions{})
	defer v.Detach()

	v.dispatchEvent(input.SurfaceEvent{Kind: input.AccessibilityOn})
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if exceedClamped || exceedRemap || !exceedUpscale || !exceedUnbounded {
		t.Fatalf("unexpected scaleFloatExceedsUnit results: clamped=%v remap=%v upscale=%v unbounded=%v",
			exceedClamped, exceedRemap, exceedUpscale, exceedUnbounded)
	}

	v.dispatchEvent(input.SurfaceEvent{
		Kind:   input.AccessAction,
		ID:     uint64(btnRef.nodeID()),
		Action: pubinput.AccessPress,
	})
	if !clicked || capturedKind != EventPointerUp {
		t.Fatalf("expected AccessPress to dispatch synthetic EventPointerUp click; clicked=%v kind=%v", clicked, capturedKind)
	}

	pix := make([]byte, 4*4*4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 16 {
				h, err := v.UploadImageBytes(4, 4, pix, gpu.TexFormatRGBA8Premul)
				if err != nil {
					t.Errorf("UploadImageBytes failed: %v", err)
					return
				}
				_ = v.surf.ResolvedResources()
				v.DeleteImage(h)
			}
		}()
	}
	wg.Wait()
}
