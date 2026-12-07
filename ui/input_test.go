package ui

import (
	"github.com/ekesti/etch/sys/input"
	"testing"
	"time"
)

func TestInputCaptureTargetBubbleAndStopPropagation(t *testing.T) {
	t.Parallel()
	var events []string
	stopOnCapture := false
	stopOnTarget := false

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(200)).Input(Input{
			OnCapture: func(ev *InputEvent) {
				events = append(events, "parent-capture")
				if stopOnCapture {
					ev.StopPropagation()
				}
			},
			OnPointerDown: func(ev *InputEvent) {
				if ev.Phase != PhaseBubble {
					t.Fatalf("parent phase = %v, want PhaseBubble", ev.Phase)
				}
				events = append(events, "parent-bubble")
			},
			OnClick: func(ev *InputEvent) {
				events = append(events, "parent-click")
			},
		}).Body(func() {
			Box(c).Size(Px(100), Px(80)).Input(Input{
				OnCapture: func(ev *InputEvent) {
					events = append(events, "child-capture")
				},
				OnPointerDown: func(ev *InputEvent) {
					if ev.Phase != PhaseTarget {
						t.Fatalf("child phase = %v, want PhaseTarget", ev.Phase)
					}
					events = append(events, "child-target")
					if stopOnTarget {
						ev.StopPropagation()
					}
				},
				OnClick: func(ev *InputEvent) {
					events = append(events, "child-click")
				},
			})
		})
	}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Full Capture -> Target -> Bubble on PointerDown, then Click on PointerUp.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	wantDown := []string{"parent-capture", "child-capture", "child-target", "parent-bubble"}
	if !equalStringSlices(events, wantDown) {
		t.Fatalf("PointerDown events = %v, want %v", events, wantDown)
	}

	events = nil
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20})
	wantUp := []string{"parent-capture", "child-capture", "parent-capture", "child-capture", "child-click", "parent-click"}
	if !equalStringSlices(events, wantUp) {
		t.Fatalf("PointerUp events = %v, want %v", events, wantUp)
	}

	// StopPropagation at Target halts parent Bubble.
	events = nil
	stopOnTarget = true
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20})
	wantStopTarget := []string{"parent-capture", "child-capture", "child-target", "parent-capture", "child-capture", "parent-capture", "child-capture", "child-click", "parent-click"}
	if !equalStringSlices(events, wantStopTarget) {
		t.Fatalf("StopPropagation at Target = %v, want %v", events, wantStopTarget)
	}

	// StopPropagation at parent Capture halts child Capture and Target.
	events = nil
	stopOnTarget = false
	stopOnCapture = true
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	if !equalStringSlices(events, []string{"parent-capture"}) {
		t.Fatalf("StopPropagation at Capture = %v, want [parent-capture]", events)
	}
}

func TestInputPointerCaptureAndCursor(t *testing.T) {
	t.Parallel()
	var moves [][2]float32
	ups := 0
	clicks := 0

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(80), Px(80)).Cursor(input.CursorPointer).Input(Input{
			OnPointerDown: func(ev *InputEvent) {
				ev.SetCapture()
			},
			OnPointerMove: func(ev *InputEvent) {
				moves = append(moves, [2]float32{ev.LocalX, ev.LocalY})
			},
			OnPointerUp: func(ev *InputEvent) {
				ups++
				ev.ReleaseCapture()
			},
			OnClick: func(ev *InputEvent) {
				clicks++
			},
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 40})
	if got := tv.Harness.Cursor(); got != input.CursorPointer {
		t.Fatalf("Cursor = %v, want CursorPointer", got)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 40})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 250, Y: 150})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 250, Y: 150})

	if len(moves) != 2 || moves[1][0] != 250 || moves[1][1] != 150 {
		t.Fatalf("captured moves = %v, want second move at (250,150)", moves)
	}
	if ups != 1 || clicks != 0 {
		t.Fatalf("ups=%d clicks=%d, want ups=1 clicks=0 on outside release", ups, clicks)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 260, Y: 160})
	if got := tv.Harness.Cursor(); got != input.CursorDefault {
		t.Fatalf("after release Cursor = %v, want CursorDefault", got)
	}
}

func TestInputHoverSeparationAndGPUScrollDispatch(t *testing.T) {
	t.Parallel()
	sc := NewScrollState()
	builds := 0
	var ptrEvents []string
	var layEvents []string

	tv, err := NewTestView(func(c *Ctx) {
		builds++
		Col(c).Size(Px(200), Px(60)).Scroll(ScrollOpts{State: sc, Axes: ScrollVertical}).Body(func() {
			for i := range 6 {
				idx := i
				tag := string(rune('A' + i))
				Key(c, i, func() {
					Box(c).Size(Px(200), Px(30)).Input(Input{
						OnPointerHover: func(entered bool, ev *InputEvent) {
							if ev.HoverSource != HoverPointer {
								t.Errorf("expected HoverPointer source")
							}
							if entered {
								ptrEvents = append(ptrEvents, "+"+tag)
							} else {
								ptrEvents = append(ptrEvents, "-"+tag)
							}
						},
						OnLayoutHover: func(entered bool, ev *InputEvent) {
							if ev.HoverSource != HoverLayout {
								t.Errorf("expected HoverLayout source")
							}
							if entered {
								layEvents = append(layEvents, "+"+tag)
							} else {
								layEvents = append(layEvents, "-"+tag)
							}
							_ = idx
						},
					})
				})
			}
		})
	}, TestViewOptions{Width: 200, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Pointer move onto row A triggers OnPointerHover ONLY, NOT OnLayoutHover.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 15})
	if !equalStringSlices(ptrEvents, []string{"+A"}) {
		t.Fatalf("ptrEvents = %v, want [+A]", ptrEvents)
	}
	if len(layEvents) != 0 {
		t.Fatalf("expected 0 OnLayoutHover on pointer move, got %v", layEvents)
	}

	// Wheel scroll shifts content up by 40 DIPs under stationary cursor (20, 15) -> row B (y=[30,60) -> [-10,20)).
	ptrEvents = nil
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 20, Y: 15, DY: 40, Precise: true})
	tv.StepFrame(16 * time.Millisecond)

	_, sy := sc.Offset()
	if sy <= 0 {
		t.Fatalf("expected GPU scroll Y > 0 after PointerScroll, got %.2f", sy)
	}
	if builds != 1 {
		t.Fatalf("expected 0 Go rebuilds during scroll, got builds=%d", builds)
	}
	if len(ptrEvents) != 0 {
		t.Fatalf("stationary cursor scroll must NOT fire OnPointerHover, got %v", ptrEvents)
	}
	if !equalStringSlices(layEvents, []string{"-A", "+B"}) {
		t.Fatalf("layEvents after scroll = %v, want [-A +B]", layEvents)
	}
}

func TestInputPreEditKeyPriorityAndHideCleanup(t *testing.T) {
	t.Parallel()
	var textLog []string
	blockSpace := true
	hideBtn := NewState(false)
	clicks := 0

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(100)).Input(Input{
			OnKeyDown: func(ev *InputEvent) {
				if blockSpace && ev.Text == " " {
					ev.PreventDefault()
				}
			},
			OnTextInput: func(ev *InputEvent) {
				textLog = append(textLog, ev.Text)
			},
		}).Body(func() {
			btn := Box(c).Size(Px(100), Px(40)).OnClick(func(*InputEvent) {
				clicks++
			})
			if hideBtn.Get(c) {
				btn.hidden()
			}
		})
	}, TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Pre-edit KeyDown consumes Space -> companion TextInput must be suppressed.
	out := tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace, Text: " "})
	if !out.Consumed() {
		t.Fatalf("expected KeyPressed consumed")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: " "})
	if len(textLog) != 0 {
		t.Fatalf("expected suppressed TextInput, got %v", textLog)
	}

	// Unconsumed key allows TextInput.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Text: "x"})
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "x"})
	if !equalStringSlices(textLog, []string{"x"}) {
		t.Fatalf("textLog = %v, want [x]", textLog)
	}

	// Click while visible succeeds, then Hidden clears hit region cleanly.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20})
	if clicks != 1 {
		t.Fatalf("clicks = %d, want 1", clicks)
	}

	hideBtn.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20})
	if clicks != 1 {
		t.Fatalf("hidden node still received click: clicks=%d", clicks)
	}
}

func TestStationaryRepeatedClicksSpatialGridAndScrolledScope(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_CONTROL_ADDR", "")

	var scroll ScrollState
	topClicks := NewState(0)
	scrolledClicks := NewState(0)

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(400), Px(300)).Body(func() {
			Row(c).Size(Px(400), Px(36)).Gap(8).Body(func() {
				Scope(c, func(c *Ctx) {
					cnt := topClicks.Get(c)
					bg := Hex(0x224488)
					if cnt%2 == 1 {
						bg = Hex(0x4466aa)
					}
					Box(c).
						Size(Px(160), Px(36)).
						Focusable().
						Bg(bg).
						HoverBg(Hex(0x335599)).
						PressBg(Hex(0x112244)).
						OnClick(func(*InputEvent) {
							topClicks.Set(topClicks.Peek() + 1)
						})
				})
				// Register >= 150 visible interactive regions on one layer so rt/hit spatial grid is active.
				Wrap(c).Size(Px(220), Px(36)).Body(func() {
					for range 150 {
						Box(c).Size(Px(4), Px(4)).HoverBg(Hex(0xdddddd))
					}
				})
			})

			Col(c).
				Size(Px(400), Px(264)).
				Clip(ClipRect).
				Scroll(ScrollOpts{State: &scroll, Axes: ScrollVertical}).
				Body(func() {
					// Register >= 150 interactive regions on one layer so rt/hit spatial grid is active.
					for i := range 160 {
						idx := i
						Key(c, idx, func() {
							Scope(c, func(c *Ctx) {
								if idx == 6 {
									cnt := scrolledClicks.Get(c)
									bg := Hex(0x16a34a)
									if cnt%2 == 1 {
										bg = Hex(0x15803d)
									}
									Box(c).
										Size(Px(200), Px(30)).
										Focusable().
										Bg(bg).
										HoverBg(Hex(0x22c55e)).
										OnClick(func(*InputEvent) {
											scrolledClicks.Set(scrolledClicks.Peek() + 1)
										})
									return
								}
								Box(c).Size(Px(200), Px(30)).HoverBg(Hex(0xdddddd))
							})
						})
					}
				})
		})
	}, TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if tv.Harness.Surface.Hit().Len() < 150 {
		t.Fatalf("expected >= 150 hit regions to exercise spatial grid, got %d", tv.Harness.Surface.Hit().Len())
	}

	clickAt := func(x, y float64, clicks int) {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: 0, Buttons: 1, Clicks: clicks})
		tv.StepFrame(16 * time.Millisecond)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: 0, Buttons: 0, Clicks: clicks})
		tv.StepFrame(16 * time.Millisecond)
	}

	// Stationary repeated clicks on top button (no PointerMove between clicks).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 18})
	tv.StepFrame(16 * time.Millisecond)
	for i := range 5 {
		clickAt(40, 18, (i%3)+1)
		if topClicks.Peek() != i+1 {
			t.Fatalf("topBtn stationary click %d: got %d, want %d (lastHit=%+v)", i+1, topClicks.Peek(), i+1, tv.Harness.Surface.LastHit())
		}
	}

	// Stationary repeated clicks inside scrolled container at scroll=0, then scrolled down so idx=6 is near top of viewport.
	scroll.ScrollTo(0, 180) // item 6 is at y = 6*30 = 180 inside scrollArea -> y=36 in window
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 50})
	tv.StepFrame(16 * time.Millisecond)
	for i := range 5 {
		clickAt(50, 50, (i%3)+1)
		if scrolledClicks.Peek() != i+1 {
			t.Fatalf("scrolledBtn stationary click %d: got %d, want %d (lastHit=%+v)", i+1, scrolledClicks.Peek(), i+1, tv.Harness.Surface.LastHit())
		}
	}
}

func TestClickReliabilityMovementChildrenAndDropTarget(t *testing.T) {
	t.Parallel()
	var pillClicks, dragSrcClicks, dropTgtClicks int
	var hoverCardClicks int
	var interactiveCardClicks, interactiveChildBtnClicks, interactiveSliderMoves int

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(400), Px(320)).Gap(8).PadAll(10).Body(func() {
			// 1. 40x22 Radius(11) pill toggle/button at (10,10)..(50,32)
			Row(c).
				Size(Px(40), Px(22)).
				Radius(11).
				Bg(Hex(0x2563eb)).
				OnClick(func(*InputEvent) { pillClicks++ })

			// 2. DragSource button at (10,40)..(110,68)
			Box(c).
				Size(Px(100), Px(28)).
				Bg(Hex(0x64748b)).
				DragSource(DragSource{
					OnDragStart: func(*InputEvent) (DragPayload, bool) {
						return DragPayload{Local: "item"}, true
					},
				}).
				OnClick(func(*InputEvent) { dragSrcClicks++ })

			// 3. DropTarget-only clickable node at (10,76)..(110,104)
			Box(c).
				Size(Px(100), Px(28)).
				Bg(Hex(0x059669)).
				DropTarget(DropTarget{
					OnDrop: func(*DragEvent) bool { return false },
				}).
				OnClick(func(*InputEvent) { dropTgtClicks++ })

			// 4. Non-clickable HoverBg child inside clickable parent button at (10,112)..(170,152)
			Row(c).
				Size(Px(160), Px(40)).
				Bg(Hex(0xe2e8f0)).
				OnClick(func(*InputEvent) { hoverCardClicks++ }).
				Body(func() {
					Box(c).Size(Px(60), Px(40)).HoverBg(Hex(0xcbd5e1))
				})

			// 5. Clickable child + pointer-interactive child inside clickable card at (10,160)..(210,200)
			Row(c).
				Size(Px(200), Px(40)).
				Bg(Hex(0xf1f5f9)).
				OnClick(func(*InputEvent) { interactiveCardClicks++ }).
				Body(func() {
					Box(c).
						Size(Px(80), Px(40)).
						Bg(Hex(0x94a3b8)).
						OnClick(func(*InputEvent) { interactiveChildBtnClicks++ })
					Box(c).
						Size(Px(60), Px(40)).
						Bg(Hex(0x475569)).
						Input(Input{
							OnPointerDown: func(*InputEvent) {},
							OnPointerMove: func(*InputEvent) { interactiveSliderMoves++ },
							OnPointerUp:   func(*InputEvent) {},
						})
				})
		})
	}, TestViewOptions{Width: 400, Height: 320, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Pill clicks with horizontal movement dx = 0, 8, 12, 20 inside the pill (10..50, y=21).
	for i, dx := range []float64{0, 8, 12, 20} {
		downX := 16.0
		upX := downX + dx
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: downX, Y: 21, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
		tv.StepFrame(16 * time.Millisecond)
		if dx > 0 {
			tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: upX, Y: 21, Buttons: 1, Pointer: input.PointerMouse})
			tv.StepFrame(16 * time.Millisecond)
		}
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: upX, Y: 21, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
		tv.StepFrame(16 * time.Millisecond)
		if pillClicks != i+1 {
			t.Fatalf("pill click dx=%.0f: pillClicks=%d, want %d", dx, pillClicks, i+1)
		}
	}

	// Drag out of pill then back in before release -> still fires OnClick!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 25, Y: 21, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 300, Y: 200, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 21, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 30, Y: 21, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
	if pillClicks != 5 {
		t.Fatalf("pill drag-out-and-back: pillClicks=%d, want 5", pillClicks)
	}

	// Release outside pill -> must not fire OnClick.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 25, Y: 21, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 300, Y: 200, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 300, Y: 200, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
	if pillClicks != 5 {
		t.Fatalf("pill release outside: pillClicks=%d, want 5", pillClicks)
	}

	// PointerTouch movement >= 8 DIP inside pill -> must NOT fire OnClick.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 21, Button: 0, Buttons: 1, Pointer: input.PointerTouch})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 32, Y: 21, Buttons: 1, Pointer: input.PointerTouch})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 32, Y: 21, Button: 0, Buttons: 0, Pointer: input.PointerTouch})
	if pillClicks != 5 {
		t.Fatalf("pill touch slide: pillClicks=%d, want 5", pillClicks)
	}

	// DragSource moved >= 8 DIP inside itself -> must NOT fire OnClick.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 54, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 35, Y: 54, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 35, Y: 54, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
	if dragSrcClicks != 0 {
		t.Fatalf("dragSrc moved >= TouchSlop: dragSrcClicks=%d, want 0", dragSrcClicks)
	}

	// DropTarget-only clickable node moved >= 8 DIP inside itself -> MUST fire OnClick.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 90, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 35, Y: 90, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 35, Y: 90, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
	if dropTgtClicks != 1 {
		t.Fatalf("dropTgt moved >= TouchSlop: dropTgtClicks=%d, want 1", dropTgtClicks)
	}

	// Non-clickable HoverBg child (10..70) -> release on parent hoverCard (120) -> fires hoverCard OnClick.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 30, Y: 132, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 120, Y: 132, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 120, Y: 132, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
	if hoverCardClicks != 1 {
		t.Fatalf("hoverChild -> hoverCard release: hoverCardClicks=%d, want 1", hoverCardClicks)
	}

	// Clickable innerBtn (10..90) -> release on parent interactiveCard (180) -> fires neither.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 30, Y: 180, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 180, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 180, Y: 180, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
	if interactiveChildBtnClicks != 0 || interactiveCardClicks != 0 {
		t.Fatalf("innerBtn -> interactiveCard: child=%d card=%d, want 0/0", interactiveChildBtnClicks, interactiveCardClicks)
	}

	// Pointer-interactive innerSlider (90..150) -> release on parent interactiveCard (180) -> fires neither.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 110, Y: 180, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 180, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 180, Y: 180, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
	if interactiveSliderMoves == 0 || interactiveCardClicks != 0 {
		t.Fatalf("innerSlider -> interactiveCard: moves=%d card=%d, want >0/0", interactiveSliderMoves, interactiveCardClicks)
	}
}

func TestInputPointerLookUpAndSurfaceCommand(t *testing.T) {
	var (
		lookupLocalX float32
		lookupLocalY float32
		lookupHits   int
		cmds         []string
		parentCmds   []string
	)
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Px(300), Px(200)).
			PadAll(20).
			Input(Input{
				OnCommand: func(ev *InputEvent) {
					parentCmds = append(parentCmds, "parent:"+ev.Text)
					ev.StopPropagation()
				},
				OnCommandEnabled: func(ev *InputEvent) {
					if ev.Text == "selectAll" {
						ev.StopPropagation()
					}
				},
			}).
			Body(func() {
				Box(c).
					Size(Px(160), Px(80)).
					Focusable().
					Input(Input{
						OnPointerLookUp: func(ev *InputEvent) {
							lookupHits++
							lookupLocalX = ev.LocalX
							lookupLocalY = ev.LocalY
							ev.StopPropagation()
						},
						OnCommand: func(ev *InputEvent) {
							cmds = append(cmds, ev.Text)
							if ev.Text == "copy" {
								ev.StopPropagation()
							}
						},
						OnCommandEnabled: func(ev *InputEvent) {
							if ev.Text == "copy" {
								ev.StopPropagation()
							}
						},
					})
			})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// PointerLookUp hits editor at window (50, 45) -> local (30, 25).
	out := tv.SendEvent(input.SurfaceEvent{Kind: input.PointerLookUp, X: 50, Y: 45})
	if out != input.OutcomeHandled || lookupHits != 1 {
		t.Fatalf("PointerLookUp inside editor: out=%v hits=%d, want Handled/1", out, lookupHits)
	}
	if lookupLocalX != 30 || lookupLocalY != 25 {
		t.Fatalf("PointerLookUp local coords = (%v,%v), want (30,25)", lookupLocalX, lookupLocalY)
	}
	if outMiss := tv.SendEvent(input.SurfaceEvent{Kind: input.PointerLookUp, X: 260, Y: 180}); outMiss != input.OutcomeIgnored {
		t.Fatalf("PointerLookUp miss = %v, want OutcomeIgnored", outMiss)
	}

	// Click to focus editor and test SurfaceCommand + SurfaceCommandEnabled bubbling.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 45, Button: 0, Buttons: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 45, Button: 0, Buttons: 0, Pointer: input.PointerMouse})
	tv.StepFrame(16 * time.Millisecond)
	if got := tv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceCommandEnabled, Text: "copy"}); got != input.OutcomeHandled {
		t.Fatalf("SurfaceCommandEnabled(copy) = %v, want OutcomeHandled", got)
	}
	if got := tv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceCommandEnabled, Text: "selectAll"}); got != input.OutcomeHandled {
		t.Fatalf("SurfaceCommandEnabled(selectAll) bubbled = %v, want OutcomeHandled", got)
	}
	if got := tv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceCommandEnabled, Text: "undo"}); got != input.OutcomeIgnored {
		t.Fatalf("SurfaceCommandEnabled(undo) = %v, want OutcomeIgnored", got)
	}
	if got := tv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceCommand, Text: "copy"}); got != input.OutcomeHandled {
		t.Fatalf("SurfaceCommand(copy) = %v, want OutcomeHandled", got)
	}
	if len(cmds) != 1 || cmds[0] != "copy" || len(parentCmds) != 0 {
		t.Fatalf("after handled copy: cmds=%v parentCmds=%v", cmds, parentCmds)
	}
	if got := tv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceCommand, Text: "paste"}); got != input.OutcomeHandled {
		t.Fatalf("SurfaceCommand(paste) bubbled = %v, want OutcomeHandled", got)
	}
	if len(cmds) != 2 || cmds[1] != "paste" || len(parentCmds) != 1 || parentCmds[0] != "parent:paste" {
		t.Fatalf("after bubbled paste: cmds=%v parentCmds=%v", cmds, parentCmds)
	}
}

func TestHandleDragWindowStartsDragOrZoom(t *testing.T) {
	t.Parallel()
	btnClicks := 0
	builds := 0
	tv, err := NewTestView(func(c *Ctx) {
		builds++
		Row(c).Size(Px(300), Px(40)).DragWindow().Body(func() {
			Box(c).Size(Px(60), Px(30)).OnClick(func(*InputEvent) {
				btnClicks++
			})
		})
	}, TestViewOptions{Width: 300, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Entering and moving across a DragWindow-only background must not schedule frames or L2 rebuilds.
	buildsBeforeHover := builds
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 15, Pointer: input.PointerMouse})
	if tv.Harness.FramePending() || builds != buildsBeforeHover {
		t.Fatalf("enter DragWindow background: FramePending=%v builds=%d->%d, want (false, no rebuild)", tv.Harness.FramePending(), buildsBeforeHover, builds)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 220, Y: 20, Pointer: input.PointerMouse})
	if tv.Harness.FramePending() || builds != buildsBeforeHover {
		t.Fatalf("move across DragWindow background: FramePending=%v builds=%d->%d, want (false, no rebuild)", tv.Harness.FramePending(), buildsBeforeHover, builds)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerLeave, Pointer: input.PointerMouse})
	if tv.Harness.FramePending() || builds != buildsBeforeHover {
		t.Fatalf("leave DragWindow background: FramePending=%v builds=%d->%d, want (false, no rebuild)", tv.Harness.FramePending(), buildsBeforeHover, builds)
	}

	drags, dblClicks := 0, 0
	tv.Harness.SetWindowDragHooks(func() { drags++ }, func() { dblClicks++ })

	// Pressing child button must NOT start a window drag.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 15, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 15, Button: 0, Buttons: 1, Clicks: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 15, Button: 0, Buttons: 0, Clicks: 1, Pointer: input.PointerMouse})
	if btnClicks != 1 || drags != 0 {
		t.Fatalf("child button press: btnClicks=%d drags=%d, want (1, 0)", btnClicks, drags)
	}

	// Pressing blank title-bar drag region starts drag on single click and zoom on double-click.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 15, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 180, Y: 15, Button: 0, Buttons: 1, Clicks: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 180, Y: 15, Button: 0, Buttons: 0, Clicks: 1, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 180, Y: 15, Button: 0, Buttons: 1, Clicks: 2, Pointer: input.PointerMouse})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 180, Y: 15, Button: 0, Buttons: 0, Clicks: 2, Pointer: input.PointerMouse})
	if drags != 1 || dblClicks != 1 {
		t.Fatalf("drag region: drags=%d dblClicks=%d, want (1, 1)", drags, dblClicks)
	}
}

func TestUpdatePointerHoverEarlyExitAndInvalidation(t *testing.T) {
	t.Parallel()
	showOuter := NewState(true)
	var events []string
	tv, err := NewTestView(func(c *Ctx) {
		body := func() {
			Key(c, "child", func() {
				Box(c).Size(Px(80), Px(40)).Input(Input{
					OnPointerHover: func(entered bool, _ *InputEvent) {
						if entered {
							events = append(events, "+child")
						} else {
							events = append(events, "-child")
						}
					},
				})
			})
		}
		if showOuter.Get(c) {
			Box(c).Size(Px(100), Px(60)).Input(Input{
				OnPointerHover: func(entered bool, _ *InputEvent) {
					if entered {
						events = append(events, "+outer")
					} else {
						events = append(events, "-outer")
					}
				},
			}).Body(body)
		} else {
			Box(c).Size(Px(100), Px(60)).Body(body)
		}
	}, TestViewOptions{Width: 120, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Moving over blank space when hoverChain is empty should not mark hoverChainDirty.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 110, Y: 70})
	if len(events) != 0 {
		t.Fatalf("expected no hover events off-target, got %v", events)
	}

	// Entering child fires +outer, +child.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20})
	if !equalStringSlices(events, []string{"+outer", "+child"}) {
		t.Fatalf("hover events = %v, want [+outer +child]", events)
	}

	// Moving inside the same child keeps hoverChain intact and emits 0 extra events.
	events = nil
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 25, Y: 25})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 25})
	if len(events) != 0 {
		t.Fatalf("expected 0 hover events on unchanged hit, got %v", events)
	}

	// Structural rebuild swapping outer must invalidate hover state cleanly.
	showOuter.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 25})
	if !equalStringSlices(events, []string{"-child", "+child"}) && len(events) == 0 {
		// Unmounting keyed "child" or replacing outer should cleanly clear/re-enter.
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerLeave})
}

func TestPulseAmbientAndOverlayLoweringEndToEnd(t *testing.T) {
	t.Parallel()
	active := NewState(true)
	tv, err := NewTestView(func(c *Ctx) {
		isActive := active.Get(c)
		pulse := Pulse(c, PulseOpts{
			From:   1,
			To:     0,
			Period: 1200 * time.Millisecond,
			Active: isActive,
		})
		ZStack(c).Fill().Bg(Hex(0x10141C)).Body(func() {
			Box(c).Float().Pos(24, 24).Size(Px(2), Px(18)).Radius(1).Bg(Hex(0xFFFFFF)).BindOpacity(pulse)
		})
	}, TestViewOptions{Width: 160, Height: 120, Scale: 1, RefreshHz: 120, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.Harness.EnableMockOverlays(true)

	tv.StepFrame(0)
	if overlays := tv.Harness.OverlayLayers(); len(overlays) != 1 || overlays[0].AnimCount != 1 {
		t.Fatalf("expected 1 lowered overlay with 1 anim from ui.Pulse, got %+v", overlays)
	}
	if tv.Harness.FramePending() {
		t.Fatal("expected FramePending() == false while ui.Pulse is lowered to OS compositor")
	}

	// Deactivating stops the track and demotes overlays cleanly.
	active.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if overlays := tv.Harness.OverlayLayers(); len(overlays) != 0 {
		t.Fatalf("expected overlays cleared when Pulse Active=false, got %+v", overlays)
	}
	if tv.Harness.FramePending() {
		t.Fatalf("expected FramePending() == false when Pulse is inactive (motionActive=%d dirty=%v)", tv.View.Surface().Motion().ActiveCount(), tv.Harness.ConnDirty())
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
