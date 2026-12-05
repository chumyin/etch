package canvas_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
)

func canvasAuditBackend() string {
	bks := enginetest.AvailableBackends()
	return bks[len(bks)-1]
}

func TestPathCacheCanvasAndAccessSync(t *testing.T) {
	t.Parallel()
	var cv *canvas.Canvas
	var imgHandle gpu.ImageHandle
	var acc *engine.AccessSync
	pb := &canvas.PathBuilder{}
	pb.MoveTo(10, 10)
	pb.CubicTo(40, 2, 50, 38, 80, 30)
	pb.LineTo(80, 60)
	pb.LineTo(10, 60)
	pb.Close()

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   128,
		Height:  96,
		Backend: "software",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				sc := s.Scene()
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 128, 96, [4]float32{}, 0, scene.PackRGBA8(20, 24, 30, 255)),
				})
				cv = canvas.NewCanvas(s, 0, 1)
				pix := make([]byte, 4*4*4)
				for i := range 16 {
					pix[i*4+0], pix[i*4+1], pix[i*4+2], pix[i*4+3] = 200, 100, 50, 255
				}
				imgHandle, _ = cv.PinImage(4, 4, 16, gpu.FormatBGRA8Premul, pix)
				cv.SetDraw(func(c *canvas.Canvas) {
					c.AddImage(imgHandle, 4, 4, 16, 16, 2, 0)
					c.AddPathFill(pb.Commands(), canvas.FillNonZero, 0, 0, 0, scene.PackRGBA8(255, 255, 255, 255))
				})
				cv.SetDrawOver(func(c *canvas.Canvas) {
					c.AddPathStroke(pb.Commands(), 2, 0, 0, 0, scene.PackRGBA8(80, 200, 255, 255))
				})
				cv.Flush()
			},
			OnAccess: func(s *engine.Surface) {
				if acc != nil {
					acc.Flush(s)
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	acc = engine.NewAccessSync()
	acc.Upsert(driver.AccessNode{ID: 1, Label: "Canvas", Role: driver.RoleGroup, Bounds: driver.RectF{W: 128, H: 96}})
	acc.Upsert(driver.AccessNode{ID: 2, ParentID: 1, Label: "Vector", Role: driver.RoleButton, Bounds: driver.RectF{X: 10, Y: 10, W: 70, H: 50}})
	acc.SetFocus(2)

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	// AccessibilityOff: AccessSync must NOT emit anything while disabled.
	acc.Flush(h.Surface)
	if tree, gen := h.AccessTree(); tree != nil || gen != 0 {
		t.Fatalf("expected 0 AT updates when AccessibilityOff, got tree=%v gen=%d", tree, gen)
	}

	// Simulate low memory reclaim on ShapeAtlas, then verify PathCache re-bakes seamlessly!
	bp1 := cv.Paths().BakeFill(pb.Commands(), canvas.FillNonZero, 1)
	if bp1 == nil || !bp1.Img.OK {
		t.Fatal("expected valid BakedPath")
	}
	h.Runtime.AtlasPool.SetResidency(driver.ResidencyLowMemory)
	bp2 := cv.Paths().BakeFill(pb.Commands(), canvas.FillNonZero, 1)
	if bp2 == nil || !bp2.Img.OK {
		t.Fatal("expected PathCache to recover after ShapeAtlas reclaim")
	}

	// AccessibilityOn pushes initial tree via AccessDelta, then updates only changed node.
	h.SendEvent(driver.SurfaceEvent{Kind: driver.AccessibilityOn})
	h.StepFrame(8 * time.Millisecond)
	tree, gen1 := h.AccessTree()
	if tree == nil || len(tree.Nodes) != 2 || tree.Focus != 2 {
		t.Fatalf("expected 2 AT nodes + focus 2, got tree=%+v", tree)
	}
	acc.Upsert(driver.AccessNode{ID: 2, ParentID: 1, Label: "Vector Updated", Role: driver.RoleButton, Bounds: driver.RectF{X: 10, Y: 10, W: 70, H: 50}})
	h.Surface.MarkDirty(content.DirtyAccess)
	h.StepFrame(8 * time.Millisecond)
	tree2, gen2 := h.AccessTree()
	if gen2 <= gen1 || tree2.Nodes[1].Label != "Vector Updated" {
		t.Fatalf("expected incremental delta update gen %d -> %d, tree=%+v", gen1, gen2, tree2)
	}

	// AccessibilityOff -> AccessibilityOn re-emits clean reset tree.
	h.SendEvent(driver.SurfaceEvent{Kind: driver.AccessibilityOff})
	acc.Flush(h.Surface)
	h.SendEvent(driver.SurfaceEvent{Kind: driver.AccessibilityOn})
	h.StepFrame(8 * time.Millisecond)
	_, gen3 := h.AccessTree()
	if gen3 <= gen2 {
		t.Fatalf("expected AccessSync re-sync on AccessibilityOff->On toggle, gen2=%d gen3=%d", gen2, gen3)
	}
	cv.Free()
}

func TestPathCacheSharedLRUAndZeroAllocHit(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 128, Height: 96, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	c1 := canvas.NewCanvas(h.Surface, 0, 1)
	c2 := canvas.NewCanvas(h.Surface, 0, 2)
	sharedPaths := canvas.PathsFor(h.Runtime)
	if sharedPaths == nil || c1.Paths() != sharedPaths || c2.Paths() != sharedPaths {
		t.Fatalf("expected Canvases to share PathsFor(Runtime) (%p), got c1=%p c2=%p", sharedPaths, c1.Paths(), c2.Paths())
	}

	makeTri := func(w float32) []canvas.PathCmd {
		var pb canvas.PathBuilder
		pb.MoveTo(0, 0)
		pb.LineTo(w, 0)
		pb.LineTo(w*0.5, w)
		pb.Close()
		return pb.Commands()
	}
	p1, p2, p3, p4 := makeTri(10), makeTri(14), makeTri(18), makeTri(22)

	h.Runtime.AtlasPool.BeginFrame()
	if bp := c1.Paths().BakeFill(p1, canvas.FillNonZero, 1); bp == nil || !bp.Img.OK {
		t.Fatal("expected p1 bake on shared PathCache")
	}
	h.Runtime.AtlasPool.EndFrame()
	if sharedPaths.Len() != 1 {
		t.Fatalf("expected shared PathCache len 1, got %d", sharedPaths.Len())
	}

	// LowMemory clears shared PathCache and recovers cleanly on next bake.
	h.Runtime.SetResidency(driver.ResidencyLowMemory)
	if sharedPaths.Len() != 0 {
		t.Fatalf("expected LowMemory to clear shared PathCache, got %d", sharedPaths.Len())
	}
	h.Runtime.AtlasPool.BeginFrame()
	if bp := c2.Paths().BakeFill(p1, canvas.FillNonZero, 1); bp == nil || !bp.Img.OK {
		t.Fatal("expected c2 to recover BakeFill after LowMemory")
	}
	h.Runtime.AtlasPool.EndFrame()

	// Verify O(1) LRU eviction order with a 3-entry bounded cache.
	lru := canvas.NewPathCacheWithCap(h.Runtime, 3)
	h.Runtime.AtlasPool.BeginFrame()
	k1 := canvas.HashPathForTest(p1, false, 0, canvas.FillNonZero, 1)
	k2 := canvas.HashPathForTest(p2, false, 0, canvas.FillNonZero, 1)
	k3 := canvas.HashPathForTest(p3, false, 0, canvas.FillNonZero, 1)
	k4 := canvas.HashPathForTest(p4, false, 0, canvas.FillNonZero, 1)

	lru.BakeFill(p1, canvas.FillNonZero, 1)
	lru.BakeFill(p2, canvas.FillNonZero, 1)
	lru.BakeFill(p3, canvas.FillNonZero, 1)
	// Touch p1 so p2 becomes LRU tail.
	lru.BakeFill(p1, canvas.FillNonZero, 1)
	// Inserting p4 must evict only p2 (tail), leaving {p4, p1, p3}.
	lru.BakeFill(p4, canvas.FillNonZero, 1)
	h.Runtime.AtlasPool.EndFrame()

	if lru.Len() != 3 {
		t.Fatalf("expected bounded LRU len 3, got %d", lru.Len())
	}
	if canvas.PathCacheHasKeyForTest(lru, k2) {
		t.Fatal("expected LRU tail p2 to be evicted first")
	}
	for _, k := range []uint64{k1, k3, k4} {
		if !canvas.PathCacheHasKeyForTest(lru, k) {
			t.Fatalf("expected key %x to remain in LRU cache", k)
		}
	}

	// Trim(1) keeps only the MRU item (p4).
	lru.Trim(1)
	if lru.Len() != 1 {
		t.Fatalf("expected Trim(1) to keep 1 entry, got %d", lru.Len())
	}
	if !canvas.PathCacheHasKeyForTest(lru, k4) {
		t.Fatal("expected MRU p4 to survive Trim(1)")
	}

	buf := make([]scene.Primitive, 0, 4)
	allocs := testing.AllocsPerRun(100, func() {
		buf = lru.EmitFill(buf[:0], 0, p4, canvas.FillNonZero, 1, 5, 5, 0, 0xFFFFFFFF)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on cached LRU EmitFill, got %v", allocs)
	}

	// Evicting 200 distinct bakes from a cap-16 PathCache keeps AtlasPool.MaskCount() <= 16 and preserves origin on rehydrate.
	bounded := canvas.NewPathCacheWithCap(h.Runtime, 16)
	bounded.Clear()
	h.Runtime.AtlasPool.BeginFrame()
	var pbOff canvas.PathBuilder
	pbOff.MoveTo(10, 20)
	pbOff.LineTo(30, 20)
	pbOff.LineTo(20, 40)
	pbOff.Close()
	bpOrig := bounded.BakeFill(pbOff.Commands(), canvas.FillNonZero, 2)
	if bpOrig == nil || bpOrig.Origin[0] >= 10 || bpOrig.Origin[1] >= 20 {
		t.Fatalf("expected valid offset Origin near (10,20), got %+v", bpOrig)
	}
	wantOrigin := bpOrig.Origin
	for i := range 200 {
		bounded.BakeFill(makeTri(float32(6+(i%40))+0.1*float32(i/40)), canvas.FillNonZero, 1)
	}
	h.Runtime.AtlasPool.EndFrame()
	if mc := h.Runtime.AtlasPool.MaskCount(); mc > 16 {
		t.Fatalf("expected AtlasPool.MaskCount() <= 16 after LRU eviction, got %d", mc)
	}
	// Re-baking pbOff recovers identical Origin cleanly from ShapeAtlas/PathCache.
	h.Runtime.AtlasPool.BeginFrame()
	bpRe := bounded.BakeFill(pbOff.Commands(), canvas.FillNonZero, 2)
	h.Runtime.AtlasPool.EndFrame()
	if bpRe == nil || bpRe.Origin != wantOrigin {
		t.Fatalf("expected recovered Origin %v, got %+v", wantOrigin, bpRe)
	}
}

func TestCanvasSubChunksPatchAndAuditParity(t *testing.T) {
	var cv *canvas.Canvas
	var sub1, sub2 scene.ChunkID
	bgColor := scene.PackRGBA8(16, 20, 26, 255)
	cInitial := scene.PackRGBA8(40, 120, 220, 255)
	cPatched := scene.PackRGBA8(230, 90, 60, 255)
	cSub2 := scene.PackRGBA8(70, 200, 110, 255)

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   120,
		Height:  80,
		Backend: canvasAuditBackend(),
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				cv = canvas.NewCanvas(s, 0, 0)
				cv.SetDraw(func(c *canvas.Canvas) {
					c.AddPrimitive(scene.InlineRectPrimitive(0, 0, 0, 120, 80, [4]float32{}, 0, bgColor))
				})
				cv.Flush()
				sub1 = cv.AllocSubChunk(2, []scene.Primitive{
					scene.InlineRectPrimitive(0, 10, 10, 40, 40, [4]float32{}, 0, cInitial),
				})
				sub2 = cv.AllocSubChunk(3, []scene.Primitive{
					scene.InlineRectPrimitive(0, 60, 10, 40, 40, [4]float32{}, 0, cSub2),
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	if cv.SubChunkCount() != 2 || sub1 == 0 || sub2 == 0 {
		t.Fatalf("expected 2 allocated sub-chunks, got count=%d sub1=%v sub2=%v", cv.SubChunkCount(), sub1, sub2)
	}

	// Base Flush() must leave independent sub-chunks untouched.
	cv.Flush()
	if cv.SubChunkCount() != 2 {
		t.Fatalf("expected sub-chunks to survive Flush, got count=%d", cv.SubChunkCount())
	}

	// PatchSubChunk in place must run with 0 allocs/op.
	patchedPrim := scene.InlineRectPrimitive(0, 10, 10, 40, 40, [4]float32{}, 0, cPatched)
	allocs := testing.AllocsPerRun(50, func() {
		if !cv.PatchSubChunk(sub1, 0, patchedPrim) {
			t.Fatal("PatchSubChunk failed")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on PatchSubChunk, got %v", allocs)
	}

	h.StepFrame(8 * time.Millisecond)

	// Verify GPU/software output matches a fresh scene with patched primitive.
	h.AssertAuditParity(t, func(sc *scene.Scene) {
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 120, 80, [4]float32{}, 0, bgColor),
		})
		sc.AllocChunk(0, 2, []scene.Primitive{patchedPrim})
		sc.AllocChunk(0, 3, []scene.Primitive{
			scene.InlineRectPrimitive(0, 60, 10, 40, 40, [4]float32{}, 0, cSub2),
		})
	}, 0)

	// Explicit FreeSubChunk removes only sub2; Canvas.Free() cleans up remaining sub1.
	if !cv.FreeSubChunk(sub2) || cv.SubChunkCount() != 1 || cv.FreeSubChunk(sub2) {
		t.Fatalf("unexpected FreeSubChunk behavior, count=%d", cv.SubChunkCount())
	}
	beforeFree := h.Surface.Scene().Slab().Stats().LiveChunks
	cv.Free()
	afterFree := h.Surface.Scene().Slab().Stats().LiveChunks
	if cv.SubChunkCount() != 0 || afterFree != beforeFree-2 {
		t.Fatalf("expected Canvas.Free to release base + remaining sub-chunk (%d -> %d)", beforeFree, afterFree)
	}
}

func TestCanvasUnpinImageGranular(t *testing.T) {
	t.Parallel()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 128, Height: 96, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	c := canvas.NewCanvas(h.Surface, 0, 1)
	defer c.Free()

	pix := make([]byte, 8*8*4)
	for i := range pix {
		pix[i] = 200
	}
	t1, ok1 := c.PinImage(8, 8, 32, gpu.FormatBGRA8Premul, pix)
	t2, ok2 := c.PinImage(8, 8, 32, gpu.FormatBGRA8Premul, pix)
	t3, ok3 := c.PinImage(8, 8, 32, gpu.FormatBGRA8Premul, pix)
	if !ok1 || !ok2 || !ok3 || c.PinnedCount() != 3 {
		t.Fatalf("expected 3 pinned tiles, got ok=(%v,%v,%v) count=%d", ok1, ok2, ok3, c.PinnedCount())
	}
	tileBytes := uint64(8 * 8 * 4)
	if used := h.Runtime.Images.UsedBytes(); used != 3*tileBytes {
		t.Fatalf("expected %d image cache bytes, got %d", 3*tileBytes, used)
	}

	// Unpin middle tile: remaining tiles stay intact and UsedBytes drops by 1 tile.
	if !c.UnpinImage(t2) || c.PinnedCount() != 2 {
		t.Fatalf("expected UnpinImage(t2) to succeed cleanly, count=%d", c.PinnedCount())
	}
	if c.UnpinImage(t2) {
		t.Fatal("expected duplicate UnpinImage(t2) to return false")
	}
	if used := h.Runtime.Images.UsedBytes(); used != 2*tileBytes {
		t.Fatalf("expected %d image cache bytes after UnpinImage(t2), got %d", 2*tileBytes, used)
	}
	if !h.Runtime.Images.Has(t1.ID, t1.Generation) || h.Runtime.Images.Has(t2.ID, t2.Generation) || !h.Runtime.Images.Has(t3.ID, t3.Generation) {
		t.Fatalf("expected t1 & t3 to remain resident and t2 removed")
	}

	c.UnpinAll()
	if c.PinnedCount() != 0 || h.Runtime.Images.UsedBytes() != 0 {
		t.Fatalf("expected UnpinAll to release all bytes, count=%d used=%d", c.PinnedCount(), h.Runtime.Images.UsedBytes())
	}
}

func TestCanvasPersistentAndTransientHitRegions(t *testing.T) {
	t.Parallel()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 128, Height: 96, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	c1 := canvas.NewCanvas(h.Surface, 0, 1)
	c2 := canvas.NewCanvas(h.Surface, 0, 2)

	c1.AddPersistentHitRegion(hit.Region{NodeID: 101, Bounds: driver.RectF{X: 0, Y: 0, W: 40, H: 40}, Flags: hit.FlagHoverable})
	c1.AddPersistentHitRegion(hit.Region{NodeID: 102, Bounds: driver.RectF{X: 40, Y: 0, W: 40, H: 40}, Flags: hit.FlagHoverable})
	c1.SetDraw(func(c *canvas.Canvas) {
		c.AddHitRegion(hit.Region{NodeID: 201, Bounds: driver.RectF{X: 0, Y: 40, W: 40, H: 40}, Flags: hit.FlagHoverable})
	})
	c1.Flush()
	c2.AddPersistentHitRegion(hit.Region{NodeID: 301, Bounds: driver.RectF{X: 80, Y: 0, W: 40, H: 40}, Flags: hit.FlagHoverable})

	if h.Surface.Hit().Len() != 4 {
		t.Fatalf("expected 4 hit regions, got %d", h.Surface.Hit().Len())
	}

	// Flushing c1 clears c1's previous transient region and re-emits it cleanly, leaving persistent regions intact.
	c1.SetDraw(func(c *canvas.Canvas) {})
	c1.Flush()
	if _, ok := h.Surface.Hit().Find(201); ok {
		t.Fatal("expected c1 transient region 201 to be cleared on Flush")
	}
	for _, id := range []uint64{101, 102, 301} {
		if _, ok := h.Surface.Hit().Find(id); !ok {
			t.Fatalf("expected persistent region %d to survive Flush", id)
		}
	}

	// Remove one persistent region from c1.
	if !c1.RemovePersistentHitRegion(101) || c1.RemovePersistentHitRegion(301) {
		t.Fatal("expected RemovePersistentHitRegion to only remove regions owned by c1")
	}
	if _, ok := h.Surface.Hit().Find(102); !ok {
		t.Fatal("expected c1 persistent region 102 to remain")
	}

	// Free c1: clears 102 while leaving c2's 301 untouched.
	c1.Free()
	if _, ok := h.Surface.Hit().Find(102); ok {
		t.Fatal("expected c1.Free to remove remaining persistent region 102")
	}
	if _, ok := h.Surface.Hit().Find(301); !ok {
		t.Fatal("expected c2 persistent region 301 to remain after c1.Free")
	}
	c2.Free()
	if h.Surface.Hit().Len() != 0 {
		t.Fatalf("expected 0 hit regions after c2.Free, got %d", h.Surface.Hit().Len())
	}
}

func TestPathCacheRasterExtentClamp(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	pc := canvas.NewPathCache(rt)
	var pb canvas.PathBuilder
	pb.MoveTo(0, 0)
	pb.LineTo(1e25, 20)
	_, w, h, _ := canvas.PathCacheRasterizeForTest(pc, pb.Commands(), true, 2, canvas.FillEvenOdd, 1)
	if w != 2048 || h <= 1 {
		t.Fatalf("rasterize huge path = (%d, %d), want w=2048 and h>1", w, h)
	}
}
