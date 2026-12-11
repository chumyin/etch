package gpu

import (
	"math"
	"strings"
	"testing"
)

func TestBuildPortableCustomShadersEmitExactSDFMath(t *testing.T) {
	t.Parallel()
	desc := MaterialDesc{
		Name:           "parity_mat",
		PortableSource: "return frag.color;",
	}
	builders := []struct {
		name string
		src  string
	}{
		{"MSL", BuildPortableCustomMSL(desc)},
		{"GLSL", BuildPortableCustomGLSL(desc)},
		{"HLSL", BuildPortableCustomHLSL(desc)},
	}
	for _, b := range builders {
		if strings.Contains(b.src, "2.6") {
			t.Fatalf("%s still contains legacy L^2.6 squircle exponent", b.name)
		}
		if !strings.Contains(b.src, "0.70710678") {
			t.Fatalf("%s missing bevel 0.70710678 constant", b.name)
		}
		if !strings.Contains(b.src, "0.25") || !strings.Contains(b.src, "u2") {
			t.Fatalf("%s missing L^4 normalized squircle formula", b.name)
		}
		if !strings.Contains(b.src, "0.001") {
			t.Fatalf("%s missing tiny-radius guard", b.name)
		}
		if !strings.Contains(b.src, "_etch_sd_rounded_box4_ext") {
			t.Fatalf("%s missing _etch_sd_rounded_box4_ext", b.name)
		}
	}
}

// evalAOTSDRoundedBox4Ext mirrors the AOT-emitted _etch_sd_rounded_box4_ext math in Go.
func evalAOTSDRoundedBox4Ext(px, py, bx, by float32, r [4]float32, isSquircle, isBevel bool) float32 {
	rx0, rx1 := r[0], r[3]
	if px >= 0 {
		rx0, rx1 = r[1], r[2]
	}
	rad := rx0
	if py >= 0 {
		rad = rx1
	}
	rad = min(max(rad, 0), min(bx, by))
	qx, qy := float32(math.Abs(float64(px)))-bx+rad, float32(math.Abs(float64(py)))-by+rad
	mx, my := max(qx, 0), max(qy, 0)
	if rad <= 0.001 {
		return float32(math.Hypot(float64(mx), float64(my))) + min(max(qx, qy), 0)
	}
	boxD := min(max(qx, qy), 0)
	if isBevel {
		if qx > 0 && qy > 0 {
			return (mx + my - rad) * 0.70710678
		}
		return float32(math.Hypot(float64(mx), float64(my))) + boxD - rad
	}
	if isSquircle {
		if qx > 0 && qy > 0 {
			ux, uy := mx/rad, my/rad
			u2x, u2y := ux*ux, uy*uy
			return float32(math.Pow(float64(u2x*u2x+u2y*u2y), 0.25))*rad + boxD - rad
		}
		return float32(math.Hypot(float64(mx), float64(my))) + boxD - rad
	}
	return float32(math.Hypot(float64(mx), float64(my))) + boxD - rad
}

func TestAOTSDRoundedBox4ExtGeometrySanity(t *testing.T) {
	t.Parallel()
	r := [4]float32{10, 10, 10, 10}
	// Edge midpoint (q.x <= 0, q.y > 0) must be negative inside the box for bevel & squircle.
	if d := evalAOTSDRoundedBox4Ext(0, 19, 20, 20, r, false, true); math.Abs(float64(d)-(-1)) > 1e-4 {
		t.Fatalf("bevel edge midpoint d=%v, want -1", d)
	}
	if d := evalAOTSDRoundedBox4Ext(0, 19, 20, 20, r, true, false); math.Abs(float64(d)-(-1)) > 1e-4 {
		t.Fatalf("squircle edge midpoint d=%v, want -1", d)
	}
	// Bevel corner diagonal midpoint (q.x = q.y = rad/2) lies exactly on bevel line d = 0.
	if d := evalAOTSDRoundedBox4Ext(15, 15, 20, 20, r, false, true); math.Abs(float64(d)) > 1e-4 {
		t.Fatalf("bevel diagonal midpoint d=%v, want 0", d)
	}
	// Squircle L^4 corner: (u_x^4 + u_y^4)^(1/4) = 1 => at ux=uy=2^(-1/4), d = 0.
	uZero := float32(math.Pow(0.5, 0.25)) * 10
	if d := evalAOTSDRoundedBox4Ext(10+uZero, 10+uZero, 20, 20, r, true, false); math.Abs(float64(d)) > 1e-4 {
		t.Fatalf("squircle L^4 zero-level corner d=%v, want 0", d)
	}
}

func TestBuildPortableCustomShadersEmitExactYCbCrParity(t *testing.T) {
	t.Parallel()
	desc := MaterialDesc{
		Name:           "yuv_parity_mat",
		PortableSource: "return etch_sample_nv12(frag.uv, 2, false);",
	}
	builders := []struct {
		name string
		src  string
	}{
		{"MSL", BuildPortableCustomMSL(desc)},
		{"GLSL", BuildPortableCustomGLSL(desc)},
		{"HLSL", BuildPortableCustomHLSL(desc)},
	}
	required := []string{
		"128.0 / 255.0", // limited-range chroma centering (NOT u - 0.5)
		"16.0 / 255.0",
		"255.0 / 219.0",
		"255.0 / 224.0",
		"1.402",      // BT.601 Cr->R
		"0.34413629", // BT.601 Cb->G
		"1.4746",     // BT.2020 Cr->R
		"0.16455313", // BT.2020 Cb->G
		"1.8814",     // BT.2020 Cb->B
		"1.5748",     // BT.709 Cr->R
		"0.18732427", // BT.709 Cb->G
		"1.8556",     // BT.709 Cb->B
		"int colorSpace",
		"bool bt709",
	}
	for _, b := range builders {
		for _, tok := range required {
			if !strings.Contains(b.src, tok) {
				t.Fatalf("%s missing YCbCr parity token %q", b.name, tok)
			}
		}
	}
}
