package host

import (
	"image"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
)

func TestDiffFrameSnapshotsIgnoresAtlasSlotShift(t *testing.T) {
	t.Parallel()
	const W, H = 200, 120
	vp := image.Rect(0, 0, W, H)

	build := func(padDummy bool) (*scene.FramePlan, gpu.Resources) {
		pa := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
		if padDummy {
			dummy, ok := pa.Alloc(8, 8, 1)
			if !ok {
				t.Fatal("dummy Alloc failed")
			}
			pa.Put(dummy, make([]byte, 8*8), 8)
		}
		slot, ok := pa.Alloc(8, 8, 1)
		if !ok {
			t.Fatal("glyph Alloc failed")
		}
		pix := make([]byte, 8*8)
		for i := range pix {
			pix[i] = byte(120 + (i % 64))
		}
		pa.Put(slot, pix, 8)

		sc := scene.NewScene(nil)
		sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		g := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot.Page), 20, 24, 8, 8, float32(slot.X), float32(slot.Y), float32(slot.W), float32(slot.H), scene.PrimFlagInlineColor, 0)
		g.InlineColor = scene.PackRGBA8(15, 23, 42, 255)
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
			g,
		})
		return sc.Compile(vp, 1, 0), gpu.Resources{MaskAtlas: pa}
	}

	p1, res1 := build(false)
	p2, res2 := build(true)
	if p1.Primitives[1].UVOrRadii[0] == p2.Primitives[1].UVOrRadii[0] && p1.Primitives[1].UVOrRadii[1] == p2.Primitives[1].UVOrRadii[1] {
		t.Fatalf("expected shifted atlas slot UVs, both had UV=%v", p1.Primitives[1].UVOrRadii)
	}

	s1 := snapshotFramePrimitives(p1, res1)
	s2 := snapshotFramePrimitives(p2, res2)
	diffs := diffFrameSnapshots(s1, s2, planDIPViewport(p2))
	if len(diffs) != 0 {
		t.Fatalf("expected zero diffs when only glyph atlas slot shifted, got %v", diffs)
	}
}

func TestDiffFrameSnapshotsDetectsColorAndGlyphChange(t *testing.T) {
	t.Parallel()
	const W, H = 400, 240
	vp := image.Rect(0, 0, W, H)

	build := func(cardCol uint32, glyphFill byte) (*scene.FramePlan, gpu.Resources) {
		pa := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
		slot, ok := pa.Alloc(8, 8, 1)
		if !ok {
			t.Fatal("Alloc failed")
		}
		pix := make([]byte, 8*8)
		for i := range pix {
			pix[i] = glyphFill
		}
		pa.Put(slot, pix, 8)

		sc := scene.NewScene(nil)
		sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		g := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot.Page), 260, 40, 12, 12, float32(slot.X), float32(slot.Y), float32(slot.W), float32(slot.H), scene.PrimFlagInlineColor, 0)
		g.InlineColor = scene.PackRGBA8(20, 20, 20, 255)
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(248, 250, 252, 255)),
			scene.InlineRectPrimitive(0, 20, 20, 80, 50, [4]float32{6, 6, 6, 6}, 0, cardCol),
			scene.InlineRectPrimitive(0, 20, 140, 80, 50, [4]float32{6, 6, 6, 6}, 0, scene.PackRGBA8(50, 120, 200, 255)),
			g,
		})
		return sc.Compile(vp, 1, 0), gpu.Resources{MaskAtlas: pa}
	}

	p1, res1 := build(scene.PackRGBA8(220, 40, 40, 255), 0x80)
	p2, res2 := build(scene.PackRGBA8(40, 190, 90, 255), 0xF0)

	diffs := diffFrameSnapshots(snapshotFramePrimitives(p1, res1), snapshotFramePrimitives(p2, res2), planDIPViewport(p2))
	if len(diffs) != 2 {
		t.Fatalf("expected 2 tight diff rects (card + glyph), got %d: %v", len(diffs), diffs)
	}
	hitCard, hitGlyph, hitUnchanged := false, false, false
	unchangedCard := image.Rect(20, 140, 100, 190)
	changedCard := image.Rect(20, 20, 100, 70)
	changedGlyph := image.Rect(260, 40, 272, 52)
	for _, r := range diffs {
		if r.Overlaps(changedCard) {
			hitCard = true
		}
		if r.Overlaps(changedGlyph) {
			hitGlyph = true
		}
		if r.Overlaps(unchangedCard) {
			hitUnchanged = true
		}
	}
	if !hitCard || !hitGlyph || hitUnchanged {
		t.Fatalf("unexpected diff regions %v (hitCard=%v hitGlyph=%v hitUnchanged=%v)", diffs, hitCard, hitGlyph, hitUnchanged)
	}
}

func TestOverlayRendersAndClearsDiffBoxes(t *testing.T) {
	t.Parallel()
	const W, H = 200, 160
	vp := image.Rect(0, 0, W, H)

	now := time.Unix(1000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Close()
	ov.SetDiffEnabled(true)
	ov.SetDiffRects([]image.Rectangle{image.Rect(40, 40, 120, 90)})

	res := gpu.Resources{
		MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 512, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		Images:     gpu.NewImageCache(64 * 1024),
	}
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
	})
	base := sc.Compile(vp, 1, 0)

	sw := software.NewRenderer(W, H, 1)
	defer sw.Destroy()

	var ovPlan scene.FramePlan
	ovRes, _, active, anim := ov.BuildPlan(&ovPlan, vp, 1, now)
	if !active || !anim {
		t.Fatalf("expected active=true anim=true while diff flash is active, got active=%v anim=%v", active, anim)
	}
	if _, err := sw.Render(base, res); err != nil {
		t.Fatalf("Render base: %v", err)
	}
	if _, err := sw.RenderOverlay(&ovPlan, ovRes); err != nil {
		t.Fatalf("RenderOverlay active diff: %v", err)
	}
	_ = sw.Present()

	readPx := func(x, y int) [4]byte {
		pix := make([]byte, W*H*4)
		stride, _, _, ok := sw.Readback(pix)
		if !ok {
			t.Fatal("Readback failed")
		}
		off := y*stride + x*4
		return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}

	// Top edge of diff outline at (80, 40) must darken white background.
	borderPx := readPx(80, 40)
	if borderPx[0] >= 120 {
		t.Fatalf("expected dark diff border pixel at (80,40), got %v", borderPx)
	}

	// Advance past diffDisplayTTL -> cleanly clears and restores white pixel.
	now = now.Add(diffDisplayTTL + 50*time.Millisecond)
	_, prevRect, activeAfter, animAfter := ov.BuildPlan(&ovPlan, vp, 1, now)
	if activeAfter || animAfter || prevRect.Empty() {
		t.Fatalf("expected active=false anim=false non-empty prevRect after diffDisplayTTL, got active=%v anim=%v prevRect=%v", activeAfter, animAfter, prevRect)
	}
	savedRects := base.DamageRects
	savedFull := base.FullDamage
	base.FullDamage = false
	base.DamageRects = []image.Rectangle{prevRect}
	if _, err := sw.Render(base, res); err != nil {
		t.Fatalf("Render expired diff repair: %v", err)
	}
	base.FullDamage = savedFull
	base.DamageRects = savedRects
	_ = sw.Present()
	restoredPx := readPx(80, 40)
	if restoredPx[0] < 245 || restoredPx[1] < 245 || restoredPx[2] < 245 {
		t.Fatalf("expected white background restored after diff expired, got %v", restoredPx)
	}
}
