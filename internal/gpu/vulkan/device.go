//go:build (linux || darwin) && !android && (amd64 || arm64)

//go:generate c0

package vulkan

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
)

// DeviceOptions configures Vulkan instance and logical device creation.
type DeviceOptions struct {
	Validation bool
}

var (
	sharedMu            sync.Mutex
	sharedDevice        *Device
	debugDeviceRegistry sync.Map // uintptr(devicePtr) -> *Device
)

//c0:callback target=vkDebugMessengerCallback
type vkDebugMessengerCB func(severity vkFlags, msgType vkFlags, cbData *vkDebugUtilsMessengerCallbackDataEXT, userData uintptr) uint32

var _ vkDebugMessengerCB = vkDebugMessengerCallback

// Device owns the shared VkInstance, VkPhysicalDevice, VkDevice, graphics VkQueue,
// compiled SPIR-V VkShaderModules, descriptor layouts, samplers, and lock-free PSO cache.
type Device struct {
	inst vkInstance
	ip   instanceProcs

	pd       vkPhysicalDevice
	pdProps  vkPhysicalDeviceProperties
	memProps vkPhysicalDeviceMemoryProperties
	qFamily  uint32
	dev      vkDevice
	dp       deviceProcs
	queue    vkQueue
	queueMu  sync.Mutex

	hasWaylandWSI         bool
	hasXlibWSI            bool
	hasMetalWSI           bool
	hasSwapchain          bool
	hasIncrementalPresent bool
	hasDualSrcBlend       bool
	hasBindless           bool
	hasDynSampledIdx      bool
	hasExtMemoryFD        bool
	hasDMABuf             bool
	hasDRMModifiers       bool
	hasExtSemFD           bool
	unifiedMemory         bool
	memorylessStencil     bool
	stencilFmt            uint32
	depthStencilFmt       uint32

	debugMessenger vkDebugUtilsMessengerEXT
	validationOn   bool
	validationErrs atomic.Uint64

	samplerLinear    vkSampler
	samplerTrilinear vkSampler
	samplerNearest   vkSampler

	setLayoutSSBO        vkDescriptorSetLayout
	setLayoutSampler     vkDescriptorSetLayout
	setLayoutCustomTex   vkDescriptorSetLayout
	setLayoutBindless    vkDescriptorSetLayout
	setLayoutIndirect    vkDescriptorSetLayout
	setLayoutComputeCull vkDescriptorSetLayout
	plQuad               vkPipelineLayout
	plBindless           vkPipelineLayout
	plQuadIndexed        vkPipelineLayout
	plBindlessIndexed    vkPipelineLayout
	plComputeCull        vkPipelineLayout
	plBlur               vkPipelineLayout
	plBackdrop           vkPipelineLayout
	plPassComposite      vkPipelineLayout
	plPassBlend          vkPipelineLayout
	plImageYCbCr         vkPipelineLayout
	plCustom             vkPipelineLayout
	plCustomPass         vkPipelineLayout

	cpsCullCount   vkPipeline
	cpsCullScan    vkPipeline
	cpsCullScatter vkPipeline

	pipelineCache vkPipelineCache
	dummySSBO     vkBufferMem
	shaders       map[string]vkShaderModule

	imgPool vkImageMemPool

	// Lock-free fast-path PSO lookup: [colorFmtSlot][clipSpec][stencilMode][depthMode][psoKind].
	psoFast [3][2][3][4][psoKindCount]atomic.Uintptr
	psoMu           sync.RWMutex
	psos            map[psoKey]vkPipeline
	customPSOMu     sync.Mutex
	customPSOs      map[customPSOKey]vkPipeline
	vsCustomMod     vkShaderModule
	vsCustomPassMod vkShaderModule

	closed atomic.Bool
	lost   atomic.Bool
}

// SharedDevice returns a process-wide shared Vulkan Device initialized on demand.
func SharedDevice() (*Device, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if sharedDevice != nil && !sharedDevice.closed.Load() && !sharedDevice.lost.Load() {
		return sharedDevice, nil
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{
		Validation: os.Getenv("ETCH_VK_VALIDATION") == "1",
	})
	if err != nil {
		return nil, err
	}
	sharedDevice = dev
	return dev, nil
}

func (d *Device) invalidateOnDeviceLost() {
	if d == nil {
		return
	}
	d.lost.Store(true)
	sharedMu.Lock()
	if sharedDevice == d {
		sharedDevice = nil
	}
	sharedMu.Unlock()
}

func (d *Device) vkErr(op string, res vkResult) error {
	if res >= 0 {
		return nil
	}
	if res == vkErrorDeviceLost {
		d.invalidateOnDeviceLost()
		return fmt.Errorf("vulkan: %s failed (VkResult=%d): %w", op, res, gpu.ErrDeviceLost)
	}
	return fmt.Errorf("vulkan: %s failed (VkResult=%d)", op, res)
}

// NewDevice creates an isolated Vulkan Device with validation toggled by ETCH_VK_VALIDATION=1.
func NewDevice() (*Device, error) {
	return NewDeviceWithOptions(DeviceOptions{
		Validation: os.Getenv("ETCH_VK_VALIDATION") == "1",
	})
}

// NewDeviceWithOptions creates an isolated Vulkan Device with explicit options.
func NewDeviceWithOptions(opts DeviceOptions) (*Device, error) {
	if err := loadVulkanLoader(); err != nil {
		return nil, err
	}

	d := &Device{
		validationOn: opts.Validation,
		shaders:      make(map[string]vkShaderModule, 16),
		psos:         make(map[psoKey]vkPipeline, 32),
	}

	if err := d.initInstance(opts); err != nil {
		d.closeInternal(false)
		return nil, err
	}
	if err := d.pickPhysicalDevice(); err != nil {
		d.closeInternal(false)
		return nil, err
	}
	if err := d.createLogicalDevice(); err != nil {
		d.closeInternal(false)
		return nil, err
	}
	if err := d.initPipelineResources(); err != nil {
		d.closeInternal(false)
		return nil, err
	}
	return d, nil
}

// ValidationErrors returns the count of Vulkan validation error messages observed.
func (d *Device) ValidationErrors() uint64 {
	if d == nil {
		return 0
	}
	return d.validationErrs.Load()
}

func appendAvailableCString(avail map[string]bool, keep *[][]byte, ptrs *[]*byte, name string) bool {
	clean := strings.TrimSuffix(name, "\x00")
	if !avail[clean] {
		return false
	}
	b := cstr(clean)
	*keep = append(*keep, b)
	*ptrs = append(*ptrs, &b[0])
	return true
}

func (d *Device) initInstance(opts DeviceOptions) error {
	var extCount uint32
	if res := vkCall3(fnEnumerateInstanceExtensionProps, 0, uintptr(unsafe.Pointer(&extCount)), 0); res != vkSuccess {
		return vkErr("vkEnumerateInstanceExtensionProperties", res)
	}
	availExts := make(map[string]bool, extCount)
	if extCount > 0 {
		exts := make([]vkExtensionProperties, extCount)
		if res := vkCall3(fnEnumerateInstanceExtensionProps, 0, uintptr(unsafe.Pointer(&extCount)), uintptr(unsafe.Pointer(&exts[0]))); res != vkSuccess {
			return vkErr("vkEnumerateInstanceExtensionProperties", res)
		}
		for i := range exts {
			availExts[goString(exts[i].ExtensionName[:])] = true
		}
	}

	var availLayers map[string]bool
	if opts.Validation {
		var layerCount uint32
		_ = vkCall2(fnEnumerateInstanceLayerProps, uintptr(unsafe.Pointer(&layerCount)), 0)
		availLayers = make(map[string]bool, layerCount)
		if layerCount > 0 {
			layers := make([]vkLayerProperties, layerCount)
			if vkCall2(fnEnumerateInstanceLayerProps, uintptr(unsafe.Pointer(&layerCount)), uintptr(unsafe.Pointer(&layers[0]))) == vkSuccess {
				for i := range layers {
					availLayers[goString(layers[i].LayerName[:])] = true
				}
			}
		}
	}

	var keepC [][]byte
	var extPtrs []*byte
	addExt := func(name string) bool {
		return appendAvailableCString(availExts, &keepC, &extPtrs, name)
	}

	hasPortability := addExt(vkKHRPortabilityEnumerationExt)
	addExt(vkKHRGetPhysicalDevProps2Ext)
	hasSurface := addExt(vkKHRSurfaceExt)
	if hasSurface {
		switch runtime.GOOS {
		case "linux":
			d.hasWaylandWSI = addExt(vkKHRWaylandSurfaceExt)
			d.hasXlibWSI = addExt(vkKHRXlibSurfaceExt)
		case "darwin":
			d.hasMetalWSI = addExt(vkEXTMetalSurfaceExt)
		}
	}

	var layerPtrs []*byte
	wantDebug := false
	if opts.Validation && availLayers["VK_LAYER_KHRONOS_validation"] {
		b := cstr(vkValidationLayerName)
		keepC = append(keepC, b)
		layerPtrs = append(layerPtrs, &b[0])
		wantDebug = addExt(vkEXTDebugUtilsExt)
	}

	apiVersion := vkAPIVersion1_2
	if fnEnumerateInstanceVersion != 0 {
		var instVer uint32
		if vkCall1(fnEnumerateInstanceVersion, uintptr(unsafe.Pointer(&instVer))) == vkSuccess && instVer >= vkAPIVersion1_3 {
			apiVersion = vkAPIVersion1_3
		}
	}

	appName := cstr("etch")
	engName := cstr("etch")
	appInfo := vkApplicationInfo{
		SType:            vkStructureTypeApplicationInfo,
		PApplicationName: &appName[0],
		PEngineName:      &engName[0],
		APIVersion:       apiVersion,
	}
	ci := vkInstanceCreateInfo{
		SType:                 vkStructureTypeInstanceCreateInfo,
		PApplicationInfo:      &appInfo,
		EnabledLayerCount:     uint32(len(layerPtrs)),
		EnabledExtensionCount: uint32(len(extPtrs)),
	}
	if hasPortability {
		ci.Flags |= vkInstanceCreateEnumeratePortabilityBitKHR
	}
	if len(layerPtrs) > 0 {
		ci.PPEnabledLayerNames = &layerPtrs[0]
	}
	if len(extPtrs) > 0 {
		ci.PPEnabledExtensionNames = &extPtrs[0]
	}

	var inst vkInstance
	res := vkCall3(fnCreateInstance, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&inst)))
	runtime.KeepAlive(ci)
	runtime.KeepAlive(appInfo)
	runtime.KeepAlive(appName)
	runtime.KeepAlive(engName)
	runtime.KeepAlive(layerPtrs)
	runtime.KeepAlive(extPtrs)
	runtime.KeepAlive(keepC)
	if res != vkSuccess || inst == 0 {
		return vkErr("vkCreateInstance", res)
	}
	d.inst = inst
	d.ip = resolveInstanceProcs(inst)

	if wantDebug && d.ip.createDebugUtilsMessengerEXT != 0 {
		debugDeviceRegistry.Store(uintptr(unsafe.Pointer(d)), d)
		dci := vkDebugUtilsMessengerCreateInfoEXT{
			SType: vkStructureTypeDebugUtilsMessengerCreateInfoEXT,
			MessageSeverity: vkDebugUtilsMessageSeverityWarningBitEXT |
				vkDebugUtilsMessageSeverityErrorBitEXT,
			MessageType: vkDebugUtilsMessageTypeGeneralBitEXT |
				vkDebugUtilsMessageTypeValidationBitEXT |
				vkDebugUtilsMessageTypePerformanceBitEXT,
			PfnUserCallback: vkDebugMessengerCBAddr(),
			PUserData:       uintptr(unsafe.Pointer(d)),
		}
		var messenger vkDebugUtilsMessengerEXT
		_ = vkCall4(d.ip.createDebugUtilsMessengerEXT, inst, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&messenger)))
		d.debugMessenger = messenger
	}
	return nil
}

func vkDebugMessengerCallback(severity vkFlags, _ vkFlags, cbData *vkDebugUtilsMessengerCallbackDataEXT, userData uintptr) uint32 {
	if devAny, ok := debugDeviceRegistry.Load(userData); ok {
		dev := devAny.(*Device)
		if severity&vkDebugUtilsMessageSeverityErrorBitEXT != 0 {
			dev.validationErrs.Add(1)
		}
	}
	if cbData != nil && severity&vkDebugUtilsMessageSeverityErrorBitEXT != 0 {
		log.Printf("vulkan validation error: %s", goStringPtr(cbData.PMessage))
	}
	return vkFalse
}

func (d *Device) pickPhysicalDevice() error {
	var count uint32
	if res := vkCall3(d.ip.enumeratePhysicalDevices, d.inst, uintptr(unsafe.Pointer(&count)), 0); res != vkSuccess || count == 0 {
		return fmt.Errorf("vulkan: no physical devices found (res=%d)", res)
	}
	pds := make([]vkPhysicalDevice, count)
	if res := vkCall3(d.ip.enumeratePhysicalDevices, d.inst, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&pds[0]))); res != vkSuccess {
		return vkErr("vkEnumeratePhysicalDevices", res)
	}

	var bestPD vkPhysicalDevice
	var bestProps vkPhysicalDeviceProperties
	var bestQF uint32
	bestScore := -1

	for _, pd := range pds {
		var props vkPhysicalDeviceProperties
		vkCall2(d.ip.getPhysicalDeviceProperties, pd, uintptr(unsafe.Pointer(&props)))

		var qCount uint32
		vkCall3(d.ip.getPhysicalDeviceQueueFamilies, pd, uintptr(unsafe.Pointer(&qCount)), 0)
		if qCount == 0 {
			continue
		}
		qfs := make([]vkQueueFamilyProperties, qCount)
		vkCall3(d.ip.getPhysicalDeviceQueueFamilies, pd, uintptr(unsafe.Pointer(&qCount)), uintptr(unsafe.Pointer(&qfs[0])))

		qfIdx := -1
		for i, qf := range qfs {
			if qf.QueueFlags&vkQueueGraphicsBit != 0 && qf.QueueCount > 0 {
				qfIdx = i
				break
			}
		}
		if qfIdx < 0 {
			continue
		}

		score := 10
		switch props.DeviceType {
		case 2: // DISCRETE_GPU
			score = 100
		case 1: // INTEGRATED_GPU (including Apple Silicon UMA)
			score = 80
		case 3: // VIRTUAL_GPU
			score = 40
		}
		if score > bestScore {
			bestScore = score
			bestPD = pd
			bestProps = props
			bestQF = uint32(qfIdx)
		}
	}

	if bestPD == 0 {
		return fmt.Errorf("vulkan: no graphics-capable physical device found")
	}
	d.pd = bestPD
	d.pdProps = bestProps
	d.qFamily = bestQF
	if d.ip.getPhysicalDeviceFeatures != 0 {
		var feats vkPhysicalDeviceFeatures
		vkCall2(d.ip.getPhysicalDeviceFeatures, d.pd, uintptr(unsafe.Pointer(&feats)))
		d.hasDualSrcBlend = feats.DualSrcBlend != 0
		d.hasDynSampledIdx = feats.ShaderSampledImageArrayDynamicIndexing != 0
	}
	if d.ip.getPhysicalDeviceFeatures2 != 0 {
		descIdx := vkPhysicalDeviceDescriptorIndexingFeatures{
			SType: vkStructureTypePhysicalDeviceDescriptorIndexingFeatures,
		}
		feats2 := vkPhysicalDeviceFeatures2{
			SType: vkStructureTypePhysicalDeviceFeatures2,
			PNext: uintptr(unsafe.Pointer(&descIdx)),
		}
		vkCall2(d.ip.getPhysicalDeviceFeatures2, d.pd, uintptr(unsafe.Pointer(&feats2)))
		runtime.KeepAlive(descIdx)
		if descIdx.ShaderSampledImageArrayNonUniformIndexing != 0 &&
			descIdx.DescriptorBindingPartiallyBound != 0 &&
			descIdx.DescriptorBindingSampledImageUpdateAfterBind != 0 {
			d.hasBindless = true
		}
	}
	vkCall2(d.ip.getPhysicalDeviceMemProperties, d.pd, uintptr(unsafe.Pointer(&d.memProps)))
	hasDevHost := false
	for i := uint32(0); i < d.memProps.MemoryTypeCount; i++ {
		f := d.memProps.MemoryTypes[i].PropertyFlags
		if f&(vkMemoryPropertyDeviceLocalBit|vkMemoryPropertyHostVisibleBit) == (vkMemoryPropertyDeviceLocalBit | vkMemoryPropertyHostVisibleBit) {
			hasDevHost = true
		}
		if f&vkMemoryPropertyLazilyAllocatedBit != 0 {
			d.memorylessStencil = true
		}
	}
	d.unifiedMemory = hasDevHost && d.pdProps.DeviceType != 2
	return nil
}

func (d *Device) createLogicalDevice() error {
	var extCount uint32
	if res := vkCall4(d.ip.enumerateDeviceExtensionProps, d.pd, 0, uintptr(unsafe.Pointer(&extCount)), 0); res != vkSuccess {
		return vkErr("vkEnumerateDeviceExtensionProperties", res)
	}
	avail := make(map[string]bool, extCount)
	if extCount > 0 {
		exts := make([]vkExtensionProperties, extCount)
		if res := vkCall4(d.ip.enumerateDeviceExtensionProps, d.pd, 0, uintptr(unsafe.Pointer(&extCount)), uintptr(unsafe.Pointer(&exts[0]))); res != vkSuccess {
			return vkErr("vkEnumerateDeviceExtensionProperties", res)
		}
		for i := range exts {
			avail[goString(exts[i].ExtensionName[:])] = true
		}
	}

	var keepC [][]byte
	var extPtrs []*byte
	addDevExt := func(name string) bool {
		return appendAvailableCString(avail, &keepC, &extPtrs, name)
	}

	d.hasSwapchain = addDevExt(vkKHRSwapchainExt)
	if d.hasSwapchain {
		d.hasIncrementalPresent = addDevExt(vkKHRIncrementalPresentExt)
	}
	hasDynRender := addDevExt(vkKHRDynamicRenderingExt)
	addDevExt(vkKHRDepthStencilResolveExt)
	addDevExt(vkKHRCreateRenderPass2Ext)
	addDevExt(vkKHRPortabilitySubsetExt)
	d.hasExtMemoryFD = addDevExt(vkKHRExternalMemoryFDExt)
	d.hasDMABuf = addDevExt(vkEXTExternalMemoryDMABufExt)
	d.hasDRMModifiers = addDevExt(vkEXTImageDRMFormatModifierExt)
	d.hasExtSemFD = addDevExt(vkKHRExternalSemaphoreFDExt)
	if d.hasBindless && d.pdProps.APIVersion < vkAPIVersion1_2 {
		if !addDevExt(vkEXTDescriptorIndexingExt) {
			d.hasBindless = false
		}
	}

	if !hasDynRender && d.pdProps.APIVersion < vkAPIVersion1_3 {
		return fmt.Errorf("vulkan: device %q lacks VK_KHR_dynamic_rendering and Vulkan 1.3", goString(d.pdProps.DeviceName[:]))
	}

	prio := float32(1.0)
	qci := vkDeviceQueueCreateInfo{
		SType:            vkStructureTypeDeviceQueueCreateInfo,
		QueueFamilyIndex: d.qFamily,
		QueueCount:       1,
		PQueuePriorities: &prio,
	}
	dynFeat := vkPhysicalDeviceDynamicRenderingFeatures{
		SType:            vkStructureTypePhysicalDeviceDynamicRenderingFeatures,
		DynamicRendering: vkTrue,
	}
	var descIdxEnable vkPhysicalDeviceDescriptorIndexingFeatures
	if d.hasBindless {
		descIdxEnable = vkPhysicalDeviceDescriptorIndexingFeatures{
			SType: vkStructureTypePhysicalDeviceDescriptorIndexingFeatures,
			ShaderSampledImageArrayNonUniformIndexing:    vkTrue,
			DescriptorBindingSampledImageUpdateAfterBind: vkTrue,
			DescriptorBindingPartiallyBound:              vkTrue,
		}
		dynFeat.PNext = uintptr(unsafe.Pointer(&descIdxEnable))
	}
	dci := vkDeviceCreateInfo{
		SType:                 vkStructureTypeDeviceCreateInfo,
		PNext:                 uintptr(unsafe.Pointer(&dynFeat)),
		QueueCreateInfoCount:  1,
		PQueueCreateInfos:     &qci,
		EnabledExtensionCount: uint32(len(extPtrs)),
	}
	var enabledFeats vkPhysicalDeviceFeatures
	hasCoreFeats := false
	if d.hasDualSrcBlend {
		enabledFeats.DualSrcBlend = vkTrue
		hasCoreFeats = true
	}
	if d.hasBindless && d.hasDynSampledIdx {
		enabledFeats.ShaderSampledImageArrayDynamicIndexing = vkTrue
		hasCoreFeats = true
	}
	if hasCoreFeats {
		dci.PEnabledFeatures = uintptr(unsafe.Pointer(&enabledFeats))
	}
	if len(extPtrs) > 0 {
		dci.PPEnabledExtensionNames = &extPtrs[0]
	}

	var dev vkDevice
	res := vkCall4(d.ip.createDevice, d.pd, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&dev)))
	runtime.KeepAlive(dci)
	runtime.KeepAlive(enabledFeats)
	runtime.KeepAlive(descIdxEnable)
	runtime.KeepAlive(dynFeat)
	runtime.KeepAlive(qci)
	runtime.KeepAlive(prio)
	runtime.KeepAlive(extPtrs)
	runtime.KeepAlive(keepC)
	if res != vkSuccess || dev == 0 {
		return vkErr("vkCreateDevice", res)
	}
	d.dev = dev
	d.dp = resolveDeviceProcs(dev, d.inst)
	if d.dp.cmdBeginRendering == 0 || d.dp.cmdEndRendering == 0 {
		return fmt.Errorf("vulkan: vkCmdBeginRendering unavailable")
	}
	vkCall4(d.dp.getDeviceQueue, dev, uintptr(d.qFamily), 0, uintptr(unsafe.Pointer(&d.queue)))
	d.stencilFmt = d.pickStencilFormat()
	d.depthStencilFmt = d.pickDepthStencilFormat()
	return nil
}

func (d *Device) pickStencilFormat() uint32 {
	if d.ip.getPhysicalDeviceFormatProps != 0 {
		for _, fmt := range []uint32{vkFormatS8Uint, vkFormatD24UnormS8Uint, vkFormatD32SfloatS8Uint} {
			var fp vkFormatProperties
			vkCall3(d.ip.getPhysicalDeviceFormatProps, d.pd, uintptr(fmt), uintptr(unsafe.Pointer(&fp)))
			if fp.OptimalTilingFeatures&vkFormatFeatureDepthStencilAttachmentBit != 0 {
				return fmt
			}
		}
	}
	return vkFormatS8Uint
}

func (d *Device) pickDepthStencilFormat() uint32 {
	if d.ip.getPhysicalDeviceFormatProps != 0 {
		for _, fmt := range []uint32{vkFormatD32SfloatS8Uint, vkFormatD24UnormS8Uint} {
			var fp vkFormatProperties
			vkCall3(d.ip.getPhysicalDeviceFormatProps, d.pd, uintptr(fmt), uintptr(unsafe.Pointer(&fp)))
			if fp.OptimalTilingFeatures&vkFormatFeatureDepthStencilAttachmentBit != 0 {
				return fmt
			}
		}
	}
	return vkFormatD32SfloatS8Uint
}

// Close releases all Vulkan objects owned by Device.
func (d *Device) Close() {
	d.closeInternal(true)
}

func (d *Device) closeInternal(detachShared bool) {
	if d == nil || !d.closed.CompareAndSwap(false, true) {
		return
	}
	if detachShared {
		sharedMu.Lock()
		if sharedDevice == d {
			sharedDevice = nil
		}
		sharedMu.Unlock()
	}
	if d.dev != 0 && d.dp.deviceWaitIdle != 0 {
		d.queueMu.Lock()
		vkCall1(d.dp.deviceWaitIdle, d.dev)
		d.queueMu.Unlock()
	}

	d.psoMu.Lock()
	for _, cp := range []*vkPipeline{&d.cpsCullCount, &d.cpsCullScan, &d.cpsCullScatter} {
		if *cp != 0 {
			vkCall3(d.dp.destroyPipeline, d.dev, uintptr(*cp), 0)
			*cp = 0
		}
	}
	for _, pso := range d.psos {
		if pso != 0 {
			vkCall3(d.dp.destroyPipeline, d.dev, uintptr(pso), 0)
		}
	}
	clear(d.psos)
	for f := range d.psoFast {
		for c := range d.psoFast[f] {
			for s := range d.psoFast[f][c] {
				for dm := range d.psoFast[f][c][s] {
					for k := range d.psoFast[f][c][s][dm] {
						d.psoFast[f][c][s][dm][k].Store(0)
					}
				}
			}
		}
	}
	d.psoMu.Unlock()
	d.releaseCustomPSOs()

	for _, mod := range d.shaders {
		if mod != 0 {
			vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(mod), 0)
		}
	}
	clear(d.shaders)
	if d.pipelineCache != 0 && d.dp.destroyPipelineCache != 0 {
		vkCall3NoPtr(d.dp.destroyPipelineCache, d.dev, uintptr(d.pipelineCache), 0)
		d.pipelineCache = 0
	}

	destroyPL := func(pl *vkPipelineLayout) {
		if *pl != 0 {
			vkCall3(d.dp.destroyPipelineLayout, d.dev, uintptr(*pl), 0)
			*pl = 0
		}
	}
	destroyPL(&d.plQuad)
	destroyPL(&d.plBindless)
	destroyPL(&d.plQuadIndexed)
	destroyPL(&d.plBindlessIndexed)
	destroyPL(&d.plComputeCull)
	destroyPL(&d.plBlur)
	destroyPL(&d.plBackdrop)
	destroyPL(&d.plPassComposite)
	destroyPL(&d.plPassBlend)
	destroyPL(&d.plImageYCbCr)
	destroyPL(&d.plCustom)
	destroyPL(&d.plCustomPass)

	destroyDSL := func(dsl *vkDescriptorSetLayout) {
		if *dsl != 0 {
			vkCall3(d.dp.destroyDescriptorSetLayout, d.dev, uintptr(*dsl), 0)
			*dsl = 0
		}
	}
	destroyDSL(&d.setLayoutSSBO)
	destroyDSL(&d.setLayoutSampler)
	destroyDSL(&d.setLayoutCustomTex)
	destroyDSL(&d.setLayoutBindless)
	destroyDSL(&d.setLayoutIndirect)
	destroyDSL(&d.setLayoutComputeCull)

	if d.samplerLinear != 0 {
		vkCall3(d.dp.destroySampler, d.dev, uintptr(d.samplerLinear), 0)
		d.samplerLinear = 0
	}
	if d.samplerTrilinear != 0 {
		vkCall3(d.dp.destroySampler, d.dev, uintptr(d.samplerTrilinear), 0)
		d.samplerTrilinear = 0
	}
	if d.samplerNearest != 0 {
		vkCall3(d.dp.destroySampler, d.dev, uintptr(d.samplerNearest), 0)
		d.samplerNearest = 0
	}

	d.dummySSBO.destroy(d)
	d.imgPool.close(d)

	if d.dev != 0 && d.dp.destroyDevice != 0 {
		vkCall2(d.dp.destroyDevice, d.dev, 0)
		d.dev = 0
	}
	if d.debugMessenger != 0 && d.ip.destroyDebugUtilsMessengerEXT != 0 {
		vkCall3(d.ip.destroyDebugUtilsMessengerEXT, d.inst, uintptr(d.debugMessenger), 0)
		d.debugMessenger = 0
	}
	debugDeviceRegistry.Delete(uintptr(unsafe.Pointer(d)))
	if d.inst != 0 && d.ip.destroyInstance != 0 {
		vkCall2(d.ip.destroyInstance, d.inst, 0)
		d.inst = 0
	}
}

func (d *Device) findMemoryType(typeBits, requiredProps, preferredProps uint32) (idx uint32, props uint32, ok bool) {
	// Prefer memory matching both required and preferred properties (e.g. UMA DEVICE_LOCAL|HOST_VISIBLE|HOST_COHERENT).
	wantAll := requiredProps | preferredProps
	if preferredProps != 0 {
		for i := uint32(0); i < d.memProps.MemoryTypeCount; i++ {
			if (typeBits & (1 << i)) == 0 {
				continue
			}
			p := d.memProps.MemoryTypes[i].PropertyFlags
			if (p & wantAll) == wantAll {
				return i, p, true
			}
		}
	}
	for i := uint32(0); i < d.memProps.MemoryTypeCount; i++ {
		if (typeBits & (1 << i)) == 0 {
			continue
		}
		p := d.memProps.MemoryTypes[i].PropertyFlags
		if (p & requiredProps) == requiredProps {
			return i, p, true
		}
	}
	return 0, 0, false
}

// VkInstance returns the underlying VkInstance handle for native interop.
func (d *Device) VkInstance() uintptr {
	if d == nil {
		return 0
	}
	return uintptr(d.inst)
}

// VkPhysicalDevice returns the underlying VkPhysicalDevice handle for native interop.
func (d *Device) VkPhysicalDevice() uintptr {
	if d == nil {
		return 0
	}
	return uintptr(d.pd)
}

// VkDevice returns the underlying VkDevice handle for native interop.
func (d *Device) VkDevice() uintptr {
	if d == nil {
		return 0
	}
	return uintptr(d.dev)
}

// VkQueue returns the graphics/present VkQueue handle for native interop.
func (d *Device) VkQueue() uintptr {
	if d == nil {
		return 0
	}
	return uintptr(d.queue)
}

// QueueFamilyIndex returns the graphics/present queue family index.
func (d *Device) QueueFamilyIndex() uint32 {
	if d == nil {
		return 0
	}
	return d.qFamily
}

// LockQueue acquires the device queue mutex for external VkQueue submissions.
func (d *Device) LockQueue() {
	if d != nil {
		d.queueMu.Lock()
	}
}

// UnlockQueue releases the device queue mutex after external VkQueue submissions.
func (d *Device) UnlockQueue() {
	if d != nil {
		d.queueMu.Unlock()
	}
}

// SupportsDMABuf reports whether external memory FD + DMA-BUF extensions are enabled.
func (d *Device) SupportsDMABuf() bool {
	return d != nil && d.hasExtMemoryFD && d.hasDMABuf
}
