package linux

import "github.com/ekesti/etch/gfx/gpu"

// WrapVkImage builds an ExternalTextureDesc wrapping an unowned VkImage handle
// created on VulkanHandles().device and transitioned to VK_IMAGE_LAYOUT_SHADER_READ_ONLY_OPTIMAL.
func WrapVkImage(vkImage uintptr, width, height int, format gpu.TextureFormat) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleVkImage,
		Width:         width,
		Height:        height,
		Format:        format,
		Premultiplied: true,
		BackendHint:   gpu.BackendVulkan,
		Handle:        vkImage,
	}
}

// WrapDMABuf builds an ExternalTextureDesc importing a Linux DMA-BUF FD into Vulkan.
func WrapDMABuf(fd int32, width, height int, format gpu.TextureFormat, strides, offsets [4]uint32, planeCount int, drmModifier uint64) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleDMABuf,
		Width:         width,
		Height:        height,
		Format:        format,
		Premultiplied: true,
		BackendHint:   gpu.BackendVulkan,
		FD:            fd,
		PlaneCount:    planeCount,
		Strides:       strides,
		Offsets:       offsets,
		DRMModifier:   drmModifier,
	}
}

// WrapDMABufNV12 builds an ExternalTextureDesc importing a bi-planar NV12 DMA-BUF FD into Vulkan.
func WrapDMABufNV12(fd int32, width, height int, strides, offsets [4]uint32, drmModifier uint64, cs gpu.YCbCrColorSpace, rng gpu.YCbCrRange) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:        gpu.ExternalHandleDMABuf,
		Width:       width,
		Height:      height,
		Format:      gpu.TexFormatNV12,
		ColorSpace:  cs,
		Range:       rng,
		BackendHint: gpu.BackendVulkan,
		FD:          fd,
		PlaneCount:  2,
		Strides:     strides,
		Offsets:     offsets,
		DRMModifier: drmModifier,
	}
}
