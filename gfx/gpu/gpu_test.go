package gpu

import (
	"image"
	"sync"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"

	"github.com/ekesti/etch/gfx/scene"
)

type recordingUploader struct {
	ensures  int
	uploads  int
	releases int
	lastRect image.Rectangle
	lastKind scene.AtlasKind
	lastPage atlas.PageID
}

func (u *recordingUploader) EnsurePage(kind scene.AtlasKind, page atlas.PageID, width, height, bpp int, gen uint64) {
	u.ensures++
	u.lastKind = kind
	u.lastPage = page
}

func (u *recordingUploader) UploadRect(kind scene.AtlasKind, page atlas.PageID, rect image.Rectangle, pix []byte, stride int) {
	u.uploads++
	u.lastKind = kind
	u.lastPage = page
	u.lastRect = rect
}

func (u *recordingUploader) ReleasePage(kind scene.AtlasKind, page atlas.PageID) {
	u.releases++
}

func TestImageCacheBudgetPinAndResidency(t *testing.T) {
	t.Parallel()
	cache := NewImageCache(1024) // 1 KiB budget
	var evictedIDs []uint16
	cache.SetOnEvict(func(id uint16, gen uint64) {
		evictedIDs = append(evictedIDs, id)
	})

	row400 := make([]byte, 400) // 10x10 RGBA = 400 B
	row400[0] = 0xAB
	g1 := cache.Put(1, 10, 10, 40, FormatRGBA8Premul, row400)
	if g1 == 0 || cache.UsedBytes() != 400 {
		t.Fatalf("unexpected put state: gen=%d used=%d", g1, cache.UsedBytes())
	}
	cache.Pin(1)
	cache.Touch(1, 10)

	cache.Put(2, 10, 10, 40, FormatRGBA8Premul, row400) // 800 B total
	cache.Touch(2, 10)

	// Adding ID 3 exceeds 1024 B: pinned ID 1 must survive, unpinned ID 2 must evict.
	cache.Put(3, 10, 10, 40, FormatRGBA8Premul, row400)
	if _, ok := cache.Get(1, 11); !ok {
		t.Fatal("pinned entry 1 was evicted")
	}
	if _, ok := cache.Get(2, 11); ok {
		t.Fatal("unpinned entry 2 should have been evicted on overflow")
	}
	if len(evictedIDs) != 1 || evictedIDs[0] != 2 {
		t.Fatalf("unexpected evicted callback list: %v", evictedIDs)
	}
	if cache.EvictEpoch() == 0 || cache.Has(2, 0) || !cache.Has(1, g1) || cache.Has(1, g1+1) {
		t.Fatalf("EvictEpoch/Has mismatch: epoch=%d has2=%v has1=%v", cache.EvictEpoch(), cache.Has(2, 0), cache.Has(1, g1))
	}
	snap1, ok := cache.Get(1, 11)
	if !ok {
		t.Fatal("missing entry 1")
	}
	prevPix := snap1.Pix
	g1New := cache.Put(1, 10, 10, 40, FormatRGBA8Premul, make([]byte, 400))
	if !cache.Has(1, g1New) || cache.Has(1, g1) || prevPix[0] != 0xAB {
		t.Fatalf("Put overwrite mutated previous snapshot or gen mismatch")
	}

	// Tier1B marks cold unpinned entries volatile; LowMemory flushes unpinned.
	cache.Touch(3, 1)
	marked, bytes := cache.MarkColdVolatile(100, 60)
	if marked != 1 || bytes != 400 {
		t.Fatalf("expected 1 cold volatile entry (400B), got marked=%d bytes=%d", marked, bytes)
	}
	evicted, reclaimed := cache.SetResidency(ResidencyLowMemory, 100)
	if evicted != 1 || reclaimed != 400 {
		t.Fatalf("LowMemory trim mismatch: evicted=%d reclaimed=%d", evicted, reclaimed)
	}
	if _, ok := cache.Get(1, 100); !ok {
		t.Fatal("pinned entry 1 should remain resident under LowMemory")
	}
	cache.Unpin(1)
	evicted, _ = cache.TrimTo(0)
	if evicted != 1 || cache.UsedBytes() != 0 {
		t.Fatalf("TrimTo(0) failed: evicted=%d used=%d", evicted, cache.UsedBytes())
	}
}

func TestAtlasSyncIncrementalAndSwap(t *testing.T) {
	t.Parallel()
	// 1. Backing-page incremental dirty sync.
	pa := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	slot, ok := pa.Alloc(12, 10, 1)
	if !ok {
		t.Fatal("Alloc failed")
	}
	pix := make([]byte, 12*10)
	for i := range pix {
		pix[i] = 0xFF
	}
	pa.Put(slot, pix, 12)

	var sync AtlasSync
	up := &recordingUploader{}
	st := sync.SyncKind(scene.AtlasMask, pa, up)
	if up.ensures != 1 || st.FullPages != 0 || st.PartialRects != 1 || st.UploadedBytes != 13*11 {
		t.Fatalf("initial sync mismatch: ensures=%d stats=%+v", up.ensures, st)
	}

	// Second allocation & write on the same page must do partial rect upload only.
	slot2, ok := pa.Alloc(8, 8, 2)
	if !ok {
		t.Fatal("Alloc 2 failed")
	}
	pa.Put(slot2, pix[:8*8], 8)
	st = sync.SyncKind(scene.AtlasMask, pa, up)
	if up.ensures != 1 || st.FullPages != 0 || st.PartialRects != 1 {
		t.Fatalf("incremental sync mismatch: %+v ensures=%d", st, up.ensures)
	}

	// Third frame with no mutations must short-circuit via PagedAtlas.Version() without scanning pages.
	st = sync.SyncKind(scene.AtlasMask, pa, up)
	if st.PagesChecked != 0 || st.FullPages != 0 || st.PartialRects != 0 || st.UploadedBytes != 0 {
		t.Fatalf("steady frame should short-circuit via atlas version, got %+v", st)
	}
	// ResetKind must bypass version skip and re-ensure.
	sync.ResetKind(scene.AtlasMask)
	stReset := sync.SyncKind(scene.AtlasMask, pa, up)
	if up.ensures != 2 || stReset.PagesChecked == 0 || stReset.PartialRects == 0 {
		t.Fatalf("ResetKind should re-sync after reset: ensures=%d stats=%+v", up.ensures, stReset)
	}
	sync.SyncKind(scene.AtlasMask, pa, up) // re-steady

	// Swapping to a new PagedAtlas instance must re-ensure even if gen/ver match.
	pa2 := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	s2, _ := pa2.Alloc(12, 10, 1)
	pa2.Put(s2, pix, 12)
	st2 := sync.SyncKind(scene.AtlasMask, pa2, up)
	if up.ensures != 3 || st2.FullPages != 0 || st2.PartialRects != 1 || st2.UploadedBytes != 13*11 {
		t.Fatalf("swapped atlas did not re-ensure: ensures=%d stats=%+v", up.ensures, st2)
	}

	// Brand-new large page (1024x1024) with one small glyph must upload only its dirty rect (143 B, not 1 MiB).
	paLarge := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 1024, MaxPageSize: 1024, MaxPages: 2})
	var largeSync AtlasSync
	stEmpty := largeSync.SyncKind(scene.AtlasMask, paLarge, up)
	if up.ensures != 4 || stEmpty.FullPages != 0 || stEmpty.PartialRects != 0 || stEmpty.UploadedBytes != 0 {
		t.Fatalf("empty ensured page should upload nothing: ensures=%d stats=%+v", up.ensures, stEmpty)
	}
	largeSlot, ok := paLarge.Alloc(12, 10, 1)
	if !ok {
		t.Fatal("large Alloc failed")
	}
	paLarge.Put(largeSlot, pix, 12)
	var largeSync2 AtlasSync
	stLarge := largeSync2.SyncKind(scene.AtlasMask, paLarge, up)
	if stLarge.FullPages != 0 || stLarge.PartialRects != 1 || stLarge.UploadedBytes != 13*11 {
		t.Fatalf("large initial page uploaded too much: %+v", stLarge)
	}
}

func TestAtlasSyncZeroAllocs(t *testing.T) {
	pa := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 128, MaxPageSize: 256, MaxPages: 4})
	slot, _ := pa.Alloc(16, 16, 1)
	src := make([]byte, 16*16)
	pa.Put(slot, src, 16)

	var sync AtlasSync
	up := &recordingUploader{}
	sync.SyncKind(scene.AtlasMask, pa, up)

	allocs := testing.AllocsPerRun(20, func() {
		pa.Put(slot, src, 16)
		sync.SyncKind(scene.AtlasMask, pa, up)
	})
	if allocs != 0 {
		t.Fatalf("steady SyncKind allocated %.1f times/run (want 0)", allocs)
	}
}

func TestImageCacheConcurrentGetPut(t *testing.T) {
	t.Parallel()
	cache := NewImageCache(1 << 20)
	pix := make([]byte, 8*8*4)
	for id := uint16(1); id <= 32; id++ {
		cache.Put(id, 8, 8, 32, FormatRGBA8Premul, pix)
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for step := range 200 {
				id := uint16((worker*7+step)%32 + 1)
				e, ok := cache.Get(id, uint64(step+1))
				if !ok || e.Width != 8 {
					t.Errorf("unexpected missing entry %d", id)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestImageCacheHandlesAndGenerationGuard(t *testing.T) {
	t.Parallel()
	c := NewImageCache(1 << 20)
	pix := make([]byte, 4*4*4)
	h1, ok := c.AllocHandle(4, 4, 16, FormatRGBA8Premul, pix)
	if !ok || h1.ID == 0 || h1.Generation == 0 {
		t.Fatalf("AllocHandle = (%+v, %v)", h1, ok)
	}
	gotH, ok := c.Handle(h1.ID)
	if !ok || gotH != h1 {
		t.Fatalf("Handle(%d) = (%+v, %v), want %+v", h1.ID, gotH, ok, h1)
	}
	// Replace same ID -> generation bumps; stale h1 must NOT delete the newer entry.
	newGen := c.Put(h1.ID, 4, 4, 16, FormatRGBA8Premul, pix)
	if newGen <= h1.Generation {
		t.Fatalf("Put same ID generation = %d, want > %d", newGen, h1.Generation)
	}
	if c.RemoveHandle(h1) {
		t.Fatal("RemoveHandle deleted entry despite stale generation")
	}
	if !c.RemoveHandle(ImageHandle{ID: h1.ID, Generation: newGen}) {
		t.Fatal("RemoveHandle failed on matching generation")
	}
	if _, ok := c.Handle(h1.ID); ok {
		t.Fatal("entry remained after RemoveHandle")
	}
}

type stubDriverRenderer struct {
	age         int
	renders     int
	presents    int
	resizes     int
	destroyed   bool
	residency   ResidencyTier
	renderErr   error
	presentErr  error
	resizeErr   error
	lastFullDam bool
	lastBufAge  int
}

func (s *stubDriverRenderer) Caps() Caps                   { return Caps{Backend: BackendSoftware} }
func (s *stubDriverRenderer) BufferAge() int               { return s.age }
func (s *stubDriverRenderer) SetResidency(t ResidencyTier) { s.residency = t }
func (s *stubDriverRenderer) Destroy()                     { s.destroyed = true }
func (s *stubDriverRenderer) Resize(w, h int, sc float32) error {
	s.resizes++
	return s.resizeErr
}
func (s *stubDriverRenderer) Present() error {
	s.presents++
	return s.presentErr
}
func (s *stubDriverRenderer) Render(plan *scene.FramePlan, _ Resources) (FrameStats, error) {
	s.renders++
	s.lastBufAge = plan.BufferAge
	s.lastFullDam = plan.FullDamage
	return FrameStats{Draws: uint32(len(plan.Batches)), FullDamage: plan.FullDamage}, s.renderErr
}

func TestSurfaceDriverFrameSkipAndDeviceLostRecovery(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 20, 20, [4]float32{}, 0, scene.PackRGBA8(1, 2, 3, 255)),
	})
	first := &stubDriverRenderer{age: 1}
	second := &stubDriverRenderer{age: 2}
	factoryCalls := 0
	drv := NewSurfaceDriver(sc, Resources{}, first, func(w, h int, scale float32) (Renderer, error) {
		factoryCalls++
		return second, nil
	})
	vp := image.Rect(0, 0, 100, 100)

	// 1. ErrFrameSkipped avoids Present and does NOT recreate renderer.
	first.renderErr = ErrFrameSkipped
	_, err := drv.Frame(vp, 1)
	if err != ErrFrameSkipped || first.presents != 0 || factoryCalls != 0 {
		t.Fatalf("skipped frame unexpected state: err=%v presents=%d factory=%d", err, first.presents, factoryCalls)
	}

	// 2. ErrDeviceLost destroys old renderer, calls factory, resets swapchain history, renders & presents once on replacement.
	first.renderErr = ErrDeviceLost
	if _, err := drv.Frame(vp, 1); err != nil {
		t.Fatalf("device-lost recovery failed: %v", err)
	}
	if !first.destroyed || factoryCalls != 1 || second.renders != 1 || second.presents != 1 || !second.lastFullDam || second.lastBufAge != 0 {
		t.Fatalf("recovery state invalid: firstDestroyed=%v factory=%d second=%+v", first.destroyed, factoryCalls, second)
	}

	// 3. Resize and SetResidency forward cleanly.
	if err := drv.Resize(120, 80, 2); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	drv.SetResidency(ResidencyHidden)
	if second.resizes != 1 || second.residency != ResidencyHidden {
		t.Fatalf("Resize/SetResidency not forwarded: %+v", second)
	}
}

func TestAtlasSyncWithAtlasLockerConcurrentRace(t *testing.T) {
	t.Parallel()
	pa := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	var rw sync.RWMutex
	res := Resources{MaskAtlas: pa, AtlasLocker: rw.RLocker()}
	var syncer AtlasSync
	up := &recordingUploader{}

	pix := make([]byte, 8*8)
	for i := range pix {
		pix[i] = 0xAA
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 50 {
			rw.Lock()
			if sl, ok := pa.Alloc(8, 8, uint64(i+1)); ok {
				pa.Put(sl, pix, 8)
			}
			rw.Unlock()
		}
	}()
	for range 50 {
		syncer.Sync(res, up)
	}
	<-done
}

func TestImageCacheUnifiedClockAndAtomicPinned(t *testing.T) {
	t.Parallel()
	cache := NewImageCache(1024)
	pix := make([]byte, 15*10*4) // 600 B (> 50% of 1024 B budget)
	pix[0] = 0x7F

	// Advance frame clock to 10; AllocPinned stamps LastFrame=10 and Pins under one lock.
	for range 10 {
		cache.AdvanceFrame()
	}
	if cache.Frame() != 10 {
		t.Fatalf("expected Frame()==10, got %d", cache.Frame())
	}
	hp, ok := cache.AllocPinned(15, 10, 60, FormatRGBA8Premul, pix)
	if !ok || hp.ID == 0 || cache.UsedBytes() != 600 {
		t.Fatalf("AllocPinned failed: ok=%v h=%+v used=%d", ok, hp, cache.UsedBytes())
	}

	// Wrong generation must fail; another Pin keeps it alive across one UnpinAndRemove.
	if cache.UnpinAndRemove(ImageHandle{ID: hp.ID, Generation: hp.Generation + 1}) {
		t.Fatal("UnpinAndRemove succeeded with wrong generation")
	}
	cache.Pin(hp.ID)
	if !cache.UnpinAndRemove(hp) || !cache.Has(hp.ID, hp.Generation) {
		t.Fatal("expected entry to remain while extra pin count > 0")
	}
	if !cache.UnpinAndRemove(hp) || cache.Has(hp.ID, hp.Generation) {
		t.Fatal("expected entry to be removed once final pin released")
	}

	// Unpinned cold entry inserted at frame 10 goes cold after +60 AdvanceFrame calls
	// and is evicted cleanly under ResidencyTier1B (> 50% budget = 512 B).
	hu, ok := cache.AllocHandle(15, 10, 60, FormatRGBA8Premul, pix)
	if !ok {
		t.Fatal("AllocHandle failed")
	}
	for range 60 {
		cache.AdvanceFrame()
	}
	evicted, reclaimed := cache.SetResidency(ResidencyTier1B, 0)
	if evicted != 1 || reclaimed != 600 || cache.Has(hu.ID, hu.Generation) {
		t.Fatalf("expected cold entry evicted under Tier1B: evicted=%d reclaimed=%d has=%v", evicted, reclaimed, cache.Has(hu.ID, hu.Generation))
	}
}

func TestImageCacheWriteEpochForEachAndPutSnapshot(t *testing.T) {
	t.Parallel()
	src := NewImageCache(64 * 1024)
	if src.WriteEpoch() != 0 {
		t.Fatalf("initial WriteEpoch = %d, want 0", src.WriteEpoch())
	}
	pix := []byte{
		1, 2, 3, 4,
		5, 6, 7, 8,
		9, 10, 11, 12,
		13, 14, 15, 16,
	}
	g1 := src.Put(7, 2, 2, 8, FormatRGBA8Premul, pix)
	ep1 := src.WriteEpoch()
	if ep1 == 0 {
		t.Fatal("WriteEpoch did not advance after Put")
	}

	dst := NewImageCache(64 * 1024)
	var count int
	src.ForEach(func(e ImageEntry) bool {
		count++
		if !dst.PutSnapshot(e.ID, e.Generation+5, e.Width, e.Height, e.Stride, e.Format, e.Pix) {
			t.Fatal("PutSnapshot failed")
		}
		return true
	})
	if count != 1 || !dst.Has(7, g1+5) {
		t.Fatalf("ForEach/PutSnapshot mismatch: count=%d has=%v", count, dst.Has(7, g1+5))
	}

	// Next auto-allocated ID generation on dst must remain strictly above imported gen.
	nextGen := dst.Put(8, 2, 2, 8, FormatRGBA8Premul, pix)
	if nextGen <= g1+5 {
		t.Fatalf("nextGen=%d <= imported gen %d", nextGen, g1+5)
	}

	if !src.Delete(7) || src.WriteEpoch() <= ep1 {
		t.Fatalf("Delete did not advance WriteEpoch: prev=%d cur=%d", ep1, src.WriteEpoch())
	}
}
