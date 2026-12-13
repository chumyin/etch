package rt

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

type fakeSoftwareHost struct {
	w, h, scale float64
	lastPix     []byte
	lastStride  int
	lastW       int
	lastH       int
	firstCalls  int
}

func (f *fakeSoftwareHost) Native() driver.SurfaceNative      { return driver.SurfaceNative{} }
func (f *fakeSoftwareHost) Size() (float64, float64, float64) { return f.w, f.h, f.scale }
func (f *fakeSoftwareHost) Caps() driver.HostCaps             { return 0 }
func (f *fakeSoftwareHost) RefreshRate() float64              { return 60 }
func (f *fakeSoftwareHost) Occluded() bool                    { return false }
func (f *fakeSoftwareHost) WideGamut() bool                   { return false }
func (f *fakeSoftwareHost) ShowsMaterial() bool               { return false }
func (f *fakeSoftwareHost) RequestFrame(driver.FrameUrgency)  {}
func (f *fakeSoftwareHost) FrameNow()                         {}
func (f *fakeSoftwareHost) SetFrameRate(float64)              {}
func (f *fakeSoftwareHost) SetResidency(driver.ResidencyTier) {}
func (f *fakeSoftwareHost) SetOpaque(bool)                    {}
func (f *fakeSoftwareHost) SetBackground(driver.Color)        {}
func (f *fakeSoftwareHost) FirstFrame()                       { f.firstCalls++ }
func (f *fakeSoftwareHost) PresentPixels(pix []byte, st, w, h int) {
	f.lastPix = append(f.lastPix[:0], pix...)
	f.lastStride, f.lastW, f.lastH = st, w, h
}

func TestSoftwareHostRendererSwizzlesBGRAAndSignalsFirstFrame(t *testing.T) {
	host := &fakeSoftwareHost{w: 4, h: 2, scale: 1}
	r := newSoftwareHostRenderer(host)
	defer r.Destroy()

	sc := &scene.GPUScene{
		Scale:        1,
		LayoutWidth:  4,
		LayoutHeight: 2,
		// Clear to pure opaque red (RGBA = 255, 0, 0, 255 -> BGRA = 0, 0, 255, 255).
		ClearColor: [4]float32{1, 0, 0, 1},
	}
	var comp gpu.RDGCompiler
	var plan gpu.RDGPlan
	comp.Compile(sc, r.Caps(), scene.CullCPU, geom.RectF{W: 4, H: 2}, &plan)

	if _, err := r.Render(sc, &plan, gpu.Resources{}); err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	if host.firstCalls != 1 {
		t.Fatalf("FirstFrame calls = %d, want 1", host.firstCalls)
	}
	if host.lastW != 4 || host.lastH != 2 || host.lastStride != 16 || len(host.lastPix) != 32 {
		t.Fatalf("unexpected presented geometry: %dx%d stride=%d len=%d", host.lastW, host.lastH, host.lastStride, len(host.lastPix))
	}
	if got := host.lastPix[:4]; got[0] != 0 || got[1] != 0 || got[2] != 255 || got[3] != 255 {
		t.Fatalf("pixel[0] BGRA = %v, want [0 0 255 255]", got)
	}

	// Second present must not call FirstFrame again; ResetSession resets it.
	if err := r.Present(); err != nil {
		t.Fatalf("second Present failed: %v", err)
	}
	if host.firstCalls != 1 {
		t.Fatalf("FirstFrame calls after second Present = %d, want 1", host.firstCalls)
	}
	r.ResetSession()
	if err := r.Present(); err != nil {
		t.Fatalf("Present after ResetSession failed: %v", err)
	}
	if host.firstCalls != 2 {
		t.Fatalf("FirstFrame calls after ResetSession = %d, want 2", host.firstCalls)
	}
}
