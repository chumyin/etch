//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/internal/gfx/gpu"
)

type customPSOKey struct {
	regID, matGen uint64
	matID         uint16
	colorFmt      uint32
	blendMode     gpu.MaterialBlendMode
	useDepth      bool
	numAtts       uint8
	activeSlot    uint8
}

func (d *Device) destroyPipeline(p vkPipeline) { d.destroyHandles(d.dp.destroyPipeline, p) }

func (d *Device) releaseCustomPSOs() {
	if d == nil {
		return
	}
	d.customPSOMu.Lock()
	d.psoRetirer.Drain(true, d.destroyPipeline)
	for _, p := range d.customPSOs {
		d.destroyHandles(d.dp.destroyPipeline, p)
	}
	clear(d.customPSOs)
	d.destroyHandles(d.dp.destroyShaderModule, d.vsCustomMod)
	d.vsCustomMod = 0
	d.customPSOMu.Unlock()
}

func (d *Device) customPipeline(entry gpu.MaterialEntry, colorFmt uint32, useDepth bool, numAtts, activeSlot int) (vkPipeline, error) {
	if d == nil || d.closed.Load() || entry.ID == 0 {
		return 0, fmt.Errorf("vulkan: invalid custom pipeline device or material")
	}
	key := customPSOKey{entry.RegistryID, uint64(entry.Gen), entry.ID, colorFmt, entry.Desc.BlendMode, useDepth, uint8(max(numAtts, 1)), uint8(max(activeSlot, 0))}
	d.customPSOMu.Lock()
	defer d.customPSOMu.Unlock()
	if p := d.customPSOs[key]; p != 0 {
		return p, nil
	}
	spv := entry.Desc.SPIRV
	if len(spv) == 0 {
		return 0, fmt.Errorf("vulkan: custom material %q requires precompiled AOT SPIR-V", entry.Desc.Name)
	}
	if len(spv) < 4 || len(spv)%4 != 0 {
		return 0, fmt.Errorf("vulkan: invalid custom SPIR-V length %d", len(spv))
	}
	for k, old := range d.customPSOs {
		if k.regID == entry.RegistryID && k.matID == entry.ID && k.matGen != uint64(entry.Gen) {
			delete(d.customPSOs, k)
			d.psoRetirer.Retire(old, d.destroyPipeline)
		}
	}
	if d.vsCustomMod == 0 {
		var err error
		if d.vsCustomMod, err = d.loadShaderModule("custom.vert.spv"); err != nil {
			return 0, err
		}
	}
	smCI := vkShaderModuleCreateInfo{vkStructureTypeShaderModuleCreateInfo, 0, 0, uint64(len(spv)), uint64(uintptr(unsafe.Pointer(&spv[0])))}
	var fsMod vkShaderModule
	if err := d.vkErr("vkCreateShaderModule(custom)", vkCall4(d.dp.createShaderModule, d.dev, uintptr(unsafe.Pointer(&smCI)), 0, uintptr(unsafe.Pointer(&fsMod)))); err != nil {
		return 0, err
	}
	runtime.KeepAlive(spv)
	defer d.destroyHandles(d.dp.destroyShaderModule, fsMod)
	fsEp := entry.Desc.EntryPoint
	if fsEp == "" || fsEp == "etch_main" {
		fsEp = "_etch_custom_fs"
	}
	out, err := d.buildGraphicsPSOEx(d.vsCustomMod, fsMod, "main", fsEp, d.plCustom, colorFmt, uint32(bool2Int(useDepth))*vkFormatD32Sfloat,
		entry.Desc.BlendMode != gpu.MaterialBlendOpaque, entry.Desc.BlendMode == gpu.MaterialBlendAdd, useDepth, false, max(numAtts, 1), max(activeSlot, 0), "custom:"+entry.Desc.Name)
	if err == nil {
		d.customPSOs[key] = out
	}
	return out, err
}
