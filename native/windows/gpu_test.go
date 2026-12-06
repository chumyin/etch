package windows

import (
	"runtime"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
)

func TestWindowsGPUInteropDescriptors(t *testing.T) {
	t.Parallel()
	d1 := WrapD3D11Texture(0xABCD, 256, 128, gpu.TexFormatBGRA8Premul)
	if d1.Kind != gpu.ExternalHandleD3D11Texture || d1.Handle != 0xABCD || d1.Width != 256 || d1.Height != 128 {
		t.Fatalf("unexpected WrapD3D11Texture desc: %+v", d1)
	}

	d2 := WrapDXGISharedHandle(0xEF01, 512, 256, gpu.TexFormatRGBA8Premul, true, 42)
	if d2.Kind != gpu.ExternalHandleDXGIShared || !d2.HasKeyedMutex || d2.KeyedMutexKey != 42 {
		t.Fatalf("unexpected WrapDXGISharedHandle desc: %+v", d2)
	}

	d3 := WrapDXGISharedNV12(0x1122, 1280, 720, gpu.YCbCrBT709, gpu.YCbCrRangeLimited, false, 0)
	if d3.Kind != gpu.ExternalHandleDXGIShared || d3.Format != gpu.TexFormatNV12 || d3.ColorSpace != gpu.YCbCrBT709 {
		t.Fatalf("unexpected WrapDXGISharedNV12 desc: %+v", d3)
	}

	if runtime.GOOS != "windows" {
		if _, _, ok := D3D11Handles(); ok {
			t.Fatal("expected D3D11Handles false off Windows")
		}
		LockD3D11Context()
		UnlockD3D11Context()
	}
}
