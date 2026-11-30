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

	"github.com/ekesti/etch/internal/scene"
)

type psoKind uint8

const (
	psoRect psoKind = iota
	psoGlyphMask
	psoGlyphColor
	psoGlyphSubpixel
	psoImage
	psoShadow
	psoBackdropBlur // unused directly; uses psoBlurDown/Up/Composite
	psoClipMask
	psoClear
	psoBlurDown
	psoBlurUp
	psoBackdropComposite
	psoStencilWrite
	psoRectShadow
	psoStencilWriteSDF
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

	pd        vkPhysicalDevice
	pdProps   vkPhysicalDeviceProperties
	memProps  vkPhysicalDeviceMemoryProperties
	qFamily   uint32
	dev       vkDevice
	dp        deviceProcs
	queue     vkQueue
	queueMu   sync.Mutex

	hasWaylandWSI     bool
	hasMetalWSI       bool
	hasSwapchain      bool
	unifiedMemory     bool
	memorylessStencil bool
	stencilFmt        uint32

	debugMessenger vkDebugUtilsMessengerEXT
	validationOn   bool
	validationErrs atomic.Uint64

	samplerLinear  vkSampler
	samplerNearest vkSampler

	setLayoutSSBO    vkDescriptorSetLayout
	setLayoutSampler vkDescriptorSetLayout
	plQuad           vkPipelineLayout
	plTextured       vkPipelineLayout
	plClear          vkPipelineLayout
	plBlur           vkPipelineLayout

	pipelineCache vkPipelineCache
	shaders       map[string]vkShaderModule

	// Lock-free fast-path PSO lookup: [colorFmtSlot][stencilMode][psoKind].
	psoFast [3][3][psoKindCount]atomic.Uintptr
	psoMu   sync.RWMutex
	psos    map[psoKey]vkPipeline

	closed atomic.Bool
}

// SharedDevice returns a process-wide shared Vulkan Device initialized on demand.
func SharedDevice() (*Device, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if sharedDevice != nil && !sharedDevice.closed.Load() {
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
		d.Close()
		return nil, err
	}
	if err := d.pickPhysicalDevice(); err != nil {
		d.Close()
		return nil, err
	}
	if err := d.createLogicalDevice(); err != nil {
		d.Close()
		return nil, err
	}
	if err := d.initPipelineResources(); err != nil {
		d.Close()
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
	if len(extPtrs) > 0 {
		dci.PPEnabledExtensionNames = &extPtrs[0]
	}

	var dev vkDevice
	res := d.cs.call4(d.ip.createDevice, d.pd, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&dev)))
	runtime.KeepAlive(dci)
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
	// Linear & nearest samplers.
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
		return vkErr("vkCreateSampler(linear)", res)
	}
	sciNearest := sciLinear
	sciNearest.MagFilter = vkFilterNearest
	sciNearest.MinFilter = vkFilterNearest
	if res := cs.call4(d.dp.createSampler, d.dev, uintptr(unsafe.Pointer(&sciNearest)), 0, uintptr(unsafe.Pointer(&d.samplerNearest))); res != vkSuccess {
		return vkErr("vkCreateSampler(nearest)", res)
	}

	// Descriptor set layout 0: 3 storage buffers (prims, layers, params).
	ssboBindings := [3]vkDescriptorSetLayoutBinding{
		{Binding: 0, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 1, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 2, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
	}
	dsl0CI := vkDescriptorSetLayoutCreateInfo{
		SType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
		BindingCount: uint32(len(ssboBindings)),
		PBindings:    &ssboBindings[0],
	}
	if res := cs.call4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dsl0CI)), 0, uintptr(unsafe.Pointer(&d.setLayoutSSBO))); res != vkSuccess {
		return vkErr("vkCreateDescriptorSetLayout(ssbo)", res)
	}

	// Descriptor set layout for sampled texture (set 1 on textured quads, set 0 on blur).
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
		return vkErr("vkCreateDescriptorSetLayout(sampler)", res)
	}

	framePCR := vkPushConstantRange{
		StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit,
		Offset:     0,
		Size:       16,
	}
	blurPCR := vkPushConstantRange{
		StageFlags: vkShaderStageFragmentBit,
		Offset:     0,
		Size:       80,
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
		return vkErr("vkCreatePipelineLayout", cs.call4(d.dp.createPipelineLayout, d.dev, uintptr(unsafe.Pointer(&plCI)), 0, uintptr(unsafe.Pointer(out))))
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO}, &framePCR, &d.plQuad); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutSampler}, &framePCR, &d.plTextured); err != nil {
		return err
	}
	if err := createPL(nil, nil, &d.plClear); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSampler}, &blurPCR, &d.plBlur); err != nil {
		return err
	}

	if d.dp.createPipelineCache != 0 {
		pcCI := vkPipelineCacheCreateInfo{SType: vkStructureTypePipelineCacheCreateInfo}
		_ = cs.call4(d.dp.createPipelineCache, d.dev, uintptr(unsafe.Pointer(&pcCI)), 0, uintptr(unsafe.Pointer(&d.pipelineCache)))
	}

	shaderNames := []string{
		"quad.vert", "shadow.vert", "sdf.vert", "fullscreen.vert",
		"rect.frag", "shadow.frag", "sdf.frag", "glyph_mask.frag", "glyph_color.frag",
		"glyph_subpixel.frag", "image.frag", "clip_mask.frag",
		"clear.frag", "blur_downsample.frag", "blur_upsample.frag",
		"backdrop_composite.frag", "stencil_write.frag",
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
			if _, err := d.pipeline(psoClear, fm, st); err != nil {
				return err
			}
			if _, err := d.pipeline(psoRectShadow, fm, st); err != nil {
				return err
			}
			for _, cls := range []scene.ShaderClass{
				scene.ShaderRect, scene.ShaderGlyphMask, scene.ShaderGlyphColor,
				scene.ShaderGlyphSubpixel, scene.ShaderImage, scene.ShaderShadow,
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
	if d == nil || !d.closed.CompareAndSwap(false, true) {
		return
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
	destroyPL(&d.plTextured)
	destroyPL(&d.plClear)
	destroyPL(&d.plBlur)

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
	if d.samplerNearest != 0 {
		d.cs.call3(d.dp.destroySampler, d.dev, uintptr(d.samplerNearest), 0)
		d.samplerNearest = 0
	}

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
			if (typeBits&(1<<i)) == 0 {
				continue
			}
			p := d.memProps.MemoryTypes[i].PropertyFlags
			if (p & wantAll) == wantAll {
				return i, p, true
			}
		}
	}
	for i := uint32(0); i < d.memProps.MemoryTypeCount; i++ {
		if (typeBits&(1<<i)) == 0 {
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
	case scene.ShaderGlyphMask:
		return psoGlyphMask
	case scene.ShaderGlyphColor:
		return psoGlyphColor
	case scene.ShaderGlyphSubpixel:
		return psoGlyphSubpixel
	case scene.ShaderImage:
		return psoImage
	case scene.ShaderShadow:
		return psoShadow
	case scene.ShaderBackdropBlur:
		return psoBackdropComposite
	case scene.ShaderClipMask:
		return psoClipMask
	default:
		return psoRect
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
	case psoGlyphMask, psoGlyphColor, psoGlyphSubpixel, psoImage, psoClipMask:
		return d.plTextured
	case psoClear:
		return d.plClear
	case psoBlurDown, psoBlurUp, psoBackdropComposite:
		return d.plBlur
	default:
		return d.plQuad
	}
}

func psoShaderSpec(kind psoKind) (vs, fs string, blend bool, colorMask vkFlags) {
	switch kind {
	case psoRect:
		return "quad.vert", "rect.frag", true, vkColorComponentAll
	case psoGlyphMask:
		return "quad.vert", "glyph_mask.frag", true, vkColorComponentAll
	case psoGlyphColor:
		return "quad.vert", "glyph_color.frag", true, vkColorComponentAll
	case psoGlyphSubpixel:
		return "quad.vert", "glyph_subpixel.frag", true, vkColorComponentAll
	case psoImage:
		return "quad.vert", "image.frag", true, vkColorComponentAll
	case psoShadow:
		return "shadow.vert", "shadow.frag", true, vkColorComponentAll
	case psoClipMask:
		return "quad.vert", "clip_mask.frag", true, vkColorComponentAll
	case psoClear:
		return "fullscreen.vert", "clear.frag", false, vkColorComponentAll
	case psoBlurDown:
		return "fullscreen.vert", "blur_downsample.frag", false, vkColorComponentAll
	case psoBlurUp:
		return "fullscreen.vert", "blur_upsample.frag", false, vkColorComponentAll
	case psoBackdropComposite:
		return "fullscreen.vert", "backdrop_composite.frag", true, vkColorComponentAll
	case psoStencilWrite:
		return "quad.vert", "stencil_write.frag", false, 0
	case psoRectShadow:
		return "sdf.vert", "sdf.frag", true, vkColorComponentAll
	case psoStencilWriteSDF:
		return "sdf.vert", "stencil_write.frag", false, 0
	default:
		return "quad.vert", "rect.frag", true, vkColorComponentAll
	}
}

func psoTopology(kind psoKind) uint32 {
	switch kind {
	case psoClear, psoBlurDown, psoBlurUp, psoBackdropComposite:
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

	vsName, fsName, blend, colorMask := psoShaderSpec(kind)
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
		cbAtt.DstColorBlendFactor = vkBlendFactorOneMinusSrcAlpha
		cbAtt.ColorBlendOp = vkBlendOpAdd
		cbAtt.SrcAlphaBlendFactor = vkBlendFactorOne
		cbAtt.DstAlphaBlendFactor = vkBlendFactorOneMinusSrcAlpha
		cbAtt.AlphaBlendOp = vkBlendOpAdd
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

	d.psos[key] = outPSO
	if fastOK {
		d.psoFast[cfIdx][stIdx][kIdx].Store(uintptr(outPSO))
	}
	return outPSO, nil
}
