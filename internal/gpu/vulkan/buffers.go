//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"unsafe"

)

const (
	maxInFlight          = 3
	maxTrackedDirtySpans = 64
	maxTrackedAtlasPages = 64
	defaultStagingBytes  = 64 << 10  // 64 KiB baseline staging ring
	maxIdleStagingBytes  = 256 << 10 // trim above 256 KiB on Tier1A
)

type vkBufferMem struct {
	buf      vkBuffer
	mem      vkDeviceMemory
	ptr      unsafe.Pointer
	capBytes uint64
}

func (b *vkBufferMem) ensure(d *Device, needBytes uint64, usage, preferredProps uint32) (reallocated bool) {
	return b.ensureMem(d, needBytes, usage, vkMemoryPropertyHostVisibleBit|vkMemoryPropertyHostCoherentBit, preferredProps, true)
}

func (b *vkBufferMem) ensureDeviceLocal(d *Device, needBytes uint64, usage uint32) (reallocated bool) {
	return b.ensureMem(d, needBytes, usage, vkMemoryPropertyDeviceLocalBit, 0, false)
}

func (b *vkBufferMem) ensureMem(d *Device, needBytes uint64, usage, requiredProps, preferredProps uint32, mapHost bool) (reallocated bool) {
	if needBytes == 0 {
		needBytes = 64
	}
	if b.buf != 0 && b.capBytes >= needBytes {
		return false
	}
	newCap := max(b.capBytes*2, needBytes, 4096)

	var nb vkBufferMem
	bci := vkBufferCreateInfo{
		SType:       vkStructureTypeBufferCreateInfo,
		Size:        newCap,
		Usage:       usage,
		SharingMode: vkSharingModeExclusive,
	}
	if res := vkCall4(d.dp.createBuffer, d.dev, uintptr(unsafe.Pointer(&bci)), 0, uintptr(unsafe.Pointer(&nb.buf))); res != vkSuccess || nb.buf == 0 {
		return false
	}

	var req vkMemoryRequirements
	vkCall3(d.dp.getBufferMemoryReqs, d.dev, uintptr(nb.buf), uintptr(unsafe.Pointer(&req)))
	memIdx, _, ok := d.findMemoryType(req.MemoryTypeBits, requiredProps, preferredProps)
	if !ok && !mapHost {
		memIdx, _, ok = d.findMemoryType(req.MemoryTypeBits, 0, requiredProps)
	}
	if !ok {
		vkCall3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(nb.buf), 0)
		return false
	}

	mai := vkMemoryAllocateInfo{
		SType:           vkStructureTypeMemoryAllocateInfo,
		AllocationSize:  req.Size,
		MemoryTypeIndex: memIdx,
	}
	if res := vkCall4(d.dp.allocateMemory, d.dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&nb.mem))); res != vkSuccess || nb.mem == 0 {
		vkCall3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(nb.buf), 0)
		return false
	}
	if res := vkCall4(d.dp.bindBufferMemory, d.dev, uintptr(nb.buf), uintptr(nb.mem), 0); res != vkSuccess {
		vkCall3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(nb.buf), 0)
		vkCall3NoPtr(d.dp.freeMemory, d.dev, uintptr(nb.mem), 0)
		return false
	}
	if mapHost {
		var mapped unsafe.Pointer
		if res := vkCall6(d.dp.mapMemory, d.dev, uintptr(nb.mem), 0, uintptr(newCap), 0, uintptr(unsafe.Pointer(&mapped))); res != vkSuccess || mapped == nil {
			vkCall3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(nb.buf), 0)
			vkCall3NoPtr(d.dp.freeMemory, d.dev, uintptr(nb.mem), 0)
			return false
		}
		nb.ptr = mapped
	}

	b.destroy(d)
	nb.capBytes = newCap
	*b = nb
	return true
}

func (b *vkBufferMem) destroy(d *Device) {
	if b.buf == 0 && b.mem == 0 {
		return
	}
	if b.ptr != nil && b.mem != 0 {
		vkCall2NoPtr(d.dp.unmapMemory, d.dev, uintptr(b.mem))
		b.ptr = nil
	}
	if b.buf != 0 {
		vkCall3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(b.buf), 0)
		b.buf = 0
	}
	if b.mem != 0 {
		vkCall3NoPtr(d.dp.freeMemory, d.dev, uintptr(b.mem), 0)
		b.mem = 0
	}
	b.capBytes = 0
}

