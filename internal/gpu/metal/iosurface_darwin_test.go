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

