package gpu

import (
	"errors"
	"image"
	"runtime"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
)

type stubHost struct {
	w, h, scale float64
	native      driver.SurfaceNative
}

func (s *stubHost) Caps() driver.HostCaps               { return 0 }
func (s *stubHost) Native() driver.SurfaceNative        { return s.native }
func (s *stubHost) Size() (float64, float64, float64)   { return s.w, s.h, s.scale }
func (s *stubHost) RefreshRate() float64                { return 60 }
func (s *stubHost) Occluded() bool                      { return false }
func (s *stubHost) WideGamut() bool                     { return false }
func (s *stubHost) ShowsMaterial() bool                 { return false }
func (s *stubHost) RequestFrame(driver.FrameUrgency)    {}
func (s *stubHost) FrameNow()                           {}
func (s *stubHost) SetFrameRate(float64)                {}
func (s *stubHost) SetResidency(driver.ResidencyTier)   {}
func (s *stubHost) SetBackground(driver.Color)          {}
func (s *stubHost) SetOpaque(bool)                      {}
func (s *stubHost) FirstFrame()                         {}
func (s *stubHost) PresentPixels([]byte, int, int, int) {}

func TestOpenSoftwareAndFallback(t *testing.T) {
	host := &stubHost{w: 100, h: 50, scale: 2}

	for _, envVal := range []string{"0", "software", "off"} {
		t.Setenv("ETCH_GPU", envVal)
		r, err := Open(host)
		if err != nil {
			t.Fatalf("Open(%q): %v", envVal, err)
		}
		if got := r.Caps().Backend; got != gpu.BackendSoftware {
			t.Fatalf("Open(%q) backend = %v, want software", envVal, got)
		}
		r.Destroy()
	}

	// Missing native handles under auto cleanly falls back to software.
	for _, pref := range []string{"", "auto"} {
		r, err := OpenWithPreference(host, pref)
		if err != nil {
			t.Fatalf("OpenWithPreference(%q): %v", pref, err)
		}
		if got := r.Caps().Backend; got != gpu.BackendSoftware {
			t.Fatalf("OpenWithPreference(%q) without native handle = %v, want software", pref, got)
		}
		r.Destroy()
	}

	// Explicit hardware or unknown preferences fail fast without silent software fallback.
	for _, pref := range []string{"metal", "vulkan", "d3d11", "bogus"} {
		r, err := OpenWithPreference(host, pref)
		if err == nil {
			if r != nil {
				r.Destroy()
			}
			t.Fatalf("OpenWithPreference(%q) with missing handle/unknown pref succeeded, want error", pref)
		}
	}
	if _, err := OpenWithPreference(nil, "metal"); err == nil {
		t.Fatal("OpenWithPreference(nil, metal) succeeded, want error")
	}
	if _, err := OpenOffscreen("unknown_backend", 32, 32, 1); err == nil {
		t.Fatal("OpenOffscreen(unknown_backend) succeeded, want error")
	}

	// Nil host also falls back cleanly.
	rNil, err := Open(nil)
	if err != nil {
		t.Fatalf("Open(nil): %v", err)
	}
	if rNil.Caps().Backend != gpu.BackendSoftware {
		t.Fatalf("Open(nil) = %v, want software", rNil.Caps().Backend)
	}
	rNil.Destroy()
}

func TestOpenOffscreenBackends(t *testing.T) {
	rSW, err := OpenOffscreen("software", 32, 32, 1)
	if err != nil {
		t.Fatalf("OpenOffscreen(software): %v", err)
	}
	if rSW.Caps().Backend != gpu.BackendSoftware {
		t.Fatalf("backend = %v, want software", rSW.Caps().Backend)
	}
	rSW.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 32, 32, [4]float32{}, 0, scene.PackRGBA8(100, 150, 200, 255)),
	})
	plan := sc.Compile(image.Rect(0, 0, 32, 32), 1, 0)

	if runtime.GOOS == "darwin" {
		for _, pref := range []string{"auto", "metal", "vulkan"} {
			r, err := OpenOffscreen(pref, 32, 32, 1)
			if err != nil {
				if pref == "vulkan" && errors.Is(err, driver.ErrUnsupported) {
					continue
				}
				t.Fatalf("OpenOffscreen(%q): %v", pref, err)
			}
			wantBackend := gpu.BackendMetal
			if pref == "vulkan" {
				wantBackend = gpu.BackendVulkan
			}
			if got := r.Caps().Backend; got != wantBackend {
				t.Fatalf("OpenOffscreen(%q) backend = %v, want %v", pref, got, wantBackend)
			}
			if _, err := r.Render(plan, gpu.Resources{}); err != nil {
				t.Fatalf("Render(%q): %v", pref, err)
			}
			rr, ok := r.(gpu.ReadbackRenderer)
			if !ok {
				t.Fatalf("OpenOffscreen(%q) does not implement ReadbackRenderer", pref)
			}
			pix := make([]byte, 32*32*4)
			if _, _, _, ok := rr.Readback(pix); !ok {
				t.Fatalf("Readback(%q) failed", pref)
			}
			r.Destroy()
		}
	}
}

type providerHost struct {
	stubHost
	gotPref  string
	renderer gpu.Renderer
}

func (h *providerHost) OpenRenderer(pref string) (gpu.Renderer, error) {
	h.gotPref = pref
	return h.renderer, nil
}

func TestOpenRendererProvider(t *testing.T) {
	custom := software.NewRenderer(16, 16, 1)
	defer custom.Destroy()

	h := &providerHost{
		stubHost: stubHost{w: 16, h: 16, scale: 1},
		renderer: custom,
	}
	r, err := OpenWithPreference(h, "mtl")
	if err != nil {
		t.Fatalf("OpenWithPreference(provider): %v", err)
	}
	if r != custom {
		t.Fatalf("OpenWithPreference returned %T, want custom provider renderer", r)
	}
	if h.gotPref != "metal" {
		t.Fatalf("provider received pref %q, want %q", h.gotPref, "metal")
	}
}
