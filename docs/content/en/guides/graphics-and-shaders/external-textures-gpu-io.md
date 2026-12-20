+++
title = "External Textures & GPU IO"
description = "Zero-copy inbound GPU textures (IOSurface, MTLTexture, DXGIShared, VkImage, DMABuf, SoftwareBuffer), RGBA/BGRA/NV12/I420 formats, fence-gated 3-frame retirement, and shader slots Tex0..Tex3."
badge = "Zero-Copy"
+++

# External Textures & GPU IO

Composite externally produced frames — hardware video decode, camera capture, embedded 3D viewports, or CPU framebuffers — inside Etch widgets or WGSL shaders with :hl[zero pixel copies]{color="green"} on native GPU handles and :hl[fence-gated buffer recycling]{color="blue"}.

```go [imports.go]
import (
	"myapp/fx" // generated *.etch.wgsl package (when binding Tex0..Tex3)

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/gfx/gpu"
	"ekesti.dev/etch/ui"
)
```

---

## Lifecycle API

Both `c.Resources()` (safe in builders and across frames) and `*ui.View` expose the inbound external texture API:

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `RegisterTexture` | `(desc gpu.ExternalTextureDesc) (gpu.TextureHandle, error)` | Allocates a slot (`uint16`, cap `65,535`) for the initial frame descriptor. |
| `UpdateTexture` | `(h gpu.TextureHandle, desc gpu.ExternalTextureDesc) (gpu.TextureHandle, error)` | Swaps backing descriptor, bumps generation, and queues prior `OnRelease` in the retire ring. |
| `DeleteTexture` | `(h gpu.TextureHandle) bool` | Removes slot if generation matches and queues active `OnRelease` in the retire ring. |

::callout{type="tip" title="Error safety"}
If `RegisterTexture` or `UpdateTexture` fails (invalid size, undersized CPU planes, stale handle, detached view, or closed registry), Etch calls `desc.OnRelease()` before returning so producer buffers never leak.
::

### Zero-Copy Import & Fence-Gated Retirement Timeline

::blueprint
+++
label = "Zero-copy texture import timeline: Producer updates frame N, GPU waits on producer fence and samples, Producer swaps to N+1 while frame N waits in the 3-frame retire ring, and OnRelease N fires strictly after GPU CompleteFence"
grid = [58, 17]
parts = [
  { kind = "label", at = [0.5, 2.5], size = [8.5, 2], label = "Producer" },
  { kind = "label", at = [0.5, 5.8], size = [8.5, 2], label = "TextureRegistry" },
  { kind = "label", at = [0.5, 9.1], size = [8.5, 2], label = "GPU Backend" },
  { kind = "label", at = [0.5, 12.4], size = [8.5, 2], label = "Retire Ring" },
  { id = "p1", kind = "bar", at = [10, 2.5], size = [7, 2], label = "Update N", note = "handle + fence" },
  { id = "p2", kind = "bar", at = [26, 2.5], size = [7.5, 2], label = "Update N+1", note = "swap descriptor" },
  { id = "p3", kind = "bar", at = [48, 2.5], size = [8.5, 2], label = "OnRelease N", note = "recycle buffer", accent = true },
  { id = "r1", kind = "bar", at = [13.5, 5.8], size = [6, 2], label = "gen + 1", note = "slot bound" },
  { id = "r2", kind = "bar", at = [29.5, 5.8], size = [6, 2], label = "gen + 2", note = "slot updated" },
  { id = "g1", kind = "bar", at = [18, 9.1], size = [12, 2], label = "wait fence & sample N", note = "RetireOnFence(id, f)", fill = "solid" },
  { id = "g2", kind = "bar", at = [40.5, 9.1], size = [8, 2], label = "CompleteFence", note = "GPU done with N", fill = "solid" },
  { id = "ret", kind = "region", at = [31, 12.4], size = [16.5, 2], label = "wait fence (or 3 frames)" },
]
wires = [
  { from = "p1.s", to = "r1.n", style = "signal" },
  { from = "r1.s", to = "g1.n", style = "signal" },
  { from = "p2.s", to = "r2.n" },
  { from = "g1.s", to = "ret.w", style = "dashed" },
  { from = "g2.n", to = "p3.s", style = "signal" },
]
dims = [
  { from = [10, 14.4], to = [47.5, 14.4], label = "buffer N stays live until GPU retires fence", offset = 1.4, accent = true },
]
+++
::

Each `gpu.TextureHandle` pairs a `uint16` slot ID (hard cap :hl[65,535]{color="red"} per surface) with a `uint32` generation. Stale handles safely fail without touching newer frames. Fence-less CPU/software frames retire after `inFlightRetireFrames = 3` frames; surface `Close` flushes all remaining callbacks after GPU idle.

---

## Displaying External Textures

:::tabs{group="display-texture" label="Displaying external textures"}
::tab{label="ui.Texture" value="widget" badge="Declarative"}
```go [texture_widget.go]
ui.Texture(c, videoTex, ui.TextureOpts{
	Width:         640,
	Height:        360,
	Fit:           ui.ImageFitContain,
	Radius:        12,
	FilterNearest: false,
	Alt:           "Live camera feed",
})
```
::
::tab{label="Canvas.DrawTexture" value="canvas" badge="Custom 2D"}
```go [canvas_texture.go]
ui.Box(c).Size(ui.Px(640), ui.Px(360)).Draw(func(cv *ui.Canvas, r geom.RectF) {
	cv.DrawTexture(r, videoTex, geom.RectF{W: 1, H: 1}, ui.Color{}, 8, false)
})
```
::
::tab{label="WGSL Tex0..Tex3" value="shader" badge="Max 4 Slots"}
Bind up to `gpu.MaxCustomTextures` (**4**) textures via `ui.ShaderOpts` and sample with `etch_sample(idx, uv)`, `etch_sample_nv12`, or `etch_sample_i420` (see [Custom Shaders & AOT WGSL](./shaders-wgsl-aot.md)):

```go [shader_textures.go]
ui.Shader(c, fx.VideoGrade, ui.ShaderOpts{
	Width:    640,
	Height:   360,
	Radius:   12,
	Tex0:     lumaOrRGBATex,
	Tex1:     lutTex,
	Tex2:     overlayMaskTex,
	Tex3:     noiseTex,
	Uniforms: gradeParams.Uniforms(),
})
```
::
:::

---

## `gpu.ExternalTextureDesc`

::param-field{name="Kind" type="gpu.ExternalHandleKind" required="true"}
Native handle kind (`IOSurface`, `MTLTexture`, `DXGIShared`, `VkImage`, `DMABuf`) or `ExternalHandleSoftwareBuffer`.
::

::param-field{name="Width / Height" type="int" required="true"}
Frame dimensions in pixels (must be `> 0`).
::

::param-field{name="Format" type="gpu.TextureFormat" default="TexFormatRGBA8Premul"}
`RGBA8Premul`, `BGRA8Premul`, `NV12`, or `I420`.
::

::param-field{name="ColorSpace / Range" type="gpu.YCbCrColorSpace / gpu.YCbCrRange" default="BT709 / Limited"}
YCbCr matrix (`YCbCrBT709`, `YCbCrBT601`, `YCbCrBT2020`) and range (`YCbCrRangeLimited` `16..235`/`16..240`, `YCbCrRangeFull` `0..255`). Matched identically across all 4 backends.
::

::param-field{name="BackendHint" type="gpu.BackendKind"}
Required for native D3D12/Vulkan fence interpretation (`BackendMetal`, `BackendD3D12`, `BackendVulkan`, `BackendSoftware`).
::

::param-field{name="Handle / AuxHandle" type="uintptr"}
Primary native GPU handle. On D3D12 and Vulkan `VkImage`, pass a stable non-zero `AuxHandle` UID so advancing `SyncValue` reuses the cached SRV / `VkImageView` without recreating descriptors.
::

::param-field{name="FD / PlaneCount / Strides / Offsets / DRMModifier" type="int32 / int / [4]uint32 / uint64"}
Linux DMA-BUF descriptor fields (`FD >= 0`). `DRMModifier`, `Strides[0]`, `Offsets[0]` apply when `VK_EXT_image_drm_format_modifier` is active.
::

::param-field{name="SyncFence / SyncValue" type="uintptr / uint64"}
Cross-queue wait primitive (`MTLSharedEvent`, shared NT `ID3D12Fence` handle, or timeline `VkSemaphore`) and target value.
::

::param-field{name="HasKeyedMutex / KeyedMutexKey" type="bool / uint64"}
Reserved for forward compatibility; **not yet wired** on D3D12 (use shared `ID3D12Fence`).
::

::param-field{name="CPUPixels / CPUStride / CPUChroma / CPUChromaStride / CPUChromaV" type="[]byte / int"}
Software buffer planes. Zero strides indicate tightly packed rows; sizes are validated against `(rows-1)*stride + rowBytes`.
::

::param-field{name="OnRelease" type="func()"}
Invoked outside registry locks once all in-flight GPU frames referencing this generation retire (or immediately on registration/update error).
::

### Pixel Formats

| Format | Planes | Layout |
| :--- | :---: | :--- |
| `gpu.TexFormatRGBA8Premul` | 1 | Premultiplied RGBA8, 4 B/px (`W × H`). |
| `gpu.TexFormatBGRA8Premul` | 1 | Premultiplied BGRA8, 4 B/px (`W × H`). |
| `gpu.TexFormatNV12` | 2 | Bi-planar 4:2:0: Y (`W × H`, 1 B/px) + interleaved CbCr (`(W+1)/2 × (H+1)/2`, 2 B/px). |
| `gpu.TexFormatI420` | 3 | Tri-planar 4:2:0: Y (`W × H`) + Cb/U (`(W+1)/2 × (H+1)/2`) + Cr/V (`(W+1)/2 × (H+1)/2`). |

---

## Per-Backend Native Handles & Sync

| Backend | `Kind` | Handle & Sync Primitive | Formats |
| :--- | :--- | :--- | :--- |
| **Metal** | `ExternalHandleIOSurface` | `Handle`: `IOSurfaceRef` (increments/decrements use count). Sync: `MTLSharedEvent` (`encodeWaitForEvent:value:`). | `RGBA8`, `BGRA8`, `NV12` (`420v`/`420f`), `I420` (`y420`/`f420`) |
| **Metal** | `ExternalHandleMTLTexture` | `Handle`: `id<MTLTexture>` (retained). Sync: `MTLSharedEvent`. | `RGBA8`, `BGRA8` |
| **D3D12** | `ExternalHandleDXGIShared` | `Handle`: NT shared `HANDLE` (`OpenSharedHandle`); `AuxHandle`: UID for SRV reuse. Sync: shared `ID3D12Fence` (`BackendHint: BackendD3D12`). | `RGBA8`, `BGRA8`, `NV12` |
| **Vulkan** | `ExternalHandleVkImage` | `Handle`: intra-process `VkImage` (`SHADER_READ_ONLY_OPTIMAL`); `AuxHandle`: view key. Sync: timeline `VkSemaphore` (`BackendHint: BackendVulkan`). | `RGBA8`, `BGRA8` |
| **Vulkan** | `ExternalHandleDMABuf` | `FD`: DMA-BUF fd (`>= 0`), `DRMModifier`, `Offsets[0]`, `Strides[0]`. Sync: timeline `VkSemaphore`. | `RGBA8`, `BGRA8` (single-plane) |
| **All / CPU** | `ExternalHandleSoftwareBuffer` | `CPUPixels` / `CPUChroma` / `CPUChromaV`. Synchronous CPU upload/sample. | `RGBA8`, `BGRA8`, `NV12`, `I420` |

### Producer Examples

:::tabs{group="texture-producer" label="External texture producer examples"}
::tab{label="macOS IOSurface" value="iosurface" badge="Metal"}
```go [video_iosurface_darwin.go]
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
	SyncFence:   mtlSharedEventPtr,
	SyncValue:   frameFenceValue,
	OnRelease:   func() { cvPixelBufferRelease(pb) },
})
```
::
::tab{label="Portable CPU Buffer" value="software" badge="Cross-Platform"}
```go [video_cpu_buffer.go]
tex, err := c.Resources().RegisterTexture(gpu.ExternalTextureDesc{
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
	OnRelease:       func() { framePool.Put(frame) },
})
```
::
:::

---

## Limitations & Outbound Status

::callout{type="note" title="Outbound export is internal-only in Etch 1.0"}
Inbound APIs (`RegisterTexture`, `UpdateTexture`, `DeleteTexture`, `ui.Texture`, `Canvas.DrawTexture`, `Tex0..Tex3`) are stable public API. Outbound texture export (`OffscreenTargetExporter`, `RDGPassExport`, unexported `Handle.exportLayer`) is internal-only in 1.0, powering offscreen compositing and [`go tool etch dev`](../tooling-and-testing/live-mode-and-devtools.md).
::

| Backend | Limitation | Workaround |
| :--- | :--- | :--- |
| **Direct3D 12** | `DXGIShared` rejects `TexFormatI420`. | Convert to `NV12`/`BGRA8Premul` on GPU, or use `SoftwareBuffer`. |
| **Direct3D 12** | `HasKeyedMutex` / `KeyedMutexKey` not yet wired. | Synchronize with shared `ID3D12Fence` via `SyncFence` + `SyncValue`. |
| **Vulkan** | `DMABuf` imports single-plane `RGBA8`/`BGRA8` only. | Pass `NV12`/`I420` via `SoftwareBuffer` or convert before export. |
| **Vulkan** | `vkImportMemoryFdInfoKHR` takes ownership of `FD` on success. | Pass a `dup()`'d FD if the producer keeps its handle (close only on error). |
| **Vulkan** | Internal outbound export emits `VkImage`, not DMA-BUF FDs. | Cross-process DMA-BUF export planned with public outbound API. |

---

## See Also

- [Custom Shaders & AOT WGSL](./shaders-wgsl-aot.md) · [Canvas, Images & SVG](./canvas-images-and-svg.md) · [GPU Backends & Performance](./backends-and-performance.md)
- [Native Platform Escape Hatches](../platform-and-system/native-platform.md) · [API Reference: `gfx/gpu`](../../reference/gfx-sys-native-api.md) · [`etch` & `ui`](../../reference/etch-and-ui-api.md)
