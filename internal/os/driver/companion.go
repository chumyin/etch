package driver

// DefaultCompanionGap is the default separation in DIPs between a parent
// window and its attached companion panel when no explicit gap is specified.
const DefaultCompanionGap = 2

// CompanionEdge identifies the outer boundary of a parent window where an
// attached companion panel is placed.
type CompanionEdge uint8

const (
	CompanionRight CompanionEdge = iota
	CompanionLeft
	CompanionBottom
	CompanionTop
)

// Opposite returns the opposite boundary edge used when flipping on viewport overflow.
func (e CompanionEdge) Opposite() CompanionEdge {
	switch e {
	case CompanionRight:
		return CompanionLeft
	case CompanionLeft:
		return CompanionRight
	case CompanionBottom:
		return CompanionTop
	case CompanionTop:
		return CompanionBottom
	default:
		return CompanionLeft
	}
}

// String returns the canonical lowercase edge name.
func (e CompanionEdge) String() string {
	switch e {
	case CompanionRight:
		return "right"
	case CompanionLeft:
		return "left"
	case CompanionBottom:
		return "bottom"
	case CompanionTop:
		return "top"
	default:
		return "right"
	}
}

// PlaceCompanion computes the screen rectangle for an external companion panel
// flush against edge of parentBounds separated by gap DIPs within workArea.
// If size.Height <= 0 (Left/Right) or size.Width <= 0 (Bottom/Top), the
// orthogonal parent dimension is matched automatically. When workArea is
// non-empty and the requested edge overflows while the opposite side offers
// more room (or fits), the placement flips cleanly and clamps inside workArea.
func PlaceCompanion(parentBounds Rect, edge CompanionEdge, size Size, gap int, workArea Rect) (bounds Rect, actualEdge CompanionEdge) {
	if gap < 0 {
		gap = 0
	}
	w, h := size.Width, size.Height
	switch edge {
	case CompanionRight, CompanionLeft:
		if w <= 0 {
			w = parentBounds.Width
		}
		if h <= 0 {
			h = parentBounds.Height
		}
	default:
		if w <= 0 {
			w = parentBounds.Width
		}
		if h <= 0 {
			h = parentBounds.Height
		}
	}

	posFor := func(e CompanionEdge) (x, y int) {
		switch e {
		case CompanionLeft:
			return parentBounds.X - gap - w, parentBounds.Y
		case CompanionBottom:
			return parentBounds.X, parentBounds.Y + parentBounds.Height + gap
		case CompanionTop:
			return parentBounds.X, parentBounds.Y - gap - h
		default: // CompanionRight
			return parentBounds.X + parentBounds.Width + gap, parentBounds.Y
		}
	}

	actualEdge = edge
	x, y := posFor(actualEdge)

	if workArea.Width > 0 && workArea.Height > 0 {
		workR := workArea.X + workArea.Width
		workB := workArea.Y + workArea.Height
		switch actualEdge {
		case CompanionRight:
			availRight := workR - (parentBounds.X + parentBounds.Width + gap)
			availLeft := (parentBounds.X - gap) - workArea.X
			if availRight < w && availLeft > availRight {
				actualEdge = CompanionLeft
				x, y = posFor(actualEdge)
			}
		case CompanionLeft:
			availLeft := (parentBounds.X - gap) - workArea.X
			availRight := workR - (parentBounds.X + parentBounds.Width + gap)
			if availLeft < w && availRight > availLeft {
				actualEdge = CompanionRight
				x, y = posFor(actualEdge)
			}
		case CompanionBottom:
			availBottom := workB - (parentBounds.Y + parentBounds.Height + gap)
			availTop := (parentBounds.Y - gap) - workArea.Y
			if availBottom < h && availTop > availBottom {
				actualEdge = CompanionTop
				x, y = posFor(actualEdge)
			}
		case CompanionTop:
			availTop := (parentBounds.Y - gap) - workArea.Y
			availBottom := workB - (parentBounds.Y + parentBounds.Height + gap)
			if availTop < h && availBottom > availTop {
				actualEdge = CompanionBottom
				x, y = posFor(actualEdge)
			}
		}

		if w > workArea.Width {
			w = workArea.Width
		}
		if h > workArea.Height {
			h = workArea.Height
		}
		if x+w > workR {
			x = workR - w
		}
		if x < workArea.X {
			x = workArea.X
		}
		if y+h > workB {
			y = workB - h
		}
		if y < workArea.Y {
			y = workArea.Y
		}
	}

	return Rect{X: x, Y: y, Width: w, Height: h}, actualEdge
}
