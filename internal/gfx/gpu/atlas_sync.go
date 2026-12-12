package gpu

import (
	"image"

	"github.com/ekesti/etch/internal/gfx/atlas"
	"github.com/ekesti/etch/internal/gfx/scene"
)

const maxTrackedPages = atlas.MaxPages

// AtlasUploader receives texture lifecycle and sub-rect upload operations from AtlasSync.
type AtlasUploader interface {
	EnsurePage(kind scene.AtlasKind, page atlas.PageID, width, height, bpp int, gen uint64)
	UploadRect(kind scene.AtlasKind, page atlas.PageID, rect image.Rectangle, pix []byte, stride int)
	ReleasePage(kind scene.AtlasKind, page atlas.PageID)
}

// SyncStats summarizes work performed during one AtlasSync pass.
type SyncStats struct {
	PagesChecked  uint32
	FullPages     uint32
	PartialRects  uint32
	UploadedBytes uint64
}

type pageSyncState struct {
	gen     uint64
	version uint64
	w       int32
	h       int32
	bpp     uint8
	active  bool
}

type kindSyncState struct {
	pa      *atlas.PagedAtlas
	lastVer uint64
	synced  bool
	maxSeen int
	pages   [maxTrackedPages]pageSyncState
}

// AtlasSync incrementally synchronizes Mask, Shape, and Color PagedAtlases into
// a GPU or CPU texture backend with zero steady-state allocations.
type AtlasSync struct {
	kinds   [3]kindSyncState
	scratch atlas.ChangeScratch
	rectBuf []image.Rectangle
}

// Reset invalidates all tracked GPU page versions (e.g. after device loss or purge recovery).
func (s *AtlasSync) Reset() {
	s.kinds = [3]kindSyncState{}
	s.rectBuf = s.rectBuf[:0]
}

// ResetKind invalidates tracked page versions for a single AtlasKind.
func (s *AtlasSync) ResetKind(kind scene.AtlasKind) {
	if int(kind) < len(s.kinds) {
		s.kinds[kind] = kindSyncState{}
	}
}

// Sync synchronizes all configured atlases in res against uploader.
func (s *AtlasSync) Sync(res Resources, uploader AtlasUploader) SyncStats {
	if res.AtlasLocker != nil {
		res.AtlasLocker.Lock()
		defer res.AtlasLocker.Unlock()
	}
	var total SyncStats
	if res.MaskAtlas != nil {
		st := s.SyncKind(scene.AtlasMask, res.MaskAtlas, uploader)
		total.add(st)
	}
	if res.ShapeAtlas != nil {
		st := s.SyncKind(scene.AtlasShape, res.ShapeAtlas, uploader)
		total.add(st)
	}
	if res.ColorAtlas != nil {
		st := s.SyncKind(scene.AtlasColor, res.ColorAtlas, uploader)
		total.add(st)
	}
	return total
}

func (st *SyncStats) add(o SyncStats) {
	st.PagesChecked += o.PagesChecked
	st.FullPages += o.FullPages
	st.PartialRects += o.PartialRects
	st.UploadedBytes += o.UploadedBytes
}

// SyncKind synchronizes a single backed PagedAtlas incrementally via Page.Changes.
func (s *AtlasSync) SyncKind(kind scene.AtlasKind, pa *atlas.PagedAtlas, uploader AtlasUploader) SyncStats {
	var stats SyncStats
	if pa == nil || uploader == nil || int(kind) >= len(s.kinds) {
		return stats
	}

	ks := &s.kinds[kind]
	ver := pa.Version()
	if ks.pa != pa {
		for i := 0; i < ks.maxSeen; i++ {
			if ks.pages[i].active {
				uploader.ReleasePage(kind, atlas.PageID(i))
			}
		}
		*ks = kindSyncState{pa: pa}
	} else if ks.synced && ks.lastVer == ver {
		return stats
	}

	n := pa.PageCount()
	limit := min(n, maxTrackedPages)

	// Reclaim tracked GPU pages that no longer exist in pa.
	for i := limit; i < ks.maxSeen; i++ {
		if ks.pages[i].active {
			uploader.ReleasePage(kind, atlas.PageID(i))
			ks.pages[i] = pageSyncState{}
		}
	}
	ks.maxSeen = limit

	for i := 0; i < limit; i++ {
		stats.PagesChecked++
		p := pa.Page(atlas.PageID(i))
		ps := &ks.pages[i]
		if p == nil || !p.Active() {
			if ps.active {
				uploader.ReleasePage(kind, atlas.PageID(i))
				*ps = pageSyncState{}
			}
			continue
		}

		gen := p.Generation()
		ver := p.Version()
		needEnsure := !ps.active || ps.gen != gen || int(ps.w) != p.W || int(ps.h) != p.H || int(ps.bpp) != p.BPP
		if !needEnsure && ps.version == ver {
			continue
		}
		if needEnsure {
			uploader.EnsurePage(kind, p.ID, p.W, p.H, p.BPP, gen)
		}

		pix := p.Pixels()
		if pix == nil {
			continue
		}

		var full bool
		if needEnsure {
			s.rectBuf, full = p.AppendInitialChanges(s.rectBuf[:0], &s.scratch)
		} else {
			s.rectBuf, _, _, full = p.AppendChanges(s.rectBuf[:0], &s.scratch, ps.gen, ps.version)
		}
		rects := s.rectBuf
		stride := p.W * p.BPP
		if full {
			fullRect := image.Rect(0, 0, p.W, p.H)
			uploader.UploadRect(kind, p.ID, fullRect, pix, stride)
			stats.FullPages++
			stats.UploadedBytes += uint64(stride * p.H)
		} else {
			for _, r := range rects {
				if r.Empty() {
					continue
				}
				off := r.Min.Y*stride + r.Min.X*p.BPP
				sub := pix[off:]
				uploader.UploadRect(kind, p.ID, r, sub, stride)
				stats.PartialRects++
				stats.UploadedBytes += uint64(r.Dx() * r.Dy() * p.BPP)
			}
		}

		ps.active = true
		ps.gen = gen
		ps.version = ver
		ps.w = int32(p.W)
		ps.h = int32(p.H)
		ps.bpp = uint8(p.BPP)
	}
	ks.lastVer = ver
	ks.synced = true
	return stats
}
