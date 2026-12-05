package ui

import (
	"fmt"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
	"math"
	"testing"
	"time"
)

func TestPortalChildClickNestedModalAndViewportInset(t *testing.T) {
	t.Parallel()
	p1BtnClicks := 0
	p2ChildClicks := 0
	bgClicks := 0
	dismissed := []string{}
	showP2 := NewState(true)
	showTip := NewState(true)
	var backdropRect geom.RectF

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(320), Px(240)).Body(func() {
			Box(c.KeyStr("bg")).Size(Px(80), Px(30)).OnClick(func(*InputEvent) { bgClicks++ })

			// Small 40x20 container hosting a Portal with InsetAll(0) -> must size to viewport (320x240)!
			Box(c.KeyStr("smallParent")).Size(Px(40), Px(20)).Body(func() {
				Col(c.KeyStr("p1")).Portal(PortalOpts{
					Modal:            true,
					DismissOnEscape:  true,
					DismissOnOutside: true,
					OnDismiss:        func() { dismissed = append(dismissed, "p1") },
				}).Inset(InsetAll(0)).OnLayout(func(b, _ geom.RectF) {
					backdropRect = b
				}).Body(func() {
					// Child inside modal Portal (same layer) must remain clickable despite Portal Opaque!
					Box(c.KeyStr("p1Btn")).Size(Px(80), Px(30)).OnClick(func(*InputEvent) {
						p1BtnClicks++
					})

					if showP2.Get(c) {
						Portal(c.KeyStr("p2"), PortalOpts{
							Modal:            true,
							DismissOnEscape:  true,
							DismissOnOutside: false,
							OnDismiss:        func() { dismissed = append(dismissed, "p2"); showP2.Set(false) },
						}).Pos(100, 80).Size(Px(120), Px(80)).Body(func() {
							Box(c.KeyStr("p2Child")).Size(Px(60), Px(30)).OnClick(func(*InputEvent) {
								p2ChildClicks++
							})
						})
					}

					// Non-dismissible non-modal tooltip rendered above p2 must NOT swallow Escape for p2!
					if showTip.Get(c) {
						Portal(c.KeyStr("tip"), PortalOpts{
							ZOrder:           5000,
							Modal:            false,
							DismissOnEscape:  false,
							DismissOnOutside: false,
						}).Pos(220, 10).Size(Px(60), Px(20))
					}
				})
			})
		})
	}, TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if backdropRect.W != 320 || backdropRect.H != 240 {
		t.Fatalf("Portal InsetAll(0) rect = %+v, want 320x240 viewport", backdropRect)
	}

	// Click non-layered child inside modal p2 -> MUST hit p2Child (previously swallowed by Portal FlagExplicitZ + MinZOrder).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 120, Y: 95})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 120, Y: 95})
	if p2ChildClicks != 1 {
		t.Fatalf("expected click on non-layered child inside modal portal p2, got p2ChildClicks=%d", p2ChildClicks)
	}

	// Click over p1Btn while modal p2 is on top -> blocked by p2 (p1's FlagExplicitZ must not punch through p2).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 15})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 15})
	if p1BtnClicks != 0 {
		t.Fatalf("lower modal p1Btn received click behind top modal p2: p1BtnClicks=%d", p1BtnClicks)
	}

	// Escape still dismisses p2 even though non-dismissible non-modal tooltip sits at Z=5000!
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)
	if len(dismissed) != 1 || dismissed[0] != "p2" {
		t.Fatalf("expected Escape to dismiss p2 despite higher tooltip, dismissed=%v", dismissed)
	}

	// Now p1 is top modal -> clicking p1Btn inside p1 succeeds!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 15})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 15})
	if p1BtnClicks != 1 {
		t.Fatalf("expected p1Btn inside p1 clickable after p2 closed, got %d", p1BtnClicks)
	}
	_ = bgClicks
}

func TestInputOnScrollWithoutScrollFacetAndPortalScrollContainment(t *testing.T) {
	t.Parallel()
	sc := NewScrollState()
	wheelEvents := 0
	var lastDY float32

	tv, err := NewTestView(func(c *Ctx) {
		Col(c.KeyStr("scroll")).Size(Px(200), Px(100)).
			ScrollState(sc, ScrollOpts{Axes: ScrollVertical}).
			Body(func() {
				// Node with Input{OnScroll} and NO .Scroll(...) facet (placed inside visible top 40 DIPs).
				Box(c.KeyStr("customWheel")).Size(Px(100), Px(40)).Input(Input{
					OnScroll: func(ie *InputEvent) {
						wheelEvents++
						lastDY = ie.DY
						ie.PreventDefault()
					},
				})
				Box(c.KeyStr("content")).Size(Px(200), Px(400))
				Portal(c.KeyStr("portalWheel"), PortalOpts{}).Pos(110, 10).Size(Px(80), Px(60)).Input(Input{
					OnScroll: func(*InputEvent) {},
				})
			})
	}, TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Wheel over customWheel fires OnScroll even without .Scroll(...).
	out := tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 20, Y: 20, DY: -15, Precise: true})
	if out != input.OutcomeHandled || wheelEvents != 1 || lastDY != -15 {
		t.Fatalf("custom OnScroll without .Scroll failed: out=%v wheelEvents=%d lastDY=%v", out, wheelEvents, lastDY)
	}

	// Wheel inside Portal must NOT scroll ancestor scroll container behind it!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 140, Y: 30, DY: 50, Precise: true})
	tv.StepFrame(16 * time.Millisecond)
	if _, sy := sc.Offset(); sy != 0 {
		t.Fatalf("wheel scroll inside Portal leaked to ancestor ScrollState: sy=%.1f", sy)
	}
}

func TestInputReentrancyHoverReleaseAndHitOrderIntegrity(t *testing.T) {
	t.Parallel()
	hovers := []string{}
	downCount := 0
	showSecond := NewState(true)
	lateDirty := NewState(0)
	var firstClicks, secondClicks int

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(200)).Body(func() {
			// Button that clears hover test + dispatches a re-entrant KeyPressed inside PointerDown!
			Box(c.KeyStr("btn")).Size(Px(80), Px(30)).
				OnHover(func(enter bool) {
					if enter {
						hovers = append(hovers, "enter")
					} else {
						hovers = append(hovers, "leave")
					}
				}).
				Input(Input{
					OnPointerDown: func(ie *InputEvent) {
						downCount++
						if downCount == 1 {
							ie.v.surf.DispatchEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA})
						}
					},
					OnClick: func(*InputEvent) {},
				})

			// Overlapping siblings: clean earlier sibling skipped on partial commit must NOT invert hit order!
			Box(c.KeyStr("zStack")).Size(Px(100), Px(60)).Body(func() {
				if showSecond.Get(c) {
					Box(c.KeyStr("back")).Pos(0, 0).Size(Px(60), Px(40)).Float().Opaque().OnClick(func(*InputEvent) {
						firstClicks++
					}).Input(Input{Opaque: lateDirty.Get(c) >= 0}) // dirty only this early sibling later
				}
				Box(c.KeyStr("front")).Pos(0, 0).Size(Px(60), Px(40)).Float().Opaque().OnClick(func(*InputEvent) {
					secondClicks++
				})
			})
		})
	}, TestViewOptions{Width: 220, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Re-entrant dispatch inside PointerDown must not panic or corrupt path, and releasing outside must clear hover!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 10})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 10})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 190, Y: 190})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 190, Y: 190})
	if len(hovers) != 2 || hovers[0] != "enter" || hovers[1] != "leave" {
		t.Fatalf("expected [enter leave] after releasing pressed button outside, got %v", hovers)
	}

	// Trigger partial rebuild dirtying "back" while skipping clean "front" sibling -> front must STILL win hits!
	lateDirty.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 45})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 45})
	if secondClicks != 1 || firstClicks != 0 {
		t.Fatalf("overlapping hit order inverted: front=%d back=%d", secondClicks, firstClicks)
	}
}

func TestInputCustomHitNodeLocalAndChainingOrder(t *testing.T) {
	t.Parallel()
	underClicks := 0
	topKeyDown := 0
	var customLocalX, customLocalY float32 = -1, -1

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(200)).Body(func() {
			Box(c.KeyStr("spacer")).Size(Px(200), Px(40))
			Box(c.KeyStr("under")).Size(Px(100), Px(40)).OnClick(func(*InputEvent) { underClicks++ })
			// Overlays "under" via Float at offset (30, 50): CustomHit must receive (0..40, 0..40)!
			Box(c.KeyStr("top")).Pos(30, 50).Size(Px(40), Px(40)).Float().
				OnClick(func(*InputEvent) {}).
				HitSlop(Edge{Left: 5, Top: 5, Right: 5, Bottom: 5}).
				Input(Input{
					OnKeyDown: func(*InputEvent) { topKeyDown++ },
					CustomHit: func(lx, ly float32) bool {
						customLocalX, customLocalY = lx, ly
						return math.Hypot(float64(lx-20), float64(ly-20)) <= 15
					},
				})
		})
	}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Center of top is (30+20=50, 50+20=70) -> node-local must be (20, 20), and opaque from OnClick preserved!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 70})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 50, Y: 70})
	if customLocalX != 20 || customLocalY != 20 {
		t.Fatalf("CustomHit received (%.1f, %.1f), want node-local (20, 20)", customLocalX, customLocalY)
	}
	if underClicks != 0 {
		t.Fatalf("Input(...) clobbered OnClick().Opaque: underClicks=%d", underClicks)
	}
	_ = topKeyDown
}

func TestDnDEscapeBlurCancelOcclusionAndNoneReject(t *testing.T) {
	t.Parallel()
	leaves := 0
	drops := 0
	var endRes []transfer.Result
	allowOver := false

	tv, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(300), Px(100)).Body(func() {
			Box(c.KeyStr("src")).Size(Px(60), Px(60)).DragSource(DragSource{
				Threshold: 4,
				OnDragStart: func(*InputEvent) (DragPayload, bool) {
					return DragPayload{
						Data:       transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("x")))),
						Operations: transfer.Copy,
					}, true
				},
				OnDragEnd: func(res transfer.Result) { endRes = append(endRes, res) },
			})
			Box(c.KeyStr("dst")).Size(Px(80), Px(60)).DropTarget(DropTarget{
				AcceptFormats: []transfer.Format{transfer.Text},
				OnDragOver: func(*DragEvent) transfer.Operation {
					if allowOver {
						return transfer.Copy
					}
					return transfer.None
				},
				OnDragLeave: func() { leaves++ },
				OnDrop:      func(*DragEvent) bool { drops++; return true },
			})
		})
	}, TestViewOptions{Width: 300, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// 1. Escape cancels active drag and fires OnDragLeave.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 80, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	if leaves != 1 || len(endRes) != 1 || !endRes[0].Canceled || !endRes[0].Escaped {
		t.Fatalf("Escape drag cancel failed: leaves=%d endRes=%+v", leaves, endRes)
	}

	// 2. Drop when OnDragOver returns transfer.None must NOT call OnDrop (calls OnDragLeave instead).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 80, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 80, Y: 20})
	if drops != 0 || leaves != 2 {
		t.Fatalf("transfer.None OnDragOver allowed drop or skipped leave: drops=%d leaves=%d", drops, leaves)
	}

	// 3. SurfaceBlur cancels non-native active drag cleanly.
	allowOver = true
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 80, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceBlur})
	if _, active := tv.View.ActiveDrag(); active || len(endRes) != 3 || !endRes[2].Canceled || endRes[2].Escaped {
		t.Fatalf("SurfaceBlur drag cancel failed: active=%v endRes=%+v", active, endRes)
	}
}

func TestFocusModalContainmentDisabledShortcutsAndBlurReentrancy(t *testing.T) {
	t.Parallel()
	var keyA, keyRedirect NodeKey
	var blurred int

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Body(func() {
			keyA = Box(c.KeyStr("a")).Size(Px(60), Px(24)).OnBlur(func() {
				blurred++
				c.Focus(keyRedirect) // re-entrant Focus inside OnBlur!
			}).Key()
			keyRedirect = Box(c.KeyStr("redir")).Size(Px(60), Px(24)).Focusable().Key()

			// Disabled focusable with CaptureShortcuts must NOT turn ShortcutCapture on!
			Box(c.KeyStr("disCap")).Size(Px(60), Px(24)).
				FocusNode(FocusNode{Disabled: true, CaptureShortcuts: true})

			Portal(c.KeyStr("modal"), PortalOpts{Modal: true}).Pos(100, 20).Size(Px(140), Px(100)).Body(func() {
				Box(c.KeyStr("m1")).Size(Px(60), Px(24)).Focusable()
				Box(c.KeyStr("m2")).Size(Px(60), Px(24)).Focusable()
			})
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if tv.Harness.ShortcutCapture() {
		t.Fatal("disabled FocusNode with CaptureShortcuts enabled ShortcutCapture globally")
	}

	// Tab inside modal portal (with FocusTrap=false) must stay inside modal m1 <-> m2!
	m1Key := cKeyStr(tv.View, "m1")
	m2Key := cKeyStr(tv.View, "m2")
	tv.View.Focus(m1Key)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if !tv.View.IsFocused(m2Key) {
		got, _ := tv.View.FocusedKey()
		t.Fatalf("Tab moved to %v, want m2 inside modal", got)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if !tv.View.IsFocused(m1Key) {
		got, _ := tv.View.FocusedKey()
		t.Fatalf("Tab escaped modal to %v, want wrap to m1", got)
	}

	// Re-entrant Focus inside OnBlur must not be clobbered by original target.
	tv.View.Focus(keyA)
	tv.View.Focus(m1Key)
	if blurred != 1 || !tv.View.IsFocused(keyRedirect) {
		got, _ := tv.View.FocusedKey()
		t.Fatalf("OnBlur redirect failed: blurred=%d focused=%v (want %v)", blurred, got, keyRedirect)
	}
}

func TestIMEAutoFocusableEmojiCompositionCancelAndSuppressReset(t *testing.T) {
	t.Parallel()
	client := newTestUTF16TextClient("hi", 2)
	var fieldKey NodeKey

	tv, err := NewTestView(func(c *Ctx) {
		// Note: TextInput called WITHOUT .Focusable() -> must auto-enable focusable!
		fieldKey = Box(c.KeyStr("field")).Size(Px(200), Px(30)).
			TextInput(client, input.TextPurposeNormal).
			OnKeyDown(func(ie *InputEvent) {
				if ie.Key == input.KeyLeft {
					ie.StopPropagation() // handled without companion TextInput
				}
			}).Key()
	}, TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(fieldKey)
	if !tv.Harness.TextInputState().Active {
		t.Fatal("Box.TextInput without explicit .Focusable() did not auto-focus / activate IME")
	}

	// Emoji preedit uses rune->UTF-16 conversion: caret rune 2 on "😀a" -> UTF-16 offset 3!
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextComposition, Text: "😀a", Caret: 2})
	if sel := client.Selection(); sel.Range.Start != 5 || sel.Range.End != 5 {
		t.Fatalf("emoji composition caret = %+v, want UTF-16 offset 5", sel.Range)
	}

	// Canceled composition discards marked text cleanly.
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextComposition, Canceled: true})
	if got := client.String(); got != "hi" {
		t.Fatalf("canceled composition left text %q, want 'hi'", got)
	}

	// Handled KeyLeft + KeyReleased must not swallow subsequent standalone TextInput!
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyReleased, Key: input.KeyLeft})
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "!"})
	if got := client.String(); got != "hi!" {
		t.Fatalf("handled KeyLeft swallowed later TextInput: got %q, want 'hi!'", got)
	}

	// Handled KeyLeft WITHOUT KeyReleased must also not swallow subsequent standalone TextInput!
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "?"})
	if got := client.String(); got != "hi!?" {
		t.Fatalf("handled KeyLeft without KeyReleased swallowed later TextInput: got %q, want 'hi!?'", got)
	}
}

type focusedVirtList struct {
	mockVirtualListProvider
	focusedIdx int
}

func (f *focusedVirtList) AccessFocusedChild() (int, bool) {
	return f.focusedIdx, f.focusedIdx >= 0 && f.focusedIdx < f.totalRows
}

func TestAccessibilityOffOnResetScrollOffsetVirtualFocusAndOOB(t *testing.T) {
	t.Parallel()
	fv := &focusedVirtList{
		mockVirtualListProvider: mockVirtualListProvider{totalRows: 100, clickedRow: -1},
		focusedIdx:              12,
	}
	sc := NewScrollState()
	disClicks := 0
	var disKey, listKey NodeKey

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(240), Px(200)).Body(func() {
			disKey = Box(c.KeyStr("dis")).Size(Px(80), Px(24)).
				FocusNode(FocusNode{Disabled: true}).
				OnClick(func(*InputEvent) { disClicks++ }).
				AccessLabel(input.RoleButton, "Disabled Btn").Key()

			listKey = Col(c.KeyStr("vlist")).Size(Px(200), Px(100)).
				ScrollState(sc, ScrollOpts{Axes: ScrollVertical}).
				Focusable().
				Access(Access{Role: input.RoleList, Label: "VList"}).
				AccessVirtual(fv).
				Body(func() {
					Box(c.KeyStr("content")).Size(Px(200), Px(400))
				}).Key()
		})
	}, TestViewOptions{Width: 240, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(listKey)
	sc.ScrollTo(0, 30)
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(16 * time.Millisecond)

	tree, _ := tv.Harness.AccessTree()
	if tree == nil || len(tree.Nodes) < 100 {
		t.Fatalf("expected virtual AX tree, got %+v", tree)
	}
	listID := tv.View.keyToNode[listKey]
	if tree.Focus != virtualAccessID(listID, 12) {
		t.Fatalf("AccessTree.Focus = %d, want virtual child 12 (%d)", tree.Focus, virtualAccessID(listID, 12))
	}

	// Row 0 bounds must subtract scroll offset 30 -> Y = 24 - 30 = -6.
	var row0 input.AccessNode
	var disNode input.AccessNode
	for _, n := range tree.Nodes {
		if n.ID == virtualAccessID(listID, 0) {
			row0 = n
		}
		if n.ID == uint64(tv.View.keyToNode[disKey]) {
			disNode = n
		}
	}
	if row0.Bounds.Y != -6 {
		t.Fatalf("virtual row 0 Y = %.1f, want -6 (listY=24 - scroll=30)", row0.Bounds.Y)
	}
	if disNode.States&input.AccessDisabled == 0 {
		t.Fatalf("expected AccessDisabled set on disabled button: %+v", disNode.States)
	}

	// Disabled AccessPress must NOT fire OnClick, and OOB virtual AccessAction must not panic/fire.
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: disNode.ID, Action: input.AccessPress})
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: virtualAccessID(listID, 999), Action: input.AccessPress})
	if disClicks != 0 || fv.clickedRow != -1 {
		t.Fatalf("disClicks=%d clickedRow=%d, want 0, -1", disClicks, fv.clickedRow)
	}

	// AccessibilityOff -> AccessibilityOn cycle re-emits clean Reset tree.
	tv.Harness.SetAccessibility(false)
	if tv.View.surf.AccessibilityOn() {
		t.Fatal("expected AccessibilityOn=false after toggle off")
	}
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(32 * time.Millisecond)
	tree2, _ := tv.Harness.AccessTree()
	if tree2 == nil || len(tree2.Nodes) < 100 {
		t.Fatalf("expected clean AccessTree reset after Off->On toggle, got %+v", tree2)
	}
	_ = fmt.Sprint(tree2.Focus)
}
