package d3d11

// FrameUniforms holds per-frame viewport and parameter table uniforms (48 B, 16-byte aligned).
type FrameUniforms struct {
	ViewportW    float32
	ViewportH    float32
	Scale        float32
	ParamCount   uint32
	ClipCount    uint32
	BrushCount   uint32
	ImageIsA8    uint32
	Flags        uint32
	PassOriginX  float32
	PassOriginY  float32
	StopCount    uint32
	Xform3DCount uint32
}

// BlurUniforms holds per-pass B5 Dual-Kawase blur and backdrop composite uniforms (112 B, 16-byte aligned).
type BlurUniforms struct {
	BoundsPx    [4]float32
	RadiiPx     [4]float32
	Tint        [4]float32
	TexelX      float32
	TexelY      float32
	RadiusPx    float32
	Opacity     float32
	HasTint     uint32
	LayerID     uint32
	Scale       float32
	ClipCount   uint32
	Aux0        float32
	Aux1        float32
	Aux2        float32
	Flags       uint32
	ColorFilter [4]float32
}

// CustomPassUniforms holds per-pass 128-byte uniforms for vs_custom_pass (b2).
type CustomPassUniforms struct {
	RectPx  [4]float32
	VpPx    [4]float32
	RadiiPx [4]float32
	Color   [4]float32
	U0      [4]float32
	U1      [4]float32
	U2      [4]float32
	UVRect  [4]float32
}

// GUID is a Windows COM interface or class identifier (16 B).
type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// COM interface GUIDs from Windows SDK headers (dxgi.h, dxgi1_2.h, dxgi1_3.h, dxgi1_5.h, d3d11.h, d3d11_1.h, dcomp.h).
var (
	IID_IDXGIResource        = GUID{0x035f3ab4, 0x482e, 0x4e50, [8]byte{0xb4, 0x1f, 0x8a, 0x7f, 0x8b, 0xd8, 0x96, 0x0b}}
	IID_IDXGIResource1       = GUID{0x30961379, 0x4609, 0x4a41, [8]byte{0x99, 0x8e, 0x54, 0xfe, 0x56, 0x7e, 0xe0, 0xc1}}
	IID_IDXGIKeyedMutex      = GUID{0x9d8e1289, 0xd7b3, 0x465f, [8]byte{0x81, 0x26, 0x25, 0x0e, 0x34, 0x9a, 0xf8, 0x5d}}
	IID_IDXGIDevice          = GUID{0x54ec77fa, 0x1377, 0x44e6, [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	IID_IDXGIDevice3         = GUID{0x6007896c, 0x3244, 0x4afd, [8]byte{0xbf, 0x18, 0xa6, 0xd3, 0xbe, 0xda, 0x50, 0x23}}
	IID_IDXGIDevice4         = GUID{0x95b4f95f, 0xd8da, 0x4ca4, [8]byte{0x9e, 0xe6, 0x3b, 0x76, 0xd5, 0x96, 0x8a, 0x10}}
	IID_IDXGIAdapter         = GUID{0x2411e7e1, 0x12ac, 0x4ccf, [8]byte{0xbd, 0x14, 0x97, 0x98, 0xe8, 0x53, 0x4d, 0xc0}}
	IID_IDXGIFactory2        = GUID{0x50c83a1c, 0xe072, 0x4c48, [8]byte{0x87, 0xb0, 0x36, 0x30, 0xfa, 0x36, 0xa6, 0xd0}}
	IID_IDXGISwapChain1      = GUID{0x790a45f7, 0x0d42, 0x4876, [8]byte{0x98, 0x3a, 0x0a, 0x55, 0xcf, 0xe6, 0xf4, 0xaa}}
	IID_IDXGISwapChain2      = GUID{0xa8be2ac4, 0x199f, 0x4946, [8]byte{0xb3, 0x31, 0x79, 0x59, 0x9f, 0xb9, 0x8d, 0xe7}}
	IID_ID3D11Texture2D      = GUID{0x6f15aaf2, 0xd208, 0x4e89, [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	IID_ID3D11Device1        = GUID{0xa04bfb29, 0x08ef, 0x43d6, [8]byte{0xa4, 0x9c, 0xa9, 0xbd, 0xbd, 0xcb, 0xe6, 0x86}}
	IID_ID3D11DeviceContext1 = GUID{0xbb2c6faa, 0xb5fb, 0x4082, [8]byte{0x8e, 0x6b, 0x38, 0x8b, 0x8c, 0xfa, 0x90, 0xe1}}
	IID_IDCompositionDevice  = GUID{0xc37ea93a, 0xe7aa, 0x450d, [8]byte{0xb1, 0x6f, 0x97, 0x46, 0xcb, 0x04, 0x07, 0xf3}}
	IID_IDCompositionVisual  = GUID{0x4d93059d, 0x097b, 0x4651, [8]byte{0x9a, 0x60, 0xf0, 0xf2, 0x51, 0x16, 0xe2, 0xf3}}
	IID_IDCompositionTarget  = GUID{0xeacdd04c, 0x117e, 0x4e17, [8]byte{0x88, 0xf4, 0xd1, 0xb1, 0x2b, 0x0e, 0x3d, 0x89}}
)

// COM vtable slot indices from Windows SDK headers (unknwn.h, d3d11.h, d3d11_1.h, dxgi*.h, dcomp.h).
const (
	// IUnknown
	vtblIUnknownQueryInterface = 0
	vtblIUnknownAddRef         = 1
	vtblIUnknownRelease        = 2

	// IDXGIObject (inherits IUnknown)
	vtblIDXGIObjectGetParent = 6

	// IDXGIAdapter (inherits IDXGIObject)
	vtblIDXGIAdapterGetDesc = 8

	// IDXGIDevice (inherits IDXGIObject)
	vtblIDXGIDeviceGetAdapter = 7

	// IDXGIDevice3 (inherits IDXGIDevice2 -> IDXGIDevice1 -> IDXGIDevice)
	// IDXGIDevice1: SetMaximumFrameLatency=12, GetMaximumFrameLatency=13
	// IDXGIDevice2: OfferResources=14, ReclaimResources=15, EnqueueSetEvent=16
	vtblIDXGIDevice3Trim = 17

	// IDXGIDevice4 (inherits IDXGIDevice3)
	vtblIDXGIDevice4OfferResources1   = 18
	vtblIDXGIDevice4ReclaimResources1 = 19

	// IDXGIFactory (inherits IDXGIObject)
	vtblIDXGIFactoryMakeWindowAssociation = 8

	// IDXGIFactory2 (inherits IDXGIFactory1 -> IDXGIFactory)
	vtblIDXGIFactory2CreateSwapChainForHwnd        = 15
	vtblIDXGIFactory2CreateSwapChainForComposition = 24

	// IDXGISwapChain (inherits IDXGIDeviceSubObject -> IDXGIObject)
	vtblIDXGISwapChainPresent       = 8
	vtblIDXGISwapChainGetBuffer     = 9
	vtblIDXGISwapChainResizeBuffers = 13

	// IDXGISwapChain1 (inherits IDXGISwapChain)
	vtblIDXGISwapChain1GetDesc1 = 18
	vtblIDXGISwapChain1Present1 = 22

	// IDXGISwapChain2 (inherits IDXGISwapChain1)
	vtblIDXGISwapChain2SetMaximumFrameLatency        = 31
	vtblIDXGISwapChain2GetMaximumFrameLatency        = 32
	vtblIDXGISwapChain2GetFrameLatencyWaitableObject = 33

	// IDXGIKeyedMutex (inherits IDXGIDeviceSubObject -> IDXGIObject -> IUnknown)
	vtblIDXGIKeyedMutexAcquireSync = 8
	vtblIDXGIKeyedMutexReleaseSync = 9

	// ID3D11Device (inherits IUnknown)
	vtblID3D11DeviceCreateBuffer             = 3
	vtblID3D11DeviceCreateTexture2D          = 5
	vtblID3D11DeviceCreateShaderResourceView = 7
	vtblID3D11DeviceCreateRenderTargetView   = 9
	vtblID3D11DeviceCreateDepthStencilView   = 10
	vtblID3D11DeviceCreateInputLayout        = 11
	vtblID3D11DeviceCreateVertexShader       = 12
	vtblID3D11DeviceCreatePixelShader        = 15
	vtblID3D11DeviceCreateBlendState         = 20
	vtblID3D11DeviceCreateDepthStencilState  = 21
	vtblID3D11DeviceCreateRasterizerState    = 22
	vtblID3D11DeviceCreateSamplerState       = 23
	vtblID3D11DeviceOpenSharedResource       = 28
	vtblID3D11DeviceCheckFeatureSupport      = 33
	vtblID3D11DeviceGetDeviceRemovedReason   = 39
	vtblID3D11DeviceGetImmediateContext      = 40

	// ID3D11Device1 (inherits ID3D11Device)
	vtblID3D11Device1OpenSharedResource1 = 48

	// ID3D11Texture2D (inherits ID3D11Resource -> ID3D11DeviceChild -> IUnknown)
	vtblID3D11Texture2DGetDesc = 10

	// ID3D11DeviceContext (inherits ID3D11DeviceChild [slots 3..6] -> IUnknown [slots 0..2];
	// ends at FinishCommandList = 114).
	vtblID3D11DeviceContextVSSetConstantBuffers   = 7
	vtblID3D11DeviceContextPSSetShaderResources   = 8
	vtblID3D11DeviceContextPSSetShader            = 9
	vtblID3D11DeviceContextPSSetSamplers          = 10
	vtblID3D11DeviceContextVSSetShader            = 11
	vtblID3D11DeviceContextDraw                   = 13
	vtblID3D11DeviceContextMap                    = 14
	vtblID3D11DeviceContextUnmap                  = 15
	vtblID3D11DeviceContextPSSetConstantBuffers   = 16
	vtblID3D11DeviceContextIASetInputLayout       = 17
	vtblID3D11DeviceContextIASetVertexBuffers     = 18
	vtblID3D11DeviceContextDrawInstanced          = 21
	vtblID3D11DeviceContextIASetPrimitiveTopology = 24
	vtblID3D11DeviceContextVSSetShaderResources   = 25
	vtblID3D11DeviceContextOMSetRenderTargets     = 33
	vtblID3D11DeviceContextOMSetBlendState        = 35
	vtblID3D11DeviceContextOMSetDepthStencilState = 36
	vtblID3D11DeviceContextRSSetState             = 43
	vtblID3D11DeviceContextRSSetViewports         = 44
	vtblID3D11DeviceContextRSSetScissorRects      = 45
	vtblID3D11DeviceContextCopySubresourceRegion  = 46
	vtblID3D11DeviceContextCopyResource           = 47
	vtblID3D11DeviceContextUpdateSubresource      = 48
	vtblID3D11DeviceContextClearRenderTargetView  = 50
	vtblID3D11DeviceContextClearState             = 110
	vtblID3D11DeviceContextFlush                  = 111

	// ID3D11DeviceContext1 (inherits ID3D11DeviceContext, starting at slot 115 in d3d11_1.h):
	//   115: CopySubresourceRegion1
	//   116: UpdateSubresource1
	//   117: DiscardResource
	//   118: DiscardView
	//   119..124: {VS,HS,DS,GS,PS,CS}SetConstantBuffers1
	//   125..130: {VS,HS,DS,GS,PS,CS}GetConstantBuffers1
	//   131: SwapDeviceContextState
	//   132: ClearView
	//   133: DiscardView1
	vtblID3D11DeviceContext1DiscardView = 118
	vtblID3D11DeviceContext1ClearView   = 132

	// ID3DBlob (inherits IUnknown)
	vtblID3DBlobGetBufferPointer = 3
	vtblID3DBlobGetBufferSize    = 4

	// IDCompositionDevice (inherits IUnknown)
	vtblIDCompositionDeviceCommit              = 3
	vtblIDCompositionDeviceCreateTargetForHwnd = 6
	vtblIDCompositionDeviceCreateVisual        = 7
	vtblIDCompositionDeviceCheckDeviceState    = 26

	// IDCompositionTarget (inherits IUnknown)
	vtblIDCompositionTargetSetRoot = 3

	// IDCompositionVisual (inherits IUnknown)
	vtblIDCompositionVisualSetContent = 15
)

// DXGI & D3D11 constants from Windows SDK headers.
const (
	// DXGI_FORMAT
	dxgiFormatUnknown        = 0
	dxgiFormatR8G8R8A8Unorm  = 28
	dxgiFormatR32Uint        = 42
	dxgiFormatD24UnormS8Uint = 45
	dxgiFormatR8G8Unorm      = 49
	dxgiFormatR8Unorm        = 61
	dxgiFormatB8G8R8A8Unorm  = 87
	dxgiFormatNV12           = 103

	// DXGI_USAGE
	dxgiUsageShaderInput        = 0x10
	dxgiUsageRenderTargetOutput = 0x20

	// DXGI_SCALING
	dxgiScalingStretch = 0

	// DXGI_SWAP_EFFECT
	dxgiSwapEffectFlipSequential = 4

	// DXGI_ALPHA_MODE
	dxgiAlphaModeUnspecified   = 0
	dxgiAlphaModePremultiplied = 1
	dxgiAlphaModeIgnore        = 3

	// DXGI_SWAP_CHAIN_FLAG
	dxgiSwapChainFlagFrameLatencyWaitableObject = 0x40

	// DXGI_MWA
	dxgiMWANoAltEnter = 1 << 1

	// DXGI_OFFER_RESOURCE_PRIORITY / FLAGS / RECLAIM_RESULTS (dxgi1_2.h, dxgi1_5.h)
	dxgiOfferResourcePriorityLow          = 1
	dxgiOfferResourcePriorityNormal       = 2
	dxgiOfferResourcePriorityHigh         = 3
	dxgiOfferResourceFlagAllowDecommit    = 0x1
	dxgiReclaimResourceResultOK           = 0
	dxgiReclaimResourceResultDiscarded    = 1
	dxgiReclaimResourceResultNotCommitted = 2

	// D3D11_USAGE
	d3d11UsageDefault   = 0
	d3d11UsageImmutable = 1
	d3d11UsageDynamic   = 2
	d3d11UsageStaging   = 3

	// D3D11_BIND_FLAG
	d3d11BindVertexBuffer   = 0x1
	d3d11BindConstantBuffer = 0x4
	d3d11BindShaderResource = 0x8
	d3d11BindRenderTarget   = 0x20
	d3d11BindDepthStencil   = 0x40

	// D3D11_CPU_ACCESS_FLAG
	d3d11CPUAccessWrite = 0x10000
	d3d11CPUAccessRead  = 0x20000

	// D3D11_RESOURCE_MISC_FLAG
	d3d11ResourceMiscShared           = 0x2
	d3d11ResourceMiscBufferStructured = 0x40
	d3d11ResourceMiscSharedKeyedMutex = 0x100
	d3d11ResourceMiscSharedNTHandle   = 0x800

	// D3D11_MAP
	d3d11MapRead             = 1
	d3d11MapWriteDiscard     = 4
	d3d11MapWriteNoOverwrite = 5

	// D3D11_INPUT_CLASSIFICATION
	d3d11InputPerVertexData   = 0
	d3d11InputPerInstanceData = 1

	// D3D11_FEATURE (d3d11.h)
	d3d11FeatureD3D11Options  = 5
	d3d11FeatureD3D11Options2 = 14

	// D3D11_SRV_DIMENSION
	d3d11SRVDimensionBuffer    = 1
	d3d11SRVDimensionTexture2D = 4

	// D3D11_RTV_DIMENSION
	d3d11RTVDimensionTexture2D = 4

	// D3D11_DSV_DIMENSION
	d3d11DSVDimensionTexture2D = 3

	// D3D11_PRIMITIVE_TOPOLOGY
	d3d11PrimitiveTopologyTriangleList  = 4
	d3d11PrimitiveTopologyTriangleStrip = 5

	// D3D11_BLEND
	d3d11BlendZero         = 1
	d3d11BlendOne          = 2
	d3d11BlendSrcAlpha     = 5
	d3d11BlendInvSrcAlpha  = 6
	d3d11BlendSrc1Color    = 16
	d3d11BlendInvSrc1Color = 17
	d3d11BlendSrc1Alpha    = 18
	d3d11BlendInvSrc1Alpha = 19

	// D3D11_BLEND_OP
	d3d11BlendOpAdd = 1

	// D3D11_COLOR_WRITE_ENABLE
	d3d11ColorWriteEnableAll = 0x0F

	// D3D11_COMPARISON_FUNC
	d3d11ComparisonNever  = 1
	d3d11ComparisonEqual  = 3
	d3d11ComparisonAlways = 8

	// D3D11_STENCIL_OP
	d3d11StencilOpKeep    = 1
	d3d11StencilOpZero    = 2
	d3d11StencilOpReplace = 3

	// D3D11_FILL_MODE / D3D11_CULL_MODE
	d3d11FillSolid = 3
	d3d11CullNone  = 1

	// D3D11_FILTER / D3D11_TEXTURE_ADDRESS_MODE
	d3d11FilterMinMagMipPoint  = 0x0
	d3d11FilterMinMagMipLinear = 0x15
	d3d11TextureAddressClamp   = 3

	// D3DCOMPILE flags
	d3dCompileEnableStrictness   = 1 << 11
	d3dCompileOptimizationLevel3 = 1 << 15

	// DXGI status / error HRESULTs
	dxgiStatusOccluded           = 0x087A0001
	dxgiErrorDeviceRemoved       = 0x887A0005
	dxgiErrorDeviceHung          = 0x887A0006
	dxgiErrorDeviceReset         = 0x887A0007
	dxgiErrorWasStillDrawing     = 0x887A000A
	dxgiErrorDriverInternalError = 0x887A0020

	// Win32 WaitForSingleObjectEx results
	waitObject0 = 0x0
	waitTimeout = 0x102
)

// IsDeviceRemoved reports whether hr indicates DXGI device removal, hang, reset,
// or internal driver failure requiring device recreation.
func IsDeviceRemoved(hr uintptr) bool {
	switch uint32(hr) {
	case dxgiErrorDeviceRemoved, dxgiErrorDeviceHung, dxgiErrorDeviceReset, dxgiErrorDriverInternalError:
		return true
	default:
		return false
	}
}

// DXGI_RATIONAL represents a rational number for display refresh rates.
type DXGI_RATIONAL struct {
	Numerator   uint32
	Denominator uint32
}

// DXGI_SAMPLE_DESC describes multi-sampling parameters for a resource.
type DXGI_SAMPLE_DESC struct {
	Count   uint32
	Quality uint32
}

// DXGI_RGBA represents a 4-component floating-point RGBA color.
type DXGI_RGBA struct {
	R float32
	G float32
	B float32
	A float32
}

// DXGI_SWAP_CHAIN_DESC1 describes a DXGI 1.2+ swap chain (48 B).
type DXGI_SWAP_CHAIN_DESC1 struct {
	Width       uint32
	Height      uint32
	Format      uint32
	Stereo      int32
	SampleDesc  DXGI_SAMPLE_DESC
	BufferUsage uint32
	BufferCount uint32
	Scaling     uint32
	SwapEffect  uint32
	AlphaMode   uint32
	Flags       uint32
}

// DXGI_PRESENT_PARAMETERS describes dirty rectangles and scroll info for Present1 (32 B on 64-bit).
type DXGI_PRESENT_PARAMETERS struct {
	DirtyRectsCount uint32
	PDirtyRects     uintptr
	PScrollRect     uintptr
	PScrollOffset   uintptr
}

// D3D11_BUFFER_DESC describes a Direct3D 11 buffer resource (24 B).
type D3D11_BUFFER_DESC struct {
	ByteWidth           uint32
	Usage               uint32
	BindFlags           uint32
	CPUAccessFlags      uint32
	MiscFlags           uint32
	StructureByteStride uint32
}

// D3D11_SUBRESOURCE_DATA specifies data for initializing a subresource (16 B on 64-bit).
type D3D11_SUBRESOURCE_DATA struct {
	PSysMem          uintptr
	SysMemPitch      uint32
	SysMemSlicePitch uint32
}

// D3D11_TEXTURE2D_DESC describes a 2D texture (44 B).
type D3D11_TEXTURE2D_DESC struct {
	Width          uint32
	Height         uint32
	MipLevels      uint32
	ArraySize      uint32
	Format         uint32
	SampleDesc     DXGI_SAMPLE_DESC
	Usage          uint32
	BindFlags      uint32
	CPUAccessFlags uint32
	MiscFlags      uint32
}

// D3D11_SHADER_RESOURCE_VIEW_DESC describes a shader-resource view (24 B).
type D3D11_SHADER_RESOURCE_VIEW_DESC struct {
	Format        uint32
	ViewDimension uint32
	Params        [4]uint32
}

// D3D11_RENDER_TARGET_VIEW_DESC describes a render-target view (20 B).
type D3D11_RENDER_TARGET_VIEW_DESC struct {
	Format        uint32
	ViewDimension uint32
	Params        [3]uint32
}

// D3D11_DEPTH_STENCIL_VIEW_DESC describes a depth-stencil view (24 B).
type D3D11_DEPTH_STENCIL_VIEW_DESC struct {
	Format        uint32
	ViewDimension uint32
	Flags         uint32
	Params        [3]uint32
}

// D3D11_VIEWPORT defines the dimensions of a viewport (24 B).
type D3D11_VIEWPORT struct {
	TopLeftX float32
	TopLeftY float32
	Width    float32
	Height   float32
	MinDepth float32
	MaxDepth float32
}

// D3D11_RECT defines a 2D pixel rectangle matching Win32 RECT (16 B).
type D3D11_RECT struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// D3D11_BOX defines a 3D subresource box (24 B).
type D3D11_BOX struct {
	Left   uint32
	Top    uint32
	Front  uint32
	Right  uint32
	Bottom uint32
	Back   uint32
}

// D3D11_RENDER_TARGET_BLEND_DESC describes the blend state for one render target (32 B).
type D3D11_RENDER_TARGET_BLEND_DESC struct {
	BlendEnable           int32
	SrcBlend              uint32
	DestBlend             uint32
	BlendOp               uint32
	SrcBlendAlpha         uint32
	DestBlendAlpha        uint32
	BlendOpAlpha          uint32
	RenderTargetWriteMask uint8
}

// D3D11_BLEND_DESC describes the blend state across 8 render targets (264 B).
type D3D11_BLEND_DESC struct {
	AlphaToCoverageEnable  int32
	IndependentBlendEnable int32
	RenderTarget           [8]D3D11_RENDER_TARGET_BLEND_DESC
}

// D3D11_DEPTH_STENCILOP_DESC describes stencil operations based on test results (16 B).
type D3D11_DEPTH_STENCILOP_DESC struct {
	StencilFailOp      uint32
	StencilDepthFailOp uint32
	StencilPassOp      uint32
	StencilFunc        uint32
}

// D3D11_DEPTH_STENCIL_DESC describes depth-stencil state (52 B).
type D3D11_DEPTH_STENCIL_DESC struct {
	DepthEnable      int32
	DepthWriteMask   uint32
	DepthFunc        uint32
	StencilEnable    int32
	StencilReadMask  uint8
	StencilWriteMask uint8
	FrontFace        D3D11_DEPTH_STENCILOP_DESC
	BackFace         D3D11_DEPTH_STENCILOP_DESC
}

// D3D11_RASTERIZER_DESC describes rasterizer state (40 B).
type D3D11_RASTERIZER_DESC struct {
	FillMode              uint32
	CullMode              uint32
	FrontCounterClockwise int32
	DepthBias             int32
	DepthBiasClamp        float32
	SlopeScaledDepthBias  float32
	DepthClipEnable       int32
	ScissorEnable         int32
	MultisampleEnable     int32
	AntialiasedLineEnable int32
}

// D3D11_SAMPLER_DESC describes texture sampler state (52 B).
type D3D11_SAMPLER_DESC struct {
	Filter         uint32
	AddressU       uint32
	AddressV       uint32
	AddressW       uint32
	MipLODBias     float32
	MaxAnisotropy  uint32
	ComparisonFunc uint32
	BorderColor    [4]float32
	MinLOD         float32
	MaxLOD         float32
}

// D3D11_MAPPED_SUBRESOURCE provides access to mapped subresource data (16 B on 64-bit).
type D3D11_MAPPED_SUBRESOURCE struct {
	PData      uintptr
	RowPitch   uint32
	DepthPitch uint32
}

// D3D11_INPUT_ELEMENT_DESC describes a single vertex/instance input element (32 B on 64-bit).
type D3D11_INPUT_ELEMENT_DESC struct {
	SemanticName         uintptr
	SemanticIndex        uint32
	Format               uint32
	InputSlot            uint32
	AlignedByteOffset    uint32
	InputSlotClass       uint32
	InstanceDataStepRate uint32
}

// D3D11_FEATURE_DATA_D3D11_OPTIONS describes D3D11.1 driver feature support (56 B).
type D3D11_FEATURE_DATA_D3D11_OPTIONS struct {
	OutputMergerLogicOp                    int32
	UAVOnlyRenderingForcedSampleCount      int32
	DiscardAPIsSeenByDriver                int32
	FlagsForUpdateAndCopySeenByDriver      int32
	ClearView                              int32
	CopyWithOverlap                        int32
	ConstantBufferPartialUpdate            int32
	ConstantBufferOffsetting               int32
	MapNoOverwriteOnDynamicConstantBuffer  int32
	MapNoOverwriteOnDynamicBufferSRV       int32
	MultisampleRTVWithForcedSampleCountOne int32
	SAD4ShaderInstructions                 int32
	ExtendedDoublesShaderInstructions      int32
	ExtendedResourceSharing                int32
}

// D3D11_FEATURE_DATA_D3D11_OPTIONS2 describes D3D11.3 driver feature support (32 B).
type D3D11_FEATURE_DATA_D3D11_OPTIONS2 struct {
	PSSpecifiedStencilRefSupported int32
	TypedUAVLoadAdditionalFormats  int32
	ROVsSupported                  int32
	ConservativeRasterizationTier  uint32
	TiledResourcesTier             uint32
	MapOnDefaultTextures           int32
	StandardSwizzle                int32
	UnifiedMemoryArchitecture      int32
}
