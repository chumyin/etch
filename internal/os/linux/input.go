//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"math"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	wlSeatCapPointer  = 1
	wlSeatCapKeyboard = 2
	wlSeatCapTouch    = 4

	// Linux evdev mouse button codes (linux/input-event-codes.h).
	btnLeft    = 0x110
	btnRight   = 0x111
	btnMiddle  = 0x112
	btnSide    = 0x113
	btnExtra   = 0x114
	btnForward = 0x115
	btnBack    = 0x116

	wlPointerButtonReleased = 0
	wlPointerButtonPressed  = 1

	wlPointerAxisVertical   = 0
	wlPointerAxisHorizontal = 1

	wlPointerAxisSourceWheel      = 0
	wlPointerAxisSourceFinger     = 1
	wlPointerAxisSourceContinuous = 2
	wlPointerAxisSourceWheelTilt  = 3

	wlKeyboardKeymapFormatXKBV1 = 1
	wlKeyboardStateReleased     = 0
	wlKeyboardStatePressed      = 1
)

type pointerAxisFrame struct {
	hasAxis   bool
	dx, dy    float64
	discreteX int32
	discreteY int32
	value120X int32
	value120Y int32
	hasSource bool
	source    uint32
	stopped   bool
}

type imePending struct {
	hasPreedit bool
	preedit    string
	preeditBeg int32
	preeditEnd int32
	hasCommit  bool
	commit     string
	hasDelete  bool
	delBefore  uint32
	delAfter   uint32
}

type clickTracker struct {
	lastTime   time.Time
	lastX      float64
	lastY      float64
	lastButton int
	count      int
}

func (c *clickTracker) record(btn int, x, y float64, dc driver.DoubleClick) int {
	now := time.Now()
	if btn == c.lastButton &&
		now.Sub(c.lastTime) <= dc.Time &&
		math.Abs(x-c.lastX) <= dc.DX &&
		math.Abs(y-c.lastY) <= dc.DY {
		c.count++
	} else {
		c.count = 1
	}
	c.lastTime = now
	c.lastX = x
	c.lastY = y
	c.lastButton = btn
	return c.count
}

func (b *Backend) bindSeat(seat uintptr) {
	b.seat = seat
	b.repeatDelay = 500 * time.Millisecond
	b.repeatRate = 25

	b.wl.listen(seat, func(opcode uint32, args []uint64) {
		if opcode != 0 || len(args) == 0 {
			return
		}
		caps := argU32(args[0])
		b.seatCaps = caps
		b.updateSeatDevices(caps)
	})

	if b.dataDeviceMgr != 0 && b.dataDevice == 0 {
		b.initDataDevice()
	}
	if b.dataControlMgr != 0 && b.dataControlDev == 0 {
		b.initDataControl()
	}
	if b.textInputMgr != 0 && b.textInput == 0 {
		b.initTextInput()
	}
}

func (b *Backend) updateSeatDevices(caps uint32) {
	wl := b.wl
	if caps&wlSeatCapPointer != 0 && b.pointer == 0 {
		b.pointer = wl.marshal(b.seat, 0 /* get_pointer */, wl.ifacePointer, wl.proxyGetVersion(b.seat), 0, 0)
		wl.listen(b.pointer, b.handlePointerEvent)
		if b.cursorShapeMgr != 0 {
			b.cursorShapeDev = wl.marshal(b.cursorShapeMgr, 1 /* get_pointer */, wl.ifaceCursorShapeDevice, 1, 0,
				0, uint64(b.pointer),
			)
		}
	} else if caps&wlSeatCapPointer == 0 && b.pointer != 0 {
		if b.cursorShapeDev != 0 {
			wl.marshalDestroy(b.cursorShapeDev, 0)
			b.cursorShapeDev = 0
		}
		wl.marshalDestroy(b.pointer, 1 /* release */)
		b.pointer = 0
		b.pointerFocus = nil
	}

	if caps&wlSeatCapKeyboard != 0 && b.keyboard == 0 {
		b.keyboard = wl.marshal(b.seat, 1 /* get_keyboard */, wl.ifaceKeyboard, wl.proxyGetVersion(b.seat), 0, 0)
		wl.listen(b.keyboard, b.handleKeyboardEvent)
	} else if caps&wlSeatCapKeyboard == 0 && b.keyboard != 0 {
		b.stopKeyRepeat()
		wl.marshalDestroy(b.keyboard, 0 /* release */)
		b.keyboard = 0
		b.keyboardFocus = nil
	}

	if caps&wlSeatCapTouch != 0 && b.touch == 0 {
		b.touch = wl.marshal(b.seat, 2 /* get_touch */, wl.ifaceTouch, wl.proxyGetVersion(b.seat), 0, 0)
		wl.listen(b.touch, b.handleTouchEvent)
	} else if caps&wlSeatCapTouch == 0 && b.touch != 0 {
		wl.marshalDestroy(b.touch, 0 /* release */)
		b.touch = 0
	}
}

func (b *Backend) applyCursor(c driver.Cursor) {
	if b.pointer == 0 || b.lastEnterSerial == 0 {
		return
	}
	if c == driver.CursorNone {
		b.wl.marshal(b.pointer, 0 /* set_cursor */, 0, b.wl.proxyGetVersion(b.pointer), 0,
			uint64(b.lastEnterSerial), 0, 0, 0,
		)
		b.wl.displayFlush(b.display)
		return
	}
	if b.cursorShapeDev != 0 {
		b.wl.marshal(b.cursorShapeDev, 1 /* set_shape */, 0, 1, 0,
			uint64(b.lastEnterSerial), uint64(cursorToShape(c)),
		)
		b.wl.displayFlush(b.display)
	}
}

func evdevButtonToEtch(btn uint32) (int, uint8) {
	switch btn {
	case btnLeft:
		return 0, 1 << 0
	case btnRight:
		return 2, 1 << 2
	case btnMiddle:
		return 1, 1 << 1
	case btnSide, btnBack:
		return 3, 1 << 3
	case btnExtra, btnForward:
		return 4, 1 << 4
	default:
		return -1, 0
	}
}

func (b *Backend) handlePointerEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // enter(serial, surface, x, y)
		if len(args) < 4 {
			return
		}
		b.lastEnterSerial = argU32(args[0])
		b.lastInputSerial = b.lastEnterSerial
		surf := argPtr(args[1])
		b.pointerX = argFixed(args[2])
		b.pointerY = argFixed(args[3])
		if cs := b.chromeSurfaces[surf]; cs != nil {
			b.chromePointer = cs
			b.pointerFocus = nil
			b.applyCursor(driver.CursorDefault)
			cs.onPointerMove(b.pointerX, b.pointerY)
			return
		}
		b.chromePointer = nil
		w := b.windows[surf]
		b.pointerFocus = w
		if w != nil {
			b.applyCursor(w.cursor)
			if w.h != nil && !w.closed {
				w.h.SurfaceEvent(driver.SurfaceEvent{
					Kind:      driver.PointerMove,
					X:         b.pointerX,
					Y:         b.pointerY,
					Buttons:   b.pointerButtons,
					Mods:      b.mods,
					Pointer:   driver.PointerMouse,
					Timestamp: driver.MonotonicNow(),
				})
			}
		}
	case 1: // leave(serial, surface)
		if cs := b.chromePointer; cs != nil {
			b.chromePointer = nil
			b.pointerButtons = 0
			cs.onPointerLeave()
			return
		}
		w := b.pointerFocus
		b.pointerFocus = nil
		b.pointerButtons = 0
		if w != nil && w.h != nil && !w.closed {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.PointerLeave,
				Mods:      b.mods,
				Pointer:   driver.PointerMouse,
				Timestamp: driver.MonotonicNow(),
			})
		}
	case 2: // motion(time, x, y)
		if len(args) < 3 {
			return
		}
		b.pointerX = argFixed(args[1])
		b.pointerY = argFixed(args[2])
		if cs := b.chromePointer; cs != nil {
			cs.onPointerMove(b.pointerX, b.pointerY)
			return
		}
		if w := b.pointerFocus; w != nil && w.h != nil && !w.closed {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.PointerMove,
				X:         b.pointerX,
				Y:         b.pointerY,
				Buttons:   b.pointerButtons,
				Mods:      b.mods,
				Pointer:   driver.PointerMouse,
				Timestamp: driver.MonotonicNow(),
			})
		}
	case 3: // button(serial, time, button, state)
		if len(args) < 4 {
			return
		}
		serial := argU32(args[0])
		b.lastButtonSerial = serial
		b.lastInputSerial = serial
		btn, mask := evdevButtonToEtch(argU32(args[2]))
		if btn < 0 {
			return
		}
		pressed := argU32(args[3]) == wlPointerButtonPressed
		if pressed {
			b.pointerButtons |= mask
		} else {
			b.pointerButtons &^= mask
		}
		if cs := b.chromePointer; cs != nil {
			cs.onPointerButton(btn, pressed, b.pointerX, b.pointerY)
			return
		}
		w := b.pointerFocus
		if w == nil || w.h == nil || w.closed {
			return
		}
		if pressed {
			clicks := b.clicks.record(btn, b.pointerX, b.pointerY, b.doubleClick())
			if btn == 0 && w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind: driver.DragRegionAt,
				X:    b.pointerX,
				Y:    b.pointerY,
			}) == driver.OutcomeHandled {
				if clicks == 2 {
					w.TitleBarDoubleClicked()
				} else {
					w.StartDrag()
				}
				return
			}
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.PointerDown,
				X:         b.pointerX,
				Y:         b.pointerY,
				Button:    btn,
				Buttons:   b.pointerButtons,
				Clicks:    clicks,
				Mods:      b.mods,
				Pointer:   driver.PointerMouse,
				Timestamp: driver.MonotonicNow(),
			})
		} else {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.PointerUp,
				X:         b.pointerX,
				Y:         b.pointerY,
				Button:    btn,
				Buttons:   b.pointerButtons,
				Mods:      b.mods,
				Pointer:   driver.PointerMouse,
				Timestamp: driver.MonotonicNow(),
			})
		}
	case 4: // axis(time, axis, value)
		if len(args) < 3 {
			return
		}
		val := argFixed(args[2])
		b.axisFrame.hasAxis = true
		if argU32(args[1]) == wlPointerAxisVertical {
			b.axisFrame.dy += val
		} else {
			b.axisFrame.dx += val
		}
	case 5: // frame
		b.flushAxisFrame()
	case 6: // axis_source(source)
		if len(args) > 0 {
			b.axisFrame.hasSource = true
			b.axisFrame.source = argU32(args[0])
		}
	case 7: // axis_stop(time, axis)
		b.axisFrame.stopped = true
	case 8: // axis_discrete(axis, discrete)
		if len(args) < 2 {
			return
		}
		if argU32(args[0]) == wlPointerAxisVertical {
			b.axisFrame.discreteY += argI32(args[1])
		} else {
			b.axisFrame.discreteX += argI32(args[1])
		}
	case 9: // axis_value120(axis, value120)
		if len(args) < 2 {
			return
		}
		if argU32(args[0]) == wlPointerAxisVertical {
			b.axisFrame.value120Y += argI32(args[1])
		} else {
			b.axisFrame.value120X += argI32(args[1])
		}
	}
}

func (b *Backend) flushAxisFrame() {
	af := b.axisFrame
	b.axisFrame = pointerAxisFrame{}
	if !af.hasAxis && !af.stopped {
		return
	}
	w := b.pointerFocus
	if w == nil || w.h == nil || w.closed {
		return
	}
	precise := af.hasSource && (af.source == wlPointerAxisSourceFinger || af.source == wlPointerAxisSourceContinuous)
	dx, dy := af.dx, af.dy
	if !precise {
		// Convert wheel ticks to DIP deltas (50 DIPs per 120-unit detent).
		if af.value120X != 0 || af.value120Y != 0 {
			dx = float64(af.value120X) * 50.0 / 120.0
			dy = float64(af.value120Y) * 50.0 / 120.0
		} else if af.discreteX != 0 || af.discreteY != 0 {
			dx = float64(af.discreteX) * 50.0
			dy = float64(af.discreteY) * 50.0
		}
	}
	phase := driver.ScrollPhaseNone
	if precise {
		if af.stopped {
			phase = driver.ScrollPhaseEnded
		} else {
			phase = driver.ScrollPhaseChanged
		}
	}
	// Wayland wl_pointer.axis uses positive values for scroll down/right,
	// matching Etch's PointerScroll convention directly.
	w.h.SurfaceEvent(driver.SurfaceEvent{
		Kind:        driver.PointerScroll,
		X:           b.pointerX,
		Y:           b.pointerY,
		DX:          dx,
		DY:          dy,
		Precise:     precise,
		ScrollPhase: phase,
		Mods:        b.mods,
		Pointer:     driver.PointerMouse,
		Timestamp:   driver.MonotonicNow(),
	})
}

func (b *Backend) handleKeyboardEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // keymap(format, fd, size)
		if len(args) < 3 {
			return
		}
		format := argU32(args[0])
		fd := int(argI32(args[1]))
		size := int(argU32(args[2]))
		defer unix.Close(fd)
		if format != wlKeyboardKeymapFormatXKBV1 || size <= 0 || b.xkb == nil {
			return
		}
		mem, err := unix.Mmap(fd, 0, size, unix.PROT_READ, unix.MAP_PRIVATE)
		if err != nil {
			return
		}
		b.xkb.setKeymap(mem)
		_ = unix.Munmap(mem)
	case 1: // enter(serial, surface, keys)
		if len(args) < 2 {
			return
		}
		b.lastInputSerial = argU32(args[0])
		surf := argPtr(args[1])
		if cs := b.chromeSurfaces[surf]; cs != nil {
			b.chromeKeyboard = cs
			b.keyboardFocus = nil
			return
		}
		b.chromeKeyboard = nil
		b.keyboardFocus = b.windows[surf]
	case 2: // leave(serial, surface)
		b.stopKeyRepeat()
		b.chromeKeyboard = nil
		b.keyboardFocus = nil
	case 3: // key(serial, time, key, state)
		if len(args) < 4 {
			return
		}
		b.lastInputSerial = argU32(args[0])
		code := argU32(args[2])
		pressed := argU32(args[3]) == wlKeyboardStatePressed
		if cs := b.chromeKeyboard; cs != nil {
			key := evdevToKey(code)
			if b.xkb != nil {
				key, _ = b.xkb.translate(code)
			}
			cs.onKey(key, pressed)
			return
		}
		if pressed {
			b.dispatchKey(code, true, false)
			b.startKeyRepeat(code)
		} else {
			if b.repeatKey == code {
				b.stopKeyRepeat()
			}
			b.dispatchKey(code, false, false)
		}
	case 4: // modifiers(serial, depressed, latched, locked, group)
		if len(args) < 5 {
			return
		}
		if b.xkb != nil {
			b.xkb.updateModifiers(argU32(args[1]), argU32(args[2]), argU32(args[3]), argU32(args[4]))
			newMods := b.xkb.modifiers()
			if newMods != b.mods {
				b.mods = newMods
				if w := b.keyboardFocus; w != nil && w.h != nil && !w.closed {
					w.h.SurfaceEvent(driver.SurfaceEvent{
						Kind:      driver.ModifiersChanged,
						Mods:      b.mods,
						Timestamp: driver.MonotonicNow(),
					})
				}
			}
		}
	case 5: // repeat_info(rate, delay)
		if len(args) < 2 {
			return
		}
		b.repeatRate = int(argI32(args[0]))
		b.repeatDelay = time.Duration(argI32(args[1])) * time.Millisecond
	}
}

func (b *Backend) dispatchKey(evdevCode uint32, pressed, repeat bool) {
	w := b.keyboardFocus
	if w == nil || w.h == nil || w.closed {
		return
	}
	phys := evdevToKey(evdevCode)
	key, text := phys, ""
	if b.xkb != nil {
		key, text = b.xkb.translate(evdevCode)
	}
	ts := driver.MonotonicNow()
	if pressed {
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:        driver.RawKeyPressed,
			Key:         key,
			PhysicalKey: phys,
			Mods:        b.mods,
			Repeat:      repeat,
			Timestamp:   ts,
		})
		out := w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:        driver.KeyPressed,
			Key:         key,
			PhysicalKey: phys,
			Mods:        b.mods,
			Repeat:      repeat,
			Text:        text,
			Timestamp:   ts,
		})
		if out != driver.OutcomeHandled && text != "" && b.mods&(driver.ModCtrl|driver.ModAlt|driver.ModSuper) == 0 {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TextInput,
				Text:      text,
				Timestamp: ts,
			})
		}
	} else {
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:        driver.RawKeyReleased,
			Key:         key,
			PhysicalKey: phys,
			Mods:        b.mods,
			Timestamp:   ts,
		})
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:        driver.KeyReleased,
			Key:         key,
			PhysicalKey: phys,
			Mods:        b.mods,
			Timestamp:   ts,
		})
	}
}

func (b *Backend) startKeyRepeat(evdevCode uint32) {
	if b.repeatRate <= 0 || (b.xkb != nil && !b.xkb.keyRepeats(evdevCode)) {
		b.stopKeyRepeat()
		return
	}
	b.repeatKey = evdevCode
	b.repeatActive = true
	interval := time.Second / time.Duration(b.repeatRate)
	b.loop.armRepeat(b.repeatDelay, interval)
}

func (b *Backend) stopKeyRepeat() {
	if !b.repeatActive {
		return
	}
	b.repeatActive = false
	b.repeatKey = 0
	b.loop.disarmRepeat()
}

func (b *Backend) onKeyRepeatTick() {
	if !b.repeatActive || b.keyboardFocus == nil {
		b.stopKeyRepeat()
		return
	}
	b.dispatchKey(b.repeatKey, true, true)
}

func (b *Backend) handleTouchEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // down(serial, time, surface, id, x, y)
		if len(args) < 6 {
			return
		}
		b.lastInputSerial = argU32(args[0])
		w := b.windows[argPtr(args[2])]
		id := argI32(args[3])
		b.touchTargets[id] = w
		if w != nil && w.h != nil && !w.closed {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TouchDown,
				ID:        uint64(id),
				X:         argFixed(args[4]),
				Y:         argFixed(args[5]),
				Pointer:   driver.PointerTouch,
				Timestamp: driver.MonotonicNow(),
			})
		}
	case 1: // up(serial, time, id)
		if len(args) < 3 {
			return
		}
		id := argI32(args[2])
		w := b.touchTargets[id]
		delete(b.touchTargets, id)
		if w != nil && w.h != nil && !w.closed {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TouchUp,
				ID:        uint64(id),
				Pointer:   driver.PointerTouch,
				Timestamp: driver.MonotonicNow(),
			})
		}
	case 2: // motion(time, id, x, y)
		if len(args) < 4 {
			return
		}
		id := argI32(args[1])
		if w := b.touchTargets[id]; w != nil && w.h != nil && !w.closed {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TouchMove,
				ID:        uint64(id),
				X:         argFixed(args[2]),
				Y:         argFixed(args[3]),
				Pointer:   driver.PointerTouch,
				Timestamp: driver.MonotonicNow(),
			})
		}
	case 4: // cancel
		for id, w := range b.touchTargets {
			delete(b.touchTargets, id)
			if w != nil && w.h != nil && !w.closed {
				w.h.SurfaceEvent(driver.SurfaceEvent{
					Kind:      driver.TouchCancel,
					ID:        uint64(id),
					Pointer:   driver.PointerTouch,
					Timestamp: driver.MonotonicNow(),
				})
			}
		}
	}
}

// --- zwp_text_input_v3 (IME) ---

func (b *Backend) initTextInput() {
	if b.textInputMgr == 0 || b.seat == 0 || b.textInput != 0 {
		return
	}
	wl := b.wl
	b.textInput = wl.marshal(b.textInputMgr, 1 /* get_text_input */, wl.ifaceTextInputV3, 1, 0,
		0, uint64(b.seat),
	)
	wl.listen(b.textInput, b.handleTextInputEvent)
}

func (b *Backend) handleTextInputEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // enter(surface)
		if len(args) == 0 {
			return
		}
		w := b.windows[argPtr(args[0])]
		b.textInputFocus = w
		b.imePending = imePending{}
		if w != nil && w.textInputOn {
			b.syncTextInput(w)
		}
	case 1: // leave(surface)
		b.textInputFocus = nil
		b.imePending = imePending{}
		if b.textInput != 0 {
			b.wl.marshal(b.textInput, 2 /* disable */, 0, 1, 0)
			b.wl.marshal(b.textInput, 7 /* commit */, 0, 1, 0)
			b.textInputSerial++
		}
	case 2: // preedit_string(text, cursor_begin, cursor_end)
		if len(args) < 3 {
			return
		}
		b.imePending.hasPreedit = true
		b.imePending.preedit = goString(argPtr(args[0]))
		b.imePending.preeditBeg = argI32(args[1])
		b.imePending.preeditEnd = argI32(args[2])
	case 3: // commit_string(text)
		if len(args) < 1 {
			return
		}
		b.imePending.hasCommit = true
		b.imePending.commit = goString(argPtr(args[0]))
	case 4: // delete_surrounding_text(before_length, after_length)
		if len(args) < 2 {
			return
		}
		b.imePending.hasDelete = true
		b.imePending.delBefore = argU32(args[0])
		b.imePending.delAfter = argU32(args[1])
	case 5: // done(serial)
		pend := b.imePending
		b.imePending = imePending{}
		w := b.textInputFocus
		if w == nil || w.h == nil || w.closed {
			return
		}
		if pend.hasCommit && pend.commit != "" {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TextComposition,
				Text:      "",
				Timestamp: driver.MonotonicNow(),
			})
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TextInput,
				Text:      pend.commit,
				Timestamp: driver.MonotonicNow(),
			})
		}
		if pend.hasPreedit {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:                driver.TextComposition,
				Text:                pend.preedit,
				Caret:               int(pend.preeditBeg),
				CompositionSelStart: int(pend.preeditBeg),
				CompositionSelEnd:   int(pend.preeditEnd),
				Timestamp:           driver.MonotonicNow(),
			})
		}
	}
}

func (b *Backend) syncTextInput(w *window) {
	if b.textInput == 0 {
		return
	}
	wl := b.wl
	t := w.textInputState
	if !t.Active || t.NoInputMethod {
		wl.marshal(b.textInput, 2 /* disable */, 0, 1, 0)
		wl.marshal(b.textInput, 7 /* commit */, 0, 1, 0)
		b.textInputSerial++
		wl.displayFlush(b.display)
		return
	}
	wl.marshal(b.textInput, 1 /* enable */, 0, 1, 0)
	if t.Text != "" {
		cs := cstring(t.Text)
		wl.marshal(b.textInput, 3 /* set_surrounding_text */, 0, 1, 0,
			uint64(uintptr(unsafe.Pointer(&cs[0]))),
			int32Arg(int32(t.Start)),
			int32Arg(int32(t.End)),
		)
		runtime.KeepAlive(cs)
	}
	purpose := uint32(0)
	switch t.Purpose {
	case driver.TextPurposePassword:
		purpose = 6 // password
	case driver.TextPurposeEmail:
		purpose = 10 // email
	case driver.TextPurposeURL:
		purpose = 9 // url
	case driver.TextPurposeNumber:
		purpose = 3 // number
	}
	wl.marshal(b.textInput, 5 /* set_content_type */, 0, 1, 0, 0, uint64(purpose))
	wl.marshal(b.textInput, 6 /* set_cursor_rectangle */, 0, 1, 0,
		int32Arg(int32(t.Caret.X)),
		int32Arg(int32(t.Caret.Y)),
		int32Arg(int32(max(int(t.Caret.W), 1))),
		int32Arg(int32(max(int(t.Caret.H), 1))),
	)
	wl.marshal(b.textInput, 7 /* commit */, 0, 1, 0)
	b.textInputSerial++
	wl.displayFlush(b.display)
}
