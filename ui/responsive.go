package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
)

// SizeClass categorizes container width into responsive layout breakpoints.
type SizeClass uint8

const (
	SizeCompact  SizeClass = iota // width < 520 DIPs
	SizeMedium                    // 520 <= width < 880 DIPs
	SizeExpanded                  // width >= 880 DIPs
)

// ClassifyWidth maps width w (in DIPs) to its responsive SizeClass.
func ClassifyWidth(w float32) SizeClass {
	if w < 520 {
		return SizeCompact
	}
	if w < 880 {
		return SizeMedium
	}
	return SizeExpanded
}

type responsiveClassState struct {
	cls  SizeClass
	w, h float32
	init bool
}

// Responsive emits an in-flow Fill Box observed via OnLayout and wraps fn in an
// isolated Scope that rebuilds only when measured width or height changes by >= 0.5 DIPs.
func Responsive(c *Ctx, fn func(c *Ctx, w, h float32)) Handle {
	box := Box(c).Fill()
	if box.id == 0 {
		return box
	}
	st := Use(c.KeyU64(uint64(box.Key())), func() *State[Size2D] {
		return NewState(Size2D{})
	})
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

// ResponsiveClass emits an in-flow Fill Box observed via OnLayout and wraps fn in an
// isolated Scope that rebuilds only when initial layout resolves or ClassifyWidth(w) changes.
func ResponsiveClass(c *Ctx, fn func(c *Ctx, cls SizeClass, w, h float32)) Handle {
	box := Box(c).Fill()
	if box.id == 0 {
		return box
	}
	st := Use(c.KeyU64(uint64(box.Key())), func() *State[responsiveClassState] {
		return NewState(responsiveClassState{})
	})
	box.OnLayout(func(bounds, _ geom.RectF) {
		w, h := float32(bounds.W), float32(bounds.H)
		prev := st.Peek()
		if w <= 0 && h <= 0 && prev.init {
			return
		}
		cls := ClassifyWidth(w)
		if !prev.init || cls != prev.cls {
			st.Set(responsiveClassState{
				cls:  cls,
				w:    w,
				h:    h,
				init: true,
			})
		}
	})
	box.Body(func() {
		Scope(c, func(c *Ctx) {
			cur := st.Get(c)
			if fn != nil {
				fn(c, cur.cls, cur.w, cur.h)
			}
		})
	})
	return box
}
