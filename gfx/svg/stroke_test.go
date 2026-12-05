package svg_test

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
)

func TestNeedsStrokeExpansion(t *testing.T) {
	t.Parallel()
	round := svg.StrokeStyle{Width: 2, Cap: svg.CapRound, Join: svg.JoinRound}
	if svg.NeedsStrokeExpansion(round) {
		t.Fatal("solid round+round stroke should use native L0 SDF path")
	}
	butt := round
	butt.Cap = svg.CapButt
	if !svg.NeedsStrokeExpansion(butt) {
		t.Fatal("CapButt should require stroke expansion")
	}
	miter := round
	miter.Join = svg.JoinMiter
	if !svg.NeedsStrokeExpansion(miter) {
		t.Fatal("JoinMiter should require stroke expansion")
	}
	dashed := round
	dashed.DashArray = []float32{4, 2}
	if !svg.NeedsStrokeExpansion(dashed) {
		t.Fatal("dashed stroke should require stroke expansion")
	}
}

func TestExpandStrokeCapsJoinsAndDashes(t *testing.T) {
	t.Parallel()
	line := svg.LinePath(10, 10, 30, 10)

	// CapButt: exact bounds [10..30] x [8..12] for width 4.
	butt := svg.ExpandStroke(line, svg.StrokeStyle{Width: 4, Cap: svg.CapButt, Join: svg.JoinMiter})
	bb := paint.PathBounds(butt)
	if math.Abs(bb.X-10) > 1e-4 || math.Abs(bb.W-20) > 1e-4 || math.Abs(bb.Y-8) > 1e-4 || math.Abs(bb.H-4) > 1e-4 {
		t.Fatalf("unexpected CapButt bounds: %+v", bb)
	}

	// CapSquare: extends by halfWidth (2) on both ends -> [8..32].
	sq := svg.ExpandStroke(line, svg.StrokeStyle{Width: 4, Cap: svg.CapSquare, Join: svg.JoinMiter})
	sb := paint.PathBounds(sq)
	if math.Abs(sb.X-8) > 1e-4 || math.Abs(sb.W-24) > 1e-4 {
		t.Fatalf("unexpected CapSquare bounds: %+v", sb)
	}

	// JoinMiter 90 deg corner: width 4 -> extends to 10 + 2 = 12 at corner (10, 10)? Wait: corner (20, 10) -> (20, 30).
	corner := svg.MustParsePath("M 0 10 L 20 10 L 20 30")
	miter := svg.ExpandStroke(corner, svg.StrokeStyle{Width: 4, MiterLimit: 4, Cap: svg.CapButt, Join: svg.JoinMiter})
	mb := paint.PathBounds(miter)
	if mb.X > 1e-4 || mb.X+mb.W < 21.9 || mb.Y > 8.1 || mb.Y+mb.H < 29.9 {
		t.Fatalf("unexpected Miter corner bounds: %+v", mb)
	}

	// MiterLimit fallback to bevel on acute hairpin turn (M 0 0 L 20 5 L 0 6).
	hairpin := svg.MustParsePath("M 0 0 L 20 5 L 0 6")
	bevelFall := svg.ExpandStroke(hairpin, svg.StrokeStyle{Width: 4, MiterLimit: 1.5, Cap: svg.CapButt, Join: svg.JoinMiter})
	hb := paint.PathBounds(bevelFall)
	if hb.W > 26 {
		t.Fatalf("expected bevel fallback to clip miter spike, got bounds %+v", hb)
	}

	// Dashing: length 24 line with dash 4 gap 4 -> 3 dash quads (each ends with PathClose).
	dashLine := svg.LinePath(0, 10, 24, 10)
	dashed := svg.ExpandStroke(dashLine, svg.StrokeStyle{
		Width:     2,
		Cap:       svg.CapButt,
		DashArray: []float32{4, 4},
	})
	closes := 0
	for _, c := range dashed {
		if c.Op == paint.PathClose {
			closes++
		}
	}
	if closes != 3 {
		t.Fatalf("expected 3 dash subpaths, got %d closes (%d cmds)", closes, len(dashed))
	}

	// Odd dash array [4, 2, 2] wraps cleanly and negative offset wraps cleanly.
	oddDash := svg.ExpandStroke(dashLine, svg.StrokeStyle{
		Width:      2,
		Cap:        svg.CapButt,
		DashArray:  []float32{4, 2, 2},
		DashOffset: -3,
	})
	if len(oddDash) == 0 {
		t.Fatal("expected non-empty odd dashed stroke")
	}

	// Degenerate zero-length closed path with round/square cap emits visible geometry.
	dot := svg.MustParsePath("M 10 10 Z")
	dotSq := svg.ExpandStroke(dot, svg.StrokeStyle{Width: 4, Cap: svg.CapSquare})
	db := paint.PathBounds(dotSq)
	if math.Abs(db.W-4) > 1e-4 || math.Abs(db.H-4) > 1e-4 {
		t.Fatalf("expected 4x4 square cap for degenerate closed subpath, got %+v", db)
	}
	if got := svg.ExpandStroke(dot, svg.StrokeStyle{Width: 4, Cap: svg.CapButt}); got != nil {
		t.Fatalf("expected nil for degenerate CapButt subpath, got %d cmds", len(got))
	}
}
