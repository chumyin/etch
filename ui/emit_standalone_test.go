package ui

import (
	"bytes"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/rt"
)

// TestStandaloneLeafInPlacePatchHighXFAndClipSlot regresses Bug #1:
// BeginStandaloneSegment remaps parent xfIdx != 0 -> 1 and clipIdx >= 0 -> 0.
// Without delta.Standalone = true, any dirty text/draw/scope leaf under xfIdx >= 2
// or clipIdx >= 1 failed SceneStore.canPatchInPlace and fell back to materializeFrom,
// dirtying all trailing segments instead of patching only its own item range in-place.
func TestStandaloneLeafInPlacePatchHighXFAndClipSlot(t *testing.T) {
	label := NewState("Alpha 01")
	scopeColor := NewState(Hex(0xEF4444))
	drawRef := NewRef()
	var drawAlt atomic.Bool

	mkApp := func(dRef *Ref) func(*Ctx) {
		return func(c *Ctx) {
			Col(c).Size(Px(420), Px(300)).Bg(Hex(0x0F172A)).PadAll(8).Body(func() {
				// Sibling 0 consumes transform slot 1 and clip slot 0 so Sibling 1's
				// leaves inherit xfIdx >= 2 and clipIdx >= 1.
				Box(c).Size(Px(120), Px(40)).TranslateX(6).Clip(ClipRect).Bg(Hex(0x1E293B))

				// Sibling 1: transform slot >= 2 and rounded clip slot >= 1 (non-collapsible
				// so ClipIdx stays explicit on every emitted item).
				Col(c).Size(Px(300), Px(160)).TranslateX(24).TranslateY(12).Radius(8).Clip(ClipRounded).Bg(Hex(0x1E293B)).PadAll(8).Gap(6).Body(func() {
					// 1. Standalone dirty Text leaf.
					TextState(c, label, text.Style{Size: 16, Weight: 600}).Fg(Hex(0xF8FAFC)).NoWrap()

					// 2. Standalone dirty Draw leaf.
					Box(c).Ref(dRef).Size(Px(120), Px(28)).Draw(func(cv *Canvas, rect geom.RectF) {
						col := Hex(0x22C55E)
						if drawAlt.Load() {
							col = Hex(0x38BDF8)
						}
						cv.FillRect(rect, col)
					})

					// 3. Standalone dirty Scope leaf.
					Scope(c, func(c *Ctx) {
						col := scopeColor.Get(c)
						Box(c).Size(Px(120), Px(28)).Bg(col)
					})
				})

				// Trailing chrome segment AFTER Sibling 1: if canPatchInPlace fails and
				// falls back to materializeFrom, DirtyItemRanges will extend all the way
				// through these trailing items instead of stopping before them.
				Row(c).Size(Px(300), Px(30)).Gap(4).Body(func() {
					for range 4 {
						Box(c).Size(Px(30), Px(24)).Bg(Hex(0x475569))
					}
				})
			})
		}
	}

	r := &software.Renderer{}
	surf := rt.NewSurface(r, 420, 300, 1)
	v := NewView(surf, mkApp(drawRef), ViewOptions{DisableTasks: true})
	defer v.Detach()

	v.StepFrame(8*time.Millisecond, 8*time.Millisecond)
	ws := surf.WorkScene()
	if len(ws.Transforms) < 3 {
		t.Fatalf("expected >= 3 transforms (xfIdx >= 2), got %d", len(ws.Transforms))
	}
	if len(ws.Clips) < 2 {
		t.Fatalf("expected >= 2 clips (clipIdx >= 1), got %d", len(ws.Clips))
	}
	totalItems := uint32(len(ws.Items))
	if totalItems < 8 {
		t.Fatalf("expected >= 8 items including trailing chrome, got %d", totalItems)
	}

	// Verify captured retained segments actually live under xfIdx >= 2 and clipIdx >= 1.
	var checkedText, checkedDraw, checkedScope bool
	for i := 1; i < v.textPool.n; i++ {
		tx := v.textSlot(uint32(i))
		if tx.seg.active() {
			if tx.seg.ctx.xfIdx < 2 || tx.seg.ctx.clipIdx < 1 {
				t.Fatalf("text leaf expected xfIdx>=2 clipIdx>=1, got xf=%d clip=%d", tx.seg.ctx.xfIdx, tx.seg.ctx.clipIdx)
			}
			checkedText = true
		}
	}
	for _, ds := range v.draws {
		if ds != nil && ds.seg.active() {
			if ds.seg.ctx.xfIdx < 2 || ds.seg.ctx.clipIdx < 1 {
				t.Fatalf("draw leaf expected xfIdx>=2 clipIdx>=1, got xf=%d clip=%d", ds.seg.ctx.xfIdx, ds.seg.ctx.clipIdx)
			}
			checkedDraw = true
		}
	}
	for i := 2; i < len(v.scopes); i++ {
		ss := &v.scopes[i]
		if ss.alive && ss.seg.active() {
			if ss.seg.ctx.xfIdx < 2 || ss.seg.ctx.clipIdx < 1 {
				t.Fatalf("scope leaf expected xfIdx>=2 clipIdx>=1, got xf=%d clip=%d", ss.seg.ctx.xfIdx, ss.seg.ctx.clipIdx)
			}
			checkedScope = true
		}
	}
	if !checkedText || !checkedDraw || !checkedScope {
		t.Fatalf("missing active retained leaves: text=%v draw=%v scope=%v", checkedText, checkedDraw, checkedScope)
	}

	prevStoreVer := ws.StoreVersion
	assertInPlaceAndPixelMatch := func(name string, step int) {
		t.Helper()
		v.StepFrame(8*time.Millisecond, time.Duration(step)*8*time.Millisecond)
		ws := surf.WorkScene()
		if ws.StoreVersion <= prevStoreVer {
			t.Fatalf("%s: expected StoreVersion to advance past %d, got %d", name, prevStoreVer, ws.StoreVersion)
		}
		prevStoreVer = ws.StoreVersion
		if ws.FullPoolDirty {
			t.Fatalf("%s: expected FullPoolDirty=false, got true", name)
		}
		if len(ws.DirtyItemRanges) != 1 {
			t.Fatalf("%s: expected 1 DirtyItemRange, got %+v", name, ws.DirtyItemRanges)
		}
		rng := ws.DirtyItemRanges[0]
		if rng.Start+rng.Count >= totalItems {
			t.Fatalf("%s: fell back to materializeFrom! dirty range [%d,%d) reached trailing chrome (totalItems=%d)",
				name, rng.Start, rng.Start+rng.Count, totalItems)
		}
		if len(ws.DirtyRects) == 0 {
			t.Fatalf("%s: expected non-empty DirtyRects", name)
		}
		// Verify the patched item retained its true global xfIdx >= 2 and clipIdx >= 1.
		patchedItem := ws.Items[rng.Start]
		gotXF, _ := scene.UnpackXFFlags(patchedItem.XFFlags)
		if gotXF < 2 || patchedItem.ClipIdx < 1 {
			t.Fatalf("%s: patched item at slot %d lost global xf/clip: xf=%d clip=%d", name, rng.Start, gotXF, patchedItem.ClipIdx)
		}

		// Pixel-exact parity against a fresh rebuild.
		rRef := &software.Renderer{}
		surfRef := rt.NewSurface(rRef, 420, 300, 1)
		vRef := NewView(surfRef, mkApp(NewRef()), ViewOptions{DisableTasks: true})
		defer vRef.Detach()
		vRef.StepFrame(8*time.Millisecond, 8*time.Millisecond)
		if !bytes.Equal(r.Pixels(), rRef.Pixels()) {
			p1, p2 := r.Pixels(), rRef.Pixels()
			diffCount := 0
			minX, minY, maxX, maxY := 420, 300, -1, -1
			var firstPx [8]byte
			for y := range 300 {
				for x := range 420 {
					off := (y*420 + x) * 4
					if p1[off] != p2[off] || p1[off+1] != p2[off+1] || p1[off+2] != p2[off+2] || p1[off+3] != p2[off+3] {
						if diffCount == 0 {
							copy(firstPx[:4], p1[off:off+4])
							copy(firstPx[4:], p2[off:off+4])
						}
						diffCount++
						minX, minY = min(minX, x), min(minY, y)
						maxX, maxY = max(maxX, x), max(maxY, y)
					}
				}
			}
			t.Fatalf("%s: rendered pixel mismatch vs fresh rebuild: diffPx=%d bbox=[%d,%d..%d,%d] got=%v want=%v dirtyRects=%+v patchedItem=%+v patchedBound=%+v",
				name, diffCount, minX, minY, maxX, maxY, firstPx[:4], firstPx[4:], ws.DirtyRects, patchedItem, ws.Bounds[rng.Start])
		}
	}

	// Mutate Text leaf twice (tests Case B -> standalone, then standalone -> standalone).
	label.Set("Beta 02")
	assertInPlaceAndPixelMatch("text_leaf_1", 2)
	label.Set("Gamma 03")
	assertInPlaceAndPixelMatch("text_leaf_2", 3)

	// Mutate Draw leaf twice.
	drawAlt.Store(true)
	drawRef.RequestDraw()
	assertInPlaceAndPixelMatch("draw_leaf_1", 4)
	drawAlt.Store(false)
	drawRef.RequestDraw()
	assertInPlaceAndPixelMatch("draw_leaf_2", 5)

	// Mutate Scope leaf twice.
	scopeColor.Set(Hex(0xF59E0B))
	assertInPlaceAndPixelMatch("scope_leaf_1", 6)
	scopeColor.Set(Hex(0xA855F7))
	assertInPlaceAndPixelMatch("scope_leaf_2", 7)
}
