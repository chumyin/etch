//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"os"
	"runtime"
	"unsafe"
)

type (
	retiredSwapchain struct {
		swapchain vkSwapchainKHR
		views     []vkImageView
		sems      []vkSemaphore
		retireVal uint64
	}
	vkSwapchainState struct {
		surface, swapchain                                           vkSurfaceKHR
		presentQueue                                                 vkQueue
		presentQFamily                                               uint32
		gen                                                          uint64
		format, colorSpace, presentMode                              uint32
		width, height, fallbackMode                                  uint32
		canSample, canTransferSrc, canInputAttachment, surfaceProbed bool
		deferredAlloc, surfaceLost                                   bool
		chosenFormat                                                 vkSurfaceFormatKHR
		supportedModes                                               uint8
		images                                                       []vkImage
		views                                                        []vkImageView
		layouts                                                      []uint32
		lastFrames                                                   []uint64
		renderDoneSems                                               []vkSemaphore
		retired                                                      []retiredSwapchain
	}
)

const (
	// Wait at least maxInFlight+1 completed timeline submissions on the new swapchain
	// before destroying retired swapchain handles without calling vkDeviceWaitIdle.
	retiredSwapchainDrainLag = maxInFlight + 1
	maxRetiredSwapchains     = 16
)

func (s *vkSwapchainState) reclaimRetired(d *Device, completedVal uint64, all bool) {
	if d == nil || d.dev == 0 || len(s.retired) == 0 {
		return
	}
	if all {
		d.waitIdle()
		for _, r := range s.retired {
			d.destroyHandles(d.dp.destroyImageView, r.views...)
			d.destroyHandles(d.dp.destroySemaphore, r.sems...)
			d.destroyHandles(d.dp.destroySwapchainKHR, r.swapchain)
		}
		s.retired = s.retired[:0]
		return
	}
	kept := s.retired[:0]
	for _, r := range s.retired {
		if completedVal >= r.retireVal+retiredSwapchainDrainLag {
			d.destroyHandles(d.dp.destroyImageView, r.views...)
			d.destroyHandles(d.dp.destroySemaphore, r.sems...)
			d.destroyHandles(d.dp.destroySwapchainKHR, r.swapchain)
		} else {
			kept = append(kept, r)
		}
	}
	s.retired = kept
}

func (s *vkSwapchainState) destroySwapchain(d *Device) {
	if d == nil {
		return
	}
	if s.swapchain != 0 || len(s.renderDoneSems) > 0 || len(s.retired) > 0 {
		d.waitIdle()
	}
	s.reclaimRetired(d, 0, true)
	d.destroyHandles(d.dp.destroyImageView, s.views...)
	d.destroyHandles(d.dp.destroySemaphore, s.renderDoneSems...)
	d.destroyHandles(d.dp.destroySwapchainKHR, s.swapchain)
	s.swapchain, s.views, s.images, s.layouts, s.lastFrames, s.renderDoneSems = 0, s.views[:0], s.images[:0], s.layouts[:0], s.lastFrames[:0], s.renderDoneSems[:0]
}

func (s *vkSwapchainState) destroyAll(d *Device) {
	s.destroySwapchain(d)
	s.surfaceProbed, s.surfaceLost, s.chosenFormat, s.supportedModes, s.fallbackMode, s.presentMode = false, false, vkSurfaceFormatKHR{}, 0, 0, 0
	s.presentQFamily, s.presentQueue = 0, 0
	if s.surface != 0 && d != nil && d.ip.destroySurfaceKHR != 0 {
		vkCall3(d.ip.destroySurfaceKHR, d.inst, uintptr(s.surface), 0)
		s.surface = 0
	}
}

func selectPresentMode(mask uint8, fallback uint32, uncapped, paced bool) uint32 {
	if uncapped && mask&(1<<vkPresentModeImmediateKHR) != 0 {
		return vkPresentModeImmediateKHR
	}
	if (uncapped || paced) && mask&(1<<vkPresentModeMailboxKHR) != 0 {
		return vkPresentModeMailboxKHR
	}
	if mask&(1<<vkPresentModeFIFOKHR) != 0 {
		return vkPresentModeFIFOKHR
	}
	return fallback
}

func (s *vkSwapchainState) probeSurface(d *Device) error {
	if s.surfaceProbed {
		return nil
	}
	var surfaceErr error
	canPresent := func(idx uint32) bool {
		var sup vkBool32
		res := vkCall4(d.ip.getPhysicalDeviceSurfaceSupport, d.pd, uintptr(idx), uintptr(s.surface), uintptr(unsafe.Pointer(&sup)))
		if res == vkErrorSurfaceLostKHR {
			s.surfaceLost = true
			surfaceErr = d.vkErr("vkGetPhysicalDeviceSurfaceSupportKHR", res)
			return false
		}
		return res == vkSuccess && sup != 0
	}
	presentIdx, ok := selectPresentQueueFamily(d.queueFamilies, d.qFamily, canPresent, d.hasCreatedQueue)
	if surfaceErr != nil {
		return surfaceErr
	}
	if !ok {
		return fmt.Errorf("vulkan: no queue family supports present on surface")
	}
	s.presentQFamily = presentIdx
	if q := d.createdQueues[presentIdx]; q != 0 {
		s.presentQueue = q
	} else {
		s.presentQueue = d.queue
	}
	fmts, res := vkEnum[vkSurfaceFormatKHR](d.ip.getPhysicalDeviceSurfaceFormats, 4, d.pd, uintptr(s.surface))
	if res < 0 || len(fmts) == 0 {
		return fmt.Errorf("vulkan: surface format probe failed (res=%d)", res)
	}
	chosen := fmts[0]
	for _, f := range fmts {
		if f.ColorSpace == vkColorSpaceSRGBNonlinearKHR && f.Format == vkFormatB8G8R8A8Unorm {
			chosen = f
			break
		}
		if f.ColorSpace == vkColorSpaceSRGBNonlinearKHR && f.Format == vkFormatR8G8B8A8Unorm {
			chosen = f
		}
	}
	modes, _ := vkEnum[uint32](d.ip.getPhysicalDeviceSurfaceModes, 4, d.pd, uintptr(s.surface))
	var mask uint8
	fb := uint32(vkPresentModeFIFOKHR)
	if len(modes) > 0 {
		fb = modes[0]
		for _, m := range modes {
			if m <= vkPresentModeFIFOKHR {
				mask |= 1 << m
			}
		}
	}
	s.chosenFormat, s.supportedModes, s.fallbackMode, s.surfaceProbed = chosen, mask, fb, true
	var caps vkSurfaceCapabilitiesKHR
	if vkCall3(d.ip.getPhysicalDeviceSurfaceCaps, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&caps))) == vkSuccess {
		u := caps.SupportedUsageFlags
		s.canSample = u&vkImageUsageSampledBit != 0
		s.canTransferSrc = u&vkImageUsageTransferSrcBit != 0
		s.canInputAttachment = d.hasLazilyAllocated && d.hasLocalRead && u&vkImageUsageInputAttachmentBit != 0
	}
	return nil
}

func resolveSwapchainExtent(caps vkSurfaceCapabilitiesKHR, width, height uint32) (vkExtent2D, bool) {
	if caps.MaxImageExtent.Width == 0 || caps.MaxImageExtent.Height == 0 {
		return vkExtent2D{}, false
	}
	if caps.CurrentExtent.Width != ^uint32(0) {
		return caps.CurrentExtent, caps.CurrentExtent.Width > 0 && caps.CurrentExtent.Height > 0
	}
	ext := vkExtent2D{max(min(max(width, 1), caps.MaxImageExtent.Width), caps.MinImageExtent.Width), max(min(max(height, 1), caps.MaxImageExtent.Height), caps.MinImageExtent.Height)}
	return ext, ext.Width > 0 && ext.Height > 0
}

func (s *vkSwapchainState) initOrRebuild(d *Device, width, height uint32, opaque, paced bool, retireVal uint64) error {
	if s.surface == 0 || !d.hasSwapchain || d.dp.createSwapchainKHR == 0 {
		return fmt.Errorf("vulkan: swapchain unavailable")
	}
	if err := s.probeSurface(d); err != nil {
		return err
	}
	var caps vkSurfaceCapabilitiesKHR
	if res := vkCall3(d.ip.getPhysicalDeviceSurfaceCaps, d.pd, uintptr(s.surface), uintptr(unsafe.Pointer(&caps))); res != vkSuccess {
		if res == vkErrorSurfaceLostKHR {
			s.surfaceLost = true
		}
		return d.vkErr("vkGetPhysicalDeviceSurfaceCapabilitiesKHR", res)
	}
	ext, ok := resolveSwapchainExtent(caps, width, height)
	if !ok {
		// Minimized / 0x0 surface: skip recreation without retiring/zeroing the existing swapchain.
		return nil
	}
	chosen, pm := s.chosenFormat, selectPresentMode(s.supportedModes, s.fallbackMode, os.Getenv("ETCH_UNCAPPED") == "1", paced)
	minImg := max(caps.MinImageCount, maxInFlight)
	if caps.MaxImageCount > 0 {
		minImg = min(minImg, caps.MaxImageCount)
	}
	// Only request INPUT_ATTACHMENT when TBDR local_read is actually enabled; on IMR GPUs
	// (e.g. AMD RADV) setting INPUT_ATTACHMENT on the main color target disables DCC compression.
	wantUsage := uint32(vkImageUsageSampledBit | vkImageUsageTransferSrcBit | vkImageUsageTransferDstBit)
	if d.hasLazilyAllocated && d.hasLocalRead {
		wantUsage |= vkImageUsageInputAttachmentBit
	}
	usage := uint32(vkImageUsageColorAttachmentBit) | (caps.SupportedUsageFlags & wantUsage)
	compAlpha := uint32(vkCompositeAlphaOpaqueBitKHR)
	if (!opaque || caps.SupportedCompositeAlpha&vkCompositeAlphaOpaqueBitKHR == 0) && caps.SupportedCompositeAlpha&vkCompositeAlphaPreMultipliedBitKHR != 0 {
		compAlpha = vkCompositeAlphaPreMultipliedBitKHR
	} else if caps.SupportedCompositeAlpha&vkCompositeAlphaOpaqueBitKHR == 0 && caps.SupportedCompositeAlpha&vkCompositeAlphaInheritBitKHR != 0 {
		compAlpha = vkCompositeAlphaInheritBitKHR
	}
	oldSC, oldViews, oldSems := s.swapchain, append([]vkImageView(nil), s.views...), append([]vkSemaphore(nil), s.renderDoneSems...)
	s.views, s.renderDoneSems = s.views[:0], s.renderDoneSems[:0]
	var scFlags uint32
	deferred := d.hasSwapchainMaint1
	if deferred {
		scFlags = vkSwapchainCreateDeferredMemoryAllocationBitEXT
	}
	sharingMode := uint32(vkSharingModeExclusive)
	var qFams [2]uint32
	var qFamCount uint32
	var qFamPtr uint64
	if s.presentQFamily != d.qFamily {
		sharingMode = vkSharingModeConcurrent
		qFams = [2]uint32{d.qFamily, s.presentQFamily}
		qFamCount = 2
		qFamPtr = uint64(uintptr(unsafe.Pointer(&qFams[0])))
	}
	sci := vkSwapchainCreateInfoKHR{vkStructureTypeSwapchainCreateInfoKHR, 0, uint64(scFlags), s.surface, u64(minImg, chosen.Format), u64(chosen.ColorSpace, ext.Width), u64(ext.Height, 1), u64(usage, sharingMode), uint64(qFamCount), qFamPtr, u64(caps.CurrentTransform, compAlpha), u64(pm, vkTrue), oldSC}
	var newSC vkSwapchainKHR
	res := vkCall4(d.dp.createSwapchainKHR, d.dev, uintptr(unsafe.Pointer(&sci)), 0, uintptr(unsafe.Pointer(&newSC)))
	runtime.KeepAlive(&qFams)
	if oldSC != 0 {
		// Defer destruction of oldSwapchain + views + semaphores until retireVal completes on timelineSem,
		// avoiding synchronous vkDeviceWaitIdle() stalls on every resize event.
		s.retired = append(s.retired, retiredSwapchain{
			swapchain: oldSC,
			views:     oldViews,
			sems:      oldSems,
			retireVal: retireVal,
		})
		if len(s.retired) >= maxRetiredSwapchains || res != vkSuccess || newSC == 0 {
			s.reclaimRetired(d, 0, true)
		}
	}
	if res != vkSuccess || newSC == 0 {
		s.swapchain = 0
		if res == vkErrorSurfaceLostKHR {
			s.surfaceLost = true
		}
		return d.vkErr("vkCreateSwapchainKHR", res)
	}
	s.surfaceLost = false
	s.swapchain, s.format, s.colorSpace, s.presentMode, s.width, s.height = newSC, chosen.Format, chosen.ColorSpace, pm, ext.Width, ext.Height
	s.canSample, s.canTransferSrc, s.canInputAttachment, s.deferredAlloc = usage&vkImageUsageSampledBit != 0, usage&vkImageUsageTransferSrcBit != 0, usage&vkImageUsageInputAttachmentBit != 0, deferred
	s.gen++
	imgs, res := vkEnum[vkImage](d.dp.getSwapchainImagesKHR, 4, d.dev, uintptr(newSC))
	if res < 0 || len(imgs) == 0 {
		return d.vkErr("vkGetSwapchainImagesKHR", res)
	}
	s.images, s.views, s.layouts, s.lastFrames, s.renderDoneSems = imgs, make([]vkImageView, len(imgs)), make([]uint32, len(imgs)), make([]uint64, len(imgs)), make([]vkSemaphore, len(imgs))
	sCI := vkSemaphoreCreateInfo{vkStructureTypeSemaphoreCreateInfo}
	for i, img := range s.images {
		if !deferred {
			var ok bool
			if s.views[i], ok = d.newImageView(img, chosen.Format, vkImageAspectColorBit); !ok {
				return fmt.Errorf("vulkan: vkCreateImageView(swapchain) failed")
			}
		}
		if err := d.vkErr("vkCreateSemaphore(renderDone)", vkCall4(d.dp.createSemaphore, d.dev, uintptr(unsafe.Pointer(&sCI)), 0, uintptr(unsafe.Pointer(&s.renderDoneSems[i])))); err != nil {
			return err
		}
	}
	return nil
}

// ensureImageView lazily creates the swapchain image view after vkAcquireNextImageKHR
// has bound memory for imgIdx (required by VK_SWAPCHAIN_CREATE_DEFERRED_MEMORY_ALLOCATION_BIT_EXT).
func (s *vkSwapchainState) ensureImageView(d *Device, imgIdx uint32) (vkImageView, error) {
	if int(imgIdx) >= len(s.views) || int(imgIdx) >= len(s.images) {
		return 0, fmt.Errorf("vulkan: swapchain image index %d out of range", imgIdx)
	}
	if s.views[imgIdx] != 0 {
		return s.views[imgIdx], nil
	}
	v, ok := d.newImageView(s.images[imgIdx], s.format, vkImageAspectColorBit)
	if !ok {
		return 0, fmt.Errorf("vulkan: vkCreateImageView(swapchain[%d]) failed", imgIdx)
	}
	s.views[imgIdx] = v
	return v, nil
}
