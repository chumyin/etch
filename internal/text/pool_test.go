package text

import (
	"fmt"
	"sync"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/scene"
)

func TestGlyphImageSize(t *testing.T) {
	if got := unsafe.Sizeof(GlyphImage{}); got != 32 {
		t.Fatalf("sizeof(GlyphImage) = %d, want 32", got)
	}
}

func TestGlyphRetainedShadeParity(t *testing.T) {
	s := newSystem()
	l := s.Layout(Params{Text: "O", Style: Style{Size: 13}})
	g := l.Lines[0].Glyphs[0]
	if !g.Font.shaded {
		t.Skip("engine does not differentiate smoothing shades")
	}
	s.BeginFrame()
	dark := s.GlyphRetained(g.Font, g.ID, 2, 0, false)
	light := s.GlyphRetained(g.Font, g.ID, 2, Shades-1, false)
	flat := s.GlyphRetained(g.Font, g.ID, 2, Flat, false)
	if !dark.OK || !light.OK || !flat.OK {
		t.Fatalf("expected valid retained glyphs: dark=%+v light=%+v flat=%+v", dark, light, flat)
	}
	sumInk := func(img GlyphImage) int {
		var n int
		for y := range int(img.H) {
			for x := range int(img.W) {
				n += int(glyphByte(s, img, x, y))
			}
		}
		return n
	}
	darkInk, lightInk, flatInk := sumInk(dark), sumInk(light), sumInk(flat)
	if darkInk == lightInk {
		t.Skip("font smoothing disabled on host")
	}
	if lightInk <= darkInk || flatInk >= darkInk {
		t.Fatalf("retained shade mismatch: flat=%d dark=%d light=%d", flatInk, darkInk, lightInk)
	}
	// Parity against Glyph(..., dx=0, shade, false).
	refLight := s.Glyph(g.Font, g.ID, 2, 0, Shades-1, false)
	if sumInk(refLight) != lightInk {
		t.Fatalf("GlyphRetained ink %d != Glyph ink %d", lightInk, sumInk(refLight))
	}
	s.EndFrame()
}

func TestGlyphRunRetainedAndStagingSafety(t *testing.T) {
	s := newSystem()
	l := s.Layout(Params{Text: "fi", Style: Style{Size: 16}})
	if len(l.Lines) == 0 || len(l.Lines[0].Glyphs) < 2 {
		t.Fatal("need two glyphs")
	}
	ids := []uint32{l.Lines[0].Glyphs[0].ID, l.Lines[0].Glyphs[1].ID}
	f := l.Lines[0].Glyphs[0].Font
	s.BeginFrame()
	r1 := s.GlyphRunRetained(f, ids, []float32{10.4, 18.4}, 1, 0, false)
	r2 := s.GlyphRunRetained(f, ids, []float32{250.8, 258.8}, 1, 0, false)
	if !r1.OK || r1 != r2 {
		t.Fatalf("GlyphRunRetained not translation-invariant: r1=%+v r2=%+v", r1, r2)
	}
	s.EndFrame()

	// Verify shared pool shares GlyphRetained hits cleanly across distinct Systems.
	sharedPool := NewAtlasPool(AtlasPoolOptions{})
	sysA := NewWithPool(sharedPool)
	sysB := NewWithPool(sharedPool)
	l2 := sysA.Layout(Params{Text: "fi", Style: Style{Size: 16}})
	l3 := sysB.Layout(Params{Text: "fi", Style: Style{Size: 16}})
	g0 := l2.Lines[0].Glyphs[0]
	gB := l3.Lines[0].Glyphs[0]
	sysA.BeginFrame()
	imgA := sysA.GlyphRetained(g0.Font, g0.ID, 1, 0, false)
	imgB := sysB.GlyphRetained(gB.Font, gB.ID, 1, 0, false)
	if !imgA.OK || imgA != imgB {
		t.Fatalf("shared GlyphRetained missed across Systems: A=%+v B=%+v", imgA, imgB)
	}
	rA := sysA.GlyphRunRetained(g0.Font, []uint32{g0.ID, l2.Lines[0].Glyphs[1].ID}, []float32{0, 6}, 1, 0, false)
	rB := sysB.GlyphRunRetained(gB.Font, []uint32{gB.ID, l3.Lines[0].Glyphs[1].ID}, []float32{0, 6}, 1, 0, false)
	if !rA.OK || rA != rB {
		t.Fatalf("shared GlyphRunRetained missed across Systems: A=%+v B=%+v", rA, rB)
	}
	sysA.EndFrame()
}

func TestSharedAtlasPoolAcrossSystems(t *testing.T) {
	pool := NewAtlasPool(AtlasPoolOptions{})
	s1 := NewWithPool(pool)
	s2 := NewWithPool(pool)

	s1.BeginFrame()
	calls := 0
	m1 := s1.Mask(4242, square(12, 77, &calls))
	if !m1.OK || calls != 1 {
		t.Fatalf("initial transient mask: m1=%+v calls=%d", m1, calls)
	}
	s1.EndFrame()

	// Second request from s2 promotes key 4242 into the shared lasting shelf.
	s2.BeginFrame()
	m2 := s2.Mask(4242, square(12, 77, &calls))
	if !m2.OK || calls != 2 || m2.Y != 0 {
		t.Fatalf("lasting promotion failed across shared pool: m2=%+v calls=%d", m2, calls)
	}
	s2.EndFrame()

	// Third request from s1 must hit the cached lasting mask created by s2 with 0 redraws.
	s1.BeginFrame()
	m3 := s1.Mask(4242, square(12, 77, &calls))
	if m3 != m2 || calls != 2 {
		t.Fatalf("mask did not hit across shared pool: m2=%+v m3=%+v calls=%d", m2, m3, calls)
	}
	// Promote via key 4243 so one system pins while the other triggers TrimMemory.
	s2.pool.recent[4243] = s2.pool.frame.Load() - 1
	pinned := s2.Mask(4243, square(20, 99, &calls))
	if !s1.Pin(pinned) {
		t.Fatal("Pin failed across systems")
	}
	if !s1.ShapeAtlas.Page(atlas.PageID(pinned.Page)).Pinned() {
		t.Fatal("expected ShapeAtlas page pinned")
	}
	if !s2.Unpin(pinned) {
		t.Fatal("Unpin failed across systems")
	}
	s2.EndFrame()
}

func TestPinnedPagesSurviveEvictionAndTrim(t *testing.T) {
	s := newSystem()
	l := s.Layout(Params{Text: "Etch", Style: Style{Size: 16}})
	g := l.Lines[0].Glyphs[0]

	s.BeginFrame()
	pinned := s.GlyphRetained(g.Font, g.ID, 1, 0, false)
	if !pinned.OK || !s.Pin(pinned) {
		t.Fatalf("failed to pin retained glyph: %+v", pinned)
	}
	p0Gen := s.MaskAtlas.Page(atlas.PageID(pinned.Page)).Generation()

	// Allocate extra pages of large dummy entries on frame 0 and 1, then trigger MakeRoom,
	// ReleaseShaping, and TrimMemory; the pinned page must stay completely intact.
	for i := range 8 {
		sl, ok := s.MaskAtlas.Alloc(240, 240, uint64(i))
		if ok {
			s.MaskAtlas.Put(sl, make([]byte, 240*240), 240)
		}
	}
	s.EndFrame()

	s.BeginFrame()
	s.pool.leftOut(scene.AtlasMask, 240, 240)
	s.MakeRoom()
	s.ReleaseShaping()
	s.TrimMemory()
	if s.MaskAtlas.Page(atlas.PageID(pinned.Page)) == nil ||
		s.MaskAtlas.Page(atlas.PageID(pinned.Page)).Generation() != p0Gen {
		t.Fatalf("pinned glyph page was reclaimed or bumped generation")
	}
	if got := s.GlyphRetained(g.Font, g.ID, 1, 0, false); got != pinned {
		t.Fatalf("pinned retained glyph invalidated: %+v != %+v", got, pinned)
	}
	s.EndFrame()

	if !s.Unpin(pinned) {
		t.Fatal("Unpin failed")
	}
	if s.MaskAtlas.Page(atlas.PageID(pinned.Page)).Pinned() {
		t.Fatal("page remained pinned after matching Unpin")
	}
}

func TestConcurrentLayoutAndGlyph(t *testing.T) {
	s := newSystem()
	warm := s.Layout(Params{Text: "Warmup text for concurrent test", Style: Style{Size: 16}})
	var glyphs []Glyph
	for _, line := range warm.Lines {
		glyphs = append(glyphs, line.Glyphs...)
	}
	if len(glyphs) == 0 {
		t.Fatal("missing warm glyphs")
	}

	var wg sync.WaitGroup
	for g := range 2 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 80 {
				l := s.Layout(Params{
					Text:  fmt.Sprintf("Concurrent shaping line %d-%d with wrapping", worker, i%12),
					Style: Style{Size: 14},
					Width: 180,
				})
				_ = s.Decorate(l, 0, len(l.Runes), 0, 0, 0, 1, Underline, LineStyle{Thick: 1.5})
			}
		}(g)
	}
	for r := range 2 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 120 {
				gl := glyphs[i%len(glyphs)]
				_ = s.Glyph(gl.Font, gl.ID, float32(1+(i%3)), float32(worker)*0.25, Shade(i%Shades), false)
				_ = s.GlyphRetained(gl.Font, gl.ID, 1, Shade(i%Shades), false)
				_ = s.Baseline(float32(i) + 0.4)
			}
		}(r)
	}
	wg.Wait()
}

func TestPoolReuseAndStaleGenerationGuards(t *testing.T) {
	pool := NewAtlasPool(AtlasPoolOptions{})
	s1 := NewWithPool(pool)
	s2 := NewWithPool(pool)
	l := s1.Layout(Params{Text: "AB", Style: Style{Size: 18}})
	if len(l.Lines) == 0 || len(l.Lines[0].Glyphs) < 2 {
		t.Fatal("layout produced too few glyphs")
	}
	g0 := l.Lines[0].Glyphs[0]
	g1 := l.Lines[0].Glyphs[1]
	r0 := s1.GlyphRetained(g0.Font, g0.ID, 1, 0, false)
	r1 := s1.GlyphRetained(g1.Font, g1.ID, 1, 0, false)
	if !r0.OK || !r1.OK {
		t.Fatalf("expected OK glyphs, got %+v %+v", r0, r1)
	}
	if !s1.Pin(r0) {
		t.Fatal("Pin on valid glyph failed")
	}
	stale := r0
	stale.Gen++
	if s1.Pin(stale) || s1.Unpin(stale) {
		t.Fatal("Pin/Unpin accepted stale generation")
	}
	if !s1.Unpin(r0) {
		t.Fatal("Unpin on valid glyph failed")
	}

	// Shared-pool Reuse clears only the caller System's local caches without destroying sibling state.
	maskPtr, shapePtr, colorPtr := s2.MaskAtlas, s2.ShapeAtlas, s2.ColorAtlas
	s1.Reuse()
	if !s1.Pin(r0) {
		t.Fatal("shared-pool Reuse wiped sibling/shared glyph page prematurely")
	}
	s1.Unpin(r0)
	// Explicit AtlasPool.Reset resets atlases in place without breaking shared *PagedAtlas pointers.
	pool.Reset()
	if s1.MaskAtlas != maskPtr || s1.ShapeAtlas != shapePtr || s1.ColorAtlas != colorPtr ||
		s2.MaskAtlas != pool.Mask || s2.ShapeAtlas != pool.Shape || s2.ColorAtlas != pool.Color {
		t.Fatal("Reset replaced shared *PagedAtlas pointers")
	}
	// Old glyph handles from before Reset have stale generations: Pin and Shares must reject cleanly.
	if s1.Pin(r0) {
		t.Fatal("Pin accepted glyph from pre-Reset generation")
	}
	if s1.Shares(r0, 0, 0, r1, 0, 0) {
		t.Fatal("Shares returned true for stale-generation glyphs")
	}
}
