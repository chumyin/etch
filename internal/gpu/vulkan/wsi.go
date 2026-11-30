//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"unsafe"
)

type vkSwapchainState struct {
	surface     vkSurfaceKHR
	swapchain   vkSwapchainKHR
	format      uint32
	colorSpace  uint32
	width       uint32
	height      uint32
	canSample   bool
	images      []vkImage
	views       []vkImageView
	descSets    []vkDescriptorSet
	layouts     []uint32
}

func (s *vkSwapchainState) destroySwapchain(d *Device, store *vkUploadStore) {
	if d == nil {
		return
	}
	var cs callScratch
	for i := range s.views {
		if s.views[i] != 0 {
			cs.call3(d.dp.destroyImageView, d.dev, uintptr(s.views[i]), 0)
			s.views[i] = 0
		}
	}
	s.views = s.views[:0]
	s.images = s.images[:0]
	s.descSets = s.descSets[:0]
	s.layouts = s.layouts[:0]
	if s.swapchain != 0 && d.dp.destroySwapchainKHR != 0 {
		cs.call3(d.dp.destroySwapchainKHR, d.dev, uintptr(s.swapchain), 0)
		s.swapchain = 0
	}
	_ = store
}

func (s *vkSwapchainState) destroyAll(d *Device, store *vkUploadStore) {
	s.destroySwapchain(d, store)
	if s.surface != 0 && d != nil && d.ip.destroySurfaceKHR != 0 {
		var cs callScratch
		cs.call3(d.ip.destroySurfaceKHR, d.inst, uintptr(s.surface), 0)
		s.surface = 0
	}
}

func (s *vkSwapchainState) initOrRebuild(d *Device, store *vkUploadStore, width, height uint32) error {
	if s.surface == 0 {
		return fmt.Errorf("vulkan: nil WSI surface")
	}
	if !d.hasSwapchain || d.dp.createSwapchainKHR == 0 {
		return fmt.Errorf("vulkan: VK_KHR_swapchain unavailable")
	}

	var cs callScratch
	var supported vkBool32
	if res := cs.call4(d.ip.getPhysicalDeviceSurfaceSupport, d.pd, uintptr(d.qFamily), uintptr(s.surface), uintptr(unsafe.Pointer(&supported))); res != vkSuccess || supported == 0 {
		return fmt.Errorf("vulkan: queue family %d does not support presentation", d.qFamily)
	}

	var caps vkSurfaceCapabilitiesKHR
	if res := cs.call3(d.ip.getPhysicalDeviceSurfaceCaps, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&caps))); res != vkSuccess {
		return vkErr("vkGetPhysicalDeviceSurfaceCapabilitiesKHR", res)
	}

	var fmtCount uint32
	_ = cs.call4(d.ip.getPhysicalDeviceSurfaceFormats, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&fmtCount)), 0)
	if fmtCount == 0 {
		return fmt.Errorf("vulkan: surface reports 0 formats")
	}
	formats := make([]vkSurfaceFormatKHR, fmtCount)
	if res := cs.call4(d.ip.getPhysicalDeviceSurfaceFormats, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&fmtCount)), uintptr(unsafe.Pointer(&formats[0]))); res != vkSuccess {
		return vkErr("vkGetPhysicalDeviceSurfaceFormatsKHR", res)
	}

	chosen := formats[0]
	for _, f := range formats {
		if f.Format == vkFormatB8G8R8A8Unorm && f.ColorSpace == vkColorSpaceSRGBNonlinearKHR {
			chosen = f
			break
		}
		if f.Format == vkFormatR8G8B8A8Unorm && f.ColorSpace == vkColorSpaceSRGBNonlinearKHR {
			chosen = f
		}
	}

	var modeCount uint32
	_ = cs.call4(d.ip.getPhysicalDeviceSurfaceModes, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&modeCount)), 0)
	presentMode := uint32(vkPresentModeFIFOKHR)
	if modeCount > 0 {
		modes := make([]uint32, modeCount)
		if cs.call4(d.ip.getPhysicalDeviceSurfaceModes, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&modeCount)), uintptr(unsafe.Pointer(&modes[0]))) == vkSuccess {
			for _, m := range modes {
				if m == vkPresentModeMailboxKHR {
					presentMode = vkPresentModeMailboxKHR
					break
				}
			}
		}
	}

	ext := vkExtent2D{Width: max(width, 1), Height: max(height, 1)}
	if caps.CurrentExtent.Width != ^uint32(0) && caps.CurrentExtent.Width > 0 && caps.CurrentExtent.Height > 0 {
		ext = caps.CurrentExtent
	} else {
		ext.Width = min(max(ext.Width, caps.MinImageExtent.Width), max(caps.MaxImageExtent.Width, ext.Width))
		ext.Height = min(max(ext.Height, caps.MinImageExtent.Height), max(caps.MaxImageExtent.Height, ext.Height))
	}

	minImages := max(caps.MinImageCount+1, maxInFlight)
	if caps.MaxImageCount > 0 && minImages > caps.MaxImageCount {
		minImages = caps.MaxImageCount
	}

	usage := uint32(vkImageUsageColorAttachmentBit)
	canSample := caps.SupportedUsageFlags&vkImageUsageSampledBit != 0
	if canSample {
		usage |= vkImageUsageSampledBit
	}
	compAlpha := uint32(vkCompositeAlphaOpaqueBitKHR)
	if caps.SupportedCompositeAlpha&vkCompositeAlphaPreMultipliedBitKHR != 0 {
		compAlpha = vkCompositeAlphaPreMultipliedBitKHR
	} else if caps.SupportedCompositeAlpha&vkCompositeAlphaPostMultipliedBitKHR != 0 {
		compAlpha = vkCompositeAlphaPostMultipliedBitKHR
	} else if caps.SupportedCompositeAlpha&vkCompositeAlphaInheritBitKHR != 0 {
		compAlpha = vkCompositeAlphaInheritBitKHR
	}

	old := s.swapchain
	// Clean old views before creating new swapchain.
	for i := range s.views {
		if s.views[i] != 0 {
			cs.call3(d.dp.destroyImageView, d.dev, uintptr(s.views[i]), 0)
			s.views[i] = 0
		}
	}
	s.views = s.views[:0]

	sci := vkSwapchainCreateInfoKHR{
		SType:            vkStructureTypeSwapchainCreateInfoKHR,
		Surface:          s.surface,
		MinImageCount:    minImages,
		ImageFormat:      chosen.Format,
		ImageColorSpace:  chosen.ColorSpace,
		ImageExtent:      ext,
		ImageArrayLayers: 1,
		ImageUsage:       usage,
		ImageSharingMode: vkSharingModeExclusive,
		PreTransform:     caps.CurrentTransform,
		CompositeAlpha:   compAlpha,
		PresentMode:      presentMode,
		Clipped:          vkTrue,
		OldSwapchain:     old,
	}
	var newSC vkSwapchainKHR
	res := cs.call4(d.dp.createSwapchainKHR, d.dev, uintptr(unsafe.Pointer(&sci)), 0, uintptr(unsafe.Pointer(&newSC)))
	if old != 0 {
		cs.call3(d.dp.destroySwapchainKHR, d.dev, uintptr(old), 0)
	}
	if res != vkSuccess || newSC == 0 {
		s.swapchain = 0
		return vkErr("vkCreateSwapchainKHR", res)
	}

	s.swapchain = newSC
	s.format = chosen.Format
	s.colorSpace = chosen.ColorSpace
	s.width = ext.Width
	s.height = ext.Height
	s.canSample = canSample

	var imgCount uint32
	if res := cs.call4(d.dp.getSwapchainImagesKHR, d.dev, uintptr(newSC), uintptr(unsafe.Pointer(&imgCount)), 0); res != vkSuccess || imgCount == 0 {
		return vkErr("vkGetSwapchainImagesKHR", res)
	}
	s.images = make([]vkImage, imgCount)
	if res := cs.call4(d.dp.getSwapchainImagesKHR, d.dev, uintptr(newSC), uintptr(unsafe.Pointer(&imgCount)), uintptr(unsafe.Pointer(&s.images[0]))); res != vkSuccess {
		return vkErr("vkGetSwapchainImagesKHR", res)
	}

	s.views = make([]vkImageView, imgCount)
	s.descSets = make([]vkDescriptorSet, imgCount)
	s.layouts = make([]uint32, imgCount)
	for i, img := range s.images {
		ivci := vkImageViewCreateInfo{
			SType:    vkStructureTypeImageViewCreateInfo,
			Image:    img,
			ViewType: vkImageViewType2D,
			Format:   chosen.Format,
			SubresourceRange: vkImageSubresourceRange{
				AspectMask: vkImageAspectColorBit,
				LevelCount: 1,
				LayerCount: 1,
			},
		}
		if res := cs.call4(d.dp.createImageView, d.dev, uintptr(unsafe.Pointer(&ivci)), 0, uintptr(unsafe.Pointer(&s.views[i]))); res != vkSuccess {
			return vkErr("vkCreateImageView(swapchain)", res)
		}
		if canSample && store != nil {
			s.descSets[i] = store.allocTexDescriptor(s.views[i])
		}
		s.layouts[i] = vkImageLayoutUndefined
	}
	return nil
}
