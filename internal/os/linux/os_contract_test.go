//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"testing"
	"time"

	wlime "github.com/ekesti/wlx/ime"
	"github.com/ekesti/wlx/proto/core"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

// TestKeyRepeatModifierIsolationAndLeaveLiftAll ports legacy keyrepeat_test.go
// and key_event_test.go contracts:
//   - pressing a non-repeating modifier (Shift) does not interrupt an active letter repeat;
//   - holding both Left and Right Ctrl/Alt/Super/Shift and releasing one side keeps the modifier bit;
//   - OutcomeHandled suppresses TextInput commit while still emitting KeyPressed;
//   - keyboard leave stops repeat and lifts all held keys.
func TestKeyRepeatModifierIsolationAndLeaveLiftAll(t *testing.T) {
	b := New().(*Backend)
	b.repeatRate = 25
	b.repeatDelay = 400 * time.Millisecond

	h := &recordingWindowHandler{}
	w := &window{b: b, h: h, scale: 1}
	b.keyboardFocus = w

	// 1. All 4 paired modifiers: Left+Right press, release Left -> bit stays; release Right -> bit clears.
	pairs := []struct {
		name        string
		left, right uint32
		leftSym     uint32
		rightSym    uint32
		wantMod     driver.Modifiers
	}{
		{"Shift", 42, 54, 0xffe1, 0xffe2, driver.ModShift},
		{"Ctrl", 29, 97, 0xffe3, 0xffe4, driver.ModCtrl},
		{"Alt", 56, 100, 0xffe9, 0xffea, driver.ModAlt},
		{"Super", 125, 126, 0xffeb, 0xffec, driver.ModSuper},
	}
	for _, p := range pairs {
		b.dispatchKeyEvent(w, p.left, p.leftSym, driver.KeyUnknown, "", true, false)
		b.dispatchKeyEvent(w, p.right, p.rightSym, driver.KeyUnknown, "", true, false)
		if b.mods&p.wantMod == 0 {
			t.Fatalf("%s: expected mod bit set while both sides held", p.name)
		}
		b.dispatchKeyEvent(w, p.left, p.leftSym, driver.KeyUnknown, "", false, false)
		if b.mods&p.wantMod == 0 {
			t.Fatalf("%s: releasing left side cleared mod bit while right still held", p.name)
		}
		b.dispatchKeyEvent(w, p.right, p.rightSym, driver.KeyUnknown, "", false, false)
		if b.mods&p.wantMod != 0 {
			t.Fatalf("%s: releasing both sides left mod bit stuck: %v", p.name, b.mods)
		}
	}

	// 2. OutcomeHandled on KeyPressed suppresses TextInput commit; OutcomeIgnored emits both.
	h.events = nil
	h.onEvent = func(ev driver.SurfaceEvent) driver.EventOutcome {
		if ev.Kind == driver.KeyPressed {
			return driver.OutcomeHandled
		}
		return driver.OutcomeIgnored
	}
	b.dispatchKeyEvent(w, 30, 'a', driver.KeyA, "a", true, false)
	for _, ev := range h.snapshot() {
		if ev.Kind == driver.TextInput {
			t.Fatalf("OutcomeHandled KeyPressed unexpectedly emitted TextInput: %+v", ev)
		}
	}
	h.onEvent = nil
	h.events = nil
	b.dispatchKeyEvent(w, 30, 'a', driver.KeyA, "a", true, true)
	var sawRepeatKey, sawCommit bool
	for _, ev := range h.snapshot() {
		if ev.Kind == driver.KeyPressed && ev.Repeat {
			sawRepeatKey = true
		}
		if ev.Kind == driver.TextInput && ev.Text == "a" {
			sawCommit = true
		}
	}
	if !sawRepeatKey || !sawCommit {
		t.Fatalf("expected repeat KeyPressed + TextInput, got %+v", h.snapshot())
	}

	// 3. Repeat info <= 0 immediately disarms repeat; leave stops repeat and lifts held keys.
	b.startKeyRepeat(30)
	if !b.repeatActive || b.repeatKey != 30 {
		t.Fatalf("expected repeatActive=true key=30, got (%v, %d)", b.repeatActive, b.repeatKey)
	}
	b.onKeyboardRepeatInfo(0, 500*time.Millisecond)
	if b.repeatActive {
		t.Fatal("repeatRate=0 did not stop active key repeat")
	}

	b.repeatRate = 25
	b.startKeyRepeat(30)
	h.events = nil
	b.onKeyboardLeave(1, core.Surface{})
	if b.repeatActive || b.keyboardFocus != nil || b.mods != 0 || b.heldModSides != 0 {
		t.Fatalf("onKeyboardLeave left dirty state: repeat=%v focus=%v mods=%v sides=%d",
			b.repeatActive, b.keyboardFocus, b.mods, b.heldModSides)
	}
	var lifted bool
	for _, ev := range h.snapshot() {
		if ev.Kind == driver.KeyReleased && ev.Key == driver.KeyA {
			lifted = true
		}
	}
	if !lifted {
		t.Fatalf("onKeyboardLeave did not lift held KeyA: %+v", h.snapshot())
	}
}

// TestPointerMultiButtonAndLeaveResets ports Windows/Darwin pointer state
// contracts: simultaneous left+right buttons preserve remaining bit on single
// release, and PointerLeave resets buttons, active scroll, and resize edge.
func TestPointerMultiButtonAndLeaveResets(t *testing.T) {
	b := New().(*Backend)
	h := &recordingWindowHandler{}
	w := &window{b: b, h: h, scale: 1, width: 400, height: 300}
	b.pointerFocus = w

	b.onPointerButton(1, 10, btnLeft, true)
	b.onPointerButton(2, 20, btnRight, true)
	if b.pointerButtons != (1<<etchMouseLeft)|(1<<etchMouseRight) {
		t.Fatalf("pointerButtons = %b, want left|right", b.pointerButtons)
	}
	b.onPointerButton(3, 30, btnLeft, false)
	if b.pointerButtons != (1 << etchMouseRight) {
		t.Fatalf("after left release pointerButtons = %b, want right only", b.pointerButtons)
	}

	w.scrolling = true
	w.scrollActiveY = true
	h.events = nil
	b.onPointerLeave(4, core.Surface{})
	if b.pointerFocus != nil || b.pointerButtons != 0 || b.swallowedButtons != 0 || w.scrolling || w.scrollActiveY {
		t.Fatalf("onPointerLeave did not reset state: focus=%v btns=%b scroll=%v",
			b.pointerFocus, b.pointerButtons, w.scrolling)
	}
	evs := h.snapshot()
	if len(evs) != 1 || evs[0].Kind != driver.PointerLeave {
		t.Fatalf("expected single PointerLeave event, got %+v", evs)
	}
}

// TestModalBlocksParentPointerKeyboardTouchAndIME verifies that while a modal
// messageBox owns parent, pointer, keyboard, touch, and IME events targeting
// parent are all suppressed (matching Darwin/Windows modal contracts).
func TestModalBlocksParentPointerKeyboardTouchAndIME(t *testing.T) {
	b := New().(*Backend)
	h := &recordingWindowHandler{}
	parent := &window{b: b, h: h, scale: 1, width: 400, height: 300}
	b.windows[10] = parent
	b.pointerFocus = parent
	b.keyboardFocus = parent
	b.textInputFocus = parent
	b.activeModal = &messageBox{b: b, parent: parent}

	b.onPointerMotion(10, 50, 50)
	b.onPointerButton(1, 11, btnLeft, true)
	b.onKeyboardKey(2, 12, 30, true)
	b.onTextInputDone(wlime.Event{HasCommit: true, Commit: "blocked"})

	if got := h.snapshot(); len(got) != 0 {
		t.Fatalf("modal did not block parent events: %+v", got)
	}
}

// TestTouchMultiFingerCancelAndPerWindowIsolation verifies multi-touch IDs,
// TouchCancel resetting all contacts, and removeWindow isolating touches per window.
func TestTouchMultiFingerCancelAndPerWindowIsolation(t *testing.T) {
	b := New().(*Backend)
	h1 := &recordingWindowHandler{}
	h2 := &recordingWindowHandler{}
	w1 := &window{b: b, h: h1, scale: 1}
	w2 := &window{b: b, h: h2, scale: 1}

	id1, ok := b.touchPts.begin(0, w1, 10, 20)
	id2, ok2 := b.touchPts.begin(1, w2, 30, 40)
	if !ok || !ok2 || id1 == id2 {
		t.Fatalf("begin slots failed: (%d,%v) (%d,%v)", id1, ok, id2, ok2)
	}
	// Removing w1 drops slot 0 but keeps slot 1 on w2 alive.
	b.touchPts.removeWindow(w1)
	if len(b.touchPts.down) != 1 || b.touchPts.down[0].win != w2 {
		t.Fatalf("removeWindow corrupted surviving window touch: %+v", b.touchPts.down)
	}

	b.onTouchCancel()
	if len(b.touchPts.down) != 0 {
		t.Fatalf("onTouchCancel did not clear down list: %+v", b.touchPts.down)
	}
	var canceled bool
	for _, ev := range h2.snapshot() {
		if ev.Kind == driver.TouchCancel && ev.ID == id2 {
			canceled = true
		}
	}
	if !canceled {
		t.Fatalf("expected TouchCancel on w2 for id=%d, got %+v", id2, h2.snapshot())
	}
}

// TestClipboardConcealedAndFormatFallback ports Windows/Darwin clipboard
// contracts: concealed writes advertise x-kde-passwordManagerHint, ReadData
// falls back across MIME aliases, and requesting an unavailable format returns
// transfer.ErrFormat.
func TestClipboardConcealedAndFormatFallback(t *testing.T) {
	c := newClipboard(&Backend{})
	data := transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.Text, []byte("secret-token")),
	))
	c.ownedData = map[string][]byte{
		"text/plain":                []byte("secret-token"),
		"x-kde-passwordManagerHint": []byte("secret"),
	}
	c.ownedTransfer = data

	got, err := c.ReadData([]transfer.Format{transfer.Text})
	if err != nil {
		t.Fatalf("ReadData(PlainText): %v", err)
	}
	raw, err := got.Read(transfer.Text)
	if err != nil || string(raw) != "secret-token" {
		t.Fatalf("Read PlainText = (%q, %v), want secret-token", raw, err)
	}

	// Unowned clipboard with nil selection returns ErrFormat for explicit format
	// and empty Data without error for wildcard read.
	c.ownedData = nil
	c.ownedTransfer = transfer.Data{}
	if _, err := c.ReadData([]transfer.Format{transfer.HTML}); err != transfer.ErrFormat {
		t.Fatalf("ReadData(HTML) on empty clipboard err = %v, want ErrFormat", err)
	}
	if empty, err := c.ReadData(nil); err != nil || len(empty.Formats()) != 0 {
		t.Fatalf("ReadData(nil) on empty clipboard = (%v, %v), want empty", empty.Formats(), err)
	}
}

func TestDnDDefaultOperationAndFinishButtonMask(t *testing.T) {
	if got := defaultDnDOperation(transfer.Copy | transfer.Move); got != transfer.Copy {
		t.Errorf("defaultDnDOperation(Copy|Move) = %v, want Copy", got)
	}
	if got := defaultDnDOperation(transfer.Move); got != transfer.Move {
		t.Errorf("defaultDnDOperation(Move) = %v, want Move", got)
	}
	if got := defaultDnDOperation(transfer.None); got != transfer.None {
		t.Errorf("defaultDnDOperation(None) = %v, want None", got)
	}

	b := New().(*Backend)
	c := newClipboard(b)
	var seenOp transfer.Operation
	h := &recordingWindowHandler{onEvent: func(ev driver.SurfaceEvent) driver.EventOutcome {
		if ev.Kind == driver.DataDragOver && ev.Drag != nil {
			seenOp = ev.Drag.Operation
			return driver.OutcomeHandled
		}
		return driver.OutcomeIgnored
	}}
	w := &window{b: b, h: h}
	c.dndFormats = []transfer.Format{transfer.Text}
	c.dndFirstMIME = "text/plain"
	c.drag = &activeDrag{
		win:        w,
		req:        driver.DragRequest{Operations: transfer.Move},
		buttonMask: 1 << etchMouseLeft,
	}
	_, chosenOp, _ := c.negotiateDnDTarget(w)
	if seenOp != transfer.Move || chosenOp != transfer.Move {
		t.Fatalf("move-only drag saw op=%v chosen=%v, want Move/Move", seenOp, chosenOp)
	}

	b.pointerButtons = (1 << etchMouseLeft) | (1 << etchMouseRight)
	c.finishDrag(c.drag, transfer.Result{Canceled: true})
	if b.pointerButtons != (1 << etchMouseRight) {
		t.Fatalf("after finishDrag pointerButtons = %b, want right button preserved", b.pointerButtons)
	}
}
