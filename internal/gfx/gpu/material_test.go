package gpu

import (
	"slices"
	"testing"
)

func TestMaterialRegistryLifecycleAndSnapshot(t *testing.T) {
	t.Parallel()
	r := NewMaterialRegistry()
	if r.Len() != 0 {
		t.Fatalf("initial Len = %d, want 0", r.Len())
	}

	var rel1, rel2 int
	m1, ok := r.Register(MaterialDesc{
		Name:            "wave-tint",
		BlendMode:       MaterialBlendPremul,
		ExpectsTextures: 4,
		ReadsBackdrop:   true,
		MSLSource:       "float4 etch_main(...) { return in.color; }",
		SPIRV:           []byte{0x03, 0x02, 0x23, 0x07},
		SoftwareFrag:    func(in CustomFragInput) [4]float32 { return in.Color },
		OnRelease:       func() { rel1++ },
	})
	if !ok || !m1.Valid() || MaterialGen(m1) != 1 {
		t.Fatalf("Register(m1) = (%+v, %v)", m1, ok)
	}

	// Empty snapshot before update.
	snap := r.Snapshot()
	if snap.WriteEpoch != 1 || len(snap.Entries) != 1 {
		t.Fatalf("Snapshot after register = %+v", snap)
	}
	e0 := snap.Entries[0]
	if e0.Name != "wave-tint" || e0.EntryPoint != "etch_main" || e0.BlendMode != "premul" ||
		e0.ExpectsTextures != 4 || !e0.ReadsBackdrop || !slices.Equal(e0.Backends, []string{"metal", "vulkan", "software"}) {
		t.Fatalf("Snapshot entry mismatch: %+v", e0)
	}

	// Update bumps generation and queues prior OnRelease in 3-frame retire ring.
	m1v2, ok := r.Update(m1, MaterialDesc{
		Name:       "wave-tint-v2",
		EntryPoint: "custom_ps",
		BlendMode:  MaterialBlendAdd,
		HLSLSource: "float4 custom_ps(EtchFrag in) { return in.color; }",
		OnRelease:  func() { rel2++ },
	})
	if !ok || MaterialID(m1v2) != MaterialID(m1) || MaterialGen(m1v2) != 2 {
		t.Fatalf("Update = (%+v, %v)", m1v2, ok)
	}
	if rel1 != 0 {
		t.Fatalf("rel1 released too early: %d", rel1)
	}
	snap = r.Snapshot()
	if snap.RetiredPending != 1 || snap.Entries[0].EntryPoint != "custom_ps" || snap.Entries[0].BlendMode != "add" {
		t.Fatalf("Snapshot after update = %+v", snap)
	}

	for i := 0; i < inFlightRetireFrames-1; i++ {
		r.AdvanceFrame()
		if rel1 != 0 {
			t.Fatalf("rel1 fired early at advance %d", i+1)
		}
	}
	r.AdvanceFrame()
	if rel1 != 1 {
		t.Fatalf("rel1 = %d, want 1 after %d frames", rel1, inFlightRetireFrames)
	}

	if !r.DeleteHandle(m1v2) || r.Len() != 0 {
		t.Fatalf("DeleteHandle failed or Len != 0")
	}
	r.Close()
	if rel2 != 1 {
		t.Fatalf("rel2 = %d, want 1 after Close", rel2)
	}
	// Register after Close invokes OnRelease immediately.
	var relClosed int
	if _, ok := r.Register(MaterialDesc{OnRelease: func() { relClosed++ }}); ok || relClosed != 1 {
		t.Fatalf("Register after Close = ok:%v relClosed:%d", ok, relClosed)
	}
}

func TestTextureRegistrySnapshot(t *testing.T) {
	t.Parallel()
	r := NewTextureRegistry()
	h, ok := r.Register(ExternalTextureDesc{
		Kind:       ExternalHandleSoftwareBuffer,
		Width:      320,
		Height:     180,
		Format:     TexFormatNV12,
		ColorSpace: YCbCrBT709,
		Range:      YCbCrRangeLimited,
	})
	if !ok || !h.Valid() {
		t.Fatalf("Register failed")
	}
	unwatch := r.Watch(TextureID(h), func() {})
	snap := r.Snapshot()
	if snap.TotalWatchers != 1 || len(snap.Entries) != 1 {
		t.Fatalf("Snapshot = %+v", snap)
	}
	ti := snap.Entries[0]
	if ti.ID != TextureID(h) || ti.Gen != 1 || !ti.HasCur || ti.Kind != "software_buffer" ||
		ti.Format != "nv12" || ti.ColorSpace != "bt709" || ti.Range != "limited" ||
		ti.BackendHint != "software" || ti.WatcherCount != 1 {
		t.Fatalf("TextureInfo mismatch: %+v", ti)
	}
	unwatch()
	snap2 := r.Snapshot()
	if snap2.TotalWatchers != 0 {
		t.Fatalf("TotalWatchers after unwatch = %d, want 0", snap2.TotalWatchers)
	}
}

func TestMaterialRegistryRejectsStaleGenHandle(t *testing.T) {
	t.Parallel()
	r := NewMaterialRegistry()
	defer r.Close()

	h1, ok := r.Register(MaterialDesc{Name: "v1"})
	if !ok || !h1.Valid() {
		t.Fatal("Register failed")
	}
	h2, ok := r.Update(h1, MaterialDesc{Name: "v2"})
	if !ok || MaterialGen(h2) == MaterialGen(h1) {
		t.Fatalf("Update failed: h1=%+v h2=%+v ok=%v", h1, h2, ok)
	}

	// Updating with stale h1 must be rejected and immediately call incoming OnRelease.
	var staleRel int
	if _, ok := r.Update(h1, MaterialDesc{Name: "stale", OnRelease: func() { staleRel++ }}); ok {
		t.Fatal("expected Update with stale MaterialHandle to fail")
	}
	if staleRel != 1 {
		t.Fatalf("staleRel = %d, want 1", staleRel)
	}
	if entry, ok := r.Get(MaterialID(h2)); !ok || entry.Desc.Name != "v2" || entry.Gen != MaterialGen(h2) {
		t.Fatalf("live slot corrupted after stale Update: %+v ok=%v", entry, ok)
	}

	// DeleteHandle with stale h1 must be rejected and leave h2 intact.
	if r.DeleteHandle(h1) {
		t.Fatal("expected DeleteHandle with stale MaterialHandle to fail")
	}
	if r.Len() != 1 {
		t.Fatalf("Len = %d, want 1 after rejected stale DeleteHandle", r.Len())
	}

	// Live h2 deletes cleanly.
	if !r.DeleteHandle(h2) || r.Len() != 0 {
		t.Fatalf("DeleteHandle(h2) failed or Len=%d", r.Len())
	}
}
