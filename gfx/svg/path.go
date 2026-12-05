// Package svg implements a pure-Go, zero-dependency SVG parser and compiler
// targeting Etch's vector paint pipeline (gfx/paint -> rt/canvas -> PrimCurve).
package svg

import (
	"fmt"
	"math"
	"strconv"

	"github.com/ekesti/etch/gfx/paint"
)

// ParsePath parses an SVG 1.1 path data string (d attribute) into Etch PathCmds.
//
// All standard SVG 1.1 path commands are supported: M/m, L/l, H/h, V/v, C/c,
// S/s, Q/q, T/t, A/a (converted to cubic Beziers via W3C SVG 1.1 F.6.5/F.6.6),
// and Z/z, including implicit repeated coordinate tuples, scientific notation,
// adjacent signs/decimals (such as "-1.5.5"), and compact arc flags ("01").
func ParsePath(d string) ([]paint.PathCmd, error) {
	p := svgParser{s: d}
	p.skipWSP()
	if p.pos >= len(p.s) {
		return nil, nil
	}

	var pb paint.PathBuilder
	var curX, curY float64
	var startX, startY float64
	var lastCX, lastCY float64
	var lastCmd byte
	hasStart := false

	for {
		p.skipWSP()
		if p.pos >= len(p.s) {
			break
		}
		cmd := p.s[p.pos]
		if !isSVGCommand(cmd) {
			return nil, fmt.Errorf("svg path: unexpected character %q at offset %d", cmd, p.pos)
		}
		p.pos++

		if !hasStart && cmd != 'M' && cmd != 'm' {
			return nil, fmt.Errorf("svg path: path must begin with M or m (got %q at offset %d)", cmd, p.pos-1)
		}

		switch cmd {
		case 'Z', 'z':
			pb.Close()
			curX, curY = startX, startY
			lastCmd = 'Z'
			p.skipWSP()
			if p.pos < len(p.s) && !isSVGCommand(p.s[p.pos]) {
				return nil, fmt.Errorf("svg path: unexpected token %q after %c at offset %d", p.s[p.pos], cmd, p.pos)
			}

		case 'M', 'm':
			rel := cmd == 'm'
			x, err := p.readFloat(false)
			if err != nil {
				return nil, err
			}
			y, err := p.readFloat(true)
			if err != nil {
				return nil, err
			}
			if rel && hasStart {
				x += curX
				y += curY
			}
			pb.MoveTo(float32(x), float32(y))
			curX, curY = x, y
			startX, startY = x, y
			hasStart = true
			lastCmd = 'M'

			for {
				more, err := p.moreNumbers()
				if err != nil {
					return nil, err
				}
				if !more {
					break
				}
				lx, err := p.readFloat(false)
				if err != nil {
					return nil, err
				}
				ly, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				if rel {
					lx += curX
					ly += curY
				}
				pb.LineTo(float32(lx), float32(ly))
				curX, curY = lx, ly
				lastCmd = 'L'
			}

		case 'L', 'l':
			rel := cmd == 'l'
			first := true
			for {
				if !first {
					more, err := p.moreNumbers()
					if err != nil {
						return nil, err
					}
					if !more {
						break
					}
				}
				x, err := p.readFloat(!first)
				if err != nil {
					return nil, err
				}
				y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				if rel {
					x += curX
					y += curY
				}
				pb.LineTo(float32(x), float32(y))
				curX, curY = x, y
				lastCmd = 'L'
				first = false
			}

		case 'H', 'h':
			rel := cmd == 'h'
			first := true
			for {
				if !first {
					more, err := p.moreNumbers()
					if err != nil {
						return nil, err
					}
					if !more {
						break
					}
				}
				x, err := p.readFloat(!first)
				if err != nil {
					return nil, err
				}
				if rel {
					x += curX
				}
				pb.LineTo(float32(x), float32(curY))
				curX = x
				lastCmd = 'H'
				first = false
			}

		case 'V', 'v':
			rel := cmd == 'v'
			first := true
			for {
				if !first {
					more, err := p.moreNumbers()
					if err != nil {
						return nil, err
					}
					if !more {
						break
					}
				}
				y, err := p.readFloat(!first)
				if err != nil {
					return nil, err
				}
				if rel {
					y += curY
				}
				pb.LineTo(float32(curX), float32(y))
				curY = y
				lastCmd = 'V'
				first = false
			}

		case 'C', 'c':
			rel := cmd == 'c'
			first := true
			for {
				if !first {
					more, err := p.moreNumbers()
					if err != nil {
						return nil, err
					}
					if !more {
						break
					}
				}
				c1x, err := p.readFloat(!first)
				if err != nil {
					return nil, err
				}
				c1y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				c2x, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				c2y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				x, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				if rel {
					c1x += curX
					c1y += curY
					c2x += curX
					c2y += curY
					x += curX
					y += curY
				}
				pb.CubicTo(float32(c1x), float32(c1y), float32(c2x), float32(c2y), float32(x), float32(y))
				lastCX, lastCY = c2x, c2y
				curX, curY = x, y
				lastCmd = 'C'
				first = false
			}

		case 'S', 's':
			rel := cmd == 's'
			first := true
			for {
				if !first {
					more, err := p.moreNumbers()
					if err != nil {
						return nil, err
					}
					if !more {
						break
					}
				}
				c2x, err := p.readFloat(!first)
				if err != nil {
					return nil, err
				}
				c2y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				x, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				c1x, c1y := curX, curY
				if lastCmd == 'C' || lastCmd == 'S' {
					c1x = 2*curX - lastCX
					c1y = 2*curY - lastCY
				}
				if rel {
					c2x += curX
					c2y += curY
					x += curX
					y += curY
				}
				pb.CubicTo(float32(c1x), float32(c1y), float32(c2x), float32(c2y), float32(x), float32(y))
				lastCX, lastCY = c2x, c2y
				curX, curY = x, y
				lastCmd = 'S'
				first = false
			}

		case 'Q', 'q':
			rel := cmd == 'q'
			first := true
			for {
				if !first {
					more, err := p.moreNumbers()
					if err != nil {
						return nil, err
					}
					if !more {
						break
					}
				}
				cx, err := p.readFloat(!first)
				if err != nil {
					return nil, err
				}
				cy, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				x, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				if rel {
					cx += curX
					cy += curY
					x += curX
					y += curY
				}
				pb.QuadTo(float32(cx), float32(cy), float32(x), float32(y))
				lastCX, lastCY = cx, cy
				curX, curY = x, y
				lastCmd = 'Q'
				first = false
			}

		case 'T', 't':
			rel := cmd == 't'
			first := true
			for {
				if !first {
					more, err := p.moreNumbers()
					if err != nil {
						return nil, err
					}
					if !more {
						break
					}
				}
				x, err := p.readFloat(!first)
				if err != nil {
					return nil, err
				}
				y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				cx, cy := curX, curY
				if lastCmd == 'Q' || lastCmd == 'T' {
					cx = 2*curX - lastCX
					cy = 2*curY - lastCY
				}
				if rel {
					x += curX
					y += curY
				}
				pb.QuadTo(float32(cx), float32(cy), float32(x), float32(y))
				lastCX, lastCY = cx, cy
				curX, curY = x, y
				lastCmd = 'T'
				first = false
			}

		case 'A', 'a':
			rel := cmd == 'a'
			first := true
			for {
				if !first {
					more, err := p.moreNumbers()
					if err != nil {
						return nil, err
					}
					if !more {
						break
					}
				}
				rx, err := p.readFloat(!first)
				if err != nil {
					return nil, err
				}
				ry, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				rotDeg, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				largeArc, err := p.readFlag(true)
				if err != nil {
					return nil, err
				}
				sweep, err := p.readFlag(true)
				if err != nil {
					return nil, err
				}
				x, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				y, err := p.readFloat(true)
				if err != nil {
					return nil, err
				}
				if rel {
					x += curX
					y += curY
				}
				arcToCubics(&pb, curX, curY, rx, ry, rotDeg, largeArc, sweep, x, y)
				curX, curY = x, y
				lastCmd = 'A'
				first = false
			}
		}
	}

	cmds := pb.Commands()
	if len(cmds) == 0 {
		return nil, nil
	}
	out := make([]paint.PathCmd, len(cmds))
	copy(out, cmds)
	return out, nil
}

// MustParsePath parses d with ParsePath and panics if d is invalid.
func MustParsePath(d string) []paint.PathCmd {
	cmds, err := ParsePath(d)
	if err != nil {
		panic(fmt.Sprintf("svg.MustParsePath(%q): %v", d, err))
	}
	return cmds
}

// RectPath builds a closed path for an SVG <rect> with independent rx/ry
// clamping and defaulting per SVG 1.1 section 9.2. Returns nil when w <= 0 or h <= 0.
func RectPath(x, y, w, h, rx, ry float32) []paint.PathCmd {
	if w <= 0 || h <= 0 {
		return nil
	}
	if rx < 0 && ry < 0 {
		rx, ry = 0, 0
	} else if rx < 0 {
		rx = ry
	} else if ry < 0 {
		ry = rx
	} else if rx == 0 && ry > 0 {
		rx = ry
	} else if ry == 0 && rx > 0 {
		ry = rx
	}
	rx = min(rx, w*0.5)
	ry = min(ry, h*0.5)

	var pb paint.PathBuilder
	if rx <= 0 || ry <= 0 {
		pb.Rect(x, y, w, h)
	} else {
		const k = float32(0.5522847498)
		kx, ky := rx*k, ry*k
		x1, y1 := x+w, y+h
		pb.MoveTo(x+rx, y)
		pb.LineTo(x1-rx, y)
		pb.CubicTo(x1-rx+kx, y, x1, y+ry-ky, x1, y+ry)
		pb.LineTo(x1, y1-ry)
		pb.CubicTo(x1, y1-ry+ky, x1-rx+kx, y1, x1-rx, y1)
		pb.LineTo(x+rx, y1)
		pb.CubicTo(x+rx-kx, y1, x, y1-ry+ky, x, y1-ry)
		pb.LineTo(x, y+ry)
		pb.CubicTo(x, y+ry-ky, x+rx-kx, y, x+rx, y)
		pb.Close()
	}
	cmds := pb.Commands()
	out := make([]paint.PathCmd, len(cmds))
	copy(out, cmds)
	return out
}

// CirclePath builds a closed path for an SVG <circle>. Returns nil when r <= 0.
func CirclePath(cx, cy, r float32) []paint.PathCmd {
	if r <= 0 {
		return nil
	}
	var pb paint.PathBuilder
	pb.Circle(cx, cy, r)
	cmds := pb.Commands()
	out := make([]paint.PathCmd, len(cmds))
	copy(out, cmds)
	return out
}

// EllipsePath builds a closed path for an SVG <ellipse>. Returns nil when rx <= 0 or ry <= 0.
func EllipsePath(cx, cy, rx, ry float32) []paint.PathCmd {
	if rx <= 0 || ry <= 0 {
		return nil
	}
	var pb paint.PathBuilder
	pb.Ellipse(cx, cy, rx, ry)
	cmds := pb.Commands()
	out := make([]paint.PathCmd, len(cmds))
	copy(out, cmds)
	return out
}

// LinePath builds a path for an SVG <line>.
func LinePath(x1, y1, x2, y2 float32) []paint.PathCmd {
	return []paint.PathCmd{
		{Op: paint.PathMove, X0: x1, Y0: y1},
		{Op: paint.PathLine, X0: x2, Y0: y2},
	}
}

// PolyPath parses an SVG points attribute list for <polyline> (closed=false) or
// <polygon> (closed=true).
func PolyPath(points string, closed bool) ([]paint.PathCmd, error) {
	p := svgParser{s: points}
	p.skipWSP()
	if p.pos >= len(p.s) {
		return nil, nil
	}
	var pb paint.PathBuilder
	first := true
	for {
		if !first {
			more, err := p.moreNumbers()
			if err != nil {
				return nil, err
			}
			if !more {
				p.skipWSP()
				if p.pos < len(p.s) {
					return nil, fmt.Errorf("svg points: unexpected character %q at offset %d", p.s[p.pos], p.pos)
				}
				break
			}
		}
		x, err := p.readFloat(false)
		if err != nil {
			return nil, err
		}
		y, err := p.readFloat(true)
		if err != nil {
			return nil, err
		}
		if first {
			pb.MoveTo(float32(x), float32(y))
			first = false
		} else {
			pb.LineTo(float32(x), float32(y))
		}
	}
	if !first && closed {
		pb.Close()
	}
	cmds := pb.Commands()
	if len(cmds) == 0 {
		return nil, nil
	}
	out := make([]paint.PathCmd, len(cmds))
	copy(out, cmds)
	return out, nil
}

type svgParser struct {
	s   string
	pos int
}

func (p *svgParser) skipWSP() {
	for p.pos < len(p.s) {
		switch p.s[p.pos] {
		case ' ', '\t', '\r', '\n', '\f', '\v':
			p.pos++
		default:
			return
		}
	}
}

func (p *svgParser) skipArgSep(allowComma bool) {
	p.skipWSP()
	if allowComma && p.pos < len(p.s) && p.s[p.pos] == ',' {
		p.pos++
		p.skipWSP()
	}
}

func (p *svgParser) moreNumbers() (bool, error) {
	p.skipWSP()
	if p.pos >= len(p.s) {
		return false, nil
	}
	if p.s[p.pos] == ',' {
		p.pos++
		p.skipWSP()
		if p.pos >= len(p.s) || !isNumberStart(p.s[p.pos]) {
			return false, fmt.Errorf("svg path: expected number after ',' at offset %d", p.pos)
		}
		return true, nil
	}
	return isNumberStart(p.s[p.pos]), nil
}

func (p *svgParser) readFlag(allowComma bool) (bool, error) {
	p.skipArgSep(allowComma)
	if p.pos >= len(p.s) {
		return false, fmt.Errorf("svg path: unexpected end of input expecting arc flag at offset %d", p.pos)
	}
	switch p.s[p.pos] {
	case '0':
		p.pos++
		return false, nil
	case '1':
		p.pos++
		return true, nil
	default:
		return false, fmt.Errorf("svg path: invalid arc flag %q at offset %d", p.s[p.pos], p.pos)
	}
}

func (p *svgParser) readFloat(allowComma bool) (float64, error) {
	p.skipArgSep(allowComma)
	if p.pos >= len(p.s) {
		return 0, fmt.Errorf("svg path: unexpected end of input expecting number at offset %d", p.pos)
	}
	start := p.pos
	if p.s[p.pos] == '+' || p.s[p.pos] == '-' {
		p.pos++
	}
	hasDigits := false
	for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
		p.pos++
		hasDigits = true
	}
	if p.pos < len(p.s) && p.s[p.pos] == '.' {
		p.pos++
		for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
			p.pos++
			hasDigits = true
		}
	}
	if !hasDigits {
		return 0, fmt.Errorf("svg path: expected number at offset %d", start)
	}
	if p.pos < len(p.s) && (p.s[p.pos] == 'e' || p.s[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.s) && (p.s[p.pos] == '+' || p.s[p.pos] == '-') {
			p.pos++
		}
		expStart := p.pos
		for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
			p.pos++
		}
		if p.pos == expStart {
			return 0, fmt.Errorf("svg path: invalid exponent in number at offset %d", start)
		}
	}
	v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("svg path: invalid number %q at offset %d", p.s[start:p.pos], start)
	}
	return v, nil
}

func isNumberStart(b byte) bool {
	return (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

func isSVGCommand(b byte) bool {
	switch b {
	case 'M', 'm', 'L', 'l', 'H', 'h', 'V', 'v',
		'C', 'c', 'S', 's', 'Q', 'q', 'T', 't',
		'A', 'a', 'Z', 'z':
		return true
	default:
		return false
	}
}

// arcToCubics converts an SVG elliptical arc from (x1, y1) to (x2, y2) into
// one or more cubic Bezier segments using W3C SVG 1.1 Appendix F.6.5 and F.6.6.
func arcToCubics(pb *paint.PathBuilder, x1, y1, rx, ry, rotDeg float64, largeArc, sweep bool, x2, y2 float64) {
	if x1 == x2 && y1 == y2 {
		return
	}
	rx = math.Abs(rx)
	ry = math.Abs(ry)
	if rx == 0 || ry == 0 {
		pb.LineTo(float32(x2), float32(y2))
		return
	}

	phi := rotDeg * (math.Pi / 180.0)
	sinPhi, cosPhi := math.Sincos(phi)

	dx2 := (x1 - x2) * 0.5
	dy2 := (y1 - y2) * 0.5
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2

	rx2 := rx * rx
	ry2 := ry * ry
	x1p2 := x1p * x1p
	y1p2 := y1p * y1p
	lambda := x1p2/rx2 + y1p2/ry2
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx *= s
		ry *= s
		rx2 = rx * rx
		ry2 = ry * ry
	}

	den := rx2*y1p2 + ry2*x1p2
	if den == 0 {
		pb.LineTo(float32(x2), float32(y2))
		return
	}
	num := rx2*ry2 - rx2*y1p2 - ry2*x1p2
	if num < 0 {
		num = 0
	}
	k := math.Sqrt(num / den)
	if largeArc == sweep {
		k = -k
	}
	cxp := k * (rx * y1p) / ry
	cyp := -k * (ry * x1p) / rx

	cx := cosPhi*cxp - sinPhi*cyp + (x1+x2)*0.5
	cy := sinPhi*cxp + cosPhi*cyp + (y1+y2)*0.5

	v1x := (x1p - cxp) / rx
	v1y := (y1p - cyp) / ry
	v2x := (-x1p - cxp) / rx
	v2y := (-y1p - cyp) / ry

	theta1 := math.Atan2(v1y, v1x)
	dTheta := math.Atan2(v1x*v2y-v1y*v2x, v1x*v2x+v1y*v2y)
	if !sweep && dTheta > 0 {
		dTheta -= 2 * math.Pi
	} else if sweep && dTheta < 0 {
		dTheta += 2 * math.Pi
	}

	segs := int(math.Ceil(math.Abs(dTheta) / (math.Pi * 0.5)))
	if segs < 1 {
		segs = 1
	}
	delta := dTheta / float64(segs)
	alpha := (4.0 / 3.0) * math.Tan(delta*0.25)

	for i := range segs {
		t1 := theta1 + float64(i)*delta
		t2 := t1 + delta
		sin1, cos1 := math.Sincos(t1)
		sin2, cos2 := math.Sincos(t2)

		q1x := cos1 - alpha*sin1
		q1y := sin1 + alpha*cos1
		q2x := cos2 + alpha*sin2
		q2y := sin2 - alpha*cos2

		c1x := cx + cosPhi*(rx*q1x) - sinPhi*(ry*q1y)
		c1y := cy + sinPhi*(rx*q1x) + cosPhi*(ry*q1y)
		c2x := cx + cosPhi*(rx*q2x) - sinPhi*(ry*q2y)
		c2y := cy + sinPhi*(rx*q2x) + cosPhi*(ry*q2y)

		ex, ey := x2, y2
		if i < segs-1 {
			ex = cx + cosPhi*(rx*cos2) - sinPhi*(ry*sin2)
			ey = cy + sinPhi*(rx*cos2) + cosPhi*(ry*sin2)
		}
		pb.CubicTo(float32(c1x), float32(c1y), float32(c2x), float32(c2y), float32(ex), float32(ey))
	}
}
