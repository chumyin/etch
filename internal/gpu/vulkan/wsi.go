//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"os"
	"unsafe"
)

const (
	presentModeMaskImmediate uint8 = 1 << iota
	presentModeMaskMailbox
	presentModeMaskFIFO
)

type vkSwapchainState struct {
	surface        vkSurfaceKHR
	swapchain      vkSwapchainKHR
	format         uint32
	colorSpace     uint32
	presentMode    uint32
	width          uint32
	height         uint32
	canSample      bool
	canTransferSrc bool
	surfaceProbed  bool
	chosenFormat   vkSurfaceFormatKHR
	supportedModes uint8
	fallbackMode   uint32
	resetSems      bool
	images         []vkImage
	views          []vkImageView
	descSets       []vkDescriptorSet
	layouts        []uint32
	lastFrames     []uint64
	renderDoneSems []vkSemaphore
}

func (s *vkSwapchainState) destroySwapchain(d *Device, store *vkUploadStore) {
	if d == nil {
		return
	}
	for i := range s.views {
		if s.views[i] != 0 {
			vkCall3NoPtr(d.dp.destroyImageView, d.dev, uintptr(s.views[i]), 0)
			s.views[i] = 0
		}
	}
	s.views = s.views[:0]
	s.images = s.images[:0]
	if store != nil {
		for i := range s.descSets {
			if s.descSets[i] != 0 {
				store.freeTexDescriptor(s.descSets[i])
				s.descSets[i] = 0
			}
		}
	}
	s.descSets = s.descSets[:0]
	s.layouts = s.layouts[:0]
	s.lastFrames = s.lastFrames[:0]
	for i := range s.renderDoneSems {
		if s.renderDoneSems[i] != 0 {
			vkCall3NoPtr(d.dp.destroySemaphore, d.dev, uintptr(s.renderDoneSems[i]), 0)
			s.renderDoneSems[i] = 0
		}
	}
	s.renderDoneSems = s.renderDoneSems[:0]
	if s.swapchain != 0 && d.dp.destroySwapchainKHR != 0 {
		vkCall3NoPtr(d.dp.destroySwapchainKHR, d.dev, uintptr(s.swapchain), 0)
		s.swapchain = 0
	}
}

func (s *vkSwapchainState) destroyAll(d *Device, store *vkUploadStore) {
	s.destroySwapchain(d, store)
	s.surfaceProbed = false
	s.chosenFormat = vkSurfaceFormatKHR{}
	s.supportedModes = 0
	s.fallbackMode = 0
	s.presentMode = 0
	s.resetSems = false
	if s.surface != 0 && d != nil && d.ip.destroySurfaceKHR != 0 {
		vkCall3(d.ip.destroySurfaceKHR, d.inst, uintptr(s.surface), 0)
		s.surface = 0
	}
}

func (s *vkSwapchainState) hasUndefinedLayout() bool {
	if len(s.layouts) == 0 {
		return true
	}
	for _, l := range s.layouts {
		if l == vkImageLayoutUndefined {
			return true
		}
	}
	return false
}

func (s *vkSwapchainState) hasUnrenderedImage() bool {
	if len(s.lastFrames) == 0 {
		return true
	}
	for _, f := range s.lastFrames {
		if f == 0 {
			return true
		}
	}
	return false
}

func selectPresentMode(supportedMask uint8, fallback uint32, uncapped, displayLinkPaced bool) uint32 {
	if uncapped {
		if supportedMask&presentModeMaskImmediate != 0 {
			return vkPresentModeImmediateKHR
		}
		if supportedMask&presentModeMaskMailbox != 0 {
			return vkPresentModeMailboxKHR
		}
	} else if displayLinkPaced && supportedMask&presentModeMaskMailbox != 0 {
		return vkPresentModeMailboxKHR
	}
	if supportedMask&presentModeMaskFIFO != 0 {
		return vkPresentModeFIFOKHR
	}
	return fallback
}

func (s *vkSwapchainState) probeSurface(d *Device) error {
	if s.surfaceProbed {
		return nil
	}
	var supported vkBool32
	if res := vkCall4(d.ip.getPhysicalDeviceSurfaceSupport, d.pd, uintptr(d.qFamily), uintptr(s.surface), uintptr(unsafe.Pointer(&supported))); res != vkSuccess || supported == 0 {
		return fmt.Errorf("vulkan: queue family %d does not support presentation", d.qFamily)
	}

	var fmtCount uint32
	_ = vkCall4(d.ip.getPhysicalDeviceSurfaceFormats, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&fmtCount)), 0)
	if fmtCount == 0 {
		return fmt.Errorf("vulkan: surface reports 0 formats")
	}
	formats := make([]vkSurfaceFormatKHR, fmtCount)
	if res := vkCall4(d.ip.getPhysicalDeviceSurfaceFormats, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&fmtCount)), uintptr(unsafe.Pointer(&formats[0]))); res != vkSuccess {
		return d.vkErr("vkGetPhysicalDeviceSurfaceFormatsKHR", res)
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
	_ = vkCall4(d.ip.getPhysicalDeviceSurfaceModes, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&modeCount)), 0)
	var mask uint8
	fallback := uint32(vkPresentModeFIFOKHR)
	if modeCount > 0 {
		modes := make([]uint32, modeCount)
		if vkCall4(d.ip.getPhysicalDeviceSurfaceModes, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&modeCount)), uintptr(unsafe.Pointer(&modes[0]))) == vkSuccess {
			fallback = modes[0]
			for _, m := range modes {
				switch m {
				case vkPresentModeImmediateKHR:
					mask |= presentModeMaskImmediate
				case vkPresentModeMailboxKHR:
					mask |= presentModeMaskMailbox
				case vkPresentModeFIFOKHR:
					mask |= presentModeMaskFIFO
				}
			}
		}
	}

	s.chosenFormat = chosen
	s.supportedModes = mask
	s.fallbackMode = fallback
	s.surfaceProbed = true
	return nil
}

func (s *vkSwapchainState) initOrRebuild(d *Device, store *vkUploadStore, width, height uint32, opaque, displayLinkPaced bool) error {
	if s.surface == 0 {
		return fmt.Errorf("vulkan: nil WSI surface")
	}
	if !d.hasSwapchain || d.dp.createSwapchainKHR == 0 {
		return fmt.Errorf("vulkan: VK_KHR_swapchain unavailable")
	}
	if err := s.probeSurface(d); err != nil {
		return err
	}

	var caps vkSurfaceCapabilitiesKHR
	if res := vkCall3(d.ip.getPhysicalDeviceSurfaceCaps, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&caps))); res != vkSuccess {
		return d.vkErr("vkGetPhysicalDeviceSurfaceCapabilitiesKHR", res)
	}

	chosen := s.chosenFormat
	presentMode := selectPresentMode(s.supportedModes, s.fallbackMode, os.Getenv("ETCH_UNCAPPED") == "1", displayLinkPaced)

	ext := vkExtent2D{Width: max(width, 1), Height: max(height, 1)}
	if caps.CurrentExtent.Width != ^uint32(0) && caps.CurrentExtent.Width > 0 && caps.CurrentExtent.Height > 0 {
		ext = caps.CurrentExtent
	} else {
		if caps.MaxImageExtent.Width > 0 {
			ext.Width = min(ext.Width, caps.MaxImageExtent.Width)
		}
		if caps.MaxImageExtent.Height > 0 {
			ext.Height = min(ext.Height, caps.MaxImageExtent.Height)
		}
		ext.Width = max(ext.Width, caps.MinImageExtent.Width)
		ext.Height = max(ext.Height, caps.MinImageExtent.Height)
	}

	minImages := max(caps.MinImageCount, maxInFlight)
	if caps.MaxImageCount > 0 && minImages > caps.MaxImageCount {
		minImages = caps.MaxImageCount
	}

	usage := uint32(vkImageUsageColorAttachmentBit)
	canSample := caps.SupportedUsageFlags&vkImageUsageSampledBit != 0
	if canSample {
		usage |= vkImageUsageSampledBit
	}
	canTransferSrc := caps.SupportedUsageFlags&vkImageUsageTransferSrcBit != 0
	if canTransferSrc {
		usage |= vkImageUsageTransferSrcBit
	}
	compAlpha := uint32(vkCompositeAlphaOpaqueBitKHR)
	if opaque {
		if caps.SupportedCompositeAlpha&vkCompositeAlphaOpaqueBitKHR != 0 {
			compAlpha = vkCompositeAlphaOpaqueBitKHR
		} else if caps.SupportedCompositeAlpha&vkCompositeAlphaPreMultipliedBitKHR != 0 {
			compAlpha = vkCompositeAlphaPreMultipliedBitKHR
		} else if caps.SupportedCompositeAlpha&vkCompositeAlphaPostMultipliedBitKHR != 0 {
			compAlpha = vkCompositeAlphaPostMultipliedBitKHR
		} else if caps.SupportedCompositeAlpha&vkCompositeAlphaInheritBitKHR != 0 {
			compAlpha = vkCompositeAlphaInheritBitKHR
		}
	} else {
		if caps.SupportedCompositeAlpha&vkCompositeAlphaPreMultipliedBitKHR != 0 {
			compAlpha = vkCompositeAlphaPreMultipliedBitKHR
		} else if caps.SupportedCompositeAlpha&vkCompositeAlphaPostMultipliedBitKHR != 0 {
			compAlpha = vkCompositeAlphaPostMultipliedBitKHR
		} else if caps.SupportedCompositeAlpha&vkCompositeAlphaInheritBitKHR != 0 {
			compAlpha = vkCompositeAlphaInheritBitKHR
		}
	}

	old := s.swapchain
	// Clean old views before creating new swapchain.
	for i := range s.views {
		if s.views[i] != 0 {
			vkCall3(d.dp.destroyImageView, d.dev, uintptr(s.views[i]), 0)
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
	res := vkCall4(d.dp.createSwapchainKHR, d.dev, uintptr(unsafe.Pointer(&sci)), 0, uintptr(unsafe.Pointer(&newSC)))
	if old != 0 {
		vkCall3(d.dp.destroySwapchainKHR, d.dev, uintptr(old), 0)
	}
	if res != vkSuccess || newSC == 0 {
		s.swapchain = 0
		return d.vkErr("vkCreateSwapchainKHR", res)
	}

	s.swapchain = newSC
	s.format = chosen.Format
	s.colorSpace = chosen.ColorSpace
	s.presentMode = presentMode
	s.width = ext.Width
	s.height = ext.Height
	s.canSample = canSample
	s.canTransferSrc = canTransferSrc

	var imgCount uint32
	if res := vkCall4(d.dp.getSwapchainImagesKHR, d.dev, uintptr(newSC), uintptr(unsafe.Pointer(&imgCount)), 0); res != vkSuccess || imgCount == 0 {
		return d.vkErr("vkGetSwapchainImagesKHR", res)
	}
	if int(imgCount) > cap(s.images) {
		s.images = make([]vkImage, imgCount)
	} else {
		s.images = s.images[:imgCount]
	}
	if res := vkCall4(d.dp.getSwapchainImagesKHR, d.dev, uintptr(newSC), uintptr(unsafe.Pointer(&imgCount)), uintptr(unsafe.Pointer(&s.images[0]))); res != vkSuccess {
		return d.vkErr("vkGetSwapchainImagesKHR", res)
	}

	if int(imgCount) > cap(s.views) {
		s.views = make([]vkImageView, imgCount)
	} else {
		s.views = s.views[:imgCount]
		clear(s.views)
	}
	oldDSCount := len(s.descSets)
	if int(imgCount) > cap(s.descSets) {
		newDS := make([]vkDescriptorSet, imgCount)
		copy(newDS, s.descSets)
		s.descSets = newDS
	} else {
		if store != nil {
			for i := int(imgCount); i < oldDSCount; i++ {
				store.freeTexDescriptor(s.descSets[i])
				s.descSets[i] = 0
			}
		}
		s.descSets = s.descSets[:imgCount]
	}
	if int(imgCount) > cap(s.layouts) {
		s.layouts = make([]uint32, imgCount)
	} else {
		s.layouts = s.layouts[:imgCount]
	}
	if int(imgCount) > cap(s.lastFrames) {
		s.lastFrames = make([]uint64, imgCount)
	} else {
		s.lastFrames = s.lastFrames[:imgCount]
	}

	if s.resetSems {
		for i := range s.renderDoneSems {
			if s.renderDoneSems[i] != 0 {
				vkCall3NoPtr(d.dp.destroySemaphore, d.dev, uintptr(s.renderDoneSems[i]), 0)
				s.renderDoneSems[i] = 0
			}
		}
		s.resetSems = false
	}
	oldSemCount := len(s.renderDoneSems)
	for i := int(imgCount); i < oldSemCount; i++ {
		if s.renderDoneSems[i] != 0 {
			vkCall3NoPtr(d.dp.destroySemaphore, d.dev, uintptr(s.renderDoneSems[i]), 0)
			s.renderDoneSems[i] = 0
		}
	}
	if int(imgCount) > cap(s.renderDoneSems) {
		newSems := make([]vkSemaphore, imgCount)
		copy(newSems, s.renderDoneSems)
		s.renderDoneSems = newSems
	} else {
		s.renderDoneSems = s.renderDoneSems[:imgCount]
	}

	sCI := vkSemaphoreCreateInfo{SType: vkStructureTypeSemaphoreCreateInfo}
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
		if res := vkCall4(d.dp.createImageView, d.dev, uintptr(unsafe.Pointer(&ivci)), 0, uintptr(unsafe.Pointer(&s.views[i]))); res != vkSuccess {
			return d.vkErr("vkCreateImageView(swapchain)", res)
		}
		if canSample && store != nil {
			s.descSets[i] = store.reuseTexDescriptor(s.descSets[i], s.views[i])
		} else if store != nil && s.descSets[i] != 0 {
			store.freeTexDescriptor(s.descSets[i])
			s.descSets[i] = 0
		}
		if s.renderDoneSems[i] == 0 {
			if res := vkCall4(d.dp.createSemaphore, d.dev, uintptr(unsafe.Pointer(&sCI)), 0, uintptr(unsafe.Pointer(&s.renderDoneSems[i]))); res != vkSuccess {
				return d.vkErr("vkCreateSemaphore(renderDone)", res)
			}
		}
		s.layouts[i] = vkImageLayoutUndefined
		s.lastFrames[i] = 0
	}
	return nil
}
