//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"bytes"
	"fmt"
	"os/exec"
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
)

type customPSOKey struct {
	regID, matGen uint64
	matID         uint16
	colorFmt      uint32
	blendMode     gpu.MaterialBlendMode
	useDepth      bool
}

func (d *Device) releaseCustomPSOs() {
	if d == nil {
		return
	}
	d.customPSOMu.Lock()
	for _, p := range d.customPSOs {
		d.destroyHandles(d.dp.destroyPipeline, p)
	}
	clear(d.customPSOs)
	d.destroyHandles(d.dp.destroyShaderModule, d.vsCustomMod)
	d.vsCustomMod = 0
	d.customPSOMu.Unlock()
}

func compilePortableGLSLToSPIRV(desc gpu.MaterialDesc) ([]byte, error) {
	glslc, err := exec.LookPath("glslc")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(glslc, "--target-env=vulkan1.3", "--target-spv=spv1.6", "-O", "-fshader-stage=frag", "-x", "glsl", "-", "-o", "-")
	cmd.Stdin = bytes.NewReader([]byte(gpu.BuildPortableCustomGLSL(desc)))
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("glslc custom material %q: %v (%s)", desc.Name, err, errBuf.String())
	}
	return out.Bytes(), nil
}

func (d *Device) customPipeline(entry gpu.MaterialEntry, colorFmt uint32, useDepth bool) (vkPipeline, error) {
	if d == nil || d.closed.Load() || entry.ID == 0 {
		return 0, fmt.Errorf("vulkan: invalid custom pipeline device or material")
	}
	key := customPSOKey{entry.RegistryID, uint64(entry.Gen), entry.ID, colorFmt, entry.Desc.BlendMode, useDepth}
	d.customPSOMu.Lock()
	defer d.customPSOMu.Unlock()
	if p := d.customPSOs[key]; p != 0 {
		return p, nil
	}
	spv := entry.Desc.SPIRV
	if len(spv) == 0 && entry.Desc.PortableSource != "" {
		var err error
		if spv, err = compilePortableGLSLToSPIRV(entry.Desc); err != nil {
			return 0, err
		}
	}
	if len(spv) == 0 {
		return 0, nil
	}
	if len(spv) < 4 || len(spv)%4 != 0 {
		return 0, fmt.Errorf("vulkan: invalid custom SPIR-V length %d", len(spv))
	}
	for k, old := range d.customPSOs {
		if k.regID == entry.RegistryID && k.matID == entry.ID && k.matGen != uint64(entry.Gen) {
			d.destroyHandles(d.dp.destroyPipeline, old)
			delete(d.customPSOs, k)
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
		fsEp = "main"
	}
	out, err := d.buildGraphicsPSOFromModules(d.vsCustomMod, fsMod, "main", fsEp, d.plCustom, colorFmt, uint32(bool2Int(useDepth))*vkFormatD32Sfloat,
		entry.Desc.BlendMode != gpu.MaterialBlendOpaque, entry.Desc.BlendMode == gpu.MaterialBlendAdd, useDepth, false, "custom:"+entry.Desc.Name)
	if err == nil {
		d.customPSOs[key] = out
	}
	return out, err
}
