// Package geom defines pure-Go 2D geometry primitives shared across Etch tiers.
package geom

// RectF is a rectangle in DIPs with fractional coordinates.
type RectF struct{ X, Y, W, H float64 }

// Contains reports whether the point is inside r.
func (r RectF) Contains(x, y float64) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}
