package driver

// FitWindow returns a restored window's rectangle r fitted to the work
// area of its display, as AppKit constrains a window's frame to its
// screen. Its top edge is inside the work area, so that the title bar is
// not under the menu bar or above the screen, and at least minW × minH of
// it shows there; a window left partly off a side of the display stays
// where it was. One wider or taller than the work area takes all of it
// that way, so that none of its edges is out of reach.
func FitWindow(r, work Rect, minW, minH int) Rect {
	if r.Width > work.Width {
		r.X, r.Width = work.X, work.Width
	}
	if r.Height > work.Height {
		r.Y, r.Height = work.Y, work.Height
	}
	minW, minH = min(minW, r.Width), min(minH, r.Height)
	r.X = max(work.X+minW-r.Width, min(r.X, work.X+work.Width-minW))
	r.Y = max(work.Y, min(r.Y, work.Y+work.Height-minH))
	return r
}

// ClampWindowSize clamps a window's width and height to [minS, maxS].
// Zero or negative bounds in minS or maxS mean unconstrained; if minS
// exceeds maxS on an axis, minS takes precedence.
func ClampWindowSize(w, h int, minS, maxS Size) (int, int) {
	if maxS.Width > 0 && w > maxS.Width {
		w = maxS.Width
	}
	if maxS.Height > 0 && h > maxS.Height {
		h = maxS.Height
	}
	if minS.Width > 0 && w < minS.Width {
		w = minS.Width
	}
	if minS.Height > 0 && h < minS.Height {
		h = minS.Height
	}
	return w, h
}
