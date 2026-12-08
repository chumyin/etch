//go:build darwin

package metal

import (
	"image"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	c0rt "github.com/ekesti/c0/rt"
)

func TestMetalIOSurfaceZeroCopyRoundtripAndRetire(t *testing.T) {
	t.Parallel()
	dev, err := SharedDevice()
	if err != nil {
		t.Fatalf("SharedDevice: %v", err)
	}
	if dev.MTLDevice() == 0 || dev.MTLCommandQueue() == 0 {
		t.Fatal("expected non-zero MTLDevice and MTLCommandQueue")
	}

	// 1. Producer IOSurfaceOffscreenRenderer renders red box into IOSurface-backed target.
	vpOff := image.Rect(0, 0, 32, 32)
	rOff, err := NewIOSurfaceOffscreenRenderer(dev, vpOff.Dx(), vpOff.Dy(), 1)
	if err != nil {
		t.Fatalf("NewIOSurfaceOffscreenRenderer: %v", err)
	}
	defer rOff.Destroy()

	scOff := scene.NewScene(nil)
	scOff.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 32, 32, [4]float32{}, 0, scene.PackRGBA8(210, 50, 90, 255)),
	})
	if _, err := rOff.Render(scOff.Compile(vpOff, 1, 0), gpu.Resources{}); err != nil {
		t.Fatalf("rOff.Render: %v", err)
	}
	if err := rOff.Present(); err != nil {
		t.Fatalf("rOff.Present: %v", err)
	}
	desc, ok := rOff.ExportOffscreenTexture()
	if !ok || desc.Kind != gpu.ExternalHandleIOSurface || desc.Handle == 0 || desc.Handle != rOff.OffscreenIOSurface() {
		t.Fatalf("unexpected ExportOffscreenTexture from IOSurface renderer: ok=%v desc=%+v surf=%x", ok, desc, rOff.OffscreenIOSurface())
	}

	// 2. Host Metal renderer samples that IOSurface zero-copy.
	vpHost := image.Rect(0, 0, 64, 64)
	rHost, err := NewOffscreenRenderer(dev, vpHost.Dx(), vpHost.Dy(), 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer rHost.Destroy()

	reg := gpu.NewTextureRegistry()
	defer reg.Close()
	texH, ok := reg.Register(desc)
	if !ok {
		t.Fatal("Register IOSurface failed")
	}

	scHost := scene.NewScene(nil)
	scHost.AllocChunk(0, 0, []scene.Primitive{
		scene.ExternalImagePrimitiveRounded(0, texH.ID, 8, 8, 32, 32, 0, 0, 1, 1, [4]float32{}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest).WithInlineColor(scene.PackRGBA8(255, 255, 255, 255)),
	})
	if _, err := rHost.Render(scHost.Compile(vpHost, 1, 0), gpu.Resources{Textures: reg}); err != nil {
		t.Fatalf("rHost.Render: %v", err)
	}
	if err := rHost.Present(); err != nil {
		t.Fatalf("rHost.Present: %v", err)
	}

	out := make([]byte, vpHost.Dx()*vpHost.Dy()*4)
	if _, _, _, ok := rHost.Readback(out); !ok {
		t.Fatal("rHost.Readback failed")
	}
	pxOff := (20*vpHost.Dx() + 20) * 4
	if out[pxOff+0] != 210 || out[pxOff+1] != 50 || out[pxOff+2] != 90 || out[pxOff+3] != 255 {
		t.Fatalf("zero-copy IOSurface pixel mismatch: got %v, want [210 50 90 255]", out[pxOff:pxOff+4])
	}

	// 3. Create independent BGRA IOSurface, verify IOSurfaceInUse tracks retention until retired.
	bgraSurf := CreateBGRAIOSurface(16, 16)
	if bgraSurf == 0 {
		t.Fatal("CreateBGRAIOSurface failed")
	}
	defer ReleaseIOSurface(bgraSurf)
	c0rt.GP3(symIOSurfaceLock, bgraSurf, 0, 0)
	baseAddr := c0rt.GP1(symIOSurfaceGetBaseAddress, bgraSurf)
	bpr := int(c0rt.GP1(symIOSurfaceGetBytesPerRow, bgraSurf))
	if baseAddr != 0 && bpr >= 64 {
		basePtr := *(*unsafe.Pointer)(unsafe.Pointer(&baseAddr))
		for y := range 16 {
			row := unsafe.Slice((*byte)(unsafe.Add(basePtr, y*bpr)), 64)
			for x := range 16 {
				row[x*4+0] = 240 // B
				row[x*4+1] = 120 // G
				row[x*4+2] = 30  // R
				row[x*4+3] = 255 // A
			}
		}
	}
	c0rt.GP3(symIOSurfaceUnlock, bgraSurf, 0, 0)

	_, _ = reg.Update(texH, gpu.ExternalTextureDesc{
		Kind:   gpu.ExternalHandleIOSurface,
		Handle: bgraSurf,
	})
	if _, err := rHost.Render(scHost.Compile(vpHost, 1, 0), gpu.Resources{Textures: reg}); err != nil {
		t.Fatalf("rHost.Render BGRA IOSurface: %v", err)
	}
	_ = rHost.Present()
	if !IOSurfaceInUse(bgraSurf) {
		t.Fatal("expected IOSurfaceInUse == true while held by Metal texture cache")
	}
	if _, _, _, ok := rHost.Readback(out); !ok {
		t.Fatal("rHost.Readback BGRA failed")
	}
	if out[pxOff+0] != 30 || out[pxOff+1] != 120 || out[pxOff+2] != 240 || out[pxOff+3] != 255 {
		t.Fatalf("BGRA IOSurface pixel mismatch: got %v, want [30 120 240 255]", out[pxOff:pxOff+4])
	}

	// Delete slot and step maxInFlight frames to flush retiredIOSurfs ring.
	reg.Delete(texH.ID)
	emptySc := scene.NewScene(nil)
	for f := range maxInFlight + 1 {
		if _, err := rHost.Render(emptySc.Compile(vpHost, 1, f), gpu.Resources{Textures: reg}); err != nil {
			t.Fatalf("rHost flush render: %v", err)
		}
		_ = rHost.Present()
	}
	if IOSurfaceInUse(bgraSurf) {
		t.Fatal("expected IOSurfaceInUse == false after texture deleted and GPU frames retired")
	}
}

func TestTextureIOSurfaceIDUniqueness(t *testing.T) {
	t.Parallel()
	dev, err := SharedDevice()
	if err != nil {
		t.Fatalf("SharedDevice: %v", err)
	}

	s1 := CreateBGRAIOSurface(32, 32)
	s2 := CreateBGRAIOSurface(32, 32)
	if s1 == 0 || s2 == 0 {
		t.Fatal("CreateBGRAIOSurface failed")
	}
	defer ReleaseIOSurface(s1)
	defer ReleaseIOSurface(s2)

	t1 := createIOSurfaceTexture2D(dev.mtlDev, mtlPixelFormatBGRA8Unorm, 32, 32, s1, 0)
	t2 := createIOSurfaceTexture2D(dev.mtlDev, mtlPixelFormatBGRA8Unorm, 32, 32, s2, 0)
	priv := createPrivateTexture2D(dev.mtlDev, mtlPixelFormatBGRA8Unorm, 32, 32, mtlTextureUsageRenderTarget)
	defer releaseObj(t1)
	defer releaseObj(t2)
	defer releaseObj(priv)

	id1 := textureIOSurfaceID(t1)
	id2 := textureIOSurfaceID(t2)
	want1 := uint32(c0rt.GP1(symIOSurfaceGetID, s1))
	want2 := uint32(c0rt.GP1(symIOSurfaceGetID, s2))
	if id1 == 0 || id2 == 0 || id1 == id2 {
		t.Fatalf("expected distinct non-zero IOSurfaceIDs, got id1=%d id2=%d", id1, id2)
	}
	if id1 != want1 || id2 != want2 {
		t.Fatalf("textureIOSurfaceID mismatch: got=(%d,%d) want=(%d,%d)", id1, id2, want1, want2)
	}
	if gotPriv := textureIOSurfaceID(priv); gotPriv != 0 {
		t.Fatalf("expected private texture IOSurfaceID=0, got %d", gotPriv)
	}
}

func TestMetalTileCacheDeadHashReuseAndVolatility(t *testing.T) {
	t.Parallel()
	dev, err := SharedDevice()
	if err != nil {
		t.Fatalf("SharedDevice: %v", err)
	}

	var tc metalTileCache
	defer tc.purge()

	var frame uint64 = 10
	scaleBits := uint32(0x3f800000)
	for h := uint64(1); h <= 6; h++ {
		frame += maxInFlight
		k := tileKey{layerID: 3, tx: 0, ty: 0, scaleBits: scaleBits, contentHash: h}
		tex, ok := tc.acquireTile(dev.mtlDev, mtlPixelFormatBGRA8Unorm, k, frame)
		if !ok || tex == 0 {
			t.Fatalf("acquireTile hash=%d failed", h)
		}
	}
	if len(tc.entries) > 2 {
		t.Fatalf("expected dead-hash same-layer tile reuse (len <= 2), got %d", len(tc.entries))
	}

	lastKey := tc.entries[len(tc.entries)-1].key
	if gotBytes := tc.markVolatile(); gotBytes == 0 {
		t.Fatal("expected markVolatile to report non-zero purgeable bytes")
	}
	// Simulate kernel reclaiming the volatile tile texture.
	msg1(tc.entries[len(tc.entries)-1].tex, selSetPurgeableState, uintptr(mtlPurgeableStateEmpty))
	if tex, hit := tc.findTile(lastKey, frame+1); hit || tex != 0 {
		t.Fatalf("expected findTile miss after purgeable Empty, got hit=%v tex=%v", hit, tex)
	}
	recreated, ok := tc.acquireTile(dev.mtlDev, mtlPixelFormatBGRA8Unorm, lastKey, frame+maxInFlight+1)
	if !ok || recreated == 0 {
		t.Fatal("expected acquireTile to cleanly recreate reclaimed tile")
	}
	if freed := tc.purge(); freed == 0 || len(tc.entries) != 0 {
		t.Fatalf("expected purge to free all tiles, freed=%d len=%d", freed, len(tc.entries))
	}
}
