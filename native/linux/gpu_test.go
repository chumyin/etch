package linux

import (
	"runtime"
	"testing"

)

func TestLinuxGPUInteropDescriptors(t *testing.T) {
	t.Parallel()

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
