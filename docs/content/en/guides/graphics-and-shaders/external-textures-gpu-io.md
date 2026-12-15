+++
title = "External Textures & GPU IO"
description = "Zero-copy inbound GPU textures (IOSurface, MTLTexture, DXGIShared, VkImage, DMABuf, SoftwareBuffer), RGBA/BGRA/NV12/I420 formats, fence-gated 3-frame retirement, and shader slots Tex0..Tex3."
badge = "Zero-Copy"
+++

# External Textures & GPU IO

Etch's External Texture pipeline lets applications composite externally produced frames — hardware-decoded video (VideoToolbox, Media Foundation, VA-API/NVDEC), camera capture, embedded 3D viewports (Metal/D3D12/Vulkan/OpenGL), or CPU framebuffers — directly inside an Etch UI tree or custom WGSL shader with **zero pixel copies** on supported GPU handles and **fence-gated buffer recycling** :badge[IOSurface · DXGIShared · VkImage · DMABuf]{variant="accent"} :badge[NV12 · I420 · RGBA · BGRA]{variant="info"}.

```go [imports.go]
import (
	"myapp/fx" // generated *.etch.wgsl shader package (when binding Tex0..Tex3)

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/ui"
)
```

---

## Inbound Public API Overview

Both `*ui.Ctx` (inside builders) and `*ui.View` expose the inbound external texture lifecycle:

```go [texture_lifecycle.go]
// 1. Register a new external texture slot and initial frame descriptor.
tex, err := c.RegisterTexture(desc)

// 2. Atomically swap the backing descriptor when a new producer frame arrives.
//    Returns a new generational gpu.TextureHandle; queues the previous frame's
//    OnRelease callback in the GPU retire ring.
tex, err = c.UpdateTexture(tex, nextDesc)

// 3. Delete the slot when done (matching generation required).
//    Queues the active frame's OnRelease callback in the GPU retire ring.
c.DeleteTexture(tex)
```

::callout
+++
type = "tip"
title = "Error Safety"
+++
If `RegisterTexture` or `UpdateTexture` fails (invalid dimensions, undersized CPU planes, stale handle, detached view, or closed registry), Etch immediately invokes `desc.OnRelease()` (if non-nil) before returning the error so producer buffers never leak.
::

### Displaying an External Texture

:::tabs{group="display-texture" label="Displaying external textures"}
::tab{label="ui.Texture Widget" value="widget" badge="Declarative"}
```go [texture_widget.go]
ui.Texture(c, videoTex, ui.TextureOpts{
	Width:         640,
	Height:        360,
	Fit:           ui.ImageFitContain, // Contain, Cover, Fill, None, ScaleDown
	Radius:        12,
	Tint:          ui.Color{},         // zero = untinted
	FilterNearest: false,              // true for crisp pixel-art / integer-scaled framebuffers
	Alt:           "Live camera feed",
})
```
::
::tab{label="Canvas.DrawTexture" value="canvas" badge="Custom 2D"}
```go [canvas_texture.go]
ui.Draw(c, func(cv *ui.Canvas, r geom.RectF) {
	cv.DrawTexture(r, videoTex, geom.RectF{W: 1, H: 1}, ui.Color{}, 8, false)
})
```
::
::tab{label="WGSL Shader (Tex0..Tex3)" value="shader" badge="Up to 4 Slots"}
A single custom shader draw can bind up to `gpu.MaxCustomTextures` (**4**) external textures via `ui.ShaderOpts`:

```go [shader_textures.go]
ui.Shader(c, fx.VideoGrade, ui.ShaderOpts{
	Width:         640,
	Height:        360,
	Radius:        12,
	Tex0:          lumaOrRGBATex,
	Tex1:          lutTex,
	Tex2:          overlayMaskTex,
	Tex3:          noiseTex,
	FilterNearest: false,
	Uniforms:      gradeParams.Uniforms(),
})
```

Inside your `*.etch.wgsl` shader, sample slots `0..3` with `etch_sample(idx, uv)` (or `etch_sample_nv12` / `etch_sample_i420` for planar YCbCr inputs). See [Custom Shaders & AOT WGSL](./shaders-wgsl-aot.md) for prelude signatures.
::
:::

---

## Descriptor Reference (`gpu.ExternalTextureDesc`)

```go [external_texture_desc.go]
type ExternalTextureDesc struct {
	Kind        gpu.ExternalHandleKind // Native handle kind or ExternalHandleSoftwareBuffer
	Width       int                    // Required (> 0)
	Height      int                    // Required (> 0)
	Format      gpu.TextureFormat      // RGBA8Premul, BGRA8Premul, NV12, I420
	ColorSpace  gpu.YCbCrColorSpace    // BT709 (default), BT601, BT2020 (YCbCr formats)
	Range       gpu.YCbCrRange         // Limited (default), Full (YCbCr formats)
	BackendHint gpu.BackendKind        // BackendMetal, BackendD3D12, BackendVulkan, BackendSoftware

	// Native GPU / OS handles (zero-copy interop)
	Handle      uintptr
	AuxHandle   uintptr
	FD          int32
	PlaneCount  int
	Strides     [4]uint32
	Offsets     [4]uint32
	DRMModifier uint64

	// Cross-queue / cross-device synchronization
	KeyedMutexKey uint64
	HasKeyedMutex bool
	SyncFence     uintptr
	SyncValue     uint64

	// Software / CPU buffer fallback planes
	CPUPixels       []byte
	CPUStride       int
	CPUChroma       []byte
	CPUChromaStride int
	CPUChromaV      []byte

	// Invoked strictly after in-flight GPU frames referencing this generation retire
	OnRelease func()
}
```

### Supported Pixel Formats

| `gpu.TextureFormat` | `Planes()` | `IsYCbCr()` | Plane Organization |
| :--- | :---: | :---: | :--- |
| `gpu.TexFormatRGBA8Premul` | 1 | `false` | Premultiplied RGBA8, 4 bytes/px (`W × H`). |
| `gpu.TexFormatBGRA8Premul` | 1 | `false` | Premultiplied BGRA8, 4 bytes/px (`W × H`). |
| `gpu.TexFormatNV12` | 2 | `true` | Bi-planar 4:2:0: Plane 0 = Y (`W × H`, 1 byte/px); Plane 1 = interleaved CbCr (`(W+1)/2 × (H+1)/2`, 2 bytes/px). |
| `gpu.TexFormatI420` | 3 | `true` | Tri-planar 4:2:0: Plane 0 = Y (`W × H`, 1 byte/px); Plane 1 = Cb/U (`(W+1)/2 × (H+1)/2`, 1 byte/px); Plane 2 = Cr/V (`(W+1)/2 × (H+1)/2`, 1 byte/px). |

### YCbCr Color Spaces & Ranges

- **`gpu.YCbCrColorSpace`:** `YCbCrBT709` :badge[Default]{variant="default"} (HD/SDR standard), `YCbCrBT601` (SD / JPEG), `YCbCrBT2020` (UHD/wide gamut).
- **`gpu.YCbCrRange`:** `YCbCrRangeLimited` :badge[Default]{variant="default"} (video range: Y `16..235`, CbCr `16..240`), `YCbCrRangeFull` (full `0..255`).

All four backends (Metal, D3D12, Vulkan, and Software) use matching BT.709/BT.601/BT.2020 limited/full matrices so video colors remain consistent across GPU and CPU paths.

---

## Per-Backend Zero-Copy Handles & GPU Synchronization

| Backend | `Kind` | Native Handle Fields | GPU Sync Primitive | Supported Formats |
| :--- | :--- | :--- | :--- | :--- |
| **Metal** (macOS) | `ExternalHandleIOSurface` | `Handle`: `IOSurfaceRef` (Etch calls `IOSurfaceIncrementUseCount` and decrements on retirement) | `SyncFence`: `MTLSharedEvent` (`id`)<br/>`SyncValue`: `uint64` (`encodeWaitForEvent:value:`) | `RGBA8Premul`, `BGRA8Premul`, `NV12` (`420v`/`420f`), `I420` (`y420`/`f420`) |
| **Metal** (macOS) | `ExternalHandleMTLTexture` | `Handle`: `id<MTLTexture>` (retained by Etch, released on retirement) | `SyncFence`: `MTLSharedEvent` (`id`)<br/>`SyncValue`: `uint64` | Single-plane `RGBA8Premul` / `BGRA8Premul` |
| **D3D12** (Windows) | `ExternalHandleDXGIShared` | `Handle`: NT shared `HANDLE` (`ID3D12Device::OpenSharedHandle`)<br/>`AuxHandle`: optional monotonic texture UID for zero-churn reuse | `BackendHint: BackendD3D12`<br/>`SyncFence`: shared NT `HANDLE` to `ID3D12Fence`<br/>`SyncValue`: `uint64` (`ID3D12CommandQueue::Wait`) | `RGBA8Premul`, `BGRA8Premul`, `NV12` *(see caveats below for `I420` and `KeyedMutex`)* |
| **Vulkan** (Linux / cross-platform) | `ExternalHandleVkImage` | `Handle`: intra-process `VkImage` (unowned, expected in `SHADER_READ_ONLY_OPTIMAL`)<br/>`AuxHandle`: optional monotonic UID / view key for `VkImageView` reuse | `BackendHint: BackendVulkan`<br/>`SyncFence`: timeline `VkSemaphore`<br/>`SyncValue`: `uint64` (`vkQueueSubmit2` wait) | Single-plane `RGBA8Premul` / `BGRA8Premul` |
| **Vulkan** (Linux) | `ExternalHandleDMABuf` | `FD`: Linux DMA-BUF file descriptor (`>= 0`)<br/>`DRMModifier`, `Offsets[0]`, `Strides[0]` (when `VK_EXT_image_drm_format_modifier` is active) | `BackendHint: BackendVulkan`<br/>`SyncFence`: timeline `VkSemaphore`<br/>`SyncValue`: `uint64` | Single-plane `RGBA8Premul` / `BGRA8Premul` *(see caveats below for multi-plane DMA-BUF)* |
| **All Backends** (incl. **Software**) | `ExternalHandleSoftwareBuffer` | `CPUPixels` / `CPUStride` (Y or RGBA/BGRA); `CPUChroma` / `CPUChromaStride` (CbCr or U); `CPUChromaV` (V for I420) | Synchronous CPU upload / sampling (no GPU fence needed) | `RGBA8Premul`, `BGRA8Premul`, `NV12`, `I420` |

### Fast Reuse Without Descriptor Churn (D3D12 & Vulkan)

When a producer renders continuously into the **same** underlying GPU texture (such as a ring of 2–3 swap textures or a single fence-synchronized render target) and calls `UpdateTexture` each frame only to advance `SyncValue`:

- Set **`AuxHandle`** to a stable, non-zero identifier for that underlying texture (e.g., a monotonic ID or resource UID).
- On **D3D12**, when `Handle`, `AuxHandle`, dimensions, format, color space, and range match the cached entry, Etch skips `OpenSharedHandle` and SRV recreation and only updates the `ID3D12Fence` wait value.
- On **Vulkan** (`ExternalHandleVkImage`), when `Handle`, `AuxHandle`, dimensions, and format match, Etch reuses the existing `VkImageView` and only updates the timeline `VkSemaphore` wait value.

### Producer Examples

:::tabs{group="texture-producer" label="External texture producer examples"}
::tab{label="macOS Metal IOSurface (Zero-Copy)" value="iosurface" badge="Metal"}
```go [video_iosurface_darwin.go]
// On macOS, a VideoToolbox CVPixelBuffer exposes an IOSurfaceRef.
// Retain the CVPixelBuffer before passing it to RegisterTexture/UpdateTexture,
// and release it inside OnRelease once the GPU has finished sampling it.
cvPixelBufferRetain(pb)

nextHandle, err := view.UpdateTexture(texHandle, gpu.ExternalTextureDesc{
	Kind:        gpu.ExternalHandleIOSurface,
	Width:       width,
	Height:      height,
	Format:      gpu.TexFormatNV12,
	ColorSpace:  gpu.YCbCrBT709,
	Range:       gpu.YCbCrRangeLimited,
	BackendHint: gpu.BackendMetal,
	Handle:      ioSurfaceRef,
	SyncFence:   mtlSharedEventPtr, // optional; 0 if producer already synchronized
	SyncValue:   frameFenceValue,
	OnRelease: func() {
		cvPixelBufferRelease(pb)
	},
})
```
::
::tab{label="Portable CPU Buffer (All Backends)" value="software" badge="Cross-Platform"}
Works identically across Metal, D3D12, Vulkan, and Software without platform-specific code:

```go [video_cpu_buffer.go]
tex, err := c.RegisterTexture(gpu.ExternalTextureDesc{
	Kind:            gpu.ExternalHandleSoftwareBuffer,
	Width:           w,
	Height:          h,
	Format:          gpu.TexFormatNV12,
	ColorSpace:      gpu.YCbCrBT709,
	Range:           gpu.YCbCrRangeLimited,
	CPUPixels:       yPlane,
	CPUStride:       yStride,
	CPUChroma:       uvPlane,
	CPUChromaStride: uvStride,
	OnRelease: func() {
		framePool.Put(frame)
	},
})
```

`CPUStride` and `CPUChromaStride` may be left `0` for tightly-packed buffers; Etch validates buffer sizes against `(rows-1)*stride + rowBytes` before accepting the descriptor.
::
:::

---

## Generational Handles & 3-Frame Fence-Gated Retirement

Zero-copy interop requires strict lifetime discipline: a producer must **never** overwrite or destroy a GPU texture while an in-flight Etch command buffer is still reading it.

Etch solves this with two mechanisms in `TextureRegistry`:

1. **Generational Handles (`gpu.TextureHandle`):** Each handle pairs a compact `uint16` slot ID (hard cap **65,535** active textures per surface) with a `uint32` generation counter. Every `UpdateTexture` bumps the generation and returns the updated handle. Calling `UpdateTexture` or `DeleteTexture` with a stale generation safely fails instead of mutating a newer frame or recycled slot.
2. **Fence-Gated 3-Frame Retire Ring:** When `UpdateTexture` replaces a frame (or `DeleteTexture` removes a slot), the previous generation's `OnRelease` hook is **not** called immediately. Instead, it enters a retire ring:
   - When a GPU backend binds the texture into a command buffer, it tags the slot with that submission's GPU fence value (`RetireOnFence(id, fence)`).
   - On subsequent frames, as the GPU signals completed fences (`CompleteFence`), any retired entries whose fence has completed (or, for fence-less CPU/software frames, after `inFlightRetireFrames = 3` frames) invoke their `OnRelease()` callbacks outside registry locks.
   - When the surface shuts down (`Close`), all remaining active and retired `OnRelease` callbacks are flushed deterministically after GPU idle.

```mermaid
sequenceDiagram
    participant Producer as Video / 3D Producer
    participant Reg as TextureRegistry
    participant GPU as Etch GPU Backend (Metal/D3D12/VK)

    Producer->>Reg: UpdateTexture(h, Frame N + OnRelease_N)
    Reg-->>Producer: h' (gen+1)
    GPU->>Reg: Get(id) during Frame F encode
    GPU->>GPU: Wait(SyncFence, SyncValue) → Sample Frame N
    GPU->>Reg: RetireOnFence(id, fence_F)
    Producer->>Reg: UpdateTexture(h', Frame N+1 + OnRelease_N+1)
    Note over Reg: OnRelease_N enters retire ring<br/>(gated on fence_F / 3 frames)
    GPU-->>Reg: CompleteFence(fence_F)
    Reg->>Producer: Invoke OnRelease_N() (safe to recycle Frame N!)
```

---

## Outbound Texture Export & Current Per-Backend Caveats

### Outbound Texture Export Status (Internal Only in 1.0)

::callout
+++
type = "note"
title = "Inbound is public 1.0 API; outbound export is internal-only in 1.0"
+++
Etch 1.0's **inbound** external texture pipeline (`RegisterTexture`, `UpdateTexture`, `DeleteTexture`, `ui.Texture`, `Canvas.DrawTexture`, and shader `Tex0..Tex3`) is a stable public API.

**Outbound** texture export — rendering an Etch offscreen surface or isolated UI subtree into a persistent exportable GPU texture — currently exists only as **engine-internal L0/L1 interfaces** (`gpu.OffscreenTargetExporter.ExportOffscreenTexture`, `gpu.ExportPassReader.ExportPassTexture`, `RDGPassExport`, and unexported `Handle.exportLayer`), powering offscreen compositing and [`go tool etch dev`](../tooling-and-testing/live-mode-and-devtools.md) live-mode hosts across Metal (`IOSurface` + `MTLSharedEvent`), D3D12 (`DXGIShared` + shared `ID3D12Fence`), Vulkan (intra-process `VkImage` + timeline `VkSemaphore`), and Software (`SoftwareBuffer`). A public outbound export API for embedding Etch subtrees into external host engines is planned for a future release.
::

### Current Per-Backend Limitations

Be aware of the following backend-specific limitations in Etch 1.0:

| Backend | Limitation | Recommended Workaround |
| :--- | :--- | :--- |
| **Direct3D 12** | `ExternalHandleDXGIShared` does **not** support `TexFormatI420` (tri-planar YCbCr is rejected on DXGI shared handles). | Decode to `TexFormatNV12` or `BGRA8Premul` on GPU, or pass `TexFormatI420` via `ExternalHandleSoftwareBuffer`. |
| **Direct3D 12** | `HasKeyedMutex` / `KeyedMutexKey` fields are defined on `ExternalTextureDesc` for API forward compatibility, but DXGI keyed-mutex acquisition is **not yet wired** in the D3D12 executor. | Synchronize cross-queue/cross-device D3D12 producers using a shared `ID3D12Fence` via `SyncFence` + `SyncValue` (with `BackendHint: gpu.BackendD3D12`). |
| **Vulkan** | `ExternalHandleDMABuf` currently imports **single-plane** `RGBA8Premul` / `BGRA8Premul` (`planeCount = 1`, `Offsets[0]`, `Strides[0]`). Multi-plane DMA-BUF (`NV12`/`I420`) import is not yet wired. | Pass `NV12`/`I420` via `ExternalHandleSoftwareBuffer` on Vulkan, or convert to single-plane RGBA/BGRA before DMA-BUF export. |
| **Vulkan** | Per the Vulkan specification (`vkImportMemoryFdInfoKHR`), successful DMA-BUF import transfers POSIX FD ownership to the Vulkan driver. | Pass a `dup()`'d FD to `ExternalTextureDesc.FD` if the producer must keep its own handle open (close your dup only if registration/import fails). |
| **Vulkan** | Internal outbound export emits intra-process `ExternalHandleVkImage`, not cross-process DMA-BUF FDs. | Cross-process Vulkan DMA-BUF export is planned alongside the public outbound API. |

---

## See Also

- [Custom Shaders & AOT WGSL](./shaders-wgsl-aot.md) — sampling `Tex0..Tex3`, `etch_sample_nv12`, `etch_sample_i420`, and `etch_yuv_to_rgb`.
- [Canvas, Images & SVG](./canvas-images-and-svg.md) — `ui.Image` vs. `ui.Texture` and `Canvas.DrawTexture`.
- [GPU Backends & Performance](./backends-and-performance.md) — backend synchronization, staging buffers, and memory residency.
- [Native Platform Escape Hatches](../platform-and-system/native-platform.md) — obtaining macOS Metal/`IOSurface` and Linux Vulkan/DMA-BUF native handles.
- [API Reference: `gfx/gpu`](../../reference/gfx-sys-native-api.md) and [`etch` & `ui`](../../reference/etch-and-ui-api.md) — full `ExternalTextureDesc` and `RegisterTexture` signatures.
