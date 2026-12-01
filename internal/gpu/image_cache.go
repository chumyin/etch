package gpu

import (
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/internal/platform"
)

// DefaultImageCacheBudget caps decoded image backing storage at 128 MiB.
const DefaultImageCacheBudget uint64 = 128 * 1024 * 1024

// ImageFormat describes the channel layout of an ImageCache entry.
type ImageFormat uint8

const (
	FormatRGBA8Premul ImageFormat = iota
	FormatBGRA8Premul
	FormatA8
)

// BytesPerPixel returns the pixel stride in bytes for f.
func (f ImageFormat) BytesPerPixel() int {
	if f == FormatA8 {
		return 1
	}
	return 4
}

// ImageEntry holds CPU-retained pixels and lifecycle metadata for an image ID.
type ImageEntry struct {
	Pix        []byte
	Generation uint64
	LastFrame  uint64
	ByteSize   uint64
	Width      int
	Height     int
	Stride     int
	Pinned     int32
	ID         uint16
	Format     ImageFormat
	Volatile   bool
}

type evictedItem struct {
	id  uint16
	gen uint64
}

type lruNode struct {
	entry ImageEntry
	prev  int32
	next  int32
	inUse bool
}

// ImageHandle is a lightweight generational reference for retained L1/L2 image slots.
type ImageHandle struct {
	ID         uint16
	Generation uint64
}

// ImageCache manages decoded image resources under a bounded byte budget with
// O(1) LRU tracking, explicit pinning, and residency-aware trimming.
type ImageCache struct {
	mu          sync.RWMutex
	budget      uint64
	usedBytes   uint64
	usedAtomic  atomic.Uint64
	nextGen     uint64
	nextID      uint16
	evictions   uint64
	evictEpoch  atomic.Uint64
	onEvict     func(id uint16, gen uint64)
	index       map[uint16]int32
	nodes       []lruNode
	freeList    []int32
	head        int32
	tail        int32
	volatileAmt uint64
}

// NewImageCache allocates an ImageCache bounded by budgetBytes (defaults to 128 MiB if <= 0).
func NewImageCache(budgetBytes uint64) *ImageCache {
	if budgetBytes == 0 {
		budgetBytes = DefaultImageCacheBudget
	}
	return &ImageCache{
		budget:  budgetBytes,
		nextGen: 1,
		nextID:  1,
		index:   make(map[uint16]int32, 64),
		head:    -1,
		tail:    -1,
	}
}

// SetOnEvict registers a callback invoked after internal eviction locks are released.
func (c *ImageCache) SetOnEvict(fn func(id uint16, gen uint64)) {
	c.mu.Lock()
	c.onEvict = fn
	c.mu.Unlock()
}

func notifyEvict(fn func(uint16, uint64), ev []evictedItem) {
	for _, it := range ev {
		fn(it.id, it.gen)
	}
}

// Budget returns the configured maximum cache size in bytes.
func (c *ImageCache) Budget() uint64 {
	c.mu.RLock()
	b := c.budget
	c.mu.RUnlock()
	return b
}

// UsedBytes returns the total pixel bytes currently stored lock-free in O(1).
func (c *ImageCache) UsedBytes() uint64 {
	if c == nil {
		return 0
	}
	return c.usedAtomic.Load()
}

// Evictions returns the cumulative count of evicted entries.
func (c *ImageCache) Evictions() uint64 {
	c.mu.RLock()
	e := c.evictions
	c.mu.RUnlock()
	return e
}

// EvictEpoch returns a monotonic counter incremented on every removal/eviction,
// letting GPU backends skip dead-texture map sweeps in steady state.
func (c *ImageCache) EvictEpoch() uint64 {
	return c.evictEpoch.Load()
}

// Has reports whether id is currently resident (and matches gen when gen != 0).
func (c *ImageCache) Has(id uint16, gen uint64) bool {
	c.mu.RLock()
	idx, ok := c.index[id]
	match := ok && (gen == 0 || c.nodes[idx].entry.Generation == gen)
	c.mu.RUnlock()
	return match
}

// Len returns the number of resident image entries.
func (c *ImageCache) Len() int {
	c.mu.RLock()
	n := len(c.index)
	c.mu.RUnlock()
	return n
}

// Put inserts or replaces image id, copying pix tightly and bumping Generation.
// When tight packing shrinks memory or existing capacity suffices, buffers are reused.
func (c *ImageCache) Put(id uint16, width, height, stride int, format ImageFormat, pix []byte) uint64 {
	if id == 0 || width <= 0 || height <= 0 {
		return 0
	}
	bpp := format.BytesPerPixel()
	minStride := width * bpp
	if stride <= 0 {
		stride = minStride
	}
	if stride < minStride || len(pix) < stride*(height-1)+minStride {
		return 0
	}

	var evBuf [16]evictedItem
	ev := evBuf[:0]

	c.mu.Lock()
	gen := c.nextGen
	c.nextGen++
	byteSize := uint64(minStride * height)

	var idx int32
	var ok bool
	if idx, ok = c.index[id]; ok {
		n := &c.nodes[idx]
		c.usedBytes -= n.entry.ByteSize
		if n.entry.Volatile {
			c.volatileAmt -= n.entry.ByteSize
			n.entry.Volatile = false
		}
		c.moveToFront(idx)
	} else {
		idx = c.allocNode()
		c.index[id] = idx
		c.insertFront(idx)
	}

	e := &c.nodes[idx].entry
	e.ID = id
	e.Width = width
	e.Height = height
	e.Stride = minStride
	e.Format = format
	e.Generation = gen
	e.ByteSize = byteSize
	// Always allocate a fresh slice so concurrent snapshots returned by Get are never mutated in place.
	e.Pix = make([]byte, byteSize)
	if stride == minStride {
		copy(e.Pix, pix[:byteSize])
	} else {
		for y := 0; y < height; y++ {
			copy(e.Pix[y*minStride:(y+1)*minStride], pix[y*stride:y*stride+minStride])
		}
	}
	c.usedBytes += byteSize
	var evOut *[]evictedItem
	if c.onEvict != nil {
		evOut = &ev
	}
	c.evictOverflowLocked(id, evOut)
	c.usedAtomic.Store(c.usedBytes)
	fn := c.onEvict
	c.mu.Unlock()

	if fn != nil && len(ev) > 0 {
		notifyEvict(fn, ev)
	}
	return gen
}

// AllocHandle selects an unused non-zero image ID, stores the decoded pixels,
// and returns a generational ImageHandle (false if invalid inputs or ID space full).
func (c *ImageCache) AllocHandle(width, height, stride int, format ImageFormat, pix []byte) (ImageHandle, bool) {
	if width <= 0 || height <= 0 {
		return ImageHandle{}, false
	}
	c.mu.Lock()
	var picked uint16
	start := c.nextID
	if start == 0 {
		start = 1
	}
	cand := start
	for range 65535 {
		if cand != 0 {
			if _, used := c.index[cand]; !used {
				picked = cand
				next := cand + 1
				if next == 0 {
					next = 1
				}
				c.nextID = next
				break
			}
		}
		cand++
		if cand == 0 {
			cand = 1
		}
	}
	c.mu.Unlock()
	if picked == 0 {
		return ImageHandle{}, false
	}
	gen := c.Put(picked, width, height, stride, format, pix)
	if gen == 0 {
		return ImageHandle{}, false
	}
	return ImageHandle{ID: picked, Generation: gen}, true
}

// Handle returns the current ImageHandle for id if resident.
func (c *ImageCache) Handle(id uint16) (ImageHandle, bool) {
	c.mu.RLock()
	idx, ok := c.index[id]
	if !ok {
		c.mu.RUnlock()
		return ImageHandle{}, false
	}
	gen := c.nodes[idx].entry.Generation
	c.mu.RUnlock()
	return ImageHandle{ID: id, Generation: gen}, true
}

// RemoveHandle deletes h only when its generation still matches the resident entry.
func (c *ImageCache) RemoveHandle(h ImageHandle) bool {
	if h.ID == 0 || h.Generation == 0 {
		return false
	}
	c.mu.Lock()
	idx, ok := c.index[h.ID]
	if !ok || c.nodes[idx].entry.Generation != h.Generation {
		c.mu.Unlock()
		return false
	}
	hasEvict := c.onEvict != nil
	item := c.removeNodeLocked(idx)
	c.compactEmptyLocked()
	fn := c.onEvict
	c.mu.Unlock()
	if hasEvict && fn != nil {
		fn(item.id, item.gen)
	}
	return true
}

// Touch marks id as recently used at frame without mutating pixels.
func (c *ImageCache) Touch(id uint16, frame uint64) bool {
	c.mu.Lock()
	idx, ok := c.index[id]
	if !ok {
		c.mu.Unlock()
		return false
	}
	e := &c.nodes[idx].entry
	e.LastFrame = frame
	if e.Volatile {
		e.Volatile = false
		c.volatileAmt -= e.ByteSize
	}
	c.moveToFront(idx)
	c.mu.Unlock()
	return true
}

// Get returns a snapshot copy of the entry metadata (including its backing slice
// header) and updates LastFrame/LRU position when frame > 0. The returned Pix
// slice remains valid until the entry is updated or evicted.
func (c *ImageCache) Get(id uint16, frame uint64) (ImageEntry, bool) {
	c.mu.RLock()
	idx, ok := c.index[id]
	if !ok {
		c.mu.RUnlock()
		return ImageEntry{}, false
	}
	e := c.nodes[idx].entry
	c.mu.RUnlock()

	if frame != 0 && (e.Volatile || e.LastFrame == 0 || (frame > e.LastFrame && frame-e.LastFrame >= 16+uint64(id&15))) {
		c.Touch(id, frame)
		e.LastFrame = frame
		e.Volatile = false
	}
	return e, true
}

// Pin increments the refcount pin on id so budget trims skip it.
func (c *ImageCache) Pin(id uint16) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx, ok := c.index[id]
	if !ok {
		return false
	}
	c.nodes[idx].entry.Pinned++
	if c.nodes[idx].entry.Volatile {
		c.nodes[idx].entry.Volatile = false
		c.volatileAmt -= c.nodes[idx].entry.ByteSize
	}
	return true
}

// Unpin decrements the refcount pin on id (clamped at 0).
func (c *ImageCache) Unpin(id uint16) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx, ok := c.index[id]
	if !ok {
		return false
	}
	if c.nodes[idx].entry.Pinned > 0 {
		c.nodes[idx].entry.Pinned--
	}
	return true
}

// Delete removes id immediately.
func (c *ImageCache) Delete(id uint16) bool {
	c.mu.Lock()
	idx, ok := c.index[id]
	if !ok {
		c.mu.Unlock()
		return false
	}
	var item evictedItem
	hasEvict := c.onEvict != nil
	item = c.removeNodeLocked(idx)
	c.compactEmptyLocked()
	fn := c.onEvict
	c.mu.Unlock()
	if hasEvict && fn != nil {
		fn(item.id, item.gen)
	}
	return true
}

// MarkColdVolatile flags unpinned entries untouched for more than maxAge frames
// as Volatile and returns the count and bytes marked.
func (c *ImageCache) MarkColdVolatile(curFrame, maxAge uint64) (marked int, bytes uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for cur := c.tail; cur >= 0; cur = c.nodes[cur].prev {
		e := &c.nodes[cur].entry
		if e.Pinned > 0 {
			continue
		}
		if curFrame >= e.LastFrame && curFrame-e.LastFrame >= maxAge && !e.Volatile {
			e.Volatile = true
			c.volatileAmt += e.ByteSize
			marked++
			bytes += e.ByteSize
		}
	}
	return marked, bytes
}

// TrimTo evicts LRU unpinned entries (preferring volatile entries first) until
// UsedBytes <= targetBytes or no unpinned entries remain.
func (c *ImageCache) TrimTo(targetBytes uint64) (evicted int, reclaimed uint64) {
	var evBuf [16]evictedItem
	ev := evBuf[:0]
	c.mu.Lock()
	var evOut *[]evictedItem
	if c.onEvict != nil {
		evOut = &ev
	}
	evicted, reclaimed = c.trimToLocked(targetBytes, 0, evOut)
	fn := c.onEvict
	c.mu.Unlock()
	if fn != nil && len(ev) > 0 {
		notifyEvict(fn, ev)
	}
	return evicted, reclaimed
}

// SetResidency applies tiered cache policy:
//   - Active / Tier1A: keep resident
//   - Tier1B: mark cold (> 60 frames) entries volatile and trim overflow > 50% budget
//   - Hidden: mark all unpinned entries volatile and trim to 25% budget
//   - LowMemory: flush all unpinned entries immediately
func (c *ImageCache) SetResidency(tier platform.ResidencyTier, curFrame uint64) (evicted int, reclaimed uint64) {
	var evBuf [16]evictedItem
	ev := evBuf[:0]
	c.mu.Lock()
	var evOut *[]evictedItem
	if c.onEvict != nil {
		evOut = &ev
	}

	switch tier {
	case platform.ResidencyActive, platform.ResidencyTier1A:
		c.mu.Unlock()
		return 0, 0
	case platform.ResidencyTier1B:
		for cur := c.tail; cur >= 0; cur = c.nodes[cur].prev {
			e := &c.nodes[cur].entry
			if e.Pinned == 0 && !e.Volatile && curFrame >= e.LastFrame && curFrame-e.LastFrame >= 60 {
				e.Volatile = true
				c.volatileAmt += e.ByteSize
			}
		}
		evicted, reclaimed = c.trimToLocked(c.budget/2, 0, evOut)
	case platform.ResidencyHidden:
		for cur := c.tail; cur >= 0; cur = c.nodes[cur].prev {
			e := &c.nodes[cur].entry
			if e.Pinned == 0 && !e.Volatile {
				e.Volatile = true
				c.volatileAmt += e.ByteSize
			}
		}
		evicted, reclaimed = c.trimToLocked(c.budget/4, 0, evOut)
	case platform.ResidencyLowMemory:
		evicted, reclaimed = c.trimToLocked(0, 0, evOut)
	default:
		c.mu.Unlock()
		return 0, 0
	}
	fn := c.onEvict
	c.mu.Unlock()
	if fn != nil && len(ev) > 0 {
		notifyEvict(fn, ev)
	}
	return evicted, reclaimed
}

func (c *ImageCache) evictOverflowLocked(keepID uint16, evOut *[]evictedItem) {
	if c.usedBytes <= c.budget {
		return
	}
	c.trimToLocked(c.budget, keepID, evOut)
}

func (c *ImageCache) trimToLocked(targetBytes uint64, skipID uint16, evOut *[]evictedItem) (evicted int, reclaimed uint64) {
	// Pass 1: reclaim Volatile unpinned LRU entries first when any are present.
	if c.volatileAmt > 0 {
		cur := c.tail
		for c.usedBytes > targetBytes && cur >= 0 {
			prev := c.nodes[cur].prev
			e := &c.nodes[cur].entry
			if e.ID != skipID && e.Pinned == 0 && e.Volatile {
				sz := e.ByteSize
				item := c.removeNodeLocked(cur)
				if evOut != nil {
					*evOut = append(*evOut, item)
				}
				evicted++
				reclaimed += sz
			}
			cur = prev
		}
	}
	// Pass 2: reclaim remaining unpinned LRU entries.
	cur := c.tail
	for c.usedBytes > targetBytes && cur >= 0 {
		prev := c.nodes[cur].prev
		e := &c.nodes[cur].entry
		if e.ID != skipID && e.Pinned == 0 {
			sz := e.ByteSize
			item := c.removeNodeLocked(cur)
			if evOut != nil {
				*evOut = append(*evOut, item)
			}
			evicted++
			reclaimed += sz
		}
		cur = prev
	}
	c.compactEmptyLocked()
	return evicted, reclaimed
}

func (c *ImageCache) compactEmptyLocked() {
	if len(c.index) == 0 && cap(c.nodes) > 64 {
		c.nodes = nil
		c.freeList = nil
		c.head = -1
		c.tail = -1
		c.index = make(map[uint16]int32, 64)
	}
}

func (c *ImageCache) removeNodeLocked(idx int32) evictedItem {
	n := &c.nodes[idx]
	item := evictedItem{id: n.entry.ID, gen: n.entry.Generation}
	sz := n.entry.ByteSize
	c.usedBytes -= sz
	c.usedAtomic.Store(c.usedBytes)
	if n.entry.Volatile {
		c.volatileAmt -= sz
	}
	c.evictions++
	c.evictEpoch.Add(1)
	delete(c.index, item.id)
	c.unlink(idx)
	n.entry = ImageEntry{}
	n.inUse = false
	c.freeList = append(c.freeList, idx)
	return item
}

func (c *ImageCache) allocNode() int32 {
	if n := len(c.freeList); n > 0 {
		idx := c.freeList[n-1]
		c.freeList = c.freeList[:n-1]
		c.nodes[idx] = lruNode{prev: -1, next: -1, inUse: true}
		return idx
	}
	idx := int32(len(c.nodes))
	c.nodes = append(c.nodes, lruNode{prev: -1, next: -1, inUse: true})
	return idx
}

func (c *ImageCache) insertFront(idx int32) {
	n := &c.nodes[idx]
	n.prev = -1
	n.next = c.head
	if c.head >= 0 {
		c.nodes[c.head].prev = idx
	}
	c.head = idx
	if c.tail < 0 {
		c.tail = idx
	}
}

func (c *ImageCache) unlink(idx int32) {
	n := &c.nodes[idx]
	if n.prev >= 0 {
		c.nodes[n.prev].next = n.next
	} else if c.head == idx {
		c.head = n.next
	}
	if n.next >= 0 {
		c.nodes[n.next].prev = n.prev
	} else if c.tail == idx {
		c.tail = n.prev
	}
	n.prev = -1
	n.next = -1
}

func (c *ImageCache) moveToFront(idx int32) {
	if c.head == idx {
		return
	}
	c.unlink(idx)
	c.insertFront(idx)
}
