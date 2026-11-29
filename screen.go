package etch

import "math"

// Display describes a monitor.
type Display struct {
	ID    int64
	Label string
	// Bounds is the area of the display in screen coordinates.
	Bounds Rectangle
	// WorkArea excludes the menu bar, Dock and taskbars.
	WorkArea    Rectangle
	ScaleFactor float64
	Rotation    int
	Internal    bool
	Primary     bool
}

// ScreenModule queries displays.
type ScreenModule struct {
	onChanged listeners[func()]
}

// Screen describes the connected displays.
var Screen = &ScreenModule{}

// Displays returns all displays; the primary one comes first.
func (s *ScreenModule) Displays() []Display {
	needsApp("Screen.Displays")
	return onMainValue(func() []Display {
		var out []Display
		for _, d := range backend().Screen().Displays() {
			out = append(out, Display{
				ID:          d.ID,
				Label:       d.Label,
				Bounds:      Rectangle(d.Bounds),
				WorkArea:    Rectangle(d.WorkArea),
				ScaleFactor: d.ScaleFactor,
				Rotation:    d.Rotation,
				Internal:    d.Internal,
				Primary:     d.Primary,
			})
		}
		return out
	})
}

// PrimaryDisplay returns the display with the menu bar or taskbar.
func (s *ScreenModule) PrimaryDisplay() Display {
	needsApp("Screen.PrimaryDisplay")
	ds := s.Displays()
	for _, d := range ds {
		if d.Primary {
			return d
		}
	}
	if len(ds) > 0 {
		return ds[0]
	}
	return Display{}
}

// CursorScreenPoint returns the mouse position in screen coordinates.
func (s *ScreenModule) CursorScreenPoint() Point {
	needsApp("Screen.CursorScreenPoint")
	return onMainValue(func() Point { return Point(backend().Screen().CursorPoint()) })
}

// DisplayNearestPoint returns the display closest to p.
func (s *ScreenModule) DisplayNearestPoint(p Point) Display {
	needsApp("Screen.DisplayNearestPoint")
	best, bestDist := Display{}, math.Inf(1)
	for _, d := range s.Displays() {
		b := d.Bounds
		dx := math.Max(math.Max(float64(b.X-p.X), 0), float64(p.X-(b.X+b.Width)))
		dy := math.Max(math.Max(float64(b.Y-p.Y), 0), float64(p.Y-(b.Y+b.Height)))
		if dist := dx*dx + dy*dy; dist < bestDist {
			best, bestDist = d, dist
		}
	}
	return best
}

// DisplayMatching returns the display that overlaps r the most.
func (s *ScreenModule) DisplayMatching(r Rectangle) Display {
	needsApp("Screen.DisplayMatching")
	best, bestArea := Display{}, -1
	for _, d := range s.Displays() {
		b := d.Bounds
		w := min(b.X+b.Width, r.X+r.Width) - max(b.X, r.X)
		h := min(b.Y+b.Height, r.Y+r.Height) - max(b.Y, r.Y)
		area := max(w, 0) * max(h, 0)
		if area > bestArea {
			best, bestArea = d, area
		}
	}
	return best
}

// OnDisplaysChanged is called when displays are added, removed or change
// resolution.
func (s *ScreenModule) OnDisplaysChanged(fn func()) (off func()) { return s.onChanged.add(fn, false) }

func (s *ScreenModule) changed() { fire(&s.onChanged) }
