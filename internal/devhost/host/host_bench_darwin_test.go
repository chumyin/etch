//go:build darwin

package host

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
)

type metalMockBackend struct {
	*mock.Backend
	dev *metal.Device
}

func (b *metalMockBackend) NewWindow(opts *driver.WindowOptions, h driver.WindowHandler) (driver.Window, error) {
	w, err := b.Backend.NewWindow(opts, h)
	if err != nil {
		return nil, err
	}
	return &metalMockWindow{Window: w, dev: b.dev, width: max(opts.Width, 1), height: max(opts.Height, 1)}, nil
}

type metalMockWindow struct {
	driver.Window
	dev           *metal.Device
	width, height int
}

func (w *metalMockWindow) Surface() driver.Surface {
	s := w.Window.Surface()
	if s == nil {
		return nil
	}
	return &metalMockSurface{Surface: s, dev: w.dev, width: w.width, height: w.height}
}

type metalMockSurface struct {
	driver.Surface
	dev           *metal.Device
	width, height int
}

func (s *metalMockSurface) OpenRenderer(string) (gpu.Renderer, error) {
	return metal.NewOffscreenRenderer(s.dev, s.width, s.height, 1)
}

func BenchmarkHostEndToEndSteady1000PrimsMetal(b *testing.B) {
	dev, err := metal.NewDevice()
	if err != nil {
		b.Skipf("metal device unavailable: %v", err)
	}
	defer dev.Close()

	const W, H = 1920, 1080
	h := startBenchHost(b, &metalMockBackend{Backend: mock.New(), dev: dev}, "metal")
	_, rr := startBenchClient(b, h.Addr(), W, H)

	sc, res := buildHostBenchScene1000()
	plan := sc.Compile(image.Rect(0, 0, W, H), 1, 0)
	if _, err := rr.Render(plan, res); err != nil {
		b.Fatal(err)
	}

	steady := *plan
	steady.FullDamage = false
	steady.BufferAge = 1
	steady.DamageRects = []image.Rectangle{image.Rect(0, 0, W, H)}
	steady.LayersDirty = false
	steady.LayerDirty = nil
	steady.SlabReallocated = false
	steady.SlabDirty = nil
	steady.ParamDirty = nil
	steady.ClipsDirty = false
	steady.BrushDirty = nil
	steady.StopsDirty = false
	steady.Transforms3DDirty = false

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := rr.Render(&steady, res); err != nil {
			b.Fatal(err)
		}
	}
}
