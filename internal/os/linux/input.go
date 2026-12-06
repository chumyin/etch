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
