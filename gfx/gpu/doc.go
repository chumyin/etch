// Package gpu defines Etch's Tier 2 low-level GPU backend Service Provider
// Interface (SPI) implemented by Metal, Vulkan, D3D11, and Software renderers.
//
// # Stability Tier (v1 SPI Boundary)
//
// Most applications interact with ui, kit/*, or rt/engine rather than importing
// gfx/gpu directly. Future backend features (e.g., overlay passes, readback, or
// session reset) are exposed as optional capability interfaces alongside the
// core Renderer interface (OverlayRenderer, ReadbackRenderer, SessionResetter,
// FrameWaiter, AtlasUploader) so existing backends remain source-compatible.
package gpu
