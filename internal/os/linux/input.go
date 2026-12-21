//go:build linux && !android && (amd64 || arm64)

package linux

func (b *Backend) modalBlocksWindow(w *window) bool {
	if w == nil {
		return false
	}
	if b.activeModal != nil && (b.activeModal.parent == nil || b.activeModal.parent == w) {
		return true
	}
	for _, ch := range b.windows {
		if ch == nil || ch == w || ch.closed || !ch.visible || ch.opts == nil || !ch.opts.Modal {
			continue
		}
		for steps, p := 0, ch.parentWindow(); p != nil && steps < len(b.windows); steps, p = steps+1, p.parentWindow() {
			if p == w {
				return true
			}
		}
	}
	return false
}

func (b *Backend) modalBlocksChrome(cs chromeSurface) bool {
	if cs == nil || (b.activeModal != nil && cs == b.activeModal) {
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

// dismissOutsidePopup reports whether an active popup menu intercepts an input
// event targeting cs (nil for non-chrome windows), closing the popup on press.
func (b *Backend) dismissOutsidePopup(cs chromeSurface, pressed bool) bool {
	if b.activePopup == nil || (cs != nil && b.activePopup.containsSurface(cs)) {
		return false
	}
	if pressed {
		b.activePopup.rootMenu().done = true
	}
	return true
}

func (b *Backend) canDeliverInput(w *window) bool {
	return w != nil && w.h != nil && !w.closed && !b.modalBlocksWindow(w)
}

const (
	userEventNone uint8 = iota
	userEventPointer
	userEventKeyboard
	userEventTouch
)

func (b *Backend) noteInputSerial(serial uint32) {
	b.lastInputSerial = serial
	if b.clip != nil {
		b.clip.noteInputSerial(serial)
	}
}

func (b *Backend) recordUserEventSerial(serial uint32, kind uint8) {
	if serial == 0 {
		return
	}
	b.lastUserEventSerial = serial
	b.lastUserEventKind = kind
}

// onSeatRemoved resets all seat-scoped input, focus, serial, IME, and transfer
// state when the active wl_seat global is removed by the compositor.
func (b *Backend) onSeatRemoved() {
	b.resetPointerState()
	b.resetKeyboardState(true)
	b.resetTouchState()
	b.lastEnterSerial = 0
	b.lastButtonSerial = 0
	b.lastPressSerial = 0
	b.lastPressButtonMask = 0
	b.lastInputSerial = 0
	b.lastUserEventSerial = 0
	b.lastUserEventKind = userEventNone
	b.clearIMEComposition(b.textInputFocus, true, true)
	b.imeSync.invalidate()
	b.textInputFocus = nil
	if b.ime != nil {
		b.ime.UnbindSeat()
	}
	if b.clip != nil {
		b.clip.onSeatRemoved()
	}
	if b.dataDev != nil {
		b.dataDev.UnbindSeat()
	}
	if b.clip != nil {
		b.clip.releaseOwned()
	}
}
