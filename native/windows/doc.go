// Package windows provides Windows-only OS escape hatches for Etch apps:
// taskbar jump lists (JumpList), taskbar thumbnail toolbars (SetThumbBar),
// Windows 11 system backdrop material constants (Vibrancy*), and zero-copy
// Direct3D 12 / DXGI shared-handle GPU interop (D3D12Device, D3D12CommandQueue,
// D3D12Handles, CreateSharedTextureBGRA, CreateSharedTextureRGBA,
// ReleaseSharedTexture).
//
// All symbols compile cleanly on all operating systems.
package windows
