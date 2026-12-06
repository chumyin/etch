package linux

import (
	"runtime"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
)

func TestLinuxGPUInteropDescriptors(t *testing.T) {
	t.Parallel()
	d1 := WrapVkImage(0x9999, 128, 64, gpu.TexFormatRGBA8Premul)
	if d1.Kind != gpu.ExternalHandleVkImage || d1.Handle != 0x9999 || d1.Width != 128 || d1.Height != 64 {
		t.Fatalf("unexpected WrapVkImage desc: %+v", d1)
	}

	d2 := WrapDMABuf(7, 320, 240, gpu.TexFormatBGRA8Premul, [4]uint32{1280}, [4]uint32{0}, 1, 0x100)
	if d2.Kind != gpu.ExternalHandleDMABuf || d2.FD != 7 || d2.Strides[0] != 1280 || d2.DRMModifier != 0x100 {
		t.Fatalf("unexpected WrapDMABuf desc: %+v", d2)
	}

	d3 := WrapDMABufNV12(9, 640, 360, [4]uint32{640, 640}, [4]uint32{0, 640 * 360}, 0, gpu.YCbCrBT709, gpu.YCbCrRangeLimited)
	if d3.Kind != gpu.ExternalHandleDMABuf || d3.Format != gpu.TexFormatNV12 || d3.PlaneCount != 2 || d3.Offsets[1] != 640*360 {
		t.Fatalf("unexpected WrapDMABufNV12 desc: %+v", d3)
	}

	if runtime.GOOS != "linux" {
		if _, _, _, _, _, ok := VulkanHandles(); ok {
			t.Fatal("expected VulkanHandles false off Linux")
		}
		if SupportsDMABuf() {
			t.Fatal("expected SupportsDMABuf false off Linux")
		}
		LockVulkanQueue()
		UnlockVulkanQueue()
	}
}
