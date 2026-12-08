package buildcmd

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRootDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
}

func writeEtchConsumerModule(t *testing.T, dir, modName string) {
	t.Helper()
	root := repoRootDir(t)
	goSum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatalf("read repo go.sum: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), goSum, 0o644); err != nil {
		t.Fatal(err)
	}
	goModBytes, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read repo go.mod: %v", err)
	}
	var reqLines strings.Builder
	reqLines.WriteString("module " + modName + "\n\ngo 1.27.3\n\nrequire github.com/ekesti/etch v0.0.0\n")
	for _, line := range strings.Split(string(goModBytes), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "github.com/") || strings.HasPrefix(trim, "golang.org/") {
			reqLines.WriteString("require " + trim + "\n")
		}
	}
	reqLines.WriteString("replace github.com/ekesti/etch => " + root + "\n")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(reqLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverMaterialsExcludesNonSourceDirs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	keepA := filepath.Join(dir, "materials", "alpha.etch.mat")
	keepB := filepath.Join(dir, "ui", "custom.etch.mat")
	skipDirs := []string{
		filepath.Join(dir, "vendor", "skip.etch.mat"),
		filepath.Join(dir, ".git", "skip.etch.mat"),
		filepath.Join(dir, ".etch-worktree", "skip.etch.mat"),
		filepath.Join(dir, ".etch-cache", "skip.etch.mat"),
		filepath.Join(dir, "dist", "skip.etch.mat"),
	}
	for _, p := range append([]string{keepA, keepB}, skipDirs...) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("return frag.color;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := DiscoverMaterials(dir)
	if err != nil {
		t.Fatalf("DiscoverMaterials: %v", err)
	}
	if len(got) != 2 || got[0] != keepA || got[1] != keepB {
		t.Fatalf("DiscoverMaterials = %v, want [%s %s]", got, keepA, keepB)
	}
}

func TestParseMaterialSourceHeadersAndValidation(t *testing.T) {
	t.Parallel()

	p1, err := ParseMaterialSource("materials/tint.etch.mat", `// etch:material name="wave-tint" blend=add entry=custom_ps textures=2 backdrop=true
// regular shader comment
return etch_sample(0, frag.uv) * frag.color;
`)
	if err != nil {
		t.Fatalf("ParseMaterialSource comment header: %v", err)
	}
	if p1.Name != "wave-tint" || p1.BlendMode.String() != "add" || p1.EntryPoint != "custom_ps" ||
		p1.ExpectsTextures != 2 || !p1.ReadsBackdrop || !strings.Contains(p1.PortableSource, "// regular shader comment") {
		t.Fatalf("unexpected parsed comment material: %+v", p1)
	}

	p2, err := ParseMaterialSource("materials/yuv.etch.mat", `{
  "name": "yuv-video",
  "blend": "opaque",
  "entry": "yuv_main",
  "textures": 3,
  "backdrop": false
}
---
return etch_sample_i420(frag.uv, true, false);
`)
	if err != nil {
		t.Fatalf("ParseMaterialSource JSON header: %v", err)
	}
	if p2.Name != "yuv-video" || p2.BlendMode.String() != "opaque" || p2.EntryPoint != "yuv_main" ||
		p2.ExpectsTextures != 3 || p2.ReadsBackdrop || p2.PortableSource != "return etch_sample_i420(frag.uv, true, false);" {
		t.Fatalf("unexpected parsed JSON material: %+v", p2)
	}

	for _, bad := range []struct {
		name string
		src  string
	}{
		{"bad_blend", "// etch:material blend=multiply\nreturn frag.color;"},
		{"bad_textures", "// etch:material textures=9\nreturn frag.color;"},
		{"bad_entry", "// etch:material entry=1bad\nreturn frag.color;"},
		{"empty_body", "// etch:material name=empty\n"},
	} {
		if _, err := ParseMaterialSource("bad.etch.mat", bad.src); err == nil {
			t.Fatalf("%s: expected parse error, got nil", bad.name)
		}
	}
}

func TestCompileMaterialsLiveSPIRVAndBuild(t *testing.T) {
	if _, err := exec.LookPath("glslc"); err != nil {
		t.Fatalf("glslc must be available on PATH for live SPIR-V 1.6 AOT test: %v", err)
	}

	dir := t.TempDir()
	writeEtchConsumerModule(t, dir, "example.com/matapp")

	matDir := filepath.Join(dir, "materials")
	if err := os.MkdirAll(matDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Portable sample material using comment directive.
	if err := os.WriteFile(filepath.Join(matDir, "wave_tint.etch.mat"), []byte(`// etch:material name=wave-tint blend=premul entry=etch_main textures=1 backdrop=false
vec4 tex = etch_sample(0, frag.uv);
return tex * frag.color;
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. NV12 YUV video material using comment directive.
	if err := os.WriteFile(filepath.Join(matDir, "video_nv12.etch.mat"), []byte(`// etch:material name=video-nv12 blend=opaque entry=nv12_main textures=2 backdrop=false
return etch_sample_nv12(frag.uv, true, false) * frag.color;
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. I420 YUV video material using JSON header + etch_sample_i420 / etch_yuv_to_rgb.
	if err := os.WriteFile(filepath.Join(matDir, "video_i420.etch.mat"), []byte(`{
  "name": "video-i420",
  "blend": "add",
  "entry": "i420_main",
  "textures": 3,
  "backdrop": true
}
---
vec4 yuv = etch_sample_i420(frag.uv, false, true);
vec3 rgb = etch_yuv_to_rgb(yuv.r, 0.5, 0.5, true, true);
return vec4(mix(yuv.rgb, rgb, 0.25), 1.0) * frag.color;
`), 0o644); err != nil {
		t.Fatal(err)
	}

	mainGo := `package main

import (
	"encoding/binary"
	"fmt"
	"os"

	"example.com/matapp/materials"
	"github.com/ekesti/etch/gfx/gpu"
)

func main() {
	reg := gpu.NewMaterialRegistry()
	defer reg.Close()
	handles, ok := materials.RegisterAll(reg)
	if !ok || len(handles) != 3 {
		fmt.Fprintf(os.Stderr, "RegisterAll ok=%v len=%d\n", ok, len(handles))
		os.Exit(1)
	}
	for _, desc := range materials.AllMaterials() {
		if len(desc.SPIRV) < 20 || binary.LittleEndian.Uint32(desc.SPIRV[:4]) != 0x07230203 {
			fmt.Fprintf(os.Stderr, "%s invalid SPIRV\n", desc.Name)
			os.Exit(1)
		}
		if desc.MSLSource == "" || desc.HLSLSource == "" || desc.PortableSource == "" {
			fmt.Fprintf(os.Stderr, "%s missing wrapped shader source\n", desc.Name)
			os.Exit(1)
		}
	}
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainGo), 0o644); err != nil {
		t.Fatal(err)
	}

	outBin, err := Execute(Options{
		WorkDir: dir,
		Pkg:     ".",
		Strip:   false,
	})
	if err != nil {
		t.Fatalf("Execute (etch build) failed: %v", err)
	}
	if _, err := os.Stat(outBin); err != nil {
		t.Fatalf("missing built binary %s: %v", outBin, err)
	}

	genPath := filepath.Join(matDir, "materials_gen.go")
	genBytes, err := os.ReadFile(genPath)
	if err != nil {
		t.Fatalf("read materials_gen.go: %v", err)
	}
	genText := string(genBytes)
	for _, want := range []string{
		generatedMaterialHeader,
		"Name:",
		"EntryPoint:",
		"BlendMode:",
		"ExpectsTextures:",
		"ReadsBackdrop:",
		"PortableSource:",
		"MSLSource:",
		"MTLLib:",
		"SPIRV:",
		"HLSLSource:",
		"DXIL:",
		"WaveTint",
		"VideoNv12",
		"VideoI420",
	} {
		if !strings.Contains(genText, want) {
			t.Fatalf("materials_gen.go missing %q", want)
		}
	}

	// Verify determinism: re-running CompileMaterials produces zero file changes.
	res2, err := CompileMaterials(MaterialOptions{WorkDir: dir})
	if err != nil {
		t.Fatalf("second CompileMaterials failed: %v", err)
	}
	if len(res2.Generated) != 0 {
		t.Fatalf("expected deterministic no-op on second run, rewrote %v", res2.Generated)
	}
	if len(res2.Materials) != 3 {
		t.Fatalf("Materials count = %d, want 3", len(res2.Materials))
	}
	for _, m := range res2.Materials {
		if len(m.SPIRV) < 20 || len(m.SPIRV)%4 != 0 {
			t.Fatalf("%s invalid SPIR-V len=%d", m.Name, len(m.SPIRV))
		}
		if magic := binary.LittleEndian.Uint32(m.SPIRV[:4]); magic != 0x07230203 {
			t.Fatalf("%s SPIR-V magic = 0x%08x, want 0x07230203", m.Name, magic)
		}
		if ver := binary.LittleEndian.Uint32(m.SPIRV[4:8]); ver != 0x00010600 {
			t.Fatalf("%s SPIR-V version = 0x%08x, want 0x00010600 (1.6)", m.Name, ver)
		}
	}

	// Execute the built binary when targeting the host OS/arch.
	if out, err := exec.Command(outBin).CombinedOutput(); err != nil {
		t.Fatalf("built binary failed: %v\n%s", err, string(out))
	}

	// Deleting .etch.mat files removes stale generated materials_gen.go.
	for _, f := range res2.Files {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := CompileMaterials(MaterialOptions{WorkDir: dir}); err != nil {
		t.Fatalf("CompileMaterials after delete: %v", err)
	}
	if _, err := os.Stat(genPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale materials_gen.go cleanup, stat err=%v", err)
	}
}

func TestCompileMaterialsMockMetalAndDXC(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Mock xcrun that responds to -sdk macosx -f metal/metallib, metal, and metallib.
	xcrunScript := `#!/bin/sh
set -e
if [ "$1" = "-sdk" ] && [ "$2" = "macosx" ] && [ "$3" = "-f" ]; then
  echo "/mock/bin/$4"
  exit 0
fi
if [ "$1" = "-sdk" ] && [ "$2" = "macosx" ] && [ "$3" = "metal" ]; then
  out=""
  prev=""
  for a in "$@"; do
    if [ "$prev" = "-o" ]; then out="$a"; fi
    prev="$a"
  done
  printf 'AIR0' > "$out"
  exit 0
fi
if [ "$1" = "-sdk" ] && [ "$2" = "macosx" ] && [ "$3" = "metallib" ]; then
  out=""
  prev=""
  for a in "$@"; do
    if [ "$prev" = "-o" ]; then out="$a"; fi
    prev="$a"
  done
  printf 'MTLB\x01\x00\x00\x00' > "$out"
  exit 0
fi
exit 1
`
	dxcScript := `#!/bin/sh
set -e
if [ "$1" != "-T" ] || [ "$2" != "ps_6_6" ] || [ "$3" != "-E" ] || [ "$4" != "_etch_custom_ps" ]; then
  echo "unexpected dxc args: $*" >&2
  exit 2
fi
out=""
prev=""
for a in "$@"; do
  if [ "$prev" = "-Fo" ]; then out="$a"; fi
  prev="$a"
done
printf 'DXBC\x01\x02\x03\x04' > "$out"
`
	if err := os.WriteFile(filepath.Join(binDir, "xcrun"), []byte(xcrunScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "dxc"), []byte(dxcScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	projDir := filepath.Join(dir, "proj")
	if err := os.MkdirAll(filepath.Join(projDir, "shaders"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "shaders", "glow.etch.mat"), []byte(`// etch:material name=glow blend=add
return frag.color;
`), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := CompileMaterials(MaterialOptions{
		WorkDir:    projDir,
		ForceMetal: true,
		ForceDXIL:  true,
	})
	if err != nil {
		t.Fatalf("CompileMaterials with mock xcrun/dxc failed: %v", err)
	}
	if len(res.Materials) != 1 {
		t.Fatalf("got %d materials, want 1", len(res.Materials))
	}
	m := res.Materials[0]
	if !bytes.Equal(m.MTLLib, []byte{'M', 'T', 'L', 'B', 1, 0, 0, 0}) {
		t.Fatalf("MTLLib = %x, want MTLB mock bytes", m.MTLLib)
	}
	if !bytes.Equal(m.DXIL, []byte{'D', 'X', 'B', 'C', 1, 2, 3, 4}) {
		t.Fatalf("DXIL = %x, want DXBC mock bytes", m.DXIL)
	}
}

func TestCompileMaterialsGracefulToolFallbacks(t *testing.T) {
	dir := t.TempDir()
	emptyBin := filepath.Join(dir, "empty-bin")
	if err := os.MkdirAll(emptyBin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", emptyBin)

	projDir := filepath.Join(dir, "proj")
	if err := os.MkdirAll(filepath.Join(projDir, "materials"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "materials", "plain.etch.mat"), []byte(`// etch:material name=plain
return frag.color;
`), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := CompileMaterials(MaterialOptions{
		WorkDir:  projDir,
		TargetOS: "darwin",
	})
	if err != nil {
		t.Fatalf("expected graceful fallback when tools missing on darwin, got: %v", err)
	}
	if len(res.Materials) != 1 {
		t.Fatalf("got %d materials, want 1", len(res.Materials))
	}
	m := res.Materials[0]
	if m.MSLSource == "" || m.HLSLSource == "" {
		t.Fatal("expected wrapped MSLSource and HLSLSource to be retained cleanly")
	}
	if m.MTLLib != nil || m.DXIL != nil || m.SPIRV != nil {
		t.Fatalf("expected nil AOT binaries when tools absent, got mtl=%d dxil=%d spv=%d", len(m.MTLLib), len(m.DXIL), len(m.SPIRV))
	}

	if _, err := CompileMaterials(MaterialOptions{WorkDir: projDir, ForceMetal: true}); err == nil {
		t.Fatal("expected ForceMetal error when metal toolchain absent")
	}
	if _, err := CompileMaterials(MaterialOptions{WorkDir: projDir, ForceDXIL: true}); err == nil {
		t.Fatal("expected ForceDXIL error when dxc absent")
	}
	if _, err := CompileMaterials(MaterialOptions{WorkDir: projDir, ForceSPIRV: true}); err == nil {
		t.Fatal("expected ForceSPIRV error when glslc absent")
	}
	if _, err := CompileMaterials(MaterialOptions{WorkDir: projDir, TargetOS: "linux"}); err == nil {
		t.Fatal("expected TargetOS=linux error when glslc absent")
	}
}
