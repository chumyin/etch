//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
)

type customPSOKey struct {
	regID       uint64
	matID       uint16
	matGen      uint32
	colorFmt    uint32
	stencilMode uint8
	depthMode   uint8
	blendMode   gpu.MaterialBlendMode
	isPass      bool
}

func (d *Device) releaseCustomPSOs() {
	if d == nil {
		return
	}
	d.customPSOMu.Lock()
	for _, p := range d.customPSOs {
		if p != 0 {
			vkCall3NoPtr(d.dp.destroyPipeline, d.dev, uintptr(p), 0)
		}
	}
	clear(d.customPSOs)
	if d.vsCustomMod != 0 {
		vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(d.vsCustomMod), 0)
		d.vsCustomMod = 0
	}
	if d.vsCustomPassMod != 0 {
		vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(d.vsCustomPassMod), 0)
		d.vsCustomPassMod = 0
	}
	d.customPSOMu.Unlock()
}

func (d *Device) customPipeline(entry gpu.MaterialEntry, colorFmt uint32, stencilMode, depthMode uint8) (vkPipeline, error) {
	return d.customPipelineMode(entry, colorFmt, stencilMode, depthMode, false)
}

func (d *Device) customPassPipeline(entry gpu.MaterialEntry, colorFmt uint32, stencilMode, depthMode uint8) (vkPipeline, error) {
	return d.customPipelineMode(entry, colorFmt, stencilMode, depthMode, true)
}

func (d *Device) customPipelineMode(entry gpu.MaterialEntry, colorFmt uint32, stencilMode, depthMode uint8, isPass bool) (vkPipeline, error) {
	if d == nil || d.closed.Load() || entry.ID == 0 {
		return 0, fmt.Errorf("vulkan: customPipeline called on closed device or invalid material")
	}
	spv := entry.Desc.SPIRV
	if len(spv) == 0 {
		return 0, nil
	}
	if len(spv) < 4 || len(spv)%4 != 0 {
		return 0, fmt.Errorf("vulkan: invalid custom SPIR-V bytecode length %d for material %q", len(spv), entry.Desc.Name)
	}

	key := customPSOKey{
		regID:       entry.RegistryID,
		matID:       entry.ID,
		matGen:      entry.Gen,
		colorFmt:    colorFmt,
		stencilMode: stencilMode,
		depthMode:   depthMode,
		blendMode:   entry.Desc.BlendMode,
		isPass:      isPass,
	}

	d.customPSOMu.Lock()
	defer d.customPSOMu.Unlock()

	if d.customPSOs == nil {
		d.customPSOs = make(map[customPSOKey]vkPipeline, 8)
	}
	if p, ok := d.customPSOs[key]; ok && p != 0 {
		return p, nil
	}

	var vsMod vkShaderModule
	var layout vkPipelineLayout
	if isPass {
		if d.vsCustomPassMod == 0 {
			mod, err := d.loadShaderModule("custom_pass.vert")
			if err != nil {
				return 0, err
			}
			d.vsCustomPassMod = mod
		}
		vsMod = d.vsCustomPassMod
		layout = d.plCustomPass
	} else {
		if d.vsCustomMod == 0 {
			mod, err := d.loadShaderModule("custom.vert")
			if err != nil {
				return 0, err
			}
			d.vsCustomMod = mod
		}
		vsMod = d.vsCustomMod
		layout = d.plCustom
	}

	smCI := vkShaderModuleCreateInfo{
		SType:    vkStructureTypeShaderModuleCreateInfo,
		CodeSize: uintptr(len(spv)),
		PCode:    (*uint32)(unsafe.Pointer(&spv[0])),
	}
	var fsMod vkShaderModule
	if res := vkCall4(d.dp.createShaderModule, d.dev, uintptr(unsafe.Pointer(&smCI)), 0, uintptr(unsafe.Pointer(&fsMod))); res != vkSuccess || fsMod == 0 {
		return 0, vkErr("vkCreateShaderModule(custom:"+entry.Desc.Name+")", res)
	}
	runtime.KeepAlive(spv)
	defer vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(fsMod), 0)

	vsEntry := cstr("main")
	fsName := entry.Desc.EntryPoint
	if fsName == "" {
		fsName = "main"
	} else if fsName == "etch_main" {
		// SPIR-V entry points in GLSL default to "main" unless overridden.
		fsName = "main"
	}
	fsEntry := cstr(fsName)

	stages := [2]vkPipelineShaderStageCreateInfo{
		{
			SType:  vkStructureTypePipelineShaderStageCreateInfo,
			Stage:  vkShaderStageVertexBit,
			Module: vsMod,
			PName:  &vsEntry[0],
		},
		{
			SType:  vkStructureTypePipelineShaderStageCreateInfo,
			Stage:  vkShaderStageFragmentBit,
			Module: fsMod,
			PName:  &fsEntry[0],
		},
	}

	vertInput := vkPipelineVertexInputStateCreateInfo{SType: vkStructureTypePipelineVertexInputStateCreateInfo}
	inputAsm := vkPipelineInputAssemblyStateCreateInfo{
		SType:    vkStructureTypePipelineInputAssemblyStateCreateInfo,
		Topology: vkPrimitiveTopologyTriangleStrip,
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
	var depthFmt uint32
	if depthMode != depthModeNone {
		depthFmt = d.depthStencilFmt
		switch depthMode {
		case depthModeOpaqueWrite:
			ds.DepthTestEnable = vkTrue
			ds.DepthWriteEnable = vkTrue
			ds.DepthCompareOp = vkCompareOpLess
		case depthModeTranslucentTest:
			ds.DepthTestEnable = vkTrue
			ds.DepthWriteEnable = vkFalse
			ds.DepthCompareOp = vkCompareOpLess
		default:
			ds.DepthTestEnable = vkFalse
			ds.DepthWriteEnable = vkFalse
			ds.DepthCompareOp = vkCompareOpAlways
		}
	}
	var stencilFmt uint32
	if stencilMode != stencilModeNone {
		if depthMode != depthModeNone {
			stencilFmt = d.depthStencilFmt
		} else {
			stencilFmt = d.stencilFmt
		}
		if stencilMode == stencilModeTestEqual {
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
		ColorWriteMask: vkColorComponentAll,
	}
	switch entry.Desc.BlendMode {
	case gpu.MaterialBlendOpaque:
		cbAtt.BlendEnable = vkFalse
	case gpu.MaterialBlendAdd:
		cbAtt.BlendEnable = vkTrue
		cbAtt.SrcColorBlendFactor = vkBlendFactorOne
		cbAtt.DstColorBlendFactor = vkBlendFactorOne
		cbAtt.ColorBlendOp = vkBlendOpAdd
		cbAtt.SrcAlphaBlendFactor = vkBlendFactorOne
		cbAtt.DstAlphaBlendFactor = vkBlendFactorOne
		cbAtt.AlphaBlendOp = vkBlendOpAdd
	default:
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
		DepthAttachmentFormat:   depthFmt,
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
		Layout:              layout,
	}

	var outPSO vkPipeline
	if res := vkCall6(d.dp.createGraphicsPipelines, d.dev, uintptr(d.pipelineCache), 1, uintptr(unsafe.Pointer(&gpCI)), 0, uintptr(unsafe.Pointer(&outPSO))); res != vkSuccess || outPSO == 0 {
		return 0, vkErr("vkCreateGraphicsPipelines(custom:"+entry.Desc.Name+")", res)
	}
	runtime.KeepAlive(vsEntry)
	runtime.KeepAlive(fsEntry)
	d.customPSOs[key] = outPSO
	return outPSO, nil
}
