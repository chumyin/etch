package gpu

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestTextureRegistryLifecycleRetireRingAndWatch(t *testing.T) {
	t.Parallel()
	r := NewTextureRegistry()
	defer r.Close()

	var rel1, rel2, rel3 atomic.Int32
	var watchCalls atomic.Int32

	h, ok := r.Register(ExternalTextureDesc{
		Kind:      ExternalHandleSoftwareBuffer,
		Width:     64,
		Height:    32,
		Format:    TexFormatRGBA8Premul,
		OnRelease: func() { rel1.Add(1) },
	})
	if !ok || !h.Valid() || h.Gen != 1 {
		t.Fatalf("unexpected Register result: h=%+v ok=%v", h, ok)
	}
	unwatch := r.Watch(h.ID, func() { watchCalls.Add(1) })

	h2, ok := r.Update(h, ExternalTextureDesc{
		Kind:      ExternalHandleSoftwareBuffer,
		Width:     128,
		Height:    64,
		Format:    TexFormatNV12,
		OnRelease: func() { rel2.Add(1) },
	})
	if !ok || h2.ID != h.ID || h2.Gen != 2 {
		t.Fatalf("unexpected Update handle: %+v ok=%v", h2, ok)
	}
	if watchCalls.Load() != 1 {
		t.Fatalf("expected 1 watch callback on Update, got %d", watchCalls.Load())
	}

	// Old frame 1 must NOT release until inFlightRetireFrames (3) AdvanceFrame calls elapse.
	r.AdvanceFrame()
	r.AdvanceFrame()
	if rel1.Load() != 0 {
		t.Fatalf("premature release after 2 frames: %d", rel1.Load())
	}
	r.AdvanceFrame()
	if rel1.Load() != 1 {
		t.Fatalf("expected release on 3rd frame, got %d", rel1.Load())
	}

	// Update again while watching, then unwatch idempotently and update again.
	h3, ok := r.Update(h2, ExternalTextureDesc{
		Kind:      ExternalHandleSoftwareBuffer,
		Width:     128,
		Height:    64,
		Format:    TexFormatBGRA8Premul,
		OnRelease: func() { rel3.Add(1) },
	})
	if !ok || h3.Gen != 3 || watchCalls.Load() != 2 {
		t.Fatalf("unexpected 2nd Update: h=%+v watch=%d", h3, watchCalls.Load())
	}
	unwatch()
	unwatch()

	if !r.DeleteHandle(h3) {
		t.Fatal("expected DeleteHandle to succeed")
	}
	if watchCalls.Load() != 2 {
		t.Fatalf("expected unwatched callback not to fire after unwatch, got %d", watchCalls.Load())
	}
	if _, exists := r.Get(h3.ID); exists {
		t.Fatal("expected deleted texture slot not found")
	}

	// Close flushes remaining retired and active callbacks cleanly.
	r.Close()
	if rel2.Load() != 1 || rel3.Load() != 1 {
		t.Fatalf("expected rel2=1 rel3=1 after Close, got %d, %d", rel2.Load(), rel3.Load())
	}
}

func TestTextureRegistryConcurrentRace(t *testing.T) {
	t.Parallel()
	r := NewTextureRegistry()
	defer r.Close()

	h := r.Alloc()
	if !h.Valid() {
		t.Fatal("expected valid Alloc handle")
	}
	var releases atomic.Int64
	var watches atomic.Int64
	unwatch := r.Watch(h.ID, func() { watches.Add(1) })
	defer unwatch()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		cur := h
		for range 80 {
			next, ok := r.Update(cur, ExternalTextureDesc{
				Kind:      ExternalHandleSoftwareBuffer,
				Width:     16,
				Height:    16,
				OnRelease: func() { releases.Add(1) },
			})
			if ok {
				cur = next
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 80 {
			_, _ = r.Get(h.ID)
			_ = r.WriteEpoch()
		}
	}()
	go func() {
		defer wg.Done()
		for range 80 {
			r.AdvanceFrame()
		}
	}()
	wg.Wait()
	r.Close()
	if releases.Load() != 80 {
		t.Fatalf("expected all 80 generation releases invoked, got %d", releases.Load())
	}
	if watches.Load() != 80 {
		t.Fatalf("expected 80 watch notifications, got %d", watches.Load())
	}
}

func TestTextureRegistryFenceGatedRetirement(t *testing.T) {
	t.Parallel()
	r := NewTextureRegistry()
	defer r.Close()

	var rel1, rel2 atomic.Int32
	h1, ok := r.Register(ExternalTextureDesc{
		Kind:      ExternalHandleIOSurface,
		Width:     64,
		Height:    64,
		Format:    TexFormatBGRA8Premul,
		OnRelease: func() { rel1.Add(1) },
	})
	if !ok {
		t.Fatal("Register h1 failed")
	}

	// Update moves gen 1 into retired queue; pinning fence 5 must hold OnRelease
	// even after 3+ AdvanceFrame calls until CompleteFence(5) arrives.
	h2, ok := r.Update(h1, ExternalTextureDesc{
		Kind:      ExternalHandleIOSurface,
		Width:     64,
		Height:    64,
		Format:    TexFormatBGRA8Premul,
		OnRelease: func() { rel2.Add(1) },
	})
	if !ok || h2.Gen != 2 {
		t.Fatalf("Update failed: h2=%+v ok=%v", h2, ok)
	}
	r.RetireOnFence(h1.ID, 5)
	for range 4 {
		r.AdvanceFrame()
	}
	if rel1.Load() != 0 {
		t.Fatalf("gen 1 released prematurely before fence 5: %d", rel1.Load())
	}
	r.CompleteFence(4)
	if rel1.Load() != 0 {
		t.Fatalf("gen 1 released at fence 4 < 5: %d", rel1.Load())
	}
	r.CompleteFence(5)
	if rel1.Load() != 1 || r.Snapshot().CompletedFence != 5 {
		t.Fatalf("expected gen 1 released at fence 5, rel1=%d fence=%d", rel1.Load(), r.Snapshot().CompletedFence)
	}

	// Pinning fence 9 on live slot before Delete also gates release on fence 9.
	r.RetireOnFence(h2.ID, 9)
	if !r.DeleteHandle(h2) {
		t.Fatal("DeleteHandle failed")
	}
	r.CompleteFence(8)
	if rel2.Load() != 0 {
		t.Fatalf("gen 2 released at fence 8 < 9: %d", rel2.Load())
	}
	r.CompleteFence(9)
	if rel2.Load() != 1 {
		t.Fatalf("expected gen 2 released at fence 9, rel2=%d", rel2.Load())
	}
}

func TestTextureRegistryRejectsStaleGenHandle(t *testing.T) {
	t.Parallel()
	r := NewTextureRegistry()
	defer r.Close()

	h1, ok := r.Register(ExternalTextureDesc{
		Kind: ExternalHandleSoftwareBuffer, Width: 16, Height: 16, Format: TexFormatRGBA8Premul,
	})
	if !ok || !h1.Valid() {
		t.Fatal("Register failed")
	}
	h2, ok := r.Update(h1, ExternalTextureDesc{
		Kind: ExternalHandleSoftwareBuffer, Width: 32, Height: 32, Format: TexFormatRGBA8Premul,
	})
	if !ok || h2.Gen == h1.Gen {
		t.Fatalf("Update failed: h1=%+v h2=%+v ok=%v", h1, h2, ok)
	}

	// Stale Update must be rejected and invoke incoming OnRelease immediately.
	var staleRel int
	if _, ok := r.Update(h1, ExternalTextureDesc{
		Kind: ExternalHandleSoftwareBuffer, Width: 64, Height: 64, Format: TexFormatRGBA8Premul,
		OnRelease: func() { staleRel++ },
	}); ok {
		t.Fatal("expected Update with stale TextureHandle to fail")
	}
	if staleRel != 1 {
		t.Fatalf("staleRel = %d, want 1", staleRel)
	}
	if entry, ok := r.Get(h2.ID); !ok || entry.Desc.Width != 32 || entry.Gen != h2.Gen {
		t.Fatalf("live texture slot corrupted after stale Update: %+v ok=%v", entry, ok)
	}

	// Stale DeleteHandle must be rejected and leave live slot intact.
	if r.DeleteHandle(h1) {
		t.Fatal("expected DeleteHandle with stale TextureHandle to fail")
	}
	if r.Len() != 1 {
		t.Fatalf("Len = %d, want 1 after rejected stale DeleteHandle", r.Len())
	}

	// Live h2 deletes cleanly.
	if !r.DeleteHandle(h2) || r.Len() != 0 {
		t.Fatalf("DeleteHandle(h2) failed or Len=%d", r.Len())
	}
}
