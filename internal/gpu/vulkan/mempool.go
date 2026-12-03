//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"sync"
	"unsafe"
)

const (
	vkImagePoolBlockBytes  = 16 << 20 // 16 MiB device-memory suballocation block
	vkImagePoolMaxSuballoc = 4 << 20  // images > 4 MiB use dedicated vkAllocateMemory
)

type vkPoolSpan struct {
	offset uint64
	size   uint64
}

type vkPoolBlock struct {
	mem        vkDeviceMemory
	memTypeIdx uint32
	isLinear   bool
	size       uint64
	freeSpans  []vkPoolSpan
	allocCount int
}

type vkImagePoolAlloc struct {
	mem       vkDeviceMemory
	offset    uint64
	spanStart uint64
	spanEnd   uint64
	blockIdx  int32
	pooled    bool
}

type vkImageMemPool struct {
	mu     sync.Mutex
	blocks []*vkPoolBlock
}

func alignUpU64(v, align uint64) uint64 {
	if align <= 1 {
		return v
	}
	if align&(align-1) == 0 {
		return (v + align - 1) &^ (align - 1)
	}
	return ((v + align - 1) / align) * align
}

func (p *vkImageMemPool) alloc(d *Device, req vkMemoryRequirements, memTypeIdx uint32, isLinear bool) (vkImagePoolAlloc, bool) {
	if d == nil || req.Size == 0 || req.Size > vkImagePoolMaxSuballoc {
		return vkImagePoolAlloc{}, false
	}
	align := max(req.Alignment, 1)
	gran := d.pdProps.Limits.BufferImageGranularity
	if isLinear && gran > align {
		align = gran
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	tryBlock := func(idx int, b *vkPoolBlock) (vkImagePoolAlloc, bool) {
		for si := 0; si < len(b.freeSpans); si++ {
			sp := b.freeSpans[si]
			aligned := alignUpU64(sp.offset, align)
			end := aligned + req.Size
			if end > sp.offset+sp.size {
				continue
			}
			// Reserve [sp.offset, end) from this free span (trailing slack remains free).
			rem := (sp.offset + sp.size) - end
			if rem > 0 {
				b.freeSpans[si] = vkPoolSpan{offset: end, size: rem}
			} else {
				b.freeSpans = append(b.freeSpans[:si], b.freeSpans[si+1:]...)
			}
			b.allocCount++
			return vkImagePoolAlloc{
				mem:       b.mem,
				offset:    aligned,
				spanStart: sp.offset,
				spanEnd:   end,
				blockIdx:  int32(idx),
				pooled:    true,
			}, true
		}
		return vkImagePoolAlloc{}, false
	}

	for idx, b := range p.blocks {
		if b == nil || b.memTypeIdx != memTypeIdx || b.isLinear != isLinear {
			continue
		}
		if a, ok := tryBlock(idx, b); ok {
			return a, true
		}
	}

	// Allocate a new 16 MiB block for this memory type and tiling.
	var cs callScratch
	var mem vkDeviceMemory
	mai := vkMemoryAllocateInfo{
		SType:           vkStructureTypeMemoryAllocateInfo,
		AllocationSize:  vkImagePoolBlockBytes,
		MemoryTypeIndex: memTypeIdx,
	}
	if res := cs.call4(d.dp.allocateMemory, d.dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&mem))); res != vkSuccess || mem == 0 {
		return vkImagePoolAlloc{}, false
	}
	blk := &vkPoolBlock{
		mem:        mem,
		memTypeIdx: memTypeIdx,
		isLinear:   isLinear,
		size:       vkImagePoolBlockBytes,
		freeSpans:  []vkPoolSpan{{offset: 0, size: vkImagePoolBlockBytes}},
	}
	slot := -1
	for i, b := range p.blocks {
		if b == nil {
			slot = i
			p.blocks[i] = blk
			break
		}
	}
	if slot < 0 {
		slot = len(p.blocks)
		p.blocks = append(p.blocks, blk)
	}
	a, ok := tryBlock(slot, blk)
	if !ok {
		p.blocks[slot] = nil
		cs.call3NoPtr(d.dp.freeMemory, d.dev, uintptr(mem), 0)
		return vkImagePoolAlloc{}, false
	}
	return a, true
}

func (p *vkImageMemPool) free(d *Device, a vkImagePoolAlloc) {
	if !a.pooled || d == nil {
		return
	}
	var toFree vkDeviceMemory
	p.mu.Lock()
	idx := int(a.blockIdx)
	if idx >= 0 && idx < len(p.blocks) && p.blocks[idx] != nil {
		b := p.blocks[idx]
		span := vkPoolSpan{offset: a.spanStart, size: a.spanEnd - a.spanStart}
		// Insert sorted by offset and coalesce adjacent free spans.
		ins := len(b.freeSpans)
		for i, sp := range b.freeSpans {
			if span.offset < sp.offset {
				ins = i
				break
			}
		}
		b.freeSpans = append(b.freeSpans, vkPoolSpan{})
		copy(b.freeSpans[ins+1:], b.freeSpans[ins:])
		b.freeSpans[ins] = span
		if ins+1 < len(b.freeSpans) && b.freeSpans[ins].offset+b.freeSpans[ins].size == b.freeSpans[ins+1].offset {
			b.freeSpans[ins].size += b.freeSpans[ins+1].size
			b.freeSpans = append(b.freeSpans[:ins+1], b.freeSpans[ins+2:]...)
		}
		if ins > 0 && b.freeSpans[ins-1].offset+b.freeSpans[ins-1].size == b.freeSpans[ins].offset {
			b.freeSpans[ins-1].size += b.freeSpans[ins].size
			b.freeSpans = append(b.freeSpans[:ins], b.freeSpans[ins+1:]...)
		}
		if b.allocCount > 0 {
			b.allocCount--
		}
		// Free completely empty excess blocks (keep at most one warm block per memTypeIdx/tiling).
		if b.allocCount == 0 {
			otherExists := false
			for j, ob := range p.blocks {
				if j != idx && ob != nil && ob.memTypeIdx == b.memTypeIdx && ob.isLinear == b.isLinear {
					otherExists = true
					break
				}
			}
			if otherExists {
				toFree = b.mem
				p.blocks[idx] = nil
			}
		}
	}
	p.mu.Unlock()
	if toFree != 0 {
		var cs callScratch
		cs.call3NoPtr(d.dp.freeMemory, d.dev, uintptr(toFree), 0)
	}
}

func (p *vkImageMemPool) close(d *Device) {
	if d == nil {
		return
	}
	p.mu.Lock()
	blocks := p.blocks
	p.blocks = nil
	p.mu.Unlock()
	var cs callScratch
	for _, b := range blocks {
		if b != nil && b.mem != 0 && d.dev != 0 {
			cs.call3NoPtr(d.dp.freeMemory, d.dev, uintptr(b.mem), 0)
		}
	}
}
