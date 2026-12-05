package scene

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
)

func TestDamageTrackerEmptyFrame(t *testing.T) {
	t.Parallel()
	d := NewDamageTracker()
	// Before any frame is committed, age queries require a full redraw.
	if rects, full := d.DamageForBufferAge(1); !full || rects != nil {
		t.Fatalf("uncommitted tracker: got rects=%v full=%v, want nil, true", rects, full)
	}

	vp := image.Rect(0, 0, 1000, 1000)
	d.SetViewport(vp)
	d.CommitFrame() // initial viewport change is full
	if rects, full := d.DamageForBufferAge(1); !full || rects != nil {
		t.Fatalf("initial viewport frame: got rects=%v full=%v, want nil, true", rects, full)
	}

	// Next frame has no damage added.
	d.CommitFrame()
	rects, full := d.DamageForBufferAge(1)
	if full || rects != nil {
		t.Fatalf("empty frame: got rects=%v full=%v, want nil, false", rects, full)
	}
}

func TestDamageTrackerBufferAgeHistory(t *testing.T) {
	t.Parallel()
	d := NewDamageTracker()
	vp := image.Rect(0, 0, 1000, 1000)
	d.SetViewport(vp)
	d.CommitFrame() // frame 0: full

	// Push 4 frames of distinct moved rects (oldBounds U newBounds style).
	// Frame 1: r0 = [10,10..30,30]
	// Frame 2: r1 = [100,100..120,120]
	// Frame 3: r2 = [200,200..220,220]
	// Frame 4: r3 = [300,300..320,320]
	frameRects := []image.Rectangle{
		image.Rect(10, 10, 30, 30),
		image.Rect(100, 100, 120, 120),
		image.Rect(200, 200, 220, 220),
		image.Rect(300, 300, 320, 320),
	}
	for _, r := range frameRects {
		d.AddPixelRect(r)
		d.CommitFrame()
	}

	// age == 0 and age > damageHistFrames must escalate to full=true.
	if rects, full := d.DamageForBufferAge(0); !full || rects != nil {
		t.Fatalf("age=0: got rects=%v full=%v, want nil, true", rects, full)
	}
	if rects, full := d.DamageForBufferAge(damageHistFrames + 1); !full || rects != nil {
		t.Fatalf("age>%d: got rects=%v full=%v, want nil, true", damageHistFrames, rects, full)
	}

	for age := 1; age <= damageHistFrames; age++ {
		rects, full := d.DamageForBufferAge(age)
		if full {
			t.Fatalf("age=%d: unexpected full=true", age)
		}
		if len(rects) != age {
			t.Fatalf("age=%d: got %d rects %v, want %d", age, len(rects), rects, age)
		}
		for i := 0; i < age; i++ {
			want := frameRects[len(frameRects)-1-i]
			if !containsRect(rects, want) {
				t.Fatalf("age=%d: missing %v in %v", age, want, rects)
			}
		}
	}

	// Verify oldBounds U newBounds tracking across two consecutive frames:
	// diagonal overlap with waste > damageMergeSlop preserves both tight bounds,
	// while axis-aligned overlap with waste <= damageMergeSlop coalesces into one.
	oldDiag := image.Rect(400, 400, 440, 440)
	newDiag := image.Rect(420, 420, 460, 460)
	d.AddPixelRect(oldDiag)
	d.CommitFrame()
	d.AddPixelRect(newDiag)
	d.CommitFrame()

	rects, full := d.DamageForBufferAge(2)
	if full {
		t.Fatalf("oldBounds U newBounds diagonal age=2: unexpected full=true")
	}
	if len(rects) != 2 || !containsRect(rects, oldDiag) || !containsRect(rects, newDiag) {
		t.Fatalf("oldBounds U newBounds diagonal age=2: got %v, want both %v and %v", rects, oldDiag, newDiag)
	}

	d.AddPixelRect(image.Rect(500, 500, 540, 540))
	d.CommitFrame()
	d.AddPixelRect(image.Rect(510, 500, 550, 540))
	d.CommitFrame()

	rects, full = d.DamageForBufferAge(2)
	if full {
		t.Fatalf("oldBounds U newBounds shifted age=2: unexpected full=true")
	}
	if len(rects) != 1 || rects[0] != image.Rect(500, 500, 550, 540) {
		t.Fatalf("oldBounds U newBounds shifted age=2: got %v, want [(500,500)-(550,540)]", rects)
	}
}

func TestDamageTrackerSetViewportResetsHistory(t *testing.T) {
	t.Parallel()
	d := NewDamageTracker()
	d.SetViewport(image.Rect(0, 0, 800, 600))
	d.CommitFrame()
	d.AddPixelRect(image.Rect(10, 10, 50, 50))
	d.CommitFrame()
	d.AddPixelRect(image.Rect(60, 60, 90, 90))
	d.CommitFrame()

	// Calling SetViewport with identical bounds must not invalidate history.
	d.SetViewport(image.Rect(0, 0, 800, 600))
	if rects, full := d.DamageForBufferAge(2); full || len(rects) != 2 {
		t.Fatalf("unchanged SetViewport invalidated history: rects=%v full=%v", rects, full)
	}

	// Resizing viewport marks current frame full and clears prior history.
	d.SetViewport(image.Rect(0, 0, 1024, 768))
	if rects, full := d.DamageForBufferAge(1); !full || rects != nil {
		t.Fatalf("pre-commit resize age=1: got rects=%v full=%v, want nil, true", rects, full)
	}

	d.CommitFrame() // full frame post-resize
	if rects, full := d.DamageForBufferAge(1); !full || rects != nil {
		t.Fatalf("post-resize frame age=1: got rects=%v full=%v, want nil, true", rects, full)
	}

	d.AddPixelRect(image.Rect(20, 20, 40, 40))
	d.CommitFrame()
	if rects, full := d.DamageForBufferAge(1); full || len(rects) != 1 {
		t.Fatalf("frame after resize age=1: got rects=%v full=%v, want 1 rect", rects, full)
	}
	if rects, full := d.DamageForBufferAge(2); !full || rects != nil {
		t.Fatalf("spanning resize frame age=2: got rects=%v full=%v, want nil, true", rects, full)
	}
	if rects, full := d.DamageForBufferAge(3); !full || rects != nil {
		t.Fatalf("stale pre-resize age=3: got rects=%v full=%v, want nil, true", rects, full)
	}
}

func TestDamageTrackerAddRectConservativeScale(t *testing.T) {
	t.Parallel()
	d := NewDamageTracker()
	d.SetViewport(image.Rect(0, 0, 1000, 1000))
	d.CommitFrame()

	d.AddRect(geom.RectF{X: 10.2, Y: 20.8, W: 5.1, H: 4.3}, 2.0)
	// Min = floor(20.4, 41.6) = (20, 41)
	// Max = ceil(30.6, 50.2) = (31, 51)
	d.CommitFrame()
	rects, full := d.DamageForBufferAge(1)
	if full || len(rects) != 1 || rects[0] != image.Rect(20, 41, 31, 51) {
		t.Fatalf("scaled AddRect: got %v full=%v, want [(20,41)-(31,51)]", rects, full)
	}

	// Fractional scale < 1 scales accurately; non-positive scale falls back to 1.
	d.AddRect(geom.RectF{X: 5.7, Y: 6.2, W: 2.1, H: 3.1}, 0.5)
	d.CommitFrame()
	rects, full = d.DamageForBufferAge(1)
	if full || len(rects) != 1 || rects[0] != image.Rect(2, 3, 4, 5) {
		t.Fatalf("fractional scale AddRect: got %v full=%v, want [(2,3)-(4,5)]", rects, full)
	}

	d.AddRect(geom.RectF{X: 5.7, Y: 6.2, W: 2.1, H: 3.1}, 0)
	d.CommitFrame()
	rects, full = d.DamageForBufferAge(1)
	if full || len(rects) != 1 || rects[0] != image.Rect(5, 6, 8, 10) {
		t.Fatalf("zero scale AddRect: got %v full=%v, want [(5,6)-(8,10)]", rects, full)
	}
}

func TestDamageTrackerExpandForBlur(t *testing.T) {
	t.Parallel()
	d := NewDamageTracker()
	vp := image.Rect(0, 0, 1000, 1000)
	d.SetViewport(vp)
	d.CommitFrame()

	// Damage 1: inside blur region near top-left edge (tests viewport clamping).
	// Damage 2: far away from blur region (must remain unexpanded).
	inBlur := image.Rect(10, 15, 30, 35)
	outsideBlur := image.Rect(700, 700, 720, 720)
	d.AddPixelRect(inBlur)
	d.AddPixelRect(outsideBlur)

	regions := []BlurRegion{
		{Bounds: image.Rect(0, 0, 200, 200), Radius: 10}, // pad = 30
		{Bounds: image.Rect(650, 650, 750, 750), Radius: 0},
	}
	d.ExpandForBlur(regions)
	d.CommitFrame()

	rects, full := d.DamageForBufferAge(1)
	if full || len(rects) != 2 {
		t.Fatalf("ExpandForBlur: got rects=%v full=%v, want 2 rects", rects, full)
	}

	wantExpanded := image.Rect(0, 0, 60, 65) // (10-30, 15-30, 30+30, 35+30) clamped to vp
	if !containsRect(rects, wantExpanded) {
		t.Fatalf("ExpandForBlur: missing expanded rect %v in %v", wantExpanded, rects)
	}
	if !containsRect(rects, outsideBlur) {
		t.Fatalf("ExpandForBlur: non-intersecting rect %v altered in %v", outsideBlur, rects)
	}

	// Chained overlapping blur regions in reverse order propagate across passes.
	d.AddPixelRect(image.Rect(130, 50, 140, 60))
	chained := []BlurRegion{
		{Bounds: image.Rect(150, 0, 350, 200), Radius: 10}, // pad = 30
		{Bounds: image.Rect(0, 0, 200, 200), Radius: 10},   // pad = 30
	}
	d.ExpandForBlur(chained)
	d.CommitFrame()
	rects, full = d.DamageForBufferAge(1)
	if full || len(rects) == 0 {
		t.Fatalf("chained ExpandForBlur: got rects=%v full=%v", rects, full)
	}
	// [130,140]x[50,60] expands inside (0,0,200,200) -> [100,170]x[20,90],
	// and also affects chained[0] (150,0,350,200) -> reaches [150,200]x[20,120].
	var cover image.Rectangle
	for _, r := range rects {
		if cover.Empty() {
			cover = r
		} else {
			cover = cover.Union(r)
		}
	}
	wantAffected := image.Rect(100, 0, 200, 120)
	if !wantAffected.In(cover) {
		t.Fatalf("chained ExpandForBlur: union %v (rects=%v) does not cover %v", cover, rects, wantAffected)
	}

	// Damage just outside a blur region (within pad=30) must expand into the blur region.
	d.AddPixelRect(image.Rect(210, 50, 220, 60))
	d.ExpandForBlur([]BlurRegion{{Bounds: image.Rect(0, 0, 200, 200), Radius: 10}})
	d.CommitFrame()
	rects, full = d.DamageForBufferAge(1)
	if full || !containsRect(rects, image.Rect(180, 20, 200, 90)) {
		t.Fatalf("outside-but-near ExpandForBlur: got rects=%v full=%v, want affected strip [(180,20)-(200,90)]", rects, full)
	}
}

func TestDamageTrackerCoalesceAndFullEscalation(t *testing.T) {
	t.Parallel()
	d := NewDamageTracker()
	vp := image.Rect(0, 0, 1000, 1000)
	d.SetViewport(vp)
	d.CommitFrame()

	// Add 30 small scattered rects across a grid; total area is small (< 75%),
	// so they must coalesce into <= maxDamageRects without escalating to full.
	for i := 0; i < 30; i++ {
		x := (i % 6) * 150
		y := (i / 6) * 150
		d.AddPixelRect(image.Rect(x, y, x+10, y+10))
	}
	d.CommitFrame()

	rects, full := d.DamageForBufferAge(1)
	if full {
		t.Fatalf("30 small scattered rects escalated to full=true unexpectedly")
	}
	if len(rects) == 0 || len(rects) > maxDamageRects {
		t.Fatalf("coalesced rect count=%d, want 1..%d", len(rects), maxDamageRects)
	}

	// Dense damage >= 75% of viewport escalates to full=true.
	d.AddPixelRect(image.Rect(0, 0, 750, 1000)) // exactly 75%
	d.CommitFrame()
	if rects, full := d.DamageForBufferAge(1); !full || rects != nil {
		t.Fatalf("75%% damage: got rects=%v full=%v, want nil, true", rects, full)
	}

	// Cumulative BufferAge(2) reaching >= 75% across two frames also escalates to full=true.
	d.AddPixelRect(image.Rect(0, 0, 400, 1000)) // 40%
	d.CommitFrame()
	d.AddPixelRect(image.Rect(400, 0, 760, 1000)) // 36% -> combined 76%
	d.CommitFrame()
	if rects, full := d.DamageForBufferAge(1); full || len(rects) != 1 {
		t.Fatalf("frame 2 alone (36%%): got rects=%v full=%v, want 1 rect", rects, full)
	}
	if rects, full := d.DamageForBufferAge(2); !full || rects != nil {
		t.Fatalf("cumulative 76%% over age=2: got rects=%v full=%v, want nil, true", rects, full)
	}
}

func TestDamageTrackerZeroAllocs(t *testing.T) {
	d := NewDamageTracker()
	d.SetViewport(image.Rect(0, 0, 1920, 1080))
	d.CommitFrame()

	regions := []BlurRegion{
		{Bounds: image.Rect(100, 100, 400, 400), Radius: 8},
	}

	// Warm up history ring so DamageForBufferAge(2) exercises multi-frame coalescing.
	d.AddRect(geom.RectF{X: 120, Y: 120, W: 30, H: 20}, 2.0)
	d.ExpandForBlur(regions)
	d.CommitFrame()
	d.AddRect(geom.RectF{X: 500, Y: 500, W: 40, H: 30}, 2.0)
	d.CommitFrame()

	if allocs := testing.AllocsPerRun(100, func() {
		d.AddRect(geom.RectF{X: 120.5, Y: 120.25, W: 24.5, H: 18.75}, 2.0)
		d.AddRect(geom.RectF{X: 600.0, Y: 300.0, W: 16.0, H: 16.0}, 2.0)
		d.ExpandForBlur(regions)
		d.CommitFrame()
		rects, full := d.DamageForBufferAge(2)
		if full || len(rects) == 0 {
			t.Fatalf("unexpected damage state: rects=%v full=%v", rects, full)
		}
	}); allocs != 0 {
		t.Fatalf("steady-state damage cycle allocated %.0f times per run, want 0", allocs)
	}
}

func containsRect(rects []image.Rectangle, target image.Rectangle) bool {
	for _, r := range rects {
		if r == target {
			return true
		}
	}
	return false
}

func TestSceneOverlayDamageIsolationAndLiveTransform(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	vp := image.Rect(0, 0, 400, 300)
	appLayer, ok := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		Opacity:   1,
		Transform: TranslateTransform(10, 20),
	})
	if !ok {
		t.Fatal("failed to alloc appLayer")
	}
	childLayer, ok := sc.Layers().Alloc(LayerDesc{
		Parent:    appLayer,
		Flags:     LayerVisible,
		Opacity:   1,
		Transform: TranslateTransform(5, 7),
	})
	if !ok {
		t.Fatal("failed to alloc childLayer")
	}
	overlayLayer, ok := sc.Layers().Alloc(LayerDesc{
		Parent:  0,
		Flags:   LayerVisible,
		ZOrder:  1 << 20,
		Opacity: 1,
	})
	if !ok {
		t.Fatal("failed to alloc overlayLayer")
	}
	sc.SetOverlayLayer(overlayLayer)

	sc.AllocChunk(appLayer, 0, []Primitive{
		InlineRectPrimitive(appLayer, 10, 10, 40, 20, [4]float32{}, 0, 0xffffffff),
	})
	ovChunk := sc.AllocChunk(overlayLayer, 1<<20, []Primitive{
		InlineRectPrimitive(overlayLayer, 0, 0, 400, 300, [4]float32{}, 0, 0x10ffffff),
	})
	sc.Compile(vp, 1, 1)

	// Update ONLY overlay chunk -> hardware DamageRects records overlay redraw,
	// while LastAppDamageRects stays empty (zero self-feedback!).
	sc.UpdateChunk(ovChunk, []Primitive{
		InlineRectPrimitive(overlayLayer, 20, 20, 60, 30, [4]float32{}, 0, 0x20ffffff),
	})
	plan := sc.Compile(vp, 1, 1)
	if len(plan.DamageRects) == 0 && !plan.FullDamage {
		t.Fatal("expected hardware damage when overlay chunk updates")
	}
	appRects, appFull := sc.LastAppDamageRects(nil)
	if appFull || len(appRects) != 0 {
		t.Fatalf("expected 0 app damage rects from overlay-only update, got rects=%v full=%v", appRects, appFull)
	}

	// Verify ResolveLayerTransform tracks live LayerTable updates immediately before Compile.
	sc.Layers().SetTransform(appLayer, TranslateTransform(100, 200))
	tr, vis := sc.ResolveLayerTransform(childLayer)
	if !vis || tr[4] != 105 || tr[5] != 207 {
		t.Fatalf("ResolveLayerTransform = (%v, %v), want tx=105, ty=207, vis=true", tr, vis)
	}
}
