package atlas

import "image"

// Options configures a PagedAtlas. Zero fields use defaults tuned for L0 glyph
// and shape sheets (InitialSize 256, MaxPageSize 1024, MaxPages 16, BPP 1).
type Options struct {
	BPP           int
	InitialSize   int
	MaxPageSize   int
	MaxPages      int
	LazyFirstPage bool
	StagingOnly   bool
}

// Upload describes one staged rectangle ready for GPU texture copy/blit.
// Pix holds Rect.Dy() rows of Stride bytes, including cleared 1px right/bottom
// padding inside the page boundary.
type Upload struct {
	Page   PageID
	Gen    uint64
	Rect   image.Rectangle
	Pix    []byte
	Stride int
}

// Stats summarizes live geometry, pinning, and memory usage across all pages.
type Stats struct {
	Pages        int
	ActivePages  int
	PinnedPages  int
	PinnedSlots  int32
	UsedArea     int
	TotalArea    int
	BackingBytes int
	StagingBytes int
	Evictions    uint64
}

const maxRetainedStagingCap = 64 * 1024

type stagedOp struct {
	page   PageID
	gen    uint64
	rect   image.Rectangle
	off    int
	stride int
}

type stagingRing struct {
	buf []byte
	ops []stagedOp
}

func (s *stagingRing) appendRect(page PageID, gen uint64, r image.Rectangle, w, h, bpp int, src []byte, srcStride int) {
	dw, dh := r.Dx(), r.Dy()
	dstStride := dw * bpp
	need := dstStride * dh
	off := len(s.buf)
	if cap(s.buf)-off < need {
		grown := make([]byte, off+need, max(cap(s.buf)*2, off+need, 4096))
		copy(grown, s.buf)
		s.buf = grown
	} else {
		s.buf = s.buf[:off+need]
	}
	dst := s.buf[off : off+need]
	rowBytes := w * bpp
	for j := range h {
		rowDst := dst[j*dstStride:]
		copy(rowDst[:rowBytes], src[j*srcStride:][:rowBytes])
		if dw > w {
			clear(rowDst[rowBytes : rowBytes+bpp])
		}
	}
	if dh > h {
		clear(dst[h*dstStride : (h+1)*dstStride])
	}
	s.ops = append(s.ops, stagedOp{
		page:   page,
		gen:    gen,
		rect:   r,
		off:    off,
		stride: dstStride,
	})
}

func (s *stagingRing) reset() {
	s.buf = s.buf[:0]
	s.ops = s.ops[:0]
}

func (s *stagingRing) shrink() {
	if len(s.ops) == 0 && cap(s.buf) > maxRetainedStagingCap {
		s.buf = nil
		s.ops = nil
	}
}

// PagedAtlas manages a bounded set of shelf-packed texture pages with
// reference-counted page pinning, bounded multi-rect dirty tracking, and
// optional staging-only uploads. Caller synchronizes access (typically atlasMu).
type PagedAtlas struct {
	opts      Options
	pages     []*Page
	nextGen   uint64
	evictions uint64
	stage     stagingRing
}

// NewPaged constructs a PagedAtlas with opts.
func NewPaged(opts Options) *PagedAtlas {
	if opts.BPP != 1 && opts.BPP != 4 {
		opts.BPP = 1
	}
	if opts.InitialSize <= 0 {
		opts.InitialSize = 256
	}
	if opts.MaxPageSize <= 0 {
		opts.MaxPageSize = 1024
	}
	opts.MaxPageSize = min(opts.MaxPageSize, MaxAtlasSize)
	opts.InitialSize = min(opts.InitialSize, opts.MaxPageSize)
	if opts.MaxPages <= 0 {
		opts.MaxPages = 16
	}
	pa := &PagedAtlas{
		opts:    opts,
		nextGen: 1,
	}
	if !opts.LazyFirstPage {
		pa.addPage(opts.InitialSize, opts.InitialSize)
	}
	return pa
}

// Options returns the resolved configuration of the atlas.
func (pa *PagedAtlas) Options() Options { return pa.opts }

// Page returns the Page for id, or nil when id is out of range or inactive.
func (pa *PagedAtlas) Page(id PageID) *Page {
	if int(id) >= len(pa.pages) {
		return nil
	}
	p := pa.pages[id]
	if !p.Active() {
		return nil
	}
	return p
}

// PageCount returns the number of page slots currently tracked (check Active).
func (pa *PagedAtlas) PageCount() int { return len(pa.pages) }

func (pa *PagedAtlas) allocGen() uint64 {
	g := pa.nextGen
	pa.nextGen++
	return g
}

func (pa *PagedAtlas) activeCount() int {
	n := 0
	for _, p := range pa.pages {
		if p.Active() {
			n++
		}
	}
	return n
}

func (pa *PagedAtlas) pageSizeFor(activeIndex, minW, minH int) (int, int) {
	size := pa.opts.InitialSize << min(activeIndex, 8)
	size = min(size, pa.opts.MaxPageSize)
	need := max(minW, minH)
	for size < need && size < MaxAtlasSize {
		size = min(size*2, MaxAtlasSize)
	}
	return size, size
}

func (pa *PagedAtlas) addPage(w, h int) *Page {
	// Reuse the lowest inactive stub so PageIDs stay compact and stable.
	for _, p := range pa.pages {
		if !p.Active() {
			p.init(pa.opts.BPP, w, h, pa.allocGen(), pa.opts.StagingOnly)
			return p
		}
	}
	id := PageID(len(pa.pages))
	p := newPage(id, pa.opts.BPP, w, h, pa.allocGen(), pa.opts.StagingOnly)
	pa.pages = append(pa.pages, p)
	return p
}

func (pa *PagedAtlas) canFitAutoPage(w, h int) bool {
	return w > 0 && h > 0 && w+1 <= pa.opts.MaxPageSize && h+1 <= pa.opts.MaxPageSize
}

func (pa *PagedAtlas) canFitMaxPage(w, h int) bool {
	return w > 0 && h > 0 && w+1 <= MaxAtlasSize && h+1 <= MaxAtlasSize
}

func (pa *PagedAtlas) oversizedDims(minW, minH int) (int, int) {
	pw := min(max(nextPow2(minW), pa.opts.InitialSize), MaxAtlasSize)
	ph := min(max(nextPow2(minH), pa.opts.InitialSize), MaxAtlasSize)
	return pw, ph
}

func nextPow2(v int) int {
	p := 1
	for p < v && p < MaxAtlasSize {
		p <<= 1
	}
	return p
}

// Alloc reserves a lasting w×h rectangle on an existing active page or adds a
// new page (up to MaxPageSize) when below MaxPages, without relocating existing
// slots. Bitmaps exceeding all active pages and MaxPageSize return false so
// MakeRoom can open or expand a page explicitly.
func (pa *PagedAtlas) Alloc(w, h int, frame uint64) (Slot, bool) {
	if !pa.canFitMaxPage(w, h) {
		return Slot{}, false
	}
	// Prefer the newest active page first to keep active glyphs densely packed,
	// then scan older active pages that still have slack space.
	for i := len(pa.pages) - 1; i >= 0; i-- {
		p := pa.pages[i]
		if x, y, ok := p.allocLasting(w, h, frame); ok {
			return Slot{Gen: p.gen, Page: p.ID, X: uint16(x), Y: uint16(y), W: uint16(w), H: uint16(h)}, true
		}
	}
	if !pa.canFitAutoPage(w, h) {
		return Slot{}, false
	}
	active := pa.activeCount()
	if active >= pa.opts.MaxPages {
		return Slot{}, false
	}
	pw, ph := pa.pageSizeFor(active, w+1, h+1)
	p := pa.addPage(pw, ph)
	x, y, ok := p.allocLasting(w, h, frame)
	if !ok {
		return Slot{}, false
	}
	return Slot{Gen: p.gen, Page: p.ID, X: uint16(x), Y: uint16(y), W: uint16(w), H: uint16(h)}, true
}

// AllocTransient reserves a single-frame w×h rectangle in any existing active
// page's transient zone (opening page 0 only when LazyFirstPage has 0 pages).
// Transient misses never auto-open additional permanent GPU pages.
func (pa *PagedAtlas) AllocTransient(w, h int) (Slot, bool) {
	if !pa.canFitMaxPage(w, h) {
		return Slot{}, false
	}
	for i := len(pa.pages) - 1; i >= 0; i-- {
		p := pa.pages[i]
		if x, y, ok := p.allocTransient(w, h); ok {
			return Slot{Gen: p.gen, Page: p.ID, X: uint16(x), Y: uint16(y), W: uint16(w), H: uint16(h)}, true
		}
	}
	if pa.activeCount() == 0 && pa.opts.MaxPages > 0 && pa.canFitAutoPage(w, h) {
		pw, ph := pa.pageSizeFor(0, w+1, h+1)
		p := pa.addPage(pw, ph)
		if x, y, ok := p.allocTransient(w, h); ok {
			return Slot{Gen: p.gen, Page: p.ID, X: uint16(x), Y: uint16(y), W: uint16(w), H: uint16(h)}, true
		}
	}
	return Slot{}, false
}

// EnsurePageFor guarantees an active page can hold at least minW×minH pixels
// (clamped to MaxAtlasSize). It reports addedOrReclaimed=true only when it
// opened a new page or reclaimed/resized an existing page (so callers know room
// was actually created), and didReclaim=true with reclaimed set when an existing
// page's contents were discarded.
func (pa *PagedAtlas) EnsurePageFor(minW, minH int, curFrame uint64) (reclaimed PageID, didReclaim bool, addedOrReclaimed bool) {
	if minW <= 0 || minH <= 0 || minW > MaxAtlasSize || minH > MaxAtlasSize {
		return 0, false, false
	}
	for _, p := range pa.pages {
		if p.Active() && p.W >= minW && p.H >= minH {
			return 0, false, false
		}
	}
	pw, ph := pa.oversizedDims(minW, minH)
	if pa.activeCount() < pa.opts.MaxPages {
		pa.addPage(pw, ph)
		return 0, false, true
	}
	if id, okReclaim := pa.ReclaimColdPage(curFrame); okReclaim {
		p := pa.pages[id]
		p.init(pa.opts.BPP, pw, ph, pa.allocGen(), pa.opts.StagingOnly)
		return id, true, true
	}
	if id, okReset := pa.ResetUnpinnedPage(); okReset {
		p := pa.pages[id]
		p.init(pa.opts.BPP, pw, ph, pa.allocGen(), pa.opts.StagingOnly)
		return id, true, true
	}
	return 0, false, false
}

// MaxPageDims returns the largest W and H among active pages (or 0, 0 if empty).
func (pa *PagedAtlas) MaxPageDims() (maxW, maxH int) {
	for _, p := range pa.pages {
		if p.Active() {
			maxW = max(maxW, p.W)
			maxH = max(maxH, p.H)
		}
	}
	return maxW, maxH
}

// FirstPage returns page 0 when active, else nil.
func (pa *PagedAtlas) FirstPage() *Page { return pa.Page(0) }

// ResetTransient frees transient shelves across all active pages in O(pages).
func (pa *PagedAtlas) ResetTransient() {
	for _, p := range pa.pages {
		p.resetTransient()
	}
}

// Put copies src into slot on its target page and clears 1px right/bottom border
// padding, writing either into CPU Page.Pix or into the staging ring.
func (pa *PagedAtlas) Put(slot Slot, src []byte, stride int) {
	p := pa.Page(slot.Page)
	if p == nil || p.gen != slot.Gen {
		return
	}
	p.put(int(slot.X), int(slot.Y), int(slot.W), int(slot.H), src, stride, &pa.stage)
}

// Touch updates page's last-used frame stamp without allocating or modifying pixels.
func (pa *PagedAtlas) Touch(page PageID, frame uint64) {
	if p := pa.Page(page); p != nil {
		p.touch(frame)
	}
}

// Pin increments page's pin count so eviction, reclaim, and Shrink cannot drop it.
func (pa *PagedAtlas) Pin(page PageID) bool {
	p := pa.Page(page)
	if p == nil {
		return false
	}
	p.pins++
	return true
}

// PinGen increments page's pin count only when page is active at generation gen.
func (pa *PagedAtlas) PinGen(page PageID, gen uint64) bool {
	p := pa.Page(page)
	if p == nil || p.gen != gen {
		return false
	}
	p.pins++
	return true
}

// Unpin decrements page's pin count when previously pinned.
func (pa *PagedAtlas) Unpin(page PageID) bool {
	p := pa.Page(page)
	if p == nil || p.pins <= 0 {
		return false
	}
	p.pins--
	return true
}

// UnpinGen decrements page's pin count only when page is active at generation gen.
func (pa *PagedAtlas) UnpinGen(page PageID, gen uint64) bool {
	p := pa.Page(page)
	if p == nil || p.gen != gen || p.pins <= 0 {
		return false
	}
	p.pins--
	return true
}

// ReclaimColdPage resets the oldest unpinned active page whose lastUsed < curFrame
// (or any oldest unpinned active page when curFrame == 0), incrementing only that
// page's generation while keeping all other pages' coordinates and pins untouched.
func (pa *PagedAtlas) ReclaimColdPage(curFrame uint64) (PageID, bool) {
	var best *Page
	var bestUsed uint64
	for _, p := range pa.pages {
		if !p.Active() || p.pins > 0 {
			continue
		}
		lu := p.lastUsed.Load()
		if curFrame > 0 && lu >= curFrame {
			continue
		}
		if best == nil || lu < bestUsed || (lu == bestUsed && p.ID < best.ID) {
			best = p
			bestUsed = lu
		}
	}
	if best == nil {
		return 0, false
	}
	best.reset(pa.allocGen())
	pa.evictions++
	return best.ID, true
}

// ResetUnpinnedPage resets the oldest unpinned active page even if touched in
// the current frame, used only as a last resort when at MaxPages and no cold page exists.
func (pa *PagedAtlas) ResetUnpinnedPage() (PageID, bool) {
	return pa.ReclaimColdPage(0)
}

// Shrink releases cold unpinned active pages beyond keepPages (preferring oldest
// pages first) and downsizes an oversized unpinned page 0 back to InitialSize
// (or drops all unpinned pages when keepPages == 0 and LazyFirstPage is set).
// Pinned pages are never dropped or moved; reclaimed holds the cleared PageIDs.
func (pa *PagedAtlas) Shrink(keepPages int) (reclaimed []PageID) {
	keepPages = max(keepPages, 0)
	if keepPages == 0 && pa.opts.LazyFirstPage {
		for _, p := range pa.pages {
			if p.Active() && p.pins == 0 {
				p.release(pa.allocGen())
				pa.evictions++
				reclaimed = append(reclaimed, p.ID)
			}
		}
		pa.trimTrailingInactive()
		pa.stage.shrink()
		return reclaimed
	}

	// Count active pages; retain up to keepPages (always keeping all pinned
	// pages plus newest unpinned pages if active > keepPages).
	for pa.activeCount() > keepPages {
		var victim *Page
		var victimUsed uint64
		for _, p := range pa.pages {
			if !p.Active() || p.pins > 0 {
				continue
			}
			if keepPages > 0 && p.ID == 0 {
				// Keep page 0 unless forced to release all unpinned pages or downsize separately.
				continue
			}
			lu := p.lastUsed.Load()
			if victim == nil || lu < victimUsed || (lu == victimUsed && p.ID > victim.ID) {
				victim = p
				victimUsed = lu
			}
		}
		if victim == nil {
			break
		}
		victim.release(pa.allocGen())
		pa.evictions++
		reclaimed = append(reclaimed, victim.ID)
	}

	if p0 := pa.Page(0); p0 != nil && p0.pins == 0 && (p0.W > pa.opts.InitialSize || p0.H > pa.opts.InitialSize) {
		p0.init(pa.opts.BPP, pa.opts.InitialSize, pa.opts.InitialSize, pa.allocGen(), pa.opts.StagingOnly)
		reclaimed = append(reclaimed, p0.ID)
	}
	pa.trimTrailingInactive()
	pa.stage.shrink()
	return reclaimed
}

func (pa *PagedAtlas) trimTrailingInactive() {
	n := len(pa.pages)
	for n > 0 && !pa.pages[n-1].Active() && pa.pages[n-1].pins == 0 {
		n--
	}
	pa.pages = pa.pages[:n]
}

// Reset resets all active unpinned pages (or drops all pages when LazyFirstPage),
// clearing pending staging ops.
func (pa *PagedAtlas) Reset() {
	pa.stage.reset()
	pa.stage.shrink()
	if pa.opts.LazyFirstPage {
		keptAny := false
		for _, p := range pa.pages {
			if !p.Active() {
				continue
			}
			if p.pins > 0 {
				keptAny = true
				continue
			}
			p.release(pa.allocGen())
		}
		if !keptAny {
			pa.pages = pa.pages[:0]
			return
		}
		pa.trimTrailingInactive()
		return
	}
	for _, p := range pa.pages {
		if p.Active() && p.pins == 0 {
			p.reset(pa.allocGen())
		}
	}
}

// ForceReset clears every active page regardless of pins (used for explicit
// device loss / full font-rendering reconfiguration).
func (pa *PagedAtlas) ForceReset() {
	pa.stage.reset()
	pa.stage.shrink()
	for _, p := range pa.pages {
		p.pins = 0
	}
	if pa.opts.LazyFirstPage {
		pa.pages = pa.pages[:0]
		return
	}
	for _, p := range pa.pages {
		if p.Active() {
			p.reset(pa.allocGen())
		}
	}
}

// Changes returns coalesced dirty rects for page id, or full=true if stale/invalid.
func (pa *PagedAtlas) Changes(id PageID, gen, version uint64) ([]image.Rectangle, bool) {
	p := pa.Page(id)
	if p == nil {
		return nil, true
	}
	return p.Changes(gen, version)
}

// PendingUploads returns the number of staged upload rectangles waiting to drain.
func (pa *PagedAtlas) PendingUploads() int { return len(pa.stage.ops) }

// DrainUploads iterates staged upload rects in order (StagingOnly mode) whose
// target page is still active at the staged generation, then resets the staging
// ring for reuse without freeing modest capacity.
func (pa *PagedAtlas) DrainUploads(fn func(Upload)) {
	if fn != nil {
		for _, op := range pa.stage.ops {
			p := pa.Page(op.page)
			if p == nil || p.gen != op.gen {
				continue
			}
			size := op.stride * op.rect.Dy()
			fn(Upload{
				Page:   op.page,
				Gen:    op.gen,
				Rect:   op.rect,
				Pix:    pa.stage.buf[op.off : op.off+size],
				Stride: op.stride,
			})
		}
	}
	pa.stage.reset()
}

// ClearUploads discards pending staged pixel uploads without invoking a callback.
func (pa *PagedAtlas) ClearUploads() { pa.stage.reset() }

// Stats returns aggregate page, pin, area, and memory counts across the atlas.
func (pa *PagedAtlas) Stats() Stats {
	var st Stats
	st.Pages = len(pa.pages)
	st.Evictions = pa.evictions
	st.StagingBytes = len(pa.stage.buf)
	for _, p := range pa.pages {
		if !p.Active() {
			continue
		}
		st.ActivePages++
		if p.pins > 0 {
			st.PinnedPages++
			st.PinnedSlots += p.pins
		}
		st.UsedArea += p.usedArea
		st.TotalArea += p.W * p.H
		st.BackingBytes += len(p.Pix)
	}
	return st
}
