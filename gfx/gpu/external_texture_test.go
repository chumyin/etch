package gpu

import (
	"image"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ekesti/etch/gfx/scene"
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

func TestStreamRoundtripPassExportFields(t *testing.T) {
	t.Parallel()
	plan := &scene.FramePlan{
		Viewport: image.Rect(0, 0, 100, 100),
		Scale:    1,
		Passes: []scene.PassNode{
			{
				Kind:       scene.PassExport,
				LayerID:    1,
				ParentPass: 1,
				MaskPass:   scene.PassNone,
				Opacity:    0.75,
				ExportID:   42,
				ExportOnly: true,
				BoundsPx:   image.Rect(10, 20, 90, 80),
			},
			{
				Kind:       scene.PassRoot,
				LayerID:    0,
				ParentPass: scene.PassNone,
				MaskPass:   scene.PassNone,
				Opacity:    1,
				BoundsPx:   image.Rect(0, 0, 100, 100),
			},
		},
	}
	var sw StreamWriter
	pkt, err := sw.EncodeFrame(nil, plan, Resources{}, true)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	var sr StreamReader
	var dec scene.FramePlan
	if _, err := sr.DecodeFrame(pkt, &dec, Resources{}); err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if len(dec.Passes) != 2 || dec.Passes[0].Kind != scene.PassExport || dec.Passes[0].ExportID != 42 || !dec.Passes[0].ExportOnly {
		t.Fatalf("roundtrip PassExport mismatch: %+v", dec.Passes)
	}
}
