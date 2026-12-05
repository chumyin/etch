package svg_test

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
)

func TestPropertyArcEllipseInvariants(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(0x5EED1234, 0xCAFEBABE))
	for i := range 120 {
		rx := 5.0 + rng.Float64()*40.0
		ry := 5.0 + rng.Float64()*40.0
		rot := rng.Float64()*360.0 - 180.0
		la := rng.IntN(2)
		sw := rng.IntN(2)
		x2 := (rng.Float64()*2 - 1) * 60
		y2 := (rng.Float64()*2 - 1) * 60
		if math.Hypot(x2, y2) < 1 {
			x2 = 10
		}

		d := fmt.Sprintf("M 0 0 A %.4f %.4f %.4f %d %d %.4f %.4f", rx, ry, rot, la, sw, x2, y2)
		cmds, err := svg.ParsePath(d)
		if err != nil {
			t.Fatalf("iter %d ParsePath(%q) failed: %v", i, d, err)
		}
		if len(cmds) < 2 || cmds[0].Op != paint.PathMove {
			t.Fatalf("iter %d missing initial MoveTo: %+v", i, cmds)
		}
		last := cmds[len(cmds)-1]
		if last.Op != paint.PathCubic {
			t.Fatalf("iter %d expected final PathCubic, got %+v", i, last)
		}
		if math.Abs(float64(last.X2)-x2) > 1e-2 || math.Abs(float64(last.Y2)-y2) > 1e-2 {
			t.Fatalf("iter %d endpoint mismatch: got (%v,%v), want (%.4f,%.4f)", i, last.X2, last.Y2, x2, y2)
		}
		for _, c := range cmds {
			if math.IsNaN(float64(c.X0)) || math.IsNaN(float64(c.Y0)) || math.IsNaN(float64(c.X1)) || math.IsNaN(float64(c.Y1)) || math.IsNaN(float64(c.X2)) || math.IsNaN(float64(c.Y2)) {
				t.Fatalf("iter %d produced NaN in %+v", i, c)
			}
		}
	}
}

func TestPropertyStrokeExpansionInvariants(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(0x12345678, 0x87654321))
	caps := []svg.LineCap{svg.CapButt, svg.CapRound, svg.CapSquare}
	joins := []svg.LineJoin{svg.JoinMiter, svg.JoinRound, svg.JoinBevel}

	for iter := range 120 {
		nPts := 2 + rng.IntN(8)
		var pb paint.PathBuilder
		x := rng.Float32()*40 - 20
		y := rng.Float32()*40 - 20
		pb.MoveTo(x, y)
		for p := 1; p < nPts; p++ {
			nx := rng.Float32()*100 - 50
			ny := rng.Float32()*100 - 50
			switch rng.IntN(3) {
			case 0:
				pb.LineTo(nx, ny)
			case 1:
				pb.QuadTo(rng.Float32()*100-50, rng.Float32()*100-50, nx, ny)
			default:
				pb.CubicTo(rng.Float32()*100-50, rng.Float32()*100-50, rng.Float32()*100-50, rng.Float32()*100-50, nx, ny)
			}
		}
		if rng.IntN(2) == 0 {
			pb.Close()
		}
		var dash []float32
		if rng.IntN(2) == 0 {
			dash = []float32{2 + rng.Float32()*8, 1 + rng.Float32()*6}
			if rng.IntN(2) == 0 {
				dash = append(dash, 3)
			}
		}
		st := svg.StrokeStyle{
			Width:      0.5 + rng.Float32()*12,
			MiterLimit: 1 + rng.Float32()*8,
			Cap:        caps[rng.IntN(len(caps))],
			Join:       joins[rng.IntN(len(joins))],
			DashArray:  dash,
			DashOffset: rng.Float32()*20 - 10,
		}
		exp := svg.ExpandStroke(pb.Commands(), st)
		moves, closes := 0, 0
		for _, c := range exp {
			if c.Op == paint.PathMove {
				moves++
			} else if c.Op == paint.PathClose {
				closes++
			}
			for _, f := range []float32{c.X0, c.Y0, c.X1, c.Y1, c.X2, c.Y2} {
				if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
					t.Fatalf("iter %d produced non-finite coordinate in ExpandStroke", iter)
				}
			}
		}
		if moves != closes {
			t.Fatalf("iter %d unbalanced subpaths in ExpandStroke: moves=%d closes=%d", iter, moves, closes)
		}
	}
}

func TestPropertyParseBasicEquivalenceAndRandomFuzzNoPanic(t *testing.T) {
	t.Parallel()
	icons := []string{
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14"/><path d="M12 5l7 7-7 7"/></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9" fill="#38bdf8"/><rect x="8" y="8" width="8" height="8" rx="2" fill="white" fill-opacity="0.8"/></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><defs><linearGradient id="g"><stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient></defs><polygon points="16,2 30,28 2,28" fill="url(#g)"/></svg>`,
	}
	for i, src := range icons {
		full := svg.MustParse([]byte(src))
		basic := svg.MustParseBasic([]byte(src))
		rFull := paint.NewRecorder(paint.RecorderOptions{})
		rBasic := paint.NewRecorder(paint.RecorderOptions{})
		full.Draw(paint.NewPainter(rFull), geom.RectF{W: 48, H: 48}, svg.DrawOptions{CurrentColor: paint.White})
		basic.Draw(paint.NewPainter(rBasic), geom.RectF{W: 48, H: 48}, svg.DrawOptions{CurrentColor: paint.White})
		if len(rFull.Ops()) != len(rBasic.Ops()) {
			t.Fatalf("icon %d op count mismatch: full=%d basic=%d", i, len(rFull.Ops()), len(rBasic.Ops()))
		}
		for k := range rFull.Ops() {
			if rFull.Ops()[k].Kind != rBasic.Ops()[k].Kind || rFull.Ops()[k].Color != rBasic.Ops()[k].Color {
				t.Fatalf("icon %d op[%d] mismatch between Parse and ParseBasic", i, k)
			}
		}
	}

	// Deterministic random / adversarial XML & SVG mutations must never panic.
	rng := rand.New(rand.NewPCG(0xDEADBEEF, 0x01020304))
	tokens := []string{
		`<svg viewBox="0 0 24 24">`, `</svg>`, `<g transform="rotate(15) scale(0)">`, `</g>`,
		`<path d="M0 0 A10 10 0 0 1 20 20 Z"/>`, `<rect width="1e30" height="5" rx="nan"/>`,
		`<use href="#self" id="self"/>`, `<circle cx="50%" cy="50%" r="10"/>`,
		`<style>:root{--a:var(--b);--b:var(--a)} .x>g{fill:var(--a, red)}</style>`,
		`invalid<<>>`, `url(#missing)`, `rgb(999, -5, 100%)`,
	}
	for range 300 {
		var b strings.Builder
		b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">`)
		for range 1 + rng.IntN(8) {
			b.WriteString(tokens[rng.IntN(len(tokens))])
		}
		b.WriteString(`</svg>`)
		data := []byte(b.String())
		if rng.IntN(4) == 0 && len(data) > 5 {
			data = data[:rng.IntN(len(data))]
		}
		doc, err := svg.Parse(data)
		if err == nil && doc != nil {
			rec := paint.NewRecorder(paint.RecorderOptions{})
			doc.Draw(paint.NewPainter(rec), geom.RectF{W: 32, H: 32})
		}
		_, _ = svg.ParseBasic(data)
	}
}

func TestConcurrentDocDrawRaceFree(t *testing.T) {
	t.Parallel()
	doc := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
		<style>
			path { fill: currentColor; }
			@media (prefers-color-scheme: dark) { rect { fill: #0f172a; } }
		</style>
		<defs>
			<linearGradient id="g"><stop offset="0" stop-color="currentColor"/><stop offset="1" stop-color="#fff"/></linearGradient>
		</defs>
		<rect width="24" height="24" fill="#f8fafc"/>
		<path d="M4 12l5 5L20 6" stroke="url(#g)" stroke-width="2" stroke-linecap="butt"/>
	</svg>`))

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			rec := paint.NewRecorder(paint.RecorderOptions{})
			p := paint.NewPainter(rec)
			for i := range 50 {
				rec.Reset()
				p.Reset(rec)
				doc.Draw(p, geom.RectF{W: 48, H: 48}, svg.DrawOptions{
					Dark:         (id+i)%2 == 0,
					CurrentColor: paint.RGBA8(uint8(id*30), uint8(i*5), 200, 255),
				})
				if len(rec.Ops()) == 0 {
					t.Errorf("goroutine %d iter %d produced 0 ops", id, i)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func FuzzParsePath(f *testing.F) {
	seeds := []string{
		"",
		"M0 0h10v10z",
		"M10-20.5.5 2C1 2 3 4 5 6S8 9 10 10Q1 2 3 4T6 8A5 3 45 0112 14Z",
		"M 0 0 a 1 1 0 1 1 100 0",
		"L 10 10",
		"M 1e309 0",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, d string) {
		cmds, err := svg.ParsePath(d)
		if err != nil {
			return
		}
		for _, c := range cmds {
			for _, v := range []float32{c.X0, c.Y0, c.X1, c.Y1, c.X2, c.Y2} {
				if math.IsNaN(float64(v)) {
					t.Fatalf("ParsePath(%q) emitted NaN", d)
				}
			}
		}
	})
}

func FuzzParseSVG(f *testing.F) {
	f.Add([]byte(`<svg viewBox="0 0 24 24"><rect width="20" height="20" rx="4" fill="#38bdf8"/></svg>`))
	f.Add([]byte(`<svg><style>@media (prefers-color-scheme:dark){path{fill:red}}</style><use href="#a"/><path id="a" d="M0 0h10v10z"/></svg>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := svg.Parse(data)
		if err != nil || doc == nil {
			return
		}
		rec := paint.NewRecorder(paint.RecorderOptions{})
		doc.Draw(paint.NewPainter(rec), geom.RectF{W: 32, H: 32})
	})
}
