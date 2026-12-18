//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"errors"
	"testing"

	"github.com/ekesti/etch/internal/gfx/gpu"
)

func TestSelectQueueFamiliesAndPresentFallback(t *testing.T) {
	t.Run("prefersSingleGfxPresentAtZero", func(t *testing.T) {
		qfs := []vkQueueFamilyProperties{
			{QueueFlags: vkQueueGraphicsBit | vkQueueComputeBit, QueueCount: 1},
			{QueueFlags: vkQueueComputeBit, QueueCount: 1},
		}
		gfx, pres, ok, hasPres := selectQueueFamilies(qfs, func(uint32) bool { return true })
		if !ok || !hasPres || gfx != 0 || pres != 0 {
			t.Fatalf("got (%d,%d,%v,%v), want (0,0,true,true)", gfx, pres, ok, hasPres)
		}
	})

	t.Run("prefersLaterSingleGfxPresentOverFamilyZero", func(t *testing.T) {
		qfs := []vkQueueFamilyProperties{
			{QueueFlags: vkQueueGraphicsBit, QueueCount: 1},
			{QueueFlags: vkQueueComputeBit, QueueCount: 1},
			{QueueFlags: vkQueueGraphicsBit | vkQueueComputeBit, QueueCount: 1},
		}
		gfx, pres, ok, hasPres := selectQueueFamilies(qfs, func(idx uint32) bool { return idx == 2 })
		if !ok || !hasPres || gfx != 2 || pres != 2 {
			t.Fatalf("got (%d,%d,%v,%v), want (2,2,true,true)", gfx, pres, ok, hasPres)
		}
	})

	t.Run("fallsBackToSeparatePresentFamily", func(t *testing.T) {
		qfs := []vkQueueFamilyProperties{
			{QueueFlags: vkQueueGraphicsBit, QueueCount: 1},
			{QueueFlags: vkQueueComputeBit, QueueCount: 1},
		}
		gfx, pres, ok, hasPres := selectQueueFamilies(qfs, func(idx uint32) bool { return idx == 1 })
		if !ok || !hasPres || gfx != 0 || pres != 1 {
			t.Fatalf("got (%d,%d,%v,%v), want (0,1,true,true)", gfx, pres, ok, hasPres)
		}
	})

	t.Run("selectPresentQueueFamilyPrefersGfxThenCreatedFallback", func(t *testing.T) {
		qfs := []vkQueueFamilyProperties{
			{QueueFlags: vkQueueGraphicsBit, QueueCount: 1},
			{QueueFlags: vkQueueComputeBit, QueueCount: 1},
			{QueueFlags: vkQueueGraphicsBit, QueueCount: 1},
		}
		idx, ok := selectPresentQueueFamily(qfs, 0,
			func(i uint32) bool { return i == 1 || i == 2 },
			func(i uint32) bool { return i == 0 || i == 1 || i == 2 },
		)
		if !ok || idx != 2 {
			t.Fatalf("got (%d,%v), want (2,true)", idx, ok)
		}

		// When family 2 has no created queue, fall back to separate present family 1.
		idx, ok = selectPresentQueueFamily(qfs, 0,
			func(i uint32) bool { return i == 1 || i == 2 },
			func(i uint32) bool { return i == 0 || i == 1 },
		)
		if !ok || idx != 1 {
			t.Fatalf("got (%d,%v), want (1,true)", idx, ok)
		}

		// When no queue family supports present, report false.
		if _, ok := selectPresentQueueFamily(qfs, 0, func(uint32) bool { return false }, nil); ok {
			t.Fatal("expected ok=false when no family supports present")
		}
	})

	t.Run("buildDeviceQueueCreateInfos", func(t *testing.T) {
		prio := float32(1.0)
		qfs := []vkQueueFamilyProperties{
			{QueueFlags: vkQueueGraphicsBit, QueueCount: 1},
			{QueueFlags: vkQueueComputeBit, QueueCount: 1},
			{QueueFlags: vkQueueTransferBit, QueueCount: 0}, // skipped: count 0
			{QueueFlags: 0x20, QueueCount: 1},               // skipped: video-only
			{QueueFlags: 0, QueueCount: 1},                  // kept: flagless present-only
		}
		qcis, idxs := buildDeviceQueueCreateInfos(0, qfs, &prio)
		want := []uint32{0, 1, 4}
		if len(qcis) != len(want) || len(idxs) != len(want) {
			t.Fatalf("got indices=%v (qcis=%d), want %v", idxs, len(qcis), want)
		}
		for i, w := range want {
			if idxs[i] != w {
				t.Fatalf("idxs[%d]=%d, want %d", i, idxs[i], w)
			}
		}
	})
}

func TestAbortFrameClearsAcquireSemAndMarksSwapDirty(t *testing.T) {
	// Case 1: acquire succeeded, vkBeginCommandBuffer failed before activeSlot was set.
	r := &Renderer{
		curAcquireSem: vkSemaphore(0x1234),
		isOffscreen:   false,
	}
	r.abortFrame()
	if r.curAcquireSem != 0 {
		t.Fatalf("curAcquireSem=%d after abortFrame, want 0", r.curAcquireSem)
	}
	if !r.swapDirty {
		t.Fatal("expected swapDirty=true after aborting acquired swapchain image")
	}

	// Case 2: acquire succeeded and activeSlot was set, later frame error aborts.
	var slot frameSlot
	r = &Renderer{
		activeSlot:    &slot,
		curAcquireSem: vkSemaphore(0x5678),
		isOffscreen:   false,
	}
	r.abortFrame()
	if r.activeSlot != nil || r.curAcquireSem != 0 || !r.needFullFrame || !r.swapDirty {
		t.Fatalf("unexpected post-abort state: slot=%v sem=%d full=%v dirty=%v",
			r.activeSlot, r.curAcquireSem, r.needFullFrame, r.swapDirty)
	}
}

func TestWaitTimelineAndReadbackOnDeviceLost(t *testing.T) {
	d := &Device{dev: vkDevice(0x1)}
	d.dp.waitSemaphores = 0x1 // non-zero so lost check executes
	d.lost.Store(true)
	r := &Renderer{dev: d, timelineSem: vkSemaphore(0x2)}

	if err := r.waitTimeline(r.timelineSem, 1); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("waitTimeline err=%v, want gpu.ErrDeviceLost", err)
	}

	tex := vkTex{img: vkImage(0x3), w: 2, h: 2}
	dst := make([]byte, 2*2*4)
	if _, _, _, ok := r.readbackTexture(&tex, 2, 2, dst); ok {
		t.Fatal("expected readbackTexture ok=false when device is lost")
	}
}

func TestRebuildSwapchainWithoutHostSurfaceLost(t *testing.T) {
	d := &Device{}
	r := &Renderer{dev: d, surfaceLost: true}
	if err := r.rebuildSwapchain(64, 64); err == nil {
		t.Fatal("expected error when recreating surface without host")
	}
	if !r.surfaceLost {
		t.Fatal("expected surfaceLost to remain true after failed recreate")
	}
}
