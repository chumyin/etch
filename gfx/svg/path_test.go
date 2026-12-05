package svg_test

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
)

func evalCubicPt(p0x, p0y, c1x, c1y, c2x, c2y, p3x, p3y, t float64) (float64, float64) {
	u := 1 - t
	return u*u*u*p0x + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*p3x,
		u*u*u*p0y + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*p3y
}

func TestParsePathCommandsAndArcs(t *testing.T) {
	t.Parallel()
	// Compact spacing, negative signs as separators, decimal-without-zero, compact arc flags "01".
	d := "M10-20.5.5 2h5v-3l2,3L15 20H10V10C12 10,14 12,16 14s4 2 6 0Q24 10 26 14t4 0A10 5 30 0135 20a5 5 0 1010 0z"
	cmds, err := svg.ParsePath(d)
	if err != nil {
		t.Fatalf("ParsePath error: %v", err)
	}
	if len(cmds) < 12 {
		t.Fatalf("expected >=12 commands, got %d", len(cmds))
	}
	if cmds[0].Op != paint.PathMove || cmds[0].X0 != 10 || cmds[0].Y0 != -20.5 {
		t.Fatalf("unexpected MoveTo: %+v", cmds[0])
	}
	if cmds[1].Op != paint.PathLine || cmds[1].X0 != 0.5 || cmds[1].Y0 != 2 {
		t.Fatalf("unexpected implicit Move LineTo (decimal-without-zero .5): %+v", cmds[1])
	}
	if cmds[len(cmds)-1].Op != paint.PathClose {
		t.Fatalf("expected final PathClose, got %+v", cmds[len(cmds)-1])
	}

	// Exact rotated ellipse invariant for standalone arc command.
	arcCmds, err := svg.ParsePath("M 0 0 A 20 10 25 0 1 30 12")
	if err != nil {
		t.Fatalf("arc ParsePath error: %v", err)
	}
	last := arcCmds[len(arcCmds)-1]
	if last.Op != paint.PathCubic || math.Abs(float64(last.X2-30)) > 1e-4 || math.Abs(float64(last.Y2-12)) > 1e-4 {
		t.Fatalf("arc endpoint mismatch: %+v", last)
	}

	// Verify F.6.6 undersized radius scaling does not NaN or fail.
	scaledArc, err := svg.ParsePath("M 0 0 A 1 1 0 1 1 100 0")
	if err != nil || len(scaledArc) < 3 {
		t.Fatalf("scaledArc failed: err=%v len=%d", err, len(scaledArc))
	}
	// Midpoint along semicircle of diameter 100 should have Y near +/- 50.
	c1 := scaledArc[1]
	_, my := evalCubicPt(0, 0, float64(c1.X0), float64(c1.Y0), float64(c1.X1), float64(c1.Y1), float64(c1.X2), float64(c1.Y2), 1.0)
	if math.Abs(math.Abs(my)-50) > 0.25 {
		t.Fatalf("semicircle top Y expected ~50, got %v", my)
	}
}

func TestBasicShapesAndTransform(t *testing.T) {
	t.Parallel()
	if got := svg.RectPath(0, 0, 0, 10, 0, 0); got != nil {
		t.Fatalf("expected nil for zero-width rect, got %d", len(got))
	}
	// Corner radii clamped to half dimensions (10x6 -> rx<=5, ry<=3).
	r := svg.RectPath(0, 0, 10, 6, 99, -1)
	b := paint.PathBounds(r)
	if b.W != 10 || b.H != 6 {
		t.Fatalf("unexpected clamped rounded rect bounds: %+v", b)
	}

	poly, err := svg.PolyPath("0,0 10,0 10,10", true)
	if err != nil || len(poly) != 4 || poly[3].Op != paint.PathClose {
		t.Fatalf("unexpected PolyPath: err=%v cmds=%+v", err, poly)
	}
	if _, err := svg.PolyPath("0,0 10", false); err == nil {
		t.Fatal("expected error for odd coordinate count in PolyPath")
	}

	m, err := svg.ParseTransform("translate(10 20) rotate(90 0 0) scale(2 3)")
	if err != nil {
		t.Fatalf("ParseTransform error: %v", err)
	}
	x, y := paint.ApplyMat2D(m, 1, 2)
	// scale(2,3)*(1,2) = (2,6) -> rotate(90)*(2,6) = (-6,2) -> translate(10,20) = (4,22)
	if math.Abs(float64(x-4)) > 1e-4 || math.Abs(float64(y-22)) > 1e-4 {
		t.Fatalf("transformed point got (%v, %v), want (4, 22)", x, y)
	}

	vb := svg.ViewBoxTransform(geom.RectF{X: 0, Y: 0, W: 24, H: 12}, geom.RectF{X: 0, Y: 0, W: 48, H: 48}, svg.AlignXMidYMid, svg.AspectMeet)
	vx0, vy0 := paint.ApplyMat2D(vb, 0, 0)
	vx1, vy1 := paint.ApplyMat2D(vb, 24, 12)
	if math.Abs(float64(vx0)) > 1e-4 || math.Abs(float64(vy0-12)) > 1e-4 || math.Abs(float64(vx1-48)) > 1e-4 || math.Abs(float64(vy1-36)) > 1e-4 {
		t.Fatalf("unexpected viewBox meet transform result: (%v,%v)->(%v,%v)", vx0, vy0, vx1, vy1)
	}
}
