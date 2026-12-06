//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
)

type psoKind uint8

const (
	psoSDF psoKind = iota
	psoSDFRich
	psoSolidOpaque
	psoGlyphMask
	psoGlyphMaskBindless
	psoGlyphColor
	psoGlyphColorBindless
	psoGlyphSubpixel
	psoImage
	psoImageBindless
	psoClipMask
	psoBlurDown
	psoBlurUp
	psoBackdropComposite
	psoPassComposite
	psoPassBlend
	psoStencilWrite
	psoStencilWriteSDF
	psoImageA8
	psoSDFIndexed
	psoSDFRichIndexed
	psoSolidOpaqueIndexed
	psoGlyphMaskIndexed
	psoGlyphMaskBindlessIndexed
	psoGlyphColorIndexed
	psoGlyphColorBindlessIndexed
	psoImageIndexed
	psoImageBindlessIndexed
	psoCurve
	psoCurveIndexed
	psoImageYCbCr
)

const (
	psoKindCount = 31

	stencilModeNone      = 0 // no stencil attachment in pass
	stencilModeDisabled  = 1 // stencil attachment present, stencil test disabled
	stencilModeTestEqual = 2 // stencil attachment present, compare EQUAL

	depthModeNone            = 0 // no depth attachment in pass
	depthModeOpaqueWrite     = 1 // depth test LESS, write ON
	depthModeTranslucentTest = 2 // depth test LESS, write OFF
	depthModeAttDisabled     = 3 // depth attachment present, test/write OFF

	clipSpecNone   uint8 = 0 // SPEC_HAS_CLIP = 0 (unclipped fast path)
	clipSpecActive uint8 = 1 // SPEC_HAS_CLIP = 1 (layer clip / clip chain)
)

type psoKey struct {
	kind        psoKind
	colorFmt    uint32
	clipSpec    uint8
	stencilMode uint8
	depthMode   uint8
}

func psoHasClipSpec(kind psoKind) bool {
	switch kind {
	case psoSDF, psoSDFRich, psoSDFIndexed, psoSDFRichIndexed,
		psoGlyphMask, psoGlyphMaskBindless, psoGlyphMaskIndexed, psoGlyphMaskBindlessIndexed,
		psoGlyphColor, psoGlyphColorBindless, psoGlyphColorIndexed, psoGlyphColorBindlessIndexed,
		psoGlyphSubpixel,
		psoImage, psoImageA8, psoImageYCbCr, psoImageBindless, psoImageIndexed, psoImageBindlessIndexed,
		psoBackdropComposite:
		return true
	default:
		return false
	}
}

func (d *Device) loadShaderModule(name string) (vkShaderModule, error) {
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
	if res := vkCall4(d.dp.createShaderModule, d.dev, uintptr(unsafe.Pointer(&smCI)), 0, uintptr(unsafe.Pointer(&mod))); res != vkSuccess {
		return 0, vkErr("vkCreateShaderModule("+name+")", res)
	}
	return mod, nil
}

func (d *Device) initPipelineResources() error {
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
	if res := vkCall4(d.dp.createSampler, d.dev, uintptr(unsafe.Pointer(&sciLinear)), 0, uintptr(unsafe.Pointer(&d.samplerLinear))); res != vkSuccess {
		return d.vkErr("vkCreateSampler(linear)", res)
	}

	// Trilinear mipmap sampler for progressive BackdropBlur LOD chains.
	sciTrilinear := sciLinear
	sciTrilinear.MaxLod = 1000
	if res := vkCall4(d.dp.createSampler, d.dev, uintptr(unsafe.Pointer(&sciTrilinear)), 0, uintptr(unsafe.Pointer(&d.samplerTrilinear))); res != vkSuccess {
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
	if res := vkCall4(d.dp.createSampler, d.dev, uintptr(unsafe.Pointer(&sciNearest)), 0, uintptr(unsafe.Pointer(&d.samplerNearest))); res != vkSuccess {
		return d.vkErr("vkCreateSampler(nearest)", res)
	}

	// Descriptor set layout 0: 11 storage buffers (prims, layers, params, clips, brushes, gradStops, xforms3D, curveShapes, curveSegs, curveBands, curveIndices).
	ssboBindings := [11]vkDescriptorSetLayoutBinding{
		{Binding: 0, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 1, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 2, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 3, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 4, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 5, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 6, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit},
		{Binding: 7, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 8, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 9, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 10, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
	}
	dsl0CI := vkDescriptorSetLayoutCreateInfo{
		SType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
		BindingCount: uint32(len(ssboBindings)),
		PBindings:    &ssboBindings[0],
	}
	if res := vkCall4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dsl0CI)), 0, uintptr(unsafe.Pointer(&d.setLayoutSSBO))); res != vkSuccess {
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
	if res := vkCall4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dsl1CI)), 0, uintptr(unsafe.Pointer(&d.setLayoutSampler))); res != vkSuccess {
		return d.vkErr("vkCreateDescriptorSetLayout(sampler)", res)
	}

	// Descriptor set layout for custom 4-texture binding (set 1: binding 0..3 tex0..tex3).
	customTexBindings := [4]vkDescriptorSetLayoutBinding{
		{Binding: 0, DescriptorType: vkDescriptorTypeCombinedImageSampler, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 1, DescriptorType: vkDescriptorTypeCombinedImageSampler, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 2, DescriptorType: vkDescriptorTypeCombinedImageSampler, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
		{Binding: 3, DescriptorType: vkDescriptorTypeCombinedImageSampler, DescriptorCount: 1, StageFlags: vkShaderStageFragmentBit},
	}
	dslCustomCI := vkDescriptorSetLayoutCreateInfo{
		SType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
		BindingCount: uint32(len(customTexBindings)),
		PBindings:    &customTexBindings[0],
	}
	if res := vkCall4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dslCustomCI)), 0, uintptr(unsafe.Pointer(&d.setLayoutCustomTex))); res != vkSuccess {
		return d.vkErr("vkCreateDescriptorSetLayout(custom_tex)", res)
	}

	if d.hasBindless {
		bindlessFlag := vkDescriptorBindingUpdateAfterBindBit | vkDescriptorBindingPartiallyBoundBit
		bfCI := vkDescriptorSetLayoutBindingFlagsCreateInfo{
			SType:         vkStructureTypeDescriptorSetLayoutBindingFlagsCreateInfo,
			BindingCount:  1,
			PBindingFlags: &bindlessFlag,
		}
		bBinding := vkDescriptorSetLayoutBinding{
			Binding:         0,
			DescriptorType:  vkDescriptorTypeCombinedImageSampler,
			DescriptorCount: 64,
			StageFlags:      vkShaderStageFragmentBit,
		}
		dslB := vkDescriptorSetLayoutCreateInfo{
			SType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
			PNext:        uintptr(unsafe.Pointer(&bfCI)),
			Flags:        vkDescriptorSetLayoutCreateUpdateAfterBindPoolBit,
			BindingCount: 1,
			PBindings:    &bBinding,
		}
		if res := vkCall4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dslB)), 0, uintptr(unsafe.Pointer(&d.setLayoutBindless))); res != vkSuccess {
			d.hasBindless = false
		}
	}

	// Descriptor set layout 3 for indexed vertex shaders: visIndices + visDepths.
	indBindings := [2]vkDescriptorSetLayoutBinding{
		{Binding: 0, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit},
		{Binding: 1, DescriptorType: vkDescriptorTypeStorageBuffer, DescriptorCount: 1, StageFlags: vkShaderStageVertexBit},
	}
	dslIndCI := vkDescriptorSetLayoutCreateInfo{
		SType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
		BindingCount: uint32(len(indBindings)),
		PBindings:    &indBindings[0],
	}
	if res := vkCall4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dslIndCI)), 0, uintptr(unsafe.Pointer(&d.setLayoutIndirect))); res != vkSuccess {
		return d.vkErr("vkCreateDescriptorSetLayout(indirect)", res)
	}

	// Descriptor set layout 0 for compute culling: 12 storage buffer bindings.
	var compBindings [12]vkDescriptorSetLayoutBinding
	for b := range 12 {
		compBindings[b] = vkDescriptorSetLayoutBinding{
			Binding:         uint32(b),
			DescriptorType:  vkDescriptorTypeStorageBuffer,
			DescriptorCount: 1,
			StageFlags:      vkShaderStageComputeBit,
		}
	}
	dslCompCI := vkDescriptorSetLayoutCreateInfo{
		SType:        vkStructureTypeDescriptorSetLayoutCreateInfo,
		BindingCount: uint32(len(compBindings)),
		PBindings:    &compBindings[0],
	}
	if res := vkCall4(d.dp.createDescriptorSetLayout, d.dev, uintptr(unsafe.Pointer(&dslCompCI)), 0, uintptr(unsafe.Pointer(&d.setLayoutComputeCull))); res != vkSuccess {
		return d.vkErr("vkCreateDescriptorSetLayout(compute_cull)", res)
	}

	framePCR := vkPushConstantRange{
		StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit,
		Offset:     0,
		Size:       64,
	}
	cullPCR := vkPushConstantRange{
		StageFlags: vkShaderStageComputeBit,
		Offset:     0,
		Size:       32,
	}
	blurPCR := vkPushConstantRange{
		StageFlags: vkShaderStageFragmentBit,
		Offset:     0,
		Size:       128,
	}
	customPassPCR := vkPushConstantRange{
		StageFlags: vkShaderStageVertexBit | vkShaderStageFragmentBit,
		Offset:     0,
		Size:       128,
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
		return d.vkErr("vkCreatePipelineLayout", vkCall4(d.dp.createPipelineLayout, d.dev, uintptr(unsafe.Pointer(&plCI)), 0, uintptr(unsafe.Pointer(out))))
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutSampler, d.setLayoutSampler}, &framePCR, &d.plQuad); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutSampler, d.setLayoutSampler, d.setLayoutIndirect}, &framePCR, &d.plQuadIndexed); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutComputeCull}, &cullPCR, &d.plComputeCull); err != nil {
		return err
	}
	if d.hasBindless {
		if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutBindless, d.setLayoutSampler}, &framePCR, &d.plBindless); err != nil {
			d.hasBindless = false
		} else if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutBindless, d.setLayoutSampler, d.setLayoutIndirect}, &framePCR, &d.plBindlessIndexed); err != nil {
			d.hasBindless = false
		}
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
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutSampler, d.setLayoutSampler, d.setLayoutSampler}, &framePCR, &d.plImageYCbCr); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutCustomTex, d.setLayoutSampler}, &framePCR, &d.plCustom); err != nil {
		return err
	}
	if err := createPL([]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutCustomTex}, &customPassPCR, &d.plCustomPass); err != nil {
		return err
	}

	if d.dp.createPipelineCache != 0 {
		pcCI := vkPipelineCacheCreateInfo{SType: vkStructureTypePipelineCacheCreateInfo}
		_ = vkCall4(d.dp.createPipelineCache, d.dev, uintptr(unsafe.Pointer(&pcCI)), 0, uintptr(unsafe.Pointer(&d.pipelineCache)))
	}

	// Shared zeroed dummy SSBO bound to empty slab slots so renderer creation
	// avoids eagerly allocating 33 separate device-memory buffers.
	if !d.dummySSBO.ensure(d, 256, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
		return fmt.Errorf("vulkan: failed to allocate dummy SSBO")
	}
	if d.dummySSBO.ptr != nil {
		clear(unsafe.Slice((*byte)(d.dummySSBO.ptr), d.dummySSBO.capBytes))
	}

	// Only load shaders used by the core startup warmup set; rare shaders and
	// stencil/secondary-format variants compile lazily on first use into d.pipelineCache.
	shaderNames := []string{
		"quad.vert", "sdf.vert",
		"sdf.frag", "sdf_rich.frag", "glyph_mask.frag", "image.frag",
	}
	for _, name := range shaderNames {
		mod, err := d.loadShaderModule(name)
		if err != nil {
			return err
		}
		d.shaders[name] = mod
	}

	// Warm core unclipped pipelines for the primary WSI format (BGRA8).
	for _, cls := range []scene.ShaderClass{
		scene.ShaderSDF, scene.ShaderSDFRich, scene.ShaderGlyphMask, scene.ShaderImage,
	} {
		if _, err := d.pipelineSpec(psoKindForClass(cls), vkFormatB8G8R8A8Unorm, clipSpecNone, stencilModeNone, depthModeNone); err != nil {
			return err
		}
	}

	// Release shader modules once initial PSOs are compiled and cached.
	for _, mod := range d.shaders {
		if mod != 0 {
			vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(mod), 0)
		}
	}
	clear(d.shaders)
	return nil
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
	case scene.ShaderCurve:
		return psoCurve
	default:
		return psoSDF
	}
}

func fastPSOIndices(kind psoKind, colorFmt uint32, clipSpec, stencilMode, depthMode uint8) (cfIdx, clIdx, stIdx, dmIdx, kIdx int, ok bool) {
	if int(kind) >= psoKindCount || int(clipSpec) >= 2 || int(stencilMode) >= 3 || int(depthMode) >= 4 {
		return 0, 0, 0, 0, 0, false
	}
	switch colorFmt {
	case vkFormatB8G8R8A8Unorm:
		cfIdx = 0
	case vkFormatR8G8B8A8Unorm:
		cfIdx = 1
	case vkFormatR16G16B16A16Sfloat:
		cfIdx = 2
	default:
		return 0, 0, 0, 0, 0, false
	}
	return cfIdx, int(clipSpec), int(stencilMode), int(depthMode), int(kind), true
}

func (d *Device) pipelineLayoutForKind(kind psoKind) vkPipelineLayout {
	switch kind {
	case psoGlyphMaskBindless, psoGlyphColorBindless, psoImageBindless:
		return d.plBindless
	case psoGlyphMaskBindlessIndexed, psoGlyphColorBindlessIndexed, psoImageBindlessIndexed:
		return d.plBindlessIndexed
	case psoSDFIndexed, psoSDFRichIndexed, psoSolidOpaqueIndexed,
		psoGlyphMaskIndexed, psoGlyphColorIndexed, psoImageIndexed, psoCurveIndexed:
		return d.plQuadIndexed
	case psoBlurDown, psoBlurUp:
		return d.plBlur
	case psoBackdropComposite:
		return d.plBackdrop
	case psoPassComposite:
		return d.plPassComposite
	case psoPassBlend:
		return d.plPassBlend
	case psoImageYCbCr:
		return d.plImageYCbCr
	default:
		return d.plQuad
	}
}

func (d *Device) ensureComputeCulling() error {
	if d.cpsCullCount != 0 && d.cpsCullScan != 0 && d.cpsCullScatter != 0 {
		return nil
	}
	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	makeCPS := func(name string) (vkPipeline, error) {
		mod, err := d.loadShaderModule(name)
		if err != nil {
			return 0, err
		}
		defer vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(mod), 0)
		entry := cstr("main")
		cpCI := vkComputePipelineCreateInfo{
			SType: vkStructureTypeComputePipelineCreateInfo,
			Stage: vkPipelineShaderStageCreateInfo{
				SType:  vkStructureTypePipelineShaderStageCreateInfo,
				Stage:  vkShaderStageComputeBit,
				Module: mod,
				PName:  &entry[0],
			},
			Layout: d.plComputeCull,
		}
		var out vkPipeline
		if res := vkCall6(d.dp.createComputePipelines, d.dev, uintptr(d.pipelineCache), 1, uintptr(unsafe.Pointer(&cpCI)), 0, uintptr(unsafe.Pointer(&out))); res != vkSuccess || out == 0 {
			return 0, vkErr("vkCreateComputePipelines("+name+")", res)
		}
		runtime.KeepAlive(entry)
		return out, nil
	}
	var err error
	if d.cpsCullCount == 0 {
		if d.cpsCullCount, err = makeCPS("cull_count.comp"); err != nil {
			return err
		}
	}
	if d.cpsCullScan == 0 {
		if d.cpsCullScan, err = makeCPS("cull_scan.comp"); err != nil {
			return err
		}
	}
	if d.cpsCullScatter == 0 {
		if d.cpsCullScatter, err = makeCPS("cull_scatter.comp"); err != nil {
			return err
		}
	}
	return nil
}

func (d *Device) psoShaderSpec(kind psoKind) (vs, fs string, blend, dualSrc bool, colorMask vkFlags) {
	switch kind {
	case psoGlyphMask:
		return "quad.vert", "glyph_mask.frag", true, false, vkColorComponentAll
	case psoGlyphMaskBindless:
		return "quad.vert", "glyph_mask_bindless.frag", true, false, vkColorComponentAll
	case psoGlyphColor:
		return "quad.vert", "glyph_color.frag", true, false, vkColorComponentAll
	case psoGlyphColorBindless:
		return "quad.vert", "glyph_color_bindless.frag", true, false, vkColorComponentAll
	case psoGlyphSubpixel:
		if d.hasDualSrcBlend {
			return "quad.vert", "glyph_subpixel.frag", true, true, vkColorComponentAll
		}
		return "quad.vert", "glyph_subpixel_fallback.frag", true, false, vkColorComponentAll
	case psoImage, psoImageA8:
		return "quad.vert", "image.frag", true, false, vkColorComponentAll
	case psoImageYCbCr:
		return "quad.vert", "image_ycbcr.frag", true, false, vkColorComponentAll
	case psoImageBindless:
		return "quad.vert", "image_bindless.frag", true, false, vkColorComponentAll
	case psoClipMask:
		return "quad.vert", "clip_mask.frag", true, false, vkColorComponentAll
	case psoCurve:
		return "quad.vert", "curve.frag", true, false, vkColorComponentAll
	case psoCurveIndexed:
		return "quad_indexed.vert", "curve.frag", true, false, vkColorComponentAll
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
	case psoSolidOpaque:
		return "solid_opaque.vert", "solid_opaque.frag", false, false, vkColorComponentAll
	case psoSDFIndexed:
		return "sdf_indexed.vert", "sdf.frag", true, false, vkColorComponentAll
	case psoSDFRichIndexed:
		return "sdf_indexed.vert", "sdf_rich.frag", true, false, vkColorComponentAll
	case psoSolidOpaqueIndexed:
		return "solid_opaque_indexed.vert", "solid_opaque.frag", false, false, vkColorComponentAll
	case psoGlyphMaskIndexed:
		return "quad_indexed.vert", "glyph_mask.frag", true, false, vkColorComponentAll
	case psoGlyphMaskBindlessIndexed:
		return "quad_indexed.vert", "glyph_mask_bindless.frag", true, false, vkColorComponentAll
	case psoGlyphColorIndexed:
		return "quad_indexed.vert", "glyph_color.frag", true, false, vkColorComponentAll
	case psoGlyphColorBindlessIndexed:
		return "quad_indexed.vert", "glyph_color_bindless.frag", true, false, vkColorComponentAll
	case psoImageIndexed:
		return "quad_indexed.vert", "image.frag", true, false, vkColorComponentAll
	case psoImageBindlessIndexed:
		return "quad_indexed.vert", "image_bindless.frag", true, false, vkColorComponentAll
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
	return d.pipelineSpec(kind, colorFmt, clipSpecActive, stencilMode, depthModeNone)
}

func (d *Device) pipelineSpec(kind psoKind, colorFmt uint32, clipSpec, stencilMode, depthMode uint8) (vkPipeline, error) {
	if !psoHasClipSpec(kind) {
		clipSpec = clipSpecNone
	}
	cfIdx, clIdx, stIdx, dmIdx, kIdx, fastOK := fastPSOIndices(kind, colorFmt, clipSpec, stencilMode, depthMode)
	if fastOK {
		if pso := vkPipeline(d.psoFast[cfIdx][clIdx][stIdx][dmIdx][kIdx].Load()); pso != 0 {
			return pso, nil
		}
	}

	key := psoKey{kind: kind, colorFmt: colorFmt, clipSpec: clipSpec, stencilMode: stencilMode, depthMode: depthMode}
	d.psoMu.RLock()
	pso, ok := d.psos[key]
	d.psoMu.RUnlock()
	if ok {
		if fastOK {
			d.psoFast[cfIdx][clIdx][stIdx][dmIdx][kIdx].Store(uintptr(pso))
		}
		return pso, nil
	}

	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	if pso, ok = d.psos[key]; ok {
		if fastOK {
			d.psoFast[cfIdx][clIdx][stIdx][dmIdx][kIdx].Store(uintptr(pso))
		}
		return pso, nil
	}

	vsName, fsName, blend, dualSrc, colorMask := d.psoShaderSpec(kind)
	vsMod := d.shaders[vsName]
	var transientVS, transientFS bool
	if vsMod == 0 {
		var err error
		vsMod, err = d.loadShaderModule(vsName)
		if err != nil {
			return 0, err
		}
		transientVS = true
	}
	fsMod := d.shaders[fsName]
	if fsMod == 0 {
		var err error
		fsMod, err = d.loadShaderModule(fsName)
		if err != nil {
			if transientVS {
				vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(vsMod), 0)
			}
			return 0, err
		}
		transientFS = true
	}
	defer func() {
		if transientVS && vsMod != 0 {
			vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(vsMod), 0)
		}
		if transientFS && fsMod != 0 {
			vkCall3NoPtr(d.dp.destroyShaderModule, d.dev, uintptr(fsMod), 0)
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
	var specData [2]uint32
	var specEntries [2]vkSpecializationMapEntry
	var specInfo vkSpecializationInfo
	specCount := uint32(0)
	if kind == psoImageA8 {
		specData[specCount] = 1
		specEntries[specCount] = vkSpecializationMapEntry{ConstantID: 0, Offset: specCount * 4, Size: 4}
		specCount++
	}
	if psoHasClipSpec(kind) && clipSpec == clipSpecNone {
		specData[specCount] = 0
		specEntries[specCount] = vkSpecializationMapEntry{ConstantID: 1, Offset: specCount * 4, Size: 4}
		specCount++
	}
	if specCount > 0 {
		specInfo = vkSpecializationInfo{
			MapEntryCount: specCount,
			PMapEntries:   &specEntries[0],
			DataSize:      uintptr(specCount * 4),
			PData:         uintptr(unsafe.Pointer(&specData[0])),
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
		Layout:              d.pipelineLayoutForKind(kind),
	}

	var outPSO vkPipeline
	if res := vkCall6(d.dp.createGraphicsPipelines, d.dev, uintptr(d.pipelineCache), 1, uintptr(unsafe.Pointer(&gpCI)), 0, uintptr(unsafe.Pointer(&outPSO))); res != vkSuccess || outPSO == 0 {
		return 0, vkErr(fmt.Sprintf("vkCreateGraphicsPipelines(%s/%s fmt=%d st=%d)", vsName, fsName, colorFmt, stencilMode), res)
	}
	runtime.KeepAlive(entryName)
	runtime.KeepAlive(specInfo)
	runtime.KeepAlive(specEntries)
	runtime.KeepAlive(specData)

	d.psos[key] = outPSO
	if fastOK {
		d.psoFast[cfIdx][clIdx][stIdx][dmIdx][kIdx].Store(uintptr(outPSO))
	}
	return outPSO, nil
}
