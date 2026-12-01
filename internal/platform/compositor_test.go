package platform

import (
	"testing"
	"unsafe"
)

func TestHostCapsBitmask(t *testing.T) {
	caps := CapDisplayLink | CapMetalLayer | CapWideGamut | CapCompositorTree
	if !caps.Has(CapDisplayLink | CapMetalLayer) {
		t.Fatal("HostCaps.Has failed for present mask")
	}
	if caps.Has(CapDirectComposition) {
		t.Fatal("HostCaps.Has reported absent bit")
	}
}

func TestCompositorStateSyncZeroAlloc(t *testing.T) {
	var st CompositorState
	layers := []CompositorLayer{
		{ID: 1, Kind: CompositorVibrancy, Opacity: 1, Rect: RectF{X: 0, Y: 0, W: 240, H: 600}, Material: 2},
		{ID: 2, Kind: CompositorNativeView, Flags: CompositorFlagClipped | CompositorFlagInteractive, ZOrder: 1, Opacity: 1, Rect: RectF{X: 240, Y: 0, W: 560, H: 600}, Clip: RectF{X: 240, Y: 0, W: 560, H: 600}, Handle: 0x1234},
	}
	if !st.Sync(layers) {
		t.Fatal("initial Sync should report changed=true")
	}
	if st.Sync(layers) {
		t.Fatal("identical Sync should report changed=false")
	}
	allocs := testing.AllocsPerRun(200, func() {
		if st.Sync(layers) {
			t.Fatal("unexpected change")
		}
	})
	if allocs != 0 {
		t.Fatalf("unchanged Sync allocs = %.1f, want 0", allocs)
	}

	// Mutating one field triggers changed=true and updates in place with 0 allocs.
	flip := false
	allocs = testing.AllocsPerRun(100, func() {
		flip = !flip
		if flip {
			layers[1].Opacity = 0.5
		} else {
			layers[1].Opacity = 0.75
		}
		if !st.Sync(layers) {
			t.Fatal("modified Sync should report changed=true")
		}
	})
	if allocs != 0 {
		t.Fatalf("in-place modified Sync allocs = %.1f, want 0", allocs)
	}
	if got := st.Layers()[1].Opacity; got != layers[1].Opacity {
		t.Fatalf("stored Opacity = %v, want %v", got, layers[1].Opacity)
	}

	// Clearing to empty reports changed once, then stays unchanged.
	if !st.Sync(nil) {
		t.Fatal("clearing Sync should report changed=true")
	}
	if st.Sync(nil) {
		t.Fatal("second empty Sync should report changed=false")
	}
	st.Reset()
	if !st.Sync(nil) {
		t.Fatal("Sync after Reset should report changed=true")
	}
}

func TestCompositorLayerCompactSize(t *testing.T) {
	if sz := unsafe.Sizeof(CompositorLayer{}); sz > 104 {
		t.Fatalf("CompositorLayer size = %d bytes, want <= 104", sz)
	}
}
