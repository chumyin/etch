package motion

import (
	"github.com/ekesti/etch/sys/input"
	"math"
)

// ScrollSpec configures 1:1 tracking, rubber-band bounce, discrete wheel smoothing,
// and optional snap points for one axis of a scrollable container.
type ScrollSpec struct {
	MinOffset       float32
	MaxOffset       float32
	ViewportSize    float32
	Friction        float64 // exponential target-approach rate for discrete wheel (per second, default 12.0)
	BounceStiffness float64 // overscroll/snap return spring stiffness (default 280)
	BounceDamping   float64 // overscroll/snap return spring damping (default 34)
	SnapInterval    float32
	SnapPoints      []float32
}

func resolveScrollSpec(s ScrollSpec) ScrollSpec {
	s.MinOffset = sanitizeFloat32(s.MinOffset)
	s.MaxOffset = sanitizeFloat32(s.MaxOffset)
	if s.MaxOffset < s.MinOffset {
		s.MaxOffset = s.MinOffset
	}
	s.ViewportSize = sanitizeFloat32(s.ViewportSize)
	if !(s.ViewportSize > 0) {
		s.ViewportSize = 400
	}
	s.Friction = sanitizeFloat64(s.Friction)
	if !(s.Friction > 0) {
		s.Friction = 12.0
	}
	s.BounceStiffness = sanitizeFloat64(s.BounceStiffness)
	if !(s.BounceStiffness > 0) {
		s.BounceStiffness = 280
	}
	s.BounceDamping = sanitizeFloat64(s.BounceDamping)
	if !(s.BounceDamping > 0) {
		s.BounceDamping = 34
	}
	s.SnapInterval = sanitizeFloat32(s.SnapInterval)
	if !(s.SnapInterval > 0) {
		s.SnapInterval = 0
	}
	return s
}


const rubberBandCoeff = 0.55

func overscrollLimit(dim float64) float64 {
	if !(dim > 0) {
		return 32
	}
	limit := min(dim*0.30, 180.0)
	if limit < 32.0 {
		limit = 32.0
	}
	return limit
}

func rubberBandOverscroll(over, limit float64) float64 {
	if !(over > 0) || !(limit > 0) {
		return 0
	}
	x := over * rubberBandCoeff
	return (x * limit) / (limit + x)
}

func unRubberBandOverscroll(compressed, limit float64) float64 {
	if !(compressed > 0) || !(limit > 0) {
		return 0
	}
	rem := limit - compressed
	if rem <= 1e-6 {
		return limit * 1e6
	}
	return (compressed * limit) / (rubberBandCoeff * rem)
}

