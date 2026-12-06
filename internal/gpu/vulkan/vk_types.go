//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import "unsafe"

// Vulkan primitive scalar & handle typedefs (LP64 ABI: amd64 / arm64).
type (
	vkBool32         = uint32
	vkFlags          = uint32
	vkDeviceSize     = uint64
	vkResult         = int32
	vkInstance       = uintptr
	vkPhysicalDevice = uintptr
	vkDevice         = uintptr
	vkQueue          = uintptr
	vkCommandBuffer  = uintptr

	// Non-dispatchable 64-bit Vulkan object handles.
	vkBuffer                 = uint64
	vkImage                  = uint64
	vkDeviceMemory           = uint64
	vkSemaphore              = uint64
	vkFence                  = uint64
	vkImageView              = uint64
	vkSampler                = uint64
	vkShaderModule           = uint64
	vkPipelineCache          = uint64
	vkPipelineLayout         = uint64
	vkPipeline               = uint64
	vkDescriptorSetLayout    = uint64
	vkDescriptorPool         = uint64
	vkDescriptorSet          = uint64
	vkCommandPool            = uint64
	vkSurfaceKHR             = uint64
	vkSwapchainKHR           = uint64
	vkDebugUtilsMessengerEXT = uint64
)

const (
	vkSuccess              vkResult = 0
	vkNotReady             vkResult = 1
	vkTimeout              vkResult = 2
	vkErrorDeviceLost      vkResult = -4
	vkErrorFragmentedPool  vkResult = -12
	vkSuboptimalKHR        vkResult = 1000001003
	vkErrorOutOfDateKHR    vkResult = -1000001004
	vkErrorSurfaceLostKHR  vkResult = -1000000000
	vkErrorOutOfPoolMemory vkResult = -1000069000

	vkTrue  vkBool32 = 1
	vkFalse vkBool32 = 0

	vkWholeSize uint64 = ^uint64(0)
)

func vkMakeAPIVersion(variant, major, minor, patch uint32) uint32 {
	return (variant << 29) | (major << 22) | (minor << 12) | patch
}

var (
	vkAPIVersion1_2 = vkMakeAPIVersion(0, 1, 2, 0)
	vkAPIVersion1_3 = vkMakeAPIVersion(0, 1, 3, 0)
)

// VkStructureType values verified against vulkan_core.h.
const (
	vkStructureTypeApplicationInfo                        = 0
	vkStructureTypeInstanceCreateInfo                     = 1
	vkStructureTypeDeviceQueueCreateInfo                  = 2
	vkStructureTypeDeviceCreateInfo                       = 3
	vkStructureTypeSubmitInfo                             = 4
	vkStructureTypeMemoryAllocateInfo                     = 5
	vkStructureTypeFenceCreateInfo                        = 8
	vkStructureTypeSemaphoreCreateInfo                    = 9
	vkStructureTypeBufferCreateInfo                       = 12
	vkStructureTypeImageCreateInfo                        = 14
	vkStructureTypeImageViewCreateInfo                    = 15
	vkStructureTypeShaderModuleCreateInfo                 = 16
	vkStructureTypePipelineCacheCreateInfo                = 17
	vkStructureTypePipelineShaderStageCreateInfo          = 18
	vkStructureTypePipelineVertexInputStateCreateInfo     = 19
	vkStructureTypePipelineInputAssemblyStateCreateInfo   = 20
	vkStructureTypePipelineViewportStateCreateInfo        = 22
	vkStructureTypePipelineRasterizationStateCreateInfo   = 23
	vkStructureTypePipelineMultisampleStateCreateInfo     = 24
	vkStructureTypePipelineDepthStencilStateCreateInfo    = 25
	vkStructureTypePipelineColorBlendStateCreateInfo      = 26
	vkStructureTypePipelineDynamicStateCreateInfo         = 27
	vkStructureTypeGraphicsPipelineCreateInfo             = 28
	vkStructureTypeComputePipelineCreateInfo              = 29
	vkStructureTypePipelineLayoutCreateInfo               = 30
	vkStructureTypeSamplerCreateInfo                      = 31
	vkStructureTypeDescriptorSetLayoutCreateInfo          = 32
	vkStructureTypeDescriptorPoolCreateInfo               = 33
	vkStructureTypeDescriptorSetAllocateInfo              = 34
	vkStructureTypeWriteDescriptorSet                     = 35
	vkStructureTypeCommandPoolCreateInfo                  = 39
	vkStructureTypeCommandBufferAllocateInfo              = 40
	vkStructureTypeCommandBufferBeginInfo                 = 42
	vkStructureTypeBufferMemoryBarrier                    = 44
	vkStructureTypeImageMemoryBarrier                          = 45
	vkStructureTypeExternalMemoryImageCreateInfo              = 1000072001
	vkStructureTypeImportMemoryFdInfoKHR                      = 1000074000
	vkStructureTypeImageDrmFormatModifierExplicitCreateInfoEXT = 1000158004
	vkStructureTypePhysicalDeviceDynamicRenderingFeatures      = 1000044003
	vkStructureTypePhysicalDeviceFeatures2                     = 1000059000
	vkStructureTypeDescriptorSetLayoutBindingFlagsCreateInfo   = 1000161000
	vkStructureTypePhysicalDeviceDescriptorIndexingFeatures    = 1000161001
	vkStructureTypePipelineRenderingCreateInfo                 = 1000044002
	vkStructureTypeRenderingInfo                          = 1000044000
	vkStructureTypeRenderingAttachmentInfo                = 1000044001
	vkStructureTypeSwapchainCreateInfoKHR                 = 1000001000
	vkStructureTypePresentInfoKHR                         = 1000001001
	vkStructureTypeXlibSurfaceCreateInfoKHR               = 1000004000
	vkStructureTypeWaylandSurfaceCreateInfoKHR            = 1000006000
	vkStructureTypePresentRegionsKHR                      = 1000084000
	vkStructureTypeMetalSurfaceCreateInfoEXT              = 1000217000
	vkStructureTypeDebugUtilsMessengerCreateInfoEXT       = 1000128004
)

// Instance & device flags / enums.
const (
	vkInstanceCreateEnumeratePortabilityBitKHR         = 0x00000001
	vkDescriptorSetLayoutCreateUpdateAfterBindPoolBit vkFlags = 0x00000002
	vkDescriptorPoolCreateUpdateAfterBindBit          vkFlags = 0x00000002
	vkDescriptorBindingUpdateAfterBindBit             vkFlags = 0x00000001
	vkDescriptorBindingPartiallyBoundBit              vkFlags = 0x00000004
	vkEXTDescriptorIndexingExt                                = "VK_EXT_descriptor_indexing"

	vkDebugUtilsMessageSeverityWarningBitEXT = 0x00000100
	vkDebugUtilsMessageSeverityErrorBitEXT   = 0x00001000
	vkDebugUtilsMessageTypeGeneralBitEXT     = 0x00000001
	vkDebugUtilsMessageTypeValidationBitEXT  = 0x00000002
	vkDebugUtilsMessageTypePerformanceBitEXT = 0x00000004

	vkQueueGraphicsBit = 0x00000001
	vkQueueTransferBit = 0x00000004

	vkMemoryPropertyDeviceLocalBit     = 0x00000001
	vkMemoryPropertyHostVisibleBit     = 0x00000002
	vkMemoryPropertyHostCoherentBit    = 0x00000004
	vkMemoryPropertyHostCachedBit      = 0x00000008
	vkMemoryPropertyLazilyAllocatedBit = 0x00000010

	vkCommandPoolCreateTransientBit          = 0x00000001
	vkCommandPoolCreateResetCommandBufferBit = 0x00000002
	vkCommandBufferLevelPrimary              = 0
	vkCommandBufferUsageOneTimeSubmitBit     = 0x00000001

	vkFenceCreateSignaledBit = 0x00000001

	vkBufferUsageTransferSrcBit    = 0x00000001
	vkBufferUsageTransferDstBit    = 0x00000002
	vkBufferUsageStorageBufferBit  = 0x00000020
	vkBufferUsageIndirectBufferBit = 0x00000100

	vkSharingModeExclusive = 0

	vkFormatR8Unorm            = 9
	vkFormatR8G8Unorm          = 16
	vkFormatR8G8B8A8Unorm      = 37
	vkFormatB8G8R8A8Unorm      = 44
	vkFormatR16G16B16A16Sfloat = 97
	vkFormatS8Uint             = 127
	vkFormatD24UnormS8Uint     = 129
	vkFormatD32SfloatS8Uint    = 130

	vkFormatFeatureDepthStencilAttachmentBit = 0x00000200

	vkColorSpaceSRGBNonlinearKHR = 0

	vkImageType2D                       = 1
	vkImageViewType2D                   = 1
	vkImageTilingOptimal                = 0
	vkImageTilingLinear                 = 1
	vkImageTilingDrmFormatModifierEXT   = 1000158000
	vkExternalMemoryHandleTypeDmaBufBit = 0x00000200
	vkSampleCount1Bit                   = 0x00000001

	vkImageUsageTransferSrcBit            = 0x00000001
	vkImageUsageTransferDstBit            = 0x00000002
	vkImageUsageSampledBit                = 0x00000004
	vkImageUsageColorAttachmentBit        = 0x00000010
	vkImageUsageDepthStencilAttachmentBit = 0x00000020
	vkImageUsageTransientAttachmentBit    = 0x00000040

	vkImageAspectColorBit   = 0x00000001
	vkImageAspectDepthBit   = 0x00000002
	vkImageAspectStencilBit = 0x00000004

	vkImageLayoutUndefined                     = 0
	vkImageLayoutGeneral                       = 1
	vkImageLayoutColorAttachmentOptimal        = 2
	vkImageLayoutDepthStencilAttachmentOptimal = 3
	vkImageLayoutShaderReadOnlyOptimal         = 5
	vkImageLayoutTransferSrcOptimal            = 6
	vkImageLayoutTransferDstOptimal            = 7
	vkImageLayoutPresentSrcKHR                 = 1000001002

	vkAttachmentLoadOpLoad      = 0
	vkAttachmentLoadOpClear     = 1
	vkAttachmentLoadOpDontCare  = 2
	vkAttachmentStoreOpStore    = 0
	vkAttachmentStoreOpDontCare = 1

	vkShaderStageVertexBit   = 0x00000001
	vkShaderStageFragmentBit = 0x00000010
	vkShaderStageAllGraphics = 0x0000001F
	vkShaderStageComputeBit  = 0x00000020

	vkDescriptorTypeCombinedImageSampler = 1
	vkDescriptorTypeStorageBuffer        = 7

	vkPrimitiveTopologyTriangleList  = 3
	vkPrimitiveTopologyTriangleStrip = 4
	vkPolygonModeFill                = 0
	vkCullModeNone                   = 0
	vkFrontFaceCounterClockwise      = 0
	vkCompareOpLess                  = 1
	vkCompareOpEqual                 = 2
	vkCompareOpAlways                = 7
	vkStencilOpKeep                  = 0
	vkStencilOpReplace               = 2
	vkStencilFaceFrontAndBack        = 3

	vkLogicOpCopy = 3

	vkBlendFactorZero              = 0
	vkBlendFactorOne               = 1
	vkBlendFactorOneMinusSrcAlpha  = 7
	vkBlendFactorSrc1Color         = 15
	vkBlendFactorOneMinusSrc1Color = 16
	vkBlendFactorSrc1Alpha         = 17
	vkBlendFactorOneMinusSrc1Alpha = 18
	vkBlendOpAdd                   = 0
	vkColorComponentRBit           = 0x1
	vkColorComponentGBit           = 0x2
	vkColorComponentBBit           = 0x4
	vkColorComponentABit           = 0x8
	vkColorComponentAll            = vkColorComponentRBit | vkColorComponentGBit | vkColorComponentBBit | vkColorComponentABit

	vkDynamicStateViewport         = 0
	vkDynamicStateScissor          = 1
	vkDynamicStateStencilReference = 8

	vkFilterNearest            = 0
	vkFilterLinear             = 1
	vkSamplerMipmapModeNearest = 0
	vkSamplerMipmapModeLinear  = 1
	vkSamplerAddressClampEdge  = 2

	vkComponentSwizzleIdentity = 0
	vkComponentSwizzleZero     = 1
	vkComponentSwizzleOne      = 2
	vkComponentSwizzleR        = 3
	vkComponentSwizzleG        = 4
	vkComponentSwizzleB        = 5
	vkComponentSwizzleA        = 6

	vkPipelineBindPointGraphics = 0
	vkPipelineBindPointCompute  = 1

	vkPipelineStageTopOfPipeBit             = 0x00000001
	vkPipelineStageDrawIndirectBit          = 0x00000002
	vkPipelineStageVertexShaderBit          = 0x00000008
	vkPipelineStageFragmentShaderBit        = 0x00000080
	vkPipelineStageEarlyFragmentTestsBit    = 0x00000100
	vkPipelineStageLateFragmentTestsBit     = 0x00000200
	vkPipelineStageColorAttachmentOutputBit = 0x00000400
	vkPipelineStageComputeShaderBit         = 0x00000800
	vkPipelineStageTransferBit              = 0x00001000
	vkPipelineStageBottomOfPipeBit          = 0x00002000
	vkPipelineStageAllCommandsBit           = 0x00010000

	vkAccessIndirectCommandReadBit  = 0x00000001
	vkAccessShaderReadBit           = 0x00000020
	vkAccessShaderWriteBit          = 0x00000040
	vkAccessColorAttachmentReadBit  = 0x00000080
	vkAccessColorAttachmentWriteBit = 0x00000100
	vkAccessDepthStencilReadBit     = 0x00000200
	vkAccessDepthStencilWriteBit    = 0x00000400
	vkAccessTransferReadBit         = 0x00000800
	vkAccessTransferWriteBit        = 0x00001000
	vkAccessHostReadBit             = 0x00002000

	vkSubpassContentsInline = 0

	vkCompositeAlphaOpaqueBitKHR         = 0x00000001
	vkCompositeAlphaPreMultipliedBitKHR  = 0x00000002
	vkCompositeAlphaPostMultipliedBitKHR = 0x00000004
	vkCompositeAlphaInheritBitKHR        = 0x00000008

	vkPresentModeImmediateKHR = 0
	vkPresentModeMailboxKHR   = 1
	vkPresentModeFIFOKHR      = 2

	vkQueueFamilyIgnored = ^uint32(0)
)

const (
	vkKHRPortabilityEnumerationExt = "VK_KHR_portability_enumeration\x00"
	vkKHRGetPhysicalDevProps2Ext   = "VK_KHR_get_physical_device_properties2\x00"
	vkKHRSurfaceExt                = "VK_KHR_surface\x00"
	vkKHRXlibSurfaceExt            = "VK_KHR_xlib_surface\x00"
	vkKHRWaylandSurfaceExt         = "VK_KHR_wayland_surface\x00"
	vkEXTMetalSurfaceExt           = "VK_EXT_metal_surface\x00"
	vkEXTDebugUtilsExt             = "VK_EXT_debug_utils\x00"
	vkKHRSwapchainExt              = "VK_KHR_swapchain\x00"
	vkKHRIncrementalPresentExt     = "VK_KHR_incremental_present\x00"
	vkKHRDynamicRenderingExt       = "VK_KHR_dynamic_rendering\x00"
	vkKHRDepthStencilResolveExt    = "VK_KHR_depth_stencil_resolve\x00"
	vkKHRCreateRenderPass2Ext      = "VK_KHR_create_renderpass2\x00"
	vkKHRPortabilitySubsetExt      = "VK_KHR_portability_subset\x00"
	vkKHRExternalMemoryFDExt       = "VK_KHR_external_memory_fd\x00"
	vkEXTExternalMemoryDMABufExt   = "VK_EXT_external_memory_dma_buf\x00"
	vkEXTImageDRMFormatModifierExt = "VK_EXT_image_drm_format_modifier\x00"
	vkKHRExternalSemaphoreFDExt    = "VK_KHR_external_semaphore_fd\x00"
	vkValidationLayerName          = "VK_LAYER_KHRONOS_validation\x00"
)

type vkExtent2D struct {
	Width  uint32
	Height uint32
}

type vkExtent3D struct {
	Width  uint32
	Height uint32
	Depth  uint32
}

type vkOffset2D struct {
	X int32
	Y int32
}

type vkOffset3D struct {
	X int32
	Y int32
	Z int32
}

type vkRect2D struct {
	Offset vkOffset2D
	Extent vkExtent2D
}

type vkViewport struct {
	X        float32
	Y        float32
	Width    float32
	Height   float32
	MinDepth float32
	MaxDepth float32
}

type vkApplicationInfo struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	PApplicationName   *byte
	ApplicationVersion uint32
	_                  uint32
	PEngineName        *byte
	EngineVersion      uint32
	APIVersion         uint32
}

type vkInstanceCreateInfo struct {
	SType                   uint32
	_                       uint32
	PNext                   uintptr
	Flags                   vkFlags
	_                       uint32
	PApplicationInfo        *vkApplicationInfo
	EnabledLayerCount       uint32
	_                       uint32
	PPEnabledLayerNames     **byte
	EnabledExtensionCount   uint32
	_                       uint32
	PPEnabledExtensionNames **byte
}

type vkExtensionProperties struct {
	ExtensionName [256]byte
	SpecVersion   uint32
}

type vkLayerProperties struct {
	LayerName             [256]byte
	SpecVersion           uint32
	ImplementationVersion uint32
	Description           [256]byte
}

// vkPhysicalDeviceLimits matches Vulkan C-ABI VkPhysicalDeviceLimits (504 bytes).
type vkPhysicalDeviceLimits struct {
	MaxImageDimension1D                             uint32
	MaxImageDimension2D                             uint32
	MaxImageDimension3D                             uint32
	MaxImageDimensionCube                           uint32
	MaxImageArrayLayers                             uint32
	MaxTexelBufferElements                          uint32
	MaxUniformBufferRange                           uint32
	MaxStorageBufferRange                           uint32
	MaxPushConstantsSize                            uint32
	MaxMemoryAllocationCount                        uint32
	MaxSamplerAllocationCount                       uint32
	_                                               uint32
	BufferImageGranularity                          vkDeviceSize
	SparseAddressSpaceSize                          vkDeviceSize
	MaxBoundDescriptorSets                          uint32
	MaxPerStageDescriptorSamplers                   uint32
	MaxPerStageDescriptorUniformBuffers             uint32
	MaxPerStageDescriptorStorageBuffers             uint32
	MaxPerStageDescriptorSampledImages              uint32
	MaxPerStageDescriptorStorageImages              uint32
	MaxPerStageDescriptorInputAttachments           uint32
	MaxPerStageResources                            uint32
	MaxDescriptorSetSamplers                        uint32
	MaxDescriptorSetUniformBuffers                  uint32
	MaxDescriptorSetUniformBuffersDynamic           uint32
	MaxDescriptorSetStorageBuffers                  uint32
	MaxDescriptorSetStorageBuffersDynamic           uint32
	MaxDescriptorSetSampledImages                   uint32
	MaxDescriptorSetStorageImages                   uint32
	MaxDescriptorSetInputAttachments                uint32
	MaxVertexInputAttributes                        uint32
	MaxVertexInputBindings                          uint32
	MaxVertexInputAttributeOffset                   uint32
	MaxVertexInputBindingStride                     uint32
	MaxVertexOutputComponents                       uint32
	MaxTessellationGenerationLevel                  uint32
	MaxTessellationPatchSize                        uint32
	MaxTessellationControlPerVertexInputComponents  uint32
	MaxTessellationControlPerVertexOutputComponents uint32
	MaxTessellationControlPerPatchOutputComponents  uint32
	MaxTessellationControlTotalOutputComponents     uint32
	MaxTessellationEvaluationInputComponents        uint32
	MaxTessellationEvaluationOutputComponents       uint32
	MaxGeometryShaderInvocations                    uint32
	MaxGeometryInputComponents                      uint32
	MaxGeometryOutputComponents                     uint32
	MaxGeometryOutputVertices                       uint32
	MaxGeometryTotalOutputComponents                uint32
	MaxFragmentInputComponents                      uint32
	MaxFragmentOutputAttachments                    uint32
	MaxFragmentDualSrcAttachments                   uint32
	MaxFragmentCombinedOutputResources              uint32
	MaxComputeSharedMemorySize                      uint32
	MaxComputeWorkGroupCount                        [3]uint32
	MaxComputeWorkGroupInvocations                  uint32
	MaxComputeWorkGroupSize                         [3]uint32
	SubPixelPrecisionBits                           uint32
	SubTexelPrecisionBits                           uint32
	MipmapPrecisionBits                             uint32
	MaxDrawIndexedIndexValue                        uint32
	MaxDrawIndirectCount                            uint32
	MaxSamplerLodBias                               float32
	MaxSamplerAnisotropy                            float32
	MaxViewports                                    uint32
	MaxViewportDimensions                           [2]uint32
	ViewportBoundsRange                             [2]float32
	ViewportSubPixelBits                            uint32
	_                                               uint32
	MinMemoryMapAlignment                           uintptr
	MinTexelBufferOffsetAlignment                   vkDeviceSize
	MinUniformBufferOffsetAlignment                 vkDeviceSize
	MinStorageBufferOffsetAlignment                 vkDeviceSize
	MinTexelOffset                                  int32
	MaxTexelOffset                                  uint32
	MinTexelGatherOffset                            int32
	MaxTexelGatherOffset                            uint32
	MinInterpolationOffset                          float32
	MaxInterpolationOffset                          float32
	SubPixelInterpolationOffsetBits                 uint32
	MaxFramebufferWidth                             uint32
	MaxFramebufferHeight                            uint32
	MaxFramebufferLayers                            uint32
	FramebufferColorSampleCounts                    vkFlags
	FramebufferDepthSampleCounts                    vkFlags
	FramebufferStencilSampleCounts                  vkFlags
	FramebufferNoAttachmentsSampleCounts            vkFlags
	MaxColorAttachments                             uint32
	SampledImageColorSampleCounts                   vkFlags
	SampledImageIntegerSampleCounts                 vkFlags
	SampledImageDepthSampleCounts                   vkFlags
	SampledImageStencilSampleCounts                 vkFlags
	StorageImageSampleCounts                        vkFlags
	MaxSampleMaskWords                              uint32
	TimestampComputeAndGraphics                     vkBool32
	TimestampPeriod                                 float32
	MaxClipDistances                                uint32
	MaxCullDistances                                uint32
	MaxCombinedClipAndCullDistances                 uint32
	DiscreteQueuePriorities                         uint32
	PointSizeRange                                  [2]float32
	LineWidthRange                                  [2]float32
	PointSizeGranularity                            float32
	LineWidthGranularity                            float32
	StrictLines                                     vkBool32
	StandardSampleLocations                         vkBool32
	_                                               uint32
	OptimalBufferCopyOffsetAlignment                vkDeviceSize
	OptimalBufferCopyRowPitchAlignment              vkDeviceSize
	NonCoherentAtomSize                             vkDeviceSize
}

type vkPhysicalDeviceSparseProperties struct {
	ResidencyStandard2DBlockShape            vkBool32
	ResidencyStandard2DMultisampleBlockShape vkBool32
	ResidencyStandard3DBlockShape            vkBool32
	ResidencyAlignedMipSize                  vkBool32
	ResidencyNonResidentStrict               vkBool32
}

type vkPhysicalDeviceProperties struct {
	APIVersion        uint32
	DriverVersion     uint32
	VendorID          uint32
	DeviceID          uint32
	DeviceType        uint32
	DeviceName        [256]byte
	PipelineCacheUUID [16]byte
	_                 uint32
	Limits            vkPhysicalDeviceLimits
	SparseProperties  vkPhysicalDeviceSparseProperties
	_                 uint32
}

type vkMemoryType struct {
	PropertyFlags vkFlags
	HeapIndex     uint32
}

type vkMemoryHeap struct {
	Size  vkDeviceSize
	Flags vkFlags
	_     uint32
}

type vkPhysicalDeviceMemoryProperties struct {
	MemoryTypeCount uint32
	MemoryTypes     [32]vkMemoryType
	MemoryHeapCount uint32
	MemoryHeaps     [16]vkMemoryHeap
}

type vkQueueFamilyProperties struct {
	QueueFlags                  vkFlags
	QueueCount                  uint32
	TimestampValidBits          uint32
	MinImageTransferGranularity vkExtent3D
}

type vkDeviceQueueCreateInfo struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            vkFlags
	QueueFamilyIndex uint32
	QueueCount       uint32
	_                uint32
	PQueuePriorities *float32
}

type vkDeviceCreateInfo struct {
	SType                   uint32
	_                       uint32
	PNext                   uintptr
	Flags                   vkFlags
	QueueCreateInfoCount    uint32
	PQueueCreateInfos       *vkDeviceQueueCreateInfo
	EnabledLayerCount       uint32
	_                       uint32
	PPEnabledLayerNames     **byte
	EnabledExtensionCount   uint32
	_                       uint32
	PPEnabledExtensionNames **byte
	PEnabledFeatures        uintptr
}

type vkPhysicalDeviceFeatures struct {
	RobustBufferAccess                      vkBool32
	FullDrawIndexUint32                     vkBool32
	ImageCubeArray                          vkBool32
	IndependentBlend                        vkBool32
	GeometryShader                          vkBool32
	TessellationShader                      vkBool32
	SampleRateShading                       vkBool32
	DualSrcBlend                            vkBool32
	LogicOp                                 vkBool32
	MultiDrawIndirect                       vkBool32
	DrawIndirectFirstInstance               vkBool32
	DepthClamp                              vkBool32
	DepthBiasClamp                          vkBool32
	FillModeNonSolid                        vkBool32
	DepthBounds                             vkBool32
	WideLines                               vkBool32
	LargePoints                             vkBool32
	AlphaToOne                              vkBool32
	MultiViewport                           vkBool32
	SamplerAnisotropy                       vkBool32
	TextureCompressionETC2                  vkBool32
	TextureCompressionASTCLDR               vkBool32
	TextureCompressionBC                    vkBool32
	OcclusionQueryPrecise                   vkBool32
	PipelineStatisticsQuery                 vkBool32
	VertexPipelineStoresAndAtomics          vkBool32
	FragmentStoresAndAtomics                vkBool32
	ShaderTessellationAndGeometryPointSize  vkBool32
	ShaderImageGatherExtended               vkBool32
	ShaderStorageImageExtendedFormats       vkBool32
	ShaderStorageImageMultisample           vkBool32
	ShaderStorageImageReadWithoutFormat     vkBool32
	ShaderStorageImageWriteWithoutFormat    vkBool32
	ShaderUniformBufferArrayDynamicIndexing vkBool32
	ShaderSampledImageArrayDynamicIndexing  vkBool32
	ShaderStorageBufferArrayDynamicIndexing vkBool32
	ShaderStorageImageArrayDynamicIndexing  vkBool32
	ShaderClipDistance                      vkBool32
	ShaderCullDistance                      vkBool32
	ShaderFloat64                           vkBool32
	ShaderInt64                             vkBool32
	ShaderInt16                             vkBool32
	ShaderResourceResidency                 vkBool32
	ShaderResourceMinLod                    vkBool32
	SparseBinding                           vkBool32
	SparseResidencyBuffer                   vkBool32
	SparseResidencyImage2D                  vkBool32
	SparseResidencyImage3D                  vkBool32
	SparseResidency2Samples                 vkBool32
	SparseResidency4Samples                 vkBool32
	SparseResidency8Samples                 vkBool32
	SparseResidency16Samples                vkBool32
	SparseResidencyAliased                  vkBool32
	VariableMultisampleRate                 vkBool32
	InheritedQueries                        vkBool32
}

type vkPhysicalDeviceDynamicRenderingFeatures struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	DynamicRendering vkBool32
	_                uint32
}

type vkPhysicalDeviceFeatures2 struct {
	SType    uint32
	_        uint32
	PNext    uintptr
	Features vkPhysicalDeviceFeatures
	_        uint32
}

type vkPhysicalDeviceDescriptorIndexingFeatures struct {
	SType                                              uint32
	_                                                  uint32
	PNext                                              uintptr
	ShaderInputAttachmentArrayDynamicIndexing          vkBool32
	ShaderUniformTexelBufferArrayDynamicIndexing       vkBool32
	ShaderStorageTexelBufferArrayDynamicIndexing       vkBool32
	ShaderUniformBufferArrayNonUniformIndexing         vkBool32
	ShaderSampledImageArrayNonUniformIndexing          vkBool32
	ShaderStorageBufferArrayNonUniformIndexing         vkBool32
	ShaderStorageImageArrayNonUniformIndexing          vkBool32
	ShaderInputAttachmentArrayNonUniformIndexing       vkBool32
	ShaderUniformTexelBufferArrayNonUniformIndexing    vkBool32
	ShaderStorageTexelBufferArrayNonUniformIndexing    vkBool32
	DescriptorBindingUniformBufferUpdateAfterBind      vkBool32
	DescriptorBindingSampledImageUpdateAfterBind       vkBool32
	DescriptorBindingStorageImageUpdateAfterBind       vkBool32
	DescriptorBindingStorageBufferUpdateAfterBind      vkBool32
	DescriptorBindingUniformTexelBufferUpdateAfterBind vkBool32
	DescriptorBindingStorageTexelBufferUpdateAfterBind vkBool32
	DescriptorBindingUpdateUnusedWhilePending          vkBool32
	DescriptorBindingPartiallyBound                    vkBool32
	DescriptorBindingVariableDescriptorCount           vkBool32
	RuntimeDescriptorArray                             vkBool32
}

type vkDescriptorSetLayoutBindingFlagsCreateInfo struct {
	SType         uint32
	_             uint32
	PNext         uintptr
	BindingCount  uint32
	_             uint32
	PBindingFlags *vkFlags
}

type vkBufferCreateInfo struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 vkFlags
	_                     uint32
	Size                  vkDeviceSize
	Usage                 vkFlags
	SharingMode           uint32
	QueueFamilyIndexCount uint32
	_                     uint32
	PQueueFamilyIndices   *uint32
}

type vkMemoryRequirements struct {
	Size           vkDeviceSize
	Alignment      vkDeviceSize
	MemoryTypeBits uint32
	_              uint32
}

type vkMemoryAllocateInfo struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	AllocationSize  vkDeviceSize
	MemoryTypeIndex uint32
	_               uint32
}

type vkImageCreateInfo struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 vkFlags
	ImageType             uint32
	Format                uint32
	Extent                vkExtent3D
	MipLevels             uint32
	ArrayLayers           uint32
	Samples               vkFlags
	Tiling                uint32
	Usage                 vkFlags
	SharingMode           uint32
	QueueFamilyIndexCount uint32
	PQueueFamilyIndices   *uint32
	InitialLayout         uint32
	_                     uint32
}

type vkComponentMapping struct {
	R, G, B, A uint32
}

type vkImageSubresourceRange struct {
	AspectMask     vkFlags
	BaseMipLevel   uint32
	LevelCount     uint32
	BaseArrayLayer uint32
	LayerCount     uint32
}

type vkImageSubresourceLayers struct {
	AspectMask     vkFlags
	MipLevel       uint32
	BaseArrayLayer uint32
	LayerCount     uint32
}

type vkImageViewCreateInfo struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            vkFlags
	_                uint32
	Image            vkImage
	ViewType         uint32
	Format           uint32
	Components       vkComponentMapping
	SubresourceRange vkImageSubresourceRange
	_                uint32
}

type vkSamplerCreateInfo struct {
	SType                   uint32
	_                       uint32
	PNext                   uintptr
	Flags                   vkFlags
	MagFilter               uint32
	MinFilter               uint32
	MipmapMode              uint32
	AddressModeU            uint32
	AddressModeV            uint32
	AddressModeW            uint32
	MipLodBias              float32
	AnisotropyEnable        vkBool32
	MaxAnisotropy           float32
	CompareEnable           vkBool32
	CompareOp               uint32
	MinLod                  float32
	MaxLod                  float32
	BorderColor             uint32
	UnnormalizedCoordinates vkBool32
}

type vkShaderModuleCreateInfo struct {
	SType    uint32
	_        uint32
	PNext    uintptr
	Flags    vkFlags
	_        uint32
	CodeSize uintptr
	PCode    *uint32
}

type vkPipelineCacheCreateInfo struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	Flags           vkFlags
	_               uint32
	InitialDataSize uintptr
	PInitialData    uintptr
}

type vkFormatProperties struct {
	LinearTilingFeatures  vkFlags
	OptimalTilingFeatures vkFlags
	BufferFeatures        vkFlags
}

type vkDescriptorSetLayoutBinding struct {
	Binding            uint32
	DescriptorType     uint32
	DescriptorCount    uint32
	StageFlags         vkFlags
	PImmutableSamplers uintptr
}

type vkDescriptorSetLayoutCreateInfo struct {
	SType        uint32
	_            uint32
	PNext        uintptr
	Flags        vkFlags
	BindingCount uint32
	PBindings    *vkDescriptorSetLayoutBinding
}

type vkDescriptorPoolSize struct {
	Type            uint32
	DescriptorCount uint32
}

type vkDescriptorPoolCreateInfo struct {
	SType         uint32
	_             uint32
	PNext         uintptr
	Flags         vkFlags
	MaxSets       uint32
	PoolSizeCount uint32
	_             uint32
	PPoolSizes    *vkDescriptorPoolSize
}

type vkDescriptorSetAllocateInfo struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	DescriptorPool     vkDescriptorPool
	DescriptorSetCount uint32
	_                  uint32
	PSetLayouts        *vkDescriptorSetLayout
}

type vkDescriptorBufferInfo struct {
	Buffer vkBuffer
	Offset vkDeviceSize
	Range  vkDeviceSize
}

type vkDescriptorImageInfo struct {
	Sampler     vkSampler
	ImageView   vkImageView
	ImageLayout uint32
	_           uint32
}

type vkWriteDescriptorSet struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	DstSet           vkDescriptorSet
	DstBinding       uint32
	DstArrayElement  uint32
	DescriptorCount  uint32
	DescriptorType   uint32
	PImageInfo       *vkDescriptorImageInfo
	PBufferInfo      *vkDescriptorBufferInfo
	PTexelBufferView uintptr
}

type vkPushConstantRange struct {
	StageFlags vkFlags
	Offset     uint32
	Size       uint32
}

type vkPipelineLayoutCreateInfo struct {
	SType                  uint32
	_                      uint32
	PNext                  uintptr
	Flags                  vkFlags
	SetLayoutCount         uint32
	PSetLayouts            *vkDescriptorSetLayout
	PushConstantRangeCount uint32
	_                      uint32
	PPushConstantRanges    *vkPushConstantRange
}

type vkSpecializationMapEntry struct {
	ConstantID uint32
	Offset     uint32
	Size       uintptr
}

type vkSpecializationInfo struct {
	MapEntryCount uint32
	_             uint32
	PMapEntries   *vkSpecializationMapEntry
	DataSize      uintptr
	PData         uintptr
}

type vkPipelineShaderStageCreateInfo struct {
	SType               uint32
	_                   uint32
	PNext               uintptr
	Flags               vkFlags
	Stage               vkFlags
	Module              vkShaderModule
	PName               *byte
	PSpecializationInfo uintptr
}

type vkPipelineVertexInputStateCreateInfo struct {
	SType                           uint32
	_                               uint32
	PNext                           uintptr
	Flags                           vkFlags
	VertexBindingDescriptionCount   uint32
	PVertexBindingDescriptions      uintptr
	VertexAttributeDescriptionCount uint32
	_                               uint32
	PVertexAttributeDescriptions    uintptr
}

type vkPipelineInputAssemblyStateCreateInfo struct {
	SType                  uint32
	_                      uint32
	PNext                  uintptr
	Flags                  vkFlags
	Topology               uint32
	PrimitiveRestartEnable vkBool32
	_                      uint32
}

type vkPipelineViewportStateCreateInfo struct {
	SType         uint32
	_             uint32
	PNext         uintptr
	Flags         vkFlags
	ViewportCount uint32
	PViewports    *vkViewport
	ScissorCount  uint32
	_             uint32
	PScissors     *vkRect2D
}

type vkPipelineRasterizationStateCreateInfo struct {
	SType                   uint32
	_                       uint32
	PNext                   uintptr
	Flags                   vkFlags
	DepthClampEnable        vkBool32
	RasterizerDiscardEnable vkBool32
	PolygonMode             uint32
	CullMode                vkFlags
	FrontFace               uint32
	DepthBiasEnable         vkBool32
	DepthBiasConstantFactor float32
	DepthBiasClamp          float32
	DepthBiasSlopeFactor    float32
	LineWidth               float32
}

type vkPipelineMultisampleStateCreateInfo struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 vkFlags
	RasterizationSamples  vkFlags
	SampleShadingEnable   vkBool32
	MinSampleShading      float32
	PSampleMask           uintptr
	AlphaToCoverageEnable vkBool32
	AlphaToOneEnable      vkBool32
}

type vkStencilOpState struct {
	FailOp      uint32
	PassOp      uint32
	DepthFailOp uint32
	CompareOp   uint32
	CompareMask uint32
	WriteMask   uint32
	Reference   uint32
}

type vkPipelineDepthStencilStateCreateInfo struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 vkFlags
	DepthTestEnable       vkBool32
	DepthWriteEnable      vkBool32
	DepthCompareOp        uint32
	DepthBoundsTestEnable vkBool32
	StencilTestEnable     vkBool32
	Front                 vkStencilOpState
	Back                  vkStencilOpState
	MinDepthBounds        float32
	MaxDepthBounds        float32
}

type vkPipelineColorBlendAttachmentState struct {
	BlendEnable         vkBool32
	SrcColorBlendFactor uint32
	DstColorBlendFactor uint32
	ColorBlendOp        uint32
	SrcAlphaBlendFactor uint32
	DstAlphaBlendFactor uint32
	AlphaBlendOp        uint32
	ColorWriteMask      vkFlags
}

type vkPipelineColorBlendStateCreateInfo struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	Flags           vkFlags
	LogicOpEnable   vkBool32
	LogicOp         uint32
	AttachmentCount uint32
	PAttachments    *vkPipelineColorBlendAttachmentState
	BlendConstants  [4]float32
}

type vkPipelineDynamicStateCreateInfo struct {
	SType             uint32
	_                 uint32
	PNext             uintptr
	Flags             vkFlags
	DynamicStateCount uint32
	PDynamicStates    *uint32
}

type vkPipelineRenderingCreateInfo struct {
	SType                   uint32
	_                       uint32
	PNext                   uintptr
	ViewMask                uint32
	ColorAttachmentCount    uint32
	PColorAttachmentFormats *uint32
	DepthAttachmentFormat   uint32
	StencilAttachmentFormat uint32
}

type vkGraphicsPipelineCreateInfo struct {
	SType               uint32
	_                   uint32
	PNext               uintptr
	Flags               vkFlags
	StageCount          uint32
	PStages             *vkPipelineShaderStageCreateInfo
	PVertexInputState   *vkPipelineVertexInputStateCreateInfo
	PInputAssemblyState *vkPipelineInputAssemblyStateCreateInfo
	PTessellationState  uintptr
	PViewportState      *vkPipelineViewportStateCreateInfo
	PRasterizationState *vkPipelineRasterizationStateCreateInfo
	PMultisampleState   *vkPipelineMultisampleStateCreateInfo
	PDepthStencilState  *vkPipelineDepthStencilStateCreateInfo
	PColorBlendState    *vkPipelineColorBlendStateCreateInfo
	PDynamicState       *vkPipelineDynamicStateCreateInfo
	Layout              vkPipelineLayout
	RenderPass          uint64
	Subpass             uint32
	_                   uint32
	BasePipelineHandle  vkPipeline
	BasePipelineIndex   int32
	_                   uint32
}

type vkComputePipelineCreateInfo struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	Flags              vkFlags
	_                  uint32
	Stage              vkPipelineShaderStageCreateInfo
	Layout             vkPipelineLayout
	BasePipelineHandle vkPipeline
	BasePipelineIndex  int32
	_                  uint32
}

type vkDrawIndirectCommand struct {
	VertexCount   uint32
	InstanceCount uint32
	FirstVertex   uint32
	FirstInstance uint32
}

type vkCommandPoolCreateInfo struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            vkFlags
	QueueFamilyIndex uint32
}

type vkCommandBufferAllocateInfo struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	CommandPool        vkCommandPool
	Level              uint32
	CommandBufferCount uint32
}

type vkCommandBufferBeginInfo struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            vkFlags
	_                uint32
	PInheritanceInfo uintptr
}

type vkClearColorValue struct {
	Float32 [4]float32
}

type vkClearAttachment struct {
	AspectMask      vkFlags
	ColorAttachment uint32
	ClearValue      [16]byte
}

type vkClearRect struct {
	Rect           vkRect2D
	BaseArrayLayer uint32
	LayerCount     uint32
}

type vkClearDepthStencilValue struct {
	Depth   float32
	Stencil uint32
	_       [8]byte // matches 16-byte VkClearValue union size
}

type vkRenderingAttachmentInfo struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	ImageView          vkImageView
	ImageLayout        uint32
	ResolveMode        uint32
	ResolveImageView   vkImageView
	ResolveImageLayout uint32
	LoadOp             uint32
	StoreOp            uint32
	ClearValue         [16]byte
	_                  uint32
}

type vkRenderingInfo struct {
	SType                uint32
	_                    uint32
	PNext                uintptr
	Flags                vkFlags
	RenderArea           vkRect2D
	LayerCount           uint32
	ViewMask             uint32
	ColorAttachmentCount uint32
	PColorAttachments    *vkRenderingAttachmentInfo
	PDepthAttachment     *vkRenderingAttachmentInfo
	PStencilAttachment   *vkRenderingAttachmentInfo
}

type vkBufferMemoryBarrier struct {
	SType               uint32
	_                   uint32
	PNext               uintptr
	SrcAccessMask       vkFlags
	DstAccessMask       vkFlags
	SrcQueueFamilyIndex uint32
	DstQueueFamilyIndex uint32
	Buffer              vkBuffer
	Offset              vkDeviceSize
	Size                vkDeviceSize
}

type vkImageMemoryBarrier struct {
	SType               uint32
	_                   uint32
	PNext               uintptr
	SrcAccessMask       vkFlags
	DstAccessMask       vkFlags
	OldLayout           uint32
	NewLayout           uint32
	SrcQueueFamilyIndex uint32
	DstQueueFamilyIndex uint32
	Image               vkImage
	SubresourceRange    vkImageSubresourceRange
	_                   uint32
}

type vkBufferImageCopy struct {
	BufferOffset      vkDeviceSize
	BufferRowLength   uint32
	BufferImageHeight uint32
	ImageSubresource  vkImageSubresourceLayers
	ImageOffset       vkOffset3D
	ImageExtent       vkExtent3D
}

type vkImageCopy struct {
	SrcSubresource vkImageSubresourceLayers
	SrcOffset      vkOffset3D
	DstSubresource vkImageSubresourceLayers
	DstOffset      vkOffset3D
	Extent         vkExtent3D
}

type vkSubmitInfo struct {
	SType                uint32
	_                    uint32
	PNext                uintptr
	WaitSemaphoreCount   uint32
	_                    uint32
	PWaitSemaphores      *vkSemaphore
	PWaitDstStageMask    *vkFlags
	CommandBufferCount   uint32
	_                    uint32
	PCommandBuffers      *vkCommandBuffer
	SignalSemaphoreCount uint32
	_                    uint32
	PSignalSemaphores    *vkSemaphore
}

type vkPresentInfoKHR struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	WaitSemaphoreCount uint32
	_                  uint32
	PWaitSemaphores    *vkSemaphore
	SwapchainCount     uint32
	_                  uint32
	PSwapchains        *vkSwapchainKHR
	PImageIndices      *uint32
	PResults           *vkResult
}

type vkRectLayerKHR struct {
	Offset vkOffset2D
	Extent vkExtent2D
	Layer  uint32
}

type vkPresentRegionKHR struct {
	RectangleCount uint32
	_              uint32
	PRectangles    *vkRectLayerKHR
}

type vkPresentRegionsKHR struct {
	SType          uint32
	_              uint32
	PNext          uintptr
	SwapchainCount uint32
	_              uint32
	PRegions       *vkPresentRegionKHR
}

type vkSemaphoreCreateInfo struct {
	SType uint32
	_     uint32
	PNext uintptr
	Flags vkFlags
	_     uint32
}

type vkFenceCreateInfo struct {
	SType uint32
	_     uint32
	PNext uintptr
	Flags vkFlags
	_     uint32
}

type vkXlibSurfaceCreateInfoKHR struct {
	SType  uint32
	_      uint32
	PNext  uintptr
	Flags  vkFlags
	_      uint32
	Dpy    uintptr
	Window uintptr
}

type vkWaylandSurfaceCreateInfoKHR struct {
	SType   uint32
	_       uint32
	PNext   uintptr
	Flags   vkFlags
	_       uint32
	Display uintptr
	Surface uintptr
}

type vkMetalSurfaceCreateInfoEXT struct {
	SType  uint32
	_      uint32
	PNext  uintptr
	Flags  vkFlags
	_      uint32
	PLayer uintptr
}

type vkSurfaceCapabilitiesKHR struct {
	MinImageCount           uint32
	MaxImageCount           uint32
	CurrentExtent           vkExtent2D
	MinImageExtent          vkExtent2D
	MaxImageExtent          vkExtent2D
	MaxImageArrayLayers     uint32
	SupportedTransforms     vkFlags
	CurrentTransform        vkFlags
	SupportedCompositeAlpha vkFlags
	SupportedUsageFlags     vkFlags
}

type vkSurfaceFormatKHR struct {
	Format     uint32
	ColorSpace uint32
}

type vkSwapchainCreateInfoKHR struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 vkFlags
	_                     uint32
	Surface               vkSurfaceKHR
	MinImageCount         uint32
	ImageFormat           uint32
	ImageColorSpace       uint32
	ImageExtent           vkExtent2D
	ImageArrayLayers      uint32
	ImageUsage            vkFlags
	ImageSharingMode      uint32
	QueueFamilyIndexCount uint32
	_                     uint32
	PQueueFamilyIndices   *uint32
	PreTransform          vkFlags
	CompositeAlpha        vkFlags
	PresentMode           uint32
	Clipped               vkBool32
	OldSwapchain          vkSwapchainKHR
}

type vkDebugUtilsMessengerCreateInfoEXT struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	Flags           vkFlags
	MessageSeverity vkFlags
	MessageType     vkFlags
	PfnUserCallback uintptr
	PUserData       uintptr
}

type vkDebugUtilsMessengerCallbackDataEXT struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            vkFlags
	_                uint32
	PMessageIdName   *byte
	MessageIdNumber  int32
	_                uint32
	PMessage         *byte
	QueueLabelCount  uint32
	_                uint32
	PQueueLabels     uintptr
	CmdBufLabelCount uint32
	_                uint32
	PCmdBufLabels    uintptr
	ObjectCount      uint32
	_                uint32
	PObjects         uintptr
}

type vkExternalMemoryImageCreateInfo struct {
	SType       uint32
	_           uint32
	PNext       uintptr
	HandleTypes uint32
	_           uint32
}

type vkImportMemoryFdInfoKHR struct {
	SType      uint32
	_          uint32
	PNext      uintptr
	HandleType uint32
	Fd         int32
}

type vkSubresourceLayout struct {
	Offset     vkDeviceSize
	Size       vkDeviceSize
	RowPitch   vkDeviceSize
	ArrayPitch vkDeviceSize
	DepthPitch vkDeviceSize
}

type vkImageDrmFormatModifierExplicitCreateInfoEXT struct {
	SType                       uint32
	_                           uint32
	PNext                       uintptr
	DrmFormatModifier           uint64
	DrmFormatModifierPlaneCount uint32
	_                           uint32
	PPlaneLayouts               *vkSubresourceLayout
}

var _ = unsafe.Sizeof(vkGraphicsPipelineCreateInfo{})
