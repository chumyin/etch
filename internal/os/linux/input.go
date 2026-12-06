//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"slices"
	"time"
	"unicode/utf8"

	wlime "github.com/ekesti/wlx/ime"
	"github.com/ekesti/wlx/proto/core"
	wlxdg "github.com/ekesti/wlx/proto/xdg"
	"github.com/ekesti/wlx/proto/zwp"
	wlseat "github.com/ekesti/wlx/seat"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	// Linux evdev mouse button codes (linux/input-event-codes.h).
	btnLeft    = 0x110
	btnRight   = 0x111
	btnMiddle  = 0x112
	btnSide    = 0x113
	btnExtra   = 0x114
	btnForward = 0x115
	btnBack    = 0x116

	// Etch mouse button indices (matching driver.PointerEvent.Button).
	etchMouseLeft   = 0
	etchMouseRight  = 1
	etchMouseMiddle = 2
)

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

func (b *Backend) applyCursor(c driver.Cursor) {
	if b.seatMgr == nil || b.lastEnterSerial == 0 {
		return
	}
	if c == driver.CursorNone {
		_ = b.seatMgr.HideCursor(b.lastEnterSerial)
		return
	}
	_ = b.seatMgr.SetCursorShape(b.lastEnterSerial, cursorToShape(c))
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

func (b *Backend) onPointerEnter(serial uint32, surf core.Surface, x, y float64) {
	b.lastEnterSerial = serial
	b.pointerX = x
	b.pointerY = y
	surfID := surf.ID()
	if cs := b.chromeSurfaces[surfID]; cs != nil {
		b.chromePointer = cs
		b.pointerFocus = nil
		b.applyCursor(driver.CursorDefault)
		cs.onPointerMove(b.pointerX, b.pointerY)
		return
	}
	b.chromePointer = nil
	w := b.windows[surfID]
	b.pointerFocus = w
	if w != nil {
		w.resizeEdge = w.resizeEdgeAt(b.pointerX, b.pointerY)
		if w.resizeEdge != wlxdg.ToplevelResizeEdgeNone {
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
}

func (b *Backend) onPointerLeave(_ uint32, _ core.Surface) {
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
		w.resizeEdge = wlxdg.ToplevelResizeEdgeNone
	}
	w.send(driver.SurfaceEvent{
		Kind:      driver.PointerLeave,
		Mods:      b.mods,
		Pointer:   driver.PointerMouse,
		Timestamp: driver.MonotonicNow(),
	})
}

func (b *Backend) onPointerMotion(_ uint32, x, y float64) {
	b.pointerX = x
	b.pointerY = y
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
			if edge != wlxdg.ToplevelResizeEdgeNone {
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
}

func (b *Backend) onPointerButton(serial, ms, evBtn uint32, pressed bool) {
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
		if btn == etchMouseLeft && w.resizeEdge != wlxdg.ToplevelResizeEdgeNone {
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
}

func (b *Backend) onPointerAxis(af wlseat.AxisFrame) {
	anyStop := af.AnyStop()
	if !af.HasAxis && !anyStop {
		return
	}
	if cs := b.chromePointer; cs != nil {
		if sc, ok := cs.(interface{ onPointerScroll(float64) }); ok && af.HasAxis {
			dy := af.DY
			if dy == 0 && af.Value120Y != 0 {
				dy = float64(af.Value120Y) * 30.0 / 120.0
			} else if dy == 0 && af.DiscreteY != 0 {
				dy = float64(af.DiscreteY) * 30.0
			}
			sc.onPointerScroll(dy)
		}
		return
	}
	w := b.pointerFocus
	if w == nil || w.h == nil || w.closed || b.modalBlocksWindow(w) {
		return
	}
	precise := af.IsPrecise()
	// Many compositors (e.g. Mutter, wlroots) emit axis_stop in a standalone
	// wl_pointer.frame without repeating axis_source; keep precise=true so the
	// ongoing touchpad scroll finishes with ScrollPhaseEnded.
	if !precise && anyStop && !af.HasSource && w.scrolling {
		precise = true
	}
	if !af.HasAxis && anyStop && !precise {
		return
	}
	dx, dy := af.DX, af.DY
	if !precise {
		// Convert wheel ticks to DIP deltas (50 DIPs per 120-unit detent).
		if af.Value120X != 0 || af.Value120Y != 0 {
			dx = float64(af.Value120X) * 50.0 / 120.0
			dy = float64(af.Value120Y) * 50.0 / 120.0
		} else if af.DiscreteX != 0 || af.DiscreteY != 0 {
			dx = float64(af.DiscreteX) * 50.0
			dy = float64(af.DiscreteY) * 50.0
		}
	}
	phase := driver.ScrollPhaseNone
	if precise {
		if af.DX != 0 {
			w.scrollActiveX = true
		}
		if af.DY != 0 {
			w.scrollActiveY = true
		}
		if af.StopX {
			w.scrollActiveX = false
		}
		if af.StopY {
			w.scrollActiveY = false
		}
		allStopped := anyStop && !af.HasAxis && !w.scrollActiveX && !w.scrollActiveY
		switch {
		case allStopped:
			if !w.scrolling {
				return
			}
			w.scrolling = false
			phase = driver.ScrollPhaseEnded
		case !af.HasAxis:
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

func (b *Backend) onKeyboardEnter(_ uint32, surf core.Surface, keys []uint32) {
	b.heldModSides = 0
	for _, code := range keys {
		if side, _ := modSideBit(code); side != 0 {
			b.heldModSides |= side
		}
	}
	surfID := surf.ID()
	if cs := b.chromeSurfaces[surfID]; cs != nil {
		b.chromeKeyboard = cs
		b.keyboardFocus = nil
		return
	}
	b.chromeKeyboard = nil
	w := b.windows[surfID]
	b.keyboardFocus = w
	if w != nil && w.xdgToplevel.IsZero() {
		// Layer surfaces and popups have no xdg_toplevel.configure activated state.
		w.setFocused(true)
	}
}

func (b *Backend) onKeyboardLeave(_ uint32, _ core.Surface) {
	b.stopKeyRepeat()
	prev := b.keyboardFocus
	mods := b.mods
	b.heldModSides = 0
	b.mods = 0
	b.chromeKeyboard = nil
	b.keyboardFocus = nil
	if prev != nil {
		prev.held.LiftAll(mods, prev.send)
		if prev.xdgToplevel.IsZero() {
			prev.setFocused(false)
		}
	}
}

func (b *Backend) onKeyboardKey(serial, _, code uint32, pressed bool) {
	b.lastInputSerial = serial
	if cs := b.chromeKeyboard; cs != nil {
		if b.modalBlocksChrome(cs) {
			return
		}
		_, key, _ := translateXKBKey(b.xkb, code)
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
}

func (b *Backend) onKeyboardModifiers(_, depressed, latched, locked, group uint32) {
	if b.xkb != nil {
		b.xkb.UpdateModifiers(depressed, latched, locked, group)
		newMods := xkbModsToDriver(b.xkb.Modifiers())
		if newMods != b.mods {
			b.mods = newMods
			b.keyboardFocus.send(driver.SurfaceEvent{
				Kind:      driver.ModifiersChanged,
				Mods:      b.mods,
				Timestamp: driver.MonotonicNow(),
			})
		}
	}
}

func (b *Backend) onKeyboardRepeatInfo(rate int, delay time.Duration) {
	b.repeatRate = rate
	b.repeatDelay = delay
	if b.repeatRate <= 0 {
		b.stopKeyRepeat()
	}
}

func (b *Backend) dispatchKey(evdevCode uint32, pressed, repeat bool) {
	w := b.keyboardFocus
	if w == nil || w.h == nil || w.closed {
		return
	}
	sym, key, text := translateXKBKey(b.xkb, evdevCode)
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
	if b.xkb != nil && !b.xkb.KeyRepeats(evdevCode) {
		// Non-repeating keys (e.g. Shift/Ctrl) must not interrupt an active repeat.
		return
	}
	b.repeatKey = evdevCode
	b.repeatActive = true
	if b.repeatTimer != nil {
		interval := time.Second / time.Duration(b.repeatRate)
		b.repeatTimer.Arm(b.repeatDelay, interval)
	}
}

func (b *Backend) stopKeyRepeat() {
	if !b.repeatActive {
		return
	}
	b.repeatActive = false
	b.repeatKey = 0
	if b.repeatTimer != nil {
		b.repeatTimer.Disarm()
	}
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

func (b *Backend) onTouchDown(serial, ms uint32, surf core.Surface, slot int32, x, y float64) {
	b.lastInputSerial = serial
	b.lastPressSerial = serial
	surfID := surf.ID()
	if cs := b.chromeSurfaces[surfID]; cs != nil {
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
	w := b.windows[surfID]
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
}

func (b *Backend) onTouchUp(serial, ms uint32, slot int32) {
	b.lastInputSerial = serial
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
}

func (b *Backend) onTouchMotion(ms uint32, slot int32, x, y float64) {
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
}

func (b *Backend) onTouchCancel() {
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

// --- zwp_text_input_v3 (IME) ---

func byteOffsetToRune(s string, off int32) int {
	if off < 0 {
		return utf8.RuneCountInString(s)
	}
	n := min(int(off), len(s))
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

func surroundingForTextInput(t driver.TextInputState) (text string, cursorByte, anchorByte int, ok bool) {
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
	return wlime.ClampSurroundingText(text, cursorByte, anchorByte)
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

func (b *Backend) onTextInputEnter(surf core.Surface) {
	w := b.windows[surf.ID()]
	b.textInputFocus = w
	b.imeComposing = false
	if w != nil {
		w.hasLastIMESurr = false
		if w.textInputState.Active {
			b.syncTextInput(w, true)
		}
	}
}

func (b *Backend) onTextInputLeave(_ core.Surface) {
	b.clearIMEComposition(b.textInputFocus, true)
	b.textInputFocus = nil
}

func (b *Backend) onTextInputDone(ev wlime.Event) {
	w := b.textInputFocus
	if w == nil || w.h == nil || w.closed || b.modalBlocksWindow(w) {
		return
	}
	b.imeInDone = true
	defer func() { b.imeInDone = false }()
	// zwp_text_input_v3 order: clear existing preedit before deleting
	// surrounding text or committing text, then install the new preedit.
	hasNewPreedit := ev.HasPreedit && ev.Preedit != ""
	hasNewCommit := ev.HasCommit && ev.Commit != ""
	if b.imeComposing && (ev.HasDelete || hasNewCommit || !hasNewPreedit) {
		canceled := !ev.HasCommit && !ev.HasDelete && !hasNewPreedit
		b.clearIMEComposition(w, canceled)
	}
	if ev.HasDelete && w.textInputState.Purpose != driver.TextPurposePassword {
		applyDeleteSurrounding(w, ev.DeleteBefore, ev.DeleteAfter)
	}
	if hasNewCommit {
		w.commitText(ev.Commit)
	}
	if hasNewPreedit {
		b.imeComposing = true
		beg := byteOffsetToRune(ev.Preedit, ev.PreeditBeg)
		end := byteOffsetToRune(ev.Preedit, ev.PreeditEnd)
		if end < beg {
			beg, end = end, beg
		}
		if c := w.textInputState.Client; c != nil {
			w.clientComposition.Reset()
			runes := []rune(ev.Preedit)
			selStart := driver.UTF16Len(string(runes[:beg]))
			selEnd := driver.UTF16Len(string(runes[:end]))
			c.SetMarkedText(nil, ev.Preedit, driver.TextRange{Start: selStart, End: selEnd})
		} else {
			w.send(driver.SurfaceEvent{
				Kind:                driver.TextComposition,
				Text:                ev.Preedit,
				Caret:               beg,
				CompositionSelStart: beg,
				CompositionSelEnd:   end,
				Timestamp:           driver.MonotonicNow(),
			})
		}
	}
}

func textInputContentType(p driver.TextInputPurpose) (hint, purpose uint32) {
	switch p {
	case driver.TextPurposePassword:
		return zwp.TextInputV3ContentHintHiddenText | zwp.TextInputV3ContentHintSensitiveData, zwp.TextInputV3ContentPurposePassword
	case driver.TextPurposeEmail:
		return zwp.TextInputV3ContentHintNone, zwp.TextInputV3ContentPurposeEmail
	case driver.TextPurposeURL:
		return zwp.TextInputV3ContentHintNone, zwp.TextInputV3ContentPurposeUrl
	case driver.TextPurposeNumber:
		return zwp.TextInputV3ContentHintNone, zwp.TextInputV3ContentPurposeNumber
	case driver.TextPurposeMultiline:
		return zwp.TextInputV3ContentHintMultiline, zwp.TextInputV3ContentPurposeNormal
	default:
		return zwp.TextInputV3ContentHintNone, zwp.TextInputV3ContentPurposeNormal
	}
}

func (b *Backend) syncTextInput(w *window, reset bool) {
	t := w.textInputState
	if !t.Active || t.NoInputMethod {
		b.imeComposing = false
		w.hasLastIMESurr = false
		b.ime.Sync(wlime.State{Enabled: false})
		return
	}
	hint, purpose := textInputContentType(t.Purpose)
	st := wlime.State{
		Enabled:        true,
		Reset:          reset,
		ContentHint:    hint,
		ContentPurpose: purpose,
		CursorX:        int32(t.Caret.X),
		CursorY:        int32(t.Caret.Y),
		CursorW:        int32(t.Caret.W),
		CursorH:        int32(t.Caret.H),
	}
	if t.Purpose != driver.TextPurposePassword {
		if text, cur, anc, ok := surroundingForTextInput(t); ok {
			st.HasSurrounding = true
			st.Surrounding = text
			st.CursorByte = cur
			st.AnchorByte = anc
			changed := !w.hasLastIMESurr || text != w.lastIMESurr || cur != w.lastIMECur || anc != w.lastIMEAnc
			if changed && !b.imeInDone {
				st.ChangeCause = zwp.TextInputV3ChangeCauseOther
			}
			w.lastIMESurr, w.lastIMECur, w.lastIMEAnc, w.hasLastIMESurr = text, cur, anc, true
		} else {
			w.hasLastIMESurr = false
		}
	} else {
		w.hasLastIMESurr = false
	}
	b.ime.Sync(st)
}
