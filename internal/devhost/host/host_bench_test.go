package host

import (
	"image"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
)

func buildHostBenchScene1000() (*scene.Scene, gpu.Resources) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 512, MaxPages: 4})
	gSlot, _ := maskAtlas.Alloc(10, 14, 1)
	pix := make([]byte, 10*14)
	for i := range pix {
		pix[i] = 240
	}
	maskAtlas.Put(gSlot, pix, 10)

	pCard, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.18, 0.21, 0.27, 1}})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
	pShadow, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.35}})

	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	for chunkIdx := range 10 {
		prims := make([]scene.Primitive, 0, 100)
		for j := range 50 {
			n := chunkIdx*50 + j
			x := float32((n % 25) * 75)
			y := float32((n / 25) * 52)
			prims = append(prims,
				scene.ShadowPrimitive(0, x, y, 64, 40, [4]float32{6, 6, 6, 6}, 6, 0, pShadow),
				scene.RectPrimitive(0, x, y, 64, 40, [4]float32{6, 6, 6, 6}, 0, pCard, 0),
			)
		}
		sc.AllocChunk(0, int32(chunkIdx), prims)
	}
	sc.AllocChunk(0, 100, []scene.Primitive{
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 20, 20, 10, 14, float32(gSlot.X), float32(gSlot.Y), float32(gSlot.W), float32(gSlot.H), 0, pInk),
	})

	return sc, gpu.Resources{MaskAtlas: maskAtlas}
}

func startBenchHost(b *testing.B, backend driver.Backend, gpuPref string) *Host {
	b.Helper()
	var dir, addr string
	if runtime.GOOS == "windows" {
		dir = b.TempDir()
		addr = "127.0.0.1:0"
	} else {
		var err error
		dir, err = os.MkdirTemp("/tmp", "edh-")
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = os.RemoveAll(dir) })
		addr = filepath.Join(dir, "s.sock")
	}

	h, err := New(Config{
		Backend: backend,
		Addr:    addr,
		SHMDir:  dir,
		GPUPref: gpuPref,
		AppName: "HostBench",
	})
	if err != nil {
		b.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- h.Run() }()
	b.Cleanup(func() {
		h.Quit()
		<-done
	})
	return h
}

func startBenchClient(b *testing.B, addr string, width, height int) (*client.Backend, gpu.Renderer) {
	b.Helper()
	cb := client.NewBackend(addr)
	ready := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ah := &clientAppHandler{readyCh: ready}
		if err := cb.Init(ah, driver.AppOptions{Name: "BenchClient"}); err != nil {
			ready <- err
			return
		}
		_ = cb.Run()
	}()
	if err := <-ready; err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		cb.Quit()
		<-done
	})

	var rr gpu.Renderer
	created := make(chan error, 1)
	clientOnMain(cb, func() {
		w, err := cb.NewWindow(&driver.WindowOptions{
			Title:   "Bench",
			Width:   width,
			Height:  height,
			Surface: true,
			Opacity: 1,
		}, &clientWinHandler{st: &testAppState{}, width: width, height: height})
		if err != nil {
			created <- err
			return
		}
		rr, err = w.Surface().(driver.RendererProvider).OpenRenderer("auto")
		if err != nil {
			created <- err
			return
		}
		w.Show()
		created <- nil
	})
	if err := <-created; err != nil {
		b.Fatal(err)
	}
	return cb, rr
}

func BenchmarkHostEndToEndSteady1000PrimsSoftware(b *testing.B) {
	const W, H = 1920, 1080
	mockB := mock.New()
	h := startBenchHost(b, mockB, "software")
	_, rr := startBenchClient(b, h.Addr(), W, H)

	sc, res := buildHostBenchScene1000()
	plan := sc.Compile(image.Rect(0, 0, W, H), 1, 0)
	if _, err := rr.Render(plan, res); err != nil {
		b.Fatal(err)
	}

	steady := *plan
	steady.FullDamage = false
	steady.BufferAge = 1
	steady.DamageRects = nil // pure steady state: empty damage measures IPC+SHM+Host+Renderer fixed cost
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

func benchmarkHostStateVaultPutGet(b *testing.B, size int) {
	mockB := mock.New()
	h := startBenchHost(b, mockB, "software")
	cb, _ := startBenchClient(b, h.Addr(), 320, 200)

	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte(i)
	}
	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := cb.StatePut("scene.bench", payload); err != nil {
			b.Fatal(err)
		}
		got, found, err := cb.StateGet("scene.bench")
		if err != nil || !found || len(got) != size {
			b.Fatalf("StateGet failed: found=%v len=%d err=%v", found, len(got), err)
		}
	}
}

func BenchmarkHostStateVaultPutGet1KB(b *testing.B) {
	benchmarkHostStateVaultPutGet(b, 1024)
}

func BenchmarkHostStateVaultPutGet256KB(b *testing.B) {
	benchmarkHostStateVaultPutGet(b, 256*1024)
}
