package engine_test

import (
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
)

func TestSurfaceHitRouterZeroL2HoverAndCursor(t *testing.T) {
	var onEventCalls int
	var btnLook binding.LookID
	var btnParam scene.ParamID
	var tbl *binding.Table

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  200,
		Height: 120,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				sc := s.Scene()
				tbl = s.Bindings()
				tIdle := tbl.AddColorToken(binding.PremulRGBA(0.2, 0.2, 0.25, 1))
				tHover := tbl.AddColorToken(binding.PremulRGBA(0.3, 0.7, 0.95, 1))
				btnLook = tbl.AddLook(binding.DefaultLookSpec)
				btnParam, _ = sc.Params().Alloc(scene.ParamEntry{})
				tbl.AddColorBinding(binding.ColorBindingSpec{
					Target: btnParam,
					Base:   tIdle,
					Hover:  tHover,
					Look:   btnLook,
					Mix:    binding.MixOklab,
				})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 20, 20, 100, 40, [4]float32{6, 6, 6, 6}, 0, btnParam, 0),
				})
				s.Hit().Reset()
				s.Hit().Add(hit.Region{
					NodeID: 1,
					Layer:  0,
					Look:   btnLook,
					Bounds: platform.RectF{X: 20, Y: 20, W: 100, H: 40},
					Cursor: platform.CursorPointer,
					Flags:  hit.FlagHoverable | hit.FlagPressable,
					// HasHandler == false: hover must settle without calling OnEvent.
				})
			},
			OnEvent: func(s *engine.Surface, ev platform.SurfaceEvent) platform.EventOutcome {
				onEventCalls++
				return platform.OutcomeHandled
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	// Sweep pointer over Look-backed button -> updates cursor + LookHovered with 0 OnEvent calls.
	h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 50, Y: 35})
	if onEventCalls != 0 {
		t.Fatalf("expected 0 L2 OnEvent callbacks on passive hover, got %d", onEventCalls)
	}
	if h.Cursor() != platform.CursorPointer {
		t.Fatalf("expected CursorPointer, got %v", h.Cursor())
	}
	if tbl.LookFlagsOf(btnLook)&binding.LookHovered == 0 {
		t.Fatal("expected LookHovered set by hit.Router")
	}

	// Animate hover spring to completion.
	for range 80 {
		if !h.StepFrame(8 * time.Millisecond) {
			break
		}
	}
	col := h.Surface.Scene().Params().Entries()[btnParam].Color
	if col[2] < 0.8 {
		t.Fatalf("expected settled hover tint in Scene ParamTable, got %v", col)
	}
}

func TestTextBlockEditAuditParityRecolorAndIME(t *testing.T) {
	var tb *engine.TextBlock
	var fgParam, selParam scene.ParamID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   220,
		Height:  100,
		Backend: stage2Backends()[len(stage2Backends())-1],
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				fgParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.95, 0.98, 1)})
				selParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.45, 0.85, 0.45)})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 220, 100, [4]float32{}, 0, scene.PackRGBA8(18, 22, 28, 255)),
				})
				tb = engine.NewTextBlock(s, engine.TextBlockSpec{
					Layer:    0,
					ZOrder:   1,
					FgParam:  fgParam,
					SelParam: selParam,
					Shade:    text.Flat,
					Params:   text.Params{Text: "Hello", Style: text.Style{Size: 16}, Width: 200},
				})
				tb.Sync()
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&(content.DirtyLayout|content.DirtyPaint) != 0 && tb != nil {
					tb.Sync()
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness(metal): %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	// Incremental TextBlock edit + selection + IME without DirtyTree rebuild.
	beforeRebuilds := h.Runtime.Probe.Summary().RootRebuilds
	tb.SetText("Hello Etch!")
	tb.SetSelection(0, 5, 11, true)
	tb.SyncIME(10, 12, platform.TextPurposeNormal, true)
	h.StepFrame(8 * time.Millisecond)

	if h.Runtime.Probe.Summary().RootRebuilds != beforeRebuilds {
		t.Fatalf("TextBlock edit triggered unwanted RootRebuild (%d -> %d)", beforeRebuilds, h.Runtime.Probe.Summary().RootRebuilds)
	}
	tis := h.TextInputState()
	if !tis.Active || tis.Caret.H <= 0 {
		t.Fatalf("expected active IME caret rect, got on=%v caret=%+v", tis.Active, tis.Caret)
	}

	// Verify Metal incremental edit pixel-matches a clean fresh full rebuild.
	h.AssertAuditParity(t, func(sc *scene.Scene) {
		pFg, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.95, 0.98, 1)})
		pSel, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.45, 0.85, 0.45)})
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 220, 100, [4]float32{}, 0, scene.PackRGBA8(18, 22, 28, 255)),
		})
		l := h.Runtime.Text.Layout(text.Params{Text: "Hello Etch!", Style: text.Style{Size: 16}, Width: 200})
		var prims []scene.Primitive
		for _, r := range l.SelectionVisual(0, 5, false) {
			prims = append(prims, scene.RectPrimitive(0, r.X, r.Y, r.W, r.H, [4]float32{}, 0, pSel, 0))
		}
		for li := range l.Lines {
			prims = h.Runtime.Text.AppendLinePrimitives(prims, l, li, 0, pFg, 0, 1, text.Flat, false)
		}
		cx, cy, ch := l.Caret(11)
		prims = append(prims, scene.RectPrimitive(0, cx, cy, 1.5, ch, [4]float32{}, 0, pFg, 0))
		sc.AllocChunk(0, 1, prims)
	}, 1)

	// Verify selection/caret updates leave glyph ChunkID primitives untouched and allocate 0 bytes.
	glyphPrimsBefore := append([]scene.Primitive(nil), h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())...)
	// Warm once so selPrims/selBuf hit steady-state capacity, then assert 0 allocs/op.
	tb.SetSelection(1, 6, 6, true)
	tb.Sync()
	tb.SyncIME(10, 12, platform.TextPurposeNormal, true)
	caretFlip := 0
	allocs := testing.AllocsPerRun(50, func() {
		caretFlip++
		if caretFlip&1 == 0 {
			tb.SetSelection(0, 5, 5, true)
		} else {
			tb.SetSelection(1, 6, 6, true)
		}
		tb.Sync()
		tb.SyncIME(10, 12, platform.TextPurposeNormal, true)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on TextBlock SetSelection+Sync+SyncIME, got %v", allocs)
	}
	glyphPrimsAfter := h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())
	if len(glyphPrimsAfter) != len(glyphPrimsBefore) || glyphPrimsAfter[0] != glyphPrimsBefore[0] {
		t.Fatal("expected selection/caret update not to rewrite glyph ChunkID")
	}
}

func TestPathCacheCanvasAndAccessSync(t *testing.T) {
	var canvas *engine.Canvas
	var imgHandle gpu.ImageHandle
	var acc *engine.AccessSync
	pb := &engine.PathBuilder{}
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
				canvas = engine.NewCanvas(s, 0, 1)
				pix := make([]byte, 4*4*4)
				for i := range 16 {
					pix[i*4+0], pix[i*4+1], pix[i*4+2], pix[i*4+3] = 200, 100, 50, 255
				}
				imgHandle, _ = canvas.PinImage(4, 4, 16, gpu.FormatBGRA8Premul, pix)
				canvas.SetDraw(func(c *engine.Canvas) {
					c.AddImage(imgHandle, 4, 4, 16, 16, 2, 0)
					c.AddPathFill(pb.Commands(), engine.FillNonZero, 0, 0, 0, scene.PackRGBA8(255, 255, 255, 255))
				})
				canvas.SetDrawOver(func(c *engine.Canvas) {
					c.AddPathStroke(pb.Commands(), 2, 0, 0, 0, scene.PackRGBA8(80, 200, 255, 255))
				})
				canvas.Flush()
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
	acc.Upsert(platform.AccessNode{ID: 1, Label: "Canvas", Role: platform.RoleGroup, Bounds: platform.RectF{W: 128, H: 96}})
	acc.Upsert(platform.AccessNode{ID: 2, ParentID: 1, Label: "Vector", Role: platform.RoleButton, Bounds: platform.RectF{X: 10, Y: 10, W: 70, H: 50}})
	acc.SetFocus(2)

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	// AccessibilityOff: AccessSync must NOT emit anything while disabled.
	acc.Flush(h.Surface)
	if tree, gen := h.AccessTree(); tree != nil || gen != 0 {
		t.Fatalf("expected 0 AT updates when AccessibilityOff, got tree=%v gen=%d", tree, gen)
	}

	// Simulate low memory reclaim on ShapeAtlas, then verify PathCache re-bakes seamlessly!
	bp1 := canvas.Paths().BakeFill(pb.Commands(), engine.FillNonZero, 1)
	if bp1 == nil || !bp1.Img.OK {
		t.Fatal("expected valid BakedPath")
	}
	h.Runtime.AtlasPool.SetResidency(platform.ResidencyLowMemory)
	bp2 := canvas.Paths().BakeFill(pb.Commands(), engine.FillNonZero, 1)
	if bp2 == nil || !bp2.Img.OK {
		t.Fatal("expected PathCache to recover after ShapeAtlas reclaim")
	}

	// AccessibilityOn pushes initial tree via AccessDelta, then updates only changed node.
	h.SendEvent(platform.SurfaceEvent{Kind: platform.AccessibilityOn})
	h.StepFrame(8 * time.Millisecond)
	tree, gen1 := h.AccessTree()
	if tree == nil || len(tree.Nodes) != 2 || tree.Focus != 2 {
		t.Fatalf("expected 2 AT nodes + focus 2, got tree=%+v", tree)
	}
	acc.Upsert(platform.AccessNode{ID: 2, ParentID: 1, Label: "Vector Updated", Role: platform.RoleButton, Bounds: platform.RectF{X: 10, Y: 10, W: 70, H: 50}})
	h.Surface.MarkDirty(content.DirtyAccess)
	h.StepFrame(8 * time.Millisecond)
	tree2, gen2 := h.AccessTree()
	if gen2 <= gen1 || tree2.Nodes[1].Label != "Vector Updated" {
		t.Fatalf("expected incremental delta update gen %d -> %d, tree=%+v", gen1, gen2, tree2)
	}

	// AccessibilityOff -> AccessibilityOn re-emits clean reset tree.
	h.SendEvent(platform.SurfaceEvent{Kind: platform.AccessibilityOff})
	acc.Flush(h.Surface)
	h.SendEvent(platform.SurfaceEvent{Kind: platform.AccessibilityOn})
	h.StepFrame(8 * time.Millisecond)
	_, gen3 := h.AccessTree()
	if gen3 <= gen2 {
		t.Fatalf("expected AccessSync re-sync on AccessibilityOff->On toggle, gen2=%d gen3=%d", gen2, gen3)
	}
	canvas.Free()
}

func TestPathCacheSharedLRUAndZeroAllocHit(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 128, Height: 96, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	c1 := engine.NewCanvas(h.Surface, 0, 1)
	c2 := engine.NewCanvas(h.Surface, 0, 2)
	if h.Runtime.Paths == nil || c1.Paths() != h.Runtime.Paths || c2.Paths() != h.Runtime.Paths {
		t.Fatalf("expected Canvases to share Runtime.Paths (%p), got c1=%p c2=%p", h.Runtime.Paths, c1.Paths(), c2.Paths())
	}

	makeTri := func(w float32) []engine.PathCmd {
		var pb engine.PathBuilder
		pb.MoveTo(0, 0)
		pb.LineTo(w, 0)
		pb.LineTo(w*0.5, w)
		pb.Close()
		return pb.Commands()
	}
	p1, p2, p3, p4 := makeTri(10), makeTri(14), makeTri(18), makeTri(22)

	h.Runtime.AtlasPool.BeginFrame()
	if bp := c1.Paths().BakeFill(p1, engine.FillNonZero, 1); bp == nil || !bp.Img.OK {
		t.Fatal("expected p1 bake on shared PathCache")
	}
	h.Runtime.AtlasPool.EndFrame()
	if h.Runtime.Paths.Len() != 1 {
		t.Fatalf("expected Runtime.Paths len 1, got %d", h.Runtime.Paths.Len())
	}

	// LowMemory clears shared Runtime.Paths and recovers cleanly on next bake.
	h.Runtime.SetResidency(platform.ResidencyLowMemory)
	if h.Runtime.Paths.Len() != 0 {
		t.Fatalf("expected LowMemory to clear Runtime.Paths, got %d", h.Runtime.Paths.Len())
	}
	h.Runtime.AtlasPool.BeginFrame()
	if bp := c2.Paths().BakeFill(p1, engine.FillNonZero, 1); bp == nil || !bp.Img.OK {
		t.Fatal("expected c2 to recover BakeFill after LowMemory")
	}
	h.Runtime.AtlasPool.EndFrame()

	// Verify O(1) LRU eviction order with a 3-entry bounded cache.
	lru := engine.NewPathCacheWithCap(h.Runtime, 3)
	h.Runtime.AtlasPool.BeginFrame()
	k1 := engine.HashPathForTest(p1, false, 0, engine.FillNonZero, 1)
	k2 := engine.HashPathForTest(p2, false, 0, engine.FillNonZero, 1)
	k3 := engine.HashPathForTest(p3, false, 0, engine.FillNonZero, 1)
	k4 := engine.HashPathForTest(p4, false, 0, engine.FillNonZero, 1)

	lru.BakeFill(p1, engine.FillNonZero, 1)
	lru.BakeFill(p2, engine.FillNonZero, 1)
	lru.BakeFill(p3, engine.FillNonZero, 1)
	// Touch p1 so p2 becomes LRU tail.
	lru.BakeFill(p1, engine.FillNonZero, 1)
	// Inserting p4 must evict only p2 (tail), leaving {p4, p1, p3}.
	lru.BakeFill(p4, engine.FillNonZero, 1)
	h.Runtime.AtlasPool.EndFrame()

	if lru.Len() != 3 {
		t.Fatalf("expected bounded LRU len 3, got %d", lru.Len())
	}
	if engine.PathCacheHasKeyForTest(lru, k2) {
		t.Fatal("expected LRU tail p2 to be evicted first")
	}
	for _, k := range []uint64{k1, k3, k4} {
		if !engine.PathCacheHasKeyForTest(lru, k) {
			t.Fatalf("expected key %x to remain in LRU cache", k)
		}
	}

	// Trim(1) keeps only the MRU item (p4).
	lru.Trim(1)
	if lru.Len() != 1 {
		t.Fatalf("expected Trim(1) to keep 1 entry, got %d", lru.Len())
	}
	if !engine.PathCacheHasKeyForTest(lru, k4) {
		t.Fatal("expected MRU p4 to survive Trim(1)")
	}

	buf := make([]scene.Primitive, 0, 4)
	allocs := testing.AllocsPerRun(100, func() {
		buf = lru.EmitFill(buf[:0], 0, p4, engine.FillNonZero, 1, 5, 5, 0, 0xFFFFFFFF)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on cached LRU EmitFill, got %v", allocs)
	}

	// Evicting 200 distinct bakes from a cap-16 PathCache keeps AtlasPool.MaskCount() <= 16 and preserves origin on rehydrate.
	bounded := engine.NewPathCacheWithCap(h.Runtime, 16)
	bounded.Clear()
	h.Runtime.AtlasPool.BeginFrame()
	var pbOff engine.PathBuilder
	pbOff.MoveTo(10, 20)
	pbOff.LineTo(30, 20)
	pbOff.LineTo(20, 40)
	pbOff.Close()
	bpOrig := bounded.BakeFill(pbOff.Commands(), engine.FillNonZero, 2)
	if bpOrig == nil || bpOrig.Origin[0] >= 10 || bpOrig.Origin[1] >= 20 {
		t.Fatalf("expected valid offset Origin near (10,20), got %+v", bpOrig)
	}
	wantOrigin := bpOrig.Origin
	for i := range 200 {
		bounded.BakeFill(makeTri(float32(6+(i%40))+0.1*float32(i/40)), engine.FillNonZero, 1)
	}
	h.Runtime.AtlasPool.EndFrame()
	if mc := h.Runtime.AtlasPool.MaskCount(); mc > 16 {
		t.Fatalf("expected AtlasPool.MaskCount() <= 16 after LRU eviction, got %d", mc)
	}
	// Re-baking pbOff recovers identical Origin cleanly from ShapeAtlas/PathCache.
	h.Runtime.AtlasPool.BeginFrame()
	bpRe := bounded.BakeFill(pbOff.Commands(), engine.FillNonZero, 2)
	h.Runtime.AtlasPool.EndFrame()
	if bpRe == nil || bpRe.Origin != wantOrigin {
		t.Fatalf("expected recovered Origin %v, got %+v", wantOrigin, bpRe)
	}
}

func TestCanvasSubChunksPatchAndAuditParity(t *testing.T) {
	var canvas *engine.Canvas
	var sub1, sub2 scene.ChunkID
	bgColor := scene.PackRGBA8(16, 20, 26, 255)
	cInitial := scene.PackRGBA8(40, 120, 220, 255)
	cPatched := scene.PackRGBA8(230, 90, 60, 255)
	cSub2 := scene.PackRGBA8(70, 200, 110, 255)

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   120,
		Height:  80,
		Backend: stage2Backends()[len(stage2Backends())-1],
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				canvas = engine.NewCanvas(s, 0, 0)
				canvas.SetDraw(func(c *engine.Canvas) {
					c.AddPrimitive(scene.InlineRectPrimitive(0, 0, 0, 120, 80, [4]float32{}, 0, bgColor))
				})
				canvas.Flush()
				sub1 = canvas.AllocSubChunk(2, []scene.Primitive{
					scene.InlineRectPrimitive(0, 10, 10, 40, 40, [4]float32{}, 0, cInitial),
				})
				sub2 = canvas.AllocSubChunk(3, []scene.Primitive{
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

	if canvas.SubChunkCount() != 2 || sub1 == 0 || sub2 == 0 {
		t.Fatalf("expected 2 allocated sub-chunks, got count=%d sub1=%v sub2=%v", canvas.SubChunkCount(), sub1, sub2)
	}

	// Base Flush() must leave independent sub-chunks untouched.
	canvas.Flush()
	if canvas.SubChunkCount() != 2 {
		t.Fatalf("expected sub-chunks to survive Flush, got count=%d", canvas.SubChunkCount())
	}

	// PatchSubChunk in place must run with 0 allocs/op.
	patchedPrim := scene.InlineRectPrimitive(0, 10, 10, 40, 40, [4]float32{}, 0, cPatched)
	allocs := testing.AllocsPerRun(50, func() {
		if !canvas.PatchSubChunk(sub1, 0, patchedPrim) {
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
	if !canvas.FreeSubChunk(sub2) || canvas.SubChunkCount() != 1 || canvas.FreeSubChunk(sub2) {
		t.Fatalf("unexpected FreeSubChunk behavior, count=%d", canvas.SubChunkCount())
	}
	beforeFree := h.Surface.Scene().Slab().Stats().LiveChunks
	canvas.Free()
	afterFree := h.Surface.Scene().Slab().Stats().LiveChunks
	if canvas.SubChunkCount() != 0 || afterFree != beforeFree-2 {
		t.Fatalf("expected Canvas.Free to release base + remaining sub-chunk (%d -> %d)", beforeFree, afterFree)
	}
}

func TestCanvasUnpinImageGranular(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 128, Height: 96, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	c := engine.NewCanvas(h.Surface, 0, 1)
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
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 128, Height: 96, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	c1 := engine.NewCanvas(h.Surface, 0, 1)
	c2 := engine.NewCanvas(h.Surface, 0, 2)

	c1.AddPersistentHitRegion(hit.Region{NodeID: 101, Bounds: platform.RectF{X: 0, Y: 0, W: 40, H: 40}, Flags: hit.FlagHoverable})
	c1.AddPersistentHitRegion(hit.Region{NodeID: 102, Bounds: platform.RectF{X: 40, Y: 0, W: 40, H: 40}, Flags: hit.FlagHoverable})
	c1.SetDraw(func(c *engine.Canvas) {
		c.AddHitRegion(hit.Region{NodeID: 201, Bounds: platform.RectF{X: 0, Y: 40, W: 40, H: 40}, Flags: hit.FlagHoverable})
	})
	c1.Flush()
	c2.AddPersistentHitRegion(hit.Region{NodeID: 301, Bounds: platform.RectF{X: 80, Y: 0, W: 40, H: 40}, Flags: hit.FlagHoverable})

	if h.Surface.Hit().Len() != 4 {
		t.Fatalf("expected 4 hit regions, got %d", h.Surface.Hit().Len())
	}

	// Flushing c1 clears c1's previous transient region and re-emits it cleanly, leaving persistent regions intact.
	c1.SetDraw(func(c *engine.Canvas) {})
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

func TestSurfaceZeroL2ScrollRouting(t *testing.T) {
	var onEventCalls int
	var scrollTrack motion.TrackID
	var layer scene.LayerID

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  200,
		Height: 160,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				sc := s.Scene()
				scrollTrack = s.Motion().AddScroll(motion.ScrollSpec{
					MinOffset:    0,
					MaxOffset:    800,
					ViewportSize: 160,
				}, 0)
				layer, _ = sc.Layers().Alloc(scene.LayerDesc{
					Parent:    0,
					Flags:     scene.LayerVisible | scene.LayerInMotion | scene.LayerClipRect,
					Opacity:   1,
					Transform: scene.IdentityTransform(),
					ClipBounds: platform.RectF{
						W: 200, H: 160,
					},
				})
				sc.AllocChunk(layer, 0, []scene.Primitive{
					scene.InlineRectPrimitive(layer, 10, 10, 180, 300, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(60, 130, 220, 255)),
				})
				s.Hit().Reset()
				s.Hit().Add(hit.Region{
					NodeID:  1,
					Layer:   0,
					Bounds:  platform.RectF{W: 200, H: 160},
					Flags:   hit.FlagScrollable | hit.FlagOpaque,
					ScrollY: scrollTrack,
					// HasHandler == false: scroll must route completely inside L1!
				})
			},
			OnEvent: func(s *engine.Surface, ev platform.SurfaceEvent) platform.EventOutcome {
				onEventCalls++
				return platform.OutcomeHandled
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	// Send trackpad scroll gesture over Surface -> drives scrollTrack smoothly with 0 L2 OnEvent calls.
	h.SendEvent(platform.SurfaceEvent{
		Kind:        platform.PointerScroll,
		X:           80,
		Y:           80,
		DY:          40,
		Precise:     true,
		ScrollPhase: platform.ScrollPhaseBegan,
		Timestamp:   16 * time.Millisecond,
	})
	h.SendEvent(platform.SurfaceEvent{
		Kind:        platform.PointerScroll,
		X:           80,
		Y:           80,
		DY:          50,
		Precise:     true,
		ScrollPhase: platform.ScrollPhaseChanged,
		Timestamp:   32 * time.Millisecond,
	})
	h.SendEvent(platform.SurfaceEvent{
		Kind:        platform.PointerScroll,
		X:           80,
		Y:           80,
		DY:          0,
		Precise:     true,
		ScrollPhase: platform.ScrollPhaseEnded,
		Timestamp:   48 * time.Millisecond,
	})

	if onEventCalls != 0 {
		t.Fatalf("expected 0 L2 OnEvent callbacks on passive L1 PointerScroll, got %d", onEventCalls)
	}
	if got := h.Surface.LastHit(); !got.ScrollHandled || got.NeedsL2 || got.ScrollTarget != 1 {
		t.Fatalf("expected LastHit.ScrollHandled=true ScrollTarget=1 NeedsL2=false, got %+v", got)
	}
	offAfterDrag, ok := h.Surface.Motion().Value(scrollTrack)
	if !ok || offAfterDrag < 80 {
		t.Fatalf("expected scrollTrack offset >= 80 after drag, got %v ok=%v", offAfterDrag, ok)
	}

	// Coasting steps animate motion without calling L2 OnEvent.
	h.StepFrame(8 * time.Millisecond)
	h.StepFrame(8 * time.Millisecond)
	if onEventCalls != 0 {
		t.Fatalf("expected 0 L2 OnEvent callbacks during scroll coast, got %d", onEventCalls)
	}
	offAfterCoast, _ := h.Surface.Motion().Value(scrollTrack)
	if offAfterCoast <= offAfterDrag {
		t.Fatalf("expected momentum coast beyond %v, got %v", offAfterDrag, offAfterCoast)
	}
}

func TestSlabAutoPinProtectsTextBlockFromHiddenShrink(t *testing.T) {
	var tb *engine.TextBlock
	var fgParam scene.ParamID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   180,
		Height:  80,
		Backend: "software",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				fgParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
				tb = engine.NewTextBlock(s, engine.TextBlockSpec{
					Layer:   0,
					ZOrder:  1,
					FgParam: fgParam,
					Shade:   text.Flat,
					Params:  text.Params{Text: "Retained glyphs!", Style: text.Style{Size: 16}, Width: 160},
				})
				tb.Sync()
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyPaint != 0 && tb != nil {
					tb.Sync()
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	maskPage := h.Runtime.AtlasPool.Mask.Page(0)
	if maskPage == nil || maskPage.Pins() == 0 {
		t.Fatalf("expected auto-pin on active TextBlock Mask page 0, got page=%v", maskPage)
	}

	// Hidden residency shrink must NOT reclaim the pinned glyph page.
	genBefore := maskPage.Generation()
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceHidden})
	h.Advance(6 * time.Second)
	if maskPage.Generation() != genBefore || maskPage.Pins() == 0 {
		t.Fatalf("expected pinned glyph page to survive ResidencyHidden shrink, gen=%d->%d pins=%d", genBefore, maskPage.Generation(), maskPage.Pins())
	}

	// Forced repack bumps RepackEpoch -> next frame auto-rebuilds TextBlock cleanly.
	h.Runtime.AtlasPool.Mask.ForceReset()
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceShown})
	h.StepFrame(8 * time.Millisecond)
	h.StepFrame(8 * time.Millisecond)

	h.AssertAuditParity(t, func(sc *scene.Scene) {
		pFg, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
		l := h.Runtime.Text.Layout(text.Params{Text: "Retained glyphs!", Style: text.Style{Size: 16}, Width: 160})
		var prims []scene.Primitive
		for li := range l.Lines {
			prims = h.Runtime.Text.AppendLinePrimitives(prims, l, li, 0, pFg, 0, 1, text.Flat, false)
		}
		sc.AllocChunk(0, 1, prims)
	}, 0)

	tb.Free()
	if maskPage.Pins() != 0 {
		t.Fatalf("expected Mask page pins to drop to 0 after TextBlock.Free(), got %d", maskPage.Pins())
	}
}

func BenchmarkTextBlockRecolor0Alloc(b *testing.B) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	r := software.NewRenderer(128, 64, 1)
	defer r.Destroy()
	s := engine.NewSurface(engine.SurfaceOptions{Runtime: rt, Renderer: r, NoResidencyTimer: true})
	fg, _ := s.Scene().Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
	tb := engine.NewTextBlock(s, engine.TextBlockSpec{
		FgParam: fg,
		Params:  text.Params{Text: "Bench recolor", Style: text.Style{Size: 15}},
	})
	tb.Sync()
	cA := binding.PremulRGBA(0.9, 0.2, 0.3, 1)
	cB := binding.PremulRGBA(0.2, 0.8, 0.9, 1)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			tb.SetForeground(cA)
		} else {
			tb.SetForeground(cB)
		}
	}
}

func BenchmarkPathCacheEmitCached(b *testing.B) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	pc := engine.NewPathCache(rt)
	var pb engine.PathBuilder
	pb.MoveTo(4, 4)
	pb.CubicTo(20, 0, 28, 24, 40, 12)
	pb.LineTo(40, 36)
	pb.Close()
	cmds := pb.Commands()
	rt.AtlasPool.BeginFrame()
	pc.BakeFill(cmds, engine.FillNonZero, 2)
	rt.AtlasPool.EndFrame()

	buf := make([]scene.Primitive, 0, 8)
	b.ReportAllocs()
	for b.Loop() {
		buf = pc.EmitFill(buf[:0], 0, cmds, engine.FillNonZero, 2, 10, 10, 0, 0xFFFFFFFF)
	}
}

func TestPathCacheRasterExtentClamp(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	pc := engine.NewPathCache(rt)
	var pb engine.PathBuilder
	pb.MoveTo(0, 0)
	pb.LineTo(1e25, 20)
	_, w, h, _ := engine.PathCacheRasterizeForTest(pc, pb.Commands(), true, 2, engine.FillEvenOdd, 1)
	if w != 2048 || h <= 1 {
		t.Fatalf("rasterize huge path = (%d, %d), want w=2048 and h>1", w, h)
	}
}

func TestCurveGlyphOutlineZoomRotateParity(t *testing.T) {
	renderBackend := func(bk string) []byte {
		var tb *engine.TextBlock
		var lRot scene.LayerID
		h, err := enginetest.NewHarness(enginetest.HarnessOptions{
			Width:   160,
			Height:  96,
			Scale:   2,
			Backend: bk,
			Callbacks: engine.Callbacks{
				OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
					sc := s.Scene()
					ang := float32(0.25)
					z := float32(2.4)
					cA, sA := float32(math.Cos(float64(ang))), float32(math.Sin(float64(ang)))
					lRot, _ = sc.Layers().Alloc(scene.LayerDesc{
						Transform: [6]float32{cA * z, sA * z, -sA * z, cA * z, 28, 12},
						Opacity:   1,
						Flags:     scene.LayerVisible,
					})
					sc.AllocChunk(0, 0, []scene.Primitive{
						scene.InlineRectPrimitive(0, 0, 0, 160, 96, [4]float32{}, 0, scene.PackRGBA8(16, 20, 30, 255)),
					})
					tb = engine.NewTextBlock(s, engine.TextBlockSpec{
						Layer:         lRot,
						ZOrder:        1,
						InlineRGBA:    scene.PackRGBA8(240, 246, 255, 255),
						OutlineCurves: true,
						Params: text.Params{
							Text: "OeA 123",
							Style: text.Style{
								Size: 16,
							},
						},
					})
					tb.Sync()
				},
			},
		})
		if err != nil {
			t.Fatalf("NewHarness(%s): %v", bk, err)
		}
		defer h.Close()
		h.Surface.MarkDirty(content.DirtyTree)
		h.StepFrame(0)
		_, _, pix := h.Surface.Capture()
		if len(pix) == 0 {
			t.Fatalf("empty Capture on %s", bk)
		}
		return append([]byte(nil), pix...)
	}

	swPix := renderBackend("software")
	mtlPix := renderBackend("metal")
	vkPix := renderBackend("vulkan")

	var nonBg int
	for i := 0; i < len(mtlPix); i += 4 {
		if mtlPix[i] > 50 || mtlPix[i+1] > 50 || mtlPix[i+2] > 60 {
			nonBg++
		}
	}
	if nonBg < 100 {
		t.Fatalf("expected non-blank glyph outline coverage, got nonBg=%d", nonBg)
	}

	checkDiff := func(aName, bName string, a, b []byte, maxTol int) {
		var maxDiff int
		var badCount int
		for i := 0; i < len(a); i += 4 {
			for c := range 3 {
				d := int(a[i+c]) - int(b[i+c])
				if d < 0 {
					d = -d
				}
				if d > maxDiff {
					maxDiff = d
				}
				if d > maxTol {
					badCount++
				}
			}
		}
		t.Logf("CurveGlyphOutline %s vs %s maxDelta=%d/255 badChannels=%d", aName, bName, maxDiff, badCount)
		if maxDiff > maxTol {
			t.Fatalf("%s vs %s maxDiff=%d > tol=%d (bad=%d)", aName, bName, maxDiff, maxTol, badCount)
		}
	}

	checkDiff("metal", "vulkan", mtlPix, vkPix, 4)
	checkDiff("metal", "software", mtlPix, swPix, 8)
	checkDiff("vulkan", "software", vkPix, swPix, 8)
}

func TestP6AsyncPipelineStallIsolation(t *testing.T) {
	var stallArmed atomic.Bool
	var builds atomic.Int32
	var commits atomic.Int32
	var scrollTrack motion.TrackID
	var rectChunk scene.ChunkID

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:         320,
		Height:        240,
		Scale:         1,
		RefreshHz:     120,
		Backend:       "software",
		AsyncPipeline: true,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if stallArmed.Load() {
					time.Sleep(15 * time.Millisecond)
				}
				builds.Add(1)
				if rectChunk == 0 {
					sc := s.Scene()
					tbl := s.Bindings()
					scrollTrack = s.Motion().AddScroll(motion.ScrollSpec{
						MinOffset:    0,
						MaxOffset:    1000,
						ViewportSize: 240,
					}, 0)
					layerID, _ := sc.Layers().Alloc(scene.LayerDesc{
						Parent:     0,
						Flags:      scene.LayerVisible | scene.LayerInMotion | scene.LayerClipRect,
						Opacity:    1,
						Transform:  scene.IdentityTransform(),
						ClipBounds: platform.RectF{W: 320, H: 240},
					})
					rectChunk = sc.AllocChunk(layerID, 0, []scene.Primitive{
						scene.InlineRectPrimitive(layerID, 10, 10, 180, 300, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(60, 130, 220, 255)),
					})
					s.Hit().Reset()
					s.Hit().Add(hit.Region{
						NodeID:  1,
						Layer:   0,
						Bounds:  platform.RectF{W: 320, H: 240},
						Flags:   hit.FlagScrollable | hit.FlagOpaque,
						ScrollY: scrollTrack,
					})
					tbl.AddLayerBinding(binding.LayerBindingSpec{
						Target:            layerID,
						BaseScaleX:        1,
						BaseScaleY:        1,
						ExplicitBaseScale: true,
						BaseOpacity:       1,
						ScrollY:           scrollTrack,
					})
				}
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				commits.Add(1)
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	// Frame 0 builds synchronously so initial scene and scroll region exist.
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)
	if builds.Load() != 1 || commits.Load() == 0 {
		t.Fatalf("expected initial synchronous build+commit, got builds=%d commits=%d", builds.Load(), commits.Load())
	}

	stallArmed.Store(true)
	// Trigger a stalling L2 rebuild while sending PointerScroll + StepFrame ticks.
	h.Surface.MarkDirty(content.DirtyTree)
	const frames = 8
	var maxFrame time.Duration
	for f := range frames {
		t0 := time.Now()
		phase := platform.ScrollPhaseChanged
		if f == 0 {
			phase = platform.ScrollPhaseBegan
		}
		h.SendEvent(platform.SurfaceEvent{
			Kind:        platform.PointerScroll,
			X:           160,
			Y:           120,
			DY:          15,
			Precise:     true,
			ScrollPhase: phase,
			Timestamp:   time.Duration(f+1) * 8 * time.Millisecond,
		})
		h.StepFrame(8 * time.Millisecond)
		if dt := time.Since(t0); dt > maxFrame {
			maxFrame = dt
		}
	}
	if maxFrame >= 6*time.Millisecond {
		t.Fatalf("async pipeline failed to isolate 15ms L2 build stall: maxFrame=%v", maxFrame)
	}

	h.Surface.FlushPipeline()
	h.StepFrame(8 * time.Millisecond)
	if builds.Load() < 2 {
		t.Fatalf("expected async build to complete after FlushPipeline, got builds=%d", builds.Load())
	}
	val, ok := h.Surface.Motion().Value(scrollTrack)
	if !ok || val == 0 {
		t.Fatalf("expected L1 scroll motion active and non-zero during L2 stall, got val=%v ok=%v", val, ok)
	}
}
