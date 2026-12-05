package icon_test

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func approxEq(a, b, tol float32) bool {
	return math.Abs(float64(a-b)) <= float64(tol)
}

func TestParsePathCommandsAndEdgeCases(t *testing.T) {
	t.Parallel()
	// Empty / whitespace-only returns nil slice without error.
	if cmds, err := icon.ParsePath("   \t\n "); err != nil || len(cmds) != 0 {
		t.Fatalf("empty ParsePath = (%v, %v), want (nil, nil)", cmds, err)
	}

	// M/m with implicit repeated coordinates -> L/l, plus H/h, V/v, Z/z.
	cmds, err := icon.ParsePath("M 10 20 30 40 m 5-5 10 10 H50 h10 V80 v-10 z")
	if err != nil {
		t.Fatalf("ParsePath M/L/H/V/Z failed: %v", err)
	}
	want := []paint.PathCmd{
		{Op: paint.PathMove, X0: 10, Y0: 20},
		{Op: paint.PathLine, X0: 30, Y0: 40},
		{Op: paint.PathMove, X0: 35, Y0: 35},
		{Op: paint.PathLine, X0: 45, Y0: 45},
		{Op: paint.PathLine, X0: 50, Y0: 45},
		{Op: paint.PathLine, X0: 60, Y0: 45},
		{Op: paint.PathLine, X0: 60, Y0: 80},
		{Op: paint.PathLine, X0: 60, Y0: 70},
		{Op: paint.PathClose},
	}
	if len(cmds) != len(want) {
		t.Fatalf("len(cmds) = %d, want %d (%+v)", len(cmds), len(want), cmds)
	}
	for i := range want {
		if cmds[i].Op != want[i].Op || !approxEq(cmds[i].X0, want[i].X0, 1e-5) || !approxEq(cmds[i].Y0, want[i].Y0, 1e-5) {
			t.Fatalf("cmd[%d] = %+v, want %+v", i, cmds[i], want[i])
		}
	}

	// Adjacent decimals, adjacent signs, and scientific notation.
	cmds, err = icon.ParsePath("M-1.5.5 L1e1,2.5E-1 l-.5+1.5e1")
	if err != nil {
		t.Fatalf("ParsePath numbers failed: %v", err)
	}
	if len(cmds) != 3 {
		t.Fatalf("len(cmds) = %d, want 3", len(cmds))
	}
	if !approxEq(cmds[0].X0, -1.5, 1e-5) || !approxEq(cmds[0].Y0, 0.5, 1e-5) {
		t.Fatalf("cmd[0] = %+v, want (-1.5, 0.5)", cmds[0])
	}
	if !approxEq(cmds[1].X0, 10, 1e-5) || !approxEq(cmds[1].Y0, 0.25, 1e-5) {
		t.Fatalf("cmd[1] = %+v, want (10, 0.25)", cmds[1])
	}
	if !approxEq(cmds[2].X0, 9.5, 1e-5) || !approxEq(cmds[2].Y0, 15.25, 1e-5) {
		t.Fatalf("cmd[2] = %+v, want (9.5, 15.25)", cmds[2])
	}

	// C/c and smooth S/s reflection (plus non-reflection after Z).
	cmds, err = icon.ParsePath("M0 0 C2 4 6 8 10 10 S18 14 20 10 s4-4 10 0 Z L5 5 S12 8 15 10")
	if err != nil {
		t.Fatalf("ParsePath C/S failed: %v", err)
	}
	if len(cmds) != 7 {
		t.Fatalf("len(cmds) = %d, want 7 (%+v)", len(cmds), cmds)
	}
	// S after C(6,8 -> 10,10) reflects (6,8) across (10,10) -> (14,12).
	if cmds[2].Op != paint.PathCubic || !approxEq(cmds[2].X0, 14, 1e-5) || !approxEq(cmds[2].Y0, 12, 1e-5) {
		t.Fatalf("reflected S c1 = (%v,%v), want (14,12)", cmds[2].X0, cmds[2].Y0)
	}
	// s after S(18,14 -> 20,10) reflects (18,14) across (20,10) -> (22,6); c2=(24,6), end=(30,10).
	if cmds[3].Op != paint.PathCubic || !approxEq(cmds[3].X0, 22, 1e-5) || !approxEq(cmds[3].Y0, 6, 1e-5) ||
		!approxEq(cmds[3].X1, 24, 1e-5) || !approxEq(cmds[3].Y1, 6, 1e-5) ||
		!approxEq(cmds[3].X2, 30, 1e-5) || !approxEq(cmds[3].Y2, 10, 1e-5) {
		t.Fatalf("relative s = %+v", cmds[3])
	}
	// S after L(5,5) uses current point (5,5) as c1.
	if cmds[6].Op != paint.PathCubic || !approxEq(cmds[6].X0, 5, 1e-5) || !approxEq(cmds[6].Y0, 5, 1e-5) {
		t.Fatalf("S after L c1 = (%v,%v), want (5,5)", cmds[6].X0, cmds[6].Y0)
	}

	// Q/q and smooth T/t reflection.
	cmds, err = icon.ParsePath("M0 0 Q5 10 10 0 T20 0 t10 0 L40 5 T50 5")
	if err != nil {
		t.Fatalf("ParsePath Q/T failed: %v", err)
	}
	if len(cmds) != 6 {
		t.Fatalf("len(cmds) = %d, want 6", len(cmds))
	}
	// T after Q(5,10 -> 10,0) reflects -> (15, -10).
	if cmds[2].Op != paint.PathQuad || !approxEq(cmds[2].X0, 15, 1e-5) || !approxEq(cmds[2].Y0, -10, 1e-5) {
		t.Fatalf("T reflected control = (%v,%v), want (15,-10)", cmds[2].X0, cmds[2].Y0)
	}
	// t after T(15,-10 -> 20,0) reflects -> (25, 10), end (30, 0).
	if cmds[3].Op != paint.PathQuad || !approxEq(cmds[3].X0, 25, 1e-5) || !approxEq(cmds[3].Y0, 10, 1e-5) ||
		!approxEq(cmds[3].X1, 30, 1e-5) || !approxEq(cmds[3].Y1, 0, 1e-5) {
		t.Fatalf("relative t = %+v", cmds[3])
	}
	// T after L(40,5) uses (40,5).
	if cmds[5].Op != paint.PathQuad || !approxEq(cmds[5].X0, 40, 1e-5) || !approxEq(cmds[5].Y0, 5, 1e-5) {
		t.Fatalf("T after L control = (%v,%v), want (40,5)", cmds[5].X0, cmds[5].Y0)
	}

	// Z resets current point to subpath start for subsequent relative commands.
	cmds, err = icon.ParsePath("M10 10 L20 10 L20 20 Z l5 5")
	if err != nil {
		t.Fatalf("ParsePath Z reset failed: %v", err)
	}
	last := cmds[len(cmds)-1]
	if last.Op != paint.PathLine || !approxEq(last.X0, 15, 1e-5) || !approxEq(last.Y0, 15, 1e-5) {
		t.Fatalf("line after Z = %+v, want (15,15)", last)
	}
}

func TestParsePathArcAndCompactFlags(t *testing.T) {
	t.Parallel()
	// Compact arc flags: a5 5 0 0110 0 -> rx=5, ry=5, rot=0, largeArc=0, sweep=1, dx=10, dy=0.
	// From (2, 12) to (12, 12) is a semicircle of radius 5 centered at (7, 12), sweeping clockwise (top half in Y-down, minY=7).
	cmds, err := icon.ParsePath("M2 12 a5 5 0 0110 0")
	if err != nil {
		t.Fatalf("ParsePath compact arc failed: %v", err)
	}
	if len(cmds) != 3 { // Move + 2 90-deg cubics for 180-deg semicircle
		t.Fatalf("len(cmds) = %d, want 3 (%+v)", len(cmds), cmds)
	}
	if cmds[1].Op != paint.PathCubic || cmds[2].Op != paint.PathCubic {
		t.Fatalf("expected cubic segments for arc, got %+v", cmds)
	}
	// Midpoint between the two cubics should be the apex (7, 7).
	if !approxEq(cmds[1].X2, 7, 1e-4) || !approxEq(cmds[1].Y2, 7, 1e-4) {
		t.Fatalf("arc midpoint = (%v, %v), want (7, 7)", cmds[1].X2, cmds[1].Y2)
	}
	// Endpoint must match (12, 12) exactly.
	if !approxEq(cmds[2].X2, 12, 1e-5) || !approxEq(cmds[2].Y2, 12, 1e-5) {
		t.Fatalf("arc endpoint = (%v, %v), want (12, 12)", cmds[2].X2, cmds[2].Y2)
	}

	// Elliptical arc with rotation, zero-radii line fallback, and undersized radii scaling.
	cmds, err = icon.ParsePath("M0 0 A0 5 0 0 0 10 10 A2 2 30 1 1 20 10 A10 5 45 0 0 20 10")
	if err != nil {
		t.Fatalf("ParsePath arc fallbacks failed: %v", err)
	}
	if cmds[1].Op != paint.PathLine || !approxEq(cmds[1].X0, 10, 1e-5) || !approxEq(cmds[1].Y0, 10, 1e-5) {
		t.Fatalf("zero-rx arc should emit LineTo(10,10), got %+v", cmds[1])
	}
	// Last arc has coincident endpoints (20,10)->(20,10) so it emits no segments; previous ends at (20,10).
	last := cmds[len(cmds)-1]
	if last.Op != paint.PathCubic || !approxEq(last.X2, 20, 1e-5) || !approxEq(last.Y2, 10, 1e-5) {
		t.Fatalf("last arc segment = %+v, want end (20,10)", last)
	}
}

func TestParsePathErrorsAndMustParse(t *testing.T) {
	t.Parallel()
	badPaths := []string{
		"L10 10",                // must start with M/m
		"M10",                   // truncated M
		"M0 0 X10 10",           // unknown command
		"M0 0 C1 2 3 4",         // truncated C
		"M0 0 A5 5 0 2 0 10 10", // invalid arc flag '2'
		"M0 0 A5 5 0 0",         // truncated arc
		"M. 10",                 // bare dot
		"M1e 10",                // incomplete exponent
		"M0 0,",                 // trailing comma
		"M0 0 Z 10",             // trailing number after Z
	}
	for _, d := range badPaths {
		if _, err := icon.ParsePath(d); err == nil {
			t.Errorf("ParsePath(%q) succeeded, expected error", d)
		}
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("MustParsePath on invalid path did not panic")
			}
		}()
		icon.MustParsePath("X 1 2")
	}()
}

func countNonZeroPixels(pix []byte, x0, y0, x1, y1, strideW int) int {
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := (y*strideW + x) * 4
			if pix[off] > 0 || pix[off+1] > 0 || pix[off+2] > 0 || pix[off+3] > 0 {
				n++
			}
		}
	}
	return n
}

func TestOpen1DStrokePathsSoftwareRender(t *testing.T) {
	t.Parallel()
	horiz := icon.StrokeDef("horiz", 24, 2, "M4 12 H20")
	vert := icon.StrokeDef("vert", 24, 2, "M12 4 V20")

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Px(64), ui.Px(32)).Gap(8).Body(func() {
			icon.Icon(c, horiz, icon.IconOpts{Size: 24, Color: ui.Hex(0xFF0000)})
			icon.Icon(c, vert, icon.IconOpts{Size: 24, Color: ui.Hex(0x00FF00)})
		})
	}, uitest.TestViewOptions{Width: 64, Height: 32, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	w, _, pix := tv.Readback()
	// Horizontal line occupies x=[4..20], y~12 in first 24x24 icon.
	horizCount := countNonZeroPixels(pix, 4, 10, 20, 15, w)
	if horizCount < 14 {
		t.Fatalf("horizontal open stroke pixels = %d, want >= 14", horizCount)
	}
	// Vertical line occupies x~[32+12]=44, y=[4..20] in second 24x24 icon.
	vertCount := countNonZeroPixels(pix, 42, 4, 47, 20, w)
	if vertCount < 14 {
		t.Fatalf("vertical open stroke pixels = %d, want >= 14", vertCount)
	}
}

func TestAllCatalogIconsAndImageRender(t *testing.T) {
	t.Parallel()
	catalog := []icon.Def{
		icon.Crosshair,
		icon.Layers,
		icon.Cpu,
		icon.Activity,
		icon.Sliders,
		icon.Database,
		icon.Refresh,
		icon.Close,
		icon.ChevronRight,
		icon.ChevronDown,
		icon.Play,
		icon.Pause,
		icon.Record,
		icon.StepForward,
		icon.Trash,
		icon.Camera,
		icon.ZoomIn,
		icon.ZoomOut,
		icon.Maximize,
		icon.Zap,
		icon.AlertTriangle,
		icon.Flame,
		icon.Search,
		icon.Pin,
		icon.ExternalLink,
		icon.Copy,
		icon.Check,
		icon.RotateCcw,
		icon.PanelRight,
		icon.AppWindow,
		icon.LayoutGrid,
		icon.Eye,
		icon.EyeOff,
		icon.Film,
		icon.Grid,
		icon.ArrowRight,
		icon.Target,
		icon.Radio,
	}

	const cols = 8
	const cell = 32
	rows := (len(catalog) + cols - 1) / cols
	viewW := cols * cell
	viewH := (rows + 1) * cell // extra row for custom aspect-fit & FillDef tests

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(float32(viewW)), ui.Px(float32(viewH))).Body(func() {
			for r := range rows {
				ui.Row(c).Size(ui.Px(float32(viewW)), ui.Px(cell)).Body(func() {
					for colIdx := range cols {
						idx := r*cols + colIdx
						if idx >= len(catalog) {
							break
						}
						def := catalog[idx]
						icon.Icon(c, def, icon.IconOpts{
							Size:   cell,
							Color:  ui.Hex(0xE2E8F0),
							Label:  def.Name,
							TestID: "icon-" + def.Name,
						})
					}
				})
			}
			// Bottom row: non-square aspect-fit Icon + FillDef + default-color Icon.
			ui.Row(c).Size(ui.Px(float32(viewW)), ui.Px(cell)).Body(func() {
				// Non-square box 64x32 should center 24x24 icon at x=[16..48].
				icon.Icon(c, icon.Check, icon.IconOpts{
					Size: 32,
				}).Size(ui.Px(64), ui.Px(32))
				// FillDef helper check.
				filled := icon.FillDef("tri", 24, "M4 4 H20 V20 Z")
				icon.Icon(c, filled, icon.IconOpts{Size: 32, Color: ui.Hex(0x38BDF8)})
			})
		})
	}, uitest.TestViewOptions{Width: viewW, Height: viewH, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	w, h, pix := tv.Readback()
	if w != viewW || h != viewH {
		t.Fatalf("readback size = %dx%d, want %dx%d", w, h, viewW, viewH)
	}

	// Verify every catalog icon rendered non-zero pixels in its 32x32 cell.
	for idx, def := range catalog {
		r := idx / cols
		c := idx % cols
		x0, y0 := c*cell, r*cell
		nz := countNonZeroPixels(pix, x0, y0, x0+cell, y0+cell, w)
		if nz == 0 {
			t.Errorf("icon %q (%d) rendered 0 non-zero pixels in cell (%d,%d)", def.Name, idx, x0, y0)
		}
		// Record must have both filled center dot at (16,16) and outer ring around r~12 (x=28).
		if def.Name == "record" {
			centerOff := ((y0+16)*w + (x0 + 16)) * 4
			if pix[centerOff+3] == 0 {
				t.Errorf("record icon center dot is transparent at (%d,%d)", x0+16, y0+16)
			}
			ringNZ := countNonZeroPixels(pix, x0+26, y0+14, x0+30, y0+18, w)
			if ringNZ == 0 {
				t.Errorf("record icon outer ring missing near right edge")
			}
		}
	}

	// Verify non-square aspect-fit Check icon centered at x=0..64 (center around x=32).
	botY := rows * cell
	aspectNZ := countNonZeroPixels(pix, 16, botY, 48, botY+32, w)
	if aspectNZ == 0 {
		t.Fatal("non-square aspect-fit icon rendered 0 pixels in center region")
	}

	// Verify FillDef triangle cell (x=64..96).
	fillNZ := countNonZeroPixels(pix, 68, botY+4, 92, botY+28, w)
	if fillNZ == 0 {
		t.Fatal("FillDef icon rendered 0 pixels")
	}

	// Verify Accessibility nodes emitted for labeled icons.
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree")
	}
	foundCrosshair := false
	for _, nd := range tree.Nodes {
		if nd.TestID == "icon-crosshair" && nd.Role == input.RoleImage && nd.Label == "crosshair" {
			foundCrosshair = true
		}
	}
	if !foundCrosshair {
		t.Fatal("missing expected AccessNode for icon-crosshair")
	}

	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("AuditParity failed: %v", err)
	}
}

func TestImageComponentRender(t *testing.T) {
	t.Parallel()
	imgState := ui.NewState(gpu.ImageHandle{})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Px(80), ui.Px(40)).Gap(8).Body(func() {
			h := imgState.Get(c)
			icon.Image(c, h, icon.ImageOpts{
				W:      32,
				H:      32,
				Radius: 4,
				Tint:   ui.Hex(0xFFFFFF),
				UV:     geom.RectF{X: 0, Y: 0, W: 1, H: 1},
				Label:  "Test Image",
				TestID: "test-image",
			})
			icon.Image(c, h, icon.ImageOpts{
				Size: 24,
				Tint: ui.Hex(0x80FF80),
			})
		})
	}, uitest.TestViewOptions{Width: 80, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	imgPix := make([]byte, 4*4*4)
	for i := range 16 {
		imgPix[i*4+0] = 240
		imgPix[i*4+1] = 120
		imgPix[i*4+2] = 60
		imgPix[i*4+3] = 255
	}
	imgHandle, ok := tv.Harness.Runtime.Images.AllocHandle(4, 4, 16, gpu.FormatRGBA8Premul, imgPix)
	if !ok {
		t.Fatal("AllocHandle failed")
	}
	imgState.Set(imgHandle)

	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	w, _, pix := tv.Readback()
	imgNZ := countNonZeroPixels(pix, 4, 4, 28, 28, w)
	if imgNZ < 20*20 {
		t.Fatalf("Image component rendered only %d pixels, expected >= 400", imgNZ)
	}
	tintedNZ := countNonZeroPixels(pix, 42, 2, 62, 22, w)
	if tintedNZ < 16*16 {
		t.Fatalf("second Image component rendered only %d pixels, expected >= 256", tintedNZ)
	}

	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree")
	}
	foundImage := false
	for _, nd := range tree.Nodes {
		if nd.TestID == "test-image" && nd.Role == input.RoleImage && nd.Label == "Test Image" {
			foundImage = true
		}
	}
	if !foundImage {
		t.Fatal("missing expected AccessNode for test-image")
	}
}

func TestSVGAndIconFromSVG(t *testing.T) {
	t.Parallel()
	doc := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><rect x="2" y="2" width="20" height="20" rx="3" fill="#ff0000"/></svg>`))
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Px(80), ui.Px(36)).Pad(ui.PadAll(4)).Gap(8).Body(func() {
			icon.SVG(c, doc, ui.SVGOpts{
				W:      24,
				H:      24,
				Label:  "Doc Logo",
				TestID: "icon-svg",
			})
			icon.IconFromSVG(c, doc, icon.IconOpts{
				Size:   24,
				Color:  ui.Hex(0x22c55e),
				Label:  "Tinted Icon",
				TestID: "icon-svg-tinted",
			})
		})
	}, uitest.TestViewOptions{Width: 80, Height: 36, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(30)

	w, _, pix := tv.Readback()
	// First icon at (4..28, 4..28) -> red
	c1 := (16*w + 16) * 4
	if pix[c1] < 200 || pix[c1+1] > 40 {
		t.Fatalf("expected red original SVG at (16,16), got RGBA=%v", pix[c1:c1+4])
	}
	// Second tinted icon at (36..60, 4..28) -> green (#22c55e)
	c2 := (16*w + 48) * 4
	if pix[c2+1] <= pix[c2] || pix[c2+1] <= pix[c2+2] {
		t.Fatalf("expected green tinted IconFromSVG at (48,16), got RGBA=%v", pix[c2:c2+4])
	}

	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	seen1, seen2 := false, false
	for _, nd := range tree.Nodes {
		if nd.TestID == "icon-svg" && nd.Role == input.RoleImage && nd.Label == "Doc Logo" {
			seen1 = true
		}
		if nd.TestID == "icon-svg-tinted" && nd.Role == input.RoleImage && nd.Label == "Tinted Icon" {
			seen2 = true
		}
	}
	if !seen1 || !seen2 {
		t.Fatalf("missing accessibility nodes: seen1=%v seen2=%v", seen1, seen2)
	}
}
