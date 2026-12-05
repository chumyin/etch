package svg

import (
	"math"
	"strings"
	"testing"
)

func TestCSSColorParsing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		wantR   float32
		wantG   float32
		wantB   float32
		wantA   float32
		current bool
		none    bool
	}{
		{"#f00", 1, 0, 0, 1, false, false},
		{"#0f08", 0, 1, 0, float32(0x88) / 255.0, false, false},
		{"#336699", 0x33 / 255.0, 0x66 / 255.0, 0x99 / 255.0, 1, false, false},
		{"#11223344", 0x11 / 255.0, 0x22 / 255.0, 0x33 / 255.0, 0x44 / 255.0, false, false},
		{"rgb(255, 0, 128)", 1, 0, 128.0 / 255.0, 1, false, false},
		{"rgb(100% 50% 0% / 50%)", 1, 0.5, 0, 0.5, false, false},
		{"hsl(120, 100%, 50%)", 0, 1, 0, 1, false, false},
		{"hsla(240deg 100% 50% / 0.25)", 0, 0, 1, 0.25, false, false},
		{"rebeccapurple", 0x66 / 255.0, 0x33 / 255.0, 0x99 / 255.0, 1, false, false},
		{"currentColor", 0, 0, 0, 0, true, false},
		{"none", 0, 0, 0, 0, false, true},
		{"transparent", 0, 0, 0, 0, false, false},
	}
	for _, tc := range cases {
		c, isCur, isNone, ok := parseCSSColor(tc.in)
		if !ok {
			t.Fatalf("parseCSSColor(%q) failed", tc.in)
		}
		if isCur != tc.current || isNone != tc.none {
			t.Fatalf("parseCSSColor(%q) flags got cur=%v none=%v", tc.in, isCur, isNone)
		}
		if isCur || isNone {
			continue
		}
		if math.Abs(float64(c.R-tc.wantR)) > 1e-3 || math.Abs(float64(c.G-tc.wantG)) > 1e-3 ||
			math.Abs(float64(c.B-tc.wantB)) > 1e-3 || math.Abs(float64(c.A-tc.wantA)) > 1e-3 {
			t.Fatalf("parseCSSColor(%q) got %+v, want (%v,%v,%v,%v)", tc.in, c, tc.wantR, tc.wantG, tc.wantB, tc.wantA)
		}
	}
}

func TestCSSCascadeVarsAndColorScheme(t *testing.T) {
	t.Parallel()
	svgData := []byte(`
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <style>
    :root { --accent: #112233; --cycleA: var(--cycleB); --cycleB: var(--cycleA, #445566); }
    @media (prefers-color-scheme: dark) {
      :root { --accent: #abcdef; }
      .icon > path.primary { stroke: gold; }
    }
    g > path.primary { fill: var(--accent); stroke: var(--missing, crimson); }
    path { fill: red; }
    #special { fill: lime !important; }
  </style>
  <g class="icon">
    <path id="p1" class="primary" fill="black" d="M0 0h10v10z"/>
    <path id="p2" d="M0 0h5v5z" style="fill: var(--cycleA);"/>
    <path id="special" style="fill: navy;" d="M0 0h2v2z"/>
  </g>
</svg>`)

	doc, err := parseXML(svgData)
	if err != nil {
		t.Fatalf("parseXML failed: %v", err)
	}
	rep := &unsupportedReport{}
	sh := collectStyleSheets(doc.root, rep)
	if !sh.hasScheme {
		t.Fatal("expected hasScheme=true for prefers-color-scheme rule")
	}

	// Light cascade
	cascadeStyles(doc.root, sh, false)
	p1 := doc.ids["p1"]
	if got := p1.resolved["fill"]; got != "#112233" {
		t.Fatalf("light p1 fill got %q, want #112233", got)
	}
	if got := p1.resolved["stroke"]; got != "crimson" {
		t.Fatalf("light p1 stroke var fallback got %q, want crimson", got)
	}
	p2 := doc.ids["p2"]
	if got := p2.resolved["fill"]; got != "#445566" {
		t.Fatalf("var cycle fallback got %q, want #445566", got)
	}
	sp := doc.ids["special"]
	if got := sp.resolved["fill"]; got != "lime" {
		t.Fatalf("!important specificity failed: got %q, want lime", got)
	}

	// Dark cascade
	cascadeStyles(doc.root, sh, true)
	if got := doc.ids["p1"].resolved["fill"]; got != "#abcdef" {
		t.Fatalf("dark p1 fill got %q, want #abcdef", got)
	}
	if got := doc.ids["p1"].resolved["stroke"]; got != "gold" {
		t.Fatalf("dark p1 stroke got %q, want gold", got)
	}
}

func TestXMLDepthGuard(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg">`)
	for range 140 {
		b.WriteString(`<g>`)
	}
	for range 140 {
		b.WriteString(`</g>`)
	}
	b.WriteString(`</svg>`)
	if _, err := parseXML([]byte(b.String())); err == nil {
		t.Fatal("expected depth limit error for 140 nested <g>")
	}
}
