package gpu

import (
	"image"
	"sync"
	"testing"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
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

	// Tier1B marks cold unpinned entries volatile; LowMemory flushes unpinned.
	cache.Touch(3, 1)
	marked, bytes := cache.MarkColdVolatile(100, 60)
	if marked != 1 || bytes != 400 {
		t.Fatalf("expected 1 cold volatile entry (400B), got marked=%d bytes=%d", marked, bytes)
	}
	evicted, reclaimed := cache.SetResidency(platform.ResidencyLowMemory, 100)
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

func TestAtlasSyncIncrementalAndStagingOnly(t *testing.T) {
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
	if up.ensures != 1 || st.FullPages != 1 {
		t.Fatalf("initial sync mismatch: ensures=%d full=%d", up.ensures, st.FullPages)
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

	// Third frame with no mutations must do zero uploads.
	st = sync.SyncKind(scene.AtlasMask, pa, up)
	if st.FullPages != 0 || st.PartialRects != 0 || st.UploadedBytes != 0 {
		t.Fatalf("steady frame should upload nothing, got %+v", st)
	}

	// 2. StagingOnly atlas mode.
	paStage := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 128, MaxPages: 4, StagingOnly: true})
	slotS, ok := paStage.Alloc(4, 4, 1)
	if !ok {
		t.Fatal("StagingOnly Alloc failed")
	}
	rgba := make([]byte, 4*4*4)
	paStage.Put(slotS, rgba, 16)

	upStage := &recordingUploader{}
	stStage := sync.SyncKind(scene.AtlasColor, paStage, upStage)
	if upStage.ensures != 1 || stStage.PartialRects != 1 || stStage.FullPages != 0 {
		t.Fatalf("staging sync mismatch: %+v ensures=%d", stStage, upStage.ensures)
	}
	if paStage.PendingUploads() != 0 {
		t.Fatalf("PendingUploads should be drained, got %d", paStage.PendingUploads())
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

	paStage := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 128, MaxPageSize: 256, MaxPages: 4, StagingOnly: true})
	slotS, _ := paStage.Alloc(8, 8, 1)
	rgba := make([]byte, 8*8*4)
	paStage.Put(slotS, rgba, 32)
	sync.SyncKind(scene.AtlasColor, paStage, up)

	allocsStage := testing.AllocsPerRun(20, func() {
		paStage.Put(slotS, rgba, 32)
		sync.SyncKind(scene.AtlasColor, paStage, up)
	})
	if allocsStage != 0 {
		t.Fatalf("StagingOnly SyncKind allocated %.1f times/run (want 0)", allocsStage)
	}
}

func TestImageCacheConcurrentGetPut(t *testing.T) {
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
