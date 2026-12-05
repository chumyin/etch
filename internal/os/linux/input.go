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

	// Etch mouse button indices (matching driver.PointerEvent.Button).
	etchMouseLeft   = 0
	etchMouseRight  = 1
	etchMouseMiddle = 2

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
	stopX     bool
	stopY     bool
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

// modSideBit returns the single-side bit and pair mask in Backend.heldModSides
// for left/right modifier evdev keycodes so releasing one side keeps the
// modifier active while the opposite side stays held.
func modSideBit(evdev uint32) (bit, pair uint8) {
	switch evdev {
	case 42: // KEY_LEFTSHIFT
		return 1 << 0, 1<<0 | 1<<1
	case 54: // KEY_RIGHTSHIFT
		return 1 << 1, 1<<0 | 1<<1
	case 29: // KEY_LEFTCTRL
		return 1 << 2, 1<<2 | 1<<3
	case 97: // KEY_RIGHTCTRL
		return 1 << 3, 1<<2 | 1<<3
	case 56: // KEY_LEFTALT
		return 1 << 4, 1<<4 | 1<<5
	case 100: // KEY_RIGHTALT
		return 1 << 5, 1<<4 | 1<<5
	case 125: // KEY_LEFTMETA
		return 1 << 6, 1<<6 | 1<<7
	case 126: // KEY_RIGHTMETA
		return 1 << 7, 1<<6 | 1<<7
	default:
		return 0, 0
	}
}

// touchPoints is the single source of truth for active touch contacts,
// assigning monotonically increasing IDs (starting at 1) to compositor slots
// so reused slots never alias distinct touches.
type touchPoints struct {
	down []touchPoint
	last uint64
}

type touchPoint struct {
	slot int32
	id   uint64
	win  *window
	x    float64
	y    float64
}

func (p *touchPoints) index(slot int32) int {
	return slices.IndexFunc(p.down, func(t touchPoint) bool { return t.slot == slot })
}

func (p *touchPoints) begin(slot int32, win *window, x, y float64) (uint64, bool) {
	if p.index(slot) >= 0 {
		return 0, false
	}
	p.last++
	p.down = append(p.down, touchPoint{slot: slot, id: p.last, win: win, x: x, y: y})
	return p.last, true
}

func (p *touchPoints) move(slot int32, x, y float64) (touchPoint, bool) {
	i := p.index(slot)
	if i < 0 {
		return touchPoint{}, false
	}
	p.down[i].x, p.down[i].y = x, y
	return p.down[i], true
}

func (p *touchPoints) end(slot int32) (touchPoint, bool) {
	i := p.index(slot)
	if i < 0 {
		return touchPoint{}, false
	}
	pt := p.down[i]
	p.down = slices.Delete(p.down, i, i+1)
	return pt, true
}

func (p *touchPoints) reset() []touchPoint {
	out := append([]touchPoint(nil), p.down...)
	p.down = p.down[:0]
	return out
}

func (p *touchPoints) removeWindow(w *window) {
	if w == nil || len(p.down) == 0 {
		return
	}
	p.down = slices.DeleteFunc(p.down, func(t touchPoint) bool { return t.win == w })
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
		b.pointer = wl.create(b.seat, 0 /* get_pointer */, wl.ifacePointer)
		wl.listen(b.pointer, b.handlePointerEvent)
		if b.cursorShapeMgr != 0 {
			b.cursorShapeDev = wl.create(b.cursorShapeMgr, 1 /* get_pointer */, wl.ifaceCursorShapeDevice, uint64(b.pointer))
		}
	} else if caps&wlSeatCapPointer == 0 && b.pointer != 0 {
		wl.marshalDestroy(b.cursorShapeDev, 0)
		b.cursorShapeDev = 0
		wl.releaseV3(b.pointer, 1 /* release */)
		b.pointer = 0
		b.pointerFocus = nil
	}

	if caps&wlSeatCapKeyboard != 0 && b.keyboard == 0 {
		b.keyboard = wl.create(b.seat, 1 /* get_keyboard */, wl.ifaceKeyboard)
		wl.listen(b.keyboard, b.handleKeyboardEvent)
	} else if caps&wlSeatCapKeyboard == 0 && b.keyboard != 0 {
		b.stopKeyRepeat()
		wl.releaseV3(b.keyboard, 0 /* release */)
		b.keyboard = 0
		b.keyboardFocus = nil
	}

	if caps&wlSeatCapTouch != 0 && b.touch == 0 {
		b.touch = wl.create(b.seat, 2 /* get_touch */, wl.ifaceTouch)
		wl.listen(b.touch, b.handleTouchEvent)
	} else if caps&wlSeatCapTouch == 0 && b.touch != 0 {
		wl.releaseV3(b.touch, 0 /* release */)
		b.touch = 0
	}
}

func (b *Backend) applyCursor(c driver.Cursor) {
	if b.pointer == 0 || b.lastEnterSerial == 0 {
		return
	}
	if c == driver.CursorNone {
		b.wl.call(b.pointer, 0 /* set_cursor */, uint64(b.lastEnterSerial), 0, 0, 0)
		b.wl.displayFlush(b.display)
		return
	}
	if b.cursorShapeDev != 0 {
		b.wl.call(b.cursorShapeDev, 1 /* set_shape */, uint64(b.lastEnterSerial), uint64(cursorToShape(c)))
		b.wl.displayFlush(b.display)
	}
}

// evdevButtonToEtch maps primary/secondary/middle evdev mouse buttons to
// Etch's button indices and Buttons bitmask (0=left, 1=right, 2=middle).
func evdevButtonToEtch(btn uint32) (int, uint8) {
	switch btn {
	case btnLeft:
		return etchMouseLeft, 1 << etchMouseLeft
	case btnRight:
		return etchMouseRight, 1 << etchMouseRight
	case btnMiddle:
		return etchMouseMiddle, 1 << etchMouseMiddle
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

func (b *Backend) modalBlocksWindow(w *window) bool {
	if b.activeModal == nil || w == nil {
		return false
	}
	return b.activeModal.parent == nil || b.activeModal.parent == w
}

func (b *Backend) modalBlocksChrome(cs chromeSurface) bool {
	if b.activeModal == nil || cs == nil || cs == b.activeModal {
		return false
	}
	switch t := cs.(type) {
	case *windowButtonsOverlay:
		return b.modalBlocksWindow(t.w)
	case *csdTitleBar:
		return b.modalBlocksWindow(t.w)
	default:
		return false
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
			w.resizeEdge = w.resizeEdgeAt(b.pointerX, b.pointerY)
			if w.resizeEdge != xdgResizeEdgeNone {
				b.applyCursor(resizeEdgeCursor(w.resizeEdge))
			} else {
				b.applyCursor(w.cursor)
			}
			w.send(driver.SurfaceEvent{
				Kind:      driver.PointerMove,
				X:         b.pointerX,
				Y:         b.pointerY,
				Buttons:   b.pointerButtons,
				Mods:      b.mods,
				Pointer:   driver.PointerMouse,
				Timestamp: driver.MonotonicNow(),
			})
		}
	case 1: // leave(serial, surface)
		b.axisFrame = pointerAxisFrame{}
		if cs := b.chromePointer; cs != nil {
			b.chromePointer = nil
			b.pointerButtons = 0
			b.swallowedButtons = 0
			cs.onPointerLeave()
			return
		}
		w := b.pointerFocus
		b.pointerFocus = nil
		b.pointerButtons = 0
		b.swallowedButtons = 0
		if w != nil {
			w.scrolling = false
			w.scrollActiveX = false
			w.scrollActiveY = false
			w.resizeEdge = xdgResizeEdgeNone
		}
		w.send(driver.SurfaceEvent{
			Kind:      driver.PointerLeave,
			Mods:      b.mods,
			Pointer:   driver.PointerMouse,
			Timestamp: driver.MonotonicNow(),
		})
	case 2: // motion(time, x, y)
		if len(args) < 3 {
			return
		}
		b.pointerX = argFixed(args[1])
		b.pointerY = argFixed(args[2])
		if cs := b.chromePointer; cs != nil {
			if b.modalBlocksChrome(cs) {
				return
			}
			cs.onPointerMove(b.pointerX, b.pointerY)
			return
		}
		if w := b.pointerFocus; w != nil && !b.modalBlocksWindow(w) {
			if edge := w.resizeEdgeAt(b.pointerX, b.pointerY); edge != w.resizeEdge {
				w.resizeEdge = edge
				if edge != xdgResizeEdgeNone {
					b.applyCursor(resizeEdgeCursor(edge))
				} else {
					b.applyCursor(w.cursor)
				}
			}
			w.send(driver.SurfaceEvent{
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
		if pressed {
			b.lastPressSerial = serial
		}

		if key, ok := evdevSideButtonKey(evBtn); ok {
			kind := driver.KeyReleased
			if pressed {
				kind = driver.KeyPressed
			}
			b.pointerFocus.send(driver.SurfaceEvent{
				Kind:      kind,
				Key:       key,
				Mods:      b.mods,
				Timestamp: driver.MonotonicNow(),
			})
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
			if b.modalBlocksChrome(cs) {
				return
			}
			if b.activePopup != nil && !b.activePopup.containsSurface(cs) {
				if pressed {
					b.activePopup.rootMenu().done = true
					b.swallowedButtons |= mask
				}
				return
			}
			cs.onPointerButton(btn, pressed, b.pointerX, b.pointerY)
			return
		}
		if b.activePopup != nil {
			if pressed {
				b.activePopup.rootMenu().done = true
				b.swallowedButtons |= mask
			}
			return
		}
		w := b.pointerFocus
		if w == nil || w.h == nil || w.closed || b.modalBlocksWindow(w) {
			return
		}
		ev := driver.SurfaceEvent{
			Kind:      driver.PointerUp,
			X:         b.pointerX,
			Y:         b.pointerY,
			Button:    btn,
			Buttons:   b.pointerButtons,
			Mods:      b.mods,
			Pointer:   driver.PointerMouse,
			Timestamp: driver.MonotonicNow(),
		}
		if pressed {
			if btn == etchMouseLeft && w.resizeEdge != xdgResizeEdgeNone {
				b.swallowedButtons |= mask
				w.startResize(w.resizeEdge)
				return
			}
			clicks := w.clicks.Press(btn, b.pointerX, b.pointerY, ms, b.doubleClick())
			if btn == etchMouseLeft && w.send(driver.SurfaceEvent{
				Kind: driver.DragRegionAt,
				X:    b.pointerX,
				Y:    b.pointerY,
			}) == driver.OutcomeHandled {
				b.swallowedButtons |= mask
				if clicks == 2 {
					w.TitleBarDoubleClicked()
				} else {
					w.StartDrag()
				}
				return
			}
			ev.Kind = driver.PointerDown
			ev.Clicks = clicks
		} else if b.swallowedButtons&mask != 0 {
			b.swallowedButtons &^= mask
			return
		}
		w.send(ev)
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
		if b.pointer != 0 && b.wl.proxyGetVersion(b.pointer) < 5 {
			b.flushAxisFrame()
		}
	case 5: // frame
		b.flushAxisFrame()
	case 6: // axis_source(source)
		if len(args) > 0 {
			b.axisFrame.hasSource = true
			b.axisFrame.source = argU32(args[0])
		}
	case 7: // axis_stop(time, axis)
		if len(args) >= 2 {
			if argU32(args[1]) == wlPointerAxisVertical {
				b.axisFrame.stopY = true
			} else {
				b.axisFrame.stopX = true
			}
		} else {
			b.axisFrame.stopped = true
		}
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
	anyStop := af.stopped || af.stopX || af.stopY
	if !af.hasAxis && !anyStop {
		return
	}
	if cs := b.chromePointer; cs != nil {
		if sc, ok := cs.(interface{ onPointerScroll(float64) }); ok && af.hasAxis {
			dy := af.dy
			if dy == 0 && af.value120Y != 0 {
				dy = float64(af.value120Y) * 30.0 / 120.0
			} else if dy == 0 && af.discreteY != 0 {
				dy = float64(af.discreteY) * 30.0
			}
			sc.onPointerScroll(dy)
		}
		return
	}
	w := b.pointerFocus
	if w == nil || w.h == nil || w.closed || b.modalBlocksWindow(w) {
		return
	}
	precise := af.hasSource && (af.source == wlPointerAxisSourceFinger || af.source == wlPointerAxisSourceContinuous)
	// Many compositors (e.g. Mutter, wlroots) emit axis_stop in a standalone
	// wl_pointer.frame without repeating axis_source; keep precise=true so the
	// ongoing touchpad scroll finishes with ScrollPhaseEnded.
	if !precise && anyStop && !af.hasSource && w.scrolling {
		precise = true
	}
	if !af.hasAxis && anyStop && !precise {
		return
	}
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
		if af.dx != 0 {
			w.scrollActiveX = true
		}
		if af.dy != 0 {
			w.scrollActiveY = true
		}
		if af.stopped {
			w.scrollActiveX = false
			w.scrollActiveY = false
		}
		if af.stopX {
			w.scrollActiveX = false
		}
		if af.stopY {
			w.scrollActiveY = false
		}
		allStopped := anyStop && !af.hasAxis && !w.scrollActiveX && !w.scrollActiveY
		switch {
		case allStopped:
			if !w.scrolling {
				return
			}
			w.scrolling = false
			phase = driver.ScrollPhaseEnded
		case !af.hasAxis:
			// One axis stopped while the orthogonal axis is still scrolling.
			return
		case !w.scrolling:
			w.scrolling = true
			phase = driver.ScrollPhaseBegan
		default:
			phase = driver.ScrollPhaseChanged
		}
	} else {
		w.scrolling = false
		w.scrollActiveX = false
		w.scrollActiveY = false
	}
	// Wayland wl_pointer.axis uses positive values for scroll down/right,
	// matching Etch's PointerScroll convention directly.
	w.send(driver.SurfaceEvent{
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
		b.heldModSides = 0
		if len(args) >= 3 {
			for _, code := range readWLArrayU32(argPtr(args[2])) {
				if side, _ := modSideBit(code); side != 0 {
					b.heldModSides |= side
				}
			}
		}
		surf := argPtr(args[1])
		if cs := b.chromeSurfaces[surf]; cs != nil {
			b.chromeKeyboard = cs
			b.keyboardFocus = nil
			return
		}
		b.chromeKeyboard = nil
		w := b.windows[surf]
		b.keyboardFocus = w
		if w != nil && w.xdgToplevel == 0 {
			// Layer surfaces and popups have no xdg_toplevel.configure activated state.
			w.setFocused(true)
		}
	case 2: // leave(serial, surface)
		b.stopKeyRepeat()
		prev := b.keyboardFocus
		mods := b.mods
		b.heldModSides = 0
		b.mods = 0
		b.chromeKeyboard = nil
		b.keyboardFocus = nil
		if prev != nil {
			prev.held.LiftAll(mods, prev.send)
			if prev.xdgToplevel == 0 {
				prev.setFocused(false)
			}
		}
	case 3: // key(serial, time, key, state)
		if len(args) < 4 {
			return
		}
		b.lastInputSerial = argU32(args[0])
		code := argU32(args[2])
		pressed := argU32(args[3]) == wlKeyboardStatePressed
		if cs := b.chromeKeyboard; cs != nil {
			if b.modalBlocksChrome(cs) {
				return
			}
			key := driver.KeyForScancode(uint16(code))
			if b.xkb != nil {
				_, key, _ = b.xkb.translate(code)
			}
			cs.onKey(key, pressed)
			return
		}
		if b.modalBlocksWindow(b.keyboardFocus) {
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
				b.keyboardFocus.send(driver.SurfaceEvent{
					Kind:      driver.ModifiersChanged,
					Mods:      b.mods,
					Timestamp: driver.MonotonicNow(),
				})
			}
		}
	case 5: // repeat_info(rate, delay)
		if len(args) < 2 {
			return
		}
		b.repeatRate = int(argI32(args[0]))
		b.repeatDelay = time.Duration(argI32(args[1])) * time.Millisecond
		if b.repeatRate <= 0 {
			b.stopKeyRepeat()
		}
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
	kind, rawKind := driver.KeyPressed, driver.RawKeyPressed
	if !pressed {
		kind, rawKind = driver.KeyReleased, driver.RawKeyReleased
	}

	// Modifier key on its own: update modifier state (keeping the bit if the
	// opposite-side modifier is still held) and send ModifiersChanged + RawKey.
	if bit := modifierKeysym(sym); bit != 0 {
		side, pair := modSideBit(evdevCode)
		if pressed {
			b.heldModSides |= side
			b.mods |= bit
		} else {
			b.heldModSides &^= side
			if b.heldModSides&pair == 0 {
				b.mods &^= bit
			}
		}
		w.send(driver.SurfaceEvent{Kind: driver.ModifiersChanged, Mods: b.mods, Timestamp: ts})
		if code != driver.CodeUnknown {
			w.send(driver.SurfaceEvent{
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

	if pressed {
		w.clientComposition.Reset()
	}
	evText := ""
	if pressed {
		evText = text
	}
	ev := driver.SurfaceEvent{
		Kind:        kind,
		Key:         key,
		PhysicalKey: phys,
		Code:        code,
		Mods:        b.mods,
		Repeat:      repeat,
		Text:        evText,
		Timestamp:   ts,
	}
	if key == driver.KeyUnknown {
		switch {
		case !pressed && phys != driver.KeyUnknown:
			ev.Text = ""
			w.send(ev)
			return
		case !driver.KeyByPosition(key, phys, b.mods):
			if code == driver.CodeUnknown {
				return
			}
			ev.Kind = rawKind
			ev.Text = ""
		}
	}

	if out := w.send(ev); pressed && out != driver.OutcomeHandled && text != "" && b.mods&(driver.ModCtrl|driver.ModAlt|driver.ModSuper) == 0 {
		w.commitText(text)
	}
}

func (b *Backend) startKeyRepeat(evdevCode uint32) {
	if b.repeatRate <= 0 {
		b.stopKeyRepeat()
		return
	}
	if b.xkb != nil && !b.xkb.keyRepeats(evdevCode) {
		// Non-repeating keys (e.g. Shift/Ctrl) must not interrupt an active repeat.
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
			ev.Clicks = w.clicks.Press(ev.Button, ev.X, ev.Y, ms, dc)
		}
		w.send(ev)
	}
}

func (b *Backend) handleTouchEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // down(serial, time, surface, id, x, y)
		if len(args) < 6 {
			return
		}
		serial := argU32(args[0])
		b.lastInputSerial = serial
		b.lastPressSerial = serial
		ms := argU32(args[1])
		surf := argPtr(args[2])
		slot := argI32(args[3])
		x, y := argFixed(args[4]), argFixed(args[5])
		if cs := b.chromeSurfaces[surf]; cs != nil {
			if b.modalBlocksChrome(cs) {
				return
			}
			if b.activePopup != nil && !b.activePopup.containsSurface(cs) {
				b.activePopup.rootMenu().done = true
				return
			}
			if !b.hasChromeTouch {
				b.hasChromeTouch = true
				b.chromeTouchSlot = slot
				b.chromeTouchSurf = cs
				b.chromeTouchX = x
				b.chromeTouchY = y
				cs.onPointerMove(x, y)
				cs.onPointerButton(etchMouseLeft, true, x, y)
			}
			return
		}
		if b.activePopup != nil {
			b.activePopup.rootMenu().done = true
			return
		}
		w := b.windows[surf]
		if b.modalBlocksWindow(w) {
			return
		}
		fingerID, ok := b.touchPts.begin(slot, w, x, y)
		if !ok || w == nil {
			return
		}
		w.send(driver.SurfaceEvent{
			Kind:      driver.TouchDown,
			ID:        fingerID,
			X:         x,
			Y:         y,
			Mods:      b.mods,
			Pointer:   driver.PointerTouch,
			Timestamp: driver.MonotonicNow(),
		})
		b.emitTouchGestureEvents(w, ms, w.touch.Begin(uintptr(fingerID), x, y, ms))
	case 1: // up(serial, time, id)
		if len(args) < 3 {
			return
		}
		b.lastInputSerial = argU32(args[0])
		ms := argU32(args[1])
		slot := argI32(args[2])
		if b.hasChromeTouch && slot == b.chromeTouchSlot {
			cs := b.chromeTouchSurf
			x, y := b.chromeTouchX, b.chromeTouchY
			b.hasChromeTouch = false
			b.chromeTouchSurf = nil
			if cs != nil {
				cs.onPointerButton(etchMouseLeft, false, x, y)
				cs.onPointerLeave()
			}
			return
		}
		pt, ok := b.touchPts.end(slot)
		if !ok || pt.win == nil {
			return
		}
		pt.win.send(driver.SurfaceEvent{
			Kind:      driver.TouchUp,
			ID:        pt.id,
			X:         pt.x,
			Y:         pt.y,
			Mods:      b.mods,
			Pointer:   driver.PointerTouch,
			Timestamp: driver.MonotonicNow(),
		})
		b.emitTouchGestureEvents(pt.win, ms, pt.win.touch.End(uintptr(pt.id), pt.x, pt.y, ms, false))
	case 2: // motion(time, id, x, y)
		if len(args) < 4 {
			return
		}
		ms := argU32(args[0])
		slot := argI32(args[1])
		x, y := argFixed(args[2]), argFixed(args[3])
		if b.hasChromeTouch && slot == b.chromeTouchSlot {
			b.chromeTouchX = x
			b.chromeTouchY = y
			if b.chromeTouchSurf != nil {
				b.chromeTouchSurf.onPointerMove(x, y)
			}
			return
		}
		pt, ok := b.touchPts.move(slot, x, y)
		if !ok || pt.win == nil {
			return
		}
		pt.win.send(driver.SurfaceEvent{
			Kind:      driver.TouchMove,
			ID:        pt.id,
			X:         pt.x,
			Y:         pt.y,
			Mods:      b.mods,
			Pointer:   driver.PointerTouch,
			Timestamp: driver.MonotonicNow(),
		})
		b.emitTouchGestureEvents(pt.win, ms, pt.win.touch.Move(uintptr(pt.id), pt.x, pt.y))
	case 4: // cancel
		if b.hasChromeTouch {
			cs := b.chromeTouchSurf
			b.hasChromeTouch = false
			b.chromeTouchSurf = nil
			if cs != nil {
				cs.onPointerLeave()
			}
		}
		now := driver.MonotonicNow()
		for _, pt := range b.touchPts.reset() {
			if pt.win == nil {
				continue
			}
			pt.win.send(driver.SurfaceEvent{
				Kind:      driver.TouchCancel,
				ID:        pt.id,
				Mods:      b.mods,
				Pointer:   driver.PointerTouch,
				Timestamp: now,
			})
			b.emitTouchGestureEvents(pt.win, 0, pt.win.touch.End(uintptr(pt.id), pt.x, pt.y, 0, true))
		}
	}
}

// --- zwp_text_input_v3 (IME) ---

func (b *Backend) initTextInput() {
	if b.textInputMgr == 0 || b.seat == 0 || b.textInput != 0 {
		return
	}
	b.textInput = b.wl.create(b.textInputMgr, 1 /* get_text_input */, b.wl.ifaceTextInputV3, uint64(b.seat))
	b.wl.listen(b.textInput, b.handleTextInputEvent)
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

func deleteRuneCounts(text string, cur int, beforeBytes, afterBytes uint32) (delBefore, delAfter int) {
	cur = min(max(cur, 0), len(text))
	start := max(cur-int(beforeBytes), 0)
	for start < cur && !utf8.RuneStart(text[start]) {
		start++
	}
	end := min(cur+int(afterBytes), len(text))
	for end > cur && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return utf8.RuneCountInString(text[start:cur]), utf8.RuneCountInString(text[cur:end])
}

func applyDeleteSurrounding(w *window, beforeBytes, afterBytes uint32) {
	if w == nil || w.closed || (beforeBytes == 0 && afterBytes == 0) {
		return
	}
	t := w.textInputState
	if t.Client != nil {
		ctx := driver.ClientTextContext(t.Client)
		delBefore, delAfter := deleteRuneCounts(ctx.Text, driver.UTF16ByteOffset(ctx.Text, ctx.Caret), beforeBytes, afterBytes)
		if delBefore > 0 || delAfter > 0 {
			r := driver.ClientDeleteRange(t.Client, -delBefore, delBefore+delAfter)
			t.Client.ReplaceText(&r, "")
		}
		return
	}
	delBefore, delAfter := deleteRuneCounts(t.Text, runeOffsetToByte(t.Text, t.End), beforeBytes, afterBytes)
	if delBefore > 0 || delAfter > 0 {
		w.send(driver.SurfaceEvent{
			Kind:      driver.TextInput,
			Replace:   true,
			From:      max(t.End-delBefore, 0),
			To:        t.End + delAfter,
			Timestamp: driver.MonotonicNow(),
		})
	}
}

func (b *Backend) clearIMEComposition(w *window, canceled bool) {
	if !b.imeComposing || w == nil {
		return
	}
	b.imeComposing = false
	if c := w.textInputState.Client; c != nil {
		if canceled {
			w.clientComposition.Cancel(c)
		} else {
			w.clientComposition.End(c)
		}
		return
	}
	w.send(driver.SurfaceEvent{
		Kind:      driver.TextComposition,
		Canceled:  canceled,
		Timestamp: driver.MonotonicNow(),
	})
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
		b.textInputEnabled = false
		b.imeSyncDeferred = false
		if w != nil && w.textInputState.Active {
			b.syncTextInput(w)
		}
	case 1: // leave(surface)
		b.clearIMEComposition(b.textInputFocus, true)
		b.textInputFocus = nil
		b.imePending = imePending{}
		b.imeSyncDeferred = false
		if b.textInput != 0 && b.textInputEnabled {
			b.textInputEnabled = false
			b.wl.call(b.textInput, 2 /* disable */)
			b.wl.call(b.textInput, 7 /* commit */)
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
		b.imeInDone = true
		// zwp_text_input_v3 order: clear existing preedit before deleting
		// surrounding text or committing text, then install the new preedit.
		hasNewPreedit := pend.hasPreedit && pend.preedit != ""
		hasNewCommit := pend.hasCommit && pend.commit != ""
		if b.imeComposing && (pend.hasDelete || hasNewCommit || !hasNewPreedit) {
			canceled := !pend.hasCommit && !pend.hasDelete && !hasNewPreedit
			b.clearIMEComposition(w, canceled)
		}
		if pend.hasDelete && w.textInputState.Purpose != driver.TextPurposePassword {
			applyDeleteSurrounding(w, pend.delBefore, pend.delAfter)
		}
		if hasNewCommit {
			w.commitText(pend.commit)
		}
		if hasNewPreedit {
			b.imeComposing = true
			beg := byteOffsetToRune(pend.preedit, pend.preeditBeg)
			end := byteOffsetToRune(pend.preedit, pend.preeditEnd)
			if end < beg {
				beg, end = end, beg
			}
			if c := w.textInputState.Client; c != nil {
				w.clientComposition.Reset()
				runes := []rune(pend.preedit)
				selStart := driver.UTF16Len(string(runes[:beg]))
				selEnd := driver.UTF16Len(string(runes[:end]))
				c.SetMarkedText(nil, pend.preedit, driver.TextRange{Start: selStart, End: selEnd})
			} else {
				w.send(driver.SurfaceEvent{
					Kind:                driver.TextComposition,
					Text:                pend.preedit,
					Caret:               beg,
					CompositionSelStart: beg,
					CompositionSelEnd:   end,
					Timestamp:           driver.MonotonicNow(),
				})
			}
		}
		b.imeInDone = false
		if b.imeSyncDeferred {
			b.imeSyncDeferred = false
			if b.textInputFocus == w && !w.closed {
				b.syncTextInput(w)
			}
		}
	}
}

func textInputContentType(p driver.TextInputPurpose) (hint, purpose uint32) {
	// Standard zwp_text_input_v3 content_hint / content_purpose enums.
	switch p {
	case driver.TextPurposePassword:
		return 0x40 | 0x80 /* hidden_text | sensitive_data */, 8 /* password */
	case driver.TextPurposeEmail:
		return 0, 6 // email
	case driver.TextPurposeURL:
		return 0, 5 // url
	case driver.TextPurposeNumber:
		return 0, 3 // number
	case driver.TextPurposeMultiline:
		return 0x200 /* multiline */, 0 // normal
	default:
		return 0, 0 // normal
	}
}

func (b *Backend) syncTextInput(w *window) {
	if b.textInput == 0 {
		return
	}
	if b.imeInDone {
		b.imeSyncDeferred = true
		return
	}
	wl := b.wl
	t := w.textInputState
	if !t.Active || t.NoInputMethod {
		b.imeComposing = false
		if b.textInputEnabled {
			b.textInputEnabled = false
			wl.call(b.textInput, 2 /* disable */)
			wl.call(b.textInput, 7 /* commit */)
			wl.displayFlush(b.display)
		}
		return
	}
	if !b.textInputEnabled {
		b.textInputEnabled = true
		wl.call(b.textInput, 1 /* enable */)
	}
	if t.Purpose != driver.TextPurposePassword {
		text, cur, anc := surroundingForTextInput(t)
		wl.marshalStr(b.textInput, 3 /* set_surrounding_text */, text,
			int32Arg(int32(cur)),
			int32Arg(int32(anc)),
		)
	}
	hint, purpose := textInputContentType(t.Purpose)
	wl.call(b.textInput, 5 /* set_content_type */, uint64(hint), uint64(purpose))
	wl.call(b.textInput, 6, /* set_cursor_rectangle */
		int32Arg(int32(t.Caret.X)),
		int32Arg(int32(t.Caret.Y)),
		int32Arg(int32(max(int(t.Caret.W), 1))),
		int32Arg(int32(max(int(t.Caret.H), 1))),
	)
	wl.call(b.textInput, 7 /* commit */)
	wl.displayFlush(b.display)
}
