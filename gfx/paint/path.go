package paint

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
)

// PathOp identifies one geometric segment command inside a vector path.
type PathOp uint8

const (
	PathMove PathOp = iota
	PathLine
	PathQuad
	PathCubic
	PathClose
)

// FillRule controls interior classification for filled vector paths.
type FillRule uint8

const (
	FillEvenOdd FillRule = iota
	FillNonZero
)

// PathCmd represents one vector drawing step in logical DIP coordinates.
type PathCmd struct {
	Op     PathOp
	X0, Y0 float32
	X1, Y1 float32
	X2, Y2 float32
}

// PathBuilder constructs compact PathCmd slices cleanly with slice reuse.
type PathBuilder struct {
	cmds []PathCmd
}

// Reset empties the builder while retaining its backing array capacity.
func (p *PathBuilder) Reset() { p.cmds = p.cmds[:0] }

// Len returns the number of commands currently buffered.
func (p *PathBuilder) Len() int { return len(p.cmds) }

// Commands returns the buffered PathCmd slice (borrowed until next mutating call).
func (p *PathBuilder) Commands() []PathCmd { return p.cmds }

// MoveTo begins a new subpath at (x, y).
func (p *PathBuilder) MoveTo(x, y float32) {
	p.cmds = append(p.cmds, PathCmd{Op: PathMove, X0: x, Y0: y})
}

// LineTo appends a straight line segment to (x, y).
func (p *PathBuilder) LineTo(x, y float32) {
	p.cmds = append(p.cmds, PathCmd{Op: PathLine, X0: x, Y0: y})
}

// QuadTo appends a quadratic Bezier segment with control point (cx, cy) to (x, y).
func (p *PathBuilder) QuadTo(cx, cy, x, y float32) {
	p.cmds = append(p.cmds, PathCmd{Op: PathQuad, X0: cx, Y0: cy, X1: x, Y1: y})
}

// CubicTo appends a cubic Bezier segment with control points (c1x, c1y), (c2x, c2y) to (x, y).
func (p *PathBuilder) CubicTo(c1x, c1y, c2x, c2y, x, y float32) {
	p.cmds = append(p.cmds, PathCmd{Op: PathCubic, X0: c1x, Y0: c1y, X1: c2x, Y1: c2y, X2: x, Y2: y})
}

// Close closes the current subpath.
func (p *PathBuilder) Close() {
	p.cmds = append(p.cmds, PathCmd{Op: PathClose})
}

// Rect appends a clockwise closed rectangle subpath.
func (p *PathBuilder) Rect(x, y, w, h float32) {
	if w <= 0 || h <= 0 {
		return
	}
	p.MoveTo(x, y)
	p.LineTo(x+w, y)
	p.LineTo(x+w, y+h)
	p.LineTo(x, y+h)
	p.Close()
}

// RoundedRect appends a clockwise closed rounded-rectangle subpath using
// per-corner radii [TL, TR, BR, BL] approximated by cubic Bezier quarter-arcs.
func (p *PathBuilder) RoundedRect(x, y, w, h float32, radii [4]float32) {
	if w <= 0 || h <= 0 {
		return
	}
	maxR := min(w, h) * 0.5
	tl := clampRadius(radii[0], maxR)
	tr := clampRadius(radii[1], maxR)
	br := clampRadius(radii[2], maxR)
	bl := clampRadius(radii[3], maxR)
	if tl == 0 && tr == 0 && br == 0 && bl == 0 {
		p.Rect(x, y, w, h)
		return
	}
	const k = float32(0.5522847498) // 4*(sqrt(2)-1)/3
	x1, y1 := x+w, y+h
	p.MoveTo(x+tl, y)
	p.LineTo(x1-tr, y)
	if tr > 0 {
		kt := tr * k
		p.CubicTo(x1-tr+kt, y, x1, y+tr-kt, x1, y+tr)
	}
	p.LineTo(x1, y1-br)
	if br > 0 {
		kb := br * k
		p.CubicTo(x1, y1-br+kb, x1-br+kb, y1, x1-br, y1)
	}
	p.LineTo(x+bl, y1)
	if bl > 0 {
		kb := bl * k
		p.CubicTo(x+bl-kb, y1, x, y1-bl+kb, x, y1-bl)
	}
	p.LineTo(x, y+tl)
	if tl > 0 {
		kt := tl * k
		p.CubicTo(x, y+tl-kt, x+tl-kt, y, x+tl, y)
	}
	p.Close()
}

// Circle appends a closed circle centered at (cx, cy) with radius r.
func (p *PathBuilder) Circle(cx, cy, r float32) {
	if r <= 0 {
		return
	}
	p.Ellipse(cx, cy, r, r)
}

// Ellipse appends a closed axis-aligned ellipse centered at (cx, cy).
func (p *PathBuilder) Ellipse(cx, cy, rx, ry float32) {
	if rx <= 0 || ry <= 0 {
		return
	}
	const k = float32(0.5522847498)
	kx, ky := rx*k, ry*k
	p.MoveTo(cx, cy-ry)
	p.CubicTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	p.CubicTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	p.CubicTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	p.CubicTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	p.Close()
}

// AppendGlyphSegs converts text.PathSeg curves (origin-relative, Y-up DIPs)
// into Y-down PathCmds placed at glyph origin (ox, baselineY).
func AppendGlyphSegs(dst []PathCmd, segs []text.PathSeg, ox, baselineY float32) []PathCmd {
	for i := range segs {
		s := segs[i]
		switch s.Op {
		case text.PathMove:
			dst = append(dst, PathCmd{
				Op: PathMove,
				X0: ox + s.Pts[0][0],
				Y0: baselineY - s.Pts[0][1],
			})
		case text.PathLine:
			dst = append(dst, PathCmd{
				Op: PathLine,
				X0: ox + s.Pts[0][0],
				Y0: baselineY - s.Pts[0][1],
			})
		case text.PathQuad:
			dst = append(dst, PathCmd{
				Op: PathQuad,
				X0: ox + s.Pts[0][0],
				Y0: baselineY - s.Pts[0][1],
				X1: ox + s.Pts[1][0],
				Y1: baselineY - s.Pts[1][1],
			})
		case text.PathCubic:
			dst = append(dst, PathCmd{
				Op: PathCubic,
				X0: ox + s.Pts[0][0],
				Y0: baselineY - s.Pts[0][1],
				X1: ox + s.Pts[1][0],
				Y1: baselineY - s.Pts[1][1],
				X2: ox + s.Pts[2][0],
				Y2: baselineY - s.Pts[2][1],
			})
		case text.PathClose:
			dst = append(dst, PathCmd{Op: PathClose})
		}
	}
	return dst
}

func clampRadius(r, maxR float32) float32 {
	if r <= 0 || maxR <= 0 {
		return 0
	}
	return min(r, maxR)
}

// HashPathCmds computes a stable, non-zero FNV-1a + splitmix64 content hash
// over cmds (returns 0 only when cmds is empty).
func HashPathCmds(cmds []PathCmd) uint64 {
	if len(cmds) == 0 {
		return 0
	}
	h := uint64(14695981039346656037) ^ (uint64(len(cmds)) * 0x9e3779b97f4a7c15)
	for i := range cmds {
		c := cmds[i]
		h = (h ^ uint64(c.Op)) * 1099511628211
		h = (h ^ uint64(math.Float32bits(c.X0))) * 1099511628211
		h = (h ^ uint64(math.Float32bits(c.Y0))) * 1099511628211
		h = (h ^ uint64(math.Float32bits(c.X1))) * 1099511628211
		h = (h ^ uint64(math.Float32bits(c.Y1))) * 1099511628211
		h = (h ^ uint64(math.Float32bits(c.X2))) * 1099511628211
		h = (h ^ uint64(math.Float32bits(c.Y2))) * 1099511628211
	}
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	if h == 0 {
		h = 1
	}
	return h
}

// PathBounds returns the axis-aligned control-point bounding box of cmds.
func PathBounds(cmds []PathCmd) geom.RectF {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i := range cmds {
		c := cmds[i]
		switch c.Op {
		case PathMove, PathLine:
			minX, maxX = min(minX, float64(c.X0)), max(maxX, float64(c.X0))
			minY, maxY = min(minY, float64(c.Y0)), max(maxY, float64(c.Y0))
		case PathQuad:
			minX, maxX = min(minX, min(float64(c.X0), float64(c.X1))), max(maxX, max(float64(c.X0), float64(c.X1)))
			minY, maxY = min(minY, min(float64(c.Y0), float64(c.Y1))), max(maxY, max(float64(c.Y0), float64(c.Y1)))
		case PathCubic:
			minX, maxX = min(minX, min(float64(c.X0), min(float64(c.X1), float64(c.X2)))), max(maxX, max(float64(c.X0), max(float64(c.X1), float64(c.X2))))
			minY, maxY = min(minY, min(float64(c.Y0), min(float64(c.Y1), float64(c.Y2)))), max(maxY, max(float64(c.Y0), max(float64(c.Y1), float64(c.Y2))))
		}
	}
	if minX > maxX || minY > maxY {
		return geom.RectF{}
	}
	return geom.RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

// Path is an immutable compiled vector path carrying a precomputed content hash
// and control-point bounding box for zero-hashing steady-state GPU curve lookups.
type Path struct {
	cmds   []PathCmd
	hash   uint64
	bounds geom.RectF
}

// NewPath copies cmds and constructs a pre-hashed immutable Path.
func NewPath(cmds []PathCmd) Path {
	if len(cmds) == 0 {
		return Path{}
	}
	cp := make([]PathCmd, len(cmds))
	copy(cp, cmds)
	return WrapPath(cp)
}

// WrapPath constructs a pre-hashed Path wrapping an immutable caller-owned slice
// with zero heap allocations.
func WrapPath(cmds []PathCmd) Path {
	if len(cmds) == 0 {
		return Path{}
	}
	return Path{
		cmds:   cmds,
		hash:   HashPathCmds(cmds),
		bounds: PathBounds(cmds),
	}
}

// Cmds returns the underlying path commands.
func (p Path) Cmds() []PathCmd { return p.cmds }

// Hash returns the precomputed content hash of p.
func (p Path) Hash() uint64 { return p.hash }

// Bounds returns the precomputed control-point bounding box of p.
func (p Path) Bounds() geom.RectF { return p.bounds }

// Empty reports whether p contains no commands.
func (p Path) Empty() bool { return len(p.cmds) == 0 }
