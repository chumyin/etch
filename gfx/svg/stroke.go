package svg

import (
	"math"

)

// LineCap selects how open stroke endpoints are terminated.
type LineCap uint8

const (
	CapButt LineCap = iota
	CapRound
	CapSquare
)

// LineJoin selects how stroke polyline corners are joined.
type LineJoin uint8

const (
	JoinMiter LineJoin = iota
	JoinRound
	JoinBevel
)

// StrokeStyle configures SVG stroke geometry expansion.
type StrokeStyle struct {
	Width      float32
	MiterLimit float32
	Cap        LineCap
	Join       LineJoin
	DashArray  []float32
	DashOffset float32
}

// NeedsStrokeExpansion reports whether st requires compile-time stroke-to-fill
// expansion instead of L0's native analytical distance-field round stroke.
func NeedsStrokeExpansion(st StrokeStyle) bool {
	if st.Width <= 0 {
		return false
	}
	if len(normalizeDashArray(st.DashArray)) > 0 {
		return true
	}
	return st.Cap != CapRound || st.Join != JoinRound
}


type vec2 struct {
	x, y float64
}

func (a vec2) add(b vec2) vec2 { return vec2{a.x + b.x, a.y + b.y} }
func (a vec2) sub(b vec2) vec2 { return vec2{a.x - b.x, a.y - b.y} }
func (a vec2) mul(s float64) vec2 {
	return vec2{a.x * s, a.y * s}
}
func (a vec2) dot(b vec2) float64   { return a.x*b.x + a.y*b.y }
func (a vec2) cross(b vec2) float64 { return a.x*b.y - a.y*b.x }
func (a vec2) len() float64         { return math.Hypot(a.x, a.y) }

type flatSubpath struct {
	pts        []vec2
	closed     bool
	degenerate bool
}


func flattenQuad(p0, p1, p2 vec2, tol float64, depth int, emit func(vec2)) {
	d := pointLineDist(p1, p0, p2)
	if d <= tol || depth >= 10 {
		emit(p2)
		return
	}
	m01 := p0.add(p1).mul(0.5)
	m12 := p1.add(p2).mul(0.5)
	m := m01.add(m12).mul(0.5)
	flattenQuad(p0, m01, m, tol, depth+1, emit)
	flattenQuad(m, m12, p2, tol, depth+1, emit)
}

func flattenCubic(p0, p1, p2, p3 vec2, tol float64, depth int, emit func(vec2)) {
	d1 := pointLineDist(p1, p0, p3)
	d2 := pointLineDist(p2, p0, p3)
	if max(d1, d2) <= tol || depth >= 10 {
		emit(p3)
		return
	}
	m01 := p0.add(p1).mul(0.5)
	m12 := p1.add(p2).mul(0.5)
	m23 := p2.add(p3).mul(0.5)
	m012 := m01.add(m12).mul(0.5)
	m123 := m12.add(m23).mul(0.5)
	m := m012.add(m123).mul(0.5)
	flattenCubic(p0, m01, m012, m, tol, depth+1, emit)
	flattenCubic(m, m123, m23, p3, tol, depth+1, emit)
}

func pointLineDist(p, a, b vec2) float64 {
	ab := b.sub(a)
	l := ab.len()
	if l < 1e-9 {
		return p.sub(a).len()
	}
	return math.Abs(p.sub(a).cross(ab)) / l
}

func normalizeDashArray(in []float32) []float64 {
	if len(in) == 0 {
		return nil
	}
	var total float64
	out := make([]float64, 0, len(in)*2)
	for _, v := range in {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
			return nil
		}
		out = append(out, float64(v))
		total += float64(v)
	}
	if total <= 0 {
		return nil
	}
	if len(out)%2 == 1 {
		out = append(out, out...)
	}
	return out
}

func applyDashing(subs []flatSubpath, dashes []float64, offset float64) []flatSubpath {
	var period float64
	for _, d := range dashes {
		period += d
	}
	if period <= 0 {
		return subs
	}
	off := math.Mod(offset, period)
	if off < 0 {
		off += period
	}

	var out []flatSubpath
	for _, sub := range subs {
		if len(sub.pts) < 2 {
			continue
		}
		idx := 0
		rem := dashes[0]
		t := off
		for t > 0 {
			if t < rem {
				rem -= t
				t = 0
				break
			}
			t -= rem
			idx = (idx + 1) % len(dashes)
			rem = dashes[idx]
		}
		drawing := idx%2 == 0
		firstStartedAtOrigin := drawing

		segCount := len(sub.pts) - 1
		if sub.closed {
			segCount = len(sub.pts)
		}

		var subDashes []flatSubpath
		var cur flatSubpath
		advanceDash := func(pos vec2) {
			if drawing && len(cur.pts) > 0 {
				if len(cur.pts) == 1 {
					cur.degenerate = true
				}
				subDashes = append(subDashes, cur)
				cur = flatSubpath{}
			}
			idx = (idx + 1) % len(dashes)
			rem = dashes[idx]
			drawing = idx%2 == 0
			if drawing {
				cur.pts = []vec2{pos}
			}
		}

		if drawing {
			cur.pts = []vec2{sub.pts[0]}
		}

		for si := range segCount {
			a := sub.pts[si]
			b := sub.pts[(si+1)%len(sub.pts)]
			segLen := b.sub(a).len()
			if segLen < 1e-9 {
				continue
			}
			dir := b.sub(a).mul(1.0 / segLen)
			prog := 0.0
			for prog < segLen-1e-9 {
				if rem <= 1e-9 {
					pos := a.add(dir.mul(prog))
					if drawing && len(cur.pts) == 0 {
						cur.pts = []vec2{pos}
					}
					advanceDash(pos)
					continue
				}
				avail := segLen - prog
				step := min(rem, avail)
				prog += step
				rem -= step
				pos := a.add(dir.mul(prog))
				if drawing {
					if len(cur.pts) == 0 {
						cur.pts = append(cur.pts, a.add(dir.mul(prog-step)))
					}
					if pos.sub(cur.pts[len(cur.pts)-1]).len() >= 1e-6 || len(cur.pts) == 1 {
						cur.pts = append(cur.pts, pos)
					}
				}
				if rem <= 1e-9 && prog < segLen-1e-9 {
					advanceDash(pos)
				}
			}
		}
		if drawing && len(cur.pts) > 0 {
			if sub.closed && firstStartedAtOrigin {
				if len(subDashes) == 0 {
					if len(cur.pts) > 1 && cur.pts[len(cur.pts)-1].sub(cur.pts[0]).len() < 1e-6 {
						cur.pts = cur.pts[:len(cur.pts)-1]
					}
					cur.closed = true
					subDashes = append(subDashes, cur)
				} else if len(subDashes[0].pts) > 1 {
					// Seamlessly merge trailing dash across vertex 0 onto subDashes[0] so
					// closed dashed shapes get an interior join instead of split caps.
					cur.pts = append(cur.pts, subDashes[0].pts[1:]...)
					subDashes[0] = cur
				} else {
					subDashes = append(subDashes, cur)
				}
			} else {
				if len(cur.pts) == 1 {
					cur.degenerate = true
				}
				subDashes = append(subDashes, cur)
			}
		}
		out = append(out, subDashes...)
	}
	return out
}

