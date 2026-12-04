//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"slices"
	"time"
	"unicode/utf8"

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

// keysDown tracks held evdev keycodes so releasing one side of a modifier
// (e.g. Left Shift while Right Shift is still held) preserves the modifier bit.
type keysDown struct {
	down []uint32
}

func (d *keysDown) press(evdev uint32) bool {
	if evdev == 0 {
		return false
	}
	if slices.Contains(d.down, evdev) {
		return true
	}
	d.down = append(d.down, evdev)
	return false
}

func (d *keysDown) release(evdev uint32) {
	if i := slices.Index(d.down, evdev); i >= 0 {
		d.down = slices.Delete(d.down, i, i+1)
	}
}

func (d *keysDown) clear() { d.down = d.down[:0] }

func (d *keysDown) otherSideHeld(evdev uint32) bool {
	var other uint32
	switch evdev {
	case 42: // KEY_LEFTSHIFT
		other = 54 // KEY_RIGHTSHIFT
	case 54:
		other = 42
	case 29: // KEY_LEFTCTRL
		other = 97 // KEY_RIGHTCTRL
	case 97:
		other = 29
	case 56: // KEY_LEFTALT
		other = 100 // KEY_RIGHTALT
	case 100:
		other = 56
	case 125: // KEY_LEFTMETA
		other = 126 // KEY_RIGHTMETA
	case 126:
		other = 125
	default:
		return false
	}
	return slices.Contains(d.down, other)
}

// touchPoints assigns monotonically increasing finger IDs (starting at 1) to
// compositor touch slots so reused slot IDs never alias distinct touches.
type touchPoints struct {
	down []touchPoint
	last uint64
}

type touchPoint struct {
	slot int32
	id   uint64
}

type touchSlot struct {
	win *window
	x   float64
	y   float64
}

func (p *touchPoints) begin(slot int32) (uint64, bool) {
	if slices.IndexFunc(p.down, func(t touchPoint) bool { return t.slot == slot }) >= 0 {
		return 0, false
	}
	p.last++
	p.down = append(p.down, touchPoint{slot: slot, id: p.last})
	return p.last, true
}

func (p *touchPoints) lookup(slot int32) (uint64, bool) {
	i := slices.IndexFunc(p.down, func(t touchPoint) bool { return t.slot == slot })
	if i < 0 {
		return 0, false
	}
	return p.down[i].id, true
}

func (p *touchPoints) end(slot int32) (uint64, bool) {
	i := slices.IndexFunc(p.down, func(t touchPoint) bool { return t.slot == slot })
	if i < 0 {
		return 0, false
	}
	id := p.down[i].id
	p.down = slices.Delete(p.down, i, i+1)
	return id, true
}

func (p *touchPoints) reset() []uint64 {
	ids := make([]uint64, len(p.down))
	for i, t := range p.down {
		ids[i] = t.id
	}
	p.down = p.down[:0]
	return ids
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

// evdevButtonToEtch maps primary/secondary/middle evdev mouse buttons to
// Etch's button indices and Buttons bitmask (0=left, 1=right, 2=middle).
func evdevButtonToEtch(btn uint32) (int, uint8) {
	switch btn {
	case btnLeft:
		return 0, 1 << 0
	case btnRight:
		return 1, 1 << 1
	case btnMiddle:
		return 2, 1 << 2
	default:
		return -1, 0
	}
}

func evdevSideButtonKey(btn uint32) (driver.Key, bool) {
	switch btn {
	case btnSide, btnBack:
		return driver.KeyBack, true
	case btnExtra, btnForward:
		return driver.KeyForward, true
	default:
		return driver.KeyUnknown, false
	}
}

func (b *Backend) handlePointerEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // enter(serial, surface, x, y)
		if len(args) < 4 {
			return
		}
		b.lastEnterSerial = argU32(args[0])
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
		ms := argU32(args[1])
		evBtn := argU32(args[2])
		pressed := argU32(args[3]) == wlPointerButtonPressed
		b.lastButtonSerial = serial
		b.lastInputSerial = serial

		if key, ok := evdevSideButtonKey(evBtn); ok {
			if w := b.pointerFocus; w != nil && w.h != nil && !w.closed {
				kind := driver.KeyReleased
				if pressed {
					kind = driver.KeyPressed
				}
				w.h.SurfaceEvent(driver.SurfaceEvent{
					Kind:      kind,
					Key:       key,
					Mods:      b.mods,
					Timestamp: driver.MonotonicNow(),
				})
			}
			return
		}

		btn, mask := evdevButtonToEtch(evBtn)
		if btn < 0 {
			return
		}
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
			clicks := b.clicks.Press(btn, b.pointerX, b.pointerY, ms, b.doubleClick())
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
		defer func() { _ = unix.Close(fd) }()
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
		b.heldKeys.clear()
		b.mods = 0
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
			key := driver.KeyForScancode(uint16(code))
			if b.xkb != nil {
				_, key, _ = b.xkb.translate(code)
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
	var sym uint32
	key := driver.KeyForScancode(uint16(evdevCode))
	text := ""
	if b.xkb != nil {
		sym, key, text = b.xkb.translate(evdevCode)
	}
	b.dispatchKeyEvent(w, evdevCode, sym, key, text, pressed, repeat)
}

func (b *Backend) dispatchKeyEvent(w *window, evdevCode, sym uint32, key driver.Key, text string, pressed, repeat bool) {
	if w == nil || w.h == nil || w.closed {
		return
	}
	phys := driver.KeyForScancode(uint16(evdevCode))
	code := driver.KeyCodeForEvdev(uint16(evdevCode))
	ts := driver.MonotonicNow()
	kind := driver.KeyPressed
	rawKind := driver.RawKeyPressed
	if !pressed {
		kind = driver.KeyReleased
		rawKind = driver.RawKeyReleased
	}

	// Modifier key on its own: update modifier state (keeping the bit if the
	// opposite-side modifier is still held) and send ModifiersChanged + RawKey.
	if bit := modifierKeysym(sym); bit != 0 {
		if pressed {
			b.heldKeys.press(evdevCode)
			b.mods |= bit
		} else {
			b.heldKeys.release(evdevCode)
			if !b.heldKeys.otherSideHeld(evdevCode) {
				b.mods &^= bit
			}
		}
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:      driver.ModifiersChanged,
			Mods:      b.mods,
			Timestamp: ts,
		})
		if code != driver.CodeUnknown {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:        rawKind,
				PhysicalKey: phys,
				Code:        code,
				Mods:        b.mods,
				Repeat:      repeat,
				Timestamp:   ts,
			})
		}
		return
	}

	if key == driver.KeyUnknown {
		switch {
		case !pressed && phys != driver.KeyUnknown:
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:        driver.KeyReleased,
				PhysicalKey: phys,
				Code:        code,
				Mods:        b.mods,
				Timestamp:   ts,
			})
			return
		case !driver.KeyByPosition(key, phys, b.mods):
			if code == driver.CodeUnknown {
				return
			}
			out := w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:        rawKind,
				PhysicalKey: phys,
				Code:        code,
				Mods:        b.mods,
				Repeat:      repeat,
				Timestamp:   ts,
			})
			if pressed && out != driver.OutcomeHandled && text != "" && b.mods&(driver.ModCtrl|driver.ModAlt|driver.ModSuper) == 0 {
				w.h.SurfaceEvent(driver.SurfaceEvent{
					Kind:      driver.TextInput,
					Text:      text,
					Timestamp: ts,
				})
			}
			return
		}
	}

	out := w.h.SurfaceEvent(driver.SurfaceEvent{
		Kind:        kind,
		Key:         key,
		PhysicalKey: phys,
		Code:        code,
		Mods:        b.mods,
		Repeat:      repeat,
		Text:        text,
		Timestamp:   ts,
	})
	if pressed && out != driver.OutcomeHandled && text != "" && b.mods&(driver.ModCtrl|driver.ModAlt|driver.ModSuper) == 0 {
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:      driver.TextInput,
			Text:      text,
			Timestamp: ts,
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

func (b *Backend) emitTouchGestureEvents(w *window, ms uint32, evs []driver.SurfaceEvent) {
	if w == nil || w.h == nil || w.closed || len(evs) == 0 {
		return
	}
	ts := driver.MonotonicNow()
	for _, ev := range evs {
		ev.Mods = b.mods
		ev.Pointer = driver.PointerTouch
		ev.Buttons = b.pointerButtons
		ev.Timestamp = ts
		if ev.Kind == driver.PointerScroll && ev.ScrollPhase == driver.ScrollPhaseNone {
			ev.ScrollPhase = driver.ScrollPhaseChanged
		}
		if ev.Kind == driver.PointerDown {
			dc := b.doubleClick()
			dc.DX, dc.DY = max(dc.DX, driver.TouchSlop), max(dc.DY, driver.TouchSlop)
			ev.Clicks = b.clicks.Press(ev.Button, ev.X, ev.Y, ms, dc)
		}
		w.h.SurfaceEvent(ev)
	}
}

func (b *Backend) handleTouchEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // down(serial, time, surface, id, x, y)
		if len(args) < 6 {
			return
		}
		b.lastInputSerial = argU32(args[0])
		ms := argU32(args[1])
		w := b.windows[argPtr(args[2])]
		slot := argI32(args[3])
		x, y := argFixed(args[4]), argFixed(args[5])
		fingerID, ok := b.touchPts.begin(slot)
		if !ok {
			return
		}
		b.touchSlots[slot] = touchSlot{win: w, x: x, y: y}
		if w != nil && w.h != nil && !w.closed {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TouchDown,
				ID:        fingerID,
				X:         x,
				Y:         y,
				Mods:      b.mods,
				Pointer:   driver.PointerTouch,
				Timestamp: driver.MonotonicNow(),
			})
			b.emitTouchGestureEvents(w, ms, w.touch.Begin(uintptr(fingerID), x, y, ms))
		}
	case 1: // up(serial, time, id)
		if len(args) < 3 {
			return
		}
		b.lastInputSerial = argU32(args[0])
		ms := argU32(args[1])
		slot := argI32(args[2])
		fingerID, ok := b.touchPts.end(slot)
		ts := b.touchSlots[slot]
		delete(b.touchSlots, slot)
		if !ok {
			return
		}
		if w := ts.win; w != nil && w.h != nil && !w.closed {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TouchUp,
				ID:        fingerID,
				X:         ts.x,
				Y:         ts.y,
				Mods:      b.mods,
				Pointer:   driver.PointerTouch,
				Timestamp: driver.MonotonicNow(),
			})
			b.emitTouchGestureEvents(w, ms, w.touch.End(uintptr(fingerID), ts.x, ts.y, ms, false))
		}
	case 2: // motion(time, id, x, y)
		if len(args) < 4 {
			return
		}
		ms := argU32(args[0])
		slot := argI32(args[1])
		x, y := argFixed(args[2]), argFixed(args[3])
		fingerID, ok := b.touchPts.lookup(slot)
		if !ok {
			return
		}
		ts := b.touchSlots[slot]
		ts.x, ts.y = x, y
		b.touchSlots[slot] = ts
		if w := ts.win; w != nil && w.h != nil && !w.closed {
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TouchMove,
				ID:        fingerID,
				X:         x,
				Y:         y,
				Mods:      b.mods,
				Pointer:   driver.PointerTouch,
				Timestamp: driver.MonotonicNow(),
			})
			b.emitTouchGestureEvents(w, ms, w.touch.Move(uintptr(fingerID), x, y))
		}
	case 4: // cancel
		now := driver.MonotonicNow()
		for slot, ts := range b.touchSlots {
			fingerID, ok := b.touchPts.end(slot)
			delete(b.touchSlots, slot)
			if !ok {
				continue
			}
			if w := ts.win; w != nil && w.h != nil && !w.closed {
				w.h.SurfaceEvent(driver.SurfaceEvent{
					Kind:      driver.TouchCancel,
					ID:        fingerID,
					Mods:      b.mods,
					Pointer:   driver.PointerTouch,
					Timestamp: now,
				})
				b.emitTouchGestureEvents(w, 0, w.touch.End(uintptr(fingerID), ts.x, ts.y, 0, true))
			}
		}
		b.touchPts.reset()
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

func byteOffsetToRune(s string, off int32) int {
	if off < 0 {
		return utf8.RuneCountInString(s)
	}
	n := int(off)
	if n > len(s) {
		n = len(s)
	}
	return utf8.RuneCountInString(s[:n])
}

func runeOffsetToByte(s string, runes int) int {
	if runes <= 0 {
		return 0
	}
	i := 0
	for off := range s {
		if i == runes {
			return off
		}
		i++
	}
	return len(s)
}

func surroundingForTextInput(t driver.TextInputState) (text string, cursorByte, anchorByte int) {
	if t.Client != nil {
		ctx := driver.ClientTextContext(t.Client)
		text = ctx.Text
		cursorByte = driver.UTF16ByteOffset(text, ctx.Caret)
		anchor := ctx.Start
		if ctx.Caret == ctx.Start {
			anchor = ctx.End
		}
		anchorByte = driver.UTF16ByteOffset(text, anchor)
	} else {
		text = t.Text
		anchorByte = runeOffsetToByte(text, t.Start)
		cursorByte = runeOffsetToByte(text, t.End)
	}
	// zwp_text_input_v3 limits surrounding text to 4000 UTF-8 bytes.
	const maxBytes = 4000
	if len(text) > maxBytes {
		center := min(max(cursorByte, 0), len(text))
		start := max(center-maxBytes/2, 0)
		end := min(start+maxBytes, len(text))
		for start < len(text) && !utf8.RuneStart(text[start]) {
			start++
		}
		for end > start && end < len(text) && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[start:end]
		cursorByte = min(max(cursorByte-start, 0), len(text))
		anchorByte = min(max(anchorByte-start, 0), len(text))
	}
	return text, cursorByte, anchorByte
}

func applyDeleteSurrounding(w *window, beforeBytes, afterBytes uint32) {
	if w == nil || w.closed || (beforeBytes == 0 && afterBytes == 0) {
		return
	}
	t := w.textInputState
	if t.Client != nil {
		ctx := driver.ClientTextContext(t.Client)
		cur := driver.UTF16ByteOffset(ctx.Text, ctx.Caret)
		start := max(cur-int(beforeBytes), 0)
		end := min(cur+int(afterBytes), len(ctx.Text))
		delBefore := utf8.RuneCountInString(ctx.Text[start:cur])
		delAfter := utf8.RuneCountInString(ctx.Text[cur:end])
		if delBefore > 0 || delAfter > 0 {
			r := driver.ClientDeleteRange(t.Client, -delBefore, delBefore+delAfter)
			t.Client.ReplaceText(&r, "")
		}
		return
	}
	cur := runeOffsetToByte(t.Text, t.End)
	start := max(cur-int(beforeBytes), 0)
	end := min(cur+int(afterBytes), len(t.Text))
	delBefore := utf8.RuneCountInString(t.Text[start:cur])
	delAfter := utf8.RuneCountInString(t.Text[cur:end])
	if (delBefore > 0 || delAfter > 0) && w.h != nil {
		from := max(t.End-delBefore, 0)
		to := t.End + delAfter
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:      driver.TextInput,
			Replace:   true,
			From:      from,
			To:        to,
			Timestamp: driver.MonotonicNow(),
		})
	}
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
		b.imeComposing = false
		if w != nil && w.textInputOn {
			b.syncTextInput(w)
		}
	case 1: // leave(surface)
		if prev := b.textInputFocus; b.imeComposing && prev != nil && prev.h != nil && !prev.closed {
			prev.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TextComposition,
				Canceled:  true,
				Timestamp: driver.MonotonicNow(),
			})
		}
		b.textInputFocus = nil
		b.imePending = imePending{}
		b.imeComposing = false
		if b.textInput != 0 {
			b.wl.marshal(b.textInput, 2 /* disable */, 0, 1, 0)
			b.wl.marshal(b.textInput, 7 /* commit */, 0, 1, 0)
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
		if pend.hasDelete {
			applyDeleteSurrounding(w, pend.delBefore, pend.delAfter)
		}
		if pend.hasCommit && pend.commit != "" {
			if b.imeComposing {
				b.imeComposing = false
				w.h.SurfaceEvent(driver.SurfaceEvent{
					Kind:      driver.TextComposition,
					Text:      "",
					Timestamp: driver.MonotonicNow(),
				})
			}
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TextInput,
				Text:      pend.commit,
				Timestamp: driver.MonotonicNow(),
			})
		}
		if pend.hasPreedit && pend.preedit != "" {
			b.imeComposing = true
			beg := byteOffsetToRune(pend.preedit, pend.preeditBeg)
			end := byteOffsetToRune(pend.preedit, pend.preeditEnd)
			if end < beg {
				beg, end = end, beg
			}
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:                driver.TextComposition,
				Text:                pend.preedit,
				Caret:               beg,
				CompositionSelStart: beg,
				CompositionSelEnd:   end,
				Timestamp:           driver.MonotonicNow(),
			})
		} else if b.imeComposing {
			b.imeComposing = false
			w.h.SurfaceEvent(driver.SurfaceEvent{
				Kind:      driver.TextComposition,
				Text:      "",
				Canceled:  !pend.hasCommit,
				Timestamp: driver.MonotonicNow(),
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
		wl.displayFlush(b.display)
		return
	}
	wl.marshal(b.textInput, 1 /* enable */, 0, 1, 0)
	if text, cur, anc := surroundingForTextInput(t); text != "" {
		wl.marshalStr(b.textInput, 3 /* set_surrounding_text */, text,
			int32Arg(int32(cur)),
			int32Arg(int32(anc)),
		)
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
	wl.displayFlush(b.display)
}
