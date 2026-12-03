//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/gfx/gpu"
)

var (
	loaderOnce sync.Once
	loaderErr  error
	vulkanLib  uintptr

	vkGetInstanceProcAddr func(instance vkInstance, name *byte) uintptr
	vkGetDeviceProcAddr   func(device vkDevice, name *byte) uintptr

	fnEnumerateInstanceVersion        uintptr
	fnEnumerateInstanceExtensionProps uintptr
	fnEnumerateInstanceLayerProps     uintptr
	fnCreateInstance                  uintptr
)

func loadVulkanLoader() error {
	loaderOnce.Do(func() {
		var candidates []string
		if envLib := os.Getenv("VULKAN_LIB"); envLib != "" {
			candidates = append(candidates, envLib)
		}
		if sdk := os.Getenv("VULKAN_SDK"); sdk != "" {
			if runtime.GOOS == "darwin" {
				candidates = append(candidates, filepath.Join(sdk, "lib", "libvulkan.1.dylib"))
			} else {
				candidates = append(candidates, filepath.Join(sdk, "lib", "libvulkan.so.1"))
			}
		}
		switch runtime.GOOS {
		case "darwin":
			candidates = append(candidates,
				"libvulkan.1.dylib",
				"libvulkan.dylib",
				"libMoltenVK.dylib",
				"/opt/homebrew/lib/libvulkan.1.dylib",
				"/usr/local/lib/libvulkan.1.dylib",
			)
		default:
			candidates = append(candidates,
				"libvulkan.so.1",
				"libvulkan.so",
			)
		}

		var lastErr error
		for _, path := range candidates {
			lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
			if err == nil {
				vulkanLib = lib
				break
			}
			lastErr = err
		}
		if vulkanLib == 0 {
			loaderErr = fmt.Errorf("vulkan: dlopen failed: %v", lastErr)
			return
		}

		if sym, err := purego.Dlsym(vulkanLib, "vkGetInstanceProcAddr"); err == nil && sym != 0 {
			purego.RegisterLibFunc(&vkGetInstanceProcAddr, vulkanLib, "vkGetInstanceProcAddr")
		} else {
			loaderErr = fmt.Errorf("vulkan: missing vkGetInstanceProcAddr: %v", err)
			return
		}
		if sym, err := purego.Dlsym(vulkanLib, "vkGetDeviceProcAddr"); err == nil && sym != 0 {
			purego.RegisterLibFunc(&vkGetDeviceProcAddr, vulkanLib, "vkGetDeviceProcAddr")
		}

		fnEnumerateInstanceVersion = instanceProc(0, "vkEnumerateInstanceVersion\x00")
		fnEnumerateInstanceExtensionProps = instanceProc(0, "vkEnumerateInstanceExtensionProperties\x00")
		fnEnumerateInstanceLayerProps = instanceProc(0, "vkEnumerateInstanceLayerProperties\x00")
		fnCreateInstance = instanceProc(0, "vkCreateInstance\x00")
		if fnCreateInstance == 0 {
			loaderErr = fmt.Errorf("vulkan: vkCreateInstance unavailable")
			return
		}
	})
	return loaderErr
}

func instanceProc(inst vkInstance, name string) uintptr {
	if vkGetInstanceProcAddr == nil {
		return 0
	}
	b := cstr(name)
	return vkGetInstanceProcAddr(inst, &b[0])
}

func deviceProc(dev vkDevice, inst vkInstance, name string) uintptr {
	if vkGetDeviceProcAddr != nil && dev != 0 {
		b := cstr(name)
		if p := vkGetDeviceProcAddr(dev, &b[0]); p != 0 {
			return p
		}
	}
	return instanceProc(inst, name)
}

func cstr(s string) []byte {
	if strings.HasSuffix(s, "\x00") {
		b := make([]byte, len(s))
		copy(b, s)
		return b
	}
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

func goString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

func goStringPtr(p *byte) string {
	if p == nil {
		return ""
	}
	const maxLen = 1024
	s := unsafe.Slice(p, maxLen)
	return goString(s)
}

// callScratch holds preallocated argument storage inside a Device, Renderer,
// or upload store so hot-path Vulkan dispatch performs zero Go heap
// allocations even under purego.SyscallN's //go:uintptrescapes semantics.
type callScratch struct {
	args [12]uintptr
}

func (c *callScratch) call1NoPtr(fn, a0 uintptr) vkResult {
	c.args[0] = a0
	r, _, _ := purego.SyscallN(fn, c.args[:1]...)
	return vkResult(int32(r))
}

func (c *callScratch) call2NoPtr(fn, a0, a1 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	r, _, _ := purego.SyscallN(fn, c.args[:2]...)
	return vkResult(int32(r))
}

func (c *callScratch) call3NoPtr(fn, a0, a1, a2 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	r, _, _ := purego.SyscallN(fn, c.args[:3]...)
	return vkResult(int32(r))
}

func (c *callScratch) call4NoPtr(fn, a0, a1, a2, a3 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	c.args[3] = a3
	r, _, _ := purego.SyscallN(fn, c.args[:4]...)
	return vkResult(int32(r))
}

func (c *callScratch) call5NoPtr(fn, a0, a1, a2, a3, a4 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	c.args[3] = a3
	c.args[4] = a4
	r, _, _ := purego.SyscallN(fn, c.args[:5]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call1(fn, a0 uintptr) vkResult {
	c.args[0] = a0
	r, _, _ := purego.SyscallN(fn, c.args[:1]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call2(fn, a0, a1 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	r, _, _ := purego.SyscallN(fn, c.args[:2]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call3(fn, a0, a1, a2 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	r, _, _ := purego.SyscallN(fn, c.args[:3]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call4(fn, a0, a1, a2, a3 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	c.args[3] = a3
	r, _, _ := purego.SyscallN(fn, c.args[:4]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call5(fn, a0, a1, a2, a3, a4 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	c.args[3] = a3
	c.args[4] = a4
	r, _, _ := purego.SyscallN(fn, c.args[:5]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call6(fn, a0, a1, a2, a3, a4, a5 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	c.args[3] = a3
	c.args[4] = a4
	c.args[5] = a5
	r, _, _ := purego.SyscallN(fn, c.args[:6]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call7(fn, a0, a1, a2, a3, a4, a5, a6 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	c.args[3] = a3
	c.args[4] = a4
	c.args[5] = a5
	c.args[6] = a6
	r, _, _ := purego.SyscallN(fn, c.args[:7]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call8(fn, a0, a1, a2, a3, a4, a5, a6, a7 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	c.args[3] = a3
	c.args[4] = a4
	c.args[5] = a5
	c.args[6] = a6
	c.args[7] = a7
	r, _, _ := purego.SyscallN(fn, c.args[:8]...)
	return vkResult(int32(r))
}

//go:uintptrescapes
func (c *callScratch) call10(fn, a0, a1, a2, a3, a4, a5, a6, a7, a8, a9 uintptr) vkResult {
	c.args[0] = a0
	c.args[1] = a1
	c.args[2] = a2
	c.args[3] = a3
	c.args[4] = a4
	c.args[5] = a5
	c.args[6] = a6
	c.args[7] = a7
	c.args[8] = a8
	c.args[9] = a9
	r, _, _ := purego.SyscallN(fn, c.args[:10]...)
	return vkResult(int32(r))
}

func vkErr(op string, res vkResult) error {
	if res >= 0 {
		return nil
	}
	if res == vkErrorDeviceLost {
		return fmt.Errorf("vulkan: %s failed (VkResult=%d): %w", op, res, gpu.ErrDeviceLost)
	}
	return fmt.Errorf("vulkan: %s failed (VkResult=%d)", op, res)
}

// instanceProcs holds per-VkInstance function pointers resolved once at init.
type instanceProcs struct {
	destroyInstance                 uintptr
	enumeratePhysicalDevices        uintptr
	getPhysicalDeviceProperties     uintptr
	getPhysicalDeviceFeatures       uintptr
	getPhysicalDeviceFeatures2      uintptr
	getPhysicalDeviceFormatProps    uintptr
	getPhysicalDeviceMemProperties  uintptr
	getPhysicalDeviceQueueFamilies  uintptr
	enumerateDeviceExtensionProps   uintptr
	createDevice                    uintptr
	createDebugUtilsMessengerEXT    uintptr
	destroyDebugUtilsMessengerEXT   uintptr
	destroySurfaceKHR               uintptr
	getPhysicalDeviceSurfaceSupport uintptr
	getPhysicalDeviceSurfaceCaps    uintptr
	getPhysicalDeviceSurfaceFormats uintptr
	getPhysicalDeviceSurfaceModes   uintptr
	createXlibSurfaceKHR            uintptr
	createWaylandSurfaceKHR         uintptr
	createMetalSurfaceEXT           uintptr
}

func resolveInstanceProcs(inst vkInstance) instanceProcs {
	p := func(name string) uintptr { return instanceProc(inst, name) }
	getFeatures2 := p("vkGetPhysicalDeviceFeatures2\x00")
	if getFeatures2 == 0 {
		getFeatures2 = p("vkGetPhysicalDeviceFeatures2KHR\x00")
	}
	return instanceProcs{
		destroyInstance:                 p("vkDestroyInstance\x00"),
		enumeratePhysicalDevices:        p("vkEnumeratePhysicalDevices\x00"),
		getPhysicalDeviceProperties:     p("vkGetPhysicalDeviceProperties\x00"),
		getPhysicalDeviceFeatures:       p("vkGetPhysicalDeviceFeatures\x00"),
		getPhysicalDeviceFeatures2:      getFeatures2,
		getPhysicalDeviceFormatProps:    p("vkGetPhysicalDeviceFormatProperties\x00"),
		getPhysicalDeviceMemProperties:  p("vkGetPhysicalDeviceMemoryProperties\x00"),
		getPhysicalDeviceQueueFamilies:  p("vkGetPhysicalDeviceQueueFamilyProperties\x00"),
		enumerateDeviceExtensionProps:   p("vkEnumerateDeviceExtensionProperties\x00"),
		createDevice:                    p("vkCreateDevice\x00"),
		createDebugUtilsMessengerEXT:    p("vkCreateDebugUtilsMessengerEXT\x00"),
		destroyDebugUtilsMessengerEXT:   p("vkDestroyDebugUtilsMessengerEXT\x00"),
		destroySurfaceKHR:               p("vkDestroySurfaceKHR\x00"),
		getPhysicalDeviceSurfaceSupport: p("vkGetPhysicalDeviceSurfaceSupportKHR\x00"),
		getPhysicalDeviceSurfaceCaps:    p("vkGetPhysicalDeviceSurfaceCapabilitiesKHR\x00"),
		getPhysicalDeviceSurfaceFormats: p("vkGetPhysicalDeviceSurfaceFormatsKHR\x00"),
		getPhysicalDeviceSurfaceModes:   p("vkGetPhysicalDeviceSurfacePresentModesKHR\x00"),
		createXlibSurfaceKHR:            p("vkCreateXlibSurfaceKHR\x00"),
		createWaylandSurfaceKHR:         p("vkCreateWaylandSurfaceKHR\x00"),
		createMetalSurfaceEXT:           p("vkCreateMetalSurfaceEXT\x00"),
	}
}

// deviceProcs holds per-VkDevice dispatch pointers resolved once via vkGetDeviceProcAddr.
type deviceProcs struct {
	destroyDevice              uintptr
	deviceWaitIdle             uintptr
	getDeviceQueue             uintptr
	queueSubmit                uintptr
	queueWaitIdle              uintptr
	createCommandPool          uintptr
	destroyCommandPool         uintptr
	resetCommandPool           uintptr
	allocateCommandBuffers     uintptr
	freeCommandBuffers         uintptr
	beginCommandBuffer         uintptr
	endCommandBuffer           uintptr
	resetCommandBuffer         uintptr
	createBuffer               uintptr
	destroyBuffer              uintptr
	getBufferMemoryReqs        uintptr
	bindBufferMemory           uintptr
	createImage                uintptr
	destroyImage               uintptr
	getImageMemoryReqs         uintptr
	bindImageMemory            uintptr
	allocateMemory             uintptr
	freeMemory                 uintptr
	mapMemory                  uintptr
	unmapMemory                uintptr
	createImageView            uintptr
	destroyImageView           uintptr
	createSampler              uintptr
	destroySampler             uintptr
	createShaderModule         uintptr
	destroyShaderModule        uintptr
	createPipelineCache        uintptr
	destroyPipelineCache       uintptr
	createDescriptorSetLayout  uintptr
	destroyDescriptorSetLayout uintptr
	createDescriptorPool       uintptr
	destroyDescriptorPool      uintptr
	allocateDescriptorSets     uintptr
	updateDescriptorSets       uintptr
	createPipelineLayout       uintptr
	destroyPipelineLayout      uintptr
	createGraphicsPipelines    uintptr
	createComputePipelines     uintptr
	destroyPipeline            uintptr
	createSemaphore            uintptr
	destroySemaphore           uintptr
	createFence                uintptr
	destroyFence               uintptr
	waitForFences              uintptr
	resetFences                uintptr
	cmdBeginRendering          uintptr
	cmdEndRendering            uintptr
	cmdBindPipeline            uintptr
	cmdSetViewport             uintptr
	cmdSetScissor              uintptr
	cmdSetStencilReference     uintptr
	cmdBindDescriptorSets      uintptr
	cmdPushConstants           uintptr
	cmdDraw                    uintptr
	cmdDrawIndirect            uintptr
	cmdDispatch                uintptr
	cmdClearAttachments        uintptr
	cmdPipelineBarrier         uintptr
	cmdCopyBufferToImage       uintptr
	cmdCopyImageToBuffer       uintptr
	cmdCopyImage               uintptr
	createSwapchainKHR         uintptr
	destroySwapchainKHR        uintptr
	getSwapchainImagesKHR      uintptr
	acquireNextImageKHR        uintptr
	queuePresentKHR            uintptr
}

func resolveDeviceProcs(dev vkDevice, inst vkInstance) deviceProcs {
	p := func(name string) uintptr { return deviceProc(dev, inst, name) }
	first := func(names ...string) uintptr {
		for _, n := range names {
			if addr := p(n); addr != 0 {
				return addr
			}
		}
		return 0
	}
	return deviceProcs{
		destroyDevice:              p("vkDestroyDevice\x00"),
		deviceWaitIdle:             p("vkDeviceWaitIdle\x00"),
		getDeviceQueue:             p("vkGetDeviceQueue\x00"),
		queueSubmit:                p("vkQueueSubmit\x00"),
		queueWaitIdle:              p("vkQueueWaitIdle\x00"),
		createCommandPool:          p("vkCreateCommandPool\x00"),
		destroyCommandPool:         p("vkDestroyCommandPool\x00"),
		resetCommandPool:           p("vkResetCommandPool\x00"),
		allocateCommandBuffers:     p("vkAllocateCommandBuffers\x00"),
		freeCommandBuffers:         p("vkFreeCommandBuffers\x00"),
		beginCommandBuffer:         p("vkBeginCommandBuffer\x00"),
		endCommandBuffer:           p("vkEndCommandBuffer\x00"),
		resetCommandBuffer:         p("vkResetCommandBuffer\x00"),
		createBuffer:               p("vkCreateBuffer\x00"),
		destroyBuffer:              p("vkDestroyBuffer\x00"),
		getBufferMemoryReqs:        p("vkGetBufferMemoryRequirements\x00"),
		bindBufferMemory:           p("vkBindBufferMemory\x00"),
		createImage:                p("vkCreateImage\x00"),
		destroyImage:               p("vkDestroyImage\x00"),
		getImageMemoryReqs:         p("vkGetImageMemoryRequirements\x00"),
		bindImageMemory:            p("vkBindImageMemory\x00"),
		allocateMemory:             p("vkAllocateMemory\x00"),
		freeMemory:                 p("vkFreeMemory\x00"),
		mapMemory:                  p("vkMapMemory\x00"),
		unmapMemory:                p("vkUnmapMemory\x00"),
		createImageView:            p("vkCreateImageView\x00"),
		destroyImageView:           p("vkDestroyImageView\x00"),
		createSampler:              p("vkCreateSampler\x00"),
		destroySampler:             p("vkDestroySampler\x00"),
		createShaderModule:         p("vkCreateShaderModule\x00"),
		destroyShaderModule:        p("vkDestroyShaderModule\x00"),
		createPipelineCache:        p("vkCreatePipelineCache\x00"),
		destroyPipelineCache:       p("vkDestroyPipelineCache\x00"),
		createDescriptorSetLayout:  p("vkCreateDescriptorSetLayout\x00"),
		destroyDescriptorSetLayout: p("vkDestroyDescriptorSetLayout\x00"),
		createDescriptorPool:       p("vkCreateDescriptorPool\x00"),
		destroyDescriptorPool:      p("vkDestroyDescriptorPool\x00"),
		allocateDescriptorSets:     p("vkAllocateDescriptorSets\x00"),
		updateDescriptorSets:       p("vkUpdateDescriptorSets\x00"),
		createPipelineLayout:       p("vkCreatePipelineLayout\x00"),
		destroyPipelineLayout:      p("vkDestroyPipelineLayout\x00"),
		createGraphicsPipelines:    p("vkCreateGraphicsPipelines\x00"),
		createComputePipelines:     p("vkCreateComputePipelines\x00"),
		destroyPipeline:            p("vkDestroyPipeline\x00"),
		createSemaphore:            p("vkCreateSemaphore\x00"),
		destroySemaphore:           p("vkDestroySemaphore\x00"),
		createFence:                p("vkCreateFence\x00"),
		destroyFence:               p("vkDestroyFence\x00"),
		waitForFences:              p("vkWaitForFences\x00"),
		resetFences:                p("vkResetFences\x00"),
		cmdBeginRendering:          first("vkCmdBeginRenderingKHR\x00", "vkCmdBeginRendering\x00"),
		cmdEndRendering:            first("vkCmdEndRenderingKHR\x00", "vkCmdEndRendering\x00"),
		cmdBindPipeline:            p("vkCmdBindPipeline\x00"),
		cmdSetViewport:             p("vkCmdSetViewport\x00"),
		cmdSetScissor:              p("vkCmdSetScissor\x00"),
		cmdSetStencilReference:     p("vkCmdSetStencilReference\x00"),
		cmdBindDescriptorSets:      p("vkCmdBindDescriptorSets\x00"),
		cmdPushConstants:           p("vkCmdPushConstants\x00"),
		cmdDraw:                    p("vkCmdDraw\x00"),
		cmdDrawIndirect:            p("vkCmdDrawIndirect\x00"),
		cmdDispatch:                p("vkCmdDispatch\x00"),
		cmdClearAttachments:        p("vkCmdClearAttachments\x00"),
		cmdPipelineBarrier:         p("vkCmdPipelineBarrier\x00"),
		cmdCopyBufferToImage:       p("vkCmdCopyBufferToImage\x00"),
		cmdCopyImageToBuffer:       p("vkCmdCopyImageToBuffer\x00"),
		cmdCopyImage:               p("vkCmdCopyImage\x00"),
		createSwapchainKHR:         p("vkCreateSwapchainKHR\x00"),
		destroySwapchainKHR:        p("vkDestroySwapchainKHR\x00"),
		getSwapchainImagesKHR:      p("vkGetSwapchainImagesKHR\x00"),
		acquireNextImageKHR:        p("vkAcquireNextImageKHR\x00"),
		queuePresentKHR:            p("vkQueuePresentKHR\x00"),
	}
}
