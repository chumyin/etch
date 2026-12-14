package buildcmd

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
)

func etchRepoRootForTest(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate etch go.mod above %s", wd)
		}
		dir = parent
	}
}

func TestParseShaderSourceDirectivesAndValidation(t *testing.T) {
	t.Parallel()

	sh, err := ParseShaderSource("fx/brand_stamp.etch.wgsl", `// etch:shader name=brand_stamp blend=add textures=2 backdrop=true entry=custom_entry

fn custom_entry(frag: EtchFrag) -> vec4<f32> {
    return frag.color;
}
`)
	if err != nil {
		t.Fatalf("ParseShaderSource: %v", err)
	}
	if sh.Name != "brand_stamp" || sh.BlendMode != gpu.MaterialBlendAdd || sh.ExpectsTextures != 2 || !sh.ReadsBackdrop || sh.EntryPoint != "custom_entry" {
		t.Fatalf("unexpected parsed shader: %+v", sh)
	}

	// Defaults when no directive is present.
	def, err := ParseShaderSource("ui/glow.etch.wgsl", `fn etch_main(frag: EtchFrag) -> vec4f { return frag.color; }`)
	if err != nil {
		t.Fatalf("ParseShaderSource defaults: %v", err)
	}
	if def.Name != "glow" || def.BlendMode != gpu.MaterialBlendPremul || def.ExpectsTextures != 0 || def.ReadsBackdrop || def.EntryPoint != "etch_main" {
		t.Fatalf("unexpected default parsed shader: %+v", def)
	}

	// Validation errors.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"empty body", "// etch:shader name=empty\n"},
		{"bad blend", "// etch:shader blend=multiply\nfn etch_main(frag: EtchFrag) -> vec4f { return frag.color; }"},
		{"textures out of range", "// etch:shader textures=5\nfn etch_main(frag: EtchFrag) -> vec4f { return frag.color; }"},
		{"unknown key", "// etch:shader foo=bar\nfn etch_main(frag: EtchFrag) -> vec4f { return frag.color; }"},
		{"bad entry ident", "// etch:shader entry=123bad\nfn etch_main(frag: EtchFrag) -> vec4f { return frag.color; }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseShaderSource("bad.etch.wgsl", tc.src); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestCompileShaderOutputsSPIRVMSLHLSLAndBindings(t *testing.T) {
	t.Parallel()

	src := `// etch:shader name=video_fx blend=premul textures=3 backdrop=true

struct Params {
    tint: vec4f,
    uv_offset: vec2f,
    gain: f32,
    seed: u32,
    mode: i32,
    rgb_bias: vec3<f32>,
}

fn etch_main(frag: EtchFrag, p: Params) -> vec4<f32> {
    let uv = frag.uv + p.uv_offset;
    var base: vec4<f32>;
    if (p.mode == 1) {
        base = etch_sample_nv12(uv, 0, false);
    } else if (p.mode == 2) {
        base = etch_sample_i420(uv, 1, true);
    } else {
        base = etch_sample(0, uv);
    }
    let jitter = f32(p.seed & 255u) / 255.0;
    let rgb = base.rgb * p.tint.rgb * p.gain + p.rgb_bias + vec3<f32>(jitter * 0.01);
    return vec4<f32>(rgb, base.a * p.tint.a);
}
`
	parsed, err := ParseShaderSource("video_fx.etch.wgsl", src)
	if err != nil {
		t.Fatalf("ParseShaderSource: %v", err)
	}
	cs, err := CompileShaderSource(context.Background(), parsed, ShaderOptions{DisableMTLLib: true})
	if err != nil {
		t.Fatalf("CompileShaderSource: %v", err)
	}

	// Verify Params reflection (4 + 2 + 1 + 1 + 1 + 3 = 12 floats = exact 48B limit!).
	if cs.ParamsType != "Params" || len(cs.Params) != 6 {
		t.Fatalf("unexpected reflected params: type=%q fields=%+v", cs.ParamsType, cs.Params)
	}
	wantFields := []ShaderParamField{
		{WGSLName: "tint", GoName: "Tint", Kind: "vec4f", Offset: 0, Slots: 4},
		{WGSLName: "uv_offset", GoName: "UvOffset", Kind: "vec2f", Offset: 4, Slots: 2},
		{WGSLName: "gain", GoName: "Gain", Kind: "f32", Offset: 6, Slots: 1},
		{WGSLName: "seed", GoName: "Seed", Kind: "u32", Offset: 7, Slots: 1},
		{WGSLName: "mode", GoName: "Mode", Kind: "i32", Offset: 8, Slots: 1},
		{WGSLName: "rgb_bias", GoName: "RgbBias", Kind: "vec3f", Offset: 9, Slots: 3},
	}
	for i, want := range wantFields {
		if cs.Params[i] != want {
			t.Fatalf("param[%d] = %+v, want %+v", i, cs.Params[i], want)
		}
	}

	// 1. Verify SPIR-V 1.6 binary header & entry point name.
	if len(cs.SPIRV) < 20 || len(cs.SPIRV)%4 != 0 {
		t.Fatalf("invalid SPIR-V length %d", len(cs.SPIRV))
	}
	if magic := binary.LittleEndian.Uint32(cs.SPIRV[0:4]); magic != 0x07230203 {
		t.Fatalf("SPIR-V magic = 0x%08x, want 0x07230203", magic)
	}
	if ver := binary.LittleEndian.Uint32(cs.SPIRV[4:8]); ver != 0x00010600 {
		t.Fatalf("SPIR-V version = 0x%08x, want 0x00010600 (1.6)", ver)
	}
	if !strings.Contains(string(cs.SPIRV), "_etch_custom_fs") {
		t.Fatalf("SPIR-V missing entry point _etch_custom_fs")
	}

	// 2. Verify MSL 3.0 bindings, stage_in attributes, and NO _buffer_sizes.
	for _, want := range []string{
		"// language: metal3.0",
		"fragment _etch_custom_fsOutput _etch_custom_fs(",
		"[[user(loc0)",
		"[[user(loc1)",
		"[[user(loc2), flat]]",
		"[[user(loc3), flat]]",
		"[[user(loc4), flat]]",
		"[[user(loc5), flat]]",
		"[[user(loc6), flat]]",
		"[[user(loc7), flat]]",
		"[[user(loc8), flat]]",
		"[[user(loc9), flat]]",
		"[[user(loc10)",
		"[[user(loc11), flat]]",
		"[[buffer(1)]]",
		"[[buffer(2)]]",
		"[[texture(0)]]",
		"[[texture(1)]]",
		"[[texture(2)]]",
		"[[texture(3)]]",
		"[[sampler(0)]]",
		"[[sampler(1)]]",
	} {
		if !strings.Contains(cs.MSL, want) {
			t.Fatalf("MSL missing %q:\n%s", want, cs.MSL)
		}
	}
	for _, forbidden := range []string{"_mslBufferSizes", "_buffer_sizes"} {
		if strings.Contains(cs.MSL, forbidden) {
			t.Fatalf("MSL must not contain %q:\n%s", forbidden, cs.MSL)
		}
	}

	// 3. Verify HLSL SM 5.1 semantics, raw storage SRVs (t22/t23), textures (t0..t3 space1),
	// static samplers (s0..s1 space1), and NO nagaSamplerHeap / space255.
	for _, want := range []string{
		"ByteAddressBuffer _etch_xforms : register(t22);",
		"ByteAddressBuffer _etch_clips : register(t23);",
		": register(t0, space1);",
		": register(t1, space1);",
		": register(t2, space1);",
		": register(t3, space1);",
		": register(s0, space1);",
		": register(s1, space1);",
		": LOC0;",
		": LOC1;",
		"nointerpolation float2 size_px : LOC2;",
		": LOC10;",
		": LOC11;",
		"float4 _etch_custom_fs(",
		": SV_Target0",
	} {
		if !strings.Contains(cs.HLSL, want) {
			t.Fatalf("HLSL missing %q:\n%s", want, cs.HLSL)
		}
	}
	for _, forbidden := range []string{"nagaSamplerHeap", "SamplerIndexArray", "space255"} {
		if strings.Contains(cs.HLSL, forbidden) {
			t.Fatalf("HLSL must not contain %q:\n%s", forbidden, cs.HLSL)
		}
	}
}

func TestCompileShaderParamErrorsAndDiagnostics(t *testing.T) {
	t.Parallel()

	// Exceeds 48 bytes (13 floats > 12).
	overLimit := `struct Params {
    a: vec4f,
    b: vec4f,
    c: vec4f,
    extra: f32,
}
fn etch_main(frag: EtchFrag, p: Params) -> vec4f { return p.a + vec4f(p.extra); }
`
	p1, err := ParseShaderSource("too_big.etch.wgsl", overLimit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompileShaderSource(context.Background(), p1, ShaderOptions{DisableMTLLib: true}); err == nil || !strings.Contains(err.Error(), "48-byte") {
		t.Fatalf("expected 48-byte limit error, got: %v", err)
	}

	// Unsupported field type (mat4x4f).
	badField := `struct Params {
    m: mat4x4<f32>,
}
fn etch_main(frag: EtchFrag, p: Params) -> vec4f { return p.m[0]; }
`
	p2, err := ParseShaderSource("bad_field.etch.wgsl", badField)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompileShaderSource(context.Background(), p2, ShaderOptions{DisableMTLLib: true}); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("expected unsupported field error, got: %v", err)
	}

	// Invalid WGSL unresolved identifier reports user file, mapped line number, and symbol name.
	invalidWGSL := `// etch:shader name=broken

fn etch_main(frag: EtchFrag) -> vec4<f32> {
    return vec4<f32>(undeclared_var, 0.0, 0.0, 1.0);
}
`
	p3, err := ParseShaderSource("ui/broken.etch.wgsl", invalidWGSL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = CompileShaderSource(context.Background(), p3, ShaderOptions{DisableMTLLib: true})
	if err == nil {
		t.Fatal("expected error for invalid WGSL")
	}
	if !strings.Contains(err.Error(), "ui/broken.etch.wgsl:3:") || !strings.Contains(err.Error(), "undeclared_var") {
		t.Fatalf("expected mapped error for ui/broken.etch.wgsl, got: %v", err)
	}

	// Syntax error reports exact line 4 in the user file.
	syntaxErrWGSL := `// etch:shader name=broken_syntax

fn etch_main(frag: EtchFrag) -> vec4<f32> {
    return vec4<f32>(1.0, 0.0, 0.0, 1.0)
}
`
	p4, err := ParseShaderSource("ui/syntax.etch.wgsl", syntaxErrWGSL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = CompileShaderSource(context.Background(), p4, ShaderOptions{DisableMTLLib: true})
	if err == nil {
		t.Fatal("expected syntax error for invalid WGSL")
	}
	if !strings.Contains(err.Error(), "ui/syntax.etch.wgsl:5:") && !strings.Contains(err.Error(), "ui/syntax.etch.wgsl:4:") {
		t.Fatalf("expected mapped syntax error line 4 or 5 in ui/syntax.etch.wgsl, got: %v", err)
	}
}

func TestCompileShadersCodegenCrossPlatformCacheAndCleanup(t *testing.T) {
	t.Parallel()

	etchRoot := etchRepoRootForTest(t)
	dir := t.TempDir()
	goMod := "module example.com/shadertest\n\ngo 1.24\n\nrequire github.com/ekesti/etch v0.0.0\n\nreplace github.com/ekesti/etch => " + etchRoot + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	if goSum, err := os.ReadFile(filepath.Join(etchRoot, "go.sum")); err == nil {
		if err := os.WriteFile(filepath.Join(dir, "go.sum"), goSum, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	fxDir := filepath.Join(dir, "fx")
	if err := os.MkdirAll(fxDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fxDir, "doc.go"), []byte("package fx\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stampPath := filepath.Join(fxDir, "brand_stamp.etch.wgsl")
	stampSrc := `// etch:shader name=brand_stamp blend=premul

struct Params {
    ink: vec4f,
    scale: vec2f,
    progress: f32,
    seed: u32,
    mode: i32,
}

fn etch_main(frag: EtchFrag, p: Params) -> vec4f {
    let f = f32(p.seed & 15u) * 0.01 + f32(p.mode) * 0.01;
    let a = clamp(p.progress + (frag.uv.x * p.scale.x + frag.uv.y * p.scale.y) * 0.0 + f, 0.0, 1.0);
    return p.ink * a;
}
`
	if err := os.WriteFile(stampPath, []byte(stampSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	plainPath := filepath.Join(fxDir, "solid.etch.wgsl")
	plainSrc := `// etch:shader name=solid blend=opaque textures=1
fn etch_main(frag: EtchFrag) -> vec4f {
    return etch_sample(0, frag.uv) * frag.color;
}
`
	if err := os.WriteFile(plainPath, []byte(plainSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// First compile: compiles both shaders, writes cache + 5 OS-build-tagged Go files.
	res1, err := CompileShaders(ShaderOptions{WorkDir: dir, DisableMTLLib: true})
	if err != nil {
		t.Fatalf("CompileShaders run 1: %v", err)
	}
	if len(res1.Shaders) != 2 || res1.Compiled != 2 || res1.CacheHits != 0 {
		t.Fatalf("run 1 counts = (shaders=%d compiled=%d hits=%d), want (2, 2, 0)", len(res1.Shaders), res1.Compiled, res1.CacheHits)
	}
	if len(res1.Generated) != len(GeneratedShaderFileNames) {
		t.Fatalf("run 1 generated %d files, want %d: %v", len(res1.Generated), len(GeneratedShaderFileNames), res1.Generated)
	}

	// Verify platform-independent shaders_gen.go contains ZERO backend strings.
	commonBytes, err := os.ReadFile(filepath.Join(fxDir, "shaders_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	commonStr := string(commonBytes)
	for _, want := range []string{"type BrandStampParams struct", "func (p BrandStampParams) Uniforms() [3][4]float32", "var BrandStamp = gpu.NewCompiledShader(", "var Solid = gpu.NewCompiledShader("} {
		if !strings.Contains(commonStr, want) {
			t.Fatalf("shaders_gen.go missing %q:\n%s", want, commonStr)
		}
	}
	for _, forbidden := range []string{"MSL", "HLSL", "SPIRV", "MTLLib", "DXIL", "DXBC"} {
		if strings.Contains(commonStr, forbidden) {
			t.Fatalf("shaders_gen.go must not expose backend symbol %q:\n%s", forbidden, commonStr)
		}
	}

	// Verify per-OS files only carry their own backend payload.
	darwinStr, _ := os.ReadFile(filepath.Join(fxDir, "shaders_darwin_gen.go"))
	linuxStr, _ := os.ReadFile(filepath.Join(fxDir, "shaders_linux_gen.go"))
	winStr, _ := os.ReadFile(filepath.Join(fxDir, "shaders_windows_gen.go"))
	otherStr, _ := os.ReadFile(filepath.Join(fxDir, "shaders_other_gen.go"))
	if !strings.Contains(string(darwinStr), "//go:build darwin") || !strings.Contains(string(darwinStr), "MSL:") || strings.Contains(string(darwinStr), "SPIRV:") || strings.Contains(string(darwinStr), "HLSL:") {
		t.Fatalf("unexpected darwin gen file")
	}
	if !strings.Contains(string(linuxStr), "//go:build linux") || !strings.Contains(string(linuxStr), "SPIRV:") || strings.Contains(string(linuxStr), "MSL:") || strings.Contains(string(linuxStr), "HLSL:") {
		t.Fatalf("unexpected linux gen file")
	}
	if !strings.Contains(string(winStr), "//go:build windows") || !strings.Contains(string(winStr), "HLSL:") || strings.Contains(string(winStr), "SPIRV:") || strings.Contains(string(winStr), "MSL:") {
		t.Fatalf("unexpected windows gen file")
	}
	if !strings.Contains(string(otherStr), "//go:build !darwin && !linux && !windows") || strings.Contains(string(otherStr), "SPIRV:") || strings.Contains(string(otherStr), "MSL:") || strings.Contains(string(otherStr), "HLSL:") {
		t.Fatalf("unexpected other gen file")
	}

	// Write a runtime test inside the generated package and run it on host + cross-vet all 4 OSes!
	pkgTest := `package fx

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
)

func TestGeneratedShaders(t *testing.T) {
	if !BrandStamp.Valid() || BrandStamp.Name() != "brand_stamp" || BrandStamp.Hash() == 0 {
		t.Fatalf("unexpected BrandStamp asset: valid=%v name=%q hash=%x", BrandStamp.Valid(), BrandStamp.Name(), BrandStamp.Hash())
	}
	if BrandStamp.BlendMode() != gpu.MaterialBlendPremul || BrandStamp.ExpectsTextures() != 0 {
		t.Fatalf("unexpected BrandStamp metadata")
	}
	if !Solid.Valid() || Solid.BlendMode() != gpu.MaterialBlendOpaque || Solid.ExpectsTextures() != 1 {
		t.Fatalf("unexpected Solid metadata")
	}
	p := BrandStampParams{
		Ink:      [4]float32{0.1, 0.2, 0.3, 0.9},
		Scale:    [2]float32{2.0, 3.0},
		Progress: 0.75,
		Seed:     0xdeadbeef,
		Mode:     -7,
	}
	u := p.Uniforms()
	if u[0] != [4]float32{0.1, 0.2, 0.3, 0.9} {
		t.Fatalf("u[0] = %v", u[0])
	}
	if u[1][0] != 2.0 || u[1][1] != 3.0 || u[1][2] != 0.75 || math.Float32bits(u[1][3]) != 0xdeadbeef {
		t.Fatalf("u[1] = %v (bits[3]=0x%x)", u[1], math.Float32bits(u[1][3]))
	}
	if int32(math.Float32bits(u[2][0])) != -7 || u[2][1] != 0 || u[2][2] != 0 || u[2][3] != 0 {
		t.Fatalf("u[2] = %v", u[2])
	}
}
`
	if err := os.WriteFile(filepath.Join(fxDir, "fx_test.go"), []byte(pkgTest), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-mod=mod", "./fx")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go test generated package failed: %v\n%s", err, string(out))
	}
	for _, goos := range []string{"darwin", "linux", "windows", "freebsd"} {
		vcmd := exec.Command("go", "vet", "-mod=mod", "./fx")
		vcmd.Dir = dir
		vcmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOOS="+goos, "GOARCH=amd64")
		if out, err := vcmd.CombinedOutput(); err != nil {
			t.Fatalf("go vet GOOS=%s failed: %v\n%s", goos, err, string(out))
		}
	}

	// Second run: 100% cache hit, zero files rewritten.
	res2, err := CompileShaders(ShaderOptions{WorkDir: dir, DisableMTLLib: true})
	if err != nil {
		t.Fatalf("CompileShaders run 2: %v", err)
	}
	if res2.Compiled != 0 || res2.CacheHits != 2 || len(res2.Generated) != 0 {
		t.Fatalf("run 2 = (compiled=%d hits=%d gen=%d), want (0, 2, 0)", res2.Compiled, res2.CacheHits, len(res2.Generated))
	}

	// Edit one shader: 1 compiled, 1 cache hit.
	if err := os.WriteFile(plainPath, []byte("// etch:shader name=solid blend=add textures=1\nfn etch_main(frag: EtchFrag) -> vec4f { return etch_sample(0, frag.uv); }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res3, err := CompileShaders(ShaderOptions{WorkDir: dir, DisableMTLLib: true})
	if err != nil {
		t.Fatalf("CompileShaders run 3: %v", err)
	}
	if res3.Compiled != 1 || res3.CacheHits != 1 {
		t.Fatalf("run 3 = (compiled=%d hits=%d), want (1, 1)", res3.Compiled, res3.CacheHits)
	}

	// Delete all shaders: stale generated files must be removed cleanly.
	_ = os.Remove(stampPath)
	_ = os.Remove(plainPath)
	// Also test legacy materials_gen.go cleanup.
	legacyPath := filepath.Join(fxDir, "materials_gen.go")
	_ = os.WriteFile(legacyPath, []byte(generatedShaderHeader+"\npackage fx\n"), 0o644)

	if _, err := CompileShaders(ShaderOptions{WorkDir: dir, DisableMTLLib: true}); err != nil {
		t.Fatalf("CompileShaders cleanup run: %v", err)
	}
	for _, fn := range append(append([]string(nil), GeneratedShaderFileNames...), "materials_gen.go") {
		if _, err := os.Stat(filepath.Join(fxDir, fn)); !os.IsNotExist(err) {
			t.Fatalf("expected stale generated file %s to be deleted", fn)
		}
	}
	if _, err := os.Stat(filepath.Join(fxDir, "doc.go")); err != nil {
		t.Fatalf("non-generated doc.go must not be removed: %v", err)
	}
}
