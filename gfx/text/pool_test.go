package text

import (
	"fmt"
	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"sync"
	"testing"
	"unsafe"
)

func TestGlyphImageSize(t *testing.T) {
	t.Parallel()
	if got := unsafe.Sizeof(GlyphImage{}); got != 32 {
		t.Fatalf("sizeof(GlyphImage) = %d, want 32", got)
	}
}

func TestGlyphRetainedShadeParity(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	pool := NewAtlasPool(AtlasPoolOptions{})
	s1 := NewWithPool(pool)
	s2 := NewWithPool(pool)

	pool.BeginFrame()
	calls := 0
	m1 := s1.Mask(4242, square(12, 77, &calls))
	if !m1.OK || calls != 1 {
		t.Fatalf("initial transient mask: m1=%+v calls=%d", m1, calls)
	}
	pool.EndFrame()

	// Second request from s2 promotes key 4242 into the shared lasting shelf.
	pool.BeginFrame()
	m2 := s2.Mask(4242, square(12, 77, &calls))
	if !m2.OK || calls != 2 || m2.Y != 0 {
		t.Fatalf("lasting promotion failed across shared pool: m2=%+v calls=%d", m2, calls)
	}
	pool.EndFrame()

	// Third request from s1 must hit the cached lasting mask created by s2 with 0 redraws.
	pool.BeginFrame()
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
	pool.EndFrame()
}

func TestPinnedPagesSurviveEvictionAndTrim(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

func TestMaskRetainedAndLineBridgePrimitives(t *testing.T) {
	t.Parallel()
	s := newSystem()
	pool := s.Pool()
	pool.BeginFrame()
	calls := 0
	m := s.MaskRetained(9001, square(14, 0xff, &calls))
	if !m.OK || calls != 1 || m.AtlasKind() != scene.AtlasShape {
		t.Fatalf("MaskRetained = %+v calls=%d", m, calls)
	}
	ref := m.AtlasRef()
	if ref.Kind != scene.AtlasShape || ref.Page != atlas.PageID(m.Page) || ref.Gen != m.Gen {
		t.Fatalf("AtlasRef mismatch: %+v vs %+v", ref, m)
	}
	if m2 := s.MaskRetained(9001, square(14, 0xff, &calls)); m2 != m || calls != 1 {
		t.Fatalf("MaskRetained did not hit lasting cache: m2=%+v calls=%d", m2, calls)
	}
	pool.EndFrame()

	l := s.Layout(Params{Text: "Hello Etch", Style: Style{Size: 16}})
	rgba := scene.PackRGBA8(10, 20, 30, 255)
	prims := s.AppendLinePrimitives(nil, l, 0, 7, 0, rgba, 2, 0, false)
	if len(prims) == 0 {
		t.Fatal("AppendLinePrimitives returned 0 primitives")
	}
	for i, pr := range prims {
		if pr.Kind != scene.PrimGlyph || pr.LayerID != 7 || pr.Flags&scene.PrimFlagSnapText == 0 || pr.Flags&scene.PrimFlagInlineColor == 0 || pr.InlineColor != rgba {
			t.Fatalf("prim[%d] unexpected: %+v", i, pr)
		}
	}
	decos := s.AppendDecorations(nil, l, 0, 0, len(l.Lines[0].Glyphs), 7, 0, rgba, 2, SolidUnderline, LineStyle{})
	if len(decos) == 0 {
		t.Fatal("AppendDecorations returned 0 primitives")
	}
	if decos[0].Kind != scene.PrimRect || decos[0].LayerID != 7 || decos[0].InlineColor != rgba {
		t.Fatalf("unexpected decoration primitive: %+v", decos[0])
	}
}

func TestLayoutConcurrentNavigationAndPositionAtBinarySearch(t *testing.T) {
	t.Parallel()
	s := newSystem()
	longText := ""
	for i := range 60 {
		longText += fmt.Sprintf("Line %02d with unicode e\u0301moji 😀 and wrapped text segments.\n", i)
	}
	l := s.Layout(Params{Text: longText, Style: Style{Size: 14}, Width: 260})
	if len(l.Lines) < 20 {
		t.Fatalf("expected many lines, got %d", len(l.Lines))
	}
	// Verify binary search PositionAt and LineAt agree with every line boundary.
	for i, line := range l.Lines {
		if got := l.LineAt(line.Start); got != i {
			t.Fatalf("LineAt(line[%d].Start=%d) = %d, want %d", i, line.Start, got, i)
		}
		pos := l.PositionAt(line.X+line.Width+50, line.Y+line.Height/2)
		if pos.Index < line.Start || pos.Index > line.End {
			t.Fatalf("PositionAt(end of line %d) = %+v outside [%d,%d]", i, pos, line.Start, line.End)
		}
	}
	// Exercise concurrent navigation under -race.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 200 {
				li := (i + id) % len(l.Lines)
				line := &l.Lines[li]
				p := l.PositionAt(float32((i*13)%300), line.Y+line.Height*0.5)
				_, _, _ = l.CaretAt(p)
				_, _, _ = l.Caret(line.Start)
				_ = l.NextGrapheme(line.Start)
				_ = l.MoveCaret(p, 1)
			}
		}(g)
	}
	wg.Wait()
}

func TestCloseEngineAndPoolResidencyConcurrent(t *testing.T) {
	t.Parallel()
	pool := NewAtlasPool(AtlasPoolOptions{})
	sys := NewWithPool(pool)
	l := sys.Layout(Params{Text: "Close race", Style: Style{Size: 16}})
	g := l.Lines[0].Glyphs[0]

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			_ = sys.GlyphRetained(g.Font, g.ID, 1, 0, false)
		}
	}()
	go func() {
		defer wg.Done()
		sys.CloseEngine()
		sys.CloseEngine()
	}()
	wg.Wait()

	pool.SetResidency(gpu.ResidencyHidden)
	pool.SetResidency(gpu.ResidencyLowMemory)
	_ = pool.RepackEpoch()
}

func TestPinnedFullAtlasRecoversInSingleMakeRoomAndSkipsObjects(t *testing.T) {
	t.Parallel()
	pool := NewAtlasPool(AtlasPoolOptions{MaxMaskPages: 1, MaxPageSize: 256})
	sys := NewWithPool(pool)

	// 1. Inline ObjectWidth span must not rasterize or emit .notdef primitives.
	lo := sys.Layout(Params{
		Text:  "A\uFFFCB",
		Style: Style{Size: 16},
		Spans: EncodeSpans([]Span{
			{End: 1},
			{End: 2, ObjectWidth: 24, ObjectHeight: 16, ObjectDescent: 4},
			{End: 3},
		}),
	})
	if len(lo.Lines) == 0 {
		t.Fatal("expected layout line with inline object")
	}
	var prims []scene.Primitive
	prims = sys.AppendLinePrimitives(prims, lo, 0, 0, 0, 0xFFFFFFFF, 1, 0, false)
	if len(prims) != 2 {
		t.Fatalf("expected 2 glyph primitives (inline object skipped, no .notdef), got %d", len(prims))
	}

	// 2. Color fonts are excluded from GlyphRun / GlyphRunRetained.
	colFont := &Font{color: true}
	if g := sys.GlyphRunRetained(colFont, []uint32{1, 2}, []float32{0, 12}, 1, 0, true); g.OK {
		t.Fatalf("expected GlyphRunRetained to reject color font, got %+v", g)
	}

	// 3. Pinned-full Mask atlas recovers across consecutive BeginFrame/EndFrame/MakeRoom cycles.
	pool.BeginFrame()
	sl, ok := pool.Mask.Alloc(200, 200, 0)
	if !ok {
		t.Fatal("initial alloc failed")
	}
	pool.Mask.PinBatch([]atlas.Slot{sl})
	pool.mu.Lock()
	pool.leftOut(scene.AtlasMask, 200, 200)
	pool.mu.Unlock()
	if !pool.Full() {
		t.Fatal("expected pool.Full() before MakeRoom")
	}
	pool.EndFrame()
	pool.MakeRoom()

	// Next frame's BeginFrame preserves rooms==1 after overflow so forced eviction triggers on frame 2.
	pool.BeginFrame()
	pool.mu.Lock()
	pool.leftOut(scene.AtlasMask, 200, 200)
	pool.mu.Unlock()
	ep0 := pool.RepackEpoch()
	pool.EndFrame()
	pool.MakeRoom()
	if pool.RepackEpoch() <= ep0 {
		t.Fatalf("expected second consecutive overflow frame to evict pinned-full page and bump RepackEpoch: %d -> %d", ep0, pool.RepackEpoch())
	}
	if _, ok := pool.Mask.Alloc(200, 200, 1); !ok {
		t.Fatal("expected alloc to succeed after pinned-full eviction")
	}
}

func TestAtlasPoolInitialMaskPageSize(t *testing.T) {
	t.Parallel()
	def := NewAtlasPool(AtlasPoolOptions{})
	if p := def.Mask.Page(0); p == nil || p.W != 512 || p.H != 512 {
		t.Fatalf("default Mask Page(0) = %+v, want 512x512", p)
	}
	if def.Mask.Stats().ActivePages != 1 {
		t.Fatalf("default Mask ActivePages = %d, want 1", def.Mask.Stats().ActivePages)
	}

	clamped := NewAtlasPool(AtlasPoolOptions{MaxPageSize: 256})
	if p := clamped.Mask.Page(0); p == nil || p.W != 256 || p.H != 256 {
		t.Fatalf("clamped Mask Page(0) = %+v, want 256x256", p)
	}
}

func TestAtlasPoolFaceKeyInterning(t *testing.T) {
	t.Parallel()
	pool1 := NewAtlasPool(AtlasPoolOptions{})
	pool2 := NewAtlasPool(AtlasPoolOptions{})
	sysA := NewWithPool(pool1)
	sysB := NewWithPool(pool1)
	sysC := NewWithPool(pool2)

	// Shared pool across two Systems must assign the same nonzero faceID for both Latin and CJK runs.
	for _, sample := range []string{"Messages", "中文测试"} {
		la := sysA.Layout(Params{Text: sample, Style: Style{Size: 14}})
		lb := sysB.Layout(Params{Text: sample, Style: Style{Size: 14}})
		var fa, fb *Font
		for _, g := range la.Lines[0].Glyphs {
			if g.Font != nil {
				fa = g.Font
				break
			}
		}
		for _, g := range lb.Lines[0].Glyphs {
			if g.Font != nil {
				fb = g.Font
				break
			}
		}
		if fa == nil || fb == nil {
			t.Fatalf("%q: expected non-nil fonts", sample)
		}
		if !fa.face.valid {
			continue
		}
		idA, flagsA, fallA := pool1.faceKey(fa)
		idB, flagsB, fallB := pool1.faceKey(fb)
		if idA == 0 || idA != idB || flagsA != flagsB || fallA != nil || fallB != nil {
			t.Fatalf("%q: shared pool faceKey mismatch: A=(%d,%d,%p) B=(%d,%d,%p)", sample, idA, flagsA, fallA, idB, flagsB, fallB)
		}

		// Flipping shaded on a copied Font must change faceFlags without colliding in the glyph cache.
		unsmoothed := *fa
		unsmoothed.shaded = !fa.shaded
		idU, flagsU, fallU := pool1.faceKey(&unsmoothed)
		if idU != idA || flagsU == flagsA || fallU != nil {
			t.Fatalf("%q: copied Font flag change mismatch: got=(%d,%d,%p) orig=(%d,%d)", sample, idU, flagsU, fallU, idA, flagsA)
		}

		// Reusing fa in a distinct AtlasPool must not keep a stale pool1 ID when pool2 already interned another face first.
		lc := sysC.Layout(Params{Text: "W", Style: Style{Size: 22}})
		if fc := lc.Lines[0].Glyphs[0].Font; fc != nil {
			pool2.faceKey(fc)
		}
		id2, flags2, fall2 := pool2.faceKey(fa)
		if id2 == 0 || flags2 != flagsA || fall2 != nil {
			t.Fatalf("%q: second pool faceKey failed: got=(%d,%d,%p)", sample, id2, flags2, fall2)
		}
	}

	// Unvalidated synthetic Font falls back to faceID==0 and pointer identity.
	synth := &Font{Size: 12, shaded: true}
	idS, flagsS, fallS := pool1.faceKey(synth)
	if idS != 0 || flagsS != faceFlagShaded || fallS != synth {
		t.Fatalf("synthetic Font faceKey = (%d,%d,%p), want (0,%d,%p)", idS, flagsS, fallS, faceFlagShaded, synth)
	}
}
