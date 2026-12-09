//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"sync"
	"unsafe"
)

const vkImagePoolBlockBytes, vkImagePoolMaxSuballoc = 16 << 20, 4 << 20

type (
	vkPoolSpan  struct{ offset, size uint64 }
	vkPoolBlock struct {
		mem        vkDeviceMemory
		memTypeIdx uint32
		isLinear   bool
		size       uint64
		freeSpans  []vkPoolSpan
		allocCount int
	}
	vkImagePoolAlloc struct {
		mem               vkDeviceMemory
		offset, spanStart uint64
		spanEnd           uint64
		blockIdx          int32
		pooled            bool
	}
	vkImageMemPool struct {
		mu     sync.Mutex
		blocks []*vkPoolBlock
	}
)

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
	if isLinear && d.pdProps.Limits.BufferImageGranularity > align {
		align = d.pdProps.Limits.BufferImageGranularity
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	tryBlock := func(idx int, b *vkPoolBlock) (vkImagePoolAlloc, bool) {
		for si, sp := range b.freeSpans {
			aligned := alignUpU64(sp.offset, align)
			end := aligned + req.Size
			if end > sp.offset+sp.size {
				continue
			}
			if rem := (sp.offset + sp.size) - end; rem > 0 {
				b.freeSpans[si] = vkPoolSpan{end, rem}
			} else {
				b.freeSpans = append(b.freeSpans[:si], b.freeSpans[si+1:]...)
			}
			b.allocCount++
			return vkImagePoolAlloc{b.mem, aligned, sp.offset, end, int32(idx), true}, true
		}
		return vkImagePoolAlloc{}, false
	}
	for idx, b := range p.blocks {
		if b != nil && b.memTypeIdx == memTypeIdx && b.isLinear == isLinear {
			if a, ok := tryBlock(idx, b); ok {
				return a, true
			}
		}
	}
	var mem vkDeviceMemory
	mai := vkMemoryAllocateInfo{vkStructureTypeMemoryAllocateInfo, 0, vkImagePoolBlockBytes, uint64(memTypeIdx)}
	if vkCall4(d.dp.allocateMemory, d.dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&mem))) != vkSuccess || mem == 0 {
		return vkImagePoolAlloc{}, false
	}
	blk := &vkPoolBlock{mem, memTypeIdx, isLinear, vkImagePoolBlockBytes, []vkPoolSpan{{0, vkImagePoolBlockBytes}}, 0}
	slot := -1
	for i, b := range p.blocks {
		if b == nil {
			slot, p.blocks[i] = i, blk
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
		vkCall3NoPtr(d.dp.freeMemory, d.dev, uintptr(mem), 0)
	}
	return a, ok
}

func (p *vkImageMemPool) free(d *Device, a vkImagePoolAlloc) {
	if !a.pooled || d == nil {
		return
	}
	var toFree vkDeviceMemory
	p.mu.Lock()
	if idx := int(a.blockIdx); idx >= 0 && idx < len(p.blocks) && p.blocks[idx] != nil {
		b, span := p.blocks[idx], vkPoolSpan{a.spanStart, a.spanEnd - a.spanStart}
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
		if b.allocCount == 0 {
			for j, ob := range p.blocks {
				if j != idx && ob != nil && ob.memTypeIdx == b.memTypeIdx && ob.isLinear == b.isLinear {
					toFree, p.blocks[idx] = b.mem, nil
					break
				}
			}
		}
	}
	p.mu.Unlock()
	if toFree != 0 {
		vkCall3NoPtr(d.dp.freeMemory, d.dev, uintptr(toFree), 0)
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
	for _, b := range blocks {
		if b != nil && b.mem != 0 && d.dev != 0 {
			vkCall3NoPtr(d.dp.freeMemory, d.dev, uintptr(b.mem), 0)
		}
	}
}
