package atlas

import (
	"bytes"
	"image"
	"testing"
)

func TestMirrorSnapshotAndDeltaRoundTrip(t *testing.T) {
	t.Parallel()
	src := NewPaged(Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 4})
	slot, ok := src.Alloc(8, 6, 1)
	if !ok {
		t.Fatal("Alloc failed")
	}
	srcPix := make([]byte, 8*6)
	for i := range srcPix {
		srcPix[i] = byte(10 + i)
	}
	src.Put(slot, srcPix, 8)

	dst := NewPaged(Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: MaxPages, LazyFirstPage: true})
	srcPage := src.Page(slot.Page)
	dstPage := dst.EnsurePageSnapshot(slot.Page, srcPage.W, srcPage.H, srcPage.BPP, srcPage.Generation())
	if dstPage == nil {
		t.Fatal("EnsurePageSnapshot returned nil")
	}

	dirtyRects, full := srcPage.Changes(srcPage.Generation(), 0)
	if full || len(dirtyRects) == 0 {
		t.Fatalf("unexpected Changes result: rects=%v full=%v", dirtyRects, full)
	}
	for _, r := range dirtyRects {
		sub := make([]byte, r.Dx()*r.Dy())
		for y := 0; y < r.Dy(); y++ {
			off := (r.Min.Y+y)*srcPage.W + r.Min.X
			copy(sub[y*r.Dx():(y+1)*r.Dx()], srcPage.Pix[off:off+r.Dx()])
		}
		if !dst.ApplyRect(slot.Page, srcPage.Generation(), r, sub, r.Dx()) {
			t.Fatalf("ApplyRect(%v) failed", r)
		}
	}
	if !bytes.Equal(dstPage.Pixels(), srcPage.Pixels()) {
		t.Fatal("mirrored page pixels differ from source")
	}
	if dst.PageGenLockFree(slot.Page) != srcPage.Generation() {
		t.Fatalf("PageGenLockFree = %d, want %d", dst.PageGenLockFree(slot.Page), srcPage.Generation())
	}

	// Sparse high page ID (MaxPages - 1) leaves intermediate pages inactive.
	hiID := PageID(MaxPages - 1)
	hi := dst.EnsurePageSnapshot(hiID, 16, 16, 1, 7)
	if hi == nil || dst.Stats().ActivePages != 2 {
		t.Fatalf("unexpected sparse snapshot state: hi=%v active=%d", hi != nil, dst.Stats().ActivePages)
	}

	dst.ReleasePageSnapshot(hiID)
	if dst.Page(hiID) != nil || dst.Stats().ActivePages != 1 {
		t.Fatal("ReleasePageSnapshot did not deactivate high page cleanly")
	}

	// Downstream AppendChanges sees exact dirty region recorded by ApplyRect.
	prevVer := dstPage.Version()
	if !dst.ApplyRect(slot.Page, srcPage.Generation(), image.Rect(2, 2, 6, 5), make([]byte, 4*3), 4) {
		t.Fatal("second ApplyRect failed")
	}
	outRects, _, _, outFull := dstPage.AppendChanges(nil, nil, srcPage.Generation(), prevVer)
	if outFull || len(outRects) != 1 || outRects[0] != image.Rect(2, 2, 6, 5) {
		t.Fatalf("AppendChanges mismatch: rects=%v full=%v", outRects, outFull)
	}
}

func TestPageAppendChangesVersionRegressionReturnsFull(t *testing.T) {
	t.Parallel()
	dst := NewPaged(Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: MaxPages, LazyFirstPage: true})
	p := dst.EnsurePageSnapshot(0, 64, 64, 1, 1)
	if p == nil {
		t.Fatal("EnsurePageSnapshot returned nil")
	}
	if !dst.ApplyRect(0, 1, image.Rect(0, 0, 8, 8), make([]byte, 8*8), 8) {
		t.Fatal("ApplyRect failed")
	}
	if p.Generation() != 1 || p.Version() != 1 {
		t.Fatalf("unexpected page state: gen=%d ver=%d", p.Generation(), p.Version())
	}
	rects, nextGen, nextVer, full := p.AppendChanges(nil, nil, 1, 10)
	if !full || len(rects) != 0 || nextGen != 1 || nextVer != 1 {
		t.Fatalf("AppendChanges with higher caller version returned full=%v rects=%v gen=%d ver=%d; want full=true, nextGen=1, nextVer=1", full, rects, nextGen, nextVer)
	}
}
