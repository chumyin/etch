//go:build windows && (amd64 || arm64)

package d3d12

import "testing"

func TestTargetsValid(t *testing.T) {
	// Offscreen requires offscreenTex.res != 0.
	off := &Renderer{isOffscr: true}
	if off.targetsValid() {
		t.Fatal("expected offscreen targetsValid=false when offscreenTex.res == 0")
	}
	off.offscreenTex.res = 1
	if !off.targetsValid() {
		t.Fatal("expected offscreen targetsValid=true when offscreenTex.res != 0")
	}

	// Swapchain with nil swapChain reports valid (nothing to acquire).
	sc := &Renderer{}
	if !sc.targetsValid() {
		t.Fatal("expected targetsValid=true when swapChain == 0")
	}

	// Swapchain requires every backbuffer handle to be non-zero.
	sc.swapChain = 1
	if sc.targetsValid() {
		t.Fatal("expected targetsValid=false when swapBufs are zero")
	}
	for i := range swapBufferCount {
		sc.swapBufs[i].res = uintptr(i + 1)
	}
	if !sc.targetsValid() {
		t.Fatal("expected targetsValid=true when all swapBufs are non-zero")
	}
	for missing := range swapBufferCount {
		saved := sc.swapBufs[missing].res
		sc.swapBufs[missing].res = 0
		if sc.targetsValid() {
			t.Fatalf("expected targetsValid=false when swapBufs[%d].res == 0", missing)
		}
		sc.swapBufs[missing].res = saved
	}
}
