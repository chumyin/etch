package ui_test

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestUISVGRenderSizingAccessibilityAndDarkMode(t *testing.T) {
	t.Parallel()
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20" viewBox="0 0 40 20">
		<style>
			.bg { fill: #2563eb; }
			@media (prefers-color-scheme: dark) {
				.bg { fill: #10b981; }
			}
		</style>
		<rect class="bg" width="40" height="20" rx="4"/>
		<circle cx="20" cy="10" r="6" fill="currentColor"/>
		<text x="20" y="14" text-anchor="middle" font-size="10" fill="white">OK</text>
	</svg>`)
	doc := svg.MustParse(raw)

	dark := ui.NewState(false)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(120), ui.Px(120)).Pad(ui.PadAll(8)).Gap(8).Body(func() {
			// 1. Intrinsic size (40x20).
			ui.SVG(c, doc, ui.SVGOpts{
				CurrentColor: ui.Hex(0xfef08a),
				Dark:         dark.Get(c),
				Label:        "Banner Logo",
				TestID:       "svg-intrinsic",
			})
			// 2. Width-only (80) preserves 2:1 aspect -> height 40.
			ui.SVG(c, doc, ui.SVGOpts{
				W:       80,
				Tint:    ui.Hex(0xec4899),
				HasTint: true,
				TestID:  "svg-scaled",
			})
		})
	}, uitest.TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(40)

	var foundIntrinsic, foundScaled *ui.DevNodeInfo
	for _, n := range tv.View.Dev().TreeSnapshot() {
		n := n
		if n.TestID == "svg-intrinsic" {
			foundIntrinsic = &n
		} else if n.TestID == "svg-scaled" {
			foundScaled = &n
		}
	}
	if foundIntrinsic == nil || math.Abs(foundIntrinsic.Bounds.W-40) > 0.5 || math.Abs(foundIntrinsic.Bounds.H-20) > 0.5 {
		t.Fatalf("expected intrinsic 40x20 bounds, got %+v", foundIntrinsic)
	}
	if foundIntrinsic.Label != "Banner Logo" {
		t.Fatalf("unexpected label metadata: %+v", foundIntrinsic)
	}
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	seenA11y := false
	for _, nd := range tree.Nodes {
		if nd.TestID == "svg-intrinsic" && nd.Role == input.RoleImage && nd.Label == "Banner Logo" {
			seenA11y = true
		}
	}
	if !seenA11y {
		t.Fatal("expected RoleImage accessibility node for svg-intrinsic")
	}
	if foundScaled == nil || math.Abs(foundScaled.Bounds.W-80) > 0.5 || math.Abs(foundScaled.Bounds.H-40) > 0.5 {
		t.Fatalf("expected aspect-preserved 80x40 bounds, got %+v", foundScaled)
	}

	w, _, pix := tv.Harness.Readback()
	// Sample inside first SVG background near (12, 12) -> light mode blue (#2563eb).
	off1 := (12*w + 12) * 4
	if pix[off1+2] <= pix[off1] || pix[off1+2] <= pix[off1+1] {
		t.Fatalf("expected blue light-mode SVG pixel at (12,12), got RGBA=%v", pix[off1:off1+4])
	}
	// Sample inside second tinted SVG -> pink (#ec4899: high R and B, low G).
	y2 := int(foundScaled.Bounds.Y + 20)
	x2 := int(foundScaled.Bounds.X + 40)
	off2 := (y2*w + x2) * 4
	if pix[off2] <= pix[off2+1] || pix[off2+2] <= pix[off2+1] {
		t.Fatalf("expected pink tinted second SVG pixel at (%d,%d), got RGBA=%v", x2, y2, pix[off2:off2+4])
	}

	// Flip to dark mode -> first SVG background turns emerald (#10b981).
	dark.Set(true)
	tv.Settle(40)
	_, _, pix = tv.Harness.Readback()
	if pix[off1+1] <= pix[off1] {
		t.Fatalf("expected emerald dark-mode SVG pixel at (12,12), got RGBA=%v", pix[off1:off1+4])
	}
}
