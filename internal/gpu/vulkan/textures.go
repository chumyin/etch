//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
)

type vkTex struct {
	img            vkImage
	view           vkImageView
	mem            vkDeviceMemory
	poolAlloc      vkImagePoolAlloc
	descSet        vkDescriptorSet
	descSetNearest vkDescriptorSet
	w              int
	h              int
	bpp            int
	fmt            uint32
	gen            uint64
	lastUsed       uint64
	byteSize       uint64
	layout         uint32
	dirtyTransfer  bool
}

func vkFormatForBPP(bpp int) uint32 {
	if bpp == 1 {
		return vkFormatR8Unorm
	}
	return vkFormatR8G8B8A8Unorm
}

func vkFormatForImage(format gpu.ImageFormat) uint32 {
	switch format {
	case gpu.FormatBGRA8Premul:
		return vkFormatB8G8R8A8Unorm
	case gpu.FormatA8:
		return vkFormatR8Unorm
	default:
		return vkFormatR8G8B8A8Unorm
	}
}

func (d *Device) createTexture2D(cs *callScratch, w, h uint32, vkFmt uint32, usage uint32) (vkTex, bool) {
	return d.createTexture2DSwizzled(cs, w, h, vkFmt, usage, vkComponentMapping{})
}

func (d *Device) createTexture2DSwizzled(cs *callScratch, w, h uint32, vkFmt uint32, usage uint32, swizzle vkComponentMapping) (vkTex, bool) {
	return d.createTexture2DMipsSwizzled(cs, w, h, 1, vkFmt, usage, swizzle)
}

func (d *Device) createTexture2DMipsSwizzled(cs *callScratch, w, h, mipLevels uint32, vkFmt uint32, usage uint32, swizzle vkComponentMapping) (vkTex, bool) {
	if maxDim := d.pdProps.Limits.MaxImageDimension2D; maxDim > 0 && (w > maxDim || h > maxDim) {
		return vkTex{}, false
	}
	if mipLevels < 1 {
		mipLevels = 1
	}
	var t vkTex
	t.w = int(w)
	t.h = int(h)
	t.fmt = vkFmt
	t.layout = vkImageLayoutUndefined

	ici := vkImageCreateInfo{
		SType:         vkStructureTypeImageCreateInfo,
		ImageType:     vkImageType2D,
		Format:        vkFmt,
		Extent:        vkExtent3D{Width: max(w, 1), Height: max(h, 1), Depth: 1},
		MipLevels:     mipLevels,
		ArrayLayers:   1,
		Samples:       vkSampleCount1Bit,
		Tiling:        vkImageTilingOptimal,
		Usage:         usage,
		SharingMode:   vkSharingModeExclusive,
		InitialLayout: vkImageLayoutUndefined,
	}
	if res := cs.call4(d.dp.createImage, d.dev, uintptr(unsafe.Pointer(&ici)), 0, uintptr(unsafe.Pointer(&t.img))); res != vkSuccess || t.img == 0 {
		return vkTex{}, false
	}

	var req vkMemoryRequirements
	cs.call3(d.dp.getImageMemoryReqs, d.dev, uintptr(t.img), uintptr(unsafe.Pointer(&req)))
	pref := uint32(0)
	isTransient := usage&vkImageUsageTransientAttachmentBit != 0
	if isTransient {
		pref = vkMemoryPropertyLazilyAllocatedBit
	}
	memIdx, _, ok := d.findMemoryType(req.MemoryTypeBits, vkMemoryPropertyDeviceLocalBit, pref)
	if !ok {
		memIdx, _, ok = d.findMemoryType(req.MemoryTypeBits, 0, pref)
	}
	if !ok {
		cs.call3NoPtr(d.dp.destroyImage, d.dev, uintptr(t.img), 0)
		return vkTex{}, false
	}

	var bindOffset uint64
	if !isTransient && req.Size <= vkImagePoolMaxSuballoc {
		if pa, ok := d.imgPool.alloc(d, req, memIdx, false); ok {
			t.poolAlloc = pa
			t.mem = pa.mem
			bindOffset = pa.offset
		}
	}
	if t.mem == 0 {
		mai := vkMemoryAllocateInfo{
			SType:           vkStructureTypeMemoryAllocateInfo,
			AllocationSize:  req.Size,
			MemoryTypeIndex: memIdx,
		}
		if res := cs.call4(d.dp.allocateMemory, d.dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&t.mem))); res != vkSuccess || t.mem == 0 {
			cs.call3NoPtr(d.dp.destroyImage, d.dev, uintptr(t.img), 0)
			return vkTex{}, false
		}
	}
	if res := cs.call4(d.dp.bindImageMemory, d.dev, uintptr(t.img), uintptr(t.mem), uintptr(bindOffset)); res != vkSuccess {
		d.destroyTexture(cs, &t)
		return vkTex{}, false
	}

	aspect := uint32(vkImageAspectColorBit)
	if vkFmt == vkFormatS8Uint {
		aspect = vkImageAspectStencilBit
	} else if vkFmt == vkFormatD24UnormS8Uint || vkFmt == vkFormatD32SfloatS8Uint {
		aspect = vkImageAspectDepthBit | vkImageAspectStencilBit
	}
	ivci := vkImageViewCreateInfo{
		SType:      vkStructureTypeImageViewCreateInfo,
		Image:      t.img,
		ViewType:   vkImageViewType2D,
		Format:     vkFmt,
		Components: swizzle,
		SubresourceRange: vkImageSubresourceRange{
			AspectMask: aspect,
			LevelCount: mipLevels,
			LayerCount: 1,
		},
	}
	if res := cs.call4(d.dp.createImageView, d.dev, uintptr(unsafe.Pointer(&ivci)), 0, uintptr(unsafe.Pointer(&t.view))); res != vkSuccess || t.view == 0 {
		d.destroyTexture(cs, &t)
		return vkTex{}, false
	}
	t.byteSize = req.Size
	return t, true
}

func (d *Device) createTexture2DViewLevel(cs *callScratch, img vkImage, vkFmt uint32, level uint32) vkImageView {
	ivci := vkImageViewCreateInfo{
		SType:    vkStructureTypeImageViewCreateInfo,
		Image:    img,
		ViewType: vkImageViewType2D,
		Format:   vkFmt,
		SubresourceRange: vkImageSubresourceRange{
			AspectMask:   vkImageAspectColorBit,
			BaseMipLevel: level,
			LevelCount:   1,
			LayerCount:   1,
		},
	}
	var vw vkImageView
	if res := cs.call4(d.dp.createImageView, d.dev, uintptr(unsafe.Pointer(&ivci)), 0, uintptr(unsafe.Pointer(&vw))); res != vkSuccess {
		return 0
	}
	return vw
}

func (d *Device) destroyTexture(cs *callScratch, t *vkTex) {
	if t == nil || (t.view == 0 && t.img == 0 && t.mem == 0 && !t.poolAlloc.pooled) {
		return
	}
	if t.view != 0 {
		cs.call3NoPtr(d.dp.destroyImageView, d.dev, uintptr(t.view), 0)
		t.view = 0
	}
	if t.img != 0 {
		cs.call3NoPtr(d.dp.destroyImage, d.dev, uintptr(t.img), 0)
		t.img = 0
	}
	if t.poolAlloc.pooled {
		d.imgPool.free(d, t.poolAlloc)
		t.poolAlloc = vkImagePoolAlloc{}
		t.mem = 0
	} else if t.mem != 0 {
		cs.call3NoPtr(d.dp.freeMemory, d.dev, uintptr(t.mem), 0)
		t.mem = 0
	}
	t.byteSize = 0
	t.dirtyTransfer = false
	t.layout = vkImageLayoutUndefined
}

func cmdTransitionImage(
	cs *callScratch,
	d *Device,
	cmd vkCommandBuffer,
	bar *vkImageMemoryBarrier,
	img vkImage,
	aspect vkFlags,
	oldLayout, newLayout uint32,
	srcAccess, dstAccess vkFlags,
	srcStage, dstStage vkFlags,
) {
	cmdTransitionImageLevels(cs, d, cmd, bar, img, aspect, 0, 1, oldLayout, newLayout, srcAccess, dstAccess, srcStage, dstStage)
}

func cmdTransitionImageLevels(
	cs *callScratch,
	d *Device,
	cmd vkCommandBuffer,
	bar *vkImageMemoryBarrier,
	img vkImage,
	aspect vkFlags,
	baseLevel, levelCount uint32,
	oldLayout, newLayout uint32,
	srcAccess, dstAccess vkFlags,
	srcStage, dstStage vkFlags,
) {
	*bar = vkImageMemoryBarrier{
		SType:               vkStructureTypeImageMemoryBarrier,
		SrcAccessMask:       srcAccess,
		DstAccessMask:       dstAccess,
		OldLayout:           oldLayout,
		NewLayout:           newLayout,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Image:               img,
		SubresourceRange: vkImageSubresourceRange{
			AspectMask:   aspect,
			BaseMipLevel: baseLevel,
			LevelCount:   levelCount,
			LayerCount:   1,
		},
	}
	cs.call10(d.dp.cmdPipelineBarrier, cmd,
		uintptr(srcStage), uintptr(dstStage),
		0, 0, 0, 0, 0,
		1, uintptr(unsafe.Pointer(bar)))
}
