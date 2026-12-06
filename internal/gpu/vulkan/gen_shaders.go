//go:build ignore

// Compiles focused GLSL 450 shaders in shaders/ to optimized SPIR-V via glslc
// and records deterministic SHA-256 checksums into shaders.sha256.
//
// Usage: go generate ./internal/gpu/vulkan

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

var shaderSources = []string{
	"custom.vert",
	"custom_pass.vert",
	"quad.vert",
	"quad_indexed.vert",
	"sdf.vert",
	"sdf_indexed.vert",
	"solid_opaque.vert",
	"solid_opaque_indexed.vert",
	"fullscreen.vert",
	"sdf.frag",
	"sdf_rich.frag",
	"solid_opaque.frag",
	"glyph_mask.frag",
	"glyph_mask_bindless.frag",
	"glyph_color.frag",
	"glyph_color_bindless.frag",
	"glyph_subpixel.frag",
	"glyph_subpixel_fallback.frag",
	"image.frag",
	"image_bindless.frag",
	"image_ycbcr.frag",
	"clip_mask.frag",
	"blur_downsample.frag",
	"blur_upsample.frag",
	"backdrop_composite.frag",
	"backdrop_composite_fallback.frag",
	"pass_composite.frag",
	"pass_blend.frag",
	"stencil_write.frag",
	"curve.frag",
	"cull_count.comp",
	"cull_scan.comp",
	"cull_scatter.comp",
}

func main() {
	glslc, err := exec.LookPath("glslc")
	if err != nil {
		fmt.Fprintf(os.Stderr, "glslc not found in PATH: %v\n", err)
		os.Exit(1)
	}

	var digestLines []string
	sort.Strings(shaderSources)
	for _, src := range shaderSources {
		inPath := filepath.Join("shaders", src)
		outPath := filepath.Join("shaders", src+".spv")
		cmd := exec.Command(glslc, "-O", "--target-env=vulkan1.2", "-I", "shaders", inPath, "-o", outPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "glslc %s failed: %v\n%s\n", src, err, out)
			os.Exit(1)
		}
		spv, err := os.ReadFile(outPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read %s: %v\n", outPath, err)
			os.Exit(1)
		}
		sum := sha256.Sum256(spv)
		digestLines = append(digestLines, fmt.Sprintf("%s  %s.spv", hex.EncodeToString(sum[:]), src))
	}

	if err := os.WriteFile("shaders.sha256", []byte(strings.Join(digestLines, "\n")+"\n"), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write shaders.sha256: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("compiled %d SPIR-V shaders with %s\n", len(shaderSources), glslc)
}
