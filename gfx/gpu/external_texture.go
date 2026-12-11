package gpu

import (
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
)

// inFlightRetireFrames bounds the GPU in-flight frame depth before an old
// external texture generation's OnRelease hook is invoked.
const inFlightRetireFrames = 3

// TextureHandle is a lightweight generational reference to a registered
// external GPU or cross-surface texture slot in a TextureRegistry.
type TextureHandle struct {
	ID  uint16
	Gen uint32
}

// Valid reports whether h references a non-zero texture slot ID.
func (h TextureHandle) Valid() bool {
	return h.ID != 0
}

// TextureFormat identifies the pixel and plane organization of an external texture.
type TextureFormat uint8

const (
	TexFormatRGBA8Premul TextureFormat = iota
	TexFormatBGRA8Premul
	// TexFormatNV12 is bi-planar 4:2:0 YCbCr: plane 0 = Y (W x H, 1 byte/px),
	// plane 1 = interleaved CbCr (ChromaSize420, 2 bytes/px).
	TexFormatNV12
	// TexFormatI420 is tri-planar 4:2:0 YCbCr: plane 0 = Y (W x H), plane 1 = Cb (U),
	// plane 2 = Cr (V); both chroma planes are ChromaSize420 at 1 byte/px.
	TexFormatI420
)

// IsYCbCr reports whether f is a YCbCr format sampled through ColorSpace/Range.
func (f TextureFormat) IsYCbCr() bool { return f == TexFormatNV12 || f == TexFormatI420 }

// Planes returns the number of image planes of f (1 RGBA, 2 NV12, 3 I420).
func (f TextureFormat) Planes() int {
	switch f {
	case TexFormatNV12:
		return 2
	case TexFormatI420:
		return 3
	default:
		return 1
	}
}

// ChromaSize420 returns the chroma plane size of a 4:2:0 image of w x h luma samples.
func ChromaSize420(w, h int) (cw, ch int) { return (w + 1) / 2, (h + 1) / 2 }

func (f TextureFormat) String() string {
	switch f {
	case TexFormatRGBA8Premul:
		return "rgba8"
	case TexFormatBGRA8Premul:
		return "bgra8"
	case TexFormatNV12:
		return "nv12"
	case TexFormatI420:
		return "i420"
	default:
		return fmt.Sprintf("format(%d)", f)
	}
}

// YCbCrColorSpace selects the color matrix for planar/bi-planar YCbCr textures.
type YCbCrColorSpace uint8

const (
	YCbCrBT709 YCbCrColorSpace = iota
	YCbCrBT601
	YCbCrBT2020
)

func (c YCbCrColorSpace) String() string {
	switch c {
	case YCbCrBT709:
		return "bt709"
	case YCbCrBT601:
		return "bt601"
	case YCbCrBT2020:
		return "bt2020"
	default:
		return fmt.Sprintf("ycbcr(%d)", c)
	}
}

// YCbCrRange selects limited (video) or full-range sample scaling.
type YCbCrRange uint8

const (
	YCbCrRangeLimited YCbCrRange = iota
	YCbCrRangeFull
)

func (r YCbCrRange) String() string {
	switch r {
	case YCbCrRangeLimited:
		return "limited"
	case YCbCrRangeFull:
		return "full"
	default:
		return fmt.Sprintf("range(%d)", r)
	}
}

// ExternalHandleKind identifies the backing native/OS or CPU handle kind.
type ExternalHandleKind uint8

const (
	ExternalHandleNone ExternalHandleKind = iota
	ExternalHandleIOSurface
	ExternalHandleMTLTexture
	ExternalHandleDMABuf
	ExternalHandleVkImage
	ExternalHandleDXGIShared
	ExternalHandleSoftwareBuffer
)

func (k ExternalHandleKind) String() string {
	switch k {
	case ExternalHandleNone:
		return "none"
	case ExternalHandleIOSurface:
		return "iosurface"
	case ExternalHandleMTLTexture:
		return "mtl_texture"
	case ExternalHandleDMABuf:
		return "dma_buf"
	case ExternalHandleVkImage:
		return "vk_image"
	case ExternalHandleDXGIShared:
		return "dxgi_shared"
	case ExternalHandleSoftwareBuffer:
		return "software_buffer"
	default:
		return fmt.Sprintf("handle(%d)", k)
	}
}

// ExternalTextureDesc describes an externally produced or exported texture
// (native GPU handle, DMA-BUF/DXGI/IOSurface handle, or CPU buffer fallback).
type ExternalTextureDesc struct {
	Kind          ExternalHandleKind
	Width         int
	Height        int
	Format        TextureFormat
	ColorSpace    YCbCrColorSpace
	Range         YCbCrRange
	Premultiplied bool
	BackendHint   BackendKind

	// Native GPU / OS handles (zero-copy interop).
	Handle      uintptr
	AuxHandle   uintptr
	FD          int32
	PlaneCount  int
	Strides     [4]uint32
	Offsets     [4]uint32
	DRMModifier uint64

	// Cross-queue / cross-device synchronization hints.
	KeyedMutexKey uint64
	HasKeyedMutex bool
	SyncFence     uintptr
	SyncValue     uint64

	// Software / CPU buffer fallback planes:
	//   RGBA8/BGRA8: CPUPixels (CPUStride bytes/row, >= 4*Width).
	//   NV12: CPUPixels = Y (CPUStride >= Width); CPUChroma = interleaved CbCr
	//         (CPUChromaStride >= 2*cw).
	//   I420: CPUPixels = Y (CPUStride >= Width); CPUChroma = Cb/U and
	//         CPUChromaV = Cr/V, both cw x ch at CPUChromaStride >= cw,
	//   where (cw, ch) = ChromaSize420(Width, Height). Strides <= 0 mean tight rows.
	CPUPixels       []byte
	CPUStride       int
	CPUChroma       []byte
	CPUChromaStride int
	CPUChromaV      []byte

	// OnRelease is invoked strictly after in-flight GPU frames referencing this
	// generation have retired (or on Delete/Close).
	OnRelease func()
}

// CPUPlaneLayout is the validated geometry of an ExternalTextureDesc's CPU planes.
type CPUPlaneLayout struct {
	YStride      int // bytes per luma (or RGBA) row
	ChromaW      int // chroma samples per row (YCbCr formats)
	ChromaH      int // chroma rows (YCbCr formats)
	ChromaStride int // bytes per chroma row (NV12: interleaved CbCr; I420: per plane)
}

// CPUPlanes resolves default strides and validates that the CPU fallback buffers
// of d are large enough for its Format and size. ok is false when any required
// plane is missing or short.
func (d *ExternalTextureDesc) CPUPlanes() (l CPUPlaneLayout, ok bool) {
	if d.Width <= 0 || d.Height <= 0 {
		return l, false
	}
	need := func(buf []byte, stride, rowBytes, rows int) bool {
		return len(buf) >= (rows-1)*stride+rowBytes
	}
	switch d.Format {
	case TexFormatNV12, TexFormatI420:
		l.YStride = max(d.CPUStride, d.Width)
		l.ChromaW, l.ChromaH = ChromaSize420(d.Width, d.Height)
		rowBytes := l.ChromaW
		if d.Format == TexFormatNV12 {
			rowBytes = 2 * l.ChromaW
		}
		l.ChromaStride = max(d.CPUChromaStride, rowBytes)
		ok = need(d.CPUPixels, l.YStride, d.Width, d.Height) && need(d.CPUChroma, l.ChromaStride, rowBytes, l.ChromaH)
		if d.Format == TexFormatI420 {
			ok = ok && need(d.CPUChromaV, l.ChromaStride, rowBytes, l.ChromaH)
		}
		return l, ok
	default:
		l.YStride = max(d.CPUStride, 4*d.Width)
		return l, need(d.CPUPixels, l.YStride, 4*d.Width, d.Height)
	}
}

// TextureEntry is a thread-safe snapshot of a live TextureRegistry slot.
type TextureEntry struct {
	ID     uint16
	Gen    uint32
	HasCur bool
	Desc   ExternalTextureDesc
}

type regWatch struct {
	id uint64
	fn func()
}

type regSlot struct {
	id          uint16
	gen         uint32
	hasCur      bool
	retireFence uint64
	desc        ExternalTextureDesc
	watchers    []regWatch
}

type retiredTexEntry struct {
	id          uint16
	onRelease   func()
	retireFrame uint64
	retireFence uint64
}

// TextureRegistry manages external GPU and exported pass/surface textures by
// compact uint16 IDs with generational handles, watch listeners, and a 3-frame
// retire ring for safe zero-copy producer buffer recycling.
type TextureRegistry struct {
	mu             sync.RWMutex
	frame          atomic.Uint64
	completedFence atomic.Uint64
	writeEpoch     atomic.Uint64
	evictEpoch     atomic.Uint64
	nextID         uint16
	nextWatch      uint64
	slots          map[uint16]*regSlot
	retired        []retiredTexEntry
	notifyBuf      []func()
	releaseBuf     []func()
	closed         bool
}

// NewTextureRegistry allocates an empty TextureRegistry.
func NewTextureRegistry() *TextureRegistry {
	return &TextureRegistry{
		nextID: 1,
		slots:  make(map[uint16]*regSlot, 16),
	}
}

func (r *TextureRegistry) allocIDLocked() (uint16, bool) {
	if len(r.slots) >= 65535 {
		return 0, false
	}
	id := r.nextID
	for range 65535 {
		if id == 0 {
			id = 1
		}
		if _, exists := r.slots[id]; !exists {
			next := id + 1
			if next == 0 {
				next = 1
			}
			r.nextID = next
			return id, true
		}
		id++
	}
	return 0, false
}

// Alloc reserves a fresh ExternalTexture slot ID without attaching a frame yet.
func (r *TextureRegistry) Alloc() TextureHandle {
	if r == nil {
		return TextureHandle{}
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return TextureHandle{}
	}
	id, ok := r.allocIDLocked()
	if !ok {
		r.mu.Unlock()
		return TextureHandle{}
	}
	sl := &regSlot{id: id, gen: 1}
	r.slots[id] = sl
	r.mu.Unlock()
	return TextureHandle{ID: id, Gen: 1}
}

// Register allocates a new ExternalTexture slot and populates its initial descriptor.
func (r *TextureRegistry) Register(desc ExternalTextureDesc) (TextureHandle, bool) {
	if r == nil {
		return TextureHandle{}, false
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return TextureHandle{}, false
	}
	id, ok := r.allocIDLocked()
	if !ok {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return TextureHandle{}, false
	}
	sl := &regSlot{
		id:     id,
		gen:    1,
		hasCur: true,
		desc:   desc,
	}
	r.slots[id] = sl
	r.writeEpoch.Add(1)
	r.mu.Unlock()
	return TextureHandle{ID: id, Gen: 1}, true
}

// Update atomically swaps the backing descriptor on slot h, queueing any prior
// generation's OnRelease hook in the 3-frame retire ring, bumping Generation,
// and notifying watchers outside locks.
func (r *TextureRegistry) Update(h TextureHandle, desc ExternalTextureDesc) (TextureHandle, bool) {
	if r == nil || h.ID == 0 {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return TextureHandle{}, false
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return TextureHandle{}, false
	}
	sl := r.slots[h.ID]
	if sl == nil {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return TextureHandle{}, false
	}
	r.retireSlotLocked(sl)
	sl.retireFence = 0
	sl.gen++
	if sl.gen == 0 {
		sl.gen = 1
	}
	sl.desc = desc
	sl.hasCur = true
	out := TextureHandle{ID: sl.id, Gen: sl.gen}
	r.writeEpoch.Add(1)
	cbs := r.snapshotWatchersLocked(sl)
	r.mu.Unlock()

	for _, fn := range cbs {
		fn()
	}
	return out, true
}

// Get returns a snapshot of the texture registered at id.
func (r *TextureRegistry) Get(id uint16) (TextureEntry, bool) {
	if r == nil || id == 0 {
		return TextureEntry{}, false
	}
	r.mu.RLock()
	sl := r.slots[id]
	if sl == nil {
		r.mu.RUnlock()
		return TextureEntry{}, false
	}
	entry := TextureEntry{
		ID:     sl.id,
		Gen:    sl.gen,
		HasCur: sl.hasCur,
		Desc:   sl.desc,
	}
	r.mu.RUnlock()
	return entry, true
}

// Delete retires and removes texture slot id from the registry.
func (r *TextureRegistry) Delete(id uint16) bool {
	if r == nil || id == 0 {
		return false
	}
	r.mu.Lock()
	sl := r.slots[id]
	if sl == nil {
		r.mu.Unlock()
		return false
	}
	r.retireSlotLocked(sl)
	delete(r.slots, id)
	r.evictEpoch.Add(1)
	cbs := r.snapshotWatchersLocked(sl)
	r.mu.Unlock()

	for _, fn := range cbs {
		fn()
	}
	return true
}

// DeleteHandle deletes h only if h is non-zero.
func (r *TextureRegistry) DeleteHandle(h TextureHandle) bool {
	return r.Delete(h.ID)
}

func (r *TextureRegistry) retireSlotLocked(sl *regSlot) {
	if sl.hasCur && sl.desc.OnRelease != nil {
		r.retired = append(r.retired, retiredTexEntry{id: sl.id, onRelease: sl.desc.OnRelease, retireFrame: r.frame.Load() + inFlightRetireFrames, retireFence: sl.retireFence})
	}
}

// RetireOnFence binds a GPU submission fence to pending retired entries for id
// and id's active slot so OnRelease waits until CompleteFence reaches fence.
func (r *TextureRegistry) RetireOnFence(id uint16, fence uint64) {
	if r == nil || id == 0 || fence == 0 {
		return
	}
	r.mu.Lock()
	if sl := r.slots[id]; sl != nil {
		sl.retireFence = max(sl.retireFence, fence)
	}
	for i := range r.retired {
		if r.retired[i].id == id {
			r.retired[i].retireFence = max(r.retired[i].retireFence, fence)
		}
	}
	r.mu.Unlock()
}

// CompleteFence advances the completed GPU fence and invokes ready OnRelease hooks.
func (r *TextureRegistry) CompleteFence(completedFence uint64) {
	r.advanceAndDrain(false, completedFence)
}

// AdvanceFrame advances the GPU frame counter and invokes ready OnRelease hooks.
func (r *TextureRegistry) AdvanceFrame() uint64 { return r.advanceAndDrain(true, 0) }

func (r *TextureRegistry) advanceAndDrain(incFrame bool, completedFence uint64) uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	f := r.frame.Load()
	if incFrame {
		f = r.frame.Add(1)
	} else if completedFence > r.completedFence.Load() {
		r.completedFence.Store(completedFence)
	}
	cf, kept := r.completedFence.Load(), r.retired[:0]
	var ready []func()
	for _, e := range r.retired {
		if (e.retireFence == 0 && e.retireFrame <= f) || (e.retireFence > 0 && e.retireFence <= cf) {
			if e.onRelease != nil {
				ready = append(ready, e.onRelease)
			}
		} else {
			kept = append(kept, e)
		}
	}
	clear(r.retired[len(kept):])
	r.retired = kept
	r.mu.Unlock()
	for _, fn := range ready {
		fn()
	}
	return f
}

// FlushRetired immediately invokes all pending OnRelease hooks in the retire ring.
func (r *TextureRegistry) FlushRetired() {
	if r == nil {
		return
	}
	r.mu.Lock()
	var ready []func()
	if len(r.retired) > 0 {
		ready = r.releaseBuf[:0]
		for i := range r.retired {
			if r.retired[i].onRelease != nil {
				ready = append(ready, r.retired[i].onRelease)
			}
		}
		r.releaseBuf = ready[:0]
		clear(r.retired)
		r.retired = r.retired[:0]
	}
	r.mu.Unlock()

	for _, fn := range ready {
		fn()
	}
}

// Close deletes all active texture slots and immediately invokes all pending
// OnRelease callbacks.
func (r *TextureRegistry) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closed = true
	var ready []func()
	for id, sl := range r.slots {
		if sl.hasCur && sl.desc.OnRelease != nil {
			ready = append(ready, sl.desc.OnRelease)
		}
		delete(r.slots, id)
	}
	for i := range r.retired {
		if r.retired[i].onRelease != nil {
			ready = append(ready, r.retired[i].onRelease)
		}
	}
	clear(r.retired)
	r.retired = nil
	r.evictEpoch.Add(1)
	r.mu.Unlock()

	for _, fn := range ready {
		fn()
	}
}

// Len returns the number of currently registered slots.
func (r *TextureRegistry) Len() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	n := len(r.slots)
	r.mu.RUnlock()
	return n
}

// Frame returns the current retired frame counter.
func (r *TextureRegistry) Frame() uint64 {
	if r == nil {
		return 0
	}
	return r.frame.Load()
}

// WriteEpoch returns the monotonically increasing write mutation counter.
func (r *TextureRegistry) WriteEpoch() uint64 {
	if r == nil {
		return 0
	}
	return r.writeEpoch.Load()
}

// EvictEpoch returns the monotonically increasing slot deletion counter.
func (r *TextureRegistry) EvictEpoch() uint64 {
	if r == nil {
		return 0
	}
	return r.evictEpoch.Load()
}

// ForEach iterates currently registered slots under a read lock without mutating
// generations or triggering callbacks. Returning false stops iteration early.
func (r *TextureRegistry) ForEach(fn func(TextureEntry) bool) {
	if r == nil || fn == nil {
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, sl := range r.slots {
		if !fn(TextureEntry{ID: sl.id, Gen: sl.gen, HasCur: sl.hasCur, Desc: sl.desc}) {
			return
		}
	}
}

// PutSnapshot inserts or updates exact slot id for cross-process / replay mirroring.
func (r *TextureRegistry) PutSnapshot(id uint16, desc ExternalTextureDesc) bool {
	if r == nil || id == 0 {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return false
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return false
	}
	sl := r.slots[id]
	if sl == nil {
		sl = &regSlot{id: id, gen: 1}
		r.slots[id] = sl
	} else {
		r.retireSlotLocked(sl)
		sl.retireFence = 0
		sl.gen++
		if sl.gen == 0 {
			sl.gen = 1
		}
	}
	sl.desc = desc
	sl.hasCur = true
	if id >= r.nextID {
		next := id + 1
		if next == 0 {
			next = 1
		}
		r.nextID = next
	}
	r.writeEpoch.Add(1)
	cbs := r.snapshotWatchersLocked(sl)
	r.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
	return true
}

// CloneCPU returns an independent CPU-safe TextureRegistry snapshot containing copies
// of registered slots' descriptors/buffers so off-main software fallback never races.
func (r *TextureRegistry) CloneCPU() *TextureRegistry {
	if r == nil {
		return nil
	}
	out := NewTextureRegistry()
	r.mu.RLock()
	defer r.mu.RUnlock()
	out.nextID = r.nextID
	for id, sl := range r.slots {
		if !sl.hasCur {
			continue
		}
		d := sl.desc
		d.OnRelease = nil
		if len(d.CPUPixels) > 0 {
			d.CPUPixels = append([]byte(nil), d.CPUPixels...)
		}
		if len(d.CPUChroma) > 0 {
			d.CPUChroma = append([]byte(nil), d.CPUChroma...)
		}
		if len(d.CPUChromaV) > 0 {
			d.CPUChromaV = append([]byte(nil), d.CPUChromaV...)
		}
		out.slots[id] = &regSlot{
			id:     sl.id,
			gen:    sl.gen,
			hasCur: true,
			desc:   d,
		}
	}
	return out
}

// Watch subscribes fn to Update and Delete events on texture slot id,
// returning an idempotent unwatch closure.
func (r *TextureRegistry) Watch(id uint16, fn func()) func() {
	if r == nil || id == 0 || fn == nil {
		return func() {}
	}
	r.mu.Lock()
	sl := r.slots[id]
	if sl == nil || r.closed {
		r.mu.Unlock()
		return func() {}
	}
	r.nextWatch++
	wid := r.nextWatch
	sl.watchers = append(sl.watchers, regWatch{id: wid, fn: fn})
	r.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			if s := r.slots[id]; s != nil {
				for i := range s.watchers {
					if s.watchers[i].id == wid {
						last := len(s.watchers) - 1
						s.watchers[i] = s.watchers[last]
						s.watchers[last] = regWatch{}
						s.watchers = s.watchers[:last]
						break
					}
				}
			}
			r.mu.Unlock()
		})
	}
}

func (r *TextureRegistry) snapshotWatchersLocked(sl *regSlot) []func() {
	if sl == nil || len(sl.watchers) == 0 {
		return nil
	}
	out := make([]func(), 0, len(sl.watchers))
	for i := range sl.watchers {
		if sl.watchers[i].fn != nil {
			out = append(out, sl.watchers[i].fn)
		}
	}
	return out
}

// TextureInfo is a lightweight, DevTools-friendly metadata summary of one registered external texture.
type TextureInfo struct {
	ID           uint16 `json:"id"`
	Gen          uint32 `json:"gen"`
	HasCur       bool   `json:"has_cur"`
	Kind         string `json:"kind"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	Format       string `json:"format"`
	ColorSpace   string `json:"color_space,omitempty"`
	Range        string `json:"range,omitempty"`
	BackendHint  string `json:"backend_hint,omitempty"`
	WatcherCount int    `json:"watcher_count,omitempty"`
	HasSyncFence bool   `json:"has_sync_fence,omitempty"`
	KeyedMutex   bool   `json:"keyed_mutex,omitempty"`
}

// TextureRegistrySnapshot captures DevTools metadata for all live external textures
// without copying pixel buffers.
type TextureRegistrySnapshot struct {
	Frame          uint64        `json:"frame"`
	CompletedFence uint64        `json:"completed_fence,omitempty"`
	WriteEpoch     uint64        `json:"write_epoch"`
	EvictEpoch     uint64        `json:"evict_epoch"`
	RetiredPending int           `json:"retired_pending"`
	TotalWatchers  int           `json:"total_watchers"`
	Entries        []TextureInfo `json:"entries,omitempty"`
}

// Snapshot returns a deterministic metadata snapshot of all registered textures.
func (r *TextureRegistry) Snapshot() TextureRegistrySnapshot {
	if r == nil {
		return TextureRegistrySnapshot{}
	}
	r.mu.RLock()
	entries := make([]TextureInfo, 0, len(r.slots))
	totalWatchers := 0
	for _, sl := range r.slots {
		wc := len(sl.watchers)
		totalWatchers += wc
		info := TextureInfo{
			ID:           sl.id,
			Gen:          sl.gen,
			HasCur:       sl.hasCur,
			Kind:         sl.desc.Kind.String(),
			Width:        sl.desc.Width,
			Height:       sl.desc.Height,
			Format:       sl.desc.Format.String(),
			WatcherCount: wc,
			HasSyncFence: sl.desc.SyncFence != 0,
			KeyedMutex:   sl.desc.HasKeyedMutex,
		}
		if sl.desc.Format.IsYCbCr() {
			info.ColorSpace = sl.desc.ColorSpace.String()
			info.Range = sl.desc.Range.String()
		}
		if sl.desc.BackendHint != 0 || sl.desc.Kind == ExternalHandleSoftwareBuffer {
			info.BackendHint = sl.desc.BackendHint.String()
		}
		entries = append(entries, info)
	}
	retiredPending := len(r.retired)
	r.mu.RUnlock()

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ID < entries[j].ID
	})
	return TextureRegistrySnapshot{
		Frame:          r.frame.Load(),
		CompletedFence: r.completedFence.Load(),
		WriteEpoch:     r.writeEpoch.Load(),
		EvictEpoch:     r.evictEpoch.Load(),
		RetiredPending: retiredPending,
		TotalWatchers:  totalWatchers,
		Entries:        entries,
	}
}
