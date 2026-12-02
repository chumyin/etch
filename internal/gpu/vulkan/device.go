//go:build (linux || darwin) && !android && (amd64 || arm64)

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

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type psoKind uint8

const (
	psoSDF psoKind = iota
	psoSDFRich
	psoGlyphMask
	psoGlyphColor
	psoGlyphSubpixel
	psoImage
	psoClipMask
	psoBlurDown
	psoBlurUp
	psoBackdropComposite
	psoPassComposite
	psoPassBlend
	psoStencilWrite
	psoStencilWriteSDF
	psoImageA8
)

const (
	psoKindCount = 15

	stencilModeNone      = 0 // no stencil attachment in pass
	stencilModeDisabled  = 1 // stencil attachment present, stencil test disabled
	stencilModeTestEqual = 2 // stencil attachment present, compare EQUAL
)

type psoKey struct {
	kind        psoKind
	colorFmt    uint32
	stencilMode uint8
}

// DeviceOptions configures Vulkan instance and logical device creation.
type DeviceOptions struct {
	Validation bool
}

var (
	sharedMu     sync.Mutex
	sharedDevice *Device

	cbDebugMessengerOnce sync.Once
	cbDebugMessengerPtr  uintptr
	debugDeviceRegistry  sync.Map // uintptr(devicePtr) -> *Device
)

// Device owns the shared VkInstance, VkPhysicalDevice, VkDevice, graphics VkQueue,
// compiled SPIR-V VkShaderModules, descriptor layouts, samplers, and lock-free PSO cache.
type Device struct {
	cs callScratch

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
	unifiedMemory         bool
	memorylessStencil     bool
	stencilFmt            uint32

	debugMessenger vkDebugUtilsMessengerEXT
	validationOn   bool
	validationErrs atomic.Uint64

	samplerLinear    vkSampler
	samplerTrilinear vkSampler
	samplerNearest   vkSampler

	setLayoutSSBO    vkDescriptorSetLayout
	setLayoutSampler vkDescriptorSetLayout
	plQuad           vkPipelineLayout
	plBlur           vkPipelineLayout
	plBackdrop       vkPipelineLayout
	plPassComposite  vkPipelineLayout
	plPassBlend      vkPipelineLayout

	pipelineCache vkPipelineCache
	shaders       map[string]vkShaderModule

	imgPool vkImageMemPool

	// Lock-free fast-path PSO lookup: [colorFmtSlot][stencilMode][psoKind].
	psoFast [3][3][psoKindCount]atomic.Uintptr
	psoMu   sync.RWMutex
	psos    map[psoKey]vkPipeline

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

func (d *Device) initInstance(opts DeviceOptions) error {
	var cs callScratch
	var extCount uint32
	if res := cs.call3(fnEnumerateInstanceExtensionProps, 0, uintptr(unsafe.Pointer(&extCount)), 0); res != vkSuccess {
		return vkErr("vkEnumerateInstanceExtensionProperties", res)
	}
	availExts := make(map[string]bool, extCount)
	if extCount > 0 {
		exts := make([]vkExtensionProperties, extCount)
		if res := cs.call3(fnEnumerateInstanceExtensionProps, 0, uintptr(unsafe.Pointer(&extCount)), uintptr(unsafe.Pointer(&exts[0]))); res != vkSuccess {
			return vkErr("vkEnumerateInstanceExtensionProperties", res)
		}
		for i := range exts {
			availExts[goString(exts[i].ExtensionName[:])] = true
		}
	}

	var layerCount uint32
	_ = cs.call2(fnEnumerateInstanceLayerProps, uintptr(unsafe.Pointer(&layerCount)), 0)
	availLayers := make(map[string]bool, layerCount)
	if layerCount > 0 {
		layers := make([]vkLayerProperties, layerCount)
		if cs.call2(fnEnumerateInstanceLayerProps, uintptr(unsafe.Pointer(&layerCount)), uintptr(unsafe.Pointer(&layers[0]))) == vkSuccess {
			for i := range layers {
				availLayers[goString(layers[i].LayerName[:])] = true
			}
		}
	}

	var keepC [][]byte
	var extPtrs []*byte
	addExt := func(name string) bool {
		clean := strings.TrimSuffix(name, "\x00")
		if !availExts[clean] {
			return false
		}
		b := cstr(clean)
		keepC = append(keepC, b)
		extPtrs = append(extPtrs, &b[0])
		return true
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
		if cs.call1(fnEnumerateInstanceVersion, uintptr(unsafe.Pointer(&instVer))) == vkSuccess && instVer >= vkAPIVersion1_3 {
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
	res := cs.call3(fnCreateInstance, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&inst)))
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
		cbDebugMessengerOnce.Do(func() {
			cbDebugMessengerPtr = purego.NewCallback(vkDebugMessengerCallback)
		})
		debugDeviceRegistry.Store(uintptr(unsafe.Pointer(d)), d)
		dci := vkDebugUtilsMessengerCreateInfoEXT{
			SType: vkStructureTypeDebugUtilsMessengerCreateInfoEXT,
			MessageSeverity: vkDebugUtilsMessageSeverityWarningBitEXT |
				vkDebugUtilsMessageSeverityErrorBitEXT,
			MessageType: vkDebugUtilsMessageTypeGeneralBitEXT |
				vkDebugUtilsMessageTypeValidationBitEXT |
				vkDebugUtilsMessageTypePerformanceBitEXT,
			PfnUserCallback: cbDebugMessengerPtr,
			PUserData:       uintptr(unsafe.Pointer(d)),
		}
		var messenger vkDebugUtilsMessengerEXT
		_ = cs.call4(d.ip.createDebugUtilsMessengerEXT, inst, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&messenger)))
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
	var cs callScratch
	var count uint32
	if res := cs.call3(d.ip.enumeratePhysicalDevices, d.inst, uintptr(unsafe.Pointer(&count)), 0); res != vkSuccess || count == 0 {
		return fmt.Errorf("vulkan: no physical devices found (res=%d)", res)
	}
	pds := make([]vkPhysicalDevice, count)
	if res := cs.call3(d.ip.enumeratePhysicalDevices, d.inst, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&pds[0]))); res != vkSuccess {
		return vkErr("vkEnumeratePhysicalDevices", res)
	}

	var bestPD vkPhysicalDevice
	var bestProps vkPhysicalDeviceProperties
	var bestQF uint32
	bestScore := -1

	for _, pd := range pds {
		var props vkPhysicalDeviceProperties
		cs.call2(d.ip.getPhysicalDeviceProperties, pd, uintptr(unsafe.Pointer(&props)))

		var qCount uint32
		cs.call3(d.ip.getPhysicalDeviceQueueFamilies, pd, uintptr(unsafe.Pointer(&qCount)), 0)
		if qCount == 0 {
			continue
		}
		qfs := make([]vkQueueFamilyProperties, qCount)
		cs.call3(d.ip.getPhysicalDeviceQueueFamilies, pd, uintptr(unsafe.Pointer(&qCount)), uintptr(unsafe.Pointer(&qfs[0])))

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
		cs.call2(d.ip.getPhysicalDeviceFeatures, d.pd, uintptr(unsafe.Pointer(&feats)))
		d.hasDualSrcBlend = feats.DualSrcBlend != 0
	}
	cs.call2(d.ip.getPhysicalDeviceMemProperties, d.pd, uintptr(unsafe.Pointer(&d.memProps)))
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
	var cs callScratch
	var extCount uint32
	if res := cs.call4(d.ip.enumerateDeviceExtensionProps, d.pd, 0, uintptr(unsafe.Pointer(&extCount)), 0); res != vkSuccess {
		return vkErr("vkEnumerateDeviceExtensionProperties", res)
	}
	avail := make(map[string]bool, extCount)
	if extCount > 0 {
		exts := make([]vkExtensionProperties, extCount)
		if res := cs.call4(d.ip.enumerateDeviceExtensionProps, d.pd, 0, uintptr(unsafe.Pointer(&extCount)), uintptr(unsafe.Pointer(&exts[0]))); res != vkSuccess {
			return vkErr("vkEnumerateDeviceExtensionProperties", res)
		}
		for i := range exts {
			avail[goString(exts[i].ExtensionName[:])] = true
		}
	}

	var keepC [][]byte
	var extPtrs []*byte
	addDevExt := func(name string) bool {
		clean := strings.TrimSuffix(name, "\x00")
		if !avail[clean] {
			return false
		}
		b := cstr(clean)
		keepC = append(keepC, b)
		extPtrs = append(extPtrs, &b[0])
		return true
	}

	d.hasSwapchain = addDevExt(vkKHRSwapchainExt)
	if d.hasSwapchain {
		d.hasIncrementalPresent = addDevExt(vkKHRIncrementalPresentExt)
	}
	hasDynRender := addDevExt(vkKHRDynamicRenderingExt)
	addDevExt(vkKHRDepthStencilResolveExt)
	addDevExt(vkKHRCreateRenderPass2Ext)
	addDevExt(vkKHRPortabilitySubsetExt)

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
	dci := vkDeviceCreateInfo{
		SType:                 vkStructureTypeDeviceCreateInfo,
		PNext:                 uintptr(unsafe.Pointer(&dynFeat)),
		QueueCreateInfoCount:  1,
		PQueueCreateInfos:     &qci,
		EnabledExtensionCount: uint32(len(extPtrs)),
	}
	var enabledFeats vkPhysicalDeviceFeatures
	if d.hasDualSrcBlend {
		enabledFeats.DualSrcBlend = vkTrue
		dci.PEnabledFeatures = uintptr(unsafe.Pointer(&enabledFeats))
	}
	if len(extPtrs) > 0 {
		dci.PPEnabledExtensionNames = &extPtrs[0]
	}

	var dev vkDevice
	res := d.cs.call4(d.ip.createDevice, d.pd, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&dev)))
	runtime.KeepAlive(dci)
	runtime.KeepAlive(enabledFeats)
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
	cs.call4(d.dp.getDeviceQueue, dev, uintptr(d.qFamily), 0, uintptr(unsafe.Pointer(&d.queue)))
	d.stencilFmt = d.pickStencilFormat(&cs)
	return nil
}

func (d *Device) pickStencilFormat(cs *callScratch) uint32 {
	if d.ip.getPhysicalDeviceFormatProps != 0 {
		for _, fmt := range []uint32{vkFormatS8Uint, vkFormatD24UnormS8Uint, vkFormatD32SfloatS8Uint} {
			var fp vkFormatProperties
			cs.call3(d.ip.getPhysicalDeviceFormatProps, d.pd, uintptr(fmt), uintptr(unsafe.Pointer(&fp)))
			if fp.OptimalTilingFeatures&vkFormatFeatureDepthStencilAttachmentBit != 0 {
				return fmt
			}
		}
	}
	return vkFormatS8Uint
}

func (d *Device) loadShaderModule(cs *callScratch, name string) (vkShaderModule, error) {
	spv, err := embeddedShaders.ReadFile("shaders/" + name + ".spv")
	if err != nil {
		return 0, fmt.Errorf("vulkan: missing embedded shader %q: %w", name, err)
	}
	smCI := vkShaderModuleCreateInfo{
		SType:    vkStructureTypeShaderModuleCreateInfo,
		CodeSize: uintptr(len(spv)),
		PCode:    (*uint32)(unsafe.Pointer(&spv[0])),
	}
	var mod vkShaderModule
	if res := cs.call4(d.dp.createShaderModule, d.dev, uintptr(unsafe.Pointer(&smCI)), 0, uintptr(unsafe.Pointer(&mod))); res != vkSuccess {
		return 0, vkErr("vkCreateShaderModule("+name+")", res)
	}
	return mod, nil
}

func (d *Device) initPipelineResources() error {
	var cs callScratch
	// Linear sampler.
	sciLinear := vkSamplerCreateInfo{
		SType:        vkStructureTypeSamplerCreateInfo,
		MagFilter:    vkFilterLinear,
		MinFilter:    vkFilterLinear,
		MipmapMode:   vkSamplerMipmapModeLinear,
		AddressModeU: vkSamplerAddressClampEdge,
		AddressModeV: vkSamplerAddressClampEdge,
		AddressModeW: vkSamplerAddressClampEdge,
		MaxLod:       1,
	}
	if res := cs.call4(d.dp.createSampler, d.dev, uintptr(unsafe.Pointer(&sciLinear)), 0, uintptr(unsafe.Pointer(&d.samplerLinear))); res != vkSuccess {
		return d.vkErr("vkCreateSampler(linear)", res)
	}

	// Trilinear mipmap sampler for progressive BackdropBlur LOD chains.
	sciTrilinear := sciLinear
	sciTrilinear.MaxLod = 1000
	if res := cs.call4(d.dp.createSampler, d.dev, uintptr(unsafe.Pointer(&sciTrilinear)), 0, uintptr(unsafe.Pointer(&d.samplerTrilinear))); res != vkSuccess {
		return d.vkErr("vkCreateSampler(trilinear)", res)
	}

	// Nearest-neighbor sampler for PrimFlagFilterNearest.
	sciNearest := vkSamplerCreateInfo{
		SType:        vkStructureTypeSamplerCreateInfo,
		MagFilter:    vkFilterNearest,
		MinFilter:    vkFilterNearest,
		MipmapMode:   vkSamplerMipmapModeNearest,
		AddressModeU: vkSamplerAddressClampEdge,
		AddressModeV: vkSamplerAddressClampEdge,
		AddressModeW: vkSamplerAddressClampEdge,
		MaxLod:       1,
	}
	if res := cs.call4(d.dp.createSampler, d.dev, uintptr(unsafe.Pointer(&sciNearest)), 0, uintptr(unsafe.Pointer(&d.samplerNearest))); res != vkSuccess {
		return d.vkErr("vkCreateSampler(nearest)", res)
	}

	// Descriptor set layout 0: 7 storage buffers (prims, layers, params, clips, brushes, gradStops, xforms3D).
	ssboBindings := [7]vkDescriptorSetLayoutBinding{
		{Binding: 0, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 1, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 2, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 3, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 4, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 5, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 6, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
	}
	dsl0CI := vkDescriptorSetLayoutCreateInfo{
		SType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
		BindingCount: uint32(len(ssboBindings)),
		PBindings:    &ssboBindings[0],
	}
	if res := cs.call4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dsl0CI)), 0, uintptr(unsafe.Pointer(&d.setLayoutSSBO))); res != vkSuccess {
		return d.vkErr("vkCreateDescriptorSetLayout(ssbo)", res)
	}

	// Descriptor set layout for sampled texture (set 1 on textured/backdrop quads, set 0 on blur filter).
	sampBinding := vkDescriptorSetLayoutBinding{
		Binding:         0,
		DescriptorType:  vkDescriptorTypeCombinedImageSampler,
		DescriptorCount: 1,
		StageFlags:      vkShaderStageFragmentBit,
	}
	dsl1CI := vkDescriptorSetLayoutCreateInfo{
		SType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
		BindingCount: 1,
		PBindings:    &sampBinding,
	}
	if res := cs.call4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dsl1CI)), 0, uintptr(unsafe.Pointer(&d.setLayoutSampler))); res != vkSuccess {
		return d.vkErr("vkCreateDescriptorSetLayout(sampler)", res)
	}

	framePCR := vkPushConstantRange{
		StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit,
		Offset:     0,
		Size:       48,
	}
	blurPCR := vkPushConstantRange{
		StageFlags: vkShaderStageFragmentBit,
		Offset:     0,
		Size:       112,
	}

	createPL := func(layouts []vkDescriptorSetLayout, pc *vkPushConstantRange, out *vkPipelineLayout) error {
		plCI := vkPipelineLayoutCreateInfo{
			SType:          vkStructureTypePipelineLayoutCreateInfo,
			SetLayoutCount: uint32(len(layouts)),
		}
		if len(layouts) > 0 {
			plCI.PSetLayouts = &layouts[0]
		}
		if pc != nil {
			plCI.PushConstantRangeCount = 1
			plCI.PPushConstantRanges = pc
		}
		return d.vkErr("vkCreatePipelineLayout", cs.call4(d.dp.createPipelineLayout, d.dev, uintptr(unsafe.Pointer(&plCI)), 0, uintptr(unsafe.Pointer(out))))
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutSampler, d.setLayoutSampler}, &framePCR, &d.plQuad); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSampler}, &blurPCR, &d.plBlur); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutSampler, d.setLayoutSampler}, &blurPCR, &d.plBackdrop); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSampler, d.setLayoutSampler}, &blurPCR, &d.plPassComposite); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSampler, d.setLayoutSampler, d.setLayoutSampler}, &blurPCR, &d.plPassBlend); err != nil {
		return err
	}

	if d.dp.createPipelineCache != 0 {
		pcCI := vkPipelineCacheCreateInfo{SType: vkStructureTypePipelineCacheCreateInfo}
		_ = cs.call4(d.dp.createPipelineCache, d.dev, uintptr(unsafe.Pointer(&pcCI)), 0, uintptr(unsafe.Pointer(&d.pipelineCache)))
	}

	shaderNames := []string{
		"quad.vert", "sdf.vert", "fullscreen.vert",
		"sdf.frag", "sdf_rich.frag", "glyph_mask.frag", "glyph_color.frag",
		"glyph_subpixel.frag", "glyph_subpixel_fallback.frag",
		"image.frag", "clip_mask.frag",
		"blur_downsample.frag", "blur_upsample.frag",
		"backdrop_composite.frag", "backdrop_composite_fallback.frag",
		"pass_composite.frag", "pass_blend.frag", "stencil_write.frag",
	}
	for _, name := range shaderNames {
		mod, err := d.loadShaderModule(&cs, name)
		if err != nil {
			return err
		}
		d.shaders[name] = mod
	}

	// Warm common B8G8R8A8Unorm and R8G8B8A8Unorm pipelines up front.
	for _, fm := range []uint32{vkFormatB8G8R8A8Unorm, vkFormatR8G8B8A8Unorm} {
		for _, st := range []uint8{stencilModeNone, stencilModeDisabled} {
			for _, cls := range []scene.ShaderClass{
				scene.ShaderSDF, scene.ShaderSDFRich, scene.ShaderGlyphMask, scene.ShaderGlyphColor,
				scene.ShaderGlyphSubpixel, scene.ShaderImage,
				scene.ShaderClipMask,
			} {
				if _, err := d.pipeline(psoKindForClass(cls), fm, st); err != nil {
					return err
				}
			}
		}
	}

	// Release shader modules once initial PSOs are compiled and cached.
	for _, mod := range d.shaders {
		if mod != 0 {
			cs.call3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(mod), 0)
		}
	}
	clear(d.shaders)
	return nil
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
		d.cs.call1(d.dp.deviceWaitIdle, d.dev)
		d.queueMu.Unlock()
	}

	d.psoMu.Lock()
	for _, pso := range d.psos {
		if pso != 0 {
			d.cs.call3(d.dp.destroyPipeline, d.dev, uintptr(pso), 0)
		}
	}
	clear(d.psos)
	for f := range d.psoFast {
		for s := range d.psoFast[f] {
			for k := range d.psoFast[f][s] {
				d.psoFast[f][s][k].Store(0)
			}
		}
	}
	d.psoMu.Unlock()

	for _, mod := range d.shaders {
		if mod != 0 {
			d.cs.call3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(mod), 0)
		}
	}
	clear(d.shaders)
	if d.pipelineCache != 0 && d.dp.destroyPipelineCache != 0 {
		d.cs.call3NoPtr(d.dp.destroyPipelineCache, d.dev, uintptr(d.pipelineCache), 0)
		d.pipelineCache = 0
	}

	destroyPL := func(pl *vkPipelineLayout) {
		if *pl != 0 {
			d.cs.call3(d.dp.destroyPipelineLayout, d.dev, uintptr(*pl), 0)
			*pl = 0
		}
	}
	destroyPL(&d.plQuad)
	destroyPL(&d.plBlur)
	destroyPL(&d.plBackdrop)
	destroyPL(&d.plPassComposite)
	destroyPL(&d.plPassBlend)

	destroyDSL := func(dsl *vkDescriptorSetLayout) {
		if *dsl != 0 {
			d.cs.call3(d.dp.destroyDescriptorSetLayout, d.dev, uintptr(*dsl), 0)
			*dsl = 0
		}
	}
	destroyDSL(&d.setLayoutSSBO)
	destroyDSL(&d.setLayoutSampler)

	if d.samplerLinear != 0 {
		d.cs.call3(d.dp.destroySampler, d.dev, uintptr(d.samplerLinear), 0)
		d.samplerLinear = 0
	}
	if d.samplerTrilinear != 0 {
		d.cs.call3(d.dp.destroySampler, d.dev, uintptr(d.samplerTrilinear), 0)
		d.samplerTrilinear = 0
	}
	if d.samplerNearest != 0 {
		d.cs.call3(d.dp.destroySampler, d.dev, uintptr(d.samplerNearest), 0)
		d.samplerNearest = 0
	}

	d.imgPool.close(d)

	if d.dev != 0 && d.dp.destroyDevice != 0 {
		d.cs.call2(d.dp.destroyDevice, d.dev, 0)
		d.dev = 0
	}
	if d.debugMessenger != 0 && d.ip.destroyDebugUtilsMessengerEXT != 0 {
		d.cs.call3(d.ip.destroyDebugUtilsMessengerEXT, d.inst, uintptr(d.debugMessenger), 0)
		d.debugMessenger = 0
	}
	debugDeviceRegistry.Delete(uintptr(unsafe.Pointer(d)))
	if d.inst != 0 && d.ip.destroyInstance != 0 {
		d.cs.call2(d.ip.destroyInstance, d.inst, 0)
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

func psoKindForClass(c scene.ShaderClass) psoKind {
	switch c {
	case scene.ShaderSDFRich:
		return psoSDFRich
	case scene.ShaderGlyphMask:
		return psoGlyphMask
	case scene.ShaderGlyphColor:
		return psoGlyphColor
	case scene.ShaderGlyphSubpixel:
		return psoGlyphSubpixel
	case scene.ShaderImage:
		return psoImage
	case scene.ShaderBackdropBlur:
		return psoBackdropComposite
	case scene.ShaderClipMask:
		return psoClipMask
	default:
		return psoSDF
	}
}

func fastPSOIndices(kind psoKind, colorFmt uint32, stencilMode uint8) (cfIdx, stIdx, kIdx int, ok bool) {
	if int(kind) >= psoKindCount || int(stencilMode) >= 3 {
		return 0, 0, 0, false
	}
	switch colorFmt {
	case vkFormatB8G8R8A8Unorm:
		cfIdx = 0
	case vkFormatR8G8B8A8Unorm:
		cfIdx = 1
	case vkFormatR16G16B16A16Sfloat:
		cfIdx = 2
	default:
		return 0, 0, 0, false
	}
	return cfIdx, int(stencilMode), int(kind), true
}

func (d *Device) pipelineLayoutForKind(kind psoKind) vkPipelineLayout {
	switch kind {
	case psoBlurDown, psoBlurUp:
		return d.plBlur
	case psoBackdropComposite:
		return d.plBackdrop
	case psoPassComposite:
		return d.plPassComposite
	case psoPassBlend:
		return d.plPassBlend
	default:
		return d.plQuad
	}
}

func (d *Device) psoShaderSpec(kind psoKind) (vs, fs string, blend, dualSrc bool, colorMask vkFlags) {
	switch kind {
	case psoGlyphMask:
		return "quad.vert", "glyph_mask.frag", true, false, vkColorComponentAll
	case psoGlyphColor:
		return "quad.vert", "glyph_color.frag", true, false, vkColorComponentAll
	case psoGlyphSubpixel:
		if d.hasDualSrcBlend {
			return "quad.vert", "glyph_subpixel.frag", true, true, vkColorComponentAll
		}
		return "quad.vert", "glyph_subpixel_fallback.frag", true, false, vkColorComponentAll
	case psoImage, psoImageA8:
		return "quad.vert", "image.frag", true, false, vkColorComponentAll
	case psoClipMask:
		return "quad.vert", "clip_mask.frag", true, false, vkColorComponentAll
	case psoBlurDown:
		return "fullscreen.vert", "blur_downsample.frag", false, false, vkColorComponentAll
	case psoBlurUp:
		return "fullscreen.vert", "blur_upsample.frag", false, false, vkColorComponentAll
	case psoBackdropComposite:
		if d.hasDualSrcBlend {
			return "fullscreen.vert", "backdrop_composite.frag", true, true, vkColorComponentAll
		}
		return "fullscreen.vert", "backdrop_composite_fallback.frag", true, false, vkColorComponentAll
	case psoPassComposite:
		return "fullscreen.vert", "pass_composite.frag", true, false, vkColorComponentAll
	case psoPassBlend:
		return "fullscreen.vert", "pass_blend.frag", false, false, vkColorComponentAll
	case psoStencilWrite:
		return "quad.vert", "stencil_write.frag", false, false, 0
	case psoSDF:
		return "sdf.vert", "sdf.frag", true, false, vkColorComponentAll
	case psoSDFRich:
		return "sdf.vert", "sdf_rich.frag", true, false, vkColorComponentAll
	case psoStencilWriteSDF:
		return "sdf.vert", "stencil_write.frag", false, false, 0
	default:
		return "sdf.vert", "sdf.frag", true, false, vkColorComponentAll
	}
}

func psoTopology(kind psoKind) uint32 {
	switch kind {
	case psoBlurDown, psoBlurUp, psoBackdropComposite, psoPassComposite, psoPassBlend:
		return vkPrimitiveTopologyTriangleList
	default:
		return vkPrimitiveTopologyTriangleStrip
	}
}

func (d *Device) pipelineForClass(c scene.ShaderClass, colorFmt uint32, stencilMode uint8) (vkPipeline, error) {
	return d.pipeline(psoKindForClass(c), colorFmt, stencilMode)
}

func (d *Device) pipeline(kind psoKind, colorFmt uint32, stencilMode uint8) (vkPipeline, error) {
	cfIdx, stIdx, kIdx, fastOK := fastPSOIndices(kind, colorFmt, stencilMode)
	if fastOK {
		if pso := vkPipeline(d.psoFast[cfIdx][stIdx][kIdx].Load()); pso != 0 {
			return pso, nil
		}
	}

	key := psoKey{kind: kind, colorFmt: colorFmt, stencilMode: stencilMode}
	d.psoMu.RLock()
	pso, ok := d.psos[key]
	d.psoMu.RUnlock()
	if ok {
		if fastOK {
			d.psoFast[cfIdx][stIdx][kIdx].Store(uintptr(pso))
		}
		return pso, nil
	}

	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	if pso, ok = d.psos[key]; ok {
		if fastOK {
			d.psoFast[cfIdx][stIdx][kIdx].Store(uintptr(pso))
		}
		return pso, nil
	}

	vsName, fsName, blend, dualSrc, colorMask := d.psoShaderSpec(kind)
	vsMod := d.shaders[vsName]
	var transientVS, transientFS bool
	if vsMod == 0 {
		var err error
		vsMod, err = d.loadShaderModule(&d.cs, vsName)
		if err != nil {
			return 0, err
		}
		transientVS = true
	}
	fsMod := d.shaders[fsName]
	if fsMod == 0 {
		var err error
		fsMod, err = d.loadShaderModule(&d.cs, fsName)
		if err != nil {
			if transientVS {
				d.cs.call3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(vsMod), 0)
			}
			return 0, err
		}
		transientFS = true
	}
	defer func() {
		if transientVS && vsMod != 0 {
			d.cs.call3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(vsMod), 0)
		}
		if transientFS && fsMod != 0 {
			d.cs.call3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(fsMod), 0)
		}
	}()

	entryName := cstr("main")
	stages := [2]vkPipelineShaderStageCreateInfo{
		{
			SType:  vkStructureTypePipelineShaderStageCreateInfo,
			Stage:  vkShaderStageVertexBit,
			Module: vsMod,
			PName:  &entryName[0],
		},
		{
			SType:  vkStructureTypePipelineShaderStageCreateInfo,
			Stage:  vkShaderStageFragmentBit,
			Module: fsMod,
			PName:  &entryName[0],
		},
	}
	var specData uint32
	var specEntry vkSpecializationMapEntry
	var specInfo vkSpecializationInfo
	if kind == psoImageA8 {
		specData = 1
		specEntry = vkSpecializationMapEntry{ConstantID: 0, Offset: 0, Size: 4}
		specInfo = vkSpecializationInfo{
			MapEntryCount: 1,
			PMapEntries:   &specEntry,
			DataSize:      4,
			PData:         uintptr(unsafe.Pointer(&specData)),
		}
		stages[1].PSpecializationInfo = uintptr(unsafe.Pointer(&specInfo))
	}

	vertInput := vkPipelineVertexInputStateCreateInfo{SType: vkStructureTypePipelineVertexInputStateCreateInfo}
	inputAsm := vkPipelineInputAssemblyStateCreateInfo{
		SType:    vkStructureTypePipelineInputAssemblyStateCreateInfo,
		Topology: psoTopology(kind),
	}
	vpState := vkPipelineViewportStateCreateInfo{
		SType:         vkStructureTypePipelineViewportStateCreateInfo,
		ViewportCount: 1,
		ScissorCount:  1,
	}
	raster := vkPipelineRasterizationStateCreateInfo{
		SType:       vkStructureTypePipelineRasterizationStateCreateInfo,
		PolygonMode: vkPolygonModeFill,
		CullMode:    vkCullModeNone,
		FrontFace:   vkFrontFaceCounterClockwise,
		LineWidth:   1,
	}
	msaa := vkPipelineMultisampleStateCreateInfo{
		SType:                vkStructureTypePipelineMultisampleStateCreateInfo,
		RasterizationSamples: vkSampleCount1Bit,
	}

	ds := vkPipelineDepthStencilStateCreateInfo{
		SType: vkStructureTypePipelineDepthStencilStateCreateInfo,
	}
	var stencilFmt uint32
	if stencilMode != stencilModeNone {
		stencilFmt = d.stencilFmt
		if kind == psoStencilWrite || kind == psoStencilWriteSDF {
			ds.StencilTestEnable = vkTrue
			op := vkStencilOpState{
				FailOp:      vkStencilOpKeep,
				PassOp:      vkStencilOpReplace,
				DepthFailOp: vkStencilOpKeep,
				CompareOp:   vkCompareOpAlways,
				CompareMask: 0xFF,
				WriteMask:   0xFF,
			}
			ds.Front = op
			ds.Back = op
		} else if stencilMode == stencilModeTestEqual {
			ds.StencilTestEnable = vkTrue
			op := vkStencilOpState{
				FailOp:      vkStencilOpKeep,
				PassOp:      vkStencilOpKeep,
				DepthFailOp: vkStencilOpKeep,
				CompareOp:   vkCompareOpEqual,
				CompareMask: 0xFF,
				WriteMask:   0xFF,
			}
			ds.Front = op
			ds.Back = op
		}
	}

	cbAtt := vkPipelineColorBlendAttachmentState{
		ColorWriteMask: colorMask,
	}
	if blend {
		cbAtt.BlendEnable = vkTrue
		cbAtt.SrcColorBlendFactor = vkBlendFactorOne
		cbAtt.ColorBlendOp = vkBlendOpAdd
		cbAtt.SrcAlphaBlendFactor = vkBlendFactorOne
		cbAtt.AlphaBlendOp = vkBlendOpAdd
		if dualSrc {
			cbAtt.DstColorBlendFactor = vkBlendFactorOneMinusSrc1Color
			cbAtt.DstAlphaBlendFactor = vkBlendFactorOneMinusSrc1Alpha
		} else {
			cbAtt.DstColorBlendFactor = vkBlendFactorOneMinusSrcAlpha
			cbAtt.DstAlphaBlendFactor = vkBlendFactorOneMinusSrcAlpha
		}
	}
	cbState := vkPipelineColorBlendStateCreateInfo{
		SType:           vkStructureTypePipelineColorBlendStateCreateInfo,
		LogicOp:         vkLogicOpCopy,
		AttachmentCount: 1,
		PAttachments:    &cbAtt,
	}

	dynStates := [3]uint32{vkDynamicStateViewport, vkDynamicStateScissor, vkDynamicStateStencilReference}
	dynCount := uint32(2)
	if stencilMode != stencilModeNone {
		dynCount = 3
	}
	dynInfo := vkPipelineDynamicStateCreateInfo{
		SType:             vkStructureTypePipelineDynamicStateCreateInfo,
		DynamicStateCount: dynCount,
		PDynamicStates:    &dynStates[0],
	}

	fmtCopy := colorFmt
	renderCI := vkPipelineRenderingCreateInfo{
		SType:                   vkStructureTypePipelineRenderingCreateInfo,
		ColorAttachmentCount:    1,
		PColorAttachmentFormats: &fmtCopy,
		StencilAttachmentFormat: stencilFmt,
	}

	gpCI := vkGraphicsPipelineCreateInfo{
		SType:               vkStructureTypeGraphicsPipelineCreateInfo,
		PNext:               uintptr(unsafe.Pointer(&renderCI)),
		StageCount:          2,
		PStages:             &stages[0],
		PVertexInputState:   &vertInput,
		PInputAssemblyState: &inputAsm,
		PViewportState:      &vpState,
		PRasterizationState: &raster,
		PMultisampleState:   &msaa,
		PDepthStencilState:  &ds,
		PColorBlendState:    &cbState,
		PDynamicState:       &dynInfo,
		Layout:              d.pipelineLayoutForKind(kind),
	}

	var outPSO vkPipeline
	if res := d.cs.call6(d.dp.createGraphicsPipelines, d.dev, uintptr(d.pipelineCache), 1, uintptr(unsafe.Pointer(&gpCI)), 0, uintptr(unsafe.Pointer(&outPSO))); res != vkSuccess || outPSO == 0 {
		return 0, vkErr(fmt.Sprintf("vkCreateGraphicsPipelines(%s/%s fmt=%d st=%d)", vsName, fsName, colorFmt, stencilMode), res)
	}
	runtime.KeepAlive(entryName)
	runtime.KeepAlive(specInfo)
	runtime.KeepAlive(specEntry)
	runtime.KeepAlive(specData)

	d.psos[key] = outPSO
	if fastOK {
		d.psoFast[cfIdx][stIdx][kIdx].Store(uintptr(outPSO))
	}
	return outPSO, nil
}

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
		effAlign := align
		if b.isLinear != isLinear && gran > effAlign {
			effAlign = gran
		}
		for si := 0; si < len(b.freeSpans); si++ {
			sp := b.freeSpans[si]
			aligned := alignUpU64(sp.offset, effAlign)
			end := aligned + req.Size
			if b.isLinear != isLinear && gran > 1 {
				end = alignUpU64(end, gran)
			}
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
