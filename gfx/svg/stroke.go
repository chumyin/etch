package svg

import (
	"math"

	"github.com/ekesti/etch/gfx/paint"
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

// ExpandStroke expands a stroked vector path (with caps, joins, miter limit,
// and dash pattern) into closed subpaths suitable for paint.FillNonZero.
func ExpandStroke(cmds []paint.PathCmd, st StrokeStyle) []paint.PathCmd {
	if st.Width <= 0 || len(cmds) == 0 {
		return nil
	}
	miterLimit := float64(st.MiterLimit)
	if miterLimit <= 0 {
		miterLimit = 4
	}
	hw := float64(st.Width) * 0.5
	tol := max(0.05, float64(st.Width)*0.015)

	subs := flattenPath(cmds, tol)
	if len(subs) == 0 {
		return nil
	}
	if dashes := normalizeDashArray(st.DashArray); len(dashes) > 0 {
		subs = applyDashing(subs, dashes, float64(st.DashOffset))
		if len(subs) == 0 {
			return nil
		}
	}

	var pb paint.PathBuilder
	for i := range subs {
		expandSubpath(&pb, subs[i], hw, miterLimit, st.Cap, st.Join)
	}
	outCmds := pb.Commands()
	if len(outCmds) == 0 {
		return nil
	}
	return outCmds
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

func flattenPath(cmds []paint.PathCmd, tol float64) []flatSubpath {
	var out []flatSubpath
	var cur flatSubpath
	var curPt, startPt vec2
	hasCur := false

	flush := func() {
		if len(cur.pts) == 0 {
			return
		}
		if cur.closed && len(cur.pts) > 1 && cur.pts[len(cur.pts)-1].sub(cur.pts[0]).len() < 1e-6 {
			cur.pts = cur.pts[:len(cur.pts)-1]
		}
		if len(cur.pts) == 1 && !cur.degenerate {
			return
		}
		out = append(out, cur)
		cur = flatSubpath{}
	}

	pushPt := func(p vec2) {
		if len(cur.pts) == 0 {
			cur.pts = append(cur.pts, p)
			return
		}
		if p.sub(cur.pts[len(cur.pts)-1]).len() >= 1e-6 {
			cur.pts = append(cur.pts, p)
		} else {
			cur.degenerate = true
		}
	}

	for _, c := range cmds {
		switch c.Op {
		case paint.PathMove:
			flush()
			p := vec2{float64(c.X0), float64(c.Y0)}
			cur = flatSubpath{pts: []vec2{p}}
			curPt, startPt = p, p
			hasCur = true
		case paint.PathLine:
			if !hasCur {
				continue
			}
			p := vec2{float64(c.X0), float64(c.Y0)}
			pushPt(p)
			curPt = p
		case paint.PathQuad:
			if !hasCur {
				continue
			}
			p1 := vec2{float64(c.X0), float64(c.Y0)}
			p2 := vec2{float64(c.X1), float64(c.Y1)}
			flattenQuad(curPt, p1, p2, tol, 0, pushPt)
			curPt = p2
		case paint.PathCubic:
			if !hasCur {
				continue
			}
			p1 := vec2{float64(c.X0), float64(c.Y0)}
			p2 := vec2{float64(c.X1), float64(c.Y1)}
			p3 := vec2{float64(c.X2), float64(c.Y2)}
			flattenCubic(curPt, p1, p2, p3, tol, 0, pushPt)
			curPt = p3
		case paint.PathClose:
			if !hasCur {
				continue
			}
			if len(cur.pts) == 1 {
				cur.degenerate = true
			}
			cur.closed = true
			curPt = startPt
		}
	}
	flush()
	return out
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

func expandSubpath(pb *paint.PathBuilder, sub flatSubpath, hw, miterLimit float64, capStyle LineCap, joinStyle LineJoin) {
	if len(sub.pts) == 0 {
		return
	}
	if len(sub.pts) == 1 {
		emitDegenerateCap(pb, sub.pts[0], hw, capStyle)
		return
	}

	n := len(sub.pts)
	segCount := n - 1
	if sub.closed {
		segCount = n
	}

	type segInfo struct {
		a, b vec2
		dir  vec2
		norm vec2 // outward-left in Y-down: (dir.y, -dir.x)
	}
	segs := make([]segInfo, 0, segCount)
	for i := range segCount {
		a := sub.pts[i]
		b := sub.pts[(i+1)%n]
		d := b.sub(a)
		l := d.len()
		if l < 1e-9 {
			continue
		}
		dir := d.mul(1.0 / l)
		norm := vec2{dir.y, -dir.x}
		segs = append(segs, segInfo{a: a, b: b, dir: dir, norm: norm})
	}
	if len(segs) == 0 {
		emitDegenerateCap(pb, sub.pts[0], hw, capStyle)
		return
	}

	// Emit one clockwise quad per straight segment.
	for _, sg := range segs {
		l0 := sg.a.add(sg.norm.mul(hw))
		l1 := sg.b.add(sg.norm.mul(hw))
		r1 := sg.b.sub(sg.norm.mul(hw))
		r0 := sg.a.sub(sg.norm.mul(hw))
		emitQuadCCWNormalized(pb, l0, l1, r1, r0)
	}

	// Emit joins at interior corners (and closing corner when closed).
	joinCount := len(segs) - 1
	if sub.closed && len(segs) > 1 {
		joinCount = len(segs)
	}
	for i := range joinCount {
		s0 := segs[i]
		s1 := segs[(i+1)%len(segs)]
		emitJoin(pb, s0.b, s0.dir, s1.dir, s0.norm, s1.norm, hw, miterLimit, joinStyle)
	}

	// Emit caps at start and end of open subpaths.
	if !sub.closed {
		first := segs[0]
		last := segs[len(segs)-1]
		emitCap(pb, first.a, first.dir.mul(-1), first.norm.mul(-1), hw, capStyle)
		emitCap(pb, last.b, last.dir, last.norm, hw, capStyle)
	}
}

func emitDegenerateCap(pb *paint.PathBuilder, p vec2, hw float64, capStyle LineCap) {
	switch capStyle {
	case CapSquare:
		pb.Rect(float32(p.x-hw), float32(p.y-hw), float32(2*hw), float32(2*hw))
	case CapRound:
		pb.Circle(float32(p.x), float32(p.y), float32(hw))
	}
}

func emitCap(pb *paint.PathBuilder, p, outDir, sideNorm vec2, hw float64, capStyle LineCap) {
	switch capStyle {
	case CapButt:
		return
	case CapSquare:
		p0 := p.add(sideNorm.mul(hw))
		p1 := p0.add(outDir.mul(hw))
		p3 := p.sub(sideNorm.mul(hw))
		p2 := p3.add(outDir.mul(hw))
		emitQuadCCWNormalized(pb, p0, p1, p2, p3)
	case CapRound:
		const k = 0.5522847498
		a := p.add(sideNorm.mul(hw))
		m := p.add(outDir.mul(hw))
		b := p.sub(sideNorm.mul(hw))
		c1 := a.add(outDir.mul(hw * k))
		c2 := m.add(sideNorm.mul(hw * k))
		c3 := m.sub(sideNorm.mul(hw * k))
		c4 := b.add(outDir.mul(hw * k))
		pb.MoveTo(float32(p.x), float32(p.y))
		pb.LineTo(float32(a.x), float32(a.y))
		pb.CubicTo(float32(c1.x), float32(c1.y), float32(c2.x), float32(c2.y), float32(m.x), float32(m.y))
		pb.CubicTo(float32(c3.x), float32(c3.y), float32(c4.x), float32(c4.y), float32(b.x), float32(b.y))
		pb.Close()
	}
}

func emitJoin(pb *paint.PathBuilder, pivot, u0, u1, n0, n1 vec2, hw, miterLimit float64, joinStyle LineJoin) {
	cross := u0.cross(u1)
	if math.Abs(cross) < 1e-6 && u0.dot(u1) > 0 {
		return // collinear forward
	}

	// Select outer normals nA (incoming) and nB (outgoing) on the outside of the bend,
	// ordering wedge vertices clockwise in Y-down so FillNonZero never cancels subpixels.
	var nA, nB vec2
	var p1, p2 vec2
	if cross >= 0 {
		nA, nB = n0, n1
		p1 = pivot.add(nA.mul(hw))
		p2 = pivot.add(nB.mul(hw))
	} else {
		nA, nB = n1.mul(-1), n0.mul(-1)
		p1 = pivot.add(nA.mul(hw))
		p2 = pivot.add(nB.mul(hw))
	}

	switch joinStyle {
	case JoinBevel:
		emitTri(pb, pivot, p1, p2)
	case JoinRound:
		theta := math.Acos(min(max(nA.dot(nB), -1.0), 1.0))
		if theta < 1e-4 {
			return
		}
		pb.MoveTo(float32(pivot.x), float32(pivot.y))
		pb.LineTo(float32(p1.x), float32(p1.y))
		appendArcCubics(pb, pivot, nA, nB, hw, true)
		pb.Close()
	case JoinMiter:
		sinHalf := math.Sqrt(max(0, 0.5*(1.0+u0.dot(u1))))
		if sinHalf < 1e-6 || (1.0/sinHalf) > miterLimit {
			emitTri(pb, pivot, p1, p2)
			return
		}
		sum := nA.add(nB)
		denom := sum.dot(nA)
		if math.Abs(denom) < 1e-9 {
			emitTri(pb, pivot, p1, p2)
			return
		}
		apex := pivot.add(sum.mul(hw / denom))
		emitQuadCCWNormalized(pb, pivot, p1, apex, p2)
	}
}

func appendArcCubics(pb *paint.PathBuilder, center, nA, nB vec2, r float64, cw bool) {
	a0 := math.Atan2(nA.y, nA.x)
	a1 := math.Atan2(nB.y, nB.x)
	da := a1 - a0
	if cw {
		for da < 0 {
			da += 2 * math.Pi
		}
		for da > 2*math.Pi {
			da -= 2 * math.Pi
		}
	} else {
		for da > 0 {
			da -= 2 * math.Pi
		}
		for da < -2*math.Pi {
			da += 2 * math.Pi
		}
	}
	if math.Abs(da) < 1e-4 {
		pEnd := center.add(nB.mul(r))
		pb.LineTo(float32(pEnd.x), float32(pEnd.y))
		return
	}
	segs := int(math.Ceil(math.Abs(da) / (math.Pi * 0.5)))
	if segs < 1 {
		segs = 1
	}
	step := da / float64(segs)
	alpha := (4.0 / 3.0) * math.Tan(step*0.25)
	for i := range segs {
		t1 := a0 + float64(i)*step
		t2 := t1 + step
		s1, c1 := math.Sincos(t1)
		s2, c2 := math.Sincos(t2)
		cp1 := vec2{center.x + r*(c1-alpha*s1), center.y + r*(s1+alpha*c1)}
		cp2 := vec2{center.x + r*(c2+alpha*s2), center.y + r*(s2-alpha*c2)}
		end := center.add(nB.mul(r))
		if i < segs-1 {
			end = vec2{center.x + r*c2, center.y + r*s2}
		}
		pb.CubicTo(float32(cp1.x), float32(cp1.y), float32(cp2.x), float32(cp2.y), float32(end.x), float32(end.y))
	}
}

func emitTri(pb *paint.PathBuilder, a, b, c vec2) {
	if math.Abs(b.sub(a).cross(c.sub(a))) < 1e-6 {
		return
	}
	pb.MoveTo(float32(a.x), float32(a.y))
	pb.LineTo(float32(b.x), float32(b.y))
	pb.LineTo(float32(c.x), float32(c.y))
	pb.Close()
}

func emitQuadCCWNormalized(pb *paint.PathBuilder, a, b, c, d vec2) {
	pb.MoveTo(float32(a.x), float32(a.y))
	pb.LineTo(float32(b.x), float32(b.y))
	pb.LineTo(float32(c.x), float32(c.y))
	pb.LineTo(float32(d.x), float32(d.y))
	pb.Close()
}
