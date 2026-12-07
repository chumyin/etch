package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
)

// Responsive emits an in-flow Fill Box observed via OnLayout and wraps fn in an
// isolated Scope that rebuilds only when measured width or height changes by >= 0.5 DIPs.
func Responsive(c *Ctx, fn func(c *Ctx, w, h float32)) Handle {
	box := Box(c).Fill()
	if box.id == 0 {
		return box
	}
	st := UseState(c, Size2D{})
	box.OnLayout(func(bounds, _ geom.RectF) {
		w, h := float32(bounds.W), float32(bounds.H)
		prev := st.Peek()
		if w <= 0 && h <= 0 && (prev.W > 0 || prev.H > 0) {
			return
		}
		if math.Abs(float64(w)-float64(prev.W)) >= 0.5 || math.Abs(float64(h)-float64(prev.H)) >= 0.5 {
			st.Set(Size2D{W: w, H: h})
		}
	})
	box.Body(func() {
		Scope(c, func(c *Ctx) {
			sz := st.Get(c)
			if fn != nil {
				fn(c, sz.W, sz.H)
			}
		})
	})
	return box
}
